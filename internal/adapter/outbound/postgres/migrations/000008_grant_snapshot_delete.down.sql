-- Reverse migration 000008: revoke the snapshot DELETE grant (restores pre-008 state).
REVOKE DELETE ON entitlement_snapshots FROM commercial_entitlements_app;
