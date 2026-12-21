# Intake: Structured Headless Streaming (`gig run --stream`)

**Change**: 261221-ca7r-gig-run-stream-headless
**Created**: 2026-12-21

## Origin

> Execute step H5 (Structured headless streaming wrapper (internal/riff/stream.go over gig run --stream NDJSON) wired into headless operator/autopilot helper runs with clean progress/usage/error reporting) of the plan at /home/ubuntu/code/shllai/hexokit/fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md. Read the whole plan first (Decisions and Rules bind you), then implement only the H5 Brief.

Initiated as **Step H5** (the final implementation step) of the serial unattended `gig v0.7.0` adoption plan (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`), immediately following H1 (`261221-mpid-gig-v07-hooks-relay`), H2 (`261221-eyn9-settings-agent-clis-auth-install`), H3 (`261221-4pzi-session-stats-and-gig-quota`), and H4 (`261221-zau2-approval-modes-and-gig-mcp`). All binding Plan Decisions, Plan Rules, and HexoKit Constitution rules (v3.2.0) were verified against live `gig v0.7.0` on this host and the current `main` tree.

## Why

HexoKit's headless one-shot agent runs (`internal/operatorloop`, launched via `xk operator run-exec` inside detached `_rk-operator` run windows) currently wrap `gig run fast [--preset P]` in an opaque `sh -c` invocation that reads plain unstructured stdout/stderr:

1. **No structured streaming client in `internal/riff`.** `gig v0.7.0` added `gig run [role] --stream`, which emits a uniform schema-1 NDJSON stream (`start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`, `error`) backed transparently by ACP (`transport: "acp"`) when available or headless CLI fallback (`transport: "cli"`). HexoKit has no Go wrapper to invoke `gig run --stream`, decode NDJSON lines safely with bounded line caps, assemble assistant text, or clean up process groups on cancellation.
2. **Opaque operator-loop runs with poor diagnostics.** Because `operatorloop` runs `sh -c 'gig run fast …'` as an opaque shell command, the run record (`<run-id>.json`) and `GET /api/operator/activity` have no record of which CLI, model, transport (`acp` vs `cli`), tool calls, token usage, stop reason, or structured error occurred. When a run fails, failure notes can only quote a raw 400-byte log tail rather than a clean structured error message, and reasoning traces can mix with assistant output on stdout.
3. **Unnecessary shell hop.** `openRunWindow` currently hands `sh -c <launcher>` to `xk operator run-exec`, whereas `riff.RunStream` executes `gig run <role> --stream` directly via `exec.CommandContext` with explicit argv slices, bounded timeouts, and process-group teardown (Constitution Principle I & § Process Execution).

Implementing `internal/riff/stream.go` and wiring it into `operatorloop` / `xk operator run-exec` (while keeping plain-text return helpers and legacy `-- <launcher argv...>` compatibility) completes the `gig v0.7.0` adoption plan with clean streaming progress, structured token usage, reliable cancellation with zero zombie processes, and crisp error reporting.

## What Changes

### Part 1 — `internal/riff/stream.go` Schema-1 NDJSON Client

Create `app/backend/internal/riff/stream.go` wrapping `gig run [role] --stream` strictly via `exec.CommandContext` with explicit argv slices (Constitution Principles I & III).

#### 1.1 Closed-set named types (`code-quality.md` compliance)

Mirror `gig v0.7.0`'s verified schema-1 NDJSON vocabulary using named types with constants and `Parse*` functions (`exhaustive:enforce`):

```go
type StreamEventType string

const (
	StreamEventStart     StreamEventType = "start"
	StreamEventThought   StreamEventType = "thought"
	StreamEventText      StreamEventType = "text"
	StreamEventToolStart StreamEventType = "tool_start"
	StreamEventToolEnd   StreamEventType = "tool_end"
	StreamEventUsage     StreamEventType = "usage"
	StreamEventDone      StreamEventType = "done"
	StreamEventError     StreamEventType = "error"
)

type StreamTransport string

const (
	StreamTransportACP StreamTransport = "acp"
	StreamTransportCLI StreamTransport = "cli"
)

type StreamToolStatus string

const (
	StreamToolStatusOK    StreamToolStatus = "ok"
	StreamToolStatusError StreamToolStatus = "error"
)

type StreamStopReason string

const (
	StreamStopReasonEndTurn   StreamStopReason = "end_turn"
	StreamStopReasonMaxTokens StreamStopReason = "max_tokens"
	StreamStopReasonCancelled StreamStopReason = "cancelled"
	StreamStopReasonError     StreamStopReason = "error"
)
```

Provide `ParseStreamEventType`, `ParseStreamTransport`, `ParseStreamToolStatus`, and `ParseStreamStopReason`.

#### 1.2 Wire event, options, and result types

```go
const (
	// DefaultStreamTimeout bounds RunStream when neither opts.Timeout nor ctx
	// carries a deadline (Constitution § Process Execution).
	DefaultStreamTimeout = 10 * time.Minute

	streamKillWaitDelay  = 2 * time.Second
	maxStreamLineBytes   = 4 * 1024 * 1024 // 4 MiB per NDJSON line
	maxStreamStderrBytes = 64 * 1024       // 64 KiB bounded stderr capture
)

// StreamEvent is one schema-1 NDJSON line emitted by `gig run --stream`.
type StreamEvent struct {
	Schema         int              `json:"schema"`
	Type           StreamEventType  `json:"type"`
	CLI            string           `json:"cli,omitempty"`
	Role           string           `json:"role,omitempty"`
	Model          string           `json:"model,omitempty"`
	Effort         string           `json:"effort,omitempty"`
	Transport      StreamTransport  `json:"transport,omitempty"`
	SessionID      string           `json:"session_id,omitempty"`
	Text           string           `json:"text,omitempty"`
	ID             string           `json:"id,omitempty"`
	Name           string           `json:"name,omitempty"`
	Title          string           `json:"title,omitempty"`
	Status         StreamToolStatus `json:"status,omitempty"`
	InputTokens    *int             `json:"input_tokens,omitempty"`
	OutputTokens   *int             `json:"output_tokens,omitempty"`
	CapacityTokens *int             `json:"capacity_tokens,omitempty"`
	ExitCode       *int             `json:"exit_code,omitempty"`
	StopReason     StreamStopReason `json:"stop_reason,omitempty"`
	Message        string           `json:"message,omitempty"`
}

// StreamOptions configures one `gig run [role] --stream` invocation.
type StreamOptions struct {
	// Role is the gig role (defaults to DefaultRole = "session" when empty).
	Role string
	// Prompt is fed on stdin when PromptReader is nil.
	Prompt string
	// PromptReader, when non-nil, streams the prompt to stdin (takes precedence over Prompt).
	PromptReader io.Reader
	// Dir is the working directory for `gig run` (empty inherits cwd).
	Dir string
	// Preset forwards `--preset <name>` when non-empty.
	Preset string
	// CLI forwards `--cli <name>` when non-empty.
	CLI string
	// Model forwards `--model <name>` when non-empty.
	Model string
	// Effort forwards `--effort <level>` when non-empty.
	Effort string
	// Approval forwards `--approval <mode>` when non-empty.
	Approval ApprovalMode
	// ExtraArgs are appended verbatim after `--`.
	ExtraArgs []string
	// Env overrides the child environment when non-nil; nil uses gigsettings.Env()
	// (caller env minus TMUX and TMUX_PANE).
	Env []string
	// Stderr receives a real-time tee of gig/agent stderr when non-nil.
	Stderr io.Writer
	// Timeout bounds the run; if <= 0 and ctx has no deadline, DefaultStreamTimeout applies.
	Timeout time.Duration
}

// StreamUsage captures token counts from schema-1 `usage` events.
// Pointer fields distinguish an explicit 0 from an omitted field.
type StreamUsage struct {
	InputTokens    *int `json:"input_tokens,omitempty"`
	OutputTokens   *int `json:"output_tokens,omitempty"`
	CapacityTokens *int `json:"capacity_tokens,omitempty"`
}

// StreamToolCall records one tool invocation observed on the stream.
type StreamToolCall struct {
	ID     string           `json:"id,omitempty"`
	Name   string           `json:"name,omitempty"`
	Title  string           `json:"title,omitempty"`
	Status StreamToolStatus `json:"status,omitempty"`
}

// StreamResult aggregates the completed (or partial, on failure/cancel) stream.
type StreamResult struct {
	CLI        string           `json:"cli,omitempty"`
	Role       string           `json:"role,omitempty"`
	Model      string           `json:"model,omitempty"`
	Effort     string           `json:"effort,omitempty"`
	Transport  StreamTransport  `json:"transport,omitempty"`
	SessionID  string           `json:"session_id,omitempty"`
	Text       string           `json:"text,omitempty"`
	Thought    string           `json:"thought,omitempty"`
	Usage      *StreamUsage     `json:"usage,omitempty"`
	Tools      []StreamToolCall `json:"tools,omitempty"`
	ToolCalls  int              `json:"tool_calls,omitempty"`
	ToolErrors int              `json:"tool_errors,omitempty"`
	Errors     []string         `json:"errors,omitempty"`
	ExitCode   int              `json:"exit_code"`
	StopReason StreamStopReason `json:"stop_reason,omitempty"`
	Stderr     string           `json:"stderr,omitempty"`
}
```

#### 1.3 Validation, argv composition, process-group cleanup & NDJSON decoding

- **Eager input validation (`validateStreamOptions`)**: before spawning any subprocess, validate:
  - `Role` (when non-empty): `validate.ValidateRole(opts.Role)`
  - `Preset` (when non-empty): `validate.ValidateAgentPresetName(opts.Preset)`
  - `CLI` (when non-empty): `validate.ValidateIdentifier(opts.CLI, "CLI name")`
  - `Model` (when non-empty): trimmed non-empty, no `\r`, `\n`, or `\x00`, length ≤ 128
  - `Effort` (when non-empty): `validate.ValidateIdentifier(opts.Effort, "effort")`
  - `Approval`: `ParseApprovalMode(string(opts.Approval))`
  - Return `ValidationErr(...)` on any violation.
- **Argv construction (`gigRunStreamArgv`)**:
  ```
  gig run <role> --stream [--preset P] [--cli C] [--model M] [--effort E] [--approval A] [-- <extra...>]
  ```
  Prompts are always delivered via stdin (never as a positional CLI argument), so prompts starting with `-`, multiline markdown, and large operator briefs work cleanly without shell quoting or `ARG_MAX` limits.
- **Process-group lifecycle & cancellation**:
  - Apply bounded timeout: if `opts.Timeout > 0`, wrap `ctx` with `context.WithTimeout`; otherwise if `_, hasDeadline := ctx.Deadline(); !hasDeadline`, wrap with `DefaultStreamTimeout`.
  - Set `cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`.
  - Set `cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }` and `cmd.WaitDelay = streamKillWaitDelay`.
  - On `runCtx.Err() != nil` after `cmd.Wait()`, issue a best-effort `syscall.Kill(-pid, syscall.SIGKILL)` so no grandchild spawned by `gig` or the agent survives mid-stream cancellation (zero zombie/orphan processes).
- **Line-buffered NDJSON reader (`bufio.Reader`)**:
  - Read stdout line-by-line via `bufio.NewReaderSize(stdoutPipe, 64*1024)` with a per-line cap of `maxStreamLineBytes` (4 MiB) so large assistant text chunks or tool outputs never hit `bufio.Scanner`'s 64 KiB token limit. Oversized physical lines are drained to the next `\n` and skipped without crashing.
  - Decode each non-empty line:
    - If `schema == 1` and `type != ""`: apply to `StreamResult` (`start` metadata, `thought` concatenation, `text` concatenation, `tool_start`/`tool_end` tracking by `ID` + counts, `usage` pointer merge preserving `0`, `error` message accumulation, `done` exit code + stop reason) and invoke `onEvent(ev)` synchronously if non-nil.
    - If a line has `schema == 1` and carries a pre-launch `error.message` envelope (`gigsettings.Envelope` with no `type`), record `error.message` in `result.Errors`.
    - Ignore blank lines; tolerate unknown future schema-1 event types gracefully.
- **Stderr capture & error reporting**:
  - Drain stderr concurrently into a bounded ring/tail buffer (`maxStreamStderrBytes`), teeing to `opts.Stderr` when non-nil.
  - Missing `gig` binary (`exec.ErrNotFound`) → return `nil, gigMissingErr()` (unwraps to `ErrGigMissing`).
  - Context cancellation / deadline → return partial `*StreamResult` (with exit code `124` on deadline, or `128+sig` / process code on cancel) and wrapped `runCtx.Err()`.
  - Non-zero exit (or `done.exit_code != 0`, or `stop_reason == "error"` with stream errors) → return partial `*StreamResult` plus a typed `*StreamExitError{ExitCode, StopReason, StreamErrors, Stderr}` whose `.Error()` surfaces the structured stream `error` message first, falling back to trimmed stderr tail, then `exit <code>`.
- **Convenience helpers & preset resolution**:
  - `RunStream(ctx context.Context, opts StreamOptions, onEvent func(StreamEvent)) (*StreamResult, error)`
  - `RunHeadless(ctx context.Context, opts StreamOptions) (*StreamResult, error)` — calls `RunStream(ctx, opts, nil)`.
  - `RunHeadlessText(ctx context.Context, opts StreamOptions) (string, error)` — calls `RunHeadless(ctx, opts)` and returns `(res.Text, err)` (plain-text compatibility for callers that just want the final assistant text).
  - `ResolveHeadlessPreset(parent context.Context, repoRoot, role, preset string) (usedPreset string, err error)` in `app/backend/internal/riff/gig.go` — shares the `resolveGig` + `can.Run && len(Command.Run) > 0` validation with `ResolveHeadlessAgent` (which stays exported and delegates to it for backward compatibility).

---

### Part 2 — Headless Caller Integration (`internal/operatorloop`, `cmd/xk/operator_run_exec.go`, `api/operator_activity.go`)

`internal/operatorloop` is HexoKit's production headless one-shot runner (launched by `operatorloop.Run` → `openRunWindow` → hidden `xk operator run-exec`). Wire `riff.RunStream` into it cleanly while preserving backward compatibility for legacy `-- <launcher argv...>` invocations.

#### 2.1 `operatorloop.Run` / `openRunWindow` (`app/backend/internal/operatorloop/runner.go`)

- Resolve the preset via `resolvePresetFn(ctx, "", server, tmux.OperatorSessionName, "")` and preflight headless capability + stale-preset fallback via `resolveHeadlessPresetFn(ctx, cwd, launcherRole, preset)` (default `riff.ResolveHeadlessPreset`, rejecting CLIs with `can.run == false` before opening a window).
- Launch the run window directly with `--stream` (eliminating the `sh -c` shell hop):
  ```
  <self> operator run-exec --server <server> --run <run-id> --stream --role fast [--preset <usedPreset>]
  ```
- Retain `launcherRole = riff.RoleFast`; never pass `FAB_AGENT_PRESET` in the run window's environment.

#### 2.2 `xk operator run-exec` flags (`app/backend/cmd/xk/operator_run_exec.go`)

- Extend hidden `xk operator run-exec` to accept:
  - `--stream` (bool): execute via `riff.RunStream` (`gig run <role> --stream`) instead of a raw launcher argv after `--`.
  - `--role` (string, default `riff.RoleFast`): gig role when `--stream` is set.
  - `--preset` (string, optional): gig preset when `--stream` is set.
  - `--cli`, `--model`, `--effort`, `--approval` (strings, optional): gig overrides when `--stream` is set.
- Validation (exit 2 usage error):
  - `--stream` with positional args after `--` → mutually exclusive usage error.
  - Neither `--stream` nor positional args → usage error (`run-exec requires --stream or a launcher command after --`).
  - Invalid `--role`, `--preset`, `--cli`, `--effort`, or `--approval` → usage error before running mechanical pass or subprocesses.
- Legacy `xk operator run-exec --server <S> --run <ID> -- <launcher argv...>` continues to work unchanged for in-flight windows across daemon upgrades and existing shell-stub tests.

#### 2.3 `operatorloop.Exec` structured stream execution (`app/backend/internal/operatorloop/exec.go`, `record.go`)

- Add `Stream *riff.StreamOptions` to `ExecOptions`. `Exec` requires either `opts.Stream != nil` or `len(opts.Argv) > 0` (rejecting neither or both).
- Add a package-level seam `runStreamFn = riff.RunStream` for deterministic unit testing.
- When `opts.Stream != nil`, `runStreamLauncher(parent, opts, briefPath, logPath)` executes under the same `SIGTERM`/`SIGHUP`/`SIGINT` + `ExecCeiling` (`2h`) context:
  - Writes the `run-exec:` header line to `opts.Stdout` and `logFile` with `stream=true role=<role>[ preset=<preset>]`.
  - Opens `briefPath` as `PromptReader`, sets `Env: launcherEnv(originalTMUXFn(), logPath, opts.RunID, opts.Server)`, and sets `Stderr: io.MultiWriter(opts.Stderr, logFile)`.
  - Streams live progress into the run window (`opts.Stdout`) and `<run-id>.log`:
    - `start` → `[stream] start cli=<cli> role=<role> transport=<transport>[ model=<model>][ effort=<effort>]\n`
    - `tool_start` → `[tool] start <name>[ (<title>)]\n`
    - `tool_end` → `[tool] end <name> status=<status>\n`
    - `text` → written verbatim to `io.MultiWriter(opts.Stdout, logFile, capture)` so assistant prose streams cleanly and `outcomeCapture` detects `outcome:` even across chunk boundaries (whereas `thought` events do NOT feed `outcomeCapture`, preventing reasoning traces from spoofing the exit contract).
    - `usage` → `[usage] in=<N> out=<N>[ cap=<N>]\n` (only non-nil fields printed).
    - `error` → `[stream] error: <message>\n` written to `io.MultiWriter(opts.Stderr, logFile)`.
    - `done` → `[stream] done exit=<code>[ reason=<stop_reason>]\n`.
- **Additive `RunStreamMeta` on `operatorloop.Record` (`record.go`)**:
  ```go
  type RunStreamMeta struct {
  	CLI        string            `json:"cli,omitempty"`
  	Model      string            `json:"model,omitempty"`
  	Effort     string            `json:"effort,omitempty"`
  	Transport  string            `json:"transport,omitempty"`
  	SessionID  string            `json:"session_id,omitempty"`
  	StopReason string            `json:"stop_reason,omitempty"`
  	ToolCalls  int               `json:"tool_calls,omitempty"`
  	ToolErrors int               `json:"tool_errors,omitempty"`
  	Usage      *riff.StreamUsage `json:"usage,omitempty"`
  	Error      string            `json:"error,omitempty"`
  }
  ```
  - Persist `Stream *RunStreamMeta` (`json:"stream,omitempty"`) on `Record` at run end.
  - When `meta.CLI != ""` and `meta.SessionID != ""` form a valid chat ref (`gigfacts.ValidChatRef(cli + ":" + sessionID)`) and `r.Transcript == ""`, populate `r.Transcript` automatically.
  - In `reportFailure`, when a streamed run recorded a structured `meta.Error`, use `exit <n> — <meta.Error>` (whitespace-collapsed, ≤400 bytes) in the failure note and push notification, falling back to `logTail(logPath)` when empty.

#### 2.4 Additive Activity API passthrough (`app/backend/api/operator_activity.go`)

- Add `Stream *operatorloop.RunStreamMeta `json:"stream,omitempty"`` to `activityRun` and populate it from `rec.Stream` in `readActivityRun`. Older records without `stream` omit the key cleanly.

---

### Part 3 — Tests & CLI Demo Evidence

- **`app/backend/internal/riff/stream_test.go`**:
  - Argv forwarding (`role`, `--preset`, `--cli`, `--model`, `--effort`, `--approval`, `-- extra`), stdin prompt delivery (including leading `-` and multiline briefs), eager validation rejections.
  - Schema-1 NDJSON decoding against fake `gig` binaries: `start` (`acp` & `cli`), `thought`, chunk-split `text` assembly, `tool_start`/`tool_end` (`ok` & `error`), `usage` (including explicit `0` token preservation), `done` (`end_turn`, `max_tokens`), synchronous `onEvent` ordering, large (>64 KiB) single-line chunks.
  - Error handling: `error` events, non-zero exit with stream error vs stderr vs JSON error envelope, missing `gig` binary (`ErrGigMissing`).
  - Mid-stream context cancellation: fake `gig` spawns a sleeping grandchild process (`sleep 60`), emits `start` + `text`, then blocks; cancelling `ctx` on the first `text` event returns `context.Canceled` promptly with partial `StreamResult` and verifies both fake `gig` and its grandchild are terminated (no zombies/orphans).
  - `RunHeadless` and `RunHeadlessText` plain-text compatibility tests.
- **`app/backend/internal/operatorloop/exec_stream_test.go`, `runner_test.go`, `app/backend/api/operator_activity_test.go`**:
  - Streamed `operatorloop.Exec` success (progress lines, split-chunk `outcome:`, `Record.Stream`, `Record.Transcript`), streamed failure (structured error in failure note & push), timeout/signal cancellation, and unchanged legacy `Argv` mode.
  - `operatorloop.Run` launching `--stream --role fast [--preset P]` without `sh -c`, plus preset refusal and `can.run == false` failure handling.
  - `GET /api/operator/activity` surfacing `run.stream` additively.
- **CLI demo (`app/backend/tests/demo/gig-run-stream.demo`)**:
  - Runs on the throwaway demo rig with a self-contained stub `gig` emitting schema-1 NDJSON:
    1. `xk operator run-exec --help` showing `--stream` flag (absent on `--before`, present on `--after`).
    2. Clean streamed run (`start`, `thought`, `tool_start`, `tool_end`, split `text` with `outcome:`, `usage`, `done`) displaying progress output and persisted `<run-id>.json` (`outcome`, `exit_code: 0`, `stream` telemetry).
    3. Failed streamed run (`start`, `error` event, `done` exit 1) displaying exit code `1`, structured error line, persisted `<run-id>.json`, and tracked-item failure note.
  - Run `just demo gig-run-stream --before` for Before/After transcript evidence.

## Affected Memory

- `hexokit/xk-riff`: (modify) Document `internal/riff/stream.go` (`StreamEventType`/`StreamTransport`/`StreamToolStatus`/`StreamStopReason`, `StreamEvent`, `StreamOptions`, `StreamResult`, `RunStream`, `RunHeadless`, `RunHeadlessText`, `ResolveHeadlessPreset`) over `gig run --stream` schema-1 NDJSON with process-group teardown and validation.
- `hexokit/operator-loop`: (modify) Document `xk operator run-exec --stream`, `openRunWindow` launching `--stream --role fast [--preset P]` directly without `sh -c`, live progress/usage/error rendering, `Record.Stream` (`RunStreamMeta`) + `Record.Transcript` capture, and legacy `-- <launcher argv...>` compatibility.
- `hexokit/api-and-sockets`: (modify) Document additive `run.stream` metadata on `GET /api/operator/activity`.

## Impact

- **Backend (`app/backend/`)**:
  - New: `internal/riff/stream.go`, `internal/riff/stream_test.go`, `internal/operatorloop/exec_stream_test.go`, `tests/demo/gig-run-stream.demo`.
  - Modified: `internal/riff/gig.go`, `internal/operatorloop/runner.go`, `internal/operatorloop/runner_test.go`, `internal/operatorloop/exec.go`, `internal/operatorloop/record.go`, `cmd/xk/operator_run_exec.go`, `api/operator_activity.go`, `api/operator_activity_test.go`.
- **Frontend (`app/frontend/`)**: None (no UI changes or new routes in H5).
- **External repos**: None (per Plan Rule 6, no edits to `gig` or `fab-kit`).

## Open Questions

None — all H5 contracts are specified by the plan doc (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`), verified against `gig v0.7.0`'s schema-1 NDJSON specification, and aligned with HexoKit's constitution and existing `internal/riff` / `internal/operatorloop` patterns.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Model `gig run --stream` NDJSON events with closed-set named types (`StreamEventType`, `StreamTransport`, `StreamToolStatus`, `StreamStopReason`) and `Parse*` functions matching `gig v0.7.0`'s verified schema-1 wire contract | Verified directly against `gig v0.7.0` (`acp.StreamEvent` and `json-envelope.md`) and required by `fab/project/code-quality.md` closed-set rule | S:95 R:90 A:98 D:95 |
| 2 | Certain | Use `exec.CommandContext` with `Setpgid: true`, `syscall.Kill(-pid, SIGKILL)` on cancel, `WaitDelay`, and `DefaultStreamTimeout = 10m` when ctx has no deadline | Required by Constitution Principle I, § Process Execution, and H5 Brief's no-zombie cancellation requirement; mirrors `operatorloop/exec.go`'s proven pattern | S:90 R:90 A:95 D:90 |
| 3 | Certain | Deliver prompts to `gig run --stream` strictly via stdin (`Prompt` / `PromptReader`), never as a positional argument | `gig run --help` specifies stdin for prompts starting with `-`, and stdin avoids `ARG_MAX` limits for large operator briefs | S:85 R:90 A:95 D:95 |
| 4 | Confident | Wire `riff.RunStream` into `operatorloop` via `xk operator run-exec --stream` (with `openRunWindow` launching `--stream --role fast [--preset P]`) while keeping legacy `-- <launcher argv...>` mode intact | `internal/operatorloop` is HexoKit's sole production headless agent runner (`ResolveHeadlessAgent` has no other non-test caller); preserving legacy `-- <argv>` keeps in-flight run windows across upgrades and existing shell-stub tests intact | S:75 R:75 A:80 D:70 |
| 5 | Confident | Persist structured stream telemetry under an additive `Record.Stream` (`*RunStreamMeta`, `omitempty`) and expose it additively as `run.stream` on `GET /api/operator/activity`, populating `Record.Transcript` when `cli:session_id` is a valid chat ref | Surfaces CLI, model, transport, tool counts, token usage, stop reason, and structured error cleanly with 100% backward compatibility for older run records and existing API/UI consumers | S:75 R:85 A:80 D:75 |
| 6 | Confident | Feed only assistant `text` chunks (never `thought` events) into `outcomeCapture` during streamed operator runs | Prevents model reasoning traces mentioning `outcome:` from spoofing the operator exit contract while preserving split-chunk `outcome:` capture across streamed text | S:70 R:80 A:80 D:75 |
| 7 | Certain | Scope H5 to backend Go implementation, unit/binary tests, and CLI demo (`app/backend/tests/demo/gig-run-stream.demo`) with zero frontend UI changes or new web routes | Directly follows H5 Brief and Constitution Principle IV (Minimal Surface Area) | S:95 R:90 A:95 D:95 |

7 assumptions (4 certain, 3 confident, 0 tentative, 0 unresolved).
