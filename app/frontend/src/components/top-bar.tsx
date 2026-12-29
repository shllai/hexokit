import type { TerminalToolbar } from "@/contexts/top-bar-slot-context";
import { createPortal } from "react-dom";
import { useCallback, useState, useRef, useEffect, useLayoutEffect, type ReactNode, type RefObject } from "react";
import { useRouter } from "@tanstack/react-router";
import { GridBrandBadge, LogoSpinner, useBrandLogoSweep } from "@/components/logo-spinner";
import { useChromeState, useChromeDispatch, TERMINAL_FONT_BOUNDS } from "@/contexts/chrome-context";
import { useOptionalInstanceAccent } from "@/contexts/instance-accent-context";
import { STAGE_COLUMN_GAP_PX, STAGE_PADDING_PX } from "@/components/shell/shell";
import { useUpdateClick, updateWatchAriaLabel, updateWatchTipLabel } from "@/hooks/use-update-click";
import { useUpdateNotification } from "@/contexts/session-context";
import { updateChipToolSummary } from "@/lib/palette/update";
import { prefersReducedMotion } from "@/lib/motion";
import { isShell } from "@/lib/shell";
import { computeVisibleHostSquares, isSelfHost } from "@/lib/shell-strip";
import { HostSquares } from "@/components/desktop-shell/host-squares";
import { useOptionalShellHosts } from "@/components/desktop-shell/shell-hosts-context";
import { Tip, TipGroup } from "@/components/tip";
import { NewSplitButton } from "@/components/new-split-button";
import { usePaletteActionsApi } from "@/contexts/palette-actions-context";
import { newSplitPrimary, nextHeadRung, type HeadRung } from "@/lib/new-split";
import {
  TopBarOverflowMenu,
  HelpMenuRow,
  WhatsNewMenuRow,
  KeyboardMenuRow,
  RestartMenuRow,
  QuakeTerminalMenuRow,
  type OverflowMenuRow,
  type MenuGroup,
} from "@/components/top-bar-overflow-menu";
import { controlClass } from "@/components/control";
import { RestartDialog } from "@/components/restart-dialog";
import {
  MENU_ROW_KBD_CLASS,
  POPOVER_SHELL,
} from "@/components/controls";
import { GearIcon } from "@/components/sidebar/icons";
import { useAnnouncements } from "@/contexts/announcements-context";
import { useSettingsDialog } from "@/contexts/settings-dialog-context";
import {
  RefreshGlyph,
  TerminalFontGlyph,
  MagnifierPlusGlyph,
  SparklesGlyph,
} from "@/components/top-bar-icons";
import { PlanMenuRow, PlanPill } from "@/components/plan-clear-queue/plan-pill";
import { usePlanQueue } from "@/contexts/plan-context";
import { QuakeLauncher, QuakeLauncherFocusCapture } from "@/components/quake-launcher";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { useMediaQuery } from "@/hooks/use-media-query";
import { computeFit, orderForFit, type FitItem } from "@/lib/top-bar-overflow";
import { ModifierHintBadge } from "@/components/modifier-hint-badge";
import { useAppZoom } from "@/hooks/use-app-zoom";
import { useActionChord } from "@/hooks/use-action-chord";
import { useModifierHint } from "@/hooks/use-modifier-hints";
import { useOccludes } from "@/hooks/use-occludes";
import type { ProjectSession, WindowInfo } from "@/types";
import { SETTINGS_PLACES } from "@/lib/settings-address";

export type TopBarMode = "host" | "plan" | "workspace";

/**
 * A right-cluster control's registry entry (260715-h1ck). Order in the registry
 * array encodes drop priority (L1 → L2 → L3, leftmost-first within a tier). The
 * registry drives BOTH the bar (first N candidates → `barRender`) and the
 * overflow menu (the rest → `menuRender`) from one ordered source.
 *
 *  - `id`        — stable key + overflow identity.
 *  - `modes`     — the entry renders only when the current mode is listed.
 *  - `hidden`    — optional per-item opt-out: when true the entry renders
 *                  NOWHERE (not bar, not menu, not probe) — e.g. push
 *                  unsupported, no current window, no qualifying update.
 *  - `menuOnly`  — optional placement demotion (260722-n2n4): the entry NEVER
 *                  renders in-bar (not in the visible row, not in the
 *                  measurement probe, not in the fit computation — zero fit
 *                  pixels) while its `menuRender()` rows ALWAYS render in the
 *                  overflow menu, in registry order. `hidden` keeps its
 *                  "renders nowhere" priority over `menuOnly`.
 *  - `menuGroup` — the chevron-menu section this entry's rows render under
 *                  (260731-oiho: View / Window / App, fixed order) — the menu
 *                  partitions rows by group, preserving registry order within
 *                  each section.
 *  - `barRender` — the in-bar icon-button form (may return null). `probe` is
 *                  true for the inert measurement copy, so a control can drop
 *                  ids the live copy must own alone.
 *  - `compactBarRenders` — optional narrower bar forms, widest first. The probe
 *                  measures every form; the fit steps every compact-capable
 *                  entry down one form at a time BEFORE any candidate overflows
 *                  (lib/top-bar-overflow.ts `computeFit`).
 *  - `dividerAfter` — a hairline divider follows the entry in the bar when
 *                  another fit candidate renders after it. The probe always
 *                  includes it, so the measured width is the worst case.
 *  - `menuRender`— the labeled menu-row form (may return null; the update chip
 *                  returns null because its function merges into the version row).
 */
type RegistryEntry = {
  id: string;
  modes: TopBarMode[];
  hidden?: boolean;
  /** When true the entry NEVER renders in-bar (not in the visible row, not in
   *  the measurement probe, not in the fit computation) — its menuRender()
   *  rows ALWAYS render in the overflow menu (subject to `hidden`). */
  menuOnly?: boolean;
  /** When true the entry NEVER overflows (not in the measurement probe, not in
   *  the fit computation, not in the overflow menu) — it renders pinned in-bar
   *  and its measured width is RESERVED from the fit budget, like the trailing
   *  chevron block. The mobile surface-switch group uses this: it is the
   *  primary mobile tile-switch affordance, so other chips drop first. */
  pinned?: boolean;
  /** When true the entry is the LAST fit candidate to overflow, regardless of
   *  its bar position: the fit consumes the pyramid from its L1 head, but a
   *  `dropLast` entry is moved to the tail of the fit ORDER while keeping its
   *  registry slot in the bar. The desktop surface-toggle group uses this — it
   *  sits leftmost in the cluster yet is the cluster's most important control. */
  dropLast?: boolean;
  /** Chevron-menu section (260731-oiho) — Tiles / View / Window / App. */
  menuGroup: MenuGroup;
  barRender: (probe?: boolean) => ReactNode;
  compactBarRenders?: ((probe?: boolean) => ReactNode)[];
  dividerAfter?: boolean;
  menuRender: () => ReactNode;
};

type TopBarProps = {
  terminalToolbar?: TerminalToolbar;
  leftSlot?: HTMLDivElement | null;
  toolSlot?: HTMLDivElement | null;
  /**
   * Mode controls the breadcrumb / informational region and the center page
   * heading:
   * - `host` (`/` and Not Found) — left: brand crumb. Center: solo `Host`.
   * - `workspace` (`/workspace*`) — left: brand crumb. Center: `Workspace: <name>` or active tab heading.
   * - `plan` (`/plan/$id`) — left: brand crumb. Center: `Plan: <name>`.
   */
  mode?: TopBarMode;
  sessions: ProjectSession[];
  currentSession: ProjectSession | null;
  currentWindow: WindowInfo | null;
  sessionName: string;
  windowName: string;
  sidebarOpen: boolean;
  server: string;
  onNavigate: (windowId: string) => void;
  onToggleSidebar: () => void;
  /** Plan-mode metadata. Required when `mode === "plan"`. */
  planId?: string;
  planName?: string;
  onRefreshPlan?: () => void;
};

function HamburgerIcon({ isOpen }: { isOpen: boolean }) {
  // Notion-style sidebar pictogram: rounded-rect with an internal vertical
  // divider ~30% from the left. The left column fills when the sidebar is
  // open and empties when collapsed — same shape both states, only the fill
  // flips, so the icon's identity ("this is a sidebar toggle") never changes.
  const fillX = 2.5;
  const dividerX = 6.5;
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 18 18"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {/* Outer panel — rounded rectangle */}
      <rect x="2.5" y="3.5" width="13" height="11" rx="2" />
      {/* Panel slot fill — the left edge column, filled
          when that area is visible. Uses fillOpacity to tone the fill down to
          a subtle wash rather than matching the stroke at full intensity. */}
      <rect
        x={fillX}
        y="3.5"
        width="4"
        height="11"
        rx="2"
        fill="currentColor"
        fillOpacity={isOpen ? 0.5 : 0}
        stroke="none"
        style={{ transition: "fill-opacity 150ms ease" }}
      />
      {/* Internal divider — separates the panel slot from the content area */}
      <line x1={dividerX} y1="3.5" x2={dividerX} y2="14.5" />
    </svg>
  );
}

/**
 * The sidebar column's head, painted OVER the top bar's left end while the
 * desktop sidebar is open: the brand anchor (home affordance) and the sidebar
 * toggle, aligned over the sidebar column below.
 *
 * Why paint over the bar rather than restructure the DOM: the top bar mounts
 * once in the persistent root layout above `<Shell>`, and Shell owns the
 * sidebar per route (drag-resize, zen override and the mobile drawer hang off
 * its stage), so a real root-grid column spanning the bar row would be a large
 * refactor. Since the header wash, the stage ground and the sidebar aside all
 * paint the same `bg-bg-chrome` material, an absolutely positioned head is
 * visually identical to that column — and the header's `border-b-[3px]` stays
 * on ONE full-width element, so the bottom seam reads as a single continuous
 * line (the head carries no border of its own). The illusion holds only while
 * those surfaces share the chrome material.
 *
 * `width` is the sidebar track plus the stage padding and column gap
 * (`STAGE_PADDING_PX` / `STAGE_COLUMN_GAP_PX`, imported from shell.tsx by the
 * caller), so the head's right edge lands exactly on the content column's
 * left edge.
 */
/** Minimum bar width the head must leave beside itself. The bar's own
 *  degradation (crumb collapse, the right cluster's overflow fit) was tuned
 *  for a bar at least as wide as the desktop breakpoint; below that the head
 *  yields and the classic bar returns, so the breadcrumb never spills into the
 *  centered heading. */
const HEAD_MIN_BAR_PX = 600;
const TWO_ROW_HEAD_MIN_BAR_PX = 320;

/** Flex gap between the head's items and horizontal padding — the fold measures against these. */
const HEAD_GAP_PX = 8;
const HEAD_PAD_X_PX = 12;

function SidebarHead({
  width,
  mode,
  onToggleSidebar,
  hamburgerOpen,
  brandSweep,
  toggleRef,
  twoRowDesktop = false,
  targetServer,
}: {
  width: number;
  mode: TopBarMode;
  onToggleSidebar: () => void;
  hamburgerOpen: boolean;
  brandSweep: ReturnType<typeof useBrandLogoSweep>;
  toggleRef: RefObject<HTMLButtonElement | null>;
  twoRowDesktop?: boolean;
  targetServer?: string;
}) {
  const label = newSplitPrimary(mode, targetServer).label;
  const sidebarChord = useActionChord("sidebar-toggle");
  const sidebarHint = useModifierHint("sidebar-toggle");
  const shellHosts = useOptionalShellHosts();
  const stripeHex = useOptionalInstanceAccent()?.stripeHex ?? null;
  const [rung, setRung] = useState<HeadRung>(1);
  const [squaresAvailPx, setSquaresAvailPx] = useState(0);
  const headRef = useRef<HTMLDivElement>(null);
  const brandRef = useRef<HTMLAnchorElement>(null);
  const splitRef = useRef<HTMLSpanElement>(null);
  const widthsRef = useRef<{ label: string; needed: Partial<Record<HeadRung, number>> }>({
    label,
    needed: {},
  });

  useLayoutEffect(() => {
    const head = headRef.current;
    const brand = brandRef.current;
    if (!head || !brand) return;

    if (twoRowDesktop) {
      const measureSquares = () => {
        // Left padding is pl-3 (HEAD_PAD_X_PX = 12); right padding is pr-[6px]
        // (STAGE_COLUMN_GAP_PX = 6) so the `+` button aligns flush with the
        // sidebar right edge below (`sidebarWidth + STAGE_PADDING_PX`).
        const avail = head.clientWidth - HEAD_PAD_X_PX - STAGE_COLUMN_GAP_PX - brand.offsetWidth - HEAD_GAP_PX;
        setSquaresAvailPx(Math.max(0, avail));
      };
      measureSquares();
      if (typeof ResizeObserver === "undefined") return;
      const ro = new ResizeObserver(measureSquares);
      ro.observe(head);
      ro.observe(brand);
      return () => ro.disconnect();
    }

    const split = splitRef.current;
    const toggle = toggleRef.current;
    if (!split || !toggle) return;
    const rec = widthsRef.current;
    if (rec.label !== label) {
      rec.label = label;
      rec.needed = {};
      if (rung !== 1) {
        setRung(1);
        return;
      }
    }
    const measure = () => {
      const content = brand.offsetWidth + split.offsetWidth + toggle.offsetWidth + 2 * HEAD_GAP_PX;
      if (content > 0) rec.needed[rung] = content;
      const next = nextHeadRung(rung, head.clientWidth - 2 * HEAD_PAD_X_PX, rec.needed);
      if (next !== rung) setRung(next);
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(head);
    return () => ro.disconnect();
  }, [twoRowDesktop, rung, label, width, toggleRef]);

  if (twoRowDesktop) {
    const servers = shellHosts?.interactive ? shellHosts.servers : null;
    const activeIndex = servers ? Math.max(0, servers.findIndex(isSelfHost)) : 0;
    const fold = servers
      ? computeVisibleHostSquares(servers.length, activeIndex, squaresAvailPx)
      : null;

    return (
      <div
        ref={headRef}
        data-testid="sidebar-head"
        className="absolute inset-y-0 left-0 flex items-center gap-2 pl-3 pr-[6px]"
        style={{ width }}
      >
        <Tip label="Host">
          <a
            ref={brandRef}
            href="/"
            aria-label="HexoKit home"
            className="rk-brand-glitch flex shrink-0 items-center gap-2 text-text-secondary hover:text-text-primary transition-colors"
            onMouseEnter={brandSweep.onMouseEnter}
          >
            <LogoSpinner size={18} loading={false} svgRef={brandSweep.svgRef} />
            <span className="text-xs font-bold tracking-wide">HexoKit</span>
            <GridBrandBadge />
          </a>
        </Tip>
        {shellHosts && servers && fold && (
          <div className="ml-auto flex items-center min-w-0">
            <HostSquares
              ref={shellHosts.squaresRef}
              servers={servers}
              platform={shellHosts.platform}
              selfColor={stripeHex}
              canReorder={shellHosts.canReorder}
              visibleIndices={fold.visibleIndices}
              hiddenCount={fold.hiddenCount}
              compactGap
              hintsOn={shellHosts.holdHints}
              onSwitch={shellHosts.selectHost}
              onHover={shellHosts.setHoverId}
              onReorder={shellHosts.reorderHost}
              onOpenMenu={shellHosts.openMenu}
              onDraggingChange={shellHosts.setDragging}
              onRelease={shellHosts.releaseSquares}
            />
          </div>
        )}
      </div>
    );
  }

  return (
    <div
      ref={headRef}
      className="absolute inset-y-0 left-0 flex items-center gap-2 pl-3 pr-3"
      style={{ width }}
    >
      <Tip label="Host">
        <a
          ref={brandRef}
          href="/"
          aria-label="HexoKit home"
          className="rk-brand-glitch flex items-center gap-2 text-text-secondary hover:text-text-primary transition-colors"
          onMouseEnter={brandSweep.onMouseEnter}
        >
          <LogoSpinner size={20} loading={false} svgRef={brandSweep.svgRef} />
          {rung === 1 && (
            <>
              <span className="text-xs font-bold tracking-wide">HexoKit</span>
              <GridBrandBadge />
            </>
          )}
        </a>
      </Tip>
      <span ref={splitRef} className="ml-auto flex">
        {mode === "workspace" ? (
          <WorkspaceNewButton hasWorkspace={Boolean(targetServer)} iconOnly={rung === 3} />
        ) : (
          <NewSplitButton mode={mode} iconOnly={rung === 3} />
        )}
      </span>
      <Tip label="Toggle sidebar" kbd={sidebarChord}>
        <button
          ref={toggleRef}
          onClick={onToggleSidebar}
          aria-label="Toggle navigation"
          className={`relative ${controlClass({ variant: "icon", rest: "border-border hover:border-text-secondary text-text-primary" })}`}
        >
          <HamburgerIcon isOpen={hamburgerOpen} />
          <ModifierHintBadge label={sidebarHint} />
        </button>
      </Tip>
    </div>
  );
}

/**
 * Crumb box — the bordered-chip styling shared by the brand crumb.
 * the interactive link crumbs (brand, server) add hover treatment on top
 * (LINK_CRUMB_CLASS), while the session crumb (260813-kvk7) is a static chip —
 * a session has no route of its own, so it carries the box with NO hover
 * affordance, no pointer cursor, and no ▾.
 *
 * min-h normalizes every crumb to the shared control height (28px fine /
 * 40px coarse — the same box as the toggle + HistoryNav arrows) so the left
 * cluster sits on one horizontal axis; a content-height crumb is ~1px shorter
 * and centers 1px high of the fixed-height buttons. inline-flex makes the
 * min-h bite (height is inert on inline elements) — crumbs that truncate put
 * `truncate max-w-[16ch]` on an inner span, since text-overflow does not
 * apply to a flex container's anonymous text item.
 */
const CRUMB_BOX_CLASS =
  "inline-flex items-center min-h-[28px] coarse:min-h-[40px] rounded border border-border px-1.5 py-0.5 text-text-secondary"; // lockstep: --ctl-h-bar (fine) / --ctl-h-bar-coarse

/**
 * Link-crumb affordance — the box plus the always-visible "this navigates"
 * hover cue on the two link crumbs (brand, server), reusing the
 * right-cluster's bordered-button hover language.
 */
const LINK_CRUMB_CLASS =
  `${CRUMB_BOX_CLASS} hover:border-text-secondary hover:text-text-primary transition-colors`;

/**
 * Browser-history Back/Forward arrows (260714-uco1; relocated 260731-oiho).
 * Fixed-size ◀ ▶ buttons in the LEFT cluster, immediately right of the sidebar
 * toggle (macOS convention: sidebar toggle → back → forward → brand crumb; on
 * the Host page, which has no sidebar toggle, the pair leads the cluster before
 * the brand crumb). Rendered on ALL four page modes (history is global).
 * Semantics are BROWSER HISTORY via TanStack Router's `router.history.back()` /
 * `.forward()` — explicitly NOT previous/next sibling-window cycling.
 *
 * Forward is always-active (browser-chrome style): `canGoForward` is not
 * reliably exposed by browsers, so a dim/disabled forward state is best-effort
 * only and deliberately omitted — clicking forward with no forward entry is a
 * harmless no-op. The same two actions are reachable from the command palette
 * (`Go: Back` / `Go: Forward`, Constitution V; see lib/palette/nav.ts).
 *
 * Styling is the Control primitive's `icon` variant (the shared fixed-size
 * token, 260731-oiho). The
 * pair sits in its own `shrink-0` group so the arrows never collapse under
 * breadcrumb pressure. Moving the pair out of the anchored center box deleted
 * the old `mr-2.5`/`-mr-1` width-compensation hack — the heading box carries no
 * arrow furniture anymore.
 *
 * `hidden lg:flex`: the pair joins the left cluster's degradation ladder (the
 * server crumb already hides below `md`). Below `lg` the rigid left cluster
 * (toggle + arrows + the nav's `sm:min-w-[150px]` floor) exceeds its equal-`1fr`
 * side track against a 28ch-capped long-name heading (worst case needs ~832px),
 * and the overflowing nav would paint over the centered prefix — the exact
 * overlap class 260715-q8ey eliminated (see top-bar-overlap.spec.ts). Browser
 * back gestures and the palette's `Go: Back` / `Go: Forward` cover narrow
 * viewports.
 */
function HistoryNav({ alwaysShow = false }: { alwaysShow?: boolean }) {
  const router = useRouter();
  const backChord = useActionChord("go-back");
  const forwardChord = useActionChord("go-forward");
  const backHint = useModifierHint("go-back");
  const forwardHint = useModifierHint("go-forward");
  // In Row 1 (`alwaysShow`, two-row desktop), Back/Forward sit directly over
  // the lit host-accent strip beside SidebarToggle — match its primary ink so
  // the chevrons stay crisp against bright hex/glow/halftone bands.
  const arrowClass = `relative ${controlClass({
    variant: "icon",
    rest: alwaysShow ? "border-border hover:border-text-secondary text-text-primary" : undefined,
  })}`;
  return (
    <span className={`${alwaysShow ? "hidden sm:flex" : "hidden lg:flex"} items-center gap-1 shrink-0`}>
      <Tip label="Back" kbd={backChord}>
        <button
          type="button"
          onClick={() => router.history.back()}
          aria-label="Go back"
          className={arrowClass}
        >
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.25" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            {/* chevron-left */}
            <polyline points="15 18 9 12 15 6" />
          </svg>
          <ModifierHintBadge label={backHint} />
        </button>
      </Tip>
      <Tip label="Forward" kbd={forwardChord}>
        <button
          type="button"
          onClick={() => router.history.forward()}
          aria-label="Go forward"
          className={arrowClass}
        >
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.25" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            {/* chevron-right */}
            <polyline points="9 18 15 12 9 6" />
          </svg>
          <ModifierHintBadge label={forwardHint} />
        </button>
      </Tip>
    </span>
  );
}

/** Sentinel running version for local builds — hides the Restart HexoKit… row
 *  (same local-const pattern as lib/palette/update.ts). */
const DEV_VERSION = "dev";

export function TopBar({
  terminalToolbar,
  leftSlot,
  toolSlot,
  mode = "host",
  currentWindow,
  sessionName,
  windowName,
  sidebarOpen,
  server,
  onToggleSidebar,
  planId,
  planName,
  onRefreshPlan,
}: TopBarProps) {
  // `showChip` tells us whether the UpdateChip WOULD render in the bar (a
  // qualifying, undismissed, non-dev update). When it does but the chip's
  // registry entry is overflowed into the menu, the version row becomes the
  // update surface and the chevron shows an attention badge (change areas 2–3).
  const { showChip, key: updateKey, daemonVersion, updating } = useUpdateNotification();
  // The Restart HexoKit… confirm is mounted here, not in its menu row: the row
  // unmounts when the menu closes on click.
  const [restartOpen, setRestartOpen] = useState(false);
  const isMobile = useIsMobile();
  const planQueue = usePlanQueue();
  const planBound = planQueue?.row != null || (mode === "plan" && planQueue?.detail != null);

  // Brand-crumb logo hover: the white glow "detach, orbit, land" sweep over
  // the ring segments (JS-driven, logo-spinner.tsx). Triggered from the whole
  // anchor so hovering the wordmark also plays it, like the glitch.
  const brandSweep = useBrandLogoSweep();

  // Hamburger animation is driven by `sidebarOpen` alone — both desktop
  // (grid column) and mobile (overlay) collapse to the same boolean state.
  const twoRowDesktop = !isMobile && (leftSlot !== undefined || toolSlot !== undefined);
  const showWorkspaceTab = mode === "workspace" && !!terminalToolbar && !!windowName && !isMobile;
  const paneActions = showWorkspaceTab ? terminalToolbar.paneActions : undefined;
  const hamburgerOpen = sidebarOpen;
  const sidebarChord = useActionChord("sidebar-toggle");
  const sidebarHint = useModifierHint("sidebar-toggle");

  // Every mode (host / workspace / plan) mounts inside Shell with a sidebar,
  // so the toggle stays continuous across all routes.
  const hasSidebar = true;
  const { sidebarWidth } = useChromeState();
  const headTrack = sidebarWidth + STAGE_PADDING_PX + STAGE_COLUMN_GAP_PX;
  const minBarPx = twoRowDesktop ? TWO_ROW_HEAD_MIN_BAR_PX : HEAD_MIN_BAR_PX;
  const barKeepsRoom = useMediaQuery(`(min-width: ${headTrack + minBarPx}px)`);
  const sidebarHeadWidth = !isMobile && hasSidebar && sidebarOpen && barKeepsRoom ? headTrack : 0;
  const headShown = sidebarHeadWidth > 0;
  // In twoRowDesktop mode, NewSplitButton always lives in Row 1 right (`toolSlot`).
  // In legacy standalone mode, it falls back into the cluster after the hamburger.
  const fallbackSplitShown = !twoRowDesktop && hasSidebar && !headShown && !isMobile;

  // Focus handoff across the toggle's node swap (legacy standalone mode only).
  const headToggleRef = useRef<HTMLButtonElement>(null);
  const clusterToggleRef = useRef<HTMLButtonElement>(null);
  const toggleFocusTargetRef = useRef<"head" | "cluster" | null>(null);
  const handleHeadToggle = () => {
    toggleFocusTargetRef.current = "cluster";
    onToggleSidebar();
  };
  const handleClusterToggle = () => {
    if (!isMobile && !twoRowDesktop) toggleFocusTargetRef.current = "head";
    onToggleSidebar();
  };
  useLayoutEffect(() => {
    if (twoRowDesktop) return;
    const target = toggleFocusTargetRef.current;
    toggleFocusTargetRef.current = null;
    if (!target) return;
    (target === "head" ? headToggleRef : clusterToggleRef).current?.focus();
  }, [headShown, twoRowDesktop]);

  // ── Right-cluster overflow registry (260715-h1ck) ──────────────────────────
  const rightItems: RegistryEntry[] = [
    {
      id: "plan",
      modes: ["plan", "workspace"],
      menuGroup: "app",
      hidden: !planBound,
      dropLast: true,
      barRender: (probe) => <PlanPill probe={probe} />,
      compactBarRenders: (["label", "glyph"] as const).map((form) => (probe?: boolean) => (
        <PlanPill form={form} probe={probe} />
      )),
      menuRender: () => <PlanMenuRow />,
    },
    {
      id: "new-split",
      modes: ["host", "plan", "workspace"],
      menuGroup: "window",
      hidden: !twoRowDesktop,
      pinned: twoRowDesktop,
      barRender: () =>
        mode === "workspace" ? (
          <WorkspaceNewButton hasWorkspace={Boolean(server)} />
        ) : (
          <NewSplitButton mode={mode} />
        ),
      menuRender: () => null,
    },
    {
      id: "quake-terminal",
      modes: ["host", "plan", "workspace"],
      menuGroup: "app",
      menuOnly: isMobile || twoRowDesktop || showWorkspaceTab,
      dropLast: true,
      dividerAfter: true,
      barRender: (probe) => (
        <QuakeLauncher routeServer={server || null} routeWindow={currentWindow?.windowId ?? null} probe={probe} />
      ),
      compactBarRenders: (["label", "glyph"] as const).map((form) => (probe?: boolean) => (
        <QuakeLauncher routeServer={server || null} routeWindow={currentWindow?.windowId ?? null} form={form} probe={probe} />
      )),
      menuRender: () => (
        <QuakeTerminalMenuRow routeServer={server || null} routeWindow={currentWindow?.windowId ?? null} />
      ),
    },
    {
      id: "terminal-font",
      modes: ["workspace"],
      menuOnly: true,
      menuGroup: "view",
      barRender: () => null,
      menuRender: () => <TerminalFontMenuRow />,
    },
    {
      id: "app-zoom",
      modes: ["workspace"],
      menuOnly: true,
      menuGroup: "view",
      barRender: () => null,
      menuRender: () => <AppZoomMenuRow />,
    },
    {
      id: "update-chip",
      modes: ["host", "plan", "workspace"],
      menuGroup: "app",
      hidden: !showChip && !updating,
      barRender: () => <UpdateChip />,
      menuRender: () => null,
    },
    ...(isMobile
      ? [
          {
            id: "refresh",
            modes: ["host", "plan", "workspace"] as TopBarMode[],
            menuGroup: "app" as const,
            barRender: () => <RefreshButton onRefresh={mode === "plan" ? onRefreshPlan : undefined} />,
            menuRender: () => <RefreshMenuRow onRefresh={mode === "plan" ? onRefreshPlan : undefined} />,
          },
        ]
      : []),
    {
      id: "whats-new",
      modes: ["host", "plan", "workspace"],
      menuOnly: showWorkspaceTab || !headShown,
      menuGroup: "app",
      barRender: (probe) => <WhatsNewButton probe={probe} />,
      menuRender: () => <WhatsNewMenuRow />,
    },
    {
      id: "settings",
      modes: ["host", "plan", "workspace"],
      menuOnly: headShown,
      menuGroup: "app",
      barRender: () => <SettingsGearButton />,
      menuRender: () => <SettingsMenuRow />,
    },
    ...(!isMobile
      ? [
          {
            id: "refresh",
            modes: ["host", "plan", "workspace"] as TopBarMode[],
            menuGroup: "app" as const,
            barRender: () => <RefreshButton onRefresh={mode === "plan" ? onRefreshPlan : undefined} />,
            menuRender: () => <RefreshMenuRow onRefresh={mode === "plan" ? onRefreshPlan : undefined} />,
          },
        ]
      : []),
    {
      id: "help",
      modes: ["host", "plan", "workspace"],
      menuOnly: true,
      menuGroup: "app",
      barRender: () => null,
      menuRender: () => <HelpMenuRow external />,
    },
    {
      id: "keyboard",
      modes: ["host", "plan", "workspace"],
      menuOnly: true,
      menuGroup: "app",
      barRender: () => null,
      menuRender: () => <KeyboardMenuRow />,
    },
    {
      id: "restart",
      modes: ["host", "plan", "workspace"],
      menuOnly: true,
      menuGroup: "app",
      hidden: daemonVersion === DEV_VERSION,
      barRender: () => null,
      menuRender: () => <RestartMenuRow onRequest={() => setRestartOpen(true)} />,
    },
  ];

  // Candidate (non-exempt) entries for the current mode, minus any `hidden` ones.
  const candidates = rightItems.filter((e) => e.modes.includes(mode) && !e.hidden);
  // Pinned entries (the mobile surface-switch group) never overflow: they
  // render in-bar unconditionally, OUTSIDE the fit system — not in the probe,
  // not a fit candidate, not in the overflow menu. Their measured width is
  // reserved from the fit budget below (the trailing-chevron precedent), so
  // the OTHER candidates absorb the squeeze.
  const pinnedItems = candidates.filter((e) => e.pinned);
  // Fit candidates — the entries eligible for IN-BAR placement. `menuOnly`
  // entries (260731-oiho: fixed-width,
  // terminal-font, close-pane) never render in-bar: they are excluded from the
  // visible row, the measurement probe, and the fit budget (zero pixels). The
  // probe's children must stay index-aligned with the widths array the fit
  // reads, so the probe renders exactly this list.
  const fitCandidates = candidates.filter((e) => !e.menuOnly && !e.pinned);
  // Fit ORDER: the pyramid (registry order) with `dropLast` entries moved to
  // the tail, so they are the last to overflow. Bar RENDER order stays the
  // registry order — a `dropLast` entry keeps its screen slot. The probe
  // renders in fit order so its measured widths stay index-aligned with what
  // `computeVisibleCount` consumes.
  const fitOrder = orderForFit(fitCandidates);

  // Measurement: one ResizeObserver on the right cell + a hidden probe row that
  // renders every FIT candidate's BAR form so we always know each real width
  // (buttons vary — UpdateChip label, coarse sizing — so nothing is hardcoded).
  // `computeVisibleCount` decides how many leading fit candidates fit after
  // reserving the trailing exempt block (chevron + dot + gap). `menuOnly`
  // entries are not probed or fitted (260722-n2n4) — they live in the menu.
  // Collapse-first: `visibleCount` starts at 0 and is set in a layout effect
  // before paint, so no flash of overflowing buttons is shown.
  const rightCellRef = useRef<HTMLDivElement>(null);
  const probeRef = useRef<HTMLDivElement>(null);
  // One extra probe row per compact rung: that rung's form of every
  // compact-capable fit candidate (one span per fit-order entry, empty for
  // entries without one), so the fit knows every width without any control
  // measuring itself.
  const compactProbeRef = useRef<HTMLDivElement>(null);
  // Exempt-block ref whose measured width is RESERVED before fitting candidates:
  // the trailing chevron block (always present; the connection dot moved to the
  // sidebar footer, 260724-6j1v). Nothing is hardcoded — every reserved pixel
  // is measured.
  const trailingRef = useRef<HTMLDivElement>(null);
  // Pinned-block ref whose measured width is likewise RESERVED before fitting
  // (the mobile surface-switch group — pinned in-bar, never overflowed).
  const pinnedRef = useRef<HTMLDivElement>(null);
  const [visibleCount, setVisibleCount] = useState(0);
  // The rung the compact-capable entries render at (0 = full). The ref carries
  // the previous verdict into the fit's expand-edge hysteresis.
  const [rung, setRung] = useState(0);
  const rungRef = useRef(0);
  const compactDepth = Math.max(0, ...fitOrder.map((e) => e.compactBarRenders?.length ?? 0));
  // Serialize the FIT-candidate ids into a dependency key so the measure effect
  // re-runs when the probed SET changes (mode switch, a control appearing/
  // disappearing) — not on every render. `menuOnly` entries never affect the
  // fit, so they are deliberately absent from this key; the PINNED set rides
  // along (a pinned entry appearing/disappearing changes the reserved width).
  const candidateKey =
    fitOrder.map((c) => c.id).join(",") + "|" + pinnedItems.map((c) => c.id).join(",");

  useLayoutEffect(() => {
    const cell = rightCellRef.current;
    const probe = probeRef.current;
    const compactProbe = compactProbeRef.current;
    if (!cell || !probe || !compactProbe) return;

    const RIGHT_GAP_PX = 12; // the cluster's `gap-3` (0.75rem)

    const measure = () => {
      const available = cell.clientWidth;
      // Reserve the exempt width (measured): the trailing chevron block,
      // joined to the candidate run by one gap, plus any pinned block (the
      // mobile surface-switch group) with its own gap when present.
      const trailing = trailingRef.current?.offsetWidth ?? 0;
      const pinned = pinnedRef.current?.offsetWidth ?? 0;
      const reserved =
        trailing +
        RIGHT_GAP_PX + // gap between the last candidate and the chevron block
        (pinned > 0 ? pinned + RIGHT_GAP_PX : 0); // pinned block + its gap
      // Overflow consumes the pyramid FROM THE LEFT (L1 drops first, L3 last —
      // the documented invariant). In the bar L1 is leftmost and L3 is pinned
      // rightmost, so the SURVIVING in-bar set is a SUFFIX of the registry
      // order. Reverse the widths (L3-end first) so `computeVisibleCount` greedily
      // fits from the tail; the returned N is how many trailing candidates fit.
      const widths = Array.from(probe.children).map((c) => (c as HTMLElement).offsetWidth);
      const compactRows = Array.from(compactProbe.children).map((row) =>
        Array.from(row.children).map((c) => (c as HTMLElement).offsetWidth),
      );
      const items: FitItem[] = fitOrder
        .map((e, i) => ({
          width: widths[i] ?? 0,
          ...(e.compactBarRenders
            ? { compactWidths: e.compactBarRenders.map((_, r) => compactRows[r]?.[i] ?? 0) }
            : {}),
        }))
        .reverse();
      const fit = computeFit(available, items, reserved, RIGHT_GAP_PX, rungRef.current);
      rungRef.current = fit.rung;
      setRung(fit.rung);
      setVisibleCount(fit.count);
    };

    measure();
    // Observe the cell AND the probe/trailing nodes (review S2): a candidate's
    // own width can change (e.g. the UpdateChip's label width when the matched
    // set — hence the composite `updateKey` — changes) without resizing the
    // OUTER cell (its width is grid-determined). Observing the probe (which
    // renders every fit candidate's bar form) + the trailing chevron/dot block
    // re-fits on any of those. The `updateKey`/`showChip` deps additionally
    // re-run the whole effect when the candidate set or membership changes.
    // The trailing block (chevron) is observed
    // too so a chevron size change re-fits.
    const ro = new ResizeObserver(measure);
    ro.observe(cell);
    ro.observe(probe);
    ro.observe(compactProbe);
    if (trailingRef.current) ro.observe(trailingRef.current);
    if (pinnedRef.current) ro.observe(pinnedRef.current);
    return () => ro.disconnect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [candidateKey, compactDepth, mode, updateKey, showChip, updating, showWorkspaceTab, toolSlot]);

  // Keep the LAST `visibleCount` entries of the fit ORDER in-bar (the L3-end
  // suffix plus any `dropLast` entries); the rest (L1-end prefix) overflow.
  // Surviving buttons keep their screen positions — dropping L1 leftward never
  // shifts the L2/L3 tail, and a surviving `dropLast` entry stays in its slot. Menu rows list the
  // menuOnly entries (260731-oiho) plus the overflowed controls in pyramid order
  // (registry order = L1 → L2 → L3): deriving the overflow list by filtering the
  // FULL candidate list against the visible set keeps registry order for free.
  const splitAt = fitOrder.length - visibleCount;
  const visibleIds = new Set(fitOrder.slice(splitAt).map((e) => e.id));
  const visibleItems = fitCandidates.filter((e) => visibleIds.has(e.id));
  const overflowItems = candidates.filter((e) => !visibleIds.has(e.id) && !e.pinned);
  const overflowRows: OverflowMenuRow[] = overflowItems
    .map((e) => ({ id: e.id, group: e.menuGroup, node: e.menuRender() }))
    .filter((r) => r.node != null);
  // One entry's bar slot, shared by the visible row and both probe rows so the
  // measured widths are the widths that render. `rung` picks the entry's
  // compact form for that rung when it has one (an entry with fewer forms
  // stays on its last); `empty` renders no content (a compact probe row's
  // placeholder for entries without compact forms, keeping every probe row
  // index-aligned).
  const barSlot = (
    e: RegistryEntry,
    o: { rung: number; divider: boolean; probe?: boolean; empty?: boolean },
  ) => {
    const forms = e.compactBarRenders;
    const render = o.rung > 0 && forms?.length ? forms[Math.min(o.rung, forms.length) - 1] : e.barRender;
    return (
    <span key={e.id} className="flex items-center shrink-0 gap-3">
      {!o.empty && render(o.probe)}
      {!o.empty && e.dividerAfter && o.divider && (
        <span
          aria-hidden="true"
          data-testid={o.probe ? undefined : `${e.id}-divider`}
          className="w-px h-4 bg-border"
        />
      )}
    </span>
    );
  };
  // True when the undismissed chip's entry is currently overflowed into the
  // menu — drives the chevron attention badge, and is one of the menu's two
  // update-surface derivations (the other, dismissed-pending, is computed
  // inside TopBarOverflowMenu from context — 260720-ml7k).
  const updateOverflowed = (showChip || updating) && overflowItems.some((e) => e.id === "update-chip");

  return (
    // pt guard: viewport-fit=cover (safe-area work, 260724-2bmy) can expose the
    // status-bar area in standalone PWA mode, so browsers/PWA keep the
    // safe-area padding. Inside the desktop shell the padding is DROPPED: the
    // ShellTitlebarStrip already reserves the titlebar band in the SPA layout,
    // and macOS hidden-titlebar windows can report that band as
    // safe-area-inset-top — keeping the class would reserve the band twice
    // (260805-9hn1). isShell() is read once per render: the preload injects
    // window.runkitShell before any SPA script runs, so it is stable for the
    // page's lifetime.
    <>
      <header
        role={twoRowDesktop && !isShell() ? "presentation" : undefined}
        className={`relative px-3 ${isShell() ? "" : "pt-[env(safe-area-inset-top)]"} ${showWorkspaceTab || twoRowDesktop ? "" : "border-b-[3px] border-border"}`}
        // While the head shows, shift Row 2 content right of the content
        // column's left edge (`sidebarHeadWidth`). Two-row seamless chrome uses
        // +6px to align with the tile header's px-1.5 icon axis; standalone
        // single-row mode keeps +12px (`px-3`). Hidden: no inline padding.
        style={headShown ? { paddingLeft: sidebarHeadWidth + (twoRowDesktop ? 6 : 12) } : undefined}
      >
        <QuakeLauncherFocusCapture />
        {twoRowDesktop && (
          <BarControls slot={leftSlot}>
            <TipGroup>
              <div className="flex items-center gap-1.5 shrink-0">
                {hasSidebar && (
                  <Tip label="Toggle sidebar" kbd={sidebarChord}>
                    <button
                      ref={clusterToggleRef}
                      onClick={handleClusterToggle}
                      aria-label="Toggle navigation"
                      className={`relative ${controlClass({ variant: "icon", rest: "border-border hover:border-text-secondary text-text-primary" })}`}
                    >
                      <HamburgerIcon isOpen={hamburgerOpen} />
                      <ModifierHintBadge label={sidebarHint} />
                    </button>
                  </Tip>
                )}
                <HistoryNav alwaysShow />
              </div>
            </TipGroup>
          </BarControls>
        )}
        {headShown && (
          <SidebarHead
            width={sidebarHeadWidth}
            mode={mode}
            onToggleSidebar={handleHeadToggle}
            hamburgerOpen={hamburgerOpen}
            brandSweep={brandSweep}
            toggleRef={headToggleRef}
            twoRowDesktop={twoRowDesktop}
            targetServer={server}
          />
        )}
        <div className={showWorkspaceTab
          ? "flex h-[36px] min-w-0 items-center gap-[18px] [&>div:empty]:hidden"
          : twoRowDesktop
            ? "grid h-[36px] grid-cols-[1fr_auto_1fr] items-center gap-2"
            : "grid grid-cols-[auto_auto_minmax(0,1fr)] sm:grid-cols-[1fr_auto_1fr] items-center gap-2 py-2"}>
          <TipGroup>
          <div className="flex items-center gap-1.5 min-w-0">
            {!twoRowDesktop && hasSidebar && !headShown && (
              <Tip label="Toggle sidebar" kbd={sidebarChord}>
                <button
                  ref={clusterToggleRef}
                  onClick={handleClusterToggle}
                  aria-label="Toggle navigation"
                  className={controlClass({ variant: "icon", rest: "border-border hover:border-text-secondary text-text-primary" })}
                >
                  <HamburgerIcon isOpen={hamburgerOpen} />
                </button>
              </Tip>
            )}

            {twoRowDesktop && !headShown && (
              <Tip label="Host">
                <a
                  href="/"
                  aria-label="HexoKit home"
                  className="rk-brand-glitch inline-flex shrink-0 items-center gap-1.5 rounded px-1 py-0.5 text-text-secondary hover:bg-bg-card hover:text-text-primary transition-colors"
                  onMouseEnter={brandSweep.onMouseEnter}
                >
                  <LogoSpinner size={18} loading={false} svgRef={brandSweep.svgRef} />
                  {mode === "host" && (
                    <>
                      <span className="text-xs font-bold tracking-wide">HexoKit</span>
                      <GridBrandBadge />
                    </>
                  )}
                </a>
              </Tip>
            )}

            {/* Head-less fallback for the New control (legacy single-row desktop mode only). */}
            {fallbackSplitShown && (
              mode === "workspace" ? (
                <WorkspaceNewButton hasWorkspace={Boolean(server)} iconOnly />
              ) : (
                <NewSplitButton mode={mode} iconOnly />
              )
            )}

            {!twoRowDesktop && !showWorkspaceTab && <HistoryNav />}

            {!showWorkspaceTab && <nav
              aria-label="Breadcrumb"
              className={`flex items-center gap-1.5 text-sm overflow-hidden flex-1 ${headShown ? "min-w-0" : fallbackSplitShown ? "sm:min-w-[96px]" : "sm:min-w-[150px]"}`}
            >
              {!headShown && !twoRowDesktop && (
              <span className="hidden sm:contents">
              <Tip label="Host">
              <a
                href="/"
                aria-label="HexoKit home"
                className={`gap-2 shrink-0 rk-brand-glitch ${LINK_CRUMB_CLASS}`}
                onMouseEnter={brandSweep.onMouseEnter}
              >
                <LogoSpinner size={20} loading={false} svgRef={brandSweep.svgRef} />
                <span className="text-xs [text-decoration:inherit]">HexoKit</span>
                <GridBrandBadge />
              </a>
              </Tip>
              </span>
              )}
            </nav>}
          </div>
          </TipGroup>

          {showWorkspaceTab ? (
            <TipGroup>
              <WorkspaceTabHeading
                title={windowName}
                server={server}
                connected={terminalToolbar?.connected ?? true}
              />
            </TipGroup>
          ) : (
          <div className="flex items-center justify-start sm:justify-center">
            <TipGroup>
            <div
              className="flex items-center justify-start min-w-0 sm:min-w-[28ch]"
            >
              {mode === "workspace" && windowName && (
                <WorkspaceTabHeading
                  title={windowName}
                  server={server}
                  connected={terminalToolbar?.connected ?? true}
                  mobile
                />
              )}

              {mode === "workspace" && !windowName && (
                server ? (
                  <PageHeadingDisplay
                    prefix={WORKSPACE_PREFIX}
                    name={sessionName || server}
                    ariaLabel={`Workspace ${sessionName || server}`}
                  />
                ) : (
                  <PageHeadingDisplay
                    prefix=""
                    name="Workspace"
                    solo
                    ariaLabel="Workspace"
                  />
                )
              )}

              {mode === "plan" && (planName || planId) && (
                <PageHeadingDisplay
                  prefix={PLAN_PREFIX}
                  name={planName || planId || ""}
                  ariaLabel={`Plan ${planName || planId || ""}`}
                />
              )}

              {mode === "host" && (
                <PageHeadingDisplay
                  prefix=""
                  name={HOST_SOLO}
                  solo
                  ariaLabel="Host"
                />
              )}
            </div>
            </TipGroup>
          </div>
          )}

          {paneActions && <div className="flex shrink-0 items-center gap-2.5">{paneActions}</div>}
          <BarControls slot={twoRowDesktop || showWorkspaceTab ? toolSlot : undefined}>
          <TipGroup>
          <div
            ref={rightCellRef}
            data-testid="top-bar-right"
            className="flex w-full items-center justify-end gap-3 text-xs text-text-secondary min-w-0"
          >
            {pinnedItems.length > 0 && (
              <div ref={pinnedRef} className="flex items-center gap-3 shrink-0">
                {pinnedItems.map((e) => (
                  <span key={e.id} className="flex items-center shrink-0">
                    {e.barRender()}
                  </span>
                ))}
              </div>
            )}

            {visibleItems.map((e, i) =>
              barSlot(e, { rung, divider: i < visibleItems.length - 1 }),
            )}

            {/* Hidden measurement probe — renders every FIT candidate's bar form
                (menuOnly entries are excluded, 260722-n2n4 — the probe's children
                must stay index-aligned with the widths array the fit reads) so we
                always know each real width (never hardcoded), regardless of how
                many are currently visible. It is `inert` (React 19) + `aria-hidden`
                + off-screen (`absolute`, off the left edge): invisible, untabbable,
                and non-interactive, so the duplicated controls can never receive
                focus/clicks or open a popover — they exist purely to be measured
                and never affect the visible row's layout. The duplication is a
                deliberate trade-off for measuring true widths without a magic
                constant; the controls are cheap and read-only on mount. */}
            <div
              ref={probeRef}
              aria-hidden="true"
              inert
              className="absolute -left-[9999px] top-0 flex items-center gap-3 pointer-events-none"
            >
              {fitOrder.map((e) => barSlot(e, { rung: 0, divider: true, probe: true }))}
            </div>
            {/* Compact-form probes — same contract as the row above: one row per
                compact rung, one span per fit-order entry so every row stays
                index-aligned. */}
            <div
              ref={compactProbeRef}
              aria-hidden="true"
              inert
              className="absolute -left-[9999px] top-0 flex flex-col pointer-events-none"
            >
              {Array.from({ length: compactDepth }, (_, r) => (
                <div key={r} className="flex items-center gap-3">
                  {fitOrder.map((e) =>
                    barSlot(e, { rung: r + 1, divider: true, probe: true, empty: !e.compactBarRenders }),
                  )}
                </div>
              ))}
            </div>

            {/* Trailing exempt block — the always-present overflow chevron/menu,
                the right-most element in every mode (the connection dot moved to
                the sidebar footer, 260724-6j1v). Its measured width is reserved
                before fitting. */}
            <div ref={trailingRef} className="flex items-center gap-3 shrink-0">
              <TopBarOverflowMenu rows={overflowRows} updateOverflowed={updateOverflowed} verticalTrigger={!isMobile} />
            </div>
          </div>
          </TipGroup>
          </BarControls>
        </div>
      </header>
      {restartOpen && <RestartDialog onClose={() => setRestartOpen(false)} />}
    </>
  );
}

// Keep the fit probes, menu and buttons together when the machine strip
// owns the controls. A null slot is waiting for the strip ref to attach.
function BarControls({ slot, children }: { slot?: HTMLDivElement | null; children: ReactNode }) {
  if (slot === undefined) return children;
  return slot && createPortal(children, slot);
}

// Boot-sweep tuning (change 260704-pr0p, extending the 260703-5ilm decode).
// One inverse-video cursor sweeps the whole heading string (prefix + space +
// name) at ~28ms/cell, with a ~140ms hover-intent delay so cursor transit
// across the bar toward the right-side buttons doesn't replay it.
const DECODE_FRAME_MS = 28;
const DECODE_HOVER_INTENT_MS = 140;
const DECODE_GLYPHS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_/";

function randomGlyph(): string {
  return DECODE_GLYPHS[Math.floor(Math.random() * DECODE_GLYPHS.length)];
}

// A boot-sweep cell: `kind` fixes its resting styling (prefix vs name vs the
// separating space vs a solo type word); `phase` is its live sweep state.
type SweepKind = "pfx" | "sp" | "nm" | "solo";
type SweepPhase = "rest" | "resolved" | "cursor" | "ahead";
type SweepCell = { ch: string; kind: SweepKind; phase: SweepPhase };

/**
 * Build the resting cell list for a heading. Terminal/server/plan headings pass
 * a `prefix` (e.g. `Tab:`) + `name`; host passes `solo` alone (no
 * prefix, no instance name — just the type word).
 *
 * The separating space is its own `sp` cell so the cursor visibly crosses it
 * between the prefix and the name (matching the reviewed demo).
 */
function buildCells(
  prefix: string,
  name: string,
  solo: boolean,
): SweepCell[] {
  if (solo) {
    return Array.from(name).map((ch) => ({ ch, kind: "solo", phase: "rest" }));
  }
  const cells: SweepCell[] = [];
  for (const ch of prefix) cells.push({ ch, kind: "pfx", phase: "rest" });
  cells.push({ ch: " ", kind: "sp", phase: "rest" });
  for (const ch of name) cells.push({ ch, kind: "nm", phase: "rest" });
  return cells;
}

/**
 * The one continuous "boot sweep": a single inverse-video accent-green block
 * cursor sweeps prefix + space + name left-to-right at `DECODE_FRAME_MS`/cell
 * (change 260704-pr0p). Over PREFIX cells it behaves like TypedLabel — cells
 * ahead of the cursor are dim (`rk-typed-off`), the cursor cell shows the real
 * char in inverse video (`rk-typed-cursor`), resolved cells settle to
 * secondary. Once the cursor crosses into the NAME, unresolved name cells churn
 * random `DECODE_GLYPHS` in accent-green each frame (spaces preserved) until
 * the cursor locks each to its true char; resolved name cells settle to
 * semibold primary. The Host page's solo word runs the typed sweep alone.
 *
 * Returns the live cell array (for per-cell rendering), a `scrambling` flag,
 * and imperative controls. Reduced motion is JS-gated (`prefersReducedMotion`):
 * the sweep never starts and the rest state IS the reduced state.
 */
function useBootSweep(prefix: string, name: string, solo: boolean) {
  const rest = () => buildCells(prefix, name, solo);
  const [cells, setCells] = useState<SweepCell[]>(rest);
  const [scrambling, setScrambling] = useState(false);
  const frameTimerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const hoverTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const stop = useCallback(() => {
    if (frameTimerRef.current) {
      clearInterval(frameTimerRef.current);
      frameTimerRef.current = null;
    }
    if (hoverTimerRef.current) {
      clearTimeout(hoverTimerRef.current);
      hoverTimerRef.current = null;
    }
    setScrambling(false);
  }, []);

  // Snap every cell back to its true char + resting styling.
  const resolve = useCallback(() => {
    stop();
    setCells(rest());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [prefix, name, solo, stop]);

  const play = useCallback(() => {
    stop();
    const base = rest();
    if (prefersReducedMotion() || base.length === 0) {
      setCells(base);
      return;
    }
    setScrambling(true);
    let cur = 0;
    const n = base.length;
    const tick = () => {
      if (cur > n) {
        setCells(base);
        stop();
        return;
      }
      const next = base.map((c, i): SweepCell => {
        if (i < cur) return { ...c, phase: "resolved" };
        if (i === cur) return { ...c, phase: "cursor" };
        // Ahead of the cursor: name cells churn a glyph (space preserved);
        // prefix/solo/space cells just dim.
        if (c.kind === "nm") {
          return { ...c, ch: c.ch === " " ? " " : randomGlyph(), phase: "ahead" };
        }
        return { ...c, phase: "ahead" };
      });
      setCells(next);
      cur += 1;
    };
    tick();
    frameTimerRef.current = setInterval(tick, DECODE_FRAME_MS);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [prefix, name, solo, stop]);

  // Deferred (hover-intent) start: `DECODE_HOVER_INTENT_MS` before the sweep,
  // so cursor transit toward the right-side buttons doesn't replay it.
  const playDeferred = useCallback(() => {
    if (prefersReducedMotion()) return;
    stop();
    hoverTimerRef.current = setTimeout(play, DECODE_HOVER_INTENT_MS);
  }, [play, stop]);

  useEffect(() => () => stop(), [stop]);

  return { cells, scrambling, play, playDeferred, resolve, stop };
}

// Per-cell REST styling by kind. Resolved cells (and cells rendered at rest)
// settle to THESE classes as the cursor passes — NOT to a container-wide color.
// This is the fix for the "resolved cells stay accent-green" defect (change
// 260704-pr0p rework): the heading containers no longer flip `text-accent-green`
// for the whole scramble, so each resolved cell must name its own rest color —
// prefix/space → `text-text-secondary`, name/solo → semibold `text-text-primary`.
// Only the churn (`ahead` name) glyphs and the single cursor cell are green.
function restCellClass(kind: SweepKind): string {
  return kind === "nm" || kind === "solo"
    ? "font-semibold text-text-primary"
    : "text-text-secondary";
}

/**
 * Renders a boot-sweep cell list. At REST (no active sweep) it emits plain text
 * inside a single `whitespace-pre` span so the accessible name stays clean and
 * stable; while sweeping it emits per-cell spans carrying the frame-state
 * classes. Decorative during animation — the spans are `aria-hidden` so churn
 * glyphs never reach a screen reader.
 *
 * Cell-state → styling: the single `cursor` cell is inverse video
 * (`rk-typed-cursor`); an `ahead` cell is a dim prefix glyph (`rk-typed-off`) or
 * an accent-green name churn glyph; a `resolved` (already-swept) cell settles to
 * its per-kind REST class (`restCellClass`), so the left-to-right two-tone
 * reveal is visible instead of a uniform green flash.
 */
function SweepCells({
  cells,
  scrambling,
}: {
  cells: SweepCell[];
  scrambling: boolean;
}) {
  if (!scrambling) {
    return <>{cells.map((c) => c.ch).join("")}</>;
  }
  return (
    <span aria-hidden="true" className="whitespace-pre">
      {cells.map((c, k) => {
        let cls: string;
        if (c.phase === "cursor") cls = "rk-typed-cursor";
        else if (c.phase === "ahead")
          cls = c.kind === "nm" ? "text-accent-green" : "rk-typed-off";
        // resolved (already swept) — settle to the cell's own rest color so it
        // does NOT inherit any transient container color.
        else cls = restCellClass(c.kind);
        return (
          <span key={k} className={cls}>
            {c.ch}
          </span>
        );
      })}
    </span>
  );
}

// Page-type prefix words for the universal center heading (change 260704-pr0p,
// title-case per the reviewed demo — supersedes PageHeading's lowercase idiom).
//
// The terminal-route prefix is a STATIC `Tab:` in every lens (change
// 260714-uco1 — a deliberate reversal of window-views spec R4's "the center
// page heading follows the lens"). The heading identifies the WINDOW (the
// substrate); which lens you look through is shown by the tile content, not
// the heading (per docs/specs/window-views.md "rows are substrates, views are
// lenses"). This also fixes the anchor jumping on lens switches — the prefix
// width no longer changes with the lens. The retired lens-following
// `terminalHeadingPrefix()` + `WEB_PREFIX`/`CHAT_PREFIX` were removed with it.
const PLAN_PREFIX = "Plan:";
const WORKSPACE_PREFIX = "Workspace:";
const HOST_SOLO = "Host";

/**
 * Split a boot-sweep cell list into its prefix portion (the `pfx`/`sp` cells)
 * and its name portion (the `nm` cells), so a heading can render the static
 * prefix span and the name in separate DOM containers while ONE cursor sweeps
 * across both. The `sp` separating space rides with the prefix portion so the
 * cursor visibly crosses it before entering the name.
 */
function splitSweepCells(cells: SweepCell[]): {
  prefix: SweepCell[];
  name: SweepCell[];
} {
  const prefix = cells.filter((c) => c.kind === "pfx" || c.kind === "sp");
  const name = cells.filter((c) => c.kind === "nm");
  return { prefix, name };
}

/**
 * The static page-type prefix span — a sibling OUTSIDE the rename button/input
 * so clicking it never starts an edit and it can hide independently below `sm`.
 * Its CONTENT is driven by the shared boot sweep (the one cursor crosses it into
 * the name), but structurally it is decorative: the accessible heading name is
 * carried by the name element's own label, so the prefix carries no role.
 */
function HeadingPrefix({
  cells,
  scrambling,
}: {
  cells: SweepCell[];
  scrambling: boolean;
}) {
  // -mr-1: the sweep's `sp` separator cell is a full
  // monospace space (1ch ≈ 8px at text-sm) — noticeably wider than a natural
  // `label: value` gap next to the semibold name. Pulling the following name
  // element back 4px tightens the separator to ~half a space while the cursor
  // still visibly crosses the real space cell (N4: the cell, not a flex gap,
  // owns the separation — do not swap it for a margin/gap on the name).
  // The wide-desktop rung (≥ lg) renders the compact heading — the page-type
  // prefix span hides there too, extending the below-`sm` hiding, so the
  // freed width goes to the breadcrumbs (rename and ▾ untouched).
  return (
    <span className="hidden sm:inline lg:hidden text-sm text-text-secondary whitespace-pre shrink-0 -mr-1">
      <SweepCells cells={cells} scrambling={scrambling} />
    </span>
  );
}


/**
 * Display-only universal center heading for board / server / host (change
 * 260704-pr0p). Renders the same boot sweep as `WindowHeading` but with NO
 * rename affordance (board has no rename API; the server/board name is
 * display-only). Two shapes:
 *  - prefixed: a static `PageType:` sibling span + the boot-swept name
 *    (`Board: <board>`, `tmux Server: <server>`).
 *  - solo: just the type word swept alone (`Host`) — no prefix, no name; it
 *    is the leaf/name-equivalent, so it stays visible at all breakpoints and
 *    renders primary-medium (PageHeading's solo rule).
 *
 * Hover replays the sweep behind the 140ms intent delay; mouseleave resolves to
 * rest; the sweep plays once on MOUNT and once on every later name change;
 * reduced motion skips the sweep entirely. Not remounted per route so a name
 * change replays instead of a fresh mount re-seeding the prev-name ref.
 *
 * A11y: the identity carries a STABLE `aria-label` (the churn glyphs are
 * `aria-hidden` inside SweepCells). The label sits on a `role="group"` wrapper
 * — `aria-label` is prohibited on the implicit `role="generic"` of a bare
 * `<span>`/`<div>` (ARIA 1.2), and `group` names the prefix+name as one
 * identity atom WITHOUT introducing a document-outline heading (intake
 * assumption #18: no `<h1>`/heading is added to the top bar).
 */
function PageHeadingDisplay({
  prefix,
  name,
  solo = false,
  ariaLabel,
}: {
  prefix: string;
  name: string;
  solo?: boolean;
  ariaLabel: string;
}) {
  const sweep = useBootSweep(prefix, name, solo);
  // Seeded `null` so the name-effect fires ONCE on mount — the mount /
  // route-transition replay leg (260704-pr0p rework M1). Headings remount
  // across page types, so without this leg navigating between page types never
  // animated. Mount sets `prevNameRef` to the real name, so only a genuine
  // later name change replays (no mount double-play).
  const prevNameRef = useRef<string | null>(null);

  useEffect(() => {
    if (name !== prevNameRef.current) {
      prevNameRef.current = name;
      sweep.play();
    }
  }, [name, sweep]);

  if (solo) {
    return (
      <span
        role="group"
        aria-label={ariaLabel}
        onMouseEnter={sweep.playDeferred}
        onMouseLeave={sweep.resolve}
        // Container keeps its REST color throughout the sweep; the green lives
        // only on the per-cell cursor span (SweepCells), so the solo word
        // settles to `text-text-primary` cell-by-cell rather than flashing
        // accent-green as a whole (260704-pr0p rework M2).
        className="text-sm font-medium text-text-primary inline-flex items-center coarse:min-h-[30px] whitespace-pre"
      >
        <SweepCells cells={sweep.cells} scrambling={sweep.scrambling} />
      </span>
    );
  }

  const { prefix: prefixCells, name: nameCells } = splitSweepCells(sweep.cells);
  return (
    // role="group" + aria-label: see the component doc comment (ARIA-valid
    // naming without a heading). No flex `gap`: the single prefix↔name
    // separator is the sweep's own `sp` space cell (N4 — a `gap-1` on top of it
    // double-spaced them).
    <span
      role="group"
      aria-label={ariaLabel}
      onMouseEnter={sweep.playDeferred}
      onMouseLeave={sweep.resolve}
      className="inline-flex items-center min-w-0 coarse:min-h-[30px]"
    >
      <HeadingPrefix cells={prefixCells} scrambling={sweep.scrambling} />
      {/* Name keeps its REST color throughout the sweep (green lives only on
          the per-cell churn/cursor spans) so resolved cells settle to
          `text-text-primary` as the cursor passes (260704-pr0p rework M2). */}
      <span className="max-w-[16ch] sm:max-w-[28ch] text-sm font-semibold text-text-primary truncate">
        <SweepCells cells={nameCells} scrambling={sweep.scrambling} />
      </span>
    </span>
  );
}

/**
 * Grid workspace Row 2 (desktop) and single-row (mobile) tab heading with
 * zero-shift inline rename. Pinned status dot stays outside the button<->input
 * swap so clicking rename never shifts horizontal layout; commits emit
 * `grid-tab:rename` so `GridWorkspacePage` updates the tab without extending
 * `TopBarSlot`.
 */
function WorkspaceTabHeading({
  title,
  server,
  connected,
  mobile = false,
}: {
  title: string;
  server: string;
  connected: boolean;
  mobile?: boolean;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(title);
  const inputRef = useRef<HTMLInputElement>(null);
  const editingRef = useRef(editing);
  editingRef.current = editing;
  const keyHandledRef = useRef(false);
  const prevTitleRef = useRef(title);
  const prevServerRef = useRef(server);

  useEffect(() => {
    if (title !== prevTitleRef.current || server !== prevServerRef.current) {
      prevTitleRef.current = title;
      prevServerRef.current = server;
      setDraft(title);
      if (editingRef.current) {
        setEditing(false);
      }
    }
  }, [title, server]);

  const startEdit = useCallback(() => {
    setDraft(title);
    keyHandledRef.current = false;
    setEditing(true);
  }, [title]);

  const cancel = useCallback(() => {
    setEditing(false);
    setDraft(title);
  }, [title]);

  useEffect(() => {
    document.addEventListener("window-heading:rename", startEdit);
    document.addEventListener("window-heading:cancel-rename", cancel);
    return () => {
      document.removeEventListener("window-heading:rename", startEdit);
      document.removeEventListener("window-heading:cancel-rename", cancel);
    };
  }, [startEdit, cancel]);

  useEffect(() => {
    if (editing) {
      inputRef.current?.focus();
      inputRef.current?.select();
    }
  }, [editing]);

  const commit = useCallback(() => {
    const trimmed = draft.trim();
    setEditing(false);
    if (!trimmed || trimmed === title) {
      setDraft(title);
      return;
    }
    document.dispatchEvent(
      new CustomEvent("grid-tab:rename", { detail: { title: trimmed } }),
    );
  }, [draft, title]);

  const handleInputBlur = useCallback(() => {
    if (keyHandledRef.current) {
      keyHandledRef.current = false;
      return;
    }
    commit();
  }, [commit]);

  const handleInputKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLInputElement>) => {
      if (e.key === "Enter") {
        e.preventDefault();
        keyHandledRef.current = true;
        commit();
      } else if (e.key === "Escape") {
        e.preventDefault();
        keyHandledRef.current = true;
        cancel();
      }
    },
    [commit, cancel],
  );

  const dot = (
    <span
      data-testid="workspace-tab-status-dot"
      aria-hidden="true"
      className={`inline-block h-2 w-2 shrink-0 rounded-full ${
        connected ? "bg-accent-green" : "bg-text-secondary"
      }`}
    />
  );

  if (mobile) {
    return (
      <span
        role="group"
        aria-label={`Tab: ${title}`}
        data-testid="workspace-tab-heading"
        className="inline-flex items-center gap-[7px] min-w-0"
      >
        {dot}
        {editing ? (
          <input
            ref={inputRef}
            type="text"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onBlur={handleInputBlur}
            onKeyDown={handleInputKeyDown}
            aria-label="Tab name"
            style={{ width: `${Math.max(draft.length + 1, 3)}ch` }}
            className="bg-transparent text-left text-sm font-semibold text-text-primary outline-none border-b border-accent-green min-w-0 coarse:min-h-[30px]"
          />
        ) : (
          <button
            type="button"
            onClick={startEdit}
            aria-label={`Rename tab ${title}`}
            className="max-w-[16ch] sm:max-w-[28ch] text-sm font-semibold text-text-primary inline-flex items-center coarse:min-h-[30px] text-left"
          >
            <span className="min-w-0 truncate">{title}</span>
          </button>
        )}
      </span>
    );
  }

  return (
    <div
      role="group"
      aria-label={`Tab: ${title}`}
      data-testid="workspace-tab-heading"
      className="rk-terminal-heading flex min-w-0 flex-1 items-center gap-[14px] font-mono text-[13px] leading-[18px] text-text-primary"
    >
      <div className="inline-flex h-[30px] min-w-0 shrink items-center gap-[7px]">
        {dot}
        {editing ? (
          <input
            ref={inputRef}
            type="text"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onBlur={handleInputBlur}
            onKeyDown={handleInputKeyDown}
            aria-label="Tab name"
            style={{ width: `${Math.max(draft.length + 1, 3)}ch` }}
            className="min-w-0 border-b border-accent-green bg-transparent px-0 py-0 text-left font-mono text-[13px] font-semibold leading-[18px] text-text-primary outline-none"
          />
        ) : (
          <Tip label="Click to rename">
            <button
              type="button"
              onClick={startEdit}
              aria-label={`Rename tab ${title}`}
              className="inline-flex min-w-0 max-w-[28ch] items-center rounded-t border-b border-transparent px-0 py-0 text-left font-mono text-[13px] font-semibold leading-[18px] text-text-primary hover:bg-bg-card"
            >
              <span className="truncate">{title}</span>
            </button>
          </Tip>
        )}
      </div>
    </div>
  );
}

/**
 * Grid workspace Row 1 creation chip (`+ Tab` with dropdown for other surface
 * tab kinds, or `+ Workspace` on bare `/workspace`), styled with the same
 * accent-green chip tokens as `NewSplitButton`.
 */
function WorkspaceNewButton({
  hasWorkspace,
  iconOnly = false,
}: {
  hasWorkspace: boolean;
  iconOnly?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const caretRef = useRef<HTMLButtonElement>(null);
  const { getAllActions } = usePaletteActionsApi();
  useOccludes("transient", open);

  useEffect(() => {
    if (!open) return;
    function handleClick(e: MouseEvent) {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    }
    function handleKey(e: KeyboardEvent) {
      if (e.key === "Escape") {
        e.stopPropagation();
        setOpen(false);
        caretRef.current?.focus();
      }
    }
    document.addEventListener("mousedown", handleClick);
    document.addEventListener("keydown", handleKey, { capture: true });
    return () => {
      document.removeEventListener("mousedown", handleClick);
      document.removeEventListener("keydown", handleKey, { capture: true });
    };
  }, [open]);

  const run = (actionId: string) => {
    setOpen(false);
    const action = getAllActions().find((a) => a.id === actionId);
    if (action && !action.disabled) action.onSelect();
  };

  if (!hasWorkspace) {
    return (
      <Tip label="New Grid workspace">
        <button
          type="button"
          data-testid="workspace-new-workspace"
          aria-label="New workspace"
          onClick={() => run("grid:new-workspace")}
          className="relative rk-glint px-2 text-xs font-mono inline-flex items-center justify-center gap-1 h-[28px] coarse:h-[40px] rounded border border-accent-green bg-accent-green/10 text-accent-green transition-colors hover:bg-accent-green/15 whitespace-nowrap"
        >
          {iconOnly ? "+" : "+ Workspace"}
        </button>
      </Tip>
    );
  }

  return (
    <div
      ref={containerRef}
      className="relative inline-flex items-center shrink-0"
      data-testid="workspace-new-split"
    >
      <span className="inline-flex items-stretch rounded border border-accent-green bg-accent-green/10 text-accent-green overflow-hidden h-[28px] coarse:h-[40px]">
        <Tip label="New terminal tab" kbd="Alt+N">
          <button
            type="button"
            data-testid="workspace-new-tab"
            aria-label="New tab"
            onClick={() => run("grid:new-tab-terminal")}
            className={`rk-glint ${iconOnly ? "px-1.5" : "px-2"} text-xs font-mono inline-flex items-center justify-center gap-1 whitespace-nowrap transition-colors hover:bg-accent-green/15`}
          >
            {iconOnly ? "+" : "+ Tab"}
          </button>
        </Tip>
        <Tip label={open ? undefined : "More creation options"}>
          <button
            ref={caretRef}
            type="button"
            data-testid="workspace-new-caret"
            aria-haspopup="menu"
            aria-expanded={open}
            aria-label="More new tab options"
            onClick={() => setOpen((v) => !v)}
            className={`rk-glint px-1 border-l border-accent-green/40 inline-flex items-center justify-center transition-colors hover:bg-accent-green/15 ${open ? "bg-accent-green/20" : ""}`}
          >
            <svg
              width="10"
              height="10"
              viewBox="0 0 10 10"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <polyline points="2,3.5 5,6.5 8,3.5" />
            </svg>
          </button>
        </Tip>
      </span>
      {open && (
        <div
          role="menu"
          aria-label="New workspace or tab"
          data-testid="workspace-new-menu"
          className={`absolute top-full right-0 mt-1 min-w-[200px] ${POPOVER_SHELL}`}
        >
          <button
            type="button"
            role="menuitem"
            onClick={() => run("grid:new-tab-terminal")}
            className={controlClass({ variant: "menu-row" })}
          >
            <span>New Terminal Tab</span>
            <kbd aria-hidden="true" className={MENU_ROW_KBD_CLASS}>Alt+N</kbd>
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => run("grid:new-tab-webview")}
            className={controlClass({ variant: "menu-row" })}
          >
            <span>New Webview Tab</span>
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => run("grid:new-tab-vscode")}
            className={controlClass({ variant: "menu-row" })}
          >
            <span>New VS Code Tab</span>
          </button>
          <button
            type="button"
            role="menuitem"
            onClick={() => run("grid:new-tab-gui")}
            className={controlClass({ variant: "menu-row" })}
          >
            <span>New GUI Tab</span>
          </button>
          <div aria-hidden="true" className="my-1 border-t border-border" />
          <button
            type="button"
            role="menuitem"
            onClick={() => run("grid:new-workspace")}
            className={controlClass({ variant: "menu-row" })}
          >
            <span>New Workspace…</span>
          </button>
        </div>
      )}
    </div>
  );
}

// ThemeToggle, HelpLink, and NotificationControl LEFT this file in 260724-6j1v
// (theme + help chrome moved to the sidebar footer, notifications folded into
// the settings dialog); the footer actions then relocated HERE in 260812-d1at —
// Settings as a right-cluster gear chip, Help/Keyboard/Theme as chevron-menu
// App-section rows. The shared definitions (HELP_URL, NOTIFICATIONS_HELP_URL,
// the theme/help SVGs) live in `components/global-chrome.tsx`.


/**
 * Best-effort hard reload, Chrome Shift+reload style: a `cache: "reload"`
 * fetch of the current document forces a network round-trip that overwrites
 * the HTTP cache entry, so the follow-up `location.reload()` serves the fresh
 * copy (hashed Vite assets self-bust; the document is the only cacheable
 * stale-able resource). `location.reload(true)` is not an option — the
 * forceGet flag is dead in modern browsers. Reloads regardless of fetch
 * outcome: a force-refresh must never be blocked by a failing network — so the
 * fetch races a short timeout (`fetch` can hang indefinitely on a stalled
 * socket that never resolves *or* rejects, and `.catch` alone would not cover
 * that), and `reload()` fires exactly once whichever settles first.
 */
export function forceReload() {
  const FORCE_RELOAD_TIMEOUT_MS = 3000;
  let timer: ReturnType<typeof setTimeout>;
  Promise.race([
    fetch(window.location.href, { cache: "reload" }).catch(() => {}),
    new Promise((resolve) => {
      timer = setTimeout(resolve, FORCE_RELOAD_TIMEOUT_MS);
    }),
  ]).finally(() => {
    clearTimeout(timer);
    window.location.reload();
  });
}



function RefreshButton({ onRefresh }: { onRefresh?: () => void }) {
  const label = onRefresh ? "Refresh plan" : "Refresh page";
  return (
    // The old "(Shift+click: force reload)" parenthetical becomes the tip's
    // dim modifier note (the intake's canonical label + note example).
    <Tip label={label} note="⇧click: force">
    <button
      type="button"
      onClick={(e) => {
        if (e.shiftKey) {
          forceReload();
        } else if (onRefresh) {
          onRefresh();
        } else {
          window.location.reload();
        }
      }}
      aria-label={label}
      className={controlClass({ variant: "icon" })}
    >
      <RefreshGlyph />
    </button>
    </Tip>
  );
}

/**
 * Top-bar update chip (L3 right cluster). Self-contained — reads the
 * update-notification state from SessionContext via `useUpdateNotification`
 * (no props threaded through TopBar). In-app
 * only: NO Web Push (update notices must not buzz phones).
 *
 * Rest: `⬆ v{latest}` with green styling + CRT-glint hover (`rk-glint`, the
 * button hover vocabulary). Clicking the chip body triggers POST /api/update and
 * enters a disabled `updating…` state; the daemon restart then drops SSE, and
 * the reconnect's differing `version` drives the reload guard (session-context).
 * A small `✕` dismisses per-version (localStorage `hexokit-update-dismissed`).
 * Renders nothing unless a qualifying, un-dismissed update is pending and the
 * daemon is not the `dev` version.
 */
function UpdateChip() {
  const { showChip, tools, singleRunKit, latest, current, isMajorUpdate, dismissUpdate } =
    useUpdateNotification();
  // Shared one-click-update behavior (updating state + watchTarget + catch/toast
  // + major confirmation intercept) with the overflow menu's version-row update
  // surface.
  const { updating, watchTarget, triggerUpdate } = useUpdateClick();

  if (!updating && (!showChip || tools.length === 0)) return null;

  // Presentation (R15): a single run-kit match keeps today's `⬆ v{latest}`
  // with the `v{current} → v{latest}` transition in the title/aria. Any other
  // single tool or multiple tools use a count form `⬆ updates (N)`, and the
  // title/aria names every per-tool transition — the button runs a SCOPED
  // update of exactly these tools, so it must say which tools move.
  // Major HexoKit upgrades switch to amber `signal-yellow` warning styling
  // and surface the session-cycling warning in both label and tooltip.
  const visibleLabel = isMajorUpdate
    ? singleRunKit
      ? `⬆ v${latest} (major)`
      : `⬆ updates (${tools.length}) · major`
    : singleRunKit
      ? `⬆ v${latest}`
      : `⬆ updates (${tools.length})`;
  const restLabel = isMajorUpdate
    ? singleRunKit && current
      ? `Major update HexoKit: v${current} → v${latest} — cycles all tmux sessions on this host`
      : `Major update (${updateChipToolSummary(tools)}) — cycles all tmux sessions on this host`
    : singleRunKit && current
      ? `Update HexoKit: v${current} → v${latest}`
      : `Update: ${updateChipToolSummary(tools)}`;
  const chipColors = isMajorUpdate
    ? "border border-signal-yellow text-signal-yellow hover:border-signal-yellow"
    : "border border-accent-green text-accent-green hover:border-accent-green";
  const tipLabel = updating ? updateWatchTipLabel(watchTarget) : restLabel;
  const ariaLabel = updating ? updateWatchAriaLabel(watchTarget) : restLabel;

  // No `hidden sm:flex` (review M2 / R14): responsive gating is 100%
  // registry-driven now — below `sm` the chip's registry entry overflows into
  // the chevron menu (its function merges into the version row) rather than
  // vanishing via `display:none`. A CSS-hidden chip would leave a 0-width probe
  // copy corrupting the fit input and render in NEITHER bar nor menu.
  return (
    <span className="flex items-center">
      <Tip label={tipLabel}>
      <button
        type="button"
        onClick={triggerUpdate}
        disabled={updating && !watchTarget}
        aria-label={ariaLabel}
        className={`flex items-center gap-1 px-1.5 rounded transition-colors text-xs disabled:opacity-60 disabled:cursor-not-allowed ${controlClass({ variant: "icon", box: "height", rest: chipColors })}`}
      >
        {updating ? (
          <>
            <LogoSpinner size={12} />
            <span>{"updating\u2026"}</span>
          </>
        ) : (
          <span>{visibleLabel}</span>
        )}
      </button>
      </Tip>
      {!updating && (
        <Tip label="Dismiss update notice">
          <button
            type="button"
            onClick={dismissUpdate}
            aria-label="Dismiss update notice"
            className={`ml-0.5 w-[16px] coarse:w-[20px] flex items-center justify-center rounded text-text-secondary hover:text-text-primary transition-colors text-xs ${controlClass({ variant: "icon", box: "height", glint: false })}`}
          >
            {"\u2715"}
          </button>
        </Tip>
      )}
    </span>
  );
}



/** Shared geometry of the menu's two zoom rows: glyph · one-line label ·
 *  trailing controls. The label never wraps (`whitespace-nowrap`) and the gap
 *  tightens on coarse pointers so the 40px touch buttons still fit the menu. */
const ZOOM_ROW_CLASS = "flex items-center gap-2 coarse:gap-1 px-2.5 py-1.5 text-xs text-text-secondary";
const ZOOM_ROW_LABEL_CLASS = "flex-1 min-w-0 whitespace-nowrap";
const ZOOM_ROW_VALUE_CLASS = "min-w-[4ch] text-center tabular-nums text-text-primary select-none";
const ZOOM_GHOST_BUTTON_REST = "border-transparent text-text-secondary hover:text-text-primary hover:border-border";

/** The row's keycap list for the read-only App zoom variants. */
function ZoomKeycaps({ chords }: { chords: readonly string[] }) {
  return (
    <>
      {chords.map((chord) => (
        <kbd key={chord} aria-hidden="true" className={MENU_ROW_KBD_CLASS}>
          {chord}
        </kbd>
      ))}
    </>
  );
}

/** Icon-only ghost cog that closes the menu and opens Settings › Appearance ›
 *  Zoom. `data-menuitem` makes the menu's click handler close the menu and puts
 *  it in the keyboard roving order. */
function ZoomSettingsButton() {
  const { openSettings } = useSettingsDialog();
  return (
    <Tip label="Zoom settings">
      <button
        type="button"
        data-menuitem
        tabIndex={-1}
        aria-label="Zoom settings"
        onClick={() => openSettings(SETTINGS_PLACES.zoom)}
        className={controlClass({ variant: "icon", glint: false, rest: ZOOM_GHOST_BUTTON_REST })}
      >
        <GearIcon size={14} />
      </button>
    </Tip>
  );
}

/** Terminal-font stepper row — one line: `Aa` glyph, `Terminal`, inline
 *  `−` / value / `+` operating on the ChromeContext terminalFontSize
 *  (TERMINAL_FONT_BOUNDS-clamped), then the zoom-settings cog. The `−`/`+`
 *  tooltips name the action and its effective chord (none on Win/Linux until
 *  bound). Reset lives in the palette, the chord and Settings. */
function TerminalFontMenuRow() {
  const { terminalFontSize } = useChromeState();
  const { increaseTerminalFont, decreaseTerminalFont } = useChromeDispatch();
  const smallerChord = useActionChord("terminal-font-decrease");
  const biggerChord = useActionChord("terminal-font-increase");
  const atMin = terminalFontSize <= TERMINAL_FONT_BOUNDS.min;
  const atMax = terminalFontSize >= TERMINAL_FONT_BOUNDS.max;
  const stepClass = controlClass({ variant: "icon", glint: false, disabled: false });
  return (
    <div role="group" aria-label="Terminal font size" className={ZOOM_ROW_CLASS}>
      <TerminalFontGlyph />
      <span className={ZOOM_ROW_LABEL_CLASS}>Terminal</span>
      <Tip label="Smaller terminal text" kbd={smallerChord}>
        <button type="button" tabIndex={-1} onClick={decreaseTerminalFont} disabled={atMin} aria-label="Decrease terminal font" className={stepClass}>
          −
        </button>
      </Tip>
      <span className={ZOOM_ROW_VALUE_CLASS} aria-label={`Terminal font size ${terminalFontSize} pixels`}>
        {terminalFontSize}px
      </span>
      <Tip label="Bigger terminal text" kbd={biggerChord}>
        <button type="button" tabIndex={-1} onClick={increaseTerminalFont} disabled={atMax} aria-label="Increase terminal font" className={stepClass}>
          +
        </button>
      </Tip>
      <ZoomSettingsButton />
    </div>
  );
}

/** App-zoom row, directly under Terminal. With the desktop bridge it is a live
 *  `−` / percent / `+` stepper over the shell's whole-window zoom; in a browser
 *  or an older desktop app it is a read-only hint naming the native zoom chords
 *  (a page cannot read or set the browser's zoom), with no dead buttons. */
function AppZoomMenuRow() {
  const zoom = useAppZoom();
  if (zoom.mode !== "live") {
    return (
      <div role="group" aria-label="App zoom" className={`${ZOOM_ROW_CLASS} text-text-secondary/70`}>
        <MagnifierPlusGlyph />
        <span className={ZOOM_ROW_LABEL_CLASS}>App zoom</span>
        {zoom.mode === "browser" && <span>browser</span>}
        <ZoomKeycaps chords={[zoom.chords.in, zoom.chords.out]} />
      </div>
    );
  }
  const stepClass = controlClass({ variant: "icon", glint: false, disabled: false });
  return (
    <div role="group" aria-label="App zoom" className={ZOOM_ROW_CLASS}>
      <MagnifierPlusGlyph />
      <span className={ZOOM_ROW_LABEL_CLASS}>App zoom</span>
      <Tip label="Zoom out" kbd={zoom.chords.out}>
        <button type="button" tabIndex={-1} onClick={() => zoom.step("out")} disabled={zoom.atMin} aria-label="Zoom out" className={stepClass}>
          −
        </button>
      </Tip>
      <span className={ZOOM_ROW_VALUE_CLASS} aria-label={zoom.percent ? `App zoom ${zoom.percent}` : "App zoom"}>
        {zoom.percent ?? "…"}
      </span>
      <Tip label="Zoom in" kbd={zoom.chords.in}>
        <button type="button" tabIndex={-1} onClick={() => zoom.step("in")} disabled={zoom.atMax} aria-label="Zoom in" className={stepClass}>
          +
        </button>
      </Tip>
      <ZoomSettingsButton />
    </div>
  );
}


/** Refresh-page row — plain click reloads, Shift+click force-reloads (same as
 *  the in-bar RefreshButton). Labeled "Refresh page" to disambiguate from the
 *  `Status: Refresh` palette action (260715-jykd), assumption #12. */
function RefreshMenuRow({ onRefresh }: { onRefresh?: () => void }) {
  const label = onRefresh ? "Refresh plan" : "Refresh page";
  return (
    <Tip label={label} note="⇧click: force">
      <button
        type="button"
        role="menuitem"
        tabIndex={-1}
        onClick={(e) => {
          if (e.shiftKey) {
            forceReload();
          } else if (onRefresh) {
            onRefresh();
          } else {
            window.location.reload();
          }
        }}
        className={controlClass({ variant: "menu-row" })}
      >
        <RefreshGlyph />
        {label}
      </button>
    </Tip>
  );
}

/** Settings gear (260812-d1at) — the sidebar footer's gear relocated to the
 *  top-bar right cluster, immediately before the overflow chevron. A toggle
 *  over the single AppLayout-mounted Settings overlay via `useSettingsDialog()`:
 *  closed → opens on General; open → closes (latched via `aria-pressed`). The
 *  `settings-open` chord toggles the same way; the palette entry and menu
 *  row stay pure openers. The LAST fit candidate, so it survives longest in-bar
 *  and degrades to the Settings menu row under width pressure. */
function WhatsNewButton({ probe = false }: { probe?: boolean }) {
  const { unreadCount, openHelp } = useAnnouncements();
  const tipLabel = unreadCount > 0 ? `What's new (${unreadCount} unread)` : "What's new";
  return (
    <Tip label={tipLabel}>
      <button
        type="button"
        onClick={openHelp}
        aria-label="What's new"
        className={`relative ${controlClass({ variant: "icon" })}`}
      >
        <SparklesGlyph />
        {unreadCount > 0 && (
          <span
            aria-hidden="true"
            data-testid={probe ? undefined : "whats-new-unread-dot"}
            className="absolute top-1 right-1 w-1.5 h-1.5 rounded-full bg-accent-green"
          />
        )}
      </button>
    </Tip>
  );
}

function SettingsGearButton() {
  const { isOpen, openSettings, closeSettings } = useSettingsDialog();
  const chord = useActionChord("settings-open");
  const settingsHint = useModifierHint("settings-open");
  return (
    <Tip label="Settings" kbd={chord}>
      <button
        type="button"
        onClick={() => (isOpen ? closeSettings() : openSettings())}
        aria-label="Open settings"
        aria-pressed={isOpen}
        className={`relative ${controlClass({ variant: "icon", pressed: isOpen })}`}
      >
        <GearIcon size={14} />
        <ModifierHintBadge label={settingsHint} />
      </button>
    </Tip>
  );
}

/** Settings row — the gear's menu fallback when the chip overflows. */
function SettingsMenuRow() {
  const { openSettings } = useSettingsDialog();
  const chord = useActionChord("settings-open");
  return (
    <button
      type="button"
      role="menuitem"
      tabIndex={-1}
      onClick={() => openSettings()}
      className={controlClass({ variant: "menu-row" })}
    >
      <GearIcon size={14} />
      <span className="flex-1">Settings</span>
      {chord && (
        <kbd aria-hidden="true" className={MENU_ROW_KBD_CLASS}>
          {chord}
        </kbd>
      )}
    </button>
  );
}
