import { useEffect, useMemo, useRef, useState } from "react";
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
import { ArtifactPreviewModal } from "./artifact-preview-modal";
import { BUCKET_META, describePRPill, KIND_BADGE_CLASS, normalizeBucket } from "./plan-buckets";
import { StuckPaneTail } from "./stuck-pane-tail";

const BTN = `${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] px-2.5 text-[11px]`;
const CHIP =
  "min-h-[28px] coarse:min-h-[36px] rounded border px-2 py-1 font-mono text-[10.5px] transition-colors";
const MENU_ITEM =
  "flex w-full min-h-[28px] coarse:min-h-[36px] items-center justify-start gap-1.5 rounded px-2 py-1 text-left font-mono text-[11px] transition-colors hover:bg-bg-well";

export function IssueInspector({
  detail,
  issue,
  onSelectIssue,
  onOpenClearQueue,
  onMutated,
  onDiscussWithOperator,
  onPreviewArtifact,
}: {
  detail: PlanDetail;
  issue: PlanIssue;
  onSelectIssue: (key: string) => void;
  onOpenClearQueue: (focusKey?: string) => void;
  onMutated?: () => void;
  onDiscussWithOperator?: (issue: PlanIssue, prompt: string) => void;
  onPreviewArtifact?: (artifact: PlanArtifact) => void;
}) {
  const navigate = useNavigate();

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
  const isHitlActionable = bucket === "HITL_ACTIONABLE";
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

  const [answerOpen, setAnswerOpen] = useState(() => canAnswer && isHitlActionable);
  const [selectedOptLabel, setSelectedOptLabel] = useState<string | null>(() =>
    canAnswer && isHitlActionable && isGate && inlineOptions.length > 0
      ? inlineOptions[0].label
      : null,
  );
  const [answerNote, setAnswerNote] = useState("");
  const [rejectOpen, setRejectOpen] = useState(false);
  const [rejectReason, setRejectReason] = useState("");
  const [confirmCancel, setConfirmCancel] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const [localPreviewArtifact, setLocalPreviewArtifact] = useState<PlanArtifact | null>(null);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const moreRef = useRef<HTMLDivElement>(null);
  const prevIssueIdRef = useRef(issue.identifier);
  useOccludes("transient", moreOpen);

  // Reset per-issue transient composer state only when switching to another
  // issue — never on initial mount, where useState already initialized the
  // composer and a delayed passive effect would wipe early user input.
  useEffect(() => {
    if (prevIssueIdRef.current === issue.identifier) return;
    prevIssueIdRef.current = issue.identifier;
    const autoOpen = canAnswer && bucket === "HITL_ACTIONABLE";
    setAnswerOpen(autoOpen);
    setSelectedOptLabel(
      autoOpen && isGate && inlineOptions.length > 0 ? inlineOptions[0].label : null,
    );
    setAnswerNote("");
    setRejectOpen(false);
    setRejectReason("");
    setConfirmCancel(false);
    setMoreOpen(false);
    setLocalPreviewArtifact(null);
    setActionError(null);
    // Reset only when switching to another issue.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [issue.identifier]);

  // Dismiss `⋯ More actions` popover on Escape or outside pointer press.
  useEffect(() => {
    if (!moreOpen) return;
    function onPointerDown(e: PointerEvent) {
      if (moreRef.current && e.target instanceof Node && !moreRef.current.contains(e.target)) {
        setMoreOpen(false);
      }
    }
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setMoreOpen(false);
      }
    }
    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, [moreOpen]);

  const tab = issue.tabs[0];
  const paneTailTabs = useMemo(
    () =>
      card?.type === "stuck_agent" || isEscalated
        ? issue.tabs.filter((t) => Boolean(t.pane_tail))
        : [],
    [card?.type, isEscalated, issue.tabs],
  );
  const prInfo = describePRPill(issue.pr);
  const prHref = issue.pr ? safeHttpUrl(issue.pr.url) : null;
  const issueHref = safeHttpUrl(issue.url);
  const targetServer = detail.workspaces[0];

  const artifacts = useMemo(
    () => extractIssueArtifacts(detail, issue, card),
    [detail, issue, card],
  );

  const openPreview = (artifact: PlanArtifact) => {
    if (onPreviewArtifact) {
      onPreviewArtifact(artifact);
      return;
    }
    setLocalPreviewArtifact(artifact);
  };

  const runMutation = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setActionError(null);
    try {
      await fn();
      setAnswerOpen(false);
      setAnswerNote("");
      setRejectOpen(false);
      setRejectReason("");
      setConfirmCancel(false);
      setMoreOpen(false);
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
    setMoreOpen(false);
    setAnswerOpen(true);
    if (isGate && selectedOptLabel === null && inlineOptions.length > 0) {
      setSelectedOptLabel(inlineOptions[0].label);
    }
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

  const handleFocusTab = (targetTab: PlanTabAddressInput) => {
    void navigate(resolvePlanTabNavigation(targetTab));
  };

  const handleChart = () => {
    if (tab) {
      handleFocusTab(tab);
      return;
    }
    if (!targetServer) {
      setActionError("Bind a workspace to chart in tab — Discuss with Operator works now.");
      return;
    }
    void (async () => {
      setBusy(true);
      setActionError(null);
      try {
        const res = await chartPlanIssue(detail.project.slug_id, issue.identifier, {
          server: targetServer,
        });
        handleFocusTab(res);
      } catch (err: unknown) {
        setActionError(err instanceof Error ? err.message : String(err));
      } finally {
        setBusy(false);
      }
    })();
  };

  const handleDiscuss = () => {
    const prompt = buildDiscussPrompt(detail, issue);
    if (onDiscussWithOperator) {
      onDiscussWithOperator(issue, prompt);
      return;
    }
    requestQuakeTerminal({
      action: "open",
      draft: prompt,
    });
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

  const canMoveReady = !isContainer && issue.canonical_state === "Backlog";
  const canMoveBacklog = !isContainer && issue.canonical_state === "Ready" && !isTerminal;
  const canCancelIssue = !isContainer && !isTerminal && !isGate;
  const hasMoreItems =
    canMoveReady || canMoveBacklog || Boolean(card) || Boolean(issueHref) || canCancelIssue;
  const isUnboundNoTab = !tab && !targetServer;

  const renderArtifactButtons = () => {
    if (artifacts.length === 0) return null;
    if (artifacts.length === 1) {
      const art = artifacts[0];
      return (
        <button
          type="button"
          data-testid="inspector-preview-artifact-btn"
          title={art.displayPath}
          onClick={() => openPreview(art)}
          className={`${BTN} border-signal-blue/60 text-signal-blue`}
        >
          ↗ Preview Artifact
        </button>
      );
    }
    return (
      <div className="flex flex-wrap gap-1.5">
        {artifacts.map((art) => (
          <button
            key={art.previewUrl}
            type="button"
            title={art.displayPath}
            onClick={() => openPreview(art)}
            className={`${BTN} border-signal-blue/60 text-signal-blue`}
          >
            ↗ Preview {art.label}
          </button>
        ))}
      </div>
    );
  };

  return (
    <div className="flex min-w-0 flex-col gap-3 text-xs">
      {localPreviewArtifact && (
        <ArtifactPreviewModal
          artifact={localPreviewArtifact}
          onClose={() => setLocalPreviewArtifact(null)}
        />
      )}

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
              key={`${t.workspace ?? t.server}-${t.tab_id ?? t.window_id}-${t.surface_id ?? ""}`}
              type="button"
              onClick={() => handleFocusTab(t)}
              className="inline-flex min-h-[28px] coarse:min-h-[36px] items-center gap-1.5 rounded border border-cyan-400/45 bg-bg-inset px-2 py-0.5 font-mono text-[10.5px] font-semibold text-cyan-400 hover:border-cyan-400"
            >
              <span className="h-1.5 w-1.5 rounded-full bg-current" />
              {t.workspace ?? t.server}/{formatPlanTabLabel(t)} · {t.agent_state ?? "live"}
            </button>
          ))}
          {prInfo &&
            (prHref ? (
              <a
                href={prHref}
                target="_blank"
                rel="noopener noreferrer"
                className={`inline-flex min-h-[28px] coarse:min-h-[36px] items-center rounded border px-2 py-0.5 font-mono text-[10.5px] font-semibold hover:underline ${prInfo.toneClass}`}
              >
                {prInfo.text} ↗
              </a>
            ) : (
              <span
                className={`inline-flex min-h-[28px] coarse:min-h-[36px] items-center rounded border px-2 py-0.5 font-mono text-[10.5px] font-semibold ${prInfo.toneClass}`}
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

      {/* Escalated / stuck_agent pane tail & retry */}
      {(paneTailTabs.length > 0 || isEscalated) && (
        <div data-testid="inspector-escalated-section" className="flex flex-col gap-2">
          {paneTailTabs.map((t) => (
            <StuckPaneTail
              key={`${t.server}-${t.window_id}`}
              tab={t}
              onFocusTab={handleFocusTab}
            />
          ))}
          {isEscalated && (
            <div className="flex flex-wrap gap-1.5">
              {tab && paneTailTabs.length === 0 && (
                <button
                  type="button"
                  onClick={() => handleFocusTab(tab)}
                  className={`${BTN} border-signal-blue/60 text-signal-blue`}
                >
                  ↗ Focus {tab.workspace ?? tab.server}/{formatPlanTabLabel(tab)}
                </button>
              )}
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
                ↺ Retry → Ready
              </button>
            </div>
          )}
        </div>
      )}

      {/* Path 1: Decide now (inline composer or single non-duplicate trigger) */}
      {canAnswer && !rejectOpen && (
        answerOpen ? (
          <div
            data-testid="inspector-answer-form"
            className="flex flex-col gap-2 rounded-md border border-signal-yellow/60 bg-bg-inset p-2.5"
          >
            <div className="flex flex-wrap items-center justify-between gap-1.5">
              <span className="font-mono text-[10px] font-bold uppercase tracking-wider text-signal-yellow">
                {isGate
                  ? artifacts.length > 0
                    ? "REVIEW ARTIFACT & DECIDE"
                    : "REVIEW & DECIDE"
                  : "DECIDE NOW · FINALIZE INLINE"}
              </span>
              {renderArtifactButtons()}
            </div>

            {(inlineOptions.length > 0 || !isGate) && (
              <div className="flex flex-wrap gap-1">
                {inlineOptions.map((opt) => {
                  const active = selectedOptLabel === opt.label;
                  return (
                    <button
                      key={opt.label}
                      type="button"
                      aria-pressed={active}
                      onClick={() => setSelectedOptLabel(active ? null : opt.label)}
                      className={`${CHIP} ${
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
                <button
                  type="button"
                  aria-pressed={selectedOptLabel === null}
                  onClick={() => setSelectedOptLabel(null)}
                  className={`${CHIP} ${
                    selectedOptLabel === null
                      ? "border-accent-green bg-accent-green/15 text-accent-green"
                      : "border-border bg-bg-card text-text-primary hover:border-accent"
                  }`}
                >
                  Custom answer
                </button>
              </div>
            )}

            <textarea
              rows={3}
              value={answerNote}
              onChange={(e) => setAnswerNote(e.target.value)}
              placeholder={
                selectedOptLabel
                  ? `Optional note on "${selectedOptLabel}"…`
                  : "Custom answer or rationale (no chip required)…"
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
                {busy
                  ? "Saving…"
                  : isGate
                    ? "✓ Approve Gate → Done"
                    : "✓ Finalize Decision → Done"}
              </button>
              {isGate && canReject && (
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
                  ✕ Reject → Canceled
                </button>
              )}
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
        ) : (
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              disabled={busy}
              data-testid="inspector-decide-trigger"
              onClick={handleOpenAnswer}
              className={`${BTN} border-accent-green/60 text-accent-green`}
            >
              {isGate ? "✓ Approve Gate" : "✓ Decide now"}
            </button>
            {canReject && (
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
                ✕ Reject → Canceled
              </button>
            )}
            {renderArtifactButtons()}
          </div>
        )
      )}

      {/* Non-answerable card that still allows reject */}
      {!canAnswer && canReject && !rejectOpen && (
        <div className="flex flex-wrap items-center gap-1.5">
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
            ✕ Reject → Canceled
          </button>
          {renderArtifactButtons()}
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
          <div className="flex flex-wrap items-center justify-between gap-1.5">
            <span className="font-mono text-[10px] font-bold uppercase tracking-wider text-signal-red">
              Reject {issue.identifier} → Canceled
            </span>
            {renderArtifactButtons()}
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
                if (canAnswer && isHitlActionable) {
                  setAnswerOpen(true);
                }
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
      {confirmCancel && canCancelIssue && (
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

      {/* Path 2: Discuss first (never closes the issue) */}
      {!isTerminal && (
        <div data-testid="inspector-discuss-section" className="flex flex-col gap-1.5">
          <div className="font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary">
            DISCUSS FIRST · DOES NOT CLOSE ISSUE
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              disabled={busy}
              onClick={handleDiscuss}
              className={`${BTN} border-signal-blue/60 text-signal-blue`}
            >
              Discuss with Operator
            </button>
            <button
              type="button"
              disabled={busy || isUnboundNoTab}
              onClick={handleChart}
              className={`${BTN} border-marker-ink/60 text-marker-ink`}
            >
              {tab ? `↗ Focus ${formatPlanTabLabel(tab)}` : "◆ Chart in Tab"}
            </button>
          </div>
          {isUnboundNoTab && (
            <p
              data-testid="inspector-unbound-chart-hint"
              className="font-mono text-[10.5px] text-text-secondary"
            >
              Bind a workspace to chart in tab — Discuss with Operator works now.
            </p>
          )}
        </div>
      )}

      {/* Quiet Utility Footer & ⋯ More actions overflow */}
      {(card || issueHref || hasMoreItems) && (
        <div
          ref={moreRef}
          data-testid="inspector-utility-footer"
          className="relative flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2"
        >
          <div className="flex flex-wrap items-center gap-2 font-mono text-[10.5px] text-text-secondary">
            {issueHref && (
              <a
                href={issueHref}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex min-h-[28px] coarse:min-h-[36px] items-center hover:text-text-primary hover:underline"
              >
                Linear ↗
              </a>
            )}
            {card && (
              <button
                type="button"
                onClick={() => onOpenClearQueue(issue.identifier)}
                className="inline-flex min-h-[28px] coarse:min-h-[36px] items-center text-signal-yellow hover:underline"
              >
                Clear Queue
              </button>
            )}
          </div>

          {hasMoreItems && (
            <button
              type="button"
              aria-haspopup="menu"
              aria-expanded={moreOpen}
              data-testid="inspector-more-actions-btn"
              onClick={() => setMoreOpen((v) => !v)}
              className={BTN}
            >
              ⋯ More actions
            </button>
          )}

          {moreOpen && (
            <div
              role="menu"
              aria-label="More issue actions"
              data-testid="inspector-more-menu"
              className="absolute bottom-full right-0 z-20 mb-1 flex w-52 max-w-[calc(100vw-2rem)] flex-col gap-0.5 rounded-md border border-accent-green/60 bg-bg-card p-1.5 shadow-xl"
            >
              {canMoveReady && (
                <button
                  type="button"
                  role="menuitem"
                  disabled={busy}
                  onClick={() => {
                    setMoreOpen(false);
                    void runMutation(() =>
                      movePlanIssue(detail.project.slug_id, issue.identifier, "Ready"),
                    );
                  }}
                  className={`${MENU_ITEM} text-signal-blue`}
                >
                  ▶ Move → Ready
                </button>
              )}
              {canMoveBacklog && (
                <button
                  type="button"
                  role="menuitem"
                  disabled={busy}
                  onClick={() => {
                    setMoreOpen(false);
                    void runMutation(() =>
                      movePlanIssue(detail.project.slug_id, issue.identifier, "Backlog"),
                    );
                  }}
                  className={`${MENU_ITEM} text-text-primary`}
                >
                  ⏸ Ready → Backlog
                </button>
              )}
              {card && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMoreOpen(false);
                    onOpenClearQueue(issue.identifier);
                  }}
                  className={`${MENU_ITEM} text-signal-yellow`}
                >
                  ◆ Open Clear Queue
                </button>
              )}
              {issueHref && (
                <a
                  role="menuitem"
                  href={issueHref}
                  target="_blank"
                  rel="noopener noreferrer"
                  onClick={() => setMoreOpen(false)}
                  className={`${MENU_ITEM} text-text-primary`}
                >
                  ↗ Open in Linear
                </a>
              )}
              {canCancelIssue && (
                <button
                  type="button"
                  role="menuitem"
                  disabled={busy}
                  onClick={() => {
                    setMoreOpen(false);
                    setAnswerOpen(false);
                    setRejectOpen(false);
                    setConfirmCancel(true);
                  }}
                  className={`${MENU_ITEM} text-signal-red`}
                >
                  ✕ Cancel issue…
                </button>
              )}
            </div>
          )}
        </div>
      )}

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
                  className="flex w-full min-h-[28px] coarse:min-h-[36px] items-center justify-between gap-2 rounded border border-border bg-bg-inset px-2 py-1 text-left font-mono text-[10.5px] text-text-primary hover:border-accent"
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
                  className={`min-h-[26px] coarse:min-h-[36px] rounded border px-1.5 py-0.5 font-mono text-[10.5px] transition-colors ${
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
                  className="min-h-[26px] coarse:min-h-[36px] rounded border border-border bg-bg-card px-1.5 py-0.5 font-mono text-[10.5px] text-text-primary hover:border-accent"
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
