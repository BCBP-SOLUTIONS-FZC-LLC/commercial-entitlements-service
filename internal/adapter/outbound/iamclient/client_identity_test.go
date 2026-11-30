package iamclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// D-027: I-17 and CAT-I2 reject calls without the service identity headers.
// CAT-I2 is cross-tenant; like iam-org-membership and iam-audit-log it gets
// uuid.Nil as x-tenant-id.

const nilTenantHeader = "00000000-0000-0000-0000-000000000000"

func assertServiceIdentity(t *testing.T, h http.Header, wantTenant string) {
	t.Helper()
	assert.Equal(t, "commercial-system", h.Get("x-user-id"))
	assert.Equal(t, "commercial-system", h.Get("x-tenant-roles"))
	assert.Equal(t, wantTenant, h.Get("x-tenant-id"))
}

func assertDomainCode(t *testing.T, err error, want error) {
	t.Helper()
	require.Error(t, err)
	var de *domain.DomainError
	require.True(t, errors.As(err, &de), "want *domain.DomainError, got %T: %v", err, err)
	assert.Equal(t, want.Error(), de.Code)
	assert.ErrorIs(t, err, want)
}

func plansHandler(t *testing.T, seen *http.Header, plans ...domain.Plan) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = r.Header.Clone()
		assert.Equal(t, "/api/v1/internal/plans", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"plans": plans, "record_versions": map[string]int{}})
	})
}

// ── D1: identity headers on all three calls ─────────────────────────────────

func TestFetchTenantSubscription_SendsServiceIdentityHeaders(t *testing.T) {
	tenantID := uuid.New()
	var seen http.Header
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		_ = json.NewEncoder(w).Encode(map[string]any{"tenant_id": tenantID, "plan": "pro", "status": "active"})
	}))
	_, err := c.FetchTenantSubscription(context.Background(), tenantID)
	require.NoError(t, err)
	assertServiceIdentity(t, seen, tenantID.String())
}

func TestFetchAllPlans_SendsServiceIdentityHeaders(t *testing.T) {
	var seen http.Header
	c := newTestClient(t, plansHandler(t, &seen, domain.Plan{Code: "pro"}))
	_, err := c.FetchAllPlans(context.Background())
	require.NoError(t, err)
	assertServiceIdentity(t, seen, nilTenantHeader)
}

func TestFetchPlan_SendsServiceIdentityHeaders(t *testing.T) {
	var seen http.Header
	c := newTestClient(t, plansHandler(t, &seen, domain.Plan{Code: "pro"}))
	_, err := c.FetchPlan(context.Background(), "pro")
	require.NoError(t, err)
	assertServiceIdentity(t, seen, nilTenantHeader)
}

// ── D2: FetchPlan uses the bulk CAT-I2 route ────────────────────────────────

func TestFetchPlan_PicksCodeFromBulkRoute(t *testing.T) {
	var seen http.Header
	c := newTestClient(t, plansHandler(t, &seen,
		domain.Plan{Code: "starter", ModelTier: "basic"},
		domain.Plan{Code: "pro", ModelTier: "standard"},
	))
	got, err := c.FetchPlan(context.Background(), "pro")
	require.NoError(t, err)
	assert.Equal(t, "pro", got.Code)
	assert.Equal(t, "standard", got.ModelTier)
}

func TestFetchPlan_CodeMissingFromBulk_ReturnsPlanNotFound(t *testing.T) {
	var seen http.Header
	c := newTestClient(t, plansHandler(t, &seen, domain.Plan{Code: "starter"}))
	_, err := c.FetchPlan(context.Background(), "enterprise")
	assertDomainCode(t, err, domain.ErrPlanNotFound)
}

// ── D3: upstream status mapping onto existing domain codes ──────────────────

// Only Core's own TENANT_NOT_FOUND problem means the tenant is gone; any
// other 404 (wrong base URL, route, mesh) stays retryable as upstream_unavailable.
func TestFetchTenantSubscription_404_DomainErrors(t *testing.T) {
	t.Run("Core TENANT_NOT_FOUND problem is tenant_not_found", func(t *testing.T) {
		c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"type":"about:blank","title":"Not Found","status":404,"errorCode":"TENANT_NOT_FOUND"}`))
		}))
		_, err := c.FetchTenantSubscription(context.Background(), uuid.New())
		assertDomainCode(t, err, domain.ErrTenantNotFound)
	})
	t.Run("bare 404 is upstream_unavailable", func(t *testing.T) {
		c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		_, err := c.FetchTenantSubscription(context.Background(), uuid.New())
		assertDomainCode(t, err, domain.ErrUpstreamUnavailable)
		assert.NotErrorIs(t, err, domain.ErrTenantNotFound)
	})
}

func TestFetchTenantSubscription_UpstreamFailures_AreUpstreamUnavailable(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		_, err := c.FetchTenantSubscription(context.Background(), uuid.New())
		assertDomainCode(t, err, domain.ErrUpstreamUnavailable)
		assert.Contains(t, err.Error(), "unexpected status")
	}
}

func TestFetchTenantSubscription_TransportError_IsUpstreamUnavailable(t *testing.T) {
	c := NewWithConfig("http://127.0.0.1:1", "http://127.0.0.1:1", nopIAMLogger{})
	_, err := c.FetchTenantSubscription(context.Background(), uuid.New())
	assertDomainCode(t, err, domain.ErrUpstreamUnavailable)
}

func TestFetchTenantSubscription_BadBody_IsUpstreamUnavailable(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`bad`))
	}))
	_, err := c.FetchTenantSubscription(context.Background(), uuid.New())
	assertDomainCode(t, err, domain.ErrUpstreamUnavailable)
}

func TestFetchAllPlans_UpstreamFailures_AreUpstreamUnavailable(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusInternalServerError} {
		c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		_, err := c.FetchAllPlans(context.Background())
		assertDomainCode(t, err, domain.ErrUpstreamUnavailable)
	}
}

func TestFetchPlan_UpstreamFailures_AreUpstreamUnavailable(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))
		_, err := c.FetchPlan(context.Background(), "pro")
		assertDomainCode(t, err, domain.ErrUpstreamUnavailable)
	}
}

func TestFetchPlan_TransportError_IsUpstreamUnavailable(t *testing.T) {
	c := NewWithConfig("http://127.0.0.1:1", "http://127.0.0.1:1", nopIAMLogger{})
	_, err := c.FetchPlan(context.Background(), "pro")
	assertDomainCode(t, err, domain.ErrUpstreamUnavailable)
}
