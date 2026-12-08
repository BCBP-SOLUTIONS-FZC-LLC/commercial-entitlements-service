package unit_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/eventbus"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// D-041: a recompute that changes the state, the trial profile or the feature
// flags but no limit must emit changed_keys as [] (LLD :1744), never null.
// The produced-event schema types changed_keys as an array, so null failed
// validation in the outbox, the recompute returned 500 and rolled back.

type d041Fixture struct {
	sub    *port.TenantSubscription
	trials *fakeTrialRepo
	tx     *fakeTxRunner
	svc    *service.EffectiveSetService
}

func newD041Fixture(state string) *d041Fixture {
	f := &d041Fixture{sub: sampleSub(uuid.New(), "pro", state), trials: newTrialRepo(), tx: newTxRunner()}
	iam := &fakeIAMClient{fetchSubFn: func(_ context.Context, _ uuid.UUID) (*port.TenantSubscription, error) {
		cp := *f.sub
		return &cp, nil
	}}
	f.svc = newEffectSvc(newSnapshotRepo(), newOverrideRepo(), newAddonRepo(), f.trials, &fakeCatalogSvc{}, iam, nil, f.tx).
		WithLogger(port.NopLogger{})
	return f
}

// recomputeTwice runs the first recompute, applies change, runs the second,
// and checks the second event's payload carries "changed_keys":[] and passes
// the produced-event schema.
func (f *d041Fixture) recomputeTwice(t *testing.T, change func()) {
	t.Helper()
	ctx := context.Background()
	first, err := f.svc.Recompute(ctx, f.sub.TenantID, domain.CauseManualRecompute)
	require.NoError(t, err)

	change()
	second, err := f.svc.Recompute(ctx, f.sub.TenantID, domain.CauseManualRecompute)
	require.NoError(t, err)
	assert.Equal(t, first.Version+1, second.Version, "snapshot version +1")

	f.tx.pub.mu.Lock()
	events := append([]*domain.DomainEvent(nil), f.tx.pub.events...)
	f.tx.pub.mu.Unlock()
	require.Len(t, events, 2, "one event per recompute")
	last := events[1]
	require.Equal(t, domain.EventTypeTenantEntitlementsChanged, last.Type)

	payload, err := json.Marshal(last.Data)
	require.NoError(t, err)
	assert.Contains(t, string(payload), `"changed_keys":[]`, "payload: %s", payload)

	codec, err := eventbus.NewValidatingCodec(eventbus.NoopCodec{})
	require.NoError(t, err)
	assert.NoError(t, codec.Validate(domain.EventTypeTenantEntitlementsChanged, payload), "payload: %s", payload)
}

func TestRecompute_StateOnlyChange_ChangedKeysEmptyArray(t *testing.T) {
	f := newD041Fixture("active")
	f.recomputeTwice(t, func() { f.sub.State = "suspended" })
}

func TestRecompute_TrialProfileOnlyChange_ChangedKeysEmptyArray(t *testing.T) {
	// samplePlan publishes no trial_profiles entry, so switching the profile
	// leaves the limits on the plan values: only trial_profile changes.
	f := newD041Fixture("trial")
	f.recomputeTwice(t, func() {
		require.NoError(t, f.trials.UpsertAssignment(context.Background(), &domain.TenantTrialAssignment{
			TenantID: f.sub.TenantID, PlanCode: "pro", Profile: domain.TrialProfileFullPlan,
			StartsAt: time.Now().UTC(), EndsAt: time.Now().UTC().Add(14 * 24 * time.Hour), RecordVersion: 1,
		}))
	})
}

func TestRecompute_FeatureFlagsOnlyChange_ChangedKeysEmptyArray(t *testing.T) {
	f := newD041Fixture("active")
	f.recomputeTwice(t, func() { f.sub.FeatureFlags = map[string]any{"sso_enabled": true} })
}
