# Plan Machine — Linear-Backed Human + AI Plan Execution in HexoKit

> **Status:** Canonical Spec (`[target]`) — unified synthesis incorporating the best of
> [`drafts/spec-gemini.md`](drafts/spec-gemini.md), [`drafts/spec-claude.md`](drafts/spec-claude.md), and
> [`drafts/specs-codex.md`](drafts/specs-codex.md), anchored to seven core principles.
>
> **Interactive Walkthrough:** [`plan-machine.html`](plan-machine.html) (`xk present docs/specs/plan-to-plan/plan-machine.html`)

---

## 1. Core Principles

This specification is built around seven non-negotiable invariants:

1. **One canonical place for plan state:** A single **Linear Project** holds the entire plan graph, current status, decisions, and handoff results. HexoKit stores **no** duplicate local plan database.
2. **Workspace is the HexoKit binding unit:** One designated HexoKit **Workspace** (tmux server) executes one Linear Project via `@rk_srv_plan_project=<slugId>`. Every spawned agent or charting tab links back to its piece via `@rk_win_plan_issue=<KEY>`.
3. **Plan pieces are Linear Issues:** Each unit of work or human decision/gate is a Linear Issue, wired with native Linear `blocks` / `is blocked by` relations.
4. **Deterministic state-machine passes:** One pass (`xk plan tick`) evaluates the full graph with **zero LLM calls** and partitions every open issue cleanly into **what AI is free to execute now** vs. **what is blocked on the human**.
5. **Event-driven loop until HITL quiescence:** Any AI task completing (or PR/check changing) triggers the next state-machine pass automatically — chaining through every unblocked AI wave until only human blockers (HITLs) remain, or the plan completes.
6. **Batch human clearing:** The human can step away for hours, return to one unified **Human Frontier / Clear Queue** ranked by downstream unlock impact, and sweep through individual blockers rapidly one card at a time — each cleared block immediately waking the loop to launch newly unlocked AI work. *(Batch clearing is fast sequential judgment, never blanket rubber-stamping.)*
7. **Explainability:** The system must always be able to explain **why** a piece of work is running, **why** it isn't running, and **what** would allow it to run next — surfaced uniformly across `xk plan show`, `GET /api/plans/{id}`, the Clear Queue, and `/plan/$id`.

### Component Glossary (Clear Boundaries)

| Component | Package / CLI | Role |
|---|---|---|
| **Plan Machine** | `internal/planmachine`, `xk plan` | **Project Scheduler** — reads Linear + GitHub + workspace state; decides readiness, `## Result` handoffs, and human gates/decisions. |
| **Autopilot** | `internal/autopilot`, `xk operator autopilot` | **Worker Executor** — creates worktrees, wires git ancestry, spawns/respawns agent tabs, and holds durable active-attempt bookkeeping in `<ws>.autopilot.yaml`. |
| **Operator** | `internal/operator`, `operatorloop` | **Workspace Coordinator** — runs scheduled checks, handles CI fixes / rebases / merges (within `auto_merge` authority), and hosts the operator chat. |

---

## 2. Ownership Split (Zero Split-Brain)

Each fact has exactly **one** authoritative owner. Killing or restarting `xk serve` loses no plan truth.

| Domain | Canonical Owner | Owns | Never Owns |
|---|---|---|---|
| **Plan State & Knowledge** | **Linear Project** | Project goal & policy (`Project.content`), Issues, `blocks` edges, Workflow States, `kind`/`repo`/`mode` labels, `## Result` comments, human edits from web/mobile | Tmux pane IDs, ephemeral agent ticks, local worktree paths |
| **Execution & Runtime Join** | **HexoKit Workspace** (`xk serve` + `tmux` + `operator` + `autopilot` + `hop`) | `@rk_srv_plan_project` workspace binding, `@rk_win_plan_issue` tab bindings, deterministic `xk plan tick` pass, in-memory Linear cache, worktrees, agent spawning/respawn, notifications | Authoritative plan graph (external Linear edits always win) |
| **Code & Integration Evidence** | **GitHub** | Branches, PRs, CI check status, review approvals, actual merges | Cross-repo plan DAG |

> **Critical rule from `spec-claude` & `specs-codex`:** Linear's native GitHub integration may update issue states for convenience, **but `xk plan tick` never trusts Linear state alone to prove code merged.** For `build` issues, the loop verifies PR and CI/merge evidence directly from GitHub.

---

## 3. Plan Schema in Linear

### 3.1 Project Overview (`Project.content`)

Each Linear Project carries a compact Markdown header (<2 KB) that every session and worker can read cheaply:

```markdown
## Goal
<1–2 sentences stating the desired outcome and how final success is verified>

## Policy
- **authority:** `explore` | `build` | `deliver`
- **merge_mode:** `cherry-pick-ladder` | `stacked-prs` | `merge-auto`
- **review_cap:** `3`
- **default_repo:** `<hop-name>`

## Decisions So Far
- [SHL-12: Navigation model](<url>) — Sidebar + Cmd+K; keep both in sync.

## Fog (Not Yet Scheduled)
- Coarse ideas not yet sharp enough to promote into Ready issues.

## Out of Scope
- Consciously excluded work.
```

### 3.2 Authority Presets (Set Once per Project)

Borrowed from `specs-codex.md`: the human grants authority once at the project level rather than micro-approving every individual agent task.

| Preset | AI May Do Without Asking | Always Requires Human Clearance (HITL) |
|---|---|---|
| **`explore`** | Run `research` and `prototype` issues in isolation | Any `build` implementation, PRs, merges |
| **`build`** *(default)* | `explore`, plus run `build` issues, open PRs, fix failing CI | Merging PRs, new external dependencies, public API breaks, prod deploys |
| **`deliver`** | `build`, plus auto-merge green PRs after required checks pass | Production deploys, spending, scope changes, explicit `gate` issues |

### 3.3 Plan Pieces (`kind` Label Group) — Single-Owner, No-`fab` Lock-In & 1-PR Leaf Rule

Every executable plan piece carries one label from Linear's mutually-exclusive `kind` group. Each issue has **one unambiguous actor** (`AI` or `Human`) and **one evidence-based completion rule** — eliminating half-AI / half-Human ambiguity:

| `kind` | Actor | PR Required? | `fab-kit` Required? | Done Evidence (Verified by `tick`) |
|---|---|---|---|---|
| **`build`** | **AI** | **Yes (1 PR)** | **Optional** | GitHub PR **merged** on GitHub *(under `stacked-prs`/`cherry-pick-ladder`, an open green PR can satisfy same-repo downstream edges, while merge still completes the issue)* |
| **`research`** | **AI** | **No** | **No** (`plain: true`) | `## Result` comment recorded (findings + remaining uncertainties) via `xk plan result <KEY>` and worker finished |
| **`prototype`** | **AI** | **No** *(optional)* | **No** (`plain: true`) | `## Result` comment linking runnable artifact/HTML (`xk present`) + try instructions, worker finished *(design choice is a separate downstream `decision` issue)* |
| **`decision`** | **Human** | **No** | **No** | Human-confirmed `## Result` comment stating the chosen option + rationale |
| **`gate`** | **Human** | **No** | **No** | Human explicitly clears the gate with a `## Result` confirmation |

**Three structural invariants:**
1. **Works with or without `fab-kit`:** `fab-kit` is purely an execution strategy inside a `build` tab, never the plan's completion engine. `xk plan tick` never reads `.fab-status.yaml` or checks `fab` stages. In repos without `fab/`, Autopilot natively spawns a plain coding agent that commits, pushes, and opens a PR; `research` and `prototype` always run with `plain: true` even inside `fab/` repos so they don't incur PR/intake ceremony.
2. **1 executable `build` leaf = 1 repo = 1 PR (Multi-PR via Linear Sub-Issues):** A deterministic state machine cannot tell whether a single issue with "1 to N PRs" is finished without an LLM guessing. Therefore:
   - **Known up front:** Large or multi-repo features are modeled as a **Linear Parent Issue** (container, not directly dispatched) with **`kind:build` Sub-Issues** — each leaf = 1 repo = 1 PR, wired with `blocks` edges. When all sub-issues reach `Done`, the parent completes.
   - **Discovered mid-flight:** If a `build` agent realizes an issue requires multiple PRs or another repo, it calls `xk plan propose` to create sub-issues in `Backlog` (with `blocks` edges) and escalates to `Needs Input` for human approval rather than spawning untracked PRs.
   - *(Optional single-repo exception: HexoKit's `xk skill change` integration-branch flow coordinates multiple workers internally into **one** integration PR, which still maps cleanly to 1 `build` leaf.)*
3. **At most 1 active tab per issue (0 tabs for routine human clears):**
   - `decision` and `gate` issues need **0 tabs** when their options are already known (either authored during plan creation or prepared by an upstream `research`/`prototype` issue's `## Result`). They get **1 on-demand tab** only if the human clicks **Chart in Tab** (`xk plan chart <KEY>`) to explore options interactively with an agent.
   - Running AI issues (`build`/`research`/`prototype`) hold **1 active workspace tab** (`@rk_win_plan_issue=<KEY>`).

Additional optional mutually-exclusive label groups (from `spec-gemini.md`):
- **`repo:<name>`** — resolved to a local git root via `internal/hop` (zero duplicate path config; falls back to workspace `@rk_srv_operator_root`).
- **`mode:<override>`** — optional per-issue override of project `merge_mode` (`merge-auto` | `stacked-prs` | `cherry-pick-ladder` | `plain`).

### 3.4 Stored Workflow States (Linear Defaults + Minimal Delta)

Out of the box, every Linear team ships with **6 default states**: `Backlog` (`backlog`), `Todo` (`unstarted`), `In Progress` (`started`), `Done` (`completed`), `Canceled` (`canceled`), and `Duplicate` (`canceled`).

Plan Machine uses **Linear's built-in states directly** and adds **only 1 custom state** (`Needs Input`, auto-provisioned by `xk plan init`, with a `needs-input` label fallback on unmodified teams) plus **1 optional state** (`In Review`, standard with Linear's GitHub integration):

| Linear State | Linear `type` | Out of the Box? | Meaning in Plan Machine |
|---|---|---|---|
| **`Backlog`** | `backlog` | Default | Draft, fog, paused, or AI-proposed (`xk plan propose`). Never dispatched by AI. |
| **`Todo`** *(or renamed **`Ready`**)* | `unstarted` | Default | Authorized to run as soon as all `blocks` prerequisites are satisfied. (`Todo` works natively — no rename required.) |
| **`Needs Input`** | `unstarted` *(amber)* | **+1 custom state** | **Explicit HITL Blocker** — unblocked `decision`/`gate`, escalated AI piece, dangling canceled blocker, authority exception, or upstream drift. Immediately visible in Linear web/mobile. |
| **`In Progress`** | `started` | Default | Claimed and actively running in a workspace tab (`@rk_win_plan_issue`). |
| **`In Review`** | `started` | Optional *(GitHub sync)* | AI produced its PR; awaiting CI checks or human review/merge *(visibility only — `tick` verifies GitHub directly)*. |
| **`Done`** | `completed` | Default | **Completed** — set only after `kind`-specific evidence is verified. Satisfies downstream `blocks` relations. |
| **`Canceled` / `Duplicate`** | `canceled` | Default | Dropped / superseded. **Fail-closed:** never satisfies downstream `blocks` relations. |

---

## 4. The State Machine

### 4.1 Computed Classification (Never Stored)

Readiness and human-attention are **derived fresh on every pass**, never manually maintained as extra flags. Every non-terminal issue lands in exactly one bucket:

| Computed Bucket | Condition | What Happens Next |
|---|---|---|
| **`AI_READY`** | AI-owned (`build`/`research`/`prototype`), state = `Ready`, all blockers satisfied per `merge_mode`, permitted by `authority`, under `review_cap` & worker slots | **Dispatched immediately** by `xk plan tick` |
| **`AI_RUNNING`** | State = `In Progress` (live tab/attempt) or `In Review` with CI active / auto-merge pending | Monitored; completion triggers next `tick` |
| **`HITL_ACTIONABLE`** | Any of: (a) unblocked `decision`/`gate`, (b) escalated AI issue in `Needs Input`, (c) `Canceled`-blocker dependent, (d) upstream `## Result` drift, (e) `In Review` PR needing human review/merge | Surfaced in **Human Clear Queue**, ranked by downstream unlock count |
| **`WAITING_CAPACITY`** | Logically `AI_READY`, but paused by `review_cap` (e.g., ≥3 unreviewed PRs) or worker concurrency limit | Held automatically; if `review_cap` is the sole bottleneck, called out at top of Human Inbox |
| **`BLOCKED`** | `Ready` or `Backlog`, waiting on unfinished upstream issues | Waits; labeled by root blocker (`blocked by AI` vs `blocked by Human`) |

### 4.2 Blocker Satisfaction Rules

| Upstream Blocker | Satisfies Downstream Edge When |
|---|---|
| `decision`, `gate`, `research`, `prototype` | **`Done`** (with `## Result` recorded) |
| Cross-repo `build` | **`Done`** (PR merged on GitHub) |
| Same-repo `build` under `merge-auto` | **`Done`** (PR merged on GitHub) |
| Same-repo `build` under `stacked-prs` or `cherry-pick-ladder` | **`In Review`** (PR open + CI green) or **`Done`** |
| Any **`Canceled`** blocker | **Never.** Dependent is moved to `Needs Input` (fail-closed) with a comment explaining the canceled edge. |

### 4.3 One Deterministic Pass: `xk plan tick`

`xk plan tick` is pure Go code with **zero LLM calls**. It is idempotent and crash-safe — killing it at any line and rerunning repairs state cleanly.

1. **Snapshot:** Read the Linear Project + issues + `blocks` edges (top-level `issues(filter: {project: ...})` query to stay well under Linear's 10,000 complexity cap), the workspace's Autopilot engine state, live tmux tabs (`@rk_win_plan_issue`), and GitHub PR/CI status for active `build` issues.
2. **Reconcile & Verify Evidence:**
   - `build` PR merged on GitHub → ensure `## Result` exists (fallback: PR title + URL + missing-summary note) → mark `Done`.
   - `build` PR open → ensure `In Review`; if `authority == deliver` and `auto_merge == true` and required checks are green → merge PR.
   - `build` PR closed without merge → move to `Needs Input` with 1-line diagnosis.
   - `research` / `prototype` tab exited/idled with a valid `## Result` comment → mark `Done`.
   - AI worker failed after Autopilot's 1 allowed respawn with no live worker pane → move to `Needs Input` with diagnosis and recommended recovery action.
   - **Crash-recovery claim repair:** Any `Ready` AI issue that already has a live/unfinished `plan-<key>` entry in `<ws>.autopilot.yaml` → repair Linear to `In Progress` without re-enqueueing.
   - **Orphan `In Progress` safeguard:** Any AI issue `In Progress` in Linear with **no** `plan-<key>` entry in `<ws>.autopilot.yaml`, **no** live `@rk_win_plan_issue` tab, and **no** open PR → escalate to `Needs Input` with an explicit diagnosis so it never hangs silently.
   - Any `Ready` / `In Progress` issue whose blocker is `Canceled` (including a rejected `gate`) → move to `Needs Input` (fail-closed).
   - Any started issue whose upstream `## Result` SHA-256 hash changed since dispatch → flag in `Needs Input` with old vs. new summary (Human chooses: `Continue` / `Restart` / `Cancel`).
3. **Promote Unblocked HITLs:**
   - Any `decision` or `gate` in `Ready` (or auto-promoted from `Backlog`) whose blockers are all `Done` → transition to `Needs Input`.
4. **Classify, Explain & Rank:**
   - Partition all open issues into the computed buckets (`AI_READY`, `AI_RUNNING`, `IN_REVIEW`, `HITL_ACTIONABLE`, `WAITING_CAPACITY`, `BLOCKED`, `CONTAINER`, `BACKLOG`, `DONE`, `CANCELED`).
   - Attach a structured **`explanation`** (`why`: why it is running or not running; `next_to_run`: the concrete event or action that allows it to run next) to every issue (Principle #7).
   - Compute `unlock_count` (total transitive downstream issues unblocked) for every `AI_READY` and `HITL_ACTIONABLE` issue. Sort highest-impact first.
5. **Dispatch Ready AI Work (Crash-Safe Autopilot-First Order):**
   - While worker slots are free and (`kind != build` or `open_unreviewed_prs < review_cap`):
     - Pop highest-impact `AI_READY` issue (skip if `plan-<key>` already exists).
     - Re-read Linear issue state to confirm it is still `Ready`.
     - Assemble the **Context Packet** (§ 6) and build an orthogonal Autopilot entry (§ 7.3) with `id: "plan-<key>"`, `depends_on: []`, `runner`, `deliverable`, `needs_code_from`, `stack_strategy`, `auto_merge`, `group`, and `upstream_result_hashes`.
     - **Persist locally FIRST:** Atomically write `plan-<key>` into `<ws>.autopilot.yaml` via Autopilot under its single-writer pass lock (`ErrQueueBusy` aborts cleanly without touching Linear).
     - **Mirror to Linear SECOND:** Transition Linear issue to `In Progress`, stamp `@rk_win_plan_issue=<KEY>`, and post the canonical tab URL comment. *(If the process dies between local persist and Linear write, the next tick sees `plan-<key>` in `.autopilot.yaml` and runs `ActionRepairClaim` with zero duplicate spawns.)*
6. **Notify & Quiesce:**
   - For each *newly* surfaced `HITL_ACTIONABLE` item, send one deduped `xk notify` (*"Needs you (3): SHL-14 blocks 4 tasks — …"*).
   - **Quiescence check:**
     - If `AI_RUNNING == 0` and `AI_READY == 0` and `HITL_ACTIONABLE > 0` → workspace rests in **HITL Quiescent** state (zero wasted tokens, zero polling spam).
     - If all non-canceled issues are `Done` → emit `plan-complete` and notify human for goal-level verification.

### 4.4 The Continuous Loop (What Wakes `xk plan tick`)

The loop never relies on a human remembering to re-run it:

| Trigger | Source | Latency |
|---|---|---|
| **AI worker finishes / stops / escalates** | Existing HexoKit operator/autopilot event hook → `xk operator wake` | Immediate (~seconds) |
| **GitHub PR opened / CI green / merged / closed** | Existing `prstatus` / operator check hook | Fast (existing check cadence) |
| **Human clears a block in HexoKit** | `xk plan clear` / `answer` / `approve` / Web Inbox `POST` → `xk operator wake` | Immediate |
| **Human edits directly in Linear (web/phone)** | Lightweight revision probe (`max(project.updatedAt, newest issue.updatedAt, newest comment.updatedAt)` in 1 cheap query — `project.updatedAt` alone does not move on issue/comment edits) | Next clock tick (e.g. 30–60s) |

**Result:** A single chain of `AI → AI → AI → HITL` runs hands-free across all three AI waves until it stops cleanly at the HITL.

---

## 5. Batch Human Clearing ("Clear All Blocks")

When the human returns after being away, they should not have to inspect 12 tmux tabs or hunt across Linear and GitHub. Everything requiring human judgment lives in **one queue**, sorted by `unlock_count` (highest downstream leverage first):

### 5.1 Pre-Packaged Blocker Card

Every item in the Human Clear Queue arrives pre-assembled with:
1. **Blocker Type:** `Decision`, `Gate`, `PR Review`, `Stuck Agent`, `Canceled Edge`, `Upstream Drift`, or `Scope Exception`.
2. **Impact Badge:** `Unlocks N downstream pieces` (showing which AI tasks start the moment you clear it).
3. **Decision Context:** The core question or error, upstream `## Result` summaries, evidence links (prototype URL, PR diff, failing check, or worker tab), and the **agent's recommended answer** (when available).
4. **Immediate Actions — Treating `decision` vs. `gate` Distinctly:**
   > **A decision produces information. A gate produces authorization.** Treat them differently — and never offer a blanket "Clear All" button that rubber-stamps approvals indiscriminately.

   | Kind | Human Action | Persistence in Linear (Write Order) | Effect on Downstream |
   |---|---|---|---|
   | **`decision`** *(Information)* | **Answer** | (1) Canonical `## Result` comment *(chosen option + rationale + invariants, SHA-256 hashed)* → (2) 1-line pointer under `## Decisions So Far` in `Project.content` → (3) Issue state → `Done` | Releases downstream work to implement the chosen answer (injecting full `## Result` into prompt) |
   | **`decision`** *(Information)* | **Drop** | `## Result` comment → Issue state → `Canceled` | Fail-closed: dependents pause in `Needs Input` |
   | **`gate`** *(Authorization)* | **Approve** | `## Result` comment *(grant scope & bounds)* → Issue state → `Done` | Releases dependent work (injecting grant bounds into prompt) |
   | **`gate`** *(Authorization)* | **Reject / Deny** | `## Result` comment *(denial reason)* → Issue state → **`Canceled`** *(never `Done`!)* | **Fail-closed:** dependent work is held in `Needs Input` for replanning or cancellation |
   | **Either** | **Skip** | No writes | Leaves item in `Needs Input`; advances to next card |

   - **Write crash safety:** Because `## Result` (and `Project.content` for decisions) is written *before* the state transition to `Done`/`Canceled`, a crash mid-write leaves the issue open in `Needs Input` and retrying is idempotent with no duplicate comment. `POST …/answer` accepts `decision` and `gate` only (`409` on AI-owned issues); `POST …/state` cannot manually force `Done`, `In Progress`, or `In Review`.
   - **PR Review / Stuck Agent / Exception:** Merge/request changes on GitHub, retry escalated item (`xk plan retry <KEY>`), or cancel.
   - **Need to talk it out? (`Chart in Tab`):** Spawns/focuses a workspace tab stamped `@rk_win_plan_issue=<KEY>` preloaded with the Project Map + upstream results + `xk skill plan`. The agent explores options and drafts the `## Result` for human confirmation (never auto-closing an issue).

### 5.2 Where Options Come From & CLI ↔ HexoKit UI Mapping

A human blocker does **not** need an agent to run on the decision ticket itself before you can see options:
- **Path A (0 tabs — pre-authored):** Simple gates or choices already have their question and options written during plan creation (e.g., *"Approve adding dependency X?"*).
- **Path B (0 tabs on the decision — prepared upstream):** An upstream `research` or `prototype` AI issue already ran in its own tab and wrote its findings, artifact links, and recommended option into its `## Result` comment — which is pulled straight onto the downstream `decision` card.
- **Path C (1 on-demand tab — interactive exploration):** When options are genuinely unclear or you want to debate tradeoffs, click **Chart in Tab** to spin up a live agent tab.

| CLI Verb | HexoKit Workspace UI Equivalent | Behavior |
|---|---|---|
| `xk plan inbox` | **`Plan · Needs You (N)` pill** in the bound workspace sidebar/header | Always-visible count badge (`amber` when `N > 0`, `green` when `0`); clicking opens the Clear Queue drawer. |
| `xk plan clear` | **Workspace "Clear Queue" Drawer** *(desktop side-drawer / 375px mobile full-screen sheet)* | Stepped 1-card-at-a-time view (`1 of N`, sorted by `unlock_count`) with option pills, custom text input, **Save & Next**, and **Skip**. Lives inside the existing workspace route (Constitution IV compliant). |
| `xk plan chart <KEY>` | **"Chart in Tab" button** on any blocker card (`POST /api/plans/{id}/issues/{key}/chart`) | Focuses the existing `@rk_win_plan_issue=<KEY>` tab if live, or spawns a new workspace tab preloaded with Project Map + issue + upstream `## Result`s and switches focus to it. |

### 5.3 Immediate Wave Release During Clearing

- **Streaming Clear (default):** Each time you clear blocker #1 (via CLI or UI **Save & Next**), `xk plan tick` fires asynchronously in the background. By the time you finish clearing blockers #2, #3, and #4, the AI agents unlocked by #1 are already spawned and working.
- **Linear Web / Mobile Compatibility:** Answering a `decision` or moving a `gate` to `Done` directly in Linear's native mobile/web app is picked up on the next lightweight revision probe (`max(project.updatedAt, newest issue.updatedAt, newest comment.updatedAt)`) and wakes the same loop.

---

## 6. Passing Results Forward & Mid-Flight Safety

### 6.1 The `## Result` Handoff Contract

Long plans fail when downstream agents lack the exact conclusions of upstream steps. Every completed issue records one concise comment beginning with `## Result` (target: <10 lines):

```markdown
## Result
- **Outcome:** Chose sidebar + Cmd+K workspace switching (PR #412 / prototype v2).
- **Invariants for downstream:** Keyboard shortcut `Cmd+K` must stay bound globally; workspace badge reads `@rk_srv_plan_project`.
- **Surprises / Caveats:** Mobile viewport collapses sidebar into bottom sheet at <768px.
```

When `xk plan tick` dispatches a downstream AI issue, its prompt contains — in exact order:
1. **Plan Goal & Policy** (`Project.content` `## Goal` + active `authority` & `merge_mode`)
2. **This Issue's Brief** (title, description, target `repo`)
3. **Direct Upstream `## Result` Comments** (only direct `is blocked by` predecessors — keeping context focused; if a step needs something further back, the DAG is missing an edge)
4. **Completion & Handoff Rule** (the exact evidence required + instruction to post a `## Result` comment before finishing)

### 6.2 Safe Mid-Flight Changes

- **Agents propose, humans authorize:** `xk plan propose` creates new issues in **`Backlog`** only. They never auto-dispatch until the human promotes them to `Ready`.
- **Changed upstream answers never silently corrupt running work:** `tick` stores a hash of each direct upstream `## Result` on the autopilot attempt record. If a human edits an upstream `## Result` after a dependent started, `tick` flags that dependent in `Needs Input` (showing old vs. new result) while leaving unrelated parallel branches untouched.
- **Scope-limited replanning:** If a `research` or `build` step invalidates an assumption, only its downstream subgraph pauses (`Needs Input` / `Backlog`); independent branches keep moving.

---

## 7. HexoKit Integration & CLI Surface

### 7.1 Tmux Bindings & Auth

- **Workspace binding:** `tmux set-option -s @rk_srv_plan_project <slugId>`
- **Tab binding:** `tmux set-option -w @rk_win_plan_issue <KEY>`
- **Auth:** `LINEAR_API_KEY` env var (primary), with `$XDG_STATE_HOME/hexokit/linear-key` (`0600`) fallback for headless daemon autostart. Never stored in `config.yaml`.
- **Host-level cache:** One in-memory Linear cache inside `xk serve` shared across all workspaces and viewers; zero webhooks; deduplicated by Project ID.

### 7.2 `xk plan` CLI (Universal Across All Agent Harnesses)

All verbs support `--json` (`{"ok":true,"result":...}`):

| Command | Purpose |
|---|---|
| `xk plan auth [status\|set\|clear]` | Manage Linear API key without exposing secret |
| `xk plan init [--team <KEY>]` | Verify or provision the `Needs Input` state and `kind`/`repo` label groups on a Linear team |
| `xk plan bind <project-id> [-L <ws>]` / `unbind` | Bind or unbind a workspace (`@rk_srv_plan_project`) |
| `xk plan show [<project-id>]` | Print Goal, Policy, and grouped state-machine view (`AI Ready`, `Running`, `Needs You`, `Blocked`, `Done`) |
| `xk plan tick [<project-id>] [--dry-run]` | Run one deterministic state-machine pass (or preview transitions/dispatches) |
| `xk plan inbox [<project-id>]` | List all `HITL_ACTIONABLE` blockers ranked by `unlock_count` |
| `xk plan clear [<project-id>]` | Interactive sequential sweep to clear all human blockers |
| `xk plan answer <KEY> "<result>"` | Record human `## Result` on a `decision` (updates Map) or approve a `gate`, mark `Done`, wake loop |
| `xk plan reject <KEY> "<reason>"` | Deny a `gate` (or drop a `decision`): writes `## Result`, marks `Canceled` (fail-closed on dependents), wakes loop |
| `xk plan retry <KEY>` | Clear stale escalated `plan-<key>` Autopilot item and re-ready an escalated issue for dispatch |
| `xk plan policy [<project-id>] [--merge-mode ...] [--authority ...] [--review-cap ...]` | Update `Project.content ## Policy`, announce `event: plans` over `/ws/state`, and wake bound workspaces |
| `xk plan result <KEY> "<summary>"` | Used by `research`/`prototype` AI workers to post `## Result` and wake `tick` |
| `xk plan chart <KEY>` | Spawn/focus a workspace tab (`@rk_win_plan_issue=<KEY>`) preloaded to resolve a tricky blocker |
| `xk plan propose <project-id> ...` | Create a draft issue or sub-issue in `Backlog` for human triage |
| `xk plan issue show\|create\|state\|comment\|block\|unblock` | Low-level node/edge operations for scripts and charting agents |

### 7.3 Orthogonal Execution Contract (`Plan Machine → Autopilot`)

Every key passed from Plan Machine to Autopilot (`autopilot.Entry`) controls **one independent axis** — zero overloading between scheduling, git ancestry, agent workflow, deliverable type, and merge authority:

| Dimension | Key | Valid Values | Contract |
|---|---|---|---|
| **Identity** | `id` | `"plan-shl-12"` | Deterministic attempt ID (idempotent claim key across crashes/retries) |
| **Target** | `repo` | `"/abs/path"` | Local git root resolved via `internal/hop` |
| **Work** | `task` *(or `change`)* | string | Context packet prompt (or existing `fab` change) |
| **Agent workflow** | `runner` | `"fab"` \| `"plain"` | How the agent works inside the tab (`/fab-new` vs raw prompt) — replaces overloaded `plain` |
| **Deliverable** | `deliverable` | `"pr"` \| `"result"` | `"pr"` = GitHub PR required & tracked; `"result"` = **no** draft-PR prompt suffix and **no** `gh pr view` completion check (finishes when pane exits/idles; Plan Machine verifies `## Result`) |
| **Scheduling barrier** | `depends_on` | `[]string` | Pure start-order wait inside Autopilot (`[]` when Plan Machine schedules; standalone Operator queues keep using it unchanged) |
| **Target base** | `base` | `"main"` *(default)* | Target integration branch the worktree starts from and PRs target |
| **Unmerged code input** | `needs_code_from` | `[]string` *(branch refs)* | Open predecessor branch refs whose unmerged commits this worktree needs (empty when waiting for merge). At spawn, Autopilot checks `git merge-base --is-ancestor origin/<ref> origin/<base>` and skips any ref already merged. |
| **Code inheritance** | `stack_strategy` | `"none"` \| `"stacked"` \| `"cherry-pick"` | How `needs_code_from` is applied: `"none"` requires empty; `"stacked"` allows at most **1** ref (cuts from & targets PR at that branch); `"cherry-pick"` applies **1..N** refs onto `base` (supports diamond DAGs) |
| **Merge authority** | `auto_merge` | `bool` | `false` (`authority: build`) = Operator watches CI/conflicts and **never merges without human word**; `true` (`authority: deliver`) = Operator auto-merges green non-draft PRs |
| **Landing session** | `group` | `"hexokit"` | Tmux session on the target workspace (`EnsureSessionOnServer` auto-creates if absent; never derived from daemon's own `$TMUX` session) |

- **Backwards-compatible mapping for standalone `xk operator autopilot queue` callers:** legacy `plain: true` maps to `runner: "plain", deliverable: "pr"`; `--mode merge-auto` → `stack_strategy: "none", auto_merge: true`; `--mode stacked-prs` → `stack_strategy: "stacked", auto_merge: false`; `--mode cherry-pick-ladder` → `stack_strategy: "cherry-pick", auto_merge: false`.
- **Realtime transport:** Plan updates broadcast payload-free `event: plans` invalidations over **`/ws/state`** (clients refetch via `GET /api/plans/{id}`).
- Workspaces **without** `@rk_srv_plan_project` keep their existing local `.autopilot.yaml` behavior unchanged.

---

## 8. Synthesis: What Was Borrowed & What Was Cut

| Dimension | Borrowed From | Deliberate Simplification / Cut |
|---|---|---|
| Linear Project = plan, Issues = pieces, `blocks` = edges, `@rk_srv_plan_project` / `@rk_win_plan_issue`, `hop`, host cache, fail-closed `Canceled` | `spec-gemini.md` | Deferred full `/plan/$id` pan/zoom DAG route & Conductor integration to Phase 4; stopped trusting Linear's GitHub webhook alone for merge truth |
| Pure deterministic `tick` loop (zero LLM), reuse existing Autopilot (`depends_on: []`), `## Result` handoff, single ranked Human Inbox, `review_cap`, `propose` → `Backlog`, changed-answer drift flag | `spec-claude.md` | Upgraded `inbox` into an active **Batch Clear** workflow (`xk plan clear` + Workspace Drawer) and added project-level authority presets |
| Evidence-based completion rules, single-owner `prototype` vs `decision` split, project `authority` presets (`Explore`/`Build`/`Deliver`), 15-min batch check-in UX, scope-limited replanning | `specs-codex.md` | Grounded directly in Linear's native schema + HexoKit tmux/Autopilot primitives instead of abstract new concepts/storage layers |

---

## 9. Phased Delivery Plan

| Phase | Scope | Exit Test |
|---|---|---|
| **Phase 1 — The State Machine** | `internal/linear` client + auth + host cache, `@rk_srv_plan_project` / `@rk_win_plan_issue`, `xk plan bind\|show\|tick`, Autopilot bridge (`depends_on: []`), `## Result` handoff, event wakes on worker/PR completion | A 5-issue AI plan (`research` → `build` → `build`) chains end-to-end across multiple passes without human intervention and survives a mid-run daemon restart with zero duplicate spawns. |
| **Phase 2 — Batch Human Clearing** | `xk plan inbox\|clear\|answer\|chart`, deduped `xk notify`, Workspace **"Needs You"** drawer (desktop + mobile) with streaming background `tick` | Run a mixed AI + Human plan until **HITL Quiescence**. Return, clear 3 blockers in <5 minutes from the Clear Queue, and observe the next AI wave auto-dispatch immediately. |
| **Phase 3 — Guardrails & Adaptation** | `authority` presets (`explore`/`build`/`deliver`), `review_cap` backpressure, `xk plan propose` (`Backlog`), upstream `## Result` drift detection, `xk skill plan` charting skill | Edit an upstream decision after a dependent started → only that dependent pauses in `Needs Input` while parallel work continues; unreviewed PRs pause dispatch cleanly at cap. |
| **Phase 4 — Visual Graph & Fleet Scale** | Dedicated `/plan/$id` live topological DAG route (building on `drafts/design-mock.html` + Constitution IV amendment) and `xk conductor` Linear plan orchestration | Added only once Phases 1–3 prove the core loop on real multi-week plans. |
