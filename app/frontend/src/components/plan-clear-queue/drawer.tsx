import { useCallback, useEffect, useRef } from "react";
import { useNavigate } from "@tanstack/react-router";
import type { PlanDetail, PlanIssue } from "@/api/client";
import { controlClass } from "@/components/control";
import { INPUT_COARSE, INPUT_FOCUS } from "@/components/controls";
import type { PlanQueueState } from "@/contexts/plan-context";
import { MODAL_LAYER_SELECTOR, useFocusTrap } from "@/hooks/use-focus-trap";
import { useOccludes } from "@/hooks/use-occludes";
import { CardView } from "./card-view";
import { answerFor, releasedSince } from "./sweep";
import type { SweepController } from "./use-sweep";

const BUTTON = `${controlClass({ variant: "wide" })} px-3`;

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
      // A modal above the drawer, such as the palette, owns its keys.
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
  onOpenTab: (server: string, windowId: string) => void;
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
            onClick={() => onOpenTab(tab.server, tab.window_id)}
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

function Actions({ sweep }: { sweep: SweepController }) {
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
            className={`${BUTTON} text-signal-red`}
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
          className={`${BUTTON} text-signal-red`}
          aria-disabled={unarmed}
          onClick={once(sweep.cancel)}
        >
          Cancel issue
        </button>
      </div>
    );
  }
  const allows = (action: (typeof card.actions)[number]) => card.actions.includes(action);
  const approveLabel = card.type === "gate" ? "Approve" : "Save & Next";
  return (
    <div className="flex flex-wrap gap-2">
      {allows("answer") && (
        <button
          type="button"
          className={BUTTON}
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
          className={`${BUTTON} text-signal-red`}
          aria-disabled={unarmed}
          onClick={once(sweep.askReject)}
        >
          Reject
        </button>
      )}
      {allows("retry") && (
        <button type="button" className={BUTTON} aria-disabled={unarmed} onClick={once(sweep.retry)}>
          Retry
        </button>
      )}
      <button type="button" className={BUTTON} aria-disabled={unarmed} onClick={once(sweep.skip)}>
        Skip
      </button>
      {allows("chart") && (
        <button type="button" className={BUTTON} aria-disabled={unarmed} onClick={once(sweep.chart)}>
          Chart in Tab
        </button>
      )}
      {allows("cancel") && (
        <button type="button" className={BUTTON} aria-disabled={unarmed} onClick={once(sweep.askCancel)}>
          Cancel issue…
        </button>
      )}
    </div>
  );
}

export default function ClearQueueDrawer({ plan, sweep }: { plan: PlanQueueState; sweep: SweepController }) {
  const panel = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  useOccludes("modal", true);
  useFocusTrap(panel, true, plan.closeQueue);
  useDrawerKeys(panel, sweep);

  const { current, state } = sweep;
  // Advancing removes the focused control; keep focus, and so the keys, inside.
  useEffect(() => {
    if (document.activeElement === document.body) panel.current?.focus();
  }, [current?.key]);

  const openTab = useCallback(
    (server: string, windowId: string) =>
      void navigate({ to: "/$server/$window", params: { server, window: windowId }, search: {} }),
    [navigate],
  );
  const done = state.cleared + state.pending.length;
  const issues = plan.detail?.issues ?? [];

  return (
    <div className="fixed inset-0 z-40 bg-black/50" onClick={(e) => e.target === e.currentTarget && plan.closeQueue()}>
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
              issue={issues.find((i) => i.identifier === current.key)}
              onChoose={sweep.choose}
              onText={sweep.setText}
              onOpenTab={openTab}
            />
          ) : (
            <Empty plan={plan} saving={state.pending.length > 0} />
          )}
        </div>
        <footer className="border-t border-border px-3 py-2">
          <Actions sweep={sweep} />
        </footer>
      </div>
    </div>
  );
}
