import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  ApiError,
  bindPlan,
  DAEMON_SERVER,
  startOperator,
  type PlanDetail,
} from "@/api/client";
import { fetchGridHost } from "@/api/grid-client";
import { Control, controlClass } from "@/components/control";
import { CronConsole } from "@/components/cron-console";
import { CronStaleBanner } from "@/components/cron-stale-banner";
import { OperatorActivity } from "@/components/operator-activity";
import { OperatorStateGlyph } from "@/components/operator-state-glyph";
import { QuakeCompose, QuakeScopeFilter } from "@/components/quake-terminal";
import { TerminalClient } from "@/components/terminal-client";
import { QuakeSegments, type QuakeSegment } from "@/components/terminal-activity-tabs";
import { useOptionalToast } from "@/components/toast";
import { WatchedTasks } from "@/components/watched-tasks";
import { useOptionalGridWorkspace } from "@/contexts/grid-workspace-context";
import { useOptionalNewSheet } from "@/contexts/new-sheet-context";
import { useSessionContext } from "@/contexts/session-context";
import { setComposeText } from "@/lib/compose-draft-store";
import { resolvePlanTabNavigation } from "@/lib/plan-address";
import {
  attachOperatorFiles,
  findOperatorWindow,
  resolveHostOperatorTarget,
} from "@/lib/quake-terminal";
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
  const gridWorkspace = useOptionalGridWorkspace();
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

  useEffect(() => {
    if (segment === "terminal" || scopeServer !== "all") return;
    for (const s of servers) attachServer(s.name);
  }, [segment, scopeServer, servers, attachServer]);

  const [bindPickerOpen, setBindPickerOpen] = useState(false);
  const [bindingWs, setBindingWs] = useState<string | null>(null);
  const [fetchedGridWorkspaces, setFetchedGridWorkspaces] = useState<string[]>([]);

  const isUnbound = detail.workspaces.length === 0;
  useEffect(() => {
    if (!isUnbound || gridWorkspace?.hostData) return;
    let cancelled = false;
    fetchGridHost()
      .then((host) => {
        if (cancelled) return;
        const slugs = (host?.workspaces ?? [])
          .filter((ws) => !ws.protected && ws.slug !== DAEMON_SERVER && ws.slug !== "_operator")
          .map((ws) => ws.slug);
        setFetchedGridWorkspaces(slugs);
      })
      .catch(() => {
        // Legacy tmux-only / mocked environments may not serve /api/grid/host.
      });
    return () => {
      cancelled = true;
    };
  }, [isUnbound, gridWorkspace?.hostData]);

  const [startPending, setStartPending] = useState(false);
  const [startError, setStartError] = useState<string | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const terminalFocusRef = useRef<(() => void) | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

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

  const liveWorkspaces = useMemo(() => {
    const seen = new Set<string>();
    const out: { name: string }[] = [];
    const add = (slug: string) => {
      if (!slug || slug === DAEMON_SERVER || slug === "_operator" || seen.has(slug)) return;
      seen.add(slug);
      out.push({ name: slug });
    };
    const ctxWorkspaces = gridWorkspace?.hostData?.workspaces ?? [];
    for (const ws of ctxWorkspaces) {
      if (!ws.protected) add(ws.slug);
    }
    for (const slug of fetchedGridWorkspaces) add(slug);
    for (const s of servers) add(s.name);
    return out;
  }, [gridWorkspace?.hostData?.workspaces, fetchedGridWorkspaces, servers]);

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

  const agentState = target?.window.agentState;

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
        <QuakeScopeFilter
          workspace={primaryWorkspace}
          effectiveScope={effectiveScope}
          onSelect={setUserScopeChoice}
          className="px-3 py-1"
          buttonClassName="coarse:min-h-[36px]"
        />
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
              void navigate(resolvePlanTabNavigation({ server: destServer, window_id: windowId }));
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
          <Control
            variant="wide"
            type="button"
            data-testid="plan-operator-start"
            disabled={startPending}
            aria-busy={startPending}
            onClick={handleStartOperator}
            className="min-h-[28px] coarse:min-h-[36px] px-3 text-xs"
          >
            {startPending ? "starting…" : "Start operator"}
          </Control>
          <span className="text-text-secondary">{NO_HOST_OPERATOR_HINT}</span>
          {startError && (
            <span role="alert" data-testid="plan-operator-start-error" className="text-signal-red">
              {startError}
            </span>
          )}
        </div>
      )}

      {/* Docked compose bar sharing the singleton Host Operator draft seam */}
      <QuakeCompose
        server={server}
        target={target}
        segment={segment}
        compact={compact}
        chipCompact={compact}
        showHostWide={false}
        trackEngaged={false}
        inputRef={textareaRef}
        testIdPrefix="plan-operator-compose"
        errorTestId="plan-operator-compose-error"
        statusTestId="plan-operator-compose-status"
        dotTestId={undefined}
        ariaLabel="Ask the Host Operator about this plan"
        placeholderWhenEmpty="Start the host operator to compose…"
        placeholderWhenReady="Message Host Operator…"
        sendAriaLabel="Send message"
        containerClassName="border-t border-border bg-bg-chrome/50 shrink-0 flex flex-col"
        headerClassName="flex flex-wrap items-center gap-2 px-2.5 py-1 text-xs"
        inputClassName="mx-2.5 mb-1.5"
        actionsClassName="flex items-center justify-end gap-1.5 px-2.5 pb-2"
        sendButtonClassName="coarse:min-h-[36px]"
      />
    </div>
  );
}
