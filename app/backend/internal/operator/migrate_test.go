package operator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/cron"
)

func TestWorkspaceFromSlug_Bijection(t *testing.T) {
	cases := []struct {
		sock string
		want string
	}{
		{"", DefaultServer},
		{"/tmp/tmux-1000/default", "default"},
		{"/tmp/tmux-1001/runKit", "runKit"},
		{"/tmp/tmux-501/my-ws", "my-ws"},
		{"/tmp/tmux-501/ws_2--test", "ws_2--test"},
	}
	for _, tc := range cases {
		slug := cron.FabOperatorSlug(tc.sock)
		if got := WorkspaceFromSlug(slug); got != tc.want {
			t.Errorf("WorkspaceFromSlug(%q) [from %q] = %q, want %q", slug, tc.sock, got, tc.want)
		}
	}
	if got := WorkspaceFromSlug("default"); got != "default" {
		t.Errorf("WorkspaceFromSlug(default) = %q", got)
	}
}

func TestMigrateLegacy_MergesPairsFoldsPRAndIsIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, HostStateFileName)

	ledger1 := `last_check_at: "2026-12-26T10:00:00Z"
tracked:
  - id: plan-shl-22
    kind: pane
    probe: {mode: pane}
    depends_on: [prev]
    scope:
      pane: "%5"
      pane_pid: 4321
      stage: apply
      agent: active
      change: 261226-ki7c
      branch: plan-shl-22
      repo: /src/hexokit
    notes:
      - at: "2026-12-26T09:50:00Z"
        by: user
        text: focus on tests
    reported: ["agent:idle"]
    quiet:
      kinds: {agent_state: 1}
      keys: ["agent:idle"]
      at: "2026-12-26T09:55:00Z"
    answered_note_at: "2026-12-26T09:50:00Z"
    added_at: "2026-12-26T09:00:00Z"
    updated_at: "2026-12-26T09:55:00Z"
  - id: pr-41
    kind: github-pr
    probe:
      mode: shell
      argv: [gh, pr, view, "41", --repo, shllai/hexokit, --json, "state,mergedAt,mergeable"]
      fields: [state, mergedAt, mergeable]
    check_every: 5m
    done_when: 'state == "MERGED"'
    then: "merge-auto: ready and merge"
    scope: {pr: 41, repo: /src/hexokit, item: plan-shl-22}
    last: {state: OPEN}
    added_at: "2026-12-26T09:30:00Z"
    updated_at: "2026-12-26T09:30:00Z"
  - id: note-1
    kind: note
    probe: {mode: none}
    depends_on: [plan-shl-22]
    scope: {}
    last: {}
    notes:
      - at: "2026-12-26T09:00:00Z"
        by: user
        text: ad-hoc reminder
    added_at: "2026-12-26T09:00:00Z"
    updated_at: "2026-12-26T09:00:00Z"
  - id: lin-1
    kind: linear
    probe: {mode: agent}
    scope: {}
    last: {}
    added_at: "2026-12-26T09:00:00Z"
    updated_at: "2026-12-26T09:00:00Z"
branch_map:
  261226-ki7c: {branch: plan-shl-22, repo: /src/hexokit}
`
	engine1 := `version: 1
migrated: true
queue:
  - id: plan-shl-22
    repo: /src/hexokit
    task: build state store
    runner: fab
    deliverable: pr
    stack_strategy: none
    auto_merge: true
    merge_mode: merge-auto
    pane: "%5"
    session: hexokit
    projected: true
    pr_tracked: pr-41
    done_at: "2026-12-26T09:30:00Z"
    depends_on: [prev]
    escalated: {}
    upstream_results:
      SHL-17:
        hash: deadbeef
        summary: D2
plan_done:
  hexokit: "2026-12-26T09:40:00Z"
`
	// Second workspace with colliding ad-hoc note ID and terminal pr_tracked.
	ledger2 := `last_check_at: "2026-12-26T11:00:00Z"
tracked:
  - id: note-1
    kind: note
    probe: {mode: none}
    scope: {}
    last: {}
    notes:
      - at: "2026-12-26T10:00:00Z"
        by: user
        text: ws2 reminder
    added_at: "2026-12-26T10:00:00Z"
    updated_at: "2026-12-26T10:00:00Z"
`
	engine2 := `version: 1
queue:
  - id: ab12
    repo: /src/other
    task: other task
    pr_tracked: merged
    done_at: "2026-12-26T10:30:00Z"
    escalated: {}
`

	if err := os.WriteFile(filepath.Join(dir, "tmp-tmux--501-my--ws.yaml"), []byte(ledger1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tmp-tmux--501-my--ws.autopilot.yaml"), []byte(engine1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tmp-tmux--501-other.yaml"), []byte(ledger2), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tmp-tmux--501-other.autopilot.yaml"), []byte(engine2), 0o600); err != nil {
		t.Fatal(err)
	}
	// Corrupt file should warn and not abort other workspaces.
	if err := os.WriteFile(filepath.Join(dir, "tmp-tmux--501-corrupt.yaml"), []byte("tracked: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := MigrateLegacy(statePath)
	if err != nil {
		t.Fatalf("MigrateLegacy: %v", err)
	}
	if res.MigratedAttempts != 2 || res.MigratedWatches != 2 {
		t.Fatalf("res = %+v", res)
	}
	if len(res.Warnings) < 2 {
		t.Fatalf("expected warnings for retired linear kind and corrupt file, got %v", res.Warnings)
	}

	st := mustLoad(t, statePath)
	if !st.MigratedLegacy {
		t.Error("migrated_legacy not set")
	}
	if st.LastCheckAt != "2026-12-26T11:00:00Z" {
		t.Errorf("LastCheckAt = %q, want max 11:00", st.LastCheckAt)
	}
	if st.WorkspaceLastCheckAt["my-ws"] != "2026-12-26T10:00:00Z" || st.WorkspaceLastCheckAt["other"] != "2026-12-26T11:00:00Z" {
		t.Errorf("WorkspaceLastCheckAt = %+v", st.WorkspaceLastCheckAt)
	}
	if st.PlanDone["my-ws:hexokit"] != "2026-12-26T09:40:00Z" {
		t.Errorf("PlanDone = %+v", st.PlanDone)
	}

	// Verify normalized Attempt + folded PR + preserved projection fields.
	idx := indexOfAttempt(st.Attempts, "plan:my-ws:SHL-22")
	if idx < 0 {
		t.Fatalf("missing plan:my-ws:SHL-22 in %+v", st.Attempts)
	}
	a := st.Attempts[idx]
	if a.Workspace != "my-ws" || a.IssueKey != "SHL-22" || a.PanePID != 4321 || a.Stage != "apply" || a.Agent != "active" {
		t.Errorf("merged attempt = %+v", a)
	}
	if len(a.Notes) != 1 || a.Notes[0].Text != "focus on tests" || a.Quiet == nil || a.AnsweredNoteAt == "" {
		t.Errorf("notes/quiet/answered not carried: %+v", a)
	}
	if a.PR == nil || a.PR.Number != 41 || a.PR.RepoNWO != "shllai/hexokit" || a.PR.Last["state"] != "OPEN" {
		t.Errorf("folded PR = %+v", a.PR)
	}
	if a.UpstreamResults["SHL-17"].Hash != "deadbeef" {
		t.Errorf("UpstreamResults = %+v", a.UpstreamResults)
	}

	// Second attempt terminal PR.
	idx2 := indexOfAttempt(st.Attempts, "ab12")
	if idx2 < 0 || st.Attempts[idx2].PR == nil || st.Attempts[idx2].PR.Terminal != "merged" {
		t.Errorf("ab12 = %+v", st.Attempts)
	}

	// Verify pr-41 was consumed (not duplicated into Watches) and colliding note-1 disambiguated.
	if indexOfWatch(st.Watches, "pr-41") >= 0 {
		t.Error("pr-41 duplicated into Watches")
	}
	if indexOfWatch(st.Watches, "note-1") < 0 || indexOfWatch(st.Watches, "other:note-1") < 0 {
		t.Errorf("expected note-1 and other:note-1, got %+v", st.Watches)
	}

	// Legacy files renamed to *.migrated.
	for _, f := range []string{
		"tmp-tmux--501-my--ws.yaml.migrated",
		"tmp-tmux--501-my--ws.autopilot.yaml.migrated",
		"tmp-tmux--501-other.yaml.migrated",
		"tmp-tmux--501-other.autopilot.yaml.migrated",
	} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("expected %s: %v", f, err)
		}
	}

	// Second MigrateLegacy is a zero-write no-op.
	before, _ := os.ReadFile(statePath)
	res2, err := MigrateLegacy(statePath)
	if err != nil || !res2.SkippedAlready {
		t.Fatalf("second MigrateLegacy = %+v, %v", res2, err)
	}
	if after, _ := os.ReadFile(statePath); string(before) != string(after) {
		t.Error("second MigrateLegacy rewrote state.yaml")
	}
}

func TestMigrateLegacy_NeverClobbersExistingIDsAndRunsLazilyInMutate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, HostStateFileName)

	// Pre-seed state.yaml with existing note-1 and migrated_legacy: false.
	existing := `version: 2
attempts: []
watches:
  - id: note-1
    workspace: ws1
    kind: note
    probe: {mode: none}
    scope: {}
    last: {}
    notes:
      - at: "2026-12-26T12:00:00Z"
        by: user
        text: keep existing
    added_at: "2026-12-26T12:00:00Z"
    updated_at: "2026-12-26T12:00:00Z"
`
	if err := os.WriteFile(statePath, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy := `tracked:
  - id: note-1
    kind: note
    probe: {mode: none}
    scope: {}
    last: {}
    notes:
      - at: "2026-12-26T01:00:00Z"
        by: user
        text: old text
    added_at: "2026-12-26T01:00:00Z"
    updated_at: "2026-12-26T01:00:00Z"
  - id: note-2
    kind: note
    probe: {mode: none}
    scope: {}
    last: {}
    notes:
      - at: "2026-12-26T01:00:00Z"
        by: user
        text: new text
    added_at: "2026-12-26T01:00:00Z"
    updated_at: "2026-12-26T01:00:00Z"
`
	if err := os.WriteFile(filepath.Join(dir, "tmp-tmux--501-ws1.yaml"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	// Trigger lazy migration via Mutate (even with ErrNoWrite).
	if err := Mutate(statePath, func(st *State) error {
		if indexOfWatch(st.Watches, "note-2") < 0 {
			t.Error("lazy migration did not load note-2 before callback")
		}
		return ErrNoWrite
	}); err != nil {
		t.Fatal(err)
	}

	st := mustLoad(t, statePath)
	if !st.MigratedLegacy {
		t.Error("expected migrated_legacy: true")
	}
	n1 := st.Watches[indexOfWatch(st.Watches, "note-1")]
	if n1.Notes[0].Text != "keep existing" {
		t.Errorf("existing note-1 was clobbered: %+v", n1)
	}
	if _, err := os.Stat(filepath.Join(dir, "tmp-tmux--501-ws1.yaml.migrated")); err != nil {
		t.Errorf("legacy file not renamed: %v", err)
	}
	raw, _ := os.ReadFile(statePath)
	if !strings.Contains(string(raw), "note-2") {
		t.Error("note-2 missing from state.yaml")
	}
}

func TestMigrateLegacy_AbsentAndEmptyDirCreatesNothing(t *testing.T) {
	t.Run("absent operator dir", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "operator")
		statePath := filepath.Join(dir, HostStateFileName)
		res, err := MigrateLegacy(statePath)
		if err != nil {
			t.Fatalf("MigrateLegacy: %v", err)
		}
		if res.MigratedAttempts != 0 || res.MigratedWatches != 0 || len(res.MigratedFiles) != 0 {
			t.Fatalf("unexpected migration result: %+v", res)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("MigrateLegacy created operator dir %s (stat err = %v)", dir, err)
		}
	})

	t.Run("empty operator dir", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "operator")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(dir, HostStateFileName)
		if _, err := MigrateLegacy(statePath); err != nil {
			t.Fatalf("MigrateLegacy: %v", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("MigrateLegacy created files in empty dir: %+v", entries)
		}
	})
}
