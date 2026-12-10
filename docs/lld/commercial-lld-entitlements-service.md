# Entitlements Service — Low-Level Design

## Tender Management SaaS Platform — Commercial Domain

| Field | Value |
|---|---|
| Document type | Low-Level Design (LLD) |
| Service | Entitlements Service (`commercial-entitlements`) |
| Go module | `github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements` |
| Version | 1.65 |
| Date | December 2026 |
| Status | Draft for review |
| Owner | Commercial Team |
| Namespace / service account | `commercial` / `commercial-entitlements` |
| Base HLD | Commercial Domain HLD **v0.74** §5.2 (v0.74 is the Notification hand-off: Notification admitted to ENT-I1, rev 1.58; no change to this service's design otherwise) |
| Sibling LLDs | `iam-lld-org-membership-service.md` (Core, rev 2.41), `iam-lld-catalog-admin-config-service.md` (Catalog, **v1.57**), `iam-lld-audit-log-service.md` (Audit Log, v0.29) |
| Deployment stage | Phase 1 (MVP) — not yet deployed to any environment |

### Revision history

| Rev | Date | Change |
|---|---|---|
| 1.65 | 2026-12-07 | **Docs only, no behaviour change.** (1) §7.2 `membership-entitlements-q` `TenantMembershipsPurged` row: the text "deleting the snapshot, Valkey key and trial assignments here is not implemented yet" is replaced by the as-built handler (`handlePurge`): packs forfeited, subscription overrides deleted with a `removed` history row and AL-5 entry each, trial assignment and trial overrides deleted, all in the inbox transaction; then one recompute, and on I-17 `TENANT_NOT_FOUND` `ForgetTenant` drops the snapshot, `ent:tenant:{id}` and the ceiling key with no `TenantEntitlementsChanged`, as rev 1.62 point (4) and §15.2 already state. (2) §18.1 I-17 and §18.2 CAT-I2: the service-identity headers the client sends are stated (D-027): `x-user-id` and `x-tenant-roles` = `commercial-system`; `x-tenant-id` = the tenant on I-17 and the nil UUID on CAT-I2 (`iamclient/client.go` `setServiceIdentityHeaders`). |
| 1.64 | 2026-12-07 | **As-built statements corrected or recorded (docs only, no behaviour change).** (1) §6 ceiling row and ENT-RISK-1: the monthly `quota-reset` job rewrites the ENT-D13 ceiling with a plain `SET` (`SetQuotaCeiling`), not `SET NX` + `EXPIRE`; only a no-op recompute outside a transaction refreshes with `SET NX` + `EXPIRE`. (2) ENT-D13b and the §19 test row: `quota-reset` writes `V + Sc` for the new month (Sc is computed, not assumed 0), not `S = 0`. (3) QAS-5: the `billing.token_addon.shortfall_resolved` entry is written only when `FEATURE_AUDIT_SHORTFALL_RESOLVED` is on (default `false`), as ENT-I3 step 4 already said. (4) ENT-I3: no `billing.token_addon.drawdown_shortfall` audit entry is written (no code or flag produces it); a failed QAS-7 repeat count fails the drawdown and rolls the transaction back; a drawdown can answer `409 optimistic_lock_conflict` when the version-guarded pack update loses and no drawdown with that `request_id` was recorded (step 4 and §17 already state these). (5) ENT-O7: a whitespace-only `reason` answers `400 reason_required`; a missing or empty one fails binding first with `400 VALIDATION_FAILED` (the §17 `reason_required` row already says so). |
| 1.63 | 2026-12-07 | **ENT-O7 identity answer recorded as built (found by retest, New rows sheet).** §5.4 ENT-O7 said a request without `x-user-id` answers `403`. As built, a missing or empty `x-user-id` answers `401 UNAUTHORIZED` from platform-gincommon's `ProtectedMiddlewares` (the platform answer for a missing gateway identity header), before `operatorRequired` and the handler; only an `x-user-id` that is not a UUID answers `403 FORBIDDEN` ("x-user-id must carry the operator's id (Keycloak sub)"). Also corrected (docs consistency review, no behaviour change): §8.6 supported-path paragraph, §8.7 and the §12 `TEMPORAL_HOST_PORT` row now give the built Temporal queues (`TEMPORAL_TASK_QUEUE` `ent-catalog-fanout`, `TEMPORAL_EXPIRY_TASK_QUEUE` `ent-expiry-fanout`) and workflow IDs (`ent-catalog-fanout:{plan_code}:{trigger_id}`, `ent-expiry-fanout:{window_end}`, reject duplicate); §2 package tree queue names; §17 `optimistic_lock_conflict` also on ENT-O5 (`DELETE …/addons/:addonId`, version-guarded revoke). Docs only, no behaviour change. |
| 1.62 | 2026-12-06 | **As-built behaviour recorded where the LLD was silent (found by retest).** (1) ENT-I1: the tenant is decided by the path `:id` alone; `x-tenant-id`, `x-user-id` and `x-tenant-roles` are not read or compared, and a missing or different `x-tenant-id` still answers 200; the equality check exists on ENT-T1 only; the callers whose code was checked (Billing, Usage & Metering, Workflow Execution) send `x-tenant-id` equal to the path. (2) A nil UUID in `:id` answers `400 BAD_REQUEST` (`tenantIDGate`) before any database access, on every route under the gate. (3) `validationErrors[].code` values are UPPER_SNAKE as in `docs/errors.md`. (4) A `TenantStateChanged` whose recompute finds the tenant gone (I-17 `404 TENANT_NOT_FOUND`, an offboarded tenant) is acked with a WARN; the purge event drops the snapshot. (5) The six Catalog `plan_trial_profiles` values are populated and equal the ENT-D6 table. (6) ENT-I1b: a recompute that changes nothing (ENT-INV-6) returns the stored set, so `version`, `cause` and `computed_at` are those of the last write (for example `tenant_lifecycle`); `cause` is `manual_recompute` only when ENT-I1b itself writes, and a request body is ignored. (7) `readOnlyCallers` also treats a request that sends `x-service-name: commercial-billing` (exact value) as Billing: it answers `403 FORBIDDEN` on every route except `GET` ENT-I1, whatever token is sent; any other `x-service-name` value has no effect. (8) ENT-O5 `GET …/entitlements/addons/drawdowns` returns a JSON array of the tenant's drawdown requests for one `limit_key` (query `limit_key`; default `llm_token_quota_monthly`; an unknown key answers `400 BAD_REQUEST`), newest `recorded_at` first (not `period_start`), unpaged; each item is a `DrawdownResponse` (`tokens_consumed` is the covered amount; requested and shortfall tokens are not shown). (9) ENT-I3 step 4: the tolerance percentage is of `tokens_consumed` (the reported consumption), as `SHORTFALL_TOLERANCE_PCT` in §12 says, not of the drawn tokens; the step 4 text is corrected in place. (10) ENT-O1 reads: `GET …/overrides/:limitKey` answers `200` with an `OverrideResponse`, or `404 OVERRIDE_NOT_FOUND` when the tenant has no override for that key; `GET …/overrides/:limitKey/history` answers `200` with a JSON array of history items (`id`, `tenant_id`, `limit_key`, `old_value`, `new_value`, `action`, `reason`, `actor_id`, `created_at`), newest `created_at` first, `[]` when there is none, unpaged. (11) Overflow and concurrent removal (fixed by retest): an ENT-O1 numeric `value` above `9007199254740991` (2^53 − 1) answers `400 VALIDATION_FAILED` with field `value`, code `INVALID_VALUE`; when the base plus the add-on balance would exceed the int64 range, the effective value (and the ENT-D13 ceiling written from it) saturates at `9223372036854775807` instead of wrapping negative. ENT-O2: of concurrent removals of the same override exactly one answers `204` and writes the history row and AL-5 entry; the others answer `404 OVERRIDE_NOT_FOUND` and write nothing (EOH-2). The `override-expiry` job skips an override already removed since it listed it: neither expired nor failed. (12) Operator reads and plan refresh (found by retest): `GET …/entitlements/overrides` answers `200` with a JSON array of `OverrideResponse` for the tenant's subscription overrides, ordered by `limit_key`, `[]` when there is none, unpaged; an override past `expires_at` that `override-expiry` has not yet removed is still listed. A caller without `platform_operator` on any operator route gets `403 FORBIDDEN` (detail "This endpoint requires the platform_operator role.") from `operatorRequired`; the `operator_role_required` code in §17 is not emitted. `POST /api/v1/operator/plans/:planCode/refresh` for a plan Catalog does not have answers `404 PLAN_NOT_FOUND`; it writes nothing to Postgres (no `plan_catalog_cache` row, no recompute), it only rewrites `ent:plans:{code}`. The 1 MiB limit of rev 1.61 point (4) is also applied to the declared `Content-Length` before the body is read, so a small JSON object padded past 1 MiB answers `413 PAYLOAD_TOO_LARGE` (fixed by retest). (13) Trial profile and trial overrides (found by retest): ENT-O3 `GET …/trial-profile` answers `200` with the stored assignment (the fields of the `PUT` response), or `404 TRIAL_ASSIGNMENT_NOT_FOUND` when the tenant has no assignment (the `trial_specific` default is not returned); `DELETE …/trial-profile` answers `204` whether or not trial data exists, deletes the tenant's trial overrides and assignment in one transaction, then recomputes with cause `tenant_lifecycle`, and writes no AL-5 entry; on `PUT` a missing `plan_code`, `profile`, `starts_at`, `ends_at` or `reason`, or an empty `reason`, fails binding with `400 VALIDATION_FAILED` and one `validationErrors` entry (`field`, message "is required", no `code`), so `reason_required` is not reached on this route. ENT-O4: `GET …/trial-overrides` answers `200` with a JSON array of `TrialOverrideResponse` (`tenant_id`, `limit_key`, `value`, `set_by`, `updated_at`) ordered by `limit_key`, `[]` when there is none, unpaged; `DELETE` answers `204`, or `404 TRIAL_OVERRIDE_NOT_FOUND` when there is no trial override for the key; `reason` is optional on `PUT`; a numeric `value` ≤ 0 answers `400 VALIDATION_FAILED` with field `value`, code `INVALID_VALUE`, and writes nothing (fixed by retest: it answered `500` from the table CHECK), and so does a value above `9007199254740991` (2^53 − 1, the ENT-O1 cap of point (11), now applied to ENT-O4 as TEO-3 asks; it was stored before). (14) Found by retest: on ENT-O1 and ENT-O4 `PUT` a body without a `value` field answers `400 VALIDATION_FAILED` with field `value`, code `INVALID_VALUE`, and writes nothing (it was stored as unlimited); an explicit `"value": null` still means unlimited (`400 RPS_CANNOT_BE_UNLIMITED` for `api_rate_limit_rps`), and a body that is invalid in more than one way reports the missing `value` first. ENT-O5 `POST …/addons` with `total_tokens` above `9007199254740991` (2^53 − 1, the cap of point (11)) answers `400 VALIDATION_FAILED` with field `total_tokens`, code `INVALID_VALUE`, and writes nothing; the cap itself is accepted. ENT-O5 `DELETE …/addons/:addonId` answers `404 ADDON_NOT_FOUND` when the path tenant has no pack with that id (another tenant's pack is left unchanged), and `400 BAD_REQUEST` when `:addonId` is not a UUID; ENT-O7 answers `400 BAD_REQUEST` when `:shortfall_id` is not a UUID. ENT-O5 `POST …/addons` with `total_tokens` missing, `0` or negative answers `400 VALIDATION_FAILED` with field `total_tokens`, code `TOKENS_REQUIRED`, message "must be greater than 0", and writes nothing (fixed by retest: binding answered first, "is required" or "must be greater than 0" with no field code); a value above the cap is still `INVALID_VALUE`. (15) Found by retest: ENT-I1b with Core I-17 unreachable (connection error or a 5xx) answers `503 UPSTREAM_UNAVAILABLE` as §17 states, and writes nothing (fixed by retest: it answered `500 INTERNAL_ERROR`); `POST /api/v1/operator/plans/:planCode/refresh` with Catalog unreachable answers `503 CATALOG_UNAVAILABLE` (it answered `500`); an I-17 or CAT-I2 answer of 4xx other than `404`, or a call whose own request has ended, stays unclassified. The operator plan routes need an `x-tenant-id` header like every operator route (`401 UNAUTHORIZED` without it). With Postgres stopped, `/readyz` answers `503 NOT_READY` with `dependency` `postgres` after about 30 s; with Valkey stopped it answers at once with `dependency` `cache`. (16) Ceiling repair: an ENT-I1b internal recompute that changes nothing (cause `manual_recompute`, outside a transaction) `SET`s the ENT-D13 ceiling to `V + Sc` from the latest snapshot instead of the R-1 refresh, so a ceiling left stale by a failed write is repaired by one ENT-I1b call (§20.1); every other no-op keeps `SET NX` + `EXPIRE`. A `TenantQuotaAddOnChanged` purchase whose `resource` is neither `llm_tokens` nor `api_requests` passes the consumed schema (`resource` is a free string), fails in `ApplyBillingPurchase` with `invalid_limit_key`, is retried and is forwarded to `billing-entitlements-q-dlq` at the fifth receive like a malformed financial event (§8.4): it is never silently acked, no pack is granted and no `processed_events` row is written (confirmed by retest). (17) QAS-7 repeat escalation (fixed by retest): ENT-I3 counts, in the drawdown's transaction before the new row is inserted, every shortfall of the tenant (any status and limit key, auto-accepted ones included) whose drawdown `period_start` falls in the drawdown's UTC calendar quota period or the `SHORTFALL_REPEAT_WINDOW_MONTHS` − 1 periods before it, plus the current shortfall, and escalates (`repeated`) when that total reaches `SHORTFALL_REPEAT_COUNT`, so with the defaults (2 within 3) a tenant's second shortfall in the window is escalated and stays open even within tolerance; a replayed `request_id` records and counts nothing (before: only shortfalls that were not auto-accepted, by `created_at` in a rolling 90 days, excluding the current one). |
| 1.61 | 2026-12-05 | **As-built behaviour recorded where the LLD was silent or contradicted itself (found by retest).** No other design change. (1) Cache: after a recompute that writes a snapshot, `ent:tenant:{id}` is overwritten with the new set (TTL 5 min) and is never deleted by a mutation; if the recompute fails the old value stays until the next recompute, and the mutation still answers 200/201 (the recompute is advisory, ENT-O3). The freshness table said 'evicted on mutation'; corrected. (2) ENT-O4 PUT on a tenant whose profile is not `custom` answers 200 and stores the override; it has no effect until the profile is `custom` (TEO-1). (3) Per-tenant shortfall list: `status` must be `open`, `under_review` or `resolved`, else 400 `BAD_REQUEST` (`pending_approval` was removed by 000011); no `status` returns every status. (4) 413 `PAYLOAD_TOO_LARGE` for a body over 1 MiB on the operator POST, PUT and PATCH routes (override PUT, trial-profile PUT, trial-override PUT, add-on POST, shortfall PATCH, plan refresh); operator DELETE bodies and ENT-I3 are not limited (D-031). (5) Consumers: an unknown event type is acked (INFO log, unknown-event metric, `processed_events` row, no other effect); a payload that fails its schema goes to the DLQ on first delivery; for a schema-valid payload that cannot be decoded, billing retries then DLQ, tenant and catalog ack with a WARN, membership acks with a WARN (new in this revision); a billing refund with a non-negative delta is acked with a WARN; a failed catalog RefreshPlan is redelivered and ends in the DLQ. (6) Reconciler: a failed list in `override-expiry` fails the job (exit 1); a failing item counts as `Failed`, logs a WARN and the loop continues (exit 0); `quota-reset`, `outbox-prune` and `processed-events-prune` with nothing wired log a WARN and report zero (unit-only case). (7) TenantConverted deletes the trial overrides and then the trial assignment in one transaction, keeps subscription overrides, and writes no per-override audit entry (1.38). |
| 1.60 | 2026-12-05 | **ENT-I1 carries `custom_branding` (Notification C-COM-6).** Catalog confirmed that branding is the plan column `plans.custom_branding`, a `branding_level` enum (`none`, `logo`), not a boolean `feature_set` key, so it never reached `feature_flags`. **Rev 1.58 said `feature_flags` already carries it; that was wrong** (the field was decoded into `domain.Plan.CustomBranding` and dropped). Now: `EffectiveSet.CustomBranding` is the plan's value passed through as the enum (an absent value reads `none`; no derived boolean, so a new Catalog level needs no change here), stored in `entitlement_snapshots.custom_branding` (migration **000014**, nullable `TEXT`), compared by the ENT-INV-6 no-op guard (a branding-only change writes a new snapshot version) and returned by ENT-I1 and ENT-T1 as `custom_branding`. A snapshot written before 000014 has NULL: it reads `none` (Notification falls back to the platform brand) until the tenant's next recompute; run `catalog-refresh` after deploy to fill every tenant. A trial tenant takes its plan's value (`plan_trial_profiles` has no branding column). No new event field: `TenantEntitlementsChanged` is unchanged. Additive field on ENT-I1; existing callers ignore it |
| 1.59 | 2026-12-05 | **Notification namespace corrected: `tender-app` → `notification`.** Notification's first hand-off named `tender-app`; Notification corrected it (HLD v0.8, C-COM-5) because it runs in its own `notification` namespace, shared with no other service. Without this the admission would have refused every Notification call. The two `readCallers` entries (`notification-router`, `notification-dispatcher`) now use namespace `notification`, so the principals in `ENT_I1_READ_PRINCIPALS` are `cluster.local/ns/notification/sa/notification-router` and `…/notification-dispatcher`. Still GET ENT-I1 only, matched by service account and pod label (labels unchanged and confirmed), staging and prod. Tests: the old `tender-app` principals are refused (unit and helm). No other change |
| 1.58 | 2026-12-05 | **Notification admitted to ENT-I1 (hand-off C-COM-3).** Notification's Router and Dispatcher (`notification/notification-router`, `notification/notification-dispatcher`, principal `notification-system`) read the effective set by tenant ID (ENT-I1) for the custom-branding grant, and for a `chat_integrations` `feature_set` key if Product plan-gates Slack and Teams (N-OD2; no dots, CD-45), cached 300 s on their side, platform brand on a failed read. Two Helm `readCallers` entries, GET ENT-I1 only, matched by service account **and pod label** (rev 1.59: the `notification` namespace holds no other service, so the label is a second guard), staging and prod; `ENT_I1_READ_PRINCIPALS` gains both principals. **The two pod labels (`app.kubernetes.io/name: notification-router`, `notification-dispatcher`) are assumed**: the hand-off names only namespace and service accounts; Notification must confirm. No route, event, schema or migration change. `feature_flags` carries the plan's boolean grants; **it did not carry `custom_branding`, corrected in rev 1.60**: ENT-I1 now returns it as its own `custom_branding` field (C-COM-6) |
| 1.57 | 2026-12-04 | **Platform library gaps PGC-1, PGC-2, PGC-3 and PGP-1 closed** by platform-gincommon v2.9.0 and platform-pgcommon v2.2.0; their workarounds and guard exceptions are removed. (1) PGC-1: SQS consumer spans and the outbox's span reference use `gincommon.StartSpan` (`WithSpanKind`, `WithSpanLink`, `WithSpanAttribute`) and `gincommon.SpanRefFromContext`; `cmd/server/hooks.go` no longer imports OpenTelemetry. (2) PGC-2: the reconciler pushes with `gincommon.PushMetrics` (a push replaces the group, so a failed report-only job still skips it); `prometheus/push` is gone. (3) PGP-1: `postgres.isRLSViolation` is `pgcommon.IsRLSViolation` (reads `PgError.Message`; needs English `lc_messages`); no hand-written SQLSTATE comparison remains. (4) PGC-3: `make swag` runs `tools/swaggerproblem`, which merges `problem.SwaggerDefinitions()` into the Swagger 2.0 document: every error response points at a shared `#/responses/<Name>` (`problem.StandardResponses`) or `#/definitions/ProblemDetails`, and the definitions named after gincommon's internal package are dropped. `check-telemetry` and `check-database` now allow no exceptions. Open gaps 16 → 13. |
| 1.56 | 2026-12-04 | **All events, outbox and dedup go through platform-events.** Publishing (outbox `Enqueue` in `eventbus/publisher.go`, `outbox.Runner`, `events.NewSNSPublisher`), consuming (`events` SQS consumers, `WithDLQForwarding`), dedup (`inbox.Store.Process`) and pruning (`Runner.PrunePublished`, `Store.Prune`) already did. (1) **Glue codec:** the service's own Glue wire-format codec (header framing, version cache, lookup) is replaced by platform-events' `events.GlueCodec` (v2.4.0); the service supplies only its normalised schema definitions and an `events.GlueClient` adapter over the AWS Glue client (`eventbus.GlueRegistry`), which the library leaves to services. (2) **SQS clients:** consumers (`events.NewSQSConsumer`) and the DLQ publisher (`events.NewSQSDLQPublisher`) build their SQS clients from `AWS_REGION`/`AWS_ENDPOINT_URL`; `cmd/server` no longer imports the SQS SDK (only the Glue client remains). `sqspipeline.NewConsumerWithClient` is kept for tests. (3) **Dedup schema:** `processed_events` is the library's (`inbox.ApplySchema` in `MigrateSchema`; `000013` converts 000001's table: `event_id uuid`, `PRIMARY KEY (event_id, consumer)`, no `event_type`), so the library owns its ledger's shape (§4.2). (4) **Guards:** `check-forbidden-events-bypass.sh` rejects the SNS/SQS SDK everywhere, the Glue SDK outside the adapter and its client wiring, and hand-built envelopes including `Envelope[T]{…}` (one allowed use: the inbox repository's dedup key); `check-outbox-access.sh` also rejects SQL on `outbox_dead_letters` and `processed_events` and no longer misses commented lines; `check-events-platform.sh` allows `inbox.ApplySchema` in `migrate.go`. All three run as `make check-events` in `make ci`. |
| 1.55 | 2026-12-04 | **All database connections, configuration and operations go through platform-pgcommon.** Connections, transactions, retries and migrations already did (`pgcommon.NewPool`, `RunInTx*`, `pgcommon/migrate`; no pgx, `database/sql` or other driver in production code). (1) **Configuration:** the system pool is read by `pgcommon.ConfigFromEnvWith` under its own names (`SYSTEM_DATABASE_URL` or `SYSTEM_PG_*`; `postgres.SystemPoolConfigFromEnv`), replacing an `os.Getenv` and a `ConfigFromEnv` whose warnings were dropped; an unset system DSN no longer assembles the app role's `PG_*`. The reconciler's and worker's "required outside dev" checks and the server's required-env check use pgcommon's parsed DSN (the server's accepted `PG_HOST` alone, which builds no DSN). (2) **Migrations:** `MIGRATION_DATABASE_URL` is required outside local dev (`pgcommon.MigrationDSNFromEnvStrict`, `postgres.MigrationDSN`) in `cmd/migrate` and the server's `RUN_MIGRATIONS` path; it fell back to the app DSN, which may be PgBouncer. (3) **Errors:** database unavailability is `pgcommon.IsUnavailable` (v2.1.0), which also covers connect (dial/TLS) and network errors; they surfaced unclassified (the code carried a `TODO(pgcommon)` for `IsConnectError`). (4) Removed the unused `itoa` SQL helper. (5) `check-database-access.sh` (CI, now also `make check-database` in `make ci`) also rejects any other driver/pool/toolkit/migrator import, direct `DATABASE_URL`/`PG_*`/`SYSTEM_*` reads and hand-rolled SQLSTATE comparisons; the RLS check is the one exception (PGP-1). Open gaps 15 → 16. |
| 1.54 | 2026-12-04 | **All logs, metrics and traces go through platform-gincommon.** (1) The Temporal SDK (server, worker, expiry, catalog-refresh) logs through `temporal.NewLogger` (it used its own stdout logger); go-redis through the Valkey adapter (stderr); Gin's debug output through the logger. (2) The binaries' remaining `fmt.Fprint*(os.Stderr, …)` after the logger exists are logger errors; the server's required-env check runs after the logger is built. (3) The service metrics use gincommon's type aliases; production code no longer imports the Prometheus client, except `prometheus/push` (PGC-2). (4) `make check-telemetry` / CI step rejects any other logger, stdout/stderr write, Prometheus or OpenTelemetry import; allowed exceptions are the `init logger` fallback, `cmd/server/hooks.go` (PGC-1) and the Pushgateway push (PGC-2). (5) §11.2 and §11.4 corrected: the logger is Zap-based (not zerolog) and outbound HTTP spans come from `gincommon.NewTracer`/`InjectTraceContext` (not `otelhttp`). Open gaps 13 → 15 (PGC-1, PGC-2). |
| 1.53 | 2026-12-04 | **RFC 9457 Problem Details adopted per the platform brief, through platform-gincommon only.** (1) One problem type per domain error (`https://errors.company.com/entitlements/<name>`, own `errorCode`; constants in `internal/adapter/inbound/http/codes.go`, catalogue `docs/errors.md`), replacing one generic type per status; ENT-I1/ENT-T1 keep `404 NOT_FOUND` (clients match it). (2) Domain field rules are 400 `VALIDATION_FAILED` with a `validationErrors` entry (JSON field, fixed message, field code); `DomainError.Field` names the field where the sentinel alone does not. `DomainError.Details` are sent as extension members (they were dropped). (3) Errors that are not domain errors are passed on unclassified (generic 500, `platform_unclassified_errors_total`). (4) Handlers bind with `gincommon.ShouldBindJSON`; ENT-O2's optional body now rejects malformed JSON. (5) `/readyz` and `/livez` answer a 503 `NOT_READY` problem naming the failing check; they wrote the raw error text. (6) Swagger error responses reference platform-gincommon's `problem.Problem`, and operations list `application/problem+json`. (7) Contract tests for 400/401/403/404 (resource and route)/405/409/500 (error and panic)/503 (`problem_contract_test.go`). Breaking for clients matching other codes; statuses unchanged (§17). |
| 1.52 | 2026-12-04 | **TGT-3 and TGT-4 built: dependency and shortfall metrics, five alerts, following the Enterprise Platform Observability Standard.** (1) **Consumer lag** uses the Tier 1 `platform_event_propagation_seconds` that platform-events already emits for every consumed event; no service metric is added. (2) **Outbound calls** (I-17, CAT-I2, UM-I2): Tier 3 `commercial_entitlements_dependency_request_seconds{dependency, operation, outcome}` replaces the design's `upstream_errors_total`; it mirrors the registry-proposed `platform_dependency_request_seconds`, whose operation vocabulary is platform-events' only, and moves there once the registry ratifies HTTP values. (3) **Shortfall backlog:** gauges `…_addon_shortfalls_unresolved{status}`, `…_escalated_unresolved`, `…_overdue`, `…_addon_shortfall_tenants_current_period`, set by a new hourly reconciler job `shortfall-report` (`ShortfallRepository.BacklogStats`, system pool) through the Pushgateway; `SHORTFALL_REVIEW_DAYS` (7) is read; the tenants threshold is Helm `shortfallAlert.tenantsPerPeriod`. The design's `addon_shortfalls_escalated_total` counter is replaced by the escalated gauge. (4) **Alerts** `CommercialEntitlementsAddonShortfall`, `…ShortfallEscalated`, `…ShortfallsUnresolved`, `…UpstreamErrors`, `…ConsumerLag` in the PrometheusRule and `app-alerts.yml`, with `promtool` unit tests (`make alerts-test`). `…ReconcilerJobFailed`/`…Stale` now cover every job and `…Stale` uses each job's interval (it fired on the daily and monthly jobs). `app-alerts.yml` gains the two alerts it lacked (`…ConsumedEventSchemaViolation`, `…BillingRefConflict`). (5) Dashboard panels for the backlog, dependency error ratio and p95, and consumer lag; the drawdown panel queried a metric that does not exist and now uses `drawdown_total`. (6) `scripts/check-metrics.sh` missed histogram label lists; it now checks them, and `dependency` and `operation` (global registry vocabulary) are approved labels. Open gaps 15 → 13 (§16.1). |
| 1.51 | 2026-12-04 | **Every unbuilt part of the design decided: dropped, or kept as a labelled target; §4 DDL matches the migrations.** No code change. **Dropped (the as-built text is now the specification):** (1) ENT-I2 whole catalogue (`GET /api/v1/internal/plans` with `record_versions` from `plan_catalog_cache`, 600 s TTL backstop): single-plan `GET …/internal/tenants/:id/plans/current?plan_code=` is the spec; `plan_catalog_cache` is described as built (one JSON row per plan, written by `catalog-refresh`, records the last applied definition, on no read path); PCC-2/PCC-3, §4.0, §18.2 and §19.2 rewritten. (2) ENT-O5 `action` enum, `billing_ref` on operator grants and the default 12-month expiry; §17 `pack_partially_used` no longer names `remove_unused`. (3) ENT-O6 filters `min_shortfall_tokens` and `period_start`. (4) Metrics covered by the libraries or by registered metrics (`effective_set_requests_total`, `effective_set_latency_seconds`, `override_mutations_total`, `snapshot_recomputes_total`, `outbox_pending`, `outbox_failed_total`, `audit_pending`, `addon_drawdowns_total`, `addon_drawdown_shortfall_total`, `addon_shortfall_tokens_total`, `addon_shortfall_dispositions_total`); §11.2 names the covering metric for each. (5) First-read compute on ENT-I1 (§5.4, §8.1c, §21.1 no longer present it). (6) Operator rebuild route and `FORCE_REBUILD` (§20.1; CD-44 annotated): ENT-I1b is the rebuild path. (7) `Idempotency-Key` on operator calls (§5.1): operator writes rely on `record_version` guards (overrides, packs, shortfalls) and ENT-O7's `If-Match`. **Kept as targets, each labelled *Target (rev 1.51)* with owner and trigger and listed in a new §16.1 group (open gaps 10 → 15):** TGT-1 Temporal fan-out (ENT-D1/ENT-D4; §8.6, §8.7, §9.7, §13.1 worker, fan-out metrics and alerts, §14.1 rows, §20.4, §20.5, §21.4, §21.5; ENT-D1/ENT-D4 register rows annotated): trigger ENT-D10 Temporal access **and** a plan larger than one 15-minute `catalog-refresh` run covers (~9,000 tenants at 100 ms); the CronJobs are the supported path until then. TGT-2 ENT-O5 `shortfall_id` and AL-5 `config.quota_addon.corrected` (with Audit Log; next ENT-D11 work). TGT-3 metrics `consumer_lag_seconds`, `upstream_errors_total`, an open-shortfalls gauge. TGT-4 shortfall, upstream-error and consumer-lag alerts with `SHORTFALL_ALERT_TENANTS` / `SHORTFALL_REVIEW_DAYS` (§12 rows restored as targets). TGT-5 per-route latency SLOs (before production go-live). **§4 schema:** every §4.2 DDL block and the §4.0 ER diagram rewritten from migrations 000001–000012 (`TEXT` limit keys, real constraint, index, trigger and policy names, FORCE RLS, grants); `entitlement_snapshots` (`jsonb` flags, `trial_profile`, `effective_set_cause`), `trial_entitlement_overrides` (no `reason`, `expires_at` or `record_version`) and `quota_addon_shortfalls` (000011 columns) as built; `outbox_events`/`outbox_dead_letters` and `pending_audit_entries` from the platform-events v2.4.0 and platform-audit v0.1.2 migrations; `processed_events` is created by `000001` (`(consumer, event_id)`, text ids), not by `inbox.ApplySchema`; the redundant as-built pointer notes removed; §4.4 `000002` row corrected (a no-op on columns `000001` already has). Also: §8.7 target uses `config.entitlement_override.expired` and notes the trial table has no `expires_at`; EVT-3 drawdown guard is `request_id`; §17 `invalid_period_start` means a missing `period_start`. |
| 1.50 | 2026-12-03 | **Whole-document alignment with the code on `main`, and the code faults it found.** **Code fixes:** (a) `CatalogFanoutWorkflow` passed the cause `"CatalogFanoutWorkflow"`, not an `effective_set_cause` value, so every catalog recompute that wrote a snapshot failed; it now passes `catalog_refresh`, and `RecomputeEntitlementsActivity` refuses an unknown cause (non-retryable). (b) Helm `OUTBOX_CONCURRENCY`/`OUTBOX_CLAIM_LEASE` were never read by platform-events v2.3.0; now `OUTBOX_PUBLISH_CONCURRENCY`/`OUTBOX_CLAIM_LEASE_DURATION`. (c) The liveness probe is `/livez` (a stalled AL-5 audit runner restarts the pod; an Audit Log outage does not). (d) Helm `SQS_MAX_RECEIVE_COUNT: 4`, one below the RedrivePolicy, so the app's DLQ forwarding runs before SQS redrives. (e) §15.2 step 1 built: `TenantMembershipsPurged` deletes `entitlement_overrides` (history kept, one `removed` row and AL-5 entry each) on both queues; the membership queue also deletes trial rows; a failed trial purge now redelivers instead of being logged. (f) `PlanCatalogChanged` is validated on `catalog-entitlements-q` (`inbound_plan_catalog_changed.json`; AsyncAPI 1.8.0). (g) `IAM_CATALOG_API_KEY` removed (never read); `cmd/migrate` honours `MIGRATE_TIMEOUT`. (h) §5/§17: a 409 conflict carries no version; callers re-read with GET. **Docs:** every as-built statement was checked against the code at `b500dc3`. (1) §3: six reconciler CronJobs (adds `catalog-refresh`); Helm deploys server, migrate and the CronJobs only; package tree, library versions (go.mod) and middleware chain as built. (2) §4: `limit_key` is TEXT; ENT-D11 enums; `plan_catalog_cache` is one JSON row per plan, written by `catalog-refresh`, not on the read path; library tables from `outbox.ApplySchema`/`auditoutbox.ApplySchema`; RLS roles; migrations 000001–000012; real `touch_row()`. (3) §5: real routes for ENT-I1b, ENT-I2 (single plan), ENT-O1/O2, ENT-O3, ENT-O5, operator plans, `/livez`, `/asyncapi.yaml`; RFC 9457 errors; no `Idempotency-Key`. (4) §6: `ent:plans:{code}` 10 min; `ent:tenant` is rewritten after each recompute, not evicted; TTLs are constants. (5) §7–§9: schema-registry CI jobs, dead-letter handling, AL-5 wiring in `auditrecorder`, `/asyncapi.yaml`; the Temporal fan-out (§8.6, §8.7, §9.7) is marked as not built. (6) §10–§13: network rows, roles, secrets; §11 metrics and alerts replaced by the registered set (unbuilt ones listed); §12 config rebuilt from the env vars the code reads; Helm HPA, schedules, hook weight, resources and rollout as rendered. (7) §17–§21: error rows, IAM client (no retry), AL-5 client (`CallerDomainCommercial`), real contract tests, rebuild via ENT-I1b. Where the LLD's decided design is not built (Temporal fan-out, ENT-I2 whole catalogue, ENT-O5 `action` enum, about 15 metrics, shortfall alerts) an "As built" note precedes the design, which stays the target pending a decision. README, ARCHITECTURE, `docs/architecture` and `.claude/` aligned the same way. **Tender (folded from the unmerged rev 1.22 branch `docs/lld-tender-team-update`):** ENT-D2 and B-3 closed by the Tender team on 27 Nov 2026 (identity `tender-app`/`tender-service`; limit enforced in Tender's own serialisable transaction); §7.1.2, §10.2 (identity recorded, Helm admission not yet built), §16.1 (open gaps 12 → 10) and §16.2 updated. Still open for a decision: the unbuilt design above, the optimistic-lock table set (three tables guard `record_version`), Helm scope for `worker`/`expiry`/`catalog-refresh`, and the production Postgres version. |
| 1.49 | 2026-12-03 | **AI team namespace: `tender-app` withdrawn, `llm-rag` proposed (Retrieval and Generation compatibility check).** The AI team's LLD rev 2.184/2.185 withdrew `tender-app` (it is Tender's namespace) and their namespace message of 3 December proposes `llm-rag`, shared with Ingestion, pending Platform (their PL-11, Tender TND-Q66). Helm `readCallers.llm-retrieval-generation.namespace` is now `llm-rag`, so the admitted principal is `cluster.local/ns/llm-rag/sa/llm-retrieval-generation`; ServiceAccount, pod label, port and the GET-ENT-I1-only confinement are unchanged, and matching stays by ServiceAccount, pod label and principal, never the namespace alone. If Platform assigns another namespace, only that value changes. Nothing calls ENT-I1 from the AI team until they set `ENTITLEMENTS_BASE_URL` (their OQ-118). Everything else on ENT-I1 matched: path, headers (no user identity), `feature_flags` always an array, 404 `NOT_FOUND` for no snapshot. Noted to them: their client reads every 404 as no grant, so a wrong path (404 `ROUTE_NOT_FOUND`) would put granted tenants on the shared queue unalerted. **ENT-I1 errors published as built.** §5.4 ENT-I1's error table listed internal snake_case codes in a column headed `code` and a `503 upstream_unavailable` from a first-request cold compute. The wire field is `errorCode` (§17), and the cold compute is not built: a read never computes, and no snapshot is `404 NOT_FOUND`. The table now lists the `errorCode` values (`NOT_FOUND`, `ROUTE_NOT_FOUND`, `METHOD_NOT_ALLOWED`, `BAD_REQUEST`, `UNAUTHORIZED`/`FORBIDDEN`, `INTERNAL_ERROR`/`SERVICE_UNAVAILABLE`) and states them stable; §6.2, §6.3, §6.4, §8.1c, the §10 failure row and the §17 `upstream_unavailable` row are corrected the same way. Docs only, no behaviour change. |
| 1.48 | 2026-12-03 | **Audit Log compatibility check: AL-5 delivery fixed.** Audit Log's `origin/main` (v0.6.0 content, not yet tagged) matches every entry type, actor, key and the event mapping; AL-5 delivery itself could not work. (1) Helm `AUDIT_LOG_BASE_URL` was empty in every environment, so the runner never started and entries stayed in `pending_audit_entries`; it is now `http://iam-audit-log.iam.svc.cluster.local:8080`. (2) The audit client was built without `SourceService` and `CallerDomain`: `audit.NewClient` refuses an empty source service, so `cmd/server` would have panicked once the URL was set (a unit test asserted that error). It now sends `commercial-entitlements` with caller domain `commercial` (`x-tenant-roles: commercial-system`, `x-user-id …00c1`, D-25). (3) **Migration 000012:** the app role gets `UPDATE, DELETE` on `pending_audit_entries` (the runner drains the table as the app role, and `NewRunner` refuses to start without them) `DELETE` on `entitlement_snapshots` (the membership consumer's `ForgetTenant`, F1, was denied in a deployed environment), and `DELETE` on `outbox_events` plus `SELECT, INSERT, UPDATE` on `outbox_dead_letters` (the outbox runner on the app pool dead-letters a record at MaxAttempts; denied, the record was retried forever and never reached the DLQ alerts). The integration tests had granted every privilege on every table and sequence to the app role, hiding all three; they now run with only the migrations' grants. (4) `tenant_entitlements_changed` carries envelope actor `commercial-system` (D-30), which Audit Log records as `{service_account, …00c1}` instead of an unattributed IAM system event. (5) The `expiry_deferred` `reason` (Usage & Metering's problem detail) is capped at 1024 bytes so the metadata stays under Audit Log's 8192. (6) Docs: an unknown entry type (`422 UNKNOWN_ENTRY_TYPE`) is retried until Audit Log knows it, not parked; the startup admission probe was never built; `deploy/monitoring/` is `deploy/observability/` and its prometheus-adapter rule names namespace `observability` (§7.3, §11, §12) |
| 1.47 | 2026-12-03 | **Usage & Metering compatibility check (all eight interfaces compatible in code).** (1) §7.1.2: SNS filter policies match the wire `EventType` `tenant_entitlements_changed` (`{"EventType":["tenant_entitlements_changed"]}`); the text named `TenantEntitlementsChanged`, which never appears on the wire, so a subscription provisioned from it (Usage & Metering's `entitlement-usage-q`, Tender's) would receive nothing. (2) §5.x ENT-I3 errors now list `503` (database unavailable; retry with the same `request_id`) and the router's `404 ROUTE_NOT_FOUND` / `405 METHOD_NOT_ALLOWED`. (3) Prometheus runs in namespace `observability`, with the Pushgateway and OTel collector; the chart admits scrapes from it (`networkPolicy.metricsIngress`, `callers.istio.existingCallerNamespaces`), and §2, §10 now say so instead of `monitoring`. HLD §3.3 and the Billing and Usage & Metering charts say `monitoring`; they should align on `observability`. The gateway namespace (`gateway` here and in Billing, `envoy-gateway-system` in the HLD and Usage & Metering) stays open as HLD D-H2, pending Platform edge |
| 1.46 | 2026-12-01 | **Usage & Metering P8 mesh note (E-1, E-2).** (1) **E-1:** where Istio is enforced (`callers.istio.enabled`: staging, prod) the reconciler CronJob pods carry `sidecar.istio.io/inject: "true"` and `sidecar.istio.io/nativeSidecar: "true"` (Kubernetes 1.29+, Istio 1.24+). Injection had depended on the namespace label: without it the reconciler's UM-I2, CAT-I2 and I-17 calls go out in plaintext and STRICT PeerAuthentication refuses them (every expiring pack deferred); with it, a classic sidecar keeps the Job pod running and, under `concurrencyPolicy: Forbid`, the job never runs again. The migrate hook Job sets `sidecar.istio.io/inject: "false"`: it talks only to Postgres, and a classic sidecar would hang the release on the hook. (2) **E-2:** UM-I2 settlement runs in the reconciler's `addon-expiry` job. `cmd/worker` wires the settler under the same flag, but the worker is not deployed; before it is deployed with `FEATURE_ADDON_EXPIRY_SETTLEMENT` on, Usage & Metering must admit its label `commercial-entitlements-worker` (§8.8, §13.1) |
| 1.45 | 2026-12-01 | **ENT-D11 shortfall dispositions built (Usage & Metering S-1 to S-5).** Numbered after 1.44 (UM-I2 U-1 to U-5, separate PR). The code had an approve/reject model on `POST …/entitlements/addons/shortfalls/:shortfallId/resolve`, no owner and no audit entry, so a metering correction could not be recorded as ENT-D11 and §5.4 specify, and the HLD §11.4 / gateway routes did not exist. (1) **S-1:** ENT-O7 is `PATCH /api/v1/operator/tenants/:id/quota-addon-shortfalls/:shortfall_id` with `If-Match`; the old route is removed. (2) **S-2:** migration **000011**: statuses `open` / `under_review` / `resolved`; `resolution` (`accepted_loss`, `entitlement_correction`, `metering_correction`, `billing_escalation`) with `disposition_owner` derived (`commercial`, `entitlements`, `usage_metering`), `disposition_ref` required for all but `accepted_loss` (also a DB constraint), `reason` required, `auto_accepted`, `escalated`, `record_version` (CONC-1); a resolved shortfall is never reopened. The auto-acceptance at ENT-I3 is `resolved` / `accepted_loss` by the commercial system. AL-5 `billing.token_addon.shortfall_resolved` on every disposition behind `FEATURE_AUDIT_SHORTFALL_RESOLVED` (off until `iam-audit-log` v0.6.0, which registers it at `security_3y` in its PR #37, is deployed; Audit Log accepted the shape on 1 Dec 2026). ENT-O7 refuses a request without the operator's `sub` (`403`), which is the audit actor. (3) **S-3:** only `entitlement_correction` recomputes. (4) **S-4:** the `disposition_ref` example is a UUID. (5) **S-5:** ENT-O6 `GET /api/v1/operator/quota-addon-shortfalls` lists across tenants (status, cursor, limit) through `list_shortfalls_all_tenants`, a `SECURITY DEFINER` function: the app role's only cross-tenant read, so the server still holds no BYPASSRLS pool; the per-tenant list stays. Metrics: `shortfall_raised_total{status}` is `auto_accepted`\|`open`; `shortfall_resolve_total{disposition}` is the resolution or `under_review`. §4 as-built note, §5.4 ENT-O6/ENT-O7, §12 |
| 1.44 | 2026-12-01 | **Usage & Metering UM-I2 / P5 note (U-1 to U-5).** (1) **U-1:** UM-I2 answers `503 SETTLEMENT_DISABLED` while Usage & Metering's `FEATURE_ADDON_DRAWDOWN` is off; it defers like any non-`200` answer, and is now named, with its action, in §8.8, §20.7, the `CommercialEntitlementsAddonExpiryDeferred` alert text and the observability runbook (theirs goes on first, then `FEATURE_ADDON_EXPIRY_SETTLEMENT`). (2) **U-2:** `503 INGEST_BEHIND` is expected for about an hour around 00:00 UTC on the 1st and after a conversion (one deferral); runbooks say so. (3) **U-3:** the recompute after an ENT-I3 drawdown runs in the background in the server (`AddonService.WithAsyncDrawdownRecompute`, bounded at 30 s), so the `201` no longer waits on IAM; a synchronous recompute could exceed Usage & Metering's 12 s (I-17 10 s plus, on a plan-cache miss, Catalog 10 s and the 2 s bulk fallback). The drawdown leaves the ENT-D13 ceiling unchanged, so only `addon_balance` waits. (4) **U-4:** `tokens_settled` is what Usage & Metering reported to ENT-I3, not the covered amount. (5) **U-5:** UM-I2 is called by the reconciler pods and, on the Temporal path, `cmd/worker`; never the API pods (§8.8) |
| 1.43 | 2026-12-01 | **Usage & Metering E-1 and E-2.** (1) **E-1 — the event type on the wire is `tenant_entitlements_changed`**, which is what the code emits and Glue registers. The AsyncAPI message was named `TenantEntitlementsChanged`, so a subscription filter or a type mapping written from it would miss every event (Audit Log's taxonomy maps the PascalCase name and stores the event as `entitlement.unknown`). AsyncAPI 1.7.0 names the message `tenant_entitlements_changed` and documents the SNS `EventType` attribute and the filter; §7.1 states it. No wire change. Audit Log maps the wire type from v0.6.0 (its branch `fix/entitlement-wire-event-type`, LLD 0.44) and accepts no other spelling. (2) **E-2 — `FEATURE_CONVERSION_RESET` on** (Helm `"true"`, code default `true`): Product decided P-6 Option B (reset at conversion) on 30 Nov 2026 and Usage & Metering ships with `true`; both must hold the same value, and `false` is the joint rollback. ENT-D13e updated; flag added to §12 |
| 1.42 | 2026-12-01 | **Usage & Metering contract-test findings (EC-1 to EC-4).** (1) **EC-1 — the tenant is bound for RLS.** Nothing put a tenant into the context `GUCSetFromContext` reads, so every server transaction ran as `entitlements_app` with no `app.tenant_id`: RLS hid every row, ENT-I1 answered `404` on a Valkey miss, ENT-I3 answered `500`, and consumer writes failed the policy. Now `port.WithTenantID` records the tenant; `postgres.TenantGUCProvider` (the server pool's `GUCProvider`) binds it when a transaction opens; `tenantIDGate` binds the path tenant on every `/tenants/:id` route; every service method that takes a tenant binds it (the consumers); and `RunInTx` and the repositories bind a transaction they join that opened before the tenant was known (the inbox), with `set_config('app.tenant_id', $1, true)`. The worker, which lists tenants across tenants, runs on the BYPASSRLS system pool, as the reconciler does, and refuses to start without `SYSTEM_DATABASE_URL` outside dev. A joined transaction refuses to be bound to a second tenant. (2) **ENT-T1 checks the caller's tenant**, as §5.4 says: `x-tenant-id` must equal `:id` and `x-tenant-roles` must hold `tenant_owner` or `tenant_admin`, else `403`. It was not enforced. (3) **EC-4 — `state` values.** The as-built set is the contract: `active`, `trial`, `grace_period`, `suspended`, `offboarded`, `provisioning`; `read_only` is never emitted. §4 enum, §5.4, §7.2 and §8.5 corrected (`past_due` and `cancelled` → `grace_period`, full access, CD-42/CD-53). (4) **EC-2 — Glue schema name** is `tenant_entitlements_changed` (the event type, which `GlueCodec` resolves) in `init-floci.sh`, `make schema-register`/`schema-verify`/`schema-prune`, `schema-prune.yml` (which would have pruned the live schema as an orphan) and the runbook. (5) **EC-3 —** `VALKEY_URL=redis:6379` dialled localhost (read as a `redis:` URL with no host); a URL is now parsed only when it has a host, and compose uses `redis://redis:6379` |
| 1.41 | 2026-11-30 | **Workflow admitted to ENT-I1.** Numbered after 1.40 (PR #26). Workflow confirmed the identities (reply of 2026-11-30, CD-29): Definition (`workflow-app/workflow-definition-service`, pod label `app.kubernetes.io/name: workflow-definition-service`) and the Execution API process (`workflow-app/workflow-execution-service-api`, `app.kubernetes.io/name: workflow-execution-service` + `app.kubernetes.io/component: api`); the Execution worker and connector worker don't call ENT-I1. Their `readCallers` entries are now on: GET ENT-I1 only, staging and prod (no mesh in dev). Workflow sets `ENTITLEMENTS_BASE_URL` per environment once we confirm the deployment. On ENT-I1 `404`, Definition keeps failing closed with `503` (CD-30); Execution falls back to its registry |
| 1.40 | 2026-11-30 | **One name for the topic and Usage & Metering's queue (UM-OQ-4).** The repository named the SNS topic four ways: `entitlement-events` (this LLD, the HLD), `iam-entitlements-events` (AsyncAPI), `commercial-entitlements-events` (local dev, `.env-example`, IAM README) and `commercial.entitlements.events` (README). All now use the HLD's **`entitlement-events`**, and §7.1.2 names Usage & Metering's queue **`entitlement-usage-q`** (was `entitlements-usage-q`), as Usage & Metering's LLD and the HLD do, per Usage & Metering's proposal to the Commercial TL. The topic ARN is configuration (`SNS_TOPIC_ENTITLEMENTS_ARN`), so no code changes; the IAM policy takes the ARN as a variable. The Glue registry keeps its name, `commercial-entitlements-events` |
| 1.39 | 2026-11-30 | **ENT-I1 read callers admitted (AI team C-1; Workflow W-3/W-4).** Numbered after 1.38 (PR #24). (1) **Generalised Billing's read-only admission.** Helm `readCallers` lists the other callers that read ENT-I1 only; for each enabled entry the NetworkPolicy admits its pods (namespace **and** pod labels), the Istio ALLOW policy admits its principal to `GET /api/v1/internal/tenants/*`, and the server receives the principal in `ENT_I1_READ_PRINCIPALS`. `internalServiceRequired` admits those principals and `readOnlyCallers` (was `billingReadOnly`) confines them, with Billing, to GET ENT-I1 (`403` elsewhere). Rendered only where Istio is enforced (staging, prod): the confinement relies on the verified principal, so dev, which has no mesh, admits no read caller. `namespace`, `serviceAccountName` and a non-empty `podSelector` are required (an empty selector would admit the whole namespace). (2) **Enabled:** the AI team's Retrieval and Generation API (`tender-app/llm-retrieval-generation`, pod label `app.kubernetes.io/name: llm-retrieval-generation`), which reads `feature_flags` (`dedicated_workflow_queue`) at run start, sending `x-request-id` and `x-tenant-id` only. **Off until Workflow confirms the identities:** Workflow Execution API (`workflow-app/workflow-execution-service-api`) and Workflow Definition (`workflow-app/workflow-definition-service`). Until now no environment admitted Workflow, contrary to §10.2, which listed them with every internal route; §10.2 corrected. Tender is not admitted: its identity is unconfirmed. (3) **`feature_flags` is never `null`** in the ENT-I1/ENT-T1 response, as §5.2 states: the DTO sends `[]` for a set with no flags |
| 1.38 | 2026-11-30 | **Override and deferral audit entries (Audit Log D-32, reply of 2026-11-30).** Numbered after 1.37 (PR #23). (1) **Overrides were never audited.** ENT-O1/O2 now write `config.entitlement_override.set` / `.removed` (`{user, <operator sub>}`, `set`/`EntitlementOverrideSet`, `removed`/`EntitlementOverrideRemoved`, metadata `scope: "subscription"`); override expiry writes `config.entitlement_override.expired` (`{service_account, …00c1}`, `expired`/`EntitlementOverrideExpired`). The reconciler's `override-expiry` job now runs `OverrideService.ExpireDueOverrides` with the audit outbox wired (it had its own loop and wrote nothing). (2) **Trial overrides (ENT-O4)** are audited under the same types with `scope: "trial"` and the same target `{entitlement_override, <limit_key>}` (Audit Log asked for one target type; `scope` tells them apart); ENT-O4 `PUT` accepts an optional `reason`. Their automatic deletion at conversion or purge is not audited. (3) **`billing.token_addon.expiry_deferred`** is written on a pack's first deferral, in the deferral's transaction, behind `FEATURE_AUDIT_EXPIRY_DEFERRED` (default `false`): turn it on per environment once `iam-audit-log` v0.6.0 is deployed. All entries pass `platform-audit` validation in `test/unit/audit_entries_valid_test.go` |
| 1.37 | 2026-11-30 | **AL-5 entries were invalid and dropped (Audit Log reply to the ENT-D8 hand-off).** Numbered after 1.36 (PR #22). `platform-audit` validates each entry at enqueue and **drops** an invalid one (logged, `platform_audit_invalid_entries_total`; the business transaction still commits, PA-INV-1). All five call sites failed: actor types `platform_operator` / `system` (not in AL-5's vocabulary; `system`'s id not a UUID), and no `action` or `source_event_type`. Fixed: operator actions carry `{user, <operator sub>}`; automated ones (expiry, purge forfeiture) carry the Commercial system actor `{service_account, 00000000-0000-0000-0000-0000000000c1}` (Audit Log D-25, as Billing); `action` and `source_event_type` per Audit Log LLD §7.1: grant `granted`/`TokenAddonGranted`, operator revoke and purge forfeiture `revoked`/`TokenAddonRevoked`, expiry `expired`/`TokenAddonExpired`, trial assignment `set`/`TrialAssignmentSet` (entry type renamed `config.trial_assignment.set`). New `auditrecorder.ValidateEntry` (platform-audit's `audit.Validate`) and a unit test that runs every real flow's entry through it. The trial-assignment entry is renamed `config.trial_assignment.set` (Audit Log D-32, ships in v0.6.0). `billing.token_addon.expiry_deferred` (accepted by Audit Log, LLD 0.41, unreleased) is still not written |
| 1.36 | 2026-11-30 | **Reconciler metrics reach Prometheus.** Helm sets `PROMETHEUS_PUSHGATEWAY_URL` to the platform Pushgateway `http://pushgateway.observability.svc.cluster.local:9091` (as Billing uses) in every environment; it was empty, so no reconciler metric was pushed and `CommercialEntitlementsAddonExpiryDeferred` (ENT-D8) could not fire. The push now uses a context detached from the run's deadline, so a run that used up its deadline still pushes its metrics (§8.8, §11) |
| 1.35 | 2026-11-30 | **UM-OQ-2 (ENT-I3 as built) and EN-B tidy-ups; ENT-I3 storage fixed.** Follows 1.34 (EN-4). (1) **ENT-I3 failed on every call against Postgres:** the code wrote one `quota_addon_drawdowns` row per request with no `addon_id`, while the table is a per-pack ledger (`addon_id NOT NULL REFERENCES quota_addons`, `tokens_consumed > 0`), so every drawdown hit the FK and a shortfall-only request the CHECK. Migration **000010** adds `quota_addon_drawdown_requests` (one row per request: `tokens_requested`, `tokens_covered`, `shortfall_tokens`, unique `(tenant_id, request_id)`, RLS, `SELECT, INSERT` only) and `quota_addon_drawdowns.drawdown_request_id`; the `request_id` uniqueness moves to the request table; ledger rows get `seq` (FIFO order) and a `NOT VALID` CHECK requiring the request link. ENT-I3 now writes the request row and one ledger row per pack drawn (FIFO); a concurrent replay that loses the race on the unique index returns the recorded request, not a 500; a shortfall references the request; `GetByRequestID` / `ListByTenantAndKey` / `SumCoveredInWindow` read requests. The API is unchanged. (2) **UM-OQ-2:** §5.4 ENT-I3, §4 `quota_addon_drawdowns` and QAD-1 now describe the code: `POST /api/v1/internal/tenants/:id/entitlements/drawdown`, body `{limit_key, tokens_consumed, period_start, request_id?}`, `201`, idempotent on `request_id`, **several drawdowns per tenant and period** (mid-month settlement UM-I2, close, late re-close); no per-period uniqueness. (3) **EN-B:** `Cache.ResetUsageCounter` removed (no callers; counters are month-keyed, §6.3); ENT-D13 row says the Rate Limit Service increments; base HLD v0.73; the e2e harness creates `entitlements_app` and `commercial_entitlements_app` before migrating. (4) A known path with an unsupported method now answers `405` (problem + `Allow`), not `404` (`HandleMethodNotAllowed`; e2e P7-ERR-003) |
| 1.34 | 2026-11-30 | **EN-4 / UM-5: `addon_balance` on ENT-I1.** Follows 1.33 (ENT-D8). `limits.llm_token_quota_monthly.addon_balance`: the remaining balance of the tenant's `active` packs, already included in `value`, integer ≥ 0, omitted when 0, absent when `value` is `null` and on every other key (shape agreed with Usage & Metering, its LLD §18.1.1). Computed in recompute step 5 (`domain.LimitValue.AddonBalance`) and stored in the snapshot's `limits` JSONB, so it is read with the same `version` as `value`; the ENT-INV-6 no-op guard (`effectiveSetUnchanged`, via `limitValEqual`) compares it, so a balance change with an unchanged total still writes a new version; `changed_keys` then lists `llm_token_quota_monthly` although its `value` may be unchanged. Also on ENT-T1 (same DTO). Additive: no `TenantEntitlementsChanged` or AsyncAPI change (the event carries no limits). Snapshots written before 1.34 read as 0 until their next recompute; the service has not been deployed, so none exist. Unblocks Usage & Metering's `FEATURE_ADDON_DRAWDOWN` (§4.6, §5.4) |
| 1.33 | 2026-11-30 | **ENT-D8 built: settle before pack expiry (UM-OQ-5).** (1) The `addon-expiry` job now runs `AddonService.ExpireDueAddons` (the reconciler wires the add-on service and the AL-5 audit outbox for this job; before this the job expired packs without an audit entry). Due packs are taken oldest first. With `FEATURE_ADDON_EXPIRY_SETTLEMENT` (default `false`) each pack is first settled through Usage & Metering UM-I2 (`POST /api/v1/internal/tenants/:id/usage/addon-settlements`, `Idempotency-Key: settle:<addon_id>:<expires_at>:<attempt_at>` (new per hourly attempt: Usage & Metering replays a repeated key for 24 h), body `{"reason":"pack_expiry","addon_id"}`; new outbound adapter `usagemetering`, `USAGE_METERING_BASE_URL`, `USAGE_METERING_TIMEOUT`). `200`, or `404 TENANT_NOT_METERED` (nothing used), lets the pack expire; every other outcome defers it. After a successful settlement the pack is **re-read**, because UM-I2's ENT-I3 drawdown changed its balance and `record_version`. (2) **Deferral:** migration **000009** adds `quota_addons.expiry_deferred_since` and `expiry_attempts` (cleared on expiry); new `AddonRepository.RecordExpiryDeferral` and `DeferredExpiryStats`. (3) **Audit:** Audit Log has no `billing.token_addon.expiry_deferred` type (AL-5 answers `422 unknown_entry_type`), so no entry is written on the first deferral; `billing.token_addon.expired` carries `expiry_deferred_since`, `expiry_attempts` and `tokens_settled` instead. Hand-off to Audit Log to add the type. (4) **Metrics and alert:** `commercial_entitlements_addon_expiry_deferrals_total`, gauges `…_addon_expiry_deferred_packs` and `…_addon_expiry_deferred_max_age_seconds` (set every run from the database), alert `CommercialEntitlementsAddonExpiryDeferred` (renamed from the design's `EntitlementsAddonExpiryDeferred` to the repo's `CommercialEntitlements*` convention) with thresholds in Helm `addonExpiryDeferAlert` (§11, §12, §13). Deferred and no-longer-active packs count as the job's `Skipped`, not `Failed`. After three consecutive UM-I2 failures the rest of the run's packs are deferred without calling it; deferral writes and the gauges run detached from the run's deadline; a version conflict after settlement re-reads and retries (up to 3). `cmd/worker` wires the settler under the same flag for the Temporal `ExpiryFanoutWorkflow`. (5) The flag stays off until Usage & Metering serves UM-I2 and admits the reconciler pods (§8.8) |
| 1.32 | 2026-11-30 | **UM-OQ-6 and UM-OQ-3 (Usage & Metering hand-off).** Follows 1.31 (ENT-D13a–e). (1) **UM-OQ-6:** `quota-reset` clears usage counters of month **M−2**, not M−1, so last month's `quota:usage:*:{YYYY-MM}` keys stay readable for Usage & Metering's final sample (00:00:05 UTC on the 1st, while the job runs at 00:00) and late re-closes. Entitlements sets no TTL on these keys; the "end of period + 60 s" in §6.1/§6.3 was wrong, as was the rollover `SET key 0 EX ttl` reset (no caller), and both are corrected. ENT-I3 routing uses the raw path (`UseRawPath`) so an encoded slash cannot slip past the DENY suffix match. The Rate Limit Service writes the counters and owns their TTL (Usage & Metering asks for ≥ 7 days). (2) **UM-OQ-3:** ENT-I3 is admitted only for principal `cluster.local/ns/commercial/sa/commercial-usage-metering` where Istio is enforced: a DENY `AuthorizationPolicy` (`*-ent-i3-caller`) refuses `POST */entitlements/drawdown` from any other principal, and the app's `drawdownCallerRequired` (`USAGE_METERING_CALLER_PRINCIPAL`) answers `403` to any other caller even with `x-service-token`. `internalServiceRequired` also admits that principal, so Usage & Metering no longer needs `x-service-token`. New Helm values `usageMeteringCaller`; §1, §10.1, §10.2, §12, §13 updated. The ENT-I3 path in §5 is still the LLD's, not the code's (UM-OQ-2, separate change) |
| 1.30 | 2026-11-30 | **UM-OQ-1 closed: ENT-D13 is the authoritative token-limit model** (Commercial TL + AI team, 30 Nov 2026; Commercial HLD v0.73; Usage & Metering LLD 0.2). Entitlements is the **sole writer** of the Gateway token ceiling `quota:tenant:{id}:llm_token_quota_monthly`. The Rate Limit Service is the sole writer of the consumption counter (`INCR`) and enforces `usage ≤ ceiling`. Usage & Metering only reads the ceiling back and alerts on mismatch, and never writes it. HLD CD-58 configuration rewrite no longer covers the token limit. The ceiling is no longer advisory, so new requirements follow, **required, not yet built**: **ENT-D13a**, ceiling = `V + S` (§6.1); **ENT-D13b**, rewrite triggers and rollover reset; **ENT-D13c**, explicit unlimited sentinel instead of `DEL`; **ENT-D13d**, ceiling write retried and measured, not best-effort; **ENT-D13e**, conversion counter reset owned here, gated on Product E-7 / P-6. **ENT-RISK-1** re-rated: a missing ceiling is now **fail-closed** at the Rate Limit Service (`ENTITLEMENT_UNAVAILABLE`), so a lost key refuses tenants instead of over-serving them. Changed: §2.1, §2.2, §3.4 (new ENT-INV-8), §6.1, §6.3, §7.1, §9.5, §11.2, §11.3, §14.1, §16.1 (new Commercial + AI team group: UM-OQ-14, UM-OQ-15, UM-OQ-16), §16.2 (ENT-D13 row), §16.4 |
| 1.31 | 2026-11-30 | **ENT-D13a–e built.** Ceiling = `V + Sc` (`DrawdownRepository.SumCoveredInWindow`; the write is skipped if `Sc` cannot be read); `quota-reset` SETs every ceiling with the new month's `Sc`; unlimited written as `unlimited` (`domain.QuotaCeilingUnlimited`), `DEL` only in `ForgetTenant`; writes retried 3× in the Valkey adapter (25 ms / 50 ms) and counted in `commercial_entitlements_quota_ceiling_writes_total`; alert renamed to the repo convention `CommercialEntitlementsQuotaCeilingWriteFailing`. ENT-D13e behind `FEATURE_CONVERSION_RESET` (default `false`): `TenantConverted` records the reset at the envelope time in `quota_counter_resets` (**migration 000008**), deletes the month's token counter and rewrites the ceiling; `Sc` then counts drawdowns with `period_start ≥ reset_at` (`domain.CeilingSegment`). Corrected: Usage & Metering's expected ceiling uses covered tokens too (its LLD 0.2 `Sc`), so a shortfall is not a mismatch. Changed: §6.1, §6.3, §11.2, §11.3, §13.1, §16.1, §16.4 |
| 1.29 | 2026-11-29 | **Option A for ENT-RISK-4: plan changes reach tenants without Temporal; IAM base URLs in Helm; override-expiry recompute.** (1) New reconciler job `catalog-refresh` (hourly `15 * * * *`): fetch the catalog (CAT-I2); for each plan whose definition differs from the one last applied (`plan_catalog_cache`, trial profiles included) write it to the plan cache, recompute every tenant on it (`SnapshotRepository.ListTenantIDsByPlanAfter`, paged, BYPASSRLS pool; `CauseCatalogRefresh`) and mark it applied only when every recompute succeeded, so a failure retries next run. It covers the fan-out the server skips without Temporal and a lost `PlanCatalogChanged`. (2) The reconciler now wires `EffectSvc` (with the recompute metrics hook); before this, `override-expiry` and `addon-expiry` removed overrides and packs without recomputing. Their recompute failures now count as `Failed`. CronJob `activeDeadlineSeconds` is per job, default 1200 s (was 900 s, equal to `RECONCILER_TIMEOUT`). (3) Helm: `IAM_ORG_BASE_URL` was not declared and `IAM_CATALOG_BASE_URL` was empty, so every I-17 read (every recompute) failed in a deployed environment; both now default to the in-mesh IAM addresses. (4) §16.4 ENT-RISK-4 recorded; option B (Temporal, ENT-D10) stays the long-term path. (5) Reconciler Job pods are labelled `app.kubernetes.io/name: commercial-entitlements-reconciler` (`component: reconciler`), not the Service selector labels. Catalog's and Org & Membership's NetworkPolicies must admit that label from namespace `commercial` before the reconciler can call CAT-I2/CAT-I2a/I-17. |
| 1.28 | 2026-11-29 | **Safety net for Catalog CAT-I2a without `trial_profiles`.** `iam-catalog-admin` (`6b5b470`) serves CAT-I2a (`GET /internal/plans/:code`) from `PlanRepository.FindByCode`, which does not load `plan_trial_profiles`, although Catalog's LLD says CAT-I2a matches a CAT-I2 item. `CatalogService.RefreshPlan` (every plan-cache miss and every `PlanCatalogChanged`) would cache a plan without trial profiles, putting default and `custom` trial tenants on the paid plan's limits (defeating E-6). `RefreshPlan` now treats an empty `trial_profiles` as an incomplete read and takes **only the trial profiles** from the bulk CAT-I2 read (2 s timeout). All other fields stay from the single read, because the bulk read may be up to 60 s stale (Catalog's `cat:plans` cache). if that fails or also has none, the single-plan result is used and the gap is logged (never fatal). The real fix is Catalog's (hand-off `entitlements-handoff-to-catalog-trial-profiles.md`, CAT-1). |
| 1.27 | 2026-11-29 | **T-1 follow-up and quota-ceiling TTL docs.** (1) A refund whose purchase never reached Entitlements (no pack for `purchase_ref`) is acked with a warning when I-17 answers `TENANT_NOT_FOUND` (the tenant is offboarded or purged, so no purchase will come); for a known tenant, or when Core cannot be reached, it keeps retrying as before (§7.2, §8.4). (2) `quota:tenant:{id}:llm_token_quota_monthly` TTL documented as the code's 32 days (`quotaCeilingTTL`), not 90 s (§6.2, §6.3; ARCHITECTURE.md and the cache-strategy diagram said 330 s). §6.3 now states the real staleness bound: the key is written only by a recompute that writes a snapshot (not on a no-op, not deleted at purge), so a failed write lasts until the next such recompute, and a tenant with no change for 32 days loses the key; Rate Limit Service behaviour on a missing key is open with Usage & Metering. (3) **R-1:** the ceiling key is refreshed with `SET NX` + `EXPIRE` (new `Cache.RefreshQuotaCeiling`: restores a missing key, extends the TTL, never replaces a newer value) by a no-op recompute outside a transaction and monthly by `quota-reset` for every tenant with a snapshot (`SnapshotRepository.ListLimitsAfter`, reconciler BYPASSRLS pool). **F1:** when an offboard or purge recompute gets I-17 `TENANT_NOT_FOUND`, `EffectiveSetService.ForgetTenant` deletes the snapshot (new `SnapshotRepository.Delete`) and the cached set and ceiling, so gone tenants are not refreshed forever; `TenantOffboarded` no longer dead-letters (§7.2). (4) New §16.4 *Risks and assumptions*: ENT-RISK-1 (mitigated by R-1), **ENT-RISK-3** (high, platform debt: cache writes can precede the inbox commit), ENT-ASM-1 (offboarding is irreversible). |
| 1.26 | 2026-11-29 | **Commercial open-items hand-off (trial add-ons), T-1 and T-2.** (1) **T-1:** a `TenantQuotaAddOnChanged` for a tenant purged meanwhile (event committed by Billing before the purge, delivered after it) no longer dead-letters. When the recompute after `ApplyBillingPurchase` finds the tenant gone (I-17 404 with `errorCode` `TENANT_NOT_FOUND`; I-17 hides offboarded and purged tenants), **this event's pack** is forfeited in the same inbox transaction (as E-9 would have; other packs are left to the purge) and the event is acked with a warning; `ApplyBillingRefund` records the refund and acks on `tenant_not_found`. Other recompute errors still retry (§7.2). The IAM client now returns `tenant_not_found` only for Core's `TENANT_NOT_FOUND` problem body; any other 404 (wrong base URL, renamed route, mesh) is a retryable error, so it can never trigger a forfeiture. (2) **T-2:** ENT-I1 cache TTL corrected to the code's 5 min (`valkey/cache.go` `effectiveSetTTL`) in §5.3, §5.4, §6, §8.1b, §8.1c, §9.5 and §21 (was "60 s"); the `trial` eligibility reason documented as `api_requests`-only in `domain/entitlement.go`. |
| 1.25 | 2026-11-28 | **Commercial HLD v0.69 P-5 (trial token add-ons): E-9, E-10.** (1) **E-10:** `computeAddonEligibility` makes `llm_tokens` eligible in `trial` state unless the effective token quota is unlimited (P-5d); `api_requests` stays `reason: "trial"` (only token add-ons in a trial); an expired trial is `suspended` → `not_active` (P-5f). ENT-I1 shape unchanged (§5.4). The combined trial limit (trial profile + add-on balance) and keeping packs at conversion already held (step 5; ENT-D7, ENT-D14). (2) **E-9:** `TenantMembershipsPurged` now forfeits every active pack (new status `forfeited`, migration `000007`; AL-5 `billing.token_addon.revoked`, reason `tenant_purged`) on both `membership-entitlements-q` and `tenant-entitlements-q`; previously nothing forfeited the balance although QA-3/EVT-9 said rows were deleted, which the `ON DELETE RESTRICT` ledgers make impossible. This is the forfeiture of CD-55 (offboarding) and P-5a (trial expired unconverted; Entitlements' reply proposes purge as the trigger). QA-3, EVT-9, §4.2, §4.4, §7.2 updated. |
| 1.24 | 2026-11-28 | **Trial profile resolution and ENT-O3 audit (Entitlements reply to Commercial HLD v0.68, E-6 / E-8).** (1) **E-6:** `computeEffectiveSet` step 2 now treats a trial tenant with no `tenant_trial_assignments` row as `trial_specific` and applies the Catalog Trial-Specific values; previously such tenants (the default case) received the paid plan's limits, so Enterprise trials were unlimited. `custom` now uses the `trial_specific` entry as its base (Catalog publishes no `custom` entry); `full_plan` keeps the plan row. ENT-I1 returns `trial_profile: "trial_specific"` for default trial tenants. Matches §4.2 TTA and the §5.4 null-semantics table; no schema change. (2) **E-8:** ENT-O3 requires `reason` and writes AL-5 `config.trial_profile.set` in the assignment transaction; §5.4 ENT-O3 rewritten to the implemented request/response. (3) Operator trial routes corrected to `/operator/tenants/:id/entitlements/trial-profile` and `/entitlements/trial-overrides/:key` (§4.7, §5.2, §5.3, §5.4). (4) §4.0/§4.2 `tenant_trial_assignments` DDL aligned with migration `000001` (`plan_code`, `starts_at`, `ends_at`; no `reason` column, no `profile` default); §16 error catalogue: `trial_assignment_not_found` is ENT-O3 GET only. (5) `effectiveSetUnchanged` now also compares `trial_profile`, so a profile-only change writes a snapshot and emits `TenantEntitlementsChanged` (ENT-INV-6). Pending: Audit Log to add `config.trial_profile.set` to its taxonomy. |
| 1.23 | 2026-11-27 | **Billing hand-off F-3 / F-4 (BL-OQ-20 W-5, W-6).** (0) **ENT-D16:** `total_tokens` is immutable; a fully refunded pack moves to the new status `refunded` (migration `000006`); removability and listings account for refunded quantities from the ledger (§4.2 QA-2, QA-6, QA-7, ENT-O5). (1) **F-3:** Billing add-on refunds are idempotent on `billing_ref` (Billing `refund_id`) through the new append-only ledger `quota_addon_refunds` (migration `000005`, §4.2, §4.4): `ApplyBillingRefund` claims the row (`ON CONFLICT DO NOTHING`) in the same transaction as the pack update, so a DLQ redrive, a visibility-timeout cycle past the `processed_events` prune, or a re-publish under a new envelope ID no longer removes tokens twice. A `refund_id` already recorded for another tenant, or for a different purchase of the same tenant, applies nothing, is counted in `commercial_entitlements_billing_ref_conflict_total{reason="refund_ref_other_tenant"|"refund_ref_other_purchase"}` and acked (§7.2, EVT-3). (2) **F-4:** ENT-D15 records the Commercial TL decision that `TenantEntitlementsChanged{cause: addon_change}` — including from drawdowns — is permitted under S-8 (§16.2). §7.1 `cause` enum aligned with `api/asyncapi.yaml` and the code; a unit test fails if the domain, the schema and this table drift. |
| 1.22 | 2026-11-27 | **Billing ↔ Entitlements compatibility (Billing hand-off BL-OQ-28, items B-1 to B-8).** (1) **B-1:** every SQS consumer decodes Glue-framed messages (`events.GlueDecodeCodec` in `sqspipeline.NewConsumer`); previously a Glue-framed event was retried and dead-lettered (§7.2). (2) **B-2:** Billing reaches ENT-I1 by its mTLS principal (`cluster.local/ns/billing/sa/commercial-billing`, read from the last `X-Forwarded-Client-Cert` element; env `BILLING_CALLER_PRINCIPAL`) instead of `x-service-token`; `billingReadOnly` keyed on that principal; Istio rule now `GET /api/v1/internal/tenants/*` (§5.1, §5.2, §5.3, §10.2, §13.1). (3) **B-3:** snapshot upserts now refuse a snapshot computed from an older Core `record_version` (`source_record_version` guard), and `TenantStateChanged` recomputes when `cause` is a Billing subscription event (`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue`), when plan or status changed, or on `TrialReactivated` (§7.2). (4) **B-4:** consumed schemas are enforced per queue (`ValidatingCodec.ValidateConsumed`); a schema-invalid event is dead-lettered on first delivery. (5) **B-5:** Billing subscription payloads decoded into per-type structs; undecodable ones are dead-lettered, not acked. (6) **B-6:** AsyncAPI 1.6.0 lists all four Billing types on `billing-entitlements-q`. (7) **B-7:** this document aligned with the code (ENT-I1 callers and wire shape, §10.2 Billing row, §13.1). (8) **B-8:** a `billing_ref` held by another tenant no longer aborts the inbox transaction (`ON CONFLICT DO NOTHING`); counted in `commercial_entitlements_billing_ref_conflict_total` and alerted by `CommercialEntitlementsBillingRefConflict` (§11.3). (9) **E-4:** add-on balance kept on the trial snapshot after a conversion reversal — recorded as ENT-D14 (§16.2). |
| 1.21 | 2026-11-27 | **IAM upstream compatibility gap closure.** (1) `iamclient/client.go` split into two base URLs: `IAM_CATALOG_BASE_URL` (iam-catalog-admin) and `IAM_ORG_BASE_URL` (iam-org-membership); API-key auth removed — both services use Istio mTLS in-mesh. (2) URL prefix corrected: `FetchPlan` → `{IAM_CATALOG_BASE_URL}/api/v1/internal/plans/:code`; `FetchTenantSubscription` → `{IAM_ORG_BASE_URL}/api/v1/internal/tenants/:id/plan-context`. (3) `FetchAllPlans` added to `port.IAMClient` — calls `GET /api/v1/internal/plans` (CAT-I2 bulk); used by `cmd/catalog-refresh` to bootstrap empty `plan_catalog_cache` on first deploy. (4) `domain.Plan` JSON tags added (`"code"`, `"llm_token_quota_monthly"`, etc.) — required because Go's JSON decoder does not strip underscores in case-insensitive matching, so snake_case catalog keys decoded silently to nil without explicit tags, breaking quota enforcement. (5) `port.TenantSubscription` JSON tags aligned to I-17 wire shape (`PlanCode→"plan"`, `State→"status"`); `FeatureFlags []string` added (`json:"feature_flags"`); dead `TrialProfile` field removed (commercial-entitlements is the system of record for trial profiles). (6) `mapSubscriptionState` extended: `past_due`/`cancelled` → `grace_period`; `trial_expired` → `suspended`. (7) `mergeFeatureFlags` added to `effective_set.go` — unions plan baseline flags with per-tenant O-4 delta from I-17 `feature_flags[]`; result sorted for stable `effectiveSetUnchanged` comparison (ENT-INV-6). (8) `InboundTenantEvent` trimmed to `{TenantID}` matching RP wire shape; `InboundMembershipEvent` gains `actor_id`; `InboundCatalogEvent` fields corrected (`plan_code`→`code`, added `change_type` and `feature_set`). (9) `TenantSuspended`, `TenantReactivated`, `TrialExpired` added to `tenant_consumer.go` Handle switch — previously silently acked, so snapshots were never updated on suspension/reactivation/trial-expiry. (10) `dedup.go` `knownEventTypes`: `TenantProvisioned` → `TenantIdentityProvisioned`; `TrialExpired`, `TrialReactivated`, `TenantConverted`, `TenantMembershipsPurged`, `TenantSubscriptionUpdated` added. §3.2 and §3.3.3 iamclient updated; §7.2 adds `TenantIdentityProvisioned` and `TenantSubscriptionUpdated` rows; §12 config: `IAM_CORE_BASE_URL` → `IAM_ORG_BASE_URL`, `IAM_CATALOG_API_KEY` removed, `IAM_CATALOG_TIMEOUT` added; §18.1 and §18.2 integration details updated; AsyncAPI bumped to v1.5.0. |
| 1.20 | 2026-11-25 | **E-3 read-race fix: subscribe to `TenantStateChanged` from iam-org-membership.** `TenantStateChanged{cause:TrialReactivated}` added to `membership-entitlements-q` consumer (§3.3.3, §7.2, §7.7 EVT-10). `InboundTenantStateChangedEvent` domain type added (`domain/event.go`). Dead `TenantConverted` and `TenantOffboarded` case handlers removed from `membership_consumer.go` — those events arrive from Realm Provisioner on `tenant-entitlements-q`, not on `membership-entitlements-q`. `dedup.go` `knownEventTypes` updated. AsyncAPI bumped to v1.4.0. ENT-D7 decision note corrected: trial-deletion on conversion is in `tenant_consumer.go → handleOffboard`, not `membership_consumer.go`. Config env var names aligned (§14 table). |
| 1.19 | 2026-11-24 | **LLD gap closure — sync with actual implementation.** (1) ENUM renamed `addon_status` → `quota_addon_status`; values `exhausted`/`forfeited` → `consumed`/`revoked` to match migration 000001 and domain code. (2) `quota_addons` DDL aligned: `set_by` → `granted_by`; `limit_key` column added; `purchased_at`, `expiry_deferred_since`, `expiry_attempts` removed (not in schema). FIFO ordering corrected from `purchased_at` to `expires_at ASC NULLS LAST, created_at ASC`. (3) Migration `000002_addon_billing_ref` documented (adds `billing_ref` column + `uq_quota_addons_billing_ref` unique index; E-1/BL-OQ-4). (4) QA-5 updated — unique index is a second-line idempotency guard; QA-6 updated to reflect `consumed`/`revoked` semantics. (5) §8.4 refund sequence: `GetByID(purchase_ref)` → `GetByBillingRef(tenant_id, purchase_ref)` (E-2/BL-OQ-20); new edge-case table covering malformed-event NACK (Review-1), cross-tenant billing_ref alert+ack (Review-4), recompute-retry (Review-2), refund-before-purchase retry (Review-5). (6) ENT-I1 response: `addon_eligibility` per-resource field added (E-4/BL-OQ-3). (7) §13.1 CronJobs: replaced 2 entries (`cmd/expiry`, `cmd/catalog-refresh`) with 5 reconciler jobs via `cmd/reconciler --job=<name>`; added `AuthorizationPolicy` Helm resource (E-5/BL-OQ-3). (8) §17 error taxonomy: `billing_ref_already_claimed` added (Review-4). (9) EVT-8: removed "Sequential at MVP; ENT-D1 open" — ENT-D1 resolved via `CatalogFanoutWorkflow` (§8.6). |
| 1.18 | 2026-11-24 | **BL-OQ-4 / BL-OQ-20 (W-7): add-on event ownership and AL-5 audit path documented.** §7.1: explicit no-event statement — Entitlements never publishes an add-on-specific event; operator corrections and pack expiry are audited exclusively via AL-5 (`billing.token_addon.granted`, `.revoked`, `.expired`). §7.2: `TenantQuotaAddOnChanged` consumer row expanded with `reason` enum (`purchase` \| `refund`) and both code paths. §8.4: flow diagram updated to show purchase and refund dispatch, `billing_ref`-based idempotency for purchase, and `purchase_ref` lookup for refund. |
| 1.17 | 2026-11-22 | **ENT-D7 closed.** `TenantConverted` trial-deletion code confirmed complete (`tenant_consumer.go` → `handleOffboard`); "approved pending Product confirmation" caveat removed from §16.2. ENT-D6 trial profile limit numbers remain the only Product/Finance decision outstanding. |
| 1.16 | 2026-11-22 | **Workflow team response incorporated; Commercial confirmations recorded.** Five LLD wording corrections: §5.2 adds `x-tenant-roles` to ENT-I1 internal-route header check; fail-closed row scoped to gated limits with W-4 queue-grant exception; freshness row updated to actual built behaviour (60 s TTL, stale-while-revalidate up to 2× TTL, 10-minute fallback, configurable via `ENTITLEMENTS_STALE_TTL`); `dedicated_workflow_queue` sentence corrected to pick-start-queue-and-register-as-side-effect; §7.1.2 Workflow subscriber rows removed (not needed at Phase 1, note added). ENT-D10 updated with: Workflow confirmation of non-conflicting queue names and Go SDK v1.46.0; Commercial confirmations of port 8080 (final, `deploy/helm/values.yaml`), pod label `app.kubernetes.io/name: commercial-entitlements` (final, `deployment.yaml`), 10-min freshness fallback accepted, and Commercial SDK currently v1.30.0 (upgrade path noted). §16.3 Workflow Team sign-off updated to Conditionally Ready. Only remaining Commercial action: publish LLD v1.15 to design repository. |
| 1.15 | 2026-11-18 | **ENT-D3 framed as Product decision PD-LLM-1 (Commercial HLD v0.62).** Nine principles recorded (tiers differ only for draft and judge; common platform models elsewhere; sole `bge-m3` and `bge-reranker-v2-m3`; cross-family judge; Sonnet default with Opus for defined scenarios; fixed-task aliases mapped to exact Bedrock IDs by configuration; English and Arabic evaluation before any replacement) and four confirmations required before approval (ap-south-1 availability, Arabic evaluation, Finance quota validation, `draft-premium-max` routing rules). No Entitlements change. |
| 1.14 | 2026-11-18 | **ENT-D3 proposed model table recorded (Product decision memo; Commercial HLD v0.61).** §16.1 ENT-D3 now carries the proposed models per `model_tier` and task class, the virtual model names and the approval steps. Status: proposed, pending Product. No Entitlements change: the service serves the tier label only. |
| 1.13 | 2026-11-18 | **B-2 approved: override history retained at tenant purge (Commercial HLD v0.60).** `TenantMembershipsPurged` deletes active entitlement state and operational overrides but keeps `entitlement_override_history` as an immutable audit record under the platform's standard audit-retention policy, archivable after offboarding; deleted only if Legal identifies a regulatory erasure requirement. Fixed the contradicting statements in the table notes and EOH-3; §15.1 and §15.2 aligned; `quota_addon_shortfalls` added to the retained records; B-2 moved to resolved. |
| 1.12 | 2026-11-18 | **ENT-D8 approved: deferred pack expiry (Commercial HLD v0.59).** A due add-on pack stays `active` until its final usage reconciliation (ENT-I3 drawdown) succeeds; `cmd/expiry` retries on every run and expires the pack only after a successful drawdown. Deferrals are recorded (`expiry_deferred_since`, `expiry_attempts`), audited (`billing.token_addon.expiry_deferred` on first deferral; `billing.token_addon.expired` when finally expired), measured and alerted above `ADDON_EXPIRY_DEFER_ALERT_HOURS` / `ADDON_EXPIRY_DEFER_ALERT_PACKS`. Reconciliation correctness takes precedence over strict expiry-time enforcement. QA-4, new QA-6, §8.8, §11, §12, §14, §20.7 updated; ENT-D8 moved to resolved. |
| 1.11 | 2026-11-18 | **ENT-D12 approved (Commercial HLD v0.58).** Shortfall defaults adopted: `SHORTFALL_TOLERANCE_TOKENS=10000`, `SHORTFALL_TOLERANCE_PCT=1`, `SHORTFALL_HIGH_VALUE_TOKENS=250000`, `SHORTFALL_REPEAT_COUNT=2`, `SHORTFALL_REPEAT_WINDOW_MONTHS=3`; configuration-driven, adjustable after production review without code change. High-value or repeated shortfalls now **always** go to operator review and Commercial escalation, even when within tolerance (QAS-5, QAS-7, ENT-I3, alert, runbook, test updated). ENT-D12 moved to resolved. |
| 1.10 | 2026-11-18 | **ENT-D11 resolved: shortfall resolution policy (Commercial HLD v0.57).** Every shortfall gets a formal disposition. At or below the tolerance (`SHORTFALL_TOLERANCE_TOKENS` / `_PCT`) ENT-I3 auto-accepts it as commercial loss (`resolved_by` = `commercial-system`, audited). Above it, operator review via ENT-O7 with one of four dispositions renamed to the policy terms: `accepted_loss`, `entitlement_correction`, `metering_correction`, `billing_escalation`; each audited and linked to the shortfall (`disposition_ref`; ENT-O5 takes `shortfall_id`); owner per disposition recorded. High-value or repeated shortfalls are escalated regardless of disposition (`escalated`, `escalation_reason`, P2 alert). Config, metrics, alerts, runbook §20.6 and tests updated. Threshold values to approve → new open item ENT-D12. |
| 1.9 | 2026-11-18 | **ENT-D9 resolved: drawdown shortfalls are recorded, audited and alerted, never silently absorbed (Commercial HLD v0.56).** ENT-I3 drains all available balance, then records the uncovered amount: `quota_addon_drawdowns` gains `tokens_requested` and `shortfall_tokens`; new table `quota_addon_shortfalls` (reconciliation record, `open` → `under_review` → `resolved`); audit entry `billing.token_addon.drawdown_shortfall`; metrics replace `addon_overdraft_total`; configurable alert thresholds; operator routes ENT-O6 (list) and ENT-O7 (review/resolve, audited `billing.token_addon.shortfall_resolved`); runbook §20.6; tests. The resolution policy for the uncovered amount is Commercial + Product's (new open item ENT-D11). |
| 1.8 | 2026-11-18 | **ENT-D6 proposed values recorded (Product decision memo, Commercial HLD v0.55).** §16.1 ENT-D6 now carries the proposed Trial-Specific and Reduced values for all six `plan_trial_profiles` rows (explicit Enterprise caps), the rollout steps and the open Product points. Status: proposed, pending Product approval. No code change; values are Catalog data read through CAT-I2. |
| 1.7 | 2026-11-17 | **ENT-D7 resolved (approved pending Product confirmation; Commercial HLD v0.54).** On `TenantConverted` the conversion deletes `tenant_trial_assignments` and `trial_entitlement_overrides` in one transaction; subscription-scoped `entitlement_overrides` stay in effect. A trial benefit meant to outlive conversion must be re-created as a commercial override before or during conversion. Stated in TTA-2, TEO-2, the `tenant-entitlements-q` row (§7.2), new invariant ENT-INV-7 (§3.4), and moved from §16.1 to §16.2. |
| 1.6 | 2026-11-17 | **ENT-D4 resolved by the ENT-D1 decision (Commercial HLD v0.53).** New §8.7 `OverrideExpiryFanoutWorkflow` in Phase 1 with the same batching, concurrency, retry and observability model as `CatalogFanoutWorkflow`: hourly `cmd/expiry` CronJob only starts it (workflow ID per hour window), tenants with due overrides paged and processed in parallel, per-tenant guarded delete + history + audit + single recompute, continue-as-new. Covers `entitlement_overrides` and `trial_entitlement_overrides`; add-on pack expiry stays on the `cmd/expiry` path (ENT-D8). Task queue `ent-expiry-fanout` on the same worker. Updated §3, §9.7, §10.3, §11, §12, §13.1, §14.1, §20.3, §21.5; ENT-D4 moved to resolved (§16.2). |
| 1.5 | 2026-11-17 | **ENT-D1 decided: `PlanCatalogChanged` fan-out as a Temporal workflow (Commercial HLD v0.52).** New §8.6 `CatalogFanoutWorkflow` on the platform Temporal cluster: deterministic workflow ID per trigger, affected tenants only (`entitlement_snapshots.plan`), parallel idempotent `RecomputeTenant` activities under `FANOUT_MAX_PARALLEL`, continue-as-new paging, one AL-5 `platform_tenant` entry per run. New invariant ENT-INV-6 (a no-op recompute writes nothing). New §9.7 (Temporal unavailability) and §20.5 runbook; worker Deployment, `cmd/worker`, Temporal adapter and port (§3); Temporal SDK dependency (§3.1); index `idx_snapshots_plan` (§4.2); configuration (§12); metrics and alerts (§11); tests (§14.1). The catalog-refresh CronJob now starts the same workflow instead of batching itself (§21.4). ENT-D1 moved to resolved (§16.2); ENT-D4 defaults to the same pattern, pending confirmation; new open item ENT-D10 (Temporal namespace provisioning and access). |
| 1.4 | 2026-11-17 | **Structural alignment with Org & Membership LLD conventions.** §4.0: Mermaid `erDiagram` replaces ASCII block diagram. §4.2: Notes + numbered invariant families added to all 11 tables (`EO-*`, `EOH-*`, `ES-*`, `PCC-*`, `TTA-*`, `TEO-*`, `QA-*`, `QAD-*`, `PAE-*`, `OUT-*`, `PE-*`). §5.3: Endpoint catalogue split into Internal / Tenant / Operator route subsections. §7.1.1: AWS Glue Schema Registry CI pipeline + SCHEMA-1..4 invariants. §7.1.2: SNS → SQS fan-out subscriber queues table. §7.6: AsyncAPI contract dedicated section. §7.7: EVT-1..9 event invariants. §8: All flows converted to Mermaid `sequenceDiagram` (cache hit, cache miss, cold compute, ENT-O1 override set, `TenantPlanChanged` consumer, `TenantQuotaAddOnChanged` consumer). §11.1: SLOs table (p99 per endpoint class + event freshness). §14.2: `.github/workflows/schema-registry.yml` and enforcement scripts documented. No content removed. |
| 1.3 | 2026-11-16 | **Aligned with Commercial HLD v0.51 (CD-55 — Token Add-on Balance).** New feature: tenant token add-on packs. New tables: `quota_addons` (one row per purchased pack), `quota_addon_drawdowns` (one record per period close per tenant). New event consumer: `TenantQuotaAddOnChanged` on `billing-entitlements-q` — adds pack to `quota_addons`, recomputes effective `llm_token_quota_monthly` (plan/override base + add-on balance available this period), emits `TenantEntitlementsChanged`. Two new endpoints: ENT-I3 (`POST /api/v1/internal/tenants/:id/quota-addons/drawdowns` — Usage & Metering records period consumption at rollover; idempotent per tenant+period; FIFO oldest-pack-first draw-down) and ENT-O5 (`POST /api/v1/operator/tenants/:id/quota-addons` — platform_operator manual correction: add, remove unused, goodwill credit, reverse duplicate grant, migration adjustment; reason required; audited). Add-on balance survives `cancelled`/`suspended`; forfeited on `TenantMembershipsPurged`. Pack expiry (12 months from purchase): Usage & Metering reports consumption first, then Entitlements marks expired, forfeits remainder, recomputes, emits event. Package layout updated: `domain/addon.go`, `port/addon_repository.go`, `service/addon_service.go`, `adapter/inbound/http/addon_handler.go`, `adapter/outbound/postgres/addon_repository.go`. HLD parent reference updated v0.28 → v0.51. No changes to trial profile, override, or Catalog integration. |
| 1.2 | 2026-11-10 | **Aligned with Catalog LLD v1.57 (CD-51 fully implemented).** Catalog changes: `TrialProfileFullPlan = "full_plan"` domain constant added; `custom` explicitly absent with comment (Entitlements owns it); `PatchTrialProfile` returns `404` for `full_plan`, `400` with full 4-profile explanation for unknown profiles; Catalog LLD v1.57 updated with §4.2 DDL, §4.4 migration, §5.3 CAT-5a, §5.4 full spec. Entitlements LLD: Catalog version references updated 1.56 → 1.57; A-8 updated with `full_plan` and `custom` ownership clarified; §18.2 expanded with `trial_profiles` CAT-I2 shape, profile-to-data-source table, and CAT-5a spec; contract test updated. No changes to Entitlements data model — the 4-profile design was already correctly specified. |
| 1.1 | 2026-11-05 | **Aligned with Commercial HLD v0.28.** (1) ENT-I1 read contract fully specified — fields, types, null semantics, freshness, `feature_flags` contract — unblocking Workflow W-3 and W-4. (2) Trial entitlement profiles (CD-6/CD-51): `tenant_trial_assignments` and `trial_entitlement_overrides` tables; four profiles (Trial-Specific default, Reduced, Full, Custom); new `source: trial_profile` in limits response; new operator endpoints ENT-O3/ENT-O4. (3) Workflow namespace corrected to `workflow-app`; both Definition (`workflow-definition-service`) and Execution (`workflow-execution-service-api`) ServiceAccounts admitted (W-6, CD-29). (4) CD-12 (quota period = UTC calendar month); CD-11 (AI Team owns access-log feed, not direct callback). (5) CD-42 closed (`past_due` runs); CD-53 added as open item. (6) Resolved decisions updated (CD-6, CD-12, CD-27, CD-33, CD-42, CD-44). |
| 1.0 | 2026-11-01 | Initial draft. Establishes the Entitlements Service LLD, owned by the Commercial Team per CD-4. API contract, DDL, event payloads, I-17 and CAT-I2 integration, fail-closed rule, freshness bound, override expiry, and cache TTLs are all first-specified here — previously placeholders in the Commercial HLD §5.2. Derived from Commercial HLD v0.18, Core LLD 2.41, and Catalog LLD 1.57. |

---

## Table of Contents

1. [Document Overview](#1-document-overview)
2. [Service Responsibilities and Boundaries](#2-service-responsibilities-and-boundaries)
3. [Architecture and Package Layout](#3-architecture-and-package-layout)
4. [Data Model](#4-data-model)
   - [4.0 Entity-relationship overview](#40-entity-relationship-overview)
5. [API Contract](#5-api-contract)
6. [Caching Design](#6-caching-design)
7. [Event Architecture](#7-event-architecture)
8. [Key Request Flows](#8-key-request-flows)
9. [Concurrency, Consistency, and Failure Handling](#9-concurrency-consistency-and-failure-handling)
10. [Security](#10-security)
11. [Observability](#11-observability)
12. [Configuration](#12-configuration)
13. [Deployment and Scaling](#13-deployment-and-scaling)
14. [Testing Strategy](#14-testing-strategy)
15. [GDPR, Data Lifecycle, and Compliance](#15-gdpr-data-lifecycle-and-compliance)
16. [Open Questions and Sign-off Register](#16-open-questions-and-sign-off-register)
17. [Appendix — Error Taxonomy](#17-appendix--error-taxonomy)
18. [Integration Details](#18-integration-details)
19. [Migration Strategy](#19-migration-strategy)
20. [Operational Considerations](#20-operational-considerations)
21. [Performance Considerations](#21-performance-considerations)

---

## 1. Document Overview

This document is the definitive low-level design for the **Entitlements Service** (`commercial-entitlements`). It owns what the Commercial Domain HLD explicitly defers to it: the final API contract and response shapes, the `TenantEntitlementsChanged` event payload, the Core I-17 re-read and `record_version` staleness rule, the fail-closed rule and freshness bound, the override expiry job, and all cache TTLs.

The service answers one question for every caller on the platform: **what is this tenant entitled to right now?** It is a read model — its only system-of-record data is the per-tenant numeric limit overrides for custom deals. Everything else is derived on demand from the IAM Catalog service (plan grants, via CAT-I2) and Org & Membership Core (tenant state, via I-17).

**What this document does not own.** Billing subscription logic (`hld-billing-service.md`), usage counters (`hld-usage-metering-service.md`), the plan catalog table (`iam-lld-catalog-admin-config-service.md`), tenant identity or realm state (`iam-lld-org-membership-service.md`), and boolean feature-flag overrides (`tenants.feature_flags`, owned by Core's O-4). Where this LLD and the HLD disagree, the HLD is authoritative; discrepancies are flagged in §16.

---

## 2. Service Responsibilities and Boundaries

### 2.1 In scope

- Computing and serving the **effective entitlement set** per tenant: plan tier, entitlement state derived from subscription status, effective feature flags, effective numeric limits, `model_tier`, and — during a trial — the active trial entitlement profile (CD-6, CD-51).
- Owning **per-tenant numeric limit overrides** for custom deals (subscription-scoped) and **trial-scoped overrides** for the `custom` trial profile.
- Owning the **per-tenant trial entitlement profile assignment** (`trial_specific`, `reduced_plan`, `full_plan`, or `custom`), set by an operator with a mandatory reason.
- Emitting `TenantEntitlementsChanged` whenever the effective set changes, so downstream enforcers re-render without polling.
- Caching the computed effective set in Valkey (short TTL) and snapshotting it in Postgres (rebuildable).
- **Sole writer of the Gateway token ceiling** in Valkey (`quota:tenant:{tenant_id}:llm_token_quota_monthly`, ENT-D13, authoritative since UM-OQ-1). It publishes `V + S` (ENT-D13a) on every recompute and every trigger of ENT-D13b, writes an explicit sentinel for unlimited (ENT-D13c), deletes month M−2 usage counters (`quota:usage:{tenant_id}:llm_token_quota_monthly:{period}`) monthly via `quota-reset` (UM-OQ-6; the Rate Limit Service writes the counters and owns their TTL) and, if Product decides so, deletes the tenant's current-month counter at conversion (ENT-D13e). This lets the AI Team's Rate Limit Service enforce by atomic `INCR` without a network hop to this service. No other service writes the ceiling.
- Delivering operator mutations as AL-5 audit entries to the Audit Log Service.
- Running the reconciler CronJobs: override and add-on expiry, the hourly `catalog-refresh` that applies plan changes, monthly `quota-reset`, outbox / inbox pruning, and the hourly read-only `shortfall-report` that reports the shortfall backlog (§11.2).
- Managing the tenant's **token add-on balance** (CD-55): accumulating purchased packs in `quota_addons`, recording period draw-downs in `quota_addon_drawdowns`, expiring packs 12 months after purchase, and forfeiting the balance on `TenantMembershipsPurged`. The effective `llm_token_quota_monthly` = plan or operator-override base + add-on balance available this period (FIFO, oldest pack drawn down first).

### 2.2 Out of scope (owned elsewhere)

| Concern | Owner |
|---|---|
| Plan catalog data (`plans` table: limits, model_tier, feature_set) | Catalog / Admin Config Service (`iam-catalog-admin`, CAT-I2) |
| Trial profile limit values (`plan_trial_profiles` table: Trial-Specific and Reduced rows per plan) | Catalog / Admin Config Service (CD-51 — built, Nov 2026) |
| Tenant subscription state and billing period | Billing Service |
| Boolean flag overrides (`tenants.feature_flags`) and the `x-feature-flags` header | Core Org & Membership (O-4) + AuthZ Enrichment |
| Token enforcement: incrementing `quota:usage:*` (`INCR`) and refusing above the ceiling, including fail-closed on a missing ceiling (ENT-RISK-1) | AI Team (Rate Limit Service). It is the sole writer of the counter's increments and never writes the ceiling |
| Consumption bookkeeping, quota period (UTC calendar month, CD-12), quota events, rendering of the API budget / rate and the model allow-list into the ingress Envoy and the Gateway, and the read-back check of this service's token ceiling | Usage & Metering. It reads the ceiling, alerts on mismatch, and never writes it (Usage & Metering LLD §8.4.1, USG-INV-12) |
| Gateway access-log usage feed to Usage & Metering | AI Team (CD-11 — owns the feed end to end) |
| Seat cap enforcement | Core Org & Membership |
| Data residency (`tenants.residency_mode`, `x-residency-mode`) | Core + AuthZ Enrichment; not stored here (CD-37) |
| Rollout flags (e.g. `llm.refiner.*`) | LLM team's own configuration; not plan grants (CD-45) |
| Tenant identity, realm lifecycle, authentication | IAM subsystem |

### 2.3 Ownership split — boolean vs. numeric overrides

**CD-2 (TL decision, 15 Oct 2026):** the boolean/numeric override split is kept and not moved.

```
boolean overrides  → Core tenants.feature_flags (O-4) → AuthZ Enrichment x-feature-flags
numeric overrides  → Entitlements entitlement_overrides (this service, §4.2)
```

This service reads the boolean side from Core's I-17 `feature_flags` field (the effective merged value `planDefaults(plan) ⊕ tenants.feature_flags`), which Core already computes. It does not re-derive boolean flags itself and never writes `tenants.feature_flags`.

---

## 3. Architecture and Package Layout

The service follows the platform Clean Architecture / Ports-and-Adapters layout (HLD §15.3): dependencies point inward, `core/domain` imports nothing external, and a single composition root (`cmd/server/main.go`) wires all adapters. Seven CronJobs are dispatched through `cmd/reconciler --job=<name>` (Helm `values.yaml` `cronjobs`): `override-expiry`, `addon-expiry`, `outbox-prune`, `processed-events-prune`, `quota-reset`, `catalog-refresh`, `shortfall-report`. Standalone `cmd/expiry` and `cmd/catalog-refresh` binaries are retained for direct invocation and local development; Helm deploys neither, nor `cmd/worker`.

```
commercial-entitlements/
├── cmd/
│   ├── server/
│   │   ├── main.go               # composition root — DB pool, Valkey, IAM client, 4 SQS consumers (each skipped when its
│   │   │                         #   queue URL is unset), outbox runner, AL-5 audit runner, HTTP server, shutdown
│   │   ├── config.go             # loadShortfallConfig — the five SHORTFALL_* env vars (§12)
│   │   ├── wiring.go             # buildTopicCodec / buildTopicPublisher for the entitlement-events SNS topic
│   │   ├── hooks.go              # installOTelHooks — span-context extractor (outbox) and consumer span factory (SQS)
│   │   ├── identity.go           # resolveAppEnv — one resolved environment for metrics/tracing/logs
│   │   └── swagger_info.go       # swaggo @title/@version metadata
│   ├── reconciler/               # Helm CronJob dispatcher — all 7 scheduled jobs run via
│   │   ├── main.go               #   cmd/reconciler --job=<name> (values.yaml §13.1); BYPASSRLS system pool
│   │   ├── identity.go
│   │   └── jobs/
│   │       ├── jobs.go               # job Context, Result
│   │       ├── override_expiry.go    # --job=override-expiry  (0 * * * *)  OverrideService.ExpireDueOverrides: delete due overrides, history, AL-5, recompute (no Temporal; §8.7)
│   │       ├── addon_expiry.go       # --job=addon-expiry     (30 * * * *) expires due add-on packs; settles each through UM-I2 first (ENT-D8, §8.8)
│   │       ├── outbox_prune.go       # --job=outbox-prune     (0 3 * * *)  prunes published outbox_events rows (OUTBOX_RETENTION_DAYS, 8)
│   │       ├── processed_events_prune.go # --job=processed-events-prune (0 4 * * *) prunes processed_events (PROCESSED_EVENTS_TTL_DAYS, 8)
│   │       ├── quota_reset.go        # --job=quota-reset      (0 0 1 * *)  deletes month M−2 usage counters (UM-OQ-6); rewrites ENT-D13 ceilings with this month's Sc (ENT-D13b; renews the TTL, R-1)
│   │       ├── catalog_refresh.go    # --job=catalog-refresh  (15 * * * *) applies Catalog plan changes to tenants without Temporal (option A, ENT-RISK-4)
│   │       └── shortfall_report.go   # --job=shortfall-report (45 * * * *) read-only: ShortfallRepository.BacklogStats → the four shortfall gauges (SHORTFALL_REVIEW_DAYS, 7; §11.2)
│   ├── expiry/
│   │   └── main.go               # standalone: starts the Temporal ExpiryFanoutWorkflow (not deployed; Helm uses cmd/reconciler)
│   ├── catalog-refresh/
│   │   └── main.go               # standalone catalog-refresh binary (direct invocation / local dev); Helm uses cmd/reconciler
│   ├── worker/
│   │   └── main.go               # Temporal worker — CatalogFanoutWorkflow and ExpiryFanoutWorkflow on task queues ent-catalog-fanout / ent-expiry-fanout
│   │                             #   commercial-entitlements; not in the Helm chart (§8.6)
│   └── migrate/
│       └── main.go               # schema migration runner; Helm pre-install/pre-upgrade hook Job
├── internal/
│   ├── core/
│   │   ├── domain/               # addon.go, entitlement.go (EffectiveSet, EntitlementState, LimitKey, LimitValue),
│   │   │                         #   errors.go (DomainError sentinels), event.go + event_helpers.go (payloads, EffectiveSetCause,
│   │   │                         #   inbound event types), override.go, plan.go, quota_ceiling.go (ENT-D13), shortfall.go (incl. ShortfallStats),
│   │   │                         #   snapshot.go, trial.go
│   │   ├── port/
│   │   │   ├── inbound.go        # service interfaces (EffectiveSetService, OverrideService, AddonService, …)
│   │   │   ├── outbound.go       # repositories, Cache, IAMClient, TxRunner, TemporalStarter, settler, audit recorder
│   │   │   ├── context.go        # WithTenantID / TenantIDFromContext (RLS binding), WithTx
│   │   │   └── logger.go         # Logger — service-layer structured logging
│   │   └── service/
│   │       ├── effective_set.go  # GetEffectiveSet (cache → snapshot, never computes) and Recompute (re-read I-17, discard
│   │       │                     #   stale record_version, merge catalog + overrides + trial + addon_balance, derive state, write snapshot)
│   │       ├── override.go       # PUT/DELETE override with history + audit + outbox in one tx; ExpireDueOverrides
│   │       ├── override_audit.go # AL-5 entries for overrides and trial overrides
│   │       ├── trial.go          # ENT-O3/O4 trial profile and trial overrides
│   │       ├── addon.go          # CD-55: TenantQuotaAddOnChanged, ENT-I3 drawdowns (FIFO), shortfalls (ENT-D11),
│   │       │                     #   pack expiry (ENT-D8), operator corrections; recompute after each mutation
│   │       ├── catalog.go        # plan reads (Valkey, else Catalog CAT-I2a; RefreshPlan); FanoutCatalogRefresh
│   │       ├── quota_ceiling.go  # ENT-D13 token ceiling V + Sc
│   │       └── helpers.go
│   ├── adapter/
│   │   ├── inbound/
│   │   │   ├── http/
│   │   │   │   ├── router.go               # Gin route registration (internal, tenant, operator; §5.3)
│   │   │   │   ├── entitlement_handler.go  # ENT-I1, ENT-I1b recompute, ENT-T1
│   │   │   │   ├── plans_handler.go        # ENT-I2 GET …/internal/tenants/:id/plans/current; operator plan list/refresh
│   │   │   │   ├── override_handler.go     # ENT-O1/O2 …/operator/tenants/:id/entitlements/overrides[/:limitKey]
│   │   │   │   ├── trial_handler.go        # ENT-O3/O4
│   │   │   │   ├── addon_handler.go        # ENT-I3 drawdown; ENT-O5 …/operator/tenants/:id/entitlements/addons
│   │   │   │   ├── shortfall_handler.go    # ENT-O6/O7
│   │   │   │   ├── middleware.go           # internalServiceRequired, readOnlyCallers, drawdownCallerRequired,
│   │   │   │   │                           #   operatorRequired, tenantIDGate (validates :id, binds it with
│   │   │   │   │                           #   port.WithTenantID), tenantAdminRequired (ENT-T1: x-tenant-id == :id)
│   │   │   │   ├── dto.go                  # request/response DTOs
│   │   │   │   ├── errors.go               # HandleError — domain error → RFC 9457 problem (§17)
│   │   │   │   └── asyncapi.go, swagger_*.go  # /asyncapi.yaml, docs routes (DOCS_ENABLED)
│   │   │   ├── sqspipeline/                # platform-events SQS consumer wrapper: consumed-schema validation, DLQ preflight, tracing
│   │   │   └── consumer/
│   │   │       ├── billing_consumer.go     # billing-entitlements-q: TenantPlanChanged, TenantSubscriptionCancelled,
│   │   │       │                           #   TenantReactivated (source=billing), TenantQuotaAddOnChanged (CD-55)
│   │   │       ├── tenant_consumer.go      # tenant-entitlements-q: TenantIdentityProvisioned, TenantSubscriptionUpdated,
│   │   │       │                           #   TenantSuspended, TenantReactivated (source=operator), TrialExpired → Recompute;
│   │   │       │                           #   TenantMembershipsPurged (forfeit add-ons, E-9), TenantConverted, TenantOffboarded → handleOffboard
│   │   │       ├── catalog_consumer.go     # catalog-entitlements-q: PlanCatalogChanged — refresh the plan, start
│   │   │       │                           #   CatalogFanoutWorkflow when Temporal is wired (§8.6)
│   │   │       ├── membership_consumer.go  # membership-entitlements-q: TenantMembershipsPurged,
│   │   │       │                           #   TenantStateChanged (TrialReactivated E-3; Billing causes B-3; plan/status changed; EVT-10)
│   │   │       └── dedup.go                # processOnce / ackUnknown over port.Inbox
│   │   ├── temporal/
│   │   │   ├── catalog_fanout_workflow.go  # CatalogFanoutWorkflow, ExpiryFanoutWorkflow; task queues ent-catalog-fanout / ent-expiry-fanout
│   │   │   ├── activities.go               # ListTenantsByPlanActivity, RecomputeEntitlementsActivity,
│   │   │   │                               #   ExpireOverridesActivity, ExpireAddonsActivity
│   │   │   └── starter.go                  # implements port.TemporalStarter
│   │   └── outbound/
│   │       ├── postgres/                   # repositories (override, snapshot, catalog cache, addon, shortfall, refund, trial,
│   │       │   │                           #   counter reset, idempotency/inbox), tenant_guc.go (TenantGUCProvider),
│   │       │   │                           #   db.go (DSN helpers), migrate.go (RunMigrations), logger_adapter.go;
│   │       │   │                           #   ShortfallRepository.BacklogStats (cross-tenant, system pool) for shortfall-report
│   │       │   └── migrations/             # 000001 … 000014 (§4.4)
│   │       ├── valkey/
│   │       │   └── cache.go                # go-redis/v9 — ent:tenant:{id}; ent:plans:{code};
│   │       │                               #   quota:tenant:{id}:llm_token_quota_monthly (ENT-D13 enforcement ceiling);
│   │       │                               #   quota:usage:{id}:llm_token_quota_monthly:{period} month M−2 SCAN+DEL by quota-reset (ENT-D13, UM-OQ-6)
│   │       ├── usagemetering/
│   │       │   └── client.go               # SettleBeforeExpiry → {USAGE_METERING_BASE_URL}/api/v1/internal/tenants/:id/usage/addon-settlements (UM-I2, ENT-D8)
│   │       │                               #   timed by commercial_entitlements_dependency_request_seconds (settle_addon)
│   │       ├── iamclient/
│   │       │   └── client.go               # FetchPlan + FetchAllPlans → {IAM_CATALOG_BASE_URL}/api/v1/internal/plans[/:code] (iam-catalog-admin, CAT-I2)
│   │       │                               #   FetchTenantSubscription → {IAM_ORG_BASE_URL}/api/v1/internal/tenants/:id/plan-context (iam-org-membership, I-17)
│   │       │                               #   Both over Istio mTLS; no API key; otelhttp traced (OBS-9); every call timed by
│   │       │                               #   commercial_entitlements_dependency_request_seconds (get_plan, list_plans, plan_context)
│   │       ├── auditrecorder/
│   │       │   └── recorder.go             # platform-audit auditoutbox enqueue + AL-5 audit.Client (SourceService
│   │       │                               #   commercial-entitlements, CallerDomainCommercial); runner config
│   │       ├── eventbus/
│   │       │   ├── publisher.go            # outbox.Enqueue under the platform-events/v2 outbox.Runner
│   │       │   ├── codec.go, glue_codec.go # GlueCodec — Glue wire header; version resolved at startup by definition
│   │       │   ├── validating_codec.go     # ValidatingCodec — Validate (publish) + ValidateConsumed(queue, type) via consumedSchemaFiles (B-4)
│   │       │   └── schemas/
│   │       │       ├── tenant_entitlements_changed.json  # produced; schema-gov extract output; CI drift-gated
│   │       │       └── inbound_*.json        # 6 consumed schemas (incl. inbound_billing_tenant_{plan_changed,subscription_cancelled,reactivated}.json)
│   │       └── metrics/
│   │           ├── registry.go             # commercial_entitlements_* Tier 3 metrics (§11.2)
│   │           └── business.go             # Inc*/Observe* helpers
├── api/
│   ├── asyncapi.yaml             # TenantEntitlementsChanged contract — AsyncAPI 3.0 source of truth
│   └── embed.go                  # //go:embed asyncapi.yaml; served at GET /asyncapi.yaml
├── docs/
│   ├── lld/                      # this document
│   ├── architecture/             # README + mermaid diagrams
│   ├── observability/            # README, metric-registry.md, migration.md, runbooks.md
│   ├── runbook-*.md              # outbox dead letter, recompute latency, RLS cross-tenant, schema registry
│   └── swagger/                  # generated (make swag: swag init + tools/swaggerproblem)
├── deploy/
│   ├── helm/                     # API Deployment, HPA (2–8), 7 CronJobs (via cmd/reconciler), migrate Job, PDB,
│   │                             #   NetworkPolicy, AuthorizationPolicy, ServiceMonitor, PrometheusRule (+ platform-audit rules),
│   │                             #   optional Ingress/HTTPRoute + Envoy Gateway policies (ingress.enabled, default false)
│   ├── observability/            # alert rules (+ promtool tests app-alerts.test.yml, make alerts-test), SLO rules, Grafana dashboards, prometheus-adapter rule
│   └── aws-iam/                  # IAM policy for SNS/SQS/Glue
├── tools/swaggerproblem/         # make swag step: merges problem.SwaggerDefinitions() into docs/swagger/ (PGC-3)
├── test/
│   ├── unit/                     # mocks — no Docker
│   ├── postgres/                 # testcontainers Postgres — repositories, RLS, migrations (-tags=integration)
│   ├── integration/              # Glue codec / wire tests (-tags=integration)
│   ├── e2e/                      # HTTP stack against Postgres (-tags=e2e)
│   ├── helm/                     # rendered-chart tests (-tags=helm)
│   └── dbseed/                   # test seed helpers
└── Dockerfile  docker-compose.yml  Makefile  go.mod  .golangci.yml  .go-arch-lint.yml
```

### 3.1 Shared library dependencies

```
require (
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2  v2.8.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2     v2.4.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2   v2.1.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-schemagov     # Python CLI — not in go.mod
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit         v0.1.2  # direct-write AL-5 outbox (pkg/auditoutbox + pkg/audit)
    github.com/redis/go-redis/v9                             v9.24.1
    go.temporal.io/sdk                                       v1.52.0 # cmd/worker, cmd/expiry; server only when TEMPORAL_HOST_PORT is set
)
```

`platform-schemagov` is a Python CLI (`schema-gov`), installed by CI (`validate-test.yml` pins v0.4.0) — no Go import, no runtime dependency. `iam-keycloakclient` is **not** a dependency.

### 3.2 Dependency rules (enforced in CI)

`core/domain` imports nothing external. `core/port` imports only `core/domain`. `core/service` imports only `core/domain` and `core/port`. `adapter/*` implements `core/port`. Enforced by `go-arch-lint` (`.go-arch-lint.yml`, `.github/scripts/arch-lint.sh`).

The single outbound IAM client (`iamclient/client.go`) implements `port.IAMClient`. It reads `IAM_CATALOG_BASE_URL` (iam-catalog-admin for CAT-I2) and `IAM_ORG_BASE_URL` (iam-org-membership for I-17). Both upstreams are accessed over Istio mTLS — no API key is sent. The client is `otelhttp`-instrumented with W3C traceparent injection (OBS-9). Per-request timeout defaults to 10 s, overridable via `IAM_CATALOG_TIMEOUT`.

### 3.3 Shared library integration

#### 3.3.1 `platform-gincommon/v2` v2.8.0

Runs `gincommon.ObservabilityMiddlewares(cfg)` (panic recovery, request ID, tracing, correlation, metrics, logging, 30 s request deadline) on every route; `HandleMethodNotAllowed` is on. The `/api/v1/internal/*` group adds this service's `internalServiceRequired` and `readOnlyCallers`; tenant and operator routes add `gincommon.ProtectedMiddlewares`, then `tenantIDGate` and `tenantAdminRequired` / `operatorRequired` (§5.1). Also used: `gincommon.Config` (`ServiceName = "commercial-entitlements"`, `Domain = "commercial"`, resolved `Environment`, `BuildVersion`), `InitTracingWithConfig`, `MetricsRegisterer`, `MetricsHandler` (port 9090, `observability` namespace only), `NewCounterVec`/`NewCounter`/`NewGauge`/`NewHistogramVec` (§11.2), `AbortWithProblem` and `pkg/problem` (RFC 9457 errors, §17), `Shutdown`. No gRPC server — Gin HTTP only.

#### 3.3.2 `platform-pgcommon/v2` v2.1.0

`NewPool` + `ConfigFromEnv`, `PGBouncerMode` env-driven, `GUCProvider = postgres.TenantGUCProvider` (binds `app.tenant_id` **transaction-locally** — `set_config(…, is_local => true)` on every checkout, so it can never persist on a pooled backend connection). The tenant comes from `port.WithTenantID`: `tenantIDGate` binds the path tenant on every `/tenants/:id` route, and every service method that takes a tenant binds it, which covers the SQS consumers. A transaction opened before the tenant is known (the platform-events inbox claims the event first) is bound by `TxRunner.RunInTx` and the repositories when they join it (`SELECT set_config('app.tenant_id', $1, true)`). A call with no tenant gets no binding and no tenant-scoped row: an empty result, or a query error where the reused backend's GUC is `''` and the policy's `::uuid` cast fails; it fails closed either way. A joined transaction already bound to one tenant refuses another (EC-1, rev 1.42). Writes in `RunInTx` (or `RunInTxWithRetryOpts` for the override mutation paths that may face `40P01`/`40001`). SQLSTATE helpers: `IsConnectionException`/`IsInsufficientResources`/`IsOperatorIntervention`/`IsSystemError`/`IsPoolClosed` → `503 db_unavailable`; `IsQueryCanceled`/`IsLockNotAvailable` → `503 request_timeout`; `IsDeadlock`/`IsSerializationFailure` → `409 concurrent_update`; `IsUniqueViolation`/`ConstraintName` for unique constraint violations. `Pool.Health` for `/readyz`. `Config.StatementTimeout` / `LockTimeout` (`PG_STATEMENT_TIMEOUT` default 5 s, `PG_LOCK_TIMEOUT` default 2 s). Migration runner: `migrate.Runner` over the direct DSN (bypasses PgBouncer). Slow-query warnings at `PG_SLOW_QUERY_THRESHOLD` (200 ms). Binding is transaction-local in PgBouncer mode (`PG_BOUNCER_MODE=true`, as deployed); in direct mode pgcommon sets it per session on acquire and clears it on the next acquire without an identity. The BYPASSRLS `sysPool` (`SYSTEM_DATABASE_URL`) is used only by `cmd/reconciler` and `cmd/worker` for cross-tenant listings and sweeps; `cmd/server` and `cmd/catalog-refresh` have none.

#### 3.3.3 `platform-events/v2` v2.4.0

Outbox (`outbox.Enqueue`, `outbox.Runner`, `PrunePublished`), inbox (`pkg/inbox Store.Process`/`Prune`), SQS consumer (`eventcfg` env loading, `WithDLQForwarding`, `GlueDecodeCodec`, `DLQPublisher`) and envelope patterns all come from the library. This service is a **producer** on one topic (`entitlement-events`) and a **consumer** on four queues:

- **`billing-entitlements-q`** — `TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated` (source=billing), `TenantQuotaAddOnChanged` (reason purchase|refund); may be Glue-framed (B-1)
- **`tenant-entitlements-q`** — `TenantIdentityProvisioned`, `TenantSubscriptionUpdated`, `TenantSuspended`, `TenantReactivated` (source=operator), `TrialExpired`, `TenantMembershipsPurged`, `TenantConverted`, `TenantOffboarded`
- **`catalog-entitlements-q`** — `PlanCatalogChanged`
- **`membership-entitlements-q`** — `TenantMembershipsPurged`; `TenantStateChanged` — recompute when cause is `TrialReactivated` (E-3), a Billing subscription cause (`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue`; B-3), or plan/status changed — published by iam-org-membership via transactional outbox after DB commit, so an I-17 read on receipt is safe (EVT-10)

All queues follow the `<topic-short>-<consumer>-q` naming convention (HLD §9.1). DLQs are `<queue>-dlq` with `maxReceiveCount=5`; the consumer forwards to the DLQ at receive 4. Idempotency via `processed_events` through `pkg/inbox`. The service does **not** self-consume — produce/consume sets are disjoint.

The outbox publisher uses `events.WithCodec(ValidatingCodec(GlueCodec))` for `entitlement-events`. Glue schema version resolved once at startup by definition (`glue:GetSchemaByDefinition`) from `GLUE_REGISTRY_ENTITLEMENTS_NAME`; an unregistered definition fails startup, and an unset registry name uses plain JSON (dev). When `SNS_TOPIC_ENTITLEMENTS_ARN` is unset (dev), the runner still drains, into `eventbus.NoopPublisher`. The library's `outbox.Runner` is configured by `eventcfg.LoadOutbox()`: `OUTBOX_POLL_INTERVAL` (library default 5 s; Helm `500ms`), `OUTBOX_BATCH_SIZE` (50), `OUTBOX_MAX_ATTEMPTS` (5); a row that exhausts its attempts moves to `outbox_dead_letters`.

### 3.4 Key invariants

| # | Invariant |
|---|---|
| ENT-INV-1 | **Re-read, don't trust.** Every inbound consumer event is an invalidation trigger; the service always calls Core I-17 to get the current tenant state. It discards the result if its `record_version` is older than the last version applied to the snapshot (§7.4). |
| ENT-INV-2 | **Overrides are the only authoritative data.** `entitlement_overrides` is this service's sole system of record. All other data (`entitlement_snapshots`, `plan_catalog_cache`) is derived or cached and rebuildable. |
| ENT-INV-3 | **Fail closed for a never-cached tenant.** A caller that has never received a limit for a tenant and cannot reach this service must refuse the gated operation with `503`, never default to an unlimited or Starter value. |
| ENT-INV-4 | **`api_rate_limit_rps` is never null** — always a finite positive integer. `NULL` from the catalog or an override is a schema error (enforced by both table constraints). |
| ENT-INV-5 | **No residency stored.** `tenants.residency_mode` is Core's data. If needed it is read from I-17 at compute time only; this service never writes or caches it as source of truth (CD-37). |
| ENT-INV-6 | **A recompute that changes nothing writes nothing.** If the newly computed effective set equals the stored snapshot (state, plan, flags, model tier, limits), no snapshot write, no `version` bump and no `TenantEntitlementsChanged`. This makes every fan-out activity safe to retry and every duplicate trigger harmless (ENT-D1, §8.6) |
| ENT-INV-7 | **Trial incentives never carry into the paid subscription.** On `TenantConverted`, trial-scoped data (`tenant_trial_assignments`, `trial_entitlement_overrides`) is deleted and only subscription-scoped `entitlement_overrides` remain. A trial benefit that must persist is re-created by an operator as a commercial override (ENT-O1, `scope` subscription) before or during conversion; this service never copies one into the other (ENT-D7) |
| ENT-INV-8 | **One writer for the token ceiling (ENT-D13, UM-OQ-1).** Only this service writes `quota:tenant:{id}:llm_token_quota_monthly`. An absent key means a fault, never unlimited: unlimited is the explicit sentinel (ENT-D13c), and `DEL` happens only when the tenant is gone (F1). The value is always `V + S` for the open period (ENT-D13a). |

---

## 4. Data Model

### 4.0 Entity-relationship overview

`entitlement_overrides` is the root operator-entered entity — it is the system-of-record for per-tenant numeric limit customisations for custom deals, and every other tenant-scoped table references the same `tenant_id`. `entitlement_snapshots` is the **computed effective set** per tenant (one row, rebuildable); it derives its value from `entitlement_overrides`, the plan definition (Valkey `ent:plans:{code}`, else Catalog CAT-I2), `tenant_trial_assignments`, `trial_entitlement_overrides`, and `quota_addons` at recompute time. `plan_catalog_cache` is a **global table** (one JSON row per plan code, no `tenant_id`, no RLS) in which the `catalog-refresh` job records the plan definition it last applied; it is not on any read path and never a source of truth. `tenant_trial_assignments` holds the operator-set trial profile (0–1 row per tenant, absent = `trial_specific` default); `trial_entitlement_overrides` holds per-key numeric overrides for the `custom` profile only. `quota_addons` accumulates purchased token packs (many per tenant, drawn FIFO by `expires_at` then `created_at`); `quota_addon_drawdown_requests` records each ENT-I3 request from Usage & Metering and `quota_addon_drawdowns` the per-pack ledger. `entitlement_override_history` is an append-only audit trail written in the same transaction as every override mutation. `pending_audit_entries`, `outbox_events` and `outbox_dead_letters` are platform-library infrastructure tables committed atomically with their triggering business write; `processed_events` is the global consumer-idempotency ledger (not tenant-scoped, no FK relationships). Attributes below follow the migrations (§4.2, §4.4).

```mermaid
erDiagram
    ENTITLEMENT_OVERRIDES ||--o{ ENTITLEMENT_OVERRIDE_HISTORY : "append on set/remove/expire"
    ENTITLEMENT_OVERRIDES ||--o| ENTITLEMENT_SNAPSHOTS : "subscription overrides shape"
    TENANT_TRIAL_ASSIGNMENTS ||--o| ENTITLEMENT_SNAPSHOTS : "trial profile shapes"
    TRIAL_ENTITLEMENT_OVERRIDES ||--o| ENTITLEMENT_SNAPSHOTS : "custom trial limits shape"
    QUOTA_ADDONS ||--o{ QUOTA_ADDON_DRAWDOWNS : "per-pack ledger rows"
    QUOTA_ADDONS ||--o{ QUOTA_ADDON_REFUNDS : "Billing refunds (ENT-D16)"
    QUOTA_ADDON_DRAWDOWN_REQUESTS ||--o{ QUOTA_ADDON_DRAWDOWNS : "packs drawn by the request"
    QUOTA_ADDON_DRAWDOWN_REQUESTS ||--o| QUOTA_ADDON_SHORTFALLS : "uncovered amount (ENT-D9; no DB FK)"
    QUOTA_ADDONS ||--o| ENTITLEMENT_SNAPSHOTS : "addon_balance on llm_token_quota_monthly"
    %% plan_catalog_cache records the last applied plan definition; no FK, not read by the recompute.
    %% outbox_events and pending_audit_entries are written in the same tx as the triggering business write; no FK.
    %% processed_events is a global consumer-idempotency ledger — not tenant-scoped, no FK relationships.

    ENTITLEMENT_OVERRIDES {
        uuid tenant_id PK "composite PK (tenant_id, limit_key)"
        text limit_key PK "validated by domain.LimitKey: llm_token_quota_monthly|api_request_budget_monthly|api_rate_limit_rps|workflow_template_limit|concurrent_tender_limit"
        bigint value "NULL = explicit unlimited; forbidden for api_rate_limit_rps (chk_rps_never_null)"
        text reason "non-empty (chk_override_reason_nonempty)"
        uuid set_by "operator principal UUID"
        timestamptz expires_at "NULL = no expiry; enforced by override-expiry reconciler job"
        bigint record_version "optimistic locking; incremented by touch_row() trigger"
        timestamptz created_at
        timestamptz updated_at
    }

    ENTITLEMENT_OVERRIDE_HISTORY {
        bigint id PK "bigserial"
        uuid tenant_id "NOT NULL"
        text limit_key "NOT NULL"
        bigint old_value "NULL = unlimited or none"
        bigint new_value "NULL = unlimited or removed"
        override_action action "ENUM: set|removed|expired"
        text reason "default ''"
        uuid actor_id "operator principal UUID (the override's set_by for expiry and purge)"
        timestamptz created_at
    }

    ENTITLEMENT_SNAPSHOTS {
        uuid tenant_id PK
        bigint version "CHECK > 0; monotonically increasing"
        bigint source_record_version "I-17 record_version at last recompute; staleness guard (ENT-INV-1)"
        text plan "current plan code"
        entitlement_state state "ENUM; derived from the I-17 status (§8.5)"
        jsonb feature_flags "array; merged effective set: planDefaults(plan) ∪ tenants.feature_flags"
        text custom_branding "plan branding level (none|logo); NULL before 000014"
        text model_tier "basic|standard|premium; from the plan"
        jsonb limits "five-key object (§4.6)"
        text trial_profile "NULL when not in trial"
        effective_set_cause cause "ENUM (§4.1)"
        timestamptz computed_at
    }

    PLAN_CATALOG_CACHE {
        text plan_code PK "global table — no tenant_id, no RLS"
        text display_name
        bigint record_version "Catalog record_version of the applied definition"
        jsonb definition "whole domain.Plan, trial_profiles included"
        timestamptz cached_at
    }

    TENANT_TRIAL_ASSIGNMENTS {
        uuid tenant_id PK "0–1 row per tenant; absent = trial_specific default"
        text plan_code
        trial_profile profile "ENUM: trial_specific|reduced_plan|full_plan|custom"
        timestamptz starts_at
        timestamptz ends_at
        uuid set_by "operator principal UUID"
        bigint record_version "incremented by touch_row()"
        timestamptz created_at
        timestamptz updated_at
    }

    TRIAL_ENTITLEMENT_OVERRIDES {
        uuid tenant_id PK "composite PK (tenant_id, limit_key); active only when profile = custom"
        text limit_key PK "same keys as entitlement_overrides"
        bigint value "NULL = unlimited; forbidden for api_rate_limit_rps"
        uuid set_by "operator principal UUID"
        timestamptz created_at
        timestamptz updated_at
    }

    QUOTA_ADDONS {
        uuid id PK
        uuid tenant_id "NOT NULL"
        text limit_key "NOT NULL"
        bigint total_tokens "NOT NULL; CHECK > 0; immutable (ENT-D16)"
        bigint remaining_tokens "NOT NULL; CHECK >= 0 AND <= total_tokens"
        uuid granted_by "operator UUID or uuid.Nil for billing purchases"
        text reason "billing_purchase, or the operator's reason"
        text billing_ref "NULL for operator grants; Billing purchase ID (uq_quota_addons_billing_ref)"
        quota_addon_status status "ENUM: active|expired|consumed|revoked|refunded|forfeited; default active"
        timestamptz expires_at "NULL = no expiry; purchased_at + 12 months for billing purchases"
        timestamptz expiry_deferred_since "000009 (ENT-D8)"
        int expiry_attempts "000009; CHECK >= 0"
        bigint record_version "incremented by touch_row()"
        timestamptz created_at
        timestamptz updated_at
    }

    QUOTA_ADDON_REFUNDS {
        uuid billing_ref PK "Billing refund_id"
        uuid tenant_id "NOT NULL"
        uuid addon_id FK "NOT NULL"
        uuid purchase_ref "NOT NULL; = quota_addons.billing_ref"
        bigint tokens_removed "NOT NULL; CHECK >= 0"
        timestamptz applied_at
    }

    QUOTA_ADDON_DRAWDOWN_REQUESTS {
        uuid id PK
        uuid tenant_id "NOT NULL; UNIQUE(tenant_id, request_id) WHERE request_id IS NOT NULL"
        text limit_key "NOT NULL"
        timestamptz period_start "NOT NULL; several requests per period (UM-OQ-2)"
        uuid request_id "idempotency key (ENT-INV-3)"
        bigint tokens_requested "NOT NULL; > 0"
        bigint tokens_covered "NOT NULL; drawn from packs"
        bigint shortfall_tokens "NOT NULL; covered + shortfall = requested"
        timestamptz recorded_at
    }

    QUOTA_ADDON_DRAWDOWNS {
        uuid id PK
        uuid addon_id FK "NOT NULL; the pack drawn"
        uuid drawdown_request_id FK "the ENT-I3 request (000010)"
        uuid tenant_id "NOT NULL"
        text limit_key "NOT NULL"
        bigint tokens_consumed "NOT NULL; > 0; drawn from this pack"
        timestamptz period_start "NOT NULL"
        uuid request_id "copied from the request; not unique"
        smallint seq "FIFO position within the request"
        timestamptz recorded_at
    }

    QUOTA_ADDON_SHORTFALLS {
        uuid id PK
        uuid tenant_id "NOT NULL"
        uuid drawdown_id "NOT NULL; the request id (no FK)"
        text limit_key "NOT NULL"
        bigint requested "NOT NULL"
        bigint available "NOT NULL; covered"
        bigint shortfall "NOT NULL; > 0"
        shortfall_status status "open | under_review | resolved"
        shortfall_resolution resolution "set when resolved"
        shortfall_disposition_owner disposition_owner "derived from resolution"
        uuid disposition_by "operator, or …00c1 when auto-accepted"
        text disposition_ref "required for linked resolutions"
        text reason
        boolean auto_accepted
        boolean escalated
        bigint record_version "ENT-O7 If-Match"
        timestamptz created_at
        timestamptz updated_at
        timestamptz resolved_at
    }

    PENDING_AUDIT_ENTRIES {
        uuid id PK "platform-audit auditoutbox; no RLS"
        uuid tenant_id "NOT NULL; entry tenant"
        text idempotency_key "UNIQUE; AL-5 Idempotency-Key"
        jsonb entry "AL-5 body"
        text status "pending|failed|disposed"
        int attempts "NOT NULL"
        timestamptz next_attempt_at
        timestamptz created_at
    }

    OUTBOX_EVENTS {
        uuid id PK "platform-events outbox; no RLS"
        text event_type "NOT NULL"
        jsonb payload "NOT NULL"
        text tenant_id "NOT NULL; default ''"
        int attempts "NOT NULL"
        timestamptz scheduled_at
        timestamptz published_at "NULL = not yet published"
        timestamptz created_at
    }

    PROCESSED_EVENTS {
        text consumer PK "composite PK (consumer, event_id); global consumer-idempotency ledger — not tenant-scoped, no FK"
        text event_id PK
        text event_type "default ''"
        timestamptz processed_at "8-day retention"
    }
```

**Uniqueness constraints in the ERD.** Mermaid `erDiagram` has no native composite/partial-unique notation, so each entity's domain uniqueness key is annotated in the comment of its leading column above. Key composite PKs: `ENTITLEMENT_OVERRIDES` and `TRIAL_ENTITLEMENT_OVERRIDES` are keyed on `(tenant_id, limit_key)`; `QUOTA_ADDON_DRAWDOWN_REQUESTS` enforces `UNIQUE (tenant_id, request_id)` for idempotent ENT-I3 writes (several per period, UM-OQ-2); `PROCESSED_EVENTS` uses `(consumer, event_id)` for per-consumer deduplication. `TENANT_TRIAL_ASSIGNMENTS` and `ENTITLEMENT_SNAPSHOTS` have a single `tenant_id` PK — at most one row per tenant. `PLAN_CATALOG_CACHE` has no `tenant_id` and no RLS; `PENDING_AUDIT_ENTRIES`, `OUTBOX_EVENTS` and `PROCESSED_EVENTS` are likewise global infrastructure tables.

---

### 4.1 Extensions and enums

`limit_key` columns are `TEXT`; the allowed keys (`llm_token_quota_monthly`, `api_request_budget_monthly`, `api_rate_limit_rps`, `workflow_template_limit`, `concurrent_tender_limit`) are validated in `domain.LimitKey`, not by a Postgres enum. The enums below are those of the migrations (§4.4).

```sql
CREATE TYPE entitlement_state AS ENUM ('active', 'trial', 'grace_period', 'suspended', 'offboarded', 'provisioning');

-- entitlement_snapshots.cause
CREATE TYPE effective_set_cause AS ENUM ('plan_change', 'override_change', 'addon_change', 'trial_change',
  'catalog_refresh', 'billing_event', 'manual_recompute', 'tenant_lifecycle', 'shortfall_resolution');

CREATE TYPE override_action AS ENUM ('set', 'removed', 'expired');

-- CD-6 / CD-51: trial profile that applies while tenants.status = 'trial'.
-- 'full_plan' uses the plan row directly (no trial-specific numbers); no row is stored.
-- 'custom' uses Trial-Specific as the base, with trial_entitlement_overrides on top.
CREATE TYPE trial_profile AS ENUM ('trial_specific', 'reduced_plan', 'full_plan', 'custom');

-- CD-55: lifecycle status of a token add-on pack.
-- 'consumed' = all tokens drawn; 'revoked' = operator-removed before any drawdown.
CREATE TYPE quota_addon_status AS ENUM ('active', 'consumed', 'expired', 'revoked');
-- 000006 (ENT-D16): ALTER TYPE quota_addon_status ADD VALUE 'refunded';
-- 000007 (E-9):     ALTER TYPE quota_addon_status ADD VALUE 'forfeited';

-- ENT-D11 (000011 replaces 000001's approve/reject model):
CREATE TYPE shortfall_status AS ENUM ('open', 'under_review', 'resolved');
CREATE TYPE shortfall_resolution AS ENUM ('accepted_loss', 'entitlement_correction', 'metering_correction', 'billing_escalation');
CREATE TYPE shortfall_disposition_owner AS ENUM ('commercial', 'entitlements', 'usage_metering');
```

### 4.2 Tables

#### `entitlement_overrides`

System of record for operator-set numeric limit overrides for custom deals. No plan default is ever stored here — this table holds deviations from the plan baseline only (CD-2, PLAN-6 of the Catalog LLD).

```sql
-- 000001
CREATE TABLE entitlement_overrides (
  tenant_id      uuid        NOT NULL,
  limit_key      text        NOT NULL,                -- domain.LimitKey
  value          bigint,                              -- NULL = explicit unlimited; forbidden for api_rate_limit_rps
  reason         text        NOT NULL,
  set_by         uuid        NOT NULL,                -- operator principal UUID
  expires_at     timestamptz,                         -- NULL = no expiry
  record_version bigint      NOT NULL DEFAULT 1,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, limit_key),
  CONSTRAINT chk_override_value_positive          CHECK (value IS NULL OR value > 0),
  CONSTRAINT chk_rps_never_null                   CHECK (limit_key <> 'api_rate_limit_rps' OR value IS NOT NULL),
  CONSTRAINT chk_override_record_version_positive CHECK (record_version > 0),
  CONSTRAINT chk_override_reason_nonempty         CHECK (reason <> '')
);

CREATE INDEX idx_entitlement_overrides_expires
  ON entitlement_overrides (expires_at)
  WHERE expires_at IS NOT NULL;

CREATE TRIGGER entitlement_overrides_touch
  BEFORE UPDATE ON entitlement_overrides
  FOR EACH ROW EXECUTE FUNCTION touch_row();

ALTER TABLE entitlement_overrides ENABLE ROW LEVEL SECURITY;
ALTER TABLE entitlement_overrides FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_overrides ON entitlement_overrides
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
```

**Notes:**

- Composite `PRIMARY KEY (tenant_id, limit_key)` — exactly one override per tenant per limit key; a second `PUT` for the same key upserts (not inserts).
- `value: NULL` means explicit unlimited for all keys except `api_rate_limit_rps`, which is guarded by `chk_rps_never_null`.
- `expires_at` is enforced asynchronously by the `override-expiry` reconciler job (`cmd/reconciler --job=override-expiry`, hourly); on expiry the row is deleted, history is written with `action='expired'`, and `TenantEntitlementsChanged` is emitted.
- `idx_entitlement_overrides_expires` is a partial index on `expires_at IS NOT NULL` — the expiry scan is O(expiring rows), not O(all overrides).
- RLS enforced via `app.tenant_id` GUC (§4.3). Cross-tenant reads return zero rows.

**`entitlement_overrides` invariants:**

| # | Invariant |
|---|---|
| EO-1 | Composite PK `(tenant_id, limit_key)` — at most one active override per tenant per limit key. A `PUT` upserts; there is no separate create vs. update path. |
| EO-2 | `value: NULL` = explicit unlimited for all keys except `api_rate_limit_rps`, which is never null (`chk_rps_never_null`). `value > 0` when not null (`chk_override_value_positive`). |
| EO-3 | Every mutation (upsert or delete) writes `entitlement_override_history` and `pending_audit_entries` **in the same `RunInTx`** — no mutation without an audit trail and no mutation without an AL-5 buffer row. |
| EO-4 | `record_version` is owned by the `touch_row()` trigger — the application never sets it. Optimistic locking reads it in the `WHERE` clause only. |
| EO-5 | `expires_at` in the past is rejected with `400 expires_at_in_past` on write. Past-expiry enforcement is the CronJob's responsibility, not the write path's. |
| EO-6 | RLS (`tenant_isolation_overrides` policy, `app.tenant_id` GUC) ensures a request with a wrong or absent GUC returns zero rows and permits no writes. `test/postgres/rls_test.go` verifies that the app role (`commercial_entitlements_app`) sees no other tenant's rows. |

#### `entitlement_override_history`

Append-only audit trail of every override mutation. Never modified after insert.

```sql
-- 000001
CREATE TABLE entitlement_override_history (
  id          bigserial       PRIMARY KEY,
  tenant_id   uuid            NOT NULL,
  limit_key   text            NOT NULL,
  old_value   bigint,
  new_value   bigint,
  action      override_action NOT NULL,
  reason      text            NOT NULL DEFAULT '',
  actor_id    uuid            NOT NULL,
  created_at  timestamptz     NOT NULL DEFAULT now()
);

CREATE INDEX idx_override_history_tenant_key
  ON entitlement_override_history (tenant_id, limit_key, created_at DESC);

ALTER TABLE entitlement_override_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE entitlement_override_history FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_override_history ON entitlement_override_history
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
-- app role: SELECT, INSERT (and the sequence's USAGE, SELECT) only (000004).
```

**Notes:**

- Append-only — rows are never updated after insert. The only write path is `INSERT` triggered by an override mutation.
- `actor_id` records the operator principal UUID for AL-5 audit linkage; expiry and purge rows carry the override's `set_by`.
- **Retained after offboarding (B-2, approved):** not deleted on `TenantOffboarded` or `TenantMembershipsPurged`. It stays as an immutable audit record for finance, compliance, legal and operational investigations, under the platform's standard audit-retention policy, and may be archived after offboarding. It is deleted only if Legal determines that a specific regulatory requirement mandates erasure.

**`entitlement_override_history` invariants:**

| # | Invariant |
|---|---|
| EOH-1 | Append-only — no `UPDATE` or `DELETE` path exists in the application. The table is a durable audit trail. |
| EOH-2 | Written in the same `RunInTx` as the corresponding `entitlement_overrides` mutation — no mutation without a history row; no history row without its mutation. |
| EOH-3 | **Retained through tenant purge (B-2).** Neither `TenantOffboarded` nor `TenantMembershipsPurged` deletes it; retention follows the platform's standard audit-retention policy (§15.1), with archiving allowed after offboarding. Erasure only on a Legal determination that regulation requires it. |

#### `entitlement_snapshots`

Last computed effective set per tenant. A cache of a computation — rebuildable from `entitlement_overrides` + CAT-I2 + I-17. Not a source of truth.

```sql
-- 000001
CREATE TABLE entitlement_snapshots (
  tenant_id             uuid                PRIMARY KEY,
  version               bigint              NOT NULL DEFAULT 1,
  source_record_version bigint              NOT NULL DEFAULT 0,   -- Core I-17 record_version last applied
  plan                  text                NOT NULL,
  state                 entitlement_state   NOT NULL DEFAULT 'active',
  feature_flags         jsonb               NOT NULL DEFAULT '[]', -- JSON array of flag names
  custom_branding       text,                                      -- plan branding level, Catalog's enum (none|logo); NULL = written before 000014 (C-COM-6)
  model_tier            text                NOT NULL DEFAULT '',
  limits                jsonb               NOT NULL DEFAULT '{}', -- §4.6
  trial_profile         text,                                     -- NULL when not in trial
  cause                 effective_set_cause NOT NULL DEFAULT 'manual_recompute',
  computed_at           timestamptz         NOT NULL DEFAULT now(),
  CONSTRAINT entitlement_snapshots_version_positive CHECK (version > 0)
);

CREATE INDEX idx_snapshots_plan ON entitlement_snapshots (plan, tenant_id);  -- tenants by plan, keyset (catalog-refresh, ENT-D1)

ALTER TABLE entitlement_snapshots ENABLE ROW LEVEL SECURITY;
ALTER TABLE entitlement_snapshots FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_snapshots ON entitlement_snapshots
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
-- app role: SELECT, INSERT, UPDATE (000004); DELETE (000012, ForgetTenant).
```

**Notes:**

- One row per tenant — `PRIMARY KEY (tenant_id)`. Rebuildable from `entitlement_overrides` + CAT-I2 + I-17; this is a computed cache, not a source of truth.
- `source_record_version` is the Core I-17 `record_version` at last recompute. A recompute whose I-17 answer carries a lower `record_version` than `source_record_version` is discarded as stale (ENT-INV-1): the snapshot upsert's guard compares Core I-17's `record_version`, never a field of the consumer event.
- The snapshot upsert uses `ON CONFLICT (tenant_id) DO UPDATE … WHERE entitlement_snapshots.version < EXCLUDED.version` — a lower-version compute can never overwrite a higher-version one (§9.2).
- `outbox_events` for `TenantEntitlementsChanged` is written in the **same transaction** as the snapshot upsert.

**`entitlement_snapshots` invariants:**

| # | Invariant |
|---|---|
| ES-1 | One row per tenant — rebuildable at any time from `entitlement_overrides` + the plan (CAT-I2) + Core I-17. Never the authoritative data source for the values it holds. |
| ES-2 | `version` is monotonically increasing and never decreases. The `ON CONFLICT … WHERE version < EXCLUDED.version` guard prevents backward time travel from a concurrent stale recompute (§9.2). |
| ES-3 | `source_record_version` is the staleness guard (ENT-INV-1): a recompute triggered by an event whose I-17 `record_version` is lower than the stored value is discarded without touching the snapshot. |
| ES-4 | Snapshot upsert and `outbox_events` insert for `TenantEntitlementsChanged` are in the same `RunInTx` — no snapshot change without its event; no event without its snapshot change. |
| ES-5 | Deleted on `TenantOffboarded` and `TenantMembershipsPurged`. No `TenantEntitlementsChanged` is emitted after deletion. |

#### `plan_catalog_cache`

The plan definitions the `catalog-refresh` reconciler job has **last applied** to every tenant on each plan: one row per plan holding the whole `domain.Plan` (trial profiles included) as JSON. Global table — no RLS, no `tenant_id`. The job compares Catalog's current definitions against it to find changed plans, and writes a plan's row only after every recompute for that plan succeeds. It is not on any read path: ENT-I1, ENT-I2 and the recompute read plans from Valkey `ent:plans:{code}`, else Catalog (CAT-I2a). The earlier design (a per-column read-through mirror of CAT-I2 with a `record_versions` map and a 600 s TTL backstop, serving a whole-catalogue ENT-I2) was dropped in rev 1.51.

```sql
-- 000001
CREATE TABLE plan_catalog_cache (
  plan_code      text        PRIMARY KEY,
  display_name   text        NOT NULL DEFAULT '',
  record_version bigint      NOT NULL DEFAULT 0,      -- Catalog record_version of the applied definition
  definition     jsonb       NOT NULL DEFAULT '{}',   -- domain.Plan, trial_profiles included
  cached_at      timestamptz NOT NULL DEFAULT now()
);
-- No RLS. app role: SELECT, INSERT, UPDATE, DELETE (000004).
```

**Naming note (CD-16b):** the Catalog table column is `tender_limit`; this service maps it to `concurrent_tender_limit` in its domain model at read time. The Catalog LLD confirms: "The catalog column name is `tender_limit` (shipped; renaming would break CAT-I2 consumers)." The Entitlements API surface and all override keys use `concurrent_tender_limit`.

**Notes:**

- Global table — no `tenant_id`, no RLS.
- Not a source of truth — the Catalog Service's `plans` table is authoritative. Losing the table only makes the next `catalog-refresh` run treat every plan as changed and recompute its tenants (no-ops under ENT-INV-6).
- Written by the `catalog-refresh` job (and by the standalone `cmd/catalog-refresh`, which bootstraps an empty table). `PlanCatalogChanged` does not write it. `GET /api/v1/operator/plans` lists its plan codes.

**`plan_catalog_cache` invariants:**

| # | Invariant |
|---|---|
| PCC-1 | Global table — not tenant-scoped, no RLS. `plan_catalog_cache` is explicitly excluded from the per-tenant RLS policy set (§4.3). |
| PCC-2 | A plan's row is written only after every tenant on the plan was recomputed with that definition; a run with any failure leaves it unchanged, so the next run retries (ENT-RISK-4). |
| PCC-3 | Never read to serve a request or compute an effective set. ENT-I1 serves from `entitlement_snapshots`; ENT-I2 and the recompute read Valkey `ent:plans:{code}`, else Catalog. |
| PCC-4 | `trial_profiles` `NULL` value = inherit the plan's value. This is **different** from `plans.*_limit NULL` = unlimited — a `NULL` trial profile value means "fall back to the plan default," not "grant unlimited." |

#### `tenant_trial_assignments` (CD-6 / CD-51)

Operator-assigned trial profile per tenant. One row at most per tenant; absent = `trial_specific` (the default). Deleted on conversion (`TenantConverted`) or purge. No plan-default profile is stored here — an absence means Trial-Specific.

```sql
-- 000001
CREATE TABLE tenant_trial_assignments (
  tenant_id      uuid          PRIMARY KEY,
  plan_code      text          NOT NULL,
  profile        trial_profile NOT NULL,
  starts_at      timestamptz   NOT NULL,
  ends_at        timestamptz   NOT NULL,
  set_by         uuid          NOT NULL,          -- operator principal UUID
  record_version bigint        NOT NULL DEFAULT 1,
  created_at     timestamptz   NOT NULL DEFAULT now(),
  updated_at     timestamptz   NOT NULL DEFAULT now()
);

CREATE TRIGGER tenant_trial_assignments_touch
  BEFORE UPDATE ON tenant_trial_assignments
  FOR EACH ROW EXECUTE FUNCTION touch_row();

ALTER TABLE tenant_trial_assignments ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_trial_assignments FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_trial_assignments ON tenant_trial_assignments
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
```

The ENT-O3 `reason` is not stored in this table; it is carried in the AL-5 `config.trial_assignment.set` metadata (E-8).

**Notes:**

- 0–1 row per tenant. Absence means the tenant is on the `trial_specific` default profile — no row is written for the default.
- Deleted on `TenantConverted` **and** `TenantMembershipsPurged` in the same transaction.
- Only an operator can write this table (ENT-O3); no consumer event writes it.

**`tenant_trial_assignments` invariants:**

| # | Invariant |
|---|---|
| TTA-1 | 0–1 row per tenant (`PRIMARY KEY (tenant_id)`). Absence = `trial_specific` default. No row is written to represent the default profile. |
| TTA-2 | Deleted on `TenantConverted` **and** `trial_entitlement_overrides` rows for the same tenant are also deleted in the same transaction (ENT-D7, resolved). Subscription-scoped `entitlement_overrides` are not touched. |
| TTA-3 | Only active while `tenants.status = 'trial'` — the value is read by the snapshot recompute but its existence is ignored for non-trial tenants. |
| TTA-4 | `custom` profile is the only profile that unlocks `trial_entitlement_overrides`. All other profiles use Catalog-sourced limits from the plan's `trial_profiles` (CAT-I2). |

#### `trial_entitlement_overrides` (CD-6 — `custom` profile only)

Trial-scoped numeric limit overrides. Active only while `tenants.status = 'trial'` and the tenant's profile is `custom`. They are layered on top of the Trial-Specific profile values from the Catalog. At conversion all trial-scoped overrides are ignored; subscription-scoped `entitlement_overrides` take effect instead. Same value constraints as `entitlement_overrides`, but no `reason`, `expires_at` or `record_version` (the ENT-O4 `reason` goes only to the AL-5 entry).

```sql
-- 000001
CREATE TABLE trial_entitlement_overrides (
  tenant_id  uuid        NOT NULL,
  limit_key  text        NOT NULL,
  value      bigint,                 -- NULL = explicit unlimited; forbidden for api_rate_limit_rps
  set_by     uuid        NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, limit_key),
  CONSTRAINT chk_trial_override_value_positive CHECK (value IS NULL OR value > 0),
  CONSTRAINT chk_trial_rps_never_null          CHECK (limit_key <> 'api_rate_limit_rps' OR value IS NOT NULL)
);

CREATE TRIGGER trial_entitlement_overrides_touch
  BEFORE UPDATE ON trial_entitlement_overrides
  FOR EACH ROW EXECUTE FUNCTION touch_row();

ALTER TABLE trial_entitlement_overrides ENABLE ROW LEVEL SECURITY;
ALTER TABLE trial_entitlement_overrides FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_trial_overrides ON trial_entitlement_overrides
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
```

**Notes:**

- Same value guards as `entitlement_overrides` (`chk_trial_override_value_positive`, `chk_trial_rps_never_null`); no expiry and no optimistic lock (no `record_version`).
- Active only while `tenants.status = 'trial'` **and** the tenant's `tenant_trial_assignments.profile = 'custom'`. For all other profiles this table is never read.
- Layered on top of the Trial-Specific base values from the plan's `trial_profiles` (CAT-I2).

**`trial_entitlement_overrides` invariants:**

| # | Invariant |
|---|---|
| TEO-1 | Active only when both conditions hold: `tenants.status = 'trial'` AND `tenant_trial_assignments.profile = 'custom'`. For any other profile the table is ignored during recompute. |
| TEO-2 | Deleted on `TenantConverted` in the same transaction as `tenant_trial_assignments` (ENT-D7, resolved; approved pending Product confirmation). Deleted on `TenantMembershipsPurged`. A trial override is never converted into a commercial override automatically. |
| TEO-3 | Same value constraints as `entitlement_overrides`: `value IS NULL OR value > 0`; `api_rate_limit_rps` never null. |

#### `quota_addons` (CD-55)

One row per purchased token add-on pack per tenant. The balance a tenant holds that is added on top of the plan or operator-override value for `llm_token_quota_monthly`. Packs are drawn down FIFO (soonest-expiring first, then by `created_at`). Forfeited (status `forfeited`, balance 0) on `TenantMembershipsPurged`; the rows are kept because `quota_addon_drawdowns` and `quota_addon_refunds` reference them `ON DELETE RESTRICT` (E-9).

```sql
-- 000001 (billing_ref and its unique index are in 000001; 000002 repeats them IF NOT EXISTS)
CREATE TABLE quota_addons (
  id               uuid               PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id        uuid               NOT NULL,
  limit_key        text               NOT NULL,
  total_tokens     bigint             NOT NULL,   -- original purchased/granted quantity; immutable (ENT-D16)
  remaining_tokens bigint             NOT NULL,
  granted_by       uuid               NOT NULL,   -- operator UUID or uuid.Nil for billing purchases
  reason           text               NOT NULL,   -- 'billing_purchase', or the operator's reason
  billing_ref      text,                          -- NULL for operator grants; Billing purchase ID
  status           quota_addon_status NOT NULL DEFAULT 'active',
  expires_at       timestamptz,                   -- NULL = no expiry; purchased_at + 12 months for billing purchases (AddDate(1,0,0))
  record_version   bigint             NOT NULL DEFAULT 1,
  created_at       timestamptz        NOT NULL DEFAULT now(),
  updated_at       timestamptz        NOT NULL DEFAULT now(),
  CONSTRAINT quota_addons_tokens_positive CHECK (total_tokens > 0),
  CONSTRAINT quota_addons_remaining_valid CHECK (remaining_tokens >= 0 AND remaining_tokens <= total_tokens)
);

-- FIFO drawdown: soonest-expiring first, then insertion order.
CREATE INDEX idx_quota_addons_tenant_active
  ON quota_addons (tenant_id, limit_key, expires_at ASC NULLS LAST, created_at ASC)
  WHERE status = 'active';

CREATE INDEX idx_quota_addons_expires
  ON quota_addons (expires_at)
  WHERE expires_at IS NOT NULL AND status = 'active';

CREATE UNIQUE INDEX uq_quota_addons_billing_ref
  ON quota_addons (billing_ref)
  WHERE billing_ref IS NOT NULL;

CREATE TRIGGER quota_addons_touch
  BEFORE UPDATE ON quota_addons
  FOR EACH ROW EXECUTE FUNCTION touch_row();

ALTER TABLE quota_addons ENABLE ROW LEVEL SECURITY;
ALTER TABLE quota_addons FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_quota_addons ON quota_addons
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);

-- 000009 (ENT-D8): deferred expiry. Both cleared when the pack is expired.
ALTER TABLE quota_addons
  ADD COLUMN expiry_deferred_since timestamptz,          -- first failed pre-expiry settlement; NULL when not deferred
  ADD COLUMN expiry_attempts integer NOT NULL DEFAULT 0
    CONSTRAINT quota_addons_expiry_attempts_nonnegative CHECK (expiry_attempts >= 0);
CREATE INDEX idx_quota_addons_expiry_deferred
  ON quota_addons (expiry_deferred_since)
  WHERE expiry_deferred_since IS NOT NULL;
-- app role: SELECT, INSERT, UPDATE (000003).
```

**Notes:**

- Packs are drawn down FIFO ordered by `expires_at ASC NULLS LAST, created_at ASC` (soonest-expiring first to minimise waste). `idx_quota_addons_tenant_active` partial index (on `status = 'active'`) keeps FIFO scans efficient.
- Pack expiry (12 months via `AddDate(1,0,0)` from `PurchasedAt` in the event) is enforced by the `addon-expiry` reconciler job (`cmd/reconciler --job=addon-expiry`, schedule `30 * * * *`). With `FEATURE_ADDON_EXPIRY_SETTLEMENT` on, Usage & Metering first settles the pack through UM-I2 (deferred on failure, ENT-D8 §8.8); then the pack is marked `expired`, remaining tokens forfeited, and `TenantEntitlementsChanged` emitted.
- Add-on balance survives `cancelled` and `suspended` subscription states (including an expired trial) and survives `TenantConverted` (HLD v0.69 P-5); forfeited on `TenantMembershipsPurged` (E-9).
- **Quantities (ENT-D16).** `total_tokens` is the original purchased or granted quantity and never changes. `remaining_tokens` is the effective, still-usable balance — drawdowns and Billing refunds both reduce it. Refunded amounts live only in `quota_addon_refunds` (the system of record); consumed (drawn) = `total_tokens − remaining_tokens − Σ tokens_removed`. `AddonRepository.Update` never writes `total_tokens`.

**`quota_addons` invariants:**

| # | Invariant |
|---|---|
| QA-1 | FIFO ordering by `expires_at ASC NULLS LAST, created_at ASC` — soonest-expiring active pack is drawn down first to minimise forfeiture. `idx_quota_addons_tenant_active` partial index enforces scan efficiency. |
| QA-2 | `remaining_tokens` is monotonically decreasing after creation — only the drawdown, Billing refund and expiry/forfeiture/revocation paths write to it; no path increases it after the initial insert. `total_tokens` is immutable (ENT-D16). |
| QA-3 | Pack balance survives `cancelled`/`suspended` states (an expired, unconverted trial is `suspended`) and survives conversion (P-5). On `TenantMembershipsPurged`, in the inbox transaction, every `active` pack moves to `status = 'forfeited'` with `remaining_tokens = 0` and one AL-5 `billing.token_addon.revoked` entry (actor `commercial-entitlements`, reason `tenant_purged`, `forfeited_tokens`). This is the forfeiture without refund of CD-55 (offboarding) and HLD v0.69 P-5a (trial expired without converting). Rows are not deleted: the drawdown and refund ledgers reference them `ON DELETE RESTRICT` and are 7-year financial records (E-9). |
| QA-4 | Expiry (12 calendar months via `AddDate(1,0,0)` from the event's `purchased_at`) is enforced by the `addon-expiry` reconciler job (`cmd/reconciler --job=addon-expiry`). With `FEATURE_ADDON_EXPIRY_SETTLEMENT` on, Usage & Metering first settles the pack through UM-I2 (deferred on failure, ENT-D8 §8.8); then the pack is marked `expired`, remaining tokens forfeited, effective set recomputed, and `TenantEntitlementsChanged` emitted. |
| QA-5 | `billing_ref` is the Billing purchase ID for packs created from `TenantQuotaAddOnChanged {reason: "purchase"}`; `NULL` for operator-granted packs. Idempotency is enforced at two layers: (1) `processed_events` inbox (primary); (2) `uq_quota_addons_billing_ref` unique partial index (secondary — in `000001`, repeated `IF NOT EXISTS` by `000002`, BL-OQ-4). A `billing_ref` already held by a different tenant's pack is detected by `INSERT … ON CONFLICT (billing_ref) WHERE billing_ref IS NOT NULL DO NOTHING` (0 rows → `ErrBillingRefAlreadyClaimed`, so the inbox transaction stays usable); the consumer logs at ERROR, increments `commercial_entitlements_billing_ref_conflict_total`, fires `CommercialEntitlementsBillingRefConflict`, and acks (B-8). |
| QA-6 | `status = 'consumed'` when `remaining_tokens` reaches 0 through any combination of drawdowns and refunds in which the refunded quantity is less than `total_tokens`; `status = 'refunded'` only when cumulative refunds equal the original `total_tokens` (`Σ quota_addon_refunds.tokens_removed = total_tokens`, ENT-D16). The status reflects the disposition of the purchased quantity, not which operation removed the last tokens; `status = 'revoked'` when an operator removes an active pack from which nothing was drawn. None of these states is reversible, and none counts toward the effective set (only `active` packs do). |
| QA-7 | **Removability (ENT-O5 `DELETE …/addons/:addonId`, ENT-D16).** A pack is removable only when `status = 'active'` and nothing was drawn: `remaining_tokens + Σ refunds = total_tokens`. Refunded tokens are not use, so an undrawn, partly refunded pack is removable. A non-active pack (including `refunded`) → `400 invalid_action`; a drawn pack → `409 pack_partially_used`. Listings (`GET …/entitlements/addons`) return `refunded_tokens`, `consumed_tokens` and `removable` alongside `total_tokens` and `remaining_tokens`. |

#### `quota_addon_drawdown_requests` and `quota_addon_drawdowns` (CD-55; as built rev 1.35)

ENT-I3 (`POST /api/v1/internal/tenants/:id/entitlements/drawdown`) records each add-on consumption report from Usage & Metering as **one request row plus one ledger row per pack drawn**. Usage & Metering sends **several reports per tenant and period**: a mid-month settlement when a pack expires (UM-I2, ENT-D8), the month close, and late re-closes. Each carries its own deterministic `request_id` (UUID v5), which makes it idempotent (ENT-INV-3). There is no per-period uniqueness (UM-OQ-2).

```sql
-- One row per ENT-I3 request (000010).
CREATE TABLE quota_addon_drawdown_requests (
  id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id         uuid        NOT NULL,
  limit_key         text        NOT NULL,
  period_start      timestamptz NOT NULL,       -- as sent by Usage & Metering (month start, or the conversion moment, ENT-D13e)
  request_id        uuid,                       -- idempotency key
  tokens_requested  bigint      NOT NULL,
  tokens_covered    bigint      NOT NULL,       -- drawn from packs
  shortfall_tokens  bigint      NOT NULL,       -- not covered (ENT-D9)
  recorded_at       timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT quota_drawdown_requests_tokens_positive CHECK (tokens_requested > 0),
  CONSTRAINT quota_drawdown_requests_split
    CHECK (tokens_covered >= 0 AND shortfall_tokens >= 0
           AND tokens_covered + shortfall_tokens = tokens_requested)
);
CREATE UNIQUE INDEX uniq_quota_drawdown_requests_request
  ON quota_addon_drawdown_requests (tenant_id, request_id) WHERE request_id IS NOT NULL;
CREATE INDEX idx_quota_drawdown_requests_tenant_key
  ON quota_addon_drawdown_requests (tenant_id, limit_key, recorded_at DESC);
ALTER TABLE quota_addon_drawdown_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE quota_addon_drawdown_requests FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_quota_addon_drawdown_requests ON quota_addon_drawdown_requests
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
-- app role: SELECT, INSERT only.

-- One ledger row per pack drawn (000001; drawdown_request_id and seq 000010).
CREATE TABLE quota_addon_drawdowns (
  id                  uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
  addon_id            uuid        NOT NULL REFERENCES quota_addons(id) ON DELETE RESTRICT,
  tenant_id           uuid        NOT NULL,
  limit_key           text        NOT NULL,
  tokens_consumed     bigint      NOT NULL,
  period_start        timestamptz NOT NULL,
  request_id          uuid,                   -- copied from the request; not unique since 000010
  recorded_at         timestamptz NOT NULL DEFAULT now(),
  drawdown_request_id uuid        REFERENCES quota_addon_drawdown_requests(id) ON DELETE RESTRICT,  -- 000010
  seq                 smallint,                                                                    -- 000010: FIFO position within the request (1, 2, …)
  CONSTRAINT quota_drawdowns_tokens_positive CHECK (tokens_consumed > 0),
  CONSTRAINT quota_drawdowns_request_required
    CHECK (drawdown_request_id IS NOT NULL AND seq IS NOT NULL) NOT VALID          -- 000010
);
CREATE INDEX idx_quota_drawdowns_tenant_key ON quota_addon_drawdowns (tenant_id, limit_key, recorded_at DESC);
CREATE INDEX idx_quota_addon_drawdowns_addon_id ON quota_addon_drawdowns (addon_id);
CREATE INDEX idx_quota_addon_drawdowns_request ON quota_addon_drawdowns (drawdown_request_id);  -- 000010
-- 000010 dropped uniq_quota_drawdowns_request (tenant_id, request_id) from 000001.
ALTER TABLE quota_addon_drawdowns ENABLE ROW LEVEL SECURITY;
ALTER TABLE quota_addon_drawdowns FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_quota_drawdowns ON quota_addon_drawdowns
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
-- app role: SELECT, INSERT only.
```

**Notes:**

- A request fully in shortfall (no active balance) has a request row and **no** ledger rows; its `quota_addon_shortfalls` row references the request (`drawdown_id` = request `id`).
- `SumCoveredInWindow` (the `Sc` of the ENT-D13a ceiling) sums `tokens_covered` of the requests whose `period_start` is in the window.
- Financial records, retained 7 years (§15.1). Neither table is deleted on `TenantOffboarded` or `TenantMembershipsPurged`; the ledger references packs `ON DELETE RESTRICT`.
- `period_start` is stored as sent. It is not required to be the 1st of a month: after a conversion reset, Usage & Metering sends the conversion moment (ENT-D13e).

**Drawdown invariants:**

| # | Invariant |
|---|---|
| QAD-1 | `UNIQUE (tenant_id, request_id)` on `quota_addon_drawdown_requests`: one request per idempotency key. A replay (same `request_id`) returns the recorded request without drawing again (ENT-INV-3). **Several requests per tenant and period are allowed** (UM-OQ-2) |
| QAD-2 | Written by ENT-I3 only (Usage & Metering). No operator or event consumer path writes either table |
| QAD-3 | Financial records, retained 7 years for compliance (§15.1). Never deleted, including on `TenantMembershipsPurged` |
| QAD-4 | For each request, Σ ledger `tokens_consumed` = `tokens_covered`, and `tokens_covered + shortfall_tokens = tokens_requested` (CHECK on the request row). When `shortfall_tokens > 0`, a `quota_addon_shortfalls` row referencing the request is written in the same transaction (QAS-1); the uncovered amount is never discarded (ENT-D9) |

#### `quota_addon_refunds` (F-3, BL-OQ-20 W-5)

Append-only ledger of applied Billing add-on refunds; one row per Billing `refund_id`. Makes `TenantQuotaAddOnChanged{reason: refund}` idempotent on its business key, independent of the `processed_events` TTL. Migration `000005_quota_addon_refunds`.

```sql
-- 000005
CREATE TABLE quota_addon_refunds (
  billing_ref    uuid        PRIMARY KEY,               -- Billing refund_id; one per refund, never reused
  tenant_id      uuid        NOT NULL,
  addon_id       uuid        NOT NULL REFERENCES quota_addons(id) ON DELETE RESTRICT,
  purchase_ref   uuid        NOT NULL,                  -- Billing purchase_id (= quota_addons.billing_ref)
  tokens_removed bigint      NOT NULL,                  -- actual reduction; 0 when nothing was unused
  applied_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT quota_addon_refunds_tokens_nonnegative CHECK (tokens_removed >= 0)
);
CREATE INDEX idx_quota_addon_refunds_addon ON quota_addon_refunds (addon_id);
ALTER TABLE quota_addon_refunds ENABLE ROW LEVEL SECURITY;
ALTER TABLE quota_addon_refunds FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_quota_addon_refunds ON quota_addon_refunds
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
-- app role: SELECT, INSERT only.
```

**Notes:**

- `billing_ref` is globally unique (PK), so a claim fails for any tenant; under RLS the caller sees only its own rows. A failed claim the caller can't see therefore means another tenant holds that `refund_id` → `ErrBillingRefAlreadyClaimed` (counted, alerted, acked). A row of the same tenant with a different `purchase_ref` means Billing reused the `refund_id` → same error with `conflict=refund_ref_other_purchase`; not treated as a replay.
- `tokens_removed` is the real reduction, including `0` when no tokens were unused, so a later delivery still finds the row and changes nothing.
- **System of record for refunded amounts (ENT-D16).** `quota_addons.total_tokens` is never reduced; a pack's refunded quantity is `Σ tokens_removed` for its `addon_id`. It drives the `refunded` status, removability and the `refunded_tokens` / `consumed_tokens` listing fields.
- No `record_version` (append-only; never updated).

#### `quota_addon_shortfalls` (CD-55, ENT-D9)

Reconciliation record for a period whose reported add-on consumption exceeded the tenant's available add-on balance. Written by ENT-I3 in the same transaction as the drawdown. A shortfall is never silently discarded (ENT-D9) and always receives a formal disposition (ENT-D11): auto-accepted as commercial loss when at or below tolerance, otherwise `open` until an operator resolves it.

```sql
-- 000001, as changed by 000011 (ENT-D11). Enum types: §4.1.
CREATE TABLE quota_addon_shortfalls (
  id                uuid                        PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id         uuid                        NOT NULL,
  drawdown_id       uuid                        NOT NULL,     -- the quota_addon_drawdown_requests id (no FK)
  limit_key         text                        NOT NULL,
  requested         bigint                      NOT NULL,     -- tokens reported by the request
  available         bigint                      NOT NULL,     -- tokens covered from packs
  shortfall         bigint                      NOT NULL,     -- uncovered (ENT-D9)
  status            shortfall_status            NOT NULL DEFAULT 'open',
  disposition_by    uuid,                                     -- operator, or commercial-system (…00c1) when auto-accepted
  disposition_ref   text,                                     -- link to the correction / escalation record
  reason            text,                                     -- 000011: renamed from disposition_note; required on every ENT-O7 change
  created_at        timestamptz                 NOT NULL DEFAULT now(),
  updated_at        timestamptz                 NOT NULL DEFAULT now(),
  resolved_at       timestamptz,
  resolution        shortfall_resolution,                     -- 000011; set when status = 'resolved'
  disposition_owner shortfall_disposition_owner,              -- 000011; derived from resolution (ENT-D11)
  auto_accepted     boolean                     NOT NULL DEFAULT false,  -- 000011; within tolerance (QAS-5)
  escalated         boolean                     NOT NULL DEFAULT false,  -- 000011; high value or repeated (QAS-7)
  record_version    bigint                      NOT NULL DEFAULT 1,      -- 000011; ENT-O7 If-Match, bumped by the repository
  CONSTRAINT shortfall_positive CHECK (shortfall > 0),
  CONSTRAINT shortfall_resolved_complete CHECK (                -- 000011
    (status = 'resolved') = (resolution IS NOT NULL AND disposition_owner IS NOT NULL AND resolved_at IS NOT NULL)),
  CONSTRAINT shortfall_linked_resolution_ref CHECK (            -- 000011
    resolution IS NULL OR resolution = 'accepted_loss'
    OR (disposition_ref IS NOT NULL AND disposition_ref <> ''))
);

CREATE INDEX idx_shortfalls_tenant_status ON quota_addon_shortfalls (tenant_id, status, created_at DESC);
CREATE INDEX idx_shortfalls_status_created ON quota_addon_shortfalls (status, created_at DESC, id DESC);  -- 000011, ENT-O6

CREATE TRIGGER quota_addon_shortfalls_touch
  BEFORE UPDATE ON quota_addon_shortfalls
  FOR EACH ROW EXECUTE FUNCTION touch_row();

ALTER TABLE quota_addon_shortfalls ENABLE ROW LEVEL SECURITY;
ALTER TABLE quota_addon_shortfalls FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_shortfalls ON quota_addon_shortfalls
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
-- app role: SELECT, INSERT, UPDATE (000004).

-- 000011: ENT-O6 across tenants (app role: EXECUTE only).
CREATE FUNCTION list_shortfalls_all_tenants(p_statuses text[], p_before_at timestamptz, p_before_id uuid, p_limit int)
  RETURNS TABLE (/* explicit column list: every column above */)
  LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
  AS $$ /* keyset on (created_at, id), newest first; LIMIT LEAST(GREATEST(COALESCE(p_limit, 50), 1), 200) */ $$;
```

There is no `period_start`, no per-period uniqueness (a period can raise several shortfalls, one per ENT-I3 request, UM-OQ-2) and no stored escalation reason (it is logged). **Cross-tenant read:** `list_shortfalls_all_tenants` runs as its owner, the migration role (BYPASSRLS), with `search_path` pinned, reads only this table and returns at most 200 rows. It is the app role's only cross-tenant read; the server holds no BYPASSRLS pool. `000011` refuses to run unless its role is BYPASSRLS (or superuser): an owner bound by FORCE RLS would make ENT-O6 list nothing. The function returns an explicit column list, so a later column is not exposed across tenants without changing it. With `FEATURE_AUDIT_SHORTFALL_RESOLVED` on, the audit insert shares the ENT-I3 transaction: a failed audit insert fails the drawdown (retried by Usage & Metering with the same `request_id`), as for every other AL-5 entry here.

**Notes:**

- One shortfall per ENT-I3 request that is short (not one per period, since a period can have several requests, UM-OQ-2); idempotent with the drawdown's `request_id`.
- **Why a shortfall can happen.** The Gateway enforces one combined limit (plan + available add-on balance), so consumption above it is normally bounded. A shortfall shows that the reported consumption and the balance disagreed, for example: calls in flight when the limit was crossed; the rollover window in which the previous month's higher limit still applied (HLD §8.6.2); Gateway fail-open during a rate-limit-service outage (CD-57 — resolved by ENT-D13: atomic Valkey INCR enforcement); a pack expired or an operator removed tokens after Usage & Metering computed the period; late usage records. Each is worth investigating, which is why the record exists.
- The tenant's balance is never negative and no debt carries into the next period; resolving the shortfall is a commercial decision, not an automatic deduction.
- Financial record — retained 7 years (§15.1); not deleted on `TenantMembershipsPurged`.
- `touch_row()` maintains `updated_at` (§4.5); `record_version` is bumped by the ENT-O7 update itself (`record_version = record_version + 1`).

**`quota_addon_shortfalls` invariants:**

| # | Invariant |
|---|---|
| QAS-1 | Written by ENT-I3 in the same transaction as its `quota_addon_drawdowns` row, the shortfall audit buffer row and the metrics; a drawdown with `shortfall_tokens > 0` always has exactly one shortfall record (ENT-D9). |
| QAS-2 | `available + shortfall = requested` (the request row's `quota_drawdown_requests_split` CHECK); `shortfall > 0` (`shortfall_positive`). |
| QAS-3 | Only an operator (ENT-O7) moves a shortfall to `under_review` or `resolved`, except the ENT-I3 auto-acceptance within tolerance. `resolved` requires a resolution, a reason, the resolver and a timestamp, and is audited. A resolved shortfall is never reopened. |
| QAS-4 | Never deleted, including on `TenantMembershipsPurged` (financial record). |
| QAS-5 | **Formal disposition (ENT-D11).** At or below tolerance and not escalated (QAS-7): ENT-I3 resolves it in the same transaction as `accepted_loss`, `auto_accepted = true`, `disposition_by` = `commercial-system`. Above tolerance: stays `open` for operator review. Every disposition is audited (`billing.token_addon.shortfall_resolved`) with the `shortfall_id` when `FEATURE_AUDIT_SHORTFALL_RESOLVED` is on (default `false`), as ENT-I3 step 4 states. |
| QAS-6 | **Linked dispositions.** `entitlement_correction`, `metering_correction` and `billing_escalation` require `disposition_ref` (the ENT-O5 correction, the Usage & Metering correction, or the Billing case). `disposition_owner` is `commercial` for `accepted_loss` and `billing_escalation`, `entitlements` for `entitlement_correction`, `usage_metering` for `metering_correction`. |
| QAS-7 | **Escalation regardless of disposition.** ENT-I3 sets `escalated` when the shortfall is ≥ `SHORTFALL_HIGH_VALUE_TOKENS` (logged reason `high_value`) or the tenant has ≥ `SHORTFALL_REPEAT_COUNT` shortfalls within `SHORTFALL_REPEAT_WINDOW_MONTHS` (`repeated`), even when within tolerance. **An escalated shortfall is never auto-accepted** (ENT-D12): it stays `open` for operator review and Commercial escalation. Its P2 alert is `CommercialEntitlementsAddonShortfallEscalated` (§11.3, rev 1.52). |

#### `pending_audit_entries`

Durable hand-off buffer from an operator mutation commit to Audit Log AL-5 — the **direct-write path** (not bus-sourced). Owned and managed by the **`platform-audit` library** (`github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit v0.1.2`, `pkg/auditoutbox`). The DDL is applied by `auditoutbox.ApplySchema` in `cmd/migrate` (must run before this service's RLS migration). Deleted on delivery; Audit Log is the system of record.

**Adoption mode: `auditoutbox` (outbox/direct-write).** Used for all operator-action entries that cannot be derived from the event bus: override mutations, trial profile changes, add-on corrections, shortfall resolutions, tenant purge audit. The library guarantees `AUDIT-CALLER-1` / `PA-INV-1`: audit capture never fails, rolls back, or blocks the business write because of Audit Log's state.

```sql
-- platform-audit v0.1.2 pkg/auditoutbox/migrations/000001_pending_audit_entries.up.sql (auditoutbox.ApplySchema)
CREATE TABLE pending_audit_entries (
  id              uuid        NOT NULL DEFAULT gen_random_uuid(),
  tenant_id       uuid        NOT NULL,              -- entry tenant, or platform_tenant …00b1
  idempotency_key text        NOT NULL,              -- AL-5 Idempotency-Key (1..256 bytes)
  entry           jsonb       NOT NULL,              -- AL-5 body without the key; tenant_id overwritten from the column at send
  status          text        NOT NULL DEFAULT 'pending',   -- pending | failed | disposed
  attempts        int         NOT NULL DEFAULT 0,
  last_error      text,                              -- truncated to 1 KiB
  last_outcome    text,                              -- retry | skew | not_admitted | rejected | invalid
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  created_at      timestamptz NOT NULL DEFAULT now(),
  queued_at       timestamptz NOT NULL DEFAULT now(),
  failed_at       timestamptz,
  disposition     text,                              -- discarded | resolved (status = disposed)
  disposed_at     timestamptz,
  disposed_by     uuid,
  failure_id      uuid,
  claimed_until   timestamptz,
  CONSTRAINT pending_audit_entries_pkey      PRIMARY KEY (id),
  CONSTRAINT pending_audit_entries_key_uq    UNIQUE (idempotency_key),
  CONSTRAINT pending_audit_entries_key_len   CHECK (octet_length(idempotency_key) BETWEEN 1 AND 256),
  CONSTRAINT pending_audit_entries_status    CHECK (status IN ('pending', 'failed', 'disposed')),
  CONSTRAINT pending_audit_entries_failed_at CHECK ((status <> 'pending') = (failed_at IS NOT NULL))
  -- plus pending_audit_entries_disposed: disposed ⇔ disposition, disposed_at, disposed_by and failure_id set
);
-- Indexes: idx_pending_audit_entries_due (next_attempt_at) WHERE status = 'pending';
--   idx_pending_audit_entries_claim; idx_pending_audit_entries_failed; idx_pending_audit_entries_disposed.
-- No RLS. app role: SELECT, INSERT (000004); UPDATE, DELETE (000012).
```

No RLS: the table is platform infrastructure; the target tenant is stamped from `tenant_id` into the `entry` JSON and the `x-tenant-id` header at delivery time (§7.5).

**Notes:**

- Global — no RLS. `idempotency_key` (unique) holds the AL-5 `Idempotency-Key`, a UUID v5 over the change's natural key computed at enqueue time (§7.5) — safe to retry on network errors.
- Created by `auditoutbox.ApplySchema` (the library's own migrations, applied by `cmd/migrate` before `000001`); this service does not alter it.
- Deleted on delivery; Audit Log is the system of record. A row that exhausts `AUDIT_DELIVERY_MAX_ATTEMPTS` (library default 50) is parked `failed` and `PlatformAuditEntriesParked` fires (§11.3). An unknown entry type (`422`) is retried as version skew and never parked (§7.5).

**`pending_audit_entries` invariants:**

| # | Invariant |
|---|---|
| PAE-1 | Written in the same `RunInTx` as the triggering operator mutation. No mutation without an audit buffer row; no audit row without its mutation. |
| PAE-2 | Delivery is idempotent at AL-5 via `Idempotency-Key`. Network retries are safe. |
| PAE-3 | After the library's maximum delivery attempts (50) the row is parked `failed` and triggers `PlatformAuditEntriesParked`. No automatic expiry — requires operator investigation (platform-audit `Requeue`). |

#### `outbox_events`

Platform outbox — written in the same transaction as every snapshot update that generates a `TenantEntitlementsChanged`. Drained by `outbox.Runner` (500 ms poll, batch 50, max attempts 5, prune after 8 days). Shape follows `platform-events/v2` `outbox.Enqueue`.

```sql
-- platform-events v2.4.0 pkg/outbox/migrations 001–011 (outbox.ApplySchema), net shape
CREATE TABLE outbox_events (
  id           uuid        PRIMARY KEY,
  event_type   text        NOT NULL,
  payload      jsonb       NOT NULL,
  tenant_id    text        NOT NULL DEFAULT '',
  trace_id     text        NOT NULL DEFAULT '',
  attempts     int         NOT NULL DEFAULT 0,
  last_error   text        NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now(),
  scheduled_at timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz,
  ordering_key text,                                  -- 010
  ordering_seq bigint                                 -- 010
);
-- Indexes: idx_outbox_events_pending (scheduled_at, id) WHERE published_at IS NULL;
--   idx_outbox_events_published_at; idx_outbox_events_unpublished_created; idx_outbox_events_ordering.

CREATE TABLE outbox_dead_letters (
  id           uuid        PRIMARY KEY,
  event_type   text        NOT NULL,
  payload      jsonb       NOT NULL,
  tenant_id    text        NOT NULL DEFAULT '',
  trace_id     text        NOT NULL DEFAULT '',
  attempts     int         NOT NULL,
  last_error   text        NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now(),
  failed_at    timestamptz NOT NULL DEFAULT now(),
  ordering_key text                                   -- 010
);
-- No RLS on either. app role: outbox_events SELECT, INSERT, UPDATE (000004), DELETE (000012);
--   outbox_dead_letters SELECT, INSERT, UPDATE (000012).
```

**Notes:**

- Created by `outbox.ApplySchema` (the library's own migrations, applied by `cmd/migrate` before `000001`); this service does not alter them.
- Global — no RLS. `outbox.Runner` runs under the app pool; cross-tenant operations (catalog refresh, expiry) also write here under the sysPool.
- Published rows are pruned after `OUTBOX_RETENTION_DAYS` (8) by the `outbox-prune` reconciler job. Never hand-rolled SQL — all outbox access goes through `platform-events/v2`.
- After `OUTBOX_MAX_ATTEMPTS` (5) failed publishes the runner moves the row to `outbox_dead_letters` (the app role's grants for this are in `000012`), counted in `platform_dlq_messages_total{operation="outbox_publish"}`; `CommercialEntitlementsOutboxDeadLetters` fires.

**`outbox_events` invariants:**

| # | Invariant |
|---|---|
| OUT-1 | Written in the same `RunInTx` as the snapshot upsert. No snapshot change without an outbox row (EVT-1). |
| OUT-2 | No hand-rolled SQL — all access via `outbox.Enqueue` / `outbox.Runner` / `PrunePublished`. Enforced by `.github/scripts/check-outbox-access.sh` in CI. |
| OUT-3 | At-least-once publish — `outbox.Runner` re-publishes after crash before marking `published_at`. Consumer dedup handles duplicates (EVT-2). |

#### `processed_events`

Consumer dedup ledger of `platform-events/v2 pkg/inbox` (`Store.Process`, `Store.Prune`). **Its schema is the library's** (rev 1.56): `postgres.MigrateSchema` applies `inbox.ApplySchema` after the outbox schema, and `000013` brings the table `000001` had created (`event_id text`, `PRIMARY KEY (consumer, event_id)`, an unused `event_type`, `idx_processed_events_cleanup`) to the library's shape; on a fresh database the library creates it first and `000001`'s `CREATE TABLE IF NOT EXISTS` is skipped.

```sql
-- platform-events pkg/inbox/migrations/001 (inbox.ApplySchema); 000013 aligns 000001's table to it
CREATE TABLE processed_events (
  event_id     uuid        NOT NULL,
  consumer     text        NOT NULL,
  processed_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT processed_events_pkey PRIMARY KEY (event_id, consumer)
);

CREATE INDEX idx_processed_events_processed_at ON processed_events (processed_at);
-- No RLS. app role: SELECT, INSERT (000004); pruned on the system pool.
```

**Notes:**

- Global — not tenant-scoped, no RLS.
- `pkg/inbox Store.Process` claim (`INSERT … ON CONFLICT DO NOTHING`) is the **first statement** in every consumer's transaction — a concurrent duplicate blocks on the row lock and is then skipped (`ErrAlreadyProcessed`). An error rolls back the claim; the event is retried.
- Pruned every 24 h (entries older than 8 days). The 8-day window is a correctness bound: beyond-window duplicates are backstopped by `source_record_version` (ENT-INV-1).

**`processed_events` invariants:**

| # | Invariant |
|---|---|
| PE-1 | `(consumer, event_id)` composite PK — per-consumer dedup. Each consumer has its own independent dedup window; `billing-consumer` and `tenant-consumer` track the same event_id independently. |
| PE-2 | Dedup claim is the **first statement** in the consumer transaction. This prevents two concurrent deliveries from both passing the guard (EVT-4). |
| PE-3 | 8-day retention is sufficient — SQS max retention is 14 days; beyond-window duplicates are backstopped by `source_record_version` (ES-3 / ENT-INV-1). |

### 4.3 Row-Level Security

RLS is enabled and forced on every tenant-scoped table (`entitlement_overrides`, `entitlement_override_history`, `entitlement_snapshots`, `tenant_trial_assignments`, `trial_entitlement_overrides`, `quota_addons`, `quota_addon_drawdowns`, `quota_addon_drawdown_requests`, `quota_addon_refunds`, `quota_addon_shortfalls`, `quota_counter_resets`) using `current_setting('app.tenant_id', true)::uuid`, bound by `platform-pgcommon`'s `GUCProvider` (`postgres.TenantGUCProvider`) from the tenant the request or service call acts for (§3.3, `port.WithTenantID`). The app role (`commercial_entitlements_app`) has no `BYPASSRLS` grant; `test/postgres/rls_test.go` verifies cross-tenant isolation. Cross-tenant work (the reconciler jobs, the Temporal worker) runs under a separate `BYPASSRLS` role reached through `SYSTEM_DATABASE_URL` (the `sysPool`; the role is provisioned outside this repo), matching Core's `sysPool` pattern. ENT-O6 across tenants uses the `SECURITY DEFINER` function `list_shortfalls_all_tenants` (`000011`) instead.

`plan_catalog_cache`, `processed_events`, `outbox_events`, `outbox_dead_letters` and `pending_audit_entries` have no RLS (global / platform-owned data, §4.2).

### 4.4 Migrations

Applied by `cmd/migrate` (Helm pre-install/pre-upgrade hook) using `platform-pgcommon`'s `migrate.Runner` against the direct (non-PgBouncer) DSN (`MIGRATION_DATABASE_URL`, else the app DSN). `cmd/server` also migrates at startup unless `RUN_MIGRATIONS=false`, which the Helm Deployment sets when the migrate Job is enabled. Order: `outbox.ApplySchema` (platform-events: `outbox_events`, `outbox_dead_letters`), `auditoutbox.ApplySchema` (platform-audit: `pending_audit_entries`), then the service's numbered files in `internal/adapter/outbound/postgres/migrations/`. Files on `main` are immutable (MIG-1).

| Migration | Purpose |
|---|---|
| `000001_initial_schema` | `touch_row()`; the enum types of the day (§4.1); `entitlement_snapshots`, `entitlement_overrides`, `entitlement_override_history`, `quota_addons`, `quota_addon_drawdowns`, `quota_addon_shortfalls`, `tenant_trial_assignments`, `trial_entitlement_overrides`, `plan_catalog_cache`, `processed_events`, with indexes, constraints and RLS; grants to `entitlements_app` only if that role exists (it does not in deployed environments; see `000003`/`000004`). Creates no roles and seeds no rows. |
| `000002_addon_billing_ref` | `ADD COLUMN IF NOT EXISTS billing_ref TEXT` on `quota_addons` and `CREATE UNIQUE INDEX IF NOT EXISTS uq_quota_addons_billing_ref` (WHERE `billing_ref IS NOT NULL`); both already exist from `000001`, so it changes nothing but a grant to the non-existent `entitlements_app`. Second-line idempotency for Billing purchases (E-1 / BL-OQ-4). |
| `000003_fix_quota_addons_grant`, `000004_fix_app_role_grants` | Re-grant every table to the real app role `commercial_entitlements_app` (000001/000002 granted to a non-existent `entitlements_app`). |
| `000005_quota_addon_refunds` | Creates `quota_addon_refunds` (§4.2) with RLS and a SELECT/INSERT grant: refund idempotency on Billing `refund_id` (F-3, BL-OQ-20 W-5). |
| `000006_quota_addon_status_refunded` | `ALTER TYPE quota_addon_status ADD VALUE 'refunded'` (ENT-D16). The down migration refuses to run while any row uses it (Postgres cannot drop an enum value). |
| `000007_quota_addon_status_forfeited` | `ALTER TYPE quota_addon_status ADD VALUE 'forfeited'` (E-9). Same down-migration guard as `000006`. |
| `000008_quota_counter_resets` | Creates `quota_counter_resets` (one row per tenant, limit key and month: the latest conversion reset), with RLS and SELECT/INSERT/UPDATE to the app role (ENT-D13e). |
| `000009_quota_addon_expiry_deferral` | Adds `quota_addons.expiry_deferred_since` and `expiry_attempts` and `idx_quota_addons_expiry_deferred` (ENT-D8). |
| `000010_quota_addon_drawdown_requests` | Creates `quota_addon_drawdown_requests` (one row per ENT-I3 request, unique on `request_id`) with RLS and SELECT/INSERT; `quota_addon_drawdowns` becomes the per-pack ledger keyed to its request (§4.2). |
| `000011_shortfall_resolution_ent_d11` | ENT-D11 dispositions: new `shortfall_status` (`open`/`under_review`/`resolved`), `shortfall_resolution`, `shortfall_disposition_owner`; `disposition_note` renamed `reason`; old `disposition` dropped; `list_shortfalls_all_tenants` `SECURITY DEFINER` function for ENT-O6 across tenants (EXECUTE to the app role). |
| `000014_snapshot_custom_branding` | `entitlement_snapshots.custom_branding TEXT` (nullable; C-COM-6, rev 1.60). NULL = a snapshot from before the column; ENT-I1 answers `none` until the tenant's next recompute. No grant or RLS change (table-level) |
| `000013_processed_events_platform_schema` | `processed_events` takes platform-events' inbox schema (rev 1.56): `event_id uuid`, `PRIMARY KEY (event_id, consumer)`, `event_type` dropped, index `idx_processed_events_processed_at`. Idempotent on a database where `inbox.ApplySchema` created the table first |
| `000012_app_role_delete_grants` | App-role grants the runners need (rev 1.48): UPDATE, DELETE on `pending_audit_entries`; DELETE on `entitlement_snapshots` (`ForgetTenant`, F1); DELETE on `outbox_events` and SELECT, INSERT, UPDATE on `outbox_dead_letters` (outbox dead-lettering). |

### 4.5 Triggers — `touch_row`

```sql
CREATE OR REPLACE FUNCTION touch_row() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_TABLE_NAME = ANY(ARRAY['entitlement_overrides', 'quota_addons', 'tenant_trial_assignments']) THEN
    NEW.record_version := OLD.record_version + 1;
  END IF;
  NEW.updated_at := now();
  RETURN NEW;
END;
$$;

CREATE TRIGGER entitlement_overrides_touch
  BEFORE UPDATE ON entitlement_overrides
  FOR EACH ROW EXECUTE FUNCTION touch_row();
```

`000001` puts the same `BEFORE UPDATE` trigger on `entitlement_overrides`, `quota_addons`, `quota_addon_shortfalls`, `tenant_trial_assignments` and `trial_entitlement_overrides`; it bumps `record_version` only on the three tables named in the function. `quota_addon_shortfalls.record_version` (`000011`) is bumped by the ENT-O7 update statement; `trial_entitlement_overrides` has none.

### 4.6 `limits` JSONB schema

The `limits` column in `entitlement_snapshots` and the `limits` field in every API response share the same shape:

```json
{
  "llm_token_quota_monthly":    {"value": 6000000,  "source": "plan", "addon_balance": 1000000},
  "api_request_budget_monthly": {"value": 2500000,  "source": "plan"},
  "api_rate_limit_rps":         {"value": 50,       "source": "plan"},
  "workflow_template_limit":    {"value": 80,        "source": "override", "expires_at": "2027-03-31T00:00:00Z"},
  "concurrent_tender_limit":    {"value": null,      "source": "plan"}
}
```

> **As built (rev 1.22; `addon_balance` rev 1.34):** the API and the snapshot emit `{"value": …}` per limit, plus `addon_balance` on `llm_token_quota_monthly` when the tenant has active add-on balance (EN-4). `source` and `expires_at` described below are design intent and are **not** on the wire; `value` for `llm_token_quota_monthly` already includes the add-on balance, which `addon_balance` reports separately (omitted when 0, absent when `value` is `null`). The fifth key is `tender_limit` (not `concurrent_tender_limit`). Callers must not depend on the extra fields.

`value: null` means **unlimited** for all keys except `api_rate_limit_rps` (which is never null). `source` has three values:

| `source` | Meaning |
|---|---|
| `"plan"` | Value comes from the plan row in the Catalog |
| `"override"` | A subscription-scoped numeric override is in effect; `expires_at` present if the override has an expiry |
| `"trial_profile"` | Tenant is in trial (`status='trial'`) and a trial profile value (Trial-Specific or Reduced) is in effect. For `full_plan` profile the source is still `"plan"` since the plan row is used directly. For `custom` profile with no trial override on this key, the source is `"trial_profile"` (Trial-Specific base); with a trial override the source is `"override"` |

`expires_at` is present only when `source = "override"` and an expiry was set.

**Add-on balance (CD-55 — `llm_token_quota_monthly` only).** When one or more `quota_addons` rows are `active` for the tenant, the `value` for `llm_token_quota_monthly` is the base (plan or override) **plus** the total `remaining_tokens` across all active packs. An optional `addon_balance` integer field appears in the entry to show the add-on contribution:

| Component | Description |
|---|---|
| `value` | Total effective limit = base + `addon_balance` |
| `source` | `"plan"` or `"override"` — reflects the base; unchanged by the add-on |
| `addon_balance` | Sum of `remaining_tokens` across all `active` `quota_addons` rows; omitted (not present) when zero |

`addon_balance` is never present on any key other than `llm_token_quota_monthly`. When `addon_balance` is absent or zero the base is the full effective limit.

### 4.7 Data ownership summary

| Table | System of record | Write path | Rebuildable |
|---|---|---|---|
| `entitlement_overrides` | **This service** | `PUT`/`DELETE /api/v1/operator/…` only | No — operator-entered data |
| `entitlement_override_history` | **This service** (append-only) | Written in the same tx as `entitlement_overrides` mutation | Partially (can be derived from overrides for current state; history is audit trail) |
| `tenant_trial_assignments` | **This service** | `PUT /api/v1/operator/tenants/:id/entitlements/trial-profile` only | No — operator-entered data |
| `trial_entitlement_overrides` | **This service** (custom profile only) | `PUT`/`DELETE /api/v1/operator/tenants/:id/entitlements/trial-overrides/:key` | No — operator-entered data |
| `entitlement_snapshots` | **This service** (cache, not source of truth) | Re-compute on every event / override mutation | **Yes** — from all override tables + CAT-I2 (with `trial_profiles`) + I-17 |
| `plan_catalog_cache` | Catalog / Admin Config Service (authoritative) | Written by the `catalog-refresh` job once a changed plan is applied to all its tenants | **Yes** — from CAT-I2 |
| `quota_addons` | **This service** | Written on `TenantQuotaAddOnChanged`; updated by drawdown, expiry, Billing refund, operator correction, purge forfeiture (E-9) | No — business data (purchased packs) |
| `quota_addon_drawdowns` | **This service** | Per-pack ledger written by ENT-I3, with its request in `quota_addon_drawdown_requests`; idempotent per `(tenant_id, request_id)`, several per period | No — financial record of period consumption |
| `quota_addon_shortfalls` | **This service** | Written by ENT-I3 when reported consumption exceeds the balance; resolved by operators (ENT-O7) | No — financial reconciliation record |
| `pending_audit_entries` | **This service** (transient buffer) | Written in same tx as any operator mutation; deleted on AL-5 delivery | No, but harmless to lose — Audit Log is the system of record |

---

## 5. API Contract

### 5.1 Conventions

- **HTTP framework:** Gin behind `gincommon.ObservabilityMiddlewares`. Errors are RFC 9457 problems (`application/problem+json`) with an upper-snake `errorCode` (§17).
- **Idempotency:** operator calls take no `Idempotency-Key` header; the design's header was dropped in rev 1.51. Operator writes rely on row versions instead: `entitlement_overrides`, `quota_addons` and `quota_addon_shortfalls` guard `record_version` in their write statements, and ENT-O7 takes the caller's version as `If-Match`. ENT-I3 is idempotent on its body `request_id`; Billing events on `billing_ref`.
- **Optimistic locking:** `record_version` is checked in the repositories' `WHERE` clause (CONC-1); a conflict answers `409 OPTIMISTIC_LOCK_CONFLICT`. Only ENT-O7 takes the caller's version, as `If-Match`; ENT-O1–O5 bodies carry none.
- **Route prefixes:**

| Prefix | Reachable from | Identity source |
|---|---|---|
| `/api/v1/internal/*` | Mesh-only (never through ingress) | As built: `internalServiceRequired` admits a caller that sends `x-service-token`, or whose mTLS principal (last `X-Forwarded-Client-Cert` element) equals `BILLING_CALLER_PRINCIPAL` (Billing, F-2), `USAGE_METERING_CALLER_PRINCIPAL` (Usage & Metering, UM-OQ-3) or one of `ENT_I1_READ_PRINCIPALS` (the ENT-I1 read callers, rev 1.39). ENT-I3 additionally requires the Usage & Metering principal when that is set (`drawdownCallerRequired`). `x-user-id`, `x-tenant-id`, `x-tenant-roles` from mesh headers |
| `/api/v1/tenants/*` | Tenant admin UI through ingress Envoy | `gincommon.ProtectedMiddlewares`; `tenantAdminRequired`: `x-tenant-id` must equal `:id` |
| `/api/v1/operator/*` | `platform_operator` only, mesh-only | `gincommon.ProtectedMiddlewares`; `operatorRequired` on the route group: `x-tenant-roles` must contain `platform_operator`, before any handler or DB access |

### 5.2 Authorization rules per route

| Route | Required role / check |
|---|---|
| `GET /api/v1/internal/tenants/:id/entitlements` | mTLS caller is an admitted namespace (§10.2) and sends `x-service-token`, **or** the caller is Billing by mTLS principal `cluster.local/ns/billing/sa/commercial-billing` (F-2; no `x-service-token`/`x-service-name`). `x-user-id`, `x-tenant-id`, `x-tenant-roles` present. Billing may call **only** this route, `GET` only (`readOnlyCallers`; Istio rule §13.1). So may each ENT-I1 read caller (Helm `readCallers`, principals in `ENT_I1_READ_PRINCIPALS`, rev 1.39); these send no `x-user-id` or `x-tenant-roles`, which ENT-I1 does not read. Usage & Metering is also admitted by mTLS principal `cluster.local/ns/commercial/sa/commercial-usage-metering` without `x-service-token` when `USAGE_METERING_CALLER_PRINCIPAL` is set (UM-OQ-3). As built, ENT-I1 reads none of `x-user-id`, `x-tenant-id` or `x-tenant-roles`; the path `:id` decides the tenant. |
| `GET /api/v1/internal/tenants/:id/plans/current`, `POST /api/v1/internal/tenants/:id/entitlements/recompute` | Same as above (`internalServiceRequired`); not open to Billing or the read callers (`readOnlyCallers`) |
| `GET /api/v1/tenants/:id/entitlements` | `x-tenant-roles` contains `tenant_owner` or `tenant_admin`, AND `x-tenant-id == :id` |
| `GET` / `PUT` / `DELETE /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey`, `GET …/entitlements/overrides`, `GET …/overrides/:limitKey/history` | `x-tenant-roles` contains `platform_operator` (`operatorRequired`) |
| `GET` / `PUT` / `DELETE /api/v1/operator/tenants/:id/entitlements/trial-profile` | Same |
| `PUT /api/v1/operator/tenants/:id/entitlements/trial-overrides/:key` | Same |
| `DELETE /api/v1/operator/tenants/:id/entitlements/trial-overrides/:key` | Same |
| `POST /api/v1/internal/tenants/:id/entitlements/drawdown` | mTLS caller is `commercial-usage-metering` (namespace `commercial`): Istio DENY policy `*-ent-i3-caller` and app check `drawdownCallerRequired` on `USAGE_METERING_CALLER_PRINCIPAL`, staging and prod (UM-OQ-3) |
| `GET /api/v1/operator/tenants/:id/entitlements`, `GET` / `POST /api/v1/operator/tenants/:id/entitlements/addons`, `DELETE …/addons/:addonId`, `GET …/addons/drawdowns`, ENT-O6, ENT-O7, `GET /api/v1/operator/plans`, `POST /api/v1/operator/plans/:planCode/refresh` | Same |

### 5.3 Endpoint catalogue

**Endpoints (as built, `router.go`):** ENT-I1, ENT-I1b, ENT-I2, ENT-I3, ENT-T1, operator effective-set read (`GET /api/v1/operator/tenants/:id/entitlements`), ENT-O1–O7, plus operator plan list/refresh. All paths are under `/api/v1`; breaking changes would ship under `/api/v2`. Outside `/api/v1`: `/healthz`, `/readyz`, `/livez`, `/asyncapi.yaml`, and the Swagger / AsyncAPI viewers when `DOCS_ENABLED=true`.

#### Internal routes

Reachable mesh-internally only (never through ingress Envoy). Identity from mTLS caller + `x-user-id` / `x-tenant-id` headers.

| # | Method & path | Caller | Purpose | Cached |
|---|---|---|---|---|
| ENT-I1 | `GET /api/v1/internal/tenants/:id/entitlements` | Usage & Metering, **AI team Retrieval and Generation API** (`GET` only; C-1, reads `feature_flags` at run start), Workflow Definition (W-3) and Workflow Execution (W-4) (`GET` only; admitted rev 1.41, staging and prod), **Notification Router and Dispatcher** (`GET` only; C-COM-3, admitted rev 1.58, staging and prod; read `custom_branding` (rev 1.60) and a possible `chat_integrations` flag, cached 300 s on their side), Tender Service (CD-33; not admitted yet), **Billing** (`GET` only; B-P19 eligibility, B-P20 add-on purchase check — reads `limits.llm_token_quota_monthly.value` and `addon_eligibility.llm_tokens`; 1 s timeout, fails closed) | The effective entitlement set — primary read path | yes (Valkey 5 min) |
| ENT-I1b | `POST /api/v1/internal/tenants/:id/entitlements/recompute` | Internal (`x-service-token`) | Recompute the tenant now (I-17 + catalog) and return the set; the snapshot rebuild path (§20.1) | writes snapshot |
| ENT-I2 | `GET /api/v1/internal/tenants/:id/plans/current?plan_code=` | Internal (`x-service-token`) | One plan definition by `plan_code` (Valkey, else Catalog) | yes (Valkey 10 min) |
| ENT-I3 | `POST /api/v1/internal/tenants/:id/entitlements/drawdown` | Usage & Metering only (`commercial-usage-metering` SA) | Record period add-on consumption at rollover; idempotent per `request_id`; several per tenant and period (UM-OQ-2) | no |

#### Tenant routes

Reachable from the tenant admin UI through ingress Envoy. `x-tenant-id` must equal `:id`; `tenant_owner` or `tenant_admin` role required.

| # | Method & path | Caller | Purpose | Cached |
|---|---|---|---|---|
| ENT-T1 | `GET /api/v1/tenants/:id/entitlements` | Tenant admin UI | Plan-and-limits page | reads from snapshot |

#### Operator routes

Reachable mesh-internally only. `x-tenant-roles` must contain `platform_operator`; re-checked in every handler before DB access (OP-6).

| # | Method & path | Caller | Purpose | Cache |
|---|---|---|---|---|
| — | `GET /api/v1/operator/tenants/:id/entitlements` | Platform operator | Read the tenant's computed effective set; same `EffectiveSetResponse` as ENT-I1/ENT-T1; read-only, no recompute, no audit entry (HLD §11.4) | reads snapshot |
| ENT-O1 | `PUT /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey`; `GET …/entitlements/overrides[/:limitKey]`, `GET …/:limitKey/history` | Platform operator | Set or update a subscription-scoped numeric override; list, read, history | invalidates |
| ENT-O2 | `DELETE /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey` | Platform operator | Remove a subscription-scoped override | invalidates |
| ENT-O3 | `PUT` / `GET` / `DELETE /api/v1/operator/tenants/:id/entitlements/trial-profile` | Platform operator | Assign / change, read, or purge the trial entitlement profile; `reason` required on `PUT` (CD-6, CD-51) | invalidates |
| ENT-O4 | `GET …/entitlements/trial-overrides`; `PUT` / `DELETE /api/v1/operator/tenants/:id/entitlements/trial-overrides/:limitKey` | Platform operator | Set or remove a trial-scoped override (`custom` profile only) | invalidates |
| ENT-O5 | `GET` / `POST /api/v1/operator/tenants/:id/entitlements/addons`; `DELETE …/addons/:addonId`; `GET …/addons/drawdowns` | Platform operator | List packs; grant a pack; remove an unused pack; list drawdowns. `reason` required; audited (CD-55) | invalidates |
| — | `GET /api/v1/operator/plans`; `POST /api/v1/operator/plans/:planCode/refresh` | Platform operator | List cached plan codes; re-read one plan from Catalog and warm the cache | — |
| ENT-O6 | `GET /api/v1/operator/quota-addon-shortfalls` (all tenants); `GET /api/v1/operator/tenants/:id/entitlements/addons/shortfalls` (one tenant) | Platform operator | List add-on drawdown shortfalls (ENT-D9) | — |
| ENT-O7 | `PATCH /api/v1/operator/tenants/:id/quota-addon-shortfalls/:shortfall_id` | Platform operator | Mark a shortfall under review or resolve it; `reason` required; audited (ENT-D9) | — |

### 5.4 Key endpoint specifications

#### ENT-I1 — `GET /api/v1/internal/tenants/:id/entitlements`

**The read contract.** This section is the definitive specification of the effective set response. Every field, type, null semantic and guarantee is locked here. Callers (Usage & Metering; the AI team's Retrieval and Generation API, C-1; Workflow Definition W-3 and Workflow Execution W-4; Tender CD-33, not admitted yet; Billing — Billing and the read callers `GET` only) may build to this contract.

---

**Response field definitions:**

| Field | Type | Never null | Description |
|---|---|---|---|
| `tenant_id` | `string` (UUID) | Yes | The tenant the set applies to |
| `version` | `integer` | Yes | Monotonically increasing version counter. Increments on every material change to `state`, any limit value, `feature_flags`, `model_tier`, or `custom_branding`. Callers may store this to detect staleness: a newer version on a subsequent call means the entry changed |
| `plan_code` | `string` | Yes | Current plan code: `starter`, `pro`, or `enterprise` |
| `cause` | `string` | Yes | Why the set was last recomputed (`EffectiveSetCause`, e.g. `billing_event`, `trial_change`) |
| `state` | `string` | Yes | Derived from the I-17 status (§8.5). Values: `active`, `trial`, `grace_period`, `suspended`, `offboarded`, `provisioning`; any other value is a contract breach. `read_only` is never emitted. Information only: Entitlements changes no limit by state. `active`, `trial`, `grace_period` and `provisioning` keep full access (`grace_period` covers `past_due` and `cancelled`, CD-42, CD-53); `suspended` blocks operations; `offboarded` is served only until IAM purges the tenant, after which the snapshot is deleted and ENT-I1 answers `404` (EC-4, rev 1.42) |
| `feature_flags` | `string[]` | Yes (may be empty `[]`) | Effective boolean feature flags: `planDefaults(plan).feature_set ∪ tenants.feature_flags`. Never `null`. Always an array. Callers check membership: `"dedicated_workflow_queue" in feature_flags` |
| `model_tier` | `string` | Yes | Plan's `model_tier` from the Catalog: `basic`, `standard`, or `premium` |
| `custom_branding` | `string` | Yes | Plan's branding level from the Catalog (`plans.custom_branding`, the `branding_level` enum), passed through, not a boolean: `none` or `logo` today. Consumers must treat any value other than `none` as branded, so a new level needs no change. `none` when the snapshot predates 000014 until the next recompute. A trial tenant takes its plan's value (C-COM-6, rev 1.60) |
| `limits` | `object` | Yes | An object with exactly five keys (below) |
| `trial_profile` | `string \| null` | No | Present and non-null only when `tenants.status = 'trial'`. Values: `trial_specific`, `reduced_plan`, `full_plan`, `custom`. Omitted when the tenant is not in trial (`omitempty`) |
| `addon_eligibility` | `object` | Yes (may be empty `{}`) | Per Billing resource eligibility for token add-on purchases (BL-OQ-3 / E-4). Keys are Billing resource names (`llm_tokens`, `api_requests`). Each value is `{eligible: bool, reason: string | null}`; `reason` is `null` when eligible; values: `trial` (`api_requests` only: during a trial only token add-ons may be bought, HLD v0.69 P-5), `not_active` (state neither `active` nor `trial`; an expired trial is `suspended`, P-5f), `unlimited_quota` (effective quota is unlimited — add-ons make no sense; also for a trial whose token entitlement is unlimited, P-5d). `llm_tokens` is eligible during a trial (E-10); Billing enforces the trial cap, owner-only and USD rules (P-5b, P-5c, P-5e). Billing reads this field via ENT-I1 before allowing an add-on purchase |
| `computed_at` | `string` (RFC 3339) | Yes | Timestamp at which the effective set was last computed |

**Add-on balance note (EN-4, rev 1.34).** For `llm_token_quota_monthly`, `value` already includes the active add-on balance, and `addon_balance` reports that part: the sum of `remaining_tokens` of the tenant's `active` packs, integer ≥ 0, omitted when 0, absent when `value` is `null`. Never on any other key. Usage & Metering computes the plan base as `value − addon_balance`. `source` is not emitted (see §4.6 as-built note).

**`limits` object — all five keys always present:**

| Limit key | Type | Null means | Never null when |
|---|---|---|---|
| `llm_token_quota_monthly` | `{value: integer\|null, addon_balance?: integer}` | Unlimited | — |
| `api_request_budget_monthly` | `{value: integer\|null}` | Unlimited | — |
| `api_rate_limit_rps` | `{value: integer}` | — | Always — never null (CD-2, CD-16) |
| `workflow_template_limit` | `{value: integer\|null}` | Unlimited | — |
| `tender_limit` | `{value: integer\|null}` | Unlimited | — |

Each limit entry has `value`: the effective integer value (for `llm_token_quota_monthly`, including the active add-on balance), or `null` for unlimited; `llm_token_quota_monthly` also has `addon_balance` when it is non-zero (EN-4). The `source` / `expires_at` fields described in §4.6 are not emitted (`dto.go`).

Top-level fields: `tenant_id`, `version`, `plan_code`, `state`, `feature_flags`, `model_tier`, `custom_branding`, `limits`, `trial_profile` (omitted when null), `cause`, `computed_at`, `addon_eligibility`. `addon_eligibility` maps `llm_tokens` and `api_requests` to `{eligible: bool, reason: null | "trial" | "not_active" | "unlimited_quota"}`; Billing reads `addon_eligibility.llm_tokens` (BL-OQ-3).

**`feature_flags` contract.** The array always contains the **merged effective set**: `planDefaults(plan.feature_set) ∪ tenants.feature_flags`. It is never the per-tenant override delta alone. Callers check membership, they do not interpret the structure. At the time of writing the catalog seeds these flags: Enterprise has `["require_mfa_all_users_allowed", "dedicated_workflow_queue"]` in its `feature_set`; Pro and Starter have `[]`. A tenant admin boolean override (`O-4`) may add or suppress a flag. The `dedicated_workflow_queue` flag is what Workflow Execution reads at W-4 to pick the start queue: when present, Execution starts on `wf-queue-{tenant_id}` and registers that queue as a side effect if it is missing; when absent, Execution uses the shared `wf-queue-default`. The first start after a new grant uses the shared queue (workers discover new queues on a 60-second poll); subsequent starts use the tenant queue. (Workflow team confirmed 2026-11-22.)

**Success response `200` — example (paid active tenant):**

```json
{
  "tenant_id":    "3fa85f64-5717-4562-b3fc-2c963f66afa6",
  "version":      42,
  "plan_code":    "pro",
  "state":        "active",
  "feature_flags": ["sso_enabled", "llm_enabled"],
  "model_tier":   "standard",
  "custom_branding": "logo",
  "limits": {
    "llm_token_quota_monthly":    {"value": 5000000, "addon_balance": 1000000},
    "api_request_budget_monthly": {"value": 2500000},
    "api_rate_limit_rps":         {"value": 50},
    "workflow_template_limit":    {"value": 80},
    "tender_limit":               {"value": 250}
  },
  "cause":        "billing_event",
  "computed_at":  "2026-11-01T09:12:03Z",
  "addon_eligibility": {
    "llm_tokens":   {"eligible": true, "reason": null},
    "api_requests": {"eligible": true, "reason": null}
  }
}
```

**Success response `200` — example (trial tenant, Trial-Specific profile):**

```json
{
  "tenant_id":    "aabbccdd-0000-0000-0000-000000000001",
  "version":      7,
  "plan_code":    "pro",
  "state":        "trial",
  "feature_flags": ["sso_enabled"],
  "model_tier":   "standard",
  "custom_branding": "logo",
  "limits": {
    "llm_token_quota_monthly":    {"value": 100000},
    "api_request_budget_monthly": {"value": 50000},
    "api_rate_limit_rps":         {"value": 50},
    "workflow_template_limit":    {"value": 5},
    "tender_limit":               {"value": 25}
  },
  "trial_profile": "trial_specific",
  "cause":        "trial_change",
  "computed_at":  "2026-11-01T10:00:00Z",
  "addon_eligibility": {
    "llm_tokens":   {"eligible": true,  "reason": null},
    "api_requests": {"eligible": false, "reason": "trial"}
  }
}
```

**Null semantics — summary table:**

| Scenario | `limits.*.value` | `trial_profile` |
|---|---|---|
| Paid tenant, plan is unlimited for a key (Enterprise `workflow_template_limit`) | `null` | `null` |
| Paid tenant, subscription override for a key | override's integer | `null` |
| Trial tenant, Trial-Specific profile, catalog profile value present | profile integer | `"trial_specific"` |
| Trial tenant, Trial-Specific profile, catalog profile value is `NULL` (inherit plan) | plan's integer (or `null` if plan is unlimited) | `"trial_specific"` |
| Trial tenant, Full Plan profile | plan's integer (or `null`) | `"full_plan"` |
| Trial tenant, Custom profile, trial override present for a key | override's integer | `"custom"` |
| Trial tenant, Custom profile, no trial override for a key | Trial-Specific base value | `"custom"` |

**Freshness contract (for callers):**

| Concern | Contract |
|---|---|
| Cache TTL at this service | 5 min (Valkey `ent:tenant:{id}`, `effectiveSetTTL`); overwritten after every recompute that writes a snapshot and never deleted by a mutation; the TTL bounds staleness only when that cache write fails (the snapshot is then newer and is read once the key expires). If the recompute itself fails, the old set stays, in Valkey and in Postgres, until the next recompute; Postgres snapshot is the fallback |
| Staleness on `TenantEntitlementsChanged` | The event is emitted within 5 s p99 (platform outbox SLO). Callers may treat the event as an invalidation signal and evict their own cache; not mandatory |
| Caller's recommended local TTL | ≤ 60 s. As built, Workflow keeps each entry for 60 s (±20 %) and serves it stale while a background renewal runs (up to 2× TTL). After a failed renewal the last-known value is served for at most **10 minutes** (configurable via `ENTITLEMENTS_STALE_TTL`). Commercial accepts this bound; Workflow adjusts the setting if a different value is agreed. |
| Fail-closed rule | A caller that has **never** received a limit for this tenant, or holds an entry older than its stated freshness bound, **must** refuse the gated operation with its own `503`, never default to an unlimited or Starter value (CD-30). **Queue-grant exception (W-4):** when Workflow Execution cannot reach ENT-I1 it falls back to the queue in its local registry — a dedicated queue isolates performance and grants no additional capacity, so this fallback grants nothing extra (confirmed 2026-11-22) |
| `version` semantics | Monotonically increasing; a cached entry with a lower `version` than a freshly received one is stale. Callers may use this to detect changes without polling the event bus |

**Error responses:**

Every error is an RFC 9457 problem; callers match its **`errorCode`** field (§17). As built (rev 1.49), pinned by `TestENTI1_ErrorCodesOnTheWire`:

| Status | `errorCode` | Condition |
|---|---|---|
| `404` | `NOT_FOUND` | No snapshot for the tenant (detail `no entitlement snapshot for tenant`): never computed yet, or purged after offboarding. **Callers may read this as "no entitlements held"** |
| `404` | `ROUTE_NOT_FOUND` | Unknown path (a wrong path or base URL). Never means "no entitlements": treat it as a caller fault |
| `405` | `METHOD_NOT_ALLOWED` | Known path, method other than `GET` |
| `400` | `BAD_REQUEST` | `:id` is not a UUID or is the nil UUID |
| `401` / `403` | `UNAUTHORIZED` / `FORBIDDEN` | Caller not admitted, or a read-only caller on another route |
| `500` / `503` | `INTERNAL_ERROR` / `DATABASE_UNAVAILABLE` (`REQUEST_TIMEOUT` past the deadline) | Postgres unavailable or failing; callers **must** fail closed on a gated operation |

These codes are stable: changing one is a contract change announced to every ENT-I1 caller first.

**Cache path.** Reads from Valkey `ent:tenant:{tenant_id}` (5 min TTL). On miss reads `entitlement_snapshots` and warms Valkey. **A read never computes** (the earlier synchronous first-request compute calling I-17 was dropped; rev 1.49, confirmed rev 1.51). A snapshot is written only by a recompute: the event consumers, ENT-I1b, the operator routes and the reconciler. With no snapshot the answer is `404 NOT_FOUND`.

#### ENT-I2 — `GET /api/v1/internal/tenants/:id/plans/current?plan_code=<code>`

One plan definition, never authoritative (HLD CD-1). `plans_handler.go`: `plan_code` is required (`400` without it); `:id` is validated but not used to choose the plan. `CatalogService.GetPlan` reads Valkey `ent:plans:{code}`, and on a miss re-reads Catalog (`GET {IAM_CATALOG_BASE_URL}/api/v1/internal/plans/:code`) and warms the key. The earlier whole-catalogue design (`GET /api/v1/internal/plans` with `record_versions`, served from `plan_catalog_cache`) was dropped in rev 1.51; this single-plan route is the specification.

**Success response `200`** (`PlanResponse`):

```json
{ "code": "pro", "display_name": "Pro", "model_tier": "standard",
  "llm_token_quota_monthly": 5000000, "api_request_budget_monthly": 2500000,
  "api_rate_limit_rps": 50, "workflow_template_limit": 50, "tender_limit": 250,
  "record_version": 2 }
```

**Errors:** `400` (no `plan_code`), `404` (Catalog has no such plan), `5xx` when Catalog cannot be reached on a miss.

**Operator plan routes:** `GET /api/v1/operator/plans` → `{"plan_codes": [...]}` from `plan_catalog_cache`; `POST /api/v1/operator/plans/:planCode/refresh` re-reads the plan from Catalog, warms Valkey and returns it.

#### ENT-T1 — `GET /api/v1/tenants/:id/entitlements`

Tenant-facing plan-and-limits page. Same response shape as ENT-I1. `x-tenant-roles` must contain `tenant_owner` or `tenant_admin`, and `x-tenant-id` must equal `:id` (`403 forbidden` otherwise).

#### ENT-O1 — `PUT /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey`

**Auth:** `x-tenant-roles` must contain `platform_operator` (`operatorRequired` on the operator route group, before any handler or DB access; OP-6 pattern).

**Path parameters:** `:id` (tenant UUID), `:limitKey` (a known limit key, `domain.LimitKey`).

**Request body** (`SetOverrideBody`):

```json
{
  "value":        80,
  "reason":       "Enterprise pilot — 80 workflow templates until 2027-03-31",
  "expires_at":   "2027-03-31T00:00:00Z"
}
```

| Field | Type | Required | Description |
|---|---|---|---|
| `value` | integer or `null` | Yes | The override value. `null` = unlimited. Must be `> 0` and at most `9007199254740991` (2^53 − 1, `domain.MaxOverrideValue`) if numeric. Must not be `null` for `api_rate_limit_rps` |
| `reason` | string | Yes | Non-empty; logged in history and the AL-5 audit entry |
| `expires_at` | ISO 8601 timestamp or `null` | No | Expiry in UTC. `null` = no expiry |

There is no `record_version` in the body (as built): the repository's optimistic lock is internal, and a conflict answers `409`.

**Validation errors `400`** (wire `errorCode` `BAD_REQUEST` / `VALIDATION_FAILED`, §17; the names below are the domain sentinels):
- `invalid_limit_key` — `:limitKey` not a known key
- `invalid_value` — value ≤ 0, or above `9007199254740991`
- `rps_cannot_be_unlimited` — `api_rate_limit_rps` with `value: null`
- `expires_at_in_past` — expiry before `now()`
- `reason_required` — empty or missing `reason`

**Success response `200`:** the override (`OverrideResponse`: `tenant_id`, `limit_key`, `value`, `reason`, `set_by`, `expires_at`, `record_version`, `updated_at`). The new effective set is read through ENT-I1.

**Side effects (as built):** one transaction (`RunInTx`, retried on `40P01`/`40001` up to 3 times):
1. Upsert `entitlement_overrides` (bumps `record_version` via `touch_row` trigger).
2. Insert into `entitlement_override_history` with `action='set'`.
3. Insert into `pending_audit_entries`.

After commit, `Recompute` (cause `override_change`) runs in its own transaction: snapshot upsert and `TenantEntitlementsChanged` outbox row together, then the ENT-D13 ceiling and `ent:tenant:{id}` are rewritten in Valkey. The recompute is advisory: a failure is logged and the override stands; the next recompute applies it.

**AL-5 audit entry** (§7.5):

| Field | Value |
|---|---|
| `entry_type` | `config.entitlement_override.set` (Audit LLD v0.29 taxonomy, CD-21) |
| `action` | `set` (create and update alike; as built rev 1.38, Audit Log D-32) |
| `target` | `{"type": "entitlement_override", "id": "<limit_key>"}` |
| `metadata` | As built (rev 1.38): `{"scope": "subscription", "limit_key": "<key>", "value": <new or null>, "previous_value": <prev or null, only when replacing>, "reason": "…", "expires_at": "…"}` |

#### ENT-O2 — `DELETE /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey`

**Auth:** same as ENT-O1. Optional body `{"reason": "…"}`. **Success `204`.**

**Error `404`:** `override_not_found` — no override exists for `(tenant_id, limitKey)`.

**Side effects — as ENT-O1:** one transaction deletes the `entitlement_overrides` row, inserts `entitlement_override_history` (`action='removed'`) and `pending_audit_entries`; the recompute (snapshot + outbox) follows after commit.

**AL-5 `entry_type`:** `config.entitlement_override.removed` (Audit LLD v0.29 taxonomy, CD-21). As built (rev 1.38): `action` `removed`, `source_event_type` `EntitlementOverrideRemoved`, actor `{user, <operator sub>}`, metadata `scope: "subscription"`, `limit_key`, `previous_value`, `reason`. Expiry (`override-expiry` job) writes `config.entitlement_override.expired`: actor `{service_account, …00c1}`, `action` `expired`, `source_event_type` `EntitlementOverrideExpired`, metadata `scope`, `limit_key`, `previous_value`, `expires_at`.

#### ENT-O3 — `PUT /api/v1/operator/tenants/:id/entitlements/trial-profile` (CD-6 / CD-51)

Assign or change the trial entitlement profile for a trial tenant. Only meaningful when `tenants.status = 'trial'`; the call is accepted for non-trial tenants too (the assignment is stored), but takes effect only during a trial. At conversion the profile is ignored; the purchased plan applies. A trial tenant with no assignment is on `trial_specific` (E-6).

**Auth:** `platform_operator` (`operatorRequired` on the operator route group).

**Request body:**

```json
{
  "plan_code": "pro",
  "profile":   "reduced_plan",
  "starts_at": "2026-12-01T00:00:00Z",
  "ends_at":   "2026-12-31T00:00:00Z",
  "reason":    "Strategic partner evaluation — Reduced limits for 30-day trial"
}
```

| Field | Type | Required | Description |
|---|---|---|---|
| `plan_code` | string | Yes | Plan the trial is on |
| `profile` | string | Yes | One of: `trial_specific`, `reduced_plan`, `full_plan`, `custom` |
| `starts_at` | RFC 3339 | Yes | Trial start |
| `ends_at` | RFC 3339 | Yes | Must be in the future (`400 trial_ends_at_in_past`) |
| `reason` | string | Yes | Non-empty (`400` on bind, `reason_required` from the service); recorded in the AL-5 entry (E-8) |

`record_version` is not sent: the service reads the current row and bumps it.

**Success response `200`:** the stored assignment (`tenant_id`, `plan_code`, `profile`, `starts_at`, `ends_at`, `set_by`, `record_version`, …).

**Side effects:**
1. In one transaction: upsert `tenant_trial_assignments` and insert the AL-5 entry into `pending_audit_entries`.
2. Then recompute (advisory — a failure is logged and the next event or the catalog refresh recomputes): upsert `entitlement_snapshots`, enqueue `TenantEntitlementsChanged` (`cause = trial_change`), rewrite `ent:tenant:{id}` with the new set and refresh the ENT-D13 quota ceiling, unless the set is unchanged (ENT-INV-6).

**AL-5 `entry_type`:** `config.trial_assignment.set` (CD-21). Actor `{user, set_by}`, `action` `set`, `source_event_type` `TrialAssignmentSet` (rev 1.37); target `tenant_trial_assignment`/tenant id; metadata `plan_code`, `profile`, `previous_profile` (on change), `starts_at`, `ends_at`, `reason`. **Dependency:** Audit Log's direct-write taxonomy does not yet list `config.trial_assignment.set`; until it does, platform-audit classifies the 422 as version skew and keeps the rows pending, retrying them (nothing is lost). Renamed from `config.trial_profile.set` in rev 1.37, as agreed with Audit Log (D-32, `security_3y`); it ships in `iam-audit-log` v0.6.0, and until that is deployed the rows stay pending in `platform-audit` and are delivered by its retries once it is; no requeue is needed.

#### ENT-O4 — `PUT` / `DELETE /api/v1/operator/tenants/:id/entitlements/trial-overrides/:limitKey`

Set or remove a trial-scoped numeric limit override. Only meaningful when the tenant's trial profile is `custom`. Ignored after conversion.

**Auth:** `platform_operator` (`operatorRequired` on the operator route group).

**PUT request body:**

```json
{
  "value":  5,
  "reason": "AABC Limited pilot — reduced workflow templates for 30-day custom trial"
}
```

As built (`SetTrialOverrideBody`): `value` and optional `reason`; no `expires_at` or `record_version`. `value: null` = unlimited; forbidden for `api_rate_limit_rps`.

**DELETE** — removes the trial override for `:limitKey`; `404` if no trial override exists.

**Side effects (PUT and DELETE):** one transaction upserts / deletes `trial_entitlement_overrides` and inserts `pending_audit_entries`; the recompute (snapshot + outbox, Valkey rewrite) follows after commit, as for ENT-O1.

**AL-5 `entry_type`:** `config.entitlement_override.set` / `.removed` with metadata `scope: "trial"` (Audit Log D-32; rev 1.38). Deleting trial overrides at conversion or purge writes no per-override entry.

> **As built (rev 1.38, Audit Log D-32):** trial overrides reuse `config.entitlement_override.set` / `.removed` with metadata `scope: "trial"` (no `config.trial_override.*` types), actor `{user, <operator sub>}`, `action` `set` / `removed`, `source_event_type` `EntitlementOverrideSet` / `EntitlementOverrideRemoved`, target `{trial_entitlement_override, <limit_key>}`, metadata `limit_key`, `value` (set; null = unlimited), `reason` when given. The `PUT` body is `{"value", "reason"?}` (no `expires_at` or `record_version`). Deletion of trial overrides at conversion or purge is not audited (the conversion or purge is its own audited event).

#### ENT-I3 — `POST /api/v1/internal/tenants/:id/entitlements/drawdown` (CD-55; as built rev 1.35, UM-OQ-2)

Called by Usage & Metering to record add-on tokens a tenant consumed: at a mid-month settlement before a pack expires (UM-I2, ENT-D8), at the month close, and at late re-closes. **Several calls per tenant and period are expected**; each is idempotent on its own `request_id` (deterministic UUID v5 on Usage & Metering's side).

**Auth:** mTLS caller must be `commercial-usage-metering` (principal `cluster.local/ns/commercial/sa/commercial-usage-metering`). Where Istio is enforced (staging, prod) a DENY `AuthorizationPolicy` refuses any other principal, and the app (`drawdownCallerRequired`, `USAGE_METERING_CALLER_PRINCIPAL`) answers `403` to any other caller, `x-service-token` or not (UM-OQ-3). In dev (no mesh) the variable is unset and any admitted internal caller may call ENT-I3.

**Request body** (`RecordDrawdownBody`, `dto.go`):

```json
{
  "limit_key":       "llm_token_quota_monthly",
  "tokens_consumed": 750000,
  "period_start":    "2026-11-01T00:00:00Z",
  "request_id":      "6f1c2a9e-5b7d-5e3a-9c41-2d8f0b7a1e55"
}
```

| Field | Type | Required | Description |
|---|---|---|---|
| `limit_key` | string | Yes | A known limit key; in practice `llm_token_quota_monthly` |
| `tokens_consumed` | integer > 0 | Yes | Add-on tokens consumed, as computed by Usage & Metering (stored as `tokens_requested`) |
| `period_start` | RFC 3339 timestamp | Yes | Start of the period or segment the tokens belong to (month start, or the conversion moment, ENT-D13e). Used for the ENT-D13a `Sc` window |
| `request_id` | UUID | No (always sent by Usage & Metering) | Idempotency key. `400` if not a UUID |

**Processing — FIFO drawdown:**
1. If `request_id` was already recorded for the tenant → return the recorded request (`201`, same body), no new draw (ENT-INV-3, QAD-1). A concurrent call with the same `request_id` that passes this check loses on the unique index in step 5, rolls back, and also returns the recorded request. If the loser fails first on a pack's `record_version` (CONC-1), it returns the recorded request when one is recorded for the `request_id`, otherwise the `409 optimistic_lock_conflict` stands (rev 1.62).
2. Load the tenant's `active` packs for `limit_key` with `remaining_tokens > 0`, ordered by `expires_at ASC NULLS LAST, created_at ASC` (soonest-expiring first).
3. Draw sequentially: subtract from each pack's `remaining_tokens` until `tokens_consumed` is covered or the packs are exhausted; a pack drawn to 0 becomes `consumed`.
4. If total available `remaining_tokens` < `tokens_consumed` → drain every active pack to zero and record the **uncovered amount** as a shortfall (ENT-D9): `shortfall_tokens = tokens_consumed − covered`. Never an error and never a negative balance, but never silent either: in the same transaction insert a `quota_addon_shortfalls` row (`status = open`), and after commit increment the shortfall metrics (§11.2). As built (rev 1.62): no `billing.token_addon.drawdown_shortfall` audit entry is written; no code and no feature flag produce it. A failed QAS-7 repeat count fails the drawdown with that error, and the transaction rolls back. Then apply the ENT-D11 policy in the same transaction: first set `escalated` per QAS-7; then, if the shortfall is **not escalated** and `shortfall_tokens` ≤ `SHORTFALL_TOLERANCE_TOKENS` **and** ≤ `SHORTFALL_TOLERANCE_PCT` % of `tokens_consumed` (the reported consumption), resolve it as `accepted_loss` (`auto_accepted = true`, `resolved_by` = `commercial-system`) and add a `billing.token_addon.shortfall_resolved` audit row when `FEATURE_AUDIT_SHORTFALL_RESOLVED` is on (default off, see the note below). An escalated shortfall is never auto-accepted (ENT-D12). Above tolerance it stays `open`. The alerts `CommercialEntitlementsAddonShortfall` and `CommercialEntitlementsAddonShortfallEscalated` fire on it (§11.3, rev 1.52).
5. In one transaction (`RunInTx`): update the packs (optimistic lock, CONC-1), insert the `quota_addon_drawdown_requests` row and one `quota_addon_drawdowns` ledger row per pack drawn, and the shortfall row if any.
6. After commit: drawdown and shortfall metrics; recompute the effective set (advisory: a failure is logged, the drawdown stands), which writes the snapshot, enqueues `TenantEntitlementsChanged` and rewrites the ENT-D13 ceiling. **In the server the recompute runs in the background** (rev 1.44, UM U-3), bounded at 30 s and detached from the request, so the `201` answers once the drawdown commits and does not wait on IAM (the I-17 read and, on a plan-cache miss, the Catalog read each have a 10 s timeout). The ceiling is unchanged by a drawdown (the pack balance in `V` falls by the amount the covered sum `Sc` rises), so a late or lost recompute only delays `addon_balance` on ENT-I1; the next recompute for the tenant catches up. Inside a caller's transaction the recompute stays inline.

> **As built (rev 1.45):** the shortfall policy in step 4 (escalation, tolerance auto-accept) is applied when the shortfall row is built (`buildShortfall`): within tolerance and not escalated it is `resolved` as `accepted_loss`, `auto_accepted`, owner `commercial`, by the commercial system; otherwise `open`. The `billing.token_addon.shortfall_resolved` AL-5 entry for the auto-acceptance is written in the drawdown's transaction behind `FEATURE_AUDIT_SHORTFALL_RESOLVED` (off until Audit Log registers the type).

**Success response `201`** (`DrawdownResponse`):

```json
{
  "id":              "0b7e…",
  "tenant_id":       "a1b2c3d4-0001-0001-0001-000000000001",
  "limit_key":       "llm_token_quota_monthly",
  "tokens_consumed": 750000,
  "period_start":    "2026-11-01T00:00:00Z",
  "request_id":      "6f1c2a9e-5b7d-5e3a-9c41-2d8f0b7a1e55",
  "recorded_at":     "2026-12-01T00:00:07Z"
}
```

`tokens_consumed` in the response is the **covered** amount (drawn from packs); `id` is the request's id. Errors: `400` (validation, unknown `limit_key`, bad `request_id`), `401`/`403` (caller), `409 optimistic_lock_conflict` (a concurrent change to a pack; retry with the same `request_id`), `503` (database unavailable; retry with the same `request_id`). Unknown paths answer `404 ROUTE_NOT_FOUND` and wrong methods `405 METHOD_NOT_ALLOWED`.

#### ENT-O5 — `/api/v1/operator/tenants/:id/entitlements/addons` (CD-55)

Operator management of a tenant's add-on packs. **Auth:** `platform_operator` (`operatorRequired`).

| Method & path | Behaviour |
|---|---|
| `POST …/entitlements/addons` | Grant a pack. Body (`AddAddonBody`): `limit_key` (required), `total_tokens` (> 0, required), `reason` (required), `expires_at` (optional, must be in the future; omitted = no expiry). `201` with the pack (`AddonResponse`). In one transaction: insert `quota_addons` and AL-5 `billing.token_addon.granted`; then recompute |
| `DELETE …/entitlements/addons/:addonId` | Remove an unused pack. Body `{"reason": "…"}` (required). Allowed only for an `active` pack from which nothing was drawn (`remaining_tokens + refunded = total_tokens`; refunds are not use, ENT-D16), else `409` (`pack_partially_used`). Marks it `revoked`, writes AL-5 `billing.token_addon.revoked`, recomputes. `204` |
| `GET …/entitlements/addons` | List the tenant's packs |
| `GET …/entitlements/addons/drawdowns` | List the tenant's drawdowns |

The earlier design's `action` enum (`add`, `goodwill`, `migration_adjustment`, `remove_unused`, `reverse_duplicate`), `billing_ref` on operator grants and the default 12-month expiry were dropped in rev 1.51; the routes above are the specification. Until TGT-2 is built, an ENT-D11 `entitlement_correction` links its ENT-O5 grant only through the ENT-O7 `disposition_ref`.

**Target (rev 1.51) — owner: Commercial Entitlements with Audit Log; trigger: the next ENT-D11 work (TGT-2, §16.1).** `POST …/entitlements/addons` takes an optional `shortfall_id`; a shortfall of another tenant or one already resolved is rejected, and the grant writes AL-5 `config.quota_addon.corrected` carrying the `shortfall_id` in its transaction, so the correction is linked from both sides. Audit Log must register `config.quota_addon.corrected` first; until it does, platform-audit keeps the rows pending (version skew).

#### ENT-O6 — `GET /api/v1/operator/quota-addon-shortfalls` (ENT-D9)

Cross-tenant list of add-on drawdown shortfalls for operations review, newest first. Runs as the app role through `list_shortfalls_all_tenants`, the `SECURITY DEFINER` function of migration 000011 (§4): no tenant is bound and the server holds no BYPASSRLS pool (rev 1.45, UM S-5). One tenant's list stays at `GET /api/v1/operator/tenants/:id/entitlements/addons/shortfalls` (path tenant bound by `tenantIDGate`, RLS-scoped; `status` filter; a JSON array).

**Auth:** `platform_operator` (`operatorRequired` on the operator route group).

**Query:** `status` (`open` \| `under_review` \| `resolved`, default `open`), `cursor` (the previous page's `next_cursor`), `limit` (1–200, default 50). The design's `min_shortfall_tokens` and `period_start` filters were dropped in rev 1.51.

**Response `200`:** `{"items": [ShortfallResponse], "next_cursor": string | null}`; `next_cursor` is `null` on the last page. Each item: `id`, `tenant_id`, `drawdown_id`, `limit_key`, `requested`, `available`, `shortfall`, `status`, `resolution`, `disposition_owner`, `disposition_by`, `disposition_ref`, `reason`, `auto_accepted`, `escalated`, `record_version`, `created_at`, `updated_at`, `resolved_at`.

#### ENT-O7 — `PATCH /api/v1/operator/tenants/:id/quota-addon-shortfalls/:shortfall_id` (ENT-D9)

Moves a shortfall above tolerance to `under_review` or `resolves` it under the ENT-D11 policy. Every resolution is audited and linked to the shortfall.

**Auth:** `platform_operator` (`operatorRequired` on the operator route group). The resolver is the operator's Keycloak `sub` from `x-user-id`; it is stored as `disposition_by` and is the AL-5 actor. A request without `x-user-id` (missing or empty) answers `401 UNAUTHORIZED` from the platform gateway-identity middleware (`ProtectedMiddlewares`) before the handler; an `x-user-id` that is not a UUID answers `403 FORBIDDEN` (rev 1.63). Headers: `If-Match: <record_version>` (required; `3`, `"3"` or `W/"3"`; the response's `ETag` is the new version). `Idempotency-Key` is not stored: a retried resolve answers `409 shortfall_already_resolved` (a resolved shortfall is never reopened), and a retried `under_review` answers `409 optimistic_lock_conflict` (its version moved), so a retry never applies twice.

**Request body:**

```json
{
  "status": "resolved",
  "resolution": "metering_correction",
  "disposition_ref": "8a4f0c2e-6d1b-5e7a-9c3f-2b8d4e6f1a90",
  "reason": "Late usage records double-counted; Usage & Metering corrected the period"
}
```

| Field | Rule |
|---|---|
| `status` | `under_review` or `resolved` |
| `resolution` | Required when `status = resolved`: `accepted_loss` (Commercial accepts the loss), `entitlement_correction` (Entitlements corrected the balance with ENT-O5), `metering_correction` (Usage & Metering corrected the period), `billing_escalation` (Commercial escalated to Billing) |
| `disposition_ref` | Required for `entitlement_correction`, `metering_correction` and `billing_escalation`: the ENT-O5 correction id, the Usage & Metering `correction_id` (a UUID v5 from UM-O4), or the Billing case / adjustment reference. Free text: no format check, so any of these is accepted |
| `reason` | Required, non-empty |

**Responses:** `200` with the updated record; `404 shortfall_not_found`; `409 optimistic_lock_conflict`; `409 shortfall_already_resolved`; `400 validation_failed`.

**Transaction:** update the row (setting `disposition_owner` from the resolution; `record_version` + 1), insert `pending_audit_entries` (`billing.token_addon.shortfall_resolved`, actor the operator, target `{quota_addon_shortfall, <id>}`, metadata resolution, owner, `disposition_ref`, reason, token counts) when the status becomes `resolved`, behind `FEATURE_AUDIT_SHORTFALL_RESOLVED` (off until `iam-audit-log` v0.6.0, which registers the type at `security_3y`, is deployed in the environment; Audit Log reply of 1 Dec 2026). No balance or usage change happens here: a balance correction is an ENT-O5 grant (with `shortfall_id` once TGT-2 is built; until then linked through `disposition_ref`), a usage correction is made in Usage & Metering, a billing escalation in Billing. **Recompute:** only after `entitlement_correction`, so the effective set and ceiling reflect the ENT-O5 correction; the other resolutions change nothing in Entitlements and make no IAM call (UM S-3). Additional errors: `400 disposition_ref_required`; `400 reason_required`; `400 invalid_action` (status not `under_review`/`resolved`, unknown resolution, or a resolution with `under_review`); `404` also when the shortfall belongs to another tenant than `:id`. (rev 1.45)

---

## 6. Caching Design

### 6.1 Valkey cache

| Key pattern | TTL | Content | Eviction |
|---|---|---|---|
| `ent:tenant:{tenant_id}` | 5 min (`effectiveSetTTL`) | Serialised `domain.EffectiveSet` | Written (not evicted) after every recompute that writes a snapshot, and on an ENT-I1 snapshot read (warm). Deleted only when the tenant is forgotten (`ForgetTenant`, F1) |
| `ent:plans:{plan_code}` | 10 min (`planTTL`) | Serialised `domain.Plan` | Deleted on `PlanCatalogChanged` for that plan, then rewritten by `RefreshPlan` (also the catalog-refresh job and the operator refresh route) |
| `quota:tenant:{tenant_id}:llm_token_quota_monthly` | 32 days (`quotaCeilingTTL`) | **Authoritative** Gateway token ceiling (ENT-D13, UM-OQ-1); this service is its only writer. It is read by the Rate Limit Service for atomic `INCR` enforcement and read back by Usage & Metering. **Value (ENT-D13a, built 1.31):** `V + Sc`, an integer, or the sentinel `unlimited` (ENT-D13c) | **Set** by every recompute that writes a snapshot. **Refreshed** (`SET NX` + `EXPIRE`: restores a missing key, extends the TTL, never replaces the value) by a no-op recompute outside a transaction (R-1). **Rewritten** (`SET`, which also renews the TTL) for every tenant with a snapshot that is not offboarded by the monthly `quota-reset` job (ENT-D13b). **Deleted** when Core no longer knows the tenant after an offboard or purge (`ForgetTenant`, F1) |
| `quota:usage:{tenant_id}:llm_token_quota_monthly:{period}` | Set by the Rate Limit Service, which writes the key (Usage & Metering asks for ≥ 7 days after period end); Entitlements sets none | Running usage counter; atomically incremented by the Rate Limit Service per request, which is the only writer of increments (ENT-D13) | Month-keyed, so a new month starts from an empty key. Deleted for the tenant's current month at conversion if Product decides to reset (ENT-D13e, `FEATURE_CONVERSION_RESET`). Deleted for month **M−2** by the monthly `quota-reset` job (UM-OQ-6: month M−1 stays readable for Usage & Metering's final sample and late re-closes) |

Snapshot and plan keys use `SET key value EX ttl` via `go-redis/v9`. The ceiling key uses `SET` (or `SET NX` + `EXPIRE` to refresh). TTLs are constants in `valkey/cache.go`, not configuration. This service does not write usage counter keys: the Rate Limit Service creates and increments them (and sets their TTL); `quota-reset` only deletes month M−2 (UM-OQ-6). No sliding TTL on any key — absolute expiry only.

**Token ceiling requirements (ENT-D13a–e; UM-OQ-1; built in rev 1.31, ENT-D13e behind `FEATURE_CONVERSION_RESET`, on since rev 1.43).** Since UM-OQ-1 the ceiling is the enforced number, so it is no longer an advisory projection.

| ID | Requirement |
|---|---|
| ENT-D13a | **Value = `V + S`.** `V` = the ENT-I1 `llm_token_quota_monthly.value`: the plan, override or trial-profile base plus the remaining add-on balance. Promotional adjustments arrive as overrides, so they are already in `V`. `S` = Σ `tokens_drawn` (the covered amount) of `quota_addon_drawdowns` with `period_start` = the open UTC calendar month. **Why `+ S`:** a drawdown lowers the balance, and therefore `V`, but the Rate Limit Service's counter still holds the drawn tokens. Without `+ S`, a mid-period settlement (ENT-D8 via Usage & Metering UM-I2) drops the ceiling below the tenant's entitlement for the rest of the month. A close-of-month drawdown carries the closing month's `period_start`, so it never enters the new month's `S`. Usage & Metering LLD §8.5, D-11, UM-OQ-15. Usage & Metering's expected value uses the same covered amount (its `Sc`, LLD 0.2 §8.5), so a shortfall (ENT-D9) is not a mismatch. **Built:** `domain.TokenCeiling`, `service.ComputeTokenCeiling`, `DrawdownRepository.SumCoveredInWindow`; if `Sc` cannot be read the write is skipped rather than publishing `V` alone. Note: mid-period settlements need several drawdowns per period. The as-built code allows that (idempotent on `request_id`), but QAD-1's `UNIQUE (tenant_id, period_start)` does not; the reconciliation is Usage & Metering UM-OQ-2 |
| ENT-D13b | **Rewrite triggers.** The ceiling is rewritten (`SET`, not `SET NX`) after the commit of every recompute caused by: subscription start, plan change, add-on purchase / refund / expiry, add-on drawdown (ENT-I3), trial conversion, renewal, override or entitlement correction (ENT-O1–O5), state change, and catalog refresh. At **month rollover** `quota-reset` rewrites every snapshot tenant's ceiling from the latest committed snapshot as `V + Sc` (Sc is computed, not assumed 0; at the rollover the new month's add-back is normally empty, so the ceiling is `V`). The close drawdown's recompute then lowers `V`. The R-1 refresh (`SET NX` + `EXPIRE`) stays for TTL only and never replaces a value. An ENT-I1b internal recompute that changes nothing (cause `manual_recompute`) `SET`s the ceiling from the latest snapshot instead of refreshing it, so it repairs a value left stale by a failed write (as built rev 1.62 (16)); every other no-op keeps the refresh. That `SET` uses the snapshot the recompute read before deciding it was a no-op, so a concurrent recompute that commits a newer snapshot and `SET`s its ceiling in between can be overwritten with the older value; the next recompute that writes, or the next ENT-I1b, repairs it (as built rev 1.62). |
| ENT-D13c | **Explicit unlimited.** A `null` (unlimited) token quota is written as the string sentinel `unlimited`, which is refreshed like any value. Today `SetQuotaCeiling(nil)` runs `DEL` (`internal/adapter/outbound/valkey/cache.go:196`) and `RefreshQuotaCeiling` does nothing for `nil`. Under fail-closed (ENT-RISK-1) that refuses every unlimited tenant. `DEL` remains only for a gone tenant (`ForgetTenant`, F1). Must ship **before** the Rate Limit Service turns fail-closed on (UM-OQ-14) |
| ENT-D13d | **Not best-effort.** CACHE-1 no longer applies to this key. A failed ceiling write is retried with backoff (3 attempts in-request, then on the next recompute or refresh run), counted in `commercial_entitlements_quota_ceiling_writes_total{outcome}`, and alerted (`CommercialEntitlementsQuotaCeilingWriteFailing`, §11.3). The 32-day TTL stays as a garbage-collection bound for gone tenants. R-1's monthly refresh keeps stable tenants well inside it. The rate-limit Valkey must run `maxmemory-policy noeviction` (AI team), because an evicted ceiling refuses the tenant. ENT-RISK-3 (write before inbox commit) still applies, and Usage & Metering's read-back detects its effect |
| ENT-D13e | **Conversion counter reset is Entitlements'.** Product decided that conversion resets the counters (P-6 / E-7, Option B, 30 Nov 2026; HLD v0.73 §17.17). Under `FEATURE_CONVERSION_RESET` (default `true`, rev 1.43; Usage & Metering holds the same value), the `TenantConverted` handler deletes `quota:usage:{tenant}:llm_token_quota_monthly:{YYYY-MM}` and rewrites the ceiling with `S = 0`, as offered under PF-2. Who resets is settled (UM-OQ-1); whether to reset is settled (P-6). `false` is the rollback state, set in both services together |

### 6.2 Read path — ENT-I1

```
Request arrives
    │
    ▼
Valkey GET ent:tenant:{id}
    │ HIT ──────────────────────────────────────► return cached response (p99 < 5 ms)
    │ MISS
    ▼
Postgres SELECT entitlement_snapshots WHERE tenant_id = ?
    │ HIT ──────── SET Valkey (5 min) ─────────► return snapshot
    │ MISS (no snapshot yet, or purged)
    ▼
404 NOT_FOUND (a read never computes; rev 1.49)
```

### 6.3 Cache consistency guarantees

- **Override mutation (ENT-O1/O2/O3/O4/O5):** the recompute after commit rewrites `ent:tenant:{id}` with the new set (best-effort). If that write fails, the TTL (5 min) is the staleness bound. The `version` field in the response allows callers to detect staleness.
- **Event-driven recompute:** Consumer processes event → recomputes → upserts snapshot → rewrites the Valkey key. All within the consumer's message processing before SQS `ack`.
- **Cold start:** If Valkey is unavailable, the service falls back to Postgres snapshot directly. If Postgres is unavailable the read fails (`500`/`503`). A missing snapshot is `404 NOT_FOUND`, not `503`.
- **Enforcement ceiling key (ENT-D13, authoritative since UM-OQ-1; target behaviour ENT-D13a–d, §6.1):** Set post-commit by every recompute that writes a snapshot. To stop a stable tenant losing it to the 32-day TTL (R-1, ENT-RISK-1), a no-op recompute that is **not** inside a transaction **refreshes** it with `SET NX` + `EXPIRE`, which restores a missing key and extends the TTL but never replaces an existing value, so a refresh from an older snapshot cannot overwrite a newer ceiling (in inbox join mode the snapshot read may be the transaction's own uncommitted write, ENT-RISK-3, so it is skipped there); the monthly `quota-reset` job rewrites the ceiling of every tenant that has a snapshot with a plain `SET` (ENT-D13b, `cmd/reconciler/jobs/quota_reset.go`). Tenants Core no longer knows have their snapshot and ceiling deleted (F1), so they are not refreshed. If a set fails (ENT-D13d, built 1.31: retried 3× in the adapter, counted, and alerted; CACHE-1 does not apply to this key), the stale value stays until the next recompute that writes; refreshes do not correct a stale value, only a missing one. As built (rev 1.62 (16)), an ENT-I1b internal recompute also corrects a stale value: when it changes nothing it `SET`s `V + Sc` from the latest snapshot (outside a transaction only); every other no-op still only refreshes. A recompute that writes a *new* set inside an inbox transaction can still put the key ahead of Postgres if that transaction rolls back (ENT-RISK-3).
- **Usage counters at rollover (ENT-D13):** No reset is written. Counters are month-keyed (`…:{YYYY-MM}`), so the new month starts from an empty key the Rate Limit Service creates. `quota-reset` deletes month M−2 so month M−1 stays readable for Usage & Metering (UM-OQ-6). `Cache.ResetUsageCounter` was removed (EN-B 1, rev 1.35). The reset is retried on the next recompute cycle.

### 6.4 Postgres snapshot — `entitlement_snapshots`

The snapshot is the durable fallback. It is upserted by every compute that changes the set (ENT-INV-6), whether triggered by a mutation, an event, ENT-I1b or the reconciler; a read never computes. It is **not** the source of truth — `entitlement_overrides` is. The snapshot is rebuildable per tenant by ENT-I1b `POST /api/v1/internal/tenants/:id/entitlements/recompute` (§20.1).

---

## 7. Event Architecture

### 7.1 Produced events

| Event | Topic | Trigger |
|---|---|---|
| `TenantEntitlementsChanged` | `entitlement-events` (SNS) | Every effective set recompute: override mutation, trial profile change, add-on mutation, plan change, subscription state change, catalog refresh |

**Envelope actor: `commercial-system`** (D-30, rev 1.48). A recompute is the system's own act, whatever triggered it; the triggering operator is on their own AL-5 entry. Audit Log records the event as `{service_account, 00000000-0000-0000-0000-0000000000c1}`.

**Event type on the wire: `tenant_entitlements_changed`** (UM E-1, rev 1.43). It is the envelope `type`, the SNS `EventType` message attribute and the Glue schema name. `TenantEntitlementsChanged` is the HLD's name for the event and never appears on the wire. A subscription filter is `{"EventType": ["tenant_entitlements_changed"]}`; a consumer that classifies by type maps this string. Audit Log maps it to `entitlement.tenant_changed` from `iam-audit-log` v0.6.0 and accepts only this spelling (it dropped the PascalCase key), so the wire type must not change; until v0.6.0 is deployed in an environment, events there are stored as `entitlement.unknown`. AsyncAPI 1.7.0 names the message so.

**`TenantEntitlementsChanged` payload:**

```json
{
  "tenant_id":       "3fa85f64-5717-4562-b3fc-2c963f66afa6",
  "version":         43,
  "cause":           "override_set",
  "changed_keys":    ["workflow_template_limit"],
  "previous_version": 42,
  "computed_at":     "2026-11-01T09:12:05Z"
}
```

| Field | Description |
|---|---|
| `tenant_id` | Tenant the change applies to |
| `version` | New `entitlement_snapshots.version` after recompute |
| `cause` | One of: `plan_change`, `override_change`, `addon_change`, `trial_change`, `catalog_refresh`, `billing_event`, `manual_recompute`, `tenant_lifecycle`, `shortfall_resolution` |
| `changed_keys` | Array of limit keys (`domain.LimitKey`) whose `value` or `source` changed in this recompute (e.g. `["llm_token_quota_monthly"]`). Empty array `[]` when only `state` or `trial_profile` changed and no limit values were affected. Consumers **must not** rely on this for enforcement — always call ENT-I1 for the authoritative set |
| `previous_version` | Previous version; `0` on first compute |
| `computed_at` | RFC 3339 timestamp of the recompute |

**Envelope `source`:** `commercial-entitlements` (stamped by `platform-events/v2` at publish time; matches `gincommon.Config.ServiceName`).

The payload is intentionally thin — consumers call ENT-I1 to get the full effective set. The event is a **push notification**, not a data carrier.

Schema governed by `platform-schemagov`; schema version resolved at startup by definition. CI drift-gates `api/asyncapi.yaml` against the Glue registry.

**Add-on balance changes: no bus event (BL-OQ-20, W-6/W-7).** Entitlements does not publish add-on balance change events on `entitlement-events`. Operator corrections (goodwill grants, pack revocations) and pack expiry write to `quota_addons`, trigger a snapshot recompute, and may emit `TenantEntitlementsChanged` if the effective set changes — but no add-on-specific event is produced. Audit visibility for goodwill grants, corrections, expiries and similar balance changes is provided exclusively through AL-5 audit submissions (`billing.token_addon.granted`, `billing.token_addon.revoked`, `billing.token_addon.expired`), never via the event bus.

#### 7.1.1 AWS Glue Schema Registry and `platform-schemagov`

`TenantEntitlementsChanged` is registered in the **`commercial-entitlements-events`** AWS Glue Schema Registry (one registry, one schema) under the schema name **`tenant_entitlements_changed`**, its event type, which `GlueCodec` resolves (EC-2, rev 1.42). The service uses `events.WithCodec(ValidatingCodec(GlueCodec))` for all outbound publishes; the Glue schema version is resolved once at startup by definition (`glue:GetSchemaByDefinition`) — an unregistered definition fails startup immediately.

`platform-schemagov` is a Python CLI (`schema-gov`), installed in CI (`SCHEMA_GOV_IMAGE` `platform-schemagov:0.4`; `validate-test.yml` pins v0.4.0). It is not a Go module and has no runtime dependency — it governs the schema pipeline only.

**CI pipeline (`.github/workflows/schema-registry.yml`):**

| Step | When |
|---|---|
| `schema-gov validate` | Every PR and before every registration — JSON syntax, draft-07, `additionalProperties: true` on produced payloads (open-schema), AsyncAPI↔schema coverage |
| `schema-gov diff --registry commercial-entitlements-events` | Every PR (read-only, staging registry) and before registration — fails on breaking changes |
| Register | Push to `main` (staging registry) and release published (production registry) when the schema paths change |
| `make extract-schemas` | Generates `eventbus/schemas/*.json` from `api/asyncapi.yaml`; committed; `validate-test.yml` fails on drift |
| Emit metrics | After registration — CloudWatch + logs |

**`SCHEMA_FREEZE`** — a GitHub environment variable (`staging` / `production`, not a secret) that blocks registration during release freeze windows; the job exits 1 with a clear message.

**Schema invariants:**

| # | Invariant |
|---|---|
| SCHEMA-1 | All produced event schemas use `additionalProperties: true` (open-schema model). Consumers must tolerate unknown fields — lenient deserialization required. `schema-gov` Pass 5 hard-blocks any closed schema. |
| SCHEMA-2 | Breaking changes (field removal, type narrowing, required field addition) are detected by `schema-gov diff` and fail CI on the PR that introduces them. |
| SCHEMA-3 | The committed `schemas/tenant_entitlements_changed.json` is the CI drift-gate source. The schema sync check in `validate-test.yml` fails if `api/asyncapi.yaml` and the committed JSON diverge. |
| SCHEMA-4 | An unregistered schema version fails service startup — the `GlueCodec` resolves the version by definition at boot; a missing registry entry is a hard startup error, never a silent publish failure. |

#### 7.1.2 SNS → SQS fan-out — subscriber queues

The `entitlement-events` SNS topic fans out to the following downstream consumer queues (Terraform-managed in platform infra, not in this repo). Topic and Usage & Metering queue names follow the HLD (UM-OQ-4, rev 1.40); the Glue registry is a separate resource named `commercial-entitlements-events`:

| Downstream service | Queue | Events consumed | Purpose |
|---|---|---|---|
| Usage & Metering | `entitlement-usage-q` | `TenantEntitlementsChanged` | Re-read ENT-I1; render the API budget / rate and the model allow-list; read back the token ceiling and compare it with `V + S` (no write). The Rate Limit Service does not consume this event: it reads `quota:tenant:{id}:llm_token_quota_monthly` from Valkey on every request (ENT-D13) |
| Tender Service | `entitlements-tender-q` | `TenantEntitlementsChanged` | Evict its local entitlement cache for the tenant; re-check `concurrent_tender_limit` on the next assignment (CD-33; ENT-D2 closed 27 Nov 2026) |

Each queue has a DLQ (`<queue>-dlq`, `maxReceiveCount: 5`). SNS filter policies match the `EventType` message attribute `tenant_entitlements_changed` only (`{"EventType":["tenant_entitlements_changed"]}`), the type on the wire; `TenantEntitlementsChanged` never appears on the wire and would match nothing. Each consumer receives only this event type.

> **Workflow subscriber queues (W-3/W-4):** not needed at Phase 1. The Workflow services refresh their local cache on TTL expiry (≤ 2 min) and do not subscribe to this SNS topic. If a subscriber queue is added in future, the Workflow team will request it; Commercial and Workflow will agree on a single name at that time.

### 7.2 Consumed events

| Queue | Event | Action |
|---|---|---|
| `billing-entitlements-q` | *(all four types)* | Messages may be Glue-framed (18-byte header + `dataschema`/`schema_id`); every consumer strips the header with `GlueDecodeCodec` (B-1), then validates the payload against the queue's consumed schema — a violation is dead-lettered on first delivery (B-4). The SNS subscription filter must admit all four types (B-6) |
| `billing-entitlements-q` | `TenantPlanChanged` | Decode `{tenant_id, plan, previous_plan, direction?, effective_at, billing_ref, billing_subscription_id?}` (Billing `tenant_plan_changed.json`); re-read I-17, recompute (cause `billing_event`), emit `TenantEntitlementsChanged`. Core applies the same event on `billing-orgm-q`, unordered with this queue, so this read may see the old plan — Core's `TenantStateChanged` relay settles it (row below, B-3). A payload that does not decode is dead-lettered (B-5) |
| `billing-entitlements-q` | `TenantSubscriptionCancelled` | Decode `{tenant_id, cancelled_at, reason}`; recompute; state → `grace_period` (or `suspended` once IAM suspends the tenant) per §8.5. Same ordering note as above |
| `billing-entitlements-q` | `TenantReactivated` (source=billing) | Decode `{tenant_id, source, reactivated_at, previous_status?}`; recompute; state → `active`. Same ordering note as above |
| `billing-entitlements-q` | `TenantQuotaAddOnChanged` | Dispatches on `reason` enum (`purchase` \| `refund`): **purchase** — inserts `quota_addons` row, idempotent on `billing_ref`, expiry = `purchased_at` + 12 months; a `billing_ref` already held by **another tenant's** pack grants nothing, is counted in `commercial_entitlements_billing_ref_conflict_total` (alert `CommercialEntitlementsBillingRefConflict`) and acked (B-8); **refund** — reduces unused tokens of `purchase_ref` pack only, never below zero; idempotent on `billing_ref` (Billing `refund_id`) via `quota_addon_refunds`, claimed in the same transaction as the pack update — a replay changes nothing; a `refund_id` recorded for another tenant (`reason="refund_ref_other_tenant"`) or for a different purchase of the same tenant (`reason="refund_ref_other_purchase"`) applies nothing, is counted in `commercial_entitlements_billing_ref_conflict_total` and acked (F-3); `processOnce` only dedups redeliveries within the `processed_events` TTL; both paths recompute `llm_token_quota_monthly` and emit `TenantEntitlementsChanged` if the effective set changes. **Purged tenant (T-1):** when the recompute finds the tenant gone (I-17 404 with `errorCode` `TENANT_NOT_FOUND` only), a purchase forfeits this event's pack in the same transaction (status `forfeited`, AL-5 `billing.token_addon.revoked`, reason `tenant_purged`, as at purge, E-9) and the event is acked with a warning; a refund is recorded in the ledger and acked; a refund whose purchase never arrived (no pack) is acked only when I-17 answers `TENANT_NOT_FOUND`, otherwise it keeps retrying (the purchase may be late). Any other recompute error still retries |
| `tenant-entitlements-q` | `TenantIdentityProvisioned` | Recompute; provisions the initial entitlement snapshot after a new tenant realm is created |
| `tenant-entitlements-q` | `TenantSubscriptionUpdated` | Recompute; re-read I-17 on any plan or state update that doesn't yet have a dedicated event (forward-compat) |
| `tenant-entitlements-q` | `TenantConverted` | `handleOffboard`, in the inbox transaction: delete `tenant_trial_assignments` **and** `trial_entitlement_overrides` (a failure fails the inbox transaction and the event is redelivered, rev 1.50), keep `entitlement_overrides` and add-on packs; with `FEATURE_CONVERSION_RESET` record the reset and delete the month's usage counter (ENT-D13e); recompute with the paid plan and emit `TenantEntitlementsChanged` (ENT-D7, ENT-INV-7). No per-override AL-5 entry is written for the deleted trial overrides |
| `tenant-entitlements-q` | `TenantMembershipsPurged` | `handleOffboard`: forfeit all active `quota_addons` (status `forfeited`, QA-3, E-9) in the inbox transaction (a failure redelivers), purge trial data, recompute |
| `tenant-entitlements-q` | `TenantSuspended` | Recompute; state → `suspended` |
| `tenant-entitlements-q` | `TenantReactivated` (source=operator) | Recompute; state → `active` |
| `tenant-entitlements-q` | `TenantOffboarded` | `handleOffboard`: purge trial data, recompute. I-17 hides offboarded tenants, so the recompute normally gets `TENANT_NOT_FOUND`: the snapshot is then deleted, `ent:tenant` and the ceiling key are removed (`ForgetTenant`, F1) and the event acked; no `TenantEntitlementsChanged` emitted. Previously this dead-lettered |
| `tenant-entitlements-q` | `TrialExpired` | Recompute; if not converted → state → `suspended` |
| `catalog-entitlements-q` | `PlanCatalogChanged` | Delete Valkey `ent:plans:{code}`; re-read the plan (`RefreshPlan`, CAT-I2a); start `CatalogFanoutWorkflow` (§8.6) if a Temporal starter is wired, else skip the fan-out (as built in every environment: the `catalog-refresh` job applies the change); acknowledge after the start succeeds or is skipped. `plan_catalog_cache` is not written here. **Field validation:** the event's plan identifier field is `code`, not `plan_code` — the consumer validates it against `inbound_plan_catalog_changed.json` (required `code`, `change_type`, `feature_set`, mirroring Catalog's schema with its enums left open; a non-conforming event is dead-lettered on first delivery; rev 1.50) |
| `membership-entitlements-q` | `TenantMembershipsPurged` | `handlePurge`, in the inbox transaction (a failure redelivers): forfeit all active `quota_addons` (status `forfeited`, QA-3, E-9), delete every `entitlement_overrides` row with a `removed` history row and AL-5 entry each (reason `tenant purged`), and delete the trial assignment and trial overrides; then recompute once. Core's I-17 normally answers `TENANT_NOT_FOUND` for a purged tenant: the recompute is skipped with a WARN and `ForgetTenant` deletes the snapshot, `ent:tenant:{id}` and the ceiling key (F1); no `TenantEntitlementsChanged` is emitted (§15.2 as built, rev 1.62 point (4)) |
| `membership-entitlements-q` | `TenantStateChanged` | Published by iam-org-membership via transactional outbox after its commit, with `cause` = the source event type — an I-17 read on receipt is safe (E-3, EVT-10). Recompute with current I-17 state when: `cause` = `TrialReactivated` (cause `tenant_lifecycle`); `cause` ∈ {`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue`} (cause `billing_event`) — **Billing-originated changes do not arrive on `tenant-entitlements-q`**; this relay is the recompute that settles them after Core applies Billing's event (B-3); or `plan`/`status` changed for any other cause. Anything else is acked. A recompute that changes nothing writes nothing (ENT-INV-6). `TenantPaymentPastDue` is not consumed from `billing-entitlements-q`; its effect arrives only through this relay. If the recompute finds the tenant gone (I-17 404 `TENANT_NOT_FOUND`), the event is acked with a WARN, as for a purged tenant (T-1); the purge event drops the snapshot. |

### 7.3 Outbox pattern

Every `TenantEntitlementsChanged` publish is written to `outbox_events` in the **same transaction** as the snapshot upsert. `outbox.Runner` drains to SNS asynchronously:

- Poll interval: `OUTBOX_POLL_INTERVAL` (library default 5 s; Helm `500ms`)
- Batch size: `OUTBOX_BATCH_SIZE` (default 50)
- Max attempts: `OUTBOX_MAX_ATTEMPTS` (default 5)
- Prune published after: `OUTBOX_RETENTION_DAYS` (8), by the `outbox-prune` reconciler job

After the last failed attempt the row moves to `outbox_dead_letters` and `CommercialEntitlementsOutboxDeadLetters` fires (§20.2).

### 7.4 Inbox / dedup pattern

All consumers use `pkg/inbox Store.Process` keyed on `(consumer, event_id)` via `processed_events` table. If `Process` returns `ErrAlreadyProcessed` the message is `ack`'d immediately without reprocessing. The `processed-events-prune` reconciler job (daily) removes entries older than `PROCESSED_EVENTS_TTL_DAYS` (8).

### 7.5 Audit delivery pattern

`pending_audit_entries` is drained by `auditoutbox.Runner` from the **`platform-audit`** library (`internal/adapter/outbound/auditrecorder/recorder.go` configures it; `cmd/server` runs it on the app pool when `AUDIT_LOG_BASE_URL` is set). With the library defaults (the service sets no `AUDIT_DELIVERY_*` values) the runner polls every **5 s**, claims rows with `FOR UPDATE SKIP LOCKED`, POSTs to AL-5 `POST /api/v1/internal/audit-entries` (batch size 50), and applies **exponential backoff starting at 2 s doubling to 5 min ±20% jitter** (`Retry-After` header honoured). After **50 failed attempts** the row parks and `PlatformAuditEntriesParked` fires (platform-audit rules, §11.3); no auto-expiry — requires operator investigation.

**Configuration required (platform-audit adoption):**

| Env var | Value |
|---|---|
| `AUDIT_LOG_BASE_URL` | `http://iam-audit-log.iam.svc.cluster.local:8080` (Helm default, all environments; empty disables delivery and entries accumulate) |
| Source service | `commercial-entitlements` (`auditrecorder.SourceService`, set in code on the client and on every entry) |
| Caller domain | `commercial` (`audit.CallerDomainCommercial`, set in code): `x-tenant-roles: commercial-system`, `x-user-id 00000000-0000-0000-0000-0000000000c1` (D-25) |

**Database grants (000012, rev 1.48):** the runner drains `pending_audit_entries` on the server's app pool, so `commercial_entitlements_app` holds `SELECT, INSERT, UPDATE, DELETE` on it; `auditoutbox.NewRunner` checks this from the catalog and refuses to start otherwise. The table has no RLS.

**Unknown entry type:** Audit Log answers `422 UNKNOWN_ENTRY_TYPE` for a type its deployed release does not register. platform-audit treats it as version skew: the row stays pending and is retried (up to every 5 min) without spending its attempt budget, so it is delivered once the release that registers the type is deployed. Nothing parks and no requeue is needed.

**Admission probe:** the runner calls `audit.Client.Probe()` once when it starts; the answer is not checked and does not stop startup. A not-admitted principal shows as `401`/`403` delivery outcomes (`not_admitted`) and the backlog alert.

**NetworkPolicy:** egress to `iam-audit-log.iam.svc.cluster.local:8080` required (namespace `iam`).

**Idempotency key:** a UUID v5 over the natural key of the change, computed in the service at enqueue (`override_audit.go`, `addonAuditKey`, …); sent as `Idempotency-Key` header on AL-5. Safe to retry on network errors.

### 7.6 AsyncAPI contract

The event contract lives at `api/asyncapi.yaml` (AsyncAPI 3.0 source of truth for `TenantEntitlementsChanged`). It is served at `GET /asyncapi.yaml` (embedded via `//go:embed asyncapi.yaml` in `api/embed.go`; the `/asyncapi` viewer only when `DOCS_ENABLED=true`). The file is the single authoring source; `schema-gov extract` generates `schemas/tenant_entitlements_changed.json` from it, which is committed and drift-gated in CI.

**Key contract settings in `asyncapi.yaml`:**

| Setting | Value | Reason |
|---|---|---|
| `additionalProperties` | `true` on all produced schemas | Open-schema model — consumers must tolerate unknown fields |
| Consumer tolerance | Implied by `additionalProperties: true`; the file has no `x-forward-compatibility` extension | Downstream consumers are required to ignore unknown fields |
| `info.version` | `1.8.0` (semantic, independent of LLD version) | Minor bump for each added channel, operation or message; major bump on breaking changes |
| Consumed schemas | `additionalProperties: true`; validation only | Lenient on inbound — never fail on extra fields from producers |

Schema version on outbound publishes: resolved from Glue at startup via `glue:GetSchemaByDefinition` and embedded as the 18-byte Glue wire header on every SNS message. Consumers decode with `GlueDecodeCodec` from `platform-events/v2`.

### 7.7 Event invariants

| # | Invariant |
|---|---|
| EVT-1 | **Write + event are atomic.** Every snapshot recompute and its `TenantEntitlementsChanged` outbox row are committed in the same `RunInTx`. No event without its state change; no committed state change without its event. |
| EVT-2 | **At-least-once publish; exactly-once at the consumer.** The outbox runner is at-least-once (re-publishes after a crash before marking `published`). Consumers dedup on `processed_events (consumer, event_id)` via `pkg/inbox Store.Process` (IDEMP-2). |
| EVT-3 | **Consumer dedup has a bounded window (8-day retention).** Redelivery within 8 days is deduped by `processed_events`. Beyond the window, every handler with a non-idempotent write must carry its own business-key guard: Billing purchase → `quota_addons.billing_ref` (B-8); Billing refund → `quota_addon_refunds.billing_ref` (F-3); drawdown → `(tenant_id, request_id)` on `quota_addon_drawdown_requests`. Recomputes are backstopped by `source_record_version` (ENT-INV-1) and ENT-INV-6. A DLQ redrive older than `PROCESSED_EVENTS_TTL_DAYS` is safe only because of these guards — a new non-idempotent handler must add one. |
| EVT-4 | **`processed_events` dedup claim is the first statement in the consumer's transaction.** A concurrent duplicate blocks on the row lock and is then skipped (`ErrAlreadyProcessed`). An error rolls back the claim — the event is retried. |
| EVT-5 | **Outbox dead letters require human intervention and trigger paging.** After `OUTBOX_MAX_ATTEMPTS` (5) the row moves to `outbox_dead_letters`, counted in `platform_dlq_messages_total{operation="outbox_publish"}`, and `CommercialEntitlementsOutboxDeadLetters` fires (critical). Manual replay: platform-events `outbox.Runner.ReprocessDeadLetters` (no HTTP route). |
| EVT-6 | **No self-consumption.** This service produces `TenantEntitlementsChanged` on `entitlement-events` and never consumes that topic itself. Produce and consume sets are disjoint. |
| EVT-7 | **`TenantEntitlementsChanged` is a push notification, not a data carrier.** The payload carries only `tenant_id`, `version`, `cause`, `changed_keys`, `previous_version`, `computed_at`. Consumers call ENT-I1 for the full effective set — they must never derive enforcement decisions from the event payload alone. |
| EVT-8 | **Catalog refresh is fan-out safe.** Only tenants on the changed plan are recomputed, and an unchanged tenant writes nothing (ENT-INV-6). As built this is the hourly `catalog-refresh` reconciler job (option A, ENT-RISK-4), paged, sequential, marking the plan applied only when every recompute succeeded; the `CatalogFanoutWorkflow` Temporal path (ENT-D1) runs only where Temporal is configured, which no environment is yet (target TGT-1). See §8.6. |
| EVT-9 | **`TenantMembershipsPurged` forfeits all add-on packs.** Every `active` pack becomes `forfeited` with a zero balance in the purge (inbox) transaction, on whichever queue the event arrives; a failed forfeiture fails the transaction so the event is redelivered. The recompute that follows treats `tenant_not_found` from I-17 (Core no longer knows the purged tenant) as done, so it cannot roll the forfeiture back; packs are locked in drawdown FIFO order to avoid deadlocking a concurrent drawdown. No drawdown or expiry path acts on a forfeited pack (both read only `active` packs). `TenantConverted` and `TenantOffboarded` never forfeit (P-5). |
| EVT-10 | **`TenantStateChanged` from iam-org-membership resolves the I-17 read race on conversion revert (E-3).** O&M publishes `TenantStateChanged` via transactional outbox *after* its own DB commit. Entitlements subscribes on `membership-entitlements-q` and recomputes when `cause` is `TrialReactivated` (an I-17 call after receipt observes the post-revert `trial` state), when `cause` is a Billing subscription event (`TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated`, `TenantPaymentPastDue` — Billing-originated changes do not arrive on `tenant-entitlements-q`; this relay settles the Billing/Core race, B-3), or when plan or status changed. Anything else is acked. Snapshot upserts carry Core's tenant `record_version` as `source_record_version` and never replace a snapshot computed from a newer one, so a recompute that read I-17 before Core committed cannot overwrite the relay's result. `TenantConverted` and `TenantOffboarded` are **not** produced by iam-org-membership and must never be expected on this queue. |

---

## 8. Key Request Flows

### 8.1 ENT-I1 — Read effective entitlement set (cache hit)

```mermaid
sequenceDiagram
    participant Caller as Caller (U&M/AI C-1/Billing/W-3/W-4/Notification/Tender)
    participant Ent as Entitlements
    participant Valkey

    Caller->>Ent: GET /api/v1/internal/tenants/:id/entitlements
    Ent->>Valkey: GET ent:tenant:{id}
    Valkey-->>Ent: HIT — serialised EffectiveSetResponse
    Ent-->>Caller: 200 EffectiveSetResponse (p99 < 5 ms)
```

### 8.1b ENT-I1 — Read effective entitlement set (cache miss — snapshot fallback)

```mermaid
sequenceDiagram
    participant Caller as Caller
    participant Ent as Entitlements
    participant Valkey
    participant DB as Postgres

    Caller->>Ent: GET /api/v1/internal/tenants/:id/entitlements
    Ent->>Valkey: GET ent:tenant:{id}
    Valkey-->>Ent: MISS
    Ent->>DB: SELECT entitlement_snapshots WHERE tenant_id = ?
    DB-->>Ent: snapshot row
    Ent->>Valkey: SET ent:tenant:{id} EX 300
    Ent-->>Caller: 200 EffectiveSetResponse (p99 < 20 ms)
```

### 8.1c ENT-I1 — Read effective entitlement set (no snapshot)

A read never computes. The earlier synchronous cold compute calling Core I-17 here was dropped (rev 1.49, confirmed rev 1.51); a tenant with no snapshot gets `404` until a recompute writes one.

```mermaid
sequenceDiagram
    participant Caller as Caller
    participant Ent as Entitlements
    participant Valkey
    participant DB as Postgres

    Caller->>Ent: GET /api/v1/internal/tenants/:id/entitlements
    Ent->>Valkey: GET ent:tenant:{id} — MISS
    Ent->>DB: SELECT entitlement_snapshots — MISS (no row)
    Ent-->>Caller: 404 problem, errorCode NOT_FOUND
```

### 8.2 ENT-O1 — Set override (happy path)

```mermaid
sequenceDiagram
    participant Op as Platform Operator
    participant Ent as Entitlements
    participant DB as Postgres
    participant Valkey
    participant SNS
    participant AL5 as Audit Log AL-5

    Op->>Ent: PUT /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey
    Note over Ent: operatorRequired: platform_operator role (OP-6)
    Ent->>DB: BEGIN RunInTx
    Ent->>DB: UPSERT entitlement_overrides (touch_row bumps record_version)
    Ent->>DB: INSERT entitlement_override_history (action='set')
    Ent->>DB: INSERT pending_audit_entries
    Ent->>DB: COMMIT
    Note over Ent,DB: Recompute (advisory): I-17 + plan (Valkey or Catalog) + overrides + trial data + addons
    Ent->>DB: BEGIN; UPSERT entitlement_snapshots (version+1); INSERT outbox_events; COMMIT
    Ent->>Valkey: SET quota ceiling; SET ent:tenant:{id} (best-effort)
    Ent-->>Op: 200 OverrideResponse
    Note over Ent,SNS: async — outbox.Runner
    Ent->>SNS: TenantEntitlementsChanged → entitlement-events
    Note over Ent,AL5: async — audit drainer (every 5 s)
    Ent->>AL5: POST /api/v1/internal/audit-entries
```

### 8.3 Event consumer flow — `TenantPlanChanged`

```mermaid
sequenceDiagram
    participant Billing as Billing Service
    participant SNS
    participant SQS as billing-entitlements-q
    participant Ent as Entitlements consumer
    participant DB as Postgres
    participant Core as Core I-17
    participant Valkey

    Billing->>SNS: TenantPlanChanged
    SNS->>SQS: fan-out
    Ent->>SQS: receive message
    Ent->>DB: pkg/inbox Process(event_id, "billing-consumer")
    alt already processed
        DB-->>Ent: ErrAlreadyProcessed
        Ent->>SQS: ack (no-op)
    else new event
        Ent->>Core: GET /api/v1/internal/tenants/:id/plan-context
        Core-->>Ent: {status, plan, record_version}
        alt record_version < snapshot.source_record_version
            Note over Ent: stale event — discard
            Ent->>SQS: ack
        else fresh
            Ent->>DB: BEGIN RunInTx
            Note over Ent,DB: plan (Valkey or Catalog), entitlement_overrides, trial data, quota_addons (active)
            Note over Ent,DB: Merge → new EffectiveSet
            Ent->>DB: UPSERT entitlement_snapshots (bump version)
            Ent->>DB: INSERT outbox_events (TenantEntitlementsChanged)
            Ent->>DB: INSERT processed_events (dedup)
            Ent->>DB: COMMIT
            Ent->>Valkey: SET ent:tenant:{id}, quota ceiling
            Ent->>SQS: ack
        end
    end
```

### 8.4 Event consumer flow — `TenantQuotaAddOnChanged` (CD-55)

```mermaid
sequenceDiagram
    participant Billing as Billing Service
    participant SNS
    participant SQS as billing-entitlements-q
    participant Ent as Entitlements consumer
    participant DB as Postgres
    participant Valkey

    Billing->>SNS: TenantQuotaAddOnChanged {tenant_id, delta, reason, billing_ref, purchase_ref?}
    SNS->>SQS: fan-out
    Ent->>SQS: receive message
    Ent->>DB: pkg/inbox Process(event_id, "billing-consumer")
    alt already processed
        Ent->>SQS: ack
    else new — reason = "purchase"
        Ent->>DB: BEGIN RunInTx
        Ent->>DB: GetByBillingRef (idempotency check)
        alt billing_ref already exists
            Note over Ent,DB: idempotent replay — no insert
        else new purchase
            Ent->>DB: INSERT quota_addons (expires_at = purchased_at + 12 months, billing_ref)
        end
        Note over Ent,DB: Recompute llm_token_quota_monthly = base + SUM(remaining_tokens)
        Ent->>DB: UPSERT entitlement_snapshots (bump version)
        Ent->>DB: INSERT outbox_events (TenantEntitlementsChanged {cause:'addon_change'})
        Ent->>DB: INSERT processed_events
        Ent->>DB: COMMIT
        Ent->>Valkey: SET ent:tenant:{id}, quota ceiling
        Ent->>SQS: ack
    else new — reason = "refund"
        Ent->>DB: BEGIN RunInTx
        Ent->>DB: GetByBillingRef(tenant_id, purchase_ref) — load pack by billing_ref
        Ent->>DB: claim quota_addon_refunds row (billing_ref = refund_id; replay or conflict → no change)
        Note over Ent,DB: reduction = min(|delta|, remaining_tokens); never reduces consumed tokens
        Ent->>DB: UPDATE quota_addons (remaining_tokens -= reduction, total_tokens unchanged per ENT-D16)
        Note over Ent,DB: Recompute llm_token_quota_monthly = base + SUM(remaining_tokens)
        Ent->>DB: UPSERT entitlement_snapshots (bump version)
        Ent->>DB: INSERT outbox_events (TenantEntitlementsChanged {cause:'addon_change'})
        Ent->>DB: INSERT processed_events
        Ent->>DB: COMMIT
        Ent->>Valkey: SET ent:tenant:{id}, quota ceiling
        Ent->>SQS: ack
    end
```

**Error and edge-case behaviour (§8.4):**

| Scenario | Behaviour |
|---|---|
| Malformed `TenantQuotaAddOnChanged` payload (unmarshal failure) | Returns `fmt.Errorf(...)` → NACK → SQS retry → DLQ after max attempts. Logged at `ERROR` level. Never silently acked for financial events. |
| Non-positive `delta` on purchase event | Logged at `WARN` and silently acked (guard against bad Billing data; not financial loss). |
| `billing_ref` already exists for the **same** tenant | Idempotent replay — existing addon returned, no insert, no error. |
| `billing_ref` already claimed by a **different** tenant | `ErrBillingRefAlreadyClaimed` (insert uses `ON CONFLICT DO NOTHING`, so the inbox tx is not aborted) — logged at `ERROR`, counted in `commercial_entitlements_billing_ref_conflict_total{event_type,reason}`, alerted by `CommercialEntitlementsBillingRefConflict`, acked (not retried; nothing granted) (B-8). A same-tenant race on the same `billing_ref` is treated as a replay. |
| Recompute fails after grant/refund commit | Returns `fmt.Errorf("... event will retry: %w", err)` → NACK → retry. Grant insert is idempotent via `billing_ref`; retries are safe. **Exception — purged tenant (T-1):** if the recompute after a purchase finds the tenant gone (I-17 404 with `errorCode` `TENANT_NOT_FOUND` only), the new pack is forfeited in the same inbox transaction (status `forfeited`, AL-5 `billing.token_addon.revoked`, reason `tenant_purged`) and the event is acked with a WARN; a refund on `tenant_not_found` keeps its `quota_addon_refunds` claim and is acked; a refund with no pack is acked only on `TENANT_NOT_FOUND`. |
| Refund arrives before its purchase | `ErrAddonNotFound` from `GetByBillingRef` → error → NACK → retry (queues are not strictly ordered). |

### 8.5 Entitlement state derivation from subscription status

As built (`mapSubscriptionState`); this is the ENT-I1 `state` contract (§5.4, EC-4, rev 1.42). `read_only` is never emitted. The state is information for callers: Entitlements changes no limit by state.

| I-17 status | Entitlement `state` | Behaviour |
|---|---|---|
| `active` | `active` | Plan + override limits apply |
| `trial` | `trial` | Trial profile limits apply (ENT-INV-5) |
| `provisioning` | `provisioning` | Full access; the tenant is being created |
| `past_due` | `grace_period` | Full access; dunning banner only; all operations continue unchanged (CD-42, CD-53) |
| `cancelled` | `grace_period` | Grace period; full access, existing resources run |
| `grace_period` | `grace_period` | As above |
| `trial_expired` | `suspended` | Awaiting conversion; all operations blocked |
| `suspended` | `suspended` | All operations blocked |
| `offboarded` | `offboarded` | Served until IAM purges the tenant; then the snapshot is deleted and ENT-I1 answers `404` |
| anything else | `suspended` | Fail-safe restriction |

### 8.6 Plan-catalog fan-out — Temporal workflow (ENT-D1)

**Supported path until the target is built.** The Helm chart deploys no worker and sets `TEMPORAL_HOST_PORT` empty, so the server wires no starter: on `PlanCatalogChanged` the consumer deletes `ent:plans:{code}`, re-reads the plan (`RefreshPlan`) and skips the fan-out (`catalog: no temporal starter wired, skipping fanout`). Existing tenants get the change from the hourly `catalog-refresh` reconciler job (option A, ENT-RISK-4, §13.1), which recomputes every tenant on a changed plan sequentially on the BYPASSRLS pool. The Temporal code that exists is simpler than this section: task queue from `TEMPORAL_TASK_QUEUE` (default `ent-catalog-fanout`; no `TEMPORAL_NAMESPACE` setting, the SDK default namespace); workflow ID `ent-catalog-fanout:{plan_code}:{trigger_id}` with reuse policy reject duplicate, as in the table below; input `{PlanCode}`; `ListTenantsByPlanActivity` lists every tenant on the plan in one activity, then one `RecomputeEntitlementsActivity` per tenant is started at once (no `FANOUT_*` limits, paging or continue-as-new); activities time out at 30 s with 3 attempts; no `RecordFanoutAudit` and no fan-out metrics. Enabling it needs ENT-D10 (Temporal access) and a worker Deployment.

**Target (rev 1.51) — owner: Commercial Entitlements (+ Platform for Temporal access); trigger: ENT-D10 Temporal access granted AND a plan's tenant count exceeding what one 15-minute `catalog-refresh` run covers (~9,000 tenants at 100 ms each) (TGT-1, §16.1).** Until then the `catalog-refresh` and `override-expiry` CronJobs are the supported path. The design below (ENT-D1) is the target.

**Decision (ENT-D1, 17 Nov 2026; HLD v0.52 §5.2).** From Phase 1, `PlanCatalogChanged` is processed as a **Temporal workflow** on the platform's existing Temporal cluster (the one the Workflow services use). Only tenants on the changed plan are recomputed, through parallel activities under configurable concurrency. Sequential processing is removed; no new orchestration infrastructure is introduced.

| Element | Value |
|---|---|
| Temporal namespace | `commercial-entitlements` (`TEMPORAL_NAMESPACE`) |
| Task queue | `ent-catalog-fanout` (`TEMPORAL_TASK_QUEUE`) |
| Workflow type | `CatalogFanoutWorkflow` |
| Workflow ID | `ent-catalog-fanout:{plan_code}:{trigger_id}` — `trigger_id` is the event `id` for `PlanCatalogChanged`, or `refresh-{catalog_record_version}` when the catalog-refresh CronJob detects a change against `plan_catalog_cache`. ID reuse policy: **reject duplicate**, so a redelivered event or a second CronJob run never starts a second workflow |
| Input | `{plan_code, change_type, catalog_record_version, trigger}` (`trigger` = `event` \| `refresh`) |
| Activities | `ListAffectedTenants` (page of tenant IDs), `RecomputeTenant` (one tenant), `RecordFanoutAudit` (one AL-5 `platform_tenant` entry per run, CD-21) |
| Worker | Separate Deployment `commercial-entitlements-worker` (`cmd/worker`), scaled independently of the API pods |

```mermaid
sequenceDiagram
    participant SNS as iam-catalog-events
    participant C as catalog-entitlements-q consumer
    participant CAT as Catalog CAT-I2
    participant T as Temporal (platform cluster)
    participant W as Entitlements worker
    participant DB as entitlements DB
    participant CORE as Core I-17
    participant OB as Outbox → entitlement-events

    SNS->>C: PlanCatalogChanged {code, change_type}
    C->>C: validate schema (field `code`)
    C->>CAT: GET /api/v1/internal/plans/{code} (RefreshPlan)
    C->>C: rewrite Valkey ent:plans:{code}
    C->>T: StartWorkflow(ent-catalog-fanout:{code}:{event id})
    T-->>C: started (or AlreadyStarted = success)
    C->>C: ack message
    loop pages of FANOUT_PAGE_SIZE tenants
        T->>W: ListAffectedTenants(plan_code, after_tenant_id)
        W->>DB: SELECT tenant_id FROM entitlement_snapshots WHERE plan = $1 AND tenant_id > $2 ORDER BY tenant_id LIMIT n (sysPool)
        par up to FANOUT_MAX_PARALLEL activities
            T->>W: RecomputeTenant(tenant_id, catalog_record_version)
            W->>CORE: I-17 plan-context
            W->>DB: recompute; if changed: upsert snapshot (version+1) + outbox row, one tx
            DB-->>OB: TenantEntitlementsChanged {cause: catalog_refresh}
        end
    end
    T->>W: RecordFanoutAudit(plan_code, counts)
```

**Steps**

1. **Start.** The consumer validates the event (`code`, not `plan_code`), re-reads the plan (`RefreshPlan`, CAT-I2a) into Valkey `ent:plans:{code}`, and starts the workflow. `WorkflowExecutionAlreadyStarted` is treated as success. The message is acknowledged only after the start succeeds (§9.7).
2. **Select affected tenants.** `ListAffectedTenants` pages through `entitlement_snapshots` where `plan = plan_code`, keyset on `tenant_id`, `FANOUT_PAGE_SIZE` per page, on the cross-tenant `sysPool` role (HLD §7.2). Trial tenants on the plan are included (their trial profile values also come from the plan's catalog row). Tenants on other plans are never touched.
3. **Recompute in parallel.** For each page the workflow runs `RecomputeTenant` activities with at most `FANOUT_MAX_PARALLEL` in flight (a bounded `workflow.Go` loop); the worker's `MaxConcurrentActivityExecutionSize` caps it per pod. The limit also bounds load on Core I-17 and Postgres.
4. **Recompute one tenant.** `RecomputeTenant` runs the normal `effective_set_service.Recompute` path: re-read I-17 (ENT-INV-1), merge catalog + overrides + trial profile + add-on balance, derive the state. It runs on the worker's BYPASSRLS system pool (rev 1.42); every statement is keyed by `tenant_id`. **If the computed set equals the stored snapshot, nothing is written and no event is emitted** (ENT-INV-6); otherwise it upserts the snapshot with `version + 1` and `cause = catalog_refresh` and enqueues `TenantEntitlementsChanged` in the same transaction, then invalidates `ent:tenant:{id}`.
5. **Bounded history.** After `FANOUT_PAGES_PER_RUN` pages the workflow continues-as-new with the last `tenant_id`, so history stays small for any tenant count.
6. **Finish.** `RecordFanoutAudit` writes one AL-5 entry under `platform_tenant` with the plan code, tenants scanned, changed, unchanged and failed. Metrics are recorded (§11.2).

**Activity options**

| Option | `RecomputeTenant` | `ListAffectedTenants` |
|---|---|---|
| StartToClose timeout | `FANOUT_ACTIVITY_TIMEOUT` (10 s) | 30 s |
| Retry | initial 1 s, backoff 2.0, max interval 30 s, max attempts `FANOUT_ACTIVITY_MAX_ATTEMPTS` (5) | same |
| Non-retryable | I-17 `404` (tenant no longer exists: counted as `skipped`) | — |

A tenant whose activity exhausts its retries is counted as `failed`; the workflow continues with the rest and completes with the failed list in its result. `EntitlementsCatalogFanoutFailed` fires (§11.3) and the next catalog-refresh run or ENT-I1b (§20.1) repairs it.

**Override expiry (ENT-D4).** Resolved by this decision: override expiry uses the same model in its own workflow, `OverrideExpiryFanoutWorkflow` (§8.7).

### 8.7 Override expiry — Temporal workflow (ENT-D4)

**Supported path until the target is built: override expiry does not use Temporal.** The hourly `override-expiry` reconciler job calls `OverrideService.ExpireDueOverrides` directly (BYPASSRLS pool): it deletes each due subscription override, writes history and `config.entitlement_override.expired`, and recomputes each affected tenant. Trial-scoped overrides carry no `expires_at` as built. The Temporal `ExpiryFanoutWorkflow` (workflow ID `ent-expiry-fanout:{window_end}`, the scheduled hour in UTC, reuse policy reject duplicate, queue `TEMPORAL_EXPIRY_TASK_QUEUE`; started only by the standalone `cmd/expiry`, not deployed) runs `ExpireOverridesActivity` then `ExpireAddonsActivity` with no paging.

**Target (rev 1.51) — owner: Commercial Entitlements (+ Platform for Temporal access); trigger: ENT-D10 Temporal access granted AND a plan's tenant count exceeding what one 15-minute `catalog-refresh` run covers (~9,000 tenants at 100 ms each) (TGT-1, §16.1, with §8.6).** The decided design below (ENT-D4) is the target.

**Decision (ENT-D4, 17 Nov 2026; resolved by the ENT-D1 decision).** From Phase 1, override expiry runs as a dedicated Temporal workflow, `OverrideExpiryFanoutWorkflow`, with the **same batching, concurrency, retry and observability model** as `CatalogFanoutWorkflow` (§8.6). The `cmd/expiry` CronJob no longer expires overrides in a loop; it only starts the workflow. One architecture for every entitlement fan-out, and no second migration later.

| Element | Value |
|---|---|
| Temporal namespace | `commercial-entitlements` (same as §8.6) |
| Task queue | `ent-expiry-fanout` (`TEMPORAL_EXPIRY_TASK_QUEUE`), served by the same worker Deployment |
| Workflow type | `OverrideExpiryFanoutWorkflow` |
| Workflow ID | `ent-expiry-fanout:{window_end}` — `window_end` is the CronJob's scheduled time truncated to the hour (UTC). Reuse policy: **reject duplicate**, so a retried or manual CronJob run for the same hour never starts a second workflow |
| Input | `{window_end}` — every override with `expires_at <= window_end` is due |
| Scope | Subscription-scoped `entitlement_overrides` and trial-scoped `trial_entitlement_overrides` with a due `expires_at` (the trial table has no `expires_at` column today; the target needs a migration that adds it). Token add-on pack expiry is **not** in this workflow; it stays on the `addon-expiry` reconciler job, with settlement through Usage & Metering first and deferral (ENT-D8, §8.8) |
| Activities | `ListTenantsWithDueOverrides` (page of tenant IDs), `ExpireTenantOverrides` (one tenant), `RecordFanoutAudit` (one AL-5 `platform_tenant` entry per run, CD-21) |

```mermaid
sequenceDiagram
    participant CJ as cmd/expiry CronJob (hourly)
    participant T as Temporal (platform cluster)
    participant W as Entitlements worker
    participant DB as entitlements DB
    participant CORE as Core I-17
    participant OB as Outbox → entitlement-events

    CJ->>T: StartWorkflow(ent-expiry-fanout:{window_end})
    T-->>CJ: started (or AlreadyStarted = success)
    loop pages of FANOUT_PAGE_SIZE tenants
        T->>W: ListTenantsWithDueOverrides(window_end, after_tenant_id)
        W->>DB: DISTINCT tenant_id with expires_at <= window_end, keyset (BYPASSRLS sysPool)
        par up to FANOUT_MAX_PARALLEL activities
            T->>W: ExpireTenantOverrides(tenant_id, window_end)
            W->>DB: one tx: delete due overrides (guarded), history 'expired', pending_audit_entries
            W->>CORE: I-17 plan-context
            W->>DB: recompute; if changed: snapshot version+1 + outbox row (same tx)
            DB-->>OB: TenantEntitlementsChanged {cause: override_expired}
        end
    end
    T->>W: RecordFanoutAudit(window_end, counts)
```

**Steps**

1. **Start.** The hourly CronJob computes `window_end` and starts the workflow; `AlreadyStarted` is success. If Temporal is unreachable the Job fails and Kubernetes retries it (`restartPolicy: OnFailure`); the next hourly run also catches anything missed, because it selects every override with `expires_at <= window_end`.
2. **Select tenants.** `ListTenantsWithDueOverrides` pages through tenants that have at least one due override in either table, keyset on `tenant_id`, `FANOUT_PAGE_SIZE` per page, on the cross-tenant BYPASSRLS `sysPool` role, using `idx_entitlement_overrides_expires`.
3. **Expire per tenant, in parallel.** At most `FANOUT_MAX_PARALLEL` `ExpireTenantOverrides` activities run at once (same bounded `workflow.Go` loop and per-pod `WORKER_MAX_CONCURRENT_ACTIVITIES`).
4. **Expire one tenant.** In one transaction, on the BYPASSRLS system pool, every statement keyed by `tenant_id`: delete each due override **only if its `expires_at` is still the value that made it due** (`DELETE … WHERE tenant_id = $1 AND limit_key = $2 AND expires_at = $3`), so an operator who extended or removed it in the meantime wins; write `entitlement_override_history` (`action = 'expired'`) and the `config.entitlement_override.expired` AL-5 buffer row for each deleted override; then recompute the effective set **once for the tenant** (I-17 re-read) and, if it changed, upsert the snapshot (`cause = override_expired`) and enqueue `TenantEntitlementsChanged`. A retried activity finds nothing due and writes nothing (ENT-INV-6).
5. **Bounded history.** Continue-as-new after `FANOUT_PAGES_PER_RUN` pages, as in §8.6.
6. **Finish.** `RecordFanoutAudit` writes one `platform_tenant` entry with tenants scanned, overrides expired, skipped (already changed) and failed.

**Shared model with §8.6.** Same `FANOUT_PAGE_SIZE`, `FANOUT_PAGES_PER_RUN`, `FANOUT_MAX_PARALLEL`, `FANOUT_ACTIVITY_TIMEOUT` and `FANOUT_ACTIVITY_MAX_ATTEMPTS`; same retry policy (initial 1 s, backoff 2.0, max 30 s); a tenant that exhausts its retries is counted `failed`, the run continues, and its overrides are picked up by the next hourly run. I-17 `404` is non-retryable (`skipped`).

### 8.8 Add-on pack expiry with deferral (ENT-D8)

**Decision (ENT-D8, approved 18 Nov 2026).** An add-on pack is expired only after its final usage reconciliation succeeds. If Usage & Metering is unavailable, the pack stays `active` past `expires_at`; the `addon-expiry` reconciler job retries on every run. Deferred expiries are measured, audited and alerted above operational thresholds. Reconciliation correctness takes precedence over strict expiry-time enforcement.

On every hourly `addon-expiry` reconciler run (`30 * * * *`), for each `active` pack with `expires_at <= now()`, oldest first:

1. **Reconcile.** Obtain the tenant's add-on consumption so far in the current period from Usage & Metering and record it through the ENT-I3 drawdown path (HLD §8.6.2), so the pack's final remaining balance is correct.
2. **On success:** in one transaction mark the pack `expired`, forfeit `remaining_tokens`, clear `expiry_deferred_since` and `expiry_attempts`, write `billing.token_addon.expired` to `pending_audit_entries`, recompute the effective set and enqueue `TenantEntitlementsChanged`.
3. **On failure** (Usage & Metering unreachable, timeout, `5xx`): leave the pack `active`; set `expiry_deferred_since = now()` if it was `NULL` (and write `billing.token_addon.expiry_deferred` once, on that first deferral — built rev 1.38 behind `FEATURE_AUDIT_EXPIRY_DEFERRED`, see *As built* below), increment `expiry_attempts`, increment `commercial_entitlements_addon_expiry_deferrals_total`. The next run retries.
4. **While deferred** the tenant can still use the pack's remaining tokens; the effective limit is unchanged until the expiry completes. The extra time is bounded by the Usage & Metering outage plus one run.
5. **Alerts:** `CommercialEntitlementsAddonExpiryDeferred` when any pack has been deferred longer than `ADDON_EXPIRY_DEFER_ALERT_HOURS`, or more than `ADDON_EXPIRY_DEFER_ALERT_PACKS` packs are deferred at once.

**As built (rev 1.33, UM-OQ-5).**

- **Where it runs.** The hourly `addon-expiry` reconciler job calls `AddonService.ExpireDueAddons`. The Temporal `ExpiryFanoutWorkflow` path (`cmd/expiry` → `cmd/worker` `ExpireAddonsActivity`) calls the same method through `ExpireAddons`; `cmd/worker` wires the settler under the same flag, but no AL-5 audit recorder (pre-existing), so prefer the reconciler job.
- **Step 1 is UM-I2.** Usage & Metering computes the unsettled consumption, records it through ENT-I3 itself, and answers only after ENT-I3 has recorded it (Usage & Metering LLD §5.4, §8.7, UM-D6). Request: `POST {USAGE_METERING_BASE_URL}/api/v1/internal/tenants/:id/usage/addon-settlements`, `Idempotency-Key: settle:<addon_id>:<expires_at>:<attempt_at>` (both RFC 3339 UTC; `attempt_at` is the run's start), body `{"reason":"pack_expiry","addon_id":"…"}`. Auth is this service's mesh identity (`cluster.local/ns/commercial/sa/commercial-entitlements`; reconciler pods run as that ServiceAccount).
  - `200` → settled (`tokens_settled` may be `0`).
  - `404 TENANT_NOT_METERED` → the tenant has no period, so nothing was used: expire.
  - Anything else (`503 INGEST_BEHIND`, `503 ENTITLEMENTS_UNAVAILABLE`, `503 SETTLEMENT_DISABLED`, `403 CALLER_NOT_ADMITTED`, `409`, timeout, network error) → defer.
  - `INGEST_BEHIND` is expected while a tenant period has ended but is not closed: around 00:00 UTC on the 1st and for about an hour after a conversion. The pack defers once (UM U-2, rev 1.44).
  - `SETTLEMENT_DISABLED` means Usage & Metering's `FEATURE_ADDON_DRAWDOWN` is off: a configuration-order error, since theirs goes on before `FEATURE_ADDON_EXPIRY_SETTLEMENT` in each environment. While it lasts, no pack expires (UM U-1, rev 1.44).
  - `tokens_settled` (recorded in `billing.token_addon.expired` metadata) is what Usage & Metering reported to ENT-I3 for this call, not the amount covered; they differ only on a shortfall, whose covered amount is in the drawdown row (UM U-4, rev 1.44).
- **Callers of UM-I2** are the reconciler pods (`app.kubernetes.io/name: commercial-entitlements-reconciler`) and, on the Temporal path, `cmd/worker`. The API pods never call it. The worker is not in the Helm chart yet (UM U-5); settlement runs in the reconciler. Before the worker is deployed with `FEATURE_ADDON_EXPIRY_SETTLEMENT` on, Usage & Metering's NetworkPolicy must admit its label `commercial-entitlements-worker` (UM P8 E-2).
- **Mesh identity.** UM-I2 authenticates the caller by its mTLS principal (our client sends no token), and Usage & Metering's PeerAuthentication is STRICT. Where Istio is enforced the reconciler pods are injected explicitly with a native sidecar (`sidecar.istio.io/inject`, `sidecar.istio.io/nativeSidecar`), which exits with the job (UM P8 E-1, rev 1.46).
- **Step 2 re-reads the pack** before expiring it: the ENT-I3 drawdown changed `remaining_tokens` and `record_version`, so the listed row would fail its optimistic lock. A pack that is no longer `active` on re-read is skipped.
- **Step 3's audit entry** (rev 1.38): `billing.token_addon.expiry_deferred` is written on a pack's first deferral, in the deferral's transaction (actor `{service_account, …00c1}`, `action` `expiry_deferred`, `source_event_type` `TokenAddonExpiryDeferred`, target `{quota_addon, <addon_id>}`, metadata `limit_key`, `expires_at`, `remaining_tokens`, `reason`; idempotency key from `addon_id` and `expires_at`), behind `FEATURE_AUDIT_EXPIRY_DEFERRED` (default `false`). Audit Log added the type in `iam-audit-log` v0.6.0 (LLD 0.41): turn the flag on in an environment once that release is deployed there. `billing.token_addon.expired` still carries `expiry_deferred_since`, `expiry_attempts` and `tokens_settled`.
- **Gauges** are set on every run that lists due packs successfully, from `AddonRepository.DeferredExpiryStats`, so they include packs deferred by earlier runs. They reach Prometheus only through the Pushgateway (`PROMETHEUS_PUSHGATEWAY_URL`; Helm sets the platform `http://pushgateway.observability.svc.cluster.local:9091` since rev 1.36, and the push is detached from the run's deadline). A deferred pack, or one no longer active when reached, counts as the job's `Skipped`; an error in this service (deferral write, re-read, expiry update after 3 tries) counts as `Failed` and is retried next run.
- **Breaker and deadline.** UM-I2 calls are sequential, each up to `USAGE_METERING_TIMEOUT` (30 s). After three consecutive failures the remaining packs are deferred without calling Usage & Metering, and once the run's context is done no more calls are made; deferral writes use a detached context (10 s), so packs are deferred, not lost as `Failed`.
- **Idempotency key per attempt.** Usage & Metering replays the stored answer for a repeated key for 24 h (its LLD §5.1; reply 30 Nov 2026), so a key reused by the next hourly run would return the first `200` and leave tokens used since then unsettled. The key therefore ends with the run's start time (`attempt_at`): new for each hourly attempt, stable within one run. A new key is safe for Usage & Metering: it settles only what is still unsettled (`200 {tokens_settled: 0}` and no ENT-I3 call when nothing is new) and gives each settlement its own ENT-I3 `request_id` (`seq`).
- **Usage & Metering readiness (reply 30 Nov 2026).** Address `http://commercial-usage-metering.commercial.svc:8080` (Helm `USAGE_METERING_BASE_URL`, all environments). Its AuthorizationPolicy matches our principal and its NetworkPolicy (LLD 0.3 §10.2) admits `commercial-entitlements-reconciler` pods. UM-I2 is not served yet (no code; needs its `FEATURE_ADDON_DRAWDOWN`, which needs EN-4 `addon_balance` on ENT-I1); Usage & Metering confirms per environment before the flag is turned on.
- **Feature flag.** `FEATURE_ADDON_EXPIRY_SETTLEMENT` (default `false`) wires the settler. Off, packs expire directly as before ENT-D8. Turn it on only when Usage & Metering serves UM-I2 (its `FEATURE_ADDON_DRAWDOWN`), its NetworkPolicy admits the reconciler pods (`app.kubernetes.io/name: commercial-entitlements-reconciler`), and `USAGE_METERING_BASE_URL` is set; the job refuses to start with the flag on and no URL.

---

## 9. Concurrency, Consistency, and Failure Handling

### 9.1 Optimistic locking on overrides

A `PUT` override carries no version: the service reads the current row inside the call and writes the next version (`OverrideRepository.Upsert`):

```sql
INSERT INTO entitlement_overrides (tenant_id, limit_key, value, reason, set_by, expires_at, record_version, created_at, updated_at)
VALUES (…, $7 /* read version + 1, or 1 */, …)
ON CONFLICT (tenant_id, limit_key) DO UPDATE SET value = EXCLUDED.value, …, record_version = EXCLUDED.record_version
WHERE entitlement_overrides.record_version = EXCLUDED.record_version - 1
```

If `rowsAffected = 0` the row was concurrently modified → `409` problem (`errorCode` `OPTIMISTIC_LOCK_CONFLICT`, detail `optimistic_lock_conflict`). The body carries no version (rev 1.50): the caller re-reads the resource (GET) for its current `record_version` and retries. Only ENT-O7 takes a caller-supplied version (`If-Match`); the other operator routes read and update the row inside one call.

### 9.2 Snapshot upsert concurrency

Multiple concurrent events for the same tenant can trigger simultaneous recomputes. The snapshot upsert uses:

```sql
INSERT INTO entitlement_snapshots (...) VALUES (...)
ON CONFLICT (tenant_id) DO UPDATE SET
  version = EXCLUDED.version,
  ...
WHERE entitlement_snapshots.version < EXCLUDED.version
```

The `WHERE version < EXCLUDED.version` guard ensures a lower-version compute cannot overwrite a higher-version one, preventing backward time travel on the snapshot.

### 9.3 Deadlock and serialisation failure handling

Override mutation paths use `RunInTxWithRetryOpts` with up to 3 retries on `40P01` (deadlock) and `40001` (serialisation failure). Each retry uses exponential backoff (10 ms, 20 ms, 40 ms). After 3 failures → `409 concurrent_update`.

### 9.4 I-17 upstream unavailability

| Scenario | Behaviour |
|---|---|
| I-17 unavailable, snapshot exists | Serve from Postgres snapshot; log warning `upstream_i17_unavailable` |
| I-17 unavailable, no snapshot | ENT-I1 does not call I-17: it answers `404 NOT_FOUND` (a read never computes, rev 1.49). The next recompute calls I-17 and retries per its trigger |
| I-17 unavailable, consumer event arrives | Consumer retries via SQS visibility timeout (30 s × attempt); DLQ after receive 5 |

### 9.5 Valkey unavailability

Valkey is a **performance cache only** for `ent:*` keys. It is **not** a cache for the ENT-D13 token ceiling, which is the enforced value. A failed ceiling write follows ENT-D13d (retry, metric, alert), and the Rate Limit Service fails closed on a missing ceiling (ENT-RISK-1). If `go-redis` returns a connection error:
- Reads fall through to Postgres snapshot.
- Post-commit cache writes that fail are ignored and do not fail the request.
- TTL-based expiry (5 min) is the staleness bound when a write is lost.

### 9.6 Outbox delivery failure

If SNS publish fails after `OUTBOX_MAX_ATTEMPTS` (5):
- The runner moves the row from `outbox_events` to `outbox_dead_letters`; `platform_dlq_messages_total{operation="outbox_publish"}` increments.
- `CommercialEntitlementsOutboxDeadLetters` fires (§11.3); on-call investigates SNS connectivity (§20.2).
- Replay: platform-events `outbox.Runner.ReprocessDeadLetters` after the fix (no HTTP route).

### 9.7 Temporal unavailability (ENT-D1, ENT-D4)

Temporal is not deployed (§8.6, §8.7): with `TEMPORAL_HOST_PORT` empty the catalog consumer acknowledges after refreshing the plan, the `catalog-refresh` job applies the change within the hour, and override expiry runs in the reconciler; these CronJobs are the supported path. A dial failure at server startup only logs a warning and disables the fan-out. **Target behaviour (rev 1.51) — owner: Commercial Entitlements (+ Platform for Temporal access); trigger: ENT-D10 Temporal access granted AND a plan's tenant count exceeding what one 15-minute `catalog-refresh` run covers (~9,000 tenants at 100 ms each) (TGT-1, §16.1).** The table below applies once it is built.

| Situation | Behaviour |
|---|---|
| Temporal frontend unreachable when a `PlanCatalogChanged` arrives | The consumer does not acknowledge; SQS redelivers after the visibility timeout. After `maxReceiveCount=5` the event reaches `catalog-entitlements-q-dlq` and `EntitlementsConsumerDLQ` fires. The hourly catalog-refresh CronJob detects the changed plan definition (against `plan_catalog_cache`) and starts the same workflow (`refresh-{catalog_record_version}`), so the change is applied once Temporal returns, with or without a DLQ redrive |
| Worker pods down | The workflow waits in Temporal; activities run when a worker returns. Nothing is lost |
| A workflow is already running for the same plan and trigger | `AlreadyStarted` is success; the event is acknowledged |
| Two changes to the same plan in quick succession | Two workflows (different trigger IDs) may overlap. Each `RecomputeTenant` re-reads the current plan and I-17, and the snapshot upsert guard (§9.2) keeps the highest version, so the end state reflects the latest catalog |
| Temporal unreachable when the hourly expiry CronJob runs (ENT-D4) | The Job fails and Kubernetes retries it; if all retries fail, the next hourly run starts a workflow whose window includes every override still due, so nothing is lost. An expired override stays in force until processed (bounded by the outage plus one hour) |
| During any of the above | ENT-I1 keeps serving the last snapshot; enforcement points keep their last-rendered limits (HLD §4.1). A removed feature reaches AuthZ Enrichment through Core's own `catalog-orgm-q` path independently of this workflow |

---

## 10. Security

### 10.1 Transport security

All inbound traffic arrives over mTLS terminated by the Envoy sidecar. The service itself listens on plain HTTP (`0.0.0.0:8080`); it never accepts external connections directly. The `metrics` port (9090) serves Prometheus metrics; it is reachable only from the `observability` namespace per NetworkPolicy.

### 10.2 Admitted namespaces (NetworkPolicy ingress)

| Namespace | Service account | Routes allowed |
|---|---|---|
| `commercial` | `commercial-usage-metering` | `/api/v1/internal/*`; the only caller of ENT-I3 (`POST …/entitlements/drawdown`) where Istio is enforced (UM-OQ-3) |
| `llm-rag` (**pending Platform**, rev 1.49) | `llm-retrieval-generation` (pods `app.kubernetes.io/name: llm-retrieval-generation`) | `GET /api/v1/internal/tenants/:id/entitlements` (ENT-I1) only — Helm `readCallers`, AI team C-1; matched by pod labels and principal, never the whole namespace (Ingestion will share it); staging and prod only (no mesh in dev) |
| `workflow-app` | `workflow-definition-service` | `GET /api/v1/internal/tenants/:id/entitlements` (ENT-I1) only (W-3) — Helm `readCallers`, pods `app.kubernetes.io/name: workflow-definition-service`; staging and prod (rev 1.41) |
| `workflow-app` | `workflow-execution-service-api` | `GET /api/v1/internal/tenants/:id/entitlements` (ENT-I1) only (W-4) — Helm `readCallers`, pods `app.kubernetes.io/name: workflow-execution-service` + `app.kubernetes.io/component: api` (not the workers); staging and prod (rev 1.41) |
| `notification` | `notification-router`, `notification-dispatcher` (pods `app.kubernetes.io/name: notification-router` / `notification-dispatcher`, confirmed by Notification, 5 Dec 2026) | `GET /api/v1/internal/tenants/:id/entitlements` (ENT-I1) only — Helm `readCallers`, Notification C-COM-3; matched by service account and pod label, never the whole namespace; staging and prod (rev 1.58) |
| Tender (identity unconfirmed) | — | Not admitted. ENT-I1 (CD-33) needs Tender's namespace, service account and pod labels |
| `billing` | `commercial-billing` | `GET /api/v1/internal/tenants/:id/entitlements` (ENT-I1) only — mTLS principal `cluster.local/ns/billing/sa/commercial-billing`; Istio admits `GET /api/v1/internal/tenants/*` and `readOnlyCallers` narrows it to ENT-I1 (B-2). The `billing` namespace is never in `existingCallerNamespaces` (W-10). Billing also publishes to `billing-entitlements-q` |
| `tender-app` | `tender-service` (pods `app.kubernetes.io/name: tender-service`) | Identity confirmed by Tender (ENT-D2, 27 Nov 2026) for `GET /api/v1/internal/tenants/:id/entitlements` (ENT-I1, CD-33). **Not admitted as built:** no Helm `readCallers` entry yet, because the Tender Service has no ENT-I1 client; add one (namespace, ServiceAccount and pod label above, matched by pod label, never the whole `tender-app` namespace) when it does |
| `iam` | `iam-operator-portal` | Intended for `/api/v1/operator/*`, but not admitted as built: no NetworkPolicy or AuthorizationPolicy rule names `iam`; operator calls reach the service only through the `gateway` namespace (or from `commercial`) |
| `gateway`, `commercial` (same namespace) | — | All routes on the API port (`existingCallerNamespaces`; NetworkPolicy gateway and same-namespace rules) |
| `observability` | `prometheus` | `:9090/metrics` |

Intended egress: `iam-org-membership` (I-17), `iam-catalog-admin` (CAT-I2), `iam-audit-log` (AL-5), Usage & Metering (UM-I2, reconciler), `valkey`, `postgres`, `sns`, `sqs`, `glue`. As built the NetworkPolicy allows egress by port, not by destination (§13.1).

### 10.3 Row-Level Security

RLS on all tenant-scoped tables (list in §4.3). The `commercial_entitlements_app` role has no `BYPASSRLS`. `test/postgres/rls_test.go` and `tenant_binding_test.go` (run by `make test-ci`) assert cross-tenant reads return zero rows; `CommercialEntitlementsRLSCrossTenantAccess` alerts on a policy violation at runtime.

A separate `BYPASSRLS` role (reached through `SYSTEM_DATABASE_URL`; provisioned outside this repo) is used by the reconciler jobs (`cmd/reconciler`) and the Temporal worker (`cmd/worker`), which list tenants and sweep due overrides and packs across tenants (`SYSTEM_DATABASE_URL`, required outside dev by both; the app DSN when unset in dev). `cmd/catalog-refresh` touches only `plan_catalog_cache` and runs as the app role. The server (`cmd/server`) runs as `commercial_entitlements_app` and binds `app.tenant_id` per request and per event (rev 1.42).

### 10.4 Operator authorization re-check

As built, `operatorRequired` on the `/api/v1/operator/*` route group checks that the request context's roles (`x-tenant-roles`, via `gincommon.ProtectedMiddlewares`) contain `platform_operator` **before any handler or database access**, answering `403` otherwise (OP-6 pattern from Core LLD). Handlers do not repeat the check; the design's second, in-handler check is not built.

### 10.5 Secret management

| Secret | Source |
|---|---|
| `DATABASE_URL`, `MIGRATION_DATABASE_URL`, `SYSTEM_DATABASE_URL`, `VALKEY_URL`, `DOCS_AUTH_TOKEN`, AWS keys (only without IRSA) | Kubernetes Secret: `existingSecret` (preferred in production) or the chart's `<release>-secrets` built from `secretValues` (never committed). No `ExternalSecret` in the chart |
| `AWS_REGION` / `SNS_TOPIC_ENTITLEMENTS_ARN` / SQS queue URLs | Helm values (not secret) |
| mTLS certificates | Istio auto-rotate; not application-managed |

---

## 11. Observability

**All telemetry goes through platform-gincommon (rev 1.54).** One logger per process (`logger.NewLogger`), one metrics registerer and gatherer (`gincommon.MetricsRegisterer`/`MetricsGatherer`, with the service's metrics built by `gincommon.New*` and its type aliases), one tracer provider (`gincommon.InitTracingWithConfig`, spans from `gincommon.NewTracer`/`NewSpanTracer`). The libraries are wired to them: platform-events, platform-pgcommon and platform-audit metrics register on `MetricsRegisterer`, and their components get the logger and `NewSpanTracer`; the Temporal SDK logs through `temporal.NewLogger` (it printed to stdout), go-redis through the Valkey adapter (it printed to stderr), Gin's debug output through `log.Debug`. Nothing else writes to stdout/stderr, except a binary's one-line `init logger` fallback when the logger itself cannot be built. `make check-telemetry` (`.github/scripts/check-telemetry.sh`, run in `make ci` and `validate-quality.yml`) rejects any other logger, stdout/stderr write, Prometheus or OpenTelemetry import, with no exceptions (the library gaps PGC-1 and PGC-2 closed in rev 1.57; §16.1).

### 11.1 SLOs

| Endpoint / path | SLO (p99) |
|---|---|
| `GET /api/v1/internal/tenants/:id/entitlements` — Valkey hit (ENT-I1 cache hit) | < 5 ms |
| `GET /api/v1/internal/tenants/:id/entitlements` — Postgres snapshot hit (ENT-I1 cache miss) | < 20 ms |
| `POST /api/v1/internal/tenants/:id/entitlements/recompute` — full compute: I-17 + catalog + merge (ENT-I1b; ENT-I1 never computes) | < 200 ms |
| `GET /api/v1/internal/tenants/:id/plans/current` (ENT-I2 — Valkey read) | < 10 ms |
| `PUT /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey` (ENT-O1 — override tx, then recompute) | < 100 ms |
| `POST /api/v1/internal/tenants/:id/entitlements/drawdown` (ENT-I3 — FIFO drawdown) | < 50 ms |
| **Inbound event freshness** — producer publish → `entitlement_snapshots` reflects it | 30 s p99 |
| `TenantEntitlementsChanged` outbox → SNS publish latency | 5 s p99 (platform outbox SLO) |

**Target (rev 1.51) — owner: Commercial Entitlements with Platform observability; trigger: before production go-live (TGT-5, §16.1).** The per-route latency rows above are targets: no per-route latency recording or alert rule exists yet. Today `deploy/observability/slo-rules.yml` records availability and burn-rate SLIs from `platform_http_*`, and `CommercialEntitlementsHighLatency` alerts on overall p99 > 2 s.

**SLO measurement.** Latency SLOs are measured at the API boundary and include all synchronous work (cache + DB + any upstream call). Event SLOs are measured end-to-end from outbox commit to the downstream subscriber receiving the message. SLO dashboards: `deploy/observability/dashboards/`.

### 11.2 Structured logging

Uses platform-gincommon's Zap-based logger (`logger.NewLogger`, `port.Logger`); the libraries, the Temporal SDK, go-redis and Gin log through it. Every log line includes: `service`, `domain`, `environment`, `build_version`, `request_id`, `trace_id`, `tenant_id` (where applicable), `duration_ms`.

Log levels: `ERROR` for unexpected failures, `WARN` for handled degradation (Valkey miss, stale record_version discard), `INFO` for lifecycle events, `DEBUG` for cache hits (disabled in production).

### 11.2 Metrics (Tier 3 — `commercial_entitlements_*`)

Defined in `internal/adapter/outbound/metrics/registry.go`, registered through gincommon's registerer, which adds the `service`, `domain` and `environment` const labels. HTTP, database pool, outbox, SQS/DLQ and audit-delivery metrics come from the platform libraries (`platform_http_*`, `platform_db_pool_*`, `platform_outbox_*`, `platform_dlq_*`, `platform_audit_*`); this service defines only the following. The reconciler pushes its metrics to `PROMETHEUS_PUSHGATEWAY_URL`.

| Metric | Type | Labels | Description |
|---|---|---|---|
| `commercial_entitlements_recompute_total` | Counter | `cause`, `outcome` (computed/noop/error) | Recomputes; `noop` is ENT-INV-6 |
| `commercial_entitlements_recompute_duration_seconds` | Histogram | `cause`, `outcome` | Wall-clock time of one `Recompute` |
| `commercial_entitlements_override_set_total` | Counter | `limit_key` | ENT-O1 sets |
| `commercial_entitlements_override_remove_total` | Counter | `limit_key` | ENT-O2 removals |
| `commercial_entitlements_override_expire_total` | Counter | — | Overrides expired by the `override-expiry` job |
| `commercial_entitlements_addon_grant_total` | Counter | `limit_key` | Packs granted |
| `commercial_entitlements_addon_remove_total` | Counter | — | Packs removed by an operator (ENT-O5 `DELETE`) |
| `commercial_entitlements_addon_expire_total` | Counter | — | Packs expired by the `addon-expiry` job |
| `commercial_entitlements_addon_expiry_deferrals_total` | Counter | — | Due pack expiries deferred because UM-I2 settlement failed (ENT-D8) |
| `commercial_entitlements_addon_expiry_deferred_packs` | Gauge | — | Packs past `expires_at` still `active` (ENT-D8), set by each `addon-expiry` run |
| `commercial_entitlements_addon_expiry_deferred_max_age_seconds` | Gauge | — | Age of the oldest deferred expiry, `0` when none |
| `commercial_entitlements_drawdown_total` | Counter | `limit_key`, `shortfall` (yes/no) | ENT-I3 requests recorded |
| `commercial_entitlements_shortfall_raised_total` | Counter | `limit_key`, `status` | Shortfalls raised (ENT-D9) |
| `commercial_entitlements_shortfall_resolve_total` | Counter | `disposition` (a resolution, or `under_review`) | Operator shortfall changes (ENT-O7, ENT-D11) |
| `commercial_entitlements_trial_assignment_total` | Counter | `profile` | ENT-O3 assignments |
| `commercial_entitlements_cache_hit_total` / `_cache_miss_total` | Counter | `kind` (effective_set/plan) | Valkey advisory cache |
| `commercial_entitlements_duplicate_messages_total` | Counter | `consumer`, `event_type` | Duplicates skipped by the inbox |
| `commercial_entitlements_unknown_event_acknowledged_total` | Counter | `consumer`, `event_type` | Events with no handler, acked (forward compatibility) |
| `commercial_entitlements_consumed_event_rejected_total` | Counter | `consumer`, `event_type`, `reason` (schema_violation) | Consumed events dead-lettered by schema validation (B-4) |
| `commercial_entitlements_billing_ref_conflict_total` | Counter | `event_type`, `reason` (`purchase`, `refund_ref_other_tenant`, `refund_ref_other_purchase`) | Billing add-on events whose `billing_ref` is already held by another tenant — a purchase's pack (B-8) or a refund's `refund_id` (F-3); nothing changed, event acked |
| `commercial_entitlements_quota_ceiling_writes_total` | Counter | `kind` (set/refresh/delete), `outcome` (ok/retried/failed) | ENT-D13 ceiling writes (ENT-D13d) |
| `commercial_entitlements_rls_violations_total` | Counter | `violation_type` (cross_tenant_access) | RLS policy violations seen by the postgres adapter |

Dropped from the earlier design in rev 1.51, because a library or registered metric already covers each: `effective_set_requests_total` and `effective_set_latency_seconds` (`platform_http_requests_total`, `platform_http_request_duration_seconds`), `override_mutations_total` (`override_set_total`, `override_remove_total`, `override_expire_total`), `snapshot_recomputes_total` (`recompute_total`, `recompute_duration_seconds`), `outbox_pending` and `outbox_failed_total` (`platform_outbox_pending_events`, `platform_outbox_errors_total`, `platform_dlq_messages_total{operation="outbox_publish"}`), `audit_pending` (`platform_audit_pending_entries`), `addon_drawdowns_total` (`drawdown_total`), `addon_drawdown_shortfall_total` and `addon_shortfall_tokens_total` (`shortfall_raised_total`), `addon_shortfall_dispositions_total` (`shortfall_resolve_total`).

**Built in rev 1.52 (TGT-3), following the Enterprise Platform Observability Standard** (Tier 1 shared metric where the registry has one; otherwise Tier 3 `commercial_entitlements_*`; no tenant or request identifiers; `domain`, `service`, `environment` injected by gincommon):

| Metric | Type | Labels | Description |
|---|---|---|---|
| `platform_event_propagation_seconds` (Tier 1, emitted by platform-events) | Histogram | `queue`, `event_type` | Consumer lag: creation-to-first-receipt delay of every consumed event. The design's `commercial_entitlements_consumer_lag_seconds` is not added: the registered platform metric measures the same thing |
| `commercial_entitlements_dependency_request_seconds` | Histogram | `dependency` (`iam-org-membership`, `iam-catalog-admin`, `commercial-usage-metering`), `operation` (`plan_context`, `get_plan`, `list_plans`, `settle_addon`), `outcome` (`success` 2xx, `failure` 4xx, `error` 5xx/timeout/transport) | Every outbound HTTP call (I-17, CAT-I2, UM-I2). Replaces the design's `upstream_errors_total` (errors are `outcome="error"`, and the `_count` series gives the ratio). Shaped like the registry-proposed Tier 1 `platform_dependency_request_seconds`, whose operation vocabulary is platform-events' SNS/SQS set only; it moves there, emitting both during the compatibility period, once the registry ratifies HTTP dependency values |
| `commercial_entitlements_addon_shortfalls_unresolved` | Gauge | `status` (open/under_review) | Unresolved shortfalls (the design's `addon_shortfalls_open`) |
| `commercial_entitlements_addon_shortfalls_escalated_unresolved` | Gauge | — | Unresolved escalated shortfalls. Replaces the design's `addon_shortfalls_escalated_total` counter: the alert needs what is still waiting, not how many were ever escalated |
| `commercial_entitlements_addon_shortfalls_overdue` | Gauge | — | Unresolved shortfalls older than `SHORTFALL_REVIEW_DAYS` |
| `commercial_entitlements_addon_shortfall_tenants_current_period` | Gauge | — | Distinct tenants with a shortfall raised this UTC month (CD-12), not counting shortfalls auto-accepted within tolerance (QAS-5) |

The four shortfall gauges are set from the database by the hourly `shortfall-report` reconciler job (`ShortfallRepository.BacklogStats` on the system pool) and pushed to the Pushgateway, like the ENT-D8 deferral gauges.

The fan-out metrics (`catalog_fanout_duration_seconds`, `catalog_fanout_tenants_total`, `expiry_fanout_duration_seconds`, `expiry_fanout_overrides_total`, `workflow_start_errors_total`) are part of the Temporal fan-out target (TGT-1, §8.6).

### 11.3 Alerts (PrometheusRule)

Built: `deploy/helm/templates/prometheusrule.yaml` (mirrored in `deploy/observability/app-alerts.yml`), plus the platform-audit rules (`prometheusrule-platform-audit.yaml` from `deploy/helm/files/platform-audit.rules.yml`) and the schema-registry and SLO rules in `deploy/observability/`.

| Alert | Condition | Severity |
|---|---|---|
| `CommercialEntitlementsDown` | No `up` target for the job, 2 min | critical |
| `CommercialEntitlementsReplicasMissing` | Fewer than 2 targets up, 5 min | warning |
| `CommercialEntitlementsHighErrorRate` / `…CriticalErrorRate` | `platform_http_requests_total` 5xx ratio > 5 % for 5 min / > 20 % for 2 min | warning / critical |
| `CommercialEntitlementsHighLatency` | `platform_http_request_duration_seconds` p99 > 2 s for 10 min | warning |
| `CommercialEntitlementsOutboxDeadLetters` | `increase(platform_dlq_messages_total{operation="outbox_publish"}[30m]) > 0` | critical |
| `CommercialEntitlementsOutboxBacklog` | `platform_outbox_oldest_pending_age_seconds` > 300 for 10 min | warning |
| `CommercialEntitlementsDLQBacklog` | `platform_dlq_depth` > 0 for 30 min (consumed queues) | warning |
| `CommercialEntitlementsDBPoolSaturated` | Pool in use / max > 0.9 for 10 min | warning |
| `CommercialEntitlementsRecomputeErrors` | `recompute_total{outcome="error"}` rate > 0 for 10 min | warning |
| `CommercialEntitlementsConsumedEventSchemaViolation` | `increase(consumed_event_rejected_total{reason="schema_violation"}[5m]) > 0` | warning |
| `CommercialEntitlementsBillingRefConflict` | `increase(commercial_entitlements_billing_ref_conflict_total[15m]) > 0` — a paid add-on was not granted; reconcile with Billing (B-8) | critical |
| `CommercialEntitlementsCacheMissSpike` | Cache miss ratio > 30 % for 5 min | warning |
| `CommercialEntitlementsQuotaCeilingWriteFailing` | `increase(commercial_entitlements_quota_ceiling_writes_total{outcome="failed"}[10m]) > 0`. A tenant's enforced ceiling is stale or missing, and a missing one is refused (ENT-D13d, ENT-RISK-1) | critical |
| `CommercialEntitlementsAddonExpiryDeferred` | `…_addon_expiry_deferred_max_age_seconds` > Helm `addonExpiryDeferAlert.maxAgeHours` × 3600 (6 h), or `…_deferred_packs` > `addonExpiryDeferAlert.maxPacks` (50) (ENT-D8). Needs `PROMETHEUS_PUSHGATEWAY_URL` (the gauges come from the reconciler; set in Helm since rev 1.36) | warning |
| `CommercialEntitlementsReconcilerJobFailed` | `kube_job_status_failed` > 0 for a reconciler Job, 5 min | critical |
| `CommercialEntitlementsReconcilerJobStale` | A reconciler CronJob not scheduled within its interval (2 h hourly jobs, 2 days daily prunes, 32 days `quota-reset`) | warning |
| `CommercialEntitlementsRLSCrossTenantAccess` | `increase(commercial_entitlements_rls_violations_total{violation_type="cross_tenant_access"}[5m]) > 0` | critical |
| `PlatformAudit*` | AL-5 delivery stalled, parked, not admitted, unknown entry type, runner absent or stalled, delivery disabled, store errors, error-budget burn (platform-audit rules) | per rule |

**Built in rev 1.52 (TGT-4),** named with the repository's `CommercialEntitlements*` prefix (the design said `Entitlements*`); thresholds are Helm values; `promtool` unit tests in `deploy/observability/app-alerts.test.yml` (`make alerts-test`):

| Alert | Condition | Severity |
|---|---|---|
| `CommercialEntitlementsAddonShortfall` | `…_addon_shortfalls_unresolved{status="open"}` > 0 (a shortfall beyond the auto-accept tolerance awaits review), or `…_addon_shortfall_tenants_current_period` > Helm `shortfallAlert.tenantsPerPeriod` (5) | warning (P3) |
| `CommercialEntitlementsAddonShortfallEscalated` | `…_addon_shortfalls_escalated_unresolved` > 0 | critical (P2) |
| `CommercialEntitlementsAddonShortfallsUnresolved` | `…_addon_shortfalls_overdue` > 0 (unresolved for more than `SHORTFALL_REVIEW_DAYS`, 7) | warning (P3) |
| `CommercialEntitlementsUpstreamErrors` | `rate(…_dependency_request_seconds_count{outcome="error"}[5m])` by `dependency` > Helm `upstreamErrorAlert.ratePerSecond` (0.1/s) for 2 min. Server pods only (I-17, CAT-I2); the reconciler's calls, including UM-I2, are pushed through the Pushgateway and not covered (UM-I2 failures raise `…AddonExpiryDeferred`) | critical (P2) |
| `CommercialEntitlementsConsumerLag` | p99 of `platform_event_propagation_seconds` by `queue` > Helm `consumerLagAlert.p99Seconds` (60 s) for 5 min | warning (P3) |

Also in rev 1.52: `CommercialEntitlementsReconcilerJobFailed` / `…Stale` cover `catalog-refresh`, `processed-events-prune` and `shortfall-report`, and `…Stale` uses each job's interval (2 h hourly, 2 days daily, 32 days for `quota-reset`; it used 2 h for all). The fan-out and workflow-start alerts (`EntitlementsCatalogFanoutFailed`, `…CatalogFanoutSlow`, `…WorkflowStartErrors`, `…ExpiryFanoutFailed`, `…ExpiryFanoutSlow`) belong to the Temporal fan-out target (TGT-1, §8.6, §8.7).

### 11.4 Distributed tracing

`gincommon.InitTracingWithConfig` initialises the OTLP exporter in every binary. Outbound HTTP calls (I-17, CAT-I2, UM-I2) get a client span from `gincommon.NewTracer` and the W3C `traceparent` from `gincommon.InjectTraceContext` (`iamclient`, `usagemetering`); Postgres spans come from platform-pgcommon with `gincommon.NewSpanTracer`; each reconciler run is one `reconciler.<job>` span. SQS consumer spans are created in `cmd/server/hooks.go` with `gincommon.StartSpan`, of kind consumer (`WithSpanKind`), with `messaging.destination.name` (`WithSpanAttribute`) and linked to the producer span from the event envelope (`WithSpanLink`); the outbox records the current span's ids from `gincommon.SpanRefFromContext`. No OpenTelemetry import (rev 1.57, PGC-1 closed). Temporal workflows and activities are not traced (no interceptor).

### 11.5 Health endpoints

| Endpoint | Port | Check |
|---|---|---|
| `GET /healthz` | 8080 | Always `200` (Helm startup probe) |
| `GET /readyz` | 8080 | Postgres `Pool.Health`, Valkey ping, outbox runner, each started SQS consumer (readiness) |
| `GET /livez` | 8080 | Helm liveness probe (rev 1.50): fails only when the AL-5 audit runner's loop is dead or stuck (`Runner.Alive`; never on an Audit Log outage); 200 when delivery is off |
| `GET /metrics` | 9090 | Prometheus scrape |

---

## 12. Configuration

All configuration is via environment variables. Loaded at startup; no runtime reload.

| Variable | Default | Description |
|---|---|---|
| `DATABASE_URL` | required (or `PG_HOST`) | PgBouncer DSN for the app pool; without it pgcommon assembles one from `PG_HOST`, `PG_PORT`, `PG_USER`, `PG_PASSWORD`, `PG_DBNAME`, `PG_SSLMODE` |
| `PG_BOUNCER_MODE`, `PG_MAX_CONNS`, `PG_MIN_CONNS`, `PG_STATEMENT_TIMEOUT`, `PG_LOCK_TIMEOUT`, `PG_SLOW_QUERY_THRESHOLD`, … | pgcommon defaults (Helm: `true`, `20`, `0`, `5s`) | Read by `pgcommon.ConfigFromEnv` |
| `MIGRATION_DATABASE_URL` | required outside local dev (rev 1.55); app DSN in dev | Direct, DDL-privileged Postgres DSN for migrations (bypasses PgBouncer, whose transaction pooling breaks the migrator's session lock). Read by `pgcommon.MigrationDSNFromEnvStrict`; `cmd/migrate` and the server's `RUN_MIGRATIONS` path refuse to start without it outside dev |
| `SYSTEM_DATABASE_URL` (or `SYSTEM_PG_HOST`, `SYSTEM_PG_PORT`, `SYSTEM_PG_USER`, `SYSTEM_PG_PASSWORD`, `SYSTEM_PG_DBNAME`, `SYSTEM_PG_SSLMODE`) | app DSN in dev only | BYPASSRLS pool for `cmd/reconciler` and `cmd/worker`, read by `pgcommon.ConfigFromEnvWith` under these names (rev 1.55), so an unset system DSN never assembles the app role's `PG_*`; pool tuning (`PG_MAX_CONNS`, `PG_STATEMENT_TIMEOUT`, …) is shared. Required outside dev (unset, they would find no tenant rows) |
| `RUN_MIGRATIONS` | `true` | `cmd/server` migrates at startup unless `false`; the Helm Deployment sets `false` when the migrate Job runs |
| `MIGRATE_TIMEOUT` | unset (no bound); Helm `migrations.job.timeout` `10m` | `cmd/migrate` cancels the run after this Go duration, below the Job's `activeDeadlineSeconds` (900), so a stuck migration closes its connection before the pod is killed |
| `VALKEY_URL` | `localhost:6379` | Valkey address (Helm secret) |
| `AUDIT_LOG_BASE_URL` | — (Helm: `http://iam-audit-log.iam.svc.cluster.local:8080`) | Audit Log AL-5 base URL; empty disables delivery and entries accumulate. Source service and caller domain are set in code (`auditrecorder`), not by env |
| `AUDIT_LOG_TIMEOUT_MS` | `5000` | AL-5 call timeout |
| `SNS_TOPIC_ENTITLEMENTS_ARN` | — | Entitlement events topic; empty = `NoopPublisher` |
| `GLUE_REGISTRY_ENTITLEMENTS_NAME` | — (Helm: `commercial-entitlements-events`) | Glue registry; empty = plain JSON codec (dev) |
| `AWS_REGION` | `ap-south-1` | AWS SDK region; `AWS_ENDPOINT_URL` overrides the endpoint (Floci locally, `http://localhost:4569`) |
| `SQS_BILLING_ENTITLEMENTS_QUEUE_URL`, `SQS_TENANT_ENTITLEMENTS_QUEUE_URL`, `SQS_CATALOG_ENTITLEMENTS_QUEUE_URL`, `SQS_MEMBERSHIP_ENTITLEMENTS_QUEUE_URL` | — | Consumed queue URLs; an unset URL disables that consumer (logged). Each started consumer must have a DLQ (`RequireDLQ` preflight) |
| `SQS_BILLING_CONCURRENCY`, `SQS_TENANT_CONCURRENCY`, `SQS_CATALOG_CONCURRENCY`, `SQS_MEMBERSHIP_CONCURRENCY` | `2` | Per-queue consumer concurrency |
| `BILLING_CALLER_PRINCIPAL` | — | Billing's mTLS principal (`cluster.local/ns/billing/sa/commercial-billing`; Helm sets it when `billingCaller.enabled`). Matched against the last `X-Forwarded-Client-Cert` URI; admits Billing to `/api/v1/internal/*` where `readOnlyCallers` confines it to GET ENT-I1 (B-2). Empty disables principal admission |
| `ENT_I1_READ_PRINCIPALS` | — | Comma-separated mTLS principals of the other ENT-I1 read callers; Helm sets it from the enabled `readCallers` where Istio is enforced (staging, prod: `cluster.local/ns/llm-rag/sa/llm-retrieval-generation`, namespace pending Platform; `cluster.local/ns/workflow-app/sa/workflow-definition-service`; `cluster.local/ns/workflow-app/sa/workflow-execution-service-api`; `cluster.local/ns/notification/sa/notification-router` and `…/sa/notification-dispatcher`, rev 1.58). Each is admitted to `/api/v1/internal/*` and confined to GET ENT-I1 by `readOnlyCallers` (rev 1.39). Empty admits none |
| `USAGE_METERING_CALLER_PRINCIPAL` | — | Usage & Metering's mTLS principal (`cluster.local/ns/commercial/sa/commercial-usage-metering`; Helm sets it when `usageMeteringCaller.enabled`, `callers.enabled` and `callers.istio.enabled`, i.e. staging and prod). Admits Usage & Metering to `/api/v1/internal/*` by principal; when set, `drawdownCallerRequired` answers `403` to any other caller on ENT-I3, `x-service-token` or not (UM-OQ-3). Empty (dev, no mesh) leaves ENT-I3 admitted as any internal route |
| `IAM_ORG_BASE_URL` | required | iam-org-membership base URL for I-17 (`GET /api/v1/internal/tenants/:id/plan-context`); `cmd/server` exits without it |
| `IAM_CATALOG_BASE_URL` | required | iam-catalog-admin base URL for CAT-I2 (`GET /api/v1/internal/plans` and `GET /api/v1/internal/plans/:code`); `cmd/server` exits without it |
| `IAM_CATALOG_TIMEOUT` | `10s` | Per-request HTTP timeout for all IAM client calls; override e.g. `"5s"` |
| `OUTBOX_POLL_INTERVAL`, `OUTBOX_BATCH_SIZE`, `OUTBOX_MAX_ATTEMPTS`, `OUTBOX_PUBLISH_CONCURRENCY`, `OUTBOX_CLAIM_LEASE_DURATION`, … | library: `5s`, `50`, `5`, … (Helm `OUTBOX_POLL_INTERVAL: 500ms`, `OUTBOX_PUBLISH_CONCURRENCY: 4`, `OUTBOX_CLAIM_LEASE_DURATION: 10m`; before rev 1.50 Helm set `OUTBOX_CONCURRENCY`/`OUTBOX_CLAIM_LEASE`, which the library does not read) | platform-events outbox runner (`eventcfg.LoadOutbox`) |
| `OUTBOX_RETENTION_DAYS` | `8` | `outbox-prune`: age of published rows to delete |
| `SQS_MAX_RECEIVE_COUNT` | library `5`; Helm `4` (rev 1.50) | Receive count at which a consumer forwards a failing message to its DLQ. Must stay below the queues' RedrivePolicy `maxReceiveCount` (5): at 5 SQS redrives first and the app's forwarding never runs |
| `PROCESSED_EVENTS_TTL_DAYS` | `8` | `processed-events-prune`: age of inbox rows to delete |
| `RECONCILER_TIMEOUT` | `15m` | Deadline for one reconciler job run |
| `RECONCILER_BATCH_LIMIT` | `500` | Page / batch size for reconciler jobs |
| `RECONCILER_STATEMENT_TIMEOUT` | `2m` | Statement timeout on the reconciler's system pool |
| `PROMETHEUS_PUSHGATEWAY_URL` | — (Helm: `http://pushgateway.observability.svc.cluster.local:9091`) | Reconciler pushes its metrics here; empty = no push |
| `APP_NAME` | `commercial-entitlements` | Service name (logs, tracing) |
| `APP_ENV` (or `ENVIRONMENT`) | — | `local`/`dev`/`test`/`staging`/`prod`; the observability `environment` label |
| `OBSERVABILITY_DOMAIN` | `commercial` | Observability `domain` label |
| `APP_PORT` | `8080` | HTTP server port |
| `METRICS_PORT` | `9090` | Prometheus metrics port |
| `LOG_LEVEL`, `OTEL_EXPORTER_OTLP_ENDPOINT`, … | gincommon defaults | Logging and tracing (gincommon) |
| `BUILD_VERSION` | `dev` | Helm sets it from the image tag |
| `DOCS_ENABLED` / `DOCS_AUTH_TOKEN` | `false` / — | Serve Swagger UI and the AsyncAPI viewer; `staging`/`prod` refuse to start with docs on and no token |
| `TEMPORAL_HOST_PORT` | — (Helm: empty) | Temporal frontend for the catalog fan-out starter; empty = no fan-out (§8.6). `cmd/worker`, `cmd/expiry` and `cmd/catalog-refresh` default to `localhost:7233`. Task queues: `TEMPORAL_TASK_QUEUE` (default `ent-catalog-fanout`) and `TEMPORAL_EXPIRY_TASK_QUEUE` (default `ent-expiry-fanout`); there is no namespace setting |
| `SHORTFALL_TOLERANCE_TOKENS` | `10000` | Auto-accept as commercial loss at or below this many tokens (ENT-D11; approved, ENT-D12) |
| `SHORTFALL_TOLERANCE_PCT` | `1` | …and at or below this % of the reported consumption (both must hold; approved, ENT-D12) |
| `SHORTFALL_HIGH_VALUE_TOKENS` | `250000` | Escalate any single shortfall at or above this size (QAS-7; approved, ENT-D12) |
| `SHORTFALL_REPEAT_COUNT` | `2` | Escalate when a tenant reaches this many shortfalls… |
| `SHORTFALL_REPEAT_WINDOW_MONTHS` | `3` | …within this many quota periods (approved, ENT-D12). All shortfall values are adjustable after production review without a code change |
| `SHORTFALL_REVIEW_DAYS` | `7` | `shortfall-report`: an unresolved shortfall older than this is overdue (`CommercialEntitlementsAddonShortfallsUnresolved`). The tenants-per-period threshold is Helm `shortfallAlert.tenantsPerPeriod` (5), not an env var |
| Helm `addonExpiryDeferAlert.maxAgeHours` | `6` | Alert when a pack's expiry has been deferred longer than this (ENT-D8); rendered into the alert rule, not an env var (the design's `ADDON_EXPIRY_DEFER_ALERT_HOURS`) |
| Helm `addonExpiryDeferAlert.maxPacks` | `50` | Alert when more packs than this are deferred at once (the design's `ADDON_EXPIRY_DEFER_ALERT_PACKS`) |
| `FEATURE_ADDON_EXPIRY_SETTLEMENT` | `false` | ENT-D8: settle each due pack through Usage & Metering UM-I2 before expiring it, deferring on failure (reconciler `addon-expiry`). Requires `USAGE_METERING_BASE_URL` |
| `FEATURE_CONVERSION_RESET` | `true` | ENT-D13e (P-6 Option B): on `TenantConverted`, record the reset, delete the month's token counter and rewrite the ceiling with `S = 0`. Must equal Usage & Metering's value in every environment; `false` is the joint rollback state |
| `FEATURE_AUDIT_SHORTFALL_RESOLVED` | `false` | ENT-D11: write AL-5 `billing.token_addon.shortfall_resolved` on every shortfall disposition (auto-accepted at ENT-I3, or resolved through ENT-O7). Turn on per environment once `iam-audit-log` v0.6.0 (which registers the type) is deployed there |
| `FEATURE_AUDIT_EXPIRY_DEFERRED` | `false` | ENT-D8: write AL-5 `billing.token_addon.expiry_deferred` on a pack's first deferral. Turn on per environment once `iam-audit-log` v0.6.0 (which adds the type) is deployed there |
| `USAGE_METERING_BASE_URL` | — (Helm: `http://commercial-usage-metering.commercial.svc:8080`) | Usage & Metering API base URL for UM-I2 (reconciler only). Required when `FEATURE_ADDON_EXPIRY_SETTLEMENT=true` |
| `USAGE_METERING_TIMEOUT` | `30s` | Per-call UM-I2 timeout (Usage & Metering answers after its own ENT-I3 call) |

---

## 13. Deployment and Scaling

### 13.1 Helm chart resources

| Resource | Details |
|---|---|
| `Deployment` | `replicas: 2` base; HPA min 2 / max 8 |
| `Deployment` — worker | `commercial-entitlements-worker` (`cmd/worker`), `replicas: 2`; same ServiceAccount; no ingress; egress to the Temporal frontend, Core, Postgres, Valkey (ENT-D1); with `FEATURE_ADDON_EXPIRY_SETTLEMENT` on also Usage & Metering (UM-I2), which must first admit the label `commercial-entitlements-worker` (§8.8). Not in the chart yet: part of the Temporal fan-out target (TGT-1) |
| `HorizontalPodAutoscaler` | CPU 70 %, memory 75 % (`autoscaling` values) |
| `PodDisruptionBudget` | `minAvailable: 1` |
| `CronJob` — override-expiry | `0 * * * *` (hourly); `cmd/reconciler --job=override-expiry`; expires due overrides and recomputes each affected tenant, without Temporal (§8.7) |
| `CronJob` — addon-expiry | `30 * * * *` (hourly, offset); `cmd/reconciler --job=addon-expiry`; expires due add-on packs, oldest first, after settling each through Usage & Metering UM-I2 when `FEATURE_ADDON_EXPIRY_SETTLEMENT` is on, deferring on failure (ENT-D8, §8.8) |
| `CronJob` — outbox-prune | `0 3 * * *` (daily 03:00 UTC); `cmd/reconciler --job=outbox-prune`; prunes published `outbox_events` rows older than `OUTBOX_RETENTION_DAYS` (8) |
| `CronJob` — processed-events-prune | `0 4 * * *` (daily 04:00 UTC); `cmd/reconciler --job=processed-events-prune`; prunes `processed_events` rows older than `PROCESSED_EVENTS_TTL_DAYS` (8) |
| `CronJob` — quota-reset | `0 0 1 * *` (monthly); `cmd/reconciler --job=quota-reset`; deletes the usage counters of month M−2 (UM-OQ-6), then rewrites (`SET`) every snapshot tenant's ENT-D13 ceiling as `V + Sc` for the new month (ENT-D13b; also renews the TTL, R-1) |
| `CronJob` — catalog-refresh | `15 * * * *` (hourly); `cmd/reconciler --job=catalog-refresh`; fetches the catalog (CAT-I2), and for each plan whose definition (trial profiles included) differs from the one last applied (`plan_catalog_cache`), writes it to the plan cache, recomputes every tenant on the plan (BYPASSRLS pool, `CauseCatalogRefresh`) and marks it applied only if every recompute succeeded (option A, ENT-RISK-4) |
| `CronJob` — shortfall-report | `45 * * * *` (hourly); `cmd/reconciler --job=shortfall-report`; read-only: counts the unresolved add-on shortfall backlog across tenants (`ShortfallRepository.BacklogStats`, BYPASSRLS pool) and pushes the four shortfall gauges behind the shortfall alerts (ENT-D11, QAS-3; §11.2, §11.3) |
| `Job` — migrate | Helm `pre-install`/`pre-upgrade` hook (weight `0`); `cmd/migrate` binary; the Deployment then runs with `RUN_MIGRATIONS=false`; `sidecar.istio.io/inject: "false"` (Postgres only; a sidecar would hang the hook) |
| CronJob pods (all) | Label `app.kubernetes.io/name: commercial-entitlements-reconciler`. Where Istio is enforced (`callers.istio.enabled`): `sidecar.istio.io/inject: "true"` and `sidecar.istio.io/nativeSidecar: "true"` (Kubernetes 1.29+, Istio 1.24+), so callees see our principal and the sidecar exits with the job (rev 1.46) |
| `NetworkPolicy` | Ingress from the same namespace, the gateway namespace and the metrics scraper; Billing and each enabled `readCallers` entry (staging, prod) by namespace **and** pod labels, never a whole caller namespace (§10.2, rev 1.39); egress by port only: DNS, 443 (AWS), 5432/5433 (Postgres/PgBouncer), 6379 (Valkey), 4317 (OTLP), 8080/8081 (in-mesh HTTP: IAM, Audit Log, Usage & Metering), 7233 (Temporal, unused while `TEMPORAL_HOST_PORT` is empty) |
| `AuthorizationPolicy` (`authz-policy.yaml`) | Istio ALLOW policy, rendered when `callers.enabled` and `callers.istio.enabled` (staging, prod). Rule 1: namespaces in `callers.istio.existingCallerNamespaces` (`commercial`, `gateway`, `observability`). Rule 2 (when `billingCaller.enabled`): principal `{callers.istio.trustDomain}/ns/{billingCaller.namespace}/sa/{billingCaller.serviceAccountName}` → `GET /api/v1/internal/tenants/*` only. Istio `paths` support only exact/prefix/suffix, so the app's `readOnlyCallers` narrows this to ENT-I1 (E-5 / BL-OQ-3, B-2). The Deployment receives the same principal as `BILLING_CALLER_PRINCIPAL`. One more rule of the same shape per enabled `readCallers` entry, whose principals the Deployment receives as `ENT_I1_READ_PRINCIPALS` (rev 1.39). A second, DENY policy `*-ent-i3-caller` (when `usageMeteringCaller.enabled`) refuses `POST */entitlements/drawdown` (ENT-I3) from any principal but `{trustDomain}/ns/{usageMeteringCaller.namespace}/sa/{usageMeteringCaller.serviceAccountName}`; Usage & Metering is in `commercial`, which Rule 1 admits, so only a DENY can narrow it. The Deployment receives that principal as `USAGE_METERING_CALLER_PRINCIPAL` (UM-OQ-3) |
| `ServiceMonitor` | Scrape `:9090/metrics` every 30 s |
| `PrometheusRule` | Alerts in §11.3; a second rule set for platform-audit delivery |
| `Ingress` or `HTTPRoute` + Envoy Gateway `SecurityPolicy` (CORS) / `BackendTrafficPolicy` | Rendered only when `ingress.enabled` (default `false`) |
| Pod security | `runAsNonRoot: true`, `readOnlyRootFilesystem: true`, `drop: ALL` capabilities (values `podSecurityContext` / `securityContext`) |
| `Secret` | `<release>-secrets` from `secretValues`, unless `existingSecret` names one |

### 13.2 Resource requests/limits

```yaml
resources:
  requests:
    cpu: 100m
    memory: 256Mi
  limits:
    cpu: 500m
    memory: 512Mi
```

### 13.3 Rollout strategy

`RollingUpdate` with `maxSurge: 0`, `maxUnavailable: 1`. The migrate Job runs before the Deployment update (Helm pre-upgrade hook). With 2+ replicas and the PDB, one pod is replaced at a time.

---

## 14. Testing Strategy

| Layer | Location | Tags | Coverage target |
|---|---|---|---|
| Unit | `test/unit/` | (default) | Domain logic, service layer, mock ports |
| Postgres integration | `test/postgres/` | `-tags=integration` | Repositories, RLS, migrations, grants against testcontainers Postgres |
| Messaging integration | `test/integration/` | `-tags=integration` | Glue codec and wire format |
| Temporal | `internal/adapter/temporal/*_test.go` | (default) | Workflows and activities in the Temporal test suite (`make test-ci` runs them separately) |
| End-to-end | `test/e2e/` | `-tags=e2e` | HTTP stack against Postgres |
| Helm | `test/helm/` | `-tags=helm` | Rendered chart: access matrix, read callers, Usage & Metering caller, catalog-refresh CronJob |

### 14.1 Key test cases

Rows marked **Target** test a target of §16.1 and are written with it: TGT-1 (Temporal fan-out: paging, `FANOUT_*` bounds, continue-as-new, `OverrideExpiryFanoutWorkflow`, workflow-ID reuse, guarded expiry delete), TGT-2 (ENT-O5 `shortfall_id`). The built workflows are covered by `internal/adapter/temporal/*_test.go`.

| Test | Layer | Verifies |
|---|---|---|
| Override upsert + history row in same tx | Postgres | ENT-INV-2, transactional atomicity |
| Stale `record_version` discard | Unit | ENT-INV-1 |
| RLS cross-tenant isolation | Postgres | §10.3 — `commercial_entitlements_app` cannot read other tenant rows (`rls_test.go`, `tenant_binding_test.go`) |
| `api_rate_limit_rps` cannot be null | Unit | ENT-INV-4, `chk_rps_never_null` constraint |
| ENT-I1 Valkey miss → Postgres fallback | Integration | §6.2 read path |
| `TenantPlanChanged` consumer idempotency | Integration | §7.4 inbox dedup |
| FIFO drawdown across two packs | Postgres | ENT-I3 §5.4 |
| Snapshot upsert concurrency guard | Postgres | §9.2 `WHERE version < EXCLUDED.version` |
| CAT-I2 contract test | Integration | Catalog LLD shape compatibility |
| I-17 contract test | Integration | Core LLD I-17 response shape |
| `CatalogFanoutWorkflow` replay and determinism | Unit (Temporal test suite) | §8.6 — workflow code is deterministic; history replays |
| **Target (TGT-1).** Fan-out recomputes only tenants on the changed plan | Postgres + Temporal test env | §8.6 step 2 |
| **Target (TGT-1).** Concurrency bound respected | Unit (Temporal test suite) | `FANOUT_MAX_PARALLEL` never exceeded |
| **Target (TGT-1).** Duplicate trigger starts no second run | Integration | Workflow ID reuse policy; `AlreadyStarted` = ack |
| No-op recompute writes nothing | Postgres | ENT-INV-6 |
| Drawdown above balance records a shortfall, audit row and metric in one tx | Postgres | ENT-D9, QAD-4, QAS-1 |
| Replayed ENT-I3 (same `request_id`) draws nothing and creates no second shortfall; several requests per period; a request spanning packs writes one ledger row per pack (`test/postgres/drawdown_ent_i3_test.go`) | Postgres | QAD-1, QAD-4, ENT-INV-3 |
| ENT-O7 resolve requires resolution and reason; resolved is final | Unit + Postgres | QAS-3 |
| Shortfall within tolerance auto-accepted and audited in the ENT-I3 transaction | Postgres | QAS-5 |
| Correction/escalation dispositions require `disposition_ref`; owner derived | Unit + Postgres | QAS-6 |
| High-value and repeated shortfalls escalated and never auto-accepted, even within tolerance | Postgres | QAS-7, ENT-D12 |
| **Target (TGT-2).** ENT-O5 with `shortfall_id` for another tenant or a resolved shortfall is rejected | Postgres | ENT-O5 |
| Shortfall, upstream-error, consumer-lag and job-staleness alert thresholds (`make alerts-test`) | Unit (promtool rule test) | §11.3 |
| Usage & Metering down at pack expiry: pack stays active, deferral recorded (AL-5 `expiry_deferred` once, behind `FEATURE_AUDIT_EXPIRY_DEFERRED`), retried next run; expiry after settlement uses the re-read row (`test/unit/addon_expiry_settlement_test.go`, `test/postgres/addon_expiry_deferral_test.go`) | Unit + Postgres | ENT-D8, QA-4, QA-6 |
| Deferred pack expired after a successful drawdown; deferral fields cleared | Postgres | §8.8 step 2 |
| **Target (TGT-1).** Continue-as-new over > `FANOUT_PAGE_SIZE × FANOUT_PAGES_PER_RUN` tenants | Unit (Temporal test suite) | §8.6 step 5 |
| **Target (TGT-1).** Temporal down → message not acked, refresh CronJob recovers | Integration | §9.7 |
| **Target (TGT-1).** `OverrideExpiryFanoutWorkflow` replay and determinism | Unit (Temporal test suite) | §8.7 |
| **Target (TGT-1).** Duplicate expiry run for the same hour starts no second workflow | Integration | Workflow ID `ent-expiry-fanout:{window_end}` |
| **Target (TGT-1).** Operator extends an override while expiry runs | Postgres | §8.7 step 4 guarded delete — operator change wins |
| **Target (TGT-1).** Expiry of several overrides recomputes the tenant once | Postgres | §8.7 step 4 |
| **Target (TGT-1).** Trial-scoped override expiry | Postgres | `trial_entitlement_overrides` in scope |
| Ceiling after a mid-period drawdown = `V' + S'` (unchanged); after pack expiry = `V'' + S'` | Unit + Valkey | ENT-D13a |
| Month rollover: `quota-reset` rewrites the ceiling as `V + Sc` for the new month (a `SET`, not `SET NX`) | Integration | ENT-D13b |
| Unlimited tenant: ceiling = `unlimited`, never deleted; refreshed by R-1; `DEL` only for a gone tenant (F1) | Unit + Valkey | ENT-D13c, ENT-INV-8 |
| Ceiling write fails twice then succeeds → `retried`; fails 3× → `failed`, metric + alert | Unit | ENT-D13d |
| `TenantConverted` with conversion reset on → counter deleted, ceiling `S = 0` | Integration | ENT-D13e |

### 14.2 CI pipeline gates

**Application tests:**
As built (`.github/workflows/ci.yml` → `validate-test.yml`, `validate-quality.yml`, on every PR and push to `main`):
- `make test-ci` — unit, Postgres (`-tags=integration`, incl. RLS isolation) and integration tests with the race detector, then the Temporal tests; coverage gate ≥ 95 % (`.github/scripts/coverage-gate.sh`)
- `make test-e2e` (`-tags=e2e`)
- `go-arch-lint` — dependency rule enforcement (`.github/scripts/arch-lint.sh`)
- Swagger staleness (`check-swagger-stale.sh`) and AsyncAPI → JSON schema sync (`schema-gov`)
- `golangci-lint`, `go vet`, gofmt, `go mod tidy`, `govulncheck`, Helm lint + template + kubeconform

**Schema governance (`.github/workflows/schema-registry.yml`):**

| Job | Trigger | Steps |
|---|---|---|
| `pr-check` | PR to `main` touching `api/asyncapi.yaml` or `eventbus/schemas/**` | `schema-gov validate` (syntax, draft-07, open-schema guard, AsyncAPI↔schema coverage); `schema-gov diff --registry commercial-entitlements-events` against the staging registry (read-only) |
| `staging` | Push to `main` touching the same paths | validate; `SCHEMA_FREEZE` check (environment variable); diff; register (staged by `stage-produced-event-schemas.sh`); schema changelog; emit metrics (CloudWatch + logs) |
| `production` | Release published | Same as `staging`, against the production registry |

The AsyncAPI → JSON drift gate runs in `validate-test.yml` ("Event schema sync check").

**Additional enforcement scripts** (`.github/scripts/`, run in `validate-quality.yml`):
- `check-outbox-access.sh` — no hand-rolled SQL against `outbox_events` outside `adapter/outbound/eventbus/`
- `check-forbidden-events-bypass.sh`, `check-events-platform.sh` — no raw `aws-sdk-go-v2` SNS/SQS calls; all publish/consume via `platform-events`
- `check-database-access.sh` — database access only through `platform-pgcommon`
- a check that rejects a non-`LOCAL` `SET app.tenant_id` (RLS-6)
- `check-metric-naming.sh`, `metrics-registry-lint.sh`, `metricslint.sh` — metric names, registry and observability standard

---

## 15. GDPR, Data Lifecycle, and Compliance

### 15.1 Personal data inventory

| Table | Personal data? | Fields | Retention |
|---|---|---|---|
| `entitlement_overrides` | Indirect | `set_by` (operator UUID — not end-user PII) | Until override deleted or tenant purged |
| `entitlement_override_history` | Indirect | `actor_id` (operator UUID) | Platform standard audit retention; kept after `TenantMembershipsPurged`, archivable after offboarding (B-2) |
| `entitlement_snapshots` | No | No PII | Until tenant offboarded |
| `tenant_trial_assignments` | Indirect | `set_by` (operator UUID) | Until conversion or purge |
| `quota_addons` | No | `billing_ref` (non-PII reference) | Retained (financial record; referenced by `quota_addon_drawdowns` / `quota_addon_refunds`). Status moves to expired/consumed/revoked/refunded/forfeited; purge forfeits, never deletes (E-9) |
| `quota_addon_drawdowns` | No | — | 7 years (financial record) |
| `quota_addon_shortfalls` | Indirect | `resolved_by` (operator UUID) | 7 years (financial record) |
| `pending_audit_entries` | Indirect | Included in `entry` JSON | Until delivered (deleted post-delivery) |

End-user PII (name, email, address) is never stored in this service.

### 15.2 Tenant purge (`TenantMembershipsPurged`)

On receipt of `TenantMembershipsPurged`:
1. Delete all `entitlement_overrides` rows for the tenant.
2. Delete `tenant_trial_assignments` row.
3. Delete all `trial_entitlement_overrides` rows.
4. Set every `active` `quota_addons` row to `status = 'forfeited'`, `remaining_tokens = 0`, with one AL-5 `billing.token_addon.revoked` entry each (QA-3, E-9). Rows are kept: the drawdown and refund ledgers reference them `ON DELETE RESTRICT`.
5. Delete `entitlement_snapshots` row.
6. Evict `ent:tenant:{id}` from Valkey.
7. Do **not** delete `entitlement_override_history` (immutable audit record, platform audit retention, archivable after offboarding — B-2), `quota_addons`, `quota_addon_drawdowns`, `quota_addon_refunds` or `quota_addon_shortfalls` (financial records, 7 years).
8. Do **not** emit `TenantEntitlementsChanged` after purge.

All steps atomic in the consumer's inbox transaction, as the app role with `app.tenant_id` bound to the purged tenant (rev 1.42).

> **As built (rev 1.50):** both queues that deliver `TenantMembershipsPurged` (`tenant-entitlements-q`, `handleOffboard`; `membership-entitlements-q`, `handlePurge`) run steps 1–4 in the inbox transaction: forfeit the packs (step 4), delete every `entitlement_overrides` row with a `removed` history row and a `config.entitlement_override.removed` AL-5 entry each (reason `tenant purged`, Commercial system actor; step 1, `OverrideService.PurgeOverridesForTenant`), and delete the trial assignment and trial overrides (steps 2–3, `TrialService.DeleteTrialDataForTenant`, with no recompute of its own). Any failure fails the transaction and the event is redelivered. The overrides are deleted with `DELETE … RETURNING` and only the returned rows get history and audit, so when both queues deliver at once the transaction that loses the race writes nothing (one `removed` row per override). The purge's audit idempotency key includes the row's `updated_at`, because `record_version` restarts at 1 when an override is set again after a removal. The handler then recomputes once. Steps 5–6 happen through the recompute that follows: Core's I-17 answers `TENANT_NOT_FOUND` for a purged tenant, and `ForgetTenant` deletes the snapshot, `ent:tenant:{id}` and the ceiling key (F1).

### 15.3 Data residency

This service does not store `tenants.residency_mode`. It is read from I-17 at compute time only and never persisted (CD-37). No cross-region data handling occurs here.

---

## 16. Open Questions and Sign-off Register

### 16.1 Open items

**Total open gaps: 13** | **Updated: 2026-12-04**

| Category | Items | Count |
|---|---|---|
| AI team | ENT-D3 (`model_tier` model names — awaiting R-1, R-2, R-4 responses) | 1 |
| Infra / Cluster operator | Temporal namespace, retention, `TEMPORAL_HOSTPORT`, mTLS certificate, NetworkPolicy egress, server version | 6 |
| Commercial + AI team (UM-OQ-1 follow-ups) | UM-OQ-14, UM-OQ-15 (Entitlements builds), UM-OQ-16 (AI team) | 3 |
| Commercial Entitlements — design targets (rev 1.51) | TGT-1 Temporal fan-out, TGT-2 ENT-O5 `shortfall_id`, TGT-5 per-route latency SLOs (TGT-3 and TGT-4 built in rev 1.52) | 3 |

**Not counted as gaps:** ENT-D6 live DB calls (operations task at go-live, not development); Workflow team sign-off (standard housekeeping, unblocked on LLD publication); ENT-D7 (code complete, closed 2026-11-22).

Previously resolved: ENT-D1, ENT-D4, ENT-D7 (17 Nov), ENT-D8, ENT-D9, ENT-D11, ENT-D12, B-2, ENT-D13 (18 Nov; confirmed as authoritative by UM-OQ-1, 30 Nov); ENT-D10 Commercial confirmations recorded (22 Nov); ENT-D2 + B-3 closed by the Tender team (27 Nov); PGC-1, PGC-2, PGC-3 (platform-gincommon v2.9.0) and PGP-1 (platform-pgcommon v2.2.0) closed (4 Dec, rev 1.57)

#### Commercial Entitlements — design targets kept in rev 1.51 (5 gaps)

---

Rev 1.51 decided every part of the design that was not built: the rest was dropped (revision history), and these stay as targets. Each section that describes one labels it **Target (rev 1.51)**.

| # | Target | Owner | Trigger | Sections |
|---|---|---|---|---|
| TGT-1 | Temporal fan-out: `CatalogFanoutWorkflow` with paging, `FANOUT_*` bounds and continue-as-new (ENT-D1), `OverrideExpiryFanoutWorkflow` (ENT-D4), the worker Deployment, fan-out metrics and alerts. Until then the `catalog-refresh` and `override-expiry` CronJobs are the supported path | Commercial Entitlements (+ Platform for Temporal access) | ENT-D10 Temporal access granted **and** a plan's tenant count exceeding what one 15-minute `catalog-refresh` run covers (~9,000 tenants at 100 ms each) | §8.6, §8.7, §9.7, §11.2, §11.3, §13.1, §14.1, §20.5, §21.4, §21.5 |
| TGT-2 | ENT-O5 `shortfall_id` on a correction grant and AL-5 `config.quota_addon.corrected`. Today the `entitlement_correction` disposition links its correction only through `disposition_ref` | Commercial Entitlements with Audit Log (Audit Log registers the entry type) | The next ENT-D11 work | §5.4 ENT-O5, ENT-O7, §14.1, §20.6 |
| TGT-3 | ~~Metrics: consumer lag, upstream errors, open shortfalls~~ **Built rev 1.52** (§11.2) | Commercial Entitlements | — | §11.2 |
| TGT-4 | ~~Shortfall, upstream-error and consumer-lag alerts~~ **Built rev 1.52** (§11.3) | Commercial Entitlements | — | §11.3 |
| TGT-5 | Per-route latency SLOs (recording and alert rules per route) | Commercial Entitlements with Platform observability | Before production go-live | §11.1, §21.1 |

#### Platform library gaps — closed in rev 1.57

| # | Gap | Closed by | Now |
|---|---|---|---|
| PGC-1 | No helper for span kind, span links or reading a span's id (`gincommon.Tracer` is OpenTelemetry's `trace.Tracer`) | platform-gincommon v2.9.0: `StartSpan`, `WithSpanKind`/`WithSpanLink`/`WithSpanAttribute`, `SpanRefFromContext` | `cmd/server/hooks.go` uses them; no OpenTelemetry import |
| PGC-2 | No Pushgateway helper | platform-gincommon v2.9.0: `PushMetrics(ctx, PushConfig)` | `cmd/reconciler` pushes with it; no `prometheus/push` import |
| PGC-3 | The Problem Details schema had no Swagger 2.0 form; `swag` named definitions after gincommon's internal package | platform-gincommon v2.9.0: `problem.SwaggerDefinitions()`, `problem.StandardResponses()` | `make swag` merges them with `tools/swaggerproblem` |
| PGP-1 | No classifier for a row-level security violation (a plain permission denial is also SQLSTATE 42501) | platform-pgcommon v2.2.0: `IsRLSViolation`, `IsInsufficientPrivilege` | `postgres.isRLSViolation` calls it; needs English `lc_messages` |

#### Commercial Team with Platform (1 gap)

---

**ENT-D10 — Temporal namespace and access (new, from ENT-D1)**

The fan-out workflow needs, on the platform Temporal cluster: the `commercial-entitlements` namespace provisioned (with retention), the frontend address for `TEMPORAL_HOSTPORT`, client credentials or mTLS for the `commercial` / `commercial-entitlements` identity, and egress from namespace `commercial` to the Temporal frontend.

**Workflow team response (22 Nov 2026):** Namespace `commercial-entitlements` agreed in principle under the one-namespace-per-domain rule. Queue names `ent-catalog-fanout` and `ent-expiry-fanout` confirmed non-conflicting with Execution queues. Workflow uses Go SDK v1.46.0 — Commercial must pick a compatible SDK once the cluster operator states the server version. All five infrastructure items (namespace creation, retention, `TEMPORAL_HOSTPORT`, mTLS certificate, NetworkPolicy, server version, `tctl` access) require cluster-operator action; Workflow services hold no cluster-admin rights.

**Commercial team confirmations (22 Nov 2026):**
- ✅ **Port:** `8080` — confirmed final (`deploy/helm/values.yaml`: `service.port: 8080`, `APP_PORT: "8080"`). Workflow may lock this in their egress rules.
- ✅ **Pod label:** `app.kubernetes.io/name: commercial-entitlements` — confirmed final (`deploy/helm/templates/deployment.yaml`). Workflow may lock this in both their Helm charts.
- ✅ **Freshness fallback:** 10-minute stale-TTL (`ENTITLEMENTS_STALE_TTL`) accepted. Workflow adjusts if a shorter value is later agreed.
- ✅ **Commercial Temporal SDK:** currently `go.temporal.io/sdk v1.30.0` (`go.mod`). Workflow uses v1.46.0. Both SDKs must be compatible with the server version — Commercial will upgrade to match the server major version once the cluster operator confirms it. No blocking issue on queue names or task semantics.
- ⬜ **LLD v1.15 in design repository:** pending manual publication — the only remaining Commercial action.

**Outstanding cluster-operator actions:**
- [ ] Provision namespace `commercial-entitlements` with retention
- [ ] Share `TEMPORAL_HOSTPORT` (Temporal frontend address)
- [ ] Issue mTLS certificate for identity `commercial` / `commercial-entitlements`
- [ ] Confirm NetworkPolicy: egress from `commercial` namespace to Temporal frontend on port 7233
- [ ] Confirm Temporal server version (Commercial worker must use a compatible SDK)
- [ ] Confirm `tctl --namespace commercial-entitlements` access for runbook operations

**Owner:** Platform (cluster operator) | **Status:** Commercial confirmations recorded 2026-11-22; infrastructure pending cluster operator. Half of the TGT-1 trigger.

---

#### Commercial + Product — Joint Decisions (2 open; ENT-D5 closed)

---

**~~ENT-D5 — `TENANT_NOT_ACTIVE` for `past_due` tenants (CD-53)~~ — Closed Nov 2026**

`past_due` = full access confirmed. Grace period granted as payment failure may be temporary. No code change required — Entitlements maps `past_due` → `grace_period`, which keeps full access (CD-42; state values in §8.5, rev 1.42).

---

**ENT-D6 — Trial profile limit numbers**

The `plan_trial_profiles` table in Catalog has 6 rows (3 plans × 2 profiles: `trial_specific` + `reduced_plan`), and all their values are populated and equal the table below (checked against Catalog, rev 1.62).

**Proposed values (Product decision memo, 18 Nov 2026):**

| Limit | Starter `trial_specific` | Starter `reduced_plan` | Pro `trial_specific` | Pro `reduced_plan` | Enterprise `trial_specific` | Enterprise `reduced_plan` |
|---|---|---|---|---|---|---|
| `llm_token_quota_monthly` | 150,000 | 250,000 | 1,000,000 | 2,500,000 | 2,500,000 | 10,000,000 |
| `api_request_budget_monthly` | 50,000 | 125,000 | 500,000 | 1,250,000 | 2,500,000 | 10,000,000 |
| `api_rate_limit_rps` | 5 | 10 | 20 | 50 | 50 | 200 |
| `workflow_template_limit` | 3 | 5 | 10 | 25 | 20 | 100 |
| `tender_limit` (→ `concurrent_tender_limit`) | 5 | 10 | 25 | 125 | 50 | 500 |

No column is left `NULL`, so no trial inherits an unlimited Enterprise value. **Rollout:** after approval an operator applies the six rows with Catalog `PATCH /api/v1/operator/plans/:code/trial-profiles/:profile`; Catalog emits `PlanCatalogChanged`, and the hourly `catalog-refresh` job (or, once TGT-1 is built, `CatalogFanoutWorkflow`, §8.6) recomputes the trial tenants on each plan. No further Entitlements code change; E-6 (rev 1.24) was required for default trial tenants (no assignment row) to receive the Trial-Specific values at all. **Open Product points:** a trial crossing month-end receives two monthly quotas (quota resets on the 1st, UTC); token budgets to be validated with Finance against trial volume and model cost; on exhaustion a trial tenant may buy token add-ons (`addon_eligibility.llm_tokens`, E-10; Billing enforces the trial cap, HLD v0.69 P-5), or the product prompts conversion, or Sales assigns `reduced_plan` or `full_plan`.

**Field name note:** the API field and column is `tender_limit`, not `concurrent_tender_limit` (CD-16b, Catalog `dto.go:77`).

**Migration 000003 updated (2026-11-22):** `plan_trial_profiles` seed rows now included with all five limit columns populated. Fresh installs and CI containers get the values automatically — no API calls needed. Existing live/staging DBs (migration already applied) still require the 6 PATCH calls after CD-51 approval.

**Owner:** Product (Finance for the token budgets) | **Status:** Migration seeded — pending CD-51 (Product + Finance approval) before executing 6 PATCH calls on existing DBs; required before trial commercial launch

---

#### Commercial + AI team — follow-ups to UM-OQ-1 (ENT-D13 adopted 30 Nov 2026; 3 gaps)

UM-OQ-1 (one writer of the Gateway token limit) is closed with ENT-D13 (§16.2, HLD v0.73). These open items are tracked in the Usage & Metering LLD §16.1:

| # | Item | Owner | Blocks |
|---|---|---|---|
| UM-OQ-14 | **Entitlements side built (rev 1.31).** Write the explicit unlimited sentinel instead of `DEL` (ENT-D13c). The Rate Limit Service treats the sentinel as no limit and an absent key as `ENTITLEMENT_UNAVAILABLE` | **Entitlements** (sentinel) + AI team (reader) | Rate Limit Service fail-closed go-live |
| UM-OQ-15 | **Built (rev 1.31).** Publish `V + Sc`, rewrite on every ENT-D13b trigger, reset at rollover, and stop treating the ceiling write as best-effort (ENT-D13a, b, d) | **Entitlements** | Mid-period settlements (UM-I2) with `FEATURE_ADDON_DRAWDOWN` |
| UM-OQ-5 | **Built (rev 1.33), off by default.** Settle through UM-I2 before expiring a pack (ENT-D8); `FEATURE_ADDON_EXPIRY_SETTLEMENT` turns it on once Usage & Metering serves UM-I2 and admits the reconciler pods | **Usage & Metering** (serve UM-I2), then Entitlements (flag) | Correct mid-month expiry |
| UM-OQ-16 | Rate Limit Service fail-closed contract: one refresh and re-read, then deny `ENTITLEMENT_UNAVAILABLE` (retryable), metric, alert at more than 5 min or more than 10 tenants; distinct from CD-57 fail-open | **AI team** | Usage & Metering token restores |

---

#### Commercial + Usage & Metering — Joint Decision (ENT-D8 resolved; none open)

---

#### Commercial + Finance/Legal — Joint Decision (B-2 resolved; none open)

---

#### Product only — Proposed (1 gap)

---

**ENT-D3 — `model_tier` actual model names (CD-41)**

The `model_tier` field returns tier labels only (`basic`/`standard`/`premium`). Usage & Metering cannot render the Gateway allow-list until Product confirms which models each tier allows (LLM OQ-112, BIZ-4).

**Proposed table (Product decision memo, 18 Nov 2026).** Tiers differ only for `draft` and `judge`. Embedding is the same on every plan, because the model is fixed per index (LLM IG-2) and a plan change must not force a re-index; it is multilingual for Arabic. The judge is from a different family from the drafter (VER-3).

| Task class | `basic` (Starter) | `standard` (Pro) | `premium` (Enterprise) |
|---|---|---|---|
| `draft` | Claude Haiku | Claude Sonnet | Claude Sonnet; Claude Opus for compliance sections and long-form runs |
| `judge` | Amazon Nova Pro | Amazon Nova Premier (or Nova Pro) | Claude Sonnet for an Opus draft; Nova Premier for a Sonnet draft |
| `extract`, `refine-instruction` | Claude Haiku | Claude Haiku | Claude Haiku |
| `refine-query` | Amazon Nova Micro | Amazon Nova Micro | Amazon Nova Micro |
| `embed` / `rerank` | `bge-m3` / `bge-reranker-v2-m3` (self-hosted) | same | same |

Virtual model names, one task class each: `draft-basic`, `draft-standard`, `draft-premium`, `draft-premium-max`, `judge-basic`, `judge-standard`, `judge-premium`, `extract`, `refine-query`, `refine-instruction`, `embed`, `rerank`; the allow-list is cumulative. **Before approval:** confirm each model in Bedrock ap-south-1 without a cross-region inference profile (me-central-1 later); AI-team English and Arabic evaluation of each draft/judge pair; Finance costs each tier against the plan quotas. Exact model IDs are pinned in the Model Profiles after evaluation. **No Entitlements change:** this service keeps serving the label; the AI team writes the Model Profiles and allow-list, Usage & Metering renders the tenant's tier.

**Product decision PD-LLM-1 — Tiered Model Profiles (proposed).** Principles: (1) plan differentiation only for `draft` and `judge`; (2) retrieval, embedding, reranking, extraction and refinement use common platform-wide models; (3) `bge-m3` the sole embedding model; (4) `bge-reranker-v2-m3` the sole reranking model; (5) judge from a different model family than the drafter; (6) Enterprise uses Sonnet by default, Opus only for explicitly defined premium-generation scenarios; (7) virtual model names are fixed-task aliases; (8) each alias maps to an exact Bedrock model ID through configuration; (9) any model replacement passes the English and Arabic evaluation suites before promotion.

**Required before approval:** R-1 Bedrock availability in ap-south-1 (AI team); R-2 Arabic evaluation results for each draft/judge pair (AI team); R-3 Finance validation against the Starter, Pro and Enterprise token quotas; R-4 explicit routing rules for `draft-premium-max` (Product with the AI team; candidate in the memo: premium tier, compliance-critical section per the Domain Profile, long-form run only).

**Owner:** Product (AI team R-1/R-2, Finance R-3) | **Status:** PD-LLM-1 proposed — pending Product approval after R-1 to R-4 (CD-41)

---

#### Tender Team — All gaps closed (27 Nov 2026)

---

~~**ENT-D2 + B-3 — Tender Service identity**~~ — **Closed 2026-11-27**

Tender team confirmed: namespace `tender-app`, ServiceAccount `tender-service`, pod label `app.kubernetes.io/name: tender-service`. `concurrent_tender_limit` is enforced inside the Tender Service's own serialisable transaction (no Valkey counter). §10.2 and §7.1.2 updated; both items are in the §16.2 register. Our Helm `readCallers` entry follows when the Tender Service has an ENT-I1 client (§10.2).

**Owner:** Tender Team | **Status:** Closed 2026-11-27

### 16.2 Resolved decisions (full register)

| CD | Decision | Resolved by | Date |
|---|---|---|---|
| CD-2 | Boolean/numeric override split kept; boolean → Core O-4; numeric → Entitlements | TL | 2026-10-15 |
| CD-4 | Entitlements Service owned by Commercial Team | Architecture | 2026-10-01 |
| CD-6 | Trial entitlement profiles (4 types) owned by Entitlements | Commercial Team | 2026-10-20 |
| CD-11 | AI Team owns access-log feed to Usage & Metering end-to-end | AI Team / Platform | 2026-10-18 |
| CD-12 | Quota period = UTC calendar month | Commercial Team | 2026-10-22 |
| CD-16b | `tender_limit` (Catalog column) maps to `concurrent_tender_limit` (Entitlements domain); no rename | Catalog Team | 2026-10-25 |
| CD-21 | Audit entries use AL-5 v0.29 taxonomy (`config.*` prefix) | Audit Team | 2026-10-15 |
| CD-27 | `entitlement_snapshots.cause` enum defined here; Billing/Core events map to `lifecycle` cause | Commercial Team | 2026-10-28 |
| CD-29 | Workflow namespace = `workflow-app`; Definition (`workflow-definition-service`) and Execution (`workflow-execution-service-api`) are the ENT-I1 callers. Admission is Helm `readCallers` entries (rev 1.39: no environment had admitted them), enabled in rev 1.41 after Workflow confirmed the identities (reply of 2026-11-30); staging and prod only | Workflow Team | 2026-11-02 |
| C-COM-3 | Notification (`notification-system`; ServiceAccounts `notification-router` and `notification-dispatcher`, namespace `notification`) is admitted to ENT-I1 only, as two Helm `readCallers` entries matched by service account and pod label. Pod labels `app.kubernetes.io/name: notification-router` / `notification-dispatcher` were **confirmed by Notification on 5 Dec 2026**. Notification caches 300 s and falls back to the platform brand on a failed read. Branding is answered by C-COM-6 below; open: whether Product adds a `chat_integrations` key (N-OD2) | Notification Team (hand-off 2026-12-05) | 2026-12-05 |
| C-COM-6 | ENT-I1 returns `custom_branding`, the plan's `branding_level` enum (`none` \| `logo`) as Catalog defines it, passed through (no derived boolean). It is **not** in `feature_flags`: branding is a plan column, not a boolean `feature_set` key, and Catalog will not add a duplicate boolean. Stored per snapshot (000014); notification treats anything but `none` as branded. Catalog confirmed the names `custom_branding`, `none`, `logo` as stable (5 Dec 2026) | Notification Team, Catalog (hand-off 2026-12-05) | 2026-12-05 |
| CD-30 | Fail-closed rule — callers must 503, never default to unlimited or Starter value | Architecture | 2026-10-15 |
| CD-33 | Tender Service is a direct consumer of ENT-I1 (not via event bus) | Tender Team | 2026-10-30 |
| ENT-D2 | Tender Service identity confirmed: namespace `tender-app`, ServiceAccount `tender-service`, pod label `app.kubernetes.io/name: tender-service`. ENT-I1 admission by Helm `readCallers` once the Tender Service has a client (§10.2) | Tender Team | 2026-11-27 |
| B-3 | `concurrent_tender_limit` enforcement model: API-only (ENT-I1 response), with the race closed inside the Tender Service's own serialisable transaction: count of active tenders and the new assignment commit in one transaction, retry on a serialisation conflict, `409 TENDER_LIMIT_REACHED` on cap breach; no Valkey counter | Tender Team + Commercial Team | 2026-11-27 |
| CD-37 | Data residency not stored here; read from I-17 at compute time only | Platform | 2026-10-20 |
| CD-42 | `past_due` → `active` state (full access during dunning); existing workflow/tender runs continue; banner-only signal (as built: `past_due` → `grace_period`, full access; §8.5, rev 1.42) | Commercial Team | 2026-11-02 |
| CD-53 | `past_due` = full access confirmed (CD-42 re-confirmed); no code change required; Entitlements maps `past_due` → `active` (as built: `grace_period`, full access; §8.5, rev 1.42) | Commercial + Product | 2026-11-16 |
| CD-44 | `entitlement_snapshots` is a rebuildable cache; not a source of truth; operator rebuild endpoint provided (rev 1.51: that route was dropped; ENT-I1b is the per-tenant rebuild path, §20.1) | Commercial Team | 2026-11-02 |
| CD-45 | LLM rollout flags (e.g. `llm.refiner.*`) are LLM Team config; not plan grants; not served by Entitlements | LLM Team | 2026-10-25 |
| CD-51 | 4 trial profiles built in Catalog LLD Nov 2026; `full_plan` owned by Catalog; `custom` owned by Entitlements | Catalog + Commercial | 2026-11-05 |
| CD-55 | Token add-on balance via `quota_addons` + `quota_addon_drawdowns`; FIFO draw; 12-month expiry | Commercial Team | 2026-11-14 |
| ENT-D1 | `PlanCatalogChanged` fan-out as a Temporal workflow from Phase 1: affected tenants only, parallel activities under configurable concurrency, platform Temporal cluster (§8.6). Rev 1.51: a target (TGT-1), not built; the `catalog-refresh` CronJob is the supported path until then | Commercial Team (TL discussion) | 2026-11-17 |
| ENT-D4 | Override expiry as a dedicated Temporal workflow (`OverrideExpiryFanoutWorkflow`) in Phase 1, same batching, concurrency, retry and observability model as ENT-D1 (§8.7). Rev 1.51: a target (TGT-1), not built; the `override-expiry` CronJob is the supported path until then | Commercial Team (resolved by the ENT-D1 decision) | 2026-11-17 |
| ENT-D7 | On `TenantConverted`, `tenant_trial_assignments` and `trial_entitlement_overrides` are deleted; commercial `entitlement_overrides` stay in effect. A trial benefit meant to persist must be re-created as a commercial override before or during conversion (ENT-INV-7). Separates trial incentives from contractual entitlements. **Code complete** (`tenant_consumer.go` → `handleOffboard`, single transaction, ENT-INV-7 enforced; `TenantConverted` arrives from Realm Provisioner on `tenant-entitlements-q`) | Commercial Team | 2026-11-22 |
| ENT-D9 | Drawdown shortfalls are recorded, not silently absorbed: drain all balances, persist the uncovered amount as a reconciliation record, emit an audit event, increment metrics and alert above configurable thresholds; silent absorption rejected. Resolution policy → ENT-D11 | Commercial + Product | 2026-11-18 |
| ENT-D11 | Every shortfall gets a formal disposition: at or below tolerance auto-accepted as commercial loss; above it operator review resolving as accepted loss, entitlement correction, metering correction or billing escalation; all audited and linked to the shortfall; Commercial owns loss acceptance and billing escalation, Entitlements balance corrections, Usage & Metering usage corrections; repeated or high-value shortfalls escalated regardless (QAS-5 to QAS-7) | Commercial + Product | 2026-11-18 |
| ENT-D12 | Shortfall defaults approved: tolerance 10,000 tokens and 1 %, high-value 250,000 tokens, repetition 2 within 3 periods; configuration-driven, adjustable after production review; high-value or repeated shortfalls always go to operator review and Commercial escalation | Commercial | 2026-11-18 |
| ENT-D8 | Add-on packs stay active past expiry when final usage reconciliation cannot complete because Usage & Metering is unavailable; retried on every `addon-expiry` reconciler run and expired only after a successful drawdown; deferrals measured and alerted (first-deferral audit entry pending Audit Log's `expiry_deferred` type, rev 1.33); reconciliation correctness over strict expiry timing (§8.8, QA-4, QA-6) | Commercial + Usage & Metering | 2026-11-18 |
| B-2 | `entitlement_override_history` is retained when `TenantMembershipsPurged` is processed: active state and operational overrides are deleted, history stays as an immutable audit record under the platform's standard audit-retention policy and may be archived; erasure only if Legal identifies a regulatory requirement (EOH-3, §15.2) | Commercial + Finance/Legal | 2026-11-18 |
| ENT-D13 | **Atomic INCR token enforcement via Valkey (replaces existing Gateway enforcement; Amazon Bedrock).** Existing approach (Gateway → network hop → Rate Limit Service → decision) replaced with atomic counter enforcement: request arrives at Gateway → the Rate Limit Service atomically increments `quota:usage:{tenant_id}:llm_token_quota_monthly:{period}` in Valkey by the request token size → result exceeds `quota:tenant:{tenant_id}:llm_token_quota_monthly`? YES → reject `429` before Bedrock is called; NO → allow → call Amazon Bedrock. Eliminates race conditions (TOCTOU) and fail-open (CD-57). Two implementation responsibilities: **(1) Entitlements (this service)** — write `quota:tenant:{tenant_id}:llm_token_quota_monthly` to Valkey on every recompute (effective base + add-on balance, refreshed on every `TenantEntitlementsChanged`); reset `quota:usage:{tenant_id}:llm_token_quota_monthly:{period}` to `0` at period rollover via drawdown recompute; Valkey already in stack (`go-redis/v9`, `VALKEY_URL`, `adapter/outbound/valkey/cache.go`). **(2) AI Team (Rate Limit Service)** — implement atomic INCR against usage counter; read quota ceiling from Valkey key written by Entitlements; no fail-open — enforce from local Valkey cache when upstream unreachable. **Confirmed authoritative 30 Nov 2026 (UM-OQ-1, Commercial TL + AI team; HLD v0.73):** Entitlements is the sole writer of the ceiling; the Rate Limit Service is the sole writer of the counter's increments and enforces; Usage & Metering only reads back and alerts and never writes. HLD CD-58 configuration rewrite no longer covers tokens. The ceiling value becomes `V + S` (ENT-D13a), with an explicit unlimited sentinel (ENT-D13c), and a missing key is fail-closed (ENT-RISK-1) | Commercial Team + AI Team | 2026-11-18; confirmed 2026-11-30 |
| ENT-D14 | **Add-on balance after a conversion reversal (Billing E-4, BL-OQ-27 b): kept.** When a trial→paid conversion is reversed the tenant returns to a trial snapshot, and `computeEffectiveSet` step 5 still adds the remaining balance of active `quota_addons` packs to `llm_token_quota_monthly` / `api_request_budget_monthly` (`effective_set.go`). Rationale: a token add-on is a separate purchase; Billing refunds the conversion payment but not the add-on, which is refunded only if an operator refunds it — the customer keeps what they paid for. An operator refund arrives as `TenantQuotaAddOnChanged{reason: refund}` and reduces the pack as usual. No code change; Billing needs no change | Entitlements (Commercial Team) | 2026-11-27 |
| ENT-D15 | **Add-on changes publish `TenantEntitlementsChanged{cause: addon_change}`; allowed under S-8 (Billing F-4, BL-OQ-20 W-6).** S-8 (BL-OQ-23 c) forbids a separate add-on *balance* event; it does not restrict the effective-set event. Because `llm_token_quota_monthly` includes the remaining add-on balance (§4.6), every add-on write that changes it recomputes and publishes `addon_change` with `changed_keys` naming the moved key: Billing purchase, Billing refund, operator grant/remove (ENT-O5), drawdown at period close (ENT-I3, once per ENT-I3 request (several per tenant and period, UM-OQ-2) — confirmed: drawdowns publish too), pack expiry. A recompute that changes nothing publishes nothing (ENT-INV-6). Usage & Metering depends on it to raise the ceiling after a purchase (Billing LLD §8.7 `TenantQuotaRestored`). Audit stays on AL-5 only, as S-8 requires. No code change | Commercial TL | 2026-11-27 |
| ENT-D16 | **Refunds never reduce `total_tokens`; refund records and pack status carry them.** `quota_addons.total_tokens` is the original purchased (or granted) quantity and is immutable. A Billing refund lowers the effective balance (`remaining_tokens`) and is recorded in `quota_addon_refunds`, which is the system of record for refunded amounts. **Pack status is determined by the disposition of the purchased quantity:** a pack moves to `refunded` (zero effective balance) only when cumulative refunds equal its original `total_tokens`; if it reaches zero remaining balance through any combination of consumption and refunds where the refunded quantity is less than `total_tokens`, the final status is `consumed`. Status therefore reflects the overall disposition of the entitlement, not the operation that removed the final remaining tokens — e.g. 7k drawn then a 3k refund, or a 2k refund then 8k drawn, both end `consumed`. (Refunds are capped at the remaining balance, so cumulative refunds can never exceed `total_tokens`.) Operator actions, entitlement calculations and listings account for refunded quantities: consumed = total − remaining − refunded; a pack is removable only when `active` and nothing was drawn; the effective set counts only `active` packs' remaining balance; listings return `refunded_tokens`, `consumed_tokens`, `removable`. (Before this decision a refund's `total_tokens` decrement was never persisted, so refunded packs looked partly used.) | Commercial (product owner) | 2026-11-27 |

### 16.3 Sign-off

| Role | Name | Status |
|---|---|---|
| Commercial Team Lead | — | Pending |
| Platform Architecture | — | Pending |
| Security Review | — | Pending |
| Catalog Team | — | Pending |
| Workflow Team | — | **Conditionally ready** — answers provided 2026-11-22. Blocked on: **(1)** LLD v1.16 published to design repository by Commercial. On publication, Workflow must: replace their v1.4 reference with v1.16, review 5 wording corrections (§5.2 headers, fail-closed, freshness, W-4 sentence, §7.1.2), lock port 8080 + pod label `app.kubernetes.io/name: commercial-entitlements` in both Helm charts (already confirmed by Commercial 2026-11-22), then formally sign off here. |

### 16.4 Risks and assumptions

| ID | Severity | Risk / assumption | Status and owner |
|---|---|---|---|
| ENT-RISK-1 | **High** (re-rated rev 1.30; TTL loss mitigated in rev 1.27) | **A missing quota ceiling key refuses the tenant.** Since UM-OQ-1 the Rate Limit Service treats a missing `quota:tenant:{id}:llm_token_quota_monthly` as **fail-closed**: it refreshes once immediately and re-reads Valkey, and if the key is still missing it **denies** with `ENTITLEMENT_UNAVAILABLE` (retryable) and emits a metric. Alert when the key is missing for more than 5 minutes **or** for more than 10 tenants (Rate Limit Service, and independently Usage & Metering `UsageMeteringTokenCeilingMissing`). A lost key used to over-serve the tenant; now it refuses them. Causes: the 32-day TTL for a stable tenant, a failed write (retried 3× since rev 1.31, ENT-D13d), Valkey eviction or failover, and a provisioning race. Until rev 1.31 every unlimited tenant too, because `SetQuotaCeiling(nil)` deleted the key (fixed: ENT-D13c). This rule is distinct from CD-57: when the rate-limit service itself is unreachable, the Gateway still fails open. | **TTL: mitigated (R-1)**: refresh (`SET NX` + `EXPIRE`, never overwriting a newer value) by no-op recomputes outside a transaction, and a monthly rewrite (`SET`, which renews the TTL) by `quota-reset` (ENT-D13b); gone tenants' snapshots are deleted so they are not kept alive (F1). **Preconditions before fail-closed goes live:** the explicit unlimited sentinel (ENT-D13c, UM-OQ-14) and a retried, measured ceiling write (ENT-D13d, UM-OQ-15) are **built (rev 1.31) and must be deployed first**; still open: `noeviction` on the rate-limit Valkey (AI team); the AI team's confirmation of the deny contract (UM-OQ-16). Owner: Commercial Team (Entitlements) + AI team. |
| ENT-RISK-3 | **High** | **Cache projection may become visible before durable state commits.** In inbox join mode, `TxRunner.RunInTx` does not commit; `recomputeCore` treats its return as committed and writes Valkey (`ent:tenant:{id}`, the ENT-D13 ceiling) before the consumer's inbox transaction commits. If that transaction then rolls back (a later error in the handler, a commit failure), Valkey holds a version Postgres never committed, and the same version number can later carry different content. It affects every consumer-driven recompute: plan changes, overrides, conversions, purchases, refunds. | **Platform technical debt (R-2), not a feature defect.** Owner: Commercial Team (Entitlements), with the platform-events owners, because the fix belongs in the transaction/consumer framework. Rule to adopt: *cache updates happen only after a successful commit.* Candidate designs: an after-commit hook on the transaction context; an outbox-driven cache projection; or a post-commit step in the consumer after `inbox.Process` returns. Interim: cache writes stay best-effort (CACHE-1); `ent:tenant` self-corrects within 5 min or on the next recompute; no new code path may write the cache from inside a joined transaction (the T-1 refund probe is a read-only I-17 call for this reason). |
| ENT-RISK-4 | **High** (mitigated rev 1.29) | **Plan and trial-profile changes did not reach existing tenants.** The Helm chart has no Temporal worker and `TEMPORAL_HOST_PORT` is empty, so on `PlanCatalogChanged` the server refreshes the cached plan but skips the fan-out (`catalog: no temporal starter wired, skipping fanout`). Existing tenants kept their old limits until each got an unrelated event. Catalog also publishes `PlanCatalogChanged` best-effort (no outbox), so an event can be lost. | **Option A (2026-11-29):** reconciler job `catalog-refresh`, hourly, applies any changed plan definition to every tenant on the plan without Temporal; it also catches a lost event. Latency up to one hour. A changed plan is read fresh (`RefreshPlan`) and that definition is the one recomputed and recorded; gone tenants are forgotten, not counted as failures; the run stops on its deadline or after 20 consecutive failures, and the next run retries. **Scale limit:** one run (15 min) covers roughly 9,000–18,000 tenant recomputes (about 50–100 ms each, one I-17 call per tenant). A changed plan with more tenants than that never completes, because the job does not yet save progress; at that scale move to option B or add a per-plan cursor. **Option B later (TGT-1):** provision Temporal (ENT-D10) for event-driven fan-out; the job stays as the backstop. Catalog's outbox for `PlanCatalogChanged` is Catalog's open item. |
| ENT-ASM-1 | Low | **Offboarding is irreversible.** I-17 hides offboarded (soft-deleted) tenants, and Entitlements treats `TENANT_NOT_FOUND` as final: a purchase arriving afterwards is forfeited and acked (T-1), a refund without a pack is dropped (rev 1.27), and add-on packs are forfeited at purge (E-9). | **Documented assumption (R-3); no action.** Tenant restoration is not supported. Any future restore capability needs a review of entitlement, refund, purchase and history-retention behaviour here first. |

---

## 17. Appendix — Error Taxonomy

All errors are RFC 9457 problems rendered by platform-gincommon (rev 1.53, see below). The snake_case codes in the table are the domain sentinels; the wire `errorCode` of each is in `docs/errors.md`.

> **As built (rev 1.53): what is on the wire.** Every error is an RFC 9457 problem (`application/problem+json`) rendered by platform-gincommon's global error handler: `type`, `title`, `status`, `detail` (when safe), `instance`, `traceId`, `errorCode`, `timestamp`, `tenantId` on routes with a verified tenant, `validationErrors` for a 400. `HandleError` (`internal/adapter/inbound/http/errors.go`) translates each domain sentinel into its own problem type, `https://errors.company.com/entitlements/<name>` with its own `errorCode` (constants in `codes.go`; catalogue in `docs/errors.md`), instead of one generic type per status (rev 1.36–1.52). Field rules (`invalid_limit_key`, `reason_required`, `expires_at_in_past`, …) are a 400 `VALIDATION_FAILED` with one `validationErrors` entry (`field`, a fixed message, the field `code`). **Preserved:** ENT-I1/ENT-T1 with no snapshot keep `404 NOT_FOUND` (Usage & Metering and the AI team match it); platform codes are unchanged (`UNAUTHORIZED`, `FORBIDDEN`, `BAD_REQUEST`, `ROUTE_NOT_FOUND`, `METHOD_NOT_ALLOWED`, `REQUEST_TIMEOUT`, `INTERNAL_ERROR`). **Changed for clients (breaking):** the other 404/409/503 codes (e.g. `CONFLICT` → `OPTIMISTIC_LOCK_CONFLICT`, `SERVICE_UNAVAILABLE` → `DATABASE_UNAVAILABLE`) and domain validation (`BAD_REQUEST` → `VALIDATION_FAILED` with a field entry); statuses are unchanged. An error that is not a domain error is passed on unclassified: a generic 500 with no detail, counted in `platform_unclassified_errors_total`. Health checks answer 503 `NOT_READY` naming the failing check, never the error text. `validationErrors[].code` values are UPPER_SNAKE (`docs/errors.md`).

| HTTP | `code` | Endpoint(s) | Condition |
|---|---|---|---|
| 400 | `invalid_limit_key` | ENT-O1/O2/O4 | `:key` not a known limit key (`domain.LimitKey`) |
| 400 | `invalid_value` | ENT-O1/O4/O5 | ENT-O1/O4 `value ≤ 0`, above 2^53−1, or absent; ENT-O5 `total_tokens` above 2^53−1 (rev 1.62) |
| 400 | `rps_cannot_be_unlimited` | ENT-O1/O4 | `api_rate_limit_rps` with `value: null` |
| 400 | `expires_at_in_past` | ENT-O1/O4 | Expiry timestamp before `now()` |
| 400 | `reason_required` | ENT-O1 (PUT), ENT-O5 (POST), ENT-O7 (PATCH) | Empty or missing `reason` field; on ENT-O7 a whitespace-only `reason` (binding refuses an empty one first). The ENT-O2 reason is optional; on ENT-O3 binding answers first (rev 1.62) |
| 400 | `invalid_profile` | ENT-O3 | `profile` not in `trial_profile` enum |
| 400 | `invalid_action` | ENT-O5 (`DELETE`), ENT-O7 | Removing a pack that is not `active`; an ENT-O7 status/resolution combination that is not allowed |
| 400 | `tokens_required` | ENT-O5 / ENT-I3 | Token count missing or not positive (service: ENT-O5 `total_tokens`, rev 1.62). ENT-I3 `tokens_consumed` is checked by binding (`required,gt=0`), which answers `400 VALIDATION_FAILED` with field `tokens_consumed` and no field code, so this code is not returned there |
| 409 | `pack_partially_used` | ENT-O5 | `DELETE …/addons/:addonId` on a pack from which tokens were drawn (refunded tokens do not count, ENT-D16) |
| 400 | `invalid_period_start` | ENT-I3 | `period_start` missing (any instant is accepted, ENT-D13e) |
| 403 | `forbidden` | ENT-T1 | `x-tenant-id` does not match `:id`, or `x-tenant-roles` holds neither `tenant_owner` nor `tenant_admin` |
| 403 | `forbidden` (wire: `FORBIDDEN`; the `operator_role_required` sentinel is defined but never returned) | ENT-O1–O7 and the operator plan routes | `x-tenant-roles` lacks `platform_operator`: `operatorRequired` answers before any handler or database access, detail "This endpoint requires the platform_operator role." |
| 404 | `snapshot_not_found` (wire: `NOT_FOUND`) | ENT-I1/T1 | No entitlement snapshot for the tenant. ENT-I1 reads cache → snapshot and never recomputes on read, so this means the tenant is unknown to this service or not yet computed |
| 404 | `override_not_found` (ENT-O2); `trial_override_not_found` (ENT-O4 `DELETE`) | ENT-O2/O4(DELETE) | No override exists for `(tenant_id, key)`: no subscription override (ENT-O2), no trial override (ENT-O4) |
| 404 | `trial_assignment_not_found` | ENT-O3 (GET) | No trial assignment exists |
| 405 | `METHOD_NOT_ALLOWED` (type `method-not-allowed`) | any route | Known path, unsupported method (e.g. `DELETE` on ENT-I1); `Allow` lists the supported methods. An unknown path is `404`. Rendered as RFC 9457 by gincommon (`HandleMethodNotAllowed`, rev 1.35) |
| 409 | `optimistic_lock_conflict` | ENT-O1/O3/O5/O7, ENT-I3 | `record_version` mismatch. Wire `errorCode` `OPTIMISTIC_LOCK_CONFLICT`; the body carries no version: re-read with GET and retry (rev 1.50) |
| 409 | `concurrent_update` | ENT-O1/O2/O3/O4/O5 | Deadlock/serialisation failure after 3 retries |
| — | (none) | ENT-I3 | A replayed `request_id` is not an error: the recorded request is returned (`201`). There is no `drawdown_already_recorded` code |
| 503 | `upstream_unavailable` | Recompute (ENT-I1b, consumers, reconciler) | Cannot reach Core I-17. Not returned by ENT-I1/T1, which never call I-17 (rev 1.49) |
| 503 | `catalog_unavailable` | ENT-I2 (cache miss), operator plan refresh, recompute that reads a plan not cached (ENT-I1b, consumers, reconciler) | Catalog CAT-I2 unreachable or answered 5xx; a cancelled request is not classified (rev 1.62) |
| 503 | `db_unavailable` | All | Postgres pool unavailable |
| — | `billing_ref_already_claimed` | Consumer-internal | `billing_ref` already held by a different tenant's pack (insert `ON CONFLICT DO NOTHING` affected 0 rows); event logged at ERROR, counted in `commercial_entitlements_billing_ref_conflict_total`, alerted (`CommercialEntitlementsBillingRefConflict`), and acknowledged (not surfaced as HTTP error; not retried) |

---

## 18. Integration Details

### 18.1 iam-org-membership I-17 — `GET /api/v1/internal/tenants/:id/plan-context`

Called by `iamclient/client.go` (`FetchTenantSubscription`) over Istio mTLS. Base URL: `IAM_ORG_BASE_URL`. Service identity headers (D-027): `x-user-id: commercial-system`, `x-tenant-roles: commercial-system` and `x-tenant-id` = the tenant id of the path (`setServiceIdentityHeaders`); the identity is this service's, never the inbound caller's. Returns:

```json
{
  "tenant_id":      "uuid",
  "status":         "active",
  "plan":           "pro",
  "feature_flags":  {"sso_enabled": true},
  "trial_ends_at":  "2026-12-31T23:59:59Z",
  "record_version": 17
}
```

**Wire shape alignment:** `port.TenantSubscription` carries explicit JSON tags — `PlanCode:"plan"` and `State:"status"` — matching the I-17 field names exactly. The `feature_flags` object, not an array (O-4 per-tenant delta from operator PATCH: flag name → value), is merged with plan-baseline flags in `mergeFeatureFlags` (plan flags first, tenant keys win per key, `false` removes a flag) before the effective set is computed. `TrialProfile` is **not** fetched from I-17 — commercial-entitlements is the system of record for trial profile assignments (`tenant_trial_assignments`).

**State mapping (`mapSubscriptionState`):** `active`→`active`; `trial`→`trial`; `past_due`/`cancelled`→`grace_period`; `trial_expired`→`suspended`; `grace_period`→`grace_period`; `suspended`→`suspended`; `offboarded`→`offboarded`; `provisioning`→`provisioning`; unknown→`suspended` (fail-safe restriction).

The `record_version` is compared against `entitlement_snapshots.source_record_version`. If the fetched version is lower, the result is discarded (ENT-INV-1). Timeout: `IAM_CATALOG_TIMEOUT` (default 10 s). The client does not retry; a failed call fails the recompute, which is retried by its trigger (SQS redelivery, the next job run).

### 18.2 iam-catalog-admin CAT-I2 — `GET /api/v1/internal/plans`

Called by `iamclient/client.go` (`FetchPlan` / `FetchAllPlans`) over Istio mTLS. Base URL: `IAM_CATALOG_BASE_URL`. Service identity headers (D-027; CD-19 on the Catalog side): `x-user-id: commercial-system`, `x-tenant-roles: commercial-system` and `x-tenant-id: 00000000-0000-0000-0000-000000000000` (the nil UUID, a cross-tenant call) on both calls (`setServiceIdentityHeaders`); the identity is this service's, never the inbound caller's.

**Single-plan:** `GET /api/v1/internal/plans/:code` → `FetchPlan` (called by `CatalogService.RefreshPlan`: a Valkey miss, `PlanCatalogChanged`, the `catalog-refresh` job for a changed plan, and the operator refresh route).

**Bulk:** `GET /api/v1/internal/plans` → `FetchAllPlans` (called by the `catalog-refresh` reconciler job to detect changed plans; by the standalone `cmd/catalog-refresh` to bootstrap an empty `plan_catalog_cache`; and, with a 2 s timeout, by `RefreshPlan` when CAT-I2a returns a plan without `trial_profiles`, E-6).

**Wire shape:** `domain.Plan` carries explicit JSON tags (`"code"`, `"llm_token_quota_monthly"`, `"api_request_budget_monthly"`, etc.) matching iam-catalog-admin's `PlanResponse` snake_case fields exactly. Without these tags Go's JSON decoder would silently decode snake_case keys to nil (the decoder does not strip underscores in case-insensitive matching).

Returns the full plan catalogue including `trial_profiles` per plan (CD-51). The `trial_profiles` object is keyed by profile (`trial_specific`, `reduced_plan`). `full_plan` is not in `trial_profiles` — it uses the plan row directly. `custom` is not in `trial_profiles` — it uses Trial-Specific as base with `trial_entitlement_overrides` on top.

Profile-to-data-source table (the plan as read by the recompute: Valkey `ent:plans:{code}`, else CAT-I2a; `plan_catalog_cache` is not read):

| Profile | Limit source |
|---|---|
| `trial_specific` | The plan's `trial_profiles["trial_specific"]`; `NULL` value = inherit plan value |
| `reduced_plan` | The plan's `trial_profiles["reduced_plan"]`; `NULL` value = inherit plan value |
| `full_plan` | The plan's own limits directly |
| `custom` | Trial-Specific base + `trial_entitlement_overrides` rows on top |

### 18.3 Audit Log AL-5 — `POST /api/v1/internal/audit-entries`

Called by platform-audit's `audit.Client`, built in `auditrecorder/recorder.go` (base URL `AUDIT_LOG_BASE_URL`, timeout `AUDIT_LOG_TIMEOUT_MS` 5000, `SourceService` `commercial-entitlements`, `CallerDomainCommercial`: `x-tenant-roles: commercial-system`, `x-user-id …00c1`, D-25), over Istio mTLS. The `Idempotency-Key` is a UUID v5 computed at enqueue from the change's natural key (e.g. override scope, tenant, limit key, action and version; pack id, `record_version` and `updated_at`), so AL-5 deduplicates retries.

### 18.4 Contract tests

| Contract | Location | Verifies |
|---|---|---|
| Core I-17 and Catalog CAT-I2 wire shapes | `internal/adapter/outbound/iamclient/client_test.go` (`httptest` servers) | Field names (`plan`, `status`, `record_version`, snake_case plan fields), error mapping |
| CAT-I2a without `trial_profiles` | `test/unit/catalog_trial_profiles_fallback_test.go` | Bulk CAT-I2 fallback (E-6) |
| AL-5 audit entry shape | `test/unit/audit_entries_valid_test.go` | Every entry this service writes passes platform-audit's enqueue checks |

No test runs against the other services' published contracts; the `contract-checker` agent compares them by reading the sibling repositories.

---

## 19. Migration Strategy

### 19.1 Schema migration

Migrations are run by the Helm pre-install/pre-upgrade Job (`cmd/migrate`). The migration runner uses `platform-pgcommon`'s `migrate.Runner` over the direct DSN (bypassing PgBouncer). Migrations are idempotent; re-running is safe.

`000001_initial_schema.up.sql` creates all enums, tables, indexes, constraints, RLS policies, and role grants in a single transaction. The `down.sql` drops everything in reverse order (used in test teardown only; never run in production).

### 19.2 Zero-downtime considerations

- All new columns are `nullable` or have `DEFAULT` values — no table rewrites on upgrade.
- Enum values are added in a separate migration before the application code that uses them is deployed.
- `plan_catalog_cache` is filled by the `catalog-refresh` job (or bootstrapped by the standalone `cmd/catalog-refresh`), not at startup — no seed data in migrations.

### 19.3 Rollback

If a deploy fails after the migration Job runs:
- Schema changes are forward-only in production (no `down` migration in prod).
- Application rollback to the previous image is safe if the new columns/tables are additive (old code ignores unknown columns).
- Destructive migrations (drop column/table) require a two-phase deploy: deprecate in phase 1, remove in phase 2.

---

## 20. Operational Considerations

### 20.1 Snapshot rebuild

If `entitlement_snapshots` becomes inconsistent (e.g. after a data migration), ENT-I1b `POST /api/v1/internal/tenants/:id/entitlements/recompute` (internal, `x-service-token`) recomputes the tenant synchronously from source-of-truth data (`entitlement_overrides` + I-17 + catalog) and returns the set. ENT-I1b is the rebuild path: the design's operator rebuild route and bulk `FORCE_REBUILD` switch were dropped in rev 1.51. `catalog-refresh` recomputes every tenant of a plan only when the plan's definition changed. After a ceiling-write alert (`CommercialEntitlementsQuotaCeilingWriteFailing`), run ENT-I1b once for each affected tenant and check that `quota:tenant:{id}:llm_token_quota_monthly` equals `V + Sc` (or `unlimited`); a no-op ENT-I1b `SET`s the ceiling from the latest snapshot (rev 1.62).

### 20.2 Runbook — outbox stuck

Alerts: `CommercialEntitlementsOutboxBacklog` (`platform_outbox_oldest_pending_age_seconds` > 300 s for 10 min) and `CommercialEntitlementsOutboxDeadLetters` (rows moved to `outbox_dead_letters`). Full procedure: `docs/runbook-outbox-dead-letter.md`.

1. Check SNS connectivity, `SNS_TOPIC_ENTITLEMENTS_ARN`, the IRSA role's `sns:Publish`, and the Glue schema version (`make schema-verify`).
2. If SNS is down, wait for recovery — the outbox drains automatically.
3. Dead-lettered rows are replayed with platform-events' `outbox.Runner.ReprocessDeadLetters` after the cause is fixed. There is no replay HTTP route, and no hand-written SQL against `outbox_events` / `outbox_dead_letters` (CONS-1..4).

### 20.3 Runbook — override expiry failure

1. Check the CronJob: `kubectl get cronjob <release>-override-expiry -n commercial`; `CommercialEntitlementsReconcilerJobFailed` / `…JobStale` fire on a failed or missed run. Read the Job log line `override-expiry complete` (due, expired, failed, recompute_failed).
2. Manual trigger: `kubectl create job --from=cronjob/<release>-override-expiry manual-expiry -n commercial`.
3. Failed overrides and recomputes are retried by the next hourly run. No data is lost; an expired override stays in force until it is processed.

### 20.4 On-call escalation

| Issue | Severity | Escalate to |
|---|---|---|
| ENT-I1 returning 503 | P1 | Commercial Team on-call + Platform |
| Outbox stuck > 30 min | P2 | Commercial Team on-call |
| Audit backlog > 1 h | P2 | Commercial Team on-call |
| Consumer lag (`CommercialEntitlementsConsumerLag`, p99 > 60 s) | P3 | Commercial Team on-call |
| CronJob failure | P3 | Commercial Team on-call |
| Catalog fan-out workflow failed (target TGT-1; today a failed `catalog-refresh` run: `…ReconcilerJobFailed`) | P2 | Commercial Team on-call |
| Expiry fan-out workflow failed (target TGT-1; today a failed `override-expiry` run) | P2 | Commercial Team on-call |
| Add-on shortfall above tolerance or unresolved (`CommercialEntitlementsAddonShortfall`, `…ShortfallsUnresolved`) | P3 | Commercial Team on-call (review per §20.6) |
| Add-on shortfall escalated (high-value or repeated; `CommercialEntitlementsAddonShortfallEscalated`) | P2 | Commercial lead + cause owner |
| Temporal unreachable (once TGT-1 is built) | P2 | Commercial Team on-call + Platform |

### 20.5 Runbook — catalog fan-out workflow failed or slow

Until TGT-1 is built (§8.6) there is no workflow: read the `catalog-refresh` Job log (`catalog-refresh complete`, per-plan `plan change applied` or `some recomputes failed`); a plan with failures is retried next run. The steps below are the target procedure.

1. Find the run: Temporal UI or `tctl workflow list --query "WorkflowType='CatalogFanoutWorkflow'"`.
2. Read the result: tenants scanned, changed, unchanged, skipped, failed.
3. For failed tenants, check `CommercialEntitlementsUpstreamErrors` (`dependency="iam-org-membership"`) and Postgres health; once healthy, rebuild them with ENT-I1b (§20.1), or wait for the next catalog-refresh run, which starts a new workflow when the plan's definition still differs from `plan_catalog_cache`.
4. If no workflow exists for a recent `PlanCatalogChanged`, check `catalog-entitlements-q-dlq` and redrive it after Temporal recovers.
5. Raise `FANOUT_MAX_PARALLEL` only within the I-17 capacity agreed with IAM.



### 20.6 Runbook — add-on drawdown shortfall (ENT-D9, ENT-D11)

1. **Within tolerance** (≤ `SHORTFALL_TOLERANCE_TOKENS` and ≤ `SHORTFALL_TOLERANCE_PCT` %) and not escalated: nothing to do; auto-accepted as commercial loss and audited.
2. **Above tolerance:** the shortfall stays `open` (`CommercialEntitlementsAddonShortfall` fires, §11.3). List open shortfalls: `GET /api/v1/operator/quota-addon-shortfalls?status=open`.
3. Find the cause: Usage & Metering's period total and reconciliation, the Gateway fail-open signal (`ratelimit.failure_mode_allowed`) for the period, pack expiry and ENT-O5 corrections in the period, late usage records.
4. Mark it `under_review` (ENT-O7) and route it to the owner of the disposition:

   | Disposition | Owner | What to do before resolving |
   |---|---|---|
   | `accepted_loss` | Commercial | Commercial approves accepting the uncovered tokens |
   | `entitlement_correction` | Entitlements | ENT-O5 correction (a pack grant; `shortfall_id` on ENT-O5 is target TGT-2); its `addon_id` / audit id is the `disposition_ref` |
   | `metering_correction` | Usage & Metering | Usage & Metering corrects the period; its correction id is the `disposition_ref` |
   | `billing_escalation` | Commercial | Billing case or adjustment opened; its reference is the `disposition_ref` |

5. Resolve with ENT-O7 (`resolution`, `reason`, `disposition_ref` where required). The resolution is audited and linked to the shortfall.
6. **Escalated** shortfalls (`escalated = true`, `CommercialEntitlementsAddonShortfallEscalated`: a single shortfall ≥ `SHORTFALL_HIGH_VALUE_TOKENS`, or ≥ `SHORTFALL_REPEAT_COUNT` shortfalls for one tenant within `SHORTFALL_REPEAT_WINDOW_MONTHS`) are never auto-accepted (ENT-D12): they always need operator review and Commercial escalation, whatever their size, and to the cause's owner (AI team for the Gateway, Usage & Metering for late records). A pattern across tenants in one period is an incident, not a per-tenant fix.


### 20.7 Runbook — deferred add-on pack expiry (ENT-D8)

1. Trigger: `CommercialEntitlementsAddonExpiryDeferred`.
2. Check the `addon-expiry` job logs for `addon expiry deferred: Usage & Metering could not settle the pack` (its `error` field carries the UM-I2 status and `errorCode`: `INGEST_BEHIND`, expected for about an hour at a month boundary or after a conversion; `ENTITLEMENTS_UNAVAILABLE`; `CALLER_NOT_ADMITTED`; `SETTLEMENT_DISABLED`, Usage & Metering's `FEATURE_ADDON_DRAWDOWN` is off: turn ours off or ask for theirs on), then Usage & Metering health. A run that logs `usage & metering not called` stopped calling after three consecutive failures.
3. Nothing needs to be done to the packs: they stay `active` and expire on the first run after Usage & Metering recovers. Do not expire them by hand, since that would skip the final reconciliation.
4. If the outage is long, tell Commercial: tenants keep using deferred packs until then, which is the approved trade-off.

---

## 21. Performance Considerations

### 21.1 Read path (ENT-I1)

Expected p99 latency targets:

| Path | Target p99 |
|---|---|
| Valkey hit | < 5 ms |
| Postgres snapshot hit (Valkey miss) | < 20 ms |
| ENT-I1b recompute (I-17 + plan + merge; ENT-I1 never computes) | < 200 ms |

Targets, measured once TGT-5 adds per-route rules (§11.1). Valkey hit rate is expected to be > 95% under normal load given the 5 min TTL and typical request patterns.

### 21.2 Write path (ENT-O1)

The override transaction touches 3 tables (`entitlement_overrides`, `entitlement_override_history`, `pending_audit_entries`); the recompute that follows writes `entitlement_snapshots` and `outbox_events` in its own transaction and calls I-17 (§5.4). Expected p99 < 100 ms. The `idx_entitlement_overrides_expires` partial index ensures the expiry CronJob scan is O(expired rows) not O(all overrides).

### 21.3 Add-on drawdown (ENT-I3)

FIFO drawdown scans `quota_addons` for the tenant ordered by `expires_at ASC NULLS LAST, created_at ASC` (soonest-expiring first). For typical tenants (< 10 active packs), this is a small scan. The `idx_quota_addons_tenant_active` partial index (on `status = 'active'`) keeps this efficient regardless of historical pack count.

### 21.4 Catalog refresh fan-out

As built, the `catalog-refresh` job recomputes the tenants of a changed plan sequentially (about 50–100 ms each); one 15-minute run covers roughly 9,000–18,000 tenants (ENT-RISK-4). Target (TGT-1, §8.6): `PlanCatalogChanged`, or the catalog-refresh CronJob on a changed plan definition, starts `CatalogFanoutWorkflow`. Only tenants on the changed plan are recomputed, `FANOUT_MAX_PARALLEL` (20) at a time per workflow and `WORKER_MAX_CONCURRENT_ACTIVITIES` (50) per worker pod, so I-17 and Postgres load is bounded and tunable. Indicative: 50 tenants complete in about a second; 10,000 tenants on one plan at 20 in parallel and ~50 ms per recompute take under a minute, with history kept small by continue-as-new. No-op recomputes write nothing (ENT-INV-6), so a catalog change that does not alter a tenant's effective set emits no event for it.

### 21.5 Override expiry fan-out (ENT-D4)

Today the `override-expiry` job expires due overrides in one pass and recomputes after each expired override. Target (TGT-1, §8.7): `OverrideExpiryFanoutWorkflow` uses the same limits as §21.4. A tenant with several due overrides costs one transaction and one recompute. Indicative: 10,000 tenants with a due override at 20 in parallel finish well inside the hour before the next run.
