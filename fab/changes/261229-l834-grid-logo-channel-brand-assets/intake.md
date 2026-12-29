# Intake: Distinct HexoKit Grid Logo, macOS App Icon & Channel-Aware Brand Assets

**Change**: 261229-l834-grid-logo-channel-brand-assets
**Created**: 2026-12-29

## Origin

> **Plan**: Pure HexoMux `hexokit-grid` (`6b716d6d3be3`, base branch `grid`, authority `deliver`, merge mode `merge-auto`)
> **Issue**: `SHL-126` — *PG3 · Ship distinct HexoKit Grid logo, macOS app icon & channel-aware brand assets*
> **Upstream Decision (`SHL-125` · PG2)**: Approved **C3 · Stock-Floor Bright** logo variant (100% pure grayscale, zero separating lines/strokes, 18 flat polygons: stock 6-polygon outer ring + seamless 2×2 chess grid on all 3 inner cube faces) with native `icontint` tinting, executed in parallel with PG4 (`SHL-127`) and PG5 (`SHL-128`) under strict file-disjoint ownership.

One-shot invocation via `/fab-new` seeded from the `SHL-126` brief and upstream `SHL-125` approval. Reference design study: `docs/wiki/hexokit-grid-logo-studies.html` (commit `8929d0ed2` on `plan-shl-124`).

## Why

`hexokit-grid` (`xk-grid`, `HexoKit Grid.app`) is designed to run side-by-side with stable tmux-based `hexokit` (`xk`, `HexoKit.app`) on the same machine, in the same macOS Dock / Cmd-Tab switcher / Spotlight, and in adjacent browser tabs or installed PWAs. Today, `electron-builder.grid.yml` still sets `directories.buildResources: build` (packaging the identical stock `app/desktop/build/icon.png`), `app/backend/api/pwa.go` serves the stock `"HexoKit"` manifest and stock icons regardless of `buildid.Current().Channel`, `icontint.TintSVG` only knows the 5 stock grayscale fills, and `LogoSpinner` / brand crumbs render the stock 3-face solid cube with no Grid visual indicator.

Without distinct channel-aware brand assets:
1. Users running both `HexoKit.app` and `HexoKit Grid.app` cannot tell them apart in macOS Dock, Cmd-Tab, Linux AppImage launcher, or Windows taskbar/installer.
2. Browser tabs and installed PWAs for `xk-grid` share the same favicon, app icon, title, and `"HexoKit"` manifest name as stable `xk`, causing constant confusion when switching between stable and Grid instances.
3. Extending `icontint.TintSVG` for the 3 new C3 chess-light fills is required so per-host accent coloring (`instance_color` in `config.yaml`) continues to tint the Grid favicon identically to the Grid PNG icons.

The approved **C3 · Stock-Floor Bright** variant solves this with zero visual clutter: it keeps the exact stock outer ring (`#b4b4b4`/`#2a2a2a`, preserving `LogoSpinner`'s loading chase and hover orbit sweep), keeps stock's exact face fills (`#888888`/`#737373`/`#545454`) as the dark chess squares so nothing sinks dark into `#2a2a2a`, lifts only the alternating light squares (`#b0b0b0`/`#969696`/`#747474`), and uses 18 pure flat polygons with zero strokes so it scales cleanly from 16px favicons to 1024px macOS squircles and tints natively via `icontint`.

## What Changes

### 1. Canonical Grid Logo SVG (`app/frontend/public/icon-grid.svg`)

Create `app/frontend/public/icon-grid.svg` implementing the approved **C3 · Stock-Floor Bright** mark — 100% pure grayscale, zero strokes/separating lines, 18 flat polygons in `viewBox="7 10 50 44"`:

```xml
<svg xmlns="http://www.w3.org/2000/svg" viewBox="7 10 50 44" width="64" height="64">
  <!-- HexoKit Grid Logo (C3 · Stock-Floor Bright) — flat-top hexagon, 2x2 chess cube, zero strokes -->

  <!-- Outer border segments — identical to stock (#b4b4b4 lit trio {5,0,1}, #2a2a2a shadow trio {2,3,4}) -->
  <polygon points="44,11.2 56,32 47.5,32 39.5,17.2" fill="#b4b4b4"/>
  <polygon points="56,32 44,52.8 39.5,46.8 47.5,32" fill="#b4b4b4"/>
  <polygon points="44,52.8 20,52.8 24.5,46.8 39.5,46.8" fill="#2a2a2a"/>
  <polygon points="20,52.8 8,32 16.5,32 24.5,46.8" fill="#2a2a2a"/>
  <polygon points="8,32 20,11.2 24.5,17.2 16.5,32" fill="#2a2a2a"/>
  <polygon points="20,11.2 44,11.2 39.5,17.2 24.5,17.2" fill="#b4b4b4"/>

  <!-- Inner cube — seamless 2x2 chess grid on all 3 faces (Up, Right, Left) -->
  <!-- Up (top): V0(24.5,17.2) -> V1(39.5,17.2) -> V2(47.5,32) -> C(32,32) — #b0b0b0 / #888888 -->
  <polygon points="24.5,17.2 32,17.2 35.875,24.6 28.25,24.6" fill="#b0b0b0"/>
  <polygon points="32,17.2 39.5,17.2 43.5,24.6 35.875,24.6" fill="#888888"/>
  <polygon points="28.25,24.6 35.875,24.6 39.75,32 32,32" fill="#888888"/>
  <polygon points="35.875,24.6 43.5,24.6 47.5,32 39.75,32" fill="#b0b0b0"/>

  <!-- Right (lower): C(32,32) -> V2(47.5,32) -> V3(39.5,46.8) -> V4(24.5,46.8) — #969696 / #737373 -->
  <polygon points="32,32 39.75,32 35.875,39.4 28.25,39.4" fill="#969696"/>
  <polygon points="39.75,32 47.5,32 43.5,39.4 35.875,39.4" fill="#737373"/>
  <polygon points="28.25,39.4 35.875,39.4 32,46.8 24.5,46.8" fill="#737373"/>
  <polygon points="35.875,39.4 43.5,39.4 39.5,46.8 32,46.8" fill="#969696"/>

  <!-- Left: V0(24.5,17.2) -> C(32,32) -> V4(24.5,46.8) -> V5(16.5,32) — #747474 / #545454 -->
  <polygon points="24.5,17.2 28.25,24.6 24.375,32 20.5,24.6" fill="#747474"/>
  <polygon points="28.25,24.6 32,32 28.25,39.4 24.375,32" fill="#545454"/>
  <polygon points="20.5,24.6 24.375,32 20.5,39.4 16.5,32" fill="#545454"/>
  <polygon points="24.375,32 28.25,39.4 24.5,46.8 20.5,39.4" fill="#747474"/>
</svg>
```

Stock `app/frontend/public/icon.svg` remains completely untouched.

### 2. Icon Generation Pipeline (`scripts/generate-icons.sh`) & Committed Grid Assets

Extend `scripts/generate-icons.sh` (`just icons`) so it validates both `app/frontend/public/icon.svg` and `app/frontend/public/icon-grid.svg`, keeps all stock outputs unchanged, and additionally generates and commits the full Grid asset set using the identical dark plate (`#0f1117`), padding ratios, and 1024px macOS squircle `dest-in` corner mask (`rx = Math.round(1024 * 0.2237)`):

| Asset | Source | Dimensions / Treatment |
|---|---|---|
| `app/frontend/public/generated-icons/favicon-grid.svg` | `icon-grid.svg` | Plain file copy |
| `app/frontend/public/generated-icons/icon-grid-192.png` | `icon-grid.svg` | 192×192, `#0f1117` bg, 20% padding |
| `app/frontend/public/generated-icons/icon-grid-512.png` | `icon-grid.svg` | 512×512, `#0f1117` bg, 20% padding |
| `app/frontend/public/generated-icons/icon-grid-512-maskable.png` | `icon-grid.svg` | 512×512, `#0f1117` bg, 40% padding |
| `app/desktop/build-grid/icon.png` | `icon-grid.svg` | 1024×1024, `#0f1117` bg, 20% padding, rounded-rect `dest-in` squircle mask |

Run `scripts/generate-icons.sh` and commit the generated Grid icon files so desktop packaging and Go embedded SPA builds need neither `sharp` nor Node at build time. Verify `app/desktop/build/icon.png` and `app/desktop/build-grid/icon.png` are distinct (different SHA-256 digests).

### 3. Desktop Packaging (`app/desktop/electron-builder.grid.yml`, `scripts/build-desktop.sh`)

- In `app/desktop/electron-builder.grid.yml`: change `directories.buildResources` from `build` to `build-grid`. `electron-builder` automatically derives macOS `.icns`, Windows `.ico`, and Linux AppImage icons from `build-grid/icon.png` while `app/desktop/electron-builder.yml` remains untouched (`buildResources: build`).
- In `scripts/build-desktop.sh`: make the pre-build icon existence guard channel-aware — check `build-grid/icon.png` when `HEXOKIT_CHANNEL=grid` and `build/icon.png` when `HEXOKIT_CHANNEL=stable`.

### 4. Backend Native SVG Tinting (`app/backend/internal/icontint/icontint.go`)

- Extend `logoGrayFills` to cover all 8 canonical grayscale fills used across stock `icon.svg` and Grid `icon-grid.svg`:
  - Existing 5: `"#b4b4b4"`, `"#2a2a2a"`, `"#888888"`, `"#737373"`, `"#545454"`
  - Added 3 (C3 chess lights): `"#b0b0b0"`, `"#969696"`, `"#747474"`
- Perform replacement in `TintSVG` with a single-pass `strings.NewReplacer` built from all 8 `(gray, tintedHex)` pairs rather than sequential `strings.ReplaceAll` loops, guaranteeing that no tinted output hex can ever be re-matched by a later gray fill entry (e.g., for near-neutral slate accents).
- `TintPNG` operates per pixel by luminance and already tints Grid PNGs identically with zero changes.
- Add unit tests in `app/backend/internal/icontint/icontint_test.go` covering `TintSVG` on the real `app/frontend/public/icon-grid.svg` (verifying all 8 grayscale fills are tinted to their exact ramp hexes, zero raw grayscale fills remain, and outputs match `TintPNG` luminance math).

### 5. Backend Channel-Aware PWA Serving & Channel Advertisement (`app/backend/api/pwa.go`, `app/backend/api/health.go`)

- **`app/backend/api/pwa.go`**: Branch on `buildid.Current().Channel`:
  - **`ChannelStable`**: 100% unchanged byte-for-byte (`manifest.json`, `generated-icons/favicon.svg`, `generated-icons/icon-{192,512,512-maskable}.png`).
  - **`ChannelGrid`**:
    - `handleFavicon` (`GET /generated-icons/favicon.svg`): reads `"generated-icons/favicon-grid.svg"` and memoizes tinted SVG under `"favicon-grid.svg|" + canonical`.
    - `handleGeneratedIcon` (`GET /generated-icons/icon-{192,512,512-maskable}.png`): maps requested route filename to its Grid stock asset (`icon-192.png` → `generated-icons/icon-grid-192.png`, `icon-512.png` → `generated-icons/icon-grid-512.png`, `icon-512-maskable.png` → `generated-icons/icon-grid-512-maskable.png`) and memoizes tinted PNG under the Grid asset key (`"icon-grid-192.png|" + canonical`, etc.). Because `index.html`'s `<link rel="apple-touch-icon">` and `sw.js`'s default notification icon already request `/generated-icons/icon-192.png`, they automatically serve the Grid icon on `channel=grid` with zero `index.html` or `sw.js` changes.
    - `handleManifest` (`GET /manifest.json`): replaces `"name": "HexoKit"` → `"name": "HexoKit Grid"` and `"short_name": "HexoKit"` → `"short_name": "HexoKit Grid"`, then applies the existing `?c=<escaped-descriptor>` icon `src` cache-buster rewrite when an owned accent is configured. Remains valid JSON and leaves `channel=stable` untouched.
- **`app/backend/api/health.go`**: Emit `"channel": string(buildid.Current().Channel)` (`"stable"` or `"grid"`) on `GET /api/health`. Additive, always present, zero new routes (Constitution IV).
- Add Go unit tests in `app/backend/api/pwa_test.go` and `app/backend/api/health_test.go` using `buildid.OverrideForTest(buildid.ChannelGrid)` to verify:
  - Grid `/manifest.json` returns `"name": "HexoKit Grid"`, `"short_name": "HexoKit Grid"`, and properly applies `?c=` with owned accents while `stable` remains byte-identical to stock.
  - Grid `/generated-icons/favicon.svg` serves `favicon-grid.svg` bytes when untinted and tints all 8 grayscale fills when an owned accent is set.
  - Grid `/generated-icons/icon-{192,512,512-maskable}.png` serves the `icon-grid-*.png` bytes when untinted and tints them when `?c=` is passed.
  - `/api/health` emits `"channel": "stable"` on stable and `"channel": "grid"` on grid.

### 6. Frontend Channel Detection, Grid `LogoSpinner`, Brand Crumb & Browser Title

- **Channel propagation (`app/frontend/src/api/client.ts`, `app/frontend/src/contexts/instance-name-context.tsx`)**:
  - Add optional `channel?: "stable" | "grid"` to `HealthResponse` in `client.ts`.
  - Expose `channel: "stable" | "grid"` on `InstanceNameContext` (populated from `GET /api/health`, defaulting to `"stable"` when omitted or when no provider is mounted) and export a convenience hook `useBuildChannel(): "stable" | "grid"` so any component can read the channel safely without requiring provider boilerplate in isolated unit tests.
- **`app/frontend/src/components/logo-spinner.tsx`**:
  - Add `GRID_INNER_FACES` containing the exact 12 C3 chess polygons (matching `icon-grid.svg`).
  - Add optional `variant?: "stable" | "grid"` prop to `LogoSpinner`; default to `useBuildChannel()` when omitted.
  - When resolved variant is `"grid"`, render the 6 identical `BORDER_SEGMENTS` (preserving `data-ring-segment`, `logo-chase` animation, and `useBrandLogoSweep` hover orbit) + the 12 `GRID_INNER_FACES` polygons (18 polygons total, `data-logo-variant="grid"`). When `"stable"`, render the exact existing 6 border + 3 inner polygons (`data-logo-variant="stable"`).
- **Brand crumb & sidebar brand indicator (`app/frontend/src/components/top-bar.tsx`, `app/frontend/src/components/sidebar/index.tsx`)**:
  - When `useBuildChannel() === "grid"`, render a compact monochrome `GRID` pill badge (`data-testid="grid-brand-badge"`, uppercase `9px`/`9.5px`, tracked, subtle border + muted surface using theme tokens so dark and light themes both read cleanly) immediately beside the `HexoKit` wordmark in `SidebarHead`, collapsed/legacy `TopBar` brand crumbs (whenever the wordmark is visible), and mobile `SidebarBrand`.
  - Keep `aria-label="HexoKit home"` on desktop top-bar brand anchors so existing accessibility and Playwright E2E locators stay stable across channels, while `LogoSpinner` + the `GRID` badge visibly distinguish Grid from stable. On `channel === "stable"`, render zero extra elements (100% unchanged).
- **Browser tab title (`app/frontend/src/hooks/use-browser-title.ts`, `app/frontend/src/app.tsx`)**:
  - Accept optional `channel?: "stable" | "grid"` (or read `useBuildChannel()` inside `useBrowserTitle`) so dashboard/non-terminal titles read `"HexoKit Grid — {hostname}"` (or `"HexoKit Grid"`) when `channel === "grid"`, while remaining `"HexoKit — {hostname}"` / `"HexoKit"` on `channel === "stable"`.
- **Unit tests & PR evidence (`just demo`)**:
  - Frontend Vitest unit tests in `logo-spinner.test.tsx`, `use-browser-title.test.ts`, `top-bar.test.tsx`, and `sidebar/index.test.tsx` covering `channel="grid"` vs `channel="stable"` (18 vs 9 polygons, `GRID` brand badge presence/absence, hover sweep compatibility on Grid variant, browser title `"HexoKit Grid"`).
  - Demo recording via `just demo` (`app/frontend/tests/demo/<name>.demo.ts`) exercising desktop and mobile viewports showing the Grid brand mark, `GRID` badge, and Grid icon/manifest assets on `channel=grid` (mocking/serving Grid channel response or running with Grid build flag on the throwaway rig — concrete approach pinned in `plan.md`).

## Affected Memory

- `hexokit/pwa-and-push`: (modify) Document `icon-grid.svg`, Grid generated icon assets (`favicon-grid.svg`, `icon-grid-{192,512,512-maskable}.png`), channel-aware `handleManifest`/`handleFavicon`/`handleGeneratedIcon` switching on `buildid.ChannelGrid`, and `icontint.TintSVG`'s 8-fill single-pass replacer.
- `hexokit/desktop-shell`: (modify) Document `app/desktop/build-grid/icon.png` and `electron-builder.grid.yml` `buildResources: build-grid` so `HexoKit Grid.app` packages a distinct 1024px squircle icon.
- `hexokit/ui/top-bar`: (modify) Document the channel-aware `GRID` pill badge beside the `HexoKit` wordmark in `SidebarHead`, collapsed `TopBar` brand crumb, and mobile `SidebarBrand`, plus `HexoKit Grid` browser title when `channel=grid`.
- `hexokit/ui/visual-design`: (modify) Document the C3 Stock-Floor Bright Grid variant of `LogoSpinner` (18 polygons: identical 6-segment border ring + 12-polygon 2×2 chess inner cube) and `useBuildChannel()` wiring.
- `hexokit/api-and-sockets`: (modify) Document the additive `channel` (`"stable"` | `"grid"`) field on `GET /api/health`.

## Impact

- **Desktop packaging**: `app/desktop/build-grid/icon.png` (new), `app/desktop/electron-builder.grid.yml`, `scripts/build-desktop.sh`
- **Icon pipeline & public assets**: `scripts/generate-icons.sh`, `app/frontend/public/icon-grid.svg` (new), `app/frontend/public/generated-icons/{favicon-grid.svg,icon-grid-192.png,icon-grid-512.png,icon-grid-512-maskable.png}` (new)
- **Backend Go**: `app/backend/internal/icontint/icontint.go` (+ `_test.go`), `app/backend/api/pwa.go` (+ `_test.go`), `app/backend/api/health.go` (+ `_test.go`)
- **Frontend React/TS**: `app/frontend/src/api/client.ts`, `app/frontend/src/contexts/instance-name-context.tsx`, `app/frontend/src/components/logo-spinner.tsx` (+ `.test.tsx`), `app/frontend/src/components/top-bar.tsx` (+ `.test.tsx`), `app/frontend/src/components/sidebar/index.tsx` (+ `.test.tsx`), `app/frontend/src/hooks/use-browser-title.ts` (+ `.test.ts`)
- **Demo / Verification**: `app/frontend/tests/demo/` spec for `just demo` PR evidence on desktop & mobile viewports.
- **Disjointness with parallel builds (`SHL-127`, `SHL-128`)**: Stays strictly within the PG3 ownership boundary (logo/icon assets, `electron-builder.grid.yml`, `generate-icons.sh`, `icontint`, `api/pwa.go`, `api/health.go` 1-field addition, `logo-spinner.tsx`, brand crumb & title). Touches zero Grid workspace routing, Host Overview, Plan Machine, `xk riff`, or Host Operator files.
- **Target base branch**: `grid`.

## Open Questions

None — logo geometry, grayscale fills, file ownership, and acceptance criteria were explicitly locked in upstream `SHL-125` (PG2) and `SHL-126` (PG3).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use C3 · Stock-Floor Bright (18 flat grayscale polygons, zero strokes: outer ring `#b4b4b4`/`#2a2a2a`, Up `#b0b0b0`/`#888888`, Right `#969696`/`#737373`, Left `#747474`/`#545454`) as the canonical Grid mark | Explicitly approved in upstream `SHL-125` and specified verbatim in `docs/wiki/hexokit-grid-logo-studies.html` (`8929d0ed2`) | S:98 R:90 A:98 D:98 |
| 2 | Certain | Place the 1024px Grid desktop icon at `app/desktop/build-grid/icon.png` and point `electron-builder.grid.yml` `directories.buildResources` to `build-grid` | `electron-builder` auto-discovers `icon.png` inside `buildResources` for macOS `.icns`, Windows `.ico`, and Linux AppImage without touching `build/icon.png` for stable | S:90 R:92 A:95 D:92 |
| 3 | Certain | Use single-pass `strings.NewReplacer` across all 8 grayscale fills in `icontint.TintSVG` | Prevents cascading double-replacement if a tinted hex happens to collide with another grayscale fill while tinting both stock and Grid SVGs natively | S:92 R:95 A:96 D:95 |
| 4 | Confident | Expose `"channel"` (`"stable"` or `"grid"`) on `GET /api/health` and read it via `InstanceNameContext` (`useBuildChannel()`) rather than adding a new endpoint or build-time Vite env | Constitution IV forbids unnecessary new routes; `GET /api/health` is already deduplicated once at boot by `InstanceNameProvider`, and runtime detection lets one SPA bundle serve both `stable` and `grid` binaries cleanly | S:75 R:78 A:82 D:75 |
| 5 | Confident | Keep `aria-label="HexoKit home"` on desktop brand links across both channels while adding a visible monochrome `GRID` pill badge (`data-testid="grid-brand-badge"`) beside the `HexoKit` wordmark on `channel=grid` | Preserves all existing Playwright E2E brand selectors (`getByLabel("HexoKit home")`) while matching the `docs/wiki/hexokit-grid-logo-studies.html` TopBar brand crumb mock | S:72 R:80 A:78 D:70 |
| 6 | Confident | Serve Grid PNGs and favicon at the existing `/generated-icons/{favicon.svg,icon-192.png,icon-512.png,icon-512-maskable.png}` routes when `buildid.Current().Channel == ChannelGrid`, and rewrite `"name"`/`"short_name"` to `"HexoKit Grid"` in `handleManifest` | Zero changes needed to `index.html` or `sw.js`; `apple-touch-icon`, browser favicon, Web Push notification icon, and PWA manifest all switch atomically by daemon build channel while keeping `channel=stable` byte-identical | S:78 R:80 A:82 D:76 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
