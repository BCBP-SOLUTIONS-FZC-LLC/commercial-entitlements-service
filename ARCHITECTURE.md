# Architecture

This document describes the internal structure, dependency rules, and runtime data flows of `commercial-entitlements`.

`commercial-entitlements` is a **private Go service** (`github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements`, Go 1.27.4) deployed as a containerised microservice (HPA 2–8 replicas). It owns the **entitlement layer** of the XpertPMS commercial domain — per-tenant entitlement snapshots, quota addon packs, manual overrides, trial assignments, drawdown requests, and shortfall workflows. It is the source of truth for plan-based limits and the token ceiling consumed by Billing, Usage & Metering, the Rate Limit Service and other services. It ships as **six binaries from one image**: `cmd/server` (the full HTTP surface — internal/tenant/operator — plus four inbound SQS consumers, the transactional outbox runner, the platform-audit AL-5 runner, and an optional Temporal workflow starter), `cmd/reconciler` (a single binary dispatched by `--job=<name>`, covering 7 CronJobs), `cmd/worker` (Temporal worker for the catalog and expiry fan-out workflows), `cmd/migrate` (applies the schema once per release as a Helm pre-install/pre-upgrade hook Job), `cmd/expiry` (starts the Temporal expiry fan-out workflow), and `cmd/catalog-refresh` (re-fetches cached plans from Catalog into Postgres + Valkey and starts the Temporal catalog fan-out per plan). Helm deploys only `server`, `migrate` and the reconciler CronJobs.

**Owns:** entitlement snapshots (`entitlement_snapshots`), overrides (`entitlement_overrides`, `entitlement_override_history`), quota addons (`quota_addons`, `quota_addon_refunds`, `quota_addon_drawdown_requests`, `quota_addon_drawdowns`, `quota_addon_shortfalls`), token counter resets (`quota_counter_resets`), trial assignments (`tenant_trial_assignments`, `trial_entitlement_overrides`), applied plan definitions (`plan_catalog_cache`), inbox dedup (`processed_events`), transactional outbox (`outbox_events`, `outbox_dead_letters`), audit outbox (`pending_audit_entries`).

**Does not own:** billing subscription lifecycle, payment processing, Keycloak/IAM user management, tenant state and membership data (Core / IAM Org Membership, read via I-17), raw plan definitions (Catalog / IAM Catalog Admin — read via `IAM_CATALOG_BASE_URL`, CAT-I2), audit records (Audit Log — receives this service's AL-5 entries via `AUDIT_LOG_BASE_URL`).

---

## Layer model

The service is organised in concentric Clean Architecture layers. Inner layers have **zero knowledge** of outer layers; dependencies always point inward.

> Source: [`docs/architecture/mermaid/layer-model.mmd`](docs/architecture/mermaid/layer-model.mmd)

```mermaid
graph TD
    subgraph cmd["Composition Roots — cmd/ (six binaries, one image)"]
        server["cmd/server\nwire all deps: pgcommon.NewPool + GUCProvider = TenantGUCProvider (RLS-1, RLS-6)\nRUN_MIGRATIONS false (Helm hook owns it)\n4 SQS consumers (billing/tenant/catalog/membership-entitlements-q)\noutbox runner + platform-audit AL-5 runner\nTemporal client starter (optional, skipped when TEMPORAL_HOST_PORT unset)\ngraceful shutdown: SIGTERM → HTTP + SQS drain (≤30s) → outbox + audit runners → pool (10s)\nterminationGracePeriodSeconds=75"]
        reconciler["cmd/reconciler\n--job=<name> dispatch, 7 CronJobs:\n  override-expiry · addon-expiry\n  outbox-prune · processed-events-prune · quota-reset · catalog-refresh\n  shortfall-report (read-only backlog gauges)\nBYPASSRLS SYSTEM_DATABASE_URL pool\nRECONCILER_STATEMENT_TIMEOUT (2m)"]
        worker["cmd/worker\nTemporal workflow worker\nCatalogFanoutWorkflow · ExpiryFanoutWorkflow"]
        migrate_bin["cmd/migrate\nMIGRATION_DATABASE_URL direct\nHelm pre-install/pre-upgrade hook Job (activeDeadlineSeconds 900)"]
        expiry_bin["cmd/expiry\nstarts ExpiryFanoutWorkflow on Temporal"]
        catrefresh["cmd/catalog-refresh\nre-fetches cached plans from Catalog (IAM_CATALOG_BASE_URL)\ninto Postgres + Valkey, starts CatalogFanoutWorkflow per plan"]
    end

    subgraph adapters_in["Inbound Adapters — internal/adapter/inbound/"]
        http_h["http/\nrouter.go · middleware.go · handlers\nENT-I1/I1b/I2/I3 (internal), ENT-T1 (tenant), effective-set read + ENT-O1..O7 + plans (operator)\ninternalServiceRequired · readOnlyCallers · drawdownCallerRequired\ntenantIDGate (port.WithTenantID) · tenantAdminRequired (ENT-T1) · operatorRequired · HandleError\nserves /asyncapi.yaml from api/embed.go"]
        sqspipeline["sqspipeline/\nplatform-events GlueDecodeCodec + DLQ forwarding\nconsumed-schema validation · consumer span\nRequireDLQ fatal at startup"]
        consumer["consumer/\nbilling_consumer.go  ← billing-entitlements-q\ntenant_consumer.go   ← tenant-entitlements-q\ncatalog_consumer.go  ← catalog-entitlements-q\nmembership_consumer.go ← membership-entitlements-q\ndedup.go processOnce (inbox.ProcessOnce) / ackUnknown"]
    end

    subgraph adapters_out["Outbound Adapters — internal/adapter/outbound/"]
        postgres["postgres/\nSnapshot · Override · Addon · Drawdown · Shortfall · Trial\nCatalogCache · Refund · CounterReset · Idempotency repositories\nTxRunner · TenantGUCProvider\nOptimistic locking (record_version) (CONC-1)\nmigrations/ 000001..000014 (embedded)"]
        valkey["valkey/\nCache\neff-set: ent:tenant:{id}  TTL 300s\nplan-def: ent:plans:{code}  TTL 600s\ntoken ceiling: quota:tenant:{id}:llm_token_quota_monthly  TTL 32d\nusage-ctr: quota:usage:{id}:{key}:{period}  TTL by Rate Limit Service; M−2 deleted by quota-reset"]
        eventbus["eventbus/\nPublisher.Enqueue → outbox.Enqueue in the caller's tx (EVT-10)\nValidatingCodec (embedded schemas) · GlueCodec (commercial-entitlements-events)\nschemas/*.json embedded via go:embed"]
        iamclient["iamclient/\nClient (HTTP)\nCatalog: GET /api/v1/internal/plans[/:code] (IAM_CATALOG_BASE_URL)\nCore: GET /api/v1/internal/tenants/:id/plan-context (I-17, IAM_ORG_BASE_URL)\ncalls timed by dependency_request_seconds"]
        usagemetering["usagemetering/\nUM-I2 settlement client (HTTP)\nPOST …/usage/addon-settlements before pack expiry (ENT-D8)\ncalls timed by dependency_request_seconds"]
        auditrecorder["auditrecorder/\nplatform-audit auditoutbox.Enqueuer\npending_audit_entries in business tx (PA-INV-3)\nAL-5 client: source commercial-entitlements, caller domain commercial"]
        metrics["metrics/\nregistry.go — 28 commercial_entitlements_* Tier 3 collectors\nbusiness.go — nil-safe helpers + prewarm"]
    end

    subgraph temporal_grp["Temporal Adapter — internal/adapter/temporal/"]
        temporal["catalog_fanout_workflow.go\nactivities.go · starter.go\ncatalog + expiry fan-out workflows"]
    end

    subgraph core["Core — internal/core/"]
        service["service/\nEffectiveSetService · AddonService (drawdown, shortfalls)\nOverrideService · TrialService · CatalogService"]
        port["port/\ninbound.go — service interfaces\noutbound.go — repo/cache/publisher/inbox interfaces\ncontext.go — tenant/tx/event-publisher context keys"]
        domain["domain/\nEntitlementSnapshot · Override · QuotaAddon\nQuotaAddonDrawdown · QuotaAddonShortfall\nTenantTrialAssignment · Plan · EffectiveSet\nDomainError catalogue · InboundEvent types"]
    end

    subgraph schemas_grp["Embedded Schemas — eventbus/schemas/"]
        eventschema["tenant_entitlements_changed.json (produced)\n+ inbound_*.json (consumed)\nJSON Schema Draft-07, OPEN (additionalProperties:true, SCHEMA-1)\nDerived via schema-gov extract from api/asyncapi.yaml"]
    end

    subgraph apispec_grp["Embedded API spec — api/"]
        apispec["asyncapi.yaml · embed.go\nSingle source of truth for the event contract\nServed at /asyncapi.yaml"]
    end
```

**Rule:** `domain` ← `port` ← `service` ← `adapter` ← `cmd`. Nothing in `core/` imports `adapter/`. `.go-arch-lint.yml` lets `service` import `internal/adapter/outbound/metrics` (`observability`), but today it imports only `domain` and `port` and reports outcomes through hooks wired in `cmd`. The inbound side has two components: `adapters_inbound` (`http`, `consumer`) and `inbound_pipeline` (`sqspipeline`, which wraps every consumer's `Handle`); `cmd/reconciler/jobs` is its own component (`reconciler_jobs`: `domain`, `port`, `observability`). Enforced in CI by `go-arch-lint` (`.go-arch-lint.yml`, `deepScan: false`).

---

## Package dependency graph

> Source: [`docs/architecture/mermaid/package-dependencies.mmd`](docs/architecture/mermaid/package-dependencies.mmd)

```mermaid
graph LR
    server_cmd(["cmd/server"])
    reconciler_cmd(["cmd/reconciler"])
    jobs_cmd(["cmd/reconciler/jobs"])
    worker_cmd(["cmd/worker"])
    migrate_cmd(["cmd/migrate"])
    expiry_cmd(["cmd/expiry"])
    catrefresh_cmd(["cmd/catalog-refresh"])

    http_in(["adapter/inbound/http"])
    consumer_in(["adapter/inbound/consumer"])
    pipeline_in(["adapter/inbound/sqspipeline"])

    postgres_out(["adapter/outbound/postgres"])
    valkey_out(["adapter/outbound/valkey"])
    eventbus_out(["adapter/outbound/eventbus"])
    iamclient_out(["adapter/outbound/iamclient"])
    usagemetering_out(["adapter/outbound/usagemetering"])
    auditrecorder_out(["adapter/outbound/auditrecorder"])
    metrics_out(["adapter/outbound/metrics"])
    temporal_adp(["adapter/temporal"])

    service_core(["core/service"])
    port_core(["core/port"])
    domain_core(["core/domain"])
    apispec_a(["api"])
    docs_a(["docs/swagger"])

    server_cmd --> http_in & consumer_in & pipeline_in
    server_cmd --> postgres_out & valkey_out & eventbus_out & iamclient_out & auditrecorder_out & metrics_out
    server_cmd --> temporal_adp & service_core & docs_a
    reconciler_cmd --> jobs_cmd & consumer_in & pipeline_in
    reconciler_cmd --> postgres_out & valkey_out & eventbus_out & iamclient_out & usagemetering_out & auditrecorder_out & metrics_out & service_core
    jobs_cmd --> port_core & domain_core & metrics_out
    worker_cmd --> temporal_adp & service_core & pipeline_in
    worker_cmd --> postgres_out & valkey_out & eventbus_out & iamclient_out & usagemetering_out & metrics_out
    catrefresh_cmd --> iamclient_out & postgres_out & valkey_out & eventbus_out & pipeline_in & temporal_adp & service_core
    expiry_cmd --> temporal_adp & port_core
    migrate_cmd --> postgres_out & port_core

    http_in --> port_core & domain_core & metrics_out & apispec_a
    consumer_in --> port_core & domain_core & metrics_out
    pipeline_in --> port_core & metrics_out

    postgres_out --> port_core & domain_core & metrics_out
    valkey_out --> port_core & domain_core & metrics_out
    eventbus_out --> port_core & domain_core
    iamclient_out --> domain_core & port_core
    usagemetering_out --> port_core
    auditrecorder_out --> port_core
    metrics_out --> domain_core
    temporal_adp --> domain_core & port_core

    service_core --> port_core & domain_core
    port_core --> domain_core
```

---

## HTTP request flow — read path

> Source: [`docs/architecture/mermaid/request-flow.mmd`](docs/architecture/mermaid/request-flow.mmd)

`GET /api/v1/tenants/:id/entitlements` (ENT-T1) and `GET /api/v1/internal/tenants/:id/entitlements` (ENT-I1) call `EffectiveSetService.GetEffectiveSet`: Valkey `ent:tenant:{id}`, then the latest `entitlement_snapshots` row. A read never computes and calls nothing upstream; no snapshot → `404` problem with `errorCode` `NOT_FOUND` (an unknown path is `ROUTE_NOT_FOUND`).

---

## Write flow — recompute + transactional outbox

> Source: [`docs/architecture/mermaid/write-flow.mmd`](docs/architecture/mermaid/write-flow.mmd)

`POST /api/v1/internal/tenants/:id/entitlements/recompute` (ENT-I1b), and every override, trial, addon and consumer path:
1. `tenantIDGate` (or the service method) binds the tenant with `port.WithTenantID`; the pool's `GUCProvider` (`postgres.TenantGUCProvider`) sets `app.tenant_id` for every tx opened.
2. `EntitlementHandler.Recompute` → `EffectiveSetService.Recompute(ctx, tenantID, manual_recompute)`.
3. Before any tx: Core I-17 plan-context (`FetchTenantSubscription`), plan via `CatalogService.GetPlan` (Valkey `ent:plans:{code}`, Catalog CAT-I2a `GET /internal/plans/:code` on miss; bulk CAT-I2 only for missing trial profiles); both calls carry the `commercial-system` identity headers; merge plan → trial profile → trial overrides → operator overrides → addon balance; read the latest snapshot.
4. If the computed set equals the stored one (ENT-INV-6): return it, no write, no event. Otherwise, inside `RunInTx`: `SnapshotRepository.Upsert` (only if the version is newer and `source_record_version` not older, ENT-INV-1) + `Publisher.Enqueue(txCtx, tenant_entitlements_changed)` → `outbox.Enqueue` (EVT-10).
5. COMMIT — snapshot + outbox row atomic. Then SET the token ceiling and `ent:tenant:{id}` in Valkey.
6. Outbox runner polls (`OUTBOX_POLL_INTERVAL`, Helm 500ms) → `GlueCodec.Encode` → `sns:Publish(entitlement-events)`.

---

## Data model

> Source: [`docs/architecture/mermaid/data-model.mmd`](docs/architecture/mermaid/data-model.mmd)

Thirteen tables in `commercial_entitlements` (migrations 000001–000014, all but `plan_catalog_cache` and `processed_events` with RLS enabled + forced):

| Table | Concurrency guard | Purpose |
|---|---|---|
| `entitlement_snapshots` | `version` + `source_record_version` upsert guard (ENT-INV-1) | Per-tenant effective set + plan state |
| `entitlement_overrides` | `record_version` (CONC-1) | Manual limit overrides (ENT-INV-4) |
| `entitlement_override_history` | — | Immutable override audit trail |
| `quota_addons` | `record_version` (CONC-1) | Quota addon packs (incl. ENT-D8 deferral columns) |
| `quota_addon_refunds` | PK `billing_ref` | One row per Billing refund (idempotent, C-5) |
| `quota_addon_drawdown_requests` | unique `(tenant_id, request_id)` | One row per ENT-I3 request; idempotent on `request_id` (ENT-INV-3); several per period |
| `quota_addon_drawdowns` | — | Per-pack ledger rows of each request |
| `quota_addon_shortfalls` | `record_version` (CONC-1, ENT-O7 `If-Match`) | ENT-D11 shortfall state (`open` / `under_review` / `resolved`) |
| `quota_counter_resets` | PK `(tenant_id, limit_key, month_start)` | Conversion counter resets (ENT-D13e) |
| `tenant_trial_assignments` | `record_version` (trigger-bumped) | Trial profile assignment |
| `trial_entitlement_overrides` | — | Per-limit trial overrides (ENT-INV-5) |
| `plan_catalog_cache` | — | Last Catalog definition applied to every tenant on the plan (`catalog-refresh` job) |
| `processed_events` | PK `(event_id, consumer)`, `event_id uuid` — platform-events' inbox schema (`inbox.ApplySchema`, 000013) | Inbox dedup (platform-events) |

Plus platform library tables: `outbox_events`, `outbox_dead_letters`, `pending_audit_entries` (app-role grants completed by migration 000012).

Optimistic locking (`record_version` in `WHERE`, `ErrOptimisticLockConflict` on 0 rows, CONC-1) is applied by the override, addon and shortfall repositories.

---

## Valkey cache strategy

> Source: [`docs/architecture/mermaid/cache-strategy.mmd`](docs/architecture/mermaid/cache-strategy.mmd)

| Key pattern | TTL | Written by | Invalidated by |
|---|---|---|---|
| `ent:tenant:{tenantID}` | 300s | `Recompute` that writes a snapshot (overwrites); `GetEffectiveSet` on a miss | `ForgetTenant` (tenant gone, F1) |
| `ent:plans:{planCode}` | 600s | `CatalogService.RefreshPlan` (recompute miss, `PlanCatalogChanged`, operator refresh, `catalog-refresh` job); `cmd/catalog-refresh` | `PlanCatalogChanged` consumer |
| `quota:tenant:{tenantID}:llm_token_quota_monthly` | 32 days | `Recompute` that writes a snapshot and monthly `quota-reset` (SET, ENT-D13b); ENT-I1b (`manual_recompute`) no-op outside a tx (SET, rev 1.62); other no-op recomputes outside a tx refresh (`SET NX` + `EXPIRE`, R-1) | `ForgetTenant` only (ENT-D13c) |
| `quota:usage:{tenantID}:{limitKey}:{period}` | Set by the Rate Limit Service (Entitlements sets none) | Rate Limit Service (`INCR`) | `quota-reset` reconciler deletes month M−2 (UM-OQ-6); `TenantConverted` deletes the month's counter (ENT-D13e) |

**CACHE-1:** Valkey is advisory for reads — a miss or error falls back to Postgres. The token ceiling is the exception in kind: this service is its only writer and the Rate Limit Service enforces against it, so ceiling writes are retried and counted. No RLS on Valkey; tenant isolation is enforced at the repository layer before any cache write.

---

## Event / consumer topology

> Source: [`docs/architecture/mermaid/event-outbox-flow.mmd`](docs/architecture/mermaid/event-outbox-flow.mmd)

**Produced:**

| Event | Topic | Registry |
|---|---|---|
| `tenant_entitlements_changed` (HLD name `TenantEntitlementsChanged`, never on the wire) | `entitlement-events` | `commercial-entitlements-events` (schema name `tenant_entitlements_changed`) |

**Consumed** (filters as in `scripts/init-floci.sh`; `tenant_consumer.go` also handles `TenantSuspended`, `TenantReactivated` and `TrialExpired`, which that filter does not admit):

| Queue | Source topic | EventType filter |
|---|---|---|
| `billing-entitlements-q` | `billing-events` | `TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantQuotaAddOnChanged` |
| `tenant-entitlements-q` | `iam-tenant-events` | `TenantIdentityProvisioned`, `TenantSubscriptionUpdated`, `TenantMembershipsPurged`, `TenantConverted`, `TenantOffboarded` |
| `catalog-entitlements-q` | `iam-catalog-events` | `PlanCatalogChanged` |
| `membership-entitlements-q` | `iam-membership-events` | `TenantMembershipsPurged`, `TenantStateChanged` |

---

## RLS / GUC flow

> Source: [`docs/architecture/mermaid/rls-guc-flow.mmd`](docs/architecture/mermaid/rls-guc-flow.mmd)

Every tenant-scoped table has `ROW SECURITY ENABLED + FORCE ROW SECURITY`. The `tenant_isolation` RLS policy checks `current_setting('app.tenant_id')` against `tenant_id`. The GUC is set as `SET LOCAL app.tenant_id = …` (transaction-local only) via `postgres.TenantGUCProvider` from the tenant recorded by `port.WithTenantID` (the HTTP path tenant, or the tenant a service method acts for; a joined inbox tx is bound with `set_config(…, true)`) → never session-scoped, never leaks across PgBouncer pooled backends (**RLS-6**).

---

## Observability

> Source: [`docs/architecture/mermaid/observability-stack.mmd`](docs/architecture/mermaid/observability-stack.mmd)

See [`docs/observability/README.md`](docs/observability/README.md) for the full metric inventory, tier breakdown, and CI enforcement rules.

| Label | Value |
|---|---|
| `domain` | `commercial` |
| `service` | `commercial-entitlements` |
| `environment` | `APP_ENV` (`local\|dev\|test\|staging\|prod`) |

Three-tier metrics: Tier 1 `platform_*` (platform libraries), no Tier 2 yet, Tier 3 `commercial_entitlements_*` (28 collectors in `internal/adapter/outbound/metrics/registry.go`). Outbound I-17 / CAT-I2 / UM-I2 calls are timed by `commercial_entitlements_dependency_request_seconds{dependency,operation,outcome}`; consumer lag is the Tier 1 `platform_event_propagation_seconds` emitted by platform-events.

Reconciler CronJobs share the server identity and push to `PROMETHEUS_PUSHGATEWAY_URL`, grouped by `cronjob`; the read-only `shortfall-report` job pushes the `commercial_entitlements_addon_shortfall*` backlog gauges behind the shortfall alerts. Alert rules: `deploy/observability/app-alerts.yml`, unit-tested by `app-alerts.test.yml` (`make alerts-test`).
