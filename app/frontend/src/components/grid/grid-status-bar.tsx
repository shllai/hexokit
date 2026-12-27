import type {
  DaemonHealth,
  ReconciledSurface,
  Surface,
  WorkspaceDoc,
} from "@/types/grid";

export interface GridStatusBarProps {
  workspace: WorkspaceDoc | null;
  daemonHealth?: DaemonHealth;
  focusedSurface?: Surface | null;
  focusedReconciled?: ReconciledSurface | null;
  onOpenShortcuts: () => void;
}

export function GridStatusBar({
  workspace,
  daemonHealth,
  focusedSurface,
  focusedReconciled,
  onOpenShortcuts,
}: GridStatusBarProps) {
  const muxLabel = !workspace
    ? "no workspace"
    : !daemonHealth
      ? "mux: stopped (lazy)"
      : daemonHealth.reachable
        ? `mux: live (${daemonHealth.mux_id})`
        : `mux: unavailable (${daemonHealth.mux_id})`;

  const term = focusedReconciled?.terminal;

  return (
    <footer
      data-testid="grid-status-bar"
      className="h-6 shrink-0 px-3 border-t border-border bg-bg-chrome flex items-center justify-between gap-3 text-[11px] font-mono text-text-muted overflow-hidden"
    >
      <div className="flex items-center gap-3 min-w-0 truncate">
        {workspace && (
          <span className="text-text-secondary">
            {workspace.slug} · rev {workspace.rev}
          </span>
        )}
        <span
          className={
            daemonHealth?.reachable
              ? "text-accent"
              : daemonHealth
                ? "text-red-400"
                : "text-text-muted"
          }
        >
          {muxLabel}
        </span>
        {focusedSurface && (
          <span className="hidden sm:inline truncate">
            {focusedSurface.id} · {focusedSurface.resource_id}
            {term ? ` · term #${term.terminal_id} · inc #${term.incarnation}` : ""}
          </span>
        )}
      </div>

      <button
        type="button"
        onClick={onOpenShortcuts}
        data-testid="grid-shortcuts-trigger"
        className="shrink-0 px-1.5 py-0.5 rounded border border-border hover:border-text-secondary text-text-secondary hover:text-text-primary"
        title="Grid keyboard shortcuts (?)"
      >
        ? shortcuts
      </button>
    </footer>
  );
}
