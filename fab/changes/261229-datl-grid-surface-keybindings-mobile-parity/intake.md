# Intake: Grid Terminal/Webview Surface Polish, Keybinding Registry & Mobile Parity

**Change**: 261229-datl-grid-surface-keybindings-mobile-parity
**Created**: 2026-12-29

## Origin

Initiated from Plan Machine issue **SHL-114** (`GP5 · Grid terminal/webview surface polish, keybinding registry & mobile parity`) under Plan **Grid UI Polish (`f47309bbb2b7`)**, targeting base branch `grid` (`Authority: deliver`, `Merge mode: merge-auto`), building directly on upstream **SHL-111** (`GP2 · Human review & approval of target Grid UI prototype` — outcome: **Converge on main chrome primitives**).

> Implement the approved Grid surface chrome, keybinding unification, and mobile polish from `GP1`/`GP2` in a standalone PR targeting `base_branch: grid`.
>
> **File Ownership (disjoint for parallel builds):**
> - `app/frontend/src/components/grid/surfaces/*`
> - `app/frontend/src/components/grid/grid-mobile-stack-bar.tsx`
> - `app/frontend/src/lib/grid-chords.ts`, `app/frontend/src/lib/keybindings.ts`
>
> **Scope:**
> - Terminal surface parity (`grid-terminal-surface.tsx`): wire `ComposeStrip` (docked compose box), `TerminalLinkCard` (hover card + single-open click model), terminal search bar, and `TtyOverflowMenu` / usage popover.
> - Webview surface parity (`grid-webview-surface.tsx`): wire Desktop Shell `runkitShell.web` native Chromium guest engine (falling back to `WebFrameIframe` in browser), apply `main`'s URL-bar diet + icon glyphs (replacing `◀`/`▶`), and replace hardcoded `https://example.com` placeholder with a clean empty/address prompt.
> - Unified keybinding registry: register Grid actions in `lib/keybindings.ts` so they appear in `Settings → Shortcuts` and respect user overrides instead of colliding via ad-hoc `Alt+*` capture listeners.
> - Mobile parity: align `GridMobileStackBar` with `main`'s mobile bottom bar / compose toolbar and 375px single-row touch-target budget.
>
> **Acceptance:**
> - Unit + Playwright E2E tests verify compose send, terminal link hover/click, unified shortcut registry entries, webview engine selection, and 375px mobile layout with zero horizontal overflow.
> - Include `just demo` Before/After recordings (web desktop + mobile, and Electron shell if `runkitShell.web` path is touched) in PR body.
> - Targets branch `grid`.

## Why

1. **Feature & visual regression vs. `main` on `/workspace`**: HexoKit's `/workspace` Grid UI currently mounts bare surface wrappers (`GridTerminalSurface`, `GridWebviewSurface`), a minimal mobile stack pill bar (`GridMobileStackBar`), and an isolated ad-hoc `Alt+*` keydown matcher (`lib/grid-chords.ts`). Compared with `main`'s polished terminal/web chrome:
   - Grid terminals lack the docked `ComposeStrip` (IME/dictation, multiline drafting, `Enter`/`Shift+Enter`/`Alt+Enter` send/insert, readline keys, per-target drafts, and sent-history recall), have no `TtyOverflowMenu` or `TtyUsagePopover` telemetry, do not wire `findOpen`/`TERMINAL_FIND_OPEN_EVENT` into `GridTerminal`'s `FindBar`, and have no listener handling `TERMINAL_LINK_EVENT` (`mode: "internal"`) so plain-clicking a terminal hyperlink falls back to `window.open` instead of opening inside a Grid webview or navigating canonical tab links in-app.
   - Grid webviews hardcode `<WebFrameIframe>` even inside the Electron Desktop Shell (missing `runkitShell.web` native Chromium `WebContentsView` guests, cross-origin find, DevTools, and sites that send `X-Frame-Options` / `CSP frame-ancestors`), render raw Unicode characters (`◀`, `▶`, `↻`, `↗`) instead of `main`'s SVG register glyphs and URL-bar diet (`webKindChip`, `displayForm`, zoom chip, `WebOverflowMenu`, `FindBar`), and render a red `"Webview Unreachable"` error card whenever `storedUrl` is empty (while newly created webviews default to hardcoded `https://example.com`).
   - Grid keyboard chords live in hardcoded `Alt+*` branches inside `lib/grid-chords.ts`, invisible in `Settings → Shortcuts`, non-rebindable, and prone to macOS Option-composition / browser-chord collisions.
   - `GridMobileStackBar` shows only stack pills plus `+`/`×` without `main`'s mobile bottom-bar compose toggle, terminal key controls, or 375px single-row touch-target discipline.
2. **Consequence of not fixing**: Users migrating to `/workspace` on `grid` lose daily-driver ergonomics (docked compose, native Electron webviews, customizable shortcuts, mobile terminal input) and encounter split-brain shortcut behavior between `Settings → Shortcuts` and Grid routes.
3. **Why converge on `main`'s primitives**: Upstream `SHL-111` (GP2) explicitly chose convergence on `main`'s battle-tested chrome primitives (`ComposeStrip`, `TerminalLinkCard`, `FindBar`, `TtyOverflowMenu`, `TtyUsagePopover`, `WebFrameNative`, `WebOverflowMenu`, `top-bar-icons.tsx`, `lib/keybindings.ts`, `controlClass`) rather than building parallel Grid-only forks, keeping behavior, visual tokens, accessibility, and memory contracts unified while respecting the disjoint File Ownership boundaries for parallel GP3/GP4/GP5 delivery.

## What Changes

### 1. Terminal Surface Parity (`app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx` + helpers in `surfaces/`)

- **Live stream capture & shared Grid terminal sender registry (`surfaces/grid-active-terminal.ts`)**:
  - `GridTerminalSurface` passes a thin delegating proxy around `getGridTerminalMux()` to `<GridTerminal mux={...} />` whose `subscribe(...)` captures the active `GridStreamHandle` into a ref without modifying `grid-terminal.tsx` or `grid-mux.ts`.
  - When `focused && activeInStack && term.state === "live"`, `GridTerminalSurface` registers `{ surfaceId, muxId, terminalId, title, sendText, sendKey, sendPaste, focusTerminal }` in a lightweight module store (`grid-active-terminal.ts`) consumed by both the docked compose delivery adapter and `GridMobileStackBar`'s mobile key controls, clearing on unmount when still the active registrant.
- **Docked `ComposeStrip` integration**:
  - Add a minimal, strictly additive optional `terminalAdapter` prop to `ComposeStrip` (`app/frontend/src/components/compose-strip.tsx`) — `{ draftKey: string; label: string; onSend: (text: string, mode: "submit" | "insert" | "enter") => Promise<void>; canUpload?: boolean }` — leaving all existing tmux `FocusedTerminalContext` / `sendToWindow` and `selectionTarget` callers completely unchanged.
  - `GridTerminalSurface` mounts `<ComposeStrip dockedInTile terminalAdapter={...} onEscapeToTerminal={...} />` at the bottom of the live terminal surface flex column (`flex flex-col h-full w-full min-h-0 min-w-0`), keyed per surface (`grid:${term.mux_id}:${term.terminal_id}`):
    - `mode === "submit"`: calls `stream.inputPaste(text)` followed by `stream.inputKey("Enter")` (or `stream.inputText("\r")`); returns rejected promise if stream is not writable (`!stream.isOwner || stream.readOnly`) so draft is preserved on failure.
    - `mode === "enter"`: calls `stream.inputKey("Enter")` (bare `\r` on empty composer).
    - `mode === "insert"`: calls `stream.inputPaste(text)` without sending Enter (`Alt+Enter` bracketed append).
  - Mount the docked strip only on the focused/active desktop terminal surface (on mobile, `GridMobileStackBar` coordinates with the footer compose dock / mobile bar so two strips never stack simultaneously).
  - Preserve `data-compose-strip` / `data-testid="compose-strip"` / `compose-strip-input` / `compose-tongue`, `ChromeContext.composeStripEnabled`, `compose-strip-events` focus/toggle state, card/compact morph, readline keys, and sent-history recall.
- **Terminal search bar (`FindBar`) wiring**:
  - Maintain `[findOpen, setFindOpen]` state in `GridTerminalSurface` and pass `findOpen={findOpen}` and `onFindOpenChange={setFindOpen}` to `<GridTerminal />`.
  - Listen for `TERMINAL_FIND_OPEN_EVENT` (`terminal-find:open`) on `document` while `focused && activeInStack` to open `FindBar`, and also open it from `<TtyOverflowMenu onFind={() => setFindOpen(true)} />`.
- **`TtyOverflowMenu` & `TtyUsagePopover` telemetry**:
  - Render a compact terminal surface utility bar (aligned with `main`'s right-side TTY cluster anatomy) inside `GridTerminalSurface` hosting:
    - `<TtyUsagePopover win={projectedWin} tileWidth={tileWidth} compact hasRightActions />` when `term.agent?.context_usage` is present, translating `ReconciledTerminal` + `AgentStateSidecar` (`context_usage`, `state`, `agent_session`, `cwd`, `title`) into a lightweight `WindowInfo` projection measured via `ResizeObserver` on the surface container.
    - `<TtyOverflowMenu canFindAndExport canExportChat={false} onFind={() => setFindOpen(true)} />` (`▾` menu with `Find in terminal` + resolved shortcut hint).
- **`TerminalLinkCard` hover card + single-open click model**:
  - `GridTerminal` already renders `<TerminalLinkCard>` on OSC 8 hyperlink hover (clamped to `viewportRef`) and dispatches `TERMINAL_LINK_EVENT` (`rk:terminal-link-open`) via `openSafeTerminalUrl(uri, { mode })` without forwarding the mousedown to terminal mouse tracking.
  - Wire a `TERMINAL_LINK_EVENT` listener in `GridTerminalSurface` (active when `focused && activeInStack`) that calls `e.preventDefault()` to guarantee single-open semantics (never double-opening via both internal handler and `dispatchTerminalLink`'s fallback `window.open`):
    - `mode === "external"` (`Cmd/Ctrl+click` or hover card external button): opens `detail.uri` once via `window.open(detail.uri, "_blank", "noopener,noreferrer")`.
    - `mode === "internal"` (plain click or hover card primary button): classifies via `classifyTerminalLink(detail.uri, selfOrigins)` — canonical tab / app-route links navigate in-app; HTTP(S)/proxy URLs invoke an optional `onOpenWebviewLink` callback (or dispatch a Grid webview open helper using `GridWorkspaceContext` when mounted, falling back to single external open only in isolated mounts without workspace context).

### 2. Webview Surface Parity (`app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx`)

- **Native Chromium guest engine (`runkitShell.web`) with browser iframe fallback**:
  - Select engine per render using `main`'s pure rule: `selectWebEngineKind(canShellWeb(), nativeEnabled)` where `nativeEnabled` reads `useLocalStorageBoolean(WEB_NATIVE_ENGINE_PREF_KEY, WEB_NATIVE_ENGINE_DEFAULT)`.
  - Render `<WebFrameNative>` when `engineKind === "native"` and `<WebFrameIframe>` when `engineKind === "iframe"`, keyed by `${engineKind}:${normalizedStored}` so preference flips remount cleanly and URL changes re-key the frame.
  - Pass `chordTable` (`useMemo(() => buildWebChordTable(bindings), [bindings])`), `retentionScope={{ server: "grid", windowId: surface.id }}`, `onZoomStep={applyZoom}`, and `zoom` (per-origin bucket via `lib/web-zoom.ts`: `readWebZoom`, `writeWebZoom`, `stepWebZoom`) to the active engine.
  - Call `handleRef.current?.destroy?.()` before replacing the stored URL slot so stale native guests are explicitly destroyed rather than parked.
- **URL-bar diet + `main`'s SVG register glyphs + `WebOverflowMenu` + `FindBar`**:
  - Replace the current raw Unicode buttons (`◀`, `▶`, `↻`, `↗`) and ad-hoc form row with `main`'s 33px raised `bg-bg-card` URL bar (`h-[33px] border-b rk-card-border bg-bg-card`):
    - `<WebBackGlyph />` / `<WebForwardGlyph />` (desktop non-onboarding, rendered when `supports.history`, disabled on `!canGoBack`/`!canGoForward`), `<RefreshGlyph />`, inset address wrapper (`bg-bg-inset focus-within:border-accent-green`) with leading `webKindChip(storedUrl)` (`data-testid="web-kind-chip"`) + display/edit split (`displayForm` at rest, raw URL on focus), conditional zoom chip (`data-testid="web-zoom-chip"` when `zoom !== 1`), `<FindGlyph />`, `<OpenExternalGlyph />`, and `<MoreGlyph />` anchoring `<WebOverflowMenu>` (zoom stepper `− NNN% +`, `Inspect page` when `supports.devtools`, and on mobile the folded Back/Forward/Find/Open rows).
    - Every `<Tip>` in the URL bar passes `placement="top"` so native Electron `WebContentsView` guests composited above the DOM never clip tooltips.
    - Mount `<FindBar>` below the URL bar when `findOpen` is true (routing to `handleRef.current?.find` / `stopFind`, showing `page is cross-origin — find unavailable` when `!supports.find`), and a subtle top load-progress line while `frameState?.loading`.
- **Clean empty/address prompt (replacing hardcoded `https://example.com` placeholder)**:
  - Check `!storedUrl.trim()` **before** `reconciled?.state === "unreachable"` (note: backend `reconcileNonTerminal` returns `unreachable` / `"empty webview url"` when `url === ""`).
  - When `storedUrl.trim() === ""`, render a clean onboarding/address-prompt panel (`data-testid="grid-webview-empty"`) matching `IframeWindow`'s onboarding visual language (`://` glyph, `"Open a page or local preview"`, guidance for `localhost:3000`, `/present/…`, and `https://…`, with the URL input carrying `placeholder="localhost:3000 · /present/… · https://…"` and auto-focusable) instead of a red `Webview Unreachable` error overlay.
  - Update the 1-line webview default in `app/frontend/src/components/grid/grid-workspace-page.tsx:57` (`webview: { url: "https://example.com" }` → `webview: { url: "" }`) so newly created webview surfaces open directly on the clean empty/address prompt. <!-- assumed: 1-line default change in grid-workspace-page.tsx:57 is acceptable alongside owned files to satisfy the brief's "replace hardcoded https://example.com placeholder" requirement -->

### 3. Unified Keybinding Registry (`app/frontend/src/lib/keybindings.ts`, `app/frontend/src/lib/grid-chords.ts`)

- **Register Grid actions in `DEFAULT_BINDINGS` (`app/frontend/src/lib/keybindings.ts`)**:
  - Reuse existing canonical registry actions where Grid and `main` share identical semantics:
    - `prev-tab` → `window-prev` (`⌘↑` / `⇧Ctrl+↑`)
    - `next-tab` → `window-next` (`⌘↓` / `⇧Ctrl+↓`)
    - `new-tab` → `create-window` (`⌘T` / `⇧Ctrl+T`)
    - `smart-close-surface` → `kill-window` (`⌘W` / `⇧Ctrl+W`)
    - `toggle-sidebar` → `sidebar-toggle` (`⌘S` / `⇧Ctrl+S`)
    - `toggle-gui-capture` → `gui-capture-toggle` (`⇧⌘G` / `⇧Ctrl+G`)
    - `show-shortcuts` → `shortcuts-overlay` (`⌘/` / `⇧Ctrl+/`)
  - Register dedicated Grid stack/surface actions in `DEFAULT_BINDINGS` (`scope: "terminal"`, conflict-free across all 4 host matrices — mac/other × shell/browser — verified by `findConflicts` in `keybindings.test.ts`):
    - `grid-focus-prev-stack` ("Previous stack", `code: "BracketLeft"`, `tier: "shifted"`, `macTier: "optcmd"` or conflict-free default — verify against `go-back` `BracketLeft` and `session-prev` `ArrowLeft`! Note: `ArrowLeft`/`ArrowRight` on `mac` `optcmd` are claimed by `MAC_SHELL_OPTCMD_CLAIMS` host cycling, and `BracketLeft`/`BracketRight` on `shifted` are taken by `go-back`/`go-forward` on Win/Linux. Let's pick guaranteed conflict-free defaults in `DEFAULT_BINDINGS`, e.g., `grid-focus-prev-stack` / `grid-focus-next-stack` / `grid-prev-surface` / `grid-next-surface` / `grid-toggle-maximize` / `grid-terminate-surface` using unclaimed codes/tiers or keyless-base + rebindable entries with conflict-free defaults — exact chord table verified by `findConflicts(resolveBindings(DEFAULT_BINDINGS, {}, host), host.platform) === []` for all 4 `ALL_HOSTS`!).
    - Specifically, because `scope: "terminal"` shadows `scope: "global"` cleanly in `findConflicts` (scoped-vs-global is precedence, not a conflict — only equal scopes conflict!), `scope: "terminal"` bindings with distinct codes among `terminal`-scoped rows can cleanly claim:
      - `grid-focus-prev-stack` (`scope: "terminal"`, `ignoreInputs: true`, `label: "Focus previous stack"`): `code: "ArrowLeft"`, `tier: "shifted"`, `macTier: "cmd"` (`⌘←` on mac, `⇧Ctrl+←` on Win/Linux — terminal-scoped, zero conflict with other `terminal` bindings; `session-prev` is `global`!).
      - `grid-focus-next-stack` (`scope: "terminal"`, `ignoreInputs: true`, `label: "Focus next stack"`): `code: "ArrowRight"`, `tier: "shifted"`, `macTier: "cmd"` (`⌘→` on mac, `⇧Ctrl+→` on Win/Linux).
      - `grid-prev-surface` (`scope: "terminal"`, `ignoreInputs: true`, `label: "Previous surface in stack"`): `code: "BracketLeft"`, `tier: "shifted"`, `macTier: "optcmd"` (`⌥⌘[` on mac, `⇧Ctrl+[` on Win/Linux — terminal-scoped, disjoint from `go-back` global!).
      - `grid-next-surface` (`scope: "terminal"`, `ignoreInputs: true`, `label: "Next surface in stack"`): `code: "BracketRight"`, `tier: "shifted"`, `macTier: "optcmd"` (`⌥⌘]` on mac, `⇧Ctrl+]` on Win/Linux).
      - `grid-toggle-maximize` (`scope: "terminal"`, `ignoreInputs: true`, `label: "Maximize / restore stack"`): `code: "KeyM"`, `tier: "shifted"` (`⇧⌘M` on mac — avoiding mac `cmd` minimize claim — and `⇧Ctrl+M` on Win/Linux).
      - `grid-terminate-surface` (`scope: "terminal"`, `label: "Terminate surface"`): `code: "KeyX"`, `tier: "shifted"` (`⇧⌘X` on mac, `⇧Ctrl+X` on Win/Linux — unclaimed on every tier and host, avoiding browser `⇧Ctrl+W` close-window claim!).
    - Every one of these appears automatically in `Settings → Shortcuts` under the `TERMINAL` group (no edits needed to `settings-shortcuts-panel.tsx`), supports click-to-rebind overrides in `localStorage["hexokit-keybindings"]`, and participates in `hasReclaimableMatch`, `shouldRefuseTerminalChord`, `buildWebChordTable`, and `withShortcutHints`.
- **Replace ad-hoc `Alt+*` matcher in `app/frontend/src/lib/grid-chords.ts`**:
  - Export `GRID_ACTION_TO_BINDING_ID: Record<GridChordAction, string | null>` mapping each `GridChordAction` to its canonical `keybindings.ts` `actionId` (`restore-maximize` remains plain `Escape` when `maximized === true`, since Escape is modal/state-restore and not a registry chord).
  - Update `matchGridChord(e, opts)` (preserving full backward compatibility with `grid-workspace-page.tsx`'s call signature while adding optional `bindings?: readonly EffectiveBinding[]`, `platform?: BindingPlatform`, `shell?: boolean` to `opts`):
    - Resolve effective bindings from `opts.bindings` or `resolveBindings(DEFAULT_BINDINGS, readStoredOverrides(), { platform, shell })`.
    - When `opts.guiCaptureActive` is true, match ONLY the effective `gui-capture-toggle` binding (so a user rebind of `gui-capture-toggle` works in GUI capture too!).
    - Otherwise run `findMatches(e, effectiveBindings, platform)`, respect `ignoreInputs` vs `opts.suppressPlainKey`, and return the first mapped `GridChordAction`.
    - Remove all hardcoded `Alt+*` branches (`Alt+ArrowLeft/Right/Up/Down`, `Alt+[/]`, `Alt+M`, `Alt+W`, `Shift+Alt+W`, `Alt+N`, `Alt+B`, `Shift+Alt+G`) so Grid no longer collides via ad-hoc `Alt+*` capture listeners!

### 4. Mobile Parity (`app/frontend/src/components/grid/grid-mobile-stack-bar.tsx`)

- **Align with `main`'s mobile bottom bar & compose toolbar**:
  - Preserve the existing `GridMobileStackBarProps` contract (`stacks`, `focusedStackId`, `surfaces`, `onSelectStack`, `onAddSurface`, `onCloseActiveSurface`) with zero breaking changes for `grid-workspace-page.tsx`.
  - Match `main`'s `BottomBar` structural frame (`border-t-[3px] border-border bg-bg-chrome px-1.5 pt-1.5 pb-[var(--bottom-bar-pad,0.375rem)] min-h-[48px]`) and touch-target vocabulary (`controlClass({ variant: "chip" })`, `min-h-[33px] min-w-[35px] coarse:min-h-[36px] coarse:min-w-[36px]`, `gap-1.5 coarse:gap-1`, `preventFocusSteal` on terminal key controls).
  - When a live Grid terminal surface is active in the focused stack:
    - Provide quick single-row mobile controls aligned with `main`: stack selector (compact pill or cycle/menu when multiple stacks exist so the bar never overflows 375px), `Tab` + `Ctrl` latch + `Fn▴` popup (`⌥` Alt latch + arrow keypad + `Esc` + F1–F12 + extended keys sending directly through `grid-active-terminal.ts` to the active `GridStreamHandle`, with armed-modifier keydown bridging that detaches when compose is focused), `a▏` compose toggle chip (`aria-pressed={composeStripEnabled}`, `toggleComposeStrip()`, blinking `rk-compose-caret` when on), and `+` / `×` surface controls (folded into compact touch-sized chips or menu if needed so total row width strictly fits `<= 375px` with zero horizontal page overflow).
  - **Compose-focus hide on coarse pointers**: subscribe to `isComposeStripFocused` (`lib/compose-strip-events.ts`) via `useSyncExternalStore` so when the mobile compose textarea owns focus on a coarse pointer, the terminal key toolbar yields cleanly (matching `BottomBar`'s compose-focus hide contract and preventing armed modifiers from intercepting compose typing).

## Affected Memory

- `hexokit/ui/grid-terminal`: (modify) Document `GridTerminalSurface` parity wiring — docked `ComposeStrip` via `GridStreamHandle` proxy + `terminalAdapter`, `FindBar` / `TERMINAL_FIND_OPEN_EVENT`, `TtyOverflowMenu` + `TtyUsagePopover` agent-sidecar projection, and `TERMINAL_LINK_EVENT` single-open internal/external routing.
- `hexokit/ui/lenses-and-layout`: (modify) Document `GridWebviewSurface` dual-engine (`WebFrameNative` via `runkitShell.web` + `WebFrameIframe` fallback), URL-bar diet, SVG register glyphs, `WebOverflowMenu`, `FindBar`, and empty-URL onboarding prompt.
- `hexokit/ui/keyboard-and-palette`: (modify) Document the registered Grid stack/surface bindings in `DEFAULT_BINDINGS` (`grid-focus-prev-stack`, `grid-focus-next-stack`, `grid-prev-surface`, `grid-next-surface`, `grid-toggle-maximize`, `grid-terminate-surface`), shared canonical action reuse, and registry-backed `matchGridChord` retiring ad-hoc `Alt+*` Grid listeners.
- `hexokit/ui/compose-and-bottom-bar`: (modify) Document `ComposeStrip`'s additive `terminalAdapter` seam for Grid terminals and `GridMobileStackBar`'s alignment with `BottomBar` touch-target / 375px single-row / compose-focus-hide contracts.

## Impact

- **Owned files (primary implementation)**:
  - `app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`
  - `app/frontend/src/components/grid/surfaces/grid-active-terminal.ts` *(new helper inside owned `surfaces/`)*
  - `app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx`
  - `app/frontend/src/components/grid/surfaces/grid-surface-view.tsx` *(optional prop passthrough if needed)*
  - `app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx`
  - `app/frontend/src/components/grid/grid-mobile-stack-bar.tsx`
  - `app/frontend/src/components/grid/grid-mobile-stack-bar.test.tsx` *(new colocated unit test)*
  - `app/frontend/src/lib/grid-chords.ts`
  - `app/frontend/src/lib/grid-chords.test.ts` *(new colocated unit test)*
  - `app/frontend/src/lib/keybindings.ts`
  - `app/frontend/src/lib/keybindings.test.ts`
- **Minimal additive touchpoints outside the owned globs (merge-safe)**:
  - `app/frontend/src/components/compose-strip.tsx` (+ `compose-strip.test.tsx`): additive optional `terminalAdapter` prop so `GridTerminalSurface` converges directly on `<ComposeStrip>` without duplicating compose UI.
  - `app/frontend/src/components/grid/grid-workspace-page.tsx` (line 57 only): replace default `webview: { url: "https://example.com" }` with `webview: { url: "" }` so new webview surfaces land on the clean empty/address prompt.
- **E2E & PR Evidence (`just demo`)**:
  - `app/frontend/tests/e2e/grid-surface-polish.spec.ts` (or extending `grid-workspace.spec.ts` with JSDoc intent comments per Constitution § Test Intent Comments) verifying compose send, terminal link hover/click single-open, `Settings → Shortcuts` Grid entries + user override, webview engine selection & empty prompt, and 375px mobile layout with `scrollWidth <= clientWidth`.
  - `app/frontend/tests/demo/grid-surface-polish.demo.ts` (web desktop 1280×800 + mobile 375×812 Before/After recordings via `just demo grid-surface-polish --before grid`).
  - `app/desktop/tests/demo/grid-surface-polish.demo.ts` (Electron Desktop Shell Before/After recording exercising `runkitShell.web` native Chromium guest inside `GridWebviewSurface`, required by Constitution § PR Evidence whenever `runkitShell.web` / native web-tile engine paths are touched).

## Open Questions

- Should `grid-workspace-page.tsx:57` (`webview: { url: "https://example.com" }`) be changed to `url: ""` in this PR (1-line touch outside the disjoint File Ownership list), or left to a sibling PR while `GridWebviewSurface` handles empty URLs cleanly? *(Tracked as Tentative assumption #7 below.)*

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Converge Grid terminal/webview/mobile chrome on `main`'s existing shared primitives (`ComposeStrip`, `TerminalLinkCard`, `FindBar`, `TtyOverflowMenu`, `TtyUsagePopover`, `WebFrameNative`, `WebOverflowMenu`, `top-bar-icons.tsx`, `lib/keybindings.ts`, `controlClass`) | Explicitly decided by upstream SHL-111 (GP2: "Converge on main chrome primitives") and SHL-114 scope | S:95 R:95 A:95 D:95 |
| 2 | Certain | Target PR base branch `grid` and include `(SHL-114)` / `Closes SHL-114` | Explicitly mandated by Plan policy and issue handoff rules | S:95 R:95 A:95 D:95 |
| 3 | Confident | Register Grid stack/surface actions as `terminal`-scoped entries in `DEFAULT_BINDINGS` (`lib/keybindings.ts`), reuse existing canonical bindings for shared tab/sidebar/GUI/shortcuts actions, and back `matchGridChord` in `lib/grid-chords.ts` by `resolveBindings` + `findMatches` | Satisfies `Settings → Shortcuts` visibility and user-override respect while remaining 100% backward-compatible with `grid-workspace-page.tsx`'s `matchGridChord` call site and conflict-free across all 4 host matrices | S:75 R:80 A:85 D:75 |
| 4 | Confident | Wire `ComposeStrip` into `GridTerminalSurface` via a minimal additive `terminalAdapter` prop on `compose-strip.tsx` backed by a `GridTerminalMux.subscribe` stream-capture proxy inside `grid-terminal-surface.tsx` | Gives full `ComposeStrip` parity (card/compact morph, 3-chord Enter classifier, readline keys, drafts, history) with zero JSX duplication and zero edits to `grid-terminal.tsx` or `grid-mux.ts` | S:75 R:80 A:80 D:75 |
| 5 | Confident | Mount `<TtyUsagePopover>` (projecting `ReconciledTerminal.agent` sidecar to a lightweight `WindowInfo`) and `<TtyOverflowMenu>` inside `GridTerminalSurface`, and wire `TERMINAL_FIND_OPEN_EVENT` + `TERMINAL_LINK_EVENT` single-open handling in `GridTerminalSurface` | Keeps all terminal surface parity inside the owned `surfaces/` directory while reusing `main`'s exact telemetry, overflow menu, FindBar, and link-card primitives | S:75 R:85 A:80 D:75 |
| 6 | Certain | Select `WebFrameNative` vs `WebFrameIframe` in `GridWebviewSurface` via `selectWebEngineKind(canShellWeb(), nativeEnabled)`, apply `main`'s 33px `bg-bg-card` URL-bar diet with SVG register glyphs + `WebOverflowMenu` + `FindBar` + `placement="top"` tips, and render an empty-URL onboarding panel before checking `reconciled.state === "unreachable"` | Mirrors `IframeWindow` (`lenses-and-layout.md`) engine/overlay/tooltip contracts verbatim and cleanly overrides `reconcileNonTerminal`'s `"empty webview url"` unreachable state without backend edits | S:80 R:85 A:85 D:80 |
| 7 | Tentative | Change `defaultSurfaceSpec("webview")` in `grid-workspace-page.tsx:57` from `url: "https://example.com"` to `url: ""` in addition to `GridWebviewSurface`'s empty-URL onboarding prompt | Brief explicitly requires replacing the hardcoded `https://example.com` placeholder, which originates on `grid-workspace-page.tsx:57`, though that file sits outside the disjoint File Ownership list (1-line low-risk edit; easily adjusted if a parallel PR touches the same line) | S:45 R:65 A:45 D:35 |
| 8 | Confident | Enhance `GridMobileStackBar` in place (backward-compatible props) with `BottomBar`-aligned frame, compose toggle chip (`a▏`), terminal key controls (`Tab`/`Ctrl`/`Fn▴` via `grid-active-terminal.ts`), compose-focus hide on coarse pointers, and strict 375px single-row touch-target budget | Aligns directly with `compose-and-bottom-bar.md` and `context.md` mobile responsive rules without breaking `grid-workspace-page.tsx`'s existing `<GridMobileStackBar>` call site | S:75 R:85 A:80 D:75 |
| 9 | Certain | Include Vitest unit tests, Playwright E2E tests (with JSDoc intent comments), and `just demo --before grid` recordings for web desktop, web mobile, and Electron desktop shell (`app/desktop/tests/demo/`) | Mandated by SHL-114 Acceptance and Constitution § Test Intent Comments & § PR Evidence (shell recording required whenever `runkitShell.web` native web-tile engine path is touched) | S:95 R:90 A:95 D:90 |

9 assumptions (4 certain, 4 confident, 1 tentative, 0 unresolved).
