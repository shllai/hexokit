package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"hexokit/internal/operator"
)

func (h *harness) queueGroup(group string, entries ...Entry) QueueReceipt {
	h.t.Helper()
	rec, err := enqueue(context.Background(), h.env, entries, QueueOptions{Group: group, GroupSet: group != ""}, "", false)
	if err != nil {
		h.t.Fatalf("Enqueue: %v", err)
	}
	return rec
}

func TestEnqueueGroupStampsEveryItemOfTheCallOnly(t *testing.T) {
	h := newHarness(t)
	foo, bar := newRepo(t, "foo"), newRepo(t, "bar")
	rec := h.queueGroup("operator-triggers",
		Entry{ID: "a", Repo: foo.Dir, Task: "a"},
		Entry{ID: "b", Repo: bar.Dir, Task: "b"},
	)
	if rec.Group != "operator-triggers" {
		t.Fatalf("receipt group = %q", rec.Group)
	}
	h.queue("", Entry{ID: "c", Repo: foo.Dir, Task: "c"})
	h.queueGroup("other", Entry{ID: "d", Repo: foo.Dir, Task: "d"})

	for id, want := range map[string]string{"a": "operator-triggers", "b": "operator-triggers", "c": "", "d": "other"} {
		if got := h.attempt(id).Group; got != want {
			t.Errorf("attempt %s group = %q, want %q", id, got, want)
		}
	}
	raw, err := os.ReadFile(h.env.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "group:"); n != 3 {
		t.Fatalf("want group on 3 items, got %d:\n%s", n, raw)
	}
}

func TestEnqueueGroupRejectionsWriteNothing(t *testing.T) {
	cases := []struct {
		name  string
		opts  QueueOptions
		wantE string
	}{
		{"reserved prefix", QueueOptions{Group: "_rk-x", GroupSet: true}, "may not start with _rk-"},
		{"space", QueueOptions{Group: "a b", GroupSet: true}, "spaces"},
		{"colon", QueueOptions{Group: "a:b", GroupSet: true}, "invalid --group"},
		{"explicit empty", QueueOptions{GroupSet: true}, "--group must not be empty"},
	}
	for _, c := range cases {
		for _, dry := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s dry=%v", c.name, dry), func(t *testing.T) {
				h := newHarness(t)
				foo := newRepo(t, "foo")
				h.env.DryRun = dry
				_, err := Enqueue(context.Background(), h.env, []Entry{{ID: "a", Repo: foo.Dir, Task: "a"}}, c.opts, "")
				var inv *operator.InvalidError
				if !errors.As(err, &inv) || !strings.Contains(err.Error(), c.wantE) {
					t.Fatalf("err = %v, want *InvalidError containing %q", err, c.wantE)
				}
				if len(h.state().Attempts) != 0 {
					t.Fatal("rejected queue wrote attempts")
				}
			})
		}
	}
}

func TestGroupedSpawnAndRespawnLandInTheGroupWithoutTheSeam(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.env.Session = func(context.Context, string) (string, error) {
		t.Error("landing-session seam consulted for grouped item")
		return "work", nil
	}
	h.queueGroup("plan-a", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	if res := h.step(); !hasAction(res, ActSpawned, "a") {
		t.Fatalf("no spawn: %+v", res)
	}
	req := h.spawn.reqs[0]
	if req.Session != "plan-a" || !req.EnsureSession {
		t.Fatalf("spawn request = %+v", req)
	}
	if got := h.attempt("a").Session; got != "plan-a" {
		t.Fatalf("recorded session = %q", got)
	}

	delete(h.panes.panes, "%101")
	if res := h.step(); !hasAction(res, ActRespawned, "a") {
		t.Fatalf("no respawn: %+v", res)
	}
	req = h.spawn.reqs[len(h.spawn.reqs)-1]
	if req.Session != "plan-a" || !req.EnsureSession || req.CheckoutBranch != "a" {
		t.Fatalf("respawn request = %+v", req)
	}
}

func TestStatusShowsGroupOnlyWhenSet(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queueGroup("plan-a", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.queue("", Entry{ID: "b", Repo: foo.Dir, Task: "b"})
	res, err := Status(context.Background(), h.env)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Items []map[string]interface{} `json:"items"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Items[0]["group"] != "plan-a" {
		t.Errorf("item a = %v", doc.Items[0])
	}
	if _, ok := doc.Items[1]["group"]; ok {
		t.Errorf("item b carries group: %v", doc.Items[1])
	}
}
