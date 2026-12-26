package operatorloop

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"hexokit/internal/apphome"
	"hexokit/internal/cron"
	"hexokit/internal/fsatomic"
)

const (
	// HostCursorFileName is the single host-level agent-state wake cursor under
	// <state home>/operator/host-cursor.yaml (Constitution II seed-cache class).
	HostCursorFileName = "host-cursor.yaml"

	// DefaultWakeDebounce matches the per-workspace loop's 60s debounce.
	DefaultWakeDebounce = 60 * time.Second
)

// HostCursor holds the last observed pane agent-state fingerprint per workspace.
type HostCursor struct {
	Workspaces map[string]cron.WakeObservation `yaml:"workspaces,omitempty"`
}

// HostCursorPath resolves <state home>/operator/host-cursor.yaml.
func HostCursorPath() (string, error) {
	root, err := apphome.StateDir()
	if err != nil {
		return "", fmt.Errorf("resolving host wake cursor path: %w", err)
	}
	return filepath.Join(root, "operator", HostCursorFileName), nil
}

// ReadHostCursor reads host-cursor.yaml tolerantly; absent or corrupt degrades
// to a cold start (empty HostCursor, false).
func ReadHostCursor(path string) (HostCursor, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return HostCursor{}, false
		}
		return HostCursor{}, false
	}
	var c HostCursor
	if err := yaml.Unmarshal(data, &c); err != nil {
		return HostCursor{}, false
	}
	if len(c.Workspaces) == 0 {
		return HostCursor{}, false
	}
	return c, true
}

// WriteHostCursor persists the host wake cursor atomically (0600).
func WriteHostCursor(path string, c HostCursor) error {
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	out, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return fsatomic.WriteFile(path, out, fileMode)
}

func cloneHostCursor(c HostCursor) HostCursor {
	out := HostCursor{Workspaces: make(map[string]cron.WakeObservation, len(c.Workspaces))}
	for ws, obs := range c.Workspaces {
		if obs.PendingSince != nil {
			since := *obs.PendingSince
			obs.PendingSince = &since
		}
		out.Workspaces[ws] = obs
	}
	return out
}

// EvaluateAgentWakeEdges evaluates the agent-state wake rule across all live
// workspaces using cron.WakeEdge (60s debounce, actionable transitions only,
// excluding live run panes). Workspaces missing from statesByServer preserve
// their prior cursor entry untouched.
func EvaluateAgentWakeEdges(
	cursor HostCursor,
	liveServers []string,
	statesByServer map[string]map[string]string,
	excludePanesByServer map[string]map[string]bool,
	lastCheckByServer map[string]time.Time,
	debounce time.Duration,
	now time.Time,
) (woken map[string]bool, next HostCursor) {
	next = cloneHostCursor(cursor)
	woken = map[string]bool{}
	for _, ws := range liveServers {
		if ws == "" {
			continue
		}
		states, ok := statesByServer[ws]
		if !ok {
			continue
		}
		fp := cron.FingerprintExcludingSet(states, excludePanesByServer[ws])
		obs, hasObs := next.Workspaces[ws]
		lastAt, hasLast := lastCheckByServer[ws]
		edge, nextObs, _ := cron.WakeEdge(debounce, fp, obs, hasObs, lastAt, hasLast, now)
		next.Workspaces[ws] = nextObs
		if edge {
			woken[ws] = true
		}
	}
	return woken, next
}
