package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hexokit/internal/gridstore"
	"hexokit/internal/hexomux"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"

	"github.com/spf13/cobra"
)

// gigContextTimeout bounds the one tmux query: gig skips a context hook that
// answers in more than 300 ms, so this leaves room for process start.
const gigContextTimeout = 200 * time.Millisecond

// gigContextDrainLimit caps how much of gig's {"role","cwd"} stdin payload is
// swallowed — it is never needed, only drained so gig's write never blocks.
const gigContextDrainLimit = 64 << 10

// gigContextNone is the stored reserved pick meaning "gig's built-in default".
const gigContextNone = "none"

// gigContextAnswer is the single JSON line gig's context hook contract expects.
type gigContextAnswer struct {
	Preset  string `json:"preset,omitempty"`
	Builtin bool   `json:"builtin,omitempty"`
	Source  string `json:"source"`
}

// gigContextCmd is the context hook `rk agent setup` registers with gig. gig
// runs it with the caller's environment and working directory on every lookup
// without --preset; inside a hexokit pane it answers with the tab's preset,
// else the group's, else the workspace's, so any `gig` call there — from an
// agent, a fab worker or a hand-typed command — follows the scope the pane
// belongs to. Outside tmux, with nothing set, or on any error it prints nothing
// and exits 0, which gig reads as "nothing to say". It queries tmux directly
// and never the daemon.
func newGigContextCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "gig-context",
		Hidden: true,
		Short:  "gig context hook: print the agent preset for this tmux pane",
		Args:   cobra.NoArgs,
		RunE:   runGigContext,
	}
}

// Test seams for Grid gig-context resolution.
var (
	gigCtxHexomuxEnvFn = func() (termID, sock string) {
		return strings.TrimSpace(os.Getenv("HEXOMUX_TERMINAL_ID")), strings.TrimSpace(os.Getenv("HEXOMUX_SOCKET"))
	}
	gigCtxGridStoreFn = gridstore.OpenDefaultStore
)

func runGigContext(cmd *cobra.Command, _ []string) error {
	go func() { _, _ = io.Copy(io.Discard, io.LimitReader(cmd.InOrStdin(), gigContextDrainLimit)) }()

	pane, socket := os.Getenv("TMUX_PANE"), tmux.OriginalTMUX
	if pane == "" {
		if termStr, hsock := gigCtxHexomuxEnvFn(); termStr != "" && hsock != "" {
			answer, ok := resolveGridGigContext(termStr, hsock)
			if !ok {
				return nil
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(answer)
		}
		return nil
	}
	if socket == "" {
		return nil
	}
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, gigContextTimeout)
	defer cancel()
	facts, err := tmux.ReadPanePresetFacts(ctx, tmuxSocketArgs(socket), pane)
	if err != nil {
		slog.Debug("gig-context: tmux query failed", "err", err)
		return nil
	}
	answer, ok := pickGigContextAnswer(facts, cliServerLabel(socket))
	if !ok {
		return nil
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(answer)
}

// pickGigContextAnswer applies the scope precedence — tab, then group, then
// workspace — taking the first value that passes the identifier allowlist. A
// stored `none` answers gig's built-in default preset.
func pickGigContextAnswer(f tmux.PanePresetFacts, serverLabel string) (gigContextAnswer, bool) {
	for _, c := range []struct{ value, source string }{
		{f.Tab, "tab " + f.WindowName},
		{f.Group, "group " + f.SessionName},
		{f.Workspace, "workspace " + serverLabel},
	} {
		if c.value == "" {
			continue
		}
		if msg := validate.ValidateAgentPresetName(c.value); msg != "" {
			slog.Debug("gig-context: ignoring invalid preset", "source", c.source, "reason", msg)
			continue
		}
		if c.value == gigContextNone {
			return gigContextAnswer{Builtin: true, Source: c.source}, true
		}
		return gigContextAnswer{Preset: c.value, Source: c.source}, true
	}
	return gigContextAnswer{}, false
}

func resolveGridGigContext(termStr, sock string) (gigContextAnswer, bool) {
	muxID := filepath.Base(filepath.Dir(sock))
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return gigContextAnswer{}, false
	}
	termID, err := strconv.ParseUint(termStr, 10, 64)
	if err != nil || termID == 0 {
		return gigContextAnswer{}, false
	}
	store, err := gigCtxGridStoreFn()
	if err != nil {
		return gigContextAnswer{}, false
	}
	wsDoc, tabPtr, _, found, err := store.ResolveTerminalOwner(muxID, termID)
	if err != nil || !found {
		return gigContextAnswer{}, false
	}
	tabPreset, tabTitle := "", ""
	if tabPtr != nil {
		tabPreset = tabPtr.AgentPreset
		tabTitle = tabPtr.Title
	}
	val, src := gridstore.ResolveGridPreset(tabPreset, wsDoc.AgentPreset, tabTitle, wsDoc.Slug)
	if val == "" {
		return gigContextAnswer{}, false
	}
	if val == gigContextNone {
		return gigContextAnswer{Builtin: true, Source: src}, true
	}
	return gigContextAnswer{Preset: val, Source: src}, true
}
