package operatorloop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/cron"
	"hexokit/internal/filelock"
	"hexokit/internal/fsatomic"
)

const (
	// HostLogFileName is the single host-level operator loop delivery log under
	// <state home>/operator/loop.log.
	HostLogFileName = "loop.log"

	// hostLoopLockFileName serializes all appends and trims to loop.log.
	hostLoopLockFileName = "host-loop.lock"

	// MaxHostLogLines caps loop.log via atomic tail trim.
	MaxHostLogLines = 500

	// HostLoopMin and HostLoopMax bound the host-level check backoff ladder.
	HostLoopMin = 3 * time.Minute
	HostLoopMax = 24 * time.Minute

	hostLogLockTimeout = 5 * time.Second
)

// HostLogLine is one entry in <state home>/operator/loop.log.
type HostLogLine struct {
	TS      int64  `json:"ts"`
	Server  string `json:"server"`
	Reason  string `json:"reason"`
	Outcome string `json:"outcome"`
	Fire    string `json:"fire,omitempty"`
	Run     string `json:"run,omitempty"`
}

// HostLogPath resolves <state home>/operator/loop.log.
func HostLogPath() (string, error) {
	root, err := apphome.StateDir()
	if err != nil {
		return "", fmt.Errorf("resolving host loop log path: %w", err)
	}
	return filepath.Join(root, "operator", HostLogFileName), nil
}

func hostLoopLockPath(logPath string) string {
	return filepath.Join(filepath.Dir(logPath), hostLoopLockFileName)
}

func acquireHostLoopLock(logPath string) (func(), error) {
	lockPath := hostLoopLockPath(logPath)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		return nil, fmt.Errorf("cannot open lock %s: %w", lockPath, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostLogLockTimeout)
	defer cancel()
	if err := filelock.Exclusive(ctx, f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cannot lock %s: %w", lockPath, err)
	}
	return func() { _ = f.Close() }, nil
}

// AppendHostLog appends line to loop.log under host-loop.lock, deduping by
// non-empty line.Run and capping the file at MaxHostLogLines via atomic trim.
func AppendHostLog(path string, line HostLogLine) error {
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return fmt.Errorf("cannot create %s: %w", filepath.Dir(path), err)
	}
	release, err := acquireHostLoopLock(path)
	if err != nil {
		return err
	}
	defer release()

	existing := ReadHostLog(path)
	if line.Run != "" && HasHostLogRun(existing, line.Run) {
		return nil
	}

	raw, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("marshaling host log line: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, fileMode)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	lines := append(existing, line)
	if len(lines) <= MaxHostLogLines {
		return nil
	}
	trimmed := lines[len(lines)-MaxHostLogLines:]
	var buf bytes.Buffer
	for _, l := range trimmed {
		b, merr := json.Marshal(l)
		if merr != nil {
			continue
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return fsatomic.WriteFile(path, buf.Bytes(), fileMode)
}

// ParseHostLog decodes JSON lines tolerantly, skipping blank or malformed lines.
func ParseHostLog(data []byte) []HostLogLine {
	var out []HostLogLine
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}
		var l HostLogLine
		if err := json.Unmarshal(raw, &l); err != nil {
			continue
		}
		out = append(out, l)
	}
	return out
}

// ReadHostLog reads loop.log tolerantly; absent or unreadable returns nil.
func ReadHostLog(path string) []HostLogLine {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return nil
	}
	return ParseHostLog(data)
}

// HasHostLogRun reports whether lines already carries a line for runID.
func HasHostLogRun(lines []HostLogLine, runID string) bool {
	if runID == "" {
		return false
	}
	for _, l := range lines {
		if l.Run == runID {
			return true
		}
	}
	return false
}

// HostLogForServer filters lines to those belonging to server in chronological order.
func HostLogForServer(lines []HostLogLine, server string) []HostLogLine {
	var out []HostLogLine
	for _, l := range lines {
		if l.Server == server {
			out = append(out, l)
		}
	}
	return out
}

// ToCronLogLines converts HostLogLines to cron.LogLine records (sharing entryID)
// so cron.LoopLadder and cron.LoopRungs can evaluate them without duplication.
func ToCronLogLines(lines []HostLogLine, entryID string) []cron.LogLine {
	out := make([]cron.LogLine, len(lines))
	for i, l := range lines {
		out[i] = cron.LogLine{
			TS:      l.TS,
			Entry:   entryID,
			Reason:  l.Reason,
			Outcome: l.Outcome,
			Run:     l.Run,
			Fire:    l.Fire,
		}
	}
	return out
}

// HostLoopRungs replays the ladder over chronological lines for one server.
func HostLoopRungs(own []HostLogLine) []int {
	return cron.LoopRungs(ToCronLogLines(own, "host"))
}

// HostLoopLadder derives the host check backoff position from loop.log. Lines
// sharing the same timestamp (from one CheckHost sweep) collapse into one
// sweep step so N quiet workspaces climb 1 rung per sweep, while any non-climbing
// outcome in the sweep resets the ladder to 0.
func HostLoopLadder(lines []HostLogLine, min, max time.Duration, createdAt time.Time) cron.LoopRung {
	if len(lines) == 0 {
		return cron.LoopRung{Anchor: createdAt, Rung: 0}
	}
	// Group consecutive lines with identical TS into single sweep outcomes.
	var collapsed []cron.LogLine
	for i := 0; i < len(lines); {
		ts := lines[i].TS
		allClimb := true
		j := i
		for j < len(lines) && lines[j].TS == ts {
			if !outcomeClimbsHostLadder(lines[j].Outcome) {
				allClimb = false
			}
			j++
		}
		outcome := cron.OutcomeNoChange
		if !allClimb {
			outcome = "ran · ok · 0s"
		}
		collapsed = append(collapsed, cron.LogLine{
			TS:      ts,
			Entry:   "host",
			Outcome: outcome,
		})
		i = j
	}
	entry := cron.Entry{
		ID:        "host",
		Run:       cron.RunOperatorLoop,
		Schedule:  cron.Schedule{Kind: cron.ScheduleBackoff, Min: cron.Duration{Duration: min}, Max: cron.Duration{Duration: max}},
		CreatedBy: cron.CreatedBy{At: createdAt.Unix()},
	}
	return cron.LoopLadder(entry, collapsed)
}

func outcomeClimbsHostLadder(outcome string) bool {
	if outcome == cron.OutcomeNoChange {
		return true
	}
	if cron.IsLoopFailureOutcome(outcome) {
		const noOutcome = "run-failed: no outcome line"
		return outcome != noOutcome && !strings.HasPrefix(outcome, noOutcome+" · ")
	}
	return false
}
