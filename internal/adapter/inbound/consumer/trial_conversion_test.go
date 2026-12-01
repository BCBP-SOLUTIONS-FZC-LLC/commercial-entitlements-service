package consumer

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Offboarding and membership purge delete the trial data through the plain
// purge (LLD §7.2 tenant-entitlements-q).
func TestTenantConsumer_OffboardAndPurge_UsePlainPurge(t *testing.T) {
	for _, typ := range []string{"TenantOffboarded", "TenantMembershipsPurged"} {
		trial := &fakeTrialSvc{}
		c := NewTenantEventConsumer(nil, &fakeEffectiveSvc{}, trial, nopConsumerLogger{}).WithAddonForfeiter(&fakeAddonSvc{})
		tenantID := uuid.New()
		require.NoError(t, c.Handle(context.Background(), lifecycleEnv("evt-"+typ, typ, tenantID)), typ)
		assert.Equal(t, []uuid.UUID{tenantID}, trial.purgeCalls, typ)
	}
}
