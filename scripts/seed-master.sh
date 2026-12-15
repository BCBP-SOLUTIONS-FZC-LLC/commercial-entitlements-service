#!/usr/bin/env bash
# seed-master.sh — Manual-testing seed for commercial-entitlements (v1).
#
# Idempotent: re-running is safe (ON CONFLICT DO NOTHING / DO UPDATE).
# Connects as commercial_entitlements_migrator (BYPASSRLS) so RLS
# policies are bypassed and GUC app.tenant_id need not be set.
#
# Usage:
#   ./scripts/seed-master.sh                    # uses SYSTEM_DATABASE_URL from .env
#   ENT_DSN=postgres://... ./scripts/seed-master.sh
#
# After seeding, verify with:
#   psql "$ENT_DSN" -c "SELECT tenant_id, plan, state FROM entitlement_snapshots;"
set -euo pipefail

# ── DSN ──────────────────────────────────────────────────────────────────────
# Source .env if present so SYSTEM_DATABASE_URL is available.
if [[ -f "$(dirname "$0")/../.env" ]]; then
  set -a && source "$(dirname "$0")/../.env" && set +a
fi

ENT_DSN="${ENT_DSN:-${SYSTEM_DATABASE_URL:-postgres://commercial_entitlements_migrator:devpassword@localhost:5435/commercial_entitlements?sslmode=disable}}"
ORG_DSN="${ORG_DSN:-postgres://postgres:devpassword@localhost:5435/org_membership?sslmode=disable}"

psql()     { command psql -v ON_ERROR_STOP=1 "$ENT_DSN" "$@"; }
psql_org() { command psql -v ON_ERROR_STOP=1 "$ORG_DSN" "$@"; }

echo "==> Seeding commercial-entitlements test data"
echo "    ENT DSN: $ENT_DSN"
echo "    ORG DSN: $ORG_DSN"
echo ""

# ── Fixed UUIDs ───────────────────────────────────────────────────────────────
# Format: aaaa00NN-... (read-only scenario tenants)
#         bbbb00NN-... (mutation scenario tenants)
#         cccc00NN-... (users)
#         dddd00NN-... (addon pack IDs)
#         eeee00NN-... (drawdown request IDs)

# Read-only tenants (ENT-I1 / ENT-T1 / ENT-I2 / ENT-O1 reads)
TENANT_ACTIVE="aaaa0001-0001-0001-0001-000000000001"       # active, pro, snapshot present
TENANT_TRIAL="aaaa0002-0001-0001-0001-000000000002"        # trial, starter, trial profile set
TENANT_SUSPENDED="aaaa0003-0001-0001-0001-000000000003"    # suspended, pro
TENANT_GRACE="aaaa0004-0001-0001-0001-000000000004"        # grace_period, starter
TENANT_NO_SNAPSHOT="aaaa0005-0001-0001-0001-000000000005"  # no snapshot → ENT-I1 returns 404
TENANT_WITH_OVERRIDES="aaaa0006-0001-0001-0001-000000000006"  # active + overrides set
TENANT_WITH_ADDONS="aaaa0007-0001-0001-0001-000000000007"     # active + addon packs
TENANT_TRIAL_CUSTOM="aaaa0008-0001-0001-0001-000000000008"    # trial, custom profile
TENANT_TRIAL_FULL="aaaa0009-0001-0001-0001-000000000009"      # trial, full_plan profile
TENANT_TRIAL_REDUCED="aaaa0010-0001-0001-0001-000000000010"   # trial, reduced_plan profile
TENANT_CANCELLED="aaaa0011-0001-0001-0001-000000000011"       # cancelled → retired, read_only removed in PR #28
TENANT_ENTERPRISE="aaaa0012-0001-0001-0001-000000000012"      # enterprise, unlimited limits (I1-13/I1-15)
TENANT_PROVISIONING="aaaa0013-0001-0001-0001-000000000013"    # provisioning state (I1-27)
TENANT_OFFBOARDED="aaaa0014-0001-0001-0001-000000000014"      # offboarded state (I1-28)
TENANT_UNKNOWN_STATE="aaaa0015-0001-0001-0001-000000000015"   # unknown state → defaults to suspended (I1-29)

# Mutation tenants (ENT-O1..O7 writes, ENT-I3 drawdowns)
TENANT_FOR_OVERRIDE="bbbb0001-0001-0001-0001-000000000001"    # for PUT/DELETE override tests
TENANT_FOR_TRIAL="bbbb0002-0001-0001-0001-000000000002"       # for trial profile assignment
TENANT_FOR_DRAWDOWN="bbbb0003-0001-0001-0001-000000000003"    # for ENT-I3 drawdown + shortfall
TENANT_FOR_SHORTFALL="bbbb0004-0001-0001-0001-000000000004"   # has open shortfall for ENT-O7

# Users
USER_OPERATOR="cccc0001-0001-0001-0001-000000000001"    # platform_operator
USER_TENANT_ADMIN="cccc0002-0001-0001-0001-000000000002" # tenant_owner

# Addon pack IDs
ADDON_ACTIVE_1="dddd0001-0001-0001-0001-000000000001"      # active pack on TENANT_WITH_ADDONS
ADDON_ACTIVE_2="dddd0002-0001-0001-0001-000000000002"      # second active pack (partial use)
ADDON_EXPIRED="dddd0003-0001-0001-0001-000000000003"       # expired pack
ADDON_FOR_DRAWDOWN="dddd0004-0001-0001-0001-000000000004"  # pack used in drawdown test
ADDON_FOR_SHORTFALL="dddd0005-0001-0001-0001-000000000005" # pack that caused shortfall

# Drawdown / shortfall IDs
DRAWDOWN_REQ_1="eeee0001-0001-0001-0001-000000000001"  # idempotency key for drawdown test
SHORTFALL_OPEN="ffff0001-0001-0001-0001-000000000001"  # open shortfall for ENT-O7 test

# ── 0. org_membership tenants ────────────────────────────────────────────────
# Insert minimal tenant rows so I-17 (GET /tenants/:id/plan-context) returns
# data for seeded tenants — enabling recompute + event emission in dev.
# Status mapping: grace_period→past_due, provisioning→trial, offboarded→offboarded
echo "==> 0. Seeding org_membership tenants (I-17 support)"
psql_org <<SQL
-- Only active/trial tenants — simpler constraints, sufficient for I-17 recompute.
-- Suspended/offboarded tenants keep their state via entitlements snapshot only.
INSERT INTO tenants (id, slug, name, plan, status, trial_ends_at, subscription_started_at, realm_id, realm_type)
VALUES
  ('$TENANT_ACTIVE',         'seed-active',         'Seed Active',          'pro',        'active', NULL,                        now()-interval'30 days', 'trial', 'shared'),
  ('$TENANT_TRIAL',          'seed-trial',          'Seed Trial',           'starter',    'trial',  now()+interval'25 days',     NULL,                   'trial', 'shared'),
  ('$TENANT_GRACE',          'seed-grace',          'Seed Grace',           'starter',    'trial',  now()+interval'3 days',      NULL,                   'trial', 'shared'),
  ('$TENANT_NO_SNAPSHOT',    'seed-no-snapshot',    'Seed No Snapshot',     'starter',    'trial',  now()+interval'30 days',     NULL,                   'trial', 'shared'),
  ('$TENANT_WITH_OVERRIDES', 'seed-overrides',      'Seed Overrides',       'pro',        'active', NULL,                        now()-interval'30 days', 'trial', 'shared'),
  ('$TENANT_WITH_ADDONS',    'seed-addons',         'Seed Addons',          'pro',        'active', NULL,                        now()-interval'30 days', 'trial', 'shared'),
  ('$TENANT_TRIAL_CUSTOM',   'seed-trial-custom',   'Seed Trial Custom',    'starter',    'trial',  now()+interval'27 days',     NULL,                   'trial', 'shared'),
  ('$TENANT_TRIAL_FULL',     'seed-trial-full',     'Seed Trial Full',      'starter',    'trial',  now()+interval'27 days',     NULL,                   'trial', 'shared'),
  ('$TENANT_TRIAL_REDUCED',  'seed-trial-reduced',  'Seed Trial Reduced',   'starter',    'trial',  now()+interval'27 days',     NULL,                   'trial', 'shared'),
  ('$TENANT_ENTERPRISE',     'seed-enterprise',     'Seed Enterprise',      'enterprise', 'active', NULL,                        now()-interval'90 days', 'trial', 'shared'),
  ('$TENANT_PROVISIONING',   'seed-provisioning',   'Seed Provisioning',    'starter',    'trial',  now()+interval'30 days',     NULL,                   'trial', 'shared'),
  ('$TENANT_FOR_OVERRIDE',   'seed-for-override',   'Seed For Override',    'pro',        'active', NULL,                        now()-interval'30 days', 'trial', 'shared'),
  ('$TENANT_FOR_TRIAL',      'seed-for-trial',      'Seed For Trial',       'starter',    'trial',  now()+interval'30 days',     NULL,                   'trial', 'shared'),
  ('$TENANT_FOR_DRAWDOWN',   'seed-for-drawdown',   'Seed For Drawdown',    'pro',        'active', NULL,                        now()-interval'30 days', 'trial', 'shared'),
  ('$TENANT_FOR_SHORTFALL',  'seed-for-shortfall',  'Seed For Shortfall',   'pro',        'active', NULL,                        now()-interval'30 days', 'trial', 'shared')
ON CONFLICT (id) DO UPDATE
  SET plan   = EXCLUDED.plan,
      status = EXCLUDED.status;
SQL

# ── 1. Plan Catalog Cache ─────────────────────────────────────────────────────
# Needed by ENT-I2 (GET /plans/current). The catalog-admin service also
# populates this — these rows let ENT-I2 work without catalog-admin running.
echo "==> 1. Seeding plan_catalog_cache (ENT-I2)"
psql <<SQL
INSERT INTO plan_catalog_cache (plan_code, display_name, definition, record_version, cached_at)
VALUES
  ('starter', 'Starter', '{
    "code": "starter",
    "display_name": "Starter",
    "branding": "none",
    "model_tier": "basic",
    "feature_flags": [],
    "limits": {
      "llm_token_quota_monthly":    {"value": 500000},
      "api_request_budget_monthly": {"value": 250000},
      "api_rate_limit_rps":         {"value": 10},
      "workflow_template_limit":    {"value": 5},
      "tender_limit":               {"value": 25}
    }
  }'::jsonb, 1, now()),
  ('pro', 'Pro', '{
    "code": "pro",
    "display_name": "Pro",
    "branding": "logo",
    "model_tier": "standard",
    "feature_flags": ["token_addons"],
    "limits": {
      "llm_token_quota_monthly":    {"value": 5000000},
      "api_request_budget_monthly": {"value": 2500000},
      "api_rate_limit_rps":         {"value": 50},
      "workflow_template_limit":    {"value": 50},
      "tender_limit":               {"value": 250}
    }
  }'::jsonb, 1, now()),
  ('enterprise', 'Enterprise', '{
    "code": "enterprise",
    "display_name": "Enterprise",
    "branding": "logo",
    "model_tier": "premium",
    "feature_flags": ["token_addons", "custom_workflows"],
    "limits": {
      "llm_token_quota_monthly":    {"value": 25000000},
      "api_request_budget_monthly": {"value": 25000000},
      "api_rate_limit_rps":         {"value": 200},
      "workflow_template_limit":    {"value": null},
      "tender_limit":               {"value": null}
    }
  }'::jsonb, 1, now())
ON CONFLICT (plan_code) DO UPDATE
  SET display_name  = EXCLUDED.display_name,
      definition    = EXCLUDED.definition,
      record_version = EXCLUDED.record_version,
      cached_at     = EXCLUDED.cached_at;
SQL

# ── 2. Entitlement Snapshots ──────────────────────────────────────────────────
# Needed by ENT-I1, ENT-T1. Each tenant must have version > 0.
echo "==> 2. Seeding entitlement_snapshots (ENT-I1 / ENT-T1)"
psql <<SQL
INSERT INTO entitlement_snapshots
  (tenant_id, version, source_record_version, plan, state,
   feature_flags, model_tier, limits, trial_profile, cause, computed_at, custom_branding)
VALUES
  -- TENANT_ACTIVE: pro plan, active state
  ('$TENANT_ACTIVE', 1, 1, 'pro', 'active',
   '["token_addons"]'::jsonb, 'standard',
   '{
     "llm_token_quota_monthly":    {"value": 5000000},
     "api_request_budget_monthly": {"value": 2500000},
     "api_rate_limit_rps":         {"value": 50},
     "workflow_template_limit":    {"value": 50},
     "tender_limit":               {"value": 250}
   }'::jsonb,
   NULL, 'plan_change', now(), 'logo'),

  -- TENANT_TRIAL: starter plan, trial state
  -- limits reflect trial_entitlement_overrides applied (llm=150000, workflow=10)
  ('$TENANT_TRIAL', 1, 1, 'starter', 'trial',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 150000},
     "api_request_budget_monthly": {"value": 250000},
     "api_rate_limit_rps":         {"value": 10},
     "workflow_template_limit":    {"value": 10},
     "tender_limit":               {"value": 25}
   }'::jsonb,
   'trial_specific', 'trial_change', now(), NULL),

  -- TENANT_SUSPENDED: pro plan, suspended
  ('$TENANT_SUSPENDED', 1, 1, 'pro', 'suspended',
   '["token_addons"]'::jsonb, 'standard',
   '{
     "llm_token_quota_monthly":    {"value": 0},
     "api_request_budget_monthly": {"value": 0},
     "api_rate_limit_rps":         {"value": 0},
     "workflow_template_limit":    {"value": 0},
     "tender_limit":               {"value": 0}
   }'::jsonb,
   NULL, 'billing_event', now(), NULL),

  -- TENANT_GRACE: starter plan, grace_period
  ('$TENANT_GRACE', 1, 1, 'starter', 'grace_period',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 500000},
     "api_request_budget_monthly": {"value": 250000},
     "api_rate_limit_rps":         {"value": 10},
     "workflow_template_limit":    {"value": 5},
     "tender_limit":               {"value": 25}
   }'::jsonb,
   NULL, 'billing_event', now(), NULL),

  -- TENANT_WITH_OVERRIDES: pro plan, active, some limits overridden
  -- overrides: llm=2x plan, rps=200 (with expiry)
  ('$TENANT_WITH_OVERRIDES', 1, 1, 'pro', 'active',
   '["token_addons"]'::jsonb, 'standard',
   '{
     "llm_token_quota_monthly":    {"value": 10000000},
     "api_request_budget_monthly": {"value": 2500000},
     "api_rate_limit_rps":         {"value": 200},
     "workflow_template_limit":    {"value": 50},
     "tender_limit":               {"value": 250}
   }'::jsonb,
   NULL, 'override_change', now(), 'logo'),

  -- TENANT_WITH_ADDONS: pro plan, active, has addon balance
  ('$TENANT_WITH_ADDONS', 1, 1, 'pro', 'active',
   '["token_addons"]'::jsonb, 'standard',
   '{
     "llm_token_quota_monthly":    {"value": 5200000, "addon_balance": 200000},
     "api_request_budget_monthly": {"value": 2500000},
     "api_rate_limit_rps":         {"value": 50},
     "workflow_template_limit":    {"value": 50},
     "tender_limit":               {"value": 250}
   }'::jsonb,
   NULL, 'addon_change', now(), 'logo'),

  -- TENANT_ENTERPRISE: enterprise plan, unlimited limits (I1-13 / I1-15)
  ('$TENANT_ENTERPRISE', 1, 1, 'enterprise', 'active',
   '["token_addons","custom_workflows"]'::jsonb, 'premium',
   '{
     "llm_token_quota_monthly":    {"value": null},
     "api_request_budget_monthly": {"value": null},
     "api_rate_limit_rps":         {"value": 200},
     "workflow_template_limit":    {"value": null},
     "tender_limit":               {"value": null}
   }'::jsonb,
   NULL, 'plan_change', now(), 'logo'),

  -- TENANT_PROVISIONING: provisioning state (I1-27)
  ('$TENANT_PROVISIONING', 1, 1, 'starter', 'provisioning',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 500000},
     "api_request_budget_monthly": {"value": 250000},
     "api_rate_limit_rps":         {"value": 10},
     "workflow_template_limit":    {"value": 5},
     "tender_limit":               {"value": 25}
   }'::jsonb,
   NULL, 'plan_change', now(), NULL),

  -- TENANT_OFFBOARDED: offboarded state (I1-28) — all zeros
  ('$TENANT_OFFBOARDED', 1, 1, 'starter', 'offboarded',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 0},
     "api_request_budget_monthly": {"value": 0},
     "api_rate_limit_rps":         {"value": 0},
     "workflow_template_limit":    {"value": 0},
     "tender_limit":               {"value": 0}
   }'::jsonb,
   NULL, 'billing_event', now(), NULL),

  -- TENANT_UNKNOWN_STATE: unknown state → service defaults to suspended (I1-29)
  ('$TENANT_UNKNOWN_STATE', 1, 1, 'starter', 'suspended',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 0},
     "api_request_budget_monthly": {"value": 0},
     "api_rate_limit_rps":         {"value": 0},
     "workflow_template_limit":    {"value": 0},
     "tender_limit":               {"value": 0}
   }'::jsonb,
   NULL, 'billing_event', now(), NULL),

  -- TENANT_TRIAL_CUSTOM: trial, custom profile — limits from trial_entitlement_overrides
  ('$TENANT_TRIAL_CUSTOM', 1, 1, 'starter', 'trial',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 200000},
     "api_request_budget_monthly": {"value": 250000},
     "api_rate_limit_rps":         {"value": 10},
     "workflow_template_limit":    {"value": 15},
     "tender_limit":               {"value": 25}
   }'::jsonb,
   'custom', 'trial_change', now(), NULL),

  -- TENANT_TRIAL_FULL: trial, full_plan profile — same limits as real starter plan
  ('$TENANT_TRIAL_FULL', 1, 1, 'starter', 'trial',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 500000},
     "api_request_budget_monthly": {"value": 250000},
     "api_rate_limit_rps":         {"value": 10},
     "workflow_template_limit":    {"value": 5},
     "tender_limit":               {"value": 25}
   }'::jsonb,
   'full_plan', 'trial_change', now(), NULL),

  -- TENANT_TRIAL_REDUCED: trial, reduced_plan profile (from catalog trial_profiles)
  ('$TENANT_TRIAL_REDUCED', 1, 1, 'starter', 'trial',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 50000},
     "api_request_budget_monthly": {"value": 2500},
     "api_rate_limit_rps":         {"value": 5},
     "workflow_template_limit":    {"value": 2},
     "tender_limit":               {"value": 5}
   }'::jsonb,
   'reduced_plan', 'trial_change', now(), NULL),

  -- TENANT_FOR_OVERRIDE (mutation): pro plan, active — will receive override writes
  ('$TENANT_FOR_OVERRIDE', 1, 1, 'pro', 'active',
   '["token_addons"]'::jsonb, 'standard',
   '{
     "llm_token_quota_monthly":    {"value": 5000000},
     "api_request_budget_monthly": {"value": 2500000},
     "api_rate_limit_rps":         {"value": 50},
     "workflow_template_limit":    {"value": 50},
     "tender_limit":               {"value": 250}
   }'::jsonb,
   NULL, 'plan_change', now(), 'logo'),

  -- TENANT_FOR_TRIAL (mutation): starter plan, trial — will receive trial profile
  ('$TENANT_FOR_TRIAL', 1, 1, 'starter', 'trial',
   '[]'::jsonb, 'basic',
   '{
     "llm_token_quota_monthly":    {"value": 500000},
     "api_request_budget_monthly": {"value": 250000},
     "api_rate_limit_rps":         {"value": 10},
     "workflow_template_limit":    {"value": 5},
     "tender_limit":               {"value": 25}
   }'::jsonb,
   NULL, 'trial_change', now(), NULL),

  -- TENANT_FOR_DRAWDOWN (mutation): pro plan, active, has addon — ENT-I3 tests
  ('$TENANT_FOR_DRAWDOWN', 1, 1, 'pro', 'active',
   '["token_addons"]'::jsonb, 'standard',
   '{
     "llm_token_quota_monthly":    {"value": 5050000, "addon_balance": 50000},
     "api_request_budget_monthly": {"value": 2500000},
     "api_rate_limit_rps":         {"value": 50},
     "workflow_template_limit":    {"value": 50},
     "tender_limit":               {"value": 250}
   }'::jsonb,
   NULL, 'addon_change', now(), 'logo'),

  -- TENANT_FOR_SHORTFALL (mutation): active, addon nearly exhausted — ENT-O6/O7
  ('$TENANT_FOR_SHORTFALL', 1, 1, 'pro', 'active',
   '["token_addons"]'::jsonb, 'standard',
   '{
     "llm_token_quota_monthly":    {"value": 5000000},
     "api_request_budget_monthly": {"value": 2500000},
     "api_rate_limit_rps":         {"value": 50},
     "workflow_template_limit":    {"value": 50},
     "tender_limit":               {"value": 250}
   }'::jsonb,
   NULL, 'addon_change', now(), 'logo')

ON CONFLICT (tenant_id) DO UPDATE
  SET version               = EXCLUDED.version,
      source_record_version = EXCLUDED.source_record_version,
      plan                  = EXCLUDED.plan,
      state                 = EXCLUDED.state,
      feature_flags         = EXCLUDED.feature_flags,
      model_tier            = EXCLUDED.model_tier,
      limits                = EXCLUDED.limits,
      trial_profile         = EXCLUDED.trial_profile,
      cause                 = EXCLUDED.cause,
      computed_at           = EXCLUDED.computed_at,
      custom_branding       = EXCLUDED.custom_branding
  WHERE entitlement_snapshots.version <= EXCLUDED.version;
SQL

# ── 3. Entitlement Overrides (ENT-O1 reads) ───────────────────────────────────
echo "==> 3. Seeding entitlement_overrides (ENT-O1)"
psql <<SQL
INSERT INTO entitlement_overrides
  (tenant_id, limit_key, value, reason, set_by, expires_at, record_version)
VALUES
  -- TENANT_WITH_OVERRIDES: llm_token doubled (2x real pro), rps doubled, permanent
  ('$TENANT_WITH_OVERRIDES', 'llm_token_quota_monthly', 10000000,
   'Promotional limit increase', '$USER_OPERATOR', NULL, 1),
  ('$TENANT_WITH_OVERRIDES', 'api_rate_limit_rps', 200,
   'High-throughput tier', '$USER_OPERATOR',
   (now() + interval '30 days'), 1)
ON CONFLICT (tenant_id, limit_key) DO UPDATE
  SET value       = EXCLUDED.value,
      reason      = EXCLUDED.reason,
      set_by      = EXCLUDED.set_by,
      expires_at  = EXCLUDED.expires_at;
SQL

# ── 4. Trial Assignments + Trial Overrides (ENT-O3, ENT-O4) ──────────────────
echo "==> 4. Seeding trial assignments + trial overrides (ENT-O3 / ENT-O4)"
psql <<SQL
-- Trial profile for TENANT_TRIAL (read-only view)
INSERT INTO tenant_trial_assignments
  (tenant_id, plan_code, profile, starts_at, ends_at, set_by, record_version)
VALUES
  ('$TENANT_TRIAL', 'starter', 'trial_specific',
   now() - interval '5 days', now() + interval '25 days',
   '$USER_OPERATOR', 1)
ON CONFLICT (tenant_id) DO UPDATE
  SET plan_code    = EXCLUDED.plan_code,
      profile      = EXCLUDED.profile,
      starts_at    = EXCLUDED.starts_at,
      ends_at      = EXCLUDED.ends_at,
      set_by       = EXCLUDED.set_by,
      record_version = EXCLUDED.record_version + 1;

-- Trial-scoped limit overrides for TENANT_TRIAL (trial_specific)
INSERT INTO trial_entitlement_overrides (tenant_id, limit_key, value, set_by)
VALUES
  ('$TENANT_TRIAL', 'llm_token_quota_monthly', 150000, '$USER_OPERATOR'),
  ('$TENANT_TRIAL', 'workflow_template_limit',  10,     '$USER_OPERATOR')
ON CONFLICT (tenant_id, limit_key) DO UPDATE
  SET value  = EXCLUDED.value,
      set_by = EXCLUDED.set_by;

-- Trial assignments for TENANT_TRIAL_CUSTOM / FULL / REDUCED
INSERT INTO tenant_trial_assignments
  (tenant_id, plan_code, profile, starts_at, ends_at, set_by, record_version)
VALUES
  ('$TENANT_TRIAL_CUSTOM',  'starter', 'custom',       now() - interval '3 days', now() + interval '27 days', '$USER_OPERATOR', 1),
  ('$TENANT_TRIAL_FULL',    'starter', 'full_plan',    now() - interval '3 days', now() + interval '27 days', '$USER_OPERATOR', 1),
  ('$TENANT_TRIAL_REDUCED', 'starter', 'reduced_plan', now() - interval '3 days', now() + interval '27 days', '$USER_OPERATOR', 1)
ON CONFLICT (tenant_id) DO UPDATE
  SET plan_code      = EXCLUDED.plan_code,
      profile        = EXCLUDED.profile,
      starts_at      = EXCLUDED.starts_at,
      ends_at        = EXCLUDED.ends_at,
      set_by         = EXCLUDED.set_by,
      record_version = EXCLUDED.record_version + 1;

-- Trial overrides for TENANT_TRIAL_CUSTOM (custom profile needs overrides)
INSERT INTO trial_entitlement_overrides (tenant_id, limit_key, value, set_by)
VALUES
  ('$TENANT_TRIAL_CUSTOM', 'llm_token_quota_monthly',    200000, '$USER_OPERATOR'),
  ('$TENANT_TRIAL_CUSTOM', 'workflow_template_limit',    15,     '$USER_OPERATOR')
ON CONFLICT (tenant_id, limit_key) DO UPDATE
  SET value  = EXCLUDED.value,
      set_by = EXCLUDED.set_by;
SQL

# ── 5. Quota Addon Packs (ENT-O5 / ENT-I3) ───────────────────────────────────
echo "==> 5. Seeding quota_addons (ENT-O5 / ENT-I3)"
psql <<SQL
INSERT INTO quota_addons
  (id, tenant_id, limit_key, total_tokens, remaining_tokens,
   granted_by, reason, billing_ref, status, expires_at,
   expiry_attempts, record_version)
VALUES
  -- TENANT_WITH_ADDONS: two active packs
  ('$ADDON_ACTIVE_1', '$TENANT_WITH_ADDONS', 'llm_token_quota_monthly',
   100000, 100000, '$USER_OPERATOR', 'Purchased top-up pack',
   'billing-ref-0001', 'active', NULL, 0, 1),
  ('$ADDON_ACTIVE_2', '$TENANT_WITH_ADDONS', 'llm_token_quota_monthly',
   100000, 80000, '$USER_OPERATOR', 'Second top-up (partial use)',
   'billing-ref-0002', 'active',
   (now() + interval '20 days'), 0, 1),

  -- TENANT_WITH_ADDONS: one expired pack (for status filter tests)
  ('$ADDON_EXPIRED', '$TENANT_WITH_ADDONS', 'llm_token_quota_monthly',
   50000, 0, '$USER_OPERATOR', 'Expired pack',
   'billing-ref-0003', 'expired',
   (now() - interval '5 days'), 0, 1),

  -- TENANT_FOR_DRAWDOWN: one active pack — ENT-I3 draws from this
  ('$ADDON_FOR_DRAWDOWN', '$TENANT_FOR_DRAWDOWN', 'llm_token_quota_monthly',
   50000, 50000, '$USER_OPERATOR', 'Pack for drawdown test',
   'billing-ref-0004', 'active', NULL, 0, 1),

  -- TENANT_FOR_SHORTFALL: nearly-exhausted pack
  ('$ADDON_FOR_SHORTFALL', '$TENANT_FOR_SHORTFALL', 'llm_token_quota_monthly',
   10000, 0, '$USER_OPERATOR', 'Exhausted pack for shortfall test',
   'billing-ref-0005', 'consumed', NULL, 0, 1)

ON CONFLICT (id) DO NOTHING;
SQL

# ── 6. Drawdown Request + Shortfall (ENT-O6 / ENT-O7) ────────────────────────
# A drawdown request that exceeded available tokens → shortfall created.
echo "==> 6. Seeding drawdown request + shortfall (ENT-O6 / ENT-O7)"
psql <<SQL
-- Drawdown request: requested 15 000, only 10 000 available, 5 000 shortfall
INSERT INTO quota_addon_drawdown_requests
  (id, tenant_id, limit_key, period_start, request_id,
   tokens_requested, tokens_covered, shortfall_tokens, recorded_at)
VALUES
  ('$DRAWDOWN_REQ_1', '$TENANT_FOR_SHORTFALL',
   'llm_token_quota_monthly',
   date_trunc('month', now()),
   '$DRAWDOWN_REQ_1',
   15000, 10000, 5000,
   now() - interval '1 hour')
ON CONFLICT (id) DO NOTHING;

-- Shortfall row referencing that drawdown
INSERT INTO quota_addon_shortfalls
  (id, tenant_id, drawdown_id, limit_key,
   requested, available, shortfall,
   status, auto_accepted, escalated, record_version)
VALUES
  ('$SHORTFALL_OPEN', '$TENANT_FOR_SHORTFALL',
   '$DRAWDOWN_REQ_1', 'llm_token_quota_monthly',
   15000, 10000, 5000,
   'open', false, false, 1)
ON CONFLICT (id) DO NOTHING;
SQL

# ── 7. Verify ─────────────────────────────────────────────────────────────────
echo ""
echo "==> Seed complete. Verification:"
psql <<SQL
SELECT 'plan_catalog_cache'    AS table_name, count(*) FROM plan_catalog_cache
UNION ALL
SELECT 'entitlement_snapshots',                count(*) FROM entitlement_snapshots
UNION ALL
SELECT 'entitlement_overrides',                count(*) FROM entitlement_overrides
UNION ALL
SELECT 'tenant_trial_assignments',             count(*) FROM tenant_trial_assignments
UNION ALL
SELECT 'trial_entitlement_overrides',          count(*) FROM trial_entitlement_overrides
UNION ALL
SELECT 'quota_addons',                         count(*) FROM quota_addons
UNION ALL
SELECT 'quota_addon_drawdown_requests',        count(*) FROM quota_addon_drawdown_requests
UNION ALL
SELECT 'quota_addon_shortfalls',               count(*) FROM quota_addon_shortfalls;
SQL

echo ""
echo "==> Tenant UUIDs for test cases:"
echo "    TENANT_ACTIVE          = $TENANT_ACTIVE"
echo "    TENANT_TRIAL           = $TENANT_TRIAL"
echo "    TENANT_SUSPENDED       = $TENANT_SUSPENDED"
echo "    TENANT_GRACE           = $TENANT_GRACE"
echo "    TENANT_NO_SNAPSHOT     = $TENANT_NO_SNAPSHOT  (no snapshot → 404)"
echo "    TENANT_WITH_OVERRIDES  = $TENANT_WITH_OVERRIDES"
echo "    TENANT_WITH_ADDONS     = $TENANT_WITH_ADDONS"
echo "    TENANT_FOR_OVERRIDE    = $TENANT_FOR_OVERRIDE  (mutation)"
echo "    TENANT_FOR_TRIAL       = $TENANT_FOR_TRIAL     (mutation)"
echo "    TENANT_FOR_DRAWDOWN    = $TENANT_FOR_DRAWDOWN  (mutation)"
echo "    TENANT_FOR_SHORTFALL   = $TENANT_FOR_SHORTFALL (mutation)"
echo ""
echo "    TENANT_TRIAL_CUSTOM    = $TENANT_TRIAL_CUSTOM  (trial, custom profile)"
echo "    TENANT_TRIAL_FULL      = $TENANT_TRIAL_FULL    (trial, full_plan profile)"
echo "    TENANT_TRIAL_REDUCED   = $TENANT_TRIAL_REDUCED (trial, reduced_plan profile)"
echo "    TENANT_CANCELLED       = $TENANT_CANCELLED     (state=read_only)"
echo "    TENANT_ENTERPRISE      = $TENANT_ENTERPRISE    (enterprise, unlimited)"
echo "    TENANT_PROVISIONING    = $TENANT_PROVISIONING  (state=provisioning)"
echo "    TENANT_OFFBOARDED      = $TENANT_OFFBOARDED    (state=offboarded)"
echo "    TENANT_UNKNOWN_STATE   = $TENANT_UNKNOWN_STATE (unknown → suspended)"
echo ""
echo "    USER_OPERATOR          = $USER_OPERATOR"
echo "    USER_TENANT_ADMIN      = $USER_TENANT_ADMIN"
echo "    SHORTFALL_OPEN         = $SHORTFALL_OPEN"

# ── Purge SQS queues ──────────────────────────────────────────────────────────
# Flush events generated during seeding so tests start with clean queues.
echo ""
echo "==> Purging SQS queues (clean state for testing)"
FLOCI_URL="${AWS_ENDPOINT_URL:-http://localhost:4569}"
for Q in billing-entitlements-q tenant-entitlements-q catalog-entitlements-q \
          membership-entitlements-q billing-entl-fanout-q audit-entl-fanout-q; do
  aws --endpoint-url "$FLOCI_URL" --region ap-south-1 \
    sqs purge-queue \
    --queue-url "$FLOCI_URL/000000000000/$Q" 2>/dev/null && echo "    Purged: $Q"
done
echo ""
echo "==> Seed complete — all queues clean, ready for testing."
