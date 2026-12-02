package unit_test

import (
	"context"
	"errors"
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

// ── Override entries (Audit Log D-32) ─────────────────────────────────────
// Subscription and trial overrides share config.entitlement_override.*,
// told apart by metadata scope; every entry must pass platform-audit.

func auditOverrideSvc(rec port.AuditRecorder) (*service.OverrideService, *fakeOverrideRepo) {
	overrides := newOverrideRepo()
	tx := newTxRunnerWithAuditRecorder(rec)
	effectSvc := buildEffectSvcForAddon(newSnapshotRepo(), overrides, newAddonRepo(), newTrialRepo(), tx)
	return service.NewOverrideService(overrides, effectSvc, tx).WithLogger(port.NopLogger{}), overrides
}

func TestAuditEntries_Overrides(t *testing.T) {
	operator := uuid.New()
	future := time.Now().UTC().Add(48 * time.Hour)
	for _, tc := range []struct {
		name, entryType, action, sourceEventType, actorType, scope string
		run                                                        func(t *testing.T, rec port.AuditRecorder)
		check                                                      func(t *testing.T, e port.AuditEntry)
	}{
		{
			name: "subscription set", entryType: "config.entitlement_override.set", action: "set",
			sourceEventType: "EntitlementOverrideSet", actorType: port.AuditActorUser, scope: "subscription",
			run: func(t *testing.T, rec port.AuditRecorder) {
				svc, _ := auditOverrideSvc(rec)
				_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
					TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(40),
					Reason: "pilot", SetBy: operator, ExpiresAt: &future,
				})
				require.NoError(t, err)
			},
			check: func(t *testing.T, e port.AuditEntry) {
				assert.EqualValues(t, i64ptr(40), e.Metadata["value"])
				assert.Equal(t, "pilot", e.Metadata["reason"])
				assert.NotContains(t, e.Metadata, "previous_value", "first set has no previous value")
				assert.Equal(t, "entitlement_override", e.Target.Type)
			},
		},
		{
			name: "subscription removed", entryType: "config.entitlement_override.removed", action: "removed",
			sourceEventType: "EntitlementOverrideRemoved", actorType: port.AuditActorUser, scope: "subscription",
			run: func(t *testing.T, rec port.AuditRecorder) {
				svc, overrides := auditOverrideSvc(rec)
				tenant := uuid.New()
				require.NoError(t, overrides.Upsert(context.Background(), &domain.Override{
					TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(40), RecordVersion: 1,
				}))
				require.NoError(t, svc.RemoveOverride(context.Background(), port.RemoveOverrideRequest{
					TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, Reason: "pilot over", RemovedBy: operator,
				}))
			},
			check: func(t *testing.T, e port.AuditEntry) {
				assert.EqualValues(t, i64ptr(40), e.Metadata["previous_value"])
			},
		},
		{
			name: "subscription expired", entryType: "config.entitlement_override.expired", action: "expired",
			sourceEventType: "EntitlementOverrideExpired", actorType: port.AuditActorServiceAccount, scope: "subscription",
			run: func(t *testing.T, rec port.AuditRecorder) {
				svc, overrides := auditOverrideSvc(rec)
				past := time.Now().UTC().Add(-time.Hour)
				ov := domain.Override{TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(40),
					SetBy: operator, ExpiresAt: &past, RecordVersion: 1}
				require.NoError(t, overrides.Upsert(context.Background(), &ov))
				overrides.expiredList = []domain.Override{ov}
				res, err := svc.ExpireDueOverrides(context.Background())
				require.NoError(t, err)
				require.Equal(t, 1, res.Expired)
			},
			check: func(t *testing.T, e port.AuditEntry) {
				assert.Contains(t, e.Metadata, "expires_at")
			},
		},
		{
			name: "trial set", entryType: "config.entitlement_override.set", action: "set",
			sourceEventType: "EntitlementOverrideSet", actorType: port.AuditActorUser, scope: "trial",
			run: func(t *testing.T, rec port.AuditRecorder) {
				_, err := newTrialServiceWithAudit(rec).SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
					TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, Value: nil,
					SetBy: operator, Reason: "evaluation",
				})
				require.NoError(t, err)
			},
			check: func(t *testing.T, e port.AuditEntry) {
				assert.Contains(t, e.Metadata, "value")
				assert.Nil(t, e.Metadata["value"], "null value means unlimited")
				assert.Equal(t, "evaluation", e.Metadata["reason"])
				assert.Equal(t, "entitlement_override", e.Target.Type)
			},
		},
		{
			name: "trial removed", entryType: "config.entitlement_override.removed", action: "removed",
			sourceEventType: "EntitlementOverrideRemoved", actorType: port.AuditActorUser, scope: "trial",
			run: func(t *testing.T, rec port.AuditRecorder) {
				// A missing trial override is 404 (LLD ENT-O4 DELETE), so seed one;
				// only the removal's entry is checked.
				svc, tenantID := newTrialServiceWithAudit(rec), uuid.New()
				_, err := svc.SetTrialOverride(context.Background(), port.SetTrialOverrideRequest{
					TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, SetBy: operator, Reason: "seed",
				})
				require.NoError(t, err)
				rec.(*capturingAuditRecorder).entries = nil
				require.NoError(t, svc.RemoveTrialOverride(context.Background(), port.RemoveTrialOverrideRequest{
					TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, RemovedBy: operator,
				}))
			},
			check: func(t *testing.T, e port.AuditEntry) {
				assert.NotContains(t, e.Metadata, "reason", "no reason on DELETE")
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
			assert.Equal(t, tc.scope, e.Metadata["scope"])
			assert.Equal(t, e.Target.ID, e.Metadata["limit_key"])
			if tc.actorType == port.AuditActorUser {
				assert.Equal(t, operator.String(), e.Actor.ID)
			} else {
				assert.Equal(t, port.CommercialSystemActorID, e.Actor.ID)
			}
			tc.check(t, e)
			assert.NoError(t, auditrecorder.ValidateEntry(e, sourceService), "platform-audit would drop this entry")
		})
	}
}

// ── billing.token_addon.expiry_deferred (FEATURE_AUDIT_EXPIRY_DEFERRED) ──

func TestAuditEntries_ExpiryDeferred(t *testing.T) {
	for _, on := range []bool{true, false} {
		rec := &capturingAuditRecorder{}
		f := newExpiryFixture(t, &fakeSettler{err: errors.New("503 INGEST_BEHIND")})
		// newExpiryFixture wires its own recorder; route this case's entries here.
		f.svc = auditAddonSvcWith(t, rec, f.addons).WithSettler(&fakeSettler{err: errors.New("503 INGEST_BEHIND")}).WithDeferralAudit(on)

		_, err := f.svc.ExpireDueAddons(context.Background())
		require.NoError(t, err)
		f.addons.expiredList = []domain.QuotaAddon{*f.stored(t)}
		_, err = f.svc.ExpireDueAddons(context.Background()) // second deferral: no second entry
		require.NoError(t, err)

		if !on {
			assert.Empty(t, rec.entries, "flag off: no entry until Audit Log v0.6.0 is deployed")
			continue
		}
		require.Len(t, rec.entries, 1, "once per pack per due date")
		e := rec.entries[0]
		assert.Equal(t, "billing.token_addon.expiry_deferred", e.EntryType)
		assert.Equal(t, "expiry_deferred", e.Action)
		assert.Equal(t, "TokenAddonExpiryDeferred", e.SourceEventType)
		assert.Equal(t, port.CommercialSystemActor, e.Actor)
		assert.Equal(t, "503 INGEST_BEHIND", e.Metadata["reason"])
		assert.Equal(t, int64(600), e.Metadata["remaining_tokens"])
		assert.Contains(t, e.Metadata, "expires_at")
		assert.NoError(t, auditrecorder.ValidateEntry(e, sourceService))
	}
}

func auditAddonSvcWith(t *testing.T, rec port.AuditRecorder, addons *fakeAddonRepo) *service.AddonService {
	t.Helper()
	tx := newTxRunnerWithAuditRecorder(rec)
	effectSvc := buildEffectSvcForAddon(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), tx)
	return service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).WithLogger(port.NopLogger{})
}

// ── billing.token_addon.shortfall_resolved (FEATURE_AUDIT_SHORTFALL_RESOLVED) ──

// An operator's resolution (ENT-O7): actor the operator, metadata names the
// resolution, its owner and the linked correction. Flag off: no entry.
func TestAuditEntries_ShortfallResolved_Operator(t *testing.T) {
	for _, on := range []bool{true, false} {
		rec := &capturingAuditRecorder{}
		f := newResolveFixture(t, rec)
		f.svc.WithShortfallAudit(on)
		operator := uuid.New()
		res, ref := domain.ResolutionMeteringCorrection, uuid.NewString()
		_, err := f.svc.ResolveShortfall(context.Background(), port.ResolveShortfallRequest{
			TenantID: f.tenantID, ShortfallID: f.sfID, Status: domain.ShortfallStatusResolved,
			Resolution: &res, DispositionRef: &ref, Reason: "UM corrected the period",
			ResolvedBy: operator, IfMatch: 1,
		})
		require.NoError(t, err)
		if !on {
			assert.Empty(t, rec.entries, "flag off until Audit Log registers the type")
			continue
		}
		require.Len(t, rec.entries, 1)
		e := rec.entries[0]
		assert.Equal(t, "billing.token_addon.shortfall_resolved", e.EntryType)
		assert.Equal(t, "shortfall_resolved", e.Action)
		assert.Equal(t, "TokenAddonShortfallResolved", e.SourceEventType)
		assert.Equal(t, port.AuditActorUser, e.Actor.Type)
		assert.Equal(t, operator.String(), e.Actor.ID)
		assert.Equal(t, &port.AuditTarget{Type: "quota_addon_shortfall", ID: f.sfID.String()}, e.Target)
		assert.Equal(t, "metering_correction", e.Metadata["resolution"])
		assert.Equal(t, "usage_metering", e.Metadata["disposition_owner"])
		assert.Equal(t, ref, e.Metadata["disposition_ref"])
		assert.Equal(t, int64(600), e.Metadata["shortfall_tokens"])
		assert.NoError(t, auditrecorder.ValidateEntry(e, sourceService))
	}
}

// Moving to under_review is not a disposition: no entry.
func TestAuditEntries_ShortfallUnderReview_NoEntry(t *testing.T) {
	rec := &capturingAuditRecorder{}
	f := newResolveFixture(t, rec)
	f.svc.WithShortfallAudit(true)
	_, err := f.svc.ResolveShortfall(context.Background(), port.ResolveShortfallRequest{
		TenantID: f.tenantID, ShortfallID: f.sfID, Status: domain.ShortfallStatusUnderReview,
		Reason: "looking", ResolvedBy: uuid.New(), IfMatch: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, rec.entries)
}

// The auto-acceptance at ENT-I3 is a disposition too (QAS-5): actor the
// commercial system, in the drawdown's transaction.
func TestAuditEntries_ShortfallAutoAccepted(t *testing.T) {
	rec := &capturingAuditRecorder{}
	addons := newAddonRepo()
	svc := auditAddonSvcWith(t, rec, addons).WithShortfallAudit(true)
	tenantID := uuid.New()
	now := time.Now().UTC()
	require.NoError(t, addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 10_000, RemainingTokens: 9_950, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}))
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 10_000, PeriodStart: monthStartOf(now),
	})
	require.NoError(t, err)
	require.Len(t, rec.entries, 1)
	e := rec.entries[0]
	assert.Equal(t, "billing.token_addon.shortfall_resolved", e.EntryType)
	assert.Equal(t, port.CommercialSystemActor, e.Actor)
	assert.Equal(t, "accepted_loss", e.Metadata["resolution"])
	assert.Equal(t, true, e.Metadata["auto_accepted"])
	assert.NoError(t, auditrecorder.ValidateEntry(e, sourceService))
}
