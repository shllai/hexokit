# Intake: Desktop Shell Load-Failure Grace Window Before Dead-Host Recovery

**Change**: 261226-hi1y-desktop-restart-load-grace
**Created**: 2026-12-26

## Origin

Conversational exploration under `/fab-discuss`. The user reported:

> On every single "xk update" there is a 3 to 10 second duration for which the UI truns to the Hexokit green screen (the white screen saying "Hexokit daemon is down" and then it comes back. Basically when the daemon restarts, there is a duration for which the client thinks its down. Any idea why?

After tracing the root cause across `app/backend/cmd/xk/upgrade.go`, `app/backend/internal/daemon/daemon.go`, `app/backend/cmd/xk/serve.go`, and `app/desktop/src/main.ts`, three candidate levers were presented:
1. Desktop shell transient-failure grace window + fast `/api/health` retry behind the existing `"Connecting to <host>…"` overlay before falling back to `welcome.html?recover=1`, plus ramped recover-page polling.
2. Blocking `daemon.Restart` / `xk update` until `/api/health` answers before relaunching Electron.
3. Optimizing `xk serve` synchronous pre-listen startup work.

The user confirmed the diagnosis and chose option 1 alone, then shared a screen recording of clicking the top-right Refresh (`↻`) button on a `*.ts.net` tab route (`mac-mini`), which exhibited the exact same symptom: an 8-second stall followed by the white `"Can't reach mac-mini / Checking again every 3 s"` recover page, then recovering 3 seconds later.

Inspecting that recording uncovered a **second, compounding root cause** in `app/desktop/src/main.ts` (`guardNavigation` on `will-navigate` + `loadWatchdog`):
- Clicking `↻` (`window.location.reload()`), pressing `⌘R`, or the post-restart auto-reload (`location.reload()` in `session-context.tsx:624`) while on any tab route (`/{server}/{N}`) triggers `did-start-navigation` (arming the 8 s `loadWatchdog`) and `will-navigate` with `url === contents.getURL()`.
- `guardNavigation` called `tryRouteCanonicalTabDeeplink(contents, url)` unconditionally, which matched the current tab's own canonical URL, sent a no-op `hosts:navigate`, and called `event.preventDefault()` — **aborting the reload** while leaving the 8 s `loadWatchdog` **orphaned and still armed**.
- 8.0 seconds later, the orphaned `loadWatchdog` fired `ERR_TIMED_OUT` and loaded `welcome.html?recover=1` even though the host was completely healthy; 3.0 seconds later `startRecoverHealthPoll` called `contents.loadURL()` (which bypasses `will-navigate`), finally reloading the page.

Both root causes live in `app/desktop/src/` and are fixed together in this change.

## Why

During `xk update` (and any daemon restart coinciding with a Desktop app relaunch, reload, or cold host attach), the newly spawned `xk serve` runs synchronous startup work (`tmux.EnsureConfig` + `tmux.RefreshSweep`, `startGigFacts`, `wireMCP`, `supervisor.Start`, `ReconcileOnStartup`) before calling `server.ListenAndServe()` — and embedded `tsnet` takes several additional seconds afterward to bind TLS.

When the Desktop shell calls `webContents.loadURL(host.url + route)` during that 1–10 s boot window:
1. Chromium receives an immediate TCP `ERR_CONNECTION_REFUSED` (`-102`) (or another transient connection error), firing `did-fail-load` in <1 ms.
2. `createHostView` in `app/desktop/src/main.ts` immediately clears `loadPendingSince` (bypassing the `"Connecting to <host>…"` overlay) and calls `showDeadHostRecover()`, loading `welcome.html?recover=1` ("The HexoKit daemon isn't running on this Mac" / "The HexoKit daemon on this Mac isn't responding" / "Can't reach <host>").
3. `showDeadHostRecover()` starts `startRecoverHealthPoll()` on a flat 3-second `setInterval` (`RECOVER_HEALTH_POLL_MS = 3000`), guaranteeing at least 3 s (and typically 3–10 s) on the false dead-host screen before `/api/health` is polled and the view reloads back into the app.

Fixing this in the Desktop shell alone (option 1) covers *every* restart race — `xk update` relaunches, manual reloads during `xk daemon restart`, remote/`*.ts.net` daemon restarts, and wake-from-sleep — without blocking CLI restarts or changing backend startup semantics, while preserving immediate dead-host recovery when a local daemon is genuinely stopped or on a stale port.

## What Changes

### 1. Pure Transient-Failure & Grace-Policy Helpers (`app/desktop/src/views.ts` / `app/desktop/src/recover.ts`)

Add electron-free, unit-tested helpers for the retry/grace policy (matching the shell's existing pure-module architecture covered by `node --test`):

- **`isTransientLoadError(errorCode: number): boolean`** (in `app/desktop/src/views.ts`):
  Returns `true` only for Chromium connection-level errors that occur while a daemon is stopping, restarting, or booting:
  - `-102` (`ERR_CONNECTION_REFUSED`)
  - `-101` (`ERR_CONNECTION_RESET`)
  - `-100` (`ERR_CONNECTION_CLOSED`)
  - `-104` (`ERR_CONNECTION_FAILED`)
  - `-324` (`ERR_EMPTY_RESPONSE`)
  - `-15` (`ERR_SOCKET_NOT_CONNECTED`)
  - `-21` (`ERR_NETWORK_CHANGED`)
  - `-109` (`ERR_ADDRESS_UNREACHABLE`)

  Explicitly returns `false` for `ERR_ABORTED` (`-3`), `ERR_TIMED_OUT` (`-7`, which already spent `HOST_LOAD_TIMEOUT_MS = 8000` ms on the connecting overlay), DNS failures (`ERR_NAME_NOT_RESOLVED = -105`), and TLS/certificate errors (`-200..-299`).

- **`isSameLoopbackPort(a: string, b: string): boolean`** (in `app/desktop/src/recover.ts`):
  Returns `true` when both origins satisfy `isLoopbackOrigin` and resolve to the same effective port (`url.port || (protocol === "https:" ? "443" : "80")`). This lets `http://localhost:6123` and `http://127.0.0.1:6123` match as the same local daemon while distinguishing stale ports (`:3000` vs `:6123`).

- **Grace-policy constants & pure decision function `loadGracePlan(input)`** (in `app/desktop/src/views.ts` or `app/desktop/src/recover.ts`):
  - `LOCAL_BOOTING_GRACE_MS = 12_000` — budget when a local loopback host matches the configured daemon port AND `rk-daemon` tmux session is already running (`daemon status` reports `running: true`, i.e., `xk serve` is in its pre-listen startup).
  - `LOCAL_HANDOFF_GRACE_MS = 3_000` — budget when a *previously loaded* (`viewHasLoaded === true`) local loopback host matching the configured daemon port hits a transient error while `rk-daemon` is temporarily absent (bridging the `Stop()` → `Start()` handoff; if `rk-daemon` appears during this window, promote to `LOCAL_BOOTING_GRACE_MS`).
  - `REMOTE_RECONNECT_GRACE_MS = 10_000` — budget for non-loopback hosts (e.g., `https://hk-*.ts.net` or remote URLs) hitting a transient error, where no local tmux status probe exists.
  - `GRACE_POLL_INTERVAL_MS = 300` — interval between `/api/health` probes during the grace window.
  - `GRACE_PING_TIMEOUT_MS = 1_500` — per-probe timeout for `pingServer` during the grace window.
  - **Immediate-recover (0 ms grace) cases**:
    1. Non-transient error code (including `ERR_TIMED_OUT` `-7` from the 8 s load watchdog).
    2. Local loopback host (`darwin`/`linux`, non-dev-sentinel) whose port does NOT match `localOrigin` when `localOrigin !== null` (stale port — e.g., `STALE_PORT_DESCRIBE`).
    3. Local loopback host on a **cold** view (`viewHasLoaded === false`) when `localDaemonRunning === false` (genuinely stopped daemon after reboot / `xk daemon stop` / CLI not installed — preserves instant recovery and all existing `dead-host-recovery.spec.ts` assertions).
    4. Dev sentinel (`DEV_HOST_ID`) when cold — or keep dev sentinel immediate so dev rigs without a listener fail fast.

- **Ramped recover-page poll delay `recoverPollDelayMs(attempt: number): number`**:
  Replaces the flat 3 s `setInterval` in `startRecoverHealthPoll` with a stepped `setTimeout` ramp:
  - attempt 0 → `500` ms
  - attempt 1 → `1_000` ms
  - attempt 2 → `2_000` ms
  - attempt ≥ 3 → `3_000` ms (`RECOVER_HEALTH_POLL_MS`, preserving the steady-state 3 s cadence and existing `"Checking again every 3 s"` UI copy).

### 2. Main-Process Load-Grace Lifecycle & Reload Interception Fix (`app/desktop/src/main.ts`, `app/desktop/src/window-open.ts`)

- **Do not hijack same-URL reloads as canonical tab deeplinks (`isSameUrlNavigation` in `app/desktop/src/window-open.ts`)**:
  - Add pure helper `isSameUrlNavigation(currentUrl: string, targetUrl: string): boolean` returning `true` when both parse as http(s) URLs with identical normalized `.href`.
  - In `guardNavigation` (`will-navigate` / `will-redirect` in `app/desktop/src/main.ts`), skip `tryRouteCanonicalTabDeeplink(contents, url)` when `isSameUrlNavigation(contents.getURL(), url)` is `true` so `window.location.reload()`, `⌘R`, and post-restart `location.reload()` on tab routes (`/{server}/{N}`) actually reload the document instead of being cancelled into a no-op `hosts:navigate`. (`setWindowOpenHandler` is unaffected because `window.open` is never a reload.)
- **Disarm `loadWatchdog` whenever `will-navigate` prevents a navigation**:
  - Register a per-`webContents.id` cleanup callback (`cancelPendingLoadWatchdog`) in `createHostView` (deleted on `destroyed`) and invoke it whenever `guardNavigation` calls `event.preventDefault()`, disarming any armed `loadWatchdog` and settling `loadPendingSince` so a prevented navigation (cross-host deeplink, external URL, editor scheme) can never leave an orphaned 8-second watchdog ticking.

Wire the grace retry into `createHostView` and view lifecycle management:

- Track per-view state alongside `viewLoadFailed` and `loadPendingSince`:
  - `viewHasLoaded = new Map<string, boolean>()` — set `true` on any non-recover `did-navigate` commit; cleaned up on `destroyed`.
  - `loadGraceRetries = new Map<string, LoadGraceRetry>()` — holds the active timer/cancellation token for a view currently waiting in the grace window; cleaned up by `stopLoadGraceRetry(windowId, hostId)` on `destroyed`, real `did-navigate`, new watched `did-start-navigation`, host removal, or expiry.
- **Prevent Chromium's error-page `did-stop-loading` from hiding the connecting overlay**:
  - When `did-fail-load` fires for a retryable main-frame error, mark the view as entering grace evaluation synchronously **before** any `await` so the immediately following `did-stop-loading` (emitted by Chromium's internal error page) does **not** call `settleLoad()` or tear down the `"Connecting to <host>…"` overlay.
  - Ensure `loadPendingSince` is populated (preserving its existing timestamp from `did-start-navigation`, or setting `Date.now()` if absent) and call `syncConnectingOverlay(win)`.
- **Grace evaluation and retry loop (`handleTransientLoadFailure`)**:
  1. Resolve `host = hostForView(hostId)` and the target URL to reload on recovery (the failed URL from `did-fail-load` if its origin matches `host.url`, else `host.url + (host.lastPath ?? "")`).
  2. For local loopback hosts (`darwin`/`linux`, non-dev-sentinel), query `localDaemonOrigin()` and (when matching port) run the lightweight `xk daemon status --json` check (`isLocalDaemonSessionRunning()` — a single `runRk(["daemon", "status", "--json"], RK_QUERY_TIMEOUT_MS)` without running an extra redundant `pingServer`).
  3. Compute the grace plan via `loadGracePlan(...)`.
  4. If `graceMs === 0`: clear the grace entry, call `settleLoad()`, and immediately call `showDeadHostRecover(windowId, hostId, contents)` (identical to today's fast path for genuinely stopped daemons and stale ports).
  5. If `graceMs > 0`: loop at `GRACE_POLL_INTERVAL_MS` up to `startedAt + graceMs`:
     - Guard each tick against cancellation (`loadGraceRetries.get(key) !== retry`), `contents.isDestroyed()`, or a concurrent navigation/heal.
     - Probe `pingServer(host.url, GRACE_PING_TIMEOUT_MS)`.
     - On `ping.ok`: stop the grace retry (leaving `loadPendingSince` intact until the replacement load commits so there is no flash), clear `viewLoadFailed` via the replacement navigation, and call `contents.loadURL(targetUrl)`.
     - In `LOCAL_HANDOFF_GRACE_MS` mode, if `/api/health` is still down, check `isLocalDaemonSessionRunning()` on poll ticks; if it transitions to `true`, extend the deadline to `startedAt + LOCAL_BOOTING_GRACE_MS`.
     - When the deadline elapses without `ping.ok`: stop the grace retry, call `settleLoad()`, ensure `viewLoadFailed` remains `true`, and call `showDeadHostRecover(windowId, hostId, contents)`.
- **Ramped `startRecoverHealthPoll`**:
  - Switch `startRecoverHealthPoll` from `setInterval(..., RECOVER_HEALTH_POLL_MS)` to recursive `setTimeout` using `recoverPollDelayMs(attempt)` so that any view that *does* reach `welcome.html?recover=1` recovers within 500 ms–1 s once the server comes up, while backing off to 3 s steady-state.

### 3. Tests & Desktop Shell Verification

- **Unit tests (`node --test`)** in `app/desktop/src/views.test.ts` and `app/desktop/src/recover.test.ts`:
  - `isTransientLoadError` classification (all transient codes vs `ERR_ABORTED`, `ERR_TIMED_OUT`, `ERR_NAME_NOT_RESOLVED`, cert errors).
  - `isSameLoopbackPort` (`localhost` vs `127.0.0.1`, explicit vs default ports, stale ports, non-loopback).
  - `loadGracePlan` matrix covering every case: local booting, local warm handoff, local cold stopped, local stale port, remote transient, non-transient error, dev sentinel, win32.
  - `recoverPollDelayMs` ramp (`500 → 1000 → 2000 → 3000 → 3000`).
- **Desktop Electron e2e tests** (`app/desktop/tests/e2e/dead-host-recovery.spec.ts`):
  - Existing dead-host recovery tests MUST continue passing without regressions (stopped local daemon, stale port, unresponsive host, autostart failure, shll install, remove, edit address).
  - Add an e2e test proving the restart-grace behavior end to end: when a local host has `rk daemon status --json` reporting `running: true` (booting daemon) and its HTTP port starts accepting `/api/health` after ~1.5 s, the window shows the `"Connecting to …"` overlay and lands directly on the live SPA **without ever showing `welcome.html?recover=1`**.
  - Add an e2e test proving that if a booting local daemon stays wedged past the grace window (or on a remote transient error that recovers within grace), the fallback / recovery path behaves cleanly (using an optional env override or short test fixture if needed, keeping runtime well within fast-feedback limits).
- **Desktop shell demo recording** (`app/desktop/tests/demo/`):
  - Per Constitution § PR Evidence, because this change touches `app/desktop/src/` with observable shell behavior, ensure a shell demo recording covers the behavior (or verify platform note if running on macOS — on Linux Xvfb `just demo` records the shell; on macOS document per Constitution § PR Evidence).

## Affected Memory

- `hexokit/desktop-shell`: (modify) Document the transient load-failure grace window (keeping the `"Connecting to <host>…"` overlay mounted while polling `/api/health` during daemon boot/restart before falling back to `welcome.html?recover=1`), local booting vs. genuinely-stopped classification, and the ramped recover health poll.

## Impact

- `app/desktop/src/views.ts` & `app/desktop/src/views.test.ts` — transient error classifier, grace-plan policy, ramped recover poll delay.
- `app/desktop/src/recover.ts` & `app/desktop/src/recover.test.ts` — `isSameLoopbackPort` helper.
- `app/desktop/src/main.ts` — `viewHasLoaded`, `loadGraceRetries`, `handleTransientLoadFailure`, `did-stop-loading` grace guard, `startRecoverHealthPoll` ramp.
- `app/desktop/src/window-open.ts` & `app/desktop/src/window-open.test.ts` — `isSameUrlNavigation` helper and unit tests.
- `app/desktop/tests/e2e/tab-deeplink.spec.ts` — e2e test proving `window.location.reload()` on a `/{server}/{N}` tab route genuinely reloads and never triggers the 8 s watchdog / recover page.
- `app/desktop/tests/e2e/dead-host-recovery.spec.ts` (+ stub helper if needed) — end-to-end verification of booting-daemon grace window without dead-host flash.
- `docs/memory/hexokit/desktop-shell.md` — memory hydration.
- No backend (`app/backend/`) or web SPA (`app/frontend/`) changes required.

## Open Questions

None — all design decisions were resolved in conversation and grounded against `app/desktop/src/main.ts` and `app/desktop/tests/e2e/dead-host-recovery.spec.ts`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Solve exclusively in the Desktop shell (option 1), with no backend `daemon.Restart` blocking or `serve.go` startup changes | Discussed — user explicitly confirmed "For the solution is just 1 ok?" → "yes, shape this into a fab change. Proceed" | S:95 R:95 A:95 D:95 |
| 2 | Certain | Reuse the existing `"Connecting to <host>…"` overlay (`connecting.ts`) as the visual buffer during the grace window rather than inventing a new UI screen | Existing shell overlay already renders dark/light-aware draggable spinner; keeping `loadPendingSince` set reuses it cleanly with zero new chrome | S:90 R:90 A:95 D:90 |
| 3 | Certain | Preserve immediate (0 ms grace) dead-host recovery when a cold local host has `rk-daemon` stopped or a stale port | Discussed — avoids regressing cold-launch "Start the daemon" UX and preserves all existing `dead-host-recovery.spec.ts` contracts | S:90 R:90 A:95 D:90 |
| 4 | Confident | Use 12 s booting grace for local hosts with `rk-daemon` running, 3 s handoff grace for warm local reloads, and 10 s grace for non-loopback (`*.ts.net`/remote) transient errors, polling at 300 ms | Matches observed 3–10 s restart/tsnet startup window while bounding worst-case wait near `HOST_LOAD_TIMEOUT_MS` (8 s); easily tuned as named constants | S:75 R:90 A:85 D:75 |
| 5 | Confident | Ramp `startRecoverHealthPoll` (`500 → 1000 → 2000 → 3000 ms`) via `setTimeout` instead of flat 3 s `setInterval`, keeping steady-state at 3 s | Preserves existing `"Checking again every 3 s"` copy while removing the up-to-3 s linger when a host comes back just after falling into recover | S:80 R:95 A:90 D:85 |
| 6 | Confident | Limit grace retries to connection-level transient Chromium error codes (`-102`, `-101`, `-100`, `-104`, `-324`, `-15`, `-21`, `-109`), excluding `ERR_TIMED_OUT` (`-7`), `ERR_NAME_NOT_RESOLVED` (`-105`), and TLS cert errors | `ERR_TIMED_OUT` already waited 8 s on the connecting overlay; DNS and cert failures are non-transient and should surface recover immediately | S:80 R:90 A:90 D:80 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
