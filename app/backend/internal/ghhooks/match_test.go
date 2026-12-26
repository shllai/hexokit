package ghhooks

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"hexokit/internal/cron"
	"hexokit/internal/operator"
)

func prWatch(id, workspace, nwo string, pr int, branch string) operator.Watch {
	scope := map[string]interface{}{"pr": float64(pr)}
	if branch != "" {
		scope["branch"] = branch
	}
	return operator.Watch{
		ID:        id,
		Workspace: workspace,
		Kind:      operator.WatchKindGitHubPR,
		Probe: operator.ProbeSpec{
			Mode: "shell",
			Argv: []string{"gh", "pr", "view", "1", "--repo", nwo, "--json", "state"},
		},
		Scope: scope,
		Last:  map[string]interface{}{},
	}
}

func paneWatchItem(id, workspace, repo, change, branch string) operator.Watch {
	return operator.Watch{
		ID:        id,
		Workspace: workspace,
		Kind:      operator.WatchKindPane,
		Scope:     map[string]interface{}{"repo": repo, "change": change, "branch": branch},
		Last:      map[string]interface{}{},
	}
}

func stateWithWatches(branchMap map[string]operator.BranchMapEntry, watches ...operator.Watch) *operator.State {
	return &operator.State{Watches: watches, BranchMap: branchMap}
}

func source(servers []string, ledgers map[string]*operator.State, origins map[string]string, originCalls map[string]int) Source {
	return Source{
		Servers: func(context.Context) ([]string, error) { return servers, nil },
		State: func(_ context.Context, server string) (*operator.State, error) {
			st, ok := ledgers[server]
			if !ok {
				return nil, errors.New("unreadable ledger")
			}
			return st, nil
		},
		OriginNWO: func(_ context.Context, dir string) (string, error) {
			originCalls[dir]++
			nwo, ok := origins[dir]
			if !ok {
				return "", errors.New("not a git checkout")
			}
			return nwo, nil
		},
	}
}

func TestMatchGitHubPRWatchesAndAttempts(t *testing.T) {
	hostState := &operator.State{
		Attempts: []operator.Attempt{
			{
				ID:        "plan:work:SHL-22",
				Workspace: "work",
				Repo:      "/code/r",
				Branch:    "plan-shl-22",
				PR:        &operator.AttemptPR{Number: 1540, RepoNWO: "o/r"},
			},
			{
				ID:        "plan:work:SHL-23",
				Workspace: "work",
				Repo:      "/code/r",
				Change:    "261226-shl-23",
				Branch:    "spawn-branch",
			},
		},
		Watches: []operator.Watch{
			prWatch("pr-12", "work", "o/r", 12, ""),
			prWatch("pr-b", "byb", "O/R", 99, "feat-b"),
			prWatch("pr-o", "othr", "other/repo", 12, ""),
			prWatch("pr-host", "", "o/host", 77, ""),
		},
		BranchMap: map[string]operator.BranchMapEntry{
			"261226-shl-23": {Branch: "real-shl-23", Repo: "/code/r", Workspace: "work"},
		},
	}
	origins := map[string]string{"/code/r": "o/r"}
	calls := map[string]int{}
	hostStateLoads := 0
	src := Source{
		Servers: func(context.Context) ([]string, error) { return []string{"work", "play", "byb", "othr"}, nil },
		HostState: func(context.Context) (*operator.State, error) {
			hostStateLoads++
			return hostState, nil
		},
		OriginNWO: func(_ context.Context, dir string) (string, error) {
			calls[dir]++
			nwo, ok := origins[dir]
			if !ok {
				return "", errors.New("not a git checkout")
			}
			return nwo, nil
		},
	}

	t.Run("attempt inline PR match", func(t *testing.T) {
		before := hostStateLoads
		hits := Match(context.Background(), src, Event{Name: "pull_request", NWO: "o/r", PRs: []int{1540}, Branch: "plan-shl-22"}, nil)
		want := []Hit{{Server: "work", PR: 1540, Branch: "plan-shl-22"}}
		if !reflect.DeepEqual(hits, want) {
			t.Errorf("hits = %+v, want %+v", hits, want)
		}
		if hostStateLoads-before != 1 {
			t.Errorf("HostState loads = %d, want 1 per delivery", hostStateLoads-before)
		}
	})
	t.Run("attempt branch_map match", func(t *testing.T) {
		hits := Match(context.Background(), src, Event{Name: "check_suite", NWO: "o/r", PRs: []int{5}, Branch: "real-shl-23"}, nil)
		want := []Hit{{Server: "work", Branch: "real-shl-23"}}
		if !reflect.DeepEqual(hits, want) {
			t.Errorf("hits = %+v, want %+v", hits, want)
		}
	})
	t.Run("watch by PR number", func(t *testing.T) {
		hits := Match(context.Background(), src, Event{Name: "pull_request", NWO: "o/r", PRs: []int{12}, Branch: "x"}, nil)
		want := []Hit{{Server: "work", PR: 12, Branch: "x"}}
		if !reflect.DeepEqual(hits, want) {
			t.Errorf("hits = %+v, want %+v", hits, want)
		}
	})
	t.Run("watch by branch case-insensitive", func(t *testing.T) {
		hits := Match(context.Background(), src, Event{Name: "check_suite", NWO: "o/r", Branch: "feat-b"}, nil)
		want := []Hit{{Server: "byb", Branch: "feat-b"}}
		if !reflect.DeepEqual(hits, want) {
			t.Errorf("hits = %+v, want %+v", hits, want)
		}
	})
	t.Run("host-wide watch emits single HostScope hit without duplicating across servers", func(t *testing.T) {
		hits := Match(context.Background(), src, Event{Name: "pull_request", NWO: "o/host", PRs: []int{77}}, nil)
		want := []Hit{{Server: operator.HostScope, PR: 77}}
		if !reflect.DeepEqual(hits, want) {
			t.Errorf("hits = %+v, want %+v", hits, want)
		}
	})
	t.Run("untracked PR matches nothing", func(t *testing.T) {
		if hits := Match(context.Background(), src, Event{Name: "pull_request", NWO: "o/r", PRs: []int{1234}, Branch: "nope"}, nil); len(hits) != 0 {
			t.Errorf("hits = %+v, want none", hits)
		}
	})
}

func TestMatchPaneWatchBranchMap(t *testing.T) {
	bm := map[string]operator.BranchMapEntry{"260101-ab12-thing": {Branch: "260101-ab12-thing", Repo: "/code/r"}}
	ledgers := map[string]*operator.State{
		"work":      stateWithWatches(bm, paneWatchItem("q1", "work", "/code/r", "260101-ab12-thing", "spawn-time-name")),
		"elsewhere": stateWithWatches(nil, paneWatchItem("q2", "elsewhere", "/code/other", "", "feat-x")),
		"rel":       stateWithWatches(nil, paneWatchItem("q3", "rel", "relative/path", "", "feat-x")),
	}
	origins := map[string]string{"/code/r": "o/r", "/code/other": "x/y"}
	calls := map[string]int{}
	src := source([]string{"work", "elsewhere", "rel"}, ledgers, origins, calls)

	hits := Match(context.Background(), src, Event{Name: "check_suite", NWO: "o/r", PRs: []int{5}, Branch: "260101-ab12-thing"}, nil)
	want := []Hit{{Server: "work", Branch: "260101-ab12-thing"}}
	if !reflect.DeepEqual(hits, want) {
		t.Errorf("hits = %+v, want %+v", hits, want)
	}
}

func TestMatchSkipsUnreadableLedgerAndReports(t *testing.T) {
	ledgers := map[string]*operator.State{"good": stateWithWatches(nil, prWatch("pr-12", "good", "o/r", 12, ""))}
	src := source([]string{"broken", "good"}, ledgers, nil, map[string]int{})
	var reported []string
	hits := Match(context.Background(), src, Event{Name: "pull_request", NWO: "o/r", PRs: []int{12}}, func(server string, _ error) {
		reported = append(reported, server)
	})
	if len(hits) != 1 || hits[0].Server != "good" {
		t.Errorf("hits = %+v, want only good", hits)
	}
	if !reflect.DeepEqual(reported, []string{"broken"}) {
		t.Errorf("reported = %v, want [broken]", reported)
	}
}

func TestMatchServerDiscoveryFailure(t *testing.T) {
	src := Source{Servers: func(context.Context) ([]string, error) { return nil, errors.New("no tmux") }}
	var got error
	if hits := Match(context.Background(), src, Event{NWO: "o/r", PRs: []int{1}}, func(_ string, err error) { got = err }); len(hits) != 0 || got == nil {
		t.Errorf("hits = %+v, err = %v", hits, got)
	}
}

func TestReason(t *testing.T) {
	ev := Event{Name: "check_suite", NWO: "sahil87/hexokit"}
	if got := Reason(ev, Hit{PR: 1162}); got != "pr:sahil87/hexokit#1162:check_suite" {
		t.Errorf("PR reason = %q", got)
	}
	if got := Reason(ev, Hit{Branch: "feat-x"}); got != "pr:sahil87/hexokit#feat-x:check_suite" {
		t.Errorf("branch reason = %q", got)
	}
	long := Reason(ev, Hit{Branch: strings.Repeat("é", 300)})
	if n := len([]rune(long)); n != cron.MaxWakeReasonRunes {
		t.Errorf("long reason has %d runes, want %d", n, cron.MaxWakeReasonRunes)
	}
	if _, err := cron.NormalizeWakeReason(long); err != nil {
		t.Errorf("truncated reason invalid: %v", err)
	}
}
