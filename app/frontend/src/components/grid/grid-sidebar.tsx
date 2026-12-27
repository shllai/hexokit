import { useEffect, useRef, useState } from "react";
import { Control } from "@/components/control";
import { collectGridSurfaces, surfaceKindMeta } from "@/lib/grid-layout";
import type {
  ClosedEntry,
  ReconciledHost,
  ReconciledWorkspace,
  SurfaceKind,
  Tab,
} from "@/types/grid";
import { slugifyWorkspaceName } from "./grid-empty-states";

export interface GridSidebarProps {
  hostData: ReconciledHost | null;
  workspaceData: ReconciledWorkspace | null;
  activeTabId: string | null;
  hoveredDropTabId: string | null;
  mutating?: boolean;
  onSelectWorkspace: (slugOrId: string) => void;
  onCreateWorkspace: (slug: string, name: string) => void;
  onRenameWorkspace: (wsId: string, name: string) => void;
  onDeleteWorkspace: (wsId: string) => void;
  onSelectTab: (tabId: string) => void;
  onCreateTab: (kind: SurfaceKind | "empty") => void;
  onReorderTabs: (tabOrder: string[]) => void;
  onRenameTab: (tabId: string, title: string) => void;
  onRequestCloseTab: (tab: Tab, forceConfirm: boolean) => void;
  onAttachDetached: (resId: string) => void;
  onAdoptUnattached: (muxId: string, terminalId: number, incarnation: number) => void;
  onTerminateDetached: (resId: string) => void;
  closedEntries: ClosedEntry[];
  onReopenClosed: (closedId: string) => void;
}

export function GridSidebar({
  hostData,
  workspaceData,
  activeTabId,
  hoveredDropTabId,
  mutating = false,
  onSelectWorkspace,
  onCreateWorkspace,
  onRenameWorkspace,
  onDeleteWorkspace,
  onSelectTab,
  onCreateTab,
  onReorderTabs,
  onRenameTab,
  onRequestCloseTab,
  onAttachDetached,
  onAdoptUnattached,
  onTerminateDetached,
  closedEntries,
  onReopenClosed,
}: GridSidebarProps) {
  const workspace = workspaceData?.workspace ?? null;

  const [newWsOpen, setNewWsOpen] = useState(false);
  const [newWsName, setNewWsName] = useState("");
  const [newWsSlug, setNewWsSlug] = useState("");

  const [editingWsId, setEditingWsId] = useState<string | null>(null);
  const [editingWsName, setEditingWsName] = useState("");

  const [editingTabId, setEditingTabId] = useState<string | null>(null);
  const [editingTabTitle, setEditingTabTitle] = useState("");

  const [newTabMenuOpen, setNewTabMenuOpen] = useState(false);
  const newTabWrapRef = useRef<HTMLDivElement>(null);

  const tabRowRefs = useRef<Map<string, HTMLDivElement>>(new Map());
  const [dragReorderTargetId, setDragReorderTargetId] = useState<string | null>(null);

  useEffect(() => {
    if (!newTabMenuOpen) return;
    const onDocDown = (e: MouseEvent) => {
      if (newTabWrapRef.current && !newTabWrapRef.current.contains(e.target as Node)) {
        setNewTabMenuOpen(false);
      }
    };
    document.addEventListener("mousedown", onDocDown);
    return () => document.removeEventListener("mousedown", onDocDown);
  }, [newTabMenuOpen]);

  const handleTabGripPointerDown = (
    e: React.PointerEvent<HTMLSpanElement>,
    tabId: string,
  ) => {
    if (!workspace || workspace.tab_order.length < 2 || e.button !== 0) return;
    e.preventDefault();
    e.stopPropagation();

    const order = workspace.tab_order;
    let latestOrder = [...order];

    const onMove = (mv: PointerEvent) => {
      let targetId: string | null = null;
      for (const id of order) {
        const row = tabRowRefs.current.get(id);
        if (!row) continue;
        const r = row.getBoundingClientRect();
        if (mv.clientY >= r.top && mv.clientY <= r.bottom) {
          targetId = id;
          break;
        }
      }
      setDragReorderTargetId(targetId);
      if (targetId && targetId !== tabId) {
        const next = [...order];
        const fromIdx = next.indexOf(tabId);
        const toIdx = next.indexOf(targetId);
        if (fromIdx >= 0 && toIdx >= 0) {
          const [moved] = next.splice(fromIdx, 1);
          next.splice(toIdx, 0, moved);
          latestOrder = next;
        }
      }
    };

    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      setDragReorderTargetId(null);
      const changed = latestOrder.some((id, i) => id !== order[i]);
      if (changed) {
        onReorderTabs(latestOrder);
      }
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  };

  const detachedResources = workspaceData?.detached_resources ?? [];
  const unattachedTerminals = workspaceData?.unattached_terminals ?? [];

  return (
    <aside
      data-testid="grid-sidebar"
      className="h-full w-full flex flex-col bg-bg-chrome border-r border-border font-mono text-xs select-none overflow-hidden"
    >
      {/* Workspaces section */}
      <div className="p-2.5 border-b border-border space-y-2 shrink-0">
        <div className="flex items-center justify-between gap-2">
          <span className="text-[10px] uppercase tracking-wider text-text-muted">
            Workspaces
          </span>
          <Control
            variant="wide"
            type="button"
            data-testid="grid-sidebar-new-workspace-btn"
            onClick={() => setNewWsOpen((v) => !v)}
            className="px-2 py-0.5 text-[11px] min-h-[24px] coarse:min-h-[36px]"
          >
            {newWsOpen ? "Cancel" : "+ Workspace"}
          </Control>
        </div>

        {newWsOpen && (
          <form
            data-testid="grid-sidebar-new-workspace-form"
            onSubmit={(e) => {
              e.preventDefault();
              const trimmedName = newWsName.trim() || newWsSlug.trim() || "Workspace";
              const slug = newWsSlug.trim() || slugifyWorkspaceName(trimmedName);
              onCreateWorkspace(slug, trimmedName);
              setNewWsName("");
              setNewWsSlug("");
              setNewWsOpen(false);
            }}
            className="space-y-1.5 rounded border border-border bg-bg-card p-2"
          >
            <input
              type="text"
              value={newWsName}
              onChange={(e) => setNewWsName(e.target.value)}
              placeholder="Workspace name"
              data-testid="grid-new-ws-name-input"
              className="w-full h-7 px-2 rounded border border-border bg-bg-inset text-text-primary text-xs focus:outline-none focus:border-accent"
            />
            <input
              type="text"
              value={newWsSlug}
              onChange={(e) => setNewWsSlug(e.target.value)}
              placeholder={newWsName ? slugifyWorkspaceName(newWsName) : "slug (optional)"}
              data-testid="grid-new-ws-slug-input"
              className="w-full h-7 px-2 rounded border border-border bg-bg-inset text-text-primary text-xs focus:outline-none focus:border-accent"
            />
            <Control
              variant="wide"
              type="submit"
              disabled={mutating}
              data-testid="grid-new-ws-submit"
              className="w-full py-1 justify-center border-accent text-accent"
            >
              Create Empty Workspace
            </Control>
          </form>
        )}

        <div className="space-y-1 max-h-40 overflow-y-auto">
          {(hostData?.workspaces ?? []).map((ws) => {
            const isActive = workspace?.id === ws.id;
            const isEditing = editingWsId === ws.id;
            return (
              <div
                key={ws.id}
                data-testid={`grid-workspace-item-${ws.slug}`}
                className={`group flex items-center justify-between gap-1.5 px-2 py-1 rounded border transition-colors ${
                  isActive
                    ? "bg-bg-primary border-accent/60 text-text-primary"
                    : "bg-transparent border-transparent hover:bg-bg-card text-text-secondary"
                }`}
              >
                {isEditing ? (
                  <input
                    type="text"
                    autoFocus
                    value={editingWsName}
                    onChange={(e) => setEditingWsName(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        const trimmed = editingWsName.trim();
                        if (trimmed) onRenameWorkspace(ws.id, trimmed);
                        setEditingWsId(null);
                      } else if (e.key === "Escape") {
                        setEditingWsId(null);
                      }
                    }}
                    onBlur={() => setEditingWsId(null)}
                    className="flex-1 min-w-0 h-6 px-1.5 rounded border border-accent bg-bg-inset text-xs text-text-primary"
                  />
                ) : (
                  <button
                    type="button"
                    onClick={() => onSelectWorkspace(ws.slug)}
                    className="flex-1 min-w-0 text-left flex items-center justify-between gap-1.5 min-h-[24px] coarse:min-h-[36px]"
                  >
                    <span className="truncate font-medium">{ws.name}</span>
                    <span className="flex items-center gap-1 shrink-0 text-[10px] text-text-muted">
                      <span>{ws.tab_count}t</span>
                      <span
                        className={`px-1 rounded border ${
                          ws.mux_running
                            ? "border-accent/50 text-accent"
                            : "border-border text-text-muted"
                        }`}
                      >
                        {ws.mux_running ? "live" : "idle"}
                      </span>
                    </span>
                  </button>
                )}

                {isActive && !isEditing && (
                  <div className="flex items-center gap-0.5 shrink-0">
                    <button
                      type="button"
                      title="Rename workspace"
                      aria-label="Rename workspace"
                      onClick={() => {
                        setEditingWsId(ws.id);
                        setEditingWsName(ws.name);
                      }}
                      className="px-1 text-[10px] text-text-muted hover:text-text-primary"
                    >
                      ✎
                    </button>
                    {!workspace?.protected && (
                      <button
                        type="button"
                        title="Delete workspace"
                        aria-label="Delete workspace"
                        onClick={() => onDeleteWorkspace(ws.id)}
                        className="px-1 text-[10px] text-text-muted hover:text-red-400"
                      >
                        ×
                      </button>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>

      {/* Tabs + Trays scrollable body */}
      <div className="flex-1 min-h-0 overflow-y-auto p-2.5 space-y-4">
        {workspace && (
          <div className="space-y-1.5">
            <div ref={newTabWrapRef} className="flex items-center justify-between gap-2 relative">
              <span className="text-[10px] uppercase tracking-wider text-text-muted">
                Tabs ({workspace.tab_order.length})
              </span>
              <Control
                variant="wide"
                type="button"
                aria-expanded={newTabMenuOpen}
                data-testid="grid-sidebar-new-tab-btn"
                onClick={() => setNewTabMenuOpen((v) => !v)}
                className="px-2 py-0.5 text-[11px] min-h-[24px] coarse:min-h-[36px]"
              >
                + New Tab ▾
              </Control>

              {newTabMenuOpen && (
                <div
                  data-testid="grid-sidebar-new-tab-menu"
                  className="absolute right-0 top-full mt-1 z-40 w-44 rounded border border-border bg-bg-card shadow-lg py-1"
                >
                  {(["terminal", "webview", "vscode", "gui"] as SurfaceKind[]).map((kind) => {
                    const meta = surfaceKindMeta(kind);
                    return (
                      <Control
                        key={kind}
                        variant="menu-row"
                        type="button"
                        data-testid={`grid-sidebar-create-tab-${kind}`}
                        onClick={() => {
                          setNewTabMenuOpen(false);
                          onCreateTab(kind);
                        }}
                      >
                        <span className="text-text-muted w-5">{meta.glyph}</span>
                        <span>{meta.label}</span>
                      </Control>
                    );
                  })}
                  <Control
                    variant="menu-row"
                    type="button"
                    data-testid="grid-sidebar-create-tab-empty"
                    onClick={() => {
                      setNewTabMenuOpen(false);
                      onCreateTab("empty");
                    }}
                  >
                    <span className="text-text-muted w-5">□</span>
                    <span>Empty Tab</span>
                  </Control>
                </div>
              )}
            </div>

            <div className="space-y-1">
              {workspace.tab_order.map((tabId) => {
                const tab = workspace.tabs[tabId];
                if (!tab) return null;
                const isActive = tab.id === activeTabId;
                const isDropHover = hoveredDropTabId === tab.id;
                const isReorderHover = dragReorderTargetId === tab.id;
                const sfcIds = collectGridSurfaces(tab.layout);
                const isEditing = editingTabId === tab.id;

                return (
                  <div
                    key={tab.id}
                    ref={(el) => {
                      if (el) tabRowRefs.current.set(tab.id, el);
                      else tabRowRefs.current.delete(tab.id);
                    }}
                    data-grid-tab-drop={tab.id}
                    data-drop-hover={isDropHover ? "true" : "false"}
                    data-testid={`grid-sidebar-tab-${tab.id}`}
                    className={`rounded border px-1.5 py-1 transition-colors ${
                      isDropHover
                        ? "bg-accent/20 border-accent text-text-primary"
                        : isActive
                          ? "bg-bg-primary border-accent/60 text-text-primary"
                          : "bg-transparent border-transparent hover:bg-bg-card text-text-secondary"
                    } ${isReorderHover ? "ring-1 ring-accent" : ""}`}
                  >
                    <div className="flex items-center gap-1 min-h-[26px] coarse:min-h-[36px]">
                      <span
                        title="Drag to reorder tab"
                        onPointerDown={(e) => handleTabGripPointerDown(e, tab.id)}
                        className="cursor-grab text-text-muted hover:text-text-primary px-0.5 shrink-0"
                      >
                        ⋮⋮
                      </span>

                      {isEditing ? (
                        <input
                          type="text"
                          autoFocus
                          value={editingTabTitle}
                          onChange={(e) => setEditingTabTitle(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === "Enter") {
                              const trimmed = editingTabTitle.trim();
                              if (trimmed) onRenameTab(tab.id, trimmed);
                              setEditingTabId(null);
                            } else if (e.key === "Escape") {
                              setEditingTabId(null);
                            }
                          }}
                          onBlur={() => setEditingTabId(null)}
                          className="flex-1 min-w-0 h-6 px-1.5 rounded border border-accent bg-bg-inset text-xs text-text-primary"
                        />
                      ) : (
                        <button
                          type="button"
                          onClick={() => onSelectTab(tab.id)}
                          onDoubleClick={() => {
                            setEditingTabId(tab.id);
                            setEditingTabTitle(tab.title);
                          }}
                          className="flex-1 min-w-0 text-left flex items-center justify-between gap-1.5"
                        >
                          <span className="truncate">{tab.title}</span>
                          <span className="text-[10px] text-text-muted shrink-0">
                            {sfcIds.length}
                          </span>
                        </button>
                      )}

                      {!isEditing && (
                        <button
                          type="button"
                          title="Close tab (Shift+Click to confirm terminate)"
                          aria-label={`Close tab ${tab.title}`}
                          data-testid={`grid-sidebar-close-tab-${tab.id}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            onRequestCloseTab(tab, e.shiftKey);
                          }}
                          className="px-1 text-text-muted hover:text-red-400 shrink-0"
                        >
                          ×
                        </button>
                      )}
                    </div>

                    {tab.tags && tab.tags.length > 0 && (
                      <div className="flex flex-wrap gap-1 mt-1 pl-4">
                        {tab.tags.map((tag) => {
                          const style = workspace.tag_styles?.[tag];
                          return (
                            <span
                              key={tag}
                              className="px-1.5 py-0.2 rounded border border-border bg-bg-inset text-[10px] text-text-muted"
                              style={
                                style?.color
                                  ? { borderColor: style.color, color: style.color }
                                  : undefined
                              }
                            >
                              {tag}
                            </span>
                          );
                        })}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {/* Detached Resources & Unattached Terminals tray */}
        {(detachedResources.length > 0 || unattachedTerminals.length > 0) && (
          <div data-testid="grid-detached-tray" className="space-y-1.5 pt-2 border-t border-border">
            <div className="text-[10px] uppercase tracking-wider text-text-muted">
              Detached & Unattached ({detachedResources.length + unattachedTerminals.length})
            </div>

            {detachedResources.map((res) => {
              const meta = surfaceKindMeta(res.kind);
              const term = res.terminal;
              const label = term
                ? `${meta.label} #${term.terminal_id} (${term.state})`
                : `${meta.label} (${res.id})`;
              return (
                <div
                  key={res.id}
                  data-testid={`grid-detached-item-${res.id}`}
                  className="rounded border border-border bg-bg-card p-1.5 space-y-1"
                >
                  <div className="flex items-center justify-between gap-1 text-[11px]">
                    <span className="truncate text-text-primary">{label}</span>
                  </div>
                  <div className="flex items-center gap-1">
                    <Control
                      variant="wide"
                      type="button"
                      disabled={mutating}
                      data-testid={`grid-attach-btn-${res.id}`}
                      onClick={() => onAttachDetached(res.id)}
                      className="px-2 py-0.5 text-[10px] min-h-[22px] coarse:min-h-[34px] border-accent/60 text-accent"
                    >
                      Attach
                    </Control>
                    <Control
                      variant="confirm"
                      danger
                      type="button"
                      disabled={mutating}
                      data-testid={`grid-detached-terminate-btn-${res.id}`}
                      onClick={() => onTerminateDetached(res.id)}
                      className="px-2 py-0.5 text-[10px] min-h-[22px] coarse:min-h-[34px]"
                    >
                      Terminate
                    </Control>
                  </div>
                </div>
              );
            })}

            {unattachedTerminals.map((ut) => (
              <div
                key={`${ut.mux_id}:${ut.terminal_id}`}
                data-testid={`grid-unattached-item-${ut.terminal_id}`}
                className="rounded border border-border bg-bg-card p-1.5 flex items-center justify-between gap-1.5"
              >
                <span className="truncate text-[11px] text-text-secondary">
                  PTY #{ut.terminal_id} · inc #{ut.incarnation}
                </span>
                <Control
                  variant="wide"
                  type="button"
                  disabled={mutating}
                  data-testid={`grid-adopt-btn-${ut.terminal_id}`}
                  onClick={() => onAdoptUnattached(ut.mux_id, ut.terminal_id, ut.incarnation)}
                  className="px-2 py-0.5 text-[10px] min-h-[22px] coarse:min-h-[34px] border-accent/60 text-accent shrink-0"
                >
                  Adopt
                </Control>
              </div>
            ))}
          </div>
        )}

        {/* Recently Closed undo list */}
        {closedEntries.length > 0 && (
          <div data-testid="grid-closed-tray" className="space-y-1.5 pt-2 border-t border-border">
            <div className="text-[10px] uppercase tracking-wider text-text-muted">
              Recently Closed ({closedEntries.length})
            </div>
            {closedEntries.map((entry) => {
              const title =
                entry.kind === "tab"
                  ? entry.tab?.title || "Tab"
                  : entry.surfaces?.[0]?.title || entry.surfaces?.[0]?.kind || "Surface";
              return (
                <div
                  key={entry.id}
                  data-testid={`grid-closed-item-${entry.id}`}
                  className="flex items-center justify-between gap-1.5 px-2 py-1 rounded border border-border bg-bg-card"
                >
                  <span className="truncate text-[11px] text-text-secondary">
                    {entry.kind === "tab" ? "Tab: " : ""}
                    {title}
                  </span>
                  <Control
                    variant="wide"
                    type="button"
                    disabled={mutating}
                    data-testid={`grid-reopen-btn-${entry.id}`}
                    onClick={() => onReopenClosed(entry.id)}
                    className="px-2 py-0.5 text-[10px] min-h-[22px] coarse:min-h-[34px] shrink-0"
                  >
                    Reopen
                  </Control>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </aside>
  );
}
