package policy

import (
	"errors"
	"fmt"
	"strings"

	"github.com/GhandyP/51-complaint-management/internal/domain"
)

var monetaryRemedyTypes = map[string]struct{}{
	domain.RemedyTypeRefund:    {},
	domain.RemedyTypeCredit:    {},
	domain.RemedyTypeFeeWaiver: {},
}

// ValidateDraft enforces post-draft policy grounding, citation integrity,
// remedy authorization limits, and non-downgrade of pre-draft risks and escalations.
func (e *Engine) ValidateDraft(draft domain.ComplaintDraft, policy domain.Policy, assessment domain.PreDraftAssessment) error {
	if err := draft.ValidateBasic(); err != nil {
		return fmt.Errorf("basic draft validation failed: %w", err)
	}

	var errs []error

	if draft.CaseID != assessment.CaseID {
		errs = append(errs, fmt.Errorf("draft caseID %q does not match assessment caseID %q", draft.CaseID, assessment.CaseID))
	}
	if draft.PolicyID != policy.ID {
		errs = append(errs, fmt.Errorf("draft policyID %q does not match policy ID %q", draft.PolicyID, policy.ID))
	}
	if draft.PolicyVersion != policy.Version {
		errs = append(errs, fmt.Errorf("draft policyVersion %q does not match policy version %q", draft.PolicyVersion, policy.Version))
	}

	errs = append(errs, validateCitations(draft.Citations, policy)...)
	errs = append(errs, validateRemedy(draft.Remedy, assessment)...)
	errs = append(errs, validateRisksAndEscalation(draft, assessment)...)

	return errors.Join(errs...)
}

func validateCitations(citations []domain.PolicyCitation, policy domain.Policy) []error {
	if len(citations) == 0 {
		return []error{errors.New("draft must include at least one policy citation")}
	}

	var errs []error
	for i, c := range citations {
		if c.PolicyID != policy.ID {
			errs = append(errs, fmt.Errorf("citation[%d] policyID %q does not match policy ID %q", i, c.PolicyID, policy.ID))
		}
		if c.Version != policy.Version {
			errs = append(errs, fmt.Errorf("citation[%d] version %q does not match policy version %q", i, c.Version, policy.Version))
		}
		if strings.TrimSpace(c.Section) == "" {
			errs = append(errs, fmt.Errorf("citation[%d] section is required", i))
			continue
		}
		if _, ok := policy.Sections[c.Section]; !ok {
			errs = append(errs, fmt.Errorf("citation[%d] references unknown policy section %q in %s@%s", i, c.Section, policy.ID, policy.Version))
		}
	}
	return errs
}

func validateRemedy(remedy domain.Remedy, assessment domain.PreDraftAssessment) []error {
	var errs []error
	remedyType := strings.ToLower(strings.TrimSpace(remedy.Type))
	_, isMonetaryType := monetaryRemedyTypes[remedyType]

	if assessment.Escalation.BlockRemedy {
		if remedy.Amount > 0 || isMonetaryType {
			errs = append(errs, fmt.Errorf("remedy is blocked by escalation policy: type %q with amount %.2f is not permitted", remedy.Type, remedy.Amount))
		}
	}

	if remedy.Amount > assessment.MaxAuthorizedRemedy {
		errs = append(errs, fmt.Errorf("unauthorized remedy amount %.2f exceeds maximum authorized %.2f %s", remedy.Amount, assessment.MaxAuthorizedRemedy, assessment.Currency))
	}

	if remedy.Amount > 0 && !remedy.RequiresApproval {
		errs = append(errs, fmt.Errorf("monetary remedy of %.2f %s must require human approval", remedy.Amount, assessment.Currency))
	}

	return errs
}

func validateRisksAndEscalation(draft domain.ComplaintDraft, assessment domain.PreDraftAssessment) []error {
	var errs []error

	draftRiskCodes := make(map[string]struct{}, len(draft.Risks))
	for _, r := range draft.Risks {
		draftRiskCodes[r.Code] = struct{}{}
	}
	for _, required := range assessment.Risks {
		if _, ok := draftRiskCodes[required.Code]; !ok {
			errs = append(errs, fmt.Errorf("draft dropped required pre-draft risk %q", required.Code))
		}
	}

	if assessment.Escalation.Required && !draft.Escalation.Required {
		errs = append(errs, errors.New("draft downgraded mandatory escalation: escalation.required must be true"))
	}
	if assessment.Escalation.BlockRemedy && !draft.Escalation.BlockRemedy {
		errs = append(errs, errors.New("draft downgraded remedy block: escalation.blockRemedy must be true"))
	}
	if assessment.Escalation.Required &&
		severityRank(draft.Escalation.Severity) < severityRank(assessment.Escalation.Severity) {
		errs = append(errs, fmt.Errorf("draft downgraded escalation severity from %q to %q", assessment.Escalation.Severity, draft.Escalation.Severity))
	}
	if assessment.Escalation.Required &&
		queueRank(draft.Escalation.TargetQueue) < queueRank(assessment.Escalation.TargetQueue) {
		errs = append(errs, fmt.Errorf("draft downgraded escalation targetQueue from %q to %q", assessment.Escalation.TargetQueue, draft.Escalation.TargetQueue))
	}

	return errs
}
