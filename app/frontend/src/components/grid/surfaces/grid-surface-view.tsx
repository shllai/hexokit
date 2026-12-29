import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { GridGUISurface } from "./grid-gui-surface";
import { GridTerminalSurface } from "./grid-terminal-surface";
import { GridVSCodeSurface } from "./grid-vscode-surface";
import { GridWebviewSurface } from "./grid-webview-surface";

export interface GridSurfaceViewProps {
  surface: Surface;
  resource?: Resource;
  reconciled?: ReconciledSurface;
  defaultCwd?: string;
  activeInStack: boolean;
  focused: boolean;
  guiCapture: boolean;
  mutating?: boolean;
  shouldReclaimChord?: (kind: Surface["kind"], e: KeyboardEvent) => boolean;
  onFocusRequest: () => void;
  onRespawn: (resourceId: string) => void;
  onRetry: () => void;
  onDetach: (surfaceId: string) => void;
  onCloseView: (surfaceId: string) => void;
  onTerminate: (surfaceId: string) => void;
  onUpdateWebviewUrl: (surfaceId: string, url: string) => void;
  onToggleGuiCapture: () => void;
}

export function GridSurfaceView({
  surface,
  resource,
  reconciled,
  defaultCwd,
  activeInStack,
  focused,
  guiCapture,
  mutating = false,
  shouldReclaimChord,
  onFocusRequest,
  onRespawn,
  onRetry,
  onDetach,
  onCloseView,
  onTerminate,
  onUpdateWebviewUrl,
  onToggleGuiCapture,
}: GridSurfaceViewProps) {
  switch (surface.kind) {
    case "terminal":
      return (
        <GridTerminalSurface
          surface={surface}
          resource={resource}
          reconciled={reconciled}
          activeInStack={activeInStack}
          focused={focused}
          mutating={mutating}
          onFocusRequest={onFocusRequest}
          onRespawn={() => onRespawn(surface.resource_id)}
          onRetry={onRetry}
          onDetach={() => onDetach(surface.id)}
          onCloseView={() => onCloseView(surface.id)}
          onTerminate={() => onTerminate(surface.id)}
        />
      );
    case "webview":
      return (
        <GridWebviewSurface
          surface={surface}
          resource={resource}
          reconciled={reconciled}
          activeInStack={activeInStack}
          focused={focused}
          shouldReclaimChord={
            shouldReclaimChord ? (e) => shouldReclaimChord("webview", e) : undefined
          }
          onFocusRequest={onFocusRequest}
          onUpdateUrl={(url) => onUpdateWebviewUrl(surface.id, url)}
          onRetry={onRetry}
        />
      );
    case "vscode":
      return (
        <GridVSCodeSurface
          surface={surface}
          resource={resource}
          reconciled={reconciled}
          defaultCwd={defaultCwd}
          shouldReclaimChord={
            shouldReclaimChord ? (e) => shouldReclaimChord("vscode", e) : undefined
          }
          onFocusRequest={onFocusRequest}
          onRetry={onRetry}
        />
      );
    case "gui":
      return (
        <GridGUISurface
          surface={surface}
          reconciled={reconciled}
          activeInStack={activeInStack}
          focused={focused}
          capture={guiCapture}
          onToggleCapture={onToggleGuiCapture}
          shouldReclaimChord={
            shouldReclaimChord ? (e) => shouldReclaimChord("gui", e) : undefined
          }
          onFocusRequest={onFocusRequest}
          onRetry={onRetry}
        />
      );
  }
}
