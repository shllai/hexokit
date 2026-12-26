package main

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func runSweep(t *testing.T, input string) string {
	t.Helper()
	var out bytes.Buffer
	s := newSweep(clearSlug, "work-ws", strings.NewReader(input), newSinkWriters(&out, &out))
	if err := s.run(context.Background()); err != nil {
		t.Fatalf("%v (%s)", err, out.String())
	}
	return out.String()
}

func wantAll(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func addGate(f *clearLinear, key string) {
	f.issues = append(f.issues, &clearIssue{key: key, kind: "gate", state: "Needs Input"})
}

func TestPlanClearAcceptSkipCustom(t *testing.T) {
	fake, cronDir := clearRig(t)
	addGate(fake, "SHL-108")
	out := runSweep(t, "a\ns\ne\nShip on Monday\n")
	wantAll(t, out,
		"[1/3] SHL-105 · DECISION · unlocks 1", "Which switching model?", "1) Ship both (recommended)", "[a] accept 1  [1-2] pick  [e] custom",
		"✓ SHL-105 Done · 2 workspaces woken", "[2/3] SHL-106 · GATE", "[3/3] SHL-108",
		"2 answered (SHL-105, SHL-108) · 1 skipped (SHL-106)")
	if !slices.Equal(fake.writes, []string{"comment", "map", "state", "comment", "state"}) {
		t.Fatalf("writes = %v", fake.writes)
	}
	if got := fake.find("SHL-108").comments[0]; !strings.Contains(got, "- **Outcome:** Ship on Monday") {
		t.Fatalf("comment = %q", got)
	}
	if len(woken(t, cronDir)) != 2 || strings.ContainsRune(out, '\x1b') {
		t.Fatalf("woken = %v out = %q", woken(t, cronDir), out)
	}
}

func TestPlanClearGoesOnAfterAFailedWrite(t *testing.T) {
	fake, _ := clearRig(t)
	fake.fail["comment"] = true
	out := runSweep(t, "2\n1\n")
	wantAll(t, out, "✗ SHL-105:", "comment refused", "✓ SHL-106 Done", "1 answered (SHL-106) · 1 failed (SHL-105)")
}

func TestPlanClearDropsWhatWasClearedElsewhere(t *testing.T) {
	fake, _ := clearRig(t)
	var out bytes.Buffer
	// The gate is answered elsewhere while the first card is on screen, and a
	// new one appears.
	input := &stepReader{steps: []func() string{func() string {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.find("SHL-106").state = "Done"
		addGate(fake, "SHL-109")
		return "s\n"
	}, func() string { return "s\n" }}}
	s := newSweep(clearSlug, "work-ws", input, newSinkWriters(&out, &out))
	if err := s.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantAll(t, out.String(), "[2/2] SHL-109", "2 skipped (SHL-105, SHL-109)")
	if strings.Contains(out.String(), "] SHL-106 ·") {
		t.Fatalf("a cleared card was offered:\n%s", out.String())
	}
}

// stepReader hands out one scripted line per read.
type stepReader struct{ steps []func() string }

func (r *stepReader) Read(p []byte) (int, error) {
	if len(r.steps) == 0 {
		return 0, context.Canceled
	}
	line := r.steps[0]()
	r.steps = r.steps[1:]
	return copy(p, line), nil
}

func TestPlanClearCancelNeedsConfirmation(t *testing.T) {
	fake, _ := clearRig(t)
	fake.issues = append(fake.issues, &clearIssue{key: "SHL-110", kind: "build", state: "Needs Input"})
	// Decision and gate offer no bare [x] cancel, so their "x" asks again;
	// stuck_agent SHL-110 offers [x] cancel with [y/N] confirmation.
	out := runSweep(t, "x\ns\nx\ns\nx\nn\nx\ny\n")
	wantAll(t, out, "Cancel SHL-110 in Linear? [y/N]", "✓ SHL-110 Canceled", "1 cancelled (SHL-110) · 2 skipped (SHL-105, SHL-106)")
	if strings.Contains(out, "Cancel SHL-105") || strings.Contains(out, "Cancel SHL-106") {
		t.Fatalf("cancel offered on a decision or gate:\n%s", out)
	}
	if fake.find("SHL-110").state != "Canceled" || !slices.Equal(fake.writes, []string{"state"}) {
		t.Fatalf("state = %s writes = %v", fake.find("SHL-110").state, fake.writes)
	}
}

func TestPlanClearRejectsGateWithReason(t *testing.T) {
	fake, _ := clearRig(t)
	out := runSweep(t, "s\nd\n\nd\nScope exceeds Q1 budget\n")
	wantAll(t, out, "[d] reject", "reject reason > ", "✓ SHL-106 Canceled", "1 rejected (SHL-106) · 1 skipped (SHL-105)")
	if fake.find("SHL-106").state != "Canceled" || !slices.Equal(fake.writes, []string{"comment", "state"}) {
		t.Fatalf("state = %s writes = %v", fake.find("SHL-106").state, fake.writes)
	}
	if !strings.Contains(fake.find("SHL-106").comments[0], "- **Rejected:** Scope exceeds Q1 budget") {
		t.Fatalf("comments = %v", fake.find("SHL-106").comments)
	}
}

func TestPlanClearEndOfInputAndUnofferedChoices(t *testing.T) {
	fake, _ := clearRig(t)
	out := runSweep(t, "r\n7\n\nc\n")
	wantAll(t, out, "needs a running HexoKit daemon", "nothing cleared")
	if strings.Count(out, "[s] skip") != 5 || len(fake.writes) != 0 {
		t.Fatalf("writes = %v out:\n%s", fake.writes, out)
	}
}

func TestPlanClearNeedsATerminal(t *testing.T) {
	clearRig(t)
	_, err := runPlanCLI(t, "a\n", "clear")
	if err == nil || exitCode(err) != exitUsage {
		t.Fatalf("err = %v", err)
	}
	wantAll(t, err.Error(), "inbox --json", "answer")
}

func TestPlanClearRetriesAStuckAgent(t *testing.T) {
	fake, _ := clearRig(t)
	fake.issues = append(fake.issues, &clearIssue{key: "SHL-110", kind: "build", state: "Needs Input"})
	out := runSweep(t, "s\ns\nr\n")
	wantAll(t, out, "[3/3] SHL-110", "[r] retry", "✓ SHL-110 Ready", "1 retried (SHL-110)")
	if fake.find("SHL-110").state != "Ready" || !slices.Equal(fake.writes, []string{"state"}) {
		t.Fatalf("state = %s writes = %v", fake.find("SHL-110").state, fake.writes)
	}
}

func TestPlanClearChartsInATab(t *testing.T) {
	fake, _ := clearRig(t)
	var charted []string
	useDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		charted = append(charted, r.URL.Path)
		if !strings.HasSuffix(r.URL.Path, "/chart") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"server":"work-ws","session":"hexokit","window_id":"@7","created":true}`))
	})
	out := runSweep(t, "c\ns\n")
	wantAll(t, out, "✓ SHL-105 in a tab: ", "/work-ws/7", "1 charted (SHL-105)", "1 skipped (SHL-106)")
	if len(charted) != 1 || len(fake.writes) != 0 {
		t.Fatalf("requests = %v writes = %v", charted, fake.writes)
	}
}
