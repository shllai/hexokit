# Plan: Approval Modes (--approval) & MCP Management (gig mcp)

**Change**: 261221-zau2-approval-modes-and-gig-mcp
**Intake**: `intake.md`

## Requirements

### Approval Modes: Backend & CLI

#### R1: Closed-set `riff.ApprovalMode` type and `gig who` / `gig start` forwarding
`internal/riff` SHALL define a named closed-set type `ApprovalMode` with constants `ApprovalBypass = "bypass"`, `ApprovalAsk = "ask"`, and `ApprovalPlan = "plan"`, and a `ParseApprovalMode(raw string) (ApprovalMode, error)` function that accepts `""` (omitted default), `"bypass"`, `"ask"`, and `"plan"`, rejecting any other string with an error naming the allowed modes. When non-empty, `internal/riff` SHALL forward `--approval <mode>` to both `gig who` and `gig start`.

- **GIVEN** a valid approval mode (`"ask"` or `"plan"`) passed to interactive agent resolution
- **WHEN** `internal/riff` resolves the launcher via `gig who` and composes the launch command via `gig start`
- **THEN** both `gig who` and `gig start` receive `--approval <mode>` in their explicit argv slices
- **AND** when `ApprovalMode` is empty (`""`), `--approval` is omitted from both argv slices

#### R2: CLI-unsupported approval mode refusal and shell-spawn guard
When `gig who` exits `1` with an envelope error refusing `--approval` for the resolved CLI (e.g., `pi` refusing `"ask"`), `internal/riff` SHALL surface gig's refusal message as a `ValidationErr` (`ExitValidation`) and SHALL NOT silently drop `--preset` and retry. `SpawnObserved` SHALL validate `opts.Approval` before any subprocess and SHALL reject non-empty `opts.Approval` when `kind == SpawnKindShell`.

- **GIVEN** a spawn with `--approval ask` targeting a CLI that only supports `bypass` (e.g. `pi`)
- **WHEN** `gig who` returns exit 1 with a schema-1 error envelope refusing the approval mode
- **THEN** resolution fails immediately with `ExitValidation` carrying gig's message without retrying without `--preset` and without creating a worktree or window
- **AND** a shell spawn (`kind: "shell"`) carrying any non-empty `approval` fails with `ExitValidation` before any subprocess

#### R3: `xk riff --approval` CLI flag and `POST /api/riff` optional `approval` field
`xk riff` SHALL expose `--approval <bypass|ask|plan>` (validated eagerly via `riff.ParseApprovalMode`, returning exit `2` on invalid values before preconditions/subprocesses, and forwarding to agent resolution). `POST /api/riff` SHALL accept an optional `approval` string field (validated via `riff.ParseApprovalMode`, returning HTTP `400` on invalid values, on `kind: "shell"` + `approval`, or when gig refuses the mode for the resolved CLI). No duplicate `/api/spawn` route SHALL be added.

- **GIVEN** a caller invoking `xk riff --approval bogus` or `POST /api/riff` with `{"session":"s","approval":"bogus"}`
- **WHEN** the command or handler validates inputs
- **THEN** `xk riff` exits `2` and `POST /api/riff` responds HTTP `400` before creating any worktree or tmux window
- **AND** valid `"ask"` / `"plan"` values flow through `riff.Options.Approval` to the launched agent

### Approval Modes: Spawn Dialog UI

#### R4: Conditional Approval mode segmented selector in `SpawnAgentDialog`
`SpawnAgentDialog` (`app/frontend/src/components/spawn-agent-dialog.tsx`) SHALL read CLI approval capabilities (`can.approval`) from `GET /api/gig/presets` combined with `GET /api/riff/presets` (`agentPresetInherited`) and render a compact Approval segmented control (`bypass` default, plus any other supported modes) ONLY when the resolved CLI's `can.approval` has more than 1 mode. Changing preset or role to a CLI that lacks the currently selected mode SHALL reset the selection to `"bypass"`. `spawnRiff` (`app/frontend/src/api/client.ts`) SHALL send `approval` only when set and not `"bypass"`.

- **GIVEN** the user opens `SpawnAgentDialog` with a resolved CLI supporting `["bypass", "ask", "plan"]` (e.g. `claude`) or `["bypass", "ask"]` (e.g. `codex`)
- **WHEN** the dialog finishes preflight loading
- **THEN** the Approval selector renders those modes with `"bypass"` selected by default, and selecting `"ask"` or `"plan"` sends `"approval": "ask"|"plan"` to `POST /api/riff`
- **AND** when the resolved CLI has `<= 1` mode (e.g. `pi` with `["bypass"]`) or gig is absent, the Approval selector is hidden and `approval` is omitted from the request body

### MCP Management: Backend & API

#### R5: `internal/gigfacts` MCP wrappers (`MCPList`, `MCPStatus`, `MCPInstall`, `MCPRemove`)
`internal/gigfacts/mcp.go` SHALL wrap `gig mcp ls --json`, `gig mcp status --json`, `gig mcp install --by <tool> <name> … --json`, and `gig mcp rm --by <tool> [<name>] … --json` using `exec.CommandContext` via `gigsettings.Exec` with bounded timeouts (`MCPReadTimeout = 15s`, `MCPWriteTimeout = 30s`). `MCPStatus` SHALL define a closed-set `MCPStatusState` enum with `ParseMCPStatusState` and SHALL decode exit-1 status envelopes that carry a valid schema-1 `result` array (stale/dangling/unreadable rows) without failing as an infrastructure error.

- **GIVEN** `gig mcp status --json` exits `1` because an installed CLI has a `stale` or `dangling` MCP entry while writing a valid schema-1 JSON envelope to stdout
- **WHEN** `gigfacts.MCPStatus(ctx)` runs
- **THEN** it decodes and returns the `[]MCPStatusRow` slice (including nullable `Runnable *bool`) and deduplicated warnings with a `nil` error

#### R6: Strict non-secret pre-exec validation for `MCPInstall` and `MCPRemove`
Before invoking `gig`, `MCPInstall` and `MCPRemove` SHALL validate all arguments and return `*gigsettings.ValidationError` (mapped to HTTP `400`) on any violation: `By` defaults to `"hexokit"`, passes identifier validation, and MUST NOT equal `"user"`; `Name` passes identifier validation (required on install); each `--cli` passes identifier validation; install MUST provide exactly one transport (non-empty `Argv` OR valid `http://`/`https://` `URL`, never both or neither); `Argv[0]` MUST be non-empty with no NUL/CR/LF control characters in any element; `Env` is allowed ONLY for stdio installs, keys MUST match `^[A-Za-z_][A-Za-z0-9_]*$`, and every value MUST match `^\$[A-Za-z_][A-Za-z0-9_]*$` OR be one of `"0"`, `"1"`, `"true"`, `"false"`. Raw literal secrets MUST be rejected with HTTP `400` before `gig` is executed. `--json` MUST appear before `--` on stdio install argv.

- **GIVEN** a `POST /api/gig/mcp/install` request with `{"name":"linear","argv":["npx","-y","linear-mcp"],"env":{"LINEAR_API_KEY":"sk-live-secret"}}`
- **WHEN** `MCPInstall` validates the request
- **THEN** it immediately returns `*gigsettings.ValidationError` (HTTP `400`) without executing `gig`
- **AND** valid env values like `"$LINEAR_API_KEY"` or `"1"` pass validation and are forwarded as `--env KEY=VAL` before `--json -- <argv...>`

#### R7: HTTP API routes `GET /api/gig/mcp`, `POST /api/gig/mcp/install`, `POST /api/gig/mcp/remove`
`app/backend/api/gig_mcp.go` (wired in `router.go`) SHALL expose:
- `GET /api/gig/mcp`: returns `{"installed":false}` (HTTP `200`) when `gig` is absent, otherwise `{"installed":true,"clis":[...],"status":[...],"warnings":[...]}` merging `MCPList` and `MCPStatus`.
- `POST /api/gig/mcp/install`: decodes JSON body, invokes `gigfacts.MCPInstall`, returns HTTP `200` with `MCPInstallResult` + optional `warnings`, mapping validation/refusal to `400`, usage to `500`, unavailable to `502`, gig missing to `503`.
- `POST /api/gig/mcp/remove`: decodes JSON body, invokes `gigfacts.MCPRemove`, returns HTTP `200` with `MCPRemoveResult` + optional `warnings`.

- **GIVEN** a host where `gig` is not installed
- **WHEN** the client sends `GET /api/gig/mcp`
- **THEN** the server responds HTTP `200` with `{"installed":false}`
- **AND** all mutating MCP routes use HTTP `POST` only (Constitution IX)

### MCP Management: Settings → Agents UI & Palette

#### R8: MCP Servers section in Settings → Agents (`settings-agent-mcp.tsx`)
`app/frontend/src/components/settings-agent-mcp.tsx` SHALL be mounted inside `settings-agents-panel.tsx` (single Settings surface, zero new routes per Constitution IV) with anchor `SETTINGS_PLACES.agentMcp` (`{ tab: "agents", section: "mcp" }`). It SHALL list configured MCP servers aggregated by `(name, owner)` across installed CLIs showing owner badge (`user` read-only vs tool name), transport, command/URL summary, env/header key names only (never values), and per-CLI status pills; provide an inline **Add server** form supporting stdio (`argv` + `$VAR`/toggle env rows) or HTTP/SSE (`url`) + optional target CLIs with in-flight state and inline error feedback; and show a **Remove** action ONLY for tool-owned servers (`owner !== "user"`). User-authored entries (`owner === "user"`) SHALL render read-only with no Remove button.

- **GIVEN** Settings → Agents renders with both a `user`-owned MCP server and a `hexokit`-owned MCP server
- **WHEN** the user inspects the MCP Servers section on desktop (1280×800) or mobile (375×812)
- **THEN** the `user` server displays a read-only `user` badge with no Remove button, while the `hexokit` server offers a Remove button that calls `POST /api/gig/mcp/remove` and refreshes the list
- **AND** submitting the Add server form with a raw secret literal displays the inline 400 validation error, while a valid `$VAR` submission installs the server and refreshes the list

#### R9: Command palette & settings deep-link registration
`app/frontend/src/lib/settings-address.ts` SHALL define `SETTINGS_PLACES.agentMcp = { tab: "agents", section: "mcp" }`, and `app/frontend/src/lib/palette/agent-presets-settings.ts` SHALL register `"Settings: MCP servers"` (`id: "settings-agent-mcp"`) opening `SETTINGS_PLACES.agentMcp` (Constitution V).

- **GIVEN** the user opens the command palette (`Cmd+K`) when `gig` is available
- **WHEN** they select `"Settings: MCP servers"`
- **THEN** Settings opens to `?settings=agents/mcp` and scrolls/focuses the MCP Servers section

### Verification, Fake `gig` Fixtures & PR Evidence

#### R10: Tests (Go, Vitest, Playwright E2E) and `just demo` CLI/Web PR evidence
`app/backend/internal/testutil/gig.go` SHALL support `--approval` (including unsupported-mode refusal) and `mcp ls|status|install|rm --json`. Comprehensive unit/API tests, Playwright E2E tests (desktop + mobile with required `Proves:`/`Steps:` JSDoc intent comments), CLI demo `app/backend/tests/demo/gig-approval-modes.demo`, and web demo `app/frontend/tests/demo/approval-modes-and-mcp.demo.ts` SHALL cover all new behaviors without touching real user configs or live daemons.

- **GIVEN** the test suites and demo specs run on the isolated throwaway rig
- **WHEN** `just lint`, `just test-backend`, `just test-frontend`, `just test-e2e`, and `just demo` execute
- **THEN** all linters, unit tests, E2E specs (desktop + mobile), and demos pass cleanly

### Non-Goals

- No new top-level web routes or second settings surface (Constitution IV).
- No HTTP `PUT`, `PATCH`, or `DELETE` endpoints (Constitution IX).
- No duplicate `/api/spawn` route — `POST /api/riff` is HexoKit's spawn endpoint.
- No edits to `gig` or `fab-kit`.
- No streaming headless wrapper (`internal/riff/stream.go` — deferred to Step H5).

### Design Decisions

#### Reuse `POST /api/riff` for optional `approval`
**Decision**: Add optional `approval` directly to `POST /api/riff` (`api/riff.go`) and `spawnRiff` (`client.ts`) instead of adding a new `/api/spawn` route.
**Why**: `POST /api/riff` is HexoKit's single existing web-UI spawn route used by `SpawnAgentDialog`, and Constitution IV forbids redundant routes.
**Rejected**: Adding a parallel `POST /api/spawn` alias — duplicates validation and violates Constitution IV's minimal surface area.
*Introduced by*: 261221-zau2-approval-modes-and-gig-mcp

#### Forward `--approval` to both `gig who` and `gig start`, preserving CLI refusal
**Decision**: Pass `--approval <mode>` to both `gig who` (resolution + capability check) and `gig start` (actual interactive launch), and detect approval-refusal error envelopes from `gig who` exit 1 so `resolveGig` returns `ValidationErr` instead of silently dropping `--preset`.
**Why**: Verified on live `gig v0.7.0`: `gig who` validates whether the CLI supports the mode (exiting 1 on mismatch), while `gig start` applies the mode when launching the binary. Dropping `--preset` on an approval refusal would silently launch the wrong CLI or hide the real error.
**Rejected**: Passing `--approval` only to `gig who` (launched agent would ignore the mode) or treating all exit-1 `gig who` errors as stale presets (would swallow approval-mode refusals).
*Introduced by*: 261221-zau2-approval-modes-and-gig-mcp

#### Decode exit-1 `gig mcp status --json` envelopes cleanly
**Decision**: In `gigfacts.MCPStatus`, accept exit code `1` when stdout decodes as a valid schema-1 envelope with a non-nil `result` array (`[]MCPStatusRow`), returning the rows and warnings without error.
**Why**: `gig mcp status --json` intentionally exits `1` whenever any installed CLI has a stale, dangling, or unreadable MCP entry so CLI scripts can gate on it, while still emitting the full structured status table on stdout.
**Rejected**: Treating exit `1` as `UnavailableError` (HTTP `502`) — would break the Settings → Agents MCP Servers view whenever any server needs attention.
*Introduced by*: 261221-zau2-approval-modes-and-gig-mcp

## Tasks

### Phase 1: Setup & Fake `gig` Fixture

- [x] T001 Extend fake `gig` test fixture in `app/backend/internal/testutil/gig.go` to support `--approval <mode>` on `who`/`start` (including unsupported-mode refusal envelopes) and `mcp ls|status|install|rm --json` (including stale exit-1 status envelopes and non-secret env handling) <!-- R10 -->

### Phase 2: Core Backend Implementation

- [x] T002 Implement `ApprovalMode` closed-set type (`bypass`, `ask`, `plan`), `ParseApprovalMode`, `--approval` forwarding in `whoArgs` and `gigStartArgv`, approval-refusal handling in `resolveGig`, and `Options.Approval` + shell-spawn validation in `app/backend/internal/riff/gig.go` and `app/backend/internal/riff/riff.go`, with unit tests in `app/backend/internal/riff/gig_test.go` and `app/backend/internal/riff/riff_test.go` <!-- R1 -->
- [x] T003 Wire `--approval` flag, eager validation (exit 2), help text, and agent-resolution forwarding in `app/backend/cmd/xk/riff.go`, and wire optional `approval` field + validation (HTTP 400 on bad value, shell spawn, or CLI refusal) in `app/backend/api/riff.go`, with tests in `app/backend/cmd/xk/riff_test.go` and `app/backend/api/riff_test.go` <!-- R3 -->
- [x] T004 [P] Implement `internal/gigfacts/mcp.go` (`MCPServerSummary`, `MCPCLIRow`, `MCPStatusState` + `ParseMCPStatusState`, `MCPStatusRow`, `MCPInstallResult`, `MCPRemoveResult`, `MCPList`, `MCPStatus` with exit-1 envelope decoding, `MCPInstall`, `MCPRemove`, and strict pre-exec non-secret `$NAME`/boolean env validation) with comprehensive tests in `app/backend/internal/gigfacts/mcp_test.go` <!-- R5 -->
- [x] T005 Implement `GET /api/gig/mcp`, `POST /api/gig/mcp/install`, and `POST /api/gig/mcp/remove` in `app/backend/api/gig_mcp.go`, register routes in `app/backend/api/router.go`, and add API tests in `app/backend/api/gig_mcp_test.go` <!-- R7 -->

### Phase 3: Frontend Implementation & Integration

- [x] T006 Extend `app/frontend/src/api/client.ts` with `GigApprovalMode`, `SpawnRiffOptions.approval` (omitting `"bypass"` on wire), and typed MCP client helpers (`getGigMcp`, `installGigMcp`, `removeGigMcp`), plus unit tests in `app/frontend/src/api/client.test.ts` <!-- R4 -->
- [x] T007 Add conditional Approval segmented control (rendered only when resolved CLI `can.approval.length > 1`, auto-resetting unsupported modes on preset/role change) to `app/frontend/src/components/spawn-agent-dialog.tsx` with unit tests in `app/frontend/src/components/spawn-agent-dialog.test.tsx` <!-- R4 -->
- [x] T008 Add `SETTINGS_PLACES.agentMcp` in `app/frontend/src/lib/settings-address.ts` and `"Settings: MCP servers"` palette action in `app/frontend/src/lib/palette/agent-presets-settings.ts`, updating unit tests in `app/frontend/src/lib/settings-address.test.ts`, `app/frontend/src/lib/palette/agent-presets-settings.test.ts`, and `app/frontend/src/hooks/use-global-palette-actions.test.tsx` <!-- R9 -->
- [x] T009 Implement `AgentMcpSection` in `app/frontend/src/components/settings-agent-mcp.tsx` (aggregated server list with read-only `user` badges, tool-owned Remove button, status pills, inline Add server form supporting stdio + `$VAR` env refs or URL + target CLIs, responsive desktop/mobile layout) and mount it inside `app/frontend/src/components/settings-agents-panel.tsx`, with unit tests in `app/frontend/src/components/settings-agent-mcp.test.tsx` <!-- R8 -->

### Phase 4: E2E Tests, Demos & Verification

- [x] T010 Add Playwright E2E coverage (desktop + mobile, with required `Proves:` / `Steps:` JSDoc intent comments) in `app/frontend/tests/e2e/spawn-agent.spec.ts` (approval mode picker visibility/selection/submission) and `app/frontend/tests/e2e/settings-agent-mcp.spec.ts` (MCP Servers list, read-only user badge, literal-secret 400 error, `$VAR` install, tool-owned remove, palette jump) <!-- R10 -->
- [x] T011 [P] Add CLI demo `app/backend/tests/demo/gig-approval-modes.demo` and web UI demo `app/frontend/tests/demo/approval-modes-and-mcp.demo.ts` exercising Before/After approval modes and MCP management on the isolated rig <!-- R10 -->
- [x] T012 Run verification gates in order (`just lint`, `just test-backend`, `just test-frontend`, `just test-e2e` for affected specs, and `just build`) and fix any issues until green <!-- R10 -->

## Execution Order

- T001 precedes T002–T005 tests that rely on fake `gig`.
- T002 blocks T003; T004 blocks T005 (and T002/T004 can run in parallel after T001).
- T006 blocks T007 and T009; T008 blocks T009's anchor reference.
- T010 and T011 depend on T003, T005, T007, T008, T009; T012 runs last.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `riff.ApprovalMode` (`bypass`, `ask`, `plan`) and `ParseApprovalMode` exist and forward `--approval <mode>` to both `gig who` and `gig start` when non-empty
- [x] A-002 R2: `gig who` exit-1 approval-mode refusals return `ExitValidation` with gig's message without dropping `--preset`, and shell spawns reject non-empty `Approval`
- [x] A-003 R3: `xk riff --approval <mode>` and `POST /api/riff` `approval` field validate eagerly, forward valid modes, and reject invalid/unsupported values (CLI exit `2`, HTTP `400`) without adding a duplicate `/api/spawn` route
- [x] A-004 R4: `SpawnAgentDialog` renders the compact Approval segmented control only when the resolved CLI has `can.approval.length > 1`, resets unsupported selections on preset/role change, and `spawnRiff` omits `"bypass"` on the wire
- [x] A-005 R5: `internal/gigfacts/mcp.go` implements `MCPList`, `MCPStatus` (with closed-set `MCPStatusState` and exit-1 schema-1 envelope decoding), `MCPInstall`, and `MCPRemove` with bounded timeouts
- [x] A-006 R6: `MCPInstall` and `MCPRemove` validate tool name (rejecting `"user"`), server name, CLI names, XOR transport (`argv` vs `http`/`https` `url`), stdio-only env keys, and strict `$NAME` or `"0"`/`"1"`/`"true"`/`"false"` env values before executing `gig`
- [x] A-007 R7: `GET /api/gig/mcp`, `POST /api/gig/mcp/install`, and `POST /api/gig/mcp/remove` are wired in `router.go`, return `{"installed":false}` on `GET` when `gig` is absent, and use `GET`/`POST` only
- [x] A-008 R8: Settings → Agents renders the **MCP Servers** section (`settings-agent-mcp.tsx`) with aggregated server rows, read-only `user` badges (no Remove button), tool-owned Remove actions, per-CLI status pills, and an Add server form (stdio + `$VAR` env refs or URL)
- [x] A-009 R9: `SETTINGS_PLACES.agentMcp` (`agents/mcp`) and command palette entry `"Settings: MCP servers"` are registered and navigate to the MCP Servers section

### Behavioral Correctness

- [x] A-010 R1: Omitting `--approval` / `approval` (or leaving the dialog on `bypass`) preserves existing `xk riff`, `POST /api/riff`, and `spawnRiff` wire/argv behavior with zero regressions
- [x] A-011 R5: `GET /api/gig/mcp` succeeds (HTTP `200`) with full `status` rows even when `gig mcp status --json` exits `1` due to stale or dangling entries
- [x] A-012 R8: User-authored MCP entries (`owner: "user"`) cannot be removed via the UI and backend validation rejects `by: "user"` with HTTP `400`

### Scenario Coverage

- [x] A-013 R10: Backend Go tests cover `internal/riff`, `cmd/xk/riff`, `api/riff`, `internal/gigfacts/mcp`, and `api/gig_mcp` using fake `gig` without touching real user configs
- [x] A-014 R10: Frontend Vitest tests cover `client.ts`, `spawn-agent-dialog.tsx`, `settings-agent-mcp.tsx`, `settings-address.ts`, `agent-presets-settings.ts`, and `use-global-palette-actions`
- [x] A-015 R10: Playwright E2E tests pass on both desktop and mobile viewports and carry required `Proves:` / `Steps:` JSDoc intent comments
- [x] A-016 R10: CLI demo (`app/backend/tests/demo/gig-approval-modes.demo`) and web UI demo (`app/frontend/tests/demo/approval-modes-and-mcp.demo.ts`) exist and run cleanly on the isolated rig

### Edge Cases & Error Handling

- [x] A-017 R6: Submitting a raw literal secret in `POST /api/gig/mcp/install` (`env`), passing `env` with `url`, passing both `argv` and `url`, or passing a non-HTTP URL returns HTTP `400` before `gig` is invoked
- [x] A-018 R4: When `gig` is unavailable or the selected CLI supports only one approval mode (e.g. `pi`), `SpawnAgentDialog` hides the Approval selector cleanly without blocking spawn

### Code Quality

- [x] A-019 Pattern consistency: New Go and TypeScript code follows existing `gigfacts`/`api/gig_*`/`settings-agent-clis` patterns, uses named closed-set enums with `Parse*` functions and `//exhaustive:enforce` switches where appropriate, and avoids magic strings or duplicate utilities
- [x] A-020 Lint, tests, and build: `just lint`, `just test-backend`, `just test-frontend`, affected Playwright E2E specs, and `just build` all pass

### Security

- [x] A-021 R6: All new subprocess calls use `exec.CommandContext` with explicit argv slices and bounded timeouts (no shell strings); no secrets are logged, stored, or accepted as literal MCP env values; `--json` precedes `--` in stdio `gig mcp install` argv

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- should-fix — `app/backend/internal/gigfacts/testdata/gig:390` — Fallback rig fixture script `testdata/gig` has no `mcp` case arm, so unstubbed E2E runs hitting `GET /api/gig/mcp` on a gig-less host would hit `*) exit 2` (HTTP 500) instead of returning an empty schema-1 envelope.
- should-fix — `app/frontend/src/components/spawn-agent-dialog.tsx:154` — `effectivePresetName` returns `agentPresetInherited.name` verbatim when the inherited preset is `NO_AGENT_PRESET` (`"none"`), which does not match a preset row and hides the Approval selector instead of resolving `builtinName`.
- should-fix — `app/frontend/src/components/settings-agent-mcp.tsx:242-335` — `handleInstall` (~94 lines) duplicates the `installGigMcp` submission/reset/feedback/reload `try/catch/finally` block between the `stdio` and `http` branches; constructing the request payload first would halve the function and remove branch duplication.
- should-fix — `app/backend/internal/gigfacts/mcp.go:399-453` — `decodeMCPEnvelopeError` and `decodeMCPResultEnvelope` mirror `handleCLIActionExecError` and `decodeCLIInstallEnvelope` in `app/backend/internal/gigfacts/clis.go:169-247`; unifying on one package-private generic helper in `internal/gigfacts` would reduce duplication (`reuse-existing-utility`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Reuse `POST /api/riff` for optional `approval` instead of adding `/api/spawn` | `POST /api/riff` is HexoKit's sole web spawn route and Constitution IV forbids duplicate routes. | S:95 R:90 A:100 D:95 |
| 2 | Certain | Forward `--approval` to both `gig who` and `gig start`, and treat `gig who` exit-1 approval refusals as `ValidationErr` without dropping `--preset` | Verified live on `gig v0.7.0`; prevents silent preset drop and ensures the launched agent honors the chosen mode. | S:95 R:95 A:100 D:95 |
| 3 | Confident | Resolve selected CLI's `can.approval` in `SpawnAgentDialog` from `GET /api/gig/presets` + `GET /api/riff/presets` (and `showGigPreset` on non-`session` role), auto-resetting to `bypass` if unsupported | Zero new endpoints needed; cleanly handles multi-mode CLIs (`claude`, `codex`) and single-mode CLIs (`pi`). | S:80 R:85 A:75 D:75 |
| 4 | Certain | Decode exit-1 `gig mcp status --json` envelopes when stdout contains a valid schema-1 result array | Live `gig v0.7.0` exits `1` on stale/dangling rows while emitting full JSON on stdout; UI must still display those rows. | S:95 R:95 A:100 D:95 |
| 5 | Certain | Aggregate MCP servers in `AgentMcpSection` by `(name, owner)` with per-CLI badges and status pills | Avoids duplicating the same server up to 7 times across CLIs while keeping per-CLI status and targeting transparent. | S:85 R:90 A:90 D:85 |

5 assumptions (4 certain, 1 confident, 0 tentative).
