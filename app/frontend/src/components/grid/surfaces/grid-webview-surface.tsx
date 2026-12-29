import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { FindBar } from "@/components/find-bar";
import { Tip, TipGroup } from "@/components/tip";
import {
  FindGlyph,
  MoreGlyph,
  OpenExternalGlyph,
  RefreshGlyph,
  WebBackGlyph,
  WebForwardGlyph,
} from "@/components/top-bar-icons";
import {
  WEB_FRAME_IFRAME_DEFAULT_CAPABILITIES,
  WebFrameIframe,
} from "@/components/web-frame-iframe";
import {
  WEB_FRAME_NATIVE_DEFAULT_CAPABILITIES,
  WebFrameNative,
} from "@/components/web-frame-native";
import { WebOverflowMenu } from "@/components/web-overflow-menu";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { useKeybindings } from "@/hooks/use-keybindings";
import { useLocalStorageBoolean } from "@/hooks/use-local-storage-boolean";
import { useTabLinkContext } from "@/hooks/use-tab-link-context";
import { WEB_FIND_OPEN_EVENT } from "@/lib/find-in-page";
import { findMatches } from "@/lib/keybindings";
import { canShellWeb } from "@/lib/shell";
import { buildWebChordTable } from "@/lib/web-chord-table";
import {
  WEB_NATIVE_ENGINE_DEFAULT,
  WEB_NATIVE_ENGINE_PREF_KEY,
  selectWebEngineKind,
} from "@/lib/web-engine-pref";
import type {
  FrameChromeState,
  WebFrameCapabilities,
  WebFrameEngineHandle,
} from "@/lib/web-frame-engine";
import {
  WEB_ADDRESS_FOCUS_EVENT,
  WEB_INSPECT_EVENT,
  WEB_OPEN_EXTERNAL_EVENT,
  displayForm,
  normalizeAddressInput,
  toProxySrc,
  validateGridWebviewUrl,
  webKindChip,
} from "@/lib/web-url";
import {
  WEB_ZOOM_DEFAULT,
  WEB_ZOOM_EVENT,
  WEB_ZOOM_MAX,
  WEB_ZOOM_MIN,
  readWebZoom,
  stepWebZoom,
  webZoomKeyFor,
  writeWebZoom,
  type WebZoomDirection,
} from "@/lib/web-zoom";
import { applyWheelZoom, clampZoom } from "@/lib/zoom-gesture";
import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { GridSurfaceStateOverlay } from "./grid-surface-state-overlay";

export interface GridWebviewSurfaceProps {
  surface: Surface;
  resource?: Resource;
  reconciled?: ReconciledSurface;
  activeInStack: boolean;
  focused?: boolean;
  shouldReclaimChord?: (e: KeyboardEvent) => boolean;
  onFocusRequest: () => void;
  onUpdateUrl: (url: string) => void;
  onRetry: () => void;
}

const ZOOM_PERSIST_DEBOUNCE_MS = 250;

const DEFAULT_ENGINE_CAPABILITIES: Record<"iframe" | "native", WebFrameCapabilities> = {
  iframe: WEB_FRAME_IFRAME_DEFAULT_CAPABILITIES,
  native: WEB_FRAME_NATIVE_DEFAULT_CAPABILITIES,
};

export function GridWebviewSurface({
  surface,
  resource,
  reconciled,
  activeInStack,
  focused = activeInStack,
  shouldReclaimChord,
  onFocusRequest,
  onUpdateUrl,
  onRetry,
}: GridWebviewSurfaceProps) {
  const isMobile = useIsMobile();
  const { bindings, host: bindingHost } = useKeybindings();
  const [nativeEnabled] = useLocalStorageBoolean(
    WEB_NATIVE_ENGINE_PREF_KEY,
    WEB_NATIVE_ENGINE_DEFAULT,
  );
  const engineKind = selectWebEngineKind(canShellWeb(), nativeEnabled);
  const Engine = engineKind === "native" ? WebFrameNative : WebFrameIframe;

  const storedUrl = resource?.webview?.url ?? "";
  const isEmptyUrl = storedUrl.trim() === "";
  const [addressDraft, setAddressDraft] = useState(storedUrl);
  const [editing, setEditing] = useState(false);
  const [addressError, setAddressError] = useState<string | null>(null);
  const [frameState, setFrameState] = useState<FrameChromeState | null>(null);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState("");
  const [menuOpen, setMenuOpen] = useState(false);

  const addressInputRef = useRef<HTMLInputElement>(null);
  const menuAnchorRef = useRef<HTMLButtonElement>(null);
  const handleRef = useRef<WebFrameEngineHandle | null>(null);
  const interactRef = useRef<(() => void) | undefined>(onFocusRequest);
  interactRef.current = onFocusRequest;
  const reclaimRef = useRef<((e: KeyboardEvent) => boolean) | undefined>(
    shouldReclaimChord,
  );
  reclaimRef.current = shouldReclaimChord;

  useEffect(() => {
    setAddressDraft(storedUrl);
    setAddressError(null);
    setEditing(false);
    setFrameState(null);
  }, [storedUrl]);

  useEffect(() => {
    if (editing) {
      addressInputRef.current?.select();
    }
  }, [editing]);

  const normalizedStored = useMemo(() => {
    if (!storedUrl) return "";
    return toProxySrc(storedUrl);
  }, [storedUrl]);

  // Explicitly destroy outgoing guest before URL slot replacement parks it.
  const prevUrlRef = useRef(storedUrl);
  if (prevUrlRef.current !== storedUrl) {
    const oldUrl = prevUrlRef.current;
    prevUrlRef.current = storedUrl;
    if (oldUrl) {
      handleRef.current?.destroy?.();
    }
  }

  const registerHandle = useCallback(
    (_url: string, handle: WebFrameEngineHandle) => {
      handleRef.current = handle;
    },
    [],
  );
  const unregisterHandle = useCallback((_url: string) => {
    handleRef.current = null;
  }, []);
  const handleState = useCallback((_url: string, next: FrameChromeState) => {
    setFrameState(next);
  }, []);
  const handleLoad = useCallback((_url: string) => {
    setFindQuery("");
  }, []);

  const tabLinkCtx = useTabLinkContext();
  const selfOrigins = useMemo(
    () => [tabLinkCtx.canonicalUrl, tabLinkCtx.windowOrigin],
    [tabLinkCtx.canonicalUrl, tabLinkCtx.windowOrigin],
  );

  const storedValidation = useMemo(() => {
    if (isEmptyUrl) return null;
    const direct = validateGridWebviewUrl(storedUrl, selfOrigins);
    if (!direct.allowed) return direct;
    if (normalizedStored && normalizedStored !== storedUrl) {
      return validateGridWebviewUrl(normalizedStored, selfOrigins);
    }
    return direct;
  }, [isEmptyUrl, storedUrl, normalizedStored, selfOrigins]);

  // Per-origin zoom state
  const zoomBucket = webZoomKeyFor(storedUrl);
  const [zoom, setZoom] = useState(() => readWebZoom(zoomBucket));
  const zoomRef = useRef(zoom);
  zoomRef.current = zoom;
  const zoomBucketRef = useRef(zoomBucket);
  const zoomPersistTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const cancelZoomPersist = useCallback(() => {
    if (zoomPersistTimerRef.current !== null) {
      clearTimeout(zoomPersistTimerRef.current);
      zoomPersistTimerRef.current = null;
    }
  }, []);

  const flushZoomPersist = useCallback(() => {
    if (zoomPersistTimerRef.current === null) return;
    cancelZoomPersist();
    writeWebZoom(zoomBucketRef.current, zoomRef.current);
  }, [cancelZoomPersist]);

  useEffect(() => flushZoomPersist, [flushZoomPersist]);

  useEffect(() => {
    if (zoomBucketRef.current === zoomBucket) return;
    flushZoomPersist();
    zoomBucketRef.current = zoomBucket;
    const seeded = readWebZoom(zoomBucket);
    zoomRef.current = seeded;
    setZoom(seeded);
  }, [zoomBucket, flushZoomPersist]);

  const applyZoom = useCallback(
    (direction: WebZoomDirection) => {
      const prev = zoomRef.current;
      const next =
        direction === "reset" ? WEB_ZOOM_DEFAULT : stepWebZoom(prev, direction);
      if (next === prev) return;
      cancelZoomPersist();
      zoomRef.current = next;
      writeWebZoom(zoomBucket, next);
      setZoom(next);
    },
    [zoomBucket, cancelZoomPersist],
  );
  const applyZoomRef = useRef(applyZoom);
  applyZoomRef.current = applyZoom;

  const applyZoomFactor = useCallback((next: number) => {
    const clamped = clampZoom(next, WEB_ZOOM_MIN, WEB_ZOOM_MAX);
    if (clamped === zoomRef.current) return;
    zoomRef.current = clamped;
    setZoom(clamped);
    if (zoomPersistTimerRef.current !== null) {
      clearTimeout(zoomPersistTimerRef.current);
    }
    zoomPersistTimerRef.current = setTimeout(() => {
      zoomPersistTimerRef.current = null;
      writeWebZoom(zoomBucketRef.current, zoomRef.current);
    }, ZOOM_PERSIST_DEBOUNCE_MS);
  }, []);
  const applyZoomFactorRef = useRef(applyZoomFactor);
  applyZoomFactorRef.current = applyZoomFactor;

  const wireGestureListeners = useCallback(
    (target: Document | HTMLElement) => {
      let gestureBase = zoomRef.current;
      const onWheel = (e: Event) => {
        const wheel = e as Partial<WheelEvent>;
        if (typeof wheel.deltaY !== "number") return;
        if (!wheel.ctrlKey && !wheel.metaKey) return;
        e.preventDefault();
        applyZoomFactorRef.current(
          applyWheelZoom(zoomRef.current, wheel.deltaY, WEB_ZOOM_MIN, WEB_ZOOM_MAX),
        );
      };
      const onGestureStart = (e: Event) => {
        e.preventDefault();
        gestureBase = zoomRef.current;
      };
      const onGestureChange = (e: Event) => {
        const scale = (e as { scale?: unknown }).scale;
        if (typeof scale !== "number") return;
        e.preventDefault();
        applyZoomFactorRef.current(gestureBase * scale);
      };
      target.addEventListener("wheel", onWheel, { passive: false, capture: true });
      target.addEventListener("gesturestart", onGestureStart);
      target.addEventListener("gesturechange", onGestureChange);
      return () => {
        target.removeEventListener("wheel", onWheel, { capture: true });
        target.removeEventListener("gesturestart", onGestureStart);
        target.removeEventListener("gesturechange", onGestureChange);
      };
    },
    [],
  );

  // Find-in-page integration
  const findWasOpenRef = useRef(false);
  useEffect(() => {
    const handle = handleRef.current;
    if (!findOpen || isEmptyUrl) {
      if (findWasOpenRef.current) handle?.stopFind();
      findWasOpenRef.current = false;
      return;
    }
    findWasOpenRef.current = true;
    if (!handle) return;
    if (findQuery !== "") {
      handle.find(findQuery, { forward: true, findNext: false });
    } else {
      handle.stopFind();
    }
  }, [findOpen, findQuery, isEmptyUrl, normalizedStored]);

  const stepFind = useCallback(
    (forward: boolean) => {
      handleRef.current?.find(findQuery, { forward, findNext: true });
    },
    [findQuery],
  );

  const rawAddress = frameState?.trackedLocation ?? storedUrl;

  const canOpenExternal = useMemo(() => {
    if (isEmptyUrl) return false;
    try {
      const u = new URL(rawAddress, window.location.origin);
      return u.protocol === "http:" || u.protocol === "https:";
    } catch {
      return false;
    }
  }, [isEmptyUrl, rawAddress]);

  const handleOpenExternal = useCallback(() => {
    if (!rawAddress) return;
    window.open(rawAddress, "_blank", "noopener,noreferrer");
  }, [rawAddress]);

  const handleInspect = useCallback(() => {
    handleRef.current?.openDevTools?.();
  }, []);

  // Wire focused web tile shortcuts & document CustomEvents
  const activeFocused = Boolean(focused && activeInStack);
  useEffect(() => {
    if (!activeFocused) return;
    const onFindOpen = () => {
      if (!isEmptyUrl) setFindOpen(true);
    };
    const onAddressFocus = () => {
      addressInputRef.current?.focus();
      addressInputRef.current?.select();
    };
    const onOpenExternalEvent = () => {
      if (!isEmptyUrl) handleOpenExternal();
    };
    const onInspectEvent = () => {
      if (!isEmptyUrl) handleInspect();
    };
    const onZoomEvent = (e: Event) => {
      if (isEmptyUrl) return;
      const direction = (e as CustomEvent<{ direction?: unknown }>).detail?.direction;
      if (direction === "in" || direction === "out" || direction === "reset") {
        applyZoomRef.current(direction);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      const matches = findMatches(e, bindings, bindingHost.platform);
      if (!isEmptyUrl && matches.some((b) => b.actionId === "web-find")) {
        e.preventDefault();
        e.stopPropagation();
        setFindOpen(true);
        return;
      }
      if (matches.some((b) => b.actionId === "web-address")) {
        e.preventDefault();
        e.stopPropagation();
        addressInputRef.current?.focus();
        addressInputRef.current?.select();
      }
    };

    document.addEventListener(WEB_FIND_OPEN_EVENT, onFindOpen);
    document.addEventListener(WEB_ADDRESS_FOCUS_EVENT, onAddressFocus);
    document.addEventListener(WEB_OPEN_EXTERNAL_EVENT, onOpenExternalEvent);
    document.addEventListener(WEB_INSPECT_EVENT, onInspectEvent);
    document.addEventListener(WEB_ZOOM_EVENT, onZoomEvent);
    window.addEventListener("keydown", onKeyDown, { capture: true });
    return () => {
      document.removeEventListener(WEB_FIND_OPEN_EVENT, onFindOpen);
      document.removeEventListener(WEB_ADDRESS_FOCUS_EVENT, onAddressFocus);
      document.removeEventListener(WEB_OPEN_EXTERNAL_EVENT, onOpenExternalEvent);
      document.removeEventListener(WEB_INSPECT_EVENT, onInspectEvent);
      document.removeEventListener(WEB_ZOOM_EVENT, onZoomEvent);
      window.removeEventListener("keydown", onKeyDown, { capture: true });
    };
  }, [
    activeFocused,
    bindings,
    bindingHost.platform,
    handleInspect,
    handleOpenExternal,
    isEmptyUrl,
  ]);

  const chordTable = useMemo(
    () => buildWebChordTable(bindings, bindingHost.platform),
    [bindings, bindingHost.platform],
  );

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const candidate = normalizeAddressInput(addressDraft);
    const verdict = validateGridWebviewUrl(candidate, selfOrigins);
    if (!verdict.allowed) {
      setAddressError(verdict.reason);
      return;
    }
    setAddressError(null);
    setEditing(false);
    addressInputRef.current?.blur();
    onUpdateUrl(candidate);
  };

  const isBlocked = Boolean(
    (storedValidation && !storedValidation.allowed) ||
      reconciled?.state === "blocked",
  );
  const overlayState = useMemo(() => {
    if (isEmptyUrl) return null;
    if (isBlocked) return "blocked" as const;
    if (reconciled?.state === "unreachable") return "unreachable" as const;
    if (frameState?.tileError) {
      return frameState.tileError.kind === "refused"
        ? ("blocked" as const)
        : ("unreachable" as const);
    }
    return null;
  }, [isEmptyUrl, isBlocked, frameState?.tileError, reconciled?.state]);

  const supports =
    frameState?.supports ?? DEFAULT_ENGINE_CAPABILITIES[engineKind];
  const canGoBack = frameState?.canGoBack ?? supports.history;
  const canGoForward = frameState?.canGoForward ?? supports.history;
  const kindChip = !isEmptyUrl ? webKindChip(storedUrl) : null;

  return (
    <div
      className="h-full w-full min-h-0 min-w-0 flex flex-col bg-bg-primary"
      data-testid={`grid-webview-surface-${surface.id}`}
      data-web-engine={engineKind}
      onPointerDown={onFocusRequest}
    >
      <TipGroup>
        <div className="relative flex items-center gap-0.5 px-1.5 h-[33px] border-b rk-card-border bg-bg-card shrink-0">
          {!isMobile && !isEmptyUrl && supports.history && (
            <>
              <Tip label="Back" placement="top">
                <button
                  type="button"
                  title="Back"
                  aria-label="Back"
                  disabled={!canGoBack}
                  onClick={() => handleRef.current?.back()}
                  className="shrink-0 w-7 h-7 flex items-center justify-center rounded text-text-secondary enabled:hover:bg-bg-inset enabled:hover:text-text-primary disabled:opacity-50"
                >
                  <WebBackGlyph />
                </button>
              </Tip>
              <Tip label="Forward" placement="top">
                <button
                  type="button"
                  title="Forward"
                  aria-label="Forward"
                  disabled={!canGoForward}
                  onClick={() => handleRef.current?.forward()}
                  className="shrink-0 w-7 h-7 flex items-center justify-center rounded text-text-secondary enabled:hover:bg-bg-inset enabled:hover:text-text-primary disabled:opacity-50"
                >
                  <WebForwardGlyph />
                </button>
              </Tip>
            </>
          )}

          <Tip label="Refresh" placement="top">
            <button
              type="button"
              title="Refresh"
              aria-label="Refresh"
              disabled={isEmptyUrl}
              onClick={() => handleRef.current?.reload()}
              className="shrink-0 w-7 h-7 flex items-center justify-center rounded hover:bg-bg-inset text-text-secondary hover:text-text-primary disabled:opacity-50"
            >
              <RefreshGlyph />
            </button>
          </Tip>

          <form
            onSubmit={handleSubmit}
            className="flex-1 min-w-0 flex items-center gap-1.5 h-6 mx-1 px-1 rounded border border-transparent bg-bg-inset text-[11.5px] focus-within:border-accent-green"
          >
            {kindChip !== null && (
              <span
                data-testid="web-kind-chip"
                className={`shrink-0 rounded border px-1.5 text-[10px] ${kindChip.cls}`}
              >
                {kindChip.text}
              </span>
            )}
            <input
              ref={addressInputRef}
              type="text"
              value={
                isEmptyUrl || editing
                  ? addressDraft
                  : displayForm(rawAddress)
              }
              onFocus={() => {
                setAddressDraft(rawAddress || storedUrl);
                setEditing(true);
              }}
              onBlur={() => {
                setEditing(false);
                setAddressDraft(storedUrl);
              }}
              onChange={(e) => {
                setAddressDraft(e.target.value);
                if (addressError) setAddressError(null);
              }}
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  e.preventDefault();
                  setEditing(false);
                  setAddressDraft(storedUrl);
                  setAddressError(null);
                  addressInputRef.current?.blur();
                }
              }}
              aria-label="Webview URL"
              data-testid={`grid-webview-url-${surface.id}`}
              placeholder="localhost:3000 · /present/… · https://…"
              spellCheck={false}
              className="flex-1 min-w-0 bg-transparent text-xs font-mono text-text-primary px-1 py-0 outline-none"
            />
          </form>

          {!isEmptyUrl && zoom !== 1 && (
            <button
              type="button"
              data-testid="web-zoom-chip"
              aria-label="Reset zoom to 100%"
              onClick={() => applyZoom("reset")}
              className="shrink-0 rounded-[3px] border border-border bg-bg-inset px-[5px] text-[10px] tabular-nums text-text-secondary hover:text-text-primary"
            >
              {Math.round(zoom * 100)}%
            </button>
          )}

          {!isMobile && !isEmptyUrl && (
            <>
              <Tip label="Find in page" placement="top">
                <button
                  type="button"
                  aria-label="Find in page"
                  aria-pressed={findOpen}
                  onClick={() => setFindOpen((o) => !o)}
                  className={`shrink-0 w-7 h-7 flex items-center justify-center rounded hover:bg-bg-inset hover:text-text-primary ${findOpen ? "text-accent-green" : "text-text-secondary"}`}
                >
                  <FindGlyph />
                </button>
              </Tip>
              {canOpenExternal && (
                <Tip label="Open in browser" placement="top">
                  <button
                    type="button"
                    title="Open in browser"
                    aria-label="Open in browser"
                    onClick={handleOpenExternal}
                    className="shrink-0 w-7 h-7 flex items-center justify-center rounded hover:bg-bg-inset text-text-secondary hover:text-text-primary"
                  >
                    <OpenExternalGlyph />
                  </button>
                </Tip>
              )}
            </>
          )}

          {!isEmptyUrl && (
            <>
              <Tip label="More actions" placement="top">
                <button
                  ref={menuAnchorRef}
                  type="button"
                  aria-label="More actions"
                  aria-haspopup="menu"
                  aria-expanded={menuOpen}
                  onClick={() => setMenuOpen((o) => !o)}
                  className="shrink-0 w-7 h-7 flex items-center justify-center rounded hover:bg-bg-inset text-text-secondary hover:text-text-primary"
                >
                  <MoreGlyph />
                </button>
              </Tip>
              {menuOpen && (
                <WebOverflowMenu
                  anchorRef={menuAnchorRef}
                  supports={supports}
                  canGoBack={canGoBack}
                  canGoForward={canGoForward}
                  mobile={isMobile}
                  zoom={zoom}
                  onZoom={applyZoom}
                  onBack={() => handleRef.current?.back()}
                  onForward={() => handleRef.current?.forward()}
                  onFind={() => setFindOpen((o) => !o)}
                  onOpenExternal={handleOpenExternal}
                  onInspect={handleInspect}
                  onClose={() => setMenuOpen(false)}
                />
              )}
            </>
          )}
        </div>
      </TipGroup>

      {addressError && (
        <div className="px-2 py-1 text-[11px] font-mono text-red-400 bg-bg-inset border-b border-border">
          {addressError}
        </div>
      )}

      {findOpen && !isEmptyUrl && (
        <FindBar
          query={findQuery}
          matchIndex={frameState?.find?.active ?? 0}
          matchCount={frameState?.find?.total ?? 0}
          onQueryChange={setFindQuery}
          onNext={() => stepFind(true)}
          onPrev={() => stepFind(false)}
          onClose={() => setFindOpen(false)}
          disabled={!supports.find}
          statusText={
            !supports.find ? "page is cross-origin — find unavailable" : undefined
          }
          placeholder="Find in page"
          testId="web-find-bar"
        />
      )}

      {frameState?.loading && !isEmptyUrl && !overlayState && (
        <div
          className="rk-web-progress"
          aria-hidden="true"
          data-testid="web-load-progress"
        >
          <div className="rk-web-progress-track" />
        </div>
      )}

      <div className="flex-1 min-h-0 relative">
        {isEmptyUrl ? (
          <div
            data-testid="grid-webview-empty"
            className="h-full w-full flex flex-col items-center justify-center gap-1 px-6 py-6 bg-bg-primary overflow-y-auto font-mono"
          >
            <span
              className="text-[26px] tracking-widest text-text-secondary/55 select-none mb-2"
              aria-hidden="true"
            >
              ://
            </span>
            <span className="text-text-primary text-[13px]">
              Open a page or local preview
            </span>
            <span className="text-text-secondary text-[11px] text-center mb-4">
              enter an address in the bar above to load it in this webview:
            </span>
            <div className="flex flex-col gap-2 w-full max-w-[380px] text-[11.5px] text-text-secondary">
              <div className="flex gap-2 items-start">
                <span className="text-accent-green select-none" aria-hidden="true">
                  ⇄
                </span>
                <span>
                  <code className="bg-bg-inset border border-border rounded px-1 text-text-primary">
                    localhost:3000
                  </code>{" "}
                  — preview a local dev server via HexoKit proxy
                </span>
              </div>
              <div className="flex gap-2 items-start">
                <span className="text-accent-green select-none" aria-hidden="true">
                  ❯
                </span>
                <span>
                  <code className="bg-bg-inset border border-border rounded px-1 text-text-primary">
                    /present/…
                  </code>{" "}
                  — view presented HTML, diagrams, or artifacts
                </span>
              </div>
              <div className="flex gap-2 items-start">
                <span className="text-accent-green select-none" aria-hidden="true">
                  ↗
                </span>
                <span>
                  <code className="bg-bg-inset border border-border rounded px-1 text-text-primary">
                    https://…
                  </code>{" "}
                  — open external docs or dashboards
                </span>
              </div>
            </div>
            <button
              type="button"
              onClick={() => addressInputRef.current?.focus()}
              className="mt-4 px-3 py-1 rounded border border-border bg-bg-card text-[11px] text-text-secondary hover:text-text-primary hover:border-text-secondary"
            >
              Focus address bar
            </button>
          </div>
        ) : (
          <>
            {!isBlocked && (
              <Engine
                key={`${engineKind}:${storedUrl}`}
                url={storedUrl}
                active={activeInStack}
                zoom={zoom}
                wireGestureListeners={wireGestureListeners}
                onState={handleState}
                onLoad={handleLoad}
                registerHandle={registerHandle}
                unregisterHandle={unregisterHandle}
                interactRef={interactRef}
                reclaimRef={reclaimRef}
                onZoomStep={applyZoom}
                chordTable={chordTable}
                retentionScope={{ server: "grid", windowId: surface.id }}
              />
            )}
            {overlayState && (
              <div className="absolute inset-0 z-10">
                <GridSurfaceStateOverlay
                  state={overlayState}
                  surfaceTitle={surface.title || "Webview"}
                  url={storedUrl}
                  reason={
                    (storedValidation && !storedValidation.allowed
                      ? storedValidation.reason
                      : undefined) ||
                    reconciled?.reason ||
                    (frameState?.tileError && "reason" in frameState.tileError
                      ? frameState.tileError.reason
                      : undefined)
                  }
                  onRetry={() => {
                    setFrameState((prev) =>
                      prev ? { ...prev, tileError: null, loading: true } : null,
                    );
                    handleRef.current?.retry();
                    onRetry();
                  }}
                />
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
