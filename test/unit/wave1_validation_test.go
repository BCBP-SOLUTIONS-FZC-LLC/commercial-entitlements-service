package unit_test

// Wave 1 (D-014): service-level input validation before any DB access.
//   - OverrideService.SetOverride: numeric value must be > 0 → invalid_value (LLD §5.4 ENT-O1, §17).
//   - AddonService.RecordDrawdown: a missing period_start → invalid_period_start (LLD §17).

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// ── SetOverride: invalid_value ─────────────────────────────────────────────

func TestSetOverride_ValueZeroOrNegative_InvalidValue(t *testing.T) {
	for _, v := range []int64{0, -1, -100} {
		svc, overrides, _ := newOverrideService()
		tenantID := uuid.New()
		_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
			TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit,
			Value: i64ptr(v), Reason: "qa", SetBy: uuid.New(),
		})
		require.Error(t, err, "value %d", v)
		assert.True(t, errors.Is(err, domain.ErrInvalidValue), "value %d: %v", v, err)
		var de *domain.DomainError
		require.True(t, errors.As(err, &de))
		assert.Equal(t, "invalid_value", de.Code)

		_, getErr := overrides.Get(context.Background(), tenantID, domain.LimitKeyTenderLimit)
		assert.Error(t, getErr, "value %d: nothing may be written", v)
	}
}

func TestSetOverride_ValuePositive_Accepted(t *testing.T) {
	svc, _, _ := newOverrideService()
	ov, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit,
		Value: i64ptr(1), Reason: "qa", SetBy: uuid.New(),
	})
	require.NoError(t, err)
	require.NotNil(t, ov.Value)
	assert.Equal(t, int64(1), *ov.Value)
}

func TestSetOverride_NilValueStillUnlimited(t *testing.T) {
	svc, _, _ := newOverrideService()
	_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit,
		Value: nil, Reason: "unlimited", SetBy: uuid.New(),
	})
	require.NoError(t, err, "null (unlimited) is not subject to the > 0 rule")
}

func TestSetOverride_EmptyReasonCheckedBeforeValue(t *testing.T) {
	svc, _, _ := newOverrideService()
	_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit,
		Value: i64ptr(0), Reason: "", SetBy: uuid.New(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrReasonRequired))
}

// ── RecordDrawdown: invalid_period_start ───────────────────────────────────

// newAddonServiceFailingRepos wires repositories that fail on any call, so a
// validation error proves the check ran before any DB access.
func newAddonServiceFailingRepos() *service.AddonService {
	addons := newAddonRepo()
	addons.listActiveErr = errors.New("db touched: list active addons")
	addons.listErr = errors.New("db touched: list addons")
	addons.getErr = errors.New("db touched: get addon")
	drawdowns := newDrawdownRepo()
	drawdowns.getErr = errors.New("db touched: get drawdown")
	drawdowns.insertErr = errors.New("db touched: insert drawdown")
	effectSvc := service.NewEffectiveSetService(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(),
		&fakeCatalogSvc{}, &fakeIAMClient{}, nil, newTxRunner()).WithLogger(port.NopLogger{})
	return service.NewAddonService(addons, drawdowns, newShortfallRepo(), effectSvc, newTxRunner()).WithLogger(port.NopLogger{})
}

func TestRecordDrawdown_ZeroPeriodStart_StillRequiredMessage(t *testing.T) {
	svc := newAddonServiceFailingRepos()
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 1000,
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidPeriodStart))
	assert.Contains(t, err.Error(), "period_start is required")
}
