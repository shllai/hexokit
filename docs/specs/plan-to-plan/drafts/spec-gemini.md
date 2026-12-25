# Plan to Plan — Linear-Backed Plan Graphs in HexoKit

> First-class support for large, multi-session, multi-repo projects in HexoKit: a live
> **Linear Project DAG** where human charting (`decision`, `prototype`, `gate`) and autonomous
> Autopilot execution (`build`, `research`) run **in parallel**, rendered on a dedicated
> zero-local-state `/plan/$id` route and orchestrated at the workspace level via tmux.
> Everything here is **[target]** — nothing is implemented yet.
>
> Index & companions: [`index.md`](index.md) (folder map & live issue snapshot),
> [`design-mock.html`](design-mock.html) (interactive desktop + mobile UI mock for `SHL-5`),
> [`overview.html`](overview.html) (visual spec & architecture walkthrough),
> [`../architecture.md`](../architecture.md), [`../api.md`](../api.md),
> [`../mcp.md`](../mcp.md).
> Live dogfooding project on Linear: https://linear.app/shllai/project/plan-to-plan-573761b6c268/overview (`573761b6c268`).

---

## 1. Problem & Mental Model

`fab-kit` is a strong building block for a **single change** (one unit of work inside one repo and one bounded context window). Scaling above a single change using monolithic Markdown files (`fab/plans/sahil/*.md`) hits five structural limits:

1. **Discovery and execution are fused into one static document.** Large projects that need multiple sessions of research, visual prototyping, and design decisions bloat into 30–50 KB files or fall into waterfall ("planmaxxing").
2. **One-way handoff to Autopilot.** Once queued into `<slug>.autopilot.yaml`, the plan Markdown goes stale; live state fragments across static Markdown, `$XDG_STATE_HOME` autopilot files, tmux, and GitHub PRs.
3. **Sequential charting blocks shipping.** Pure multi-session planning tools (e.g. `wayfinder`) require clearing the entire decision map before building anything; early settled slices sit idle while later fog is still being discussed.
4. **No live DAG visibility or mid-flight steering.** Answering "where are we right now, what is blocked on me vs. running autonomously?" requires reading multiple tools and text files.
5. **Repo-local plans break across worktrees and multi-repo efforts.** A plan spanning `gig` + `fab-kit` + `hexokit` across laptop and remote hosts diverges across git worktrees and pollutes git history if committed.

### Core Invariant: Parallel Charting + Execution on One Live Graph

- **A Plan is a Linear Project.** **Each Node is a Linear Issue.** **Each Dependency is a native Linear `blocks` / `is blocked by` relation.**
- **Charting and Execution overlap continuously on the same graph:**
  - **Agent Frontier (`Ready`, unblocked):** Autopilot spawns worktrees and tabs for `build` / `research` nodes automatically as their blockers clear.
  - **Human Frontier (`Needs Input`, unblocked):** In parallel, the human resolves `decision`, `prototype`, and `gate` nodes (and any escalated builds), graduating fog into newly specified downstream nodes.
- **Zero local plan database (Constitution II):** HexoKit stores **no** local copy of the plan graph. Linear owns plan truth; tmux owns workspace/tab runtime bindings; GitHub owns PR/CI truth. Killing or restarting the daemon loses nothing.

---

## 2. Ownership Split & Persistence

| Layer | Owner | Owns | Never Owns |
|---|---|---|---|
| **Plan Truth** | **Linear** | Project Overview Map (`content`), Issues, `blocks` relations, Workflow States, Label Groups (`kind`, `repo`, `mode`), decision comments, human edits from web/mobile | Live tmux pane IDs, ephemeral agent `working`/`waiting` ticks, worktree paths |
| **Runtime Join & Orchestration** | **HexoKit Daemon** (`xk serve` + `tmux` + `hop` + `autopilot`) | `@rk_srv_plan_project` & `@rk_win_plan_issue` tmux bindings, in-memory host-level Linear cache, `hop` repo path resolution, Autopilot spawn/pass locks, SSE fan-out | Authoritative plan state (external Linear writes always win) |
| **Code & PR Lifecycle** | **GitHub + Agents** (`xk plan`, `fab-kit`, plain agents) | Branches, worktrees, GitHub PRs, CI checks, Linear ↔ GitHub native PR state sync (`In Review`, `Done`), `docs/memory/` hydration | Cross-repo plan graph |

### Where Knowledge Lives (Zero Duplication)

| Artifact | Canonical Home | Rule |
|---|---|---|
| **In-flight decisions & Q&A** | Linear `decision` / `prototype` issue resolution comment | Full rationale, chosen option, and rejected alternatives live on the ticket; shared across repos, worktrees, hosts, and phone. |
| **Project Map (low-res index)** | Linear Project Overview (`content`) | Slim ~1–2 KB index loaded at session start: `## Destination`, `## Defaults`, `## Decisions So Far` (1-line gist + issue link), `## Fog (Not Yet Specified)`, `## Out of Scope`. |
| **Visual prototypes** | `docs/specs/<plan>/` or `docs/wiki/*-studies.html` | Git-tracked self-contained HTML opened via `xk present`; the `prototype` Linear ticket links the file and records the locked choice. |
| **Subsystem design intent** | `docs/specs/` | Written only when a subsystem warrants lasting pre-implementation architectural intent (like this spec). Tactical choices stay in Linear. |
| **Shipped codebase truth** | `docs/memory/` | Hydrated automatically by `fab-kit` (`hydrate`) as `build` slices land — future plans read repo memory, not old Linear tickets. |

---

## 3. Canonical Linear Schema (`SHL-2`)

### 3.1 Workflow States

Minimal delta on standard Linear team states (1 custom state added, `Todo` renamed to `Ready`; `internal/linear` also accepts standard `Todo` as an alias for `Ready` so any Linear team works out of the box):

| State | Linear Type | Frontier / Meaning | Who Moves Into It |
|---|---|---|---|
| **`Backlog`** | `backlog` | Fog / sketched / parked / paused. Autopilot ignores completely. | Human or charting agent |
| **`Needs Input`** | `unstarted` *(amber)* | **Human Frontier.** Unblocked HITL node (`decision`/`prototype`/`gate`), or an escalated / failed-closed `build`/`research`. | Autopilot (auto-promotion or escalation) or charting agent |
| **`Ready`** *(alias `Todo`)* | `unstarted` *(blue)* | **Autopilot Frontier.** Greenlit `build`/`research`. Autopilot spawns once blockers are satisfied. | Human or charting agent |
| **`In Progress`** | `started` | Active work — live tab carrying `@rk_win_plan_issue`. | Autopilot on spawn, or HexoKit "Chart in tab" |
| **`In Review`** | `started` | PR open (for `build`) or prototype ready for sign-off. | Linear ↔ GitHub native PR sync (or prototype agent) |
| **`Done`** | `completed` | Merged / decided / gate cleared. Satisfies all downstream blockers. | Linear ↔ GitHub native PR sync / charting agent / Human ("Mark Done") |
| **`Canceled` / `Duplicate`** | `canceled` | Out of scope / superseded. Off-frontier. | Human or charting agent |

### 3.2 Mutually-Exclusive Label Groups

Linear's native label groups (`isGroup: true`) enforce at-most-one label per group automatically:

- **`kind`** *(required — 1 per plan issue)*:
  - `decision` *(HITL)* — architectural/design question resolved with the human
  - `prototype` *(HITL)* — interactive/visual design study or spike for human choice
  - `research` *(AFK)* — investigation producing findings that unblock a `decision`
  - `build` *(AFK)* — code implementation unit producing a GitHub PR
  - `gate` *(HITL)* — manual human checkpoint (e.g. tag release, provision secret, cutover)
- **`repo`** *(optional — maps 1:1 to `hop` repo names)*:
  - e.g. `hexokit`, `fab-kit`, `gig`, `wt`, `shll-cli`
  - Resolved to a local git root through `internal/hop` (Constitution III — zero duplicate repo path config). Falls back to the bound workspace's `@rk_srv_operator_root` when omitted.
- **`mode`** *(optional per-node override; inherits project default otherwise)*:
  - `merge-auto` | `stacked-prs` | `cherry-pick-ladder` | `integration-branch` | `plain`

### 3.3 Project Overview Map (`Project.content`)

Every plan project carries a structured, low-res Markdown Map in `Project.content`:

```markdown
## Destination
<1–2 lines naming what done looks like>

## Defaults
- **default_repo:** `<hop-name>`
- **merge_mode:** `stacked-prs` | `merge-auto` | `cherry-pick-ladder`

## Decisions So Far
- [<KEY>: <Title>](<url>): <one-line gist of the locked answer>

## Fog (Not Yet Specified)
- <coarse area not sharp enough to ticket yet>

## Out of Scope
- <consciously excluded work>
```

---

## 4. Auth, Host-Level Sync & Multi-Host Ownership (`SHL-3`)

### 4.1 Credential Resolution

Universal across CLI, interactive agent harnesses, and daemon autostart:

1. **`LINEAR_API_KEY` environment variable** *(primary, wins when set)*
2. **`$XDG_STATE_HOME/hexokit/linear-key`** *(optional `0600` fallback when `LINEAR_API_KEY` is unset, e.g. headless `LaunchAgent` / `systemd --user` daemon autostart that does not inherit `.zshrc`; settable via `xk plan auth` or Settings write-only input)*

Secrets MUST NEVER be written to `~/.config/hexokit/config.yaml` (dotfiles-managed; Constitution II).

### 4.2 Host-Level Poller & Cache (No Webhooks)

Modeled directly on `internal/prstatus`:

- **One shared host-level Linear poller/cache inside `xk serve`** serves all bound workspaces and all open `/plan/$id` SSE viewers on that host.
- **Zero webhook dependency** — works identically behind NAT on laptops and remote hosts.
- **Bounded scaling:** Polling deduplicates by Linear Project ID at the host level. Having 10 tmux servers on one host does not multiply requests; when no project is bound or viewed, request rate is **0**.
- **Refresh triggers:**
  - Active `/plan/$id` SSE viewer connected → periodic host poll (15–30s) + instant re-fetch on any HexoKit `POST` mutation + manual `Refresh` action.
  - Bound workspace (`@rk_srv_plan_project`) with no UI viewer → refreshed on `operator.Check` cadence.
- **Query complexity budget:** Linear enforces a **10,000 query complexity cap**. `internal/linear` MUST split team schema reads (workflow states + label groups, cached 5–10m in memory, invalidated on write) from project graph reads (bounded pagination: `issues(first: 100)`, `relations(first: 20)`, `labels(first: 10)`).
- **In-memory only (Constitution II):** Cache lives only in daemon memory; daemon restart rebuilds cleanly from Linear on demand.

### 4.3 Multi-Host Ownership

- The same personal `LINEAR_API_KEY` works on every host (`laptop`, `aws-01`, `aws-02`).
- Any host can render `/plan/$id` and run interactive charting sessions.
- **Only a host running a workspace with `@rk_srv_plan_project=<project-id>` runs Autopilot for that plan.**
- **Claim-before-spawn guard:** Before spawning any `Ready` issue, Autopilot re-reads the issue state from Linear, verifies it is still `Ready`, transitions it to `In Progress`, and posts the canonical HexoKit tab URL comment — preventing duplicate spawns even if two hosts ever bound the same project.

---

## 5. Tmux Bindings & Universal `xk plan` CLI

### 5.1 Scoped Tmux Options

Registered per HexoKit's `@rk_<scope>_<name>` convention (`docs/memory/hexokit/tmux-sessions.md`):

| Option | Scope | Value | Purpose |
|---|---|---|---|
| `@rk_srv_plan_project` | Server (`set -s`) | Linear project `slugId` (e.g. `573761b6c268`) | Binds a workspace to a Linear Project for workspace-level Autopilot orchestration & sidebar `Plan` chip |
| `@rk_win_plan_issue` | Window (`-w`) | Linear issue identifier (e.g. `SHL-6`) | Links a live terminal tab (Autopilot build/research OR human charting session) back to its Plan Graph node |

### 5.2 `xk plan` CLI (`SHL-6`)

Exposing one Go CLI over `internal/linear` gives **every** agent CLI (`claude`, `codex`, `pi`, `gemini`, `opencode`) identical Plan Graph access with zero per-harness MCP configuration. All verbs support the shared `--json` envelope (`{"ok":true,"result":…}`):

- `xk plan auth [status | set | clear]` — inspect auth source (`env` / `file` / `none`, never printing the key) or manage the state-home fallback key
- `xk plan list` — list accessible Linear projects (with local workspace binding status)
- `xk plan show <id>` — show Project Overview Map, nodes, edges, and bound workspace
- `xk plan frontier <id>` — list **Human Frontier** (`Needs Input`, unblocked) and **Agent Frontier** (`Ready`, unblocked)
- `xk plan bind <id> [-L <server>]` / `xk plan unbind [-L <server>]` — set/clear `@rk_srv_plan_project`
- `xk plan issue show|create|state|comment|block|unblock …` — node and edge mutations
- `xk plan map update <id> …` — append to `## Decisions So Far` or edit `## Fog` cleanly
- `xk doctor` — adds a Linear auth/reachability diagnostic row

### 5.3 Charting Skill (`xk skill plan`, `SHL-7`)

Static topic page (`docs/site/skill/plan.md`, pinned by `TestSkillTopicCommandsResolve`) teaching any agent CLI two modes over `xk plan`:

1. **Chart a new project:** pin Destination → breadth-first grill → seed Project Overview Map + initial Wave 0 tickets + wire `blocks` edges → optionally launch `research` nodes.
2. **Work the Human Frontier (1 decision per session):** load slim Project Overview Map → claim 1 `decision` or `prototype` issue (`In Progress`) → grill / build interactive study → post Resolution comment → append 1-line pointer to `## Decisions So Far` → graduate cleared fog into new issues + edges → mark `Done`.

---

## 6. Autopilot ↔ Linear Orchestration (`SHL-4`, `SHL-10`)

When a workspace carries `@rk_srv_plan_project=<id>`, `operator.Check` and `autopilot.Step` read the Linear Project frontier directly from the host-level cache (workspaces without `@rk_srv_plan_project` keep their existing local `.autopilot.yaml` behavior unchanged).

### 6.1 Blocker Satisfaction (`blocks` edges)

Follow the project's (or node's `mode:*` override) **`merge_mode`**:

| Blocker Kind / Context | Satisfied When Blocker Is |
|---|---|
| `decision`, `prototype`, `research`, `gate` | **`Done`** |
| Cross-repo `build` | **`Done`** |
| Same-repo `build` under `merge-auto` | **`Done`** |
| Same-repo `build` under `stacked-prs` or `cherry-pick-ladder` | **`In Review`** or **`Done`** (PR open → stack on blocker's branch) |

### 6.2 Pure GitHub PR ↔ Linear Lifecycle (Decoupled from `fab` Stages)

Plan-to-Plan MUST NOT couple to `fab-kit`'s internal pipeline stages (`intake`, `apply`, `review`, `hydrate`, `ship`). `build` nodes work identically whether built with `fab-kit`, a plain agent, or a human:

1. **On spawn (`Ready` → `In Progress`):**
   - Resolve target repo via `repo:<name>` label → `internal/hop` (fallback `@rk_srv_operator_root`).
   - Re-read issue state (claim guard), move issue to **`In Progress`**, and post a comment containing the **canonical HexoKit tab URL** (`https://<host>/<ws>/<N>`).
   - Stamp `@rk_win_plan_issue=<KEY>` on the spawned window.
   - Include `<KEY>` (`SHL-N`) in the branch/worktree context and spawn prompt (and pass `<KEY>` to `fab status add-issue` when in a fab repo) so any opened GitHub PR links to Linear automatically.
2. **Once PR opens & merges (`In Review` → `Done`):**
   - **Linear's native GitHub PR integration owns `In Review` (PR open) and `Done` (PR merged) automatically.** HexoKit does not fight or race it.
3. **On escalation / double-death:**
   - HexoKit moves the issue to **`Needs Input`**, posts a concise escalation comment, and fires one deduped `xk notify`.

### 6.3 HITL Auto-Promotion & Fail-Closed Guard

- **HITL Auto-Promotion:** When every blocker of a `Backlog` HITL node (`decision`, `prototype`, `gate`) reaches `Done`, Autopilot automatically moves the node to **`Needs Input`** and sends one deduped `xk notify` (*"Unblocked for you: SHL-N …"*).
- **Dangling `Canceled` Blocker (Fail Closed):** If a `Ready` node has a `blocked by` edge pointing at a `Canceled` (or `Duplicate`) issue, Autopilot MUST NOT auto-spawn it — instead it moves the dependent to **`Needs Input`** with a comment explaining that its blocker was canceled so the human can remove the edge or adjust scope.

---

## 7. Backend Plan API, SSE & MCP (`SHL-8`)

Uniform HTTP verb contract (Constitution IX: `GET` for reads, `POST` for all mutations):

- `GET /api/plans` — list Linear projects with bound workspace info & frontier counts
- `GET /api/plans/{id}` — live runtime join for `/plan/$id`:
  - Linear Project Map (`content`), nodes, `blocks` edges, labels, states
  - Bound workspace (`@rk_srv_plan_project` match) & live tmux tabs (`@rk_win_plan_issue` matches → agent state `working`/`waiting`/`idle`, canonical tab URL)
  - Live `prstatus` PR/CI attachments for linked issues
  - Resolved `hop` repo roots & availability warnings
- `POST /api/plans/{id}/refresh` — force host-cache refresh from Linear
- `POST /api/plans/{id}/bind` — bind/unbind workspace (`@rk_srv_plan_project`)
- `POST /api/plans/{id}/issues/{key}/state` — transition state (e.g. `Mark Done` on a `gate`, `Ready ↔ Backlog` pause/unpause)
- `POST /api/plans/{id}/issues/{key}/chart` — spawn (or focus existing) interactive charting tab stamped with `@rk_win_plan_issue=<key>` and seeded with `xk skill plan` + Project Map + issue
- **SSE (`event: plans`)** — pushes lightweight invalidations when the host Linear cache or bound tab/PR overlays change.
- **MCP (`xk mcp`)** — allowlisted `plan_list`, `plan_show`, `plan_frontier`, `plan_bind`, `plan_issue_*` tools for remote and Conductor callers.

---

## 8. Frontend `/plan/$id` Contract (`SHL-5`, `SHL-9`)

Visual reference: **[`design-mock.html`](design-mock.html)**.

- **Constitution IV Amendment:** Add `/plan/$id` to the fixed route set (`/`, `/$server`, `/$server/$window`, `/board/$name`, `/plan/$id`).
- **Desktop Layout:**
  - Row 2 header: `Plan: <Project Name>`, bound workspace chip (`@rk_srv_plan_project` or `Bind Workspace`), active `merge_mode` chip, **`☰ Map`** collapsible drawer toggle (renders `Project.content`), and **`Linear ↗`** link.
  - **Pinned Frontier Strip:** filter/focus counts (`All`, `Needs Input`, `Active`, `Ready`, `In Review`, `Backlog`, `Done`) + Human/AI frontier summary.
  - **Left-to-Right Topological DAG Canvas:** pan, zoom, Fit-to-view; `blocks` edges styled by satisfaction state (green = `Done`, dashed cyan = satisfied at `In Review` under `stacked-prs`/`cherry-pick-ladder`, muted = pending); node cards show `KEY`, state chip, title, `kind`, `repo`, live pulsing tmux tab badge, and PR/CI pill.
  - **Right-Side Inspector Drawer (keeps DAG visible):** full description, readiness summary under active `merge_mode`, clickable `Blocked By` / `Blocks` jump chips, resolution comment, and contextual primary actions (`Chart in tab`, `Mark Gate Done`, `Jump to tab`, `Open PR`, `Ready ↔ Backlog`, `Open in Linear`).
- **Navigation Hooks (Constitution IV + V):**
  - Sidebar: compact `◈ Plan: <name>` chip with live `Needs Input` count inside any bound workspace header.
  - Host Overview (`/`): `PLANS (LINEAR)` tile section showing bound + active Linear projects.
  - Command Palette (`Cmd+K`): `Plan: Open bound plan`, `Plan: Open…`, `Plan: Refresh from Linear`.
  - Direct URL: `/plan/<slugId>`.
- **Mobile (375px):**
  - Defaults to a **Frontier-first grouped list** (`Needs Input` → `In Progress` → `Ready` → `In Review` → `Backlog` → `Done`) with 1-tap actions (`Mark Done`, `Chart →`, `Tab ↗`, `Pause`).
  - Header **`Frontier | Graph`** segmented toggle switches to a pan/pinch DAG view on demand.

---

## 9. Conductor Integration (`SHL-11`)

- `xk conductor` / `xk skill conductor` accepts a Linear Project URL or `slugId` alongside legacy plan files:
  - Creates workspace `<slug>`, binds `@rk_srv_plan_project=<slugId>`, starts its operator, subscribes to completion & `Needs Input` escalations.
  - Cites both `/plan/<slugId>` and the operator's canonical tab URL in Conductor notes, status answers, and `xk notify` messages.

---

## 10. Phased Delivery Order

1. **Wave 1 (`SHL-6`, `Ready` now):** `internal/linear` client + auth + host-cache seam + `xk plan` CLI + `xk doctor` row. *(Unlocks immediate CLI dogfooding across all agent harnesses.)*
2. **Wave 2 — Parallel Tracks:**
   - **Visual Plan Page:** `SHL-8` (Backend API + SSE + tmux bindings) → `SHL-9` (`/plan/$id` SPA + Constitution IV amendment, once `SHL-5` design mock is signed off).
   - **Autopilot Orchestration:** `SHL-10` (Workspace Autopilot bound to Linear frontier) → `SHL-11` (Conductor Linear Plans).
   - **Charting Skill:** `SHL-7` (`xk skill plan`).
3. **Future Fog (out of v1 critical path):**
   - Autopilot `integration-branch` merge mode.
   - `fab-new` non-MCP pull-path polish for fetching Linear issues via `xk plan`.
