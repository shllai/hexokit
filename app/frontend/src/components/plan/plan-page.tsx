import { Fragment, useCallback, useEffect, useMemo, useState, type CSSProperties } from "react";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import {
  DAEMON_SERVER,
  getPlan,
  safeHttpUrl,
  updatePlanExecutionHost,
  updatePlanPolicy,
  type PlanBucket,
  type PlanDetail,
  type PlanExecutionHostOption,
  type PlanIssue,
  type PlanMergeMode,
} from "@/api/client";
import { controlClass } from "@/components/control";
import { LogoSpinner } from "@/components/logo-spinner";
import { OperatorStateGlyph } from "@/components/operator-state-glyph";
import { Shell } from "@/components/shell/shell";
import { Sidebar } from "@/components/sidebar";
import { HeadsetIcon } from "@/components/sidebar/icons";
import { StatusBar } from "@/components/status-bar";
import { useToast } from "@/components/toast";
import { useChromeDispatch, useChromeState } from "@/contexts/chrome-context";
import { useRegisterPaletteActions } from "@/contexts/palette-actions-context";
import { usePlanQueue } from "@/contexts/plan-context";
import { useServerDialogs } from "@/contexts/server-dialogs-context";
import { useSessionContext } from "@/contexts/session-context";
import { useRegisterTopBarSlot, useSignalTopBarNotFound } from "@/contexts/top-bar-slot-context";
import { useCreateGroup } from "@/hooks/use-create-group";
import { useCreateTab } from "@/hooks/use-create-tab";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { usePlanDetail } from "@/hooks/use-plan";
import { useLinearAuthStatus } from "@/hooks/use-linear-auth";
import { useSidebarResize } from "@/hooks/use-sidebar-resize";
import { useStatusBarExpanded } from "@/hooks/use-status-bar-expanded";
import { setComposeText } from "@/lib/compose-draft-store";
import { buildPlanPageActions } from "@/lib/palette/plan";
import { isValidPlanId } from "@/lib/plan-address";
import {
  buildDiscussPrompt,
  extractIssueArtifacts,
  type PlanArtifact,
} from "@/lib/plan-artifacts";
import {
  resolveHostOperatorTarget,
  setOperatorChatContext,
} from "@/lib/quake-terminal";
import { entryKey } from "@/store/window-store";
import { ArtifactPreviewModal } from "./artifact-preview-modal";
import { DagCanvas } from "./dag-canvas";
import { computeDagLayout, filterVisiblePlanIssues } from "./dag-layout";
import { IssueInspector } from "./issue-inspector";
import { MobilePlanView } from "./mobile-plan-view";
import {
  BUCKET_META,
  computeBucketCounts,
  FRONTIER_FILTER_GROUPS,
  normalizeBucket,
} from "./plan-buckets";
import { PlanMapDrawer } from "./plan-map-drawer";
import { PlanOperatorPane } from "./plan-operator-pane";
import {
  PLAN_INSPECTOR_MIN_WIDTH,
  usePlanInspectorResize,
} from "./use-plan-inspector-resize";

const ALL_MERGE_MODES: readonly PlanMergeMode[] = [
  "merge-auto",
  "stacked-prs",
  "cherry-pick-ladder",
  "integration-branch",
  "plain",
];

function isPlanMergeMode(value: string): value is PlanMergeMode {
  return (ALL_MERGE_MODES as readonly string[]).includes(value);
}

const STANDARD_MERGE_MODES: readonly PlanMergeMode[] = [
  "merge-auto",
  "stacked-prs",
  "cherry-pick-ladder",
];
const MAX_WORKERS = 4;

const AUTHORITY_CLASS: Record<string, string> = {
  explore: "border-signal-yellow/55 text-signal-yellow bg-bg-inset",
  build: "border-signal-blue/55 text-signal-blue bg-bg-inset",
  deliver: "border-accent-green/55 text-accent-green bg-bg-inset",
};

function PlanNotFound() {
  useSignalTopBarNotFound();
  return (
    <div className="flex h-full flex-col items-center justify-center gap-4 bg-bg-primary">
      <h1 className="text-xl text-text-primary">Page not found</h1>
      <Link to="/" className="text-accent hover:underline">
        Go to workspace list
      </Link>
    </div>
  );
}

export function PlanPage() {
  const params = useParams({ strict: false }) as { id?: string };
  if (!isValidPlanId(params.id)) {
    return <PlanNotFound />;
  }
  return <PlanPageContent key={params.id} planId={params.id} />;
}

function PlanPageContent({ planId }: { planId: string }) {
  const navigate = useNavigate();
  const isMobile = useIsMobile();
  const { addToast } = useToast();
  const { sidebarOpen } = useChromeState();
  const { setSidebarOpen, dismissSidebar } = useChromeDispatch();
  const { servers, sessionsByServer, isConnectedByServer } = useSessionContext();
  const { requestKillServer } = useServerDialogs();
  const { createGroup } = useCreateGroup();
  const createTab = useCreateTab();

  // Reuse PlanProvider's shared detail when mounted inside AppLayout; fall back
  // to an isolated usePlanDetail when rendered standalone in unit tests.
  const planQueue = usePlanQueue();
  const standalonePlan = usePlanDetail(planQueue ? null : planId);
  const standaloneLinearAuth = useLinearAuthStatus(planQueue === null);
  const detail: PlanDetail | null = planQueue ? planQueue.detail : standalonePlan.detail;
  const showOrgBadge = planQueue?.multiOrg ?? standaloneLinearAuth.accounts.length > 1;
  const projectOrgSlug = detail?.project.org_slug || planQueue?.row?.org_slug || "";
  const projectOrgName = detail?.project.org_name || planQueue?.row?.org_name || "";
  const loading = planQueue ? (planQueue.detailLoading ?? false) : standalonePlan.loading;
  const error = planQueue ? planQueue.detailError : standalonePlan.error;
  const refresh = planQueue?.refreshDetail ?? standalonePlan.refresh;
  const setDetail = planQueue?.setDetail ?? standalonePlan.setDetail;
  const openQueue = useCallback(
    (focusKey?: string) => {
      planQueue?.openQueue(focusKey);
    },
    [planQueue],
  );

  const [selectedKey, setSelectedKey] = useState<string | null>(null);
  const [filterBucket, setFilterBucket] = useState<PlanBucket | "ALL">("ALL");
  const [showCanceled, setShowCanceled] = useState(false);
  const [showEmptyBuckets, setShowEmptyBuckets] = useState(false);
  const [mapOpen, setMapOpen] = useState(false);
  const [fitSignal, setFitSignal] = useState(0);
  const [savingPolicy, setSavingPolicy] = useState(false);
  const [optimisticMergeMode, setOptimisticMergeMode] = useState<string | null>(null);
  const [policyError, setPolicyError] = useState<string | null>(null);
  const [savingExecutionHost, setSavingExecutionHost] = useState(false);
  const [optimisticExecutionHost, setOptimisticExecutionHost] = useState<string | null>(null);
  const [executionHostError, setExecutionHostError] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [previewArtifact, setPreviewArtifact] = useState<PlanArtifact | null>(null);
  const [desktopTab, setDesktopTab] = useState<"dag" | "operator">("dag");
  const [mobileTab, setMobileTab] = useState<"frontier" | "graph" | "operator">("frontier");
  const [operatorFocusSignal, setOperatorFocusSignal] = useState(0);
  const [pendingOperatorDraft, setPendingOperatorDraft] = useState<string | null>(null);
  const inspectorResize = usePlanInspectorResize();

  const { target: hostOperatorTarget } = useMemo(
    () => resolveHostOperatorTarget(sessionsByServer),
    [sessionsByServer],
  );

  // Stamp active plan context into the Host Operator chat-context store so both
  // the embedded Operator tab and ⌘J Quake Drawer attach `Plan: <name>`.
  const planSlug = detail?.project.slug_id ?? planId;
  const planName = detail?.project.name ?? planId;
  const planPrimaryWorkspace = detail?.workspaces[0] ?? null;
  useEffect(() => {
    setOperatorChatContext({
      kind: "plan",
      slugId: planSlug,
      name: planName,
      workspace: planPrimaryWorkspace,
    });
  }, [planSlug, planName, planPrimaryWorkspace]);
  useEffect(() => {
    return () => setOperatorChatContext(null);
  }, []);

  const visibleIssues = useMemo(
    () => filterVisiblePlanIssues(detail?.issues ?? [], showCanceled),
    [detail?.issues, showCanceled],
  );

  const visibleIssueKeys = useMemo(
    () => new Set(visibleIssues.map((i) => i.identifier)),
    [visibleIssues],
  );

  const layout = useMemo(
    () => computeDagLayout(detail?.issues ?? [], detail?.project.policy, { showCanceled }),
    [detail?.issues, detail?.project.policy, showCanceled],
  );

  const counts = useMemo(
    () => computeBucketCounts(detail?.issues ?? []),
    [detail?.issues],
  );

  const canceledCount = counts.CANCELED;
  const hiddenCanceledCount = showCanceled
    ? 0
    : Math.max(0, (detail?.issues.length ?? 0) - visibleIssues.length);

  // Keep selectedKey valid against visible issues and default to first clear_queue/human_queue item.
  const selectedIssue = useMemo(() => {
    if (!detail || visibleIssues.length === 0) return null;
    if (selectedKey) {
      const match = visibleIssues.find((i) => i.identifier === selectedKey);
      if (match) return match;
    }
    const firstHumanKey = detail.clear_queue[0]?.key ?? detail.human_queue?.[0];
    if (firstHumanKey) {
      const match = visibleIssues.find((i) => i.identifier === firstHumanKey);
      if (match) return match;
    }
    return visibleIssues[0];
  }, [detail, selectedKey, visibleIssues]);

  const handleSelectIssue = useCallback(
    (key: string) => {
      if (
        !showCanceled &&
        detail?.issues.some((i) => i.identifier === key) &&
        !visibleIssueKeys.has(key)
      ) {
        setShowCanceled(true);
      }
      setSelectedKey(key);
    },
    [detail?.issues, showCanceled, visibleIssueKeys],
  );

  const handleToggleShowCanceled = useCallback(() => {
    if (showCanceled) {
      const nextVisible = filterVisiblePlanIssues(detail?.issues ?? [], false);
      const nextVisibleKeys = new Set(nextVisible.map((i) => i.identifier));
      if (selectedKey && !nextVisibleKeys.has(selectedKey)) {
        setSelectedKey(null);
      }
      if (filterBucket === "CANCELED") {
        setFilterBucket("ALL");
      }
      setShowCanceled(false);
    } else {
      setShowCanceled(true);
    }
  }, [detail?.issues, filterBucket, selectedKey, showCanceled]);

  const handleRefresh = useCallback(() => {
    if (refreshing) return;
    setRefreshing(true);
    void refresh().finally(() => setRefreshing(false));
  }, [refresh, refreshing]);

  const refetchQuietly = useCallback(() => {
    void getPlan(planId).then(
      (fresh) => setDetail(fresh),
      () => {},
    );
  }, [planId, setDetail]);

  const currentMergeMode =
    optimisticMergeMode ?? detail?.project.policy?.merge_mode ?? "cherry-pick-ladder";

  const mergeModeOptions = useMemo(() => {
    const opts: string[] = [...STANDARD_MERGE_MODES];
    if (currentMergeMode && !opts.includes(currentMergeMode)) {
      opts.push(currentMergeMode);
    }
    return opts;
  }, [currentMergeMode]);

  const handleChangeMergeMode = useCallback(
    (nextMode: string) => {
      if (!detail || savingPolicy || nextMode === currentMergeMode || !isPlanMergeMode(nextMode)) {
        return;
      }
      setSavingPolicy(true);
      setPolicyError(null);
      setOptimisticMergeMode(nextMode);

      void updatePlanPolicy(planId, { merge_mode: nextMode })
        .then((res) => {
          setDetail({
            ...detail,
            project: {
              ...detail.project,
              policy: res.policy,
            },
          });
          setOptimisticMergeMode(null);
          addToast(`Updated merge_mode → ${res.policy.merge_mode}`);
          refetchQuietly();
        })
        .catch((err: unknown) => {
          const msg = err instanceof Error ? err.message : String(err);
          setOptimisticMergeMode(null);
          setPolicyError(msg);
          addToast(`Policy update failed: ${msg}`);
        })
        .finally(() => {
          setSavingPolicy(false);
        });
    },
    [addToast, currentMergeMode, detail, planId, refetchQuietly, savingPolicy, setDetail],
  );

  const executionHostOptions = useMemo<PlanExecutionHostOption[]>(() => {
    const eh = detail?.execution_host;
    if (eh && eh.hosts.length > 0) {
      return eh.hosts;
    }
    const owner = detail?.project.policy?.owner_host?.trim();
    const localName = eh?.local_host || "local";
    const opts: PlanExecutionHostOption[] = [
      { name: localName, is_local: true, configured: true },
    ];
    if (owner && owner.toLowerCase() !== localName.toLowerCase()) {
      opts.push({ name: owner, is_local: false, configured: false });
    }
    return opts;
  }, [detail?.execution_host, detail?.project.policy?.owner_host]);

  const activeWorkers = useMemo<string[]>(() => {
    if (detail?.execution_host) {
      return detail.execution_host.active_workers;
    }
    return (detail?.issues ?? [])
      .filter((i) => normalizeBucket(i) === "AI_RUNNING")
      .map((i) => i.identifier)
      .sort();
  }, [detail?.execution_host, detail?.issues]);

  const currentExecutionHost =
    optimisticExecutionHost ??
    detail?.execution_host?.current ??
    detail?.project.policy?.owner_host?.trim() ??
    executionHostOptions[0]?.name ??
    "local";

  const handleChangeExecutionHost = useCallback(
    (nextHost: string) => {
      if (
        !detail ||
        savingExecutionHost ||
        activeWorkers.length > 0 ||
        !nextHost ||
        nextHost === currentExecutionHost
      ) {
        return;
      }
      setSavingExecutionHost(true);
      setExecutionHostError(null);
      setOptimisticExecutionHost(nextHost);

      void updatePlanExecutionHost(planId, { host: nextHost })
        .then((res) => {
          setDetail({
            ...detail,
            project: {
              ...detail.project,
              policy: res.policy,
            },
            execution_host: res.execution_host,
          });
          setOptimisticExecutionHost(null);
          addToast(
            res.workspace
              ? `Execution host → ${res.execution_host.current} (workspace ${res.workspace})`
              : `Execution host → ${res.execution_host.current}`,
          );
          refetchQuietly();
        })
        .catch((err: unknown) => {
          const msg = err instanceof Error ? err.message : String(err);
          setOptimisticExecutionHost(null);
          setExecutionHostError(msg);
          addToast(`Execution host switch failed: ${msg}`);
          refetchQuietly();
        })
        .finally(() => {
          setSavingExecutionHost(false);
        });
    },
    [
      activeWorkers.length,
      addToast,
      currentExecutionHost,
      detail,
      planId,
      refetchQuietly,
      savingExecutionHost,
      setDetail,
    ],
  );

  // Sync TopBar slot
  const hostConnected =
    servers.length > 0 && servers.every((s) => isConnectedByServer.get(s.name));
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
      server: detail?.workspaces[0] ?? "",
      planName: detail?.project.name ?? planId,
      onRefreshPlan: handleRefresh,
      onNavigate: () => {},
      onToggleSidebar,
    }),
    [detail?.project.name, detail?.workspaces, handleRefresh, hostConnected, onToggleSidebar, planId, sidebarOpen],
  );
  useRegisterTopBarSlot(topBarSlot);

  const selectedCard = useMemo(
    () =>
      detail && selectedIssue
        ? detail.clear_queue.find((c) => c.key === selectedIssue.identifier)
        : undefined,
    [detail, selectedIssue],
  );
  const selectedArtifacts = useMemo(
    () => extractIssueArtifacts(detail, selectedIssue, selectedCard),
    [detail, selectedIssue, selectedCard],
  );
  const handleDiscussIssue = useCallback(
    (_issue: PlanIssue, prompt: string) => {
      if (hostOperatorTarget) {
        setComposeText(entryKey(DAEMON_SERVER, hostOperatorTarget.window.windowId), prompt);
        setPendingOperatorDraft(null);
      } else {
        setPendingOperatorDraft(prompt);
      }
      setDesktopTab("operator");
      setMobileTab("operator");
      setOperatorFocusSignal((n) => n + 1);
    },
    [hostOperatorTarget],
  );
  const handleDiscussSelected = useCallback(() => {
    if (!detail || !selectedIssue) return;
    handleDiscussIssue(selectedIssue, buildDiscussPrompt(detail, selectedIssue));
  }, [detail, selectedIssue, handleDiscussIssue]);
  const clearPendingOperatorDraft = useCallback(() => setPendingOperatorDraft(null), []);

  // Register /plan/$id-specific Cmd+K palette actions (Constitution V)
  const queueOpen = planQueue?.isOpen ?? false;
  const paletteActions = useMemo(
    () =>
      buildPlanPageActions({
        onSwitchToDag: () => {
          setDesktopTab("dag");
          setMobileTab("frontier");
        },
        onSwitchToOperator: () => {
          setDesktopTab("operator");
          setMobileTab("operator");
          setOperatorFocusSignal((n) => n + 1);
        },
        onToggleMap: () => setMapOpen((v) => !v),
        onFitDag: () => setFitSignal((n) => n + 1),
        onResetInspectorWidth:
          !isMobile && desktopTab === "dag" ? inspectorResize.resetWidth : undefined,
        onToggleCanceled:
          detail && canceledCount > 0 ? handleToggleShowCanceled : undefined,
        onSetMergeMode: (mode) => handleChangeMergeMode(mode),
        onDiscuss: detail && selectedIssue && !queueOpen ? handleDiscussSelected : undefined,
        onPreviewArtifact:
          selectedArtifacts.length > 0 && !queueOpen
            ? () => setPreviewArtifact(selectedArtifacts[0])
            : undefined,
      }),
    [
      canceledCount,
      desktopTab,
      detail,
      handleChangeMergeMode,
      handleDiscussSelected,
      handleToggleShowCanceled,
      inspectorResize.resetWidth,
      isMobile,
      queueOpen,
      selectedArtifacts,
      selectedIssue,
    ],
  );
  useRegisterPaletteActions(paletteActions);

  // Clear stale policy error, preview modal, and tab selection on plan switch
  useEffect(() => {
    setPolicyError(null);
    setOptimisticMergeMode(null);
    setExecutionHostError(null);
    setOptimisticExecutionHost(null);
    setPreviewArtifact(null);
    setDesktopTab("dag");
    setMobileTab("frontier");
    setPendingOperatorDraft(null);
  }, [planId]);
  useEffect(() => {
    setPreviewArtifact(null);
  }, [selectedIssue?.identifier]);

  const emptyBucketCount = useMemo(
    () =>
      FRONTIER_FILTER_GROUPS.reduce(
        (acc, group) =>
          acc + group.buckets.filter((bk) => counts[bk] === 0 && filterBucket !== bk).length,
        0,
      ),
    [counts, filterBucket],
  );

  const visibleFilterGroups = useMemo(
    () =>
      FRONTIER_FILTER_GROUPS.map((group) => ({
        ...group,
        buckets: group.buckets.filter(
          (bk) => showEmptyBuckets || counts[bk] > 0 || filterBucket === bk,
        ),
      })).filter((group) => group.buckets.length > 0),
    [counts, filterBucket, showEmptyBuckets],
  );

  const openReviewPRs = useMemo(
    () =>
      (detail?.issues ?? []).filter(
        (i) => normalizeBucket(i) === "IN_REVIEW" && i.kind === "build",
      ).length,
    [detail?.issues],
  );

  // Sidebar integration (matches HostOverviewPage & BoardPage)
  const handleSelectWindow = useCallback(
    (srv: string, _sess: string, windowId: string) => {
      void navigate({
        to: "/$server/$window",
        params: { server: srv, window: windowId },
      });
      if (isMobile) dismissSidebar();
    },
    [navigate, isMobile, dismissSidebar],
  );
  const handleCreateWindow = useCallback(
    (srv: string, sess: string) => {
      createTab(srv, sess, undefined);
    },
    [createTab],
  );
  const handleCreateSession = useCallback(
    (srv: string) => {
      const existing = (sessionsByServer.get(srv) ?? []).map((s) => s.name);
      let idx = 1;
      while (existing.includes(`group-${idx}`)) idx++;
      createGroup(srv, `group-${idx}`, undefined);
    },
    [sessionsByServer, createGroup],
  );

  const [statusBarExpanded, setStatusBarExpanded] = useStatusBarExpanded();
  const { isDragging: sidebarResizing, handleCornerResizeStart, sidebarResizeHandle } =
    useSidebarResize();

  const sidebarElement = (
    <Sidebar
      showSectionRail={!statusBarExpanded}
      statusBarExpanded={statusBarExpanded}
      onToggleStatusBar={() => setStatusBarExpanded(!statusBarExpanded)}
      currentServer={null}
      currentSession={null}
      currentWindowId={null}
      isConnected={hostConnected}
      onSelectWindow={handleSelectWindow}
      onCreateWindow={handleCreateWindow}
      onCreateSession={handleCreateSession}
      onKillServer={requestKillServer}
      onSidebarResizeStart={isMobile ? undefined : handleCornerResizeStart}
    />
  );

  const authority = detail?.project.policy?.authority ?? "build";
  const baseBranch = detail?.project.policy?.base_branch?.trim() ?? "";
  const reviewCap = detail?.project.policy?.review_cap ?? 3;
  const capFull = reviewCap > 0 && openReviewPRs >= reviewCap;
  const linearHref = detail ? safeHttpUrl(detail.project.url) : null;
  const needsYouCount = detail?.clear_queue.length ?? 0;

  return (
    <div className="h-full bg-bg-chrome text-text-primary">
      <Shell
        sidebarChildren={sidebarElement}
        sidebarResizing={sidebarResizing}
        sidebarResizeHandle={sidebarResizeHandle}
        statusBarChildren={
          statusBarExpanded ? (
            <StatusBar
              window={null}
              server={null}
              isConnected={hostConnected}
              showSidebarRail={sidebarOpen}
              onCollapseStatusBar={() => setStatusBarExpanded(false)}
            />
          ) : null
        }
      >
        <main
          style={{ gridArea: "content" }}
          className={`flex h-full min-h-0 flex-col ${
            !isMobile
              ? "overflow-hidden rounded-md rk-card-border bg-bg-primary"
              : "overflow-hidden bg-bg-primary"
          }${sidebarResizing ? " pointer-events-none select-none" : ""}`}
        >
          {loading && !detail ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-xs text-text-secondary">
              <LogoSpinner size={36} />
              <span>Loading plan {planId}…</span>
            </div>
          ) : !detail ? (
            <div
              role="alert"
              className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center text-xs"
            >
              <p className="font-mono text-sm font-semibold text-signal-red">
                {planQueue && !planQueue.plansConfigured
                  ? "No Linear API key is configured"
                  : `Could not load plan ${planId}`}
              </p>
              {error && <p className="max-w-md text-text-secondary">{error}</p>}
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={handleRefresh}
                  className={`${controlClass({ variant: "wide" })} px-3`}
                >
                  Retry
                </button>
                <Link
                  to="/"
                  className={`${controlClass({ variant: "wide" })} px-3 text-accent`}
                >
                  ← Back to Host
                </Link>
              </div>
            </div>
          ) : isMobile ? (
            <>
              {policyError && (
                <div
                  role="alert"
                  className="border-b border-signal-red/50 bg-signal-red/10 px-3 py-1.5 font-mono text-[11px] text-signal-red"
                >
                  Policy error: {policyError}
                </div>
              )}
              {executionHostError && (
                <div
                  role="alert"
                  data-testid="plan-execution-host-error"
                  className="border-b border-signal-red/50 bg-signal-red/10 px-3 py-1.5 font-mono text-[11px] text-signal-red"
                >
                  Could not switch execution host: {executionHostError}
                </div>
              )}
              <MobilePlanView
                detail={detail}
                visibleIssues={visibleIssues}
                canceledCount={canceledCount}
                showCanceled={showCanceled}
                onToggleShowCanceled={handleToggleShowCanceled}
                layout={layout}
                selectedIssue={selectedIssue}
                mergeModeOptions={mergeModeOptions}
                currentMergeMode={currentMergeMode}
                savingPolicy={savingPolicy}
                onChangeMergeMode={handleChangeMergeMode}
                executionHostOptions={executionHostOptions}
                currentExecutionHost={currentExecutionHost}
                activeWorkers={activeWorkers}
                savingExecutionHost={savingExecutionHost}
                onChangeExecutionHost={handleChangeExecutionHost}
                onSelectIssue={handleSelectIssue}
                onOpenClearQueue={openQueue}
                onMutated={refetchQuietly}
                onDiscussWithOperator={handleDiscussIssue}
                onPreviewArtifact={setPreviewArtifact}
                tab={mobileTab}
                onTabChange={setMobileTab}
                operatorFocusSignal={operatorFocusSignal}
                pendingOperatorDraft={pendingOperatorDraft}
                onClearPendingOperatorDraft={clearPendingOperatorDraft}
                showOrgBadge={showOrgBadge}
                orgSlug={projectOrgSlug}
                orgName={projectOrgName}
              />
            </>
          ) : (
            <>
              {/* Plan Header Strip */}
              <header
                data-testid="plan-header"
                className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-bg-chrome px-3 py-1.5 font-mono text-xs"
              >
                <div className="flex flex-wrap items-center gap-2">
                  <div
                    role="tablist"
                    aria-label="Plan view tabs"
                    data-testid="plan-view-tabs"
                    className="inline-flex rounded border border-border bg-bg-inset p-0.5"
                  >
                    <button
                      type="button"
                      role="tab"
                      data-testid="plan-tab-dag"
                      aria-selected={desktopTab === "dag"}
                      onClick={() => setDesktopTab("dag")}
                      className={`min-h-[22px] rounded px-2 font-mono text-[11px] font-semibold transition-colors ${
                        desktopTab === "dag"
                          ? "bg-bg-well text-accent-green"
                          : "text-text-secondary hover:text-text-primary"
                      }`}
                    >
                      DAG
                    </button>
                    <button
                      type="button"
                      role="tab"
                      data-testid="plan-tab-operator"
                      aria-selected={desktopTab === "operator"}
                      onClick={() => setDesktopTab("operator")}
                      className={`inline-flex min-h-[22px] items-center gap-1 rounded px-2 font-mono text-[11px] font-semibold transition-colors ${
                        desktopTab === "operator"
                          ? "bg-bg-well text-accent-green"
                          : "text-text-secondary hover:text-text-primary"
                      }`}
                    >
                      <HeadsetIcon size={12} />
                      <span>Operator</span>
                      {hostOperatorTarget && (
                        <OperatorStateGlyph
                          agentState={hostOperatorTarget.window.agentState}
                          dotTestId="plan-tab-operator-dot"
                        />
                      )}
                    </button>
                  </div>

                  {showOrgBadge && projectOrgSlug && (
                    <span
                      data-testid="plan-org-badge"
                      title={
                        projectOrgName
                          ? `Linear workspace: ${projectOrgName} (${projectOrgSlug})`
                          : `Linear workspace: ${projectOrgSlug}`
                      }
                      className="inline-flex items-center rounded border border-border bg-bg-inset px-2 py-0.5 text-[10.5px] font-semibold text-text-secondary"
                    >
                      {projectOrgSlug}
                    </span>
                  )}

                  {detail.workspaces.length > 0 ? (
                    detail.workspaces.map((ws) => (
                      <Link
                        key={ws}
                        to="/$server"
                        params={{ server: ws }}
                        data-testid={`plan-workspace-chip-${ws}`}
                        title={`Bound workspace ${ws} (@rk_srv_plan_project)`}
                        className="inline-flex items-center gap-1 rounded-full border border-accent-green/55 bg-accent-green/10 px-2 py-0.5 text-[10.5px] font-semibold text-accent-green hover:border-accent-green"
                      >
                        <span aria-hidden="true">⊞</span>
                        {ws}
                      </Link>
                    ))
                  ) : (
                    <span className="rounded-full border border-border bg-bg-inset px-2 py-0.5 text-[10.5px] text-text-secondary">
                      Unbound
                    </span>
                  )}

                  <label className="inline-flex items-center gap-1.5 text-[10.5px] text-text-secondary">
                    <span>Execution host</span>
                    <select
                      aria-label="Execution host"
                      data-testid="plan-execution-host-select"
                      value={currentExecutionHost}
                      disabled={savingExecutionHost || activeWorkers.length > 0}
                      aria-describedby={
                        activeWorkers.length > 0 ? "plan-execution-host-active-note" : undefined
                      }
                      title={
                        activeWorkers.length > 0
                          ? `Active ${activeWorkers.length === 1 ? "worker" : "workers"} (${activeWorkers.join(", ")}) must finish before switching`
                          : "Choose which HexoKit host dispatches workers for this plan"
                      }
                      onChange={(e) => handleChangeExecutionHost(e.target.value)}
                      className="h-[24px] cursor-pointer rounded border border-accent/55 bg-bg-inset px-1.5 font-mono text-[11px] font-semibold text-text-primary outline-none hover:border-accent-green focus:border-accent-green disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      {executionHostOptions.map((opt) => (
                        <option key={opt.name} value={opt.name}>
                          {opt.is_local
                            ? `${opt.name} (local)`
                            : opt.configured
                              ? opt.name
                              : `${opt.name} (unconfigured)`}
                        </option>
                      ))}
                    </select>
                  </label>

                  {activeWorkers.length > 0 && (
                    <span
                      id="plan-execution-host-active-note"
                      data-testid="plan-execution-host-active-note"
                      className="text-[10.5px] text-signal-yellow"
                    >
                      Active {activeWorkers.length === 1 ? "worker" : "workers"} ({activeWorkers.join(", ")}) must finish before switching
                    </span>
                  )}

                  <label className="inline-flex items-center gap-1.5 text-[10.5px] text-text-secondary">
                    <span>merge_mode</span>
                    <select
                      aria-label="merge_mode policy selector"
                      value={currentMergeMode}
                      disabled={savingPolicy}
                      onChange={(e) => handleChangeMergeMode(e.target.value)}
                      className="h-[24px] cursor-pointer rounded border border-accent/55 bg-bg-inset px-1.5 font-mono text-[11px] font-semibold text-text-primary outline-none hover:border-accent-green focus:border-accent-green disabled:opacity-50"
                    >
                      {mergeModeOptions.map((opt) => (
                        <option key={opt} value={opt}>
                          {opt}
                        </option>
                      ))}
                    </select>
                  </label>

                  <span
                    data-testid="plan-authority-badge"
                    className={`rounded border px-2 py-0.5 text-[10.5px] font-semibold ${AUTHORITY_CLASS[authority] ?? "border-border text-text-primary bg-bg-inset"}`}
                  >
                    authority: {authority}
                  </span>

                  {baseBranch && (
                    <span
                      data-testid="plan-base-branch-badge"
                      title="Target base branch for build worktrees and PRs (## Policy base_branch)"
                      className="rounded border border-border bg-bg-inset px-2 py-0.5 text-[10.5px] font-semibold text-text-primary"
                    >
                      base: {baseBranch}
                    </span>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  <button
                    type="button"
                    data-testid="plan-header-needs-you"
                    onClick={() => openQueue()}
                    className={`${controlClass({ variant: "wide" })} px-2.5 text-[11px] font-bold ${
                      needsYouCount > 0
                        ? "border-signal-yellow text-signal-yellow"
                        : "border-border text-text-secondary"
                    }`}
                  >
                    Needs You ({needsYouCount})
                  </button>
                  <button
                    type="button"
                    aria-pressed={mapOpen}
                    onClick={() => setMapOpen((v) => !v)}
                    className={controlClass({ variant: "wide", pressed: mapOpen }) + " px-2.5 text-[11px]"}
                  >
                    ☰ Map
                  </button>
                  <button
                    type="button"
                    disabled={refreshing}
                    onClick={handleRefresh}
                    className={`${controlClass({ variant: "wide" })} px-2.5 text-[11px]`}
                  >
                    {refreshing ? "Refreshing…" : "↻ Refresh"}
                  </button>
                  {linearHref && (
                    <a
                      href={linearHref}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={`${controlClass({ variant: "wide" })} px-2.5 text-[11px]`}
                    >
                      Linear ↗
                    </a>
                  )}
                </div>
              </header>

              {policyError && (
                <div
                  role="alert"
                  className="border-b border-signal-red/50 bg-signal-red/10 px-3 py-1.5 font-mono text-[11px] text-signal-red"
                >
                  Could not update merge_mode: {policyError}
                </div>
              )}

              {executionHostError && (
                <div
                  role="alert"
                  data-testid="plan-execution-host-error"
                  className="border-b border-signal-red/50 bg-signal-red/10 px-3 py-1.5 font-mono text-[11px] text-signal-red"
                >
                  Could not switch execution host: {executionHostError}
                </div>
              )}

              {desktopTab === "operator" ? (
                <PlanOperatorPane
                  detail={detail}
                  focusSignal={operatorFocusSignal}
                  pendingDraft={pendingOperatorDraft}
                  onClearPendingDraft={clearPendingOperatorDraft}
                  onMutated={refetchQuietly}
                />
              ) : (
                <>
                  <PlanMapDrawer
                    open={mapOpen}
                    content={detail.project.content}
                    policy={detail.project.policy}
                    openReviewPRs={openReviewPRs}
                  />

                  {/* Frontier Filter Strip + Capacity Pill */}
                  <div
                    data-testid="frontier-strip"
                    className="flex flex-wrap items-center justify-between gap-x-1 gap-y-1 border-b border-border bg-bg-card px-2 py-1.5"
                  >
                    <div className="flex flex-wrap items-center gap-0.5">
                      <button
                        type="button"
                        aria-pressed={filterBucket === "ALL"}
                        onClick={() => setFilterBucket("ALL")}
                        className={`inline-flex items-center gap-0.5 whitespace-nowrap rounded border px-1 py-0.5 font-mono text-[9.5px] tracking-[-0.03em] transition-colors ${
                          filterBucket === "ALL"
                            ? "border-accent-green bg-bg-well text-text-primary"
                            : "border-border bg-bg-card text-text-secondary hover:border-accent hover:text-text-primary"
                        }`}
                      >
                        <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-text-primary" />
                        All <strong>{visibleIssues.length}</strong>
                      </button>
                      {visibleFilterGroups.map((group, groupIdx) => (
                        <Fragment key={group.id}>
                          {groupIdx > 0 && (
                            <span
                              aria-hidden="true"
                              data-testid="frontier-group-divider"
                              className="mx-0.5 h-3.5 shrink-0 border-l border-border"
                            />
                          )}
                          <div
                            role="group"
                            aria-label={`${group.label} status filters`}
                            data-testid={`frontier-group-${group.id}`}
                            className="inline-flex flex-wrap items-center gap-0.5"
                          >
                            {group.buckets.map((bk) => {
                              const meta = BUCKET_META[bk];
                              const active = filterBucket === bk;
                              const isZero = counts[bk] === 0;
                              return (
                                <button
                                  key={bk}
                                  type="button"
                                  data-testid={`bucket-chip-${bk}`}
                                  aria-pressed={active}
                                  onClick={() => {
                                    if (active) {
                                      setFilterBucket("ALL");
                                      return;
                                    }
                                    if (bk === "CANCELED" && !showCanceled) {
                                      setShowCanceled(true);
                                    }
                                    setFilterBucket(bk);
                                  }}
                                  className={`inline-flex items-center gap-0.5 whitespace-nowrap rounded border px-1 py-0.5 font-mono text-[9.5px] tracking-[-0.03em] transition-colors ${
                                    active
                                      ? "border-accent-green bg-bg-well text-text-primary"
                                      : isZero
                                        ? "border-border/70 bg-bg-card text-text-secondary opacity-65 hover:border-accent hover:text-text-primary hover:opacity-100"
                                        : "border-border bg-bg-card text-text-secondary hover:border-accent hover:text-text-primary"
                                  }`}
                                >
                                  <span
                                    className="h-1.5 w-1.5 shrink-0 rounded-full"
                                    style={{ background: meta.color }}
                                  />
                                  {meta.short} <strong>{counts[bk]}</strong>
                                </button>
                              );
                            })}
                          </div>
                        </Fragment>
                      ))}
                      {emptyBucketCount > 0 && (
                        <button
                          type="button"
                          data-testid="frontier-empty-toggle"
                          aria-expanded={showEmptyBuckets}
                          aria-label={
                            showEmptyBuckets
                              ? "Hide empty status buckets"
                              : `Show ${emptyBucketCount} empty status buckets`
                          }
                          onClick={() => setShowEmptyBuckets((v) => !v)}
                          className="inline-flex items-center whitespace-nowrap rounded border border-dashed border-border bg-bg-inset px-1 py-0.5 font-mono text-[9.5px] tracking-[-0.03em] text-text-secondary transition-colors hover:border-accent hover:text-text-primary"
                        >
                          {showEmptyBuckets ? "Hide empty" : `+${emptyBucketCount} empty`}
                        </button>
                      )}
                      {canceledCount > 0 && (
                        <button
                          type="button"
                          data-testid="frontier-show-canceled-toggle"
                          aria-pressed={showCanceled}
                          onClick={handleToggleShowCanceled}
                          className={controlClass({
                            variant: "toggle",
                            base: "inline-flex items-center gap-0.5 whitespace-nowrap rounded border px-1 py-0.5 font-mono text-[9.5px] tracking-[-0.03em] transition-colors",
                            pressed: showCanceled,
                          })}
                        >
                          Show canceled ({canceledCount})
                        </button>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-1.5">
                      {detail.stale && (
                        <span
                          data-testid="plan-stale-badge"
                          title={detail.stale_reason || "Linear API rate-limited; showing cached data"}
                          className="shrink-0 whitespace-nowrap rounded border border-signal-yellow/60 bg-signal-yellow/10 px-1.5 py-0.5 font-mono text-[9.5px] font-semibold tracking-[-0.03em] text-signal-yellow"
                        >
                          ◷ Cached · rate-limited
                        </span>
                      )}
                      <div
                        data-testid="plan-capacity-pill"
                        className={`shrink-0 whitespace-nowrap rounded border border-dashed bg-bg-inset px-1.5 py-0.5 font-mono text-[9.5px] font-semibold tracking-[-0.03em] ${
                          capFull
                            ? "border-marker-ink text-marker-ink"
                            : "border-border text-text-secondary"
                        }`}
                      >
                        Workers {counts.AI_RUNNING}/{MAX_WORKERS} · Review Cap {openReviewPRs}/
                        {reviewCap}
                        {detail.hitl_quiescent ? " · HITL Quiescent" : ""}
                        {detail.plan_complete ? " · Plan Complete" : ""}
                      </div>
                    </div>
                  </div>

                  {/* DAG Canvas + Right-Side Issue Inspector */}
                  <div
                    ref={inspectorResize.containerRef}
                    data-testid="plan-dag-split"
                    style={
                      {
                        "--plan-inspector-width": `${inspectorResize.width}px`,
                      } as CSSProperties
                    }
                    className={`relative grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-[minmax(0,1fr)_var(--plan-inspector-width)] ${
                      inspectorResize.isDragging
                        ? "select-none [&>[data-testid='dag-viewport']]:pointer-events-none"
                        : ""
                    }`}
                  >
                    <DagCanvas
                      layout={layout}
                      selectedKey={selectedIssue?.identifier ?? null}
                      filterBucket={filterBucket}
                      onSelectIssue={handleSelectIssue}
                      fitSignal={fitSignal}
                      hiddenCanceledCount={hiddenCanceledCount}
                    />
                    <div
                      data-testid="issue-inspector-resize-handle"
                      role="separator"
                      tabIndex={0}
                      aria-orientation="vertical"
                      aria-label="Resize issue inspector"
                      aria-valuenow={inspectorResize.width}
                      aria-valuemin={PLAN_INSPECTOR_MIN_WIDTH}
                      aria-valuemax={inspectorResize.maxWidth}
                      title="Drag to resize · Double-click to reset"
                      onPointerDown={inspectorResize.handlePointerDown}
                      onDoubleClick={inspectorResize.handleDoubleClick}
                      onKeyDown={inspectorResize.handleKeyDown}
                      style={{
                        right: `${inspectorResize.width}px`,
                        touchAction: "none",
                      }}
                      className={`rk-divider absolute top-0 bottom-0 z-10 hidden w-3.5 translate-x-1/2 cursor-col-resize focus-visible:outline-2 focus-visible:outline-accent lg:block ${
                        inspectorResize.isDragging ? "rk-sash-lit" : ""
                      }`}
                    >
                      <span aria-hidden="true" className="rk-sash rk-sash-v pointer-events-none" />
                      <span aria-hidden="true" className="rk-grips rk-grips-v pointer-events-none">
                        <i />
                        <i />
                        <i />
                      </span>
                    </div>
                    <aside
                      aria-label="Issue Inspector"
                      data-testid="issue-inspector"
                      className={`max-h-full overflow-y-auto border-t border-border bg-bg-card p-3.5 lg:border-l lg:border-t-0 ${
                        inspectorResize.isDragging ? "pointer-events-none" : ""
                      }`}
                    >
                      {selectedIssue ? (
                        <IssueInspector
                          detail={detail}
                          issue={selectedIssue}
                          onSelectIssue={handleSelectIssue}
                          onOpenClearQueue={openQueue}
                          onMutated={refetchQuietly}
                          onDiscussWithOperator={handleDiscussIssue}
                          onPreviewArtifact={setPreviewArtifact}
                        />
                      ) : (
                        <p className="text-xs text-text-secondary">Select an issue to inspect.</p>
                      )}
                    </aside>
                  </div>
                </>
              )}
            </>
          )}
        </main>
      </Shell>
      {previewArtifact && (
        <ArtifactPreviewModal
          artifact={previewArtifact}
          onClose={() => setPreviewArtifact(null)}
        />
      )}
    </div>
  );
}
