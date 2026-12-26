# Plan: Charting Skill (`xk skill plan`)

**Change**: 261226-991r-plan-charting-skill
**Intake**: `intake.md`

## Requirements

### Plan Machine & Skill Bundle: Static `plan` Topic Page

#### R1: Canonical `plan` Topic Page & Sync
HexoKit SHALL provide a static-only markdown topic page at `docs/site/skill/plan.md` (≤ 250 lines per `skillTopicLineBudget` and `shll standards skill`), synced byte-for-byte into `app/backend/cmd/xk/skill/plan.md` via `scripts/sync-skill.sh`, and indexed from `docs/site/skill.md` § Topics as `` `xk skill plan` `` (keeping `docs/site/skill.md` ≤ 200 lines). The topic page SHALL teach:
- Plan model & ownership (`@rk_srv_plan_project`, `@rk_win_plan_issue`, GitHub merge truth, `Project.content` with `## Goal`, `## Policy` (`authority`, `merge_mode`, `review_cap`, `default_repo`), `## Decisions So Far`, `## Fog`, `## Out of Scope`).
- Drafting new Linear plans with single-owner `kind`s (`build`, `research`, `prototype`, `decision`, `gate`), the `1 build leaf = 1 repo = 1 PR` rule (Parent → Sub-Issues via `--parent` for multi-PR/multi-repo work), `blocks` edges, and workflow states.
- Operating inside **Chart in Tab** (`xk plan chart <KEY>`): loading Project Map + upstream `## Result`s (including reading truncated bodies via `xk plan show`/`xk plan issue show`), drafting `## Result` + `## Options` (`- **Label** — detail (recommended)` / `Recommendation: <Label>`), recording nothing until explicit human confirmation, and never marking AI-owned issues `Done`.
- Graduating fog and mid-flight scope splits into `Backlog` via `xk plan propose` (no `--state` flag), plus upstream `## Result` drift handling and `xk plan retry`.
- The full `xk plan` CLI surface (`auth`, `init`, `list`, `bind`, `unbind`, `show`, `frontier`, `tick`, `inbox`, `clear`, `answer`, `reject`, `retry`, `result`, `chart`, `propose`, `policy`, `issue`, `map update`) with valid fenced examples, `/plan/<slugId>` and `/<workspace>?plan=queue` URLs, MCP `skill_topic(topic: "plan")` access, and operational gotchas.

- **GIVEN** an agent runs `xk skill plan`
- **WHEN** stdout and stderr are captured
- **THEN** stdout is byte-identical to `docs/site/skill/plan.md`, stderr is empty, exit code is `0`, and line count is ≤ 250
- **AND** `docs/site/skill.md` indexes `` `xk skill plan` `` within the 200-line core budget

#### R2: CLI Registration & MCP Topic Enum Parity
`app/backend/cmd/xk/skill.go` SHALL embed `skill/plan.md` as `skillPlanTopic` and register `"plan": skillPlanTopic` in `skillTopics` so `xk skill plan`, `xk skill topics`, `xk skill --help` (`Topics:` line), and unknown-topic error diagnostics all include `plan` in sorted order. `app/backend/internal/mcp/policy.go` SHALL include `"plan"` in `skillTopicIDs` in sorted order so MCP `skill_topic(topic: "plan")` serves the page and `TestSkillTopicEnumMatchesTopics` passes.

- **GIVEN** a caller runs `xk skill topics` or inspects `skill_topic` MCP tool schema
- **WHEN** the topic list is enumerated
- **THEN** `plan` appears in sorted order between `operator` and `restore`
- **AND** `xk skill bogus` exits `2` with stderr naming the sorted valid topics including `plan`

#### R3: Chart in Tab Packet Pointer
`BuildChartPacket` (`chartRule` in `app/backend/internal/planmachine/chart.go`) SHALL include a concise instruction pointing the charting agent at `xk skill plan` (placed at the top of `## Chart Rule`) while preserving the `MaxChartPacketBytes` (12 KiB) cap and the existing trailing confirmation commands.

- **GIVEN** `BuildChartPacket` formats a chart prompt for any issue kind (`decision`, `gate`, `build`, `research`, `prototype`)
- **WHEN** the resulting prompt is inspected
- **THEN** `## Chart Rule` references `xk skill plan`, stays within `MaxChartPacketBytes`, and preserves the exact post-confirmation commands and AI never-mark-`Done` rule

#### R4: Command-Resolution & Rule-Pinning Test Coverage
`app/backend/cmd/xk/skill_test.go` SHALL pin `"plan"` across `TestSkillTopicsPrintByteIdentical`, `TestSkillTopicsMatchCanonical`, `TestSkillTopicsWithinLineBudget`, `TestSkillUnknownTopicFailsFast`, and `TestSkillTopicCommandsResolve` (resolving every fenced `xk plan …` command and flag against `newRootCmd()`), and SHALL add `TestPlanTopicRules` pinning the required Plan Machine workflows, invariants, CLI verbs, and `/plan/` URLs.

- **GIVEN** `just test-backend` runs the `cmd/xk`, `internal/mcp`, and `internal/planmachine` test suites
- **WHEN** all tests execute
- **THEN** `TestSkillTopicCommandsResolve/plan`, `TestPlanTopicRules`, `TestSkillTopicEnumMatchesTopics`, and `TestBuildChartPacketContent` / `TestBuildChartPacketCap` all pass

#### R5: CLI Demo Transcript for PR Evidence
`app/backend/tests/demo/plan-skill.demo` SHALL provide a repeatable CLI command list covering `xk skill topics`, `xk skill plan`, `xk skill --help`, and `xk skill bogus` (exit 2) so `just demo plan-skill --before` generates Before/After CLI transcripts per Constitution § PR Evidence.

- **GIVEN** `just demo plan-skill --before` runs on the isolated CLI rig
- **WHEN** Before (base ref) and After (HEAD) transcripts are generated
- **THEN** Before shows `plan` absent from `xk skill topics` and failing on `xk skill plan` (exit 2), while After shows `plan` listed and printing the static topic page (exit 0)

### Non-Goals
- Adding new `xk plan` CLI subcommands, flags, HTTP routes, or MCP tools beyond adding `"plan"` to the existing `skill_topic` enum — all Plan Machine commands already exist on `main`.
- Modifying frontend `/plan/$id` or Clear Queue UI components — this change is purely the embedded skill topic page, chart packet pointer, tests, and CLI demo.

### Design Decisions

#### Register `plan` inside the existing `skillTopics` and `skillTopicIDs` tables
**Decision**: Embed `docs/site/skill/plan.md` via `scripts/sync-skill.sh` into `app/backend/cmd/xk/skill/plan.md`, register it in `skillTopics`, mirror `"plan"` in `internal/mcp/policy.go`'s `skillTopicIDs`, and pin every fenced command via `TestSkillTopicCommandsResolve`.
**Why**: Reuses HexoKit's established static skill-topic pipeline (drift guard, 250-line budget guard, Cobra command/flag resolution test, and MCP `skill_topic` parity test) with zero bespoke plumbing.
**Rejected**: Shipping an unverified standalone markdown file or a custom `xk plan skill` subcommand (would bypass `shll standards skill`, `xk skill topics`, and MCP `skill_topic`).
*Introduced by*: 261226-991r-plan-charting-skill

## Tasks

### Phase 1: Canonical Topic Page & Sync

- [x] T001 Author `docs/site/skill/plan.md` (≤ 250 lines, static-only), update `docs/site/skill.md` § Topics to index `xk skill plan`, add `plan.md` to `scripts/sync-skill.sh`, and run `scripts/sync-skill.sh` to update `app/backend/cmd/xk/skill/plan.md` and `app/backend/cmd/xk/skill/skill.md` <!-- R1 -->

### Phase 2: Registry, MCP Enum & Chart Packet Wiring

- [x] T002 Embed `skill/plan.md` and register `"plan": skillPlanTopic` in `app/backend/cmd/xk/skill.go`, and add `"plan"` to `skillTopicIDs` in `app/backend/internal/mcp/policy.go` <!-- R2 -->
- [x] T003 [P] Add the `xk skill plan` pointer bullet at the top of `chartRule` in `app/backend/internal/planmachine/chart.go` and update assertions in `app/backend/internal/planmachine/chart_test.go` <!-- R3 -->

### Phase 3: Tests & CLI Demo Evidence

- [x] T004 Update `app/backend/cmd/xk/skill_test.go` to include `"plan"` in `TestSkillTopicsPrintByteIdentical`, `TestSkillTopicsMatchCanonical`, `TestSkillTopicsWithinLineBudget`, `TestSkillUnknownTopicFailsFast`, and `TestSkillTopicCommandsResolve`, add `TestPlanTopicRules`, and run `just test-backend` <!-- R4 -->
- [x] T005 [P] Add `app/backend/tests/demo/plan-skill.demo` covering `xk skill topics`, `xk skill plan`, `xk skill --help`, and `xk skill bogus` and verify with `just demo plan-skill --before` <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `docs/site/skill/plan.md` exists, is static-only and ≤ 250 lines, is byte-identical to `app/backend/cmd/xk/skill/plan.md`, and is synced by `scripts/sync-skill.sh` — verified (168 lines, `cmp` byte-identical, `scripts/sync-skill.sh` zero diff)
- [x] A-002 R1: `docs/site/skill/plan.md` covers plan drafting (Goal + Policy fields, single-owner `kind`s, `1 build leaf = 1 repo = 1 PR` + Parent → Sub-Issues, `blocks` edges), Chart in Tab (`## Result`, `## Options`, confirmation guardrail, never-mark-AI-`Done`), fog graduation via `xk plan propose` (`Backlog`-only), the full `xk plan` CLI surface, and `/plan/<slugId>` + `/<workspace>?plan=queue` URLs — verified by inspection and `TestPlanTopicRules`
- [x] A-003 R1: `docs/site/skill.md` indexes `` `xk skill plan` `` in `## Topics`, stays ≤ 200 lines, and matches `app/backend/cmd/xk/skill/skill.md` byte-for-byte — verified (138 lines, `cmp` byte-identical, `TestSkillCoreIndexesEveryTopic`)
- [x] A-004 R2: `xk skill plan` prints `docs/site/skill/plan.md` byte-identical with empty stderr and exit `0`; `xk skill topics`, `xk skill --help`, and `internal/mcp/policy.go`'s `skillTopicIDs` include `"plan"` in sorted order — verified (`TestSkillTopicsPrintByteIdentical/plan`, `TestSkillReservedTopicsEnumerates`, `TestSkillHelpEnumeratesTopics`, `TestSkillTopicEnumMatchesTopics`)
- [x] A-005 R3: `BuildChartPacket` includes the `xk skill plan` pointer in `## Chart Rule` while passing `TestBuildChartPacketContent` and `TestBuildChartPacketCap` — verified (`just test-backend -count=1 ./internal/planmachine`)

### Behavioral Correctness

- [x] A-006 R4: `TestSkillTopicCommandsResolve` resolves every fenced `xk plan …` command and flag in `docs/site/skill/plan.md` against `newRootCmd()` with zero errors — verified (`TestSkillTopicCommandsResolve/plan` passed)
- [x] A-007 R4: `TestPlanTopicRules` pins the Plan Machine invariants, Chart in Tab guardrails, fog graduation rules, CLI verbs, and `/plan/` URLs — verified (`TestPlanTopicRules` passed)

### Scenario Coverage

- [x] A-008 R5: `app/backend/tests/demo/plan-skill.demo` runs cleanly via `just demo plan-skill --before` and captures Before/After transcripts for `xk skill topics`, `xk skill plan`, `xk skill --help`, and `xk skill bogus` — verified (`.demo/plan-skill-{before,after}-cli.md` generated cleanly)

### Edge Cases & Error Handling

- [x] A-009 R2: `xk skill bogus` exits `2` with empty stdout and stderr naming the updated valid topics list including `plan`; `skill_topic` rejects unknown/reserved topic names as before — verified (`TestSkillUnknownTopicFailsFast`, `TestSkillReservedTopicsNameStaysReserved`, `./internal/mcp`)

### Code Quality

- [x] A-010 Pattern consistency: New embed declaration, sync entry, test table rows, and topic page prose follow the exact conventions of sibling topics (`conductor.md`, `address.md`, `restore.md`) — verified
- [x] A-011 No unnecessary duplication: Reuses `skillTopics`, `skillTopicNames()`, `scripts/sync-skill.sh`, and `assertSkillTopicExamples` without duplicating validation or embedding logic — verified
- [x] A-012 Verification discipline: `just test-backend` and `just lint` (Go) pass without regressions — verified (`./cmd/xk` skill/plan/mcp tests, `./internal/mcp`, `./internal/planmachine`, and `just lint` with 0 issues)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds a new static skill topic page and chart-packet pointer without making existing code redundant.

## Deferred Findings

- should-fix — `docs/site/skill/plan.md:165` — Gotchas bullet cites `WAITING_CAPACITY` as a bucket returned by `xk plan show` and `xk plan frontier`, but those CLI commands call `linear.ComputeFrontier` which never emits `WAITING_CAPACITY`; capacity holds appear in `xk plan tick --dry-run` (`waiting_capacity`) and `GET /api/plans/{id}` (`WAITING_CAPACITY`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Keep `docs/site/skill/plan.md` within the 250-line topic budget without adding a `skillTopicsOverBudget` exemption | Only `operator` carries a shll standard exemption; 250 lines is ample for a dense, complete Plan Machine briefing | S:95 R:95 A:100 D:100 |
| 2 | Confident | Place the `xk skill plan` pointer at the top of `chartRule` in `app/backend/internal/planmachine/chart.go` | Matches `spec-plan-machine.md` § 5.1 while preserving `TestBuildChartPacketCap`'s suffix check (`xk plan issue state SHL-3 Done`) and 12 KiB budget | S:70 R:90 A:85 D:80 |
| 3 | Certain | Use `xk` (not `rk`) in fenced command examples inside `docs/site/skill/plan.md` | Matches `skillTopicCommandRe` (`(?:xk\|rk) `) and modern topics (`conductor.md`, `address.md`, `skill.md`) | S:90 R:95 A:95 D:95 |

3 assumptions (2 certain, 1 confident, 0 tentative).
