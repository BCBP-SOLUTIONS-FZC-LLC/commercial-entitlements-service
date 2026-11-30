package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/auditrecorder"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// Every AL-5 entry this service writes must pass platform-audit's enqueue
// checks; an entry that fails is dropped at enqueue and never reaches Audit
// Log (PA-INV-1). Audit Log found all five call sites invalid (actor type,
// missing action and source_event_type). This drives each real flow and
// validates every entry it records, as the recorder would enqueue it.

const sourceService = "commercial-entitlements"

type auditCase struct {
	name            string
	run             func(t *testing.T, rec port.AuditRecorder)
	entryType       string
	action          string
	sourceEventType string
	actorType       string
}

func TestAuditEntries_PassPlatformAuditValidation(t *testing.T) {
	operator := uuid.New()
	for _, tc := range []auditCase{
		{
			name: "operator grant", entryType: "billing.token_addon.granted", action: "granted",
			sourceEventType: "TokenAddonGranted", actorType: port.AuditActorUser,
			run: func(t *testing.T, rec port.AuditRecorder) {
				svc, _ := auditAddonSvc(rec)
				_, err := svc.AddAddon(context.Background(), port.AddAddonRequest{
					TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
					TotalTokens: 1000, GrantedBy: operator, Reason: "goodwill",
				})
				require.NoError(t, err)
			},
		},
		{
			name: "operator revoke", entryType: "billing.token_addon.revoked", action: "revoked",
			sourceEventType: "TokenAddonRevoked", actorType: port.AuditActorUser,
			run: func(t *testing.T, rec port.AuditRecorder) {
				svc, addons := auditAddonSvc(rec)
				a := activePack(t, addons, uuid.New())
				require.NoError(t, svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
					TenantID: a.TenantID, AddonID: a.ID, RemovedBy: operator, Reason: "cleanup",
				}))
			},
		},
		{
			name: "pack expiry", entryType: "billing.token_addon.expired", action: "expired",
			sourceEventType: "TokenAddonExpired", actorType: port.AuditActorServiceAccount,
			run: func(t *testing.T, rec port.AuditRecorder) {
				svc, addons := auditAddonSvc(rec)
				a := activePack(t, addons, uuid.New())
				past := time.Now().UTC().Add(-time.Hour)
				a.ExpiresAt = &past
				addons.expiredList = []domain.QuotaAddon{*a}
				res, err := svc.ExpireDueAddons(context.Background())
				require.NoError(t, err)
				require.Equal(t, 1, res.Expired)
			},
		},
		{
			name: "forfeit at purge", entryType: "billing.token_addon.revoked", action: "revoked",
			sourceEventType: "TokenAddonRevoked", actorType: port.AuditActorServiceAccount,
			run: func(t *testing.T, rec port.AuditRecorder) {
				svc, addons := auditAddonSvc(rec)
				a := activePack(t, addons, uuid.New())
				n, err := svc.ForfeitAddonsAtPurge(context.Background(), a.TenantID)
				require.NoError(t, err)
				require.Equal(t, 1, n)
			},
		},
		{
			name: "trial assignment", entryType: "config.trial_assignment.set", action: "set",
			sourceEventType: "TrialAssignmentSet", actorType: port.AuditActorUser,
			run: func(t *testing.T, rec port.AuditRecorder) {
				_, err := newTrialServiceWithAudit(rec).AssignTrialProfile(context.Background(),
					assignReq(uuid.New(), operator, domain.TrialProfileReducedPlan, "evaluation"))
				require.NoError(t, err)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &capturingAuditRecorder{}
			tc.run(t, rec)
			require.Len(t, rec.entries, 1)
			e := rec.entries[0]
			assert.Equal(t, tc.entryType, e.EntryType)
			assert.Equal(t, tc.action, e.Action)
			assert.Equal(t, tc.sourceEventType, e.SourceEventType)
			assert.Equal(t, tc.actorType, e.Actor.Type)
			if tc.actorType == port.AuditActorUser {
				assert.Equal(t, operator.String(), e.Actor.ID, "operator actions carry the operator's sub")
			} else {
				assert.Equal(t, port.CommercialSystemActorID, e.Actor.ID)
			}
			assert.NoError(t, auditrecorder.ValidateEntry(e, sourceService), "platform-audit would drop this entry")
		})
	}
}

// The validator does reject the shapes the call sites used before.
func TestAuditEntries_OldShapesRejected(t *testing.T) {
	tenantID := uuid.New()
	base := port.AuditEntry{
		TenantID: &tenantID, EntryType: "billing.token_addon.expired", Action: "expired",
		SourceEventType: "TokenAddonExpired", Actor: port.CommercialSystemActor,
		OccurredAt: time.Now().UTC(), IdempotencyKey: uuid.NewString(),
	}
	require.NoError(t, auditrecorder.ValidateEntry(base, sourceService))

	for name, mutate := range map[string]func(*port.AuditEntry){
		"system actor":          func(e *port.AuditEntry) { e.Actor = port.AuditActor{Type: "system", ID: "commercial-entitlements"} },
		"platform_operator":     func(e *port.AuditEntry) { e.Actor = port.AuditActor{Type: "platform_operator", ID: uuid.NewString()} },
		"no action":             func(e *port.AuditEntry) { e.Action = "" },
		"no source_event_type":  func(e *port.AuditEntry) { e.SourceEventType = "" },
		"service account no id": func(e *port.AuditEntry) { e.Actor.ID = "commercial-entitlements" },
	} {
		e := base
		mutate(&e)
		assert.Error(t, auditrecorder.ValidateEntry(e, sourceService), name)
	}
}

func auditAddonSvc(rec port.AuditRecorder) (*service.AddonService, *fakeAddonRepo) {
	addons := newAddonRepo()
	tx := newTxRunnerWithAuditRecorder(rec)
	effectSvc := buildEffectSvcForAddon(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), tx)
	return service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).WithLogger(port.NopLogger{}), addons
}

func activePack(t *testing.T, addons *fakeAddonRepo, tenantID uuid.UUID) *domain.QuotaAddon {
	t.Helper()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1000, RemainingTokens: 1000, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, addons.Insert(context.Background(), a))
	return a
}
