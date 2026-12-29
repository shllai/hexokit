import { useCallback, useMemo, type ReactNode } from "react";
import { createPortal } from "react-dom";
import * as Router from "@tanstack/react-router";
import type { PaletteAction } from "@/components/command-palette";
import { Control } from "@/components/control";
import { NewSplitButton } from "@/components/new-split-button";
import {
  TabLauncherOverlay,
  type TabLauncherController,
} from "@/components/tab-launcher-overlay";
import {
  WorkspaceLauncherOverlay,
  type WorkspaceLauncherController,
  type WorkspaceLauncherPhase,
} from "@/components/workspace-launcher-overlay";
import * as PaletteActionsCtx from "@/contexts/palette-actions-context";
import * as TopBarSlotCtx from "@/contexts/top-bar-slot-context";
import type { MachineAgentPresetInfo } from "@/lib/agent-presets";
import { NOMINAL_BOX } from "@/lib/surface-layout";
import type { TabLauncherPhase } from "@/lib/tab-launcher";
import type { ProjectSession } from "@/types";
import type { SurfaceKind, WorkspaceDoc } from "@/types/grid";

function canMountRealSplitButton(): boolean {
  try {
    return (
      typeof PaletteActionsCtx.PaletteActionsProvider === "function" &&
      typeof TopBarSlotCtx.TopBarSlotProvider === "function" &&
      typeof TopBarSlotCtx.useRegisterTopBarSlot === "function" &&
      typeof Router.useMatches === "function"
    );
  } catch {
    return false;
  }
}

function GridLocalTopBarSlotRegistrar({
  workspace,
}: {
  workspace: WorkspaceDoc | null;
}) {
  const slot = useMemo(
    () => ({
      connected: true,
      sessions: [],
      currentSession: null,
      currentWindow: null,
      sessionName: workspace?.name ?? "",
      windowName: "",
      sidebarOpen: true,
      server: workspace?.slug ?? "",
      onNavigate: () => {},
      onToggleSidebar: () => {},
    }),
    [workspace?.name, workspace?.slug],
  );
  TopBarSlotCtx.useRegisterTopBarSlot(slot);
  return null;
}

/**
 * Provides a Grid-scoped `PaletteActionsProvider` and local `TopBarSlotProvider`
 * fallback so `main`'s real `NewSplitButton` mounts directly inside `GridSidebar`
 * without editing `grid-workspace-page.tsx`, `app.tsx`, or `new-split-button.tsx`.
 */
export function GridSidebarLauncherProvider({
  actions,
  workspace,
  children,
}: {
  actions: PaletteAction[];
  workspace: WorkspaceDoc | null;
  children: ReactNode;
}) {
  if (!canMountRealSplitButton()) {
    return <>{children}</>;
  }

  const PaletteProvider = PaletteActionsCtx.PaletteActionsProvider;
  const SlotProvider = TopBarSlotCtx.TopBarSlotProvider;

  return (
    <SlotProvider>
      <GridLocalTopBarSlotRegistrar workspace={workspace} />
      <PaletteProvider globalActions={actions}>{children}</PaletteProvider>
    </SlotProvider>
  );
}

export function GridWorkspaceNewButton({
  onFallbackClick,
}: {
  onFallbackClick: () => void;
}) {
  if (!canMountRealSplitButton()) {
    return (
      <Control
        variant="wide"
        type="button"
        data-testid="grid-sidebar-new-workspace-btn"
        onClick={onFallbackClick}
        className="px-2 py-0.5 text-[11px] min-h-[24px] coarse:min-h-[36px]"
      >
        + Workspace
      </Control>
    );
  }
  return <NewSplitButton mode="host" />;
}

export function GridTabNewButton({
  onFallbackClick,
}: {
  onFallbackClick: () => void;
}) {
  if (!canMountRealSplitButton()) {
    return (
      <Control
        variant="wide"
        type="button"
        data-testid="grid-sidebar-new-tab-btn"
        onClick={onFallbackClick}
        className="px-2 py-0.5 text-[11px] min-h-[24px] coarse:min-h-[36px]"
      >
        + New ▾
      </Control>
    );
  }
  return <NewSplitButton mode="workspace" align="end" />;
}

export interface GridSidebarLauncherOverlaysProps {
  workspaceLauncherRef: React.RefObject<WorkspaceLauncherController | null>;
  tabLauncherRef: React.RefObject<TabLauncherController | null>;
  workspace: WorkspaceDoc | null;
  servers: readonly string[];
  sessionsByServer: Record<string, ProjectSession[] | undefined>;
  machinePresetInfo?: MachineAgentPresetInfo;
  renderWorkspaceLauncher?: boolean;
  onOpenNewSheet: () => void;
  onCreateWorkspace: (name: string, path: string | undefined) => void;
  onJumpWorkspace: (slug: string) => void;
  onCreateTab: (kind: SurfaceKind | "empty") => void;
  onWorkspacePhaseChange?: (phase: WorkspaceLauncherPhase) => void;
  onTabPhaseChange?: (phase: TabLauncherPhase) => void;
}

export function GridSidebarLauncherOverlays({
  workspaceLauncherRef,
  tabLauncherRef,
  workspace,
  servers,
  sessionsByServer,
  machinePresetInfo,
  renderWorkspaceLauncher = true,
  onOpenNewSheet,
  onCreateWorkspace,
  onJumpWorkspace,
  onCreateTab,
  onWorkspacePhaseChange,
  onTabPhaseChange,
}: GridSidebarLauncherOverlaysProps) {
  const getLayoutSnapshot = useCallback(
    () => ({
      tree: { leaf: "tty" as const },
      focusedLeafId: "tty",
      box: NOMINAL_BOX,
      measured: false,
      sizes: undefined,
      zoomed: false,
    }),
    [],
  );

  const overlays = (
    <>
      {renderWorkspaceLauncher && (
        <WorkspaceLauncherOverlay
          controllerRef={workspaceLauncherRef}
          activeServer={workspace?.slug ?? ""}
          currentPath={workspace?.default_cwd}
          sidebarOpen={true}
          hasActiveWorkspace={Boolean(workspace)}
          servers={servers}
          sessionsByServer={sessionsByServer}
          canNewAppWindow={false}
          onOpenNewSheet={onOpenNewSheet}
          onNewGroup={() => {}}
          onNewAppWindow={() => {}}
          onCreateWorkspace={(name, path) => onCreateWorkspace(name, path)}
          onJumpWorkspace={onJumpWorkspace}
          onPhaseChange={onWorkspacePhaseChange}
        />
      )}

      {workspace && (
        <div className="fixed inset-0 z-50 pointer-events-none">
          <TabLauncherOverlay
            controllerRef={tabLauncherRef}
            sessionName={workspace.name}
            inGitRepo={false}
            canFork={false}
            canExport={false}
            presets={machinePresetInfo?.presets}
            clis={machinePresetInfo?.clis}
            inheritedPresetName={
              workspace.agent_preset || machinePresetInfo?.machineDefault
            }
            getLayoutSnapshot={getLayoutSnapshot}
            onLaunch={() => onCreateTab("terminal")}
            onSplitRefused={() => {}}
            onPhaseChange={onTabPhaseChange}
          />
        </div>
      )}
    </>
  );

  if (typeof document !== "undefined" && document.body) {
    return createPortal(overlays, document.body);
  }
  return overlays;
}
