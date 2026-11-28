package consumer

import (
	"context"
	"encoding/json"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// TenantConsumerName is the stable consumer name used for processed_events dedup.
const TenantConsumerName = "tenant-entitlements-q"

// TenantEventConsumer handles tenant lifecycle events that may require
// an entitlement recomputation or trial data purge.
type TenantEventConsumer struct {
	inbox     port.Inbox
	effectSvc port.EffectiveSetService
	trialSvc  port.TrialService
	addons    port.AddonForfeiter
	forget    port.TenantForgetter
	log       port.Logger
}

// WithTenantForgetter wires the snapshot drop for tenants Core no longer knows (F1).
func (c *TenantEventConsumer) WithTenantForgetter(f port.TenantForgetter) *TenantEventConsumer {
	c.forget = f
	return c
}

// WithAddonForfeiter wires the add-on forfeiture run on TenantMembershipsPurged (E-9).
// Never run on TenantConverted: packs survive conversion (HLD v0.69 P-5).
func (c *TenantEventConsumer) WithAddonForfeiter(f port.AddonForfeiter) *TenantEventConsumer {
	c.addons = f
	return c
}

// NewTenantEventConsumer wires up the TenantEventConsumer.
func NewTenantEventConsumer(
	inbox port.Inbox,
	effectSvc port.EffectiveSetService,
	trialSvc port.TrialService,
	log port.Logger,
) *TenantEventConsumer {
	return &TenantEventConsumer{
		inbox:     inbox,
		effectSvc: effectSvc,
		trialSvc:  trialSvc,
		log:       log,
	}
}

// Handle dispatches the envelope to the appropriate handler.
func (c *TenantEventConsumer) Handle(ctx context.Context, env events.Envelope[json.RawMessage]) error {
	switch env.Type {
	// Lifecycle events that require a Recompute to reflect the new state.
	// TenantSuspended, TenantReactivated, TrialExpired come from iam-realm-provisioner
	// on iam-tenant-events → tenant-entitlements-q (CD-6, CD-49).
	// TenantSubscriptionUpdated is forward-compat for a future billing signal.
	case "TenantIdentityProvisioned", "TenantSubscriptionUpdated",
		"TenantSuspended", "TenantReactivated", "TrialExpired":
		return processOnce(ctx, c.inbox, TenantConsumerName, env, func(txCtx context.Context) error {
			return c.handleLifecycleEvent(txCtx, env)
		})
	// Offboard events: purge trial data then Recompute.
	case "TenantMembershipsPurged", "TenantConverted", "TenantOffboarded":
		return processOnce(ctx, c.inbox, TenantConsumerName, env, func(txCtx context.Context) error {
			return c.handleOffboard(txCtx, env)
		})
	default:
		return ackUnknown(ctx, c.inbox, c.log, TenantConsumerName, env)
	}
}

func (c *TenantEventConsumer) handleLifecycleEvent(ctx context.Context, env events.Envelope[json.RawMessage]) error {
	var payload domain.InboundTenantEvent
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		c.log.Warn("tenant consumer: unmarshal failed",
			map[string]interface{}{"event_type": env.Type, "error": err.Error()})
		return nil //nolint:nilerr
	}
	_, err := c.effectSvc.Recompute(ctx, payload.TenantID, domain.CauseTenantLifecycle)
	return err
}

func (c *TenantEventConsumer) handleOffboard(ctx context.Context, env events.Envelope[json.RawMessage]) error {
	var payload domain.InboundMembershipEvent
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		c.log.Warn("tenant consumer: unmarshal failed for offboard event",
			map[string]interface{}{"event_type": env.Type, "error": err.Error()})
		return nil //nolint:nilerr
	}
	if env.Type == "TenantMembershipsPurged" {
		if err := forfeitAddonsAtPurge(ctx, c.addons, c.log, TenantConsumerName, payload.TenantID); err != nil {
			return err
		}
	}
	if c.trialSvc != nil {
		if err := c.trialSvc.PurgeTrialForTenant(ctx, payload.TenantID); err != nil {
			c.log.Warn("tenant consumer: purge trial failed",
				map[string]interface{}{"tenant_id": payload.TenantID, "error": err.Error()})
		}
	}
	_, err := c.effectSvc.Recompute(ctx, payload.TenantID, domain.CauseTenantLifecycle)
	if env.Type == "TenantMembershipsPurged" || env.Type == "TenantOffboarded" {
		// I-17 hides offboarded and purged tenants: a TENANT_NOT_FOUND here is
		// the expected answer, not a failure to retry (F1).
		return purgeRecomputeResult(ctx, c.forget, c.log, TenantConsumerName, payload.TenantID, err)
	}
	return err
}
