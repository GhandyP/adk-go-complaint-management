package service_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

type fakeCaseStore struct {
	mu      sync.Mutex
	cases   map[string]domain.Complaint
	updates []domain.CaseUpdate
	getErr  error
	updErr  error
}

func newFakeCaseStore(complaints ...domain.Complaint) *fakeCaseStore {
	m := make(map[string]domain.Complaint, len(complaints))
	for _, c := range complaints {
		m[c.CaseID] = c
	}
	return &fakeCaseStore{cases: m}
}

func (f *fakeCaseStore) GetCase(_ context.Context, caseID string) (domain.Complaint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return domain.Complaint{}, f.getErr
	}
	c, ok := f.cases[caseID]
	if !ok {
		return domain.Complaint{}, fmt.Errorf("case %q not found", caseID)
	}
	return c, nil
}

func (f *fakeCaseStore) ListCases(_ context.Context) ([]domain.Complaint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.Complaint, 0, len(f.cases))
	for _, c := range f.cases {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeCaseStore) UpdateCase(_ context.Context, update domain.CaseUpdate) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updErr != nil {
		return f.updErr
	}
	f.updates = append(f.updates, update)
	if c, ok := f.cases[update.CaseID]; ok {
		c.Status = update.NewStatus
		f.cases[update.CaseID] = c
	}
	return nil
}

func (f *fakeCaseStore) updateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.updates)
}

type fakePolicyStore struct {
	mu       sync.Mutex
	policies map[string]domain.Policy
	getErr   error
}

func newFakePolicyStore(policies ...domain.Policy) *fakePolicyStore {
	m := make(map[string]domain.Policy, len(policies))
	for _, p := range policies {
		m[p.Category] = p
	}
	return &fakePolicyStore{policies: m}
}

func (f *fakePolicyStore) GetPolicy(_ context.Context, category string) (domain.Policy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return domain.Policy{}, f.getErr
	}
	p, ok := f.policies[category]
	if !ok {
		return domain.Policy{}, fmt.Errorf("policy for category %q not found", category)
	}
	return p, nil
}

func (f *fakePolicyStore) GetPolicyByID(_ context.Context, policyID, version string) (domain.Policy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.policies {
		if p.ID == policyID && p.Version == version {
			return p, nil
		}
	}
	return domain.Policy{}, fmt.Errorf("policy %s@%s not found", policyID, version)
}

type fakeApprovalStore struct {
	mu        sync.Mutex
	drafts    map[string]domain.ComplaintDraft
	approvals map[string]domain.ApprovalRecord
	sent      map[string]bool
	audits    []domain.AuditEntry
}

func newFakeApprovalStore() *fakeApprovalStore {
	return &fakeApprovalStore{
		drafts:    make(map[string]domain.ComplaintDraft),
		approvals: make(map[string]domain.ApprovalRecord),
		sent:      make(map[string]bool),
	}
}

func approvalKey(caseID, draftHash string) string {
	return caseID + "::" + draftHash
}

func (f *fakeApprovalStore) SaveDraft(_ context.Context, draft domain.ComplaintDraft) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drafts[draft.CaseID] = draft
	return nil
}

func (f *fakeApprovalStore) GetDraft(_ context.Context, caseID string) (domain.ComplaintDraft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.drafts[caseID]
	if !ok {
		return domain.ComplaintDraft{}, fmt.Errorf("draft for %q not found", caseID)
	}
	return d, nil
}

func (f *fakeApprovalStore) SaveApproval(_ context.Context, record domain.ApprovalRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.approvals[approvalKey(record.CaseID, record.DraftHash)] = record
	return nil
}

func (f *fakeApprovalStore) GetLatestApproval(_ context.Context, caseID, draftHash string) (domain.ApprovalRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec, ok := f.approvals[approvalKey(caseID, draftHash)]
	if !ok {
		return domain.ApprovalRecord{}, fmt.Errorf("approval for %s/%s not found", caseID, draftHash)
	}
	return rec, nil
}

func (f *fakeApprovalStore) MarkDraftSent(_ context.Context, caseID, draftHash string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := approvalKey(caseID, draftHash)
	if f.sent[key] {
		return false, nil
	}
	f.sent[key] = true
	return true, nil
}

func (f *fakeApprovalStore) RecordAudit(_ context.Context, entry domain.AuditEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, entry)
	return nil
}

func (f *fakeApprovalStore) ListAudit(_ context.Context, caseID string) ([]domain.AuditEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AuditEntry
	for _, a := range f.audits {
		if a.CaseID == caseID {
			out = append(out, a)
		}
	}
	return out, nil
}

type fakeSender struct {
	mu      sync.Mutex
	calls   int
	payload string
	err     error
}

func (f *fakeSender) DryRunSend(_ context.Context, draft domain.ComplaintDraft, approval domain.ApprovalRecord) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	if f.payload != "" {
		return f.payload, nil
	}
	return fmt.Sprintf("DRY-RUN[%s] approved-by=%s hash=%s", draft.CaseID, approval.ApproverID, draft.DraftHash), nil
}

func (f *fakeSender) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeEvaluator struct {
	assessment domain.PreDraftAssessment
}

func (f fakeEvaluator) Evaluate(complaint domain.Complaint, policy domain.Policy, _ time.Time) domain.PreDraftAssessment {
	if f.assessment.CaseID != "" {
		return f.assessment
	}
	return domain.PreDraftAssessment{
		CaseID:              complaint.CaseID,
		PolicyID:            policy.ID,
		PolicyVersion:       policy.Version,
		MaxAuthorizedRemedy: policy.MaxCompensation,
		Currency:            policy.Currency,
		Escalation:          domain.Escalation{Severity: domain.EscalationSeverityNone},
	}
}

type fakeValidator struct {
	err error
}

func (f fakeValidator) ValidateDraft(_ domain.ComplaintDraft, _ domain.Policy, _ domain.PreDraftAssessment) error {
	return f.err
}

type fakeGenerator struct {
	draft domain.ComplaintDraft
	err   error
}

func (f fakeGenerator) GenerateDraft(_ context.Context, complaint domain.Complaint, policy domain.Policy, _ domain.PreDraftAssessment) (domain.ComplaintDraft, error) {
	if f.err != nil {
		return domain.ComplaintDraft{}, f.err
	}
	if f.draft.CaseID != "" {
		return f.draft, nil
	}
	return domain.ComplaintDraft{
		CaseID:          complaint.CaseID,
		PolicyID:        policy.ID,
		PolicyVersion:   policy.Version,
		Acknowledgement: "Thank you for contacting us regarding your billing issue.",
		Findings:        "We confirmed the duplicate charge on invoice INV-100.",
		Remedy: domain.Remedy{
			Type:             domain.RemedyTypeRefund,
			Description:      "Issue a $25 refund for the duplicate charge.",
			Amount:           25,
			Currency:         policy.Currency,
			MaxAuthorized:    policy.MaxCompensation,
			RequiresApproval: true,
		},
		NextStep: "A trained agent will review and finalize your refund.",
		Citations: []domain.PolicyCitation{
			{
				PolicyID: policy.ID,
				Version:  policy.Version,
				Section:  "SEC-1",
				Excerpt:  "Duplicate billing charges up to $100 may be refunded.",
			},
		},
		Risks:      []domain.Risk{},
		Escalation: domain.Escalation{Severity: domain.EscalationSeverityNone},
	}, nil
}

func sampleComplaint() domain.Complaint {
	return domain.Complaint{
		CaseID: "CASE-100",
		Customer: domain.Customer{
			ID:    "CUST-1",
			Name:  "Alice Smith",
			Email: "alice@example.com",
		},
		Category:        "billing",
		Issue:           "Charged twice for monthly subscription.",
		RequestedAmount: 25,
		Facts:           map[string]string{"invoice_id": "INV-100"},
		OpenedAt:        time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		Status:          domain.CaseStatusOpen,
	}
}

func samplePolicy() domain.Policy {
	return domain.Policy{
		ID:              "POL-BILLING",
		Version:         "v2.1",
		Category:        "billing",
		SLAHours:        48,
		MaxCompensation: 100,
		Currency:        "USD",
		RequiredFacts:   []string{"invoice_id"},
		Sections: map[string]domain.PolicySection{
			"SEC-1": {
				ID:    "SEC-1",
				Title: "Duplicate Charges",
				Text:  "Duplicate billing charges up to $100 may be refunded.",
			},
		},
	}
}

func TestComplaintService_HappyPath(t *testing.T) {
	ctx := context.Background()
	fixedNow := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)

	caseStore := newFakeCaseStore(sampleComplaint())
	policyStore := newFakePolicyStore(samplePolicy())
	approvalStore := newFakeApprovalStore()
	sender := &fakeSender{}

	svc := service.NewComplaintService(
		caseStore,
		policyStore,
		approvalStore,
		sender,
		fakeEvaluator{},
		fakeValidator{},
		fakeGenerator{},
		func() time.Time { return fixedNow },
	)

	draft, assessment, err := svc.DraftResponse(ctx, "CASE-100")
	if err != nil {
		t.Fatalf("DraftResponse unexpected error: %v", err)
	}
	if assessment.CaseID != "CASE-100" {
		t.Fatalf("assessment.CaseID = %q, want CASE-100", assessment.CaseID)
	}
	if draft.DraftHash == "" {
		t.Fatal("expected DraftHash to be populated")
	}
	if draft.ApprovalState != domain.ApprovalStatePendingApproval {
		t.Fatalf("draft.ApprovalState = %q, want %q", draft.ApprovalState, domain.ApprovalStatePendingApproval)
	}

	approval := domain.ApprovalRecord{
		ApprovalID:    "APR-1",
		CaseID:        draft.CaseID,
		DraftHash:     draft.DraftHash,
		PolicyVersion: draft.PolicyVersion,
		ApproverID:    "agent-42",
		ApproverRole:  domain.RoleTrainedAgent,
		Decision:      domain.ApprovalDecisionApproved,
		Notes:         "Verified invoice and policy limit.",
	}
	if err := svc.RecordApproval(ctx, approval); err != nil {
		t.Fatalf("RecordApproval unexpected error: %v", err)
	}

	storedAfterApproval, err := approvalStore.GetDraft(ctx, "CASE-100")
	if err != nil {
		t.Fatalf("GetDraft after approval: %v", err)
	}
	if storedAfterApproval.ApprovalState != domain.ApprovalStateApproved {
		t.Fatalf("ApprovalState after approval = %q, want %q", storedAfterApproval.ApprovalState, domain.ApprovalStateApproved)
	}

	payload, err := svc.ExecuteApprovedAction(ctx, "CASE-100", domain.CaseStatusResolved, "Refund issued in dry-run mode")
	if err != nil {
		t.Fatalf("ExecuteApprovedAction unexpected error: %v", err)
	}
	if payload == "" {
		t.Fatal("expected non-empty dry-run payload")
	}
	if sender.callCount() != 1 {
		t.Fatalf("sender.callCount() = %d, want 1", sender.callCount())
	}
	if caseStore.updateCount() != 1 {
		t.Fatalf("caseStore.updateCount() = %d, want 1", caseStore.updateCount())
	}

	upd := caseStore.updates[0]
	if upd.CaseID != "CASE-100" || upd.NewStatus != domain.CaseStatusResolved || upd.ApprovalID != "APR-1" || upd.DraftHash != draft.DraftHash {
		t.Fatalf("unexpected CaseUpdate: %+v", upd)
	}
	if !upd.UpdatedAt.Equal(fixedNow) {
		t.Fatalf("CaseUpdate.UpdatedAt = %v, want %v", upd.UpdatedAt, fixedNow)
	}

	storedAfterSend, err := approvalStore.GetDraft(ctx, "CASE-100")
	if err != nil {
		t.Fatalf("GetDraft after send: %v", err)
	}
	if storedAfterSend.ApprovalState != domain.ApprovalStateSent {
		t.Fatalf("ApprovalState after send = %q, want %q", storedAfterSend.ApprovalState, domain.ApprovalStateSent)
	}

	audits, err := approvalStore.ListAudit(ctx, "CASE-100")
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	wantActions := []string{"draft_created", "approval_recorded", "dry_run_send", "case_update"}
	if len(audits) != len(wantActions) {
		t.Fatalf("len(audits) = %d, want %d: %+v", len(audits), len(wantActions), audits)
	}
	for i, wantAction := range wantActions {
		if audits[i].Action != wantAction {
			t.Errorf("audit[%d].Action = %q, want %q", i, audits[i].Action, wantAction)
		}
		if !audits[i].DryRun {
			t.Errorf("audit[%d].DryRun = false, want true", i)
		}
		if audits[i].DraftHash != draft.DraftHash {
			t.Errorf("audit[%d].DraftHash = %q, want %q", i, audits[i].DraftHash, draft.DraftHash)
		}
		if audits[i].PolicyVersion != draft.PolicyVersion {
			t.Errorf("audit[%d].PolicyVersion = %q, want %q", i, audits[i].PolicyVersion, draft.PolicyVersion)
		}
	}
}

func TestComplaintService_DraftResponse_FailuresBlockPersistence(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name      string
		complaint domain.Complaint
		policy    domain.Policy
		validator fakeValidator
		generator fakeGenerator
	}{
		{
			name:      "validator failure blocks draft persistence",
			complaint: sampleComplaint(),
			policy:    samplePolicy(),
			validator: fakeValidator{err: errors.New("hallucinated policy citation")},
		},
		{
			name: "invalid complaint blocks drafting",
			complaint: domain.Complaint{
				CaseID: "CASE-100",
				// missing Customer.ID and Issue
				Category: "billing",
			},
			policy: samplePolicy(),
		},
		{
			name:      "invalid policy blocks drafting",
			complaint: sampleComplaint(),
			policy: domain.Policy{
				ID:       "POL-BAD",
				Version:  "v1",
				Category: "billing",
				SLAHours: 0, // invalid
			},
		},
		{
			name:      "generator error blocks persistence",
			complaint: sampleComplaint(),
			policy:    samplePolicy(),
			generator: fakeGenerator{err: errors.New("upstream model error")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caseStore := newFakeCaseStore(tt.complaint)
			policyStore := newFakePolicyStore(tt.policy)
			approvalStore := newFakeApprovalStore()
			sender := &fakeSender{}

			svc := service.NewComplaintService(
				caseStore,
				policyStore,
				approvalStore,
				sender,
				fakeEvaluator{},
				tt.validator,
				tt.generator,
				nil,
			)

			_, _, err := svc.DraftResponse(ctx, tt.complaint.CaseID)
			if err == nil {
				t.Fatal("expected error, got nil")
			}

			if _, getErr := approvalStore.GetDraft(ctx, tt.complaint.CaseID); getErr == nil {
				t.Fatal("expected draft NOT to be persisted on failure")
			}
			audits, _ := approvalStore.ListAudit(ctx, tt.complaint.CaseID)
			if len(audits) != 0 {
				t.Fatalf("expected 0 audit entries on draft failure, got %d", len(audits))
			}
		})
	}
}

func TestComplaintService_RecordApproval_ValidationAndGuards(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name           string
		mutateRecord   func(rec *domain.ApprovalRecord)
		wantErr        error
		wantAuditCount int
		wantAuditAct   string
		wantDraftState domain.ApprovalState
	}{
		{
			name: "unauthorized role intern is denied and audited",
			mutateRecord: func(rec *domain.ApprovalRecord) {
				rec.ApproverRole = "intern"
			},
			wantErr:        service.ErrUnauthorizedApprover,
			wantAuditCount: 2, // draft_created + approval_denied
			wantAuditAct:   "approval_denied",
			wantDraftState: domain.ApprovalStatePendingApproval,
		},
		{
			name: "draft hash mismatch is denied and audited",
			mutateRecord: func(rec *domain.ApprovalRecord) {
				rec.DraftHash = "deadbeef"
			},
			wantErr:        service.ErrDraftTampered,
			wantAuditCount: 2,
			wantAuditAct:   "approval_denied",
			wantDraftState: domain.ApprovalStatePendingApproval,
		},
		{
			name: "policy version mismatch is denied and audited",
			mutateRecord: func(rec *domain.ApprovalRecord) {
				rec.PolicyVersion = "v9.9"
			},
			wantErr:        service.ErrPolicyMismatch,
			wantAuditCount: 2,
			wantAuditAct:   "approval_denied",
			wantDraftState: domain.ApprovalStatePendingApproval,
		},
		{
			name: "trained agent rejection is recorded and updates draft state",
			mutateRecord: func(rec *domain.ApprovalRecord) {
				rec.Decision = domain.ApprovalDecisionRejected
			},
			wantErr:        nil,
			wantAuditCount: 2,
			wantAuditAct:   "approval_recorded",
			wantDraftState: domain.ApprovalStateRejected,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caseStore := newFakeCaseStore(sampleComplaint())
			policyStore := newFakePolicyStore(samplePolicy())
			approvalStore := newFakeApprovalStore()
			sender := &fakeSender{}

			svc := service.NewComplaintService(
				caseStore,
				policyStore,
				approvalStore,
				sender,
				fakeEvaluator{},
				fakeValidator{},
				fakeGenerator{},
				nil,
			)

			draft, _, err := svc.DraftResponse(ctx, "CASE-100")
			if err != nil {
				t.Fatalf("DraftResponse: %v", err)
			}

			rec := domain.ApprovalRecord{
				ApprovalID:    "APR-10",
				CaseID:        draft.CaseID,
				DraftHash:     draft.DraftHash,
				PolicyVersion: draft.PolicyVersion,
				ApproverID:    "user-7",
				ApproverRole:  domain.RoleTrainedAgent,
				Decision:      domain.ApprovalDecisionApproved,
			}
			tt.mutateRecord(&rec)

			err = svc.RecordApproval(ctx, rec)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("RecordApproval error = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("RecordApproval unexpected error: %v", err)
			}

			stored, err := approvalStore.GetDraft(ctx, draft.CaseID)
			if err != nil {
				t.Fatalf("GetDraft: %v", err)
			}
			if stored.ApprovalState != tt.wantDraftState {
				t.Fatalf("draft.ApprovalState = %q, want %q", stored.ApprovalState, tt.wantDraftState)
			}

			audits, _ := approvalStore.ListAudit(ctx, draft.CaseID)
			if len(audits) != tt.wantAuditCount {
				t.Fatalf("len(audits) = %d, want %d", len(audits), tt.wantAuditCount)
			}
			if gotAction := audits[len(audits)-1].Action; gotAction != tt.wantAuditAct {
				t.Fatalf("last audit action = %q, want %q", gotAction, tt.wantAuditAct)
			}
		})
	}
}

func TestComplaintService_ExecuteApprovedAction_BypassPrevention(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name            string
		setup           func(t *testing.T, svc *service.ComplaintService, store *fakeApprovalStore, draft domain.ComplaintDraft)
		wantErr         error
		wantSendCalls   int
		wantUpdateCalls int
	}{
		{
			name:            "executing without any approval fails closed",
			setup:           func(*testing.T, *service.ComplaintService, *fakeApprovalStore, domain.ComplaintDraft) {},
			wantErr:         service.ErrApprovalRequired,
			wantSendCalls:   0,
			wantUpdateCalls: 0,
		},
		{
			name: "executing with unauthorized role in approval store fails closed",
			setup: func(t *testing.T, _ *service.ComplaintService, store *fakeApprovalStore, draft domain.ComplaintDraft) {
				t.Helper()
				// Bypass RecordApproval by injecting an unauthorized record directly into storage.
				if err := store.SaveApproval(ctx, domain.ApprovalRecord{
					ApprovalID:    "APR-ROGUE",
					CaseID:        draft.CaseID,
					DraftHash:     draft.DraftHash,
					PolicyVersion: draft.PolicyVersion,
					ApproverID:    "intern-1",
					ApproverRole:  "intern",
					Decision:      domain.ApprovalDecisionApproved,
					ApprovedAt:    time.Now(),
				}); err != nil {
					t.Fatalf("SaveApproval: %v", err)
				}
			},
			wantErr:         service.ErrUnauthorizedApprover,
			wantSendCalls:   0,
			wantUpdateCalls: 0,
		},
		{
			name: "executing with rejected approval fails closed",
			setup: func(t *testing.T, svc *service.ComplaintService, _ *fakeApprovalStore, draft domain.ComplaintDraft) {
				t.Helper()
				if err := svc.RecordApproval(ctx, domain.ApprovalRecord{
					ApprovalID:    "APR-REJ",
					CaseID:        draft.CaseID,
					DraftHash:     draft.DraftHash,
					PolicyVersion: draft.PolicyVersion,
					ApproverID:    "agent-1",
					ApproverRole:  domain.RoleTrainedAgent,
					Decision:      domain.ApprovalDecisionRejected,
				}); err != nil {
					t.Fatalf("RecordApproval: %v", err)
				}
			},
			wantErr:         service.ErrApprovalRejected,
			wantSendCalls:   0,
			wantUpdateCalls: 0,
		},
		{
			name: "tampering with stored draft content after approval fails closed",
			setup: func(t *testing.T, svc *service.ComplaintService, store *fakeApprovalStore, draft domain.ComplaintDraft) {
				t.Helper()
				if err := svc.RecordApproval(ctx, domain.ApprovalRecord{
					ApprovalID:    "APR-OK",
					CaseID:        draft.CaseID,
					DraftHash:     draft.DraftHash,
					PolicyVersion: draft.PolicyVersion,
					ApproverID:    "agent-1",
					ApproverRole:  domain.RoleTrainedAgent,
					Decision:      domain.ApprovalDecisionApproved,
				}); err != nil {
					t.Fatalf("RecordApproval: %v", err)
				}
				// Tamper with stored draft remedy after approval (TOCTOU attack).
				tampered, err := store.GetDraft(ctx, draft.CaseID)
				if err != nil {
					t.Fatalf("GetDraft: %v", err)
				}
				tampered.Remedy.Amount = 9999
				if err := store.SaveDraft(ctx, tampered); err != nil {
					t.Fatalf("SaveDraft tampered: %v", err)
				}
			},
			wantErr:         service.ErrDraftTampered,
			wantSendCalls:   0,
			wantUpdateCalls: 0,
		},
		{
			name: "policy version mismatch between approval and draft fails closed",
			setup: func(t *testing.T, _ *service.ComplaintService, store *fakeApprovalStore, draft domain.ComplaintDraft) {
				t.Helper()
				// Inject approval with stale policy version directly into storage.
				if err := store.SaveApproval(ctx, domain.ApprovalRecord{
					ApprovalID:    "APR-STALE-POL",
					CaseID:        draft.CaseID,
					DraftHash:     draft.DraftHash,
					PolicyVersion: "v1.0-old",
					ApproverID:    "agent-1",
					ApproverRole:  domain.RoleTrainedAgent,
					Decision:      domain.ApprovalDecisionApproved,
					ApprovedAt:    time.Now(),
				}); err != nil {
					t.Fatalf("SaveApproval: %v", err)
				}
			},
			wantErr:         service.ErrPolicyMismatch,
			wantSendCalls:   0,
			wantUpdateCalls: 0,
		},
		{
			name: "duplicate execution of already-sent approved draft fails closed",
			setup: func(t *testing.T, svc *service.ComplaintService, _ *fakeApprovalStore, draft domain.ComplaintDraft) {
				t.Helper()
				if err := svc.RecordApproval(ctx, domain.ApprovalRecord{
					ApprovalID:    "APR-DUP",
					CaseID:        draft.CaseID,
					DraftHash:     draft.DraftHash,
					PolicyVersion: draft.PolicyVersion,
					ApproverID:    "agent-1",
					ApproverRole:  domain.RoleTrainedAgent,
					Decision:      domain.ApprovalDecisionApproved,
				}); err != nil {
					t.Fatalf("RecordApproval: %v", err)
				}
				if _, err := svc.ExecuteApprovedAction(ctx, draft.CaseID, domain.CaseStatusResolved, "first dispatch"); err != nil {
					t.Fatalf("first ExecuteApprovedAction: %v", err)
				}
			},
			wantErr:         service.ErrAlreadySent,
			wantSendCalls:   1, // only the initial legitimate send
			wantUpdateCalls: 1, // only the initial legitimate update
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caseStore := newFakeCaseStore(sampleComplaint())
			policyStore := newFakePolicyStore(samplePolicy())
			approvalStore := newFakeApprovalStore()
			sender := &fakeSender{}

			svc := service.NewComplaintService(
				caseStore,
				policyStore,
				approvalStore,
				sender,
				fakeEvaluator{},
				fakeValidator{},
				fakeGenerator{},
				nil,
			)

			draft, _, err := svc.DraftResponse(ctx, "CASE-100")
			if err != nil {
				t.Fatalf("DraftResponse: %v", err)
			}

			tt.setup(t, svc, approvalStore, draft)

			payload, err := svc.ExecuteApprovedAction(ctx, "CASE-100", domain.CaseStatusResolved, "attempted dispatch")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ExecuteApprovedAction error = %v, want %v", err, tt.wantErr)
			}
			if payload != "" {
				t.Fatalf("expected empty payload on blocked execution, got %q", payload)
			}
			if sender.callCount() != tt.wantSendCalls {
				t.Fatalf("sender.callCount() = %d, want %d", sender.callCount(), tt.wantSendCalls)
			}
			if caseStore.updateCount() != tt.wantUpdateCalls {
				t.Fatalf("caseStore.updateCount() = %d, want %d", caseStore.updateCount(), tt.wantUpdateCalls)
			}
		})
	}
}
