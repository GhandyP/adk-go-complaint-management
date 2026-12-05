# 51 — Complaint management

## Goal

Draft a policy-aware complaint response that avoids unsupported promises and keeps case handling human-owned.

## Architecture

This standalone Go module follows a Hexagonal (Ports & Adapters) architecture so deterministic business invariants run **before and after** any LLM call, and all tests execute 100% offline without requiring `GOOGLE_API_KEY`:

```text
51-complaint-management/
├── main.go                           # Thin composition root (ADK launcher + offline --case CLI)
├── main_test.go                      # End-to-end fixture & approval-gate integration tests
├── go.mod / go.sum                   # Standalone Go module (google.golang.org/adk/v2 v2.2.0)
├── odd/tasks/complaint-management.md # ODD feature specification and work-unit logbook
├── testdata/
│   ├── complaints.json               # 8 deterministic fixtures (happy path + 6 edge scenarios + sensitive)
│   └── policies.json                 # Versioned billing, service_outage, and privacy policies
└── internal/
    ├── domain/                       # Typed contracts, validation, and canonical SHA-256 DraftHash
    ├── policy/                       # Deterministic pre-draft guardrails & post-draft citation/remedy verifier
    ├── service/                      # Ports + ComplaintService + anti-TOCTOU trained-agent approval gate
    └── adapters/
        ├── memory/                   # Thread-safe CaseStore, PolicyStore, ApprovalStore, DryRunSender
        └── adk/                      # ADK Go v2.2.0 agent, read-only & HITL-gated tools, per-case sessions
```

### Defense-in-Depth Guardrails

1. **Pre-draft deterministic checks (`internal/policy/evaluator.go`):** Evaluates missing required facts, legal threats, sensitive/regulatory cases, abusive language, repeated complaints, SLA breaches, and compensation caps before drafting.
2. **Post-draft verification (`internal/policy/validator.go`):** Rejects hallucinated policy citations, remedies exceeding `MaxCompensation`, remedies promised when blocked by escalation/missing facts, or downgraded risks/escalations.
3. **Human-owned approval gate (`internal/service/service.go`):** Requires a persisted `ApprovalRecord` from `trained_agent` bound to the draft's exact SHA-256 `CanonicalHash` and `PolicyVersion` (anti-TOCTOU), enforces idempotency (`ErrAlreadySent`), and writes an immutable dry-run audit trail.
4. **ADK Go v2.2.0 tools (`internal/adapters/adk/tools.go`):** Exposes `get_case` and `get_policy` as read-only tools and gates `send_approved_response` and `update_case` behind both ADK `RequireConfirmation: true` and `ComplaintService.ExecuteApprovedAction`.

## Run & Verify

### Offline deterministic dry-run CLI (no API key required)

```bash
# Draft a policy-grounded response (leaves case pending_approval)
go run . --case CASE-001

# Draft, approve as a trained_agent, and execute dry-run send + case update
go run . --case CASE-001 --approve --approver agent-42 --role trained_agent --execute

# Inspect legal threat escalation (blocks remedy and routes to legal)
go run . --case CASE-006
```

### Live ADK Go v2.2.0 Launcher (Gemini)

```bash
export GOOGLE_API_KEY="your-key"
export ADK_MODEL="gemini-flash-latest" # optional override
go run .
```

### Test Suite

```bash
go test -race -v ./...
go vet ./...
```

## Done when

- [x] Drafts cite policy and never promise an unauthorized remedy.
- [x] Legal, sensitive, and incomplete cases are escalated.
- [x] Fixtures cover SLA, repeats, threats, and limits.
- [x] Sending or updating a case requires a recorded human approval.
