# Plan: Structured Headless Streaming (`gig run --stream`)

**Change**: 261221-ca7r-gig-run-stream-headless
**Intake**: `intake.md`

## Requirements

### Riff: Structured Headless NDJSON Streaming (`internal/riff`)

#### R1: Closed-set stream types and schema-1 NDJSON event model
`internal/riff/stream.go` SHALL define closed-set named types (`StreamEventType`, `StreamTransport`, `StreamToolStatus`, `StreamStopReason`) with exported constants matching `gig v0.7.0`'s schema-1 NDJSON contract (`start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`, `error`; transports `acp`/`cli`; tool statuses `ok`/`error`; stop reasons `end_turn`/`max_tokens`/`cancelled`/`error`) and `Parse*` functions with `//exhaustive:enforce`, plus `StreamEvent`, `StreamOptions`, `StreamUsage`, `StreamToolCall`, `StreamResult`, and `StreamExitError`.

- **GIVEN** a schema-1 NDJSON line for any of the 8 event types (including `*int` usage tokens with explicit `0` values and `done.exit_code = 0`)
- **WHEN** `StreamEvent` is unmarshaled and `Parse*` functions are called on valid and invalid values
- **THEN** every field decodes faithfully (preserving explicit `0` pointers vs `nil`) and `Parse*` rejects unknown non-empty strings with descriptive errors

#### R2: Eager validation, argv construction, and stdin prompt delivery
`RunStream` SHALL eagerly validate `Role`, `Preset`, `CLI`, `Model` (single-line, no NUL, ≤128 bytes), `Effort`, and `Approval` (`ParseApprovalMode`) before spawning any subprocess, returning `ValidationErr` on invalid inputs. It SHALL execute `gig run <role> --stream` with explicit argv slices (`--preset`, `--cli`, `--model`, `--effort`, `--approval`, and `-- <extra...>`) via `exec.CommandContext` (never a shell string) and deliver prompts strictly via stdin (`PromptReader` taking precedence over `Prompt`).

- **GIVEN** `StreamOptions` with valid overrides and a prompt starting with `-` (or multiline markdown)
- **WHEN** `RunStream` executes
- **THEN** `gig` receives `run <role> --stream` with all override flags in argv and the verbatim prompt on stdin
- **AND** invalid inputs return `ValidationErr` without spawning `gig`

#### R3: Line-buffered NDJSON streaming, result assembly, and plain-text helpers
`RunStream` SHALL decode stdout line-by-line via a buffered reader supporting lines up to 4 MiB (never failing on >64 KiB lines), invoke `onEvent(ev)` synchronously in arrival order for every schema-1 event, assemble `Text`, `Thought`, `CLI`/`Role`/`Model`/`Effort`/`Transport`/`SessionID`, `Tools`/`ToolCalls`/`ToolErrors`, `Usage` (merging non-nil pointer fields), `Errors`, `ExitCode`, and `StopReason` into `*StreamResult`, capture bounded stderr (teeing to `opts.Stderr` when set), and return `gigMissingErr()` (wrapping `ErrGigMissing`) when `gig` is absent. `RunHeadless(ctx, opts)` and `RunHeadlessText(ctx, opts)` SHALL wrap `RunStream` for callers needing assembled results or plain assistant text.

- **GIVEN** a fake `gig` emitting `start`, `thought`, chunked `text` (including a >64 KiB chunk), `tool_start`, `tool_end`, `usage`, and `done`
- **WHEN** `RunStream` / `RunHeadless` / `RunHeadlessText` runs
- **THEN** `onEvent` receives each event in order before process exit, `StreamResult` aggregates text/tools/usage/metadata accurately, and `RunHeadlessText` returns the concatenated assistant text

#### R4: Process-group cancellation, bounded timeout, and error reporting
`RunStream` SHALL enforce a bounded timeout (`opts.Timeout`, else existing `ctx` deadline, else `DefaultStreamTimeout = 10 * time.Minute`), isolate the child in its own process group (`Setpgid: true`), kill the entire process group (`syscall.Kill(-pid, SIGKILL)`) on context cancellation/deadline with `WaitDelay`, and ensure no grandchild processes remain alive after return. On non-zero exit (or `done.exit_code != 0` / `stop_reason == "error"` with stream errors), `RunStream` SHALL return partial `*StreamResult` and a `*StreamExitError` prioritizing structured stream `error` messages over stderr tail.

- **GIVEN** a fake `gig` that spawns a sleeping grandchild (`sleep 60`), emits `start` and one `text` event, and blocks
- **WHEN** the caller cancels `ctx` upon receiving the first `text` event
- **THEN** `RunStream` returns promptly with `context.Canceled`, preserves partial `StreamResult`, and neither the fake `gig` nor its grandchild process survives
- **AND** when fake `gig` emits an `error` event and exits `1`, `RunStream` returns partial `*StreamResult` plus `*StreamExitError` carrying the error message and exit code `1`

#### R5: Shared headless preset resolution (`ResolveHeadlessPreset`)
`internal/riff/gig.go` SHALL provide `ResolveHeadlessPreset(ctx, repoRoot, role, preset)` performing `gig who` resolution, stale-preset retry, and `can.run && len(command.run) > 0` verification; `ResolveHeadlessAgent` SHALL delegate to it so behavior stays 100% backward-compatible.

- **GIVEN** a CLI with `can.run == false` or a stale preset refused by `gig who`
- **WHEN** `ResolveHeadlessPreset` runs
- **THEN** `can.run == false` fails with a descriptive error, stale preset retries once without `--preset`, and `ResolveHeadlessAgent` produces identical output to before

### Operator Loop & Activity: Headless Caller Integration (`internal/operatorloop`, `cmd/xk`, `api`)

#### R6: `xk operator run-exec --stream` and `openRunWindow` migration
`cmd/xk/operator_run_exec.go` SHALL add `--stream` plus optional `--role` (default `fast`), `--preset`, `--cli`, `--model`, `--effort`, and `--approval` flags, rejecting `--stream` combined with `-- <argv...>` or invalid flag values with exit 2 while preserving legacy `-- <launcher argv...>` mode. `operatorloop.openRunWindow` (`runner.go`) SHALL resolve headless capability via `ResolveHeadlessPreset` and launch `<self> operator run-exec --server <S> --run <ID> --stream --role fast [--preset <usedPreset>]` directly without `sh -c`.

- **GIVEN** a changed operator check on server `dev` with a workspace preset
- **WHEN** `operatorloop.Run` launches a run window
- **THEN** the tmux window command runs `operator run-exec --server dev --run <id> --stream --role fast --preset <usedPreset>` with no `sh -c` wrapper
- **AND** legacy `xk operator run-exec --server dev --run <id> -- sh -c '...'` continues to work unchanged

#### R7: Streamed `operatorloop.Exec` progress, usage, outcome capture, and failure reporting
`operatorloop.Exec` (`exec.go`, `record.go`) SHALL accept `ExecOptions.Stream *riff.StreamOptions` (mutually exclusive with `Argv`), feed the rendered brief via `PromptReader`, pass `launcherEnv` (`$TMUX`, `RK_OPERATOR_RUN_LOG`, `RK_OPERATOR_RUN`, `RK_OPERATOR_SERVER`), render clean `[stream]`/`[tool]`/`[usage]` progress lines to window stdout and `<run-id>.log`, stream assistant `text` chunks (never `thought`) into `outcomeCapture`, persist additive `Record.Stream` (`*RunStreamMeta`, `omitempty`) and valid `Record.Transcript` (`<cli>:<session_id>`), and use structured stream error text in failure notes and push notifications when present.

- **GIVEN** a streamed operator run emitting `start`, `thought` containing `outcome: fake`, `tool_start`/`tool_end`, chunk-split `text` containing `outcome: acted`, `usage`, and `done`
- **WHEN** `operatorloop.Exec` completes
- **THEN** `Record.Outcome` is `"acted"`, `Record.ExitCode` is `0`, `Record.Stream` captures CLI/model/transport/tool counts/usage/stop_reason, and `Record.Transcript` is populated when valid
- **AND** on an `error` event with exit `1`, the tracked-item failure note carries the structured stream error message

#### R8: Additive `run.stream` on `GET /api/operator/activity`
`app/backend/api/operator_activity.go` SHALL add `Stream *operatorloop.RunStreamMeta` (`json:"stream,omitempty"`) to `activityRun` and pass `rec.Stream` through in `readActivityRun`, omitting `stream` on older records.

- **GIVEN** a finished run record containing `stream` metadata and an older record without `stream`
- **WHEN** `GET /api/operator/activity?server=<S>` is requested
- **THEN** the streamed run row includes `run.stream` and the legacy row omits `stream`

### CLI Evidence

#### R9: Before/After CLI demo (`gig-run-stream.demo`)
`app/backend/tests/demo/gig-run-stream.demo` SHALL exercise `xk operator run-exec --help` (`--stream` flag), a clean streamed run (progress output + persisted `stream` metadata and `outcome`), and a failed streamed run (structured `error` event + exit 1 + failure note) on an isolated throwaway rig with a stub `gig`.

- **GIVEN** `just demo gig-run-stream --before`
- **WHEN** executed against the merge base and HEAD
- **THEN** Before demonstrates absence of `--stream` and After demonstrates clean streamed progress, usage/metadata persistence, and structured error reporting

### Non-Goals

- Frontend UI changes or new web routes — H5 is backend + CLI only (Constitution Principle IV).
- Edits to `gig` or `fab-kit` — excluded by Plan Rule 6.

### Design Decisions

#### Direct `--stream` mode on `xk operator run-exec` alongside legacy `-- <argv...>`
**Decision**: Add `--stream` (and role/preset/cli/model/effort/approval flags) to `xk operator run-exec` and switch `openRunWindow` to launch it directly, while preserving `-- <launcher argv...>`.
**Why**: Eliminates the `sh -c` shell hop on the production operator path, enables structured NDJSON progress/usage/error capture in `operatorloop.Exec` without breaking in-flight run windows during upgrades or existing shell-stub unit tests, and provides a clean CLI demo surface.
**Rejected**: Routing `gig run --stream` through `sh -c` and parsing raw NDJSON out of a generic child stdout pipe — keeps an unnecessary shell hop and couples generic argv execution to gig's wire format.
*Introduced by*: 261221-ca7r-gig-run-stream-headless

## Tasks

### Phase 1: Core Streaming Client

- [x] T001 Implement `app/backend/internal/riff/stream.go` (closed-set types + `Parse*`, `StreamEvent`/`StreamOptions`/`StreamUsage`/`StreamToolCall`/`StreamResult`/`StreamExitError`, validation, `RunStream`, `RunHeadless`, `RunHeadlessText`, process-group teardown, 4 MiB line-buffered NDJSON reader) and `ResolveHeadlessPreset` in `app/backend/internal/riff/gig.go` <!-- R1, R2, R3, R4, R5 -->
- [x] T002 Add comprehensive unit and fake-`gig` subprocess tests in `app/backend/internal/riff/stream_test.go` (argv/stdin/validation, full schema-1 NDJSON decoding, >64 KiB chunks, tool/usage/error events, non-zero exit, missing gig, mid-stream cancel with grandchild cleanup, `RunHeadless`/`RunHeadlessText`) <!-- R1, R2, R3, R4, R5 -->

### Phase 2: Operator Loop & Activity Integration

- [x] T003 Wire `riff.RunStream` into `app/backend/internal/operatorloop/record.go` (`RunStreamMeta`, `Record.Stream`), `app/backend/internal/operatorloop/exec.go` (`ExecOptions.Stream`, `runStreamLauncher`, progress/usage/error rendering, `Record.Transcript`, structured failure notes), `app/backend/internal/operatorloop/runner.go` (`openRunWindow` using `ResolveHeadlessPreset` and `--stream --role fast [--preset P]`), and `app/backend/cmd/xk/operator_run_exec.go` (`--stream` flags + validation) <!-- R6, R7 -->
- [x] T004 Pass `run.stream` additively in `app/backend/api/operator_activity.go` and add/update tests in `app/backend/internal/operatorloop/exec_stream_test.go`, `app/backend/internal/operatorloop/runner_test.go`, `app/backend/cmd/xk/operator_run_exec_test.go`, and `app/backend/api/operator_activity_test.go` <!-- R6, R7, R8 -->

### Phase 3: Verification & CLI Demo

- [x] T005 Add `app/backend/tests/demo/gig-run-stream.demo` and verify `just lint`, `just test-backend`, and `just demo gig-run-stream --before` pass cleanly <!-- R9 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `internal/riff/stream.go` exports closed-set types (`StreamEventType`, `StreamTransport`, `StreamToolStatus`, `StreamStopReason`) with `//exhaustive:enforce` `Parse*` helpers and schema-1 `StreamEvent` / `StreamResult` structs matching `gig v0.7.0`
- [x] A-002 R2: `RunStream` validates all options before spawning, builds explicit argv slices for `gig run <role> --stream` with all override flags, and feeds prompts via stdin
- [x] A-003 R3: `RunStream` streams schema-1 NDJSON lines (including >64 KiB lines), invokes `onEvent` in arrival order, assembles `StreamResult`, and `RunHeadless` / `RunHeadlessText` expose convenience wrappers
- [x] A-004 R4: `RunStream` enforces bounded timeout and process-group isolation (`Setpgid: true`, `-pid` kill on cancel, `WaitDelay`), leaving zero surviving grandchild processes on cancellation
- [x] A-005 R5: `ResolveHeadlessPreset` validates `can.run` and retries stale presets, and `ResolveHeadlessAgent` delegates to it with unchanged behavior
- [x] A-006 R6: `xk operator run-exec --stream` and `operatorloop.openRunWindow` launch streamed runs directly without `sh -c`, while legacy `-- <launcher argv...>` mode remains functional
- [x] A-007 R7: Streamed `operatorloop.Exec` renders progress/usage/error lines, captures `outcome:` from assistant `text` only (ignoring `thought`), persists `Record.Stream` and valid `Record.Transcript`, and surfaces structured stream errors in failure notes
- [x] A-008 R8: `GET /api/operator/activity` exposes `run.stream` additively when present and omits it on legacy records
- [x] A-009 R9: `app/backend/tests/demo/gig-run-stream.demo` runs cleanly under `just demo gig-run-stream --before` producing clear Before/After transcripts

### Behavioral Correctness

- [x] A-010 R4: Non-zero exits, `error` events, missing `gig` binary (`ErrGigMissing`), and context cancellation return accurate `ExitCode`, partial `StreamResult`, and descriptive error messages
- [x] A-011 R7: Chunk-split `outcome:` markers across consecutive `text` events are captured accurately while `outcome:` appearing inside `thought` events is ignored

### Scenario Coverage

- [x] A-012 R3: Fake-`gig` subprocess tests in `internal/riff/stream_test.go` exercise all 8 schema-1 event types, both `acp` and `cli` transports, explicit `0` token counts, and large >64 KiB lines
- [x] A-013 R4: Mid-stream cancellation test spawns a sleeping grandchild process, cancels on first `text` event, and verifies both fake `gig` and grandchild exit with zero zombies
- [x] A-014 R7: `internal/operatorloop/exec_stream_test.go` covers clean streamed run, failed streamed run with `error` event, cancellation, and preserved legacy `Argv` mode

### Edge Cases & Error Handling

- [x] A-015 R2: Invalid role, preset, CLI, model (newline or >128 bytes), effort, or approval mode return `ValidationErr` before any subprocess runs
- [x] A-016 R6: `xk operator run-exec` exits `2` when `--stream` is combined with positional launcher args, when neither is given, or when `--approval`/`--role`/`--preset` is invalid

### Code Quality

- [x] A-017 Pattern consistency: New Go code passes `just lint` (including `exhaustive` and `exhaustiveguard`), follows `internal/riff` and `internal/operatorloop` conventions, and has no god functions or comment narration
- [x] A-018 No unnecessary duplication: `ResolveHeadlessAgent` delegates to `ResolveHeadlessPreset`; `operatorloop.Exec` reuses `launcherEnv`, `outcomeCapture`, `reportFailure`, and `noteCleanRun`
- [x] A-019 Test suite green: `just test-backend` passes with zero regressions

### Security

- [x] A-020 R2: Zero shell strings or `sh -c` wrappers on the streamed execution path; all subprocesses use `exec.CommandContext` with explicit argv slices, input validation, and bounded timeouts (Constitution Principle I)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/riff/gig.go:ResolveHeadlessAgent` (`gig.go:703`) and `gigRunArgv` (`gig.go:240`) — now have zero non-test callers after `operatorloop.openRunWindow` migrated to `ResolveHeadlessPreset` + `--stream` (retained in this change per R5 for backward compatibility).
- `app/backend/internal/operatorloop/exec.go:runLauncher` (`exec.go:270`) and legacy `-- <launcher argv...>` support in `cmd/xk/operator_run_exec.go` / `runner.go` (`headlessLaunch.Argv`) — retained for in-flight run windows across daemon upgrades and shell-stub integration tests; candidate for retirement after rollout.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Cap individual NDJSON lines at 4 MiB in `RunStream` (`bufio.Reader`) and stderr tail capture at 64 KiB | Handles large streamed assistant outputs without `bufio.Scanner`'s 64 KiB limit while bounding memory against pathological output | S:85 R:90 A:95 D:90 |
| 2 | Confident | Format streamed operator progress lines as `[stream] start ...`, `[tool] start/end ...`, `[usage] ...`, `[stream] error: ...`, `[stream] done ...` while printing assistant `text` verbatim | Keeps run window and `<run-id>.log` human-readable and guarantees progress tags never collide with `outcome:` capture | S:75 R:90 A:85 D:80 |
| 3 | Certain | Preserve `ResolveHeadlessAgent` exported signature by delegating to `ResolveHeadlessPreset` | Avoids breaking any existing callers or `gig_test.go` tests while sharing the `gig who` + `can.run` preflight logic | S:90 R:95 A:95 D:95 |

3 assumptions (2 certain, 1 confident, 0 tentative).
