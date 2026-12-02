package usagemetering

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UM-I2 as specified in Usage & Metering LLD §5.4 and §8.7.

var (
	testTenant  = uuid.MustParse("3fa85f64-5717-4562-b3fc-2c963f66afa6")
	testAddon   = uuid.MustParse("7c9e6679-7425-40de-944b-e07fc1f90ae7")
	testExpires = time.Date(2026, 11, 30, 10, 15, 0, 0, time.FixedZone("x", 4*3600))
	testAttempt = time.Date(2026, 11, 30, 11, 30, 0, 0, time.UTC)
)

func serve(t *testing.T, status int, body string, check func(*http.Request)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/problem+json")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", time.Second)
}

func TestSettleBeforeExpiry_RequestShape(t *testing.T) {
	c := serve(t, http.StatusOK, `{"tokens_settled": 250000}`, func(r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v1/internal/tenants/"+testTenant.String()+"/usage/addon-settlements", r.URL.Path)
		assert.Equal(t, "settle:"+testAddon.String()+":2026-11-30T06:15:00Z:2026-11-30T11:30:00Z", r.Header.Get("Idempotency-Key"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Empty(t, r.Header.Get("x-service-token"), "auth is the mesh identity only")
		var body map[string]string
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, map[string]string{"reason": "pack_expiry", "addon_id": testAddon.String()}, body)
	})
	n, err := c.SettleBeforeExpiry(context.Background(), testTenant, testAddon, testExpires, testAttempt)
	require.NoError(t, err)
	assert.Equal(t, int64(250000), n)
}

func TestSettleBeforeExpiry_NothingToSettle(t *testing.T) {
	c := serve(t, http.StatusOK, `{"tokens_settled": 0, "settled_this_period": 0}`, nil)
	n, err := c.SettleBeforeExpiry(context.Background(), testTenant, testAddon, testExpires, testAttempt)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// A tenant with no metering period has used nothing: the pack may expire.
func TestSettleBeforeExpiry_TenantNotMeteredIsNothingToSettle(t *testing.T) {
	c := serve(t, http.StatusNotFound, `{"errorCode":"TENANT_NOT_METERED","detail":"no period"}`, nil)
	n, err := c.SettleBeforeExpiry(context.Background(), testTenant, testAddon, testExpires, testAttempt)
	require.NoError(t, err)
	assert.Zero(t, n)
}

// Every other answer defers the expiry.
func TestSettleBeforeExpiry_ErrorsDefer(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"ingest behind":            {http.StatusServiceUnavailable, `{"errorCode":"INGEST_BEHIND"}`},
		"entitlements unavailable": {http.StatusServiceUnavailable, `{"errorCode":"ENTITLEMENTS_UNAVAILABLE"}`},
		"settlement disabled":      {http.StatusServiceUnavailable, `{"errorCode":"SETTLEMENT_DISABLED"}`},
		"caller not admitted":      {http.StatusForbidden, `{"errorCode":"CALLER_NOT_ADMITTED"}`},
		"key reused":               {http.StatusConflict, `{"errorCode":"IDEMPOTENCY_KEY_REUSED"}`},
		"404 without code":         {http.StatusNotFound, `not found`},
		"5xx without body":         {http.StatusBadGateway, ``},
		"bad 200 body":             {http.StatusOK, `{`},
	} {
		c := serve(t, tc.status, tc.body, nil)
		_, err := c.SettleBeforeExpiry(context.Background(), testTenant, testAddon, testExpires, testAttempt)
		assert.Error(t, err, name)
	}
}

func TestSettleBeforeExpiry_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := New(url, time.Second).SettleBeforeExpiry(context.Background(), testTenant, testAddon, testExpires, testAttempt)
	assert.Error(t, err)
}

func TestNew_DefaultTimeout(t *testing.T) {
	assert.Equal(t, DefaultTimeout, New("http://x", 0).http.Timeout)
}

// Usage & Metering replays a repeated key for 24 h: each run's attempt must
// send a new key, and the same attempt must send the same one.
func TestIdempotencyKey_UniquePerAttempt(t *testing.T) {
	run1 := IdempotencyKey(testAddon, testExpires, testAttempt)
	run2 := IdempotencyKey(testAddon, testExpires, testAttempt.Add(time.Hour))
	assert.NotEqual(t, run1, run2)
	assert.Equal(t, run1, IdempotencyKey(testAddon, testExpires, testAttempt))
}
