# Plan: Cumulative Session Stats & Local Non-Secret gig Quota (H3)

**Change**: 261221-4pzi-session-stats-and-gig-quota
**Intake**: `intake.md`

## Requirements

### Backend: `gigfacts` Cumulative Session Stats & Local Quota

#### R1: Decode `ChatSessionStats` on `gigfacts.ChatStatsResult`
`gigfacts.ChatStatsResult` (`app/backend/internal/gigfacts/chat.go`) MUST decode the additive `session` object from `gig chat stats <cli>:<id> --json` into `Session *ChatSessionStats` (`turns`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`, `duration_ms`, `estimated_cost_usd`, `cost_source`). `cost_source` SHALL use a named closed-set type `ChatCostSource` (`transcript`, `family_table`) with `ParseChatCostSource`; unknown non-empty `cost_source` values MUST normalize to `nil` without failing the stats decode, and payloads omitting `session` MUST continue to decode cleanly.

- **GIVEN** `gig chat stats claude:abc --json` returns a schema-1 result with a `session` object (`turns: 14`, `input_tokens: 182400`, `output_tokens: 19320`, `cache_read_tokens: 140000`, `cache_write_tokens: 12000`, `duration_ms: 842000`, `estimated_cost_usd: 0.64`, `cost_source: "transcript"`)
- **WHEN** `gigfacts.ChatStats(ctx, "claude:abc")` runs
- **THEN** `res.Session` is populated with all fields and `*res.Session.CostSource == gigfacts.ChatCostSourceTranscript`
- **AND** when `session` is absent or `estimated_cost_usd`/`cost_source` is `null` or `cost_source` is an unrecognized future token, `ChatStats` succeeds without error and leaves the missing/unknown optional pointer `nil`.

#### R2: Wrap `gig quota --json` in `gigfacts.Quota`
`gigfacts.Quota(ctx)` (`app/backend/internal/gigfacts/quota.go`) MUST invoke `gig quota --json` via `gigsettings.ReadJSON` with a bounded timeout (`QuotaTimeout = gigsettings.RefreshTimeout`), return `([]QuotaRow, []string, error)` where every `QuotaRow.Windows` slice is non-nil (`[]QuotaWindow{}` when absent), return `*gigsettings.UnavailableError` if `result` is JSON `null`, and propagate `gigsettings.ErrNotInstalled` when `gig` is not installed.

- **GIVEN** `gig quota --json` returns rows for installed/known CLIs (e.g. `codex` with `available: true` and one `primary` window, `claude` with `available: false` and `windows: []`)
- **WHEN** `gigfacts.Quota(ctx)` runs
- **THEN** it returns all decoded `QuotaRow` entries with non-nil `Windows` slices plus any deduplicated envelope warnings
- **AND** when `gig` is missing on `PATH`, it returns `gigsettings.ErrNotInstalled`.

### Backend: `@rk_pane_context_usage`, `ChatStatsWorker`, and HTTP API

#### R3: Backward-compatible `@rk_pane_context_usage` & `PaneContextUsage` / `CLIContextUsage`
`tmux.PaneContextUsage` and `tmux.CLIContextUsage` (`app/backend/internal/tmux/tmux.go`) MUST add optional `Turns *int`, `SessionInputTokens *int`, `SessionOutputTokens *int`, `EstimatedCostUSD *float64`, `SessionDurationMS *int64`, and `CostSource string` fields (camelCase JSON on `PaneContextUsage`: `turns`, `sessionInputTokens`, `sessionOutputTokens`, `estimatedCostUSD`, `sessionDurationMs`, `costSource`; snake_case JSON on `CLIContextUsage`, projected by `ToCLI()`). `@rk_pane_context_usage` MUST extend additively up to `MaxPaneContextUsageSegments = 15` (`used|capacity|tps|observed_unix|pid|session_ref|model[|output[|effort[|turns|session_in|session_out|est_cost_usd|duration_ms|cost_source]]]`). Existing `FormatPaneContextUsage` MUST retain its exact signature and 7–9 segment output; `FormatPaneContextUsageWithSession` SHALL emit 15 segments when session data is present (encoding `nil` cost as `""` and `0.0` cost as `"0"`, rounding cost to 4 decimals, sanitizing `cost_source`) and delegate to `FormatPaneContextUsage` when session data is empty/nil. `parsePaneContextUsage` MUST accept legacy 7-, 8-, and 9-segment values identically and reject malformed extended segments (negative values, NaN/Inf, dirty `cost_source`, or `> 15` segments) to `(nil, 0)`.

- **GIVEN** a legacy 7-, 8-, or 9-segment `@rk_pane_context_usage` string
- **WHEN** `parsePaneContextUsage` parses it
- **THEN** it produces the identical `PaneContextUsage` as before with all six session fields `nil`/`""`.
- **GIVEN** a 15-segment string formatted by `FormatPaneContextUsageWithSession` carrying `Turns: 14`, `InputTokens: 182400`, `OutputTokens: 19320`, `EstimatedCostUSD: 0.64` (or `0.0` or `nil`), `DurationMS: 842000`, `CostSource: "family_table"`
- **WHEN** `parsePaneContextUsage` parses it and `ToCLI()` projects it
- **THEN** every field round-trips accurately, `nil` vs `0.0` `EstimatedCostUSD` remain distinct, and any malformed extended segment returns `(nil, 0)`.

#### R4: Forward cumulative session stats in `daemon.ChatStatsWorker`
`daemon.ChatStatsWorker.executeJob` (`app/backend/internal/daemon/chatstats.go`) MUST forward `stats.Session` into `tmux.FormatPaneContextUsageWithSession` when stamping `@rk_pane_context_usage`. `hasMatchingContextUsageRef` and `preservedSameObservationTPS` MUST accept values up to `tmux.MaxPaneContextUsageSegments` (instead of hardcoded `9`) so session-ref matching and same-observation TPS preservation continue to function on extended 15-segment values.

- **GIVEN** `ChatStatsFn` returns a `ChatStatsResult` containing `Session` totals
- **WHEN** `ChatStatsWorker` executes the job for an idle/waiting pane
- **THEN** `@rk_pane_context_usage` is stamped with the 15-segment value encoding both turn window occupancy and cumulative session stats
- **AND** subsequent repeat observations of the same `(observed_unix, pid, ref)` preserve prior TPS and match the existing ref without re-querying `gig`.

#### R5: Serve local non-secret quota on `GET /api/gig/quota`
`GET /api/gig/quota` (`app/backend/api/gig_quota.go`, registered in `app/backend/api/router.go`) MUST call `gigfacts.Quota(r.Context())` and return HTTP 200 `{"installed":true,"quotas":[...],"warnings":[...]}` on success, HTTP 200 `{"installed":false}` when `gig` is absent (`gigsettings.ErrNotInstalled`), and delegate other errors to `s.writeGigError`. The endpoint MUST be read-only `GET` (Constitution IX) and NEVER expose credentials or invoke `gig` on SSE derive ticks (Constitution I & III).

- **GIVEN** `gig` is installed and `gig quota --json` returns quota rows
- **WHEN** a client requests `GET /api/gig/quota`
- **THEN** the server responds HTTP 200 with `{"installed":true,"quotas":[...],"warnings":[...]}`.
- **GIVEN** `gig` is not installed on `PATH`
- **WHEN** a client requests `GET /api/gig/quota`
- **THEN** the server responds HTTP 200 with `{"installed":false}`.

### Frontend: Session Stats & Local Quota Display

#### R6: Frontend types, `getGigQuota`, and shared session/quota formatters
`app/frontend/src/types.ts` MUST extend `PaneContextUsage` with optional `turns`, `sessionInputTokens`, `sessionOutputTokens`, `estimatedCostUSD`, `sessionDurationMs`, and `costSource`. `app/frontend/src/api/client.ts` MUST export `GigQuotaWindow`, `GigQuotaRow`, `GigQuotaDocument`, and `getGigQuota()` calling `gigRequest("/api/gig/quota")`. `app/frontend/src/lib/quota-format.ts` MUST provide pure, unit-tested formatters for session cost (`$0.64` for `transcript`, `~$0.64` otherwise, `<$0.01` / `~<$0.01` for `0 < usd < 0.005`), turns (`1 turn` vs `14 turns`), session duration (`45s`, `14m`, `1h 24m`), quota window duration (`10080` → `7d`, `1440` → `1d`, `300` → `5h`, `45` → `45m`), quota reset label (`resets in 5d` / `resets soon` + full timestamp `title`), and quota percent color tier (`>= 85` `text-signal-red`, `>= 70` `text-signal-yellow`, else `text-text-primary`).

- **GIVEN** session cost `0.64` with `costSource: "family_table"` vs `"transcript"` and tiny cost `0.002`
- **WHEN** `formatSessionCost` runs
- **THEN** it returns `"~$0.64"`, `"$0.64"`, and `"~<$0.01"` respectively.
- **GIVEN** a quota window with `window_minutes: 10080` and a future `reset_at` ISO string
- **WHEN** `formatQuotaWindowDuration` and `formatQuotaReset` run
- **THEN** they return `"7d"` and a concise relative reset label paired with a full timestamp title.

#### R7: Surface cumulative session stats & lazy CLI quota on pane context details
`getContextParts` (`app/frontend/src/components/sidebar/registers.ts`) MUST compute optional `sessionText` (e.g. `14 turns · ~$0.64`), `turnsText`, `sessionTokensText` (`182k in / 19k out`), `sessionDurationText`, `costText`, and `costExact`, appending `sessionText` to `titleText` and `copyValue` while keeping `getContextLine()` and the compact sidebar window row unchanged. `WindowFlyoutContent` (`app/frontend/src/components/sidebar/row-flyout-card.tsx`) MUST render `<ContinuationLine testid="row-flyout-ctx-session">{contextParts.sessionText}</ContinuationLine>` beneath `row-flyout-ctx` when `sessionText` is present. `status-panel.tsx` MUST render `contextParts.sessionText` as a continuation line (`data-testid="register-context-session"`) on the `ctx` `CopyableRow` when present. `AgentDetailsContent` (`app/frontend/src/components/minimal-terminal.tsx`) MUST render `Session`, `Session tokens`, and `Cost`/`Est. cost` `<dl>` rows when present, and MUST lazily fetch `getGigQuota()` on popover open (with a 30 s module-level TTL cache + test reset export, never fetched while closed or on SSE ticks) to render a `Quota` row (`data-testid="agent-details-quota"`) when the pane's CLI reports `available: true` with non-empty windows, silently omitting it on error or `available: false`.

- **GIVEN** a pane window whose `contextUsage` includes `turns: 14`, `sessionInputTokens: 182400`, `sessionOutputTokens: 19320`, `estimatedCostUSD: 0.64`, `sessionDurationMs: 842000`, `costSource: "family_table"`
- **WHEN** the user hovers the sidebar row (opening the flyout card), views the PANE panel, or opens the `TtyUsagePopover` (`AgentDetailsContent`)
- **THEN** the flyout and PANE panel display `14 turns · ~$0.64` beneath `ctx`, the `AgentDetailsContent` popover displays `Session` (`14 turns · 14m`), `Session tokens` (`182k in / 19k out`), and `Est. cost` (`~$0.64`), and the compact sidebar row badge remains untouched.
- **GIVEN** the same pane belongs to `codex` and `GET /api/gig/quota` reports `available: true` with `primary` `12%` (`10080m`)
- **WHEN** the user opens `AgentDetailsContent`
- **THEN** `getGigQuota()` is invoked lazily on open and the popover renders `Quota` with `primary 12% (7d)` and its reset time.

#### R8: Display local quota windows in Settings → Agents → Agent CLIs
`AgentClisSection` (`app/frontend/src/components/settings-agent-clis.tsx`) MUST fetch `getGigQuota()` concurrently with `getGigClisStatus()` in `loadStatus` (catching quota errors independently so a quota failure never blocks rendering the CLI rows). For each CLI row whose matching `QuotaRow` has `available === true && windows.length > 0`, it MUST render a compact quota block (`data-testid="agent-cli-quota-${cli.name}"`) displaying each window (`<name> <pct>% [(<dur>)]`) with warn/high color tiering, reset time with full timestamp `title`, and optional muted `note`. CLIs with `available === false` MUST render no quota line.

- **GIVEN** Settings → Agents → Agent CLIs loads with `codex` reporting `available: true` (`primary`, `used_percent: 12`, `window_minutes: 10080`, `reset_at`, `note: "plan: pro"`) and `claude` reporting `available: false`
- **WHEN** `AgentClisSection` renders on desktop or mobile
- **THEN** `agent-cli-quota-codex` shows `primary 12% (7d)`, reset label, and plan note, while `agent-cli-row-claude` shows no quota block
- **AND** if `getGigQuota()` rejects, the CLI list still renders cleanly without an error alert.

### Verification, Fixtures & PR Evidence

#### R9: Fixtures, Unit Tests, Playwright E2E, and PR Evidence Demo
`app/backend/internal/testutil/gig.go` and `app/backend/internal/gigfacts/testdata/gig` MUST support scripting `ChatStats.Session` and `gig quota --json`. `app/frontend/tests/e2e/_gig-stub.ts` MUST stub `GET /api/gig/quota`. Go unit tests, Vitest unit tests, Playwright E2E tests (`app/frontend/tests/e2e/session-stats-quota.spec.ts` covering desktop 1280×800 and mobile 375×812 with required JSDoc `Proves:` / `Steps:` intent comments per Constitution § Test Intent Comments), and a web demo spec (`app/frontend/tests/demo/session-stats-quota.demo.ts`) MUST cover all added behaviors without touching live daemons or real user configs.

- **GIVEN** `just lint`, `just test-backend`, `just test-frontend`, `just test-e2e "session-stats-quota"`, and `just build` run on the worktree
- **WHEN** every suite completes
- **THEN** all linters, unit tests, E2E specs (desktop + mobile), and production build pass with zero regressions.

### Non-Goals

- No new top-level web routes or second settings surface (Constitution IV).
- No HTTP `PUT`, `PATCH`, or `DELETE` endpoints (Constitution IX).
- No client-side `setInterval` polling for quota or session stats (Code Quality § Anti-Patterns).
- No credential reads, secret echoing, or provider HTTP API calls for quota (Constitution I).
- No edits to `gig` or `fab-kit`.

### Design Decisions

#### Additive 15-segment `@rk_pane_context_usage` pipe schema
**Decision**: Append optional segments 9–14 (`turns|session_in|session_out|est_cost_usd|duration_ms|cost_source`) to `@rk_pane_context_usage` via `FormatPaneContextUsageWithSession`, leaving `FormatPaneContextUsage` (7–9 segments) and legacy parsing untouched.
**Why**: Preserves 100% wire compatibility with existing 7–9-segment pane options, reuses `daemon.ChatStatsWorker`'s existing single `gig chat stats` call over warm `gig serve --stdio` pipes (Constitution III), and keeps pane state durable in tmux (Constitution II).
**Rejected**: Adding a separate `@rk_pane_session_stats` tmux option (doubles tmux option reads/writes and lifecycle clears across hooks, `parsePanes`, and `ChatStatsWorker` for data that shares the exact same observation lifecycle and PID/session reconciliation).
*Introduced by*: 261221-4pzi-session-stats-and-gig-quota

#### On-demand `GET /api/gig/quota` with lazy popover TTL cache
**Decision**: Serve `gig quota --json` on `GET /api/gig/quota` (returning `{"installed":false}` when `gig` is absent) and fetch it strictly on demand in `AgentClisSection` (concurrent with `getGigClisStatus`, error-isolated) and inside `AgentDetailsContent` when the user opens the popover (behind a 30 s module-level TTL cache).
**Why**: Keeps hook fires and SSE derive ticks free of `gig` calls (Constitution III), avoids client-side polling, and matches the exact document convention of `GET /api/gig/presets` and `GET /api/gig/clis/status`.
**Rejected**: Polling `gig quota` inside the daemon SSE loop and broadcasting quota on `/ws/state` (violates Constitution III's hot-path rule and adds periodic subprocess churn even when no user is looking at quota).
*Introduced by*: 261221-4pzi-session-stats-and-gig-quota

## Tasks

### Phase 1: Backend `gigfacts` & Fake `gig` Fixtures

- [x] T001 Add `ChatCostSource`, `ParseChatCostSource`, and `ChatSessionStats` onto `ChatStatsResult` in `app/backend/internal/gigfacts/chat.go` and unit tests in `app/backend/internal/gigfacts/chat_test.go` <!-- R1 -->
- [x] T002 [P] Implement `gigfacts.Quota(ctx)` (`QuotaTimeout`, `QuotaWindow`, `QuotaRow`) in `app/backend/internal/gigfacts/quota.go` and unit tests in `app/backend/internal/gigfacts/quota_test.go` <!-- R2 -->
- [x] T003 [P] Extend fake `gig` fixtures in `app/backend/internal/testutil/gig.go` and `app/backend/internal/gigfacts/testdata/gig` to support `ChatStats.Session` and `gig quota --json` <!-- R9 -->

### Phase 2: Backend `@rk_pane_context_usage`, `ChatStatsWorker`, and `GET /api/gig/quota`

- [x] T004 Extend `PaneContextUsage`, `CLIContextUsage`, `ToCLI()`, `FormatPaneContextUsageWithSession`, `MaxPaneContextUsageSegments`, and `parsePaneContextUsage` in `app/backend/internal/tmux/tmux.go` with round-trip and backward-compatibility tests in `app/backend/internal/tmux/tmux_test.go` <!-- R3 -->
- [x] T005 Update `daemon.ChatStatsWorker` (`executeJob`, `hasMatchingContextUsageRef`, `preservedSameObservationTPS`) in `app/backend/internal/daemon/chatstats.go` to forward `stats.Session` and support up to `MaxPaneContextUsageSegments`, with unit tests in `app/backend/internal/daemon/chatstats_test.go` <!-- R4 -->
- [x] T006 [P] Add `GET /api/gig/quota` handler in `app/backend/api/gig_quota.go`, register it in `app/backend/api/router.go`, and add handler tests in `app/backend/api/gig_quota_test.go` <!-- R5 -->

### Phase 3: Frontend Types, Formatters, Pane Context UI & Settings Quota UI

- [x] T007 Extend `PaneContextUsage` in `app/frontend/src/types.ts`, add `GigQuota*` types + `getGigQuota()` in `app/frontend/src/api/client.ts` (and `client.test.ts`), and implement pure session/quota formatters in `app/frontend/src/lib/quota-format.ts` (with `quota-format.test.ts`) <!-- R6 -->
- [x] T008 Extend `getContextParts` in `app/frontend/src/components/sidebar/registers.ts` (`registers.test.ts`), add session continuation lines in `app/frontend/src/components/sidebar/row-flyout-card.tsx` (`row-flyout-card.test.tsx`) and `app/frontend/src/components/sidebar/status-panel.tsx` (`status-panel.test.tsx`), and add session rows + lazy cached CLI quota row in `AgentDetailsContent` in `app/frontend/src/components/minimal-terminal.tsx` (`minimal-terminal.test.tsx`) <!-- R7 -->
- [x] T009 [P] Wire concurrent error-isolated `getGigQuota()` fetch and per-CLI local quota window indicator into `app/frontend/src/components/settings-agent-clis.tsx` (`settings-agent-clis.test.tsx`), and update existing mocks in `settings-agent-presets.test.tsx`, `settings-agents-panel.test.tsx`, and `settings-dialog.test.tsx` <!-- R8 -->

### Phase 4: E2E Stub, Playwright E2E, Demo Spec & Full Verification

- [x] T010 Extend `app/frontend/tests/e2e/_gig-stub.ts` with `GET /api/gig/quota` stubbing, add desktop + mobile Playwright E2E spec `app/frontend/tests/e2e/session-stats-quota.spec.ts` (with required JSDoc `Proves:`/`Steps:` comments) and web demo spec `app/frontend/tests/demo/session-stats-quota.demo.ts`, then run `just lint`, `just test-backend`, `just test-frontend`, `just test-e2e "session-stats-quota"`, and `just build` <!-- R9 -->

## Execution Order

- T003 unblocks fake-gig tests in T001, T002, and T006 (can be written alongside T001/T002).
- T001 and T004 block T005.
- T002 blocks T006.
- T007 blocks T008 and T009; T008 and T009 can run in parallel.
- T006, T008, and T009 block T010.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `gigfacts.ChatStats` decodes `ChatSessionStats` (all 8 fields) with closed-set `ChatCostSource` (`ParseChatCostSource`), normalizes unknown `cost_source` to `nil`, and handles absent `session` cleanly
- [x] A-002 R2: `gigfacts.Quota(ctx)` wraps `gig quota --json` with bounded `QuotaTimeout`, guarantees non-nil `Windows` slices, rejects null `result` with `*gigsettings.UnavailableError`, and preserves `gigsettings.ErrNotInstalled`
- [x] A-003 R3: `tmux.PaneContextUsage`, `tmux.CLIContextUsage` (`ToCLI()`), `FormatPaneContextUsageWithSession`, and `parsePaneContextUsage` round-trip all six additive session fields via 15-segment `@rk_pane_context_usage` while keeping legacy 7-, 8-, and 9-segment values 100% backward-compatible
- [x] A-004 R4: `daemon.ChatStatsWorker` stamps cumulative session fields into `@rk_pane_context_usage` and preserves ref-matching and same-observation TPS across 7–15 segment values
- [x] A-005 R5: `GET /api/gig/quota` is registered on the chi router, returns `{"installed":true,"quotas":[...],"warnings":[...]}` when installed and `{"installed":false}` (HTTP 200) when `gig` is absent, and delegates errors through `writeGigError`
- [x] A-006 R6: `types.ts`, `client.ts` (`getGigQuota`), and `src/lib/quota-format.ts` accurately format exact (`$`) vs estimated (`~$`) cost, singular/plural turns, session duration, quota window durations, reset labels with timestamp titles, and warn/high color tiers
- [x] A-007 R7: `getContextParts`, `WindowFlyoutContent` (`row-flyout-ctx-session`), PANE `status-panel` (`register-context-session`), and `AgentDetailsContent` display cumulative session stats and lazy on-open CLI quota (30 s TTL cache) without altering the compact sidebar window row
- [x] A-008 R8: `Settings → Agents → Agent CLIs` (`settings-agent-clis.tsx`) fetches `getGigQuota()` concurrently, renders `agent-cli-quota-<cli>` for CLIs with `available: true` and non-empty windows, omits it for `available: false`, and still renders CLIs cleanly if quota fails

### Behavioral Correctness

- [x] A-009 R3: Existing `FormatPaneContextUsage` callers and legacy 7–9-segment `@rk_pane_context_usage` strings behave identically with zero regressions in existing tests
- [x] A-010 R7: `AgentDetailsContent` triggers zero `getGigQuota()` calls while closed or during SSE renders, and fetches only when the popover opens

### Scenario Coverage

- [x] A-011 R9: Backend Go unit tests (`chat_test.go`, `quota_test.go`, `tmux_test.go`, `chatstats_test.go`, `gig_quota_test.go`) pass under `just test-backend`
- [x] A-012 R9: Frontend Vitest unit tests (`client.test.ts`, `quota-format.test.ts`, `registers.test.ts`, `row-flyout-card.test.tsx`, `status-panel.test.tsx`, `minimal-terminal.test.tsx`, `settings-agent-clis.test.tsx`, and existing settings suites) pass under `just test-frontend`
- [x] A-013 R9: Playwright E2E spec `app/frontend/tests/e2e/session-stats-quota.spec.ts` passes on both desktop (1280×800) and mobile (375×812) with compliant JSDoc `Proves:`/`Steps:` intent comments, and `app/frontend/tests/demo/session-stats-quota.demo.ts` exists and runs cleanly on the throwaway rig

### Edge Cases & Error Handling

- [x] A-014 R3: `parsePaneContextUsage` distinguishes `EstimatedCostUSD == nil` (`""`) from `0.0` (`"0"`) and rejects negative numbers, NaN/Inf, dirty `cost_source`, and `> 15` segments
- [x] A-015 R8: Quota fetch errors or `{"installed":false}` degrade silently in both `AgentClisSection` and `AgentDetailsContent` without breaking the surrounding UI

### Code Quality

- [x] A-016 Pattern consistency: New Go and TypeScript code follows surrounding naming, error handling, and component patterns (`gig_clis.go`, `clis.go`, `settings-agent-clis.tsx`, `minimal-terminal.tsx`)
- [x] A-017 No unnecessary duplication: Shared formatting logic lives once in `src/lib/quota-format.ts`, and backend subprocess execution goes exclusively through `gigsettings.ReadJSON`
- [x] A-018 Go closed-set enum & lint hygiene: `ChatCostSource` has constants + `ParseChatCostSource`, and `just lint` passes with zero warnings
- [x] A-019 No hot-path `gig` calls or client polling: Zero `gig` invocations in hooks or SSE derive ticks; zero `setInterval` fetch loops in frontend
- [x] A-020 Build verification: `just build` succeeds cleanly

### Security

- [x] A-021 R2: `gigfacts.Quota` and `GET /api/gig/quota` use explicit argv slices with bounded `context.WithTimeout` via `gigsettings.ReadJSON` and never read, store, or echo credentials or secrets

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/frontend/src/components/sidebar/registers.ts:206-210` — inline `percentColor` threshold ladder (`CONTEXT_HIGH_PERCENT`/`CONTEXT_WARN_PERCENT`) can be replaced with `quotaPercentColor(pct)` from `src/lib/quota-format.ts`

## Deferred Findings

- should-fix — `app/frontend/src/components/minimal-terminal.tsx:112-125` — In `AgentDetailsContent`, if the popover mounts while `cliName` is empty (leaving `quotaDoc` null) and `cliName` later populates while `cachedQuota` is already fresh, `useEffect` returns early on `readFreshCachedQuota()` without calling `setQuotaDoc(fresh)`. Syncing `setQuotaDoc(fresh)` before returning closes this edge case.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `MaxPaneContextUsageSegments = 15` with optional segments 9–14 appended via `FormatPaneContextUsageWithSession` | Directly specified in intake § 2a; preserves full backward compatibility for existing 7–9-segment callers and tests | S:95 R:90 A:95 D:95 |
| 2 | Certain | Place `gigfacts.Quota` in `internal/gigfacts/quota.go` and `GET /api/gig/quota` in `api/gig_quota.go` with `{"installed":false}` when `gig` is absent | Mirrors H2's `internal/gigfacts/clis.go` + `api/gig_clis.go` domain-file split and `api-and-sockets` conventions | S:95 R:95 A:95 D:95 |
| 3 | Certain | Centralize cost, duration, and quota window/reset formatters in `app/frontend/src/lib/quota-format.ts` | Shared across `registers.ts`, `minimal-terminal.tsx`, and `settings-agent-clis.tsx` to avoid duplicated formatting logic | S:90 R:95 A:95 D:90 |
| 4 | Certain | Cache `getGigQuota()` for 30 s at module scope inside `minimal-terminal.tsx` (with a test reset helper) and fetch only on `AgentDetailsContent` mount | Prevents redundant `gig quota` runs when reopening a pane popover while guaranteeing zero calls at rest or on SSE ticks | S:85 R:95 A:90 D:85 |

4 assumptions (4 certain, 0 confident, 0 tentative).
