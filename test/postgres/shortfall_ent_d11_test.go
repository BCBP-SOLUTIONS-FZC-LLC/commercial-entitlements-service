//go:build integration

// ENT-D11 shortfalls against real Postgres (migration 000011): the ENT-O6
// cross-tenant list through the SECURITY DEFINER function, as the app role
// with the server's GUCProvider, and the resolved-row constraints.
package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// ENT-O6 lists every tenant's shortfalls with no tenant bound, through the
// function only: the same app role reading the table directly sees none.
func TestShortfallsAllTenants_ThroughDefinerFunction(t *testing.T) {
	t.Parallel()
	appPool, _, _, _ := setupProductionGUCDB(t)
	repo := pgadapter.NewShortfallRepository(appPool)

	tenants := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	var ids []uuid.UUID
	for _, tid := range tenants {
		ctx := port.WithTenantID(context.Background(), tid)
		sf := insertShortfall(t, ctx, appPool, tid, insertDrawdown(t, ctx, appPool, tid))
		ids = append(ids, sf.ID)
		time.Sleep(2 * time.Millisecond) // distinct created_at
	}

	unbound := context.Background()
	all, err := repo.ListAllTenants(unbound, port.ShortfallListFilter{
		Statuses: []domain.ShortfallStatus{domain.ShortfallStatusOpen}, Limit: 50,
	})
	require.NoError(t, err)
	require.Len(t, all, 3, "every tenant's open shortfall")
	assert.Equal(t, ids[2], all[0].ID, "newest first")

	// Keyset pages of 2, then 1.
	page1, err := repo.ListAllTenants(unbound, port.ShortfallListFilter{Limit: 2})
	require.NoError(t, err)
	require.Len(t, page1, 2)
	last := page1[1]
	page2, err := repo.ListAllTenants(unbound, port.ShortfallListFilter{Limit: 2, BeforeAt: &last.CreatedAt, BeforeID: &last.ID})
	require.NoError(t, err)
	require.Len(t, page2, 1)
	assert.Equal(t, ids[0], page2[0].ID)

	// No other status matches.
	none, err := repo.ListAllTenants(unbound, port.ShortfallListFilter{
		Statuses: []domain.ShortfallStatus{domain.ShortfallStatusResolved}, Limit: 50,
	})
	require.NoError(t, err)
	assert.Empty(t, none)

	// RLS still holds on the table itself (RLS-1): a direct read for one
	// tenant sees only that tenant's row.
	one, err := repo.ListByTenant(port.WithTenantID(context.Background(), tenants[1]), tenants[1], nil)
	require.NoError(t, err)
	require.Len(t, one, 1)
	assert.Equal(t, ids[1], one[0].ID)
}

// The database refuses a resolved shortfall without its resolution, and a
// linked resolution without its reference (QAS-3, QAS-6).
func TestShortfallConstraints_ResolvedNeedsResolutionAndRef(t *testing.T) {
	t.Parallel()
	appPool, _, _, tenantID := setupProductionGUCDB(t)
	ctx := port.WithTenantID(context.Background(), tenantID)
	repo := pgadapter.NewShortfallRepository(appPool)
	sf := insertShortfall(t, ctx, appPool, tenantID, insertDrawdown(t, ctx, appPool, tenantID))

	now := time.Now().UTC().Truncate(time.Microsecond)
	bare := *sf
	bare.Status, bare.ResolvedAt = domain.ShortfallStatusResolved, &now
	assert.Error(t, repo.Update(ctx, &bare), "resolved without resolution")

	res, owner := domain.ResolutionMeteringCorrection, domain.OwnerUsageMetering
	noRef := *sf
	noRef.Status, noRef.ResolvedAt = domain.ShortfallStatusResolved, &now
	noRef.Resolution, noRef.DispositionOwner = &res, &owner
	assert.Error(t, repo.Update(ctx, &noRef), "metering_correction without disposition_ref")

	ref := uuid.NewString()
	ok := noRef
	ok.DispositionRef = &ref
	require.NoError(t, repo.Update(ctx, &ok))
}
