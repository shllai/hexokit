package operator

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"hexokit/internal/tabaddr"
	"hexokit/internal/validate"
)

const (
	// BriefSizeCap is the hard ceiling of a rendered brief, in bytes. A run's
	// brief rides one argv word and execve rejects a single word over 128 KiB.
	BriefSizeCap = 100 << 10
	// briefNotesShown is the most notes shown per affected item.
	briefNotesShown = 10
	// briefValueCap bounds one rendered scope/last value, in runes.
	briefValueCap = 500

	briefRoleLine = "You are a one-shot operator run. Act on what changed, note what you did, exit."
	// BriefTruncationMarker is the last line of a brief that was trimmed to
	// fit BriefSizeCap.
	BriefTruncationMarker = "[brief truncated to fit the size cap: other tracked items and older notes omitted]"

	briefNoChangedLine = "nothing flagged — manual render"
	briefGoneState     = "gone"
	briefNoReasons     = "no reason given"
	briefSep           = " · "

	// briefServerFlag is the placeholder the embedded run text carries where a
	// command takes its explicit tmux server; the renderer substitutes it.
	briefServerFlag = "-L <server>"
)

//go:embed brief_rules.md
var briefRules string

const briefExitContract = `Before exiting, append a note on each item you acted on:

    xk operator track note -L <server> <id> "<text>" --by run

A run that did nothing writes no note. The one exception is an item listed with a ` + "`failed <at>`" + ` reason: an earlier run failed on it and it was offered again. Note it either way — ` + "`retried after failure: <what you found or did>`" + ` — even when nothing needed doing; until a run note follows the failure note, the item stays flagged.

Then print exactly one final line to stdout, and nothing after it:

    outcome: <one-line summary>`

// ChangedItem is one item a run was woken for, with the reasons it was
// flagged. It is independent of how the check produced it.
type ChangedItem struct {
	ID      string
	Reasons []string
}

// BriefInput is everything the renderer reads: the loaded state, the server
// label and render time for the header, and the changed items. The renderer
// spawns nothing and writes nothing.
type BriefInput struct {
	State   *State
	Server  string
	Now     time.Time
	Changed []ChangedItem
	// CanonicalOrigin is the host's normalized origin (e.g. "https://…"). When
	// empty or invalid, pane items with a resolved window ID fall back to the
	// short `{server}/@N` form.
	CanonicalOrigin string
	// PaneWindows optionally maps pane ID ("%N") -> window ID ("@M") on Server
	// so RenderBrief stays pure (no tmux calls).
	PaneWindows map[string]string
}

type briefLayout struct {
	showOthers       bool
	notesShown       int
	userNotesDropped int
}

// RenderBrief renders the run brief as Markdown. For identical input the
// output is byte-identical. Past BriefSizeCap it drops the other-items lines,
// then shows fewer run notes per affected item, then drops the oldest user and
// chat notes, and ends with BriefTruncationMarker; the header, What changed,
// Rules and Exit contract are never dropped.
func RenderBrief(in BriefInput) string {
	layout := briefLayout{showOthers: true, notesShown: briefNotesShown}
	out := renderBriefLayout(in, layout)
	if len(out) <= BriefSizeCap {
		return out
	}
	layout.showOthers = false
	for {
		out = renderBriefLayout(in, layout) + BriefTruncationMarker + "\n"
		if len(out) <= BriefSizeCap {
			return out
		}
		switch {
		case layout.notesShown > 0:
			layout.notesShown--
		case layout.userNotesDropped < maxUserNotes(in):
			layout.userNotesDropped++
		default:
			return out
		}
	}
}

func maxUserNotes(in BriefInput) int {
	most := 0
	attempts, watches := scopedItems(in.State, in.Server, in.Changed)
	countUser := func(notes []Note) {
		count := 0
		for _, n := range notes {
			if n.By == ByUser || n.By == ByChat {
				count++
			}
		}
		most = max(most, count)
	}
	for _, a := range attempts {
		countUser(a.Notes)
	}
	for _, w := range watches {
		countUser(w.Notes)
	}
	return most
}

func isHostBriefScope(server string) bool {
	return server == "" || server == HostScope
}

func briefHeaderServer(server string) string {
	if isHostBriefScope(server) {
		return "host"
	}
	return ServerLabel(server)
}

func briefFlagServer(server string) string {
	if isHostBriefScope(server) {
		return DefaultServer
	}
	return ServerLabel(server)
}

func scopedItems(st *State, server string, changed []ChangedItem) ([]Attempt, []Watch) {
	if st == nil {
		return nil, nil
	}
	changedSet := make(map[string]bool, len(changed))
	for _, c := range changed {
		if c.ID != "" {
			changedSet[c.ID] = true
		}
	}
	hostScope := isHostBriefScope(server)
	var attempts []Attempt
	for _, a := range st.Attempts {
		if (!hostScope && a.Workspace == server) || changedSet[a.ID] {
			attempts = append(attempts, a)
		}
	}
	var watches []Watch
	for _, w := range st.Watches {
		if hostScope {
			if w.Workspace == "" || changedSet[w.ID] {
				watches = append(watches, w)
			}
			continue
		}
		if w.Workspace == server || changedSet[w.ID] {
			watches = append(watches, w)
		}
	}
	return attempts, watches
}

func renderBriefLayout(in BriefInput, layout briefLayout) string {
	attempts, watches := scopedItems(in.State, in.Server, in.Changed)
	now := in.Now.UTC()
	affected := affectedSet(attempts, watches, in.Changed)

	var b strings.Builder
	writeBriefHeader(&b, in)
	writeWhatChanged(&b, in, attempts, watches, in.Changed)
	writeAffected(&b, in, attempts, watches, affected, now, layout)
	writeOthers(&b, attempts, watches, affected, layout.showOthers)
	flag := "-L " + briefFlagServer(in.Server)
	writeSection(&b, "Rules", withServerFlag(briefRules, flag))
	writeSection(&b, "Exit contract", withServerFlag(briefExitContract, flag))
	return b.String()
}

func withServerFlag(text, flag string) string {
	return strings.ReplaceAll(text, briefServerFlag, flag)
}

func writeBriefHeader(b *strings.Builder, in BriefInput) {
	fmt.Fprintf(b, "# Operator run brief\n\n- server: %s\n- rendered: %s\n\n%s\n\n",
		briefHeaderServer(in.Server), in.Now.UTC().Format(time.RFC3339), briefRoleLine)
}

func writeSection(b *strings.Builder, title, body string) {
	fmt.Fprintf(b, "## %s\n\n%s\n\n", title, strings.TrimRight(body, "\n"))
}

func writeWhatChanged(b *strings.Builder, in BriefInput, attempts []Attempt, watches []Watch, changed []ChangedItem) {
	b.WriteString("## What changed\n\n")
	if len(changed) == 0 {
		b.WriteString(briefNoChangedLine + "\n\n")
		return
	}
	for _, c := range changed {
		kind := briefGoneState
		tabURL := ""
		if i := indexOfAttempt(attempts, c.ID); i >= 0 {
			kind = "attempt"
			tabURL = attemptTabURL(in, attempts[i])
		} else if i := indexOfWatch(watches, c.ID); i >= 0 {
			kind = string(watches[i].Kind)
			tabURL = watchTabURL(in, watches[i])
		}
		row := []string{c.ID, kind}
		if len(c.Reasons) > 0 {
			row = append(row, strings.Join(c.Reasons, "; "))
		} else if kind != briefGoneState {
			row = append(row, briefNoReasons)
		}
		if tabURL != "" {
			row = append(row, tabURL)
		}
		b.WriteString("- " + strings.Join(row, briefSep) + "\n")
	}
	b.WriteString("\n")
}

func attemptTabURL(in BriefInput, a Attempt) string {
	srv := a.Workspace
	if srv == "" {
		srv = in.Server
	}
	return briefTabURL(srv, in.CanonicalOrigin, in.PaneWindows, a.Pane, "")
}

func watchTabURL(in BriefInput, w Watch) string {
	if w.Kind != WatchKindPane {
		return ""
	}
	srv := w.Workspace
	if srv == "" {
		srv = in.Server
	}
	win := strings.TrimSpace(scopeString(w.Scope, "window"))
	if win == "" {
		win = strings.TrimSpace(scopeString(w.Scope, "window_id"))
	}
	return briefTabURL(srv, in.CanonicalOrigin, in.PaneWindows, scopeString(w.Scope, "pane"), win)
}

func affectedSet(attempts []Attempt, watches []Watch, changed []ChangedItem) map[string]bool {
	affected := map[string]bool{}
	for _, c := range changed {
		if indexOfAttempt(attempts, c.ID) >= 0 || indexOfWatch(watches, c.ID) >= 0 {
			affected[c.ID] = true
		}
	}
	return affected
}

func writeAffected(b *strings.Builder, in BriefInput, attempts []Attempt, watches []Watch, affected map[string]bool, now time.Time, layout briefLayout) {
	b.WriteString("## Affected items\n\n")
	wrote := false
	for _, a := range attempts {
		if !affected[a.ID] {
			continue
		}
		writeAttemptBlock(b, a, attemptTabURL(in, a), layout)
		wrote = true
	}
	for _, w := range watches {
		if !affected[w.ID] {
			continue
		}
		writeWatchBlock(b, w, watchTabURL(in, w), layout)
		wrote = true
	}
	if !wrote {
		b.WriteString("none\n\n")
	}
}

func briefTabURL(server, canonicalOrigin string, paneWindows map[string]string, paneID, fallbackWindow string) string {
	if isHostBriefScope(server) {
		return ""
	}
	var windowID string
	if paneID != "" && len(paneWindows) > 0 {
		windowID = strings.TrimSpace(paneWindows[paneID])
	}
	if windowID == "" {
		windowID = fallbackWindow
	}
	if windowID == "" || validate.ValidateWindowID(windowID, "Window ID") != "" {
		return ""
	}
	srv := ServerLabel(server)
	if validate.ValidateServerName(srv) != "" {
		return ""
	}
	if origin := strings.TrimSpace(canonicalOrigin); origin != "" {
		if u, err := tabaddr.FormatCanonicalURL(origin, srv, windowID, ""); err == nil {
			return u
		}
	}
	return tabaddr.FormatShort("", srv, windowID, "")
}

func writeAttemptBlock(b *strings.Builder, a Attempt, tabURL string, layout briefLayout) {
	fmt.Fprintf(b, "### %s (attempt)\n\n", a.ID)
	fmt.Fprintf(b, "- queue: %s\n", briefAttemptLine(a))
	fmt.Fprintf(b, "- state: %s\n", attemptListState(a))
	if a.Workspace != "" {
		fmt.Fprintf(b, "- workspace: %s\n", a.Workspace)
	}
	if a.IssueKey != "" {
		fmt.Fprintf(b, "- issue_key: %s\n", a.IssueKey)
	}
	if tabURL != "" {
		fmt.Fprintf(b, "- tab_url: %s\n", tabURL)
	}
	scope := map[string]interface{}{}
	if a.Pane != "" {
		scope["pane"] = a.Pane
	}
	if a.Repo != "" {
		scope["repo"] = a.Repo
	}
	if a.Session != "" {
		scope["session"] = a.Session
	}
	if a.Branch != "" {
		scope["branch"] = a.Branch
	}
	if a.Worktree != "" {
		scope["worktree"] = a.Worktree
	}
	if a.Change != "" {
		scope["change"] = a.Change
	}
	if a.Stage != "" {
		scope["stage"] = a.Stage
	}
	if a.Agent != "" {
		scope["agent"] = a.Agent
	}
	if a.StopStage != "" {
		scope["stop_stage"] = a.StopStage
	}
	fmt.Fprintf(b, "- scope: %s\n", briefMap(scope, true))
	if a.PR != nil {
		fmt.Fprintf(b, "- pr: #%d (%s", a.PR.Number, a.PR.RepoNWO)
		if a.PR.Terminal != "" {
			fmt.Fprintf(b, ", terminal=%s", a.PR.Terminal)
		}
		b.WriteString(")\n")
		if a.PR.Then != "" {
			fmt.Fprintf(b, "- then: %s\n", a.PR.Then)
		}
		fmt.Fprintf(b, "- last: %s\n", briefMap(a.PR.Last, false))
		fmt.Fprintf(b, "- unchanged: %d\n", a.PR.Unchanged)
	}
	writeNotes(b, a.Notes, layout)
	b.WriteString("\n")
}

func briefAttemptLine(a Attempt) string {
	mode := a.EffectiveMergeMode()
	stop := a.StopStage
	if stop == "" {
		stop = "null"
	}
	line := fmt.Sprintf("mode %s; stop_stage %s", mode, stop)
	if a.Plain {
		line += "; plain"
	}
	if a.Base != "" {
		line += "; base " + a.Base
	}
	switch {
	case a.Task != "":
		line += "; task " + strconv.Quote(a.Task)
	case a.Change != "":
		line += "; change " + a.Change
	default:
		line += "; bare agent"
	}
	line += fmt.Sprintf("; auto_merge %t", a.EffectiveAutoMerge())
	return line
}

func writeWatchBlock(b *strings.Builder, w Watch, tabURL string, layout briefLayout) {
	fmt.Fprintf(b, "### %s (%s)\n\n", w.ID, w.Kind)
	fmt.Fprintf(b, "- state: %s\n", watchListState(w))
	if w.Workspace != "" {
		fmt.Fprintf(b, "- workspace: %s\n", w.Workspace)
	}
	if tabURL != "" {
		fmt.Fprintf(b, "- tab_url: %s\n", tabURL)
	}
	fmt.Fprintf(b, "- probe: %s\n", w.Probe.Mode)
	fmt.Fprintf(b, "- check_every: %s\n", briefOptional(w.CheckEvery))
	fmt.Fprintf(b, "- done_when: %s\n", briefOptional(w.DoneWhen))
	fmt.Fprintf(b, "- then: %s\n", briefOptional(w.Then))
	scope := w.Scope
	memo, _ := scope[ScopeMemo].(map[string]interface{})
	if memo != nil {
		scope = make(map[string]interface{}, len(w.Scope))
		for k, v := range w.Scope {
			if k != ScopeMemo {
				scope[k] = v
			}
		}
	}
	fmt.Fprintf(b, "- scope: %s\n", briefMap(scope, true))
	if len(memo) > 0 {
		fmt.Fprintf(b, "- memo: %s\n", briefMap(memo, true))
	}
	fmt.Fprintf(b, "- last: %s\n", briefMap(w.Last, false))
	fmt.Fprintf(b, "- unchanged: %d\n", w.Unchanged)
	writeNotes(b, w.Notes, layout)
	b.WriteString("\n")
}

func writeNotes(b *strings.Builder, notes []Note, layout briefLayout) {
	if len(notes) == 0 {
		b.WriteString("- notes: none\n")
		return
	}
	b.WriteString("- notes:\n")
	cut := max(len(notes)-layout.notesShown, 0)
	dropUser := 0
	if layout.notesShown == 0 {
		dropUser = layout.userNotesDropped
	}
	var shown []Note
	for i, n := range notes {
		if i >= cut {
			shown = append(shown, n)
			continue
		}
		if n.By != ByUser && n.By != ByChat {
			continue
		}
		if dropUser > 0 {
			dropUser--
			continue
		}
		shown = append(shown, n)
	}
	if omitted := len(notes) - len(shown); omitted > 0 {
		fmt.Fprintf(b, "  (+%d earlier notes)\n", omitted)
	}
	for _, n := range shown {
		text := strings.ReplaceAll(n.Text, "\n", "\n    ")
		fmt.Fprintf(b, "  - %s%s%s%s%s\n", n.At, briefSep, n.By, briefSep, text)
	}
}

// AttemptBlock renders one attempt's brief block with every note.
func AttemptBlock(a Attempt) string {
	var b strings.Builder
	writeAttemptBlock(&b, a, "", briefLayout{notesShown: len(a.Notes)})
	return b.String()
}

// WatchBlock renders one watch's brief block with every note.
func WatchBlock(w Watch) string {
	var b strings.Builder
	writeWatchBlock(&b, w, "", briefLayout{notesShown: len(w.Notes)})
	return b.String()
}

func writeOthers(b *strings.Builder, attempts []Attempt, watches []Watch, affected map[string]bool, show bool) {
	b.WriteString("## Other tracked items\n\n")
	if !show {
		b.WriteString("omitted\n\n")
		return
	}
	wrote := false
	for _, a := range attempts {
		if affected[a.ID] {
			continue
		}
		fmt.Fprintf(b, "- %s%s%s%s%s\n", a.ID, briefSep, "attempt", briefSep, attemptListState(a))
		wrote = true
	}
	for _, w := range watches {
		if affected[w.ID] {
			continue
		}
		fmt.Fprintf(b, "- %s%s%s%s%s\n", w.ID, briefSep, w.Kind, briefSep, watchListState(w))
		wrote = true
	}
	if !wrote {
		b.WriteString("none\n")
	}
	b.WriteString("\n")
}

func briefOptional(s *string) string {
	if s == nil || *s == "" {
		return "—"
	}
	return *s
}

func briefMap(m map[string]interface{}, skipNull bool) string {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if skipNull && v == nil {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return "—"
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + briefValue(m[k])
	}
	return strings.Join(parts, ", ")
}

func briefValue(v interface{}) string {
	raw, err := json.Marshal(v)
	s := string(raw)
	if err != nil {
		s = fmt.Sprintf("%v", v)
	}
	if r := []rune(s); len(r) > briefValueCap {
		s = string(r[:briefValueCap]) + "…"
	}
	return s
}
