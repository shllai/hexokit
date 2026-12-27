import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  ApiError,
  bindPlan,
  DAEMON_SERVER,
  startOperator,
  type PlanDetail,
} from "@/api/client";
import { controlClass } from "@/components/control";
import { CronConsole } from "@/components/cron-console";
import { CronStaleBanner } from "@/components/cron-stale-banner";
import { OperatorActivity } from "@/components/operator-activity";
import { OperatorContextChip } from "@/components/operator-context-chip";
import { OperatorStateGlyph } from "@/components/operator-state-glyph";
import { TerminalClient } from "@/components/terminal-client";
import { QuakeSegments, type QuakeSegment } from "@/components/terminal-activity-tabs";
import { Tip, TipGroup } from "@/components/tip";
import { useOptionalToast } from "@/components/toast";
import { WatchedTasks } from "@/components/watched-tasks";
import { useOptionalNewSheet } from "@/contexts/new-sheet-context";
import { useSessionContext } from "@/contexts/session-context";
import {
  classifyComposeEnter,
  composeInsertKeycap,
  composeInsertPill,
  composeSubmitPill,
} from "@/lib/compose-keys";
import { setComposeText } from "@/lib/compose-draft-store";
import {
  attachOperatorFiles,
  findOperatorWindow,
  insertOperatorMessage,
  resolveHostOperatorTarget,
  sendOperatorBareEnter,
  sendOperatorMessage,
  setOperatorComposeText,
  useOperatorCompose,
} from "@/lib/quake-terminal";
import { useTextareaAutogrow } from "@/lib/textarea-autogrow";
import { entryKey } from "@/store/window-store";

const NO_HOST_OPERATOR_HINT = "no host operator running — run xk operator";

export function PlanOperatorPane({
  detail,
  compact = false,
  focusSignal = 0,
  pendingDraft = null,
  onClearPendingDraft,
  onMutated,
}: {
  detail: PlanDetail;
  compact?: boolean;
  focusSignal?: number;
  pendingDraft?: string | null;
  onClearPendingDraft?: () => void;
  onMutated?: () => void;
}) {
  const navigate = useNavigate();
  const toast = useOptionalToast();
  const newSheet = useOptionalNewSheet();
  const { servers, sessionsByServer, attachServer } = useSessionContext();

  useEffect(() => {
    attachServer(DAEMON_SERVER);
  }, [attachServer]);

  const { server, target } = useMemo(
    () => resolveHostOperatorTarget(sessionsByServer),
    [sessionsByServer],
  );

  const [segment, setSegment] = useState<QuakeSegment>("terminal");
  const primaryWorkspace = useMemo(
    () => detail.workspaces.find((ws) => ws && ws !== DAEMON_SERVER) ?? null,
    [detail.workspaces],
  );
  const [userScopeChoice, setUserScopeChoice] = useState<"current" | "all" | null>(null);
  useEffect(() => {
    setUserScopeChoice(null);
  }, [primaryWorkspace]);
  const effectiveScope: "current" | "all" = primaryWorkspace
    ? (userScopeChoice ?? "current")
    : "all";
  const scopeServer = effectiveScope === "current" && primaryWorkspace ? primaryWorkspace : "all";

  const [bindPickerOpen, setBindPickerOpen] = useState(false);
  const [bindingWs, setBindingWs] = useState<string | null>(null);

  const [startPending, setStartPending] = useState(false);
  const [startError, setStartError] = useState<string | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const terminalFocusRef = useRef<(() => void) | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const compose = useOperatorCompose(server, target);
  useTextareaAutogrow(textareaRef, compose.text);

  // Clear pending/error as soon as rk-daemon's Host Operator window resolves.
  useEffect(() => {
    if (target) {
      setStartPending(false);
      setStartError(null);
    }
  }, [target]);

  // Apply deferred Discuss draft once the Host Operator window resolves.
  useEffect(() => {
    if (pendingDraft == null || !target) return;
    setComposeText(entryKey(server, target.window.windowId), pendingDraft);
    onClearPendingDraft?.();
  }, [pendingDraft, target, server, onClearPendingDraft]);

  // Focus compose textarea on Discuss handoff or explicit focus signal.
  useEffect(() => {
    if (focusSignal === 0) return;
    const el = textareaRef.current;
    if (!el) return;
    el.focus();
    const len = el.value.length;
    el.setSelectionRange(len, len);
  }, [focusSignal, target]);

  const liveWorkspaces = useMemo(
    () => servers.filter((s) => s.name !== DAEMON_SERVER),
    [servers],
  );

  async function handleBindWorkspace(workspace: string) {
    if (bindingWs !== null) return;
    setBindingWs(workspace);
    try {
      const res = await bindPlan(detail.project.slug_id, workspace);
      toast?.addToast(
        `Bound ${res.name || detail.project.name || detail.project.slug_id} to ${workspace}`,
        "info",
      );
      setBindPickerOpen(false);
      onMutated?.();
    } catch (err: unknown) {
      toast?.addToast(
        err instanceof Error && err.message ? err.message : "Failed to bind plan",
        "error",
      );
    } finally {
      setBindingWs(null);
    }
  }

  function handleCreateWorkspaceForPlan() {
    setBindPickerOpen(false);
    newSheet?.openNewSheet({
      level: "workspace",
      bindPlanSlug: detail.project.slug_id,
    });
  }

  function handleStartOperator() {
    if (startPending) return;
    setStartPending(true);
    setStartError(null);
    startOperator(primaryWorkspace ?? DAEMON_SERVER).catch((err: unknown) => {
      if (err instanceof ApiError && err.code === "operator_exists") return;
      if (findOperatorWindow(sessionsByServer.get(DAEMON_SERVER) ?? [])) return;
      setStartPending(false);
      setStartError(err instanceof Error ? err.message : "Operator start failed");
    });
  }

  const noOperator = target === undefined;
  const composerEmpty = compose.text.trim() === "";
  const canInsert = !noOperator && !composerEmpty && !compose.sending;
  const canSubmit = !noOperator && !compose.sending && (!composerEmpty || segment === "terminal");
  const preventFocusSteal = (e: React.MouseEvent) => e.preventDefault();

  const onKeyDown = (e: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    if (noOperator) return;
    const action = classifyComposeEnter(
      {
        key: e.key,
        shiftKey: e.shiftKey,
        metaKey: e.metaKey,
        ctrlKey: e.ctrlKey,
        altKey: e.altKey,
        isComposing: e.nativeEvent.isComposing,
      },
      "quake",
    );
    if (action === "default") return;
    e.preventDefault();
    e.stopPropagation();
    const value = e.currentTarget.value;
    const empty = value.trim() === "";
    if (action === "submit") {
      if (empty) {
        if (segment === "terminal") void sendOperatorBareEnter(server, target);
        return;
      }
      void sendOperatorMessage(server, target, value);
      return;
    }
    if (empty) return;
    void insertOperatorMessage(server, target, value);
  };

  const agentState = target?.window.agentState;
  const isUnbound = detail.workspaces.length === 0;

  return (
    <div
      data-testid="plan-operator-pane"
      onPasteCapture={(e) => {
        const files = Array.from(e.clipboardData?.files ?? []);
        if (files.length === 0) return;
        e.preventDefault();
        void attachOperatorFiles(server, target, files);
      }}
      onDragOver={(e) => e.preventDefault()}
      onDrop={(e) => {
        e.preventDefault();
        const files = Array.from(e.dataTransfer?.files ?? []);
        if (files.length === 0) return;
        void attachOperatorFiles(server, target, files);
      }}
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-bg-primary"
    >
      {/* Pane header */}
      <div
        data-testid="plan-operator-header"
        className={`flex flex-wrap items-center justify-between gap-2 border-b border-border bg-bg-chrome font-mono text-xs shrink-0 ${
          compact ? "px-2.5 py-1.5" : "px-3 py-1.5"
        }`}
      >
        <div className="flex min-w-0 items-center gap-2">
          <OperatorStateGlyph agentState={agentState} dotTestId="plan-operator-state-dot" />
          <span className="font-semibold text-text-primary truncate">
            Host Operator ({DAEMON_SERVER})
          </span>
          <span
            data-testid="plan-operator-scope"
            className="truncate rounded border border-border bg-bg-inset px-1.5 py-0.5 text-[10.5px] text-text-secondary"
          >
            scoped: {detail.project.name} · {primaryWorkspace ?? `unbound (${DAEMON_SERVER})`}
          </span>
        </div>
        <QuakeSegments value={segment} onChange={setSegment} className="" />
      </div>

      {/* Unbound Wave 0 informational banner */}
      {isUnbound && (
        <div
          data-testid="plan-operator-unbound-banner"
          className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-accent/8 px-3 py-2 text-xs font-mono shrink-0"
        >
          <span className="min-w-0 flex-1 text-text-secondary">
            Unbound plan mode: Host Operator runs on <code>{DAEMON_SERVER}</code> — brainstorm Wave 0
            decisions now and bind a workspace whenever Wave 1 is ready.
          </span>
          <div className="relative shrink-0">
            <button
              type="button"
              data-testid="plan-operator-bind-workspace"
              aria-expanded={bindPickerOpen}
              onClick={() => setBindPickerOpen((v) => !v)}
              className={`${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] px-2.5 text-[11px]`}
            >
              Bind workspace
            </button>
            {bindPickerOpen && (
              <div
                data-testid="plan-operator-bind-menu"
                className="absolute right-0 top-full z-20 mt-1 min-w-[180px] rounded border border-border bg-bg-card p-1 shadow-lg"
              >
                {liveWorkspaces.map((ws) => (
                  <button
                    key={ws.name}
                    type="button"
                    disabled={bindingWs !== null}
                    onClick={() => void handleBindWorkspace(ws.name)}
                    className="flex w-full items-center justify-between rounded px-2 py-1 text-left text-xs text-text-primary hover:bg-bg-well coarse:min-h-[36px]"
                  >
                    <span className="truncate">{ws.name}</span>
                    {bindingWs === ws.name && (
                      <span className="text-[10px] text-text-secondary">…</span>
                    )}
                  </button>
                ))}
                {newSheet && (
                  <button
                    type="button"
                    onClick={handleCreateWorkspaceForPlan}
                    className="flex w-full items-center rounded px-2 py-1 text-left text-xs text-accent-green hover:bg-bg-well coarse:min-h-[36px]"
                  >
                    + New workspace…
                  </button>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {/* Scope toggle on non-terminal segments */}
      {segment !== "terminal" && (
        <div
          data-testid="quake-scope-filter"
          role="group"
          aria-label="Scope filter"
          className="flex items-center gap-1 border-b border-border px-3 py-1 text-xs shrink-0"
        >
          <button
            type="button"
            disabled={!primaryWorkspace}
            aria-pressed={effectiveScope === "current"}
            data-testid="quake-scope-current"
            onClick={() => setUserScopeChoice("current")}
            className={controlClass({
              variant: "toggle",
              base: "rounded border px-2 py-0.5 text-[11px] font-mono coarse:min-h-[36px] disabled:opacity-40 disabled:cursor-not-allowed",
              pressed: effectiveScope === "current",
            })}
          >
            {primaryWorkspace ? `Current workspace (${primaryWorkspace})` : "Current workspace"}
          </button>
          <button
            type="button"
            aria-pressed={effectiveScope === "all"}
            data-testid="quake-scope-all"
            onClick={() => setUserScopeChoice("all")}
            className={controlClass({
              variant: "toggle",
              base: "rounded border px-2 py-0.5 text-[11px] font-mono coarse:min-h-[36px]",
              pressed: effectiveScope === "all",
            })}
          >
            All
          </button>
        </div>
      )}

      {/* Segment body */}
      {segment !== "terminal" ? (
        segment === "tasks" ? (
          <WatchedTasks
            server={scopeServer}
            sessions={scopeServer === "all" ? [] : (sessionsByServer.get(scopeServer) ?? [])}
            sessionsByServer={sessionsByServer}
            hasHostOperator={target !== undefined}
            onNavigate={(windowId, rowServer) => {
              const destServer = rowServer ?? primaryWorkspace ?? DAEMON_SERVER;
              void navigate({
                to: "/$server/$window",
                params: { server: destServer, window: windowId },
                search: {},
              });
            }}
            dense={compact}
          />
        ) : segment === "activity" ? (
          <>
            <CronStaleBanner server={scopeServer} />
            <OperatorActivity server={scopeServer} />
          </>
        ) : (
          <CronConsole
            server={scopeServer}
            defaultCreateServer={primaryWorkspace ?? undefined}
            inline
          />
        )
      ) : target ? (
        <div className="flex-1 min-h-0 flex flex-col px-2 py-1">
          <TerminalClient
            key={`${DAEMON_SERVER}:${target.window.windowId}`}
            sessionName={target.sessionName}
            windowId={target.window.windowId}
            server={DAEMON_SERVER}
            wsRef={wsRef}
            focusRef={terminalFocusRef}
            registerFocus={false}
          />
        </div>
      ) : (
        <div
          data-testid="plan-operator-empty"
          className="flex-1 min-h-0 flex flex-col items-center justify-center gap-2 px-4 text-xs"
        >
          <ControlStartButton
            pending={startPending}
            onClick={handleStartOperator}
          />
          <span className="text-text-secondary">{NO_HOST_OPERATOR_HINT}</span>
          {startError && (
            <span role="alert" data-testid="plan-operator-start-error" className="text-signal-red">
              {startError}
            </span>
          )}
        </div>
      )}

      {/* Docked compose bar sharing the singleton Host Operator draft seam */}
      <div
        data-testid="plan-operator-compose"
        className="border-t border-border bg-bg-chrome/50 shrink-0 flex flex-col"
      >
        {(compose.error || compose.sending || compose.uploading) && (
          <div className="flex items-center gap-2 px-3 py-1 text-xs">
            {compose.error ? (
              <span role="alert" data-testid="plan-operator-compose-error" className="text-signal-red">
                {compose.error}
              </span>
            ) : (
              <span data-testid="plan-operator-compose-status" className="text-text-secondary">
                {compose.sending ? "sending…" : "uploading…"}
              </span>
            )}
          </div>
        )}
        <div className="flex flex-wrap items-center gap-2 px-2.5 py-1 text-xs">
          <span className="flex shrink-0 items-center gap-1 text-text-secondary">
            <OperatorStateGlyph agentState={agentState} />
            → operator
          </span>
          <OperatorContextChip server={server} compact={compact} showRestore />
          {!compact && (
            <span className="ml-auto shrink-0 text-right text-[10px] text-text-secondary">
              {`Enter sends · ⇧Enter newline · ${composeInsertKeycap()} inserts`}
            </span>
          )}
        </div>
        <textarea
          ref={textareaRef}
          data-testid="plan-operator-compose-input"
          aria-label="Ask the Host Operator about this plan"
          rows={1}
          placeholder={noOperator ? "Start the host operator to compose…" : "Message Host Operator…"}
          readOnly={noOperator}
          value={compose.text}
          onChange={(e) => setOperatorComposeText(server, target, e.target.value)}
          onKeyDown={onKeyDown}
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="off"
          spellCheck={false}
          className="mx-2.5 mb-1.5 resize-none rounded border border-border bg-bg-card px-2 py-1.5 font-mono text-xs text-text-primary placeholder:text-text-secondary outline-none focus:border-accent-green"
        />
        <TipGroup>
          <div className="flex items-center justify-end gap-1.5 px-2.5 pb-2">
            {!compact && (
              <Tip label="Append to terminal without sending" kbd={composeInsertKeycap()} placement="top">
                <button
                  type="button"
                  aria-label="Insert without sending"
                  disabled={!canInsert}
                  onMouseDown={preventFocusSteal}
                  onClick={() => void insertOperatorMessage(server, target, compose.text)}
                  data-testid="plan-operator-compose-insert"
                  className="rk-glint inline-flex shrink-0 items-center gap-1 rounded border border-transparent px-2 py-1 text-xs text-text-secondary transition-colors hover:border-border disabled:opacity-40 disabled:cursor-not-allowed"
                >
                  <span>Insert</span>
                  <kbd
                    aria-hidden="true"
                    className="rounded border border-border px-1 text-[10px] leading-4 text-text-secondary"
                  >
                    {composeInsertPill()}
                  </kbd>
                </button>
              </Tip>
            )}
            <Tip label="Append to terminal and send" kbd="Enter" placement="top">
              <button
                type="button"
                aria-label="Send message"
                disabled={!canSubmit}
                onMouseDown={preventFocusSteal}
                onClick={() => {
                  if (composerEmpty) {
                    if (segment === "terminal") void sendOperatorBareEnter(server, target);
                    return;
                  }
                  void sendOperatorMessage(server, target, compose.text);
                }}
                data-testid="plan-operator-compose-send"
                className={controlClass({
                  variant: "toggle",
                  base: "rk-glint inline-flex shrink-0 items-center gap-1 rounded border px-2.5 py-1 text-xs coarse:min-h-[36px] transition-colors disabled:opacity-40 disabled:cursor-not-allowed",
                  pressed: !composerEmpty,
                })}
              >
                <span>{compose.sending ? "Sending…" : "Send"}</span>
                {!compose.sending && !compact && (
                  <kbd
                    aria-hidden="true"
                    className="rounded border border-current/25 px-1 text-[10px] leading-4 opacity-80"
                  >
                    {composeSubmitPill()}
                  </kbd>
                )}
              </button>
            </Tip>
          </div>
        </TipGroup>
      </div>
    </div>
  );
}

function ControlStartButton({
  pending,
  onClick,
}: {
  pending: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      data-testid="plan-operator-start"
      disabled={pending}
      aria-busy={pending}
      onClick={onClick}
      className={`${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] px-3 text-xs`}
    >
      {pending ? "starting…" : "Start operator"}
    </button>
  );
}
