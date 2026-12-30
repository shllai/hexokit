import { DAEMON_SERVER } from "@/api/client";
import {
  dismissOperatorChatChip,
  restoreOperatorChatChip,
  useOperatorChatContext,
} from "@/lib/quake-terminal";

/**
 * The chat-lane context chip — renders the active route context (`window` or
 * `plan`) beside whichever compose surface is active (`QuakeCompose`,
 * `PlanOperatorPane`, or `ComposeStrip`), reading the ONE chat-context store
 * in lib/quake-terminal.ts so all compose surfaces stay in lockstep.
 */
export function OperatorContextChip({
  server,
  compact = false,
  showHostWide = false,
  showRestore = false,
  onNavigate,
}: {
  server: string | null;
  /** Cap the chip's width (the quake launcher's slim box); the compose strip has room. */
  compact?: boolean;
  /** Render the subtle `host-wide` indicator when no route context applies. */
  showHostWide?: boolean;
  /** Render `+ Re-attach context` when the active route context was dismissed. */
  showRestore?: boolean;
  /** When set, tapping a window chip's label navigates back to the subject window. */
  onNavigate?: () => void;
}) {
  const { context, dismissed } = useOperatorChatContext();

  if (context === null) {
    if (!showHostWide) return null;
    return (
      <span
        data-testid="quake-terminal-host-wide"
        className="inline-flex shrink-0 items-center rounded border border-dashed border-border px-1.5 py-0.5 text-[10.5px] text-text-secondary"
      >
        host-wide
      </span>
    );
  }

  if (dismissed) {
    if (!showRestore) return null;
    return (
      <button
        type="button"
        data-testid="quake-terminal-context-restore"
        onClick={restoreOperatorChatChip}
        className="inline-flex shrink-0 items-center gap-1 rounded border border-dashed border-border px-1.5 py-0.5 text-[10.5px] text-text-secondary transition-colors hover:border-text-secondary hover:text-text-primary coarse:min-h-[36px]"
      >
        + Re-attach context
      </button>
    );
  }

  if (context.kind === "window") {
    if (!server || (server !== DAEMON_SERVER && context.server !== server)) return null;
    const labelText = `from: ${context.server}/${context.windowId}${context.name ? ` "${context.name}"` : ""}`;
    return (
      <span
        data-testid="quake-terminal-context"
        className={`inline-flex min-w-0 shrink-0 items-center gap-1 rounded border border-border px-1.5 py-0.5 text-xs text-text-secondary ${
          compact ? "max-w-[20ch]" : ""
        }`}
      >
        {onNavigate ? (
          <button
            type="button"
            aria-label={`Back to ${context.server}/${context.windowId}${context.name ? ` "${context.name}"` : ""}`}
            onClick={onNavigate}
            className="min-w-0 truncate text-left transition-colors hover:text-text-primary coarse:min-h-[36px]"
          >
            {labelText}
          </button>
        ) : (
          <span className="truncate">{labelText}</span>
        )}
        <button
          type="button"
          aria-label="Detach tab context"
          onClick={dismissOperatorChatChip}
          className={`shrink-0 px-0.5 inline-flex items-center justify-center text-text-secondary transition-colors hover:text-text-primary coarse:min-w-[40px] coarse:min-h-[40px] ${
            compact ? "" : "min-w-[24px] min-h-[24px]"
          }`}
        >
          ✕
        </button>
      </span>
    );
  }

  if (context.kind === "workspace") {
    const workspaceLabel = `workspace: ${context.server}`;
    return (
      <span
        data-testid="quake-terminal-context"
        className={`inline-flex min-w-0 shrink-0 items-center gap-1 rounded border border-border px-1.5 py-0.5 text-xs text-text-secondary ${
          compact ? "max-w-[20ch]" : ""
        }`}
      >
        {onNavigate ? (
          <button
            type="button"
            aria-label={`Open workspace ${context.server}`}
            onClick={onNavigate}
            className="min-w-0 truncate text-left transition-colors hover:text-text-primary coarse:min-h-[36px]"
          >
            {workspaceLabel}
          </button>
        ) : (
          <span className="truncate">{workspaceLabel}</span>
        )}
        <button
          type="button"
          aria-label="Detach workspace context"
          onClick={dismissOperatorChatChip}
          className={`shrink-0 px-0.5 inline-flex items-center justify-center text-text-secondary transition-colors hover:text-text-primary coarse:min-w-[40px] coarse:min-h-[40px] ${
            compact ? "" : "min-w-[24px] min-h-[24px]"
          }`}
        >
          ✕
        </button>
      </span>
    );
  }

  const planLabel = `Plan: ${context.name}`;
  return (
    <span
      data-testid="quake-terminal-context"
      className={`inline-flex min-w-0 shrink-0 items-center gap-1 rounded border border-accent/45 bg-accent/10 px-1.5 py-0.5 text-xs text-text-primary ${
        compact ? "max-w-[22ch]" : ""
      }`}
    >
      <span className="truncate">{planLabel}</span>
      <button
        type="button"
        aria-label="Detach plan context"
        onClick={dismissOperatorChatChip}
        className={`shrink-0 px-0.5 inline-flex items-center justify-center text-text-secondary transition-colors hover:text-text-primary coarse:min-w-[40px] coarse:min-h-[40px] ${
          compact ? "" : "min-w-[24px] min-h-[24px]"
        }`}
      >
        ✕
      </button>
    </span>
  );
}
