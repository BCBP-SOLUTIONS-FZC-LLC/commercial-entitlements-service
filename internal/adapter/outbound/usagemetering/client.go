// Package usagemetering is the HTTP client for Usage & Metering's UM-I2
// settlement endpoint, called by add-on pack expiry before a pack is expired
// (ENT-D8, UM-OQ-5; Usage & Metering LLD §5.4, §8.7).
//
// Auth is the caller's Istio mTLS identity
// (cluster.local/ns/commercial/sa/commercial-entitlements); no token is sent.
// Outgoing calls are wrapped in OTel child spans (OBS-9).
package usagemetering

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// DefaultTimeout bounds one UM-I2 call. Usage & Metering answers only after
// its own ENT-I3 call has recorded the settlement, so it is longer than a
// plain read.
const DefaultTimeout = 30 * time.Second

// tenantNotMeteredCode is Usage & Metering's 404 errorCode for a tenant with
// no period yet: nothing has been used, so there is nothing to settle.
const tenantNotMeteredCode = "TENANT_NOT_METERED"

// Client calls UM-I2.
type Client struct {
	baseURL string
	http    *http.Client
}

var _ port.AddonSettler = (*Client)(nil)

// New returns a Client for baseURL (USAGE_METERING_BASE_URL). A timeout of 0
// uses DefaultTimeout.
func New(baseURL string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			Timeout:   timeout,
			Transport: traceInjectTransport{http.DefaultTransport},
		},
	}
}

// settlementRequest is the UM-I2 body.
type settlementRequest struct {
	Reason  string `json:"reason"`
	AddonID string `json:"addon_id"`
}

// settlementResponse is the part of the UM-I2 200 body this service uses.
type settlementResponse struct {
	TokensSettled int64 `json:"tokens_settled"`
}

// problem is the RFC 9457 body Usage & Metering returns on errors.
type problem struct {
	ErrorCode string `json:"errorCode"`
	Detail    string `json:"detail"`
}

// IdempotencyKey is the UM-I2 Idempotency-Key for one attempt to expire a
// pack: settle:<addon_id>:<expires_at>:<attempt_at>, both times in RFC 3339
// UTC. Usage & Metering replays a stored answer for a repeated key for 24 h
// (its LLD §5.1), so a key reused by the next hourly run would get the first
// 200 back and leave tokens used since then unsettled. attempt_at (the run's
// start) makes each run's key new and keeps it stable within the run. A new
// key is safe for Usage & Metering: it settles only what is still unsettled,
// and gives each settlement its own ENT-I3 request_id.
func IdempotencyKey(addonID uuid.UUID, expiresAt, attemptAt time.Time) string {
	return "settle:" + addonID.String() + ":" + expiresAt.UTC().Format(time.RFC3339) + ":" + attemptAt.UTC().Format(time.RFC3339)
}

// SettleBeforeExpiry calls UM-I2 for the pack. It returns the tokens settled
// on 200, and 0 with no error on 404 TENANT_NOT_METERED (nothing to settle).
// Every other outcome is an error and the caller defers the expiry, including
// 503 INGEST_BEHIND (a tenant period ended but not closed yet: around 00:00
// UTC on the 1st and after a conversion, normally under an hour), 503
// ENTITLEMENTS_UNAVAILABLE and 503 SETTLEMENT_DISABLED (Usage & Metering's
// FEATURE_ADDON_DRAWDOWN is off: a configuration-order error, since it must be
// on before this service's FEATURE_ADDON_EXPIRY_SETTLEMENT).
func (c *Client) SettleBeforeExpiry(ctx context.Context, tenantID, addonID uuid.UUID, expiresAt, attemptAt time.Time) (int64, error) {
	body, err := json.Marshal(settlementRequest{Reason: "pack_expiry", AddonID: addonID.String()})
	if err != nil {
		return 0, fmt.Errorf("usage-metering: encode settlement: %w", err)
	}
	url := fmt.Sprintf("%s/api/v1/internal/tenants/%s/usage/addon-settlements", c.baseURL, tenantID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("usage-metering: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Idempotency-Key", IdempotencyKey(addonID, expiresAt, attemptAt))

	start := time.Now()
	resp, err := c.http.Do(req)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	metrics.ObserveDependency("commercial-usage-metering", "settle_addon", start, status, err)
	if err != nil {
		return 0, fmt.Errorf("usage-metering: settle addon %s: %w", addonID, err)
	}
	defer func() { _ = resp.Body.Close() }()
	limited := io.LimitReader(resp.Body, 64<<10)

	if resp.StatusCode == http.StatusOK {
		var out settlementResponse
		if err := json.NewDecoder(limited).Decode(&out); err != nil {
			return 0, fmt.Errorf("usage-metering: decode settlement for addon %s: %w", addonID, err)
		}
		return out.TokensSettled, nil
	}
	var p problem
	_ = json.NewDecoder(limited).Decode(&p)
	if resp.StatusCode == http.StatusNotFound && strings.EqualFold(p.ErrorCode, tenantNotMeteredCode) {
		return 0, nil
	}
	if p.ErrorCode != "" {
		return 0, fmt.Errorf("usage-metering: settle addon %s: %d %s: %s", addonID, resp.StatusCode, p.ErrorCode, p.Detail)
	}
	return 0, fmt.Errorf("usage-metering: settle addon %s: unexpected status %d", addonID, resp.StatusCode)
}

// traceInjectTransport wraps each call in an OTel child span via gincommon
// (OBS-9) and propagates the W3C traceparent header.
type traceInjectTransport struct{ http.RoundTripper }

func (t traceInjectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, span := gincommon.NewTracer("usagemetering").Start(req.Context(), req.Method+" "+req.URL.Path)
	defer span.End()
	gincommon.InjectTraceContext(ctx, req.Header)
	resp, err := t.RoundTripper.RoundTrip(req.WithContext(ctx))
	if err != nil {
		gincommon.RecordSpanError(ctx, err, "Usage & Metering request failed")
	}
	return resp, err
}
