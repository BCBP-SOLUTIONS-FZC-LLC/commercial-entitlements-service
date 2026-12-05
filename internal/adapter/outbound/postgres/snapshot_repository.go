package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// SnapshotRepository persists and retrieves entitlement snapshots (one row per
// tenant). Upsert is guarded by a version column so stale recomputes cannot
// overwrite a newer snapshot (ENT-INV-1).
type SnapshotRepository struct {
	pool *pgcommon.Pool
}

// NewSnapshotRepository returns a new SnapshotRepository.
func NewSnapshotRepository(pool *pgcommon.Pool) *SnapshotRepository {
	return &SnapshotRepository{pool: pool}
}

var _ port.SnapshotRepository = (*SnapshotRepository)(nil)

// snapshotUpsertSQL / snapshotUpsertArgs are the Upsert statement and its
// arguments, kept separate so the argument encoding can be tested without a
// database (the pool runs the simple protocol in PgBouncer mode, where pgx
// encodes every argument client-side).
const snapshotUpsertSQL = `
			INSERT INTO entitlement_snapshots (
				tenant_id, version, source_record_version, plan, state,
				feature_flags, model_tier, limits, trial_profile, cause, computed_at,
				custom_branding
			) VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,$8::jsonb,$9,$10,$11,$12)
			ON CONFLICT (tenant_id) DO UPDATE
			  SET version               = EXCLUDED.version,
			      source_record_version = EXCLUDED.source_record_version,
			      plan                  = EXCLUDED.plan,
			      state                 = EXCLUDED.state,
			      feature_flags         = EXCLUDED.feature_flags,
			      model_tier            = EXCLUDED.model_tier,
			      limits                = EXCLUDED.limits,
			      trial_profile         = EXCLUDED.trial_profile,
			      cause                 = EXCLUDED.cause,
			      computed_at           = EXCLUDED.computed_at,
			      custom_branding       = EXCLUDED.custom_branding
			WHERE entitlement_snapshots.version < EXCLUDED.version
			  -- Never replace a snapshot computed from a newer Core tenant row
			  -- (I-17 record_version) with one computed from an older read: two
			  -- concurrent recomputes are ordered by version at write time, not
			  -- by when they read I-17 (B-3 lost update).
			  AND entitlement_snapshots.source_record_version <= EXCLUDED.source_record_version`

// snapshotUpsertArgs builds the Upsert arguments in $1..$12 order. The jsonb
// values are passed as string (D-040): in the simple protocol pgx sends a
// []byte as bytea text (\x…), which jsonb rejects (22P02); a string is sent
// as the JSON text, and $6/$8::jsonb make the type explicit in both protocols.
func snapshotUpsertArgs(snap *domain.EntitlementSnapshot) ([]any, error) {
	limitsJSON, err := json.Marshal(snap.Limits)
	if err != nil {
		return nil, fmt.Errorf("marshal limits: %w", err)
	}
	flagsJSON, err := json.Marshal(snap.FeatureFlags)
	if err != nil {
		return nil, fmt.Errorf("marshal feature_flags: %w", err)
	}
	return []any{
		snap.TenantID,
		snap.Version,
		snap.SourceRecordVersion,
		snap.Plan,
		string(snap.State),
		string(flagsJSON),
		snap.ModelTier,
		string(limitsJSON),
		snap.TrialProfile,
		string(snap.Cause),
		snap.ComputedAt,
		snap.CustomBranding,
	}, nil
}

// Upsert inserts or replaces the snapshot for the tenant, only when the
// incoming version is strictly greater than the stored one.
func (r *SnapshotRepository) Upsert(ctx context.Context, snap *domain.EntitlementSnapshot) (bool, error) {
	args, err := snapshotUpsertArgs(snap)
	if err != nil {
		return false, err
	}

	var written bool
	err = withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		tag, execErr := tx.Exec(ctx, snapshotUpsertSQL, args...)
		if execErr != nil {
			return execErr
		}
		written = tag.RowsAffected() > 0
		return nil
	})
	return written, err
}

// GetLatest returns the current snapshot for a tenant.
func (r *SnapshotRepository) GetLatest(ctx context.Context, tenantID uuid.UUID) (*domain.EntitlementSnapshot, error) {
	var snap domain.EntitlementSnapshot
	var limitsRaw, flagsRaw []byte
	var profile, branding *string
	var state, cause string
	var computedAt time.Time

	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT tenant_id, version, source_record_version, plan, state,
			       feature_flags, model_tier, limits, trial_profile, cause, computed_at,
			       custom_branding
			FROM entitlement_snapshots
			WHERE tenant_id = $1`, tenantID).
			Scan(
				&snap.TenantID,
				&snap.Version,
				&snap.SourceRecordVersion,
				&snap.Plan,
				&state,
				&flagsRaw,
				&snap.ModelTier,
				&limitsRaw,
				&profile,
				&cause,
				&computedAt,
				&branding,
			)
	})
	if err != nil {
		if errors.Is(err, pgcommon.ErrNoRows) {
			return nil, domain.ErrSnapshotNotFound
		}
		return nil, wrapConnErr(err)
	}

	snap.State = domain.EntitlementState(state)
	snap.Cause = domain.EffectiveSetCause(cause)
	snap.TrialProfile = profile
	snap.ComputedAt = computedAt
	if branding != nil {
		snap.CustomBranding = *branding
	}

	if err := json.Unmarshal(limitsRaw, &snap.Limits); err != nil {
		return nil, fmt.Errorf("unmarshal limits: %w", err)
	}
	if err := json.Unmarshal(flagsRaw, &snap.FeatureFlags); err != nil {
		return nil, fmt.Errorf("unmarshal feature_flags: %w", err)
	}
	return &snap, nil
}

// Delete removes the tenant's snapshot row. Used when Core no longer knows the
// tenant (offboarded or purged): LLD §7.2 / §15.2. A missing row is not an error.
func (r *SnapshotRepository) Delete(ctx context.Context, tenantID uuid.UUID) error {
	return wrapConnErr(withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM entitlement_snapshots WHERE tenant_id = $1`, tenantID)
		return err
	}))
}

// listTenantIDsByPlanPageSize is the maximum rows returned per
// ListTenantIDsByPlan call. Keeps the activity memory footprint bounded.
// When a plan has more tenants the caller (Temporal workflow) must page by
// passing the last returned ID as afterTenantID on subsequent calls.
// TODO: change the signature to accept (afterTenantID uuid.UUID, limit int)
// once the Temporal activities are updated to loop via continue-as-new paging.
const listTenantIDsByPlanPageSize = 5000

// ListTenantIDsByPlan returns up to listTenantIDsByPlanPageSize tenant IDs
// currently on the given plan, ordered by tenant_id for deterministic paging.
// Used by the Temporal catalog fan-out workflow (ENT-D1).
func (r *SnapshotRepository) ListTenantIDsByPlan(ctx context.Context, planCode string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT tenant_id
			FROM entitlement_snapshots
			WHERE plan = $1
			ORDER BY tenant_id
			LIMIT $2`, planCode, listTenantIDsByPlanPageSize)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, err
}

// ListLimitsAfter returns up to limit snapshots with tenant_id > after, ordered
// by tenant_id, carrying only TenantID, State and Limits. Cross-tenant: it is
// for the reconciler's BYPASSRLS pool (quota-reset ceiling refresh, R-1); on
// the app pool RLS returns only the bound tenant's row.
func (r *SnapshotRepository) ListLimitsAfter(ctx context.Context, after uuid.UUID, limit int) ([]domain.EntitlementSnapshot, error) {
	var out []domain.EntitlementSnapshot
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT tenant_id, state, limits
			FROM entitlement_snapshots
			WHERE tenant_id > $1
			ORDER BY tenant_id
			LIMIT $2`, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var snap domain.EntitlementSnapshot
			var state string
			var limitsRaw []byte
			if err := rows.Scan(&snap.TenantID, &state, &limitsRaw); err != nil {
				return err
			}
			snap.State = domain.EntitlementState(state)
			if err := json.Unmarshal(limitsRaw, &snap.Limits); err != nil {
				return fmt.Errorf("unmarshal limits for %s: %w", snap.TenantID, err)
			}
			out = append(out, snap)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, wrapConnErr(err)
	}
	return out, nil
}

// ListTenantIDsByPlanAfter returns up to limit tenant IDs whose latest snapshot
// is on planCode and whose tenant_id > after, ordered by tenant_id (keyset
// paging). Cross-tenant: for the reconciler's BYPASSRLS pool (catalog-refresh
// job, option A); on the app pool RLS returns only the bound tenant.
func (r *SnapshotRepository) ListTenantIDsByPlanAfter(ctx context.Context, planCode string, after uuid.UUID, limit int) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT tenant_id FROM entitlement_snapshots
			WHERE plan = $1 AND tenant_id > $2
			ORDER BY tenant_id
			LIMIT $3`, planCode, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, wrapConnErr(err)
	}
	return ids, nil
}
