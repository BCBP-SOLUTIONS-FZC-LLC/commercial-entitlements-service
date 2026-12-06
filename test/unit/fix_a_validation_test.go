package unit_test

// Fix A (D-029, D-032, D-033): service-level validation for subscription and
// trial overrides, judged against LLD §17.
//   - api_rate_limit_rps with value null → 400 rps_cannot_be_unlimited (ENT-O1/O4)
//   - DELETE of a trial override that does not exist → 404 TRIAL_OVERRIDE_NOT_FOUND (ENT-O4 DELETE)

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

func requireDomainCode(t *testing.T, err error, sentinel error) {
	t.Helper()
	require.Error(t, err)
	assert.True(t, errors.Is(err, sentinel), "want %v, got %v", sentinel, err)
	var de *domain.DomainError
	require.True(t, errors.As(err, &de), "want a DomainError, got %T: %v", err, err)
	assert.Equal(t, sentinel.Error(), de.Code)
}

// ── A1 (D-029): subscription override ────────────────────────────────────

func TestFixA_SetOverride_RPSNull_RPSCannotBeUnlimited(t *testing.T) {
	svc, overrides, _ := newOverrideService()
	tenantID := uuid.New()
	_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyAPIRateLimitRPS,
		Value: nil, Reason: "qa rps unlimited", SetBy: uuid.New(),
	})
	requireDomainCode(t, err, domain.ErrRPSCannotBeUnlimited)
	_, getErr := overrides.Get(context.Background(), tenantID, domain.LimitKeyAPIRateLimitRPS)
	assert.Error(t, getErr, "nothing may be written")
}

func TestFixA_SetOverride_RPSNonNull_StillAllowed(t *testing.T) {
	svc, _, _ := newOverrideService()
	ov, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyAPIRateLimitRPS,
		Value: i64ptr(50), Reason: "qa rps 50", SetBy: uuid.New(),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(50), *ov.Value)
}

func TestFixA_SetOverride_OtherKeysNull_StillAllowed(t *testing.T) {
	for _, key := range []domain.LimitKey{
		domain.LimitKeyLLMTokenQuotaMonthly, domain.LimitKeyAPIRequestBudgetMonthly,
		domain.LimitKeyWorkflowTemplateLimit, domain.LimitKeyTenderLimit,
	} {
		svc, _, _ := newOverrideService()
		_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
			TenantID: uuid.New(), LimitKey: key, Value: nil, Reason: "qa unlimited", SetBy: uuid.New(),
		})
		assert.NoError(t, err, "%s: null (unlimited) stays allowed", key)
	}
}

// ── A2 (D-032): trial override ───────────────────────────────────────────

func TestFixA_SetTrialOverride_RPSNull_RPSCannotBeUnlimited(t *testing.T) {
	svc, trials, _ := newTrialService()
	tenantID := uuid.New()
	_, err := svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyAPIRateLimitRPS, Value: nil, SetBy: uuid.New(),
	})
	requireDomainCode(t, err, domain.ErrRPSCannotBeUnlimited)
	_, getErr := trials.GetOverride(context.Background(), tenantID, domain.LimitKeyAPIRateLimitRPS)
	assert.Error(t, getErr, "nothing may be written")
}

func TestFixA_SetTrialOverride_OtherKeysNull_StillAllowed(t *testing.T) {
	for _, key := range []domain.LimitKey{
		domain.LimitKeyLLMTokenQuotaMonthly, domain.LimitKeyAPIRequestBudgetMonthly,
		domain.LimitKeyWorkflowTemplateLimit, domain.LimitKeyTenderLimit,
	} {
		svc, _, _ := newTrialService()
		_, err := svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
			TenantID: uuid.New(), LimitKey: key, Value: nil, SetBy: uuid.New(),
		})
		assert.NoError(t, err, "%s: null (unlimited) stays allowed", key)
	}
}

// ── A3 (D-033): trial override DELETE of a missing key ───────────────────

func TestFixA_RemoveTrialOverride_Missing_OverrideNotFound(t *testing.T) {
	svc, _, _ := newTrialService()
	err := svc.RemoveTrialOverride(context.Background(), port.RemoveTrialOverrideRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit,
	})
	requireDomainCode(t, err, domain.ErrTrialOverrideNotFound)
}

func TestFixA_RemoveTrialOverride_Existing_StillRemoved(t *testing.T) {
	svc, trials, _ := newTrialService()
	tenantID := uuid.New()
	_, err := svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(5), SetBy: uuid.New(),
	})
	require.NoError(t, err)
	require.NoError(t, svc.RemoveTrialOverride(context.Background(), port.RemoveTrialOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit,
	}))
	_, getErr := trials.GetOverride(context.Background(), tenantID, domain.LimitKeyTenderLimit)
	assert.True(t, errors.Is(getErr, domain.ErrTrialOverrideNotFound))
}

// ── ENT-O4: trial override value must be > 0 (TEO-3, §17 invalid_value) ──

func TestB6_SetTrialOverride_NonPositive_InvalidValue_NothingWritten(t *testing.T) {
	for _, v := range []int64{0, -5} {
		svc, trials, _ := newTrialService()
		tenantID := uuid.New()
		_, err := svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
			TenantID: tenantID, LimitKey: domain.LimitKeyWorkflowTemplateLimit, Value: i64ptr(v), SetBy: uuid.New(),
		})
		requireDomainCode(t, err, domain.ErrInvalidValue)
		_, getErr := trials.GetOverride(context.Background(), tenantID, domain.LimitKeyWorkflowTemplateLimit)
		assert.True(t, errors.Is(getErr, domain.ErrTrialOverrideNotFound), "value %d: nothing may be written", v)
	}
}

func TestB6_SetTrialOverride_PositiveAndNull_StillAllowed(t *testing.T) {
	svc, _, _ := newTrialService()
	for _, v := range []*int64{i64ptr(1), nil} {
		_, err := svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
			TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit, Value: v, SetBy: uuid.New(),
		})
		assert.NoError(t, err)
	}
}

func TestB6_SetTrialOverride_AboveCap_InvalidValue_CapItselfAllowed(t *testing.T) {
	svc, trials, _ := newTrialService()
	tenantID := uuid.New()
	_, err := svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(domain.MaxOverrideValue + 1), SetBy: uuid.New(),
	})
	requireDomainCode(t, err, domain.ErrInvalidValue)
	_, getErr := trials.GetOverride(context.Background(), tenantID, domain.LimitKeyTenderLimit)
	assert.True(t, errors.Is(getErr, domain.ErrTrialOverrideNotFound), "nothing may be written")

	_, err = svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(domain.MaxOverrideValue), SetBy: uuid.New(),
	})
	assert.NoError(t, err, "2^53-1 itself is allowed")
}
