# Database Schema

Database `commercial_entitlements` on RDS PostgreSQL 19, fronted by PgBouncer transaction pooling.
Pool: `pgcommon.NewPool(... GUCProvider: pgadapter.TenantGUCProvider)` — binds the tenant recorded by `port.WithTenantID`.
Local dev and the testcontainers suites use `postgres:19-alpine` (direct, host port 5435) behind `edoburu/pgbouncer` (host port 5434) in `docker-compose.yml`. Roles: `commercial_entitlements_app` (app pool, RLS enforced) and `commercial_entitlements_migrator` (BYPASSRLS; migrations, and the system pool's `SYSTEM_DATABASE_URL` locally).

**Connection-error classification (`wrapConnErr`, `internal/adapter/outbound/postgres/db.go`).**
Every `withPool`/`RunInTx` call passes errors through `wrapConnErr`: a request deadline, `statement_timeout` (57014), or `lock_timeout` (55P03) → 503 `request_timeout`; deadlock/serialization failures → 409 `concurrent_update`; SQLSTATE 08/53/57/58 and a closed pool → 503 `db_unavailable`. All other errors (including domain-layer business errors returned from within a `RunInTx` callback) pass through unchanged.

## ENUMs

```sql
CREATE TYPE entitlement_state AS ENUM (
    'active', 'trial', 'grace_period', 'suspended', 'offboarded', 'provisioning'
);

CREATE TYPE effective_set_cause AS ENUM (
    'plan_change', 'override_change', 'addon_change', 'trial_change',
    'catalog_refresh', 'billing_event', 'manual_recompute',
    'tenant_lifecycle', 'shortfall_resolution'
);

CREATE TYPE quota_addon_status AS ENUM (
    'active', 'expired', 'consumed', 'revoked'
);
-- + 'refunded' (000006, ENT-D16), + 'forfeited' (000007, E-9: purge)

CREATE TYPE override_action AS ENUM (
    'set', 'removed', 'expired'
);

-- 000011 (ENT-D11) replaced 000001's shortfall_status (pending/auto_accepted/
-- approved/rejected/expired) and dropped shortfall_disposition + the
-- disposition column:
CREATE TYPE shortfall_status AS ENUM ('open', 'under_review', 'resolved');
CREATE TYPE shortfall_resolution AS ENUM (
    'accepted_loss', 'entitlement_correction', 'metering_correction', 'billing_escalation'
);
CREATE TYPE shortfall_disposition_owner AS ENUM ('commercial', 'entitlements', 'usage_metering');
-- quota_addon_shortfalls gains resolution, disposition_owner, auto_accepted,
-- escalated, record_version; disposition_note → reason. CHECKs: resolved ⇔
-- resolution + owner + resolved_at; linked resolutions need disposition_ref.
-- list_shortfalls_all_tenants(...) SECURITY DEFINER: the app role's only
-- cross-tenant read (ENT-O6).

CREATE TYPE trial_profile AS ENUM (
    'trial_specific', 'reduced_plan', 'full_plan', 'custom'
);
```

## Tables

| Table | Key columns / purpose |
|-------|----------------------|
| `entitlement_snapshots` | PK `tenant_id` (one row per tenant). `version BIGINT` (> 0; upsert applies only when incoming > stored — ENT-INV-1) and `source_record_version BIGINT` (Core I-17 `record_version` the set was computed from; upsert also requires stored ≤ incoming, B-3). `plan TEXT`, `state entitlement_state`, `feature_flags JSONB` (default `[]`, never null), `model_tier TEXT`, `custom_branding TEXT` (nullable; plan branding level `none`/`logo`, 000014, C-COM-6), `limits JSONB`, `trial_profile TEXT`, `cause effective_set_cause`, `computed_at`. Index `idx_snapshots_plan`. No `record_version`. App role: SELECT, INSERT, UPDATE, DELETE (DELETE from 000012 for `ForgetTenant`). |
| `entitlement_overrides` | PK `(tenant_id, limit_key)`. `value BIGINT` (NULL = unlimited; > 0; never NULL for `api_rate_limit_rps`), `reason TEXT` (non-empty), `set_by UUID`, `expires_at` (nullable = permanent), `record_version`, `created_at`, `updated_at`. Removal is a hard `DELETE` (no `deleted_at`). App role: SELECT, INSERT, UPDATE, DELETE. |
| `entitlement_override_history` | Append-only override lifecycle. `id BIGSERIAL`, `tenant_id`, `limit_key`, `old_value`/`new_value`, `action override_action`, `reason`, `actor_id UUID`, `created_at`. RLS forced. App role: SELECT, INSERT + sequence USAGE. |
| `quota_addons` | Quota addon packs. `id`, `tenant_id`, `limit_key TEXT`, `total_tokens BIGINT > 0`, `remaining_tokens BIGINT` (0..total), `granted_by UUID`, `reason`, `billing_ref TEXT` (Billing purchase_id; partial unique `uq_quota_addons_billing_ref`), `status quota_addon_status` (`active|consumed|expired|revoked|refunded|forfeited`), `expires_at` (nullable), `expiry_deferred_since` + `expiry_attempts INTEGER >= 0` (ENT-D8, 000009, cleared on expiry), `record_version`, `created_at`, `updated_at`. `total_tokens` is **immutable** — refunds reduce `remaining_tokens` and are recorded in `quota_addon_refunds` (ENT-D16); consumed = total − remaining − Σ refunds; removable only when active and nothing drawn. FIFO index `idx_quota_addons_tenant_active (tenant_id, limit_key, expires_at ASC NULLS LAST, created_at ASC) WHERE status='active'`. App role: SELECT, INSERT, UPDATE. |
| `quota_addon_refunds` | Append-only ledger of applied Billing add-on refunds (F-3). `billing_ref UUID PK` (Billing `refund_id`), `tenant_id`, `addon_id` FK RESTRICT, `purchase_ref UUID`, `tokens_removed BIGINT >= 0` (0 when nothing was unused), `applied_at`. App role: SELECT, INSERT. Claimed with `ON CONFLICT DO NOTHING` in the refund's transaction → refunds idempotent on `refund_id` beyond the `processed_events` TTL. |
| `quota_addon_drawdown_requests` | One row per ENT-I3 request (000010). `id`, `tenant_id`, `limit_key`, `period_start TIMESTAMPTZ`, `request_id UUID` (idempotency key), `tokens_requested > 0`, `tokens_covered`, `shortfall_tokens` (CHECK covered + shortfall = requested), `recorded_at`. Partial unique `(tenant_id, request_id)` (ENT-INV-3, QAD-1); several per tenant and period (UM-OQ-2). App role: SELECT, INSERT. Shortfalls reference it (`drawdown_id`, no FK). |
| `quota_addon_drawdowns` | Per-pack ledger: one row per pack a request drew from. `id`, `addon_id` (FK `quota_addons`, RESTRICT), `drawdown_request_id` (FK, 000010) + `seq SMALLINT` (FIFO order; `NOT VALID` CHECK requires both on new rows), `tenant_id`, `limit_key`, `tokens_consumed > 0`, `period_start`, `request_id` (copied, not unique), `recorded_at`. A shortfall-only request has none. App role: SELECT, INSERT. |
| `quota_addon_shortfalls` | Shortfall lifecycle (ENT-D9/D11). `id`, `tenant_id`, `drawdown_id`, `limit_key`, `requested`, `available`, `shortfall > 0`. `status` (`open`/`under_review`/`resolved`, default `open`), `resolution`, `disposition_owner`, `disposition_by UUID`, `disposition_ref`, `reason`, `auto_accepted`, `escalated`, `record_version` (ENT-O7 If-Match), `created_at`, `updated_at`, `resolved_at`. CHECKs: `resolved` ⇔ resolution + owner + resolved_at; non-`accepted_loss` resolutions need `disposition_ref`. App role: SELECT, INSERT, UPDATE + EXECUTE on `list_shortfalls_all_tenants`. |
| `quota_counter_resets` | ENT-D13e conversion counter reset (000008). PK `(tenant_id, limit_key, month_start)`, `reset_at` (CHECK within the month), `recorded_at`. App role: SELECT, INSERT, UPDATE. |
| `tenant_trial_assignments` | PK `tenant_id`. `plan_code`, `profile trial_profile`, `starts_at`, `ends_at`, `set_by UUID`, `record_version`, timestamps. Upserted on conflict. App role: SELECT, INSERT, UPDATE, DELETE. |
| `trial_entitlement_overrides` | Trial-scoped per-key limit overrides. PK `(tenant_id, limit_key)`. `value BIGINT` (NULL = unlimited, > 0, never NULL for rps), `set_by UUID`, timestamps; no `record_version`. Applied only when `state = trial` (ENT-INV-5) and the trial profile is `custom` (TTA-4, D-047). App role: SELECT, INSERT, UPDATE, DELETE. |
| `plan_catalog_cache` | Plans applied by the `catalog-refresh` job / `cmd/catalog-refresh` (not read by `Recompute`). PK `plan_code TEXT`. `display_name`, `definition JSONB`, `record_version` (Catalog's version, default 0), `cached_at`. No RLS. App role: SELECT, INSERT, UPDATE, DELETE. |
| `processed_events` | Consumer-idempotency ledger of platform-events `pkg/inbox` — **the library's schema** (`inbox.ApplySchema` in `MigrateSchema`; `000013` aligns 000001's table): `event_id uuid`, `consumer`, `processed_at`, PK `(event_id, consumer)`, index `idx_processed_events_processed_at`. 8-day retention. No RLS, no FK. Only written via `inbox.Store.Process`. App role: SELECT, INSERT. |

**Library-owned tables:** `outbox_events`/`outbox_dead_letters` (`outbox.ApplySchema`) and `pending_audit_entries` (`auditoutbox.ApplySchema`), no RLS. This service only adds grants: `outbox_events` SELECT, INSERT, UPDATE (000004) + DELETE (000012); `outbox_dead_letters` SELECT, INSERT, UPDATE (000012); `pending_audit_entries` SELECT, INSERT (000004) + UPDATE, DELETE (000012).

## Row-Level Security

Every tenant-scoped table (`entitlement_snapshots`, `entitlement_overrides`, `entitlement_override_history`, `quota_addons`, `quota_addon_drawdown_requests`, `quota_addon_drawdowns`, `quota_addon_refunds`, `quota_addon_shortfalls`, `quota_counter_resets`, `tenant_trial_assignments`, `trial_entitlement_overrides`) has:

```sql
ALTER TABLE <table> ENABLE ROW LEVEL SECURITY;
ALTER TABLE <table> FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation_<suffix> ON <table>
    USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
```

Policy names are per table (`tenant_isolation_snapshots`, `_overrides`, `_override_history`, `_quota_addons`, `_quota_drawdowns`, `_shortfalls`, `_trial_assignments`, `_trial_overrides`, `_quota_addon_refunds`, `_quota_counter_resets`, `_quota_addon_drawdown_requests`). Tables created in 000005+ also `REVOKE ALL … FROM PUBLIC`; 000001's tables do not. Grants per table are listed above (000004 is the authoritative grant set for 000001's tables; 000001/000002 granted the obsolete `entitlements_app`, revoked in 000003/000004).

**Exceptions (no RLS):** `plan_catalog_cache` (tenant-agnostic), `processed_events`, and the library tables. The app role's only cross-tenant read is the `SECURITY DEFINER` function `list_shortfalls_all_tenants` (000011, ENT-O6).

**RLS invariants:**
- **RLS-1** — Every tenant-scoped table runs `ENABLE + FORCE + tenant_isolation_* policy`.
- **RLS-2** — Missing GUC → NULL → 0 rows; an empty GUC (reset on a reused backend) fails the `::uuid` cast → query error. Either way no row is returned and no write succeeds.
- **RLS-3** — Cross-tenant INSERT/UPDATE rejected by the policy's implicit `WITH CHECK`.
- **RLS-4** — App role never bypasses RLS. `commercial_entitlements_migrator` (and the role behind `SYSTEM_DATABASE_URL`) hold BYPASSRLS; 000011 refuses to run otherwise.
- **RLS-5** — Every request and event binds its tenant with `port.WithTenantID` (`tenantIDGate` on `/tenants/:id` routes; every service method that takes a tenant). `TenantGUCProvider` sets `app.tenant_id` when a tx opens; `RunInTx` and repositories bind an already-open inbox tx with `set_config('app.tenant_id', $1, true)` when they join it. A call with no tenant sees no row.
- **RLS-6** — GUC is **transaction-local** (`SET LOCAL`). Auto-resets at COMMIT/ROLLBACK. Never leaks across a PgBouncer pooled backend.

## Triggers — `touch_row()`

```sql
CREATE OR REPLACE FUNCTION touch_row() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = ANY(ARRAY['entitlement_overrides','quota_addons','tenant_trial_assignments']) THEN
        NEW.record_version := OLD.record_version + 1;
    END IF;
    NEW.updated_at := now();
    RETURN NEW;
END; $$;
```

`BEFORE UPDATE … FOR EACH ROW` triggers: `entitlement_overrides_touch`, `quota_addons_touch`, `quota_addon_shortfalls_touch`, `tenant_trial_assignments_touch`, `trial_entitlement_overrides_touch`.

**Trigger invariants (TRG-1..2):**
- **TRG-1** — For the three tables in the function's list, the trigger owns `record_version` (any value in SET is overwritten with `OLD + 1`; `AddonRepository.Update` sets the same value it expects). `quota_addon_shortfalls` is **not** in the list: `ShortfallRepository` bumps `record_version = record_version + 1` in SQL. A new table must either be added to `touch_row()` (new migration, `CREATE OR REPLACE`) or bump in SQL.
- **TRG-2** — `updated_at` is DB-managed; client-supplied values are overwritten.

## Migrations

Current migrations in `internal/adapter/outbound/postgres/migrations/`:
- **`000001_initial_schema.{up,down}.sql`** — base tables, ENUMs, RLS, `touch_row()` + triggers in one consolidated migration (grants went to the obsolete `entitlements_app` role).
- **`000002_addon_billing_ref`** — `quota_addons.billing_ref` + partial unique index (purchase idempotency; idempotent with 000001).
- **`000003_fix_quota_addons_grant`, `000004_fix_app_role_grants`** — grants to the real app role `commercial_entitlements_app` (incl. `outbox_events` SELECT/INSERT/UPDATE, `pending_audit_entries` SELECT/INSERT); revoke everything from `entitlements_app`.
- **`000005_quota_addon_refunds`** — append-only refund ledger keyed by Billing `refund_id` (F-3); system of record for refunded amounts.
- **`000006_quota_addon_status_refunded`** — adds `refunded` to `quota_addon_status` (ENT-D16).
- **`000007_quota_addon_status_forfeited`** — adds `forfeited` to `quota_addon_status` (E-9): active packs are forfeited, not deleted, on `TenantMembershipsPurged` (drawdown/refund ledgers reference them `ON DELETE RESTRICT`).
- **`000008_quota_counter_resets`** — `quota_counter_resets` (ENT-D13e conversion counter reset).
- **`000009_quota_addon_expiry_deferral`** — `quota_addons.expiry_deferred_since`, `expiry_attempts` (CHECK ≥ 0) and partial index `idx_quota_addons_expiry_deferred` (ENT-D8 deferred pack expiry, UM-OQ-5).
- **`000010_quota_addon_drawdown_requests`** — `quota_addon_drawdown_requests` (one row per ENT-I3 request; unique `(tenant_id, request_id)`; RLS; SELECT/INSERT grant) and `quota_addon_drawdowns.drawdown_request_id` + `seq` (FIFO order; `NOT VALID` CHECK requires both on new rows); the `request_id` unique index moves from the ledger to the request table. Fixes ENT-I3, which failed the ledger's `addon_id` FK and `tokens_consumed > 0` CHECK on every call.
- **`000011_shortfall_resolution_ent_d11`** — ENT-D11 shortfall dispositions (statuses `open`/`under_review`/`resolved`, `resolution`, derived `disposition_owner`, `record_version`) and the `SECURITY DEFINER` function `list_shortfalls_all_tenants` for cross-tenant ENT-O6; must run as a BYPASSRLS role.
- **`000014_snapshot_custom_branding`** — nullable `entitlement_snapshots.custom_branding TEXT` (C-COM-6): the plan's branding level, passed through to ENT-I1. NULL (pre-000014 rows) reads `none` until the tenant's next recompute.
- **`000013_processed_events_platform_schema`** — `processed_events` becomes platform-events' inbox schema (`event_id uuid`, PK `(event_id, consumer)`, `event_type` dropped, index renamed); idempotent when `inbox.ApplySchema` created the table first (`TestP5Mig004/005`).
- **`000012_app_role_delete_grants`** — `UPDATE, DELETE` on `pending_audit_entries` (the AL-5 runner drains it on the app pool; `NewRunner` checks the grants), `DELETE` on `entitlement_snapshots` (`ForgetTenant` from the tenant/membership consumers), `DELETE` on `outbox_events` plus `SELECT, INSERT, UPDATE` on `outbox_dead_letters` (the outbox runner dead-letters a record at MaxAttempts). `test/postgres` gives the app role only the migrations' grants (no blanket grant in the helper), so a missing grant fails a test (`audit_runner_access_test.go`, `migrations_test.go`).

`postgres.MigrateSchema` runs `outbox.ApplySchema` then `auditoutbox.ApplySchema` **then** domain migrations (MIG-2). Runs once per release via the Helm pre-install/pre-upgrade hook Job (`cmd/migrate`); server runs at startup only when `RUN_MIGRATIONS` is unset or true.

Uses `MIGRATION_DATABASE_URL` (direct Postgres as `commercial_entitlements_migrator`, **bypasses PgBouncer** — CONFIG-2; DDL incompatible with transaction pooling); `pgcommon.MigrationDSNFromEnv` falls back to the app DSN when unset.

**Migration invariants (MIG-1..3):**
- **MIG-1** — A migration file on `origin/main` is **immutable**. Schema changes go in a new, additive `NNNNNN_<name>.{up,down}.sql`.
- **MIG-2** — `outbox.ApplySchema` and `auditoutbox.ApplySchema` run before domain migrations.
- **MIG-3** — Migrations run as a BYPASSRLS role (`commercial_entitlements_migrator`); 000011 asserts it.

**Migration rules for new tables:**
1. `CREATE TABLE IF NOT EXISTS` with PK `UUID DEFAULT gen_random_uuid()` (or a natural key, as `quota_counter_resets`).
2. `ENABLE ROW LEVEL SECURITY; FORCE ROW LEVEL SECURITY;` for tenant-scoped tables.
3. `CREATE POLICY tenant_isolation_<table> ON <table> USING (tenant_id = current_setting('app.tenant_id', true)::uuid);`
4. `REVOKE ALL ON <table> FROM PUBLIC;`
5. `GRANT` to `commercial_entitlements_app` exactly the DML the app pool uses (`ON CONFLICT DO UPDATE` needs UPDATE; a delete on the app pool needs DELETE). Reconciler/worker sweeps run on the BYPASSRLS system pool and need no app grant.
6. `CREATE TRIGGER <table>_touch BEFORE UPDATE ON <table> FOR EACH ROW EXECUTE FUNCTION touch_row();` — bumps only `updated_at` unless the table is added to `touch_row()`'s list (TRG-1).

## Concurrency Invariants (CONC-1..3)

- **CONC-1** — As built, optimistic locking (`record_version` in WHERE, `ErrOptimisticLockConflict` on 0 rows) is on `quota_addons` (`Update`), `quota_addon_shortfalls` (ENT-O7 `If-Match`) and `entitlement_overrides` (upsert `WHERE record_version = EXCLUDED.record_version - 1`). `tenant_trial_assignments` and `plan_catalog_cache` carry `record_version` but upsert without a guard; `entitlement_snapshots` is ordered by `version` / `source_record_version` (ENT-INV-1); `trial_entitlement_overrides` has no version. `AddonRepository.RecordExpiryDeferral` is a deliberate exception (no version check, ENT-D8).
- **CONC-2** — `UPDATE ... WHERE id=$1 AND tenant_id=$2 AND record_version=$3`: `RowsAffected() == 0` → `domain.ErrOptimisticLockConflict` → 409.
- **CONC-3** — a version conflict is a plain RFC 9457 `409` (`errorCode` `OPTIMISTIC_LOCK_CONFLICT`) with no version in the body; the caller re-reads with GET and retries (LLD rev 1.50). Deadlock / serialization failure → 409 `concurrent_update` (`wrapConnErr`).
