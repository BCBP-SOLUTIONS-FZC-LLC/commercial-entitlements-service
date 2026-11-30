package consumer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ENT-D13e: TenantConverted resets the token counter only when the reset is
// wired (FEATURE_CONVERSION_RESET), at the event's time.

type fakeResetter struct {
	tenants []uuid.UUID
	at      []time.Time
	err     error
}

func (f *fakeResetter) ResetConversionCounter(_ context.Context, id uuid.UUID, at time.Time) error {
	f.tenants = append(f.tenants, id)
	f.at = append(f.at, at)
	return f.err
}

func TestConverted_ResetWired_ResetsAtEventTime(t *testing.T) {
	r := &fakeResetter{}
	c := NewTenantEventConsumer(nil, &fakeEffectiveSvc{}, &fakeTrialSvc{}, nopConsumerLogger{}).WithConversionCounterReset(r)
	tenantID := uuid.New()
	env := lifecycleEnv("cr1", "TenantConverted", tenantID)
	env.Timestamp = time.Date(2026, 11, 18, 9, 30, 0, 0, time.UTC)

	require.NoError(t, c.Handle(context.Background(), env))
	assert.Equal(t, []uuid.UUID{tenantID}, r.tenants)
	assert.Equal(t, env.Timestamp, r.at[0])
}

func TestConverted_ResetNotWired_LeavesCounter(t *testing.T) {
	c := NewTenantEventConsumer(nil, &fakeEffectiveSvc{}, &fakeTrialSvc{}, nopConsumerLogger{})
	require.NoError(t, c.Handle(context.Background(), lifecycleEnv("cr2", "TenantConverted", uuid.New())))
}

func TestConverted_ResetError_FailsTheEvent(t *testing.T) {
	r := &fakeResetter{err: errors.New("db down")}
	c := NewTenantEventConsumer(nil, &fakeEffectiveSvc{}, &fakeTrialSvc{}, nopConsumerLogger{}).WithConversionCounterReset(r)
	assert.Error(t, c.Handle(context.Background(), lifecycleEnv("cr3", "TenantConverted", uuid.New())))
}

func TestOtherEvents_NeverReset(t *testing.T) {
	r := &fakeResetter{}
	c := NewTenantEventConsumer(nil, &fakeEffectiveSvc{}, &fakeTrialSvc{}, nopConsumerLogger{}).WithConversionCounterReset(r)
	for _, typ := range []string{"TenantOffboarded", "TenantSuspended", "TrialExpired"} {
		require.NoError(t, c.Handle(context.Background(), lifecycleEnv("cr-"+typ, typ, uuid.New())))
	}
	assert.Empty(t, r.tenants)
}
