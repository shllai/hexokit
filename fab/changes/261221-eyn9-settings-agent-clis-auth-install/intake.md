# Intake: Settings → Agents: Agent CLIs, Auth Readiness & One-Click Install/Upgrade

**Change**: 261221-eyn9-settings-agent-clis-auth-install
**Created**: 2026-12-21

## Origin

> Execute step H2 (Settings → Agents: Agent CLIs section (meta display name/icon/homepage, gig auth status readiness & login hint, one-click gig clis install|upgrade for CLIs & ACP adapters) + backend /api/gig/clis/* routes) of the plan at /home/ubuntu/code/shllai/hexokit/fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md. Read the whole plan first (Decisions and Rules bind you), then implement only the H2 Brief.

Initiated as a one-shot `/fab-new` invocation executing step **H2** of the `gig v0.7.0` adoption plan (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`), immediately following step **H1** (`c97823a28`). All Decisions and Rules from that plan bind this change without reopening them.

## Why

1. **Gap in Settings → Agents visibility and lifecycle management.**
   `gig v0.6.0+` / `v0.7.0` publishes rich declarative metadata for every agent CLI (`meta.display_name`, `meta.homepage`, `meta.icon`, `verified`, `home`, `auth`, `install.methods`, `install.acp_adapter`, `can.approval`, `can.acp`), non-secret authentication readiness (`gig auth status --json`), and declarative package-manager install/upgrade commands (`gig clis install|upgrade <cli> [--method M] [--acp] [--dry-run] --json`). Today, HexoKit's **Settings → Agents** tab only surfaces `Use a preset`, `Presets`, and `Dispatch` — users have no way inside the dashboard to see which agent CLIs are installed, whether each CLI is authenticated (or what login command to run), or how to install/upgrade a CLI or its separate ACP adapter.
2. **Consequence of leaving this unaddressed.**
   Users onboarding a host or switching presets hit opaque spawn failures when a CLI is missing or unauthenticated, must leave the web/desktop UI to look up package-manager commands and login hints, and newly installed CLIs aren't reflected in the daemon's cached `gigfacts` snapshot until a manual refresh or daemon restart.
3. **Why this approach.**
   Per Constitution III (Wrap, Don't Reinvent), IV (Minimal Surface Area), V (Keyboard-First), and IX (Uniform HTTP Verb), all CLI facts, auth checks, and install/upgrade executions go exclusively through `gig` via `internal/gigfacts` / `internal/gigsettings` with zero hardcoded per-CLI tables, exposed over `GET /api/gig/clis/status` and `POST /api/gig/clis/{install,upgrade}`, and rendered as a new **Agent CLIs** section inside the existing **Settings → Agents** overlay (`?settings=agents/clis`) with a matching command-palette jump.

## What Changes

### 1. Backend wrappers (`app/backend/internal/gigfacts` & `app/backend/internal/gigsettings`)

#### 1.1 Extend `gigfacts.CLI` and bump seed cache format
In `app/backend/internal/gigfacts/gigfacts.go`, extend `CLI` and `Can` to decode the full `gig v0.7.0` `gig clis --json --full` metadata (all existing fields preserved):

```go
type CLI struct {
	Name        string     `json:"name"`
	Installed   bool       `json:"installed"`
	Verified    string     `json:"verified,omitempty"`
	Meta        CLIMeta    `json:"meta"`
	Home        CLIHome    `json:"home"`
	Auth        CLIAuth    `json:"auth"`
	Install     CLIInstall `json:"install"`
	Process     Process    `json:"process"`
	Skills      Skills     `json:"skills"`
	Screen      Screen     `json:"screen"`
	Can         Can        `json:"can"`
	Chat        Chat       `json:"chat"`
	StartPrompt string     `json:"start_prompt"`
	Events      Events     `json:"events"`
}

type CLIMeta struct {
	DisplayName string `json:"display_name,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	Icon        string `json:"icon,omitempty"`
}

type CLIHome struct {
	Env     string `json:"env,omitempty"`
	Default string `json:"default,omitempty"`
}

type CLIAuth struct {
	Check CLIAuthCheck `json:"check"`
	Login []string     `json:"login,omitempty"`
}

type CLIAuthCheck struct {
	Files []string `json:"files,omitempty"`
	Env   []string `json:"env,omitempty"`
	Argv  []string `json:"argv,omitempty"`
}

type CLIInstall struct {
	Methods    []CLIInstallMethod `json:"methods,omitempty"`
	ACPAdapter *CLIACPAdapter     `json:"acp_adapter,omitempty"`
}

type CLIInstallMethod struct {
	Manager string   `json:"manager"`
	Install []string `json:"install,omitempty"`
	Upgrade []string `json:"upgrade,omitempty"`
}

type CLIACPAdapter struct {
	Binary  string             `json:"binary,omitempty"`
	Methods []CLIInstallMethod `json:"methods,omitempty"`
}

type Can struct {
	Run      bool     `json:"run"`
	Effort   []string `json:"effort,omitempty"`
	Approval []string `json:"approval,omitempty"`
	Resume   bool     `json:"resume"`
	Fork     bool     `json:"fork"`
	Export   bool     `json:"export"`
	Import   bool     `json:"import"`
	ACP      bool     `json:"acp"`
	Native   bool     `json:"native"`
}
```

- In `app/backend/internal/gigfacts/cache.go`, bump `cacheVersion` from `5` to `6` so older v5 seed caches (which lack `meta`, `home`, `auth`, `install`, `verified`, `can.approval`, `can.acp`) are refused and re-read cleanly on next load.
- In `app/backend/internal/gigsettings/types.go`, also add `Approval []string` (`json:"approval,omitempty"`) and `ACP bool` (`json:"acp"`) to `gigsettings.CLICan` so `GET /api/gig/presets` stays aligned with `gig clis --json`.

#### 1.2 Add `AuthStatus`, `CLIInstall`, and `CLIUpgrade` wrappers (`app/backend/internal/gigfacts/clis.go`)
Add a dedicated `app/backend/internal/gigfacts/clis.go` using `gigsettings.Exec` / `gigsettings.ReadJSON` (Constitution I — `exec.CommandContext` via `stdioexec.DefaultPool` with explicit argv slices, never shell strings, never holding preset `writeMu` or daemon locks):

- **Closed-set types** (per `fab/project/code-quality.md` — named types with constants and `Parse*` functions):
  - `AuthStatusValue`: `AuthReady = "ready"`, `AuthUnauthenticated = "unauthenticated"`, `AuthNotInstalled = "not_installed"`, `AuthUnknown = "unknown"`, with `ParseAuthStatus(string) (AuthStatusValue, bool)`.
  - `CLIAction`: `CLIActionInstall = "install"`, `CLIActionUpgrade = "upgrade"`, with `ParseCLIAction(string) (CLIAction, bool)`.
  - `CLITarget`: `CLITargetCLI = "cli"`, `CLITargetACP = "acp"`, with `ParseCLITarget(string) (CLITarget, bool)`.
- **Timeouts**:
  - `AuthStatusTimeout = gigsettings.RefreshTimeout` (`15s` — `gig auth status` runs per-CLI probes across installed CLIs).
  - `CLIInstallTimeout = 180 * time.Second` (live install/upgrade runs).
  - `CLIDryRunTimeout = 15 * time.Second` (`--dry-run` resolution).
- **`AuthStatus(ctx context.Context) ([]AuthStatusRow, []string, error)`**:
  - Runs `gig auth status --json` under `AuthStatusTimeout`.
  - Decodes `result` into `*[]AuthStatusRow` (rejecting a `null` result as `*gigsettings.UnavailableError`, matching `factsFromPtr`):
    ```go
    type AuthStatusRow struct {
    	CLI       string          `json:"cli"`
    	Installed bool            `json:"installed"`
    	Status    AuthStatusValue `json:"status"`
    	Method    string          `json:"method,omitempty"`
    	Login     []string        `json:"login,omitempty"`
    }
    ```
  - Never includes secrets or tokens — only non-secret `status`, `method` (`"file"`, `"env"`, `"argv"`), and `login` argv.
- **`CLIInstall(ctx context.Context, cli, method string, acp, dryRun bool) (CLIInstallResult, []string, error)`** and **`CLIUpgrade(ctx context.Context, cli, method string, acp, dryRun bool) (CLIInstallResult, []string, error)`**:
  - Both delegate to a shared `runCLIAction(ctx, action, cli, method, acp, dryRun)`.
  - **Input validation before exec**:
    - Validate `cli` with `validate.ValidateIdentifier(cli, "CLI name")` → return `*gigsettings.ValidationError` if invalid/empty.
    - When `method != ""`, validate with `validate.ValidateIdentifier(method, "Install method")` → return `*gigsettings.ValidationError` if invalid.
  - **Argv construction**:
    `[]string{"clis", string(action), cli}` + optional `["--method", method]` + optional `["--acp"]` + optional `["--dry-run"]` + `["--json"]`.
  - **Result decoding**:
    ```go
    type CLIInstallResult struct {
    	CLI      string    `json:"cli"`
    	Target   CLITarget `json:"target"`
    	Binary   string    `json:"binary,omitempty"`
    	Action   CLIAction `json:"action"`
    	Manager  string    `json:"manager"`
    	Argv     []string  `json:"argv"`
    	DryRun   bool      `json:"dry_run"`
    	ExitCode *int      `json:"exit_code,omitempty"`
    	Error    string    `json:"error,omitempty"`
    }
    ```
    - On exit 0: decode schema-1 envelope; if `env.Error != nil` return `*gigsettings.RefusedError`; else decode `env.Result` into `CLIInstallResult` (reject `null`).
    - On non-zero exit: if exit code == 2 return `*gigsettings.UsageError`; if stdout decodes to a schema-1 envelope with `env.Error != nil` (e.g. unknown CLI, unsupported method, CLI has no separate ACP adapter) return `*gigsettings.RefusedError`; if stdout decodes to a schema-1 envelope with a non-null `env.Result` (live package manager exited non-zero and `gig` reported `exit_code` and `error` inside `result`) return that decoded `CLIInstallResult` with `err == nil` so callers receive the structured `manager`, `argv`, `exit_code`, and `error`; otherwise return `*gigsettings.UnavailableError`.
    - On missing `gig`: preserve `gigsettings.ErrNotInstalled`.
    - On context timeout: return `*gigsettings.UnavailableError` mentioning the timeout.

### 2. Backend HTTP API routes (`app/backend/api/gig_clis.go` & `app/backend/api/router.go`)

Register three routes in `app/backend/api/router.go` alongside the existing `/api/gig/*` routes (Constitution IX — `GET` for read, `POST` for mutations):

- **`GET /api/gig/clis/status`** (`handleGetGigClisStatus`):
  - Reads live facts via `gigfacts.Read(r.Context())`. When `errors.Is(err, gigsettings.ErrNotInstalled)`, responds HTTP 200 `{"installed":false}` (matching `GET /api/gig/presets`).
  - Reads live auth readiness via `gigfacts.AuthStatus(r.Context())`.
  - Merges each `gigfacts.CLI` row with its matching `AuthStatusRow` (falling back to `{status: "not_installed"}` if `!cli.Installed`, else `{status: "unknown", login: cli.Auth.Login}` when an auth row is absent).
  - For each CLI whose `install.acp_adapter` is non-nil, populates `installed: bool` by checking `exec.LookPath(adapter.Binary) == nil` when `adapter.Binary != ""` so the UI knows whether to offer Install vs Upgrade for the ACP adapter.
  - Response shape (HTTP 200):
    ```json
    {
      "installed": true,
      "clis": [
        {
          "name": "claude",
          "display_name": "Claude Code",
          "homepage": "https://docs.anthropic.com/en/docs/claude-code",
          "icon": "claude",
          "installed": true,
          "verified": "2.1.352",
          "auth": {
            "status": "ready",
            "method": "file",
            "login": ["claude", "auth", "login"]
          },
          "install": {
            "methods": [
              {
                "manager": "brew",
                "install": ["brew", "install", "--cask", "claude-code"],
                "upgrade": ["brew", "upgrade", "--cask", "claude-code"]
              }
            ],
            "acp_adapter": {
              "binary": "claude-agent-acp",
              "installed": false,
              "methods": [
                {
                  "manager": "npm",
                  "install": ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp"],
                  "upgrade": ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp@latest"]
                }
              ]
            }
          },
          "can": {
            "run": true,
            "effort": ["low", "medium", "high", "xhigh", "max"],
            "approval": ["bypass", "ask", "plan"],
            "resume": true,
            "fork": true,
            "export": true,
            "import": true,
            "acp": true,
            "native": true
          }
        }
      ],
      "warnings": []
    }
    ```
    Note: `display_name` falls back to `cli.Name` if `cli.Meta.DisplayName` is empty; `icon` falls back to `cli.Name` if `cli.Meta.Icon` is empty.
- **`POST /api/gig/clis/install`** (`handleInstallGigCli`) and **`POST /api/gig/clis/upgrade`** (`handleUpgradeGigCli`):
  - Request JSON body:
    ```json
    {"cli": "codex", "method": "brew", "acp": false, "dry_run": false}
    ```
    (`method`, `acp`, `dry_run` are optional; omitting `method` or passing `""` lets `gig` pick the first available package manager).
  - Decodes via `decodeGigBody` (400 on malformed JSON).
  - Invokes `gigfacts.CLIInstall` or `gigfacts.CLIUpgrade`. Errors map through `s.writeGigError` (400 for validation / gig refusal, 500 for usage error, 502 for unavailable/timeout, 503 when `gig` is not installed).
  - **Immediate daemon facts refresh**: when `!body.DryRun` and the action succeeded (`res.Error == ""` and `(res.ExitCode == nil || *res.ExitCode == 0)`) and `s.gigFactsRefresh != nil`, call `s.gigFactsRefresh(r.Context())` (logging a warning on refresh error, matching `handleRefreshGigModels`) so newly installed CLIs appear immediately across the daemon without restart.
  - Responds HTTP 200 with the `CLIInstallResult` JSON (plus `warnings` when present).

### 3. Frontend API client, Settings → Agents UI & Command Palette

#### 3.1 Frontend API client (`app/frontend/src/api/client.ts`)
- Add typed contracts:
  - `GigAuthStatusValue = "ready" | "unauthenticated" | "not_installed" | "unknown"`
  - `GigCliAuthStatus = { status: GigAuthStatusValue; method?: string; login?: string[] }`
  - `GigCliInstallMethod = { manager: string; install?: string[]; upgrade?: string[] }`
  - `GigCliAcpAdapter = { binary?: string; installed: boolean; methods?: GigCliInstallMethod[] }`
  - `GigCliStatusRow` (matching `GET /api/gig/clis/status` row fields, including `can.approval?: string[]` and `can.acp?: boolean`)
  - `GigClisStatusDocument = { installed: false } | { installed: true; clis: GigCliStatusRow[]; warnings?: string[] }`
  - `GigCliActionRequest = { cli: string; method?: string; acp?: boolean; dry_run?: boolean }`
  - `GigCliActionResult = { cli: string; target: "cli" | "acp"; binary?: string; action: "install" | "upgrade"; manager: string; argv: string[]; dry_run: boolean; exit_code?: number; error?: string; warnings?: string[] }`
- Extend `GigCli["can"]` with optional `approval?: string[]` and `acp?: boolean`.
- Add `getGigClisStatus()`, `installGigCli(req: GigCliActionRequest)`, and `upgradeGigCli(req: GigCliActionRequest)` using `gigRequest`.

#### 3.2 Settings address & Command Palette (`settings-address.ts`, `agent-presets-settings.ts`)
- In `app/frontend/src/lib/settings-address.ts`, add `agentClis: { tab: "agents", section: "clis" }` to `SETTINGS_PLACES`.
- In `app/frontend/src/lib/palette/agent-presets-settings.ts`, register `{ id: "settings-agent-clis", label: "Settings: Agent CLIs", onSelect: () => open(SETTINGS_PLACES.agentClis) }` inside `buildPresetSettingsActions` so the section is directly reachable via `Cmd+K` (Constitution V).

#### 3.3 Agent CLIs section (`app/frontend/src/components/settings-agent-clis.tsx` & `settings-agents-panel.tsx`)
- Create `app/frontend/src/components/settings-agent-clis.tsx` exporting `AgentClisSection`, rendered inside `GigSections` in `settings-agents-panel.tsx` (below `PresetsSection`, above `DispatchSection`) when `gig` is installed.
- Uses `SettingsSection`:
  - `title="Agent CLIs"`
  - `job="Installed agent CLIs, authentication readiness, and one-click install or upgrade."`
  - `testId="agent-clis-section"`
  - `anchor={SETTINGS_PLACES.agentClis}`
  - Header action: `Refresh` button (`smallButtonClass`) that re-fetches `GET /api/gig/clis/status`.
- Renders a compact list of per-CLI rows/cards (`data-testid="agent-cli-row-${cli.name}"`) that wrap cleanly at both desktop (1280px) and mobile (375px) viewports without horizontal overflow:
  - **Identity cluster**:
    - CLI icon rendered via `CliGlyph` + `resolveCliIcon(cli.icon || cli.name)` from `@/components/cli-icons`.
    - Display name (`cli.display_name || cli.name`), monospace CLI id (`cli.name`), optional verified version (`v${cli.verified}`).
    - External homepage link (only rendered when `cli.homepage` starts with `https://` or `http://`, with `target="_blank" rel="noopener noreferrer"` and accessible label like `Open ${displayName} homepage`).
  - **Status pills**:
    - Installation badge: `Installed` vs `Not installed`.
    - Auth readiness pill (`data-testid="agent-cli-auth-${cli.name}"`):
      - `ready`: green pill (`Ready`, tooltip naming `auth.method` when present, e.g. `Authenticated via file`).
      - `unauthenticated`: amber pill (`Sign in`).
      - `not_installed`: muted pill (`Not installed`) or suppressed when the install badge already states `Not installed` (keeping `data-testid` present with `not_installed` state for accessibility/assertions).
      - `unknown`: muted pill (`Unknown`).
  - **Copyable login hint** (when `auth.status === "unauthenticated"` or `auth.status === "unknown"`, and `auth.login` is non-empty):
    - Displays the joined command (e.g. `codex login` or `claude auth login`) in a `<code>` chip beside a `Copy` button (`copyToClipboard` with transient `Copied` confirmation).
  - **Install / Upgrade controls** (when `cli.install.methods` is non-empty):
    - When `cli.install.methods.length > 1`, a compact `<select>` (`aria-label="Install method for ${displayName}"`) offering `Auto` (`""`) + each `method.manager` (`brew`, `npm`, …).
    - Primary button: `Install` when `!cli.installed`, `Upgrade` when `cli.installed`.
    - When `cli.install.acp_adapter` is present with at least one method: secondary button `Install ACP` when `!cli.install.acp_adapter.installed` or `Upgrade ACP` when `cli.install.acp_adapter.installed` (with title naming `acp_adapter.binary`, e.g. `claude-agent-acp`).
    - Per-CLI in-flight state: disables buttons for that CLI and shows `Installing…` / `Upgrading…` while the POST is in flight (other CLIs remain interactive).
    - Inline feedback line per row (`role="status"` on success, `role="alert"` on error):
      - Success (`!res.error && (!res.exit_code || res.exit_code === 0)`): concise confirmation naming action, target, and manager (e.g. `Installed via brew` / `Upgraded ACP adapter via npm`), followed by automatic re-fetch of `GET /api/gig/clis/status` and invoking an `onChanged` callback to re-read `getGigPresets()`.
      - Failure (HTTP error or structured `res.error` / non-zero `res.exit_code`): displays the error message inline (and exit code when non-zero) without clearing other rows.

### 4. Test fixtures, Unit Tests, Playwright E2E & Demo Evidence

- **Fake `gig` fixtures**:
  - Extend `app/backend/internal/testutil/gig.go` with scripted `auth status --json` and `clis install|upgrade` responses.
  - Extend `app/backend/internal/gigfacts/testdata/gig` to handle `auth status --json` and `clis install|upgrade ... --json` cleanly on demo/e2e rigs without a live `gig`.
- **Backend Go tests**:
  - `app/backend/internal/gigfacts/clis_test.go`: tests `CLI` decode of `meta`/`home`/`auth`/`install`/`verified`/`can.approval`/`can.acp`, cache v5 refusal & v6 round-trip, `AuthStatus`, `CLIInstall`/`CLIUpgrade` (validation errors, dry-run, live success, live non-zero exit with structured result, gig refusal envelope, missing gig, timeout).
  - `app/backend/api/gig_clis_test.go`: tests `GET /api/gig/clis/status` (installed with merged auth + ACP adapter lookup, missing gig → `{"installed":false}`, fallback auth row), `POST /api/gig/clis/install` & `/upgrade` (bad JSON 400, bad identifier 400, gig refusal 400, missing gig 503, dry-run skips `gigFactsRefresh`, live success calls `gigFactsRefresh`, live failed exit_code skips `gigFactsRefresh`).
- **Frontend unit tests**:
  - `app/frontend/src/api/client.test.ts`: tests `getGigClisStatus`, `installGigCli`, `upgradeGigCli`.
  - `app/frontend/src/components/settings-agent-clis.test.tsx`: covers display name/icon/homepage, auth pills, copyable login command (`copyToClipboard`), Install/Upgrade + ACP Install/Upgrade, method selector, in-flight loading state, inline success + failure feedback, and refresh.
  - Update `app/frontend/src/components/settings-agents-panel.test.tsx`, `app/frontend/src/lib/palette/agent-presets-settings.test.ts`, and `app/frontend/src/lib/settings-address.test.ts`.
- **Playwright E2E & PR Evidence (`just demo`)**:
  - Extend `app/frontend/tests/e2e/_gig-stub.ts` to stub `GET /api/gig/clis/status`, `POST /api/gig/clis/install`, and `POST /api/gig/clis/upgrade` statefully so existing specs stay green and new specs never touch real `~/.config/gig` or package managers.
  - Add `app/frontend/tests/e2e/settings-agent-clis.spec.ts` covering desktop + mobile viewports (with file-header setup comment and per-`test()` JSDoc `Proves:` + `Steps:` comments per Constitution § Test Intent Comments).
  - Add `app/frontend/tests/demo/settings-agent-clis.demo.ts` and record desktop + mobile Before/After videos via `just demo settings-agent-clis --before`.

## Affected Memory

- `hexokit/api-and-sockets`: (modify) Document `GET /api/gig/clis/status`, `POST /api/gig/clis/install`, and `POST /api/gig/clis/upgrade` under the Agents `/api/gig/*` API surface.
- `hexokit/configuration`: (modify) Document `gigfacts` v6 cache fields (`meta`, `home`, `auth`, `install`, `verified`, `can.approval`, `can.acp`), `AuthStatus`, `CLIInstall`/`CLIUpgrade`, and post-install daemon facts refresh.
- `hexokit/ui/dialogs-and-state`: (modify) Document the **Agent CLIs** section inside Settings → Agents (`?settings=agents/clis`), auth readiness pills with copyable login hint, and one-click CLI / ACP install & upgrade actions.
- `hexokit/ui/keyboard-and-palette`: (modify) Document the `Settings: Agent CLIs` command-palette entry in `agent-presets-settings.ts`.

## Impact

- **Backend**:
  - `app/backend/internal/gigfacts/gigfacts.go`, `cache.go`, `clis.go` (new), `clis_test.go` (new), `testdata/gig`
  - `app/backend/internal/gigsettings/types.go`
  - `app/backend/internal/testutil/gig.go`
  - `app/backend/api/gig_clis.go` (new), `gig_clis_test.go` (new), `router.go`
- **Frontend**:
  - `app/frontend/src/api/client.ts`, `client.test.ts`
  - `app/frontend/src/lib/settings-address.ts`, `settings-address.test.ts`
  - `app/frontend/src/lib/palette/agent-presets-settings.ts`, `agent-presets-settings.test.ts`
  - `app/frontend/src/components/settings-agent-clis.tsx` (new), `settings-agent-clis.test.tsx` (new)
  - `app/frontend/src/components/settings-agents-panel.tsx`, `settings-agents-panel.test.tsx`
  - `app/frontend/tests/e2e/_gig-stub.ts`, `settings-agent-clis.spec.ts` (new)
  - `app/frontend/tests/demo/settings-agent-clis.demo.ts` (new)
- **No constitution or route-set changes**: stays strictly inside the single Settings overlay (`?settings=agents/clis`), uses `GET`/`POST` only, uses `exec.CommandContext` with bounded timeouts and validated argv slices, exposes zero secrets.

## Open Questions

None — all architectural, API, security, and UI placement decisions are settled by the `gig v0.7.0` adoption plan (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`) and HexoKit's constitution.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Bump `gigfacts` seed cache `cacheVersion` from 5 to 6 | Adding `Meta`, `Home`, `Auth`, `Install`, `Verified`, `Can.Approval`, `Can.ACP` to `gigfacts.CLI` follows the exact precedent in `cache.go` (v2–v5 bumps) so older caches are refused and re-read rather than returning zeroed metadata. | S:90 R:95 A:100 D:100 |
| 2 | Certain | Keep `GET /api/gig/clis/status` returning `{"installed":false}` when `gig` is absent, and `POST /api/gig/clis/{install,upgrade}` returning HTTP 503 | Explicitly specified in the H2 brief and matches `GET /api/gig/presets` + `s.writeGigError` conventions in `api/gig_presets.go`. | S:95 R:95 A:100 D:100 |
| 3 | Certain | Place the Agent CLIs section inside Settings → Agents (`?settings=agents/clis`) and register `Settings: Agent CLIs` in `agent-presets-settings.ts` | Constitution IV forbids new settings routes/surfaces; Constitution V requires command palette parity; explicitly specified in the H2 brief and Plan Decisions. | S:95 R:95 A:100 D:100 |
| 4 | Certain | Validate `cli` and optional `method` via `validate.ValidateIdentifier`, use `180s` timeout for live install/upgrade and `15s` for dry-run / auth status, never holding preset `writeMu` or daemon locks | Explicitly specified in H2 brief, Plan Rules, and Constitution I (Security First). | S:95 R:95 A:100 D:100 |
| 5 | Confident | Derive `install.acp_adapter.installed` via `exec.LookPath(adapter.Binary)` in `GET /api/gig/clis/status` | Live `gig clis --full --json` publishes `install.acp_adapter.binary` and `methods` without an `installed` boolean; probing `LookPath` on gig's declared binary lets the UI accurately choose between `Install ACP` and `Upgrade ACP` without hardcoding any CLI table. | S:70 R:85 A:80 D:70 |
| 6 | Confident | Return HTTP 200 with structured `CLIInstallResult` (`exit_code`, `error`, `manager`, `argv`) when a live package-manager command exits non-zero, while gig refusals (unknown CLI, bad method, no ACP adapter) return HTTP 400 | Preserves the rich diagnostic fields (`manager`, `argv`, `exit_code`, `error`) for inline UI feedback without clobbering them through `throwOnError`, while keeping validation and gig operational refusals on standard HTTP 400. | S:70 R:80 A:80 D:70 |
| 7 | Confident | Mount `AgentClisSection` below `PresetsSection` (above `DispatchSection`) inside `GigSections`, fetching `/api/gig/clis/status` independently on mount and refreshing both CLIs status and presets after a live install/upgrade | Keeps existing preset controls at the top of Settings → Agents, degrades automatically when `gig` is absent, avoids blocking the whole panel on auth probes, and keeps preset CLI dropdowns in sync after installing a new CLI. | S:75 R:85 A:80 D:70 |
| 8 | Certain | Guard external homepage links to `http://` / `https://` schemes and reuse `CliGlyph` / `resolveCliIcon` + `copyToClipboard` | Prevents unsafe link schemes from custom user CLI definitions, reuses HexoKit's existing CLI icon catalog with generic `"agent"` fallback (Constitution III), and reuses the shared clipboard utility. | S:80 R:95 A:95 D:90 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
