package operatorloop

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHostCursorRoundTripAndCorruptRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operator", "host-cursor.yaml")
	if _, ok := ReadHostCursor(path); ok {
		t.Fatal("absent cursor must return false")
	}

	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	_, c1 := EvaluateAgentWakeEdges(
		HostCursor{},
		[]string{"ws1"},
		map[string]map[string]string{"ws1": {"%1": "active"}},
		nil,
		nil,
		DefaultWakeDebounce,
		now,
	)
	if err := WriteHostCursor(path, c1); err != nil {
		t.Fatal(err)
	}
	loaded, ok := ReadHostCursor(path)
	if !ok || loaded.Workspaces["ws1"].Fingerprint != "%1=active\n" {
		t.Fatalf("loaded cursor = (%+v, %v)", loaded, ok)
	}

	if err := os.WriteFile(path, []byte(":::bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadHostCursor(path); ok {
		t.Fatal("corrupt cursor must return false")
	}
}

func TestEvaluateAgentWakeEdgesDebounceAndRunPaneExclusion(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	// Cold start seeds cursor without firing.
	woken, cur := EvaluateAgentWakeEdges(
		HostCursor{},
		[]string{"ws1"},
		map[string]map[string]string{"ws1": {"%1": "active", "%9": "active"}},
		map[string]map[string]bool{"ws1": {"%9": true}},
		nil,
		DefaultWakeDebounce,
		now,
	)
	if len(woken) != 0 {
		t.Fatalf("cold start woken = %+v, want empty", woken)
	}

	// Excluded run pane %9 going idle must NOT wake ws1.
	woken, cur = EvaluateAgentWakeEdges(
		cur,
		[]string{"ws1"},
		map[string]map[string]string{"ws1": {"%1": "active", "%9": "idle"}},
		map[string]map[string]bool{"ws1": {"%9": true}},
		map[string]time.Time{"ws1": now.Add(-10 * time.Second)},
		DefaultWakeDebounce,
		now.Add(10*time.Second),
	)
	if woken["ws1"] {
		t.Fatal("excluded run pane should not wake ws1")
	}

	// %1 going waiting inside debounce holds without firing.
	woken, cur = EvaluateAgentWakeEdges(
		cur,
		[]string{"ws1"},
		map[string]map[string]string{"ws1": {"%1": "waiting"}},
		nil,
		map[string]time.Time{"ws1": now},
		DefaultWakeDebounce,
		now.Add(20*time.Second),
	)
	if woken["ws1"] {
		t.Fatal("should be debounced inside 60s")
	}

	// Past 60s debounce, fires and advances cursor.
	woken, _ = EvaluateAgentWakeEdges(
		cur,
		[]string{"ws1"},
		map[string]map[string]string{"ws1": {"%1": "waiting"}},
		nil,
		map[string]time.Time{"ws1": now},
		DefaultWakeDebounce,
		now.Add(65*time.Second),
	)
	if !woken["ws1"] {
		t.Fatal("expected wake after debounce")
	}
}
