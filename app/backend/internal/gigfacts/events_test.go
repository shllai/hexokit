package gigfacts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hexokit/internal/gigsettings"
	"hexokit/internal/testutil"
)

func TestParseFixtureDecodesEventsPayload(t *testing.T) {
	facts := fixtureFacts(t)
	claude, ok := facts.LookupComm("claude")
	if !ok {
		t.Fatal("claude missing")
	}
	if claude.Events.Payload.ChatField != "session_id" {
		t.Errorf("claude chat field = %q", claude.Events.Payload.ChatField)
	}
	if !reflect.DeepEqual(claude.Events.Payload.MidTurnSources, []string{"compact"}) {
		t.Errorf("claude mid-turn sources = %v", claude.Events.Payload.MidTurnSources)
	}
	agy, ok := facts.LookupComm("agy")
	if !ok {
		t.Fatal("agy missing")
	}
	if agy.Events.Payload.ChatField != "conversationId" || agy.Events.Payload.IdleField != "fullyIdle" {
		t.Errorf("agy payload = %+v", agy.Events.Payload)
	}
}

func TestLoadRefusesCacheV1AndRefetches(t *testing.T) {
	isolateState(t)
	_, log := testutil.GigOnPath(t, testutil.GigStub{})
	id, err := CurrentIdentity()
	if err != nil {
		t.Fatalf("CurrentIdentity: %v", err)
	}
	path, err := CachePath()
	if err != nil {
		t.Fatalf("CachePath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	empty := []CLI{}
	old, _ := json.Marshal(cacheDoc{Cache: 1, Gig: id, CLIs: &empty})
	if err := os.WriteFile(path, old, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCache(); !errors.Is(err, ErrCacheUnusable) {
		t.Fatalf("ReadCache on a v1 document = %v, want ErrCacheUnusable", err)
	}

	before := len(testutil.ReadGigCalls(t, log))
	facts, err := Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(facts.CLIs) != 7 {
		t.Fatalf("CLIs after refetch = %d, want 7", len(facts.CLIs))
	}
	if after := len(testutil.ReadGigCalls(t, log)); after != before+1 {
		t.Errorf("v1 cache did not trigger a gig read: %d → %d", before, after)
	}
	if cached, err := ReadCache(); err != nil || len(cached.CLIs) != 7 {
		t.Errorf("rewritten cache = %d CLIs, %v", len(cached.CLIs), err)
	}
}

func TestEventsInstallArgv(t *testing.T) {
	_, log := testutil.GigOnPath(t, testutil.GigStub{})

	res, err := EventsInstall(context.Background(), "/usr/bin/rk", true, nil)
	if err != nil {
		t.Fatalf("EventsInstall: %v", err)
	}
	want := []string{
		"events", "install", "--by", "hexokit", "--json", "--dry-run", "--",
		"/usr/bin/rk", "agent", "hook", "--agent", "{cli}",
		"--chat-field={chat_field}", "--mid-turn-sources={mid_turn_sources}",
		"--idle-field={idle_field}", "--hook-format=" + HookFormat, "{moment}",
	}
	calls := testutil.ReadGigCalls(t, log)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, want) {
		t.Fatalf("argv = %#v, want %#v", calls[0].Argv, want)
	}
	if !res.DryRun || len(res.CLIs) == 0 {
		t.Errorf("result = %+v", res)
	}
	if got := res.CLIs[0].Action; got != EventWouldWrite {
		t.Errorf("dry-run action = %q, want would-write", got)
	}
}

func TestEventsRemoveArgv(t *testing.T) {
	_, log := testutil.GigOnPath(t, testutil.GigStub{})
	res, err := EventsRemove(context.Background(), true, nil)
	if err != nil {
		t.Fatalf("EventsRemove: %v", err)
	}
	want := []string{"events", "rm", "--by", "hexokit", "--json", "--dry-run"}
	calls := testutil.ReadGigCalls(t, log)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, want) {
		t.Fatalf("argv = %#v, want %#v", calls[0].Argv, want)
	}
	if len(res.CLIs) == 0 {
		t.Error("rm result carried no rows")
	}
}

func TestEventsInstallParsesFailedRowOnExitOne(t *testing.T) {
	stub := testutil.GigStub{
		EventsInstall:     testutil.GigResult(map[string]any{"by": "hexokit", "clis": []map[string]any{{"cli": "claude", "action": "failed", "error": "unreadable"}}}),
		EventsInstallExit: 1,
	}
	testutil.GigOnPath(t, stub)
	res, err := EventsInstall(context.Background(), "/usr/bin/rk", false, nil)
	if err != nil {
		t.Fatalf("EventsInstall on exit 1: %v", err)
	}
	if len(res.CLIs) != 1 || !res.CLIs[0].Action.Failed() {
		t.Fatalf("rows = %+v", res.CLIs)
	}
}

func TestEventsInstallErrorEnvelopeIsRefusal(t *testing.T) {
	stub := testutil.GigStub{
		EventsInstall:     testutil.GigRefusal("operational", "no config home"),
		EventsInstallExit: 1,
	}
	testutil.GigOnPath(t, stub)
	_, err := EventsInstall(context.Background(), "/usr/bin/rk", false, nil)
	var refused *gigsettings.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("error = %v, want RefusedError", err)
	}
}

func TestEventsStatusParsesExitOneRows(t *testing.T) {
	stale := false
	stub := testutil.GigStub{
		EventsStatus: testutil.GigResult([]map[string]any{{
			"cli": "claude", "tool": "hexokit", "path": "/home/u/.claude/settings.json",
			"present": true, "current": false, "runnable": &stale, "detail": "entries differ",
		}}),
		EventsStatusExit: 1,
	}
	testutil.GigOnPath(t, stub)
	rows, err := EventsStatus(context.Background())
	if err != nil {
		t.Fatalf("EventsStatus on exit 1: %v", err)
	}
	if len(rows) != 1 || rows[0].Current || rows[0].Runnable == nil || *rows[0].Runnable {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestEventsInstallMissingGig(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := EventsInstall(context.Background(), "/usr/bin/rk", false, nil)
	if !errors.Is(err, gigsettings.ErrNotInstalled) {
		t.Fatalf("error = %v, want ErrNotInstalled", err)
	}
}

func TestEventsInstallSurfacesRecordError(t *testing.T) {
	stub := testutil.GigStub{
		EventsInstall: testutil.GigResult(map[string]any{
			"by": "hexokit", "record": "/home/u/.config/gig/events.d/hexokit.yaml",
			"record_error": "events.d is read-only",
			"clis":         []map[string]any{{"cli": "claude", "path": "/x", "action": "written"}},
		}),
		EventsInstallExit: 1,
	}
	testutil.GigOnPath(t, stub)
	res, err := EventsInstall(context.Background(), "/usr/bin/rk", false, nil)
	if err == nil || !strings.Contains(err.Error(), "events.d is read-only") {
		t.Fatalf("error = %v, want the registration failure", err)
	}
	if len(res.CLIs) != 1 || res.CLIs[0].Action != EventWritten {
		t.Errorf("rows lost with the error: %+v", res.CLIs)
	}
}

func TestEventsInstallMissingGigCarriesTheHint(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := EventsInstall(context.Background(), "/usr/bin/rk", false, nil)
	if !errors.Is(err, gigsettings.ErrNotInstalled) {
		t.Fatalf("error = %v, want errors.Is ErrNotInstalled", err)
	}
	if !strings.Contains(err.Error(), "shll install") {
		t.Fatalf("error = %v, want the install hint", err)
	}
}

func TestEventsInstallPassesExplicitCLIList(t *testing.T) {
	_, log := testutil.GigOnPath(t, testutil.GigStub{})
	if _, err := EventsInstall(context.Background(), "/usr/bin/rk", false, []string{"codex", "kimi"}); err != nil {
		t.Fatalf("EventsInstall: %v", err)
	}
	want := []string{
		"events", "install", "--by", "hexokit", "--cli", "codex", "--cli", "kimi", "--json", "--",
		"/usr/bin/rk", "agent", "hook", "--agent", "{cli}",
		"--chat-field={chat_field}", "--mid-turn-sources={mid_turn_sources}",
		"--idle-field={idle_field}", "--hook-format=" + HookFormat, "{moment}",
	}
	calls := testutil.ReadGigCalls(t, log)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, want) {
		t.Fatalf("argv = %#v, want %#v", calls[0].Argv, want)
	}
}

func TestHooksStatusDecodesV07ObjectAndLegacyArray(t *testing.T) {
	t.Run("v0.7 object on exit 1", func(t *testing.T) {
		runnable := true
		stub := testutil.GigStub{
			EventsStatus: testutil.GigResult(map[string]any{
				"clis": []map[string]any{{
					"cli": "claude", "tool": "gig", "path": "/home/u/.claude/settings.json",
					"present": true, "current": false, "runnable": &runnable, "detail": "stale",
				}},
				"subscribers": []map[string]any{{
					"tool": "hexokit", "argv": []string{"/usr/bin/xk", "agent", "hook", "--gig-event"},
					"moments": []string{}, "clis": []string{}, "runnable": true, "detail": "",
				}},
			}),
			EventsStatusExit: 1,
		}
		_, log := testutil.GigOnPath(t, stub)
		res, err := HooksStatus(context.Background())
		if err != nil {
			t.Fatalf("HooksStatus: %v", err)
		}
		calls := testutil.ReadGigCalls(t, log)
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, []string{"hooks", "status", "--json"}) {
			t.Fatalf("argv = %+v", calls)
		}
		if len(res.CLIs) != 1 || res.CLIs[0].Tool != RelayToolName || res.CLIs[0].Current {
			t.Fatalf("CLIs = %+v", res.CLIs)
		}
		if len(res.Subscribers) != 1 || res.Subscribers[0].Tool != ToolName || !res.Subscribers[0].Runnable || !reflect.DeepEqual(res.Subscribers[0].Argv, RelayHookArgv("/usr/bin/xk")) {
			t.Fatalf("Subscribers = %+v", res.Subscribers)
		}
		rows, err := EventsStatus(context.Background())
		if err != nil || len(rows) != 1 || rows[0].CLI != "claude" {
			t.Fatalf("EventsStatus = %+v, %v", rows, err)
		}
	})

	t.Run("v0.6 array fallback", func(t *testing.T) {
		stub := testutil.GigStub{
			EventsStatus: testutil.GigResult([]map[string]any{{
				"cli": "claude", "tool": "hexokit", "path": "/home/u/.claude/settings.json",
				"present": true, "current": true, "runnable": true, "detail": "",
			}}),
		}
		testutil.GigOnPath(t, stub)
		res, err := HooksStatus(context.Background())
		if err != nil {
			t.Fatalf("HooksStatus legacy array: %v", err)
		}
		if len(res.CLIs) != 1 || res.CLIs[0].Tool != "hexokit" || len(res.Subscribers) != 0 {
			t.Fatalf("res = %+v", res)
		}
	})

	t.Run("null result is UnavailableError", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{EventsStatus: `{"schema":1,"result":null}`})
		_, err := HooksStatus(context.Background())
		var unavail *gigsettings.UnavailableError
		if !errors.As(err, &unavail) {
			t.Fatalf("error = %v, want UnavailableError", err)
		}
	})

	t.Run("error envelope is RefusedError", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{
			EventsStatus:     testutil.GigRefusal("operational", "status refused"),
			EventsStatusExit: 1,
		})
		_, err := HooksStatus(context.Background())
		var refused *gigsettings.RefusedError
		if !errors.As(err, &refused) {
			t.Fatalf("error = %v, want RefusedError", err)
		}
	})
}

func TestHooksInstallRelayArgvAndAdopted(t *testing.T) {
	_, log := testutil.GigOnPath(t, testutil.GigStub{})
	res, err := HooksInstallRelay(context.Background(), []string{ToolName}, true, []string{"claude"})
	if err != nil {
		t.Fatalf("HooksInstallRelay: %v", err)
	}
	want := []string{"hooks", "install", "--adopt", "hexokit", "--cli", "claude", "--json", "--dry-run"}
	calls := testutil.ReadGigCalls(t, log)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, want) {
		t.Fatalf("argv = %#v, want %#v", calls[0].Argv, want)
	}
	if res.By != RelayToolName || !reflect.DeepEqual(res.Adopted, []string{ToolName}) || !res.DryRun {
		t.Fatalf("result = %+v", res)
	}
}

func TestHooksSubscribeAndUnsubscribe(t *testing.T) {
	_, log := testutil.GigOnPath(t, testutil.GigStub{})
	sub, err := HooksSubscribe(context.Background(), ToolName, RelayHookArgv("/usr/bin/xk"))
	if err != nil {
		t.Fatalf("HooksSubscribe: %v", err)
	}
	if sub.By != ToolName || !sub.HooksInstalled || !reflect.DeepEqual(sub.Argv, RelayHookArgv("/usr/bin/xk")) {
		t.Fatalf("sub = %+v", sub)
	}
	unsub, err := HooksUnsubscribe(context.Background(), ToolName)
	if err != nil {
		t.Fatalf("HooksUnsubscribe: %v", err)
	}
	if unsub.By != ToolName || !unsub.Removed {
		t.Fatalf("unsub = %+v", unsub)
	}
	calls := testutil.ReadGigCalls(t, log)
	wantSub := []string{"hooks", "subscribe", "--by", "hexokit", "--json", "--", "/usr/bin/xk", "agent", "hook", "--gig-event"}
	wantUnsub := []string{"hooks", "unsubscribe", "--by", "hexokit", "--json"}
	if len(calls) != 2 || !reflect.DeepEqual(calls[0].Argv, wantSub) || !reflect.DeepEqual(calls[1].Argv, wantUnsub) {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestHooksUnsubscribeNotSubscribedIsRefusedError(t *testing.T) {
	testutil.GigOnPath(t, testutil.GigStub{
		HooksUnsubscribe:     testutil.GigRefusal("operational", `subscriber "hexokit" is not subscribed`),
		HooksUnsubscribeExit: 1,
	})
	_, err := HooksUnsubscribe(context.Background(), ToolName)
	var refused *gigsettings.RefusedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, "not subscribed") {
		t.Fatalf("error = %v, want RefusedError naming not subscribed", err)
	}
}
