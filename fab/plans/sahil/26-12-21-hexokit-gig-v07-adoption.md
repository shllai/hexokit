# HexoKit × `gig v0.7.0` — Hooks Relay, CLI Lifecycle, Session Cost/Quota, Approval Modes, MCP & Streaming

> Plan doc, written 2026-12-21 from a design discussion in `gig` following the `gig v0.6.0`
> (`26-12-19-gig-cli-facts-v2.md`) and `gig v0.7.0` (`26-12-20-gig-hooks-relay.md`) releases.
> Built against `hexokit` `main` at `738be5e74` (`v4.0.11`, constitution `3.2.0`) and `gig v0.7.0`
> (installed on this host at `/home/ubuntu/.local/share/shll/bin/gig`).

**Your involvement.** None until **RH** (`just release` in `hexokit`). Every step (**H1 → H5**)
runs **unattended** in serial `merge-auto` mode with zero constitution amendments required.

---

## Problem

`gig v0.6.0` and `gig v0.7.0` expanded `gig`'s contract across every agent CLI (`claude`, `codex`,
`pi`, `agy`, `copilot`, `opencode`, `kimi`; `gemini` retired as unverified). HexoKit currently has
one immediate compatibility mismatch plus five high-leverage adoption gaps:

1. **Immediate `gig v0.7.0` compatibility mismatch (`gig hooks status --json`).**
   `gig v0.7.0` changed `gig hooks status --json` (and its `gig events status --json` alias) from a
   bare JSON array `[]EventsStatusRow` to `{"clis": [...], "subscribers": [...]}`. `gigfacts.EventsStatus`
   currently tries to unmarshal `result` directly into `[]EventsStatusRow` and fails with
   `cannot unmarshal object into Go value of type []gigfacts.EventsStatusRow` during `xk agent setup`
   and `xk doctor`.
2. **Legacy per-tool hook installation & per-CLI payload leakage.**
   `xk agent setup` still installs `hexokit`'s command directly into all 7 agent CLI configs via
   `gig events install --by hexokit -- xk agent hook --agent {cli} --chat-field=…`, and
   `xk agent hook` does not yet handle the 3 new `gig` moments (`compact`, `subagent_start`,
   `subagent_end`). With `gig v0.7.0`, `gig hooks install --adopt hexokit` owns the single relay
   hook per CLI and `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event` subscribes
   HexoKit once to normalized schema-1 events (zero agent CLI config churn when HexoKit changes,
   and automatic coverage as `gig` adds CLIs or moments).
3. **Settings → Agents lacks CLI visibility, auth readiness, and install/upgrade.**
   `gig v0.6.0+` publishes `meta` (`display_name`, `homepage`, `icon`), `gig auth status --json`
   (non-secret readiness + login hint), and `gig clis install|upgrade <cli> [--acp]`, but HexoKit's
   **Settings → Agents** tab only shows presets, roles, and models.
4. **Cumulative session cost & local quota are hidden.**
   `gig chat stats --json` now carries an additive `session` object (turns, cumulative tokens,
   duration, estimated cost) and `gig quota --json` reports local non-secret rate-limit windows
   (starting with Codex's `rate_limits`), neither of which HexoKit surfaces yet.
5. **Approval modes & MCP servers aren't exposed.**
   Users cannot choose `--approval <bypass|ask|plan>` when spawning an agent tab, and cannot
   inspect or manage MCP servers across their 7 CLIs via `gig mcp ls|status|install|rm` from
   **Settings → Agents**.
6. **Headless runs have no structured streaming wrapper.**
   `gig run [role] --stream` now emits a uniform schema-1 NDJSON stream (`start`, `thought`,
   `text`, `tool_start`, `tool_end`, `usage`, `done`, `error`) backed transparently by ACP or CLI
   fallback, which `internal/riff` does not wrap yet.

---

## Goal

- **Zero `gig v0.7.0` regressions**: `xk agent setup` and `xk doctor` pass cleanly against
  `gig v0.7.0`, migrating users smoothly onto `gig hooks install --adopt hexokit` +
  `gig hooks subscribe --by hexokit` + `gig context add hexokit`.
- **Single Settings surface (Constitution IV)**: all new agent-management UI (Agent CLIs + Auth +
  Install/Upgrade, MCP Servers, local Quota) lives inside the existing **Settings → Agents** tab
  (`?settings=agents`) — zero new routes, zero second settings surface.
- **Uniform HTTP verbs (Constitution IX)**: every read route is `GET /api/gig/*`, every mutating
  route is `POST /api/gig/*`.
- **Wrap, don't reinvent (Constitution III)**: every agent CLI fact, auth check, install/upgrade,
  MCP operation, quota read, and streaming run goes exclusively through `gig` via
  `internal/gigfacts`, `internal/gigsettings`, and `internal/riff`.

---

## Decisions (do not reopen at intake)

| Decision | Choice |
|---|---|
| **Minimum `gig` version** | Bump `minGigVersion` in `app/backend/cmd/xk/doctor_gig.go` from `v0.5.17` to `v0.7.0` in **H1**. |
| **Dual-mode status & hook decode** | `gigfacts.EventsStatus` decodes `{"clis": [...], "subscribers": [...]}` first and falls back to legacy `[]EventsStatusRow` so mixed-version environments degrade gracefully. `xk agent hook` adds `--gig-event` (reading gig's schema-1 `NormalizedEvent` on stdin) while keeping legacy positional-token invocation working so running agent sessions never drop state before restart. |
| **Hook moments (`compact`, `subagent_*`)** | In `xk agent hook` (both `--gig-event` and legacy mode): `compact`, `subagent_start`, and `subagent_end` map to `active`; `compact` additionally triggers the post-compaction context-usage refresh hook bookkeeping (`appendHookContextUsageOps`) just like mid-turn compaction `session_start` does. |
| **`xk agent setup` migration** | Install runs: (1) `gig hooks install --adopt hexokit --json` (ensures gig's relay is installed and removes any legacy `gig-events:hexokit` entries cleanly while preserving Codex `config.toml`), (2) `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event`, (3) `gig context add hexokit -- xk gig-context`. Uninstall runs: `gig hooks unsubscribe --by hexokit` + `gig context rm hexokit` (never uninstalls `gig`'s own hooks in case another tool is subscribed!). |
| **Legacy `gemini` cleanup** | Refresh `internal/gigfacts/testdata/clis-full.json` and `testdata/gig` to the 7 shipped CLIs (`v0.7.0`). Prune dead `case "gemini":` in `internal/tmux/agent_codex.go` / `agent_cancel.go` if unused, while **keeping** `gemini` in `cmd/xk/agent_setup_legacy.go` so old pre-gig teardown still cleans legacy `~/.gemini/settings.json`. |
| **No secrets in MCP or auth (Constitution I & gig Principle VII)** | Auth checks never display tokens (only `status`, `method`, and `login` command). MCP install API validates `--env KEY=$REF` (only `$NAME` references or boolean toggles `"0"|"1"|"true"|"false"` — reject raw literals with HTTP 400 before invoking `gig`). |
| **Approval mode UX** | Optional `--approval <bypass|ask|plan>` flag on `xk riff`, optional `approval` field on `POST /api/spawn`, and a compact selector in `spawn-agent-dialog.tsx` rendered **only** when the resolved CLI's `can.approval` has more than 1 mode. Omitted defaults to `bypass` (100% backward-compatible). |
| **Command palette (Constitution V)** | Register user-facing Settings → Agents jumps (e.g. Agents / CLIs / MCP) in the existing palette registry (`app/frontend/src/lib/palette/agent-presets-settings.ts`). |
| **Serial execution, unattended** | Run **H1 → H2 → H3 → H4 → H5** serially in `merge-auto` mode so shared files (`gigfacts`, `gigsettings`, `api/gig_presets.go`, `settings-agents-panel.tsx`, `client.ts`) never conflict overnight. |

---

## Reference: verified `gig v0.7.0` contracts

Captured live from `gig version v0.7.0` on this host:

### `gig hooks status --json`
```json
{
  "schema": 1,
  "result": {
    "clis": [
      {"cli":"claude","tool":"gig","path":"…","present":true,"current":true,"runnable":true,"detail":""}
    ],
    "subscribers": [
      {"tool":"hexokit","argv":["/path/xk","agent","hook","--gig-event"],"moments":[],"clis":[],"runnable":true,"detail":""}
    ]
  },
  "warnings": []
}
```

### `gig hooks emit` → subscriber stdin (`NormalizedEvent`, schema 1)
```json
{
  "schema": 1,
  "cli": "claude",
  "moment": "tool_start",
  "session_id": "6f1c2a9e-...",
  "chat": "claude:6f1c2a9e-...",
  "source": "startup",
  "mid_turn": false,
  "idle": false,
  "cancelled": false,
  "pid": 48123,
  "observed_at": "2026-12-21T03:45:12.345Z",
  "raw": {}
}
```
- When `moment == "session_start"` and `!mid_turn`, treat as boot-ready stamp (same as `stamp`); when `mid_turn == true`, stamp session identity without clobbering live `active` state.
- When `moment == "idle"`, honor `idle` boolean (already gated by `gig` on `agy`'s `fullyIdle`) and `cancelled` boolean (`USER_CANCELED`).
- When `pid != null && pid > 0`, use `event.PID` directly instead of walking `$PPID` ancestors (fall back to `resolveAgentPID` only if `pid` is nil/0).

### `gig auth status --json`
`result` is `[]AuthStatusRow`: `{cli, installed, status ("ready"|"unauthenticated"|"not_installed"|"unknown"), method, login: []string}`.

### `gig clis install|upgrade <cli> [--method M] [--acp] [--dry-run] [--json]`
`result` is `{cli, target ("cli"|"acp"), action ("install"|"upgrade"), manager, argv, dry_run, exit_code?, error?}`.
*(Run with a generous timeout — e.g. `180s` — via `exec.CommandContext` when not `--dry-run`, never holding the daemon's global locks!)*

### `gig chat stats <cli>:<id> --json` (additive `session` field)
```json
"session": {
  "turns": 14,
  "input_tokens": 182400,
  "output_tokens": 19320,
  "cache_read_tokens": 140000,
  "cache_write_tokens": 12000,
  "duration_ms": 842000,
  "estimated_cost_usd": 0.64,
  "cost_source": "transcript|family_table"
}
```

### `gig quota --json`
`result` is `[]QuotaRow`: `{cli, available, windows: [{name, used_percent, window_minutes, reset_at}], reset_at?, note?}`.

### `gig mcp ls|status|install|rm --json`
- `gig mcp ls --json`: `result` is `[]MCPCLIRow`: `{cli, installed, installer, path, project?, key, found, servers: [{name, owner, transport, command?, url?, env_keys?}]}`.
- `gig mcp install --by <tool> <name> [--cli C]… [--dry-run] [--env KEY=$REF]… (-- <argv…> | --url <url>) --json`.
- `gig mcp rm --by <tool> [<name>] [--cli C]… [--dry-run] --json`.

### `gig run [role] --stream` (schema-1 NDJSON on stdout)
One JSON line per event: `start`, `thought`, `text`, `tool_start`, `tool_end`, `usage`, `done`, `error`.

---

## Rules for the operator executing this plan

1. **Plan path.** `/home/ubuntu/code/shllai/hexokit/fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`
   (`fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md` in `hexokit`).
2. **Serial execution, unattended.** Run **H1 → H2 → H3 → H4 → H5** one fab change per step, each
   in a fresh worktree on `main` after the previous step merges. No human pause gates.
3. **HexoKit Constitution binds every step.**
   - All subprocesses use `exec.CommandContext` with explicit argv slices & bounded timeouts
     (Principle I).
   - No new routes or second settings surface (Principle IV); all mutating API routes use `POST`
     (Principle IX).
   - All CLI facts/operations go through `internal/gigfacts`, `internal/gigsettings`, or
     `internal/riff` — zero hardcoded per-CLI tables (Principle III).
   - Hot paths (hook fire, derive tick) NEVER invoke `gig` — read seed cache or normalized stdin
     only (Principle III).
4. **Tests & PR Evidence.**
   - Backend Go tests + fake `gig` fixtures (`internal/testutil/gig.go`) cover every new wrapper,
     endpoint, and CLI behavior without touching real user configs.
   - Frontend unit tests (`*.test.tsx`) + Playwright E2E tests (with required JSDoc `Proves:` /
     `Steps:` intent comments per Constitution § Test Intent Comments) cover every UI change on
     both desktop and mobile viewports.
   - Every step produces Before/After `just demo` evidence per Constitution § PR Evidence (`app/backend/tests/demo/<name>.demo`
     for CLI changes; `app/frontend/tests/demo/<name>.demo.ts` for UI changes).
5. **Never touch live daemon or real user configs.** All demos and tests run on throwaway rigs.
6. **Scope boundary.** Do not edit `gig` or `fab-kit` in this plan.

---

## Steps and dependencies

| ID | Step | Depends on | Size | Gate |
|---|---|---|---|---|
| **H1** | `gig v0.7.0` compatibility (`gig hooks status` object decode, `minGigVersion = v0.7.0`), hooks relay migration (`gig hooks install --adopt hexokit` + `gig hooks subscribe` + `gig context`), `xk agent hook --gig-event` + 3 new moments (`compact`, `subagent_start`, `subagent_end`), doctor & testdata sync | — | L | — |
| **H2** | Settings → Agents: Agent CLIs section (`meta` display name/icon/homepage, `gig auth status` readiness & login hint, one-click `gig clis install\|upgrade` for CLIs & ACP adapters) + backend `/api/gig/clis/*` routes | H1 | L | — |
| **H3** | Cumulative session stats (`session` turns/tokens/duration/cost on `ChatStatsResult` & pane context tooltip/flyout) + local non-secret `gig quota` (`GET /api/gig/quota` & quota indicator) | H2 | M | — |
| **H4** | Approval mode picker (`--approval bypass\|ask\|plan` in `riff`, `xk riff`, `POST /api/spawn`, `spawn-agent-dialog.tsx`) + MCP management (`gig mcp ls\|status\|install\|rm`, `/api/gig/mcp*`, MCP Servers section in Settings → Agents) | H3 | L | — |
| **H5** | Structured headless streaming wrapper (`internal/riff/stream.go` over `gig run --stream` NDJSON) wired into headless operator/autopilot helper runs with clean progress/usage/error reporting | H4 | M | — |
| **RH** | Release `hexokit` (user action after H1–H5 merge) | H5 merged | S | **user action** |

```
H1 ──▶ H2 ──▶ H3 ──▶ H4 ──▶ H5 ──▶ RH
```

---

## Briefs

### H1 — `gig v0.7.0` Compatibility, Hooks Relay Migration & New Moments

Four parts, in order:

- **Part 1 — `gigfacts` status/subscribe/context wrappers & `minGigVersion`.**
  - Update `gigfacts.EventsStatus` (add `HooksStatusResult{CLIs, Subscribers}`) to decode
    `gig hooks status --json` object shape `{clis, subscribers}` with fallback to legacy array.
  - Add `gigfacts.HooksInstallRelay(ctx, adoptTools, dryRun, clis)` (`gig hooks install [--adopt …] --json`),
    `gigfacts.HooksSubscribe(ctx, tool, argv)` (`gig hooks subscribe --by hexokit --json -- <argv…>`),
    and `gigfacts.HooksUnsubscribe(ctx, tool)` (`gig hooks unsubscribe --by hexokit --json`).
  - Update `internal/riff/gig.go` context-hook calls to use `gig context ls|add|rm` (keeping
    `GigHookName = "hexokit"` and `GigHookArgv() = ["xk", "gig-context"]`).
  - Bump `minGigVersion` in `cmd/xk/doctor_gig.go` to `"v0.7.0"`.
- **Part 2 — `xk agent hook --gig-event` & 3 new moments.**
  - Add `--gig-event` boolean flag to `xk agent hook` (preserving the strict never-fail exit-0
    contract). When set, decode `gig`'s schema-1 `NormalizedEvent` from stdin: extract `cli`,
    `moment`, `session_id`/`chat`, `mid_turn`, `idle`, `cancelled`, and `pid` (skipping the
    ancestor walk when `pid > 0` is already resolved by `gig`!).
  - Add `momentCompact`, `momentSubagentStart`, `momentSubagentEnd` to `parseAgentHookMoment`
    (supported in both `--gig-event` and legacy positional mode): all three write `active`, and
    `momentCompact` triggers `appendHookContextUsageOps` post-compaction refresh bookkeeping.
- **Part 3 — `xk agent setup` & `xk doctor` migration.**
  - Update `cmd/xk/agent_setup.go`: install calls `gig hooks install --adopt hexokit` (when relay
    not current or legacy `hexokit` entries exist) + `gig hooks subscribe --by hexokit -- <xk> agent hook --gig-event`;
    uninstall calls `gig hooks unsubscribe --by hexokit` only (never removes `gig`'s relay hooks!).
  - Update `cmd/xk/agent_setup_gig_hook.go` copy/commands to `gig context add|rm`.
  - Update `cmd/xk/doctor.go` & `doctor_gig.go` to verify: (a) `gig` relay hooks are present &
    current (`tool == "gig"`), (b) `hexokit` is in `subscribers` and runnable, and (c) `gig context`
    has `hexokit` registered.
- **Part 4 — Testdata sync (`v0.7.0`, 7 CLIs) + demo.**
  - Refresh `internal/gigfacts/testdata/clis-full.json`, `testdata/gig`, and `internal/testutil/gig.go`
    to `gig v0.7.0` (7 CLIs, object `hooks status` shape, `hooks subscribe`/`unsubscribe`,
    `context`). Prune dead `case "gemini":` outside `agent_setup_legacy.go`.
  - Add `app/backend/tests/demo/gig-v07-hooks-relay.demo` and run `just demo gig-v07-hooks-relay --before`.

Behavior to test: `gigfacts.EventsStatus` decodes both v0.7 object and v0.6 array; `xk agent hook --gig-event`
handles all 10 moments (including `compact`, `subagent_start`, `subagent_end`, `mid_turn`, `idle: false`,
`cancelled: true`, and `pid`), exits 0 on garbage stdin; `xk agent setup` adopts legacy hooks and
subscribes without leaving duplicate `gig-events:hexokit` entries; `xk agent setup --uninstall`
unsubscribes without removing `gig`'s hooks; `xk doctor` passes when relay + subscriber are healthy
and flags missing/unrunnable subscriber clearly.

---

### H2 — Settings → Agents: Agent CLIs, Auth Readiness & One-Click Install/Upgrade

Three parts, in order:

- **Part 1 — Backend wrappers (`gigfacts` & `gigsettings`).**
  - Extend `gigfacts.CLI` with `Meta` (`display_name`, `homepage`, `icon`), `Home`, `Auth`,
    `Install` (`methods`, `acp_adapter`), `Can.Approval`, `Can.ACP`.
  - Add `gigfacts.AuthStatus(ctx)` (`gig auth status --json`), `gigfacts.CLIInstall(ctx, cli, method, acp, dryRun)`,
    and `gigfacts.CLIUpgrade(ctx, cli, method, acp, dryRun)` (strict CLI/method identifier
    validation via `internal/validate`, bounded `180s` context timeout for real runs, `15s` for
    dry-run).
- **Part 2 — API routes (`app/backend/api/gig_clis.go`).**
  - `GET /api/gig/clis/status`: returns per-CLI `{name, display_name, homepage, icon, installed, verified, auth: {status, method, login}, install: {methods, acp_adapter?}, can}`
    (returns `{"installed": false}` when `gig` is absent, matching `GET /api/gig/presets`).
  - `POST /api/gig/clis/install` ← `{"cli":"codex","method":"brew","acp":false,"dry_run":false}`
  - `POST /api/gig/clis/upgrade` ← `{"cli":"codex","method":"brew","acp":false,"dry_run":false}`
  - On successful install/upgrade, refresh the daemon's `gigfacts` snapshot so newly installed CLIs
    appear immediately without daemon restart.
- **Part 3 — Frontend Settings → Agents UI + Playwright + demo.**
  - Add an **Agent CLIs** section inside `settings-agents-panel.tsx` (compact table/cards per CLI:
    display name + homepage link, installed badge, auth status pill `ready` / `sign in` with
    copyable login command when unauthenticated, and Install / Upgrade action buttons with in-flight
    state + inline result/error feedback).
  - Register command-palette jump in `app/frontend/src/lib/palette/agent-presets-settings.ts`.
  - Unit tests + Playwright E2E (desktop + mobile) with intent comments + `just demo` recording.

---

### H3 — Cumulative Session Cost & Local Quota Display

Three parts, in order:

- **Part 1 — Backend cumulative stats & quota wrappers.**
  - Add `ChatSessionStats` (`turns`, `input_tokens`, `output_tokens`, `cache_read_tokens`,
    `cache_write_tokens`, `duration_ms`, `estimated_cost_usd`, `cost_source`) to
    `gigfacts.ChatStatsResult`.
  - Extend `tmux.ContextUsage` (and `@rk_pane_context_usage` / API serialization) additively with
    optional `turns`, `sessionInputTokens`, `sessionOutputTokens`, `estimatedCostUSD` while keeping
    existing `usedTokens` / `capacityTokens` encoding 100% backward-compatible.
  - Add `gigfacts.Quota(ctx)` wrapping `gig quota --json` and route `GET /api/gig/quota`.
- **Part 2 — Frontend display.**
  - Surface session turns and formatted cost (e.g. `14 turns · ~$0.64`) in the existing pane
    context-usage tooltip / flyout details when present (keeping the compact sidebar badge clean).
  - Show available local quota windows (e.g. Codex `primary 12% (7d)` + reset time) in the
    Settings → Agents Agent CLIs row (and optionally context tooltip when the pane's CLI reports
    local quota).
- **Part 3 — Tests & demo.**
  - Backend unit tests for backward-compatible `@rk_pane_context_usage` round-trips + `GET /api/gig/quota`.
  - Frontend unit tests + Playwright E2E (desktop + mobile) + `just demo` evidence.

---

### H4 — Approval Modes (`--approval`) & MCP Management (`gig mcp`)

Four parts, in order:

- **Part 1 — Approval modes in backend & CLI (`riff`, `xk riff`, `/api/spawn`).**
  - Add optional `Approval string` (`"" | "bypass" | "ask" | "plan"`) to `riff` launch options;
    validate against closed allowlist and forward `--approval <mode>` to `gig who` when non-empty.
  - Expose `--approval` flag on `xk riff` and optional `approval` field on `POST /api/spawn`.
- **Part 2 — Approval mode selector in `spawn-agent-dialog.tsx`.**
  - Read `can.approval` from `gigfacts` / `/api/gig/presets` CLI metadata; render a compact
    Approval segmented control (`bypass` default, `ask`, `plan`) only when the selected CLI supports
    more than one mode.
- **Part 3 — MCP backend wrappers & API (`app/backend/api/gig_mcp.go`).**
  - Add `gigfacts.MCPList`, `MCPStatus`, `MCPInstall`, `MCPRemove` wrapping `gig mcp … --json`.
  - Add `GET /api/gig/mcp` (list + status across installed CLIs), `POST /api/gig/mcp/install`
    (validates tool name, server name, stdio argv or URL, and strictly `$NAME` / boolean toggle env
    values — returns HTTP 400 on raw literals!), and `POST /api/gig/mcp/remove`.
- **Part 4 — MCP Servers section in Settings → Agents + tests + demo.**
  - Add a compact **MCP Servers** section inside `settings-agents-panel.tsx` listing each server's
    name, owner (`user` vs tool), transport, and installed CLIs, with an Add managed server form
    (stdio command or URL + `$VAR` env refs) and Remove button for tool-owned entries (user entries
    read-only with clear badge).
  - Unit tests + Playwright E2E (desktop + mobile) + `just demo` evidence.

---

### H5 — Structured Headless Streaming (`gig run --stream`)

Three parts, in order:

- **Part 1 — `internal/riff/stream.go` NDJSON client.**
  - Implement `RunStream(ctx, opts, onEvent)` invoking `gig run [role] --stream` (forwarding preset,
    CLI, model, effort, approval overrides) via `exec.CommandContext` with process-group cleanup,
    line-buffered schema-1 NDJSON decoding (`StreamEvent` for `start`, `thought`, `text`,
    `tool_start`, `tool_end`, `usage`, `done`, `error`), and clean cancellation on context cancel.
- **Part 2 — Headless caller integration.**
  - Wire `riff.RunStream` into HexoKit's headless one-shot agent run path(s) (e.g. `riff.RunHeadless`
    / cron or operator auto-run helpers where structured output + token usage + clean error
    reporting improves observability, keeping plain text return compatibility for callers that just
    want final assistant text).
- **Part 3 — Tests & demo.**
  - Unit + binary tests against a fake `gig` emitting schema-1 NDJSON (covering streaming text
    assembly, tool events, usage capture, `error` events, non-zero exit, and mid-stream context
    cancellation without zombie processes).
  - Add `app/backend/tests/demo/gig-run-stream.demo` and run `just demo gig-run-stream --before`.

---

### RH — Release `hexokit`

User action after H1–H5 merge to `main`: cut the next `hexokit` release and run `shll update` so
`shll setup agent` runs `gig hooks install --adopt hexokit` and `gig hooks subscribe --by hexokit`
end-to-end.

---

## Parked & Follow-on Work

- **Structured web/mobile chat pane over ACP / bidirectional `gig` stream**: once `H5` proves
  `gig run --stream` in production, evaluate adding an interactive structured chat surface alongside
  xterm/tmux.
- **`shll-cli` setup integration**: update `shll setup agent` to run `gig hooks install` once before
  per-tool setup scripts (`xk agent setup`), so every toolkit tool shares the single `gig` relay.
- **Companion `fab-kit` plan**: separate follow-on work (`gig run --stream` headless stage dispatch,
  `--approval`, `gig auth status` preflight, `instructions`/`commands` facts).

## Non-goals

- No new top-level web routes or second settings page (Constitution IV).
- No HTTP `PUT`, `PATCH`, or `DELETE` endpoints (Constitution IX).
- No storing or echoing secrets in HexoKit config, API responses, or logs (Constitution I).
- No edits to `gig` or `fab-kit` in this plan.
