import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Control } from "@/components/control";
import { WebFrameIframe } from "@/components/web-frame-iframe";
import { useTabLinkContext } from "@/hooks/use-tab-link-context";
import {
  normalizeAddressInput,
  toProxySrc,
  validateGridWebviewUrl,
} from "@/lib/web-url";
import type { FrameChromeState, WebFrameEngineHandle } from "@/lib/web-frame-engine";
import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { GridSurfaceStateOverlay } from "./grid-surface-state-overlay";

export interface GridWebviewSurfaceProps {
  surface: Surface;
  resource?: Resource;
  reconciled?: ReconciledSurface;
  activeInStack: boolean;
  shouldReclaimChord?: (e: KeyboardEvent) => boolean;
  onFocusRequest: () => void;
  onUpdateUrl: (url: string) => void;
  onRetry: () => void;
}

const noopGesture = () => () => {};

export function GridWebviewSurface({
  surface,
  resource,
  reconciled,
  activeInStack,
  shouldReclaimChord,
  onFocusRequest,
  onUpdateUrl,
  onRetry,
}: GridWebviewSurfaceProps) {
  const storedUrl = resource?.webview?.url ?? "";
  const [addressDraft, setAddressDraft] = useState(storedUrl);
  const [addressError, setAddressError] = useState<string | null>(null);
  const [frameState, setFrameState] = useState<FrameChromeState | null>(null);

  useEffect(() => {
    setAddressDraft(storedUrl);
    setAddressError(null);
  }, [storedUrl]);

  const handleRef = useRef<WebFrameEngineHandle | null>(null);
  const interactRef = useRef<(() => void) | undefined>(onFocusRequest);
  interactRef.current = onFocusRequest;
  const reclaimRef = useRef<((e: KeyboardEvent) => boolean) | undefined>(shouldReclaimChord);
  reclaimRef.current = shouldReclaimChord;

  const registerHandle = useCallback((_url: string, handle: WebFrameEngineHandle) => {
    handleRef.current = handle;
  }, []);
  const unregisterHandle = useCallback((_url: string) => {
    handleRef.current = null;
  }, []);
  const handleState = useCallback((_url: string, next: FrameChromeState) => {
    setFrameState(next);
  }, []);
  const handleLoad = useCallback((_url: string) => {
    // No-op: FrameChromeState clears loading on load.
  }, []);

  const normalizedStored = useMemo(() => {
    if (!storedUrl) return "";
    return toProxySrc(storedUrl);
  }, [storedUrl]);

  const tabLinkCtx = useTabLinkContext();
  const selfOrigins = useMemo(
    () => [tabLinkCtx.canonicalUrl, tabLinkCtx.windowOrigin],
    [tabLinkCtx.canonicalUrl, tabLinkCtx.windowOrigin],
  );

  const storedValidation = useMemo(() => {
    if (!storedUrl) return null;
    const direct = validateGridWebviewUrl(storedUrl, selfOrigins);
    if (!direct.allowed) return direct;
    if (normalizedStored && normalizedStored !== storedUrl) {
      return validateGridWebviewUrl(normalizedStored, selfOrigins);
    }
    return direct;
  }, [storedUrl, normalizedStored, selfOrigins]);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const candidate = normalizeAddressInput(addressDraft);
    const verdict = validateGridWebviewUrl(candidate, selfOrigins);
    if (!verdict.allowed) {
      setAddressError(verdict.reason);
      return;
    }
    setAddressError(null);
    onUpdateUrl(candidate);
  };

  const canOpenExternal = useMemo(() => {
    if (!storedUrl) return false;
    try {
      const u = new URL(storedUrl, window.location.origin);
      return u.protocol === "http:" || u.protocol === "https:";
    } catch {
      return false;
    }
  }, [storedUrl]);

  const overlayState = useMemo(() => {
    if (storedValidation && !storedValidation.allowed) return "blocked" as const;
    if (reconciled?.state === "blocked") return "blocked" as const;
    if (reconciled?.state === "unreachable") return "unreachable" as const;
    if (!storedUrl) return "unreachable" as const;
    if (frameState?.tileError) {
      return frameState.tileError.kind === "refused" ? ("blocked" as const) : ("unreachable" as const);
    }
    return null;
  }, [frameState?.tileError, reconciled?.state, storedUrl, storedValidation]);

  return (
    <div
      className="h-full w-full min-h-0 min-w-0 flex flex-col bg-bg-primary"
      data-testid={`grid-webview-surface-${surface.id}`}
      onPointerDown={onFocusRequest}
    >
      <form
        onSubmit={handleSubmit}
        className="flex items-center gap-1 px-2 py-1 border-b border-border bg-bg-card shrink-0"
      >
        <Control
          variant="icon"
          type="button"
          title="Back"
          aria-label="Back"
          disabled={!frameState?.canGoBack}
          onClick={() => handleRef.current?.back()}
          className="h-6 w-6 text-[11px]"
        >
          ◀
        </Control>
        <Control
          variant="icon"
          type="button"
          title="Forward"
          aria-label="Forward"
          disabled={!frameState?.canGoForward}
          onClick={() => handleRef.current?.forward()}
          className="h-6 w-6 text-[11px]"
        >
          ▶
        </Control>
        <Control
          variant="icon"
          type="button"
          title="Reload"
          aria-label="Reload"
          onClick={() => handleRef.current?.reload()}
          className="h-6 w-6 text-[11px]"
        >
          ↻
        </Control>
        <input
          type="text"
          value={addressDraft}
          onChange={(e) => {
            setAddressDraft(e.target.value);
            if (addressError) setAddressError(null);
          }}
          aria-label="Webview URL"
          data-testid={`grid-webview-url-${surface.id}`}
          placeholder="https://… or /proxy/3000/"
          className="flex-1 min-w-0 h-6 px-2 rounded border border-border bg-bg-inset text-xs font-mono text-text-primary focus:outline-none focus:border-accent"
        />
        {canOpenExternal && (
          <Control
            variant="icon"
            type="button"
            title="Open External"
            aria-label="Open External"
            onClick={() => window.open(storedUrl, "_blank", "noopener,noreferrer")}
            className="h-6 w-6 text-[11px]"
          >
            ↗
          </Control>
        )}
      </form>

      {addressError && (
        <div className="px-2 py-1 text-[11px] font-mono text-red-400 bg-bg-inset border-b border-border">
          {addressError}
        </div>
      )}

      <div className="flex-1 min-h-0 relative">
        {overlayState ? (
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
              handleRef.current?.retry();
              onRetry();
            }}
          />
        ) : (
          <WebFrameIframe
            key={normalizedStored}
            url={normalizedStored}
            active={activeInStack}
            zoom={1}
            wireGestureListeners={noopGesture}
            onState={handleState}
            onLoad={handleLoad}
            registerHandle={registerHandle}
            unregisterHandle={unregisterHandle}
            interactRef={interactRef}
            reclaimRef={reclaimRef}
          />
        )}
      </div>
    </div>
  );
}
