package service

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// AL-5 actor values accepted by platform-audit / Audit Log (actor.type must be
// user, service_account, iam_system or anonymous, with a UUID id).
const (
	auditActorUser           = "user"
	auditActorServiceAccount = "service_account"
	// commercialSystemPrincipalID is the reserved commercial-system principal
	// (CD-19); platform-audit's audit.CommercialSystemActor() uses the same id.
	commercialSystemPrincipalID = "00000000-0000-0000-0000-0000000000c1"
)

// operatorAuditActor is the actor of an operator action: the operator's UUID.
func operatorAuditActor(id uuid.UUID) port.AuditActor {
	return port.AuditActor{Type: auditActorUser, ID: id.String()}
}

// commercialSystemAuditActor is the actor of automated jobs (expiry sweeps).
func commercialSystemAuditActor() port.AuditActor {
	return port.AuditActor{Type: auditActorServiceAccount, ID: commercialSystemPrincipalID}
}

// maxAuditReasonBytes caps the reason copied into audit metadata so the entry
// stays well under platform-audit's 8 KiB metadata limit. The stored reason
// (override row, history) is never changed.
const maxAuditReasonBytes = 2048

// putAuditReason sets metadata["reason"]; a reason longer than
// maxAuditReasonBytes is cut on a UTF-8 boundary and marked with
// reason_truncated=true and reason_length=<original byte length>.
func putAuditReason(meta map[string]any, reason string) {
	if len(reason) <= maxAuditReasonBytes {
		meta["reason"] = reason
		return
	}
	cut := maxAuditReasonBytes
	for cut > 0 && !utf8.RuneStart(reason[cut]) {
		cut--
	}
	meta["reason"] = reason[:cut]
	meta["reason_truncated"] = true
	meta["reason_length"] = len(reason)
}

// auditValue renders an optional limit value for metadata (null = unlimited / absent).
func auditValue(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

// auditTime renders an optional timestamp for metadata.
func auditTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// overrideAuditKey is the idempotency key of an entitlement_overrides audit
// entry, following addonAuditKey (table, pk, record_version, updated_at). The
// event name is part of the seed, so the set, removed and expired entries of
// the same row version can never share a key. pending_audit_entries keys are
// unique across tenants, so the tenant is part of the pk.
func overrideAuditKey(event string, tenantID uuid.UUID, key domain.LimitKey, recordVersion int64, updatedAt time.Time) string {
	seed := fmt.Sprintf("entitlement_overrides:%s:%s:%s:%d:%s",
		event, tenantID, key, recordVersion, updatedAt.UTC().Format(time.RFC3339Nano))
	return uuid.NewSHA1(uuid.NameSpaceDNS, []byte(seed)).String()
}

// recordAudit writes an AL-5 entry inside the current transaction. No recorder
// in ctx is a no-op and a recorder error is only logged: audit failures never
// block the business write (AUDIT-CALLER-1).
func recordAudit(ctx context.Context, log port.Logger, area string, entry port.AuditEntry) {
	rec, ok := port.AuditRecorderFromContext(ctx)
	if !ok {
		if log != nil {
			log.Warn(area+" audit: recorder not in context, skipping",
				map[string]interface{}{"entry_type": entry.EntryType})
		}
		return
	}
	if err := rec.Record(ctx, entry); err != nil {
		if log != nil {
			log.Warn(area+" audit: record failed",
				map[string]interface{}{"entry_type": entry.EntryType, "error": err.Error()})
		}
	}
}

// trialConversionAuditEntry is the AL-5 entry of one trial override deleted by
// TenantConverted (LLD §7.2, D-044). The LLD names the type
// config.override.removed, which is not in Audit Log's frozen taxonomy; the
// taxonomy's config.entitlement_override.removed is used (as for expiry), with
// the target type and metadata scope marking it as a trial override. The key
// is seeded from the TenantConverted event id, so a redelivery cannot add a
// second entry (pending_audit_entries ON CONFLICT (id) DO NOTHING).
func trialConversionAuditEntry(ov *domain.TrialEntitlementOverride, eventID string, now time.Time) port.AuditEntry {
	seed := fmt.Sprintf("trial_entitlement_overrides:converted:%s:%s:%s", ov.TenantID, ov.LimitKey, eventID)
	return port.AuditEntry{
		TenantID:        &ov.TenantID,
		EntryType:       "config.entitlement_override.removed",
		Action:          "delete",
		SourceEventType: "TenantConverted",
		Actor:           commercialSystemAuditActor(),
		Target:          &port.AuditTarget{Type: "trial_entitlement_override", ID: string(ov.LimitKey)},
		OccurredAt:      now,
		Metadata: map[string]any{
			"limit_key": string(ov.LimitKey),
			"old_value": auditValue(ov.Value),
			"scope":     "trial",
			"reason":    "trial_conversion",
		},
		IdempotencyKey: uuid.NewSHA1(uuid.NameSpaceDNS, []byte(seed)).String(),
	}
}

// OverrideExpiredAuditEntry is the AL-5 entry of an expired override (D-037).
// Audit Log's taxonomy name is config.entitlement_override.expired (the LLD,
// line 2172, says config.override.expired). OverrideService.ExpireOverrides
// and the reconciler's override-expiry job both write it (D-042).
func OverrideExpiredAuditEntry(ov *domain.Override, now time.Time) port.AuditEntry {
	return port.AuditEntry{
		TenantID:        &ov.TenantID,
		EntryType:       "config.entitlement_override.expired",
		Action:          "expire",
		SourceEventType: "EntitlementOverrideExpired",
		Actor:           commercialSystemAuditActor(),
		Target:          &port.AuditTarget{Type: "entitlement_override", ID: string(ov.LimitKey)},
		OccurredAt:      now,
		Metadata: map[string]any{
			"limit_key":  string(ov.LimitKey),
			"old_value":  auditValue(ov.Value),
			"expires_at": auditTime(ov.ExpiresAt),
		},
		IdempotencyKey: overrideAuditKey("expired", ov.TenantID, ov.LimitKey, ov.RecordVersion, ov.UpdatedAt),
	}
}

// AddonExpiredAuditEntry is the AL-5 entry of an expired add-on pack (D-036).
// a carries the expired row (status, record_version and updated_at already
// advanced); forfeited is its remaining balance before expiry.
// AddonService.expireAddon writes it, with the ENT-D8 settlement fields added;
// both ExpireAddons (Temporal) and the reconciler's addon-expiry job reach it
// through ExpireDueAddons (D-042).
func AddonExpiredAuditEntry(a *domain.QuotaAddon, forfeited int64, now time.Time) port.AuditEntry {
	return port.AuditEntry{
		TenantID:        &a.TenantID,
		EntryType:       "billing.token_addon.expired",
		Action:          "expire",
		SourceEventType: "TokenAddonExpired",
		Actor:           commercialSystemAuditActor(),
		Target:          &port.AuditTarget{Type: "quota_addon", ID: a.ID.String()},
		OccurredAt:      now,
		Metadata: map[string]any{
			"limit_key":        string(a.LimitKey),
			"forfeited_tokens": forfeited,
		},
		IdempotencyKey: addonAuditKey(a.ID, a.RecordVersion, a.UpdatedAt),
	}
}

// ExpiryAuditEntries exposes the expiry entries to the reconciler's expiry
// jobs, which depend on a small interface rather than on this package
// (cmd/reconciler/jobs may import only domain and port).
type ExpiryAuditEntries struct{}

// OverrideExpired returns OverrideExpiredAuditEntry.
func (ExpiryAuditEntries) OverrideExpired(ov *domain.Override, now time.Time) port.AuditEntry {
	return OverrideExpiredAuditEntry(ov, now)
}

// AddonExpired returns AddonExpiredAuditEntry.
func (ExpiryAuditEntries) AddonExpired(a *domain.QuotaAddon, forfeited int64, now time.Time) port.AuditEntry {
	return AddonExpiredAuditEntry(a, forfeited, now)
}
