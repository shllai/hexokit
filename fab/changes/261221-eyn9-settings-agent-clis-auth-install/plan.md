# Plan: Settings → Agents: Agent CLIs, Auth Readiness & One-Click Install/Upgrade

**Change**: 261221-eyn9-settings-agent-clis-auth-install
**Intake**: `intake.md`

## Requirements

### Backend: `gigfacts` & `gigsettings` CLI Metadata and Lifecycle Wrappers

#### R1: Extend `gigfacts.CLI`, `gigsettings.CLICan`, and Seed Cache Format
`gigfacts.CLI` MUST decode `verified`, `meta` (`display_name`, `homepage`, `icon`), `home` (`env`, `default`), `auth` (`check.files`, `check.env`, `check.argv`, `login`), `install` (`methods[]` with `manager`/`install`/`upgrade`, optional `acp_adapter` with `binary`/`methods`), and `can` (`run`, `effort`, `approval`, `resume`, `fork`, `export`, `import`, `acp`, `native`) from `gig clis --json --full`. `gigfacts` seed cache `cacheVersion` in `app/backend/internal/gigfacts/cache.go` MUST bump from `5` to `6` so older v5 cache files are rejected and re-read. `gigsettings.CLICan` in `app/backend/internal/gigsettings/types.go` SHOULD also include `approval` and `acp` so `GET /api/gig/presets` stays aligned with `gig clis --json`.

- **GIVEN** a `gig clis --json --full` envelope from `gig v0.7.0`
- **WHEN** `gigfacts.Parse` or `gigfacts.Read` decodes it
- **THEN** each `CLI` row populates `Verified`, `Meta`, `Home`, `Auth`, `Install` (including `ACPAdapter` when declared), and `Can.Approval`/`Can.ACP`
- **AND** reading a version-5 `gig-facts.json` seed cache returns `ErrCacheUnusable` while a version-6 cache round-trips all new fields without loss.

#### R2: Non-Secret `gigfacts.AuthStatus` Wrapper
`gigfacts.AuthStatus(ctx)` MUST invoke `gig auth status --json` via `gigsettings.ReadJSON` with a bounded `15s` timeout (`AuthStatusTimeout = gigsettings.RefreshTimeout`), returning `([]AuthStatusRow, []string, error)` (rows, deduped warnings, error). `AuthStatusValue` MUST be a named closed-set Go type (`ready`, `unauthenticated`, `not_installed`, `unknown`) with `ParseAuthStatus`. A `null` JSON result MUST be rejected as `*gigsettings.UnavailableError`. No tokens or secret values MAY be read, stored, or emitted.

- **GIVEN** `gig` is installed and returns a schema-1 `gig auth status --json` array
- **WHEN** `gigfacts.AuthStatus(ctx)` is called
- **THEN** it returns one `AuthStatusRow` per CLI with `CLI`, `Installed`, `Status`, `Method`, and `Login` argv plus any warnings
- **AND** when `gig` is missing on `PATH`, it returns `gigsettings.ErrNotInstalled`.

#### R3: Validated `gigfacts.CLIInstall` and `gigfacts.CLIUpgrade` Wrappers
`gigfacts.CLIInstall(ctx, cli, method, acp, dryRun)` and `gigfacts.CLIUpgrade(ctx, cli, method, acp, dryRun)` MUST validate `cli` (required) and `method` (when non-empty) via `validate.ValidateIdentifier` before any subprocess execution, returning `*gigsettings.ValidationError` on invalid input. They MUST execute `gig clis <install|upgrade> <cli> [--method <method>] [--acp] [--dry-run] --json` through `gigsettings.Exec` (explicit argv slice, never a shell string, never holding preset `writeMu` or daemon locks) with a `180s` timeout (`CLIInstallTimeout`) for live runs and `15s` (`CLIDryRunTimeout`) for dry-runs. `CLIAction` (`install`, `upgrade`) and `CLITarget` (`cli`, `acp`) MUST be named closed-set types with `Parse*` functions.

- **GIVEN** an invalid CLI name (e.g. `"codex; rm -rf"` or `"--flag"`) or invalid method name
- **WHEN** `CLIInstall` or `CLIUpgrade` is called
- **THEN** it returns `*gigsettings.ValidationError` without executing `gig`.

- **GIVEN** valid inputs and a `gig` exit 0 or non-zero exit with a schema-1 JSON envelope
- **WHEN** `CLIInstall` or `CLIUpgrade` runs
- **THEN** exit 0 decodes `CLIInstallResult` (`cli`, `target`, `binary`, `action`, `manager`, `argv`, `dry_run`, `exit_code`, `error`); exit 2 returns `*gigsettings.UsageError`; an error envelope (`env.Error != nil`) returns `*gigsettings.RefusedError`; a non-zero exit carrying a non-null `env.Result` returns the decoded `CLIInstallResult` (preserving `exit_code` and `error`) with `err == nil`; and missing `gig` returns `gigsettings.ErrNotInstalled`.

### Backend: `/api/gig/clis/*` HTTP Routes

#### R4: `GET /api/gig/clis/status` Endpoint
`GET /api/gig/clis/status` MUST return HTTP 200 `{"installed":false}` when `gig` is not installed (matching `GET /api/gig/presets`). When `gig` is installed, it MUST merge live `gigfacts.Read(ctx)` and `gigfacts.AuthStatus(ctx)` into `{"installed":true,"clis":[...],"warnings":[...]}` where each CLI row carries `name`, `display_name` (fallback `name`), `homepage`, `icon` (fallback `name`), `installed`, `verified`, `auth` (`status`, `method`, `login`), `install` (`methods`, optional `acp_adapter` with `binary`, `installed` via `exec.LookPath(binary) == nil`, `methods`), and `can`. If `gig auth status` omits a CLI present in `gigfacts.Read`, the handler MUST synthesize `{status: "not_installed"}` when `!cli.Installed` or `{status: "unknown", login: cli.Auth.Login}` otherwise.

- **GIVEN** `gig` is not on `PATH`
- **WHEN** a client requests `GET /api/gig/clis/status`
- **THEN** the server responds HTTP 200 with `{"installed":false}`.

- **GIVEN** `gig` is installed with CLIs and auth statuses
- **WHEN** a client requests `GET /api/gig/clis/status`
- **THEN** the server responds HTTP 200 with merged metadata, non-secret auth status/login hints, install methods, `acp_adapter.installed` probe, and capabilities.

#### R5: `POST /api/gig/clis/install` and `POST /api/gig/clis/upgrade` Endpoints + Facts Refresh
`POST /api/gig/clis/install` and `POST /api/gig/clis/upgrade` (Constitution IX: `POST` only) MUST accept `{"cli":"...","method":"...","acp":false,"dry_run":false}`, map errors via `s.writeGigError` (400 for bad JSON, validation error, or gig refusal; 500 for usage error; 502 for unavailable/timeout; 503 when `gig` is absent), and respond HTTP 200 with `CLIInstallResult` (including `warnings` when present). When `!dry_run` and the operation succeeded (`res.Error == ""` and `(res.ExitCode == nil || *res.ExitCode == 0)`), the handler MUST invoke `s.gigFactsRefresh(r.Context())` when wired (best-effort, logging warnings on refresh error) so newly installed CLIs appear across the daemon immediately without restart.

- **GIVEN** a valid live `POST /api/gig/clis/install` that succeeds (`exit_code` 0 or omitted, `error` empty)
- **WHEN** the handler completes
- **THEN** it calls `s.gigFactsRefresh` once and returns HTTP 200 with the `CLIInstallResult`.

- **GIVEN** a `dry_run: true` request OR a live run whose package manager returns a non-zero `exit_code` / non-empty `error`
- **WHEN** the handler completes
- **THEN** it returns HTTP 200 with the structured `CLIInstallResult` and does NOT call `s.gigFactsRefresh`.

### Frontend: API Client, Settings → Agents UI & Command Palette

#### R6: Frontend API Client for `/api/gig/clis/*`
`app/frontend/src/api/client.ts` MUST define typed contracts (`GigAuthStatusValue`, `GigCliAuthStatus`, `GigCliInstallMethod`, `GigCliAcpAdapter`, `GigCliStatusRow`, `GigClisStatusDocument`, `GigCliActionRequest`, `GigCliActionResult`), extend `GigCli["can"]` with optional `approval` and `acp`, and export `getGigClisStatus()`, `installGigCli(req)`, and `upgradeGigCli(req)` calling `/api/gig/clis/status`, `/api/gig/clis/install`, and `/api/gig/clis/upgrade`.

- **GIVEN** the backend `/api/gig/clis/*` endpoints
- **WHEN** `getGigClisStatus`, `installGigCli`, or `upgradeGigCli` is called
- **THEN** it issues the matching `GET` or `POST` request with JSON body and resolves to the typed response or rejects via `throwOnError` on non-2xx.

#### R7: Settings → Agents `Agent CLIs` Section
`SettingsAgentsPanel` MUST render an **Agent CLIs** section (`app/frontend/src/components/settings-agent-clis.tsx`, `SettingsSection` with `title="Agent CLIs"`, `testId="agent-clis-section"`, `anchor={SETTINGS_PLACES.agentClis}`) inside `GigSections` (below `PresetsSection`, above `DispatchSection`, omitted when `gig` is not installed). Each CLI row (`data-testid="agent-cli-row-${cli.name}"`) MUST render:
1. CLI glyph via `CliGlyph` + `resolveCliIcon(cli.icon || cli.name)`, display name (`display_name || name`), monospace CLI slug, optional verified version (`v${verified}`), and external homepage link ONLY when `homepage` uses `http://` or `https://` (`target="_blank" rel="noopener noreferrer"`).
2. Installed badge (`Installed` / `Not installed`) and auth readiness pill (`data-testid="agent-cli-auth-${cli.name}"`: green `Ready` with non-secret `method` tooltip, amber `Sign in` for `unauthenticated`, muted `Not installed` / `Unknown`).
3. Copyable login command chip + `Copy` button (using `copyToClipboard` with transient `Copied` state) when `auth.status` is `unauthenticated` or `unknown` and `auth.login` is non-empty.
4. When `install.methods` is non-empty: an optional method selector (`Auto` + each declared `manager`) when `methods.length > 1`, an `Install` (when `!installed`) or `Upgrade` (when `installed`) button, and when `install.acp_adapter` has methods, an `Install ACP` or `Upgrade ACP` button based on `acp_adapter.installed`.
5. Per-CLI in-flight disabled state (`Installing…` / `Upgrading…`) without locking other rows, inline success/error feedback per row, a header `Refresh` button, and automatic re-fetch of `/api/gig/clis/status` plus `getGigPresets()` on live success. Layout MUST fit both desktop (1280×800) and mobile (375×812) viewports without horizontal overflow.

- **GIVEN** Settings → Agents is opened on a host with `gig` installed
- **WHEN** `GET /api/gig/clis/status` resolves with installed/ready, installed/unauthenticated, and uninstalled CLIs
- **THEN** each CLI displays its display name, icon, safe homepage link, installed badge, auth pill, copyable login command when unauthenticated, and matching Install/Upgrade (+ ACP) controls.

- **GIVEN** a user clicks `Install`, `Upgrade`, `Install ACP`, or `Upgrade ACP` on a CLI row
- **WHEN** the `POST /api/gig/clis/{install,upgrade}` request is in flight and completes
- **THEN** that row's controls disable while in flight, show inline confirmation or error upon completion, and re-fetch CLIs status + presets on live success.

#### R8: Settings Deep-Link Anchor & Command Palette Registration
`SETTINGS_PLACES` in `app/frontend/src/lib/settings-address.ts` MUST define `agentClis: { tab: "agents", section: "clis" }`. `buildPresetSettingsActions` in `app/frontend/src/lib/palette/agent-presets-settings.ts` MUST register `{ id: "settings-agent-clis", label: "Settings: Agent CLIs", onSelect: () => open(SETTINGS_PLACES.agentClis) }` (Constitution V).

- **GIVEN** `gig` is available and the user opens the command palette (`Cmd+K`)
- **WHEN** the user selects `Settings: Agent CLIs`
- **THEN** the Settings overlay opens to `?settings=agents/clis` and scrolls/anchors to the Agent CLIs section.

### Verification & Fixtures

#### R9: Fake `gig` Fixtures, Tests, Playwright E2E & Demo Recording
- `app/backend/internal/testutil/gig.go` and `app/backend/internal/gigfacts/testdata/gig` MUST support `auth status --json` and `clis install|upgrade ... --json` without touching real user configs or package managers.
- Backend Go tests (`clis_test.go`, `gig_clis_test.go`) and frontend Vitest tests (`client.test.ts`, `settings-agent-clis.test.tsx`, `settings-agents-panel.test.tsx`, `agent-presets-settings.test.ts`, `settings-address.test.ts`) MUST cover all happy paths, validation errors, refusals, non-zero package-manager exits, missing `gig`, and UI interactions.
- `app/frontend/tests/e2e/_gig-stub.ts` MUST stub `/api/gig/clis/{status,install,upgrade}` statefully; `app/frontend/tests/e2e/settings-agent-clis.spec.ts` MUST test desktop and mobile viewports with required JSDoc `Proves:` and `Steps:` intent comments (Constitution § Test Intent Comments); `app/frontend/tests/demo/settings-agent-clis.demo.ts` MUST exist and be verified via `just demo`.

- **GIVEN** `just lint`, `just test-backend`, `just test-frontend`, and `just test-e2e "settings-agent-clis"` / `just test-e2e "settings-agents"`
- **WHEN** the verification suite runs on the isolated rig
- **THEN** all linters, unit tests, and desktop/mobile Playwright E2E tests pass with zero regressions.

### Non-Goals
- No new top-level web routes or second settings surface (Constitution IV).
- No HTTP `PUT`, `PATCH`, or `DELETE` endpoints (Constitution IX).
- No exposing secrets or auth tokens in API responses, UI, or logs (Constitution I).
- No edits to `gig`, `fab-kit`, quota display (H3), approval picker / MCP (H4), or streaming wrapper (H5).

### Design Decisions

#### ACP Adapter Installed Probe via `exec.LookPath`
**Decision**: Populate `install.acp_adapter.installed` in `GET /api/gig/clis/status` via `exec.LookPath(adapter.Binary) == nil` when `adapter.Binary != ""`.
**Why**: `gig clis --json --full` publishes `install.acp_adapter.binary` and `methods` without an `installed` boolean; probing `LookPath` on `gig`'s declared binary lets the UI accurately choose between `Install ACP` and `Upgrade ACP` with zero hardcoded per-CLI tables.
**Rejected**: Always showing `Install ACP` (misleading once installed) or hardcoding adapter binary names in HexoKit (violates Constitution III).
*Introduced by*: 261221-eyn9-settings-agent-clis-auth-install

#### Structured HTTP 200 Result on Live Package-Manager Failure
**Decision**: Return HTTP 200 with the decoded `CLIInstallResult` (`manager`, `argv`, `exit_code`, `error`) when `gig clis install|upgrade` exits non-zero after running a package manager, while returning HTTP 400 (`*gigsettings.ValidationError` / `*gigsettings.RefusedError`) for invalid inputs or gig refusals (unknown CLI, bad method, no ACP adapter).
**Why**: Preserves structured command diagnostics (`manager`, `argv`, `exit_code`, `error`) for inline row feedback in the UI without losing them inside `throwOnError`, while keeping validation/refusal errors on standard 4xx codes.
**Rejected**: Collapsing package-manager exits into a plain 502 error string (discards `manager`, `argv`, and `exit_code`).
*Introduced by*: 261221-eyn9-settings-agent-clis-auth-install

## Tasks

### Phase 1: Setup & Data Contracts

- [x] T001 Extend `gigfacts.CLI` and `gigfacts.Can` with `Verified`, `Meta`, `Home`, `Auth`, `Install` (`Methods`, `ACPAdapter`), `Can.Approval`, `Can.ACP` in `app/backend/internal/gigfacts/gigfacts.go`; bump `cacheVersion` `5 → 6` in `app/backend/internal/gigfacts/cache.go`; add `Approval` and `ACP` to `gigsettings.CLICan` in `app/backend/internal/gigsettings/types.go` <!-- R1 -->
- [x] T002 [P] Extend fake `gig` test helpers in `app/backend/internal/testutil/gig.go` and fixture script `app/backend/internal/gigfacts/testdata/gig` to handle `auth status --json` and `clis install|upgrade ... --json` <!-- R9 -->

### Phase 2: Core Backend Implementation

- [x] T003 Create `app/backend/internal/gigfacts/clis.go` with closed-set types (`AuthStatusValue`, `CLIAction`, `CLITarget` + `Parse*` functions), `AuthStatus(ctx)`, `CLIInstall(ctx, cli, method, acp, dryRun)`, and `CLIUpgrade(ctx, cli, method, acp, dryRun)` with `validate.ValidateIdentifier` checks and bounded timeouts (`15s` / `180s`) <!-- R2, R3 -->
- [x] T004 Create `app/backend/api/gig_clis.go` and register `GET /api/gig/clis/status`, `POST /api/gig/clis/install`, and `POST /api/gig/clis/upgrade` in `app/backend/api/router.go`, including `exec.LookPath` for `acp_adapter.installed` and post-success `s.gigFactsRefresh` <!-- R4, R5 -->
- [x] T005 Add Go unit tests in `app/backend/internal/gigfacts/clis_test.go` and `app/backend/api/gig_clis_test.go` covering metadata decode, cache v5→v6 bump, auth status, install/upgrade validation/dry-run/refusal/live-success/live-failure, missing gig, and `gigFactsRefresh` invocation rules <!-- R1, R2, R3, R4, R5, R9 -->

### Phase 3: Core Frontend Implementation

- [x] T006 Add `/api/gig/clis/*` types and `getGigClisStatus`, `installGigCli`, `upgradeGigCli` to `app/frontend/src/api/client.ts` (plus `GigCli["can"]` `approval`/`acp` fields) and add unit tests in `app/frontend/src/api/client.test.ts` <!-- R6, R9 -->
- [x] T007 [P] Add `agentClis: { tab: "agents", section: "clis" }` to `app/frontend/src/lib/settings-address.ts` and register `Settings: Agent CLIs` in `app/frontend/src/lib/palette/agent-presets-settings.ts`, updating `settings-address.test.ts` and `agent-presets-settings.test.ts` <!-- R8, R9 -->
- [x] T008 Create `app/frontend/src/components/settings-agent-clis.tsx` (`AgentClisSection` with CLI icon, display name, safe homepage link, installed badge, auth status pill, copyable login hint, method selector, Install/Upgrade + ACP buttons, per-row in-flight state, inline feedback, and Refresh button) and mount it inside `GigSections` in `app/frontend/src/components/settings-agents-panel.tsx` (refreshing presets on live install/upgrade success) <!-- R7 -->
- [x] T009 Add frontend unit tests in `app/frontend/src/components/settings-agent-clis.test.tsx` and update `app/frontend/src/components/settings-agents-panel.test.tsx` (plus any other Settings tests mounting `SettingsAgentsPanel`) for the new `getGigClisStatus` / `installGigCli` / `upgradeGigCli` calls <!-- R7, R9 -->

### Phase 4: E2E, Demo & Verification

- [x] T010 Extend `app/frontend/tests/e2e/_gig-stub.ts` with stateful `/api/gig/clis/{status,install,upgrade}` routes and create `app/frontend/tests/e2e/settings-agent-clis.spec.ts` covering desktop + mobile viewports with required JSDoc `Proves:` and `Steps:` intent comments <!-- R7, R8, R9 -->
- [x] T011 Create `app/frontend/tests/demo/settings-agent-clis.demo.ts` exercising the Agent CLIs section (auth readiness, copy login hint, install/upgrade + ACP actions) on desktop and mobile viewports <!-- R9 -->
- [x] T012 Run verification gates (`just lint`, `just test-backend`, `just test-frontend`, `just test-e2e "settings-agent-clis"`, `just test-e2e "settings-agents"`, and `just build`) and fix any issues <!-- R9 -->

## Execution Order

- T001 blocks T003, T004, T005.
- T003 blocks T004, T005.
- T006 and T007 block T008, T009.
- T008 blocks T010, T011.
- T012 runs after all implementation and test tasks complete.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `gigfacts.CLI` decodes `verified`, `meta`, `home`, `auth`, `install` (including `acp_adapter`), and `can.approval`/`can.acp`; `cacheVersion` is `6` and rejects v5 cache files; `gigsettings.CLICan` includes `approval` and `acp`.
- [x] A-002 R2: `gigfacts.AuthStatus` runs `gig auth status --json` with bounded timeout (`15s`), uses named `AuthStatusValue` type with `ParseAuthStatus`, rejects null result, and exposes no secrets.
- [x] A-003 R3: `gigfacts.CLIInstall` and `gigfacts.CLIUpgrade` validate `cli` and optional `method` via `validate.ValidateIdentifier`, use named `CLIAction`/`CLITarget` types with `Parse*`, run via `gigsettings.Exec` with `180s` live / `15s` dry-run timeout, and never hold preset `writeMu` or daemon locks.
- [x] A-004 R4: `GET /api/gig/clis/status` returns `{"installed":false}` when `gig` is absent, and otherwise returns merged CLI metadata, auth status/login hints, install methods, `acp_adapter.installed` probe, and capabilities.
- [x] A-005 R5: `POST /api/gig/clis/install` and `POST /api/gig/clis/upgrade` accept `{cli, method?, acp?, dry_run?}`, return structured `CLIInstallResult`, and trigger `s.gigFactsRefresh` on live success only.
- [x] A-006 R6: `app/frontend/src/api/client.ts` exports typed `getGigClisStatus`, `installGigCli`, and `upgradeGigCli` matching backend contracts.
- [x] A-007 R7: `AgentClisSection` renders inside Settings → Agents with CLI icon, display name, safe homepage link, installed badge, auth pill, copyable login command when unauthenticated, method selector, Install/Upgrade + ACP buttons, per-row in-flight state, inline feedback, and post-success refresh on desktop and mobile viewports.
- [x] A-008 R8: `SETTINGS_PLACES.agentClis` (`agents/clis`) and command palette entry `Settings: Agent CLIs` (`settings-agent-clis`) navigate directly to the Agent CLIs section.

### Behavioral Correctness

- [x] A-009 R4: When `gig auth status` omits a CLI present in `gigfacts.Read`, `GET /api/gig/clis/status` synthesizes `not_installed` for uninstalled CLIs and `unknown` with `cli.Auth.Login` for installed CLIs.
- [x] A-010 R5: Live `POST /api/gig/clis/{install,upgrade}` refreshes daemon `gigfacts` without restart; `dry_run: true` and non-zero package-manager exit do not trigger refresh.
- [x] A-011 R7: When `gig` is not installed on the host, Settings → Agents does not render `AgentClisSection` or issue failing actions, preserving the existing `gig-not-installed` guidance.

### Scenario Coverage

- [x] A-012 R9: Go unit tests in `gigfacts/clis_test.go` and `api/gig_clis_test.go` pass under `just test-backend`.
- [x] A-013 R9: Frontend unit tests in `client.test.ts`, `settings-agent-clis.test.tsx`, `settings-agents-panel.test.tsx`, `agent-presets-settings.test.ts`, and `settings-address.test.ts` pass under `just test-frontend`.
- [x] A-014 R9: Playwright E2E specs `settings-agent-clis.spec.ts` and `settings-agents.spec.ts` pass on both desktop and mobile viewports, with file-header and per-`test()` JSDoc `Proves:`/`Steps:` intent comments.
- [x] A-015 R9: Demo spec `app/frontend/tests/demo/settings-agent-clis.demo.ts` exists and exercises the new section cleanly on desktop and mobile.

### Edge Cases & Error Handling

- [x] A-016 R3: Invalid `cli` or `method` identifiers return HTTP 400 before any subprocess runs; gig operational refusals (unknown CLI, unsupported method, no ACP adapter) return HTTP 400 with gig's message; missing `gig` returns HTTP 503.
- [x] A-017 R3: A live package-manager non-zero exit carrying a schema-1 `result` envelope surfaces `exit_code` and `error` inline in the UI row without crashing or leaving buttons stuck disabled.
- [x] A-018 R7: External homepage links with non-`http:`/`https:` schemes (e.g. `javascript:`) are not rendered as clickable links.

### Code Quality

- [x] A-019 Pattern consistency: Go backend uses named closed-set types with `Parse*` functions, exhaustive switches (no raw casts), and `just lint` passes cleanly; frontend uses type narrowing without unnecessary `as` casts and `tsc --noEmit` passes.
- [x] A-020 No unnecessary duplication: Reuses `gigsettings.Exec`/`ReadJSON`, `s.writeGigError`, `decodeGigBody`, `validate.ValidateIdentifier`, `SettingsSection`, `CliGlyph`/`resolveCliIcon`, `copyToClipboard`, and `_gig-stub.ts`.
- [x] A-021 Constitution compliance: Zero new routes or second settings surface (IV), `GET`/`POST` only (IX), command palette parity (V), zero hardcoded per-CLI tables (III), and no comment narration.

### Security

- [x] A-022 R2, R3: All subprocesses execute via `exec.CommandContext` with explicit argv slices and bounded timeouts; all user inputs (`cli`, `method`) are validated before exec; zero auth tokens or secrets appear in responses, logs, or UI.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- should-fix — `app/backend/internal/gigfacts/clis.go:254-276` — `reuse-existing-utility`: `dedupeWarnings` duplicates the `warning:` stderr parsing and deduplication already in `app/backend/internal/gigsettings/client.go:179-190,292-302`; export a shared warning-merge helper from `gigsettings`.
- should-fix — `app/frontend/src/components/settings-agent-clis.tsx:90-399` — `AgentClisSection` is ~310 lines with an inline ~175-line `.map` render body; extract a focused `CliStatusRow` subcomponent per `fab/project/code-quality.md` (>50-line function guidance).
- should-fix — `app/backend/internal/testutil/gig.go:1183-1186` — `writeCLIActionArm` and `fixtureAuthStatus` were inserted between `fixtureEventsStatus`'s doc comment and its declaration, detaching the comment from `fixtureEventsStatus`.
- should-fix — `app/frontend/tests/e2e/_gig-stub.ts:153-160` — `DEFAULT_CLI_STATUSES` was inserted between `stubGig`'s JSDoc comment and `export async function stubGig`, detaching the JSDoc from `stubGig`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Bump `gigfacts` seed cache `cacheVersion` from 5 to 6 | Matches v2–v5 bumps in `cache.go` whenever `gigfacts.CLI` gains new decoded fields so stale caches are refused and re-read. | S:90 R:95 A:100 D:100 |
| 2 | Confident | Derive `install.acp_adapter.installed` via `exec.LookPath(adapter.Binary)` in `GET /api/gig/clis/status` | `gig clis --full --json` publishes `acp_adapter.binary` without an `installed` boolean; probing `LookPath` uses gig's declared binary name with zero hardcoded CLI tables. | S:70 R:85 A:80 D:70 |
| 3 | Confident | Return HTTP 200 with structured `CLIInstallResult` on live package-manager non-zero exit while returning HTTP 400 on validation/gig refusals | Keeps `manager`, `argv`, `exit_code`, and `error` intact for inline row diagnostics while preserving 400 for invalid inputs and refusals. | S:70 R:80 A:80 D:70 |
| 4 | Confident | Mount `AgentClisSection` below `PresetsSection` inside `GigSections` with independent fetch and post-success refresh of both CLIs status and presets | Preserves existing preset-first tab ordering, degrades with `gig` absence, avoids blocking the tab on auth probes, and refreshes preset CLI lists after installing a CLI. | S:75 R:85 A:80 D:70 |
| 5 | Certain | Guard homepage URLs to `http://`/`https://` and reuse `CliGlyph`/`resolveCliIcon` + `copyToClipboard` | Blocks unsafe URL schemes from user-defined CLIs and follows existing frontend component and clipboard conventions. | S:80 R:95 A:95 D:90 |

5 assumptions (2 certain, 3 confident, 0 tentative).
