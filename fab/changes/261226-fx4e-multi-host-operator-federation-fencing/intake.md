# Intake: Multi-host Operator Federation and Linear Single-Owner Fencing

**Change**: 261226-fx4e-multi-host-operator-federation-fencing
**Created**: 2026-12-26

## Origin

Initiated as a one-shot `/fab-new` invocation for Linear issue **SHL-26** (`Build: Multi-host Operator federation & Linear single-owner fencing`) in project **Host-Level Unified Operator** (`7ecdbd410aff`, https://linear.app/shllai/project/host-level-unified-operator-7ecdbd410aff).

> # Plan: Host-Level Unified Operator (7ecdbd410aff)
>
> ## Plan Goal
> Collapse HexoKit's per-workspace Operator and machine-wide Conductor into **one Host-Level, Multi-Host-Aware Operator** on `rk-daemon`, backed by a single host `state.yaml` (zero projection sync), a decoupled deterministic Plan Tick + bounded-parallel headless triage loop, a first-class `PLANS` sidebar section, and federated multi-host operations over `hosts.yaml` + `--host`.
>
> ## Policy
> - Authority: `build`
> - Merge mode: `merge-auto`
> - Plan URL: https://linear.app/shllai/project/host-level-unified-operator-7ecdbd410aff
>
> ## Issue Brief: SHL-26 — Build: Multi-host Operator federation & Linear single-owner fencing
> - Kind: `build`
> - Repo: `hexokit`
> - Issue URL: https://linear.app/shllai/issue/SHL-26/build-multi-host-operator-federation-and-linear-single-owner-fencing
>
> Teach the Host Operator federated multi-host operations without centralized WAN polling:
>
> * Add `owner_host` field to Linear `## Policy` parsing/writing (`xk plan bind` stamps self, `unbind` clears, `--takeover` transfers); `xk plan tick` skips plans owned by another host with a clear diagnostic while read/view/Clear Queue remain available from any host.
> * Add `xk operator fleet [--json]` (or peer-sweep helper) querying `hosts.yaml` peers over `--host` / `/mcp` with per-peer timeouts and graceful partial results for sleeping hosts (returning canonical HTTPS tab URLs + `Needs You` counts).
> * Document multi-host placement, fleet triage, and 1-hop delegation rules in `xk skill operator` (respecting `RK_MCP_TOOL_CHILD=1`).
>
> ## Completion & Handoff Rule
> - Produce **1 scoped PR** referencing `SHL-26` (e.g. include `(SHL-26)` in the PR title and `Closes SHL-26` in the PR body).
> - If this work turns out to require multiple PRs or another repo, do NOT open untracked PRs: propose sub-issues in `Backlog` via `xk plan propose 7ecdbd410aff --parent SHL-26 ...` and escalate.
> - Before finishing, record a concise (<10 lines) `## Result` handoff via `xk plan result SHL-26 "<outcome, invariants, caveats>"`.

## Why

HexoKit installations increasingly span multiple machines linked via `hosts.yaml` and Tailscale (`mac-mini`, laptops, cloud boxes such as `aws-01` / `loom2`). Today, two operational gaps block safe multi-host orchestration:

1. **Split-brain Linear plan ticks**: Plan Machine's `## Policy` currently stores only `authority`, `merge_mode`, `review_cap`, and `default_repo`. If two hosts both bind a workspace to the same Linear project (`@rk_srv_plan_project`), both hosts' `xk plan tick` loops reconcile and dispatch the same `Ready` issues concurrently, risking duplicate worktrees, conflicting PRs, and Linear state churn. At the same time, humans must still be able to inspect plans and clear human blockers (`show`, `frontier`, `inbox`, `clear`, `answer`, `reject`, `/plan/$id`) from *any* host (for example, answering a decision from a laptop while an always-on server owns execution).
2. **No bounded on-demand fleet view**: Operators have `hosts.yaml` and `--host` / `/mcp` for single-peer calls, but no single command to sweep `self` and registered peers concurrently with per-peer timeouts, gracefully tolerate sleeping/offline hosts, and surface canonical HTTPS tab URLs alongside `Needs You` counts (waiting agents + Plan Machine HITL blockers) without introducing a centralized WAN polling daemon.
3. **Undocumented multi-host operator playbook**: `xk skill operator` (`docs/site/skill/operator.md`) still documents only single-host coordination and has no guidance on multi-host placement, fleet triage, `owner_host` fencing/takeover, or the strict 1-hop delegation rule enforced by `RK_MCP_TOOL_CHILD=1`.

Solving these three pieces in one cohesive change establishes safe, decentralized federation on top of HexoKit's existing `hosts.yaml`, `/mcp`, `tabaddr`, and Linear `## Policy` primitives with zero new persistent databases or background WAN pollers (Constitution II).

## What Changes

### 1. Linear `## Policy` `owner_host` Parsing, Writing, and Validation (`internal/linear`)

Extend `ProjectPolicy` and `PolicyPatch` in `app/backend/internal/linear/types.go` and `app/backend/internal/linear/parse.go`:

- **`ProjectPolicy`**: add `OwnerHost string \`json:"owner_host,omitempty"\``.
- **`PolicyPatch`**: add `OwnerHost *string \`json:"owner_host,omitempty"\``.
- **`PolicyPatch.Validate()`**:
  - Include `p.OwnerHost == nil` in the at-least-one-field guard (error message lists `authority, merge_mode, review_cap, default_repo, owner_host`).
  - When `p.OwnerHost != nil`, reject values containing whitespace (`' '`, `'\t'`), newlines (`'\r'`, `'\n'`), or backticks (``'`'``). An empty string `""` is valid and clears `owner_host`.
- **`ParseProjectPolicy(content)`**:
  - Handle `case "owner_host": pol.OwnerHost = val` inside `## Policy` (or legacy `## Defaults`), using the existing `extractFirstToken` helper (e.g. `- **owner_host:** \`mac-mini\`` or `- owner_host: mac-mini`).
- **`UpdateProjectPolicy(content, patch)` / `policyPatchEntries(patch)`**:
  - When `patch.OwnerHost != nil`, trim whitespace; when non-empty, upsert `- **owner_host:** \`<value>\`` in `## Policy`; when empty `""`, remove the `owner_host` bullet while preserving all other bullets and sections verbatim (matching `default_repo` semantics).

Example Linear `## Policy` section:
```markdown
## Policy
- **authority:** `build`
- **merge_mode:** `merge-auto`
- **review_cap:** `3`
- **default_repo:** `hexokit`
- **owner_host:** `mac-mini`
```

### 2. Host Ownership Identity & `xk plan bind` / `unbind` / `--takeover` / `policy` (`cmd/xk`, `api`)

#### Canonical self-host identity & matching
Reuse the existing host identity resolution (`resolveLocalHostIdentity` in `app/backend/cmd/xk/target_resolve.go`, and the equivalent daemon identity in `app/backend/api/hosts.go`):

- **Stamped value (`selfOwnerHost`)**: canonical normalized short host name derived via `hosts.DeriveName` from local health (`InstanceName` → `ShortHostLabel(Hostname)`), falling back to `settings.Load().InstanceName` or `hosts.ShortHostLabel(os.Hostname())` normalized to the same `[a-z0-9_-]` host-label form used by `hosts.yaml`. This works identically on both Tailscale (`tsnet` / `tailscale-serve`) and local-only hosts.
- **Self-match predicate (`matchesSelfOwnerHost(ownerHost, selfID)`)**:
  - Trims `ownerHost`. Empty returns `false` (unowned is handled separately).
  - Returns `true` if `strings.ToLower(ownerHost)` matches any entry in `selfID.selfNames` (lowercased instance name, short hostname, `hosts.DeriveName`, stored setting, OS short hostname, short label of `canonicalURL` host).
  - If `ownerHost` starts with `http://` or `https://`, also returns `true` when `hosts.IsSelf(ownerHost, "", selfID.canonicalURL, selfID.selfOrigins)` is `true` (resilient to hand-edited URLs in Linear).

#### `xk plan bind <project-id-or-url> [--takeover] [-L <ws>] [--json]`
Update `newPlanBindCmd()` in `app/backend/cmd/xk/plan.go`:

- Add `--takeover` bool flag: `"Transfer Linear ## Policy owner_host from another host to this host"`.
- When Linear auth is configured:
  1. Fetch the project (`client.GetProject(ctx, slug)`) and normalize `slug = p.SlugID`.
  2. Resolve `selfID := resolveLocalHostIdentity(ctx)` and `selfHost := selfOwnerHost(selfID)`.
  3. Check `currentOwner := strings.TrimSpace(p.Policy.OwnerHost)`:
     - If `currentOwner != ""` and `!matchesSelfOwnerHost(currentOwner, selfID)`:
       - Without `--takeover`: **refuse before touching Linear or tmux** (exit `1`) with a clear diagnostic:
         `plan <slug> is owned by host "<currentOwner>" (this host: "<selfHost>"); pass --takeover to transfer ownership`
       - With `--takeover`: patch `## Policy` with `OwnerHost: &selfHost` (via daemon-first `POST /api/plans/{slug}/policy` so the daemon's `"content:" + slug` lock and `HostCache` invalidation fire, falling back to direct `linear.UpdateProjectPolicy` + `client.UpdateProjectContent` on `errNoPlanDaemon`), recording `previous_owner: currentOwner` and `takeover: true`.
     - If `currentOwner == ""` (unowned) or already matches self:
       - If `currentOwner == ""` or `!strings.EqualFold(currentOwner, selfHost)`: stamp `OwnerHost: &selfHost` into `## Policy` (same daemon-first / direct-fallback path).
  4. Bind `@rk_srv_plan_project` on `<ws>` via `planSetBindingFn(ctx, server, slug)`.
- When Linear auth is NOT configured: keep existing tmux-only bind behavior and emit a non-fatal stderr note (`sink.Notef`) that `owner_host` was not stamped in Linear because Linear auth is not configured.
- JSON receipt includes `workspace`, `project_slug`, `project_name`, `option`, `owner_host`, and `omitempty` `previous_owner` / `takeover`.
- Human output reports the stamped owner (and transfer from `<previous_owner>` when `--takeover` transferred ownership).

#### `POST /api/plans/{id}/bind` parity (`app/backend/api/plans.go`)
- Extend `planBindBody` with optional `Takeover bool \`json:"takeover,omitempty"\``.
- Extend `planBindResponse` with `OwnerHost string \`json:"owner_host,omitempty"\`` and `PreviousOwner string \`json:"previous_owner,omitempty"\``.
- Inside `bindPlan`, acquire `s.plans.locks.lock("content:" + project.SlugID)` around the fresh `GetProject` check + `UpdateProjectPolicy` + `UpdateProjectContent` write and `s.planCache().InvalidateGraph(project.SlugID)`:
  - If `project.Policy.OwnerHost` is non-empty and belongs to another host and `!takeover`: return `409 Conflict` naming the current `owner_host` and instructing `takeover: true`.
  - Otherwise stamp `owner_host` to the daemon's self host name and bind `@rk_srv_plan_project`.

#### `xk plan unbind [-L <ws>] [--json]`
Update `newPlanUnbindCmd()` in `app/backend/cmd/xk/plan.go`:

1. Read the currently bound `slug` via `planGetBindingFn(ctx, server)` before clearing.
2. Clear `@rk_srv_plan_project` via `planClearBindingFn(ctx, server)`.
3. If `slug != ""`:
   - Check `collectWorkspaceBindings(ctx)` for any *other* live workspace on this host still bound to `slug`.
   - Only when no other local workspace remains bound to `slug` AND Linear auth is configured:
     - Fetch `proj, err := client.GetProject(ctx, slug)`.
     - If `err == nil` and `proj.Policy.OwnerHost != ""` and `matchesSelfOwnerHost(proj.Policy.OwnerHost, selfID)`:
       - Clear `owner_host` (`empty := ""; linear.PolicyPatch{OwnerHost: &empty}`) via daemon-first `POST /api/plans/{slug}/policy` with direct Linear fallback.
     - If `proj.Policy.OwnerHost` belongs to a *different* host, leave `owner_host` untouched (never clobber another host's ownership when removing a stale local binding).
     - Linear errors during best-effort `owner_host` cleanup emit a warning on stderr without failing the already-completed tmux unbind (or report `owner_host_cleared: false` + `warning` in JSON).
4. JSON receipt includes `workspace`, `unbound: true`, `project_slug` (omitempty), `owner_host_cleared` (bool).

#### `xk plan policy` and `xk plan show`
- `xk plan policy`: add `--owner-host <name>` flag (passing `""` clears `owner_host`), print `  owner_host:   <val or ->` in `renderPlanPolicyRead`, and include `· owner_host=<val>` in `renderPlanPolicyWrite` when set.
- `xk plan show`: include `· owner_host=<val>` on the `Policy:` line in `renderPlanShow` when set.

### 3. Single-Owner Fencing in `xk plan tick` (`internal/planmachine`, `cmd/xk`)

- **`planmachine.Env`** (`app/backend/internal/planmachine/tick.go`):
  - Add `SelfHost string` (for diagnostics) and `IsSelfHost func(ownerHost string) bool` (optional predicate; when `nil` and `SelfHost != ""`, defaults to case-insensitive equality against `SelfHost`).
- **`planmachine.TickResult`** (`app/backend/internal/planmachine/types.go`):
  - Add:
    ```go
    OwnerHost  string `json:"owner_host,omitempty"`
    Skipped    bool   `json:"skipped,omitempty"`
    SkipReason string `json:"skip_reason,omitempty"`
    ```
- **`planmachine.Tick`** (`app/backend/internal/planmachine/tick.go`):
  - Immediately after fetching `g, err := env.Linear.GetProjectGraph(ctx, projectSlug)` in Step 1 (before `GetTeamSchema`, `QueueSnapshot`, `LivePanes`, PR probes, or any mutation):
    - Read `owner := strings.TrimSpace(g.Project.Policy.OwnerHost)`.
    - Always populate `res.OwnerHost = owner` when non-empty.
    - If `owner != ""` and `(env.IsSelfHost != nil || strings.TrimSpace(env.SelfHost) != "")` and `!env.ownsProject(owner)`:
      - Compute read-only `res.Frontier = linear.ComputeFrontier(g)`, set `res.HITLQuiescent = res.Frontier.HITLQuiescent`, `res.PlanComplete = res.Frontier.PlanComplete`.
      - Set `res.Skipped = true`, `res.Changed = false`, and:
        `res.SkipReason = fmt.Sprintf("owned by host %q (this host: %q); run `xk plan bind %s --takeover` to transfer ownership", owner, env.SelfHost, g.Project.SlugID)`
      - Return `res, nil` (zero Linear writes, zero Autopilot calls, zero notifications).
    - If `owner == ""` (legacy unowned plan), proceed with normal Tick execution.
- **`defaultPlanMachineEnv`** (`app/backend/cmd/xk/plan_tick.go`):
  - Wire `SelfHost` and `IsSelfHost` from `resolveLocalHostIdentity(ctx)`.
- **`renderPlanTick`** (`app/backend/cmd/xk/plan_tick.go`):
  - When `res.Skipped` is true, print a clear diagnostic line:
    `tick <name> (<slug>) on workspace <ws> — skipped: <skip_reason>`
  - Exit code remains `0` (skipping a foreign-owned plan is expected federated behavior, not an operational error).
- **`runBoundWorkspacePlanTick`** (`app/backend/cmd/xk/plan_tick.go`):
  - When `res.Skipped` is true, log `slog.Info("plan machine tick skipped (owned by another host)", "server", server, "project", slug, "owner_host", res.OwnerHost)` and return `false, nil`.
- **Unfenced operations**: `xk plan show`, `frontier`, `inbox`, `clear`, `answer`, `reject`, `policy`, `GET /api/plans`, `GET /api/plans/{id}`, `POST .../answer`, `POST .../reject`, `POST .../state`, and `POST .../policy` remain available from any host regardless of `owner_host`.

### 4. Federated Peer Sweep: `xk operator fleet [--json]` (`cmd/xk`, `internal/mcpclient`)

#### `mcpclient.Client` per-call timeout (`app/backend/internal/mcpclient/client.go`)
- Export `Timeout time.Duration` on `mcpclient.Client` (defaulting to `CallTimeout` when `<= 0`) so `xk operator fleet` can apply a crisp per-peer timeout and receive structured `*mcpclient.TimeoutError` vs `*mcpclient.UnreachableError` classifications from `classify`.

#### `xk operator fleet [--timeout <duration>] [--json]` (`app/backend/cmd/xk/operator_fleet.go`)
Register `newOperatorFleetCmd()` on `newOperatorCmd()` in `app/backend/cmd/xk/operator.go`. **Do NOT add a row to `internal/mcp/policy.go`** — `fleet` is a local 1-hop sweep verb, never a remote MCP tool.

- **1-hop guard**:
  - If `startedAsMCPToolChild || mcp.IsToolChild(cmd.Context())`, refuse immediately with exit `2`:
    `operator fleet is not available inside an MCP tool call (1-hop delegation forbids transitive peer sweeps)`.
- **Flags**:
  - `--timeout <duration>` (default `5s`, valid range `100ms`..`45s`; invalid values exit `2`).
  - `--json`: emit the standard `{"ok": true, "result": ...}` envelope.
- **Closed-set status type** (per `code-quality.md`):
  - `type fleetHostStatus string` with constants `fleetHostOK = "ok"`, `fleetHostTimeout = "timeout"`, `fleetHostUnreachable = "unreachable"`, `fleetHostError = "error"`, plus `parseFleetHostStatus(string) (fleetHostStatus, error)`.
- **Target enumeration**:
  - Resolve local identity via `resolveLocalHostIdentity(ctx)`.
  - Load `hosts.yaml` via `hosts.Load(hostsPathFn())` (absent file is empty peer list; corrupt file exits `1`).
  - Build target list: `self` first, followed by all `hosts.yaml` entries that do NOT satisfy `hosts.IsSelf(h.URL, h.CanonicalURL, selfID.canonicalURL, selfID.selfOrigins)`, sorted by `h.Name`.
- **Bounded concurrent fan-out** (max 8 concurrent peers, deterministic result order by slot index, each peer wrapped in `context.WithTimeout(ctx, timeout)`):
  - **Self host**:
    - Collect live tmux inventory directly via `muxInventoryServersFn` + `readInventoryServer` (no `/mcp` roundtrip), with canonical origin `resolveCanonicalOrigin(ctx)` so every tab carries its canonical HTTPS URL when available (falling back to local origin).
    - Best-effort `GET <localOrigin>/api/plans` (under `timeout`, `CheckRedirect: http.ErrUseLastResponse`, 512 KiB cap) to gather bound plans and their `counts.needs_you`.
  - **Each peer host**:
    - Query `/mcp` (`peer.URL + mcp.HTTPRoutePath`) via `mcpclient.Client{Endpoint: ..., Timeout: timeout}` calling tool `"inventory"` with `{}`.
    - Parse `muxInventoryResult` from the returned envelope. Derive any missing pane `url` using `tabaddr.FormatCanonicalURL(peerCanonicalOrURL, srv.Server, pane.WindowID, "")`.
    - In parallel (or immediately after, sharing the same per-peer deadline), best-effort `GET <peerOrigin>/api/plans` (512 KiB cap, no redirects) to collect the peer's bound plans and `counts.needs_you`. If `/api/plans` fails while `/mcp` succeeded, keep `status: "ok"`, leave `plans` empty, and attach a non-fatal `plans_error` string (never downgrade a healthy peer to unreachable just because Linear isn't configured there).
    - If the `/mcp` call fails:
      - `*mcpclient.TimeoutError` → `status: "timeout"`
      - `*mcpclient.UnreachableError` → `status: "unreachable"`
      - other error → `status: "error"`
      - Preserve the peer row with `error: "<concise reason>"` and set top-level `partial: true`.
- **Per-host & aggregate payload (`fleetResult`)**:
  ```json
  {
    "observed_at": "2026-12-26T21:00:00Z",
    "self": "mac-mini",
    "partial": true,
    "totals": {
      "hosts": 3,
      "reachable": 2,
      "unreachable": 1,
      "workspaces": 4,
      "active_agents": 3,
      "waiting_agents": 2,
      "plan_needs_you": 1,
      "needs_you": 3
    },
    "hosts": [
      {
        "name": "mac-mini",
        "self": true,
        "url": "https://hk-mac-mini.tail1234.ts.net",
        "status": "ok",
        "latency_ms": 14,
        "workspaces": ["hexokit", "plan-shl"],
        "active_agents": 2,
        "waiting_agents": 1,
        "idle_agents": 1,
        "plan_needs_you": 1,
        "needs_you": 2,
        "waiting_tabs": [
          {
            "server": "hexokit",
            "session": "hexokit",
            "window_id": "@4",
            "window_name": "shl-26",
            "pane": "%12",
            "agent_state": "waiting",
            "agent_state_duration": "3m",
            "url": "https://hk-mac-mini.tail1234.ts.net/hexokit/4"
          }
        ],
        "plans": [
          {
            "slug_id": "7ecdbd410aff",
            "name": "Host-Level Unified Operator",
            "workspaces": ["plan-shl"],
            "needs_you": 1,
            "running": 2,
            "hitl_quiescent": false,
            "plan_complete": false,
            "url": "https://hk-mac-mini.tail1234.ts.net/plan/7ecdbd410aff"
          }
        ]
      },
      {
        "name": "laptop",
        "self": false,
        "url": "https://hk-laptop.tail1234.ts.net",
        "status": "unreachable",
        "error": "connection refused / host sleeping"
      }
    ]
  }
  ```
  - `needs_you` on each host is `waiting_agents + plan_needs_you` (with both components exposed separately so callers never confuse pane approvals with Linear plan blockers).
  - Exit code: `0` on full or partial success (including when peers are sleeping/unreachable); `1` on local operational failure (e.g. corrupt `hosts.yaml`); `2` on invalid flags or `RK_MCP_TOOL_CHILD=1`.
- **Human output**:
  - Aligned summary table (`HOST`, `STATUS`, `WORKSPACES`, `AGENTS`, `NEEDS YOU`, `PLANS`).
  - Followed by a `Needs You:` block listing each waiting tab's canonical HTTPS URL (with duration) and each plan with `needs_you > 0` and its canonical `/plan/<slug>` URL.
  - Per-peer errors/sleeping notes printed to stderr (`sink.Notef`, suppressed under `-q`/`--quiet`).
- **Testable seams**: package-level `fleetMCPCallFn`, `fleetHTTPClientFn`, `fleetLocalInventoryFn`, `fleetNowFn` so unit tests cover healthy peers, sleeping/unreachable peers, timed-out peers, partial `/api/plans` failure, self-dedupe, and `RK_MCP_TOOL_CHILD=1` exit-2 refusal with zero real network or tmux calls.

### 5. Multi-Host Skill Documentation (`docs/site/skill/operator.md` & `docs/site/skill/plan.md`)

- **`docs/site/skill/operator.md`** (synced byte-identical to `app/backend/cmd/xk/skill/operator.md` via `scripts/sync-skill.sh`):
  - Add a **## Multi-host federation** section documenting:
    1. **Fleet triage without WAN polling**: use `xk operator fleet --json` on demand to inspect `self` and `hosts.yaml` peers. Sleeping/offline peers return `partial: true` with `status: "unreachable"` or `"timeout"` — report them concisely and never spin-poll or create repeating remote cron checks. Cite canonical HTTPS tab URLs (`https://<host>/<server>/<N>`) and `Needs You` counts (`waiting_agents` + `plan_needs_you`).
    2. **Multi-host placement & single-owner Linear fencing**: each Linear plan has at most one execution owner host recorded in `## Policy` as `owner_host`. `xk plan bind <slug>` stamps self and refuses if another host owns the plan; `xk plan unbind` clears `owner_host` when the last local workspace unbinds; `xk plan bind <slug> --takeover` transfers ownership (Recoverable/confirm with user before taking over a plan owned by a reachable peer). `xk plan tick` automatically skips foreign-owned plans while read/view/Clear Queue (`xk plan show`, `inbox`, `clear`, `answer`, `reject`) remain usable from any host.
    3. **1-hop delegation rules (`RK_MCP_TOOL_CHILD=1`)**: cross-host inspection and actions use canonical tab URLs (`xk mux capture <url>`, `xk mux send <url>`) or `--host <peer>` (`xk mux inventory --json --host <peer>`, `xk operator request ... --host <peer>`). Delegation is strictly **1 hop**: inside an MCP tool child (`RK_MCP_TOOL_CHILD=1`), `--host`, non-self tab URLs, and `xk operator fleet` fail closed with exit `2`. Never ask a remote peer to fan out to a third host — always coordinate directly from the human-facing host in separate 1-hop calls.
- **`docs/site/skill/plan.md`** (synced via `scripts/sync-skill.sh`, staying well under its 250-line budget — currently 168 lines):
  - Document `owner_host` in `## Policy` and `xk plan bind <slug> --takeover` / `xk plan unbind` single-owner fencing alongside the existing `xk plan` CLI table.
- **`app/backend/cmd/xk/skill_test.go`**:
  - Ensure `TestSkillTopicsMatchCanonical`, `TestSkillTopicsWithinLineBudget`, and `TestSkillTopicCommandsResolve` pass on all new fenced commands.
  - Add a focused test (`TestOperatorMultiHostFederationRules`) pinning the required multi-host placement, `xk operator fleet`, `owner_host` / `--takeover`, and `RK_MCP_TOOL_CHILD=1` 1-hop rules in `docs/site/skill/operator.md`.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `owner_host` in `## Policy` parsing/writing (`ProjectPolicy`, `PolicyPatch`), `xk plan bind` / `unbind` / `--takeover` and `POST /api/plans/{id}/bind` single-owner stamping/transfer/clearing, `xk plan tick` foreign-owner skip with diagnostic while read/view/Clear Queue stay unfenced, and `xk plan policy --owner-host`.
- `hexokit/operator-actuation`: (modify) Document `xk operator fleet [--json]` federated peer sweep over `hosts.yaml` + `/mcp` + `/api/plans` with per-peer timeouts, graceful partial results for sleeping hosts, canonical HTTPS tab URLs, `Needs You` counts, `RK_MCP_TOOL_CHILD=1` 1-hop guard, and multi-host federation rules in `xk skill operator`.
- `hexokit/mcp`: (modify) Document `mcpclient.Client.Timeout` per-call override and the 1-hop exclusion of `xk operator fleet` from `mcp.Table` + its `RK_MCP_TOOL_CHILD=1` / `mcp.IsToolChild` exit-2 refusal.

## Impact

- **Backend Go packages**:
  - `app/backend/internal/linear/` (`types.go`, `parse.go`, `parse_test.go`)
  - `app/backend/internal/planmachine/` (`types.go`, `tick.go`, `tick_test.go`)
  - `app/backend/internal/mcpclient/` (`client.go`, `client_test.go`)
  - `app/backend/api/` (`plans.go`, `plans_test.go`)
  - `app/backend/cmd/xk/` (`plan.go`, `plan_policy.go`, `plan_tick.go`, `plan_test.go`, `plan_policy_test.go`, `plan_tick_test.go`, `operator.go`, `operator_fleet.go`, `operator_fleet_test.go`, `skill_test.go`, `skill/operator.md`, `skill/plan.md`)
- **Docs & embedded skills**:
  - `docs/site/skill/operator.md`, `docs/site/skill/plan.md` (synced via `scripts/sync-skill.sh`)
- **CLI PR evidence**:
  - New CLI demo script at `app/backend/tests/demo/multi-host-operator-federation.demo` per Constitution § PR Evidence for Before/After CLI transcripts via `just demo`.
- **No frontend UI route or schema-migration impact**: `owner_host` is additive (`omitempty`) on `ProjectPolicy` JSON, and `POST /api/plans/{id}/bind` keeps backward-compatible request fields (`takeover` optional).

## Open Questions

None — all requirements from SHL-26 align cleanly with existing `internal/linear`, `internal/planmachine`, `internal/hosts`, `internal/mcpclient`, `internal/tabaddr`, and `docs/site/skill` contracts.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Stamp `owner_host` using the host's canonical normalized short name (derived via `hosts.DeriveName` / `resolveLocalHostIdentity`, e.g. `mac-mini`) and match self against `selfNames` plus `hosts.IsSelf` URL fallback | Works uniformly on both Tailscale and local-only hosts, matches `hosts.yaml` peer names, stays readable in Linear `## Policy`, and tolerates hand-edited FQDNs or URLs | S:65 R:80 A:85 D:75 |
| 2 | Certain | Treat unowned legacy plans (`owner_host` absent/empty) as tickable by any bound host until `xk plan bind` stamps `owner_host` | Preserves backward compatibility with existing Linear projects that predate `owner_host` | S:80 R:90 A:90 D:90 |
| 3 | Confident | `xk plan tick` exits `0` with `skipped: true`, `owner_host`, and `skip_reason` naming `--takeover` when a plan is owned by another host | Skipping a foreign-owned plan is normal federated behavior; non-zero exit would create false errors in cron loops and scripts | S:75 R:85 A:80 D:75 |
| 4 | Certain | `xk plan unbind` clears `owner_host` only when no other live local workspace remains bound to the plan AND the stamped `owner_host` matches self | Prevents unbinding one of two local workspaces from dropping ownership, and prevents unbinding a stale local workspace from clobbering another host's ownership | S:80 R:90 A:90 D:85 |
| 5 | Confident | `xk operator fleet` sweeps `self` locally + `hosts.yaml` peers concurrently over `/mcp` (`inventory`) and best-effort `GET /api/plans` with `--timeout` (default `5s`), returning exit `0` + `partial: true` for sleeping/unreachable peers | Reuses existing MCP `inventory` tool (canonical tab URLs + waiting agents) and `/api/plans` (`counts.needs_you`) without adding a new MCP tool or WAN polling loop, matching `xk mux inventory` partial-result exit semantics | S:75 R:80 A:85 D:75 |
| 6 | Certain | Exclude `xk operator fleet` from `internal/mcp/policy.go`'s `Table` and refuse invocation with exit `2` when `RK_MCP_TOOL_CHILD=1` or `mcp.IsToolChild(ctx)` is set | Enforces the 1-hop delegation invariant consistently with `host_dispatch.go` and `target_resolve.go` | S:85 R:90 A:95 D:90 |
| 7 | Confident | Mirror `owner_host` single-owner fencing and optional `takeover: true` on `POST /api/plans/{id}/bind` (returning `409 Conflict` when owned by another host without takeover) under the `"content:" + slug` lock | Keeps CLI and HTTP API binding paths consistent and prevents concurrent `Project.content` races with `answer`, `reject`, and `policy` | S:65 R:80 A:85 D:75 |
| 8 | Confident | `xk operator fleet` dials peers directly via `mcpclient.Client` and `http.Client` (matching `--host` and `xk mcp call`), with package seams for unit tests | Stays consistent with existing CLI remote dispatch (`cmd/xk/host_dispatch.go`) and requires no running local daemon to sweep direct/MagicDNS peers | S:55 R:70 A:60 D:55 |

8 assumptions (3 certain, 5 confident, 0 tentative, 0 unresolved).
