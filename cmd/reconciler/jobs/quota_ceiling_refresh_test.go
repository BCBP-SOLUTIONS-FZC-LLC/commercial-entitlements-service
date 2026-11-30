package jobs

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// ENT-D13b: quota-reset rewrites (SET) every tenant's ENT-D13 ceiling from its
// snapshot with the new month's add-back, replacing last month's value; this
// also renews the 32-day TTL of stable tenants (R-1).

type stubDrawdowns struct {
	port.DrawdownRepository
	covered map[uuid.UUID]int64
}

func (d stubDrawdowns) SumCoveredInWindow(_ context.Context, tenantID uuid.UUID, _ domain.LimitKey, _, _ time.Time) (int64, error) {
	return d.covered[tenantID], nil
}

type stubSnapshotLister struct {
	snaps []domain.EntitlementSnapshot // sorted by TenantID
	calls int
	err   error
}

func (l *stubSnapshotLister) ListLimitsAfter(_ context.Context, after uuid.UUID, limit int) ([]domain.EntitlementSnapshot, error) {
	l.calls++
	if l.err != nil {
		return nil, l.err
	}
	var out []domain.EntitlementSnapshot
	for _, s := range l.snaps {
		if s.TenantID.String() > after.String() {
			out = append(out, s)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

func snapWith(state domain.EntitlementState, llm *int64) domain.EntitlementSnapshot {
	return domain.EntitlementSnapshot{
		TenantID: uuid.New(), State: state,
		Limits: map[domain.LimitKey]domain.LimitValue{domain.LimitKeyLLMTokenQuotaMonthly: {Value: llm}},
	}
}

func sortedSnaps(snaps ...domain.EntitlementSnapshot) []domain.EntitlementSnapshot {
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].TenantID.String() < snaps[j].TenantID.String() })
	return snaps
}

func TestQuotaReset_RewritesCeilings_PagesAndSkipsOffboarded(t *testing.T) {
	v1, v2 := int64(150_000), int64(1_000_000)
	active := snapWith(domain.EntitlementStateActive, &v1)
	trial := snapWith(domain.EntitlementStateTrial, &v2)
	unlimited := snapWith(domain.EntitlementStateActive, nil)
	gone := snapWith(domain.EntitlementStateOffboarded, &v1)
	lister := &stubSnapshotLister{snaps: sortedSnaps(active, trial, unlimited, gone)}
	stale := int64(9_999_999) // last month's V + Sc
	cache := &stubCache{ceilings: map[uuid.UUID]*int64{active.TenantID: &stale}}

	jctx := newJobContext()
	jctx.Cache = cache
	jctx.Snapshots = lister
	jctx.Ceiling = service.CeilingSources{Drawdowns: stubDrawdowns{covered: map[uuid.UUID]int64{trial.TenantID: 50_000}}}
	jctx.BatchLimit = 2 // force paging

	res, err := QuotaReset(context.Background(), jctx)
	require.NoError(t, err)

	assert.Equal(t, v1, *cache.ceilings[active.TenantID], "SET replaces last month's value")
	assert.Equal(t, v2+50_000, *cache.ceilings[trial.TenantID], "V + Sc of the current month")
	assert.Contains(t, cache.ceilings, unlimited.TenantID)
	assert.Nil(t, cache.ceilings[unlimited.TenantID], "unlimited is written (as the sentinel), as recompute does")
	assert.NotContains(t, cache.ceilings, gone.TenantID, "offboarded tenants are skipped")
	assert.GreaterOrEqual(t, lister.calls, 2, "paged")

	// 2 usage-counter keys + 3 ceilings attempted; 1 skipped.
	assert.Equal(t, 5, res.Attempted)
	assert.Equal(t, 5, res.Succeeded)
	assert.Equal(t, 1, res.Skipped)
}

func TestQuotaReset_CeilingWriteFailure_CountedNotFatal(t *testing.T) {
	v := int64(10)
	a, b := snapWith(domain.EntitlementStateActive, &v), snapWith(domain.EntitlementStateActive, &v)
	cache := &stubCache{ceilErrOn: a.TenantID}
	jctx := newJobContext()
	jctx.Cache = cache
	jctx.Snapshots = &stubSnapshotLister{snaps: sortedSnaps(a, b)}

	res, err := QuotaReset(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Failed)
	assert.Contains(t, cache.ceilings, b.TenantID, "continues after a failed write")
}

func TestQuotaReset_ListError_CountedNotFatal(t *testing.T) {
	jctx := newJobContext()
	jctx.Cache = &stubCache{}
	jctx.Snapshots = &stubSnapshotLister{err: errJobStorage}
	res, err := QuotaReset(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Failed)
}
