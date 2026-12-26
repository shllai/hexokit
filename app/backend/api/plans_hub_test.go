package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"testing"
)

type plansFrame struct {
	Gen      uint64   `json:"gen"`
	Projects []string `json:"projects"`
}

func plansFrames(t *testing.T, conn *stateConn) []plansFrame {
	t.Helper()
	var out []plansFrame
	for _, f := range decodeEnvelopes(drainFrames(conn.ch)) {
		if rawStr(f, "op") == "event" && rawStr(f, "kind") == kindGlobal && rawStr(f, "type") == "plans" {
			var p plansFrame
			if err := json.Unmarshal(f["data"], &p); err != nil {
				t.Fatalf("decode plans payload: %v", err)
			}
			out = append(out, p)
		}
	}
	return out
}

func TestSSEHubNotifyPlansChanged(t *testing.T) {
	_, srv := NewTestRouterAndServer(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, "test-host")
	srv.NotifyPlansChanged("early") // no hub yet: a no-op, not a panic
	srv.initSSEHub()

	conn := newTestStateConn(srv.sseHub, "plans-c1", 16)
	srv.sseHub.replayGlobalSlots(conn)
	t.Cleanup(func() { srv.sseHub.dropStateConn(conn) })

	srv.NotifyPlansChanged("bbb", "aaa", "bbb")
	srv.NotifyPlansChanged()
	srv.NotifyPlansChanged("ccc")

	got := plansFrames(t, conn)
	if len(got) != 2 || got[0].Gen != 1 || got[1].Gen != 2 {
		t.Fatalf("plans frames = %+v, want gens [1 2]", got)
	}
	if !slices.Equal(got[0].Projects, []string{"aaa", "bbb"}) || !slices.Equal(got[1].Projects, []string{"ccc"}) {
		t.Fatalf("plans projects = %+v", got)
	}

	late := newTestStateConn(srv.sseHub, "plans-late", 16)
	srv.sseHub.replayGlobalSlots(late)
	t.Cleanup(func() { srv.sseHub.dropStateConn(late) })
	if replayed := plansFrames(t, late); len(replayed) != 0 {
		t.Fatalf("late client received replayed plans frames: %+v", replayed)
	}
}
