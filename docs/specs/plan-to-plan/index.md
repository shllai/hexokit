# Plan to Plan — Index

> **Entry point for humans and agents.** This folder holds the latest unified Plan Machine
> specification and interactive walkthrough for Linear-backed Human + AI plan execution in HexoKit.
>
> **Live Linear Project:**
> https://linear.app/shllai/project/plan-to-plan-573761b6c268/overview (`SHL`, `slugId: 573761b6c268`)

---

## Latest Plan (Canonical)

| Artifact | Purpose | How to open |
|---|---|---|
| [`spec-plan-machine.md`](spec-plan-machine.md) | **Latest specification (`[target]`)** — Linear Project as single state store, Workspace binding (`@rk_srv_plan_project`), single-owner Linear Issues (`1 build leaf = 1 repo = 1 PR`, multi-PR via sub-issues), 6 default Linear states + `Needs Input`, deterministic `xk plan tick` loop until HITL quiescence, and batch human clearing (`xk plan clear` / Workspace Clear Queue drawer + `Chart in Tab`) | Read directly |
| [`plan-machine.html`](plan-machine.html) | **Latest interactive HTML proposal** — live 9-issue state-machine simulator (auto-loop to HITL quiescence, stuck-agent & fail-closed drills, batch clear releasing Wave 2), schema & CLI ↔ UI tables, synthesis ledger, and 4-phase rollout | `xk present docs/specs/plan-to-plan/plan-machine.html` |

---

## Earlier Drafts & Explorations (`drafts/`)

Archived for reference so they do not compete with the latest spec:

- [`drafts/spec-gemini.md`](drafts/spec-gemini.md) — Linear schema, tmux bindings, host cache, `/plan/$id` DAG route, Conductor integration
- [`drafts/spec-claude.md`](drafts/spec-claude.md) — Deterministic `sync` loop, Autopilot bridge, single human inbox, `## Result` handoffs, review cap
- [`drafts/specs-codex.md`](drafts/specs-codex.md) — Project authority presets, evidence-based Done rules, 15-min batch check-in, scope-limited replanning
- [`drafts/design-mock.html`](drafts/design-mock.html) — Interactive `/plan/$id` desktop + mobile visual mock (Phase 4 reference)
- [`drafts/overview.html`](drafts/overview.html), [`drafts/project-delegation.html`](drafts/project-delegation.html), [`drafts/review-claude.html`](drafts/review-claude.html), [`drafts/review.html`](drafts/review.html) — Earlier walkthroughs and design reviews
