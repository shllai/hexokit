# Plan: Desktop Shell Load-Failure Grace Window Before Dead-Host Recovery

**Change**: 261226-hi1y-desktop-restart-load-grace
**Intake**: `intake.md`

## Requirements

### Desktop Shell: Transient Load-Failure Grace Window & Fast Recovery Polling

#### R1: Transient Connection Error Classification
`isTransientLoadError(errorCode)` in `app/desktop/src/views.ts` MUST return `true` strictly for Chromium connection-level failure codes encountered during daemon stop/restart/boot (`-102` `ERR_CONNECTION_REFUSED`, `-101` `ERR_CONNECTION_RESET`, `-100` `ERR_CONNECTION_CLOSED`, `-104` `ERR_CONNECTION_FAILED`, `-324` `ERR_EMPTY_RESPONSE`, `-15` `ERR_SOCKET_NOT_CONNECTED`, `-21` `ERR_NETWORK_CHANGED`, `-109` `ERR_ADDRESS_UNREACHABLE`) and MUST return `false` for `ERR_ABORTED` (`-3`), `ERR_TIMED_OUT` (`-7`), `ERR_NAME_NOT_RESOLVED` (`-105`), TLS/certificate errors (`-200..-299`), and unknown codes.

- **GIVEN** a main-frame `did-fail-load` with `errorCode = -102` (`ERR_CONNECTION_REFUSED`)
- **WHEN** `isTransientLoadError(-102)` is called
- **THEN** it returns `true`
- **GIVEN** a main-frame `did-fail-load` with `errorCode = -7` (`ERR_TIMED_OUT`) or `-105` (`ERR_NAME_NOT_RESOLVED`)
- **WHEN** `isTransientLoadError(errorCode)` is called
- **THEN** it returns `false`

#### R2: Loopback Same-Port Matching & Grace Policy Selection
`isSameLoopbackPort(a, b)` in `app/desktop/src/recover.ts` MUST return `true` when both origins satisfy `isLoopbackOrigin` and resolve to the same effective port (honoring default ports `80`/`443`), so `http://localhost:6123` and `http://127.0.0.1:6123` match while stale ports (`:3000` vs `:6123`) and non-loopback origins do not.

`loadGracePlan(input)` in `app/desktop/src/views.ts` SHALL return the grace budget (`graceMs`) and whether a warm local handoff can promote to booting (`promoteOnDaemonRunning`) using named constants (`LOCAL_BOOTING_GRACE_MS = 12_000`, `LOCAL_HANDOFF_GRACE_MS = 3_000`, `REMOTE_RECONNECT_GRACE_MS = 10_000`, `GRACE_POLL_INTERVAL_MS = 300`, `GRACE_PING_TIMEOUT_MS = 1_500`):
- Non-transient error code → `graceMs: 0`.
- Dev sentinel (`devSentinel === true`) → `graceMs: 0`.
- Local loopback host on `darwin`/`linux`:
  - `localOrigin !== null` and `!isSameLoopbackPort(hostUrl, localOrigin)` (stale port) → `graceMs: 0`.
  - `localDaemonRunning === true` → `graceMs: LOCAL_BOOTING_GRACE_MS`.
  - `localDaemonRunning === false` and `viewHasLoaded === true` (warm view reload during Stop→Start handoff) → `graceMs: LOCAL_HANDOFF_GRACE_MS`, `promoteOnDaemonRunning: true`.
  - `localDaemonRunning === false` and `viewHasLoaded === false` (cold launch with genuinely stopped daemon or missing CLI) → `graceMs: 0`.
- Non-loopback host (including `https://*.ts.net` and remote URLs) or `win32` loopback → `graceMs: REMOTE_RECONNECT_GRACE_MS`.

- **GIVEN** a cold local host matching the configured daemon port with `rk-daemon` running (`localDaemonRunning: true`) and error `-102`
- **WHEN** `loadGracePlan` is evaluated
- **THEN** it returns `graceMs: 12_000`
- **GIVEN** a cold local host matching the configured daemon port with `rk-daemon` stopped (`localDaemonRunning: false`) and error `-102`
- **WHEN** `loadGracePlan` is evaluated
- **THEN** it returns `graceMs: 0` (immediate dead-host recovery)
- **GIVEN** a stale-port local host (`:3000` vs configured `:6123`) and error `-102`
- **WHEN** `loadGracePlan` is evaluated
- **THEN** it returns `graceMs: 0`
- **GIVEN** a non-loopback `https://hk-mac.tail1234.ts.net` host and error `-102`
- **WHEN** `loadGracePlan` is evaluated
- **THEN** it returns `graceMs: 10_000`

#### R3: Main-Process Grace Retry Loop Behind the Connecting Overlay
In `app/desktop/src/main.ts`, when a host view receives a real main-frame `did-fail-load` (`isMainFrame && errorCode !== ERR_ABORTED`) with `isTransientLoadError(errorCode)`:
1. The shell MUST synchronously register an active grace-retry token in `loadGraceRetries` before any `await` and ensure `loadPendingSince` is set and `syncConnectingOverlay(win)` runs, so Chromium's immediately-following error-page `did-stop-loading` does NOT clear `loadPendingSince` or expose Chromium's error page.
2. While a grace retry is active for `(windowId, hostId)`, `did-stop-loading` MUST NOT call `settleLoad()`.
3. The shell SHALL evaluate `loadGracePlan(...)` (for local unix loopback hosts matching `localDaemonOrigin()`, probing `xk daemon status --json` via `runRk` without starting any daemon) and:
   - If `graceMs === 0`: clear the grace retry, call `settleLoad()`, and immediately call `showDeadHostRecover(windowId, hostId, contents)`.
   - If `graceMs > 0`: poll `pingServer(host.url, GRACE_PING_TIMEOUT_MS)` every `GRACE_POLL_INTERVAL_MS` up to the grace deadline (and if `promoteOnDaemonRunning` is `true` and `rk-daemon` becomes running during the handoff window, extend the deadline to `startedAt + LOCAL_BOOTING_GRACE_MS`).
   - On `ping.ok`: stop the grace retry (preserving `loadPendingSince` until the replacement navigation commits) and call `contents.loadURL(targetUrl)` where `targetUrl` is the failed URL if its origin matches `host.url`, else `host.url + (host.lastPath ?? "")`.
   - On deadline expiry without `ping.ok`: stop the grace retry, call `settleLoad()`, and call `showDeadHostRecover(windowId, hostId, contents)`.
4. Any active grace retry MUST be cancelled on view destruction, a real host `did-navigate` commit, host removal (`destroyHostViews`), or a new watched `did-start-navigation`. `viewHasLoaded` MUST be tracked per `(windowId, hostId)` (set `true` on non-recover `did-navigate`, deleted on `destroyed`).

- **GIVEN** a local host view whose configured daemon tmux session is running (`rk daemon status --json` reports `running: true`) and whose HTTP server starts listening 1.5 s after launch
- **WHEN** the Electron shell launches and loads that host
- **THEN** the `"Connecting to <host>…"` overlay covers the transient `ERR_CONNECTION_REFUSED`
- **AND** once `/api/health` answers, the view loads the live host directly without ever navigating to `welcome.html?recover=1`
- **GIVEN** a local host view whose daemon is genuinely stopped (`running: false`) at cold launch
- **WHEN** the initial load fails with `ERR_CONNECTION_REFUSED`
- **THEN** the grace plan returns `0 ms` and `welcome.html?recover=1` loads immediately

#### R4: Ramped Recover-Page Health Polling
`recoverPollDelayMs(attempt)` in `app/desktop/src/views.ts` MUST return `500` for attempt 0, `1_000` for attempt 1, `2_000` for attempt 2, and `3_000` (`RECOVER_HEALTH_POLL_MS`) for attempt ≥ 3. `startRecoverHealthPoll` in `app/desktop/src/main.ts` SHALL schedule successive probes with `setTimeout` using `recoverPollDelayMs(attempt)` (incrementing `attempt` after each unsuccessful tick) instead of a fixed 3 s `setInterval`, and `stopRecoverHealthPoll` SHALL clear the active timeout and prevent any in-flight tick from rescheduling.

- **GIVEN** a host view that has entered `welcome.html?recover=1`
- **WHEN** `startRecoverHealthPoll` runs
- **THEN** probes fire after 500 ms, 1 s, 2 s, and then every 3 s until `pingServer` succeeds or the view leaves recover mode
- **AND** when `stopRecoverHealthPoll` is called while a probe is in flight, no further timer is scheduled

#### R5: Same-URL Reload Bypass & Prevented-Navigation Watchdog Disarm
`isSameUrlNavigation(currentUrl, targetUrl)` in `app/desktop/src/window-open.ts` MUST return `true` when both strings parse as `http:` or `https:` URLs with identical normalized `.href`, and `false` otherwise (different origin, path, query, hash, or non-http(s)/malformed URL).

In `app/desktop/src/main.ts` (`guardNavigation` on `will-navigate` / `will-redirect`):
1. When `isSameUrlNavigation(contents.getURL(), url)` is `true`, `guardNavigation` MUST NOT invoke `tryRouteCanonicalTabDeeplink(contents, url)`, allowing `window.location.reload()`, `⌘R`, and post-restart `location.reload()` on tab routes (`/{server}/{N}`) to proceed through `isAllowedNavigation(url)` and reload the document. (`setWindowOpenHandler` MUST keep intercepting canonical tab URLs unconditionally.)
2. Whenever `guardNavigation` calls `event.preventDefault()` on a host view, it MUST also disarm that view's pending `loadWatchdog` and settle `loadPendingSince`, so no prevented navigation (canonical tab deeplink, external URL, or editor scheme) can ever leave an orphaned 8-second watchdog ticking into `showDeadHostRecover`.

- **GIVEN** a host view displaying a canonical tab route (`/{server}/{N}`)
- **WHEN** `window.location.reload()` (top-right `↻` button, `⌘R`, or post-restart auto-reload) is invoked
- **THEN** `will-navigate` allows the reload instead of hijacking it via `tryRouteCanonicalTabDeeplink`
- **AND** the document reloads cleanly without stalling for 8 s or showing `welcome.html?recover=1`
- **GIVEN** a host view where `will-navigate` prevents a navigation (e.g. cross-host canonical tab link or external URL)
- **WHEN** `event.preventDefault()` runs in `guardNavigation`
- **THEN** any armed `loadWatchdog` is disarmed and `loadPendingSince` is cleared immediately

### Non-Goals
- Blocking `daemon.Restart()` or `xk update` in `app/backend/` until `/api/health` answers — explicitly excluded per user decision ("just 1").
- Optimizing `xk serve` synchronous startup latency in `app/backend/cmd/xk/serve.go`.
- Auto-starting a stopped daemon from the shell (preserves existing no-auto-start invariant).

### Design Decisions

#### Hold the existing Connecting overlay across transient load failures instead of immediate dead-host recovery
**Decision**: On retryable connection-level main-frame `did-fail-load` errors, keep `loadPendingSince` set (preventing Chromium's error-page `did-stop-loading` from hiding the `"Connecting to <host>…"` overlay) and poll `/api/health` at 300 ms intervals during a bounded grace window before calling `showDeadHostRecover`. Local cold launches gate on `rk daemon status --json` so genuinely stopped daemons and stale ports skip the grace window (`0 ms`) and reach recover immediately.
**Why**: During `xk update` and daemon restarts, `xk serve` finishes synchronous startup (and `tsnet` startup) 1–10 s after `daemon.Restart` spawns the tmux session. Treating the first instant `ECONNREFUSED` as a dead host flashed the white recover screen and locked the user there for at least one 3 s poll cycle. Gating cold local hosts on `rk-daemon` tmux liveness eliminates the false dead-host flash without delaying cold-start "Start the daemon" recovery when the daemon is genuinely stopped.
**Rejected**: Blindly delaying all `did-fail-load` events by 10 s (delays cold-launch recovery for genuinely stopped daemons and breaks prompt dead-host recovery UX); blocking `daemon.Restart` in the Go CLI alone (misses manual reloads, remote/`*.ts.net` daemon restarts, and cold switches mid-restart).
*Introduced by*: 261226-hi1y-desktop-restart-load-grace

#### Ramp the recover-page health poll from 500 ms to 3 s
**Decision**: Replace `startRecoverHealthPoll`'s fixed 3 s `setInterval` with a `setTimeout` schedule stepping `500 → 1000 → 2000 → 3000 ms` (`recoverPollDelayMs`).
**Why**: If a restart exceeds the grace window and does fall through to `welcome.html?recover=1`, a fixed 3 s `setInterval` adds up to 3 s of avoidable latency after the daemon comes back; stepping up to 3 s keeps steady-state traffic and the `"Checking again every 3 s"` copy unchanged while recovering within ~500 ms–1 s of an overrun.
**Rejected**: Shortening steady-state polling permanently to 500 ms (unnecessary probes against genuinely dead remote hosts and inconsistent with the `"Checking again every 3 s"` copy).
*Introduced by*: 261226-hi1y-desktop-restart-load-grace

#### Never hijack same-URL reloads in `will-navigate` and always disarm `loadWatchdog` on prevented navigations
**Decision**: Skip `tryRouteCanonicalTabDeeplink` inside `guardNavigation` (`will-navigate`/`will-redirect`) whenever `isSameUrlNavigation(contents.getURL(), url)` is `true`, and invoke a per-`webContents.id` watchdog-disarm callback whenever `guardNavigation` calls `event.preventDefault()`.
**Why**: Clicking `↻` (`window.location.reload()`), pressing `⌘R`, or triggering the post-update auto-reload (`session-context.tsx`) on any `/{server}/{N}` tab route fired `did-start-navigation` (arming the 8 s `loadWatchdog`) followed by `will-navigate` matching `resolveHostTabDeeplink` against the current tab's own URL, which prevented the reload and left the watchdog orphaned — turning every reload on a healthy tab into an 8 s freeze followed by a 3 s `"Can't reach <host>"` flash.
**Rejected**: Removing `tryRouteCanonicalTabDeeplink` from `will-navigate` entirely (would break in-window `<a href>` / `location.href` navigation to a different host's canonical tab URL or a `canonicalUrl` alias from loopback).
*Introduced by*: 261226-hi1y-desktop-restart-load-grace

## Tasks

### Phase 1: Pure Policy & Helpers

- [x] T001 Add `isSameLoopbackPort` to `app/desktop/src/recover.ts` and unit tests in `app/desktop/src/recover.test.ts` <!-- R2 -->
- [x] T002 Add `isTransientLoadError`, grace-policy constants and `loadGracePlan`, and `recoverPollDelayMs` to `app/desktop/src/views.ts` with unit tests in `app/desktop/src/views.test.ts`, and add `isSameUrlNavigation` to `app/desktop/src/window-open.ts` with unit tests in `app/desktop/src/window-open.test.ts` <!-- R1 -->

### Phase 2: Main-Process Integration

- [x] T003 Wire `viewHasLoaded`, `loadGraceRetries`, `did-stop-loading` grace guard, `isLocalDaemonSessionRunning`, `handleTransientLoadFailure`, `isSameUrlNavigation` reload bypass, and prevented-navigation watchdog disarm into `app/desktop/src/main.ts` <!-- R3 -->
- [x] T004 Update `startRecoverHealthPoll` and `stopRecoverHealthPoll` in `app/desktop/src/main.ts` to use `setTimeout` with `recoverPollDelayMs(attempt)` <!-- R4 -->

### Phase 3: Verification & E2E Coverage

- [x] T005 Add Electron e2e tests in `app/desktop/tests/e2e/dead-host-recovery.spec.ts` (booting local daemon bridges through the connecting overlay without showing recover mode) and `app/desktop/tests/e2e/tab-deeplink.spec.ts` (`window.location.reload()` on a `/{server}/{N}` tab route reloads cleanly without triggering `loadWatchdog` / recover mode), and verify desktop unit tests, typecheck, and e2e tests pass <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `isTransientLoadError` returns `true` for all eight connection-level transient Chromium error codes and `false` for `ERR_ABORTED`, `ERR_TIMED_OUT`, `ERR_NAME_NOT_RESOLVED`, TLS errors, and other codes
- [x] A-002 R2: `isSameLoopbackPort` matches loopback aliases on the same effective port and rejects different ports or non-loopback origins; `loadGracePlan` selects `LOCAL_BOOTING_GRACE_MS` (12 s), `LOCAL_HANDOFF_GRACE_MS` (3 s + promotion), `REMOTE_RECONNECT_GRACE_MS` (10 s), or `0` across every documented branch
- [x] A-003 R3: `createHostView` in `app/desktop/src/main.ts` holds the `"Connecting to <host>…"` overlay across transient `did-fail-load` events (preventing Chromium's error-page `did-stop-loading` from hiding it), polls `/api/health` at `GRACE_POLL_INTERVAL_MS`, reloads the failed same-origin URL immediately on `ping.ok`, and falls back to `showDeadHostRecover` on expiry or `graceMs === 0`
- [x] A-004 R4: `startRecoverHealthPoll` uses `setTimeout` stepped via `recoverPollDelayMs` (`500 → 1000 → 2000 → 3000 ms`) and `stopRecoverHealthPoll` cleanly prevents any in-flight tick from rescheduling
- [x] A-005 R5: `isSameUrlNavigation` identifies same-URL http(s) reloads accurately; `guardNavigation` skips `tryRouteCanonicalTabDeeplink` for same-URL reloads and disarms `loadWatchdog` + settles `loadPendingSince` whenever it calls `event.preventDefault()`

### Behavioral Correctness

- [x] A-006 R3: Cold launch against a genuinely stopped local daemon (`rk-daemon` not running) or a stale local port bypasses the grace window (`0 ms`) and lands on `welcome.html?recover=1` immediately without delaying existing dead-host recovery flows

### Scenario Coverage

- [x] A-007 R1: Unit tests in `app/desktop/src/views.test.ts`, `app/desktop/src/recover.test.ts`, and `app/desktop/src/window-open.test.ts` cover `isTransientLoadError`, `isSameLoopbackPort`, all `loadGracePlan` branches, `recoverPollDelayMs`, and `isSameUrlNavigation`, and pass under `node --test`
- [x] A-008 R3: Electron e2e test in `app/desktop/tests/e2e/dead-host-recovery.spec.ts` (with Proves/Steps JSDoc comment per Constitution § Test Intent Comments) proves a booting local daemon bridges through the connecting overlay onto the live host without ever navigating to `welcome.html?recover=1`
- [x] A-009 R5: Electron e2e test in `app/desktop/tests/e2e/tab-deeplink.spec.ts` (with Proves/Steps JSDoc comment per Constitution § Test Intent Comments) proves `window.location.reload()` on a canonical `/{server}/{N}` tab route actually reloads the document and never triggers `welcome.html?recover=1`

### Edge Cases & Error Handling

- [x] A-010 R3: Active grace retries cancel cleanly on view destruction, host removal, real `did-navigate`, or a new watched `did-start-navigation`, and never start a stopped daemon (read-only `xk daemon status --json` and `/api/health` probes only)

### Code Quality

- [x] A-011 Pattern consistency: Pure decision logic lives in electron-free modules (`views.ts`, `recover.ts`, `window-open.ts`) tested with `node --test`, while `main.ts` holds only impure glue, matching existing desktop-shell conventions
- [x] A-012 No unnecessary duplication: Reuses existing `pingServer`, `runRk`, `parseDaemonStatusRunning`, `localDaemonOrigin`, `isLoopbackOrigin`, and `syncConnectingOverlay` helpers without duplicating probe or overlay logic
- [x] A-013 Type safety & comments: TypeScript compiles cleanly (`tsc --noEmit`) with type narrowing over `as` casts and comments stating invariants/contracts without narrating history or change IDs

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant (the replaced `RECOVER_HEALTH_POLL_MS` constant in `app/desktop/src/main.ts` was removed in place).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Track `viewHasLoaded` per `(windowId, hostId)` in `main.ts` (same map key pattern as `viewLoadFailed`) and clear on view destruction | Matches the existing view-scoped map convention in `main.ts` (`viewLoadFailed`, `loadPendingSince`, `rawAccentReported`) | S:90 R:95 A:95 D:95 |
| 2 | Confident | Allow `RK_DESKTOP_GRACE_MS` or keeping e2e test recovery window at ~1.5 s (well inside `LOCAL_BOOTING_GRACE_MS = 12_000`) without adding test-only production hooks | Per Constitution § Test Integrity, never modify production code solely to accommodate test fixtures — a 1.5 s delayed HTTP server tests the real 12 s grace window cleanly in ~2 s | S:85 R:95 A:95 D:90 |

2 assumptions (1 certain, 1 confident, 0 tentative).
