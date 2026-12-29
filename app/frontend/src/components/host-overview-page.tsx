import { useState, useCallback, useMemo, useRef, useEffect } from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  getHopRepos,
  isInfraServer,
  listServers,
  scanHopRepos,
  DAEMON_SERVER,
  type HopRepo,
  type HopReposResponse,
  type ServerInfo,
} from "@/api/client";
import {
  createGridTab,
  createGridWorkspace,
  deleteGridWorkspace,
  fetchGridHost,
  fetchGridWorkspace,
  importTmuxToGrid,
  reorderGridWorkspaces,
  updateGridWorkspace,
} from "@/api/grid-client";
import { CreateWorkspaceDialog } from "@/components/create-workspace-dialog";
import { controlClass } from "@/components/control";
import { GridSidebar } from "@/components/grid/grid-sidebar";
import { GridStatusBar } from "@/components/grid/grid-status-bar";
import { slugifyWorkspaceName } from "@/components/grid/grid-empty-states";
import { HostMetrics } from "@/components/host-metrics";
import { SectionHeading } from "@/components/section-heading";
import { Shell } from "@/components/shell/shell";
import { SystemCard } from "@/components/system-card";
import { Tip } from "@/components/tip";
import { useToast } from "@/components/toast";
import { ShieldGlyph } from "@/components/top-bar-icons";
import { useChromeDispatch, useChromeState } from "@/contexts/chrome-context";
import { useInstanceName } from "@/contexts/instance-name-context";
import { usePlanQueue } from "@/contexts/plan-context";
import { useHostMetrics, useHostServices, useSessionContext } from "@/contexts/session-context";
import { useSettingsDialog } from "@/contexts/settings-dialog-context";
import { useRegisterTopBarSlot } from "@/contexts/top-bar-slot-context";
import { useCloneHopWorkspace, useCreateWorkspace } from "@/hooks/use-create-workspace";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { usePlanList } from "@/hooks/use-plan";
import { useSidebarResize } from "@/hooks/use-sidebar-resize";
import { useStatusBarExpanded } from "@/hooks/use-status-bar-expanded";
import { abbreviateHomePath } from "@/lib/format";
import { shortHostLabel } from "@/lib/host-label";
import { displayVersion } from "@/lib/palette/version";
import { SETTINGS_PLACES } from "@/lib/settings-address";
import {
  getOpenWorkspacesForRepo,
  nextWorkspaceNameForRepo,
  openWorkspacesByPath,
} from "@/lib/workspace-launcher";
import type { ProjectSession } from "@/types";
import type { ReconciledHost } from "@/types/grid";

/** Well-known / system ports (< 1024, the reserved range) — de-emphasized and sorted last. */
function isWellKnownPort(port: number): boolean {
  return port < 1024;
}

const GRID_WS_DRAG_MIME = "application/x-grid-ws-reorder";
const noop = () => {};

export function HostOverviewPage() {
  const {
    servers: daemonServers,
    daemonVersion,
    isConnectedByServer,
    attachServer,
  } = useSessionContext();
  const { sidebarOpen } = useChromeState();
  const { setSidebarOpen, dismissSidebar } = useChromeDispatch();
  const { openSettings } = useSettingsDialog();
  const createWorkspace = useCreateWorkspace();
  const cloneHopWorkspace = useCloneHopWorkspace();

  // Keep rk-daemon attached so SystemCard's jobs / code-server rows stay live.
  useEffect(() => {
    attachServer(DAEMON_SERVER);
  }, [attachServer]);

  const daemonConnected = isConnectedByServer.get(DAEMON_SERVER) ?? true;
  const hostConnected =
    daemonServers.length === 0 || daemonConnected;

  const [hostData, setHostData] = useState<ReconciledHost | null>(null);
  const [hostLoaded, setHostLoaded] = useState(false);
  const [mutating, setMutating] = useState(false);

  const loadHost = useCallback(async () => {
    try {
      const next = await fetchGridHost();
      setHostData(next);
    } catch {
      // Keep previous snapshot or empty state when daemon is unreachable.
    } finally {
      setHostLoaded(true);
    }
  }, []);

  useEffect(() => {
    void loadHost();
  }, [loadHost]);

  const [tmuxServers, setTmuxServers] = useState<ServerInfo[]>([]);
  const [importingServer, setImportingServer] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    void listServers()
      .then((list) => {
        if (cancelled || !Array.isArray(list)) return;
        setTmuxServers(list.filter((s) => !isInfraServer(s.name)));
      })
      .catch(() => {
        if (!cancelled) setTmuxServers([]);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const [showCreateDialog, setShowCreateDialog] = useState(false);
  const [hopData, setHopData] = useState<HopReposResponse>({ status: "missing", repos: [] });
  const [hopScanOpen, setHopScanOpen] = useState(false);
  const [hopScanDir, setHopScanDir] = useState("~/code");
  const [hopScanning, setHopScanning] = useState(false);
  const [hopScanPreview, setHopScanPreview] = useState<string | null>(null);
  const [hopFilter, setHopFilter] = useState("");
  useEffect(() => {
    let cancelled = false;
    void getHopRepos()
      .then((res) => {
        if (!cancelled) setHopData(res);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  const gridWorkspaces = useMemo(() => {
    const list = hostData?.workspaces ?? [];
    const order = hostData?.host.workspace_order ?? [];
    if (order.length === 0) return list;
    const byId = new Map(list.map((w) => [w.id, w]));
    const ordered = order
      .map((id) => byId.get(id))
      .filter((w): w is NonNullable<typeof w> => Boolean(w));
    const seen = new Set(ordered.map((w) => w.id));
    for (const w of list) {
      if (!seen.has(w.id)) ordered.push(w);
    }
    return ordered;
  }, [hostData]);

  const quickPicks = useMemo(() => {
    const seen = new Set<string>();
    const roots: string[] = [];
    for (const ws of gridWorkspaces) {
      if (ws.default_cwd && !seen.has(ws.default_cwd)) {
        seen.add(ws.default_cwd);
        roots.push(ws.default_cwd);
      }
    }
    for (const repo of hopData.repos) {
      if (repo.cloned && repo.path && !seen.has(repo.path)) {
        seen.add(repo.path);
        roots.push(repo.path);
      }
    }
    return roots;
  }, [gridWorkspaces, hopData.repos]);

  const navigate = useNavigate();
  const { addToast } = useToast();

  const hostMetrics = useHostMetrics();
  const isMobile = useIsMobile();
  const { instanceName } = useInstanceName();
  const hostServices = useHostServices();

  const onToggleSidebar = useCallback(
    () => setSidebarOpen(!sidebarOpen),
    [setSidebarOpen, sidebarOpen],
  );
  const topBarSlot = useMemo(
    () => ({
      connected: hostConnected,
      sessions: [],
      currentSession: null,
      currentWindow: null,
      sessionName: "",
      windowName: "",
      sidebarOpen,
      server: "",
      onNavigate: noop,
      onToggleSidebar,
    }),
    [sidebarOpen, onToggleSidebar, hostConnected],
  );
  useRegisterTopBarSlot(topBarSlot);

  const orderedServices = useMemo(() => {
    const regular = hostServices.filter((s) => !isWellKnownPort(s.port));
    const wellKnown = hostServices.filter((s) => isWellKnownPort(s.port));
    const byPort = (a: (typeof hostServices)[number], b: (typeof hostServices)[number]) =>
      a.port - b.port;
    return regular.sort(byPort).concat(wellKnown.sort(byPort));
  }, [hostServices]);

  const planQueue = usePlanQueue();
  const standalonePlans = usePlanList(planQueue === null, { includeUnbound: true });
  const plans = (planQueue ? (planQueue.plans ?? planQueue.boundPlans) : standalonePlans.plans) ?? [];
  const boundPlanCount = plans.filter((p) => p.workspaces.length > 0).length;
  const unboundPlanCount = plans.length - boundPlanCount;
  const openingRef = useRef(false);

  const workspaceSlugs = useMemo(() => gridWorkspaces.map((w) => w.slug), [gridWorkspaces]);
  const hopOpenMap = useMemo(() => {
    const rec: Record<string, ProjectSession[] | undefined> = {};
    for (const ws of gridWorkspaces) {
      rec[ws.slug] = ws.default_cwd
        ? [{ name: ws.name, sessionPath: ws.default_cwd, windows: [] }]
        : [];
    }
    return openWorkspacesByPath(rec, workspaceSlugs);
  }, [gridWorkspaces, workspaceSlugs]);

  const filteredHopRepos = useMemo(() => {
    const q = hopFilter.trim().toLowerCase();
    if (!q) return hopData.repos;
    return hopData.repos.filter(
      (r) =>
        r.name.toLowerCase().includes(q) ||
        r.group.toLowerCase().includes(q) ||
        r.path.toLowerCase().includes(q),
    );
  }, [hopData.repos, hopFilter]);

  // Drag-to-reorder Grid workspace cards
  const dragSourceIdRef = useRef<string | null>(null);
  const [draggingId, setDraggingId] = useState<string | null>(null);

  const handleReorderDrop = useCallback(
    async (targetId: string) => {
      const sourceId = dragSourceIdRef.current;
      dragSourceIdRef.current = null;
      setDraggingId(null);
      if (!sourceId || sourceId === targetId || !hostData) return;
      const currentOrder = gridWorkspaces.map((w) => w.id);
      const fromIdx = currentOrder.indexOf(sourceId);
      const toIdx = currentOrder.indexOf(targetId);
      if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return;
      const nextOrder = [...currentOrder];
      const [moved] = nextOrder.splice(fromIdx, 1);
      nextOrder.splice(toIdx, 0, moved);
      try {
        const res = await reorderGridWorkspaces({
          expected_rev: hostData.host.rev,
          workspace_order: nextOrder,
        });
        setHostData((prev) => (prev ? { ...prev, host: res.host } : prev));
        void loadHost();
      } catch (err) {
        addToast(err instanceof Error ? err.message : "Failed to reorder workspaces", "error");
      }
    },
    [gridWorkspaces, hostData, loadHost, addToast],
  );

  const handleCreate = useCallback(
    (name: string, cwd: string | undefined) => {
      createWorkspace(name, cwd);
      setShowCreateDialog(false);
    },
    [createWorkspace],
  );

  const handleHopLaunch = useCallback(
    (repo: HopRepo) => {
      const targetName = nextWorkspaceNameForRepo(repo, workspaceSlugs);
      if (!repo.cloned) {
        cloneHopWorkspace({ server: targetName, name: repo.name });
        return;
      }
      createWorkspace(targetName, repo.path);
    },
    [workspaceSlugs, cloneHopWorkspace, createWorkspace],
  );

  const handleHopScan = useCallback(
    (dryRun = false) => {
      if (hopScanning) return;
      const dir = hopScanDir.trim() || "~/code";
      setHopScanning(true);
      if (!dryRun) setHopScanPreview(null);
      void scanHopRepos(dir, dryRun ? { dryRun: true } : undefined)
        .then((res) => {
          setHopScanning(false);
          if (dryRun) {
            setHopScanPreview(res.output || "(no changes)");
            return;
          }
          setHopScanPreview(null);
          setHopScanOpen(false);
          setHopData({ status: res.status, configPath: res.configPath, repos: res.repos });
          addToast(
            res.repos.length > 0
              ? `Registered ${res.repos.length} repos with hop`
              : "hop scan complete — no repositories found",
          );
        })
        .catch((err: unknown) => {
          setHopScanning(false);
          addToast(err instanceof Error ? err.message : "Failed to run hop scan");
        });
    },
    [hopScanning, hopScanDir, addToast],
  );

  const handleImportTmux = useCallback(
    async (serverName: string) => {
      if (importingServer) return;
      setImportingServer(serverName);
      try {
        const res = await importTmuxToGrid({ server: serverName });
        addToast(
          `Imported ${res.workspace.name} (${res.workspace.tab_order.length} tab${res.workspace.tab_order.length === 1 ? "" : "s"})`,
          "info",
        );
        await loadHost();
        void navigate({
          to: "/workspace/$workspace",
          params: { workspace: res.workspace.slug },
        });
      } catch (err) {
        addToast(err instanceof Error ? err.message : `Failed to import ${serverName}`, "error");
      } finally {
        setImportingServer(null);
      }
    },
    [importingServer, addToast, loadHost, navigate],
  );

  const handleOpenServiceInTab = useCallback(
    async (port: number) => {
      if (openingRef.current) return;
      openingRef.current = true;
      try {
        const currentHost = hostData ?? (await fetchGridHost());
        const targetSummary = currentHost.workspaces.find((ws) => !ws.protected);
        let wsId: string;
        let wsSlug: string;
        let wsRev: number;
        if (targetSummary) {
          const reconciled = await fetchGridWorkspace(targetSummary.id);
          if (!reconciled.workspace) {
            throw new Error(`Workspace ${targetSummary.slug} is unavailable`);
          }
          wsId = reconciled.workspace.id;
          wsSlug = reconciled.workspace.slug;
          wsRev = reconciled.workspace.rev;
        } else {
          const existingSlugs = new Set(currentHost.workspaces.map((w) => w.slug));
          let slug = "services";
          for (let idx = 2; existingSlugs.has(slug); idx++) {
            slug = `services-${idx}`;
          }
          const created = await createGridWorkspace({
            expected_rev: currentHost.host.rev,
            slug,
            name: "Services",
          });
          wsId = created.workspace.id;
          wsSlug = created.workspace.slug;
          wsRev = created.workspace.rev;
        }
        const tabRes = await createGridTab(wsId, {
          expected_rev: wsRev,
          title: `port-${port}`,
          surface: {
            kind: "webview",
            title: `port-${port}`,
            webview: { url: `/proxy/${port}/` },
          },
        });
        void loadHost();
        void navigate({
          to: "/workspace/$workspace/$tab",
          params: { workspace: wsSlug, tab: tabRes.tab.id },
        });
      } catch (err) {
        addToast(err instanceof Error ? err.message : "Failed to open service in tab", "error");
      } finally {
        openingRef.current = false;
      }
    },
    [hostData, loadHost, navigate, addToast],
  );

  // GridSidebar handlers
  const handleSidebarSelectWorkspace = useCallback(
    (slugOrId: string) => {
      void navigate({
        to: "/workspace/$workspace",
        params: { workspace: slugOrId },
      });
      if (isMobile) dismissSidebar();
    },
    [navigate, isMobile, dismissSidebar],
  );

  const handleSidebarCreateWorkspace = useCallback(
    async (slug: string, name: string) => {
      if (mutating) return;
      setMutating(true);
      try {
        const current = hostData ?? (await fetchGridHost());
        const normalizedSlug = slugifyWorkspaceName(slug || name);
        const created = await createGridWorkspace({
          expected_rev: current.host.rev,
          slug: normalizedSlug,
          name: name.trim() || normalizedSlug,
        });
        await loadHost();
        void navigate({
          to: "/workspace/$workspace",
          params: { workspace: created.workspace.slug },
        });
        if (isMobile) dismissSidebar();
      } catch (err) {
        addToast(err instanceof Error ? err.message : "Failed to create workspace", "error");
      } finally {
        setMutating(false);
      }
    },
    [mutating, hostData, loadHost, navigate, isMobile, dismissSidebar, addToast],
  );

  const handleSidebarRenameWorkspace = useCallback(
    async (wsId: string, name: string) => {
      try {
        const reconciled = await fetchGridWorkspace(wsId);
        if (!reconciled.workspace) return;
        await updateGridWorkspace(wsId, {
          expected_rev: reconciled.workspace.rev,
          name,
        });
        await loadHost();
      } catch (err) {
        addToast(err instanceof Error ? err.message : "Failed to rename workspace", "error");
      }
    },
    [loadHost, addToast],
  );

  const handleSidebarDeleteWorkspace = useCallback(
    async (wsId: string) => {
      try {
        const current = hostData ?? (await fetchGridHost());
        await deleteGridWorkspace(wsId, { expected_rev: current.host.rev });
        await loadHost();
      } catch (err) {
        addToast(err instanceof Error ? err.message : "Failed to delete workspace", "error");
      }
    },
    [hostData, loadHost, addToast],
  );

  const [statusBarExpanded, setStatusBarExpanded] = useStatusBarExpanded();
  const {
    isDragging: sidebarResizing,
    handleCornerResizeStart,
    sidebarResizeHandle,
  } = useSidebarResize();

  const sidebarElement = (
    <GridSidebar
      hostData={hostData}
      workspaceData={null}
      activeTabId={null}
      hoveredDropTabId={null}
      mutating={mutating}
      onSelectWorkspace={handleSidebarSelectWorkspace}
      onCreateWorkspace={(slug, name) => void handleSidebarCreateWorkspace(slug, name)}
      onRenameWorkspace={(wsId, name) => void handleSidebarRenameWorkspace(wsId, name)}
      onDeleteWorkspace={(wsId) => void handleSidebarDeleteWorkspace(wsId)}
      onSelectTab={noop}
      onCreateTab={noop}
      onReorderTabs={noop}
      onRenameTab={noop}
      onRequestCloseTab={noop}
      onAttachDetached={noop}
      onAdoptUnattached={noop}
      onTerminateDetached={noop}
      closedEntries={[]}
      onReopenClosed={noop}
    />
  );

  return (
    <div className="h-full bg-bg-chrome text-text-primary">
      <Shell
        sidebarChildren={sidebarElement}
        sidebarResizing={sidebarResizing}
        sidebarResizeHandle={sidebarResizeHandle}
        statusBarChildren={
          !isMobile ? (
            <GridStatusBar
              workspace={null}
              onOpenShortcuts={() => openSettings(SETTINGS_PLACES.shortcuts)}
              expanded={statusBarExpanded}
              onToggleExpanded={setStatusBarExpanded}
              sidebarOpen={sidebarOpen}
            />
          ) : null
        }
      >
        <div
          style={{ gridArea: "content" }}
          className={`flex flex-col h-full min-h-0 ${
            !isMobile
              ? "rounded-md rk-card-border bg-bg-primary overflow-hidden"
              : "bg-bg-chrome"
          }`}
        >
          <div className="flex-1 min-h-0 overflow-y-auto pt-6 px-4 sm:px-6 pb-6">
            <SectionHeading label="Host Overview" className="mb-4" />

            {/* 1. WORKSPACES (Grid-native) */}
            <section aria-label="Workspaces" className="mb-6">
              <SectionHeading label="Workspaces" className="mb-2" />
              <div className="text-xs text-text-secondary font-mono mb-2">
                {!hostLoaded
                  ? "loading…"
                  : `${gridWorkspaces.length} workspace${gridWorkspaces.length !== 1 ? "s" : ""}`}
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
                {gridWorkspaces.map((ws) => {
                  const canDrag = gridWorkspaces.length >= 2;
                  const isDragSource = draggingId === ws.id;
                  return (
                    <button
                      key={ws.id}
                      type="button"
                      data-testid={`grid-workspace-card-${ws.slug}`}
                      draggable={canDrag}
                      onDragStart={(e) => {
                        if (!canDrag) {
                          e.preventDefault();
                          return;
                        }
                        dragSourceIdRef.current = ws.id;
                        setDraggingId(ws.id);
                        e.dataTransfer.effectAllowed = "move";
                        e.dataTransfer.setData(GRID_WS_DRAG_MIME, ws.id);
                      }}
                      onDragOver={(e) => {
                        if (!dragSourceIdRef.current) return;
                        e.preventDefault();
                        e.dataTransfer.dropEffect = "move";
                      }}
                      onDrop={(e) => {
                        e.preventDefault();
                        void handleReorderDrop(ws.id);
                      }}
                      onDragEnd={() => {
                        dragSourceIdRef.current = null;
                        setDraggingId(null);
                      }}
                      onClick={() =>
                        void navigate({
                          to: "/workspace/$workspace",
                          params: { workspace: ws.slug },
                        })
                      }
                      className={`relative bg-bg-card border border-border rounded p-4 text-left hover:border-text-secondary transition-colors min-h-[60px] overflow-hidden${
                        isDragSource ? " opacity-50" : ""
                      }`}
                    >
                      <div
                        className={`${
                          ws.ephemeral ? "text-text-secondary" : "text-text-primary"
                        } font-medium text-sm truncate pr-6`}
                      >
                        {ws.protected && (
                          <Tip label="Protected workspace">
                            <span
                              role="img"
                              aria-label={`${ws.name} is protected`}
                              className="inline-flex align-[-2px] mr-1"
                              data-testid={`shield-${ws.slug}`}
                            >
                              <ShieldGlyph />
                            </span>
                          </Tip>
                        )}
                        {ws.name}
                        {ws.ephemeral && (
                          <span className="ml-1.5 border border-border rounded px-1 text-text-secondary text-xs">
                            scratch
                          </span>
                        )}
                      </div>
                      <div className="text-text-secondary text-xs mt-1 font-mono flex items-center gap-1.5">
                        <span
                          aria-hidden="true"
                          data-testid={`grid-workspace-mux-${ws.slug}`}
                          className={`inline-block w-1.5 h-1.5 rounded-full ${
                            ws.mux_running ? "bg-accent-green" : "bg-text-muted/40"
                          }`}
                        />
                        <span>
                          {ws.tab_count} tab{ws.tab_count !== 1 ? "s" : ""}
                        </span>
                      </div>
                      {ws.default_cwd && (
                        <div
                          data-testid={`workspace-path-${ws.slug}`}
                          className="text-text-secondary text-[11px] mt-0.5 font-mono truncate opacity-80"
                        >
                          {abbreviateHomePath(ws.default_cwd)}
                        </div>
                      )}
                    </button>
                  );
                })}

                <button
                  type="button"
                  onClick={() => setShowCreateDialog(true)}
                  className="border border-dashed border-border rounded p-4 text-sm text-text-secondary hover:text-text-primary hover:border-text-secondary transition-colors min-h-[60px] flex items-center justify-center"
                >
                  + New workspace
                </button>
              </div>
            </section>

            {/* 2. PLANS zone */}
            {plans.length > 0 && (
              <section aria-label="Plans" data-testid="host-plans-section" className="mb-6">
                <SectionHeading label="Plans" className="mb-2" />
                <div className="mb-2 font-mono text-xs text-text-secondary">
                  {unboundPlanCount === 0
                    ? `${boundPlanCount} bound plan${boundPlanCount !== 1 ? "s" : ""}`
                    : `${plans.length} plan${plans.length !== 1 ? "s" : ""} (${boundPlanCount} bound, ${unboundPlanCount} unbound)`}
                </div>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {plans.map((plan) => {
                    const isBound = plan.workspaces.length > 0;
                    return (
                      <button
                        key={plan.slug_id}
                        type="button"
                        data-testid={`host-plan-tile-${plan.slug_id}`}
                        onClick={() =>
                          void navigate({ to: "/plan/$id", params: { id: plan.slug_id } })
                        }
                        className="flex min-h-[60px] flex-col justify-between gap-2 rounded border border-border bg-bg-card p-3.5 text-left transition-colors hover:border-accent-green"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <strong className="truncate font-mono text-sm text-text-primary">
                            {isBound ? "◈" : "◇"} {plan.name ?? plan.slug_id}
                          </strong>
                          <div className="flex shrink-0 flex-wrap gap-1">
                            {isBound ? (
                              plan.workspaces.map((ws) => (
                                <span
                                  key={ws}
                                  className="rounded-full border border-accent-green/50 bg-accent-green/10 px-1.5 py-0.5 font-mono text-[10px] text-accent-green"
                                >
                                  {ws}
                                </span>
                              ))
                            ) : (
                              <span
                                data-testid={`host-plan-unbound-${plan.slug_id}`}
                                className="rounded border border-dashed border-border px-1.5 py-0.5 font-mono text-[10px] text-text-secondary"
                              >
                                Unbound
                              </span>
                            )}
                          </div>
                        </div>
                        {plan.error ? (
                          <div className="font-mono text-[11px] text-signal-red">{plan.error}</div>
                        ) : plan.counts ? (
                          <div className="flex flex-wrap gap-1 font-mono text-[10px]">
                            {plan.counts.needs_you > 0 && (
                              <span className="rounded-full border border-signal-yellow/55 bg-signal-yellow/10 px-1.5 py-0.5 text-signal-yellow">
                                Needs You: {plan.counts.needs_you}
                              </span>
                            )}
                            <span className="rounded-full border border-cyan-400/55 bg-cyan-400/10 px-1.5 py-0.5 text-cyan-400">
                              Running: {plan.counts.running}
                            </span>
                            <span className="rounded-full border border-accent-green/55 bg-accent-green/10 px-1.5 py-0.5 text-accent-green">
                              In Review: {plan.counts.in_review}
                            </span>
                            <span className="rounded-full border border-marker-ink/55 bg-marker-ink/10 px-1.5 py-0.5 text-marker-ink">
                              Waiting Cap: {plan.counts.waiting_capacity}
                            </span>
                            <span className="rounded-full border border-border bg-bg-inset px-1.5 py-0.5 text-text-secondary">
                              Blocked: {plan.counts.blocked}
                            </span>
                            <span className="rounded-full border border-indigo-400/55 bg-indigo-400/10 px-1.5 py-0.5 text-indigo-400">
                              Done: {plan.counts.done}
                            </span>
                            {plan.hitl_quiescent && (
                              <span className="rounded-full border border-signal-yellow/60 px-1.5 py-0.5 text-signal-yellow">
                                HITL Quiescent
                              </span>
                            )}
                            {plan.plan_complete && (
                              <span className="rounded-full border border-accent-green/60 px-1.5 py-0.5 text-accent-green">
                                Plan Complete
                              </span>
                            )}
                          </div>
                        ) : (
                          <div className="font-mono text-[11px] text-text-secondary">
                            No Linear API key configured
                          </div>
                        )}
                      </button>
                    );
                  })}
                </div>
              </section>
            )}

            {/* 3. REPOS (HOP) zone */}
            {hopData.status === "unconfigured" && (
              <section aria-label="Repos (hop)" data-testid="host-hop-section" className="mb-6 max-w-xl">
                <SectionHeading label="Repos (hop)" className="mb-2" />
                <div className="rounded border border-dashed border-accent-green/60 bg-accent-green/10 p-4">
                  <div className="text-sm font-medium text-text-primary">
                    Scan repos with hop
                  </div>
                  <p className="mt-1 text-xs text-text-secondary">
                    <code>~/.config/hop/hop.yaml</code> isn&apos;t set up yet. Scan your code
                    folder once to launch any repo as a workspace in 1 click.
                  </p>
                  <div className="mt-3 flex flex-wrap items-center gap-2">
                    <input
                      type="text"
                      value={hopScanDir}
                      onChange={(e) => setHopScanDir(e.target.value)}
                      aria-label="Hop scan directory"
                      className="min-w-[180px] flex-1 rounded border border-border bg-bg-primary px-2.5 py-1.5 font-mono text-xs text-text-primary outline-none focus:border-accent-green"
                    />
                    <button
                      type="button"
                      disabled={hopScanning}
                      onClick={() => handleHopScan(false)}
                      className={controlClass({ variant: "wide" })}
                    >
                      {hopScanning ? "Scanning…" : "Scan with hop"}
                    </button>
                  </div>
                </div>
              </section>
            )}

            {hopData.status === "ready" && (
              <section aria-label="Repos (hop)" data-testid="host-hop-section" className="mb-6">
                <SectionHeading label="Repos (hop)" className="mb-2" />
                <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-xs font-mono text-text-secondary">
                    <span>
                      {hopData.repos.length} repo{hopData.repos.length !== 1 ? "s" : ""}
                    </span>
                    <button
                      type="button"
                      data-testid="host-hop-scan-toggle"
                      onClick={() => setHopScanOpen((v) => !v)}
                      className={`rounded border px-2 py-0.5 text-[11px] transition-colors ${
                        hopScanOpen
                          ? "border-accent-green bg-accent-green/15 text-accent-green"
                          : "border-border bg-bg-card text-text-secondary hover:border-accent-green hover:text-text-primary"
                      }`}
                    >
                      ↻ Scan
                    </button>
                  </div>
                  {hopData.repos.length > 6 && (
                    <input
                      type="text"
                      value={hopFilter}
                      onChange={(e) => setHopFilter(e.target.value)}
                      aria-label="Filter hop repos"
                      placeholder="Filter repos…"
                      className="rounded border border-border bg-bg-card px-2 py-1 font-mono text-xs text-text-primary outline-none focus:border-accent-green"
                    />
                  )}
                </div>
                {hopScanOpen && (
                  <div
                    data-testid="host-hop-scan-bar"
                    className="mb-3 flex flex-col gap-2 rounded border border-border bg-bg-card p-3 font-mono text-xs"
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <input
                        type="text"
                        value={hopScanDir}
                        onChange={(e) => setHopScanDir(e.target.value)}
                        aria-label="Hop scan directory"
                        className="min-w-[180px] flex-1 rounded border border-border bg-bg-primary px-2.5 py-1 text-xs text-text-primary outline-none focus:border-accent-green"
                      />
                      <button
                        type="button"
                        disabled={hopScanning}
                        onClick={() => handleHopScan(true)}
                        className="rounded border border-border bg-bg-inset px-2 py-1 text-[11px] text-text-primary hover:border-accent-green disabled:opacity-60"
                      >
                        Preview (-p)
                      </button>
                      <button
                        type="button"
                        disabled={hopScanning}
                        onClick={() => handleHopScan(false)}
                        className={controlClass({ variant: "wide" })}
                      >
                        {hopScanning ? "Scanning…" : "Scan & Register"}
                      </button>
                    </div>
                    {hopScanPreview !== null && (
                      <div className="flex flex-col gap-1.5 rounded border border-border bg-bg-inset p-2">
                        <pre className="max-h-24 overflow-y-auto whitespace-pre-wrap text-[10px] text-text-secondary">
                          {hopScanPreview}
                        </pre>
                        <div className="flex justify-end gap-2">
                          <button
                            type="button"
                            onClick={() => setHopScanPreview(null)}
                            className="rounded border border-border px-2 py-0.5 text-[10px] text-text-secondary hover:text-text-primary"
                          >
                            Discard
                          </button>
                          <button
                            type="button"
                            disabled={hopScanning}
                            onClick={() => handleHopScan(false)}
                            className="rounded border border-accent-green bg-accent-green/20 px-2 py-0.5 text-[10px] font-semibold text-accent-green hover:bg-accent-green/30"
                          >
                            Apply now
                          </button>
                        </div>
                      </div>
                    )}
                  </div>
                )}
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {filteredHopRepos.map((repo) => {
                    const openList = getOpenWorkspacesForRepo(repo, hopOpenMap);
                    return (
                      <div
                        key={`${repo.group}:${repo.name}:${repo.path}`}
                        className="flex flex-col justify-between gap-2 rounded border border-border bg-bg-card p-3"
                      >
                        <div className="min-w-0">
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate font-mono text-sm font-medium text-text-primary">
                              {repo.name}
                            </span>
                            <span className="shrink-0 rounded border border-border bg-bg-inset px-1.5 py-0.5 font-mono text-[10px] text-text-secondary">
                              {repo.group}
                            </span>
                          </div>
                          <div className="mt-1 truncate font-mono text-[11px] text-text-secondary">
                            {abbreviateHomePath(repo.path)}
                          </div>
                        </div>
                        <div className="flex items-center justify-between gap-2">
                          {openList.length > 0 ? (
                            <span className="rounded border border-accent-green/40 bg-accent-green/10 px-1.5 py-0.5 font-mono text-[10px] text-accent-green">
                              {openList.length} open
                            </span>
                          ) : !repo.cloned ? (
                            <span className="rounded border border-amber-500/40 bg-amber-500/10 px-1.5 py-0.5 font-mono text-[10px] text-amber-400">
                              not cloned
                            </span>
                          ) : (
                            <span />
                          )}
                          <button
                            type="button"
                            onClick={() => handleHopLaunch(repo)}
                            className="rounded border border-border bg-bg-inset px-2 py-1 font-mono text-xs text-text-secondary hover:border-accent-green hover:text-text-primary"
                          >
                            {repo.cloned ? "+ New" : "Clone & new"}
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </section>
            )}

            {/* 4. IMPORT FROM TMUX (conditional — zero footprint when no live non-infra tmux servers exist) */}
            {tmuxServers.length > 0 && (
              <section
                aria-label="Import from tmux"
                data-testid="host-import-tmux-section"
                className="mb-6 max-w-xl"
              >
                <SectionHeading label="Import from tmux" className="mb-2" />
                <p className="mb-2 font-mono text-xs text-text-secondary">
                  One-way read-only snapshot into a Grid workspace — source tmux servers are never modified.
                </p>
                <div className="flex flex-col gap-1.5">
                  {tmuxServers.map((srv) => {
                    const tabCount = srv.windowCount ?? 0;
                    const busy = importingServer === srv.name;
                    return (
                      <div
                        key={srv.name}
                        data-testid={`import-tmux-row-${srv.name}`}
                        className="flex items-center justify-between gap-3 rounded border border-border bg-bg-card px-3 py-2"
                      >
                        <div className="min-w-0 font-mono">
                          <div className="truncate text-sm text-text-primary">{srv.name}</div>
                          <div className="text-[11px] text-text-secondary">
                            {srv.sessionCount} group{srv.sessionCount !== 1 ? "s" : ""} · {tabCount} tab{tabCount !== 1 ? "s" : ""}
                          </div>
                        </div>
                        <button
                          type="button"
                          disabled={importingServer !== null}
                          data-testid={`import-tmux-btn-${srv.name}`}
                          onClick={() => void handleImportTmux(srv.name)}
                          className="shrink-0 rounded border border-border bg-bg-inset px-2.5 py-1 font-mono text-xs text-text-secondary hover:border-accent-green hover:text-text-primary transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                        >
                          {busy ? "Importing…" : "Import"}
                        </button>
                      </div>
                    );
                  })}
                </div>
              </section>
            )}

            {/* 5. HOST HEALTH zone */}
            <section aria-label="Host health" className="mb-6 max-w-md">
              <SectionHeading label="Host Health" className="mb-2" />
              <SystemCard hostData={hostData} />
              {hostMetrics && (
                <div className="text-xs text-text-secondary font-mono truncate mb-2">
                  {instanceName ?? shortHostLabel(hostMetrics.hostname)}
                </div>
              )}
              {hostMetrics ? (
                <HostMetrics metrics={hostMetrics} />
              ) : (
                <div className="text-xs text-text-secondary">
                  No metrics — waiting for the host&apos;s first report
                </div>
              )}
            </section>

            {/* 6. SERVICES zone */}
            <section aria-label="Services" className="mb-6 max-w-md">
              <SectionHeading label="Services" className="mb-2" />
              {orderedServices.length === 0 ? (
                <div className="text-xs text-text-secondary">
                  No services — listening TCP ports appear here automatically
                </div>
              ) : (
                <div className="flex flex-col gap-1.5">
                  {orderedServices.map((svc) => (
                    <div
                      key={svc.port}
                      className="flex items-center justify-between gap-3 bg-bg-card border border-border rounded px-3 py-2"
                    >
                      <div className="min-w-0">
                        <span
                          className={`font-mono text-sm ${
                            isWellKnownPort(svc.port)
                              ? "text-text-secondary"
                              : "text-text-primary"
                          }`}
                        >
                          :{svc.port}
                        </span>
                        {svc.process && (
                          <span className="text-text-secondary text-xs ml-2 truncate">
                            {svc.process}
                          </span>
                        )}
                      </div>
                      <button
                        type="button"
                        onClick={() => void handleOpenServiceInTab(svc.port)}
                        className="shrink-0 text-xs px-2 py-1 border border-border rounded text-text-secondary hover:text-text-primary hover:border-text-secondary transition-colors"
                      >
                        Open in tab
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </section>

            {daemonVersion && (
              <div className="mt-2 text-xs text-text-secondary font-mono">
                HexoKit {displayVersion(daemonVersion)}
              </div>
            )}
          </div>
        </div>
      </Shell>

      {showCreateDialog && (
        <CreateWorkspaceDialog
          existingNames={workspaceSlugs}
          quickPicks={quickPicks}
          onSubmit={handleCreate}
          onClose={() => setShowCreateDialog(false)}
        />
      )}
    </div>
  );
}
