package riff

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"hexokit/internal/testutil"
)

func installFakeGigScript(t *testing.T, script string) string {
	t.Helper()
	binDir := t.TempDir()
	path := filepath.Join(binDir, "gig")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return binDir
}

func TestParseStreamClosedSets(t *testing.T) {
	for _, ev := range []string{"start", "thought", "text", "tool_start", "tool_end", "usage", "done", "error"} {
		got, err := ParseStreamEventType(ev)
		if err != nil || string(got) != ev {
			t.Errorf("ParseStreamEventType(%q) = (%q, %v)", ev, got, err)
		}
	}
	if _, err := ParseStreamEventType("bogus"); err == nil {
		t.Error("expected error for unknown StreamEventType")
	}

	for _, tr := range []string{"acp", "cli"} {
		got, err := ParseStreamTransport(tr)
		if err != nil || string(got) != tr {
			t.Errorf("ParseStreamTransport(%q) = (%q, %v)", tr, got, err)
		}
	}
	if _, err := ParseStreamTransport("http"); err == nil {
		t.Error("expected error for unknown StreamTransport")
	}

	for _, st := range []string{"ok", "error"} {
		got, err := ParseStreamToolStatus(st)
		if err != nil || string(got) != st {
			t.Errorf("ParseStreamToolStatus(%q) = (%q, %v)", st, got, err)
		}
	}
	if _, err := ParseStreamToolStatus("pending"); err == nil {
		t.Error("expected error for unknown StreamToolStatus")
	}

	for _, sr := range []string{"end_turn", "max_tokens", "cancelled", "error"} {
		got, err := ParseStreamStopReason(sr)
		if err != nil || string(got) != sr {
			t.Errorf("ParseStreamStopReason(%q) = (%q, %v)", sr, got, err)
		}
	}
	if _, err := ParseStreamStopReason("timeout"); err == nil {
		t.Error("expected error for unknown StreamStopReason")
	}
}

func TestValidateStreamOptions(t *testing.T) {
	// Point PATH at an empty dir to prove validation rejects before spawning gig.
	t.Setenv("PATH", t.TempDir())

	badCases := []struct {
		name string
		opts StreamOptions
	}{
		{"bad role", StreamOptions{Role: "-bad"}},
		{"bad preset", StreamOptions{Preset: "bad/preset"}},
		{"bad cli", StreamOptions{CLI: "bad cli"}},
		{"blank model", StreamOptions{Model: "   "}},
		{"multiline model", StreamOptions{Model: "claude-sonnet\n--extra"}},
		{"nul model", StreamOptions{Model: "claude\x00sonnet"}},
		{"too-long model", StreamOptions{Model: strings.Repeat("m", maxModelNameBytes+1)}},
		{"bad effort", StreamOptions{Effort: "high;rm"}},
		{"bad approval", StreamOptions{Approval: ApprovalMode("yolo")}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RunStream(context.Background(), tc.opts, nil)
			if err == nil {
				t.Fatal("expected ValidationErr, got nil")
			}
			var exitErr *ExitCodeError
			if !errors.As(err, &exitErr) || exitErr.Code != ExitValidation {
				t.Fatalf("err = %T (%v), want ExitCodeError(ExitValidation)", err, err)
			}
		})
	}
}

func TestRunStream_FullNDJSONAndArgvForwarding(t *testing.T) {
	recordDir := t.TempDir()
	argvFile := filepath.Join(recordDir, "argv.txt")
	stdinFile := filepath.Join(recordDir, "stdin.txt")
	cwdFile := filepath.Join(recordDir, "cwd.txt")

	script := fmt.Sprintf(`
pwd > %q
printf '%%s\n' "$@" > %q
cat > %q
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","model":"claude-sonnet-4-6","effort":"medium","transport":"acp","session_id":"abc-123"}\n'
printf '{"schema":1,"type":"thought","text":"planning step 1. "}\n'
printf '{"schema":1,"type":"tool_start","id":"t1","name":"bash","title":"run tests"}\n'
printf '{"schema":1,"type":"tool_end","id":"t1","name":"bash","status":"ok"}\n'
printf '{"schema":1,"type":"tool_start","id":"t2","name":"read","title":"missing file"}\n'
printf '{"schema":1,"type":"tool_end","id":"t2","name":"read","status":"error"}\n'
printf '{"schema":1,"type":"usage","input_tokens":1200,"output_tokens":0,"capacity_tokens":200000}\n'
printf '{"schema":1,"type":"text","text":"Hello, "}\n'
printf '{"schema":1,"type":"text","text":"world!\\noutcome: shipped"}\n'
printf '{"schema":1,"type":"usage","input_tokens":1500,"output_tokens":42}\n'
printf '{"schema":1,"type":"done","exit_code":0,"stop_reason":"end_turn"}\n'
`, cwdFile, argvFile, stdinFile)
	installFakeGigScript(t, script)

	workDir := t.TempDir()
	prompt := "- leading dash prompt\nline 2"
	var seen []StreamEventType

	res, err := RunStream(context.Background(), StreamOptions{
		Role:      RoleFast,
		Prompt:    prompt,
		Dir:       workDir,
		Preset:    "codex-review",
		CLI:       "claude",
		Model:     "claude-sonnet-4-6",
		Effort:    "medium",
		Approval:  ApprovalPlan,
		ExtraArgs: []string{"--skip-git-repo-check", "arg two"},
	}, func(ev StreamEvent) {
		seen = append(seen, ev.Type)
	})
	if err != nil {
		t.Fatalf("RunStream error: %v", err)
	}

	wantSeen := []StreamEventType{
		StreamEventStart,
		StreamEventThought,
		StreamEventToolStart,
		StreamEventToolEnd,
		StreamEventToolStart,
		StreamEventToolEnd,
		StreamEventUsage,
		StreamEventText,
		StreamEventText,
		StreamEventUsage,
		StreamEventDone,
	}
	if !reflect.DeepEqual(seen, wantSeen) {
		t.Errorf("onEvent order = %v, want %v", seen, wantSeen)
	}

	if res.CLI != "claude" || res.Role != "fast" || res.Model != "claude-sonnet-4-6" ||
		res.Effort != "medium" || res.Transport != StreamTransportACP || res.SessionID != "abc-123" {
		t.Errorf("start metadata = %+v", res)
	}
	if res.Text != "Hello, world!\noutcome: shipped" {
		t.Errorf("Text = %q", res.Text)
	}
	if res.Thought != "planning step 1. " {
		t.Errorf("Thought = %q", res.Thought)
	}
	if res.ToolCalls != 2 || res.ToolErrors != 1 || len(res.Tools) != 2 {
		t.Errorf("tools = calls:%d errs:%d list:%+v", res.ToolCalls, res.ToolErrors, res.Tools)
	}
	if res.Tools[0].Status != StreamToolStatusOK || res.Tools[1].Status != StreamToolStatusError {
		t.Errorf("tool statuses = %+v", res.Tools)
	}
	if res.Usage == nil || res.Usage.InputTokens == nil || *res.Usage.InputTokens != 1500 ||
		res.Usage.OutputTokens == nil || *res.Usage.OutputTokens != 42 ||
		res.Usage.CapacityTokens == nil || *res.Usage.CapacityTokens != 200000 {
		t.Errorf("Usage = %+v", res.Usage)
	}
	if res.ExitCode != 0 || res.StopReason != StreamStopReasonEndTurn {
		t.Errorf("ExitCode=%d StopReason=%q", res.ExitCode, res.StopReason)
	}

	gotArgvBytes, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	gotArgv := strings.Split(strings.TrimSuffix(string(gotArgvBytes), "\n"), "\n")
	wantArgv := []string{
		"run", "fast", "--stream",
		"--preset", "codex-review",
		"--cli", "claude",
		"--model", "claude-sonnet-4-6",
		"--effort", "medium",
		"--approval", "plan",
		"--", "--skip-git-repo-check", "arg two",
	}
	if !reflect.DeepEqual(gotArgv, wantArgv) {
		t.Errorf("argv = %#v\nwant   %#v", gotArgv, wantArgv)
	}

	gotStdin, err := os.ReadFile(stdinFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotStdin) != prompt {
		t.Errorf("stdin = %q, want %q", string(gotStdin), prompt)
	}

	gotCwd, err := os.ReadFile(cwdFile)
	if err != nil {
		t.Fatal(err)
	}
	wantDir, _ := filepath.EvalSymlinks(workDir)
	gotDir := strings.TrimSpace(string(gotCwd))
	if gotDir != workDir && gotDir != wantDir {
		t.Errorf("cwd = %q, want %q", gotDir, workDir)
	}
}

func TestRunStream_ZeroUsageTokensPreserved(t *testing.T) {
	installFakeGigScript(t, `
printf '{"schema":1,"type":"start","cli":"codex","role":"session","transport":"cli"}\n'
printf '{"schema":1,"type":"usage","input_tokens":0,"output_tokens":0}\n'
printf '{"schema":1,"type":"done","exit_code":0,"stop_reason":"end_turn"}\n'
`)
	res, err := RunHeadless(context.Background(), StreamOptions{})
	if err != nil {
		t.Fatalf("RunHeadless error: %v", err)
	}
	if res.Transport != StreamTransportCLI {
		t.Errorf("Transport = %q, want cli", res.Transport)
	}
	if res.Usage == nil || res.Usage.InputTokens == nil || *res.Usage.InputTokens != 0 ||
		res.Usage.OutputTokens == nil || *res.Usage.OutputTokens != 0 || res.Usage.CapacityTokens != nil {
		t.Errorf("Usage = %+v, want explicit 0 pointers and nil capacity", res.Usage)
	}
}

func TestRunStream_LargeLineOver64KiB(t *testing.T) {
	bigText := strings.Repeat("x", 128*1024)
	ev := StreamEvent{Schema: 1, Type: StreamEventText, Text: bigText}
	line, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	payloadFile := filepath.Join(t.TempDir(), "payload.ndjson")
	content := "{\"schema\":1,\"type\":\"start\",\"cli\":\"claude\",\"role\":\"fast\",\"transport\":\"cli\"}\n" +
		string(line) + "\n" +
		"{\"schema\":1,\"type\":\"done\",\"exit_code\":0,\"stop_reason\":\"end_turn\"}\n"
	if err := os.WriteFile(payloadFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	installFakeGigScript(t, fmt.Sprintf("cat %q", payloadFile))

	gotText, err := RunHeadlessText(context.Background(), StreamOptions{Role: RoleFast})
	if err != nil {
		t.Fatalf("RunHeadlessText error: %v", err)
	}
	if len(gotText) != len(bigText) || gotText != bigText {
		t.Fatalf("len(gotText) = %d, want %d", len(gotText), len(bigText))
	}
}

func TestRunStream_ErrorEventsAndNonZeroExit(t *testing.T) {
	t.Run("stream error event and exit 1", func(t *testing.T) {
		installFakeGigScript(t, `
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","transport":"acp"}\n'
printf '{"schema":1,"type":"text","text":"partial output"}\n'
printf '{"schema":1,"type":"error","message":"upstream rate limit exceeded"}\n'
printf '{"schema":1,"type":"done","exit_code":1,"stop_reason":"error"}\n'
exit 1
`)
		res, err := RunHeadless(context.Background(), StreamOptions{Role: RoleFast})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		var streamErr *StreamExitError
		if !errors.As(err, &streamErr) || streamErr.ExitCode != 1 {
			t.Fatalf("err = %T (%v), want *StreamExitError(1)", err, err)
		}
		if !strings.Contains(err.Error(), "upstream rate limit exceeded") {
			t.Errorf("err = %q, want structured stream error message", err.Error())
		}
		if res == nil || res.Text != "partial output" || len(res.Errors) != 1 || res.StopReason != StreamStopReasonError {
			t.Errorf("partial result = %+v", res)
		}
	})

	t.Run("pre-launch stderr and exit 2", func(t *testing.T) {
		installFakeGigScript(t, `
echo "gig: unknown preset nope" >&2
exit 2
`)
		var stderrBuf bytes.Buffer
		res, err := RunStream(context.Background(), StreamOptions{Role: RoleFast, Stderr: &stderrBuf}, nil)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		var streamErr *StreamExitError
		if !errors.As(err, &streamErr) || streamErr.ExitCode != 2 {
			t.Fatalf("err = %T (%v), want *StreamExitError(2)", err, err)
		}
		if !strings.Contains(err.Error(), "unknown preset nope") {
			t.Errorf("err = %q, want stderr message", err.Error())
		}
		if !strings.Contains(stderrBuf.String(), "unknown preset nope") || res == nil || !strings.Contains(res.Stderr, "unknown preset nope") {
			t.Errorf("stderr tee/capture mismatch: tee=%q res=%+v", stderrBuf.String(), res)
		}
	})

	t.Run("pre-launch json error envelope", func(t *testing.T) {
		installFakeGigScript(t, `
printf '{"schema":1,"error":{"code":"operational","message":"CLI \"pi\" does not support approval mode \"ask\""}}\n'
exit 1
`)
		res, err := RunHeadless(context.Background(), StreamOptions{Role: RoleFast, Approval: ApprovalAsk})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "does not support approval mode") {
			t.Errorf("err = %q", err.Error())
		}
		if res == nil || len(res.Errors) != 1 {
			t.Errorf("res = %+v", res)
		}
	})

	t.Run("done non-zero exit with process exit 0", func(t *testing.T) {
		installFakeGigScript(t, `
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","transport":"acp"}\n'
printf '{"schema":1,"type":"error","message":"turn aborted"}\n'
printf '{"schema":1,"type":"done","exit_code":1,"stop_reason":"error"}\n'
exit 0
`)
		res, err := RunHeadless(context.Background(), StreamOptions{Role: RoleFast})
		if err == nil {
			t.Fatal("expected error on done.exit_code=1")
		}
		var streamErr *StreamExitError
		if !errors.As(err, &streamErr) || streamErr.ExitCode != 1 || res.ExitCode != 1 {
			t.Fatalf("err=%v res=%+v", err, res)
		}
	})
}

func TestRunStream_MissingGigReturnsErrGigMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := RunHeadless(context.Background(), StreamOptions{Role: RoleFast})
	if !errors.Is(err, ErrGigMissing) {
		t.Fatalf("err = %v, want ErrGigMissing", err)
	}
}

func TestRunStream_MidStreamCancelKillsGrandchild(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	installFakeGigScript(t, fmt.Sprintf(`
sleep 60 &
echo $! > %q
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","transport":"acp"}\n'
printf '{"schema":1,"type":"text","text":"before cancel"}\n'
sleep 60
`, pidFile))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	start := time.Now()
	res, err := RunStream(ctx, StreamOptions{Role: RoleFast}, func(ev StreamEvent) {
		if ev.Type == StreamEventText {
			cancel()
		}
	})
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("cancellation took %s, expected prompt teardown", elapsed)
	}
	if res == nil || res.Text != "before cancel" {
		t.Errorf("partial result = %+v, want Text='before cancel'", res)
	}

	rawPID, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		t.Fatalf("reading grandchild pid: %v", rerr)
	}
	childPID, perr := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if perr != nil || childPID <= 0 {
		t.Fatalf("invalid grandchild pid %q: %v", string(rawPID), perr)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		kerr := syscall.Kill(childPID, 0)
		if errors.Is(kerr, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(childPID, syscall.SIGKILL)
			t.Fatalf("grandchild pid %d survived mid-stream cancellation (kill 0 err: %v)", childPID, kerr)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestRunStream_Timeout(t *testing.T) {
	installFakeGigScript(t, `
printf '{"schema":1,"type":"start","cli":"claude","role":"fast","transport":"cli"}\n'
sleep 30
`)
	res, err := RunHeadless(context.Background(), StreamOptions{
		Role:    RoleFast,
		Timeout: 150 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if res == nil || res.ExitCode != streamExitTimedOut {
		t.Fatalf("ExitCode = %+v, want streamExitTimedOut (%d)", res, streamExitTimedOut)
	}
}

func TestResolveHeadlessPreset(t *testing.T) {
	t.Run("accepts valid preset", func(t *testing.T) {
		withGig(t, testutil.GigStub{Who: testutil.GigWho{}})
		used, err := ResolveHeadlessPreset(context.Background(), t.TempDir(), RoleFast, "claude-default")
		if err != nil || used != "claude-default" {
			t.Fatalf("ResolveHeadlessPreset = (%q, %v), want (claude-default, nil)", used, err)
		}
	})

	t.Run("retries without stale preset", func(t *testing.T) {
		withGig(t, testutil.GigStub{Who: testutil.GigWho{}, FailPreset: "gone"})
		used, err := ResolveHeadlessPreset(context.Background(), t.TempDir(), RoleFast, "gone")
		if err != nil || used != "" {
			t.Fatalf("ResolveHeadlessPreset = (%q, %v), want (\"\", nil)", used, err)
		}
	})

	t.Run("rejects CLI without headless form", func(t *testing.T) {
		withGig(t, testutil.GigStub{Who: testutil.GigWho{NoRun: true}})
		_, err := ResolveHeadlessPreset(context.Background(), t.TempDir(), RoleFast, "")
		if err == nil || !strings.Contains(err.Error(), "no headless form") {
			t.Fatalf("err = %v, want no headless form error", err)
		}
	})
}
