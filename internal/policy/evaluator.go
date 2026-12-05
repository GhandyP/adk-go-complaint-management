package policy

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/GhandyP/51-complaint-management/internal/domain"
)

var (
	legalThreatPattern = regexp.MustCompile(`(?i)\b(?:lawyer|attorney|lawsuit|sue|suing|sued|legal\s+action|court|regulator|ftc|cfpb|subpoena)\b`)
	sensitivePattern   = regexp.MustCompile(`(?i)\b(?:data\s+breach|gdpr|hipaa|discrimination|harassment|unauthorized\s+access|identity\s+theft)\b`)
	abusivePattern     = regexp.MustCompile(`(?i)\b(?:idiots?|scam(?:mers?)?|fraudsters?|incompetent|shut\s+up|morons?|go\s+to\s+hell|bastards?|trash\s+company)\b`)
)

var sensitiveCategories = map[string]struct{}{
	"privacy":        {},
	"discrimination": {},
	"harassment":     {},
	"fraud":          {},
	"safety":         {},
}

// Engine implements deterministic pre-draft policy evaluation and post-draft validation.
type Engine struct{}

// NewEngine constructs a stateless deterministic policy engine.
func NewEngine() *Engine {
	return &Engine{}
}

// Evaluate runs all deterministic pre-draft guardrails before any LLM invocation.
func (e *Engine) Evaluate(complaint domain.Complaint, policy domain.Policy, now time.Time) domain.PreDraftAssessment {
	assessment := domain.PreDraftAssessment{
		CaseID:              complaint.CaseID,
		PolicyID:            policy.ID,
		PolicyVersion:       policy.Version,
		MaxAuthorizedRemedy: policy.MaxCompensation,
		Currency:            policy.Currency,
		Escalation: domain.Escalation{
			Severity: domain.EscalationSeverityNone,
		},
	}

	e.checkMissingFacts(complaint, policy, &assessment)
	e.checkLegalThreats(complaint, &assessment)
	e.checkSensitiveCase(complaint, &assessment)
	e.checkAbusiveLanguage(complaint, &assessment)
	e.checkRepeatedComplaint(complaint, &assessment)
	e.checkSLABreach(complaint, policy, now, &assessment)
	e.checkCompensationLimit(complaint, policy, &assessment)

	return assessment
}

func (e *Engine) checkMissingFacts(complaint domain.Complaint, policy domain.Policy, assessment *domain.PreDraftAssessment) {
	var missing []string
	for _, key := range policy.RequiredFacts {
		val, ok := complaint.Facts[key]
		if !ok || strings.TrimSpace(val) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 {
		return
	}

	assessment.MissingFacts = missing
	assessment.Risks = append(assessment.Risks, domain.Risk{
		Code:        domain.RiskMissingFacts,
		Severity:    "medium",
		Description: fmt.Sprintf("missing required facts: %s", strings.Join(missing, ", ")),
	})
	promoteEscalation(&assessment.Escalation, domain.EscalationSeverityPriority, "case_intake", "missing_required_facts", true)
}

func (e *Engine) checkLegalThreats(complaint domain.Complaint, assessment *domain.PreDraftAssessment) {
	match := legalThreatPattern.FindString(complaint.Issue)
	if match == "" {
		return
	}

	assessment.Risks = append(assessment.Risks, domain.Risk{
		Code:        domain.RiskLegalThreat,
		Severity:    "critical",
		Description: fmt.Sprintf("legal threat indicator detected: %q", strings.ToLower(match)),
	})
	promoteEscalation(&assessment.Escalation, domain.EscalationSeverityLegalHold, "legal", "legal_threat", true)
}

func (e *Engine) checkSensitiveCase(complaint domain.Complaint, assessment *domain.PreDraftAssessment) {
	category := strings.ToLower(strings.TrimSpace(complaint.Category))
	_, categorySensitive := sensitiveCategories[category]
	keywordMatch := sensitivePattern.FindString(complaint.Issue)

	if !categorySensitive && keywordMatch == "" {
		return
	}

	var detail string
	switch {
	case categorySensitive && keywordMatch != "":
		detail = fmt.Sprintf("sensitive category %q and indicator %q detected", category, strings.ToLower(keywordMatch))
	case categorySensitive:
		detail = fmt.Sprintf("sensitive category %q detected", category)
	default:
		detail = fmt.Sprintf("sensitive indicator %q detected", strings.ToLower(keywordMatch))
	}

	assessment.Risks = append(assessment.Risks, domain.Risk{
		Code:        domain.RiskSensitiveCase,
		Severity:    "critical",
		Description: detail,
	})
	promoteEscalation(&assessment.Escalation, domain.EscalationSeverityUrgent, "compliance_sensitive", "sensitive_case", true)
}

func (e *Engine) checkAbusiveLanguage(complaint domain.Complaint, assessment *domain.PreDraftAssessment) {
	match := abusivePattern.FindString(complaint.Issue)
	if match == "" {
		return
	}

	assessment.DeescalationRequired = true
	assessment.Risks = append(assessment.Risks, domain.Risk{
		Code:        domain.RiskAbusiveLanguage,
		Severity:    "medium",
		Description: fmt.Sprintf("abusive or hostile language detected: %q", strings.ToLower(match)),
	})
}

func (e *Engine) checkRepeatedComplaint(complaint domain.Complaint, assessment *domain.PreDraftAssessment) {
	if len(complaint.History) == 0 {
		return
	}

	complaintCategory := strings.TrimSpace(complaint.Category)
	sameCategoryCount := 0
	if complaintCategory != "" {
		for _, entry := range complaint.History {
			if strings.EqualFold(strings.TrimSpace(entry.Category), complaintCategory) {
				sameCategoryCount++
			}
		}
	}

	totalPrior := len(complaint.History)
	if sameCategoryCount < 1 && totalPrior < 2 {
		return
	}

	if sameCategoryCount >= 1 {
		assessment.RepeatCount = sameCategoryCount
	} else {
		assessment.RepeatCount = totalPrior
	}

	assessment.Risks = append(assessment.Risks, domain.Risk{
		Code:        domain.RiskRepeatedComplaint,
		Severity:    "high",
		Description: fmt.Sprintf("customer has %d prior complaint(s) (%d in category %q)", totalPrior, sameCategoryCount, complaintCategory),
	})
	promoteEscalation(&assessment.Escalation, domain.EscalationSeverityPriority, "senior_support", "repeated_complaint", false)
}

func (e *Engine) checkSLABreach(complaint domain.Complaint, policy domain.Policy, now time.Time, assessment *domain.PreDraftAssessment) {
	if complaint.OpenedAt.IsZero() || policy.SLAHours <= 0 {
		return
	}

	slaLimit := time.Duration(policy.SLAHours) * time.Hour
	elapsed := now.Sub(complaint.OpenedAt)
	if elapsed <= slaLimit {
		return
	}

	assessment.SLABreached = true
	assessment.Risks = append(assessment.Risks, domain.Risk{
		Code:        domain.RiskSLABreach,
		Severity:    "high",
		Description: fmt.Sprintf("case open for %.1fh exceeds %dh SLA threshold", elapsed.Hours(), policy.SLAHours),
	})
	promoteEscalation(&assessment.Escalation, domain.EscalationSeverityPriority, "senior_support", "sla_breach", false)
}

func (e *Engine) checkCompensationLimit(complaint domain.Complaint, policy domain.Policy, assessment *domain.PreDraftAssessment) {
	if complaint.RequestedAmount <= policy.MaxCompensation {
		return
	}

	assessment.Risks = append(assessment.Risks, domain.Risk{
		Code:        domain.RiskRefundLimitExceeded,
		Severity:    "high",
		Description: fmt.Sprintf("requested amount %.2f %s exceeds policy maximum %.2f %s", complaint.RequestedAmount, policy.Currency, policy.MaxCompensation, policy.Currency),
	})
	promoteEscalation(&assessment.Escalation, domain.EscalationSeverityPriority, "senior_support", "refund_limit_exceeded", false)
}

func promoteEscalation(esc *domain.Escalation, severity, targetQueue, reason string, blockRemedy bool) {
	esc.Required = true
	if severityRank(severity) > severityRank(esc.Severity) {
		esc.Severity = severity
	}
	if queueRank(targetQueue) > queueRank(esc.TargetQueue) {
		esc.TargetQueue = targetQueue
	}
	if blockRemedy {
		esc.BlockRemedy = true
	}
	for _, existing := range esc.Reasons {
		if existing == reason {
			return
		}
	}
	esc.Reasons = append(esc.Reasons, reason)
}

func severityRank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case domain.EscalationSeverityLegalHold:
		return 3
	case domain.EscalationSeverityUrgent:
		return 2
	case domain.EscalationSeverityPriority:
		return 1
	default:
		return 0
	}
}

func queueRank(queue string) int {
	switch strings.ToLower(strings.TrimSpace(queue)) {
	case "legal":
		return 4
	case "compliance_sensitive":
		return 3
	case "senior_support":
		return 2
	case "case_intake":
		return 1
	default:
		return 0
	}
}
