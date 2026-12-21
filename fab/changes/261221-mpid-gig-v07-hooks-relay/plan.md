# Plan: gig v0.7.0 Compatibility, Hooks Relay Migration & New Moments (H1)

**Change**: 261221-mpid-gig-v07-hooks-relay
**Intake**: `intake.md`

## Requirements

### Backend: `gigfacts` & `riff` `gig v0.7.0` Wrappers

#### R1: Dual-mode `gig hooks status` decode
`gigfacts.HooksStatus(ctx)` SHALL execute `gig hooks status --json` and decode the schema-1 `result` into `HooksStatusResult{CLIs []EventsStatusRow, Subscribers []SubscriberStatusRow}` (where `SubscriberStatusRow` carries `tool`, `argv`, `moments`, `clis`, `runnable`, `detail`). When `result` is a legacy JSON array (`[]EventsStatusRow`), `HooksStatus` SHALL fall back to decoding it into `HooksStatusResult{CLIs: rows}` so mixed-version environments degrade gracefully. A `null` result SHALL return `*gigsettings.UnavailableError`. `gigfacts.EventsStatus(ctx)` SHALL delegate to `HooksStatus(ctx)` and return `res.CLIs`. Non-zero exits carrying a valid schema-1 result envelope SHALL be treated as data, while error envelopes SHALL return `*gigsettings.RefusedError`.

- **GIVEN** `gig hooks status --json` returns `{"schema":1,"result":{"clis":[...],"subscribers":[...]}}` (with exit 0 or 1)
- **WHEN** `gigfacts.HooksStatus(ctx)` or `gigfacts.EventsStatus(ctx)` is called
- **THEN** `HooksStatus` returns both `CLIs` and `Subscribers` without error, and `EventsStatus` returns `CLIs`
- **GIVEN** an older `gig` returns a bare JSON array `{"schema":1,"result":[...]}`
- **WHEN** `gigfacts.HooksStatus(ctx)` or `gigfacts.EventsStatus(ctx)` is called
- **THEN** `CLIs` is decoded cleanly with an empty `Subscribers` slice and no error

#### R2: Hooks relay install, subscribe, and unsubscribe wrappers
`internal/gigfacts/events.go` SHALL provide:
- `RelayToolName = "gig"` and `RelayHookArgv(rk string) []string` returning `[]string{rk, "agent", "hook", "--gig-event"}` (retaining `HookArgv(rk)` for legacy compatibility),
- `Adopted []string` (`json:"adopted,omitempty"`) on `EventsResult`,
- `HooksInstallRelay(ctx, adoptTools, dryRun, clis)` executing `gig hooks install [--adopt <tool>]... [--cli <cli>]... --json [--dry-run]` bounded by `EventsTimeout` (30s) via `exec.CommandContext` (through `gigsettings.Exec`),
- `HooksSubscribe(ctx, tool, argv)` executing `gig hooks subscribe --by <tool> --json -- <argv...>` returning `HooksSubscribeResult{By, Path, Argv, Moments, CLIs, HooksInstalled}`,
- `HooksUnsubscribe(ctx, tool)` executing `gig hooks unsubscribe --by <tool> --json` returning `HooksUnsubscribeResult{By, Path, Removed}`.

- **GIVEN** `HooksInstallRelay(ctx, []string{"hexokit"}, true, []string{"claude"})` is called
- **WHEN** `gig` is invoked
- **THEN** the argv is `["hooks", "install", "--adopt", "hexokit", "--cli", "claude", "--json", "--dry-run"]` and `EventsResult.Adopted` decodes `["hexokit"]`
- **GIVEN** `HooksSubscribe(ctx, "hexokit", RelayHookArgv("/usr/bin/xk"))` is called
- **WHEN** `gig` is invoked
- **THEN** the argv is `["hooks", "subscribe", "--by", "hexokit", "--json", "--", "/usr/bin/xk", "agent", "hook", "--gig-event"]`
- **GIVEN** `HooksUnsubscribe(ctx, "hexokit")` is called when `hexokit` is not subscribed (exit 1 error envelope)
- **WHEN** `gig` returns an operational error envelope
- **THEN** `HooksUnsubscribe` returns a `*gigsettings.RefusedError`

#### R3: `gig context` subcommand migration and `minGigVersion` floor
`internal/riff/gig.go` SHALL invoke `gig context ls --json`, `gig context add hexokit -- xk gig-context`, and `gig context rm hexokit` (preserving `GigHookName = "hexokit"` and `GigHookArgv() = ["xk", "gig-context"]`). `cmd/xk/doctor_gig.go` SHALL set `minGigVersion = "v0.7.0"` and update error hints from `gig hook ls` to `gig context ls`.

- **GIVEN** `gig` is on PATH
- **WHEN** `riff.GigHooks`, `riff.GigHookAdd`, or `riff.GigHookRemove` is called
- **THEN** `gig` is invoked with `context ls --json`, `context add hexokit -- xk gig-context`, and `context rm hexokit` respectively
- **GIVEN** `gig --version` reports `v0.6.0` (below `v0.7.0`)
- **WHEN** `xk doctor` runs `gigVersionCheck`
- **THEN** the `gig version` check fails naming `v0.7.0` as the minimum required version

### CLI: `xk agent hook --gig-event` & New Moments

#### R4: Three new lifecycle moments (`compact`, `subagent_start`, `subagent_end`)
`cmd/xk/agent_hook.go` SHALL add `momentCompact` (`"compact"`), `momentSubagentStart` (`"subagent_start"`), and `momentSubagentEnd` (`"subagent_end"`) to `agentHookMoment`, `parseAgentHookMoment`, and `token()` (`//exhaustive:enforce`). All three SHALL map to `agentStateActive` in both `--gig-event` and legacy positional mode. In `appendHookContextUsageOps` (`//exhaustive:enforce`), `momentCompact` SHALL unset `@rk_pane_context_usage` and `@rk_pane_step_start` (post-compaction context-usage refresh bookkeeping without calling `gig`), while `momentSubagentStart` and `momentSubagentEnd` SHALL leave `@rk_pane_step_start` intact.

- **GIVEN** a tmux pane with existing `@rk_pane_context_usage` and `@rk_pane_step_start`
- **WHEN** `xk agent hook` fires for moment `compact` (in either `--gig-event` or legacy positional mode)
- **THEN** `@rk_pane_agent_state` (and legacy `@rk_agent_state`) is written as `active:<epoch>[:<pid>]`, `@rk_pane_context_usage` and `@rk_pane_step_start` are unset in the same batched tmux write, and zero `gig` subprocesses are spawned
- **GIVEN** a tmux pane
- **WHEN** `xk agent hook` fires for `subagent_start` or `subagent_end`
- **THEN** `@rk_pane_agent_state` is written as `active:<epoch>[:<pid>]` and `@rk_pane_step_start` is preserved

#### R5: `xk agent hook --gig-event` schema-1 `NormalizedEvent` mode
`newAgentHookCmd` SHALL accept a `--gig-event` boolean flag (preserving the strict never-fail exit-0 contract across both `xk agent hook` and the hidden alias `xk agent-hook`, and keeping legacy positional-token invocation fully working). When `--gig-event` is set, `xk agent hook` SHALL decode `gig`'s schema-1 `NormalizedEvent` JSON from stdin (TTY-guarded, 1 MiB bounded, single-object decode):
- Reject garbage, empty, non-schema-1 stdin, malformed `cli`, or unknown `moment` silently with exit 0 and zero tmux writes.
- Resolve session ID from `event.SessionID`, falling back to the substring after the first `:` in `event.Chat`.
- Decode `event.Raw` (when a JSON object) into `hookInput` (filling `Source` from `event.Source` when absent) so Codex projection (`codexHookState`), `Stop` + `last_assistant_message` result stamping, and transcript paths continue working.
- On `session_start`, write boot-ready `idle` + session stamp when `!event.MidTurn`, and stamp session identity without clobbering `active` (while unsetting `@rk_pane_context_usage` / `@rk_pane_step_start`) when `event.MidTurn == true`.
- On `idle`, honor `event.Idle` and `event.Cancelled`: if `event.Cancelled` is true, stamp `cancelled|<agent>:<sessionID>` to `@rk_pane_agent_turn` before writing `idle`; if `!event.Idle && !event.Cancelled`, withhold the `idle` write while still stamping `@rk_pane_agent_session`.
- When `event.PID != nil && *event.PID > 0`, use `*event.PID` directly without invoking the `$PPID` ancestor walk (`resolveAgentPID`); fall back to `resolveAgentPID` only when `event.PID == nil || *event.PID <= 0`. Retain `fromCodexServer` and `nestedPaneAgent` guards.

- **GIVEN** `$TMUX_PANE=%5` and stdin carries a valid schema-1 `NormalizedEvent` with `cli:"claude"`, `moment:"tool_start"`, `session_id:"abc"`, `pid:48123`
- **WHEN** `xk agent hook --gig-event` runs
- **THEN** `@rk_pane_agent_state` is written as `active:<epoch>:48123`, `@rk_pane_agent_session` is `claude:abc`, and the `$PPID` ancestor walk is not executed
- **GIVEN** `$TMUX_PANE=%5` and stdin carries `{"schema":1,"cli":"agy","moment":"idle","session_id":"c1","idle":false,"cancelled":false}`
- **WHEN** `xk agent hook --gig-event` runs
- **THEN** `@rk_pane_agent_session` is stamped `agy:c1` and `@rk_pane_agent_state` is NOT written
- **GIVEN** `$TMUX_PANE=%5` and stdin carries `{"schema":1,"cli":"agy","moment":"idle","session_id":"c1","idle":false,"cancelled":true}`
- **WHEN** `xk agent hook --gig-event` runs
- **THEN** `@rk_pane_agent_turn` is set to `cancelled|agy:c1` before `@rk_pane_agent_state` is set to `idle:<epoch>[:<pid>]`
- **GIVEN** `$TMUX_PANE=%5` and stdin carries garbage bytes or `{"schema":2,...}`
- **WHEN** `xk agent hook --gig-event` runs
- **THEN** the command exits 0 with zero stdout/stderr and zero tmux invocations

### CLI: `xk agent setup`, `xk agent teardown`, & `xk doctor`

#### R6: `xk agent setup` relay install + adoption + subscriber registration
`agentInstallStep` (`cmd/xk/agent_setup.go`) SHALL migrate installation to `gig`'s hooks relay:
1. Inspect `gigfacts.HooksStatus(ctx)` and dry-run `gigfacts.HooksInstallRelay(ctx, []string{gigfacts.ToolName}, true, nil)`.
2. Treat work as pending when any relay preview row is not `NothingToDo()`, any legacy `tool == "hexokit"` CLI row remains, any `tool == "gig"` status row is stale/dangling, or the `hexokit` subscriber is absent, has a different argv from `gigfacts.RelayHookArgv(hookBin)`, or is not runnable.
3. When nothing is pending, report `"agent hooks already installed — nothing to do."`, report any pre-gig legacy entries, and run `repairFactsCacheOnConsent` without prompting.
4. Otherwise show one unified preview naming `gig hooks install --adopt hexokit` (when relay work is pending) and `gig hooks subscribe --by hexokit -- <hookBin> agent hook --gig-event` (when subscriber work is pending), gated by one `cons.authorizeWrite` prompt (preserving `--dry-run`, `--yes`, and non-TTY refusal semantics).
5. On consent, refresh the facts cache, run `gigfacts.HooksInstallRelay(ctx, []string{gigfacts.ToolName}, false, approved)` for the preview-approved CLIs (when relay work is pending and `len(approved) > 0`), and run `gigfacts.HooksSubscribe(ctx, gigfacts.ToolName, gigfacts.RelayHookArgv(hookBin))`.
`agent_setup_gig_hook.go` SHALL update its display commands and copy from `gig hook add|rm` to `gig context add|rm`.

- **GIVEN** a host with legacy `gig-events:hexokit` hooks and no `hexokit` subscriber
- **WHEN** `xk agent setup --yes` runs
- **THEN** `gig hooks install --adopt hexokit --cli ... --json` is called for the approved CLIs followed by `gig hooks subscribe --by hexokit --json -- <hookBin> agent hook --gig-event` and `gig context add hexokit -- xk gig-context`
- **GIVEN** `gig` relay hooks are already current and `hexokit` is subscribed with matching runnable argv
- **WHEN** `xk agent setup` runs
- **THEN** it reports `"agent hooks already installed — nothing to do."` without prompting or mutating configs

#### R7: `xk agent setup --uninstall` and `xk agent teardown` preserve `gig` relay hooks
`agentTeardownStep` (`cmd/xk/agent_setup.go` / `agent_teardown.go`) SHALL unsubscribe `hexokit` via `gigfacts.HooksUnsubscribe(ctx, gigfacts.ToolName)` and NEVER invoke `gig hooks rm` on `gig`'s own relay hooks (`gig-events:gig`). If leftover legacy direct `tool == "hexokit"` CLI entries exist (unmigrated host), teardown SHALL also preview and remove those via `gigfacts.EventsRemove` (preserving unsafe-file protection), alongside pre-gig `xk` legacy removals (`scanLegacy`). `gigEntriesGone` SHALL be true only when `hexokit` is unsubscribed and no `gig-events:hexokit` entries remain.

- **GIVEN** a host with `gig` relay hooks installed and `hexokit` subscribed
- **WHEN** `xk agent setup --uninstall --yes` or `xk agent teardown --yes` runs
- **THEN** `gig hooks unsubscribe --by hexokit --json` is called, `gig` relay hooks are NOT removed, and `gig context rm hexokit` removes the context provider on `--uninstall`
- **GIVEN** an unmigrated host with legacy `gig-events:hexokit` entries and no subscriber
- **WHEN** `xk agent teardown --yes` runs
- **THEN** legacy `gig-events:hexokit` entries are removed via `gig events rm --by hexokit` while `gig-events:gig` is untouched

#### R8: `xk doctor` verifies `gig` relay hooks, `hexokit` subscriber, and `gig context`
`agentHooksCheck` (`cmd/xk/doctor.go`) SHALL read `gigfacts.HooksStatusResult` (through `eventsStatusFn`) and verify:
- Missing or `< v0.7.0` `gig` → skipped-OK referencing `gig version`.
- File-level error rows (`tool == "" || tool == "*"`) → FAIL with CLI, path, detail, and repair advice.
- `tool == "gig"` relay rows: stale (`!Current`) or dangling (`Runnable != nil && !*Runnable`) → FAIL; `!Present` → warning; healthy → counted as covered CLIs.
- `hexokit` subscriber in `Subscribers`: `!Runnable` → FAIL naming detail and `re-run xk agent setup`; missing while `tool == "gig"` or `tool == "hexokit"` rows exist → FAIL naming `xk agent setup`; present & runnable while zero `tool == "gig"` rows exist and installed event CLIs exist → FAIL naming `xk agent setup`.
- Leftover direct `tool == "hexokit"` rows → FAIL naming `xk agent setup` to adopt into gig's relay.
- Pre-gig legacy entries (`scanLegacy`) → FAIL naming teardown + setup.
- Uncovered installed event-capable CLIs → WARN (`OK: true, Warn: true`).
- Healthy relay rows + runnable `hexokit` subscriber + all installed CLIs covered → OK naming the covered CLIs.
- Neither relay rows, `hexokit` rows, nor `hexokit` subscriber, and zero uncovered CLIs → OK (`not installed (optional)`).
`gigContextHookCheck` (`cmd/xk/doctor_gig.go`) SHALL verify `gig context ls --json` contains `hexokit` with `["xk", "gig-context"]`.

- **GIVEN** `gig` v0.7.0 reports current runnable `tool == "gig"` rows for all installed CLIs and a runnable `hexokit` subscriber
- **WHEN** `xk doctor` runs `agentHooksCheck`
- **THEN** the `agent hooks` check passes (`OK: true, Warn: false`)
- **GIVEN** `tool == "gig"` relay rows are healthy but `hexokit` is missing from `subscribers` (or `runnable: false`)
- **WHEN** `xk doctor` runs `agentHooksCheck`
- **THEN** the `agent hooks` check fails (`OK: false`) with a clear hint naming `xk agent setup`

### Testdata, Cleanup & PR Evidence

#### R9: `v0.7.0` testdata & stub sync and dead `gemini` runtime cleanup
- `app/backend/internal/gigfacts/testdata/clis-full.json` SHALL be synced to `gig v0.7.0` (`gig clis --json --full`, 7 shipped CLIs: `agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`; `gemini` removed).
- `app/backend/internal/gigfacts/testdata/gig` and `app/backend/internal/testutil/gig.go` SHALL default to `v0.7.0`, support `hooks` (and `events`), `hooks install [--adopt ...]`, `hooks status` object shape `{"clis": [...], "subscribers": [...]}`, `hooks subscribe` / `unsubscribe`, and `context` (and `hook`) `ls|add|rm`.
- Dead `case "gemini":`, `cancellationGeminiLog`, and `validGeminiPath` SHALL be pruned from `app/backend/internal/tmux/agent_codex.go` and `app/backend/internal/tmux/agent_cancel.go` (and `agent_cancel_test.go` updated), while `gemini` SHALL remain in `app/backend/cmd/xk/agent_setup_legacy.go` for pre-gig legacy teardown.

- **GIVEN** `just test-backend` runs against the refreshed fixtures and stubs
- **WHEN** all Go packages compile and run tests
- **THEN** all backend tests pass with 7 CLIs in `testdata/clis-full.json`, zero references to `cancellationGeminiLog`, and legacy `~/.gemini/settings.json` teardown tests still passing

#### R10: CLI demo & Before/After PR evidence
`app/backend/tests/demo/gig-v07-hooks-relay.demo` SHALL be added exercising `xk agent setup`, `xk agent hook --gig-event` (including `compact`, `subagent_start`, `subagent_end`), `xk doctor`, and `xk agent setup --uninstall` on the isolated demo rig, and `app/backend/tests/demo/doctor-gig-version.demo` SHALL be updated for the `v0.7.0` floor. `just demo gig-v07-hooks-relay --before` SHALL succeed.

- **GIVEN** the isolated demo rig with `testdata/gig`
- **WHEN** `just demo gig-v07-hooks-relay --before` and `just test-demo` run
- **THEN** both succeed without touching live daemons or real user configs

### Non-Goals

- No frontend/UI changes, no new HTTP routes, no MCP/auth/quota/streaming changes (deferred to H2–H5).
- No edits to `gig` or `fab-kit`.
- Do not remove `gemini` from `app/backend/cmd/xk/agent_setup_legacy.go` (required for pre-gig legacy teardown).

### Design Decisions

#### Dual-mode status & hook decode for zero-downtime upgrade
**Decision**: Decode `gig hooks status --json` as `{"clis": [...], "subscribers": [...]}` first with fallback to legacy `[]EventsStatusRow`, and add `--gig-event` to `xk agent hook` while keeping legacy positional-token invocation intact.
**Why**: Running agent sessions snapshot hook config at session start and mixed-version environments may temporarily run an older `gig`; dual-mode decode prevents dropped agent state and brittle upgrade failures.
**Rejected**: Hard-cutting over to v0.7-only decode and removing positional hook syntax immediately — would break in-flight agent sessions before restart.
*Introduced by*: 261221-mpid-gig-v07-hooks-relay

#### Never uninstall `gig`'s relay hooks on HexoKit teardown
**Decision**: `xk agent setup --uninstall` and `xk agent teardown` call `gig hooks unsubscribe --by hexokit` (and `gig context rm hexokit` on uninstall), never `gig hooks rm` for `gig`'s own relay hooks.
**Why**: Under `gig v0.7.0`'s relay model, `gig` owns a single hook per CLI shared by all subscribed tools (e.g. `hexokit`, `tu`, `fab`); uninstalling HexoKit must not break other subscribers.
**Rejected**: Calling `gig hooks rm` during HexoKit uninstall — would silently sever lifecycle events for every other subscribed toolkit tool.
*Introduced by*: 261221-mpid-gig-v07-hooks-relay

## Tasks

### Phase 1: Setup & Testdata Sync

- [x] T001 Refresh `app/backend/internal/gigfacts/testdata/clis-full.json` from live `gig v0.7.0` (`gig clis --json --full`, 7 CLIs), update `app/backend/internal/gigfacts/testdata/gig` to `v0.7.0` (`hooks install [--adopt]`, `hooks status` object shape, `hooks subscribe|unsubscribe`, `context ls|add|rm`, drop retired `gemini` cases), and update `app/backend/internal/testutil/gig.go` (`GigStub`) to default to `v0.7.0` with `hooks` + `subscribe`/`unsubscribe` + `context` + object-shaped `HooksStatus` support <!-- R9 -->

### Phase 2: Core Implementation

- [x] T002 Implement `HooksStatusResult`, `SubscriberStatusRow`, `RelayToolName`, `RelayHookArgv`, `EventsResult.Adopted`, dual-mode `HooksStatus` / `EventsStatus`, `HooksInstallRelay`, `HooksSubscribe`, and `HooksUnsubscribe` in `app/backend/internal/gigfacts/events.go` and add unit tests in `app/backend/internal/gigfacts/events_test.go` and `app/backend/internal/gigfacts/gigfacts_test.go` <!-- R1, R2 -->
- [x] T003 [P] Update `GigHooks`, `GigHookAdd`, and `GigHookRemove` in `app/backend/internal/riff/gig.go` to invoke `gig context ls|add|rm`, bump `minGigVersion` to `"v0.7.0"` and update error hints in `app/backend/cmd/xk/doctor_gig.go`, and update unit tests in `app/backend/internal/riff/gig_test.go` and `app/backend/cmd/xk/gig_hook_test.go` <!-- R3 -->
- [x] T004 [P] Prune dead `case "gemini":`, `cancellationGeminiLog`, and `validGeminiPath` from `app/backend/internal/tmux/agent_codex.go`, `app/backend/internal/tmux/agent_cancel.go`, `app/backend/internal/tmux/tmux.go` (comment), and `app/backend/internal/tmux/agent_cancel_test.go` (leaving `cmd/xk/agent_setup_legacy.go` untouched) <!-- R9 -->
- [x] T005 Add `momentCompact`, `momentSubagentStart`, `momentSubagentEnd` (including `appendHookContextUsageOps` post-compaction unsets) and `--gig-event` schema-1 `NormalizedEvent` decoding (with `session_id`/`chat`, `mid_turn`, `idle`, `cancelled`, `pid` direct use / fallback, `raw` decode for Codex & `Stop` results, and never-fail exit-0 contract) in `app/backend/cmd/xk/agent_hook.go`, with comprehensive unit tests in `app/backend/cmd/xk/agent_hook_test.go` and `app/backend/cmd/xk/agent_hook_moments_test.go` <!-- R4, R5 -->

### Phase 3: Integration & Edge Cases

- [x] T006 Migrate `agentInstallStep` and `agentTeardownStep` in `app/backend/cmd/xk/agent_setup.go`, `app/backend/cmd/xk/agent_teardown.go`, and `app/backend/cmd/xk/agent_setup_gig_hook.go` to `gig hooks install --adopt hexokit` + `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event` + `gig context add|rm` (and `gig hooks unsubscribe --by hexokit` on uninstall/teardown without removing `gig`'s relay hooks), and update tests in `app/backend/cmd/xk/agent_hooks_step_test.go` and `app/backend/cmd/xk/agent_setup_test.go` <!-- R6, R7 -->
- [x] T007 Update `eventsStatusFn` and `agentHooksCheck` in `app/backend/cmd/xk/doctor.go` (and `app/backend/cmd/xk/main_test.go`) to verify `gig` relay rows (`tool == "gig"`), `hexokit` subscriber presence & runnability, leftover legacy `tool == "hexokit"` rows, pre-gig legacy entries, and uncovered installed CLIs, and update/expand tests in `app/backend/cmd/xk/doctor_agent_hooks_test.go` and `app/backend/cmd/xk/doctor_test.go` <!-- R8 -->

### Phase 4: Polish & Demo Evidence

- [x] T008 Add `app/backend/tests/demo/gig-v07-hooks-relay.demo`, update `app/backend/tests/demo/doctor-gig-version.demo` (and verify `agent-setup-gig.demo`), run `just lint`, `just test-backend`, `just test-demo`, and `just demo gig-v07-hooks-relay --before` to verify all gates pass cleanly <!-- R10 -->

## Execution Order

- T001 blocks T002, T003, T005, T006, T007 (shared testdata and `GigStub`).
- T002 blocks T006 and T007 (`gigfacts` relay/subscribe/status API).
- T003, T004, T005 can execute independently after T001.
- T008 runs last after all code and tests are green.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `gigfacts.HooksStatus` decodes both v0.7 object `{"clis": [...], "subscribers": [...]}` and v0.6 array `[]EventsStatusRow` responses, and `gigfacts.EventsStatus` returns `CLIs` cleanly
- [x] A-002 R2: `gigfacts.HooksInstallRelay`, `HooksSubscribe`, `HooksUnsubscribe`, and `RelayHookArgv` construct exact schema-1 `gig hooks` argvs and decode results/errors properly
- [x] A-003 R3: `internal/riff/gig.go` calls `gig context ls|add|rm` and `cmd/xk/doctor_gig.go` enforces `minGigVersion = "v0.7.0"`
- [x] A-004 R4: `xk agent hook` maps `compact`, `subagent_start`, and `subagent_end` to `active` in both `--gig-event` and legacy mode, and `compact` unsets `@rk_pane_context_usage` and `@rk_pane_step_start` without invoking `gig`
- [x] A-005 R5: `xk agent hook --gig-event` decodes schema-1 `NormalizedEvent` on stdin covering all 10 moments, `session_id`/`chat`, `mid_turn`, `idle`, `cancelled`, direct `pid` (skipping ancestor walk when `pid > 0`), and `raw` (Codex projection + `Stop` result)
- [x] A-006 R6: `xk agent setup` installs/adopts via `gig hooks install --adopt hexokit`, subscribes via `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event`, and registers `gig context add hexokit -- xk gig-context`
- [x] A-007 R7: `xk agent setup --uninstall` and `xk agent teardown` unsubscribe `hexokit` (and remove leftover legacy `hexokit` / pre-gig entries) without ever removing `gig`'s relay hooks (`gig-events:gig`)
- [x] A-008 R8: `xk doctor` passes when `gig` relay rows (`tool == "gig"`), runnable `hexokit` subscriber, and `gig context` are healthy, and fails clearly when the `hexokit` subscriber is missing or unrunnable or relay hooks are stale/dangling
- [x] A-009 R9: `testdata/clis-full.json`, `testdata/gig`, and `internal/testutil/gig.go` are synced to `gig v0.7.0` (7 CLIs), dead `gemini` cancellation code is pruned from `internal/tmux/`, and `cmd/xk/agent_setup_legacy.go` retains `gemini` teardown
- [x] A-010 R10: `app/backend/tests/demo/gig-v07-hooks-relay.demo` exists and passes `just demo gig-v07-hooks-relay --before` and `just test-demo`

### Behavioral Correctness

- [x] A-011 R5: Legacy positional `xk agent hook --agent <cli> <moment>` (and hidden alias `xk agent-hook`) continues working identically for running sessions that have not restarted
- [x] A-012 R6: Running `xk agent setup` when relay hooks are current and `hexokit` is already subscribed with matching runnable argv reports nothing to do without prompting or rewriting configs

### Removal Verification

- [x] A-013 R9: `cancellationGeminiLog`, `validGeminiPath`, and `case "gemini":` are removed from `app/backend/internal/tmux/agent_codex.go` and `app/backend/internal/tmux/agent_cancel.go` with no dead code remaining

### Scenario Coverage

- [x] A-014 R5: Unit tests exercise all 10 moments in `--gig-event` mode plus `mid_turn: true`, `idle: false`, `cancelled: true`, `pid > 0` (asserting ancestor walk skipped), `pid: null` (fallback walk), and Codex `raw` projection
- [x] A-015 R6: Tests verify `xk agent setup` adopts legacy `gig-events:hexokit` hooks and subscribes `hexokit` without leaving duplicate `gig-events:hexokit` entries, and honors `--dry-run`, `--yes`, and non-TTY consent refusal
- [x] A-016 R8: Tests verify `xk doctor` handles healthy relay + subscriber, missing subscriber, unrunnable subscriber, stale/dangling relay row, leftover legacy `tool == "hexokit"` row, uncovered installed CLIs, and `< v0.7.0` gig

### Edge Cases & Error Handling

- [x] A-017 R5: `xk agent hook --gig-event` exits 0 with zero output and zero tmux calls on empty stdin, garbage JSON, non-schema-1 event, invalid `cli`, unknown `moment`, or unset `$TMUX_PANE`
- [x] A-018 R1: `gigfacts.HooksStatus` returns `*gigsettings.UnavailableError` on `null` result, `*gigsettings.RefusedError` on error envelope, and succeeds on exit-1 valid status envelope

### Code Quality

- [x] A-019 Pattern consistency: New code follows naming, `//exhaustive:enforce` switch discipline, and structural patterns of surrounding `gigfacts`, `riff`, `tmux`, and `cmd/xk` packages; `just lint` passes cleanly
- [x] A-020 No unnecessary duplication: Existing `gigsettings.Exec`, `readEventsEnvelope`, `hookOptionBatch`, and `consent.authorizeWrite` helpers are reused
- [x] A-021 Process safety & hot-path rule: Every subprocess uses `exec.CommandContext` with explicit argv slices and bounded timeout; `xk agent hook` makes zero `gig` calls on the hot path
- [x] A-022 Test suite green: `just test-backend` and `just test-demo` pass with zero failures

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/cmd/xk/agent_setup.go:1310` (`gigEventsCommandLine` `uninstall == false` branch) — unreachable after `agentInstallStep` switched to `gigRelayInstallCommandLine()`; only teardown calls `gigEventsCommandLine(true)`.
- `app/backend/internal/gigfacts/events.go:189` (`EventsInstall`) — no production callers remain after `agentInstallStep` migrated to `HooksInstallRelay`; currently called only by `events_test.go`.
- `app/backend/internal/gigfacts/events.go:309` (`EventsStatus`) — no production callers remain after `doctor.go` and `agent_setup.go` migrated to `HooksStatus`; retained intentionally per R1 for backwards compatibility and removable once no external/test callers need the slice-only wrapper.
- `app/backend/internal/gigfacts/events.go:166` (`HookArgv`, `HookFormat`) — no production callers remain after relay migration; retained per R2 for legacy direct-mode test coverage (`agent_codex_e2e_test.go`, `agent_setup_ownership_test.go`, `agent_hook_test.go`).

## Deferred Findings

- should-fix — `app/backend/cmd/xk/agent_setup.go:1068` — `legacyEventsRecordPath` prioritizes `$XDG_CONFIG_HOME/gig/events.d/hexokit.yaml` over `$HOME/.config/gig/events.d/hexokit.yaml`, whereas live `gig v0.7.0` writes `events.d/hexokit.yaml` under `$HOME/.config/gig/` even when `XDG_CONFIG_HOME` is set elsewhere; check both (or `$HOME/.config/gig/events.d/hexokit.yaml` alongside `XDG_CONFIG_HOME`) so an orphaned legacy record on a host with a custom `XDG_CONFIG_HOME` is always detected during teardown.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Bump `minGigVersion` to `v0.7.0` in `cmd/xk/doctor_gig.go` | Locked by plan § Decisions. | S:100 R:95 A:100 D:100 |
| 2 | Certain | Dual-decode `gig hooks status --json` (object first, legacy array fallback) in `HooksStatus` and delegate `EventsStatus` to it | Locked by plan § Decisions; preserves existing `EventsStatus` signature while adding `HooksStatus` for subscriber inspection. | S:100 R:95 A:100 D:100 |
| 3 | Certain | `xk agent hook --gig-event` decodes `NormalizedEvent` (`session_id` with `chat` fallback, `raw` into `hookInput`, direct `pid` when `> 0`) while keeping legacy positional mode working | Locked by plan § Decisions and verified live against `gig v0.7.0` `gig hooks emit`. | S:95 R:90 A:95 D:95 |
| 4 | Certain | `compact`, `subagent_start`, `subagent_end` map to `active`, and `compact` unsets `@rk_pane_context_usage` + `@rk_pane_step_start` without calling `gig` | Locked by plan § Decisions and Constitution Principle III (zero `gig` calls on hook hot path). | S:100 R:95 A:100 D:100 |
| 5 | Certain | `xk agent setup` installs/adopts via `gig hooks install --adopt hexokit` + `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event` + `gig context add`; uninstall/teardown unsubscribes `hexokit` and never removes `gig`'s relay hooks | Locked by plan § Decisions and Brief H1 Part 3. | S:100 R:90 A:100 D:100 |
| 6 | Certain | Sync testdata/stubs to 7 CLIs (`v0.7.0`), prune dead `gemini` cancellation code in `internal/tmux/`, and retain `gemini` in `cmd/xk/agent_setup_legacy.go` | Locked by plan § Decisions and Brief H1 Part 4. | S:100 R:95 A:100 D:100 |

6 assumptions (6 certain, 0 confident, 0 tentative).
