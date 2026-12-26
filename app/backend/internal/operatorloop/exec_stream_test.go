package operatorloop

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hexokit/internal/gigfacts"
	"hexokit/internal/riff"
)

func installFakeStreamGig(t *testing.T, script string) {
	t.Helper()
	binDir := t.TempDir()
	path := filepath.Join(binDir, "gig")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestExecStreamSuccessRecordsProgressOutcomeMetaAndTranscript(t *testing.T) {
	r := newRig(t)
	recPath, logPath := execRig(t, r, "pr-41")

	envCapture := filepath.Join(t.TempDir(), "env.txt")
	stdinCapture := filepath.Join(t.TempDir(), "stdin.txt")
	installFakeStreamGig(t, fmt.Sprintf(`
cat > %q
printf 'TMUX=%%s\nRUN_LOG=%%s\n' "$TMUX" "$RK_OPERATOR_RUN_LOG" > %q
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","model":"claude-sonnet-4-6","effort":"low","transport":"acp","session_id":"6f1c2a9e-1111-2222-3333-444455556666"}\n'
printf '{"schema":1,"type":"thought","text":"thinking...\\noutcome: fake thought outcome\\n"}\n'
printf '{"schema":1,"type":"tool_start","id":"t1","name":"bash","title":"check pr"}\n'
printf '{"schema":1,"type":"tool_end","id":"t1","name":"bash","status":"ok"}\n'
printf '{"schema":1,"type":"text","text":"Checked PR #41.\\nout"}\n'
printf '{"schema":1,"type":"text","text":"come: merged PR #41\\n"}\n'
printf '{"schema":1,"type":"usage","input_tokens":800,"output_tokens":95,"capacity_tokens":200000}\n'
printf '{"schema":1,"type":"done","exit_code":0,"stop_reason":"end_turn"}\n'
`, stdinCapture, envCapture))

	prevTmux := originalTMUXFn
	originalTMUXFn = func() string { return "/tmp/tmux-1000/" + testServer + ",123,0" }
	t.Cleanup(func() { originalTMUXFn = prevTmux })

	var stdout, stderr bytes.Buffer
	var pushed []string
	res, err := Exec(context.Background(), ExecOptions{
		Server: testServer,
		RunID:  runA,
		Stream: &riff.StreamOptions{Role: riff.RoleFast, Preset: "claude-default"},
		Stdout: &stdout,
		Stderr: &stderr,
		Notify: func(_ context.Context, title, body string) { pushed = append(pushed, title+"|"+body) },
	})
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if res.Failed || res.ExitCode != 0 || res.Outcome != "merged PR #41" {
		t.Fatalf("res = %+v", res)
	}
	if len(pushed) != 0 {
		t.Errorf("clean streamed run pushed: %v", pushed)
	}

	outStr := stdout.String()
	for _, want := range []string{
		"stream=true role=fast preset=claude-default",
		"[stream] start cli=claude role=fast transport=acp model=claude-sonnet-4-6 effort=low",
		"[tool] start bash (check pr)",
		"[tool] end bash status=ok",
		"[usage] in=800 out=95 cap=200000",
		"[stream] done exit=0 reason=end_turn",
	} {
		if !strings.Contains(outStr, want) {
			t.Errorf("stdout missing %q:\n%s", want, outStr)
		}
	}
	if strings.Contains(outStr, "fake thought outcome") {
		t.Errorf("thought leaked into stdout:\n%s", outStr)
	}

	rec, err := ReadRecord(recPath)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Stream == nil {
		t.Fatal("expected Record.Stream to be persisted")
	}
	if rec.Stream.CLI != "claude" || rec.Stream.Model != "claude-sonnet-4-6" || rec.Stream.Transport != "acp" ||
		rec.Stream.ToolCalls != 1 || rec.Stream.ToolErrors != 0 || rec.Stream.StopReason != "end_turn" {
		t.Errorf("Record.Stream = %+v", rec.Stream)
	}
	if rec.Stream.Usage == nil || rec.Stream.Usage.InputTokens == nil || *rec.Stream.Usage.InputTokens != 800 ||
		rec.Stream.Usage.OutputTokens == nil || *rec.Stream.Usage.OutputTokens != 95 {
		t.Errorf("Record.Stream.Usage = %+v", rec.Stream.Usage)
	}
	if wantRef := "claude:6f1c2a9e-1111-2222-3333-444455556666"; rec.Transcript != wantRef {
		t.Errorf("Record.Transcript = %q, want %q", rec.Transcript, wantRef)
	}

	briefSent, _ := os.ReadFile(stdinCapture)
	if string(briefSent) != "the brief\n" {
		t.Errorf("brief stdin = %q, want %q", string(briefSent), "the brief\n")
	}
	envGot, _ := os.ReadFile(envCapture)
	if !strings.Contains(string(envGot), "TMUX=/tmp/tmux-1000/"+testServer+",123,0") ||
		!strings.Contains(string(envGot), "RUN_LOG="+logPath) {
		t.Errorf("stream launcher env missing TMUX/RUN_LOG:\n%s", envGot)
	}
	if notes := itemNotes(t, r, "pr-41"); len(notes) != 1 {
		t.Errorf("clean run wrote unexpected note: %+v", notes)
	}
}

func TestExecStreamErrorSurfacesStructuredErrorInNoteAndRecord(t *testing.T) {
	r := newRig(t)
	recPath, _ := execRig(t, r, "pr-41")

	installFakeStreamGig(t, `
cat >/dev/null
printf '{"schema":1,"type":"start","cli":"codex","role":"fast","transport":"cli"}\n'
printf '{"schema":1,"type":"error","message":"upstream rate limit exceeded"}\n'
printf '{"schema":1,"type":"done","exit_code":1,"stop_reason":"error"}\n'
exit 1
`)

	var stdout, stderr bytes.Buffer
	var pushed []string
	res, err := Exec(context.Background(), ExecOptions{
		Server: testServer,
		RunID:  runA,
		Stream: &riff.StreamOptions{Role: riff.RoleFast},
		Stdout: &stdout,
		Stderr: &stderr,
		Notify: func(_ context.Context, title, body string) { pushed = append(pushed, title+"|"+body) },
	})
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if !res.Failed || res.ExitCode != 1 {
		t.Fatalf("res = %+v, want failed exit 1", res)
	}
	if !strings.Contains(stderr.String(), "[stream] error: upstream rate limit exceeded") {
		t.Errorf("stderr = %q", stderr.String())
	}
	notes := itemNotes(t, r, "pr-41")
	last := notes[len(notes)-1]
	if last.By != "run" || last.Text != "run failed: exit 1 — upstream rate limit exceeded" {
		t.Errorf("failure note = %+v", last)
	}
	if len(pushed) != 1 || !strings.Contains(pushed[0], "upstream rate limit exceeded") {
		t.Errorf("pushed = %v", pushed)
	}
	rec, _ := ReadRecord(recPath)
	if rec.Stream == nil || rec.Stream.Error != "upstream rate limit exceeded" || rec.Stream.StopReason != "error" {
		t.Errorf("Record.Stream = %+v", rec.Stream)
	}
}

func TestExecStreamTimeoutRecordsExit124(t *testing.T) {
	r := newRig(t)
	recPath, _ := execRig(t, r, "pr-41")

	installFakeStreamGig(t, `
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","transport":"acp"}\n'
sleep 30
`)

	var stdout, stderr bytes.Buffer
	res, err := Exec(context.Background(), ExecOptions{
		Server:  testServer,
		RunID:   runA,
		Stream:  &riff.StreamOptions{Role: riff.RoleFast},
		Ceiling: 150 * time.Millisecond,
		Stdout:  &stdout,
		Stderr:  &stderr,
	})
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if !res.Failed || res.ExitCode != exitTimedOut {
		t.Fatalf("res = %+v, want exitTimedOut (124)", res)
	}
	rec, _ := ReadRecord(recPath)
	if rec.Stream == nil || !strings.Contains(rec.Stream.Error, "launcher exceeded") {
		t.Errorf("Record.Stream = %+v", rec.Stream)
	}
}

func TestExecRejectsMissingOrBothStreamAndArgv(t *testing.T) {
	newRig(t)
	if _, err := Exec(context.Background(), ExecOptions{Server: testServer, RunID: runA}); err == nil {
		t.Error("expected error when neither Stream nor Argv is set")
	}
	if _, err := Exec(context.Background(), ExecOptions{
		Server: testServer, RunID: runA,
		Argv:   []string{"true"},
		Stream: &riff.StreamOptions{Role: riff.RoleFast},
	}); err == nil {
		t.Error("expected error when both Stream and Argv are set")
	}
}

func TestExecStreamPreToolNonNewlineTextDoesNotBreakOutcome(t *testing.T) {
	r := newRig(t)
	execRig(t, r, "pr-41")

	installFakeStreamGig(t, `
cat >/dev/null
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","transport":"acp"}\n'
printf '{"schema":1,"type":"text","text":"Checking PR #41."}\n'
printf '{"schema":1,"type":"tool_start","id":"t1","name":"bash","title":"check pr"}\n'
printf '{"schema":1,"type":"tool_end","id":"t1","name":"bash","status":"ok"}\n'
printf '{"schema":1,"type":"text","text":"outcome: merged PR #41\\n"}\n'
printf '{"schema":1,"type":"done","exit_code":0,"stop_reason":"end_turn"}\n'
`)

	var stdout, stderr bytes.Buffer
	res, err := Exec(context.Background(), ExecOptions{
		Server: testServer,
		RunID:  runA,
		Stream: &riff.StreamOptions{Role: riff.RoleFast},
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if res.Failed || res.ExitCode != 0 || res.Outcome != "merged PR #41" {
		t.Fatalf("res = %+v, want clean outcome 'merged PR #41'", res)
	}
}

func TestExecStreamContextCanceledRecordsFailure(t *testing.T) {
	r := newRig(t)
	recPath, _ := execRig(t, r, "pr-41")

	installFakeStreamGig(t, `
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","transport":"acp"}\n'
sleep 30
`)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)

	var stdout, stderr bytes.Buffer
	res, err := Exec(ctx, ExecOptions{
		Server: testServer,
		RunID:  runA,
		Stream: &riff.StreamOptions{Role: riff.RoleFast},
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if !res.Failed || res.ExitCode == 0 {
		t.Fatalf("res = %+v, want failed non-zero exit on cancel", res)
	}
	rec, err := ReadRecord(recPath)
	if err != nil {
		t.Fatal(err)
	}
	if rec.ExitCode == nil || *rec.ExitCode == 0 || !rec.Ended() {
		t.Fatalf("record = %+v, want ended non-zero record", rec)
	}
}

func TestSignInHint(t *testing.T) {
	savedCLI, savedFacts := resolveRoleCLIFn, readFactsFn
	t.Cleanup(func() { resolveRoleCLIFn, readFactsFn = savedCLI, savedFacts })
	resolveRoleCLIFn = func(context.Context, string, string, string) (string, error) { return "codex", nil }
	readFactsFn = func(context.Context) (gigfacts.Facts, error) {
		return gigfacts.Facts{CLIs: []gigfacts.CLI{
			{Name: "claude", Auth: gigfacts.CLIAuth{Login: []string{"claude", "auth", "login"}}},
			{Name: "codex", Auth: gigfacts.CLIAuth{Login: []string{"codex", "login"}}},
		}}, nil
	}
	const refused = "rpc error -32000: Authentication required"
	for name, tc := range map[string]struct {
		meta RunStreamMeta
		want string
	}{
		"refused after start":  {RunStreamMeta{CLI: "claude", Error: refused}, "claude is not signed in: run `claude auth login`"},
		"refused before start": {RunStreamMeta{Error: refused}, "codex is not signed in: run `codex login`"},
		"gig names the login":  {RunStreamMeta{CLI: "codex", Error: refused + "; run `codex login`"}, ""},
		"other failure":        {RunStreamMeta{CLI: "codex", Error: "Internal error"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := signInHint(context.Background(), riff.StreamOptions{}, &tc.meta); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
