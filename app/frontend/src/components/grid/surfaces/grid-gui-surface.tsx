import { Suspense, lazy, useCallback, useMemo, useState } from "react";
import { restartGui } from "@/api/client";
import { Control } from "@/components/control";
import { useOptionalGui, type GuiSignal } from "@/contexts/session-context";
import { useCoarsePointer } from "@/hooks/use-coarse-pointer";
import { useKeybindings } from "@/hooks/use-keybindings";
import { chordHintFor } from "@/lib/keybindings";
import type { GuiPointerMode, GuiQuality, GuiZoom } from "@/lib/gui-posture";
import type { ReconciledSurface, Surface } from "@/types/grid";
import { GridSurfaceStateOverlay } from "./grid-surface-state-overlay";

const LazyGuiSurface = lazy(() => import("@/components/gui-surface"));

export interface GridGUISurfaceProps {
  surface: Surface;
  reconciled?: ReconciledSurface;
  activeInStack: boolean;
  focused: boolean;
  capture: boolean;
  onToggleCapture: () => void;
  shouldReclaimChord?: (e: KeyboardEvent) => boolean;
  onFocusRequest: () => void;
  onRetry: () => void;
}

const FALLBACK_READY_GUI: GuiSignal = {
  id: "host",
  enabled: true,
  backend: "xvfb",
  reachable: true,
  display: ":0",
  width: 1280,
  height: 800,
  viewers: 0,
  wm: "openbox",
  locked: false,
  geometry: "auto",
};

export function GridGUISurface({
  surface,
  reconciled,
  activeInStack,
  focused,
  capture,
  onToggleCapture,
  shouldReclaimChord,
  onFocusRequest,
  onRetry,
}: GridGUISurfaceProps) {
  const guiSignal = useOptionalGui();
  const coarsePointer = useCoarsePointer();
  const { bindings, host } = useKeybindings();

  const [quality, setQuality] = useState<GuiQuality>("balanced");
  const [zoom, setZoom] = useState<GuiZoom>("fit");
  const [pointerMode, setPointerMode] = useState<GuiPointerMode>("touch");
  const [statsVisible, setStatsVisible] = useState(false);
  const [keyBarVisible, setKeyBarVisible] = useState(false);
  const [connected, setConnected] = useState(false);
  const [restarting, setRestarting] = useState(false);

  const releaseHint = useMemo(
    () => chordHintFor("gui-capture-toggle", bindings, host.platform),
    [bindings, host.platform],
  );

  const effectiveGui = useMemo<GuiSignal | null>(() => {
    if (guiSignal && guiSignal.enabled && guiSignal.reachable) {
      return guiSignal;
    }
    if (reconciled?.state === "ready") {
      return FALLBACK_READY_GUI;
    }
    return guiSignal;
  }, [guiSignal, reconciled?.state]);

  const unavailable =
    reconciled?.state === "gui_unavailable" ||
    (reconciled?.state === undefined && (!effectiveGui?.enabled || !effectiveGui?.reachable));

  const handleRestart = useCallback(() => restartGui(), []);
  const handleOpenLogs = useCallback(() => {}, []);

  if (unavailable) {
    return (
      <GridSurfaceStateOverlay
        state="gui_unavailable"
        surfaceTitle={surface.title || "GUI"}
        reason={reconciled?.reason}
        busy={restarting}
        onRetry={onRetry}
        onRestartService={() => {
          setRestarting(true);
          void restartGui()
            .catch(() => undefined)
            .finally(() => {
              setRestarting(false);
              onRetry();
            });
        }}
      />
    );
  }

  return (
    <div
      className="h-full w-full min-h-0 min-w-0 flex flex-col bg-bg-primary"
      data-testid={`grid-gui-surface-${surface.id}`}
      onPointerDown={onFocusRequest}
    >
      <div className="flex items-center justify-between gap-2 px-2 py-1 border-b border-border bg-bg-card shrink-0 text-[11px] font-mono">
        <div className="flex items-center gap-2">
          <span
            className={`inline-block w-2 h-2 rounded-full ${
              connected ? "bg-accent" : "bg-amber-400"
            }`}
          />
          <span className="text-text-secondary">Host GUI</span>
          {capture && (
            <span
              data-testid="grid-gui-capture-banner"
              className="px-1.5 py-0.5 rounded bg-accent/15 text-accent border border-accent/40"
            >
              {releaseHint
                ? `Keyboard captured — press ${releaseHint} to release`
                : "Keyboard captured — click Release Keys to release"}
            </span>
          )}
        </div>
        <Control
          variant="toggle"
          base="px-2 py-0.5 text-[11px] font-mono rounded border"
          pressed={capture}
          onClick={onToggleCapture}
          data-testid="grid-gui-capture-toggle"
          title={
            releaseHint
              ? `Toggle Keyboard Capture (${releaseHint})`
              : "Toggle Keyboard Capture"
          }
        >
          {capture ? "Release Keys" : "Capture Keys"}
        </Control>
      </div>

      <div className="flex-1 min-h-0 relative">
        <Suspense
          fallback={
            <GridSurfaceStateOverlay
              state="loading"
              surfaceTitle={surface.title || "GUI"}
            />
          }
        >
          <LazyGuiSurface
            gui={effectiveGui}
            visible={activeInStack}
            focused={focused && activeInStack}
            coarsePointer={coarsePointer}
            quality={quality}
            statsVisible={statsVisible}
            zoom={zoom}
            pointerMode={pointerMode}
            onZoomChange={setZoom}
            onPointerModeChange={setPointerMode}
            hidpi={false}
            keyBarVisible={keyBarVisible}
            onKeyBarVisibleChange={setKeyBarVisible}
            onQualityChange={setQuality}
            onStatsVisibleChange={setStatsVisible}
            resizeLocked={false}
            onConnectionChange={setConnected}
            onInteract={onFocusRequest}
            shouldReclaimChord={shouldReclaimChord}
            capture={capture}
            onRestart={handleRestart}
            onOpenLogs={handleOpenLogs}
          />
        </Suspense>
      </div>
    </div>
  );
}
