package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// LLD rev 1.62 (14): a missing `value` must not mean unlimited (LLD :1609
// "Required: Yes"); an explicit null still does (:1701).

type capturingTrialSvc struct {
	fakeTrialSvc
	called bool
	got    port.SetTrialOverrideRequest
}

func (f *capturingTrialSvc) SetTrialOverride(_ context.Context, req port.SetTrialOverrideRequest) (*domain.TrialEntitlementOverride, error) {
	f.called = true
	f.got = req
	return &domain.TrialEntitlementOverride{LimitKey: req.LimitKey, Value: req.Value}, nil
}

func valueRouter(ovr port.OverrideService, trial port.TrialService) *Router {
	return NewRouter(RouterConfig{
		GinConfig:          gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"},
		EntitlementHandler: NewEntitlementHandler(&fakeEffectiveSvc{}),
		OverrideHandler:    NewOverrideHandler(ovr),
		AddonHandler:       NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(trial),
		PlansHandler:       NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:           &fakePinger{},
		Cache:              &fakePinger{},
		Outbox:             &fakePinger{},
		Liveness:           []Pinger{},
	})
}

const (
	ovPath    = "/api/v1/operator/tenants/:id/entitlements/overrides/tender_limit"
	trialPath = "/api/v1/operator/tenants/:id/entitlements/trial-overrides/tender_limit"
)

func firstValidationError(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var p struct {
		ValidationErrors []map[string]any `json:"validationErrors"`
	}
	require.NoError(t, json.Unmarshal(body, &p), string(body))
	require.NotEmpty(t, p.ValidationErrors, string(body))
	return p.ValidationErrors[0]
}

func TestValuePresence_MissingValue_400InvalidValue_ServiceNotCalled(t *testing.T) {
	ovr := &capturingOverrideSvc{}
	trial := &capturingTrialSvc{}
	r := valueRouter(ovr, trial)
	for _, path := range []string{ovPath, trialPath} {
		w := serveBody(r, http.MethodPut, path, []byte(`{"reason":"x"}`))
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		assert.Equal(t, "VALIDATION_FAILED", problemErrorCode(t, w))
		ve := firstValidationError(t, w.Body.Bytes())
		assert.Equal(t, "value", ve["field"])
		assert.Equal(t, FieldCodeInvalidValue, ve["code"])
	}
	assert.False(t, ovr.called, "ENT-O1 service must not be called")
	assert.False(t, trial.called, "ENT-O4 service must not be called")
}

func TestValuePresence_ExplicitNull_StillUnlimited(t *testing.T) {
	ovr := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setRes: &domain.Override{LimitKey: domain.LimitKeyTenderLimit}}}
	trial := &capturingTrialSvc{}
	r := valueRouter(ovr, trial)
	w := serveBody(r, http.MethodPut, ovPath, []byte(`{"value":null,"reason":"x"}`))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, ovr.called)
	assert.Nil(t, ovr.got.Value)
	w = serveBody(r, http.MethodPut, trialPath, []byte(`{"value":null}`))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, trial.called)
	assert.Nil(t, trial.got.Value)
}

func TestValuePresence_Number_PassedThrough(t *testing.T) {
	v := int64(30)
	ovr := &capturingOverrideSvc{fakeOverrideSvc: fakeOverrideSvc{setRes: &domain.Override{LimitKey: domain.LimitKeyTenderLimit, Value: &v}}}
	trial := &capturingTrialSvc{}
	r := valueRouter(ovr, trial)
	w := serveBody(r, http.MethodPut, ovPath, []byte(`{"value":30,"reason":"x"}`))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, ovr.got.Value)
	assert.Equal(t, int64(30), *ovr.got.Value)
	w = serveBody(r, http.MethodPut, trialPath, []byte(`{"value":30}`))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, trial.got.Value)
	assert.Equal(t, int64(30), *trial.got.Value)
}

// A wrong type must fail exactly as it did with *int64: same decode error
// (field, JSON value, Go type), so the 400 body is unchanged.
func TestValuePresence_WrongType_SameErrorAsPointer(t *testing.T) {
	for _, body := range []string{`{"value":"abc"}`, `{"value":1.5}`, `{"value":99999999999999999999}`, `{"value":true}`} {
		var oldB struct {
			Value *int64 `json:"value"`
		}
		var newB struct {
			Value OptionalInt64 `json:"value"`
		}
		oldErr := json.Unmarshal([]byte(body), &oldB)
		newErr := json.Unmarshal([]byte(body), &newB)
		var o, n *json.UnmarshalTypeError
		require.True(t, errors.As(oldErr, &o), body)
		require.True(t, errors.As(newErr, &n), body)
		assert.Equal(t, o.Field, n.Field, body)
		assert.Equal(t, o.Value, n.Value, body)
		assert.Equal(t, o.Type, n.Type, body)
	}
	r := valueRouter(&capturingOverrideSvc{}, &capturingTrialSvc{})
	w := serveBody(r, http.MethodPut, ovPath, []byte(`{"value":"abc","reason":"x"}`))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	ve := firstValidationError(t, w.Body.Bytes())
	assert.Equal(t, "value", ve["field"])
	assert.Equal(t, "must be an integer", ve["message"])
}
