import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  answerPlanIssue,
  chartPlanIssue,
  movePlanIssue,
  rejectPlanIssue,
  safeHttpUrl,
  type BlockerCard,
  type BlockerOption,
  type PlanDetail,
  type PlanIssue,
} from "@/api/client";
import { controlClass } from "@/components/control";
import { INPUT_COARSE, INPUT_FOCUS } from "@/components/controls";
import { Markdown } from "@/components/plan-clear-queue/markdown";
import { formatAnswer } from "@/components/plan-clear-queue/sweep";
import { BUCKET_META, describePRPill, KIND_BADGE_CLASS, normalizeBucket } from "./plan-buckets";

const BTN = `${controlClass({ variant: "wide" })} px-2.5 text-[11px]`;

export function IssueInspector({
  detail,
  issue,
  onSelectIssue,
  onOpenClearQueue,
  onMutated,
}: {
  detail: PlanDetail;
  issue: PlanIssue;
  onSelectIssue: (key: string) => void;
  onOpenClearQueue: (focusKey?: string) => void;
  onMutated?: () => void;
}) {
  const navigate = useNavigate();
  const [answerOpen, setAnswerOpen] = useState(false);
  const [selectedOptLabel, setSelectedOptLabel] = useState<string | null>(null);
  const [answerNote, setAnswerNote] = useState("");
  const [rejectOpen, setRejectOpen] = useState(false);
  const [rejectReason, setRejectReason] = useState("");
  const [confirmCancel, setConfirmCancel] = useState(false);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  // Reset per-issue transient composer state when selection changes.
  useEffect(() => {
    setAnswerOpen(false);
    setSelectedOptLabel(null);
    setAnswerNote("");
    setRejectOpen(false);
    setRejectReason("");
    setConfirmCancel(false);
    setActionError(null);
  }, [issue.identifier]);

  const byKey = useMemo(
    () => new Map(detail.issues.map((i) => [i.identifier, i])),
    [detail.issues],
  );

  const subIssues = useMemo(
    () => detail.issues.filter((i) => i.parent_key === issue.identifier),
    [detail.issues, issue.identifier],
  );

  const bucket = normalizeBucket(issue);
  const isContainer =
    bucket === "CONTAINER" || Boolean(issue.has_sub_issues) || subIssues.length > 0;
  const isTerminal = bucket === "DONE" || bucket === "CANCELED";
  const isGate = issue.kind === "gate";
  const card: BlockerCard | undefined = detail.clear_queue.find(
    (c) => c.key === issue.identifier,
  );
  const canAnswer =
    !isContainer &&
    !isTerminal &&
    (issue.kind === "decision" || isGate);
  const canReject =
    !isContainer &&
    !isTerminal &&
    (isGate || Boolean(card?.actions.includes("reject")));
  const isEscalated =
    Boolean(card) &&
    (card?.actions.includes("retry") ||
      (card?.type === "stuck_agent" && issue.actor === "ai"));

  const tab = issue.tabs[0];
  const prInfo = describePRPill(issue.pr);
  const prHref = issue.pr ? safeHttpUrl(issue.pr.url) : null;
  const issueHref = safeHttpUrl(issue.url);
  const targetServer = detail.workspaces[0];

  const inlineOptions: BlockerOption[] = useMemo(() => {
    if (card && card.options.length > 0) return card.options;
    if (isGate) {
      return [
        {
          label: "Approve",
          detail: "Mark gate Done and release downstream work",
          recommended: false,
          source: issue.identifier,
        },
      ];
    }
    return [];
  }, [card, isGate, issue.identifier]);

  const runMutation = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setActionError(null);
    try {
      await fn();
      setAnswerOpen(false);
      setRejectOpen(false);
      setRejectReason("");
      setConfirmCancel(false);
      onMutated?.();
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const handleOpenAnswer = () => {
    setRejectOpen(false);
    setConfirmCancel(false);
    setAnswerOpen((prev) => {
      const next = !prev;
      if (next && isGate && selectedOptLabel === null && inlineOptions.length > 0) {
        setSelectedOptLabel(inlineOptions[0].label);
      }
      return next;
    });
  };

  const handleAnswerSubmit = () => {
    const opt = selectedOptLabel
      ? inlineOptions.find((o) => o.label === selectedOptLabel) ?? null
      : null;
    const formatted = formatAnswer(opt, answerNote);
    if (!formatted) {
      setActionError("Enter an answer or choose an option before saving.");
      return;
    }
    void runMutation(() =>
      answerPlanIssue(detail.project.slug_id, issue.identifier, formatted),
    );
  };

  const handleRejectSubmit = () => {
    const trimmed = rejectReason.trim();
    if (!trimmed) {
      setActionError("Enter a denial reason before rejecting this gate.");
      return;
    }
    void runMutation(() =>
      rejectPlanIssue(detail.project.slug_id, issue.identifier, trimmed),
    );
  };

  const handleChart = () => {
    if (tab) {
      void navigate({
        to: "/$server/$window",
        params: { server: tab.server, window: tab.window_id },
        search: {},
      });
      return;
    }
    if (!targetServer) {
      setActionError("No bound workspace available to open a chart tab.");
      return;
    }
    void (async () => {
      setBusy(true);
      setActionError(null);
      try {
        const res = await chartPlanIssue(detail.project.slug_id, issue.identifier, {
          server: targetServer,
        });
        void navigate({
          to: "/$server/$window",
          params: { server: res.server, window: res.window_id },
          search: {},
        });
      } catch (err: unknown) {
        setActionError(err instanceof Error ? err.message : String(err));
      } finally {
        setBusy(false);
      }
    })();
  };

  const blockers = (issue.blocked_by ?? [])
    .map((k) => byKey.get(k))
    .filter((b): b is PlanIssue => Boolean(b));
  const blocks = (issue.blocks ?? [])
    .map((k) => byKey.get(k))
    .filter((b): b is PlanIssue => Boolean(b));
  const canceledSet = new Set(issue.canceled_blockers ?? []);
  const unmetSet = new Set(issue.unmet_blockers ?? []);
  const doneSubCount = subIssues.filter((s) => normalizeBucket(s) === "DONE").length;
  const kindCls = KIND_BADGE_CLASS[issue.kind] ?? "text-text-secondary border-border bg-bg-inset";

  const hasExplanation = Boolean(
    issue.explanation && (issue.explanation.why || issue.explanation.next_to_run),
  );
  const showDistinctReason =
    Boolean(issue.reason) &&
    (!hasExplanation || issue.reason !== issue.explanation?.why);
  const explanationToneClass =
    canceledSet.size > 0
      ? "text-signal-red"
      : bucket === "WAITING_CAPACITY"
        ? "text-marker-ink"
        : "text-text-primary";

  return (
    <div className="flex flex-col gap-3 text-xs">
      {/* Header */}
      <div className="flex items-center justify-between gap-2">
        <strong className="font-mono text-sm text-accent-bright">{issue.identifier}</strong>
        <span
          className={`rounded-full border px-2 py-0.5 font-mono text-[10.5px] font-semibold leading-none ${BUCKET_META[bucket].chipClass}`}
        >
          {bucket}
        </span>
      </div>

      <h2 className="text-sm font-bold leading-snug text-text-primary">{issue.title}</h2>

      {/* Metadata chips */}
      <div className="flex flex-wrap items-center gap-1.5">
        {issue.kind && (
          <span className={`rounded-full border px-2 py-0.5 font-mono text-[10px] font-semibold ${kindCls}`}>
            kind:{issue.kind}
          </span>
        )}
        <span className="rounded-full border border-border bg-bg-inset px-2 py-0.5 font-mono text-[10px] text-text-secondary">
          state:{issue.canonical_state}
        </span>
        {issue.repo && (
          <span className="rounded-full border border-border bg-bg-inset px-2 py-0.5 font-mono text-[10px] text-text-secondary">
            repo:{issue.repo}
          </span>
        )}
        {(issue.unlock_count ?? 0) > 0 && (
          <span className="rounded-full border border-signal-yellow/55 bg-signal-yellow/10 px-2 py-0.5 font-mono text-[10px] font-semibold text-signal-yellow">
            unlocks {issue.unlock_count}
          </span>
        )}
        {issue.parent_key && (
          <button
            type="button"
            onClick={() => onSelectIssue(issue.parent_key!)}
            className="rounded border border-signal-purple/50 bg-bg-card px-1.5 py-0.5 font-mono text-[10.5px] text-signal-purple hover:border-signal-purple"
          >
            parent: {issue.parent_key}
          </button>
        )}
      </div>

      {/* Live tabs & PR */}
      {(issue.tabs.length > 0 || prInfo) && (
        <div className="flex flex-wrap items-center gap-1.5">
          {issue.tabs.map((t) => (
            <button
              key={`${t.server}-${t.window_id}`}
              type="button"
              onClick={() =>
                void navigate({
                  to: "/$server/$window",
                  params: { server: t.server, window: t.window_id },
                  search: {},
                })
              }
              className="inline-flex items-center gap-1.5 rounded border border-cyan-400/45 bg-bg-inset px-2 py-0.5 font-mono text-[10.5px] font-semibold text-cyan-400 hover:border-cyan-400"
            >
              <span className="h-1.5 w-1.5 rounded-full bg-current" />
              {t.server}/{t.window_id} · {t.agent_state ?? "live"}
            </button>
          ))}
          {prInfo &&
            (prHref ? (
              <a
                href={prHref}
                target="_blank"
                rel="noopener noreferrer"
                className={`inline-flex items-center rounded border px-2 py-0.5 font-mono text-[10.5px] font-semibold hover:underline ${prInfo.toneClass}`}
              >
                {prInfo.text} ↗
              </a>
            ) : (
              <span
                className={`inline-flex items-center rounded border px-2 py-0.5 font-mono text-[10.5px] font-semibold ${prInfo.toneClass}`}
              >
                {prInfo.text}
              </span>
            ))}
        </div>
      )}

      {/* Principle #7 Explainability (why + next_to_run) */}
      {hasExplanation && issue.explanation && (
        <div data-testid="inspector-explanation">
          <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
            Explainability ({detail.project.policy?.merge_mode ?? "default"})
          </div>
          <div className="flex flex-col gap-1 rounded-md border border-border bg-bg-inset px-2.5 py-2 font-mono text-[11px]">
            {issue.explanation.why && (
              <p className={`break-words ${explanationToneClass}`}>
                <span className="text-text-secondary">Why:</span> {issue.explanation.why}
              </p>
            )}
            {issue.explanation.next_to_run && (
              <p className="break-words text-text-primary">
                <span className="text-text-secondary">Next to run:</span>{" "}
                {issue.explanation.next_to_run}
              </p>
            )}
          </div>
        </div>
      )}

      {/* Bucket reason fallback / extra detail */}
      {showDistinctReason && issue.reason && (
        <div>
          <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
            Bucket Reason ({detail.project.policy?.merge_mode ?? "default"})
          </div>
          <div
            className={`rounded-md border border-border bg-bg-inset px-2.5 py-2 font-mono text-[11px] ${explanationToneClass}`}
          >
            {issue.reason}
          </div>
        </div>
      )}

      {actionError && (
        <p role="alert" className="rounded border border-signal-red/60 bg-signal-red/10 px-2.5 py-1.5 text-signal-red">
          {actionError}
        </p>
      )}

      {/* Inline Answer / Approve Composer */}
      {answerOpen && canAnswer && (
        <div
          data-testid="inspector-answer-form"
          className="flex flex-col gap-2 rounded-md border border-signal-yellow/60 bg-bg-inset p-2.5"
        >
          <div className="font-mono text-[10px] font-bold uppercase tracking-wider text-signal-yellow">
            {isGate ? "Approve Gate → Done" : "Record Answer → Done"}
          </div>
          {inlineOptions.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {inlineOptions.map((opt) => {
                const active = selectedOptLabel === opt.label;
                return (
                  <button
                    key={opt.label}
                    type="button"
                    onClick={() => setSelectedOptLabel(active ? null : opt.label)}
                    className={`rounded border px-2 py-1 font-mono text-[10.5px] transition-colors ${
                      active
                        ? "border-accent-green bg-accent-green/15 text-accent-green"
                        : "border-border bg-bg-card text-text-primary hover:border-accent"
                    }`}
                  >
                    {opt.label}
                    {opt.recommended ? " ★" : ""}
                  </button>
                );
              })}
            </div>
          )}
          <textarea
            rows={3}
            value={answerNote}
            onChange={(e) => setAnswerNote(e.target.value)}
            placeholder={
              selectedOptLabel
                ? `Optional note on "${selectedOptLabel}"…`
                : isGate
                  ? "Record approval note…"
                  : "Record ## Result markdown (writes comment + Decisions So Far + Done)…"
            }
            className={`w-full resize-y rounded border border-border bg-bg-primary px-2 py-1.5 text-xs text-text-primary ${INPUT_COARSE} ${INPUT_FOCUS}`}
          />
          <div className="flex flex-wrap gap-1.5">
            <button
              type="button"
              disabled={busy}
              onClick={handleAnswerSubmit}
              className={`${BTN} border-accent-green/60 text-accent-green`}
            >
              {busy ? "Saving…" : isGate ? "Confirm Approve → Done" : "Save Answer → Done"}
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => setAnswerOpen(false)}
              className={BTN}
            >
              Cancel
            </button>
          </div>
        </div>
      )}

      {/* Inline Gate Reject Composer */}
      {rejectOpen && canReject && (
        <div
          role="group"
          aria-label="Reject gate"
          data-testid="inspector-reject-form"
          className="flex flex-col gap-2 rounded-md border border-signal-red/60 bg-bg-inset p-2.5"
        >
          <div className="font-mono text-[10px] font-bold uppercase tracking-wider text-signal-red">
            Reject {issue.identifier} → Canceled
          </div>
          <p className="text-[11px] text-text-secondary">
            Rejecting sets this gate to <code>Canceled</code> and pauses downstream dependents
            (fail-closed).
          </p>
          <textarea
            rows={2}
            value={rejectReason}
            onChange={(e) => setRejectReason(e.target.value)}
            placeholder="Why is this gate denied?"
            className={`w-full resize-y rounded border border-border bg-bg-primary px-2 py-1.5 text-xs text-text-primary ${INPUT_COARSE} ${INPUT_FOCUS}`}
          />
          <div className="flex flex-wrap gap-1.5">
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                setRejectOpen(false);
                setRejectReason("");
              }}
              className={BTN}
            >
              Keep
            </button>
            <button
              type="button"
              disabled={busy || rejectReason.trim() === ""}
              onClick={handleRejectSubmit}
              className={`${BTN} border-signal-red/60 text-signal-red disabled:opacity-45`}
            >
              {busy ? "Rejecting…" : "Confirm Reject"}
            </button>
          </div>
        </div>
      )}

      {/* 2-step Cancel confirmation */}
      {confirmCancel && !isContainer && !isTerminal && !isGate && (
        <div
          role="group"
          aria-label="Confirm cancel"
          className="flex flex-wrap items-center gap-2 rounded-md border border-signal-red/60 bg-bg-inset p-2.5"
        >
          <span className="font-mono text-[11px] text-text-primary">
            Cancel {issue.identifier} in Linear?
          </span>
          <button
            type="button"
            disabled={busy}
            onClick={() => setConfirmCancel(false)}
            className={BTN}
          >
            Keep
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() =>
              void runMutation(() =>
                movePlanIssue(detail.project.slug_id, issue.identifier, "Canceled"),
              )
            }
            className={`${BTN} border-signal-red/60 text-signal-red`}
          >
            Cancel issue
          </button>
        </div>
      )}

      {/* Actions */}
      <div>
        <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
          Actions{" "}
          {!canAnswer && !isContainer && !isTerminal && "· Answer disabled (AI-owned)"}
        </div>
        <div className="flex flex-wrap gap-1.5">
          {canAnswer && (
            <button
              type="button"
              disabled={busy}
              onClick={handleOpenAnswer}
              className={`${BTN} border-accent-green/60 text-accent-green`}
            >
              {isGate ? "✓ Approve" : "✓ Answer"}
            </button>
          )}
          {canReject && !rejectOpen && (
            <button
              type="button"
              disabled={busy}
              data-testid="inspector-reject-btn"
              onClick={() => {
                setAnswerOpen(false);
                setConfirmCancel(false);
                setRejectOpen(true);
              }}
              className={`${BTN} border-signal-red/60 text-signal-red`}
            >
              ✕ Reject
            </button>
          )}
          {card && (
            <button
              type="button"
              onClick={() => onOpenClearQueue(issue.identifier)}
              className={`${BTN} border-signal-yellow/60 text-signal-yellow`}
            >
              ◆ Clear Queue
            </button>
          )}
          {isEscalated && (
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void runMutation(() =>
                  movePlanIssue(detail.project.slug_id, issue.identifier, "Ready"),
                )
              }
              className={`${BTN} border-signal-blue/60 text-signal-blue`}
            >
              ↺ Retry
            </button>
          )}
          {!isTerminal && (
            <button
              type="button"
              disabled={busy || (!tab && !targetServer)}
              title={
                !tab && !targetServer ? "Bind a workspace to chart in tab" : undefined
              }
              onClick={handleChart}
              className={`${BTN} border-marker-ink/60 text-marker-ink`}
            >
              {tab ? `↗ Focus ${tab.window_id}` : "◆ Chart in Tab"}
            </button>
          )}
          {!isContainer && issue.canonical_state === "Backlog" && (
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void runMutation(() =>
                  movePlanIssue(detail.project.slug_id, issue.identifier, "Ready"),
                )
              }
              className={`${BTN} border-signal-blue/60 text-signal-blue`}
            >
              ▶ Move → Ready
            </button>
          )}
          {!isContainer && issue.canonical_state === "Ready" && !isTerminal && (
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void runMutation(() =>
                  movePlanIssue(detail.project.slug_id, issue.identifier, "Backlog"),
                )
              }
              className={BTN}
            >
              ⏸ Ready → Backlog
            </button>
          )}
          {!isContainer && !isTerminal && !isGate && !confirmCancel && (
            <button
              type="button"
              disabled={busy}
              onClick={() => setConfirmCancel(true)}
              className={`${BTN} border-signal-red/55 text-signal-red`}
            >
              ✕ Cancel
            </button>
          )}
          {issueHref && (
            <a
              href={issueHref}
              target="_blank"
              rel="noopener noreferrer"
              className={BTN}
            >
              Linear ↗
            </a>
          )}
        </div>
      </div>

      {/* Sub-issues for CONTAINER */}
      {subIssues.length > 0 && (
        <div>
          <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
            Sub-Issues ({doneSubCount}/{subIssues.length} Done)
          </div>
          <div className="flex flex-col gap-1">
            {subIssues.map((sub) => {
              const subBucket = normalizeBucket(sub);
              return (
                <button
                  key={sub.identifier}
                  type="button"
                  onClick={() => onSelectIssue(sub.identifier)}
                  className="flex w-full items-center justify-between gap-2 rounded border border-border bg-bg-inset px-2 py-1 text-left font-mono text-[10.5px] text-text-primary hover:border-accent"
                >
                  <span className="min-w-0 truncate">
                    {sub.identifier} · {sub.title}
                  </span>
                  <span
                    className={`shrink-0 rounded-full border px-1.5 py-0.5 text-[9px] font-semibold leading-none ${BUCKET_META[subBucket].chipClass}`}
                  >
                    {BUCKET_META[subBucket].short}
                  </span>
                </button>
              );
            })}
          </div>
        </div>
      )}

      {/* ## Result Handoff */}
      <div>
        <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
          ## Result Handoff
        </div>
        <div className="rounded-md border border-border bg-bg-inset px-2.5 py-2 text-text-primary">
          {issue.result?.body ? (
            <Markdown source={issue.result.body} />
          ) : (
            <span className="text-text-secondary">No ## Result recorded yet</span>
          )}
        </div>
      </div>

      {/* Blocked By */}
      <div>
        <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
          Blocked By ({blockers.length})
        </div>
        <div className="flex flex-wrap gap-1">
          {blockers.length > 0 ? (
            blockers.map((b) => {
              const bBucket = normalizeBucket(b);
              const isCan = canceledSet.has(b.identifier);
              const isUnmet = unmetSet.has(b.identifier);
              return (
                <button
                  key={b.identifier}
                  type="button"
                  onClick={() => onSelectIssue(b.identifier)}
                  className={`rounded border px-1.5 py-0.5 font-mono text-[10.5px] transition-colors ${
                    isCan
                      ? "border-signal-red bg-bg-card text-signal-red"
                      : isUnmet
                        ? "border-marker-ink/60 bg-bg-card text-marker-ink"
                        : "border-border bg-bg-card text-text-primary hover:border-accent"
                  }`}
                >
                  {b.identifier} · {BUCKET_META[bBucket].short}
                </button>
              );
            })
          ) : (
            <span className="text-text-secondary">None</span>
          )}
        </div>
      </div>

      {/* Blocks */}
      <div>
        <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
          Blocks ({blocks.length})
        </div>
        <div className="flex flex-wrap gap-1">
          {blocks.length > 0 ? (
            blocks.map((b) => {
              const bBucket = normalizeBucket(b);
              return (
                <button
                  key={b.identifier}
                  type="button"
                  onClick={() => onSelectIssue(b.identifier)}
                  className="rounded border border-border bg-bg-card px-1.5 py-0.5 font-mono text-[10.5px] text-text-primary hover:border-accent"
                >
                  {b.identifier} · {BUCKET_META[bBucket].short}
                </button>
              );
            })
          ) : (
            <span className="text-text-secondary">Leaf</span>
          )}
        </div>
      </div>

      {/* Description */}
      <div>
        <div className="mb-1 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
          Description
        </div>
        <div className="rounded-md border border-border bg-bg-inset px-2.5 py-2 text-text-secondary">
          {issue.description ? (
            <Markdown source={issue.description} />
          ) : (
            <span>No description</span>
          )}
        </div>
      </div>
    </div>
  );
}
