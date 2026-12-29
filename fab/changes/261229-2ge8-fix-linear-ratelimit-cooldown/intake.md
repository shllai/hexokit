# Intake: Fix Linear RateLimitGovernor 1-Hour Stale-Cache Lockout

**Change**: 261229-2ge8-fix-linear-ratelimit-cooldown
**Created**: 2026-12-29

## Origin

One-shot `/fab-proceed` request to fix a live-verified regression introduced in #1568 (`261229-ylhc-linear-rationing-oauth`):

> Fix the Linear RateLimitGovernor 1-hour stale-cache lockout bug introduced in #1568 (PR targeting main; mock-server unit tests only, do NOT hit live Linear API).
>
> ## Root Cause (verified live)
> 1. Linear's `X-RateLimit-Requests-Reset` is a leaky-bucket full-refill timestamp (~60 min in the future), NOT retry time (Linear refills ~41 reqs/min continuously). In `app/backend/internal/linear/ratelimit.go`, `choosePauseUntil()` blindly sets `PausedUntil = resetAt`, locking the daemon's `HostCache` into stale mode for a full hour after a single 429 even when hundreds of requests have already refilled.
> 2. A healthy response cannot clear `PausedUntil` early: `ObserveResponse()` at `ratelimit.go:103` checks `if statusCode < 400 && (!hasRemaining || remaining > 0) && !now.Before(g.state.PausedUntil)` — so even when a request succeeds with `remaining > 0`, the governor refuses to unpause until the 60-minute timer expires.
> 3. Explicit manual Refresh (`POST /api/plans/{id}/refresh` -> `HostCache.RefreshGraph`) should bypass `IsPaused` so clicking Refresh probes Linear directly (and on 200 immediately unpauses the host; on 429 refreshes the short cooldown and serves the stale snapshot).

## Why

1. **The problem**: After a single Linear HTTP `429` or GraphQL `RATELIMITED` response, `RateLimitGovernor` locks `HostCache` into stale-cache mode for ~60 minutes because `X-RateLimit-Requests-Reset` reports when Linear's leaky bucket will completely refill (not when the next request can succeed — Linear refills ~41 reqs/min continuously). Even worse, two compounding defects trap the daemon in that stale state: `ObserveResponse` refuses to clear `PausedUntil` on a healthy `200` response while `now < PausedUntil`, and manual Refresh (`POST /api/plans/{id}/refresh` → `HostCache.RefreshGraph`) short-circuits on `IsPaused` before reaching Linear.
2. **Consequence if unfixed**: Users see stale plan graphs and stale amber warnings for up to a full hour after any transient burst, background probes stop polling for an hour, and clicking the Refresh button in the UI cannot recover the host without restarting `xk serve`.
3. **Why this approach**: Capping `PausedUntil` to a short bounded cooldown (`Retry-After` preferred when present and capped at `maxRateLimitCooldown = 2m`; otherwise bounded backoff `30s → 60s → 2m`, or `resetAt` if even sooner), keeping `ResetAt` separately for low-budget window tracking, clearing `PausedUntil` immediately on any healthy response with positive/absent remaining quota, and letting explicit `RefreshGraph` bypass `IsPaused` eliminates the 1-hour lockout while preserving rate-limit protection, low-budget 2× cadence stretching, and stale-while-error resilience.

## What Changes

### 1. Bounded Cooldown and Early Unpause in `app/backend/internal/linear/ratelimit.go`

- Define bounded cooldown constants:
  - `initialRateLimitCooldown = 30 * time.Second`
  - `maxRateLimitCooldown = 2 * time.Minute`
- Track `consecutiveRateLimits int` privately on `RateLimitGovernor` (under `g.mu`).
- Update `choosePauseUntil(now, resetAt time.Time, hasReset bool, retryAfter time.Time, hasRetryAfter bool, consecutive int) time.Time`:
  1. When `hasRetryAfter && retryAfter.After(now)`: cap `retryAfter.Sub(now)` at `maxRateLimitCooldown` (`min(retryAfter.Sub(now), maxRateLimitCooldown)`) and return `now.Add(capped)`.
  2. Otherwise compute bounded backoff from `consecutive`:
     - `consecutive <= 1` → `30s` (`initialRateLimitCooldown`)
     - `consecutive == 2` → `60s`
     - `consecutive >= 3` → `2m` (`maxRateLimitCooldown`)
     If `hasReset && resetAt.After(now)` and `resetAt.Sub(now) < cooldown`, return `resetAt` (never pause longer than full reset); otherwise return `now.Add(cooldown)`.
- Keep `g.state.ResetAt` recorded from `X-RateLimit-Requests-Reset` separately for quota window display and `IsLowBudget(now)` tracking (only falling back to `pauseUntil` when `g.state.ResetAt.IsZero() || pauseUntil.After(g.state.ResetAt)`).
- In `ObserveResponse`:
  - On non-rate-limited responses: remove the `!now.Before(g.state.PausedUntil)` guard so ANY healthy response (`statusCode < 400 && (!hasRemaining || remaining > 0)`) immediately clears `g.state.PausedUntil = time.Time{}` and resets `g.consecutiveRateLimits = 0`.
  - On rate-limited responses: increment `g.consecutiveRateLimits++`, call `choosePauseUntil(..., g.consecutiveRateLimits)`, update `g.state.PausedUntil` when `pauseUntil.After(g.state.PausedUntil)`, and return `g.state.PausedUntil` (bounded cooldown) so `RateLimitError.ResetAt`, `PlanGraph.RateLimitedUntil`, `StaleReason`, and HTTP `Retry-After` reflect the bounded cooldown.
- Update `app/backend/internal/linear/client.go` nil-governor fallback to pass `consecutive = 1` to `choosePauseUntil`.

### 2. Explicit Manual Refresh Bypasses `IsPaused` in `app/backend/internal/linear/cache.go`

- Extract internal helper `hc.getGraph(ctx context.Context, idOrSlug string, bypassPause bool) (*PlanGraph, error)` from `GetGraph`.
- `GetGraph(ctx, idOrSlug)` delegates to `hc.getGraph(ctx, idOrSlug, false)` — preserving pause short-circuiting and stale-while-error serving for normal/background reads.
- `RefreshGraph(ctx, idOrSlug)` calls `hc.InvalidateGraph(idOrSlug)` followed by `hc.getGraph(ctx, idOrSlug, true)` so explicit manual Refresh (`POST /api/plans/{id}/refresh`) probes Linear even while `governor.IsPaused(now)` is true:
  - On `200`: `Client.do` observes the healthy response, immediately unpausing `RateLimitGovernor`, and `getGraph` caches and returns the fresh non-stale `PlanGraph`.
  - On `429` / `RATELIMITED`: `Client.do` refreshes the bounded cooldown on `RateLimitGovernor`, and `staleGraphOnRateLimit` serves the `lastGood` snapshot marked `Stale: true` with the updated `RateLimitedUntil` (or returns `ErrRateLimited` when cold).

### 3. Unit Tests (Mock Server Only — No Live Linear API)

- Update and expand `app/backend/internal/linear/ratelimit_test.go`:
  - Verify a 60-minute `X-RateLimit-Requests-Reset` caps `PausedUntil` to `<= maxRateLimitCooldown` (30s → 60s → 2m backoff progression) while keeping `State().ResetAt` at the full 60-minute window for `IsLowBudget`.
  - Verify `Retry-After` is preferred when present and capped at `maxRateLimitCooldown` (e.g., `Retry-After: 90` → `+90s`, `Retry-After: 3600` → `+2m`).
  - Verify a shorter `X-RateLimit-Requests-Reset` (e.g., `+10s`) is honored rather than padded to 30s.
  - Verify a healthy `200` response with `remaining > 0` (and with no remaining header) clears active `PausedUntil` immediately while `now.Before(PausedUntil)` and resets consecutive backoff to `30s` on a subsequent 429.
- Update and expand `app/backend/internal/linear/cache_test.go`:
  - Update existing 5-minute reset assertion in `TestHostCache_ProbeBatchAdaptiveCadenceStretchAndStaleWhileError` to assert bounded cooldown (`initialRateLimitCooldown`).
  - Add mock `httptest.Server` + `NewClient` + `NewHostCache` test proving `RefreshGraph` bypasses `IsPaused` while paused: on `200`, it probes Linear, unpauses the governor immediately, and returns a fresh non-stale graph; on `429`, it refreshes the bounded cooldown and returns the stale snapshot.
- Expand `app/backend/api/plans_events_test.go`:
  - Verify `POST /api/plans/{id}/refresh` while rate-limited probes the fake Linear server directly and recovers immediately to `stale: false` once Linear returns `200`.

### 4. Documentation Update

- Update `docs/memory/hexokit/plan-machine.md` (`### Requirement: One host cache, batched probes, adaptive cadence, and rate-limit resilience` and `## Design Decisions`) to reflect bounded cooldown (`30s → 60s → 2m`, `Retry-After` capped at `2m`), separate `ResetAt` tracking, immediate unpause on healthy responses, and `RefreshGraph` bypassing `IsPaused`.

## Affected Memory

- `hexokit/plan-machine`: (modify) Update rate-limit governor cooldown, early unpause, and `RefreshGraph` pause-bypass contract.

## Impact

- `app/backend/internal/linear/ratelimit.go` — `RateLimitGovernor`, `ObserveResponse`, `choosePauseUntil`, cooldown constants
- `app/backend/internal/linear/client.go` — nil-governor call to `choosePauseUntil`
- `app/backend/internal/linear/cache.go` — `GetGraph`, `getGraph`, `RefreshGraph`
- `app/backend/internal/linear/ratelimit_test.go` — unit tests for bounded cooldown, backoff, early unpause
- `app/backend/internal/linear/cache_test.go` — unit + mock-server tests for `RefreshGraph` pause bypass and recovery
- `app/backend/api/plans_events_test.go` — HTTP route test for `POST /api/plans/{id}/refresh` recovery while paused
- `docs/memory/hexokit/plan-machine.md` — memory sync

## Open Questions

None. All root causes, constants, and behaviors are specified and verified against the codebase.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Cap `choosePauseUntil` at `maxRateLimitCooldown = 2m` with `30s -> 60s -> 2m` backoff and `Retry-After` preferred (capped at `2m`) | Explicitly specified in user prompt; matches Linear's leaky-bucket refill (~41 reqs/min) while bounding retry pressure | S:95 R:95 A:95 D:90 |
| 2 | Certain | Keep `g.state.ResetAt` storing `X-RateLimit-Requests-Reset` separately from `g.state.PausedUntil` | Explicitly specified in user prompt; preserves accurate `IsLowBudget(now)` window tracking after short cooldown expires | S:95 R:95 A:95 D:95 |
| 3 | Certain | Clear `PausedUntil` and reset `consecutiveRateLimits` on any `statusCode < 400 && (!hasRemaining || remaining > 0)` response | Explicitly specified in user prompt; drops `!now.Before(g.state.PausedUntil)` guard while leaving 4xx/5xx/remaining==0 paused | S:95 R:95 A:95 D:95 |
| 4 | Certain | Bypass `IsPaused` in `HostCache.RefreshGraph` via `getGraph(ctx, idOrSlug, true)` while keeping `GetGraph` pause-aware | Explicitly specified in user prompt; all internal `RefreshGraph` callers (`FetchIfChanged`, `ProbeBatch`) already guard on `IsPaused` before calling `RefreshGraph`, and `POST /api/plans/{id}/refresh` calls `RefreshGraph` directly | S:95 R:95 A:95 D:95 |
| 5 | Confident | Honor a future `X-RateLimit-Requests-Reset` shorter than the current backoff step (`min(resetAt - now, backoff)`) | Avoids pausing 30s when the header explicitly indicates full reset in e.g. 10s, while still never exceeding `backoff <= maxRateLimitCooldown` | S:80 R:95 A:90 D:85 |
| 6 | Certain | Mock-server unit tests only (`httptest.Server` / stubs); never hit live Linear API | Explicitly required in user prompt and repo test conventions (`just test-backend`, `just lint`) | S:100 R:100 A:100 D:100 |

6 assumptions (5 certain, 1 confident, 0 tentative, 0 unresolved).
