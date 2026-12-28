import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import { FindBar } from "@/components/find-bar";
import { TerminalLinkCard } from "@/components/terminal-link-card";
import { useTheme } from "@/contexts/theme-context";
import { useKeybindings } from "@/hooks/use-keybindings";
import { useTabLinkContext } from "@/hooks/use-tab-link-context";
import { copyToClipboard } from "@/lib/clipboard";
import {
  ClipboardConsentController,
  type PendingClipboardRequest,
} from "@/lib/hexomux/clipboard-consent";
import {
  getGridTerminalMux,
  type GridStreamHandle,
  type GridTerminalMux,
} from "@/lib/hexomux/grid-mux";
import {
  GridTerminalState,
  mouseTrackingFromModes,
} from "@/lib/hexomux/grid-state";
import {
  acquireGridRendererEngine,
  releaseGridRendererEngine,
  type GridRendererEngine,
} from "@/lib/hexomux/renderer/engine";
import { DEFAULT_TERMINAL_FONT_FAMILY } from "@/lib/hexomux/renderer/glyph-atlas";
import { ResolvedPalette } from "@/lib/hexomux/renderer/palette";
import type { PreferredBackend } from "@/lib/hexomux/renderer/types-renderer";
import { openSafeTerminalUrl, validateSafeTerminalUrl } from "@/lib/hexomux/safe-url";
import { ScrollbackManager } from "@/lib/hexomux/scrollback-manager";
import {
  exportGridTranscript,
  findMatchesInRows,
  type SearchMatch,
} from "@/lib/hexomux/terminal-search";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  MAX_GRID_COLS,
  MAX_GRID_ROWS,
  MAX_PASTE_LEN,
  RowFlag,
  TerminalMode,
  type GridRow,
  type MouseTrackingMode,
  type StreamPriority,
  type TerminalStateKind,
} from "@/lib/hexomux/types";
import { isHostCycleChord, shouldRefuseTerminalChord } from "@/lib/keybindings";
import {
  classifyTerminalLink,
  isExternalLinkClick,
  type HoveredTerminalLink,
} from "@/lib/terminal-links";
import {
  IDLE_PROGRESS,
  PROGRESS_ERROR,
  PROGRESS_INDETERMINATE,
  PROGRESS_PAUSE,
  PROGRESS_REMOVE,
  PROGRESS_SET,
  reduceProgress,
  type TtyProgress,
} from "@/lib/tty-progress";
import type { ThemePalette } from "@/themes";
import {
  AccessibleTextLayer,
  type AccessibleTextLayerHandle,
  type AccessibleTextLayerSnapshot,
} from "./accessible-layer";
import { ClipboardConsentBar } from "./clipboard-consent-bar";
import {
  ImeCompositionController,
  computeImeAnchorPosition,
  isImeComposingKeyEvent,
} from "./input-ime";
import {
  chunkPastePayloads,
  handleGridTerminalKeyDown,
  handleGridTerminalKeyUp,
} from "./input-keyboard";
import {
  FocusTransitionTracker,
  MouseMoveDeduper,
  clientToCellCoords,
  encodeMouseModifiers,
  mouseButtonFromButtonsMask,
  mouseButtonFromDomButton,
  shouldForwardMouseToTerminal,
  wheelEventToMouseKinds,
} from "./input-mouse";
import {
  extractSelectedText,
  normalizeSelection,
  selectLogicalLineAt,
  selectWordAt,
  selectionForViewportRow,
  type GridSelection,
} from "./selection";

function makeBlankRow(cols: number): GridRow {
  const cells = new Array(cols);
  for (let i = 0; i < cols; i++) {
    cells[i] = {
      contentKind: CellContentKind.Empty,
      charCode: 0,
      grapheme: "",
      width: CellWidth.Normal,
      style: DEFAULT_CELL_STYLE,
    };
  }
  return { flags: RowFlag.None, cells };
}

function progressTagToCode(state: string): number {
  switch (state) {
    case "hidden":
      return PROGRESS_REMOVE;
    case "normal":
      return PROGRESS_SET;
    case "error":
      return PROGRESS_ERROR;
    case "indeterminate":
      return PROGRESS_INDETERMINATE;
    case "paused":
      return PROGRESS_PAUSE;
    default:
      return PROGRESS_REMOVE;
  }
}

function readReducedMotion(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

export interface GridTerminalProps {
  muxId: string;
  terminalId: number;
  incarnation?: number;
  readOnly?: boolean;
  takeOwnership?: boolean;
  allowTakeover?: boolean;
  priority?: StreamPriority;
  maxFps?: number;
  fontSize?: number;
  fontFamily?: string;
  macOptionIsMeta?: boolean;
  preferredBackend?: PreferredBackend;
  paletteOverride?: ThemePalette;
  focused?: boolean;
  findOpen?: boolean;
  onFindOpenChange?: (open: boolean) => void;
  onFocusRequest?: () => void;
  onTitleChange?: (title: string) => void;
  onProgressChange?: (progress: TtyProgress) => void;
  onStateChange?: (state: TerminalStateKind, exitCode: number | null) => void;
  onOwnershipChange?: (isOwner: boolean, ownerConnected: boolean) => void;
  onBell?: () => void;
  mux?: GridTerminalMux;
  className?: string;
  testId?: string;
}

export function GridTerminal({
  muxId,
  terminalId,
  incarnation,
  readOnly = false,
  takeOwnership = false,
  allowTakeover = true,
  priority,
  maxFps,
  fontSize = 13,
  fontFamily = DEFAULT_TERMINAL_FONT_FAMILY,
  macOptionIsMeta = true,
  preferredBackend,
  paletteOverride,
  focused: focusedProp,
  findOpen: findOpenProp,
  onFindOpenChange,
  onFocusRequest,
  onTitleChange,
  onProgressChange,
  onStateChange,
  onOwnershipChange,
  onBell,
  mux: muxProp,
  className = "",
  testId = "grid-terminal",
}: GridTerminalProps) {
  const paneId = useId();
  const { theme } = useTheme();
  const activePalette = paletteOverride ?? theme.palette;
  const resolvedPalette = useMemo(() => new ResolvedPalette(activePalette), [activePalette]);
  const { bindings: appBindings, host: keybindingHost } = useKeybindings();
  const tabLinkCtx = useTabLinkContext();

  const mux = muxProp ?? getGridTerminalMux();

  const containerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const preeditRef = useRef<HTMLDivElement>(null);
  const accessibleLayerRef = useRef<AccessibleTextLayerHandle>(null);

  const engineRef = useRef<GridRendererEngine | null>(null);
  const streamRef = useRef<GridStreamHandle | null>(null);
  const gridStateRef = useRef<GridTerminalState>(new GridTerminalState());
  const scrollbackRef = useRef<ScrollbackManager>(new ScrollbackManager());
  const consentRef = useRef<ClipboardConsentController>(new ClipboardConsentController());
  const mouseMoveDeduperRef = useRef<MouseMoveDeduper>(new MouseMoveDeduper());
  const focusTrackerRef = useRef<FocusTransitionTracker>(new FocusTransitionTracker());

  const [subscribed, setSubscribed] = useState(false);
  const [isOwner, setIsOwner] = useState(false);
  const [takeoverNonce, setTakeoverNonce] = useState(0);
  const [termState, setTermState] = useState<TerminalStateKind>("running");
  const [exitCode, setExitCode] = useState<number | null>(null);
  const [progress, setProgress] = useState<TtyProgress>(IDLE_PROGRESS);
  const progressRef = useRef<TtyProgress>(IDLE_PROGRESS);
  const [pendingClipboard, setPendingClipboard] = useState<PendingClipboardRequest | null>(null);
  const [statusMessage, setStatusMessage] = useState("Connecting");
  const [localFocused, setLocalFocused] = useState(false);
  const isFocused = focusedProp ?? localFocused;

  const hadPresentedRef = useRef(false);
  const scrollOffsetRef = useRef(0);
  const [scrollOffset, setScrollOffset] = useState(0);
  const lastImePosRef = useRef({ left: -1, top: -1 });
  const [preeditText, setPreeditText] = useState("");
  const [hoveredLink, setHoveredLink] = useState<{
    link: HoveredTerminalLink;
    hyperlinkId: number;
    blockedReason: string | null;
  } | null>(null);
  const [blockedToast, setBlockedToast] = useState<string | null>(null);

  // Find bar state
  const [internalFindOpen, setInternalFindOpen] = useState(false);
  const findOpen = findOpenProp ?? internalFindOpen;
  const setFindOpen = useCallback(
    (next: boolean) => {
      if (onFindOpenChange) onFindOpenChange(next);
      else setInternalFindOpen(next);
    },
    [onFindOpenChange],
  );
  const [findQuery, setFindQuery] = useState("");
  const [findCaseSensitive, setFindCaseSensitive] = useState(false);
  const [findRegex, setFindRegex] = useState(false);
  const [findMatches, setFindMatches] = useState<SearchMatch[]>([]);
  const [findMatchIdx, setFindMatchIdx] = useState(0);
  const [searchRowsCache, setSearchRowsCache] = useState<GridRow[]>([]);
  const [findRefreshTick, setFindRefreshTick] = useState(0);
  const findStateRef = useRef({ open: findOpen, query: findQuery });
  findStateRef.current = { open: findOpen, query: findQuery };
  const findRefreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const selectionRef = useRef<GridSelection | null>(null);
  const isDraggingSelRef = useRef(false);
  const [selectionVersion, setSelectionVersion] = useState(0);
  const lastResizeSentRef = useRef<{
    cols: number;
    rows: number;
    cw: number;
    ch: number;
    inc: number;
  } | null>(null);
  const explicitMouseModeRef = useRef<MouseTrackingMode | null>(null);
  const blinkVisibleRef = useRef(true);
  const cursorBlinkOnRef = useRef(true);

  const effectiveReadOnly = readOnly && takeoverNonce === 0;
  const interactiveOwner = subscribed && isOwner && !effectiveReadOnly;

  // Keep refs to callbacks to avoid resubscribing on render
  const callbacksRef = useRef({
    onTitleChange,
    onProgressChange,
    onStateChange,
    onOwnershipChange,
    onBell,
    appBindings,
    keybindingHost,
    resolvedPalette,
    isFocused,
    interactiveOwner,
    hoveredHyperlinkId: hoveredLink?.hyperlinkId ?? 0,
    findMatches,
    findMatchIdx,
    searchRowsCache,
  });
  callbacksRef.current = {
    onTitleChange,
    onProgressChange,
    onStateChange,
    onOwnershipChange,
    onBell,
    appBindings,
    keybindingHost,
    resolvedPalette,
    isFocused,
    interactiveOwner,
    hoveredHyperlinkId: hoveredLink?.hyperlinkId ?? 0,
    findMatches,
    findMatchIdx,
    searchRowsCache,
  };

  // Subscribe to ClipboardConsentController
  useEffect(() => {
    const ctl = consentRef.current;
    return ctl.subscribe(() => {
      setPendingClipboard(ctl.pendingRequest);
    });
  }, []);

  // Reset takeover override if readOnly prop explicitly flips
  useEffect(() => {
    setTakeoverNonce(0);
  }, [readOnly, muxId, terminalId]);

  const requestPaneRender = useCallback(() => {
    engineRef.current?.requestRender(paneId);
  }, [paneId]);

  const syncScrollOffset = useCallback((next: number) => {
    if (scrollOffsetRef.current !== next) {
      scrollOffsetRef.current = next;
      setScrollOffset(next);
      accessibleLayerRef.current?.scheduleSync(true);
    }
  }, []);

  const updateImeAnchorPosition = useCallback((force = false) => {
    if (!force && !callbacksRef.current.isFocused) return;
    const frame = gridStateRef.current.getPresentedFrame();
    const metrics = engineRef.current?.cellMetrics ?? {
      cellWidthCss: 8,
      cellHeightCss: 16,
    };
    const vpW = viewportRef.current?.clientWidth || 640;
    const vpH = viewportRef.current?.clientHeight || 400;
    const pos = frame
      ? computeImeAnchorPosition(
          frame.cursor.col,
          frame.cursor.row,
          metrics.cellWidthCss,
          metrics.cellHeightCss,
          vpW,
          vpH,
        )
      : { left: 0, top: 0 };
    if (lastImePosRef.current.left !== pos.left || lastImePosRef.current.top !== pos.top) {
      lastImePosRef.current = pos;
      if (textareaRef.current) {
        textareaRef.current.style.left = `${pos.left}px`;
        textareaRef.current.style.top = `${pos.top}px`;
      }
      if (preeditRef.current) {
        preeditRef.current.style.left = `${pos.left}px`;
        preeditRef.current.style.top = `${pos.top}px`;
      }
    }
    if (preeditRef.current) {
      preeditRef.current.style.lineHeight = `${metrics.cellHeightCss}px`;
    }
  }, []);

  const scheduleFindRefresh = useCallback(() => {
    if (findRefreshTimerRef.current !== null) return;
    findRefreshTimerRef.current = setTimeout(() => {
      findRefreshTimerRef.current = null;
      if (findStateRef.current.open && findStateRef.current.query) {
        setFindRefreshTick((t) => t + 1);
      }
    }, 150);
  }, []);

  const getAccessibleSnapshot = useCallback((): AccessibleTextLayerSnapshot | null => {
    const frame = gridStateRef.current.getPresentedFrame();
    if (!frame) return null;
    const rows = scrollbackRef.current.buildViewportRows(
      frame.rowsData,
      frame.cols,
      makeBlankRow,
    );
    return { rows, maxVisibleRows: frame.rows };
  }, []);

  const scrollbackFetcher = useCallback(
    async (anchor: Parameters<GridStreamHandle["scrollbackGet"]>[0], limit: number) => {
      const handle = streamRef.current;
      if (!handle) throw new Error("No active stream");
      return handle.scrollbackGet(anchor, limit);
    },
    [],
  );

  // Register shared GPU/Canvas2D engine and pane provider
  useEffect(() => {
    const engine = acquireGridRendererEngine();
    engineRef.current = engine;
    if (preferredBackend) {
      engine.setPreferredBackend(preferredBackend);
    }

    const dpr = typeof window !== "undefined" ? window.devicePixelRatio || 1 : 1;
    engine.configureAtlas({ fontFamily, fontSizeCss: fontSize, dpr });

    const unregister = engine.registerPane(paneId, () => {
      const canvas = canvasRef.current;
      const frame = gridStateRef.current.getPresentedFrame();
      if (!canvas || !frame) return null;

      const sb = scrollbackRef.current;
      const rows = sb.buildViewportRows(frame.rowsData, frame.cols, makeBlankRow);
      const totalSb = sb.totalScrollbackLines;
      const topAbsRow = Math.max(0, totalSb - sb.offset);
      const normSel = normalizeSelection(selectionRef.current);

      const {
        resolvedPalette: pal,
        isFocused: focusedNow,
        hoveredHyperlinkId,
        findMatches: matches,
        findMatchIdx: activeMatchIdx,
        searchRowsCache: allSearchRows,
      } = callbacksRef.current;
      // allSearchRows ends at the bottom of the live screen (sbCachedCount + frame.rows),
      // so absRow (0..totalSb+frame.rows-1) maps cleanly even when totalSb exceeds MAX_CACHED_SCROLLBACK_LINES.
      const cachedSbCount = Math.max(0, allSearchRows.length - frame.rows);
      const searchShift = cachedSbCount - totalSb;

      return {
        canvas,
        cols: frame.cols,
        rows: frame.rows,
        modes: frame.modes,
        cursor: frame.cursor,
        cursorVisibleNow:
          frame.cursor.visible &&
          !sb.isScrolledUp &&
          (cursorBlinkOnRef.current || !frame.cursor.blinking || readReducedMotion()),
        focused: focusedNow,
        blinkVisible: blinkVisibleRef.current || readReducedMotion(),
        rowsData: rows,
        palette: pal,
        hoveredHyperlinkId,
        getSelectionForRow: normSel
          ? (vRow: number) => selectionForViewportRow(normSel, topAbsRow + vRow, frame.cols)
          : undefined,
        getMatchesForRow:
          matches.length > 0
            ? (vRow: number) => {
                const targetSearchRow = topAbsRow + vRow + searchShift;
                if (targetSearchRow < 0) return [];
                const spans: Array<{ startCol: number; endCol: number; isActive: boolean }> = [];
                for (let i = 0; i < matches.length; i++) {
                  if (matches[i].rowIndex === targetSearchRow) {
                    spans.push({
                      startCol: matches[i].startCol,
                      endCol: matches[i].endCol,
                      isActive: i === activeMatchIdx,
                    });
                  }
                }
                return spans;
              }
            : undefined,
      };
    });

    return () => {
      unregister();
      engineRef.current = null;
      releaseGridRendererEngine();
    };
  }, [paneId, preferredBackend]);

  // Reconfigure atlas when font/DPR changes
  useEffect(() => {
    const engine = engineRef.current;
    if (!engine) return;
    const updateAtlas = () => {
      const dpr = typeof window !== "undefined" ? window.devicePixelRatio || 1 : 1;
      if (engine.configureAtlas({ fontFamily, fontSizeCss: fontSize, dpr })) {
        lastResizeSentRef.current = null;
        updateImeAnchorPosition();
        requestPaneRender();
      }
    };
    updateAtlas();
    window.addEventListener("resize", updateAtlas);
    return () => window.removeEventListener("resize", updateAtlas);
  }, [fontFamily, fontSize, requestPaneRender, updateImeAnchorPosition]);

  // Repaint on palette, selection, hover, focus, or search match updates
  useEffect(() => {
    requestPaneRender();
  }, [
    resolvedPalette,
    selectionVersion,
    hoveredLink?.hyperlinkId,
    isFocused,
    findMatches,
    findMatchIdx,
    scrollOffset,
    requestPaneRender,
  ]);

  // Cursor / blink timer (disabled under prefers-reduced-motion)
  useEffect(() => {
    if (readReducedMotion()) {
      blinkVisibleRef.current = true;
      cursorBlinkOnRef.current = true;
      return;
    }
    const timer = setInterval(() => {
      cursorBlinkOnRef.current = !cursorBlinkOnRef.current;
      blinkVisibleRef.current = !blinkVisibleRef.current;
      requestPaneRender();
    }, 530);
    return () => clearInterval(timer);
  }, [requestPaneRender]);

  const priorityRef = useRef({ priority, maxFps });
  priorityRef.current = { priority, maxFps };
  const appliedPriorityRef = useRef<{
    handle: GridStreamHandle | null;
    priority: StreamPriority | undefined;
    maxFps: number | undefined;
  }>({ handle: null, priority: undefined, maxFps: undefined });

  // Subscribe to multiplexed /ws/grid/terminals stream
  useEffect(() => {
    const state = gridStateRef.current;
    const sb = scrollbackRef.current;
    const consent = consentRef.current;
    state.reset();
    sb.reset();
    consent.reset();
    explicitMouseModeRef.current = null;
    lastResizeSentRef.current = null;
    selectionRef.current = null;
    hadPresentedRef.current = false;
    lastImePosRef.current = { left: -1, top: -1 };
    if (findRefreshTimerRef.current !== null) {
      clearTimeout(findRefreshTimerRef.current);
      findRefreshTimerRef.current = null;
    }
    setSubscribed(false);
    setIsOwner(false);
    setTermState("running");
    setExitCode(null);
    progressRef.current = IDLE_PROGRESS;
    setProgress(IDLE_PROGRESS);
    syncScrollOffset(0);
    setHoveredLink(null);
    setStatusMessage("Connecting");

    state.setCallbacks({
      onPresent: (frame) => {
        const isInitial = !hadPresentedRef.current;
        hadPresentedRef.current = true;
        sb.onGridState(frame.scrollbackLines, frame.screen === "alternate");
        const nextOffset = sb.offset;
        const offsetChanged = nextOffset !== scrollOffsetRef.current;
        if (offsetChanged) {
          scrollOffsetRef.current = nextOffset;
          setScrollOffset(nextOffset);
        }
        updateImeAnchorPosition();
        accessibleLayerRef.current?.scheduleSync(isInitial || offsetChanged);
        if (findStateRef.current.open && findStateRef.current.query) {
          scheduleFindRefresh();
        }
        requestPaneRender();
      },
      onNeedResync: (lastSeenSeq) => {
        streamRef.current?.resync(lastSeenSeq);
      },
    });

    const wantTakeover = takeoverNonce > 0 || takeOwnership;
    const { priority: initialPriority, maxFps: initialMaxFps } = priorityRef.current;
    const handle = mux.subscribe(
      {
        muxId,
        terminalId,
        incarnation,
        priority: initialPriority,
        maxFps: initialMaxFps,
        readOnly: effectiveReadOnly,
        takeOwnership: wantTakeover,
        includeEvents: true,
      },
      {
        onSubscribed: (msg) => {
          setSubscribed(true);
          setIsOwner(msg.isOwner);
          setStatusMessage(
            msg.isOwner && !effectiveReadOnly
              ? "Interactive owner"
              : "Observing read-only",
          );
          callbacksRef.current.onOwnershipChange?.(msg.isOwner, true);
        },
        onUnsubscribed: (msg) => {
          setSubscribed(false);
          setIsOwner(false);
          setStatusMessage(`Disconnected (${msg.reason})`);
        },
        onError: (err) => {
          setStatusMessage(`Error: ${err.code}`);
        },
        onStateChanged: (msg) => {
          setTermState(msg.state);
          setExitCode(msg.exitCode);
          setStatusMessage(
            msg.state === "exited"
              ? `Terminal exited (${msg.exitCode ?? 0})`
              : `Terminal ${msg.state}`,
          );
          callbacksRef.current.onStateChange?.(msg.state, msg.exitCode);
        },
        onSnapshot: (snap) => {
          const prevTitle = state.getPresentedFrame()?.title;
          state.applySnapshot(snap);
          if (snap.title !== prevTitle) {
            callbacksRef.current.onTitleChange?.(snap.title);
          }
        },
        onUpdate: (upd) => {
          const prevTitle = state.getPresentedFrame()?.title;
          state.applyUpdate(upd);
          if (upd.title !== null && upd.title !== prevTitle) {
            callbacksRef.current.onTitleChange?.(upd.title);
          }
        },
        onTerminalEvent: (ev) => {
          const applied = state.applyTerminalEvent(
            BigInt(ev.terminalId),
            BigInt(ev.incarnation),
            BigInt(ev.eventSeq),
            ev.event,
          );
          if (!applied) return;

          switch (ev.event.type) {
            case "bell":
              setStatusMessage("Bell");
              callbacksRef.current.onBell?.();
              break;
            case "clipboardSet":
              setStatusMessage("Clipboard write requested");
              void consent.handleClipboardSet(ev.event.target, ev.event.dataBase64);
              break;
            case "progress": {
              const progressEv = ev.event;
              const code = progressTagToCode(progressEv.state);
              const next = reduceProgress(progressRef.current, code, progressEv.percent);
              progressRef.current = next;
              setProgress(next);
              callbacksRef.current.onProgressChange?.(next);
              break;
            }
            case "mouseModeChanged":
              explicitMouseModeRef.current = ev.event.tracking;
              break;
            case "ownershipChanged":
              setIsOwner(ev.event.isOwner);
              setStatusMessage(
                ev.event.isOwner ? "Interactive owner" : "Observing read-only",
              );
              callbacksRef.current.onOwnershipChange?.(
                ev.event.isOwner,
                ev.event.ownerConnected,
              );
              break;
          }
        },
      },
    );
    streamRef.current = handle;
    appliedPriorityRef.current = {
      handle,
      priority: initialPriority,
      maxFps: initialMaxFps,
    };

    return () => {
      handle.unsubscribe();
      streamRef.current = null;
      appliedPriorityRef.current = {
        handle: null,
        priority: undefined,
        maxFps: undefined,
      };
      if (findRefreshTimerRef.current !== null) {
        clearTimeout(findRefreshTimerRef.current);
        findRefreshTimerRef.current = null;
      }
      state.dispose();
    };
  }, [
    mux,
    muxId,
    terminalId,
    incarnation,
    effectiveReadOnly,
    takeOwnership,
    takeoverNonce,
    requestPaneRender,
    syncScrollOffset,
    updateImeAnchorPosition,
    scheduleFindRefresh,
  ]);

  // Dynamically update stream priority/maxFps without re-subscribing
  useEffect(() => {
    const handle = streamRef.current;
    if (!handle) return;
    const prev = appliedPriorityRef.current;
    if (
      prev.handle === handle &&
      prev.priority === priority &&
      prev.maxFps === maxFps
    ) {
      return;
    }
    appliedPriorityRef.current = { handle, priority, maxFps };
    handle.setPriority(priority ?? (effectiveReadOnly ? "normal" : "high"), maxFps);
  }, [priority, maxFps, effectiveReadOnly]);

  // Synchronize Lane 2 relay focus priority & flush accessible mirror on focus
  const prevFocusedPropRef = useRef(false);
  useEffect(() => {
    const becameFocused = Boolean(focusedProp) && !prevFocusedPropRef.current;
    prevFocusedPropRef.current = Boolean(focusedProp);
    if (focusedProp) {
      if (becameFocused) {
        streamRef.current?.focus();
      }
      updateImeAnchorPosition();
      accessibleLayerRef.current?.scheduleSync(true);
    }
  }, [focusedProp, updateImeAnchorPosition]);

  // Owner-only ResizeObserver
  const sendResizeIfOwner = useCallback(() => {
    const handle = streamRef.current;
    const vp = viewportRef.current;
    const engine = engineRef.current;
    if (!handle || !vp || !engine) return;
    if (!interactiveOwner || handle.incarnation <= 0) return;

    const rect = vp.getBoundingClientRect();
    const width = rect.width || vp.clientWidth;
    const height = rect.height || vp.clientHeight;
    if (width <= 0 || height <= 0) return;

    const m = engine.cellMetrics;
    const cols = Math.max(1, Math.min(MAX_GRID_COLS, Math.floor(width / m.cellWidthCss)));
    const rows = Math.max(1, Math.min(MAX_GRID_ROWS, Math.floor(height / m.cellHeightCss)));
    const cw = Math.round(m.cellWidthPx);
    const ch = Math.round(m.cellHeightPx);

    const prev = lastResizeSentRef.current;
    if (
      prev &&
      prev.cols === cols &&
      prev.rows === rows &&
      prev.cw === cw &&
      prev.ch === ch &&
      prev.inc === handle.incarnation
    ) {
      return;
    }
    lastResizeSentRef.current = { cols, rows, cw, ch, inc: handle.incarnation };
    handle.resize(cols, rows, cw, ch);
  }, [interactiveOwner]);

  useEffect(() => {
    if (!interactiveOwner) return;
    sendResizeIfOwner();
    const vp = viewportRef.current;
    if (!vp || typeof ResizeObserver === "undefined") return;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const ro = new ResizeObserver(() => {
      if (timer !== null) clearTimeout(timer);
      timer = setTimeout(() => {
        timer = null;
        sendResizeIfOwner();
      }, 24);
    });
    ro.observe(vp);
    return () => {
      if (timer !== null) clearTimeout(timer);
      ro.disconnect();
    };
  }, [interactiveOwner, sendResizeIfOwner, fontSize, fontFamily]);

  // IME Composition Controller
  const imeControllerRef = useRef<ImeCompositionController | null>(null);
  if (!imeControllerRef.current) {
    imeControllerRef.current = new ImeCompositionController({
      onPreeditChange: (text) => setPreeditText(text),
      onCommit: (text) => {
        const handle = streamRef.current;
        if (!handle || !callbacksRef.current.interactiveOwner) return;
        scrollbackRef.current.jumpToBottom();
        syncScrollOffset(0);
        handle.inputText(text);
      },
    });
  }

  // Scroll helper
  const scrollViewportBy = useCallback(
    (deltaLines: number) => {
      const frame = gridStateRef.current.getPresentedFrame();
      const sb = scrollbackRef.current;
      const next = sb.scrollBy(deltaLines);
      syncScrollOffset(next);
      if (next > 0 && frame) {
        void sb
          .ensureVisibleRange(frame.rows, scrollbackFetcher)
          .then(() => {
            accessibleLayerRef.current?.scheduleSync(true);
            requestPaneRender();
          })
          .catch(() => {});
      }
    },
    [scrollbackFetcher, requestPaneRender, syncScrollOffset],
  );

  // Copy helper
  const copyCurrentSelection = useCallback(() => {
    const sel = selectionRef.current;
    const frame = gridStateRef.current.getPresentedFrame();
    if (!sel || !frame) return;
    const sb = scrollbackRef.current;
    const totalSb = sb.totalScrollbackLines;
    const getRow = (absRow: number): GridRow | undefined => {
      if (absRow >= totalSb) {
        return frame.rowsData[absRow - totalSb];
      }
      const offFromBottom = totalSb - 1 - absRow;
      return sb.getLineByOffsetFromBottom(offFromBottom);
    };
    const text = extractSelectedText(getRow, sel);
    if (text) {
      void copyToClipboard(text);
    }
  }, []);

  // Search runner across scrollback + live rows
  useEffect(() => {
    if (!findOpen || !findQuery) {
      if (findRefreshTimerRef.current !== null) {
        clearTimeout(findRefreshTimerRef.current);
        findRefreshTimerRef.current = null;
      }
      setFindMatches((prev) => (prev.length === 0 ? prev : []));
      setFindMatchIdx((prev) => (prev === 0 ? prev : 0));
      return;
    }
    let cancelled = false;
    const runSearch = async () => {
      const frame = gridStateRef.current.getPresentedFrame();
      if (!frame) return;
      const sb = scrollbackRef.current;
      let sbRows = sb.getCachedChronologicalRows();
      if (sb.totalScrollbackLines > 0 && streamRef.current) {
        try {
          sbRows = await sb.loadAllForInspection(scrollbackFetcher);
        } catch {
          // Fall back to already cached rows
        }
      }
      if (cancelled) return;
      const combined = [...sbRows, ...frame.rowsData];
      const matches = findMatchesInRows(combined, findQuery, {
        caseSensitive: findCaseSensitive,
        regex: findRegex,
      });
      setSearchRowsCache(combined);
      setFindMatches(matches);
      setFindMatchIdx(0);
    };
    void runSearch();
    return () => {
      cancelled = true;
    };
  }, [findOpen, findQuery, findCaseSensitive, findRegex, findRefreshTick, scrollbackFetcher]);

  const jumpToMatch = useCallback(
    (idx: number) => {
      if (findMatches.length === 0) return;
      const wrappedIdx = ((idx % findMatches.length) + findMatches.length) % findMatches.length;
      setFindMatchIdx(wrappedIdx);
      const match = findMatches[wrappedIdx];
      const frame = gridStateRef.current.getPresentedFrame();
      if (!frame) return;
      const totalCombined = searchRowsCache.length;
      const liveStart = Math.max(0, totalCombined - frame.rows);
      if (match.rowIndex < liveStart) {
        const linesAboveLiveBottom = totalCombined - 1 - match.rowIndex;
        const desiredOffset = Math.max(
          0,
          linesAboveLiveBottom - Math.floor(frame.rows / 2),
        );
        const next = scrollbackRef.current.scrollToOffset(desiredOffset);
        syncScrollOffset(next);
        void scrollbackRef.current
          .ensureVisibleRange(frame.rows, scrollbackFetcher)
          .then(() => {
            accessibleLayerRef.current?.scheduleSync(true);
            requestPaneRender();
          })
          .catch(() => {});
      } else {
        scrollbackRef.current.jumpToBottom();
        syncScrollOffset(0);
      }
    },
    [findMatches, searchRowsCache.length, scrollbackFetcher, requestPaneRender, syncScrollOffset],
  );

  const handleExport = useCallback(
    async (format: "txt" | "md") => {
      const frame = gridStateRef.current.getPresentedFrame();
      if (!frame) return;
      const sb = scrollbackRef.current;
      let sbRows = sb.getCachedChronologicalRows();
      if (sb.totalScrollbackLines > 0 && streamRef.current) {
        try {
          sbRows = await sb.loadAllForInspection(scrollbackFetcher);
        } catch {
          // Use cached rows on failure
        }
      }
      exportGridTranscript(sbRows, frame.rowsData, format, muxId, frame.title || `term-${terminalId}`);
    },
    [muxId, terminalId, scrollbackFetcher],
  );

  // Focus & Blur handlers
  const focusTerminal = useCallback(() => {
    setLocalFocused(true);
    onFocusRequest?.();
    streamRef.current?.focus();
    updateImeAnchorPosition(true);
    accessibleLayerRef.current?.scheduleSync(true);
    textareaRef.current?.focus({ preventScroll: true });
    const frame = gridStateRef.current.getPresentedFrame();
    if (frame) {
      focusTrackerRef.current.emitIfNeeded(
        true,
        frame.modes,
        callbacksRef.current.interactiveOwner,
        (f) => streamRef.current?.inputFocus(f),
      );
    }
  }, [onFocusRequest, updateImeAnchorPosition]);

  const handleTextareaBlur = useCallback(() => {
    setLocalFocused(false);
    const frame = gridStateRef.current.getPresentedFrame();
    if (frame) {
      focusTrackerRef.current.emitIfNeeded(
        false,
        frame.modes,
        callbacksRef.current.interactiveOwner,
        (f) => streamRef.current?.inputFocus(f),
      );
    }
  }, []);

  // Keyboard handlers on hidden IME textarea
  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
      const native = e.nativeEvent;
      if (isImeComposingKeyEvent(native)) return;
      const frame = gridStateRef.current.getPresentedFrame();
      const modes = frame?.modes ?? 0;

      handleGridTerminalKeyDown(native, {
        modes,
        platform: callbacksRef.current.keybindingHost.platform,
        macOptionIsMeta,
        isOwner: callbacksRef.current.interactiveOwner,
        target: {
          inputText: (text) => streamRef.current?.inputText(text),
          inputKey: (key, mods, kind) => streamRef.current?.inputKey(key, mods, kind),
        },
        actions: {
          hasSelection: () => selectionRef.current !== null,
          onCopySelection: copyCurrentSelection,
          onOpenFind: () => setFindOpen(true),
          onScrollPages: (pages) => {
            const rows = frame?.rows ?? 24;
            scrollViewportBy(pages * Math.max(1, rows - 2));
          },
          onScrollToTop: () => {
            const total = scrollbackRef.current.totalScrollbackLines;
            if (total > 0) {
              const next = scrollbackRef.current.scrollToOffset(total);
              syncScrollOffset(next);
              if (frame) {
                void scrollbackRef.current
                  .ensureVisibleRange(frame.rows, scrollbackFetcher)
                  .then(() => {
                    accessibleLayerRef.current?.scheduleSync(true);
                    requestPaneRender();
                  })
                  .catch(() => {});
              }
            }
          },
          onScrollToBottom: () => {
            if (scrollbackRef.current.isScrolledUp) {
              scrollbackRef.current.jumpToBottom();
              syncScrollOffset(0);
            }
          },
          shouldYieldToAppChord: (ev) => {
            const { appBindings: b, keybindingHost: h } = callbacksRef.current;
            if (h.shell && isHostCycleChord(ev, h.platform)) return true;
            return shouldRefuseTerminalChord(ev, b, h.platform);
          },
        },
      });
    },
    [macOptionIsMeta, copyCurrentSelection, setFindOpen, scrollViewportBy, scrollbackFetcher, syncScrollOffset, requestPaneRender],
  );

  const handleKeyUp = useCallback(
    (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
      const frame = gridStateRef.current.getPresentedFrame();
      handleGridTerminalKeyUp(e.nativeEvent, {
        modes: frame?.modes ?? 0,
        platform: callbacksRef.current.keybindingHost.platform,
        macOptionIsMeta,
        isOwner: callbacksRef.current.interactiveOwner,
        target: {
          inputText: (text) => streamRef.current?.inputText(text),
          inputKey: (key, mods, kind) => streamRef.current?.inputKey(key, mods, kind),
        },
      });
    },
    [macOptionIsMeta],
  );

  const handlePaste = useCallback((e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    if (!callbacksRef.current.interactiveOwner) return;
    const text = e.clipboardData?.getData("text/plain") ?? "";
    if (!text) return;
    e.preventDefault();
    scrollbackRef.current.jumpToBottom();
    syncScrollOffset(0);
    for (const chunk of chunkPastePayloads(text, MAX_PASTE_LEN)) {
      streamRef.current?.inputPaste(chunk.data, chunk.encoding);
    }
  }, [syncScrollOffset]);

  // Mouse handlers on viewport
  const getCellAtPointer = useCallback((clientX: number, clientY: number) => {
    const vp = viewportRef.current;
    const engine = engineRef.current;
    const frame = gridStateRef.current.getPresentedFrame();
    if (!vp || !engine || !frame) return null;
    const rect = vp.getBoundingClientRect();
    const coords = clientToCellCoords(
      clientX,
      clientY,
      rect,
      engine.cellMetrics.cellWidthCss,
      engine.cellMetrics.cellHeightCss,
      frame.cols,
      frame.rows,
    );
    return { ...coords, rect, metrics: engine.cellMetrics, frame };
  }, []);

  const activeMouseTracking = useCallback((modes: number): MouseTrackingMode => {
    return explicitMouseModeRef.current ?? mouseTrackingFromModes(modes);
  }, []);

  const handleViewportMouseDown = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      if (e.target instanceof HTMLElement && e.target.closest("button, a, input, select")) {
        return;
      }
      e.preventDefault();
      focusTerminal();
      const hit = getCellAtPointer(e.clientX, e.clientY);
      if (!hit) return;

      const sb = scrollbackRef.current;
      const tracking = activeMouseTracking(hit.frame.modes);

      // Left click on hovered OSC 8 hyperlink
      if (e.button === 0 && !e.shiftKey && hoveredLink) {
        const uri = hoveredLink.link.uri;
        const safety = validateSafeTerminalUrl(uri);
        if (!safety.safe) {
          setBlockedToast(`Blocked unsafe link: ${safety.reason}`);
          setStatusMessage(`Blocked unsafe link`);
          return;
        }
        openSafeTerminalUrl(uri, {
          mode: isExternalLinkClick(e.nativeEvent, keybindingHost.platform)
            ? "external"
            : "internal",
        });
        return;
      }

      if (shouldForwardMouseToTerminal(tracking, e.shiftKey) && interactiveOwner && !sb.isScrolledUp) {
        streamRef.current?.inputMouse(
          "press",
          mouseButtonFromDomButton(e.button),
          hit.col,
          hit.row,
          encodeMouseModifiers(e.nativeEvent),
        );
        return;
      }

      // Local selection
      if (e.button !== 0) return;
      const absRow = Math.max(0, sb.totalScrollbackLines - sb.offset) + hit.row;
      const rows = sb.buildViewportRows(hit.frame.rowsData, hit.frame.cols, makeBlankRow);
      const vpRow = rows[hit.row];

      if (e.detail === 2) {
        selectionRef.current = selectWordAt(vpRow, absRow, hit.col);
        setSelectionVersion((v) => v + 1);
        return;
      }
      if (e.detail >= 3) {
        const totalSb = sb.totalScrollbackLines;
        const getRow = (ar: number) =>
          ar >= totalSb ? hit.frame.rowsData[ar - totalSb] : sb.getLineByOffsetFromBottom(totalSb - 1 - ar);
        selectionRef.current = selectLogicalLineAt(
          getRow,
          0,
          totalSb + hit.frame.rows - 1,
          absRow,
        );
        setSelectionVersion((v) => v + 1);
        return;
      }

      if (e.shiftKey && selectionRef.current) {
        selectionRef.current = {
          anchor: selectionRef.current.anchor,
          focus: { absRow, col: hit.col },
        };
      } else {
        selectionRef.current = {
          anchor: { absRow, col: hit.col },
          focus: { absRow, col: hit.col },
        };
        isDraggingSelRef.current = true;
      }
      setSelectionVersion((v) => v + 1);
    },
    [
      focusTerminal,
      getCellAtPointer,
      activeMouseTracking,
      hoveredLink,
      keybindingHost.platform,
      interactiveOwner,
    ],
  );

  const handleViewportMouseMove = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      const hit = getCellAtPointer(e.clientX, e.clientY);
      if (!hit) return;

      const sb = scrollbackRef.current;
      const tracking = activeMouseTracking(hit.frame.modes);

      if (isDraggingSelRef.current && selectionRef.current) {
        const absRow = Math.max(0, sb.totalScrollbackLines - sb.offset) + hit.row;
        selectionRef.current = {
          anchor: selectionRef.current.anchor,
          focus: { absRow, col: hit.col },
        };
        setSelectionVersion((v) => v + 1);
        return;
      }

      if (
        shouldForwardMouseToTerminal(tracking, e.shiftKey) &&
        interactiveOwner &&
        !sb.isScrolledUp &&
        (tracking === "anyEvent" || (tracking === "buttonEvent" && e.buttons !== 0))
      ) {
        const btn = mouseButtonFromButtonsMask(e.buttons);
        const mods = encodeMouseModifiers(e.nativeEvent);
        if (mouseMoveDeduperRef.current.shouldEmitMove(hit.col, hit.row, btn, mods)) {
          streamRef.current?.inputMouse("move", btn, hit.col, hit.row, mods);
        }
      }

      // Inspect cell for OSC 8 hyperlink hover
      const rows = sb.buildViewportRows(hit.frame.rowsData, hit.frame.cols, makeBlankRow);
      const cell = rows[hit.row]?.cells[hit.col];
      const linkId = cell?.style.hyperlinkId ?? 0;
      if (linkId > 0) {
        const entry = gridStateRef.current.getHyperlink(linkId);
        if (entry) {
          const safety = validateSafeTerminalUrl(entry.uri);
          const cw = hit.metrics.cellWidthCss;
          const ch = hit.metrics.cellHeightCss;
          setHoveredLink({
            hyperlinkId: linkId,
            blockedReason: safety.safe ? null : safety.reason,
            link: {
              uri: entry.uri,
              text: entry.uri,
              kind: "osc8",
              wrapped: false,
              range: {
                start: { x: hit.col + 1, y: hit.row + 1 },
                end: { x: hit.col + 1, y: hit.row + 1 },
              },
              anchor: {
                left: hit.col * cw,
                top: hit.row * ch,
                width: cw,
                height: ch,
              },
              pointerX: e.clientX - hit.rect.left,
            },
          });
          return;
        }
      }
      if (hoveredLink !== null) {
        setHoveredLink(null);
      }
    },
    [getCellAtPointer, activeMouseTracking, interactiveOwner, hoveredLink],
  );

  const handleViewportMouseUp = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      if (isDraggingSelRef.current) {
        isDraggingSelRef.current = false;
        const sel = selectionRef.current;
        if (sel && sel.anchor.absRow === sel.focus.absRow && sel.anchor.col === sel.focus.col) {
          selectionRef.current = null;
          setSelectionVersion((v) => v + 1);
        }
      }
      const hit = getCellAtPointer(e.clientX, e.clientY);
      if (!hit) return;
      const tracking = activeMouseTracking(hit.frame.modes);
      if (
        shouldForwardMouseToTerminal(tracking, e.shiftKey) &&
        interactiveOwner &&
        !scrollbackRef.current.isScrolledUp
      ) {
        streamRef.current?.inputMouse(
          "release",
          mouseButtonFromDomButton(e.button),
          hit.col,
          hit.row,
          encodeMouseModifiers(e.nativeEvent),
        );
      }
    },
    [getCellAtPointer, activeMouseTracking, interactiveOwner],
  );

  const handleViewportWheel = useCallback(
    (e: React.WheelEvent<HTMLDivElement>) => {
      const hit = getCellAtPointer(e.clientX, e.clientY);
      if (!hit) return;
      const tracking = activeMouseTracking(hit.frame.modes);
      if (
        shouldForwardMouseToTerminal(tracking, e.shiftKey) &&
        interactiveOwner &&
        !scrollbackRef.current.isScrolledUp
      ) {
        const kinds = wheelEventToMouseKinds(e.deltaX, e.deltaY);
        const mods = encodeMouseModifiers(e.nativeEvent);
        for (const k of kinds) {
          streamRef.current?.inputMouse(k, "none", hit.col, hit.row, mods);
        }
        return;
      }

      if (e.deltaY !== 0) {
        const lines = e.deltaY < 0 ? 3 : -3;
        scrollViewportBy(lines);
      }
    },
    [getCellAtPointer, activeMouseTracking, interactiveOwner, scrollViewportBy],
  );

  // Preedit coordinates are only needed during active IME composition.
  const metrics = engineRef.current?.cellMetrics ?? {
    cellWidthCss: 8,
    cellHeightCss: 16,
  };
  const preeditPos = useMemo(() => {
    if (!preeditText) return { left: 0, top: 0 };
    const frame = gridStateRef.current.getPresentedFrame();
    if (!frame) return { left: 0, top: 0 };
    const vpW = viewportRef.current?.clientWidth || 640;
    const vpH = viewportRef.current?.clientHeight || 400;
    return computeImeAnchorPosition(
      frame.cursor.col,
      frame.cursor.row,
      metrics.cellWidthCss,
      metrics.cellHeightCss,
      vpW,
      vpH,
    );
  }, [preeditText, metrics.cellWidthCss, metrics.cellHeightCss]);

  const linkClassification = hoveredLink
    ? classifyTerminalLink(hoveredLink.link.uri, [
        tabLinkCtx.canonicalUrl,
        tabLinkCtx.windowOrigin || (typeof window !== "undefined" ? window.location.origin : ""),
      ])
    : null;

  return (
    <div
      ref={containerRef}
      data-testid={testId}
      data-mux-id={muxId}
      data-terminal-id={terminalId}
      data-is-owner={interactiveOwner ? "true" : "false"}
      data-term-state={termState}
      className={`relative flex flex-col w-full h-full overflow-hidden bg-bg-inset ${className}`}
      style={{ backgroundColor: activePalette.background }}
    >
      {/* OSC 9;4 Progress bar */}
      {progress.kind !== "idle" && (
        <div
          data-testid="grid-terminal-progress"
          data-progress-kind={progress.kind}
          data-progress-value={progress.kind === "indeterminate" ? "" : String(progress.value)}
          className="h-[2px] w-full bg-bg-inset shrink-0 overflow-hidden"
        >
          <div
            className={`h-full transition-all duration-150 ${
              progress.kind === "error"
                ? "bg-signal-red"
                : progress.kind === "paused"
                  ? "bg-accent-amber"
                  : progress.kind === "indeterminate"
                    ? "bg-accent animate-pulse w-1/2"
                    : "bg-accent-green"
            }`}
            style={{
              width:
                progress.kind === "indeterminate" ? "50%" : `${progress.value}%`,
            }}
          />
        </div>
      )}

      {/* Find bar + export controls */}
      {findOpen && (
        <FindBar
          testId="grid-find-bar"
          query={findQuery}
          matchIndex={findMatchIdx}
          matchCount={findMatches.length}
          onQueryChange={setFindQuery}
          onNext={() => jumpToMatch(findMatchIdx + 1)}
          onPrev={() => jumpToMatch(findMatchIdx - 1)}
          onClose={() => setFindOpen(false)}
          scopeNote={
            scrollbackRef.current.totalScrollbackLines > 0
              ? `${scrollbackRef.current.totalScrollbackLines} scrollback lines`
              : "live grid"
          }
          toggles={
            <div className="flex items-center gap-1">
              <button
                type="button"
                data-testid="grid-find-case"
                onClick={() => setFindCaseSensitive((v) => !v)}
                aria-pressed={findCaseSensitive}
                className={`px-1.5 h-7 rounded text-xs font-mono border ${
                  findCaseSensitive
                    ? "border-accent-green text-accent-green bg-bg-card"
                    : "border-border text-text-secondary"
                }`}
                title="Case sensitive"
              >
                Aa
              </button>
              <button
                type="button"
                data-testid="grid-find-regex"
                onClick={() => setFindRegex((v) => !v)}
                aria-pressed={findRegex}
                className={`px-1.5 h-7 rounded text-xs font-mono border ${
                  findRegex
                    ? "border-accent-green text-accent-green bg-bg-card"
                    : "border-border text-text-secondary"
                }`}
                title="Regular expression"
              >
                .*
              </button>
              <button
                type="button"
                data-testid="grid-export-txt"
                onClick={() => void handleExport("txt")}
                className="px-1.5 h-7 rounded text-xs font-mono border border-border text-text-secondary hover:text-text-primary"
                title="Export transcript as .txt"
              >
                .txt
              </button>
              <button
                type="button"
                data-testid="grid-export-md"
                onClick={() => void handleExport("md")}
                className="px-1.5 h-7 rounded text-xs font-mono border border-border text-text-secondary hover:text-text-primary"
                title="Export transcript as .md"
              >
                .md
              </button>
            </div>
          }
        />
      )}

      {/* OSC 52 Clipboard consent prompt */}
      {pendingClipboard && (
        <ClipboardConsentBar
          request={pendingClipboard}
          onAllowOnce={() => void consentRef.current.allowOnce()}
          onAlwaysAllow={() => void consentRef.current.alwaysAllow()}
          onDeny={() => consentRef.current.deny()}
        />
      )}

      {/* Terminal viewport */}
      <div
        ref={viewportRef}
        data-testid="grid-terminal-viewport"
        className="relative flex-1 min-h-0 w-full overflow-hidden select-none"
        style={{ cursor: hoveredLink ? "pointer" : "text" }}
        onMouseDown={handleViewportMouseDown}
        onMouseMove={handleViewportMouseMove}
        onMouseUp={handleViewportMouseUp}
        onMouseLeave={() => {
          isDraggingSelRef.current = false;
          setHoveredLink(null);
        }}
        onWheel={handleViewportWheel}
      >
        <canvas
          ref={canvasRef}
          data-testid="grid-terminal-canvas"
          className="block w-full h-full"
          style={{ imageRendering: "pixelated" }}
        />

        {/* Cursor-anchored hidden IME textarea (positioned imperatively via ref) */}
        <textarea
          ref={textareaRef}
          data-testid="grid-ime-input"
          aria-label={`Terminal ${terminalId} input`}
          autoCapitalize="off"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          readOnly={!interactiveOwner}
          className="absolute left-0 top-0 w-px h-4 opacity-0 resize-none border-0 p-0 m-0 outline-none pointer-events-none"
          onKeyDown={handleKeyDown}
          onKeyUp={handleKeyUp}
          onPaste={handlePaste}
          onBlur={handleTextareaBlur}
          onCompositionStart={() => {
            updateImeAnchorPosition(true);
            imeControllerRef.current?.onCompositionStart();
          }}
          onCompositionUpdate={(e) =>
            imeControllerRef.current?.onCompositionUpdate(e.data ?? "")
          }
          onCompositionEnd={(e) =>
            imeControllerRef.current?.onCompositionEnd(e.data ?? "", textareaRef.current)
          }
          onInput={() => {
            if (textareaRef.current) {
              imeControllerRef.current?.onDirectInput(textareaRef.current);
            }
          }}
        />

        {/* IME preedit preview overlay */}
        {preeditText && (
          <div
            ref={preeditRef}
            data-testid="grid-ime-preedit"
            className="absolute z-20 px-1 bg-bg-card text-text-primary border-b-2 border-accent-green font-mono pointer-events-none"
            style={{
              left: `${preeditPos.left}px`,
              top: `${preeditPos.top}px`,
              fontSize: `${fontSize}px`,
              lineHeight: `${metrics.cellHeightCss}px`,
            }}
          >
            {preeditText}
          </div>
        )}

        {/* Adaptive OSC 8 hover card or blocked-URL safety indicator */}
        {hoveredLink && linkClassification && (
          hoveredLink.blockedReason ? (
            <div
              data-testid="grid-blocked-link-badge"
              className="absolute z-30 px-2 py-1 rounded border border-signal-red bg-bg-card text-signal-red font-mono text-xs shadow-lg"
              style={{
                left: `${Math.max(8, hoveredLink.link.anchor.left)}px`,
                top: `${Math.max(8, hoveredLink.link.anchor.top - 28)}px`,
              }}
            >
              Blocked unsafe URL: {hoveredLink.blockedReason}
            </div>
          ) : (
            <TerminalLinkCard
              link={hoveredLink.link}
              classification={linkClassification}
              platform={keybindingHost.platform}
              containerRef={viewportRef}
              onOpenInternal={(uri) => {
                openSafeTerminalUrl(uri, { mode: "internal" });
              }}
              onOpenExternal={(uri) => {
                openSafeTerminalUrl(uri, { mode: "external" });
              }}
              onMouseEnter={() => {}}
              onMouseLeave={() => setHoveredLink(null)}
            />
          )
        )}

        {/* Blocked URL notification */}
        {blockedToast && (
          <div
            data-testid="grid-blocked-link-toast"
            role="alert"
            className="absolute top-2 right-2 z-30 flex items-center gap-2 px-2.5 py-1 rounded border border-signal-red bg-bg-card text-signal-red text-xs font-mono shadow-lg"
          >
            <span>{blockedToast}</span>
            <button
              type="button"
              onClick={() => setBlockedToast(null)}
              className="text-text-secondary hover:text-text-primary"
              aria-label="Dismiss blocked URL warning"
            >
              ×
            </button>
          </div>
        )}

        {/* Observer / Read-only pill + Take control */}
        {subscribed &&
          (effectiveReadOnly ||
            (!isOwner && priority !== "normal" && priority !== "paused")) && (
          <div
            data-testid="grid-observer-pill"
            className="absolute top-2 left-2 z-20 flex items-center gap-2 px-2.5 py-1 rounded border border-border bg-bg-card/90 text-xs font-mono text-text-secondary shadow"
          >
            <span>Observing · Read-only</span>
            {allowTakeover && (
              <button
                type="button"
                data-testid="grid-take-control"
                onClick={(e) => {
                  e.stopPropagation();
                  setTakeoverNonce((n) => n + 1);
                }}
                className="px-1.5 py-0.5 rounded border border-accent-green/60 text-accent-green hover:bg-bg-inset transition-colors"
              >
                Take control
              </button>
            )}
          </div>
        )}

        {/* Exited badge */}
        {termState === "exited" && (
          <div
            data-testid="grid-exited-badge"
            className="absolute bottom-2 left-2 z-20 px-2 py-1 rounded border border-border bg-bg-card/90 text-xs font-mono text-text-secondary"
          >
            Exited{exitCode !== null ? ` (code ${exitCode})` : ""}
          </div>
        )}

        {/* Scrollback Jump to bottom button */}
        {scrollOffset > 0 && (
          <button
            type="button"
            data-testid="grid-jump-to-bottom"
            onClick={(e) => {
              e.stopPropagation();
              scrollbackRef.current.jumpToBottom();
              syncScrollOffset(0);
            }}
            className="absolute bottom-2 right-2 z-20 px-2.5 py-1 rounded border border-border bg-bg-card/95 text-xs font-mono text-accent-green hover:bg-bg-inset shadow"
          >
            Jump to bottom ({scrollOffset})
          </button>
        )}

        {/* Bounded accessible DOM text mirror + polite live announcer */}
        <AccessibleTextLayer
          ref={accessibleLayerRef}
          getSnapshot={getAccessibleSnapshot}
          statusMessage={statusMessage}
          label={`Terminal ${terminalId}`}
        />
      </div>
    </div>
  );
}
