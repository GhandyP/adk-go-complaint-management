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

// ErrPolicyNotFound is returned when a requested policy cannot be found.
var ErrPolicyNotFound = errors.New("policy not found")

// PolicyStore is a thread-safe in-memory store for versioned policies.
type PolicyStore struct {
	mu          sync.RWMutex
	byCategory  map[string]domain.Policy
	byIDVersion map[string]domain.Policy
}

// NewPolicyStore constructs a PolicyStore preloaded with deep copies of the given policies.
func NewPolicyStore(policies []domain.Policy) *PolicyStore {
	s := &PolicyStore{
		byCategory:  make(map[string]domain.Policy, len(policies)),
		byIDVersion: make(map[string]domain.Policy, len(policies)),
	}
	for _, p := range policies {
		cp := clonePolicy(p)
		cat := normalizeKey(cp.Category)
		if cat != "" {
			s.byCategory[cat] = cp
		}
		s.byIDVersion[policyVersionKey(cp.ID, cp.Version)] = cp
	}
	return s
}

// LoadPolicyStoreFromFile loads and validates versioned policy fixtures from a JSON file.
func LoadPolicyStoreFromFile(path string) (*PolicyStore, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read policies file %s: %w", path, err)
	}
	var policies []domain.Policy
	if err := json.Unmarshal(raw, &policies); err != nil {
		return nil, fmt.Errorf("unmarshal policies file %s: %w", path, err)
	}
	for i, p := range policies {
		if err := p.Validate(); err != nil {
			return nil, fmt.Errorf("invalid policy at index %d (%s): %w", i, p.ID, err)
		}
	}
	return NewPolicyStore(policies), nil
}

// GetPolicy returns a deep copy of the active policy for the given category.
func (s *PolicyStore) GetPolicy(ctx context.Context, category string) (domain.Policy, error) {
	if err := ctx.Err(); err != nil {
		return domain.Policy{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	p, ok := s.byCategory[normalizeKey(category)]
	if !ok {
		return domain.Policy{}, fmt.Errorf("%w: category %s", ErrPolicyNotFound, category)
	}
	return clonePolicy(p), nil
}

// GetPolicyByID returns a deep copy of the policy matching the exact policyID and version.
func (s *PolicyStore) GetPolicyByID(ctx context.Context, policyID, version string) (domain.Policy, error) {
	if err := ctx.Err(); err != nil {
		return domain.Policy{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	p, ok := s.byIDVersion[policyVersionKey(policyID, version)]
	if !ok {
		return domain.Policy{}, fmt.Errorf("%w: %s@%s", ErrPolicyNotFound, policyID, version)
	}
	return clonePolicy(p), nil
}

func policyVersionKey(policyID, version string) string {
	return strings.TrimSpace(policyID) + "@" + strings.TrimSpace(version)
}

func normalizeKey(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func clonePolicy(p domain.Policy) domain.Policy {
	cloned := p
	if p.RequiredFacts != nil {
		cloned.RequiredFacts = make([]string, len(p.RequiredFacts))
		copy(cloned.RequiredFacts, p.RequiredFacts)
	}
	if p.Sections != nil {
		cloned.Sections = make(map[string]domain.PolicySection, len(p.Sections))
		for k, v := range p.Sections {
			cloned.Sections[k] = v
		}
	}
	return cloned
}
