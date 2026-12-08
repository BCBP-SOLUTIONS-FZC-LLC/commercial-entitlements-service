package service

import (
	"context"
	"fmt"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// CatalogService handles plan catalog lookups and cache warming.
// It is backed by the IAMClient for live fetches and the advisory Valkey cache.
type CatalogService struct {
	iamClient    port.IAMClient
	cache        port.Cache
	temporal     port.TemporalStarter
	catalogCache port.CatalogCacheRepository // optional; enables ListPlans
	log          port.Logger
}

// Ensure CatalogService implements port.CatalogService at compile time.
var _ port.CatalogService = (*CatalogService)(nil)

// NewCatalogService wires up the CatalogService.
func NewCatalogService(
	iamClient port.IAMClient,
	cache port.Cache,
	temporal port.TemporalStarter,
) *CatalogService {
	return &CatalogService{
		iamClient: iamClient,
		cache:     cache,
		temporal:  temporal,
	}
}

// WithLogger attaches a logger.
func (s *CatalogService) WithLogger(l port.Logger) *CatalogService {
	s.log = l
	return s
}

// WithCatalogCache attaches the Postgres-backed plan catalog cache repository,
// enabling the ListPlans method. Called in cmd/server and cmd/catalog-refresh;
// omitted in cmd/worker (no plan listing needed there).
func (s *CatalogService) WithCatalogCache(repo port.CatalogCacheRepository) *CatalogService {
	s.catalogCache = repo
	return s
}

func (s *CatalogService) logger() port.Logger {
	if s.log != nil {
		return s.log
	}
	return port.NopLogger{}
}

// GetPlan returns the cached plan, fetching from IAM on cache miss.
func (s *CatalogService) GetPlan(ctx context.Context, planCode string) (*domain.Plan, error) {
	// Advisory cache first.
	if s.cache != nil {
		if plan, err := s.cache.GetPlan(ctx, planCode); err == nil && plan != nil {
			return plan, nil
		}
	}
	return s.RefreshPlan(ctx, planCode)
}

// RefreshPlan fetches the latest plan definition from the IAM catalog service
// and updates the local Valkey cache.
func (s *CatalogService) RefreshPlan(ctx context.Context, planCode string) (*domain.Plan, error) {
	plan, err := s.iamClient.FetchPlan(ctx, planCode)
	if err != nil {
		return nil, fmt.Errorf("fetch plan %q from IAM: %w", planCode, err)
	}
	if len(plan.TrialProfiles) == 0 {
		plan = s.withTrialProfilesFromBulk(ctx, plan)
	}
	// Warm cache (best-effort).
	if s.cache != nil {
		if cacheErr := s.cache.SetPlan(ctx, plan); cacheErr != nil {
			s.logger().Warn("catalog: failed to cache plan",
				map[string]interface{}{"plan_code": planCode, "error": cacheErr.Error()})
		}
	}
	return plan, nil
}

// ListPlans returns all plan codes currently in the Postgres catalog cache.
// Returns nil when no catalog cache repository is wired (CACHE-1 — degrades gracefully).
func (s *CatalogService) ListPlans(ctx context.Context) ([]string, error) {
	if s.catalogCache == nil {
		return nil, nil
	}
	return s.catalogCache.ListPlanCodes(ctx)
}

// FanoutCatalogRefresh triggers a Temporal workflow that recomputes all tenants
// on this plan. The workflow handles pagination internally. triggerID keys the
// workflow ID (LLD §8.6), so the same trigger never starts a second workflow.
func (s *CatalogService) FanoutCatalogRefresh(ctx context.Context, planCode, triggerID string) error {
	if s.temporal == nil {
		s.logger().Warn("catalog: no temporal starter wired, skipping fanout", map[string]interface{}{"plan_code": planCode})
		return nil
	}
	if err := s.temporal.StartCatalogFanout(ctx, planCode, triggerID); err != nil {
		return fmt.Errorf("start catalog fanout workflow for plan %q: %w", planCode, err)
	}
	return nil
}

// bulkPlanFallbackTimeout bounds the optional CAT-I2 call made when CAT-I2a
// lacks trial profiles; a slow Catalog must not hold an inbox transaction for
// the full IAM client timeout.
const bulkPlanFallbackTimeout = 2 * time.Second

// withTrialProfilesFromBulk is a safety net for Catalog's CAT-I2a, which (as of
// iam-catalog-admin 6b5b470) returns a plan without trial_profiles although its
// contract says it matches a CAT-I2 item. Caching that plan would put every
// default and custom trial tenant on the paid plan's limits (E-6). Catalog
// always seeds trial profiles, so an empty map means an incomplete read: take
// only the trial profiles from the bulk CAT-I2 read. Everything else stays from
// the single read, which Catalog serves from Postgres; the bulk read may come
// from Catalog's 60 s cat:plans cache and must not reintroduce stale base
// limits. The bulk call gets a short timeout (it may run inside an inbox
// transaction). If it fails or has none, the single-plan result is used and
// the gap is logged (CACHE-1: never fatal).
func (s *CatalogService) withTrialProfilesFromBulk(ctx context.Context, single *domain.Plan) *domain.Plan {
	bulkCtx, cancel := context.WithTimeout(ctx, bulkPlanFallbackTimeout)
	defer cancel()
	all, err := s.iamClient.FetchAllPlans(bulkCtx)
	if err != nil {
		s.logger().Warn("catalog: plan has no trial_profiles and bulk fallback failed; trial tenants use plan limits",
			map[string]interface{}{"plan_code": single.Code, "error": err.Error()})
		return single
	}
	for _, p := range all {
		if p != nil && p.Code == single.Code && len(p.TrialProfiles) > 0 {
			s.logger().Warn("catalog: CAT-I2a returned no trial_profiles; took them from bulk CAT-I2",
				map[string]interface{}{"plan_code": single.Code})
			merged := *single
			merged.TrialProfiles = p.TrialProfiles
			return &merged
		}
	}
	s.logger().Warn("catalog: plan has no trial_profiles in single or bulk read; trial tenants use plan limits",
		map[string]interface{}{"plan_code": single.Code})
	return single
}
