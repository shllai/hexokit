package api

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"hexokit/internal/cron"
	"hexokit/internal/daemon"
	"hexokit/internal/operator"
	"hexokit/internal/operatorloop"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"
)

// operator_activity.go — the read side of the Activity tab. GET
// /api/operator/activity?server=<name> joins the operator-loop entries' own
// cron-log lines with the check record and run record each fire left under the
// server's runs dir; GET /api/operator/runs/{server}/{id}/brief|log serves a
// run's brief and log contents. Everything is derived from plain files at
// request time (the daemon holds nothing), and every route is a read.

const (
	// maxActivityRows is the newest-first row cap; it matches
	// operatorloop.CheckRetention, past which a row has no check record.
	maxActivityRows = operatorloop.CheckRetention

	// maxRunFileBytes caps a served run file: the brief's head or the log's
	// tail.
	maxRunFileBytes = 256 * 1024

	// truncatedHeader flags a run file served short of its full length.
	truncatedHeader = "X-Rk-Truncated"

	// serverAll requests host-wide merged views across all workspaces.
	serverAll = "all"
)

// activityCheck is a row's check record: what the fire's check found. items
// counts distinct item ids across changes and open.
type activityCheck struct {
	CheckedAt string                 `json:"checked_at"`
	Changed   bool                   `json:"changed"`
	Changes   []operator.CheckDelta  `json:"changes"`
	Open      []operator.CheckDelta  `json:"open"`
	Notices   []operator.CheckNotice `json:"notices"`
	Items     int                    `json:"items"`
}

// activityRun is a row's run record plus which run files exist.
type activityRun struct {
	ID   string                   `json:"id"`
	Pass *operatorloop.PassRecord `json:"pass,omitempty"`
	// Suppressed lists the reasons the fire's judgment set dropped because
	// their kind had gone quiet on the item.
	Suppressed []operatorloop.Suppression `json:"suppressed,omitempty"`
	Outcome    string                      `json:"outcome,omitempty"`
	Lost       string                      `json:"lost,omitempty"`
	ExitCode   *int                        `json:"exit_code,omitempty"`
	StartedAt  string                      `json:"started_at,omitempty"`
	EndedAt    string                      `json:"ended_at,omitempty"`
	DurationS  int64                       `json:"duration_s"`
	Stream     *operatorloop.RunStreamMeta `json:"stream,omitempty"`
	Queued     bool                        `json:"queued,omitempty"`
	HasBrief   bool                        `json:"has_brief"`
	HasLog     bool                        `json:"has_log"`
}

// activityRow is one fire. Fire is the id joining the check and run records:
// the line's fire id, else its run id. Rung is the ladder position at the line.
type activityRow struct {
	Server  string         `json:"server,omitempty"`
	TS      int64          `json:"ts"`
	Entry   string         `json:"entry"`
	Reason  string         `json:"reason"`
	Outcome string         `json:"outcome"`
	Rung    int            `json:"rung"`
	Fire    string         `json:"fire,omitempty"`
	Running bool           `json:"running,omitempty"`
	Queued  bool           `json:"queued,omitempty"`
	Check   *activityCheck `json:"check,omitempty"`
	Run     *activityRun   `json:"run,omitempty"`
}

type activityInFlight struct {
	ID        string `json:"id"`
	StartedAt string `json:"started_at"`
}

type activityResponse struct {
	Server   string            `json:"server"`
	InFlight *activityInFlight `json:"in_flight"`
	Rows     []activityRow     `json:"rows"`
}

// listRunWindows lists the server's live run windows through the test seam;
// tmux.ListOperatorRunWindows carries its own timeout.
func (s *Server) listRunWindows(ctx context.Context, server string) ([]tmux.RunWindow, error) {
	if s.listRunWindowsFn != nil {
		return s.listRunWindowsFn(ctx, server)
	}
	return tmux.ListOperatorRunWindows(ctx, server)
}

// operatorRunsDir resolves a server's runs dir through the cronRunsDirFn seam;
// an unwired seam (the test router) has no runs dir.
func (s *Server) operatorRunsDir(ctx context.Context, server string) (string, error) {
	if s.cronRunsDirFn == nil {
		return "", errors.New("runs directory unavailable")
	}
	return s.cronRunsDirFn(ctx, server)
}

// handleOperatorActivity serves GET /api/operator/activity. 400 for a bad
// server name; an absent log, entries file or runs dir is 200 with no rows.
// Reads host operator/loop.log filtered to server (falling back to legacy
// cron/<server>.log when loop.log has no rows for server), and queries
// rk-daemon run windows filtered by Workspace (falling back to legacy server).
func (s *Server) handleOperatorActivity(w http.ResponseWriter, r *http.Request) {
	server := r.URL.Query().Get("server")
	if msg := validate.ValidateServerName(server); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if server == serverAll {
		s.handleOperatorActivityAll(w, r)
		return
	}
	out := activityResponse{Server: server, Rows: []activityRow{}}
	runsDir, err := s.operatorRunsDir(r.Context(), server)
	if err != nil {
		runsDir = ""
	}

	var (
		rows        []activityRow
		entries     []cron.Entry
		legacyLines []cron.LogLine
		hostLines   []operatorloop.HostLogLine
	)
	if hostLogPath, err := s.hostLoopLogPath(); err == nil {
		hostLines = operatorloop.HostLogForServer(operatorloop.ReadHostLog(hostLogPath), server)
	}
	if len(hostLines) > 0 {
		rows = hostLoopActivityRows(hostLines)
	} else {
		dir, err := s.cronDir()
		if err != nil {
			s.logger.Error("failed to resolve cron dir for operator activity", "server", server, "error", err)
			writeError(w, http.StatusInternalServerError, "failed to resolve cron dir")
			return
		}
		if path, err := cron.EntriesPath(dir, server); err == nil {
			entries, _ = cron.LoadEntries(path)
		}
		if path, err := cron.LogPath(dir, server); err == nil {
			legacyLines = cron.ReadLog(path)
		}
		rows = loopActivityRows(entries, legacyLines)
	}

	if len(rows) > maxActivityRows {
		rows = rows[:maxActivityRows]
	}
	for i := range rows {
		joinActivityRecords(runsDir, &rows[i])
	}

	if wins := s.activityRunWindows(r.Context(), server, runsDir); len(wins) > 0 {
		id := wins[0].RunID
		running, started := runningActivityRow(runsDir, id, entries, legacyLines, hostLines)
		out.InFlight = &activityInFlight{ID: id, StartedAt: started}
		if !hasFire(rows, id) {
			rows = append([]activityRow{running}, rows...)
		}
	} else if qRow, ok := queuedActivityRow(server, runsDir, hostLines, entries, legacyLines); ok && !hasFire(rows, qRow.Fire) {
		rows = append([]activityRow{qRow}, rows...)
	}
	out.Rows = rows
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleOperatorActivityAll(w http.ResponseWriter, r *http.Request) {
	out := activityResponse{Server: serverAll, Rows: []activityRow{}}
	var allHostLines []operatorloop.HostLogLine
	if hostLogPath, err := s.hostLoopLogPath(); err == nil {
		allHostLines = operatorloop.ReadHostLog(hostLogPath)
	}

	hostLinesBySrv := map[string][]operatorloop.HostLogLine{}
	for _, l := range allHostLines {
		hostLinesBySrv[l.Server] = append(hostLinesBySrv[l.Server], l)
	}

	var cronSlugs []string
	if dir, err := s.cronDir(); err == nil {
		if slugs, derr := listCronServerSlugs(dir); derr == nil {
			cronSlugs = slugs
		}
	}

	var rows []activityRow
	if len(allHostLines) > 0 {
		for srv, lines := range hostLinesBySrv {
			srvRows := hostLoopActivityRows(lines)
			for i := range srvRows {
				srvRows[i].Server = srv
			}
			rows = append(rows, srvRows...)
		}
	} else if dir, err := s.cronDir(); err == nil && len(cronSlugs) > 0 {
		for _, srv := range cronSlugs {
			var entries []cron.Entry
			var legacyLines []cron.LogLine
			if path, perr := cron.EntriesPath(dir, srv); perr == nil {
				entries, _ = cron.LoadEntries(path)
			}
			if path, perr := cron.LogPath(dir, srv); perr == nil {
				legacyLines = cron.ReadLog(path)
			}
			srvRows := loopActivityRows(entries, legacyLines)
			for i := range srvRows {
				srvRows[i].Server = srv
			}
			rows = append(rows, srvRows...)
		}
	}

	sort.SliceStable(rows, func(i, j int) bool { return rows[i].TS > rows[j].TS })
	if len(rows) > maxActivityRows {
		rows = rows[:maxActivityRows]
	}

	runsDirs := map[string]string{}
	runsDirFor := func(srv string) string {
		if srv == "" {
			return ""
		}
		if dir, ok := runsDirs[srv]; ok {
			return dir
		}
		dir, err := s.operatorRunsDir(r.Context(), srv)
		if err != nil {
			dir = ""
		}
		runsDirs[srv] = dir
		return dir
	}

	for i := range rows {
		joinActivityRecords(runsDirFor(rows[i].Server), &rows[i])
	}

	candidateScopes := make([]string, 0, len(hostLinesBySrv)+len(cronSlugs)+1)
	seenScope := map[string]bool{operator.HostScope: true}
	candidateScopes = append(candidateScopes, operator.HostScope)
	for srv := range hostLinesBySrv {
		if srv != "" && !seenScope[srv] {
			seenScope[srv] = true
			candidateScopes = append(candidateScopes, srv)
		}
	}
	for _, srv := range cronSlugs {
		if srv != "" && !seenScope[srv] {
			seenScope[srv] = true
			candidateScopes = append(candidateScopes, srv)
		}
	}
	sort.Strings(candidateScopes)

	var leadRows []activityRow
	if wins, err := s.listRunWindows(r.Context(), daemon.ActiveServerSocket()); err == nil && len(wins) > 0 {
		for _, win := range wins {
			srv := win.Workspace
			rDir := runsDirFor(srv)
			if srv == "" && operatorloop.ValidRunID(win.RunID) {
				for _, scope := range candidateScopes {
					candDir := runsDirFor(scope)
					if candDir != "" && runFileExists(operatorloop.RecordPath, candDir, win.RunID) {
						srv = scope
						rDir = candDir
						break
					}
				}
			}
			running, started := runningActivityRow(rDir, win.RunID, nil, nil, hostLinesBySrv[srv])
			if srv == "" && running.Run != nil {
				if p, perr := operatorloop.RecordPath(rDir, win.RunID); perr == nil {
					if rec, rerr := operatorloop.ReadRecord(p); rerr == nil {
						srv = rec.Server
					}
				}
			}
			running.Server = srv
			if out.InFlight == nil {
				out.InFlight = &activityInFlight{ID: win.RunID, StartedAt: started}
			}
			if !hasFire(rows, win.RunID) && !hasFire(leadRows, win.RunID) {
				leadRows = append(leadRows, running)
			}
		}
	}
	for _, scope := range candidateScopes {
		if qRow, ok := queuedActivityRow(scope, runsDirFor(scope), hostLinesBySrv[scope], nil, nil); ok {
			if !hasFire(rows, qRow.Fire) && !hasFire(leadRows, qRow.Fire) {
				qRow.Server = scope
				leadRows = append(leadRows, qRow)
			}
		}
	}
	if len(leadRows) > 0 {
		rows = append(leadRows, rows...)
	}
	if rows == nil {
		rows = []activityRow{}
	}
	out.Rows = rows
	writeJSON(w, http.StatusOK, out)
}

func listCronServerSlugs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var slugs []string
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		var slug string
		switch {
		case strings.HasSuffix(name, ".cursor.yaml"):
			continue
		case strings.HasSuffix(name, ".yaml"):
			slug = strings.TrimSuffix(name, ".yaml")
		case strings.HasSuffix(name, ".log"):
			slug = strings.TrimSuffix(name, ".log")
		default:
			continue
		}
		if cron.ValidSlug(slug) && !seen[slug] {
			seen[slug] = true
			slugs = append(slugs, slug)
		}
	}
	sort.Strings(slugs)
	return slugs, nil
}

func (s *Server) activityRunWindows(ctx context.Context, server, runsDir string) []tmux.RunWindow {
	hostServer := daemon.ActiveServerSocket()
	if wins, err := s.listRunWindows(ctx, hostServer); err == nil {
		if matched := filterRunWindowsForServer(wins, server, runsDir); len(matched) > 0 {
			return matched
		}
	}
	if server != hostServer {
		if wins, err := s.listRunWindows(ctx, server); err == nil {
			if matched := filterRunWindowsForServer(wins, server, runsDir); len(matched) > 0 {
				return matched
			}
		}
	}
	return nil
}

func filterRunWindowsForServer(wins []tmux.RunWindow, server, runsDir string) []tmux.RunWindow {
	var out []tmux.RunWindow
	for _, w := range wins {
		if w.Workspace == server {
			out = append(out, w)
			continue
		}
		if w.Workspace == "" && runsDir != "" && runFileExists(operatorloop.RecordPath, runsDir, w.RunID) {
			out = append(out, w)
		}
	}
	return out
}

func hostLoopActivityRows(lines []operatorloop.HostLogLine) []activityRow {
	rows := make([]activityRow, 0, len(lines))
	rungs := operatorloop.HostLoopRungs(lines)
	for i, l := range lines {
		fire := l.Fire
		if fire == "" {
			fire = l.Run
		}
		rows = append(rows, activityRow{
			TS: l.TS, Entry: "host", Reason: l.Reason, Outcome: l.Outcome, Rung: rungs[i], Fire: fire,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].TS < rows[j].TS })
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows
}

// loopActivityRows turns every operator-loop entry's own log lines into rows,
// newest first, each carrying the ladder rung in effect at its line.
func loopActivityRows(entries []cron.Entry, lines []cron.LogLine) []activityRow {
	rows := []activityRow{}
	for _, e := range entries {
		if !e.IsLoop() {
			continue
		}
		own := cron.OwnDeliveries(lines, e.ID)
		rungs := cron.LoopRungs(own)
		for i, l := range own {
			fire := l.Fire
			if fire == "" {
				fire = l.Run
			}
			rows = append(rows, activityRow{
				TS: l.TS, Entry: l.Entry, Reason: l.Reason, Outcome: l.Outcome, Rung: rungs[i], Fire: fire,
			})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].TS < rows[j].TS })
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows
}

// joinActivityRecords attaches the check and run records named by the row's
// fire id. An unreadable record is simply absent.
func joinActivityRecords(runsDir string, row *activityRow) {
	if runsDir == "" || !operatorloop.ValidRunID(row.Fire) {
		return
	}
	row.Check = readActivityCheck(runsDir, row.Fire)
	row.Run, _ = readActivityRun(runsDir, row.Fire)
}

func readActivityCheck(runsDir, id string) *activityCheck {
	path, err := operatorloop.CheckRecordPath(runsDir, id)
	if err != nil {
		return nil
	}
	rec, err := operatorloop.ReadCheckRecord(path)
	if err != nil {
		return nil
	}
	ids := map[string]struct{}{}
	for _, d := range rec.Changes {
		ids[d.ID] = struct{}{}
	}
	for _, d := range rec.Open {
		ids[d.ID] = struct{}{}
	}
	return &activityCheck{
		CheckedAt: rec.CheckedAt, Changed: rec.Changed, Changes: nonNilDeltas(rec.Changes),
		Open: nonNilDeltas(rec.Open), Notices: nonNilNotices(rec.Notices), Items: len(ids),
	}
}

func nonNilDeltas(d []operator.CheckDelta) []operator.CheckDelta {
	if d == nil {
		return []operator.CheckDelta{}
	}
	return d
}

func nonNilNotices(n []operator.CheckNotice) []operator.CheckNotice {
	if n == nil {
		return []operator.CheckNotice{}
	}
	return n
}

// readActivityRun reads the run record and stats its brief and log. The record
// is also returned for callers that need its reason and times.
func readActivityRun(runsDir, id string) (*activityRun, operatorloop.Record) {
	path, err := operatorloop.RecordPath(runsDir, id)
	if err != nil {
		return nil, operatorloop.Record{}
	}
	rec, err := operatorloop.ReadRecord(path)
	if err != nil {
		return nil, operatorloop.Record{}
	}
	return &activityRun{
		ID: rec.ID, Pass: rec.Pass, Suppressed: rec.Suppressed, Outcome: rec.Outcome, Lost: rec.Lost, ExitCode: rec.ExitCode,
		StartedAt: rec.StartedAt, EndedAt: rec.EndedAt, DurationS: int64(rec.Duration() / time.Second),
		Stream:   rec.Stream,
		Queued:   rec.Queued,
		HasBrief: runFileExists(operatorloop.BriefPath, runsDir, id),
		HasLog:   runFileExists(operatorloop.LogPath, runsDir, id),
	}, rec
}

func runFileExists(pathFn func(dir, id string) (string, error), dir, id string) bool {
	path, err := pathFn(dir, id)
	if err != nil {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// runningActivityRow builds the synthetic newest row for a run in flight: it
// has no log line until transcription, so its row comes from its records. The
// second return is the run's start time for the in_flight header.
func runningActivityRow(runsDir, id string, entries []cron.Entry, lines []cron.LogLine, hostLines []operatorloop.HostLogLine) (activityRow, string) {
	row := activityRow{Running: true, Fire: id, TS: time.Now().Unix()}
	started := ""
	if runsDir == "" || !operatorloop.ValidRunID(id) {
		return row, started
	}
	row.Check = readActivityCheck(runsDir, id)
	run, rec := readActivityRun(runsDir, id)
	row.Run = run
	if run == nil {
		return row, started
	}
	row.Entry = rec.Entry
	row.Reason = rec.Reason
	if row.Reason == "" {
		row.Reason = string(cron.FireSchedule)
	}
	started = rec.StartedAt
	if started == "" {
		started = rec.FiredAt
	}
	if t, err := time.Parse(time.RFC3339, rec.FiredAt); err == nil {
		row.TS = t.Unix()
	}
	if len(hostLines) > 0 {
		row.Rung = operatorloop.HostLoopLadder(hostLines, operatorloop.HostLoopMin, operatorloop.HostLoopMax, time.Unix(row.TS, 0)).Rung
		return row, started
	}
	for _, e := range entries {
		if e.ID == rec.Entry && e.IsLoop() {
			row.Rung = cron.LoopLadder(e, lines).Rung
		}
	}
	return row, started
}

func queuedActivityRow(server, runsDir string, hostLines []operatorloop.HostLogLine, entries []cron.Entry, lines []cron.LogLine) (activityRow, bool) {
	if runsDir == "" {
		return activityRow{}, false
	}
	dirEntries, err := os.ReadDir(runsDir)
	if err != nil {
		return activityRow{}, false
	}
	for i := len(dirEntries) - 1; i >= 0; i-- {
		name := dirEntries[i].Name()
		if dirEntries[i].IsDir() || len(name) <= 5 || name[len(name)-5:] != ".json" || (len(name) > 11 && name[len(name)-11:] == ".check.json") {
			continue
		}
		id := name[:len(name)-5]
		if !operatorloop.ValidRunID(id) {
			continue
		}
		run, rec := readActivityRun(runsDir, id)
		if run == nil || !rec.Queued || rec.Ended() || rec.Logged || (rec.Server != "" && rec.Server != server) {
			continue
		}
		row := activityRow{
			Queued:  true,
			Fire:    id,
			Entry:   rec.Entry,
			Reason:  rec.Reason,
			Outcome: "queued",
			TS:      time.Now().Unix(),
			Check:   readActivityCheck(runsDir, id),
			Run:     run,
		}
		if row.Reason == "" {
			row.Reason = string(cron.FireSchedule)
		}
		if t, err := time.Parse(time.RFC3339, rec.FiredAt); err == nil {
			row.TS = t.Unix()
		}
		if len(hostLines) > 0 {
			row.Rung = operatorloop.HostLoopLadder(hostLines, operatorloop.HostLoopMin, operatorloop.HostLoopMax, time.Unix(row.TS, 0)).Rung
		} else {
			for _, e := range entries {
				if e.ID == rec.Entry && e.IsLoop() {
					row.Rung = cron.LoopLadder(e, lines).Rung
				}
			}
		}
		return row, true
	}
	return activityRow{}, false
}

func hasFire(rows []activityRow, id string) bool {
	for _, r := range rows {
		if r.Fire == id {
			return true
		}
	}
	return false
}

// handleOperatorRunFile serves GET /api/operator/runs/{server}/{id}/brief and
// .../log as raw text. The server and run id are validated and the path is
// built only by the operatorloop helpers, so no caller-supplied segment reaches
// the filesystem. 400 for a bad server or id; 404 when the file is absent.
func (s *Server) handleOperatorRunFile(pathFn func(dir, id string) (string, error), tail bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		server, id := chi.URLParam(r, "server"), chi.URLParam(r, "id")
		if msg := validate.ValidateServerName(server); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		if !operatorloop.ValidRunID(id) {
			writeError(w, http.StatusBadRequest, "invalid run id")
			return
		}
		dir, err := s.operatorRunsDir(r.Context(), server)
		if err != nil {
			writeError(w, http.StatusNotFound, "no run files for this server")
			return
		}
		path, err := pathFn(dir, id)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid run id")
			return
		}
		data, truncated, err := readCapped(path, maxRunFileBytes, tail)
		if errors.Is(err, fs.ErrNotExist) {
			writeError(w, http.StatusNotFound, "run file not found")
			return
		}
		if err != nil {
			s.logger.Error("failed to read operator run file", "server", server, "run", id, "error", err)
			writeError(w, http.StatusInternalServerError, "failed to read run file")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if truncated {
			w.Header().Set(truncatedHeader, "true")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// readCapped reads at most max bytes of a regular file: its head, or its tail
// when tail is set. truncated reports that bytes were left out. The cut is
// moved off a split UTF-8 sequence so the body stays valid text.
func readCapped(path string, max int64, tail bool) (data []byte, truncated bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, false, fs.ErrNotExist
	}
	size := st.Size()
	if tail && size > max {
		if _, err := f.Seek(size-max, io.SeekStart); err != nil {
			return nil, false, err
		}
		truncated = true
	}
	data, err = io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > max {
		data, truncated = data[:max], true
	}
	if !truncated {
		return data, false, nil
	}
	if tail {
		for len(data) > 0 && !utf8.RuneStart(data[0]) {
			data = data[1:]
		}
	} else {
		for n := len(data); n > 0 && n > len(data)-utf8.UTFMax; n-- {
			if utf8.RuneStart(data[n-1]) {
				if !utf8.FullRune(data[n-1:]) {
					data = data[:n-1]
				}
				break
			}
		}
	}
	return data, true, nil
}
