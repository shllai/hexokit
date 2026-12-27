import { Control } from "@/components/control";
import type { SurfaceLiveState, TerminalLiveState } from "@/types/grid";

export type GridOverlayState =
  | TerminalLiveState
  | SurfaceLiveState
  | "disconnected";

export interface GridSurfaceStateOverlayProps {
  state: GridOverlayState;
  surfaceTitle?: string;
  muxId?: string;
  terminalId?: number;
  incarnation?: number;
  cwd?: string;
  argv?: string[];
  exitCode?: number | null;
  signal?: number | null;
  url?: string;
  reason?: string;
  busy?: boolean;
  onRespawn?: () => void;
  onRetry?: () => void;
  onDetach?: () => void;
  onCloseView?: () => void;
  onTerminate?: () => void;
  onRestartService?: () => void;
}

function formatArgv(argv?: string[]): string | null {
  if (!argv || argv.length === 0) return null;
  return argv.join(" ");
}

export function isSafeExternalUrl(url?: string): boolean {
  if (!url) return false;
  try {
    const parsed = new URL(url, window.location.origin);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

export function GridSurfaceStateOverlay({
  state,
  surfaceTitle,
  muxId,
  terminalId,
  incarnation,
  cwd,
  argv,
  exitCode,
  signal,
  url,
  reason,
  busy = false,
  onRespawn,
  onRetry,
  onDetach,
  onCloseView,
  onTerminate,
  onRestartService,
}: GridSurfaceStateOverlayProps) {
  const argvText = formatArgv(argv);

  let heading = "Surface Unavailable";
  let detail = reason || "This surface is not currently ready.";
  let toneClass = "text-text-secondary";

  switch (state) {
    case "restorable":
      heading = "Terminal Restorable";
      detail = `Saved terminal #${terminalId ?? "?"} is ready to restore (next incarnation #${(incarnation ?? 0) + 1}).`;
      toneClass = "text-accent";
      break;
    case "exited":
      heading = "Process Exited";
      detail = [
        exitCode !== undefined && exitCode !== null ? `Exit code ${exitCode}` : null,
        signal !== undefined && signal !== null ? `Signal ${signal}` : null,
      ]
        .filter(Boolean)
        .join(" · ") || "The terminal process has exited.";
      toneClass = "text-amber-400";
      break;
    case "missing":
      heading = "Terminal Missing";
      detail = `Terminal #${terminalId ?? "?"} is absent from live hexomuxd and manifest.json.`;
      toneClass = "text-amber-400";
      break;
    case "daemon_unavailable":
      heading = "Terminal Daemon Unavailable";
      detail = `hexomuxd socket for ${muxId ?? "workspace"} is unreachable. Non-terminal surfaces (Webview, VS Code, GUI) remain unaffected.`;
      toneClass = "text-red-400";
      break;
    case "loading":
      heading = "Connecting…";
      detail = "Reconciling live surface state…";
      toneClass = "text-text-secondary";
      break;
    case "disconnected":
      heading = "Stream Disconnected";
      detail = reason || "Live connection interrupted.";
      toneClass = "text-amber-400";
      break;
    case "blocked":
      heading = "Webview Blocked";
      detail = reason || "This URL scheme or frame policy cannot be embedded inside HexoKit.";
      toneClass = "text-amber-400";
      break;
    case "unreachable":
      heading = "Webview Unreachable";
      detail = reason || "The target page could not be reached.";
      toneClass = "text-red-400";
      break;
    case "code_server_unavailable":
      heading = "VS Code Unavailable";
      detail = reason || "code-server is not running or unreachable on this host.";
      toneClass = "text-amber-400";
      break;
    case "gui_unavailable":
      heading = "GUI Desktop Unavailable";
      detail = reason || "Host GUI runtime is disabled or unreachable.";
      toneClass = "text-amber-400";
      break;
    case "live":
    case "ready":
    case "unattached":
      heading = "Surface Ready";
      detail = "";
      break;
  }

  return (
    <div
      data-testid="grid-surface-overlay"
      data-state={state}
      className="h-full w-full flex items-center justify-center p-4 bg-bg-primary/95 text-text-primary overflow-auto"
    >
      <div className="max-w-md w-full rounded border border-border bg-bg-card p-4 space-y-3 font-mono text-xs">
        <div className="flex items-center justify-between gap-2">
          <span className={`font-semibold uppercase tracking-wide ${toneClass}`}>{heading}</span>
          {surfaceTitle && (
            <span className="text-[11px] text-text-muted truncate max-w-[180px]">
              {surfaceTitle}
            </span>
          )}
        </div>

        <p className="text-text-secondary leading-relaxed">{detail}</p>

        {(cwd || argvText || url || muxId) && (
          <div className="rounded border border-border/70 bg-bg-inset p-2.5 space-y-1 text-[11px] text-text-muted break-all">
            {muxId && (
              <div>
                <span className="text-text-secondary">mux:</span> {muxId}
                {terminalId ? ` · term #${terminalId}` : ""}
                {incarnation ? ` · inc #${incarnation}` : ""}
              </div>
            )}
            {cwd && (
              <div>
                <span className="text-text-secondary">cwd:</span> {cwd}
              </div>
            )}
            {argvText && (
              <div>
                <span className="text-text-secondary">argv:</span> {argvText}
              </div>
            )}
            {url && (
              <div>
                <span className="text-text-secondary">url:</span> {url}
              </div>
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2 pt-1">
          {state === "restorable" && onRespawn && (
            <Control
              variant="wide"
              disabled={busy}
              onClick={onRespawn}
              data-testid="grid-overlay-restore-btn"
              className="px-3 py-1.5 border-accent text-accent hover:bg-accent/10"
            >
              {busy ? "Restoring…" : "Restore PTY"}
            </Control>
          )}

          {(state === "exited" || state === "missing" || state === "daemon_unavailable") &&
            onRespawn && (
              <Control
                variant="wide"
                disabled={busy}
                onClick={onRespawn}
                data-testid="grid-overlay-respawn-btn"
                className="px-3 py-1.5 border-accent text-accent hover:bg-accent/10"
              >
                {busy
                  ? "Starting…"
                  : state === "missing"
                    ? "Recreate from Spawn Spec"
                    : state === "daemon_unavailable"
                      ? "Respawn / Start Daemon"
                      : "Respawn Process"}
              </Control>
            )}

          {onRetry &&
            (state === "daemon_unavailable" ||
              state === "disconnected" ||
              state === "unreachable" ||
              state === "code_server_unavailable" ||
              state === "gui_unavailable") && (
              <Control
                variant="wide"
                disabled={busy}
                onClick={onRetry}
                data-testid="grid-overlay-retry-btn"
                className="px-3 py-1.5"
              >
                {state === "disconnected" ? "Reconnect" : "Retry"}
              </Control>
            )}

          {onRestartService &&
            (state === "code_server_unavailable" || state === "gui_unavailable") && (
              <Control
                variant="wide"
                disabled={busy}
                onClick={onRestartService}
                data-testid="grid-overlay-restart-service-btn"
                className="px-3 py-1.5"
              >
                {state === "code_server_unavailable" ? "Restart code-server" : "Restart GUI"}
              </Control>
            )}

          {(state === "blocked" || state === "unreachable") && isSafeExternalUrl(url) && (
            <Control
              variant="wide"
              onClick={() => window.open(url, "_blank", "noopener,noreferrer")}
              data-testid="grid-overlay-open-external-btn"
              className="px-3 py-1.5"
            >
              Open External
            </Control>
          )}

          {onDetach && (state === "loading" || state === "disconnected") && (
            <Control
              variant="wide"
              disabled={busy}
              onClick={onDetach}
              data-testid="grid-overlay-detach-btn"
              className="px-3 py-1.5"
            >
              Detach View
            </Control>
          )}

          {onCloseView && state === "exited" && (
            <Control
              variant="wide"
              disabled={busy}
              onClick={onCloseView}
              data-testid="grid-overlay-close-btn"
              className="px-3 py-1.5"
            >
              Close View
            </Control>
          )}

          {onTerminate && (state === "restorable" || state === "missing") && (
            <Control
              variant="confirm"
              danger
              disabled={busy}
              onClick={onTerminate}
              data-testid="grid-overlay-terminate-btn"
              className="px-3 py-1.5"
            >
              Terminate
            </Control>
          )}
        </div>
      </div>
    </div>
  );
}
