package http

// errorCode is per HTTP status (LLD §17 as built, rev 1.36): a mapped domain
// error carries its status's code (BAD_REQUEST, CONFLICT, ...), not the domain
// sentinel.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// problemErrorCode decodes the errorCode field of a problem+json response body.
func problemErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "body: %s", w.Body.String())
	code, _ := body["errorCode"].(string)
	return code
}

// pack_partially_used and drawdown_already_recorded deliberately stay 409.
func TestHandleError_StatusMappingUnchanged_409Codes(t *testing.T) {
	for _, sentinel := range []error{domain.ErrPackPartiallyUsed, domain.ErrDrawdownAlreadyRecorded} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		HandleError(c, domain.NewError(sentinel, "x"))
		assert.Equal(t, http.StatusConflict, w.Code, sentinel.Error())
		assert.Equal(t, "CONFLICT", problemErrorCode(t, w))
	}
}

// ── reason_required reaches the service (binding tag removed) ─────────────
// Before D-012 a missing reason was rejected by Gin binding as a generic
// VALIDATION_FAILED and never reached the service. Each fake service below
// returns ErrReasonRequired, so the test passes only if the request now
// reaches the service and the domain code is rendered.

func reasonRequiredErr() error {
	return domain.NewError(domain.ErrReasonRequired, "reason is required")
}

func TestOverrideHandler_Set_ReasonMissingOrEmpty_ReasonRequired(t *testing.T) {
	bodies := map[string]map[string]any{
		"missing": {"value": 80, "record_version": 0},
		"empty":   {"value": 80, "reason": "", "record_version": 0},
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			tenantID := uuid.New()
			h := NewOverrideHandler(&fakeOverrideSvc{setErr: reasonRequiredErr()}, &fakeEffectiveSvc{})
			c, w := newHandlerCtx(http.MethodPut, "/", tenantID, body)
			c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
			withOperatorRole(c, tenantID, uuid.New().String())
			h.Set(c)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, "BAD_REQUEST", problemErrorCode(t, w), "the service's reason check, not the binding's VALIDATION_FAILED")
		})
	}
}

func TestAddonHandler_Add_ReasonMissingOrEmpty_ReasonRequired(t *testing.T) {
	bodies := map[string]map[string]any{
		"missing": {"limit_key": "llm_token_quota_monthly", "total_tokens": 1000},
		"empty":   {"limit_key": "llm_token_quota_monthly", "total_tokens": 1000, "reason": ""},
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			tenantID := uuid.New()
			h := NewAddonHandler(&fakeAddonSvc{addErr: reasonRequiredErr()})
			c, w := newHandlerCtx(http.MethodPost, "/", tenantID, body)
			withOperatorRole(c, tenantID, uuid.New().String())
			h.Add(c)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, "BAD_REQUEST", problemErrorCode(t, w), "the service's reason check, not the binding's VALIDATION_FAILED")
		})
	}
}

func TestAddonHandler_Remove_ReasonMissingOrEmpty_ReasonRequired(t *testing.T) {
	bodies := map[string]map[string]any{
		"missing": {},
		"empty":   {"reason": ""},
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			tenantID := uuid.New()
			h := NewAddonHandler(&fakeAddonSvc{removeErr: reasonRequiredErr()})
			c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, body)
			c.Params = gin.Params{{Key: "addonId", Value: uuid.New().String()}}
			withOperatorRole(c, tenantID, uuid.New().String())
			h.Remove(c)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, "BAD_REQUEST", problemErrorCode(t, w), "the service's reason check, not the binding's VALIDATION_FAILED")
		})
	}
}
