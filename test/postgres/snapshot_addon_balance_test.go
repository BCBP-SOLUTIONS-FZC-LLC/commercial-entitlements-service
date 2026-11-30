//go:build integration

// EN-4 / UM-5: the add-on balance reported on ENT-I1 is stored with the
// snapshot's limits (JSONB), so it is read back with the same version.
package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

func TestEN4_SnapshotStoresAddonBalance(t *testing.T) {
	t.Parallel()
	appPool, _, _, tenantID := setupTestDB(t)
	ctx := withTenant(context.Background(), tenantID)
	repo := pgadapter.NewSnapshotRepository(appPool)

	snap := sampleSnapshot(tenantID, 1)
	total := int64(1_250_000)
	snap.Limits[domain.LimitKeyLLMTokenQuotaMonthly] = domain.LimitValue{Value: &total, AddonBalance: 250_000}
	written, err := repo.Upsert(ctx, snap)
	require.NoError(t, err)
	require.True(t, written)

	got, err := repo.GetLatest(ctx, tenantID)
	require.NoError(t, err)
	lv := got.Limits[domain.LimitKeyLLMTokenQuotaMonthly]
	require.NotNil(t, lv.Value)
	assert.Equal(t, total, *lv.Value)
	assert.Equal(t, int64(250_000), lv.AddonBalance)

	// Snapshots written before EN-4 have no addon_balance: read as 0.
	old := sampleSnapshot(tenantID, 2)
	_, err = repo.Upsert(ctx, old)
	require.NoError(t, err)
	got, err = repo.GetLatest(ctx, tenantID)
	require.NoError(t, err)
	assert.Zero(t, got.Limits[domain.LimitKeyLLMTokenQuotaMonthly].AddonBalance)
}
