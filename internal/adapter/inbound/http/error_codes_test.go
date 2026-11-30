package http

// D-012: the problem body carries the LLD §17 domain code as errorCode.
// The code is rendered exactly as the domain sentinel string: lower snake_case
// (e.g. "reason_required"), not upper-cased. Unmapped domain errors stay a
// generic 500 whose errorCode is the gincommon default "INTERNAL_ERROR".

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gincommon "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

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

// allDomainSentinels lists every error sentinel in internal/core/domain/errors.go.
var allDomainSentinels = []error{
	domain.ErrTenantNotFound,
	domain.ErrTrialAssignmentNotFound,
	domain.ErrTrialAlreadyActive,
	domain.ErrTrialEndsAtInPast,
	domain.ErrTrialOverrideNotFound,
	domain.ErrUpstreamUnavailable,
	domain.ErrOverrideNotFound,
	domain.ErrOptimisticLockConflict,
	domain.ErrConcurrentUpdate,
	domain.ErrConflict,
	domain.ErrInvalidLimitKey,
	domain.ErrInvalidValue,
	domain.ErrRPSCannotBeUnlimited,
	domain.ErrExpiresAtInPast,
	domain.ErrReasonRequired,
	domain.ErrInvalidProfile,
	domain.ErrInvalidAction,
	domain.ErrTokensRequired,
	domain.ErrPackPartiallyUsed,
	domain.ErrInvalidPeriodStart,
	domain.ErrDBUnavailable,
	domain.ErrForbidden,
	domain.ErrOperatorRoleRequired,
	domain.ErrDrawdownAlreadyRecorded,
	domain.ErrShortfallNotFound,
	domain.ErrShortfallAlreadyResolved,
	domain.ErrDispositionRefRequired,
	domain.ErrAddonNotFound,
	domain.ErrPlanNotFound,
	domain.ErrSnapshotNotFound,
	domain.ErrDependencyUnavailable,
	domain.ErrRequestTimeout,
	domain.ErrCatalogUnavailable,
	domain.ErrBillingRefAlreadyClaimed,
}

func TestHandleError_DomainError_ErrorCodeIsDomainCode(t *testing.T) {
	for _, sentinel := range allDomainSentinels {
		t.Run(sentinel.Error(), func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

			HandleError(c, domain.NewError(sentinel, "test message"))

			wantStatus := statusForCode(sentinel.Error())
			assert.Equal(t, wantStatus, w.Code)
			if wantStatus == http.StatusInternalServerError {
				assert.Equal(t, "INTERNAL_ERROR", problemErrorCode(t, w), "unmapped codes stay generic")
				return
			}
			assert.Equal(t, sentinel.Error(), problemErrorCode(t, w), "errorCode must be the domain code, lower snake_case")
		})
	}
}

// Status mappings are unchanged by D-012 (pack_partially_used and
// drawdown_already_recorded deliberately stay 409).
func TestHandleError_StatusMappingUnchanged_409Codes(t *testing.T) {
	for _, sentinel := range []error{domain.ErrPackPartiallyUsed, domain.ErrDrawdownAlreadyRecorded} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		HandleError(c, domain.NewError(sentinel, "x"))
		assert.Equal(t, http.StatusConflict, w.Code, sentinel.Error())
		assert.Equal(t, sentinel.Error(), problemErrorCode(t, w))
	}
}

func TestOperatorRequired_MissingRC_ErrorCodeOperatorRoleRequired(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	operatorRequired()(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "operator_role_required", problemErrorCode(t, w))
}

func TestOperatorRequired_WrongRole_ErrorCodeOperatorRoleRequired(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Set(gincommon.RequestContextKey, &gincommon.RequestContextData{Roles: []string{"tenant_admin"}})
	operatorRequired()(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "operator_role_required", problemErrorCode(t, w))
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
			assert.Equal(t, "reason_required", problemErrorCode(t, w))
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
			assert.Equal(t, "reason_required", problemErrorCode(t, w))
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
			assert.Equal(t, "reason_required", problemErrorCode(t, w))
		})
	}
}
