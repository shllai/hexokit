// Pure derivation helpers for the tmux Server page's WATCHED zone — the row
// collection and the zone-level stale/tick/operator status. Leaf module in
// the lib/cron-schedule.ts mold: no fetch, no timers; every relative time is
// computed by the caller and passed in as `nowSeconds` so the zone re-derives
// on the SSE cadence alone.

import { DAEMON_SERVER } from "@/api/client";
import { isGhostWindow } from "@/contexts/optimistic-context";
import { isWaiting } from "@/lib/waiting";
import type { OperatorTrackedItem, ProjectSession, WindowInfo } from "@/types";

/** One Tasks row: a `worker` row is a tracked item whose `windowId`
 *  resolves to a live non-ghost window in `sessions` (its window facets render
 *  through the watched row and it navigates); every other item — pane-less
 *  (note / queued fab-change / github-pr / shell / task) or a pane no window
 *  carries — is an `item` row. `server` identifies the owning workspace when
 *  aggregated host-wide. */
export type TrackedRow =
  | { kind: "worker"; item: OperatorTrackedItem; session: string; win: WindowInfo; done: boolean; server?: string }
  | { kind: "item"; item: OperatorTrackedItem; done: boolean; server?: string };

/** One watched row per non-ghost window with `monitored === true` (the pane
 *  join of the operator state file's tracked list, done items excluded),
 *  ordered by session order then window index. The Server page WATCHED zone's
 *  workers view renders through it; the quake terminal's Tasks segment
 *  renders through `collectTrackedRows` and reaches for this only as its
 *  older-backend fallback (`watchedWorkerRows`). */
export function collectWatchedRows(
  sessions: ProjectSession[],
): { session: string; win: WindowInfo }[] {
  const rows: { session: string; win: WindowInfo }[] = [];
  for (const session of sessions) {
    const windows = [...session.windows].sort((a, b) => a.index - b.index);
    for (const win of windows) {
      if (win.monitored === true && !isGhostWindow(win)) {
        rows.push({ session: session.name, win });
      }
    }
  }
  return rows;
}

/** `collectWatchedRows` lifted into `worker` rows with the identity facets
 *  synthesized from the window's `monitored*` fields — the WATCHED zone's row
 *  set, and the Tasks segment's fallback when no session carries
 *  `operatorTracked`. One adapter so the two surfaces cannot drift. */
export function watchedWorkerRows(sessions: ProjectSession[]): TrackedRow[] {
  return collectWatchedRows(sessions).map(({ session, win }) => ({
    kind: "worker",
    item: { id: win.monitoredChange ?? "", windowId: win.windowId },
    session,
    win,
    done: false,
  }));
}

/** The Tasks rows: one per tracked item. Order: worker rows first in
 *  session order then window index (the WATCHED zone's order), then item rows
 *  in tracked-list order; within each species live items before done ones.
 *  Returns null when no session carries `operatorTracked` (older backend) so
 *  the caller can fall back to collectWatchedRows. */
export function collectTrackedRows(sessions: ProjectSession[]): TrackedRow[] | null {
  const carrier = sessions.find((s) => s.operatorTracked !== undefined);
  if (!carrier) {
    return null;
  }
  const items = carrier.operatorTracked ?? [];

  const sessionOrder = new Map(sessions.map((s, i) => [s.name, i]));
  const winById = new Map<string, { session: string; win: WindowInfo }>();
  for (const session of sessions) {
    for (const win of session.windows) {
      winById.set(win.windowId, { session: session.name, win });
    }
  }

  const isDone = (item: OperatorTrackedItem) => (item.doneAt ?? 0) > 0;
  const liveWorkers: TrackedRow[] = [];
  const doneWorkers: TrackedRow[] = [];
  const liveItems: TrackedRow[] = [];
  const doneItems: TrackedRow[] = [];
  for (const item of items) {
    const ref = item.windowId !== undefined ? winById.get(item.windowId) : undefined;
    if (ref !== undefined && !isGhostWindow(ref.win)) {
      (isDone(item) ? doneWorkers : liveWorkers).push({
        kind: "worker",
        item,
        session: ref.session,
        win: ref.win,
        done: isDone(item),
      });
    } else {
      (isDone(item) ? doneItems : liveItems).push({ kind: "item", item, done: isDone(item) });
    }
  }
  const workerOrder = (a: TrackedRow, b: TrackedRow) => {
    if (a.kind !== "worker" || b.kind !== "worker") return 0;
    return (
      (sessionOrder.get(a.session) ?? 0) - (sessionOrder.get(b.session) ?? 0) ||
      a.win.index - b.win.index
    );
  };
  liveWorkers.sort(workerOrder);
  doneWorkers.sort(workerOrder);
  return [...liveWorkers, ...doneWorkers, ...liveItems, ...doneItems];
}

/** Prefix of a `by: run` escalation note from the engine or an operator run. */
export const ESCALATION_NOTE_PREFIX = "escalated:";

/** One Needs-you row: the one thing the user is wanted for on a tracked item.
 *  `windowId` is set when the item's pane resolves to a live window (the
 *  `open pane` target). */
export type NeedsYouRow = {
  kind: "waiting" | "escalation";
  id: string;
  action: string;
  detail?: string;
  windowId?: string;
  server?: string;
  updatedAt: number;
};

function splitEscalationNote(text: string): Pick<NeedsYouRow, "action" | "detail"> {
  const lines = text.replaceAll("\r\n", "\n").split("\n");
  const nonBlank = (line: string) => line.trim() !== "";
  const actionIndex = lines.findIndex(nonBlank);
  if (actionIndex === -1) return { action: "" };

  const action = lines[actionIndex].trim();
  const diagnosis = lines.slice(actionIndex + 1);
  const first = diagnosis.findIndex(nonBlank);
  if (first === -1) return { action };

  return { action, detail: diagnosis.slice(first, diagnosis.findLastIndex(nonBlank) + 1).join("\n") };
}

/** The Needs-you band's rows, derived from the tracked rows alone.
 *
 *  - waiting prompt: a live worker row, not done, whose window is `waiting` —
 *    the payload carries no question text, so the action names the window;
 *  - open escalation: a not-done item whose NEWEST note is a
 *    `by: run` `escalated:` note. Anything newer (a user/chat answer, a run
 *    note) or completion clears it — the payload carries only the newest note,
 *    so "still the newest" is the derivable reading of "condition still open".
 *
 *  An item matching both yields one waiting row with the escalation reason
 *  appended. Waiting rows sort first, then escalations; oldest `updatedAt`
 *  first within each kind. */
export function collectNeedsYou(rows: TrackedRow[]): NeedsYouRow[] {
  const waiting: NeedsYouRow[] = [];
  const escalations: NeedsYouRow[] = [];
  for (const row of rows) {
    // An id-less row (the older-backend window fallback) has nothing to note on.
    if (row.done || row.item.id === "") continue;
    const { item } = row;
    const note = item.latestNote;
    const escalation =
      note !== undefined && note.by === "run" && note.text.startsWith(ESCALATION_NOTE_PREFIX)
        ? splitEscalationNote(note.text.slice(ESCALATION_NOTE_PREFIX.length))
        : null;
    const { action: reason, ...detailFields } = escalation ?? { action: null };
    const updatedAt = item.updatedAt ?? 0;
    if (row.kind === "worker" && isWaiting(row.win)) {
      const action = `answer the prompt in ${row.win.name}`;
      waiting.push({
        kind: "waiting",
        id: item.id,
        action: reason ? `${action} · ${reason}` : action,
        ...detailFields,
        windowId: row.win.windowId,
        ...(row.server ? { server: row.server } : {}),
        updatedAt,
      });
    } else if (reason !== null) {
      escalations.push({
        kind: "escalation",
        id: item.id,
        action: reason,
        ...detailFields,
        windowId: row.kind === "worker" ? row.win.windowId : undefined,
        ...(row.server ? { server: row.server } : {}),
        updatedAt,
      });
    }
  }
  const oldestFirst = (a: NeedsYouRow, b: NeedsYouRow) => a.updatedAt - b.updatedAt;
  return [...waiting.sort(oldestFirst), ...escalations.sort(oldestFirst)];
}

/** The watchlist's zone-level derivations: `stale` = any session reports
 *  `operatorStale` (the server's own 15-minute verdict — the frontend never
 *  re-derives the threshold); `tickAgeSeconds` from the max
 *  `operatorLastTickAt` (`null` when no session carries a tick);
 *  `hasOperator` = a tick exists or any window carries `role === "operator"`. */
export function watchlistStatus(
  sessions: ProjectSession[],
  nowSeconds: number,
): { stale: boolean; tickAgeSeconds: number | null; hasOperator: boolean } {
  const stale = sessions.some((s) => s.operatorStale === true);
  const tickAt = sessions.reduce(
    (latest, s) => Math.max(latest, s.operatorLastTickAt ?? 0),
    0,
  );
  const tickAgeSeconds = tickAt > 0 ? Math.max(0, nowSeconds - tickAt) : null;
  const hasOperator =
    tickAt > 0 || sessions.some((s) => s.windows.some((w) => w.role === "operator"));
  return { stale, tickAgeSeconds, hasOperator };
}

/** Aggregate tracked rows and watchlist status across all workspaces + rk-daemon,
 *  deduplicating host-wide items by `id` (preferring live worker rows). */
export function collectAllWorkspaceTrackedRows(
  sessionsByServer: ReadonlyMap<string, ProjectSession[]>,
  nowSeconds: number,
): { rows: TrackedRow[]; stale: boolean; tickAgeSeconds: number | null; hasOperator: boolean } {
  const orderedServers = Array.from(sessionsByServer.keys()).sort((a, b) => {
    if (a === DAEMON_SERVER && b !== DAEMON_SERVER) return 1;
    if (b === DAEMON_SERVER && a !== DAEMON_SERVER) return -1;
    return a.localeCompare(b);
  });

  const rows: TrackedRow[] = [];
  const seenById = new Map<string, number>();
  let stale = false;
  let latestTickAt = 0;
  let hasOperator = false;

  for (const srv of orderedServers) {
    const srvSessions = sessionsByServer.get(srv) ?? [];
    const status = watchlistStatus(srvSessions, nowSeconds);
    if (status.stale) stale = true;
    if (status.hasOperator) hasOperator = true;
    for (const s of srvSessions) {
      latestTickAt = Math.max(latestTickAt, s.operatorLastTickAt ?? 0);
    }

    const srvRows = collectTrackedRows(srvSessions) ?? watchedWorkerRows(srvSessions);
    for (const row of srvRows) {
      const tagged: TrackedRow = { ...row, server: srv };
      if (row.item.id !== "") {
        const existingIdx = seenById.get(row.item.id);
        if (existingIdx !== undefined) {
          if (rows[existingIdx].kind !== "worker" && tagged.kind === "worker") {
            rows[existingIdx] = tagged;
          }
          continue;
        }
        seenById.set(row.item.id, rows.length);
      }
      rows.push(tagged);
    }
  }

  const tickAgeSeconds = latestTickAt > 0 ? Math.max(0, nowSeconds - latestTickAt) : null;
  return { rows, stale, tickAgeSeconds, hasOperator };
}
