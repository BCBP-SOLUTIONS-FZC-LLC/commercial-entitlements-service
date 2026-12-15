# Operations

## Security

### Tenant Isolation — Three Layers

- **Layer 1** — Kubernetes NetworkPolicy + Istio AuthorizationPolicy (`callers.istio.enabled`: staging, prod; dev uses NetworkPolicy only): `existingCallerNamespaces` (`commercial`, `gateway`, `observability` for :9090), plus Billing and each enabled Helm `readCallers` entry (by namespace and pod labels / principal, GET ENT-I1 only), and Usage & Metering (`*-ent-i3-caller` DENY keeps ENT-I3 to it). Read callers: `llm-retrieval-generation` (ns `llm-rag`, pending Platform PL-11), `workflow-execution-service-api` and `workflow-definition-service` (ns `workflow-app`), `notification-router` and `notification-dispatcher` (ns `notification`, C-COM-3; pod labels confirmed by Notification, matched by service account and pod label).
- **Layer 2** — PostgreSQL RLS: `app.tenant_id` GUC, `ENABLE + FORCE ROW LEVEL SECURITY`. GUC bound **transaction-locally** (`SET LOCAL`) by `postgres.TenantGUCProvider` (tenant from `port.WithTenantID`) on every pool checkout. Never session-scoped (RLS-6).
- **Layer 3** — App middleware (`internalServiceRequired`, `readOnlyCallers`, `drawdownCallerRequired`, `operatorRequired`, `tenantAdminRequired`); AL-5 audit entries via platform-audit outbox mode.

### Input Validation

- `tenant_id` on path and body: validated as `uuid.UUID` at handler layer.
- `limit_key`: validated against `domain.KnownLimitKeys` map (`validateLimitKey` in `service/helpers.go`).
- `value`: overrides take a positive `int64` or `null` (= unlimited; `api_rate_limit_rps` can never be unlimited — DB CHECK + `ErrRPSCannotBeUnlimited`); addon grants need positive tokens.
- `expires_at`: validated as future timestamp when provided.
- `profile` (trial): validated against `domain.TrialProfile` ENUM.
- `cause` (recompute): validated against `domain.EffectiveSetCause` ENUM.

### Authorization Matrix

| Action | Required | Notes |
|--------|----------|-------|
| Read effective set (ENT-I1) | Internal caller (in-mesh mTLS principal) | No JWT; Billing and the ENT-I1 read callers (AI team, Workflow, Notification) admitted by mTLS principal (`BILLING_CALLER_PRINCIPAL`, `ENT_I1_READ_PRINCIPALS`) and confined to GET ENT-I1; Usage & Metering (`USAGE_METERING_CALLER_PRINCIPAL`) also admitted. `x-service-token` is not checked. |
| Trigger recompute (ENT-I1b) | Internal caller that is not read-only (Usage & Metering mTLS principal, or any non-read-only admitted principal) | |
| Set/remove overrides | Gateway identity headers, role `platform_operator` | Recorded in `entitlement_override_history` + AL-5 |
| Grant/revoke addon | Gateway identity headers, role `platform_operator`; Billing only via `TenantQuotaAddOnChanged` event | Billing HTTP is confined to GET ENT-I1 (B-2) |
| Record drawdown (ENT-I3) | Usage & Metering principal only when `USAGE_METERING_CALLER_PRINCIPAL` is set (403 otherwise) | Idempotent via request_id |
| List/resolve shortfalls | Gateway identity headers, role `platform_operator` | |
| Set trial assignment | Gateway identity headers, role `platform_operator` | |
| Catalog refresh (`POST /operator/plans/:planCode/refresh`) | Gateway identity headers, role `platform_operator`; hourly `catalog-refresh` CronJob | |
| Read own entitlements (ENT-T1) | Gateway identity headers, `x-tenant-id` = `:id`, role `tenant_owner` or `tenant_admin` | |

## Observability

### Prometheus Metrics (`internal/adapter/outbound/metrics/`)

Namespace: `commercial_entitlements_*`. Metric constructors use `gincommon.NewCounterVec`, `gincommon.NewHistogramVec`, `gincommon.NewCounter` (never raw `prometheus.New*`). Registered via `metrics.Register(appEnv)` onto `gincommon.MetricsRegisterer()`. Registry is guarded by `sync.Once` — safe to call from all binaries. Observability domain: `"commercial"` (ratified in platform-gincommon v2.7.0). Prometheus runs in Kubernetes namespace `observability` (NetworkPolicy `metricsIngress`, Pushgateway, alert rules in `deploy/observability/`) — never `monitoring`.

All metrics are Tier 3 service-specific (`commercial_entitlements_*`). Required labels `service`, `domain`, and `environment` are injected centrally by `gincommon.MetricsRegisterer()` as const labels (Rule 8). Tier 1 platform metrics (`platform_*`) are registered automatically by `events.InitMetrics()` (all binaries with outbox/consumers), `pgmetrics.InitWithIdentity()` (all binaries with a Postgres pool), and `audit.InitMetrics()` (`cmd/server` only).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `commercial_entitlements_recompute_total` | Counter | `cause`, `outcome` | Total recomputations; `outcome` ∈ `computed`\|`noop`\|`error` (`noop` = ENT-INV-6 skipped) |
| `commercial_entitlements_recompute_duration_seconds` | Histogram | `cause`, `outcome` | Wall-clock time per Recompute call |
| `commercial_entitlements_override_set_total` | Counter | `limit_key` | Override sets |
| `commercial_entitlements_override_remove_total` | Counter | `limit_key` | Override removes |
| `commercial_entitlements_override_expire_total` | Counter | — | Overrides swept by reconciler |
| `commercial_entitlements_addon_grant_total` | Counter | `limit_key` | Addon packs granted |
| `commercial_entitlements_addon_remove_total` | Counter | — | Addon packs removed by operator (ENT-O5 DELETE) |
| `commercial_entitlements_addon_expire_total` | Counter | — | Addons swept by reconciler |
| `commercial_entitlements_addon_expiry_deferrals_total` | Counter | — | Pack expiries deferred because UM-I2 settlement failed, or not attempted after three consecutive failures in the run (ENT-D8) |
| `commercial_entitlements_addon_expiry_deferred_packs` | Gauge | — | Packs past `expires_at` still active awaiting settlement; set on each `addon-expiry` run that lists due packs, pushed via the Pushgateway (`PROMETHEUS_PUSHGATEWAY_URL`) |
| `commercial_entitlements_addon_expiry_deferred_max_age_seconds` | Gauge | — | Age of the oldest deferral; alert `CommercialEntitlementsAddonExpiryDeferred` above Helm `addonExpiryDeferAlert` (6 h / 50 packs) |
| `commercial_entitlements_drawdown_total` | Counter | `limit_key`, `shortfall` | Drawdown requests; `shortfall` ∈ `yes`\|`no` |
| `commercial_entitlements_shortfall_raised_total` | Counter | `limit_key`, `status` | Shortfalls raised; `status` ∈ `auto_accepted`\|`open` |
| `commercial_entitlements_shortfall_resolve_total` | Counter | `disposition` | Operator ENT-O7 changes; `disposition` ∈ `accepted_loss`\|`entitlement_correction`\|`metering_correction`\|`billing_escalation`\|`under_review` |
| `commercial_entitlements_cache_hit_total` | Counter | `kind` | Valkey advisory cache hits |
| `commercial_entitlements_cache_miss_total` | Counter | `kind` | Valkey advisory cache misses (fell through to Postgres/IAM) |
| `commercial_entitlements_trial_assignment_total` | Counter | `profile` | Trial profile assignments/updates by operator (ENT-O3); `profile` ∈ trial_specific\|reduced_plan\|full_plan\|custom |
| `commercial_entitlements_duplicate_messages_total` | Counter | `consumer`, `event_type` | Duplicate events detected and skipped by inbox dedup layer (Tier-3 complement to Tier-1 `platform_duplicate_messages_total`) |
| `commercial_entitlements_unknown_event_acknowledged_total` | Counter | `consumer`, `event_type` | Events with no registered handler acknowledged for forward compatibility |
| `commercial_entitlements_consumed_event_rejected_total` | Counter | `consumer`, `event_type`, `reason` | Inbound SQS events rejected before reaching the domain handler; `reason=schema_violation` → ValidatingCodec check failed and message forwarded to DLQ |
| `commercial_entitlements_billing_ref_conflict_total` | Counter | `event_type`, `reason` | Billing add-on events whose `billing_ref` is already held by another tenant: `reason=purchase` (pack, B-8) or `reason=refund_ref_other_tenant` / `refund_ref_other_purchase` (refund ledger, F-3); nothing changed, event acked; drives `CommercialEntitlementsBillingRefConflict` (critical) |
| `commercial_entitlements_quota_ceiling_writes_total` | Counter | `kind`, `outcome` | ENT-D13 ceiling writes; `kind` ∈ `set`\|`refresh`\|`delete`, `outcome` ∈ `ok`\|`retried`\|`failed`; `failed` drives `EntitlementsQuotaCeilingWriteFailing` (ENT-D13d) |
| `commercial_entitlements_rls_violations_total` | Counter | `violation_type` | PostgreSQL RLS policy violations (SQLSTATE 42501 + "row-level security" message); `violation_type=cross_tenant_access`; any non-zero value is a critical compliance signal |
| `commercial_entitlements_dependency_request_seconds` | Histogram | `dependency`, `operation`, `outcome` | One outbound HTTP call: `iam-org-membership` `plan_context` (I-17), `iam-catalog-admin` `get_plan`\|`list_plans` (CAT-I2), `commercial-usage-metering` `settle_addon` (UM-I2); `outcome` ∈ `success` (2xx)\|`failure` (4xx)\|`error` (5xx, timeout, transport); `error` rate drives `CommercialEntitlementsUpstreamErrors` (Helm `upstreamErrorAlert.ratePerSecond`, 0.1) |
| `commercial_entitlements_addon_shortfalls_unresolved` | Gauge | `status` | Shortfalls awaiting a disposition; `status` ∈ `open`\|`under_review`; set by `shortfall-report` (Pushgateway) |
| `commercial_entitlements_addon_shortfalls_escalated_unresolved` | Gauge | — | Unresolved escalated shortfalls (QAS-7); alert `CommercialEntitlementsAddonShortfallEscalated` |
| `commercial_entitlements_addon_shortfalls_overdue` | Gauge | — | Unresolved shortfalls older than `SHORTFALL_REVIEW_DAYS` (7); alert `CommercialEntitlementsAddonShortfallsUnresolved` |
| `commercial_entitlements_addon_shortfall_tenants_current_period` | Gauge | — | Distinct tenants with a shortfall raised this UTC month; alert `CommercialEntitlementsAddonShortfall` above Helm `shortfallAlert.tenantsPerPeriod` (5) |

**Consumer lag** is not a service metric: platform-events emits the Tier 1 `platform_event_propagation_seconds{queue,event_type}` (creation to first receipt); `CommercialEntitlementsConsumerLag` fires when its p99 exceeds Helm `consumerLagAlert.p99Seconds` (60).

**Alerts** live in `deploy/observability/app-alerts.yml` (mirrored by `deploy/helm/templates/prometheusrule.yaml`), unit-tested by `deploy/observability/app-alerts.test.yml` (`make alerts-test`, needs `promtool`). `CommercialEntitlementsReconcilerJobFailed` covers all 7 jobs; `…ReconcilerJobStale` uses each job's interval (hourly, daily, monthly). Runbooks: `docs/observability/runbooks.md`.

**Label cardinality:** no `tenant_id`/`user_id`/`request_id`/`event_id`/`session_id` label anywhere (prohibited by standard).

**`kind` values for cache metrics:** `effective_set`, `plan`.

**`cause` values for recompute metrics:** `plan_change`, `override_change`, `addon_change`, `trial_change`, `catalog_refresh`, `billing_event`, `manual_recompute`, `tenant_lifecycle`, `shortfall_resolution`.

### Prometheus Pushgateway (reconciler)

`cmd/reconciler/main.go` pushes metrics to `PROMETHEUS_PUSHGATEWAY_URL` after each CronJob run if the env var is set (Helm: the platform Pushgateway `http://pushgateway.observability.svc.cluster.local:9091`, all environments). Groups by `cronjob=<jobName>`. The push uses a context detached from the run's deadline; a failed push only logs a warning.

### SLOs

| Endpoint | p99 target |
|----------|-----------|
| `GET /entitlements` (cache hit) | 10 ms |
| `GET /entitlements` (cache miss) | 30 ms |
| `POST /entitlements/recompute` | 100 ms |
| `POST /entitlements/drawdown` (ENT-I3) | 50 ms |
| Outbound event publish half | 1 s |
| Inbound event → snapshot fresh | 30 s |

### Tracing

`gincommon.InitTracingWithConfig` wires OTel; `cmd/server/hooks.go` (`installOTelHooks`) and `sqspipeline.InstallTracingHooks` install the hooks. `port.SetTraceExtractor` (`port/logger.go`) captures `TraceID` for log correlation. `port.SetConsumerSpanFunc` (`port/context.go`) wraps each SQS handler call in a child span linked to the event's upstream span. IAM client uses `otelhttp.NewTransport` for W3C `traceparent` injection (OBS-9).

## Reconciler Jobs

Dispatched by `cmd/reconciler --job=<name>` as Kubernetes CronJobs (`deploy/helm/templates/cronjobs.yaml`).

| Job name | CronJob | Purpose | Key dep |
|----------|---------|---------|---------|
| `override-expiry` | `commercial-entitlements-override-expiry` | `OverrideService.ExpireDueOverrides`: for each `entitlement_overrides` row with `expires_at <= now`, DELETE it, write `entitlement_override_history` {expired} and AL-5 (actor `commercial-system`), then recompute the tenant | Postgres (sysPool), AL-5 audit outbox |
| `addon-expiry` | `commercial-entitlements-addon-expiry` | Expire `quota_addons` where `status='active'` and `expires_at <= now`, oldest first, mark `status='expired'`. With `FEATURE_ADDON_EXPIRY_SETTLEMENT`, Usage & Metering settles each pack first (UM-I2); on failure the pack stays active and the next run retries (ENT-D8) | Postgres (sysPool), Usage & Metering (`USAGE_METERING_BASE_URL`, when the flag is on), AL-5 audit outbox (`pending_audit_entries`) |
| `outbox-prune` | `commercial-entitlements-outbox-prune` | Delete `outbox_events` rows older than `OUTBOX_RETENTION_DAYS` (default 8 days) | Postgres (sysPool) |
| `processed-events-prune` | `commercial-entitlements-processed-events-prune` | Delete `processed_events` rows older than `PROCESSED_EVENTS_TTL_DAYS` (default 8 days) | Postgres (sysPool) |
| `catalog-refresh` | `commercial-entitlements-catalog-refresh` | (All Job pods are labelled `app.kubernetes.io/name: commercial-entitlements-reconciler`; Catalog and Org & Membership must admit it in their NetworkPolicy.) Hourly (`15 * * * *`): fetch the catalog (`FetchAllPlans`); for each plan whose definition changed since last applied (`plan_catalog_cache`), recompute every tenant on it, then mark it applied (option A, ENT-RISK-4; no Temporal) | Catalog (`IAM_CATALOG_BASE_URL`), Org & Membership (`IAM_ORG_BASE_URL`), Postgres (BYPASSRLS), Valkey |
| `quota-reset` | `commercial-entitlements-quota-reset` | SCAN+DEL Valkey `quota:usage:*:{key}:{M−2}` at billing period rollover (ENT-D13; M−1 kept for Usage & Metering, UM-OQ-6), then rewrite (`SET`) every snapshot tenant's `quota:tenant:*` ceiling (ENT-D13b) | Valkey (`VALKEY_URL`), Postgres (BYPASSRLS reconciler pool) |
| `shortfall-report` | `commercial-entitlements-shortfall-report` | Read-only (ENT-D11, QAS-3): `ShortfallRepository.BacklogStats` counts unresolved shortfalls by status, escalated, overdue (older than `SHORTFALL_REVIEW_DAYS`) and the tenants with a shortfall this UTC month; sets the four `commercial_entitlements_addon_shortfall*` gauges, pushed to the Pushgateway | Postgres (sysPool) |

Schedules (Helm `cronjobs`): `override-expiry` `0 * * * *`, `addon-expiry` `30 * * * *`, `outbox-prune` `0 3 * * *`, `processed-events-prune` `0 4 * * *`, `quota-reset` `0 0 1 * *`, `catalog-refresh` `15 * * * *`, `shortfall-report` `45 * * * *`; `activeDeadlineSeconds` default 1200.

All reconciler jobs (including both prune jobs) use the **system pool** (`SYSTEM_DATABASE_URL`, `BYPASSRLS`, no GUC provider). `SYSTEM_DATABASE_URL` is required in non-dev environments. `addon-expiry` and `override-expiry` enqueue AL-5 entries (`wireAuditRecorder`; a failed setup only logs); the server's audit runner delivers them.

**Reconciler env vars:**
- `RECONCILER_JOB` — job name (or use `--job=` flag)
- `RECONCILER_TIMEOUT` — max wall time (default 15m)
- `RECONCILER_BATCH_LIMIT` — rows per sweep (default 500)
- `RECONCILER_STATEMENT_TIMEOUT` — Postgres statement timeout (default 2m)
- `OUTBOX_RETENTION_DAYS` — outbox retention (default 8)
- `PROCESSED_EVENTS_TTL_DAYS` — inbox retention (default 8)
- `SHORTFALL_REVIEW_DAYS` — `shortfall-report` overdue age in days (default 7)

## Deployment (`deploy/helm/`)

**Binaries per Helm release:**
- `Deployment` — `cmd/server` (HTTP + SQS + outbox + audit runner); probes: startup `/healthz`, liveness `/livez`, readiness `/readyz`
- `Job` (`pre-install,pre-upgrade` hook) — `cmd/migrate` (runs `postgres.MigrateSchema` once per release)
- `CronJob`s — `cmd/reconciler --job=<name>` (see table above). Where Istio is enforced (`callers.istio.enabled`) their pods carry `sidecar.istio.io/inject: "true"` and `sidecar.istio.io/nativeSidecar: "true"` (mTLS identity for UM-I2/CAT-I2/I-17; the native sidecar exits with the job). The migrate Job sets `sidecar.istio.io/inject: "false"`

**Schema migration:**
- `Deployment` sets `RUN_MIGRATIONS` to `not migrations.job.enabled` (`false` by default) to skip auto-migration in replicas.
- The `migrate-job.yaml` pre-upgrade hook runs `cmd/migrate` exactly once per Helm release.
- `MIGRATION_DATABASE_URL` is a **direct Postgres DSN**, bypassing PgBouncer (DDL requires direct connection — CONFIG-2).

**Health gates:**
- `/readyz` requires Postgres healthy, Valkey reachable, and outbox runner ready.
- `/healthz` always returns 200 (Helm startup probe). `/livez` is the Helm liveness probe: it fails only when the AL-5 audit runner's loop is dead or stuck (`Runner.Alive`, never on an Audit Log outage), so a stalled runner restarts the pod; 200 when delivery is off.

**Two pools:**
- **App pool** — `DATABASE_URL` via PgBouncer transaction pooling; RLS enforced; `BYPASSRLS = false`. Used by `cmd/server` (HTTP, consumers, outbox runner, audit runner) and `cmd/catalog-refresh`.
- **System pool** — `SYSTEM_DATABASE_URL` direct Postgres; `BYPASSRLS = true`; used by `cmd/reconciler` and `cmd/worker`.

## Configuration

See `.env-example` for the full list; Helm sets non-secret values in `values.yaml` `env` and secrets via `envFromSecret`. Key env vars:

| Var | Default | Notes |
|-----|---------|-------|
| `DATABASE_URL` | — (or `PG_HOST`/`PG_USER`/… via `pgcommon.ConfigFromEnv`) | App pool DSN (PgBouncer) |
| `MIGRATION_DATABASE_URL` | — (app DSN in local dev only) | Direct Postgres for migrations; required outside dev (`pgcommon.MigrationDSNFromEnvStrict` via `postgres.MigrationDSN`) |
| `SYSTEM_DATABASE_URL` (or `SYSTEM_PG_*`) | — | BYPASSRLS pool for the reconciler and the worker, read by `pgcommon.ConfigFromEnvWith` (`postgres.SystemPoolConfigFromEnv`); required in non-dev |
| `VALKEY_URL` | `localhost:6379` (Helm secret; compose `redis://redis:6379`) | Valkey cache + ENT-D13 ceiling |
| `IAM_CATALOG_BASE_URL` | — (Helm `http://iam-catalog-admin.iam.svc.cluster.local:8081`) | Catalog CAT-I2/CAT-I2a |
| `IAM_ORG_BASE_URL` | — (Helm `http://iam-org-membership.iam.svc.cluster.local:8080`) | Core I-17 plan-context |
| `IAM_CATALOG_TIMEOUT` | `10s` | Timeout for both IAM clients |
| `AUDIT_LOG_BASE_URL` | — (Helm `http://iam-audit-log.iam.svc.cluster.local:8080`) | AL-5 delivery by the server's audit runner; unset → no runner, entries stay queued |
| `AUDIT_LOG_TIMEOUT_MS` | `5000` | AL-5 client timeout |
| `TEMPORAL_HOST_PORT` | — (`localhost:7233` in `cmd/expiry`) | Temporal; optional in the server — fan-out skipped if unset (Helm `""`) |
| `TEMPORAL_TASK_QUEUE` | `ent-catalog-fanout` (Helm same) | Temporal task queue for the catalog fan-out (D-045) |
| `TEMPORAL_EXPIRY_TASK_QUEUE` | `ent-expiry-fanout` (Helm same) | Temporal task queue for the expiry fan-out (D-045) |
| `SNS_TOPIC_ENTITLEMENTS_ARN` | — | SNS topic for produced events |
| `SQS_BILLING_ENTITLEMENTS_QUEUE_URL` | — | Billing events queue (`SQS_*_CONCURRENCY` per queue, Helm 2) |
| `BILLING_CALLER_PRINCIPAL` | — (Helm sets `cluster.local/ns/billing/sa/commercial-billing` when `billingCaller.enabled`) | Billing's mTLS principal; a request whose last `X-Forwarded-Client-Cert` URI matches is admitted to the internal group and confined to GET ENT-I1 (B-2). Unset disables principal admission |
| `ENT_I1_READ_PRINCIPALS` | — (Helm sets it from the enabled `readCallers` where Istio is enforced: staging, prod) | Comma-separated mTLS principals of the other ENT-I1 read callers; each is confined to GET ENT-I1 by `readOnlyCallers` |
| `USAGE_METERING_CALLER_PRINCIPAL` | — (Helm sets `cluster.local/ns/commercial/sa/commercial-usage-metering` when `usageMeteringCaller.enabled` and Istio is enforced: staging, prod) | Usage & Metering's mTLS principal; admitted to the internal group, and when set the only caller admitted to ENT-I3, `403` otherwise (UM-OQ-3). Unset (dev) leaves ENT-I3 open to any internal caller |
| `FEATURE_ADDON_EXPIRY_SETTLEMENT` | `false` | ENT-D8: `addon-expiry` (and the Temporal `ExpireAddonsActivity`) settles each due pack through Usage & Metering UM-I2 before expiring it; requires `USAGE_METERING_BASE_URL`, and Usage & Metering's `FEATURE_ADDON_DRAWDOWN` on first (else `503 SETTLEMENT_DISABLED` → every expiry deferred) |
| `FEATURE_CONVERSION_RESET` | `true` | ENT-D13e (P-6 Option B): on `TenantConverted`, record the reset, delete the month's token counter and rewrite the ceiling with `S = 0`. Must equal Usage & Metering's value in every environment; `false` is the joint rollback state |
| `FEATURE_AUDIT_SHORTFALL_RESOLVED` | `false` | Write AL-5 `billing.token_addon.shortfall_resolved` on every shortfall disposition (ENT-D11). On once `iam-audit-log` v0.6.0 is deployed in the environment |
| `FEATURE_AUDIT_EXPIRY_DEFERRED` | `false` | Write AL-5 `billing.token_addon.expiry_deferred` on a pack's first deferral (reconciler `addon-expiry`). On once `iam-audit-log` v0.6.0 is deployed in the environment |
| `USAGE_METERING_BASE_URL` | — (Helm: `http://commercial-usage-metering.commercial.svc:8080`) | Usage & Metering API base URL (UM-I2; reconciler only) |
| `USAGE_METERING_TIMEOUT` | `30s` | Per-call UM-I2 timeout |
| `SQS_TENANT_ENTITLEMENTS_QUEUE_URL` | — | Tenant lifecycle queue |
| `SQS_CATALOG_ENTITLEMENTS_QUEUE_URL` | — | Catalog changes queue |
| `SQS_MEMBERSHIP_ENTITLEMENTS_QUEUE_URL` | — | Membership changes queue |
| `GLUE_REGISTRY_ENTITLEMENTS_NAME` | — (Helm `commercial-entitlements-events`) | Glue schema registry for event schemas |
| `SHORTFALL_TOLERANCE_TOKENS` / `_PCT` / `SHORTFALL_HIGH_VALUE_TOKENS` / `SHORTFALL_REPEAT_COUNT` / `SHORTFALL_REPEAT_WINDOW_MONTHS` | 10000 / 1 / 250000 / 2 / 3 | ENT-D11/D12 auto-accept and escalation thresholds (`cmd/server/config.go`) |
| `SHORTFALL_REVIEW_DAYS` | `7` | Reconciler `shortfall-report`: an unresolved shortfall older than this many days is overdue (`commercial_entitlements_addon_shortfalls_overdue`) |
| `PROMETHEUS_PUSHGATEWAY_URL` | — (Helm platform Pushgateway) | Reconciler metrics push |
| `RUN_MIGRATIONS` | `true` | Set `false` in Kubernetes replicas |
| `MIGRATE_TIMEOUT` | unset (no bound); Helm `migrations.job.timeout` `10m` | `cmd/migrate` cancels the run after this Go duration, below the Job's `activeDeadlineSeconds` (900), so a stuck migration closes its connection before the pod is killed |
| `DOCS_ENABLED` | `false` (`true` in values-dev) | `/swagger/*`, `/asyncapi`; startup panics without `DOCS_AUTH_TOKEN` in staging/prod |
| `APP_PORT` / `METRICS_PORT` | `8080` / `9090` | HTTP / Prometheus |
