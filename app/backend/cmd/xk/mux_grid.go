package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"hexokit/internal/gridstore"
	"hexokit/internal/hexomux"
	"hexokit/internal/promptscan"
	"hexokit/internal/tmux"

	"github.com/spf13/cobra"
)

var (
	muxGridStoreFn      = gridstore.OpenDefaultStore
	muxGridMuxManagerFn = gridstore.NewDefaultMuxManager
	muxGridStateDirFn   = func() string { return "" } // "" -> apphome.AgentStateDir()
	muxGridEnvFn        = func() (termID, sock string) {
		return strings.TrimSpace(os.Getenv("HEXOMUX_TERMINAL_ID")), strings.TrimSpace(os.Getenv("HEXOMUX_SOCKET"))
	}
)

func muxMuxFlagValue(cmd *cobra.Command) string {
	if cmd == nil {
		return ""
	}
	v, _ := cmd.Flags().GetString("mux")
	return strings.TrimSpace(v)
}

func isGridMuxInvocation(cmd *cobra.Command, targets ...string) bool {
	if muxMuxFlagValue(cmd) != "" {
		return true
	}
	if sf := cmd.Flags().Lookup("server"); sf != nil && sf.Changed {
		return false
	}
	for _, t := range targets {
		if strings.HasPrefix(t, gridstore.PrefixTab) ||
			strings.HasPrefix(t, gridstore.PrefixSurface) ||
			strings.HasPrefix(t, gridstore.PrefixResource) ||
			strings.Contains(t, "/"+gridstore.PrefixTab) ||
			strings.Contains(t, "/"+gridstore.PrefixSurface) {
			return true
		}
	}
	if muxOriginalTMUXFn() == "" {
		if _, sock := muxGridEnvFn(); sock != "" {
			return true
		}
	}
	return false
}

type resolvedGridTerminal struct {
	muxID    string
	sockPath string
	termID   uint64
	label    string
	tabTitle string
}

func resolveGridTerminal(cmd *cobra.Command, target string) (resolvedGridTerminal, error) {
	muxID := muxMuxFlagValue(cmd)
	envTerm, envSock := muxGridEnvFn()

	var sockPath string
	if muxID != "" {
		if err := hexomux.ValidateMuxID(muxID); err != nil {
			return resolvedGridTerminal{}, usageError(err)
		}
		var err error
		sockPath, err = muxGridMuxManagerFn().SocketPath(muxID)
		if err != nil {
			return resolvedGridTerminal{}, err
		}
	} else if envSock != "" {
		muxID = filepath.Base(filepath.Dir(envSock))
		if err := hexomux.ValidateMuxID(muxID); err != nil {
			return resolvedGridTerminal{}, usageError(err)
		}
		sockPath = envSock
	}

	// Empty target -> self terminal via HEXOMUX_TERMINAL_ID
	if target == "" {
		if envTerm == "" || sockPath == "" {
			return resolvedGridTerminal{}, usageError(errors.New("target terminal is required (pass terminal id, sfc_.../tab_.../res_..., or run inside HexoMux)"))
		}
		tid, err := strconv.ParseUint(envTerm, 10, 64)
		if err != nil || tid == 0 {
			return resolvedGridTerminal{}, usageError(fmt.Errorf("invalid HEXOMUX_TERMINAL_ID %q", envTerm))
		}
		return resolvedGridTerminal{muxID: muxID, sockPath: sockPath, termID: tid, label: envTerm}, nil
	}

	// Bare numeric terminal_id
	if tid, err := strconv.ParseUint(target, 10, 64); err == nil && tid > 0 {
		if sockPath == "" {
			return resolvedGridTerminal{}, usageError(errors.New("--mux <mux_id> or HEXOMUX_SOCKET is required for numeric terminal ID"))
		}
		return resolvedGridTerminal{muxID: muxID, sockPath: sockPath, termID: tid, label: target}, nil
	}

	// Grid ID lookup (tab_<ulid>, sfc_<ulid>, res_<ulid>, or <ws>/<tab_ulid>)
	store, err := muxGridStoreFn()
	if err != nil {
		return resolvedGridTerminal{}, err
	}
	res, err := lookupGridStoreTerminal(store, target)
	if err != nil {
		return resolvedGridTerminal{}, err
	}
	if sockPath == "" || muxID != res.muxID {
		sp, serr := muxGridMuxManagerFn().SocketPath(res.muxID)
		if serr != nil {
			return resolvedGridTerminal{}, serr
		}
		res.sockPath = sp
	} else {
		res.sockPath = sockPath
	}
	return res, nil
}

func lookupGridStoreTerminal(store *gridstore.Store, target string) (resolvedGridTerminal, error) {
	// Optional ws_slug/tab_... shorthand
	if strings.Contains(target, "/") && !strings.HasPrefix(target, "/") {
		wsPart, rest, _ := strings.Cut(target, "/")
		resolved, err := store.ResolveTarget(wsPart, rest, "")
		if err != nil {
			return resolvedGridTerminal{}, err
		}
		doc, err := store.ReadWorkspace(resolved.WorkspaceID)
		if err != nil {
			return resolvedGridTerminal{}, err
		}
		return firstTerminalInTab(doc, resolved.TabID)
	}

	wsIDs, err := store.ListWorkspaceIDs()
	if err != nil {
		return resolvedGridTerminal{}, err
	}
	for _, wsID := range wsIDs {
		doc, rerr := store.ReadWorkspace(wsID)
		if rerr != nil {
			continue
		}
		switch {
		case strings.HasPrefix(target, gridstore.PrefixTab):
			if _, ok := doc.Tabs[target]; ok {
				return firstTerminalInTab(doc, target)
			}
		case strings.HasPrefix(target, gridstore.PrefixSurface):
			if sfc, ok := doc.Surfaces[target]; ok {
				if sfc.Kind != gridstore.SurfaceTerminal {
					return resolvedGridTerminal{}, fmt.Errorf("surface %s is %s, not terminal", target, sfc.Kind)
				}
				res := doc.Resources[sfc.ResourceID]
				if res.Terminal != nil {
					return resolvedGridTerminal{
						muxID:  res.Terminal.MuxID,
						termID: res.Terminal.TerminalID,
						label:  target,
					}, nil
				}
			}
		case strings.HasPrefix(target, gridstore.PrefixResource):
			if res, ok := doc.Resources[target]; ok {
				if res.Kind != gridstore.SurfaceTerminal || res.Terminal == nil {
					return resolvedGridTerminal{}, fmt.Errorf("resource %s is not a terminal", target)
				}
				return resolvedGridTerminal{
					muxID:  res.Terminal.MuxID,
					termID: res.Terminal.TerminalID,
					label:  target,
				}, nil
			}
		}
	}
	return resolvedGridTerminal{}, fmt.Errorf("grid target %q not found", target)
}

func firstTerminalInTab(doc gridstore.WorkspaceDoc, tabID string) (resolvedGridTerminal, error) {
	tab, ok := doc.Tabs[tabID]
	if !ok {
		return resolvedGridTerminal{}, gridstore.ErrNotFound
	}
	for _, sfcID := range gridstore.DFSSurfaces(tab.Layout) {
		sfc, ok := doc.Surfaces[sfcID]
		if !ok || sfc.Kind != gridstore.SurfaceTerminal {
			continue
		}
		res := doc.Resources[sfc.ResourceID]
		if res.Terminal != nil {
			return resolvedGridTerminal{
				muxID:    res.Terminal.MuxID,
				termID:   res.Terminal.TerminalID,
				label:    sfcID,
				tabTitle: tab.Title,
			}, nil
		}
	}
	return resolvedGridTerminal{}, fmt.Errorf("tab %s contains no terminal surface", tabID)
}

func dialGridTerminalRef(ctx context.Context, gt resolvedGridTerminal, opts hexomux.DialOptions) (*hexomux.Client, hexomux.TerminalInfo, error) {
	if opts.Capabilities == 0 && !opts.AllowEmptyCapabilities {
		opts.Capabilities = hexomux.CapAllV1
	}
	if opts.ClientName == "" {
		opts.ClientName = "xk-mux"
	}
	client, err := hexomux.Dial(ctx, gt.sockPath, opts)
	if err != nil {
		return nil, hexomux.TerminalInfo{}, err
	}
	list, err := client.ListTerminals(ctx)
	if err != nil {
		_ = client.Close()
		return nil, hexomux.TerminalInfo{}, err
	}
	for _, info := range list {
		if info.Ref.TerminalID == gt.termID {
			return client, info, nil
		}
	}
	_ = client.Close()
	return nil, hexomux.TerminalInfo{}, fmt.Errorf("terminal %d not found in mux %s", gt.termID, gt.muxID)
}

func runMuxGridSend(cmd *cobra.Command, args []string, opts muxSendOpts) error {
	sink := newSink(cmd)
	fail := func(err error) error {
		if opts.asJSON {
			sink.JSONError(sendEnvelopeError(err))
		}
		return err
	}

	if opts.raw && (len(opts.keys) > 0 || opts.await != "") {
		return fail(usageError(errors.New("--raw cannot be combined with --key or --await")))
	}
	hasKeys := len(opts.keys) > 0
	hasMsg := len(args) == 2
	if hasKeys == hasMsg {
		return fail(usageError(errors.New("provide exactly one of <message>, `-`, or --key")))
	}
	if opts.noEnter && hasKeys {
		return fail(usageError(errors.New("--no-enter cannot be combined with --key")))
	}
	if opts.noEnter && opts.await != "" {
		return fail(usageError(errors.New("--no-enter cannot be combined with --await")))
	}

	var text string
	if hasMsg {
		if args[1] == "-" {
			in := cmd.InOrStdin()
			if muxStdinFn != nil {
				in = muxStdinFn()
			}
			b, err := io.ReadAll(in)
			if err != nil {
				return fail(fmt.Errorf("read stdin: %w", err))
			}
			text = string(b)
		} else {
			text = args[1]
		}
		if text == "" {
			return fail(usageError(errors.New("message cannot be empty")))
		}
	}

	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, muxCmdTimeout)
	defer cancel()

	gt, err := resolveGridTerminal(cmd, args[0])
	if err != nil {
		return fail(err)
	}

	// Gate on agent-state sidecar unless --force.
	if !opts.force {
		if sc, _ := gridstore.ReadAgentState(muxGridStateDirFn(), gt.muxID, gt.termID); sc != nil {
			switch sc.State {
			case string(tmux.AgentStateActive):
				return fail(fmt.Errorf("refusing to send to %s: agent is active (use --force to override)", gt.label))
			case string(tmux.AgentStateWaiting):
				if !opts.answer {
					return fail(fmt.Errorf("refusing to send to %s: agent is waiting (use --answer or --force)", gt.label))
				}
			}
		}
	}

	client, info, err := dialGridTerminalRef(ctx, gt, hexomux.DialOptions{})
	if err != nil {
		return fail(err)
	}
	defer client.Close()

	var report string
	var enter bool
	switch {
	case hasKeys:
		for _, k := range opts.keys {
			kc, mods, perr := parseGridKeyToken(k)
			if perr != nil {
				return fail(usageError(perr))
			}
			if err := client.InputKey(ctx, info.Ref, kc, mods, hexomux.KeyPress); err != nil {
				return fail(err)
			}
		}
		report = "sent"
	case opts.raw:
		if err := client.InputPaste(ctx, info.Ref, []byte(text)); err != nil {
			return fail(err)
		}
		report = "pasted"
	default:
		if err := client.InputText(ctx, info.Ref, text); err != nil {
			return fail(err)
		}
		if opts.noEnter {
			report = "staged"
		} else {
			if err := client.InputKey(ctx, info.Ref, hexomux.KeyCode{Kind: hexomux.KeyEnter}, hexomux.ModifierNone, hexomux.KeyPress); err != nil {
				return fail(err)
			}
			report = "delivered"
			enter = true
		}
	}

	targetLabel := fmt.Sprintf("%d", gt.termID)
	var awaitRec *awaitReceipt
	if opts.await != "" {
		untilStr := opts.await
		if untilStr == sendFlagAuto {
			untilStr = "idle,waiting"
		}
		until, uerr := parseUntilStates(untilStr)
		if uerr != nil {
			return fail(usageError(uerr))
		}
		aReport, elapsed, aerr := awaitGridLoop(parent, gt, until, "", false, opts.timeout)
		if aerr != nil {
			return fail(aerr)
		}
		report = aReport
		rec := awaitObserverReceipt(aReport, targetLabel, []string{targetLabel}, elapsed, false)
		awaitRec = &rec
	}

	if opts.asJSON {
		sink.JSONResult(sendReceipt{
			Report: report,
			Target: targetLabel,
			Server: gt.muxID,
			Enter:  enter,
			Await:  awaitRec,
		})
		return nil
	}
	sink.Dataf("%s %s\n", report, targetLabel)
	return nil
}

func parseGridKeyToken(raw string) (hexomux.KeyCode, hexomux.Modifiers, error) {
	mods := hexomux.ModifierNone
	cur := raw
	for {
		switch {
		case strings.HasPrefix(cur, "C-"):
			mods |= hexomux.ModifierCtrl
			cur = strings.TrimPrefix(cur, "C-")
		case strings.HasPrefix(cur, "M-"):
			mods |= hexomux.ModifierAlt
			cur = strings.TrimPrefix(cur, "M-")
		case strings.HasPrefix(cur, "S-"):
			mods |= hexomux.ModifierShift
			cur = strings.TrimPrefix(cur, "S-")
		default:
			kc, err := hexomux.ParseKeyCode(cur)
			return kc, mods, err
		}
	}
}

func runMuxGridCapture(cmd *cobra.Command, target string, opts muxCaptureOpts) error {
	if opts.lines < 1 {
		return usageError(fmt.Errorf("--lines must be >= 1"))
	}
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, muxCmdTimeout)
	defer cancel()

	gt, err := resolveGridTerminal(cmd, target)
	if err != nil {
		return err
	}

	snapCh := make(chan hexomux.GridSnapshotMsg, 4)
	client, info, err := dialGridTerminalRef(ctx, gt, hexomux.DialOptions{
		OnGridSnapshot: func(msg hexomux.GridSnapshotMsg, _ []byte) {
			select {
			case snapCh <- msg:
			default:
			}
		},
	})
	if err != nil {
		return err
	}
	defer client.Close()

	if _, err := client.Subscribe(ctx, hexomux.SubscribeMsg{
		TerminalID: info.Ref.TerminalID,
		Priority:   hexomux.PriorityLow,
		Flags:      hexomux.SubscribeRequestInitialSnapshot,
	}); err != nil {
		return err
	}

	var snap hexomux.GridSnapshotMsg
	select {
	case snap = <-snapCh:
	case <-ctx.Done():
		return fmt.Errorf("timed out waiting for grid snapshot: %w", ctx.Err())
	}

	var lines []string
	if opts.lines > int(snap.Rows) && client.NegotiatedCapabilities().Contains(hexomux.CapScrollback) {
		need := opts.lines - int(snap.Rows)
		if page, _, perr := client.GetScrollback(ctx, info.Ref, hexomux.ScrollbackAnchor{
			Kind:   hexomux.ScrollbackAnchorOffsetFromBottom,
			Offset: 0,
		}, uint16(min(need, int(hexomux.MaxScrollbackPageRows)))); perr == nil {
			for _, r := range page.Rows {
				lines = append(lines, strings.TrimRight(gridCellsText(r.Cells), " "))
			}
		}
	}
	for _, r := range snap.RowsData {
		lines = append(lines, strings.TrimRight(gridCellsText(r.Cells), " "))
	}
	if len(lines) > opts.lines {
		lines = lines[len(lines)-opts.lines:]
	}
	content := strings.Join(lines, "\n")

	sink := newSink(cmd)
	if opts.raw {
		sink.Dataf("%s", content)
		if content != "" && !strings.HasSuffix(content, "\n") {
			sink.Dataf("\n")
		}
		return nil
	}

	cwd := ""
	if client.NegotiatedCapabilities().Contains(hexomux.CapTerminalMetadata) {
		if det, derr := client.DescribeTerminal(ctx, gt.termID, nil); derr == nil {
			cwd = det.Cwd
		}
	}

	var statePtr, durPtr *string
	if sc, _ := gridstore.ReadAgentState(muxGridStateDirFn(), gt.muxID, gt.termID); sc != nil && sc.State != "" {
		st := sc.State
		statePtr = &st
		if (st == string(tmux.AgentStateIdle) || st == string(tmux.AgentStateWaiting)) && sc.StateAt > 0 {
			d := formatGridDuration(muxCaptureNowFn().Unix() - sc.StateAt)
			durPtr = &d
		}
	}

	var questions *muxCaptureQuestions
	if opts.classify {
		qRes := promptscan.Scan(content)
		questions = newMuxCaptureQuestions(qRes)
	}

	paneLabel := fmt.Sprintf("%d", gt.termID)
	if opts.asJSON {
		return sink.Envelope(muxCaptureJSON{
			Pane:               paneLabel,
			Lines:              opts.lines,
			Content:            content,
			CWD:                cwd,
			AgentState:         statePtr,
			AgentStateDuration: durPtr,
			Questions:          questions,
		}, nil)
	}

	sink.Dataf("--- terminal %s (mux %s) ---\n", paneLabel, gt.muxID)
	var meta []string
	if cwd != "" {
		meta = append(meta, "cwd: "+cwd)
	}
	if statePtr != nil {
		a := "agent: " + *statePtr
		if durPtr != nil {
			a += " (" + *durPtr + ")"
		}
		meta = append(meta, a)
	}
	if len(meta) > 0 {
		sink.Dataf("%s\n", strings.Join(meta, " | "))
	}
	if questions != nil {
		q := promptscan.Result{Indicator: questions.Indicator, Snippet: questions.Snippet}
		if questions.Reason != nil {
			q.Reason = *questions.Reason
		}
		sink.Dataf("%s\n", formatQuestionLine(q))
	}
	sink.Dataf("---\n%s", content)
	if content != "" && !strings.HasSuffix(content, "\n") {
		sink.Dataf("\n")
	}
	return nil
}

func gridCellsText(cells []hexomux.Cell) string {
	var sb strings.Builder
	for _, c := range cells {
		//exhaustive:enforce
		switch c.Content.Kind {
		case hexomux.CellContentEmpty:
			sb.WriteByte(' ')
		case hexomux.CellContentASCII, hexomux.CellContentRune:
			sb.WriteRune(c.Content.Char)
		case hexomux.CellContentGrapheme:
			sb.WriteString(c.Content.Grapheme)
		}
	}
	return sb.String()
}

func runMuxGridKill(cmd *cobra.Command, target string, opts muxKillOpts) error {
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, muxCmdTimeout)
	defer cancel()

	gt, err := resolveGridTerminal(cmd, target)
	if err != nil {
		return err
	}

	if !opts.force {
		if sc, _ := gridstore.ReadAgentState(muxGridStateDirFn(), gt.muxID, gt.termID); sc != nil {
			if sc.State == string(tmux.AgentStateActive) || sc.State == string(tmux.AgentStateWaiting) {
				return fmt.Errorf("refusing to kill terminal %d: agent is %s (use --force to kill anyway)", gt.termID, sc.State)
			}
		}
	}

	client, info, err := dialGridTerminalRef(ctx, gt, hexomux.DialOptions{})
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.CloseTerminal(ctx, info.Ref, true); err != nil {
		return fmt.Errorf("close terminal: %w", err)
	}

	paneLabel := fmt.Sprintf("%d", gt.termID)
	sink := newSink(cmd)
	if opts.asJSON {
		sink.JSONResult(muxKillReceipt{Report: "killed", Target: paneLabel})
		return nil
	}
	sink.Dataf("killed %s\n", paneLabel)
	return nil
}

func runMuxGridAwait(cmd *cobra.Command, args []string, opts muxAwaitOpts) error {
	sink := newSink(cmd)
	fail := func(err error) error {
		if opts.asJSON {
			sink.JSONError(envelopeError{Code: envelopeCodeForErr(err), Message: err.Error()})
		}
		return err
	}
	until, err := parseUntilStates(opts.until)
	if err != nil {
		return fail(usageError(err))
	}
	if opts.timeout < 0 {
		return fail(usageError(errors.New("--timeout must be >= 0")))
	}
	gt, err := resolveGridTerminal(cmd, args[0])
	if err != nil {
		return fail(err)
	}
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	report, elapsed, err := awaitGridLoop(parent, gt, until, opts.file, opts.afterActive, opts.timeout)
	if err != nil {
		return fail(err)
	}
	targetLabel := fmt.Sprintf("%d", gt.termID)
	if opts.asJSON {
		sink.JSONResult(awaitObserverReceipt(report, targetLabel, []string{targetLabel}, elapsed, false))
		return nil
	}
	sink.Dataf("%s\n", report)
	return nil
}

func awaitGridLoop(ctx context.Context, gt resolvedGridTerminal, until []string, filePath string, afterActive bool, timeoutSec int) (string, time.Duration, error) {
	start := time.Now()
	var deadline time.Time
	if timeoutSec > 0 {
		deadline = start.Add(time.Duration(timeoutSec) * time.Second)
	}
	sawActive := !afterActive

	for {
		if filePath != "" {
			if _, err := os.Stat(filePath); err == nil {
				return "file", time.Since(start), nil
			}
		}

		pctx, cancel := context.WithTimeout(ctx, awaitCmdTimeout)
		c, info, derr := dialGridTerminalRef(pctx, gt, hexomux.DialOptions{})
		cancel()
		if derr != nil || info.State.Kind != hexomux.TerminalStateRunning {
			if c != nil {
				_ = c.Close()
			}
			return "", time.Since(start), fmt.Errorf("gone")
		}
		_ = c.Close()

		sc, _ := gridstore.ReadAgentState(muxGridStateDirFn(), gt.muxID, gt.termID)
		state := ""
		if sc != nil {
			state = sc.State
		}
		if state == string(tmux.AgentStateActive) {
			sawActive = true
		}
		if sawActive && state != "" && slices.Contains(until, state) {
			return state, time.Since(start), nil
		}
		if state == "" && filePath == "" {
			return "", time.Since(start), fmt.Errorf("terminal %d in mux %s has no agent state sidecar and no --file", gt.termID, gt.muxID)
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return "running", time.Since(start), nil
		}
		select {
		case <-ctx.Done():
			return "", time.Since(start), ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func runMuxGridPanes(cmd *cobra.Command, asJSON bool) error {
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, muxCmdTimeout)
	defer cancel()

	muxID := muxMuxFlagValue(cmd)
	var sockPath string
	if muxID != "" {
		if err := hexomux.ValidateMuxID(muxID); err != nil {
			return usageError(err)
		}
		var err error
		sockPath, err = muxGridMuxManagerFn().SocketPath(muxID)
		if err != nil {
			return err
		}
	} else {
		_, envSock := muxGridEnvFn()
		if envSock == "" {
			return usageError(errors.New("--mux <mux_id> or HEXOMUX_SOCKET is required"))
		}
		muxID = filepath.Base(filepath.Dir(envSock))
		if err := hexomux.ValidateMuxID(muxID); err != nil {
			return usageError(err)
		}
		sockPath = envSock
	}

	client, err := hexomux.Dial(ctx, sockPath, hexomux.DialOptions{Capabilities: hexomux.CapAllV1, ClientName: "xk-mux-panes"})
	if err != nil {
		return err
	}
	defer client.Close()

	terms, err := client.ListTerminals(ctx)
	if err != nil {
		return err
	}
	sort.Slice(terms, func(i, j int) bool { return terms[i].Ref.TerminalID < terms[j].Ref.TerminalID })

	hasMeta := client.NegotiatedCapabilities().Contains(hexomux.CapTerminalMetadata)
	agents := gridstore.ReadAllAgentStates(muxGridStateDirFn(), muxID)

	nowUnix := muxPanesNowFn().Unix()
	rows := make([]muxPanesRow, 0, len(terms))
	for _, tm := range terms {
		cmdStr := ""
		cwd := ""
		if hasMeta {
			if det, derr := client.DescribeTerminal(ctx, tm.Ref.TerminalID, nil); derr == nil {
				cwd = det.Cwd
				if det.ForegroundComm != nil {
					cmdStr = *det.ForegroundComm
				} else if len(det.Argv) > 0 {
					cmdStr = filepath.Base(det.Argv[0])
				}
			}
		}
		var statePtr, durPtr *string
		if sc, ok := agents[tm.Ref.TerminalID]; ok && sc.State != "" {
			st := sc.State
			statePtr = &st
			if (st == string(tmux.AgentStateIdle) || st == string(tmux.AgentStateWaiting)) && sc.StateAt > 0 {
				d := formatGridDuration(nowUnix - sc.StateAt)
				durPtr = &d
			}
		}
		rows = append(rows, muxPanesRow{
			Session:            muxID,
			WindowID:           tm.State.Kind.String(),
			WindowName:         tm.Title,
			Pane:               fmt.Sprintf("%d", tm.Ref.TerminalID),
			Command:            cmdStr,
			CWD:                cwd,
			AgentState:         statePtr,
			AgentStateDuration: durPtr,
		})
	}

	sink := newSink(cmd)
	if asJSON {
		return sink.Envelope(rows, nil)
	}

	w := tabwriter.NewWriter(sink.data, 2, 8, 2, ' ', 0)
	fmt.Fprintln(w, "MUX\tTERMINAL\tSTATE\tAGENT\tCOMMAND\tCWD")
	for _, r := range rows {
		agent := "-"
		if r.AgentState != nil {
			agent = *r.AgentState
			if r.AgentStateDuration != nil {
				agent += " (" + *r.AgentStateDuration + ")"
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Session, r.Pane, r.WindowID, agent, r.Command, r.CWD)
	}
	return w.Flush()
}

func formatGridDuration(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%dh", sec/3600)
}
