import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate, useParams } from "@tanstack/react-router";
import type { PaletteAction } from "@/components/command-palette";
import { Control } from "@/components/control";
import { POPOVER_SECTION_LABEL, POPOVER_SHELL } from "@/components/controls";
import { Dialog } from "@/components/dialog";
import { Shell } from "@/components/shell/shell";
import { Tip, TipGroup } from "@/components/tip";
import { useOptionalToast } from "@/components/toast";
import {
  CheckGlyph,
  LinkGlyph,
  MoreGlyph,
  SendHomeGlyph,
  SplitHorizontalGlyph,
  SplitVerticalGlyph,
  TileCloseGlyph,
} from "@/components/top-bar-icons";
import { useChromeDispatch, useChromeState } from "@/contexts/chrome-context";
import { useRegisterPaletteActions } from "@/contexts/palette-actions-context";
import { useRegisterTopBarSlot } from "@/contexts/top-bar-slot-context";
import {
  GridWorkspaceProvider,
  useGridWorkspace,
} from "@/contexts/grid-workspace-context";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { useKeybindings } from "@/hooks/use-keybindings";
import { useOccludes } from "@/hooks/use-occludes";
import { useStatusBarExpanded } from "@/hooks/use-status-bar-expanded";
import { useTabLinkContext } from "@/hooks/use-tab-link-context";
import { copyToClipboard } from "@/lib/clipboard";
import { matchGridChord, parseGridSurfaceKindFragment } from "@/lib/grid-chords";
import { buildCanonicalGridUrl } from "@/lib/tab-ref";
import {
  collectGridStacks,
  collectGridSurfaces,
  equalizeWeights,
  findGridStack,
  findSplitNodeAtPath,
  getAdjacentStackId,
  getAdjacentSurfaceId,
  reorderSurfaceInArray,
  surfaceKindMeta,
} from "@/lib/grid-layout";
import { hasReclaimableMatch, shouldSuppressChord } from "@/lib/keybindings";
import type { ReconciledResource, SplitDir, Surface, SurfaceKind, Tab } from "@/types/grid";
import { GridCloseDialog, type GridCloseTarget } from "./grid-close-dialog";
import {
  GridCorruptBanner,
  GridEmptyHost,
  GridEmptyTab,
  GridEmptyWorkspace,
  slugifyWorkspaceName,
} from "./grid-empty-states";
import { GridMobileStackBar } from "./grid-mobile-stack-bar";
import { GridShortcutsDialog } from "./grid-shortcuts-dialog";
import { GridSidebar } from "./grid-sidebar";
import { GridStack } from "./grid-stack";
import { GridStage } from "./grid-stage";
import { GridStatusBar } from "./grid-status-bar";

function SoloAddSurfaceGlyph() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 24 24"
      data-icon="add-surface"
      aria-hidden="true"
      className="shrink-0"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M12 5v14" />
      <path d="M5 12h14" />
    </svg>
  );
}

function GridSoloPaneActions({
  activeTab,
  tabs,
  stackId,
  surface,
  detachedResources,
  onAddSurface,
  onSplitSurface,
  onAttachResource,
  onMoveSurfaceToTab,
  onCopySurfaceLink,
  onSmartCloseSurface,
  onDetachSurface,
  onRequestTerminateSurface,
}: {
  activeTab: Tab;
  tabs: Tab[];
  stackId: string;
  surface: Surface;
  detachedResources: ReconciledResource[];
  onAddSurface: (stackId: string, kind: SurfaceKind) => void;
  onSplitSurface: (stackId: string, dir: SplitDir, after: boolean) => void;
  onAttachResource: (stackId: string, resourceId: string) => void;
  onMoveSurfaceToTab: (surfaceId: string, targetTabId: string) => void;
  onCopySurfaceLink: (surfaceId: string) => void;
  onSmartCloseSurface: (surfaceId: string) => void;
  onDetachSurface: (surfaceId: string) => void;
  onRequestTerminateSurface: (surfaceId: string) => void;
}) {
  const [addOpen, setAddOpen] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useOccludes("transient", addOpen || moreOpen);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) clearTimeout(copyTimerRef.current);
    };
  }, []);

  useEffect(() => {
    if (!addOpen && !moreOpen) return;
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setAddOpen(false);
        setMoreOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setAddOpen(false);
        setMoreOpen(false);
      }
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [addOpen, moreOpen]);

  const meta = surfaceKindMeta(surface.kind);
  const sfcLabel = surface.title || meta.label;
  const showKindBadge = sfcLabel.toLowerCase() !== activeTab.title.toLowerCase();
  const otherTabs = tabs.filter((t) => t.id !== activeTab.id);

  return (
    <TipGroup>
      <div
        ref={wrapRef}
        data-testid="grid-solo-pane-actions"
        className="relative flex items-center gap-1.5 shrink-0"
      >
        {showKindBadge && (
          <span
            data-testid="grid-solo-surface-badge"
            className="inline-flex items-center gap-1 rounded border border-border bg-bg-card/70 px-1.5 h-[22px] text-[11px] font-mono text-text-secondary shrink-0"
          >
            <span aria-hidden="true" className="text-[10px] text-text-muted">
              {meta.glyph}
            </span>
            <span className="max-w-[16ch] truncate">{sfcLabel}</span>
          </span>
        )}

        <Tip label={addOpen ? undefined : "Add surface to stack"}>
          <Control
            variant="icon"
            type="button"
            aria-label="Add surface"
            aria-expanded={addOpen}
            data-testid="grid-solo-add-surface"
            onClick={() => {
              setMoreOpen(false);
              setAddOpen((v) => !v);
            }}
            className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
          >
            <SoloAddSurfaceGlyph />
          </Control>
        </Tip>

        <Tip label={copied ? "Copied canonical link" : "Copy canonical surface link"}>
          <Control
            variant="icon"
            type="button"
            pressed={copied}
            aria-label="Copy canonical surface link"
            data-testid="grid-solo-copy-link"
            onClick={() => {
              onCopySurfaceLink(surface.id);
              setCopied(true);
              if (copyTimerRef.current !== null) clearTimeout(copyTimerRef.current);
              copyTimerRef.current = setTimeout(() => {
                setCopied(false);
                copyTimerRef.current = null;
              }, 1500);
            }}
            className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
          >
            {copied ? <CheckGlyph /> : <LinkGlyph />}
          </Control>
        </Tip>

        <Tip label={moreOpen ? undefined : "Surface actions"}>
          <Control
            variant="icon"
            type="button"
            aria-label="Surface actions"
            aria-expanded={moreOpen}
            data-testid="grid-solo-more"
            onClick={() => {
              setAddOpen(false);
              setMoreOpen((v) => !v);
            }}
            className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
          >
            <MoreGlyph />
          </Control>
        </Tip>

        <Tip label="Close view" note="⇧click: terminate">
          <Control
            variant="icon"
            type="button"
            aria-label="Close surface"
            data-testid="grid-solo-close"
            onClick={(e) => {
              if (e.shiftKey) {
                onRequestTerminateSurface(surface.id);
              } else {
                onSmartCloseSurface(surface.id);
              }
            }}
            className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
          >
            <TileCloseGlyph />
          </Control>
        </Tip>

        {addOpen && (
          <div
            data-testid="grid-solo-add-menu"
            className={`absolute right-0 top-full mt-1 w-52 font-mono ${POPOVER_SHELL}`}
          >
            <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
              Add Surface
            </div>
            {(["terminal", "webview", "vscode", "gui"] as SurfaceKind[]).map((kind) => {
              const kMeta = surfaceKindMeta(kind);
              return (
                <Control
                  key={kind}
                  variant="menu-row"
                  type="button"
                  data-testid={`grid-solo-add-${kind}`}
                  onClick={() => {
                    setAddOpen(false);
                    onAddSurface(stackId, kind);
                  }}
                >
                  <span className="text-text-muted w-5">{kMeta.glyph}</span>
                  <span>{kMeta.label}</span>
                </Control>
              );
            })}
            {detachedResources.length > 0 && (
              <>
                <div className="my-1 border-t border-border" />
                <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
                  Attach Detached
                </div>
                {detachedResources.map((res) => (
                  <Control
                    key={res.id}
                    variant="menu-row"
                    type="button"
                    onClick={() => {
                      setAddOpen(false);
                      onAttachResource(stackId, res.id);
                    }}
                  >
                    <SendHomeGlyph />
                    <span className="truncate">
                      {res.kind} (
                      {res.terminal?.terminal_id ? `#${res.terminal.terminal_id}` : res.id})
                    </span>
                  </Control>
                ))}
              </>
            )}
          </div>
        )}

        {moreOpen && (
          <div
            data-testid="grid-solo-more-menu"
            className={`absolute right-0 top-full mt-1 w-56 font-mono max-h-[70vh] overflow-y-auto ${POPOVER_SHELL}`}
          >
            <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
              Split
            </div>
            <Control
              variant="menu-row"
              type="button"
              onClick={() => {
                setMoreOpen(false);
                onSplitSurface(stackId, "h", true);
              }}
            >
              <SplitHorizontalGlyph />
              <span>Split Terminal Right</span>
            </Control>
            <Control
              variant="menu-row"
              type="button"
              onClick={() => {
                setMoreOpen(false);
                onSplitSurface(stackId, "v", true);
              }}
            >
              <SplitVerticalGlyph />
              <span>Split Terminal Down</span>
            </Control>

            {otherTabs.length > 0 && (
              <>
                <div className="my-1 border-t border-border" />
                <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
                  Move to Tab
                </div>
                {otherTabs.map((t) => (
                  <Control
                    key={t.id}
                    variant="menu-row"
                    type="button"
                    onClick={() => {
                      setMoreOpen(false);
                      onMoveSurfaceToTab(surface.id, t.id);
                    }}
                  >
                    <SendHomeGlyph />
                    <span className="truncate">{t.title}</span>
                  </Control>
                ))}
              </>
            )}

            <div className="my-1 border-t border-border" />
            <Control
              variant="menu-row"
              type="button"
              onClick={() => {
                setMoreOpen(false);
                onCopySurfaceLink(surface.id);
              }}
            >
              <LinkGlyph />
              <span>Copy Canonical Link</span>
            </Control>
            <Control
              variant="menu-row"
              type="button"
              onClick={() => {
                setMoreOpen(false);
                onDetachSurface(surface.id);
              }}
            >
              <SendHomeGlyph />
              <span>Detach View (keep running)</span>
            </Control>
            <Control
              variant="menu-row"
              type="button"
              onClick={() => {
                setMoreOpen(false);
                onRequestTerminateSurface(surface.id);
              }}
              className="text-red-400 hover:text-red-300"
            >
              <TileCloseGlyph />
              <span>Terminate Resource…</span>
            </Control>
          </div>
        )}
      </div>
    </TipGroup>
  );
}

function defaultSurfaceSpec(kind: SurfaceKind, defaultCwd?: string) {
  switch (kind) {
    case "terminal":
      return { kind, title: "Terminal", terminal: { cwd: defaultCwd || undefined } };
    case "webview":
      return {
        kind,
        title: "Webview",
        webview: { url: "https://example.com" },
      };
    case "vscode":
      return {
        kind,
        title: "VS Code",
        vscode: { folder: defaultCwd || "/" },
      };
    case "gui":
      return { kind, title: "GUI", gui: { target: "host" } };
  }
}

export function GridWorkspacePage() {
  const params = useParams({ strict: false }) as {
    workspace?: string;
    tab?: string;
  };
  const location = useLocation();
  const navigate = useNavigate();

  const surfaceFragment = useMemo(() => {
    const raw = (location.hash || "").replace(/^#/, "");
    if (raw.startsWith("sfc_") || parseGridSurfaceKindFragment(raw) !== null) {
      return raw;
    }
    return undefined;
  }, [location.hash]);

  const handleClearFragment = useCallback(() => {
    if (typeof window !== "undefined" && window.location.hash) {
      window.history.replaceState(
        window.history.state,
        "",
        window.location.pathname + window.location.search,
      );
    }
  }, []);

  const handleNavigateGrid = useCallback(
    (wsSlugOrId?: string, tabId?: string, replace?: boolean) => {
      if (wsSlugOrId && tabId) {
        void navigate({
          to: "/workspace/$workspace/$tab",
          params: { workspace: wsSlugOrId, tab: tabId },
          replace: Boolean(replace),
        });
      } else if (wsSlugOrId) {
        void navigate({
          to: "/workspace/$workspace",
          params: { workspace: wsSlugOrId },
          replace: Boolean(replace),
        });
      } else {
        void navigate({ to: "/workspace", replace: Boolean(replace) });
      }
    },
    [navigate],
  );

  return (
    <GridWorkspaceProvider
      workspaceParam={params.workspace}
      tabParam={params.tab}
      surfaceFragment={surfaceFragment}
      onClearSurfaceFragment={handleClearFragment}
      onNavigateGrid={handleNavigateGrid}
    >
      <GridWorkspacePageInner
        workspaceParam={params.workspace}
        onNavigateGrid={handleNavigateGrid}
      />
    </GridWorkspaceProvider>
  );
}

function GridWorkspacePageInner({
  workspaceParam,
  onNavigateGrid,
}: {
  workspaceParam?: string;
  onNavigateGrid: (wsSlugOrId?: string, tabId?: string, replace?: boolean) => void;
}) {
  const toast = useOptionalToast();
  const isMobile = useIsMobile();
  const { sidebarOpen } = useChromeState();
  const { setSidebarOpen, dismissSidebar } = useChromeDispatch();
  const { bindings, host: bindingHost } = useKeybindings();
  const tabLinkCtx = useTabLinkContext();

  const {
    hostData,
    hostLoading,
    hostError,
    workspaceData,
    workspaceLoading,
    workspaceError,
    workspace,
    activeTab,
    focusedStackId,
    maximizedStackId,
    guiCapture,
    closedEntries,
    mutating,
    refreshAll,
    createWorkspace,
    updateWorkspace,
    deleteWorkspace,
    createTab,
    reorderTabs,
    updateTab,
    closeTab,
    addSurface,
    moveSurface,
    updateSurface,
    closeSurface,
    focusStack,
    selectSurface,
    reorderStack,
    setSplitWeights,
    respawnResource,
    attachResource,
    reopenClosed,
    setMaximizedStackId,
    toggleMaximizeStack,
    setGuiCapture,
    toggleGuiCapture,
  } = useGridWorkspace();

  const [hoveredDropTabId, setHoveredDropTabId] = useState<string | null>(null);
  const [closeTarget, setCloseTarget] = useState<GridCloseTarget | null>(null);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [newWsModalOpen, setNewWsModalOpen] = useState(false);
  const [newWsNameInput, setNewWsNameInput] = useState("");
  const [newWsSlugInput, setNewWsSlugInput] = useState("");
  const [renameTarget, setRenameTarget] = useState<
    | { kind: "workspace"; id: string; value: string }
    | { kind: "tab"; id: string; value: string }
    | null
  >(null);

  // Mobile-local active stack projection (NEVER mutates WorkspaceDoc.layout).
  const [mobileStackSelection, setMobileStackSelection] = useState<{
    tabId: string;
    stackId: string;
  } | null>(null);

  const effectiveMobileStackId = useMemo(() => {
    if (!activeTab?.layout) return null;
    if (
      mobileStackSelection &&
      mobileStackSelection.tabId === activeTab.id &&
      findGridStack(activeTab.layout, mobileStackSelection.stackId)
    ) {
      return mobileStackSelection.stackId;
    }
    return focusedStackId;
  }, [activeTab, focusedStackId, mobileStackSelection]);

  const effectiveFocusedStackId = isMobile ? effectiveMobileStackId : focusedStackId;

  const stacks = useMemo(
    () => (activeTab?.layout ? collectGridStacks(activeTab.layout) : []),
    [activeTab?.layout],
  );

  const focusedStack = useMemo(() => {
    if (!activeTab?.layout) return null;
    return findGridStack(activeTab.layout, effectiveFocusedStackId) ?? stacks[0] ?? null;
  }, [activeTab?.layout, effectiveFocusedStackId, stacks]);

  const focusedSurface = useMemo(() => {
    if (!workspace || !focusedStack) return null;
    const sfcId = focusedStack.active_surface_id || focusedStack.surface_ids[0];
    return sfcId ? (workspace.surfaces[sfcId] ?? null) : null;
  }, [focusedStack, workspace]);

  const focusedReconciled = useMemo(() => {
    if (!focusedSurface || !workspaceData?.surfaces) return null;
    return workspaceData.surfaces[focusedSurface.id] ?? null;
  }, [focusedSurface, workspaceData?.surfaces]);

  const [statusBarExpanded, setStatusBarExpanded] = useStatusBarExpanded();

  const isSoloSurface =
    activeTab?.layout?.type === "stack" &&
    activeTab.layout.surface_ids.length === 1;

  // Register sidebar toggle in persistent RootTopBar.
  const onToggleSidebar = useCallback(() => {
    setSidebarOpen(!sidebarOpen);
  }, [setSidebarOpen, sidebarOpen]);

  // Action handlers shared by UI, keyboard chords, and Command Palette.
  const handleCreateTabWithKind = useCallback(
    async (kind: SurfaceKind | "empty") => {
      if (!workspace) return;
      const idx = workspace.tab_order.length + 1;
      const title = kind === "empty" ? `Tab ${idx}` : `${surfaceKindMeta(kind).label} ${idx}`;
      await createTab({
        title,
        surface: kind === "empty" ? undefined : defaultSurfaceSpec(kind, workspace.default_cwd),
      });
    },
    [createTab, workspace],
  );

  const handleAddSurfaceToStack = useCallback(
    async (stackId: string, kind: SurfaceKind) => {
      if (!workspace || !activeTab) return;
      await addSurface({
        tab_id: activeTab.id,
        target_stack_id: stackId,
        surface: defaultSurfaceSpec(kind, workspace.default_cwd),
      });
    },
    [activeTab, addSurface, workspace],
  );

  const handleSplitNewTerminal = useCallback(
    async (stackId: string, dir: SplitDir, after: boolean) => {
      if (!workspace || !activeTab) return;
      await addSurface({
        tab_id: activeTab.id,
        target_stack_id: stackId,
        split_dir: dir,
        split_after: after,
        split_ratio: 0.5,
        surface: defaultSurfaceSpec("terminal", workspace.default_cwd),
      });
    },
    [activeTab, addSurface, workspace],
  );

  const handleSmartCloseSurface = useCallback(
    (surfaceId: string) => {
      if (!workspace) return;
      const sfc = workspace.surfaces[surfaceId];
      if (!sfc) return;
      const rec = workspaceData?.surfaces?.[surfaceId];
      const isLiveTerminal =
        sfc.kind === "terminal" && rec?.terminal?.state === "live";
      void closeSurface(surfaceId, isLiveTerminal ? "detach" : "terminate");
    },
    [closeSurface, workspace, workspaceData?.surfaces],
  );

  const handleRequestTerminateSurface = useCallback(
    (surfaceId: string) => {
      if (!workspace) return;
      const sfc = workspace.surfaces[surfaceId];
      if (!sfc) return;
      setCloseTarget({
        kind: "surface",
        surface: sfc,
        resource: workspace.resources[sfc.resource_id],
        reconciled: workspaceData?.surfaces?.[surfaceId],
      });
    },
    [workspace, workspaceData?.surfaces],
  );

  const handleRequestCloseTab = useCallback(
    (tab: Tab, forceConfirm: boolean) => {
      if (!workspace) return;
      const sfcIds = collectGridSurfaces(tab.layout);
      const liveTerminalCount = sfcIds.filter((id) => {
        const sfc = workspace.surfaces[id];
        const rec = workspaceData?.surfaces?.[id];
        return sfc?.kind === "terminal" && rec?.terminal?.state === "live";
      }).length;

      if (forceConfirm || liveTerminalCount > 0) {
        setCloseTarget({ kind: "tab", tab, liveTerminalCount });
        return;
      }
      void closeTab(tab.id, "terminate");
    },
    [closeTab, workspace, workspaceData?.surfaces],
  );

  const handleCopySurfaceLink = useCallback(
    (surfaceId: string) => {
      if (!workspace || !activeTab) return;
      const origin =
        tabLinkCtx.canonicalUrl ||
        tabLinkCtx.windowOrigin ||
        (typeof window !== "undefined" ? window.location.origin : "");
      const url =
        buildCanonicalGridUrl({
          canonicalUrl: tabLinkCtx.canonicalUrl,
          windowOrigin: tabLinkCtx.windowOrigin,
          workspace: workspace.slug,
          tabId: activeTab.id,
          surfaceId,
        }) ?? `${origin}/workspace/${workspace.slug}/${activeTab.id}#${surfaceId}`;
      void copyToClipboard(url).then((ok) => {
        if (ok) {
          toast?.addToast("Copied canonical surface link", "info");
        }
      });
    },
    [activeTab, tabLinkCtx.canonicalUrl, tabLinkCtx.windowOrigin, toast, workspace],
  );

  const tabsList = useMemo(
    () => (workspace ? workspace.tab_order.map((id) => workspace.tabs[id]).filter(Boolean) : []),
    [workspace],
  );

  const daemonHealth = workspace && workspaceData?.daemons
    ? workspaceData.daemons[workspace.mux_id]
    : undefined;

  // Listen for inline Row 2 / mobile tab renames from TopBar.
  useEffect(() => {
    function onGridTabRename(e: Event) {
      const title = (e as CustomEvent<{ title?: unknown }>).detail?.title;
      if (typeof title !== "string" || !activeTab) return;
      const trimmed = title.trim();
      if (!trimmed || trimmed === activeTab.title) return;
      void updateTab(activeTab.id, { title: trimmed });
    }
    document.addEventListener("grid-tab:rename", onGridTabRename);
    return () => document.removeEventListener("grid-tab:rename", onGridTabRename);
  }, [activeTab, updateTab]);

  // Cancel any in-progress TopBar inline tab rename when switching tabs.
  const prevActiveTabIdRef = useRef<string | null>(null);
  useEffect(() => {
    const nextId = activeTab?.id ?? null;
    if (prevActiveTabIdRef.current !== null && prevActiveTabIdRef.current !== nextId) {
      document.dispatchEvent(new CustomEvent("window-heading:cancel-rename"));
    }
    prevActiveTabIdRef.current = nextId;
  }, [activeTab?.id]);

  const soloPaneActions = useMemo(() => {
    if (isMobile || !isSoloSurface || !activeTab || !focusedStack || !focusedSurface) {
      return undefined;
    }
    return (
      <GridSoloPaneActions
        activeTab={activeTab}
        tabs={tabsList}
        stackId={focusedStack.id}
        surface={focusedSurface}
        detachedResources={workspaceData?.detached_resources ?? []}
        onAddSurface={(stackId, kind) => void handleAddSurfaceToStack(stackId, kind)}
        onSplitSurface={(stackId, dir, after) => void handleSplitNewTerminal(stackId, dir, after)}
        onAttachResource={(stackId, resId) =>
          void attachResource(resId, { tab_id: activeTab.id, target_stack_id: stackId })
        }
        onMoveSurfaceToTab={(sfcId, tid) =>
          void moveSurface({ surface_id: sfcId, target_tab_id: tid })
        }
        onCopySurfaceLink={handleCopySurfaceLink}
        onSmartCloseSurface={handleSmartCloseSurface}
        onDetachSurface={(sfcId) => void closeSurface(sfcId, "detach")}
        onRequestTerminateSurface={handleRequestTerminateSurface}
      />
    );
  }, [
    activeTab,
    attachResource,
    closeSurface,
    focusedStack,
    focusedSurface,
    handleAddSurfaceToStack,
    handleCopySurfaceLink,
    handleRequestTerminateSurface,
    handleSmartCloseSurface,
    handleSplitNewTerminal,
    isMobile,
    isSoloSurface,
    moveSurface,
    tabsList,
    workspaceData?.detached_resources,
  ]);

  const topBarSlot = useMemo(
    () => ({
      connected: daemonHealth ? daemonHealth.reachable : true,
      terminalToolbar: activeTab
        ? {
            connected: daemonHealth ? daemonHealth.reachable : true,
            showTelemetry: false,
            splitActive: !isSoloSurface,
            paneActions: soloPaneActions,
          }
        : undefined,
      sessions: [],
      currentSession: null,
      currentWindow: null,
      sessionName: activeTab ? (workspace?.name ?? "") : "",
      windowName: activeTab?.title ?? "",
      sidebarOpen,
      server: workspace?.slug ?? "",
      onNavigate: () => {},
      onToggleSidebar,
    }),
    [
      activeTab,
      daemonHealth,
      isSoloSurface,
      onToggleSidebar,
      sidebarOpen,
      soloPaneActions,
      workspace?.name,
      workspace?.slug,
    ],
  );
  useRegisterTopBarSlot(topBarSlot);

  const handleSwitchTabDelta = useCallback(
    (delta: -1 | 1) => {
      if (!workspace || workspace.tab_order.length < 2 || !activeTab) return;
      const idx = workspace.tab_order.indexOf(activeTab.id);
      if (idx < 0) return;
      const nextIdx = (idx + delta + workspace.tab_order.length) % workspace.tab_order.length;
      onNavigateGrid(workspace.slug, workspace.tab_order[nextIdx], false);
    },
    [activeTab, onNavigateGrid, workspace],
  );

  const handleFocusStackDelta = useCallback(
    (delta: -1 | 1) => {
      if (!activeTab?.layout) return;
      const nextStackId = getAdjacentStackId(activeTab.layout, effectiveFocusedStackId, delta);
      if (!nextStackId) return;
      if (isMobile) {
        setMobileStackSelection({ tabId: activeTab.id, stackId: nextStackId });
      } else {
        focusStack(activeTab.id, nextStackId);
      }
    },
    [activeTab, effectiveFocusedStackId, focusStack, isMobile],
  );

  const handleCycleSurfaceDelta = useCallback(
    (delta: -1 | 1) => {
      if (!activeTab || !focusedStack) return;
      const nextSfcId = getAdjacentSurfaceId(focusedStack, delta);
      if (nextSfcId) {
        selectSurface(activeTab.id, nextSfcId);
      }
    },
    [activeTab, focusedStack, selectSurface],
  );

  const handleEqualizeSplits = useCallback(() => {
    if (!activeTab?.layout || activeTab.layout.type !== "split") return;
    const rootNode = findSplitNodeAtPath(activeTab.layout, []);
    if (rootNode) {
      setSplitWeights(activeTab.id, [], equalizeWeights(rootNode.children.length));
    }
  }, [activeTab, setSplitWeights]);

  const shouldReclaimChord = useCallback(
    (kind: SurfaceKind, e: KeyboardEvent) => {
      const mappedKind = kind === "webview" ? "web" : kind === "vscode" ? "code" : "gui";
      if (
        hasReclaimableMatch(
          e,
          bindings,
          mappedKind,
          bindingHost.platform,
          kind === "gui" ? guiCapture : false,
        )
      ) {
        return true;
      }
      return (
        matchGridChord(e, {
          guiCaptureActive: kind === "gui" && guiCapture,
          maximized: maximizedStackId !== null,
        }) !== null
      );
    },
    [bindings, guiCapture, maximizedStackId],
  );

  // Window-level e.code keyboard chord dispatcher (capture phase so Grid chords
  // work cleanly even when a terminal or iframe holds focus, while honoring
  // GUI Keyboard Capture and dialog occlusion).
  const chordCtxRef = useRef({
    guiCapture,
    activeSurfaceKind: focusedSurface?.kind ?? null,
    maximizedStackId,
    dialogOpen: closeTarget !== null || shortcutsOpen || newWsModalOpen || renameTarget !== null,
    handleFocusStackDelta,
    handleCycleSurfaceDelta,
    handleSwitchTabDelta,
    toggleMaximizeStack,
    setMaximizedStackId,
    handleSmartCloseSurface,
    handleRequestTerminateSurface,
    handleCreateTabWithKind,
    onToggleSidebar,
    toggleGuiCapture,
    setShortcutsOpen,
    focusedSurfaceId: focusedSurface?.id ?? null,
  });
  chordCtxRef.current = {
    guiCapture,
    activeSurfaceKind: focusedSurface?.kind ?? null,
    maximizedStackId,
    dialogOpen: closeTarget !== null || shortcutsOpen || newWsModalOpen || renameTarget !== null,
    handleFocusStackDelta,
    handleCycleSurfaceDelta,
    handleSwitchTabDelta,
    toggleMaximizeStack,
    setMaximizedStackId,
    handleSmartCloseSurface,
    handleRequestTerminateSurface,
    handleCreateTabWithKind,
    onToggleSidebar,
    toggleGuiCapture,
    setShortcutsOpen,
    focusedSurfaceId: focusedSurface?.id ?? null,
  };

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const c = chordCtxRef.current;
      const modalPresent =
        c.dialogOpen || document.querySelector('[role="dialog"]') !== null;
      const action = matchGridChord(e, {
        guiCaptureActive: c.guiCapture && c.activeSurfaceKind === "gui",
        maximized: c.maximizedStackId !== null,
        dialogOpen: modalPresent,
        suppressPlainKey: shouldSuppressChord(e.target),
      });
      if (!action) return;

      e.preventDefault();
      e.stopPropagation();

      switch (action) {
        case "focus-prev-stack":
          c.handleFocusStackDelta(-1);
          break;
        case "focus-next-stack":
          c.handleFocusStackDelta(1);
          break;
        case "prev-surface":
          c.handleCycleSurfaceDelta(-1);
          break;
        case "next-surface":
          c.handleCycleSurfaceDelta(1);
          break;
        case "prev-tab":
          c.handleSwitchTabDelta(-1);
          break;
        case "next-tab":
          c.handleSwitchTabDelta(1);
          break;
        case "toggle-maximize":
          c.toggleMaximizeStack();
          break;
        case "restore-maximize":
          c.setMaximizedStackId(null);
          break;
        case "smart-close-surface":
          if (c.focusedSurfaceId) c.handleSmartCloseSurface(c.focusedSurfaceId);
          break;
        case "terminate-surface":
          if (c.focusedSurfaceId) c.handleRequestTerminateSurface(c.focusedSurfaceId);
          break;
        case "new-tab":
          void c.handleCreateTabWithKind("terminal");
          break;
        case "toggle-sidebar":
          c.onToggleSidebar();
          break;
        case "toggle-gui-capture":
          c.toggleGuiCapture();
          break;
        case "show-shortcuts":
          c.setShortcutsOpen(true);
          break;
      }
    };

    window.addEventListener("keydown", onKeyDown, { capture: true });
    return () => window.removeEventListener("keydown", onKeyDown, { capture: true });
  }, []);

  // Register complete Command Palette parity (Constitution §V).
  const paletteActions = useMemo<PaletteAction[]>(() => {
    const actions: PaletteAction[] = [
      {
        id: "grid:new-workspace",
        label: "Grid: New Workspace",
        onSelect: () => {
          setNewWsNameInput("");
          setNewWsSlugInput("");
          setNewWsModalOpen(true);
        },
      },
      {
        id: "grid:refresh",
        label: "Grid: Refresh & Reconcile",
        onSelect: () => void refreshAll(),
      },
      {
        id: "grid:show-shortcuts",
        label: "Grid: Show Keyboard Shortcuts",
        shortcut: "?",
        onSelect: () => setShortcutsOpen(true),
      },
    ];

    if (hostData && hostData.workspaces.length > 0) {
      actions.push({
        id: "grid:switch-workspace",
        label: "Grid: Switch Workspace…",
        subList: {
          placeholder: "Select a Grid workspace",
          rows: hostData.workspaces.map((ws) => ({
            id: `grid:switch-ws:${ws.id}`,
            label: `${ws.name} (${ws.slug})${ws.id === workspace?.id ? " (current)" : ""}`,
            onSelect: () => onNavigateGrid(ws.slug, undefined, false),
          })),
        },
        onSelect: () => {},
      });
    }

    if (workspace) {
      actions.push(
        {
          id: "grid:rename-workspace",
          label: "Grid: Rename Workspace",
          onSelect: () =>
            setRenameTarget({ kind: "workspace", id: workspace.id, value: workspace.name }),
        },
        {
          id: "grid:new-tab-terminal",
          label: "Grid: New Terminal Tab",
          shortcut: "Alt+N",
          onSelect: () => void handleCreateTabWithKind("terminal"),
        },
        {
          id: "grid:new-tab-webview",
          label: "Grid: New Webview Tab",
          onSelect: () => void handleCreateTabWithKind("webview"),
        },
        {
          id: "grid:new-tab-vscode",
          label: "Grid: New VS Code Tab",
          onSelect: () => void handleCreateTabWithKind("vscode"),
        },
        {
          id: "grid:new-tab-gui",
          label: "Grid: New GUI Tab",
          onSelect: () => void handleCreateTabWithKind("gui"),
        },
      );
    }

    if (workspace && activeTab) {
      const tabIdx = workspace.tab_order.indexOf(activeTab.id);
      if (workspace.tab_order.length > 1) {
        actions.push(
          {
            id: "grid:prev-tab",
            label: "Grid: Switch Previous Tab",
            shortcut: "Alt+↑",
            onSelect: () => handleSwitchTabDelta(-1),
          },
          {
            id: "grid:next-tab",
            label: "Grid: Switch Next Tab",
            shortcut: "Alt+↓",
            onSelect: () => handleSwitchTabDelta(1),
          },
        );
      }

      actions.push(
        {
          id: "grid:rename-tab",
          label: "Grid: Rename Current Tab",
          onSelect: () => {
            if (document.querySelector('[data-testid="workspace-tab-heading"]')) {
              document.dispatchEvent(new CustomEvent("window-heading:rename"));
            } else {
              setRenameTarget({ kind: "tab", id: activeTab.id, value: activeTab.title });
            }
          },
        },
        {
          id: "grid:move-tab-up",
          label: "Grid: Move Tab Up",
          disabled: tabIdx <= 0,
          onSelect: () => {
            if (tabIdx <= 0) return;
            const next = [...workspace.tab_order];
            const [moved] = next.splice(tabIdx, 1);
            next.splice(tabIdx - 1, 0, moved);
            void reorderTabs(next);
          },
        },
        {
          id: "grid:move-tab-down",
          label: "Grid: Move Tab Down",
          disabled: tabIdx < 0 || tabIdx >= workspace.tab_order.length - 1,
          onSelect: () => {
            if (tabIdx < 0 || tabIdx >= workspace.tab_order.length - 1) return;
            const next = [...workspace.tab_order];
            const [moved] = next.splice(tabIdx, 1);
            next.splice(tabIdx + 1, 0, moved);
            void reorderTabs(next);
          },
        },
        {
          id: "grid:close-tab-detach",
          label: "Grid: Close Tab (Detach)",
          onSelect: () => void closeTab(activeTab.id, "detach"),
        },
        {
          id: "grid:terminate-tab",
          label: "Grid: Terminate Tab",
          onSelect: () => handleRequestCloseTab(activeTab, true),
        },
        {
          id: "grid:add-surface",
          label: "Grid: Add Surface to Stack…",
          subList: {
            placeholder: "Choose surface kind to add",
            rows: (["terminal", "webview", "vscode", "gui"] as SurfaceKind[]).map((kind) => ({
              id: `grid:add-surface:${kind}`,
              label: `Add ${surfaceKindMeta(kind).label}`,
              onSelect: () => {
                if (focusedStack) {
                  void handleAddSurfaceToStack(focusedStack.id, kind);
                } else {
                  void addSurface({
                    tab_id: activeTab.id,
                    surface: defaultSurfaceSpec(kind, workspace.default_cwd),
                  });
                }
              },
            })),
          },
          onSelect: () => {},
        },
      );

      if (stacks.length > 1) {
        actions.push(
          {
            id: "grid:focus-prev-stack",
            label: "Grid: Focus Previous Stack",
            shortcut: "Alt+←",
            onSelect: () => handleFocusStackDelta(-1),
          },
          {
            id: "grid:focus-next-stack",
            label: "Grid: Focus Next Stack",
            shortcut: "Alt+→",
            onSelect: () => handleFocusStackDelta(1),
          },
        );
      }

      if (activeTab.layout?.type === "split") {
        actions.push({
          id: "grid:equalize-splits",
          label: "Grid: Equalize Split Weights",
          onSelect: handleEqualizeSplits,
        });
      }

      if (focusedStack) {
        actions.push({
          id: "grid:toggle-maximize",
          label: maximizedStackId ? "Grid: Restore Stack" : "Grid: Maximize / Restore Stack",
          shortcut: "Alt+M",
          onSelect: () => toggleMaximizeStack(focusedStack.id),
        });

        if (focusedStack.surface_ids.length > 1) {
          actions.push(
            {
              id: "grid:prev-surface",
              label: "Grid: Cycle Previous Surface in Stack",
              shortcut: "Alt+[",
              onSelect: () => handleCycleSurfaceDelta(-1),
            },
            {
              id: "grid:next-surface",
              label: "Grid: Cycle Next Surface in Stack",
              shortcut: "Alt+]",
              onSelect: () => handleCycleSurfaceDelta(1),
            },
          );
        }
      }

      if (focusedSurface && focusedStack) {
        if (focusedStack.surface_ids.length > 1) {
          const sfcIdx = focusedStack.surface_ids.indexOf(focusedSurface.id);
          actions.push(
            {
              id: "grid:reorder-surface-left",
              label: "Grid: Reorder Surface Left in Stack",
              disabled: sfcIdx <= 0,
              onSelect: () => {
                const next = reorderSurfaceInArray(
                  focusedStack.surface_ids,
                  focusedSurface.id,
                  -1,
                );
                if (next) reorderStack(activeTab.id, focusedStack.id, next);
              },
            },
            {
              id: "grid:reorder-surface-right",
              label: "Grid: Reorder Surface Right in Stack",
              disabled: sfcIdx >= focusedStack.surface_ids.length - 1,
              onSelect: () => {
                const next = reorderSurfaceInArray(
                  focusedStack.surface_ids,
                  focusedSurface.id,
                  1,
                );
                if (next) reorderStack(activeTab.id, focusedStack.id, next);
              },
            },
            {
              id: "grid:split-surface",
              label: "Grid: Split Surface Right / Left / Down / Up…",
              subList: {
                placeholder: "Split active surface out into a new stack",
                rows: [
                  {
                    id: "grid:split:right",
                    label: "Split Right",
                    onSelect: () =>
                      void moveSurface({
                        surface_id: focusedSurface.id,
                        target_tab_id: activeTab.id,
                        target_stack_id: focusedStack.id,
                        split_dir: "h",
                        split_after: true,
                        split_ratio: 0.5,
                      }),
                  },
                  {
                    id: "grid:split:left",
                    label: "Split Left",
                    onSelect: () =>
                      void moveSurface({
                        surface_id: focusedSurface.id,
                        target_tab_id: activeTab.id,
                        target_stack_id: focusedStack.id,
                        split_dir: "h",
                        split_after: false,
                        split_ratio: 0.5,
                      }),
                  },
                  {
                    id: "grid:split:down",
                    label: "Split Down",
                    onSelect: () =>
                      void moveSurface({
                        surface_id: focusedSurface.id,
                        target_tab_id: activeTab.id,
                        target_stack_id: focusedStack.id,
                        split_dir: "v",
                        split_after: true,
                        split_ratio: 0.5,
                      }),
                  },
                  {
                    id: "grid:split:up",
                    label: "Split Up",
                    onSelect: () =>
                      void moveSurface({
                        surface_id: focusedSurface.id,
                        target_tab_id: activeTab.id,
                        target_stack_id: focusedStack.id,
                        split_dir: "v",
                        split_after: false,
                        split_ratio: 0.5,
                      }),
                  },
                ],
              },
              onSelect: () => {},
            },
          );
        }

        if (workspace.tab_order.length > 1) {
          actions.push({
            id: "grid:move-surface-tab",
            label: "Grid: Move Surface to Tab…",
            subList: {
              placeholder: "Select destination tab",
              rows: workspace.tab_order
                .filter((id) => id !== activeTab.id)
                .map((id) => ({
                  id: `grid:move-to:${id}`,
                  label: workspace.tabs[id]?.title ?? id,
                  onSelect: () =>
                    void moveSurface({
                      surface_id: focusedSurface.id,
                      target_tab_id: id,
                    }),
                })),
            },
            onSelect: () => {},
          });
        }

        if (stacks.length > 1 || focusedStack.surface_ids.length > 1) {
          actions.push({
            id: "grid:move-surface-split",
            label: "Grid: Move Surface to New Split (Right/Down/Left/Up)…",
            subList: {
              placeholder: "Root split direction",
              rows: [
                {
                  id: "grid:root-split:right",
                  label: "Span Right (Root Split)",
                  onSelect: () =>
                    void moveSurface({
                      surface_id: focusedSurface.id,
                      target_tab_id: activeTab.id,
                      split_dir: "h",
                      split_after: true,
                      split_ratio: 0.5,
                      split_root: true,
                    }),
                },
                {
                  id: "grid:root-split:down",
                  label: "Span Bottom (Root Split)",
                  onSelect: () =>
                    void moveSurface({
                      surface_id: focusedSurface.id,
                      target_tab_id: activeTab.id,
                      split_dir: "v",
                      split_after: true,
                      split_ratio: 0.5,
                      split_root: true,
                    }),
                },
                {
                  id: "grid:root-split:left",
                  label: "Span Left (Root Split)",
                  onSelect: () =>
                    void moveSurface({
                      surface_id: focusedSurface.id,
                      target_tab_id: activeTab.id,
                      split_dir: "h",
                      split_after: false,
                      split_ratio: 0.5,
                      split_root: true,
                    }),
                },
                {
                  id: "grid:root-split:up",
                  label: "Span Top (Root Split)",
                  onSelect: () =>
                    void moveSurface({
                      surface_id: focusedSurface.id,
                      target_tab_id: activeTab.id,
                      split_dir: "v",
                      split_after: false,
                      split_ratio: 0.5,
                      split_root: true,
                    }),
                },
              ],
            },
            onSelect: () => {},
          });
        }

        actions.push(
          {
            id: "grid:close-view-detach",
            label: "Grid: Close View (Detach Surface)",
            shortcut: "Alt+W",
            onSelect: () => handleSmartCloseSurface(focusedSurface.id),
          },
          {
            id: "grid:terminate-surface",
            label: "Grid: Terminate Surface Resource",
            shortcut: "Shift+Alt+W",
            onSelect: () => handleRequestTerminateSurface(focusedSurface.id),
          },
          {
            id: "grid:copy-surface-link",
            label: "Grid: Copy Canonical Surface Link",
            onSelect: () => handleCopySurfaceLink(focusedSurface.id),
          },
        );

        if (focusedSurface.kind === "terminal") {
          actions.push({
            id: "grid:respawn-terminal",
            label: "Grid: Respawn / Restore Focused Terminal",
            onSelect: () => void respawnResource(focusedSurface.resource_id),
          });
        }

        if (focusedSurface.kind === "gui") {
          actions.push({
            id: "grid:toggle-gui-capture",
            label: "Grid: Toggle GUI Keyboard Capture",
            shortcut: "Shift+Alt+G",
            onSelect: toggleGuiCapture,
          });
        }
      }
    }

    if (workspace && activeTab && (workspaceData?.detached_resources?.length ?? 0) > 0) {
      actions.push({
        id: "grid:attach-detached",
        label: "Grid: Attach Detached Resource…",
        subList: {
          placeholder: "Attach detached resource into current tab",
          rows: (workspaceData?.detached_resources ?? []).map((res) => ({
            id: `grid:attach:${res.id}`,
            label: `${surfaceKindMeta(res.kind).label} ${res.terminal?.terminal_id ? `#${res.terminal.terminal_id}` : res.id}`,
            onSelect: () =>
              void attachResource(res.id, {
                tab_id: activeTab.id,
                target_stack_id: focusedStack?.id,
              }),
          })),
        },
        onSelect: () => {},
      });
    }

    if (workspace && activeTab && (workspaceData?.unattached_terminals?.length ?? 0) > 0) {
      actions.push({
        id: "grid:adopt-unattached",
        label: "Grid: Adopt Unattached Terminal…",
        subList: {
          placeholder: "Adopt unattached PTY into current tab",
          rows: (workspaceData?.unattached_terminals ?? []).map((ut) => ({
            id: `grid:adopt:${ut.mux_id}:${ut.terminal_id}`,
            label: `PTY #${ut.terminal_id} (inc #${ut.incarnation})`,
            onSelect: () =>
              void attachResource("adopt", {
                tab_id: activeTab.id,
                target_stack_id: focusedStack?.id,
                mux_id: ut.mux_id,
                terminal_id: ut.terminal_id,
                incarnation: ut.incarnation,
              }),
          })),
        },
        onSelect: () => {},
      });
    }

    if (workspace && closedEntries.length > 0) {
      actions.push({
        id: "grid:reopen-closed",
        label: "Grid: Reopen Recently Closed…",
        subList: {
          placeholder: "Select closed tab or surface to reopen",
          rows: closedEntries.map((entry) => ({
            id: `grid:reopen:${entry.id}`,
            label:
              entry.kind === "tab"
                ? `Tab: ${entry.tab?.title ?? "Tab"}`
                : `Surface: ${entry.surfaces?.[0]?.title ?? entry.surfaces?.[0]?.kind ?? "Surface"}`,
            onSelect: () => void reopenClosed(entry.id, activeTab?.id),
          })),
        },
        onSelect: () => {},
      });
    }

    return actions;
  }, [
    activeTab,
    addSurface,
    attachResource,
    closedEntries,
    closeTab,
    focusedStack,
    focusedSurface,
    handleAddSurfaceToStack,
    handleCopySurfaceLink,
    handleCreateTabWithKind,
    handleCycleSurfaceDelta,
    handleEqualizeSplits,
    handleFocusStackDelta,
    handleRequestCloseTab,
    handleRequestTerminateSurface,
    handleSmartCloseSurface,
    handleSwitchTabDelta,
    hostData,
    maximizedStackId,
    moveSurface,
    onNavigateGrid,
    refreshAll,
    reopenClosed,
    reorderStack,
    reorderTabs,
    respawnResource,
    stacks.length,
    toggleGuiCapture,
    toggleMaximizeStack,
    workspace,
    workspaceData?.detached_resources,
    workspaceData?.unattached_terminals,
  ]);
  useRegisterPaletteActions(paletteActions);

  const currentHostSummary = hostData?.workspaces.find((w) => w.id === workspace?.id);

  // Content area branch
  let mainContent: React.ReactNode;
  let isDesktopSplitStage = false;
  if (hostError?.corrupt) {
    mainContent = (
      <GridCorruptBanner
        message={hostError.message}
        path={hostError.path}
        onRetry={() => void refreshAll()}
      />
    );
  } else if (workspaceError?.corrupt) {
    mainContent = (
      <GridCorruptBanner
        message={workspaceError.message}
        path={workspaceError.path}
        onRetry={() => void refreshAll()}
      />
    );
  } else if (hostLoading && !hostData) {
    mainContent = (
      <div className="h-full w-full flex items-center justify-center font-mono text-xs text-text-muted">
        Loading Grid workspaces…
      </div>
    );
  } else if (!workspaceParam && (!hostData || hostData.workspaces.length === 0)) {
    mainContent = (
      <GridEmptyHost
        busy={mutating}
        onCreateWorkspace={async ({ slug, name, starter }) => {
          const created = await createWorkspace({ slug, name }, { navigate: true });
          if (created && starter && starter !== "empty") {
            // createWorkspace navigated to /workspace/$workspace; once loaded, user can add tabs,
            // or createTab immediately if desired via direct API after refresh.
          }
        }}
      />
    );
  } else if (workspaceLoading && !workspace) {
    mainContent = (
      <div className="h-full w-full flex items-center justify-center font-mono text-xs text-text-muted">
        Loading workspace…
      </div>
    );
  } else if (!workspace) {
    mainContent = (
      <div
        data-testid="grid-workspace-not-found"
        className="h-full w-full flex flex-col items-center justify-center gap-3 font-mono text-xs text-text-secondary p-6"
      >
        <div>Grid workspace not found.</div>
        <Control
          variant="wide"
          type="button"
          onClick={() => onNavigateGrid(undefined, undefined, true)}
          className="px-3 py-1.5"
        >
          Go to Grid Home
        </Control>
      </div>
    );
  } else if (workspace.tab_order.length === 0) {
    mainContent = (
      <GridEmptyWorkspace
        workspace={workspace}
        muxRunning={Boolean(currentHostSummary?.mux_running)}
        busy={mutating}
        onCreateTab={(kind) => void handleCreateTabWithKind(kind)}
      />
    );
  } else if (!activeTab || !activeTab.layout) {
    mainContent = activeTab ? (
      <GridEmptyTab
        tab={activeTab}
        detachedResources={workspaceData?.detached_resources}
        busy={mutating}
        onAddSurface={(kind) =>
          void addSurface({
            tab_id: activeTab.id,
            surface: defaultSurfaceSpec(kind, workspace.default_cwd),
          })
        }
        onAttachResource={(resId) =>
          void attachResource(resId, { tab_id: activeTab.id })
        }
      />
    ) : null;
  } else if (isMobile) {
    // Mobile Single Active Stack projection (never mutates WorkspaceDoc.layout).
    const mobileStack =
      findGridStack(activeTab.layout, effectiveMobileStackId) ?? stacks[0] ?? null;
    const mobileSolo =
      stacks.length === 1 && Boolean(mobileStack && mobileStack.surface_ids.length === 1);
    mainContent = mobileStack ? (
      <div
        data-testid="grid-mobile-single-stack"
        className="h-full w-full min-h-0 min-w-0 overflow-hidden"
      >
        <GridStack
          stack={mobileStack}
          tabs={tabsList}
          activeTabId={activeTab.id}
          surfaces={workspace.surfaces}
          resources={workspace.resources}
          reconciledSurfaces={workspaceData?.surfaces}
          detachedResources={workspaceData?.detached_resources}
          defaultCwd={workspace.default_cwd}
          isFocused={true}
          isMaximized={false}
          solo={mobileSolo}
          guiCapture={guiCapture}
          mutating={mutating}
          canSplitMore={false}
          shouldReclaimChord={shouldReclaimChord}
          onFocusStack={(stackId) =>
            setMobileStackSelection({ tabId: activeTab.id, stackId })
          }
          onSelectSurface={(sfcId) => selectSurface(activeTab.id, sfcId)}
          onReorderStack={(stackId, ids) => reorderStack(activeTab.id, stackId, ids)}
          onAddSurface={(stackId, kind) => void handleAddSurfaceToStack(stackId, kind)}
          onAttachResource={(stackId, resId) =>
            void attachResource(resId, { tab_id: activeTab.id, target_stack_id: stackId })
          }
          onSplitOutSurface={() => {}}
          onMoveSurfaceToTab={(sfcId, tid) =>
            void moveSurface({ surface_id: sfcId, target_tab_id: tid })
          }
          onSmartCloseSurface={handleSmartCloseSurface}
          onDetachSurface={(sfcId) => void closeSurface(sfcId, "detach")}
          onRequestTerminateSurface={handleRequestTerminateSurface}
          onToggleMaximize={() => {}}
          onCopySurfaceLink={handleCopySurfaceLink}
          onRespawnResource={(resId) => void respawnResource(resId)}
          onRetryReconcile={() => void refreshAll()}
          onUpdateWebviewUrl={(sfcId, url) => void updateSurface(sfcId, { webview_url: url })}
          onToggleGuiCapture={toggleGuiCapture}
          onStartChipStageDrag={() => {}}
        />
      </div>
    ) : null;
  } else if (isSoloSurface && activeTab.layout.type === "stack") {
    mainContent = (
      <div
        data-testid="grid-stage"
        className="h-full w-full min-h-0 min-w-0 relative overflow-hidden bg-bg-primary"
      >
        <GridStack
          stack={activeTab.layout}
          tabs={tabsList}
          activeTabId={activeTab.id}
          surfaces={workspace.surfaces}
          resources={workspace.resources}
          reconciledSurfaces={workspaceData?.surfaces}
          detachedResources={workspaceData?.detached_resources}
          defaultCwd={workspace.default_cwd}
          isFocused={true}
          isMaximized={false}
          solo={true}
          guiCapture={guiCapture}
          mutating={mutating}
          canSplitMore={false}
          shouldReclaimChord={shouldReclaimChord}
          onFocusStack={(stackId) => focusStack(activeTab.id, stackId)}
          onSelectSurface={(sfcId) => selectSurface(activeTab.id, sfcId)}
          onReorderStack={(stackId, ids) => reorderStack(activeTab.id, stackId, ids)}
          onAddSurface={(stackId, kind) => void handleAddSurfaceToStack(stackId, kind)}
          onAttachResource={(stackId, resId) =>
            void attachResource(resId, { tab_id: activeTab.id, target_stack_id: stackId })
          }
          onSplitOutSurface={() => {}}
          onMoveSurfaceToTab={(sfcId, tid) =>
            void moveSurface({ surface_id: sfcId, target_tab_id: tid })
          }
          onSmartCloseSurface={handleSmartCloseSurface}
          onDetachSurface={(sfcId) => void closeSurface(sfcId, "detach")}
          onRequestTerminateSurface={handleRequestTerminateSurface}
          onToggleMaximize={() => {}}
          onCopySurfaceLink={handleCopySurfaceLink}
          onRespawnResource={(resId) => void respawnResource(resId)}
          onRetryReconcile={() => void refreshAll()}
          onUpdateWebviewUrl={(sfcId, url) => void updateSurface(sfcId, { webview_url: url })}
          onToggleGuiCapture={toggleGuiCapture}
          onStartChipStageDrag={() => {}}
        />
      </div>
    );
  } else {
    isDesktopSplitStage = true;
    mainContent = (
      <GridStage
        tab={activeTab}
        tabs={tabsList}
        surfaces={workspace.surfaces}
        resources={workspace.resources}
        reconciledSurfaces={workspaceData?.surfaces}
        detachedResources={workspaceData?.detached_resources}
        defaultCwd={workspace.default_cwd}
        focusedStackId={effectiveFocusedStackId}
        maximizedStackId={maximizedStackId}
        guiCapture={guiCapture}
        mutating={mutating}
        shouldReclaimChord={shouldReclaimChord}
        onFocusStack={(stackId) => focusStack(activeTab.id, stackId)}
        onSelectSurface={(sfcId) => selectSurface(activeTab.id, sfcId)}
        onReorderStack={(stackId, ids) => reorderStack(activeTab.id, stackId, ids)}
        onCommitSplitWeights={(path, weights) => setSplitWeights(activeTab.id, path, weights)}
        onAddSurface={(stackId, kind) => void handleAddSurfaceToStack(stackId, kind)}
        onAttachResource={(stackId, resId) =>
          void attachResource(resId, { tab_id: activeTab.id, target_stack_id: stackId })
        }
        onMoveSurface={(opts) => void moveSurface(opts)}
        onSmartCloseSurface={handleSmartCloseSurface}
        onDetachSurface={(sfcId) => void closeSurface(sfcId, "detach")}
        onRequestTerminateSurface={handleRequestTerminateSurface}
        onToggleMaximize={(stackId) => toggleMaximizeStack(stackId)}
        onCopySurfaceLink={handleCopySurfaceLink}
        onRespawnResource={(resId) => void respawnResource(resId)}
        onRetryReconcile={() => void refreshAll()}
        onUpdateWebviewUrl={(sfcId, url) => void updateSurface(sfcId, { webview_url: url })}
        onToggleGuiCapture={toggleGuiCapture}
        onHoverSidebarTabDrop={setHoveredDropTabId}
      />
    );
  }

  const sidebarNode = (
    <GridSidebar
      hostData={hostData}
      workspaceData={workspaceData}
      activeTabId={activeTab?.id ?? null}
      hoveredDropTabId={hoveredDropTabId}
      mutating={mutating}
      onSelectWorkspace={(slugOrId) => {
        if (isMobile) dismissSidebar();
        onNavigateGrid(slugOrId, undefined, false);
      }}
      onCreateWorkspace={(slug, name) => {
        if (isMobile) dismissSidebar();
        void createWorkspace({ slug, name }, { navigate: true });
      }}
      onRenameWorkspace={(wsId, name) => void updateWorkspace(wsId, { name })}
      onDeleteWorkspace={(wsId) => void deleteWorkspace(wsId, true)}
      onSelectTab={(tabId) => {
        if (isMobile) dismissSidebar();
        if (workspace) onNavigateGrid(workspace.slug, tabId, false);
      }}
      onCreateTab={(kind) => {
        if (isMobile) dismissSidebar();
        void handleCreateTabWithKind(kind);
      }}
      onReorderTabs={(order) => void reorderTabs(order)}
      onRenameTab={(tabId, title) => void updateTab(tabId, { title })}
      onRequestCloseTab={handleRequestCloseTab}
      onAttachDetached={(resId) => {
        if (!activeTab) return;
        void attachResource(resId, {
          tab_id: activeTab.id,
          target_stack_id: focusedStack?.id,
        });
      }}
      onAdoptUnattached={(muxId, terminalId, incarnation) => {
        if (!activeTab) return;
        void attachResource("adopt", {
          tab_id: activeTab.id,
          target_stack_id: focusedStack?.id,
          mux_id: muxId,
          terminal_id: terminalId,
          incarnation,
        });
      }}
      onTerminateDetached={async (resId) => {
        const targetTabId = activeTab?.id ?? workspace?.tab_order[0];
        if (!targetTabId) return;
        await attachResource(resId, { tab_id: targetTabId });
        const latestWs = workspaceData?.workspace;
        const attached = Object.values(latestWs?.surfaces ?? {}).find(
          (s) => s.resource_id === resId,
        );
        if (attached) {
          await closeSurface(attached.id, "terminate");
        }
      }}
      closedEntries={closedEntries}
      onReopenClosed={(closedId) => void reopenClosed(closedId, activeTab?.id)}
    />
  );

  return (
    <>
      <Shell
        sidebarChildren={sidebarNode}
        bottomBarChildren={
          isMobile && workspace && activeTab && stacks.length > 0 ? (
            <GridMobileStackBar
              stacks={stacks}
              focusedStackId={effectiveMobileStackId}
              surfaces={workspace.surfaces}
              onSelectStack={(stackId) =>
                setMobileStackSelection({ tabId: activeTab.id, stackId })
              }
              onAddSurface={() => {
                if (focusedStack) {
                  void handleAddSurfaceToStack(focusedStack.id, "terminal");
                }
              }}
              onCloseActiveSurface={() => {
                if (focusedSurface) {
                  handleSmartCloseSurface(focusedSurface.id);
                }
              }}
            />
          ) : null
        }
        statusBarChildren={
          !isMobile ? (
            <GridStatusBar
              workspace={workspace}
              daemonHealth={daemonHealth}
              focusedSurface={focusedSurface}
              focusedReconciled={focusedReconciled}
              onOpenShortcuts={() => setShortcutsOpen(true)}
              expanded={statusBarExpanded}
              onToggleExpanded={setStatusBarExpanded}
              sidebarOpen={sidebarOpen}
            />
          ) : null
        }
      >
        <div
          data-testid="grid-workspace-content"
          style={{ gridArea: "content" }}
          className={`h-full w-full min-h-0 min-w-0 overflow-hidden ${
            isMobile
              ? "rounded-none border-0 bg-bg-primary"
              : isDesktopSplitStage
                ? "rounded-none border-0 bg-bg-chrome"
                : "rounded-md rk-card-border bg-bg-primary"
          }`}
        >
          {mainContent}
        </div>
      </Shell>

      <GridCloseDialog
        target={closeTarget}
        busy={mutating}
        onClose={() => setCloseTarget(null)}
        onDetach={() => {
          const target = closeTarget;
          setCloseTarget(null);
          if (!target) return;
          if (target.kind === "surface") {
            void closeSurface(target.surface.id, "detach");
          } else {
            void closeTab(target.tab.id, "detach");
          }
        }}
        onTerminate={() => {
          const target = closeTarget;
          setCloseTarget(null);
          if (!target) return;
          if (target.kind === "surface") {
            void closeSurface(target.surface.id, "terminate");
          } else {
            void closeTab(target.tab.id, "terminate");
          }
        }}
      />

      <GridShortcutsDialog
        open={shortcutsOpen}
        onClose={() => setShortcutsOpen(false)}
      />

      {newWsModalOpen && (
        <Dialog title="New Grid Workspace" onClose={() => setNewWsModalOpen(false)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const name = newWsNameInput.trim() || newWsSlugInput.trim() || "Workspace";
              const slug = newWsSlugInput.trim() || slugifyWorkspaceName(name);
              setNewWsModalOpen(false);
              void createWorkspace({ slug, name }, { navigate: true });
            }}
            className="space-y-3 font-mono text-xs"
          >
            <input
              type="text"
              autoFocus
              value={newWsNameInput}
              onChange={(e) => setNewWsNameInput(e.target.value)}
              placeholder="Workspace name"
              className="w-full h-8 px-2.5 rounded border border-border bg-bg-inset text-text-primary"
            />
            <input
              type="text"
              value={newWsSlugInput}
              onChange={(e) => setNewWsSlugInput(e.target.value)}
              placeholder={newWsNameInput ? slugifyWorkspaceName(newWsNameInput) : "slug"}
              className="w-full h-8 px-2.5 rounded border border-border bg-bg-inset text-text-primary"
            />
            <div className="flex justify-end gap-2">
              <Control
                variant="confirm"
                type="button"
                onClick={() => setNewWsModalOpen(false)}
                className="px-3 py-1"
              >
                Cancel
              </Control>
              <Control
                variant="wide"
                type="submit"
                className="px-3 py-1 border-accent text-accent"
              >
                Create
              </Control>
            </div>
          </form>
        </Dialog>
      )}

      {renameTarget && (
        <Dialog
          title={renameTarget.kind === "workspace" ? "Rename Workspace" : "Rename Tab"}
          onClose={() => setRenameTarget(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const trimmed = renameTarget.value.trim();
              const target = renameTarget;
              setRenameTarget(null);
              if (!trimmed) return;
              if (target.kind === "workspace") {
                void updateWorkspace(target.id, { name: trimmed });
              } else {
                void updateTab(target.id, { title: trimmed });
              }
            }}
            className="space-y-3 font-mono text-xs"
          >
            <input
              type="text"
              autoFocus
              value={renameTarget.value}
              onChange={(e) =>
                setRenameTarget((prev) => (prev ? { ...prev, value: e.target.value } : null))
              }
              className="w-full h-8 px-2.5 rounded border border-border bg-bg-inset text-text-primary"
            />
            <div className="flex justify-end gap-2">
              <Control
                variant="confirm"
                type="button"
                onClick={() => setRenameTarget(null)}
                className="px-3 py-1"
              >
                Cancel
              </Control>
              <Control
                variant="wide"
                type="submit"
                className="px-3 py-1 border-accent text-accent"
              >
                Save
              </Control>
            </div>
          </form>
        </Dialog>
      )}
    </>
  );
}
