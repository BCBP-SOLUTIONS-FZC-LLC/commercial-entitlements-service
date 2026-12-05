package temporal

import (
	"fmt"

	sdklog "go.temporal.io/sdk/log"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// Logger routes the Temporal SDK's own logs (client, worker, workflow and
// activity loggers) through the service logger built by platform-gincommon,
// so they get its format, level, sampling and fields. Without it the SDK
// writes to stdout with its default logger. Pass it as client.Options.Logger.
type Logger struct{ l port.Logger }

var _ sdklog.Logger = Logger{}

// NewLogger wraps the platform-gincommon logger for the Temporal SDK.
func NewLogger(l port.Logger) Logger { return Logger{l: l} }

func (g Logger) Debug(msg string, keyvals ...any) { g.l.Debug(msg, fields(keyvals)) }
func (g Logger) Info(msg string, keyvals ...any)  { g.l.Info(msg, fields(keyvals)) }
func (g Logger) Warn(msg string, keyvals ...any)  { g.l.Warn(msg, fields(keyvals)) }
func (g Logger) Error(msg string, keyvals ...any) { g.l.Error(msg, fields(keyvals)) }

// fields turns the SDK's alternating key/value list into a field map. A key
// that is not a string is formatted; a trailing key without a value gets
// "(missing)". The map also carries component=temporal.
func fields(keyvals []any) map[string]any {
	out := make(map[string]any, len(keyvals)/2+1)
	out["component"] = "temporal"
	for i := 0; i < len(keyvals); i += 2 {
		key, ok := keyvals[i].(string)
		if !ok {
			key = fmt.Sprint(keyvals[i])
		}
		if i+1 < len(keyvals) {
			out[key] = keyvals[i+1]
		} else {
			out[key] = "(missing)"
		}
	}
	return out
}
