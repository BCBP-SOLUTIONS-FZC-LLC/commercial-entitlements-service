-- Reverse migration 000012: revoke the snapshot DELETE grant (restores the pre-012 state).
REVOKE DELETE ON entitlement_snapshots FROM commercial_entitlements_app;
