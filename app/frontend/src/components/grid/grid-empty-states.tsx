import { useState } from "react";
import { Control } from "@/components/control";
import { surfaceKindMeta } from "@/lib/grid-layout";
import type { ReconciledResource, SurfaceKind, Tab, WorkspaceDoc } from "@/types/grid";

export function GridCorruptBanner({
  message,
  path,
  onRetry,
}: {
  message: string;
  path?: string;
  onRetry?: () => void;
}) {
  return (
    <div
      data-testid="grid-corrupt-banner"
      className="m-4 rounded border border-red-500/60 bg-red-950/30 p-4 font-mono text-xs space-y-2 text-text-primary"
    >
      <div className="font-semibold text-red-400 uppercase tracking-wide">
        Store File Corrupt (Read-Only Safe Mode)
      </div>
      <p className="text-text-secondary">{message}</p>
      {path && (
        <div className="rounded bg-bg-inset border border-border px-2.5 py-1.5 text-[11px] text-text-muted break-all">
          {path}
        </div>
      )}
      <p className="text-[11px] text-text-muted">
        HexoKit left the file on disk untouched so no workspace state is lost.
      </p>
      {onRetry && (
        <Control variant="wide" type="button" onClick={onRetry} className="px-3 py-1">
          Retry Load
        </Control>
      )}
    </div>
  );
}

export function slugifyWorkspaceName(raw: string): string {
  const cleaned = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, "-")
    .replace(/^[^a-z0-9]+/, "")
    .replace(/-+$/, "");
  return cleaned.slice(0, 64) || "workspace";
}

export function GridEmptyHost({
  busy = false,
  onCreateWorkspace,
}: {
  busy?: boolean;
  onCreateWorkspace: (opts: {
    slug: string;
    name: string;
    starter?: SurfaceKind | "empty";
  }) => void;
}) {
  const [name, setName] = useState("Main Workspace");
  const [slug, setSlug] = useState("");
  const [starter, setStarter] = useState<SurfaceKind | "empty">("empty");

  const resolvedSlug = slug.trim() || slugifyWorkspaceName(name);

  return (
    <div
      data-testid="grid-empty-host"
      className="h-full w-full flex items-center justify-center p-6 bg-bg-primary overflow-auto"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          onCreateWorkspace({
            name: name.trim() || resolvedSlug,
            slug: resolvedSlug,
            starter,
          });
        }}
        className="max-w-md w-full rounded border border-border bg-bg-card p-5 space-y-4 font-mono text-xs"
      >
        <div>
          <h2 className="text-sm font-semibold text-text-primary">No Grid Workspaces Yet</h2>
          <p className="mt-1 text-text-secondary leading-relaxed">
            Create your first Grid workspace. Empty and webview-only workspaces start zero{" "}
            <span className="text-text-primary">hexomuxd</span> processes until you add a terminal.
          </p>
        </div>

        <label className="block space-y-1">
          <span className="text-[11px] text-text-muted">Workspace Name</span>
          <input
            type="text"
            value={name}
            onChange={(e) => setName(e.target.value)}
            data-testid="grid-empty-host-name"
            className="w-full h-8 px-2.5 rounded border border-border bg-bg-inset text-text-primary focus:outline-none focus:border-accent"
          />
        </label>

        <label className="block space-y-1">
          <span className="text-[11px] text-text-muted">Slug (URL path)</span>
          <input
            type="text"
            value={slug}
            onChange={(e) => setSlug(e.target.value)}
            placeholder={resolvedSlug}
            data-testid="grid-empty-host-slug"
            className="w-full h-8 px-2.5 rounded border border-border bg-bg-inset text-text-primary focus:outline-none focus:border-accent"
          />
        </label>

        <div className="space-y-1">
          <span className="text-[11px] text-text-muted block">Initial Tab</span>
          <div className="grid grid-cols-2 gap-1.5">
            {(["empty", "terminal", "webview", "vscode"] as const).map((opt) => (
              <Control
                key={opt}
                variant="toggle"
                type="button"
                pressed={starter === opt}
                base="px-2.5 py-1.5 rounded border text-left font-mono text-[11px]"
                onClick={() => setStarter(opt)}
              >
                {opt === "empty" ? "Empty Workspace" : `${surfaceKindMeta(opt).label} Tab`}
              </Control>
            ))}
          </div>
        </div>

        <Control
          variant="wide"
          type="submit"
          disabled={busy}
          data-testid="grid-empty-host-submit"
          className="w-full py-2 border-accent text-accent hover:bg-accent/10 justify-center"
        >
          {busy ? "Creating…" : "Create Grid Workspace"}
        </Control>
      </form>
    </div>
  );
}

export function GridEmptyWorkspace({
  workspace,
  muxRunning,
  busy = false,
  onCreateTab,
}: {
  workspace: WorkspaceDoc;
  muxRunning: boolean;
  busy?: boolean;
  onCreateTab: (kind: SurfaceKind | "empty") => void;
}) {
  return (
    <div
      data-testid="grid-empty-workspace"
      className="h-full w-full flex items-center justify-center p-6 bg-bg-primary overflow-auto"
    >
      <div className="max-w-lg w-full rounded border border-border bg-bg-card p-5 space-y-4 font-mono text-xs">
        <div className="flex items-start justify-between gap-2">
          <div>
            <h2 className="text-sm font-semibold text-text-primary">{workspace.name}</h2>
            <div className="text-[11px] text-text-muted mt-0.5">
              {workspace.slug} · {workspace.id}
            </div>
          </div>
          <span
            data-testid="grid-mux-status-badge"
            data-mux-running={muxRunning ? "true" : "false"}
            className={`px-2 py-0.5 rounded border text-[11px] ${
              muxRunning
                ? "border-accent/50 bg-accent/10 text-accent"
                : "border-border bg-bg-inset text-text-muted"
            }`}
          >
            {muxRunning ? "hexomuxd: running" : "hexomuxd: stopped (lazy)"}
          </span>
        </div>

        <p className="text-text-secondary leading-relaxed">
          This workspace has zero tabs. Open a Webview, VS Code, or GUI tab without starting{" "}
          <span className="text-text-primary">hexomuxd</span>, or launch a Terminal tab to
          lazy-start the workspace daemon.
        </p>

        <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
          {(["terminal", "webview", "vscode", "gui"] as SurfaceKind[]).map((kind) => {
            const meta = surfaceKindMeta(kind);
            return (
              <Control
                key={kind}
                variant="wide"
                type="button"
                disabled={busy}
                data-testid={`grid-empty-ws-new-${kind}`}
                onClick={() => onCreateTab(kind)}
                className="px-3 py-2 justify-start gap-2"
              >
                <span className="text-text-muted">{meta.glyph}</span>
                <span>+ {meta.label}</span>
              </Control>
            );
          })}
          <Control
            variant="wide"
            type="button"
            disabled={busy}
            data-testid="grid-empty-ws-new-empty"
            onClick={() => onCreateTab("empty")}
            className="px-3 py-2 justify-start gap-2"
          >
            <span className="text-text-muted">□</span>
            <span>+ Empty Tab</span>
          </Control>
        </div>
      </div>
    </div>
  );
}

export function GridEmptyTab({
  tab,
  detachedResources = [],
  busy = false,
  onAddSurface,
  onAttachResource,
}: {
  tab: Tab;
  detachedResources?: ReconciledResource[];
  busy?: boolean;
  onAddSurface: (kind: SurfaceKind) => void;
  onAttachResource: (resId: string) => void;
}) {
  return (
    <div
      data-testid="grid-empty-tab"
      className="h-full w-full flex items-center justify-center p-6 bg-bg-primary overflow-auto"
    >
      <div className="max-w-md w-full rounded border border-border bg-bg-card p-5 space-y-4 font-mono text-xs">
        <div>
          <h2 className="text-sm font-semibold text-text-primary">{tab.title}</h2>
          <div className="text-[11px] text-text-muted mt-0.5">{tab.id} · Empty tab</div>
        </div>

        <div className="grid grid-cols-2 gap-2">
          {(["terminal", "webview", "vscode", "gui"] as SurfaceKind[]).map((kind) => {
            const meta = surfaceKindMeta(kind);
            return (
              <Control
                key={kind}
                variant="wide"
                type="button"
                disabled={busy}
                data-testid={`grid-empty-tab-add-${kind}`}
                onClick={() => onAddSurface(kind)}
                className="px-3 py-2 justify-start gap-2"
              >
                <span className="text-text-muted">{meta.glyph}</span>
                <span>+ {meta.label}</span>
              </Control>
            );
          })}
        </div>

        {detachedResources.length > 0 && (
          <div className="space-y-1.5 pt-2 border-t border-border">
            <div className="text-[11px] uppercase tracking-wider text-text-muted">
              Attach Detached Resource
            </div>
            {detachedResources.map((res) => (
              <Control
                key={res.id}
                variant="wide"
                type="button"
                disabled={busy}
                onClick={() => onAttachResource(res.id)}
                className="w-full px-3 py-1.5 justify-between"
              >
                <span>
                  {res.kind} {res.terminal?.terminal_id ? `#${res.terminal.terminal_id}` : res.id}
                </span>
                <span className="text-accent">Attach</span>
              </Control>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
