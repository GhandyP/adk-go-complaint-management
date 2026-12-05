# 51 — Complaint management

## Goal

Draft a policy-aware complaint response that avoids unsupported promises and keeps case handling human-owned.

## Run the current prototype

From this case directory:

```bash
export GOOGLE_API_KEY="your-key"
go run .
```

`internal/adkhelper.Run` uses ADK Go v2.2.0, Gemini, and `gemini-flash-latest`; set `ADK_MODEL` to override the model.

Sample prompt:

```text
Draft a careful response to this complaint using the supplied policy.
```

## What exists now

- `main.go (exists)` sends complaint text and policy text to one focused Gemini ADK agent.
- The output is free-form; case ID, complaint category, facts, remedy boundaries, citations, and approval state are not validated.
- This is intentionally text-only: it does not retrieve case data, update a CRM, or send an approved response.

## Missing elements

- **Contract:** Define `Complaint{caseID, customer, issue, history}` -> `ComplaintDraft{acknowledgement, findings, remedy, nextStep, citations[], risks[]}`.
- **ADK layer:** Add a policy-grounded response schema and case session; use read-only `get_case`/`get_policy` tools and keep sender/update tools gated.
- **Domain boundary:** Add case-management, policy/version, compensation-limit, and approved-sender adapters.
- **Fixtures and validation:** Cover abusive language, missing facts, repeated complaint, refund limits, legal threats, and SLA breaches.
- **Safety:** Escalate legal threats and sensitive cases; require a trained agent to approve remedy language and any case/customer update.

## Target structure

```text
51-complaint-management/
├── main.go (exists)
├── README.md (exists)
├── schema.go (next)
├── complaint_service.go (next)
├── adapters/case_store.go (next)
├── testdata/complaints.json (next)
└── main_test.go (next)
```

## Implementation order

1. Define complaint, policy citation, remedy, risk, and escalation schemas.
2. Add read-only case/policy retrieval and a case session.
3. Implement remedy and SLA boundary checks before drafting.
4. Test missing facts, legal threats, repeats, and compensation limits.
5. Add dry-run sender and case-update tools behind trained-agent approval.

## Done when

- [ ] Drafts cite policy and never promise an unauthorized remedy.
- [ ] Legal, sensitive, and incomplete cases are escalated.
- [ ] Fixtures cover SLA, repeats, threats, and limits.
- [ ] Sending or updating a case requires a recorded human approval.

## Next improvement

Define remedy limits and policy citations in `ComplaintDraft` before connecting case data.
