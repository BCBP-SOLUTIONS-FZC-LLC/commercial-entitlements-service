package http

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// D-030: record_version is required on ENT-O1 PUT (LLD ENT-O1 field table).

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

func putOverride(t *testing.T, svc port.OverrideService, body any) int {
	t.Helper()
	tenantID := uuid.New()
	h := NewOverrideHandler(svc, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, body)
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Set(c)
	return w.Code
}

func TestSetOverride_RecordVersionMissing_400_ServiceNotCalled(t *testing.T) {
	svc := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setRes: &domain.Override{LimitKey: domain.LimitKeyTenderLimit}}}
	code := putOverride(t, svc, map[string]any{"value": 50, "reason": "no version"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.False(t, svc.called, "a body without record_version must not reach the service")
}

func TestSetOverride_RecordVersionZero_PassedToService(t *testing.T) {
	v := int64(50)
	svc := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setRes: &domain.Override{LimitKey: domain.LimitKeyTenderLimit, Value: &v}}}
	code := putOverride(t, svc, map[string]any{"value": 50, "reason": "new", "record_version": 0})
	assert.Equal(t, http.StatusOK, code)
	require.True(t, svc.called)
	assert.Equal(t, int64(0), svc.got.RecordVersion)
}

func TestSetOverride_RecordVersion_PassedToService(t *testing.T) {
	v := int64(50)
	svc := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setRes: &domain.Override{LimitKey: domain.LimitKeyTenderLimit, Value: &v}}}
	code := putOverride(t, svc, map[string]any{"value": 50, "reason": "update", "record_version": 4})
	assert.Equal(t, http.StatusOK, code)
	require.True(t, svc.called)
	assert.Equal(t, int64(4), svc.got.RecordVersion)
}

func TestSetOverride_LockConflict_409(t *testing.T) {
	svc := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setErr: domain.NewError(domain.ErrOptimisticLockConflict, "record_version mismatch")}}
	code := putOverride(t, svc, map[string]any{"value": 50, "reason": "stale", "record_version": 1})
	assert.Equal(t, http.StatusConflict, code)
}
