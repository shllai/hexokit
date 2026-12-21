package gigfacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"hexokit/internal/gigsettings"
)

// Lifecycle events are gig's second caller-facing surface: `gig events
// install|rm|status` places a tool's own command into each agent CLI's config.
// HexoKit installs `hexokit`'s hook line through these calls and reads the
// status; the argv is built here so no other package builds a gig argv.

// ToolName is the name hexokit registers its event subscription under. In
// legacy direct mode gig marks entries `gig-events:<ToolName>` and records the
// argv in events.d/<ToolName>.yaml; in relay mode gig owns `gig-events:gig`
// and records hexokit in subscribers.d/<ToolName>.yaml.
const ToolName = "hexokit"

// RelayToolName is the tool name gig uses for its own shared relay hook entries.
const RelayToolName = "gig"

// EventsTimeout bounds install and rm, which rewrite up to seven config files.
// It is deliberately longer than the ordinary settings timeout.
const EventsTimeout = 30 * time.Second

// EventAction is one CLI's install or rm outcome. The set is closed; a new
// value gig reports is treated as neither success nor failure by callers that
// switch on it.
type EventAction string

const (
	EventWritten    EventAction = "written"
	EventUnchanged  EventAction = "unchanged"
	EventWouldWrite EventAction = "would-write"
	EventSkipped    EventAction = "skipped"
	EventFailed     EventAction = "failed"
	EventRemoved    EventAction = "removed"
	EventAbsent     EventAction = "absent"
	EventWouldRm    EventAction = "would-remove"
)

// Failed reports whether the row is a per-CLI failure.
func (a EventAction) Failed() bool { return a == EventFailed }

// NothingToDo reports whether the row means the CLI needs no change: install
// reported it already current or skipped (a CLI that is not installed has no
// config to write), or rm reported nothing of the tool's present.
func (a EventAction) NothingToDo() bool {
	return a == EventUnchanged || a == EventAbsent || a == EventSkipped
}

// Approved reports whether the preview row is one setup may ask gig to write:
// the dry run says it would write it, or it is already current (a restricted
// real run then repairs the events.d registration). A skipped or failed CLI is
// never approved, so a real call never rediscovers it.
func (a EventAction) Approved() bool {
	return a == EventWouldWrite || a == EventWritten || a == EventUnchanged
}

// EventEntry is one entry gig would write for a CLI: the moment, the native
// event and matcher, and the full installed command.
type EventEntry struct {
	Moment  string `json:"moment"`
	Event   string `json:"event"`
	Matcher string `json:"matcher,omitempty"`
	Command string `json:"command,omitempty"`
}

// EventCLIAction is one CLI's row of an install or rm reply.
type EventCLIAction struct {
	CLI     string       `json:"cli"`
	Path    string       `json:"path,omitempty"`
	Action  EventAction  `json:"action"`
	Entries []EventEntry `json:"entries,omitempty"`
	Removed int          `json:"removed,omitempty"`
	Note    string       `json:"note,omitempty"`
	Reason  string       `json:"reason,omitempty"`
	Error   string       `json:"error,omitempty"`
}

// EventsResult is the `gig hooks|events install|rm --json` result.
type EventsResult struct {
	By      string   `json:"by"`
	Argv    []string `json:"argv"`
	DryRun  bool     `json:"dry_run"`
	Record  string   `json:"record"`
	Adopted []string `json:"adopted,omitempty"`
	// RecordErr is gig's top-level failure to write or remove the events.d
	// registration: every CLI row can succeed while the run still fails (gig
	// exits 1). RecordRemoved reports an rm that deleted the record.
	RecordErr     string           `json:"record_error,omitempty"`
	RecordRemoved bool             `json:"record_removed,omitempty"`
	CLIs          []EventCLIAction `json:"clis"`
}

// RegistrationErr reports the registration failure. The rows in the returned
// result are still populated for reporting.
func (r EventsResult) RegistrationErr() error {
	if r.RecordErr == "" {
		return nil
	}
	return fmt.Errorf("gig could not update its registration in %s: %s", r.Record, r.RecordErr)
}

// EventsStatusRow is one `(cli, tool)` row of `gig hooks|events status --json`.
// A nil Runnable means there is no events.d record to check.
type EventsStatusRow struct {
	CLI      string `json:"cli"`
	Tool     string `json:"tool"`
	Path     string `json:"path,omitempty"`
	Present  bool   `json:"present"`
	Current  bool   `json:"current"`
	Runnable *bool  `json:"runnable"`
	Detail   string `json:"detail"`
}

// SubscriberStatusRow is one registered relay subscriber row of
// `gig hooks status --json`.
type SubscriberStatusRow struct {
	Tool     string   `json:"tool"`
	Argv     []string `json:"argv"`
	Moments  []string `json:"moments"`
	CLIs     []string `json:"clis"`
	Runnable bool     `json:"runnable"`
	Detail   string   `json:"detail"`
}

// HooksStatusResult is the schema-1 result of `gig hooks status --json`.
type HooksStatusResult struct {
	CLIs        []EventsStatusRow     `json:"clis"`
	Subscribers []SubscriberStatusRow `json:"subscribers"`
}

// HooksSubscribeResult is the schema-1 result of `gig hooks subscribe --json`.
type HooksSubscribeResult struct {
	By             string   `json:"by"`
	Path           string   `json:"path"`
	Argv           []string `json:"argv"`
	Moments        []string `json:"moments"`
	CLIs           []string `json:"clis"`
	HooksInstalled bool     `json:"hooks_installed"`
}

// HooksUnsubscribeResult is the schema-1 result of `gig hooks unsubscribe --json`.
type HooksUnsubscribeResult struct {
	By      string `json:"by"`
	Path    string `json:"path"`
	Removed bool   `json:"removed"`
}

// RelayHookArgv is the subscriber command registered with `gig hooks subscribe`
// so gig fans out normalized schema-1 events on stdin.
func RelayHookArgv(rk string) []string {
	return []string{rk, "agent", "hook", "--gig-event"}
}

// HookArgv is the command gig installs, with gig's placeholders left verbatim.
// gig substitutes them per CLI and moment at install time; the `--flag={…}`
// form keeps an empty value attached to its flag instead of leaving a dangling
// positional.
func HookArgv(rk string) []string {
	return []string{
		rk,
		"agent", "hook",
		"--agent", "{cli}",
		"--chat-field={chat_field}",
		"--mid-turn-sources={mid_turn_sources}",
		"--idle-field={idle_field}",
		"--hook-format=" + HookFormat,
		"{moment}",
	}
}

// HookFormat versions the installed hook line itself — never the xk release.
// It changes only when the line's argv changes, so an ordinary upgrade leaves
// every installed entry exactly as it was: re-running setup finds them
// unchanged and writes nothing (no Codex /hooks re-trust, no restarts). It is
// also a stable grep handle for the line.
const HookFormat = "1"

// EventsInstall asks gig to install hexokit's hook line into every installed
// CLI, or only the named ones (a CLI whose config file must not be touched is
// simply left out of clis). A dry run writes neither configs nor the record.
func EventsInstall(ctx context.Context, rk string, dryRun bool, clis []string) (EventsResult, error) {
	args := []string{"events", "install", "--by", ToolName}
	for _, cli := range clis {
		args = append(args, "--cli", cli)
	}
	args = append(args, "--json")
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(append(args, "--"), HookArgv(rk)...)
	return readEventsResult(ctx, args)
}

// EventsRemove asks gig to remove only hexokit's entries, from every CLI or
// only the named ones. With CLIs named, gig keeps its events.d registration.
func EventsRemove(ctx context.Context, dryRun bool, clis []string) (EventsResult, error) {
	args := []string{"events", "rm", "--by", ToolName}
	for _, cli := range clis {
		args = append(args, "--cli", cli)
	}
	args = append(args, "--json")
	if dryRun {
		args = append(args, "--dry-run")
	}
	return readEventsResult(ctx, args)
}

// HooksInstallRelay installs gig's shared relay hooks into every installed
// event-capable CLI (or only the named ones), optionally adopting and removing
// legacy `gig-events:<tool>` entries atomically.
func HooksInstallRelay(ctx context.Context, adoptTools []string, dryRun bool, clis []string) (EventsResult, error) {
	args := []string{"hooks", "install"}
	for _, tool := range adoptTools {
		if tool != "" {
			args = append(args, "--adopt", tool)
		}
	}
	for _, cli := range clis {
		args = append(args, "--cli", cli)
	}
	args = append(args, "--json")
	if dryRun {
		args = append(args, "--dry-run")
	}
	return readEventsResult(ctx, args)
}

// HooksSubscribe registers a subscriber under gig's subscribers.d/<tool>.yaml to
// receive normalized schema-1 events on stdin without modifying agent configs.
func HooksSubscribe(ctx context.Context, tool string, argv []string) (HooksSubscribeResult, error) {
	args := []string{"hooks", "subscribe", "--by", tool, "--json", "--"}
	args = append(args, argv...)
	env, err := readEventsEnvelope(ctx, EventsTimeout, args)
	if err != nil {
		return HooksSubscribeResult{}, err
	}
	var res *HooksSubscribeResult
	if err := gigsettings.DecodeResult(env, args, &res); err != nil {
		return HooksSubscribeResult{}, err
	}
	if res == nil {
		return HooksSubscribeResult{}, &gigsettings.UnavailableError{Msg: "gig hooks subscribe --json: null result"}
	}
	return *res, nil
}

// HooksUnsubscribe removes a subscriber registration from gig's
// subscribers.d/<tool>.yaml without modifying agent configs.
func HooksUnsubscribe(ctx context.Context, tool string) (HooksUnsubscribeResult, error) {
	args := []string{"hooks", "unsubscribe", "--by", tool, "--json"}
	env, err := readEventsEnvelope(ctx, EventsTimeout, args)
	if err != nil {
		return HooksUnsubscribeResult{}, err
	}
	var res *HooksUnsubscribeResult
	if err := gigsettings.DecodeResult(env, args, &res); err != nil {
		return HooksUnsubscribeResult{}, err
	}
	if res == nil {
		return HooksUnsubscribeResult{}, &gigsettings.UnavailableError{Msg: "gig hooks unsubscribe --json: null result"}
	}
	return *res, nil
}

// HooksStatus reads gig's relay hook status and registered subscribers via
// `gig hooks status --json`. It decodes v0.7's `{"clis": [...], "subscribers": [...]}`
// object shape first and falls back to v0.6's bare `[]EventsStatusRow` array so
// mixed-version environments degrade gracefully. gig exits 1 when a row is
// stale or dangling while still printing the rows, so a non-zero exit is data.
func HooksStatus(ctx context.Context) (HooksStatusResult, error) {
	args := []string{"hooks", "status", "--json"}
	env, err := readEventsEnvelope(ctx, gigsettings.Timeout, args)
	if err != nil {
		return HooksStatusResult{}, err
	}
	trimmed := bytes.TrimSpace(env.Result)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return HooksStatusResult{}, &gigsettings.UnavailableError{Msg: "gig hooks status --json: null result"}
	}
	if trimmed[0] == '[' {
		var rows *[]EventsStatusRow
		if err := gigsettings.DecodeResult(env, args, &rows); err != nil {
			return HooksStatusResult{}, err
		}
		if rows == nil {
			return HooksStatusResult{}, &gigsettings.UnavailableError{Msg: "gig hooks status --json: null result"}
		}
		return HooksStatusResult{CLIs: *rows}, nil
	}
	var res *HooksStatusResult
	if err := gigsettings.DecodeResult(env, args, &res); err != nil {
		return HooksStatusResult{}, err
	}
	if res == nil {
		return HooksStatusResult{}, &gigsettings.UnavailableError{Msg: "gig hooks status --json: null result"}
	}
	return *res, nil
}

// EventsStatus reads the CLI status rows from HooksStatus.
func EventsStatus(ctx context.Context) ([]EventsStatusRow, error) {
	res, err := HooksStatus(ctx)
	if err != nil {
		return nil, err
	}
	return res.CLIs, nil
}

func readEventsResult(ctx context.Context, args []string) (EventsResult, error) {
	env, err := readEventsEnvelope(ctx, EventsTimeout, args)
	if err != nil {
		return EventsResult{}, err
	}
	var res *EventsResult
	if err := gigsettings.DecodeResult(env, args, &res); err != nil {
		return EventsResult{}, err
	}
	if res == nil {
		return EventsResult{}, &gigsettings.UnavailableError{Msg: "gig " + args[0] + " " + args[1] + ": null result"}
	}
	// A registration failure fails the call even when every CLI row succeeded;
	// the decoded rows travel with the error so callers can still report them.
	return *res, res.RegistrationErr()
}

// errGigRequired wraps gigsettings.ErrNotInstalled with the install hint, so
// a direct client caller learns how to fix it while errors.Is keeps working.
var errGigRequired = fmt.Errorf("%w — install it with shll install gig (https://shll.ai/install)", gigsettings.ErrNotInstalled)

// readEventsEnvelope runs one events command through the shared runner. A
// non-zero exit carrying a valid schema-1 envelope is data — status and
// install both exit 1 while printing a usable result — while an error envelope
// is gig's refusal. Any other failure is the runner's error unchanged, except
// a missing gig which carries the install hint.
func readEventsEnvelope(ctx context.Context, timeout time.Duration, args []string) (gigsettings.Envelope, error) {
	out, err := gigsettings.Exec(ctx, gigsettings.Call{Timeout: timeout, Args: args})
	if err != nil {
		if errors.Is(err, gigsettings.ErrNotInstalled) {
			return gigsettings.Envelope{}, errGigRequired
		}
		var exitErr *gigsettings.ExitError
		if !errors.As(err, &exitErr) {
			return gigsettings.Envelope{}, err
		}
		env, decodeErr := gigsettings.DecodeEnvelope(exitErr.Stdout, args)
		if decodeErr != nil {
			return gigsettings.Envelope{}, err
		}
		if env.Error != nil {
			return gigsettings.Envelope{}, &gigsettings.RefusedError{Message: env.Error.Message, Field: env.Error.Field}
		}
		return env, nil
	}
	env, decodeErr := gigsettings.DecodeEnvelope(out.Stdout, args)
	if decodeErr != nil {
		return gigsettings.Envelope{}, decodeErr
	}
	if env.Error != nil {
		return gigsettings.Envelope{}, &gigsettings.RefusedError{Message: env.Error.Message, Field: env.Error.Field}
	}
	return env, nil
}
