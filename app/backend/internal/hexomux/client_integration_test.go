package hexomux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type testDaemon struct {
	stateDir string
	sockPath string
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	done     chan error
}

func startTestHexomuxd(t *testing.T) *testDaemon {
	t.Helper()
	bin, err := exec.LookPath("hexomuxd")
	if err != nil {
		t.Fatalf("hexomuxd not found on PATH (run via just test-backend): %v", err)
	}

	// Keep stateDir short so AF_UNIX socket paths stay well under 104 bytes.
	stateDir, err := os.MkdirTemp("", "hmx-int-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(stateDir) })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	cmd := exec.CommandContext(ctx, bin, "--state-dir", stateDir, "--shards", "2", "--no-manifest")
	var outBuf syncBuffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start hexomuxd: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	td := &testDaemon{
		stateDir: stateDir,
		sockPath: filepath.Join(stateDir, "hexomux.sock"),
		cmd:      cmd,
		cancel:   cancel,
		done:     done,
	}

	t.Cleanup(func() {
		cancel()
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(td.sockPath); err == nil {
			dialCtx, dialCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			c, derr := Dial(dialCtx, td.sockPath, DialOptions{Capabilities: CapAllV1})
			dialCancel()
			if derr == nil {
				_ = c.Close()
				return td
			}
		}
		select {
		case werr := <-done:
			t.Fatalf("hexomuxd exited prematurely (%v): %s", werr, outBuf.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatalf("timed out waiting for hexomuxd socket %s: %s", td.sockPath, outBuf.String())
	return nil
}

type syncBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	b.buf = append(b.buf, p...)
	b.mu.Unlock()
	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func rowText(row GridRow) string {
	var sb strings.Builder
	for _, c := range row.Cells {
		switch c.Content.Kind {
		case CellContentEmpty:
			sb.WriteByte(' ')
		case CellContentASCII, CellContentRune:
			sb.WriteRune(c.Content.Char)
		case CellContentGrapheme:
			sb.WriteString(c.Content.Grapheme)
		}
	}
	return sb.String()
}

func gridContains(rows []GridRow, needle string) bool {
	for _, r := range rows {
		if strings.Contains(rowText(r), needle) {
			return true
		}
	}
	return false
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestHexomuxClientIntegration_LifecycleMetadataAndSurvival(t *testing.T) {
	td := startTestHexomuxd(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var lcMu sync.Mutex
	var lcEvents []LifecycleEventMsg

	c1, err := Dial(ctx, td.sockPath, DialOptions{
		Capabilities: CapAllV1,
		ClientName:   "test-c1",
		OnLifecycleEvent: func(msg LifecycleEventMsg) {
			lcMu.Lock()
			lcEvents = append(lcEvents, msg)
			lcMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("Dial c1: %v", err)
	}

	if !c1.NegotiatedCapabilities().Contains(CapAllV1) {
		t.Fatalf("negotiated capabilities missing bits: got 0x%x, want 0x%x",
			c1.NegotiatedCapabilities(), CapAllV1)
	}
	if _, err := c1.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := c1.SubscribeLifecycle(ctx); err != nil {
		t.Fatalf("SubscribeLifecycle: %v", err)
	}

	info, err := c1.CreateTerminal(ctx, TerminalCreateMsg{
		Cols: 80,
		Rows: 24,
		Argv: []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatalf("CreateTerminal: %v", err)
	}

	if err := c1.SetLabels(ctx, TerminalSetLabelsMsg{
		TerminalID: info.Ref.TerminalID,
		Set:        map[string]string{"role": "grid-test"},
	}); err != nil {
		t.Fatalf("SetLabels: %v", err)
	}

	details, err := c1.DescribeTerminal(ctx, info.Ref.TerminalID, nil)
	if err != nil {
		t.Fatalf("DescribeTerminal: %v", err)
	}
	if details.Labels["role"] != "grid-test" || details.ShellPID == nil {
		t.Fatalf("unexpected details: %+v", details)
	}
	origPID := *details.ShellPID

	waitForCondition(t, 2*time.Second, "LifecycleCreated event", func() bool {
		lcMu.Lock()
		defer lcMu.Unlock()
		for _, ev := range lcEvents {
			if ev.Event.Kind == LifecycleCreated && ev.Event.Info.Ref == info.Ref {
				return true
			}
		}
		return false
	})

	// Closing c1 MUST leave hexomuxd terminal alive.
	if err := c1.Close(); err != nil {
		t.Fatalf("c1.Close: %v", err)
	}

	// Reconnect with a fresh client (also verifying capability gating when empty caps requested).
	cNoCaps, err := Dial(ctx, td.sockPath, DialOptions{
		Capabilities:           CapNone,
		AllowEmptyCapabilities: true,
	})
	if err != nil {
		t.Fatalf("Dial cNoCaps: %v", err)
	}
	defer cNoCaps.Close()

	_, _, err = cNoCaps.GetScrollback(ctx, info.Ref, ScrollbackAnchor{Kind: ScrollbackAnchorOffsetFromBottom, Offset: 0}, 10)
	var we *WireError
	if !errors.As(err, &we) || we.Code != ErrorCapabilityNotNegotiated {
		t.Fatalf("expected ErrorCapabilityNotNegotiated, got %v", err)
	}

	c2, err := Dial(ctx, td.sockPath, DialOptions{Capabilities: CapAllV1})
	if err != nil {
		t.Fatalf("Dial c2: %v", err)
	}
	defer c2.Close()

	list, err := c2.ListTerminals(ctx)
	if err != nil {
		t.Fatalf("ListTerminals: %v", err)
	}
	if len(list) != 1 || list[0].Ref != info.Ref {
		t.Fatalf("terminal did not survive client disconnect: %+v", list)
	}
	details2, err := c2.DescribeTerminal(ctx, info.Ref.TerminalID, nil)
	if err != nil || details2.ShellPID == nil || *details2.ShellPID != origPID {
		t.Fatalf("shell PID changed across disconnect: got %+v (err=%v), want %d", details2.ShellPID, err, origPID)
	}

	if err := c2.CloseTerminal(ctx, info.Ref, true); err != nil {
		t.Fatalf("CloseTerminal: %v", err)
	}
}

func TestHexomuxClientIntegration_OwnershipTakeoverResizeAndRespawn(t *testing.T) {
	td := startTestHexomuxd(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	type clientState struct {
		mu        sync.Mutex
		snapshots []GridSnapshotMsg
		updates   []GridUpdateMsg
		events    []TerminalEventMsg
	}

	makeOpts := func(name string, st *clientState) DialOptions {
		return DialOptions{
			Capabilities: CapAllV1,
			ClientName:   name,
			OnGridSnapshot: func(msg GridSnapshotMsg, raw []byte) {
				st.mu.Lock()
				st.snapshots = append(st.snapshots, msg)
				st.mu.Unlock()
			},
			OnGridUpdate: func(msg GridUpdateMsg, raw []byte) {
				st.mu.Lock()
				st.updates = append(st.updates, msg)
				st.mu.Unlock()
			},
			OnTerminalEvent: func(msg TerminalEventMsg) {
				st.mu.Lock()
				st.events = append(st.events, msg)
				st.mu.Unlock()
			},
		}
	}

	stA := &clientState{}
	stB := &clientState{}
	cA, err := Dial(ctx, td.sockPath, makeOpts("viewer-a", stA))
	if err != nil {
		t.Fatalf("Dial cA: %v", err)
	}
	defer cA.Close()

	cB, err := Dial(ctx, td.sockPath, makeOpts("viewer-b", stB))
	if err != nil {
		t.Fatalf("Dial cB: %v", err)
	}
	defer cB.Close()

	info, err := cA.CreateTerminal(ctx, TerminalCreateMsg{
		Cols: 80,
		Rows: 24,
		Argv: []string{"/bin/sh", "-c", "cat"},
	})
	if err != nil {
		t.Fatalf("CreateTerminal: %v", err)
	}

	// Viewer A subscribes with High -> becomes owner.
	subA, err := cA.Subscribe(ctx, SubscribeMsg{
		TerminalID: info.Ref.TerminalID,
		Priority:   PriorityHigh,
		Flags:      SubscribeRequestInitialSnapshot | SubscribeIncludeEvents,
	})
	if err != nil || subA.Priority != PriorityHigh {
		t.Fatalf("subA = (%+v, %v), want PriorityHigh", subA, err)
	}

	// Viewer B subscribes with High (without TakeOwnership) -> downgraded to Normal observer.
	subB, err := cB.Subscribe(ctx, SubscribeMsg{
		TerminalID: info.Ref.TerminalID,
		Priority:   PriorityHigh,
		Flags:      SubscribeRequestInitialSnapshot | SubscribeIncludeEvents,
	})
	if err != nil || subB.Priority != PriorityNormal {
		t.Fatalf("subB = (%+v, %v), want downgraded PriorityNormal", subB, err)
	}

	waitForCondition(t, 2*time.Second, "both initial snapshots", func() bool {
		stA.mu.Lock()
		nA := len(stA.snapshots)
		stA.mu.Unlock()
		stB.mu.Lock()
		nB := len(stB.snapshots)
		stB.mu.Unlock()
		return nA >= 1 && nB >= 1
	})

	// Observer B input & resize must be rejected with ErrorReadOnly.
	var we *WireError
	if err := cB.InputText(ctx, info.Ref, "blocked\n"); !errors.As(err, &we) || we.Code != ErrorReadOnly {
		t.Fatalf("observer InputText expected ErrorReadOnly, got %v", err)
	}
	if err := cB.Resize(ctx, info.Ref, 100, 30, 0, 0); !errors.As(err, &we) || we.Code != ErrorReadOnly {
		t.Fatalf("observer Resize expected ErrorReadOnly, got %v", err)
	}

	// Owner A resize propagates snapshot (100x30) to both A and B.
	if err := cA.Resize(ctx, info.Ref, 100, 30, 0, 0); err != nil {
		t.Fatalf("owner Resize: %v", err)
	}
	waitForCondition(t, 2*time.Second, "100x30 snapshot on both viewers", func() bool {
		stA.mu.Lock()
		lastA := stA.snapshots[len(stA.snapshots)-1]
		stA.mu.Unlock()
		stB.mu.Lock()
		lastB := stB.snapshots[len(stB.snapshots)-1]
		stB.mu.Unlock()
		return lastA.Cols == 100 && lastA.Rows == 30 && lastB.Cols == 100 && lastB.Rows == 30
	})

	// Viewer B claims ownership with TAKE_OWNERSHIP.
	subB2, err := cB.Subscribe(ctx, SubscribeMsg{
		TerminalID: info.Ref.TerminalID,
		Priority:   PriorityHigh,
		Flags:      SubscribeRequestInitialSnapshot | SubscribeIncludeEvents | SubscribeTakeOwnership,
	})
	if err != nil || subB2.Priority != PriorityHigh {
		t.Fatalf("takeover subB2 = (%+v, %v), want PriorityHigh", subB2, err)
	}

	waitForCondition(t, 2*time.Second, "OwnershipChanged demotion event on A", func() bool {
		stA.mu.Lock()
		defer stA.mu.Unlock()
		for _, ev := range stA.events {
			if ev.Event.Kind == TerminalEventOwnershipChanged && ev.Event.OwnerConnected && !ev.Event.IsOwner {
				return true
			}
		}
		return false
	})

	// Now A is rejected as ReadOnly, and B can send input.
	if err := cA.InputText(ctx, info.Ref, "nope\n"); !errors.As(err, &we) || we.Code != ErrorReadOnly {
		t.Fatalf("demoted A InputText expected ErrorReadOnly, got %v", err)
	}
	if err := cB.InputText(ctx, info.Ref, "OWNER_B_OK\n"); err != nil {
		t.Fatalf("new owner B InputText: %v", err)
	}

	// Respawn increments incarnation -> stale incarnation input fails with ErrorIncarnationMismatch.
	respawned, err := cB.RespawnTerminal(ctx, TerminalRespawnMsg{
		Ref:  info.Ref,
		Argv: []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatalf("RespawnTerminal: %v", err)
	}
	if respawned.Ref.Incarnation != info.Ref.Incarnation+1 {
		t.Fatalf("expected incarnation %d, got %d", info.Ref.Incarnation+1, respawned.Ref.Incarnation)
	}

	if err := cB.InputText(ctx, info.Ref, "stale\n"); !errors.As(err, &we) || we.Code != ErrorIncarnationMismatch {
		t.Fatalf("stale InputText expected ErrorIncarnationMismatch, got %v", err)
	}
	if err := cB.Resize(ctx, info.Ref, 80, 24, 0, 0); !errors.As(err, &we) || we.Code != ErrorIncarnationMismatch {
		t.Fatalf("stale Resize expected ErrorIncarnationMismatch, got %v", err)
	}
}

func TestHexomuxClientIntegration_ScrollbackAndOrderedEvents(t *testing.T) {
	td := startTestHexomuxd(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var evMu sync.Mutex
	var events []TerminalEventMsg
	var snapMu sync.Mutex
	var snaps []GridSnapshotMsg

	c, err := Dial(ctx, td.sockPath, DialOptions{
		Capabilities: CapAllV1,
		OnGridSnapshot: func(msg GridSnapshotMsg, raw []byte) {
			snapMu.Lock()
			snaps = append(snaps, msg)
			snapMu.Unlock()
		},
		OnTerminalEvent: func(msg TerminalEventMsg) {
			evMu.Lock()
			events = append(events, msg)
			evMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer c.Close()

	info, err := c.CreateTerminal(ctx, TerminalCreateMsg{
		Cols: 80,
		Rows: 10,
		Argv: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("CreateTerminal: %v", err)
	}

	if _, err := c.Subscribe(ctx, SubscribeMsg{
		TerminalID: info.Ref.TerminalID,
		Priority:   PriorityHigh,
		Flags:      SubscribeRequestInitialSnapshot | SubscribeIncludeEvents,
	}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	waitForCondition(t, 2*time.Second, "initial snapshot", func() bool {
		snapMu.Lock()
		defer snapMu.Unlock()
		return len(snaps) >= 1
	})

	// Emit 40 lines (with 10-row screen -> >=30 lines scrollback) + BEL + OSC 9;4 + OSC 8 + OSC 52
	// AFTER Subscribe so ordered one-shot events are captured live.
	script := `i=1; while [ "$i" -le 40 ]; do printf "SB_LINE_%02d\r\n" "$i"; i=$((i+1)); done; ` +
		`printf '\007'; ` +
		`printf '\033]9;4;1;65\007'; ` +
		`printf '\033]8;id=l1;https://shll.ai\007link\033]8;;\007\r\n'; ` +
		`printf '\033]52;c;aGVsbG8=\007'` + "\n"
	if err := c.InputText(ctx, info.Ref, script); err != nil {
		t.Fatalf("InputText script: %v", err)
	}

	// Wait for all 4 event types to arrive with strictly monotonic EventSeq.
	waitForCondition(t, 5*time.Second, "ordered terminal events", func() bool {
		evMu.Lock()
		defer evMu.Unlock()
		var gotBell, gotProg, gotLink, gotClip bool
		for _, ev := range events {
			switch ev.Event.Kind {
			case TerminalEventBell:
				gotBell = true
			case TerminalEventProgress:
				if ev.Event.Percent == 65 {
					gotProg = true
				}
			case TerminalEventHyperlinkDefine:
				if ev.Event.URI == "https://shll.ai" {
					gotLink = true
				}
			case TerminalEventClipboardSet:
				if string(ev.Event.Data) == "hello" {
					gotClip = true
				}
			case TerminalEventFocusChanged, TerminalEventMouseModeChanged, TerminalEventOwnershipChanged:
				// Not emitted by this test script.
			}
		}
		return gotBell && gotProg && gotLink && gotClip
	})

	evMu.Lock()
	var prevSeq uint64
	for _, ev := range events {
		if ev.EventSeq <= prevSeq {
			t.Fatalf("non-monotonic event_seq: %d after %d", ev.EventSeq, prevSeq)
		}
		prevSeq = ev.EventSeq
	}
	countBeforeResync := len(events)
	evMu.Unlock()

	// Wait for scrollback lines to accumulate and test all 3 ScrollbackAnchor modes.
	var page1 ScrollbackPageMsg
	waitForCondition(t, 5*time.Second, "scrollback lines populated", func() bool {
		p, raw, perr := c.GetScrollback(ctx, info.Ref, ScrollbackAnchor{Kind: ScrollbackAnchorOffsetFromBottom, Offset: 0}, 10)
		if perr != nil || len(raw) == 0 || len(p.Rows) < 10 {
			return false
		}
		page1 = p
		return true
	})

	pageOlder, _, err := c.GetScrollback(ctx, info.Ref, ScrollbackAnchor{Kind: ScrollbackAnchorBeforeLineID, LineID: page1.FirstLineID}, 10)
	if err != nil {
		t.Fatalf("GetScrollback BeforeLineId: %v", err)
	}
	if len(pageOlder.Rows) == 0 || pageOlder.FirstLineID >= page1.FirstLineID {
		t.Fatalf("BeforeLineId returned invalid page: first=%d vs page1=%d", pageOlder.FirstLineID, page1.FirstLineID)
	}

	pageFrom, _, err := c.GetScrollback(ctx, info.Ref, ScrollbackAnchor{Kind: ScrollbackAnchorFromLineID, LineID: pageOlder.FirstLineID}, 5)
	if err != nil {
		t.Fatalf("GetScrollback FromLineId: %v", err)
	}
	if len(pageFrom.Rows) == 0 || pageFrom.FirstLineID != pageOlder.FirstLineID {
		t.Fatalf("FromLineId returned first=%d, want %d", pageFrom.FirstLineID, pageOlder.FirstLineID)
	}
	if !gridContains(pageFrom.Rows, "SB_LINE_") {
		t.Fatalf("expected SB_LINE_ in scrollback rows, got %q", rowText(pageFrom.Rows[0]))
	}

	// RESYNC triggers a fresh snapshot without replaying one-shot events.
	snapMu.Lock()
	snapsBefore := len(snaps)
	snapMu.Unlock()
	if err := c.Resync(ctx, info.Ref, 1); err != nil {
		t.Fatalf("Resync: %v", err)
	}
	waitForCondition(t, 2*time.Second, "resync snapshot", func() bool {
		snapMu.Lock()
		defer snapMu.Unlock()
		return len(snaps) > snapsBefore
	})

	evMu.Lock()
	if len(events) != countBeforeResync {
		t.Fatalf("Resync replayed one-shot events: before=%d after=%d", countBeforeResync, len(events))
	}
	evMu.Unlock()
	_ = fmt.Sprintf("verified %d scrollback lines", page1.TotalLines)
}
