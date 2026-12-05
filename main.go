package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/genai"

	"github.com/GhandyP/51-complaint-management/internal/adapters/adk"
	"github.com/GhandyP/51-complaint-management/internal/adapters/memory"
	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/policy"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

const (
	defaultComplaintsPath = "testdata/complaints.json"
	defaultPoliciesPath   = "testdata/policies.json"
)

type cliResult struct {
	Assessment    domain.PreDraftAssessment `json:"assessment"`
	Draft         domain.ComplaintDraft     `json:"draft"`
	Approval      *domain.ApprovalRecord    `json:"approval,omitempty"`
	DryRunPayload string                    `json:"dryRunPayload,omitempty"`
	Audit         []domain.AuditEntry       `json:"audit"`
}

func main() {
	ctx := context.Background()
	args := os.Args[1:]

	if hasCaseFlag(args) {
		if err := runOfflineCaseCLI(ctx, args); err != nil {
			log.Fatal(err)
		}
		return
	}

	if err := runADKLauncher(ctx, args); err != nil {
		log.Fatal(err)
	}
}

func hasCaseFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--case" || arg == "-case" || strings.HasPrefix(arg, "--case=") || strings.HasPrefix(arg, "-case=") {
			return true
		}
	}
	return false
}

func runOfflineCaseCLI(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("complaint-management", flag.ContinueOnError)
	caseID := fs.String("case", "", "Case ID to evaluate in offline deterministic mode (e.g. CASE-001)")
	complaintsPath := fs.String("complaints", defaultComplaintsPath, "Path to complaints JSON fixtures")
	policiesPath := fs.String("policies", defaultPoliciesPath, "Path to policies JSON fixtures")
	approve := fs.Bool("approve", false, "Record a human approval for the generated draft")
	approver := fs.String("approver", "agent-001", "Approver identifier used with --approve")
	role := fs.String("role", domain.RoleTrainedAgent, "Approver role used with --approve")
	execute := fs.Bool("execute", false, "Execute the approval-gated dry-run send and case update")
	newStatus := fs.String("status", string(domain.CaseStatusResolved), "Target case status used with --execute")
	summary := fs.String("summary", "Approved dry-run customer response dispatched", "Case update summary used with --execute")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*caseID) == "" {
		return errors.New("--case requires a non-empty case ID")
	}

	cases, err := memory.LoadCaseStoreFromFile(*complaintsPath)
	if err != nil {
		return fmt.Errorf("load case store: %w", err)
	}
	policies, err := memory.LoadPolicyStoreFromFile(*policiesPath)
	if err != nil {
		return fmt.Errorf("load policy store: %w", err)
	}

	approvals := memory.NewApprovalStore()
	sender := memory.NewDryRunSender()
	engine := policy.NewEngine()
	svc := service.NewComplaintService(
		cases,
		policies,
		approvals,
		sender,
		engine,
		engine,
		adk.NewDeterministicDraftGenerator(),
		time.Now,
	)

	draft, assessment, err := svc.DraftResponse(ctx, *caseID)
	if err != nil {
		return fmt.Errorf("draft response: %w", err)
	}

	res := cliResult{
		Assessment: assessment,
		Draft:      draft,
	}

	if *approve {
		rec := domain.ApprovalRecord{
			ApprovalID:    fmt.Sprintf("APR-%s-%d", draft.CaseID, time.Now().UTC().Unix()),
			CaseID:        draft.CaseID,
			DraftHash:     draft.DraftHash,
			PolicyVersion: draft.PolicyVersion,
			ApproverID:    *approver,
			ApproverRole:  *role,
			Decision:      domain.ApprovalDecisionApproved,
			ApprovedAt:    time.Now().UTC(),
		}
		if err := svc.RecordApproval(ctx, rec); err != nil {
			return fmt.Errorf("record approval: %w", err)
		}
		res.Approval = &rec
	}

	if *execute {
		payload, err := svc.ExecuteApprovedAction(ctx, draft.CaseID, domain.CaseStatus(*newStatus), *summary)
		if err != nil {
			return fmt.Errorf("execute approved action: %w", err)
		}
		res.DryRunPayload = payload
	}

	if updatedDraft, err := approvals.GetDraft(ctx, draft.CaseID); err == nil {
		res.Draft = updatedDraft
	}
	auditEntries, err := approvals.ListAudit(ctx, draft.CaseID)
	if err != nil {
		return fmt.Errorf("list audit: %w", err)
	}
	res.Audit = auditEntries

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

func runADKLauncher(ctx context.Context, args []string) error {
	apiKey := strings.TrimSpace(os.Getenv("GOOGLE_API_KEY"))
	if apiKey == "" {
		return errors.New("GOOGLE_API_KEY is required for ADK launcher mode (or pass --case <CASE-ID> for offline deterministic dry-run mode)")
	}

	cases, err := memory.LoadCaseStoreFromFile(defaultComplaintsPath)
	if err != nil {
		return fmt.Errorf("load case store: %w", err)
	}
	policies, err := memory.LoadPolicyStoreFromFile(defaultPoliciesPath)
	if err != nil {
		return fmt.Errorf("load policy store: %w", err)
	}

	approvals := memory.NewApprovalStore()
	sender := memory.NewDryRunSender()
	engine := policy.NewEngine()
	svc := service.NewComplaintService(
		cases,
		policies,
		approvals,
		sender,
		engine,
		engine,
		adk.NewDeterministicDraftGenerator(),
		time.Now,
	)

	tools, err := adk.NewTools(cases, policies, svc)
	if err != nil {
		return fmt.Errorf("create ADK tools: %w", err)
	}

	m, err := gemini.NewModel(ctx, adk.ModelFromEnv(), &genai.ClientConfig{
		APIKey: apiKey,
	})
	if err != nil {
		return fmt.Errorf("create Gemini model: %w", err)
	}

	complaintAgent, err := adk.NewComplaintAgent(m, tools)
	if err != nil {
		return fmt.Errorf("create complaint agent: %w", err)
	}

	sessions := adk.NewCaseSessionService(adk.DefaultAppName)
	cfg := &launcher.Config{
		AgentLoader:    agent.NewSingleLoader(complaintAgent),
		SessionService: sessions.Service(),
	}

	return full.NewLauncher().Execute(ctx, cfg, args)
}
