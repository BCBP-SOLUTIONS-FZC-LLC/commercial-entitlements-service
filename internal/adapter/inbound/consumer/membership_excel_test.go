// membership_excel_test.go — test functions matching commercial-entitlements-testing.xlsx
// Sheet: Consumer_Tests, rows MC-01 through MC-06.
package consumer

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MC-01: TenantMembershipsPurged → all data deleted (recompute triggered).
func TestMembershipConsumer_TenantMembershipsPurged_AllDataDeleted(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := membershipEnv("mc01", "TenantMembershipsPurged", uuid.New())
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Len(t, eff.recomputedWith, 1)
}

// MC-02: Duplicate TenantMembershipsPurged → no-op via processed_events.
func TestMembershipConsumer_TenantMembershipsPurged_Idempotent(t *testing.T) {
	eff := &fakeEffectiveSvc{}
	c := NewMembershipConsumer(&fakeInbox{duplicate: true}, eff, &fakeTrialSvc{}, nopConsumerLogger{})
	env := membershipEnv("mc02", "TenantMembershipsPurged", uuid.New())
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Empty(t, eff.recomputedWith, "duplicate must be a no-op")
}

// MC-03: Unknown membership event type → acked without side-effects.
func TestMembershipConsumer_UnknownEventType_AckUnknown(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := makeEnv("mc03", "MembershipFutureV2")
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Empty(t, eff.recomputedWith)
}

// MC-04: TenantStateChanged with an unrelated cause and no plan/status change → acked silently, no recompute.
func TestMembershipConsumer_TenantStateChanged_NonTrialCause_SilentAck(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := membershipEnv("mc04", "TenantStateChanged", uuid.New(), map[string]any{"cause": "Suspended"})
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Empty(t, eff.recomputedWith, "non-trial cause must not trigger recompute")
}

// MC-05: TenantStateChanged with TrialReactivated cause → recompute triggered.
func TestMembershipConsumer_TenantStateChanged_TrialReactivated_Recomputes(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := membershipEnv("mc05", "TenantStateChanged", uuid.New(), map[string]any{"cause": "TrialReactivated"})
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Len(t, eff.recomputedWith, 1)
}

// MC-06: TenantMembershipsPurged → overrides and trial rows purged (LLD §15.2
// steps 1-3), then recompute. The same event on tenant-entitlements-q does the
// same deletes; both are idempotent, so whichever queue delivers first wins.
func TestMembershipConsumer_TenantMembershipsPurged_PurgesOverridesAndTrial(t *testing.T) {
	eff := &fakeEffectiveSvc{}
	trial := &fakeTrialSvc{}
	ov := &fakeOverridePurger{}
	c := NewMembershipConsumer(nil, eff, trial, nopConsumerLogger{}).WithOverridePurger(ov)
	tenantID := uuid.New()
	env := membershipEnv("mc06", "TenantMembershipsPurged", tenantID)
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Len(t, eff.recomputedWith, 1)
	assert.Equal(t, []uuid.UUID{tenantID}, ov.calls)
	assert.Len(t, trial.purgeCalls, 1)
}

// A failed override or trial purge fails the inbox transaction (redelivery);
// nothing is recomputed.
func TestMembershipConsumer_TenantMembershipsPurged_PurgeError_Redelivers(t *testing.T) {
	for name, c := range map[string]func(*fakeEffectiveSvc) *MembershipConsumer{
		"overrides": func(eff *fakeEffectiveSvc) *MembershipConsumer {
			return NewMembershipConsumer(nil, eff, &fakeTrialSvc{}, nopConsumerLogger{}).
				WithOverridePurger(&fakeOverridePurger{err: errTenantStorage})
		},
		"trial": func(eff *fakeEffectiveSvc) *MembershipConsumer {
			return NewMembershipConsumer(nil, eff, &fakeTrialSvc{purgeErr: errTenantStorage}, nopConsumerLogger{}).
				WithOverridePurger(&fakeOverridePurger{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			eff := &fakeEffectiveSvc{}
			env := membershipEnv("mc06e", "TenantMembershipsPurged", uuid.New())
			require.Error(t, c(eff).Handle(context.Background(), env))
			assert.Empty(t, eff.recomputedWith)
		})
	}
}
