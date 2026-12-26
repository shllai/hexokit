package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"

	"hexokit/internal/gigfacts"
	"hexokit/internal/gigsettings"
	"hexokit/internal/riff"
)

// gig_clis.go — the Settings > Agents > Agent CLIs routes over gig's CLI
// metadata, non-secret auth status probes, and package-manager install/upgrade
// verbs. Reads are GET; install/upgrade mutations are POST (Constitution IX),
// validated before any exec, and refresh the daemon's gigfacts snapshot on
// live success.

type gigCliAuthStatus struct {
	Status gigfacts.AuthStatusValue `json:"status"`
	Method string                   `json:"method,omitempty"`
	Login  []string                 `json:"login,omitempty"`
}

type gigCliAcpAdapter struct {
	Binary    string                      `json:"binary,omitempty"`
	Installed bool                        `json:"installed"`
	Methods   []gigfacts.CLIInstallMethod `json:"methods"`
}

type gigCliInstallInfo struct {
	Methods    []gigfacts.CLIInstallMethod `json:"methods"`
	ACPAdapter *gigCliAcpAdapter           `json:"acp_adapter,omitempty"`
}

type gigCliStatusRow struct {
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Homepage    string            `json:"homepage,omitempty"`
	Icon        string            `json:"icon"`
	Installed   bool              `json:"installed"`
	Verified    string            `json:"verified,omitempty"`
	Auth        gigCliAuthStatus  `json:"auth"`
	Install     gigCliInstallInfo `json:"install"`
	Can         gigfacts.Can      `json:"can"`
}

type gigClisStatusDocument struct {
	Installed bool              `json:"installed"`
	CLIs      []gigCliStatusRow `json:"clis"`
	// OperatorCLI is the CLI operator runs use when no workspace preset
	// overrides the machine default; "" when gig could not resolve it.
	OperatorCLI string   `json:"operator_cli,omitempty"`
	Warnings    []string `json:"warnings"`
}

// MarshalJSON writes the not-installed document as {"installed":false},
// matching GET /api/gig/presets.
func (d gigClisStatusDocument) MarshalJSON() ([]byte, error) {
	if !d.Installed {
		return []byte(`{"installed":false}`), nil
	}
	type plain gigClisStatusDocument
	return json.Marshal(plain(d))
}

type gigCliActionResponse struct {
	gigfacts.CLIInstallResult
	Warnings []string `json:"warnings,omitempty"`
}

// handleGetGigClisStatus merges `gig clis --json --full` metadata with live
// non-secret `gig auth status --json` readiness and probes separate ACP
// adapter binaries via exec.LookPath.
// GET /api/gig/clis/status
func (s *Server) handleGetGigClisStatus(w http.ResponseWriter, r *http.Request) {
	facts, err := gigfacts.Read(r.Context())
	if err != nil {
		if errors.Is(err, gigsettings.ErrNotInstalled) {
			writeJSON(w, http.StatusOK, gigClisStatusDocument{Installed: false})
			return
		}
		s.writeGigError(w, err)
		return
	}

	authRows, warnings, err := gigfacts.AuthStatus(r.Context())
	if err != nil {
		if errors.Is(err, gigsettings.ErrNotInstalled) {
			writeJSON(w, http.StatusOK, gigClisStatusDocument{Installed: false})
			return
		}
		s.writeGigError(w, err)
		return
	}

	authByCLI := make(map[string]gigfacts.AuthStatusRow, len(authRows))
	for _, row := range authRows {
		authByCLI[row.CLI] = row
	}

	rows := make([]gigCliStatusRow, 0, len(facts.CLIs))
	for _, cli := range facts.CLIs {
		displayName := cli.Meta.DisplayName
		if displayName == "" {
			displayName = cli.Name
		}
		icon := cli.Meta.Icon
		if icon == "" {
			icon = cli.Name
		}

		var auth gigCliAuthStatus
		if row, ok := authByCLI[cli.Name]; ok {
			auth = gigCliAuthStatus{
				Status: row.Status,
				Method: row.Method,
				Login:  row.Login,
			}
		} else if !cli.Installed {
			auth = gigCliAuthStatus{Status: gigfacts.AuthNotInstalled}
		} else {
			auth = gigCliAuthStatus{
				Status: gigfacts.AuthUnknown,
				Login:  cli.Auth.Login,
			}
		}

		methods := cli.Install.Methods
		if methods == nil {
			methods = []gigfacts.CLIInstallMethod{}
		}
		var acpAdapter *gigCliAcpAdapter
		if cli.Install.ACPAdapter != nil {
			adapterInstalled := false
			if cli.Install.ACPAdapter.Binary != "" {
				_, lookErr := exec.LookPath(cli.Install.ACPAdapter.Binary)
				adapterInstalled = lookErr == nil
			}
			adapterMethods := cli.Install.ACPAdapter.Methods
			if adapterMethods == nil {
				adapterMethods = []gigfacts.CLIInstallMethod{}
			}
			acpAdapter = &gigCliAcpAdapter{
				Binary:    cli.Install.ACPAdapter.Binary,
				Installed: adapterInstalled,
				Methods:   adapterMethods,
			}
		}

		rows = append(rows, gigCliStatusRow{
			Name:        cli.Name,
			DisplayName: displayName,
			Homepage:    cli.Meta.Homepage,
			Icon:        icon,
			Installed:   cli.Installed,
			Verified:    cli.Verified,
			Auth:        auth,
			Install: gigCliInstallInfo{
				Methods:    methods,
				ACPAdapter: acpAdapter,
			},
			Can: cli.Can,
		})
	}

	if warnings == nil {
		warnings = []string{}
	}
	// Resolved from home, where operator runs start by default: the daemon's own
	// directory may be a checkout whose gig settings override the machine default.
	home, _ := os.UserHomeDir()
	operatorCLI, err := riff.ResolveRoleCLI(r.Context(), home, riff.RoleFast, "")
	if err != nil {
		s.logger.Warn("resolving the operator's agent CLI failed", "error", err)
	}
	writeJSON(w, http.StatusOK, gigClisStatusDocument{
		Installed:   true,
		CLIs:        rows,
		OperatorCLI: operatorCLI,
		Warnings:    warnings,
	})
}

// handleInstallGigCli runs `gig clis install` and refreshes daemon facts on
// live success.
// POST /api/gig/clis/install ← {"cli":"codex","method":"brew","acp":false,"dry_run":false}
func (s *Server) handleInstallGigCli(w http.ResponseWriter, r *http.Request) {
	s.handleGigCliAction(w, r, gigfacts.CLIInstall)
}

// handleUpgradeGigCli runs `gig clis upgrade` and refreshes daemon facts on
// live success.
// POST /api/gig/clis/upgrade ← {"cli":"codex","method":"brew","acp":false,"dry_run":false}
func (s *Server) handleUpgradeGigCli(w http.ResponseWriter, r *http.Request) {
	s.handleGigCliAction(w, r, gigfacts.CLIUpgrade)
}

func (s *Server) handleGigCliAction(
	w http.ResponseWriter,
	r *http.Request,
	fn func(ctx context.Context, cli, method string, acp, dryRun bool) (gigfacts.CLIInstallResult, []string, error),
) {
	var body struct {
		CLI    string `json:"cli"`
		Method string `json:"method"`
		ACP    bool   `json:"acp"`
		DryRun bool   `json:"dry_run"`
	}
	if !decodeGigBody(w, r, &body) {
		return
	}

	res, warnings, err := fn(r.Context(), body.CLI, body.Method, body.ACP, body.DryRun)
	if err != nil {
		s.writeGigError(w, err)
		return
	}

	if !body.DryRun && res.Error == "" && (res.ExitCode == nil || *res.ExitCode == 0) && s.gigFactsRefresh != nil {
		if ferr := s.gigFactsRefresh(r.Context()); ferr != nil {
			s.logger.Warn("agent CLI facts refresh failed", "error", ferr)
		}
	}

	writeJSON(w, http.StatusOK, gigCliActionResponse{
		CLIInstallResult: res,
		Warnings:         warnings,
	})
}
