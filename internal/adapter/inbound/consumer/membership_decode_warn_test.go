package consumer

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A payload that passes the consumed schema (a JSON object) but does not decode
// into the Go type is acked as before, now with a WARN that carries the error
// type only: never the error text or the payload (D-038).

// warnCapturingLogger records Warn calls; the other levels are dropped.
type warnCapturingLogger struct {
	nopConsumerLogger
	warns []capturedLog
}

type capturedLog struct {
	msg    string
	fields map[string]any
}

func (l *warnCapturingLogger) Warn(msg string, fields map[string]any) {
	l.warns = append(l.warns, capturedLog{msg: msg, fields: fields})
}

// undecodable is valid JSON whose tenant_id has the wrong type, so
// json.Unmarshal fails with *json.UnmarshalTypeError. The secret-looking value
// must never reach the log.
const undecodable = `{"tenant_id": 12345, "note": "do-not-log-me"}`

func assertDecodeWarn(t *testing.T, log *warnCapturingLogger, eventType string) {
	t.Helper()
	require.Len(t, log.warns, 1, "exactly one WARN")
	w := log.warns[0]
	assert.Equal(t, "membership consumer: unmarshal failed", w.msg)
	assert.Equal(t, map[string]any{
		"event_type": eventType,
		"error_type": "*json.UnmarshalTypeError",
	}, w.fields, "only the event type and the error type are logged")
	for _, v := range w.fields {
		assert.NotContains(t, v, "do-not-log-me")
		assert.NotContains(t, v, "12345")
	}
}

func TestMembershipConsumer_Purge_UndecodablePayload_AcksWithWarnNoSideEffect(t *testing.T) {
	eff := &fakeEffectiveSvc{}
	trial := &fakeTrialSvc{}
	addons := &fakeAddonSvc{}
	ov := &fakeOverridePurger{}
	forget := &fakeForgetter{}
	log := &warnCapturingLogger{}
	c := NewMembershipConsumer(&fakeInbox{}, eff, trial, log).
		WithAddonForfeiter(addons).
		WithOverridePurger(ov).
		WithTenantForgetter(forget)

	env := events.Envelope[json.RawMessage]{ID: "mw1", Type: "TenantMembershipsPurged", Payload: json.RawMessage(undecodable)}
	require.NoError(t, c.Handle(context.Background(), env), "acked: no error returned")

	assertDecodeWarn(t, log, "TenantMembershipsPurged")
	assert.Empty(t, addons.forfeited, "no add-on forfeit")
	assert.Empty(t, ov.calls, "no override purge")
	assert.Empty(t, trial.purgeCalls, "no trial purge")
	assert.Empty(t, eff.recomputedWith, "no recompute")
	assert.Empty(t, forget.forgotten, "no snapshot forget")
}

func TestMembershipConsumer_TenantStateChanged_UndecodablePayload_AcksWithWarnNoSideEffect(t *testing.T) {
	eff := &fakeEffectiveSvc{}
	log := &warnCapturingLogger{}
	c := NewMembershipConsumer(&fakeInbox{}, eff, &fakeTrialSvc{}, log)

	env := events.Envelope[json.RawMessage]{ID: "mw2", Type: "TenantStateChanged", Payload: json.RawMessage(undecodable)}
	require.NoError(t, c.Handle(context.Background(), env), "acked: no error returned")

	assertDecodeWarn(t, log, "TenantStateChanged")
	assert.Empty(t, eff.recomputedWith, "no recompute")
}
