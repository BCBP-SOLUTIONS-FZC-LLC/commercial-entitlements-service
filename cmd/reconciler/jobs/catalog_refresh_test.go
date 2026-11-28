package jobs

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// Option A (ENT-RISK-4): catalog-refresh applies plan changes to existing
// tenants without Temporal.

type stubPlanSource struct {
	plans []*domain.Plan
	err   error
}

func (s *stubPlanSource) FetchAllPlans(context.Context) ([]*domain.Plan, error) {
	return s.plans, s.err
}

// stubPlanRefresher returns the fresh plan; by default the same as the bulk one.
type stubPlanRefresher struct {
	fresh map[string]*domain.Plan
	src   *stubPlanSource
	err   error
}

func (s *stubPlanRefresher) RefreshPlan(_ context.Context, code string) (*domain.Plan, error) {
	if s.err != nil {
		return nil, s.err
	}
	if p, ok := s.fresh[code]; ok {
		return p, nil
	}
	for _, p := range s.src.plans {
		if p.Code == code {
			return p, nil
		}
	}
	return nil, domain.ErrPlanNotFound
}

type stubAppliedPlans struct{ m map[string]*domain.Plan }

func (s *stubAppliedPlans) GetPlan(_ context.Context, code string) (*domain.Plan, error) {
	if p, ok := s.m[code]; ok {
		return p, nil
	}
	return nil, domain.ErrPlanNotFound
}
func (s *stubAppliedPlans) SetPlan(_ context.Context, p *domain.Plan) error {
	if s.m == nil {
		s.m = map[string]*domain.Plan{}
	}
	cp := *p
	s.m[p.Code] = &cp
	return nil
}

type stubPlanTenants struct {
	byPlan map[string][]uuid.UUID // sorted
	calls  int
}

func (s *stubPlanTenants) ListTenantIDsByPlanAfter(_ context.Context, plan string, after uuid.UUID, limit int) ([]uuid.UUID, error) {
	s.calls++
	var out []uuid.UUID
	for _, id := range s.byPlan[plan] {
		if id.String() > after.String() {
			out = append(out, id)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

type countingEffectSvc struct {
	stubEffectSvc
	recomputed []uuid.UUID
	failOn     uuid.UUID
	failAll    bool
	goneOn     uuid.UUID
	forgotten  []uuid.UUID
}

func (s *countingEffectSvc) ForgetTenant(_ context.Context, id uuid.UUID) error {
	s.forgotten = append(s.forgotten, id)
	return nil
}

func (s *countingEffectSvc) Recompute(_ context.Context, id uuid.UUID, cause domain.EffectiveSetCause) (*domain.EffectiveSet, error) {
	if cause != domain.CauseCatalogRefresh {
		return nil, errors.New("wrong cause")
	}
	if id == s.goneOn {
		return nil, fmt.Errorf("fetch subscription: %w", domain.ErrTenantNotFound)
	}
	if s.failAll || id == s.failOn {
		return nil, errJobStorage
	}
	s.recomputed = append(s.recomputed, id)
	return &domain.EffectiveSet{TenantID: id}, nil
}

func plan(code string, llm int64) *domain.Plan {
	v := llm
	return &domain.Plan{Code: code, LLMTokenQuotaMonthly: &v, RecordVersion: 1,
		TrialProfiles: map[string]domain.TrialProfileLimits{"trial_specific": {LLMTokenQuotaMonthly: &v}}}
}

func tenants(n int) []uuid.UUID {
	ids := make([]uuid.UUID, n)
	for i := range ids {
		ids[i] = uuid.New()
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	return ids
}

func catalogCtx(src *stubPlanSource, applied *stubAppliedPlans, pt *stubPlanTenants, eff *countingEffectSvc) *Context {
	jctx := newJobContext()
	jctx.Cache = &stubCache{}
	jctx.Plans, jctx.AppliedPlans, jctx.PlanTenants, jctx.EffectSvc = src, applied, pt, eff
	jctx.PlanRefresh = &stubPlanRefresher{src: src}
	jctx.BatchLimit = 2
	return jctx
}

func TestCatalogRefresh_RecomputesOnlyChangedPlans_AndMarksApplied(t *testing.T) {
	starter, pro := plan("starter", 100), plan("pro", 200)
	proTenants := tenants(5)
	applied := &stubAppliedPlans{m: map[string]*domain.Plan{"starter": plan("starter", 100), "pro": plan("pro", 150)}}
	pt := &stubPlanTenants{byPlan: map[string][]uuid.UUID{"starter": tenants(3), "pro": proTenants}}
	eff := &countingEffectSvc{}

	res, err := CatalogRefresh(context.Background(), catalogCtx(&stubPlanSource{plans: []*domain.Plan{starter, pro}}, applied, pt, eff))
	require.NoError(t, err)

	assert.ElementsMatch(t, proTenants, eff.recomputed, "only the changed plan's tenants, across pages")
	assert.Equal(t, 5, res.Succeeded)
	assert.Equal(t, 1, res.Skipped, "starter unchanged")
	assert.Equal(t, int64(200), *applied.m["pro"].LLMTokenQuotaMonthly, "pro marked applied")
}

func TestCatalogRefresh_TrialProfileChangeIsAChange(t *testing.T) {
	cur := plan("enterprise", 2_500_000)
	old := plan("enterprise", 2_500_000)
	old.TrialProfiles = nil // e.g. applied while Catalog's CAT-I2a omitted them
	ids := tenants(2)
	eff := &countingEffectSvc{}
	_, err := CatalogRefresh(context.Background(), catalogCtx(&stubPlanSource{plans: []*domain.Plan{cur}},
		&stubAppliedPlans{m: map[string]*domain.Plan{"enterprise": old}},
		&stubPlanTenants{byPlan: map[string][]uuid.UUID{"enterprise": ids}}, eff))
	require.NoError(t, err)
	assert.ElementsMatch(t, ids, eff.recomputed)
}

func TestCatalogRefresh_NeverApplied_RecomputesAll(t *testing.T) {
	ids := tenants(3)
	applied := &stubAppliedPlans{}
	eff := &countingEffectSvc{}
	_, err := CatalogRefresh(context.Background(), catalogCtx(&stubPlanSource{plans: []*domain.Plan{plan("pro", 1)}},
		applied, &stubPlanTenants{byPlan: map[string][]uuid.UUID{"pro": ids}}, eff))
	require.NoError(t, err)
	assert.Len(t, eff.recomputed, 3)
	assert.Contains(t, applied.m, "pro")
}

func TestCatalogRefresh_RecomputeFailure_NotMarkedApplied_RetriesNextRun(t *testing.T) {
	ids := tenants(3)
	applied := &stubAppliedPlans{}
	eff := &countingEffectSvc{failOn: ids[1]}
	jctx := catalogCtx(&stubPlanSource{plans: []*domain.Plan{plan("pro", 1)}}, applied,
		&stubPlanTenants{byPlan: map[string][]uuid.UUID{"pro": ids}}, eff)

	res, err := CatalogRefresh(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Failed)
	assert.Len(t, eff.recomputed, 2, "continues past a failure")
	assert.NotContains(t, applied.m, "pro", "not marked applied")

	eff.failOn = uuid.Nil
	_, err = CatalogRefresh(context.Background(), jctx)
	require.NoError(t, err)
	assert.Contains(t, applied.m, "pro", "next run applies it")
}

func TestCatalogRefresh_FetchError_FailsJob(t *testing.T) {
	_, err := CatalogRefresh(context.Background(), catalogCtx(&stubPlanSource{err: errJobStorage},
		&stubAppliedPlans{}, &stubPlanTenants{}, &countingEffectSvc{}))
	require.Error(t, err)
}

func TestCatalogRefresh_NotWired_Skips(t *testing.T) {
	jctx := newJobContext()
	res, err := CatalogRefresh(context.Background(), jctx)
	require.NoError(t, err)
	assert.Zero(t, res.Attempted)
}

// Review finding 3: the bulk read only detects; a stale bulk change whose fresh
// read equals the applied definition is skipped, and the fresh definition is
// what gets recorded.
func TestCatalogRefresh_StaleBulk_FreshEqualsApplied_Skipped(t *testing.T) {
	applied := &stubAppliedPlans{m: map[string]*domain.Plan{"pro": plan("pro", 200)}}
	src := &stubPlanSource{plans: []*domain.Plan{plan("pro", 150)}} // stale bulk
	eff := &countingEffectSvc{}
	jctx := catalogCtx(src, applied, &stubPlanTenants{byPlan: map[string][]uuid.UUID{"pro": tenants(2)}}, eff)
	jctx.PlanRefresh = &stubPlanRefresher{src: src, fresh: map[string]*domain.Plan{"pro": plan("pro", 200)}}
	res, err := CatalogRefresh(context.Background(), jctx)
	require.NoError(t, err)
	assert.Empty(t, eff.recomputed)
	assert.Equal(t, 1, res.Skipped)
}

func TestCatalogRefresh_RecordsFreshDefinition(t *testing.T) {
	applied := &stubAppliedPlans{}
	src := &stubPlanSource{plans: []*domain.Plan{plan("pro", 150)}}
	jctx := catalogCtx(src, applied, &stubPlanTenants{byPlan: map[string][]uuid.UUID{"pro": tenants(1)}}, &countingEffectSvc{})
	jctx.PlanRefresh = &stubPlanRefresher{src: src, fresh: map[string]*domain.Plan{"pro": plan("pro", 300)}}
	_, err := CatalogRefresh(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, int64(300), *applied.m["pro"].LLMTokenQuotaMonthly)
}

// Review finding 1: a tenant Core no longer knows is forgotten, not a failure,
// so the plan is still marked applied.
func TestCatalogRefresh_GoneTenant_ForgottenAndPlanApplied(t *testing.T) {
	ids := tenants(3)
	applied := &stubAppliedPlans{}
	eff := &countingEffectSvc{goneOn: ids[0]}
	res, err := CatalogRefresh(context.Background(), catalogCtx(&stubPlanSource{plans: []*domain.Plan{plan("pro", 1)}},
		applied, &stubPlanTenants{byPlan: map[string][]uuid.UUID{"pro": ids}}, eff))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{ids[0]}, eff.forgotten)
	assert.Zero(t, res.Failed)
	assert.Contains(t, applied.m, "pro")
}

// Review finding 2: Core unavailable stops the plan after N consecutive
// failures and fails the job; nothing is marked applied.
func TestCatalogRefresh_ConsecutiveFailures_StopsAndFailsJob(t *testing.T) {
	applied := &stubAppliedPlans{}
	eff := &countingEffectSvc{failAll: true}
	_, err := CatalogRefresh(context.Background(), catalogCtx(&stubPlanSource{plans: []*domain.Plan{plan("pro", 1)}},
		applied, &stubPlanTenants{byPlan: map[string][]uuid.UUID{"pro": tenants(maxConsecutiveRecomputeFailures + 10)}}, eff))
	require.Error(t, err)
	assert.NotContains(t, applied.m, "pro")
}

func TestCatalogRefresh_OutOfTime_FailsJob(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := CatalogRefresh(ctx, catalogCtx(&stubPlanSource{plans: []*domain.Plan{plan("pro", 1)}},
		&stubAppliedPlans{}, &stubPlanTenants{byPlan: map[string][]uuid.UUID{"pro": tenants(2)}}, &countingEffectSvc{}))
	require.ErrorIs(t, err, context.Canceled)
}
