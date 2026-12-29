import { describe, expect, it, vi } from "vitest";
import { statusDotState } from "@/components/pr-status-model";
import {
  buildGridLauncherPaletteActions,
  gridHostToLauncherSessions,
  gridTabToWindowInfo,
  isGridTabTerminalBacked,
  primaryNonTerminalKind,
} from "./grid-sidebar-adapter";
import type {
  ClosedEntry,
  ReconciledHost,
  ReconciledSurface,
  Tab,
  WorkspaceDoc,
} from "@/types/grid";

function makeWorkspace(overrides: Partial<WorkspaceDoc> = {}): WorkspaceDoc {
  return {
    schema_version: 1,
    rev: 1,
    updated_at: "2026-12-29T00:00:00Z",
    id: "ws_1",
    slug: "alpha",
    name: "Alpha",
    mux_id: "ws_1",
    default_cwd: "/work/alpha",
    tab_order: ["tab_1"],
    tabs: {},
    surfaces: {},
    resources: {},
    ...overrides,
  };
}

describe("grid-sidebar-adapter", () => {
  it("detects terminal-backed tabs vs non-terminal and empty tabs", () => {
    const ws = makeWorkspace({
      surfaces: {
        s_term: { id: "s_term", kind: "terminal", resource_id: "r_term" },
        s_web: { id: "s_web", kind: "webview", resource_id: "r_web" },
        s_code: { id: "s_code", kind: "vscode", resource_id: "r_code" },
      },
    });

    const termTab: Tab = {
      id: "t1",
      title: "Mixed",
      layout: {
        type: "stack",
        id: "stk1",
        active_surface_id: "s_web",
        surface_ids: ["s_web", "s_term"],
      },
    };
    const webTab: Tab = {
      id: "t2",
      title: "Docs",
      layout: {
        type: "stack",
        id: "stk2",
        active_surface_id: "s_web",
        surface_ids: ["s_web", "s_code"],
      },
    };
    const emptyTab: Tab = { id: "t3", title: "Empty", layout: null };

    expect(isGridTabTerminalBacked(termTab, ws.surfaces)).toBe(true);
    expect(primaryNonTerminalKind(termTab, ws.surfaces)).toBeNull();

    expect(isGridTabTerminalBacked(webTab, ws.surfaces)).toBe(false);
    expect(primaryNonTerminalKind(webTab, ws.surfaces)).toBe("webview");

    expect(isGridTabTerminalBacked(emptyTab, ws.surfaces)).toBe(false);
    expect(primaryNonTerminalKind(emptyTab, ws.surfaces)).toBeNull();
  });

  it("rolls up terminal/agent state with exact precedence: waiting > failed > working > unknown > idle", () => {
    const tab: Tab = {
      id: "tab_1",
      title: "Agents",
      focused_stack_id: "stk_1",
      layout: {
        type: "split",
        dir: "h",
        weights: [0.5, 0.5],
        children: [
          {
            type: "stack",
            id: "stk_1",
            active_surface_id: "s_1",
            surface_ids: ["s_1"],
          },
          {
            type: "stack",
            id: "stk_2",
            active_surface_id: "s_2",
            surface_ids: ["s_2"],
          },
        ],
      },
    };

    const ws = makeWorkspace({
      tabs: { tab_1: tab },
      surfaces: {
        s_1: { id: "s_1", kind: "terminal", resource_id: "r_1" },
        s_2: { id: "s_2", kind: "terminal", resource_id: "r_2" },
      },
      resources: {
        r_1: { id: "r_1", kind: "terminal", terminal: { mux_id: "ws_1", terminal_id: 1, last_incarnation: 1 } },
        r_2: { id: "r_2", kind: "terminal", terminal: { mux_id: "ws_1", terminal_id: 2, last_incarnation: 1 } },
      },
    });

    // 1. waiting beats failed + active
    const waitingVsFailed: Record<string, ReconciledSurface> = {
      s_1: {
        id: "s_1",
        kind: "terminal",
        resource_id: "r_1",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "exited",
          exit_code: 1,
          agent: { mux_id: "ws_1", terminal_id: 1, state: "failed", agent_session: "codex:c1" },
        },
      },
      s_2: {
        id: "s_2",
        kind: "terminal",
        resource_id: "r_2",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 2,
          incarnation: 1,
          state: "live",
          agent: {
            mux_id: "ws_1",
            terminal_id: 2,
            state: "waiting",
            agent_session: "claude:s2",
            agent_result: "res-2",
          },
        },
      },
    };
    const dotWait = statusDotState(gridTabToWindowInfo(tab, ws, waitingVsFailed, false));
    expect(dotWait.execution).toBe("waiting");
    expect(dotWait.cli).toBe("claude");

    // 2. failed (non-zero exit_code) beats working
    const failedVsWorking: Record<string, ReconciledSurface> = {
      s_1: {
        id: "s_1",
        kind: "terminal",
        resource_id: "r_1",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "exited",
          exit_code: 2,
        },
      },
      s_2: {
        id: "s_2",
        kind: "terminal",
        resource_id: "r_2",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 2,
          incarnation: 1,
          state: "live",
          agent: { mux_id: "ws_1", terminal_id: 2, state: "active", agent_session: "pi:p1" },
        },
      },
    };
    const dotFail = statusDotState(gridTabToWindowInfo(tab, ws, failedVsWorking, false));
    expect(dotFail.execution).toBe("failed");

    // 3. working beats unknown and idle
    const workingVsUnknown: Record<string, ReconciledSurface> = {
      s_1: {
        id: "s_1",
        kind: "terminal",
        resource_id: "r_1",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "live",
          agent: { mux_id: "ws_1", terminal_id: 1, agent_session: "codex:c1" },
        },
      },
      s_2: {
        id: "s_2",
        kind: "terminal",
        resource_id: "r_2",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 2,
          incarnation: 1,
          state: "live",
          agent: { mux_id: "ws_1", terminal_id: 2, state: "active", agent_session: "claude:s2" },
        },
      },
    };
    const dotWork = statusDotState(gridTabToWindowInfo(tab, ws, workingVsUnknown, false));
    expect(dotWork.execution).toBe("working");
    expect(dotWork.cli).toBe("claude");

    // 4. unknown beats idle
    const unknownVsIdle: Record<string, ReconciledSurface> = {
      s_1: {
        id: "s_1",
        kind: "terminal",
        resource_id: "r_1",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "live",
          agent: { mux_id: "ws_1", terminal_id: 1, agent_session: "gemini:g1" },
        },
      },
      s_2: {
        id: "s_2",
        kind: "terminal",
        resource_id: "r_2",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 2,
          incarnation: 1,
          state: "live",
          agent: { mux_id: "ws_1", terminal_id: 2, state: "idle", agent_session: "claude:s2" },
        },
      },
    };
    const dotUnknown = statusDotState(gridTabToWindowInfo(tab, ws, unknownVsIdle, false));
    expect(dotUnknown.execution).toBe("unknown");

    // 5. idle agent stays idle
    const bothIdle: Record<string, ReconciledSurface> = {
      s_1: {
        id: "s_1",
        kind: "terminal",
        resource_id: "r_1",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "live",
          agent: { mux_id: "ws_1", terminal_id: 1, state: "idle", agent_session: "claude:s1" },
        },
      },
      s_2: {
        id: "s_2",
        kind: "terminal",
        resource_id: "r_2",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 2,
          incarnation: 1,
          state: "live",
          foreground_comm: "zsh",
        },
      },
    };
    const dotIdle = statusDotState(gridTabToWindowInfo(tab, ws, bothIdle, false));
    expect(dotIdle.execution).toBe("idle");
    expect(dotIdle.cli).toBe("claude");
  });

  it("derives terminal icon and working state for plain shell tabs", () => {
    const tab: Tab = {
      id: "tab_1",
      title: "Shell",
      layout: { type: "stack", id: "stk_1", active_surface_id: "s_1", surface_ids: ["s_1"] },
    };
    const ws = makeWorkspace({
      tabs: { tab_1: tab },
      surfaces: { s_1: { id: "s_1", kind: "terminal", resource_id: "r_1" } },
    });

    const atPrompt: Record<string, ReconciledSurface> = {
      s_1: {
        id: "s_1",
        kind: "terminal",
        resource_id: "r_1",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "live",
          foreground_comm: "zsh",
          shell_pid: 100,
          foreground_pid: 100,
        },
      },
    };
    expect(statusDotState(gridTabToWindowInfo(tab, ws, atPrompt, false))).toMatchObject({
      cli: "terminal",
      execution: "idle",
    });

    const runningCmd: Record<string, ReconciledSurface> = {
      s_1: {
        id: "s_1",
        kind: "terminal",
        resource_id: "r_1",
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "live",
          foreground_comm: "cargo",
          shell_pid: 100,
          foreground_pid: 205,
        },
      },
    };
    expect(statusDotState(gridTabToWindowInfo(tab, ws, runningCmd, false))).toMatchObject({
      cli: "terminal",
      execution: "working",
    });
  });

  it("projects host workspaces and builds launcher palette actions", () => {
    const ws = makeWorkspace();
    const hostData: ReconciledHost = {
      store_state: "ok",
      host: {
        schema_version: 1,
        rev: 1,
        updated_at: "2026-12-29T00:00:00Z",
        workspace_order: ["ws_1"],
        workspaces: {
          ws_1: { id: "ws_1", slug: "alpha", name: "Alpha", mux_id: "ws_1" },
        },
      },
      workspaces: [
        {
          id: "ws_1",
          slug: "alpha",
          name: "Alpha",
          mux_id: "ws_1",
          store_state: "ok",
          tab_count: 1,
          mux_running: true,
        },
      ],
    };

    const sessions = gridHostToLauncherSessions(hostData, ws);
    expect(sessions.alpha?.[0].sessionPath).toBe("/work/alpha");

    const handlers = {
      closedEntries: [] as ClosedEntry[],
      onCreateTerminalTab: vi.fn(),
      onOpenTabLauncher: vi.fn(),
      onOpenWorkspaceLauncher: vi.fn(),
      onCreateWebviewTab: vi.fn(),
      onReopenClosed: vi.fn(),
    };
    const withoutClosed = buildGridLauncherPaletteActions(handlers);
    expect(withoutClosed.map((a) => a.id)).toEqual([
      "create-window",
      "tab-launcher-open",
      "create-server",
      "create-iframe-window",
    ]);

    const withClosed = buildGridLauncherPaletteActions({
      ...handlers,
      closedEntries: [
        {
          id: "closed_1",
          closed_at: "2026-12-29T00:00:00Z",
          workspace_id: "ws_1",
          kind: "tab",
        },
      ],
    });
    const reopen = withClosed.find((a) => a.id === "reopen-window");
    expect(reopen).toBeDefined();
    reopen?.onSelect();
    expect(handlers.onReopenClosed).toHaveBeenCalledWith("closed_1");
  });
});
