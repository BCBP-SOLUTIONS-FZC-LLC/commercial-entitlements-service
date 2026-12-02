-- ENT-D11 shortfall dispositions (LLD §4.x quota_addon_shortfalls, ENT-O6,
-- ENT-O7; Commercial HLD §11.4; Usage & Metering S-1..S-5, 1 Dec 2026).
--
-- 000001 built an approve/reject model: statuses pending | auto_accepted |
-- pending_approval | approved | rejected | expired and a disposition column.
-- ENT-D11 needs the outcome and who owns it, so a metering correction can be
-- told from an accepted loss:
--   status            open | under_review | resolved
--   resolution        accepted_loss | entitlement_correction |
--                     metering_correction | billing_escalation (when resolved)
--   disposition_owner commercial | entitlements | usage_metering (derived)
--   auto_accepted     resolved at ENT-I3 within tolerance (QAS-5)
--   escalated         high value or repeated (QAS-7); never auto-accepted
--   reason            the operator's reason (was disposition_note)
--   record_version    optimistic lock for ENT-O7's If-Match (CONC-1)
-- Nothing is deployed, so the row mapping below only has to be total.

-- The cross-tenant function below runs as its owner, the role running this
-- migration. Only a BYPASSRLS (or superuser) owner reads across tenants: any
-- other owner is bound by FORCE RLS and ENT-O6 would quietly list nothing.
-- MIGRATION_DATABASE_URL must be the migrator (BYPASSRLS), never the app role.
DO $$
BEGIN
    IF NOT (SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user) THEN
        RAISE EXCEPTION '000011 must run as a BYPASSRLS role (MIGRATION_DATABASE_URL = the migrator), not %', current_user;
    END IF;
END $$;

CREATE TYPE shortfall_resolution AS ENUM (
    'accepted_loss', 'entitlement_correction', 'metering_correction', 'billing_escalation'
);
CREATE TYPE shortfall_disposition_owner AS ENUM (
    'commercial', 'entitlements', 'usage_metering'
);

ALTER TABLE quota_addon_shortfalls
    ADD COLUMN resolution        shortfall_resolution,
    ADD COLUMN disposition_owner shortfall_disposition_owner,
    ADD COLUMN auto_accepted     BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN escalated         BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN record_version    BIGINT  NOT NULL DEFAULT 1;

ALTER TABLE quota_addon_shortfalls RENAME COLUMN disposition_note TO reason;

-- Old outcomes: an auto-acceptance was an accepted loss; an operator's
-- approve or reject, or an expiry, carried no owner, so they map to the
-- Commercial-owned accepted loss.
UPDATE quota_addon_shortfalls
SET resolution        = 'accepted_loss',
    disposition_owner = 'commercial',
    auto_accepted     = (status = 'auto_accepted'),
    resolved_at       = COALESCE(resolved_at, updated_at)
WHERE status IN ('auto_accepted', 'approved', 'rejected', 'expired');

ALTER TABLE quota_addon_shortfalls ALTER COLUMN status DROP DEFAULT;
ALTER TYPE shortfall_status RENAME TO shortfall_status_v1;
CREATE TYPE shortfall_status AS ENUM ('open', 'under_review', 'resolved');
ALTER TABLE quota_addon_shortfalls
    ALTER COLUMN status TYPE shortfall_status
    USING (CASE status::text
               WHEN 'auto_accepted' THEN 'resolved'
               WHEN 'approved'      THEN 'resolved'
               WHEN 'rejected'      THEN 'resolved'
               WHEN 'expired'       THEN 'resolved'
               ELSE 'open'
           END)::shortfall_status;
ALTER TABLE quota_addon_shortfalls ALTER COLUMN status SET DEFAULT 'open';
DROP TYPE shortfall_status_v1;

ALTER TABLE quota_addon_shortfalls DROP COLUMN disposition;
DROP TYPE shortfall_disposition;

-- QAS-3/QAS-6: a resolved shortfall has a resolution, an owner and a time;
-- an unresolved one has none. Linked resolutions carry their reference.
ALTER TABLE quota_addon_shortfalls
    ADD CONSTRAINT shortfall_resolved_complete CHECK (
        (status = 'resolved') = (resolution IS NOT NULL AND disposition_owner IS NOT NULL AND resolved_at IS NOT NULL)
    ),
    ADD CONSTRAINT shortfall_linked_resolution_ref CHECK (
        resolution IS NULL OR resolution = 'accepted_loss'
        OR (disposition_ref IS NOT NULL AND disposition_ref <> '')
    );

-- ENT-O6 across tenants lists unresolved shortfalls newest first.
CREATE INDEX IF NOT EXISTS idx_shortfalls_status_created
    ON quota_addon_shortfalls (status, created_at DESC, id DESC);

-- ENT-O6 across tenants (HLD §11.4). The server runs as the app role
-- (NOBYPASSRLS), and RLS admits only the bound tenant's rows. This function is
-- the one cross-tenant read it may make: SECURITY DEFINER runs it as its
-- owner, the migration role (BYPASSRLS), it reads only this table, takes no
-- SQL, and returns at most 200 rows per page. Keyset pagination on
-- (created_at, id), newest first.
CREATE FUNCTION list_shortfalls_all_tenants(
    p_statuses   TEXT[],
    p_before_at  TIMESTAMPTZ,
    p_before_id  UUID,
    p_limit      INT
)
RETURNS TABLE (
    id                UUID,
    tenant_id         UUID,
    drawdown_id       UUID,
    limit_key         TEXT,
    requested         BIGINT,
    available         BIGINT,
    shortfall         BIGINT,
    status            public.shortfall_status,
    resolution        public.shortfall_resolution,
    disposition_owner public.shortfall_disposition_owner,
    disposition_by    UUID,
    disposition_ref   TEXT,
    reason            TEXT,
    auto_accepted     BOOLEAN,
    escalated         BOOLEAN,
    record_version    BIGINT,
    created_at        TIMESTAMPTZ,
    updated_at        TIMESTAMPTZ,
    resolved_at       TIMESTAMPTZ
)
LANGUAGE sql STABLE SECURITY DEFINER
-- Everything below is schema-qualified; pg_temp last so no temporary object
-- can shadow one.
SET search_path = pg_catalog, pg_temp
AS $$
    -- An explicit column list: a column added to the table later is not
    -- exposed across tenants without changing this function.
    SELECT s.id, s.tenant_id, s.drawdown_id, s.limit_key, s.requested, s.available,
           s.shortfall, s.status, s.resolution, s.disposition_owner, s.disposition_by,
           s.disposition_ref, s.reason, s.auto_accepted, s.escalated, s.record_version,
           s.created_at, s.updated_at, s.resolved_at
    FROM public.quota_addon_shortfalls s
    WHERE (p_statuses IS NULL OR s.status::text = ANY (p_statuses))
      AND (p_before_at IS NULL OR (s.created_at, s.id) < (p_before_at, p_before_id))
    ORDER BY s.created_at DESC, s.id DESC
    LIMIT LEAST(GREATEST(COALESCE(p_limit, 50), 1), 200)
$$;

REVOKE ALL ON FUNCTION list_shortfalls_all_tenants(TEXT[], TIMESTAMPTZ, UUID, INT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION list_shortfalls_all_tenants(TEXT[], TIMESTAMPTZ, UUID, INT) TO commercial_entitlements_app;
