DROP INDEX IF EXISTS idx_quota_addons_expiry_deferred;

ALTER TABLE quota_addons
    DROP CONSTRAINT IF EXISTS quota_addons_expiry_attempts_nonnegative;

ALTER TABLE quota_addons
    DROP COLUMN IF EXISTS expiry_attempts,
    DROP COLUMN IF EXISTS expiry_deferred_since;
