package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// PlanSource reads the full plan catalog from Catalog (CAT-I2 bulk).
type PlanSource interface {
	FetchAllPlans(ctx context.Context) ([]*domain.Plan, error)
}

// PlanRefresher reads one plan fresh from Catalog and warms the plan cache
// (CatalogService.RefreshPlan: CAT-I2a from Postgres, trial profiles from
// CAT-I2 while CAT-I2a lacks them).
type PlanRefresher interface {
	RefreshPlan(ctx context.Context, planCode string) (*domain.Plan, error)
}

// AppliedPlanStore records the last catalog definition whose tenants were all
// recomputed (Postgres plan_catalog_cache). The server's PlanCatalogChanged
// handler never writes it, so a change is detected here whether or not the
// event was delivered. cmd/catalog-refresh (the Temporal path, option B) also
// writes it as a bootstrap; do not run that binary without Temporal, or the
// plans it writes are treated as already applied here.
type AppliedPlanStore interface {
	GetPlan(ctx context.Context, planCode string) (*domain.Plan, error)
	SetPlan(ctx context.Context, plan *domain.Plan) error
}

// PlanTenantLister pages the tenants whose snapshot is on a plan (BYPASSRLS pool).
type PlanTenantLister interface {
	ListTenantIDsByPlanAfter(ctx context.Context, planCode string, after uuid.UUID, limit int) ([]uuid.UUID, error)
}

// CatalogRefresh is option A for ENT-RISK-4: plan and trial-profile changes
// reach existing tenants without Temporal (ENT-D10 / option B later).
//
// The bulk catalog read (which Catalog may serve from its 60 s cat:plans cache)
// is used only to detect a change against the definition last applied. A
// changed plan is then read fresh (RefreshPlan, which also warms the Valkey
// plan cache); if the fresh definition equals the applied one the change was
// a stale bulk read and is skipped. Otherwise every tenant on the plan is
// recomputed (ENT-INV-6 makes unchanged tenants no-ops) and, only when every
// recompute succeeded, the fresh definition is recorded as applied. Tenants
// Core no longer knows (I-17 TENANT_NOT_FOUND) are forgotten (snapshot
// deleted, F1) and do not count as failures. A failure leaves it
// unrecorded, so the next run retries. It covers a lost PlanCatalogChanged
// (Catalog publishes it without an outbox) and the fan-out the server skips
// when Temporal is not configured.
func CatalogRefresh(ctx context.Context, jctx *Context) (Result, error) {
	var res Result
	if jctx.Plans == nil || jctx.PlanRefresh == nil || jctx.AppliedPlans == nil || jctx.PlanTenants == nil || jctx.EffectSvc == nil {
		jctx.Logger.Warn("catalog-refresh: dependencies not wired — skipping")
		return res, nil
	}
	plans, err := jctx.Plans.FetchAllPlans(ctx)
	if err != nil {
		return res, fmt.Errorf("catalog-refresh: fetch plans from Catalog: %w", err)
	}
	page := jctx.BatchLimit
	if page <= 0 {
		page = 500
	}
	for _, bulk := range plans {
		if err := ctx.Err(); err != nil {
			return res, fmt.Errorf("catalog-refresh: out of time before plan %q: %w", bulk.Code, err)
		}
		if bulk == nil || bulk.Code == "" {
			continue
		}
		applied, err := jctx.AppliedPlans.GetPlan(ctx, bulk.Code)
		switch {
		case err == nil && samePlanDefinition(applied, bulk):
			res.Skipped++
			continue
		case err != nil && !errors.Is(err, domain.ErrPlanNotFound):
			jctx.Logger.Warn("catalog-refresh: read applied plan failed", "plan", bulk.Code, "error", err.Error())
			res.Failed++
			continue
		}
		p, err := jctx.PlanRefresh.RefreshPlan(ctx, bulk.Code)
		if err != nil {
			jctx.Logger.Warn("catalog-refresh: fresh plan read failed", "plan", bulk.Code, "error", err.Error())
			res.Failed++
			continue
		}
		if applied != nil && samePlanDefinition(applied, p) {
			res.Skipped++ // the bulk read was stale; nothing changed
			continue
		}
		if len(p.TrialProfiles) == 0 {
			jctx.Logger.Warn("catalog-refresh: Catalog plan has no trial_profiles; trial tenants will use plan limits", "plan", p.Code)
		}
		recomputed, failed, stopErr := recomputePlanTenants(ctx, jctx, p.Code, page)
		res.Attempted += recomputed + failed
		res.Succeeded += recomputed
		res.Failed += failed
		if stopErr != nil {
			return res, stopErr
		}
		if failed > 0 {
			jctx.Logger.Warn("catalog-refresh: some recomputes failed; plan not marked applied, next run retries",
				"plan", p.Code, "failed", failed)
			continue
		}
		if err := jctx.AppliedPlans.SetPlan(ctx, p); err != nil {
			jctx.Logger.Warn("catalog-refresh: mark plan applied failed; next run repeats the recompute",
				"plan", p.Code, "error", err.Error())
			res.Failed++
			continue
		}
		jctx.Logger.Info("catalog-refresh: plan change applied", "plan", p.Code, "tenants", recomputed)
	}
	jctx.Logger.Info("catalog-refresh complete", "attempted", res.Attempted, "succeeded", res.Succeeded,
		"failed", res.Failed, "plans_unchanged", res.Skipped)
	return res, nil
}

// maxConsecutiveRecomputeFailures stops a plan's fan-out when Core (I-17) is
// clearly unavailable, instead of spending the whole run on timeouts.
const maxConsecutiveRecomputeFailures = 20

// recomputePlanTenants recomputes every tenant on the plan. A tenant Core no
// longer knows is forgotten and skipped (not a failure). It returns a non-nil
// stop error when the run is out of time or Core looks unavailable; the plan
// is then not marked applied and the next run retries.
func recomputePlanTenants(ctx context.Context, jctx *Context, planCode string, page int) (ok, failed int, stop error) {
	forgetter, _ := jctx.EffectSvc.(port.TenantForgetter)
	var after uuid.UUID
	consecutive := 0
	for {
		if err := ctx.Err(); err != nil {
			return ok, failed, fmt.Errorf("catalog-refresh: out of time on plan %q: %w", planCode, err)
		}
		ids, err := jctx.PlanTenants.ListTenantIDsByPlanAfter(ctx, planCode, after, page)
		if err != nil {
			jctx.Logger.Warn("catalog-refresh: list tenants failed", "plan", planCode, "error", err.Error())
			return ok, failed + 1, nil
		}
		for _, id := range ids {
			after = id
			if err := ctx.Err(); err != nil {
				return ok, failed, fmt.Errorf("catalog-refresh: out of time on plan %q: %w", planCode, err)
			}
			_, err := jctx.EffectSvc.Recompute(ctx, id, domain.CauseCatalogRefresh)
			switch {
			case err == nil:
				ok++
				consecutive = 0
			case errors.Is(err, domain.ErrTenantNotFound):
				// Stale snapshot of a tenant Core no longer knows (F1).
				consecutive = 0
				if forgetter != nil {
					if ferr := forgetter.ForgetTenant(ctx, id); ferr != nil {
						jctx.Logger.Warn("catalog-refresh: forget gone tenant failed", "tenant_id", id.String(), "error", ferr.Error())
					}
				}
			default:
				failed++
				consecutive++
				jctx.Logger.Warn("catalog-refresh: recompute failed", "plan", planCode, "tenant_id", id.String(), "error", err.Error())
				if consecutive >= maxConsecutiveRecomputeFailures {
					return ok, failed, fmt.Errorf("catalog-refresh: %d consecutive recompute failures on plan %q, stopping (last: %w)",
						consecutive, planCode, err)
				}
			}
		}
		if len(ids) < page {
			return ok, failed, nil
		}
	}
}

// samePlanDefinition compares the full definition, trial profiles included
// (canonical JSON: map keys are sorted).
func samePlanDefinition(a, b *domain.Plan) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}
