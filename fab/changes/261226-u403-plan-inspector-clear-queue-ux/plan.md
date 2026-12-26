# Plan: Simplify Plan Issue Inspector & Clear Queue Actions, Decide-vs-Discuss UX, and HITL Visibility

**Change**: 261226-u403-plan-inspector-clear-queue-ux
**Intake**: `intake.md`

## Requirements

### Plan Machine Backend: HITL Output Visibility

#### R1: `stuck_agent` Live Pane Tail on `GET /api/plans/{id}`
`GET /api/plans/{id}` (`app/backend/api/plans_view.go`) SHALL extend `planTabView` with optional `idle_duration` (`string`, `json:"idle_duration,omitempty"`, populated from `tab.window.AgentIdleDuration` when `tab.window != nil`) and `pane_tail` (`string`, `json:"pane_tail,omitempty"`). For live tabs belonging to issues whose `ClearQueue` card has `Type == planmachine.BlockerStuckAgent`, the handler MUST capture the active pane's trailing `stuckPaneTailLines` (16) plain-text lines via `tmux.CapturePanePlainCtx` (injectable via `planDeps.capturePane` for unit testing) with a bounded `stuckPaneCaptureTimeout` (2s) context timeout, trim trailing blank lines with `tailLines` (from `app/backend/api/preview.go`), and attach the result to `view.Tabs[i].PaneTail`. Non-`stuck_agent` tabs MUST NOT incur pane captures. Capture errors or empty captures MUST degrade gracefully without failing `GET /api/plans/{id}`.

- **GIVEN** a plan containing a `stuck_agent` blocker issue with a live tmux tab whose active pane prints a test failure followed by trailing blank rows
- **WHEN** a client requests `GET /api/plans/{id}`
- **THEN** that issue's `tabs[0].pane_tail` contains the trimmed last ≤ 16 lines of plain pane output and `tabs[0].idle_duration` carries the window's idle duration when present
- **AND** non-`stuck_agent` issues with live tabs do not invoke `capturePane` and omit `pane_tail`

- **GIVEN** a `stuck_agent` issue whose pane capture times out or fails
- **WHEN** a client requests `GET /api/plans/{id}`
- **THEN** the response is still `200 OK` with `pane_tail` omitted

#### R2: Contained Plan Artifact Route `GET /api/plans/{id}/artifacts/*`
The backend (`app/backend/api/plans_artifacts.go`, registered in `app/backend/api/router.go`) SHALL expose `GET /api/plans/{id}/artifacts/*` to serve repo-relative HTML and doc artifacts referenced by upstream `## Result` comments. It MUST validate `{id}` via `planIDParam` (`400` on invalid slug) and optional `?repo=<name>` (`400` on path separators, `..`, or control characters). It MUST load the plan via `s.loadPlan` and resolve the repository root through `planmachine.ResolveRepoRoot` (honoring `?repo=`, `project.policy.default_repo` via `hop`, and bound workspace `@rk_srv_operator_root`, returning `404` when unresolved so unbound plans with a `hop`-registered repo still succeed). File resolution and HTTP serving MUST delegate to `servePresentFile` (`app/backend/api/present.go`), enforcing symlink-resolved containment (Constitution I) and serving `.md`/`.markdown`/`.excalidraw` through HexoKit's read-only viewer shell while serving `.html` directly with relative-asset support.

- **GIVEN** a plan (bound or unbound) whose resolved repo root contains `docs/wiki/host-operator-studies.html` and `docs/notes.md`
- **WHEN** a client requests `GET /api/plans/{id}/artifacts/docs/wiki/host-operator-studies.html` or `GET /api/plans/{id}/artifacts/docs/notes.md`
- **THEN** `.html` returns `200 OK` with `text/html` content and `.md` returns `200 OK` with the read-only viewer shell (`X-Present-Format: markdown`)

- **GIVEN** a request attempting path traversal (`../secret`, encoded `%2e%2e`, or a symlink pointing outside the repo root)
- **WHEN** a client requests `GET /api/plans/{id}/artifacts/...`
- **THEN** the handler returns `404 Not Found` without reading outside the resolved repo root

### Plan UI: Decide-vs-Discuss UX & HITL Visibility

#### R3: Non-Auto-Sending `Discuss with Operator` Seam & Unbound-Plan Handling
`QuakeTerminalRequest` (`app/frontend/src/lib/quake-terminal.ts`, `app/frontend/src/components/quake-terminal.tsx`) SHALL support an optional `draft?: string` field that opens the Operator drawer, focuses the docked compose input, and pre-fills its text via `setComposeText` **without auto-sending** on both desktop and mobile. `IssueInspector` SHALL accept an optional `onDiscussWithOperator?: (issue: PlanIssue, prompt: string) => void` callback (seam for the sibling `/plan/$id` Host Operator tab) and default to `requestQuakeTerminal({ action: "open", server: targetServer ?? undefined, draft })`. `ClearQueueDrawer` SHALL close the queue before opening the Operator drawer so overlays never collide. When a plan has no bound workspace (`detail.workspaces.length === 0`) and the issue has no live tab, both `IssueInspector` and `ClearQueueDrawer` MUST disable `Chart in Tab`, display an explicit friendly inline note (`Bind a workspace to chart in tab — Discuss with Operator works now.`), and keep `Discuss with Operator` enabled.

- **GIVEN** an unbound plan (`workspaces: []`) on `/plan/$id` or in Clear Queue
- **WHEN** the reviewer inspects a `decision` or `gate` issue
- **THEN** `Chart in Tab` is disabled with an inline friendly message naming workspace binding, while `Discuss with Operator` remains enabled and opens the Operator drawer with a pre-filled unsent draft referencing the issue and plan

#### R4: Shared Upstream Artifact Extractor & Focus-Trapped Preview Modal
A pure helper `extractPlanArtifacts` (`app/frontend/src/lib/plan-artifacts.ts`) SHALL extract deduplicated previewable artifacts from direct upstream `## Result` bodies (and `gate`/`decision` issue description/question), supporting: (1) same-origin `/present/...`, `/files/...`, `/proxy/...` paths, (2) self-origin `http(s)://` URLs rewritten to root-relative paths and external `https://` `.html`/`.htm`/`.pdf` URLs, and (3) path-qualified repo-relative `.html`/`.htm`/`.md`/`.markdown`/`.pdf` doc paths mapped to `/api/plans/{slug}/artifacts/{relPath}[?repo=...]`, while rejecting `..` traversal segments. A shared `<ArtifactPreviewModal>` (`app/frontend/src/components/plan/artifact-preview-modal.tsx`) SHALL render a focus-trapped dialog (`role="dialog"`, `aria-modal="true"`, `useFocusTrap`, `useOccludes("modal", true)`, `z-50`) displaying the artifact path/source issue, an `Open in new tab ↗` link, a Close button, and an `<iframe>` (`sandbox="allow-scripts allow-same-origin allow-forms allow-popups"` for same-origin URLs; `allow-scripts allow-popups` without `allow-same-origin` for external URLs), responsive from desktop down to 375px mobile.

- **GIVEN** a `gate` or `decision` issue whose upstream `## Result` references `docs/wiki/host-operator-studies.html` or `/files/study.html` or `/present/ws/abcdef12/study.html`
- **WHEN** the reviewer opens the issue in `IssueInspector` or `ClearQueueDrawer` and clicks `↗ Preview Artifact`
- **THEN** `<ArtifactPreviewModal>` opens at `z-50`, acquires `modal` overlay presence, renders the resolved artifact URL in the `<iframe>`, and pressing `Escape` closes only the preview modal without dismissing the underlying Clear Queue drawer

#### R5: Shared `stuck_agent` Live Pane Tail Widget
A shared `<StuckPaneTail>` component (`app/frontend/src/components/plan/stuck-pane-tail.tsx`) SHALL render on `stuck_agent` cards in both `IssueInspector` and `ClearQueueDrawer` (`CardView`) whenever a live tab carries a non-empty `pane_tail`. It MUST show a compact header (`LIVE PANE TAIL (<server>/<window_id>[ · idle <idle_duration>])`), an `aria-expanded` Collapse/Expand toggle (expanded by default), a clickable `↗ Focus <server>/<window_id>` button, and a scrollable monospace `<pre>` snippet (`max-h-40 overflow-y-auto`).

- **GIVEN** a `stuck_agent` blocker with a live tab whose `pane_tail` contains `"Body Timeout Error"` and `idle_duration: "9m"`
- **WHEN** the issue is viewed in `IssueInspector` or `ClearQueueDrawer`
- **THEN** the pane tail snippet is immediately visible alongside the clickable focus-tab button and can be collapsed and re-expanded via its toggle

#### R6: Simplified Two-Path `IssueInspector` & `⋯ More actions` Overflow
`IssueInspector` (`app/frontend/src/components/plan/issue-inspector.tsx`) SHALL present a two-path hierarchy separating **Decide now** from **Discuss first**:
- On `HITL_ACTIONABLE` non-terminal `decision` and `gate` issues, the inline **Decide now** composer MUST open by default with zero duplicate `✓ Answer` / `✓ Approve` trigger button; on non-`HITL_ACTIONABLE` answerable `decision`/`gate` issues (`BLOCKED`/`BACKLOG`), a single trigger button opens the composer and MUST hide while the composer is open.
- **Decide now** MUST include an explicit `Custom answer` chip alongside preset options (allowing direct textarea entry without selecting a preset chip), and unambiguous finalization labels: `✓ Finalize Decision → Done` (decision), `✓ Approve Gate → Done` and `✕ Reject → Canceled` (gate).
- **Discuss first** (`DISCUSS FIRST · DOES NOT CLOSE ISSUE`) MUST house `Discuss with Operator` and `Chart in Tab` / `↗ Focus <window_id>` with R3's unbound-plan state.
- Secondary and destructive controls (`▶ Move → Ready` / `⏸ Ready → Backlog`, `◆ Open Clear Queue`, `↗ Open in Linear`, and 2-step `✕ Cancel issue…`) MUST live in a quiet footer + `⋯ More actions` popover registering `useOccludes("transient", moreOpen)` and dismissing on Escape, outside pointer press, or selection.

- **GIVEN** a `HITL_ACTIONABLE` `decision` issue selected in `IssueInspector`
- **WHEN** the inspector renders
- **THEN** the Decide-now composer is open with preset chips plus `Custom answer`, no redundant `✓ Answer` button is rendered, `✓ Finalize Decision → Done` submits directly from custom textarea input, and `Ready ↔ Backlog` / `Cancel` live inside `⋯ More actions`

#### R7: Aligned `ClearQueueDrawer` & `CardView`
`ClearQueueDrawer` (`app/frontend/src/components/plan-clear-queue/drawer.tsx`) and `CardView` (`app/frontend/src/components/plan-clear-queue/card-view.tsx`) SHALL align with R3–R6:
- Clear visual separation between **Decide now** (`✓ Finalize & Next` on decisions, `✓ Approve Gate → Done` + `✕ Reject → Canceled` on gates, `↺ Retry → Ready` on escalated AI cards) and **Discuss first** (`DISCUSS FIRST · DOES NOT CLOSE ISSUE` with `Discuss with Operator` and unbound-aware `Chart in Tab`), plus quiet secondary actions (`Skip`, `Cancel issue…`).
- `CardView` SHALL render `<StuckPaneTail>` for `stuck_agent` cards with live `pane_tail` and `↗ Preview Artifact` + `<ArtifactPreviewModal>` for `gate`/`decision` cards with upstream artifacts.
- All existing Clear Queue keyboard shortcuts (`1`–`9`, `Cmd/Ctrl+Enter`, `S`, `C`, `Esc`), `ARM_MS` (400 ms) double-tap arming, and sweep persistence MUST remain intact (and `Esc` / digits / letters MUST yield to `<ArtifactPreviewModal>` while it is open).

- **GIVEN** an open Clear Queue drawer showing a `gate` card with an upstream HTML artifact and a `decision` card
- **WHEN** the reviewer previews the artifact, closes it with `Escape`, and sweeps the queue
- **THEN** `Escape` closes only the preview modal, `✓ Approve Gate → Done` and `✓ Finalize & Next` advance the sweep cleanly, and `Discuss with Operator` closes the drawer and opens the Operator compose draft

#### R8: Command Palette Parity & Mobile 375px Parity
Per Constitution V, `buildPlanActions` and `buildPlanPageActions` (`app/frontend/src/lib/palette/plan.ts`, wired in `app/frontend/src/components/plan/plan-page.tsx` and `app/frontend/src/app.tsx`) SHALL register `Plan: Discuss with Operator` (when an issue/card is active) and `Plan: Preview artifact` (when the active issue/card has at least one extracted artifact). All new Inspector, Clear Queue, `⋯ More actions`, pane-tail, and Artifact Preview controls SHALL satisfy `coarse:min-h-[36px]` touch targets with zero horizontal overflow on 375×812 mobile (`mobile-plan-view.tsx` and mobile drawer/modal sheets).

- **GIVEN** `/plan/$id` or an open Clear Queue drawer with a `gate` issue referencing an artifact
- **WHEN** the user opens `Cmd+K`
- **THEN** both `Plan: Discuss with Operator` and `Plan: Preview artifact` appear and invoke their respective actions

#### R9: Tests & PR Evidence Demo Spec
Backend Go unit tests (`plans_test.go`, `plans_artifacts_test.go`), frontend Vitest unit tests (`plan-artifacts.test.ts`, `plan-page.test.tsx`, `drawer.test.tsx`, `quake-terminal.test.ts`/`.tsx`, palette tests), Playwright E2E tests (`plan-dag.spec.ts`, `plan-clear-queue.spec.ts` with Constitution Test Intent Comments), and a `just demo` web spec (`app/frontend/tests/demo/plan-inspector-clear-queue.demo.ts` covering desktop 1280×800 and mobile 375×812) SHALL verify R1–R8 and pass on the isolated rig.

- **GIVEN** the completed implementation on the isolated worktree test rig
- **WHEN** `just lint`, `just test-backend`, `just test-frontend`, targeted `just test-e2e`, and `just demo plan-inspector-clear-queue` run
- **THEN** every test and demo check passes without errors or horizontal overflow

### Design Decisions

#### Reuse `servePresentFile` for Plan Artifact Serving
**Decision**: Serve repo-relative plan artifacts from `GET /api/plans/{id}/artifacts/*` by resolving the repo root via `planmachine.ResolveRepoRoot` and delegating file serving directly to `servePresentFile` (`app/backend/api/present.go`).
**Why**: `servePresentFile` already implements Constitution I symlink-resolved containment, directory index handling without listings, relative-asset URL paths, and automatic read-only Markdown/Excalidraw viewer-shell wrapping — zero duplicated security or MIME logic.
**Rejected**: Adding a separate static file server or reading files directly with `filepath.Clean` prefix checks (duplicates containment logic and misses intra-tree symlink handling and Markdown viewer support).
*Introduced by*: 261226-u403-plan-inspector-clear-queue-ux

#### Shared Modal Artifact Viewer Over Terminal-Only Web Tiles
**Decision**: Open `↗ Preview Artifact` in a focus-trapped `<ArtifactPreviewModal>` (`useOccludes("modal", true)`, `z-50`) embedding a same-origin `<iframe>` with an `Open in new tab ↗` link.
**Why**: `/plan/$id` and mobile 375px views have no split-surface terminal web-tile layout; a modal viewer works identically from `IssueInspector`, `ClearQueueDrawer` over any route, desktop, and mobile while keeping Clear Queue sweep state intact behind it.
**Rejected**: Navigating away to a terminal route to open a web tile (breaks `/plan/$id` context, impossible on unbound plans, and loses mobile Clear Queue flow).
*Introduced by*: 261226-u403-plan-inspector-clear-queue-ux

#### Non-Auto-Sending `draft` Field on `QuakeTerminalRequest`
**Decision**: Add an optional `draft?: string` field to `QuakeTerminalRequest` alongside the existing auto-sending `send?: string`, and expose an optional `onDiscussWithOperator` callback prop on `IssueInspector`.
**Why**: Clicking `Discuss with Operator` should open the Operator conversation pre-seeded with issue context without sending an unreviewed message immediately; the optional prop lets the upcoming `/plan/$id` Host Operator tab take over seamlessly when shipped while working immediately via the singleton Quake drawer today.
**Rejected**: Using `send` (auto-submits without user review on desktop) or blocking `Discuss with Operator` until the `/plan/$id` Operator tab lands.
*Introduced by*: 261226-u403-plan-inspector-clear-queue-ux

## Tasks

### Phase 1: Backend API & Tests

- [x] T001 Add `idle_duration` and `pane_tail` to `planTabView`, wire injectable `capturePane` (defaulting to `tmux.CapturePanePlainCtx` with 2s timeout + `tailLines` 16 lines strictly for `BlockerStuckAgent` live tabs) in `app/backend/api/plans.go` and `app/backend/api/plans_view.go`, and add Go unit tests in `app/backend/api/plans_test.go` <!-- R1 -->
- [x] T002 [P] Implement `GET /api/plans/{id}/artifacts/*` in `app/backend/api/plans_artifacts.go` reusing `planmachine.ResolveRepoRoot` and `servePresentFile`, register in `app/backend/api/router.go`, and add Go unit tests (`.html`, `.md` viewer shell, `?repo=`, unbound `hop`, symlink/`..` traversal `404`, invalid inputs `400`) in `app/backend/api/plans_artifacts_test.go` <!-- R2 -->

### Phase 2: Frontend Shared Primitives & Seams

- [x] T003 Extend `PlanTab` in `app/frontend/src/api/client.ts` with `idle_duration?: string` and `pane_tail?: string`, and add non-auto-sending `draft?: string` support to `QuakeTerminalRequest` in `app/frontend/src/lib/quake-terminal.ts` and `app/frontend/src/components/quake-terminal.tsx` with unit tests in `app/frontend/src/lib/quake-terminal.test.ts` and `app/frontend/src/components/quake-terminal.test.tsx` <!-- R1, R3 -->
- [x] T004 [P] Create pure artifact extractor `app/frontend/src/lib/plan-artifacts.ts` (handling `/present/...`, `/files/...`, `/proxy/...`, self-origin rewritten URLs, external doc URLs, and repo-relative `.html`/`.htm`/`.md`/`.markdown`/`.pdf` paths while rejecting traversal) and unit tests in `app/frontend/src/lib/plan-artifacts.test.ts` <!-- R4 -->
- [x] T005 [P] Create shared `<StuckPaneTail>` (`app/frontend/src/components/plan/stuck-pane-tail.tsx`) and focus-trapped `<ArtifactPreviewModal>` (`app/frontend/src/components/plan/artifact-preview-modal.tsx`, `useFocusTrap`, `useOccludes("modal", true)`, `z-50`, responsive desktop/375px layout) <!-- R4, R5 -->

### Phase 3: Issue Inspector, Clear Queue, Palette & Mobile Wiring

- [x] T006 Refactor `app/frontend/src/components/plan/issue-inspector.tsx` into the two-path Decide-now / Discuss-first layout: default-open Decide-now on `HITL_ACTIONABLE` `decision`/`gate` with no duplicate `✓ Answer`/`✓ Approve`, explicit `Custom answer` chip, `✓ Finalize Decision → Done` / `✓ Approve Gate → Done` / `✕ Reject → Canceled`, `DISCUSS FIRST · DOES NOT CLOSE ISSUE` (`Discuss with Operator` + unbound-aware `Chart in Tab` inline explanation), quiet footer + `⋯ More actions` popover (`useOccludes("transient", moreOpen)`), `<StuckPaneTail>`, and `↗ Preview Artifact` + `<ArtifactPreviewModal>` <!-- R3, R4, R5, R6 -->
- [x] T007 Align `app/frontend/src/components/plan-clear-queue/card-view.tsx` and `app/frontend/src/components/plan-clear-queue/drawer.tsx` with shared Decide-now (`✓ Finalize & Next`, `✓ Approve Gate → Done`, `✕ Reject → Canceled`, `↺ Retry → Ready`) vs Discuss-first (`Discuss with Operator` closing drawer first, unbound-aware `Chart in Tab` inline hint), `<StuckPaneTail>`, `↗ Preview Artifact` + `<ArtifactPreviewModal>` layering cleanly above the drawer, and preserved keyboard shortcuts & `ARM_MS` <!-- R3, R4, R5, R7 -->
- [x] T008 Wire `Plan: Discuss with Operator` and `Plan: Preview artifact` in `app/frontend/src/lib/palette/plan.ts`, `app/frontend/src/components/plan/plan-page.tsx`, `app/frontend/src/components/plan/mobile-plan-view.tsx`, and `app/frontend/src/app.tsx`, ensuring `coarse:min-h-[36px]` touch targets and zero horizontal overflow on 375px mobile <!-- R3, R8 -->

### Phase 4: Verification, E2E Tests & PR Evidence Demo Spec

- [x] T009 Expand Vitest unit tests in `app/frontend/src/components/plan/plan-page.test.tsx`, `app/frontend/src/components/plan-clear-queue/drawer.test.tsx`, and palette tests covering R3–R8, and verify `just lint`, `just test-backend`, and `just test-frontend` pass <!-- R6, R7, R8, R9 -->
- [x] T010 Update Playwright E2E specs and mock fixtures (`app/frontend/tests/e2e/plan-dag.spec.ts`, `app/frontend/tests/e2e/_plan-dag-mock.ts`, `app/frontend/tests/e2e/plan-clear-queue.spec.ts`, `app/frontend/tests/e2e/_plan-mock.ts`) with Constitution Test Intent Comments covering desktop and 375px mobile flows, and verify with `just test-e2e` <!-- R9 -->
- [x] T011 Author `app/frontend/tests/demo/plan-inspector-clear-queue.demo.ts` exercising Decide-now `Custom answer`, `⋯ More actions`, unbound hint + `Discuss with Operator`, `stuck_agent` pane tail, and Gate `Preview Artifact` on desktop and mobile, and verify cleanly with `just demo plan-inspector-clear-queue` <!-- R9 -->

## Execution Order

- T001 and T002 are independent backend tasks and can run in parallel.
- T003, T004, and T005 are independent frontend primitive tasks and must complete before T006–T008.
- T006 and T007 depend on T003–T005 and can run sequentially or together; T008 wires them into `PlanPage`, `MobilePlanView`, `app.tsx`, and palette.
- T009–T011 verify the completed backend and frontend integration.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `GET /api/plans/{id}` populates `pane_tail` (≤ 16 trimmed plain lines via bounded `CapturePanePlainCtx`) and `idle_duration` on live tabs of `stuck_agent` cards only, degrading gracefully on capture error
- [x] A-002 R2: `GET /api/plans/{id}/artifacts/*` resolves the repo root via `planmachine.ResolveRepoRoot` (bound or unbound `hop` repo) and serves contained `.html` and `.md` (viewer shell) files via `servePresentFile`
- [x] A-003 R3: `Discuss with Operator` opens the Operator compose draft without auto-sending on both bound and unbound plans (closing Clear Queue first when launched from Clear Queue), and unbound plans render an explicit inline explanation beside disabled `Chart in Tab`
- [x] A-004 R4: Upstream `## Result` references to local `.html`/`.md` paths, `/present/...`, and `/files/...` render a `↗ Preview Artifact` button on both `IssueInspector` and `ClearQueueDrawer` opening a focus-trapped `<ArtifactPreviewModal>` (`useOccludes("modal", true)`, `z-50`)
- [x] A-005 R5: `stuck_agent` cards with a live tab `pane_tail` render the collapsible/inline `<StuckPaneTail>` snippet alongside the clickable focus-tab button in both `IssueInspector` and `ClearQueueDrawer`
- [x] A-006 R6: `IssueInspector` opens Decide-now inline by default for `HITL_ACTIONABLE` `decision`/`gate` issues without any duplicate `✓ Answer` / `✓ Approve` button, provides an explicit `Custom answer` chip + `✓ Finalize Decision → Done` / `✓ Approve Gate → Done` / `✕ Reject → Canceled`, separates `DISCUSS FIRST · DOES NOT CLOSE ISSUE`, and groups secondary/destructive controls into the footer + `⋯ More actions` popover (`useOccludes("transient")`)
- [x] A-007 R7: `ClearQueueDrawer` and `CardView` share the Decide-now vs Discuss-first vocabulary and controls while preserving `1`–`9`, `Cmd/Ctrl+Enter`, `S`, `C`, `Esc`, and `ARM_MS` double-tap protection
- [x] A-008 R8: `Plan: Discuss with Operator` and `Plan: Preview artifact` are registered in the command palette when applicable, and all new controls fit 375×812 mobile with `coarse:min-h-[36px]` touch targets and zero horizontal overflow

### Behavioral Correctness

- [x] A-009 R6: Selecting a `BLOCKED` or `BACKLOG` `decision`/`gate` issue in `IssueInspector` shows a single Decide trigger that hides itself once clicked to open the composer and reappears on `Cancel`
- [x] A-010 R4: Pressing `Escape` while `<ArtifactPreviewModal>` is open over `ClearQueueDrawer` closes only the preview modal and leaves the drawer open on the same card

### Scenario Coverage

- [x] A-011 R9: Go unit tests in `plans_test.go` and `plans_artifacts_test.go` pass (`just test-backend`)
- [x] A-012 R9: Vitest unit tests (`plan-artifacts.test.ts`, `plan-page.test.tsx`, `drawer.test.tsx`, `quake-terminal.test.*`, palette tests) pass (`just test-frontend`)
- [x] A-013 R9: Playwright E2E specs (`plan-dag.spec.ts`, `plan-clear-queue.spec.ts`, with Constitution Test Intent Comments) pass on desktop and mobile (`just test-e2e`)
- [x] A-014 R9: `app/frontend/tests/demo/plan-inspector-clear-queue.demo.ts` runs cleanly via `just demo plan-inspector-clear-queue`

### Edge Cases & Error Handling

- [x] A-015 R1: A failing or timed-out `capturePane` call on a `stuck_agent` tab never fails `GET /api/plans/{id}` and cleanly omits `pane_tail`
- [x] A-016 R2: Invalid `{id}`, invalid `?repo=` (containing `/` or `..`), unresolved repo roots, missing files, and symlink/`..` escape attempts return `400` or `404` without leaking files outside the repo root
- [x] A-017 R4: `extractPlanArtifacts` ignores `..` traversal paths, non-doc code tokens, and duplicate URLs across multiple upstream results

### Code Quality

- [x] A-018 Pattern consistency: Go code uses `exec.CommandContext` with bounded timeouts via `internal/tmux` and `servePresentFile`; frontend uses TypeScript narrowing (no unsafe `as` casts) and `rk-*` / `controlClass` primitives
- [x] A-019 No unnecessary duplication: Artifact extraction, `<StuckPaneTail>`, `<ArtifactPreviewModal>`, `tailLines`, `ResolveRepoRoot`, and `servePresentFile` are shared rather than duplicated
- [x] A-020 Overlay presence & lint: Click-opened `⋯ More actions` popover registers `useOccludes("transient", moreOpen)`, `<ArtifactPreviewModal>` registers `useOccludes("modal", true)`, and `just lint` passes with zero warnings/errors

### Security

- [x] A-021 R2: `GET /api/plans/{id}/artifacts/*` enforces symlink-resolved containment via `servePresentFile` (`resolvePresentFile`) and validates all user-supplied path/query inputs before touching the filesystem or tmux
- [x] A-022 R4: `<ArtifactPreviewModal>` applies `sandbox` to its `<iframe>` (dropping `allow-same-origin` for cross-origin URLs) and uses `safeHttpUrl` / relative-path allowlisting so `javascript:` or `data:` URIs can never be framed

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Deferred Findings

- should-fix — `app/frontend/vite.config.ts:44-47` — Vite's `/api` dev proxy does not forward `X-Rk-Dev-Proxy: 1` (unlike `/present` at lines 88–91); when `app/frontend/dist/viewer.html` exists on disk after `just build`, previewing a `.md` artifact via `GET /api/plans/{id}/artifacts/*.md` under `just dev` serves the built viewer shell referencing hashed `/assets/*` chunks that Vite answers with its SPA fallback (blank frame). Forward `X-Rk-Dev-Proxy: 1` on `/api` (or a dedicated `/api/plans` proxy entry).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default `stuckPaneTailLines = 16` and `stuckPaneCaptureTimeout = 2 * time.Second` in `plans_view.go` | Keeps `GET /api/plans/{id}` well within the 5s tmux route budget (Constitution & `code-review.md`) while showing enough lines to surface error messages and test failures | S:80 R:90 A:90 D:85 |
| 2 | Confident | Allow `?repo=<name>` query parameter on `GET /api/plans/{id}/artifacts/*` validated against path separators and `..`, falling back to `project.policy.default_repo` and `@rk_srv_operator_root` | Enables multi-repo plans where an upstream issue lives in a repo different from `default_repo`, without trusting arbitrary filesystem paths | S:75 R:85 A:85 D:75 |
| 3 | Certain | Guard `ClearQueueDrawer` keyboard handler (`useDrawerKeys`) so `Escape` and shortcuts yield while `<ArtifactPreviewModal>` is mounted (`z-50` modal above drawer) | Prevents `Escape` from closing Clear Queue when dismissing the artifact preview modal, matching `MODAL_LAYER_SELECTOR` stacking already used for the Command Palette | S:85 R:90 A:90 D:85 |

3 assumptions (2 certain, 1 confident, 0 tentative).
