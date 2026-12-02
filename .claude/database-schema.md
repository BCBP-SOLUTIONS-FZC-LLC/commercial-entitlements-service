# Database Schema

Database `commercial_entitlements` on RDS PostgreSQL 16, fronted by PgBouncer transaction pooling.
Pool: `pgcommon.NewPool(... GUCProvider: pgadapter.TenantGUCProvider)` — binds the tenant recorded by `port.WithTenantID`.
Local dev uses `postgres:16-alpine` in `docker-compose.yml`.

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

-- 000011 (ENT-D11) replaced 000001's approve/reject model:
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
| `entitlement_snapshots` | PK `tenant_id` (one row per tenant). `version BIGINT` (monotonically increasing; upsert only applies when incoming > stored — ENT-INV-1). `plan TEXT`, `state entitlement_state`, `limits JSONB`, `feature_flags JSONB`, `model_tier TEXT`, `trial_profile TEXT`. `cause effective_set_cause`. `computed_at TIMESTAMPTZ`. |
| `entitlement_overrides` | PK `id UUID`. `tenant_id`, `limit_key TEXT`, `value BIGINT`, `expires_at TIMESTAMPTZ` (nullable — no expiry = permanent). `set_by TEXT`, `reason TEXT`. `record_version BIGINT`. Partial unique index `uq_overrides_active (tenant_id, limit_key) WHERE deleted_at IS NULL`. |
| `override_history` | Append-only audit of every override lifecycle event. `tenant_id`, `limit_key`, `action override_action`, `old_value`/`new_value`, `actor TEXT`, `occurred_at`. No RLS (audit-only). |
| `quota_addons` | Quota addon packs. `id`, `tenant_id`, `limit_key TEXT`, `total_tokens BIGINT`, `remaining_tokens BIGINT`, `status quota_addon_status` (`active|consumed|expired|revoked|refunded|forfeited`). `total_tokens` is the original purchased quantity and is **immutable** — refunds reduce `remaining_tokens` and are recorded in `quota_addon_refunds` (ENT-D16); consumed = total − remaining − Σ refunds; removable only when active and nothing drawn. `expires_at TIMESTAMPTZ` (nullable; set to +12 months on operator grants without `expires_at` and on billing purchases). `expiry_deferred_since TIMESTAMPTZ` (nullable) and `expiry_attempts INTEGER >= 0` record a deferred expiry (ENT-D8, 000009), cleared on expiry. `granted_by TEXT`, `reason TEXT`. `record_version`. Optimistic locking on `remaining_tokens` decrements. |
| `quota_addon_refunds` | Append-only ledger of applied Billing add-on refunds (F-3). `billing_ref UUID PK` (Billing `refund_id`), `tenant_id`, `addon_id` FK, `purchase_ref UUID`, `tokens_removed BIGINT >= 0` (0 when nothing was unused), `applied_at`. RLS forced; app role SELECT, INSERT. Claimed with `ON CONFLICT DO NOTHING` in the refund's transaction → refunds idempotent on `refund_id` beyond the `processed_events` TTL. |
| `quota_addon_drawdown_requests` | One row per ENT-I3 request (000010). `id`, `tenant_id`, `limit_key`, `period_start TIMESTAMPTZ`, `request_id UUID` (idempotency key), `tokens_requested > 0`, `tokens_covered`, `shortfall_tokens` (CHECK covered + shortfall = requested), `recorded_at`. Unique on `(tenant_id, request_id)` (ENT-INV-3, QAD-1); several per tenant and period (UM-OQ-2). App role: SELECT, INSERT only. Shortfalls reference it (`drawdown_id`). |
| `quota_addon_drawdowns` | Per-pack ledger: one row per pack a request drew from. `id`, `addon_id` (FK `quota_addons`, RESTRICT), `drawdown_request_id` (FK, 000010), `tenant_id`, `limit_key`, `tokens_consumed > 0`, `period_start TIMESTAMPTZ`, `request_id` (copied, not unique), `recorded_at`. A shortfall-only request has none. |
| `quota_addon_shortfalls` | Shortfall lifecycle (ENT-D9/D11). `id`, `tenant_id`, `drawdown_id`, `limit_key`, `requested`, `available`, `shortfall` (BIGINT). `status` (`open`/`under_review`/`resolved`), `resolution`, `disposition_owner`, `disposition_by`, `disposition_ref`, `reason`, `auto_accepted`, `escalated`, `record_version` (ENT-O7 If-Match), `created_at`, `updated_at`, `resolved_at`. |
| `tenant_trial_assignments` | PK `tenant_id`. One trial assignment per tenant at a time. `plan_code TEXT`, `profile trial_profile`, `starts_at`, `ends_at`, `set_by`. `record_version`. Upserted on conflict. |
| `trial_entitlement_overrides` | Trial-scoped per-key limit overrides. PK `(tenant_id, limit_key)`. `value BIGINT`, `set_by TEXT`. Only applied when `state = trial` (ENT-INV-5) and the tenant's trial profile is `custom` (LLD TTA-4, D-047); rows stay stored under other profiles but are ignored. |
| `plan_catalog_cache` | Local cache of plan definitions fetched from IAM catalog. PK `plan_code TEXT`. `display_name`, `definition JSONB`, `record_version`, `cached_at`. Invalidated by `PlanCatalogChanged` events and `catalog-refresh` job. |
| `quota_counter_resets` | ENT-D13e conversion counter resets (migration 000008). PK `(tenant_id, limit_key, month_start)`; `month_start TIMESTAMPTZ` (00:00 UTC on the 1st), `reset_at TIMESTAMPTZ` (CHECK: within that month), `recorded_at`. RLS forced (`tenant_isolation_quota_counter_resets`); app role SELECT, INSERT, UPDATE. Read by the ENT-D13a ceiling add-back; written only when `FEATURE_CONVERSION_RESET=true`. |
| `processed_events` | Consumer-idempotency ledger. PK `(event_id UUID, consumer TEXT)`. 8-day retention. No RLS, no FK. Only written via `inbox.Store.Process`. |

**Library-owned tables (not counted above):** `outbox_events`/`outbox_dead_letters` (`outbox.ApplySchema`) and `pending_audit_entries` (`auditoutbox.ApplySchema`). Their schema is the library's; this service only adds grants.

## Row-Level Security

Every tenant-scoped table (`entitlement_snapshots`, `entitlement_overrides`, `quota_addons`, `quota_addon_drawdown_requests`, `quota_addon_drawdowns`, `quota_addon_refunds`, `quota_addon_shortfalls`, `tenant_trial_assignments`, `trial_entitlement_overrides`, `quota_counter_resets`) has:

```sql
ENABLE ROW LEVEL SECURITY;
FORCE ROW LEVEL SECURITY;
REVOKE ALL FROM PUBLIC;
CREATE POLICY tenant_isolation ON <table>
    USING (tenant_id = current_setting('app.tenant_id', true)::UUID);
GRANT SELECT, INSERT, UPDATE ON <table> TO commercial_entitlements_app;
```

**Exceptions:**
- `plan_catalog_cache` — global table, no RLS (plan codes are tenant-agnostic).
- `processed_events` — global idempotency ledger, no RLS.
- `override_history` — append-only audit, no RLS (read by operator tools only).

**RLS invariants:**
- **RLS-1** — Every tenant-scoped table runs `ENABLE + FORCE + policy + REVOKE ALL FROM PUBLIC`.
- **RLS-2** — Missing GUC → NULL → 0 rows; an empty GUC (reset on a reused backend) fails the `::uuid` cast → query error. Either way no row is returned and no write succeeds.
- **RLS-3** — Cross-tenant INSERT/UPDATE rejected by the policy's implicit `WITH CHECK`.
- **RLS-4** — Only `commercial_entitlements_migrator` holds BYPASSRLS. App role never bypasses RLS.
- **RLS-5** — Every request and event binds its tenant with `port.WithTenantID` (`tenantIDGate` on `/tenants/:id` routes; every service method that takes a tenant). `TenantGUCProvider` sets `app.tenant_id` when a tx opens; `RunInTx` and repositories bind an already-open inbox tx with `set_config('app.tenant_id', $1, true)` when they join it. A call with no tenant sees no row.
- **RLS-6** — GUC is **transaction-local** (`SET LOCAL`). Auto-resets at COMMIT/ROLLBACK. Never leaks across a PgBouncer pooled backend.

## Triggers — `touch_row()`

```sql
CREATE OR REPLACE FUNCTION touch_row() RETURNS trigger AS $$
BEGIN
  NEW.updated_at     := now();
  NEW.record_version := OLD.record_version + 1;
  RETURN NEW;
END; $$ LANGUAGE plpgsql;
```

`BEFORE UPDATE ... FOR EACH ROW` on every `record_version`-carrying table.

**Trigger invariants (TRG-1..2):**
- **TRG-1** — Client code **never sets `record_version`** in an UPDATE's SET clause. The trigger owns it. Optimistic-lock `UPDATE ... WHERE id=$1 AND record_version=$2` reads the version in WHERE only.
- **TRG-2** — `updated_at` is DB-managed; client-supplied values are overwritten.

## Migrations

Current migrations in `internal/adapter/outbound/postgres/migrations/`:
- **`000001_initial_schema.{up,down}.sql`** — all tables, ENUMs, RLS, triggers, grants in one consolidated migration (service never deployed; no incremental history to preserve).
- **`000002_addon_billing_ref`** — `quota_addons.billing_ref` + partial unique index (purchase idempotency).
- **`000003_fix_quota_addons_grant`, `000004_fix_app_role_grants`** — grants to the real app role `commercial_entitlements_app`.
- **`000005_quota_addon_refunds`** — append-only refund ledger keyed by Billing `refund_id` (F-3); system of record for refunded amounts.
- **`000006_quota_addon_status_refunded`** — adds `refunded` to `quota_addon_status` (ENT-D16).
- **`000007_quota_addon_status_forfeited`** — adds `forfeited` to `quota_addon_status` (E-9): active packs are forfeited, not deleted, on `TenantMembershipsPurged` (drawdown/refund ledgers reference them `ON DELETE RESTRICT`).
- **`000008_quota_counter_resets`** — table `quota_counter_resets` (ENT-D13e, UM-OQ-1): one row per tenant, limit key and month with the latest conversion counter reset; RLS + `tenant_isolation_quota_counter_resets`; app role `SELECT, INSERT, UPDATE`.
- **`000009_quota_addon_expiry_deferral`** — `quota_addons.expiry_deferred_since`, `expiry_attempts` (CHECK ≥ 0) and partial index `idx_quota_addons_expiry_deferred` (ENT-D8 deferred pack expiry, UM-OQ-5).
- **`000010_quota_addon_drawdown_requests`** — `quota_addon_drawdown_requests` (one row per ENT-I3 request; unique `(tenant_id, request_id)`; RLS; SELECT/INSERT grant) and `quota_addon_drawdowns.drawdown_request_id` + `seq` (FIFO order; `NOT VALID` CHECK requires both on new rows); the `request_id` unique index moves from the ledger to the request table. Fixes ENT-I3, which failed the ledger's `addon_id` FK and `tokens_consumed > 0` CHECK on every call.
- **`000011_shortfall_resolution_ent_d11`** — ENT-D11 shortfall dispositions (rev 1.45, UM S-2/S-5): statuses `open` / `under_review` / `resolved`, `resolution` with derived `disposition_owner`, `disposition_ref` required for all but `accepted_loss`, `reason`, `auto_accepted`, `escalated`, `record_version`; `list_shortfalls_all_tenants` (`SECURITY DEFINER`) for the cross-tenant ENT-O6 list.
- **`000012_grant_snapshot_delete`** — grants `DELETE` on `entitlement_snapshots` to `commercial_entitlements_app` (D-043; first numbered 000009, then 000011, renumbered after main's 000009/000010/000011, MIG-1): the server's gone-tenant cleanup (`ForgetTenant`, F1) deletes snapshots on the app pool.

`postgres.MigrateSchema` runs `outbox.ApplySchema` then `auditoutbox.ApplySchema` **then** domain migrations (MIG-2). Runs once per release via the Helm pre-install/pre-upgrade hook Job (`cmd/migrate`); server runs at startup only when `RUN_MIGRATIONS` is unset or true.

Uses `MIGRATION_DATABASE_URL` (direct Postgres, **bypasses PgBouncer** — CONFIG-2; DDL incompatible with transaction pooling).

**Migration invariants (MIG-1..3):**
- **MIG-1** — A migration file on `origin/main` is **immutable**. Schema changes go in a new, additive `NNNNNN_<name>.{up,down}.sql`.
- **MIG-2** — `outbox.ApplySchema` and `auditoutbox.ApplySchema` run before domain migrations.
- **MIG-3** — Only `commercial_entitlements_migrator` holds BYPASSRLS.

**Migration rules for new tables:**
1. `CREATE TABLE IF NOT EXISTS` with PK `UUID DEFAULT gen_random_uuid()`.
2. `ENABLE ROW LEVEL SECURITY; FORCE ROW LEVEL SECURITY;` for tenant-scoped tables.
3. `CREATE POLICY tenant_isolation ON <table> USING (tenant_id = current_setting('app.tenant_id', true)::UUID);`
4. `REVOKE ALL ON <table> FROM PUBLIC;`
5. `GRANT SELECT, INSERT, UPDATE ON <table> TO commercial_entitlements_app;` (add DELETE if the server deletes rows on the app pool, e.g. `ForgetTenant` on `entitlement_snapshots`, D-043). The reconciler needs no grant: its system pool (`SYSTEM_DATABASE_URL`) is `commercial_entitlements_migrator`, the table owner and the only BYPASSRLS role (MIG-3).
6. `CREATE TRIGGER touch_<table> BEFORE UPDATE ON <table> FOR EACH ROW EXECUTE FUNCTION touch_row();` for tables with `record_version`.

## Concurrency Invariants (CONC-1..3)

- **CONC-1** — All 7 `record_version`-carrying tables use optimistic locking: `entitlement_overrides`, `quota_addons`, `quota_addon_shortfalls`, `entitlement_snapshots`, `tenant_trial_assignments`, `trial_entitlement_overrides`, `plan_catalog_cache`. `processed_events` and `quota_addon_drawdowns` excluded.
- **CONC-2** — `UPDATE ... WHERE id=$1 AND record_version=$2`: `RowsAffected() == 0` → `domain.ErrOptimisticLockConflict`.
- **CONC-3** — Override PUT 409 detail reads "record_version N does not match current record_version M" (lost concurrent write: "override was changed concurrently; re-read record_version and retry"); no structured version field.
