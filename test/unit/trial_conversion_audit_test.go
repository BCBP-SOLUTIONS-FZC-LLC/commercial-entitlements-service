package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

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

// LLD 1.38: the automatic deletion of trial overrides at conversion or purge
// (and the operator purge route) is not audited.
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
