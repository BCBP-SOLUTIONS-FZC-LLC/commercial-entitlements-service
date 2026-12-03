-- Reverse 000012: back to the grants of 000004.
REVOKE UPDATE, DELETE ON pending_audit_entries FROM commercial_entitlements_app;
REVOKE DELETE         ON entitlement_snapshots FROM commercial_entitlements_app;
REVOKE DELETE         ON outbox_events         FROM commercial_entitlements_app;
REVOKE SELECT, INSERT, UPDATE ON outbox_dead_letters FROM commercial_entitlements_app;
