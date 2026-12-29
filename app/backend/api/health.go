package api

import (
	"context"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/buildid"
	"hexokit/internal/hexomux"
	"hexokit/internal/settings"
)

const healthProbeTimeout = 2 * time.Second

// HealthHexomuxCapability reports request-derived hexomuxd availability,
// version, and active workspace daemon count.
type HealthHexomuxCapability struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Running   int    `json:"running"`
}

// HealthTmuxCapability reports request-derived tmux availability, version, and
// whether tmux is optional on the active build channel.
type HealthTmuxCapability struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Optional  bool   `json:"optional"`
}

var (
	probeHealthHexomuxFn = probeHealthHexomux
	probeHealthTmuxFn    = probeHealthTmux
)

func probeHealthHexomux(ctx context.Context) HealthHexomuxCapability {
	running := 0
	if muxDir, err := apphome.MuxDir(); err == nil {
		running = hexomux.CountActiveSockets(muxDir)
	}
	bin, err := exec.LookPath("hexomuxd")
	if err != nil {
		return HealthHexomuxCapability{Available: false, Running: running}
	}
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, bin, "--version").Output()
	if err != nil {
		return HealthHexomuxCapability{Available: false, Running: running}
	}
	return HealthHexomuxCapability{
		Available: true,
		Version:   strings.TrimSpace(string(out)),
		Running:   running,
	}
}

func probeHealthTmux(ctx context.Context, ch buildid.Channel) HealthTmuxCapability {
	optional := ch == buildid.ChannelGrid
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return HealthTmuxCapability{Available: false, Optional: optional}
	}
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, bin, "-V").Output()
	if err != nil {
		return HealthTmuxCapability{Available: false, Optional: optional}
	}
	return HealthTmuxCapability{
		Available: true,
		Version:   strings.TrimSpace(string(out)),
		Optional:  optional,
	}
}

// handleHealth is the frontend's one-shot bootstrap surface as well as a
// liveness probe: alongside `status`/`hostname` it carries the optional
// `sshHost` (the SSH destination remote clients use to reach this host) and
// the derived `sshUser` (os/user.Current at startup), which together feed the
// Open button's editor ssh-remote deeplinks: the destination is used verbatim
// when set, else remote clients derive `${sshUser}@${location.hostname}`.
//
// sshHost resolves from the `ssh_host` setting per request (Constitution II —
// derive at request time, so a settings-dialog edit takes effect on the next
// health fetch without restart); that setting is the ONLY source — there is
// no env form. The optional `instanceName` (the display-name override,
// settings `instance_name`) rides alongside. `tunnel` (the daemon's listen
// port — the WebSocket tunnel endpoint's capability signal for the desktop
// shell) is the startup-seeded listenPort: the listener is bound at startup,
// so a mid-run config.yaml `port:` edit takes effect only on the next daemon
// restart and must not move the advertisement away from the bound port. It is
// ALWAYS present as a JSON number; the other optional fields are omitted when
// empty — a new /api/config route for these fields would grow surface against
// Constitution IV.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ch := buildid.Current().Channel
	body := map[string]any{
		"status":   "ok",
		"hostname": s.hostname,
		// The daemon's listen port doubles as the tunnel capability
		// advertisement: the desktop's probe targets the tunnel at this
		// host's own listen port, so the field is always present on this
		// build and its absence marks an older server. Startup-seeded — the
		// bound listener cannot move mid-run.
		"tunnel": s.listenPort,
		// The daemon's operating system (runtime.GOOS — derived, never
		// configured) feeds the desktop shell's host nameplate.
		"os": runtime.GOOS,
		// Build release channel ("stable" or "grid") so the SPA and desktop
		// shell adapt brand marks and titles to the running binary.
		"channel": string(ch),
		"hexomux": probeHealthHexomuxFn(r.Context()),
		"tmux":    probeHealthTmuxFn(r.Context(), ch),
	}
	stored := settings.Load()
	if stored.SSHHost != "" {
		body["sshHost"] = stored.SSHHost
	}
	if s.sshUser != "" {
		body["sshUser"] = s.sshUser
	}
	if stored.InstanceName != "" {
		body["instanceName"] = stored.InstanceName
	}
	if stored.InstanceColor != "" {
		body["instanceColor"] = stored.InstanceColor
	}
	if canonical := s.canonicalURL(); canonical != "" {
		body["canonicalUrl"] = canonical
	}
	if s.version != "" {
		body["version"] = s.version
	}
	writeJSON(w, http.StatusOK, body)
}
