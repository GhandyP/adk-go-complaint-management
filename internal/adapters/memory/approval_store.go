package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/GhandyP/51-complaint-management/internal/domain"
)

var (
	// ErrDraftNotFound is returned when no draft exists for the given caseID.
	ErrDraftNotFound = errors.New("draft not found")
	// ErrApprovalNotFound is returned when no approval record exists for a caseID and draftHash.
	ErrApprovalNotFound = errors.New("approval not found")
)

// ApprovalStore is a thread-safe in-memory store for drafts, approvals, idempotency sent markers, and audit logs.
type ApprovalStore struct {
	mu        sync.RWMutex
	drafts    map[string]domain.ComplaintDraft
	approvals map[string][]domain.ApprovalRecord
	sent      map[string]struct{}
	audits    map[string][]domain.AuditEntry
}

// NewApprovalStore initializes an empty thread-safe ApprovalStore.
func NewApprovalStore() *ApprovalStore {
	return &ApprovalStore{
		drafts:    make(map[string]domain.ComplaintDraft),
		approvals: make(map[string][]domain.ApprovalRecord),
		sent:      make(map[string]struct{}),
		audits:    make(map[string][]domain.AuditEntry),
	}
}

// SaveDraft stores a deep copy of the draft keyed by CaseID.
func (s *ApprovalStore) SaveDraft(ctx context.Context, draft domain.ComplaintDraft) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	caseID := strings.TrimSpace(draft.CaseID)
	if caseID == "" {
		return errors.New("draft caseID is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.drafts[caseID] = cloneDraft(draft)
	return nil
}

// GetDraft returns a deep copy of the latest saved draft for caseID.
func (s *ApprovalStore) GetDraft(ctx context.Context, caseID string) (domain.ComplaintDraft, error) {
	if err := ctx.Err(); err != nil {
		return domain.ComplaintDraft{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	draft, ok := s.drafts[strings.TrimSpace(caseID)]
	if !ok {
		return domain.ComplaintDraft{}, fmt.Errorf("%w: %s", ErrDraftNotFound, caseID)
	}
	return cloneDraft(draft), nil
}

// SaveApproval validates and appends an ApprovalRecord bound to CaseID and DraftHash.
func (s *ApprovalStore) SaveApproval(ctx context.Context, record domain.ApprovalRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := record.Validate(); err != nil {
		return fmt.Errorf("invalid approval record: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	k := draftKey(record.CaseID, record.DraftHash)
	s.approvals[k] = append(s.approvals[k], record)
	return nil
}

// GetLatestApproval returns the most recently recorded ApprovalRecord for the given caseID and draftHash.
func (s *ApprovalStore) GetLatestApproval(ctx context.Context, caseID, draftHash string) (domain.ApprovalRecord, error) {
	if err := ctx.Err(); err != nil {
		return domain.ApprovalRecord{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	records := s.approvals[draftKey(caseID, draftHash)]
	if len(records) == 0 {
		return domain.ApprovalRecord{}, fmt.Errorf("%w: %s/%s", ErrApprovalNotFound, caseID, draftHash)
	}
	return records[len(records)-1], nil
}

// MarkDraftSent atomically records a draft as sent.
// It returns (true, nil) on the first call for (caseID, draftHash) and (false, nil) if already sent.
func (s *ApprovalStore) MarkDraftSent(ctx context.Context, caseID, draftHash string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	caseID = strings.TrimSpace(caseID)
	draftHash = strings.TrimSpace(draftHash)
	if caseID == "" || draftHash == "" {
		return false, errors.New("caseID and draftHash are required to mark draft sent")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	k := draftKey(caseID, draftHash)
	if _, alreadySent := s.sent[k]; alreadySent {
		return false, nil
	}
	s.sent[k] = struct{}{}
	if draft, ok := s.drafts[caseID]; ok && draft.DraftHash == draftHash {
		draft.ApprovalState = domain.ApprovalStateSent
		s.drafts[caseID] = draft
	}
	return true, nil
}

// RecordAudit appends an immutable audit entry for entry.CaseID.
func (s *ApprovalStore) RecordAudit(ctx context.Context, entry domain.AuditEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	caseID := strings.TrimSpace(entry.CaseID)
	if caseID == "" {
		return errors.New("audit entry caseID is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.audits[caseID] = append(s.audits[caseID], entry)
	return nil
}

// ListAudit returns a copy of all audit entries recorded for caseID.
func (s *ApprovalStore) ListAudit(ctx context.Context, caseID string) ([]domain.AuditEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := s.audits[strings.TrimSpace(caseID)]
	out := make([]domain.AuditEntry, len(entries))
	copy(out, entries)
	return out, nil
}

func draftKey(caseID, draftHash string) string {
	return strings.TrimSpace(caseID) + ":" + strings.TrimSpace(draftHash)
}

func cloneDraft(d domain.ComplaintDraft) domain.ComplaintDraft {
	cloned := d
	if d.Citations != nil {
		cloned.Citations = make([]domain.PolicyCitation, len(d.Citations))
		copy(cloned.Citations, d.Citations)
	}
	if d.Risks != nil {
		cloned.Risks = make([]domain.Risk, len(d.Risks))
		copy(cloned.Risks, d.Risks)
	}
	if d.Escalation.Reasons != nil {
		cloned.Escalation.Reasons = make([]string, len(d.Escalation.Reasons))
		copy(cloned.Escalation.Reasons, d.Escalation.Reasons)
	}
	return cloned
}
