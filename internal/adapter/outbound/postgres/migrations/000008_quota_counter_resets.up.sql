-- ENT-D13e (UM-OQ-1): conversion counter resets.
--
-- When conversion resets a tenant's token counter (Product's E-7 / P-6
-- decision, FEATURE_CONVERSION_RESET), the counter no longer holds the trial
-- part's tokens, so the ENT-D13a ceiling must stop adding back the drawdowns
-- recorded before the reset. One row per tenant, limit key and calendar month
-- holds the latest reset time; the ceiling then adds back only drawdowns with
-- period_start >= reset_at (domain.CeilingSegment).

CREATE TABLE IF NOT EXISTS quota_counter_resets (
    tenant_id    UUID        NOT NULL,
    limit_key    TEXT        NOT NULL,
    month_start  TIMESTAMPTZ NOT NULL,   -- 00:00 UTC on the 1st of reset_at's month
    reset_at     TIMESTAMPTZ NOT NULL,
    recorded_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (tenant_id, limit_key, month_start),
    CONSTRAINT quota_counter_resets_in_month
        CHECK (reset_at >= month_start AND reset_at < month_start + INTERVAL '1 month')
);

ALTER TABLE quota_counter_resets ENABLE ROW LEVEL SECURITY;
ALTER TABLE quota_counter_resets FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_quota_counter_resets ON quota_counter_resets
    USING (tenant_id = current_setting('app.tenant_id', true)::uuid);

REVOKE ALL ON quota_counter_resets FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE ON quota_counter_resets TO commercial_entitlements_app;
