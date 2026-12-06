package unit_test

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// ENT-D13a–e (UM-OQ-1): Entitlements is the only writer of the Gateway token
// ceiling, published as V + Sc; unlimited is a sentinel, never a deleted key;
// a conversion reset restarts the add-back window.

type fakeCounterResetRepo struct {
	mu     sync.Mutex
	resets map[string]time.Time
	err    error
}

func newCounterResetRepo() *fakeCounterResetRepo {
	return &fakeCounterResetRepo{resets: map[string]time.Time{}}
}

func resetKey(t uuid.UUID, k domain.LimitKey, month time.Time) string {
	return t.String() + ":" + string(k) + ":" + month.Format("2006-01")
}

func (r *fakeCounterResetRepo) Record(_ context.Context, tenantID uuid.UUID, k domain.LimitKey, at time.Time) error {
	if r.err != nil {
		return r.err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := resetKey(tenantID, k, domain.MonthStart(at))
	if prev, ok := r.resets[key]; !ok || at.After(prev) {
		r.resets[key] = at.UTC()
	}
	return nil
}

func (r *fakeCounterResetRepo) GetForMonth(_ context.Context, tenantID uuid.UUID, k domain.LimitKey, month time.Time) (*time.Time, error) {
	if r.err != nil {
		return nil, r.err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if at, ok := r.resets[resetKey(tenantID, k, month)]; ok {
		return &at, nil
	}
	return nil, nil
}

var _ port.CounterResetRepository = (*fakeCounterResetRepo)(nil)

var ceilingNow = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

func addDrawdown(t *testing.T, repo *fakeDrawdownRepo, tenantID uuid.UUID, covered int64, periodStart time.Time) {
	t.Helper()
	require.NoError(t, repo.Insert(context.Background(), &domain.QuotaAddonDrawdown{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: covered,
		PeriodStart: periodStart, RecordedAt: ceilingNow,
	}))
}

func ceilingSvc(cache *fakeCache, snaps *fakeSnapshotRepo, draws *fakeDrawdownRepo, resets *fakeCounterResetRepo, catalog *fakeCatalogSvc) *service.EffectiveSetService {
	if catalog == nil {
		catalog = &fakeCatalogSvc{}
	}
	src := service.CeilingSources{Drawdowns: draws}
	if resets != nil {
		src.Resets = resets
	}
	return newEffectSvc(snaps, newOverrideRepo(), newAddonRepo(), newTrialRepo(), catalog, &fakeIAMClient{}, cache, newTxRunner()).
		WithLogger(port.NopLogger{}).
		WithCeilingSources(src).
		WithClock(func() time.Time { return ceilingNow })
}

func ceilingOf(cache *fakeCache, tenantID uuid.UUID) (*int64, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	v, ok := cache.ceilings[tenantID.String()+":"+string(domain.LimitKeyLLMTokenQuotaMonthly)]
	return v, ok
}

// ENT-D13a: V + covered drawdowns of the open month; last month's close
// drawdown (closing month's period_start) is not added back.
func TestCeiling_IsVPlusCoveredDrawdownsThisMonth(t *testing.T) {
	tenantID := uuid.New()
	cache, draws := newFakeCache(), newDrawdownRepo()
	addDrawdown(t, draws, tenantID, 400_000, domain.MonthStart(ceilingNow))                   // mid-month settlement
	addDrawdown(t, draws, tenantID, 250_000, domain.MonthStart(ceilingNow).AddDate(0, -1, 0)) // last month's close
	svc := ceilingSvc(cache, newSnapshotRepo(), draws, nil, nil)

	_, err := svc.Recompute(context.Background(), tenantID, domain.CauseAddonChange)
	require.NoError(t, err)

	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok)
	require.NotNil(t, v)
	assert.Equal(t, int64(1_000_000+400_000), *v)
}

// ENT-D13c: an unlimited quota is written (as nil → the sentinel), never deleted.
func TestCeiling_UnlimitedIsWrittenNotDeleted(t *testing.T) {
	tenantID := uuid.New()
	plan := samplePlan("enterprise")
	plan.LLMTokenQuotaMonthly = nil
	catalog := &fakeCatalogSvc{getPlanFn: func(context.Context, string) (*domain.Plan, error) { return plan, nil }}
	cache := newFakeCache()
	svc := ceilingSvc(cache, newSnapshotRepo(), newDrawdownRepo(), nil, catalog)

	_, err := svc.Recompute(context.Background(), tenantID, domain.CausePlanChange)
	require.NoError(t, err)

	v, ok := ceilingOf(cache, tenantID)
	assert.True(t, ok, "the key is written for an unlimited tenant")
	assert.Nil(t, v, "nil ceiling = unlimited sentinel")
	assert.Zero(t, cache.ceilingDeletes)
}

// ENT-D13a: when Sc cannot be read the ceiling is not written with V alone.
func TestCeiling_SumErrorSkipsWrite(t *testing.T) {
	tenantID := uuid.New()
	cache, draws := newFakeCache(), newDrawdownRepo()
	draws.sumErr = errors.New("db down")
	svc := ceilingSvc(cache, newSnapshotRepo(), draws, nil, nil)

	_, err := svc.Recompute(context.Background(), tenantID, domain.CausePlanChange)
	require.NoError(t, err, "the recompute itself succeeds")
	_, ok := ceilingOf(cache, tenantID)
	assert.False(t, ok, "no under-serving ceiling is published")
}

// F1: a gone tenant's ceiling is the only one ever deleted.
func TestCeiling_ForgetTenantDeletesKey(t *testing.T) {
	tenantID := uuid.New()
	cache := newFakeCache()
	svc := ceilingSvc(cache, newSnapshotRepo(), newDrawdownRepo(), nil, nil)
	_, err := svc.Recompute(context.Background(), tenantID, domain.CausePlanChange)
	require.NoError(t, err)

	require.NoError(t, svc.ForgetTenant(context.Background(), tenantID))
	_, ok := ceilingOf(cache, tenantID)
	assert.False(t, ok)
	assert.Equal(t, 1, cache.ceilingDeletes)
}

// ENT-D13e: the reset deletes this month's counter, records the reset and
// rewrites the ceiling without the trial part's drawdowns.
func TestCeiling_ConversionResetRestartsAddBack(t *testing.T) {
	tenantID := uuid.New()
	cache, draws, resets, snaps := newFakeCache(), newDrawdownRepo(), newCounterResetRepo(), newSnapshotRepo()
	convertedAt := ceilingNow.Add(-48 * time.Hour)
	addDrawdown(t, draws, tenantID, 300_000, domain.MonthStart(ceilingNow)) // trial part, before the reset
	svc := ceilingSvc(cache, snaps, draws, resets, nil)
	_, err := svc.Recompute(context.Background(), tenantID, domain.CausePlanChange)
	require.NoError(t, err)
	v, _ := ceilingOf(cache, tenantID)
	require.Equal(t, int64(1_300_000), *v, "before the reset the drawdown is added back")

	require.NoError(t, svc.ResetConversionCounter(context.Background(), tenantID, convertedAt))

	assert.Equal(t, []string{tenantID.String() + ":" + string(domain.LimitKeyLLMTokenQuotaMonthly) + ":2026-11"}, cache.counterDeletes)
	v, _ = ceilingOf(cache, tenantID)
	assert.Equal(t, int64(1_000_000), *v, "trial-part drawdowns are no longer in the counter")

	// A paid-part settlement after the reset (period_start = conversion moment) is added back.
	addDrawdown(t, draws, tenantID, 50_000, convertedAt)
	val, ok, err := service.ComputeTokenCeiling(context.Background(),
		service.CeilingSources{Drawdowns: draws, Resets: resets}, tenantID,
		map[domain.LimitKey]domain.LimitValue{domain.LimitKeyLLMTokenQuotaMonthly: {Value: i64ptr(1_000_000)}}, ceilingNow)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, int64(1_050_000), *val)
}

// ENT-D13e: a reset for an earlier month is recorded but touches nothing live.
func TestCeiling_ConversionResetEarlierMonthLeavesCounter(t *testing.T) {
	tenantID := uuid.New()
	cache, resets := newFakeCache(), newCounterResetRepo()
	svc := ceilingSvc(cache, newSnapshotRepo(), newDrawdownRepo(), resets, nil)

	require.NoError(t, svc.ResetConversionCounter(context.Background(), tenantID, ceilingNow.AddDate(0, -1, 0)))
	assert.Empty(t, cache.counterDeletes)
	assert.Len(t, resets.resets, 1)
}

func TestCeiling_ConversionResetNeedsRepository(t *testing.T) {
	svc := ceilingSvc(newFakeCache(), newSnapshotRepo(), newDrawdownRepo(), nil, nil)
	assert.Error(t, svc.ResetConversionCounter(context.Background(), uuid.New(), ceilingNow))
}

// ENT-D13e: a failed reset record fails the event before Valkey is touched.
func TestCeiling_ConversionResetRecordErrorTouchesNothing(t *testing.T) {
	cache, resets := newFakeCache(), newCounterResetRepo()
	resets.err = errors.New("db down")
	svc := ceilingSvc(cache, newSnapshotRepo(), newDrawdownRepo(), resets, nil)

	assert.Error(t, svc.ResetConversionCounter(context.Background(), uuid.New(), ceilingNow))
	assert.Empty(t, cache.counterDeletes)
}

// ENT-D13e: with no snapshot yet the counter is deleted and no ceiling is
// written; the recompute that follows conversion writes it.
func TestCeiling_ConversionResetNoSnapshotDeletesCounterOnly(t *testing.T) {
	tenantID := uuid.New()
	cache := newFakeCache()
	svc := ceilingSvc(cache, newSnapshotRepo(), newDrawdownRepo(), newCounterResetRepo(), nil)

	require.NoError(t, svc.ResetConversionCounter(context.Background(), tenantID, ceilingNow))
	assert.Len(t, cache.counterDeletes, 1)
	_, written := ceilingOf(cache, tenantID)
	assert.False(t, written)
}

// ENT-D13e: a snapshot read error fails the event before the counter is
// deleted, so the redelivery never deletes it twice.
func TestCeiling_ConversionResetSnapshotErrorKeepsCounter(t *testing.T) {
	cache, snaps := newFakeCache(), newSnapshotRepo()
	snaps.getErr = errors.New("db down")
	svc := ceilingSvc(cache, snaps, newDrawdownRepo(), newCounterResetRepo(), nil)

	assert.Error(t, svc.ResetConversionCounter(context.Background(), uuid.New(), ceilingNow))
	assert.Empty(t, cache.counterDeletes)
}

// ENT-D13e: a failed counter delete fails the event and leaves the ceiling
// as it was (it must not drop the trial part while the counter still has it).
func TestCeiling_ConversionResetDeleteErrorKeepsCeiling(t *testing.T) {
	tenantID := uuid.New()
	cache, draws := newFakeCache(), newDrawdownRepo()
	addDrawdown(t, draws, tenantID, 300_000, domain.MonthStart(ceilingNow))
	svc := ceilingSvc(cache, newSnapshotRepo(), draws, newCounterResetRepo(), nil)
	_, err := svc.Recompute(context.Background(), tenantID, domain.CausePlanChange)
	require.NoError(t, err)

	cache.deleteCountErr = errors.New("valkey down")
	assert.Error(t, svc.ResetConversionCounter(context.Background(), tenantID, ceilingNow.Add(-time.Hour)))
	v, _ := ceilingOf(cache, tenantID)
	assert.Equal(t, int64(1_300_000), *v)
}

func TestCeilingSegment(t *testing.T) {
	from, to := domain.CeilingSegment(ceilingNow, nil)
	assert.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), from)
	assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), to)

	r := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	from, _ = domain.CeilingSegment(ceilingNow, &r)
	assert.Equal(t, r, from)

	old := time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC)
	from, _ = domain.CeilingSegment(ceilingNow, &old)
	assert.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), from, "last month's reset does not apply")
}

func TestTokenCeiling(t *testing.T) {
	assert.Nil(t, domain.TokenCeiling(domain.LimitValue{}, 10))
	assert.Equal(t, int64(15), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(10)}, 5))
	assert.Equal(t, int64(10), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(10)}, -3), "negative add-back ignored")
}

// LLD rev 1.62 (11): V + Sc saturates at the int64 maximum instead of
// wrapping negative; sums below it are unchanged.
func TestTokenCeiling_SaturatesAtMaxInt64(t *testing.T) {
	assert.Equal(t, int64(math.MaxInt64), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(math.MaxInt64)}, 1000))
	assert.Equal(t, int64(math.MaxInt64), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(math.MaxInt64 - 5)}, 6))
	assert.Equal(t, int64(math.MaxInt64), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(math.MaxInt64 - 5)}, 5), "exactly the maximum")
	assert.Equal(t, int64(math.MaxInt64-1), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(math.MaxInt64 - 5)}, 4))
	assert.Equal(t, int64(1_001_000), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(1_000_000)}, 1_000))
	assert.Equal(t, int64(math.MaxInt64), *domain.TokenCeiling(domain.LimitValue{Value: i64ptr(math.MaxInt64)}, 0), "no add-back")
}
