package service

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/GhandyP/51-complaint-management/internal/domain"
)

var (
	// ErrApprovalRequired indicates no valid approval record exists for the draft.
	ErrApprovalRequired = errors.New("trained agent approval is required")
	// ErrUnauthorizedApprover indicates the approver does not hold the trained_agent role.
	ErrUnauthorizedApprover = errors.New("approver role is not authorized")
	// ErrApprovalRejected indicates the draft was explicitly rejected by a human reviewer.
	ErrApprovalRejected = errors.New("draft approval was rejected")
	// ErrDraftTampered indicates the draft content no longer matches its recorded or approved hash.
	ErrDraftTampered = errors.New("draft content hash mismatch")
	// ErrAlreadySent indicates the approved draft was already dispatched.
	ErrAlreadySent = errors.New("approved draft has already been sent")
	// ErrPolicyMismatch indicates the approval policy version does not match the draft policy version.
	ErrPolicyMismatch = errors.New("approval policy version does not match draft")
)

// ComplaintService orchestrates deterministic policy checks, structured drafting,
// human trained-agent approval recording, and approval-gated dry-run execution.
type ComplaintService struct {
	cases     CaseStore
	policies  PolicyStore
	approvals ApprovalStore
	sender    ResponseSender
	evaluator PolicyEvaluator
	validator DraftValidator
	generator DraftGenerator
	now       func() time.Time
	auditSeq  atomic.Uint64
}

// NewComplaintService constructs a ComplaintService with all required ports.
// If now is nil, time.Now is used.
func NewComplaintService(
	cases CaseStore,
	policies PolicyStore,
	approvals ApprovalStore,
	sender ResponseSender,
	evaluator PolicyEvaluator,
	validator DraftValidator,
	generator DraftGenerator,
	now func() time.Time,
) *ComplaintService {
	if now == nil {
		now = time.Now
	}
	return &ComplaintService{
		cases:     cases,
		policies:  policies,
		approvals: approvals,
		sender:    sender,
		evaluator: evaluator,
		validator: validator,
		generator: generator,
		now:       now,
	}
}

func (s *ComplaintService) nextAuditID() string {
	return fmt.Sprintf("audit-%d", s.auditSeq.Add(1))
}

// DraftResponse loads a complaint and its versioned policy, runs pre-draft guardrails,
// generates a structured draft, validates it against post-draft policy rules, persists it
// in pending_approval state, and records a dry-run audit entry.
func (s *ComplaintService) DraftResponse(ctx context.Context, caseID string) (domain.ComplaintDraft, domain.PreDraftAssessment, error) {
	complaint, err := s.cases.GetCase(ctx, caseID)
	if err != nil {
		return domain.ComplaintDraft{}, domain.PreDraftAssessment{}, fmt.Errorf("get case %q: %w", caseID, err)
	}
	if err := complaint.Validate(); err != nil {
		return domain.ComplaintDraft{}, domain.PreDraftAssessment{}, fmt.Errorf("validate complaint %q: %w", caseID, err)
	}

	policy, err := s.policies.GetPolicy(ctx, complaint.Category)
	if err != nil {
		return domain.ComplaintDraft{}, domain.PreDraftAssessment{}, fmt.Errorf("get policy for category %q: %w", complaint.Category, err)
	}
	if err := policy.Validate(); err != nil {
		return domain.ComplaintDraft{}, domain.PreDraftAssessment{}, fmt.Errorf("validate policy %q: %w", policy.ID, err)
	}

	assessment := s.evaluator.Evaluate(complaint, policy, s.now())

	draft, err := s.generator.GenerateDraft(ctx, complaint, policy, assessment)
	if err != nil {
		return domain.ComplaintDraft{}, assessment, fmt.Errorf("generate draft for %q: %w", caseID, err)
	}

	if err := s.validator.ValidateDraft(draft, policy, assessment); err != nil {
		return domain.ComplaintDraft{}, assessment, fmt.Errorf("validate draft for %q: %w", caseID, err)
	}

	hash, err := draft.CanonicalHash()
	if err != nil {
		return domain.ComplaintDraft{}, assessment, fmt.Errorf("hash draft for %q: %w", caseID, err)
	}

	draft.DraftHash = hash
	draft.ApprovalState = domain.ApprovalStatePendingApproval

	if err := s.approvals.SaveDraft(ctx, draft); err != nil {
		return domain.ComplaintDraft{}, assessment, fmt.Errorf("save draft for %q: %w", caseID, err)
	}

	auditErr := s.approvals.RecordAudit(ctx, domain.AuditEntry{
		ID:            s.nextAuditID(),
		Action:        "draft_created",
		CaseID:        draft.CaseID,
		DraftHash:     draft.DraftHash,
		PolicyVersion: draft.PolicyVersion,
		DryRun:        true,
		Timestamp:     s.now(),
	})
	if auditErr != nil {
		return domain.ComplaintDraft{}, assessment, fmt.Errorf("record draft_created audit for %q: %w", caseID, auditErr)
	}

	return draft, assessment, nil
}

// RecordApproval validates and persists a trained agent's approval or rejection bound
// to the exact canonical hash and policy version of the stored draft.
func (s *ComplaintService) RecordApproval(ctx context.Context, record domain.ApprovalRecord) error {
	if err := record.Validate(); err != nil {
		return fmt.Errorf("validate approval record: %w", err)
	}

	if record.ApproverRole != domain.RoleTrainedAgent {
		denyErr := fmt.Errorf("%w: got role %q, require %q", ErrUnauthorizedApprover, record.ApproverRole, domain.RoleTrainedAgent)
		auditErr := s.approvals.RecordAudit(ctx, domain.AuditEntry{
			ID:            s.nextAuditID(),
			Action:        "approval_denied",
			CaseID:        record.CaseID,
			ApprovalID:    record.ApprovalID,
			ApproverID:    record.ApproverID,
			DraftHash:     record.DraftHash,
			PolicyVersion: record.PolicyVersion,
			DryRun:        true,
			Payload:       denyErr.Error(),
			Timestamp:     s.now(),
		})
		if auditErr != nil {
			return errors.Join(denyErr, fmt.Errorf("record approval_denied audit: %w", auditErr))
		}
		return denyErr
	}

	draft, err := s.approvals.GetDraft(ctx, record.CaseID)
	if err != nil {
		return fmt.Errorf("get draft for %q: %w", record.CaseID, err)
	}

	expectedHash, err := draft.CanonicalHash()
	if err != nil {
		return fmt.Errorf("compute canonical hash for %q: %w", record.CaseID, err)
	}

	if record.DraftHash != expectedHash || (draft.DraftHash != "" && draft.DraftHash != expectedHash) {
		denyErr := fmt.Errorf("%w: approval hash %q does not match draft hash %q", ErrDraftTampered, record.DraftHash, expectedHash)
		auditErr := s.approvals.RecordAudit(ctx, domain.AuditEntry{
			ID:            s.nextAuditID(),
			Action:        "approval_denied",
			CaseID:        record.CaseID,
			ApprovalID:    record.ApprovalID,
			ApproverID:    record.ApproverID,
			DraftHash:     record.DraftHash,
			PolicyVersion: record.PolicyVersion,
			DryRun:        true,
			Payload:       denyErr.Error(),
			Timestamp:     s.now(),
		})
		if auditErr != nil {
			return errors.Join(denyErr, fmt.Errorf("record approval_denied audit: %w", auditErr))
		}
		return denyErr
	}

	if record.PolicyVersion != draft.PolicyVersion {
		denyErr := fmt.Errorf("%w: approval policy %q does not match draft policy %q", ErrPolicyMismatch, record.PolicyVersion, draft.PolicyVersion)
		auditErr := s.approvals.RecordAudit(ctx, domain.AuditEntry{
			ID:            s.nextAuditID(),
			Action:        "approval_denied",
			CaseID:        record.CaseID,
			ApprovalID:    record.ApprovalID,
			ApproverID:    record.ApproverID,
			DraftHash:     record.DraftHash,
			PolicyVersion: record.PolicyVersion,
			DryRun:        true,
			Payload:       denyErr.Error(),
			Timestamp:     s.now(),
		})
		if auditErr != nil {
			return errors.Join(denyErr, fmt.Errorf("record approval_denied audit: %w", auditErr))
		}
		return denyErr
	}

	if record.ApprovedAt.IsZero() {
		record.ApprovedAt = s.now()
	}

	if err := s.approvals.SaveApproval(ctx, record); err != nil {
		return fmt.Errorf("save approval %q: %w", record.ApprovalID, err)
	}

	if record.Decision == domain.ApprovalDecisionApproved {
		draft.ApprovalState = domain.ApprovalStateApproved
	} else {
		draft.ApprovalState = domain.ApprovalStateRejected
	}

	if err := s.approvals.SaveDraft(ctx, draft); err != nil {
		return fmt.Errorf("save draft state for %q: %w", record.CaseID, err)
	}

	if err := s.approvals.RecordAudit(ctx, domain.AuditEntry{
		ID:            s.nextAuditID(),
		Action:        "approval_recorded",
		CaseID:        record.CaseID,
		ApprovalID:    record.ApprovalID,
		ApproverID:    record.ApproverID,
		DraftHash:     record.DraftHash,
		PolicyVersion: record.PolicyVersion,
		DryRun:        true,
		Payload:       string(record.Decision),
		Timestamp:     s.now(),
	}); err != nil {
		return fmt.Errorf("record approval_recorded audit: %w", err)
	}

	return nil
}

// ExecuteApprovedAction enforces the trained-agent approval gate, anti-TOCTOU hash check,
// policy version check, and idempotency before executing a dry-run send and case update.
func (s *ComplaintService) ExecuteApprovedAction(
	ctx context.Context,
	caseID string,
	newStatus domain.CaseStatus,
	summary string,
) (string, error) {
	draft, err := s.approvals.GetDraft(ctx, caseID)
	if err != nil {
		return "", fmt.Errorf("get draft for %q: %w", caseID, err)
	}

	currentHash, err := draft.CanonicalHash()
	if err != nil {
		return "", fmt.Errorf("compute canonical hash for %q: %w", caseID, err)
	}

	if draft.DraftHash != "" && draft.DraftHash != currentHash {
		return "", fmt.Errorf("%w: stored hash %q does not match computed hash %q", ErrDraftTampered, draft.DraftHash, currentHash)
	}

	approval, err := s.approvals.GetLatestApproval(ctx, caseID, currentHash)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrApprovalRequired, err)
	}
	if approval.ApprovalID == "" {
		return "", ErrApprovalRequired
	}

	if approval.ApproverRole != domain.RoleTrainedAgent {
		return "", fmt.Errorf("%w: got role %q, require %q", ErrUnauthorizedApprover, approval.ApproverRole, domain.RoleTrainedAgent)
	}

	if approval.Decision != domain.ApprovalDecisionApproved {
		return "", fmt.Errorf("%w: decision is %q", ErrApprovalRejected, approval.Decision)
	}

	if approval.PolicyVersion != draft.PolicyVersion {
		return "", fmt.Errorf("%w: approval policy %q does not match draft policy %q", ErrPolicyMismatch, approval.PolicyVersion, draft.PolicyVersion)
	}

	if approval.DraftHash != currentHash {
		return "", fmt.Errorf("%w: approval hash %q does not match computed hash %q", ErrDraftTampered, approval.DraftHash, currentHash)
	}

	firstSend, err := s.approvals.MarkDraftSent(ctx, caseID, currentHash)
	if err != nil {
		return "", fmt.Errorf("mark draft sent for %q: %w", caseID, err)
	}
	if !firstSend {
		return "", ErrAlreadySent
	}

	payload, err := s.sender.DryRunSend(ctx, draft, approval)
	if err != nil {
		return "", fmt.Errorf("dry-run send for %q: %w", caseID, err)
	}

	if err := s.approvals.RecordAudit(ctx, domain.AuditEntry{
		ID:            s.nextAuditID(),
		Action:        "dry_run_send",
		CaseID:        caseID,
		ApprovalID:    approval.ApprovalID,
		ApproverID:    approval.ApproverID,
		DraftHash:     currentHash,
		PolicyVersion: draft.PolicyVersion,
		DryRun:        true,
		Payload:       payload,
		Timestamp:     s.now(),
	}); err != nil {
		return "", fmt.Errorf("record dry_run_send audit for %q: %w", caseID, err)
	}

	if err := s.cases.UpdateCase(ctx, domain.CaseUpdate{
		CaseID:     caseID,
		NewStatus:  newStatus,
		Summary:    summary,
		ApprovalID: approval.ApprovalID,
		DraftHash:  currentHash,
		UpdatedAt:  s.now(),
	}); err != nil {
		return "", fmt.Errorf("update case %q: %w", caseID, err)
	}

	draft.ApprovalState = domain.ApprovalStateSent
	if err := s.approvals.SaveDraft(ctx, draft); err != nil {
		return "", fmt.Errorf("save sent draft state for %q: %w", caseID, err)
	}

	if err := s.approvals.RecordAudit(ctx, domain.AuditEntry{
		ID:            s.nextAuditID(),
		Action:        "case_update",
		CaseID:        caseID,
		ApprovalID:    approval.ApprovalID,
		ApproverID:    approval.ApproverID,
		DraftHash:     currentHash,
		PolicyVersion: draft.PolicyVersion,
		DryRun:        true,
		Payload:       fmt.Sprintf("status=%s summary=%s", newStatus, summary),
		Timestamp:     s.now(),
	}); err != nil {
		return "", fmt.Errorf("record case_update audit for %q: %w", caseID, err)
	}

	return payload, nil
}
