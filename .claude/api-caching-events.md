# API, Caching & Events

## API Conventions

- **Route prefix:** `/api/v1/` with three route groups: `/api/v1/internal/`, `/api/v1/tenants/`, `/api/v1/operator/`. Service is **internal-only** — no public internet exposure; called only by in-mesh services over mTLS.
- **Source of truth:** `internal/adapter/inbound/http/router.go`.
- Middleware: `gincommon.ObservabilityMiddlewares` (`PanicRecovery → RequestID → Tracing → CorrelationHeaders → Metrics → Logging → Timeout`, 30s) on every route. Then per group: `/api/v1/internal` → `internalServiceRequired` + `readOnlyCallers` (+ `drawdownCallerRequired` on ENT-I3); `/api/v1/tenants/:id` → `gincommon.ProtectedMiddlewares` (gateway identity headers) + `tenantAdminRequired`; `/api/v1/operator` → `ProtectedMiddlewares` + `operatorRequired` (role `platform_operator`). `tenantIDGate` validates `:id` as a UUID, refuses the nil UUID (400), and binds it with `port.WithTenantID` (RLS-1).
- Content type `application/json`. Timestamps RFC 3339 UTC. Errors are RFC 9457 problems (`application/problem+json`) rendered by platform-gincommon only: `HandleError` (`errors.go`) translates each domain sentinel to its own problem type (`https://errors.company.com/entitlements/<name>`, constants in `codes.go`, catalogue `docs/errors.md`); field rules are 400 `VALIDATION_FAILED` with `validationErrors`; anything else goes unclassified (500, no detail). Never write an error body with `c.JSON`; bind with `gincommon.ShouldBindJSON`. ENT-I1's no-snapshot 404 keeps `errorCode` `NOT_FOUND`.
- The tenant comes from the `:id` path segment, not a header; `x-tenant-id` is checked only by ENT-T1 (must equal `:id`). RLS enforces the boundary.
- Docs (only when `DOCS_ENABLED=true`; `DOCS_AUTH_TOKEN` is required in staging/prod and, when set, both need `Authorization: Bearer <token>`): `GET /swagger/*any` (Swagger UI) and `GET /asyncapi` (HTML viewer). Generate Swagger with `make swag`.

## Endpoint Catalogue

### Internal routes — `/api/v1/internal/tenants/:id/`

Called by in-mesh services. No JWT. `internalServiceRequired` admits a request that sends any `x-service-token`, or whose mTLS principal (last `X-Forwarded-Client-Cert` URI) is one of `BILLING_CALLER_PRINCIPAL`, `USAGE_METERING_CALLER_PRINCIPAL`, `ENT_I1_READ_PRINCIPALS` (else 401). Istio AuthorizationPolicy + NetworkPolicy are the authoritative layers in staging/prod.

| Caller | Principal (Helm) | May call |
|---|---|---|
| Billing (B-2) | `cluster.local/ns/billing/sa/commercial-billing` (`billingCaller`), or `x-service-name: commercial-billing` | GET ENT-I1 only (`readOnlyCallers`, 403 elsewhere) |
| AI team Retrieval & Generation (C-1) | `cluster.local/ns/llm-rag/sa/llm-retrieval-generation` (`readCallers.llm-retrieval-generation`; namespace `llm-rag` pending Platform PL-11 — `tender-app` was withdrawn) | GET ENT-I1 only |
| Notification Router + Dispatcher (C-COM-3) | `cluster.local/ns/notification/sa/notification-router`, `…/notification-dispatcher` (`readCallers`; pod labels confirmed by Notification) | GET ENT-I1 only |
| Workflow Execution API (W-4) | `cluster.local/ns/workflow-app/sa/workflow-execution-service-api` | GET ENT-I1 only |
| Workflow Definition (W-3) | `cluster.local/ns/workflow-app/sa/workflow-definition-service` | GET ENT-I1 only |
| Usage & Metering (UM-OQ-3) | `cluster.local/ns/commercial/sa/commercial-usage-metering` (`usageMeteringCaller`, Istio envs only) | ENT-I1, ENT-I3 (and, not being read-only, the other internal routes) |
| Other `x-service-token` callers (`existingCallerNamespaces`) | — | internal routes except ENT-I3 when the UM principal is set (`drawdownCallerRequired` → 403) |

**ENT-I1 / ENT-T1 never compute and never call I-17:** `GetEffectiveSet` reads Valkey `ent:tenant:{id}` then the latest snapshot; no snapshot → `404` with `errorCode: NOT_FOUND` (domain `snapshot_not_found`). An unknown path is `404 ROUTE_NOT_FOUND` (wrong method `405 METHOD_NOT_ALLOWED`) — callers must tell them apart.

| Method & Full Path | Ref | Purpose | Handler |
|---|---|---|---|
| `GET /api/v1/internal/tenants/:id/entitlements` | ENT-I1 | Get latest effective set (cache → snapshot; no recompute) | `EntitlementHandler.GetEffectiveSetInternal`; response `limits.llm_token_quota_monthly.addon_balance` = active add-on balance included in `value`, omitted when 0 (EN-4) |
| `POST /api/v1/internal/tenants/:id/entitlements/recompute` | ENT-I1b | Trigger full 5-step recompute; body ignored, cause always `manual_recompute` | `EntitlementHandler.Recompute` |
| `GET /api/v1/internal/tenants/:id/plans/current` | ENT-I2 | Get the tenant's current plan definition | `PlansHandler.GetCurrentPlan` |
| `POST /api/v1/internal/tenants/:id/entitlements/drawdown` | ENT-I3 | Record a quota drawdown (idempotent via `request_id`) | `AddonHandler.RecordDrawdownInternal` |

### Tenant routes — `/api/v1/tenants/:id/`

Gateway identity headers (the JWT is validated at the gateway, not here) — tenant sees only its own entitlements.

| Method & Full Path | Ref | Purpose | Handler |
|---|---|---|---|
| `GET /api/v1/tenants/:id/entitlements` | ENT-T1 | Get latest effective set (gateway identity headers; `tenantAdminRequired`: `x-tenant-id` = `:id`, role `tenant_owner` or `tenant_admin`) | `EntitlementHandler.GetEffectiveSetTenant` |

### Operator routes — `/api/v1/operator/tenants/:id/`

Gateway identity headers (`ProtectedMiddlewares`: `x-user-id` + `x-tenant-id` required; the JWT is validated at the gateway, not here) with role `platform_operator` (`operatorRequired`). Override changes are recorded in `entitlement_override_history`; override, trial and shortfall changes also write AL-5 audit entries.

**Effective set read**

| Method & Path | Ref | Purpose | Handler |
|---|---|---|---|
| `GET /api/v1/operator/tenants/:id/entitlements` | — | Read the tenant's computed effective set; same `EffectiveSetResponse` as ENT-I1/ENT-T1; read-only, no recompute, no audit entry (HLD §11.4) | `EntitlementHandler.GetEffectiveSetOperator` |

**Overrides (`/api/v1/operator/tenants/:id/entitlements/overrides`)**

| Method & Path | Ref | Purpose | Handler |
|---|---|---|---|
| `GET /entitlements/overrides` | ENT-O1 | List all active overrides for a tenant | `OverrideHandler.List` |
| `GET /entitlements/overrides/:limitKey` | ENT-O1 | Get a single active override | `OverrideHandler.Get` |
| `PUT /entitlements/overrides/:limitKey` | ENT-O1 | Set or update an override | `OverrideHandler.Set` |
| `DELETE /entitlements/overrides/:limitKey` | ENT-O2 | Remove an override | `OverrideHandler.Remove` |
| `GET /entitlements/overrides/:limitKey/history` | ENT-O1 | Full override lifecycle history | `OverrideHandler.History` |

**Trial profile (`/api/v1/operator/tenants/:id/entitlements/trial-profile`)**

| Method & Path | Ref | Purpose | Handler |
|---|---|---|---|
| `PUT /entitlements/trial-profile` | ENT-O3 | Assign or update trial profile | `TrialHandler.AssignProfile` |
| `GET /entitlements/trial-profile` | ENT-O3 | Get current trial assignment | `TrialHandler.GetAssignment` |
| `DELETE /entitlements/trial-profile` | ENT-O3 | Purge all trial data for a tenant | `TrialHandler.PurgeTrial` |

**Trial overrides (`/api/v1/operator/tenants/:id/entitlements/trial-overrides`)**

| Method & Path | Ref | Purpose | Handler |
|---|---|---|---|
| `GET /entitlements/trial-overrides` | ENT-O4 | List trial-scoped limit overrides | `TrialHandler.ListOverrides` |
| `PUT /entitlements/trial-overrides/:limitKey` | ENT-O4 | Set a trial-scoped override | `TrialHandler.SetOverride` |
| `DELETE /entitlements/trial-overrides/:limitKey` | ENT-O4 | Remove a trial-scoped override | `TrialHandler.RemoveOverride` |

**Addons & shortfalls (`/api/v1/operator/tenants/:id/entitlements/addons`)**

| Method & Path | Ref | Purpose | Handler |
|---|---|---|---|
| `GET /entitlements/addons` | ENT-O5 | List all addon packs (optionally by `limit_key`) | `AddonHandler.List` |
| `POST /entitlements/addons` | ENT-O5 | Grant a new quota addon pack | `AddonHandler.Add` |
| `DELETE /entitlements/addons/:addonId` | ENT-O5 | Revoke an addon pack | `AddonHandler.Remove` |
| `GET /entitlements/addons/drawdowns` | ENT-O5 | List drawdown records | `AddonHandler.ListDrawdowns` |
| `GET /entitlements/addons/shortfalls` | ENT-O6 | One tenant's shortfalls (optionally by `status`) | `ShortfallHandler.List` |
| `PATCH /quota-addon-shortfalls/:shortfall_id` | ENT-O7 | `under_review`, or resolve with an ENT-D11 `resolution`; `If-Match` | `ShortfallHandler.Resolve` |

| Method & Full Path | Ref | Purpose | Handler |
|---|---|---|---|
| `GET /api/v1/operator/quota-addon-shortfalls` | ENT-O6 | Shortfalls across tenants (`status`, `limit`, `cursor`) | `ShortfallHandler.ListAllTenants` (`list_shortfalls_all_tenants`, SECURITY DEFINER) |

**Plans (`/api/v1/operator/plans`)**

| Method & Full Path | Purpose | Handler |
|---|---|---|
| `GET /api/v1/operator/plans` | List all cached plan codes | `PlansHandler.ListPlans` |
| `POST /api/v1/operator/plans/:planCode/refresh` | Trigger manual catalog refresh for a plan | `PlansHandler.RefreshCatalog` |

### Health & observability (root)

| Method & Path | Purpose |
|---|---|
| `GET /healthz` | Always `200 {"status":"ok"}` (Helm startup probe) |
| `GET /livez` | `503` when the AL-5 audit runner is not alive (`auditRunner.Alive()`); `200` when no runner (no `AUDIT_LOG_BASE_URL`). The Helm liveness probe |
| `GET /readyz` | Readiness probe: Postgres healthy, Valkey ping, outbox runner ready |
| `GET /asyncapi.yaml` | Serve embedded `api/asyncapi.yaml` (always) |
| `GET /asyncapi` | AsyncAPI HTML viewer (when `DOCS_ENABLED=true`) |
| `GET /metrics` | Prometheus metrics (on `METRICS_PORT`, separate mux) |

## Caching (Valkey, `internal/adapter/outbound/valkey/cache.go`)

Cache is **advisory only** (CACHE-1). Every cache error falls through to Postgres — never fails the business operation.

### Key patterns and TTLs

All keys are derived by the functions in `valkey/cache.go`. Use these exact strings for SCAN patterns in runbooks.

| Key pattern | TTL | Function | Purpose |
|------------|-----|---------|---------|
| `ent:tenant:{tenant_id}` | 5 min | `effectiveSetKey` | Latest effective set (GetEffectiveSet fast path) |
| `ent:plans:{plan_code}` | 10 min | `planKey` | Plan definition cache (CatalogService read-through) |
| `quota:tenant:{tenant_id}:llm_token_quota_monthly` | 32 days | `quotaCeilingKey` | **Authoritative** Gateway token ceiling; this service is its only writer (ENT-INV-8, UM-OQ-1). Value `V + Sc` (ENT-D13a) or the sentinel `unlimited` (ENT-D13c). `SET` after every recompute that writes and by monthly `quota-reset` (ENT-D13b); `SET NX` + `EXPIRE` refresh by no-op recomputes outside a tx (R-1), except an ENT-I1b (`manual_recompute`) no-op, which `SET`s (rev 1.62); `DEL` only when Core no longer knows the tenant (F1). Writes retried 3× and counted (ENT-D13d) |
| `quota:usage:{tenant_id}:{limit_key}:{YYYY-MM}` | Set by the Rate Limit Service (writer); Entitlements sets none | `usageCounterKey` | Per-period usage counter; incremented by the Rate Limit Service; month M−2 deleted by the quota-reset reconciler (M−1 kept for Usage & Metering, UM-OQ-6) |

**TTL rationale:** `quotaCeilingTTL = 32 * 24 * time.Hour` — slightly longer than a billing month to tolerate clock skew on the first request of a new period (ENT-D13).

### Cache invariants (CACHE-1..2)

- **CACHE-1** — Cache is advisory. A miss, timeout, or Valkey outage always falls through to Postgres. Never fail a business operation on a cache error.
- **CACHE-2** — `SetEffectiveSet` is called after every successful snapshot write (Recompute). The key is the same as `GetEffectiveSet`'s key — cache stays warm after every write.

### ENT-D13: Quota ceiling key

After every `Recompute` that commits a new snapshot, `writeQuotaCeiling` SETs `quota:tenant:{tenant_id}:llm_token_quota_monthly` to `V + Sc`: the effective value plus the covered drawdown tokens of the current counter segment (the UTC month, or from a conversion counter reset, ENT-D13e). Unlimited is written as the string `unlimited`. The Rate Limit Service enforces against this key and **refuses a tenant whose key is missing** (fail-closed, ENT-RISK-1), so a missing key is a fault, never "unlimited". If `Sc` cannot be read the write is skipped rather than publishing `V` alone. Only `llm_token_quota_monthly` has a ceiling key.

### DeleteUsageCounters

The `quota-reset` reconciler calls `Cache.DeleteUsageCounters(ctx, limitKey, clearedPeriod(now))` (month M−2, UM-OQ-6) which uses Redis `SCAN MATCH quota:usage:*:{limitKey}:{period} DEL` to atomically clear all tenants' stale usage counters at billing period rollover — no tenant enumeration from Postgres needed.

## Events

### Produced

| Event type | Schema | Trigger | Topic |
|-----------|--------|---------|-------|
| `tenant_entitlements_changed` | `internal/adapter/outbound/eventbus/schemas/tenant_entitlements_changed.json` | Every successful `Recompute` that writes a new snapshot version | SNS `entitlement-events` (`SNS_TOPIC_ENTITLEMENTS_ARN`) |

The wire type (envelope `type`, SNS `EventType` attribute, Glue schema name) is `tenant_entitlements_changed`; subscription filters use `{"EventType": ["tenant_entitlements_changed"]}`, never the PascalCase AsyncAPI message name. Envelope actor `commercial-system`. Payload fields: `tenant_id`, `version`, `cause`, `computed_at` (required), `changed_keys`, `previous_version`. Full schema: `api/asyncapi.yaml` → `TenantEntitlementsChangedPayload`.

Schema governance: `api/asyncapi.yaml` is the design-time source of truth. Schemas in `eventbus/schemas/*.json` are embedded via `//go:embed` in the `ValidatingCodec` and must be pre-registered in Glue Schema Registry (resolved once at startup via `GetSchemaByDefinition`).

### Consumed

| Queue env var | Queue name | Consumer struct | Event types handled |
|---|---|---|---|
| `SQS_BILLING_ENTITLEMENTS_QUEUE_URL` | `billing-entitlements-q` | `BillingEventConsumer` | `TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated` → decoded into per-type structs (B-5; undecodable → DLQ), Recompute(billing_event); `TenantQuotaAddOnChanged{reason:purchase}` → ApplyBillingPurchase (E-1; `billing_ref` held by another tenant → `billing_ref_conflict_total`, ack, B-8); `TenantQuotaAddOnChanged{reason:refund}` → ApplyBillingRefund (C-5 / BL-OQ-23; idempotent on `billing_ref` = refund_id via `quota_addon_refunds`, F-3; refund_id held by another tenant or reused for another purchase → `billing_ref_conflict_total{reason=refund_ref_other_tenant|refund_ref_other_purchase}`, ack) |
| `SQS_TENANT_ENTITLEMENTS_QUEUE_URL` | `tenant-entitlements-q` | `TenantEventConsumer` | `TenantIdentityProvisioned`, `TenantSubscriptionUpdated`, `TenantSuspended`, `TenantReactivated` (source=operator), `TrialExpired` → Recompute; `TenantMembershipsPurged`, `TenantConverted`, `TenantOffboarded` → handleOffboard (Recompute + optional PurgeTrial; `TenantMembershipsPurged` also forfeits add-on packs, E-9) |
| `SQS_CATALOG_ENTITLEMENTS_QUEUE_URL` | `catalog-entitlements-q` | `CatalogConsumer` | `PlanCatalogChanged` (field `code`) → Valkey `InvalidatePlan` + Temporal fan-out when wired. Validated against `inbound_plan_catalog_changed.json` (`consumedSchemaFiles`; required `code`, `change_type`, `feature_set`, enums open); AsyncAPI `consumePlanCatalogChanged` (1.8.0) |
| `SQS_MEMBERSHIP_ENTITLEMENTS_QUEUE_URL` | `membership-entitlements-q` | `MembershipConsumer` | `TenantMembershipsPurged` → forfeit add-on packs (E-9) + Recompute; `TenantStateChanged` → Recompute when cause is `TrialReactivated` (E-3), a Billing subscription cause (`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue` — B-3, settles the Billing/Core race), or plan/status changed (published after O&M commit via transactional outbox, so I-17 reflects the new state); a recompute that gets I-17 `TENANT_NOT_FOUND` is acked with a WARN |

Concurrency per queue: `SQS_{BILLING,TENANT,CATALOG,MEMBERSHIP}_CONCURRENCY` (Helm 2). Each queue has a `-dlq` with `maxReceiveCount = 5` RedrivePolicy. `platform-events` forwards at `SQS_MAX_RECEIVE_COUNT` 4 (one below the RedrivePolicy). Idempotency via `processed_events` / `inbox.Store.Process`.

**All consumers:**
- Dedup: `processOnce` / `ackUnknown` from `consumer/dedup.go`; `InboxRepository.ProcessOnce` claims and applies in one tx.
- DLQ: via `events.WithDLQForwarding` in `sqspipeline.NewConsumer`.
- Glue framing: `sqspipeline.NewConsumer` adds `events.WithConsumerCodec(events.GlueDecodeCodec{})` — strips the 18-byte Glue header from envelopes carrying `dataschema` (B-1). Without it every Glue-framed message is retried and dead-lettered.
- Schema validation: `sqspipeline.Handler` validates inbound payloads with `ValidatingCodec.ValidateConsumed(queue, eventType)` against the queue's `consumedSchemaFiles` entry (`eventbus/validating_codec.go`; per queue because `TenantReactivated` has two producers); rejects with `consumed_event_rejected_total{reason="schema_violation"}` and forwards to DLQ on first delivery (B-4). Unregistered types pass (forward-compat).
- Unknown event types: acked via `ackUnknown` (forward-compat); counted in `unknown_event_acknowledged_total`.

## Event schema registration

Every new event type produced by this service needs:
1. A JSON Schema Draft-07 file in `internal/adapter/outbound/eventbus/schemas/`.
2. An entry in `api/asyncapi.yaml`.
3. Pre-registration in AWS Glue Schema Registry (the `GlueCodec` resolves the version UUID by definition at startup — a missing registration is a startup failure, not a runtime error).
