# Request Flows, Concurrency & Idempotency

## Effective Set Recompute (Core Flow)

Called by the billing/tenant/membership consumers, ENT-I1b `POST …/entitlements/recompute`, override/trial/addon/shortfall writes, the expiry and `catalog-refresh` reconciler jobs and the Temporal activities. Never by ENT-I1/ENT-T1 reads.

```
caller → EffectiveSetService.Recompute(ctx, tenantID, cause)
  0. ctx = port.WithTenantID(ctx, tenantID)   (RLS-1)
  1. IAMClient.FetchTenantSubscription(ctx, tenantID)            [I-17]
       → GET {IAM_ORG_BASE_URL}/api/v1/internal/tenants/{id}/plan-context
       → {plan, status, feature_flags[], trial_ends_at, record_version}
  2. CatalogService.GetPlan(ctx, planCode)
       → Valkey GET ent:plans:{planCode}  → hit: use cached
       → miss → IAMClient.FetchPlan (CAT-I2a)   [plan_catalog_cache is not read here]
                → no trial_profiles? → IAMClient.FetchAllPlans (CAT-I2, 2 s timeout) and take
                  only its trial_profiles; all other fields stay from CAT-I2a (fresh)
                  (Catalog CAT-I2a gap; error or still none → use the single read, log)
                → store in Valkey (ent:plans:{code}, 10 min); plan_catalog_cache is written
                  only by cmd/catalog-refresh
  3. Build limits map from plan.BaseLimits()
  4. if state == trial:
       TrialRepository.GetAssignment(ctx, tenantID)
         → profile = assignment's, or trial_specific when no row (E-6)
         → base = trial_specific for trial_specific/custom, reduced_plan for
           reduced_plan, none for full_plan (plan row used as-is)
         → apply plan.TrialProfiles[base] (NULL column = inherit plan) (step 2)
       if profile == custom (TTA-4, D-047):
         TrialRepository.ListOverrides(ctx, tenantID)
           → apply per-key trial overrides (step 3 override)
  5. OverrideRepository.ListByTenant(ctx, tenantID)
       → skip expired (expires_at <= now)
       → apply per-key (step 4 override)
  6. for each periodic LimitKey [llm_token_quota_monthly, api_request_budget_monthly]:
       AddonRepository.SumRemainingByTenantAndKey(ctx, tenantID, key)
         → additive: limits[key].Value += addonBalance  (step 5 addons)
         → skip if plan is unlimited for that key
     feature_flags = plan flags, then the I-17 per-tenant delta per key (tenant wins; false removes a plan flag; D-039) (never null); addon_eligibility computed
  7. ENT-INV-6 no-op guard:
       SnapshotRepository.GetLatest(ctx, tenantID)
       if effectiveSetUnchanged(computed, existing):   (plan, state, model_tier, custom_branding, feature_flags,
                                                         trial_profile, limits incl. addon_balance)
         noop (recompute_total{outcome=noop}); outside a tx: refreshQuotaCeiling (SET NX + EXPIRE, R-1),
           except cause manual_recompute (ENT-I1b): writeQuotaCeiling (SET V + Sc from the snapshot read above)
         → return existing snapshot (no write, no event)
  8. nextVersion = existingSnap.Version + 1  (or 1 if none); snap.SourceRecordVersion = sub.RecordVersion
  9. TxRunner.RunInTx:
       SnapshotRepository.Upsert (ON CONFLICT DO UPDATE WHERE version < EXCLUDED.version
                                  AND source_record_version <= EXCLUDED.source_record_version)
       written=false → no event (a concurrent recompute won); returns the stored snapshot (GetLatest), not this call's set
                       (this call's own set if that read fails)
       EventPublisher.Enqueue(tenant_entitlements_changed{...}, actor commercial-system)
       COMMIT
 10. Cache.SetEffectiveSet(ctx, tenantID, es)  [advisory, best-effort]
 11. writeQuotaCeiling: Cache.SetQuotaCeiling(ctx, tenantID, llm_token_quota_monthly, V + Sc)  [ENT-D13]
     return es
```

**Key invariants in this flow:**
- IAMClient calls are **outside** the `RunInTx` (no outbound HTTP inside the snapshot transaction). A consumer-driven recompute runs inside the inbox tx, though (join mode), so I-17/Catalog calls happen while that tx is open.
- ENT-INV-6: if computed matches stored, writes and events are skipped — Recompute is idempotent.
- ENT-INV-1: `Upsert` SQL has `WHERE entitlement_snapshots.version < EXCLUDED.version` — no stale overwrite.
- EVT-10: `Enqueue` is called inside `RunInTx` — event and snapshot commit atomically.
- CACHE-1: cache errors are fire-and-forget; fallthrough to Postgres on next read.

## GetEffectiveSet (Read Path)

```
caller → EffectiveSetService.GetEffectiveSet(ctx, tenantID)
  0. ctx = port.WithTenantID(ctx, tenantID)
  1. Cache.GetEffectiveSet(ctx, tenantID)  → hit: return (ent:tenant:{id})
  2. miss → SnapshotRepository.GetLatest(ctx, tenantID)
  3. Cache.SetEffectiveSet(ctx, tenantID, es)  [warm cache]
  4. return es
```

Never computes, never calls I-17 or Catalog. No snapshot → `domain.ErrSnapshotNotFound` → `404` with `errorCode: NOT_FOUND` (distinct from an unknown path's `404 ROUTE_NOT_FOUND`). Callers must fail closed (CD-30).

## Quota Addon Drawdown (ENT-INV-3 Idempotency)

Called by Usage & Metering through ENT-I3 (`POST /api/v1/internal/tenants/:id/entitlements/drawdown`): mid-month settlement (UM-I2), month close, late re-close — several per tenant and period (UM-OQ-2), each with its own `request_id`.

```
caller → AddonService.RecordDrawdown(ctx, {tenantID, limitKey, tokensConsumed, requestID, periodStart})
  1. DrawdownRepository.GetByRequestID(ctx, tenantID, requestID)
       → existing: return existing drawdown (idempotent, no double-deduct)
       → nil: proceed
       (concurrent replay losing the unique index → ErrDrawdownAlreadyRecorded → re-read and return it;
        losing first on a pack's record_version → ErrOptimisticLockConflict → return the recorded request
        if one exists for the request_id, else 409)
  2. AddonRepository.ListActiveByTenantAndKey(ctx, tenantID, limitKey)
       → sorted: expires_at ASC NULLS LAST, created_at ASC  (FIFO)
  3. iterate addons FIFO:
       portion = min(remaining_tokens, need)
       addon.RemainingTokens -= portion; addon.RecordVersion checked (CONC-2)
       if remaining_tokens == 0: addon.Status = consumed
  4. shortfall = tokensConsumed - total_drawn
  5. TxRunner.RunInTx:
       for each modified addon: AddonRepository.Update (WHERE id=$1 AND record_version=$2 → CONC-2)
       DrawdownRepository.Insert: one quota_addon_drawdown_requests row (unique on (tenant_id, request_id))
         + one quota_addon_drawdowns ledger row per pack drawn (none if all shortfall)
       if shortfall > 0: buildShortfall (QAS-7 count in this tx, before the insert):
         ShortfallRepository.CountRecentForTenant(tenantID, from, to) — every shortfall of the tenant, any
           status incl. auto-accepted, whose request's period_start is in the drawdown's UTC calendar month
           or the previous RepeatWindowMonths-1 months; recentCount = count + 1 (this one)
           (a count error fails the drawdown with that error)
         escalated if shortfall >= HighValueTokens or recentCount >= RepeatCount (ENT-D12)
         not escalated and within tolerance → status resolved, resolution accepted_loss,
               auto_accepted, owner commercial (AL-5 shortfall_resolved behind flag)
         otherwise → status open (operator, ENT-O7)
         ShortfallRepository.Insert — drawdown_id = the request's id
       COMMIT
  6. recomputeAfterDrawdown: Recompute(ctx, tenantID, AddonChange) — in the background when async
     drawdown recompute is on and the caller holds no tx, else inline; failure logged, never returned
  return drawdown
```

**ENT-INV-3:** `GetByRequestID` before `Insert` ensures the same `request_id` is never double-counted. Duplicate returns the previously created drawdown unchanged.

## Billing Event → Plan Change

```
SQS billing-entitlements-q → BillingEventConsumer.Handle
  → processOnce(inbox, "billing-entitlements-q", eventID, fn)
      fn:
        1. decode TenantPlanChanged / TenantSubscriptionCancelled / TenantReactivated into its own struct (B-5); only tenant_id is used — undecodable or missing tenant_id → error → retry → DLQ
        2. EffectiveSetService.Recompute(ctx, tenantID, BillingEvent)
           [this re-fetches the subscription from Core I-17 to get the new plan]
      COMMIT processed_events + snapshot + tenant_entitlements_changed event
  TenantQuotaAddOnChanged{reason: purchase} → AddonService.ApplyBillingPurchase (billing_ref idempotent, B-8)
  TenantQuotaAddOnChanged{reason: refund}   → AddonService.ApplyBillingRefund (quota_addon_refunds ledger, F-3)
  (see api-caching-events.md → Consumed for conflict handling)
```

## Tenant Lifecycle Event → State Change

```
SQS tenant-entitlements-q → TenantEventConsumer.Handle
  → processOnce → fn:
      TenantIdentityProvisioned/TenantSubscriptionUpdated/TenantSuspended/TenantReactivated/TrialExpired
        → EffectiveSetService.Recompute(ctx, tenantID, TenantLifecycle)
      TenantMembershipsPurged/TenantConverted/TenantOffboarded → handleOffboard:
        if TenantMembershipsPurged: AddonService.ForfeitAddonsAtPurge (in inbox tx; error → redelivery, E-9)
        TrialService.PurgeTrialForTenant(ctx, tenantID)  (error logged, not returned)
          RunInTx: DELETE tenant_trial_assignments, DELETE trial_entitlement_overrides
        EffectiveSetService.Recompute(ctx, tenantID, TenantLifecycle)
          on I-17 TENANT_NOT_FOUND for TenantOffboarded/TenantMembershipsPurged:
            EffectiveSetService.ForgetTenant (delete snapshot; drop ent:tenant + ceiling) → ack (F1)
      COMMIT
```

## Membership Event → Trial Purge

```
SQS membership-entitlements-q → MembershipConsumer.Handle
  TenantMembershipsPurged → AddonService.ForfeitAddonsAtPurge (in inbox tx; active packs → forfeited,
                            AL-5 billing.token_addon.revoked; error → redelivery) → Recompute(TenantLifecycle)
                          → on I-17 TENANT_NOT_FOUND: ForgetTenant (delete snapshot, drop cache) → ack (F1)
  TenantStateChanged → (published by O&M via transactional outbox after DB commit — I-17 read is always safe)
    cause TrialReactivated                                  → Recompute(TenantLifecycle)
    cause TenantPlanChanged|TenantSubscriptionCancelled|
          TenantReactivated|TenantPaymentPastDue (Billing)  → Recompute(BillingEvent)   [B-3]
    plan or status changed (any other cause)                → Recompute(TenantLifecycle)
    otherwise                                               → ack
    Recompute answers I-17 TENANT_NOT_FOUND                 → WARN log, ack (no ForgetTenant here)
  Why B-3: Billing publishes its subscription events to both Core (billing-orgm-q)
  and billing-entitlements-q, unordered. If Entitlements reads I-17 before Core
  applies the change it keeps the old plan; Core's relay is the settling recompute.
  unknown → ackUnknown (metrics, no DLQ)
Note: TenantConverted and TenantOffboarded come from Realm Provisioner on
  iam-tenant-events → tenant-entitlements-q (TenantEventConsumer), not this queue.
```

## Catalog Change → Plan Cache Invalidation + Fan-out

```
SQS catalog-entitlements-q → CatalogConsumer.Handle
  PlanCatalogChanged{planCode, eventID}:
    1. Cache.InvalidatePlan(ctx, planCode)   → Valkey DEL ent:plans:{planCode}
       (plan_catalog_cache is not touched)
    2. CatalogService.FanoutCatalogRefresh: if TemporalStarter wired:
         TemporalStarter.StartCatalogFanout(ctx, planCode, env.ID)  // ID ent-catalog-fanout:{plan}:{event id}
           → CatalogFanoutWorkflow: ListTenantsByPlanActivity
               → one RecomputeEntitlementsActivity per tenant on planCode
       else: log, ack (the hourly catalog-refresh CronJob recomputes changed plans)
  unknown → ackUnknown
```

## Override Set

```
caller → PUT /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey
  → OverrideService.SetOverride(ctx, {tenantID, limitKey, value, expiresAt, setBy, reason})
      1. handler: value must be present (null = unlimited) → else 400 invalid_value
         validateLimitKey(limitKey); reason required; value > 0 and <= 2^53-1, or null (rps never null);
         expires_at in the future
      2. existing := OverrideRepository.Get → record_version = existing+1 or 1
      3. TxRunner.RunInTx:
           OverrideRepository.Upsert (ON CONFLICT (tenant_id, limit_key) DO UPDATE
                                      WHERE record_version = EXCLUDED.record_version - 1)
           InsertHistory → entitlement_override_history {action: set, old/new value}
           recordAudit(AL-5 override entry, override_audit.go)
           COMMIT                                  [no event here]
      4. EffectiveSetService.Recompute(ctx, tenantID, OverrideChange)
         [emits tenant_entitlements_changed if the set changed; failure logged, not returned]
Remove: hard DELETE + history {action: removed} + AL-5, then Recompute. A DELETE that affects 0 rows
(a concurrent removal won) → ErrOverrideNotFound → 404, the tx rolls back, no history or audit row.
```

## Trial Assignment Set (ENT-O3)

```
caller → PUT /api/v1/operator/tenants/:id/entitlements/trial-profile
  → TrialService.AssignTrialProfile(ctx, {tenantID, planCode, profile, startsAt, endsAt, setBy, reason})
      1. validate: profile ∈ ValidTrialProfiles (invalid_profile), ends_at in future
         (trial_ends_at_in_past), reason non-empty (reason_required). No state guard:
         a non-trial assignment is stored but only applies during a trial (ENT-INV-5).
      2. existing := TrialRepository.GetAssignment → version = existing+1 or 1
         (a read error other than not-found fails the request)
      3. TxRunner.RunInTx:
           TrialRepository.UpsertAssignment({...})
           recordAudit(AL-5 config.trial_assignment.set; reason, previous_profile on change)
           COMMIT
      4. EffectiveSetService.Recompute(ctx, tenantID, TrialChange)  [advisory; failure logged]
```

## Consumer Idempotency Pattern (IDEMP-1..4)

All 4 SQS consumers use `processOnce` from `consumer/dedup.go`:

```go
func processOnce(ctx context.Context, inbox port.Inbox, consumer string, env events.Envelope[...], fn func(txCtx) error) error {
    return inbox.ProcessOnce(ctx, consumer, env.ID, func(txCtx context.Context) error {
        return fn(txCtx)  // fn's DB writes share the same pgx.Tx
    })
}
```

`inbox.ProcessOnce` (platform-events `inbox.Store.Process`):
1. `INSERT INTO processed_events (event_id, consumer) ON CONFLICT DO NOTHING` as first statement.
2. If 0 rows inserted: duplicate. Skip. Ack.
3. If 1 row: proceed with `fn` on the same transaction. `fn`'s writes (snapshot Upsert, event Enqueue) commit atomically with the processed_events claim.

**IDEMP-4:** `processed_events` retention is 8 days (`PROCESSED_EVENTS_TTL_DAYS`), which is strictly > 7-day SQS maximum retention, so a consumer cannot see a message after its `processed_events` row has been pruned.

## Shortfall Lifecycle

```
shortfall raised by RecordDrawdown → resolved (auto_accepted, accepted_loss) or open
  operator lists: GET /operator/quota-addon-shortfalls?status=open (all tenants,
    list_shortfalls_all_tenants SECURITY DEFINER) or …/tenants/:id/entitlements/addons/shortfalls
  operator PATCH /api/v1/operator/tenants/:id/quota-addon-shortfalls/:shortfall_id  (If-Match: record_version)
    {status: under_review | resolved, resolution?, disposition_ref?, reason}
      → AddonService.ResolveShortfall
          validate: reason; resolution ⇔ resolved; owner derived; ref for all but accepted_loss
          not found / other tenant → 404; resolved → 409 already_resolved; stale If-Match → 409
          TxRunner.RunInTx:
            ShortfallRepository.Update (WHERE record_version = If-Match; SQL sets record_version + 1, CONC-1)
            AL-5 billing.token_addon.shortfall_resolved [if resolved, FEATURE_AUDIT_SHORTFALL_RESOLVED]
            COMMIT
          if entitlement_correction: EffectiveSetService.Recompute(ctx, tenantID, ShortfallResolution)
  resolved is terminal: never reopened
```

## Concurrency: Optimistic Locking

**Repositories that check `record_version`:** `AddonRepository.Update`, `ShortfallRepository.Update`, `OverrideRepository.Upsert` (see `database-schema.md` CONC-1).

```go
// Generic pattern
tag, err := tx.Exec(ctx, `UPDATE <table> SET ... WHERE id=$1 AND tenant_id=$2 AND record_version=$3`, ...)
if tag.RowsAffected() == 0 {
    return domain.ErrOptimisticLockConflict   // → 409
}
// touch_row() bumps record_version only for entitlement_overrides, quota_addons,
// tenant_trial_assignments; quota_addon_shortfalls bumps it in SQL.
```

The 409 is a plain RFC 9457 conflict problem (`errorCode` `OPTIMISTIC_LOCK_CONFLICT`) with no version in the body; the caller re-reads with GET and retries (LLD rev 1.50).

**Snapshot Upsert is different:** uses `ON CONFLICT DO UPDATE WHERE version < EXCLUDED.version` to silently skip a stale recompute — no error returned, just 0 rows affected (ENT-INV-1).

## EffectiveSet No-op Guard (ENT-INV-6)

```go
func effectiveSetUnchanged(es *domain.EffectiveSet, snap *domain.EntitlementSnapshot) bool {
    if es.PlanCode != snap.Plan || es.State != snap.State || es.ModelTier != snap.ModelTier { return false }
    if !stringSlicesEqual(es.FeatureFlags, snap.FeatureFlags) { return false }
    if !optionalStringEqual(es.TrialProfile, snap.TrialProfile) { return false }
    if len(es.Limits) != len(snap.Limits) { return false }
    for k, v := range es.Limits {
        sv, ok := snap.Limits[k]
        if !ok || !limitValEqual(v, sv) { return false }   // includes EN-4 addon_balance
    }
    return true
}
```

If `effectiveSetUnchanged` returns true, `Recompute` skips the write AND the `tenant_entitlements_changed` event; `recompute_total{outcome="noop"}` is counted via the recompute hook. Outside a transaction it still refreshes the ceiling key's TTL (`SET NX` + `EXPIRE`, R-1), except an ENT-I1b recompute (cause `manual_recompute`), which `SET`s `V + Sc` from the snapshot it read, so it repairs a stale value; a concurrent recompute that writes in between can be overwritten until the next write (LLD ENT-D13b, rev 1.62).
