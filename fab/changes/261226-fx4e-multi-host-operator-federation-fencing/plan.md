# Plan: Multi-host Operator Federation and Linear Single-Owner Fencing

**Change**: 261226-fx4e-multi-host-operator-federation-fencing
**Intake**: `intake.md`

## Requirements

### Plan Machine: Linear `## Policy` `owner_host`

#### R1: `owner_host` policy parsing, writing, and validation
`internal/linear` SHALL support an optional `owner_host` key in `ProjectPolicy` (`OwnerHost string \`json:"owner_host,omitempty"\``) and `PolicyPatch` (`OwnerHost *string \`json:"owner_host,omitempty"\``). `ParseProjectPolicy` SHALL parse `owner_host` under `## Policy` (or legacy `## Defaults`). `PolicyPatch.Validate` SHALL accept `OwnerHost` as a valid patch field, allow `""` to clear it, and reject values containing whitespace (`' '`, `'\t'`), newlines (`'\r'`, `'\n'`), or backticks (``'`'``). `UpdateProjectPolicy` SHALL upsert `- **owner_host:** \`<value>\`` when non-empty and remove the bullet when `""`, preserving all other bullets and sections verbatim.

- **GIVEN** a Linear `Project.content` containing `## Policy` with `- **owner_host:** \`mac-mini\``
- **WHEN** `ParseProjectPolicy` runs
- **THEN** `Policy.OwnerHost` equals `"mac-mini"`
- **AND** `UpdateProjectPolicy` with `OwnerHost: ptr("aws-01")` replaces the bullet in place while preserving `authority`, `merge_mode`, `review_cap`, `default_repo`, and other sections
- **AND** `UpdateProjectPolicy` with `OwnerHost: ptr("")` removes the `owner_host` bullet cleanly

### Plan Machine: Ownership Binding, Transfer, and Clearing

#### R2: `xk plan bind`, `--takeover`, `unbind`, `policy`, `show`, and `POST /api/plans/{id}/bind`
`xk plan bind <project-id-or-url> [--takeover] [-L <ws>] [--json]` SHALL resolve this host's canonical normalized short host name (`resolveLocalHostIdentity` / `hosts.DeriveName`) and stamp `owner_host` into Linear `## Policy` (daemon-first via `POST /api/plans/{slug}/policy`, falling back to direct Linear write on `errNoPlanDaemon`) before binding `@rk_srv_plan_project`. When Linear auth is configured and the plan's `owner_host` names a *different* host, `xk plan bind` MUST refuse with exit `1` without modifying Linear or tmux unless `--takeover` is supplied, in which case it transfers `owner_host` to self and reports `previous_owner` and `takeover: true`. `POST /api/plans/{id}/bind` SHALL accept optional `takeover: bool`, enforce the same check under the `"content:" + slug` per-project lock (returning `409 Conflict` when owned by another host without `takeover: true`), stamp `owner_host`, invalidate the host cache, and return `owner_host` (and `previous_owner` when transferred). `xk plan unbind [-L <ws>] [--json]` SHALL read the currently bound slug before clearing `@rk_srv_plan_project` and, when no other live local workspace remains bound to that slug and Linear's `owner_host` matches self, clear `owner_host` from `## Policy` without ever clobbering another host's ownership. `xk plan policy` SHALL display `owner_host` and accept `--owner-host <name>` (`""` clears), and `xk plan show` SHALL include `owner_host` on its `Policy:` line when set.

- **GIVEN** a Linear project with `owner_host: aws-01` and a caller running on `mac-mini`
- **WHEN** `xk plan bind <slug>` runs without `--takeover`
- **THEN** it exits `1` naming `aws-01` and `--takeover`, leaving Linear `## Policy` and `@rk_srv_plan_project` untouched
- **AND WHEN** `xk plan bind <slug> --takeover` runs
- **THEN** Linear `## Policy` is updated to `owner_host: mac-mini`, `@rk_srv_plan_project` is set, and the receipt reports `owner_host: "mac-mini"`, `previous_owner: "aws-01"`, and `takeover: true`
- **AND WHEN** `xk plan unbind` runs on the sole local workspace bound to that plan
- **THEN** `@rk_srv_plan_project` is cleared and `owner_host` is removed from Linear `## Policy`

### Plan Machine: Single-Owner Tick Fencing

#### R3: `xk plan tick` skips foreign-owned plans while reads and Clear Queue remain unfenced
`planmachine.Env` SHALL accept `SelfHost string` and `IsSelfHost func(ownerHost string) bool`, and `planmachine.TickResult` SHALL include `OwnerHost string`, `Skipped bool`, and `SkipReason string`. Immediately after fetching the Linear `PlanGraph` in `Tick`, if `g.Project.Policy.OwnerHost` is non-empty and does not match this host (when host identity is provided on `Env`), `Tick` MUST skip all Linear mutations, Autopilot calls, PR probes, and notifications, populate read-only `Frontier` / `HITLQuiescent` / `PlanComplete`, set `OwnerHost`, `Skipped: true`, `Changed: false`, and `SkipReason` naming the owner host, this host, and `xk plan bind <slug> --takeover`, and return `res, nil` (exit `0`). Unowned legacy plans (`owner_host == ""`) SHALL continue ticking normally. `defaultPlanMachineEnv` SHALL wire `SelfHost` and `IsSelfHost` from `resolveLocalHostIdentity`. `renderPlanTick` SHALL print the skip diagnostic and `runBoundWorkspacePlanTick` SHALL log the skip at INFO level. Read/view/Clear Queue operations (`xk plan show`, `frontier`, `inbox`, `clear`, `answer`, `reject`, `policy`, `GET /api/plans*`, `POST .../answer|reject|state|policy`) SHALL remain unfenced from any host.

- **GIVEN** a Linear project with `owner_host: aws-01` bound to a workspace on `mac-mini`
- **WHEN** `xk plan tick` runs on `mac-mini`
- **THEN** it exits `0` with `skipped: true`, `changed: false`, `owner_host: "aws-01"`, and a diagnostic naming `aws-01` and `xk plan bind <slug> --takeover`, performing zero Linear writes or Autopilot dispatches
- **AND** `xk plan show`, `xk plan inbox`, and `xk plan answer` continue to work on `mac-mini`

### Operator Federation: Peer Sweep & 1-Hop Guard

#### R4: `xk operator fleet [--timeout] [--json]` peer sweep over `hosts.yaml` + `/mcp`
`internal/mcpclient.Client` SHALL expose `Timeout time.Duration` (defaulting to `CallTimeout` when `<= 0`) so callers can bound per-peer MCP calls and receive structured `*mcpclient.TimeoutError` / `*mcpclient.UnreachableError` results. `cmd/xk` SHALL register `xk operator fleet [--timeout <duration>] [--json]` (default `--timeout 5s`, valid range `100ms..45s`) using a closed-set `fleetHostStatus` enum (`ok`, `timeout`, `unreachable`, `error`) with `parseFleetHostStatus`. `xk operator fleet` MUST NOT be registered in `internal/mcp/policy.go`'s `Table` and MUST refuse invocation with exit `2` when `startedAsMCPToolChild || mcp.IsToolChild(ctx)` is true. On normal invocation it SHALL sweep `self` (direct local tmux inventory + best-effort local `GET /api/plans`) and all non-self `hosts.yaml` peers concurrently (bounded concurrency, deterministic order: `self` first, then peers sorted by name) over `/mcp` (`inventory` tool) and best-effort `GET <peerOrigin>/api/plans` under the per-peer timeout. It SHALL return canonical HTTPS tab URLs for waiting tabs, per-host and aggregate `Needs You` counts (`waiting_agents`, `plan_needs_you`, and combined `needs_you`), and graceful partial results (`partial: true`, exit `0`) for sleeping/unreachable/timed-out peers.

- **GIVEN** a `hosts.yaml` with one reachable peer and one sleeping/unreachable peer
- **WHEN** `xk operator fleet --json --timeout 2s` runs on the local host
- **THEN** it exits `0` with `partial: true`, `hosts` containing `self` (`status: "ok"`), the reachable peer (`status: "ok"`, canonical HTTPS `waiting_tabs[].url`, `plans[].needs_you`, `needs_you`), and the sleeping peer (`status: "unreachable"` or `"timeout"`, non-empty `error`)
- **AND GIVEN** `RK_MCP_TOOL_CHILD=1` (or `mcp.IsToolChild(ctx) == true`)
- **WHEN** `xk operator fleet` runs
- **THEN** it exits `2` before reading `hosts.yaml` or dialing any peer

### Skill Documentation & CLI Evidence

#### R5: Multi-host federation playbook in `xk skill operator`, `xk skill plan`, and CLI demo
`docs/site/skill/operator.md` SHALL add a `## Multi-host federation` section documenting on-demand fleet triage via `xk operator fleet --json` (no WAN polling, graceful partial results for sleeping hosts, citing canonical HTTPS tab URLs and `Needs You` counts), single-owner Linear plan placement (`owner_host`, `xk plan bind`, `unbind`, `--takeover`), and strict 1-hop delegation rules (`--host` / canonical tab URLs and `RK_MCP_TOOL_CHILD=1` exit-2 refusal on transitive hops). `docs/site/skill/plan.md` SHALL document `owner_host` and `xk plan bind --takeover` / `unbind` within its 250-line budget. Both files SHALL be synced byte-identical to `app/backend/cmd/xk/skill/` via `scripts/sync-skill.sh`, pinned by `TestSkillTopicsMatchCanonical`, `TestSkillTopicsWithinLineBudget`, `TestSkillTopicCommandsResolve`, and a new `TestOperatorMultiHostFederationRules` in `app/backend/cmd/xk/skill_test.go`. A CLI demo command list SHALL be added at `app/backend/tests/demo/multi-host-operator-federation.demo` for Before/After PR evidence.

- **GIVEN** the synced `docs/site/skill/operator.md` and `docs/site/skill/plan.md`
- **WHEN** `just test-backend` runs `TestSkill*`
- **THEN** byte-identity, line-budget, fenced-command resolution, and multi-host federation rule assertions all pass

### Design Decisions

#### Normalize `owner_host` to canonical short host names with multi-alias self matching
**Decision**: Stamp `owner_host` using the host's canonical normalized short name (`hosts.DeriveName` / `resolveLocalHostIdentity`, e.g. `mac-mini`) and check ownership against all `selfNames` aliases plus `hosts.IsSelf` for URL values.
**Why**: Works identically on Tailscale and local-only machines, matches `hosts.yaml` peer names, stays concise inside Linear `## Policy` Markdown, and tolerates hand-edited FQDNs or URLs.
**Rejected**: Requiring a `*.ts.net` canonical URL in `owner_host` (breaks local-only hosts and is noisy in Linear Markdown).
*Introduced by*: 261226-fx4e-multi-host-operator-federation-fencing

#### Keep `xk operator fleet` out of `mcp.Table` and fail closed under `RK_MCP_TOOL_CHILD=1`
**Decision**: Do not register `operator fleet` as an MCP tool, and explicitly refuse execution with exit `2` when `startedAsMCPToolChild || mcp.IsToolChild(ctx)`.
**Why**: Enforces the 1-hop delegation invariant structurally — a peer invoked over `/mcp` can never fan out a second hop to other peers.
**Rejected**: Exposing `fleet` as an MCP tool (invites transitive A→B→C loops and timeout amplification).
*Introduced by*: 261226-fx4e-multi-host-operator-federation-fencing

#### Reuse `/mcp` `inventory` + best-effort `GET /api/plans` for `xk operator fleet`
**Decision**: Query each peer's existing `/mcp` `inventory` tool for live workspaces, agent states, and canonical HTTPS tab URLs, paired with a best-effort `GET <peerOrigin>/api/plans` for Linear plan `Needs You` counts within the same per-peer timeout.
**Why**: Zero new MCP tools or daemon endpoints required; peers without Linear auth still return healthy `status: "ok"` inventory without failing the sweep.
**Rejected**: Adding a dedicated `/api/fleet` or new MCP tool (increases surface area and breaks sweeping older peers).
*Introduced by*: 261226-fx4e-multi-host-operator-federation-fencing

## Tasks

### Phase 1: Linear Policy Schema

- [x] T001 Extend `ProjectPolicy`, `PolicyPatch`, `ParseProjectPolicy`, `UpdateProjectPolicy`, and `PolicyPatch.Validate` with `owner_host` support and unit tests in `app/backend/internal/linear/types.go`, `app/backend/internal/linear/parse.go`, and `app/backend/internal/linear/parse_test.go` <!-- R1 -->

### Phase 2: Fencing, Bind/Unbind/Takeover, and Fleet Sweep

- [x] T002 Implement `owner_host` single-owner fencing in `app/backend/internal/planmachine/types.go` and `app/backend/internal/planmachine/tick.go` (plus `tick_test.go`), and wire `SelfHost`/`IsSelfHost`, skip diagnostics, and daemon INFO logging in `app/backend/cmd/xk/plan_tick.go` (`plan_tick_test.go`) <!-- R3 -->
- [x] T003 Implement `owner_host` stamping, `--takeover` refusal/transfer, safe `unbind` clearing, `policy --owner-host`, and `show` policy rendering in `app/backend/cmd/xk/plan.go`, `app/backend/cmd/xk/plan_policy.go`, and `app/backend/api/plans.go` (`POST /api/plans/{id}/bind` with `takeover` and `409 Conflict` under `"content:" + slug` lock), with tests in `plan_test.go`, `plan_policy_test.go`, and `api/plans_test.go` <!-- R2 -->
- [x] T004 [P] Export `Timeout` on `mcpclient.Client` (`app/backend/internal/mcpclient/client.go`, `client_test.go`) and implement `xk operator fleet [--timeout] [--json]` in `app/backend/cmd/xk/operator.go`, `app/backend/cmd/xk/operator_fleet.go`, and `app/backend/cmd/xk/operator_fleet_test.go` (concurrent `hosts.yaml` `/mcp` `inventory` + best-effort `/api/plans`, closed-set `fleetHostStatus`, canonical HTTPS tab URLs, `Needs You` counts, partial-result exit `0`, and `RK_MCP_TOOL_CHILD=1` exit `2` refusal) <!-- R4 -->

### Phase 3: Skill Documentation & CLI Demo

- [x] T005 Document multi-host placement, fleet triage, `owner_host` / `--takeover`, and 1-hop `RK_MCP_TOOL_CHILD=1` rules in `docs/site/skill/operator.md` and `docs/site/skill/plan.md`, sync via `scripts/sync-skill.sh`, add `TestOperatorMultiHostFederationRules` in `app/backend/cmd/xk/skill_test.go`, and add CLI demo `app/backend/tests/demo/multi-host-operator-federation.demo` <!-- R5 -->

## Execution Order

- T001 blocks T002 and T003 (both depend on `linear.ProjectPolicy.OwnerHost` and `linear.PolicyPatch.OwnerHost`)
- T004 is independent of T001–T003 and can execute in parallel
- T005 runs after T002–T004 so `TestSkillTopicCommandsResolve` resolves every new command and flag (`xk plan bind --takeover`, `xk plan policy --owner-host`, `xk operator fleet --json`)

## Acceptance

### Functional Completeness

- [x] A-001 R1: `linear.ParseProjectPolicy` parses `owner_host` from `## Policy` / `## Defaults`, `PolicyPatch.Validate` accepts `owner_host` (including `""` to clear) and rejects whitespace/newlines/backticks, and `UpdateProjectPolicy` upserts or removes `- **owner_host:** \`<value>\`` without disturbing other bullets or sections
- [x] A-002 R2: `xk plan bind` stamps `owner_host` to self, refuses foreign-owned plans with exit `1` without `--takeover`, transfers ownership with `--takeover`, and `POST /api/plans/{id}/bind` enforces the same check under `"content:" + slug` returning `409 Conflict` when owned by another host without `takeover: true`
- [x] A-003 R2: `xk plan unbind` clears `owner_host` only when no other local live workspace remains bound to that plan and the stamped `owner_host` matches self; `xk plan policy --owner-host` and `xk plan show` read/write/display `owner_host`
- [x] A-004 R3: `planmachine.Tick` and `xk plan tick` skip plans owned by another host with `skipped: true`, `changed: false`, `owner_host`, and a clear diagnostic naming `--takeover` (exit `0`), making zero Linear writes, Autopilot calls, PR probes, or notifications, while read/view/Clear Queue commands remain unfenced
- [x] A-005 R4: `xk operator fleet [--timeout] [--json]` sweeps `self` and `hosts.yaml` peers concurrently over `/mcp` (`inventory`) and best-effort `GET /api/plans`, returning canonical HTTPS tab URLs, `waiting_agents`, `plan_needs_you`, and combined `needs_you` counts
- [x] A-006 R5: `docs/site/skill/operator.md` and `docs/site/skill/plan.md` document multi-host placement, fleet triage, `owner_host` / `--takeover`, and 1-hop `RK_MCP_TOOL_CHILD=1` rules, are byte-identical to `app/backend/cmd/xk/skill/`, pass `TestSkill*`, and `app/backend/tests/demo/multi-host-operator-federation.demo` exists and runs cleanly

### Behavioral Correctness

- [x] A-007 R3: Unowned legacy plans (`owner_host == ""`) continue ticking normally without skipping
- [x] A-008 R4: Sleeping, unreachable, or timed-out peers in `xk operator fleet` produce `partial: true`, typed per-peer `status` (`unreachable` | `timeout` | `error`) + `error`, preserve all healthy host rows, and exit `0`

### Scenario Coverage

- [x] A-009 R2: Unit tests cover `xk plan bind` (unowned stamp, already-self idempotent, foreign refusal exit `1`, `--takeover` transfer), `xk plan unbind` (sole workspace clears, second local workspace keeps, foreign owner untouched), and `POST /api/plans/{id}/bind` (`409` vs `takeover: true`)
- [x] A-010 R3: Unit tests in `internal/planmachine/tick_test.go` and `cmd/xk/plan_tick_test.go` verify foreign-owner skip (zero writes/dispatches), self-owner tick, and unowned legacy tick
- [x] A-011 R4: Unit tests in `internal/mcpclient/client_test.go` and `cmd/xk/operator_fleet_test.go` cover per-peer timeout enforcement, reachable + sleeping + timed-out peers, `/api/plans` fail-soft degradation, self-dedupe, canonical URL fallback, and `RK_MCP_TOOL_CHILD=1` exit `2` refusal

### Edge Cases & Error Handling

- [x] A-012 R4: Invalid `--timeout` values (`<= 0` or `> 45s`) exit `2` before any network call; corrupt `hosts.yaml` exits `1`; missing `hosts.yaml` succeeds with `self` only
- [x] A-013 R2: `xk plan bind` when Linear auth is unconfigured still binds `@rk_srv_plan_project` and emits a non-fatal stderr note instead of crashing

### Code Quality

- [x] A-014 Pattern consistency: Closed-set `fleetHostStatus` is a named Go type with constants and a `parseFleetHostStatus` function (per `fab/project/code-quality.md`); all HTTP/subprocess calls use bounded contexts with timeouts and `CheckRedirect: http.ErrUseLastResponse`
- [x] A-015 No unnecessary duplication: Reuses `resolveLocalHostIdentity`, `hosts.Load`/`IsSelf`/`DeriveName`, `mcpclient.Client`, `tabaddr.FormatCanonicalURL`, `readInventoryServer`, and `linear.UpdateProjectPolicy`
- [x] A-016 Verification passes: `just lint` (including `exhaustive`) and `just test-backend` pass cleanly

### Security

- [x] A-017 R4: `xk operator fleet` is absent from `internal/mcp/policy.go`'s `Table`, refuses `RK_MCP_TOOL_CHILD=1` and `mcp.IsToolChild(ctx)` with exit `2`, caps HTTP response bodies, and rejects HTTP redirects (Constitution I)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Stamp `owner_host` using canonical normalized short host names (`hosts.DeriveName` / `resolveLocalHostIdentity`) and match self against `selfNames` plus `hosts.IsSelf` URL fallback | Works across both Tailscale and local-only hosts, matches `hosts.yaml`, and tolerates hand-edited FQDNs/URLs | S:65 R:80 A:85 D:75 |
| 2 | Certain | Keep unowned legacy plans (`owner_host == ""`) tickable by any bound host | Backward compatibility with existing Linear projects | S:80 R:90 A:90 D:90 |
| 3 | Confident | `xk plan tick` exits `0` with `skipped: true` on foreign-owned plans | Expected federated behavior; avoids false failure noise in cron loops | S:75 R:85 A:80 D:75 |
| 4 | Certain | `xk plan unbind` clears `owner_host` only when no other local workspace remains bound and current owner matches self | Prevents clobbering another host's ownership or dropping ownership while a sibling workspace is bound | S:80 R:90 A:90 D:85 |
| 5 | Confident | `xk operator fleet` sweeps `self` locally + `hosts.yaml` peers via `/mcp` `inventory` + best-effort `GET /api/plans` with default `--timeout 5s` and exit `0` on partial peer reachability | Reuses existing MCP/HTTP contracts without adding WAN polling or new MCP tools | S:75 R:80 A:85 D:75 |
| 6 | Certain | Exclude `xk operator fleet` from `mcp.Table` and exit `2` under `RK_MCP_TOOL_CHILD=1` / `mcp.IsToolChild(ctx)` | Enforces 1-hop delegation invariant | S:85 R:90 A:95 D:90 |
| 7 | Confident | Mirror `owner_host` fencing and `takeover` on `POST /api/plans/{id}/bind` under `"content:" + slug` lock | Keeps CLI and HTTP API consistent and race-free with `answer`/`reject`/`policy` | S:65 R:80 A:85 D:75 |

7 assumptions (3 certain, 4 confident, 0 tentative).
