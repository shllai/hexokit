import { GridTerminal } from "@/components/grid-terminal/grid-terminal";
import { useOptionalChromeState } from "@/contexts/chrome-context";
import type { StreamPriority } from "@/lib/hexomux/types";
import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { GridSurfaceStateOverlay } from "./grid-surface-state-overlay";

export interface GridTerminalSurfaceProps {
  surface: Surface;
  resource?: Resource;
  reconciled?: ReconciledSurface;
  activeInStack: boolean;
  focused: boolean;
  mutating?: boolean;
  onFocusRequest: () => void;
  onRespawn: () => void;
  onRetry: () => void;
  onDetach: () => void;
  onCloseView: () => void;
  onTerminate: () => void;
}

export function GridTerminalSurface({
  surface,
  resource,
  reconciled,
  activeInStack,
  focused,
  mutating = false,
  onFocusRequest,
  onRespawn,
  onRetry,
  onDetach,
  onCloseView,
  onTerminate,
}: GridTerminalSurfaceProps) {
  const chrome = useOptionalChromeState();
  const fontSize = chrome?.terminalFontSize ?? 13;

  const term = reconciled?.terminal;
  const termRes = resource?.terminal;

  if (!term) {
    return (
      <GridSurfaceStateOverlay
        state={termRes ? "loading" : "missing"}
        surfaceTitle={surface.title || "Terminal"}
        muxId={termRes?.mux_id}
        terminalId={termRes?.terminal_id}
        incarnation={termRes?.last_incarnation}
        cwd={termRes?.spawn?.cwd}
        argv={termRes?.spawn?.argv}
        busy={mutating}
        onRespawn={onRespawn}
        onDetach={onDetach}
        onTerminate={onTerminate}
      />
    );
  }

  if (term.state !== "live") {
    return (
      <GridSurfaceStateOverlay
        state={term.state}
        surfaceTitle={surface.title || term.title || "Terminal"}
        muxId={term.mux_id}
        terminalId={term.terminal_id}
        incarnation={term.incarnation}
        cwd={term.manifest_cwd || term.cwd || termRes?.spawn?.cwd}
        argv={term.manifest_argv || term.argv || termRes?.spawn?.argv}
        exitCode={term.exit_code}
        signal={term.signal}
        reason={reconciled?.reason}
        busy={mutating}
        onRespawn={onRespawn}
        onRetry={onRetry}
        onCloseView={onCloseView}
        onTerminate={onTerminate}
      />
    );
  }

  const priority: StreamPriority = !activeInStack
    ? "paused"
    : focused
      ? "high"
      : "normal";

  return (
    <div
      className="h-full w-full min-h-0 min-w-0 relative"
      data-testid={`grid-terminal-surface-${surface.id}`}
      data-mux-id={term.mux_id}
      data-terminal-id={String(term.terminal_id)}
      data-incarnation={String(term.incarnation)}
      onPointerDown={onFocusRequest}
    >
      <GridTerminal
        muxId={term.mux_id}
        terminalId={term.terminal_id}
        incarnation={term.incarnation}
        focused={focused && activeInStack}
        priority={priority}
        fontSize={fontSize}
        onFocusRequest={onFocusRequest}
        testId={`grid-terminal-${surface.id}`}
      />
    </div>
  );
}
