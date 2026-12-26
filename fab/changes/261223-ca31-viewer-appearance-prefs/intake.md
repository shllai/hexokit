# Intake: Move Viewer Appearance & Easter-Egg Preferences Client-Side

**Change**: 261223-ca31-viewer-appearance-prefs
**Created**: 2026-12-23

## Origin

Initiated from a `/fab-discuss` design session on separating viewer-owned appearance preferences from host-owned identity and daemon configuration.

> I am thinking all settings releated to appearance should be move to client side. What are you thoughts about this? Right now only titlebar settings are so. Things like theme  etc happen to be per host. But I think these settings that matter to the "viewer" of the terminal. Not the host. Should a clean model might be bring all these setting to the desktop app. Your thoughts?

Follow-up decisions confirmed by the user:
> yes host / server color wouldn't move to viewer.
> 1 easter_eggs is also a viewer preference 2. Host color - move it to Settings -> Hosts. 3 yes  4 ok

## Why

1. **Wrong ownership boundary.** `theme`, `theme_dark`, `theme_light`, and `easter_eggs` currently live in each host's `~/.config/hexokit/config.yaml` via `internal/settings`, even though the Go backend never reads any of them outside `internal/settings` itself. Meanwhile `statusBadgeStyle` (`hex` / `matrix4` / `matrix3`) lives only in per-origin `localStorage`, missing Desktop App cross-host sharing altogether.
2. **Jarring multi-host experience in Desktop App.** When switching between hosts (`laptop`, `aws-01`, `aws-02`) in HexoKit Desktop, a viewer's color scheme can jump mid-session because each host's `config.yaml` holds a separate theme, and status badge style stays siloed to one origin (`Only here`) rather than following the viewer across hosts.
3. **Mixed scopes on Settings → Appearance.** Today the Appearance tab blends `host` (`theme`, `instance_color`), `app` (`strip.*`, `view.zoomLevel`, `viewer.terminalFontSize`, `viewer.quakeOpacity`), and `local` (`statusBadgeStyle`) scopes. Moving `theme*`, `statusBadgeStyle`, and `easterEggs` into the existing client-side viewer-prefs architecture (`<userData>/prefs.json` in Desktop App, `localStorage` in browsers) and moving `Host color` (`instance_color`) to **Settings → Hosts** establishes a clean boundary:
   - **Viewer appearance & visual behavior** (`theme`, `themeDark`, `themeLight`, `statusBadgeStyle`, `easterEggs`, plus already-client-side `strip.*`, `view.zoomLevel`, `viewer.terminalFontSize`, `viewer.quakeOpacity`, sidebar layout) → client-side (`prefs.json` app-wide in Desktop App; `localStorage` in browsers).
   - **Host & workspace identity** (`instance_color`, `instance_name`, `server_colors`, `server_flairs`) → host-side (`config.yaml`), because every device looking at a host or workspace should see the same identity color (and `api/pwa.go` tints the host's PWA manifest/icon from `instance_color`).

## What Changes

### 1. Desktop App `prefs.json` Viewer Preferences (`app/desktop/src/prefs.ts`)

Extend `ViewerValues` in `app/desktop/src/prefs.ts` with five new validated keys:

| Key (`viewer.*`) | Type | Validation | Default (when absent) |
|---|---|---|---|
| `viewer.theme` | `string` | Safe theme-id string: `^[a-z0-9-]+$`, length 1–64 (accepts `"system"` or any theme id; Desktop App stays decoupled from the frontend's growing theme catalog) | `"system"` |
| `viewer.themeDark` | `string` | Safe theme-id string: `^[a-z0-9-]+$`, length 1–64 | `"default-dark"` |
| `viewer.themeLight` | `string` | Safe theme-id string: `^[a-z0-9-]+$`, length 1–64 | `"default-light"` |
| `viewer.statusBadgeStyle` | `"hex" \| "matrix4" \| "matrix3"` | Closed enum `STATUS_BADGE_STYLES` | `"hex"` |
| `viewer.easterEggs` | `boolean` | `typeof value === "boolean"` | `true` |

All five keys ride the existing `prefs:viewer-changed` broadcast channel via `prefChangeChannels` (never `prefs:changed`, preserving compatibility with older host SPAs that reopen their sidebar on `prefs:changed`). `setPref` and `seedViewerPrefs` persist atomically to `<userData>/prefs.json` and broadcast to all live host views and popouts.

### 2. Frontend Viewer Prefs Store, Cache & Version-Skew Fallback (`app/frontend/src/lib/viewer-prefs*.ts`)

- **`app/frontend/src/lib/viewer-prefs.ts`**:
  - Add `theme`, `themeDark`, `themeLight`, `statusBadgeStyle`, and `easterEggs` to `ViewerValues` and `parseViewerPrefs`.
  - Define `APPEARANCE_VIEWER_KEYS` (`["theme", "themeDark", "themeLight", "statusBadgeStyle", "easterEggs"]`) and `isAppearanceViewerKey(key)` (mirroring `SIDEBAR_LAYOUT_VIEWER_KEYS` / `isSidebarLayoutViewerKey`).
  - Keep validation bounds/patterns aligned with `app/desktop/src/prefs.ts` (`THEME_ID_PATTERN = /^[a-z0-9-]{1,64}$/`, `STATUS_BADGE_STYLES = ["hex", "matrix4", "matrix3"]`).
- **`app/frontend/src/lib/viewer-prefs-cache.ts`**:
  - Export/use localStorage keys:
    - `hexokit-theme`, `hexokit-theme-dark`, `hexokit-theme-light` (already written by `ThemeProvider`, so existing users' saved themes auto-seed into `prefs.json` on first run!)
    - `hexokit-status-badge-style` (already written by `status-badge-style.ts`, so existing choices auto-seed into `prefs.json` on first run!)
    - `hexokit-easter-eggs` (`"true"` / `"false"` boolean string)
  - Update `readViewerSeed` to read these five keys from `localStorage` when seeding `prefs.json`, and update `cacheViewerPrefs` to mirror confirmed `prefs.json` values back to `localStorage` and emit `notifyLocalStorageKey` for reactive subscribers.
- **`app/frontend/src/lib/viewer-prefs-store.ts`**:
  - Add `sharesAppearancePrefs: boolean` to `Snapshot` (initialized alongside `sharesSidebarLayout` when `onShellDesktopViewerChange` is available).
  - **Older Desktop App version-skew fallback**: Because `seedViewerPrefs` in `app/desktop/src/prefs.ts` validates all keys in a batch atomically (rejecting the entire seed if any key is unknown), if `seedShellViewerPrefs` fails while `sharesAppearancePrefs` is true and the seed contains any appearance key, flip `sharesAppearancePrefs = false`, strip appearance keys from the seed, and retry seeding the remaining keys (chaining cleanly with the existing `sharesSidebarLayout` fallback). Similarly, if a `setShellViewerPref` write to an appearance key returns `false`, flip `sharesAppearancePrefs = false`, strip those keys from `confirmed`, and run `useLocal()` to persist to `localStorage`.

### 3. Frontend Consumers (`ThemeProvider`, `status-badge-style`, `ScreenBreak`)

- **`app/frontend/src/contexts/theme-context.tsx`**:
  - Remove all backend API calls (`getThemePreference`, `setThemePreference`) — `ThemeProvider` becomes 100% client-side.
  - Subscribe to `useViewerPrefs()` (`effective.theme`, `effective.themeDark`, `effective.themeLight`) so live broadcasts from Desktop App across host views/popouts immediately apply the new theme to the DOM, falling back to `localStorage` (`hexokit-theme*`) in browsers or older shells.
  - Writes (`setTheme`) call `writeViewerPref` for `theme` (and `themeDark` or `themeLight` when picking a named theme) while writing to `localStorage` as the fallback/cache.
  - Invalid/unrecognized theme IDs from `prefs.json` or `localStorage` continue to fall back gracefully (`getThemeById(id) ?? DEFAULT_DARK_THEME / DEFAULT_LIGHT_THEME`).
- **`app/frontend/src/lib/status-badge-style.ts`**:
  - Read from `useViewerPrefs().effective.statusBadgeStyle` when `sharesAppearancePrefs` is active, falling back to `localStorage` (`hexokit-status-badge-style`), default `"hex"`.
  - Writes route through `writeViewerPref("statusBadgeStyle", normalized, writeLocal)` so Desktop App broadcasts badge-style changes across all hosts/windows immediately.
- **`app/frontend/src/lib/screen-break-store.ts` & `app/frontend/src/components/screen-break.tsx`**:
  - Remove the `getSettingsEntries()` mount fetch for `easter_eggs` in `ScreenBreakController`.
  - Add a reactive client-side preference hook `useEasterEggsEnabled()` (and synchronous reader/writer backed by `useViewerPrefs().effective.easterEggs` when `sharesAppearancePrefs` is active, falling back to `localStorage` key `hexokit-easter-eggs`, default `true`) that keeps `screen-break-store`'s `enabled` gate synchronized immediately on mount and on cross-window broadcasts (no async mount delay needed for local reads; in Desktop App, wait only for initial local read / viewer-prefs sync or read cached value synchronously).
  - Palette (`force: true`) Easter egg triggers remain ungated, unchanged.

### 4. Backend `internal/settings` & API Cleanup (`app/backend/`)

- **`app/backend/internal/settings/settings.go`**:
  - Remove `Theme`, `ThemeDark`, `ThemeLight`, and `EasterEggs` struct fields, defaults, and registry entries (`theme`, `theme_dark`, `theme_light`, `easter_eggs`).
  - Keep `instance_color`, `server_colors`, `server_flairs` untouched (host/workspace identity stays on the host).
  - `parse()` already silently ignores unknown lines in `~/.config/hexokit/config.yaml`, so pre-existing user `config.yaml` files carrying legacy `theme:` / `theme_dark:` / `theme_light:` / `easter_eggs:` lines continue to load cleanly with zero errors and omit those keys on the next `Save()`.
  - Remove unused helpers if any (e.g., check whether `nonEmptyString` is still used by any remaining key — if not, remove cleanly).
- **`app/frontend/src/api/client.ts`**:
  - Remove `getThemePreference` and `setThemePreference`.
- **`app/frontend/src/components/settings-registry-seam.ts` & `app/frontend/src/components/settings-all-panel.tsx`**:
  - Remove the `theme`, `theme_dark`, `theme_light`, and `easter_eggs` mirror/commit special cases from `settings-registry-seam.ts`.
  - Remove the `theme_dark` / `theme_light` / `theme` dropdown special cases from `settings-all-panel.tsx`.

### 5. Settings UI Reorganization (`app/frontend/src/components/settings-*.tsx`, `settings-address.ts`)

- **Settings → Appearance** becomes **100% viewer-scoped** (no host-scoped settings remain):
  - **Theme and colour** (or **Theme**):
    - `Theme` (`ThemePairControl`): `scope={appWide ? "app" : "local"}`, `meta={appWide ? "viewer.theme · viewer.themeDark · viewer.themeLight" : "hexokit-theme · hexokit-theme-dark · hexokit-theme-light"}` (where `appWide = sharesAppearancePrefs`).
    - `Status badge` (`StatusBadgeStyleControl`): `scope={appWide ? "app" : "local"}`, `meta={appWide ? "viewer.statusBadgeStyle" : "hexokit-status-badge-style"}`.
  - **Titlebar** (shell-only): `strip.*` (`scope="app"`), unchanged.
  - **Zoom**: `Terminal text` (`scope={appWide ? "app" : "local"}`), `App zoom` (`scope="app"`), unchanged.
  - **Terminal**: `Quake terminal opacity` (`scope={appWide ? "app" : "local"}`), unchanged.
  - Remove `<HostColorControl />` from `AppearancePanel`.
- **Settings → Hosts** (`app/frontend/src/components/settings-remote-this-host.tsx`):
  - Mount `<HostColorControl />` inside `This host (<hostName>)` (right below the section header, keeping `scope="host"`, `meta="instance_color"`, `anchor={SETTINGS_PLACES.hostColor}`).
- **Settings → General** (`app/frontend/src/components/settings-dialog.tsx`):
  - Update the `Easter eggs` row in `GeneralPanel` to use the client-side `useEasterEggsEnabled()` hook instead of `registry.commitSetting("easter_eggs", ...)`, with `scope={appWide ? "app" : "local"}` and `meta={appWide ? "viewer.easterEggs" : "hexokit-easter-eggs"}` (matching how `NotificationsControl` in General already uses `app`/`local` scope).
- **Settings Deep-Link Addresses (`app/frontend/src/lib/settings-address.ts`)**:
  - Update `SETTINGS_PLACES.hostColor` from `{ tab: "appearance", section: "host-color" }` to `{ tab: "hosts", section: "host-color" }`.
  - In `parseSettingsAddress`, map legacy `appearance/host-color` → `SETTINGS_PLACES.hostColor` (`hosts/host-color`), following the existing pattern for `general/ssh-host` and `general/instance-name`.

## Affected Memory

- `hexokit/configuration`: (modify) Remove `theme`, `theme_dark`, `theme_light`, and `easter_eggs` from the `internal/settings` registry table and document that unknown legacy lines are ignored on load.
- `hexokit/desktop-shell`: (modify) Document the five new `viewer.*` keys (`viewer.theme`, `viewer.themeDark`, `viewer.themeLight`, `viewer.statusBadgeStyle`, `viewer.easterEggs`) in `<userData>/prefs.json`, their validation rules, and `prefs:viewer-changed` broadcast.
- `hexokit/ui/dialogs-and-state`: (modify) Update Settings storage scopes, Appearance tab (100% viewer-scoped), Hosts tab (`Host color` under `This host`), General tab (`Easter eggs` viewer-scoped), `SETTINGS_PLACES.hostColor` address and legacy redirect, and `viewer-prefs-store` capability fallback.
- `hexokit/ui/visual-design`: (modify) Update theme persistence notes (client-side `prefs.json` / `localStorage`, no longer `config.yaml`) and status-badge-style app-wide sync if documented there.
- `hexokit/ui/screen-break-eggs`: (modify) Update `easter_eggs` gate persistence from host `config.yaml` to client-side `viewer.easterEggs` / `hexokit-easter-eggs`.

## Impact

- **Desktop Shell**: `app/desktop/src/prefs.ts`, `app/desktop/src/prefs.test.ts` (+ desktop e2e / demo specs referencing host color or prefs if affected).
- **Backend**: `app/backend/internal/settings/settings.go`, `settings_test.go`, `registry_test.go`, `app/backend/api/settings_test.go`, `app/backend/api/settings.go` (comments).
- **Frontend**:
  - Prefs plumbing: `lib/viewer-prefs.ts`, `lib/viewer-prefs-cache.ts`, `lib/viewer-prefs-store.ts`, `lib/status-badge-style.ts`, `lib/screen-break-store.ts`, `lib/settings-address.ts`
  - Contexts & components: `contexts/theme-context.tsx`, `components/screen-break.tsx`, `components/settings-dialog.tsx`, `components/settings-remote-this-host.tsx`, `components/settings-registry-seam.ts`, `components/settings-all-panel.tsx`, `api/client.ts`
  - Unit & E2E tests: `settings-dialog.test.tsx`, `settings-remote-panel.test.tsx`, `theme-context.test.tsx`, `viewer-prefs-store.test.tsx`, `screen-break.test.tsx`, `settings-address.test.ts`, `app.test.tsx`, `api/client.test.ts`, `tests/e2e/settings-dialog.spec.ts`, `tests/e2e/host-color-picker.spec.ts`, `tests/demo/host-color-palette.demo.ts`, `app/desktop/tests/demo/host-color-palette.demo.ts`.

## Open Questions

None — all scope, placement, and migration choices were settled in discussion.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Move `theme`, `theme_dark`, `theme_light`, `statusBadgeStyle`, and `easter_eggs` to client-side viewer preferences (`prefs.json` `viewer.*` in Desktop App, `localStorage` in browsers) while keeping `instance_color`, `server_colors`, and `server_flairs` on the host `config.yaml`. | Discussed — user explicitly confirmed viewer vs. host-identity split and included `easter_eggs` as a viewer preference. | S:95 R:85 A:95 D:95 |
| 2 | Certain | Move `Host color` (`<HostColorControl />`) from Settings → Appearance to Settings → Hosts (`This host`), leaving Settings → Appearance 100% viewer-scoped. | Discussed — user explicitly chose Settings → Hosts; `This host (<name>)` already holds `Rename`, Tailscale, and `SSH host`. | S:95 R:90 A:95 D:95 |
| 3 | Certain | Drop `theme`, `theme_dark`, `theme_light`, and `easter_eggs` from `internal/settings` immediately and rely on `parse()` ignoring unknown legacy keys in existing `config.yaml` files plus `localStorage` auto-seeding into `prefs.json`. | Discussed — user explicitly approved immediate removal and localStorage seeding; backend has zero consumers of these four keys. | S:95 R:85 A:95 D:95 |
| 4 | Certain | Validate `viewer.theme`, `viewer.themeDark`, and `viewer.themeLight` in `app/desktop/src/prefs.ts` as safe theme-id strings (`^[a-z0-9-]{1,64}$`) rather than a hardcoded catalog enum, and broadcast all five new keys over `prefs:viewer-changed`. | Follows `prefs.ts` Electron-free design and decouples Desktop App releases from frontend theme additions; `prefs:viewer-changed` prevents older host SPAs from reopening their sidebar. | S:85 R:90 A:95 D:90 |
| 5 | Confident | Keep `Easter eggs` in Settings → General → Behaviour (now marked `app`/`local` scope, alongside Notifications) rather than moving it to Appearance. | General → Behaviour already houses the Easter eggs toggle and General already mixes `host` and `app`/`local` rows (Notifications); user only requested moving `Host color` to Hosts. | S:70 R:95 A:85 D:80 |
| 6 | Confident | Redirect legacy `?settings=appearance/host-color` URLs to `hosts/host-color` in `parseSettingsAddress`, while updating `SETTINGS_PLACES.hostColor` to `{ tab: "hosts", section: "host-color" }`. | Matches existing legacy-redirect precedent in `settings-address.ts` (`general/ssh-host`, `general/instance-name`, `remote/*`) so bookmarks and older links continue working. | S:80 R:95 A:95 D:90 |
| 7 | Confident | Handle Desktop App / remote host version skew via a `sharesAppearancePrefs` fallback in `viewer-prefs-store.ts` (stripping appearance keys on seed/write rejection by an older shell and falling back to `localStorage`). | Mirrors the existing `sharesSidebarLayout` fallback in `viewer-prefs-store.ts` so a newer host SPA never breaks seeding or writes when opened in an older Desktop App. | S:80 R:90 A:95 D:90 |

7 assumptions (4 certain, 3 confident, 0 tentative, 0 unresolved).
