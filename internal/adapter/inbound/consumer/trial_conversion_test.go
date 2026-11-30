package consumer

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// D-044: TenantConverted takes the conversion path (trial data deleted with
// one AL-5 entry per trial override, keyed on the event id); offboarding and
// purge keep the plain purge (LLD §7.2 tenant-entitlements-q).
func TestTenantConsumer_Converted_UsesConversionPath(t *testing.T) {
	trial := &fakeTrialSvc{}
	c := NewTenantEventConsumer(nil, &fakeEffectiveSvc{}, trial, nopConsumerLogger{})
	tenantID := uuid.New()

	require.NoError(t, c.Handle(context.Background(), lifecycleEnv("evt-conv-1", "TenantConverted", tenantID)))
	assert.Equal(t, []convertCall{{tenantID: tenantID, eventID: "evt-conv-1"}}, trial.convertCalls)
	assert.Empty(t, trial.purgeCalls, "conversion must not take the unaudited purge")
}

func TestTenantConsumer_OffboardAndPurge_UsePlainPurge(t *testing.T) {
	for _, typ := range []string{"TenantOffboarded", "TenantMembershipsPurged"} {
		trial := &fakeTrialSvc{}
		c := NewTenantEventConsumer(nil, &fakeEffectiveSvc{}, trial, nopConsumerLogger{}).WithAddonForfeiter(&fakeAddonSvc{})
		tenantID := uuid.New()
		require.NoError(t, c.Handle(context.Background(), lifecycleEnv("evt-"+typ, typ, tenantID)), typ)
		assert.Equal(t, []uuid.UUID{tenantID}, trial.purgeCalls, typ)
		assert.Empty(t, trial.convertCalls, typ)
	}
}
