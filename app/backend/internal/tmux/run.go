package tmux

// The tmux subprocess runner core. Every tmux invocation that follows the
// stderr-in-error convention routes through Run/RunOutput — internal/daemon,
// internal/riff, and cmd/xk delegate here instead of hand-copying the
// exec.CommandContext + capture-stderr + wrap-trimmed-stderr idiom.
//
// Deliberately NOT part of the core:
//   - Timeouts: the ctx is caller-owned. Each call site keeps its own budget
//     (Constitution §I keeps timeouts at call sites).
//   - Socket targeting: callers build their own argv prefix (`-L`/`-S`/bare) —
//     the targeting flavors are documented per-site semantics, never unified.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// runWaitDelay bounds the wait for the client's output pipes once it has exited
// or been killed. The client hands them to the server, so a hung server holds
// them open and Wait would outlast every context deadline.
const runWaitDelay = 500 * time.Millisecond

// RunOpts carries optional per-invocation overrides for the tmux runner core.
type RunOpts struct {
	Env []string // nil inherits the process environment without tmux client context
	Dir string   // "" inherits the process CWD
}

// Run executes `tmux <args...>` via exec.CommandContext (explicit argv slice,
// never shell strings). On non-zero exit the returned error carries tmux's
// trimmed stderr appended ("%w: %s") so callers can pattern-match diagnostic
// text; when stderr is empty the bare error is returned.
func Run(ctx context.Context, args []string, opts RunOpts) error {
	cmd := newRunCmd(ctx, args, opts)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := exitErr(cmd.Run()); err != nil {
		return wrapStderr(err, stderr.String())
	}
	return nil
}

// RunOutput executes `tmux <args...>` returning raw stdout on success; on
// failure the error carries trimmed stderr per the same convention as Run
// (stdout is excluded from the error text).
func RunOutput(ctx context.Context, args []string, opts RunOpts) ([]byte, error) {
	out, err := runOutput(ctx, args, opts)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RunOutputPartial is RunOutput keeping the stdout captured before a failure,
// for a command sequence whose first command prints what a later failure left
// behind.
func RunOutputPartial(ctx context.Context, args []string, opts RunOpts) ([]byte, error) {
	return runOutput(ctx, args, opts)
}

// runOutput retains any stdout captured before a subprocess failure.
func runOutput(ctx context.Context, args []string, opts RunOpts) ([]byte, error) {
	cmd := newRunCmd(ctx, args, opts)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err = exitErr(err); err != nil {
		return out, wrapStderr(err, stderr.String())
	}
	return out, nil
}

// ScrubClientEnv returns os.Environ() minus TMUX and TMUX_PANE so child tmux
// commands cannot attribute work to an unrelated pane on the target server.
func ScrubClientEnv() []string {
	parentEnv := os.Environ()
	env := make([]string, 0, len(parentEnv))
	for _, entry := range parentEnv {
		name, _, _ := strings.Cut(entry, "=")
		if name != "TMUX" && name != "TMUX_PANE" {
			env = append(env, entry)
		}
	}
	return env
}

// newRunCmd builds the exec.Cmd shared by Run/RunOutput, applying the
// RunOpts inheritance semantics and resolving the real tmux binary (skipping
// the rk tmux-guard shim).
func newRunCmd(ctx context.Context, args []string, opts RunOpts) *exec.Cmd {
	env := opts.Env
	if env == nil {
		env = ScrubClientEnv()
	}
	cmd := exec.CommandContext(ctx, ResolveBinary(opts.Env), args...)
	cmd.Env = env
	cmd.Dir = opts.Dir
	cmd.WaitDelay = runWaitDelay
	return cmd
}

// exitErr drops exec.ErrWaitDelay, which Wait returns only for a command that
// exited successfully while something else still held its pipes.
func exitErr(err error) error {
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

// wrapStderr wraps err with the trimmed stderr text ("%w: %s"), falling back
// to the bare error when trimmed stderr is empty.
func wrapStderr(err error, stderr string) error {
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}
