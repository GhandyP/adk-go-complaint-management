package policy_test

import (
	"strings"
	"testing"
	"time"

	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/policy"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

// Compile-time interface assertions against service ports.
var (
	_ service.PolicyEvaluator = (*policy.Engine)(nil)
	_ service.DraftValidator  = (*policy.Engine)(nil)
)

func basePolicy() domain.Policy {
	return domain.Policy{
		ID:              "POL-BILLING",
		Version:         "2026.1",
		Category:        "billing",
		SLAHours:        48,
		MaxCompensation: 100.00,
		Currency:        "USD",
		RequiredFacts:   []string{"order_id", "charge_date"},
		Sections: map[string]domain.PolicySection{
			"2.1": {ID: "2.1", Title: "Refund Limits", Text: "Frontline agents may propose refunds up to 100 USD subject to trained agent approval."},
			"3.4": {ID: "3.4", Title: "Escalation", Text: "Legal threats, sensitive cases, and incomplete cases must be escalated."},
			"4.1": {ID: "4.1", Title: "SLA Policy", Text: "Billing complaints must be answered within 48 hours."},
		},
	}
}

func baseComplaint(now time.Time) domain.Complaint {
	return domain.Complaint{
		CaseID: "CASE-100",
		Customer: domain.Customer{
			ID:    "CUST-1",
			Name:  "Jane Doe",
			Email: "jane@example.com",
		},
		Category:        "billing",
		Issue:           "This issue is about a duplicate charge on my invoice. Could you provide a courtesy review?",
		RequestedAmount: 50.00,
		Facts: map[string]string{
			"order_id":    "ORD-999",
			"charge_date": "2026-12-01",
		},
		OpenedAt: now.Add(-12 * time.Hour),
		Status:   domain.CaseStatusOpen,
	}
}

func baseDraft(assessment domain.PreDraftAssessment, pol domain.Policy) domain.ComplaintDraft {
	return domain.ComplaintDraft{
		CaseID:          assessment.CaseID,
		PolicyID:        pol.ID,
		PolicyVersion:   pol.Version,
		Acknowledgement: "Thank you for contacting us regarding your billing concern.",
		Findings:        "We reviewed order ORD-999 and confirmed the duplicate charge.",
		Remedy: domain.Remedy{
			Type:             domain.RemedyTypeRefund,
			Description:      "Propose a 50 USD refund pending trained agent approval.",
			Amount:           50.00,
			Currency:         pol.Currency,
			MaxAuthorized:    pol.MaxCompensation,
			RequiresApproval: true,
		},
		NextStep: "A trained agent will review and approve this refund.",
		Citations: []domain.PolicyCitation{
			{
				PolicyID: pol.ID,
				Version:  pol.Version,
				Section:  "2.1",
				Excerpt:  pol.Sections["2.1"].Text,
			},
		},
		Risks:         append([]domain.Risk(nil), assessment.Risks...),
		Escalation:    assessment.Escalation,
		ApprovalState: domain.ApprovalStatePendingApproval,
	}
}

func hasRisk(risks []domain.Risk, code string) bool {
	for _, r := range risks {
		if r.Code == code {
			return true
		}
	}
	return false
}

func hasReason(reasons []string, reason string) bool {
	for _, r := range reasons {
		if r == reason {
			return true
		}
	}
	return false
}

func TestEngineEvaluate(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	engine := policy.NewEngine()

	tests := []struct {
		name                 string
		mutate               func(*domain.Complaint, *domain.Policy)
		wantRisks            []string
		wantMissingFacts     []string
		wantSLABreached      bool
		wantRepeatCount      int
		wantDeescalation     bool
		wantEscalationReq    bool
		wantBlockRemedy      bool
		wantSeverity         string
		wantTargetQueue      string
		wantEscalationReason string
	}{
		{
			name:              "clean happy path avoids false positives on issue and courtesy",
			mutate:            func(c *domain.Complaint, p *domain.Policy) {},
			wantRisks:         nil,
			wantEscalationReq: false,
			wantBlockRemedy:   false,
			wantSeverity:      domain.EscalationSeverityNone,
			wantTargetQueue:   "",
		},
		{
			name: "missing required facts blocks remedy and escalates",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.Facts = map[string]string{"order_id": "   "}
			},
			wantRisks:            []string{domain.RiskMissingFacts},
			wantMissingFacts:     []string{"order_id", "charge_date"},
			wantEscalationReq:    true,
			wantBlockRemedy:      true,
			wantSeverity:         domain.EscalationSeverityPriority,
			wantTargetQueue:      "case_intake",
			wantEscalationReason: "missing_required_facts",
		},
		{
			name: "legal threat triggers legal hold and blocks remedy",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.Issue = "If this is not resolved today I will contact my ATTORNEY and file a lawsuit."
			},
			wantRisks:            []string{domain.RiskLegalThreat},
			wantEscalationReq:    true,
			wantBlockRemedy:      true,
			wantSeverity:         domain.EscalationSeverityLegalHold,
			wantTargetQueue:      "legal",
			wantEscalationReason: "legal_threat",
		},
		{
			name: "sensitive category routes to compliance_sensitive and blocks remedy",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.Category = "privacy"
				c.Issue = "My account details were visible to another user."
			},
			wantRisks:            []string{domain.RiskSensitiveCase},
			wantEscalationReq:    true,
			wantBlockRemedy:      true,
			wantSeverity:         domain.EscalationSeverityUrgent,
			wantTargetQueue:      "compliance_sensitive",
			wantEscalationReason: "sensitive_case",
		},
		{
			name: "sensitive keyword in issue triggers sensitive case escalation",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.Issue = "I believe there was unauthorized access and a GDPR violation on my profile."
			},
			wantRisks:            []string{domain.RiskSensitiveCase},
			wantEscalationReq:    true,
			wantBlockRemedy:      true,
			wantSeverity:         domain.EscalationSeverityUrgent,
			wantTargetQueue:      "compliance_sensitive",
			wantEscalationReason: "sensitive_case",
		},
		{
			name: "legal threat overrides sensitive queue and severity",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.Category = "privacy"
				c.Issue = "This data breach is unacceptable and my lawyer will take you to court."
			},
			wantRisks:            []string{domain.RiskLegalThreat, domain.RiskSensitiveCase},
			wantEscalationReq:    true,
			wantBlockRemedy:      true,
			wantSeverity:         domain.EscalationSeverityLegalHold,
			wantTargetQueue:      "legal",
			wantEscalationReason: "legal_threat",
		},
		{
			name: "abusive language sets deescalation without blocking remedy",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.Issue = "You incompetent scam artists billed me twice, what a trash company."
			},
			wantRisks:         []string{domain.RiskAbusiveLanguage},
			wantDeescalation:  true,
			wantEscalationReq: false,
			wantBlockRemedy:   false,
			wantSeverity:      domain.EscalationSeverityNone,
		},
		{
			name: "single prior complaint in different category does not trigger repeat",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.History = []domain.HistoryEntry{
					{ID: "H-1", Category: "shipping", Summary: "Late package"},
				}
			},
			wantRisks:         nil,
			wantRepeatCount:   0,
			wantEscalationReq: false,
			wantSeverity:      domain.EscalationSeverityNone,
		},
		{
			name: "prior complaint in same category triggers repeated complaint escalation",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.History = []domain.HistoryEntry{
					{ID: "H-1", Category: "billing", Summary: "Previous double charge"},
				}
			},
			wantRisks:            []string{domain.RiskRepeatedComplaint},
			wantRepeatCount:      1,
			wantEscalationReq:    true,
			wantBlockRemedy:      false,
			wantSeverity:         domain.EscalationSeverityPriority,
			wantTargetQueue:      "senior_support",
			wantEscalationReason: "repeated_complaint",
		},
		{
			name: "two prior complaints across other categories trigger repeated complaint",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.History = []domain.HistoryEntry{
					{ID: "H-1", Category: "shipping", Summary: "Damaged item"},
					{ID: "H-2", Category: "support", Summary: "Long hold time"},
				}
			},
			wantRisks:            []string{domain.RiskRepeatedComplaint},
			wantRepeatCount:      2,
			wantEscalationReq:    true,
			wantBlockRemedy:      false,
			wantSeverity:         domain.EscalationSeverityPriority,
			wantTargetQueue:      "senior_support",
			wantEscalationReason: "repeated_complaint",
		},
		{
			name: "exact SLA boundary is not a breach",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.OpenedAt = now.Add(-48 * time.Hour)
			},
			wantSLABreached:   false,
			wantEscalationReq: false,
			wantSeverity:      domain.EscalationSeverityNone,
		},
		{
			name: "exceeding SLA threshold triggers SLA breach escalation",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.OpenedAt = now.Add(-49 * time.Hour)
			},
			wantRisks:            []string{domain.RiskSLABreach},
			wantSLABreached:      true,
			wantEscalationReq:    true,
			wantBlockRemedy:      false,
			wantSeverity:         domain.EscalationSeverityPriority,
			wantTargetQueue:      "senior_support",
			wantEscalationReason: "sla_breach",
		},
		{
			name: "requested amount exceeding policy cap triggers refund limit escalation",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.RequestedAmount = 250.00
			},
			wantRisks:            []string{domain.RiskRefundLimitExceeded},
			wantEscalationReq:    true,
			wantBlockRemedy:      false,
			wantSeverity:         domain.EscalationSeverityPriority,
			wantTargetQueue:      "senior_support",
			wantEscalationReason: "refund_limit_exceeded",
		},
		{
			name: "combined triggers preserve highest severity and queue",
			mutate: func(c *domain.Complaint, p *domain.Policy) {
				c.Facts = nil
				c.Issue = "This is a scam and identity theft on my account!"
				c.OpenedAt = now.Add(-72 * time.Hour)
				c.RequestedAmount = 500.00
				c.History = []domain.HistoryEntry{
					{ID: "H-1", Category: "billing", Summary: "Prior billing issue"},
				}
			},
			wantRisks: []string{
				domain.RiskMissingFacts,
				domain.RiskSensitiveCase,
				domain.RiskAbusiveLanguage,
				domain.RiskRepeatedComplaint,
				domain.RiskSLABreach,
				domain.RiskRefundLimitExceeded,
			},
			wantMissingFacts:     []string{"order_id", "charge_date"},
			wantSLABreached:      true,
			wantRepeatCount:      1,
			wantDeescalation:     true,
			wantEscalationReq:    true,
			wantBlockRemedy:      true,
			wantSeverity:         domain.EscalationSeverityUrgent,
			wantTargetQueue:      "compliance_sensitive",
			wantEscalationReason: "sensitive_case",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pol := basePolicy()
			comp := baseComplaint(now)
			tt.mutate(&comp, &pol)

			got := engine.Evaluate(comp, pol, now)

			if got.CaseID != comp.CaseID {
				t.Errorf("CaseID = %q, want %q", got.CaseID, comp.CaseID)
			}
			if got.PolicyID != pol.ID || got.PolicyVersion != pol.Version {
				t.Errorf("Policy = %s@%s, want %s@%s", got.PolicyID, got.PolicyVersion, pol.ID, pol.Version)
			}
			if got.MaxAuthorizedRemedy != pol.MaxCompensation || got.Currency != pol.Currency {
				t.Errorf("MaxAuthorizedRemedy = %.2f %s, want %.2f %s", got.MaxAuthorizedRemedy, got.Currency, pol.MaxCompensation, pol.Currency)
			}
			if got.SLABreached != tt.wantSLABreached {
				t.Errorf("SLABreached = %v, want %v", got.SLABreached, tt.wantSLABreached)
			}
			if got.RepeatCount != tt.wantRepeatCount {
				t.Errorf("RepeatCount = %d, want %d", got.RepeatCount, tt.wantRepeatCount)
			}
			if got.DeescalationRequired != tt.wantDeescalation {
				t.Errorf("DeescalationRequired = %v, want %v", got.DeescalationRequired, tt.wantDeescalation)
			}
			if len(got.MissingFacts) != len(tt.wantMissingFacts) {
				t.Errorf("MissingFacts = %v, want %v", got.MissingFacts, tt.wantMissingFacts)
			} else {
				for i := range tt.wantMissingFacts {
					if got.MissingFacts[i] != tt.wantMissingFacts[i] {
						t.Errorf("MissingFacts[%d] = %q, want %q", i, got.MissingFacts[i], tt.wantMissingFacts[i])
					}
				}
			}
			if len(got.Risks) != len(tt.wantRisks) {
				t.Errorf("Risks count = %d (%v), want %d (%v)", len(got.Risks), got.Risks, len(tt.wantRisks), tt.wantRisks)
			}
			for _, wantCode := range tt.wantRisks {
				if !hasRisk(got.Risks, wantCode) {
					t.Errorf("expected risk %q not found in %v", wantCode, got.Risks)
				}
			}
			if got.Escalation.Required != tt.wantEscalationReq {
				t.Errorf("Escalation.Required = %v, want %v", got.Escalation.Required, tt.wantEscalationReq)
			}
			if got.Escalation.BlockRemedy != tt.wantBlockRemedy {
				t.Errorf("Escalation.BlockRemedy = %v, want %v", got.Escalation.BlockRemedy, tt.wantBlockRemedy)
			}
			if got.Escalation.Severity != tt.wantSeverity {
				t.Errorf("Escalation.Severity = %q, want %q", got.Escalation.Severity, tt.wantSeverity)
			}
			if got.Escalation.TargetQueue != tt.wantTargetQueue {
				t.Errorf("Escalation.TargetQueue = %q, want %q", got.Escalation.TargetQueue, tt.wantTargetQueue)
			}
			if tt.wantEscalationReason != "" && !hasReason(got.Escalation.Reasons, tt.wantEscalationReason) {
				t.Errorf("Escalation.Reasons = %v, expected reason %q", got.Escalation.Reasons, tt.wantEscalationReason)
			}
		})
	}
}

func TestEngineValidateDraft(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	engine := policy.NewEngine()

	tests := []struct {
		name           string
		setup          func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment)
		wantErrContain string
	}{
		{
			name: "valid monetary draft within cap and requiring approval",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				return draft, pol, assessment
			},
		},
		{
			name: "valid escalated draft with blocked remedy using info_request",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Facts = nil
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy = domain.Remedy{
					Type:             domain.RemedyTypeInfoRequest,
					Description:      "Request missing order_id and charge_date before evaluating remedy.",
					Amount:           0,
					RequiresApproval: false,
				}
				return draft, pol, assessment
			},
		},
		{
			name: "fails basic validation when acknowledgement is empty",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.Acknowledgement = "   "
				return draft, pol, assessment
			},
			wantErrContain: "acknowledgement",
		},
		{
			name: "rejects mismatched caseID",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.CaseID = "CASE-OTHER"
				return draft, pol, assessment
			},
			wantErrContain: "caseID",
		},
		{
			name: "rejects mismatched policy version",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.PolicyVersion = "2020.0"
				return draft, pol, assessment
			},
			wantErrContain: "policyVersion",
		},
		{
			name: "rejects draft with no policy citations",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.Citations = nil
				return draft, pol, assessment
			},
			wantErrContain: "at least one policy citation",
		},
		{
			name: "rejects hallucinated policy section citation",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.Citations = []domain.PolicyCitation{
					{PolicyID: pol.ID, Version: pol.Version, Section: "99.9", Excerpt: "Invented clause"},
				}
				return draft, pol, assessment
			},
			wantErrContain: "unknown policy section",
		},
		{
			name: "rejects citation with wrong policy version",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.Citations = []domain.PolicyCitation{
					{PolicyID: pol.ID, Version: "1999.1", Section: "2.1"},
				}
				return draft, pol, assessment
			},
			wantErrContain: "does not match policy version",
		},
		{
			name: "rejects monetary remedy when escalation blocks remedy",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Issue = "I will sue your company in court."
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				return draft, pol, assessment
			},
			wantErrContain: "remedy is blocked by escalation policy",
		},
		{
			name: "rejects zero-amount refund type when escalation blocks remedy",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Facts = nil
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy = domain.Remedy{
					Type:             domain.RemedyTypeFeeWaiver,
					Description:      "Waive future fee",
					Amount:           0,
					RequiresApproval: true,
				}
				return draft, pol, assessment
			},
			wantErrContain: "remedy is blocked by escalation policy",
		},
		{
			name: "rejects remedy exceeding maximum authorized compensation",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy.Amount = 150.00
				return draft, pol, assessment
			},
			wantErrContain: "exceeds maximum authorized",
		},
		{
			name: "rejects monetary remedy without human approval requirement",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				assessment := engine.Evaluate(baseComplaint(now), pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy.RequiresApproval = false
				return draft, pol, assessment
			},
			wantErrContain: "must require human approval",
		},
		{
			name: "rejects draft that drops a pre-draft risk",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.OpenedAt = now.Add(-60 * time.Hour)
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Risks = nil
				return draft, pol, assessment
			},
			wantErrContain: "dropped required pre-draft risk",
		},
		{
			name: "rejects draft that downgrades mandatory escalation",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.OpenedAt = now.Add(-60 * time.Hour)
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Escalation.Required = false
				return draft, pol, assessment
			},
			wantErrContain: "downgraded mandatory escalation",
		},
		{
			name: "rejects draft that downgrades blockRemedy flag",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Category = "privacy"
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy = domain.Remedy{Type: domain.RemedyTypeNone, Amount: 0}
				draft.Escalation.BlockRemedy = false
				return draft, pol, assessment
			},
			wantErrContain: "downgraded remedy block",
		},
		{
			name: "rejects draft that downgrades escalation severity",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Issue = "My lawyer will file a lawsuit."
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy = domain.Remedy{Type: domain.RemedyTypeNone, Amount: 0}
				draft.Escalation.Severity = domain.EscalationSeverityPriority
				return draft, pol, assessment
			},
			wantErrContain: "downgraded escalation severity",
		},
		{
			name: "rejects draft that omits escalation severity on mandatory escalation",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Issue = "My lawyer will file a lawsuit."
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy = domain.Remedy{Type: domain.RemedyTypeNone, Amount: 0}
				draft.Escalation.Severity = ""
				return draft, pol, assessment
			},
			wantErrContain: "downgraded escalation severity",
		},
		{
			name: "rejects draft that omits escalation targetQueue on mandatory escalation",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Issue = "My lawyer will file a lawsuit."
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy = domain.Remedy{Type: domain.RemedyTypeNone, Amount: 0}
				draft.Escalation.TargetQueue = ""
				return draft, pol, assessment
			},
			wantErrContain: "downgraded escalation targetQueue",
		},
		{
			name: "rejects draft that downgrades escalation targetQueue from legal to case_intake",
			setup: func() (domain.ComplaintDraft, domain.Policy, domain.PreDraftAssessment) {
				pol := basePolicy()
				comp := baseComplaint(now)
				comp.Issue = "My lawyer will file a lawsuit."
				assessment := engine.Evaluate(comp, pol, now)
				draft := baseDraft(assessment, pol)
				draft.Remedy = domain.Remedy{Type: domain.RemedyTypeNone, Amount: 0}
				draft.Escalation.TargetQueue = "case_intake"
				return draft, pol, assessment
			},
			wantErrContain: "downgraded escalation targetQueue",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			draft, pol, assessment := tt.setup()
			err := engine.ValidateDraft(draft, pol, assessment)

			if tt.wantErrContain == "" {
				if err != nil {
					t.Fatalf("ValidateDraft() unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateDraft() = nil, want error containing %q", tt.wantErrContain)
			}
			if !strings.Contains(err.Error(), tt.wantErrContain) {
				t.Errorf("ValidateDraft() error = %q, want substring %q", err.Error(), tt.wantErrContain)
			}
		})
	}
}
