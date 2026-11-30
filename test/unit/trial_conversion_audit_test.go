package unit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// D-044: on TenantConverted the trial data is deleted in one transaction with
// one AL-5 entry per deleted trial override, reason trial_conversion (LLD §7.2
// tenant-entitlements-q TenantConverted, ENT-D7, ENT-INV-7). The entry type is
// Audit Log's taxonomy name config.entitlement_override.removed: the LLD's
// config.override.removed is not in Audit Log's frozen vocabulary.

// seedTrialTenant stores a custom assignment and the given trial overrides.
func seedTrialTenant(t *testing.T, trials port.TrialRepository, tenantID uuid.UUID, ovs map[domain.LimitKey]int64) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, trials.UpsertAssignment(ctx, &domain.TenantTrialAssignment{
		TenantID: tenantID, PlanCode: "starter", Profile: domain.TrialProfileCustom,
		StartsAt: now, EndsAt: now.Add(30 * 24 * time.Hour), RecordVersion: 1,
	}))
	for k, v := range ovs {
		val := v
		require.NoError(t, trials.UpsertOverride(ctx, &domain.TrialEntitlementOverride{
			TenantID: tenantID, LimitKey: k, Value: &val, CreatedAt: now, UpdatedAt: now,
		}))
	}
}

func newAuditedTrialService(trials port.TrialRepository) (*service.TrialService, *capturingAuditRecorder) {
	rec := &capturingAuditRecorder{}
	tx := newTxRunnerWithAuditRecorder(rec)
	effect := newEffectSvc(newSnapshotRepo(), newOverrideRepo(), newAddonRepo(), trials, &fakeCatalogSvc{}, &fakeIAMClient{}, nil, tx)
	return service.NewTrialService(trials, effect, tx).WithLogger(port.NopLogger{}), rec
}

func TestConvertTrialForTenant_AuditsEachDeletedTrialOverride(t *testing.T) {
	ctx := context.Background()
	trials := newTrialRepo()
	tenantID := uuid.New()
	want := map[domain.LimitKey]int64{domain.LimitKeyTenderLimit: 4, domain.LimitKeyWorkflowTemplateLimit: 9}
	seedTrialTenant(t, trials, tenantID, want)
	svc, rec := newAuditedTrialService(trials)

	require.NoError(t, svc.ConvertTrialForTenant(ctx, tenantID, "evt-converted-1"))

	_, err := trials.GetAssignment(ctx, tenantID)
	assert.True(t, errors.Is(err, domain.ErrTrialAssignmentNotFound), "assignment deleted")
	left, _ := trials.ListOverrides(ctx, tenantID)
	assert.Empty(t, left, "trial overrides deleted")

	require.Len(t, rec.entries, len(want), "one AL-5 entry per deleted trial override")
	keys := map[string]bool{}
	for _, e := range rec.entries {
		require.NotNil(t, e.Target)
		k := domain.LimitKey(e.Target.ID)
		v, ok := want[k]
		require.True(t, ok, "unexpected target %q", e.Target.ID)
		assert.Equal(t, "config.entitlement_override.removed", e.EntryType)
		assert.Equal(t, "delete", e.Action)
		assert.Equal(t, "TenantConverted", e.SourceEventType)
		assert.Equal(t, "trial_entitlement_override", e.Target.Type)
		require.NotNil(t, e.TenantID)
		assert.Equal(t, tenantID, *e.TenantID)
		assert.Equal(t, "service_account", e.Actor.Type)
		assert.Equal(t, commercialSystemActorID, e.Actor.ID)
		assert.Equal(t, "trial_conversion", e.Metadata["reason"])
		assert.Equal(t, string(k), e.Metadata["limit_key"])
		assert.EqualValues(t, v, e.Metadata["old_value"])
		assert.Equal(t, "trial", e.Metadata["scope"])
		assert.False(t, e.OccurredAt.IsZero())
		require.NotEmpty(t, e.IdempotencyKey)
		keys[e.IdempotencyKey] = true
	}
	assert.Len(t, keys, len(want), "idempotency keys are distinct per override")
}

// A redelivered TenantConverted (same event id) reuses the same idempotency
// keys, so pending_audit_entries' ON CONFLICT (id) DO NOTHING keeps one entry.
func TestConvertTrialForTenant_IdempotencyKeyFromEvent(t *testing.T) {
	tenantID := uuid.New()
	ovs := map[domain.LimitKey]int64{domain.LimitKeyTenderLimit: 4}
	run := func(eventID string) string {
		trials := newTrialRepo()
		seedTrialTenant(t, trials, tenantID, ovs)
		svc, rec := newAuditedTrialService(trials)
		require.NoError(t, svc.ConvertTrialForTenant(context.Background(), tenantID, eventID))
		require.Len(t, rec.entries, 1)
		return rec.entries[0].IdempotencyKey
	}
	assert.Equal(t, run("evt-a"), run("evt-a"), "same event → same key")
	assert.NotEqual(t, run("evt-a"), run("evt-b"), "another event → another key")
}

func TestConvertTrialForTenant_NoTrialOverrides_NoAudit(t *testing.T) {
	trials := newTrialRepo()
	tenantID := uuid.New()
	seedTrialTenant(t, trials, tenantID, nil)
	svc, rec := newAuditedTrialService(trials)
	require.NoError(t, svc.ConvertTrialForTenant(context.Background(), tenantID, "evt-1"))
	assert.Empty(t, rec.entries)
	_, err := trials.GetAssignment(context.Background(), tenantID)
	assert.True(t, errors.Is(err, domain.ErrTrialAssignmentNotFound))
}

// Offboarding / purge (and the operator purge route) keep their behaviour:
// the LLD asks for the AL-5 entries only on TenantConverted.
func TestPurgeTrialForTenant_WritesNoAudit(t *testing.T) {
	trials := newTrialRepo()
	tenantID := uuid.New()
	seedTrialTenant(t, trials, tenantID, map[domain.LimitKey]int64{domain.LimitKeyTenderLimit: 4})
	svc, rec := newAuditedTrialService(trials)
	require.NoError(t, svc.PurgeTrialForTenant(context.Background(), tenantID))
	assert.Empty(t, rec.entries)
	left, _ := trials.ListOverrides(context.Background(), tenantID)
	assert.Empty(t, left)
}

func TestConvertTrialForTenant_DeleteError_ReturnsError(t *testing.T) {
	trials := newTrialRepo()
	tenantID := uuid.New()
	seedTrialTenant(t, trials, tenantID, map[domain.LimitKey]int64{domain.LimitKeyTenderLimit: 4})
	trials.deleteAllOvErr = errors.New("db down")
	svc, _ := newAuditedTrialService(trials)
	err := svc.ConvertTrialForTenant(context.Background(), tenantID, "evt-1")
	require.Error(t, err)
}
