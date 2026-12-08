// Package iamclient provides an HTTP client for two upstream IAM services:
//   - iam-catalog-admin  (IAM_CATALOG_BASE_URL) — plan definitions via CAT-I2
//   - iam-org-membership (IAM_ORG_BASE_URL)      — tenant subscription state via I-17
//
// Both services use Istio mTLS for in-mesh auth; no API key is required.
// Outgoing calls are wrapped in OTel child spans (OBS-9).
package iamclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// defaultTimeout is the per-request HTTP timeout for IAM calls.
// Override with IAM_CATALOG_TIMEOUT (e.g. "5s", "15s") — LLD §12.
const defaultTimeout = 10 * time.Second

// Client is a plain net/http-based client for the IAM catalog and org-membership services.
type Client struct {
	catalogBaseURL string // iam-catalog-admin: plan definitions (CAT-I2)
	orgBaseURL     string // iam-org-membership: tenant subscription state (I-17)
	http           *http.Client
	log            port.Logger
}

// New returns a Client reading base URLs from env vars.
// IAM_CATALOG_BASE_URL → iam-catalog-admin; IAM_ORG_BASE_URL → iam-org-membership.
// IAM_CATALOG_TIMEOUT overrides the default 10 s per-request HTTP deadline.
func New(log port.Logger) *Client {
	return &Client{
		catalogBaseURL: os.Getenv("IAM_CATALOG_BASE_URL"),
		orgBaseURL:     os.Getenv("IAM_ORG_BASE_URL"),
		http: &http.Client{
			Timeout:   iamTimeout(),
			Transport: traceInjectTransport{http.DefaultTransport},
		},
		log: log,
	}
}

// NewWithConfig returns a Client with explicit base URLs.
// catalogBaseURL targets iam-catalog-admin; orgBaseURL targets iam-org-membership.
func NewWithConfig(catalogBaseURL, orgBaseURL string, log port.Logger) *Client {
	return &Client{
		catalogBaseURL: catalogBaseURL,
		orgBaseURL:     orgBaseURL,
		http: &http.Client{
			Timeout:   iamTimeout(),
			Transport: traceInjectTransport{http.DefaultTransport},
		},
		log: log,
	}
}

// iamTimeout reads IAM_CATALOG_TIMEOUT; falls back to defaultTimeout.
func iamTimeout() time.Duration {
	if s := os.Getenv("IAM_CATALOG_TIMEOUT"); s != "" {
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			return d
		}
	}
	return defaultTimeout
}

// traceInjectTransport wraps every outbound IAM HTTP call in an OTel child
// span via gincommon.NewTracer (OBS-9) and propagates the W3C traceparent
// header so the IAM service can link to the caller's trace.
//
// This replaces otelhttp.NewTransport: gincommon is the platform's single
// entry point for OTel, so we do not import go.opentelemetry.io packages
// directly in internal adapter code.
type traceInjectTransport struct{ http.RoundTripper }

func (t traceInjectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	spanName := req.Method + " " + req.URL.Path
	ctx, span := gincommon.NewTracer("iamclient").Start(req.Context(), spanName)
	defer span.End()

	// Inject W3C traceparent so IAM can link its spans to ours.
	gincommon.InjectTraceContext(ctx, req.Header)

	resp, err := t.RoundTripper.RoundTrip(req.WithContext(ctx))
	if err != nil {
		gincommon.RecordSpanError(ctx, err, "IAM request failed")
	}
	return resp, err
}

var _ port.IAMClient = (*Client)(nil)

// Dependency and operation label values of
// commercial_entitlements_dependency_request_seconds for this client.
const (
	depCatalog    = "iam-catalog-admin"
	depOrg        = "iam-org-membership"
	opGetPlan     = "get_plan"
	opListPlans   = "list_plans"
	opPlanContext = "plan_context"
)

// do sends req and records the call's duration and outcome.
func (c *Client) do(req *http.Request, dependency, operation string) (*http.Response, error) {
	start := time.Now()
	resp, err := c.http.Do(req)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	metrics.ObserveDependency(dependency, operation, start, status, err)
	return resp, err
}

// unavailable marks a failed call to Core (I-17) or Catalog (CAT-I2) with the
// domain sentinel, so the caller answers 503 UPSTREAM_UNAVAILABLE /
// CATALOG_UNAVAILABLE (LLD §17, docs/errors.md) instead of an unclassified
// 500. A call whose own request context ended is left unchanged.
func unavailable(req *http.Request, sentinel, err error) error {
	if req.Context().Err() != nil {
		return err
	}
	return fmt.Errorf("%w: %w", sentinel, err)
}

// unavailableStatus applies unavailable to a 5xx answer only; any other
// unexpected status is a contract fault and stays unclassified.
func unavailableStatus(req *http.Request, resp *http.Response, sentinel, err error) error {
	if resp.StatusCode < http.StatusInternalServerError {
		return err
	}
	return unavailable(req, sentinel, err)
}

// Service identity of every internal IAM call (CD-19 commercial-system).
// Core I-17 and Catalog CAT-I2/CAT-I2a run gincommon.ProtectedMiddlewares on
// /api/v1 (401 without x-user-id / x-tenant-id) and admit commercial-system by
// x-tenant-roles (403 otherwise). The identity is this service's, never the
// inbound caller's.
const (
	serviceUserID = "commercial-system"
	serviceRole   = "commercial-system"
	// nilTenantID is x-tenant-id on cross-tenant Catalog calls, as
	// iam-audit-log and bff-signup send it.
	nilTenantID = "00000000-0000-0000-0000-000000000000"
)

// setServiceIdentityHeaders sets the caller identity headers on an internal
// IAM request: the target tenant for I-17, nilTenantID for CAT-I2/CAT-I2a.
func setServiceIdentityHeaders(req *http.Request, tenantID string) {
	req.Header.Set("x-user-id", serviceUserID)
	req.Header.Set("x-tenant-id", tenantID)
	req.Header.Set("x-tenant-roles", serviceRole)
}

// FetchPlan fetches a single plan definition from iam-catalog-admin (CAT-I2 single).
// Path: GET {IAM_CATALOG_BASE_URL}/api/v1/internal/plans/{planCode}
//
// planCode is escaped as one path segment: ENT-I2 passes the caller's
// plan_code query value here, and an unescaped "/", "?" or ".." would send
// this service's commercial-system identity to another Catalog route.
func (c *Client) FetchPlan(ctx context.Context, planCode string) (*domain.Plan, error) {
	endpoint := fmt.Sprintf("%s/api/v1/internal/plans/%s", c.catalogBaseURL, url.PathEscape(planCode))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("iam: build request: %w", err)
	}
	setServiceIdentityHeaders(req, nilTenantID)

	resp, err := c.do(req, depCatalog, opGetPlan)
	if err != nil {
		return nil, unavailable(req, domain.ErrCatalogUnavailable, fmt.Errorf("iam: fetch plan %q: %w", planCode, err))
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, domain.ErrPlanNotFound
	case http.StatusOK:
	default:
		return nil, unavailableStatus(req, resp, domain.ErrCatalogUnavailable, fmt.Errorf("iam: fetch plan %q: unexpected status %d", planCode, resp.StatusCode))
	}

	var out domain.Plan
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("iam: decode plan response: %w", err)
	}
	return &out, nil
}

// internalPlansResponse is the wire shape of CAT-I2's bulk response from iam-catalog-admin.
type internalPlansResponse struct {
	Plans []domain.Plan `json:"plans"`
}

// FetchAllPlans fetches all plan definitions in one call from iam-catalog-admin (CAT-I2 bulk).
// Path: GET {IAM_CATALOG_BASE_URL}/api/v1/internal/plans
// Used by cmd/catalog-refresh to bootstrap an empty plan_catalog_cache.
func (c *Client) FetchAllPlans(ctx context.Context) ([]*domain.Plan, error) {
	url := fmt.Sprintf("%s/api/v1/internal/plans", c.catalogBaseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("iam: build request: %w", err)
	}
	setServiceIdentityHeaders(req, nilTenantID)

	resp, err := c.do(req, depCatalog, opListPlans)
	if err != nil {
		return nil, unavailable(req, domain.ErrCatalogUnavailable, fmt.Errorf("iam: fetch all plans: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, unavailableStatus(req, resp, domain.ErrCatalogUnavailable, fmt.Errorf("iam: fetch all plans: unexpected status %d", resp.StatusCode))
	}

	var body internalPlansResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("iam: decode all plans response: %w", err)
	}
	plans := make([]*domain.Plan, len(body.Plans))
	for i := range body.Plans {
		p := body.Plans[i]
		plans[i] = &p
	}
	return plans, nil
}

// FetchTenantSubscription fetches a tenant's current plan and state from iam-org-membership (I-17).
// Path: GET {IAM_ORG_BASE_URL}/api/v1/internal/tenants/{id}/plan-context
func (c *Client) FetchTenantSubscription(ctx context.Context, tenantID uuid.UUID) (*port.TenantSubscription, error) {
	url := fmt.Sprintf("%s/api/v1/internal/tenants/%s/plan-context", c.orgBaseURL, tenantID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("iam: build request: %w", err)
	}
	setServiceIdentityHeaders(req, tenantID.String())

	resp, err := c.do(req, depOrg, opPlanContext)
	if err != nil {
		return nil, unavailable(req, domain.ErrUpstreamUnavailable, fmt.Errorf("iam: fetch subscription for %s: %w", tenantID, err))
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusNotFound:
		// Only Core's own answer means the tenant is gone (purged or
		// offboarded, soft-deleted rows are hidden from I-17). A 404 from a
		// wrong base URL, a renamed route or the mesh must stay retryable:
		// callers forfeit paid add-on packs on ErrTenantNotFound (T-1, E-9).
		if isTenantNotFoundProblem(resp) {
			return nil, domain.ErrTenantNotFound
		}
		return nil, fmt.Errorf("iam: fetch subscription for %s: 404 without errorCode %s", tenantID, tenantNotFoundCode)
	case http.StatusOK:
	default:
		return nil, unavailableStatus(req, resp, domain.ErrUpstreamUnavailable, fmt.Errorf("iam: fetch subscription for %s: unexpected status %d", tenantID, resp.StatusCode))
	}

	var out port.TenantSubscription
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("iam: decode subscription response: %w", err)
	}
	return &out, nil
}

// tenantNotFoundCode is iam-org-membership's RFC 9457 errorCode for an
// unknown tenant on I-17 (domain ErrTenantNotFound, upper-snake).
const tenantNotFoundCode = "TENANT_NOT_FOUND"

// isTenantNotFoundProblem reports whether a 404 body is Core's
// application/problem+json with errorCode TENANT_NOT_FOUND.
func isTenantNotFoundProblem(resp *http.Response) bool {
	var p struct {
		ErrorCode string `json:"errorCode"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&p); err != nil {
		return false
	}
	return strings.EqualFold(p.ErrorCode, tenantNotFoundCode)
}
