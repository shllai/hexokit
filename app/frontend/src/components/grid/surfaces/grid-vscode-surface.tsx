import { useMemo, useState } from "react";
import { restartCodeServer } from "@/api/client";
import { CodeSurface, codeServerSrc, codeServerWorkspaceSrc } from "@/components/code-surface";
import { useOptionalCodeServer } from "@/contexts/session-context";
import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { GridSurfaceStateOverlay } from "./grid-surface-state-overlay";

export interface GridVSCodeSurfaceProps {
  surface: Surface;
  resource?: Resource;
  reconciled?: ReconciledSurface;
  defaultCwd?: string;
  shouldReclaimChord?: (e: KeyboardEvent) => boolean;
  onFocusRequest: () => void;
  onRetry: () => void;
}

export function GridVSCodeSurface({
  surface,
  resource,
  reconciled,
  defaultCwd,
  shouldReclaimChord,
  onFocusRequest,
  onRetry,
}: GridVSCodeSurfaceProps) {
  const codeServerSignal = useOptionalCodeServer();
  const [restarting, setRestarting] = useState(false);

  const folder = resource?.vscode?.folder || defaultCwd || "/";
  const workspaceFile = resource?.vscode?.workspace_file;
  const workspaceSrc = useMemo(() => {
    if (workspaceFile) return codeServerWorkspaceSrc(workspaceFile);
    return codeServerSrc(folder);
  }, [folder, workspaceFile]);

  const unavailable =
    reconciled?.state === "code_server_unavailable" ||
    (reconciled?.state === undefined && codeServerSignal?.reachable === false);

  if (unavailable) {
    return (
      <GridSurfaceStateOverlay
        state="code_server_unavailable"
        surfaceTitle={surface.title || "VS Code"}
        cwd={workspaceFile || folder}
        reason={reconciled?.reason}
        busy={restarting}
        onRetry={onRetry}
        onRestartService={() => {
          setRestarting(true);
          void restartCodeServer()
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
      className="h-full w-full min-h-0 min-w-0"
      data-testid={`grid-vscode-surface-${surface.id}`}
      onPointerDown={onFocusRequest}
    >
      <CodeSurface
        gitRoot={folder}
        workspaceSrc={workspaceSrc}
        reachable={reconciled?.state === "ready" || (codeServerSignal?.reachable ?? true)}
        onRestart={restartCodeServer}
        shouldReclaimChord={shouldReclaimChord}
        onInteract={onFocusRequest}
      />
    </div>
  );
}
