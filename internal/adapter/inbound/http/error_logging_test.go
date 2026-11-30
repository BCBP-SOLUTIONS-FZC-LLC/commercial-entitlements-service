package http

// D-038: a non-domain error becomes a generic 500. The cause must be logged
// server-side (error level, with the request id) and must NOT appear in the
// response body.

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gincommon "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

type capturedLog struct {
	level  string
	msg    string
	fields map[string]interface{}
}

type captureLogger struct {
	mu      sync.Mutex
	entries []capturedLog
}

func (l *captureLogger) add(level, msg string, f map[string]interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, capturedLog{level, msg, f})
}
func (l *captureLogger) Debug(m string, f map[string]interface{}) { l.add("debug", m, f) }
func (l *captureLogger) Info(m string, f map[string]interface{})  { l.add("info", m, f) }
func (l *captureLogger) Warn(m string, f map[string]interface{})  { l.add("warn", m, f) }
func (l *captureLogger) Error(m string, f map[string]interface{}) { l.add("error", m, f) }

// errorEntryWith returns the first error-level entry whose "error" field contains text.
func (l *captureLogger) errorEntryWith(text string) (capturedLog, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if e.level != "error" {
			continue
		}
		if s, ok := e.fields["error"].(string); ok && strings.Contains(s, text) {
			return e, true
		}
	}
	return capturedLog{}, false
}

const secretCause = "pgx: cannot find encode plan qa-secret-detail-7f3a"

func TestHandleError_500_LogsCauseServerSide_NotInBody(t *testing.T) {
	logs := &captureLogger{}
	r := NewRouter(RouterConfig{
		GinConfig:          gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test", Logger: logs},
		EntitlementHandler: NewEntitlementHandler(&fakeEffectiveSvc{getEffErr: fmt.Errorf("list addons: %w", errors.New(secretCause))}),
		OverrideHandler:    NewOverrideHandler(&fakeOverrideSvc{}, &fakeEffectiveSvc{}),
		AddonHandler:       NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:       NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:           &fakePinger{},
		Cache:              &fakePinger{},
		Outbox:             &fakePinger{},
		Liveness:           []Pinger{},
		Consumers:          []Pinger{},
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", nil)
	req.Header.Set(headerServiceToken, "qa")
	req.Header.Set("x-user-id", uuid.NewString())
	req.Header.Set("x-tenant-id", uuid.NewString())
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, req)

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "qa-secret-detail-7f3a", "the cause must never reach the client")
	assert.Equal(t, "INTERNAL_ERROR", problemErrorCode(t, w))

	e, ok := logs.errorEntryWith("qa-secret-detail-7f3a")
	require.True(t, ok, "an error-level log line must carry the underlying error text")
	rid, _ := e.fields["request_id"].(string)
	assert.NotEmpty(t, rid, "the log line must carry the request id")
}
