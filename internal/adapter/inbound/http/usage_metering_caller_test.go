package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// UM-OQ-3: ENT-I3 (a write) is admitted only for Usage & Metering's mTLS
// principal, as Billing's principal is checked for ENT-I1 (B-2).

const testUMPrincipal = "cluster.local/ns/commercial/sa/commercial-usage-metering"

const umXFCC = `By=spiffe://cluster.local/ns/commercial/sa/commercial-entitlements;` +
	`Hash=abc123;Subject="";URI=spiffe://cluster.local/ns/commercial/sa/commercial-usage-metering`

const otherCommercialXFCC = `By=spiffe://cluster.local/ns/commercial/sa/commercial-entitlements;` +
	`URI=spiffe://cluster.local/ns/commercial/sa/commercial-workflow-execution`

func umRouter(umPrincipal string) *Router {
	return NewRouter(RouterConfig{
		GinConfig:              gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"},
		EntitlementHandler:     NewEntitlementHandler(&fakeEffectiveSvc{}),
		OverrideHandler:        NewOverrideHandler(&fakeOverrideSvc{}, &fakeEffectiveSvc{}),
		AddonHandler:           NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:       NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:           NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:           NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:               &fakePinger{},
		Cache:                  &fakePinger{},
		Outbox:                 &fakePinger{},
		BillingPrincipal:       testBillingPrincipal,
		UsageMeteringPrincipal: umPrincipal,
	})
}

func drawdownRequest(xfcc, token string) *http.Request {
	body := `{"request_id":"` + uuid.NewString() + `","limit_key":"llm_token_quota_monthly","tokens":100}`
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements/drawdown", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-user-id", uuid.NewString())   // D-016 identity (merge)
	req.Header.Set("x-tenant-id", uuid.NewString()) // D-016 identity (merge)
	if xfcc != "" {
		req.Header.Set(headerXFCC, xfcc)
	}
	if token != "" {
		req.Header.Set(headerServiceToken, token)
	}
	return req
}

func serve(r *Router, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, req)
	return w
}

func TestENTI3_UsageMeteringPrincipal_Admitted(t *testing.T) {
	for name, token := range map[string]string{"principal only": "", "principal and token": "t"} {
		w := serve(umRouter(testUMPrincipal), drawdownRequest(umXFCC, token))
		assert.NotEqual(t, http.StatusUnauthorized, w.Code, name)
		assert.NotEqual(t, http.StatusForbidden, w.Code, name)
	}
}

// The UM-OQ-3 "done when": a caller without the principal gets 403 on ENT-I3,
// even when it sends x-service-token.
func TestENTI3_TokenWithoutPrincipal_403(t *testing.T) {
	w := serve(umRouter(testUMPrincipal), drawdownRequest("", "t"))
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}

func TestENTI3_OtherPrincipalWithToken_403(t *testing.T) {
	w := serve(umRouter(testUMPrincipal), drawdownRequest(otherCommercialXFCC, "t"))
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}

// Only the last (verified) XFCC element counts.
func TestENTI3_ForgedEarlierElement_403(t *testing.T) {
	xfcc := `URI=spiffe://cluster.local/ns/commercial/sa/commercial-usage-metering,` + otherCommercialXFCC
	w := serve(umRouter(testUMPrincipal), drawdownRequest(xfcc, "t"))
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}

func TestENTI3_NoPrincipalNoToken_401(t *testing.T) {
	w := serve(umRouter(testUMPrincipal), drawdownRequest("", ""))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// Billing stays confined to GET ENT-I1 (billingReadOnly runs first).
func TestENTI3_BillingPrincipal_403(t *testing.T) {
	w := serve(umRouter(testUMPrincipal), drawdownRequest(billingXFCC, ""))
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// Unset principal (local dev, no mesh): ENT-I3 keeps its previous admission.
func TestENTI3_PrincipalUnset_TokenAdmitted(t *testing.T) {
	w := serve(umRouter(""), drawdownRequest("", "t"))
	assert.NotEqual(t, http.StatusUnauthorized, w.Code)
	assert.NotEqual(t, http.StatusForbidden, w.Code)
}

// Usage & Metering's principal also reads ENT-I1 without a token; the ENT-I3
// restriction does not spill onto other internal routes for token callers.
func TestUsageMeteringPrincipal_OtherInternalRoutes(t *testing.T) {
	r := umRouter(testUMPrincipal)
	tenant := uuid.NewString()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/tenants/"+tenant+"/entitlements", nil)
	req.Header.Set(headerXFCC, umXFCC)
	req.Header.Set("x-user-id", uuid.NewString())   // D-016 identity (merge)
	req.Header.Set("x-tenant-id", uuid.NewString()) // D-016 identity (merge)
	assert.Equal(t, http.StatusOK, serve(r, req).Code)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/internal/tenants/"+tenant+"/plans/current", nil)
	req.Header.Set(headerServiceToken, "t")
	req.Header.Set("x-user-id", uuid.NewString())   // D-016 identity (merge)
	req.Header.Set("x-tenant-id", uuid.NewString()) // D-016 identity (merge)
	w := serve(r, req)
	assert.NotEqual(t, http.StatusUnauthorized, w.Code)
	assert.NotEqual(t, http.StatusForbidden, w.Code)
}

// An encoded slash misses Istio's suffix match (BASE normalisation keeps %2F);
// the router must not decode it into ENT-I3.
func TestENTI3_EncodedSlash_NotRouted(t *testing.T) {
	for _, um := range []string{testUMPrincipal, ""} {
		req := httptest.NewRequest(http.MethodPost,
			"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements%2Fdrawdown", strings.NewReader(`{}`))
		req.Header.Set(headerServiceToken, "t")
		req.Header.Set(headerXFCC, otherCommercialXFCC)
		assert.Equal(t, http.StatusNotFound, serve(umRouter(um), req).Code, "principal %q", um)
	}
}

// A known route with an unsupported method answers 405 as a problem (the
// P7-ERR-003 e2e case); an unknown path, including an encoded-slash variant
// of ENT-I3, still answers 404.
func TestRouter_MethodNotAllowed(t *testing.T) {
	r := umRouter(testUMPrincipal)
	tenant := uuid.NewString()

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/internal/tenants/"+tenant+"/entitlements", nil)
	req.Header.Set(headerServiceToken, "t")
	w := serve(r, req)
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/problem+json")
	assert.Contains(t, w.Header().Get("Allow"), http.MethodGet)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/internal/tenants/"+tenant+"/no-such-route", nil)
	req.Header.Set(headerServiceToken, "t")
	assert.Equal(t, http.StatusNotFound, serve(r, req).Code)
}
