import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { ComposeStrip, type ComposeTerminalAdapter } from "@/components/compose-strip";
import { GridTerminal } from "@/components/grid-terminal/grid-terminal";
import { chunkPastePayloads } from "@/components/grid-terminal/input-keyboard";
import { TtyOverflowMenu, TtyUsagePopover } from "@/components/minimal-terminal";
import { useOptionalChromeState } from "@/contexts/chrome-context";
import { useOptionalGridWorkspace } from "@/contexts/grid-workspace-context";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { useKeybindings } from "@/hooks/use-keybindings";
import { useTabLinkContext } from "@/hooks/use-tab-link-context";
import {
  getGridTerminalMux,
  type GridStreamCallbacks,
  type GridStreamHandle,
  type GridTerminalMux,
  type SubscribeStreamOpts,
} from "@/lib/hexomux/grid-mux";
import {
  MAX_PASTE_LEN,
  type StreamPriority,
} from "@/lib/hexomux/types";
import { findMatches } from "@/lib/keybindings";
import { windowIdToUrlSegment } from "@/lib/router-url";
import { tabRefFragment } from "@/lib/tab-ref";
import { TERMINAL_FIND_OPEN_EVENT } from "@/lib/terminal-find";
import {
  TERMINAL_LINK_EVENT,
  classifyTerminalLink,
  isTerminalLinkOpenDetail,
} from "@/lib/terminal-links";
import { validateGridWebviewUrl } from "@/lib/web-url";
import type { PaneContextUsage, WindowInfo } from "@/types";
import type {
  ReconciledSurface,
  ReconciledTerminal,
  Resource,
  Surface,
} from "@/types/grid";
import { registerActiveGridTerminal } from "./grid-active-terminal";
import { GridSurfaceStateOverlay } from "./grid-surface-state-overlay";

export interface GridTerminalSurfaceProps {
  surface: Surface;
  resource?: Resource;
  reconciled?: ReconciledSurface;
  activeInStack: boolean;
  focused: boolean;
  mutating?: boolean;
  mux?: GridTerminalMux;
  onOpenWebviewLink?: (uri: string) => void;
  onFocusRequest: () => void;
  onRespawn: () => void;
  onRetry: () => void;
  onDetach: () => void;
  onCloseView: () => void;
  onTerminate: () => void;
}

function parseAgentContextUsage(
  raw: string | undefined,
  fallbackSession?: string,
): PaneContextUsage | undefined {
  if (!raw) return undefined;
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  if (trimmed.startsWith("{")) {
    try {
      const parsed: unknown = JSON.parse(trimmed);
      if (parsed && typeof parsed === "object") {
        const obj = parsed as Record<string, unknown>;
        const usedTokens =
          typeof obj.usedTokens === "number"
            ? obj.usedTokens
            : typeof obj.used_tokens === "number"
              ? obj.used_tokens
              : 0;
        if (usedTokens > 0) {
          return {
            usedTokens,
            capacityTokens:
              typeof obj.capacityTokens === "number"
                ? obj.capacityTokens
                : typeof obj.capacity_tokens === "number"
                  ? obj.capacity_tokens
                  : undefined,
            percent: typeof obj.percent === "number" ? obj.percent : undefined,
            tps: typeof obj.tps === "number" ? obj.tps : undefined,
            model: typeof obj.model === "string" ? obj.model : undefined,
            effort: typeof obj.effort === "string" ? obj.effort : undefined,
            observedAt:
              typeof obj.observedAt === "string"
                ? obj.observedAt
                : new Date().toISOString(),
            agentSession:
              typeof obj.agentSession === "string"
                ? obj.agentSession
                : fallbackSession ?? "",
          };
        }
      }
    } catch {
      return undefined;
    }
    return undefined;
  }

  const parts = trimmed.split("|");
  if (parts.length < 7) return undefined;
  const usedTokens = Number(parts[0]);
  if (!Number.isFinite(usedTokens) || usedTokens <= 0) return undefined;

  const capRaw = Number(parts[1]);
  const capacityTokens =
    Number.isFinite(capRaw) && capRaw > 0 ? capRaw : undefined;
  const tpsRaw = Number(parts[2]);
  const tps = Number.isFinite(tpsRaw) && tpsRaw > 0 ? tpsRaw : undefined;
  const observedSec = Number(parts[3]);
  const observedAt =
    Number.isFinite(observedSec) && observedSec > 0
      ? new Date(observedSec * 1000).toISOString()
      : new Date().toISOString();
  const agentSession = parts[5] || fallbackSession || "";
  const model = parts[6] || undefined;
  const outputRaw = parts[7] ? Number(parts[7]) : NaN;
  const outputTokens =
    Number.isFinite(outputRaw) && outputRaw > 0 ? outputRaw : undefined;
  const effort = parts[8] || undefined;
  const turnsRaw = parts[9] ? Number(parts[9]) : NaN;
  const turns = Number.isFinite(turnsRaw) && turnsRaw > 0 ? turnsRaw : undefined;
  const sessInRaw = parts[10] ? Number(parts[10]) : NaN;
  const sessionInputTokens =
    Number.isFinite(sessInRaw) && sessInRaw > 0 ? sessInRaw : undefined;
  const sessOutRaw = parts[11] ? Number(parts[11]) : NaN;
  const sessionOutputTokens =
    Number.isFinite(sessOutRaw) && sessOutRaw > 0 ? sessOutRaw : undefined;
  const costRaw = parts[12] ? Number(parts[12]) : NaN;
  const estimatedCostUSD =
    Number.isFinite(costRaw) && costRaw >= 0 ? costRaw : undefined;
  const durRaw = parts[13] ? Number(parts[13]) : NaN;
  const sessionDurationMs =
    Number.isFinite(durRaw) && durRaw > 0 ? durRaw : undefined;
  const costSource = parts[14] || undefined;
  const percent = capacityTokens
    ? Math.round((usedTokens * 100) / capacityTokens)
    : undefined;

  return {
    usedTokens,
    capacityTokens,
    percent,
    outputTokens,
    tps,
    model,
    effort,
    observedAt,
    agentSession,
    turns,
    sessionInputTokens,
    sessionOutputTokens,
    estimatedCostUSD,
    sessionDurationMs,
    costSource,
  };
}

function projectTerminalToWindowInfo(
  surface: Surface,
  term: ReconciledTerminal,
): WindowInfo {
  const agentSession = term.agent?.agent_session ?? "";
  const agentProvider = agentSession.includes(":")
    ? agentSession.split(":")[0]
    : undefined;
  const contextUsage = parseAgentContextUsage(
    term.agent?.context_usage,
    agentSession,
  );
  const cwd = term.cwd || term.manifest_cwd || "";
  const paneId = `%${term.terminal_id}`;
  const command = term.foreground_comm || term.argv?.[0] || "sh";

  return {
    windowId: String(term.terminal_id),
    index: 0,
    name: surface.title || term.title || `Terminal #${term.terminal_id}`,
    worktreePath: cwd,
    activity: "active",
    isActiveWindow: true,
    paneCommand: command,
    activityTimestamp: term.agent?.updated_at ?? 0,
    agentState: term.agent?.state,
    agentProvider,
    agentSessionRef: agentSession || undefined,
    contextUsage,
    panes: [
      {
        paneId,
        paneIndex: 0,
        cwd,
        command,
        isActive: true,
        agentProvider,
        contextUsage,
      },
    ],
  };
}

export function GridTerminalSurface({
  surface,
  resource,
  reconciled,
  activeInStack,
  focused,
  mutating = false,
  mux: muxProp,
  onOpenWebviewLink,
  onFocusRequest,
  onRespawn,
  onRetry,
  onDetach,
  onCloseView,
  onTerminate,
}: GridTerminalSurfaceProps) {
  const chrome = useOptionalChromeState();
  const fontSize = chrome?.terminalFontSize ?? 13;
  const isMobile = useIsMobile();
  const { bindings, host: bindingHost } = useKeybindings();
  const tabLinkCtx = useTabLinkContext();
  const gridWorkspace = useOptionalGridWorkspace();
  const navigate = useNavigate();

  const surfaceRef = useRef<HTMLDivElement>(null);
  const streamRef = useRef<GridStreamHandle | null>(null);
  const [findOpen, setFindOpen] = useState(false);
  const [tileWidth, setTileWidth] = useState(0);

  const term = reconciled?.terminal;
  const termRes = resource?.terminal;
  const isLive = term?.state === "live";
  const activeFocused = Boolean(focused && activeInStack && isLive);

  // Measure surface width so TtyUsagePopover folds segments cleanly as splits narrow.
  useEffect(() => {
    const el = surfaceRef.current;
    if (!el) return;
    const measure = () => setTileWidth(Math.round(el.clientWidth));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [isLive]);

  const baseMux = muxProp ?? getGridTerminalMux();
  const muxProxy = useMemo<GridTerminalMux>(() => {
    return new Proxy(baseMux, {
      get(target, prop) {
        if (prop === "subscribe") {
          return (
            opts: SubscribeStreamOpts,
            callbacks: GridStreamCallbacks = {},
          ): GridStreamHandle => {
            const handle = target.subscribe(opts, {
              ...callbacks,
              onSubscribed(msg) {
                streamRef.current = handle;
                callbacks.onSubscribed?.(msg);
              },
              onUnsubscribed(msg) {
                if (streamRef.current === handle) streamRef.current = null;
                callbacks.onUnsubscribed?.(msg);
              },
            });
            streamRef.current = handle;
            return new Proxy(handle, {
              get(hTarget, hProp) {
                if (hProp === "unsubscribe") {
                  return () => {
                    if (streamRef.current === handle) streamRef.current = null;
                    hTarget.unsubscribe();
                  };
                }
                const hVal = Reflect.get(hTarget, hProp, hTarget);
                return typeof hVal === "function" ? hVal.bind(hTarget) : hVal;
              },
            });
          };
        }
        const val = Reflect.get(target, prop, target);
        return typeof val === "function" ? val.bind(target) : val;
      },
    });
  }, [baseMux]);

  const focusTerminal = useCallback(() => {
    const imeInput = surfaceRef.current?.querySelector<HTMLTextAreaElement>(
      '[data-testid="grid-ime-input"]',
    );
    imeInput?.focus({ preventScroll: true });
    streamRef.current?.focus();
  }, []);

  // Register live focused stream sender in module store for ComposeStrip & mobile bar.
  useEffect(() => {
    if (!activeFocused || !term) return;
    return registerActiveGridTerminal({
      surfaceId: surface.id,
      muxId: term.mux_id,
      terminalId: term.terminal_id,
      title: surface.title || term.title || `Terminal #${term.terminal_id}`,
      canWrite: () => {
        const h = streamRef.current;
        return Boolean(h && h.isOwner && !h.readOnly && h.incarnation > 0);
      },
      sendText: (text) => streamRef.current?.inputText(text) ?? false,
      sendKey: (key, modifiers, kind) =>
        streamRef.current?.inputKey(key, modifiers, kind) ?? false,
      sendPaste: (data, encoding) =>
        streamRef.current?.inputPaste(data, encoding) ?? false,
      sendRaw: (dataBase64) =>
        streamRef.current?.inputRaw(dataBase64) ?? false,
      focusTerminal,
    });
  }, [activeFocused, focusTerminal, surface.id, surface.title, term]);

  // Wire TERMINAL_FIND_OPEN_EVENT and terminal-find keybinding when focused & active.
  useEffect(() => {
    if (!activeFocused) return;
    const onFindOpen = () => setFindOpen(true);
    const onKeyDown = (e: KeyboardEvent) => {
      const matches = findMatches(e, bindings, bindingHost.platform);
      if (matches.some((b) => b.actionId === "terminal-find" && b.ttyOnly)) {
        e.preventDefault();
        e.stopPropagation();
        setFindOpen(true);
      }
    };
    document.addEventListener(TERMINAL_FIND_OPEN_EVENT, onFindOpen);
    window.addEventListener("keydown", onKeyDown, { capture: true });
    return () => {
      document.removeEventListener(TERMINAL_FIND_OPEN_EVENT, onFindOpen);
      window.removeEventListener("keydown", onKeyDown, { capture: true });
    };
  }, [activeFocused, bindings, bindingHost.platform]);

  // Single-open handling for TerminalLinkCard and OSC 8 clicks (`rk:terminal-link`).
  const selfOrigins = useMemo(
    () => [
      tabLinkCtx.canonicalUrl,
      tabLinkCtx.windowOrigin,
      typeof window !== "undefined" ? window.location.origin : "",
    ],
    [tabLinkCtx.canonicalUrl, tabLinkCtx.windowOrigin],
  );

  useEffect(() => {
    if (!activeFocused) return;
    const onTerminalLink = (event: Event) => {
      if (event.defaultPrevented) return;
      if (!(event instanceof CustomEvent) || !isTerminalLinkOpenDetail(event.detail)) {
        return;
      }
      const detail = event.detail;
      if (detail.kind === "file") return;

      event.preventDefault();

      if (detail.mode === "external") {
        window.open(detail.uri, "_blank", "noopener,noreferrer");
        return;
      }

      const classification = classifyTerminalLink(detail.uri, selfOrigins);
      if (classification.kind === "tab") {
        const frag = tabRefFragment(classification);
        if (classification.scope === "self") {
          try {
            if (classification.isGrid && classification.tabId) {
              void navigate({
                to: "/workspace/$workspace/$tab",
                params: {
                  workspace: classification.server,
                  tab: classification.tabId,
                },
                hash: frag || undefined,
              });
              return;
            }
            if (classification.windowId) {
              void navigate({
                to: "/$server/$window",
                params: {
                  server: classification.server,
                  window: windowIdToUrlSegment(classification.windowId),
                },
                hash: frag || undefined,
              });
              return;
            }
          } catch {
            // Router not mounted in isolated test harness — fall through to single external open.
          }
        }
        window.open(detail.uri, "_blank", "noopener,noreferrer");
        return;
      }

      if (classification.kind === "app-route") {
        try {
          void navigate({ to: classification.fullPath });
          return;
        } catch {
          window.open(detail.uri, "_blank", "noopener,noreferrer");
          return;
        }
      }

      if (onOpenWebviewLink) {
        onOpenWebviewLink(detail.uri);
        return;
      }

      const verdict = validateGridWebviewUrl(detail.uri, selfOrigins);
      if (
        verdict.allowed &&
        gridWorkspace?.workspace &&
        gridWorkspace.activeTab
      ) {
        void gridWorkspace.addSurface({
          tab_id: gridWorkspace.activeTab.id,
          target_stack_id: gridWorkspace.focusedStackId ?? undefined,
          surface: {
            kind: "webview",
            title: "Webview",
            webview: { url: detail.uri },
          },
        });
        return;
      }

      window.open(detail.uri, "_blank", "noopener,noreferrer");
    };

    document.addEventListener(TERMINAL_LINK_EVENT, onTerminalLink);
    return () => document.removeEventListener(TERMINAL_LINK_EVENT, onTerminalLink);
  }, [activeFocused, gridWorkspace, navigate, onOpenWebviewLink, selfOrigins]);

  const terminalAdapter = useMemo<ComposeTerminalAdapter | null>(() => {
    if (!term) return null;
    const label = surface.title || term.title || `Terminal #${term.terminal_id}`;
    return {
      draftKey: `grid:${term.mux_id}:${term.terminal_id}`,
      label,
      canUpload: false,
      onSend: async (text, mode) => {
        const handle = streamRef.current;
        if (!handle || !handle.isOwner || handle.readOnly || handle.incarnation <= 0) {
          throw new Error("Terminal stream is read-only or not owner");
        }
        if (mode === "enter") {
          if (!handle.inputKey("Enter")) {
            throw new Error("Failed to send Enter to terminal");
          }
          return;
        }
        if (mode === "insert") {
          for (const chunk of chunkPastePayloads(text, MAX_PASTE_LEN)) {
            if (!handle.inputPaste(chunk.data, chunk.encoding)) {
              throw new Error("Failed to insert text into terminal");
            }
          }
          return;
        }
        for (const chunk of chunkPastePayloads(text, MAX_PASTE_LEN)) {
          if (!handle.inputPaste(chunk.data, chunk.encoding)) {
            throw new Error("Failed to send text to terminal");
          }
        }
        if (!handle.inputKey("Enter")) {
          throw new Error("Failed to submit text to terminal");
        }
      },
    };
  }, [surface.title, term]);

  const projectedWin = useMemo(() => {
    if (!term) return null;
    return projectTerminalToWindowInfo(surface, term);
  }, [surface, term]);

  if (!term) {
    return (
      <GridSurfaceStateOverlay
        state={termRes ? "loading" : "missing"}
        surfaceTitle={surface.title || "Terminal"}
        muxId={termRes?.mux_id}
        terminalId={termRes?.terminal_id}
        incarnation={termRes?.last_incarnation}
        cwd={termRes?.spawn?.cwd}
        argv={termRes?.spawn?.argv}
        busy={mutating}
        onRespawn={onRespawn}
        onDetach={onDetach}
        onTerminate={onTerminate}
      />
    );
  }

  if (term.state !== "live") {
    return (
      <GridSurfaceStateOverlay
        state={term.state}
        surfaceTitle={surface.title || term.title || "Terminal"}
        muxId={term.mux_id}
        terminalId={term.terminal_id}
        incarnation={term.incarnation}
        cwd={term.manifest_cwd || term.cwd || termRes?.spawn?.cwd}
        argv={term.manifest_argv || term.argv || termRes?.spawn?.argv}
        exitCode={term.exit_code}
        signal={term.signal}
        reason={reconciled?.reason}
        busy={mutating}
        onRespawn={onRespawn}
        onRetry={onRetry}
        onCloseView={onCloseView}
        onTerminate={onTerminate}
      />
    );
  }

  const priority: StreamPriority = !activeInStack
    ? "paused"
    : focused
      ? "high"
      : "normal";

  const hasComposeProvider =
    chrome !== null && chrome.composeStripEnabled !== undefined;
  const showDockedCompose =
    hasComposeProvider &&
    activeFocused &&
    terminalAdapter !== null &&
    (!isMobile || Boolean(chrome?.composeStripEnabled));

  return (
    <div
      ref={surfaceRef}
      className="flex flex-col h-full w-full min-h-0 min-w-0 relative"
      data-testid={`grid-terminal-surface-${surface.id}`}
      data-mux-id={term.mux_id}
      data-terminal-id={String(term.terminal_id)}
      data-incarnation={String(term.incarnation)}
      onPointerDown={onFocusRequest}
    >
      <div
        data-testid="grid-terminal-utility-bar"
        className="h-[28px] shrink-0 flex items-center justify-end gap-1 px-1.5 border-b border-border bg-bg-card"
      >
        {projectedWin?.contextUsage && (
          <TtyUsagePopover
            win={projectedWin}
            tileWidth={tileWidth}
            compact
            hasRightActions
          />
        )}
        <TtyOverflowMenu
          canFindAndExport
          canExportChat={false}
          onFind={() => setFindOpen(true)}
        />
      </div>

      <div className="flex-1 min-h-0 min-w-0 relative">
        <GridTerminal
          mux={muxProxy}
          muxId={term.mux_id}
          terminalId={term.terminal_id}
          incarnation={term.incarnation}
          focused={focused && activeInStack}
          priority={priority}
          fontSize={fontSize}
          findOpen={findOpen}
          onFindOpenChange={setFindOpen}
          onFocusRequest={onFocusRequest}
          testId={`grid-terminal-${surface.id}`}
        />
      </div>

      {showDockedCompose && (
        <ComposeStrip
          dockedInTile
          terminalAdapter={terminalAdapter}
          onEscapeToTerminal={focusTerminal}
        />
      )}
    </div>
  );
}
