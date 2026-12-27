import { NeedsYouBand } from "@/components/needs-you-band";
import { useTransientStatus } from "@/components/operator-note-composer";
import { WatchedTable } from "@/components/watched-table";
import {
  collectAllWorkspaceTrackedRows,
  collectNeedsYou,
  collectTrackedRows,
  watchedWorkerRows,
  watchlistStatus,
} from "@/components/server-watched-zone/model";
import { formatDuration } from "@/lib/format";
import type { ProjectSession } from "@/types";

export function WatchedTasks({
  server,
  sessions,
  sessionsByServer,
  onNavigate,
  dense = false,
  hasHostOperator,
}: {
  server: string;
  sessions: ProjectSession[];
  /** Supplied when `server === "all"` to aggregate across all workspaces + rk-daemon. */
  sessionsByServer?: ReadonlyMap<string, ProjectSession[]>;
  onNavigate: (windowId: string, rowServer?: string) => void;
  /** Quake terminal variant: tighter cell/header padding; the six columns stay. */
  dense?: boolean;
  /** Singleton Host Operator presence (rk-daemon) when known. */
  hasHostOperator?: boolean;
}) {
  const nowSeconds = Math.floor(Date.now() / 1000);
  const aggregated =
    server === "all" && sessionsByServer
      ? collectAllWorkspaceTrackedRows(sessionsByServer, nowSeconds)
      : null;
  const singleStatus = watchlistStatus(sessions, nowSeconds);
  const stale = aggregated ? aggregated.stale : singleStatus.stale;
  const tickAgeSeconds = aggregated ? aggregated.tickAgeSeconds : singleStatus.tickAgeSeconds;
  const hasOperator =
    hasHostOperator ?? (aggregated ? aggregated.hasOperator : singleStatus.hasOperator);
  // Older-backend fallback: no `operatorTracked` on any session ⇒ the
  // monitored-derived worker rows.
  const rows = aggregated
    ? aggregated.rows
    : (collectTrackedRows(sessions) ?? watchedWorkerRows(sessions));

  const needs = collectNeedsYou(rows);
  const [noteStatus, showNoteStatus] = useTransientStatus();

  const watched = rows.filter((row) => row.kind === "worker" && !row.done).length;

  const hint = !server
    ? "no workspace resolved — watchlist unavailable"
    : rows.length > 0
      ? null
      : !hasOperator
        ? "No host operator running"
        : "No tracked items";

  return (
    <div className="flex-1 min-h-0 flex flex-col" data-testid="watched-tasks">
      {stale && (
        <div
          className="shrink-0 border-b border-border px-3 py-2 text-xs text-signal-yellow"
          role="status"
          data-testid="watched-tasks-banner"
        >
          {tickAgeSeconds !== null
            ? `operator loop — last check ${formatDuration(tickAgeSeconds)} ago`
            : "operator loop — no recent check"}
        </div>
      )}
      <NeedsYouBand
        rows={needs}
        server={server}
        onNavigate={onNavigate}
        onSaved={showNoteStatus}
      />
      {noteStatus !== null && (
        <div
          className="shrink-0 px-3 pt-2 text-xs font-mono text-accent-green"
          role="status"
          data-testid="needs-you-status"
        >
          {noteStatus}
        </div>
      )}
      {hint !== null ? (
        <div
          className="flex-1 min-h-0 flex items-center justify-center px-4 text-xs text-text-secondary"
          data-testid="watched-tasks-hint"
        >
          {hint}
        </div>
      ) : (
        <>
          <div
            className="shrink-0 px-3 pt-2 text-xs text-text-secondary font-mono"
            data-testid="watched-tasks-summary"
          >
            {rows.length} tracked · {watched} watched
          </div>
          <div className="flex-1 min-h-0 overflow-y-auto px-3 py-2">
            <WatchedTable
              rows={rows}
              stale={stale}
              nowSeconds={nowSeconds}
              onNavigate={onNavigate}
              server={server}
              dense={dense}
            />
          </div>
        </>
      )}
    </div>
  );
}
