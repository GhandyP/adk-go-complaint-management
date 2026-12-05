package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/GhandyP/51-complaint-management/internal/adapters/adk"
	"github.com/GhandyP/51-complaint-management/internal/adapters/memory"
	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/policy"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

// fixtureReferenceNow matches the reference clock used to author testdata/complaints.json
// (CASE-001 is 2h old, CASE-007 is 72h old against a 24h SLA).
var fixtureReferenceNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func newE2EService(t *testing.T) (*service.ComplaintService, *memory.CaseStore, *memory.ApprovalStore, *memory.DryRunSender) {
	t.Helper()

	cases, err := memory.LoadCaseStoreFromFile(defaultComplaintsPath)
	if err != nil {
		t.Fatalf("LoadCaseStoreFromFile() error = %v", err)
	}
	policies, err := memory.LoadPolicyStoreFromFile(defaultPoliciesPath)
	if err != nil {
		t.Fatalf("LoadPolicyStoreFromFile() error = %v", err)
	}

	approvals := memory.NewApprovalStore()
	sender := memory.NewDryRunSender()
	engine := policy.NewEngine()
	svc := service.NewComplaintService(
		cases,
		policies,
		approvals,
		sender,
		engine,
		engine,
		adk.NewDeterministicDraftGenerator(),
		func() time.Time { return fixtureReferenceNow },
	)
	return svc, cases, approvals, sender
}

func hasRisk(risks []domain.Risk, code string) bool {
	for _, r := range risks {
		if r.Code == code {
			return true
		}
	}
	return false
}

func TestEndToEndFixtureScenarios(t *testing.T) {
	tests := []struct {
		name               string
		caseID             string
		wantRiskCode       string
		wantEscalated      bool
		wantBlockRemedy    bool
		wantDeescalation   bool
		wantMaxRemedy      float64
		wantTargetQueue    string
		wantAllowRemedyAmt bool
	}{
		{
			name:               "CASE-001 happy path within refund limit and SLA",
			caseID:             "CASE-001",
			wantEscalated:      false,
			wantBlockRemedy:    false,
			wantMaxRemedy:      100,
			wantAllowRemedyAmt: true,
		},
		{
			name:               "CASE-002 abusive language triggers de-escalation",
			caseID:             "CASE-002",
			wantRiskCode:       domain.RiskAbusiveLanguage,
			wantEscalated:      false,
			wantBlockRemedy:    false,
			wantDeescalation:   true,
			wantMaxRemedy:      100,
			wantAllowRemedyAmt: true,
		},
		{
			name:               "CASE-003 missing facts blocks remedy and escalates",
			caseID:             "CASE-003",
			wantRiskCode:       domain.RiskMissingFacts,
			wantEscalated:      true,
			wantBlockRemedy:    true,
			wantMaxRemedy:      100,
			wantAllowRemedyAmt: false,
		},
		{
			name:               "CASE-004 repeated complaint escalates to senior support",
			caseID:             "CASE-004",
			wantRiskCode:       domain.RiskRepeatedComplaint,
			wantEscalated:      true,
			wantBlockRemedy:    false,
			wantMaxRemedy:      100,
			wantTargetQueue:    "senior_support",
			wantAllowRemedyAmt: true,
		},
		{
			name:               "CASE-005 refund limit exceeded caps remedy and escalates",
			caseID:             "CASE-005",
			wantRiskCode:       domain.RiskRefundLimitExceeded,
			wantEscalated:      true,
			wantBlockRemedy:    false,
			wantMaxRemedy:      100,
			wantTargetQueue:    "senior_support",
			wantAllowRemedyAmt: true,
		},
		{
			name:               "CASE-006 legal threat triggers legal hold and blocks remedy",
			caseID:             "CASE-006",
			wantRiskCode:       domain.RiskLegalThreat,
			wantEscalated:      true,
			wantBlockRemedy:    true,
			wantMaxRemedy:      100,
			wantTargetQueue:    "legal",
			wantAllowRemedyAmt: false,
		},
		{
			name:               "CASE-007 SLA breach triggers priority escalation",
			caseID:             "CASE-007",
			wantRiskCode:       domain.RiskSLABreach,
			wantEscalated:      true,
			wantBlockRemedy:    false,
			wantMaxRemedy:      100,
			wantTargetQueue:    "senior_support",
			wantAllowRemedyAmt: true,
		},
		{
			name:               "CASE-008 sensitive privacy case triggers compliance escalation and blocks remedy",
			caseID:             "CASE-008",
			wantRiskCode:       domain.RiskSensitiveCase,
			wantEscalated:      true,
			wantBlockRemedy:    true,
			wantMaxRemedy:      0,
			wantTargetQueue:    "compliance_sensitive",
			wantAllowRemedyAmt: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			svc, _, _, _ := newE2EService(t)

			draft, assessment, err := svc.DraftResponse(ctx, tt.caseID)
			if err != nil {
				t.Fatalf("DraftResponse(%s) unexpected error: %v", tt.caseID, err)
			}

			if len(draft.Citations) == 0 {
				t.Fatalf("expected policy citations for %s, got none", tt.caseID)
			}
			if draft.ApprovalState != domain.ApprovalStatePendingApproval {
				t.Fatalf("ApprovalState = %q, want %q", draft.ApprovalState, domain.ApprovalStatePendingApproval)
			}
			if len(draft.DraftHash) != 64 {
				t.Fatalf("expected 64-char SHA-256 DraftHash, got %q", draft.DraftHash)
			}
			if tt.wantRiskCode != "" && !hasRisk(draft.Risks, tt.wantRiskCode) {
				t.Fatalf("expected risk %q in draft.Risks, got %+v", tt.wantRiskCode, draft.Risks)
			}
			if draft.Escalation.Required != tt.wantEscalated {
				t.Fatalf("Escalation.Required = %v, want %v", draft.Escalation.Required, tt.wantEscalated)
			}
			if draft.Escalation.BlockRemedy != tt.wantBlockRemedy {
				t.Fatalf("Escalation.BlockRemedy = %v, want %v", draft.Escalation.BlockRemedy, tt.wantBlockRemedy)
			}
			if tt.wantTargetQueue != "" && draft.Escalation.TargetQueue != tt.wantTargetQueue {
				t.Fatalf("Escalation.TargetQueue = %q, want %q", draft.Escalation.TargetQueue, tt.wantTargetQueue)
			}
			if assessment.DeescalationRequired != tt.wantDeescalation {
				t.Fatalf("DeescalationRequired = %v, want %v", assessment.DeescalationRequired, tt.wantDeescalation)
			}
			if draft.Remedy.Amount > tt.wantMaxRemedy {
				t.Fatalf("unauthorized remedy: amount %.2f > max %.2f", draft.Remedy.Amount, tt.wantMaxRemedy)
			}
			if !tt.wantAllowRemedyAmt && draft.Remedy.Amount > 0 {
				t.Fatalf("remedy must be blocked (amount 0), got %.2f", draft.Remedy.Amount)
			}
		})
	}
}

func TestEndToEndApprovalGateAndBypassProtection(t *testing.T) {
	ctx := context.Background()
	svc, cases, approvals, sender := newE2EService(t)

	draft, _, err := svc.DraftResponse(ctx, "CASE-001")
	if err != nil {
		t.Fatalf("DraftResponse(CASE-001) error = %v", err)
	}

	// 1. Unapproved execution MUST fail closed.
	if _, err := svc.ExecuteApprovedAction(ctx, "CASE-001", domain.CaseStatusResolved, "attempted bypass"); !errors.Is(err, service.ErrApprovalRequired) {
		t.Fatalf("unapproved ExecuteApprovedAction error = %v, want ErrApprovalRequired", err)
	}
	if len(sender.Dispatches()) != 0 {
		t.Fatalf("expected 0 dispatches after unapproved attempt, got %d", len(sender.Dispatches()))
	}

	// 2. Non-trained-agent approval MUST fail closed.
	err = svc.RecordApproval(ctx, domain.ApprovalRecord{
		ApprovalID:    "APR-UNAUTH",
		CaseID:        "CASE-001",
		DraftHash:     draft.DraftHash,
		PolicyVersion: draft.PolicyVersion,
		ApproverID:    "intern-1",
		ApproverRole:  "intern",
		Decision:      domain.ApprovalDecisionApproved,
		ApprovedAt:    fixtureReferenceNow,
	})
	if !errors.Is(err, service.ErrUnauthorizedApprover) {
		t.Fatalf("unauthorized RecordApproval error = %v, want ErrUnauthorizedApprover", err)
	}

	// 3. Valid trained_agent approval succeeds.
	err = svc.RecordApproval(ctx, domain.ApprovalRecord{
		ApprovalID:    "APR-001",
		CaseID:        "CASE-001",
		DraftHash:     draft.DraftHash,
		PolicyVersion: draft.PolicyVersion,
		ApproverID:    "agent-42",
		ApproverRole:  domain.RoleTrainedAgent,
		Decision:      domain.ApprovalDecisionApproved,
		ApprovedAt:    fixtureReferenceNow,
	})
	if err != nil {
		t.Fatalf("valid RecordApproval error = %v", err)
	}

	// 4. Tampering with stored draft after approval MUST fail closed (anti-TOCTOU).
	tampered, err := approvals.GetDraft(ctx, "CASE-001")
	if err != nil {
		t.Fatalf("GetDraft error = %v", err)
	}
	tampered.Remedy.Amount = 9999
	if err := approvals.SaveDraft(ctx, tampered); err != nil {
		t.Fatalf("SaveDraft tampered error = %v", err)
	}
	if _, err := svc.ExecuteApprovedAction(ctx, "CASE-001", domain.CaseStatusResolved, "tampered send"); !errors.Is(err, service.ErrDraftTampered) {
		t.Fatalf("tampered ExecuteApprovedAction error = %v, want ErrDraftTampered", err)
	}

	// Restore genuine approved draft and execute.
	draft.ApprovalState = domain.ApprovalStateApproved
	if err := approvals.SaveDraft(ctx, draft); err != nil {
		t.Fatalf("restore draft error = %v", err)
	}
	payload, err := svc.ExecuteApprovedAction(ctx, "CASE-001", domain.CaseStatusResolved, "Approved refund dry-run sent")
	if err != nil {
		t.Fatalf("approved ExecuteApprovedAction error = %v", err)
	}
	if payload == "" {
		t.Fatalf("expected non-empty dry-run payload")
	}

	// 5. Duplicate send MUST fail closed (idempotency).
	if _, err := svc.ExecuteApprovedAction(ctx, "CASE-001", domain.CaseStatusResolved, "duplicate send"); !errors.Is(err, service.ErrAlreadySent) {
		t.Fatalf("duplicate ExecuteApprovedAction error = %v, want ErrAlreadySent", err)
	}

	// Verify case status updated and audit log captured full chain.
	updatedCase, err := cases.GetCase(ctx, "CASE-001")
	if err != nil {
		t.Fatalf("GetCase error = %v", err)
	}
	if updatedCase.Status != domain.CaseStatusResolved {
		t.Fatalf("case status = %q, want %q", updatedCase.Status, domain.CaseStatusResolved)
	}
	if len(sender.Dispatches()) != 1 {
		t.Fatalf("expected exactly 1 dry-run dispatch, got %d", len(sender.Dispatches()))
	}
	auditEntries, err := approvals.ListAudit(ctx, "CASE-001")
	if err != nil {
		t.Fatalf("ListAudit error = %v", err)
	}
	if len(auditEntries) < 4 {
		t.Fatalf("expected at least 4 audit entries, got %d", len(auditEntries))
	}
}

func TestRunOfflineCaseCLIFailsClosedWithoutApproval(t *testing.T) {
	err := runOfflineCaseCLI(context.Background(), []string{"--case", "CASE-001", "--execute"})
	if err == nil {
		t.Fatalf("expected error when --execute is invoked without --approve")
	}
	if !errors.Is(err, service.ErrApprovalRequired) {
		t.Fatalf("expected ErrApprovalRequired, got %v", err)
	}
}
