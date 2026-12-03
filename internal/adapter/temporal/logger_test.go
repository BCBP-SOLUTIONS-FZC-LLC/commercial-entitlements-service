package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

type captureLogger struct {
	level, msg string
	fields     map[string]any
}

func (c *captureLogger) set(level, msg string, f map[string]any) {
	c.level, c.msg, c.fields = level, msg, f
}
func (c *captureLogger) Debug(msg string, f map[string]any) { c.set("debug", msg, f) }
func (c *captureLogger) Info(msg string, f map[string]any)  { c.set("info", msg, f) }
func (c *captureLogger) Warn(msg string, f map[string]any)  { c.set("warn", msg, f) }
func (c *captureLogger) Error(msg string, f map[string]any) { c.set("error", msg, f) }

// The Temporal SDK's key/value logs reach the platform-gincommon logger as
// fields, at the same level.
func TestLogger_RoutesKeyvalsToFields(t *testing.T) {
	c := &captureLogger{}
	l := NewLogger(c)

	l.Warn("Failed to poll", "Namespace", "default", "Attempt", 3)
	assert.Equal(t, "warn", c.level)
	assert.Equal(t, "Failed to poll", c.msg)
	assert.Equal(t, map[string]any{"component": "temporal", "Namespace": "default", "Attempt": 3}, c.fields)

	l.Error("odd", 42, "x", "dangling")
	assert.Equal(t, "error", c.level)
	assert.Equal(t, map[string]any{"component": "temporal", "42": "x", "dangling": "(missing)"}, c.fields)

	l.Debug("d")
	assert.Equal(t, "debug", c.level)
	l.Info("i")
	assert.Equal(t, "info", c.level)
}
