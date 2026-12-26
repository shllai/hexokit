# Intake: Charting Skill (`xk skill plan`)

**Change**: 261226-991r-plan-charting-skill
**Created**: 2026-12-26

## Origin

Initiated from Linear issue **SHL-7** (*Phase 3: Charting skill (`xk skill plan`) for plan drafting, Chart in Tab & fog graduation*) under Plan to Plan (`573761b6c268`). One-shot invocation with full spec (`docs/specs/plan-to-plan/spec-plan-machine.md`), current system memory (`docs/memory/hexokit/plan-machine.md`), and upstream handoff results (SHL-6, SHL-12, SHL-13, SHL-14, SHL-15).

> Issue Brief: SHL-7 — Phase 3: Charting skill (`xk skill plan`) for plan drafting, Chart in Tab & fog graduation
> - Kind: `build`
> - Repo: `hexokit`
> - Static topic page (`xk skill plan`, pinned by `TestSkillTopicCommandsResolve`) teaching every agent CLI how to work with Plan Machine end-to-end:
>   - Draft new Linear plans with Goal + Policy (`authority`, `merge_mode`, `review_cap`, `default_repo`), single-owner issues (`1 build leaf = 1 repo = 1 PR`, Parent → Sub-Issues for multi-PR work), and `blocks` edges.
>   - Operate inside **Chart in Tab** (`xk plan chart <KEY>`): load Project Map + upstream `## Result`s, explore tradeoffs, draft `## Result` for human confirmation, never mark AI-owned issues `Done`, and graduate fog into `Backlog` via `xk plan propose`.
>   - Document full `xk plan` CLI surface (`auth`, `init`, `bind`, `show`, `frontier`, `tick`, `inbox`, `clear`, `answer`, `result`, `chart`, `propose`, `policy`) and `/plan/$id` URLs.
> - Done when: PR merged with `TestSkillTopicCommandsResolve` passing.

## Why

Plan Machine (`internal/linear`, `internal/planmachine`, `xk plan …`, the Workspace Clear Queue drawer, and the `/plan/$id` live DAG route) is shipped on `main`, giving every agent CLI (`claude`, `codex`, `pi`, `gemini`, `opencode`) a uniform CLI over Linear-backed plans. However, HexoKit does not yet ship an embedded static skill topic page (`xk skill plan`) teaching agents how to wield Plan Machine correctly.

Without `xk skill plan`:
- Agents drafting new Linear plans have no offline, version-locked reference for `Project.content` (`## Goal`, `## Policy` closed sets, `## Decisions So Far`, `## Fog`), single-owner `kind` semantics, or the `1 build leaf = 1 repo = 1 PR` Parent → Sub-Issue rule — leading to malformed plans that stall or mis-dispatch in `xk plan tick`.
- Agents launched inside **Chart in Tab** (`xk plan chart <KEY>`) lack a complete guide to the `## Options` recommendation syntax, confirmation guardrails, never-mark-AI-`Done` invariant, and `xk plan propose` Backlog-only fog graduation — and `BuildChartPacket` does not yet point them to `xk skill plan` despite `docs/specs/plan-to-plan/spec-plan-machine.md` § 5.1 specifying it.
- MCP clients and `xk skill topics` callers cannot discover or read Plan Machine instructions via `skill_topic(topic: "plan")`.

Adding a canonical static topic page at `docs/site/skill/plan.md` synced into `app/backend/cmd/xk/skill/plan.md` follows the toolkit `skill` standard (`shll standards skill`), keeps instructions version-locked to the binary, and pins every CLI example and flag against the live Cobra tree via `TestSkillTopicCommandsResolve`.

## What Changes

### 1. Canonical `plan` Skill Topic Page & Embed Sync

Create `docs/site/skill/plan.md` (static-only markdown, **≤ 250 lines** per `skillTopicLineBudget` in `app/backend/cmd/xk/skill_test.go` and `shll standards skill`) and add a sync row to `scripts/sync-skill.sh` so `scripts/sync-skill.sh` copies it byte-for-byte into `app/backend/cmd/xk/skill/plan.md`.

`docs/site/skill/plan.md` SHALL open with the standard `# HexoKit skill: plan` heading, static-topic preamble linking `[core bundle](../skill.md)`, and `command -v xk >/dev/null 2>&1 || exit 0` gate, and cover:

1. **Plan Model & Ownership**:
   - Linear Project = canonical plan graph; HexoKit Workspace bound via `@rk_srv_plan_project=<slugId>`; active/charting tabs linked via `@rk_win_plan_issue=<KEY>`; GitHub = merge/CI truth (`xk plan tick` verifies PRs directly, never trusting Linear state alone).
   - `Project.content` (<2 KB) structure: `## Goal`, `## Policy` (`authority`: `explore | build | deliver`; `merge_mode`: `cherry-pick-ladder | stacked-prs | merge-auto | integration-branch | plain`; `review_cap`: integer ≥ 0, default `3`; `default_repo`: `<hop-name>`), `## Decisions So Far`, `## Fog`, and `## Out of Scope`.
   - Authority presets: `explore` (AI runs `research`/`prototype` only), `build` (default; AI also runs `build` and opens PRs, never auto-merges), `deliver` (AI also auto-merges green non-draft PRs under `merge-auto`).

2. **Drafting a New Plan**:
   - Verify auth (`xk plan auth status --verify`) and provision team schema (`xk plan init [--team <KEY>]`: `Needs Input` state + `kind`/`repo` label groups).
   - Single-owner `kind` table and evidence-based completion rules:
     - AI-owned: `build` (1 PR merged on GitHub; `fab-kit` optional), `research` (`plain`, `## Result` + finished worker), `prototype` (`plain`, `## Result` linking runnable artifact via `xk present` + finished worker).
     - Human-owned: `decision` (produces information — `## Result` + `## Decisions So Far` + `Done`; or `reject` → `Canceled`), `gate` (produces authorization — `Approve` → `Done`, `Reject` → `Canceled`, fail-closed on dependents).
   - **1 build leaf = 1 repo = 1 PR** invariant: model multi-PR or multi-repo work as a **Linear Parent Issue** (`CONTAINER`, never directly dispatched) with `kind:build` Sub-Issues (`--parent <KEY>`) wired via `blocks` edges (`xk plan issue block <blocker> <blocked>`).
   - Labels: `kind:<kind>`, `repo:<hop-name>` (falls back to workspace `@rk_srv_operator_root`), optional `mode:<override>`.
   - Workflow states: `Backlog` (draft/fog/proposed, never dispatched), `Ready` (or `Todo`, authorized), `Needs Input` (HITL blocker), `In Progress` / `In Review` (tick-owned claims), `Done` (evidence-verified only), `Canceled`/`Duplicate` (fail-closed — dependents move to `Needs Input`).
   - Bind workspace (`xk plan bind <project-id-or-url> [-L <ws>]`), inspect (`xk plan show`, `xk plan frontier`), preview (`xk plan tick --dry-run`), and run (`xk plan tick`).

3. **Operating Inside Chart in Tab (`xk plan chart <KEY>`)**:
   - Load context: Project Map, issue brief, and direct upstream `## Result`s; if any section was shortened to fit the 12 KiB command-line cap, read the full text via `xk plan show <project-id> --json` or `xk plan issue show <KEY> --json`.
   - Explore options and tradeoffs with the human, recommend one, and draft a concise (<10 lines) `## Result` (outcome, invariants for downstream, caveats). When a `research` or `prototype` blocks a `decision`, format choices as an `## Options` list (`- **Label** — detail (recommended)`) plus a `Recommendation: <Label>` line so Clear Queue preselects cleanly without conflicting advice.
   - **Confirmation guardrail**: record NOTHING until the human explicitly confirms — no `xk plan` writes and no Linear edits.
   - **After confirmation**:
     - `decision`: `xk plan result <KEY> "<result>"`, `xk plan map update --decision <KEY> --gist "<one line>"`, `xk plan issue state <KEY> Done` (or `xk plan answer <KEY> "<result>"`; `xk plan reject <KEY> "<reason>"` to drop).
     - `gate`: `xk plan result <KEY> "<result>"` + `xk plan issue state <KEY> Done` (or `xk plan answer <KEY> "<result>"`; `xk plan reject <KEY> "<reason>"` to deny — marks `Canceled`, never `Done`).
     - **Never mark AI-owned issues (`build`, `research`, `prototype`) `Done`**: they complete only on their own verified evidence.

4. **Fog Graduation & Mid-Flight Adaptation (`xk plan propose` & `retry`)**:
   - Graduate `## Fog` items — or split discovered multi-PR / cross-repo work — into `Backlog` strictly via `xk plan propose [<project-id-or-url>] --title "<title>" --kind <kind> [--repo <repo>] [--parent <KEY>] [--desc "<text>" | --desc -] [--blocks <KEY>] [--blocked-by <KEY>]`.
   - Highlight the guardrail: `xk plan propose` exposes no `--state` flag; agents propose into `Backlog`, and only humans authorize promotion to `Ready`.
   - Document upstream `## Result` drift (`upstream_drift` pausing only the affected dependent in `Needs Input`) and `xk plan retry <KEY> [--hint "<text>"]` for re-readying escalated, drifted, or closed-PR AI issues.

5. **Full `xk plan` CLI Reference** (every fenced command & flag verified against live Cobra definitions in `app/backend/cmd/xk/plan*.go` so `TestSkillTopicCommandsResolve` passes):
   - Auth & setup: `xk plan auth [status|set|clear]` (`--verify`, `--json`), `xk plan init [--team <KEY>] [--json]`, `xk plan list [--json]`, `xk plan bind <project-id-or-url> [-L <ws>] [--json]`, `xk plan unbind [-L <ws>] [--json]`.
   - Inspect & schedule: `xk plan show [<project-id-or-url>] [-L <ws>] [--json]`, `xk plan frontier [<project-id-or-url>] [-L <ws>] [--json]`, `xk plan tick [<project-id-or-url>] [-L <ws>] [--dry-run] [--max-workers <n>] [--json]`.
   - Human clearing & policy: `xk plan inbox [<project>] [-L <ws>] [--json]`, `xk plan clear [<project>] [-L <ws>]`, `xk plan answer <KEY> [<text | ->] [--option <n>] [--gist "<line>"] [--project <id>] [-L <ws>] [--json]`, `xk plan reject <KEY> <reason | -> [--project <id>] [-L <ws>] [--json]`, `xk plan retry <KEY> [--hint <text | ->] [--project <id>] [-L <ws>] [--json]`, `xk plan chart <KEY> [--project <id>] [-L <ws>] [--json]`, `xk plan policy [<project-id-or-url>] [--authority <explore|build|deliver>] [--merge-mode <mode>] [--review-cap <n>] [--default-repo <repo>] [-L <ws>] [--json]`.
   - Handoff, proposals & graph edits: `xk plan result <KEY> <summary | -> [--json]`, `xk plan propose [<project-id-or-url>] --title "<title>" [--kind <kind>] [--repo <repo>] [--parent <KEY>] [--desc <text | ->] [--blocks <KEY>] [--blocked-by <KEY>] [-L <ws>] [--json]`, `xk plan issue show|create|state|comment|block|unblock`, `xk plan map update [<project-id-or-url>] --decision <KEY> --gist "<line>" [-L <ws>] [--json]`.

6. **HexoKit UI & URLs**:
   - Live topological DAG inspector: `/plan/<slugId>` (full URL `<origin>/plan/<slugId>`, where `<origin>` comes from `xk whoami -q` or `xk url`) — features header `merge_mode` `<select>` switcher, `☰ Map` drawer, Frontier Strip bucket filters, `CONTAINER` progress frames, Issue Inspector, and mobile `Frontier | Graph` view.
   - Workspace Clear Queue drawer: `/<workspace>?plan=queue` (opened by `Plan · Needs You (N)` pill and push notifications).
   - Over MCP: read this page with `skill_topic(topic: "plan")`.

7. **Gotchas**:
   - `xk plan clear` requires a TTY; scripts use `xk plan inbox --json` + `xk plan answer`/`reject`.
   - `xk plan chart` requires the running daemon and refuses if any bound workspace is unreadable.
   - `answer`/`reject`/`retry`/`policy` go daemon-first (falling back to direct Linear + wake markers only when no plan daemon is reachable; never after a timeout or 4xx).
   - Standard `--json` envelope (`{"ok":true,"result":…}`) and exit codes (`0` success, `1` operational, `2` usage).

### 2. Core Bundle Index, Cobra Registry & MCP Topic Enum

- **`docs/site/skill.md`** (synced to `app/backend/cmd/xk/skill/skill.md`): replace the current inline Plan bullet in `## Topics` (line 19) with a concise topic-index line naming `` `xk skill plan` `` so `TestSkillCoreIndexesEveryTopic` passes and `docs/site/skill.md` remains well under the 200-line `skillCoreLineBudget`:
  ```markdown
  - **Linear-backed Plan Machine** (draft plans, run `xk plan tick`, clear human blockers via `xk plan inbox`/`answer`/`reject`, Chart in Tab, graduate fog via `xk plan propose`, inspect `/plan/$id`) → `xk skill plan`
  ```
- **`app/backend/cmd/xk/skill.go`**:
  - Add `//go:embed skill/plan.md` and `var skillPlanTopic []byte`.
  - Register `"plan": skillPlanTopic` in `skillTopics`. (`skillTopicNames()`, `xk skill topics`, `xk skill --help`'s `Topics:` line, and unknown-topic diagnostics derive automatically from `skillTopics`.)
- **`app/backend/internal/mcp/policy.go`**:
  - Add `"plan"` (alphabetical, between `"operator"` and `"restore"`) to `skillTopicIDs` so `TestSkillTopicEnumMatchesTopics` passes and MCP exposes `skill_topic(topic: "plan")`.

### 3. Chart in Tab Packet Pointer

- **`app/backend/internal/planmachine/chart.go`**:
  - In `chartRule(iss)`, add a concise opening bullet before the existing rules:
    `- Run ` + "`xk skill plan`" + ` for the full Plan Machine workflow (options format, fog graduation via ` + "`xk plan propose`" + `, and CLI reference).`
  - Placing it at the top of `## Chart Rule` satisfies `docs/specs/plan-to-plan/spec-plan-machine.md` § 5.1 ("preloaded with the Project Map + upstream results + `xk skill plan`"), keeps the packet well within `MaxChartPacketBytes` (12 KiB), and preserves `TestBuildChartPacketCap`'s trailing-suffix invariant (`xk plan issue state SHL-3 Done`).
- **`app/backend/internal/planmachine/chart_test.go`**:
  - Assert `xk skill plan` appears in `BuildChartPacket` output.

### 4. Tests & CLI PR Evidence

- **`app/backend/cmd/xk/skill_test.go`**:
  - Add `"plan"` to `TestSkillTopicsPrintByteIdentical`, `TestSkillTopicsMatchCanonical`, `TestSkillTopicsWithinLineBudget`, `TestSkillUnknownTopicFailsFast`, and **`TestSkillTopicCommandsResolve`**.
  - Add `TestPlanTopicRules` pinning the key rules and commands in `skillTopics["plan"]`: Policy fields (`authority`, `merge_mode`, `review_cap`, `default_repo`), single-owner `kind`s (`build`, `research`, `prototype`, `decision`, `gate`), `1 build leaf = 1 repo = 1 PR` / `--parent`, Chart in Tab confirmation and never-mark-AI-`Done` rules, `xk plan propose` (`Backlog`-only), `/plan/` and `?plan=queue` URLs, and the full `xk plan` verb set (`auth`, `init`, `list`, `bind`, `unbind`, `show`, `frontier`, `tick`, `inbox`, `clear`, `answer`, `reject`, `retry`, `result`, `chart`, `propose`, `policy`, `issue`, `map update`).
- **`app/backend/tests/demo/plan-skill.demo`**:
  - Add a CLI demo command list exercising `xk skill topics`, `xk skill plan | head -n 20`, `xk skill --help`, and `xk skill bogus` (exit 2) so `just demo plan-skill --before` produces the Before/After CLI transcript required by Constitution § PR Evidence.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document the `xk skill plan` static topic page and the `BuildChartPacket` `## Chart Rule` pointer to `xk skill plan`.
- `hexokit/toolkit-standards`: (modify) Record the `plan` topic page in the `skill` standard's topic inventory, `TestSkillTopicCommandsResolve` coverage, and `skillTopicIDs` mirror.
- `hexokit/architecture/cli`: (modify) Add `plan` to the `skill` subcommand's `skillTopics` enumeration.
- `hexokit/architecture/repo-layout`: (modify) Include `plan.md` in the `cmd/xk/skill/` synced topic-pages note.
- `hexokit/mcp`: (modify) Note `plan` in `skill_topic`'s mirrored `skillTopicIDs` enum.

## Impact

- **New files**:
  - `docs/site/skill/plan.md`
  - `app/backend/cmd/xk/skill/plan.md`
  - `app/backend/tests/demo/plan-skill.demo`
- **Modified files**:
  - `docs/site/skill.md`
  - `app/backend/cmd/xk/skill/skill.md`
  - `scripts/sync-skill.sh`
  - `app/backend/cmd/xk/skill.go`
  - `app/backend/cmd/xk/skill_test.go`
  - `app/backend/internal/mcp/policy.go`
  - `app/backend/internal/planmachine/chart.go`
  - `app/backend/internal/planmachine/chart_test.go`
- **Out of scope**: No frontend changes, no new HTTP routes, no new `xk plan` subcommands or flags, no new MCP tools (only the `"plan"` enum member on existing `skill_topic`).

## Open Questions

None — all requirements, CLI flags, line budgets, embed/sync conventions, and drift-guard tests are explicitly pinned by SHL-7, `docs/specs/plan-to-plan/spec-plan-machine.md`, `docs/memory/hexokit/plan-machine.md`, `shll standards skill`, and `app/backend/cmd/xk/skill_test.go`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Ship topic as `xk skill plan` (`docs/site/skill/plan.md` synced to `app/backend/cmd/xk/skill/plan.md`) within the 250-line topic budget | Explicitly specified by SHL-7 and enforced by `skillTopicLineBudget = 250` in `skill_test.go` and `shll standards skill` | S:95 R:95 A:100 D:100 |
| 2 | Certain | Add `"plan"` to `skillTopicIDs` in `app/backend/internal/mcp/policy.go` | Required by `TestSkillTopicEnumMatchesTopics` in `app/backend/cmd/xk/mcp_test.go` so `skill_topic` stays in lockstep with `skillTopics` | S:85 R:95 A:100 D:100 |
| 3 | Certain | Replace the inline `xk plan` bullet in `docs/site/skill.md` § Topics with a concise topic-index entry pointing to `xk skill plan` | Required by `TestSkillCoreIndexesEveryTopic` while keeping the core bundle within `skillCoreLineBudget = 200` | S:85 R:95 A:95 D:90 |
| 4 | Certain | Document all live `xk plan` verbs including `list`, `unbind`, `reject`, `retry`, `issue`, and `map update` alongside the verbs named in SHL-7 | SHL-7 asks for the "full `xk plan` CLI surface", SHL-13/SHL-15 shipped `reject` and `retry` on `main`, and `TestSkillTopicCommandsResolve` verifies every fenced example against `newRootCmd()` | S:90 R:95 A:95 D:95 |
| 5 | Confident | Add a one-line `xk skill plan` pointer at the top of `chartRule` in `app/backend/internal/planmachine/chart.go` | `spec-plan-machine.md` § 5.1 specifies Chart in Tab is seeded with `xk skill plan`; placing it at the top of `## Chart Rule` keeps the 12 KiB cap and preserves `TestBuildChartPacketCap`'s suffix invariant | S:65 R:85 A:80 D:70 |
| 6 | Certain | Add `app/backend/tests/demo/plan-skill.demo` for Before/After CLI transcript evidence via `just demo plan-skill --before` | Mandated by Constitution § PR Evidence for changes to what `xk` prints (`xk skill topics`, `xk skill plan`, `xk skill --help`) | S:90 R:95 A:100 D:95 |

6 assumptions (5 certain, 1 confident, 0 tentative, 0 unresolved).
