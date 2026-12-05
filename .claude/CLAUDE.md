# commercial-entitlements

Go service. Module `github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements`. Manages tenant entitlement snapshots, quota addon packs, manual overrides, trial assignments, and shortfall workflows for the XpertPMS commercial domain. Hexagonal architecture with strict layer boundaries enforced by `.go-arch-lint.yml`.

## Context files in this directory

| File | Covers |
|------|--------|
| [`architecture.md`](architecture.md) | Package tree, shared library integration, go-arch-lint boundary table, Temporal fan-out |
| [`database-schema.md`](database-schema.md) | Tables, ENUMs, RLS policies, triggers, migration rules, concurrency invariants |
| [`api-caching-events.md`](api-caching-events.md) | Full route catalogue, Valkey key patterns/TTLs, produced and consumed events, schema governance |
| [`key-files.md`](key-files.md) | Per-file descriptions for every critical Go file |
| [`operations.md`](operations.md) | Prometheus metrics, reconciler jobs, deployment (Helm), configuration env vars, security |
| [`request-flows.md`](request-flows.md) | Step-by-step flows for recompute, drawdown, consumers, override, trial, concurrency patterns |

## Essential commands

```bash
make setup          # cp .env-example .env  (first time only)
make docker-up      # start postgres, pgbouncer, valkey (service `redis`), floci (SNS/SQS/Glue), temporal
make run            # source .env && go run ./cmd/server  :8080
make migrate        # run cmd/migrate (applies pending migrations, MIGRATION_DATABASE_URL)
make build          # compile all 6 binaries into bin/
make test-unit      # test/unit + white-box package tests (no docker)
make test-postgres  # test/postgres (testcontainers; needs Docker)
make test-integration # test/integration (testcontainers)
make test-helm      # test/helm — chart access matrix / callers (helm template)
make test           # unit + postgres + integration in parallel
make test-ci        # race + coverage (+ Temporal tests) — what CI runs
make lint           # golangci-lint ./...
make arch-lint      # go-arch-lint boundary check
make fmt-check      # CI gofmt gate
make check-metrics  # validate metric names, suffixes, labels, tier compliance
make check-telemetry # logs, metrics, traces only through platform-gincommon
make check-database  # DB connections, config, operations only through platform-pgcommon
make check-events    # events, outbox, dedup only through platform-events
make alerts-test    # promtool check + unit tests for deploy/observability/app-alerts.yml (app-alerts.test.yml)
make swag           # regenerate docs/swagger/ from annotations + merge shared ProblemDetails (tools/swaggerproblem)
make ci             # tidy + fmt-check + vet + lint + arch-lint + check-metrics + test-ci + build
```

## Binaries

| Binary | Source | Purpose |
|--------|--------|---------|
| `server` (`bin/commercial-entitlements`) | `cmd/server` | HTTP API + 4 SQS consumers + outbox runner + AL-5 audit runner (all on the app pool) |
| `reconciler` | `cmd/reconciler` | CronJob dispatcher (`--job=<name>`, 7 jobs), BYPASSRLS system pool |
| `worker` | `cmd/worker` | Temporal worker: `CatalogFanoutWorkflow`, `ExpiryFanoutWorkflow` |
| `migrate` | `cmd/migrate` | Schema migration (Helm pre-upgrade hook) |
| `expiry` | `cmd/expiry` | Starts the `ExpiryFanoutWorkflow` on Temporal (the Helm CronJobs use `reconciler` instead) |
| `catalog-refresh` | `cmd/catalog-refresh` | Re-fetch cached plan codes from Catalog (CAT-I2; `FetchAllPlans` on cold start) and start a `CatalogFanoutWorkflow` per plan (the Helm CronJob uses `reconciler --job=catalog-refresh`) |

## Infrastructure dependencies

| Service | Local port (compose) | Purpose |
|---------|------|---------|
| PostgreSQL 19 (`postgres:19-alpine` locally and in tests) | 5435 direct (migrator / system DSN), 5434 via PgBouncer (app DSN) | State, RLS, transactional outbox (`outbox_events`), audit (`pending_audit_entries`) |
| Valkey 9 | 6382 | Advisory cache (effective set, plan definitions); authoritative token ceiling `quota:tenant:*` (ENT-D13); usage counters (Rate Limit Service writes) |
| Temporal | 7234 | Optional — catalog/expiry fan-out workflows; server skips fan-out when `TEMPORAL_HOST_PORT` unset |
| Floci (local) / AWS | 4569 | SNS topic `entitlement-events` (produced), 4 SQS queues (consumed), Glue schema registry |

## Invariants (abbreviated — full list in LLD and in `.claude/agents/invariant-reviewer.md`)

| ID | Rule |
|----|------|
| ENT-INV-1 | Snapshot version monotonically increasing; upsert only if `incoming > stored` |
| ENT-INV-3 | Drawdown idempotent via `request_id`; duplicate returns existing, no double-deduct |
| ENT-INV-4 | Expired overrides excluded from effective set; packs count only while `status = 'active'` (a pack past `expires_at` with a deferred expiry keeps counting until `addon-expiry` expires it, ENT-D8) |
| ENT-INV-5 | Trial overrides only applied when `state == EntitlementStateTrial` |
| ENT-INV-6 | Recompute is a no-op when computed set equals latest snapshot (no write, no event) |
| CONC-1 | Optimistic locking via `record_version` in WHERE (`entitlement_overrides` upsert, `quota_addons`, `quota_addon_shortfalls`); `ErrOptimisticLockConflict` on 0 rows |
| EVT-10 | `Enqueue` inside `RunInTx`; event and state commit atomically |
| CONS-1..4 | Transactional outbox; never hand-roll `outbox_events` INSERT |
| RLS-1 | Every tenant-scoped table: RLS enabled+forced, `tenant_isolation_<table>` policy on `app.tenant_id`, GUC transaction-local |
| RLS-6 | GUC is `SET LOCAL`, never session-scoped; never leaks across PgBouncer pooled backends |
| MIG-1 | Migrations on `origin/main` are immutable; always add a new numbered file |
| CACHE-1 | Cache errors degrade gracefully; Valkey is never a correctness dependency |

## Hooks in this session

| Trigger | Hook | Blocks |
|---------|------|--------|
| PreToolUse Edit/Write/MultiEdit | `hooks/guard-invariants.sh` | `.env`, immutable migrations (MIG-1), session-scoped RLS SET (RLS-6), `database/sql`, raw `pgxpool`/`pgx.Connect`, SNS/SQS SDK outside `cmd/server/main.go`, `outbox.Enqueue*` outside `eventbus/publisher.go`, adapter imports in `internal/core/*` |
| PostToolUse Edit/Write/MultiEdit | `hooks/gofmt.sh` | Runs `gofmt -w` on the touched `.go` file |

## Agents

| Agent | Use for |
|-------|---------|
| `invariant-reviewer` | Before any PR — checks all ENT-INV-*, CONC, EVT, RLS, MIG, CACHE invariants against the diff |
| `docs-consistency-reviewer` | Before any PR that changes behaviour, routes, events, env vars, CronJob names — catches stale docs |
| `contract-checker` | When another team sends a hand-off or contract change, before replying, or before changing a route, event, schema or auth rule — compares our contracts with the sibling repos' published contracts and code |

## Skills

| Skill | Invocation |
|-------|-----------|
| new-migration | `/new-migration <name>` — scaffolds numbered migration pair with RLS + touch_row() + GRANT |
| swag-regen | `/swag-regen` — `make swag` + `git diff docs/swagger/` |
