-- ENT-I3 drawdowns: one request header plus one ledger row per pack drawn.
--
-- quota_addon_drawdowns was designed as the per-pack ledger (addon_id NOT NULL
-- REFERENCES quota_addons, tokens_consumed > 0), but ENT-I3 wrote one row per
-- request with no pack, so every drawdown failed (FK on addon_id; CHECK on
-- tokens_consumed for a shortfall-only request). A request may draw from
-- several packs, or from none (all shortfall), and must stay idempotent on
-- its request_id (ENT-INV-3), so the request becomes its own row:
--   quota_addon_drawdown_requests: one row per ENT-I3 request; the
--     idempotency anchor (unique request_id per tenant) and what shortfalls
--     reference.
--   quota_addon_drawdowns: one row per pack drawn, linked to its request.
-- Usage & Metering sends several requests per tenant and period (UM-OQ-2).

CREATE TABLE IF NOT EXISTS quota_addon_drawdown_requests (
    id                UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         UUID        NOT NULL,
    limit_key         TEXT        NOT NULL,
    period_start      TIMESTAMPTZ NOT NULL,
    request_id        UUID,                       -- idempotency key (optional)
    tokens_requested  BIGINT      NOT NULL,
    tokens_covered    BIGINT      NOT NULL,       -- drawn from packs
    shortfall_tokens  BIGINT      NOT NULL,       -- not covered (ENT-D9)
    recorded_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT quota_drawdown_requests_tokens_positive CHECK (tokens_requested > 0),
    CONSTRAINT quota_drawdown_requests_split
        CHECK (tokens_covered >= 0 AND shortfall_tokens >= 0
               AND tokens_covered + shortfall_tokens = tokens_requested)
);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_quota_drawdown_requests_request
    ON quota_addon_drawdown_requests (tenant_id, request_id)
    WHERE request_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_quota_drawdown_requests_tenant_key
    ON quota_addon_drawdown_requests (tenant_id, limit_key, recorded_at DESC);

ALTER TABLE quota_addon_drawdown_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE quota_addon_drawdown_requests FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_quota_addon_drawdown_requests ON quota_addon_drawdown_requests
    USING (tenant_id = current_setting('app.tenant_id', true)::uuid);

REVOKE ALL ON quota_addon_drawdown_requests FROM PUBLIC;
-- Append-only financial record: no UPDATE or DELETE for the app role.
GRANT SELECT, INSERT ON quota_addon_drawdown_requests TO commercial_entitlements_app;

-- Per-pack ledger rows point at their request. The request_id uniqueness
-- moves to the request table: several pack rows share one request_id.
-- seq keeps the FIFO order the packs were drawn in (1, 2, …); NULL on rows
-- written before this migration.
ALTER TABLE quota_addon_drawdowns
    ADD COLUMN IF NOT EXISTS drawdown_request_id UUID
        REFERENCES quota_addon_drawdown_requests(id) ON DELETE RESTRICT,
    ADD COLUMN IF NOT EXISTS seq SMALLINT;

-- Every new ledger row belongs to a request; NOT VALID skips any older rows.
ALTER TABLE quota_addon_drawdowns
    DROP CONSTRAINT IF EXISTS quota_drawdowns_request_required;
ALTER TABLE quota_addon_drawdowns
    ADD CONSTRAINT quota_drawdowns_request_required
        CHECK (drawdown_request_id IS NOT NULL AND seq IS NOT NULL) NOT VALID;

DROP INDEX IF EXISTS uniq_quota_drawdowns_request;

CREATE INDEX IF NOT EXISTS idx_quota_addon_drawdowns_request
    ON quota_addon_drawdowns (drawdown_request_id);
