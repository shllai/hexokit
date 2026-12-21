# Intake: Cumulative Session Stats & Local Non-Secret gig Quota (H3)

**Change**: 261221-4pzi-session-stats-and-gig-quota
**Created**: 2026-12-21

## Origin

> Execute step H3 (Cumulative session stats (session turns/tokens/duration/cost on ChatStatsResult & pane context tooltip/flyout) + local non-secret gig quota (GET /api/gig/quota & quota indicator)) of the plan at /home/ubuntu/code/shllai/hexokit/fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md. Read the whole plan first (Decisions and Rules bind you), then implement only the H3 Brief.

Initiated as a one-shot `/fab-new` invocation executing step **H3** of the serial unattended operator plan `fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md` (following merged steps **H1** `#1499` and **H2** `#1500`).

Binding plan rules and decisions carried forward:
- **Constitution I (Security First)**: All subprocess execution goes through `exec.CommandContext` with explicit argv slices and bounded timeouts via `internal/gigsettings` / `internal/gigfacts`; never read credentials, never echo secrets, never make provider HTTP calls.
- **Constitution II (Disposable Daemon)**: Pane context/session usage continues to be stored durably in the `@rk_pane_context_usage` tmux pane option; no database or daemon-only durable state.
- **Constitution III (Wrap, Don't Reinvent)**: All session stats and quota reads go exclusively through `gig` via `internal/gigfacts`. Hot paths (hook fire, SSE derive tick) NEVER invoke `gig` — session stats ride the existing async `daemon.ChatStatsWorker` over warm `gig serve --stdio` pipes, and `GET /api/gig/quota` is fetched strictly on demand (when viewing Settings → Agents or opening a pane's Agent Details popover).
- **Constitution IV (Minimal Surface Area)**: Quota UI lives inside the existing **Settings → Agents → Agent CLIs** section (`?settings=agents/clis`) and the existing pane Agent Details popover — zero new routes, zero second settings surface.
- **Constitution IX (Uniform HTTP Verb)**: `GET /api/gig/quota` is read-only `GET`.
- **Tests & PR Evidence**: Backend Go unit tests + fake `gig` fixtures (`internal/testutil/gig.go`), frontend Vitest unit tests, Playwright E2E tests (desktop + mobile, with required JSDoc `Proves:` / `Steps:` intent comments per Constitution § Test Intent Comments), and `just demo` Before/After web recording on the throwaway rig. Scope strictly bounded to H3 in `hexokit` (no edits to `gig` or `fab-kit`).

## Why

1. **Cumulative session cost and work are hidden.** `gig v0.7.0` extended `gig chat stats <cli>:<id> --json` with an additive `session` object carrying total turns, cumulative input/output/cache tokens, total duration, estimated USD cost, and `cost_source` (`transcript` | `family_table` | `null`). HexoKit currently discards this object, showing only the latest turn's context-window occupancy (`% · used/cap · t/s`). Users running long agent sessions have no visibility in HexoKit into turn count, cumulative tokens, elapsed session duration, or spend without leaving the dashboard.
2. **Local non-secret rate-limit windows are hidden.** `gig v0.7.0` added `gig quota --json`, which reads strictly local, non-secret quota snapshots (starting with Codex's `rate_limits` windows, e.g. `primary` window percent, duration in minutes, reset timestamp, and plan note) without touching credentials or provider APIs. HexoKit's **Settings → Agents → Agent CLIs** section (shipped in H2) shows install and auth readiness but does not yet surface local quota windows.
3. **Why this approach over alternatives.** Extending `@rk_pane_context_usage` additively with optional trailing pipe segments (10–15) keeps the existing 7–9-segment format 100% backward-compatible with running daemons, hooks, and CLI consumers while reusing the daemon's existing async `ChatStatsWorker` and SSE projection with zero extra `gig` calls. Exposing `GET /api/gig/quota` as an on-demand read endpoint matching `GET /api/gig/clis/status` keeps SSE derive ticks free of `gig` subprocesses (Constitution III) and avoids client polling.

## What Changes

### 1. Backend: `gigfacts.ChatSessionStats` & `gigfacts.Quota`

#### 1a. `ChatSessionStats` on `gigfacts.ChatStatsResult` (`app/backend/internal/gigfacts/chat.go`)

Add a closed-set cost source type (per `fab/project/code-quality.md`) and cumulative session struct matching the verified `gig v0.7.0` `gig chat stats <cli>:<id> --json` contract:

```json
"session": {
  "turns": 14,
  "input_tokens": 182400,
  "output_tokens": 19320,
  "cache_read_tokens": 140000,
  "cache_write_tokens": 12000,
  "duration_ms": 842000,
  "estimated_cost_usd": 0.64,
  "cost_source": "transcript"
}
```

Go types in `app/backend/internal/gigfacts/chat.go`:

```go
// ChatCostSource identifies how gig determined a chat session's estimated USD cost.
type ChatCostSource string

const (
	ChatCostSourceTranscript  ChatCostSource = "transcript"
	ChatCostSourceFamilyTable ChatCostSource = "family_table"
)

// ParseChatCostSource parses a raw cost_source string into ChatCostSource.
func ParseChatCostSource(raw string) (ChatCostSource, bool) {
	switch ChatCostSource(raw) {
	case ChatCostSourceTranscript, ChatCostSourceFamilyTable:
		return ChatCostSource(raw), true
	default:
		return "", false
	}
}

// ChatSessionStats holds cumulative session-level totals across all turns of a
// chat, decoded from the additive `session` object of `gig chat stats --json`.
type ChatSessionStats struct {
	Turns            int             `json:"turns"`
	InputTokens      int             `json:"input_tokens"`
	OutputTokens     int             `json:"output_tokens"`
	CacheReadTokens  int             `json:"cache_read_tokens"`
	CacheWriteTokens int             `json:"cache_write_tokens"`
	DurationMS       int64           `json:"duration_ms"`
	EstimatedCostUSD *float64        `json:"estimated_cost_usd,omitempty"`
	CostSource       *ChatCostSource `json:"cost_source,omitempty"`
}
```

- Add `Session *ChatSessionStats `json:"session,omitempty"`` to `ChatStatsResult`.
- In `ChatStats(ctx, ref)`: keep all existing validation untouched; when `res.Session != nil && res.Session.CostSource != nil`, normalize through `ParseChatCostSource` — if unrecognized or empty, clear `res.Session.CostSource = nil` rather than failing the whole stats decode so future `gig` cost sources degrade gracefully.

#### 1b. `gigfacts.Quota` (`app/backend/internal/gigfacts/quota.go`)

Wrap `gig quota --json`, whose verified `gig v0.7.0` envelope is:

```json
{
  "schema": 1,
  "result": [
    {
      "cli": "codex",
      "available": true,
      "windows": [
        {
          "name": "primary",
          "used_percent": 0,
          "window_minutes": 10080,
          "reset_at": "2026-12-27T03:03:29Z"
        }
      ],
      "reset_at": "2026-12-27T03:03:29Z",
      "note": "plan: self_serve_business_prolite"
    },
    {
      "cli": "claude",
      "available": false,
      "windows": [],
      "note": "no local non-secret quota source"
    }
  ],
  "warnings": []
}
```

Go types and function in `app/backend/internal/gigfacts/quota.go`:
- `const QuotaTimeout = gigsettings.RefreshTimeout` (15 s, matching `AuthStatusTimeout`).
- `QuotaWindow`: `Name string`, `UsedPercent float64`, `WindowMinutes int` (`omitempty`), `ResetAt string` (`omitempty`).
- `QuotaRow`: `CLI string`, `Available bool`, `Windows []QuotaWindow`, `ResetAt string` (`omitempty`), `Note string` (`omitempty`).
- `Quota(ctx context.Context) ([]QuotaRow, []string, error)`: calls `gigsettings.ReadJSON(ctx, QuotaTimeout, &rows, "quota", "--json")`; returns `*gigsettings.UnavailableError` if `rows == nil`; normalizes any nil `row.Windows` slice to `[]QuotaWindow{}` and returns `(out, warnings, nil)`.

### 2. Backend: Backward-Compatible `@rk_pane_context_usage`, `PaneContextUsage`, `ChatStatsWorker`, and `GET /api/gig/quota`

#### 2a. `tmux.PaneContextUsage` & `@rk_pane_context_usage` (`app/backend/internal/tmux/tmux.go`)

Extend `PaneContextUsage` (camelCase REST/WS JSON) and `CLIContextUsage` (snake_case CLI `--json`) additively:

| Go Field | `PaneContextUsage` JSON | `CLIContextUsage` JSON |
|---|---|---|
| `Turns *int` | `turns,omitempty` | `turns,omitempty` |
| `SessionInputTokens *int` | `sessionInputTokens,omitempty` | `session_input_tokens,omitempty` |
| `SessionOutputTokens *int` | `sessionOutputTokens,omitempty` | `session_output_tokens,omitempty` |
| `EstimatedCostUSD *float64` | `estimatedCostUSD,omitempty` | `estimated_cost_usd,omitempty` |
| `SessionDurationMS *int64` | `sessionDurationMs,omitempty` | `session_duration_ms,omitempty` |
| `CostSource string` | `costSource,omitempty` | `cost_source,omitempty` |

Update `(*PaneContextUsage).ToCLI()` to copy all six new fields.

Extend `@rk_pane_context_usage` pipe-delimited encoding additively from 7–9 segments to 7–15 segments (define `const MaxPaneContextUsageSegments = 15`):

```
0:used | 1:capacity | 2:tps | 3:observed_unix | 4:pid | 5:session_ref | 6:model
  [| 7:output [| 8:effort [| 9:turns | 10:session_in | 11:session_out | 12:est_cost_usd | 13:duration_ms | 14:cost_source]]]
```

Encoding & parsing rules:
- Existing `FormatPaneContextUsage(usedTokens, capacityTokens, outputTokens, tps, observedUnix, pid, sessionRef, model, effort...)` keeps its exact signature and output (7, 8, or 9 segments) — zero breaking changes for existing callers or tests.
- Add `PaneContextSession` struct (`Turns`, `InputTokens`, `OutputTokens`, `EstimatedCostUSD *float64`, `DurationMS int64`, `CostSource string`) and `FormatPaneContextUsageWithSession(usedTokens, capacityTokens, outputTokens int, tps float64, observedUnix int64, pid int, sessionRef, model, effort string, session *PaneContextSession) string`:
  - When `session == nil` or carries no positive totals and `EstimatedCostUSD == nil`, delegate directly to `FormatPaneContextUsage` (emitting 7–9 segments).
  - Otherwise, emit all 15 segments (padding `output` as `0` and `effort` as `""` when unset):
    - `turns`, `session_in`, `session_out`, `duration_ms` clamp negatives to `0`.
    - `est_cost_usd` encodes as `""` when `nil` (or negative/NaN/Inf), or as a rounded 4-decimal trimmed float (`math.Round(v*10000)/10000`, e.g. `0`, `0.64`, `0.0025`) when non-nil and `>= 0` so `$0.00` remains distinguishable from unknown (`nil`).
    - `cost_source` is sanitized via `SanitizeContextModel` (strips whitespace, control chars, and `|`).
- Update `parsePaneContextUsage(raw string, nowUnix int64)`:
  - Accept `len(parts) >= 7 && len(parts) <= MaxPaneContextUsageSegments`.
  - Legacy 7-, 8-, and 9-segment values parse identically with all session fields `nil` / `""`.
  - Optional segments 9..14:
    - `parts[9]` (`turns`): non-negative int; populate `Turns` when `> 0`.
    - `parts[10]` (`session_in`): non-negative int; populate `SessionInputTokens` when `> 0`.
    - `parts[11]` (`session_out`): non-negative int; populate `SessionOutputTokens` when `> 0`.
    - `parts[12]` (`est_cost_usd`): empty ⇒ `nil`; otherwise non-negative finite float64 (`!NaN && !Inf`) ⇒ populate `EstimatedCostUSD`.
    - `parts[13]` (`duration_ms`): non-negative int64; populate `SessionDurationMS` when `> 0`.
    - `parts[14]` (`cost_source`): empty or `SanitizeContextModel` clean token (`transcript` or `family_table`, rejected if malformed/dirty).
  - Any malformed extended segment rejects the option to `(nil, 0)` just like segments 0–8.

#### 2b. `daemon.ChatStatsWorker` (`app/backend/internal/daemon/chatstats.go`)

- In `executeJob`: convert `stats.Session` (when non-nil) into `*tmux.PaneContextSession` and call `tmux.FormatPaneContextUsageWithSession(...)` to stamp `@rk_pane_context_usage`.
- Update `hasMatchingContextUsageRef` and `preservedSameObservationTPS` to check `len(parts) < 7 || len(parts) > tmux.MaxPaneContextUsageSegments` (instead of hardcoded `9`) so ref matching and same-observation TPS preservation continue working across 7–15 segment values.

#### 2c. `GET /api/gig/quota` (`app/backend/api/gig_quota.go` + `app/backend/api/router.go`)

- Register `r.Get("/api/gig/quota", s.handleGetGigQuota)` alongside `/api/gig/clis/*` in `app/backend/api/router.go`.
- Response document shape (matching `GET /api/gig/presets` and `GET /api/gig/clis/status`):
  - When `gig` is not installed (`gigsettings.ErrNotInstalled`): HTTP 200 `{"installed":false}` via custom `MarshalJSON`.
  - When `gig` is installed: HTTP 200:
    ```json
    {
      "installed": true,
      "quotas": [
        {
          "cli": "codex",
          "available": true,
          "windows": [
            {
              "name": "primary",
              "used_percent": 12,
              "window_minutes": 10080,
              "reset_at": "2026-12-27T03:03:29Z"
            }
          ],
          "reset_at": "2026-12-27T03:03:29Z",
          "note": "plan: self_serve_business_prolite"
        }
      ],
      "warnings": []
    }
    ```
  - Other `gig` errors delegate to `s.writeGigError(w, err)`.

#### 2d. Fake `gig` Test Fixtures (`app/backend/internal/testutil/gig.go`, `app/backend/internal/gigfacts/testdata/gig`)

- Extend `testutil.GigChatStats` with optional `Session *gigfacts.ChatSessionStats` (serialized as `"session"` when non-nil).
- Extend `testutil.GigFake` and `testdata/gig` to handle `gig quota --json` with scripted `Quota []gigfacts.QuotaRow`, `QuotaWarnings []string`, `QuotaExit int`, and `QuotaStderr string`.

### 3. Frontend: Cumulative Session Display & Local Quota Indicator

#### 3a. Types & API Client (`app/frontend/src/types.ts`, `app/frontend/src/api/client.ts`)

- Extend `PaneContextUsage` in `app/frontend/src/types.ts` with optional fields:
  ```ts
  turns?: number;
  sessionInputTokens?: number;
  sessionOutputTokens?: number;
  estimatedCostUSD?: number;
  sessionDurationMs?: number;
  costSource?: string;
  ```
- Add `GigQuotaWindow`, `GigQuotaRow`, `GigQuotaDocument` types and `getGigQuota(): Promise<GigQuotaDocument>` calling `gigRequest("/api/gig/quota")` in `app/frontend/src/api/client.ts`.

#### 3b. Shared Formatting Helpers (`app/frontend/src/lib/quota-format.ts`)

- `formatSessionCost(usd: number, costSource?: string): string`:
  - Exact prefix `$` when `costSource === "transcript"`, approximate prefix `~` + `$` (`~$`) otherwise.
  - `usd === 0` → `$0.00` / `~$0.00`; `0 < usd < 0.005` → `<$0.01` / `~<$0.01`; otherwise 2 decimal places (e.g. `~$0.64`, `$12.40`).
- `formatSessionDuration(durationMs: number): string`:
  - `< 60_000` → `${Math.round(ms / 1000)}s`; `< 3_600_000` → `${Math.round(ms / 60_000)}m`; else `${h}h ${m}m` (omitting `0m` when whole hours).
- `formatQuotaWindowDuration(minutes?: number): string | undefined`:
  - `>= 1440 && minutes % 1440 === 0` → `${minutes / 1440}d` (e.g. `10080` → `7d`); `>= 60 && minutes % 60 === 0` → `${minutes / 60}h` (e.g. `300` → `5h`); `> 0` → `${minutes}m`; otherwise `undefined`.
- `formatQuotaReset(resetAt?: string, nowMs?: number): { label: string; title: string } | undefined`:
  - Parses RFC3339 `resetAt`; returns concise `resets in <dur>` (e.g. `resets in 5d`, `resets in 4h`, `resets in 20m`, `resets soon` when `< 1m` or past) with full locale/ISO timestamp in `title`.
- `quotaPercentColor(usedPercent: number): string`:
  - Uses `CONTEXT_HIGH_PERCENT` (85 → `text-signal-red`), `CONTEXT_WARN_PERCENT` (70 → `text-signal-yellow`), else `text-text-primary`.

#### 3c. Pane Context Registers, Tooltip, Flyout & Agent Details Popover

- **`app/frontend/src/components/sidebar/registers.ts`**:
  - Extend `ContextParts` with optional `sessionText?: string` (e.g. `14 turns · ~$0.64`, singular `1 turn`, omitting absent parts), `turnsText?: string`, `sessionTokensText?: string` (`182k in / 19k out`), `sessionDurationText?: string` (`14m`), `costText?: string` (`~$0.64`), `costExact?: boolean`.
  - Append `sessionText` to `ContextParts.titleText` and `ContextParts.copyValue` when present so native hover tooltips (`tty-hdr-ctx-tokens`, PANE `ctx` row) automatically include cumulative session info while `getContextLine()` and the compact sidebar window row remain clean and unchanged.
- **`app/frontend/src/components/sidebar/row-flyout-card.tsx`**:
  - Immediately below `row-flyout-ctx`, when `contextParts.sessionText` is present, render `<ContinuationLine testid="row-flyout-ctx-session">{contextParts.sessionText}</ContinuationLine>`.
- **`app/frontend/src/components/sidebar/status-panel.tsx`**:
  - Pass `contextParts.sessionText` as a continuation line (`data-testid="register-context-session"`) on the `ctx` `CopyableRow` when present.
- **`app/frontend/src/components/minimal-terminal.tsx` (`AgentDetailsContent`)**:
  - Inside the `<dl>` rendered when the user opens `TtyUsagePopover` or the `TerminalHeading` CLI popover:
    - Render `Session` (`14 turns` or `14 turns · 14m`) when turns or duration are present.
    - Render `Session tokens` (`182k in / 19k out`) when `sessionInputTokens` or `sessionOutputTokens` are present.
    - Render `Cost` (when `costExact`) or `Est. cost` (`~$0.64`) when `estimatedCostUSD !== undefined`.
    - Lazily call `getGigQuota()` on popover mount (`AgentDetailsContent` only mounts while open inside `DetailsPopover`'s `{open && ...}`), backed by a short 30 s module-level TTL cache (plus a test reset helper) so rapid re-opens avoid redundant requests. When the pane's CLI (`win.agentProvider` / active pane's `agentProvider` / `agentSession` prefix) matches a `QuotaRow` with `available === true && windows.length > 0`, render a `Quota` `<dt>/<dd>` block (`data-testid="agent-details-quota"`) showing each window (`primary 12% (7d)`) and reset label (`resets in 5d`). Silently omit when unavailable or on error.

#### 3d. Settings → Agents → Agent CLIs Quota Indicator (`app/frontend/src/components/settings-agent-clis.tsx`)

- In `AgentClisSection.loadStatus`: fetch `getGigQuota()` concurrently with `getGigClisStatus()` (catching quota errors independently so a quota failure never blocks or errors out the CLIs list; refreshed whenever the user clicks `Refresh` or completes an install/upgrade).
- Inside each `agent-cli-row-${cli.name}` row, when the matching `QuotaRow` has `available === true && windows.length > 0`, render a compact quota indicator line (`data-testid="agent-cli-quota-${cli.name}"`):
  - Label `Quota:` followed by one compact badge per window: `<name> <pct>% [(<dur>)]` (e.g. `primary 12% (7d)`) with `quotaPercentColor`, followed by the reset label (`resets in 5d` with full timestamp `title`) and optional muted `row.note` (e.g. `plan: self_serve_business_prolite`).
  - CLIs with `available === false` render nothing extra (no noise).

### 4. Tests & PR Evidence Demo

- **Backend Go unit tests**:
  - `app/backend/internal/gigfacts/chat_test.go`: `ChatStats` decoding `session` (native `transcript`, `family_table`, `null` cost/source, unknown `cost_source` normalized to `nil`, absent `session`).
  - `app/backend/internal/gigfacts/quota_test.go`: `Quota` success (available + unavailable rows, nil `windows` normalized to `[]`, warnings), `ErrNotInstalled`, null result, non-zero exit.
  - `app/backend/internal/tmux/tmux_test.go`: `@rk_pane_context_usage` round-trips for 7-, 8-, 9-, and 15-segment values, `nil` vs `0.0` `EstimatedCostUSD`, negative/NaN/malformed segment rejection, `ToCLI()` snake_case projection.
  - `app/backend/internal/daemon/chatstats_test.go`: `ChatStatsWorker` stamping cumulative session segments and preserving TPS / ref-matching across 15-segment values.
  - `app/backend/api/gig_quota_test.go`: `GET /api/gig/quota` installed, not-installed (`{"installed":false}`), and error mapping.
- **Frontend unit tests**:
  - `app/frontend/src/api/client.test.ts`: `getGigQuota` installed & not-installed.
  - `app/frontend/src/lib/quota-format.test.ts`: cost, duration, window duration, reset time, and color-tier formatting.
  - `app/frontend/src/components/sidebar/registers.test.ts`, `row-flyout-card.test.tsx`, `status-panel.test.tsx`: `ContextParts` session fields and flyout/PANE continuation lines.
  - `app/frontend/src/components/minimal-terminal.test.tsx`: `AgentDetailsContent` session stats rows + lazy quota fetch/render + graceful omission on error/unavailable.
  - `app/frontend/src/components/settings-agent-clis.test.tsx`: quota indicator rendering, warn/high color tiers, unavailable omission, and independent error resilience.
- **Playwright E2E & Demo**:
  - Update `app/frontend/tests/e2e/_gig-stub.ts` to stub `GET /api/gig/quota`.
  - Add `app/frontend/tests/e2e/session-stats-quota.spec.ts` (with required JSDoc `Proves:` / `Steps:` intent comments, covering desktop 1280×800 and mobile 375×812).
  - Add `app/frontend/tests/demo/session-stats-quota.demo.ts` and generate Before/After evidence via `just demo session-stats-quota --before`.

## Affected Memory

- `hexokit/agent-state`: (modify) Document additive `ChatSessionStats` decoding in `gigfacts.ChatStats`, the extended 7–15-segment `@rk_pane_context_usage` option format and `PaneContextUsage`/`CLIContextUsage` fields, and `daemon.ChatStatsWorker` session-stats stamping.
- `hexokit/api-and-sockets`: (modify) Document `GET /api/gig/quota` endpoint, `gigfacts.Quota` wrapper, and `getGigQuota` frontend API client function.
- `hexokit/ui/dialogs-and-state`: (modify) Document local non-secret quota window badges inside Settings → Agents → Agent CLIs rows.
- `hexokit/ui/top-bar`: (modify) Document cumulative session stats (turns, duration, session tokens, cost) and lazy on-open CLI quota rows in `AgentDetailsContent` (`TtyUsagePopover` / `TerminalHeading`).
- `hexokit/ui/status-signals`: (modify) Document the `ctx` cumulative session continuation line (`14 turns · ~$0.64`) on `WindowFlyoutContent` and the PANE `status-panel`.

## Impact

- **Backend**:
  - `app/backend/internal/gigfacts/chat.go`, `chat_test.go`
  - `app/backend/internal/gigfacts/quota.go`, `quota_test.go` (new)
  - `app/backend/internal/gigfacts/testdata/gig`
  - `app/backend/internal/testutil/gig.go`
  - `app/backend/internal/tmux/tmux.go`, `tmux_test.go`
  - `app/backend/internal/daemon/chatstats.go`, `chatstats_test.go`
  - `app/backend/api/gig_quota.go`, `gig_quota_test.go` (new)
  - `app/backend/api/router.go`
- **Frontend**:
  - `app/frontend/src/types.ts`
  - `app/frontend/src/api/client.ts`, `client.test.ts`
  - `app/frontend/src/lib/quota-format.ts`, `quota-format.test.ts` (new)
  - `app/frontend/src/components/sidebar/registers.ts`, `registers.test.ts`
  - `app/frontend/src/components/sidebar/row-flyout-card.tsx`, `row-flyout-card.test.tsx`
  - `app/frontend/src/components/sidebar/status-panel.tsx`, `status-panel.test.tsx`
  - `app/frontend/src/components/minimal-terminal.tsx`, `minimal-terminal.test.tsx`
  - `app/frontend/src/components/settings-agent-clis.tsx`, `settings-agent-clis.test.tsx`
  - `app/frontend/src/components/settings-agent-presets.test.tsx`, `settings-agents-panel.test.tsx`, `settings-dialog.test.tsx` (mock `getGigQuota` alongside `getGigClisStatus`)
- **E2E & Demo**:
  - `app/frontend/tests/e2e/_gig-stub.ts`
  - `app/frontend/tests/e2e/session-stats-quota.spec.ts` (new)
  - `app/frontend/tests/demo/session-stats-quota.demo.ts` (new)

## Open Questions

None — all contracts are verified against `gig v0.7.0` and bound by the H3 Brief, Decisions, and Rules in `fab/plans/sahil/26-12-21-hexokit-gig-v07-adoption.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extend `@rk_pane_context_usage` additively with optional segments 9–14 (`turns`, `session_in`, `session_out`, `est_cost_usd`, `duration_ms`, `cost_source`) while keeping 7–9-segment values 100% backward-compatible | Directly required by H3 Brief and Constitution II; matches the existing pipe-delimited extension pattern used when segments 7 (`output`) and 8 (`effort`) were added | S:90 R:90 A:95 D:90 |
| 2 | Certain | Return `{"installed":false}` (HTTP 200) from `GET /api/gig/quota` when `gig` is absent, and `{"installed":true,"quotas":[...],"warnings":[...]}` when installed | Directly mirrors `GET /api/gig/presets` and `GET /api/gig/clis/status` (H2) and honours Constitution IX (`GET` for reads) | S:90 R:95 A:95 D:95 |
| 3 | Certain | Define a closed-set `ChatCostSource` type (`transcript`, `family_table`) with `ParseChatCostSource`, normalizing unknown future values to `nil` | Matches `fab/project/code-quality.md` closed-set Go rule and live `gig chat stats --help` contract while staying forward-compatible | S:85 R:95 A:95 D:90 |
| 4 | Certain | Fetch `GET /api/gig/quota` lazily on `AgentDetailsContent` popover open (with a 30 s module-level TTL cache) and concurrently with `getGigClisStatus` in `AgentClisSection`, never on SSE derive ticks or at rest | Honours Constitution III (zero hot-path `gig` calls), avoids polling anti-pattern, and satisfies H3 Brief's Settings → Agents + optional pane context popover quota display | S:85 R:90 A:90 D:80 |
| 5 | Certain | Render cumulative session summary (`14 turns · ~$0.64`) on a continuation line under `ctx` in the row-hover flyout and PANE panel, and as structured `<dl>` rows in `AgentDetailsContent`, keeping the compact sidebar window row untouched | Matches H3 Brief ("keeping the compact sidebar badge clean") and existing `ContinuationLine` / `CopyableRow` continuation idiom in `row-flyout-card.tsx` and `status-panel.tsx` | S:85 R:90 A:90 D:80 |
| 6 | Certain | Include `sessionDurationMs` and `costSource` alongside `turns`, `sessionInputTokens`, `sessionOutputTokens`, and `estimatedCostUSD` on `PaneContextUsage` / `CLIContextUsage` so the UI can show session duration and distinguish exact (`$`) vs estimated (`~$`) cost | Plan Steps table explicitly cites "session turns/tokens/duration/cost on ChatStatsResult & pane context tooltip/flyout"; additive optional fields have zero backward-compat cost | S:85 R:90 A:90 D:85 |

6 assumptions (6 certain, 0 confident, 0 tentative, 0 unresolved).
