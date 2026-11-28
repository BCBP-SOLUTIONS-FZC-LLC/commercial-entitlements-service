package unit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// D-030: ENT-O1 optimistic locking on record_version (LLD ENT-O1, §5.1, §9.1,
// §17 optimistic_lock_conflict). 0 = new override; otherwise the stored version.

func e1Req(tenant uuid.UUID, value int64, rv int64) port.SetOverrideRequest {
	v := value
	return port.SetOverrideRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit,
		Value: &v, Reason: "record_version test", SetBy: uuid.New(), RecordVersion: rv,
	}
}

func requireLockConflict(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var de *domain.DomainError
	require.True(t, errors.As(err, &de), "want *domain.DomainError, got %T: %v", err, err)
	assert.Equal(t, domain.ErrOptimisticLockConflict.Error(), de.Code)
	assert.ErrorIs(t, err, domain.ErrOptimisticLockConflict)
}

func TestE1_StaleVersion_Conflict_NothingWritten(t *testing.T) {
	rec := &capturingAuditRecorder{}
	svc, overrides := overrideServiceWithRecorder(rec)
	tenant := uuid.New()
	_, err := svc.SetOverride(context.Background(), e1Req(tenant, 100, 0))
	require.NoError(t, err)

	_, err = svc.SetOverride(context.Background(), e1Req(tenant, 999, 5))
	requireLockConflict(t, err)

	stored, _ := overrides.Get(context.Background(), tenant, domain.LimitKeyTenderLimit)
	assert.Equal(t, int64(100), *stored.Value, "override must not change")
	assert.Equal(t, int64(1), stored.RecordVersion)
	hist, _ := overrides.ListHistory(context.Background(), tenant, domain.LimitKeyTenderLimit)
	assert.Len(t, hist, 1, "no history row for the rejected write")
	assert.Len(t, rec.entries, 1, "no audit entry for the rejected write")
}

func TestE1_CorrectVersion_Updates_VersionPlusOne(t *testing.T) {
	svc, overrides, _ := newOverrideService()
	tenant := uuid.New()
	_, err := svc.SetOverride(context.Background(), e1Req(tenant, 100, 0))
	require.NoError(t, err)

	ov, err := svc.SetOverride(context.Background(), e1Req(tenant, 200, 1))
	require.NoError(t, err)
	assert.Equal(t, int64(2), ov.RecordVersion)
	stored, _ := overrides.Get(context.Background(), tenant, domain.LimitKeyTenderLimit)
	assert.Equal(t, int64(200), *stored.Value)
}

func TestE1_ZeroOnNew_Creates(t *testing.T) {
	svc, _, _ := newOverrideService()
	ov, err := svc.SetOverride(context.Background(), e1Req(uuid.New(), 100, 0))
	require.NoError(t, err)
	assert.Equal(t, int64(1), ov.RecordVersion)
}

func TestE1_ZeroOnExisting_Conflict(t *testing.T) {
	rec := &capturingAuditRecorder{}
	svc, overrides := overrideServiceWithRecorder(rec)
	tenant := uuid.New()
	_, err := svc.SetOverride(context.Background(), e1Req(tenant, 100, 0))
	require.NoError(t, err)

	_, err = svc.SetOverride(context.Background(), e1Req(tenant, 300, 0))
	requireLockConflict(t, err)
	stored, _ := overrides.Get(context.Background(), tenant, domain.LimitKeyTenderLimit)
	assert.Equal(t, int64(100), *stored.Value)
	hist, _ := overrides.ListHistory(context.Background(), tenant, domain.LimitKeyTenderLimit)
	assert.Len(t, hist, 1)
	assert.Len(t, rec.entries, 1)
}

func TestE1_NonZeroOnNew_Conflict_NothingWritten(t *testing.T) {
	rec := &capturingAuditRecorder{}
	svc, overrides := overrideServiceWithRecorder(rec)
	tenant := uuid.New()
	_, err := svc.SetOverride(context.Background(), e1Req(tenant, 100, 3))
	requireLockConflict(t, err)
	_, getErr := overrides.Get(context.Background(), tenant, domain.LimitKeyTenderLimit)
	assert.ErrorIs(t, getErr, domain.ErrOverrideNotFound)
	hist, _ := overrides.ListHistory(context.Background(), tenant, domain.LimitKeyTenderLimit)
	assert.Empty(t, hist)
	assert.Empty(t, rec.entries)
}

// Concurrent path: both requests pass the service check with the same version;
// the repository guard (0 rows) rejects the loser. That must be a 409 domain
// error, not a wrapped sentinel that HandleError turns into a 500.
func TestE1_RepositoryGuardConflict_IsDomainConflict(t *testing.T) {
	svc, overrides, _ := newOverrideService()
	overrides.upsertErr = domain.ErrOptimisticLockConflict
	_, err := svc.SetOverride(context.Background(), e1Req(uuid.New(), 100, 0))
	requireLockConflict(t, err)
}

// A failing read of the stored row must not be taken as "no row".
func TestE1_GetError_NotTreatedAsNew(t *testing.T) {
	svc, overrides, _ := newOverrideService()
	overrides.getErr = errors.New("db down")
	_, err := svc.SetOverride(context.Background(), e1Req(uuid.New(), 100, 0))
	require.Error(t, err)
	var de *domain.DomainError
	assert.False(t, errors.As(err, &de), "a read failure is not a domain error: %v", err)
}
