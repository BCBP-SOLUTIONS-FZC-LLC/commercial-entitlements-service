package http

// Error codes and type names of this service's RFC 9457 problems (the
// errorCode member and the last segment of the type URI
// https://errors.company.com/entitlements/<name>). Constants only: the
// problem types are built from them in errors.go. The catalogue with statuses
// and meanings is docs/errors.md.
//
// Preserved code: CodeSnapshotNotFound is NOT_FOUND because ENT-I1 callers
// (Usage & Metering, the AI team) read 404 NOT_FOUND as "no entitlements held"
// and anything else as a caller fault (LLD §5.4). Codes the platform emits
// (VALIDATION_FAILED, UNAUTHORIZED, FORBIDDEN, ROUTE_NOT_FOUND,
// METHOD_NOT_ALLOWED, CONFLICT, REQUEST_TIMEOUT, INTERNAL_ERROR) come from
// platform-gincommon.
const (
	// ProblemDomain is the type URI domain segment of every service type.
	ProblemDomain = "entitlements"

	// 404
	CodeSnapshotNotFound        = "NOT_FOUND"
	TypeSnapshotNotFound        = "snapshot-not-found"
	CodeTenantNotFound          = "TENANT_NOT_FOUND"
	TypeTenantNotFound          = "tenant-not-found"
	CodeOverrideNotFound        = "OVERRIDE_NOT_FOUND"
	TypeOverrideNotFound        = "override-not-found"
	CodeAddonNotFound           = "ADDON_NOT_FOUND"
	TypeAddonNotFound           = "addon-not-found"
	CodePlanNotFound            = "PLAN_NOT_FOUND"
	TypePlanNotFound            = "plan-not-found"
	CodeTrialAssignmentNotFound = "TRIAL_ASSIGNMENT_NOT_FOUND"
	TypeTrialAssignmentNotFound = "trial-assignment-not-found"
	CodeTrialOverrideNotFound   = "TRIAL_OVERRIDE_NOT_FOUND"
	TypeTrialOverrideNotFound   = "trial-override-not-found"
	CodeShortfallNotFound       = "SHORTFALL_NOT_FOUND"
	TypeShortfallNotFound       = "shortfall-not-found"

	// 403
	CodeOperatorRoleRequired = "OPERATOR_ROLE_REQUIRED"
	TypeOperatorRoleRequired = "operator-role-required"

	// 400 that is not about one request field
	CodeInvalidAction = "INVALID_ACTION"
	TypeInvalidAction = "invalid-action"

	// 409
	CodeShortfallAlreadyResolved = "SHORTFALL_ALREADY_RESOLVED"
	TypeShortfallAlreadyResolved = "shortfall-already-resolved"
	CodeTrialAlreadyActive       = "TRIAL_ALREADY_ACTIVE"
	TypeTrialAlreadyActive       = "trial-already-active"
	CodePackPartiallyUsed        = "PACK_PARTIALLY_USED"
	TypePackPartiallyUsed        = "pack-partially-used"
	CodeDrawdownAlreadyRecorded  = "DRAWDOWN_ALREADY_RECORDED"
	TypeDrawdownAlreadyRecorded  = "drawdown-already-recorded"
	CodeOptimisticLockConflict   = "OPTIMISTIC_LOCK_CONFLICT"
	TypeOptimisticLockConflict   = "optimistic-lock-conflict"
	CodeConcurrentUpdate         = "CONCURRENT_UPDATE"
	TypeConcurrentUpdate         = "concurrent-update"

	// 503
	CodeDatabaseUnavailable   = "DATABASE_UNAVAILABLE"
	TypeDatabaseUnavailable   = "database-unavailable"
	CodeDependencyUnavailable = "DEPENDENCY_UNAVAILABLE"
	TypeDependencyUnavailable = "dependency-unavailable"
	CodeUpstreamUnavailable   = "UPSTREAM_UNAVAILABLE"
	TypeUpstreamUnavailable   = "upstream-unavailable"
	CodeCatalogUnavailable    = "CATALOG_UNAVAILABLE"
	TypeCatalogUnavailable    = "catalog-unavailable"
	CodeNotReady              = "NOT_READY"
	TypeNotReady              = "not-ready"

	// Field codes inside a 400 VALIDATION_FAILED problem's validationErrors.
	FieldCodeInvalidLimitKey        = "INVALID_LIMIT_KEY"
	FieldCodeInvalidValue           = "INVALID_VALUE"
	FieldCodeRPSCannotBeUnlimited   = "RPS_CANNOT_BE_UNLIMITED"
	FieldCodeExpiresAtInPast        = "EXPIRES_AT_IN_PAST"
	FieldCodeTrialEndsAtInPast      = "TRIAL_ENDS_AT_IN_PAST"
	FieldCodeReasonRequired         = "REASON_REQUIRED"
	FieldCodeInvalidProfile         = "INVALID_PROFILE"
	FieldCodeInvalidAction          = "INVALID_ACTION"
	FieldCodeTokensRequired         = "TOKENS_REQUIRED"
	FieldCodeInvalidPeriodStart     = "INVALID_PERIOD_START"
	FieldCodeDispositionRefRequired = "DISPOSITION_REF_REQUIRED"
)
