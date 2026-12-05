package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CaseStatus represents the lifecycle state of a complaint case.
type CaseStatus string

const (
	CaseStatusOpen            CaseStatus = "open"
	CaseStatusPendingApproval CaseStatus = "pending_approval"
	CaseStatusEscalated       CaseStatus = "escalated"
	CaseStatusResolved        CaseStatus = "resolved"
)

// ApprovalState represents the human-review state of a ComplaintDraft.
type ApprovalState string

const (
	ApprovalStateDraft           ApprovalState = "draft"
	ApprovalStatePendingApproval ApprovalState = "pending_approval"
	ApprovalStateApproved        ApprovalState = "approved"
	ApprovalStateRejected        ApprovalState = "rejected"
	ApprovalStateSent            ApprovalState = "sent"
)

// ApprovalDecision represents a human reviewer's decision.
type ApprovalDecision string

const (
	ApprovalDecisionApproved ApprovalDecision = "approved"
	ApprovalDecisionRejected ApprovalDecision = "rejected"
)

// RoleTrainedAgent is the only role authorized to approve remedies, sends, and case updates.
const RoleTrainedAgent = "trained_agent"

// Standardized risk codes used across pre-draft and post-draft checks.
const (
	RiskAbusiveLanguage     = "abusive_language"
	RiskMissingFacts        = "missing_facts"
	RiskRepeatedComplaint   = "repeated_complaint"
	RiskRefundLimitExceeded = "refund_limit_exceeded"
	RiskLegalThreat         = "legal_threat"
	RiskSensitiveCase       = "sensitive_case"
	RiskSLABreach           = "sla_breach"
)

// Escalation severities.
const (
	EscalationSeverityNone      = "none"
	EscalationSeverityPriority  = "priority"
	EscalationSeverityUrgent    = "urgent"
	EscalationSeverityLegalHold = "legal_hold"
)

// Remedy types.
const (
	RemedyTypeNone        = "none"
	RemedyTypeRefund      = "refund"
	RemedyTypeCredit      = "credit"
	RemedyTypeFeeWaiver   = "fee_waiver"
	RemedyTypeApology     = "apology"
	RemedyTypeInfoRequest = "info_request"
)

// Customer identifies the complainant.
type Customer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Tier  string `json:"tier,omitempty"`
}

// HistoryEntry records a prior complaint or interaction on the case or customer account.
type HistoryEntry struct {
	ID         string    `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	Category   string    `json:"category"`
	Summary    string    `json:"summary"`
	Resolution string    `json:"resolution,omitempty"`
}

// Complaint is the canonical input contract for complaint management.
type Complaint struct {
	CaseID          string            `json:"caseID"`
	Customer        Customer          `json:"customer"`
	Category        string            `json:"category"`
	Issue           string            `json:"issue"`
	RequestedAmount float64           `json:"requestedAmount,omitempty"`
	Facts           map[string]string `json:"facts,omitempty"`
	History         []HistoryEntry    `json:"history,omitempty"`
	OpenedAt        time.Time         `json:"openedAt"`
	Status          CaseStatus        `json:"status"`
}

// Validate checks minimal structural validity of a Complaint.
func (c Complaint) Validate() error {
	if strings.TrimSpace(c.CaseID) == "" {
		return errors.New("complaint caseID is required")
	}
	if strings.TrimSpace(c.Customer.ID) == "" {
		return errors.New("complaint customer.id is required")
	}
	if strings.TrimSpace(c.Issue) == "" {
		return errors.New("complaint issue is required")
	}
	if c.RequestedAmount < 0 {
		return errors.New("complaint requestedAmount cannot be negative")
	}
	return nil
}

// PolicySection represents an individual citable clause inside a versioned Policy.
type PolicySection struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Policy defines versioned complaint handling rules, SLA limits, and compensation caps.
type Policy struct {
	ID              string                   `json:"id"`
	Version         string                   `json:"version"`
	Category        string                   `json:"category"`
	SLAHours        int                      `json:"slaHours"`
	MaxCompensation float64                  `json:"maxCompensation"`
	Currency        string                   `json:"currency"`
	RequiredFacts   []string                 `json:"requiredFacts"`
	Sections        map[string]PolicySection `json:"sections"`
}

// Validate checks structural validity of a Policy.
func (p Policy) Validate() error {
	if strings.TrimSpace(p.ID) == "" {
		return errors.New("policy id is required")
	}
	if strings.TrimSpace(p.Version) == "" {
		return errors.New("policy version is required")
	}
	if p.SLAHours <= 0 {
		return errors.New("policy slaHours must be positive")
	}
	if p.MaxCompensation < 0 {
		return errors.New("policy maxCompensation cannot be negative")
	}
	if len(p.Sections) == 0 {
		return errors.New("policy must define at least one citable section")
	}
	return nil
}

// PolicyCitation grounds a draft claim in a specific versioned policy section.
type PolicyCitation struct {
	PolicyID string `json:"policyID"`
	Version  string `json:"version"`
	Section  string `json:"section"`
	Excerpt  string `json:"excerpt,omitempty"`
}

// Remedy specifies the proposed resolution and its authorization bounds.
type Remedy struct {
	Type             string  `json:"type"`
	Description      string  `json:"description"`
	Amount           float64 `json:"amount,omitempty"`
	Currency         string  `json:"currency,omitempty"`
	MaxAuthorized    float64 `json:"maxAuthorized,omitempty"`
	RequiresApproval bool    `json:"requiresApproval"`
}

// Risk captures a deterministic compliance, legal, SLA, or tone risk.
type Risk struct {
	Code        string `json:"code"`
	Severity    string `json:"severity"`
	Description string `json:"description"`
}

// Escalation defines whether human/specialist escalation is mandatory.
type Escalation struct {
	Required    bool     `json:"required"`
	Severity    string   `json:"severity,omitempty"`
	TargetQueue string   `json:"targetQueue,omitempty"`
	Reasons     []string `json:"reasons,omitempty"`
	BlockRemedy bool     `json:"blockRemedy"`
}

// PreDraftAssessment is the deterministic output of policy checks run before drafting.
type PreDraftAssessment struct {
	CaseID               string     `json:"caseID"`
	PolicyID             string     `json:"policyID"`
	PolicyVersion        string     `json:"policyVersion"`
	MissingFacts         []string   `json:"missingFacts,omitempty"`
	MaxAuthorizedRemedy  float64    `json:"maxAuthorizedRemedy"`
	Currency             string     `json:"currency"`
	SLABreached          bool       `json:"slaBreached"`
	RepeatCount          int        `json:"repeatCount"`
	DeescalationRequired bool       `json:"deescalationRequired"`
	Risks                []Risk     `json:"risks,omitempty"`
	Escalation           Escalation `json:"escalation"`
}

// ComplaintDraft is the structured, policy-grounded output contract.
type ComplaintDraft struct {
	CaseID          string           `json:"caseID"`
	PolicyID        string           `json:"policyID"`
	PolicyVersion   string           `json:"policyVersion"`
	Acknowledgement string           `json:"acknowledgement"`
	Findings        string           `json:"findings"`
	Remedy          Remedy           `json:"remedy"`
	NextStep        string           `json:"nextStep"`
	Citations       []PolicyCitation `json:"citations"`
	Risks           []Risk           `json:"risks"`
	Escalation      Escalation       `json:"escalation"`
	ApprovalState   ApprovalState    `json:"approvalState"`
	DraftHash       string           `json:"draftHash,omitempty"`
}

// ValidateBasic checks that required textual and metadata fields are populated.
func (d ComplaintDraft) ValidateBasic() error {
	if strings.TrimSpace(d.CaseID) == "" {
		return errors.New("draft caseID is required")
	}
	if strings.TrimSpace(d.PolicyID) == "" || strings.TrimSpace(d.PolicyVersion) == "" {
		return errors.New("draft policyID and policyVersion are required")
	}
	if strings.TrimSpace(d.Acknowledgement) == "" {
		return errors.New("draft acknowledgement is required")
	}
	if strings.TrimSpace(d.Findings) == "" {
		return errors.New("draft findings are required")
	}
	if strings.TrimSpace(d.NextStep) == "" {
		return errors.New("draft nextStep is required")
	}
	if d.Remedy.Amount < 0 {
		return errors.New("draft remedy amount cannot be negative")
	}
	return nil
}

// canonicalDraftPayload excludes mutable workflow metadata (ApprovalState, DraftHash)
// so state transitions do not alter the content digest while any content edit does.
type canonicalDraftPayload struct {
	CaseID          string           `json:"caseID"`
	PolicyID        string           `json:"policyID"`
	PolicyVersion   string           `json:"policyVersion"`
	Acknowledgement string           `json:"acknowledgement"`
	Findings        string           `json:"findings"`
	Remedy          Remedy           `json:"remedy"`
	NextStep        string           `json:"nextStep"`
	Citations       []PolicyCitation `json:"citations"`
	Risks           []Risk           `json:"risks"`
	Escalation      Escalation       `json:"escalation"`
}

// CanonicalHash computes the deterministic SHA-256 hex digest of the draft content.
func (d ComplaintDraft) CanonicalHash() (string, error) {
	payload := canonicalDraftPayload{
		CaseID:          d.CaseID,
		PolicyID:        d.PolicyID,
		PolicyVersion:   d.PolicyVersion,
		Acknowledgement: d.Acknowledgement,
		Findings:        d.Findings,
		Remedy:          d.Remedy,
		NextStep:        d.NextStep,
		Citations:       d.Citations,
		Risks:           d.Risks,
		Escalation:      d.Escalation,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal canonical draft: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// ApprovalRecord binds a trained human agent's decision to an exact draft hash and policy version.
type ApprovalRecord struct {
	ApprovalID    string           `json:"approvalID"`
	CaseID        string           `json:"caseID"`
	DraftHash     string           `json:"draftHash"`
	PolicyVersion string           `json:"policyVersion"`
	ApproverID    string           `json:"approverID"`
	ApproverRole  string           `json:"approverRole"`
	Decision      ApprovalDecision `json:"decision"`
	Notes         string           `json:"notes,omitempty"`
	ApprovedAt    time.Time        `json:"approvedAt"`
}

// Validate checks that an ApprovalRecord has all required fields.
func (a ApprovalRecord) Validate() error {
	if strings.TrimSpace(a.ApprovalID) == "" {
		return errors.New("approvalID is required")
	}
	if strings.TrimSpace(a.CaseID) == "" {
		return errors.New("approval caseID is required")
	}
	if strings.TrimSpace(a.DraftHash) == "" {
		return errors.New("approval draftHash is required")
	}
	if strings.TrimSpace(a.PolicyVersion) == "" {
		return errors.New("approval policyVersion is required")
	}
	if strings.TrimSpace(a.ApproverID) == "" {
		return errors.New("approval approverID is required")
	}
	if a.Decision != ApprovalDecisionApproved && a.Decision != ApprovalDecisionRejected {
		return fmt.Errorf("invalid approval decision: %q", a.Decision)
	}
	return nil
}

// CaseUpdate represents a gated mutation to a complaint case record.
type CaseUpdate struct {
	CaseID     string     `json:"caseID"`
	NewStatus  CaseStatus `json:"newStatus"`
	Summary    string     `json:"summary"`
	ApprovalID string     `json:"approvalID"`
	DraftHash  string     `json:"draftHash"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// AuditEntry captures an immutable record of approval checks, dry-run sends, and case updates.
type AuditEntry struct {
	ID            string    `json:"id"`
	Action        string    `json:"action"`
	CaseID        string    `json:"caseID"`
	ApprovalID    string    `json:"approvalID,omitempty"`
	ApproverID    string    `json:"approverID,omitempty"`
	DraftHash     string    `json:"draftHash,omitempty"`
	PolicyVersion string    `json:"policyVersion,omitempty"`
	DryRun        bool      `json:"dryRun"`
	Payload       string    `json:"payload,omitempty"`
	Timestamp     time.Time `json:"timestamp"`
}
