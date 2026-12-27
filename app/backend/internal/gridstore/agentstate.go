package gridstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/fsatomic"
	"hexokit/internal/hexomux"
)

// AgentStateSidecar holds Constitution X ephemeral agent-hook telemetry for a
// single hexomuxd terminal at $XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json.
type AgentStateSidecar struct {
	MuxID        string `json:"mux_id"`
	TerminalID   uint64 `json:"terminal_id"`
	Incarnation  uint64 `json:"incarnation,omitempty"`
	PID          int    `json:"pid,omitempty"`
	State        string `json:"state,omitempty"`
	StateAt      int64  `json:"state_at,omitempty"`
	AgentSession string `json:"agent_session,omitempty"`
	AgentResult  string `json:"agent_result,omitempty"`
	AgentTurn    string `json:"agent_turn,omitempty"`
	ContextUsage string `json:"context_usage,omitempty"`
	StepStart    string `json:"step_start,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
}

func resolveAgentStateBase(baseDir string) (string, error) {
	if baseDir != "" {
		return baseDir, nil
	}
	return apphome.AgentStateDir()
}

// AgentStatePath validates muxID and terminalID and returns the sidecar path.
func AgentStatePath(baseDir, muxID string, terminalID uint64) (string, error) {
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return "", err
	}
	if terminalID == 0 {
		return "", fmt.Errorf("%w: terminal_id must be non-zero", ErrValidation)
	}
	root, err := resolveAgentStateBase(baseDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, muxID, strconv.FormatUint(terminalID, 10)+".json"), nil
}

// ReadAgentState reads one sidecar, returning (nil, nil) when missing or corrupt
// (ephemeral telemetry degrades silently per Constitution §X).
func ReadAgentState(baseDir, muxID string, terminalID uint64) (*AgentStateSidecar, error) {
	path, err := AgentStatePath(baseDir, muxID, terminalID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var sc AgentStateSidecar
	if err := json.Unmarshal(data, &sc); err != nil {
		return nil, nil
	}
	return &sc, nil
}

// ReadAllAgentStates returns all readable sidecars for muxID keyed by terminal_id.
func ReadAllAgentStates(baseDir, muxID string) map[uint64]AgentStateSidecar {
	out := make(map[uint64]AgentStateSidecar)
	if hexomux.ValidateMuxID(muxID) != nil {
		return out
	}
	root, err := resolveAgentStateBase(baseDir)
	if err != nil {
		return out
	}
	dir := filepath.Join(root, muxID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".json")
		tid, err := strconv.ParseUint(stem, 10, 64)
		if err != nil || tid == 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var sc AgentStateSidecar
		if err := json.Unmarshal(data, &sc); err != nil {
			continue
		}
		if sc.TerminalID == 0 {
			sc.TerminalID = tid
		}
		if sc.MuxID == "" {
			sc.MuxID = muxID
		}
		out[tid] = sc
	}
	return out
}

// WriteAgentState atomically writes an AgentStateSidecar.
func WriteAgentState(baseDir string, sc AgentStateSidecar) error {
	path, err := AgentStatePath(baseDir, sc.MuxID, sc.TerminalID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	if sc.UpdatedAt == 0 {
		sc.UpdatedAt = time.Now().Unix()
	}
	data, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return err
	}
	return fsatomic.WriteFile(path, data, fileMode)
}

// UpdateAgentState performs a locked read-modify-write on a sidecar file.
func UpdateAgentState(baseDir, muxID string, terminalID uint64, fn func(*AgentStateSidecar)) error {
	path, err := AgentStatePath(baseDir, muxID, terminalID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	unlock, err := fsatomic.AcquireLock(path+".lock", 2*time.Second, 10*time.Millisecond)
	if err != nil {
		return err
	}
	defer unlock()

	cur, err := ReadAgentState(baseDir, muxID, terminalID)
	if err != nil {
		return err
	}
	var next AgentStateSidecar
	if cur != nil {
		next = *cur
	}
	next.MuxID = muxID
	next.TerminalID = terminalID
	fn(&next)
	next.UpdatedAt = time.Now().Unix()
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	return fsatomic.WriteFile(path, data, fileMode)
}
