# Error catalogue — commercial-entitlements

Every HTTP error is an RFC 9457 problem, `Content-Type: application/problem+json`, rendered by platform-gincommon. The body carries `type`, `title`, `status`, `detail` (when safe), `instance`, `traceId`, `errorCode`, `timestamp`, `tenantId` on routes with a verified tenant, and `validationErrors` for a 400 validation failure. Match on `errorCode`, never on `detail` or `title`.

- **Source of the codes:** `internal/adapter/inbound/http/codes.go` (constants), `errors.go` (the domain error → problem type table).
- **Type URIs:** `https://errors.company.com/entitlements/<name>` for this service's types; `https://errors.company.com/platform/<name>` for the platform's.
- **Schema:** platform-gincommon's shared Swagger 2.0 contract (`problem.SwaggerDefinitions`), merged into `docs/swagger/` by `make swag` (`tools/swaggerproblem`): every error response references `#/responses/<Name>` (BadRequest, Unauthorized, Forbidden, NotFound, Conflict, UnprocessableEntity, TooManyRequests, InternalServerError) or, for 405 and 503, `#/definitions/ProblemDetails`.

## Service codes

| errorCode | Status | Type (`…/entitlements/…`) | Meaning |
|---|---|---|---|
| `NOT_FOUND` | 404 | `snapshot-not-found` | No entitlements held for the tenant (no snapshot). **Preserved code:** ENT-I1 callers (Usage & Metering, the AI team) read 404 `NOT_FOUND` as "no entitlements" and every other 404 as a caller fault (LLD §5.4). Also ENT-T1 |
| `TENANT_NOT_FOUND` | 404 | `tenant-not-found` | Core does not know the tenant (ENT-I1b recompute) |
| `OVERRIDE_NOT_FOUND` | 404 | `override-not-found` | No such subscription override (ENT-O1/O2) |
| `ADDON_NOT_FOUND` | 404 | `addon-not-found` | No such add-on pack (ENT-O5) |
| `PLAN_NOT_FOUND` | 404 | `plan-not-found` | Catalog has no such plan (ENT-I2, plan refresh) |
| `TRIAL_ASSIGNMENT_NOT_FOUND` | 404 | `trial-assignment-not-found` | No trial assignment (ENT-O3) |
| `TRIAL_OVERRIDE_NOT_FOUND` | 404 | `trial-override-not-found` | No such trial override (ENT-O4) |
| `SHORTFALL_NOT_FOUND` | 404 | `shortfall-not-found` | No such shortfall (ENT-O7) |
| `OPERATOR_ROLE_REQUIRED` | 403 | `operator-role-required` | Defined and mapped (`errors.go`) but never emitted: a caller without `platform_operator` on an operator route gets the platform's `403 FORBIDDEN` (detail "This endpoint requires the platform_operator role.") from `operatorRequired` (`middleware.go`) |
| `INVALID_ACTION` | 400 | `invalid-action` | The change is not allowed in the resource's state (e.g. removing a pack that is not active) |
| `SHORTFALL_ALREADY_RESOLVED` | 409 | `shortfall-already-resolved` | A resolved shortfall is never reopened (ENT-O7) |
| `TRIAL_ALREADY_ACTIVE` | 409 | `trial-already-active` | The tenant already has an active trial (ENT-O3) |
| `PACK_PARTIALLY_USED` | 409 | `pack-partially-used` | A pack with drawn tokens cannot be removed (ENT-O5) |
| `DRAWDOWN_ALREADY_RECORDED` | 409 | `drawdown-already-recorded` | The drawdown was recorded already |
| `OPTIMISTIC_LOCK_CONFLICT` | 409 | `optimistic-lock-conflict` | The row changed concurrently; re-read with GET and retry (CONC-1) |
| `CONCURRENT_UPDATE` | 409 | `concurrent-update` | Deadlock or serialisation failure after retries; retry |
| `DATABASE_UNAVAILABLE` | 503 | `database-unavailable` | Postgres unavailable; retry |
| `DEPENDENCY_UNAVAILABLE` | 503 | `dependency-unavailable` | A dependency is unavailable; retry |
| `UPSTREAM_UNAVAILABLE` | 503 | `upstream-unavailable` | Core I-17 unavailable during a recompute; retry |
| `CATALOG_UNAVAILABLE` | 503 | `catalog-unavailable` | Catalog CAT-I2 unavailable; retry |
| `NOT_READY` | 503 | `not-ready` | `/readyz` or `/livez` failed; the extension member `dependency`, `consumer` or `check` names the failing check (never the error text) |

## Validation (`VALIDATION_FAILED`, 400, `…/platform/validation-failed`)

A request that fails binding (missing required field, wrong type, malformed or empty JSON) or a domain field rule. `validationErrors[]` has one entry per field: `field` (the JSON name), a fixed `message` that never echoes the value, and, for domain rules, a field `code`:

| Field `code` | Default `field` | `message` |
|---|---|---|
| `INVALID_LIMIT_KEY` | `limit_key` | is not a known limit key |
| `INVALID_VALUE` | `value`, `total_tokens` | is not a valid value |
| `RPS_CANNOT_BE_UNLIMITED` | `value` | cannot be unlimited for api_rate_limit_rps |
| `EXPIRES_AT_IN_PAST` | `expires_at` | must be in the future |
| `TRIAL_ENDS_AT_IN_PAST` | `ends_at` | must be in the future |
| `REASON_REQUIRED` | `reason` | is required |
| `INVALID_PROFILE` | `profile` | must be one of: trial_specific, reduced_plan, full_plan, custom |
| `INVALID_ACTION` | `status` or `resolution` (ENT-O7) | is not valid for this change |
| `TOKENS_REQUIRED` | `total_tokens` (ENT-O5), `tokens_consumed` (ENT-I3) | must be greater than 0 |
| `INVALID_PERIOD_START` | `period_start` | is required |
| `DISPOSITION_REF_REQUIRED` | `disposition_ref` | is required for this resolution |

Binding failures from Gin's validator carry no field `code`, only the library's fixed message (`is required`, `must be greater than 0`, …).

## Platform codes (emitted by platform-gincommon)

| errorCode | Status | When |
|---|---|---|
| `UNAUTHORIZED` | 401 | No admitted caller on `/internal` (no `x-service-token`, no admitted mTLS principal); missing or invalid gateway identity headers on tenant and operator routes |
| `FORBIDDEN` | 403 | Read-only caller on a route other than ENT-I1; ENT-I3 from anyone but Usage & Metering; ENT-T1 for another tenant or without `tenant_owner`/`tenant_admin`; operator routes without `platform_operator`; a pack of another tenant |
| `BAD_REQUEST` | 400 | A path parameter that is not a UUID, `:id` that is the nil UUID, or another malformed request that is not a field |
| `ROUTE_NOT_FOUND` | 404 | No route matches the path (never "no entitlements") |
| `METHOD_NOT_ALLOWED` | 405 | Known path, unsupported method |
| `PAYLOAD_TOO_LARGE` | 413 | Operator `POST`/`PUT`/`PATCH` request body over 1 MiB, or a declared `Content-Length` over 1 MiB (D-031); rejected before the service runs |
| `REQUEST_TIMEOUT` | 503 | The request deadline passed |
| `INTERNAL_ERROR` | 500 | Unexpected error or panic. No `detail` and no internal text; counted in `platform_unclassified_errors_total` when unclassified |
