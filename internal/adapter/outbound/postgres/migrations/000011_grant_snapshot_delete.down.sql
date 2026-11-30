-- Reverse migration 000009: revoke the snapshot DELETE grant (restores pre-009 state).
REVOKE DELETE ON entitlement_snapshots FROM commercial_entitlements_app;
