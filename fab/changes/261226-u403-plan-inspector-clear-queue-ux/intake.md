# Intake: Simplify Plan Issue Inspector & Clear Queue Actions, Decide-vs-Discuss UX, and HITL Visibility

**Change**: 261226-u403-plan-inspector-clear-queue-ux
**Created**: 2026-12-26

## Origin

> Plan: Host-Level Unified Operator (`7ecdbd410aff`) — Authority: `build`, Merge mode: `merge-auto`
>
> Issue Brief: **SHL-27** — Build: Simplify `/plan/$id` Issue Inspector actions & decide-vs-discuss UX (`https://linear.app/shllai/issue/SHL-27/build-simplify-plandollarid-issue-inspector-actions-and-decide-vs`)
>
> Simplify and align the action buttons, decide-vs-discuss UX, and HITL output visibility across **both** the `/plan/$id` **Issue Inspector** (`issue-inspector.tsx`) and the **Clear Queue** drawer (`plan-clear-queue/drawer.tsx`, `card-view.tsx`) per the approved P1/G1 design study:
>
> - **Shared vocabulary across Issue Inspector & Clear Queue**: unambiguous hierarchy separating **Decide now** (finalizes the decision -> `Done`, with an explicit `Custom answer` choice matching Clear Queue so users know they don't have to pick a preset chip) from **Discuss first** (`Discuss with Operator` / `Chart in Tab`, clearly explaining that it opens an AI conversation rather than finalizing).
> - **Issue Inspector cleanup**: hide/collapse the redundant `✓ Answer` action button while the inline answer composer is already open; label finalization unambiguously (e.g. `Finalize Decision → Done`); group secondary/destructive controls (`Ready <-> Backlog`, `Cancel`, `Linear ↗`, `Clear Queue`) into a clean secondary row or overflow menu.
> - **Unbound-plan handling**: surface an explicit, friendly state when `Chart in Tab` requires a bound workspace (while allowing `Discuss with Operator` via the `/plan/$id` Host Operator tab even when unbound).
> - **HITL output visibility — `stuck_agent` pane tail**: when a `stuck_agent` blocker card or Issue Inspector shows an escalated worker with a live tab, include a compact collapsible/inline last-N-lines pane capture snippet (e.g. surfacing `Body Timeout Error` or test failure directly in the card alongside the clickable tab link) so humans see *why* the worker stopped without hunting down the tab first.
> - **HITL output visibility — Gate / upstream Artifact Preview**: when a `gate` or `decision` card's upstream `## Result` references a local HTML/doc artifact path or presented URL (e.g. `docs/wiki/*.html` or `/files/...`), render a first-class **"Preview Artifact"** button right on the Issue Inspector & Clear Queue card (opening it in an inline/modal viewer or same-origin web tile) so reviewers can inspect prototypes directly from the HITL card.
> - Unit + Playwright e2e tests + `just demo` desktop & mobile recordings.
>
> Direct Upstream Result (**SHL-21** — Gate: Approve Host Operator UI & PLANS Sidebar design study):
> - Approved **Option A — Unified Progressive Disclosure (Full Study Layout)** from SHL-20 (`docs/wiki/host-operator-studies.html`, commit `e11ff3889`): simplified two-path Issue Inspector & Clear Queue (Decide now with Custom answer & no duplicate `✓ Answer`, Discuss first, secondary/destructive controls in `⋯ More`, Gate Preview Artifact, `stuck_agent` pane tail); desktop + 375px dark/light parity.
>
> Completion & Handoff Rule: 1 scoped PR referencing `SHL-27` (`(SHL-27)` in PR title, `Closes SHL-27` in PR body); before finishing, record a concise (<10 lines) `## Result` handoff via `xk plan result SHL-27 "..."`.

Initiated as a one-shot `/fab-new` invocation from the SHL-27 issue brief and SHL-21 approved Option A design study (`git show e11ff3889:docs/wiki/host-operator-studies.html` § 2 & § 4).

## Why

Today, clearing human blockers across `/plan/$id` (`IssueInspector`) and the `ClearQueueDrawer` has five concrete UX and visibility gaps that slow down human-in-the-loop (HITL) decisions:

1. **Duplicate and crowded action chrome in `IssueInspector`**: Opening the inline answer form leaves the `✓ Answer` / `✓ Approve` button visibly duplicated right below it in a flat wrapping button list alongside `✕ Reject`, `◆ Clear Queue`, `↺ Retry`, `◆ Chart in Tab`, `⏸ Ready → Backlog`, `✕ Cancel`, and `Linear ↗` — cramped inside the 342px desktop inspector column and error-prone next to destructive `Cancel`.
2. **Vocabulary drift between Issue Inspector and Clear Queue**: Clear Queue already offers an explicit `Custom answer` radio pill, whereas `IssueInspector` forces users to discover that clicking a selected chip deselects it (and labels its submit button `Save Answer → Done` vs Clear Queue's `Save & Next` / `Approve`). Neither surface clearly separates **Decide now** (closes the issue to `Done` / `Canceled`) from **Discuss first** (opens an AI conversation without closing the issue).
3. **Silent dead-end on unbound plans**: When a plan has no bound workspace (`detail.workspaces.length === 0`), `Chart in Tab` silently disables with only a hover `title` tooltip in `IssueInspector` (and no-ops in Clear Queue), giving no inline guidance that workspace binding is required for charting while **Discuss with Operator** works right away.
4. **Blind `stuck_agent` escalations**: When an AI worker stops on a `Body Timeout Error` or failing test and escalates as `stuck_agent`, the card shows only the generic reason and a link to jump away to the live tab — forcing the reviewer to leave `/plan/$id` or the Clear Queue sweep just to read the last ~15 lines of output.
5. **No prototype/artifact preview from Gate & Decision cards**: Upstream `prototype` / `research` issues record HTML design studies and Markdown docs (e.g., `docs/wiki/host-operator-studies.html` or `/present/...` or `/files/...`) in their `## Result`. Reviewers must manually copy paths or hunt down tabs instead of clicking a first-class **Preview Artifact** button directly on the HITL card.

Aligning both surfaces to the SHL-21 approved Option A two-path layout and surfacing pane tails + artifact previews directly on HITL cards makes single-pass decision clearing fast, safe, and self-contained on both desktop and 375px mobile.

## What Changes

### 1. Shared Decide-Now vs Discuss-First Hierarchy (`issue-inspector.tsx`, `plan-clear-queue/card-view.tsx`, `plan-clear-queue/drawer.tsx`)

Establish one consistent visual and copy vocabulary across both surfaces:

- **Decide now** (mutates Linear issue to terminal `Done` or `Canceled`):
  - **Decision issues**:
    - Section heading: `DECIDE NOW · FINALIZE INLINE` (Inspector) / `Decide now` (Clear Queue).
    - Preset option chips (marking `recommended` with `★` / `(recommended)`) **plus** an explicit `Custom answer` option on **both** surfaces (`card-view.tsx` already has `Custom answer`; add an explicit `Custom answer` radio/chip to `issue-inspector.tsx`, selected when `selectedOptLabel === null`). Users can type directly into the textarea without picking a preset chip (`placeholder`: `"Custom answer or rationale (no chip required)…"`).
    - Primary finalize button label: `✓ Finalize Decision → Done` in `IssueInspector`; `✓ Finalize & Next` (with tooltip/subtitle clarifying `→ Done`) in `ClearQueueDrawer`.
  - **Gate issues**:
    - Section heading: `REVIEW & DECIDE` (or `REVIEW ARTIFACT & DECIDE` when an artifact preview is available).
    - Explicit binary controls: `✓ Approve Gate → Done` (green) and `✕ Reject → Canceled` (red, opening the mandatory denial-reason prompt with fail-closed notice).
    - Preset options (when present beyond the synthetic `Approve` fallback) plus `Custom answer` / optional approval note textarea.
  - **Stuck / Drift / AI escalated issues**:
    - Dedicated escalated card section surfacing live pane tail (see § 4), `↗ Focus <server>/<window_id>` (when a live tab exists), and `↺ Retry → Ready` (when `isEscalated` / `allows("retry")`).
- **Discuss first** (never closes the issue):
  - Section heading / helper cue: `DISCUSS FIRST · DOES NOT CLOSE ISSUE` on both `IssueInspector` and `ClearQueueDrawer`.
  - Two primary discussion paths:
    1. `Discuss with Operator` — always enabled (bound or unbound; see § 3).
    2. `◆ Chart in Tab` (or `↗ Focus <window_id>` when a live tab already exists on the issue) — opens/focuses an interactive workspace charting tab.

### 2. Issue Inspector Cleanup & `⋯ More actions` Overflow (`app/frontend/src/components/plan/issue-inspector.tsx`)

- **No duplicate `✓ Answer` / `✓ Approve` button**:
  - For `HITL_ACTIONABLE` non-terminal `decision` and `gate` issues (`canAnswer && bucket === "HITL_ACTIONABLE"`), open the inline **Decide now** composer by default so the reviewer can finalize immediately without an extra click and with zero duplicate `✓ Answer` button.
  - For non-`HITL_ACTIONABLE` answerable `decision`/`gate` issues (e.g., `BLOCKED` or `BACKLOG`), keep a single `✓ Decide now` / `✓ Approve Gate` trigger button that **hides itself while the inline composer is open** (and reappears if collapsed via `Cancel`).
- **Clean secondary & destructive grouping (`⋯ More actions`)**:
  - Move secondary and destructive controls out of the primary action area into a quiet footer bar (`Linear ↗` · `Clear Queue` quick links when applicable + `⋯ More actions` popover button):
    - `▶ Move → Ready` / `⏸ Ready → Backlog` (state toggle for non-container non-terminal issues)
    - `◆ Open Clear Queue` (when `card` exists in `detail.clear_queue`)
    - `↗ Open in Linear` (when `issueHref` exists)
    - `✕ Cancel issue…` (red, triggers existing 2-step inline confirmation for non-container, non-terminal, non-gate issues)
  - The `⋯ More actions` popover MUST:
    - Register `useOccludes("transient", moreOpen)` so desktop-shell native web views hide cleanly while open.
    - Dismiss on `Escape`, outside `pointerdown`/`mousedown`, or selecting any item, and work cleanly inside both the 342px desktop inspector and the 375px `MobilePlanView` full-screen inspector sheet (touch targets ≥ 36px on `coarse:`).
- **Clear Queue footer cleanup (`app/frontend/src/components/plan-clear-queue/drawer.tsx`)**:
  - Separate primary **Decide now** actions (`✓ Finalize & Next` / `✓ Approve Gate → Done`, `✕ Reject → Canceled`, `↺ Retry → Ready`) from **Discuss first** (`Discuss with Operator`, `Chart in Tab`) and quiet secondary controls (`Skip`, `Cancel issue…`) while preserving all existing keyboard shortcuts (`1`–`9`, `Cmd/Ctrl+Enter`, `S`, `C`, `Esc`), the `ARM_MS` (400 ms) double-tap guard, and single-gesture safety.

### 3. `Discuss with Operator` & Unbound-Plan Handling

- **Non-auto-sending draft seam on `QuakeTerminalRequest`** (`app/frontend/src/lib/quake-terminal.ts`, `app/frontend/src/components/quake-terminal.tsx`):
  - Add optional `draft?: string` to `QuakeTerminalRequest`. When `action: "open"` carries `draft` (and no `send`), `QuakeTerminal` opens the drawer, focuses the docked compose input, and pre-fills the operator compose draft via `setComposeText(...)` **without auto-sending** (desktop and mobile parity).
- **Forward-compatible `/plan/$id` Host Operator tab seam**:
  - `IssueInspector` accepts an optional `onDiscussWithOperator?: (issue: PlanIssue, prompt: string) => void` prop (wired through `PlanPage` and `MobilePlanView`). When a parent provides it (e.g., once the sibling `/plan/$id` `DAG | Operator` tab lands), clicking `Discuss with Operator` invokes it directly; otherwise it falls back to `requestQuakeTerminal({ action: "open", server: targetServer ?? undefined, draft })` (pre-seeding `Let's discuss ${issue.identifier} (${issue.title}) in plan ${detail.project.name} (${detail.project.slug_id}).`).
  - In `ClearQueueDrawer`, clicking `Discuss with Operator` closes the Clear Queue drawer (`plan.closeQueue()`) and dispatches `requestQuakeTerminal({ action: "open", server: targetServer ?? undefined, draft })` so the Operator drawer opens unobstructed without backdrop/focus-trap conflict.
- **Explicit, friendly unbound-plan state**:
  - When `detail.workspaces.length === 0` (no bound workspace) and the issue has no live tab:
    - `Chart in Tab` is visibly disabled (`disabled`, muted styling) AND renders an explicit inline explanation right beside it (not hidden in a hover-only tooltip):
      `"Bind a workspace to chart in tab — Discuss with Operator works now."`
    - `Discuss with Operator` remains **enabled** even when unbound, so Wave 0 brainstorming never dead-ends.
    - Same friendly unbound hint applies inside `ClearQueueDrawer` when `plan.server === null && detail.workspaces.length === 0` (instead of silently no-oping `C` / clicking `Chart in Tab`).

### 4. HITL Output Visibility — `stuck_agent` Live Pane Tail

- **Backend (`app/backend/api/plans_view.go`, `app/backend/api/plans.go`)**:
  - Extend `planTabView` with two optional JSON fields (`omitempty` so non-stuck payloads stay unchanged):
    ```go
    type planTabView struct {
        Server       string          `json:"server"`
        Session      string          `json:"session"`
        WindowID     string          `json:"window_id"`
        Name         string          `json:"name"`
        AgentState   tmux.AgentState `json:"agent_state"`
        IdleDuration string          `json:"idle_duration,omitempty"`
        PaneTail     string          `json:"pane_tail,omitempty"`
    }
    ```
  - Populate `IdleDuration` from `tab.window.AgentIdleDuration` whenever `tab.window != nil`.
  - Add an injectable `capturePane func(ctx context.Context, paneID string, lines int, server string) (string, error)` hook on `planDeps`, defaulting to `tmux.CapturePanePlainCtx` (plain text without ANSI escapes, `exec.CommandContext` with timeout per Constitution I).
  - Define named constants: `stuckPaneTailLines = 16`, `stuckPaneCaptureTimeout = 2 * time.Second`.
  - In `planDetail(ctx, g)`, collect issue keys whose `ClearQueue` card has `Type == planmachine.BlockerStuckAgent`. For each live tab of those issues whose `tab.window` has an active pane (`activePaneID(*tab.window)` from `preview.go`), capture the last `stuckPaneTailLines` lines concurrently under `stuckPaneCaptureTimeout`, trim trailing blank screen rows with `tailLines(raw, stuckPaneTailLines)` (reusing `preview.go`), and assign to `view.Tabs[i].PaneTail`.
  - Best-effort contract: any capture error or empty output leaves `PaneTail` empty and never fails `GET /api/plans/{id}`.
- **Frontend (`app/frontend/src/api/client.ts`, `app/frontend/src/components/plan/stuck-pane-tail.tsx`, `issue-inspector.tsx`, `card-view.tsx`)**:
  - Extend `PlanTab` with optional `idle_duration?: string` and `pane_tail?: string`.
  - Shared `<StuckPaneTail tab={tab} onFocusTab={...} />` component rendered on `stuck_agent` cards in **both** `IssueInspector` and `ClearQueueDrawer` (`CardView`) whenever a live tab carries a non-empty `pane_tail`:
    - Header: `LIVE PANE TAIL (<server>/<window_id>[ · idle <idle_duration>])` + Collapse/Expand toggle (`aria-expanded`, expanded by default so errors like `Body Timeout Error` or test failures are immediately visible) + clickable `↗ Focus <server>/<window_id>` button.
    - Body: compact scrollable monospace `<pre>` (`max-h-40 overflow-y-auto whitespace-pre-wrap break-words`) styled with red/danger border accent matching the approved study.

### 5. HITL Output Visibility — Gate & Decision Upstream Artifact Preview

- **Backend contained artifact route (`app/backend/api/plans_artifacts.go`, `app/backend/api/router.go`)**:
  - Register `GET /api/plans/{id}/artifacts/*` on the chi router.
  - Validate `{id}` via `planIDParam`, optional `?repo=<name>` query parameter (rejecting path separators or control chars with `400`).
  - Load the plan graph via `s.loadPlan(ctx, slug)` (using cached graph) and resolve the repo root through existing `planmachine.ResolveRepoRoot(ctx, src, boundServer, repoParam, g.Project.Policy.DefaultRepo)` — supporting bound workspaces (`@rk_srv_operator_root`) **and** unbound plans whose `repo` / `policy.default_repo` is registered in `hop`. Return `404` when no repo root can be resolved.
  - Delegate file resolution and serving directly to existing `servePresentFile(w, r, root, rel)` (`app/backend/api/present.go`):
    - Enforces symlink-resolved containment under `root` (`resolvePresentFile` — path traversal impossible, Constitution I).
    - Serves `.html` directly with relative-asset support (e.g., `./style.css` resolves cleanly under `/api/plans/{id}/artifacts/...`).
    - Serves `.md` / `.markdown` / `.excalidraw` through HexoKit's read-only viewer shell (`viewer.html`) automatically.
    - Returns `404` on missing files, directories without `index.html`, or escape attempts.
- **Shared artifact extractor (`app/frontend/src/lib/plan-artifacts.ts`, `plan-artifacts.test.ts`)**:
  - Pure `extractPlanArtifacts({ planSlug, sources, defaultRepo })` scanning upstream `## Result` markdown (plus issue description/question when `gate` or `decision`) for:
    1. Same-origin presented/file URLs: `/present/...`, `/files/...`, `/proxy/...` (in Markdown links `[label](url)`, inline code `` `/files/...` ``, or bare path tokens).
    2. Self-origin `http(s)://` URLs pointing to `/present/...` or `/files/...` (rewritten to same-origin root-relative paths matching SHL-28) and external `https://` URLs ending in `.html`/`.htm`/`.pdf`.
    3. Path-qualified repo-relative HTML/doc paths (e.g., `docs/wiki/host-operator-studies.html`, `docs/specs/plan-to-plan/design-mock.html`, `docs/.../*.md`, any `<dir>/<file>.(html|htm|md|markdown|pdf)` not part of a URL scheme or `..` traversal) mapped to `/api/plans/${encodeURIComponent(planSlug)}/artifacts/${relPath}${repo ? `?repo=${encodeURIComponent(repo)}` : ""}`.
  - Deduplicates by resolved `previewUrl`, preserving `{ label, displayPath, previewUrl, sourceKey, sameOrigin }`.
- **Shared Preview Viewer (`app/frontend/src/components/plan/artifact-preview-modal.tsx`, wired into `issue-inspector.tsx` & `card-view.tsx`)**:
  - When a `gate` or `decision` issue/card has ≥ 1 extracted artifact, render a prominent `↗ Preview Artifact` button (or one button per artifact when multiple exist, showing the filename label) directly inside the **Decide now / Review** box on both `IssueInspector` and `ClearQueueDrawer` (`CardView`).
  - Clicking opens `<ArtifactPreviewModal>`:
    - Focus-trapped modal dialog (`role="dialog"`, `aria-modal="true"`, `useFocusTrap`, `useOccludes("modal", true)`).
    - Layered above Clear Queue (`z-50` vs drawer's `z-40`), so pressing `Escape` or clicking its backdrop closes only the preview modal and leaves the Clear Queue sweep intact.
    - Header displays artifact filename/path, optional `from <UPSTREAM_KEY>` badge, `Open in new tab ↗` link, and `✕ Close`.
    - Body renders a full-bleed `<iframe>` (`sandbox="allow-scripts allow-same-origin allow-forms allow-popups"` for same-origin URLs so interactive HTML design studies run cleanly; `sandbox="allow-scripts allow-popups"` without `allow-same-origin` for external `https://` URLs).
    - Responsive: centered modal on desktop (`w-[min(1120px,94vw)] h-[min(86vh,860px)]`), full-screen safe-area sheet on 375px mobile.

### 6. Command Palette Parity & Mobile 375px Parity

- **Command Palette (`app/frontend/src/lib/palette/plan.ts`, `plan-page.tsx`, `app.tsx`)** (Constitution V):
  - Register `Plan: Discuss with Operator` in both `buildPlanActions` (when Clear Queue is open) and `buildPlanPageActions` (when `/plan/$id` has a selected issue).
  - Register `Plan: Preview artifact` when the active Clear Queue card or selected `/plan/$id` issue has a previewable artifact.
- **Mobile 375px (`mobile-plan-view.tsx`, `issue-inspector.tsx`, `drawer.tsx`, `artifact-preview-modal.tsx`)**:
  - All new buttons, chips, `⋯ More actions` rows, pane-tail toggle, and preview modal controls meet `coarse:min-h-[36px]` touch-target floors with zero horizontal overflow at 375×812 in both dark and light themes.

### 7. Tests & PR Evidence

- **Go backend tests**:
  - `app/backend/api/plans_test.go`: `stuck_agent` live tab populates trimmed `pane_tail` + `idle_duration` while non-stuck tabs skip capture; capture error degrades gracefully with `200 OK`.
  - `app/backend/api/plans_artifacts_test.go`: `GET /api/plans/{id}/artifacts/*` serves `.html` and `.md` (viewer shell) from resolved repo root, honors `?repo=`, works on unbound plans via `hop`, blocks symlink/`..` traversal with `404`, rejects invalid `{id}`/`?repo=` with `400`.
- **Frontend unit tests**:
  - `app/frontend/src/lib/plan-artifacts.test.ts`: extracts local HTML/Markdown paths, `/present/...`, `/files/...`, self-origin canonical URLs, deduplicates, ignores traversal/non-doc paths.
  - `app/frontend/src/components/plan/plan-page.test.tsx` (and/or dedicated `issue-inspector.test.tsx`): Decide-now default open on `HITL_ACTIONABLE` without duplicate `✓ Answer`, explicit `Custom answer` chip + direct textarea finalization (`✓ Finalize Decision → Done`), `Discuss first` (`Discuss with Operator` + unbound `Chart in Tab` inline explanation), `⋯ More actions` overflow + `useOccludes("transient")`, `stuck_agent` pane tail display & collapse toggle, Gate/Decision `Preview Artifact` button & modal (`useOccludes("modal")`).
  - `app/frontend/src/components/plan-clear-queue/drawer.test.tsx`: aligned Decide-now vs Discuss-first actions, `Discuss with Operator` closes drawer & opens quake draft, unbound `Chart in Tab` friendly state, `stuck_agent` pane tail in `CardView`, `Preview Artifact` modal Escape-layers cleanly above drawer.
  - `app/frontend/src/lib/palette/plan.test.ts` (or existing palette tests): new `Plan: Discuss with Operator` and `Plan: Preview artifact` registrations.
- **Playwright E2E tests** (with Constitution Test Intent Comments):
  - Update `app/frontend/tests/e2e/plan-dag.spec.ts` and `app/frontend/tests/e2e/plan-clear-queue.spec.ts` (plus mock fixtures `_plan-dag-mock.ts`, `_plan-mock.ts`) covering desktop (1280×800) and mobile (375×812): Decide-now with `Custom answer`, no duplicate `✓ Answer`, `⋯ More actions` overflow, unbound `Chart in Tab` message + `Discuss with Operator`, `stuck_agent` pane tail, and Gate `Preview Artifact` modal.
- **PR Evidence (`just demo`)**:
  - Add/update a demo spec `app/frontend/tests/demo/plan-inspector-clear-queue.demo.ts` and record desktop + mobile Before/After videos via `just demo plan-inspector-clear-queue --before` per Constitution § PR Evidence.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `stuck_agent` `pane_tail`/`idle_duration` on `planTabView`, `GET /api/plans/{id}/artifacts/*` contained artifact route, and the simplified Decide-now / Discuss-first / `⋯ More actions` / Artifact Preview / Pane Tail UX in `IssueInspector`
- `hexokit/api-and-sockets`: (modify) Add `GET /api/plans/{id}/artifacts/*` route and `planTabView.pane_tail`/`idle_duration` fields to the Plan Machine API catalogue
- `hexokit/ui/dialogs-and-state`: (modify) Document aligned Clear Queue Decide-vs-Discuss UX, `Discuss with Operator` draft handoff, unbound `Chart in Tab` guidance, `stuck_agent` pane tail, `<ArtifactPreviewModal>` (`modal` overlay registration), and `IssueInspector` `⋯ More actions` (`transient` overlay registration)
- `hexokit/ui/keyboard-and-palette`: (modify) Document `Plan: Discuss with Operator` and `Plan: Preview artifact` command palette actions

## Impact

- **Backend (`app/backend/api/`)**:
  - `plans.go`, `plans_view.go`, `plans_test.go` — `capturePane` dep hook, `pane_tail` & `idle_duration` on `planTabView` for `BlockerStuckAgent` live tabs
  - `plans_artifacts.go` (new), `plans_artifacts_test.go` (new), `router.go` — `GET /api/plans/{id}/artifacts/*` delegating to `planmachine.ResolveRepoRoot` + `servePresentFile`
- **Frontend (`app/frontend/src/`)**:
  - `api/client.ts` — `PlanTab.pane_tail`, `PlanTab.idle_duration`
  - `lib/quake-terminal.ts`, `components/quake-terminal.tsx` — non-auto-sending `draft?: string` on `QuakeTerminalRequest`
  - `lib/plan-artifacts.ts` (new), `lib/plan-artifacts.test.ts` (new) — pure upstream artifact path/URL extractor
  - `components/plan/stuck-pane-tail.tsx` (new) — shared collapsible/inline `stuck_agent` pane tail widget
  - `components/plan/artifact-preview-modal.tsx` (new) — shared focus-trapped same-origin `<iframe>` preview modal
  - `components/plan/issue-inspector.tsx`, `plan-page.tsx`, `mobile-plan-view.tsx`, `plan-page.test.tsx` — two-path Decide-now / Discuss-first layout, `Custom answer`, no duplicate `✓ Answer`, `⋯ More actions` overflow, unbound handling, pane tail, artifact preview
  - `components/plan-clear-queue/card-view.tsx`, `drawer.tsx`, `drawer.test.tsx` — aligned Decide-now / Discuss-first layout, `Discuss with Operator`, unbound handling, pane tail, artifact preview
  - `lib/palette/plan.ts`, `app.tsx` — `Plan: Discuss with Operator` & `Plan: Preview artifact` palette entries
- **E2E & Demo (`app/frontend/tests/`)**:
  - `tests/e2e/plan-dag.spec.ts`, `tests/e2e/_plan-dag-mock.ts`, `tests/e2e/plan-clear-queue.spec.ts`, `tests/e2e/_plan-mock.ts`
  - `tests/demo/plan-inspector-clear-queue.demo.ts` (new)

## Open Questions

None — all UX hierarchy, copy, and HITL visibility behaviors are specified by the SHL-27 brief and the SHL-21 approved Option A design study (`docs/wiki/host-operator-studies.html`, commit `e11ff3889`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Open the inline Decide-now composer by default on `HITL_ACTIONABLE` `decision`/`gate` issues and hide any `✓ Answer` / `✓ Approve` trigger button whenever the inline composer is open | Directly matches SHL-21 Option A (`host-operator-studies.html` § 2: inline Decide Now with "No duplicate `✓ Answer` button") and SHL-27 brief; non-actionable (`BLOCKED`/`BACKLOG`) decision/gate issues stay collapsed behind a single trigger button that hides once opened | S:85 R:90 A:85 D:80 |
| 2 | Confident | Wire `Discuss with Operator` via an optional `onDiscussWithOperator` prop on `IssueInspector` (seam for the sibling `/plan/$id` Operator tab) with default fallback to `requestQuakeTerminal({ action: "open", server, draft })` using a new non-auto-sending `draft?: string` field | `/plan/$id` does not yet have an embedded Operator tab on `main` (tracked by a sibling issue in plan `7ecdbd410aff`); opening the singleton Quake Operator drawer with a pre-filled unsent draft works immediately on both bound and unbound plans and plugs straight into the Operator tab once shipped | S:70 R:80 A:80 D:70 |
| 3 | Certain | Capture `stuck_agent` pane tails server-side in `GET /api/plans/{id}` via `tmux.CapturePanePlainCtx` + `tailLines` (16 lines, 2s timeout, best-effort) strictly for `BlockerStuckAgent` cards with live tabs, returned as optional `pane_tail` and `idle_duration` on `planTabView` | Reuses existing `internal/tmux` (`CapturePanePlainCtx`, `WindowInfo.AgentIdleDuration`) and `api/preview.go` (`activePaneID`, `tailLines`) with Constitution I bounded contexts and zero client polling or extra round-trips | S:80 R:85 A:90 D:80 |
| 4 | Confident | Serve repo-relative artifact paths (e.g., `docs/wiki/*.html`) via `GET /api/plans/{id}/artifacts/*` reusing `planmachine.ResolveRepoRoot` (hop + `@rk_srv_operator_root`) and `servePresentFile` (symlink containment + built-in `.md`/`.excalidraw` viewer shell), while framing `/present/...` and `/files/...` directly | `servePresentFile` already implements Constitution I symlink containment and automatic Markdown viewer rendering; path-style `/artifacts/*` preserves relative CSS/JS asset resolution inside HTML studies and works on unbound plans via `hop` | S:75 R:80 A:85 D:75 |
| 5 | Certain | Render Artifact Preview in a shared focus-trapped `<ArtifactPreviewModal>` (`useOccludes("modal", true)`, `z-50`) with a same-origin `<iframe>` and `Open in new tab ↗` link | Works uniformly on `/plan/$id` (which has no terminal split web-tile layout), inside `ClearQueueDrawer` over any route (with clean Escape layering above the drawer), and on 375px mobile viewports | S:80 R:85 A:85 D:75 |
| 6 | Confident | Implement upstream artifact extraction once in a pure TypeScript helper (`app/frontend/src/lib/plan-artifacts.ts`) scanning direct upstream `## Result` bodies (and issue description/question) for `/present/...`, `/files/...`, self-origin rewritten URLs, and path-qualified `.html`/`.htm`/`.md`/`.markdown`/`.pdf` repo paths | Keeps one parser shared by both `IssueInspector` (including non-queue inspected issues) and `ClearQueueDrawer` without duplicating extraction logic across Go and TS | S:70 R:85 A:80 D:70 |
| 7 | Certain | Group secondary and destructive Inspector controls (`Ready ↔ Backlog`, `Open Clear Queue`, `Linear ↗`, 2-step `Cancel issue`) into a quiet footer + `⋯ More actions` popover registering `useOccludes("transient", moreOpen)` | Explicitly selected by SHL-21 Option A over Option C flat actions, and follows the repo's Overlay Presence invariant for click-opened popovers | S:90 R:90 A:90 D:90 |

7 assumptions (4 certain, 3 confident, 0 tentative, 0 unresolved).
