import { useEffect, useRef, useState } from "react";
import { Control, controlClass } from "@/components/control";
import { POPOVER_SECTION_LABEL, POPOVER_SHELL } from "@/components/controls";
import { OperatorStateGlyph } from "@/components/operator-state-glyph";
import { useQuakeLauncher } from "@/components/quake-launcher";
import { GearIcon } from "@/components/sidebar/icons";
import { StatusBar } from "@/components/status-bar";
import { Tip } from "@/components/tip";
import { useSettingsDialog } from "@/contexts/settings-dialog-context";
import { useKeybindings } from "@/hooks/use-keybindings";
import { useOccludes } from "@/hooks/use-occludes";
import { useStatusBarExpanded } from "@/hooks/use-status-bar-expanded";
import { chordHintFor } from "@/lib/keybindings";
import {
  requestQuakeTerminal,
  useQuakeComposeEngaged,
  useQuakeMachineState,
} from "@/lib/quake-terminal";
import type {
  DaemonHealth,
  ReconciledSurface,
  Surface,
  WorkspaceDoc,
} from "@/types/grid";

export interface GridStatusBarProps {
  workspace: WorkspaceDoc | null;
  daemonHealth?: DaemonHealth;
  focusedSurface?: Surface | null;
  focusedReconciled?: ReconciledSurface | null;
  onOpenShortcuts: () => void;
  expanded?: boolean;
  onToggleExpanded?: (next: boolean) => void;
  sidebarOpen?: boolean;
}

export function GridStatusBar({
  workspace,
  daemonHealth,
  focusedSurface,
  focusedReconciled,
  onOpenShortcuts,
  expanded: expandedProp,
  onToggleExpanded,
  sidebarOpen = true,
}: GridStatusBarProps) {
  const [storedExpanded, setStoredExpanded] = useStatusBarExpanded();
  const expanded = expandedProp ?? storedExpanded;
  const setExpanded = onToggleExpanded ?? setStoredExpanded;

  const { isOpen: settingsOpen, openSettings, closeSettings } = useSettingsDialog();
  const { bindings, host } = useKeybindings();
  const settingsChord = chordHintFor("settings-open", bindings, host.platform);

  const {
    agentState,
    noOperator,
    hasDraft,
    chord: quakeChord,
  } = useQuakeLauncher({
    routeServer: workspace?.slug ?? null,
    routeWindow: null,
  });
  const quakeMachine = useQuakeMachineState();
  const quakeEngaged = useQuakeComposeEngaged();
  const quakeOpen = quakeMachine === "open";

  const [diagOpen, setDiagOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const diagTriggerRef = useRef<HTMLButtonElement>(null);
  useOccludes("transient", diagOpen);

  useEffect(() => {
    if (!diagOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setDiagOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setDiagOpen(false);
        diagTriggerRef.current?.focus();
      }
    };
    document.addEventListener("mousedown", onMouseDown);
    document.addEventListener("keydown", onKeyDown, { capture: true });
    return () => {
      document.removeEventListener("mousedown", onMouseDown);
      document.removeEventListener("keydown", onKeyDown, { capture: true });
    };
  }, [diagOpen]);

  const isConnected = Boolean(daemonHealth ? daemonHealth.reachable : true);

  const muxStatusText = !workspace
    ? "no workspace"
    : !daemonHealth
      ? "stopped (lazy)"
      : daemonHealth.reachable
        ? `live (${daemonHealth.mux_id})`
        : `unavailable (${daemonHealth.mux_id})`;

  const diagDotClass = !workspace
    ? "bg-text-secondary"
    : !daemonHealth
      ? "bg-text-muted"
      : daemonHealth.reachable
        ? "bg-accent-green"
        : "bg-red-400";

  const term = focusedReconciled?.terminal;

  const quakeTip = `${noOperator ? "Start the operator" : "Toggle Quake Terminal"}${hasDraft ? " · unsent draft" : ""}`;

  const quakeButton = (
    <Tip label={quakeTip} kbd={quakeChord ?? "⌘J"} placement="top">
      <button
        type="button"
        data-quake-terminal=""
        data-testid="quake-launcher"
        aria-label="Quake terminal"
        aria-expanded={quakeOpen}
        onClick={() => requestQuakeTerminal({ action: "toggle" })}
        className={controlClass({
          variant: "toggle",
          base: "inline-flex items-center gap-1 rounded border px-1.5 h-[20px] text-[10.5px] font-mono transition-colors shrink-0",
          rest: "border-border text-text-secondary hover:border-text-secondary hover:text-text-primary",
          pressed: quakeOpen,
          className: quakeOpen && quakeEngaged ? "border-accent-green!" : undefined,
        })}
      >
        <OperatorStateGlyph agentState={agentState} />
        <span>Quake</span>
        <kbd
          aria-hidden="true"
          className="rounded border border-border px-1 text-[9.5px] leading-3 text-text-secondary"
        >
          {quakeChord ?? "⌘J"}
        </kbd>
        {hasDraft && (
          <span
            aria-hidden="true"
            data-testid="quake-launcher-draft"
            className="h-1.5 w-1.5 shrink-0 rounded-full bg-text-primary"
          />
        )}
      </button>
    </Tip>
  );

  const diagnosticsButton = (
    <Tip label={diagOpen ? undefined : "Grid diagnostics & shortcuts"} placement="top">
      <button
        ref={diagTriggerRef}
        type="button"
        data-testid="grid-diagnostics-trigger"
        aria-label="Grid diagnostics"
        aria-haspopup="dialog"
        aria-expanded={diagOpen}
        onClick={() => setDiagOpen((v) => !v)}
        className={controlClass({
          variant: "toggle",
          base: "inline-flex items-center gap-1.5 rounded border px-1.5 h-[20px] text-[10.5px] font-mono transition-colors shrink-0",
          rest: "border-border text-text-secondary hover:border-text-secondary hover:text-text-primary",
          pressed: diagOpen,
        })}
      >
        <span aria-hidden="true" className={`h-1.5 w-1.5 rounded-full shrink-0 ${diagDotClass}`} />
        <span>Grid</span>
      </button>
    </Tip>
  );

  const diagnosticsPopover = diagOpen ? (
    <div
      role="dialog"
      aria-label="Grid diagnostics"
      data-testid="grid-diagnostics-popover"
      className={`absolute bottom-full right-2 mb-1 w-72 font-mono text-xs text-text-primary ${POPOVER_SHELL}`}
    >
      <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
        Grid Diagnostics
      </div>
      <div className="px-2.5 py-1.5 space-y-1.5 text-[11px]">
        <div className="flex items-center justify-between gap-2">
          <span className="text-text-secondary">Workspace</span>
          <span className="truncate text-text-primary">
            {workspace ? `${workspace.slug} · rev ${workspace.rev}` : "None"}
          </span>
        </div>
        <div className="flex items-center justify-between gap-2">
          <span className="text-text-secondary">Mux daemon</span>
          <span
            className={`truncate ${
              daemonHealth?.reachable
                ? "text-accent-green"
                : daemonHealth
                  ? "text-red-400"
                  : "text-text-muted"
            }`}
          >
            {muxStatusText}
          </span>
        </div>
        {focusedSurface && (
          <>
            <div className="flex items-center justify-between gap-2">
              <span className="text-text-secondary">Surface</span>
              <span className="truncate text-text-primary">
                {focusedSurface.id} · {focusedSurface.resource_id}
              </span>
            </div>
            {focusedSurface.kind === "terminal" && term ? (
              <div className="flex items-center justify-between gap-2">
                <span className="text-text-secondary">Terminal</span>
                <span className="truncate text-text-primary">
                  term #{term.terminal_id} · inc #{term.incarnation} ({term.state})
                </span>
              </div>
            ) : focusedReconciled?.state ? (
              <div className="flex items-center justify-between gap-2">
                <span className="text-text-secondary">State</span>
                <span className="truncate text-text-primary">{focusedReconciled.state}</span>
              </div>
            ) : null}
          </>
        )}
      </div>
      <div className="my-1 border-t border-border" />
      <Control
        variant="menu-row"
        type="button"
        data-testid="grid-shortcuts-trigger"
        onClick={() => {
          setDiagOpen(false);
          onOpenShortcuts();
        }}
      >
        <span>? Keyboard shortcuts</span>
      </Control>
    </div>
  ) : null;

  if (expanded) {
    return (
      <div
        ref={wrapRef}
        data-testid="grid-status-bar"
        data-expanded="true"
        className="relative flex items-center h-[var(--rk-status-bar-height)] bg-bg-chrome border-t border-border [&_.rk-status-bar]:border-t-0"
      >
        <div className="flex-1 min-w-0">
          <StatusBar
            window={null}
            server={workspace?.slug ?? null}
            isConnected={isConnected}
            showSidebarRail={sidebarOpen}
            onCollapseStatusBar={() => setExpanded(false)}
          />
        </div>
        <div className="shrink-0 flex items-center gap-1.5 pr-2 pl-1.5 h-full bg-bg-chrome font-mono text-[10.5px] leading-none">
          {quakeButton}
          {diagnosticsButton}
        </div>
        {diagnosticsPopover}
      </div>
    );
  }

  return (
    <footer
      ref={wrapRef}
      data-testid="grid-status-bar"
      data-expanded="false"
      className="rk-status-bar relative h-[var(--rk-status-bar-height)] shrink-0 px-2 border-t border-border bg-bg-chrome flex items-center justify-between gap-2 font-mono text-[10.5px] leading-none"
    >
      <div className="flex items-center gap-1.5 shrink-0">
        <Tip label="Settings" kbd={settingsChord} placement="top">
          <button
            type="button"
            onClick={() => (settingsOpen ? closeSettings() : openSettings())}
            aria-label="Open settings"
            aria-pressed={settingsOpen}
            className={controlClass({
              variant: "toggle",
              base: "inline-flex items-center gap-1 rounded border px-1.5 h-[20px] text-[11px] font-mono transition-colors shrink-0",
              rest: "border-border text-text-secondary hover:border-text-secondary hover:text-text-primary",
              pressed: settingsOpen,
            })}
          >
            <GearIcon size={12} />
            <span>Settings</span>
          </button>
        </Tip>
        <Tip label="Expand status bar" placement="top">
          <button
            type="button"
            onClick={() => setExpanded(true)}
            aria-label="Expand status bar"
            className={controlClass({
              variant: "toggle",
              base: "flex items-center justify-center w-[22px] h-[20px] rounded border text-[13px] leading-none transition-colors shrink-0",
              rest: "border-border text-accent-green hover:border-text-secondary hover:bg-bg-card",
            })}
          >
            <span aria-hidden="true">›</span>
          </button>
        </Tip>
      </div>
      <div className="flex items-center gap-1.5 shrink-0">
        {quakeButton}
        {diagnosticsButton}
      </div>
      {diagnosticsPopover}
    </footer>
  );
}
