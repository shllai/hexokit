# Intake: gig v0.7.0 Compatibility, Hooks Relay Migration & New Moments (H1)

**Change**: 261221-mpid-gig-v07-hooks-relay
**Created**: 2026-12-21

## Origin

> Execute step H1 (gig v0.7.0 compatibility (gig hooks status object decode, minGigVersion = v0.7.0), hooks relay migration (gig hooks install --adopt hexokit + gig hooks subscribe + gig context), xk agent hook --gig-event + 3 new moments (compact, subagent_start, subagent_end), doctor & testdata sync) of the plan at /home/ubuntu/code/shllai/hexokit/fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md. Read the whole plan first (Decisions and Rules bind you), then implement only the H1 Brief.

Initiated as a one-shot step execution from the multi-step `HexoKit × gig v0.7.0` adoption plan (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`, Step **H1** of H1 → H5). All binding architectural choices are pre-settled in the plan's **Decisions** table and **Rules** section and captured verbatim below. Live `gig v0.7.0` CLI contracts (`gig hooks status --json`, `gig hooks install --adopt hexokit --dry-run --json`, `gig hooks subscribe|unsubscribe --json`, `gig hooks emit`, `gig context ls --json`) were verified directly against `/home/ubuntu/.local/share/shll/bin/gig`.

## Why

1. **Immediate `gig v0.7.0` compatibility breakage.** `gig v0.7.0` changed `gig hooks status --json` (and its `gig events status --json` alias) from a bare JSON array `[]EventsStatusRow` to an object `{"clis": [...], "subscribers": [...]}`. `gigfacts.EventsStatus` currently unmarshals `result` directly into `[]EventsStatusRow`, failing with `cannot unmarshal object into Go value of type []gigfacts.EventsStatusRow` whenever `xk agent setup` or `xk doctor` runs against `gig v0.7.0`.
2. **Legacy per-tool hook installation & per-CLI payload leakage.** `xk agent setup` still installs HexoKit's hook command directly into all 7 agent CLI configs via `gig events install --by hexokit -- <xk> agent hook --agent {cli} --chat-field=…`, and `xk agent hook` does not handle the 3 new `gig v0.7.0` lifecycle moments (`compact`, `subagent_start`, `subagent_end`). Migrating to `gig`'s hooks relay (`gig hooks install --adopt hexokit` + `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event`) lets `gig` own a single relay hook per agent CLI and fan out normalized schema-1 events to subscribers — eliminating agent CLI config churn when HexoKit changes, avoiding duplicate entries when other toolkit tools subscribe, and automatically covering new CLIs and moments added in `gig`.
3. **Subcommand renames & retired CLI drift.** `gig v0.7.0` promotes `gig hooks` (over `gig events`) and `gig context` (over `gig hook`) and retires `gemini` (shipping 7 verified CLIs: `agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`). Raising `minGigVersion` to `v0.7.0`, syncing testdata/stubs, and pruning dead `gemini` cancellation runtime code keeps HexoKit aligned with `gig` per Constitution Principle III (*Wrap, Don't Reinvent*).

## What Changes

### Part 1 — `gigfacts` status/subscribe/context wrappers & `minGigVersion`

1. **Dual-mode hooks status decode (`app/backend/internal/gigfacts/events.go`)**:
   - Add `RelayToolName = "gig"` alongside `ToolName = "hexokit"`.
   - Add `SubscriberStatusRow` and `HooksStatusResult` matching `gig hooks status --json` (schema 1):
     ```go
     type SubscriberStatusRow struct {
         Tool     string   `json:"tool"`
         Argv     []string `json:"argv"`
         Moments  []string `json:"moments"`
         CLIs     []string `json:"clis"`
         Runnable bool     `json:"runnable"`
         Detail   string   `json:"detail"`
     }

     type HooksStatusResult struct {
         CLIs        []EventsStatusRow     `json:"clis"`
         Subscribers []SubscriberStatusRow `json:"subscribers"`
     }
     ```
   - Add `HooksStatus(ctx context.Context) (HooksStatusResult, error)` calling `gig hooks status --json`. Decode `result` as `HooksStatusResult` (`{"clis": [...], "subscribers": [...]}`) first; if `result` is a JSON array, fall back to decoding legacy `[]EventsStatusRow` into `HooksStatusResult{CLIs: rows}` so mixed-version environments degrade gracefully. Reject `null` results as `*gigsettings.UnavailableError`.
   - Update `EventsStatus(ctx context.Context) ([]EventsStatusRow, error)` to delegate to `HooksStatus(ctx)` and return `res.CLIs` (preserving signature compatibility for any existing callers while gaining v0.7 object + v0.6 array dual-decode).
2. **Relay install, subscribe, and unsubscribe wrappers (`app/backend/internal/gigfacts/events.go`)**:
   - Add `Adopted []string` (`json:"adopted,omitempty"`) to `EventsResult`.
   - Add `RelayHookArgv(rk string) []string` returning `[]string{rk, "agent", "hook", "--gig-event"}`. Retain `HookArgv(rk)` for legacy direct-install compatibility and tests.
   - Add `HooksInstallRelay(ctx context.Context, adoptTools []string, dryRun bool, clis []string) (EventsResult, error)` running:
     `gig hooks install [--adopt <tool>]... [--cli <cli>]... --json [--dry-run]`
     bounded by `EventsTimeout` (30s) via `readEventsResult` (treating exit 1 with a valid schema-1 envelope as data and error envelopes as `*gigsettings.RefusedError`).
   - Add `HooksSubscribeResult` (`by`, `path`, `argv`, `moments`, `clis`, `hooks_installed`) and `HooksSubscribe(ctx context.Context, tool string, argv []string) (HooksSubscribeResult, error)` running:
     `gig hooks subscribe --by <tool> --json -- <argv...>`
   - Add `HooksUnsubscribeResult` (`by`, `path`, `removed`) and `HooksUnsubscribe(ctx context.Context, tool string) (HooksUnsubscribeResult, error)` running:
     `gig hooks unsubscribe --by <tool> --json`
     (note: `gig` exits 1 with an operational error envelope `"subscriber \"<tool>\" is not subscribed"` when absent; surface as `*gigsettings.RefusedError` or detect cleanly in teardown).
3. **Context provider wrappers (`app/backend/internal/riff/gig.go`)**:
   - Update `GigHooks` → `gig context ls --json`, `GigHookAdd` → `gig context add hexokit -- xk gig-context`, and `GigHookRemove` → `gig context rm hexokit`. Keep `GigHookName = "hexokit"` and `GigHookArgv() = []string{"xk", "gig-context"}` unchanged. Update error message prefixes (`gig context ls: ...`).
4. **Minimum `gig` version (`app/backend/cmd/xk/doctor_gig.go`)**:
   - Bump `minGigVersion` from `"v0.5.17"` to `"v0.7.0"` and update the comment and `gigContextHookCheck` error hint (`gig context ls failed: ...`).

### Part 2 — `xk agent hook --gig-event` & 3 New Moments

1. **Three new moments (`app/backend/cmd/xk/agent_hook.go`)**:
   - Add `momentCompact` (`"compact"`), `momentSubagentStart` (`"subagent_start"`), and `momentSubagentEnd` (`"subagent_end"`) to `agentHookMoment`, `parseAgentHookMoment`, and `token()` (`//exhaustive:enforce`).
   - All three map to `agentStateActive` in both `--gig-event` and legacy positional mode.
   - In `appendHookContextUsageOps` (`//exhaustive:enforce`):
     - `momentCompact`: unset `@rk_pane_context_usage` and `@rk_pane_step_start` (post-compaction context-usage refresh bookkeeping, matching mid-turn compaction `session_start`, with zero `gig` calls on the hook hot path per Constitution Principle III).
     - `momentSubagentStart` / `momentSubagentEnd`: leave `@rk_pane_step_start` intact (no-op in context-usage bookkeeping, matching `momentToolStart`).
2. **`--gig-event` mode (`app/backend/cmd/xk/agent_hook.go`)**:
   - Add `--gig-event` boolean flag to `newAgentHookCmd` (automatically available on both `xk agent hook` and the permanent hidden alias `xk agent-hook`, preserving the full never-fail exit-0 contract: `ArbitraryArgs`, `FParseErrWhitelist{UnknownFlags: true}`, `SilenceErrors`/`SilenceUsage`, `SetFlagErrorFunc(→ nil)`, `RunE` always returns `nil`).
   - Keep legacy positional-token invocation (`xk agent hook --agent <cli> [--chat-field=…] <moment>`) 100% functional so running agent sessions never drop state before restart.
   - When `--gig-event` is set, read `gig`'s schema-1 `NormalizedEvent` JSON from stdin using the same TTY-guarded, 1 MiB bounded, single-object decoder:
     ```json
     {
       "schema": 1,
       "cli": "claude",
       "moment": "tool_start",
       "session_id": "6f1c2a9e-...",
       "chat": "claude:6f1c2a9e-...",
       "source": "startup",
       "mid_turn": false,
       "idle": false,
       "cancelled": false,
       "pid": 48123,
       "observed_at": "2026-12-21T03:45:12.345Z",
       "raw": {}
     }
     ```
   - Behavioral rules in `--gig-event` mode:
     - Garbage / empty / non-schema-1 stdin, invalid `cli`, or unknown `moment` → silent no-op, exit 0, zero tmux calls.
     - `$TMUX_PANE` unset → silent no-op, exit 0, zero subprocesses.
     - Canonicalize `event.CLI` through `cachedHookCLI` + `canonicalAgentName` (reads seed cache only, never invokes `gig`).
     - Extract `sessionID`: use `event.SessionID` when non-empty; otherwise, if `event.Chat` contains `:`, use the substring after the first `:`.
     - Parse `event.Raw` (when present as a JSON object) into `hookInput` (populating `Source` from `event.Source` when absent in `raw`) so Codex projection (`codexHookState`), `in.Event` (`hook_event_name` for `Stop` + `last_assistant_message` result stamping), and `in.TranscriptPath` work identically to legacy mode.
     - **`session_start`**: when `!event.MidTurn`, perform the boot-ready `idle` stamp + session stamp; when `event.MidTurn == true`, stamp session identity without clobbering live `active` state (and trigger mid-turn compaction context-usage unset).
     - **`idle`**: honor `event.Idle` (already gated by `gig` on `agy`'s `fullyIdle`) and `event.Cancelled` (`USER_CANCELED`). If `event.Cancelled` is true, record `cancelled|<agent>:<sessionID>` in `@rk_pane_agent_turn` before writing `idle` (even if `event.Idle` is false). If `!event.Idle && !event.Cancelled`, withhold the `idle` state write while still stamping `@rk_pane_agent_session`.
     - **`pid`**: when `event.PID != nil && *event.PID > 0`, use `*event.PID` directly and skip the `$PPID` ancestor walk (`resolveAgentPID`); fall back to `resolveAgentPID(ctx, os.Getppid(), cli.Process)` only when `event.PID == nil || *event.PID <= 0`. Retain `fromCodexServer` and `nestedPaneAgent` guards.
     - Preserve batched tmux I/O (0 `gig` calls, ≤ 1 tmux read + ≤ 1 `;`-chained tmux write).

### Part 3 — `xk agent setup`, `xk agent teardown`, & `xk doctor` Migration

1. **`xk agent setup` install (`app/backend/cmd/xk/agent_setup.go`)**:
   - Inspect `gigfacts.HooksStatus(ctx)` and preview `gigfacts.HooksInstallRelay(ctx, []string{gigfacts.ToolName}, true, nil)`.
   - Determine whether work is pending:
     - Relay install/adopt pending: any `preview.CLIs` row is not `NothingToDo()`, OR legacy `gig-events:hexokit` rows remain in `HooksStatus.CLIs`, OR `gig`'s own relay status rows have a stale/dangling entry.
     - Subscriber pending: `hexokit` is absent from `HooksStatus.Subscribers`, its `Argv` differs from `gigfacts.RelayHookArgv(hookBin)`, or `!sub.Runnable`.
   - If neither is pending: print `"agent hooks already installed — nothing to do."`, report any pre-gig legacy entries (`reportLegacyEntries`), and run `repairFactsCacheOnConsent` without prompting.
   - Otherwise, print one unified preview showing:
     - Relay install/adopt (`gig hooks install --adopt hexokit`) with per-CLI preview rows when relay work is pending,
     - Subscriber registration (`gig hooks subscribe --by hexokit -- <hookBin> agent hook --gig-event`) when subscriber work is pending,
     - Any pre-gig legacy entries (`reportLegacyEntries`),
     and gate all mutations behind one `cons.authorizeWrite` prompt (keeping `--dry-run`, `--yes`, and non-TTY refusal semantics intact).
   - On consent:
     1. Refresh facts cache (`refreshFactsCache`).
     2. When relay work is pending and `len(approved) > 0`, run `gigfacts.HooksInstallRelay(ctx, []string{gigfacts.ToolName}, false, approved)` (preserving exact preview-approved CLI list) and report each row.
     3. Run `gigfacts.HooksSubscribe(ctx, gigfacts.ToolName, gigfacts.RelayHookArgv(hookBin))` so HexoKit is subscribed to normalized events.
     4. Accumulate failures without aborting later setup steps.
2. **`xk agent setup --uninstall` & `xk agent teardown` (`app/backend/cmd/xk/agent_setup.go`, `agent_teardown.go`)**:
   - **Never uninstall `gig`'s own relay hooks (`gig-events:gig`)** — other toolkit tools may be subscribed to them.
   - Inspect `gigfacts.HooksStatus(ctx)` for: (a) a `hexokit` subscriber, and (b) any leftover legacy direct `gig-events:hexokit` CLI rows (e.g., on machines that never migrated to the relay). Also run `scanLegacy(home)` for pre-gig `xk` entries.
   - Show one unified preview covering: `gig hooks unsubscribe --by hexokit` (when subscribed), legacy `gig hooks rm --by hexokit` (only if legacy `tool == "hexokit"` rows exist, with the existing unsafe-file protection), and pre-gig legacy removals.
   - On consent: remove pre-gig legacy entries, run `gigfacts.HooksUnsubscribe(ctx, gigfacts.ToolName)` when subscribed, and run `gigfacts.EventsRemove` only if legacy `gig-events:hexokit` rows existed. Set `gigEntriesGone = true` only when `hexokit` is unsubscribed and no `gig-events:hexokit` entries remain (protecting `removeLauncherPointer`).
3. **Context hook copy (`app/backend/cmd/xk/agent_setup_gig_hook.go`)**:
   - Update command display strings and doc comments from `gig hook add|rm` to `gig context add|rm` (`gig context add hexokit -- xk gig-context` / `gig context rm hexokit`).
4. **`xk doctor` checks (`app/backend/cmd/xk/doctor.go`, `doctor_gig.go`)**:
   - Update `eventsStatusFn` / `agentHooksCheck` to consume `gigfacts.HooksStatusResult` (via `gigfacts.HooksStatus`):
     - Missing or `< v0.7.0` `gig` → skipped-OK referencing `gig version` row (one cause, one failure).
     - File-level error rows (`row.Tool == "" || row.Tool == "*"`) → **FAIL** naming CLI, path, detail, and repair advice (same as today).
     - `gig` relay rows (`row.Tool == "gig"`):
       - `!row.Present` → collect warning (`WARNING: <cli> installed without hooks — run xk agent setup`).
       - `row.Runnable != nil && !*row.Runnable` → **FAIL** (`<cli>: gig relay hook at <path> no longer resolves — re-run xk agent setup`).
       - `!row.Current` → **FAIL** (`<cli>: gig relay hooks at <path> are stale (<detail>) — re-run xk agent setup`).
       - Healthy (`Present && Current && runnable`) → record `<cli>` as covered.
     - `hexokit` subscriber (`sub.Tool == "hexokit"` in `status.Subscribers`):
       - Present and `!sub.Runnable` → **FAIL** naming `hexokit` subscriber + `sub.Detail` + `re-run xk agent setup`.
       - Absent while `gig` relay rows or legacy `tool == "hexokit"` rows exist → **FAIL** (`hexokit is not subscribed to gig's hooks relay — run xk agent setup`).
       - Present and `sub.Runnable` while no `gig` relay rows are present and installed event-capable CLIs exist → **FAIL** (`hexokit is subscribed but gig relay hooks are not installed — run xk agent setup`).
     - Legacy direct `tool == "hexokit"` rows still present alongside or without relay → **FAIL** (or if stale/dangling FAIL; if legacy direct entries remain without migration, FAIL pointing to `xk agent setup` to adopt into gig's relay).
     - Pre-gig legacy entries (`scanLegacy`) → **FAIL** pointing to `xk agent teardown && xk agent setup` (same as today).
     - Uncovered installed event-capable CLIs (`installedEventCLIsFn`) → **WARN** (`OK: true, Warn: true`) as today.
     - Healthy relay + runnable `hexokit` subscriber + all installed CLIs covered → **OK** naming covered CLIs (`installed via gig relay: …`).
     - No relay rows, no `hexokit` rows, no `hexokit` subscriber, and zero uncovered installed CLIs → **OK** (`not installed (optional — install with xk agent setup)`).
   - `gigContextHookCheck` (`doctor_gig.go`): verifies `gig context ls --json` includes `hexokit` with `["xk", "gig-context"]` (error hint updated to `gig context ls failed`).

### Part 4 — Testdata Sync (`v0.7.0`, 7 CLIs), `gemini` Pruning & CLI Demo

1. **Refresh fixtures to `gig v0.7.0` (7 shipped CLIs)**:
   - Update `app/backend/internal/gigfacts/testdata/clis-full.json` from `gig v0.7.0` (`gig clis --json --full` — 7 CLIs: `agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi`; `gemini` removed).
   - Update `app/backend/internal/gigfacts/testdata/gig` to report `gig version v0.7.0`, accept `hooks` (and `events`) `install [--adopt ...]`, `rm`, `status` (returning `{"clis": [...], "subscribers": [...]}`), `subscribe`, `unsubscribe`, and `context` (and `hook`) `ls|add|rm`; remove retired `gemini` cases.
   - Update `app/backend/internal/testutil/gig.go` (`GigStub`) to default to `v0.7.0`, handle `hooks` + `events`, `hooks subscribe` / `unsubscribe`, object-shaped `HooksStatus` (`{"clis": [...], "subscribers": [...]}`), `context` + `hook`, and `--adopt`.
2. **Prune dead `gemini` cancellation runtime code**:
   - Remove unused `case "gemini":`, `cancellationGeminiLog`, and `validGeminiPath` from `app/backend/internal/tmux/agent_codex.go` and `app/backend/internal/tmux/agent_cancel.go` (and update `agent_cancel_test.go` and comment in `tmux.go`).
   - **Keep** `gemini` in `app/backend/cmd/xk/agent_setup_legacy.go` (and its legacy teardown tests) so pre-gig teardown continues cleaning old `~/.gemini/settings.json` files.
3. **CLI Demo & Verification**:
   - Update `app/backend/tests/demo/doctor-gig-version.demo` if its floor version assertion references `v0.5.17`.
   - Add `app/backend/tests/demo/gig-v07-hooks-relay.demo` exercising `xk agent setup` (adopting legacy `gig-events:hexokit` + subscribing `hexokit`), `xk agent hook --gig-event` (including `compact`, `subagent_start`, `subagent_end`, `mid_turn`, `idle`, `cancelled`, `pid`), `xk doctor`, and `xk agent setup --uninstall` (verifying `hexokit` unsubscribes while `gig` relay hooks remain intact), and run `just demo gig-v07-hooks-relay --before` for Before/After PR evidence.

## Affected Memory

- `hexokit/agent-state`: (modify) Document `gig v0.7.0` hooks relay architecture (`gig hooks install --adopt hexokit`, `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event`, `gig hooks unsubscribe --by hexokit`, `gig hooks status` object decode), `xk agent hook --gig-event` schema-1 `NormalizedEvent` handling and 3 new moments (`compact`, `subagent_start`, `subagent_end`), `gig context add|rm|ls`, `minGigVersion = v0.7.0`, and updated `xk doctor` relay + subscriber checks.
- `hexokit/architecture/cli`: (modify) Update `xk agent setup` / `xk agent teardown` / `xk agent hook` / `xk doctor` descriptions if they reference `gig events install --by hexokit` or `gig hook add`.

## Impact

- **Backend packages**:
  - `app/backend/internal/gigfacts/` (`events.go`, `events_test.go`, `gigfacts_test.go`, `testdata/clis-full.json`, `testdata/gig`)
  - `app/backend/internal/riff/` (`gig.go`, `gig_test.go`)
  - `app/backend/internal/tmux/` (`agent_codex.go`, `agent_cancel.go`, `agent_cancel_test.go`, `tmux.go` comment)
  - `app/backend/internal/testutil/` (`gig.go`)
  - `app/backend/cmd/xk/` (`agent_hook.go`, `agent_hook_test.go`, `agent_hook_moments_test.go`, `agent_setup.go`, `agent_setup_gig_hook.go`, `agent_teardown.go`, `agent_hooks_step_test.go`, `agent_setup_test.go`, `gig_hook_test.go`, `doctor.go`, `doctor_gig.go`, `doctor_agent_hooks_test.go`, `doctor_test.go`, `main_test.go`)
  - `app/backend/tests/demo/` (`gig-v07-hooks-relay.demo`, and review `agent-setup-gig.demo` / `doctor-gig-version.demo`)
- **Specs**: `docs/specs/agent-state.md` references `gig events install --by hexokit` and the 7-moment table (optional sync during hydrate or follow-up; memory files are authoritative post-implementation).
- **Frontend / Desktop**: No UI changes in H1 (pure backend/CLI change).
- **External dependencies**: Requires `gig >= v0.7.0` (verified installed on host at `/home/ubuntu/.local/share/shll/bin/gig`); no changes to `gig` or `fab-kit`.

## Open Questions

None — all architectural and behavioral decisions are settled by the plan (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md` § Decisions, § Rules, and § Brief H1) and verified against live `gig v0.7.0`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Bump `minGigVersion` in `cmd/xk/doctor_gig.go` from `v0.5.17` to `v0.7.0` | Explicit plan Decision: "Bump `minGigVersion` in `app/backend/cmd/xk/doctor_gig.go` from `v0.5.17` to `v0.7.0` in H1." | S:100 R:95 A:100 D:100 |
| 2 | Certain | Dual-decode `gig hooks status --json` (`{"clis": [...], "subscribers": [...]}` first, fallback to legacy `[]EventsStatusRow`) | Explicit plan Decision and verified live against `gig v0.7.0` JSON output. | S:100 R:95 A:100 D:100 |
| 3 | Certain | `xk agent hook` adds `--gig-event` (reading schema-1 `NormalizedEvent` on stdin) while keeping legacy positional-token invocation intact | Explicit plan Decision; preserves running agent sessions across upgrade without requiring restarts. | S:100 R:90 A:100 D:100 |
| 4 | Certain | `compact`, `subagent_start`, and `subagent_end` map to `active`, and `compact` triggers `appendHookContextUsageOps` post-compaction refresh bookkeeping | Explicit plan Decision and Brief H1 Part 2; zero `gig` invocations on the hook hot path (Constitution Principle III). | S:100 R:95 A:100 D:100 |
| 5 | Certain | `xk agent setup` runs `gig hooks install --adopt hexokit` + `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event` + `gig context add hexokit -- xk gig-context`; `--uninstall` runs `gig hooks unsubscribe --by hexokit` + `gig context rm hexokit` and never uninstalls `gig`'s relay hooks | Explicit plan Decision and Brief H1 Part 3; preserves relay hooks for other subscribed toolkit tools. | S:100 R:90 A:100 D:100 |
| 6 | Certain | Refresh testdata/stubs to 7 shipped CLIs (`v0.7.0`), prune dead `case "gemini":` in `internal/tmux/agent_codex.go` / `agent_cancel.go`, and retain `gemini` in `cmd/xk/agent_setup_legacy.go` | Explicit plan Decision and Brief H1 Part 4. | S:100 R:95 A:100 D:100 |
| 7 | Certain | In `--gig-event` mode, extract session ID from `event.SessionID` first, falling back to the suffix after `:` in `event.Chat`, and decode `event.Raw` into `hookInput` for Codex projection and `Stop` result stamping | Verified live with `gig hooks emit`: `session_id` can be populated while `chat` is empty, and `raw` carries the full native payload (`hook_event_name`, `last_assistant_message`, `transcript_path`, etc.). | S:85 R:90 A:95 D:90 |
| 8 | Certain | `xk doctor` flags a missing or unrunnable `hexokit` subscriber or leftover un-adopted `tool == "hexokit"` entries as FAIL with `run xk agent setup` while treating healthy `tool == "gig"` relay rows + runnable `hexokit` subscriber as OK | Directly satisfies Brief H1 Part 3 ("verify: (a) `gig` relay hooks are present & current (`tool == "gig"`), (b) `hexokit` is in `subscribers` and runnable, and (c) `gig context` has `hexokit` registered") and matches existing `agentHooksCheck` failure/warning conventions. | S:85 R:90 A:90 D:85 |
| 9 | Certain | `xk agent teardown` / `--uninstall` also cleans leftover legacy direct `gig-events:hexokit` rows (if any exist on an unmigrated host) via `gig events rm --by hexokit` while never removing `gig-events:gig` | Preserves safe teardown for users who uninstall before ever running the v0.7 relay migration, while strictly honoring the rule never to uninstall `gig`'s own relay hooks. | S:80 R:90 A:90 D:85 |

9 assumptions (9 certain, 0 confident, 0 tentative, 0 unresolved).
