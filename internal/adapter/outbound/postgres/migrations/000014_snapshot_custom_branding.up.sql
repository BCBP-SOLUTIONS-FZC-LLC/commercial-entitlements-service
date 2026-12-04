-- C-COM-6: ENT-I1 reports the plan's custom_branding (Catalog's branding_level
-- enum, 'none' | 'logo') so Notification can choose tenant or platform
-- branding. NULL = the snapshot predates this column: ENT-I1 answers 'none'
-- (Notification falls back to the platform brand) and the next recompute of
-- the tenant (catalog-refresh, or any other cause) writes the real value.
-- TEXT, not an ENUM: Catalog owns the value set and adds levels there.
-- Grants and RLS are table-level and unchanged.
ALTER TABLE entitlement_snapshots ADD COLUMN IF NOT EXISTS custom_branding TEXT;
