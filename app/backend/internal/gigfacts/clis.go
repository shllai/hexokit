package gigfacts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hexokit/internal/gigsettings"
	"hexokit/internal/validate"
)

const (
	// AuthStatusTimeout bounds `gig auth status --json`, which runs per-CLI
	// non-secret readiness probes across installed CLIs.
	AuthStatusTimeout = gigsettings.RefreshTimeout

	// CLIInstallTimeout bounds live `gig clis install|upgrade` package-manager runs.
	CLIInstallTimeout = 180 * time.Second

	// CLIDryRunTimeout bounds `gig clis install|upgrade --dry-run`.
	CLIDryRunTimeout = 15 * time.Second
)

// AuthStatusValue is the non-secret authentication readiness reported by
// `gig auth status --json`.
type AuthStatusValue string

const (
	AuthReady           AuthStatusValue = "ready"
	AuthUnauthenticated AuthStatusValue = "unauthenticated"
	AuthNotInstalled    AuthStatusValue = "not_installed"
	AuthUnknown         AuthStatusValue = "unknown"
)

// ParseAuthStatus parses a raw auth status string into AuthStatusValue.
func ParseAuthStatus(s string) (AuthStatusValue, bool) {
	switch s {
	case string(AuthReady):
		return AuthReady, true
	case string(AuthUnauthenticated):
		return AuthUnauthenticated, true
	case string(AuthNotInstalled):
		return AuthNotInstalled, true
	case string(AuthUnknown):
		return AuthUnknown, true
	default:
		return "", false
	}
}

// CLIAction is the lifecycle verb passed to `gig clis`.
type CLIAction string

const (
	CLIActionInstall CLIAction = "install"
	CLIActionUpgrade CLIAction = "upgrade"
)

// ParseCLIAction parses a raw action string into CLIAction.
func ParseCLIAction(s string) (CLIAction, bool) {
	switch s {
	case string(CLIActionInstall):
		return CLIActionInstall, true
	case string(CLIActionUpgrade):
		return CLIActionUpgrade, true
	default:
		return "", false
	}
}

// CLITarget identifies whether a `gig clis` action targeted the CLI binary
// itself or its separate ACP adapter.
type CLITarget string

const (
	CLITargetCLI CLITarget = "cli"
	CLITargetACP CLITarget = "acp"
)

// ParseCLITarget parses a raw target string into CLITarget.
func ParseCLITarget(s string) (CLITarget, bool) {
	switch s {
	case string(CLITargetCLI):
		return CLITargetCLI, true
	case string(CLITargetACP):
		return CLITargetACP, true
	default:
		return "", false
	}
}

// AuthStatusRow is one CLI's non-secret readiness row from `gig auth status --json`.
type AuthStatusRow struct {
	CLI       string          `json:"cli"`
	Installed bool            `json:"installed"`
	Status    AuthStatusValue `json:"status"`
	Method    string          `json:"method,omitempty"`
	Login     []string        `json:"login,omitempty"`
}

// CLIInstallResult is the structured result of `gig clis install|upgrade --json`.
type CLIInstallResult struct {
	CLI      string    `json:"cli"`
	Target   CLITarget `json:"target"`
	Binary   string    `json:"binary,omitempty"`
	Action   CLIAction `json:"action"`
	Manager  string    `json:"manager"`
	Argv     []string  `json:"argv"`
	DryRun   bool      `json:"dry_run"`
	ExitCode *int      `json:"exit_code,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// AuthStatus runs `gig auth status --json` and returns per-CLI non-secret
// authentication readiness rows plus deduplicated warnings.
func AuthStatus(ctx context.Context) ([]AuthStatusRow, []string, error) {
	var rows *[]AuthStatusRow
	warnings, err := gigsettings.ReadJSON(ctx, AuthStatusTimeout, &rows, "auth", "status", "--json")
	if err != nil {
		return nil, nil, err
	}
	if rows == nil {
		return nil, nil, &gigsettings.UnavailableError{Msg: "gig auth status --json: null result"}
	}
	out := make([]AuthStatusRow, len(*rows))
	for i, row := range *rows {
		if parsed, ok := ParseAuthStatus(string(row.Status)); ok {
			row.Status = parsed
		} else {
			row.Status = AuthUnknown
		}
		out[i] = row
	}
	return out, warnings, nil
}

// CLIInstall installs a CLI (or its separate ACP adapter when acp is true) via
// `gig clis install`.
func CLIInstall(ctx context.Context, cli, method string, acp, dryRun bool) (CLIInstallResult, []string, error) {
	return runCLIAction(ctx, CLIActionInstall, cli, method, acp, dryRun)
}

// CLIUpgrade upgrades a CLI (or its separate ACP adapter when acp is true) via
// `gig clis upgrade`.
func CLIUpgrade(ctx context.Context, cli, method string, acp, dryRun bool) (CLIInstallResult, []string, error) {
	return runCLIAction(ctx, CLIActionUpgrade, cli, method, acp, dryRun)
}

func runCLIAction(ctx context.Context, action CLIAction, cli, method string, acp, dryRun bool) (CLIInstallResult, []string, error) {
	if msg := validate.ValidateIdentifier(cli, "CLI name"); msg != "" {
		return CLIInstallResult{}, nil, &gigsettings.ValidationError{Msg: msg}
	}
	if method != "" {
		if msg := validate.ValidateIdentifier(method, "Install method"); msg != "" {
			return CLIInstallResult{}, nil, &gigsettings.ValidationError{Msg: msg}
		}
	}

	args := []string{"clis", string(action), cli}
	if method != "" {
		args = append(args, "--method", method)
	}
	if acp {
		args = append(args, "--acp")
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")

	timeout := CLIInstallTimeout
	if dryRun {
		timeout = CLIDryRunTimeout
	}

	out, err := gigsettings.Exec(ctx, gigsettings.Call{Timeout: timeout, Args: args})
	if err != nil {
		return handleCLIActionExecError(err, action, args, timeout)
	}

	env, decodeErr := gigsettings.DecodeEnvelope(out.Stdout, args)
	if decodeErr != nil {
		return CLIInstallResult{}, nil, decodeErr
	}
	return decodeCLIInstallEnvelope(env, out.Stderr, action, args)
}

func handleCLIActionExecError(err error, action CLIAction, args []string, timeout time.Duration) (CLIInstallResult, []string, error) {
	if errors.Is(err, gigsettings.ErrNotInstalled) {
		return CLIInstallResult{}, nil, err
	}
	var exitErr *gigsettings.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.Code == 2 {
			msg := strings.TrimSpace(string(exitErr.Stderr))
			if env, derr := gigsettings.DecodeEnvelope(exitErr.Stdout, args); derr == nil && env.Error != nil && env.Error.Message != "" {
				msg = env.Error.Message
			}
			if msg == "" {
				msg = exitErr.Error()
			}
			return CLIInstallResult{}, nil, &gigsettings.UsageError{Message: msg}
		}
		if env, derr := gigsettings.DecodeEnvelope(exitErr.Stdout, args); derr == nil {
			if env.Error != nil {
				return CLIInstallResult{}, nil, &gigsettings.RefusedError{
					Message: env.Error.Message,
					Field:   env.Error.Field,
				}
			}
			var res *CLIInstallResult
			if rerr := gigsettings.DecodeResult(env, args, &res); rerr == nil && res != nil {
				normalizeCLIInstallResult(res)
				return *res, dedupeWarnings(env.Warnings, exitErr.Stderr), nil
			}
		}
		return CLIInstallResult{}, nil, &gigsettings.UnavailableError{Msg: exitErr.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return CLIInstallResult{}, nil, &gigsettings.UnavailableError{
			Msg: fmt.Sprintf("gig clis %s timed out after %s", action, timeout),
		}
	}
	return CLIInstallResult{}, nil, &gigsettings.UnavailableError{Msg: err.Error()}
}

func decodeCLIInstallEnvelope(env gigsettings.Envelope, stderr []byte, action CLIAction, args []string) (CLIInstallResult, []string, error) {
	if env.Error != nil {
		return CLIInstallResult{}, nil, &gigsettings.RefusedError{
			Message: env.Error.Message,
			Field:   env.Error.Field,
		}
	}
	var res *CLIInstallResult
	if err := gigsettings.DecodeResult(env, args, &res); err != nil {
		return CLIInstallResult{}, nil, err
	}
	if res == nil {
		return CLIInstallResult{}, nil, &gigsettings.UnavailableError{
			Msg: fmt.Sprintf("gig clis %s: null result", action),
		}
	}
	normalizeCLIInstallResult(res)
	return *res, dedupeWarnings(env.Warnings, stderr), nil
}

func normalizeCLIInstallResult(res *CLIInstallResult) {
	if parsed, ok := ParseCLIAction(string(res.Action)); ok {
		res.Action = parsed
	}
	if parsed, ok := ParseCLITarget(string(res.Target)); ok {
		res.Target = parsed
	}
}

func dedupeWarnings(envWarnings []string, stderr []byte) []string {
	var out []string
	seen := map[string]bool{}
	add := func(w string) {
		if w != "" && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	for _, w := range envWarnings {
		add(w)
	}
	for _, line := range strings.Split(string(stderr), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "warning:"); ok {
			add(strings.TrimSpace(rest))
		}
	}
	return out
}
