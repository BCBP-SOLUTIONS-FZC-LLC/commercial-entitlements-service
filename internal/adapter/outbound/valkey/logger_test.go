package valkey

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

type warnCapture struct {
	msg    string
	fields map[string]any
}

func (w *warnCapture) Debug(string, map[string]any) {}
func (w *warnCapture) Info(string, map[string]any)  {}
func (w *warnCapture) Warn(msg string, f map[string]any) {
	w.msg, w.fields = msg, f
}
func (w *warnCapture) Error(string, map[string]any) {}

// go-redis's internal log lines reach the platform-gincommon logger.
func TestRedisLogger_RoutesToServiceLogger(t *testing.T) {
	c := &warnCapture{}
	redisLogger{l: c}.Printf(context.Background(), "redis: connection pool: %s", "timeout")
	assert.Equal(t, "valkey client", c.msg)
	assert.Equal(t, "go-redis", c.fields["component"])
	assert.Equal(t, "redis: connection pool: timeout", c.fields["detail"])
}
