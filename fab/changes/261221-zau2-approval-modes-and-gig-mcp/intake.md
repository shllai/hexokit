# Intake: Approval Modes (--approval) & MCP Management (gig mcp)

**Change**: 261221-zau2-approval-modes-and-gig-mcp
**Created**: 2026-12-21

## Origin

> Execute step H4 (Approval mode picker (--approval bypass|ask|plan in riff, xk riff, POST /api/spawn, spawn-agent-dialog.tsx) + MCP management (gig mcp ls|status|install|rm, /api/gig/mcp*, MCP Servers section in Settings → Agents)) of the plan at /home/ubuntu/code/shllai/hexokit/fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md. Read the whole plan first (Decisions and Rules bind you), then implement only the H4 Brief.

Initiated as **Step H4** of the serial unattended `gig v0.7.0` adoption plan (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`), immediately following H1 (`261221-mpid-gig-v07-hooks-relay`), H2 (`261221-eyn9-settings-agent-clis-auth-install`), and H3 (`261221-4pzi-session-stats-and-gig-quota`). All binding Plan Decisions, Plan Rules, and HexoKit Constitution rules (v3.2.0) were verified against live `gig v0.7.0` on this host and the current `main` tree.

## Why

`gig v0.6.0` and `gig v0.7.0` expanded `gig`'s cross-CLI contract with two high-leverage capabilities that HexoKit does not yet expose:

1. **Per-spawn approval modes (`--approval bypass|ask|plan`).** Different agent CLIs support different permission postures (`agy`, `claude`, `copilot`, `kimi` support `["bypass", "ask", "plan"]`; `codex`, `opencode` support `["bypass", "ask"]`; `pi` supports `["bypass"]`). Today, neither `xk riff`, `POST /api/riff`, nor `spawn-agent-dialog.tsx` exposes `--approval`, forcing every spawned agent tab into the CLI's default (`bypass`) even when the user wants interactive approval (`ask`) or read-only planning (`plan`).
2. **Cross-CLI MCP server management (`gig mcp ls|status|install|rm`).** Users running multiple agent CLIs (`claude`, `codex`, `pi`, `agy`, `copilot`, `opencode`, `kimi`) must currently edit up to 7 disparate JSON/TOML config files by hand to inspect or install shared MCP servers, with risk of clobbering user-authored entries or leaking literal secrets into config files. `gig v0.7.0` owns tool-marked (`_gig_owner`) MCP config management with non-secret `$NAME` env-var references, but HexoKit has no `gigfacts` wrapper, HTTP routes, or **Settings → Agents** UI for it.

Exposing both strictly through `internal/riff`, `internal/gigfacts`, `POST /api/riff`, `/api/gig/mcp*`, `spawn-agent-dialog.tsx`, and **Settings → Agents** keeps HexoKit compliant with Constitution Principles I (Security First / no secrets), III (Wrap, Don't Reinvent), IV (Minimal Surface Area — single Settings surface, no new routes), V (Keyboard-First / command palette), and IX (Uniform HTTP Verb — `GET` reads, `POST` mutations).

## What Changes

### Part 1 — Approval Modes in Backend & CLI (`internal/riff`, `cmd/xk/riff.go`, `api/riff.go`)

#### 1.1 Closed-set `riff.ApprovalMode` type (`app/backend/internal/riff/gig.go`)

Define a named closed-set type per `fab/project/code-quality.md`:

```go
// ApprovalMode is gig's per-launch permission posture (--approval).
// Empty means omitted (defaults to gig's/CLI's default, "bypass").
type ApprovalMode string

const (
	ApprovalBypass ApprovalMode = "bypass"
	ApprovalAsk    ApprovalMode = "ask"
	ApprovalPlan   ApprovalMode = "plan"
)

// ParseApprovalMode validates a raw approval mode string.
// An empty string returns ("", nil) to represent the omitted default.
func ParseApprovalMode(raw string) (ApprovalMode, error)
```

- Valid non-empty values: `"bypass"`, `"ask"`, `"plan"`. Anything else returns an error naming the allowed values (`bypass, ask, plan`).
- Forward `--approval <mode>` when `approval != ""` to **both**:
  - `whoArgs(role, preset, cli, approval)` → `gig who <role> [--preset P] [--cli C] [--approval M] --json`
  - `gigStartArgv(role, preset, cli, approval)` → `gig start <role> [--preset P] [--cli C] [--approval M] --`
- **Important refusal behavior in `resolveGig`**: live `gig v0.7.0` exits `1` with JSON error envelope `{"schema":1,"error":{"code":"operational","message":"CLI \"pi\" does not support approval mode \"ask\" (supported: bypass)"}}` when the resolved CLI lacks the requested approval mode.
  - When `approval != ""` and `gig who` exits `1`, inspect the JSON error envelope (`switchEnvelopeError` / envelope error message): if the refusal is about approval mode (not an unknown/stale preset), do **not** silently drop `--preset` and retry — surface gig's message as a `ValidationErr` (`ExitValidation` → CLI exit `2`, HTTP `400`).
  - Keep existing `ResolveAgent` / `ResolveLauncher` signatures intact (or delegate to `ResolveAgentWithApproval` / `ResolveOptions`) so existing callers need zero churn.
- Add `Approval ApprovalMode` to `riff.Options` (`app/backend/internal/riff/riff.go`):
  - Validate via `ParseApprovalMode(string(opts.Approval))` at the top of `SpawnObserved` (before any subprocess).
  - Reject non-empty `opts.Approval` when `kind == SpawnKindShell` (`"xk riff: shell spawn cannot carry task, preset, role, approval, or chat"`).
  - Pass `opts.Approval` into interactive agent resolution for fresh agent spawns (`opts.Chat == ""`). (Chat resume/fork/switch keep their existing conversation launchers.)

#### 1.2 `xk riff --approval` CLI flag (`app/backend/cmd/xk/riff.go`)

- Add `approval string` to `riffOpts` (reset in `runRiffWithExitCode`) and register:
  ```go
  cmd.Flags().StringVar(&opts.approval, "approval", "", "Approval mode for this launch (bypass, ask, plan; default: bypass)")
  ```
- Update `cmd.Use` and `cmd.Long` help text to document `--approval <bypass|ask|plan>`.
- Validate `opts.approval` in `runRiff` Step 0 via `riff.ParseApprovalMode(opts.approval)` — invalid values return `usageError(...)` (exit `2`) before preconditions or subprocesses.
- Pass parsed `ApprovalMode` into `riff.ResolveAgentWithApproval(ctx, repoRoot, riff.DefaultRole, agentPreset, approval)` in Step 7 when `specLaunchesAgent(spec)` is true.
- If `gig who` refuses the approval mode for the resolved CLI, `runRiff` returns `*riff.ExitCodeError{Code: riff.ExitValidation}` (exit `2`) with gig's message before creating any worktree or window.

#### 1.3 `POST /api/riff` optional `approval` field (`app/backend/api/riff.go`)

- Add `Approval string `json:"approval"`` to `handleRiffSpawn`'s request body struct (note: HexoKit's existing spawn endpoint is `POST /api/riff` — no duplicate `/api/spawn` route is added per Constitution IV).
- Validate `body.Approval` via `riff.ParseApprovalMode(body.Approval)` before deriving repo root or touching any subprocess — invalid values return HTTP `400` with a clear error message.
- Reject non-empty `body.Approval` when `kind == riff.SpawnKindShell` with HTTP `400`.
- Forward parsed `approval` to `riff.Options{..., Approval: approval}`. If `gig who` rejects the mode for the resolved CLI, `riffStatusForError` maps `ExitValidation` to HTTP `400`.
- Also enrich `riff.GigPreset` (returned inside `GET /api/riff/presets` as `agent_presets`) with optional `Session *GigApplied` (`cli`, `model`, `effort` — already emitted by `gig preset ls --json`) if helpful, or keep `GET /api/gig/presets` as the authoritative source of `clis[].can.approval` + `presets[].session` + `machine_default`.

---

### Part 2 — Approval Mode Selector in `spawn-agent-dialog.tsx`

#### 2.1 API client (`app/frontend/src/api/client.ts`)

- Export `export type GigApprovalMode = "bypass" | "ask" | "plan";`
- Add optional `approval?: GigApprovalMode` to `SpawnRiffOptions`.
- In `spawnRiff(server, session, opts)`: only include `body.approval = opts.approval` when `opts.approval` is set and not `"bypass"` (omitted defaults to `bypass`, keeping default POST bodies 100% backward-compatible with existing tests and callers).

#### 2.2 `SpawnAgentDialog` (`app/frontend/src/components/spawn-agent-dialog.tsx`)

- Fetch `getGigPresets()` best-effort alongside `getRiffPresets(server, session)` on dialog open (non-blocking: if `getGigPresets()` fails or returns `{ installed: false }`, simply hide the Approval selector — never block spawning).
- Determine the resolved CLI for the current `(agentPreset, role)` selection:
  1. Effective preset name:
     - Explicit `agentPreset` (when not `""` and not `NO_AGENT_PRESET`), else
     - `NO_AGENT_PRESET` → gig's built-in preset (`presets.find(p => p.builtin)?.name`), else
     - `agentPresetInherited?.name` (from group or workspace), else
     - `gigPresetsDoc.machine_default`, else
     - built-in preset.
  2. When `role === DEFAULT_ROLE` (`"session"`), read the CLI directly from the matching preset's `session?.cli` (already on `GET /api/gig/presets` — zero extra network call). When `role !== DEFAULT_ROLE` and an effective preset is known, optionally consult `showGigPreset(effectivePreset)` (cached per dialog lifetime) for `applies[role]?.cli`, falling back to `session?.cli`.
  3. Look up that CLI in `gigPresetsDoc.clis` and read `can.approval ?? []` (filtered to valid `GigApprovalMode` values).
- **Visibility rule (Plan Decision)**: render the compact **Approval** segmented control (`role="radiogroup"` or segmented buttons with `aria-label="Approval mode"`) **only** when the resolved CLI's `can.approval.length > 1`:
  - Example: `claude`/`agy`/`copilot`/`kimi` → shows `[bypass | ask | plan]` (default `bypass`).
  - Example: `codex`/`opencode` → shows `[bypass | ask]` (default `bypass`).
  - Example: `pi` (`["bypass"]`) or gig unavailable → selector is hidden completely.
- **Auto-reset on CLI change**: if the user selected `plan` and then switches to a preset whose CLI only supports `["bypass", "ask"]` (or `["bypass"]`), reset `approval` to `"bypass"` so an unsupported mode is never submitted.
- On submit, pass `approval: supportedApprovals.length > 1 && approval !== "bypass" ? approval : undefined` to `spawnRiff`.
- Keyboard accessibility: Enter submits from the dialog; segmented controls are keyboard-focusable buttons/radios using the shared Control/coarse-pointer styling.

---

### Part 3 — MCP Backend Wrappers (`internal/gigfacts/mcp.go`) & API (`app/backend/api/gig_mcp.go`)

#### 3.1 Verified `gig v0.7.0` MCP contracts & wrappers (`app/backend/internal/gigfacts/mcp.go`)

Verified live against `gig version v0.7.0` on this host:

- **Timeouts**:
  - `MCPReadTimeout = gigsettings.RefreshTimeout` (`15s`) for `gig mcp ls --json` and `gig mcp status --json`.
  - `MCPWriteTimeout = EventsTimeout` (`30s`) for `gig mcp install` and `gig mcp rm` (rewrites up to 7 CLI config files).

- **Types**:
  ```go
  type MCPServerSummary struct {
  	Name       string   `json:"name"`
  	Transport  string   `json:"transport"`            // "stdio" | "http" (or "sse")
  	Owner      string   `json:"owner"`                // "user" or tool name e.g. "hexokit"
  	Command    []string `json:"command,omitempty"`
  	URL        string   `json:"url,omitempty"`
  	EnvKeys    []string `json:"env_keys,omitempty"`   // key names ONLY — never values
  	HeaderKeys []string `json:"header_keys,omitempty"`
  }

  type MCPCLIRow struct {
  	CLI       string             `json:"cli"`
  	Installed bool               `json:"installed"`
  	Installer string             `json:"installer"`
  	Path      string             `json:"path"`
  	Project   string             `json:"project,omitempty"`
  	Key       string             `json:"key"`
  	Found     bool               `json:"found"`
  	Servers   []MCPServerSummary `json:"servers"`
  }

  type MCPStatusState string

  const (
  	MCPStateCurrent    MCPStatusState = "current"
  	MCPStateStale      MCPStatusState = "stale"
  	MCPStateDangling   MCPStatusState = "dangling"
  	MCPStateMissing    MCPStatusState = "missing"
  	MCPStateUnreadable MCPStatusState = "unreadable"
  	MCPStateUnknown    MCPStatusState = "unknown"
  )

  func ParseMCPStatusState(s string) (MCPStatusState, bool)

  type MCPStatusRow struct {
  	CLI      string         `json:"cli"`
  	Tool     string         `json:"tool"`
  	Server   string         `json:"server"`
  	Path     string         `json:"path,omitempty"`
  	Present  bool           `json:"present"`
  	Current  bool           `json:"current"`
  	Runnable *bool          `json:"runnable"` // nullable in gig output
  	State    MCPStatusState `json:"state"`
  	Detail   string         `json:"detail,omitempty"`
  }

  type MCPInstallSpec struct {
  	Transport string            `json:"transport"`
  	Argv      []string          `json:"argv,omitempty"`
  	URL       string            `json:"url,omitempty"`
  	Env       map[string]string `json:"env,omitempty"`
  }

  type MCPCLIAction struct {
  	CLI    string `json:"cli"`
  	Path   string `json:"path,omitempty"`
  	Action string `json:"action"` // written|would-write|unchanged|refused|removed|would-remove|absent|error
  	Server string `json:"server,omitempty"`
  	Detail string `json:"detail,omitempty"`
  	Error  string `json:"error,omitempty"`
  }

  type MCPInstallResult struct {
  	By     string         `json:"by"`
  	Name   string         `json:"name"`
  	Spec   MCPInstallSpec `json:"spec"`
  	DryRun bool           `json:"dry_run"`
  	Record string         `json:"record,omitempty"`
  	CLIs   []MCPCLIAction `json:"clis"`
  }

  type MCPRemoveResult struct {
  	By            string         `json:"by"`
  	Name          string         `json:"name,omitempty"`
  	DryRun        bool           `json:"dry_run"`
  	Record        string         `json:"record,omitempty"`
  	RecordRemoved bool           `json:"record_removed"`
  	CLIs          []MCPCLIAction `json:"clis"`
  }

  type MCPInstallOptions struct {
  	By     string            // defaults to ToolName ("hexokit") when empty
  	Name   string            // required server name
  	CLIs   []string          // optional target CLI subset
  	DryRun bool
  	Env    map[string]string // stdio only; values MUST be $NAME or "0"|"1"|"true"|"false"
  	Argv   []string          // stdio transport (mutually exclusive with URL)
  	URL    string            // HTTP/SSE transport (mutually exclusive with Argv)
  }

  type MCPRemoveOptions struct {
  	By     string   // defaults to ToolName ("hexokit") when empty
  	Name   string   // optional (empty removes all servers owned by By)
  	CLIs   []string // optional target CLI subset
  	DryRun bool
  }
  ```

- **Functions**:
  1. `MCPList(ctx context.Context) ([]MCPCLIRow, []string, error)` — runs `gig mcp ls --json`.
  2. `MCPStatus(ctx context.Context) ([]MCPStatusRow, []string, error)` — runs `gig mcp status --json`. **Critical**: `gig mcp status --json` exits `1` whenever any installed CLI has a stale, dangling, or unreadable row, while still emitting a valid schema-1 JSON envelope on stdout. Decode exit-1 envelopes with a non-nil `result` (mirroring `gigfacts.EventsStatus` / `handleCLIActionExecError`), returning the rows cleanly instead of failing with HTTP 502.
  3. `MCPInstall(ctx context.Context, opts MCPInstallOptions) (MCPInstallResult, []string, error)` — validates all inputs before exec, builds explicit argv:
     - `gig mcp install --by <tool> <name> [--cli <c>]... [--dry-run] [--env KEY=VAL]... --json (--url <url> | -- <argv...>)`
     - Note `--json` MUST appear **before** `--` so it is not forwarded as part of `<argv...>`.
     - Sort `Env` keys deterministically.
  4. `MCPRemove(ctx context.Context, opts MCPRemoveOptions) (MCPRemoveResult, []string, error)` — validates all inputs before exec, builds explicit argv:
     - `gig mcp rm --by <tool> [<name>] [--cli <c>]... [--dry-run] --json`

- **Strict Pre-Exec Validation (Constitution I & gig Principle VII — returns `*gigsettings.ValidationError` → HTTP 400)**:
  - `By`: default `ToolName` (`"hexokit"`) when empty; validate via `validate.ValidateIdentifier(by, "Tool name")`; reject `"user"` (`"Tool name \"user\" is reserved for user-authored entries"`).
  - `Name`: required on install (optional on remove); validate via `validate.ValidateIdentifier` (or allow `[A-Za-z0-9][A-Za-z0-9._-]{0,63}` — no leading `-`, no whitespace/control chars).
  - `CLIs`: each entry validated via `validate.ValidateIdentifier(c, "CLI name")`.
  - Transport (install): MUST specify **either** `len(Argv) > 0` **or** `URL != ""`, never both, never neither.
  - `Argv` (stdio): `strings.TrimSpace(Argv[0]) != ""`, no NUL (`\x00`), CR (`\r`), or LF (`\n`) in any element.
  - `URL` (http): `url.Parse` must succeed with scheme `http` or `https`, non-empty `Host`, no whitespace or control characters.
  - `Env` (stdio only):
    - Reject non-empty `Env` when `URL != ""` (`"env variables are only supported for stdio MCP servers"`).
    - Key regex: `^[A-Za-z_][A-Za-z0-9_]*$`.
    - Value allowlist: MUST match `^\$[A-Za-z_][A-Za-z0-9_]*$` OR be one of `"0"`, `"1"`, `"true"`, `"false"`. **Reject any raw literal secret/string (e.g. `"sk-live-123"`, `"secret"`, `"${FOO}"`, `""`) with HTTP 400 before invoking `gig`!**

#### 3.2 HTTP API routes (`app/backend/api/gig_mcp.go` + `app/backend/api/router.go`)

Register in `router.go` next to the existing `/api/gig/*` routes (all reads `GET`, all mutations `POST` per Constitution IX):

- **`GET /api/gig/mcp`**:
  - Calls `gigfacts.MCPList(r.Context())` and `gigfacts.MCPStatus(r.Context())`.
  - When `errors.Is(err, gigsettings.ErrNotInstalled)`, returns HTTP `200` `{"installed": false}` (matching `GET /api/gig/presets`, `GET /api/gig/clis/status`, `GET /api/gig/quota`).
  - Otherwise returns HTTP `200`:
    ```json
    {
      "installed": true,
      "clis": [ /* []gigfacts.MCPCLIRow */ ],
      "status": [ /* []gigfacts.MCPStatusRow */ ],
      "warnings": [ /* deduplicated []string */ ]
    }
    ```
- **`POST /api/gig/mcp/install`**:
  - Request body:
    ```json
    {
      "by": "hexokit",
      "name": "linear",
      "clis": ["claude", "codex"],
      "dry_run": false,
      "argv": ["npx", "-y", "linear-mcp"],
      "url": "",
      "env": { "LINEAR_API_KEY": "$LINEAR_API_KEY", "DEBUG": "1" }
    }
    ```
  - Calls `gigfacts.MCPInstall` (errors mapped via `s.writeGigError`: validation/refusal → `400`, usage → `500`, unavailable → `502`, gig missing → `503`).
  - Returns HTTP `200` `{ ...MCPInstallResult, "warnings": [...] }`.
- **`POST /api/gig/mcp/remove`**:
  - Request body:
    ```json
    {
      "by": "hexokit",
      "name": "linear",
      "clis": ["claude"],
      "dry_run": false
    }
    ```
  - Calls `gigfacts.MCPRemove`, returns HTTP `200` `{ ...MCPRemoveResult, "warnings": [...] }`.

---

### Part 4 — MCP Servers Section in Settings → Agents + Palette + Tests + Demo

#### 4.1 Frontend API client (`app/frontend/src/api/client.ts`)

Add typed wrappers matching `getGigClisStatus` / `installGigCli`:
- Types: `GigMcpServerSummary`, `GigMcpCliRow`, `GigMcpStatusState`, `GigMcpStatusRow`, `GigMcpDocument`, `GigMcpCliAction`, `GigMcpInstallRequest`, `GigMcpInstallResult`, `GigMcpRemoveRequest`, `GigMcpRemoveResult`.
- Functions:
  - `getGigMcp(): Promise<GigMcpDocument>` (`GET /api/gig/mcp`)
  - `installGigMcp(req: GigMcpInstallRequest): Promise<GigMcpInstallResult>` (`POST /api/gig/mcp/install`)
  - `removeGigMcp(req: GigMcpRemoveRequest): Promise<GigMcpRemoveResult>` (`POST /api/gig/mcp/remove`)

#### 4.2 Settings → Agents → MCP Servers UI (`app/frontend/src/components/settings-agent-mcp.tsx`)

Mounted inside `settings-agents-panel.tsx` immediately after `<AgentClisSection />` (Constitution IV — single Settings surface, zero new routes):

- **Section shell**: `<SettingsSection title="MCP Servers" job="Inspect and manage MCP servers configured across installed agent CLIs." testId="agent-mcp-section" anchor={SETTINGS_PLACES.agentMcp}>`
- **Refresh button** + **Add server** toggle button in section header.
- **Server list** (aggregated across `doc.clis` by `(name, owner)` so a server installed in 5 CLIs renders as one clean row rather than 5 duplicated rows, while preserving per-CLI badges & status pills):
  - Server name, owner pill (`user` neutral read-only pill vs tool name pill e.g. `hexokit` accent pill), transport pill (`stdio` / `http`).
  - Command summary (`npx -y linear-mcp`) or URL (`https://…`), plus env/header key names as chips (e.g. `env: LINEAR_API_KEY` — key names only, never values).
  - Installed CLI badges with status indicator from `doc.status` when present (`current` green, `stale`/`dangling`/`missing`/`unreadable` yellow/red with detail tooltip).
  - **Remove** button shown **only** for tool-owned entries (`owner !== "user"`). Clicking Remove calls `removeGigMcp({ by: owner, name })` with in-flight disabled state (`Removing…`), inline feedback, and reloads `getGigMcp()`. User-authored entries (`owner === "user"`) render read-only with a `user` badge and no Remove button.
  - Empty state when no MCP servers are configured across installed CLIs.
- **Add managed server form** (collapsible inline form):
  - **Name** input (e.g. `linear`).
  - **Transport** toggle: `stdio` | `URL`.
  - When `stdio`:
    - **Command** input (whitespace-split argv preview or explicit command + args; simple POSIX/whitespace tokenizer with clear placeholder e.g. `npx -y linear-mcp`).
    - **Env refs** dynamic key/value rows (`+ Add env`), placeholder `$ENV_VAR` or `0`/`1`/`true`/`false`, with helper note `"Use $VAR references or 0/1/true/false — literal secrets are rejected."` and inline validation feedback.
  - When `URL`:
    - **URL** input (`https://mcp.example.com/sse`).
  - **Target CLIs** optional checkboxes (pre-checked or `"All installed CLIs"` default; lists installed CLIs from `doc.clis`).
  - **Install** button with in-flight state (`Installing…`), inline error alert (displaying HTTP 400 validation or gig refusal messages cleanly), and reload on success.
- Responsive layout: stacks cleanly at 375px mobile width with no horizontal overflow and coarse touch targets.

#### 4.3 Settings Address & Command Palette (Constitution V)

- `app/frontend/src/lib/settings-address.ts`: add `agentMcp: { tab: "agents", section: "mcp" }` to `SETTINGS_PLACES`.
- `app/frontend/src/lib/palette/agent-presets-settings.ts`: register `{ id: "settings-agent-mcp", label: "Settings: MCP servers", onSelect: () => open(SETTINGS_PLACES.agentMcp) }`.

#### 4.4 Tests & PR Evidence (Plan Rule 4 & Constitution § PR Evidence / § Test Intent Comments)

- **Fake `gig` test fixture** (`app/backend/internal/testutil/gig.go`): extend fake `gig` to support `--approval <mode>` on `who`/`start` (including refusing unsupported modes like `pi` + `ask`) and `mcp ls|status|install|rm --json` (including stale exit-1 status and env validation/refusal).
- **Backend Go tests**:
  - `internal/riff/gig_test.go` & `internal/riff/riff_test.go`: `ParseApprovalMode`, `--approval` forwarding to both `gig who` and `gig start`, CLI refusal returning `ExitValidation` without silently dropping preset, shell-spawn rejection.
  - `cmd/xk/riff_test.go`: `xk riff --approval bypass|ask|plan`, invalid `--approval bogus` exiting 2 before preconditions, CLI refusal exiting 2.
  - `api/riff_test.go`: `POST /api/riff` with valid `approval`, invalid `approval` → 400, `kind: "shell"` + `approval` → 400, CLI refusal → 400.
  - `internal/gigfacts/mcp_test.go`: `MCPList`, `MCPStatus` (both exit-0 and exit-1 stale/dangling envelopes), `MCPInstall` (stdio + URL + dry-run + strict `$NAME`/boolean env validation rejecting raw literals + rejecting env on URL + rejecting `"user"` tool), `MCPRemove`.
  - `api/gig_mcp_test.go`: `GET /api/gig/mcp` (installed, gig missing `{"installed":false}`, stale status), `POST /api/gig/mcp/install` (valid stdio/URL, raw secret literal → 400, malformed URL → 400, both argv & URL → 400, gig refusal → 400), `POST /api/gig/mcp/remove`.
- **Frontend unit tests**:
  - `src/api/client.test.ts`: `spawnRiff` omitting `approval` when unset/`bypass` and sending `approval` when `ask`/`plan`; `getGigMcp`, `installGigMcp`, `removeGigMcp`.
  - `src/components/spawn-agent-dialog.test.tsx`: shows Approval segmented control for multi-mode CLIs (`claude` → 3 modes, `codex` → 2 modes), hides for single-mode CLIs (`pi`) or when gig is absent, resets unsupported mode on preset change, submits selected approval mode.
  - `src/components/settings-agent-mcp.test.tsx`: renders user (read-only) vs tool-owned (removable) MCP servers, status badges, Add server form (stdio + `$VAR` env refs, URL, literal-secret error surfacing), Remove action, gig-not-installed handling.
  - `src/lib/settings-address.test.ts`, `src/lib/palette/agent-presets-settings.test.ts`, `src/hooks/use-global-palette-actions.test.tsx`: `agents/mcp` address & `"Settings: MCP servers"` palette action.
- **Playwright E2E tests** (desktop + mobile, with required JSDoc `Proves:` / `Steps:` intent comments per Constitution § Test Intent Comments):
  - Exercise Spawn Agent dialog approval mode visibility/selection/submission and Settings → Agents → MCP Servers listing, adding (with literal-secret validation error + valid `$VAR` install), and removing tool-owned entries (confirming user entries stay read-only).
- **PR Evidence (`just demo`)**:
  - CLI demo `app/backend/tests/demo/gig-approval-modes.demo` (`just demo gig-approval-modes --before`) demonstrating `xk riff --help` / `--approval` validation & behavior.
  - Web UI demo `app/frontend/tests/demo/approval-modes-and-mcp.demo.ts` (`just demo approval-modes-and-mcp --before`) recording desktop + mobile Before/After videos of the Spawn Agent approval picker and Settings → Agents → MCP Servers workflow.

## Affected Memory

- `hexokit/xk-riff`: (modify) Document `--approval <bypass|ask|plan>` flag on `xk riff`, `riff.ApprovalMode` closed-set type, `riff.Options.Approval`, forwarding `--approval` to `gig who` and `gig start`, and validation/refusal semantics.
- `hexokit/api-and-sockets`: (modify) Document optional `approval` field on `POST /api/riff` and the new `GET /api/gig/mcp`, `POST /api/gig/mcp/install`, and `POST /api/gig/mcp/remove` routes (including non-secret `$NAME`/toggle env validation).
- `hexokit/architecture/backend-packages`: (modify) Document `internal/gigfacts` MCP wrappers (`MCPList`, `MCPStatus`, `MCPInstall`, `MCPRemove`, `MCPStatusState`) and exit-1 status envelope decoding.
- `hexokit/ui/dialogs-and-state`: (modify) Document the conditional Approval mode selector in `SpawnAgentDialog` (`can.approval.length > 1`) and the **MCP Servers** section in Settings → Agents (`?settings=agents/mcp`).
- `hexokit/ui/keyboard-and-palette`: (modify) Document the `"Settings: MCP servers"` command palette action and `SETTINGS_PLACES.agentMcp`.

## Impact

- **Backend Go**:
  - `app/backend/internal/riff/gig.go`, `app/backend/internal/riff/riff.go` (+ `*_test.go`)
  - `app/backend/cmd/xk/riff.go` (+ `riff_test.go`)
  - `app/backend/api/riff.go`, `app/backend/api/router.go`, new `app/backend/api/gig_mcp.go` (+ `*_test.go`)
  - New `app/backend/internal/gigfacts/mcp.go` (+ `mcp_test.go`)
  - `app/backend/internal/testutil/gig.go`
  - New `app/backend/tests/demo/gig-approval-modes.demo`
- **Frontend TypeScript/React**:
  - `app/frontend/src/api/client.ts` (+ `client.test.ts`)
  - `app/frontend/src/components/spawn-agent-dialog.tsx` (+ `spawn-agent-dialog.test.tsx`)
  - New `app/frontend/src/components/settings-agent-mcp.tsx` (+ `settings-agent-mcp.test.tsx`)
  - `app/frontend/src/components/settings-agents-panel.tsx`
  - `app/frontend/src/lib/settings-address.ts` (+ `settings-address.test.ts`)
  - `app/frontend/src/lib/palette/agent-presets-settings.ts` (+ `agent-presets-settings.test.ts`)
  - `app/frontend/src/hooks/use-global-palette-actions.test.tsx`
  - New Playwright E2E spec under `app/frontend/tests/e2e/` + demo spec `app/frontend/tests/demo/approval-modes-and-mcp.demo.ts`
- **Dependencies**: None (uses existing `gig v0.7.0` CLI, existing Go stdlib + chi + cobra, existing React/Tailwind/Vitest/Playwright stack).

## Open Questions

None — all design choices, validation contracts, routes, and UI surfaces are bound by the plan (`26-12-21-hexokit-gig-v07-adoption.md`), verified live `gig v0.7.0` CLI output, and the HexoKit Constitution (v3.2.0).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Add optional `approval` to HexoKit's existing `POST /api/riff` endpoint rather than creating a new `/api/spawn` route | Codebase has no `/api/spawn` route; `POST /api/riff` (`api/riff.go`) is the sole web spawn route called by `spawn-agent-dialog.tsx` via `spawnRiff()`, and Constitution IV forbids duplicate routes. | S:95 R:90 A:100 D:95 |
| 2 | Certain | Forward `--approval <mode>` to both `gig who` (resolution/validation) and `gig start` (interactive launch), and surface gig's unsupported-mode exit-1 refusal as a `ValidationErr` (HTTP 400 / CLI exit 2) without silently retrying without `--preset` | Verified live on `gig v0.7.0`: both `gig who` and `gig start` accept `--approval`, and `gig who` exits 1 with a schema-1 JSON error when a CLI (e.g. `pi`) lacks the requested mode. | S:95 R:95 A:100 D:95 |
| 3 | Certain | Model approval mode as a named closed-set Go type `riff.ApprovalMode` (`bypass`, `ask`, `plan`) with `ParseApprovalMode`; treat omitted/`bypass` as default and omit `"bypass"` on the wire from `spawnRiff` | Follows `fab/project/code-quality.md` closed-set enum rule and Plan Decision ("Omitted defaults to `bypass`, 100% backward-compatible"). | S:95 R:95 A:95 D:95 |
| 4 | Confident | Resolve the selected CLI's `can.approval` in `spawn-agent-dialog.tsx` from `GET /api/gig/presets` (`clis[].can.approval`, `presets[].session`, `machine_default`) + `GET /api/riff/presets` (`agentPresetInherited`), consulting `showGigPreset` when a non-`session` role is picked; auto-reset to `bypass` if switching preset/role lands on a CLI that lacks the chosen mode | Reuses existing `/api/gig/presets` and `/api/riff/presets` endpoints with zero new API routes (Constitution IV) and honors Plan Decision to render the selector only when `can.approval.length > 1`. | S:80 R:85 A:75 D:75 |
| 5 | Certain | Strictly validate MCP `--env KEY=VAL` on the backend before invoking `gig`: stdio-only, env key `^[A-Za-z_][A-Za-z0-9_]*$`, value strictly `$NAME` (`^\$[A-Za-z_][A-Za-z0-9_]*$`) or boolean toggle (`"0"`, `"1"`, `"true"`, `"false"`), rejecting raw literals with HTTP 400 | Explicit Plan Decision, Constitution I (Security First), and gig Principle VII (never store or pass literal secrets). | S:95 R:95 A:100 D:95 |
| 6 | Certain | `GET /api/gig/mcp` merges `gig mcp ls --json` and `gig mcp status --json` (decoding exit-1 status envelopes that carry valid schema-1 results) and returns `{"installed":false}` when `gig` is absent; `POST /api/gig/mcp/install` and `POST /api/gig/mcp/remove` default `by` to `"hexokit"` and reject `"user"` as a tool name | Verified live against `gig v0.7.0` (`gig mcp status --json` exits 1 when stale/dangling while emitting valid schema-1 JSON) and matches H2/H3 `/api/gig/*` not-installed envelope convention. | S:90 R:90 A:95 D:90 |
| 7 | Certain | Mount the **MCP Servers** section inside `Settings → Agents` (`settings-agent-mcp.tsx`, `SETTINGS_PLACES.agentMcp = { tab: "agents", section: "mcp" }`) and register `"Settings: MCP servers"` in `agent-presets-settings.ts` | Bound by Plan Goal/Decisions, Constitution IV (single Settings surface), and Constitution V (command palette registration). | S:95 R:95 A:95 D:95 |
| 8 | Certain | Cover all changes with Go unit/API tests using extended fake `gig`, Vitest unit tests, Playwright E2E (desktop + mobile with `Proves:`/`Steps:` JSDoc intent comments), and `just demo` Before/After evidence for both CLI and web UI | Bound by Plan Rule 4 and Constitution § Test Intent Comments & § PR Evidence. | S:95 R:95 A:100 D:95 |

8 assumptions (7 certain, 1 confident, 0 tentative, 0 unresolved). Run /fab-clarify to review.
