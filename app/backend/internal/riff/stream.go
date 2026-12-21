package riff

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"hexokit/internal/gigsettings"
	"hexokit/internal/validate"
)

// StreamEventType is the closed vocabulary of schema-1 NDJSON event types
// emitted by `gig run --stream`.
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

// ParseStreamEventType validates a schema-1 stream event type name.
func ParseStreamEventType(raw string) (StreamEventType, error) {
	//exhaustive:enforce
	switch StreamEventType(raw) {
	case StreamEventStart, StreamEventThought, StreamEventText,
		StreamEventToolStart, StreamEventToolEnd, StreamEventUsage,
		StreamEventDone, StreamEventError:
		return StreamEventType(raw), nil
	}
	return "", fmt.Errorf("unknown stream event type %q", raw)
}

// StreamTransport is the execution transport reported on `start` events.
type StreamTransport string

const (
	StreamTransportACP StreamTransport = "acp"
	StreamTransportCLI StreamTransport = "cli"
)

// ParseStreamTransport validates a `start` event transport name.
func ParseStreamTransport(raw string) (StreamTransport, error) {
	//exhaustive:enforce
	switch StreamTransport(raw) {
	case StreamTransportACP, StreamTransportCLI:
		return StreamTransport(raw), nil
	}
	return "", fmt.Errorf("unknown stream transport %q (known: %s, %s)", raw, StreamTransportACP, StreamTransportCLI)
}

// StreamToolStatus is the outcome reported on `tool_end` events.
type StreamToolStatus string

const (
	StreamToolStatusOK    StreamToolStatus = "ok"
	StreamToolStatusError StreamToolStatus = "error"
)

// ParseStreamToolStatus validates a `tool_end` status value.
func ParseStreamToolStatus(raw string) (StreamToolStatus, error) {
	//exhaustive:enforce
	switch StreamToolStatus(raw) {
	case StreamToolStatusOK, StreamToolStatusError:
		return StreamToolStatus(raw), nil
	}
	return "", fmt.Errorf("unknown stream tool status %q (known: %s, %s)", raw, StreamToolStatusOK, StreamToolStatusError)
}

// StreamStopReason is the stop reason reported on `done` events.
type StreamStopReason string

const (
	StreamStopReasonEndTurn   StreamStopReason = "end_turn"
	StreamStopReasonMaxTokens StreamStopReason = "max_tokens"
	StreamStopReasonCancelled StreamStopReason = "cancelled"
	StreamStopReasonError     StreamStopReason = "error"
)

// ParseStreamStopReason validates a `done` event stop reason.
func ParseStreamStopReason(raw string) (StreamStopReason, error) {
	//exhaustive:enforce
	switch StreamStopReason(raw) {
	case StreamStopReasonEndTurn, StreamStopReasonMaxTokens,
		StreamStopReasonCancelled, StreamStopReasonError:
		return StreamStopReason(raw), nil
	}
	return "", fmt.Errorf("unknown stream stop reason %q", raw)
}

const (
	// DefaultStreamTimeout bounds RunStream when neither opts.Timeout nor ctx
	// carries a deadline.
	DefaultStreamTimeout = 10 * time.Minute

	streamKillWaitDelay  = 2 * time.Second
	maxStreamLineBytes   = 4 * 1024 * 1024
	maxStreamStderrBytes = 64 * 1024
	maxModelNameBytes    = 128
	streamExitTimedOut   = 124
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
	// PromptReader streams the prompt to stdin and takes precedence over Prompt.
	PromptReader io.Reader
	// Dir is the working directory for `gig run` (empty inherits process cwd).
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
	// ExtraArgs are forwarded verbatim after `--`.
	ExtraArgs []string
	// Env overrides the child environment when non-nil; nil uses gigsettings.Env()
	// (caller env minus TMUX and TMUX_PANE).
	Env []string
	// Stderr receives a real-time tee of gig/agent stderr when non-nil.
	Stderr io.Writer
	// Timeout bounds the subprocess. When <= 0 and ctx has no deadline,
	// DefaultStreamTimeout applies.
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

// StreamExitError reports a failed `gig run --stream` execution alongside the
// structured stream errors and bounded stderr captured before exit.
type StreamExitError struct {
	ExitCode     int
	StopReason   StreamStopReason
	StreamErrors []string
	Stderr       string
}

func (e *StreamExitError) Error() string {
	if len(e.StreamErrors) > 0 {
		return fmt.Sprintf("gig run --stream (exit %d): %s", e.ExitCode, strings.Join(e.StreamErrors, "; "))
	}
	if detail := strings.TrimSpace(e.Stderr); detail != "" {
		first, _, _ := strings.Cut(detail, "\n")
		return fmt.Sprintf("gig run --stream (exit %d): %s", e.ExitCode, strings.TrimSpace(first))
	}
	return fmt.Sprintf("gig run --stream: exit %d", e.ExitCode)
}

// ValidateStreamOptions checks all StreamOptions fields before any subprocess
// starts, returning a ValidationErr on invalid input.
func ValidateStreamOptions(opts StreamOptions) error {
	if opts.Role != "" {
		if msg := validate.ValidateRole(opts.Role); msg != "" {
			return ValidationErr("gig run --stream: %s", msg)
		}
	}
	if opts.Preset != "" {
		if msg := validate.ValidateAgentPresetName(opts.Preset); msg != "" {
			return ValidationErr("gig run --stream: %s", msg)
		}
	}
	if opts.CLI != "" {
		if msg := validate.ValidateIdentifier(opts.CLI, "CLI name"); msg != "" {
			return ValidationErr("gig run --stream: %s", msg)
		}
	}
	if opts.Model != "" {
		if err := validateModelName(opts.Model); err != nil {
			return ValidationErr("gig run --stream: %s", err.Error())
		}
	}
	if opts.Effort != "" {
		if msg := validate.ValidateIdentifier(opts.Effort, "effort"); msg != "" {
			return ValidationErr("gig run --stream: %s", msg)
		}
	}
	if _, err := ParseApprovalMode(string(opts.Approval)); err != nil {
		return ValidationErr("gig run --stream: %s", err.Error())
	}
	return nil
}

func validateModelName(model string) error {
	if strings.TrimSpace(model) == "" {
		return errors.New("model name must not be blank")
	}
	if len(model) > maxModelNameBytes {
		return fmt.Errorf("model name exceeds maximum length of %d bytes", maxModelNameBytes)
	}
	if strings.ContainsAny(model, "\r\n\x00") {
		return errors.New("model name must be single-line with no NUL bytes")
	}
	return nil
}

func gigRunStreamArgv(opts StreamOptions, resolvedPreset string) []string {
	argv := []string{gigBinary, "run", normalizeRole(opts.Role), "--stream"}
	if resolvedPreset != "" {
		argv = append(argv, "--preset", resolvedPreset)
	}
	if opts.CLI != "" {
		argv = append(argv, "--cli", opts.CLI)
	}
	if opts.Model != "" {
		argv = append(argv, "--model", opts.Model)
	}
	if opts.Effort != "" {
		argv = append(argv, "--effort", opts.Effort)
	}
	if opts.Approval != "" {
		argv = append(argv, "--approval", string(opts.Approval))
	}
	if len(opts.ExtraArgs) > 0 {
		argv = append(argv, "--")
		argv = append(argv, opts.ExtraArgs...)
	}
	return argv
}

// RunStream executes `gig run [role] --stream`, invokes onEvent synchronously
// for each decoded schema-1 NDJSON line as it arrives, and returns the
// aggregated StreamResult. On failure or cancellation, the partial result is
// returned alongside the error so callers retain streamed text, usage, and
// error details.
func RunStream(parent context.Context, opts StreamOptions, onEvent func(StreamEvent)) (*StreamResult, error) {
	if err := ValidateStreamOptions(opts); err != nil {
		return nil, err
	}

	resolvedPreset := opts.Preset
	if resolvedPreset == reservedPresetNone {
		resolvedPreset = whoPreset(parent, opts.Dir, resolvedPreset)
	}

	runCtx, cancel := boundStreamContext(parent, opts.Timeout)
	defer cancel()

	argv := gigRunStreamArgv(opts, resolvedPreset)
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if opts.Env != nil {
		cmd.Env = opts.Env
	} else {
		cmd.Env = gigsettings.Env()
	}
	// Run in an isolated process group so cancellation or timeout tears down
	// gig and every descendant agent/tool process without leaving zombies.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = streamKillWaitDelay

	if opts.PromptReader != nil {
		cmd.Stdin = opts.PromptReader
	} else if opts.Prompt != "" {
		cmd.Stdin = strings.NewReader(opts.Prompt)
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, SubprocessErr("gig run --stream: stdout pipe: %v", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, SubprocessErr("gig run --stream: stderr pipe: %v", err)
	}

	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, gigMissingErr()
		}
		return nil, SubprocessErr("gig run --stream: start: %v", err)
	}
	pid := cmd.Process.Pid

	stderrTail := newBoundedTail(maxStreamStderrBytes)
	var stderrDst io.Writer = stderrTail
	if opts.Stderr != nil {
		stderrDst = io.MultiWriter(opts.Stderr, stderrTail)
	}
	var stderrWG sync.WaitGroup
	stderrWG.Add(1)
	go func() {
		defer stderrWG.Done()
		_, _ = io.Copy(stderrDst, stderrPipe)
	}()

	acc := newStreamAccumulator()
	readErr := readStreamLines(stdoutPipe, func(line []byte) {
		acc.consumeLine(line, onEvent)
	})
	stderrWG.Wait()
	waitErr := cmd.Wait()
	if runCtx.Err() != nil {
		// Re-signal the process group after Wait to eliminate any stray
		// grandchild that forked right before cancellation.
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}

	res := acc.finish(stderrTail.String())
	return finalizeStreamResult(runCtx, res, acc.doneExitCode, readErr, waitErr)
}

// RunHeadless runs `gig run [role] --stream` to completion without a per-event
// callback and returns the full aggregated StreamResult.
func RunHeadless(ctx context.Context, opts StreamOptions) (*StreamResult, error) {
	return RunStream(ctx, opts, nil)
}

// RunHeadlessText runs `gig run [role] --stream` to completion and returns the
// assembled final assistant text for callers that only need plain text output.
func RunHeadlessText(ctx context.Context, opts StreamOptions) (string, error) {
	res, err := RunHeadless(ctx, opts)
	if res == nil {
		return "", err
	}
	return res.Text, err
}

func boundStreamContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(parent, timeout)
	}
	if _, hasDeadline := parent.Deadline(); hasDeadline {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, DefaultStreamTimeout)
}

func finalizeStreamResult(runCtx context.Context, res *StreamResult, doneExit *int, readErr, waitErr error) (*StreamResult, error) {
	if ctxErr := runCtx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			res.ExitCode = streamExitTimedOut
		} else if code, ok := waitExitCode(waitErr); ok {
			res.ExitCode = code
		}
		return res, fmt.Errorf("gig run --stream: %w", ctxErr)
	}

	if waitErr != nil {
		if code, ok := waitExitCode(waitErr); ok {
			res.ExitCode = code
			return res, &StreamExitError{
				ExitCode:     code,
				StopReason:   res.StopReason,
				StreamErrors: res.Errors,
				Stderr:       res.Stderr,
			}
		}
		return res, SubprocessErr("gig run --stream: wait: %v", waitErr)
	}

	if doneExit != nil {
		res.ExitCode = *doneExit
	}
	if res.ExitCode != 0 || (len(res.Errors) > 0 && res.StopReason == StreamStopReasonError) {
		code := res.ExitCode
		if code == 0 {
			code = 1
			res.ExitCode = code
		}
		return res, &StreamExitError{
			ExitCode:     code,
			StopReason:   res.StopReason,
			StreamErrors: res.Errors,
			Stderr:       res.Stderr,
		}
	}
	if readErr != nil {
		return res, SubprocessErr("gig run --stream: read stdout: %v", readErr)
	}
	return res, nil
}

func waitExitCode(err error) (int, bool) {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return 0, false
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), true
	}
	return ee.ExitCode(), true
}

// readStreamLines reads LF-delimited lines from r using bufio.Reader so lines
// up to maxStreamLineBytes decode without hitting bufio.Scanner's 64 KiB cap.
// Physical lines exceeding maxStreamLineBytes are drained and skipped.
func readStreamLines(r io.Reader, handle func(line []byte)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var lineBuf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		switch {
		case err == nil:
			if len(lineBuf) == 0 {
				emitTrimmedLine(chunk, handle)
			} else {
				if len(lineBuf)+len(chunk) <= maxStreamLineBytes {
					lineBuf = append(lineBuf, chunk...)
					emitTrimmedLine(lineBuf, handle)
				}
				lineBuf = lineBuf[:0]
			}
		case errors.Is(err, bufio.ErrBufferFull):
			if len(lineBuf)+len(chunk) <= maxStreamLineBytes {
				lineBuf = append(lineBuf, chunk...)
			} else {
				// Drain the rest of this oversized line without retaining it.
				lineBuf = lineBuf[:0]
				if derr := drainToNewline(br); derr != nil {
					if errors.Is(derr, io.EOF) {
						return nil
					}
					return derr
				}
			}
		case errors.Is(err, io.EOF):
			if len(lineBuf)+len(chunk) > 0 && len(lineBuf)+len(chunk) <= maxStreamLineBytes {
				lineBuf = append(lineBuf, chunk...)
				emitTrimmedLine(lineBuf, handle)
			}
			return nil
		default:
			return err
		}
	}
}

func drainToNewline(br *bufio.Reader) error {
	for {
		_, err := br.ReadSlice('\n')
		if err == nil {
			return nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
}

func emitTrimmedLine(raw []byte, handle func([]byte)) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 {
		handle(trimmed)
	}
}

type streamAccumulator struct {
	res          StreamResult
	textBuf      strings.Builder
	thoughtBuf   strings.Builder
	toolByID     map[string]int
	doneExitCode *int
}

func newStreamAccumulator() *streamAccumulator {
	return &streamAccumulator{toolByID: make(map[string]int)}
}

func (a *streamAccumulator) consumeLine(line []byte, onEvent func(StreamEvent)) {
	var ev StreamEvent
	if err := json.Unmarshal(line, &ev); err != nil || ev.Schema != gigSchema {
		return
	}
	if ev.Type == "" {
		// Detect gig's pre-launch JSON error envelope (`{"schema":1,"error":{"message":...}}`).
		if msg, ok := switchEnvelopeError(line); ok {
			a.res.Errors = append(a.res.Errors, msg)
		}
		return
	}

	switch ev.Type {
	case StreamEventStart:
		a.res.CLI = ev.CLI
		a.res.Role = ev.Role
		a.res.Model = ev.Model
		a.res.Effort = ev.Effort
		a.res.Transport = ev.Transport
		a.res.SessionID = ev.SessionID
	case StreamEventThought:
		a.thoughtBuf.WriteString(ev.Text)
	case StreamEventText:
		a.textBuf.WriteString(ev.Text)
	case StreamEventToolStart:
		a.res.ToolCalls++
		idx := len(a.res.Tools)
		a.res.Tools = append(a.res.Tools, StreamToolCall{
			ID:    ev.ID,
			Name:  ev.Name,
			Title: ev.Title,
		})
		if ev.ID != "" {
			a.toolByID[ev.ID] = idx
		}
	case StreamEventToolEnd:
		if ev.Status == StreamToolStatusError {
			a.res.ToolErrors++
		}
		if idx, ok := a.toolByID[ev.ID]; ok && ev.ID != "" {
			a.res.Tools[idx].Status = ev.Status
			if a.res.Tools[idx].Name == "" {
				a.res.Tools[idx].Name = ev.Name
			}
		} else {
			a.res.Tools = append(a.res.Tools, StreamToolCall{
				ID:     ev.ID,
				Name:   ev.Name,
				Status: ev.Status,
			})
		}
	case StreamEventUsage:
		a.mergeUsage(ev)
	case StreamEventError:
		if msg := strings.TrimSpace(ev.Message); msg != "" {
			a.res.Errors = append(a.res.Errors, msg)
		}
	case StreamEventDone:
		if ev.ExitCode != nil {
			code := *ev.ExitCode
			a.doneExitCode = &code
		}
		if ev.StopReason != "" {
			a.res.StopReason = ev.StopReason
		}
	default:
		// Tolerate unknown future schema-1 event types while forwarding to onEvent.
	}

	if onEvent != nil {
		onEvent(ev)
	}
}

func (a *streamAccumulator) mergeUsage(ev StreamEvent) {
	if ev.InputTokens == nil && ev.OutputTokens == nil && ev.CapacityTokens == nil {
		return
	}
	if a.res.Usage == nil {
		a.res.Usage = &StreamUsage{}
	}
	if ev.InputTokens != nil {
		v := *ev.InputTokens
		a.res.Usage.InputTokens = &v
	}
	if ev.OutputTokens != nil {
		v := *ev.OutputTokens
		a.res.Usage.OutputTokens = &v
	}
	if ev.CapacityTokens != nil {
		v := *ev.CapacityTokens
		a.res.Usage.CapacityTokens = &v
	}
}

func (a *streamAccumulator) finish(stderr string) *StreamResult {
	a.res.Text = a.textBuf.String()
	a.res.Thought = a.thoughtBuf.String()
	a.res.Stderr = stderr
	out := a.res
	return &out
}

// boundedTail retains the last max bytes written to it.
type boundedTail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newBoundedTail(max int) *boundedTail {
	return &boundedTail{max: max}
}

func (b *boundedTail) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		return len(p), nil
	}
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append(b.buf[:0], b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *boundedTail) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
