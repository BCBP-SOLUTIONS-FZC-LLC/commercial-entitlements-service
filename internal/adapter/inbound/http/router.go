// Package http provides the inbound HTTP adapter. All routing and middleware
// wiring lives here — cmd/server/main.go constructs dependencies and passes
// them in via RouterConfig.
package http

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	apispec "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/api"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// Pinger is the health-check interface for dependencies (Postgres, Valkey, outbox, consumers).
type Pinger interface {
	Health(ctx context.Context) error
}

// DocsConfig controls Swagger UI / AsyncAPI access.
type DocsConfig struct {
	Environment string
	Enabled     bool
	AuthToken   string
}

// RouterConfig carries all dependencies the router needs.
type RouterConfig struct {
	GinConfig gincommon.Config
	Docs      DocsConfig

	EntitlementHandler *EntitlementHandler
	OverrideHandler    *OverrideHandler
	AddonHandler       *AddonHandler
	ShortfallHandler   *ShortfallHandler
	TrialHandler       *TrialHandler
	PlansHandler       *PlansHandler

	// BillingPrincipal is Billing's mTLS principal
	// ("cluster.local/ns/billing/sa/commercial-billing"). A request carrying it
	// in X-Forwarded-Client-Cert is admitted to the internal group and confined
	// to GET ENT-I1 (B-2). Empty disables principal admission.
	BillingPrincipal string

	// UsageMeteringPrincipal is Usage & Metering's mTLS principal
	// ("cluster.local/ns/commercial/sa/commercial-usage-metering"). A request
	// carrying it is admitted to the internal group, and when set it is the
	// only caller admitted to ENT-I3 (UM-OQ-3). Empty leaves ENT-I3 open to
	// any admitted internal caller (local dev without a mesh).
	UsageMeteringPrincipal string

	// ReadPrincipals are the mTLS principals of the other callers admitted to
	// read ENT-I1 only (Helm readCallers: the AI team's Retrieval and
	// Generation API, C-1; Workflow Definition W-3 and Execution W-4). Each is
	// admitted to the internal group and confined to GET ENT-I1, like Billing.
	ReadPrincipals []string

	Postgres  Pinger
	Cache     Pinger
	Outbox    Pinger
	Liveness  []Pinger
	Consumers []Pinger
}

// Router wraps a gin.Engine and exposes the http.Handler.
type Router struct {
	engine *gin.Engine
}

// Handler returns the http.Handler for use with http.Server.
func (r *Router) Handler() http.Handler {
	return r.engine
}

// maxBodyBytes caps operator write bodies (D-031). The LLD sets no limit; this
// is the 1 MiB every sibling IAM service uses. When the body exceeds it,
// http.MaxBytesReader makes ShouldBindJSON return an *http.MaxBytesError, which
// gincommon.BindingError maps to 413 PAYLOAD_TOO_LARGE.
const maxBodyBytes int64 = 1 << 20 // 1 MiB

// maxBodySize wraps the request body with an http.MaxBytesReader for any
// method that can carry a body (POST/PUT/PATCH), so oversized payloads are
// rejected at the JSON-decode layer (413) rather than being buffered in full.
func maxBodySize() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			// A declared length over the cap is refused before reading: the JSON
			// decoder stops at the end of the object, so padding after a small
			// object would never reach the MaxBytesReader limit (LLD rev 1.62 (12)).
			if c.Request.ContentLength > maxBodyBytes {
				gincommon.AbortWithProblem(c, gincommon.BindingError(&http.MaxBytesError{Limit: maxBodyBytes}))
				return
			}
			if c.Request.Body != nil {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
			}
		}
		c.Next()
	}
}

// NewRouter wires up all routes with gincommon middleware:
//   - ObservabilityMiddlewares (Prometheus, OTel tracing, request logging)
//   - ProtectedMiddlewares (gateway identity headers: x-user-id and x-tenant-id
//     required, x-tenant-roles read; no JWT is verified, LLD §5.1)
//
// Route groups:
//   - GET  /api/v1/internal/tenants/:id/entitlements  (ENT-I1)
//   - GET  /api/v1/tenants/:id/entitlements            (ENT-T1 — tenant-scoped, gateway headers)
//   - /api/v1/operator/**                              (operator endpoints)
func NewRouter(cfg RouterConfig) *Router {
	engine := gin.New()
	// Route on the escaped path (values are still unescaped). Istio's BASE
	// path normalisation does not decode %2F, so ".../entitlements%2Fdrawdown"
	// misses the ENT-I3 DENY policy's suffix match; with RawPath routing it
	// matches no route here (404) instead of reaching ENT-I3 (UM-OQ-3).
	engine.UseRawPath = true
	// A known path with an unsupported method answers 405 Method Not Allowed,
	// not 404; gincommon's error handler renders it as an RFC 9457 problem.
	engine.HandleMethodNotAllowed = true

	// ObservabilityMiddlewares installs Prometheus + OTel spans + access log +
	// request timeout. Must be first so all other handlers are traced.
	obsMiddlewares := gincommon.ObservabilityMiddlewares(cfg.GinConfig)
	engine.Use(obsMiddlewares...)

	// ── Health / readiness ───────────────────────────────────────────────
	engine.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	engine.GET("/readyz", func(c *gin.Context) {
		ctx := c.Request.Context()
		checks := map[string]Pinger{
			"postgres": cfg.Postgres,
			"cache":    cfg.Cache,
			"outbox":   cfg.Outbox,
		}
		for name, p := range checks {
			if p == nil {
				continue
			}
			if err := p.Health(ctx); err != nil {
				notReady(c, cfg.GinConfig.Logger, "readyz", "dependency", name, err)
				return
			}
		}
		for i, p := range cfg.Consumers {
			if err := p.Health(ctx); err != nil {
				notReady(c, cfg.GinConfig.Logger, "readyz", "consumer", i, err)
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	engine.GET("/livez", func(c *gin.Context) {
		ctx := c.Request.Context()
		for i, p := range cfg.Liveness {
			if err := p.Health(ctx); err != nil {
				notReady(c, cfg.GinConfig.Logger, "livez", "check", i, err)
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// ── AsyncAPI spec endpoint ────────────────────────────────────────────
	engine.GET("/asyncapi.yaml", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/yaml; charset=utf-8", apispec.AsyncAPISpec)
	})

	// ── Docs (Swagger + AsyncAPI UI) ─────────────────────────────────────
	if cfg.Docs.Enabled {
		registerDocsRoutes(engine, cfg.Docs)
	}

	// ── API v1 routes ─────────────────────────────────────────────────────
	api := engine.Group("/api/v1")

	// Internal service-to-service routes (ENT-I1, ENT-I2, ENT-I3).
	// internalServiceRequired admits x-service-token callers, and Billing,
	// Usage & Metering and the ENT-I1 read callers by their mTLS principals;
	// readOnlyCallers confines Billing and the read callers to GET ENT-I1;
	// drawdownCallerRequired confines ENT-I3 to Usage & Metering's principal
	// (UM-OQ-3).
	internal := api.Group("/internal")
	internal.Use(internalServiceRequired(cfg.BillingPrincipal, append([]string{cfg.UsageMeteringPrincipal}, cfg.ReadPrincipals...)...))
	internal.Use(readOnlyCallers(cfg.BillingPrincipal, cfg.ReadPrincipals...))
	{
		internalTenant := internal.Group("/tenants/:id")
		internalTenant.Use(tenantIDGate())
		internalTenant.GET("/entitlements", cfg.EntitlementHandler.GetEffectiveSetInternal)                                                        // ENT-I1
		internalTenant.POST("/entitlements/recompute", cfg.EntitlementHandler.Recompute)                                                           // ENT-I1b
		internalTenant.GET("/plans/current", cfg.PlansHandler.GetCurrentPlan)                                                                      // ENT-I2
		internalTenant.POST("/entitlements/drawdown", drawdownCallerRequired(cfg.UsageMeteringPrincipal), cfg.AddonHandler.RecordDrawdownInternal) // ENT-I3
	}

	// Tenant-scoped routes (ENT-T1): identity from the gateway headers
	// (x-user-id, x-tenant-id, x-tenant-roles; LLD §5.1/§5.2); no JWT is verified.
	tenantRoutes := api.Group("/tenants/:id")
	tenantRoutes.Use(gincommon.ProtectedMiddlewares(cfg.GinConfig)...)
	tenantRoutes.Use(tenantIDGate(), tenantAdminRequired())
	{
		tenantRoutes.GET("/entitlements", cfg.EntitlementHandler.GetEffectiveSetTenant) // ENT-T1
	}

	// Operator admin routes.
	operator := api.Group("/operator")
	operator.Use(gincommon.ProtectedMiddlewares(cfg.GinConfig)...)
	operator.Use(operatorRequired())
	operator.Use(maxBodySize()) // D-031: 413 over maxBodyBytes
	{
		opTenant := operator.Group("/tenants/:id")
		opTenant.Use(tenantIDGate())

		// Effective set read (HLD §11.4).
		opTenant.GET("/entitlements", cfg.EntitlementHandler.GetEffectiveSetOperator)

		// Overrides (ENT-O1, ENT-O2).
		opOverrides := opTenant.Group("/entitlements/overrides")
		opOverrides.GET("", cfg.OverrideHandler.List) // ENT-O1
		opOverrides.GET("/:limitKey", cfg.OverrideHandler.Get)
		opOverrides.PUT("/:limitKey", cfg.OverrideHandler.Set)       // ENT-O1 set
		opOverrides.DELETE("/:limitKey", cfg.OverrideHandler.Remove) // ENT-O2 remove
		opOverrides.GET("/:limitKey/history", cfg.OverrideHandler.History)

		// Trial (ENT-O3, ENT-O4).
		opTenant.PUT("/entitlements/trial-profile", cfg.TrialHandler.AssignProfile) // ENT-O3
		opTenant.GET("/entitlements/trial-profile", cfg.TrialHandler.GetAssignment)
		opTenant.DELETE("/entitlements/trial-profile", cfg.TrialHandler.PurgeTrial)
		opTenant.GET("/entitlements/trial-overrides", cfg.TrialHandler.ListOverrides)         // ENT-O4 list
		opTenant.PUT("/entitlements/trial-overrides/:limitKey", cfg.TrialHandler.SetOverride) // ENT-O4 set
		opTenant.DELETE("/entitlements/trial-overrides/:limitKey", cfg.TrialHandler.RemoveOverride)

		// Addons (ENT-O5).
		opAddons := opTenant.Group("/entitlements/addons")
		opAddons.GET("", cfg.AddonHandler.List)               // ENT-O5 list
		opAddons.POST("", cfg.AddonHandler.Add)               // ENT-O5 add
		opAddons.DELETE("/:addonId", cfg.AddonHandler.Remove) // ENT-O5 remove
		opAddons.GET("/drawdowns", cfg.AddonHandler.ListDrawdowns)

		// Shortfalls (ENT-O6, ENT-O7; ENT-D11, HLD §11.4).
		opAddons.GET("/shortfalls", cfg.ShortfallHandler.List)                                // ENT-O6, one tenant
		opTenant.PATCH("/quota-addon-shortfalls/:shortfall_id", cfg.ShortfallHandler.Resolve) // ENT-O7
		operator.GET("/quota-addon-shortfalls", cfg.ShortfallHandler.ListAllTenants)          // ENT-O6, all tenants

		// Plan catalog (operator visibility).
		opPlans := operator.Group("/plans")
		opPlans.GET("", cfg.PlansHandler.ListPlans)
		opPlans.POST("/:planCode/refresh", cfg.PlansHandler.RefreshCatalog)
	}

	return &Router{engine: engine}
}

// registerDocsRoutes adds Swagger UI (with BCBP dark theme) and AsyncAPI Studio endpoints.
// Security headers (X-Frame-Options, CSP) are applied to every docs response.
// In production the token comparison uses crypto/subtle.ConstantTimeCompare to
// avoid a timing side-channel that could recover the token byte by byte.
func registerDocsRoutes(engine *gin.Engine, docs DocsConfig) {
	secHeaders := func(c *gin.Context) {
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy",
			"default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; "+
				"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; "+
				"img-src 'self' data:; font-src 'self' data: https://fonts.gstatic.com; "+
				"connect-src 'self'")
		c.Next()
	}

	var authMiddleware gin.HandlerFunc = func(c *gin.Context) { c.Next() }
	if docs.AuthToken != "" {
		// Constant-time compare (crypto/subtle) rather than != — a plain
		// string compare short-circuits on the first differing byte, a
		// timing side-channel an attacker could use to recover the token
		// one byte at a time.
		want := []byte("Bearer " + docs.AuthToken)
		authMiddleware = func(c *gin.Context) {
			got := []byte(c.GetHeader("Authorization"))
			if len(got) != len(want) || subtle.ConstantTimeCompare(got, want) != 1 {
				c.Status(http.StatusUnauthorized)
				c.Abort()
				return
			}
			c.Next()
		}
	}

	// Swagger UI — /swagger/*any.
	// The docs/swagger package is blank-imported in cmd/server/main.go so its
	// init() registers the spec with the swag runtime before this runs.
	// /index.css is intercepted to inject the BCBP dark theme (Swagger UI 4+
	// loads index.css; older builds used swagger-theme.css — keep both).
	// swagger-initializer.js is intercepted to apply definition-order sorting.
	stdSwagger := ginSwagger.WrapHandler(swaggerFiles.Handler)
	engine.GET("/swagger/*any", secHeaders, authMiddleware, func(c *gin.Context) {
		switch {
		case strings.HasSuffix(c.Request.URL.Path, "/index.css"),
			strings.HasSuffix(c.Request.URL.Path, "/swagger-theme.css"):
			SwaggerThemeHandler(c)
		case strings.HasSuffix(c.Request.URL.Path, "/swagger-initializer.js"):
			SwaggerInitializerHandler(c)
		default:
			stdSwagger(c)
		}
	})

	// AsyncAPI event-contract viewer — /asyncapi.
	engine.GET("/asyncapi", secHeaders, authMiddleware, func(c *gin.Context) {
		AsyncAPIHandler(c)
	})
}

// notReady answers a failed health check with a 503 NOT_READY problem that
// names the failing check (an extension member) but carries no error text,
// which can hold hostnames or SQL (RFC 9457 adoption §10). The cause is
// logged instead.
func notReady(c *gin.Context, log gincommon.Logger, probe, kind string, which any, err error) {
	if log != nil {
		log.Warn("health check failed", map[string]interface{}{
			"probe": probe, kind: which, "error": err.Error(),
		})
	}
	gincommon.AbortWithProblem(c, problem.NewError(problemNotReady, "A health check failed.").
		WithExtension(kind, which))
}
