package unit_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// D-035: LLD ENT-O5 — `add` inserts a quota_addons row with
// expires_at = now() + 12 months (calendar months).

func TestF1_AddAddon_NoExpiry_DefaultsToCreatedPlus12Months(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	a, err := svc.AddAddon(context.Background(), port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1000, GrantedBy: uuid.New(), Reason: "operator grant",
	})
	require.NoError(t, err)
	require.NotNil(t, a.ExpiresAt, "a new operator pack must not be no-expiry")
	assert.True(t, a.ExpiresAt.Equal(a.CreatedAt.AddDate(0, 12, 0)),
		"expires_at %s must be created_at %s + 12 calendar months", a.ExpiresAt, a.CreatedAt)

	stored, err := addons.GetByID(context.Background(), a.ID)
	require.NoError(t, err)
	require.NotNil(t, stored.ExpiresAt, "the stored row must carry the expiry")
	assert.True(t, stored.ExpiresAt.Equal(a.CreatedAt.AddDate(0, 12, 0)))
}
