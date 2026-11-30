-- Grant DELETE on entitlement_snapshots to the app role (D-043).
-- 000004 mirrored 000001's grant block, which gave the snapshot table only
-- SELECT, INSERT, UPDATE. F1 (gone-tenant cleanup) later added
-- EffectiveSetService.ForgetTenant, which the server's tenant and membership
-- consumers run on the app pool: DELETE FROM entitlement_snapshots failed with
-- 42501, so TenantOffboarded / TenantMembershipsPurged for a tenant Core no
-- longer knows were retried and dead-lettered. The existing policy
-- tenant_isolation_snapshots (000001, no FOR clause = all commands) already
-- covers DELETE, so no new policy is needed.
GRANT DELETE ON entitlement_snapshots TO commercial_entitlements_app;
