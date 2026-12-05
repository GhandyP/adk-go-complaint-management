package domain

import (
	"testing"
	"time"
)

func TestComplaintValidate(t *testing.T) {
	tests := []struct {
		name      string
		complaint Complaint
		wantErr   bool
	}{
		{
			name: "valid complaint",
			complaint: Complaint{
				CaseID:   "CASE-001",
				Customer: Customer{ID: "CUST-1", Name: "Ada"},
				Issue:    "Duplicate billing charge",
				OpenedAt: time.Now(),
				Status:   CaseStatusOpen,
			},
			wantErr: false,
		},
		{
			name: "missing caseID",
			complaint: Complaint{
				Customer: Customer{ID: "CUST-1"},
				Issue:    "Duplicate billing charge",
			},
			wantErr: true,
		},
		{
			name: "missing customer id",
			complaint: Complaint{
				CaseID: "CASE-001",
				Issue:  "Duplicate billing charge",
			},
			wantErr: true,
		},
		{
			name: "missing issue",
			complaint: Complaint{
				CaseID:   "CASE-001",
				Customer: Customer{ID: "CUST-1"},
			},
			wantErr: true,
		},
		{
			name: "negative requested amount",
			complaint: Complaint{
				CaseID:          "CASE-001",
				Customer:        Customer{ID: "CUST-1"},
				Issue:           "Refund request",
				RequestedAmount: -10,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.complaint.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestPolicyValidate(t *testing.T) {
	validSections := map[string]PolicySection{
		"3.1": {ID: "3.1", Title: "Refunds", Text: "Refunds up to $100."},
	}
	tests := []struct {
		name    string
		policy  Policy
		wantErr bool
	}{
		{
			name: "valid policy",
			policy: Policy{
				ID:              "POL-BILLING",
				Version:         "2026.1",
				SLAHours:        24,
				MaxCompensation: 100,
				Currency:        "USD",
				Sections:        validSections,
			},
			wantErr: false,
		},
		{
			name: "missing version",
			policy: Policy{
				ID:       "POL-BILLING",
				SLAHours: 24,
				Sections: validSections,
			},
			wantErr: true,
		},
		{
			name: "non-positive SLA",
			policy: Policy{
				ID:       "POL-BILLING",
				Version:  "2026.1",
				SLAHours: 0,
				Sections: validSections,
			},
			wantErr: true,
		},
		{
			name: "no sections",
			policy: Policy{
				ID:       "POL-BILLING",
				Version:  "2026.1",
				SLAHours: 24,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestComplaintDraftCanonicalHash(t *testing.T) {
	base := ComplaintDraft{
		CaseID:          "CASE-100",
		PolicyID:        "POL-BILLING",
		PolicyVersion:   "2026.1",
		Acknowledgement: "Thank you for reaching out.",
		Findings:        "We reviewed your invoice.",
		Remedy: Remedy{
			Type:             RemedyTypeRefund,
			Description:      "Refund duplicate charge",
			Amount:           50,
			Currency:         "USD",
			MaxAuthorized:    100,
			RequiresApproval: true,
		},
		NextStep: "A specialist will process after approval.",
		Citations: []PolicyCitation{
			{PolicyID: "POL-BILLING", Version: "2026.1", Section: "3.1"},
		},
		ApprovalState: ApprovalStatePendingApproval,
	}

	h1, err := base.CanonicalHash()
	if err != nil {
		t.Fatalf("CanonicalHash() unexpected error: %v", err)
	}
	if len(h1) != 64 {
		t.Fatalf("expected 64-char sha256 hex digest, got %d (%q)", len(h1), h1)
	}

	// Changing ApprovalState or DraftHash metadata must NOT change canonical hash.
	sameContent := base
	sameContent.ApprovalState = ApprovalStateApproved
	sameContent.DraftHash = h1
	h2, err := sameContent.CanonicalHash()
	if err != nil {
		t.Fatalf("CanonicalHash() unexpected error: %v", err)
	}
	if h1 != h2 {
		t.Fatalf("expected identical hash across approval state transition: %s != %s", h1, h2)
	}

	// Tampering with remedy amount MUST change canonical hash (anti-TOCTOU).
	tampered := base
	tampered.Remedy.Amount = 500
	h3, err := tampered.CanonicalHash()
	if err != nil {
		t.Fatalf("CanonicalHash() unexpected error: %v", err)
	}
	if h1 == h3 {
		t.Fatalf("expected hash to change when remedy amount was modified")
	}
}

func TestApprovalRecordValidate(t *testing.T) {
	valid := ApprovalRecord{
		ApprovalID:    "APR-1",
		CaseID:        "CASE-100",
		DraftHash:     "abc123",
		PolicyVersion: "2026.1",
		ApproverID:    "AGENT-7",
		ApproverRole:  RoleTrainedAgent,
		Decision:      ApprovalDecisionApproved,
		ApprovedAt:    time.Now(),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid approval record, got: %v", err)
	}

	invalidDecision := valid
	invalidDecision.Decision = "maybe"
	if err := invalidDecision.Validate(); err == nil {
		t.Fatalf("expected error for invalid decision")
	}
}
