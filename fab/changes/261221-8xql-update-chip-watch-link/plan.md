# Plan: Update Chip Watch Link

**Change**: 261221-8xql-update-chip-watch-link
**Intake**: `intake.md`

## Requirements

### HexoKit UI: Update Chip Watch Link & Shared Update State

#### R1: Shared update-in-flight and watch-target state in `SessionContext`
`SessionProvider` (`app/frontend/src/contexts/session-context.tsx`) MUST own `updating: boolean` and `updateWatchTarget: UpdateWatchTarget | null` state, expose them on `SessionContextType` and `useUpdateNotification()`, and wrap `updateNow` and `forceUpdateNow` so every UI update trigger (`UpdateChip`, `TopBarOverflowMenu`, `⌘K` `HexoKit: Update Now`, and check-toast `"Update Now"`) updates the shared state. `showChip` semantics MUST remain unchanged so `use-screen-break-triggers.ts` (`peek` Easter egg) is unaffected.

- **GIVEN** a tab mounted inside `SessionProvider` with an available update (or triggered via `forceUpdateNow`)
- **WHEN** `updateNow()` or `forceUpdateNow()` is called
- **THEN** `updating` becomes `true` and `updateWatchTarget` resets to `null` while the POST is in flight
- **AND** when the POST resolves with a `watch` payload (`{ server, session, window, window_id }`), `updateWatchTarget` is set to `result.watch` while `updating` stays `true`
- **AND** if the POST rejects, `updating` resets to `false` and `updateWatchTarget` resets to `null` before rethrowing
- **AND** if the effective composite update `key` later changes away from the trigger-time key (siblings-only post-remediation re-check, R13), both `updating` and `updateWatchTarget` reset to `false` / `null`.

#### R2: Click-to-watch routing in `useUpdateClick` and watch-toast consistency in `useUpdateCheck`
`useUpdateClick()` (`app/frontend/src/hooks/use-update-click.ts`) MUST return `{ updating, watchTarget, triggerUpdate }`, reading shared context state from `useUpdateNotification()` with a local-state fallback for isolated/standalone test mounts. Clicking while `updating && watchTarget` MUST navigate directly to `/$server/$window` (`{ server: watchTarget.server, window: watchTarget.window_id }`) without firing a second `POST /api/update`. Clicking while `updating && !watchTarget` MUST remain a single-flight no-op. Fresh `202` spawns MUST continue firing the `"rk-jobs:update is running"` info toast with its `"Watch"` action via `consumeUpdateWatchTarget`. `useUpdateCheck` (`app/frontend/src/hooks/use-update-check.ts`) MUST also wire `consumeUpdateWatchTarget` on its check-toast `"Update Now"` action.

- **GIVEN** `useUpdateClick()` after a `202` spawn resolved with `watch: { server: "rk-daemon", session: "rk-jobs", window: "update", window_id: "@5" }`
- **WHEN** `triggerUpdate()` is called again
- **THEN** `navigate({ to: "/$server/$window", params: { server: "rk-daemon", window: "@5" } })` is called
- **AND** neither `updateNow` nor `forceUpdateNow` is invoked a second time.

- **GIVEN** `useUpdateClick()` while the `POST /api/update` promise is still pending (or resolved without `watch` from an older daemon)
- **WHEN** `triggerUpdate()` is called again
- **THEN** nothing happens (no navigation, no second POST).

#### R3: Clickable `updating…` chip in `TopBar` and registry visibility during active updates
In `app/frontend/src/components/top-bar.tsx`, the `update-chip` registry entry MUST use `hidden: !showChip && !updating` so any UI-initiated update (including palette force-updates when the chip was dismissed or patch-only) renders the `updating…` chip without mutating `showChip`. `UpdateChip` MUST render whenever `updating` is true (even if `tools` is empty), keep the button `disabled={updating && !watchTarget}`, and once `watchTarget` is present render an enabled, clickable `<button>` (full opacity, pointer cursor, hover glint) whose tooltip and `aria-label` describe watching the job window (`Updating… — click to watch ${watchTarget.session}:${watchTarget.window}`). While `updating && !watchTarget`, the tooltip MUST remain `"Updating…"` and `aria-label` `"Updating HexoKit"`. The `✕` dismiss button MUST stay hidden while `updating`.

- **GIVEN** the user clicks `UpdateChip` and `POST /api/update` resolves with `watch` (`rk-daemon`, `rk-jobs:update`, `@5`)
- **WHEN** the chip transitions to `updating…`
- **THEN** the button is NOT disabled, displays `<LogoSpinner />` + `updating…`, and carries tooltip/`aria-label` `"Updating… — click to watch rk-jobs:update"`
- **AND** clicking the chip navigates to `/rk-daemon/@5` without firing another POST.

- **GIVEN** an update was triggered from `⌘K` (`HexoKit: Update Now`) with no ambient chip (`showChip === false`)
- **WHEN** `SessionContext` holds `updating: true` and `updateWatchTarget`
- **THEN** `UpdateChip` renders in the top bar in its clickable `updating…` state.

#### R4: Overflow-menu version row parity
In `app/frontend/src/components/top-bar-overflow-menu.tsx`, `TopBarOverflowMenu` MUST mirror `UpdateChip`'s enabled-when-`watchTarget` behavior on its `versionNode` `<button role="menuitem">` (`disabled={updating && !watchTarget}` and matching `aria-label`), and `asUpdateSurface` MUST be true whenever `updating && (updateOverflowed || !showChip)` so an active update whose chip overflowed (or has no in-bar chip) shows the clickable `updating…` row in the `⋮` menu and closes the menu on click while navigating to `/$server/$window`.

- **GIVEN** `UpdateChip` has overflowed into `TopBarOverflowMenu` (narrow viewport / mobile) while an update is running with `watchTarget`
- **WHEN** the user opens `⋮` and clicks the `updating…` version row
- **THEN** the row is enabled, clicking navigates to `/$server/$window`, and the menu closes.

### Design Decisions

#### Shared `updating` + `updateWatchTarget` in `SessionContext` with local fallback in `useUpdateClick`
**Decision**: Own `{ updating, updateWatchTarget }` inside `SessionProvider` (wrapping `updateNow`/`forceUpdateNow` with key-change clearing) and combine context state with a local fallback inside `useUpdateClick`.
**Why**: Keeps `UpdateChip`, `TopBarOverflowMenu`, `⌘K` `HexoKit: Update Now`, and the check toast's `"Update Now"` action synchronized across bar↔menu overflow transitions and route changes without breaking isolated unit tests that mock `useUpdateNotification` or pass a raw `vi.fn()` `updateNow` through `StandaloneSessionContextProvider`.
**Rejected**: Keeping `updating`/`watchTarget` solely in `useUpdateClick` local state (lost when `UpdateChip` overflows into `⋮` on resize, and dark when triggered from `⌘K`); mutating `showChip` to include `updating` (would spuriously trigger the `peek` Easter egg).
*Introduced by*: 261221-8xql-update-chip-watch-link

#### Keep the initial `Watch` toast alongside the clickable `updating…` chip
**Decision**: Preserve `consumeUpdateWatchTarget`'s `"rk-jobs:update is running"` `[Watch]` info toast on `202` fresh spawn alongside the clickable `updating…` button/row.
**Why**: The toast gives immediate one-click confirmation when triggered from `⌘K` or on narrow viewports where the chip is inside `⋮`, while the clickable `updating…` chip provides a persistent link back to the job window for the entire update duration.
**Rejected**: Removing the `202` toast (weakens immediate feedback for palette-triggered updates).
*Introduced by*: 261221-8xql-update-chip-watch-link

## Tasks

### Phase 1: Core State & Hook

- [x] T001 Lift `updating`, `updateWatchTarget`, and click-time effective-key clearing into `SessionProvider`, `SessionContextType`, `StandaloneSessionContextProvider`, and `useUpdateNotification()` in `app/frontend/src/contexts/session-context.tsx`, and add unit tests in `app/frontend/src/contexts/session-context.test.tsx` <!-- R1 -->
- [x] T002 Update `useUpdateClick()` in `app/frontend/src/hooks/use-update-click.ts` to expose `watchTarget`, merge shared context state with a local fallback, and navigate to `/$server/$window` on click when `updating && watchTarget` (keeping `!watchTarget` single-flight no-op and preserving the `202` Watch toast); wire `consumeUpdateWatchTarget` into the check toast's `"Update Now"` action in `app/frontend/src/hooks/use-update-check.ts`; update unit tests in `app/frontend/src/hooks/use-update-click.test.tsx` and `app/frontend/src/hooks/use-update-check.test.tsx` <!-- R2 -->

### Phase 2: Top Bar & Overflow Menu Surfaces

- [x] T003 Update `UpdateChip` and the `update-chip` registry entry in `app/frontend/src/components/top-bar.tsx`, plus `TopBarOverflowMenu` in `app/frontend/src/components/top-bar-overflow-menu.tsx`, so `updating…` renders whenever `updating` is true, stays disabled while `!watchTarget`, and becomes clickable with watch tooltip/`aria-label` once `watchTarget` arrives; update/add tests in `app/frontend/src/components/top-bar.update-chip.test.tsx` and `app/frontend/src/components/top-bar-overflow-menu.test.tsx` <!-- R3, R4 -->

### Phase 3: E2E & Demo Verification

- [x] T004 Add Playwright e2e test (`app/frontend/tests/e2e/update-chip-watch.spec.ts`, with `Proves:`/`Steps:` intent comments per Constitution) and `just demo` spec (`app/frontend/tests/demo/update-chip-watch.demo.ts`) verifying that clicking the update chip transitions to a clickable `updating…` button that navigates to the `rk-daemon` `rk-jobs:update` tab on both desktop and mobile viewports, and verify typecheck + tests + build pass <!-- R1, R2, R3, R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `SessionContext` and `useUpdateNotification()` expose `updating` and `updateWatchTarget`, populated by `updateNow` and `forceUpdateNow`, cleared on rejection and on effective update-key change, without altering `showChip` semantics.
- [x] A-002 R2: `useUpdateClick()` returns `{ updating, watchTarget, triggerUpdate }`, navigates to `/$server/$window` on click when `updating && watchTarget` without firing a second POST, remains a no-op when `updating && !watchTarget`, and preserves the `202` `"Watch"` toast; `useUpdateCheck` check-toast `"Update Now"` also calls `consumeUpdateWatchTarget`.
- [x] A-003 R3: `UpdateChip` renders whenever `updating` is true (`hidden: !showChip && !updating`), is disabled while `!watchTarget`, and once `watchTarget` is set renders an enabled clickable button with tooltip/`aria-label` naming `${watchTarget.session}:${watchTarget.window}` that navigates to `/$server/$window`.
- [x] A-004 R4: `TopBarOverflowMenu` mirrors `UpdateChip`'s enabled-when-`watchTarget` click-to-navigate behavior and `aria-label`, surfaces the `updating…` row whenever `updating && (updateOverflowed || !showChip)`, and closes the menu on click.

### Behavioral Correctness

- [x] A-005 R3: Clicking the `updating…` chip after `POST /api/update` resolves with `watch` navigates to `/$server/$window` instead of being disabled/unclickable.
- [x] A-006 R1: Triggering an update from `⌘K` (`HexoKit: Update Now`) or overflowing `UpdateChip` into `TopBarOverflowMenu` preserves the shared `updating` + `watchTarget` state across surfaces.

### Scenario Coverage

- [x] A-007 R1: Unit tests in `session-context.test.tsx` cover `SessionProvider` `updating`/`updateWatchTarget` lifecycle (pending, resolved with `watch`, rejected, effective-key clear).
- [x] A-008 R2: Unit tests in `use-update-click.test.tsx` and `use-update-check.test.tsx` cover click-to-navigate with `watchTarget`, single-flight no-op while pending or without `watch`, key-change clearing, and check-toast `consumeUpdateWatchTarget`.
- [x] A-009 R3: Unit tests in `top-bar.update-chip.test.tsx` and `top-bar-overflow-menu.test.tsx` cover enabled-with-`watchTarget` click navigation, disabled-without-`watchTarget`, palette-initiated `updating` without `tools`, and overflow menu row parity.
- [x] A-010 R4: Playwright e2e spec (`app/frontend/tests/e2e/update-chip-watch.spec.ts`) passes and carries file-header + `Proves:`/`Steps:` JSDoc comments per Constitution § Test Intent Comments; demo spec (`app/frontend/tests/demo/update-chip-watch.demo.ts`) exercises desktop and mobile flows.

### Edge Cases & Error Handling

- [x] A-011 R2: An old daemon response omitting `watch` keeps the `updating…` chip and overflow-menu row disabled (`aria-label="Updating HexoKit"`) with no runtime error.
- [x] A-012 R1: A failed `POST /api/update` clears both `updating` and `updateWatchTarget`, returning the chip/row to its resting update label and surfacing the error toast.

### Code Quality

- [x] A-013 Pattern consistency: TypeScript strict typecheck (`tsc --noEmit`), frontend unit tests (`just test-frontend`), e2e test, and production build (`just build`) pass with no `as` cast regressions or comment narration anti-patterns.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Navigate to `watch.server` (`rk-daemon`) and `watch.window_id` (`@N`, `rk-jobs:update`) via `/$server/$window` | Confirmed in intake — matches `POST /api/update` `watch` payload and `consumeUpdateWatchTarget` | S:95 R:95 A:95 D:95 |
| 2 | Certain | Lift `updating` and `updateWatchTarget` into `SessionContext` with local fallback in `useUpdateClick` | Confirmed in intake — shares state across chip, overflow menu, palette, and toast while preserving isolated test mounts | S:95 R:90 A:95 D:95 |
| 3 | Certain | Preserve the initial `"rk-jobs:update is running"` `[Watch]` info toast on `202` fresh spawn | Confirmed in intake — complements the clickable chip | S:95 R:95 A:95 D:95 |
| 4 | Confident | Format clickable tooltip and `aria-label` as `Updating… — click to watch ${watchTarget.session}:${watchTarget.window}` | Concise, accessible, names the exact tmux target (`rk-jobs:update`), and cleanly distinguishes clickable vs in-flight `"Updating HexoKit"` states | S:75 R:95 A:90 D:85 |

4 assumptions (3 certain, 1 confident, 0 tentative).

## Deletion Candidates

- `app/frontend/src/contexts/session-context.tsx:702-712` (`dismissUpdate`'s inline `deriveUpdateFeed(...)` call) — redundant with the newly memoized `effectiveUpdateKey` at lines 727–738; hoisting `effectiveUpdateKey` above `dismissUpdate` lets `dismissUpdate` read `effectiveUpdateKey` directly.

## Deferred Findings

- should-fix — `app/frontend/src/contexts/session-context.tsx:702-738` — Hoist `effectiveUpdateKey` above `dismissUpdate` so `dismissUpdate` reuses `effectiveUpdateKey` instead of repeating the same 9-line `deriveUpdateFeed` invocation.
- should-fix — `app/frontend/src/contexts/session-context.tsx:746-753` — Increment `updateRunSeqRef.current` inside the R13 key-change clearing `useEffect` so a late-resolving `POST /api/update` cannot populate a stale `updateWatchTarget` after `updating` has already been cleared.
- should-fix — `app/frontend/tests/e2e/update-chip-watch.spec.ts:4-19` — `reuse-existing-utility`: `openCommandPalette` duplicates palette-opening logic alongside `app/frontend/tests/e2e/_ready.ts`'s `openPalette`; consider teaching `_ready.ts`'s `openPalette` to handle macOS `Meta+k` and importing it here.
