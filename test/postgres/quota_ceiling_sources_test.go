//go:build integration

// ENT-D13a / ENT-D13e (UM-OQ-1): the ceiling's add-back Sc is the covered
// drawdown tokens of the current segment, and conversion resets restart that
// segment (migration 000008, quota_counter_resets).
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

func TestCeilingSources_SumCoveredInWindow(t *testing.T) {
	t.Parallel()
	appPool, _, _, tenantID := setupTestDB(t)
	ctx := withTenant(context.Background(), tenantID)
	addons := pgadapter.NewAddonRepository(appPool)
	draws := pgadapter.NewDrawdownRepository(appPool)

	a := sampleAddon(tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	require.NoError(t, addons.Insert(ctx, a))
	nov := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	conv := time.Date(2026, 11, 18, 9, 30, 0, 0, time.UTC)
	for _, d := range []struct {
		tokens int64
		period time.Time
	}{{400_000, nov}, {50_000, conv}, {250_000, nov.AddDate(0, -1, 0)}} {
		require.NoError(t, draws.Insert(ctx, &domain.QuotaAddonDrawdown{
			ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, Packs: []domain.PackDraw{{AddonID: a.ID, Drawn: d.tokens}},
			TokensConsumed: d.tokens, PeriodStart: d.period, RecordedAt: time.Now().UTC(),
		}))
	}

	sum, err := draws.SumCoveredInWindow(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, nov, nov.AddDate(0, 1, 0))
	require.NoError(t, err)
	assert.Equal(t, int64(450_000), sum, "the month's drawdowns, not last month's close")

	sum, err = draws.SumCoveredInWindow(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, conv, nov.AddDate(0, 1, 0))
	require.NoError(t, err)
	assert.Equal(t, int64(50_000), sum, "after a conversion reset only the paid part")

	sum, err = draws.SumCoveredInWindow(ctx, tenantID, domain.LimitKeyAPIRequestBudgetMonthly, nov, nov.AddDate(0, 1, 0))
	require.NoError(t, err)
	assert.Zero(t, sum)
}

func TestCeilingSources_CounterResets(t *testing.T) {
	t.Parallel()
	appPool, _, _, tenantID := setupTestDB(t)
	ctx := withTenant(context.Background(), tenantID)
	resets := pgadapter.NewCounterResetRepository(appPool)
	nov := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	got, err := resets.GetForMonth(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, nov)
	require.NoError(t, err)
	assert.Nil(t, got)

	later := time.Date(2026, 11, 18, 9, 30, 0, 0, time.UTC)
	earlier := later.Add(-time.Hour)
	require.NoError(t, resets.Record(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, later))
	require.NoError(t, resets.Record(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, earlier), "a replay with an older time is accepted")

	got, err = resets.GetForMonth(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, nov)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, later.Equal(*got), "the latest reset is kept")

	other := uuid.New()
	got, err = resets.GetForMonth(withTenant(context.Background(), other), other, domain.LimitKeyLLMTokenQuotaMonthly, nov)
	require.NoError(t, err)
	assert.Nil(t, got, "RLS: another tenant sees nothing")
}
