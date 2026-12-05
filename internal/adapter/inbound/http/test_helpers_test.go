package http

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// Shared test helpers for body_limit_test.go (D-031) and tenant_gate_test.go
// (D-015). They used to live in override_record_version_test.go and
// error_codes_test.go, which were removed with D-030 and D-012 in the merge
// of main 737b12d; the behaviour is unchanged.

// capturingOverrideSvc records whether SetOverride was called and with what
// request, then answers with the embedded fake's setRes / setErr.
type capturingOverrideSvc struct {
	fakeOverrideSvc
	called bool
	got    port.SetOverrideRequest
}

func (f *capturingOverrideSvc) SetOverride(_ context.Context, req port.SetOverrideRequest) (*domain.Override, error) {
	f.called = true
	f.got = req
	return f.setRes, f.setErr
}

// problemErrorCode decodes the errorCode field of a problem+json response body.
func problemErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "body: %s", w.Body.String())
	code, _ := body["errorCode"].(string)
	return code
}
