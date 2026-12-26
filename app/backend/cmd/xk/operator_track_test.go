package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/operator"
)

const trackTestSocket = "/tmp/tmux-1000/opsrv"

// operatorSandbox points XDG_STATE_HOME at a temp dir, stubs tmux seams, and
// returns the single host state.yaml path.
func operatorSandbox(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	prevSock, prevTmux := operatorSocketPathFn, operatorOriginalTMUXFn
	operatorSocketPathFn = func(context.Context, string) string { return trackTestSocket }
	operatorOriginalTMUXFn = func() string { return "" }
	t.Cleanup(func() { operatorSocketPathFn, operatorOriginalTMUXFn = prevSock, prevTmux })
	return filepath.Join(home, "hexokit", "operator", operator.HostStateFileName)
}

func runOperatorCLI(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	root := newRootCmd()
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(append([]string{"operator"}, args...))
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func track(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, _, err := runOperatorCLI(t, "", append([]string{"track"}, args...)...)
	return out, err
}

func mustTrack(t *testing.T, args ...string) string {
	t.Helper()
	out, err := track(t, args...)
	if err != nil {
		t.Fatalf("xk operator track %v: %v", args, err)
	}
	return out
}

func wantExit(t *testing.T, err error, want int, sub string) {
	t.Helper()
	if err == nil {
		t.Fatalf("succeeded, want exit %d (%q)", want, sub)
	}
	if got := exitCode(err); got != want {
		t.Errorf("exit = %d, want %d (err: %v)", got, want, err)
	}
	if !strings.Contains(err.Error(), sub) {
		t.Errorf("error = %q, want it to contain %q", err, sub)
	}
}

type trackedJSON struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
	Kind      string `json:"kind"`
	Notes     []struct {
		At   string `json:"at"`
		By   string `json:"by"`
		Text string `json:"text"`
	} `json:"notes"`
	Scope map[string]interface{} `json:"scope"`
}

func listJSON(t *testing.T, extra ...string) []trackedJSON {
	t.Helper()
	out := mustTrack(t, append([]string{"list", "--json"}, extra...)...)
	var doc struct {
		OK     bool          `json:"ok"`
		Result []trackedJSON `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("list --json is not one JSON document: %v\n%s", err, out)
	}
	if !doc.OK {
		t.Fatalf("list --json ok = false:\n%s", out)
	}
	return doc.Result
}

func TestOperatorTrackRegisteredUnderOperator(t *testing.T) {
	operatorCmd := newOperatorCmd()
	operatorTrackCmd := findSubcmd(t, operatorCmd, "track")
	operatorTrackAddCmd := findSubcmd(t, operatorTrackCmd, "add")
	operatorTrackUpdateCmd := findSubcmd(t, operatorTrackCmd, "update")
	operatorAdoptCmd := findSubcmd(t, operatorCmd, "adopt")
	if operatorCmd.Args == nil || operatorCmd.RunE == nil {
		t.Error("operatorCmd must keep its own Args validator and RunE")
	}

	verbs := map[string]bool{}
	for _, c := range operatorTrackCmd.Commands() {
		verbs[c.Name()] = true
	}
	for _, want := range []string{"add", "update", "observe", "rm", "list", "show", "note", "pause", "resume"} {
		if !verbs[want] {
			t.Errorf("verb %q missing", want)
		}
	}
	if len(verbs) != 9 || verbs["clock"] {
		t.Errorf("verbs = %v, want exactly 9", verbs)
	}
	for _, name := range []string{"depends-on", "instruction"} {
		if operatorTrackAddCmd.Flags().Lookup(name) != nil {
			t.Errorf("track add still has retired --%s flag", name)
		}
	}
	for _, name := range []string{"text", "pause", "resume", "depends-on"} {
		if operatorTrackUpdateCmd.Flags().Lookup(name) != nil {
			t.Errorf("track update still has --%s flag", name)
		}
	}
	for _, c := range append(operatorTrackCmd.Commands(), operatorAdoptCmd) {
		if f := c.Flags().Lookup("server"); f == nil && c.InheritedFlags().Lookup("server") == nil {
			t.Errorf("%s has no -L/--server", c.Name())
		}
	}
}

func TestOperatorTrackHelpNamesTheSurface(t *testing.T) {
	out, _, err := runOperatorCLI(t, "", "track", "add", "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{"<id>", "--kind", "--argv", "--done-when", "--mode", "--text", "--server", "Examples:", "Exit codes:"} {
		if !strings.Contains(out, want) {
			t.Errorf("track add --help lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "--depends-on") {
		t.Errorf("track add --help still documents --depends-on:\n%s", out)
	}
}

func TestOperatorTrackNoteAddAndListJSON(t *testing.T) {
	state := operatorSandbox(t)

	out := mustTrack(t, "add", "n1", "--kind", "note", "--text", "remember X")
	if out != "added n1\n" {
		t.Errorf("add output = %q", out)
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("state file not at HostStatePath: %v", err)
	}
	mustTrack(t, "note", "n1", "from the chat", "--by", "chat")

	items := listJSON(t)
	if len(items) != 1 || items[0].ID != "n1" || len(items[0].Notes) != 2 {
		t.Fatalf("items = %+v", items)
	}
	if n := items[0].Notes[0]; n.By != "user" || n.Text != "remember X" || n.At == "" {
		t.Errorf("first note = %+v", n)
	}
	if n := items[0].Notes[1]; n.By != "chat" || n.Text != "from the chat" {
		t.Errorf("second note = %+v", n)
	}

	plain := mustTrack(t, "list")
	if !strings.HasPrefix(plain, "n1 · note · watching · ") {
		t.Errorf("list = %q", plain)
	}
	if kindOnly := mustTrack(t, "list", "--kind", "pane"); kindOnly != "" {
		t.Errorf("list --kind pane = %q, want nothing", kindOnly)
	}
}

func TestOperatorTrackNoteReadsStdin(t *testing.T) {
	operatorSandbox(t)
	mustTrack(t, "add", "n1", "--kind", "note", "--text", "seed")
	_, _, err := runOperatorCLI(t, "multi\nline from stdin\n", "track", "note", "n1", "-", "--by", "run")
	if err != nil {
		t.Fatal(err)
	}
	notes := listJSON(t)[0].Notes
	if len(notes) != 2 || notes[1].Text != "multi\nline from stdin" || notes[1].By != "run" {
		t.Errorf("notes = %+v", notes)
	}
}

func TestOperatorTrackAddShellObservePauseResumeRm(t *testing.T) {
	operatorSandbox(t)
	mustTrack(t, "add", "s1", "--kind", "shell", "--argv", "myprobe", "--argv", "--flag", "--fields", "status",
		"--done-when", `status == "green"`, "--check-every", "2m")
	mustTrack(t, "observe", "s1", "--json", `{"status":"red","noise":1}`)
	mustTrack(t, "update", "s1", "--check-every", "10m", "--then", "ship it", "--scope", `{"memo":{"env":"prod"}}`)
	mustTrack(t, "pause", "s1")

	it := listJSON(t)[0]
	if memo, _ := it.Scope["memo"].(map[string]interface{}); memo["env"] != "prod" {
		t.Errorf("scope = %v", it.Scope)
	}
	if out := mustTrack(t, "list"); !strings.HasPrefix(out, "s1 · shell · paused · ") || !strings.HasSuffix(out, " · ship it\n") {
		t.Errorf("list = %q", out)
	}
	if out := mustTrack(t, "resume", "s1"); out != "resumed s1\n" {
		t.Errorf("resume output = %q", out)
	}
	mustTrack(t, "observe", "s1", "--error", "boom")
	if out := mustTrack(t, "rm", "s1"); out != "removed s1\n" {
		t.Errorf("rm output = %q", out)
	}
	if got := listJSON(t); len(got) != 0 {
		t.Errorf("items after rm = %+v", got)
	}
}

func TestOperatorTrackAddModePointsAtAutopilotQueue(t *testing.T) {
	operatorSandbox(t)
	_, err := track(t, "add", "p1", "--kind", "pane", "--mode", "merge-auto")
	wantExit(t, err, 2, "xk operator autopilot queue")
}

func TestOperatorTrackJSONReceiptsAndErrorEnvelope(t *testing.T) {
	operatorSandbox(t)
	out := mustTrack(t, "add", "t1", "--kind", "note", "--text", "keep", "--json")
	var ok struct {
		OK     bool                 `json:"ok"`
		Result operatorTrackReceipt `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &ok); err != nil || !ok.OK || ok.Result.ID != "t1" || ok.Result.Action != "added" {
		t.Fatalf("receipt = %s (%v)", out, err)
	}

	out, err := track(t, "add", "t1", "--kind", "note", "--text", "dup", "--json")
	wantExit(t, err, 2, "already exists")
	var fail struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if jerr := json.Unmarshal([]byte(out), &fail); jerr != nil || fail.OK || fail.Error.Code != "usage" {
		t.Fatalf("usage envelope = %s (%v)", out, jerr)
	}
}

func TestOperatorTrackExitCodes(t *testing.T) {
	cases := []struct {
		name string
		args []string
		exit int
		want string
	}{
		{"missing kind", []string{"add", "x"}, 2, "--kind is required"},
		{"unknown kind", []string{"add", "x", "--kind", "email"}, 2, "unknown kind"},
		{"retired linear", []string{"add", "x", "--kind", "linear"}, 2, "unknown kind"},
		{"retired slack", []string{"add", "x", "--kind", "slack"}, 2, "unknown kind"},
		{"retired task", []string{"add", "x", "--kind", "task"}, 2, "unknown kind"},
		{"retired depends-on", []string{"add", "x", "--kind", "note", "--text", "hi", "--depends-on", "y"}, 2, "unknown flag"},
		{"bad scope json", []string{"add", "x", "--kind", "note", "--text", "hi", "--scope", "{nope"}, 2, "invalid --scope JSON"},
		{"by on non-note", []string{"add", "x", "--kind", "pane", "--by", "chat"}, 2, "--by applies only to kind note"},
		{"note without text", []string{"add", "x", "--kind", "note"}, 2, "requires --text"},
		{"clock is gone", []string{"clock"}, 2, "unknown command"},
		{"update with nothing to do", []string{"update", "x"}, 2, "nothing to update"},
		{"update unknown id", []string{"update", "zz", "--then", "x"}, 1, "no tracked item zz"},
		{"observe unknown id", []string{"observe", "zz", "--error", "e"}, 1, "no tracked item zz"},
		{"rm unknown id", []string{"rm", "zz"}, 1, "no tracked item zz"},
		{"pause unknown id", []string{"pause", "zz"}, 1, "no tracked item zz"},
		{"resume unknown id", []string{"resume", "zz"}, 1, "no tracked item zz"},
		{"note unknown id", []string{"note", "zz", "hi"}, 1, "no tracked item zz"},
		{"list unknown kind", []string{"list", "--kind", "email"}, 2, "unknown kind"},
		{"bad server name", []string{"list", "-L", "bad name"}, 2, "Server name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			operatorSandbox(t)
			_, err := track(t, tc.args...)
			wantExit(t, err, tc.exit, tc.want)
		})
	}
}

func TestOperatorTrackAddRefusesAttemptID(t *testing.T) {
	autopilotSandbox(t, "")
	if _, err := autopilotCLI(t, queueJSON(t.TempDir()), "queue", "-L", "work"); err != nil {
		t.Fatal(err)
	}
	_, err := track(t, "add", "q1", "--kind", "note", "--text", "unrelated")
	wantExit(t, err, 2, "already exists")
}

func TestOperatorTrackShow(t *testing.T) {
	state := operatorSandbox(t)
	mustTrack(t, "add", "w1", "--kind", "note", "--text", "seed")
	mustTrack(t, "add", "w2", "--kind", "note", "--text", "other")
	for i := 0; i < 25; i++ {
		mustTrack(t, "note", "w1", fmt.Sprintf("note-%02d", i), "--by", "run")
	}
	before, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}

	out := mustTrack(t, "show", "w1")
	if !strings.HasPrefix(out, "w1 · note · ") || !strings.Contains(out, "note-24") || strings.Contains(out, "w2") {
		t.Errorf("show = %q", out)
	}

	out = mustTrack(t, "show", "w1", "--json")
	var doc struct {
		OK     bool        `json:"ok"`
		Result trackedJSON `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || !doc.OK || len(doc.Result.Notes) != 26 {
		t.Fatalf("envelope = %s (%v)", out, err)
	}

	after, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("show changed state.yaml")
	}
}

func TestOperatorTrackListWorkspaceScoping(t *testing.T) {
	operatorSandbox(t)
	mustTrack(t, "add", "w-a", "--kind", "pane", "-L", "ws-a")
	mustTrack(t, "add", "w-b", "--kind", "pane", "-L", "ws-b")
	mustTrack(t, "add", "w-host", "--kind", "note", "--text", "host")

	got := listJSON(t, "-L", "ws-a")
	if len(got) != 2 || got[0].ID != "w-a" || got[1].ID != "w-host" {
		t.Fatalf("ws-a list = %+v", got)
	}

	// Host-wide default (no -L) returns all workspaces + host-wide watches.
	all := listJSON(t)
	if len(all) != 3 || all[0].ID != "w-a" || all[1].ID != "w-b" || all[2].ID != "w-host" {
		t.Fatalf("host-wide list = %+v", all)
	}
	humanAll := mustTrack(t, "list")
	if !strings.Contains(humanAll, "[ws-a]") || !strings.Contains(humanAll, "[ws-b]") {
		t.Errorf("host-wide human list missing workspace attribution:\n%s", humanAll)
	}
}

func TestOperatorTrackAddPaneWorkspaceRules(t *testing.T) {
	t.Run("outside tmux without -L exits 2", func(t *testing.T) {
		operatorSandbox(t)
		_, err := track(t, "add", "p1", "--kind", "pane", "--pane", "%1")
		wantExit(t, err, 2, "pass -L <workspace>")
	})

	t.Run("inside rk-daemon without -L exits 2", func(t *testing.T) {
		operatorSandbox(t)
		operatorOriginalTMUXFn = func() string { return "/tmp/tmux-1000/rk-daemon,123,0" }
		_, err := track(t, "add", "p1", "--kind", "pane", "--pane", "%1")
		wantExit(t, err, 2, "pass -L <workspace>")
	})

	t.Run("explicit -L rk-daemon refused with exit 2", func(t *testing.T) {
		operatorSandbox(t)
		_, err := track(t, "add", "p1", "--kind", "pane", "--pane", "%1", "-L", "rk-daemon")
		wantExit(t, err, 2, "rk-daemon")
	})

	t.Run("inside regular workspace without -L uses caller workspace", func(t *testing.T) {
		operatorSandbox(t)
		operatorOriginalTMUXFn = func() string { return "/tmp/tmux-1000/work,123,0" }
		mustTrack(t, "add", "p1", "--kind", "pane", "--pane", "%1")
		got := listJSON(t)
		if len(got) != 1 || got[0].Workspace != "work" {
			t.Fatalf("pane watch = %+v, want workspace=work", got)
		}
	})
}
