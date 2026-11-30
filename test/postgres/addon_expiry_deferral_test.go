//go:build integration

// ENT-D8 / UM-OQ-5 — deferred add-on pack expiry (migration 000009):
// quota_addons.expiry_deferred_since / expiry_attempts, RecordExpiryDeferral,
// DeferredExpiryStats, ListExpired oldest-first, and Update clearing the
// deferral when the pack expires.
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
)

func TestENTD8_DeferralRecordedThenClearedOnExpiry(t *testing.T) {
	t.Parallel()
	appPool, _, _, tenantID := setupTestDB(t)
	ctx := withTenant(context.Background(), tenantID)
	repo := pgadapter.NewAddonRepository(appPool)

	past := time.Now().UTC().Add(-time.Hour)
	a := sampleAddon(tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	a.ExpiresAt = &past
	require.NoError(t, repo.Insert(ctx, a))

	fresh, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	assert.Nil(t, fresh.ExpiryDeferredSince, "new packs are not deferred")
	assert.Zero(t, fresh.ExpiryAttempts)

	t1 := time.Now().UTC().Truncate(time.Microsecond)
	first, attempts, err := repo.RecordExpiryDeferral(ctx, a.ID, tenantID, t1)
	require.NoError(t, err)
	assert.True(t, first)
	assert.Equal(t, 1, attempts)

	first, attempts, err = repo.RecordExpiryDeferral(ctx, a.ID, tenantID, t1.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, first)
	assert.Equal(t, 2, attempts)

	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, got.ExpiryDeferredSince)
	assert.True(t, got.ExpiryDeferredSince.Equal(t1), "the first deferral time is kept")
	assert.Equal(t, 2, got.ExpiryAttempts)
	assert.Equal(t, domain.AddonStatusActive, got.Status)
	assert.Greater(t, got.RecordVersion, fresh.RecordVersion, "touch_row bumps record_version")

	packs, oldest, err := repo.DeferredExpiryStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, packs)
	require.NotNil(t, oldest)
	assert.True(t, oldest.Equal(t1))

	// Expire through Update, clearing the deferral as the service does.
	got.Status = domain.AddonStatusExpired
	got.RemainingTokens = 0
	got.ExpiryDeferredSince = nil
	got.ExpiryAttempts = 0
	got.RecordVersion++
	got.UpdatedAt = time.Now().UTC()
	require.NoError(t, repo.Update(ctx, got))

	expired, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	assert.Nil(t, expired.ExpiryDeferredSince)
	assert.Zero(t, expired.ExpiryAttempts)

	packs, oldest, err = repo.DeferredExpiryStats(ctx)
	require.NoError(t, err)
	assert.Zero(t, packs)
	assert.Nil(t, oldest)

	// A pack that is no longer active is not deferred.
	_, _, err = repo.RecordExpiryDeferral(ctx, a.ID, tenantID, time.Now().UTC())
	assert.ErrorIs(t, err, domain.ErrAddonNotFound)
	_, _, err = repo.RecordExpiryDeferral(ctx, uuid.New(), tenantID, time.Now().UTC())
	assert.ErrorIs(t, err, domain.ErrAddonNotFound)
}

func TestENTD8_ListExpiredOldestFirst(t *testing.T) {
	t.Parallel()
	appPool, _, _, tenantID := setupTestDB(t)
	ctx := withTenant(context.Background(), tenantID)
	repo := pgadapter.NewAddonRepository(appPool)

	now := time.Now().UTC()
	var ids []uuid.UUID
	for _, ago := range []time.Duration{time.Hour, 3 * time.Hour, 2 * time.Hour} {
		at := now.Add(-ago)
		a := sampleAddon(tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
		a.ExpiresAt = &at
		require.NoError(t, repo.Insert(ctx, a))
		ids = append(ids, a.ID)
	}

	due, err := repo.ListExpired(ctx, now)
	require.NoError(t, err)
	require.Len(t, due, 3)
	assert.Equal(t, []uuid.UUID{ids[1], ids[2], ids[0]},
		[]uuid.UUID{due[0].ID, due[1].ID, due[2].ID}, "oldest expires_at first")
}

func TestENTD8_ExpiryAttemptsCannotGoNegative(t *testing.T) {
	t.Parallel()
	appPool, seed, _, tenantID := setupTestDB(t)
	ctx := withTenant(context.Background(), tenantID)
	repo := pgadapter.NewAddonRepository(appPool)

	a := sampleAddon(tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	require.NoError(t, repo.Insert(ctx, a))
	err := seed.Exec(context.Background(), `UPDATE quota_addons SET expiry_attempts = -1 WHERE id = $1`, a.ID)
	assert.Error(t, err)
}
