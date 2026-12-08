package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// D-031: operator write routes cap the request body at 1 MiB, the value every
// sibling IAM service uses; gincommon.BindingError maps the resulting
// *http.MaxBytesError to 413 PAYLOAD_TOO_LARGE.

type countingAddonSvc struct {
	*fakeAddonSvc
	adds int
}

func (f *countingAddonSvc) AddAddon(ctx context.Context, req port.AddAddonRequest) (*domain.QuotaAddon, error) {
	f.adds++
	return f.fakeAddonSvc.AddAddon(ctx, req)
}

func bodyLimitRouter(ovr port.OverrideService, addons port.AddonService) *Router {
	return NewRouter(RouterConfig{
		GinConfig:          gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"},
		EntitlementHandler: NewEntitlementHandler(&fakeEffectiveSvc{}),
		OverrideHandler:    NewOverrideHandler(ovr),
		AddonHandler:       NewAddonHandler(addons),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:       NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:           &fakePinger{},
		Cache:              &fakePinger{},
		Outbox:             &fakePinger{},
		Liveness:           []Pinger{},
		Consumers:          []Pinger{},
		BillingPrincipal:   testBillingPrincipal,
	})
}

// oversizedJSON is a valid JSON object over 1 MiB; the padding is an unknown
// field (like QA case B2-39, 1,126,483 bytes).
func oversizedJSON(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	fields["pad"] = strings.Repeat("x", 1<<20+1024)
	b, err := json.Marshal(fields)
	require.NoError(t, err)
	require.Greater(t, len(b), 1<<20)
	return b
}

func serveBody(r *Router, method, path string, body []byte) *httptest.ResponseRecorder {
	tenant := uuid.NewString()
	req := httptest.NewRequest(method, strings.ReplaceAll(path, ":id", tenant), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-user-id", uuid.NewString())
	req.Header.Set("x-tenant-id", tenant)
	req.Header.Set("x-tenant-roles", RoleOperator)
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, req)
	return w
}

func TestBodyLimit_OverridePut_Oversized_413_NothingWritten(t *testing.T) {
	ovr := &capturingOverrideSvc{}
	r := bodyLimitRouter(ovr, &fakeAddonSvc{})
	body := oversizedJSON(t, map[string]any{"value": 80, "reason": "oversized"})
	w := serveBody(r, http.MethodPut, "/api/v1/operator/tenants/:id/entitlements/overrides/workflow_template_limit", body)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
	assert.Equal(t, "PAYLOAD_TOO_LARGE", problemErrorCode(t, w))
	assert.False(t, ovr.called, "the service must not be called")
}

func TestBodyLimit_AddonPost_Oversized_413_NothingWritten(t *testing.T) {
	addons := &countingAddonSvc{fakeAddonSvc: &fakeAddonSvc{}}
	r := bodyLimitRouter(&capturingOverrideSvc{}, addons)
	body := oversizedJSON(t, map[string]any{"limit_key": "llm_token_quota_monthly", "total_tokens": 1000, "reason": "oversized"})
	w := serveBody(r, http.MethodPost, "/api/v1/operator/tenants/:id/entitlements/addons", body)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
	assert.Equal(t, "PAYLOAD_TOO_LARGE", problemErrorCode(t, w))
	assert.Zero(t, addons.adds, "the service must not be called")
}

// A normal-size body on the same route still reaches the service.
func TestBodyLimit_OverridePut_UnderLimit_ReachesService(t *testing.T) {
	v := int64(80)
	ovr := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setRes: &domain.Override{LimitKey: domain.LimitKeyWorkflowTemplateLimit, Value: &v}}}
	r := bodyLimitRouter(ovr, &fakeAddonSvc{})
	body, _ := json.Marshal(map[string]any{"value": 80, "reason": "normal"})
	w := serveBody(r, http.MethodPut, "/api/v1/operator/tenants/:id/entitlements/overrides/workflow_template_limit", body)
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, ovr.called)
}

// paddedJSON is a small valid JSON object followed by spaces up to size bytes:
// the decoder stops after the object, so only the declared length is over.
func paddedJSON(t *testing.T, size int) []byte {
	t.Helper()
	head, err := json.Marshal(map[string]any{"value": 80, "reason": "padded"})
	require.NoError(t, err)
	body := append(head, bytes.Repeat([]byte(" "), size-len(head))...)
	require.Len(t, body, size)
	return body
}

// LLD rev 1.62 (12): 1,048,577 bytes (one over 1 MiB) of small JSON plus trailing
// spaces is still over the cap: 413 and the service is not called.
func TestBodyLimit_OverridePut_PaddedOverLimit_413(t *testing.T) {
	ovr := &capturingOverrideSvc{}
	r := bodyLimitRouter(ovr, &fakeAddonSvc{})
	w := serveBody(r, http.MethodPut, "/api/v1/operator/tenants/:id/entitlements/overrides/workflow_template_limit", paddedJSON(t, 1<<20+1))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
	assert.Equal(t, "PAYLOAD_TOO_LARGE", problemErrorCode(t, w))
	assert.False(t, ovr.called, "the service must not be called")
}

// Exactly 1 MiB is not over the cap: the request reaches the service.
func TestBodyLimit_OverridePut_PaddedExactlyAtLimit_ReachesService(t *testing.T) {
	v := int64(80)
	ovr := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setRes: &domain.Override{LimitKey: domain.LimitKeyWorkflowTemplateLimit, Value: &v}}}
	r := bodyLimitRouter(ovr, &fakeAddonSvc{})
	w := serveBody(r, http.MethodPut, "/api/v1/operator/tenants/:id/entitlements/overrides/workflow_template_limit", paddedJSON(t, 1<<20))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, ovr.called)
}
