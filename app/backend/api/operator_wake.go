package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"hexokit/internal/cron"
	"hexokit/internal/operator"
	"hexokit/internal/operatorloop"
	"hexokit/internal/validate"
)

// operator_wake.go — POST /api/operator/wake {"server": "<name>", "reason":
// "<text>"}: the HTTP half of the trigger door (`xk operator wake` is the CLI
// half). It writes to the single host wake file ($XDG_STATE_HOME/hexokit/operator/host.wake)
// before answering and signals HostLoop, so a 200 means the trigger is durable.

// maxWakeBodyBytes bounds the request body (a server name and a one-line
// reason).
const maxWakeBodyBytes = 4 * 1024

type operatorWakeBody struct {
	Server string `json:"server"`
	Reason string `json:"reason"`
}

type operatorWakeReceipt struct {
	Server string `json:"server"`
	Reason string `json:"reason"`
}

// cronDir resolves the cron state dir through the test seam.
func (s *Server) cronDir() (string, error) {
	if s.cronDirFn != nil {
		return s.cronDirFn()
	}
	return cron.DefaultDir()
}

func (s *Server) hostWakePath() (string, error) {
	if s.hostWakePathFn != nil {
		return s.hostWakePathFn()
	}
	return operator.HostWakePath()
}

func (s *Server) hostLoopLogPath() (string, error) {
	if s.hostLoopLogPathFn != nil {
		return s.hostLoopLogPathFn()
	}
	return operatorloop.HostLogPath()
}

// handleOperatorWake serves POST /api/operator/wake. 400 for a malformed body,
// a bad server name or a bad reason; 500 when the marker cannot be written.
// An empty server targets host-wide watches (operator.HostScope).
func (s *Server) handleOperatorWake(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxWakeBodyBytes)
	var body operatorWakeBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	server := strings.TrimSpace(body.Server)
	if server != "" {
		if msg := validate.ValidateServerName(server); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	} else {
		server = operator.HostScope
	}
	reason, err := operator.NormalizeWakeReason(body.Reason)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	wakePath, err := s.hostWakePath()
	if err == nil {
		err = operator.WriteHostWake(wakePath, server, reason, s.now())
	}
	if err != nil {
		s.logger.Error("failed to write operator wake marker", "server", server, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to write wake marker")
		return
	}
	s.notifyHostWake()
	writeJSON(w, http.StatusOK, operatorWakeReceipt{Server: server, Reason: reason})
}
