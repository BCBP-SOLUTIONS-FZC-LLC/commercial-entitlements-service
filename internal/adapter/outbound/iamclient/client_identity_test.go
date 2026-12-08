package iamclient

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// D-027 (header part): Core I-17 and Catalog CAT-I2/CAT-I2a answer 401
// without x-user-id / x-tenant-id and 403 without the commercial-system role
// in x-tenant-roles. Catalog calls are cross-tenant and send the nil UUID as
// x-tenant-id, as iam-audit-log and bff-signup do.

const wantNilTenant = "00000000-0000-0000-0000-000000000000"

func assertServiceIdentity(t *testing.T, h http.Header, wantTenant string) {
	t.Helper()
	assert.Equal(t, "commercial-system", h.Get("x-user-id"))
	assert.Equal(t, "commercial-system", h.Get("x-tenant-roles"))
	assert.Equal(t, wantTenant, h.Get("x-tenant-id"))
}

func TestFetchTenantSubscription_SendsServiceIdentityHeaders(t *testing.T) {
	tenantID := uuid.New()
	var seen http.Header
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		assert.Equal(t, "/api/v1/internal/tenants/"+tenantID.String()+"/plan-context", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tenant_id": tenantID, "plan": "pro", "status": "active",
			"feature_flags": map[string]any{"sso": true}, "record_version": 7,
		})
	}))

	sub, err := c.FetchTenantSubscription(context.Background(), tenantID)
	require.NoError(t, err)
	assertServiceIdentity(t, seen, tenantID.String())

	// The response still decodes as before.
	assert.Equal(t, tenantID, sub.TenantID)
	assert.Equal(t, "pro", sub.PlanCode)
	assert.Equal(t, "active", sub.State)
	assert.Equal(t, map[string]any{"sso": true}, sub.FeatureFlags)
	assert.Equal(t, int64(7), sub.RecordVersion)
}

func TestFetchAllPlans_SendsServiceIdentityHeaders(t *testing.T) {
	var seen http.Header
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		assert.Equal(t, "/api/v1/internal/plans", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"plans":           []domain.Plan{{Code: "pro", CustomBranding: "logo"}, {Code: "starter"}},
			"record_versions": map[string]int{"pro": 3, "starter": 1},
		})
	}))

	plans, err := c.FetchAllPlans(context.Background())
	require.NoError(t, err)
	assertServiceIdentity(t, seen, wantNilTenant)

	// The response still decodes as before.
	require.Len(t, plans, 2)
	assert.Equal(t, "pro", plans[0].Code)
	assert.Equal(t, "logo", plans[0].CustomBranding)
	assert.Equal(t, "starter", plans[1].Code)
}

func TestFetchPlan_SendsServiceIdentityHeaders(t *testing.T) {
	var seen http.Header
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		assert.Equal(t, "/api/v1/internal/plans/pro", r.URL.Path) // CAT-I2a single-plan route
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(domain.Plan{Code: "pro", ModelTier: "advanced", CustomBranding: "logo"})
	}))

	plan, err := c.FetchPlan(context.Background(), "pro")
	require.NoError(t, err)
	assertServiceIdentity(t, seen, wantNilTenant)

	// The response still decodes as before.
	assert.Equal(t, "pro", plan.Code)
	assert.Equal(t, "advanced", plan.ModelTier)
	assert.Equal(t, "logo", plan.CustomBranding)
}

// The cross-tenant constant is exactly uuid.Nil, which Catalog parses as a UUID.
func TestNilTenantID_IsUUIDNil(t *testing.T) {
	assert.Equal(t, uuid.Nil.String(), nilTenantID)
}
