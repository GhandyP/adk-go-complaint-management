# ODD — 51 Complaint Management
Objective: Build a policy-aware, human-owned complaint management system in Go using ADK Go v2.2.0 with deterministic guardrails, structured drafts, and approval-gated actions.
Branch: none (workspace is not a git repo yet; initialize repo/feature branch before first code commit) | Delivery: ask-on-risk (forecast ~1,300 authored lines across 7 work units) | Runner: `go test ./...` (after T1 module bootstrap) | Engram mirror: pending (Engram MCP unavailable in session)

## Specs

- **S1 — Standalone Go Module & Clean Hexagonal Boundary** (Prerequisite / Architectural Improvement)
  - Current `main.go` imports `"github.com/GhandyP/adk-go-enterprise-cookbook/internal/adkhelper"` with no `go.mod` in workspace (`go env GOMOD` = `/dev/null`).
  - Acceptance: Workspace compiles and runs tests standalone via `go test ./...` on Go 1.26+ without requiring `GOOGLE_API_KEY` for unit/integration tests, while keeping live ADK Go v2.2.0 execution in `main.go` (`ADK_MODEL` override, default `gemini-flash-latest`).
  - Checks: `go build ./...` and `go test ./...`.
  - Assumption: Standalone module path `github.com/GhandyP/51-complaint-management` (confirm with user if this lives inside `adk-go-enterprise-cookbook` instead).

- **S2 — Typed Domain Contract & Validation Schemas** (from README)
  - Verbatim contract from `README.md`:
    - `Complaint{caseID, customer, issue, history}` -> `ComplaintDraft{acknowledgement, findings, remedy, nextStep, citations[], risks[]}`
    - "Define complaint, policy citation, remedy, risk, and escalation schemas."
    - "Define remedy limits and policy citations in `ComplaintDraft` before connecting case data."
  - Architectural improvements:
    - Include explicit `PolicyVersion`, `Section`, and `Quote/Excerpt` in `PolicyCitation`.
    - Include structured `Remedy{Type, Amount, Currency, MaxAuthorized, RequiresApproval}` and `Escalation{Required, Severity, Reasons[], TargetQueue}`.
    - Include `ApprovalRecord{ApprovalID, CaseID, DraftHash, PolicyVersion, ApproverID, ApproverRole, ApprovedAt, Decision}` to bind human approval to an exact immutable draft content hash (anti-TOCTOU).
  - Checks: Table-driven unit tests validating serialization, required fields, and invalid/empty schema rejections.

- **S3 — Deterministic Pre-Draft Policy & Guardrail Engine** (from README + Improvement)
  - Verbatim from `README.md`:
    - "Implement remedy and SLA boundary checks before drafting."
    - "Escalate legal threats and sensitive cases; require a trained agent to approve remedy language and any case/customer update."
    - "Legal, sensitive, and incomplete cases are escalated."
  - Architectural improvement: Enforce policy invariants in deterministic Go code BEFORE calling the LLM (never trust the LLM as the sole guardrail):
    - Missing required facts -> flag `incomplete_facts`, block remedy promises, require info-gathering next step.
    - Legal threats / regulatory or sensitive cases -> mandatory escalation (`block_remedy = true`).
    - Abusive language -> flag risk + de-escalation posture without dropping policy compliance.
    - Repeated complaint -> detect from `Complaint.History`, elevate priority/escalation risk.
    - SLA breach -> compute elapsed time vs policy SLA threshold, attach SLA breach risk and escalation flag.
    - Compensation/remedy ceiling -> compute max authorized monetary/non-monetary remedy from versioned policy.
  - Checks: Deterministic table-driven tests for each trigger and combination.

- **S4 — Post-Draft Policy & Citation Verifier** (from README + Improvement)
  - Verbatim from `README.md`:
    - "Drafts cite policy and never promise an unauthorized remedy."
  - Architectural improvement: Validate every `ComplaintDraft` returned by the drafter/LLM against the retrieved policy and pre-draft boundaries:
    - Every `PolicyCitation` must match an actual `PolicyID` + `Version` + `Section` from the retrieved policy (rejects hallucinated citations).
    - Proposed `Remedy` must not exceed policy compensation limit and must be empty/blocked when escalation or missing facts prohibit a remedy.
    - Required risks and escalation flags from S3 cannot be dropped or downgraded by the drafter.
  - Checks: Unit tests proving hallucinated citations, over-limit remedies, and dropped escalation flags are rejected deterministically.

- **S5 — Read-Only Case & Policy Adapters + Fixtures** (from README)
  - Verbatim from `README.md`:
    - "Add case-management, policy/version, compensation-limit, and approved-sender adapters."
    - "Add read-only case/policy retrieval and a case session."
    - "Cover abusive language, missing facts, repeated complaint, refund limits, legal threats, and SLA breaches."
    - "Fixtures cover SLA, repeats, threats, and limits."
  - Acceptance:
    - Consumer-defined interfaces (`CaseStore`, `PolicyStore`, `ApprovalStore`, `ResponseSender`).
    - Fixture-backed memory adapters reading `testdata/complaints.json` and `testdata/policies.json` covering all 6 scenarios + a clean happy path.
  - Checks: Adapter & fixture integrity tests verifying all 6 required scenarios load and evaluate cleanly.

- **S6 — Human-Approved Dry-Run Sender & Case Update Gate** (from README + Improvement)
  - Verbatim from `README.md`:
    - "Add dry-run sender and case-update tools behind trained-agent approval."
    - "Sending or updating a case requires a recorded human approval."
  - Architectural improvements:
    - Sending a response or updating a case requires a persisted `ApprovalRecord` with `ApproverRole == "trained_agent"`, `Decision == "approved"`, matching `CaseID`, and matching SHA-256 `DraftHash`.
    - Idempotency key / sent-state check prevents duplicate dry-run dispatches for the same approved draft.
    - Every dry-run dispatch and case update emits an immutable audit entry (timestamp, approver, draft hash, policy version, dry-run payload).
  - Checks: Security/gate tests proving unapproved, wrong-role, tampered-draft, and duplicate-send attempts all fail closed.

- **S7 — ADK Go v2.2.0 Agent, Read-Only Tools & Case Session** (from README)
  - Verbatim from `README.md`:
    - "`internal/adkhelper.Run` uses ADK Go v2.2.0, Gemini, and `gemini-flash-latest`; set `ADK_MODEL` to override the model."
    - "Add a policy-grounded response schema and case session; use read-only `get_case`/`get_policy` tools and keep sender/update tools gated."
  - Acceptance:
    - ADK adapter wires `get_case` and `get_policy` as read-only tools, enforces structured `ComplaintDraft` output schema, maintains a per-case session, and routes sender/case-update tools strictly through the S6 approval gate.
    - `main.go` acts as thin composition root supporting both CLI prompt execution and dry-run workflow verification.
  - Checks: Deterministic mock-LLM integration tests for tool wiring & session state + `go build ./...`.

## Tasks

- [ ] **T1** — Bootstrap standalone Go module (`go.mod`) and Clean/Hexagonal package layout (`internal/domain`, `internal/policy`, `internal/service`, `internal/adapters`) | Specs: S1 | Route: inline | Risk: item 5 (environment/dependencies) | Evidence: pending
- [ ] **T2** — Implement typed domain contracts (`Complaint`, `ComplaintDraft`, `PolicyCitation`, `Remedy`, `Risk`, `Escalation`, `ApprovalRecord`) with validation and canonical draft hashing | Specs: S2 | Route: inline | Risk: none | Evidence: pending
- [ ] **T3** — Implement deterministic pre-draft guardrail engine (missing facts, legal threats, sensitive cases, abusive language, repeats, SLA breach, compensation limits) and post-draft verifier (citation & remedy enforcement) | Specs: S3, S4 | Route: inline | Risk: item 2 (security/policy enforcement guard) | Evidence: pending
- [ ] **T4** — Implement ports, fixture-backed read-only `CaseStore`/`PolicyStore`, and `testdata/` fixtures covering all 6 scenarios (abusive language, missing facts, repeated complaint, refund limits, legal threats, SLA breaches) | Specs: S5 | Route: inline | Risk: none | Evidence: pending
- [ ] **T5** — Implement `ComplaintService` orchestration and trained-agent approval-gated dry-run sender & case-update workflow (anti-TOCTOU hash check, idempotency, audit log) | Specs: S3, S4, S6 | Route: inline | Risk: item 2 (approval gate / access control) | Evidence: pending
- [ ] **T6** — Implement ADK Go v2.2.0 adapter (case session, read-only `get_case`/`get_policy` tools, gated dry-run tools, structured output) and wire thin `main.go` composition root | Specs: S1, S7 | Route: inline | Risk: item 5 (external SDK integration) | Evidence: pending
- [ ] **T7** — End-to-end scenario test suite across all 6 fixtures + approval bypass tests + README update reflecting final architecture and usage | Specs: S1-S7 | Route: inline | Risk: none | Evidence: pending

## Log

- **L1 (2026-12-05) — User Request (verbatim):**
  > primero explira este repo y ve lo que tiene , luego del reconocimiento de sus elementos, estructuras y objetivos tienes que crear un odd para implementarlo de la mejor forma posible y si puedes mejorar aun mas el plan mejor

- **L2 (2026-12-05) — Reconnaissance Findings:**
  - Workspace `/home/ghandy/Documents/51-complaint-management` contains only `README.md` (68 lines) and `main.go` (21 lines).
  - Not a git repository (`git status` fails with `not a git repository`).
  - No `go.mod` exists (`go env GOMOD` = `/dev/null`); Go `1.26.4` is installed.
  - `main.go` imports `github.com/GhandyP/adk-go-enterprise-cookbook/internal/adkhelper`, which is absent from this workspace and cannot be imported across modules due to Go's `internal/` visibility rule.
  - `README.md` defines the core goal, missing elements, flat target structure, 5-step implementation order, and 4 "Done when" criteria.

- **L3 (2026-12-05) — Key Plan Improvements over `README.md`:**
  1. **Module & testability bootstrap (T1):** Resolve missing `go.mod` and missing `internal/adkhelper` first; isolate LLM/ADK behind a `DraftGenerator` port so `go test ./...` is 100% deterministic and offline.
  2. **Hexagonal separation over flat `package main`:** Split `internal/domain`, `internal/policy`, `internal/service`, and `internal/adapters/{memory,adk}` so business invariants never depend on ADK/Gemini.
  3. **Deterministic Pre- & Post-Draft Guardrails (S3, S4):** Enforce SLA breaches, legal/sensitive escalations, missing facts, refund ceilings, and policy-citation existence in pure Go rather than relying on LLM prompt compliance.
  4. **Anti-TOCTOU Approval Gate + Audit Trail (S6):** Bind `ApprovalRecord` to the draft's SHA-256 hash, `PolicyVersion`, and `ApproverRole == "trained_agent"`, with idempotency to block duplicate dry-run sends.

- **L4 (2026-12-05) — Open Questions Before Starting Implementation:**
  1. Should this workspace be initialized as a standalone Go module (`go mod init github.com/GhandyP/51-complaint-management` + `git init`), or is it meant to be placed back inside `adk-go-enterprise-cookbook`?
  2. Ready to start executing T1?
