import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { slugifyWorkspaceName } from "@/components/grid/grid-empty-states";
import type { TabLauncherController } from "@/components/tab-launcher-overlay";
import type {
  WorkspaceLauncherController,
  WorkspaceLauncherPhase,
} from "@/components/workspace-launcher-overlay";
import { useOptionalNewSheet } from "@/contexts/new-sheet-context";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { useKeybindings } from "@/hooks/use-keybindings";
import { useMachineAgentPresetInfo } from "@/hooks/use-machine-agent-preset-info";
import {
  buildGridLauncherPaletteActions,
  gridHostToLauncherSessions,
} from "@/lib/grid-sidebar-adapter";
import { findMatches, shouldSuppressChord } from "@/lib/keybindings";
import { isModalOpen } from "@/lib/overlay-presence";
import type { TabLauncherPhase } from "@/lib/tab-launcher";
import { requestWorkspaceLauncher } from "@/lib/workspace-launcher";
import type {
  ClosedEntry,
  ReconciledHost,
  SurfaceKind,
  Tab,
  WorkspaceDoc,
} from "@/types/grid";

export interface UseGridSidebarLaunchersParams {
  hostData: ReconciledHost | null;
  workspace: WorkspaceDoc | null;
  activeTab: Tab | null;
  closedEntries: ClosedEntry[];
  onSelectWorkspace: (slugOrId: string) => void;
  onCreateWorkspace: (slug: string, name: string) => void;
  onCreateTab: (kind: SurfaceKind | "empty") => void;
  onReopenClosed: (closedId: string) => void;
}

export function useGridSidebarLaunchers({
  hostData,
  workspace,
  activeTab,
  closedEntries,
  onSelectWorkspace,
  onCreateWorkspace,
  onCreateTab,
  onReopenClosed,
}: UseGridSidebarLaunchersParams) {
  const isMobile = useIsMobile();
  const { bindings, host } = useKeybindings();
  const machinePresetInfo = useMachineAgentPresetInfo();
  const hasAppWorkspaceLauncher = useOptionalNewSheet() !== null;

  const workspaceLauncherRef = useRef<WorkspaceLauncherController | null>(null);
  const tabLauncherRef = useRef<TabLauncherController | null>(null);
  const wsPhaseRef = useRef<WorkspaceLauncherPhase>("idle");
  const tabPhaseRef = useRef<TabLauncherPhase>("idle");

  const [customWsOpen, setCustomWsOpen] = useState(false);

  const isMobileRef = useRef(isMobile);
  isMobileRef.current = isMobile;
  const bindingsRef = useRef(bindings);
  bindingsRef.current = bindings;
  const platformRef = useRef(host.platform);
  platformRef.current = host.platform;
  const workspaceRef = useRef(workspace);
  workspaceRef.current = workspace;
  const onCreateTabRef = useRef(onCreateTab);
  onCreateTabRef.current = onCreateTab;
  const hasAppWorkspaceLauncherRef = useRef(hasAppWorkspaceLauncher);
  hasAppWorkspaceLauncherRef.current = hasAppWorkspaceLauncher;

  const openWorkspaceLauncher = useCallback(() => {
    if (hasAppWorkspaceLauncherRef.current) {
      requestWorkspaceLauncher();
      return;
    }
    if (isMobileRef.current) {
      setCustomWsOpen((v) => !v);
      return;
    }
    workspaceLauncherRef.current?.openBloomed();
  }, []);

  const openTabLauncher = useCallback(() => {
    if (!workspaceRef.current) return;
    tabLauncherRef.current?.openBloomed("tab");
  }, []);

  // Capture-phase ⌘N (create-server) / ⌘T (create-window) listener while
  // GridSidebar is mounted on /workspace/*. Intercepts ahead of app.tsx's
  // bubble-phase legacy tmux dispatcher so Grid workspaces/tabs are targeted
  // without modifying app.tsx.
  useEffect(() => {
    let activeHold: { actionId: "create-server" | "create-window"; code: string } | null = null;

    function releaseHold() {
      if (!activeHold) return;
      const { actionId } = activeHold;
      activeHold = null;
      if (actionId === "create-server") {
        workspaceLauncherRef.current?.releaseHold();
      } else {
        tabLauncherRef.current?.releaseHold();
      }
    }

    function onKeyDown(e: KeyboardEvent) {
      if (e.defaultPrevented) return;
      if (
        wsPhaseRef.current !== "idle" ||
        tabPhaseRef.current !== "idle" ||
        isModalOpen() ||
        document.querySelector('[role="dialog"]') !== null
      ) {
        return;
      }

      for (const binding of findMatches(e, bindingsRef.current, platformRef.current)) {
        const actionId = binding.aliasOf ?? binding.actionId;
        if (actionId !== "create-server" && actionId !== "create-window") continue;
        if (!binding.ignoreInputs && shouldSuppressChord(e.target)) continue;

        if (actionId === "create-server") {
          if (hasAppWorkspaceLauncherRef.current) continue;
          e.preventDefault();
          e.stopPropagation();
          if (e.repeat) return;
          if (isMobileRef.current) {
            setCustomWsOpen(true);
            return;
          }
          if (activeHold && activeHold.actionId === actionId && activeHold.code === e.code) {
            return;
          }
          if (activeHold) releaseHold();
          activeHold = { actionId, code: e.code };
          workspaceLauncherRef.current?.startHold();
          return;
        }

        if (actionId === "create-window") {
          if (!workspaceRef.current) continue;
          e.preventDefault();
          e.stopPropagation();
          if (e.repeat) return;
          if (isMobileRef.current) {
            onCreateTabRef.current("terminal");
            return;
          }
          if (activeHold && activeHold.actionId === actionId && activeHold.code === e.code) {
            return;
          }
          if (activeHold) releaseHold();
          activeHold = { actionId, code: e.code };
          tabLauncherRef.current?.startHold("tab");
          return;
        }
      }
    }

    function onKeyUp(e: KeyboardEvent) {
      if (!activeHold) return;
      if (
        e.code === activeHold.code ||
        e.code === "MetaLeft" ||
        e.code === "MetaRight" ||
        e.code === "ControlLeft" ||
        e.code === "ControlRight" ||
        e.key === "Meta" ||
        e.key === "Control"
      ) {
        releaseHold();
      }
    }

    function onBlur() {
      releaseHold();
    }

    window.addEventListener("keydown", onKeyDown, { capture: true });
    window.addEventListener("keyup", onKeyUp, { capture: true });
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("keydown", onKeyDown, { capture: true });
      window.removeEventListener("keyup", onKeyUp, { capture: true });
      window.removeEventListener("blur", onBlur);
    };
  }, []);

  const gridLauncherActions = useMemo(
    () =>
      buildGridLauncherPaletteActions({
        closedEntries,
        onCreateTerminalTab: () => onCreateTab("terminal"),
        onOpenTabLauncher: openTabLauncher,
        onOpenWorkspaceLauncher: openWorkspaceLauncher,
        onCreateWebviewTab: () => onCreateTab("webview"),
        onReopenClosed,
      }),
    [
      closedEntries,
      onCreateTab,
      openTabLauncher,
      openWorkspaceLauncher,
      onReopenClosed,
    ],
  );

  const serverSlugs = useMemo(
    () => hostData?.workspaces.map((w) => w.slug) ?? [],
    [hostData?.workspaces],
  );

  const launcherSessionsByServer = useMemo(
    () => gridHostToLauncherSessions(hostData, workspace),
    [hostData, workspace],
  );

  const handleWorkspacePhaseChange = useCallback((next: WorkspaceLauncherPhase) => {
    wsPhaseRef.current = next;
  }, []);

  const handleTabPhaseChange = useCallback((next: TabLauncherPhase) => {
    tabPhaseRef.current = next;
  }, []);

  const handleOpenNewSheet = useCallback(() => {
    setCustomWsOpen(true);
  }, []);

  const handleWorkspaceLaunchCreate = useCallback(
    (name: string) => {
      onCreateWorkspace(slugifyWorkspaceName(name), name);
    },
    [onCreateWorkspace],
  );

  const handleWorkspaceJump = useCallback(
    (slug: string) => {
      onSelectWorkspace(slug);
    },
    [onSelectWorkspace],
  );

  return {
    workspaceLauncherRef,
    tabLauncherRef,
    customWsOpen,
    setCustomWsOpen,
    hasAppWorkspaceLauncher,
    gridLauncherActions,
    openWorkspaceLauncher,
    openTabLauncher,
    serverSlugs,
    launcherSessionsByServer,
    machinePresetInfo,
    activeTabTitle: activeTab?.title ?? "",
    handleWorkspacePhaseChange,
    handleTabPhaseChange,
    handleOpenNewSheet,
    handleWorkspaceLaunchCreate,
    handleWorkspaceJump,
  };
}
