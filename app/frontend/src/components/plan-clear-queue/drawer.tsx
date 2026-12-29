import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import type { PlanIssue } from "@/api/client";
import { controlClass } from "@/components/control";
import { INPUT_COARSE, INPUT_FOCUS } from "@/components/controls";
import { ArtifactPreviewModal } from "@/components/plan/artifact-preview-modal";
import type { PlanQueueState } from "@/contexts/plan-context";
import { MODAL_LAYER_SELECTOR, useFocusTrap } from "@/hooks/use-focus-trap";
import { useOccludes } from "@/hooks/use-occludes";
import {
  buildDiscussPrompt,
  extractIssueArtifacts,
  type PlanArtifact,
} from "@/lib/plan-artifacts";
import {
  formatPlanTabLabel,
  resolvePlanTabNavigation,
  type PlanTabAddressInput,
} from "@/lib/plan-address";
import { requestQuakeTerminal } from "@/lib/quake-terminal";
import { CardView } from "./card-view";
import { answerFor, releasedSince } from "./sweep";
import type { SweepController } from "./use-sweep";

const BUTTON = `${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] px-3`;

/** Letters and digits belong to the text while one is being typed. */
function isTextEntry(target: EventTarget | null): boolean {
  if (target instanceof HTMLTextAreaElement) return true;
  return target instanceof HTMLInputElement && target.type === "text";
}

function useDrawerKeys(panel: React.RefObject<HTMLElement | null>, sweep: SweepController) {
  const latest = useRef(sweep);
  latest.current = sweep;
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.defaultPrevented) return;
      if (e.repeat) {
        // A held Enter would press the focused button again on the next card.
        if (e.key === "Enter" && e.target instanceof HTMLButtonElement) e.preventDefault();
        return;
      }
      // A modal above the drawer (e.g. Command Palette or ArtifactPreviewModal) owns its keys.
      if (document.querySelector('[data-testid="artifact-preview-modal"]')) return;
      const modal = document.activeElement?.closest(MODAL_LAYER_SELECTOR);
      if (modal && modal !== panel.current) return;
      const { current, save, choose, skip, chart } = latest.current;
      let act: (() => void) | undefined;
      if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !e.shiftKey) act = save;
      else if (e.metaKey || e.ctrlKey || e.altKey || isTextEntry(e.target)) return;
      else if (/^[1-9]$/.test(e.key)) {
        const option = current?.options[Number(e.key) - 1];
        if (option) act = () => choose(option.label);
      } else if (e.key === "s" || e.key === "S") act = skip;
      else if (e.key === "c" || e.key === "C") act = chart;
      if (!act) return;
      e.preventDefault();
      act();
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [panel]);
}

function Notices({ plan, sweep }: { plan: PlanQueueState; sweep: SweepController }) {
  const { loopless, errors } = sweep.state;
  const failed = Object.keys(errors).filter((key) => key !== sweep.current?.key);
  return (
    <>
      {plan.detailError && (
        <p role="alert" className="text-signal-red">
          Could not read the plan: {plan.detailError}
        </p>
      )}
      {sweep.current && errors[sweep.current.key] && (
        <p role="alert" className="break-words text-signal-red">
          Not saved: {errors[sweep.current.key]}
        </p>
      )}
      {failed.length > 0 && (
        <p role="alert" className="text-signal-red">
          Not saved: {failed.join(", ")}
        </p>
      )}
      {sweep.chartError && (
        <p role="alert" className="break-words text-signal-red">
          {sweep.chartError}
        </p>
      )}
      {loopless.length > 0 && (
        <p role="status" className="text-signal-yellow">
          {loopless.join(", ")} has no running loop: later waves will not start by themselves.
        </p>
      )}
    </>
  );
}

function Empty({ plan, saving }: { plan: PlanQueueState; saving: boolean }) {
  if (!plan.detail) {
    return <p className="text-text-secondary">{plan.unknownReason ?? (plan.detailError ? "" : "Loading…")}</p>;
  }
  if (saving) return <p className="text-text-secondary">Saving…</p>;
  const counts = plan.row?.counts;
  return (
    <div className="flex flex-col gap-1">
      <p className="text-text-primary">{plan.detail.plan_complete ? "Plan complete" : "Nothing needs you"}</p>
      {!plan.detail.plan_complete && counts && (
        <p className="text-text-secondary">
          {counts.running + counts.in_review} running · {counts.blocked} blocked
        </p>
      )}
    </div>
  );
}

function Released({ issues, onOpenTab }: {
  issues: PlanIssue[];
  onOpenTab: (tab: PlanTabAddressInput) => void;
}) {
  if (issues.length === 0) return null;
  return (
    <div role="status" className="flex flex-wrap items-center gap-x-2 text-accent-green">
      <span>Released:</span>
      {issues.map((issue) => {
        const tab = issue.tabs[0];
        return tab ? (
          <button
            key={issue.identifier}
            type="button"
            className="min-h-[28px] coarse:min-h-[36px] underline"
            onClick={() => onOpenTab(tab)}
          >
            {issue.identifier}
          </button>
        ) : (
          <a
            key={issue.identifier}
            className="inline-flex min-h-[28px] coarse:min-h-[36px] items-center underline"
            href={issue.url}
            target="_blank"
            rel="noopener noreferrer"
          >
            {issue.identifier}
          </a>
        );
      })}
    </div>
  );
}

/** The second click of a double click belongs to the card the first one acted on. */
const once = (act: () => void) => (e: React.MouseEvent) => {
  if (e.detail <= 1) act();
};

function Actions({
  plan,
  sweep,
  currentIssue,
  onDiscuss,
  onOpenTab,
}: {
  plan: PlanQueueState;
  sweep: SweepController;
  currentIssue: PlanIssue | undefined;
  onDiscuss: () => void;
  onOpenTab: (tab: PlanTabAddressInput) => void;
}) {
  const card = sweep.current;
  if (!card) return null;
  // Not `disabled`, which would flash on every card.
  const unarmed = sweep.armed ? undefined : true;
  if (sweep.rejecting) {
    const trimmed = sweep.rejectReason.trim();
    return (
      <div role="group" aria-label="Reject gate" className="flex flex-col gap-2">
        <label className="flex flex-col gap-1 text-text-primary">
          <span>Reject {card.key} in Linear — denial reason</span>
          <input
            type="text"
            autoFocus
            placeholder="Why is this gate denied?"
            value={sweep.rejectReason}
            onChange={(e) => sweep.setRejectReason(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && trimmed && sweep.armed) {
                e.preventDefault();
                sweep.confirmReject();
              } else if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                sweep.cancelReject();
              }
            }}
            className={`w-full rounded border border-border bg-bg-inset px-2 py-1 text-text-primary ${INPUT_COARSE} ${INPUT_FOCUS}`}
          />
        </label>
        <div className="flex flex-wrap items-center gap-2">
          <button type="button" className={BUTTON} onClick={sweep.cancelReject}>
            Keep
          </button>
          <button
            type="button"
            className={`${BUTTON} border-signal-red/60 text-signal-red`}
            disabled={!trimmed}
            aria-disabled={unarmed}
            onClick={once(sweep.confirmReject)}
          >
            Confirm Reject
          </button>
        </div>
      </div>
    );
  }
  if (sweep.confirming) {
    return (
      <div role="group" aria-label="Confirm cancel" className="flex flex-wrap items-center gap-2">
        <span className="text-text-primary">Cancel {card.key} in Linear?</span>
        <button type="button" autoFocus className={BUTTON} onClick={sweep.keep}>
          Keep
        </button>
        <button
          type="button"
          className={`${BUTTON} border-signal-red/60 text-signal-red`}
          aria-disabled={unarmed}
          onClick={once(sweep.cancel)}
        >
          Cancel issue
        </button>
      </div>
    );
  }
  const allows = (action: (typeof card.actions)[number]) => card.actions.includes(action);
  const approveLabel = card.type === "gate" ? "✓ Approve Gate → Done" : "✓ Finalize & Next";
  const liveTab = currentIssue?.tabs[0];
  const targetServer =
    plan.server ?? plan.detail?.workspaces[0] ?? plan.row?.workspaces[0] ?? null;
  const isUnboundNoTab = !liveTab && !targetServer;
  const hasPrimary = allows("answer") || allows("reject") || allows("retry");

  return (
    <div className="flex flex-col gap-2">
      {/* Primary Decide-now actions */}
      {hasPrimary && (
        <div className="flex flex-wrap gap-2">
          {allows("answer") && (
            <button
              type="button"
              className={`${BUTTON} border-accent-green/60 text-accent-green`}
              title={
                card.type === "gate"
                  ? "Approve gate and move to Done"
                  : "Finalize decision and advance (→ Done)"
              }
              disabled={!answerFor(card, sweep.state.drafts[card.key])}
              aria-disabled={unarmed}
              onClick={once(sweep.save)}
            >
              {approveLabel}
            </button>
          )}
          {allows("reject") && (
            <button
              type="button"
              className={`${BUTTON} border-signal-red/60 text-signal-red`}
              aria-disabled={unarmed}
              onClick={once(sweep.askReject)}
            >
              ✕ Reject → Canceled
            </button>
          )}
          {allows("retry") && (
            <button
              type="button"
              className={`${BUTTON} border-signal-blue/60 text-signal-blue`}
              aria-disabled={unarmed}
              onClick={once(sweep.retry)}
            >
              ↺ Retry → Ready
            </button>
          )}
        </div>
      )}

      {/* Discuss first (never closes the issue) */}
      <div className="flex flex-col gap-1 border-t border-border/70 pt-2">
        <span className="font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
          DISCUSS FIRST · DOES NOT CLOSE ISSUE
        </span>
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className={`${BUTTON} border-signal-blue/60 text-signal-blue`}
            onClick={once(onDiscuss)}
          >
            Discuss with Operator
          </button>
          {allows("chart") && (
            <button
              type="button"
              className={`${BUTTON} border-marker-ink/60 text-marker-ink`}
              disabled={isUnboundNoTab}
              aria-disabled={isUnboundNoTab ? true : unarmed}
              onClick={once(() => {
                if (liveTab) {
                  onOpenTab(liveTab);
                  return;
                }
                sweep.chart();
              })}
            >
              {liveTab ? `↗ Focus ${formatPlanTabLabel(liveTab)}` : "Chart in Tab"}
            </button>
          )}
          <div className="ml-auto flex flex-wrap gap-2">
            <button type="button" className={BUTTON} aria-disabled={unarmed} onClick={once(sweep.skip)}>
              Skip
            </button>
            {allows("cancel") && (
              <button
                type="button"
                className={`${BUTTON} text-signal-red`}
                aria-disabled={unarmed}
                onClick={once(sweep.askCancel)}
              >
                Cancel issue…
              </button>
            )}
          </div>
        </div>
        {allows("chart") && isUnboundNoTab && (
          <p
            data-testid="clear-queue-unbound-chart-hint"
            className="font-mono text-[10.5px] text-text-secondary"
          >
            Bind a workspace to chart in tab — Discuss with Operator works now.
          </p>
        )}
      </div>
    </div>
  );
}

export default function ClearQueueDrawer({ plan, sweep }: { plan: PlanQueueState; sweep: SweepController }) {
  const panel = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const [localPreviewArtifact, setLocalPreviewArtifact] = useState<PlanArtifact | null>(null);
  const previewArtifact =
    plan.setPreviewArtifact !== undefined ? (plan.previewArtifact ?? null) : localPreviewArtifact;
  const setPreviewArtifact = plan.setPreviewArtifact ?? setLocalPreviewArtifact;

  useOccludes("modal", true);
  useFocusTrap(panel, true, plan.closeQueue);
  useDrawerKeys(panel, sweep);

  const { current, state } = sweep;
  // Advancing removes the focused control; keep focus, and so the keys, inside.
  useEffect(() => {
    setPreviewArtifact(null);
    if (document.activeElement === document.body) panel.current?.focus();
  }, [current?.key, setPreviewArtifact]);

  const openTab = useCallback(
    (tab: PlanTabAddressInput) => void navigate(resolvePlanTabNavigation(tab)),
    [navigate],
  );

  const done = state.cleared + state.pending.length;
  const issues = plan.detail?.issues ?? [];
  const currentIssue = useMemo(
    () => (current ? issues.find((i) => i.identifier === current.key) : undefined),
    [current, issues],
  );
  const currentArtifacts = useMemo(
    () => (current ? extractIssueArtifacts(plan.detail, currentIssue, current) : []),
    [plan.detail, currentIssue, current],
  );

  const handleDiscuss = useCallback(() => {
    if (!current) return;
    const targetServer =
      plan.server ?? plan.detail?.workspaces[0] ?? plan.row?.workspaces[0] ?? null;
    const prompt = plan.detail
      ? buildDiscussPrompt(plan.detail, currentIssue ?? { identifier: current.key, title: current.title })
      : `Let's discuss ${current.key} (${current.title}).`;
    plan.closeQueue();
    requestQuakeTerminal({
      action: "open",
      server: targetServer ?? undefined,
      draft: prompt,
    });
  }, [current, currentIssue, plan]);

  return (
    <div className="fixed inset-0 z-40 bg-black/50" onClick={(e) => e.target === e.currentTarget && plan.closeQueue()}>
      {previewArtifact && (
        <ArtifactPreviewModal
          artifact={previewArtifact}
          onClose={() => setPreviewArtifact(null)}
        />
      )}
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-label="Clear Queue"
        tabIndex={-1}
        data-testid="clear-queue"
        className="absolute inset-0 flex flex-col border-border bg-bg-primary text-xs shadow-2xl outline-none sm:left-auto sm:w-[480px] sm:max-w-full sm:border-l pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]"
      >
        <header className="flex items-center gap-2 border-b border-border px-3 py-2">
          <h2 className="min-w-0 flex-1 truncate text-sm text-text-primary">
            {plan.detail?.project.name ?? plan.row?.name ?? "Plan"}
          </h2>
          {current && (
            <span className="text-text-secondary">
              {done + 1} of {done + state.order.length}
            </span>
          )}
          <button type="button" aria-label="Close" className={BUTTON} onClick={plan.closeQueue}>
            ✕
          </button>
        </header>
        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-3 py-3">
          <Notices plan={plan} sweep={sweep} />
          <Released issues={releasedSince(state, issues)} onOpenTab={openTab} />
          {current ? (
            <CardView
              key={current.key}
              card={current}
              draft={state.drafts[current.key]}
              issue={currentIssue}
              artifacts={currentArtifacts}
              onChoose={sweep.choose}
              onText={sweep.setText}
              onOpenTab={openTab}
              onPreviewArtifact={setPreviewArtifact}
            />
          ) : (
            <Empty plan={plan} saving={state.pending.length > 0} />
          )}
        </div>
        <footer className="border-t border-border px-3 py-2">
          <Actions
            plan={plan}
            sweep={sweep}
            currentIssue={currentIssue}
            onDiscuss={handleDiscuss}
            onOpenTab={openTab}
          />
        </footer>
      </div>
    </div>
  );
}
