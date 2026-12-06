package unit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// LLD rev 1.62 (16): an ENT-I1b internal recompute (cause manual_recompute) that changes
// nothing SETs the ENT-D13 ceiling from the latest snapshot, so it repairs a
// ceiling left stale by a failed write (ENT-D13d). Every other no-op keeps the
// R-1 refresh (SET NX + EXPIRE), which never replaces a value.

const manualBase = int64(1_000_000) // samplePlan llm_token_quota_monthly, Sc = 0

// manualNoopSetup commits a first snapshot (and its ceiling), then stores
// stored (nil = unlimited sentinel; absent = delete the key) as the ceiling.
func manualNoopSetup(t *testing.T, cache *fakeCache, draws *fakeDrawdownRepo, catalog *fakeCatalogSvc) (uuid.UUID, func(*int64), func(), recomputeFn) {
	t.Helper()
	tenantID := uuid.New()
	svc := ceilingSvc(cache, newSnapshotRepo(), draws, nil, catalog)
	_, err := svc.Recompute(context.Background(), tenantID, domain.CausePlanChange)
	require.NoError(t, err)
	key := tenantID.String() + ":" + string(domain.LimitKeyLLMTokenQuotaMonthly)
	store := func(v *int64) {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		cache.ceilings[key] = v
	}
	remove := func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		delete(cache.ceilings, key)
	}
	recompute := func(ctx context.Context, cause domain.EffectiveSetCause) (*domain.EffectiveSet, error) {
		return svc.Recompute(ctx, tenantID, cause)
	}
	return tenantID, store, remove, recompute
}

type recomputeFn func(ctx context.Context, cause domain.EffectiveSetCause) (*domain.EffectiveSet, error)

func assertNoop(t *testing.T, recompute recomputeFn, cause domain.EffectiveSetCause) {
	t.Helper()
	es, err := recompute(context.Background(), cause)
	require.NoError(t, err)
	require.Equal(t, int64(1), es.Version, "no-op: no new snapshot")
}

func TestManualNoop_StaleHigh_IsRepaired(t *testing.T) {
	cache := newFakeCache()
	tenantID, store, _, rc := manualNoopSetup(t, cache, newDrawdownRepo(), nil)
	high := int64(2_000_000)
	store(&high)
	assertNoop(t, rc, domain.CauseManualRecompute)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok)
	require.NotNil(t, v)
	assert.Equal(t, manualBase, *v)
}

func TestManualNoop_StaleLow_IsRepaired(t *testing.T) {
	cache := newFakeCache()
	tenantID, store, _, rc := manualNoopSetup(t, cache, newDrawdownRepo(), nil)
	low := int64(1)
	store(&low)
	assertNoop(t, rc, domain.CauseManualRecompute)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok)
	require.NotNil(t, v)
	assert.Equal(t, manualBase, *v)
}

// ENT-D13c: an unlimited tenant's stale number is replaced by the sentinel.
func TestManualNoop_Unlimited_WritesSentinel(t *testing.T) {
	plan := samplePlan("enterprise")
	plan.LLMTokenQuotaMonthly = nil
	catalog := &fakeCatalogSvc{getPlanFn: func(context.Context, string) (*domain.Plan, error) { return plan, nil }}
	cache := newFakeCache()
	tenantID, store, _, rc := manualNoopSetup(t, cache, newDrawdownRepo(), catalog)
	five := int64(5)
	store(&five)
	assertNoop(t, rc, domain.CauseManualRecompute)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok, "the key exists for an unlimited tenant")
	assert.Nil(t, v, "nil = the unlimited sentinel")
	assert.Zero(t, cache.ceilingDeletes)
}

func TestManualNoop_Absent_IsRestored(t *testing.T) {
	cache := newFakeCache()
	tenantID, _, remove, rc := manualNoopSetup(t, cache, newDrawdownRepo(), nil)
	remove()
	assertNoop(t, rc, domain.CauseManualRecompute)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok, "a missing key is restored")
	require.NotNil(t, v)
	assert.Equal(t, manualBase, *v)
}

// Equal: the value stays, and the manual path SETs rather than refreshes.
func TestManualNoop_Equal_SetsSameValue(t *testing.T) {
	cache := newFakeCache()
	tenantID, _, _, rc := manualNoopSetup(t, cache, newDrawdownRepo(), nil)
	before := cache.refreshed
	assertNoop(t, rc, domain.CauseManualRecompute)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok)
	require.NotNil(t, v)
	assert.Equal(t, manualBase, *v)
	assert.Equal(t, before, cache.refreshed, "the manual no-op does not use the R-1 refresh")
}

// ENT-D13d: a failed SET is logged, never returned; the recompute succeeds.
func TestManualNoop_ValkeyError_IsNonFatal(t *testing.T) {
	cache := newFakeCache()
	tenantID, store, _, rc := manualNoopSetup(t, cache, newDrawdownRepo(), nil)
	high := int64(2_000_000)
	store(&high)
	cache.setQuotaCeilErr = errors.New("valkey down")
	before := cache.refreshed
	assertNoop(t, rc, domain.CauseManualRecompute)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok)
	require.NotNil(t, v)
	assert.Equal(t, high, *v, "nothing written while Valkey fails")
	assert.Equal(t, before, cache.refreshed, "the SET was attempted, not a refresh")
}

// ENT-D13a: when Sc cannot be read nothing is written (never V alone, never
// the unlimited sentinel); the stale value stays for the next attempt.
func TestManualNoop_ScError_WritesNothing(t *testing.T) {
	cache, draws := newFakeCache(), newDrawdownRepo()
	tenantID, store, _, rc := manualNoopSetup(t, cache, draws, nil)
	high := int64(2_000_000)
	store(&high)
	draws.sumErr = errors.New("db down")
	assertNoop(t, rc, domain.CauseManualRecompute)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok)
	require.NotNil(t, v, "never replaced by the unlimited sentinel")
	assert.Equal(t, high, *v)
}

// R-1 unchanged: a no-op with any other cause never replaces a value.
func TestNonManualNoop_NeverOverwrites(t *testing.T) {
	for _, cause := range domain.EffectiveSetCauses {
		if cause == domain.CauseManualRecompute {
			continue
		}
		t.Run(string(cause), func(t *testing.T) {
			cache := newFakeCache()
			tenantID, store, _, rc := manualNoopSetup(t, cache, newDrawdownRepo(), nil)
			high := int64(2_000_000)
			store(&high)
			assertNoop(t, rc, cause)
			v, ok := ceilingOf(cache, tenantID)
			require.True(t, ok)
			require.NotNil(t, v)
			assert.Equal(t, high, *v, "a refresh never replaces a value")
		})
	}
}

// RLS/ENT-RISK-3 guard kept: inside a transaction the manual no-op writes nothing.
func TestManualNoop_InTx_WritesNothing(t *testing.T) {
	cache := newFakeCache()
	tenantID, store, _, rc := manualNoopSetup(t, cache, newDrawdownRepo(), nil)
	high := int64(2_000_000)
	store(&high)
	_, err := rc(port.WithTx(context.Background(), markerTx{}), domain.CauseManualRecompute)
	require.NoError(t, err)
	v, ok := ceilingOf(cache, tenantID)
	require.True(t, ok)
	require.NotNil(t, v)
	assert.Equal(t, high, *v)
}
