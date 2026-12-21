package gigfacts

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"hexokit/internal/gigsettings"
	"hexokit/internal/validate"
)

const (
	// MCPReadTimeout bounds `gig mcp ls --json` and `gig mcp status --json`.
	MCPReadTimeout = gigsettings.RefreshTimeout

	// MCPWriteTimeout bounds `gig mcp install` and `gig mcp rm`, which rewrite
	// up to seven agent CLI config files.
	MCPWriteTimeout = EventsTimeout
)

var (
	mcpServerNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
	mcpEnvKeyRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	mcpEnvRefRe     = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*$`)
)

// MCPServerSummary is one configured MCP server entry reported by `gig mcp ls --json`.
// EnvKeys and HeaderKeys carry key names only — never values.
type MCPServerSummary struct {
	Name       string   `json:"name"`
	Transport  string   `json:"transport"`
	Owner      string   `json:"owner"`
	Command    []string `json:"command,omitempty"`
	URL        string   `json:"url,omitempty"`
	EnvKeys    []string `json:"env_keys,omitempty"`
	HeaderKeys []string `json:"header_keys,omitempty"`
}

// MCPCLIRow is one CLI's MCP config summary from `gig mcp ls --json`.
type MCPCLIRow struct {
	CLI       string             `json:"cli"`
	Installed bool               `json:"installed"`
	Installer string             `json:"installer"`
	Path      string             `json:"path"`
	Project   string             `json:"project,omitempty"`
	Key       string             `json:"key"`
	Found     bool               `json:"found"`
	Servers   []MCPServerSummary `json:"servers"`
}

// MCPStatusState is the per-CLI verification state reported by `gig mcp status --json`.
type MCPStatusState string

const (
	MCPStateCurrent    MCPStatusState = "current"
	MCPStateStale      MCPStatusState = "stale"
	MCPStateDangling   MCPStatusState = "dangling"
	MCPStateMissing    MCPStatusState = "missing"
	MCPStateUnreadable MCPStatusState = "unreadable"
	MCPStateUnknown    MCPStatusState = "unknown"
)

// ParseMCPStatusState parses a raw status state string into MCPStatusState.
func ParseMCPStatusState(s string) (MCPStatusState, bool) {
	//exhaustive:enforce
	switch MCPStatusState(s) {
	case MCPStateCurrent, MCPStateStale, MCPStateDangling, MCPStateMissing, MCPStateUnreadable, MCPStateUnknown:
		return MCPStatusState(s), true
	}
	return "", false
}

// MCPStatusRow is one `(cli, tool, server)` row of `gig mcp status --json`.
// Runnable is nullable in gig output (e.g. HTTP servers or unreadable configs).
type MCPStatusRow struct {
	CLI      string         `json:"cli"`
	Tool     string         `json:"tool"`
	Server   string         `json:"server"`
	Path     string         `json:"path,omitempty"`
	Present  bool           `json:"present"`
	Current  bool           `json:"current"`
	Runnable *bool          `json:"runnable"`
	State    MCPStatusState `json:"state"`
	Detail   string         `json:"detail,omitempty"`
}

// MCPInstallSpec is the installed server specification echoed by `gig mcp install --json`.
type MCPInstallSpec struct {
	Transport string            `json:"transport"`
	Argv      []string          `json:"argv,omitempty"`
	URL       string            `json:"url,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// MCPCLIAction is one CLI's outcome row in `gig mcp install|rm --json`.
type MCPCLIAction struct {
	CLI    string `json:"cli"`
	Path   string `json:"path,omitempty"`
	Action string `json:"action"`
	Server string `json:"server,omitempty"`
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
}

// MCPInstallResult is the schema-1 result of `gig mcp install --json`.
type MCPInstallResult struct {
	By     string         `json:"by"`
	Name   string         `json:"name"`
	Spec   MCPInstallSpec `json:"spec"`
	DryRun bool           `json:"dry_run"`
	Record string         `json:"record,omitempty"`
	CLIs   []MCPCLIAction `json:"clis"`
}

// MCPRemoveResult is the schema-1 result of `gig mcp rm --json`.
type MCPRemoveResult struct {
	By            string         `json:"by"`
	Name          string         `json:"name,omitempty"`
	DryRun        bool           `json:"dry_run"`
	Record        string         `json:"record,omitempty"`
	RecordRemoved bool           `json:"record_removed"`
	CLIs          []MCPCLIAction `json:"clis"`
}

// MCPInstallOptions configures `MCPInstall`.
type MCPInstallOptions struct {
	By     string
	Name   string
	CLIs   []string
	DryRun bool
	Env    map[string]string
	Argv   []string
	URL    string
}

// MCPRemoveOptions configures `MCPRemove`.
type MCPRemoveOptions struct {
	By     string
	Name   string
	CLIs   []string
	DryRun bool
}

// MCPList runs `gig mcp ls --json` and returns per-CLI MCP server summaries.
func MCPList(ctx context.Context) ([]MCPCLIRow, []string, error) {
	var rows *[]MCPCLIRow
	warnings, err := gigsettings.ReadJSON(ctx, MCPReadTimeout, &rows, "mcp", "ls", "--json")
	if err != nil {
		return nil, nil, err
	}
	if rows == nil {
		return nil, nil, &gigsettings.UnavailableError{Msg: "gig mcp ls --json: null result"}
	}
	out := make([]MCPCLIRow, len(*rows))
	for i, row := range *rows {
		if row.Servers == nil {
			row.Servers = []MCPServerSummary{}
		}
		out[i] = row
	}
	return out, warnings, nil
}

// MCPStatus runs `gig mcp status --json`. gig intentionally exits 1 whenever an
// installed CLI has a stale, dangling, or unreadable entry while still printing
// a valid schema-1 envelope on stdout; exit-1 envelopes with a non-nil result
// array decode cleanly without returning an error.
func MCPStatus(ctx context.Context) ([]MCPStatusRow, []string, error) {
	args := []string{"mcp", "status", "--json"}
	out, err := gigsettings.Exec(ctx, gigsettings.Call{Timeout: MCPReadTimeout, Args: args})
	if err != nil {
		var rows []MCPStatusRow
		warnings, herr := decodeMCPEnvelopeError(err, "status", args, MCPReadTimeout, &rows)
		if herr != nil {
			return nil, nil, herr
		}
		return normalizeMCPStatusRows(rows), warnings, nil
	}
	env, decodeErr := gigsettings.DecodeEnvelope(out.Stdout, args)
	if decodeErr != nil {
		return nil, nil, decodeErr
	}
	var rows []MCPStatusRow
	warnings, derr := decodeMCPResultEnvelope(env, out.Stderr, "status", args, &rows)
	if derr != nil {
		return nil, nil, derr
	}
	return normalizeMCPStatusRows(rows), warnings, nil
}

func normalizeMCPStatusRows(rows []MCPStatusRow) []MCPStatusRow {
	out := make([]MCPStatusRow, len(rows))
	for i, row := range rows {
		if parsed, ok := ParseMCPStatusState(string(row.State)); ok {
			row.State = parsed
		} else {
			row.State = MCPStateUnknown
		}
		out[i] = row
	}
	return out
}

// MCPInstall validates all inputs strictly before executing `gig mcp install`.
func MCPInstall(ctx context.Context, opts MCPInstallOptions) (MCPInstallResult, []string, error) {
	by, err := validateMCPTool(opts.By)
	if err != nil {
		return MCPInstallResult{}, nil, err
	}
	if strings.TrimSpace(opts.Name) == "" {
		return MCPInstallResult{}, nil, &gigsettings.ValidationError{Msg: "MCP server name cannot be empty"}
	}
	if err := validateMCPServerName(opts.Name); err != nil {
		return MCPInstallResult{}, nil, err
	}
	if err := validateMCPCLIs(opts.CLIs); err != nil {
		return MCPInstallResult{}, nil, err
	}

	hasArgv := len(opts.Argv) > 0
	hasURL := opts.URL != ""
	if hasArgv == hasURL {
		return MCPInstallResult{}, nil, &gigsettings.ValidationError{
			Msg: "MCP install requires exactly one transport: either argv (stdio) or url (http)",
		}
	}

	if hasArgv {
		if strings.TrimSpace(opts.Argv[0]) == "" {
			return MCPInstallResult{}, nil, &gigsettings.ValidationError{Msg: "MCP command executable cannot be empty"}
		}
		for _, a := range opts.Argv {
			if strings.ContainsAny(a, "\x00\r\n") {
				return MCPInstallResult{}, nil, &gigsettings.ValidationError{Msg: "MCP command arguments cannot contain control characters"}
			}
		}
	} else {
		if len(opts.Env) > 0 {
			return MCPInstallResult{}, nil, &gigsettings.ValidationError{Msg: "env variables are only supported for stdio MCP servers"}
		}
		if err := validateMCPURL(opts.URL); err != nil {
			return MCPInstallResult{}, nil, err
		}
	}

	envKeys, err := validateMCPEnv(opts.Env)
	if err != nil {
		return MCPInstallResult{}, nil, err
	}

	args := []string{"mcp", "install", "--by", by, opts.Name}
	for _, c := range opts.CLIs {
		args = append(args, "--cli", c)
	}
	if opts.DryRun {
		args = append(args, "--dry-run")
	}
	for _, k := range envKeys {
		args = append(args, "--env", k+"="+opts.Env[k])
	}
	args = append(args, "--json")
	if hasURL {
		args = append(args, "--url", opts.URL)
	} else {
		args = append(args, "--")
		args = append(args, opts.Argv...)
	}

	var res MCPInstallResult
	warnings, rerr := execMCPWrite(ctx, "install", args, &res)
	if rerr != nil {
		return MCPInstallResult{}, nil, rerr
	}
	if res.CLIs == nil {
		res.CLIs = []MCPCLIAction{}
	}
	return res, warnings, nil
}

// MCPRemove validates inputs and runs `gig mcp rm` for a tool-owned MCP server
// (or all servers owned by By when Name is empty).
func MCPRemove(ctx context.Context, opts MCPRemoveOptions) (MCPRemoveResult, []string, error) {
	by, err := validateMCPTool(opts.By)
	if err != nil {
		return MCPRemoveResult{}, nil, err
	}
	if opts.Name != "" {
		if err := validateMCPServerName(opts.Name); err != nil {
			return MCPRemoveResult{}, nil, err
		}
	}
	if err := validateMCPCLIs(opts.CLIs); err != nil {
		return MCPRemoveResult{}, nil, err
	}

	args := []string{"mcp", "rm", "--by", by}
	if opts.Name != "" {
		args = append(args, opts.Name)
	}
	for _, c := range opts.CLIs {
		args = append(args, "--cli", c)
	}
	if opts.DryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, "--json")

	var res MCPRemoveResult
	warnings, rerr := execMCPWrite(ctx, "rm", args, &res)
	if rerr != nil {
		return MCPRemoveResult{}, nil, rerr
	}
	if res.CLIs == nil {
		res.CLIs = []MCPCLIAction{}
	}
	return res, warnings, nil
}

func validateMCPTool(raw string) (string, error) {
	by := raw
	if by == "" {
		by = ToolName
	}
	if msg := validate.ValidateIdentifier(by, "Tool name"); msg != "" {
		return "", &gigsettings.ValidationError{Msg: msg}
	}
	if by == "user" {
		return "", &gigsettings.ValidationError{Msg: `Tool name "user" is reserved for user-authored entries`}
	}
	return by, nil
}

func validateMCPServerName(name string) error {
	if !mcpServerNameRe.MatchString(name) {
		return &gigsettings.ValidationError{
			Msg: "MCP server name must be 1–64 characters matching [A-Za-z0-9._-] and must not start with a hyphen or period",
		}
	}
	return nil
}

func validateMCPCLIs(clis []string) error {
	for _, c := range clis {
		if msg := validate.ValidateIdentifier(c, "CLI name"); msg != "" {
			return &gigsettings.ValidationError{Msg: msg}
		}
	}
	return nil
}

func validateMCPURL(raw string) error {
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return &gigsettings.ValidationError{Msg: "MCP server URL cannot contain whitespace or control characters"}
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return &gigsettings.ValidationError{Msg: "MCP server URL must be a valid http:// or https:// URL"}
	}
	return nil
}

func validateMCPEnv(env map[string]string) ([]string, error) {
	if len(env) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !mcpEnvKeyRe.MatchString(k) {
			return nil, &gigsettings.ValidationError{
				Msg: fmt.Sprintf("MCP env key %q must match ^[A-Za-z_][A-Za-z0-9_]*$", k),
			}
		}
		v := env[k]
		if !mcpEnvRefRe.MatchString(v) && v != "0" && v != "1" && v != "true" && v != "false" {
			return nil, &gigsettings.ValidationError{
				Msg: fmt.Sprintf("MCP env %q value must be a $NAME reference or boolean toggle (0, 1, true, false) — literal secrets are not allowed", k),
			}
		}
	}
	return keys, nil
}

func execMCPWrite[T any](ctx context.Context, sub string, args []string, target *T) ([]string, error) {
	out, err := gigsettings.Exec(ctx, gigsettings.Call{Timeout: MCPWriteTimeout, Args: args})
	if err != nil {
		return decodeMCPEnvelopeError(err, sub, args, MCPWriteTimeout, target)
	}
	env, decodeErr := gigsettings.DecodeEnvelope(out.Stdout, args)
	if decodeErr != nil {
		return nil, decodeErr
	}
	return decodeMCPResultEnvelope(env, out.Stderr, sub, args, target)
}

func decodeMCPEnvelopeError[T any](err error, sub string, args []string, timeout interface{}, target *T) ([]string, error) {
	if errors.Is(err, gigsettings.ErrNotInstalled) {
		return nil, err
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
			return nil, &gigsettings.UsageError{Message: msg}
		}
		if env, derr := gigsettings.DecodeEnvelope(exitErr.Stdout, args); derr == nil {
			return decodeMCPResultEnvelope(env, exitErr.Stderr, sub, args, target)
		}
		return nil, &gigsettings.UnavailableError{Msg: exitErr.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, &gigsettings.UnavailableError{
			Msg: fmt.Sprintf("gig mcp %s timed out after %s", sub, timeout),
		}
	}
	return nil, &gigsettings.UnavailableError{Msg: err.Error()}
}

func decodeMCPResultEnvelope[T any](env gigsettings.Envelope, stderr []byte, sub string, args []string, target *T) ([]string, error) {
	if env.Error != nil {
		return nil, &gigsettings.RefusedError{
			Message: env.Error.Message,
			Field:   env.Error.Field,
		}
	}
	var ptr *T
	if err := gigsettings.DecodeResult(env, args, &ptr); err != nil {
		return nil, err
	}
	if ptr == nil {
		return nil, &gigsettings.UnavailableError{
			Msg: fmt.Sprintf("gig mcp %s: null result", sub),
		}
	}
	*target = *ptr
	return dedupeWarnings(env.Warnings, stderr), nil
}
