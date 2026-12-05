# Runbooks: commercial-entitlements alerts

Runbooks for every alert in [`deploy/observability/app-alerts.yml`](../../deploy/observability/app-alerts.yml), [`deploy/observability/slo-rules.yml`](../../deploy/observability/slo-rules.yml), and the Helm [`PrometheusRule`](../../deploy/helm/templates/prometheusrule.yaml).

Common starting points:

- Rollouts: `count by (version) (platform_build_info{service="commercial-entitlements",environment="$environment"})`
- Logs (Loki): `{service="commercial-entitlements"} | json`, then follow `trace_id` into Tempo.
- Readiness: `GET /readyz` reports Postgres (app pool + sysPool), Valkey, and the outbox runner.

---

## Availability

### CommercialEntitlementsDown

**Meaning.** No pod has been scraped as healthy for 2 minutes.

**Triage.**
1. `kubectl get pods -l app.kubernetes.io/name=commercial-entitlements` and `kubectl describe pod` for crash loops and probe failures.
2. Startup panics are deliberate for bad config: a missing `MIGRATION_DATABASE_URL` with `PG_BOUNCER_MODE=true`, an invalid `APP_ENV`, a queue without a RedrivePolicy, an unregistered Glue schema definition.
3. Migrations run via the pre-upgrade Helm hook Job; check the migrate Job logs.

**Mitigate.** Roll back the last deploy, or fix the named configuration.

### CommercialEntitlementsReplicasMissing

**Meaning.** Fewer than 2 replicas are healthy (HPA `minReplicas: 2`). One more disruption takes the service to zero.

**Triage.** Same as `CommercialEntitlementsDown`, per pod. Check node pressure and pending pods.

---

## HTTP errors and latency

### CommercialEntitlementsHighErrorRate / CommercialEntitlementsCriticalErrorRate

**Meaning.** More than 5% (warning) or 20% (critical) of requests returned 5xx over 5 minutes.

**Triage.**
1. Which routes: `sum by (route, error_class) (rate(platform_http_requests_total{service="commercial-entitlements",status_class="5xx"}[5m]))`.
2. The error body's `code`:
   - `db_unavailable`: Postgres / PgBouncer. Check `platform_db_pool_connections` and pool acquire errors.
   - `request_timeout`: 30s deadline or `PG_STATEMENT_TIMEOUT`. Check slow-query logs.
   - `cache_unavailable`: Valkey is down. CACHE-1 — service degrades gracefully from Postgres.
   - `internal_error`: unhandled error, logged as `unhandled 500 error`.

**Mitigate.** Roll back a bad version, or restore the failing dependency.

### CommercialEntitlementsHighLatency

**Meaning.** p99 across all routes above 2s.

**Triage.** `histogram_quantile(0.99, sum by (le, route) (rate(platform_http_request_duration_seconds_bucket{service="commercial-entitlements"}[5m])))` to find the route. Then check slow queries and pool saturation. See [`../runbook-recompute-latency.md`](../runbook-recompute-latency.md).

---

## Outbox

### CommercialEntitlementsOutboxDeadLetters

**Meaning.** One or more `TenantEntitlementsChanged` events have exhausted all publish retries and been dead-lettered.

**Triage.** See [`../runbook-outbox-dead-letter.md`](../runbook-outbox-dead-letter.md).

### CommercialEntitlementsOutboxBacklog

**Meaning.** The oldest unpublished outbox event is > 5 minutes old — SNS is failing transiently or the runner cannot keep up.

**Triage.**
1. Check `platform_outbox_pending_events` and `platform_outbox_oldest_pending_age_seconds`.
2. Check outbox runner logs for SNS publish errors.
3. Verify `SNS_TOPIC_ENTITLEMENTS_ARN` is correct and the IRSA role has `sns:Publish`.

### CommercialEntitlementsDLQBacklog

**Meaning.** Messages are sitting in an inbound queue's DLQ.

**Triage.**
1. Identify the queue from `$labels.queue`.
2. Inspect a DLQ message's `DLQReason`, `OriginalQueue`, `FailedAt` attributes.
3. Fix the root cause, then redrive via the SQS console or `aws sqs send-message`.

---

## Database

### CommercialEntitlementsDBPoolSaturated

**Meaning.** > 90% of pool connections checked out on the busiest replica.

**Triage.**
1. `pool="default"` → API pool. `pool="system"` → BYPASSRLS pool (reconciler, worker).
2. Check `platform_db_pool_empty_acquires_total` for exhaustion.
3. Check `PG_MAX_CONNS` and RDS max_connections.
4. Scale pods (HPA) or increase `PG_MAX_CONNS` (and RDS max_connections proportionally).

---

## Business

### CommercialEntitlementsRecomputeErrors

**Meaning.** Recompute operations failing at a sustained rate.

**Triage.**
1. `sum by (cause, outcome) (rate(commercial_entitlements_recompute_total{outcome="error"}[5m]))`.
2. Check logs for the specific error (Postgres connectivity, optimistic lock conflicts CONC-1, plan catalog unavailable).
3. If optimistic lock conflicts: check for concurrent recompute triggers on the same tenant (billing + membership events arriving simultaneously).

---

### CommercialEntitlementsBillingRefConflict

**Meaning.** A Billing `TenantQuotaAddOnChanged` carried a `billing_ref` already held by another tenant. Nothing was changed and the event was acked. `reason=purchase` (B-8): the purchase_id belongs to another tenant's add-on pack — a customer may have paid without receiving tokens. `reason=refund_ref_other_tenant` (F-3): the refund_id is already recorded for another tenant — the refund was not applied to this tenant's pack. `reason=refund_ref_other_purchase` (F-3): Billing reused a refund_id for a different purchase of the same tenant — the second refund was not applied.

**Triage.**
1. `sum by (event_type, reason) (increase(commercial_entitlements_billing_ref_conflict_total[1h]))`.
2. Loki: `{service="commercial-entitlements"} |= "already claimed"` (purchase) or `|= "refund billing_ref already recorded"` (refund; the log carries `conflict` and `purchase_ref`) — gives `event_id`, `billing_ref`, `tenant_id`.
3. Ask Billing which tenant owns the `billing_ref`.

**Mitigate.** Reconcile with Billing before refunding or granting manually via ENT-O5 (`POST /api/v1/operator/tenants/:id/entitlements/addons`).

---

### CommercialEntitlementsAddonExpiryDeferred

**Meaning.** Due add-on packs are still `active` because Usage & Metering could not settle them (UM-I2) before expiry (ENT-D8, LLD §8.8). Either the oldest deferral is older than Helm `addonExpiryDeferAlert.maxAgeHours` (6 h) or more than `maxPacks` (50) packs are deferred. Tenants keep using these packs' tokens until the settlement succeeds. The gauges come from the reconciler through the Pushgateway (`PROMETHEUS_PUSHGATEWAY_URL`, set in Helm); if the alert never fires, check that the Pushgateway is reachable from the reconciler pods (`pushgateway push failed` in the job logs).

**Triage.**
1. Loki: `{service="commercial-entitlements"} |= "addon expiry deferred"` — the `error` field carries the UM-I2 status and `errorCode`:
   - `INGEST_BEHIND`: a tenant period has ended but is not closed yet. Expected around 00:00 UTC on the 1st and for about an hour after a conversion: the packs defer once and expire on the next hourly run. Not an incident unless it persists past the hourly catch-up (:05).
   - `ENTITLEMENTS_UNAVAILABLE`: Usage & Metering could not reach ENT-I3 (this service). Check our API pods.
   - `CALLER_NOT_ADMITTED`: see step 2.
   - `SETTLEMENT_DISABLED`: Usage & Metering's `FEATURE_ADDON_DRAWDOWN` is off, so no pack can expire. A configuration-order error: theirs goes on first, then our `FEATURE_ADDON_EXPIRY_SETTLEMENT`. Turn ours off, or ask Commercial to turn theirs on. `|= "usage & metering not called"` means the run stopped calling after three consecutive failures.
2. Check Usage & Metering health and, for `CALLER_NOT_ADMITTED` or connection refusals, its AuthorizationPolicy and NetworkPolicy for the reconciler pods (`app.kubernetes.io/name: commercial-entitlements-reconciler`).

**Mitigate.** Fix Usage & Metering; the next hourly `addon-expiry` run settles and expires the packs. Runbook: LLD §20.7.

### CommercialEntitlementsAddonShortfall

**Meaning.** A Usage & Metering drawdown (ENT-I3) asked for more add-on tokens than the tenant's packs held, beyond the auto-accept tolerance (`SHORTFALL_TOLERANCE_TOKENS`, `SHORTFALL_TOLERANCE_PCT`), and the shortfall is `open` (ENT-D9, ENT-D11). Or more than Helm `shortfallAlert.tenantsPerPeriod` (5) tenants had a shortfall this UTC month, which points at one cause shared across tenants. The gauges come from the hourly `shortfall-report` reconciler job through the Pushgateway; if they never change, check `pushgateway push failed` in that job's logs.

**Triage.**
1. List the open shortfalls: `GET /api/v1/operator/quota-addon-shortfalls?status=open` (ENT-O6, across tenants).
2. Many tenants at once: look for a shared cause first. Late or duplicated Usage & Metering records, or Gateway token counts above the reservation (AI team), affect every tenant on the same path.

**Mitigate.** Give each shortfall a disposition with ENT-O7 (`accepted_loss`, `entitlement_correction`, `metering_correction` or `billing_escalation`). The gauges update on the next `shortfall-report` run (:45). Runbook: LLD §20.

### CommercialEntitlementsAddonShortfallEscalated

**Meaning.** An unresolved shortfall is flagged `escalated`: one shortfall of at least `SHORTFALL_HIGH_VALUE_TOKENS`, or at least `SHORTFALL_REPEAT_COUNT` shortfalls for one tenant within `SHORTFALL_REPEAT_WINDOW_MONTHS` (QAS-7, ENT-D12). Escalated shortfalls are never auto-accepted.

**Triage.** `GET /api/v1/operator/quota-addon-shortfalls?status=open` and look for `escalated: true`. Identify the cause's owner: the AI team for Gateway token counts, Usage & Metering for late records.

**Mitigate.** Review with Commercial, then record the disposition with ENT-O7. A pattern across tenants in one period is an incident, not a per-tenant fix.

### CommercialEntitlementsAddonShortfallsUnresolved

**Meaning.** At least one shortfall has stayed `open` or `under_review` for longer than `SHORTFALL_REVIEW_DAYS` (7). QAS-3 requires a formal disposition for every shortfall.

**Triage.** `GET /api/v1/operator/quota-addon-shortfalls?status=under_review` and `?status=open`; the oldest come last on each page.

**Mitigate.** Finish the review and record the disposition with ENT-O7. The overdue count drops on the next `shortfall-report` run.

---

## Dependencies

### CommercialEntitlementsUpstreamErrors

**Meaning.** Outbound calls to one dependency fail with a 5xx, a timeout or a transport error at more than Helm `upstreamErrorAlert.ratePerSecond` (0.1/s) for 2 minutes (`commercial_entitlements_dependency_request_seconds_count{outcome="error"}`, server pods). 4xx answers are `outcome="failure"` and do not count.
- `iam-org-membership` (I-17 plan-context): recomputes fail, so consumed events retry towards their DLQ and ENT-I1b returns errors.
- `iam-catalog-admin` (CAT-I2): plan reads fail on a Valkey miss.
- Server calls only. Reconciler calls (UM-I2 settlement, the jobs' I-17 and CAT-I2 reads) are pushed through the Pushgateway, where `rate()` is not meaningful: UM-I2 failures raise `CommercialEntitlementsAddonExpiryDeferred`, failed jobs `CommercialEntitlementsReconcilerJobFailed`. Their per-run counts are on the dashboard.

**Triage.**
1. Check the dependency's own health and alerts.
2. From our pods: DNS, the NetworkPolicy egress (port 8080) and the mesh (Istio sidecar, the dependency's AuthorizationPolicy for our principal).
3. Loki: `{service="commercial-entitlements"} |= "iam:"` or `|= "usage-metering:"` for the failing calls.

**Mitigate.** Restore the dependency. Consumed events redeliver and recompute once it answers; rebuild a tenant left behind with ENT-I1b.

### CommercialEntitlementsConsumerLag

**Meaning.** The p99 time from an event's creation to its first receipt on one of our queues is above Helm `consumerLagAlert.p99Seconds` (60 s) for 5 minutes (`platform_event_propagation_seconds`, emitted by platform-events). Entitlements trail Billing, Core or Catalog by that much. It includes the producer's outbox delay and clock skew.

**Triage.**
1. `platform_queue_depth{queue=...}` rising: we consume too slowly. Check consumer errors (`platform_messages_failed_total`), recompute latency and the I-17 dependency.
2. Depth flat but lag high: the delay is upstream, in the producer's outbox or SNS. Tell the producing team.

**Mitigate.** Fix the failing dependency or scale the server (HPA); raise `SQS_*_CONCURRENCY` for the slow queue if recomputes are healthy but serial.

---

## Compliance

### CommercialEntitlementsRLSCrossTenantAccess

**Meaning.** RLS blocked a cross-tenant data access — a valid tenant GUC tried to read/write another tenant's row. Zero tolerance: any occurrence pages immediately.

**Triage.** See [`../runbook-rls-cross-tenant.md`](../runbook-rls-cross-tenant.md).

---

## SLO burn-rate alerts

### CommercialEntitlementsSLOWriteErrorBudgetFastBurn

**Meaning.** Write-path error rate is 14.4× above the SLO budget (> 1.44% of write requests failing over 1h and 5m). SLO-1: 99.9% non-5xx.

**Triage.** Same as `CommercialEntitlementsCriticalErrorRate`. Escalate immediately.

### CommercialEntitlementsSLOWriteErrorBudgetSlowBurn

**Meaning.** Write-path error rate is 6× above the SLO budget (> 0.6% over 6h and 30m). Sustained degradation.

**Triage.** Same as `CommercialEntitlementsHighErrorRate`. Investigate trending dependency failures.
