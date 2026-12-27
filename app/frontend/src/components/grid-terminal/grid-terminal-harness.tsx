import { useCallback, useEffect, useState } from "react";
import { useTheme, useThemeActions } from "@/contexts/theme-context";
import { evaluateIsMobile } from "@/hooks/use-is-mobile";
import {
  getActiveGridRendererEngine,
  type GridRendererDiagnostics,
} from "@/lib/hexomux/renderer/engine";
import type { PreferredBackend } from "@/lib/hexomux/renderer/types-renderer";
import { IDLE_PROGRESS, type TtyProgress } from "@/lib/tty-progress";
import { GridTerminal } from "./grid-terminal";

interface HarnessPane {
  key: string;
  terminalId: number;
  readOnly: boolean;
  takeOwnership: boolean;
  findOpen: boolean;
  draftTerminalId: string;
  title: string;
}

function parseInitialConfig(): {
  muxId: string;
  panes: HarnessPane[];
  backend: PreferredBackend;
  fontSize: number;
} {
  const params =
    typeof window !== "undefined"
      ? new URLSearchParams(window.location.search)
      : new URLSearchParams();
  const muxId = params.get("muxId") || "e2e-mux";
  const rawTerms = params.get("t") || params.get("terminals") || "1";
  const rawReadOnly = params.get("readOnly") || "";
  const roParts = rawReadOnly.split(",");
  const backendParam = params.get("backend");
  const backend: PreferredBackend =
    backendParam === "webgpu" ||
    backendParam === "webgl2" ||
    backendParam === "canvas2d"
      ? backendParam
      : "auto";
  const fontParam = Number(params.get("fontSize"));
  const fontSize =
    Number.isFinite(fontParam) && fontParam >= 8 && fontParam <= 32
      ? fontParam
      : evaluateIsMobile()
        ? 11
        : 13;

  const termIds = rawTerms
    .split(",")
    .map((s) => Number(s.trim()))
    .filter((n) => Number.isFinite(n) && n > 0);
  if (termIds.length === 0) termIds.push(1);

  const panes: HarnessPane[] = termIds.map((terminalId, idx) => {
    const ro = roParts.length === 1 ? roParts[0] === "1" : roParts[idx] === "1";
    return {
      key: `pane-${idx + 1}`,
      terminalId,
      readOnly: ro,
      takeOwnership: params.get("takeOwnership") === "1",
      findOpen: false,
      draftTerminalId: String(terminalId),
      title: `Terminal ${terminalId}`,
    };
  });

  return { muxId, panes, backend, fontSize };
}

export function GridTerminalHarnessPage() {
  const initial = parseInitialConfig();
  const { theme } = useTheme();
  const { setTheme } = useThemeActions();

  const [muxId, setMuxId] = useState(initial.muxId);
  const [panes, setPanes] = useState<HarnessPane[]>(initial.panes);
  const [backend, setBackend] = useState<PreferredBackend>(initial.backend);
  const [fontSize, setFontSize] = useState(initial.fontSize);
  const [focusedPaneKey, setFocusedPaneKey] = useState<string>(
    initial.panes[0]?.key ?? "pane-1",
  );
  const [bellCount, setBellCount] = useState(0);
  const [progress, setProgress] = useState<TtyProgress>(IDLE_PROGRESS);
  const [diag, setDiag] = useState<GridRendererDiagnostics | null>(null);

  useEffect(() => {
    const engine = getActiveGridRendererEngine();
    if (!engine) return;
    return engine.subscribeDiagnostics((next) => setDiag(next));
  }, [panes.length, backend]);

  const updatePane = useCallback(
    (key: string, updater: (prev: HarnessPane) => HarnessPane) => {
      setPanes((list) => list.map((p) => (p.key === key ? updater(p) : p)));
    },
    [],
  );

  const addPane = useCallback(() => {
    setPanes((list) => {
      const maxId = list.reduce((m, p) => Math.max(m, p.terminalId), 0);
      const nextId = maxId + 1;
      return [
        ...list,
        {
          key: `pane-${Date.now()}-${list.length + 1}`,
          terminalId: nextId,
          readOnly: false,
          takeOwnership: false,
          findOpen: false,
          draftTerminalId: String(nextId),
          title: `Terminal ${nextId}`,
        },
      ];
    });
  }, []);

  const removePane = useCallback((key: string) => {
    setPanes((list) => (list.length <= 1 ? list : list.filter((p) => p.key !== key)));
  }, []);

  return (
    <div
      data-testid="grid-terminal-harness"
      className="flex flex-col w-full h-full overflow-hidden bg-bg-primary text-text-primary font-mono text-xs"
    >
      {/* Harness controls */}
      <div className="flex flex-wrap items-center gap-2 px-2.5 py-1.5 border-b border-border bg-bg-chrome shrink-0">
        <label className="flex items-center gap-1">
          <span className="text-text-secondary">mux:</span>
          <input
            type="text"
            data-testid="harness-mux-input"
            value={muxId}
            onChange={(e) => setMuxId(e.target.value)}
            className="w-24 px-1.5 py-0.5 rounded bg-bg-card border border-border text-text-primary"
          />
        </label>

        <button
          type="button"
          data-testid="harness-add-pane"
          onClick={addPane}
          className="px-2 py-0.5 rounded border border-border bg-bg-card hover:border-accent-green text-text-primary"
        >
          + Pane
        </button>

        <select
          data-testid="harness-backend-select"
          value={backend}
          onChange={(e) => setBackend(e.target.value as PreferredBackend)}
          className="px-1.5 py-0.5 rounded bg-bg-card border border-border text-text-primary"
        >
          <option value="auto">backend: auto</option>
          <option value="webgpu">backend: webgpu</option>
          <option value="webgl2">backend: webgl2</option>
          <option value="canvas2d">backend: canvas2d</option>
        </select>

        <select
          data-testid="harness-theme-select"
          value={theme.id}
          onChange={(e) => setTheme(e.target.value)}
          className="px-1.5 py-0.5 rounded bg-bg-card border border-border text-text-primary"
        >
          <option value="default-dark">theme: dark</option>
          <option value="default-light">theme: light</option>
        </select>

        <div className="flex items-center gap-1">
          <button
            type="button"
            data-testid="harness-font-dec"
            onClick={() => setFontSize((s) => Math.max(8, s - 1))}
            className="px-1.5 py-0.5 rounded border border-border bg-bg-card"
          >
            A-
          </button>
          <span data-testid="harness-font-size">{fontSize}px</span>
          <button
            type="button"
            data-testid="harness-font-inc"
            onClick={() => setFontSize((s) => Math.min(24, s + 1))}
            className="px-1.5 py-0.5 rounded border border-border bg-bg-card"
          >
            A+
          </button>
        </div>

        <button
          type="button"
          data-testid="harness-lose-webgl"
          onClick={() => getActiveGridRendererEngine()?.simulateContextLoss()}
          className="px-2 py-0.5 rounded border border-border bg-bg-card hover:border-signal-red"
        >
          Lose WebGL
        </button>
        <button
          type="button"
          data-testid="harness-restore-webgl"
          onClick={() => getActiveGridRendererEngine()?.simulateContextRestored()}
          className="px-2 py-0.5 rounded border border-border bg-bg-card hover:border-accent-green"
        >
          Restore WebGL
        </button>

        <div
          data-testid="harness-diagnostics"
          data-backend={diag?.backend ?? "none"}
          data-webgl-contexts={String(diag?.webglContextCount ?? 0)}
          data-context-losses={String(diag?.contextLossCount ?? 0)}
          data-bell-count={String(bellCount)}
          data-progress-kind={progress.kind}
          className="ml-auto flex items-center gap-2 text-[11px] text-text-secondary"
        >
          <span>backend={diag?.backend ?? "none"}</span>
          <span>gl={diag?.webglContextCount ?? 0}</span>
          <span>loss={diag?.contextLossCount ?? 0}</span>
          <span>bells={bellCount}</span>
          <span>prog={progress.kind}</span>
        </div>
      </div>

      {/* Multi-pane grid */}
      <div
        className={`flex-1 min-h-0 grid gap-2 p-2 ${
          panes.length > 1 ? "grid-cols-1 md:grid-cols-2" : "grid-cols-1"
        }`}
      >
        {panes.map((pane, idx) => (
          <div
            key={pane.key}
            data-testid={`harness-pane-${idx}`}
            className={`flex flex-col min-h-0 border rounded overflow-hidden ${
              focusedPaneKey === pane.key ? "border-accent-green" : "border-border"
            }`}
          >
            <div className="flex items-center gap-1.5 px-2 py-1 border-b border-border bg-bg-card shrink-0">
              <span className="text-text-secondary">#{idx + 1}</span>
              <span data-testid={`harness-pane-${idx}-title`} className="truncate max-w-[140px]">
                {pane.title}
              </span>
              <input
                type="number"
                min={1}
                data-testid={`harness-pane-${idx}-term-input`}
                value={pane.draftTerminalId}
                onChange={(e) =>
                  updatePane(pane.key, (p) => ({ ...p, draftTerminalId: e.target.value }))
                }
                className="w-14 px-1 py-0.5 rounded bg-bg-inset border border-border text-text-primary"
              />
              <button
                type="button"
                data-testid={`harness-pane-${idx}-switch`}
                onClick={() => {
                  const nextId = Number(pane.draftTerminalId);
                  if (Number.isFinite(nextId) && nextId > 0) {
                    updatePane(pane.key, (p) => ({ ...p, terminalId: nextId }));
                  }
                }}
                className="px-1.5 py-0.5 rounded border border-border hover:border-accent-green"
              >
                Switch
              </button>
              <button
                type="button"
                data-testid={`harness-pane-${idx}-readonly`}
                onClick={() =>
                  updatePane(pane.key, (p) => ({ ...p, readOnly: !p.readOnly }))
                }
                className={`px-1.5 py-0.5 rounded border ${
                  pane.readOnly ? "border-accent-amber text-accent-amber" : "border-border"
                }`}
              >
                {pane.readOnly ? "RO" : "RW"}
              </button>
              <button
                type="button"
                data-testid={`harness-pane-${idx}-find`}
                onClick={() =>
                  updatePane(pane.key, (p) => ({ ...p, findOpen: !p.findOpen }))
                }
                className="px-1.5 py-0.5 rounded border border-border"
              >
                Find
              </button>
              {panes.length > 1 && (
                <button
                  type="button"
                  data-testid={`harness-pane-${idx}-close`}
                  onClick={() => removePane(pane.key)}
                  className="ml-auto px-1.5 py-0.5 rounded border border-border hover:text-signal-red"
                >
                  ×
                </button>
              )}
            </div>
            <div className="flex-1 min-h-0">
              <GridTerminal
                testId={`grid-terminal-${idx}`}
                muxId={muxId}
                terminalId={pane.terminalId}
                readOnly={pane.readOnly}
                takeOwnership={pane.takeOwnership}
                preferredBackend={backend}
                fontSize={fontSize}
                focused={focusedPaneKey === pane.key}
                findOpen={pane.findOpen}
                onFindOpenChange={(open) =>
                  updatePane(pane.key, (p) => ({ ...p, findOpen: open }))
                }
                onFocusRequest={() => setFocusedPaneKey(pane.key)}
                onTitleChange={(title) =>
                  updatePane(pane.key, (p) => ({ ...p, title: title || `Terminal ${p.terminalId}` }))
                }
                onBell={() => setBellCount((c) => c + 1)}
                onProgressChange={setProgress}
              />
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
