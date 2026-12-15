# Architecture

Clean Architecture / Ports-and-Adapters — dependencies point inward; `core/domain` imports nothing external; `cmd/server/main.go` (HTTP API + SQS consumers), `cmd/reconciler/main.go` (CronJob dispatcher), `cmd/worker/main.go` (Temporal worker), `cmd/migrate/main.go` (schema migration), `cmd/expiry/main.go` (starts the expiry Temporal workflow), and `cmd/catalog-refresh/main.go` (Catalog re-fetch + Temporal fan-out) are the six composition roots.

## Package Layout

```
commercial-entitlements/
├── cmd/
│   ├── server/
│   │   ├── main.go           # HTTP + 4 SQS consumers + outbox runner + AL-5 audit runner; one app pool
│   │   │                     # (GUCProvider = pgadapter.TenantGUCProvider, RLS-1); readiness/liveness pingers
│   │   ├── wiring.go         # buildTopicPublisher / buildTopicCodec (SNS + Glue codec per topic)
│   │   ├── config.go         # loadShortfallConfig (SHORTFALL_* env vars, ENT-D12)
│   │   ├── hooks.go          # installOTelHooks (gincommon.SpanRefFromContext extractor, gincommon.StartSpan consumer spans)
│   │   ├── identity.go       # APP_ENV/ENVIRONMENT resolution helper
│   │   └── swagger_info.go   # swag annotation entry point for `make swag`
│   ├── reconciler/
│   │   ├── main.go           # CronJob dispatcher; --job=<name> (or RECONCILER_JOB); BYPASSRLS system pool;
│   │   │                     # RECONCILER_TIMEOUT 15m; Valkey; AL-5 enqueue for the expiry jobs; Pushgateway push
│   │   ├── identity.go
│   │   └── jobs/
│   │       ├── jobs.go       # jobs.Func, jobs.Result, jobs.Context (all deps)
│   │       ├── override_expiry.go
│   │       ├── addon_expiry.go  # delegates to AddonService.ExpireDueAddons (ENT-D8); sets deferral gauges
│   │       ├── outbox_prune.go
│   │       ├── processed_events_prune.go
│   │       ├── quota_reset.go   # SCAN+DEL usage counters M−2 + ceiling refresh (ENT-D13)
│   │       ├── catalog_refresh.go  # hourly: recompute tenants of changed plans (option A, no Temporal)
│   │       └── shortfall_report.go # hourly, read-only: BacklogStats → shortfall backlog gauges (SHORTFALL_REVIEW_DAYS)
│   ├── worker/
│   │   └── main.go           # Temporal worker: CatalogFanoutWorkflow + ExpiryFanoutWorkflow (system pool)
│   ├── migrate/
│   │   └── main.go           # pgadapter.MigrateSchema (MIGRATION_DATABASE_URL); Helm pre-install/pre-upgrade Job
│   ├── expiry/
│   │   └── main.go           # starts ExpiryFanoutWorkflow on Temporal (not used by Helm)
│   └── catalog-refresh/
│       └── main.go           # re-fetches cached plan codes from Catalog, starts CatalogFanoutWorkflow per plan
├── internal/
│   ├── core/
│   │   ├── domain/           # entities, value objects, DomainError; NO external deps
│   │   │   ├── entitlement.go  # EffectiveSet, EntitlementState, LimitKey, LimitValue (+AddonBalance), KnownLimitKeys
│   │   │   ├── plan.go         # Plan, TrialProfileLimits, ModelTier
│   │   │   ├── addon.go        # QuotaAddon, QuotaAddonDrawdown, PackDraw, QuotaAddonRefund, QuotaAddonStatus
│   │   │   ├── override.go     # Override, OverrideHistory
│   │   │   ├── shortfall.go    # Shortfall, ShortfallStatus, ShortfallResolution, owner, ShortfallStats (ENT-D11)
│   │   │   ├── snapshot.go     # EntitlementSnapshot, EffectiveSetCause constants
│   │   │   ├── trial.go        # TenantTrialAssignment, TrialEntitlementOverride, TrialProfile
│   │   │   ├── quota_ceiling.go # TokenCeiling, MonthStart, CeilingSegment, UsagePeriod (ENT-D13)
│   │   │   ├── event.go        # DomainEvent, EventType, TenantEntitlementsChangedPayload, CommercialSystemActor,
│   │   │   │                   # InboundBilling*Event, InboundTenantEvent, InboundMembershipEvent,
│   │   │   │                   # InboundTenantStateChangedEvent (EVT-10)
│   │   │   ├── event_helpers.go # NewTenantEvent constructor
│   │   │   └── errors.go       # sentinel errors (ErrSnapshotNotFound, ErrOptimisticLockConflict, …)
│   │   ├── port/             # interfaces required by the core
│   │   │   ├── inbound.go      # EffectiveSetService, OverrideService, AddonService, TenantForgetter,
│   │   │   │                   # AddonForfeiter, ShortfallService, CatalogService, TrialService + request types
│   │   │   ├── outbound.go     # SnapshotRepository, OverrideRepository, AddonRepository, RefundRepository,
│   │   │   │                   # DrawdownRepository, CounterResetRepository, ShortfallRepository, TrialRepository,
│   │   │   │                   # CatalogCacheRepository, AddonSettler, IAMClient, TemporalStarter, Cache,
│   │   │   │                   # TxRunner, EventPublisher, AuditRecorder (+AuditEntry), Inbox, IdempotencyRepository
│   │   │   ├── context.go      # WithTenantID, WithTx, WithEventPublisher, WithAuditRecorder, SpanContext,
│   │   │   │                   # SetSpanContextExtractor, SetConsumerSpanFunc, WrapConsumerSpan
│   │   │   └── logger.go       # Logger, SlogStyleLogger, NopLogger, SetTraceExtractor
│   │   └── service/          # use cases; may import only the metrics adapter (`observability`)
│   │       ├── effective_set.go  # Recompute 5-step merge pipeline; ENT-INV-6 no-op guard; GetEffectiveSet; ForgetTenant
│   │       ├── quota_ceiling.go  # ENT-D13 ceiling write/refresh (CeilingSources), ResetConversionCounter (ENT-D13e)
│   │       ├── catalog.go        # CatalogService — Valkey read-through over IAMClient (CAT-I2a, CAT-I2 fallback)
│   │       ├── addon.go          # AddonService — drawdown (ENT-INV-3), FIFO, shortfalls (ENT-D11), expiry (ENT-D8),
│   │       │                     #   Billing purchase/refund, forfeit at purge
│   │       ├── override.go       # OverrideService
│   │       ├── override_audit.go # AL-5 entries for override / trial-override changes
│   │       ├── trial.go          # TrialService
│   │       └── helpers.go        # validateLimitKey
│   └── adapter/
│       ├── inbound/
│       │   ├── http/             # Gin handlers, DTOs
│       │   │   ├── router.go           # single source of truth for route table
│       │   │   ├── dto.go              # request/response shapes
│       │   │   ├── errors.go           # HandleError: DomainError → platform-gincommon problem type / validation entry
│       │   │   ├── codes.go            # errorCode + type-name constants (docs/errors.md)
│       │   │   ├── middleware.go       # internalServiceRequired, readOnlyCallers, drawdownCallerRequired,
│       │   │   │                       #   operatorRequired, tenantAdminRequired, tenantIDGate, principalFromXFCC
│       │   │   ├── entitlement_handler.go  # GetEffectiveSetInternal/Tenant, Recompute
│       │   │   ├── override_handler.go     # List/Get/Set/Remove/History
│       │   │   ├── addon_handler.go        # List/Add/Remove/ListDrawdowns/RecordDrawdownInternal
│       │   │   ├── shortfall_handler.go    # List, ListAllTenants, Resolve
│       │   │   ├── trial_handler.go        # AssignProfile/GetAssignment/PurgeTrial, trial overrides
│       │   │   ├── plans_handler.go        # GetCurrentPlan, ListPlans, RefreshCatalog
│       │   │   ├── asyncapi.go             # AsyncAPI HTML viewer (/asyncapi)
│       │   │   └── swagger_initializer.go, swagger_theme.go
│       │   ├── consumer/
│       │   │   ├── billing_consumer.go     # billing-entitlements-q
│       │   │   ├── tenant_consumer.go      # tenant-entitlements-q
│       │   │   ├── catalog_consumer.go     # catalog-entitlements-q (Valkey plan invalidation + Temporal fan-out)
│       │   │   ├── membership_consumer.go  # membership-entitlements-q: TenantMembershipsPurged,
│       │   │   │                           #   TenantStateChanged (TrialReactivated E-3; Billing causes B-3; EVT-10)
│       │   │   └── dedup.go               # processOnce / ackUnknown over port.Inbox
│       │   └── sqspipeline/
│       │       ├── consumer.go            # EnvForQueue defaults, NewConsumer (+GlueDecodeCodec, B-1), Handler, RequireDLQ
│       │       └── tracing.go             # InstallTracingHooks
│       ├── outbound/
│       │   ├── postgres/
│       │   │   ├── db.go                  # withPool, TxRunner (+ WithAuditRecorder), wrapConnErr, DSNFromEnv,
│       │   │   │                          #   MigrationDSNFromEnv, SystemDSNFromEnv, SystemPoolConfig
│       │   │   ├── tenant_guc.go          # TenantGUCProvider, bindTenant (set_config on a joined inbox tx)
│       │   │   ├── snapshot_repository.go
│       │   │   ├── override_repository.go
│       │   │   ├── addon_repository.go    # AddonRepository + DrawdownRepository
│       │   │   ├── refund_repository.go   # quota_addon_refunds ledger (F-3)
│       │   │   ├── counter_reset_repository.go # quota_counter_resets (ENT-D13e)
│       │   │   ├── shortfall_repository.go # incl. list_shortfalls_all_tenants (ENT-O6), BacklogStats (shortfall-report)
│       │   │   ├── trial_repository.go
│       │   │   ├── catalog_cache_repository.go
│       │   │   ├── idempotency_repository.go  # InboxRepository (platform-events inbox.Store)
│       │   │   ├── migrate.go             # MigrateSchema (outbox + auditoutbox ApplySchema, then domain migrations)
│       │   │   ├── logger_adapter.go
│       │   │   └── migrations/            # 000001_initial_schema … 000012_app_role_delete_grants {up,down}.sql
│       │   ├── valkey/
│       │   │   └── cache.go               # all cache key patterns, TTLs, ceiling writes, DeleteUsageCounter(s)
│       │   ├── eventbus/
│       │   │   ├── publisher.go           # transactional outbox Enqueue
│       │   │   ├── codec.go               # NoopCodec, EventSource constant
│       │   │   ├── glue_codec.go          # GlueCodec — startup schema resolution via GetSchemaByDefinition
│       │   │   ├── validating_codec.go    # ValidatingCodec (embedded schemas/*.json; consumedSchemaFiles per queue)
│       │   │   └── schemas/               # 1 produced + 6 consumed JSON Schemas (//go:embed)
│       │   ├── usagemetering/
│       │   │   └── client.go              # USAGE_METERING_BASE_URL: UM-I2 settlement before pack expiry (ENT-D8); timed (dependency_request_seconds)
│       │   ├── iamclient/
│       │   │   └── client.go              # IAM_CATALOG_BASE_URL (iam-catalog-admin: FetchPlan, FetchAllPlans) +
│       │   │                              #   IAM_ORG_BASE_URL (iam-org-membership: FetchTenantSubscription); Istio mTLS, no API key;
│       │   │                              #   sends the commercial-system identity headers (x-tenant-id: tenant for I-17, nil UUID for Catalog);
│       │   │                              #   every call timed by commercial_entitlements_dependency_request_seconds
│       │   ├── auditrecorder/
│       │   │   └── recorder.go            # AL-5 outbox mode: Enqueuer → pending_audit_entries; LoadConfig
│       │   │                              #   (AUDIT_LOG_BASE_URL, AUDIT_LOG_TIMEOUT_MS), SourceService, NewClient
│       │   └── metrics/
│       │       ├── registry.go            # all commercial_entitlements_* collectors
│       │       └── business.go            # Inc*/Observe*/Set* helpers (incl. ObserveDependency, SetShortfallBacklog)
│       └── temporal/
│           ├── activities.go              # ListTenantsByPlan, RecomputeEntitlements, ExpireOverrides, ExpireAddons
│           ├── catalog_fanout_workflow.go # CatalogFanoutWorkflow + ExpiryFanoutWorkflow
│           └── starter.go                 # TemporalStarter adapter (StartCatalogFanout, StartExpiryFanout)
├── api/
│   ├── asyncapi.yaml                      # AsyncAPI 3.0 — entitlement-events topic + billing/tenant/membership queues
│   └── embed.go
├── deploy/
│   ├── helm/
│   │   ├── Chart.yaml  values.yaml  values-dev.yaml  values-staging.yaml  values-prod.yaml
│   │   ├── files/platform-audit.rules.yml
│   │   └── templates/                     # deployment, service, serviceaccount, hpa, pdb, secret,
│   │                                      #   cronjobs (7 reconciler jobs), migrate-job (pre-install/upgrade hook),
│   │                                      #   authz-policy, network-policy, httproute/ingress, securitypolicy,
│   │                                      #   backendtrafficpolicy, publicresolve, servicemonitor, prometheusrule(s)
│   ├── observability/                     # alert rules (+ app-alerts.test.yml, make alerts-test), SLO rules, dashboards (Prometheus namespace `observability`)
│   └── aws-iam/                           # IAM policy for SNS/SQS/Glue
├── tools/swaggerproblem/                 # `make swag` step: merges gincommon's Swagger 2.0 ProblemDetails contract into docs/swagger/
├── test/
│   ├── unit/  postgres/  integration/  e2e/  helm/   # see Makefile TEST_*_PKGS
│   └── dbseed/
├── docs/swagger/                          # generated by `make swag` from handler annotations (+ tools/swaggerproblem)
├── Dockerfile  docker-compose.yml  Makefile  go.mod  .golangci.yml  .go-arch-lint.yml
```

## Shared Library Dependencies

```go
require (
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2   v2.10.2
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2      v2.5.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2    v2.2.1
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit          v0.1.3
    go.temporal.io/sdk                                         v1.52.0
)
```
Go `1.27.5` (`go.mod`).

**`platform-audit` (outbox mode):** AL-5 Audit Log entries are enqueued by `auditoutbox.Enqueuer` into `pending_audit_entries` on the business transaction (`port.AuditRecorder`, injected by `postgres.TxRunner.WithAuditRecorder`) and delivered at-least-once by `auditoutbox.Runner` in `cmd/server` on the **app pool** (`pending_audit_entries` has no RLS; 000012 grants the app role UPDATE/DELETE, which `NewRunner` checks; `CheckEnqueueAccess` at startup). `auditrecorder.LoadConfig`: `AUDIT_LOG_BASE_URL` (unset → delivery disabled, entries still enqueued), `AUDIT_LOG_TIMEOUT_MS` (5000); client `SourceService` `commercial-entitlements`, `CallerDomain: audit.CallerDomainCommercial`, system actor `audit.CommercialSystemActor()`. The reconciler wires only the enqueuer (`wireAuditRecorder`) for `addon-expiry` and `override-expiry`; the server's runner delivers. `postgres.MigrateSchema` runs `auditoutbox.ApplySchema` after `outbox.ApplySchema`.

**`platform-gincommon` integration:** `NewRouter` chains `gincommon.ObservabilityMiddlewares` (`PanicRecovery → RequestID → Tracing → CorrelationHeaders → Metrics → Logging → Timeout`, 30s). `gincommon.ProtectedMiddlewares` (`RequireAuth`: gateway identity headers `x-user-id` + `x-tenant-id`, no JWT parsing; + request context) applies to the `/api/v1/tenants/:id` (ENT-T1) and `/api/v1/operator` groups; the `/api/v1/internal` group uses `internalServiceRequired` + `readOnlyCallers` (mTLS principal only via X-Forwarded-Client-Cert, no JWT, no `x-service-token`). `ServiceName` from `APP_NAME` (default `commercial-entitlements`). `/metrics` on `METRICS_PORT` (9090) via `gincommon.MetricsHandler()`.

**`platform-pgcommon` integration:**
- `NewPool` + `ConfigFromEnv`. `GUCProvider = postgres.TenantGUCProvider` — binds the tenant recorded by `port.WithTenantID` as `app.tenant_id` **transaction-locally** (`SET LOCAL`) on every checkout; `tenantIDGate` and every tenant-taking service method record it; `RunInTx`/repositories bind a joined inbox tx (`bindTenant`). Never session-scoped (RLS-1/RLS-6).
- Writes in `pgcommon.RunInTx` via `TxRunner`; consumer dedup in `inbox.Store.Process`'s own tx.
- Error mapping: `IsUniqueViolation`, `IsDeadlock`, `IsSerializationFailure`, `IsPoolClosed`.
- Pools: `cmd/server` and `cmd/catalog-refresh` use only the app pool (`DATABASE_URL`, RLS); `cmd/reconciler` and `cmd/worker` use only the BYPASSRLS system pool (`SYSTEM_DATABASE_URL`, `SystemPoolConfig`, no GUC provider); `cmd/migrate` uses `MIGRATION_DATABASE_URL` (falls back to the app DSN).

**`platform-events` integration:**
- **Publish:** single-topic `events.Publisher` via `events.NewSNSPublisher` wired to `SNS_TOPIC_ENTITLEMENTS_ARN` (topic `entitlement-events`). Wire event type (envelope type, SNS `EventType` attribute, Glue schema name) is `tenant_entitlements_changed`.
- **Enqueue:** `eventbus.Publisher.Enqueue` writes to `outbox_events` via `outbox.EnqueueOrdered`; never a hand-rolled INSERT. Envelope actor `commercial-system` (`domain.CommercialSystemActor`).
- **Consume:** every SQS consumer built by `sqspipeline.NewConsumer` (`events.NewSQSConsumerWithClient` + `events.GlueDecodeCodec{}` + `events.WithDLQForwarding`), queue URL `SQS_*_ENTITLEMENTS_QUEUE_URL`, concurrency `SQS_*_CONCURRENCY`. Consumer dedup via `processed_events` / `inbox.Store.Process`.
- **Prune:** `outbox.Runner.PrunePublished` (outbox-prune job) and `inbox.Store.Prune` (processed-events-prune job), both on the reconciler's system pool.

## Dependency Rules (`go-arch-lint`, `.go-arch-lint.yml`)

| Component (paths) | May depend on |
|-----------|---------------|
| `domain` (`internal/core/domain`) | nothing internal |
| `port` (`internal/core/port`) | `domain` |
| `service` (`internal/core/service`) | `domain`, `port`, `observability` |
| `observability` (`internal/adapter/outbound/metrics`) | `domain` |
| `adapters_inbound` (`inbound/http`, `inbound/consumer`) | `service`, `port`, `domain`, `observability`, `apispec` |
| `inbound_pipeline` (`inbound/sqspipeline`) | `adapters_inbound`, `port`, `domain`, `observability` |
| `adapters_outbound` (`postgres`, `valkey`, `eventbus`, `iamclient`, `usagemetering`, `auditrecorder`) | `port`, `domain`, `eventschema`, `observability` |
| `eventschema` (`eventbus/schemas`), `apispec` (`api`), `docs_swagger` | nothing internal |
| `temporal` (`internal/adapter/temporal`) | `domain`, `port`, `service` |
| `reconciler_jobs` (`cmd/reconciler/jobs`) | `domain`, `port`, `observability` |
| `cmd` (all six `cmd/*`) | everything above |

`test`, `scripts`, `deploy`, `tools` and `*_test.go` are excluded; `deepScan: false` (import-level checks only).

**Critical rule:** nothing in `internal/core/*` may import `internal/adapter/*` except `core/service` → `observability` (metrics; business-outcome counters at point of outcome).

## Temporal Fan-out

Temporal is optional and **not** the Helm path for catalog changes or expiry:
1. `CatalogConsumer` receives `PlanCatalogChanged` (field `code`) → `Cache.InvalidatePlan` (Valkey `ent:plans:{code}`; `plan_catalog_cache` is not touched) → `CatalogService.FanoutCatalogRefresh`.
2. If a `TemporalStarter` is wired (`TEMPORAL_HOST_PORT` set), it starts `CatalogFanoutWorkflow`; otherwise it logs and returns nil.
3. The workflow runs `ListTenantsByPlanActivity`, then `RecomputeEntitlementsActivity` per tenant on the worker's system pool. As built it passes the cause string `CatalogFanoutWorkflow` (the workflow type), which is not an `effective_set_cause` value, so a recompute that writes would fail the enum cast — known gap.
4. `ExpiryFanoutWorkflow` (`cmd/expiry`) runs `ExpireOverridesActivity` and `ExpireAddonsActivity`.

Without Temporal, reads never recompute: the hourly `catalog-refresh` reconciler job (option A, ENT-RISK-4) recomputes the tenants of every plan whose definition changed, and `override-expiry` / `addon-expiry` CronJobs handle expiry.
