package autopilot

import (
	"testing"
)

func TestUpstreamResultSnapshotPersistenceAndSnapshotQueue(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	snaps := map[string]UpstreamResultSnapshot{
		"SHL-10": {Hash: "abc123456789", Summary: "Use chi router"},
	}
	h.queue("", Entry{
		ID:              "plan:autopilot-test-none:SHL-11",
		Repo:            foo.Dir,
		Task:            "build route",
		Plain:           true,
		UpstreamResults: snaps,
	})
	snaps["SHL-10"] = UpstreamResultSnapshot{Hash: "mutated"}

	items, err := SnapshotQueue(h.env.StatePath, "autopilot-test-none")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].IssueKey != "SHL-11" {
		t.Fatalf("items = %+v", items)
	}
	got := items[0].UpstreamResults["SHL-10"]
	if got != (UpstreamResultSnapshot{Hash: "abc123456789", Summary: "Use chi router"}) {
		t.Fatalf("SnapshotQueue UpstreamResults = %+v", items[0].UpstreamResults)
	}
	if _, err := ParseEntries([]byte(`[{"id":"x","repo":"/tmp","task":"t","upstream_results":{}}]`)); err == nil {
		t.Fatal("ParseEntries accepted programmatic-only upstream_results from stdin JSON")
	}
}
