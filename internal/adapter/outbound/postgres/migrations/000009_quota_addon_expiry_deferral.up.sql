-- ENT-D8 / UM-OQ-5: deferred add-on pack expiry. A due pack stays active until
-- Usage & Metering has settled its consumption (UM-I2); each failed attempt is
-- recorded here so the deferral can be measured and alerted on.
--   expiry_deferred_since: first failed settlement for the current due date
--                          (NULL when the pack is not deferred).
--   expiry_attempts:       failed settlements since then.
-- Both are cleared when the pack is finally expired. Existing grants on
-- quota_addons are table-level, so no GRANT is needed.

-- The CHECK is declared with the column, so it is validated in the same
-- rewrite instead of a second scan under ACCESS EXCLUSIVE.
ALTER TABLE quota_addons
    ADD COLUMN IF NOT EXISTS expiry_deferred_since TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS expiry_attempts INTEGER NOT NULL DEFAULT 0
        CONSTRAINT quota_addons_expiry_attempts_nonnegative CHECK (expiry_attempts >= 0);

-- Deferred-expiry gauges (packs deferred, oldest deferral) scan only these rows.
CREATE INDEX IF NOT EXISTS idx_quota_addons_expiry_deferred
    ON quota_addons (expiry_deferred_since)
    WHERE expiry_deferred_since IS NOT NULL;
