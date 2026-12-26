# Plan: Move Viewer Appearance & Easter-Egg Preferences Client-Side

**Change**: 261223-ca31-viewer-appearance-prefs
**Intake**: `intake.md`

## Requirements

### Desktop Shell: Viewer Appearance Preferences

#### R1: Desktop App `prefs.json` Persistence and Broadcast for Appearance & Easter-Egg Keys
The Electron desktop shell (`app/desktop/src/prefs.ts`) SHALL extend `ViewerValues` in `<userData>/prefs.json` with five validated viewer keys:
- `viewer.theme`: safe theme-id string matching `/^[a-z0-9-]{1,64}$/` (accepts `"system"` or any theme ID)
- `viewer.themeDark`: safe theme-id string matching `/^[a-z0-9-]{1,64}$/`
- `viewer.themeLight`: safe theme-id string matching `/^[a-z0-9-]{1,64}$/`
- `viewer.statusBadgeStyle`: closed enum `"hex" | "matrix4" | "matrix3"`
- `viewer.easterEggs`: boolean (`typeof value === "boolean"`)

`loadPrefs`, `setPref`, and `seedViewerPrefs` MUST validate each key individually (ignoring corrupt/unknown values per key on load without discarding valid keys, and rejecting invalid writes/seeds without persisting). `prefChangeChannels` MUST route all five keys over `prefs:viewer-changed` (never `prefs:changed`).

- **GIVEN** `<userData>/prefs.json` in Desktop App
- **WHEN** `setPref(dir, "viewer.theme", "tokyo-night")`, `setPref(dir, "viewer.statusBadgeStyle", "matrix4")`, or `setPref(dir, "viewer.easterEggs", false)` is invoked
- **THEN** `prefs.json` atomically persists the updated key and `prefChangeChannels` returns `Set(["prefs:viewer-changed"])` so every live host view and popout receives the broadcast
- **AND** passing an invalid value (e.g. `viewer.theme: "Tokyo Night!"`, `viewer.statusBadgeStyle: "dots"`, `viewer.easterEggs: "true"`) returns `null` without mutating disk state

### Frontend: Viewer Preferences Store, Cache & Version-Skew Fallback

#### R2: Shared Viewer Prefs Schema, LocalStorage Cache & Older-Shell Fallback
`app/frontend/src/lib/viewer-prefs.ts`, `viewer-prefs-cache.ts`, and `viewer-prefs-store.ts` SHALL add `theme`, `themeDark`, `themeLight`, `statusBadgeStyle`, and `easterEggs` to `ViewerValues`, `parseViewerPrefs`, `readViewerSeed`, and `cacheViewerPrefs`, grouped under `APPEARANCE_VIEWER_KEYS` (`isAppearanceViewerKey`). `Snapshot` MUST expose `sharesAppearancePrefs: boolean`.

When running inside an older Desktop App whose `prefs:seed` or `prefs:set` rejects unknown appearance keys, `viewer-prefs-store.ts` MUST degrade gracefully: flip `sharesAppearancePrefs = false`, strip appearance keys from the seed/confirmed snapshot, retry seeding the remaining supported keys, and fall back to `localStorage` for appearance writes without failing sidebar-layout or legacy prefs.

- **GIVEN** a browser user or first-run Desktop App user who has `hexokit-theme`, `hexokit-theme-dark`, `hexokit-theme-light`, `hexokit-status-badge-style`, or `hexokit-easter-eggs` stored in `localStorage`
- **WHEN** `viewer-prefs-store.ts` connects to a capable Desktop App whose `prefs.json` lacks those keys
- **THEN** `readViewerSeed` seeds those absent keys into `prefs.json` in one batch and `cacheViewerPrefs` mirrors confirmed broadcasts back into `localStorage` (emitting `notifyLocalStorageKey`)
- **AND** when connected to an older Desktop App that rejects appearance keys on seed or write, `sharesAppearancePrefs` becomes `false`, non-appearance keys still seed normally, and appearance reads/writes fall back to `localStorage`

### Frontend: Client-Side Consumers

#### R3: Client-Side `ThemeProvider`
`app/frontend/src/contexts/theme-context.tsx` SHALL manage `preference`, `themeDark`, and `themeLight` entirely client-side with zero calls to backend settings endpoints (`getThemePreference` and `setThemePreference` SHALL be removed from `app/frontend/src/api/client.ts`). `ThemeProvider` MUST subscribe to `useViewerPrefs()` so cross-host/cross-window broadcasts from Desktop App immediately apply the updated theme to the DOM, falling back to `localStorage` (`hexokit-theme`, `hexokit-theme-dark`, `hexokit-theme-light`) and defaults (`"system"`, `"default-dark"`, `"default-light"`). Unrecognized theme IDs MUST fall back cleanly to `"system"` / `DEFAULT_DARK_THEME` / `DEFAULT_LIGHT_THEME`.

- **GIVEN** two host views open in HexoKit Desktop (or a standalone browser tab)
- **WHEN** the user picks a theme (e.g. `dracula` or `system`) via Settings → Appearance, the Theme Selector modal, or the command palette
- **THEN** `setTheme` updates `localStorage` and writes `viewer.theme` (plus `viewer.themeDark` or `viewer.themeLight` for named themes) via `writeViewerPref` with no HTTP request to `/api/settings`
- **AND** receiving a `prefs:viewer-changed` snapshot with a different theme updates the active DOM theme and CSS custom properties live without reload

#### R4: App-Wide `statusBadgeStyle` and Client-Side `easterEggs`
- `app/frontend/src/lib/status-badge-style.ts` SHALL read from `useViewerPrefs().effective.statusBadgeStyle` when `sharesAppearancePrefs` is active (falling back to `localStorage` key `hexokit-status-badge-style`, default `"hex"`) and persist writes via `writeViewerPref("statusBadgeStyle", normalized, writeLocal)`.
- `app/frontend/src/lib/screen-break-store.ts` and `app/frontend/src/components/screen-break.tsx` SHALL remove the mount-time `getSettingsEntries()` fetch for `easter_eggs`, expose a client-side `useEasterEggsEnabled()` hook backed by `useViewerPrefs().effective.easterEggs` / `localStorage` key `hexokit-easter-eggs` (default `true`), and keep the screen-break store's `enabled` gate synchronized immediately on mount and on viewer-prefs broadcasts. Palette (`force: true`) triggers SHALL remain ungated.

- **GIVEN** `ScreenBreakController` mounts on any route
- **WHEN** `hexokit-easter-eggs` is `"false"` in `localStorage` or `viewer.easterEggs` is `false` in `prefs.json`
- **THEN** automatic screen-break triggers are gated off immediately without issuing any `GET /api/settings` request
- **AND** toggling status badge style or Easter eggs in Desktop App updates all open host views via `prefs:viewer-changed`

### Backend: Remove Viewer-Only Keys from Host `config.yaml`

#### R5: Remove `theme`, `theme_dark`, `theme_light`, and `easter_eggs` from `internal/settings`
`app/backend/internal/settings/settings.go` SHALL remove `Theme`, `ThemeDark`, `ThemeLight`, and `EasterEggs` struct fields, defaults, and registry entries (`theme`, `theme_dark`, `theme_light`, `easter_eggs`), along with any dead helpers left unreferenced by remaining keys. `instance_color`, `server_colors`, and `server_flairs` SHALL remain intact in the host settings registry. Pre-existing `~/.config/hexokit/config.yaml` files containing legacy `theme:`, `theme_dark:`, `theme_light:`, or `easter_eggs:` lines MUST continue to load without error (ignored by the tolerant line parser) and omit those keys on subsequent saves.

- **GIVEN** an existing `~/.config/hexokit/config.yaml` containing `theme: dracula`, `theme_dark: dracula`, `theme_light: solarized-light`, `easter_eggs: false`, and `instance_color: "blue-2"`
- **WHEN** `settings.Load()` runs and `GET /api/settings` is requested
- **THEN** `Load()` succeeds with `InstanceColor == "blue-2"`, `GET /api/settings` omits `theme`, `theme_dark`, `theme_light`, and `easter_eggs`, and `POST /api/settings` with `{"theme": "dark"}` or `{"easter_eggs": false}` returns HTTP `400` (unknown key)

### Frontend: Settings Dialog Reorganization & Deep-Link Redirect

#### R6: Appearance Tab 100% Viewer-Scoped, Host Color Moved to Settings → Hosts, Easter Eggs Viewer-Scoped in General
- `app/frontend/src/components/settings-dialog.tsx`:
  - `AppearancePanel` SHALL remove `<HostColorControl />`, show `Theme` with `scope={sharesAppearancePrefs ? "app" : "local"}` and matching `meta` (`viewer.theme · viewer.themeDark · viewer.themeLight` vs `hexokit-theme · hexokit-theme-dark · hexokit-theme-light`), and show `Status badge` with `scope={sharesAppearancePrefs ? "app" : "local"}` and matching `meta` (`viewer.statusBadgeStyle` vs `hexokit-status-badge-style`).
  - `GeneralPanel` SHALL wire the `Easter eggs` toggle to `useEasterEggsEnabled()` with `scope={sharesAppearancePrefs ? "app" : "local"}` and `meta={sharesAppearancePrefs ? "viewer.easterEggs" : "hexokit-easter-eggs"}` (no host registry read/write).
- `app/frontend/src/components/settings-remote-this-host.tsx`:
  - `SettingsRemoteThisHost` SHALL render `<HostColorControl />` inside the `This host (<hostName>)` section (keeping `scope="host"`, `meta="instance_color"`, `anchor={SETTINGS_PLACES.hostColor}`).
- `app/frontend/src/components/settings-registry-seam.ts` and `settings-all-panel.tsx`:
  - Remove `theme`, `theme_dark`, `theme_light`, and `easter_eggs` special-case mirror, commit, and theme-dropdown overrides.

- **GIVEN** the user opens Settings
- **WHEN** they view **Appearance**, **Hosts**, and **General**
- **THEN** **Appearance** contains zero `host`-scoped settings, **Hosts → This host** displays `Host color` (`scope="host"`), and **General → Behaviour → Easter eggs** displays `app` (in capable Desktop App) or `local` (in browser) scope and persists client-side

#### R7: `SETTINGS_PLACES.hostColor` Relocation and Legacy Address Redirect
`app/frontend/src/lib/settings-address.ts` SHALL update `SETTINGS_PLACES.hostColor` to `{ tab: "hosts", section: "host-color" }`, and `parseSettingsAddress` SHALL redirect legacy `"appearance/host-color"` to `SETTINGS_PLACES.hostColor` (`hosts/host-color`).

- **GIVEN** a deep link or bookmark `?settings=appearance/host-color` or a palette trigger calling `openSettings(SETTINGS_PLACES.hostColor)`
- **WHEN** the address is parsed or opened
- **THEN** Settings opens on the **Hosts** tab anchored to `host-color` (`?settings=hosts/host-color`)

### Non-Goals

- Moving `instance_color`, `server_colors`, or `server_flairs` client-side — these represent host/workspace identity shared across devices (and `api/pwa.go` reads `instance_color` server-side for PWA icon/manifest tinting).
- Adding a cross-browser cloud sync mechanism — plain browsers continue to store viewer preferences per-origin in `localStorage`, while HexoKit Desktop shares them across all hosts via `<userData>/prefs.json`.
- Theme-styling Electron's native welcome/connecting/dead-host HTML pages in this change — having theme in `prefs.json` enables that later, but out of scope here.

### Design Decisions

#### Viewer Appearance vs. Host Identity Split
**Decision**: Move `theme`, `themeDark`, `themeLight`, `statusBadgeStyle`, and `easterEggs` into client-side viewer storage (`<userData>/prefs.json` in Desktop App, `localStorage` in browsers), remove `theme`/`theme_dark`/`theme_light`/`easter_eggs` from host `config.yaml`, and move `Host color` (`instance_color`) into Settings → Hosts (`This host`).
**Why**: None of the moved keys are read by the Go backend; storing theme per-host caused jarring theme switches when switching hosts in Desktop App, and `statusBadgeStyle` was trapped per-origin. Meanwhile `instance_color` and workspace colors identify which machine/workspace the user is viewing across all devices.
**Rejected**: Keeping `theme` in `config.yaml` with an app override (two competing sources of truth and confusing scope marks); moving `instance_color` client-side (breaks multi-device host recognition and server-side PWA icon tinting).
*Introduced by*: 261223-ca31-viewer-appearance-prefs

#### Pattern Validation for Theme IDs in Desktop Shell `prefs.ts`
**Decision**: Validate `viewer.theme`, `viewer.themeDark`, and `viewer.themeLight` in `app/desktop/src/prefs.ts` with a safe identifier regex (`/^[a-z0-9-]{1,64}$/`) rather than mirroring the frontend's theme catalog enum.
**Why**: `prefs.ts` is Electron-side and decoupled from the web SPA; adding a new theme to `app/frontend/src/themes.ts` should never require a Desktop App release to accept its ID, while `ThemeProvider` already safely falls back on unrecognized IDs.
**Rejected**: Duplicating the 20+ theme IDs in `app/desktop/src/prefs.ts` (creates drift and version-skew rejections whenever themes are added).
*Introduced by*: 261223-ca31-viewer-appearance-prefs

### Deprecated Requirements

#### Host-Persisted Theme and Easter-Eggs Settings (`config.yaml`)
**Reason**: `theme`, `theme_dark`, `theme_light`, and `easter_eggs` are purely viewer-side UI preferences with zero backend consumers; persisting them per host broke cross-host consistency in Desktop App.
**Migration**: Existing users' `localStorage` theme cache (`hexokit-theme*`) and badge preference (`hexokit-status-badge-style`) automatically seed `<userData>/prefs.json` on first run via `viewer-prefs-store.ts`. Legacy `theme*` and `easter_eggs` lines in existing `~/.config/hexokit/config.yaml` files are silently ignored by `settings.Load()` and omitted on the next save.

## Tasks

### Phase 1: Desktop Shell & Backend Settings Registry

- [x] T001 [P] Extend `ViewerValues` and validators in `app/desktop/src/prefs.ts` with `theme`, `themeDark`, `themeLight`, `statusBadgeStyle`, and `easterEggs` (routing all five over `prefs:viewer-changed`), and add unit tests in `app/desktop/src/prefs.test.ts` <!-- R1 -->
- [x] T002 [P] Remove `theme`, `theme_dark`, `theme_light`, and `easter_eggs` (plus dead helpers if any) from `app/backend/internal/settings/settings.go`, update comments in `app/backend/api/settings.go`, and update Go unit tests in `app/backend/internal/settings/settings_test.go`, `app/backend/internal/settings/registry_test.go`, and `app/backend/api/settings_test.go` (including a test verifying legacy `config.yaml` lines are ignored cleanly on `Load()`) <!-- R5 -->

### Phase 2: Frontend Viewer Prefs Plumbing & Consumers

- [x] T003 Extend `app/frontend/src/lib/viewer-prefs.ts`, `app/frontend/src/lib/viewer-prefs-cache.ts`, and `app/frontend/src/lib/viewer-prefs-store.ts` with the five appearance viewer keys, `APPEARANCE_VIEWER_KEYS`, `sharesAppearancePrefs`, seeding/caching, and older-shell fallback; update `app/frontend/src/lib/viewer-prefs-store.test.tsx` <!-- R2 -->
- [x] T004 Refactor `app/frontend/src/contexts/theme-context.tsx` to read/write exclusively via `useViewerPrefs()` + `localStorage`, remove `getThemePreference` and `setThemePreference` from `app/frontend/src/api/client.ts`, and update `app/frontend/src/contexts/theme-context.test.tsx` and `app/frontend/src/api/client.test.ts` (plus mock cleanups in dependent test files) <!-- R3 -->
- [x] T005 [P] Update `app/frontend/src/lib/status-badge-style.ts` to sync via `viewer-prefs-store.ts` (`viewer.statusBadgeStyle`) with `localStorage` fallback, and refactor `app/frontend/src/lib/screen-break-store.ts` + `app/frontend/src/components/screen-break.tsx` to replace the mount `getSettingsEntries()` fetch with client-side `useEasterEggsEnabled()` (`viewer.easterEggs` / `hexokit-easter-eggs`); update `app/frontend/src/lib/screen-break-store.test.ts` and `app/frontend/src/components/screen-break.test.tsx` <!-- R4 -->

### Phase 3: Settings UI Reorganization & Deep Links

- [x] T006 Update `app/frontend/src/lib/settings-address.ts` (`SETTINGS_PLACES.hostColor` → `hosts/host-color` + legacy `appearance/host-color` redirect), relocate `<HostColorControl />` from `AppearancePanel` in `app/frontend/src/components/settings-dialog.tsx` to `This host` in `app/frontend/src/components/settings-remote-this-host.tsx`, update `ThemePairControl`, `StatusBadgeStyleControl`, and `GeneralPanel`'s `Easter eggs` row to use viewer scopes/hooks, and strip `theme*`/`easter_eggs` special cases from `app/frontend/src/components/settings-registry-seam.ts` and `app/frontend/src/components/settings-all-panel.tsx` <!-- R6, R7 -->

### Phase 4: Test Suite & Verification

- [x] T007 Update affected frontend unit tests (`settings-dialog.test.tsx`, `settings-remote-panel.test.tsx`, `settings-address.test.ts`, `settings-registry-seam.test.tsx`, `settings-deep-link-controls.test.tsx`, `app.test.tsx`, etc.) and Playwright e2e/demo specs (`app/frontend/tests/e2e/settings-dialog.spec.ts`, `app/frontend/tests/e2e/host-color-picker.spec.ts`, `app/frontend/tests/demo/host-color-palette.demo.ts`, `app/desktop/tests/demo/host-color-palette.demo.ts`), then run backend, desktop, frontend unit, lint, and targeted e2e checks through `just` recipes <!-- R1, R2, R3, R4, R5, R6, R7 -->

## Execution Order

- T001 and T002 are independent and can execute first in parallel.
- T003 blocks T004, T005, and T006.
- T004 and T005 can proceed in parallel after T003.
- T006 depends on T003, T004, and T005.
- T007 runs after T001–T006.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `app/desktop/src/prefs.ts` validates, persists, and seeds `viewer.theme`, `viewer.themeDark`, `viewer.themeLight`, `viewer.statusBadgeStyle`, and `viewer.easterEggs` in `<userData>/prefs.json` and routes all five exclusively over `prefs:viewer-changed`
- [x] A-002 R2: `viewer-prefs.ts`, `viewer-prefs-cache.ts`, and `viewer-prefs-store.ts` seed, cache, and subscribe to all five keys with `sharesAppearancePrefs` fallback when an older Desktop App rejects them
- [x] A-003 R3: `ThemeProvider` operates 100% client-side (zero `/api/settings` calls), applies live `prefs:viewer-changed` theme broadcasts across views, and `getThemePreference`/`setThemePreference` are removed from `api/client.ts`
- [x] A-004 R4: `statusBadgeStyle` and `easterEggs` read/write via viewer prefs + `localStorage` fallback, and `ScreenBreakController` performs zero `GET /api/settings` fetches on mount while keeping palette (`force: true`) triggers ungated
- [x] A-005 R5: `internal/settings` omits `theme`, `theme_dark`, `theme_light`, and `easter_eggs` from `Settings`, `GET /api/settings`, and `POST /api/settings`, while preserving `instance_color`, `server_colors`, and `server_flairs`
- [x] A-006 R6: Settings → Appearance contains zero host-scoped settings; `Host color` renders inside Settings → Hosts → `This host` (`scope="host"`); Settings → General → `Easter eggs` renders with `app`/`local` viewer scope
- [x] A-007 R7: `SETTINGS_PLACES.hostColor` resolves to `hosts/host-color` and `parseSettingsAddress("appearance/host-color")` redirects to `hosts/host-color`

### Behavioral Correctness

- [x] A-008 R3: Theme switching via Settings → Appearance, Theme Selector modal, and Command Palette persists locally (and app-wide in Desktop App) and updates CSS variables, `data-theme`, `theme-color` meta, and xterm theme live
- [x] A-009 R5: Pre-existing `~/.config/hexokit/config.yaml` files with legacy `theme:`, `theme_dark:`, `theme_light:`, and `easter_eggs:` lines load cleanly via `settings.Load()` without error and omit those keys on subsequent `Save()`
- [x] A-010 R6: `settings-registry-seam.ts` and `settings-all-panel.tsx` contain no residual special-case handling for `theme`, `theme_dark`, `theme_light`, or `easter_eggs`

### Removal Verification

- [x] A-011 R3: No references to `getThemePreference` or `setThemePreference` remain anywhere in `app/frontend/src/`
- [x] A-012 R5: No `theme`, `theme_dark`, `theme_light`, or `easter_eggs` registry entries remain in `app/backend/internal/settings/`

### Scenario Coverage

- [x] A-013 R1: Desktop shell unit tests (`app/desktop/src/prefs.test.ts`) verify valid/invalid writes, seeding, round-trip persistence, and `prefs:viewer-changed` channel routing for all five keys
- [x] A-014 R2: Frontend unit tests (`viewer-prefs-store.test.tsx`, `theme-context.test.tsx`, `screen-break.test.tsx`, `settings-dialog.test.tsx`, `settings-remote-panel.test.tsx`) exercise seeding, live broadcast, older-shell fallback, scope badges, and `Host color` relocation
- [x] A-015 R6: Updated Playwright e2e tests (`settings-dialog.spec.ts`, `host-color-picker.spec.ts`) verify Appearance viewer-scoped controls, Hosts tab `Host color`, and `?settings=appearance/host-color` redirect

### Edge Cases & Error Handling

- [x] A-016 R2: When an older Desktop App rejects a seed batch containing appearance keys, `viewer-prefs-store.ts` strips appearance keys, retries seeding supported keys, sets `sharesAppearancePrefs = false`, and falls back to `localStorage` without breaking other viewer prefs
- [x] A-017 R3: Unrecognized theme IDs stored in `prefs.json` or `localStorage` fall back cleanly to `"system"` / `DEFAULT_DARK_THEME` / `DEFAULT_LIGHT_THEME`

### Code Quality

- [x] A-018 Pattern consistency: New code follows existing `viewer-prefs`, `prefs.ts`, `settings-dialog`, and Go `internal/settings` conventions (named types/constants, type narrowing over `as` casts, no magic strings)
- [x] A-019 No unnecessary duplication: Existing `viewer-prefs-store`, `local-storage-subscription`, and `HostColorControl` components/helpers are reused directly
- [x] A-020 Test Intent Comments: Any modified Playwright `test()` in `app/frontend/tests/e2e/*.spec.ts` keeps an accurate JSDoc `Proves:` + `Steps:` block matching the test body

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/frontend/src/api/client.ts:2020-2022` (`stringSetting`) — Helper was only called by the removed `getThemePreference()` function and now has zero call sites.
- `app/frontend/tests/e2e/chrome-material.spec.ts:69-74` (inline `/api/settings` `theme` entry in `mockBackend`) — Stubbing `{ key: "theme", value: themeId }` in `/api/settings` is redundant now that `ThemeProvider` reads theme exclusively from viewer prefs / `localStorage` (already seeded by the spec's `addInitScript`).

## Deferred Findings

- should-fix — `app/desktop/tests/demo/shell-strip-host-squares.demo.ts:138-144` — `pickBlue()` still opens the Appearance tab before clicking `blue, mid-light`; update it to open the Hosts tab (with Appearance fallback for `--before`) so `just demo shell-strip-host-squares` continues to find the Host color grid.
- should-fix — `app/frontend/src/api/client.ts:2020-2022` — `stringSetting()` has zero remaining call sites after removing `getThemePreference()` and can be deleted.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Group the five new viewer keys behind `APPEARANCE_VIEWER_KEYS` and a `sharesAppearancePrefs` snapshot flag in `viewer-prefs-store.ts`, mirroring `SIDEBAR_LAYOUT_VIEWER_KEYS` / `sharesSidebarLayout`. | Matches the exact proven capability-degradation pattern already used in `viewer-prefs-store.ts` when adding newer viewer keys against older Desktop App shells. | S:85 R:95 A:95 D:95 |
| 2 | Confident | Place `<HostColorControl />` at the top of `SettingsRemoteThisHost` (`This host (<hostName>)`), immediately above `Built-in Tailscale`. | Host color is host identity alongside the header's `Rename` action and `SSH host`; placing it first makes it immediately discoverable when navigating to `Settings → Hosts` or deep-linking to `hosts/host-color`. | S:75 R:95 A:90 D:85 |
| 3 | Confident | Rename the first `SettingsTopic` in `AppearancePanel` from `"Theme and colour"` to `"Theme"` (holding `Theme` and `Status badge`), since `Host color` moved to `Settings → Hosts`. | Removing `Host color` leaves Theme + Status badge; `"Theme"` is cleaner and avoids implying host/workspace colors live there. | S:75 R:95 A:90 D:85 |
| 4 | Certain | Remove `nonEmptyString` in `app/backend/internal/settings/settings.go` if no remaining registry entry uses it, keeping the file lint-clean (`golangci-lint` unused check). | Standard Go hygiene and required by `just lint`. | S:90 R:95 A:95 D:95 |

4 assumptions (2 certain, 2 confident, 0 tentative).
