# Intake: Update Chip Watch Link

**Change**: 261221-8xql-update-chip-watch-link
**Created**: 2026-12-21

## Origin

> [screenshot of top bar showing the green `updating…` chip with spinner]
> "this updating button here should link to the rk-daemon workspace's rk-update tab - so you can see what's happening in the background if you click it."

Conversational exploration under `/fab-discuss` followed by user approval ("yes to both design qns.", then "proceed"). Key decisions confirmed with the user:

1. Lift `{ updating, watchTarget }` into `SessionContext` so `UpdateChip`, `TopBarOverflowMenu`'s version row, `⌘K` `HexoKit: Update Now`, and the check toast's `"Update Now"` action all stay in sync across bar↔menu overflow transitions and palette-initiated updates.
2. Keep the initial `"rk-jobs:update is running"` info toast with its `"Watch"` action on a `202` fresh spawn unchanged — the clickable `updating…` chip complements it as a persistent affordance for the whole duration of the update.
3. Target the live `watch` payload returned by `POST /api/update` (`{ server: "rk-daemon", session: "rk-jobs", window: "update", window_id: "@N" }`), navigating to `/$server/$window` (`{ server: watch.server, window: watch.window_id }`) — the current `rk-jobs:update` window on the `rk-daemon` workspace (note: `rk-update` was the older pre-`rk-jobs` name).

## Why

1. **Pain point**: Clicking the top-bar `UpdateChip` (or the overflow menu's update row) triggers `POST /api/update`, which already spawns the update in a watchable tmux window (`rk-daemon` → `rk-jobs` → `update`) and returns `watch: { server, session, window, window_id }`. However, `useUpdateClick` only passes `result` to `consumeUpdateWatchTarget` (which pops a transient ~5s toast on `202`) and discards `result.watch`. Meanwhile, both `UpdateChip` and `TopBarOverflowMenu`'s version row set `disabled={updating}`, leaving a prominent green `updating…` button in the top bar that is dimmed and unclickable (`disabled:cursor-not-allowed`). Once the toast disappears — or if the user clicks away and later wants to check on the background update — there is no direct way from the `updating…` button to open the job terminal.
2. **Consequence of inaction**: Users watching an upgrade stall or take a long time have to manually hunt for the `rk-daemon` workspace and `rk-jobs:update` tab in the sidebar, despite staring at a green `updating…` button in the top bar. Additionally, because `updating` is currently local `useState` inside `useUpdateClick`, resizing the top bar across the overflow boundary loses the `updating…` state, and triggering `HexoKit: Update Now` from the command palette or check toast never reflects `updating…` on the top-bar chip.
3. **Why this approach**: The backend already returns the authoritative `UpdateWatchTarget` on every `202 updating` and `200 already-running` response from `POST /api/update` — no backend or API changes are needed. Lifting `{ updating, updateWatchTarget }` into `SessionContext` (with a local fallback in `useUpdateClick` for isolated/standalone test mounts) gives every update surface one consistent source of truth, keeps the single-flight guard while the POST itself is in flight, and turns the `updating…` button/row into a live jump link the instant `watch` arrives.

## What Changes

### 1. Shared Update-in-Flight & Watch State in `SessionContext`

In `app/frontend/src/contexts/session-context.tsx`:

- Add shared state on `SessionProvider`:
  - `updating: boolean` (default `false`)
  - `updateWatchTarget: UpdateWatchTarget | null` (default `null`)
  - `updateClickKeyRef: Ref<string | null | undefined>` tracking the effective composite update key at the moment an update was triggered (mirroring the existing `clickKeyRef` siblings-only completion baseline).
- Expose `updating` and `updateWatchTarget` on `SessionContextType` (with defaults `false` and `null` in `StandaloneSessionContextProvider` and `useUpdateNotification()`).
- Wrap `SessionProvider`'s `updateNow` and `forceUpdateNow` so ANY UI trigger (`UpdateChip`, `TopBarOverflowMenu`, `⌘K` `HexoKit: Update Now`, or the check toast's `"Update Now"` action) updates the shared state:
  - Before invoking `triggerUpdate(opts)` / `triggerForceUpdate(opts)`: stamp `updateClickKeyRef` with the current effective composite key (derived via `deriveUpdateFeed` over the current ambient + manual feeds — or accept an optional baseline key, keeping `updateNow`/`forceUpdateNow`'s public signature backward-compatible), set `updating = true`, and clear any stale `updateWatchTarget = null`.
  - On resolve with `result`: if `result.watch` is present, store `setUpdateWatchTarget(result.watch)`. Keep `updating = true` (until reload or key change). Return `result` unchanged.
  - On reject: clear `updating = false`, `updateWatchTarget = null`, `updateClickKeyRef.current = undefined`, and rethrow so callers still toast the error.
- Add a `useEffect` in `SessionProvider` keyed on `[updating, effectiveKey]`: when `updating` is true and `effectiveKey !== updateClickKeyRef.current` (the R13 siblings-only post-remediation re-check completion signal — including clearing to `null`), reset `updating = false`, `updateWatchTarget = null`, and `updateClickKeyRef.current = undefined`.
- Return `updating` and `updateWatchTarget` from `useUpdateNotification()` alongside the existing fields. Leave `showChip` semantics completely unchanged so `use-screen-break-triggers.ts` (the `peek` Easter egg) is unaffected.

### 2. Click-to-Watch Behavior in `useUpdateClick`

In `app/frontend/src/hooks/use-update-click.ts`:

- Update `useUpdateClick()`'s return shape to:
  ```ts
  {
    updating: boolean;
    watchTarget: UpdateWatchTarget | null;
    triggerUpdate: () => void;
  }
  ```
- Combine context-owned state (`ctxUpdating`, `ctxWatchTarget` from `useUpdateNotification()`) with a local-state fallback (`localUpdating`, `localWatchTarget`) so:
  - Inside a real `SessionProvider`, `updating` and `watchTarget` reflect the shared host-tab update state across all surfaces and mounts.
  - Inside isolated unit tests (mocked `useUpdateNotification` or `StandaloneSessionContextProvider` with a custom `vi.fn()` `updateNow`), local state seamlessly tracks `updating` and `watchTarget` from the resolved `UpdateTriggerResult`, preserving existing test compatibility while also supporting watch-click tests.
  - Effective values: `const updating = ctxUpdating || localUpdating;` and `const watchTarget = ctxWatchTarget ?? localWatchTarget;`.
- Update `triggerUpdate` click behavior:
  - **When `updating && watchTarget` is present**: navigate straight to the live job window via `navigate({ to: "/$server/$window", params: { server: watchTarget.server, window: watchTarget.window_id } })` and return (do NOT fire a second `POST /api/update`).
  - **When `updating && !watchTarget`** (POST still in flight, or old daemon that returned no `watch` field): remain a single-flight no-op.
  - **When `!updating`** (idle): run the existing major-update confirm intercept + `run()` flow unchanged; on resolve, record `result.watch ?? null` into `localWatchTarget` (when non-null) and call `consumeUpdateWatchTarget(result, navigate, addToast)` as before — keeping the initial `"rk-jobs:update is running"` `[Watch]` toast on `202` and immediate navigation on `200 already-running`.
  - **On error**: clear local `updating`, `watchTarget`, and `clickKeyRef`, and surface the error toast as before.
  - **On effective `key` change while `localUpdating`**: clear `localUpdating`, `localWatchTarget`, and `clickKeyRef` (R13 siblings-only completion).

### 3. Top-Bar `UpdateChip` & Registry Visibility

In `app/frontend/src/components/top-bar.tsx`:

- Read `updating` from `useUpdateNotification()` alongside `showChip` in `TopBar`.
- Registry entry `update-chip`: set `hidden: !showChip && !updating` so that an active update triggered from `⌘K` (even if the update notice had been dismissed or was a patch-only force update) still surfaces the clickable `updating…` chip in the top bar (and overflows cleanly into `TopBarOverflowMenu` when narrow).
- In `UpdateChip()`:
  - Destructure `{ updating, watchTarget, triggerUpdate } = useUpdateClick()`.
  - Hide gate: `if (!updating && (!showChip || tools.length === 0)) return null;` (when `updating` is true, always render the `updating…` form even if `tools` is empty from a palette force-update).
  - Button disabled condition: `disabled={updating && !watchTarget}` (disabled while POST is in flight or against an old daemon without `watch`; **enabled and clickable** once `watchTarget` is available, with full opacity and pointer cursor rather than `disabled:opacity-60 disabled:cursor-not-allowed`).
  - Tooltip & `aria-label`:
    - When `updating && watchTarget`: tooltip and `aria-label` clearly describe the watch link — e.g. `Updating… — click to watch ${watchTarget.session}:${watchTarget.window}` (concise, self-explanatory, naming the job tab).
    - When `updating && !watchTarget`: keep tooltip `"Updating…"` and `aria-label="Updating HexoKit"` (exact match with the pre-response / old-daemon disabled state).
    - When `!updating`: unchanged `restLabel`.
  - Visible content while `updating`: keep `<LogoSpinner size={12} />` + `<span>{"updating\u2026"}</span>` unchanged; keep `✕` dismiss button hidden while `updating`.

### 4. Overflow-Menu Version Row Parity

In `app/frontend/src/components/top-bar-overflow-menu.tsx`:

- Destructure `{ updating, watchTarget, triggerUpdate } = useUpdateClick()`.
- Update `asUpdateSurface` so an actively running update whose chip is overflowed (or not in-bar) renders the `updating…` update row:
  ```ts
  const asUpdateSurface =
    (updating && (updateOverflowed || !showChip)) ||
    (tools.length > 0 && (updateOverflowed || (qualifies && !showChip)));
  ```
- On the `versionNode` `<button role="menuitem">`:
  - `disabled={updating && !watchTarget}` (clickable once `watchTarget` is known; clicking invokes `triggerUpdate`, which navigates to `/$server/$window`, and the menu container's `role="menuitem"` click handler closes the menu).
  - `aria-label={updating ? (watchTarget ? `Updating… — click to watch ${watchTarget.session}:${watchTarget.window}` : "Updating HexoKit") : updateLabel}`.

### 5. Palette & Check-Toast Trigger Consistency

- In `app/frontend/src/hooks/use-update-check.ts`: wire `consumeUpdateWatchTarget(result, navigate, addToast)` on the check toast's `"Update Now"` action `.then(...)` too, so every update trigger (`UpdateChip`, `TopBarOverflowMenu`, `⌘K HexoKit: Update Now`, check-toast `"Update Now"`) behaves identically: sets shared `updating` + `watchTarget` via `SessionContext`, shows the `"Watch"` toast on `202` (or navigates on `200 already-running`), and lights the clickable `updating…` chip in the top bar.

### 6. Verification & PR Evidence

- Unit tests:
  - `app/frontend/src/hooks/use-update-click.test.tsx`: verify `watchTarget` is exposed after `202` with `watch`, second click while `updating && watchTarget` navigates to `/$server/$window` (`rk-daemon`, `@5`) without firing a second `updateNow` POST, click while POST is still pending (`!watchTarget`) remains single-flight no-op, old daemon (`watch` absent) keeps `watchTarget === null` and no-ops, and key change clears both `updating` and `watchTarget`.
  - `app/frontend/src/components/top-bar.update-chip.test.tsx`: verify `UpdateChip` is disabled while POST is in flight, becomes **enabled** once `202` resolves with `watch`, clicking the enabled `updating…` chip navigates to `rk-daemon` / `@5` without calling `updateNow` again, remains disabled when `watch` is omitted, and renders the clickable `updating…` chip when `updating` is true via `SessionContext` even without `tools` (palette force-update).
  - `app/frontend/src/components/top-bar-overflow-menu.test.tsx` (or `top-bar.update-chip.test.tsx`): verify the overflow-menu version row mirrors the same enabled-with-`watchTarget` click-to-navigate behavior.
  - `app/frontend/src/contexts/session-context.test.tsx`: verify `SessionProvider`'s `updateNow`/`forceUpdateNow` populates shared `updating` + `updateWatchTarget`, clears on error, and clears on effective key change.
- E2E / Demo recording (Constitution § PR Evidence):
  - Playwright e2e coverage and `just demo` web recording (desktop + mobile) showing clicking the update button → `updating…` chip becomes clickable → clicking `updating…` navigates to the `rk-daemon` `rk-jobs:update` terminal tab (with `--before` comparison showing the previously disabled `updating…` chip).

## Affected Memory

- `hexokit/ui/updates-and-notifications`: (modify) Document shared `updating` + `updateWatchTarget` state on `SessionContext` / `useUpdateNotification()`, `useUpdateClick()` returning `watchTarget` and routing clicks while updating to `/$server/$window`, enabled-when-watchTarget behavior on `UpdateChip` and `TopBarOverflowMenu`'s version row, and top-bar `updating…` chip visibility during palette-triggered updates.

## Impact

- **Frontend files**:
  - `app/frontend/src/contexts/session-context.tsx` (+ `session-context.test.tsx`)
  - `app/frontend/src/hooks/use-update-click.ts` (+ `use-update-click.test.tsx`)
  - `app/frontend/src/hooks/use-update-check.ts` (+ `use-update-check.test.tsx`)
  - `app/frontend/src/components/top-bar.tsx` (+ `top-bar.update-chip.test.tsx`)
  - `app/frontend/src/components/top-bar-overflow-menu.tsx` (+ `top-bar-overflow-menu.test.tsx`)
  - Playwright e2e / demo spec under `app/frontend/tests/`
- **Backend**: None — `POST /api/update` already returns `watch: { server: "rk-daemon", session: "rk-jobs", window: "update", window_id: "@N" }`.
- **Routes / API / Config**: No new routes, endpoints, or settings keys (Constitution IV).

## Open Questions

None — all design questions were resolved in conversation before intake creation.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Navigate to `watch.server` (`rk-daemon`) and `watch.window_id` (`@N`, the `rk-jobs:update` tab) via `/$server/$window` using the `watch` payload returned by `POST /api/update` | Discussed — user requested linking the `updating…` button to the `rk-daemon` update tab; backend already returns `watch` with `{ server: "rk-daemon", session: "rk-jobs", window: "update", window_id }` and `consumeUpdateWatchTarget` uses this exact route | S:95 R:95 A:95 D:95 |
| 2 | Certain | Lift `updating` and `updateWatchTarget` into `SessionContext` so `UpdateChip`, `TopBarOverflowMenu`, `⌘K` `HexoKit: Update Now`, and check-toast `"Update Now"` share state | Discussed — user explicitly answered yes to lifting update state into `SessionContext` | S:95 R:90 A:95 D:95 |
| 3 | Certain | Keep the initial `"rk-jobs:update is running"` `[Watch]` info toast on `202` fresh spawn unchanged | Discussed — user explicitly answered yes to keeping the initial Watch toast alongside the clickable chip | S:95 R:95 A:95 D:95 |
| 4 | Confident | Surface the clickable `updating…` chip in `TopBar` whenever `updating` is true (even if `showChip` was false, e.g. palette force-update on a dismissed or patch-only update) without mutating `showChip` itself | Keeps `use-screen-break-triggers` (`peek` egg) untouched while ensuring any UI-initiated update provides the live watch link in the top bar | S:75 R:90 A:90 D:85 |
| 5 | Confident | Keep `UpdateChip` and `TopBarOverflowMenu` as `<button>` elements navigating via TanStack Router (`navigate({ to: "/$server/$window", ... })`) rather than switching to `<a>` tags | Preserves `controlClass` / control-gallery styling, `role="menuitem"` close-on-click contract in `TopBarOverflowMenu`, and matches `consumeUpdateWatchTarget`'s existing navigation mechanism | S:70 R:90 A:90 D:80 |
| 6 | Confident | Keep local state fallback in `useUpdateClick` alongside `SessionContext` state | Preserves isolated unit tests that mock `useUpdateNotification` or use `StandaloneSessionContextProvider` with a raw `vi.fn()` `updateNow` | S:70 R:90 A:95 D:90 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
