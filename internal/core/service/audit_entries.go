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
