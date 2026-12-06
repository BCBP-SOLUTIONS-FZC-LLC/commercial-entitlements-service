package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// ShortfallRepository persists quota addon shortfall records.
type ShortfallRepository struct {
	pool *pgcommon.Pool
}

// NewShortfallRepository returns a new ShortfallRepository.
func NewShortfallRepository(pool *pgcommon.Pool) *ShortfallRepository {
	return &ShortfallRepository{pool: pool}
}

var _ port.ShortfallRepository = (*ShortfallRepository)(nil)

// Insert creates a new shortfall record.
func (r *ShortfallRepository) Insert(ctx context.Context, s *domain.QuotaAddonShortfall) error {
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		if s.RecordVersion == 0 {
			s.RecordVersion = 1
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO quota_addon_shortfalls
				(id, tenant_id, drawdown_id, limit_key, requested, available,
				 shortfall, status, resolution, disposition_owner, disposition_by,
				 disposition_ref, reason, auto_accepted, escalated, record_version,
				 created_at, updated_at, resolved_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			s.ID, s.TenantID, s.DrawdownID, string(s.LimitKey),
			s.Requested, s.Available, s.Shortfall, string(s.Status),
			enumText(s.Resolution), enumText(s.DispositionOwner), s.DispositionBy,
			s.DispositionRef, s.Reason, s.AutoAccepted, s.Escalated, s.RecordVersion,
			s.CreatedAt, s.UpdatedAt, s.ResolvedAt,
		)
		return err
	})
}

// Update applies an operator's change to a shortfall (ENT-O7). s.RecordVersion
// is the version read; the row must still have it (CONC-1). On success
// s.RecordVersion is the new version.
func (r *ShortfallRepository) Update(ctx context.Context, s *domain.QuotaAddonShortfall) error {
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE quota_addon_shortfalls
			SET status            = $4, resolution = $5, disposition_owner = $6,
			    disposition_by    = $7, disposition_ref = $8, reason = $9,
			    updated_at        = $10, resolved_at = $11,
			    record_version    = record_version + 1
			WHERE id=$1 AND tenant_id=$2 AND record_version=$3`,
			s.ID, s.TenantID, s.RecordVersion,
			string(s.Status), enumText(s.Resolution), enumText(s.DispositionOwner), s.DispositionBy,
			s.DispositionRef, s.Reason, s.UpdatedAt, s.ResolvedAt,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrOptimisticLockConflict
		}
		s.RecordVersion++
		return nil
	})
}

// GetByDrawdownID retrieves the shortfall raised for a specific drawdown.
func (r *ShortfallRepository) GetByDrawdownID(ctx context.Context, drawdownID uuid.UUID) (*domain.QuotaAddonShortfall, error) {
	var s domain.QuotaAddonShortfall
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return scanShortfallRow(tx.QueryRow(ctx, shortfallSelect+` WHERE drawdown_id=$1`, drawdownID), &s)
	})
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// GetByID retrieves a shortfall by primary key.
func (r *ShortfallRepository) GetByID(ctx context.Context, id uuid.UUID) (*domain.QuotaAddonShortfall, error) {
	var s domain.QuotaAddonShortfall
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return scanShortfallRow(tx.QueryRow(ctx, shortfallSelect+` WHERE id=$1`, id), &s)
	})
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// ListByTenant lists shortfalls for a tenant, optionally filtered by status.
func (r *ShortfallRepository) ListByTenant(ctx context.Context, tenantID uuid.UUID, statusFilter []domain.ShortfallStatus) ([]domain.QuotaAddonShortfall, error) {
	var sb strings.Builder
	args := []interface{}{tenantID}
	sb.WriteString(shortfallSelect + ` WHERE tenant_id=$1`)
	if len(statusFilter) > 0 {
		placeholders := make([]string, len(statusFilter))
		for i, sf := range statusFilter {
			args = append(args, string(sf))
			placeholders[i] = fmt.Sprintf("$%d", len(args))
		}
		sb.WriteString(` AND status IN (`)
		sb.WriteString(strings.Join(placeholders, ","))
		sb.WriteString(`)`)
	}
	sb.WriteString(` ORDER BY created_at DESC`)
	return r.list(ctx, sb.String(), args...)
}

// ListAllTenants lists shortfalls across tenants, newest first (ENT-O6),
// through list_shortfalls_all_tenants (migration 000011): a SECURITY DEFINER
// function owned by the migration role, the app role's only cross-tenant
// read. f.Limit is clamped to 1..200 by the function.
func (r *ShortfallRepository) ListAllTenants(ctx context.Context, f port.ShortfallListFilter) ([]domain.QuotaAddonShortfall, error) {
	var statuses []string
	for _, st := range f.Statuses {
		statuses = append(statuses, string(st))
	}
	return r.list(ctx, shortfallColumns+` FROM list_shortfalls_all_tenants($1, $2, $3, $4)`,
		statuses, f.BeforeAt, f.BeforeID, f.Limit)
}

func (r *ShortfallRepository) list(ctx context.Context, query string, args ...any) ([]domain.QuotaAddonShortfall, error) {
	var out []domain.QuotaAddonShortfall
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s domain.QuotaAddonShortfall
			if err := scanShortfallRow(rows, &s); err != nil {
				return err
			}
			out = append(out, s)
		}
		return rows.Err()
	})
	return out, err
}

// CountRecentForTenant returns the tenant's shortfalls of any status
// (auto-accepted included) whose drawdown period_start is in [from, to):
// the QAS-7 repeat count by quota period (ENT-D12).
func (r *ShortfallRepository) CountRecentForTenant(ctx context.Context, tenantID uuid.UUID, from, to time.Time) (int, error) {
	var count int
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM quota_addon_shortfalls s
			JOIN quota_addon_drawdown_requests d ON d.id = s.drawdown_id AND d.tenant_id = s.tenant_id
			WHERE s.tenant_id=$1
			  AND d.period_start >= $2 AND d.period_start < $3`,
			tenantID, from.UTC(), to.UTC()).Scan(&count)
	})
	return count, err
}

const shortfallColumns = `
	SELECT id, tenant_id, drawdown_id, limit_key, requested, available,
	       shortfall, status, resolution, disposition_owner, disposition_by,
	       disposition_ref, reason, auto_accepted, escalated, record_version,
	       created_at, updated_at, resolved_at`

const shortfallSelect = shortfallColumns + ` FROM quota_addon_shortfalls`

type shortfallScanner interface {
	Scan(dest ...any) error
}

func scanShortfallRow(row shortfallScanner, s *domain.QuotaAddonShortfall) error {
	var lk, status string
	var resolution, owner *string
	err := row.Scan(
		&s.ID, &s.TenantID, &s.DrawdownID, &lk,
		&s.Requested, &s.Available, &s.Shortfall, &status,
		&resolution, &owner, &s.DispositionBy,
		&s.DispositionRef, &s.Reason, &s.AutoAccepted, &s.Escalated, &s.RecordVersion,
		&s.CreatedAt, &s.UpdatedAt, &s.ResolvedAt,
	)
	if err != nil {
		if errors.Is(err, pgcommon.ErrNoRows) {
			return domain.ErrShortfallNotFound
		}
		return err
	}
	s.LimitKey = domain.LimitKey(lk)
	s.Status = domain.ShortfallStatus(status)
	if resolution != nil {
		v := domain.ShortfallResolution(*resolution)
		s.Resolution = &v
	}
	if owner != nil {
		v := domain.ShortfallDispositionOwner(*owner)
		s.DispositionOwner = &v
	}
	return nil
}

// enumText passes an optional enum value as text (NULL when nil).
func enumText[T ~string](v *T) *string {
	if v == nil {
		return nil
	}
	t := string(*v)
	return &t
}

// BacklogStats counts unresolved shortfalls across all tenants for the
// shortfall-report gauges (ENT-D11). System pool (BYPASSRLS) only: on the app
// pool RLS would filter it to the bound tenant. Shortfalls auto-accepted
// within tolerance (QAS-5) do not count towards the tenants of the period,
// so tolerated shortfalls never raise CommercialEntitlementsAddonShortfall.
// The partial index idx_shortfalls_open covers the unresolved rows.
func (r *ShortfallRepository) BacklogStats(ctx context.Context, overdueBefore, periodStart time.Time) (domain.ShortfallStats, error) {
	var st domain.ShortfallStats
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT
				count(*) FILTER (WHERE status = 'open'),
				count(*) FILTER (WHERE status = 'under_review'),
				count(*) FILTER (WHERE status <> 'resolved' AND escalated),
				count(*) FILTER (WHERE status <> 'resolved' AND created_at < $1),
				(SELECT count(DISTINCT tenant_id) FROM quota_addon_shortfalls WHERE created_at >= $2 AND NOT auto_accepted)
			FROM quota_addon_shortfalls
			WHERE status <> 'resolved'`, overdueBefore, periodStart).
			Scan(&st.Open, &st.UnderReview, &st.EscalatedUnresolved, &st.Overdue, &st.TenantsCurrentPeriod)
	})
	if err != nil {
		return domain.ShortfallStats{}, wrapConnErr(err)
	}
	return st, nil
}
