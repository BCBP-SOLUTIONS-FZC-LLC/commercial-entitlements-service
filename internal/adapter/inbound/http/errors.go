// Package http — error handling is fully delegated to platform-gincommon's
// RFC 9457 implementation. All error responses are written via
// gincommon.AbortWithProblem; the DomainError → HTTP status mapping is
// encapsulated in HandleError.
package http

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// HandleError maps a service error to an HTTP response using gincommon's
// RFC 9457 problem detail format and aborts the handler chain.
func HandleError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	var de *domain.DomainError
	if errors.As(err, &de) {
		prob := domainErrorToProblem(de)
		gincommon.AbortWithProblem(c, prob)
		return
	}
	logUnexpectedError(c, err)
	gincommon.AbortWithProblem(c, problem.NewInternalError(err))
}

// contextKeyErrorLogger is the gin context key under which the router stores
// the service logger for HandleError (D-038).
const contextKeyErrorLogger = "ce.errorLogger"

// errorLoggerMiddleware makes the configured logger available to HandleError.
func errorLoggerMiddleware(l gincommon.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if l != nil {
			c.Set(contextKeyErrorLogger, l)
		}
		c.Next()
	}
}

// logUnexpectedError writes the cause of a generic 500 to the server log only
// (D-038). The response body stays the generic internal-error problem.
func logUnexpectedError(c *gin.Context, err error) {
	v, ok := c.Get(contextKeyErrorLogger)
	if !ok {
		return
	}
	l, ok := v.(gincommon.Logger)
	if !ok || l == nil {
		return
	}
	l.Error("unhandled error: responding 500", map[string]interface{}{
		"error":      err.Error(),
		"request_id": gincommon.RequestIDFromContext(c),
		"trace_id":   gincommon.TraceIDFromContext(c),
		"method":     c.Request.Method,
		"route":      c.FullPath(),
	})
}

// domainErrorToProblem converts a DomainError to a *problem.Error.
// Every mapped problem carries the domain code (LLD §17 snake_case, e.g.
// "reason_required") as its errorCode, instead of the generic type code (D-012).
// Unmapped errors stay a plain 500 with the generic INTERNAL_ERROR code.
func domainErrorToProblem(de *domain.DomainError) *problem.Error {
	status := statusForCode(de.Code)
	switch status {
	case http.StatusNotFound:
		return problem.NewNotFoundError(de.Message).WithCode(de.Code)
	case http.StatusForbidden:
		return problem.NewForbiddenError(de.Message).WithCode(de.Code)
	case http.StatusBadRequest:
		return problem.NewBadRequestError(de.Message).WithCode(de.Code)
	case http.StatusConflict:
		return problem.NewConflictError(de.Message).WithCode(de.Code)
	case http.StatusServiceUnavailable:
		return problem.NewServiceUnavailableError(de.Message).WithCode(de.Code)
	default:
		return problem.NewInternalError(de)
	}
}

// statusForCode maps domain error codes to HTTP status codes.
func statusForCode(code string) int {
	switch code {
	case domain.ErrTenantNotFound.Error(),
		domain.ErrOverrideNotFound.Error(),
		domain.ErrAddonNotFound.Error(),
		domain.ErrPlanNotFound.Error(),
		domain.ErrSnapshotNotFound.Error(),
		domain.ErrTrialAssignmentNotFound.Error(),
		domain.ErrTrialOverrideNotFound.Error(),
		domain.ErrShortfallNotFound.Error():
		return http.StatusNotFound

	case domain.ErrForbidden.Error(),
		domain.ErrOperatorRoleRequired.Error():
		return http.StatusForbidden

	case domain.ErrInvalidLimitKey.Error(),
		domain.ErrInvalidValue.Error(),
		domain.ErrReasonRequired.Error(),
		domain.ErrExpiresAtInPast.Error(),
		domain.ErrTrialEndsAtInPast.Error(),
		domain.ErrInvalidProfile.Error(),
		domain.ErrInvalidAction.Error(),
		domain.ErrTokensRequired.Error(),
		domain.ErrInvalidPeriodStart.Error(),
		domain.ErrDispositionRefRequired.Error(),
		domain.ErrRPSCannotBeUnlimited.Error():
		return http.StatusBadRequest

	case domain.ErrShortfallAlreadyResolved.Error(),
		domain.ErrTrialAlreadyActive.Error(),
		domain.ErrPackPartiallyUsed.Error(),
		domain.ErrDrawdownAlreadyRecorded.Error(),
		domain.ErrOptimisticLockConflict.Error(),
		domain.ErrConcurrentUpdate.Error():
		return http.StatusConflict

	case domain.ErrRequestTimeout.Error():
		return http.StatusServiceUnavailable

	case domain.ErrDBUnavailable.Error(),
		domain.ErrDependencyUnavailable.Error(),
		domain.ErrUpstreamUnavailable.Error(),
		domain.ErrCatalogUnavailable.Error():
		return http.StatusServiceUnavailable

	default:
		return http.StatusInternalServerError
	}
}
