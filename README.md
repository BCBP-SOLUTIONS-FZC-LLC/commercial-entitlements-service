# commercial-entitlements

Go service for the XpertPMS Commercial domain. Resolves each tenant's **effective entitlement set** from subscription plans, manual overrides, trial assignments, and quota addon packs. Publishes `tenant_entitlements_changed` after every recomputation and enforces quota limits via a drawdown + shortfall workflow.

**Repository:** `github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements`
**Module:** Go — private module — deployed as six binaries from one image (`cmd/server`, `cmd/reconciler`, `cmd/worker`, `cmd/migrate`, `cmd/expiry`, `cmd/catalog-refresh`)
**Design:** LLD `docs/lld/commercial-lld-entitlements-service.md` — where LLD and HLD disagree, HLD is authoritative.

---

## Mental model

| This service owns | It does NOT own |
|---|---|
| `entitlement_snapshots` — versioned effective limit sets (plan + overrides + addons + trial) per tenant | The plan definition catalog itself (IAM Org Membership / Catalog Admin Config) |
| `entitlement_overrides` — operator-set per-tenant, per-limit-key value overrides with optional expiry | Subscription lifecycle, seat counts, feature-flag deltas (IAM Org Membership) |
| `quota_addons` — quota addon packs with per-pack remaining tokens and FIFO drawdown | Raw usage event ingestion (Usage & Metering) |
| `quota_addon_drawdown_requests` + `quota_addon_drawdowns` — ENT-I3 requests (idempotent, ENT-INV-3) and their per-pack ledger | Billing plan changes / payment events (Billing Service) |
| `quota_addon_shortfalls` — raised when packs are exhausted; auto-accepted within tolerance or resolved by an operator with an ENT-D11 resolution | Tenant provisioning, realm management (Realm Provisioner) |
| `tenant_trial_assignments` / `trial_entitlement_overrides` — trial profile bundles applied only while `state == trial` | Display identity, membership roles (IAM Org Membership) |
| `plan_catalog_cache` (Postgres: last applied definition per plan) + Valkey `ent:plans:*` — read-through over the Catalog plan definitions (CAT-I2a single plan; CAT-I2 bulk) | Workflow execution or tender ACL (Workflow Service / Tender ACL) |
| Token ceiling key in Valkey (`quota:tenant:{id}:llm_token_quota_monthly`) — the only writer; the Rate Limit Service enforces against it | Audit records (Audit Log Service — receives this service's AL-5 entries and subscribes to `tenant_entitlements_changed`) |

This service is **internal-only** — no public internet exposure. All routes are in-mesh mTLS only.

---

## Why this service exists

Every quota-gated request in the platform needs one authoritative answer to "what are this tenant's current limits and how much quota remains?" Centralising that projection behind one service means:

- Usage & Metering (`ENT-I3`) has exactly one place to deduct from, with one idempotency contract (`request_id`), instead of re-reading addons and overrides per request.
- Plan overrides, trial overrides, addon packs, and manual overrides are merged in one deterministic 5-step pipeline (Recompute) and published atomically — downstream consumers never see partial updates.
- Trial profiles are enforced at the merge step (ENT-INV-5) so trial limits automatically disappear on conversion, without any downstream service needing to track trial state.
- The catalog read-through (Valkey → Catalog CAT-I2a) means a plan-definition change is applied to all affected tenants in one place — via Temporal when configured, otherwise by the hourly `catalog-refresh` reconciler job — rather than each service re-fetching catalog definitions independently.

---

## Quick start

```bash
make setup        # copy .env-example → .env  (first time only)
make docker-up    # start Postgres, PgBouncer, Valkey, Floci (SNS/SQS/Glue), Temporal
make migrate      # apply pending schema migrations
make run          # run cmd/server on :8080 (metrics on :9090)
make test-unit    # unit tests — no Docker needed
make test         # full test suite — requires Docker
make ci           # tidy + fmt-check + vet + lint + arch-lint + check-metrics + check-telemetry + check-database + check-events + test-ci + build
```

See `Makefile` for the complete target list (`make help`).

---

## What this service does

| Capability | Description |
|---|---|
| Effective set | Merges plan limits + trial overrides + manual overrides + addon balances into a single snapshot; published as `tenant_entitlements_changed` |
| Quota enforcement | Records drawdowns against addon packs (ENT-I3); raises shortfalls when packs are exhausted; operator resolves with an ENT-D11 resolution (ENT-O7) |
| Overrides | Operator-set per-tenant, per-limit-key value overrides with optional expiry |
| Trial profiles | Plan-override bundles applied only while `state == trial`; purged on offboarding |
| Catalog | Read-through over Catalog plan definitions (Valkey cache → CAT-I2a on miss); a change is applied by Temporal fan-out, or by the hourly `catalog-refresh` job |
| Advisory cache | Valkey caches effective sets and plan definitions; this service writes the token ceiling the Rate Limit Service enforces against, and deletes old usage counters monthly |

---

## Binaries

| Binary | Source | Purpose |
|--------|--------|---------|
| `server` | `cmd/server` | HTTP API + 4 SQS consumers + transactional outbox runner + audit runner |
| `reconciler` | `cmd/reconciler` | CronJob dispatcher (`--job=<name>`) for expiry, pruning, catalog refresh, quota-reset, and the shortfall backlog report |
| `worker` | `cmd/worker` | Temporal worker: `CatalogFanoutWorkflow` and `ExpiryFanoutWorkflow` |
| `migrate` | `cmd/migrate` | Schema migration (Helm pre-install/pre-upgrade Job) |
| `expiry` | `cmd/expiry` | Starts `ExpiryFanoutWorkflow` on Temporal (expire overrides and addon packs, recompute affected tenants); needs Temporal and `cmd/worker` |
| `catalog-refresh` | `cmd/catalog-refresh` | Re-fetch every cached plan from Catalog into Postgres + Valkey and start `CatalogFanoutWorkflow` per plan; needs Temporal |

Helm deploys `server`, `migrate` and the `reconciler` CronJobs; `worker`, `expiry` and `catalog-refresh` (the Temporal path) have no Helm manifest.

---

## Architecture

Hexagonal (Ports & Adapters) — dependencies point inward; `internal/core/domain` has no external dependencies.

```
cmd/server        ← composition root: wires HTTP + SQS consumers + outbox + audit
internal/
  core/
    domain/       ← entities, value objects, errors (no external deps)
    port/         ← inbound and outbound interfaces
    service/      ← use-case implementations
  adapter/
    inbound/
      http/       ← Gin handlers and DTOs
      consumer/   ← SQS event consumers (billing, tenant, catalog, membership)
      sqspipeline/ ← platform-events SQS consumer wiring (Glue decode, DLQ, schema validation)
    outbound/
      postgres/   ← repository implementations (pgcommon) + embedded migrations
      valkey/     ← advisory cache (go-redis)
      eventbus/   ← transactional outbox publisher, Glue codec, embedded JSON schemas
      iamclient/  ← Catalog CAT-I2/CAT-I2a plans + Core I-17 plan-context HTTP client (commercial-system identity headers)
      usagemetering/ ← Usage & Metering UM-I2 settlement client (ENT-D8)
      auditrecorder/ ← AL-5 audit entries via platform-audit outbox
      metrics/    ← Prometheus Tier-3 collectors (gincommon)
    temporal/     ← catalog + expiry fan-out workflows, activities, Temporal starter
cmd/reconciler/jobs/ ← CronJob implementations
```

Layer boundary rules are enforced at CI time by `make arch-lint` (`.go-arch-lint.yml`).

Full package tree and architectural decisions: `.claude/architecture.md`

### Dependency rules (enforced by `go-arch-lint` in CI)

| Component | May depend on |
|---|---|
| `domain` | nothing |
| `port` | `domain` |
| `service` | `domain`, `port`, `observability` |
| `observability` (`outbound/metrics`) | `domain` |
| `adapters_inbound` (`http`, `consumer`) | `service`, `port`, `domain`, `observability`, `apispec` |
| `inbound_pipeline` (`sqspipeline`) | `adapters_inbound`, `port`, `domain`, `observability` |
| `adapters_outbound` (`postgres`, `valkey`, `eventbus`, `iamclient`, `usagemetering`, `auditrecorder`) | `port`, `domain`, `eventschema`, `observability` |
| `temporal` | `domain`, `port`, `service` |
| `reconciler_jobs` (`cmd/reconciler/jobs`) | `domain`, `port`, `observability` |
| `eventschema`, `apispec`, `docs_swagger` | nothing (embedded assets) |
| `cmd` (all six) | every component above |

---

## Infrastructure dependencies

Local ports are the `docker-compose.yml` host ports.

| Service | Port (local host) | Purpose |
|---------|------|---------|
| PostgreSQL 19 (+ PgBouncer 1.26) | 5432 (host 5435 direct, 5434 PgBouncer) | State, RLS, transactional outbox (`outbox_events`), audit (`pending_audit_entries`) |
| Valkey 9 | 6379 (host 6382) | Advisory cache — effective sets, plan definitions, token ceiling, usage counters |
| Temporal | 7233 (host 7234) | Optional — catalog fan-out workflow; skipped when `TEMPORAL_HOST_PORT` is unset |
| Floci (AWS emulator) / AWS | 4566 (host 4569) | SNS (produced events), SQS (consumed events), Glue schema registry |

---

## API surface

Three route groups, all under `/api/v1/`. All routes are **internal-only** (in-mesh mTLS + NetworkPolicy). No JWT parsing: internal routes admit a caller by `x-service-token` or its mTLS principal (`X-Forwarded-Client-Cert`); tenant and operator routes read the gateway-injected identity headers (`x-user-id`, `x-tenant-id`, `x-tenant-roles`, `401` when missing). Errors are RFC 9457 problems (`application/problem+json`, platform-gincommon) with one `errorCode` per error; the catalogue is [`docs/errors.md`](docs/errors.md). On ENT-I1, `404 NOT_FOUND` means no entitlements held and `404 ROUTE_NOT_FOUND` an unknown path.

### Internal routes — `/api/v1/internal/tenants/:id/`

Called by in-mesh services that need raw entitlement data or quota enforcement. Billing and the ENT-I1 read callers are confined to GET ENT-I1 (`403` elsewhere); ENT-I3 admits only Usage & Metering's principal when `USAGE_METERING_CALLER_PRINCIPAL` is set.

| Method & Path | Ref | Purpose |
|---|---|---|
| `GET /api/v1/internal/tenants/:id/entitlements` | ENT-I1 | Get latest effective set (Valkey → snapshot). A read never computes and calls nothing upstream: no snapshot → `404 NOT_FOUND`. Response `limits.llm_token_quota_monthly.addon_balance` = active add-on balance included in `value`, omitted when 0 (EN-4); `feature_flags` is never null |
| `POST /api/v1/internal/tenants/:id/entitlements/recompute` | ENT-I1b | Trigger full 5-step recompute; no body, cause `manual_recompute` |
| `GET /api/v1/internal/tenants/:id/plans/current` | ENT-I2 | Get the tenant's current plan definition |
| `POST /api/v1/internal/tenants/:id/entitlements/drawdown` | ENT-I3 | Record a quota drawdown (idempotent via `request_id`) |

### Tenant routes — `/api/v1/tenants/:id/`

Gateway identity headers — tenant sees only its own entitlements.

| Method & Path | Ref | Purpose |
|---|---|---|
| `GET /api/v1/tenants/:id/entitlements` | ENT-T1 | Get latest effective set (gateway identity headers; `x-tenant-id` must equal `:id` and `x-tenant-roles` hold `tenant_owner` or `tenant_admin`, else `403`) |

### Operator routes — `/api/v1/operator/tenants/:id/`

Operator tooling through the gateway: `x-tenant-roles` must hold `platform_operator`, else `403`. Override mutations are recorded in `entitlement_override_history`.

| Method & Path | Ref | Purpose |
|---|---|---|
| `GET /entitlements` | — | Read the tenant's current computed effective set (same shape as ENT-I1/ENT-T1; operator read-only, no recompute) |
| `GET /entitlements/overrides` | ENT-O1 | List all active overrides for a tenant |
| `GET /entitlements/overrides/:limitKey` | ENT-O1 | Get a single active override |
| `PUT /entitlements/overrides/:limitKey` | ENT-O1 | Set or update an override |
| `DELETE /entitlements/overrides/:limitKey` | ENT-O2 | Remove an override |
| `GET /entitlements/overrides/:limitKey/history` | ENT-O1 | Full override lifecycle history |
| `PUT /entitlements/trial-profile` | ENT-O3 | Assign or update trial profile |
| `GET /entitlements/trial-profile` | ENT-O3 | Get current trial assignment |
| `DELETE /entitlements/trial-profile` | ENT-O3 | Purge all trial data for a tenant |
| `GET /entitlements/trial-overrides` | ENT-O4 | List trial-scoped limit overrides |
| `PUT /entitlements/trial-overrides/:limitKey` | ENT-O4 | Set a trial-scoped override |
| `DELETE /entitlements/trial-overrides/:limitKey` | ENT-O4 | Remove a trial-scoped override |
| `GET /entitlements/addons` | ENT-O5 | List all addon packs |
| `POST /entitlements/addons` | ENT-O5 | Grant a new quota addon pack |
| `DELETE /entitlements/addons/:addonId` | ENT-O5 | Revoke an addon pack |
| `GET /entitlements/addons/drawdowns` | ENT-O5 | List drawdown records |
| `GET /entitlements/addons/shortfalls` | ENT-O6 | One tenant's shortfalls (optionally by `status`: `open`, `under_review`, `resolved`) |
| `PATCH /quota-addon-shortfalls/:shortfall_id` | ENT-O7 | Mark `under_review`, or resolve with `resolution` (`accepted_loss`, `entitlement_correction`, `metering_correction`, `billing_escalation`), `disposition_ref` and `reason`; `If-Match: <record_version>` |
| `GET /api/v1/operator/quota-addon-shortfalls` | ENT-O6 | Shortfalls across tenants (`status`, default `open`; `limit` ≤ 200; `cursor`), through a `SECURITY DEFINER` read |
| `GET /api/v1/operator/plans` | — | List all cached plan codes |
| `POST /api/v1/operator/plans/:planCode/refresh` | — | Trigger manual catalog refresh for a plan |

Full route catalogue and Valkey key patterns: `.claude/api-caching-events.md`
Swagger UI: `GET /swagger/index.html`; AsyncAPI viewer: `GET /asyncapi` (both require `DOCS_ENABLED=true`, and `Authorization: Bearer $DOCS_AUTH_TOKEN` when the token is set). Raw spec: `GET /asyncapi.yaml` (always served).

### Input validation

| Rule | Enforcement |
|---|---|
| `tenant_id` on path and body | Validated as `uuid.UUID` at handler layer; RLS returns zero rows on any mismatch |
| `limit_key` | Validated against `domain.KnownLimitKeys` map (`validateLimitKey` in `service/helpers.go`) |
| `value` | Override / trial-override value: `null` = unlimited, otherwise `> 0` (DB `CHECK`; `api_rate_limit_rps` never null). Addon `total_tokens` and drawdown `tokens_consumed` `> 0` |
| `expires_at` | Validated as a future timestamp when provided (overrides) |
| `reason` | Required for overrides and trial-profile assignment |
| `profile` (trial) | Validated against `domain.ValidTrialProfiles` |
| Drawdown `request_id` | Optional UUID; deduped per tenant at repository layer (ENT-INV-3) — a duplicate returns the existing drawdown with no double-deduction |

---

## Events

### Produced

| Event type | Schema | Trigger | Topic |
|---|---|---|---|
| `tenant_entitlements_changed` | `internal/adapter/outbound/eventbus/schemas/tenant_entitlements_changed.json` | Every successful `Recompute` that writes a new snapshot version | `SNS_TOPIC_ENTITLEMENTS_ARN` |

Payload: `tenant_id`, `version`, `previous_version`, `cause`, `changed_keys`, `computed_at`; envelope actor `commercial-system`. The wire type (envelope `type`, SNS `EventType` attribute, Glue schema name) is `tenant_entitlements_changed`. Full schema: `api/asyncapi.yaml` → `TenantEntitlementsChangedPayload`.

### Consumed

| Queue env var | Queue name | Producer | Event types |
|---|---|---|---|
| `SQS_BILLING_ENTITLEMENTS_QUEUE_URL` | `billing-entitlements-q` | Billing Service | `TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated` → Recompute; `TenantQuotaAddOnChanged{reason:purchase}` → ApplyBillingPurchase (E-1); `TenantQuotaAddOnChanged{reason:refund}` → ApplyBillingRefund (C-5) |
| `SQS_TENANT_ENTITLEMENTS_QUEUE_URL` | `tenant-entitlements-q` | Realm Provisioner (via `iam-tenant-events`) | `TenantIdentityProvisioned`, `TenantSubscriptionUpdated`, `TenantSuspended`, `TenantReactivated`, `TrialExpired` → Recompute; `TenantMembershipsPurged`, `TenantConverted`, `TenantOffboarded` → handleOffboard (Recompute + optional PurgeTrial; `TenantMembershipsPurged` also forfeits add-on packs, E-9) |
| `SQS_CATALOG_ENTITLEMENTS_QUEUE_URL` | `catalog-entitlements-q` | Catalog / Admin Config Service (via `iam-catalog-events`) | `PlanCatalogChanged` → InvalidatePlan + RefreshPlan + Temporal fan-out (skipped without Temporal; the hourly `catalog-refresh` job applies it) |
| `SQS_MEMBERSHIP_ENTITLEMENTS_QUEUE_URL` | `membership-entitlements-q` | IAM Org Membership (via `iam-membership-events`) | `TenantMembershipsPurged` → forfeit add-on packs (E-9) + Recompute; `TenantStateChanged` → Recompute when cause is `TrialReactivated` (E-3), a Billing subscription cause (`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue`; B-3), or plan/status changed; otherwise ack |

Each queue has a `-dlq` with `maxReceiveCount = 5` RedrivePolicy; the server refuses to start a consumer whose queue has none. `platform-events` forwards to the DLQ at `SQS_MAX_RECEIVE_COUNT` (Helm `4`, one below the RedrivePolicy, so the app forwards before SQS redrives). Idempotency via `processed_events` / `inbox.Store.Process`.

Event contracts: `api/asyncapi.yaml` · JSON schemas: `internal/adapter/outbound/eventbus/schemas/`

---

## Local development

### Prerequisites

- Go 1.27.4 (`go.mod`)
- Docker (Postgres, PgBouncer, Valkey, Floci, Temporal — `make docker-up`)
- `GOPRIVATE=github.com/BCBP-SOLUTIONS-FZC-LLC/*` and an SSH key registered with the BCBP org

### Setup

```bash
git clone https://github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements
cd commercial-entitlements
make setup       # copies .env-example → .env (run once)
make tidy        # go mod tidy
make docker-up   # start PostgreSQL + PgBouncer + Valkey + Floci + Temporal
make migrate     # apply schema migrations
make run         # start the server on :8080 (metrics on :9090)
```

### Common commands

| Command | Description |
|---|---|
| `make setup` | Copy `.env-example` → `.env` (if absent) |
| `make tidy` / `make fmt` / `make fmt-check` / `make vet` | Go basics; `fmt-check` mirrors CI, does not modify files |
| `make lint` | `golangci-lint` |
| `make arch-lint` | `go-arch-lint` against `.go-arch-lint.yml` (same script CI runs) |
| `make check-metrics` | Validate metric names, suffixes, labels, tier compliance |
| `make check-telemetry` | Logs, metrics and traces only through platform-gincommon (no other logger, stdout/stderr write, Prometheus or OTel import) |
| `make alerts-test` | `promtool check rules` + `promtool test rules` on `deploy/observability/app-alerts.yml` / `app-alerts.test.yml` (needs `promtool`) |
| `make swag` | Regenerate `docs/swagger/` from handler annotations and merge the shared Problem Details contract (`tools/swaggerproblem`) |
| `make test-unit` | Unit tests only, no Docker |
| `make test` | Full test suite (Docker required) |
| `make test-ci` | Same, with `-race` + coverage (what CI runs) |
| `make build` | Compile all 6 binaries to `bin/` |
| `make docker-up` / `make docker-down` | Start/stop local infrastructure |
| `make check-events` | Events, outbox and dedup only through platform-events |
| `make check-database` | Database connections, configuration and operations only through platform-pgcommon |
| `make ci` | Full CI gate: tidy + fmt-check + vet + lint + arch-lint + check-metrics + check-telemetry + check-database + check-events + test-ci + build |

### Calling the API locally

```bash
# After make docker-up and make run. Internal routes need x-service-token (any
# non-empty value locally). Recompute reads the tenant from Core I-17
# (IAM_ORG_BASE_URL) and its plan from Catalog (IAM_CATALOG_BASE_URL).

TENANT_ID=$(python3 -c 'import uuid; print(uuid.uuid4())')

# ENT-I1b: trigger recompute
curl -i -X POST http://localhost:8080/api/v1/internal/tenants/$TENANT_ID/entitlements/recompute \
  -H "x-service-token: local"

# ENT-I1: get effective set (404 NOT_FOUND until a snapshot exists)
curl -i http://localhost:8080/api/v1/internal/tenants/$TENANT_ID/entitlements \
  -H "x-service-token: local"

# ENT-I3: record a drawdown (Usage & Metering path; open locally, no principal set)
curl -i -X POST http://localhost:8080/api/v1/internal/tenants/$TENANT_ID/entitlements/drawdown \
  -H "Content-Type: application/json" \
  -H "x-service-token: local" \
  -d '{"limit_key":"llm_token_quota_monthly","tokens_consumed":1000,"request_id":"'$(python3 -c 'import uuid; print(uuid.uuid4())')'","period_start":"2026-11-01T00:00:00Z"}'
```

---

## Testing domain events locally

Every recompute that writes a new snapshot publishes `tenant_entitlements_changed` through a **transactional outbox → SNS → SQS** pipeline.

```
HTTP write / reconciler job / SQS consumer
    │
    ▼
service layer  ──(same tx)──▶  outbox_events (Postgres)
                                      │
                               outbox runner (OUTBOX_POLL_INTERVAL)
                                      │
                                      ▼
                         SNS: entitlement-events   (Floci)
                                      │
                    SNS fan-out to downstream SQS queues
```

### Step 1 — Start infrastructure

```bash
make docker-up
```

### Step 2 — Trigger an event and inspect the outbox

```bash
make run
# ... issue a recompute or override call (see above) ...

docker compose exec postgres psql -U commercial_entitlements_app -d commercial_entitlements -c \
  "SELECT id, event_type, published_at IS NOT NULL AS published, attempts \
   FROM outbox_events ORDER BY created_at DESC LIMIT 20;"
```

### Troubleshooting events

| Symptom | Likely cause | Fix |
|---|---|---|
| `outbox_events` row never gets `published_at` set | Topic ARN mismatch or outbox runner not started | Re-check `SNS_TOPIC_ENTITLEMENTS_ARN` in `.env` against `aws --endpoint-url http://localhost:4569 sns list-topics` |
| `outbox_events` empty after a write | Row was published and pruned, or the write never committed | Re-check the HTTP response code — a `2xx` guarantees the row was committed |
| `make run` panics with `resolve glue schema ... by definition` | This build's schema definition is not registered in the Glue registry | `make docker-down && make docker-up`, or unset `GLUE_REGISTRY_ENTITLEMENTS_NAME` for plain JSON |
| An inbound event lands in `*-entitlements-q-dlq` immediately | Permanent reject — check `DLQReason` attribute (`schema_violation`) | Fix the payload or `api/asyncapi.yaml` |

---

## Testing

### Coverage

`.github/scripts/coverage-gate.sh` reads `go tool cover -func=coverage.out`'s total and fails below `COVERAGE_THRESHOLD` (default **95%**). Coverage is measured over `./internal/...`, merged across the unit, postgres, integration and temporal suites (`test/unit` + white-box package tests, `test/postgres`, `test/integration`, `internal/adapter/temporal`; `test/e2e` and `test/helm` run separately via `make test-e2e` / `make test-helm`). Run `make test-ci` to see the current merged total.

### Running a single test

```bash
go test ./test/unit/... -run TestRecompute_ENT_INV6_Noop_SameSet -v
go test ./test/postgres/... -tags=integration -run TestP5Rls001_SnapshotTenantIsolation -v
```

---

## Observability

- **Metrics:** `commercial_entitlements_*` (Tier 3, `gincommon.NewCounterVec` etc.) + `platform_*` (Tier 1, via `events.InitMetrics`, `pgmetrics.InitWithIdentity`, `audit.InitMetrics`). Domain: `commercial`. Scrape: `METRICS_PORT` (default 9090).
- **Tracing:** OTel via `gincommon.InitTracingWithConfig`. W3C `traceparent` propagated to IAM client and SQS consumer spans.
- **Logging:** Structured JSON via `port.Logger` → `platform-gincommon/pkg/logger`.
- **Alerts:** `deploy/observability/app-alerts.yml` (unit tests: `app-alerts.test.yml`, `make alerts-test`), `deploy/helm/templates/prometheusrule.yaml`. Outbound I-17 / CAT-I2 / UM-I2 calls are timed by `commercial_entitlements_dependency_request_seconds{dependency,operation,outcome}` (`CommercialEntitlementsUpstreamErrors`); consumer lag is the Tier 1 `platform_event_propagation_seconds` from platform-events (`CommercialEntitlementsConsumerLag`); the shortfall backlog gauges set by `shortfall-report` drive `CommercialEntitlementsAddonShortfall`, `…AddonShortfallEscalated` and `…AddonShortfallsUnresolved`.

**SLOs:**

| Endpoint | p99 target |
|---|---|
| `GET /entitlements` (cache hit) | 10 ms |
| `GET /entitlements` (cache miss) | 30 ms |
| `POST /entitlements/recompute` | 100 ms |
| `POST /entitlements/drawdown` | 50 ms |

Full metric inventory: `docs/observability/metric-registry.md` (`make check-metrics`)

---

## Key invariants

| ID | Rule |
|---|---|
| ENT-INV-1 | Snapshot version monotonically increasing; upsert only if `incoming > stored` |
| ENT-INV-3 | Drawdown idempotent via `request_id`; duplicate returns existing, no double-deduct |
| ENT-INV-4 | Expired overrides/addons excluded from effective set |
| ENT-INV-5 | Trial overrides only applied when `state == trial` |
| ENT-INV-6 | Recompute is a no-op when computed set equals latest snapshot (no write, no event) |
| CONC-1 | Optimistic locking via `record_version` (overrides, addon packs, shortfalls); `ErrOptimisticLockConflict` on 0 rows |
| EVT-10 | `outbox.Enqueue` inside `RunInTx`; event and snapshot commit atomically |
| RLS-1 | Every tenant-scoped table: RLS enabled+forced, GUC `SET LOCAL` |
| CACHE-1 | Cache errors degrade gracefully; Valkey is never a correctness dependency |

Full invariant list: `.claude/CLAUDE.md` · LLD: `docs/lld/commercial-lld-entitlements-service.md`

---

## Security

| Topic | Guidance |
|---|---|
| **Three-layer isolation** | Kubernetes NetworkPolicy (the `gateway` namespace, the commercial namespace, Prometheus from `observability` on the metrics port, plus Billing and the enabled `readCallers` by namespace and pod labels) with Istio AuthorizationPolicy where enforced (Billing and `readCallers` to GET ENT-I1, ENT-I3 to Usage & Metering only); PostgreSQL RLS (`FORCE ROW LEVEL SECURITY` + `tenant_isolation` policy on `app.tenant_id` GUC); AL-5 audit entries via platform-audit outbox |
| **RLS-6** | `app.tenant_id` is `SET LOCAL` (transaction-scoped) on every pool checkout — a pooled PgBouncer connection can never leak a GUC value to the next caller; CI greps for any non-`LOCAL` `SET` as a forbidden pattern |
| **Cross-tenant admin** | Requires the `BYPASSRLS` role (`SYSTEM_DATABASE_URL`) — used only by `cmd/reconciler` and `cmd/worker` for cross-tenant listings and sweeps; never the app role |
| **No JWT parsing** | This service trusts gateway-injected identity headers (tenant, operator routes) and mesh principals / `x-service-token` presence (internal routes) behind NetworkPolicy; callers are authenticated upstream, not by this service |
| **Input boundary** | `limit_key` validated against `domain.KnownLimitKeys`; `tenant_id` validated as UUID; body-supplied values never trusted for authorization |

---

## Deployment (`deploy/helm/`)

**Binaries per Helm release:**
- `Deployment` — `cmd/server` (HTTP + 4 SQS consumers + outbox runner + audit runner)
- `Job` (pre-install/pre-upgrade hook) — `cmd/migrate` (runs `postgres.MigrateSchema` once per release; opts out of Istio sidecar injection)
- 7 `CronJob`s — `cmd/reconciler --job=<name>`; where Istio is enforced (`callers.istio.enabled`) their pods get an explicit native Istio sidecar (`sidecar.istio.io/inject` + `nativeSidecar`) so the sidecar exits with the job

**Schema migration:**
- `Deployment` sets `RUN_MIGRATIONS=false` to skip auto-migration in replicas.
- The `migrate-job.yaml` pre-upgrade hook runs `cmd/migrate` exactly once per Helm release.
- `MIGRATION_DATABASE_URL` must be a **direct Postgres DSN** (bypasses PgBouncer — DDL requires a direct connection).

**Health gates:**

| Endpoint | Returns | Checks |
|---|---|---|
| `GET /healthz` | `200 {"status":"ok"}` | Always 200; the Helm startup probe uses it |
| `GET /livez` | `200` / `503` | Audit runner stall (AL-5; never an Audit Log outage); the Helm liveness probe |
| `GET /readyz` | `200` / `503` | Postgres pool, Valkey, outbox runner, SQS consumers; the readiness probe |

### Reconciler jobs

Schedules are `cronjobs.<name>.schedule` in `deploy/helm/values.yaml`; each run pushes its metrics to the Pushgateway.

| Job (`--job=`) | CronJob | Schedule | Purpose |
|---|---|---|---|
| `override-expiry` | `commercial-entitlements-override-expiry` | `0 * * * *` | Sweep `entitlement_overrides` where `expires_at <= now` |
| `addon-expiry` | `commercial-entitlements-addon-expiry` | `30 * * * *` | Expire `quota_addons` where `status='active'` and `expires_at <= now`, oldest first. With `FEATURE_ADDON_EXPIRY_SETTLEMENT`, Usage & Metering settles each pack first (UM-I2); a failed settlement defers the expiry to the next run (ENT-D8) |
| `outbox-prune` | `commercial-entitlements-outbox-prune` | `0 3 * * *` | Delete `outbox_events` rows older than `OUTBOX_RETENTION_DAYS` |
| `processed-events-prune` | `commercial-entitlements-processed-events-prune` | `0 4 * * *` | Delete `processed_events` rows older than `PROCESSED_EVENTS_TTL_DAYS` |
| `catalog-refresh` | `commercial-entitlements-catalog-refresh` | `15 * * * *` | Apply changed Catalog plan definitions to every tenant on the plan, without Temporal (option A, ENT-RISK-4); also the backstop for a lost `PlanCatalogChanged` |
| `quota-reset` | `commercial-entitlements-quota-reset` | `0 0 1 * *` | SCAN+DEL Valkey `quota:usage:*:{key}:{M−2}` at billing period rollover (ENT-D13; M−1 kept for Usage & Metering, UM-OQ-6), then rewrite (`SET`) every snapshot tenant's `quota:tenant:*` ceiling (ENT-D13b) |
| `shortfall-report` | `commercial-entitlements-shortfall-report` | `45 * * * *` | Read-only: count the unresolved add-on shortfall backlog across tenants (`ShortfallRepository.BacklogStats`, system pool) and set the `commercial_entitlements_addon_shortfall*` gauges (ENT-D11, QAS-3) |

---

## Environment variables

| Variable | Default | Purpose |
|---|---|---|
| `DATABASE_URL` | — | App pool DSN (PgBouncer); required |
| `MIGRATION_DATABASE_URL` | — (app DSN in local dev only) | Direct Postgres DSN for schema migrations (bypasses PgBouncer); required outside dev by `cmd/migrate` and the server's `RUN_MIGRATIONS` path |
| `SYSTEM_DATABASE_URL` (or `SYSTEM_PG_*`) | — | BYPASSRLS pool for the reconciler and the Temporal worker, read by platform-pgcommon; required in non-dev (both refuse to start without it) |
| `PG_MAX_CONNS` / `PG_MIN_CONNS` | `10` / `0` under PgBouncer (pgcommon; Helm `20` / `0`) | Pool sizing |
| `PG_STATEMENT_TIMEOUT` / `PG_LOCK_TIMEOUT` | unset (Helm: `5s` / unset) | Per-transaction Postgres timeouts (pgcommon) |
| `RUN_MIGRATIONS` | `true` | Set `false` in Kubernetes replicas (the Helm migrate Job owns the schema) |
| `MIGRATE_TIMEOUT` | unset (no bound); Helm `migrations.job.timeout` `10m` | `cmd/migrate` cancels the run after this Go duration, below the Job's `activeDeadlineSeconds` (900), so a stuck migration closes its connection before the pod is killed |
| `VALKEY_URL` | `localhost:6379` | Valkey advisory cache; `rediss://` required outside dev |
| `IAM_CATALOG_BASE_URL` | — | Catalog (iam-catalog-admin) base URL — used by `iamclient` for `FetchPlan` (CAT-I2a) and `FetchAllPlans` (CAT-I2); required |
| `IAM_ORG_BASE_URL` | — | Core (iam-org-membership) base URL — used by `iamclient` for `FetchTenantSubscription` (I-17 plan-context); required |
| `IAM_CATALOG_TIMEOUT` | `10s` | Per-request HTTP timeout for IAM calls; override with e.g. `"5s"` or `"15s"` |
| `TEMPORAL_HOST_PORT` | — | Temporal; optional — if unset, catalog fan-out is skipped (degrades gracefully) |
| `TEMPORAL_TASK_QUEUE` | `ent-catalog-fanout` | Temporal task queue for the catalog fan-out (D-045) |
| `TEMPORAL_EXPIRY_TASK_QUEUE` | `ent-expiry-fanout` | Temporal task queue for the expiry fan-out (D-045) |
| `SNS_TOPIC_ENTITLEMENTS_ARN` | — | **Required outside dev.** SNS topic for `tenant_entitlements_changed` |
| `SQS_BILLING_ENTITLEMENTS_QUEUE_URL` | — | Billing lifecycle events queue |
| `BILLING_CALLER_PRINCIPAL` | — (Helm: `cluster.local/ns/billing/sa/commercial-billing` when `billingCaller.enabled`) | Billing's mTLS principal; a request whose last `X-Forwarded-Client-Cert` URI matches is admitted to `/api/v1/internal` and confined to GET ENT-I1 (B-2). Unset disables principal admission |
| `ENT_I1_READ_PRINCIPALS` | — (Helm: the enabled `readCallers`, where Istio is enforced — staging and prod: `cluster.local/ns/llm-rag/sa/llm-retrieval-generation` (namespace pending Platform), `cluster.local/ns/workflow-app/sa/workflow-execution-service-api`, `cluster.local/ns/workflow-app/sa/workflow-definition-service`, `cluster.local/ns/notification/sa/notification-router`, `cluster.local/ns/notification/sa/notification-dispatcher`) | Comma-separated mTLS principals of the other callers admitted to GET ENT-I1 only (AI team C-1, Workflow W-3/W-4, Notification C-COM-3). Empty admits none |
| `USAGE_METERING_CALLER_PRINCIPAL` | — (Helm: `cluster.local/ns/commercial/sa/commercial-usage-metering` when `usageMeteringCaller.enabled` and Istio is enforced: staging, prod) | Usage & Metering's mTLS principal; admitted to `/api/v1/internal`, and when set the only caller admitted to ENT-I3, `403` otherwise (UM-OQ-3). Unset (dev) leaves ENT-I3 open to any internal caller |
| `FEATURE_ADDON_EXPIRY_SETTLEMENT` | `false` | ENT-D8: `addon-expiry` settles each due pack through Usage & Metering UM-I2 before expiring it and defers on failure. Requires `USAGE_METERING_BASE_URL` |
| `FEATURE_CONVERSION_RESET` | `true` | ENT-D13e (P-6 Option B): on `TenantConverted`, record the reset, delete the month's token counter and rewrite the ceiling with `S = 0`. Must equal Usage & Metering's value in every environment; `false` is the joint rollback state |
| `FEATURE_AUDIT_SHORTFALL_RESOLVED` | `false` | Write AL-5 `billing.token_addon.shortfall_resolved` on every shortfall disposition (ENT-D11). On once `iam-audit-log` v0.6.0 is deployed in the environment |
| `FEATURE_AUDIT_EXPIRY_DEFERRED` | `false` | Write AL-5 `billing.token_addon.expiry_deferred` on a pack's first deferral (reconciler `addon-expiry`). On once `iam-audit-log` v0.6.0 is deployed in the environment |
| `AUDIT_LOG_BASE_URL` / `AUDIT_LOG_TIMEOUT_MS` | — / `5000` (Helm: `http://iam-audit-log.iam.svc.cluster.local:8080`) | AL-5 delivery by the platform-audit runner in `cmd/server` (source service `commercial-entitlements`, caller domain `commercial`). Empty disables delivery; entries stay in `pending_audit_entries` |
| `SHORTFALL_TOLERANCE_TOKENS` / `SHORTFALL_TOLERANCE_PCT` / `SHORTFALL_HIGH_VALUE_TOKENS` / `SHORTFALL_REPEAT_COUNT` / `SHORTFALL_REPEAT_WINDOW_MONTHS` | `10000` / `1` / `250000` / `2` / `3` | ENT-D11/D12 shortfall auto-accept and escalation thresholds (`cmd/server/config.go`) |
| `SHORTFALL_REVIEW_DAYS` | `7` | Reconciler `shortfall-report`: an unresolved shortfall older than this many days counts as overdue (`commercial_entitlements_addon_shortfalls_overdue`) |
| `USAGE_METERING_BASE_URL` | — (Helm: `http://commercial-usage-metering.commercial.svc:8080`) | Usage & Metering API base URL for UM-I2 (reconciler `addon-expiry` only) |
| `USAGE_METERING_TIMEOUT` | `30s` | Per-call UM-I2 timeout |
| `SQS_TENANT_ENTITLEMENTS_QUEUE_URL` | — | Tenant lifecycle events queue |
| `SQS_CATALOG_ENTITLEMENTS_QUEUE_URL` | — | Plan catalog change events queue |
| `SQS_MEMBERSHIP_ENTITLEMENTS_QUEUE_URL` | — | Membership events queue |
| `SQS_BILLING_CONCURRENCY` / `SQS_TENANT_CONCURRENCY` / `SQS_CATALOG_CONCURRENCY` / `SQS_MEMBERSHIP_CONCURRENCY` | `2` each | Per-queue consumer concurrency |
| `SQS_MAX_RECEIVE_COUNT` | Helm `4` (platform-events default `5`) | Forward to the DLQ at this receive count. Must stay below the queues' RedrivePolicy `maxReceiveCount` (5), or SQS redrives first and the app never forwards |
| `GLUE_REGISTRY_ENTITLEMENTS_NAME` | — | Glue schema registry name; unset → `NoopCodec` (plain JSON) |
| `AWS_REGION` / `AWS_ENDPOINT_URL` | `ap-south-1` / — | Floci override in dev; IRSA in production |
| `OUTBOX_POLL_INTERVAL` / `OUTBOX_BATCH_SIZE` / `OUTBOX_MAX_ATTEMPTS` | `5s` / `50` / `5` (Helm: poll `500ms`) | Outbox runner tunables (platform-events) |
| `OUTBOX_RETENTION_DAYS` | `8` | `outbox-prune` job retention |
| `PROCESSED_EVENTS_TTL_DAYS` | `8` | Consumer dedup retention (must be > 7-day SQS maximum retention) |
| `RECONCILER_JOB` / `RECONCILER_TIMEOUT` / `RECONCILER_BATCH_LIMIT` / `RECONCILER_STATEMENT_TIMEOUT` | — / `15m` / `500` / `2m` | Reconciler dispatcher tunables |
| `PROMETHEUS_PUSHGATEWAY_URL` | — (Helm: `http://pushgateway.observability.svc.cluster.local:9091`) | Where each reconciler run pushes metrics; empty skips the push. Needed for every reconciler metric, the ENT-D8 deferral alert and the shortfall alerts |
| `APP_NAME` / `APP_ENV` / `APP_PORT` | `commercial-entitlements` / `dev` / `8080` | Service identity and HTTP port |
| `OBSERVABILITY_DOMAIN` | `commercial` | `domain` const label on metrics and traces |
| `METRICS_PORT` | `9090` | Dedicated `/metrics` listener (separate from `APP_PORT`) |
| `DOCS_ENABLED` / `DOCS_AUTH_TOKEN` | `false` / — | Swagger UI gating outside dev |
| `LOG_LEVEL` | `info` (Helm) / `debug` (dev) | Zap logger level |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `localhost:4317` | OTLP/gRPC trace export (`none` disables) |
| `OTEL_TRACES_SAMPLER_RATIO` | `0.1` (Helm) / `1.0` (dev) | Head sampling ratio |

---

## Cross-service dependencies

### 1. Synchronous outbound calls (this service → other services)

Read paths (ENT-I1, ENT-T1) have **no** synchronous cross-service dependency — Valkey + Postgres only; nothing on them calls Core I-17.

| Operation | Dependency | Adapter package | Posture | On failure |
|---|---|---|---|---|
| Recompute step 1 — fetch tenant plan context (every Recompute) | **Core (IAM Org Membership)** `GET /api/v1/internal/tenants/:id/plan-context` (I-17), as `commercial-system` (`x-user-id`, `x-tenant-roles`; `x-tenant-id` = the tenant) | `outbound/iamclient/` | fail-closed | Recompute fails; no snapshot written, no event emitted — the consumer will retry (except I-17 `tenant_not_found` after a purge: `TenantMembershipsPurged` and Billing add-on events are acked, E-9 / T-1) |
| Recompute step 2 — fetch plan definition on Valkey miss | **Catalog** `GET /api/v1/internal/plans/:code` (CAT-I2a; bulk CAT-I2 for missing trial profiles), `IAM_CATALOG_BASE_URL`, as `commercial-system` (`x-tenant-id` = the nil UUID) | `outbound/iamclient/` | fail-closed | No Postgres fallback: a Valkey miss during a Catalog outage fails the recompute |
| Catalog fan-out — trigger per-tenant Recompute after `PlanCatalogChanged` | **Temporal** (optional) | `adapter/temporal/starter.go` | degraded-open | If `TEMPORAL_HOST_PORT` is unset, fan-out is skipped; the hourly `catalog-refresh` job recomputes the plan's tenants |
| Audit log entries (`config.entitlement_override.*`, `config.trial_assignment.set`, `billing.token_addon.*`) | **Audit Log Service** (AL-5, `AUDIT_LOG_BASE_URL`) | `outbound/auditrecorder/` + platform-audit runner | queued (async) | Entries stay in `pending_audit_entries` and deliver after recovery; the request never fails or waits |
| `catalog-refresh` job — detect and apply changed plans | **Catalog** CAT-I2 bulk + CAT-I2a, then Core I-17 per tenant | `outbound/iamclient/` | fail-closed per plan | A plan is not recorded as applied; the next hourly run retries |
| `cmd/catalog-refresh` — pull plan catalog on demand | **Catalog** CAT-I2 + **Temporal** | `outbound/iamclient/`, `adapter/temporal/` | fail-closed | Binary exits non-zero; retried by the calling operator or cron |
| `addon-expiry` — settle a due pack before expiring it (ENT-D8, `FEATURE_ADDON_EXPIRY_SETTLEMENT`) | **Usage & Metering** `POST /api/v1/internal/tenants/:id/usage/addon-settlements` (UM-I2) | `outbound/usagemetering/` | deferred | Pack stays active with its tokens; deferral recorded; next hourly run retries; `CommercialEntitlementsAddonExpiryDeferred` alert |

**Recompute's I-17 and Catalog calls run before its own `RunInTx`** (snapshot upsert + outbox enqueue). On the SQS consumer path the whole recompute runs inside the inbox transaction (`inbox.ProcessOnce`), so those calls hold it open for at most the IAM client timeout.

### 2. Inbound callers (other services → this service)

| Caller | Endpoints used | Purpose |
|---|---|---|
| **Usage & Metering** (mTLS principal `cluster.local/ns/commercial/sa/commercial-usage-metering`) | ENT-I3 `POST /internal/tenants/:id/entitlements/drawdown` (the only caller where the principal is set); ENT-I1 | Record a quota deduction; idempotent via `request_id`; raises shortfall if packs exhausted |
| **In-mesh services** (with `x-service-token` or an admitted principal) | ENT-I1 `GET /internal/tenants/:id/entitlements` | Read the latest effective set without triggering a recompute |
| **In-mesh services / BFF** | ENT-I1b `POST /internal/tenants/:id/entitlements/recompute` | Trigger a full 5-step recompute when the caller knows state has changed |
| **In-mesh services** | ENT-I2 `GET /internal/tenants/:id/plans/current` | Read the tenant's current plan definition from cache |
| **Operator tooling** | ENT-O1..O7 (overrides, trial profile, addons, shortfalls) | Lifecycle management of overrides, addon packs, trial profiles, shortfall resolution |
| **Billing Service** (mTLS principal `cluster.local/ns/billing/sa/commercial-billing`) | ENT-I1 `GET /internal/tenants/:id/entitlements` only | Add-on eligibility and purchase checks (`addon_eligibility.llm_tokens`, `limits.llm_token_quota_monthly`). Add-on grants arrive as `TenantQuotaAddOnChanged` events, not HTTP |
| **AI team Retrieval and Generation API** (mTLS principal `cluster.local/ns/llm-rag/sa/llm-retrieval-generation`, namespace `llm-rag` proposed by the AI team and pending Platform; Helm `readCallers`, C-1; staging and prod) | ENT-I1 `GET /internal/tenants/:id/entitlements` only | Reads `feature_flags` (`dedicated_workflow_queue`) when a run starts. Not `tender-app` (Tender's namespace, withdrawn) |
| **Notification Router and Dispatcher** (C-COM-3, `cluster.local/ns/notification/sa/notification-router` and `…/notification-dispatcher`; Helm `readCallers`, pod labels confirmed by Notification; staging and prod) | ENT-I1 `GET /internal/tenants/:id/entitlements` only | Reads `custom_branding` (the plan's branding level, C-COM-6; not a `feature_flags` entry) and `chat_integrations` if Product adds the gate, cached 300 s |
| **Workflow Definition** (W-3, `cluster.local/ns/workflow-app/sa/workflow-definition-service`; Helm `readCallers`; staging and prod) | ENT-I1 `GET /internal/tenants/:id/entitlements` only | Reads `limits.workflow_template_limit` |
| **Workflow Execution API** (W-4, `cluster.local/ns/workflow-app/sa/workflow-execution-service-api`; Helm `readCallers`; staging and prod) | ENT-I1 `GET /internal/tenants/:id/entitlements` only | Reads `feature_flags` at instance start |

### 3. Async event dependencies

**Events this service consumes:**

| Queue | Producer | Events handled |
|---|---|---|
| `billing-entitlements-q` | **Billing Service** | `TenantPlanChanged` → Recompute; `TenantSubscriptionCancelled` → Recompute; `TenantReactivated` → Recompute; `TenantQuotaAddOnChanged{reason:purchase}` → ApplyBillingPurchase (grant addon pack); `TenantQuotaAddOnChanged{reason:refund}` → ApplyBillingRefund (remove/adjust pack) |
| `tenant-entitlements-q` | **Realm Provisioner** (on `iam-tenant-events`) | `TenantIdentityProvisioned` → Recompute (initial); `TenantSubscriptionUpdated`, `TenantSuspended`, `TenantReactivated`, `TrialExpired` → Recompute; `TenantMembershipsPurged` → handleOffboard (forfeit add-on packs, E-9; Recompute + PurgeTrial); `TenantConverted` → handleOffboard; `TenantOffboarded` → handleOffboard |
| `catalog-entitlements-q` | **Catalog / Admin Config Service** (on `iam-catalog-events`) | `PlanCatalogChanged` → InvalidatePlan (Valkey) + RefreshPlan + Temporal fan-out to all tenants on that plan (skipped without Temporal) |
| `membership-entitlements-q` | **IAM Org Membership** (on `iam-membership-events`) | `TenantMembershipsPurged` → forfeit add-on packs (E-9) + Recompute (tenant offboard); `TenantStateChanged` → Recompute when cause is `TrialReactivated` (E-3), a Billing subscription cause (`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue`; B-3), or plan/status changed; otherwise ack (published after IAM commits so I-17 always reflects the new state) |

**Events this service produces** and their downstream consumers:

| Event | Topic | Consumers |
|---|---|---|
| `tenant_entitlements_changed` | `entitlement-events` → `SNS_TOPIC_ENTITLEMENTS_ARN` | **Usage & Metering** (`entitlement-usage-q`: re-reads ENT-I1, compares the token ceiling, no write); **Audit Log Service** (records it as `entitlement.tenant_changed` from `iam-audit-log` v0.6.0); **Tender** (`entitlements-tender-q`; identity `tender-app`/`tender-service` confirmed, ENT-D2 closed 27 Nov; evicts its cache and re-checks `concurrent_tender_limit`). Subscription filter `{"EventType":["tenant_entitlements_changed"]}`; subscriber queues are Terraform-managed outside this repo |

**Wire format and idempotency:** when `GLUE_REGISTRY_ENTITLEMENTS_NAME` is set, the event payload is wrapped with an 18-byte Glue header (`[0x03][0x00][16-byte schema version UUID]`). The version UUID is resolved once at startup via `GetSchemaByDefinition` — a missing registration is a startup failure, not a runtime error. Consumer dedup: every event processed via `inbox.Store.Process` → `INSERT INTO processed_events ON CONFLICT DO NOTHING` before any side effect.

### 4. Infrastructure dependencies

| System | Role |
|---|---|
| **PostgreSQL** (`commercial_entitlements` DB) | Primary store — 13 service tables (migrations 000001–000014) + platform tables (`outbox_events`, `outbox_dead_letters`, `pending_audit_entries`), `FORCE ROW LEVEL SECURITY` on every tenant-scoped table; `app.tenant_id` GUC bound transaction-locally; PgBouncer transaction pooling |
| **Valkey** (Redis-compatible) | Advisory cache (`ent:tenant:*` 5 min; `ent:plans:*` 10 min; `quota:tenant:*` 32 days; `quota:usage:*` TTL set by the Rate Limit Service, month M−2 deleted by `quota-reset`) — a miss or outage falls through to Postgres, never a hard failure (CACHE-1) |
| **AWS SNS** | One topic: `entitlement-events` (1 event type via `events.Publisher`) |
| **AWS SQS** | 4 inbound queues (billing, tenant, catalog, membership — each with a `-dlq`, `maxReceiveCount=5`) |
| **AWS Glue Schema Registry** | `commercial-entitlements-events` — version UUIDs resolved once at startup; consumers strip the header and validate against embedded schemas |
| **Temporal** (optional) | `CatalogFanoutWorkflow` — fans out `Recompute` to all tenants on a changed plan; `ExpiryFanoutWorkflow` (`cmd/expiry`); the server skips fan-out when `TEMPORAL_HOST_PORT` is unset |

---

## Out of scope

| Concern | Where it lives |
|---|---|
| Subscription lifecycle, seat counts, feature-flag deltas | IAM Org Membership |
| Plan catalog definitions (global) | Catalog / Admin Config Service |
| Raw usage event ingestion and metering | Usage & Metering |
| Billing plan changes, payment events | Billing Service |
| Tenant provisioning, realm management | Realm Provisioner |
| Display identity, membership roles | IAM Org Membership |
| Workflow execution, tender ACL | Workflow Service / Tender ACL Service |
| Audit records | Audit Log Service (receives AL-5 entries from this service; subscribes to `tenant_entitlements_changed`) |

---

## Documentation

| File | Contents |
|---|---|
| `.claude/CLAUDE.md` | Commands, binaries, invariants, hooks |
| `.claude/architecture.md` | Package tree, arch-lint boundaries, shared libraries |
| `.claude/api-caching-events.md` | Route catalogue, Valkey key patterns, events |
| `.claude/database-schema.md` | Tables, RLS, migrations, concurrency |
| `.claude/operations.md` | Metrics, reconciler jobs, deployment, config |
| `.claude/request-flows.md` | Step-by-step sequence flows |
| `.claude/key-files.md` | Per-file descriptions for every critical Go file |
| `docs/lld/commercial-lld-entitlements-service.md` | Full LLD (authoritative spec) |
| `ARCHITECTURE.md` · `docs/architecture/` | Layer model, flows, data model (Mermaid sources) |
| `docs/observability/` | Metric inventory (`metric-registry.md`), runbooks, migration notes |
| `docs/runbook-*.md` | Outbox dead-letter, recompute latency, RLS cross-tenant, schema registry runbooks |
| `CHANGELOG.md` | Change history |
| `CONTRIBUTING.md` | Development guidelines |
