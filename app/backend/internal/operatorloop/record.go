package operatorloop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hexokit/internal/cron"
	"hexokit/internal/fsatomic"
	"hexokit/internal/operator"
	"hexokit/internal/riff"
	"hexokit/internal/validate"
)

// record.go — the per-run durable files under
// <state home>/operator/runs/<slug>/ (dir 0700, files 0600): the run record,
// the rendered brief and the wrapper's output log (check records live beside
// them, see checkrecord.go). The record is the only
// state a fresh daemon needs: written before the window exists (durable before
// acknowledged), updated atomically by the wrapper and by transcription.

const (
	runsSubdir = "runs"
	dirMode    = 0o700
	fileMode   = 0o600

	recordSuffix = ".json"
	briefSuffix  = ".brief.md"
	logSuffix    = ".log"

	// RunRetention is how many run records per server survive pruning.
	RunRetention = 50

	runIDTimeLayout = "20060102T150405"
	runIDSuffixLen  = 4
	runIDAlphabet   = "abcdefghijklmnopqrstuvwxyz0123456789"

	// RunWindowPrefix names a run window `run-<short-id>`.
	RunWindowPrefix = "run-"
)

// ValidRunID reports whether id is a well-formed run id.
func ValidRunID(id string) bool { return validate.ValidRunID(id) }

// NewRunID generates `YYYYMMDDTHHMMSS-xxxx` for now (UTC).
func NewRunID(now time.Time) (string, error) {
	var buf [runIDSuffixLen]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generating run id: %w", err)
	}
	suffix := make([]byte, runIDSuffixLen)
	for i, b := range buf {
		suffix[i] = runIDAlphabet[int(b)%len(runIDAlphabet)]
	}
	return now.UTC().Format(runIDTimeLayout) + "-" + string(suffix), nil
}

// ShortID is the random suffix of a run id, the `<short-id>` of its window name.
func ShortID(id string) string {
	_, short, _ := strings.Cut(id, "-")
	return short
}

// ChangeRecord preserves an item's check reasons and the data of its changed delta.
// A nil First on a changed entry marks a record from before the flag was written.
type ChangeRecord struct {
	ID      string                          `json:"id"`
	Reasons []string                        `json:"reasons"`
	Fields  map[string]operator.FieldChange `json:"fields,omitempty"`
	First   *bool                           `json:"first,omitempty"`
}

// PassRecord is the mechanical phase's outcome in the run record.
type PassRecord struct {
	Actions     int      `json:"actions"`
	Escalations []string `json:"escalations"`
	Busy        bool     `json:"busy,omitempty"`
	Error       string   `json:"error,omitempty"`
}

// Suppression is one reason the judgment set dropped because its kind had
// gone quiet: Quiet is the consecutive quiet-run count that tripped it.
type Suppression struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	Quiet  int    `json:"quiet"`
}

// RunStreamMeta captures structured telemetry from a `gig run --stream` run.
type RunStreamMeta struct {
	CLI        string            `json:"cli,omitempty"`
	Model      string            `json:"model,omitempty"`
	Effort     string            `json:"effort,omitempty"`
	Transport  string            `json:"transport,omitempty"`
	SessionID  string            `json:"session_id,omitempty"`
	StopReason string            `json:"stop_reason,omitempty"`
	ToolCalls  int               `json:"tool_calls,omitempty"`
	ToolErrors int               `json:"tool_errors,omitempty"`
	Usage      *riff.StreamUsage `json:"usage,omitempty"`
	Error      string            `json:"error,omitempty"`
}

// Record is one run's durable record. Reason is the fire's reason (schedule,
// wake, trigger:<why>); a record written without one reads as a schedule fire.
// Judgment is the item set (with reasons) the run's brief was rendered for and
// Suppressed the reasons dropped from it. Timestamps are RFC3339 UTC with zero
// values omitted; ExitCode is a pointer because 0 is a real exit status. Lost
// carries the reason a run never produced an exit status (the launch failed,
// or its window vanished) — transcribed as `run-lost: <reason>`.
type Record struct {
	ID         string         `json:"id"`
	Server     string         `json:"server"`
	Entry      string         `json:"entry"`
	FiredAt    string         `json:"fired_at,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Changed    []string       `json:"changed,omitempty"`
	Changes    []ChangeRecord `json:"changes,omitempty"`
	Pass       *PassRecord    `json:"pass,omitempty"`
	Judgment   []ChangeRecord `json:"judgment,omitempty"`
	Suppressed []Suppression  `json:"suppressed,omitempty"`
	Window     string         `json:"window,omitempty"`
	StartedAt  string         `json:"started_at,omitempty"`
	EndedAt    string         `json:"ended_at,omitempty"`
	ExitCode   *int           `json:"exit_code,omitempty"`
	Outcome    string         `json:"outcome,omitempty"`
	Lost       string         `json:"lost,omitempty"`
	Transcript string         `json:"transcript,omitempty"`
	Stream     *RunStreamMeta `json:"stream,omitempty"`
	Queued     bool           `json:"queued,omitempty"`
	Logged     bool           `json:"logged,omitempty"`
}

// Ended reports whether the run has recorded an end.
func (r Record) Ended() bool { return r.EndedAt != "" }

// Duration is the run's length: ended − started, falling back to ended −
// fired when the wrapper never recorded a start. Zero when either end is
// missing or unparseable.
func (r Record) Duration() time.Duration {
	end, err := time.Parse(time.RFC3339, r.EndedAt)
	if err != nil {
		return 0
	}
	start, err := time.Parse(time.RFC3339, r.StartedAt)
	if err != nil {
		if start, err = time.Parse(time.RFC3339, r.FiredAt); err != nil {
			return 0
		}
	}
	if d := end.Sub(start); d > 0 {
		return d
	}
	return 0
}

// FormatTime renders a record timestamp.
func FormatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// statePathFn resolves the host-level operator state file (state.yaml).
// A seam so tests run hermetically under t.TempDir().
var statePathFn = func(context.Context, string) (string, error) {
	return operator.HostStatePath()
}

// DirForStatePath resolves <state dir>/runs/<server> for an explicit
// statePath without consulting the global statePathFn seam.
func DirForStatePath(statePath, server string) (string, error) {
	if msg := validate.ValidateServerName(server); msg != "" {
		return "", errors.New(msg)
	}
	stem := strings.TrimSuffix(filepath.Base(statePath), ".yaml")
	if !cron.ValidSlug(stem) {
		return "", fmt.Errorf("operator state slug %q is not a valid path component", stem)
	}
	return filepath.Join(filepath.Dir(statePath), runsSubdir, server), nil
}

// Dir is one server's runs directory: <state home>/operator/runs/<server>.
// Both the server name and the state file stem are validated before any path
// is built, so neither can traverse.
func Dir(ctx context.Context, server string) (string, error) {
	if msg := validate.ValidateServerName(server); msg != "" {
		return "", errors.New(msg)
	}
	statePath, err := statePathFn(ctx, server)
	if err != nil {
		return "", err
	}
	return DirForStatePath(statePath, server)
}

// RunsRootDir returns <state dir>/runs for the given operator state.yaml path.
func RunsRootDir(statePath string) string {
	return filepath.Join(filepath.Dir(statePath), runsSubdir)
}

// ListRunScopes returns sorted valid scope directory names under runsRoot.
// An absent runsRoot returns (nil, nil).
func ListRunScopes(runsRoot string) ([]string, error) {
	entries, err := os.ReadDir(runsRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var scopes []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if validate.ValidateServerName(name) == "" && cron.ValidSlug(name) {
			scopes = append(scopes, name)
		}
	}
	sort.Strings(scopes)
	return scopes, nil
}

// FilePath joins a run's file name inside dir. id must be a valid run id.
func FilePath(dir, id, suffix string) (string, error) {
	if !ValidRunID(id) {
		return "", fmt.Errorf("invalid run id %q", id)
	}
	return filepath.Join(dir, id+suffix), nil
}

// RecordPath, BriefPath and LogPath are FilePath for the three run files.
func RecordPath(dir, id string) (string, error) { return FilePath(dir, id, recordSuffix) }
func BriefPath(dir, id string) (string, error)  { return FilePath(dir, id, briefSuffix) }
func LogPath(dir, id string) (string, error)    { return FilePath(dir, id, logSuffix) }

// EnsureDir creates the runs directory (0700).
func EnsureDir(dir string) error { return os.MkdirAll(dir, dirMode) }

// ReadRecord parses one record file.
func ReadRecord(path string) (Record, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Record{}, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return Record{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	return r, nil
}

// WriteRecord writes a record atomically (whole file, 0600).
func WriteRecord(path string, r Record) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return fsatomic.WriteFile(path, append(data, '\n'), fileMode)
}

// UpdateRecord is the read-modify-write the wrapper and transcription use:
// each writer changes only its own fields, and the daemon and wrapper never
// write the same phase of a run, so whole-file atomic writes suffice.
func UpdateRecord(path string, mutate func(*Record)) error {
	r, err := ReadRecord(path)
	if err != nil {
		return err
	}
	mutate(&r)
	return WriteRecord(path, r)
}

// writeFile writes a plain run file (brief) atomically.
func writeFile(path string, data []byte) error {
	return fsatomic.WriteFile(path, data, fileMode)
}

// listRunIDs returns the run ids that have a record file in dir, ascending
// (the id sorts chronologically). An absent dir is no runs.
func listRunIDs(dir string) ([]string, error) { return listIDs(dir, recordSuffix) }

// listIDs returns the run-id-shaped stems of the files in dir ending in
// suffix, ascending. An absent dir is no ids.
func listIDs(dir, suffix string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, suffix) {
			continue
		}
		if id := strings.TrimSuffix(name, suffix); ValidRunID(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// Prune deletes the record, brief and log of every run past the newest
// RunRetention — except a record still awaiting transcription, which is
// history the log has not received yet — and every check record past the
// newest CheckRetention.
func Prune(dir string) error {
	return errors.Join(pruneRuns(dir), pruneChecks(dir))
}

func pruneRuns(dir string) error {
	ids, err := listRunIDs(dir)
	if err != nil || len(ids) <= RunRetention {
		return err
	}
	var firstErr error
	for _, id := range ids[:len(ids)-RunRetention] {
		recPath, _ := RecordPath(dir, id)
		if rec, rerr := ReadRecord(recPath); rerr == nil && (!rec.Logged || rec.Queued) {
			continue
		}
		for _, suffix := range []string{recordSuffix, briefSuffix, logSuffix} {
			p, _ := FilePath(dir, id, suffix)
			if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) && firstErr == nil {
				firstErr = rmErr
			}
		}
	}
	return firstErr
}

// nowTime is the time source for record timestamps; a var so tests pin it.
var nowTime = time.Now
