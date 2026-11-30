package unit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// Safety net for Catalog CAT-I2a returning plans without trial_profiles
// (entitlements-handoff-to-catalog-trial-profiles.md, CAT-1).

func planWithTrialProfiles(code string) *domain.Plan {
	p := samplePlan(code)
	v := int64(150_000)
	p.TrialProfiles = map[string]domain.TrialProfileLimits{
		string(domain.TrialProfileTrialSpecific): {LLMTokenQuotaMonthly: &v},
	}
	return p
}

func TestRefreshPlan_SingleWithoutTrialProfiles_UsesBulk(t *testing.T) {
	cache := newFakeCache()
	bulkCalls := 0
	iam := &fakeIAMClient{
		fetchPlanFn: func(_ context.Context, code string) (*domain.Plan, error) { return samplePlan(code), nil },
		fetchAllPlanFn: func(_ context.Context) ([]*domain.Plan, error) {
			bulkCalls++
			return []*domain.Plan{planWithTrialProfiles("starter"), planWithTrialProfiles("enterprise")}, nil
		},
	}
	got, err := newCatalogService(iam, cache, nil).RefreshPlan(context.Background(), "enterprise")
	require.NoError(t, err)
	assert.Equal(t, 1, bulkCalls)
	assert.Equal(t, "enterprise", got.Code)
	require.Contains(t, got.TrialProfiles, "trial_specific")

	cached, _ := cache.GetPlan(context.Background(), "enterprise")
	require.NotNil(t, cached)
	assert.Contains(t, cached.TrialProfiles, "trial_specific", "the complete plan is what gets cached")
}

func TestRefreshPlan_SingleWithTrialProfiles_NoBulkCall(t *testing.T) {
	iam := &fakeIAMClient{
		fetchPlanFn: func(_ context.Context, code string) (*domain.Plan, error) { return planWithTrialProfiles(code), nil },
		fetchAllPlanFn: func(_ context.Context) ([]*domain.Plan, error) {
			t.Fatal("bulk read must not be called when the single read is complete")
			return nil, nil
		},
	}
	got, err := newCatalogService(iam, newFakeCache(), nil).RefreshPlan(context.Background(), "pro")
	require.NoError(t, err)
	assert.Contains(t, got.TrialProfiles, "trial_specific")
}

func TestRefreshPlan_BulkFailsOrAlsoEmpty_UsesSingle(t *testing.T) {
	for name, bulk := range map[string]func(context.Context) ([]*domain.Plan, error){
		"bulk error": func(context.Context) ([]*domain.Plan, error) { return nil, errors.New("catalog down") },
		"bulk empty": func(context.Context) ([]*domain.Plan, error) { return []*domain.Plan{samplePlan("pro")}, nil },
		"not listed": func(context.Context) ([]*domain.Plan, error) {
			return []*domain.Plan{planWithTrialProfiles("starter")}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			iam := &fakeIAMClient{
				fetchPlanFn:    func(_ context.Context, code string) (*domain.Plan, error) { return samplePlan(code), nil },
				fetchAllPlanFn: bulk,
			}
			got, err := newCatalogService(iam, newFakeCache(), nil).RefreshPlan(context.Background(), "pro")
			require.NoError(t, err, "never fatal")
			assert.Equal(t, "pro", got.Code)
			assert.Empty(t, got.TrialProfiles)
		})
	}
}

// The bulk read may be served from Catalog's 60 s cat:plans cache: only its
// trial profiles are taken; base limits stay from the fresh single read.
func TestRefreshPlan_BulkFallback_KeepsSingleBaseLimits(t *testing.T) {
	fresh := samplePlan("enterprise")
	newQuota := int64(4_000_000)
	fresh.LLMTokenQuotaMonthly = &newQuota
	fresh.RecordVersion = 5

	stale := planWithTrialProfiles("enterprise")
	oldQuota := int64(9_000_000)
	stale.LLMTokenQuotaMonthly = &oldQuota
	stale.RecordVersion = 4

	cache := newFakeCache()
	iam := &fakeIAMClient{
		fetchPlanFn:    func(_ context.Context, _ string) (*domain.Plan, error) { return fresh, nil },
		fetchAllPlanFn: func(_ context.Context) ([]*domain.Plan, error) { return []*domain.Plan{stale}, nil },
	}
	got, err := newCatalogService(iam, cache, nil).RefreshPlan(context.Background(), "enterprise")
	require.NoError(t, err)
	assert.Equal(t, newQuota, *got.LLMTokenQuotaMonthly, "base limits from the single read")
	assert.Equal(t, int64(5), got.RecordVersion)
	assert.Contains(t, got.TrialProfiles, "trial_specific", "trial profiles from the bulk read")

	cached, _ := cache.GetPlan(context.Background(), "enterprise")
	require.NotNil(t, cached)
	assert.Equal(t, newQuota, *cached.LLMTokenQuotaMonthly)
}

// The fallback runs on a bounded context so a slow Catalog cannot hold an
// inbox transaction for the full IAM client timeout.
func TestRefreshPlan_BulkFallback_HasDeadline(t *testing.T) {
	var hadDeadline bool
	iam := &fakeIAMClient{
		fetchPlanFn: func(_ context.Context, code string) (*domain.Plan, error) { return samplePlan(code), nil },
		fetchAllPlanFn: func(ctx context.Context) ([]*domain.Plan, error) {
			_, hadDeadline = ctx.Deadline()
			return nil, ctx.Err()
		},
	}
	_, err := newCatalogService(iam, newFakeCache(), nil).RefreshPlan(context.Background(), "pro")
	require.NoError(t, err)
	assert.True(t, hadDeadline)
}
