package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// ENT-I1 read callers (Helm readCallers, ENT_I1_READ_PRINCIPALS): the AI
// team's Retrieval and Generation API (C-1), Workflow Definition (W-3) and
// Execution (W-4). Each is admitted by its mTLS principal and confined to
// GET ENT-I1, like Billing.

// testAIPrincipal is in the AI team's proposed namespace (pending Platform).
const (
	testNotificationRouter     = "cluster.local/ns/notification/sa/notification-router"
	testNotificationDispatcher = "cluster.local/ns/notification/sa/notification-dispatcher"
)

const testAIPrincipal = "cluster.local/ns/llm-rag/sa/llm-retrieval-generation"

func xfccFor(principal string) string {
	return `By=spiffe://cluster.local/ns/commercial/sa/commercial-entitlements;Hash=abc;Subject="";URI=spiffe://` + principal
}

func readCallersRouter() *Router {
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
		ReadPrincipals: []string{testAIPrincipal, "", "cluster.local/ns/workflow-app/sa/workflow-execution-service-api",
			testNotificationRouter, testNotificationDispatcher},
	})
}

// readRequest builds a request as the AI team sends it (C-1 reply §4):
// x-request-id and x-tenant-id only, no user identity, no service token.
func readRequest(method, path, principal string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(""))
	req.Header.Set("x-request-id", uuid.NewString())
	req.Header.Set("x-tenant-id", uuid.NewString())
	if principal != "" {
		req.Header.Set(headerXFCC, xfccFor(principal))
	}
	return req
}

func TestReadCaller_ENTI1_200(t *testing.T) {
	for _, p := range []string{testAIPrincipal, "cluster.local/ns/workflow-app/sa/workflow-execution-service-api"} {
		w := httptest.NewRecorder()
		readCallersRouter().Handler().ServeHTTP(w, readRequest(http.MethodGet,
			"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", p))
		assert.Equal(t, http.StatusOK, w.Code, "%s: %s", p, w.Body.String())
	}
}

func TestReadCaller_OtherInternalRoutes_403(t *testing.T) {
	tenant := uuid.NewString()
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/recompute"}, // ENT-I1b
		{http.MethodGet, "/api/v1/internal/tenants/" + tenant + "/plans/current"},           // ENT-I2
		{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/drawdown"},  // ENT-I3
	} {
		w := httptest.NewRecorder()
		readCallersRouter().Handler().ServeHTTP(w, readRequest(tc.method, tc.path, testAIPrincipal))
		assert.Equal(t, http.StatusForbidden, w.Code, "%s %s", tc.method, tc.path)
	}
}

func TestReadCaller_UnknownOrMissingPrincipal_401(t *testing.T) {
	path := "/api/v1/internal/tenants/" + uuid.NewString() + "/entitlements"
	// The withdrawn tender-app principal is no longer the AI team's.
	for _, p := range []string{"cluster.local/ns/tender-app/sa/tender-service", "cluster.local/ns/tender-app/sa/llm-retrieval-generation", ""} {
		w := httptest.NewRecorder()
		readCallersRouter().Handler().ServeHTTP(w, readRequest(http.MethodGet, path, p))
		assert.Equal(t, http.StatusUnauthorized, w.Code, "principal %q", p)
	}
}

// The contract says feature_flags is never null (LLD §5.2): callers treat a
// non-array as unreadable and fall back.
func TestENTI1_FeatureFlagsNeverNull(t *testing.T) {
	w := httptest.NewRecorder()
	readCallersRouter().Handler().ServeHTTP(w, readRequest(http.MethodGet,
		"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", testAIPrincipal))
	require.Equal(t, http.StatusOK, w.Code)
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.JSONEq(t, `[]`, string(body["feature_flags"]))
}

// Notification (C-COM-3): Router and Dispatcher read ENT-I1 by tenant ID with
// no user identity, and are confined to that one route.
func TestReadCaller_Notification_ENTI1_200(t *testing.T) {
	for _, p := range []string{testNotificationRouter, testNotificationDispatcher} {
		w := httptest.NewRecorder()
		readCallersRouter().Handler().ServeHTTP(w, readRequest(http.MethodGet,
			"/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", p))
		assert.Equal(t, http.StatusOK, w.Code, "%s: %s", p, w.Body.String())
	}
}

func TestReadCaller_Notification_OtherInternalRoutes_403(t *testing.T) {
	tenant := uuid.NewString()
	for _, p := range []string{testNotificationRouter, testNotificationDispatcher} {
		for _, tc := range []struct{ method, path string }{
			{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/recompute"},
			{http.MethodGet, "/api/v1/internal/tenants/" + tenant + "/plans/current"},
			{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/drawdown"},
		} {
			w := httptest.NewRecorder()
			readCallersRouter().Handler().ServeHTTP(w, readRequest(tc.method, tc.path, p))
			assert.Equal(t, http.StatusForbidden, w.Code, "%s %s %s", p, tc.method, tc.path)
		}
	}
}

// Only the two Notification service accounts, in the `notification` namespace,
// are admitted. The namespace the first hand-off named (tender-app) is
// refused, as is any other service account in `notification`.
func TestReadCaller_NotificationNamespace_OnlyTheTwoAccounts(t *testing.T) {
	path := "/api/v1/internal/tenants/" + uuid.NewString() + "/entitlements"
	for _, p := range []string{
		"cluster.local/ns/tender-app/sa/notification-router",
		"cluster.local/ns/tender-app/sa/notification-dispatcher",
		"cluster.local/ns/tender-app/sa/tender-service",
		"cluster.local/ns/notification/sa/notification-other",
	} {
		w := httptest.NewRecorder()
		readCallersRouter().Handler().ServeHTTP(w, readRequest(http.MethodGet, path, p))
		assert.Equal(t, http.StatusUnauthorized, w.Code, "principal %q", p)
	}
}
