package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

func newMembershipConsumer() (*MembershipConsumer, *fakeEffectiveSvc) {
	eff := &fakeEffectiveSvc{}
	c := NewMembershipConsumer(nil, eff, &fakeTrialSvc{}, nopConsumerLogger{})
	return c, eff
}

func membershipEnv(id, eventType string, tenantID uuid.UUID, extra ...map[string]any) events.Envelope[json.RawMessage] {
	body := map[string]any{"tenant_id": tenantID.String(), "event_type": eventType, "occurred_at": time.Now()}
	for _, m := range extra {
		for k, v := range m {
			body[k] = v
		}
	}
	raw, _ := json.Marshal(body)
	return events.Envelope[json.RawMessage]{ID: id, Type: eventType, Payload: raw}
}

// ── TenantMembershipsPurged ───────────────────────────────────────────────

func TestMembershipConsumer_TenantMembershipsPurged_TriggersRecompute(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := membershipEnv("m1", "TenantMembershipsPurged", uuid.New())
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Len(t, eff.recomputedWith, 1)
	assert.Equal(t, domain.CauseTenantLifecycle, eff.recomputedWith[0])
}

func TestMembershipConsumer_TenantMembershipsPurged_MalformedPayload_Acks(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := events.Envelope[json.RawMessage]{ID: "m2", Type: "TenantMembershipsPurged", Payload: json.RawMessage(`not-json`)}
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Empty(t, eff.recomputedWith)
}

// ── TenantStateChanged ────────────────────────────────────────────────────

func TestMembershipConsumer_TenantStateChanged_TrialReactivated_TriggersRecompute(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := membershipEnv("m3", "TenantStateChanged", uuid.New(), map[string]any{"cause": "TrialReactivated"})
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Len(t, eff.recomputedWith, 1)
}

func TestMembershipConsumer_TenantStateChanged_OtherCauseNoChange_Acks(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := membershipEnv("m4", "TenantStateChanged", uuid.New(), map[string]any{"cause": "Suspended"})
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Empty(t, eff.recomputedWith, "an unrelated cause with no plan/status change must be acked without recompute")
}

func TestMembershipConsumer_TenantStateChanged_MalformedPayload_Acks(t *testing.T) {
	c, eff := newMembershipConsumer()
	env := events.Envelope[json.RawMessage]{ID: "m5", Type: "TenantStateChanged", Payload: json.RawMessage(`bad`)}
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Empty(t, eff.recomputedWith)
}

// ── Unknown event ─────────────────────────────────────────────────────────

func TestMembershipConsumer_UnknownEvent_Acks(t *testing.T) {
	c, _ := newMembershipConsumer()
	env := makeEnv("m99", "SomeOtherEvent")
	require.NoError(t, c.Handle(context.Background(), env))
}

// ── With inbox ────────────────────────────────────────────────────────────

func TestMembershipConsumer_WithInbox_Duplicate_SkipsFn(t *testing.T) {
	eff := &fakeEffectiveSvc{}
	c := NewMembershipConsumer(&fakeInbox{duplicate: true}, eff, &fakeTrialSvc{}, nopConsumerLogger{})
	env := membershipEnv("m10", "TenantMembershipsPurged", uuid.New())
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Empty(t, eff.recomputedWith)
}

// ── B-3 (BL-OQ-28): Billing-originated relays ─────────────────────────────

func TestMembershipConsumer_TenantStateChanged_BillingCauses_RecomputeAsBillingEvent(t *testing.T) {
	for _, cause := range []string{"TenantPlanChanged", "TenantSubscriptionCancelled", "TenantReactivated", "TenantPaymentPastDue"} {
		c, eff := newMembershipConsumer()
		env := membershipEnv("b3-"+cause, "TenantStateChanged", uuid.New(), map[string]any{"cause": cause})
		require.NoError(t, c.Handle(context.Background(), env), cause)
		require.Len(t, eff.recomputedWith, 1, cause)
		assert.Equal(t, domain.CauseBillingEvent, eff.recomputedWith[0], cause)
	}
}

func TestMembershipConsumer_TenantStateChanged_PlanOrStatusChanged_Recomputes(t *testing.T) {
	for name, fields := range map[string]map[string]any{
		"plan":   {"cause": "SomeFutureCause", "plan": "pro", "previous_plan": "starter", "status": "active", "previous_status": "active"},
		"status": {"cause": "TenantSuspended", "plan": "pro", "previous_plan": "pro", "status": "suspended", "previous_status": "active"},
	} {
		c, eff := newMembershipConsumer()
		env := membershipEnv("chg-"+name, "TenantStateChanged", uuid.New(), fields)
		require.NoError(t, c.Handle(context.Background(), env), name)
		require.Len(t, eff.recomputedWith, 1, name)
		assert.Equal(t, domain.CauseTenantLifecycle, eff.recomputedWith[0], name)
	}
}

// ── TenantStateChanged for a tenant Core no longer knows ──────────────────

// offboardedStateChanged is the relay Core sends when it offboards a tenant.
func offboardedStateChanged(id string, tenantID uuid.UUID) events.Envelope[json.RawMessage] {
	return membershipEnv(id, "TenantStateChanged", tenantID, map[string]any{
		"cause": "TenantOffboarded", "plan": "pro", "previous_plan": "pro",
		"status": "offboarded", "previous_status": "active",
	})
}

// I-17 answers TENANT_NOT_FOUND once Core has offboarded the tenant: the relay
// is acked with a WARN instead of being retried into the DLQ.
func TestMembershipConsumer_TenantStateChanged_TenantNotFound_AcksWithWarn(t *testing.T) {
	tenantID := uuid.New()
	eff := &fakeEffectiveSvc{recomputeErr: fmt.Errorf("fetch subscription: %w", domain.ErrTenantNotFound)}
	log := &warnCapturingLogger{}
	c := NewMembershipConsumer(&fakeInbox{}, eff, &fakeTrialSvc{}, log)

	require.NoError(t, c.Handle(context.Background(), offboardedStateChanged("tnf1", tenantID)), "acked: no error returned")

	assert.Len(t, eff.recomputedWith, 1, "the recompute was attempted once")
	require.Len(t, log.warns, 1, "exactly one WARN")
	assert.Equal(t, "tenant state changed: tenant not found in Core; skipping recompute", log.warns[0].msg)
	assert.Equal(t, tenantID, log.warns[0].fields["tenant_id"])
}

// Any other recompute failure, including a 404 that is not Core's
// TENANT_NOT_FOUND, still fails the handler so the event is retried.
func TestMembershipConsumer_TenantStateChanged_OtherRecomputeError_Retries(t *testing.T) {
	for name, recomputeErr := range map[string]error{
		"upstream unavailable":         errors.New("iam: fetch subscription: unexpected status 503"),
		"404 without TENANT_NOT_FOUND": errors.New("iam: fetch subscription: 404 without errorCode TENANT_NOT_FOUND"),
	} {
		t.Run(name, func(t *testing.T) {
			eff := &fakeEffectiveSvc{recomputeErr: recomputeErr}
			log := &warnCapturingLogger{}
			c := NewMembershipConsumer(&fakeInbox{}, eff, &fakeTrialSvc{}, log)

			err := c.Handle(context.Background(), offboardedStateChanged("oth-"+name, uuid.New()))

			require.ErrorIs(t, err, recomputeErr)
			assert.Empty(t, log.warns, "no tenant-gone WARN")
		})
	}
}

// A normal state change recomputes and logs no WARN, as before.
func TestMembershipConsumer_TenantStateChanged_NormalChange_Unchanged(t *testing.T) {
	eff := &fakeEffectiveSvc{}
	log := &warnCapturingLogger{}
	c := NewMembershipConsumer(&fakeInbox{}, eff, &fakeTrialSvc{}, log)
	env := membershipEnv("norm1", "TenantStateChanged", uuid.New(), map[string]any{
		"cause": "TenantSuspended", "plan": "pro", "previous_plan": "pro",
		"status": "suspended", "previous_status": "active",
	})

	require.NoError(t, c.Handle(context.Background(), env))
	require.Len(t, eff.recomputedWith, 1)
	assert.Equal(t, domain.CauseTenantLifecycle, eff.recomputedWith[0])
	assert.Empty(t, log.warns)
}
