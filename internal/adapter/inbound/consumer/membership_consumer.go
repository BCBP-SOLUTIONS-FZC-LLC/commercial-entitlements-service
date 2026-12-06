package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// MembershipConsumerName is the stable consumer name used for processed_events dedup.
const MembershipConsumerName = "membership-entitlements-q"

// MembershipConsumer handles IAM membership lifecycle events that may require
// entitlement recomputation. It subscribes to iam.membership.events, which
// carries TenantMembershipsPurged and TenantStateChanged (EVT-16).
type MembershipConsumer struct {
	inbox     port.Inbox
	effectSvc port.EffectiveSetService
	trialSvc  port.TrialService
	addons    port.AddonForfeiter
	overrides port.OverridePurger
	forget    port.TenantForgetter
	log       port.Logger
}

// WithTenantForgetter wires the snapshot drop for tenants Core no longer knows (F1).
func (c *MembershipConsumer) WithTenantForgetter(f port.TenantForgetter) *MembershipConsumer {
	c.forget = f
	return c
}

// WithAddonForfeiter wires the add-on forfeiture run on TenantMembershipsPurged (E-9).
func (c *MembershipConsumer) WithAddonForfeiter(f port.AddonForfeiter) *MembershipConsumer {
	c.addons = f
	return c
}

// WithOverridePurger wires the override deletion run on TenantMembershipsPurged
// (LLD §15.2 step 1).
func (c *MembershipConsumer) WithOverridePurger(p port.OverridePurger) *MembershipConsumer {
	c.overrides = p
	return c
}

// NewMembershipConsumer wires up the MembershipConsumer.
func NewMembershipConsumer(
	inbox port.Inbox,
	effectSvc port.EffectiveSetService,
	trialSvc port.TrialService,
	log port.Logger,
) *MembershipConsumer {
	return &MembershipConsumer{
		inbox:     inbox,
		effectSvc: effectSvc,
		trialSvc:  trialSvc,
		log:       log,
	}
}

// Handle dispatches the envelope to the appropriate handler.
func (c *MembershipConsumer) Handle(ctx context.Context, env events.Envelope[json.RawMessage]) error {
	switch env.Type {
	case "TenantMembershipsPurged":
		return processOnce(ctx, c.inbox, MembershipConsumerName, env, func(txCtx context.Context) error {
			return c.handlePurge(txCtx, env)
		})
	case "TenantStateChanged":
		return processOnce(ctx, c.inbox, MembershipConsumerName, env, func(txCtx context.Context) error {
			return c.handleTenantStateChanged(txCtx, env)
		})
	default:
		return ackUnknown(ctx, c.inbox, c.log, MembershipConsumerName, env)
	}
}

func (c *MembershipConsumer) handlePurge(ctx context.Context, env events.Envelope[json.RawMessage]) error {
	var payload domain.InboundMembershipEvent
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		c.log.Warn("membership consumer: unmarshal failed",
			map[string]interface{}{"event_type": env.Type, "error_type": fmt.Sprintf("%T", err)})
		return nil //nolint:nilerr // ack malformed
	}
	if err := forfeitAddonsAtPurge(ctx, c.addons, c.log, MembershipConsumerName, payload.TenantID); err != nil {
		return err
	}
	if err := purgeOverrides(ctx, c.overrides, c.log, MembershipConsumerName, payload.TenantID); err != nil {
		return err
	}
	if err := purgeTrial(ctx, c.trialSvc, payload.TenantID); err != nil {
		return err
	}
	_, err := c.effectSvc.Recompute(ctx, payload.TenantID, domain.CauseTenantLifecycle)
	return purgeRecomputeResult(ctx, c.forget, c.log, MembershipConsumerName, payload.TenantID, err)
}

// billingStateCauses are the TenantStateChanged causes that relay a Billing
// subscription event Core applied on its own queue (billing-orgm-q). Core sets
// cause to the source event type.
var billingStateCauses = map[string]struct{}{
	"TenantPlanChanged":           {},
	"TenantSubscriptionCancelled": {},
	"TenantReactivated":           {},
	"TenantPaymentPastDue":        {},
}

// handleTenantStateChanged processes TenantStateChanged events from iam-org-membership.
//
// Core publishes this relay through its outbox after it has committed the new
// plan or status, so an I-17 read made here always sees it. It recomputes when:
//   - cause is TrialReactivated (E-1, E-3);
//   - cause is one of Billing's subscription events (B-3, BL-OQ-28): Billing
//     publishes those to both Core and this service, unordered, so this
//     service's own read on billing-entitlements-q can see the old plan or
//     status — this relay is the recompute that settles it;
//   - plan or status changed, whatever the cause.
//
// Recompute is a no-op when the computed set equals the latest snapshot
// (ENT-INV-6), so a relay that duplicates a recompute already done writes
// nothing and emits no event.
//
// Core relays this event for an offboarded tenant too, after it has hidden
// the tenant from I-17. A retry cannot succeed then, so the event is acked
// with a WARN, as the purge path treats a tenant Core no longer knows (T-1);
// the TenantMembershipsPurged relayed with it drops the snapshot.
func (c *MembershipConsumer) handleTenantStateChanged(ctx context.Context, env events.Envelope[json.RawMessage]) error {
	var payload domain.InboundTenantStateChangedEvent
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		c.log.Warn("membership consumer: unmarshal failed",
			map[string]interface{}{"event_type": env.Type, "error_type": fmt.Sprintf("%T", err)})
		return nil //nolint:nilerr // ack malformed
	}
	_, isBilling := billingStateCauses[payload.Cause]
	changed := payload.Plan != payload.PreviousPlan || payload.Status != payload.PreviousStatus
	if !isBilling && !changed && payload.Cause != "TrialReactivated" {
		return nil
	}
	cause := domain.CauseTenantLifecycle
	if isBilling {
		cause = domain.CauseBillingEvent
	}
	_, err := c.effectSvc.Recompute(ctx, payload.TenantID, cause)
	if errors.Is(err, domain.ErrTenantNotFound) {
		c.log.Warn("tenant state changed: tenant not found in Core; skipping recompute",
			map[string]interface{}{"consumer": MembershipConsumerName, "tenant_id": payload.TenantID, "cause": payload.Cause})
		return nil
	}
	return err
}

// forfeitAddonsAtPurge forfeits the tenant's add-on balance inside the inbox
// transaction (E-9). A forfeiter is wired in cmd/server; without one the purge
// still completes and the gap is logged.
func forfeitAddonsAtPurge(ctx context.Context, f port.AddonForfeiter, log port.Logger, consumer string, tenantID uuid.UUID) error {
	if f == nil {
		if log != nil {
			log.Warn("purge: no add-on forfeiter wired; add-on balance not forfeited",
				map[string]interface{}{"consumer": consumer, "tenant_id": tenantID})
		}
		return nil
	}
	n, err := f.ForfeitAddonsAtPurge(ctx, tenantID)
	if err != nil {
		return err
	}
	if n > 0 && log != nil {
		log.Info("purge: add-on packs forfeited",
			map[string]interface{}{"consumer": consumer, "tenant_id": tenantID, "packs": n})
	}
	return nil
}

// purgeOverrides deletes the purged tenant's subscription overrides inside the
// inbox transaction (LLD §15.2 step 1); a failure redelivers the event.
// Without a purger wired the purge still completes and the gap is logged.
func purgeOverrides(ctx context.Context, p port.OverridePurger, log port.Logger, consumer string, tenantID uuid.UUID) error {
	if p == nil {
		if log != nil {
			log.Warn("purge: no override purger wired; overrides not deleted",
				map[string]interface{}{"consumer": consumer, "tenant_id": tenantID})
		}
		return nil
	}
	n, err := p.PurgeOverridesForTenant(ctx, tenantID)
	if err != nil {
		return err
	}
	if n > 0 && log != nil {
		log.Info("purge: overrides deleted",
			map[string]interface{}{"consumer": consumer, "tenant_id": tenantID, "overrides": n})
	}
	return nil
}

// purgeTrial deletes the tenant's trial assignment and trial overrides
// (LLD §15.2 steps 2-3) without a recompute of its own: the handler
// recomputes once afterwards. Its error fails the inbox transaction, so the
// event is redelivered instead of leaving trial rows behind.
func purgeTrial(ctx context.Context, t port.TrialService, tenantID uuid.UUID) error {
	if t == nil {
		return nil
	}
	if err := t.DeleteTrialDataForTenant(ctx, tenantID); err != nil {
		return fmt.Errorf("purge trial: %w", err)
	}
	return nil
}

// purgeRecomputeResult maps the recompute that follows a purge. Core may no
// longer know a purged tenant (I-17 404 → ErrTenantNotFound). That must not
// roll back the forfeiture committed in the same inbox transaction, or every
// redelivery would forfeit and roll back until the event dead-letters (E-9).
//
// When Core no longer knows the tenant, its snapshot and cached state are
// dropped (F1, LLD §7.2/§15.2) so nothing keeps refreshing a gone tenant's
// quota ceiling. A failed drop fails the transaction (redelivery).
func purgeRecomputeResult(ctx context.Context, f port.TenantForgetter, log port.Logger, consumer string, tenantID uuid.UUID, err error) error {
	if !errors.Is(err, domain.ErrTenantNotFound) {
		return err
	}
	if log != nil {
		log.Warn("offboard/purge: tenant not found in Core; dropping snapshot, skipping recompute",
			map[string]interface{}{"consumer": consumer, "tenant_id": tenantID})
	}
	if f == nil {
		return nil
	}
	return f.ForgetTenant(ctx, tenantID)
}
