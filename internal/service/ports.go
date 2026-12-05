package service

import (
	"context"
	"time"

	"github.com/GhandyP/51-complaint-management/internal/domain"
)

// CaseStore provides read-only case retrieval and approval-gated case updates.
type CaseStore interface {
	GetCase(ctx context.Context, caseID string) (domain.Complaint, error)
	ListCases(ctx context.Context) ([]domain.Complaint, error)
	UpdateCase(ctx context.Context, update domain.CaseUpdate) error
}

// PolicyStore provides read-only versioned policy retrieval.
type PolicyStore interface {
	GetPolicy(ctx context.Context, category string) (domain.Policy, error)
	GetPolicyByID(ctx context.Context, policyID, version string) (domain.Policy, error)
}

// ApprovalStore persists drafts, human approvals, and immutable audit entries.
type ApprovalStore interface {
	SaveDraft(ctx context.Context, draft domain.ComplaintDraft) error
	GetDraft(ctx context.Context, caseID string) (domain.ComplaintDraft, error)
	SaveApproval(ctx context.Context, record domain.ApprovalRecord) error
	GetLatestApproval(ctx context.Context, caseID, draftHash string) (domain.ApprovalRecord, error)
	MarkDraftSent(ctx context.Context, caseID, draftHash string) (bool, error)
	RecordAudit(ctx context.Context, entry domain.AuditEntry) error
	ListAudit(ctx context.Context, caseID string) ([]domain.AuditEntry, error)
}

// ResponseSender executes dry-run (or gated production) customer response dispatches.
type ResponseSender interface {
	DryRunSend(ctx context.Context, draft domain.ComplaintDraft, approval domain.ApprovalRecord) (string, error)
}

// PolicyEvaluator runs deterministic pre-draft guardrails before any LLM call.
type PolicyEvaluator interface {
	Evaluate(complaint domain.Complaint, policy domain.Policy, now time.Time) domain.PreDraftAssessment
}

// DraftValidator runs deterministic post-draft policy, citation, and remedy checks.
type DraftValidator interface {
	ValidateDraft(draft domain.ComplaintDraft, policy domain.Policy, assessment domain.PreDraftAssessment) error
}

// DraftGenerator produces a structured ComplaintDraft (implemented by ADK Go v2.2.0 or deterministic test stubs).
type DraftGenerator interface {
	GenerateDraft(ctx context.Context, complaint domain.Complaint, policy domain.Policy, assessment domain.PreDraftAssessment) (domain.ComplaintDraft, error)
}
