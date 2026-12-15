# Changelog

All notable changes to this service are documented here. Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versioning aligned with SemVer.

This service has never been deployed to any environment — there is no released version yet, so everything lives under `[Unreleased]`. Because of that, this file tracks only what is currently true and what is still outstanding, not a phase-by-phase build history; the full development diary is available via `git log` if it's ever needed.

## [Unreleased]

### Changed — platform libs bump, OWASP dep-check, mTLS-only gate, Swagger alignment, seed improvements (2026-12-14 – 2026-12-15)

- **Go dependencies** bumped to latest compatible versions (`go mod tidy`); Go toolchain remains 1.27.5. Platform libraries: `platform-gincommon/v2` v2.10.2, `platform-events/v2` v2.5.0, `platform-pgcommon/v2` v2.2.1, `platform-audit` v0.1.3.
- **OWASP Dependency-Check** CI gate added (`.github/workflows/validate-dependencies.yml`, `.github/scripts/dependency-check.sh`): blocks on CVSS ≥ 7.0; suppressions in `config/dependency-check-suppressions.xml` with mandatory reason, owner and expiry (30+ tool-dep false-positive packages suppressed using the same pattern as `commercial-billing`). Complements the existing Trivy and govulncheck gates (which remain primary).
- **`internalServiceRequired` now admits by mTLS principal only.** The `x-service-token` admission path was removed. Internal routes (`/api/v1/internal/*`) require a valid `X-Forwarded-Client-Cert` mTLS principal matching `BILLING_CALLER_PRINCIPAL`, `USAGE_METERING_CALLER_PRINCIPAL`, or `ENT_I1_READ_PRINCIPALS`; requests without a matching XFCC get `401`. The `headerServiceToken` constant and `ServiceToken` Swagger security definition were also removed. Local-dev callers that previously used `x-service-token` must now supply a matching XFCC or disable principal enforcement via empty env vars.
- **Swagger** UI and OpenAPI spec aligned with the org-membership standard: tags consolidated to `internal / tenant / operator / infra`; `infra` tag routes added (`InfraHandler` with health/readiness/metrics probe endpoints); `@Security ServiceToken` annotations removed from all internal-route handlers; `swagger.json` now deterministically sorted (python `sort_keys=True` normalisation added to `make swag` to prevent platform-dependent key-order differences). Swagger UI serves with `X-Frame-Options: DENY`, CSP, and optional `Authorization: Bearer` gate (`DOCS_AUTH_TOKEN`).
- **Seed script** (`scripts/seed-master.sh`) expanded with full manual API testing coverage for all existing routes.

### Added — `GET /api/v1/operator/tenants/:id/entitlements` operator effective-set read (HLD §11.4)

- Adds `GetEffectiveSetOperator` handler and registers `GET /api/v1/operator/tenants/:id/entitlements` on the operator route group (`operatorRequired` + `tenantIDGate`). Returns the same `EffectiveSetResponse` as ENT-I1 and ENT-T1 — computed limits, feature flags, trial profile, addon balance — in a single call. Closes the gap between HLD §11.4 (which listed this route in the IAM gateway catalogue) and LLD rev 1.50 (which silently dropped it without marking it as a target). Auth: `platform_operator` in `x-tenant-roles`; RLS bound from `:id` via `tenantIDGate`; read-only, no audit entry. Swagger docs regenerated. Tests: 200, 404 (snapshot not found), `custom_branding` on the wire (C-COM-6 coverage).

### Fixed — behaviour found by retest (most recorded in LLD rev 1.62)

- A nil UUID in `:id` answers `400 BAD_REQUEST` before any database access.
- A `TenantStateChanged` for a tenant Core no longer knows (I-17 `TENANT_NOT_FOUND`) is acked with a WARN instead of being retried into the DLQ.
- `plan_code` is sent to Catalog CAT-I2 as one escaped path segment.
- A recompute that loses a concurrent write returns the stored snapshot, not its own unsaved set.
- ENT-I3: a same-`request_id` drawdown that loses on a pack version answers the recorded request (ENT-INV-3); `period_start` and `recorded_at` are answered as stored (UTC, microseconds), so a replay is byte-identical.
- ENT-O1/ENT-O4: a numeric override `value` above `9007199254740991` (2^53 − 1) answers `400 INVALID_VALUE`; base plus add-on balance, and the ENT-D13 ceiling `V + Sc`, saturate at the int64 maximum instead of wrapping negative.
- ENT-O2: of concurrent removals of one override, exactly one answers `204` and writes history; the others answer `404 OVERRIDE_NOT_FOUND`. The `override-expiry` job skips an override already removed.
- A body whose declared `Content-Length` is over 1 MiB answers `413 PAYLOAD_TOO_LARGE` before it is read.
- ENT-O4: a trial override `value` ≤ 0 or above the cap answers `400 INVALID_VALUE` (it was `500`).
- ENT-O5: `total_tokens` above `9007199254740991` answers `400 INVALID_VALUE`.
- ENT-O1/ENT-O4: a body without `value` answers `400 INVALID_VALUE` (explicit `null` still means unlimited); a missing `reason` and a missing or non-positive `total_tokens` answer with their field codes (`REASON_REQUIRED`, `TOKENS_REQUIRED`). Swagger marks `value`, `reason` and `total_tokens` required.
- ENT-I1b and the operator plan refresh answer `503 UPSTREAM_UNAVAILABLE` / `503 CATALOG_UNAVAILABLE` when Core or Catalog is unreachable or answers 5xx (it was `500`).
- An ENT-I1b recompute that changes nothing rewrites the ENT-D13 token ceiling to `V + Sc`, so one call repairs a ceiling left stale by a failed write.
- Shortfall repeat escalation (QAS-7) counts every shortfall of the tenant, auto-accepted ones included, by UTC calendar quota period, plus the current one; it is counted inside the drawdown transaction.
- Docs only, no behaviour change (LLD rev 1.64): the monthly `quota-reset` rewrites the ENT-D13 ceiling with a plain `SET` as `V + Sc` (not `SET NX` + `EXPIRE`, not `S = 0`); the QAS-5 `billing.token_addon.shortfall_resolved` entry is written only when `FEATURE_AUDIT_SHORTFALL_RESOLVED` is on (default `false`); the as-built ENT-I3 answers (no `drawdown_shortfall` audit entry, a failed QAS-7 count fails the drawdown, `409 optimistic_lock_conflict` when no drawdown with that `request_id` was recorded) and ENT-O7's `400 reason_required` for a whitespace-only `reason` are recorded.

### Fixed — Notification namespace is `notification`, not `tender-app` (LLD rev 1.59)

- Notification's first hand-off named `tender-app`; it runs in its own `notification` namespace (their HLD v0.8, C-COM-5). As built, the `readCallers` entries would have refused every Notification call. `notification-router` and `notification-dispatcher` now use namespace `notification` (principals `cluster.local/ns/notification/sa/notification-router` and `…/notification-dispatcher`); pod labels and the GET-ENT-I1-only confinement are unchanged. The old `tender-app` principals are refused (unit and helm tests). The two earlier changelog entries below that name `tender-app` for Notification were corrected in place.

### Added — ENT-I1 returns `custom_branding` (Notification C-COM-6, LLD rev 1.60)

- ENT-I1 (and ENT-T1) gain `custom_branding`: the plan's `plans.custom_branding` value from Catalog (`none` or `logo`), passed through as the enum, never a boolean. Notification treats anything other than `none` as branded. It is not in `feature_flags`; **LLD rev 1.58's statement that it was is corrected.**
- Migration **000014** adds nullable `entitlement_snapshots.custom_branding`. A snapshot from before it reads `none` (Notification then uses the platform brand) until the tenant's next recompute; run `catalog-refresh` after deploying to fill every tenant. A branding-only plan change is not an ENT-INV-6 no-op and writes a new snapshot version.
- Additive response field; no event, route or auth change. Tests: service, DTO and Postgres round trip.

### Changed (2026-12-05 — Notification confirmed the pod labels)

- Notification confirmed `app.kubernetes.io/name: notification-router` and `notification-dispatcher` in `notification`; `readCallers` is unchanged and the "assumed" notes are replaced by "confirmed". Notification calls ENT-I1 with only `x-tenant-id` and `x-request-id`, reads `custom_branding` (now its own ENT-I1 field, see the C-COM-6 entry) and `chat_integrations` if Product gates it, caches 300 s and falls back to the platform brand on any failure.

### Changed — Notification admitted to ENT-I1 (hand-off C-COM-3, LLD rev 1.58)

- Helm `readCallers` gains `notification-router` and `notification-dispatcher` (`notification`), GET ENT-I1 only, staging and prod; `ENT_I1_READ_PRINCIPALS` carries both principals. Pod labels are assumed and must be confirmed by Notification. No code, route, event or schema change.

### Changed — platform library gaps closed: platform-gincommon v2.9.0, platform-pgcommon v2.2.0 (LLD rev 1.57)

- **Consumer spans** (`cmd/server/hooks.go`) use `gincommon.StartSpan` with `WithSpanKind`, `WithSpanLink` and `WithSpanAttribute`, and the outbox's span reference comes from `gincommon.SpanRefFromContext`; no OpenTelemetry import remains (PGC-1).
- **Pushgateway:** the reconciler pushes with `gincommon.PushMetrics`; `prometheus/push` is gone (PGC-2). A failed report-only job still skips the push.
- **RLS violations** are classified by `pgcommon.IsRLSViolation` (PGP-1).
- **Swagger:** `make swag` runs `tools/swaggerproblem`, which merges platform-gincommon's Swagger 2.0 Problem Details contract (`problem.SwaggerDefinitions`): error responses point at the shared `#/responses/<Name>` or `#/definitions/ProblemDetails`, and no definition is named after gincommon's internal package (PGC-3).
- **Guards:** `check-telemetry` and `check-database` allow no exceptions.
- **Tests:** the `init()` that pinned validation field names before shuffled tests ran is removed; gincommon v2.9.0 fixed the ordering.

### Changed — all events, outbox and dedup through platform-events (LLD rev 1.56)

- **Glue codec:** the service's own Glue Schema Registry codec is replaced by platform-events' `events.GlueCodec`. The service keeps only its schema definitions and a small `events.GlueClient` adapter over the AWS Glue client (`eventbus.GlueRegistry`), which the library deliberately leaves to services. Payloads, version resolution by definition and fail-fast at startup are unchanged.
- **SQS clients** for the consumers and the DLQ publisher are built by platform-events (`events.NewSQSConsumer`, `events.NewSQSDLQPublisher`) from `AWS_REGION` / `AWS_ENDPOINT_URL`; the server no longer creates an SQS client.
- **`processed_events` uses platform-events' inbox schema:** `MigrateSchema` applies `inbox.ApplySchema`, and migration **000013** converts the table 000001 created (`event_id uuid`, primary key `(event_id, consumer)`, unused `event_type` dropped). Recorded events are kept and still deduplicate.
- **Guards:** `make check-events` (in `make ci`; the scripts already ran in CI) now also rejects the SQS/SNS SDK anywhere, the Glue SDK outside its adapter, hand-built generic envelopes, and SQL on `outbox_dead_letters` or `processed_events`.

### Changed — all database access through platform-pgcommon (LLD rev 1.55)

- **System pool configuration** is read by `pgcommon.ConfigFromEnvWith` (`SYSTEM_DATABASE_URL`, or `SYSTEM_PG_HOST`/`_PORT`/`_USER`/`_PASSWORD`/`_DBNAME`/`_SSLMODE`; `postgres.SystemPoolConfigFromEnv`), and its pgcommon warnings are logged. An unset system DSN no longer falls back to assembling the app role's `PG_*`; outside dev the reconciler and worker still refuse to start without it. The server's required-env check now uses pgcommon's parsed DSN (`PG_HOST` alone was accepted but builds no DSN).
- **`MIGRATION_DATABASE_URL` is required outside local dev** (`pgcommon.MigrationDSNFromEnvStrict`) for `cmd/migrate` and the server's `RUN_MIGRATIONS` path; it silently fell back to the app DSN, which may be PgBouncer. Helm already sets it.
- **Connect and network failures** are classified as database unavailability (`pgcommon.IsUnavailable`, pgcommon v2.1.0); they reached callers unclassified.
- **Guard:** `check-database-access.sh` (CI, and `make check-database` in `make ci`) also rejects any other driver, pool, SQL toolkit or migrator, direct `DATABASE_URL`/`PG_*`/`SYSTEM_*` reads, and hand-rolled SQLSTATE comparisons. (Its one exception, the RLS-violation check, was removed in rev 1.57.)

### Changed — all logs, metrics and traces through platform-gincommon (LLD rev 1.54)

- **Third-party logs now reach the service logger.** The Temporal SDK (server, worker, `expiry`, `catalog-refresh`) used its own stdout logger, go-redis wrote to stderr, and Gin printed its debug output to stdout. All three now log through the platform-gincommon logger (`temporal.NewLogger`, the Valkey adapter, `routeGinDebugOutput`).
- **No more direct stderr output** once a binary's logger exists: startup and connection failures in `worker`, `expiry`, `catalog-refresh` and the reconciler are logger errors, and the server checks its required env vars after building the logger. Only the `init logger` fallback, printed when the logger itself cannot be built, remains.
- **Metrics:** the service's collectors use platform-gincommon's type aliases; production code no longer imports the Prometheus client (the Pushgateway exception was removed in rev 1.57).
- **Guard:** `make check-telemetry` (also in `make ci` and the `validate-quality` workflow) rejects any other logger, stdout/stderr write, Prometheus or OpenTelemetry import in production code. Allowed exception: the `init logger` fallback (the PGC-1 and PGC-2 exceptions were removed in rev 1.57).

### Changed — RFC 9457 Problem Details through platform-gincommon (LLD rev 1.53) — **breaking for clients matching `errorCode`**

- **Every error is a problem type of its own.** Each domain error has its own `type` (`https://errors.company.com/entitlements/<name>`) and `errorCode` (catalogue: `docs/errors.md`, constants: `internal/adapter/inbound/http/codes.go`), instead of one generic type per status. **Statuses are unchanged.** **Preserved:** ENT-I1/ENT-T1 with no snapshot still answer `404 NOT_FOUND`, which Usage & Metering and the AI team match; platform codes (`UNAUTHORIZED`, `FORBIDDEN`, `BAD_REQUEST`, `ROUTE_NOT_FOUND`, `METHOD_NOT_ALLOWED`, `REQUEST_TIMEOUT`, `INTERNAL_ERROR`) are unchanged. **Changed:** other 404s (e.g. `OVERRIDE_NOT_FOUND`), 409s (`CONFLICT` → `OPTIMISTIC_LOCK_CONFLICT`, `SHORTFALL_ALREADY_RESOLVED`, …), 503s (`SERVICE_UNAVAILABLE` → `DATABASE_UNAVAILABLE`, `UPSTREAM_UNAVAILABLE`, …), and domain validation (`BAD_REQUEST` → `VALIDATION_FAILED` with a `validationErrors` entry carrying the JSON field and a field `code`).
- **Context the domain attached is sent** as RFC 9457 extension members (e.g. `quota_ceiling`); it was dropped.
- **Unexpected errors** are passed to platform-gincommon unclassified: a generic 500 with no detail, counted in `platform_unclassified_errors_total`.
- **Health checks** answer a 503 `NOT_READY` problem naming the failing check; `/readyz` and `/livez` used to write the raw error text, which could carry hostnames or SQL.
- **Request binding** uses `gincommon.ShouldBindJSON` everywhere; ENT-O2's optional body now rejects malformed JSON (400) instead of ignoring it.
- **Swagger:** every operation lists `application/problem+json`, and its error responses reference the shared Problem Details contract (since rev 1.57, merged by `tools/swaggerproblem`).
- **Tests:** `problem_contract_test.go` checks the contract through the full router for 400, 401, 403, 404 (resource and unknown route), 405, 409, 500 (error and panic) and 503.

### Added — dependency and shortfall metrics and alerts (LLD rev 1.52)

- **Outbound call metric.** `commercial_entitlements_dependency_request_seconds{dependency,operation,outcome}` times every I-17 and CAT-I2 call (`iamclient`) and UM-I2 call (`usagemetering`); `outcome` is `success` (2xx), `failure` (4xx) or `error` (5xx, timeout, transport). `dependency` and `operation` are approved labels in `scripts/check-metrics.sh`, which now also checks histogram label lists.
- **Shortfall backlog.** New read-only reconciler job `shortfall-report` (Helm CronJob, `45 * * * *`; 7 CronJobs now) reads `ShortfallRepository.BacklogStats` (`domain.ShortfallStats`) on the system pool and pushes four gauges to the Pushgateway: `commercial_entitlements_addon_shortfalls_unresolved{status}`, `…_addon_shortfalls_escalated_unresolved`, `…_addon_shortfalls_overdue` and `…_addon_shortfall_tenants_current_period`. New env var `SHORTFALL_REVIEW_DAYS` (default 7) sets the overdue age.
- **Alerts** (`app-alerts.yml` and the PrometheusRule): `CommercialEntitlementsAddonShortfall` (an open shortfall, or more than Helm `shortfallAlert.tenantsPerPeriod` = 5 tenants this month), `…AddonShortfallEscalated`, `…AddonShortfallsUnresolved` (overdue), `…UpstreamErrors` (error rate above `upstreamErrorAlert.ratePerSecond` = 0.1/s) and `…ConsumerLag` (p99 of the Tier 1 `platform_event_propagation_seconds` from platform-events above `consumerLagAlert.p99Seconds` = 60 s). `…ReconcilerJobFailed` now covers every job and `…ReconcilerJobStale` uses each job's interval (it fired on the daily and monthly jobs). `app-alerts.yml` gains `…ConsumedEventSchemaViolation` and `…BillingRefConflict`. `make alerts-test` runs `promtool` on the rules and on `deploy/observability/app-alerts.test.yml`.
- **Dashboard and runbooks.** `business-health.json` shows the backlog, dependency error ratio and p95, and consumer lag; the drawdown panel now queries `drawdown_total`. Runbooks and the metric registry list the new metrics and alerts.

### Changed — unbuilt design decided (LLD rev 1.51)

- **Docs only, no code change.** Every unbuilt part of the LLD is either dropped (the as-built behaviour is now the specification: the whole-catalogue ENT-I2, ENT-O5 `action`/`billing_ref`/default expiry, extra ENT-O6 filters, metrics already covered by the libraries, first-read compute on ENT-I1, the operator rebuild route and `FORCE_REBUILD`, `Idempotency-Key` on operator calls) or kept as a labelled target with owner and trigger (TGT-1 Temporal fan-out, TGT-2 ENT-O5 `shortfall_id` and `config.quota_addon.corrected`, TGT-3/TGT-4 metrics and alerts — built in rev 1.52, TGT-5 per-route latency SLOs). §4 DDL and the ER diagram are rewritten from migrations 000001–000012.

### Changed — dependencies and images to latest (2026-12-03)

- **Go 1.27.4** (`go.mod`, builder `golang:1.27.4-alpine`). Every module in `go.mod` is at its latest release (`go get -u -t ./...`, `go get -u tool`): platform-events v2.4.0, platform-gincommon v2.8.0, platform-pgcommon v2.1.0 (all additive, no behaviour change; OpenTelemetry 1.47.0 security fixes), AWS SDK v2 (core v1.49.0, Glue v1.178.1, SNS v1.48.3, SQS v1.53.3, STS v1.54.0), gopsutil v4.26.11 and the lint tooling. platform-audit v0.1.2, gin, pgx, go-redis, Temporal SDK, testcontainers and swag were already current.
- **Runtime image on Debian 13:** `gcr.io/distroless/static-debian13:nonroot`, certs stage `debian:trixie-slim`; digests re-pinned (`make pin-base-images`, `.docker-digests`). A full Trivy scan of the image reports no findings, so the four debian12 suppressions in `.trivyignore` are removed.
- **PostgreSQL 19** everywhere: docker-compose, the testcontainers suites (postgres, integration, e2e) and the CI service. The compose volume now mounts `/var/lib/postgresql` (Postgres 18+ images refuse the old `.../data` mount). **Local data:** an existing `postgres_data` volume from Postgres 17 cannot be opened by 19; recreate it (`docker compose down -v`) or `pg_upgrade` it.
- **Local stack:** Valkey 9, PgBouncer v1.26.1-p0 (pinned, was `latest`), Floci 2.6.0, Floci UI 0.9.0, Temporal `auto-setup` 1.29.7 (the last release of that image).

### Fixed — faults found while aligning the docs (LLD rev 1.50)

- **Catalog recomputes failed.** `CatalogFanoutWorkflow` passed `"CatalogFanoutWorkflow"` as the recompute cause, which is not an `effective_set_cause` value, so every catalog-driven recompute that wrote a snapshot failed. It now passes `catalog_refresh`, and the activity refuses an unknown cause up front (non-retryable).
- **Outbox tuning in Helm had no effect.** `OUTBOX_CONCURRENCY` and `OUTBOX_CLAIM_LEASE` are not read by platform-events v2.3.0; Helm, `.env-example` and docker-compose now set `OUTBOX_PUBLISH_CONCURRENCY` and `OUTBOX_CLAIM_LEASE_DURATION`.
- **A stalled audit runner never restarted the pod.** The liveness probe hit `/healthz` (always 200); it now hits `/livez`, which fails only when the AL-5 runner's loop is dead or stuck, never during an Audit Log outage.
- **DLQ forwarding never ran.** With `SQS_MAX_RECEIVE_COUNT` unset, the library's 5 equalled the queues' RedrivePolicy 5, so SQS redrove first. Helm now sets `4`.
- **Tenant purge left overrides behind (LLD §15.2 step 1).** `TenantMembershipsPurged` now deletes the tenant's `entitlement_overrides` on both queues that deliver it, with a `removed` history row and a `config.entitlement_override.removed` AL-5 entry each (history is kept, B-2). The membership queue now also deletes trial rows, and a failed trial purge redelivers the event instead of only logging. Deletion uses `DELETE … RETURNING`, so when both queues purge at the same moment the history gets one `removed` row per override, not two; the trial rows are deleted without a nested recompute, so a purge makes one I-17 call.
- **Catalog events were never schema-checked.** `PlanCatalogChanged` on `catalog-entitlements-q` is validated against a new consumed schema mirroring Catalog's (enums left open); AsyncAPI 1.8.0 lists the queue.
- **Unused settings.** `IAM_CATALOG_API_KEY` removed from Helm and `.env-example`; `cmd/migrate` now honours `MIGRATE_TIMEOUT` (Helm `10m`, below the Job deadline).
- **409 docs.** A version conflict is a plain `409 CONFLICT` with no version in the body; the LLD no longer promises one.

### Changed — documentation aligned with the code (LLD rev 1.50)

- **LLD, README, ARCHITECTURE, `docs/architecture` and `.claude/` now describe the service as built on `main`.** Docs only, no behaviour change. Corrected: routes and auth (gateway identity headers on tenant and operator routes; mTLS principal or `x-service-token` on internal routes), binaries and the six CronJobs, package tree, tables and grants (migrations 000001–000012), cache keys and TTLs, events and queues, env vars and defaults, metrics and alerts, Helm settings, library versions, and the local stack (Postgres 17, Valkey 8, Floci). Design the code doesn't implement (the Temporal fan-out, ENT-I2 whole catalogue, the ENT-O5 `action` enum, about 15 metrics, the shortfall alerts) is marked "as built" in the LLD and kept as the target until decided.

### Changed — AI team ENT-I1 admission namespace (Retrieval and Generation compatibility check)

- **The AI team's Retrieval and Generation API is admitted from `llm-rag`, not `tender-app`.** `tender-app` is Tender's namespace and the AI team withdrew it; `llm-rag` is their proposal, pending Platform (their PL-11). Helm `readCallers.llm-retrieval-generation.namespace` and the admitted principal (`cluster.local/ns/llm-rag/sa/llm-retrieval-generation`) changed; ServiceAccount, pod label, port and the GET-ENT-I1-only confinement did not. If Platform assigns another namespace, only that value changes. The old `tender-app` principal is now refused (unit test). LLD rev 1.49.
- **ENT-I1's error contract is stated as built (LLD §5.4).** Callers match the problem's `errorCode`: `404 NOT_FOUND` means no snapshot for the tenant, `404 ROUTE_NOT_FOUND` an unknown path; both are stable. The LLD no longer describes a first-request cold compute or a `503 upstream_unavailable` from ENT-I1: neither is built, and a read never computes. Docs only.

### Fixed — AL-5 audit delivery (Audit Log compatibility check)

- **No audit entry could reach Audit Log.** Three faults, all fixed:
  - Helm `AUDIT_LOG_BASE_URL` was empty, so delivery was off everywhere. It is now `http://iam-audit-log.iam.svc.cluster.local:8080`.
  - The client had no `SourceService`, so `cmd/server` would have panicked once the URL was set. It now sends `commercial-entitlements`, with caller domain `commercial` (D-25).
  - The app role lacked `UPDATE, DELETE` on `pending_audit_entries`, so the runner refused to start. Migration **000012** grants them.
- **Outbox dead-lettering was denied.** The app role lacked `DELETE` on `outbox_events` and any grant on `outbox_dead_letters`, so a record that ran out of attempts was retried forever instead of dead-lettered, unseen by the DLQ alerts. Migration 000012 grants them.
- **Migration 000012 also grants `DELETE` on `entitlement_snapshots`.** `ForgetTenant` (membership consumer, tenant gone in Core) was denied in a deployed environment. The integration tests' blanket grants (every table and every sequence) hid these gaps; they are removed, so tests run with only the migrations' grants.
- **`tenant_entitlements_changed` carries envelope actor `commercial-system`** (D-30), so Audit Log attributes it to the commercial service account.
- **The `expiry_deferred` `reason` is capped at 1024 bytes**, keeping the metadata under Audit Log's 8192.
- **`deploy/monitoring/` is now `deploy/observability/`;** the prometheus-adapter rule's namespace is `observability`.
- **Docs:** an unknown entry type is retried until Audit Log registers it, not parked; the startup admission probe claim is removed.

### Changed — Usage & Metering compatibility check

- **Prometheus namespace is `observability`** (with the Pushgateway and OTel collector), as the chart already admits; LLD §2 and §10 said `monitoring`. HLD §3.3 and the Billing and Usage & Metering charts say `monitoring` and should align.
- **LLD:** the SNS filter value is the wire type `tenant_entitlements_changed`, not `TenantEntitlementsChanged` (a subscription provisioned from the old text would receive nothing); the ENT-I3 error list adds `503` and the router's `404`/`405`.
- The gateway namespace stays `gateway` until Platform edge answers HLD D-H2.

### Changed — mesh enrollment of the reconciler (Usage & Metering P8 E-1, E-2)

- **Reconciler CronJob pods get a native Istio sidecar** where Istio is enforced (`callers.istio.enabled`: staging, prod): `sidecar.istio.io/inject: "true"`, `sidecar.istio.io/nativeSidecar: "true"`. UM-I2, CAT-I2 and I-17 read our principal from mTLS; without injection the calls were refused under STRICT PeerAuthentication, and a classic sidecar would keep the Job pod alive so `addon-expiry` never ran again (`concurrencyPolicy: Forbid`). Needs Kubernetes 1.29+ and Istio 1.24+.
- **The migrate hook Job opts out** (`sidecar.istio.io/inject: "false"`): it only talks to Postgres, and a sidecar would hang the release.
- **E-2:** UM-I2 settlement stays in the reconciler. The worker (not deployed) needs Usage & Metering to admit `commercial-entitlements-worker` before it runs with `FEATURE_ADDON_EXPIRY_SETTLEMENT` on.

### Changed — ENT-D11 shortfall dispositions (Usage & Metering S-1 to S-5)

- **ENT-O7 is `PATCH /api/v1/operator/tenants/:id/quota-addon-shortfalls/:shortfall_id`** (HLD §11.4), with `If-Match: <record_version>`. The old `POST …/entitlements/addons/shortfalls/:shortfallId/resolve` (approve/reject) is removed.
- **Migration 000011:** statuses `open`, `under_review`, `resolved`; a resolved shortfall has a `resolution` (`accepted_loss`, `entitlement_correction`, `metering_correction`, `billing_escalation`) and a derived `disposition_owner` (`commercial`, `entitlements`, `usage_metering`); every resolution but `accepted_loss` needs `disposition_ref`; `reason` is required; `record_version` locks ENT-O7. Auto-acceptance within tolerance is `resolved` / `accepted_loss` by the commercial system.
- **ENT-O6 across tenants:** `GET /api/v1/operator/quota-addon-shortfalls` (`status`, `limit`, `cursor`) reads through `list_shortfalls_all_tenants`, a `SECURITY DEFINER` function, so the server holds no BYPASSRLS pool. The per-tenant list stays.
- **Only `entitlement_correction` recomputes** (S-3). AL-5 `billing.token_addon.shortfall_resolved` on every disposition behind `FEATURE_AUDIT_SHORTFALL_RESOLVED` (off until `iam-audit-log` v0.6.0 is deployed; Audit Log accepted the shape). ENT-O7 needs the operator's `sub` (the audit actor) in `x-user-id`: a missing one answers `401` (platform middleware), one that is not a UUID `403` (LLD rev 1.63).
- Metric label values: `shortfall_raised_total{status}` ∈ `auto_accepted`, `open`; `shortfall_resolve_total{disposition}` is the resolution or `under_review`. The business-health dashboard panel queried a label and metric that did not exist; fixed.

### Changed — UM-I2 answers and ENT-I3 latency (Usage & Metering U-1 to U-5)

- **ENT-I3 answers without waiting on IAM (U-3).** The advisory recompute after a drawdown runs in the background in the server (bounded at 30 s, detached from the request); inside a caller's transaction it stays inline. A drawdown leaves the ENT-D13 ceiling unchanged, so only `addon_balance` on ENT-I1 waits for it.
- **`503 SETTLEMENT_DISABLED` (U-1)** and the month-boundary `503 INGEST_BEHIND` (U-2) are named in the client, the `CommercialEntitlementsAddonExpiryDeferred` alert text, the observability runbook and LLD §8.8/§20.7. Both already defer the expiry.

### Changed — event type name and conversion reset (Usage & Metering E-1, E-2)

- **E-1:** the AsyncAPI message is named `tenant_entitlements_changed`, the type on the wire (envelope `type`, SNS `EventType`, Glue schema). It was named `TenantEntitlementsChanged`, which never appears on the wire, so filters and type mappings written from the contract missed every event. AsyncAPI 1.7.0 also documents the `EventType` attribute and the subscription filter. No wire change.
- **E-2:** `FEATURE_CONVERSION_RESET` is on (Helm `"true"`, code default `true`): Product decided P-6 Option B (reset at conversion). It must equal Usage & Metering's value in every environment; `false` is the joint rollback.

### Fixed — Usage & Metering contract-test findings (EC-1 to EC-4)

- **EC-1: RLS now admits the tenant's rows.** Nothing bound `app.tenant_id`, so every server transaction ran as the app role with no tenant: ENT-I1 answered `404` on a Valkey miss, ENT-I3 answered `500`, and consumer writes failed the policy. `port.WithTenantID` records the tenant; `postgres.TenantGUCProvider` (the server pool's `GUCProvider`) binds it when a transaction opens; `tenantIDGate` binds the path tenant; every service method that takes a tenant binds it (the consumers); `RunInTx` and the repositories bind an inbox transaction they join with `set_config('app.tenant_id', $1, true)`. A transaction already bound to one tenant refuses another. `cmd/worker`, which lists tenants across tenants, uses the BYPASSRLS system pool (`SYSTEM_DATABASE_URL`, required outside dev), as the reconciler does; `cmd/catalog-refresh` binds the tenant like the server. Compose now sets `IAM_ORG_BASE_URL`, which the server requires at startup. New `test/postgres/tenant_binding_test.go` runs the router and an inbox transaction with the production provider.
- **ENT-T1 checks the caller's tenant** (LLD §5.4): `x-tenant-id` must equal `:id`, and `x-tenant-roles` must hold `tenant_owner` or `tenant_admin`; `403` otherwise. It was not enforced.
- **EC-4: the ENT-I1 `state` set is the as-built one** (`active`, `trial`, `grace_period`, `suspended`, `offboarded`, `provisioning`; never `read_only`), now documented in LLD §4, §5.4, §7.2 and §8.5 and as the swagger enum.
- **EC-2: Glue schema name `tenant_entitlements_changed`** in `init-floci.sh`, `make schema-register`/`schema-verify`/`schema-prune`, `schema-prune.yml` (which would have pruned the live schema as an orphan) and the runbook. A fresh local stack starts again.
- **EC-3: `VALKEY_URL=redis:6379` dialled localhost.** A `redis://` URL is now parsed only when it has a host; compose uses `redis://redis:6379`.

### Added — Workflow admitted to ENT-I1 (W-3, W-4)

- Workflow confirmed the identities (CD-29), so their `readCallers` entries are on: **Workflow Definition** (`workflow-app/workflow-definition-service`, reads `limits.workflow_template_limit`) and the **Workflow Execution API** (`workflow-app/workflow-execution-service-api`, pods `component: api`, reads `feature_flags`). GET ENT-I1 only, staging and prod. Workflow sets its Entitlements address per environment once we confirm the deployment there.

### Changed — one name for the entitlements topic (UM-OQ-4)

- The SNS topic is **`entitlement-events`** everywhere, the HLD's name, as Usage & Metering proposed to the Commercial TL. It had been `iam-entitlements-events` (AsyncAPI), `commercial-entitlements-events` (local dev, `.env-example`, IAM README) and `commercial.entitlements.events` (README). The LLD names Usage & Metering's queue **`entitlement-usage-q`**, as theirs does. The ARN is configuration (`SNS_TOPIC_ENTITLEMENTS_ARN`): no code change. Local dev: re-create the floci container so `scripts/init-floci.sh` creates the new topic. The Glue registry keeps its name, `commercial-entitlements-events`.

### Added — ENT-I1 read callers (AI team C-1; Workflow W-3/W-4)

- **The AI team's Retrieval and Generation API is admitted to ENT-I1, read-only.** It reads `feature_flags` (`dedicated_workflow_queue`) when a run starts. New Helm `readCallers` list: for each enabled entry the NetworkPolicy admits its pods by namespace **and** pod labels, the Istio policy admits its principal to `GET /api/v1/internal/tenants/*`, and the server gets the principal in **`ENT_I1_READ_PRINCIPALS`**. In the app, `billingReadOnly` becomes `readOnlyCallers` and confines these callers, like Billing, to GET ENT-I1. Staging and prod only: dev has no mesh to verify the principal, so it admits no read caller. An enabled entry must name its namespace, service account and a non-empty pod selector.
- **Workflow Execution (W-4) and Workflow Definition (W-3) were never admitted** in any environment, although the LLD listed them. They now are (see above). Tender is not admitted yet: its identity is unconfirmed.

### Fixed — `feature_flags` could be `null`

- The ENT-I1/ENT-T1 response passed `feature_flags` through unchanged, so a set with no flag list answered `null`, although the contract says it is always an array. Workflow Execution and the AI team treat a non-array as unreadable and fall back. It is now always an array (`[]`).

### Added — override and deferral audit entries (Audit Log D-32)

- **Overrides were never audited.** Subscription overrides now write `config.entitlement_override.set` / `.removed` (operator actor, `scope: "subscription"`), and expiry writes `config.entitlement_override.expired` (Commercial system actor). The reconciler's `override-expiry` job now runs `OverrideService.ExpireDueOverrides` with the audit outbox wired; it had its own copy of the loop and wrote nothing.
- **Trial overrides (ENT-O4)** are audited under the same types with `scope: "trial"`, as Audit Log decided. `PUT …/trial-overrides/:limitKey` accepts an optional `reason`. Their automatic deletion at conversion or purge is not audited.
- **`billing.token_addon.expiry_deferred`** is written on a pack's first deferral (ENT-D8), behind **`FEATURE_AUDIT_EXPIRY_DEFERRED`** (default `false`). Turn it on per environment once `iam-audit-log` v0.6.0, which adds the type, is deployed there.
- Every new entry passes `platform-audit` validation (`test/unit/audit_entries_valid_test.go`). LLD rev 1.38.

### Fixed — every AL-5 audit entry was invalid and dropped

- **Audit Log found all five `recordAudit` call sites invalid.** `platform-audit` validates entries when they are enqueued and drops an invalid one (logged, counted in `platform_audit_invalid_entries_total`); the business transaction still commits, so the entry was silently lost. Nothing was lost in practice, because the service is not deployed.
  - **Actor:** `platform_operator` and `system` are not AL-5 actor types (and `system`'s id `commercial-entitlements` is not a UUID). Operator actions now carry `{user, <operator sub>}`; automated ones (pack expiry, purge forfeiture) carry the Commercial system actor `{service_account, 00000000-0000-0000-0000-0000000000c1}`, as Billing does.
  - **`action` and `source_event_type`** were never set. Now per Audit Log LLD §7.1: `granted`/`TokenAddonGranted`, `revoked`/`TokenAddonRevoked` (operator revoke and purge forfeiture), `expired`/`TokenAddonExpired`, and `set`/`TrialAssignmentSet` for the trial assignment.
  - **Test:** new `auditrecorder.ValidateEntry` applies platform-audit's own `audit.Validate`; `TestAuditEntries_PassPlatformAuditValidation` runs every real flow's entry through it, and the old shapes are shown to fail.
- **Trial-assignment entry renamed** `config.trial_profile.set` → `config.trial_assignment.set`, the name Audit Log accepted (D-32). It ships in `iam-audit-log` v0.6.0 with `billing.token_addon.expiry_deferred`; until that release is deployed, AL-5 answers 422 and `platform-audit` keeps the rows pending and retries them until it is (no requeue needed). LLD rev 1.37.

### Fixed — reconciler metrics never reached Prometheus; GO-2026-5932 suppression removed

- **`PROMETHEUS_PUSHGATEWAY_URL` was empty in every Helm values file**, so no reconciler metric was pushed and the ENT-D8 alert `CommercialEntitlementsAddonExpiryDeferred` could not fire. Helm now sets the platform Pushgateway `http://pushgateway.observability.svc.cluster.local:9091` (the address Billing uses) for every environment. The push uses a context detached from the run's deadline, so a run that timed out still pushes. A failed push still only logs a warning. Helm test pins the variable on every CronJob in dev, staging and prod.
- **`.trivyignore`: GO-2026-5932 removed** before its 2026-12-03 expiry. `golang.org/x/crypto` is at v0.59.0; a Trivy scan (DB of 2026-11-29) of all six binaries finds nothing with every suppression disabled.
- **A wrapped domain error answered 500.** `HandleError` mapped only `*DomainError`; a bare sentinel wrapped with `fmt.Errorf` — notably `ErrOptimisticLockConflict` from a concurrent ENT-I3 drawdown — fell through to `500 INTERNAL_ERROR`. Wrapped sentinels now map to their status (`409 CONFLICT` for a lock conflict).
- **LLD error appendix corrected:** errors are RFC 9457 problems whose `errorCode` is per status (`404` → `NOT_FOUND`), not the snake_case domain codes the table listed. ENT-I1 for a tenant without a snapshot answers `404 NOT_FOUND` (the LLD said `tenant_not_found`); an unknown route `404 ROUTE_NOT_FOUND`; a wrong method `405 METHOD_NOT_ALLOWED`. Asked by Usage & Metering to tell an unknown tenant from a client bug.
- Reviewer agents updated: `invariant-reviewer` no longer flags deferred packs (past `expires_at`, still `active`) as an ENT-INV-4 breach and checks the ENT-I3 request/ledger model; `contract-checker` covers UM-I2 and the ENT-I3 caller restriction. LLD rev 1.36.

### Changed — operator request limit (QA findings, 2026-11-28)

- **D-031 1 MiB request body limit on operator routes.** POST/PUT/PATCH bodies under `/api/v1/operator` over 1 MiB (`1 << 20`, the IAM siblings' value) are rejected with `413 PAYLOAD_TOO_LARGE` before the service runs.

### Fixed — QA findings (2026-11-28 to 2026-11-30)

- **D-014 override value.** An override `value` must be `> 0`; it is checked before any database call (`400`, field code `INVALID_VALUE`).
- **D-029 / D-032 / D-033.** `api_rate_limit_rps` with `value: null` is `400` (`RPS_CANNOT_BE_UNLIMITED`) on overrides and trial overrides; deleting a trial override that does not exist is `404` (`TRIAL_OVERRIDE_NOT_FOUND`).
- **D-034 add-on list and remove under PgBouncer.** The refund-sum array argument is sent as `uuid[]` text.
- **D-037 audit reason cap.** An override audit entry's `reason` is cut at 2 KiB on a UTF-8 boundary in the AL-5 metadata only (`reason_truncated`, `reason_length`); the stored reason is unchanged.
- **D-027 service identity on Core and Catalog calls.** Our client now sends the `commercial-system` identity headers (`x-user-id` and `x-tenant-roles: commercial-system`; `x-tenant-id` = the tenant for Core I-17, the nil UUID for Catalog CAT-I2/CAT-I2a) to Core I-17 and Catalog CAT-I2/CAT-I2a; Core and Catalog return `401` without them.
- **D-039 Core `feature_flags`.** Core's I-17 sends `feature_flags` as the override-delta object (iam-org-membership `GetPlanContext`, `domain.Tenant.FeatureFlags map[string]any`), not an array. It is decoded and merged as Core does (plan flags first, tenant keys win per key; `false` removes a flag, `true` or any other non-null value sets it). Missing, `null` or `{}` means no overrides; the effective set stays a sorted list.
- **D-040 PgBouncer `jsonb` parameters.** `jsonb` parameters are sent as strings so snapshot and plan cache writes work under PgBouncer.
- **D-041 empty `changed_keys`.** `changed_keys` is an empty array, not null, when only state, trial profile or feature flags change.
- **D-047 trial overrides only for the `custom` profile.** Recompute applies `trial_entitlement_overrides` only when the tenant's trial profile is `custom` (LLD §4.2 TTA-4); before, any trial tenant got them. The rows stay stored and apply again if the profile goes back to `custom`.
- **D-045 Temporal workflow IDs and task queues.** Catalog fan-out runs on `TEMPORAL_TASK_QUEUE` (default `ent-catalog-fanout`) with workflow ID `ent-catalog-fanout:{plan_code}:{trigger_id}` (the `PlanCatalogChanged` event id, or `refresh-{record_version}` from the `catalog-refresh` CronJob); expiry fan-out on `TEMPORAL_EXPIRY_TASK_QUEUE` (default `ent-expiry-fanout`) with `ent-expiry-fanout:{hour, UTC}`. Both reject a duplicate ID and treat AlreadyStarted as done (LLD §8.6, §8.7). `cmd/worker` polls both queues.

### Fixed — ENT-I3 drawdowns failed against Postgres; ENT-I3 documented as built (UM-OQ-2); EN-B tidy-ups

- **Every ENT-I3 drawdown failed in the database.** `RecordDrawdown` wrote one `quota_addon_drawdowns` row per request without an `addon_id`, but the table is a per-pack ledger (`addon_id NOT NULL REFERENCES quota_addons`, `tokens_consumed > 0`): every drawdown hit the foreign key, and a shortfall-only request hit the CHECK. Unit tests use in-memory fakes, so nothing caught it.
  - **Migration 000010** adds `quota_addon_drawdown_requests` (one row per request: requested / covered / shortfall tokens, unique `(tenant_id, request_id)`, RLS, `SELECT, INSERT` only) and `quota_addon_drawdowns.drawdown_request_id`. The `request_id` unique index moves from the ledger to the request table.
  - ENT-I3 writes the request row and one ledger row per pack drawn (FIFO); a shortfall references the request. The API (path, body, `201` response) is unchanged.
  - New Postgres tests drive ENT-I3 end to end: pack drawdown, a request spanning packs, several requests per period, replay, shortfall-only.
- **UM-OQ-2:** the LLD described ENT-I3 as `POST …/quota-addons/drawdowns` with one drawdown per tenant and period. It now matches the code: `POST /api/v1/internal/tenants/:id/entitlements/drawdown`, body `{limit_key, tokens_consumed, period_start, request_id?}`, idempotent on `request_id`, several per period. No per-period unique constraint.
- **EN-B:** removed the unused `Cache.ResetUsageCounter` (counters are month-keyed; Entitlements only deletes old months). The ENT-D13 decision row now says the Rate Limit Service increments the counter; the LLD's base HLD is v0.73. The e2e harness creates the `entitlements_app` and `commercial_entitlements_app` roles before migrating, so `make test-e2e` runs again.
- **CI runs the e2e suite:** new `e2e` job in `validate-test.yml` (`make test-e2e`), in parallel with `test`; `ci.yml` and `release.yml` wait for it.
- **Wrong method on a known route now answers `405`** (RFC 9457 problem, with `Allow`) instead of `404`. Unknown paths still answer `404`. The e2e test P7-ERR-003 expected this; it had been hidden while the e2e harness could not start.
- LLD rev 1.35.

### Added — `addon_balance` on ENT-I1 (EN-4 / UM-5)

- **Usage & Metering could not split the plan quota from the add-on balance.** ENT-I1 (and ENT-T1) now return `limits.llm_token_quota_monthly.addon_balance`: the remaining balance of the tenant's active packs, already included in `value`, omitted when 0, absent when `value` is `null` and on every other key. Shape agreed with Usage & Metering (their LLD §18.1.1); they compute `base = value − addon_balance`. This unblocks their `FEATURE_ADDON_DRAWDOWN`, and so UM-I2 (ENT-D8).
  - Computed in recompute step 5 and stored with the snapshot's limits, so it has the same `version` as `value`. The ENT-INV-6 no-op guard compares it, so a balance change with an unchanged total still writes a new version (and lists `llm_token_quota_monthly` in `changed_keys`, whose `value` may then be unchanged).
  - Additive: no event or AsyncAPI change. LLD rev 1.34 (§4.6, §5.4).

### Added — settle add-on packs before expiry (ENT-D8, UM-OQ-5)

- **A pack expiring mid-month lost the tokens used from it since the last settlement.** The `addon-expiry` job expired a due pack and zeroed it without asking Usage & Metering to settle first. It now runs `AddonService.ExpireDueAddons`, oldest pack first:
  - With **`FEATURE_ADDON_EXPIRY_SETTLEMENT=true`** (default `false`), each pack is settled through Usage & Metering **UM-I2** (`POST /api/v1/internal/tenants/:id/usage/addon-settlements`, `Idempotency-Key: settle:<addon_id>:<expires_at>:<attempt_at>`, new per hourly attempt because Usage & Metering replays a repeated key for 24 h), new adapter `usagemetering`, `USAGE_METERING_BASE_URL`, `USAGE_METERING_TIMEOUT` (30 s). `200` or `404 TENANT_NOT_METERED` → expire; anything else → **defer**: the pack stays active with its tokens and the next run retries.
  - After a settlement the pack is **re-read** before it is expired, because UM-I2's ENT-I3 drawdown changed it.
  - **Migration 000009:** `quota_addons.expiry_deferred_since`, `expiry_attempts` (cleared on expiry).
  - Metrics `commercial_entitlements_addon_expiry_deferrals_total`, `…_addon_expiry_deferred_packs`, `…_addon_expiry_deferred_max_age_seconds`; alert **`CommercialEntitlementsAddonExpiryDeferred`** (Helm `addonExpiryDeferAlert`: 6 h, 50 packs). The gauges come from the reconciler through the Pushgateway (`PROMETHEUS_PUSHGATEWAY_URL`).
  - After three consecutive UM-I2 failures the rest of the run's packs are deferred without calling Usage & Metering; deferral writes and gauges are not cut off by the run's deadline; a version conflict after settlement re-reads and retries. `cmd/worker` (Temporal `ExpiryFanoutWorkflow`) wires the settler under the same flag.
- **The reconciler's `addon-expiry` wrote no audit entry.** It now uses the add-on service with the AL-5 audit outbox wired, so `billing.token_addon.expired` is written there too, carrying `tokens_settled` and the deferral history. Audit Log has no `billing.token_addon.expiry_deferred` type yet (AL-5 answers `422`), so the first deferral is logged, not audited.
- Helm sets `USAGE_METERING_BASE_URL` to `http://commercial-usage-metering.commercial.svc:8080` (Usage & Metering's address in every environment); their policies already admit the reconciler pods. Keep the flag off until Usage & Metering confirms UM-I2 is served in the environment. LLD rev 1.33 (§8.8).

### Fixed — Usage & Metering hand-off UM-OQ-6 and UM-OQ-3

- **`quota-reset` deleted last month's usage counters before Usage & Metering read them (UM-OQ-6).** The job runs at 00:00 UTC on the 1st and cleared month M−1; Usage & Metering takes its final API sample at 00:00:05 and re-reads for late re-closes. It now clears month **M−2** (`clearedPeriod`). Counters are month-keyed, so keeping M−1 does not change enforcement. Retention of ≥ 7 days is the Rate Limit Service's (it writes the keys); the LLD's "end of period + 60 s" TTL was not something this service sets and is corrected.
- **Any in-mesh caller with an `x-service-token` could record a drawdown (UM-OQ-3).** ENT-I3 is now admitted only for `cluster.local/ns/commercial/sa/commercial-usage-metering` where Istio is enforced (staging, prod):
  - Istio DENY `AuthorizationPolicy` `*-ent-i3-caller` refuses `POST */entitlements/drawdown` from any other principal (Usage & Metering is in `commercial`, which the ALLOW policy admits wholesale).
  - App check `drawdownCallerRequired` on new env `USAGE_METERING_CALLER_PRINCIPAL` answers `403` to any other caller, token or not. `internalServiceRequired` also admits that principal, so Usage & Metering no longer needs `x-service-token`.
  - New Helm values `usageMeteringCaller`. Dev (no mesh) renders neither, so ENT-I3 there is unchanged.
- Tests: `clearedPeriod`, ENT-I3 caller matrix (`usage_metering_caller_test.go`), Helm (`test/helm/usage_metering_caller_test.go`). LLD rev 1.32.

### Changed — ENT-D13 token ceiling is authoritative (UM-OQ-1, ENT-D13a–e)

UM-OQ-1 (HLD v0.73 CD-62) made this service the only writer of the Gateway token ceiling `quota:tenant:{id}:llm_token_quota_monthly`; the Rate Limit Service enforces against it and refuses a tenant whose key is missing (fail-closed, ENT-RISK-1).

- **ENT-D13a — value `V + Sc`.** The ceiling adds back the covered tokens of this month's drawdowns (`DrawdownRepository.SumCoveredInWindow`), so a mid-period settlement no longer drops it below the entitlement. A shortfall gives no headroom. If `Sc` cannot be read the write is skipped (logged at error) instead of publishing `V` alone.
- **ENT-D13b — rewrites.** `quota-reset` now **SETs** every snapshot tenant's ceiling with the new month's `Sc` (it used `SET NX`, which never replaced last month's value). Recompute still SETs after every committed write; the R-1 refresh stays for TTL only.
- **ENT-D13c — explicit unlimited.** An unlimited quota is written as the string `unlimited` (`domain.QuotaCeilingUnlimited`) and restored by R-1. It was a `DEL`, which fail-closed would have refused. New `Cache.DeleteQuotaCeiling` is used only by `ForgetTenant` (F1). **Must be deployed before the Rate Limit Service turns fail-closed on (UM-OQ-14).** The Rate Limit Service must read the sentinel as no limit.
- **ENT-D13d — not best-effort.** Ceiling writes are retried 3× in-request (25 ms, 50 ms backoff) and counted in `commercial_entitlements_quota_ceiling_writes_total{kind,outcome}`; new alert `CommercialEntitlementsQuotaCeilingWriteFailing` (critical). The rate-limit Valkey must run `maxmemory-policy noeviction` (AI team).
- **ENT-D13e — conversion counter reset (off by default).** With `FEATURE_CONVERSION_RESET=true`, `TenantConverted` records the reset at the event time (new table `quota_counter_resets`, **migration 000008**), deletes the tenant's token counter for the month and rewrites the ceiling without the trial part's drawdowns. Stays off until Product decides E-7 / P-6.

### Fixed — plan changes now reach tenants without Temporal (option A, ENT-RISK-4)

- **Plan and trial-profile changes never reached existing tenants in any Helm environment.** There is no Temporal worker and `TEMPORAL_HOST_PORT` is empty, so on `PlanCatalogChanged` the server refreshed only the cached plan and skipped the fan-out; Catalog also publishes that event without an outbox. New **reconciler job `catalog-refresh`** (hourly `15 * * * *`, Helm CronJob):
  - Fetches the catalog (CAT-I2).
  - For each plan whose definition (trial profiles included) differs from the one last applied in `plan_catalog_cache`: writes it to the plan cache, recomputes every tenant on the plan (new `SnapshotRepository.ListTenantIDsByPlanAfter`, paged, BYPASSRLS pool, `CauseCatalogRefresh`), and records it as applied only when every recompute succeeded, so a failure retries next run.
  - The bulk read (which Catalog may serve from a 60 s cache) only **detects** a change. A changed plan is then read fresh (`CatalogService.RefreshPlan`, which also warms the plan cache), and that fresh definition is what is recomputed and recorded. A stale bulk read whose fresh definition equals the applied one is skipped.
  - A tenant Core no longer knows (I-17 `TENANT_NOT_FOUND`) is forgotten (`ForgetTenant`, snapshot deleted) and is not a failure, so one leftover snapshot cannot block a plan forever.
  - The run stops and exits non-zero when it is out of time or after 20 consecutive recompute failures (Core unavailable); the plan is not marked applied and the next run retries.
  - It catches lost events too. Latency is up to one hour.
  - Temporal (ENT-D10, option B) remains the long-term path.
- **`override-expiry` and `addon-expiry` never recomputed.** The reconciler never set `jobs.Context.EffectSvc`, so expired overrides and packs were removed but tenants kept the old limit until their next event. The reconciler now builds the full effective-set service on its pool, with the same recompute metrics hook as the server. A failed recompute in either expiry job is now counted in `Failed` (it was only logged).
- **Reconciler Job pods had no labels, so Catalog's and Org & Membership's NetworkPolicies would drop their calls.** Both admit Entitlements by namespace `commercial` plus pod label `app.kubernetes.io/name: commercial-entitlements`, and labels sat only on the CronJob object. Job pods now carry `app.kubernetes.io/name: commercial-entitlements-reconciler`, `app.kubernetes.io/component: reconciler` and the job name. These are deliberately not the Service selector labels. **Requires** Catalog and Org & Membership to admit that label (their chart changes); until then the reconciler cannot reach IAM.
- **CronJob deadline.** `activeDeadlineSeconds` was 900 s, the same as `RECONCILER_TIMEOUT` (15 m), so Kubernetes killed a long run before it could log or push metrics. It is now per job, defaulting to 1200 s.
- **Every I-17 read failed in a deployed environment.** `IAM_ORG_BASE_URL` was not declared in the Helm values and `IAM_CATALOG_BASE_URL` was empty. Both now default to the in-mesh IAM addresses (`iam-org-membership.iam.svc.cluster.local:8080`, `iam-catalog-admin.iam.svc.cluster.local:8081`); `.env-example` gains `IAM_ORG_BASE_URL`.
- Job, Postgres and Helm tests. LLD rev 1.29 (§13 CronJob table, §16.4 ENT-RISK-4).

### Fixed — trial profiles lost on plan refresh (Catalog CAT-I2a gap)

- **Catalog's single-plan read returns no `trial_profiles`.** `iam-catalog-admin` CAT-I2a (`GET /internal/plans/:code`) is served by `FindByCode`, which does not load `plan_trial_profiles`. `CatalogService.RefreshPlan` runs on every plan-cache miss (10 min) and every `PlanCatalogChanged`, including the CAT-5a trial-profile PATCH itself. It cached that incomplete plan, so default and `custom` trial tenants were recomputed onto the paid plan's limits (unlimited on Enterprise), defeating E-6. `RefreshPlan` now takes the **trial profiles only** from the bulk CAT-I2 read when the single read has none. Base limits stay from the fresh single read, because the bulk read may come from Catalog's 60 s `cat:plans` cache. The bulk call has a 2 s timeout, since it can run inside an inbox transaction. A failed or also-empty bulk read keeps the single result and logs it, never fatal. Unit tests. The real fix is Catalog's: `entitlements-handoff-to-catalog-trial-profiles.md` (CAT-1). LLD rev 1.28.

### Fixed — refunds for unknown tenants without a pack; quota-ceiling TTL docs

- **R-1 Quota ceiling key could expire for a stable tenant.** `quota:tenant:{id}:llm_token_quota_monthly` (TTL 32 days) was set only when a recompute wrote a snapshot, so a tenant with no change for 32 days lost it and the Rate Limit Service had no ceiling. New `Cache.RefreshQuotaCeiling` (`SET NX` + `EXPIRE`: restores a missing key, extends the TTL, never replaces a newer value) is called by a no-op recompute outside a transaction, and monthly by `quota-reset` for every tenant with a snapshot (new `SnapshotRepository.ListLimitsAfter`, paged, reconciler BYPASSRLS pool). It is skipped inside an inbox transaction, where the snapshot may be uncommitted (ENT-RISK-3). Failures are counted and logged, never fatal (CACHE-1).
- **F1 Gone tenants kept their snapshot (and would have been refreshed forever); `TenantOffboarded` dead-lettered.** I-17 hides offboarded and purged tenants, so the recompute after `TenantOffboarded` or `TenantMembershipsPurged` gets `TENANT_NOT_FOUND`. `TenantOffboarded` retried that into the DLQ, and neither event removed the snapshot. Now `EffectiveSetService.ForgetTenant` deletes the snapshot (new `SnapshotRepository.Delete`, in the inbox transaction) and the cached set and ceiling, and the event is acked, as LLD §7.2 / §15.2 already specified. Wired on both queues via `WithTenantForgetter`. `TenantConverted` is unchanged.
- **LLD §16.4 Risks and assumptions (new):** ENT-RISK-1 (the above, mitigated); **ENT-RISK-3, high:** in inbox join mode, recompute writes Valkey before the inbox transaction commits, so a rollback can leave the cache ahead of Postgres. This is tracked as platform debt with a target rule ("cache only after commit") and candidate designs. ENT-ASM-1: offboarding is treated as irreversible.
- **A refund whose purchase never arrived dead-lettered even when the tenant was gone.** `ApplyBillingRefund` returned `addon not found` and retried forever. When no pack exists, it now asks Core (I-17): on `TENANT_NOT_FOUND` the refund is dropped with a warning and the event acked, because no purchase will come for an offboarded or purged tenant. For a known tenant, or when Core cannot be reached, it keeps retrying (the purchase may be late). Unit tests plus a Postgres test through the real inbox transaction.
- **Docs: `quota:tenant:*` TTL is 32 days** (`quotaCeilingTTL`), not 90 s (LLD) or 330 s (ARCHITECTURE.md, `cache-strategy.mmd`). LLD §6.3 now gives the real staleness bound (the next recompute that writes a snapshot) and notes that the key is not refreshed on no-ops or deleted at purge. LLD rev 1.27.

### Fixed — purged-tenant add-on events; cache TTL docs (open-items hand-off T-1, T-2)

- **T-1 A Billing add-on event for a purged tenant dead-lettered.** `ApplyBillingPurchase` and `ApplyBillingRefund` returned "recompute failed, event will retry" when I-17 no longer knew the tenant, so an event Billing committed before an offboarding or purge (outbox retry, refund) and delivered after it ended in the DLQ. Now, on I-17 `tenant_not_found`, a purchase forfeits **this event's pack** in the same transaction (status `forfeited`, AL-5 `billing.token_addon.revoked`, reason `tenant_purged`; other packs are left to the purge, E-9) and acks with a warning; a refund is recorded and acked. Any other recompute error still retries. Unit tests, plus a Postgres test through the real inbox transaction.
- **I-17 404s are no longer all `tenant_not_found`.** `iamclient.FetchTenantSubscription` returns `ErrTenantNotFound` only for Core's `application/problem+json` body with `errorCode` `TENANT_NOT_FOUND`. A 404 from a wrong `IAM_ORG_BASE_URL`, a renamed route or the mesh is now a retryable error; with T-1 and E-9 it would otherwise have forfeited paid packs.
- **T-2** LLD: ENT-I1 cache TTL is 5 min (code), not 60 s. `domain/entitlement.go`: the doc comment now says the `trial` reason applies to `api_requests` only (behaviour unchanged since E-10).
- LLD rev 1.26.

### Changed — trial token add-ons (Commercial HLD v0.69 P-5; E-9, E-10)

- **E-10 Trial tenants may buy token add-ons.** `addon_eligibility.llm_tokens` is now eligible in `trial` state unless the effective token quota is unlimited (`unlimited_quota`, P-5d). `api_requests` stays ineligible with `reason: "trial"`, since only token add-ons are allowed during a trial. An expired trial is `suspended`, so it gets `not_active` (P-5f). Billing enforces the cap, owner-only and USD rules. During a trial the combined limit is the trial-profile quota plus the add-on balance, and packs survive conversion; both already held.
- **E-9 Purge never forfeited the add-on balance.** `TenantMembershipsPurged` only recomputed; the LLD said the packs were deleted, which the `ON DELETE RESTRICT` drawdown and refund ledgers would refuse anyway. Now every active pack moves to the new status `forfeited` (migration `000007`) with a zero balance, inside the inbox transaction, with one AL-5 `billing.token_addon.revoked` entry (reason `tenant_purged`). This applies on both queues that carry the event, and a failure redelivers it. `TenantConverted` / `TenantOffboarded` never forfeit. An I-17 `tenant_not_found` on the post-purge recompute no longer rolls the forfeiture back. New `port.AddonForfeiter`; consumers get it via `WithAddonForfeiter`.
- LLD rev 1.25: QA-3, EVT-9, §4.2/§4.4 (status enum, migration 000007), §5.4 `addon_eligibility`, §7.2 purge row.

### Fixed — trial profile resolution and ENT-O3 audit (HLD v0.68 reply, E-6 / E-8)

- **E-6 Default trial tenants received the paid plan's limits.** `computeEffectiveSet` applied Catalog trial-profile values only when a `tenant_trial_assignments` row existed; with no row (the default Trial-Specific case) nothing was applied, so Enterprise trials were unlimited. No row now means `trial_specific`, and ENT-I1 returns `trial_profile: "trial_specific"`. `custom` now uses the `trial_specific` entry as its base (it looked up a `custom` entry that Catalog never publishes); `full_plan` keeps the plan row. New tests cover the no-row, `trial_specific`, `reduced_plan` (with `NULL` inherit), `full_plan`, `custom` and non-trial cases.
- **E-8 ENT-O3 had no reason and no audit.** `PUT /operator/tenants/:id/entitlements/trial-profile` now requires `reason` and writes AL-5 `config.trial_profile.set` (with `previous_profile` on change) in the assignment transaction. `recordAddonAudit` renamed `recordAudit`, since it is now shared. Swagger regenerated. **Pending:** Audit Log has to add `config.trial_profile.set` to its taxonomy; until then the entries wait in `pending_audit_entries` (platform-audit treats the 422 as version skew).
- **ENT-INV-6 guard ignored `trial_profile`.** `effectiveSetUnchanged` compared plan, state, model tier, flags and limits only, so a profile change with identical limits (e.g. `trial_specific` → `custom`, or the E-6 `NULL` → `trial_specific` backfill) left ENT-I1 stale. Existing trial tenants get one snapshot write and one `TenantEntitlementsChanged` on their next recompute. A Catalog plan with no entry for the resolved trial profile now logs a warning (the trial falls back to the plan limits).
- `scripts/test_runner.py`, `scripts/run_need_test.py`: ENT-O3 body matched to the real contract (it never matched `AssignTrialProfileBody`).
- LLD rev 1.24: ENT-O3 rewritten to the implemented contract; operator trial route paths corrected (`/entitlements/trial-profile`, `/entitlements/trial-overrides/:key`).

### Changed — dependencies updated to latest (2026-11-27)

- Every module in `go.mod` updated to its latest version (`go get -u -t ./...`, `go get -u tool`, `go mod tidy`). Runtime: `github.com/redis/go-redis/v9` v9.24.0 → v9.24.1 and indirect patch/minor bumps (e.g. `aws/smithy-go`); platform libraries were already current. Tooling: `golangci-lint` v2.5.0 → v2.15.0 (with its linters), swag's `go-openapi` dependencies (generated Swagger unchanged). Test stack: testcontainers' `moby`, `klauspost/compress`, `gopsutil`.
- `.golangci.yml`: the test-path exclusions were under the golangci-lint v1 key `issues.exclude-rules`, which v2 ignores (`config verify` failed). Moved to `linters.exclusions.rules`; with v2.15's stricter `noctx` they now apply as intended.
- Valkey adapter tests: the shared container now also waits for the mapped port, and per-test setup uses a separate client with normal timeouts. The service client's deliberate 50 ms read / 100 ms dial budget (CACHE-1) made the cold first command intermittently time out under `-race`.

### Fixed — Billing hand-off F-3 / F-4 (BL-OQ-20 W-5, W-6)

- **F-3 Billing refunds could be applied twice.** A refund was idempotent only on the envelope ID, and `processed_events` is pruned after 8 days, so a DLQ redrive, a visibility-timeout cycle past the prune, or a re-publish under a new envelope ID removed tokens again. New append-only ledger `quota_addon_refunds` (migration `000005`, RLS, SELECT/INSERT grant) keyed by Billing `refund_id`; `ApplyBillingRefund` claims it with `ON CONFLICT DO NOTHING` in the same transaction as the pack update (replay → no change; `refund_id` of another tenant, or reused for another purchase of the same tenant → `commercial_entitlements_billing_ref_conflict_total{reason="refund_ref_other_tenant"|"refund_ref_other_purchase"}`, ack). `ApplyBillingRefundRequest.BillingRef` and the refund event's `billing_ref` are now `uuid.UUID`. `AddonService.WithRefundRepository`; without it refunds fail closed.
- **ENT-D16 — `total_tokens` is immutable; refunds live in the ledger and pack status.** A refund no longer touches `total_tokens` (the old in-memory decrement was never persisted anyway, so refunded packs looked partly used and could not be removed). A pack whose refunds cover its whole purchased quantity moves to the new status `refunded` (migration `000006`); one emptied by draws plus refunds becomes `consumed`. `RemoveAddon` uses consumed = total − remaining − refunded (refunds are not use) and rejects non-active packs with `invalid_action`. `ListAddons` and the operator listing return `refunded_tokens`, `consumed_tokens` and `removable` (Swagger regenerated). `RefundRepository.SumByAddon` reads the ledger.
- **F-4** ENT-D15 recorded: `TenantEntitlementsChanged{cause: addon_change}` (including drawdowns) is allowed under S-8. LLD §7.1 `cause` enum aligned with AsyncAPI/code; `domain.EffectiveSetCauses` + a drift test over the domain, the schema and the LLD. The `CommercialEntitlementsBillingRefConflict` alert now groups by `reason`.

### Fixed — Billing ↔ Entitlements compatibility (Billing hand-off BL-OQ-28)

- **B-1 Glue-framed events were dead-lettered.** `sqspipeline.NewConsumer` now adds `events.WithConsumerCodec(events.GlueDecodeCodec{})` for all four queues. Outside dev every producer publishes Glue-framed messages; platform-events v2.3.0 fails a `schema_id`-bearing message on a consumer with no codec, so a paid add-on was charged but never granted.
- **B-2 Billing could not call ENT-I1.** `internalServiceRequired` admits Billing by its mTLS principal (last `X-Forwarded-Client-Cert` URI = `BILLING_CALLER_PRINCIPAL`), and `billingReadOnly` keys on that principal (still GET ENT-I1 only). Istio rule changed from the non-existent `*/effective-set` / `*/quota-ceilings` to `GET /api/v1/internal/tenants/*`; the Deployment gets `BILLING_CALLER_PRINCIPAL`. `release.yml` namespace default `default` → `commercial`.
- **B-3 Billing subscription changes raced Core.** `TenantStateChanged` now recomputes for Billing causes (`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue`) and whenever plan or status changed. Snapshots now record Core's tenant `record_version` in `source_record_version` (it was always 0), and the upsert refuses a snapshot computed from an older one — otherwise a recompute that read I-17 before Core committed, but wrote last, would overwrite the relay's result.
- **B-4 Consumed schemas were never enforced.** `ValidatingCodec.ValidateConsumed(queue, eventType)` maps each inbound schema per queue; a violation is dead-lettered on first delivery.
- **B-5** `InboundBillingEvent` replaced by `InboundBillingPlanChangedEvent`, `InboundBillingSubscriptionCancelledEvent`, `InboundBillingReactivatedEvent` (Billing's wire shapes); undecodable subscription events are dead-lettered instead of acked. Schemas `inbound_billing_tenant_*.json` added (AsyncAPI 1.6.0, B-6).
- **B-8 Re-claimed `billing_ref`.** `AddonRepository.Insert` uses `ON CONFLICT … DO NOTHING`: the old unique violation aborted the inbox transaction, so the "drop and ack" never committed and the event dead-lettered silently. New metric `commercial_entitlements_billing_ref_conflict_total{event_type,reason}` and critical alert `CommercialEntitlementsBillingRefConflict`.
- **B-7** LLD rev 1.22 aligned with the code (ENT-I1 callers and wire shape, §7.2, §10.2, §13.1).
- **E-4** decision recorded (LLD ENT-D14): purchased add-on balance stays on the trial snapshot after a conversion reversal; no code change.

### Added

- **Enterprise Platform Observability Standard — metrics, logs, traces, DB, events all through platform libs only:**

  - **Two new Tier-3 metrics** (`internal/adapter/outbound/metrics/`):
    - `commercial_entitlements_consumed_event_rejected_total{consumer,event_type,reason}` — incremented in `sqspipeline.Handler` when `ValidatingCodec` rejects an inbound payload before it reaches the domain handler; `reason=schema_violation`; drives `CommercialEntitlementsConsumedEventSchemaViolation` alert.
    - `commercial_entitlements_rls_violations_total{violation_type}` — incremented in `postgres.wrapConnErr` when PostgreSQL returns SQLSTATE 42501 + "row-level security" message; `violation_type=cross_tenant_access`; drives `CommercialEntitlementsRLSCrossTenantAccess` compliance alert.

  - **Metric construction migrated to `gincommon.New*`** — `internal/adapter/outbound/metrics/registry.go` now uses `gincommon.NewCounterVec`, `gincommon.NewHistogramVec`, `gincommon.NewCounter` (never raw `prometheus.New*`). The `"commercial"` domain was ratified in platform-gincommon v2.7.0 and `OBSERVABILITY_DOMAIN` now defaults to `"commercial"` in all binaries (was `"billing"` pending ratification).

  - **`events.InitMetrics` and `pgmetrics.InitWithIdentity`** added to `cmd/worker/main.go` and `cmd/catalog-refresh/main.go`. Both binaries create an outboxPublisher and pool; without initialisation the `platform_outbox_*` and `platform_db_*` counters were silently dropped.

  - **`pgcommon.ConfigFromEnv()` warnings now logged** in `cmd/worker/main.go` and `cmd/catalog-refresh/main.go` (were silently discarded with `_`).

  - **`isRLSViolation` now uses `pgcommon.SQLState(err)`** (`postgres/db.go`) instead of a plain string match for `"42501"`. This is the correct pgcommon API for SQLSTATE inspection without importing pgconn directly.

  - **`ErrNoSchema` sentinel fixed** (`eventbus/validating_codec.go`) — changed from `fmt.Errorf("no schema")` to `errors.New("no schema")`, making `errors.Is` identity checks correct across the package. The dead `err.Error() == "no schema"` string fallback in `isNoSchemaErr` was removed.

- **`check-metrics` target added to `make ci`** — `Makefile` runs `bash scripts/check-metrics.sh` as part of the CI gate, enforcing namespace classification, naming conventions, counter/histogram suffix rules, prohibited high-cardinality labels, and approved label vocabulary (18 metrics validated).

### Changed

- **`OBSERVABILITY_DOMAIN` default: `"billing"` → `"commercial"`** in `cmd/server`, `cmd/reconciler`. `cmd/worker`, `cmd/catalog-refresh`, `cmd/expiry` already hardcoded `"commercial"`. All binaries are now consistent; `deploy/helm/values.yaml` updated accordingly.

- **`RECONCILER_TIMEOUT` default: `5m` → `15m`** (`deploy/helm/values.yaml`) — addon-expiry triggers one IAM call (10 s timeout) per pack; 1 000 packs × 10 s = 167 min worst-case; 15 min is a safe default for typical fleet sizes.

- **AWS SDK v2 patch update** (5 direct deps, 11 transitive):

  | Module | Before | After |
  |---|---|---|
  | `aws-sdk-go-v2/config` | v1.33.21 | v1.33.22 |
  | `aws-sdk-go-v2/credentials` | v1.21.3 | v1.21.4 |
  | `aws-sdk-go-v2/service/glue` | v1.177.0 | v1.177.1 |
  | `aws-sdk-go-v2/service/sns` | v1.48.0 | v1.48.1 |
  | `aws-sdk-go-v2/service/sqs` | v1.53.0 | v1.53.1 |

  `govulncheck ./internal/... ./cmd/...` — **no vulnerabilities found**.

### Fixed

- **IAM upstream compatibility gaps (iam-catalog-admin, iam-org-membership, iam-realm-provisioner):**

  - **iamclient: split base URL + correct URL paths** — `baseURL` split into `catalogBaseURL` (`IAM_CATALOG_BASE_URL`, targets iam-catalog-admin) and `orgBaseURL` (`IAM_ORG_BASE_URL`, targets iam-org-membership). URL prefix corrected from `/internal/v1/` to `/api/v1/internal/` for both `FetchPlan` and `FetchTenantSubscription`. `FetchTenantSubscription` path corrected to `.../plan-context` (was `.../subscription`). Both upstreams use Istio mTLS — dead `x-api-key` header and `IAM_CATALOG_API_KEY` env var removed.

  - **iamclient: `FetchAllPlans` added** — calls `GET {IAM_CATALOG_BASE_URL}/api/v1/internal/plans` (CAT-I2 bulk); added to `port.IAMClient`. `cmd/catalog-refresh` now bootstraps an empty `plan_catalog_cache` via `FetchAllPlans` on first deploy rather than failing silently with zero plan codes.

  - **`domain.Plan` JSON tags** — all `Plan` fields now carry explicit `json:"..."` tags matching iam-catalog-admin's `PlanResponse` snake_case shape (`"llm_token_quota_monthly"`, `"api_request_budget_monthly"`, etc.). Without these tags Go's JSON decoder decoded snake_case keys silently to nil, breaking quota enforcement for every tenant.

  - **`port.TenantSubscription` wire alignment** — JSON tags added matching I-17 shape (`PlanCode→"plan"`, `State→"status"`); `FeatureFlags []string` added (`json:"feature_flags,omitempty"`) for per-tenant O-4 operator delta; dead `TrialProfile` field removed (commercial-entitlements is the system of record for trial profiles via `tenant_trial_assignments`).

  - **`mapSubscriptionState` extended** — `past_due`/`cancelled` → `grace_period`; `trial_expired` → `suspended`. Previously these were unhandled and fell through to the default `suspended`, losing the grace-period distinction.

  - **`mergeFeatureFlags` in `effective_set.go`** — plan-baseline feature flags are now unioned with the per-tenant O-4 delta from I-17 `feature_flags[]`. Result is deduped and sorted for stable `effectiveSetUnchanged` comparison (ENT-INV-6). Previously only plan flags were used, ignoring operator-set per-tenant flags entirely.

  - **`TenantSuspended`, `TenantReactivated`, `TrialExpired` added to `tenant_consumer.go`** — these events arrive from iam-realm-provisioner on `tenant-entitlements-q` (CD-6, CD-49) but were previously silently ACK'd without calling Recompute, so entitlement snapshots were never updated on suspension, reactivation, or trial expiry.

  - **`dedup.go` `knownEventTypes` corrected** — `TenantProvisioned` (never published) replaced with `TenantIdentityProvisioned`; `TrialExpired`, `TrialReactivated`, `TenantConverted`, `TenantMembershipsPurged`, `TenantSubscriptionUpdated` added; comments updated to group by queue.

  - **Inbound event wire shapes fixed** — `InboundTenantEvent` trimmed to `{TenantID}` only (RP publishes no extra fields); `InboundMembershipEvent` gains `actor_id` matching `TenantMembershipsPurgedPayload`; `InboundCatalogEvent` fields corrected (`plan_code`→`code`, stale `record_version`/`occurred_at` removed, `change_type` and `feature_set` added).

  - **cmd/server startup validation** — `IAM_ORG_BASE_URL` added to required env-var check; server aborts at startup if unset.

  - **LLD** updated to rev 1.21: §3.2 iamclient paragraph, §3.3.3 event list, §7.2 consumed events (added `TenantIdentityProvisioned` and `TenantSubscriptionUpdated` rows), §12 config (`IAM_CORE_BASE_URL` → `IAM_ORG_BASE_URL`, `IAM_CATALOG_API_KEY` removed, `IAM_CATALOG_TIMEOUT` added), §18.1 and §18.2 integration details. AsyncAPI bumped to v1.5.0: `tenantEntitlementsQueue` channel and `consumeTenantLifecycleEvents` operation added.

- **E-3 read-race fix: conversion-revert recompute** — `membership-entitlements-q`
  consumer now subscribes to `TenantStateChanged{cause:TrialReactivated}` from
  iam-org-membership instead of relying on Realm Provisioner's `TrialReactivated`
  event. Because iam-org-membership publishes via transactional outbox *after* its
  own DB commit, an I-17 call on receipt always returns the post-revert `trial` state.
  Dead `TenantConverted` and `TenantOffboarded` case handlers removed from
  `membership_consumer.go` — those events arrive on `tenant-entitlements-q` from
  Realm Provisioner, not from iam-org-membership. `dedup.go` `knownEventTypes`
  updated accordingly.

- **Stale env var names in LLD §14 config table** — `SNS_TOPIC_ARN` →
  `SNS_TOPIC_ENTITLEMENTS_ARN`; `SQS_BILLING_QUEUE_URL` →
  `SQS_BILLING_ENTITLEMENTS_QUEUE_URL`; `SQS_TENANT_QUEUE_URL` →
  `SQS_TENANT_ENTITLEMENTS_QUEUE_URL`; `SQS_CATALOG_QUEUE_URL` →
  `SQS_CATALOG_ENTITLEMENTS_QUEUE_URL`; `SQS_MEMBERSHIP_QUEUE_URL` →
  `SQS_MEMBERSHIP_ENTITLEMENTS_QUEUE_URL`. Names now match `.env-example` and
  `cmd/server/main.go`.

- **ENT-D7 decision note** — corrected incorrect file reference from
  `membership_consumer.go → handleConverted` to `tenant_consumer.go → handleOffboard`.

- **Consumer event names (BL-OQ-14 / billing gap)** — Billing consumer was
  listening for `BillingSubscriptionActivated`, `BillingSubscriptionUpdated`,
  `BillingSubscriptionSuspended`, `BillingSubscriptionReactivated`,
  `BillingTrialStarted`, `BillingTrialExpired` — none of which Billing
  publishes. Corrected to `TenantPlanChanged`, `TenantSubscriptionCancelled`,
  `TenantReactivated`. Trial cause now derived from `payload.TrialProfile`
  instead of the event-type name.

- **E-2 / BL-OQ-20 — Refund lookup used wrong key** — `ApplyBillingRefund`
  was calling `GetByID(purchase_ref)` (the addon's internal UUID), which never
  matches. Changed to `GetByBillingRef(tenantID, purchaseRef.String())` so the
  lookup correctly finds the grant by Billing's purchase ID stored in
  `billing_ref`.

- **Review-1 — Malformed purchase/refund events silently acked** —
  `handleAddonChanged`, `handleAddonPurchase`, and `handleAddonRefund` were
  returning `nil` on unmarshal failure, causing silent message loss. Now return
  `fmt.Errorf(...)` so the consumer NACKs and the message goes to DLQ after
  max retries.

- **Review-2 — Failed recompute after grant swallowed** — `ApplyBillingPurchase`
  and `ApplyBillingRefund` were logging a warning and returning `nil` on
  recompute failure. Now propagate the error so the consumer NACKs and retries.
  Grant insert is idempotent via `billing_ref`, so retries are safe.

- **Review-3 — Add-on expiry used 365 days instead of calendar 12 months** —
  `ApplyBillingPurchase` used `time.Hour * 24 * 365`. Changed to
  `AddDate(1, 0, 0)` for correct calendar-month expiry.

- **Review-4 — Cross-tenant `billing_ref` triggered retry loop** —
  `AddonRepository.Insert` now detects postgres unique violation
  (`23505`) on `uq_quota_addons_billing_ref` and returns
  `ErrBillingRefAlreadyClaimed`. `ApplyBillingPurchase` handles this with an
  `Error`-level log and silently acks (retrying is pointless; the unique index
  would keep firing).

### Added

- `InboundTenantStateChangedEvent` domain type (`domain/event.go`) — payload for
  iam-org-membership's `TenantStateChanged` event (fields: `tenant_id`, `status`,
  `previous_status`, `plan`, `previous_plan`, `changed_at`, `cause`).

- `ErrBillingRefAlreadyClaimed` sentinel error in `domain/errors.go`.
- Migration `000002_addon_billing_ref` — adds `billing_ref TEXT` column and
  `uq_quota_addons_billing_ref` partial unique index to `quota_addons`
  (E-1 / BL-OQ-4).

### Changed

- LLD updated to rev 1.20: `TenantStateChanged` consumer row added (§7.2),
  EVT-10 invariant added (§7.7), package layout updated, ENV var names corrected
  (§14), ENT-D7 file reference corrected, AsyncAPI bumped to v1.4.0.

- LLD `commercial-lld-entitlements-service.md` updated to rev 1.19: ENUM
  rename, `quota_addons` DDL alignment, migration 000002 documented,
  `addon_eligibility` response field, 5 reconciler CronJobs, `AuthorizationPolicy`
  Helm resource, `billing_ref_already_claimed` error taxonomy entry, EVT-8
  Temporal fan-out correction.
