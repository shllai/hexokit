# Plan: Fix Linear RateLimitGovernor 1-Hour Stale-Cache Lockout

**Change**: 261229-2ge8-fix-linear-ratelimit-cooldown
**Intake**: `intake.md`

## Requirements

### Linear Rate-Limit Governor

#### R1: Bounded Cooldown in `choosePauseUntil` and Separate `ResetAt` Tracking
`RateLimitGovernor` MUST cap rate-limit pause durations (`PausedUntil`) at `maxRateLimitCooldown` (`2m`) instead of treating Linear's ~60-minute `X-RateLimit-Requests-Reset` leaky-bucket full-refill timestamp as a hard lockout. `choosePauseUntil` MUST prefer a future `Retry-After` header when present (capped at `maxRateLimitCooldown`), and otherwise apply bounded consecutive backoff (`30s` → `60s` → `2m`, capped at `maxRateLimitCooldown`), honoring a future `X-RateLimit-Requests-Reset` only when it is shorter than the computed backoff step. `RateLimitGovernor.State().ResetAt` MUST continue recording Linear's `X-RateLimit-Requests-Reset` timestamp separately so `IsLowBudget(now)` and quota-window display remain accurate after the short pause expires. `Client.do` (both with and without a governor) MUST surface the bounded pause timestamp in `*RateLimitError.ResetAt`.

- **GIVEN** Linear returns HTTP `429` with `X-RateLimit-Requests-Remaining: 0` and `X-RateLimit-Requests-Reset` set 60 minutes in the future (and no `Retry-After`)
- **WHEN** `RateLimitGovernor.ObserveResponse` records the 1st, 2nd, and 3rd consecutive 429 responses
- **THEN** `PausedUntil` advances by `30s`, `60s`, and `2m` respectively (never exceeding `maxRateLimitCooldown = 2m`)
- **AND** `State().ResetAt` preserves the full 60-minute `X-RateLimit-Requests-Reset` timestamp so `IsLowBudget` remains true after `PausedUntil` expires

- **GIVEN** Linear returns HTTP `429` with `Retry-After` set to `90` (or `3600`)
- **WHEN** `RateLimitGovernor.ObserveResponse` processes the response
- **THEN** `PausedUntil` is `now + 90s` for `Retry-After: 90` and capped at `now + 2m` (`maxRateLimitCooldown`) for `Retry-After: 3600`

- **GIVEN** Linear returns HTTP `429` with `X-RateLimit-Requests-Reset` set 10 seconds in the future and no `Retry-After`
- **WHEN** `RateLimitGovernor.ObserveResponse` processes the response
- **THEN** `PausedUntil` is `now + 10s` rather than padding to `30s`

#### R2: Immediate Unpause and Backoff Reset on Healthy Responses
`RateLimitGovernor.ObserveResponse` MUST immediately clear `PausedUntil` (`time.Time{}`) and reset the consecutive rate-limit backoff counter to `0` on ANY non-rate-limited healthy response (`statusCode < 400 && (!hasRemaining || remaining > 0)`), regardless of whether `now` is before `PausedUntil`. Non-healthy responses (`statusCode >= 400`) or responses with `remaining == 0` MUST NOT clear an active pause.

- **GIVEN** `RateLimitGovernor` is actively paused (`now < PausedUntil`) after consecutive 429 responses
- **WHEN** `ObserveResponse` observes an HTTP `200` response with `X-RateLimit-Requests-Remaining: 500` (or without a remaining header) while `now < PausedUntil`
- **THEN** `IsPaused(now)` immediately becomes `false` and `State().PausedUntil` is zero
- **AND** a subsequent 429 starts backoff fresh at `initialRateLimitCooldown` (`30s`)

- **GIVEN** `RateLimitGovernor` is actively paused (`now < PausedUntil`)
- **WHEN** `ObserveResponse` observes an HTTP `500` response (or HTTP `200` with `remaining == 0`)
- **THEN** `IsPaused(now)` remains `true`

### Linear HostCache Manual Refresh

#### R3: `HostCache.RefreshGraph` Bypasses `IsPaused`
`HostCache.RefreshGraph` MUST bypass `governor.IsPaused(now)` so explicit manual Refresh (`POST /api/plans/{id}/refresh`) probes Linear directly even while the host is paused, while `HostCache.GetGraph` and background `ProbeBatch`/`FetchIfChanged` continue honoring `IsPaused(now)` and serving `lastGood` snapshots stale-while-error.

- **GIVEN** `HostCache` has a cached `lastGood` graph and its `RateLimitGovernor` is actively paused (`IsPaused(now) == true`)
- **WHEN** `HostCache.RefreshGraph` (or `POST /api/plans/{id}/refresh`) is invoked while Linear is now healthy (`200` with `remaining > 0`)
- **THEN** `RefreshGraph` probes Linear directly, `ObserveResponse` clears `PausedUntil` immediately, and `RefreshGraph` caches and returns a fresh non-stale `PlanGraph` (`Stale == false`, `RateLimitedUntil == nil`)

- **GIVEN** `HostCache` has a cached `lastGood` graph and its `RateLimitGovernor` is actively paused
- **WHEN** `HostCache.RefreshGraph` is invoked while Linear still responds with HTTP `429`
- **THEN** `RefreshGraph` probes Linear, refreshes the bounded cooldown on the governor, and returns the `lastGood` snapshot marked `Stale == true` with the refreshed `RateLimitedUntil`

### Design Decisions

#### Bounded Cooldown with Early Recovery over Trusting `X-RateLimit-Requests-Reset`
**Decision**: Cap `RateLimitGovernor`'s `PausedUntil` at `maxRateLimitCooldown` (`2m`) with `Retry-After` preference (capped at `2m`) and `30s → 60s → 2m` consecutive backoff, clear `PausedUntil` immediately on any healthy `< 400` response with positive/absent remaining quota, keep `State().ResetAt` tracking Linear's full `X-RateLimit-Requests-Reset` window for `IsLowBudget`, and bypass `IsPaused` in `HostCache.RefreshGraph` via `getGraph(..., true)`.
**Why**: Linear's `X-RateLimit-Requests-Reset` is a leaky-bucket full-refill timestamp (~60 minutes ahead), not a retry-after deadline (quota refills continuously at ~41 reqs/min). Bounding the pause prevents 1-hour stale lockouts, immediate unpause heals the host on the first healthy probe, and bypassing `IsPaused` in `RefreshGraph` lets users recover immediately via `POST /api/plans/{id}/refresh` without restarting `xk serve`.
**Rejected**: Treating `X-RateLimit-Requests-Reset` as a hard pause deadline (causes 1-hour stale lockouts after a single 429) or disabling pause checks on background `GetGraph`/`ProbeBatch` (would hammer Linear during genuine bursts).
*Introduced by*: 261229-2ge8-fix-linear-ratelimit-cooldown

### Non-Goals

- Live Linear API calls in tests — all verification uses mock `httptest.Server` and stub fetchers only.
- Frontend UI changes — existing stale banner and Refresh button already consume `stale`, `rate_limited_until`, and `POST /api/plans/{id}/refresh`.

## Tasks

### Phase 1: Core Implementation

- [x] T001 Update `app/backend/internal/linear/ratelimit.go` and `app/backend/internal/linear/client.go` to cap `choosePauseUntil` with `initialRateLimitCooldown` (`30s`) / `maxRateLimitCooldown` (`2m`), `Retry-After` preference (capped at `2m`), `30s → 60s → 2m` consecutive backoff, preserved `ResetAt` window tracking, and immediate `PausedUntil` + backoff clearing on healthy responses in `ObserveResponse` <!-- R1 --> <!-- R2 -->
- [x] T002 Update `app/backend/internal/linear/cache.go` to extract `getGraph(ctx, idOrSlug, bypassPause bool)` so `GetGraph` preserves pause short-circuiting while `RefreshGraph` bypasses `IsPaused` and probes Linear directly <!-- R3 --> <!-- rework: extract refreshGraph(ctx, idOrSlug, bypassPause) so FetchIfChanged and ProbeBatch pass false and honor mid-batch/post-probe pause -->

### Phase 2: Tests & Verification

- [x] T003 [P] Update and expand `app/backend/internal/linear/ratelimit_test.go` covering 60m `X-RateLimit-Requests-Reset` capping to `<= maxRateLimitCooldown`, backoff progression (`30s → 60s → 2m`), `Retry-After` preference and 2m cap, short reset preservation, `ResetAt` low-budget preservation, and immediate unpause + backoff reset on healthy 200 responses <!-- R1 --> <!-- R2 -->
- [x] T004 [P] Update and expand `app/backend/internal/linear/cache_test.go` and `app/backend/api/plans_events_test.go` covering bounded stale-while-error cooldown, `RefreshGraph` bypassing `IsPaused` (200 immediate recovery + 429 cooldown refresh), and `POST /api/plans/{id}/refresh` recovery while paused against mock `httptest.Server` <!-- R3 --> <!-- rework: add unit tests for ProbeBatch/FetchIfChanged mid-batch pause enforcement and cold-cache RefreshGraph 429 -->
- [x] T005 Run `just test-backend` and `just lint` and confirm all backend tests and linters pass <!-- R1 --> <!-- R2 --> <!-- R3 --> <!-- rework: re-verify after rework -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `choosePauseUntil` caps pause durations at `maxRateLimitCooldown` (`2m`), prefers `Retry-After` (capped at `2m`), applies `30s → 60s → 2m` backoff across consecutive rate-limit responses, honors shorter future `X-RateLimit-Requests-Reset` values, and keeps `State().ResetAt` tracking Linear's full reset window separately
- [x] A-002 R2: `ObserveResponse` immediately clears `PausedUntil` and resets the consecutive rate-limit backoff counter on any `< 400` response with positive or absent remaining quota, even while `now < PausedUntil`
- [x] A-003 R3: `HostCache.RefreshGraph` bypasses `governor.IsPaused(now)` so manual refresh (`POST /api/plans/{id}/refresh`) probes Linear directly, immediately unpausing and returning fresh data on `200` and refreshing the short cooldown with stale-while-error on `429`

### Behavioral Correctness

- [x] A-004 R1: A 60-minute `X-RateLimit-Requests-Reset` header no longer locks `HostCache` into stale mode for an hour; `PausedUntil` and `RateLimitError.ResetAt` stay `<= maxRateLimitCooldown` (`2m`) while `IsLowBudget` still respects the 60-minute `ResetAt` window
- [x] A-005 R3: Background reads (`GetGraph`, `FetchIfChanged`, `ProbeBatch`, `ListProjects`, `GetTeamSchema`) still honor `IsPaused(now)` and serve `lastGood` stale-while-error without hitting Linear during an active cooldown

### Scenario Coverage

- [x] A-006 R1: Unit tests in `app/backend/internal/linear/ratelimit_test.go` verify 60m reset capping, `30s → 60s → 2m` backoff, `Retry-After` preference/cap, short reset handling, and `IsLowBudget` after cooldown expiry
- [x] A-007 R2: Unit tests in `app/backend/internal/linear/ratelimit_test.go` verify healthy `200` responses (with `remaining > 0` and with absent remaining header) immediately clear active `PausedUntil` and reset backoff, while `500` and `remaining == 0` do not unpause
- [x] A-008 R3: Unit and API mock-server tests in `app/backend/internal/linear/cache_test.go` and `app/backend/api/plans_events_test.go` verify `RefreshGraph` and `POST /api/plans/{id}/refresh` probe Linear while paused, recover immediately on `200`, and refresh cooldown + serve stale on `429`

### Edge Cases & Error Handling

- [x] A-009 R1: Nil-governor `Client.do` fallback uses bounded `choosePauseUntil` (`consecutive = 1`) and cold-cache `RefreshGraph` on `429` still returns `*RateLimitError` with bounded `ResetAt` without panicking or leaking secrets

### Code Quality

- [x] A-010 Pattern consistency: New constants, helper functions, and tests follow `app/backend/internal/linear/` naming, locking, and mock-server conventions, with comments stating invariants rather than narrating lines
- [x] A-011 No unnecessary duplication: `GetGraph` and `RefreshGraph` share a single `getGraph(ctx, idOrSlug, bypassPause)` implementation without duplicating singleflight or cache-store logic
- [x] A-012 Verification: `just test-backend` and `just lint` pass cleanly with zero live Linear API calls

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

None — this change replaces the unbounded reset pause with bounded cooldown and adds a pause-bypass path on manual `RefreshGraph` without making other existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Backoff steps are `30s` (1st), `60s` (2nd), `2m` (3rd+, capped at `maxRateLimitCooldown = 2m`) | Directly matches intake design and prompt example (`30s -> 60s -> max 2m`) | S:95 R:95 A:95 D:90 |
| 2 | Confident | Keep `defaultRateLimitCooldown` removed in favor of `initialRateLimitCooldown = 30s` and `maxRateLimitCooldown = 2m` (no dead constants) | Eliminates unused constants while making initial and max bounds explicit | S:85 R:95 A:95 D:85 |
| 3 | Certain | Share `getGraph(ctx, idOrSlug, bypassPause bool)` between `GetGraph` and `RefreshGraph` | Avoids duplicating singleflight, cache-store, and stale-fallback code in `cache.go` | S:95 R:95 A:100 D:95 |

3 assumptions (2 certain, 1 confident, 0 tentative).
