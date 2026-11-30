-- Lossy: the request rows and the per-pack link are dropped. Ledger rows of a
-- request that drew several packs share one request_id; keep it on the first
-- (seq 1) and clear it on the others, or the old unique index cannot be
-- recreated.
DROP INDEX IF EXISTS idx_quota_addon_drawdowns_request;

UPDATE quota_addon_drawdowns
SET request_id = NULL
WHERE drawdown_request_id IS NOT NULL AND seq IS DISTINCT FROM 1;

ALTER TABLE quota_addon_drawdowns
    DROP CONSTRAINT IF EXISTS quota_drawdowns_request_required,
    DROP COLUMN IF EXISTS seq,
    DROP COLUMN IF EXISTS drawdown_request_id;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_quota_drawdowns_request
    ON quota_addon_drawdowns (tenant_id, request_id)
    WHERE request_id IS NOT NULL;

DROP TABLE IF EXISTS quota_addon_drawdown_requests;
