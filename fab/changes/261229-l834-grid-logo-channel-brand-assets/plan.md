# Plan: Distinct HexoKit Grid Logo, macOS App Icon & Channel-Aware Brand Assets

**Change**: 261229-l834-grid-logo-channel-brand-assets
**Intake**: `intake.md`

## Requirements

### Brand Assets: Canonical Grid Mark & Desktop Packaging

#### R1: Canonical C3 Stock-Floor Bright Grid SVG
`app/frontend/public/icon-grid.svg` SHALL define the approved **C3 · Stock-Floor Bright** mark in `viewBox="7 10 50 44"` (`width="64" height="64"`) using 100% pure grayscale fills, zero strokes or separating lines, and exactly 18 flat `<polygon>` elements:
- 6 outer border segments identical to `app/frontend/public/icon.svg` (`#b4b4b4` lit trio `{5, 0, 1}`, `#2a2a2a` shadow trio `{2, 3, 4}`).
- 12 inner cube polygons forming a seamless 2×2 chess grid across all three faces:
  - Up (top): `#b0b0b0` (light) / `#888888` (dark)
  - Right (lower): `#969696` (light) / `#737373` (dark)
  - Left: `#747474` (light) / `#545454` (dark)

Stock `app/frontend/public/icon.svg` MUST remain byte-identical and untouched.

- **GIVEN** `app/frontend/public/icon-grid.svg` exists alongside stock `app/frontend/public/icon.svg`
- **WHEN** the SVG is parsed
- **THEN** it has `viewBox="7 10 50 44"`, exactly 18 `<polygon>` elements, zero `stroke` attributes, and uses only the 8 canonical grayscale fills (`#b4b4b4`, `#2a2a2a`, `#b0b0b0`, `#888888`, `#969696`, `#737373`, `#747474`, `#545454`)
- **AND** `app/frontend/public/icon.svg` is unchanged.

#### R2: Icon Generation Pipeline & Distinct Desktop Packaging
`scripts/generate-icons.sh` SHALL generate and commit both stock assets (unchanged) and the full Grid icon set from `app/frontend/public/icon-grid.svg`:
- `app/frontend/public/generated-icons/favicon-grid.svg` (plain file copy)
- `app/frontend/public/generated-icons/icon-grid-192.png` (192×192, `#0f1117` bg, 20% padding)
- `app/frontend/public/generated-icons/icon-grid-512.png` (512×512, `#0f1117` bg, 20% padding)
- `app/frontend/public/generated-icons/icon-grid-512-maskable.png` (512×512, `#0f1117` bg, 40% padding)
- `app/desktop/build-grid/icon.png` (1024×1024, `#0f1117` bg, 20% padding, rounded-rect `dest-in` squircle mask with `rx = Math.round(1024 * 0.2237)`)

`app/desktop/electron-builder.grid.yml` MUST set `directories.buildResources: build-grid` so `HexoKit Grid.app` (macOS), Linux AppImage, and Windows NSIS packages use `build-grid/icon.png` while `app/desktop/electron-builder.yml` continues using `build/icon.png`. `scripts/build-desktop.sh` MUST validate `build-grid/icon.png` when `HEXOKIT_CHANNEL=grid` and `build/icon.png` when `HEXOKIT_CHANNEL=stable`.

- **GIVEN** `scripts/generate-icons.sh` runs
- **WHEN** generation completes
- **THEN** all 5 Grid assets exist with valid SVG/PNG dimensions, `app/desktop/build-grid/icon.png` is 1024×1024 and differs in content from `app/desktop/build/icon.png`, and `electron-builder.grid.yml` references `buildResources: build-grid`.

### Backend: Native SVG Tinting & Channel-Aware PWA / Health

#### R3: Single-Pass Native SVG Tinting for All 8 Grayscale Fills
`icontint.TintSVG` in `app/backend/internal/icontint/icontint.go` SHALL tint all 8 grayscale fills across stock and Grid SVGs (`#b4b4b4`, `#2a2a2a`, `#888888`, `#737373`, `#545454`, `#b0b0b0`, `#969696`, `#747474`) using the existing BT.601 luminance ramp (`tintPixel`) via a single-pass `strings.NewReplacer` so no tinted output hex can be re-replaced by another gray entry.

- **GIVEN** the canonical `icon-grid.svg` bytes and any owned host accent hex (e.g. `#1289e7` or `#7d8792`)
- **WHEN** `icontint.TintSVG(stock, hex)` is called
- **THEN** every one of the 8 grayscale fills is replaced in a single pass with the exact `tintPixel` hex for that luminance
- **AND** zero raw C3 grayscale fills remain in the tinted SVG output (for non-matching accents) while `TintSVG` on stock `icon.svg` remains identical.

#### R4: Channel-Aware PWA Identity Serving & `/api/health` Channel Advertisement
`app/backend/api/pwa.go` SHALL switch asset selection and manifest identity based on `buildid.Current().Channel` (using an exhaustive switch on `buildid.Channel`):
- On `buildid.ChannelStable`: `/manifest.json`, `/generated-icons/favicon.svg`, and `/generated-icons/icon-{192,512,512-maskable}.png` MUST behave byte-identically to existing stock behavior.
- On `buildid.ChannelGrid`:
  - `GET /manifest.json` SHALL serve valid `application/manifest+json` with `"name": "HexoKit Grid"` and `"short_name": "HexoKit Grid"`, preserving `?c=<escaped-descriptor>` cache-busters on icon `src` URLs when an owned instance accent is set.
  - `GET /generated-icons/favicon.svg` SHALL serve `generated-icons/favicon-grid.svg` (tinted via `icontint.TintSVG` and memoized under `"favicon-grid.svg|" + canonical` when an owned accent is configured; `Cache-Control: no-cache`).
  - `GET /generated-icons/icon-{192,512,512-maskable}.png` SHALL serve the corresponding `generated-icons/icon-grid-*.png` asset (tinted via `icontint.TintPNG` and memoized under the Grid asset key when `?c=` carries an owned descriptor; untinted Grid PNG bytes otherwise).

`app/backend/api/health.go` SHALL include `"channel": string(buildid.Current().Channel)` (`"stable"` or `"grid"`) on `GET /api/health`.

- **GIVEN** the server runs with `buildid.Current().Channel == buildid.ChannelGrid`
- **WHEN** clients request `GET /manifest.json`, `GET /generated-icons/favicon.svg`, `GET /generated-icons/icon-192.png`, and `GET /api/health`
- **THEN** `/manifest.json` reports `"name": "HexoKit Grid"` and `"short_name": "HexoKit Grid"`, `/generated-icons/*` serve the Grid SVG/PNG assets (and tint cleanly with owned accents), and `/api/health` includes `"channel": "grid"`
- **AND** when `buildid.Current().Channel == buildid.ChannelStable`, `/manifest.json` and `/generated-icons/*` are byte-identical to stock and `/api/health` includes `"channel": "stable"`.

### Frontend: Channel-Aware Brand Mark, Crumb Indicator & Browser Title

#### R5: Frontend Channel Propagation, Grid `LogoSpinner`, Brand Crumb & Title
- `app/frontend/src/api/client.ts` SHALL add optional `channel?: "stable" | "grid"` to `HealthResponse`.
- `app/frontend/src/contexts/instance-name-context.tsx` SHALL expose `channel: "stable" | "grid"` (default `"stable"`, read from `/api/health`) and export `useBuildChannel(): "stable" | "grid"` (falling back to `"stable"` when no provider is mounted).
- `app/frontend/src/components/logo-spinner.tsx` SHALL support a `"grid"` variant (18 polygons: identical 6-segment `BORDER_SEGMENTS` with `data-ring-segment`, `logo-chase` animation, and `useBrandLogoSweep` hover sweep + 12-polygon C3 2×2 chess `GRID_INNER_FACES`), defaulting to `useBuildChannel()` with an optional explicit `variant?: "stable" | "grid"` prop override, and stamping `data-logo-variant="grid"|"stable"` on `<svg>`.
- `app/frontend/src/components/top-bar.tsx` and `app/frontend/src/components/sidebar/index.tsx` SHALL render a compact monochrome `GRID` pill badge (`data-testid="grid-brand-badge"`) beside the `HexoKit` wordmark whenever `useBuildChannel() === "grid"` (and zero extra elements on `"stable"`), preserving `aria-label="HexoKit home"` on desktop brand links.
- `app/frontend/src/hooks/use-browser-title.ts` SHALL render `"HexoKit Grid"` (or `"HexoKit Grid — {hostname}"`) when running on `channel === "grid"` and `"HexoKit"` (or `"HexoKit — {hostname}"`) on `channel === "stable"`.
- A Playwright demo spec `app/frontend/tests/demo/grid-brand-assets.demo.ts` SHALL demonstrate the Grid brand mark, `GRID` pill badge, browser title, and Grid icon/manifest assets on both desktop and mobile viewports via `just demo`.

- **GIVEN** the SPA loads against a daemon reporting `"channel": "grid"` on `GET /api/health`
- **WHEN** `LogoSpinner`, `TopBar` / `SidebarBrand`, and `useBrowserTitle` render
- **THEN** `LogoSpinner` renders 18 polygons with `data-logo-variant="grid"` while retaining `logo-chase` and `useBrandLogoSweep`, the brand crumb displays the `GRID` pill badge (`data-testid="grid-brand-badge"`), and the dashboard document title begins with `"HexoKit Grid"`
- **AND** when `"channel": "stable"` (or omitted), `LogoSpinner` renders 9 polygons with `data-logo-variant="stable"`, no `GRID` badge is rendered, and the title remains `"HexoKit"`.

### Design Decisions

#### Single-pass `strings.NewReplacer` in `icontint.TintSVG`
**Decision**: Build a single `strings.NewReplacer` from all 8 `(grayHex, tintedHex)` pairs in `icontint.TintSVG`.
**Why**: Sequential `strings.ReplaceAll` calls can collide if a tinted output hex happens to equal a later grayscale fill (for example under slate accents); a single-pass replacer eliminates cascading re-replacement completely.
**Rejected**: Extending the existing `for ... strings.ReplaceAll` loop to 8 entries.
*Introduced by*: 261229-l834-grid-logo-channel-brand-assets

#### Runtime channel advertisement via `GET /api/health` + `useBuildChannel()`
**Decision**: Emit `"channel": "stable"|"grid"` on `GET /api/health` and read it through `InstanceNameContext` (`useBuildChannel()`).
**Why**: Keeps a single SPA bundle compatible with both `hexokit` and `hexokit-grid` binaries without adding a new HTTP route (Constitution IV) or coupling Vite builds to a channel env var; `InstanceNameProvider` already deduplicates `/api/health` once at boot.
**Rejected**: Adding a dedicated `/api/channel` endpoint or compiling separate frontend bundles per channel.
*Introduced by*: 261229-l834-grid-logo-channel-brand-assets

## Tasks

### Phase 1: Brand Assets & Desktop Packaging

- [x] T001 Create canonical C3 Grid SVG `app/frontend/public/icon-grid.svg`, extend `scripts/generate-icons.sh` to generate `app/frontend/public/generated-icons/{favicon-grid.svg,icon-grid-192.png,icon-grid-512.png,icon-grid-512-maskable.png}` and `app/desktop/build-grid/icon.png`, run icon generation, and update `app/desktop/electron-builder.grid.yml` (`buildResources: build-grid`) and `scripts/build-desktop.sh` (channel-aware icon guard) <!-- R1, R2 -->

### Phase 2: Backend Tinting, PWA & Health Channel

- [x] T002 [P] Extend `app/backend/internal/icontint/icontint.go` `TintSVG` with the 3 new C3 chess-light grayscale fills (`#b0b0b0`, `#969696`, `#747474`) using single-pass `strings.NewReplacer`, and add unit tests in `app/backend/internal/icontint/icontint_test.go` <!-- R3 -->
- [x] T003 [P] Update `app/backend/api/pwa.go` (`handleManifest`, `handleFavicon`, `handleGeneratedIcon`) to serve channel-aware Grid assets and `"HexoKit Grid"` manifest identity when `buildid.Current().Channel == buildid.ChannelGrid`, emit `"channel"` on `GET /api/health` in `app/backend/api/health.go`, and add Go unit tests in `app/backend/api/pwa_test.go` and `app/backend/api/health_test.go` <!-- R4 -->

### Phase 3: Frontend Brand Identity & Demo Evidence

- [x] T004 Propagate `channel` via `app/frontend/src/api/client.ts` and `app/frontend/src/contexts/instance-name-context.tsx` (`useBuildChannel`), add the 18-polygon C3 Grid variant to `app/frontend/src/components/logo-spinner.tsx`, render the monochrome `GRID` pill badge in `app/frontend/src/components/top-bar.tsx` and `app/frontend/src/components/sidebar/index.tsx`, update `app/frontend/src/hooks/use-browser-title.ts`, and add Vitest unit tests in `logo-spinner.test.tsx`, `use-browser-title.test.ts`, `top-bar.test.tsx`, and `sidebar/index.test.tsx` <!-- R5 -->
- [x] T005 Add Playwright demo spec `app/frontend/tests/demo/grid-brand-assets.demo.ts` exercising Grid brand mark, `GRID` pill badge, title, and Grid icon/manifest assets on desktop and mobile viewports, and verify targeted backend, frontend, and demo runs pass <!-- R5 -->

## Execution Order

- T001 must complete before T002 and T003 tests run against the committed `icon-grid.svg` and `generated-icons/*-grid*` files.
- T002 and T003 are parallelizable once T001 completes.
- T004 depends on T003's `/api/health` `"channel"` contract; T005 depends on T001–T004.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `app/frontend/public/icon-grid.svg` exists with `viewBox="7 10 50 44"`, 18 flat grayscale `<polygon>` elements, zero strokes, and exact C3 fills (`#b4b4b4`, `#2a2a2a`, `#b0b0b0`, `#888888`, `#969696`, `#737373`, `#747474`, `#545454`), while stock `app/frontend/public/icon.svg` is untouched
- [x] A-002 R2: `scripts/generate-icons.sh` generates `favicon-grid.svg`, `icon-grid-{192,512,512-maskable}.png`, and 1024×1024 squircle `app/desktop/build-grid/icon.png` (distinct from `app/desktop/build/icon.png`), `app/desktop/electron-builder.grid.yml` uses `buildResources: build-grid`, and `scripts/build-desktop.sh` guards the channel's icon file
- [x] A-003 R3: `icontint.TintSVG` tints all 8 grayscale fills in a single pass via `strings.NewReplacer` and matches `TintPNG` luminance ramp values
- [x] A-004 R4: On `buildid.ChannelGrid`, `/manifest.json` returns `"name": "HexoKit Grid"` / `"short_name": "HexoKit Grid"`, `/generated-icons/favicon.svg` serves `favicon-grid.svg`, `/generated-icons/icon-{192,512,512-maskable}.png` serve `icon-grid-*.png`, and `/api/health` emits `"channel": "grid"`
- [x] A-005 R5: Frontend reads `channel` from `/api/health` via `useBuildChannel()`, `LogoSpinner` renders the 18-polygon C3 Grid mark on `channel="grid"` with intact `logo-chase` and `useBrandLogoSweep`, brand crumbs show the `GRID` pill badge (`data-testid="grid-brand-badge"`), and `useBrowserTitle` uses `"HexoKit Grid"`

### Behavioral Correctness

- [x] A-006 R4: On `buildid.ChannelStable`, `/manifest.json` and `/generated-icons/*` serve stock bytes byte-identically and `/api/health` emits `"channel": "stable"`
- [x] A-007 R5: On `channel="stable"` (or absent provider), `LogoSpinner` renders 9 polygons (`data-logo-variant="stable"`), no `GRID` badge appears, and `useBrowserTitle` renders `"HexoKit"`

### Scenario Coverage

- [x] A-008 R3: Unit tests in `app/backend/internal/icontint/icontint_test.go` exercise `TintSVG` on the real `icon-grid.svg` across owned accents (including slate/blue) and confirm zero raw C3 fills remain
- [x] A-009 R4: Unit tests in `app/backend/api/pwa_test.go` and `app/backend/api/health_test.go` exercise both `ChannelStable` and `ChannelGrid` (untinted and tinted with owned/blend accents)
- [x] A-010 R5: Vitest unit tests cover `LogoSpinner` Grid variant + hover sweep, `useBrowserTitle`, `TopBar`, and `Sidebar` brand crumbs across `"stable"` and `"grid"`, and `app/frontend/tests/demo/grid-brand-assets.demo.ts` records desktop + mobile PR evidence via `just demo`

### Edge Cases & Error Handling

- [x] A-011 R4: On `ChannelGrid`, invalid/unowned `?c=` query descriptors on `/generated-icons/icon-*.png` return 200 with untinted Grid PNG bytes (never 400 and never falling back to stable stock PNGs), and separate tint cache keys keep stable and Grid memoized outputs isolated
- [x] A-012 R5: Narrow/collapsed brand crumb rungs (where the `HexoKit` wordmark hides) omit the `GRID` badge cleanly without breaking `SidebarHead` host-square folding or `aria-label="HexoKit home"`

### Code Quality

- [x] A-013 Pattern consistency: Go channel switches over `buildid.Channel` carry `//exhaustive:enforce` with no `default`, frontend uses type narrowing without unnecessary `as` casts, and no comment narration or change IDs appear in code comments
- [x] A-014 No unnecessary duplication: Shared helper/constants reused across `scripts/generate-icons.sh`, `pwa.go`, `logo-spinner.tsx`, and brand crumb components; `just lint`, targeted `just test-backend`, and targeted `just test-frontend` pass

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- should-fix — `app/frontend/src/components/top-bar.tsx:413` — In the legacy single-row `SidebarHead` measurement effect (`!twoRowDesktop`), `ResizeObserver` observes only `head` rather than both `head` and `brand` (unlike the `twoRowDesktop` branch at line 387); if `/api/health` resolves `channel: "grid"` asynchronously after mount on a narrow single-row sidebar, `<GridBrandBadge />` widens `brand` without re-measuring rung folding until `head` resizes.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Guard `buildid.Channel` switches in `app/backend/api/pwa.go` with `//exhaustive:enforce` and no `default` | Required by `fab/project/code-review.md` § Project-Specific Review Rules for closed-set enum switches | S:95 R:95 A:98 D:95 |
| 2 | Confident | Render the `GRID` pill badge in `TopBar` only where the `HexoKit` wordmark is visible (not icon-only collapsed rungs) and extract a tiny shared `<GridBrandBadge />` or helper to avoid duplicating pill classes across `top-bar.tsx` and `sidebar/index.tsx` | Keeps narrow icon-only rungs within their tight horizontal budget and avoids duplicating badge markup across 5 brand anchor sites | S:78 R:90 A:88 D:82 |
| 3 | Confident | Have `grid-brand-assets.demo.ts` route-intercept `/api/health`, `/manifest.json`, and `/generated-icons/*` (serving the real committed Grid assets from disk) when the throwaway rig runs a stable-channel `just demo` build, so `just demo grid-brand-assets --before` clearly shows Before (stable) vs After (Grid) on both desktop and mobile viewports | `scripts/test-e2e.sh` compiles the rig binary on the default channel; serving the committed Grid files in the demo spec demonstrates both the real generated assets and live Grid UI chrome deterministically | S:75 R:85 A:85 D:78 |

3 assumptions (1 certain, 2 confident, 0 tentative).
