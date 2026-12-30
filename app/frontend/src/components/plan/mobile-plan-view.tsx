import { useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  chartPlanIssue,
  movePlanIssue,
  type PlanBucket,
  type PlanDetail,
  type PlanExecutionHostOption,
  type PlanIssue,
} from "@/api/client";
import { controlClass } from "@/components/control";
import { TYPE_LABELS } from "@/components/plan-clear-queue/card-view";
import { useToast } from "@/components/toast";
import { useFocusTrap } from "@/hooks/use-focus-trap";
import { useOccludes } from "@/hooks/use-occludes";
import type { PlanArtifact } from "@/lib/plan-artifacts";
import type { DagLayoutResult } from "./dag-layout";
import { IssueInspector } from "./issue-inspector";
import { BUCKET_META, describePRPill, normalizeBucket } from "./plan-buckets";
import { PlanOperatorPane } from "./plan-operator-pane";

const MOBILE_BUCKET_ORDER: readonly PlanBucket[] = [
  "AI_RUNNING",
  "IN_REVIEW",
  "AI_READY",
  "WAITING_CAPACITY",
  "CONTAINER",
  "BLOCKED",
  "BACKLOG",
  "DONE",
  "CANCELED",
];

export function MobilePlanView({
  detail,
  visibleIssues,
  canceledCount,
  showCanceled,
  onToggleShowCanceled,
  layout,
  selectedIssue,
  mergeModeOptions,
  currentMergeMode,
  savingPolicy,
  onChangeMergeMode,
  executionHostOptions,
  currentExecutionHost,
  activeWorkers,
  savingExecutionHost,
  onChangeExecutionHost,
  onSelectIssue,
  onOpenClearQueue,
  onMutated,
  onDiscussWithOperator,
  onPreviewArtifact,
  tab,
  onTabChange,
  operatorFocusSignal = 0,
  pendingOperatorDraft = null,
  onClearPendingOperatorDraft,
  showOrgBadge = false,
  orgSlug,
  orgName,
}: {
  detail: PlanDetail;
  visibleIssues: readonly PlanIssue[];
  canceledCount: number;
  showCanceled: boolean;
  onToggleShowCanceled: () => void;
  layout: DagLayoutResult;
  selectedIssue: PlanIssue | null;
  mergeModeOptions: readonly string[];
  currentMergeMode: string;
  savingPolicy: boolean;
  onChangeMergeMode: (next: string) => void;
  executionHostOptions: readonly PlanExecutionHostOption[];
  currentExecutionHost: string;
  activeWorkers: readonly string[];
  savingExecutionHost: boolean;
  onChangeExecutionHost: (next: string) => void;
  onSelectIssue: (key: string) => void;
  onOpenClearQueue: (focusKey?: string) => void;
  onMutated: () => void;
  onDiscussWithOperator?: (issue: PlanIssue, prompt: string) => void;
  onPreviewArtifact?: (artifact: PlanArtifact) => void;
  tab?: "frontier" | "graph" | "operator";
  onTabChange?: (next: "frontier" | "graph" | "operator") => void;
  operatorFocusSignal?: number;
  pendingOperatorDraft?: string | null;
  onClearPendingOperatorDraft?: () => void;
  showOrgBadge?: boolean;
  orgSlug?: string;
  orgName?: string;
}) {
  const [internalTab, setInternalTab] = useState<"frontier" | "graph" | "operator">("frontier");
  const activeTab = tab ?? internalTab;
  const setTab = (next: "frontier" | "graph" | "operator") => {
    setInternalTab(next);
    onTabChange?.(next);
  };
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const sheetRef = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const { addToast } = useToast();

  const sheetActive = inspectorOpen && selectedIssue !== null;
  useOccludes("modal", sheetActive);
  useFocusTrap(sheetRef, sheetActive, () => setInspectorOpen(false));

  const byKey = new Map(detail.issues.map((i) => [i.identifier, i]));
  const needsYouCount = detail.clear_queue.length;
  const targetServer = detail.workspaces[0];
  const baseBranch = detail.project.policy?.base_branch?.trim() ?? "";

  const openIssueSheet = (key: string) => {
    onSelectIssue(key);
    setInspectorOpen(true);
  };

  const quickRetry = (key: string) => {
    void movePlanIssue(detail.project.slug_id, key, "Ready")
      .then(() => {
        onMutated();
      })
      .catch((err: unknown) => {
        addToast(err instanceof Error ? err.message : String(err));
      });
  };

  const quickChart = (key: string) => {
    const iss = byKey.get(key);
    const liveTab = iss?.tabs[0];
    if (liveTab) {
      void navigate({
        to: "/$server/$window",
        params: { server: liveTab.server, window: liveTab.window_id },
        search: {},
      });
      return;
    }
    if (!targetServer) {
      addToast("Bind a workspace to chart in tab — Discuss with Operator works now.");
      return;
    }
    void chartPlanIssue(detail.project.slug_id, key, { server: targetServer })
      .then((res) =>
        navigate({
          to: "/$server/$window",
          params: { server: res.server, window: res.window_id },
          search: {},
        }),
      )
      .catch((err: unknown) => {
        addToast(err instanceof Error ? err.message : String(err));
      });
  };

  return (
    <div
      data-testid="mobile-plan-view"
      className="relative flex min-h-0 flex-1 flex-col overflow-x-hidden bg-bg-primary"
    >
      {/* Compact mobile control strip */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-bg-card px-3 py-2">
        <div
          role="tablist"
          aria-label="Mobile plan view"
          data-testid="mobile-plan-view-tabs"
          className="inline-flex rounded border border-border bg-bg-inset p-0.5"
        >
          <button
            type="button"
            role="tab"
            data-testid="mobile-plan-tab-frontier"
            aria-selected={activeTab === "frontier"}
            onClick={() => setTab("frontier")}
            className={`min-h-[28px] coarse:min-h-[36px] rounded px-2 font-mono text-[11px] font-semibold transition-colors ${
              activeTab === "frontier"
                ? "bg-bg-well text-accent-green"
                : "text-text-secondary hover:text-text-primary"
            }`}
          >
            Frontier
          </button>
          <button
            type="button"
            role="tab"
            data-testid="mobile-plan-tab-graph"
            aria-selected={activeTab === "graph"}
            onClick={() => setTab("graph")}
            className={`min-h-[28px] coarse:min-h-[36px] rounded px-2 font-mono text-[11px] font-semibold transition-colors ${
              activeTab === "graph"
                ? "bg-bg-well text-accent-green"
                : "text-text-secondary hover:text-text-primary"
            }`}
          >
            Graph
          </button>
          <button
            type="button"
            role="tab"
            data-testid="mobile-plan-tab-operator"
            aria-selected={activeTab === "operator"}
            onClick={() => setTab("operator")}
            className={`min-h-[28px] coarse:min-h-[36px] rounded px-2 font-mono text-[11px] font-semibold transition-colors ${
              activeTab === "operator"
                ? "bg-bg-well text-accent-green"
                : "text-text-secondary hover:text-text-primary"
            }`}
          >
            Operator
          </button>
        </div>

        <div className="flex min-w-0 items-center gap-1.5">
          <select
            aria-label="merge_mode policy selector"
            value={currentMergeMode}
            disabled={savingPolicy}
            onChange={(e) => onChangeMergeMode(e.target.value)}
            className="min-h-[28px] coarse:min-h-[36px] max-w-[146px] rounded border border-accent/55 bg-bg-inset px-1.5 font-mono text-[11px] font-semibold text-text-primary outline-none focus:border-accent-green disabled:opacity-50"
          >
            {mergeModeOptions.map((opt) => (
              <option key={opt} value={opt}>
                {opt}
              </option>
            ))}
          </select>

          <button
            type="button"
            data-testid="mobile-plan-pill"
            onClick={() => onOpenClearQueue()}
            className={`${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] shrink-0 px-2 font-mono text-[10.5px] font-bold ${
              needsYouCount > 0
                ? "border-signal-yellow text-signal-yellow"
                : "border-border text-text-secondary"
            }`}
          >
            Needs You ({needsYouCount})
          </button>
        </div>

        {executionHostOptions.length > 0 && (
          <label className="inline-flex min-w-0 items-center gap-1.5 font-mono text-[10.5px] text-text-secondary">
            <span>Execution host</span>
            <select
              aria-label="Execution host"
              data-testid="mobile-plan-execution-host-select"
              value={currentExecutionHost}
              disabled={savingExecutionHost || activeWorkers.length > 0}
              aria-describedby={
                activeWorkers.length > 0 ? "mobile-plan-execution-host-active-note" : undefined
              }
              title={
                activeWorkers.length > 0
                  ? `Active ${activeWorkers.length === 1 ? "worker" : "workers"} (${activeWorkers.join(", ")}) must finish before switching`
                  : "Choose which HexoKit host dispatches workers for this plan"
              }
              onChange={(e) => onChangeExecutionHost(e.target.value)}
              className="min-h-[28px] coarse:min-h-[36px] max-w-[168px] rounded border border-accent/55 bg-bg-inset px-1.5 font-mono text-[11px] font-semibold text-text-primary outline-none focus:border-accent-green disabled:cursor-not-allowed disabled:opacity-50"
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
        )}

        {activeWorkers.length > 0 && (
          <span
            id="mobile-plan-execution-host-active-note"
            data-testid="mobile-plan-execution-host-active-note"
            className="font-mono text-[10px] text-signal-yellow"
          >
            Active {activeWorkers.length === 1 ? "worker" : "workers"} ({activeWorkers.join(", ")}) must finish before switching
          </span>
        )}

        {showOrgBadge && (orgSlug || detail.project.org_slug) && (
          <span
            data-testid="mobile-plan-org-badge"
            title={
              (orgName || detail.project.org_name)
                ? `Linear workspace: ${orgName || detail.project.org_name} (${orgSlug || detail.project.org_slug})`
                : `Linear workspace: ${orgSlug || detail.project.org_slug}`
            }
            className="inline-flex items-center rounded border border-border bg-bg-inset px-2 py-0.5 font-mono text-[10.5px] font-semibold text-text-secondary"
          >
            {orgSlug || detail.project.org_slug}
          </span>
        )}

        {baseBranch && (
          <span
            data-testid="mobile-plan-base-branch-badge"
            title="Target base branch for build worktrees and PRs (## Policy base_branch)"
            className="inline-flex items-center rounded border border-border bg-bg-inset px-2 py-0.5 font-mono text-[10.5px] font-semibold text-text-primary"
          >
            base: {baseBranch}
          </span>
        )}

        {detail.stale && (
          <span
            data-testid="mobile-plan-stale-badge"
            title={detail.stale_reason || "Linear API rate-limited; showing cached data"}
            className="inline-flex items-center rounded border border-signal-yellow/60 bg-signal-yellow/10 px-2 py-0.5 font-mono text-[10px] font-semibold text-signal-yellow"
          >
            ◷ Cached · rate-limited
          </span>
        )}

        {canceledCount > 0 && (
          <button
            type="button"
            data-testid="mobile-show-canceled-toggle"
            aria-pressed={showCanceled}
            onClick={onToggleShowCanceled}
            className={controlClass({
              variant: "toggle",
              base: "inline-flex min-h-[28px] coarse:min-h-[36px] items-center gap-1 whitespace-nowrap rounded border px-2 font-mono text-[10.5px] font-semibold transition-colors",
              pressed: showCanceled,
            })}
          >
            Show canceled ({canceledCount})
          </button>
        )}
      </div>

      {/* Tab body */}
      {activeTab === "operator" ? (
        <PlanOperatorPane
          detail={detail}
          compact
          focusSignal={operatorFocusSignal}
          pendingDraft={pendingOperatorDraft}
          onClearPendingDraft={onClearPendingOperatorDraft}
          onMutated={onMutated}
        />
      ) : (
      <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden p-3">
        {activeTab === "frontier" ? (
          <div className="flex flex-col gap-3">
            {/* Highlighted Clear Queue summary card */}
            <section
              aria-label="Clear Queue Summary"
              className="rounded-lg border border-signal-yellow/55 bg-signal-yellow/8 p-2.5"
            >
              <div className="mb-2 flex items-center justify-between gap-2">
                <strong className="font-mono text-[11px] text-signal-yellow">
                  ◆ CLEAR QUEUE ({needsYouCount})
                </strong>
                {needsYouCount > 0 ? (
                  <button
                    type="button"
                    onClick={() => onOpenClearQueue()}
                    className={`${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] border-signal-yellow/60 px-2 font-mono text-[10.5px] text-signal-yellow`}
                  >
                    Sweep All →
                  </button>
                ) : (
                  <span className="rounded-full border border-accent-green/50 px-2 py-0.5 font-mono text-[10px] text-accent-green">
                    All clear
                  </span>
                )}
              </div>

              {needsYouCount > 0 ? (
                <div className="flex flex-col gap-2">
                  {detail.clear_queue.map((card) => (
                    <div
                      key={card.key}
                      className="rounded-md border border-border border-l-[3px] border-l-signal-yellow bg-bg-card p-2"
                    >
                      <button
                        type="button"
                        onClick={() => openIssueSheet(card.key)}
                        className="w-full text-left focus-visible:outline-2 focus-visible:outline-accent"
                      >
                        <div className="mb-0.5 flex items-center justify-between font-mono text-[10px] text-text-secondary">
                          <span>
                            {card.key} · {TYPE_LABELS[card.type]}
                          </span>
                          <span className="text-signal-yellow">unlocks {card.unlock_count}</span>
                        </div>
                        <div className="mb-1.5 text-xs font-semibold text-text-primary">
                          {card.title}
                        </div>
                      </button>
                      <div className="flex items-center justify-between gap-2">
                        <span className="min-w-0 flex-1 truncate font-mono text-[10px] text-text-secondary">
                          {card.explanation?.why || card.reason}
                        </span>
                        <div className="flex shrink-0 gap-1">
                          {card.actions.includes("answer") && (
                            <button
                              type="button"
                              onClick={() => onOpenClearQueue(card.key)}
                              className="min-h-[26px] coarse:min-h-[36px] rounded border border-accent-green/60 bg-bg-inset px-2 font-mono text-[10px] font-semibold text-accent-green"
                            >
                              {card.type === "gate" ? "Approve" : "Answer"}
                            </button>
                          )}
                          {card.actions.includes("reject") && (
                            <button
                              type="button"
                              onClick={() => openIssueSheet(card.key)}
                              className="min-h-[26px] coarse:min-h-[36px] rounded border border-signal-red/60 bg-bg-inset px-2 font-mono text-[10px] font-semibold text-signal-red"
                            >
                              Reject
                            </button>
                          )}
                          {card.actions.includes("retry") && (
                            <button
                              type="button"
                              onClick={() => quickRetry(card.key)}
                              className="min-h-[26px] coarse:min-h-[36px] rounded border border-signal-blue/60 bg-bg-inset px-2 font-mono text-[10px] font-semibold text-signal-blue"
                            >
                              Retry
                            </button>
                          )}
                          {card.actions.includes("chart") && (
                            <button
                              type="button"
                              onClick={() => quickChart(card.key)}
                              className="min-h-[26px] coarse:min-h-[36px] rounded border border-marker-ink/60 bg-bg-inset px-2 font-mono text-[10px] font-semibold text-marker-ink"
                            >
                              Chart
                            </button>
                          )}
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              ) : (
                <p className="text-xs text-text-secondary">
                  {detail.plan_complete
                    ? "Plan complete."
                    : "AI waves are running unblocked."}
                </p>
              )}
            </section>

            {/* Remaining buckets */}
            {MOBILE_BUCKET_ORDER.map((bk) => {
              const list = visibleIssues.filter((i) => normalizeBucket(i) === bk);
              if (list.length === 0) return null;
              const bm = BUCKET_META[bk];
              return (
                <section key={bk} className="flex flex-col gap-1.5">
                  <div
                    className="flex items-center justify-between font-mono text-[10px] font-bold uppercase tracking-wider"
                    style={{ color: bm.color }}
                  >
                    <span>
                      {bm.label} ({bk})
                    </span>
                    <span>{list.length}</span>
                  </div>
                  {list.map((iss) => {
                    const prInfo = describePRPill(iss.pr);
                    return (
                      <button
                        key={iss.identifier}
                        type="button"
                        onClick={() => openIssueSheet(iss.identifier)}
                        className={`flex w-full flex-col gap-1 rounded-md border border-border bg-bg-card p-2 text-left ${bm.nodeAccentClass}`}
                      >
                        <div className="flex w-full items-center justify-between font-mono text-[10px] text-text-secondary">
                          <span>
                            {bk === "CONTAINER" ? "▭ " : ""}
                            {iss.identifier}
                            {iss.kind ? ` · ${iss.kind}` : ""}
                          </span>
                          <span>{iss.repo || "plan"}</span>
                        </div>
                        <div className="text-xs font-semibold text-text-primary">{iss.title}</div>
                        <div className="flex w-full flex-wrap items-center justify-between gap-1">
                          <span className="truncate font-mono text-[10px] text-text-secondary">
                            {iss.explanation?.why || iss.reason || iss.canonical_state}
                          </span>
                          {prInfo && (
                            <span
                              className={`rounded border px-1.5 py-0.5 font-mono text-[9.5px] font-semibold ${prInfo.toneClass}`}
                            >
                              {prInfo.text}
                            </span>
                          )}
                        </div>
                      </button>
                    );
                  })}
                </section>
              );
            })}
          </div>
        ) : (
          <div data-testid="mobile-graph-waves" className="flex flex-col gap-2.5">
            <p className="font-mono text-[10.5px] text-text-secondary">
              Tap any node to inspect · edges follow <code>{currentMergeMode}</code>
            </p>
            {layout.nodes.length === 0 &&
              layout.containers.length === 0 &&
              !showCanceled &&
              canceledCount > 0 && (
                <p className="rounded-lg border border-border bg-bg-card p-3 font-mono text-xs text-text-secondary">
                  All issues in this plan are canceled. Enable Show canceled to view them.
                </p>
              )}
            {layout.containers.length > 0 && (
              <div className="rounded-lg border border-dashed border-signal-purple/60 bg-bg-card p-2">
                <div className="mb-1.5 font-mono text-[9.5px] font-bold uppercase tracking-wider text-signal-purple">
                  Containers
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {layout.containers.map((cont) => (
                    <button
                      key={cont.issue.identifier}
                      type="button"
                      onClick={() => openIssueSheet(cont.issue.identifier)}
                      className={`min-h-[28px] coarse:min-h-[36px] rounded-full border px-2.5 py-1 font-mono text-[10.5px] font-semibold ${BUCKET_META[cont.bucket].chipClass}`}
                    >
                      ▭ {cont.issue.identifier} · {cont.doneCount}/{cont.totalCount}
                    </button>
                  ))}
                </div>
              </div>
            )}

            {layout.waves.map((w) => {
              if (w.nodeKeys.length === 0) return null;
              return (
                <div
                  key={w.wave}
                  className="rounded-lg border border-border bg-bg-card p-2"
                >
                  <div className="mb-1.5 font-mono text-[9.5px] font-bold uppercase tracking-wider text-text-secondary">
                    Wave {w.wave}
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {w.nodeKeys.map((key) => {
                      const iss = byKey.get(key);
                      if (!iss) return null;
                      const bk = normalizeBucket(iss);
                      return (
                        <button
                          key={key}
                          type="button"
                          onClick={() => openIssueSheet(key)}
                          className={`min-h-[28px] coarse:min-h-[36px] rounded-full border px-2.5 py-1 font-mono text-[10.5px] font-semibold ${BUCKET_META[bk].chipClass}`}
                        >
                          {key} · {BUCKET_META[bk].short}
                        </button>
                      );
                    })}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
      )}

      {/* Full-screen Mobile Issue Inspector Sheet */}
      {sheetActive && selectedIssue && (
        <div
          ref={sheetRef}
          role="dialog"
          aria-modal="true"
          aria-label={`Inspect ${selectedIssue.identifier}`}
          tabIndex={-1}
          data-testid="mobile-issue-inspector"
          className="fixed inset-0 z-30 flex flex-col bg-bg-primary outline-none pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]"
        >
          <header className="flex items-center justify-between gap-2 border-b border-border bg-bg-chrome px-3 py-2 font-mono">
            <span className="truncate text-xs font-bold text-text-primary">
              {selectedIssue.identifier} · {BUCKET_META[normalizeBucket(selectedIssue)].short}
            </span>
            <button
              type="button"
              aria-label="Close inspector"
              onClick={() => setInspectorOpen(false)}
              className={`${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] px-2.5 text-xs`}
            >
              Close
            </button>
          </header>
          <div className="min-h-0 flex-1 overflow-y-auto p-3">
            <IssueInspector
              detail={detail}
              issue={selectedIssue}
              onSelectIssue={(k) => onSelectIssue(k)}
              onOpenClearQueue={(k) => {
                setInspectorOpen(false);
                onOpenClearQueue(k);
              }}
              onMutated={onMutated}
              onDiscussWithOperator={(iss, prompt) => {
                setInspectorOpen(false);
                setTab("operator");
                onDiscussWithOperator?.(iss, prompt);
              }}
              onPreviewArtifact={onPreviewArtifact}
            />
          </div>
        </div>
      )}
    </div>
  );
}
