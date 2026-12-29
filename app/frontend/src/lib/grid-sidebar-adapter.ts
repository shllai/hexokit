import type { PaletteAction } from "@/components/command-palette";
import { resolveCliIcon } from "@/components/cli-icons";
import { collectGridSurfaces, findGridStack } from "@/lib/grid-layout";
import type { ProjectSession, PaneInfo, WindowInfo } from "@/types";
import type {
  ClosedEntry,
  ReconciledHost,
  ReconciledSurface,
  ReconciledTerminal,
  Surface,
  SurfaceKind,
  Tab,
  WorkspaceDoc,
} from "@/types/grid";

const SHELL_NAMES = new Set([
  "sh",
  "-sh",
  "bash",
  "-bash",
  "zsh",
  "-zsh",
  "fish",
  "-fish",
  "dash",
  "-dash",
  "ash",
  "-ash",
  "ksh",
  "-ksh",
  "tcsh",
  "-tcsh",
  "csh",
  "-csh",
  "nu",
  "xonsh",
  "elvish",
  "pwsh",
]);

function commandBasename(raw: string | undefined): string {
  if (!raw) return "";
  const trimmed = raw.trim().replace(/^["']|["']$/g, "");
  if (!trimmed) return "";
  const firstWord = trimmed.split(/\s+/)[0] ?? "";
  const slashIdx = firstWord.lastIndexOf("/");
  return (slashIdx >= 0 ? firstWord.slice(slashIdx + 1) : firstWord).toLowerCase();
}

function isNonShellCommand(raw: string | undefined): boolean {
  const base = commandBasename(raw);
  return base.length > 0 && !SHELL_NAMES.has(base);
}

function parseAgentSessionProvider(agentSession: string | undefined): string | undefined {
  if (!agentSession) return undefined;
  const trimmed = agentSession.trim();
  if (!trimmed) return undefined;
  const colonIdx = trimmed.indexOf(":");
  if (colonIdx > 0) {
    return trimmed.slice(0, colonIdx).trim().toLowerCase() || undefined;
  }
  if (resolveCliIcon(trimmed) !== "agent") {
    return trimmed.toLowerCase();
  }
  return undefined;
}

function isTerminalFailed(term: ReconciledTerminal | undefined): boolean {
  if (!term) return false;
  if (term.agent?.state === "failed") return true;
  if (term.state === "exited") {
    if (term.exit_code !== undefined && term.exit_code !== 0) return true;
    if (term.signal !== undefined && term.signal !== 0) return true;
  }
  return false;
}

function isTerminalCommandRunning(term: ReconciledTerminal | undefined, command: string): boolean {
  if (!term || term.state !== "live") return false;
  if (
    term.foreground_pid !== undefined &&
    term.shell_pid !== undefined &&
    term.foreground_pid !== term.shell_pid
  ) {
    return true;
  }
  return isNonShellCommand(command);
}

/**
 * Execution precedence aligned with `statusDotState`:
 *   5 = waiting, 4 = failed, 3 = working, 2 = unknown, 1 = idle
 */
type SurfaceExecRank = 1 | 2 | 3 | 4 | 5;

function surfaceExecutionRank(
  term: ReconciledTerminal | undefined,
  command: string,
  hasAgent: boolean,
): SurfaceExecRank {
  const agentState = term?.agent?.state;
  if (agentState === "waiting") return 5;
  if (isTerminalFailed(term)) return 4;
  if (hasAgent ? agentState === "active" : isTerminalCommandRunning(term, command)) {
    return 3;
  }
  if (hasAgent && !agentState) return 2;
  return 1;
}

/** Returns true when the tab layout contains at least one terminal surface. */
export function isGridTabTerminalBacked(
  tab: Tab,
  surfaces?: Record<string, Surface>,
  reconciledSurfaces?: Record<string, ReconciledSurface>,
): boolean {
  for (const sfcId of collectGridSurfaces(tab.layout)) {
    if (surfaces?.[sfcId]?.kind === "terminal" || reconciledSurfaces?.[sfcId]?.terminal) {
      return true;
    }
  }
  return false;
}

/** Returns the first non-terminal surface kind when a tab has no terminal surfaces, else null. */
export function primaryNonTerminalKind(
  tab: Tab,
  surfaces?: Record<string, Surface>,
  reconciledSurfaces?: Record<string, ReconciledSurface>,
): SurfaceKind | null {
  if (isGridTabTerminalBacked(tab, surfaces, reconciledSurfaces)) return null;
  for (const sfcId of collectGridSurfaces(tab.layout)) {
    const kind = surfaces?.[sfcId]?.kind ?? reconciledSurfaces?.[sfcId]?.kind;
    if (kind && kind !== "terminal") return kind;
  }
  return null;
}

/**
 * Project a Grid `Tab` + `WorkspaceDoc` + `ReconciledSurface` map onto `main`'s
 * `WindowInfo` contract so `StatusDot` and `lib/tab-unread` drive Grid tab
 * rows with identical Execution and Attention semantics.
 */
export function gridTabToWindowInfo(
  tab: Tab,
  workspace: WorkspaceDoc,
  reconciledSurfaces?: Record<string, ReconciledSurface>,
  isActive = false,
): WindowInfo {
  const sfcIds = collectGridSurfaces(tab.layout);
  const focusedStack = findGridStack(tab.layout, tab.focused_stack_id);
  const focusedSfcId = focusedStack?.active_surface_id ?? null;

  const panes: PaneInfo[] = [];
  let winningRank: SurfaceExecRank = 1;
  let winningAgentPane: PaneInfo | null = null;
  let firstAgentPane: PaneInfo | null = null;
  let anyWaiting = false;
  let anyFailed = false;
  let anyWorking = false;
  let anyUnknown = false;
  let anyIdleAgent = false;
  let firstCwd = "";

  for (const sfcId of sfcIds) {
    const sfc = workspace.surfaces[sfcId];
    const rec = reconciledSurfaces?.[sfcId];
    const isTerm = sfc?.kind === "terminal" || rec?.terminal !== undefined;
    if (!isTerm) continue;

    const term = rec?.terminal;
    const res = sfc ? workspace.resources[sfc.resource_id] : undefined;
    const agent = term?.agent;
    const cwd = term?.cwd || term?.manifest_cwd || res?.terminal?.spawn?.cwd || workspace.default_cwd || "";
    if (!firstCwd && cwd) firstCwd = cwd;

    const command =
      term?.foreground_comm ||
      term?.argv?.[0] ||
      term?.manifest_argv?.[0] ||
      res?.terminal?.spawn?.argv?.[0] ||
      "";

    const parsedProvider = parseAgentSessionProvider(agent?.agent_session);
    const cmdKnownCli = commandBasename(command);
    const hasKnownCmdCli = cmdKnownCli.length > 0 && resolveCliIcon(cmdKnownCli) !== "agent";
    const hasSidecar = Boolean(agent && (agent.state || agent.agent_session || agent.agent_result));
    const agentProvider = parsedProvider ?? (hasKnownCmdCli ? cmdKnownCli : hasSidecar ? "agent" : undefined);
    const hasAgent = agentProvider !== undefined;

    const failed = isTerminalFailed(term);
    const commandRunning = isTerminalCommandRunning(term, command);
    const rank = surfaceExecutionRank(term, command, hasAgent);

    const pane: PaneInfo = {
      paneId: sfcId,
      paneIndex: panes.length,
      cwd,
      command,
      isActive: sfcId === focusedSfcId || panes.length === 0,
      commandRunning,
      agentState: agent?.state,
      agentSessionRef: agent?.agent_session || (agent?.agent_result ? `grid:${sfcId}` : undefined),
      agentResultId: agent?.agent_result || undefined,
      agentFailed: failed || undefined,
      agentProvider,
    };
    panes.push(pane);

    if (agent?.state === "waiting") anyWaiting = true;
    if (failed) anyFailed = true;
    if (rank === 3) anyWorking = true;
    if (rank === 2) anyUnknown = true;
    if (hasAgent && agent?.state === "idle") anyIdleAgent = true;

    if (hasAgent && !firstAgentPane) firstAgentPane = pane;
    if (rank > winningRank || (rank === winningRank && pane.isActive && !winningAgentPane)) {
      winningRank = rank;
      if (hasAgent) winningAgentPane = pane;
    } else if (hasAgent && !winningAgentPane && rank >= 2) {
      winningAgentPane = pane;
    }
  }

  const chosenAgentPane = winningAgentPane ?? firstAgentPane;
  let rolledUpAgentState: string | undefined;
  if (anyWaiting) {
    rolledUpAgentState = "waiting";
  } else if (anyWorking && chosenAgentPane) {
    rolledUpAgentState = "active";
  } else if (anyUnknown) {
    rolledUpAgentState = undefined;
  } else if (anyIdleAgent) {
    rolledUpAgentState = "idle";
  }

  const tabIndex = workspace.tab_order.indexOf(tab.id);
  return {
    windowId: tab.id,
    index: tabIndex >= 0 ? tabIndex : 0,
    name: tab.title,
    worktreePath: firstCwd || workspace.default_cwd || "",
    activity: anyWaiting || anyWorking ? "active" : "idle",
    isActiveWindow: isActive,
    activityTimestamp: 0,
    paneCommand: panes[0]?.command,
    agentProvider: chosenAgentPane?.agentProvider,
    agentSessionRef: chosenAgentPane?.agentSessionRef,
    // Only set statusPaneId when an agent owns the status; plain shell panes
    // let resolveWindowCli fall through to the `"terminal"` icon.
    statusPaneId: chosenAgentPane?.paneId,
    agentState: rolledUpAgentState,
    agentFailed: anyFailed || undefined,
    panes,
  };
}

/**
 * Project Grid host workspaces onto `WorkspaceLauncherOverlay`'s
 * `sessionsByServer` shape so open `hop` repos display their open Grid
 * workspace badge and allow Shift+Enter jumping.
 */
export function gridHostToLauncherSessions(
  hostData: ReconciledHost | null,
  activeWorkspace: WorkspaceDoc | null,
): Record<string, ProjectSession[] | undefined> {
  const out: Record<string, ProjectSession[] | undefined> = {};
  if (!hostData) return out;
  for (const ws of hostData.workspaces) {
    const sessionPath =
      ws.path || (activeWorkspace?.id === ws.id ? activeWorkspace.default_cwd : undefined);
    out[ws.slug] = [
      {
        name: ws.name,
        sessionPath,
        windows: [],
      },
    ];
  }
  return out;
}

export interface GridLauncherActionHandlers {
  closedEntries: ClosedEntry[];
  onCreateTerminalTab: () => void;
  onOpenTabLauncher: () => void;
  onOpenWorkspaceLauncher: () => void;
  onCreateWebviewTab: () => void;
  onReopenClosed: (closedId: string) => void;
}

/**
 * Build the Grid-scoped palette action list consumed by `NewSplitButton`'s
 * Creation Triad menu so every row invokes Grid callbacks directly.
 */
export function buildGridLauncherPaletteActions({
  closedEntries,
  onCreateTerminalTab,
  onOpenTabLauncher,
  onOpenWorkspaceLauncher,
  onCreateWebviewTab,
  onReopenClosed,
}: GridLauncherActionHandlers): PaletteAction[] {
  const actions: PaletteAction[] = [
    {
      id: "create-window",
      label: "Grid: New tab",
      onSelect: onCreateTerminalTab,
    },
    {
      id: "tab-launcher-open",
      label: "Grid: New tab… (launcher)",
      onSelect: onOpenTabLauncher,
    },
    {
      id: "create-server",
      label: "Grid: Workspaces & repos…",
      onSelect: onOpenWorkspaceLauncher,
    },
    {
      id: "create-iframe-window",
      label: "Grid: Web tab…",
      onSelect: onCreateWebviewTab,
    },
  ];
  if (closedEntries.length > 0) {
    const latest = closedEntries[0];
    actions.push({
      id: "reopen-window",
      label: "Grid: Reopen closed tab",
      onSelect: () => onReopenClosed(latest.id),
    });
  }
  return actions;
}
