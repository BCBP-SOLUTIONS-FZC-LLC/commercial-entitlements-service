-- 000012: grants the server's app role (commercial_entitlements_app) was
-- missing. Both paths failed with "permission denied" in a deployed
-- environment; the integration tests hid it with a blanket GRANT on every
-- table, now removed.
--
-- 1. pending_audit_entries: cmd/server runs platform-audit's AL-5 runner on
--    the app pool. It claims, retries and deletes delivered rows, and
--    NewRunner refuses to start unless the role holds SELECT, INSERT, UPDATE
--    and DELETE (CheckCrossTenantAccess, condition 1). 000004 granted only
--    SELECT, INSERT. The table has no RLS (global infrastructure).
-- 2. entitlement_snapshots: the membership consumer calls ForgetTenant for a
--    tenant Core no longer knows (I-17 TENANT_NOT_FOUND), which deletes its
--    snapshot in the inbox transaction (F1). 000004 granted no DELETE. RLS
--    still confines the delete to the bound tenant.
-- 3. outbox_events / outbox_dead_letters: cmd/server runs platform-events'
--    outbox runner on the app pool. A record that reaches MaxAttempts is
--    inserted into outbox_dead_letters and deleted from outbox_events in one
--    transaction (MarkFailed). Without these grants that transaction failed,
--    the record was never dead-lettered and was retried forever, invisible to
--    the DLQ alerts. Neither table has RLS (global infrastructure).
GRANT UPDATE, DELETE ON pending_audit_entries  TO commercial_entitlements_app;
GRANT DELETE         ON entitlement_snapshots  TO commercial_entitlements_app;
GRANT DELETE         ON outbox_events          TO commercial_entitlements_app;
GRANT SELECT, INSERT, UPDATE ON outbox_dead_letters TO commercial_entitlements_app;
