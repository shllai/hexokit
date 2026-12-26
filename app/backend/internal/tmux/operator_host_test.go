package tmux

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hexokit/internal/validate"
)

func TestParseHostOperatorPanes(t *testing.T) {
	row := func(window, role, pane, index string) string {
		return strings.Join([]string{window, role, pane, index}, listDelim)
	}
	role := validate.RoleOperator.String()
	runRole := validate.RoleOperatorRun.String()
	plain := row("@0", "", "%0", "0")
	tests := []struct {
		name         string
		lines        []string
		window, pane string
	}{
		{"empty", nil, "", ""},
		{"no role carrier", []string{plain, row("@1", runRole, "%1", "0"), row("@2", "conductor", "%2", "0")}, "", ""},
		{"malformed rows", []string{role, row("@1", role, "%1", "x"), row("bad", role, "%2", "0")}, "", ""},
		{
			"ignores operator-run and returns first operator carrier with lowest-index pane",
			[]string{plain, row("@2", runRole, "%3", "0"), row("@4", role, "%6", "9"), row("@5", role, "%7", "0"), row("@4", role, "%8", "2")},
			"@4", "%8",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			window, pane := parseHostOperatorPanes(tt.lines)
			if window != tt.window || pane != tt.pane {
				t.Errorf("got window %q, pane %q, want %q, %q", window, pane, tt.window, tt.pane)
			}
		})
	}
}

func TestBuildHostOperatorWindowArgs(t *testing.T) {
	format := strings.Join([]string{"#{pid}", "#{session_name}", "#{window_id}", "#{pane_id}"}, listDelim)
	const shell = "agent; exec sh"
	for _, tc := range []struct {
		name, target, stampTarget string
		start                     []string
	}{
		{"new session", "", "=_rk-operator:", []string{"new-session", "-d", "-P", "-F", format, "-s", "_rk-operator"}},
		{"existing session", "=_rk-operator:8", "=_rk-operator:8", []string{"new-window", "-d", "-P", "-F", format, "-t", "=_rk-operator:8"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildHostOperatorWindowArgs(tc.target, "/a b", shell)
			want := append(tc.start, "-n", "operator", "-c", "/a b", shell,
				";", "set-option", "-w", "-t", tc.stampTarget, RoleOption, validate.RoleOperator.String())
			if !slices.Equal(got, want) {
				t.Errorf("argv = %q, want %q", got, want)
			}
		})
	}
}

func TestLaunchHostOperatorWindow(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx := context.Background()
	// A same-named tab without the role must never satisfy the singleton probe.
	if _, err := CreateWindowWithOptionsID("boot", hostOperatorWindowName, t.TempDir(), server, nil); err != nil {
		t.Fatal(err)
	}
	if window, pane, err := FindHostOperatorWindow(ctx, server); err != nil || window != "" || pane != "" {
		t.Fatalf("find before launch = (%q, %q, %v), want a miss", window, pane, err)
	}

	birth, err := LaunchHostOperatorWindow(ctx, server, t.TempDir(), "sleep 30", "boot")
	if err != nil {
		t.Fatal(err)
	}
	if birth.Session != OperatorSessionName || !ValidWindowID(birth.WindowID) || !ValidPaneID(birth.PaneID) {
		t.Fatalf("unexpected window birth: %+v", birth)
	}
	windows, err := ListWindows(ctx, OperatorSessionName, server)
	if err != nil || len(windows) != 1 {
		t.Fatalf("operator session windows = %+v, err %v, want one window", windows, err)
	}
	w := windows[0]
	if w.WindowID != birth.WindowID || w.Name != hostOperatorWindowName || w.Role != validate.RoleOperator {
		t.Fatalf("unexpected operator window: %+v", w)
	}
	if window, pane, err := FindHostOperatorWindow(ctx, server); err != nil || window != birth.WindowID || pane != birth.PaneID {
		t.Errorf("find after launch = (%q, %q, %v), want %+v", window, pane, err, birth)
	}
}

func TestLaunchHostOperatorWindowCoexistsWithOperatorRun(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx := context.Background()
	dir := t.TempDir()

	// Seed an active operator-run triage window in _rk-operator and ensure it
	// occupies index 0 (LaunchHostOperatorRunWindow initially appends after the
	// session's placeholder before killing the placeholder, leaving it at 1).
	runBirth, err := LaunchHostOperatorRunWindow(ctx, server, "work", "run-work-ab12", dir, "sleep 30", "r123456")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runHostOperatorTmux(ctx, server, "move-window", "-s", runBirth.WindowID, "-t", exactWindowInSession(OperatorSessionName, "0")); err != nil {
		t.Fatal(err)
	}
	// FindHostOperatorWindow must ignore RoleOperatorRun.
	if window, pane, err := FindHostOperatorWindow(ctx, server); err != nil || window != "" || pane != "" {
		t.Fatalf("find with only operator-run = (%q, %q, %v), want a miss", window, pane, err)
	}

	birth, err := LaunchHostOperatorWindow(ctx, server, dir, "sleep 30", "boot")
	if err != nil {
		t.Fatal(err)
	}
	if birth.WindowID == runBirth.WindowID {
		t.Fatalf("operator launch collided with operator-run window %s", runBirth.WindowID)
	}

	windows, err := listHostOperatorLaunchWindows(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	var foundRun, foundOp bool
	for _, w := range windows {
		if w.id == runBirth.WindowID && w.session == OperatorSessionName && w.index == 0 && !w.hasRole {
			foundRun = true
		}
		if w.id == birth.WindowID && w.session == OperatorSessionName && w.index == 1 && w.hasRole {
			foundOp = true
		}
	}
	if !foundRun || !foundOp {
		t.Fatalf("expected operator-run at index 0 and operator at index 1 in %s, got %+v", OperatorSessionName, windows)
	}

	if window, pane, err := FindHostOperatorWindow(ctx, server); err != nil || window != birth.WindowID || pane != birth.PaneID {
		t.Errorf("find after launch = (%q, %q, %v), want %+v", window, pane, err, birth)
	}
}

func TestLaunchHostOperatorWindowAfterRoleClear(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx := context.Background()
	dir := t.TempDir()
	first, err := LaunchHostOperatorWindow(ctx, server, dir, "sleep 30", "boot")
	if err != nil {
		t.Fatal(err)
	}
	if err := SetWindowOptions(ctx, first.WindowID, server, []WindowOptionOp{RoleOp(validate.RoleNone)}); err != nil {
		t.Fatal(err)
	}
	second, err := LaunchHostOperatorWindow(ctx, server, dir, "sleep 30", "boot")
	if err != nil {
		t.Fatal(err)
	}
	if second.WindowID == first.WindowID {
		t.Fatalf("relaunch returned the cleared window %s", first.WindowID)
	}
	if window, pane, err := FindHostOperatorWindow(ctx, server); err != nil || window != second.WindowID || pane != second.PaneID {
		t.Errorf("find after relaunch = (%q, %q, %v), want %+v", window, pane, err, second)
	}
	windows, err := ListWindows(ctx, OperatorSessionName, server)
	if err != nil || len(windows) != 2 {
		t.Fatalf("operator session windows = %+v, err %v, want original and replacement windows", windows, err)
	}
	for _, window := range windows {
		if window.Name != hostOperatorWindowName {
			t.Errorf("window %s has name %q", window.WindowID, window.Name)
		}
	}
}

func TestLaunchHostOperatorWindowInSessionGroup(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx, cancel := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancel()
	const peer = "00-peer"
	if _, err := runHostOperatorTmux(ctx, server,
		"new-session", "-d", "-s", OperatorSessionName, "-n", "notes", ";",
		"new-session", "-d", "-s", peer, "-t", OperatorSessionName,
	); err != nil {
		t.Fatal(err)
	}
	birth, err := LaunchHostOperatorWindow(ctx, server, t.TempDir(), "sleep 30", "boot")
	if err != nil {
		t.Fatal(err)
	}
	if birth.Session != OperatorSessionName {
		t.Fatalf("birth session = %q, want %q", birth.Session, OperatorSessionName)
	}
	for _, session := range []string{OperatorSessionName, peer} {
		windows, err := ListWindows(ctx, session, server)
		if err != nil || len(windows) != 2 {
			t.Fatalf("windows in %q = %+v, error %v, want notes and operator", session, windows, err)
		}
		notes := slices.ContainsFunc(windows, func(w WindowInfo) bool {
			return w.Name == "notes" && w.Role == validate.RoleNone
		})
		op := slices.ContainsFunc(windows, func(w WindowInfo) bool {
			return w.WindowID == birth.WindowID && w.Role == validate.RoleOperator
		})
		if !notes || !op {
			t.Errorf("windows in %q = %+v, want unmarked notes and role-stamped %s", session, windows, birth.WindowID)
		}
	}
}

func TestLaunchHostOperatorWindowMissingServer(t *testing.T) {
	server := testSocketName("operator-host-absent")
	ctx := t.Context()
	if birth, err := LaunchHostOperatorWindow(ctx, server, t.TempDir(), "sleep 30", ""); err == nil {
		t.Fatalf("launched on a missing server: %+v", birth)
	}
	if _, err := os.Lstat(filepath.Join(SocketDir(), server)); !os.IsNotExist(err) {
		t.Fatalf("socket exists after failed launch: %v", err)
	}
}

func TestHostOperatorCleanupActions(t *testing.T) {
	before := map[string]bool{"@1": true, "@2": true}
	windows := []hostOperatorLaunchWindow{
		{id: "@1"},
		{id: "@2", hasRole: true, session: OperatorSessionName},
		{id: "@2", hasRole: true, session: "00-peer"},
		{id: "@3", hasRole: true},
		{id: "@3", hasRole: true}, // linked into another session
		{id: "@4"},
	}
	clearOld := []string{"set-option", "-w", "-u", "-t", "@2", RoleOption}
	tests := []struct {
		receipt string
		want    [][]string
	}{
		{"", [][]string{clearOld, {"kill-window", "-t", "@3"}}},
		{"@4", [][]string{{"kill-window", "-t", "@4"}, clearOld, {"set-option", "-w", "-u", "-t", "@3", RoleOption}}},
		{"@2", [][]string{clearOld, {"set-option", "-w", "-u", "-t", "@3", RoleOption}}},
	}
	for _, tc := range tests {
		if got := hostOperatorCleanupActions(windows, tc.receipt, before); !slices.EqualFunc(got, tc.want, slices.Equal[[]string]) {
			t.Errorf("cleanup with receipt %q = %q, want %q", tc.receipt, got, tc.want)
		}
	}
}

func TestLaunchHostOperatorWindowTimeoutBeforeBirthPreservesNotesAndRuns(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx, cancel := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancel()
	dir := t.TempDir()
	runBirth, err := LaunchHostOperatorRunWindow(ctx, server, "work", "run-work-ab12", dir, "sleep 30", "r123456")
	if err != nil {
		t.Fatal(err)
	}
	realTmux := Binary()
	if realTmux == "tmux" {
		if _, err := exec.LookPath("tmux"); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	shim := "#!/bin/sh\nif [ \"$4\" = has-session ]; then exec sleep 5; fi\nexec \"$RK_TEST_OP_TMUX\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RK_TEST_OP_TMUX", realTmux)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	launchCtx, cancelLaunch := context.WithTimeout(t.Context(), time.Second)
	defer cancelLaunch()
	if _, err := LaunchHostOperatorWindow(launchCtx, server, dir, "sleep 30", "boot"); err == nil || launchCtx.Err() == nil {
		t.Fatalf("launch error = %v, context error = %v, want a timeout", err, launchCtx.Err())
	}
	windows, err := ListWindows(t.Context(), OperatorSessionName, server)
	if err != nil || len(windows) != 1 || windows[0].WindowID != runBirth.WindowID || windows[0].Role != validate.RoleOperatorRun {
		t.Fatalf("operator-run window was changed after pre-birth timeout: %+v, error %v", windows, err)
	}
}

func TestLaunchHostOperatorWindowRejectsHookMisdirectedRole(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx, cancel := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancel()
	hook := "new-window -t =_rk-operator: -n notes 'sleep 30'"
	if _, err := runHostOperatorTmux(ctx, server, "set-hook", "-g", "after-new-session", hook); err != nil {
		t.Fatal(err)
	}
	if _, err := LaunchHostOperatorWindow(ctx, server, t.TempDir(), "sleep 30", "boot"); err == nil ||
		!strings.Contains(err.Error(), "operator role missing from window") {
		t.Fatalf("launch error = %v, want a role verification failure", err)
	}
	windows, err := ListWindows(ctx, OperatorSessionName, server)
	if err != nil || len(windows) != 1 || windows[0].Name != "notes" || windows[0].Role != validate.RoleNone {
		t.Fatalf("expected only the cleared notes window after rollback: %+v, error %v", windows, err)
	}
}

func TestLaunchHostOperatorWindowRollbackPreservesRun(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx, cancel := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancel()
	dir := t.TempDir()
	runBirth, err := LaunchHostOperatorRunWindow(ctx, server, "work", "run-work-ab12", dir, "sleep 30", "r123456")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runHostOperatorTmux(ctx, server, "move-window", "-s", runBirth.WindowID, "-t", exactWindowInSession(OperatorSessionName, "0")); err != nil {
		t.Fatal(err)
	}
	hook := "move-window -s =_rk-operator:1 -t =boot:9"
	if _, err := runHostOperatorTmux(ctx, server, "set-hook", "-g", "after-set-option", hook); err != nil {
		t.Fatal(err)
	}
	if _, err := LaunchHostOperatorWindow(ctx, server, dir, "sleep 30", "boot"); err == nil ||
		!strings.Contains(err.Error(), "in "+OperatorSessionName) {
		t.Fatalf("launch error = %v, want a session verification failure", err)
	}
	windows, err := ListWindows(ctx, OperatorSessionName, server)
	if err != nil {
		t.Fatal(err)
	}
	// Rollback must leave the RoleOperatorRun window completely untouched and no RoleOperator window present.
	if len(windows) != 1 || windows[0].WindowID != runBirth.WindowID || windows[0].Role != validate.RoleOperatorRun {
		t.Fatalf("rollback damaged operator-run window: %+v", windows)
	}
	if w, _, err := FindHostOperatorWindow(ctx, server); err != nil || w != "" {
		t.Fatalf("rollback left a RoleOperator window %q: %v", w, err)
	}
}

func TestLaunchHostOperatorWindowWithMaximumIndexOccupied(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx, cancel := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancel()
	if _, err := runHostOperatorTmux(ctx, server, "new-session", "-d", "-s", OperatorSessionName, "-n", "notes"); err != nil {
		t.Fatal(err)
	}
	maximum := exactWindowInSession(OperatorSessionName, "2147483647")
	if _, err := runHostOperatorTmux(ctx, server, "move-window", "-s", ExactSessionTarget(OperatorSessionName), "-t", maximum); err != nil {
		t.Fatal(err)
	}
	birth, err := LaunchHostOperatorWindow(ctx, server, t.TempDir(), "sleep 30", "boot")
	if err != nil {
		t.Fatal(err)
	}
	windows, err := listHostOperatorLaunchWindows(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	for _, window := range windows {
		if window.id == birth.WindowID && window.index == 0 && window.hasRole {
			return
		}
	}
	t.Fatalf("receipt window %s missing from the lowest free index: %+v", birth.WindowID, windows)
}

func TestLaunchHostOperatorWindowCleansUpAfterRenameAndTimeout(t *testing.T) {
	server := withSessionOrderTmux(t)
	setupCtx, cancelSetup := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancelSetup()
	hook := "set-option -w -t =_rk-operator: @rk_win_role operator ; move-window -s =_rk-operator: -t =boot:8 ; rename-window -t =boot:8 renamed ; run-shell 'sleep 3'"
	if _, err := runHostOperatorTmux(setupCtx, server, "set-hook", "-g", "after-new-session", hook); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := LaunchHostOperatorWindow(ctx, server, t.TempDir(), "sleep 30", "boot"); err == nil || ctx.Err() == nil {
		t.Fatalf("launch error = %v, context error = %v, want a timeout", err, ctx.Err())
	}
	windows, err := ListWindows(t.Context(), OperatorSessionName, server)
	if err != nil || len(windows) != 0 {
		t.Fatalf("failed launch left windows: %+v, err %v", windows, err)
	}
	if window, _, err := FindHostOperatorWindow(t.Context(), server); err != nil || window != "" {
		t.Fatalf("failed launch left a role-stamped window %q: %v", window, err)
	}
	if _, err := runHostOperatorTmux(setupCtx, server, "set-hook", "-gu", "after-new-session"); err != nil {
		t.Fatal(err)
	}
	birth, err := LaunchHostOperatorWindow(t.Context(), server, t.TempDir(), "sleep 30", "boot")
	if err != nil {
		t.Fatal(err)
	}
	windows, err = ListWindows(t.Context(), OperatorSessionName, server)
	if err != nil || len(windows) != 1 || windows[0].WindowID != birth.WindowID || windows[0].Role != validate.RoleOperator {
		t.Fatalf("retry did not leave a single Host Operator: %+v, err %v", windows, err)
	}
}

func TestLaunchHostOperatorWindowLeavesReplacementServerAlone(t *testing.T) {
	isolatedSocketDir(t)
	original := withSessionOrderTmux(t)
	replacement := withSessionOrderTmux(t)
	ctx, cancel := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancel()
	role := validate.RoleOperator.String()
	if _, err := runHostOperatorTmux(ctx, replacement,
		"new-session", "-d", "-s", OperatorSessionName, "-n", "notes", "sleep 30", ";",
		"set-option", "-w", "-t", "@1", RoleOption, role, ";",
		"set-option", "-w", "-t", "@0", RoleOption, role,
	); err != nil {
		t.Fatal(err)
	}

	realTmux := Binary()
	if realTmux == "tmux" {
		if _, err := exec.LookPath("tmux"); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	shim := `#!/bin/sh
if [ "$1" = -N ] && [ "$2" = -L ] && [ "$3" = "$RK_TEST_OP_ORIGINAL" ]; then
  if [ "$4" = has-session ]; then
    "$RK_TEST_OP_TMUX" "$@" || exit
    : > "$RK_TEST_OP_SWITCH"
    exit
  fi
  if [ -f "$RK_TEST_OP_SWITCH" ]; then
    shift 3
    set -- -N -L "$RK_TEST_OP_REPLACEMENT" "$@"
  fi
fi
exec "$RK_TEST_OP_TMUX" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RK_TEST_OP_TMUX", realTmux)
	t.Setenv("RK_TEST_OP_ORIGINAL", original)
	t.Setenv("RK_TEST_OP_REPLACEMENT", replacement)
	t.Setenv("RK_TEST_OP_SWITCH", filepath.Join(bin, "switched"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	if _, err := LaunchHostOperatorWindow(ctx, original, t.TempDir(), "sleep 30", "boot"); err == nil ||
		!strings.Contains(err.Error(), "tmux server changed before verification of operator window @1") {
		t.Fatalf("launch error = %v, want rejection of the replacement server", err)
	}
	windows, err := listHostOperatorLaunchWindows(ctx, replacement)
	if err != nil || len(windows) != 2 {
		t.Fatalf("replacement windows after rollback = %+v, error %v", windows, err)
	}
	for _, window := range windows {
		if !window.hasRole {
			t.Errorf("rollback cleared the replacement server's role on window %s", window.id)
		}
	}
}

func TestLaunchHostOperatorWindowRejectsMovedReceiptWindow(t *testing.T) {
	server := withSessionOrderTmux(t)
	ctx, cancel := context.WithTimeout(t.Context(), TmuxTimeout)
	defer cancel()
	hook := "move-window -s =_rk-operator: -t =boot:9"
	if _, err := runHostOperatorTmux(ctx, server, "set-hook", "-g", "after-set-option", hook); err != nil {
		t.Fatal(err)
	}
	if _, err := LaunchHostOperatorWindow(ctx, server, t.TempDir(), "sleep 30", "boot"); err == nil ||
		!strings.Contains(err.Error(), "in "+OperatorSessionName) {
		t.Fatalf("launch error = %v, want rejection of the moved window", err)
	}
	windows, err := ListWindows(ctx, "boot", server)
	if err != nil || len(windows) != 1 {
		t.Fatalf("rollback should leave only the original boot window: %+v, error %v", windows, err)
	}
	if window, _, err := FindHostOperatorWindow(ctx, server); err != nil || window != "" {
		t.Fatalf("moved operator was not cleaned up: window %q, error %v", window, err)
	}
}
