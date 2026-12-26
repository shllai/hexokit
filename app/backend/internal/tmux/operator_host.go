package tmux

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"hexokit/internal/validate"
)

const hostOperatorWindowName = "operator"

const hostOperatorPanesFormat = "#{window_id}" + listDelim + "#{" + RoleOption + "}" +
	listDelim + "#{pane_id}" + listDelim + "#{pane_index}"

// FindHostOperatorWindow returns the first window carrying strictly
// validate.RoleOperator (ignoring RoleOperatorRun and all other roles) and its
// lowest-index pane. Empty ids indicate a miss.
func FindHostOperatorWindow(ctx context.Context, server string) (windowID, paneID string, err error) {
	ctx, cancel := context.WithTimeout(ctx, TmuxTimeout)
	defer cancel()
	out, err := runHostOperatorTmux(ctx, server, "list-panes", "-a", "-F", hostOperatorPanesFormat)
	if err != nil {
		return "", "", err
	}
	raw := strings.Trim(string(out), "\n\r ")
	var lines []string
	if raw != "" {
		lines = strings.Split(raw, "\n")
	}
	if err := checkDelimited(lines); err != nil {
		return "", "", err
	}
	windowID, paneID = parseHostOperatorPanes(lines)
	return windowID, paneID, nil
}

func parseHostOperatorPanes(lines []string) (windowID, paneID string) {
	var lowestIndex int
	for _, line := range lines {
		fields := strings.Split(line, listDelim)
		if len(fields) != 4 || fields[1] != validate.RoleOperator.String() {
			continue
		}
		window, pane := fields[0], fields[2]
		if (windowID != "" && window != windowID) || !ValidWindowID(window) || !ValidPaneID(pane) {
			continue
		}
		index, err := strconv.Atoi(fields[3])
		if err != nil || index < 0 {
			continue
		}
		if windowID == "" || index < lowestIndex {
			windowID, paneID, lowestIndex = window, pane, index
		}
	}
	return windowID, paneID
}

const windowBirthFormat = "#{pid}" + listDelim + "#{session_name}" + listDelim + "#{window_id}" + listDelim + "#{pane_id}"
const hostOperatorRoleFormat = "#{==:#{" + RoleOption + "}," + string(validate.RoleOperator) + "}"

type hostOperatorLaunchWindow struct {
	id, session string
	index       int
	hasRole     bool
	serverPID   int
}

// LaunchHostOperatorWindow creates a detached, role-stamped Host Operator
// window in OperatorSessionName (_rk-operator). If supplied, requiredSession
// must still exist when tmux runs the creation batch.
func LaunchHostOperatorWindow(ctx context.Context, server, cwd, shellCmd, requiredSession string) (WindowBirth, error) {
	ctx, cancel := context.WithTimeout(ctx, TmuxTimeout)
	defer cancel()
	windows, err := listHostOperatorLaunchWindows(ctx, server)
	if err != nil {
		return WindowBirth{}, fmt.Errorf("inspect operator session: %w", err)
	}
	before := make(map[string]bool, len(windows))
	for _, window := range windows {
		before[window.id] = true
	}

	var args []string
	if requiredSession != "" {
		args = []string{"has-session", "-t", "=" + requiredSession, ";"}
	}
	args = append(args, buildHostOperatorWindowArgs(hostOperatorBirthTarget(windows), cwd, shellCmd)...)
	out, runErr := runHostOperatorTmux(ctx, server, args...)
	birth, serverPID, birthErr := parseHostOperatorBirth(string(out))
	err = errors.Join(runErr, birthErr)
	if err == nil {
		err = verifyHostOperatorBirth(ctx, server, birth.WindowID, serverPID)
	}
	if err == nil {
		return birth, nil
	}

	// Before a receipt arrives, the pre-launch snapshot is the only evidence
	// of which server owns the windows that rollback may change.
	if serverPID == 0 && len(windows) != 0 {
		serverPID = windows[0].serverPID
	}
	cleanupErr := cleanupHostOperatorWindow(ctx, server, birth.WindowID, serverPID, before)
	return WindowBirth{}, fmt.Errorf("create operator window: %w", errors.Join(err, cleanupErr))
}

var hostOperatorLaunchWindowsFormat = strings.Join([]string{
	"#{pid}", "#{window_id}", "#{window_index}", hostOperatorRoleFormat, "#{session_name}",
}, listDelim)

func listHostOperatorLaunchWindows(ctx context.Context, server string) ([]hostOperatorLaunchWindow, error) {
	out, err := runHostOperatorTmux(ctx, server, "list-windows", "-a", "-F", hostOperatorLaunchWindowsFormat)
	if err != nil {
		return nil, err
	}
	var windows []hostOperatorLaunchWindow
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, listDelim, 5)
		if len(fields) != 5 || !ValidWindowID(fields[1]) {
			return nil, fmt.Errorf("invalid tmux window row %q", line)
		}
		serverPID, err := strconv.Atoi(fields[0])
		if err != nil || serverPID <= 0 {
			return nil, fmt.Errorf("invalid tmux server pid %q", fields[0])
		}
		index, err := strconv.Atoi(fields[2])
		if err != nil || index < 0 {
			return nil, fmt.Errorf("invalid tmux window index %q", fields[2])
		}
		windows = append(windows, hostOperatorLaunchWindow{
			serverPID: serverPID, id: fields[1], index: index, hasRole: fields[3] == "1", session: fields[4],
		})
	}
	return windows, nil
}

// The socket-directory lock serializes allocation of a window index.
func hostOperatorBirthTarget(windows []hostOperatorLaunchWindow) string {
	occupied := make(map[int]bool)
	for _, window := range windows {
		if window.session == OperatorSessionName {
			occupied[window.index] = true
		}
	}
	if len(occupied) == 0 {
		return ""
	}
	index := 0
	for occupied[index] {
		index++
	}
	return exactWindowInSession(OperatorSessionName, strconv.Itoa(index))
}

func buildHostOperatorWindowArgs(target, cwd, shellCmd string) []string {
	args := []string{"new-window", "-d", "-P", "-F", windowBirthFormat, "-t", target}
	if target == "" {
		args = []string{"new-session", "-d", "-P", "-F", windowBirthFormat, "-s", OperatorSessionName}
		target = ExactSessionTarget(OperatorSessionName)
	}
	args = append(args, "-n", hostOperatorWindowName, "-c", cwd)
	if shellCmd != "" {
		args = append(args, shellCmd)
	}
	return appendOptionOps(args, target, []WindowOptionOp{RoleOp(validate.RoleOperator)})
}

func parseHostOperatorBirth(out string) (WindowBirth, int, error) {
	for _, line := range strings.Split(out, "\n") {
		pidText, row, _ := strings.Cut(line, listDelim)
		serverPID, pidErr := strconv.Atoi(pidText)
		birth, err := parseWindowBirth(row)
		if err == nil && birth.Session == OperatorSessionName &&
			ValidWindowID(birth.WindowID) && ValidPaneID(birth.PaneID) && pidErr == nil && serverPID > 0 {
			return birth, serverPID, nil
		}
	}
	return WindowBirth{}, 0, fmt.Errorf("tmux creation returned no valid window receipt")
}

func verifyHostOperatorBirth(ctx context.Context, server, windowID string, serverPID int) error {
	format := "#{pid}" + listDelim + "#{window_id}" + listDelim + "#{session_name}" + listDelim + hostOperatorRoleFormat
	// A grouped or linked window has the same ID in each session.
	target := exactWindowInSession(OperatorSessionName, windowID)
	out, err := runHostOperatorTmux(ctx, server, "display-message", "-p", "-t", target, format)
	if err != nil {
		return fmt.Errorf("verify operator window %s in %s: %w", windowID, OperatorSessionName, err)
	}
	fields := strings.Split(strings.TrimSpace(string(out)), listDelim)
	if len(fields) != 4 || fields[1] != windowID || fields[2] != OperatorSessionName {
		return fmt.Errorf("tmux did not return operator window %s in %s", windowID, OperatorSessionName)
	}
	if fields[0] != strconv.Itoa(serverPID) {
		return fmt.Errorf("tmux server changed before verification of operator window %s", windowID)
	}
	if fields[3] != "1" {
		return fmt.Errorf("operator role missing from window %s", windowID)
	}
	return nil
}

func cleanupHostOperatorWindow(ctx context.Context, server, windowID string, serverPID int, before map[string]bool) error {
	if serverPID <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), TmuxTimeout)
	defer cancel()
	windows, listErr := listHostOperatorLaunchWindows(ctx, server)
	var cleanupErr error
	matchPID := fmt.Sprintf("#{==:#{pid},%d}", serverPID)
	for _, args := range hostOperatorCleanupActions(windows, windowID, before) {
		// tmux evaluates the PID and executes the command in one request.
		// The inner argv contains only validated IDs and fixed option names.
		if _, err := runHostOperatorTmux(ctx, server, "if-shell", "-F", matchPID, strings.Join(args, " ")); err != nil && !IsServerGone(err) {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	if listErr != nil && !IsServerGone(listErr) {
		cleanupErr = errors.Join(cleanupErr, listErr)
	}
	if cleanupErr != nil {
		return fmt.Errorf("clean up operator launch: %w", cleanupErr)
	}
	return nil
}

func hostOperatorCleanupActions(windows []hostOperatorLaunchWindow, receiptID string, before map[string]bool) [][]string {
	var actions [][]string
	handled := make(map[string]bool)
	if receiptID != "" && !before[receiptID] {
		actions = append(actions, []string{"kill-window", "-t", receiptID})
		handled[receiptID] = true
	}
	for _, window := range windows {
		if !window.hasRole || handled[window.id] {
			continue
		}
		handled[window.id] = true
		// A role-carrying window absent from the snapshot is the best
		// ownership evidence when the client never received a birth ID.
		if receiptID == "" && !before[window.id] {
			actions = append(actions, []string{"kill-window", "-t", window.id})
		} else {
			actions = append(actions, appendOptionOps(nil, window.id, []WindowOptionOp{RoleOp(validate.RoleNone)}))
		}
	}
	return actions
}

// Retain stdout on failure. Tmux writes the birth receipt before running hooks
// and later commands in the batch.
func runHostOperatorTmux(ctx context.Context, server string, args ...string) ([]byte, error) {
	prefix := append([]string{"-N"}, serverArgs(server)...)
	return runOutput(ctx, append(prefix, args...), RunOpts{})
}
