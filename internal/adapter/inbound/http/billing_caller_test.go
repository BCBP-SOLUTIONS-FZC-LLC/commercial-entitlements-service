package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// B-2 (F-1, F-2, BL-OQ-28): Billing calls ENT-I1 with its mesh identity and
// the CD-19 headers, never x-service-token / x-service-name.

const testBillingPrincipal = "cluster.local/ns/billing/sa/commercial-billing"

// billingXFCC is the header Istio's sidecar forwards for a Billing request:
// the verified peer is the last element.
const billingXFCC = `By=spiffe://cluster.local/ns/commercial/sa/commercial-entitlements;` +
	`Hash=abc123;Subject="";URI=spiffe://cluster.local/ns/billing/sa/commercial-billing`

func billingRouter() *Router {
	return NewRouter(RouterConfig{
		GinConfig:          gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"},
		EntitlementHandler: NewEntitlementHandler(&fakeEffectiveSvc{}),
		OverrideHandler:    NewOverrideHandler(&fakeOverrideSvc{}),
		AddonHandler:       NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:       NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:           &fakePinger{},
		Cache:              &fakePinger{},
		Outbox:             &fakePinger{},
		BillingPrincipal:   testBillingPrincipal,
	})
}

// billingRequest builds a request exactly as Billing sends it
// (internal/adapters/httpx/call.go): CD-19 headers, no service token.
func billingRequest(method, path, xfcc string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(""))
	req.Header.Set("x-user-id", uuid.NewString())
	req.Header.Set("x-tenant-id", uuid.NewString())
	req.Header.Set("x-tenant-roles", "tenant_admin")
	if xfcc != "" {
		req.Header.Set(headerXFCC, xfcc)
	}
	return req
}

func TestBillingPrincipal_ENTI1_200(t *testing.T) {
	w := httptest.NewRecorder()
	billingRouter().Handler().ServeHTTP(w, billingRequest(http.MethodGet,
		"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", billingXFCC))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestBillingPrincipal_OtherInternalRoutes_403(t *testing.T) {
	tenant := uuid.NewString()
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/recompute"}, // ENT-I1b
		{http.MethodGet, "/api/v1/internal/tenants/" + tenant + "/plans/current"},           // ENT-I2
		{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/drawdown"},  // ENT-I3
	} {
		w := httptest.NewRecorder()
		billingRouter().Handler().ServeHTTP(w, billingRequest(tc.method, tc.path, billingXFCC))
		assert.Equal(t, http.StatusForbidden, w.Code, "%s %s", tc.method, tc.path)
	}
}

func TestBillingPrincipal_Absent_Rejected(t *testing.T) {
	w := httptest.NewRecorder()
	billingRouter().Handler().ServeHTTP(w, billingRequest(http.MethodGet,
		"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", ""))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestBillingPrincipal_OtherPrincipal_Rejected(t *testing.T) {
	xfcc := `By=spiffe://cluster.local/ns/commercial/sa/commercial-entitlements;URI=spiffe://cluster.local/ns/other/sa/intruder`
	w := httptest.NewRecorder()
	billingRouter().Handler().ServeHTTP(w, billingRequest(http.MethodGet,
		"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", xfcc))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// A forged Billing element followed by the sidecar's real one: only the last
// (verified) element counts.
func TestBillingPrincipal_ForgedEarlierElement_Ignored(t *testing.T) {
	xfcc := `URI=spiffe://cluster.local/ns/billing/sa/commercial-billing,` +
		`By=spiffe://cluster.local/ns/commercial/sa/commercial-entitlements;URI=spiffe://cluster.local/ns/other/sa/intruder`
	w := httptest.NewRecorder()
	billingRouter().Handler().ServeHTTP(w, billingRequest(http.MethodGet,
		"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", xfcc))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestBillingPrincipal_Disabled_NotAdmitted(t *testing.T) {
	r := buildTestRouter(DocsConfig{}) // BillingPrincipal empty
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, billingRequest(http.MethodGet,
		"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", billingXFCC))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// x-service-token callers keep full internal access.
func TestServiceTokenCaller_InternalRoutes_Unaffected(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/tenants/"+uuid.NewString()+"/plans/current", nil)
	req.Header.Set(headerServiceToken, "t")
	w := httptest.NewRecorder()
	billingRouter().Handler().ServeHTTP(w, req)
	assert.NotEqual(t, http.StatusUnauthorized, w.Code)
	assert.NotEqual(t, http.StatusForbidden, w.Code)
}

func TestPrincipalFromXFCC(t *testing.T) {
	for in, want := range map[string]string{
		"":                           "",
		"Hash=abc;Subject=\"\"":      "",
		billingXFCC:                  testBillingPrincipal,
		`uri="spiffe://a/ns/b/sa/c"`: "a/ns/b/sa/c",
		"URI=spiffe://x/ns/y/sa/z,By=b;URI=spiffe://cluster.local/ns/billing/sa/commercial-billing": testBillingPrincipal,
	} {
		assert.Equal(t, want, principalFromXFCC(in), in)
	}
}

// ENT-D16: listings expose refunded and consumed quantities and removability;
// total_tokens is the original purchased quantity.
func TestAddonToResponse_RefundedConsumedRemovable(t *testing.T) {
	a := &domain.QuotaAddon{ID: uuid.New(), TotalTokens: 10_000, RemainingTokens: 5_000, RefundedTokens: 2_000,
		Status: domain.AddonStatusActive}
	r := addonToResponse(a)
	assert.Equal(t, int64(10_000), r.TotalTokens)
	assert.Equal(t, int64(2_000), r.RefundedTokens)
	assert.Equal(t, int64(3_000), r.ConsumedTokens)
	assert.False(t, r.Removable)

	undrawn := &domain.QuotaAddon{TotalTokens: 10_000, RemainingTokens: 8_000, RefundedTokens: 2_000, Status: domain.AddonStatusActive}
	assert.True(t, addonToResponse(undrawn).Removable)

	refunded := &domain.QuotaAddon{TotalTokens: 10_000, RefundedTokens: 10_000, Status: domain.AddonStatusRefunded}
	rr := addonToResponse(refunded)
	assert.Equal(t, "refunded", rr.Status)
	assert.Equal(t, int64(0), rr.ConsumedTokens)
	assert.False(t, rr.Removable)
}

// EN-4 / UM-5: ENT-I1 reports limits.llm_token_quota_monthly.addon_balance,
// included in value, omitted when 0, absent when value is null and on every
// other key.
func TestEffectiveSetToResponse_AddonBalance(t *testing.T) {
	total, api := int64(6_000_000), int64(50_500)
	es := &domain.EffectiveSet{Limits: map[domain.LimitKey]domain.LimitValue{
		domain.LimitKeyLLMTokenQuotaMonthly:    {Value: &total, AddonBalance: 1_000_000},
		domain.LimitKeyAPIRequestBudgetMonthly: {Value: &api},
		domain.LimitKeyTenderLimit:             {Value: nil, AddonBalance: 5}, // defensive: never on null
	}}
	raw, err := json.Marshal(effectiveSetToResponse(es))
	require.NoError(t, err)
	var got struct {
		Limits map[string]map[string]any `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, map[string]any{"value": float64(6_000_000), "addon_balance": float64(1_000_000)}, got.Limits["llm_token_quota_monthly"])
	assert.Equal(t, map[string]any{"value": float64(50_500)}, got.Limits["api_request_budget_monthly"])
	assert.Equal(t, map[string]any{"value": nil}, got.Limits["tender_limit"])

	es.Limits[domain.LimitKeyLLMTokenQuotaMonthly] = domain.LimitValue{Value: &total}
	raw, err = json.Marshal(effectiveSetToResponse(es))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.NotContains(t, got.Limits["llm_token_quota_monthly"], "addon_balance", "omitted when 0")
}

// Contract with Usage & Metering (their LLD §8.4, §18.1.1): an ENT-I1 404 for
// a tenant without a snapshot carries errorCode NOT_FOUND; a client bug (wrong
// path or method) carries ROUTE_NOT_FOUND or METHOD_NOT_ALLOWED. They treat
// only NOT_FOUND as "unknown tenant".
func TestENTI1_ErrorCodesOnTheWire(t *testing.T) {
	r := NewRouter(RouterConfig{
		GinConfig:          gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"},
		EntitlementHandler: NewEntitlementHandler(&fakeEffectiveSvc{getEffErr: domain.NewError(domain.ErrSnapshotNotFound, "no entitlement snapshot for tenant")}),
		OverrideHandler:    NewOverrideHandler(&fakeOverrideSvc{}),
		AddonHandler:       NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:       NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:           &fakePinger{}, Cache: &fakePinger{}, Outbox: &fakePinger{},
	})
	tenant := uuid.NewString()
	for _, tc := range []struct {
		method, path string
		status       int
		code         string
	}{
		{http.MethodGet, "/api/v1/internal/tenants/" + tenant + "/entitlements", http.StatusNotFound, "NOT_FOUND"},
		{http.MethodGet, "/api/v1/internal/tenants/" + tenant + "/entitlementz", http.StatusNotFound, "ROUTE_NOT_FOUND"},
		{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements", http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set(headerServiceToken, "t")
		w := httptest.NewRecorder()
		r.Handler().ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.path)
		var p struct {
			ErrorCode string `json:"errorCode"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))
		assert.Equal(t, tc.code, p.ErrorCode, "%s %s", tc.method, tc.path)
	}
}

// C-COM-6: ENT-I1 carries the plan's branding enum as custom_branding, passed
// through unchanged (not a derived boolean).
func TestEffectiveSetToResponse_CustomBranding(t *testing.T) {
	for _, level := range []string{"none", "logo"} {
		raw, err := json.Marshal(effectiveSetToResponse(&domain.EffectiveSet{CustomBranding: level}))
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, json.Unmarshal(raw, &got))
		assert.Equal(t, level, got["custom_branding"])
	}
}

// An effective set cached before 000014 (or a snapshot without the value)
// must answer "none", never "": consumers treat anything but "none" as branded.
func TestEffectiveSetToResponse_CustomBrandingEmptyIsNone(t *testing.T) {
	assert.Equal(t, "none", effectiveSetToResponse(&domain.EffectiveSet{}).CustomBranding)
	assert.Equal(t, "logo", effectiveSetToResponse(&domain.EffectiveSet{CustomBranding: "logo"}).CustomBranding)
}
