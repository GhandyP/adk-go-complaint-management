package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/GhandyP/51-complaint-management/internal/domain"
)

// ErrCaseNotFound is returned when a requested complaint case does not exist.
var ErrCaseNotFound = errors.New("case not found")

// CaseStore is a thread-safe in-memory store for complaint cases.
type CaseStore struct {
	mu    sync.RWMutex
	cases map[string]domain.Complaint
	order []string
}

// NewCaseStore constructs a CaseStore preloaded with deep copies of the given complaints.
func NewCaseStore(complaints []domain.Complaint) *CaseStore {
	s := &CaseStore{
		cases: make(map[string]domain.Complaint, len(complaints)),
		order: make([]string, 0, len(complaints)),
	}
	for _, c := range complaints {
		if _, exists := s.cases[c.CaseID]; !exists {
			s.order = append(s.order, c.CaseID)
		}
		s.cases[c.CaseID] = cloneComplaint(c)
	}
	return s
}

// LoadCaseStoreFromFile loads and validates complaint fixtures from a JSON file.
func LoadCaseStoreFromFile(path string) (*CaseStore, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read complaints file %s: %w", path, err)
	}
	var complaints []domain.Complaint
	if err := json.Unmarshal(raw, &complaints); err != nil {
		return nil, fmt.Errorf("unmarshal complaints file %s: %w", path, err)
	}
	seen := make(map[string]struct{}, len(complaints))
	for i, c := range complaints {
		if err := c.Validate(); err != nil {
			return nil, fmt.Errorf("invalid complaint at index %d (%s): %w", i, c.CaseID, err)
		}
		if _, dup := seen[c.CaseID]; dup {
			return nil, fmt.Errorf("duplicate complaint caseID %q", c.CaseID)
		}
		seen[c.CaseID] = struct{}{}
	}
	return NewCaseStore(complaints), nil
}

// GetCase returns a deep copy of the complaint matching caseID.
func (s *CaseStore) GetCase(ctx context.Context, caseID string) (domain.Complaint, error) {
	if err := ctx.Err(); err != nil {
		return domain.Complaint{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	c, ok := s.cases[strings.TrimSpace(caseID)]
	if !ok {
		return domain.Complaint{}, fmt.Errorf("%w: %s", ErrCaseNotFound, caseID)
	}
	return cloneComplaint(c), nil
}

// ListCases returns deep copies of all stored complaints in deterministic insertion order.
func (s *CaseStore) ListCases(ctx context.Context) ([]domain.Complaint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]domain.Complaint, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, cloneComplaint(s.cases[id]))
	}
	return out, nil
}

// UpdateCase applies an approval-gated status and history update to an existing case.
func (s *CaseStore) UpdateCase(ctx context.Context, update domain.CaseUpdate) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	caseID := strings.TrimSpace(update.CaseID)
	if caseID == "" {
		return errors.New("case update caseID is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.cases[caseID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrCaseNotFound, caseID)
	}
	if update.NewStatus != "" {
		existing.Status = update.NewStatus
	}
	existing.History = append(existing.History, domain.HistoryEntry{
		ID:         update.ApprovalID,
		Timestamp:  update.UpdatedAt,
		Category:   existing.Category,
		Summary:    update.Summary,
		Resolution: string(update.NewStatus),
	})
	s.cases[caseID] = existing
	return nil
}

func cloneComplaint(c domain.Complaint) domain.Complaint {
	cloned := c
	if c.Facts != nil {
		cloned.Facts = make(map[string]string, len(c.Facts))
		for k, v := range c.Facts {
			cloned.Facts[k] = v
		}
	}
	if c.History != nil {
		cloned.History = make([]domain.HistoryEntry, len(c.History))
		copy(cloned.History, c.History)
	}
	return cloned
}
