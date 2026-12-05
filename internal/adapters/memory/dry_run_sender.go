package memory

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/GhandyP/51-complaint-management/internal/domain"
)

// DryRunDispatch records a single dry-run dispatch for inspection in tests and CLI verification.
type DryRunDispatch struct {
	CaseID        string
	DraftHash     string
	ApprovalID    string
	ApproverID    string
	PolicyID      string
	PolicyVersion string
	Payload       string
}

// DryRunSender formats deterministic dry-run customer response payloads in memory without external I/O.
type DryRunSender struct {
	mu         sync.RWMutex
	dispatches []DryRunDispatch
}

// NewDryRunSender initializes a new thread-safe DryRunSender.
func NewDryRunSender() *DryRunSender {
	return &DryRunSender{}
}

// DryRunSend formats a deterministic dry-run payload and records it in memory.
func (s *DryRunSender) DryRunSend(ctx context.Context, draft domain.ComplaintDraft, approval domain.ApprovalRecord) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	citations := make([]string, 0, len(draft.Citations))
	for _, c := range draft.Citations {
		citations = append(citations, fmt.Sprintf("%s@%s#%s", c.PolicyID, c.Version, c.Section))
	}

	remedySummary := draft.Remedy.Type
	if remedySummary == "" {
		remedySummary = domain.RemedyTypeNone
	}
	if draft.Remedy.Amount > 0 {
		remedySummary = fmt.Sprintf("%s %.2f %s", remedySummary, draft.Remedy.Amount, draft.Remedy.Currency)
	}

	payload := strings.Join([]string{
		"[DRY-RUN DISPATCH]",
		fmt.Sprintf("case_id=%s", draft.CaseID),
		fmt.Sprintf("policy=%s@%s", draft.PolicyID, draft.PolicyVersion),
		fmt.Sprintf("approval_id=%s", approval.ApprovalID),
		fmt.Sprintf("approver=%s (%s)", approval.ApproverID, approval.ApproverRole),
		fmt.Sprintf("draft_hash=%s", approval.DraftHash),
		fmt.Sprintf("remedy=%s", remedySummary),
		fmt.Sprintf("citations=%s", strings.Join(citations, ",")),
		fmt.Sprintf("acknowledgement=%s", draft.Acknowledgement),
		fmt.Sprintf("findings=%s", draft.Findings),
		fmt.Sprintf("next_step=%s", draft.NextStep),
	}, "\n")

	s.mu.Lock()
	s.dispatches = append(s.dispatches, DryRunDispatch{
		CaseID:        draft.CaseID,
		DraftHash:     approval.DraftHash,
		ApprovalID:    approval.ApprovalID,
		ApproverID:    approval.ApproverID,
		PolicyID:      draft.PolicyID,
		PolicyVersion: draft.PolicyVersion,
		Payload:       payload,
	})
	s.mu.Unlock()

	return payload, nil
}

// Dispatches returns a copy of all dry-run dispatches recorded so far.
func (s *DryRunSender) Dispatches() []DryRunDispatch {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]DryRunDispatch, len(s.dispatches))
	copy(out, s.dispatches)
	return out
}
