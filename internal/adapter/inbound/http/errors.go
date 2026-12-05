// Package http — every error response is an RFC 9457 problem rendered by
// platform-gincommon (ObservabilityMiddlewares' global error handler). This
// file only translates the core's domain errors into platform-gincommon
// problem errors: the core does not import HTTP types (.go-arch-lint.yml), so
// the translation sits at the adapter boundary, in one place, and handlers
// stay thin (HandleError). Status, serialisation, trace/tenant enrichment and
// logging belong to platform-gincommon.
package http

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// Problem types of this service (codes and names in codes.go).
var (
	problemSnapshotNotFound        = problem.MustType(ProblemDomain, TypeSnapshotNotFound, "Entitlements not found", http.StatusNotFound, CodeSnapshotNotFound)
	problemTenantNotFound          = problem.MustType(ProblemDomain, TypeTenantNotFound, "Tenant not found", http.StatusNotFound, CodeTenantNotFound)
	problemOverrideNotFound        = problem.MustType(ProblemDomain, TypeOverrideNotFound, "Override not found", http.StatusNotFound, CodeOverrideNotFound)
	problemAddonNotFound           = problem.MustType(ProblemDomain, TypeAddonNotFound, "Add-on pack not found", http.StatusNotFound, CodeAddonNotFound)
	problemPlanNotFound            = problem.MustType(ProblemDomain, TypePlanNotFound, "Plan not found", http.StatusNotFound, CodePlanNotFound)
	problemTrialAssignmentNotFound = problem.MustType(ProblemDomain, TypeTrialAssignmentNotFound, "Trial assignment not found", http.StatusNotFound, CodeTrialAssignmentNotFound)
	problemTrialOverrideNotFound   = problem.MustType(ProblemDomain, TypeTrialOverrideNotFound, "Trial override not found", http.StatusNotFound, CodeTrialOverrideNotFound)
	problemShortfallNotFound       = problem.MustType(ProblemDomain, TypeShortfallNotFound, "Shortfall not found", http.StatusNotFound, CodeShortfallNotFound)

	problemOperatorRoleRequired = problem.MustType(ProblemDomain, TypeOperatorRoleRequired, "Operator role required", http.StatusForbidden, CodeOperatorRoleRequired)

	problemInvalidAction = problem.MustType(ProblemDomain, TypeInvalidAction, "Action not allowed", http.StatusBadRequest, CodeInvalidAction)

	problemShortfallAlreadyResolved = problem.MustType(ProblemDomain, TypeShortfallAlreadyResolved, "Shortfall already resolved", http.StatusConflict, CodeShortfallAlreadyResolved)
	problemTrialAlreadyActive       = problem.MustType(ProblemDomain, TypeTrialAlreadyActive, "Trial already active", http.StatusConflict, CodeTrialAlreadyActive)
	problemPackPartiallyUsed        = problem.MustType(ProblemDomain, TypePackPartiallyUsed, "Add-on pack partially used", http.StatusConflict, CodePackPartiallyUsed)
	problemDrawdownAlreadyRecorded  = problem.MustType(ProblemDomain, TypeDrawdownAlreadyRecorded, "Drawdown already recorded", http.StatusConflict, CodeDrawdownAlreadyRecorded)
	problemOptimisticLockConflict   = problem.MustType(ProblemDomain, TypeOptimisticLockConflict, "Modified concurrently", http.StatusConflict, CodeOptimisticLockConflict)
	problemConcurrentUpdate         = problem.MustType(ProblemDomain, TypeConcurrentUpdate, "Concurrent update", http.StatusConflict, CodeConcurrentUpdate)

	problemDatabaseUnavailable   = problem.MustType(ProblemDomain, TypeDatabaseUnavailable, "Database unavailable", http.StatusServiceUnavailable, CodeDatabaseUnavailable)
	problemDependencyUnavailable = problem.MustType(ProblemDomain, TypeDependencyUnavailable, "Dependency unavailable", http.StatusServiceUnavailable, CodeDependencyUnavailable)
	problemUpstreamUnavailable   = problem.MustType(ProblemDomain, TypeUpstreamUnavailable, "Upstream unavailable", http.StatusServiceUnavailable, CodeUpstreamUnavailable)
	problemCatalogUnavailable    = problem.MustType(ProblemDomain, TypeCatalogUnavailable, "Plan catalog unavailable", http.StatusServiceUnavailable, CodeCatalogUnavailable)
	problemNotReady              = problem.MustType(ProblemDomain, TypeNotReady, "Not ready", http.StatusServiceUnavailable, CodeNotReady)
)

// domainTypes maps each domain sentinel that is not a field validation error
// to its problem type.
var domainTypes = map[error]problem.Type{
	domain.ErrSnapshotNotFound:        problemSnapshotNotFound,
	domain.ErrTenantNotFound:          problemTenantNotFound,
	domain.ErrOverrideNotFound:        problemOverrideNotFound,
	domain.ErrAddonNotFound:           problemAddonNotFound,
	domain.ErrPlanNotFound:            problemPlanNotFound,
	domain.ErrTrialAssignmentNotFound: problemTrialAssignmentNotFound,
	domain.ErrTrialOverrideNotFound:   problemTrialOverrideNotFound,
	domain.ErrShortfallNotFound:       problemShortfallNotFound,

	domain.ErrForbidden:            problem.TypeForbidden,
	domain.ErrOperatorRoleRequired: problemOperatorRoleRequired,

	domain.ErrShortfallAlreadyResolved: problemShortfallAlreadyResolved,
	domain.ErrTrialAlreadyActive:       problemTrialAlreadyActive,
	domain.ErrPackPartiallyUsed:        problemPackPartiallyUsed,
	domain.ErrDrawdownAlreadyRecorded:  problemDrawdownAlreadyRecorded,
	domain.ErrOptimisticLockConflict:   problemOptimisticLockConflict,
	domain.ErrConcurrentUpdate:         problemConcurrentUpdate,

	domain.ErrDBUnavailable:         problemDatabaseUnavailable,
	domain.ErrDependencyUnavailable: problemDependencyUnavailable,
	domain.ErrUpstreamUnavailable:   problemUpstreamUnavailable,
	domain.ErrCatalogUnavailable:    problemCatalogUnavailable,
}

// fieldRule describes a field validation sentinel: the request field it is
// about by default (empty when only the call site knows), the fixed message
// (never the rejected value) and the field code.
type fieldRule struct{ field, message, code string }

var fieldRules = map[error]fieldRule{
	domain.ErrInvalidLimitKey:        {"limit_key", "is not a known limit key", FieldCodeInvalidLimitKey},
	domain.ErrInvalidValue:           {"value", "is not a valid value", FieldCodeInvalidValue},
	domain.ErrRPSCannotBeUnlimited:   {"value", "cannot be unlimited for api_rate_limit_rps", FieldCodeRPSCannotBeUnlimited},
	domain.ErrExpiresAtInPast:        {"expires_at", "must be in the future", FieldCodeExpiresAtInPast},
	domain.ErrTrialEndsAtInPast:      {"ends_at", "must be in the future", FieldCodeTrialEndsAtInPast},
	domain.ErrReasonRequired:         {"reason", "is required", FieldCodeReasonRequired},
	domain.ErrInvalidProfile:         {"profile", "must be one of: trial_specific, reduced_plan, full_plan, custom", FieldCodeInvalidProfile},
	domain.ErrInvalidAction:          {"", "is not valid for this change", FieldCodeInvalidAction},
	domain.ErrTokensRequired:         {"total_tokens", "must be greater than 0", FieldCodeTokensRequired},
	domain.ErrInvalidPeriodStart:     {"period_start", "is required", FieldCodeInvalidPeriodStart},
	domain.ErrDispositionRefRequired: {"disposition_ref", "is required for this resolution", FieldCodeDispositionRefRequired},
}

// HandleError reports a service error through platform-gincommon and aborts
// the handler chain. A domain error becomes its problem type; anything else
// is passed on unclassified, so platform-gincommon answers a generic 500 with
// no detail and counts it in platform_unclassified_errors_total.
func HandleError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	gincommon.AbortWithProblem(c, toProblem(err))
}

// toProblem translates err; it returns err itself when it is not a known
// domain error.
func toProblem(err error) error {
	var de *domain.DomainError
	if !errors.As(err, &de) {
		// A bare sentinel wrapped with fmt.Errorf (e.g. a repository's
		// ErrOptimisticLockConflict wrapped by the service) maps like the
		// DomainError it stands for.
		for sentinel := range fieldRules {
			if errors.Is(err, sentinel) {
				de = domain.NewError(sentinel, "")
				break
			}
		}
		for sentinel := range domainTypes {
			if de == nil && errors.Is(err, sentinel) {
				de = domain.NewError(sentinel, "")
			}
		}
		if de == nil {
			return err
		}
	}
	sentinel := sentinelOf(de)
	if rule, ok := fieldRules[sentinel]; ok {
		field := de.Field
		if field == "" {
			field = rule.field
		}
		if field == "" { // not about one field (e.g. removing a pack that is not active)
			return problem.NewError(problemInvalidAction, de.Message).WithCause(err).WithExtensions(de.Details)
		}
		p := problem.NewValidationError(problem.FieldError{Field: field, Message: rule.message, Code: rule.code}).
			WithCause(err).WithExtensions(de.Details)
		p.Detail = de.Message
		return p
	}
	if t, ok := domainTypes[sentinel]; ok {
		return problem.NewError(t, de.Message).WithCause(err).WithExtensions(de.Details)
	}
	if errors.Is(err, domain.ErrRequestTimeout) {
		return problem.NewServiceUnavailableError(de.Message).WithCode(problem.CodeRequestTimeout).WithCause(err)
	}
	return err
}

// sentinelOf returns the domain sentinel a DomainError carries by code.
func sentinelOf(de *domain.DomainError) error {
	for sentinel := range fieldRules {
		if de.Code == sentinel.Error() {
			return sentinel
		}
	}
	for sentinel := range domainTypes {
		if de.Code == sentinel.Error() {
			return sentinel
		}
	}
	return nil
}
