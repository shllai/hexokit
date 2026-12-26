package operator

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	briefFixturePath = "testdata/brief_state.yaml"
	briefGoldenPath  = "testdata/brief_golden.md"
	updateGoldenEnv  = "UPDATE_GOLDEN"
)

var briefTestNow = time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

var briefSectionHeadings = []string{
	"# Operator run brief",
	"## What changed",
	"## Affected items",
	"## Other tracked items",
	"## Rules",
	"## Exit contract",
}

func fixtureState(t *testing.T) *State {
	t.Helper()
	st, err := Load(briefFixturePath)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func renderFixture(t *testing.T, changed ...ChangedItem) string {
	t.Helper()
	return RenderBrief(BriefInput{State: fixtureState(t), Server: "work", Now: briefTestNow, Changed: changed})
}

func briefTestWatch(id string, kind WatchKind) Watch {
	w := Watch{
		ID: id, Workspace: "work", Kind: kind, Probe: ProbeSpec{Mode: watchKinds[kind].defaultProbe},
		AddedAt: briefTestNow.Format(time.RFC3339),
	}
	normalizeWatch(&w)
	return w
}

func briefTestNotes(n, runes int) []Note {
	notes := make([]Note, n)
	for i := range notes {
		notes[i] = Note{
			At: briefTestNow.Add(time.Duration(i) * time.Minute).Format(time.RFC3339), By: ByRun,
			Text: fmt.Sprintf("note-%02d ", i) + strings.Repeat("x", runes),
		}
	}
	return notes
}

func sectionBody(t *testing.T, brief, heading string) string {
	t.Helper()
	start := strings.Index(brief, "\n"+heading+"\n")
	if start < 0 {
		t.Fatalf("heading %q missing", heading)
	}
	body := brief[start+len(heading)+2:]
	for level, _, _ := strings.Cut(heading, " "); len(level) >= 2; level = level[1:] {
		if end := strings.Index(body, "\n"+level+" "); end >= 0 {
			body = body[:end]
		}
	}
	return body
}

func TestRenderBrief_SectionsOnceInOrder(t *testing.T) {
	out := renderFixture(t, ChangedItem{ID: "pr-1", Reasons: []string{"state: OPEN → MERGED"}})
	pos := -1
	for _, h := range briefSectionHeadings {
		if n := len(regexp.MustCompile("(?m)^"+regexp.QuoteMeta(h)+"$").FindAllString(out, -1)); n != 1 {
			t.Errorf("heading %q appears %d times, want 1", h, n)
		}
		i := strings.Index(out, h+"\n")
		if i <= pos {
			t.Errorf("heading %q out of order", h)
		}
		pos = i
	}
	for _, want := range []string{"- server: work", "- rendered: 2026-11-11T12:00:00Z", briefRoleLine} {
		if !strings.Contains(out, want) {
			t.Errorf("header missing %q", want)
		}
	}
}

func TestRenderBrief_WhatChangedRows(t *testing.T) {
	out := renderFixture(t,
		ChangedItem{ID: "pr-1", Reasons: []string{"merged", "ci-green"}},
		ChangedItem{ID: "w-2", Reasons: []string{"agent_state active→idle"}},
		ChangedItem{ID: "zzz"},
		ChangedItem{ID: "remember"},
	)
	body := sectionBody(t, out, "## What changed")
	for _, want := range []string{
		"- pr-1 · github-pr · merged; ci-green\n",
		"- w-2 · attempt · agent_state active→idle\n",
		"- zzz · gone\n",
		"- remember · note · " + briefNoReasons + "\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("What changed missing %q in:\n%s", want, body)
		}
	}
}

func TestRenderBrief_EmptyChangedList(t *testing.T) {
	out := renderFixture(t)
	if body := sectionBody(t, out, "## What changed"); !strings.Contains(body, briefNoChangedLine) {
		t.Errorf("What changed = %q, want the %q line", body, briefNoChangedLine)
	}
	if body := sectionBody(t, out, "## Affected items"); !strings.Contains(body, "none") {
		t.Errorf("Affected items = %q, want none", body)
	}
}

func TestRenderBrief_AffectedBlockDetail(t *testing.T) {
	out := renderFixture(t, ChangedItem{ID: "pr-1"})
	affected := sectionBody(t, out, "## Affected items")
	for _, want := range []string{
		"- state: watching",
		"- workspace: work",
		"- probe: shell",
		"- check_every: 5m",
		`- done_when: state == "MERGED"`,
		"- then: arm next",
		`- scope: pr: 1, repo: "/src/app"` + "\n",
		`- last: mergeable: "MERGEABLE", mergedAt: null, state: "OPEN"`,
		"  - 2026-11-10T09:00:00Z · chat · hold this until the design review lands",
	} {
		if !strings.Contains(affected, want) {
			t.Errorf("block missing %q in:\n%s", want, affected)
		}
	}
}

func TestRenderBrief_MemoRendersOnItsOwnLine(t *testing.T) {
	st := fixtureState(t)
	idx := indexOfWatch(st.Watches, "pr-1")
	st.Watches[idx].Scope = mergeScope(st.Watches[idx].Scope, map[string]interface{}{ScopeMemo: map[string]interface{}{"why": "waiting on design", "owner": "sam"}})
	out := RenderBrief(BriefInput{State: st, Server: "work", Now: briefTestNow, Changed: []ChangedItem{{ID: "pr-1"}}})
	affected := sectionBody(t, out, "## Affected items")
	for _, want := range []string{
		`- scope: pr: 1, repo: "/src/app"` + "\n",
		`- memo: owner: "sam", why: "waiting on design"` + "\n",
	} {
		if !strings.Contains(affected, want) {
			t.Errorf("block missing %q in:\n%s", want, affected)
		}
	}
}

func TestRenderBrief_OtherItemsAreOneLiners(t *testing.T) {
	out := renderFixture(t, ChangedItem{ID: "pr-1"})
	others := sectionBody(t, out, "## Other tracked items")
	if strings.Count(others, "- w-2 · attempt · pending\n") != 1 {
		t.Errorf("Other tracked items missing w-2 once:\n%s", others)
	}
	// Host-wide watches (workspace: "") must be excluded from workspace briefs.
	if strings.Contains(others, "remember") {
		t.Errorf("host-wide watch must not appear in workspace brief Other tracked items:\n%s", others)
	}
	if strings.Contains(others, "pr-1") {
		t.Errorf("affected items must not repeat under Other tracked items:\n%s", others)
	}
}

func TestRenderBrief_NotesCap(t *testing.T) {
	a := briefTestWatch("a", WatchKindNote)
	a.Notes = briefTestNotes(14, 5)
	out := RenderBrief(BriefInput{
		State: &State{Watches: []Watch{a}}, Server: "work", Now: briefTestNow, Changed: []ChangedItem{{ID: "a"}},
	})
	affected := sectionBody(t, out, "## Affected items")
	if !strings.Contains(affected, "(+4 earlier notes)") {
		t.Errorf("missing earlier-notes line:\n%s", affected)
	}
	for i := 0; i < 14; i++ {
		present := strings.Contains(affected, fmt.Sprintf("note-%02d ", i))
		if want := i >= 4; present != want {
			t.Errorf("note-%02d present=%v, want %v", i, present, want)
		}
	}
}

func TestRenderBrief_NotesCapKeepsOlderUserAndChatNotes(t *testing.T) {
	a := briefTestWatch("a", WatchKindNote)
	a.Notes = briefTestNotes(14, 5)
	a.Notes[0].By = ByUser
	a.Notes[1].By = ByChat
	out := RenderBrief(BriefInput{
		State: &State{Watches: []Watch{a}}, Server: "work", Now: briefTestNow, Changed: []ChangedItem{{ID: "a"}},
	})
	affected := sectionBody(t, out, "## Affected items")
	if !strings.Contains(affected, "(+2 earlier notes)") {
		t.Errorf("earlier-notes line must count only the omitted notes:\n%s", affected)
	}
	for i := 0; i < 14; i++ {
		at := strings.Index(affected, fmt.Sprintf("note-%02d ", i))
		if want := i < 2 || i >= 4; (at >= 0) != want {
			t.Errorf("note-%02d present=%v, want %v", i, at >= 0, want)
		}
	}
}

func TestRenderBrief_SizeCapDropsOthersAndTrimsNotes(t *testing.T) {
	hub := briefTestWatch("hub", WatchKindNote)
	hub.Notes = briefTestNotes(10, 5)
	watches := []Watch{hub}
	changed := []ChangedItem{{ID: "hub"}}
	for i := 0; i < 60; i++ {
		w := briefTestWatch(fmt.Sprintf("dep-%02d", i), WatchKindNote)
		w.Notes = briefTestNotes(10, 800)
		watches = append(watches, w)
		changed = append(changed, ChangedItem{ID: w.ID})
	}
	for i := 0; i < 300; i++ {
		watches = append(watches, briefTestWatch(fmt.Sprintf("other-%03d", i), WatchKindNote))
	}
	out := RenderBrief(BriefInput{
		State: &State{Watches: watches}, Server: "work", Now: briefTestNow, Changed: changed,
	})
	if len(out) > BriefSizeCap {
		t.Fatalf("brief is %d bytes, over the %d cap", len(out), BriefSizeCap)
	}
	if !strings.HasSuffix(out, BriefTruncationMarker+"\n") {
		t.Error("brief does not end with the truncation marker")
	}
	if strings.Contains(out, "other-001") {
		t.Error("other-items lines should be gone")
	}
}

func TestRenderBrief_Deterministic(t *testing.T) {
	in := BriefInput{
		State: fixtureState(t), Server: "work", Now: briefTestNow,
		Changed: []ChangedItem{{ID: "pr-1", Reasons: []string{"state: OPEN → MERGED"}}, {ID: "zzz"}},
	}
	first := RenderBrief(in)
	if second := RenderBrief(in); first != second {
		t.Fatal("two renders of the same input differ")
	}
	if os.Getenv(updateGoldenEnv) != "" {
		if err := os.WriteFile(briefGoldenPath, []byte(first), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	golden, err := os.ReadFile(briefGoldenPath)
	if err != nil {
		t.Fatalf("%v (set %s=1 to write it)", err, updateGoldenEnv)
	}
	if first != string(golden) {
		t.Errorf("brief differs from %s (set %s=1 to regenerate after an intended change)", briefGoldenPath, updateGoldenEnv)
	}
}

func TestRenderBrief_WritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.yaml")
	raw, err := os.ReadFile(briefFixturePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	RenderBrief(BriefInput{State: st, Server: "work", Now: briefTestNow, Changed: []ChangedItem{{ID: "pr-1"}}})
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(raw) {
		t.Error("rendering changed the state file")
	}
}

func TestRenderBrief_NilStateIsEmptyLedger(t *testing.T) {
	out := RenderBrief(BriefInput{Now: briefTestNow, Changed: []ChangedItem{{ID: "a"}}})
	if !strings.Contains(out, "- a · gone\n") || !strings.Contains(out, "- server: host") || !strings.Contains(out, "-L default") {
		t.Errorf("nil state should render a host-scoped empty ledger:\n%s", out[:240])
	}
}

func TestRenderBrief_AttemptQueueLineAndInlinePR(t *testing.T) {
	stop := "hydrate"
	falseVal := false
	trueVal := true
	st := &State{
		Attempts: []Attempt{
			{ID: "q1", Workspace: "work", Task: `say "hi"`, MergeMode: "stacked-prs", Escalated: map[string]interface{}{}},
			{ID: "q2", Workspace: "work", Change: "261117-ab12-x", StopStage: stop, Escalated: map[string]interface{}{}},
			{ID: "q3", Workspace: "work", Task: "bump deps", MergeMode: "merge-auto", Plain: true, Base: "eng-v2", AutoMerge: &trueVal, Escalated: map[string]interface{}{}, PR: &AttemptPR{Number: 41, RepoNWO: "shllai/hexokit", Then: "merge-auto", Last: map[string]interface{}{"state": "OPEN"}}},
			{ID: "q4", Workspace: "work", Change: "261226-shl-15", MergeMode: "merge-auto", AutoMerge: &falseVal, Escalated: map[string]interface{}{}},
		},
		Watches: []Watch{briefTestWatch("plain", WatchKindNote)},
	}
	out := RenderBrief(BriefInput{
		State: st, Server: "work", Now: briefTestNow,
		Changed: []ChangedItem{{ID: "q1"}, {ID: "q2"}, {ID: "q3"}, {ID: "q4"}, {ID: "plain"}},
	})
	for _, want := range []string{
		"- queue: mode merge-auto; stop_stage null; plain; base eng-v2; task \"bump deps\"; auto_merge true\n",
		"- pr: #41 (shllai/hexokit)\n",
		"### q1 (attempt)\n\n- queue: mode stacked-prs; stop_stage null; task \"say \\\"hi\\\"\"; auto_merge false\n- state:",
		"### q2 (attempt)\n\n- queue: mode cherry-pick-ladder; stop_stage hydrate; change 261117-ab12-x; auto_merge false\n- state:",
		"### q4 (attempt)\n\n- queue: mode merge-auto; stop_stage null; change 261226-shl-15; auto_merge false\n- state:",
		"### plain (note)\n\n- state:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("brief missing %q", want)
		}
	}
}

func TestRenderBrief_PaneTabURL(t *testing.T) {
	liveAttempt := Attempt{ID: "a-live", Workspace: "work", Pane: "%7", Repo: "/src/app", Escalated: map[string]interface{}{}}
	scopeWin := briefTestWatch("w-scope", WatchKindPane)
	scopeWin.Scope = map[string]interface{}{"pane": "%8", "window": "@21"}
	badWin := briefTestWatch("w-bad", WatchKindPane)
	badWin.Scope = map[string]interface{}{"pane": "%9", "window": "not-a-window"}
	prWatch := briefTestWatch("pr-1", WatchKindGitHubPR)
	prWatch.Scope = map[string]interface{}{"repo": "/src/app", "pr": 1}

	st := &State{Attempts: []Attempt{liveAttempt}, Watches: []Watch{scopeWin, badWin, prWatch}}
	changed := []ChangedItem{{ID: "a-live", Reasons: []string{"agent_state active→waiting"}}, {ID: "w-scope"}, {ID: "w-bad"}, {ID: "pr-1"}}

	out := RenderBrief(BriefInput{
		State:           st,
		Server:          "work",
		Now:             briefTestNow,
		Changed:         changed,
		CanonicalOrigin: "https://hk-loom2.tail1234.ts.net/",
		PaneWindows:     map[string]string{"%7": "@12"},
	})
	whatChanged := sectionBody(t, out, "## What changed")
	for _, want := range []string{
		"- a-live · attempt · agent_state active→waiting · https://hk-loom2.tail1234.ts.net/work/12\n",
		"- w-scope · pane · no reason given · https://hk-loom2.tail1234.ts.net/work/21\n",
	} {
		if !strings.Contains(whatChanged, want) {
			t.Errorf("What changed missing inline tab_url %q:\n%s", want, whatChanged)
		}
	}
	for _, want := range []string{
		"- tab_url: https://hk-loom2.tail1234.ts.net/work/12",
		"- tab_url: https://hk-loom2.tail1234.ts.net/work/21",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("brief missing %q", want)
		}
	}
}

func TestRenderBrief_NarrowWorkspaceAndHostScope(t *testing.T) {
	hostWatch := briefTestWatch("pr-host", WatchKindGitHubPR)
	hostWatch.Workspace = ""
	ws2Watch := briefTestWatch("pr-ws2", WatchKindGitHubPR)
	ws2Watch.Workspace = "ws2"
	ws1Attempt := Attempt{ID: "a-ws1", Workspace: "ws1", Escalated: map[string]interface{}{}}
	ws2Attempt := Attempt{ID: "a-ws2", Workspace: "ws2", Escalated: map[string]interface{}{}}
	st := &State{
		Attempts: []Attempt{ws1Attempt, ws2Attempt},
		Watches:  []Watch{hostWatch, ws2Watch},
	}

	ws1Brief := RenderBrief(BriefInput{
		State: st, Server: "ws1", Now: briefTestNow, Changed: []ChangedItem{{ID: "a-ws1"}},
	})
	if strings.Contains(ws1Brief, "a-ws2") || strings.Contains(ws1Brief, "pr-ws2") || strings.Contains(ws1Brief, "pr-host") {
		t.Errorf("ws1 brief leaked other workspace or host-wide items:\n%s", ws1Brief)
	}

	hostBrief := RenderBrief(BriefInput{
		State: st, Server: HostScope, Now: briefTestNow, Changed: []ChangedItem{{ID: "pr-host"}},
	})
	for _, want := range []string{"- server: host", "-L default", "### pr-host (github-pr)"} {
		if !strings.Contains(hostBrief, want) {
			t.Errorf("host brief missing %q", want)
		}
	}
	if strings.Contains(hostBrief, "a-ws1") || strings.Contains(hostBrief, "a-ws2") || strings.Contains(hostBrief, "pr-ws2") {
		t.Errorf("host brief leaked workspace items:\n%s", hostBrief)
	}
}
