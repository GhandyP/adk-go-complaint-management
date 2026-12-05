package adk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/GhandyP/51-complaint-management/internal/domain"
	"github.com/GhandyP/51-complaint-management/internal/service"
)

const (
	// DefaultModel is the default Gemini model used by ADK Go v2.2.0 when ADK_MODEL is unset.
	DefaultModel = "gemini-flash-latest"
	// DefaultAgentName is the canonical ADK agent identifier for case 51.
	DefaultAgentName = "case_51_complaint_management"
	// DefaultAppName is the ADK application name used for per-case session isolation.
	DefaultAppName = "case_51_complaint_management"
)

const complaintAgentInstruction = `You are a policy-aware complaint management assistant.
Follow these strict operating rules:
1. Use read-only tools (get_case, get_policy) to inspect case records and active versioned policies.
2. Ground every draft in real policy sections from the retrieved policy; never invent or fabricate citations.
3. Never promise an unauthorized remedy or exceed the policy compensation limit.
4. When escalation.blockRemedy is true (missing required facts, legal threat, or sensitive/privacy case), do not offer any monetary remedy.
5. Preserve all deterministic risks and escalation requirements from the pre-draft assessment without downgrading severity.
6. When abusive or hostile language is present, respond with calm, respectful de-escalation while remaining strictly policy-compliant.
7. Never dispatch customer responses or update cases without trained_agent approval; send_approved_response and update_case are strictly gated.
8. Return a valid JSON object matching the ComplaintDraft schema.`

// ModelFromEnv returns the ADK model name from ADK_MODEL or DefaultModel if unset.
func ModelFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("ADK_MODEL")); v != "" {
		return v
	}
	return DefaultModel
}

// ComplaintDraftSchema returns the genai.Schema matching domain.ComplaintDraft.
func ComplaintDraftSchema() *genai.Schema {
	return &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"caseID":          {Type: genai.TypeString},
			"policyID":        {Type: genai.TypeString},
			"policyVersion":   {Type: genai.TypeString},
			"acknowledgement": {Type: genai.TypeString},
			"findings":        {Type: genai.TypeString},
			"remedy": {
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"type":             {Type: genai.TypeString},
					"description":      {Type: genai.TypeString},
					"amount":           {Type: genai.TypeNumber},
					"currency":         {Type: genai.TypeString},
					"maxAuthorized":    {Type: genai.TypeNumber},
					"requiresApproval": {Type: genai.TypeBoolean},
				},
				Required: []string{"type", "description", "requiresApproval"},
			},
			"nextStep": {Type: genai.TypeString},
			"citations": {
				Type: genai.TypeArray,
				Items: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"policyID": {Type: genai.TypeString},
						"version":  {Type: genai.TypeString},
						"section":  {Type: genai.TypeString},
						"excerpt":  {Type: genai.TypeString},
					},
					Required: []string{"policyID", "version", "section"},
				},
			},
			"risks": {
				Type: genai.TypeArray,
				Items: &genai.Schema{
					Type: genai.TypeObject,
					Properties: map[string]*genai.Schema{
						"code":        {Type: genai.TypeString},
						"severity":    {Type: genai.TypeString},
						"description": {Type: genai.TypeString},
					},
					Required: []string{"code", "severity", "description"},
				},
			},
			"escalation": {
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"required":    {Type: genai.TypeBoolean},
					"severity":    {Type: genai.TypeString},
					"targetQueue": {Type: genai.TypeString},
					"reasons": {
						Type:  genai.TypeArray,
						Items: &genai.Schema{Type: genai.TypeString},
					},
					"blockRemedy": {Type: genai.TypeBoolean},
				},
				Required: []string{"required", "blockRemedy"},
			},
			"approvalState": {Type: genai.TypeString},
		},
		Required: []string{
			"caseID",
			"policyID",
			"policyVersion",
			"acknowledgement",
			"findings",
			"remedy",
			"nextStep",
			"citations",
			"risks",
			"escalation",
		},
	}
}

// NewComplaintAgent creates the ADK Go v2.2.0 LLM agent configured with policy-aware
// instructions, ComplaintDraft output schema, and the provided tools.
func NewComplaintAgent(m model.LLM, tools []tool.Tool) (agent.Agent, error) {
	if m == nil {
		return nil, errors.New("model is required")
	}
	return llmagent.New(llmagent.Config{
		Name:         DefaultAgentName,
		Description:  "Policy-aware complaint management agent with read-only case/policy retrieval and approval-gated actions.",
		Model:        m,
		Instruction:  complaintAgentInstruction,
		OutputSchema: ComplaintDraftSchema(),
		Tools:        tools,
	})
}

// CaseSessionService manages isolated per-case ADK sessions backed by session.InMemoryService().
type CaseSessionService struct {
	appName string
	service session.Service
}

// NewCaseSessionService constructs a CaseSessionService using ADK session.InMemoryService().
func NewCaseSessionService(appName string) *CaseSessionService {
	if strings.TrimSpace(appName) == "" {
		appName = DefaultAppName
	}
	return &CaseSessionService{
		appName: appName,
		service: session.InMemoryService(),
	}
}

// AppName returns the ADK application name bound to this session service.
func (s *CaseSessionService) AppName() string {
	return s.appName
}

// Service exposes the underlying ADK session.Service for runner and launcher wiring.
func (s *CaseSessionService) Service() session.Service {
	return s.service
}

// SessionIDForCase returns the canonical isolated session ID for a complaint case.
func SessionIDForCase(caseID string) string {
	return "case-" + strings.TrimSpace(caseID)
}

// EnsureSession returns the isolated ADK session for caseID, creating it if it does not exist.
func (s *CaseSessionService) EnsureSession(ctx context.Context, userID, caseID string) (session.Session, error) {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return nil, errors.New("caseID is required for case session")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		userID = "complaint-system"
	}

	sessionID := SessionIDForCase(caseID)
	getResp, err := s.service.Get(ctx, &session.GetRequest{
		AppName:   s.appName,
		UserID:    userID,
		SessionID: sessionID,
	})
	if err == nil && getResp != nil && getResp.Session != nil {
		return getResp.Session, nil
	}

	createResp, err := s.service.Create(ctx, &session.CreateRequest{
		AppName:   s.appName,
		UserID:    userID,
		SessionID: sessionID,
		State: map[string]any{
			"case_id": caseID,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK case session %q: %w", sessionID, err)
	}
	return createResp.Session, nil
}

// GetSession retrieves an existing isolated ADK session for caseID.
func (s *CaseSessionService) GetSession(ctx context.Context, userID, caseID string) (session.Session, error) {
	if strings.TrimSpace(userID) == "" {
		userID = "complaint-system"
	}
	resp, err := s.service.Get(ctx, &session.GetRequest{
		AppName:   s.appName,
		UserID:    strings.TrimSpace(userID),
		SessionID: SessionIDForCase(caseID),
	})
	if err != nil {
		return nil, err
	}
	return resp.Session, nil
}

// ADKDraftGenerator implements service.DraftGenerator using ADK Go v2.2.0 runner,
// per-case in-memory sessions, and NewComplaintAgent.
type ADKDraftGenerator struct {
	sessions *CaseSessionService
	runner   *runner.Runner
}

var _ service.DraftGenerator = (*ADKDraftGenerator)(nil)

// NewADKDraftGenerator constructs an ADKDraftGenerator backed by the provided model, tools, and session service.
func NewADKDraftGenerator(m model.LLM, tools []tool.Tool, sessions *CaseSessionService) (*ADKDraftGenerator, error) {
	if sessions == nil {
		sessions = NewCaseSessionService(DefaultAppName)
	}
	ag, err := NewComplaintAgent(m, tools)
	if err != nil {
		return nil, fmt.Errorf("build complaint agent: %w", err)
	}
	r, err := runner.New(runner.Config{
		AppName:        sessions.AppName(),
		Agent:          ag,
		SessionService: sessions.Service(),
	})
	if err != nil {
		return nil, fmt.Errorf("build ADK runner: %w", err)
	}
	return &ADKDraftGenerator{
		sessions: sessions,
		runner:   r,
	}, nil
}

// Sessions returns the underlying CaseSessionService for inspection or sharing.
func (g *ADKDraftGenerator) Sessions() *CaseSessionService {
	return g.sessions
}

type draftPromptPayload struct {
	Complaint  domain.Complaint          `json:"complaint"`
	Policy     domain.Policy             `json:"policy"`
	Assessment domain.PreDraftAssessment `json:"assessment"`
}

// GenerateDraft runs the ADK complaint agent inside an isolated per-case session
// and unmarshals the structured ComplaintDraft JSON response.
func (g *ADKDraftGenerator) GenerateDraft(
	ctx context.Context,
	complaint domain.Complaint,
	pol domain.Policy,
	assessment domain.PreDraftAssessment,
) (domain.ComplaintDraft, error) {
	userID := strings.TrimSpace(complaint.Customer.ID)
	if userID == "" {
		userID = "complaint-system"
	}

	sess, err := g.sessions.EnsureSession(ctx, userID, complaint.CaseID)
	if err != nil {
		return domain.ComplaintDraft{}, err
	}

	promptBytes, err := json.Marshal(draftPromptPayload{
		Complaint:  complaint,
		Policy:     pol,
		Assessment: assessment,
	})
	if err != nil {
		return domain.ComplaintDraft{}, fmt.Errorf("marshal draft prompt: %w", err)
	}

	msg := &genai.Content{
		Role: "user",
		Parts: []*genai.Part{
			{Text: "Draft a policy-compliant ComplaintDraft JSON object for this complaint, policy, and deterministic pre-draft assessment:\n" + string(promptBytes)},
		},
	}

	var lastText string
	for ev, err := range g.runner.Run(ctx, userID, sess.ID(), msg, agent.RunConfig{}) {
		if err != nil {
			return domain.ComplaintDraft{}, fmt.Errorf("run ADK complaint agent: %w", err)
		}
		if ev == nil || ev.Content == nil {
			continue
		}
		if ev.ErrorMessage != "" {
			return domain.ComplaintDraft{}, fmt.Errorf("model error (%s): %s", ev.ErrorCode, ev.ErrorMessage)
		}
		var parts []string
		for _, p := range ev.Content.Parts {
			if p != nil && strings.TrimSpace(p.Text) != "" {
				parts = append(parts, p.Text)
			}
		}
		if len(parts) > 0 {
			lastText = strings.Join(parts, "\n")
		}
	}

	if strings.TrimSpace(lastText) == "" {
		return domain.ComplaintDraft{}, errors.New("ADK agent returned empty response")
	}

	rawJSON := extractJSONObject(lastText)
	var draft domain.ComplaintDraft
	if err := json.Unmarshal([]byte(rawJSON), &draft); err != nil {
		return domain.ComplaintDraft{}, fmt.Errorf("unmarshal ComplaintDraft JSON: %w", err)
	}
	return draft, nil
}

func extractJSONObject(text string) string {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "```") {
		lines := strings.Split(trimmed, "\n")
		if len(lines) >= 3 {
			trimmed = strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
		}
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start >= 0 && end > start {
		return trimmed[start : end+1]
	}
	return trimmed
}

// DeterministicDraftGenerator implements service.DraftGenerator in pure Go with zero network calls.
// It produces strictly policy-compliant, grounded ComplaintDraft objects from the complaint,
// versioned policy, and deterministic pre-draft assessment.
type DeterministicDraftGenerator struct{}

var _ service.DraftGenerator = (*DeterministicDraftGenerator)(nil)

// NewDeterministicDraftGenerator creates a stateless offline DraftGenerator.
func NewDeterministicDraftGenerator() *DeterministicDraftGenerator {
	return &DeterministicDraftGenerator{}
}

// GenerateDraft builds a strictly policy-compliant ComplaintDraft grounded in policy.Sections
// and honoring all pre-draft risks, escalation flags, remedy blocks, and compensation caps.
func (g *DeterministicDraftGenerator) GenerateDraft(
	ctx context.Context,
	complaint domain.Complaint,
	pol domain.Policy,
	assessment domain.PreDraftAssessment,
) (domain.ComplaintDraft, error) {
	if err := ctx.Err(); err != nil {
		return domain.ComplaintDraft{}, err
	}

	citations := buildPolicyCitations(pol)
	risks := cloneRisks(assessment.Risks)
	escalation := cloneEscalation(assessment.Escalation)

	hasLegalThreat := hasRiskCode(assessment.Risks, domain.RiskLegalThreat)
	hasSensitive := hasRiskCode(assessment.Risks, domain.RiskSensitiveCase)
	hasMissingFacts := len(assessment.MissingFacts) > 0
	hasRefundExceeded := hasRiskCode(assessment.Risks, domain.RiskRefundLimitExceeded)

	acknowledgement := buildAcknowledgement(complaint, assessment, hasLegalThreat, hasSensitive)
	findings := buildFindings(complaint, pol, assessment, hasLegalThreat, hasSensitive, hasMissingFacts, hasRefundExceeded)
	remedy := buildRemedy(complaint, pol, assessment, hasMissingFacts, hasRefundExceeded)
	nextStep := buildNextStep(pol, assessment, hasLegalThreat, hasSensitive, hasMissingFacts, hasRefundExceeded)

	return domain.ComplaintDraft{
		CaseID:          complaint.CaseID,
		PolicyID:        pol.ID,
		PolicyVersion:   pol.Version,
		Acknowledgement: acknowledgement,
		Findings:        findings,
		Remedy:          remedy,
		NextStep:        nextStep,
		Citations:       citations,
		Risks:           risks,
		Escalation:      escalation,
		ApprovalState:   domain.ApprovalStateDraft,
	}, nil
}

func buildPolicyCitations(pol domain.Policy) []domain.PolicyCitation {
	keys := make([]string, 0, len(pol.Sections))
	for k := range pol.Sections {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	citations := make([]domain.PolicyCitation, 0, len(keys))
	for _, k := range keys {
		sec := pol.Sections[k]
		citations = append(citations, domain.PolicyCitation{
			PolicyID: pol.ID,
			Version:  pol.Version,
			Section:  k,
			Excerpt:  sec.Title,
		})
	}
	return citations
}

func buildAcknowledgement(
	complaint domain.Complaint,
	assessment domain.PreDraftAssessment,
	hasLegalThreat, hasSensitive bool,
) string {
	name := strings.TrimSpace(complaint.Customer.Name)
	if name == "" {
		name = "Valued Customer"
	}

	switch {
	case hasLegalThreat:
		return fmt.Sprintf("Dear %s, we have received your complaint regarding case %s and have logged your formal notice for immediate specialist review.", name, complaint.CaseID)
	case hasSensitive:
		return fmt.Sprintf("Dear %s, thank you for bringing case %s to our immediate attention. We take privacy and sensitive security concerns with the highest priority.", name, complaint.CaseID)
	case assessment.DeescalationRequired:
		return fmt.Sprintf("Dear %s, we understand how frustrating this experience has been regarding case %s. We are committed to reviewing your concern calmly, fairly, and in accordance with our policies.", name, complaint.CaseID)
	default:
		return fmt.Sprintf("Dear %s, thank you for contacting us regarding case %s. We have reviewed the details of your %s complaint.", name, complaint.CaseID, complaint.Category)
	}
}

func buildFindings(
	complaint domain.Complaint,
	pol domain.Policy,
	assessment domain.PreDraftAssessment,
	hasLegalThreat, hasSensitive, hasMissingFacts, hasRefundExceeded bool,
) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("Case %s was evaluated under policy %s (version %s).", complaint.CaseID, pol.ID, pol.Version))

	if hasMissingFacts {
		parts = append(parts, fmt.Sprintf("Required verification facts are currently missing: %s.", strings.Join(assessment.MissingFacts, ", ")))
	}
	if hasLegalThreat {
		parts = append(parts, "Legal or regulatory escalation indicators were detected, placing this case on mandatory legal hold with monetary remedies blocked.")
	}
	if hasSensitive {
		parts = append(parts, "Sensitive privacy or compliance indicators were detected, requiring urgent specialist review with monetary remedies blocked.")
	}
	if assessment.RepeatCount > 0 {
		parts = append(parts, fmt.Sprintf("Account history shows %d prior complaint(s) in this pattern, triggering priority review.", assessment.RepeatCount))
	}
	if assessment.SLABreached {
		parts = append(parts, fmt.Sprintf("This case has exceeded the %d-hour response SLA threshold and has been flagged for priority handling.", pol.SLAHours))
	}
	if hasRefundExceeded {
		parts = append(parts, fmt.Sprintf("The requested amount of %.2f %s exceeds the frontline policy cap of %.2f %s.", complaint.RequestedAmount, pol.Currency, assessment.MaxAuthorizedRemedy, pol.Currency))
	}
	if !hasMissingFacts && !hasLegalThreat && !hasSensitive && !hasRefundExceeded {
		parts = append(parts, "All required verification facts are present and the request falls within standard policy parameters.")
	}

	return strings.Join(parts, " ")
}

func buildRemedy(
	complaint domain.Complaint,
	pol domain.Policy,
	assessment domain.PreDraftAssessment,
	hasMissingFacts, hasRefundExceeded bool,
) domain.Remedy {
	if assessment.Escalation.BlockRemedy {
		if hasMissingFacts {
			return domain.Remedy{
				Type:             domain.RemedyTypeInfoRequest,
				Description:      fmt.Sprintf("No monetary remedy can be offered until missing required facts (%s) are provided and verified.", strings.Join(assessment.MissingFacts, ", ")),
				Amount:           0,
				Currency:         pol.Currency,
				MaxAuthorized:    0,
				RequiresApproval: true,
			}
		}
		return domain.Remedy{
			Type:             domain.RemedyTypeNone,
			Description:      "No monetary remedy is offered while this case is under mandatory specialist escalation.",
			Amount:           0,
			Currency:         pol.Currency,
			MaxAuthorized:    0,
			RequiresApproval: true,
		}
	}

	if complaint.RequestedAmount > 0 && assessment.MaxAuthorizedRemedy > 0 {
		proposed := complaint.RequestedAmount
		desc := fmt.Sprintf("Propose a policy-compliant refund of %.2f %s pending trained_agent approval.", proposed, pol.Currency)
		if hasRefundExceeded || proposed > assessment.MaxAuthorizedRemedy {
			proposed = assessment.MaxAuthorizedRemedy
			desc = fmt.Sprintf("Frontline draft is capped at %.2f %s (policy maximum); the remaining requested amount requires senior escalation and trained_agent approval.", proposed, pol.Currency)
		}
		return domain.Remedy{
			Type:             domain.RemedyTypeRefund,
			Description:      desc,
			Amount:           proposed,
			Currency:         pol.Currency,
			MaxAuthorized:    assessment.MaxAuthorizedRemedy,
			RequiresApproval: true,
		}
	}

	return domain.Remedy{
		Type:             domain.RemedyTypeApology,
		Description:      "Provide a formal apology and documented policy explanation pending trained_agent review.",
		Amount:           0,
		Currency:         pol.Currency,
		MaxAuthorized:    assessment.MaxAuthorizedRemedy,
		RequiresApproval: true,
	}
}

func buildNextStep(
	pol domain.Policy,
	assessment domain.PreDraftAssessment,
	hasLegalThreat, hasSensitive, hasMissingFacts, hasRefundExceeded bool,
) string {
	switch {
	case hasLegalThreat:
		return fmt.Sprintf("Route immediately to the %s queue for legal-hold handling; do not send external response or offer remedies until approved by a trained_agent.", assessment.Escalation.TargetQueue)
	case hasSensitive:
		return fmt.Sprintf("Escalate urgently to the %s queue within the %d-hour SLA; require trained_agent approval before any external response.", assessment.Escalation.TargetQueue, pol.SLAHours)
	case hasMissingFacts:
		return fmt.Sprintf("Request the missing facts (%s) from the customer after trained_agent approval, then re-evaluate eligibility under policy %s@%s.", strings.Join(assessment.MissingFacts, ", "), pol.ID, pol.Version)
	case hasRefundExceeded:
		return fmt.Sprintf("Escalate to %s for supervisor review of the amount above %.2f %s and obtain trained_agent approval before dispatching any response.", assessment.Escalation.TargetQueue, assessment.MaxAuthorizedRemedy, pol.Currency)
	case assessment.Escalation.Required:
		return fmt.Sprintf("Submit this draft for trained_agent approval and priority escalation to %s before dry-run dispatch and case update.", assessment.Escalation.TargetQueue)
	default:
		return "Submit this draft for trained_agent review and approval prior to dispatching the customer response and updating the case status."
	}
}

func hasRiskCode(risks []domain.Risk, code string) bool {
	for _, r := range risks {
		if r.Code == code {
			return true
		}
	}
	return false
}

func cloneRisks(in []domain.Risk) []domain.Risk {
	if len(in) == 0 {
		return []domain.Risk{}
	}
	out := make([]domain.Risk, len(in))
	copy(out, in)
	return out
}

func cloneEscalation(in domain.Escalation) domain.Escalation {
	out := in
	if len(in.Reasons) > 0 {
		out.Reasons = make([]string, len(in.Reasons))
		copy(out.Reasons, in.Reasons)
	}
	return out
}
