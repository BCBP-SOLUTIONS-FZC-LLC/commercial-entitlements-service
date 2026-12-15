package http

// Infra handler stubs — exist only to carry swaggo annotations for the
// health/observability routes registered inline in router.go. Each function
// is never called; the real logic lives in the anonymous closures in
// router.go. swag reads the annotations from these stubs at doc-generation
// time and emits the operations into the spec.

import "github.com/gin-gonic/gin"

// Healthz godoc
//
//	@Summary	Liveness probe
//	@Description	Always returns 200 {"status":"ok"}. Kubernetes liveness probe — not wired to any dependency; use /readyz for dependency health.
//	@Tags		infra
//	@Produce	json
//	@Success	200	{object}	map[string]string	"{"status":"ok"}"
//	@Router		/healthz [get]
func Healthz(_ *gin.Context) {}

// Readyz godoc
//
//	@Summary	Readiness probe
//	@Description	Returns 200 when Postgres, Valkey and all SQS consumers are healthy. Returns 503 NOT_READY with a "dependency" extension field naming the failing check when any dependency is unhealthy.
//	@Tags		infra
//	@Produce	json,application/problem+json
//	@Success	200	{object}	map[string]string	"{"status":"ok"}"
//	@Failure	503	{object}	github_com_BCBP-SOLUTIONS-FZC-LLC_platform-gincommon_v2_pkg_problem.Problem	"dependency unhealthy — extension field names the check"
//	@Router		/readyz [get]
func Readyz(_ *gin.Context) {}

// Livez godoc
//
//	@Summary	Liveness deep check
//	@Description	Returns 200 when all registered liveness checks pass (e.g. the AL-5 audit runner is alive). Returns 503 when any check fails.
//	@Tags		infra
//	@Produce	json,application/problem+json
//	@Success	200	{object}	map[string]string	"{"status":"ok"}"
//	@Failure	503	{object}	github_com_BCBP-SOLUTIONS-FZC-LLC_platform-gincommon_v2_pkg_problem.Problem	"liveness check failed"
//	@Router		/livez [get]
func Livez(_ *gin.Context) {}

// AsyncAPIYAML godoc
//
//	@Summary	AsyncAPI spec (YAML)
//	@Description	Returns the embedded AsyncAPI 3.0 specification for all events produced and consumed by this service. Always available — not gated by DOCS_ENABLED.
//	@Tags		infra
//	@Produce	application/yaml
//	@Success	200	{string}	string	"AsyncAPI YAML"
//	@Router		/asyncapi.yaml [get]
func AsyncAPIYAML(_ *gin.Context) {}
