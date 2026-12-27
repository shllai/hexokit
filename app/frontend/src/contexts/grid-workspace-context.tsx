import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  GridApiError,
  addGridSurface,
  attachGridResource,
  closeGridSurface,
  closeGridTab,
  createGridTab,
  createGridWorkspace,
  deleteGridWorkspace,
  fetchGridClosed,
  fetchGridHost,
  fetchGridWorkspace,
  moveGridSurface,
  reopenGridClosed,
  reorderGridTabs,
  respawnGridResource,
  updateGridLayout,
  updateGridSurface,
  updateGridTab,
  updateGridWorkspace,
  type AddSurfaceRequest,
  type AttachResourceRequest,
  type CreateTabRequest,
  type CreateWorkspaceRequest,
  type MoveSurfaceRequest,
  type UpdateSurfaceRequest,
  type UpdateTabRequest,
  type UpdateWorkspaceRequest,
} from "@/api/grid-client";
import { useOptionalToast } from "@/components/toast";
import { findGridStack, findStackForSurface, resolveFocusedStackId } from "@/lib/grid-layout";
import type {
  CloseMode,
  ClosedEntry,
  LayoutNode,
  ReconciledHost,
  ReconciledWorkspace,
  Surface,
  Tab,
  WorkspaceDoc,
} from "@/types/grid";

export interface GridStoreErrorInfo {
  message: string;
  path?: string;
  corrupt: boolean;
}

export interface GridWorkspaceContextValue {
  hostData: ReconciledHost | null;
  hostLoading: boolean;
  hostError: GridStoreErrorInfo | null;
  workspaceData: ReconciledWorkspace | null;
  workspaceLoading: boolean;
  workspaceError: GridStoreErrorInfo | null;
  workspace: WorkspaceDoc | null;
  activeTab: Tab | null;
  focusedStackId: string | null;
  maximizedStackId: string | null;
  guiCapture: boolean;
  closedEntries: ClosedEntry[];
  mutating: boolean;

  refreshHost: () => Promise<ReconciledHost | null>;
  refreshWorkspace: (wsIdOrSlug?: string) => Promise<ReconciledWorkspace | null>;
  refreshAll: () => Promise<void>;

  createWorkspace: (
    req: Omit<CreateWorkspaceRequest, "expected_rev">,
    opts?: { navigate?: boolean },
  ) => Promise<WorkspaceDoc | null>;
  updateWorkspace: (
    wsIdOrSlug: string,
    patch: Omit<UpdateWorkspaceRequest, "expected_rev">,
  ) => Promise<WorkspaceDoc | null>;
  deleteWorkspace: (wsIdOrSlug: string, force?: boolean) => Promise<boolean>;

  createTab: (
    req: Omit<CreateTabRequest, "expected_rev">,
    opts?: { navigate?: boolean },
  ) => Promise<Tab | null>;
  reorderTabs: (tabOrder: string[]) => Promise<boolean>;
  updateTab: (tabId: string, patch: Omit<UpdateTabRequest, "expected_rev">) => Promise<boolean>;
  closeTab: (tabId: string, mode: CloseMode) => Promise<boolean>;

  addSurface: (req: Omit<AddSurfaceRequest, "expected_rev">) => Promise<boolean>;
  moveSurface: (req: Omit<MoveSurfaceRequest, "expected_rev">) => Promise<boolean>;
  updateSurface: (
    surfaceId: string,
    patch: Omit<UpdateSurfaceRequest, "expected_rev">,
  ) => Promise<boolean>;
  closeSurface: (surfaceId: string, mode: CloseMode) => Promise<boolean>;

  focusStack: (tabId: string, stackId: string) => void;
  selectSurface: (tabId: string, surfaceId: string) => void;
  reorderStack: (tabId: string, stackId: string, surfaceIds: string[]) => void;
  setSplitWeights: (tabId: string, path: number[], weights: number[]) => void;

  respawnResource: (resId: string) => Promise<boolean>;
  attachResource: (
    resId: string,
    req: Omit<AttachResourceRequest, "expected_rev">,
  ) => Promise<Surface | null>;
  terminateDetachedResource: (resId: string, preferredTabId?: string) => Promise<boolean>;
  reopenClosed: (closedId: string, targetTabId?: string) => Promise<boolean>;

  setMaximizedStackId: (stackId: string | null) => void;
  toggleMaximizeStack: (stackId?: string | null) => void;
  toggleGuiCapture: () => void;
}

const GridWorkspaceContext = createContext<GridWorkspaceContextValue | null>(null);

export interface GridWorkspaceProviderProps {
  workspaceParam?: string;
  tabParam?: string;
  surfaceFragment?: string;
  onClearSurfaceFragment?: () => void;
  onNavigateGrid?: (workspaceSlugOrId?: string, tabId?: string, replace?: boolean) => void;
  children: ReactNode;
}

function updateLayoutNodeInTree(
  node: LayoutNode | null,
  updater: (n: LayoutNode) => LayoutNode,
): LayoutNode | null {
  if (!node) return null;
  const updated = updater(node);
  if (updated.type === "split") {
    return {
      ...updated,
      children: updated.children
        .map((ch) => updateLayoutNodeInTree(ch, updater))
        .filter((ch): ch is LayoutNode => ch !== null),
    };
  }
  return updated;
}

function applyOptimisticSplitWeights(
  node: LayoutNode | null,
  path: number[],
  weights: number[],
): LayoutNode | null {
  if (!node) return null;
  if (path.length === 0) {
    if (node.type !== "split") return node;
    return { ...node, weights };
  }
  if (node.type !== "split") return node;
  const [head, ...rest] = path;
  if (head < 0 || head >= node.children.length) return node;
  const nextChildren = [...node.children];
  const updatedChild = applyOptimisticSplitWeights(nextChildren[head], rest, weights);
  if (updatedChild) nextChildren[head] = updatedChild;
  return { ...node, children: nextChildren };
}

export function GridWorkspaceProvider({
  workspaceParam,
  tabParam,
  surfaceFragment,
  onClearSurfaceFragment,
  onNavigateGrid,
  children,
}: GridWorkspaceProviderProps) {
  const toast = useOptionalToast();

  const [hostData, setHostData] = useState<ReconciledHost | null>(null);
  const [hostLoading, setHostLoading] = useState(true);
  const [hostError, setHostError] = useState<GridStoreErrorInfo | null>(null);

  const [workspaceData, setWorkspaceData] = useState<ReconciledWorkspace | null>(null);
  const [workspaceLoading, setWorkspaceLoading] = useState(false);
  const [workspaceError, setWorkspaceError] = useState<GridStoreErrorInfo | null>(null);

  const [closedEntries, setClosedEntries] = useState<ClosedEntry[]>([]);
  const [focusedStackOverride, setFocusedStackOverride] = useState<{
    tabId: string;
    stackId: string;
  } | null>(null);
  const [maximizedStackId, setMaximizedStackId] = useState<string | null>(null);
  const [guiCapture, setGuiCapture] = useState(false);
  const [mutatingCount, setMutatingCount] = useState(0);

  const hostRef = useRef<ReconciledHost | null>(null);
  hostRef.current = hostData;
  const workspaceRef = useRef<ReconciledWorkspace | null>(null);
  workspaceRef.current = workspaceData;
  const workspaceParamRef = useRef(workspaceParam);
  workspaceParamRef.current = workspaceParam;
  const onNavigateRef = useRef(onNavigateGrid);
  onNavigateRef.current = onNavigateGrid;

  // Serialize all mutations so rapid user actions never self-conflict on expected_rev.
  const queueRef = useRef<Promise<unknown>>(Promise.resolve());
  const lastFocusRefreshRef = useRef(0);
  const handledFragmentRef = useRef<string | null>(null);

  const workspace = workspaceData?.workspace ?? null;

  const activeTab = useMemo<Tab | null>(() => {
    if (!workspace) return null;
    if (tabParam && workspace.tabs[tabParam]) {
      return workspace.tabs[tabParam];
    }
    const firstId = workspace.tab_order[0];
    return firstId ? (workspace.tabs[firstId] ?? null) : null;
  }, [workspace, tabParam]);

  const focusedStackId = useMemo<string | null>(() => {
    if (!activeTab) return null;
    if (
      focusedStackOverride &&
      focusedStackOverride.tabId === activeTab.id &&
      activeTab.layout &&
      findGridStack(activeTab.layout, focusedStackOverride.stackId)
    ) {
      return focusedStackOverride.stackId;
    }
    return resolveFocusedStackId(activeTab);
  }, [activeTab, focusedStackOverride]);

  const refreshHost = useCallback(async (): Promise<ReconciledHost | null> => {
    try {
      const next = await fetchGridHost();
      hostRef.current = next;
      setHostData(next);
      if (next.store_state === "corrupt") {
        setHostError({
          message: next.error || "Grid host store is corrupt",
          path: next.path,
          corrupt: true,
        });
      } else {
        setHostError(null);
      }
      return next;
    } catch (err) {
      if (err instanceof GridApiError && err.code === "store_corrupt") {
        setHostError({ message: err.message, path: err.path, corrupt: true });
      } else {
        setHostError({
          message: err instanceof Error ? err.message : "Failed to load Grid host",
          corrupt: false,
        });
      }
      return null;
    } finally {
      setHostLoading(false);
    }
  }, []);

  const refreshClosed = useCallback(async (wsId: string): Promise<void> => {
    try {
      const entries = await fetchGridClosed(wsId);
      setClosedEntries(entries);
    } catch {
      // Closed ring is supplementary undo state; preserve existing list on transient error.
    }
  }, []);

  const refreshWorkspace = useCallback(
    async (wsIdOrSlug?: string): Promise<ReconciledWorkspace | null> => {
      const target = wsIdOrSlug ?? workspaceParamRef.current;
      if (!target) {
        setWorkspaceData(null);
        setWorkspaceError(null);
        setClosedEntries([]);
        setWorkspaceLoading(false);
        return null;
      }
      setWorkspaceLoading((prev) => prev || workspaceRef.current?.workspace?.id !== target);
      try {
        const next = await fetchGridWorkspace(target);
        workspaceRef.current = next;
        setWorkspaceData(next);
        if (next.store_state === "corrupt") {
          setWorkspaceError({
            message: next.error || "Grid workspace store is corrupt",
            path: next.path,
            corrupt: true,
          });
          setClosedEntries([]);
        } else {
          setWorkspaceError(null);
          if (next.workspace?.id) {
            void refreshClosed(next.workspace.id);
          }
        }
        return next;
      } catch (err) {
        if (err instanceof GridApiError && err.code === "store_corrupt") {
          setWorkspaceError({ message: err.message, path: err.path, corrupt: true });
        } else {
          setWorkspaceError({
            message: err instanceof Error ? err.message : "Failed to load Grid workspace",
            corrupt: false,
          });
        }
        return null;
      } finally {
        setWorkspaceLoading(false);
      }
    },
    [refreshClosed],
  );

  const refreshAll = useCallback(async () => {
    const h = await refreshHost();
    const target = workspaceParamRef.current;
    if (target) {
      await refreshWorkspace(target);
    } else if (h && h.workspaces.length > 0) {
      onNavigateRef.current?.(h.workspaces[0].slug, undefined, true);
    }
  }, [refreshHost, refreshWorkspace]);

  // Initial load and route-param changes.
  useEffect(() => {
    let active = true;
    void (async () => {
      const h = await refreshHost();
      if (!active) return;
      if (workspaceParam) {
        await refreshWorkspace(workspaceParam);
      } else {
        setWorkspaceData(null);
        setWorkspaceError(null);
        setClosedEntries([]);
        if (h && h.store_state === "ok" && h.workspaces.length > 0) {
          onNavigateRef.current?.(h.workspaces[0].slug, undefined, true);
        }
      }
    })();
    return () => {
      active = false;
    };
  }, [workspaceParam, refreshHost, refreshWorkspace]);

  // Clear ephemeral per-viewer maximize and GUI capture when active tab changes.
  const activeTabId = activeTab?.id ?? null;
  useEffect(() => {
    setMaximizedStackId(null);
    setGuiCapture(false);
    handledFragmentRef.current = null;
  }, [activeTabId]);

  // Handle #sfc_<ulid> focus fragment once the tab is loaded.
  useEffect(() => {
    if (!surfaceFragment || !activeTab || !workspace) return;
    const key = `${activeTab.id}:${surfaceFragment}`;
    if (handledFragmentRef.current === key) return;
    const stk = findStackForSurface(activeTab.layout, surfaceFragment);
    if (!stk) return;
    handledFragmentRef.current = key;
    setFocusedStackOverride({ tabId: activeTab.id, stackId: stk.id });
    if (stk.active_surface_id !== surfaceFragment || activeTab.focused_stack_id !== stk.id) {
      void enqueueWorkspaceMutation(async (wsDoc) => {
        const res = await updateGridLayout(wsDoc.id, {
          expected_rev: wsDoc.rev,
          tab_id: activeTab.id,
          action: "select_surface",
          surface_id: surfaceFragment,
        });
        return { doc: res.workspace, reconcile: false };
      });
    }
    onClearSurfaceFragment?.();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [surfaceFragment, activeTab, workspace]);

  // Re-reconcile cleanly on window focus and tab visibility restore (no polling).
  useEffect(() => {
    const maybeRefresh = () => {
      const now = Date.now();
      if (now - lastFocusRefreshRef.current < 500) return;
      lastFocusRefreshRef.current = now;
      void refreshHost();
      if (workspaceParamRef.current) {
        void refreshWorkspace(workspaceParamRef.current);
      }
    };
    const onFocus = () => maybeRefresh();
    const onVisibility = () => {
      if (document.visibilityState === "visible") maybeRefresh();
    };
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [refreshHost, refreshWorkspace]);

  const handleApiError = useCallback(
    (err: unknown) => {
      if (err instanceof GridApiError) {
        if (err.code === "rev_conflict") {
          if (err.workspace) {
            const authWs = err.workspace;
            workspaceRef.current = workspaceRef.current
              ? { ...workspaceRef.current, store_state: "ok", workspace: authWs }
              : { store_state: "ok", workspace: authWs };
            setWorkspaceData(workspaceRef.current);
          }
          if (err.host) {
            const authHost = err.host;
            if (hostRef.current) {
              hostRef.current = { ...hostRef.current, store_state: "ok", host: authHost };
              setHostData(hostRef.current);
            }
          }
          void refreshHost();
          if (workspaceParamRef.current) {
            void refreshWorkspace(workspaceParamRef.current);
          }
          toast?.addToast(
            `External update detected (rev ${err.currentRev ?? "?"}) — workspace synced`,
            "info",
          );
          return;
        }
        if (err.code === "store_corrupt") {
          setWorkspaceError({ message: err.message, path: err.path, corrupt: true });
          toast?.addToast(err.message, "error");
          return;
        }
        toast?.addToast(err.message, "error");
        return;
      }
      toast?.addToast(err instanceof Error ? err.message : "Grid operation failed", "error");
    },
    [refreshHost, refreshWorkspace, toast],
  );

  const enqueueTask = useCallback(<T,>(fn: () => Promise<T>): Promise<T> => {
    setMutatingCount((c) => c + 1);
    const next = queueRef.current.then(fn, fn).finally(() => {
      setMutatingCount((c) => Math.max(0, c - 1));
    });
    queueRef.current = next.catch(() => undefined);
    return next;
  }, []);

  const enqueueWorkspaceMutation = useCallback(
    <T = WorkspaceDoc>(
      fn: (wsDoc: WorkspaceDoc) => Promise<{ doc: WorkspaceDoc; value?: T; reconcile?: boolean }>,
    ): Promise<{ ok: boolean; doc?: WorkspaceDoc; value?: T }> => {
      return enqueueTask(async () => {
        const wsDoc = workspaceRef.current?.workspace;
        if (!wsDoc) return { ok: false };
        try {
          const res = await fn(wsDoc);
          const nextWorkspaceData = workspaceRef.current
            ? { ...workspaceRef.current, store_state: "ok" as const, workspace: res.doc }
            : { store_state: "ok" as const, workspace: res.doc };
          workspaceRef.current = nextWorkspaceData;
          setWorkspaceData(nextWorkspaceData);
          if (res.reconcile !== false) {
            await refreshWorkspace(res.doc.id);
          }
          return { ok: true, doc: res.doc, value: res.value };
        } catch (err) {
          handleApiError(err);
          return { ok: false };
        }
      });
    },
    [enqueueTask, handleApiError, refreshWorkspace],
  );

  const createWorkspace = useCallback(
    async (
      req: Omit<CreateWorkspaceRequest, "expected_rev">,
      opts?: { navigate?: boolean },
    ): Promise<WorkspaceDoc | null> => {
      return enqueueTask(async () => {
        const host = hostRef.current?.host;
        const expected_rev = host?.rev ?? 0;
        try {
          const res = await createGridWorkspace({ ...req, expected_rev });
          await refreshHost();
          if (opts?.navigate !== false) {
            onNavigateRef.current?.(res.workspace.slug, undefined, false);
          }
          return res.workspace;
        } catch (err) {
          handleApiError(err);
          return null;
        }
      });
    },
    [enqueueTask, handleApiError, refreshHost],
  );

  const updateWorkspace = useCallback(
    async (
      wsIdOrSlug: string,
      patch: Omit<UpdateWorkspaceRequest, "expected_rev">,
    ): Promise<WorkspaceDoc | null> => {
      return enqueueTask(async () => {
        const currentWs = workspaceRef.current?.workspace;
        let expectedRev = currentWs?.rev;
        if (
          expectedRev === undefined ||
          (currentWs?.id !== wsIdOrSlug && currentWs?.slug !== wsIdOrSlug)
        ) {
          const fetched = await fetchGridWorkspace(wsIdOrSlug).catch(() => null);
          expectedRev = fetched?.workspace?.rev;
        }
        if (expectedRev === undefined) return null;
        try {
          const res = await updateGridWorkspace(wsIdOrSlug, {
            ...patch,
            expected_rev: expectedRev,
          });
          await refreshHost();
          if (workspaceRef.current?.workspace?.id === res.workspace.id) {
            setWorkspaceData((prev) => (prev ? { ...prev, workspace: res.workspace } : prev));
            if (patch.slug && workspaceParamRef.current !== res.workspace.slug) {
              onNavigateRef.current?.(res.workspace.slug, tabParam, true);
            }
          }
          return res.workspace;
        } catch (err) {
          handleApiError(err);
          return null;
        }
      });
    },
    [enqueueTask, handleApiError, refreshHost, tabParam],
  );

  const deleteWorkspace = useCallback(
    async (wsIdOrSlug: string, force: boolean = false): Promise<boolean> => {
      return enqueueTask(async () => {
        const hostRev = hostRef.current?.host.rev;
        if (hostRev === undefined) return false;
        try {
          const res = await deleteGridWorkspace(wsIdOrSlug, {
            expected_rev: hostRev,
            force,
          });
          const refreshed = await refreshHost();
          const currentWs = workspaceRef.current?.workspace;
          if (currentWs && (currentWs.id === wsIdOrSlug || currentWs.slug === wsIdOrSlug)) {
            const nextSlug = refreshed?.workspaces[0]?.slug;
            onNavigateRef.current?.(nextSlug, undefined, true);
          }
          void res;
          return true;
        } catch (err) {
          handleApiError(err);
          return false;
        }
      });
    },
    [enqueueTask, handleApiError, refreshHost],
  );

  const createTab = useCallback(
    async (
      req: Omit<CreateTabRequest, "expected_rev">,
      opts?: { navigate?: boolean },
    ): Promise<Tab | null> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await createGridTab(wsDoc.id, { ...req, expected_rev: wsDoc.rev });
        return {
          doc: out.workspace,
          value: out.tab,
          reconcile: req.surface?.kind === "terminal" || !req.surface,
        };
      });
      if (!res.ok || !res.value || !res.doc) return null;
      await refreshHost();
      if (opts?.navigate !== false) {
        onNavigateRef.current?.(res.doc.slug, res.value.id, false);
      }
      return res.value;
    },
    [enqueueWorkspaceMutation, refreshHost],
  );

  const reorderTabs = useCallback(
    async (tabOrder: string[]): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await reorderGridTabs(wsDoc.id, {
          expected_rev: wsDoc.rev,
          tab_order: tabOrder,
        });
        return { doc: out.workspace, reconcile: false };
      });
      return res.ok;
    },
    [enqueueWorkspaceMutation],
  );

  const updateTab = useCallback(
    async (tabId: string, patch: Omit<UpdateTabRequest, "expected_rev">): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await updateGridTab(wsDoc.id, tabId, {
          ...patch,
          expected_rev: wsDoc.rev,
        });
        return { doc: out.workspace, reconcile: false };
      });
      return res.ok;
    },
    [enqueueWorkspaceMutation],
  );

  const closeTab = useCallback(
    async (tabId: string, mode: CloseMode): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await closeGridTab(wsDoc.id, tabId, {
          expected_rev: wsDoc.rev,
          mode,
        });
        return { doc: out.workspace, reconcile: true };
      });
      if (!res.ok || !res.doc) return false;
      await refreshHost();
      if (activeTab?.id === tabId) {
        const nextTab = res.doc.tab_order[0];
        onNavigateRef.current?.(res.doc.slug, nextTab, true);
      }
      return true;
    },
    [activeTab?.id, enqueueWorkspaceMutation, refreshHost],
  );

  const addSurface = useCallback(
    async (req: Omit<AddSurfaceRequest, "expected_rev">): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await addGridSurface(wsDoc.id, {
          ...req,
          expected_rev: wsDoc.rev,
        });
        return { doc: out.workspace, reconcile: true };
      });
      if (res.ok && req.surface.kind === "terminal") {
        await refreshHost();
      }
      return res.ok;
    },
    [enqueueWorkspaceMutation, refreshHost],
  );

  const moveSurface = useCallback(
    async (req: Omit<MoveSurfaceRequest, "expected_rev">): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await moveGridSurface(wsDoc.id, {
          ...req,
          expected_rev: wsDoc.rev,
        });
        return { doc: out.workspace, reconcile: true };
      });
      return res.ok;
    },
    [enqueueWorkspaceMutation],
  );

  const updateSurface = useCallback(
    async (
      surfaceId: string,
      patch: Omit<UpdateSurfaceRequest, "expected_rev">,
    ): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await updateGridSurface(wsDoc.id, surfaceId, {
          ...patch,
          expected_rev: wsDoc.rev,
        });
        return { doc: out.workspace, reconcile: patch.webview_url !== undefined };
      });
      return res.ok;
    },
    [enqueueWorkspaceMutation],
  );

  const attachResource = useCallback(
    async (
      resId: string,
      req: Omit<AttachResourceRequest, "expected_rev">,
    ): Promise<Surface | null> => {
      const res = await enqueueWorkspaceMutation<Surface>(async (wsDoc) => {
        const out = await attachGridResource(wsDoc.id, resId, {
          ...req,
          expected_rev: wsDoc.rev,
        });
        return { doc: out.workspace, value: out.surface, reconcile: true };
      });
      return res.ok ? (res.value ?? null) : null;
    },
    [enqueueWorkspaceMutation],
  );

  const terminateDetachedResource = useCallback(
    async (resId: string, preferredTabId?: string): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const existingTabId =
          preferredTabId && wsDoc.tabs[preferredTabId]
            ? preferredTabId
            : wsDoc.tab_order[0];

        if (existingTabId) {
          const attached = await attachGridResource(wsDoc.id, resId, {
            expected_rev: wsDoc.rev,
            tab_id: existingTabId,
          });
          const closed = await closeGridSurface(wsDoc.id, attached.surface.id, {
            expected_rev: attached.workspace.rev,
            mode: "terminate",
          });
          return { doc: closed.workspace, reconcile: true };
        }

        // 0-tab workspace: attach into an ephemeral tab, terminate the surface
        // (killing any PTY), then remove the empty tab via mode="detach" so
        // no spurious empty tab enters Recently Closed.
        const createdTab = await createGridTab(wsDoc.id, {
          expected_rev: wsDoc.rev,
          title: "Cleanup",
        });
        const attached = await attachGridResource(wsDoc.id, resId, {
          expected_rev: createdTab.workspace.rev,
          tab_id: createdTab.tab.id,
        });
        const closedSfc = await closeGridSurface(wsDoc.id, attached.surface.id, {
          expected_rev: attached.workspace.rev,
          mode: "terminate",
        });
        const closedTab = await closeGridTab(wsDoc.id, createdTab.tab.id, {
          expected_rev: closedSfc.workspace.rev,
          mode: "detach",
        });
        return { doc: closedTab.workspace, reconcile: true };
      });
      return res.ok;
    },
    [enqueueWorkspaceMutation],
  );

  const closeSurface = useCallback(
    async (surfaceId: string, mode: CloseMode): Promise<boolean> => {
      const currentWs = workspaceRef.current?.workspace;
      const closingSurface = currentWs?.surfaces[surfaceId];
      const targetTabId =
        activeTab?.id ?? currentWs?.tab_order[0] ?? undefined;

      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await closeGridSurface(wsDoc.id, surfaceId, {
          expected_rev: wsDoc.rev,
          mode,
        });
        return { doc: out.workspace, reconcile: true };
      });
      if (!res.ok) return false;
      if (mode === "detach" && closingSurface) {
        const label = closingSurface.title || closingSurface.kind;
        toast?.addToast(
          `Detached ${label} — still running in Detached Resources`,
          "info",
          targetTabId
            ? {
                label: "Undo / Attach",
                onSelect: () => {
                  void attachResource(closingSurface.resource_id, { tab_id: targetTabId });
                },
              }
            : undefined,
        );
      }
      return true;
    },
    [activeTab?.id, attachResource, enqueueWorkspaceMutation, toast],
  );

  const focusStack = useCallback(
    (tabId: string, stackId: string) => {
      setFocusedStackOverride({ tabId, stackId });
      const wsDoc = workspaceRef.current?.workspace;
      const tab = wsDoc?.tabs[tabId];
      if (!tab || tab.focused_stack_id === stackId) return;
      void enqueueWorkspaceMutation(async (latest) => {
        if (latest.tabs[tabId]?.focused_stack_id === stackId) {
          return { doc: latest, reconcile: false };
        }
        const out = await updateGridLayout(latest.id, {
          expected_rev: latest.rev,
          tab_id: tabId,
          action: "focus_stack",
          stack_id: stackId,
        });
        return { doc: out.workspace, reconcile: false };
      });
    },
    [enqueueWorkspaceMutation],
  );

  const selectSurface = useCallback(
    (tabId: string, surfaceId: string) => {
      const wsDoc = workspaceRef.current?.workspace;
      const tab = wsDoc?.tabs[tabId];
      if (tab) {
        const stk = findStackForSurface(tab.layout, surfaceId);
        if (stk) {
          setFocusedStackOverride({ tabId, stackId: stk.id });
        }
      }
      setWorkspaceData((prev) => {
        if (!prev?.workspace) return prev;
        const curTab = prev.workspace.tabs[tabId];
        if (!curTab) return prev;
        const nextLayout = updateLayoutNodeInTree(curTab.layout, (node) =>
          node.type === "stack" && node.surface_ids.includes(surfaceId)
            ? { ...node, active_surface_id: surfaceId }
            : node,
        );
        return {
          ...prev,
          workspace: {
            ...prev.workspace,
            tabs: {
              ...prev.workspace.tabs,
              [tabId]: { ...curTab, layout: nextLayout },
            },
          },
        };
      });
      void enqueueWorkspaceMutation(async (latest) => {
        const out = await updateGridLayout(latest.id, {
          expected_rev: latest.rev,
          tab_id: tabId,
          action: "select_surface",
          surface_id: surfaceId,
        });
        return { doc: out.workspace, reconcile: false };
      });
    },
    [enqueueWorkspaceMutation],
  );

  const reorderStack = useCallback(
    (tabId: string, stackId: string, surfaceIds: string[]) => {
      setWorkspaceData((prev) => {
        if (!prev?.workspace) return prev;
        const curTab = prev.workspace.tabs[tabId];
        if (!curTab) return prev;
        const nextLayout = updateLayoutNodeInTree(curTab.layout, (node) =>
          node.type === "stack" && node.id === stackId ? { ...node, surface_ids: surfaceIds } : node,
        );
        return {
          ...prev,
          workspace: {
            ...prev.workspace,
            tabs: {
              ...prev.workspace.tabs,
              [tabId]: { ...curTab, layout: nextLayout },
            },
          },
        };
      });
      void enqueueWorkspaceMutation(async (latest) => {
        const out = await updateGridLayout(latest.id, {
          expected_rev: latest.rev,
          tab_id: tabId,
          action: "reorder_stack",
          stack_id: stackId,
          surface_ids: surfaceIds,
        });
        return { doc: out.workspace, reconcile: false };
      });
    },
    [enqueueWorkspaceMutation],
  );

  const setSplitWeights = useCallback(
    (tabId: string, path: number[], weights: number[]) => {
      setWorkspaceData((prev) => {
        if (!prev?.workspace) return prev;
        const curTab = prev.workspace.tabs[tabId];
        if (!curTab) return prev;
        return {
          ...prev,
          workspace: {
            ...prev.workspace,
            tabs: {
              ...prev.workspace.tabs,
              [tabId]: {
                ...curTab,
                layout: applyOptimisticSplitWeights(curTab.layout, path, weights),
              },
            },
          },
        };
      });
      void enqueueWorkspaceMutation(async (latest) => {
        const out = await updateGridLayout(latest.id, {
          expected_rev: latest.rev,
          tab_id: tabId,
          action: "set_split_weights",
          path,
          weights,
        });
        return { doc: out.workspace, reconcile: false };
      });
    },
    [enqueueWorkspaceMutation],
  );

  const respawnResource = useCallback(
    async (resId: string): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await respawnGridResource(wsDoc.id, resId, { expected_rev: wsDoc.rev });
        return { doc: out.workspace, reconcile: true };
      });
      if (res.ok) await refreshHost();
      return res.ok;
    },
    [enqueueWorkspaceMutation, refreshHost],
  );

  const reopenClosed = useCallback(
    async (closedId: string, targetTabId?: string): Promise<boolean> => {
      const res = await enqueueWorkspaceMutation(async (wsDoc) => {
        const out = await reopenGridClosed(wsDoc.id, closedId, {
          expected_rev: wsDoc.rev,
          target_tab_id: targetTabId,
        });
        return { doc: out.workspace, reconcile: true };
      });
      if (res.ok) await refreshHost();
      return res.ok;
    },
    [enqueueWorkspaceMutation, refreshHost],
  );

  const toggleMaximizeStack = useCallback(
    (stackId?: string | null) => {
      const target = stackId ?? focusedStackId;
      if (!target) return;
      setMaximizedStackId((prev) => (prev === target ? null : target));
    },
    [focusedStackId],
  );

  const toggleGuiCapture = useCallback(() => {
    setGuiCapture((prev) => !prev);
  }, []);

  const value = useMemo<GridWorkspaceContextValue>(
    () => ({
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
      mutating: mutatingCount > 0,
      refreshHost,
      refreshWorkspace,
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
      terminateDetachedResource,
      reopenClosed,
      setMaximizedStackId,
      toggleMaximizeStack,
      toggleGuiCapture,
    }),
    [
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
      mutatingCount,
      refreshHost,
      refreshWorkspace,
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
      terminateDetachedResource,
      reopenClosed,
      toggleMaximizeStack,
      toggleGuiCapture,
    ],
  );

  return (
    <GridWorkspaceContext.Provider value={value}>{children}</GridWorkspaceContext.Provider>
  );
}

export function useGridWorkspace(): GridWorkspaceContextValue {
  const ctx = useContext(GridWorkspaceContext);
  if (!ctx) {
    throw new Error("useGridWorkspace must be used within GridWorkspaceProvider");
  }
  return ctx;
}
