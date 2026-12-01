package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

func TestMergeFeatureFlags(t *testing.T) {
	assert.Equal(t, []string{"a", "b"}, mergeFeatureFlags([]string{"b", "a"}, nil))
	// Union, deduped across and within both inputs, sorted. Core's
	// feature_flags is an override-delta object (D-039): true sets a flag.
	assert.Equal(t, []string{"a", "b", "c", "d"},
		mergeFeatureFlags([]string{"c", "a", "a"}, map[string]any{"d": true, "a": true, "b": true}))
	assert.Equal(t, []string{"x"}, mergeFeatureFlags(nil, map[string]any{"x": true}))
}

func TestOptionalStringEqual(t *testing.T) {
	a, b, a2 := "a", "b", "a"
	assert.True(t, optionalStringEqual(nil, nil))
	assert.False(t, optionalStringEqual(&a, nil))
	assert.False(t, optionalStringEqual(nil, &a))
	assert.True(t, optionalStringEqual(&a, &a2))
	assert.False(t, optionalStringEqual(&a, &b))
}

func TestTrialProfileBase(t *testing.T) {
	for p, want := range map[domain.TrialProfile]struct {
		base domain.TrialProfile
		ok   bool
	}{
		domain.TrialProfileTrialSpecific: {domain.TrialProfileTrialSpecific, true},
		domain.TrialProfileCustom:        {domain.TrialProfileTrialSpecific, true},
		domain.TrialProfileReducedPlan:   {domain.TrialProfileReducedPlan, true},
		domain.TrialProfileFullPlan:      {"", false},
		domain.TrialProfile("unknown"):   {"", false},
	} {
		base, ok := trialProfileBase(p)
		assert.Equal(t, want.base, base, p)
		assert.Equal(t, want.ok, ok, p)
	}
}

func TestSortAddonsByExpiry(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	list := []domain.QuotaAddon{
		{ID: uuid.New(), RemainingTokens: 1}, // never expires
		{ID: uuid.New(), RemainingTokens: 2, ExpiresAt: &t1},
		{ID: uuid.New(), RemainingTokens: 3}, // never expires
		{ID: uuid.New(), RemainingTokens: 4, ExpiresAt: &t0},
	}
	sortAddonsByExpiry(list)
	assert.Equal(t, int64(4), list[0].RemainingTokens)
	assert.Equal(t, int64(2), list[1].RemainingTokens)
	assert.Nil(t, list[2].ExpiresAt)
	assert.Nil(t, list[3].ExpiresAt)
}

func TestSortAddonsFIFO(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	idLow := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	idHigh := uuid.MustParse("00000000-0000-0000-0000-000000000002")
	list := []domain.QuotaAddon{
		{ID: uuid.New(), RemainingTokens: 1, CreatedAt: t0},             // no expiry: last
		{ID: idHigh, RemainingTokens: 2, ExpiresAt: &t1, CreatedAt: t0}, // same expiry and created: id tie-break
		{ID: idLow, RemainingTokens: 3, ExpiresAt: &t1, CreatedAt: t0},
		{ID: uuid.New(), RemainingTokens: 4, ExpiresAt: &t1, CreatedAt: t1}, // same expiry, created later
		{ID: uuid.New(), RemainingTokens: 5, ExpiresAt: &t0, CreatedAt: t1}, // earliest expiry: first
	}
	sortAddonsFIFO(list)
	got := make([]int64, len(list))
	for i := range list {
		got[i] = list[i].RemainingTokens
	}
	assert.Equal(t, []int64{5, 3, 2, 4, 1}, got)
}

func TestStringSlicesEqual(t *testing.T) {
	assert.True(t, stringSlicesEqual(nil, []string{}))
	assert.True(t, stringSlicesEqual([]string{"a", "b"}, []string{"a", "b"}))
	assert.False(t, stringSlicesEqual([]string{"a"}, []string{"a", "b"}))
	assert.False(t, stringSlicesEqual([]string{"a", "b"}, []string{"a", "c"}))
}

func TestExpiryVersion(t *testing.T) {
	assert.Equal(t, "none", expiryVersion(nil))
	at := time.Date(2026, 1, 2, 3, 4, 5, 6, time.FixedZone("x", 3600))
	assert.Equal(t, "2026-01-02T02:04:05.000000006Z", expiryVersion(&at))
}

// failingResets fails every read, so the ceiling's Sc cannot be computed.
type failingResets struct{}

func (failingResets) Record(context.Context, uuid.UUID, domain.LimitKey, time.Time) error {
	return errors.New("resets down")
}

func (failingResets) GetForMonth(context.Context, uuid.UUID, domain.LimitKey, time.Time) (*time.Time, error) {
	return nil, errors.New("resets down")
}

// drawdownsStub is non-nil so the ceiling reads Sc; the reset read fails first.
type drawdownsStub struct{ port.DrawdownRepository }

func TestRefreshQuotaCeiling_Branches(t *testing.T) {
	v := int64(1000)
	llm := map[domain.LimitKey]domain.LimitValue{domain.LimitKeyLLMTokenQuotaMonthly: {Value: &v}}

	// Sc unreadable: nothing is refreshed.
	cache := &trackingCache{}
	svc := NewEffectiveSetService(nil, nil, nil, nil, nil, nil, cache, nil).
		WithCeilingSources(CeilingSources{Drawdowns: drawdownsStub{}, Resets: failingResets{}})
	svc.refreshQuotaCeiling(context.Background(), uuid.New(), llm)
	assert.Empty(t, cache.ceilingCalls)

	// No token key: nothing to refresh.
	svc = NewEffectiveSetService(nil, nil, nil, nil, nil, nil, &trackingCache{}, nil)
	svc.refreshQuotaCeiling(context.Background(), uuid.New(), map[domain.LimitKey]domain.LimitValue{})

	// A failed refresh is logged, never returned (CACHE-1).
	svc = NewEffectiveSetService(nil, nil, nil, nil, nil, nil, &trackingCache{err: errors.New("valkey down")}, nil)
	assert.NotPanics(t, func() { svc.refreshQuotaCeiling(context.Background(), uuid.New(), llm) })

	// No cache wired: both writers return at once.
	svc = NewEffectiveSetService(nil, nil, nil, nil, nil, nil, nil, nil)
	svc.writeQuotaCeiling(context.Background(), uuid.New(), llm)
	svc.refreshQuotaCeiling(context.Background(), uuid.New(), llm)
}
