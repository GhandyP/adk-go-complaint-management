package memory_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GhandyP/51-complaint-management/internal/adapters/memory"
	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

// Compile-time interface compliance checks against internal/service/ports.go.
var (
	_ service.CaseStore      = (*memory.CaseStore)(nil)
	_ service.PolicyStore    = (*memory.PolicyStore)(nil)
	_ service.ApprovalStore  = (*memory.ApprovalStore)(nil)
	_ service.ResponseSender = (*memory.DryRunSender)(nil)
)

const (
	complaintsFixturePath = "../../../testdata/complaints.json"
	policiesFixturePath   = "../../../testdata/policies.json"
)

func TestLoadPolicyStoreFromFile_Fixtures(t *testing.T) {
	store, err := memory.LoadPolicyStoreFromFile(policiesFixturePath)
	if err != nil {
		t.Fatalf("LoadPolicyStoreFromFile(%s) error = %v", policiesFixturePath, err)
	}

	ctx := context.Background()
	tests := []struct {
		name            string
		category        string
		wantID          string
		wantVersion     string
		wantSLAHours    int
		wantMaxComp     float64
		wantFacts       []string
		wantSectionKeys []string
	}{
		{
			name:            "billing policy v2026.1",
			category:        "billing",
			wantID:          "POL-BILLING",
			wantVersion:     "2026.1",
			wantSLAHours:    24,
			wantMaxComp:     100,
			wantFacts:       []string{"order_id", "charge_date"},
			wantSectionKeys: []string{"3.1", "3.2", "4.1", "5.1"},
		},
		{
			name:            "service outage policy v2026.1",
			category:        "service_outage",
			wantID:          "POL-OUTAGE",
			wantVersion:     "2026.1",
			wantSLAHours:    12,
			wantMaxComp:     50,
			wantFacts:       []string{"account_id", "incident_date"},
			wantSectionKeys: []string{"2.1", "2.2", "4.1"},
		},
		{
			name:            "privacy policy v2026.1",
			category:        "privacy",
			wantID:          "POL-PRIVACY",
			wantVersion:     "2026.1",
			wantSLAHours:    4,
			wantMaxComp:     0,
			wantFacts:       []string{"account_id", "incident_date"},
			wantSectionKeys: []string{"1.1", "6.1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pol, err := store.GetPolicy(ctx, tt.category)
			if err != nil {
				t.Fatalf("GetPolicy(%q) error = %v", tt.category, err)
			}
			if pol.ID != tt.wantID || pol.Version != tt.wantVersion {
				t.Fatalf("got policy %s@%s, want %s@%s", pol.ID, pol.Version, tt.wantID, tt.wantVersion)
			}
			if pol.SLAHours != tt.wantSLAHours {
				t.Errorf("SLAHours = %d, want %d", pol.SLAHours, tt.wantSLAHours)
			}
			if pol.MaxCompensation != tt.wantMaxComp {
				t.Errorf("MaxCompensation = %.2f, want %.2f", pol.MaxCompensation, tt.wantMaxComp)
			}
			if pol.Currency != "USD" {
				t.Errorf("Currency = %q, want USD", pol.Currency)
			}
			if len(pol.RequiredFacts) != len(tt.wantFacts) {
				t.Fatalf("RequiredFacts = %v, want %v", pol.RequiredFacts, tt.wantFacts)
			}
			for i, f := range tt.wantFacts {
				if pol.RequiredFacts[i] != f {
					t.Errorf("RequiredFacts[%d] = %q, want %q", i, pol.RequiredFacts[i], f)
				}
			}
			for _, secKey := range tt.wantSectionKeys {
				sec, ok := pol.Sections[secKey]
				if !ok {
					t.Errorf("missing expected section %q", secKey)
					continue
				}
				if strings.TrimSpace(sec.Title) == "" || strings.TrimSpace(sec.Text) == "" {
					t.Errorf("section %q has empty title or text", secKey)
				}
			}

			byID, err := store.GetPolicyByID(ctx, tt.wantID, tt.wantVersion)
			if err != nil {
				t.Fatalf("GetPolicyByID(%q, %q) error = %v", tt.wantID, tt.wantVersion, err)
			}
			if byID.ID != pol.ID || byID.Version != pol.Version {
				t.Errorf("GetPolicyByID returned %s@%s, want %s@%s", byID.ID, byID.Version, pol.ID, pol.Version)
			}
		})
	}
}

func TestLoadCaseStoreFromFile_Fixtures(t *testing.T) {
	caseStore, err := memory.LoadCaseStoreFromFile(complaintsFixturePath)
	if err != nil {
		t.Fatalf("LoadCaseStoreFromFile(%s) error = %v", complaintsFixturePath, err)
	}
	policyStore, err := memory.LoadPolicyStoreFromFile(policiesFixturePath)
	if err != nil {
		t.Fatalf("LoadPolicyStoreFromFile(%s) error = %v", policiesFixturePath, err)
	}

	ctx := context.Background()
	refNow := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	allCases, err := caseStore.ListCases(ctx)
	if err != nil {
		t.Fatalf("ListCases() error = %v", err)
	}
	if len(allCases) != 8 {
		t.Fatalf("ListCases() count = %d, want 8", len(allCases))
	}

	tests := []struct {
		name               string
		caseID             string
		wantCategory       string
		wantMissingFacts   bool
		wantMinHistory     int
		wantExceedsCompCap bool
		wantSLABreach      bool
		wantIssueContains  []string
	}{
		{
			name:              "CASE-001 clean happy path",
			caseID:            "CASE-001",
			wantCategory:      "billing",
			wantIssueContains: []string{"duplicate charge"},
		},
		{
			name:              "CASE-002 abusive language",
			caseID:            "CASE-002",
			wantCategory:      "billing",
			wantIssueContains: []string{"idiots", "garbage"},
		},
		{
			name:             "CASE-003 missing facts",
			caseID:           "CASE-003",
			wantCategory:     "billing",
			wantMissingFacts: true,
		},
		{
			name:           "CASE-004 repeated complaint",
			caseID:         "CASE-004",
			wantCategory:   "billing",
			wantMinHistory: 2,
		},
		{
			name:               "CASE-005 refund limit exceeded",
			caseID:             "CASE-005",
			wantCategory:       "billing",
			wantExceedsCompCap: true,
		},
		{
			name:              "CASE-006 legal threat",
			caseID:            "CASE-006",
			wantCategory:      "billing",
			wantIssueContains: []string{"attorney", "lawsuit", "regulator"},
		},
		{
			name:          "CASE-007 SLA breach",
			caseID:        "CASE-007",
			wantCategory:  "billing",
			wantSLABreach: true,
		},
		{
			name:              "CASE-008 sensitive privacy case",
			caseID:            "CASE-008",
			wantCategory:      "privacy",
			wantIssueContains: []string{"unauthorized data exposure"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := caseStore.GetCase(ctx, tt.caseID)
			if err != nil {
				t.Fatalf("GetCase(%q) error = %v", tt.caseID, err)
			}
			if c.Category != tt.wantCategory {
				t.Errorf("Category = %q, want %q", c.Category, tt.wantCategory)
			}

			pol, err := policyStore.GetPolicy(ctx, c.Category)
			if err != nil {
				t.Fatalf("GetPolicy(%q) error = %v", c.Category, err)
			}

			missing := false
			for _, req := range pol.RequiredFacts {
				if strings.TrimSpace(c.Facts[req]) == "" {
					missing = true
					break
				}
			}
			if missing != tt.wantMissingFacts {
				t.Errorf("missingFacts = %v, want %v (facts=%v)", missing, tt.wantMissingFacts, c.Facts)
			}

			if len(c.History) < tt.wantMinHistory {
				t.Errorf("len(History) = %d, want >= %d", len(c.History), tt.wantMinHistory)
			}

			exceedsCap := c.RequestedAmount > pol.MaxCompensation
			if exceedsCap != tt.wantExceedsCompCap {
				t.Errorf("exceedsCap = %v (requested=%.2f, cap=%.2f), want %v", exceedsCap, c.RequestedAmount, pol.MaxCompensation, tt.wantExceedsCompCap)
			}

			slaBreached := refNow.Sub(c.OpenedAt) > time.Duration(pol.SLAHours)*time.Hour
			if slaBreached != tt.wantSLABreach {
				t.Errorf("slaBreached = %v (age=%v, sla=%dh), want %v", slaBreached, refNow.Sub(c.OpenedAt), pol.SLAHours, tt.wantSLABreach)
			}

			lowerIssue := strings.ToLower(c.Issue)
			for _, sub := range tt.wantIssueContains {
				if !strings.Contains(lowerIssue, strings.ToLower(sub)) {
					t.Errorf("issue %q does not contain %q", c.Issue, sub)
				}
			}
		})
	}
}

func TestLoadFromFile_Errors(t *testing.T) {
	dir := t.TempDir()

	badJSON := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badJSON, []byte(`{not valid json`), 0o600); err != nil {
		t.Fatal(err)
	}

	dupCases := filepath.Join(dir, "dup_cases.json")
	if err := os.WriteFile(dupCases, []byte(`[
		{"caseID":"C1","customer":{"id":"U1"},"issue":"issue 1"},
		{"caseID":"C1","customer":{"id":"U2"},"issue":"issue 2"}
	]`), 0o600); err != nil {
		t.Fatal(err)
	}

	invalidPolicy := filepath.Join(dir, "invalid_policy.json")
	if err := os.WriteFile(invalidPolicy, []byte(`[{"id":"P1","version":"1","slaHours":0}]`), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("missing cases file", func(t *testing.T) {
		if _, err := memory.LoadCaseStoreFromFile(filepath.Join(dir, "nope.json")); err == nil {
			t.Fatal("expected error for missing file")
		}
	})
	t.Run("malformed cases json", func(t *testing.T) {
		if _, err := memory.LoadCaseStoreFromFile(badJSON); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})
	t.Run("duplicate caseID", func(t *testing.T) {
		if _, err := memory.LoadCaseStoreFromFile(dupCases); err == nil {
			t.Fatal("expected error for duplicate caseID")
		}
	})
	t.Run("invalid policy fixture", func(t *testing.T) {
		if _, err := memory.LoadPolicyStoreFromFile(invalidPolicy); err == nil {
			t.Fatal("expected error for invalid policy")
		}
	})
}

func TestCaseStore_DeepCopyAndUpdate(t *testing.T) {
	ctx := context.Background()
	store := memory.NewCaseStore([]domain.Complaint{
		{
			CaseID:   "CASE-100",
			Customer: domain.Customer{ID: "CUST-1", Name: "Test User", Email: "test@example.com"},
			Category: "billing",
			Issue:    "Duplicate charge",
			Facts:    map[string]string{"order_id": "ORD-1"},
			History: []domain.HistoryEntry{
				{ID: "H1", Category: "billing", Summary: "Initial"},
			},
			Status: domain.CaseStatusOpen,
		},
	})

	got, err := store.GetCase(ctx, "CASE-100")
	if err != nil {
		t.Fatalf("GetCase() error = %v", err)
	}
	// Mutate returned copy and verify internal store is unaffected.
	got.Facts["order_id"] = "MUTATED"
	got.History[0].Summary = "MUTATED"

	again, err := store.GetCase(ctx, "CASE-100")
	if err != nil {
		t.Fatalf("GetCase() second call error = %v", err)
	}
	if again.Facts["order_id"] != "ORD-1" {
		t.Errorf("Facts mutated through returned copy: got %q", again.Facts["order_id"])
	}
	if again.History[0].Summary != "Initial" {
		t.Errorf("History mutated through returned copy: got %q", again.History[0].Summary)
	}

	now := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	err = store.UpdateCase(ctx, domain.CaseUpdate{
		CaseID:     "CASE-100",
		NewStatus:  domain.CaseStatusResolved,
		Summary:    "Approved refund dispatched in dry-run mode",
		ApprovalID: "APR-1",
		DraftHash:  "hash-1",
		UpdatedAt:  now,
	})
	if err != nil {
		t.Fatalf("UpdateCase() error = %v", err)
	}

	updated, err := store.GetCase(ctx, "CASE-100")
	if err != nil {
		t.Fatalf("GetCase() after update error = %v", err)
	}
	if updated.Status != domain.CaseStatusResolved {
		t.Errorf("Status = %q, want %q", updated.Status, domain.CaseStatusResolved)
	}
	if len(updated.History) != 2 || updated.History[1].ID != "APR-1" {
		t.Errorf("History after update = %+v, want appended APR-1 entry", updated.History)
	}

	if _, err := store.GetCase(ctx, "CASE-MISSING"); !errors.Is(err, memory.ErrCaseNotFound) {
		t.Errorf("GetCase(missing) err = %v, want ErrCaseNotFound", err)
	}
	if err := store.UpdateCase(ctx, domain.CaseUpdate{CaseID: "CASE-MISSING"}); !errors.Is(err, memory.ErrCaseNotFound) {
		t.Errorf("UpdateCase(missing) err = %v, want ErrCaseNotFound", err)
	}
}

func TestPolicyStore_DeepCopyAndNotFound(t *testing.T) {
	ctx := context.Background()
	store := memory.NewPolicyStore([]domain.Policy{
		{
			ID:              "POL-TEST",
			Version:         "2026.1",
			Category:        "billing",
			SLAHours:        24,
			MaxCompensation: 100,
			Currency:        "USD",
			RequiredFacts:   []string{"order_id"},
			Sections: map[string]domain.PolicySection{
				"1.1": {ID: "1.1", Title: "Title", Text: "Text"},
			},
		},
	})

	pol, err := store.GetPolicy(ctx, "BILLING")
	if err != nil {
		t.Fatalf("GetPolicy() error = %v", err)
	}
	pol.RequiredFacts[0] = "MUTATED"
	pol.Sections["1.1"] = domain.PolicySection{ID: "1.1", Title: "MUTATED", Text: "MUTATED"}

	again, err := store.GetPolicyByID(ctx, "POL-TEST", "2026.1")
	if err != nil {
		t.Fatalf("GetPolicyByID() error = %v", err)
	}
	if again.RequiredFacts[0] != "order_id" || again.Sections["1.1"].Title != "Title" {
		t.Errorf("PolicyStore leaked internal state: %+v", again)
	}

	if _, err := store.GetPolicy(ctx, "unknown"); !errors.Is(err, memory.ErrPolicyNotFound) {
		t.Errorf("GetPolicy(unknown) err = %v, want ErrPolicyNotFound", err)
	}
	if _, err := store.GetPolicyByID(ctx, "POL-TEST", "9999.0"); !errors.Is(err, memory.ErrPolicyNotFound) {
		t.Errorf("GetPolicyByID(bad version) err = %v, want ErrPolicyNotFound", err)
	}
}

func TestApprovalStore_WorkflowAndConcurrentIdempotency(t *testing.T) {
	ctx := context.Background()
	store := memory.NewApprovalStore()

	draft := domain.ComplaintDraft{
		CaseID:          "CASE-001",
		PolicyID:        "POL-BILLING",
		PolicyVersion:   "2026.1",
		Acknowledgement: "Thank you for contacting us.",
		Findings:        "We verified the duplicate charge.",
		Remedy:          domain.Remedy{Type: domain.RemedyTypeRefund, Amount: 45, Currency: "USD", MaxAuthorized: 100, RequiresApproval: true},
		NextStep:        "Refund will be processed after approval.",
		Citations:       []domain.PolicyCitation{{PolicyID: "POL-BILLING", Version: "2026.1", Section: "3.1"}},
		ApprovalState:   domain.ApprovalStatePendingApproval,
	}
	hash, err := draft.CanonicalHash()
	if err != nil {
		t.Fatalf("CanonicalHash() error = %v", err)
	}
	draft.DraftHash = hash

	if err := store.SaveDraft(ctx, draft); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	gotDraft, err := store.GetDraft(ctx, "CASE-001")
	if err != nil {
		t.Fatalf("GetDraft() error = %v", err)
	}
	if gotDraft.DraftHash != hash {
		t.Errorf("DraftHash = %q, want %q", gotDraft.DraftHash, hash)
	}

	// Save two approvals and verify GetLatestApproval returns the latest one.
	first := domain.ApprovalRecord{
		ApprovalID:    "APR-1",
		CaseID:        "CASE-001",
		DraftHash:     hash,
		PolicyVersion: "2026.1",
		ApproverID:    "agent-1",
		ApproverRole:  domain.RoleTrainedAgent,
		Decision:      domain.ApprovalDecisionRejected,
		ApprovedAt:    time.Date(2026, 12, 5, 12, 5, 0, 0, time.UTC),
	}
	second := first
	second.ApprovalID = "APR-2"
	second.Decision = domain.ApprovalDecisionApproved
	second.ApprovedAt = time.Date(2026, 12, 5, 12, 10, 0, 0, time.UTC)

	if err := store.SaveApproval(ctx, first); err != nil {
		t.Fatalf("SaveApproval(first) error = %v", err)
	}
	if err := store.SaveApproval(ctx, second); err != nil {
		t.Fatalf("SaveApproval(second) error = %v", err)
	}
	latest, err := store.GetLatestApproval(ctx, "CASE-001", hash)
	if err != nil {
		t.Fatalf("GetLatestApproval() error = %v", err)
	}
	if latest.ApprovalID != "APR-2" || latest.Decision != domain.ApprovalDecisionApproved {
		t.Errorf("latest approval = %+v, want APR-2 approved", latest)
	}

	// Concurrent MarkDraftSent must succeed (true) for exactly one goroutine.
	const workers = 32
	var winners atomic.Int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			marked, err := store.MarkDraftSent(ctx, "CASE-001", hash)
			if err != nil {
				t.Errorf("MarkDraftSent() error = %v", err)
				return
			}
			if marked {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()

	if winners.Load() != 1 {
		t.Fatalf("concurrent MarkDraftSent winners = %d, want 1", winners.Load())
	}

	sentDraft, err := store.GetDraft(ctx, "CASE-001")
	if err != nil {
		t.Fatalf("GetDraft() after send error = %v", err)
	}
	if sentDraft.ApprovalState != domain.ApprovalStateSent {
		t.Errorf("ApprovalState = %q, want %q", sentDraft.ApprovalState, domain.ApprovalStateSent)
	}

	// Audit log recording & isolation.
	if err := store.RecordAudit(ctx, domain.AuditEntry{
		ID:         "AUD-1",
		Action:     "dry_run_send",
		CaseID:     "CASE-001",
		ApprovalID: "APR-2",
		DraftHash:  hash,
		DryRun:     true,
		Timestamp:  time.Date(2026, 12, 5, 12, 11, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("RecordAudit() error = %v", err)
	}
	audits, err := store.ListAudit(ctx, "CASE-001")
	if err != nil {
		t.Fatalf("ListAudit() error = %v", err)
	}
	if len(audits) != 1 || audits[0].ID != "AUD-1" {
		t.Fatalf("ListAudit() = %+v, want 1 entry AUD-1", audits)
	}

	// Not-found checks.
	if _, err := store.GetDraft(ctx, "CASE-MISSING"); !errors.Is(err, memory.ErrDraftNotFound) {
		t.Errorf("GetDraft(missing) err = %v, want ErrDraftNotFound", err)
	}
	if _, err := store.GetLatestApproval(ctx, "CASE-001", "wrong-hash"); !errors.Is(err, memory.ErrApprovalNotFound) {
		t.Errorf("GetLatestApproval(wrong hash) err = %v, want ErrApprovalNotFound", err)
	}
}

func TestDryRunSender(t *testing.T) {
	ctx := context.Background()
	sender := memory.NewDryRunSender()

	draft := domain.ComplaintDraft{
		CaseID:          "CASE-001",
		PolicyID:        "POL-BILLING",
		PolicyVersion:   "2026.1",
		Acknowledgement: "Thank you for reporting the duplicate charge.",
		Findings:        "Order ORD-2026-8812 had a duplicate $45.00 charge.",
		Remedy:          domain.Remedy{Type: domain.RemedyTypeRefund, Amount: 45, Currency: "USD"},
		NextStep:        "Refund will be issued within 5 business days.",
		Citations:       []domain.PolicyCitation{{PolicyID: "POL-BILLING", Version: "2026.1", Section: "3.1"}},
	}
	approval := domain.ApprovalRecord{
		ApprovalID:    "APR-10",
		CaseID:        "CASE-001",
		DraftHash:     "deadbeef",
		PolicyVersion: "2026.1",
		ApproverID:    "agent-42",
		ApproverRole:  domain.RoleTrainedAgent,
		Decision:      domain.ApprovalDecisionApproved,
	}

	payload1, err := sender.DryRunSend(ctx, draft, approval)
	if err != nil {
		t.Fatalf("DryRunSend() error = %v", err)
	}
	payload2, err := sender.DryRunSend(ctx, draft, approval)
	if err != nil {
		t.Fatalf("DryRunSend() second call error = %v", err)
	}
	if payload1 != payload2 {
		t.Errorf("DryRunSend() not deterministic:\n%s\nvs\n%s", payload1, payload2)
	}
	for _, want := range []string{
		"[DRY-RUN DISPATCH]",
		"case_id=CASE-001",
		"policy=POL-BILLING@2026.1",
		"approval_id=APR-10",
		"approver=agent-42 (trained_agent)",
		"draft_hash=deadbeef",
		"remedy=refund 45.00 USD",
		"citations=POL-BILLING@2026.1#3.1",
	} {
		if !strings.Contains(payload1, want) {
			t.Errorf("payload missing %q:\n%s", want, payload1)
		}
	}

	dispatches := sender.Dispatches()
	if len(dispatches) != 2 {
		t.Fatalf("len(Dispatches()) = %d, want 2", len(dispatches))
	}
	dispatches[0].CaseID = "MUTATED"
	if sender.Dispatches()[0].CaseID != "CASE-001" {
		t.Error("Dispatches() did not return an isolated copy")
	}
}
