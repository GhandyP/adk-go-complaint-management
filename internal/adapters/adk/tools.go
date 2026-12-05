package adk

import (
	"errors"
	"fmt"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

// Tool names exposed to the ADK complaint management agent.
const (
	ToolGetCase              = "get_case"
	ToolGetPolicy            = "get_policy"
	ToolSendApprovedResponse = "send_approved_response"
	ToolUpdateCase           = "update_case"
)

// GetCaseInput defines the input arguments for the read-only get_case tool.
type GetCaseInput struct {
	CaseID string `json:"case_id" jsonschema:"The complaint case identifier, for example CASE-001."`
}

// GetCaseOutput defines the structured response for the read-only get_case tool.
type GetCaseOutput struct {
	Complaint domain.Complaint `json:"complaint"`
}

// GetPolicyInput defines the input arguments for the read-only get_policy tool.
type GetPolicyInput struct {
	Category string `json:"category" jsonschema:"The complaint category, for example billing, service_outage, or privacy."`
}

// GetPolicyOutput defines the structured response for the read-only get_policy tool.
type GetPolicyOutput struct {
	Policy domain.Policy `json:"policy"`
}

// SendApprovedResponseInput defines the input arguments for the gated send_approved_response tool.
type SendApprovedResponseInput struct {
	CaseID    string `json:"case_id" jsonschema:"The complaint case identifier whose approved draft will be dispatched in dry-run mode."`
	NewStatus string `json:"new_status,omitempty" jsonschema:"Optional target case status after dispatch (open, pending_approval, escalated, resolved). Defaults to resolved."`
	Summary   string `json:"summary,omitempty" jsonschema:"Optional case update summary recorded alongside the dry-run dispatch."`
}

// SendApprovedResponseOutput defines the result of an approval-gated dry-run response dispatch.
type SendApprovedResponseOutput struct {
	CaseID  string `json:"case_id"`
	DryRun  bool   `json:"dry_run"`
	Payload string `json:"payload"`
}

// UpdateCaseInput defines the input arguments for the gated update_case tool.
type UpdateCaseInput struct {
	CaseID    string `json:"case_id" jsonschema:"The complaint case identifier to update."`
	NewStatus string `json:"new_status" jsonschema:"Target case status (open, pending_approval, escalated, or resolved)."`
	Summary   string `json:"summary" jsonschema:"Audit summary describing the approved case update."`
}

// UpdateCaseOutput defines the result of an approval-gated case update.
type UpdateCaseOutput struct {
	CaseID    string `json:"case_id"`
	NewStatus string `json:"new_status"`
	Summary   string `json:"summary"`
	DryRun    bool   `json:"dry_run"`
	Payload   string `json:"payload"`
}

// NewTools builds the four ADK Go v2.2.0 function tools for complaint management:
// two read-only retrieval tools (get_case, get_policy) and two HITL + trained_agent
// approval-gated tools (send_approved_response, update_case).
func NewTools(cases service.CaseStore, policies service.PolicyStore, svc *service.ComplaintService) ([]tool.Tool, error) {
	if cases == nil {
		return nil, errors.New("case store is required")
	}
	if policies == nil {
		return nil, errors.New("policy store is required")
	}
	if svc == nil {
		return nil, errors.New("complaint service is required")
	}

	getCaseTool, err := functiontool.New(
		functiontool.Config{
			Name:        ToolGetCase,
			Description: "Read-only tool that retrieves a complaint case record by case_id.",
		},
		func(ctx agent.Context, input GetCaseInput) (GetCaseOutput, error) {
			caseID := strings.TrimSpace(input.CaseID)
			if caseID == "" {
				return GetCaseOutput{}, errors.New("case_id is required")
			}
			complaint, err := cases.GetCase(ctx, caseID)
			if err != nil {
				return GetCaseOutput{}, fmt.Errorf("get_case %q: %w", caseID, err)
			}
			return GetCaseOutput{Complaint: complaint}, nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("create %s tool: %w", ToolGetCase, err)
	}

	getPolicyTool, err := functiontool.New(
		functiontool.Config{
			Name:        ToolGetPolicy,
			Description: "Read-only tool that retrieves the active versioned complaint handling policy for a category.",
		},
		func(ctx agent.Context, input GetPolicyInput) (GetPolicyOutput, error) {
			category := strings.TrimSpace(input.Category)
			if category == "" {
				return GetPolicyOutput{}, errors.New("category is required")
			}
			pol, err := policies.GetPolicy(ctx, category)
			if err != nil {
				return GetPolicyOutput{}, fmt.Errorf("get_policy %q: %w", category, err)
			}
			return GetPolicyOutput{Policy: pol}, nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("create %s tool: %w", ToolGetPolicy, err)
	}

	sendApprovedTool, err := functiontool.New(
		functiontool.Config{
			Name:                ToolSendApprovedResponse,
			Description:         "Approval-gated dry-run tool that dispatches a customer response only after trained_agent approval and draft hash verification.",
			RequireConfirmation: true,
		},
		func(ctx agent.Context, input SendApprovedResponseInput) (SendApprovedResponseOutput, error) {
			caseID := strings.TrimSpace(input.CaseID)
			if caseID == "" {
				return SendApprovedResponseOutput{}, errors.New("case_id is required")
			}
			status, err := parseCaseStatus(input.NewStatus, domain.CaseStatusResolved)
			if err != nil {
				return SendApprovedResponseOutput{}, err
			}
			summary := strings.TrimSpace(input.Summary)
			if summary == "" {
				summary = "Approved customer response dispatched (dry-run)"
			}
			payload, err := svc.ExecuteApprovedAction(ctx, caseID, status, summary)
			if err != nil {
				return SendApprovedResponseOutput{}, fmt.Errorf("send_approved_response %q: %w", caseID, err)
			}
			return SendApprovedResponseOutput{
				CaseID:  caseID,
				DryRun:  true,
				Payload: payload,
			}, nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("create %s tool: %w", ToolSendApprovedResponse, err)
	}

	updateCaseTool, err := functiontool.New(
		functiontool.Config{
			Name:                ToolUpdateCase,
			Description:         "Approval-gated tool that updates a complaint case status and summary only after trained_agent approval and draft hash verification.",
			RequireConfirmation: true,
		},
		func(ctx agent.Context, input UpdateCaseInput) (UpdateCaseOutput, error) {
			caseID := strings.TrimSpace(input.CaseID)
			if caseID == "" {
				return UpdateCaseOutput{}, errors.New("case_id is required")
			}
			status, err := parseCaseStatus(input.NewStatus, "")
			if err != nil {
				return UpdateCaseOutput{}, err
			}
			summary := strings.TrimSpace(input.Summary)
			if summary == "" {
				return UpdateCaseOutput{}, errors.New("summary is required")
			}
			payload, err := svc.ExecuteApprovedAction(ctx, caseID, status, summary)
			if err != nil {
				return UpdateCaseOutput{}, fmt.Errorf("update_case %q: %w", caseID, err)
			}
			return UpdateCaseOutput{
				CaseID:    caseID,
				NewStatus: string(status),
				Summary:   summary,
				DryRun:    true,
				Payload:   payload,
			}, nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("create %s tool: %w", ToolUpdateCase, err)
	}

	return []tool.Tool{
		getCaseTool,
		getPolicyTool,
		sendApprovedTool,
		updateCaseTool,
	}, nil
}

func parseCaseStatus(raw string, fallback domain.CaseStatus) (domain.CaseStatus, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if fallback != "" {
			return fallback, nil
		}
		return "", errors.New("new_status is required")
	}
	status := domain.CaseStatus(strings.ToLower(trimmed))
	switch status {
	case domain.CaseStatusOpen, domain.CaseStatusPendingApproval, domain.CaseStatusEscalated, domain.CaseStatusResolved:
		return status, nil
	default:
		return "", fmt.Errorf("invalid case status %q", raw)
	}
}
