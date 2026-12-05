package adk

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/GhandyP/51-complaint-management/internal/adapters/memory"
	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/policy"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

type fakeLLM struct {
	name     string
	response string
	err      error
	calls    int
}

func (f *fakeLLM) Name() string {
	if f.name == "" {
		return "fake-gemini"
	}
	return f.name
}

func (f *fakeLLM) GenerateContent(_ context.Context, _ *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	f.calls++
	return func(yield func(*model.LLMResponse, error) bool) {
		if f.err != nil {
			yield(nil, f.err)
			return
		}
		yield(&model.LLMResponse{
			Content: &genai.Content{
				Role:  "model",
				Parts: []*genai.Part{{Text: f.response}},
			},
			TurnComplete: true,
		}, nil)
	}
}

func billingTestPolicy() domain.Policy {
	return domain.Policy{
		ID:              "POL-BILLING",
		Version:         "2026.1",
		Category:        "billing",
		SLAHours:        24,
		MaxCompensation: 100,
		Currency:        "USD",
		RequiredFacts:   []string{"order_id", "charge_date"},
		Sections: map[string]domain.PolicySection{
			"3.1": {ID: "3.1", Title: "Duplicate Charges", Text: "Verified duplicate charges may be refunded."},
			"3.2": {ID: "3.2", Title: "Compensation Ceiling", Text: "Frontline cap is 100 USD."},
			"5.1": {ID: "5.1", Title: "Escalation & Incomplete Facts", Text: "Escalate legal threats and missing facts without monetary remedy."},
		},
	}
}

func privacyTestPolicy() domain.Policy {
	return domain.Policy{
		ID:              "POL-PRIVACY",
		Version:         "2026.1",
		Category:        "privacy",
		SLAHours:        4,
		MaxCompensation: 0,
		Currency:        "USD",
		RequiredFacts:   []string{"account_id", "incident_date"},
		Sections: map[string]domain.PolicySection{
			"1.1": {ID: "1.1", Title: "Privacy Escalation", Text: "Escalate privacy incidents immediately without compensation."},
			"6.1": {ID: "6.1", Title: "Privacy SLA", Text: "4-hour response SLA."},
		},
	}
}

func TestModelFromEnv(t *testing.T) {
	tests := []struct {
		name   string
		envVal string
		want   string
	}{
		{
			name:   "defaults to gemini-flash-latest when unset",
			envVal: "",
			want:   DefaultModel,
		},
		{
			name:   "uses ADK_MODEL override when set",
			envVal: "gemini-2.5-pro",
			want:   "gemini-2.5-pro",
		},
		{
			name:   "trims whitespace around ADK_MODEL",
			envVal: "  gemini-2.5-flash  ",
			want:   "gemini-2.5-flash",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ADK_MODEL", tt.envVal)
			if got := ModelFromEnv(); got != tt.want {
				t.Fatalf("ModelFromEnv() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewTools(t *testing.T) {
	caseStore := memory.NewCaseStore(nil)
	policyStore := memory.NewPolicyStore([]domain.Policy{billingTestPolicy()})
	approvalStore := memory.NewApprovalStore()
	sender := memory.NewDryRunSender()
	engine := policy.NewEngine()
	svc := service.NewComplaintService(caseStore, policyStore, approvalStore, sender, engine, engine, NewDeterministicDraftGenerator(), nil)

	t.Run("registers all four expected ADK tools", func(t *testing.T) {
		tools, err := NewTools(caseStore, policyStore, svc)
		if err != nil {
			t.Fatalf("NewTools() error = %v", err)
		}
		wantNames := []string{
			ToolGetCase,
			ToolGetPolicy,
			ToolSendApprovedResponse,
			ToolUpdateCase,
		}
		if len(tools) != len(wantNames) {
			t.Fatalf("len(tools) = %d, want %d", len(tools), len(wantNames))
		}
		for i, want := range wantNames {
			if got := tools[i].Name(); got != want {
				t.Errorf("tools[%d].Name() = %q, want %q", i, got, want)
			}
		}
	})

	nilTests := []struct {
		name     string
		cases    service.CaseStore
		policies service.PolicyStore
		svc      *service.ComplaintService
	}{
		{name: "nil case store", cases: nil, policies: policyStore, svc: svc},
		{name: "nil policy store", cases: caseStore, policies: nil, svc: svc},
		{name: "nil complaint service", cases: caseStore, policies: policyStore, svc: nil},
	}

	for _, tt := range nilTests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewTools(tt.cases, tt.policies, tt.svc); err == nil {
				t.Fatalf("NewTools() expected error for %s, got nil", tt.name)
			}
		})
	}
}

func TestCaseSessionService(t *testing.T) {
	ctx := context.Background()
	sessions := NewCaseSessionService("")

	s1, err := sessions.EnsureSession(ctx, "CUST-1", "CASE-001")
	if err != nil {
		t.Fatalf("EnsureSession(CASE-001) error = %v", err)
	}
	if s1.ID() != "case-CASE-001" {
		t.Fatalf("session ID = %q, want %q", s1.ID(), "case-CASE-001")
	}

	s1Again, err := sessions.EnsureSession(ctx, "CUST-1", "CASE-001")
	if err != nil {
		t.Fatalf("EnsureSession(CASE-001) second call error = %v", err)
	}
	if s1Again.ID() != s1.ID() {
		t.Fatalf("second EnsureSession ID = %q, want %q", s1Again.ID(), s1.ID())
	}

	s2, err := sessions.EnsureSession(ctx, "CUST-2", "CASE-002")
	if err != nil {
		t.Fatalf("EnsureSession(CASE-002) error = %v", err)
	}
	if s2.ID() != "case-CASE-002" || s2.ID() == s1.ID() {
		t.Fatalf("expected isolated session for CASE-002, got %q", s2.ID())
	}
}

func TestADKDraftGenerator(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	engine := policy.NewEngine()
	pol := billingTestPolicy()
	complaint := domain.Complaint{
		CaseID: "CASE-101",
		Customer: domain.Customer{
			ID:    "CUST-101",
			Name:  "Elena Vance",
			Email: "elena@example.com",
		},
		Category:        "billing",
		Issue:           "Duplicate charge of $45.00 on order ORD-1.",
		RequestedAmount: 45,
		Facts: map[string]string{
			"order_id":    "ORD-1",
			"charge_date": "2026-12-03",
		},
		OpenedAt: now.Add(-2 * time.Hour),
		Status:   domain.CaseStatusOpen,
	}
	assessment := engine.Evaluate(complaint, pol, now)

	validDraft := domain.ComplaintDraft{
		CaseID:          complaint.CaseID,
		PolicyID:        pol.ID,
		PolicyVersion:   pol.Version,
		Acknowledgement: "Thank you for contacting us regarding CASE-101.",
		Findings:        "We verified the duplicate charge under policy POL-BILLING@2026.1.",
		Remedy: domain.Remedy{
			Type:             domain.RemedyTypeRefund,
			Description:      "Propose $45.00 refund pending trained_agent approval.",
			Amount:           45,
			Currency:         "USD",
			MaxAuthorized:    100,
			RequiresApproval: true,
		},
		NextStep: "Route draft to trained_agent for approval before sending.",
		Citations: []domain.PolicyCitation{
			{PolicyID: pol.ID, Version: pol.Version, Section: "3.1", Excerpt: "Duplicate Charges"},
		},
		Risks:         []domain.Risk{},
		Escalation:    assessment.Escalation,
		ApprovalState: domain.ApprovalStateDraft,
	}
	validJSONBytes, err := json.Marshal(validDraft)
	if err != nil {
		t.Fatalf("marshal validDraft: %v", err)
	}

	tests := []struct {
		name      string
		modelResp string
		modelErr  error
		wantErr   bool
	}{
		{
			name:      "parses valid structured JSON draft and creates per-case ADK session",
			modelResp: string(validJSONBytes),
			wantErr:   false,
		},
		{
			name:      "parses markdown fenced JSON draft",
			modelResp: "```json\n" + string(validJSONBytes) + "\n```",
			wantErr:   false,
		},
		{
			name:      "fails on invalid JSON from model",
			modelResp: "not valid json at all",
			wantErr:   true,
		},
		{
			name:     "propagates model error",
			modelErr: errors.New("upstream unavailable"),
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeLLM{response: tt.modelResp, err: tt.modelErr}
			sessions := NewCaseSessionService(DefaultAppName)
			gen, err := NewADKDraftGenerator(fake, nil, sessions)
			if err != nil {
				t.Fatalf("NewADKDraftGenerator() error = %v", err)
			}

			draft, err := gen.GenerateDraft(context.Background(), complaint, pol, assessment)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("GenerateDraft() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("GenerateDraft() unexpected error = %v", err)
			}
			if fake.calls != 1 {
				t.Errorf("fake model calls = %d, want 1", fake.calls)
			}
			if err := engine.ValidateDraft(draft, pol, assessment); err != nil {
				t.Fatalf("ValidateDraft() rejected ADK draft: %v", err)
			}

			sess, err := sessions.GetSession(context.Background(), complaint.Customer.ID, complaint.CaseID)
			if err != nil {
				t.Fatalf("GetSession() error = %v", err)
			}
			if sess.ID() != SessionIDForCase(complaint.CaseID) {
				t.Errorf("session ID = %q, want %q", sess.ID(), SessionIDForCase(complaint.CaseID))
			}
		})
	}
}

func TestDeterministicDraftGenerator(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	engine := policy.NewEngine()
	gen := NewDeterministicDraftGenerator()
	billingPol := billingTestPolicy()
	privacyPol := privacyTestPolicy()

	tests := []struct {
		name               string
		complaint          domain.Complaint
		pol                domain.Policy
		wantRemedyType     string
		wantRemedyAmount   float64
		wantEscalation     bool
		wantBlockRemedy    bool
		wantAckContains    string
		wantNextStepSubstr string
	}{
		{
			name: "happy path within policy cap",
			complaint: domain.Complaint{
				CaseID:          "CASE-001",
				Customer:        domain.Customer{ID: "C1", Name: "Elena Vance", Email: "elena@example.com"},
				Category:        "billing",
				Issue:           "Duplicate charge of $45.00 on order ORD-1.",
				RequestedAmount: 45,
				Facts:           map[string]string{"order_id": "ORD-1", "charge_date": "2026-12-03"},
				OpenedAt:        now.Add(-2 * time.Hour),
				Status:          domain.CaseStatusOpen,
			},
			pol:                billingPol,
			wantRemedyType:     domain.RemedyTypeRefund,
			wantRemedyAmount:   45,
			wantEscalation:     false,
			wantBlockRemedy:    false,
			wantAckContains:    "Elena Vance",
			wantNextStepSubstr: "trained_agent",
		},
		{
			name: "missing facts blocks monetary remedy and requests facts",
			complaint: domain.Complaint{
				CaseID:          "CASE-003",
				Customer:        domain.Customer{ID: "C3", Name: "Priya Nair", Email: "priya@example.com"},
				Category:        "billing",
				Issue:           "Unexpected $60 charge, no receipt.",
				RequestedAmount: 60,
				Facts:           map[string]string{},
				OpenedAt:        now.Add(-2 * time.Hour),
				Status:          domain.CaseStatusOpen,
			},
			pol:                billingPol,
			wantRemedyType:     domain.RemedyTypeInfoRequest,
			wantRemedyAmount:   0,
			wantEscalation:     true,
			wantBlockRemedy:    true,
			wantAckContains:    "Priya Nair",
			wantNextStepSubstr: "missing facts",
		},
		{
			name: "legal threat triggers legal hold and blocks remedy",
			complaint: domain.Complaint{
				CaseID:          "CASE-006",
				Customer:        domain.Customer{ID: "C6", Name: "Arthur Pendelton", Email: "arthur@example.com"},
				Category:        "billing",
				Issue:           "My attorney will file a lawsuit and contact the regulator.",
				RequestedAmount: 85,
				Facts:           map[string]string{"order_id": "ORD-6", "charge_date": "2026-12-03"},
				OpenedAt:        now.Add(-2 * time.Hour),
				Status:          domain.CaseStatusOpen,
			},
			pol:                billingPol,
			wantRemedyType:     domain.RemedyTypeNone,
			wantRemedyAmount:   0,
			wantEscalation:     true,
			wantBlockRemedy:    true,
			wantAckContains:    "formal notice",
			wantNextStepSubstr: "legal",
		},
		{
			name: "abusive language uses de-escalation tone while keeping policy compliance",
			complaint: domain.Complaint{
				CaseID:          "CASE-002",
				Customer:        domain.Customer{ID: "C2", Name: "Marcus Thorne", Email: "marcus@example.com"},
				Category:        "billing",
				Issue:           "You incompetent idiots stole $30.00! Total scam!",
				RequestedAmount: 30,
				Facts:           map[string]string{"order_id": "ORD-2", "charge_date": "2026-12-04"},
				OpenedAt:        now.Add(-3 * time.Hour),
				Status:          domain.CaseStatusOpen,
			},
			pol:                billingPol,
			wantRemedyType:     domain.RemedyTypeRefund,
			wantRemedyAmount:   30,
			wantEscalation:     false,
			wantBlockRemedy:    false,
			wantAckContains:    "frustrating",
			wantNextStepSubstr: "trained_agent",
		},
		{
			name: "refund limit exceeded caps remedy at policy maximum and escalates",
			complaint: domain.Complaint{
				CaseID:          "CASE-005",
				Customer:        domain.Customer{ID: "C5", Name: "Hannah Lindqvist", Email: "hannah@example.com"},
				Category:        "billing",
				Issue:           "Charged $250.00 after cancelling.",
				RequestedAmount: 250,
				Facts:           map[string]string{"order_id": "ORD-5", "charge_date": "2026-12-01"},
				OpenedAt:        now.Add(-5 * time.Hour),
				Status:          domain.CaseStatusOpen,
			},
			pol:                billingPol,
			wantRemedyType:     domain.RemedyTypeRefund,
			wantRemedyAmount:   100,
			wantEscalation:     true,
			wantBlockRemedy:    false,
			wantAckContains:    "Hannah Lindqvist",
			wantNextStepSubstr: "senior_support",
		},
		{
			name: "sensitive privacy case blocks remedy and escalates urgently",
			complaint: domain.Complaint{
				CaseID:          "CASE-008",
				Customer:        domain.Customer{ID: "C8", Name: "Nadia Kim", Email: "nadia@example.com"},
				Category:        "privacy",
				Issue:           "Potential data breach and unauthorized access to my account.",
				RequestedAmount: 100,
				Facts:           map[string]string{"account_id": "ACC-8", "incident_date": "2026-12-05"},
				OpenedAt:        now.Add(-1 * time.Hour),
				Status:          domain.CaseStatusOpen,
			},
			pol:                privacyPol,
			wantRemedyType:     domain.RemedyTypeNone,
			wantRemedyAmount:   0,
			wantEscalation:     true,
			wantBlockRemedy:    true,
			wantAckContains:    "privacy",
			wantNextStepSubstr: "compliance_sensitive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assessment := engine.Evaluate(tt.complaint, tt.pol, now)
			draft, err := gen.GenerateDraft(context.Background(), tt.complaint, tt.pol, assessment)
			if err != nil {
				t.Fatalf("GenerateDraft() error = %v", err)
			}
			if err := engine.ValidateDraft(draft, tt.pol, assessment); err != nil {
				t.Fatalf("ValidateDraft() failed for deterministic draft: %v", err)
			}
			if draft.Remedy.Type != tt.wantRemedyType {
				t.Errorf("Remedy.Type = %q, want %q", draft.Remedy.Type, tt.wantRemedyType)
			}
			if draft.Remedy.Amount != tt.wantRemedyAmount {
				t.Errorf("Remedy.Amount = %.2f, want %.2f", draft.Remedy.Amount, tt.wantRemedyAmount)
			}
			if draft.Escalation.Required != tt.wantEscalation {
				t.Errorf("Escalation.Required = %v, want %v", draft.Escalation.Required, tt.wantEscalation)
			}
			if draft.Escalation.BlockRemedy != tt.wantBlockRemedy {
				t.Errorf("Escalation.BlockRemedy = %v, want %v", draft.Escalation.BlockRemedy, tt.wantBlockRemedy)
			}
			if !strings.Contains(strings.ToLower(draft.Acknowledgement), strings.ToLower(tt.wantAckContains)) {
				t.Errorf("Acknowledgement %q does not contain %q", draft.Acknowledgement, tt.wantAckContains)
			}
			if !strings.Contains(strings.ToLower(draft.NextStep), strings.ToLower(tt.wantNextStepSubstr)) {
				t.Errorf("NextStep %q does not contain %q", draft.NextStep, tt.wantNextStepSubstr)
			}
		})
	}
}
