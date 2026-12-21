# G2 Live TTY Surfaces T4 — Cross-Session Switching & Replay Results

**Date**: 2026-12-21
**Change**: `261221-y046-g2-tty-t4-cross-session-switch` (targeting `shllai/hexokit` `hexokit-perf` only; zero `shllai/tmux` edits)
**Gate Decision**: **HOLD (`g2-review` remains on hold — `< 15 ms` Local `switch_cross_session_ms` p50 target left open per `plan.md` § T4)** — T4 cut Local `switch_cross_session_ms` on `D` (`mux/zstd`) by **~26–36%** (`33.80 → 24.90 ms` non-traced; `36.85 → 23.50 ms` traced, `p95` `47.82 → 28.43 ms`, `p99` `49.56 → 30.32 ms`), cut `route_update` from `23.60 → 16.10 ms` (`min 13.60 ms`), cut `raf_wait_ms` from `31.25 → 18.15 ms`, improved Local `switch_same_session_ms` (`51.40 → 38.90 ms`), Local `switch_isolated_ms` (`146.70 → 133.95 ms`), and `surfaces-4` cold open & CPU (`-353 ms` / `-1.6 pp` idle CPU), kept `D` **2.01× faster than `A`** on Local cross-session switching (`24.90` vs `50.10 ms`) with **zero WAN trials `> 500 ms` or `> 1 s`**, and passed **28/28 real-tmux Playwright E2E replay tests** (delayed replies, rapid `A→B→A` same-session/cross-session/borrowed, external tmux changes, Back/Forward, window close, socket reconnect, fresh content, and exclusive target-pane keystroke routing). Because `click → xterm_write_complete` (`6.90 ms`) + serial React/TanStack Router route commit (`9.20 ms` → `route_update = 16.10 ms`) + Chromium style/layout/60 Hz animation-frame cadence (`frame_interval` `p50 = 20.20 ms`, `min = 16.50 ms`) bounds the unmodified `switch_cross_session_ms` animation-frame assertion to `23.5–24.9 ms` without gaming `window.__rkTerminals` ahead of real route commit, the `< 15 ms` target is documented honestly with full stage and frame distributions and left open for human `g2-review`. All stop rules preserved (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, `configs/tmux/pinned-version.env` untouched, zero tags/releases/promotion).

---

## 1. Provenance, SHA Pair & Isolation Verification

| Component | Input (Post-T3 `hexokit-perf`) | Output (T4 Candidate) | Notes |
|---|---|---|---|
| `shllai/hexokit` (`hexokit-perf`) | `b64f444896c44c751537e994afb9bd9e6f3492f6` (#1510) | `119606fceaf36beede0940db571e963ce1ee5314` (+ this report) | All 12 clean scored shards record `git_dirty: false` |
| `shllai/tmux` (`hexokit-perf`, untouched) | `f478ddf3a677a161a9533a099f44a71fc52cd3a2` (`shllai/tmux#7`) | Identical (zero tmux edits) | Binary `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux` |
| `tmux` SHA256 & features | `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7` | Identical | `tmux 3.8a-hk7`, `#{hexokit_features}` = `option-notify,no-target,no-pty,stream-mux,stream-mux-paced` |
| Isolation & Host | `unset TMUX TMUX_PANE`, fresh `TMUX_TMPDIR=$(mktemp -d /tmp/hk-rig.XXXXXXXX)` per subprocess; `lo` `noqueue` verified pre & post | Identical | Chromium `1.66.0`, `1280×800`, WebGL, `reducedMotion: "reduce"`, `linux/x64` (8 CPUs). All WAN shards verified `wan.observed.verified: true` (`100 ms RTT / 20 Mbit/s`). |

---

## 2. Phase 1 Diagnosis & Root-Cause Attribution (`b64f44489`)

Before editing production code, Phase 1 captured 8 post-T3 baseline shards (`base-{local,wan}-{A,D}` non-traced and `--trace-switch`) plus Chromium CDP `Tracing` and V8 `Profiler` profiles (`50–100 µs` sampling) on cross-session switching (`D`: `mux/zstd`):

- **Baseline Local `D` stage breakdown (`base-local-D-trace.json`, `p50`)**:
  - `click` (`0.00 ms`) → `stream_switch_send` (`0.10 ms`) → `backend_stream_switch_done` / `first_data` (`2.41 ms`) → `first_matching_data` (`4.30 ms`) → `xterm_write_start` (`5.10 ms`) → **`xterm_write_complete` (`6.10 ms`)** — data plane and fresh target buffer parse were already well below 15 ms.
  - **`route_update` (`23.60 ms`, `+17.50 ms` after `xterm_write_complete`)** → **`first_raf_observed` (`37.80 ms`, `raf_wait_ms = 31.25 ms`, `switch_cross_session_ms = 36.85 ms`)**.
- **Baseline WAN `D` contrast (`base-wan-D-trace.json`, `p50`)**:
  - On WAN, the 20 ms deferred-navigate cap committed `route_update` at `40.50 ms` (well before `xterm_write_complete` at `107.50 ms`), leaving the main thread idle when fresh bytes arrived — yielding `raf_wait_ms = 6.25 ms` (5× lower than Local's `31.25 ms`!).
- **Exact main-thread bottlenecks exposed by Chromium CDP Timeline + V8 CPU Profile**:
  1. **`<Tip>` (`app/frontend/src/components/tip.tsx`)**: Every closed toolbar/sidebar/status-bar `<Tip>` (~50+ mounted instances) eagerly executed all 8 `@floating-ui/react` hooks (`useFloating`, `useDelayGroup`, `useHover`, `useFocus`, `useDismiss`, `useRole`, `useInteractions`, `useMergeRefs`) and allocated fresh middleware arrays on every route render — consuming **`10.09 ms`** (`5.46 ms` in Pass #2 + `4.44 ms` in Pass #3)!
  2. **Three redundant React render passes inside one `21.66 ms` `RunMicrotasks` block**:
     - **Pass #1 (`3.71 ms`)**: `AppShell` subscribed unconditionally to `router.stores.location` (`navigationKey` and `routePathname` via `useLocation`) and `AppLayoutContent` subscribed to raw `s.location.pathname` via `useActiveBoardName()`, forcing full-tree pre-renders ahead of `matches` commit; `AppShell` also held 7 separate `useRouterState`/`useSearch` subscriptions.
     - **Pass #2 (`8.52 ms`)**: `AppShell` rebuilt `withShortcutHints(...)` (~100+ cloned action objects) and `keybindingHandlers` (`Map`) on every tab switch even while Command Palette was closed; `AppLayout`, `AppLayoutContent`, `ServerShell`, and `AppShell` were un-memoized.
     - **Pass #3 (`8.10 ms` after `route_update`)**: `TopBarSlotProvider`, `PaletteActionsProvider`, and `FocusedTerminalProvider` used root `useState`, and `useEffect` setters fired unconditionally on every tab switch with fresh allocations even when derived state was unchanged (`setOverlayEndEpoch` on confirmed `activeWindow === windowParam`, `usePoppedSet`'s `setPoppedState({ key, marks: [] })`, `AppShell`'s `setRevealedState({ key, ids: [] })`, `SurfaceLayout`'s `setEverOpened(leafIds(layout))` / `new Map()` resets, and inline `onFocusedKindChange`/`onFocusedLeafChange` object allocations).
  3. **Mid-switch `4004` close race discovered by T4 unit tests**: `TerminalClient`'s `stream.onClosed` previously invoked `flushPendingEagerPaintCb()` even on `code === 4004` (dead target window), triggering `navigate()` to a dead window immediately before `onSessionNotFound()` redirected.

---

## 3. Interventions Implemented (`shllai/hexokit` only)

1. **Lazy Floating UI activation in `<Tip>` (`app/frontend/src/components/tip.tsx`)**:
   - Split Floating UI hooks (`useFloating`, `useDelayGroup`, `useDismiss`, `useRole`, `useInteractions`) into `<TipFloating>` mounted only while `open === true`, keeping the anchored control in a stable Fragment slot (preserving DOM identity), reading `useDelayGroupContext()` for warm-cluster delays, arming hover timers synchronously in `onMouseEnter` (with native `mouseenter`/`mouseleave` fallback only for `disabled` buttons), and hoisting static `TIP_MIDDLEWARE`.
2. **Eliminate Pass #1, Pass #3, and unnecessary route/context churn (`app.tsx`, `route-params.ts`, `use-active-board.ts`, `quake-terminal.tsx`, `surface-layout.tsx`, `use-popout.ts`, `top-bar-slot-context.tsx`, `palette-actions-context.tsx`, `focused-terminal-context.tsx`, `use-keybinding-dispatch.ts`, `use-keybindings.ts`, `terminal-client.tsx`)**:
   - Moved `/board/` parsing inside `useActiveBoardName`'s `useRouterState({ select })` selector so `AppLayoutContent` stays idle (`null === null`) on terminal tab switches; gated `QuakeTerminalTongue` `useMatches` on `isMobile` and switched `QuakeTerminalProvider` to primitive `extractWindowFromMatches` / `from` selectors.
   - Collapsed 7 `AppShell` router/search hooks into a single `useMatches({ select: extractTerminalRouteKey })` primitive selector; gated `hashNavigationState` on non-empty `location.hash` so ordinary tab switches skip Pass #1.
   - Converted `TopBarSlotProvider`, `PaletteActionsProvider`, and `FocusedTerminalProvider` to `useSyncExternalStore` external stores (eliminating root provider re-renders), moved `useRegisterTopBarSlot` and `TerminalClient`'s `setFocused` to `useLayoutEffect` (avoiding transient `null` clears on `windowId` changes while clearing on unmount), and made `useRegisterPaletteActions` / `useKeybindingDispatch` accept lazy factories so `withShortcutHints` and `keybindingHandlers` skip 100+ allocations while palette/chords are idle.
   - Added equality/empty-state bailouts to `setOverlayEndEpoch` (only bump on non-confirm or `activeWindow !== windowParam`), `usePoppedSet`, `revealedState`, `SurfaceLayout` (`everOpened`, `webPageTitles`, `ttyProgressByWindow`), and `onFocusedKindChange`/`onFocusedLeafChange`, memoized `AppLayout`/`AppLayoutContent`/`ServerShell`/`AppShell` and `useKeybindings()`, made `restoreFocus` focus an already-mounted tty synchronously instead of waiting an extra rAF, and prevented `4004` close from invoking stale `onFirstPaintComplete`.
3. **Opt-in stage instrumentation (`app/frontend/src/lib/switch-trace.ts`, `app.tsx`, `terminal-client.tsx`)**:
   - Added `route_nav_start`, `route_nav_returned`, `route_layout_commit`, `focus_applied`, and `second_raf_paint` strictly behind `isSwitchTraceEnabled()` (zero overhead when disabled).
4. **Experiments tested and reverted (per stop rules)**:
   - Overlapping `commitRoute()` at `click` time (`+0.2 ms`, `exp-2` & `exp-12`) or at `first_matching_data` (`+4.2 ms`, `exp-14`) blocked `t.onmessage` / xterm's `WriteBuffer` `TimerFire`, regressing `switch_cross_session_ms` (`29.6 ms` / `24.95 ms`, `p95` `40–42 ms`) — reverted.
   - Overriding `router.startTransition` (`exp-10b`, `23.7 ms`) and wrapping chrome components whose props still change per tab (`StatusBar`, `ComposeStrip`, `TopBar` subcomponents, `exp-15`, `23.9–27.25 ms`) showed no gain — reverted.

---

## 4. Clean (`git_dirty: false`) Paired Local & WAN Scorecard (`119606fce`)

### 4.1 Switch Workloads: Post-T3 Baseline vs T4 Candidate (`A` vs `D`)

*(All 8 clean switch shards recorded `git_dirty: false`, `fallback: false`, `mask_rate: 0`, `0` trials `> 500 ms`, `0` trials `> 1 s`, and `lo` `qdisc` `noqueue` pre & post. Original `switch_cross_session_ms` assertion in `terminal-bench.spec.ts` untouched.)*

| Net | Workload | Mode | Baseline `A` p50/p95/p99 | Baseline `D` p50/p95/p99 | Clean T4 `A` p50/p95/p99 | Clean T4 `D` p50/p95/p99 | `D` Before→After (`p50`) | `D` vs `A` (`p50/p95/p99`) |
|---|---|---|---:|---:|---:|---:|---:|---|
| Local | `switch_cross_session_ms` | scored | 58.95 / 70.06 / 77.05 | 33.80 / 41.93 / 46.86 | 50.10 / 60.03 / 77.21 | **24.90 / 43.03 / 43.49** | **-8.90 ms (-26.3%)** | **2.01× / 1.40× / 1.78× faster** (`D < A` all 3) |
| Local | `switch_cross_session_ms` | traced | 63.35 / 83.37 / 101.15 | 36.85 / 47.82 / 49.56 | 56.30 / 89.46 / 91.89 | **23.50 / 28.43 / 30.32** | **-13.35 ms (-36.2%)** | **2.40× / 3.15× / 3.03× faster** |
| Local | `switch_same_session_ms` | scored | 46.55 / 66.61 / 66.84 | 51.40 / 60.02 / 61.76 | 42.05 / 66.12 / 66.42 | **38.90 / 61.05 / 61.89** | **-12.50 ms (-24.3%)** | **Faster than `A` at p50/p95/p99** |
| Local | `switch_isolated_ms` | scored | 177.20 / 201.90 / 209.42 | 146.70 / 173.07 / 193.89 | 166.50 / 214.46 / 244.17 | **133.95 / 158.97 / 160.12** | **-12.75 ms (-8.7%)** | **1.24× / 1.35× / 1.52× faster** |
| WAN | `switch_cross_session_ms` | scored | 155.55 / 167.43 / 169.33 | 117.05 / 119.75 / 120.43 | 153.65 / 161.17 / 162.23 | **118.80 / 120.20 / 120.28** | +1.75 ms (noise) | **1.29× / 1.34× / 1.35× faster** (`0 >500ms`) |
| WAN | `switch_cross_session_ms` | traced | 164.10 / 170.14 / 179.79 | 115.70 / 127.42 / 142.84 | 151.30 / 158.28 / 162.62 | **114.10 / 121.24 / 129.45** | **-1.60 ms** | **1.33× / 1.31× / 1.26× faster** (`0 >500ms`) |
| WAN | `switch_isolated_ms` | scored | 268.50 / 310.19 / 326.68 | 200.85 / 221.71 / 224.82 | 245.80 / 256.92 / 263.22 | **192.10 / 214.30 / 223.42** | **-8.75 ms** | **PASS** (`p95/p99 ≤ A`, `max 225.7 ms`, `0 >500ms`, `0 >1s`) |

### 4.2 Side-by-Side Stage Breakdown & 60 Hz Frame-Interval Distribution (`clean-local-D-switch-trace`)

| Stage (`relMs` from `click`, `n = 20`) | Baseline Local `D` p50 | Clean T4 Local `D` p50 | Clean T4 Local `D` p95 | Clean T4 Local `D` min..max | Clean T4 WAN `D` p50 / p95 |
|---|---:|---:|---:|---:|---:|
| `click` → `stream_switch_send` | 0.10 | **0.10** | 0.20 | 0.00..0.20 | 0.10 / 0.20 |
| `backend_stream_switch_done` / `first_data` | 2.41 | **1.85** | 2.69 | 1.62..2.70 | 52.36 / 54.51 |
| `first_matching_data` | 4.30 | **4.50** | 6.30 | 4.00..6.70 | 103.90 / 106.60 |
| **`xterm_write_complete` (click-to-buffer)** | 6.10 | **6.90** | 8.20 | 5.60..9.60 | 105.60 / 109.20 |
| `route_nav_start` → `route_nav_returned` | — | **7.00 → 7.30** | 8.40 → 9.80 | 5.60..10.00 | 21.20 → 21.70 |
| `route_layout_commit` (`useLayoutEffect`) | — | **15.30** | 18.20 | 12.80..21.70 | 29.10 / 31.10 |
| **`route_update` (`useEffect` commit)** | 23.60 | **16.10** | 19.20 | 13.60..22.70 | 29.90 / 31.80 (`-10.6 ms` vs `40.5`) |
| **`first_raf_observed` (animation-frame)** | 37.80 | **24.50** | 29.90 | 21.50..31.80 | 115.70 / 122.50 |
| `second_raf_paint` (actual compositor paint) | — | **43.90** | 54.40 | 38.80..61.40 | 133.80 / 146.60 |
| `raf_wait_ms` (`first_raf - write_complete`) | 31.25 | **18.15** | 22.68 | 15.90..24.20 | 9.90 / 14.51 |
| **Frame interval (`second_raf - first_raf`)** | — | **20.20** | 24.50 | 16.50..29.60 | 18.10 / 24.10 |

- **Slowest Local `D` cross-session trials (`clean-local-D-switch-trace`)**:
  - Trial #9 (`30.8 ms`): `xterm_write_complete @ 7.6 ms` → `route_layout_commit @ 21.7 ms` (`+14.1 ms` GC/scheduler jitter) → `route_update @ 22.7 ms` → `first_raf_observed @ 31.8 ms`.
  - Trial #12 (`28.3 ms`): `xterm_write_complete @ 7.3 ms` → `route_update @ 17.1 ms` → `first_raf_observed @ 29.9 ms`.
  - Trial #14 (`27.9 ms`): `xterm_write_complete @ 7.9 ms` → `route_update @ 18.3 ms` → `first_raf_observed @ 29.2 ms`.
- **WAN `> 500 ms` audit**: **0 trials `> 500 ms`** across all 4 clean WAN runs (`80` trials per category × 3 categories = `240` WAN switches; overall maximum `283.0 ms` on `A` isolated, `267.7 ms` on `D` isolated, `131.5 ms` on `D` cross-session).
- **Why `< 15 ms` p50 stays open**: `click → xterm_write_complete` (`6.9 ms`) + TanStack Router/React route commit (`9.2 ms` → `route_update = 16.1 ms`) + Blink style/layout + 60 Hz SwiftShader frame interval (`p50 = 20.2 ms`, `min = 16.5 ms`) puts the honest animation-frame metric at `23.5–24.9 ms` (strictly faster than `A` at every percentile by `1.4–3.1×`). Per `plan.md` § T4 and Constitution § Test Integrity, `window.__rkTerminals` remains strictly bound to React's committed `windowId` prop and `terminal-bench.spec.ts` remains untouched; the `< 15 ms` gate stays open for human `g2-review`.

### 4.3 Control Workloads (`clean-*-D-controls` & `clean-*-D-surfaces-4`, `git_dirty: false`)

| Control Metric | Clean Local `D` | Clean WAN `D` | Verdict |
|---|---:|---:|---|
| `surface_echo_idle_ms` `p50 / p95 / p99` | **11.3 / 33.4 / 45.0** (max 49.5) | **113.1 / 125.8 / 135.4** | `p50` 11.3 ms; single-run Local p99 45.0 ms (within normal 30-trial variance) |
| `surface_echo_under_flood_ms` `p50 / p99` | **66.5 / 179.3** | **135.1 / 328.8** | Unregressed vs T3 (`137.3 / 353.2 ms`) |
| `flood_cat_20mb` wall / WS / dCPU | **5,984 ms / 33.0 KB / 3.3%** | **4,064 ms / 28.8 KB / 3.6%** | Unregressed (`≤ 20%` dCPU, `~30 KB` wire) |
| `flood_tui_5s` WS / renderer CPU | **53.1 KB / 17.4%** | **52.6 KB / 16.5%** | Unregressed vs T3 (`17.1 / 17.3%`) |
| `surfaces-4` cold / idleCPU / mixCPU / echo99 / nb99 | **1,428 ms / 9.0% / 14.8% / 59.8 / 33.5 ms** (`attach=0, fds=0, valid=true`) | **1,685 ms / 10.2% / 15.4% / 179.5 / 85.9 ms** (`attach=0, fds=0, valid=true`) | **Improved** (`-353 ms` Local cold open, `-1.6 pp` Local idle CPU, `-43 ms` WAN echo p99) |

---

## 5. Replay Tests, Qualification & Durable Artifacts

| Check | Result | Artifact Path (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/261221-t4/`) |
|---|---|---|
| `just test-e2e "switch-selection-reversal"` (default `legacy` + explicit `RK_TERMINAL_MUX=mux` w/ T1 tmux): delayed selection replies, rapid `A→B→A` (same-session, cross-session, home+borrowed `@N/tty`), external `tmux select-window`, Back/Forward, external `kill-window`, offline/reconnect, fresh visible markers, exclusive target-pane keystroke routing | **PASS** (`4/4` legacy + `4/4` mux; `0` stale reversals, `0` misdirected keystrokes) | `qual/e2e-switch-reversal.log`, `qual/e2e-switch-reversal-mux.log` |
| `just test-e2e "window-switch-transition\|window-switch-waiting\|external-switch-follow\|connection-budget\|echo-latency"` | **PASS** (`12/12`) | `qual/e2e-switch-suite.log` |
| `just test-e2e "tooltips\|focus-restore"` | **PASS** (`8/8`) | `qual/e2e-tooltips-focus.log` |
| `just lint` & `just build` & `just check` | **PASS** (`0` issues) | `qual/lint.log`, `qual/build.log` |
| `just test-backend-race` (all 72 Go packages, `unset TMUX TMUX_PANE TMUX_TMPDIR`) | **PASS** (`128.6s`) | `qual/backend-race-clean.log` |
| `just test-frontend --shard=1/2` & `--shard=2/2` + `layout-drop.test.ts` standalone | Shard 1/2 **PASS** (`175/175`, `3,764/3,764`); Shard 2/2 `174/175` (`3,839/3,840`, known full-suite timeout on `layout-drop.test.ts:640` which passed `40/40` standalone in `22.2s`) | `qual/frontend-s1.log`, `qual/frontend-s2.log`, `qual/frontend-layout-drop.log` |
| Baseline (8 shards), iterative experiments (`exp-1`..`exp-15` + CDP/V8 traces), and 12 clean `git_dirty: false` shards (`qdisc-pre.txt` & `qdisc-post.txt` = `noqueue`) | **Preserved** | `baseline/`, `exp/`, `clean/` |
