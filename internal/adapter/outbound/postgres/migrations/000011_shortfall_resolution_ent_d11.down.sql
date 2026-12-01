-- Lossy: resolution, owner, escalation and record_version are dropped; a
-- resolved shortfall becomes approved (auto_accepted when it was).
DROP FUNCTION IF EXISTS list_shortfalls_all_tenants(TEXT[], TIMESTAMPTZ, UUID, INT);
DROP INDEX IF EXISTS idx_shortfalls_status_created;

ALTER TABLE quota_addon_shortfalls
    DROP CONSTRAINT IF EXISTS shortfall_linked_resolution_ref,
    DROP CONSTRAINT IF EXISTS shortfall_resolved_complete;

CREATE TYPE shortfall_disposition AS ENUM ('approve', 'reject');
ALTER TABLE quota_addon_shortfalls ADD COLUMN disposition shortfall_disposition;
UPDATE quota_addon_shortfalls SET disposition = 'approve' WHERE status = 'resolved';

ALTER TABLE quota_addon_shortfalls ALTER COLUMN status DROP DEFAULT;
ALTER TYPE shortfall_status RENAME TO shortfall_status_v2;
CREATE TYPE shortfall_status AS ENUM (
    'pending', 'auto_accepted', 'pending_approval', 'approved', 'rejected', 'expired'
);
ALTER TABLE quota_addon_shortfalls
    ALTER COLUMN status TYPE shortfall_status
    USING (CASE
               WHEN status::text = 'resolved' AND auto_accepted THEN 'auto_accepted'
               WHEN status::text = 'resolved' THEN 'approved'
               ELSE 'pending_approval'
           END)::shortfall_status;
ALTER TABLE quota_addon_shortfalls ALTER COLUMN status SET DEFAULT 'pending';
DROP TYPE shortfall_status_v2;

ALTER TABLE quota_addon_shortfalls RENAME COLUMN reason TO disposition_note;
ALTER TABLE quota_addon_shortfalls
    DROP COLUMN record_version,
    DROP COLUMN escalated,
    DROP COLUMN auto_accepted,
    DROP COLUMN disposition_owner,
    DROP COLUMN resolution;

DROP TYPE shortfall_disposition_owner;
DROP TYPE shortfall_resolution;
