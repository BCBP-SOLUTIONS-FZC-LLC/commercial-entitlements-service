//go:build integration

// R-1 — SnapshotRepository.ListLimitsAfter pages every tenant's snapshot on the
// reconciler's BYPASSRLS pool (quota-reset ceiling refresh).
package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

func TestR1_ListLimitsAfter_PagesAcrossTenants(t *testing.T) {
	t.Parallel()
	appPool, _, sysPool, tenantA := setupTestDB(t)
	tenantB := uuid.New()

	appRepo := pgadapter.NewSnapshotRepository(appPool)
	for _, id := range []uuid.UUID{tenantA, tenantB} {
		ok, err := appRepo.Upsert(withTenant(context.Background(), id), sampleSnapshot(id, 1))
		require.NoError(t, err)
		require.True(t, ok)
	}

	sysRepo := pgadapter.NewSnapshotRepository(sysPool)
	var seen []uuid.UUID
	var after uuid.UUID
	for {
		page, err := sysRepo.ListLimitsAfter(context.Background(), after, 1)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		require.Len(t, page, 1)
		assert.Equal(t, int64(100_000), *page[0].Limits[domain.LimitKeyLLMTokenQuotaMonthly].Value)
		assert.Equal(t, domain.EntitlementStateActive, page[0].State)
		seen = append(seen, page[0].TenantID)
		after = page[0].TenantID
	}
	assert.ElementsMatch(t, []uuid.UUID{tenantA, tenantB}, seen)
}

// F1: a forgotten (gone) tenant's snapshot is deleted under RLS, so the
// quota-reset refresh no longer sees it.
func TestF1_DeleteSnapshot_DropsTenantFromRefreshScan(t *testing.T) {
	t.Parallel()
	appPool, _, sysPool, tenantA := setupTestDB(t)
	tenantB := uuid.New()
	appRepo := pgadapter.NewSnapshotRepository(appPool)
	for _, id := range []uuid.UUID{tenantA, tenantB} {
		_, err := appRepo.Upsert(withTenant(context.Background(), id), sampleSnapshot(id, 1))
		require.NoError(t, err)
	}

	require.NoError(t, appRepo.Delete(withTenant(context.Background(), tenantA), tenantA))
	require.NoError(t, appRepo.Delete(withTenant(context.Background(), tenantA), tenantA), "idempotent")

	page, err := pgadapter.NewSnapshotRepository(sysPool).ListLimitsAfter(context.Background(), uuid.Nil, 10)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, tenantB, page[0].TenantID)
}

// Option A — ListTenantIDsByPlanAfter pages one plan's tenants across tenants
// on the reconciler's BYPASSRLS pool.
func TestOptionA_ListTenantIDsByPlanAfter(t *testing.T) {
	t.Parallel()
	appPool, _, sysPool, tenantA := setupTestDB(t)
	tenantB, tenantC := uuid.New(), uuid.New()
	appRepo := pgadapter.NewSnapshotRepository(appPool)
	for _, id := range []uuid.UUID{tenantA, tenantB, tenantC} {
		snap := sampleSnapshot(id, 1)
		if id == tenantC {
			snap.Plan = "pro"
		}
		_, err := appRepo.Upsert(withTenant(context.Background(), id), snap)
		require.NoError(t, err)
	}

	sysRepo := pgadapter.NewSnapshotRepository(sysPool)
	var seen []uuid.UUID
	var after uuid.UUID
	for {
		page, err := sysRepo.ListTenantIDsByPlanAfter(context.Background(), "starter", after, 1)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		seen = append(seen, page...)
		after = page[len(page)-1]
	}
	assert.ElementsMatch(t, []uuid.UUID{tenantA, tenantB}, seen, "only the plan's tenants, all pages")
}
