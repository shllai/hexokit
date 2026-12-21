import {
  Children,
  cloneElement,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type FocusEvent,
  type MouseEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactElement,
  type ReactNode,
  type Ref,
  type RefObject,
} from "react";
import {
  FloatingDelayGroup,
  FloatingPortal,
  autoUpdate,
  flip,
  offset,
  shift,
  useDelayGroup,
  useDelayGroupContext,
  useDismiss,
  useFloating,
  useInteractions,
  useRole,
  type Placement,
} from "@floating-ui/react";
import { useCoarsePointer } from "@/hooks/use-coarse-pointer";

/**
 * Tier-1 tooltip system (260722-73al). `Tip` NAMES A CONTROL — a one-line
 * plain-text label plus an optional keycap chip (`kbd`) and/or dim modifier
 * note (`note`). It is NEVER interactive content: anything needing a second
 * line of state or a clickable element is tier-2 hover-card material
 * (the sidebar row flyout card, `sidebar/row-flyout-card.tsx`) — there is no
 * middle species.
 *
 * Replaces native `title=` attributes on interactive chrome controls: native
 * titles are OS-styled (they break the terminal aesthetic), slow (~1s fixed
 * delay), unstylable, and invisible to keyboard users (Constitution V —
 * keyboard-first). Wherever `Tip` lands the native `title` is REMOVED (never
 * both, or the OS bubble doubles the styled tip); `aria-label`s stay.
 *
 * Behavior contract (user-approved design session):
 * - 300ms open delay on hover; 0ms while the cluster is "warm" (a sibling tip
 *   in the same `TipGroup` closed <500ms ago) — macOS-menu sweep behavior.
 * - Opens immediately on `:focus-visible` (never on mouse-down focus).
 * - Dismisses on pointer-leave, Escape, and on activating the control (the
 *   tooltip must never sit over the click's result).
 * - Suppressed under `pointer: coarse` — the child renders unchanged; the
 *   control's `aria-label` carries the name (no long-press tooltip layer).
 * - Flips/shifts at viewport edges (the shared hover-card middleware set).
 * - Reduced motion is trivially satisfied: no fade — instant show/hide.
 *
 * API: wraps a SINGLE child element and clones it with the floating reference
 * props merged (refs via `useMergeRefs`) — no wrapper DOM node, so layouts and
 * the top-bar overflow fit's width-measurement probe are unaffected. A falsy
 * `label` renders the child untouched (mirrors the `title={cond ? x :
 * undefined}` idiom at conditional call sites).
 */

/** Hover open delay outside a warm cluster (approved: 300ms). */
export const TIP_OPEN_DELAY_MS = 300;
/** How long a cluster stays "warm" (instant open) after the last tip closes. */
export const TIP_WARM_WINDOW_MS = 500;
/** Gap between the anchor and the tip (matches the row flyout card's offset). */
const TIP_OFFSET_PX = 6;
/** Viewport padding for the shift() middleware (matches the row flyout card). */
const TIP_SHIFT_PADDING_PX = 8;
/** Shared static middleware list so TipFloating does not allocate per render. */
const TIP_MIDDLEWARE = [offset(TIP_OFFSET_PX), flip(), shift({ padding: TIP_SHIFT_PADDING_PX })];

function isFocusVisibleTarget(el: HTMLElement, fromPointer: boolean): boolean {
  if (!fromPointer) return true;
  try {
    return el.matches(":focus-visible");
  } catch {
    return false;
  }
}

function forwardRef<T>(ref: Ref<T> | undefined | null, value: T | null) {
  if (typeof ref === "function") {
    ref(value);
  } else if (ref && typeof ref === "object") {
    (ref as { current: T | null }).current = value;
  }
}

function resolveOpenDelayMs(delay: number | Partial<{ open: number; close: number }>): number {
  if (typeof delay === "number") return delay === 0 ? TIP_OPEN_DELAY_MS : delay;
  return delay.open ?? TIP_OPEN_DELAY_MS;
}

/**
 * Warm-cluster provider — one per chrome region (top-bar control cluster,
 * breadcrumb, sidebar, compose strip, …). Tips inside share a
 * `FloatingDelayGroup`: once one opens, sweeping to a sibling opens it
 * instantly until `TIP_WARM_WINDOW_MS` after the last close. Regions with a
 * single tip don't need one (the 300ms default applies without a provider).
 */
export function TipGroup({ children }: { children: ReactNode }) {
  return (
    <FloatingDelayGroup
      delay={{ open: TIP_OPEN_DELAY_MS, close: 0 }}
      timeoutMs={TIP_WARM_WINDOW_MS}
    >
      {children}
    </FloatingDelayGroup>
  );
}

type TipProps = {
  /** Short, sentence-cased control name (aim for ≤40ch — copy that exceeds
   *  the 40ch shell cap wraps to a second line, never truncates). Falsy →
   *  the child renders with no tooltip machinery attached
   *  (conditional-tooltip call sites). */
  label?: string;
  /** Optional dim modifier note, e.g. "⇧click: force". */
  note?: string;
  /** Optional keycap chip, e.g. "Enter". For a registry-bound action the call
   *  site resolves the EFFECTIVE chord (`useKeybindings()` → `byAction.get(id)`
   *  → `formatCombo(..., host.platform)` when `enabled`, else `undefined` — a
   *  chip advertising a dead chord would lie; the settings-gear /
   *  shortcuts-row chord pattern, 260801-sm6g/mqim + 260812-d1at). A static
   *  string is correct only for chords
   *  with no registry binding (the compose Enter / Alt+Enter editing
   *  chords). */
  kbd?: string;
  /** Default `bottom` (the top-bar convention). Bottom-of-screen strips pass
   *  `top`, sidebar rows `right`; flip()/shift() handle viewport edges. */
  placement?: Placement;
  /** The single anchored control. Cloned with the reference props merged. */
  children: ReactElement<Record<string, unknown>>;
};

type TipFloatingProps = {
  tooltipId: string;
  label: string;
  note?: string;
  kbd?: string;
  placement: Placement;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  anchorElRef: RefObject<HTMLElement | null>;
};

function TipFloating({
  tooltipId,
  label,
  note,
  kbd,
  placement,
  open,
  onOpenChange,
  anchorElRef,
}: TipFloatingProps) {
  const { refs, floatingStyles, context } = useFloating({
    open,
    onOpenChange,
    placement,
    elements: {
      reference: anchorElRef.current,
    },
    middleware: TIP_MIDDLEWARE,
    whileElementsMounted: autoUpdate,
  });

  // Register this open tooltip with any enclosing TipGroup so subsequent
  // sibling hovers enter the instant warm phase.
  useDelayGroup(context, { id: tooltipId });
  const dismiss = useDismiss(context, { referencePress: true });
  const role = useRole(context, { role: "tooltip" });
  const { getFloatingProps } = useInteractions([dismiss, role]);

  if (!open) return null;

  return (
    <FloatingPortal>
      {/* Quiet-card shell (Variant A): bg-bg-card, 1px border, 5px radius,
          soft shadow, 11px mono. `pointer-events-none` — tier-1 tooltips
          hold no interactive content, so they must never intercept a
          click. `max-w-[40ch]` caps the width; a label that exceeds it
          (the cap includes the chip and padding) wraps rather than
          truncates — losing the tail is worse than a second line. No
          animation: instant show/hide (reduced-motion safe). */}
      <div
        ref={refs.setFloating}
        style={floatingStyles}
        {...getFloatingProps()}
        id={tooltipId}
        data-testid="tip"
        className="z-50 pointer-events-none flex items-center gap-1.5 max-w-[40ch] rounded-[5px] border border-border bg-bg-card px-2 py-1 font-mono text-[11px] shadow-lg select-none"
      >
        <span className="min-w-0 text-text-primary">{label}</span>
        {kbd && (
          // Keycap chip (Variant C): inset bg, 1px border with a 2px
          // bottom edge (the "key" read), 3px radius, 10px type.
          <kbd className="shrink-0 rounded-[3px] border border-b-2 border-border bg-bg-inset px-1 font-mono text-[10px] leading-[14px] text-text-primary">
            {kbd}
          </kbd>
        )}
        {note && <span className="shrink-0 text-text-secondary">{note}</span>}
      </div>
    </FloatingPortal>
  );
}

export function Tip({ label, note, kbd, placement = "bottom", children }: TipProps) {
  const coarse = useCoarsePointer();
  const enabled = !coarse && Boolean(label);
  const tooltipId = useId();
  const delayGroup = useDelayGroupContext();
  const [open, setOpen] = useState(false);
  const [hasOpened, setHasOpened] = useState(false);
  const anchorElRef = useRef<HTMLElement | null>(null);
  const pointerDownRef = useRef(false);
  const hoverTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const openTip = useCallback(() => {
    delayGroup.setCurrentId(tooltipId);
    setHasOpened(true);
    setOpen(true);
  }, [delayGroup, tooltipId]);

  const clearHoverTimer = useCallback(() => {
    if (hoverTimerRef.current !== null) {
      clearTimeout(hoverTimerRef.current);
      hoverTimerRef.current = null;
    }
  }, []);

  useEffect(() => clearHoverTimer, [clearHoverTimer]);

  useEffect(() => {
    if (!enabled) {
      clearHoverTimer();
      setOpen(false);
    }
  }, [enabled, clearHoverTimer]);

  const child = Children.only(children);
  const childProps = child.props as {
    ref?: Ref<HTMLElement>;
    "aria-describedby"?: string;
    onMouseEnter?: (e: MouseEvent<HTMLElement>) => void;
    onMouseLeave?: (e: MouseEvent<HTMLElement>) => void;
    onPointerDown?: (e: ReactPointerEvent<HTMLElement>) => void;
    onFocus?: (e: FocusEvent<HTMLElement>) => void;
    onBlur?: (e: FocusEvent<HTMLElement>) => void;
  };
  const childRef = childProps.ref ?? null;

  const setAnchorRef = useCallback(
    (node: HTMLElement | null) => {
      anchorElRef.current = node;
      forwardRef(childRef, node);
    },
    [childRef],
  );

  const isDisabled = Boolean((child.props as { disabled?: unknown }).disabled);
  const startHover = useCallback(() => {
    clearHoverTimer();
    if (delayGroup.isInstantPhase) {
      openTip();
      return;
    }
    const delayMs = resolveOpenDelayMs(delayGroup.delay);
    if (delayMs <= 0) {
      openTip();
    } else {
      hoverTimerRef.current = setTimeout(() => {
        hoverTimerRef.current = null;
        openTip();
      }, delayMs);
    }
  }, [clearHoverTimer, delayGroup.delay, delayGroup.isInstantPhase, openTip]);

  const stopHover = useCallback(() => {
    clearHoverTimer();
    setOpen(false);
  }, [clearHoverTimer]);

  // React skips synthetic mouseenter/mouseleave on disabled <button> controls;
  // mirror Floating UI's native DOM listener only when the child is disabled.
  useEffect(() => {
    if (!enabled || !isDisabled) return;
    const el = anchorElRef.current;
    if (!el) return;
    el.addEventListener("mouseenter", startHover);
    el.addEventListener("mouseleave", stopHover);
    return () => {
      el.removeEventListener("mouseenter", startHover);
      el.removeEventListener("mouseleave", stopHover);
    };
  }, [enabled, isDisabled, startHover, stopHover]);

  // Coarse pointer or no label: the control renders untouched — no reference
  // props, no portal, no ARIA wiring (the aria-label carries the name).
  if (!enabled || !label) return children;

  const existingDescribedBy = childProps["aria-describedby"];
  const describedBy = open
    ? existingDescribedBy
      ? `${existingDescribedBy} ${tooltipId}`
      : tooltipId
    : existingDescribedBy;

  // Keep the child element in a stable Fragment slot so lazily mounting
  // TipFloating on first open never remounts the anchored control, skips all
  // Floating UI hooks on never-opened Tips during route switches, and keeps
  // TipFloating mounted across close so FloatingDelayGroup's 500 ms cooldown
  // timer resets the group back to 300 ms.
  return (
    <>
      {cloneElement(child, {
        ref: setAnchorRef,
        ...(describedBy !== undefined ? { "aria-describedby": describedBy } : {}),
        onMouseEnter: (e: MouseEvent<HTMLElement>) => {
          childProps.onMouseEnter?.(e);
          startHover();
        },
        onMouseLeave: (e: MouseEvent<HTMLElement>) => {
          childProps.onMouseLeave?.(e);
          stopHover();
        },
        onPointerDown: (e: ReactPointerEvent<HTMLElement>) => {
          pointerDownRef.current = true;
          clearHoverTimer();
          setOpen(false);
          childProps.onPointerDown?.(e);
        },
        onFocus: (e: FocusEvent<HTMLElement>) => {
          const fromPointer = pointerDownRef.current;
          pointerDownRef.current = false;
          childProps.onFocus?.(e);
          if (isFocusVisibleTarget(e.currentTarget, fromPointer)) {
            clearHoverTimer();
            openTip();
          }
        },
        onBlur: (e: FocusEvent<HTMLElement>) => {
          pointerDownRef.current = false;
          clearHoverTimer();
          setOpen(false);
          childProps.onBlur?.(e);
        },
      })}
      {(open || hasOpened) && (
        <TipFloating
          tooltipId={tooltipId}
          label={label}
          note={note}
          kbd={kbd}
          placement={placement}
          open={open}
          onOpenChange={setOpen}
          anchorElRef={anchorElRef}
        />
      )}
    </>
  );
}
