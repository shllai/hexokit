import { useEffect, useRef, useState } from "react";
import { Control } from "@/components/control";
import { CloseIcon, NotePencilIcon } from "@/components/sidebar/icons";
import { StatusDot } from "@/components/status-dot";
import { TypedLabel } from "@/components/typed-label";
import { useGridSidebarLaunchers } from "@/hooks/use-grid-sidebar-launchers";
import { collectGridSurfaces, surfaceKindMeta } from "@/lib/grid-layout";
import {
  gridTabToWindowInfo,
  isGridTabTerminalBacked,
  primaryNonTerminalKind,
} from "@/lib/grid-sidebar-adapter";
import { markWindowRead, resolveUnreadState, useWindowUnread } from "@/lib/tab-unread";
import type {
  ClosedEntry,
  ReconciledHost,
  ReconciledHostWorkspace,
  ReconciledSurface,
  ReconciledWorkspace,
  SurfaceKind,
  Tab,
  WorkspaceDoc,
} from "@/types/grid";
import { slugifyWorkspaceName } from "./grid-empty-states";
import {
  GridSidebarLauncherOverlays,
  GridSidebarLauncherProvider,
  GridTabNewButton,
  GridWorkspaceNewButton,
} from "./grid-sidebar-launchers";
import { GridSidebarPlans } from "./grid-sidebar-plans";

export const GRID_TAB_REORDER_MIME = "application/x-grid-tab-reorder";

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

const HOVER_CLUSTER_CLASS =
  "group/icons absolute right-1.5 top-1/2 -translate-y-1/2 flex items-center gap-0.5 z-10 pointer-events-none group-hover:pointer-events-auto has-[:focus-visible]:pointer-events-auto coarse:pointer-events-auto";

const HOVER_BTN_BASE =
  "inline-flex items-center justify-center min-w-[22px] min-h-[22px] coarse:min-w-[32px] coarse:min-h-[32px] rounded text-text-secondary opacity-0 group-hover:opacity-100 focus-visible:opacity-100 coarse:opacity-100 transition-opacity";

const INLINE_RENAME_INPUT_CLASS =
  "flex-1 min-w-0 h-[18px] text-xs leading-none bg-transparent border border-accent-green rounded px-1 outline-none text-text-primary";

interface GridWorkspaceRowProps {
  ws: ReconciledHostWorkspace;
  isActive: boolean;
  isProtected: boolean;
  isEditing: boolean;
  editingName: string;
  inputRef: React.RefObject<HTMLInputElement | null>;
  onEditingNameChange: (next: string) => void;
  onSelect: () => void;
  onStartEdit: () => void;
  onCommitEdit: () => void;
  onCancelEdit: () => void;
  onDelete: () => void;
}

function GridWorkspaceRow({
  ws,
  isActive,
  isProtected,
  isEditing,
  editingName,
  inputRef,
  onEditingNameChange,
  onSelect,
  onStartEdit,
  onCommitEdit,
  onCancelEdit,
  onDelete,
}: GridWorkspaceRowProps) {
  const rowButtonClass = `w-full text-left flex items-center justify-between gap-1.5 py-px pl-2 pr-2 coarse:pr-16 text-xs transition-colors min-h-[24px] coarse:min-h-[36px] ${
    isActive
      ? "bg-bg-chrome-raised text-text-primary font-medium"
      : "text-text-secondary hover:text-text-primary hover:bg-bg-chrome-raised"
  }`;

  return (
    <div
      data-testid={`grid-workspace-item-${ws.slug}`}
      className="relative group"
    >
      {isEditing ? (
        <div className={rowButtonClass}>
          <input
            ref={inputRef}
            type="text"
            autoFocus
            value={editingName}
            aria-label={`Rename workspace ${ws.name}`}
            onChange={(e) => onEditingNameChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onCommitEdit();
              } else if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                onCancelEdit();
              }
            }}
            onBlur={onCommitEdit}
            onClick={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
            className={INLINE_RENAME_INPUT_CLASS}
          />
        </div>
      ) : (
        <button
          type="button"
          onClick={onSelect}
          onDoubleClick={(e) => {
            e.stopPropagation();
            onStartEdit();
          }}
          aria-current={isActive ? "true" : undefined}
          className={rowButtonClass}
        >
          <span className="truncate font-medium min-w-0 flex-1">{ws.name}</span>
          <span className="flex items-center gap-1.5 shrink-0 text-[10px] leading-none text-text-muted tabular-nums group-hover:hidden group-has-[:focus-visible]:hidden coarse:flex">
            <span>{ws.tab_count}t</span>
            <span
              aria-hidden="true"
              className={`w-1.5 h-1.5 rounded-full ${
                ws.mux_running ? "bg-accent-green" : "bg-text-muted/40"
              }`}
            />
          </span>
        </button>
      )}

      {!isEditing && (
        <div className={HOVER_CLUSTER_CLASS}>
          <button
            type="button"
            title="Rename workspace"
            aria-label={`Rename workspace ${ws.name}`}
            data-testid={`grid-sidebar-rename-ws-${ws.slug}`}
            onClick={(e) => {
              e.stopPropagation();
              onStartEdit();
            }}
            className={`${HOVER_BTN_BASE} hover:text-text-primary`}
          >
            <NotePencilIcon size={12} />
          </button>
          {!isProtected && (
            <button
              type="button"
              title="Delete workspace"
              aria-label={`Delete workspace ${ws.name}`}
              data-testid={`grid-sidebar-delete-ws-${ws.slug}`}
              onClick={(e) => {
                e.stopPropagation();
                onDelete();
              }}
              className={`${HOVER_BTN_BASE} hover:text-signal-red`}
            >
              <CloseIcon size={12} />
            </button>
          )}
        </div>
      )}
    </div>
  );
}

interface GridTabRowProps {
  tab: Tab;
  workspace: WorkspaceDoc;
  reconciledSurfaces?: Record<string, ReconciledSurface>;
  isActive: boolean;
  isDropHover: boolean;
  isDragSource: boolean;
  isReorderHover: boolean;
  canDragReorder: boolean;
  isEditing: boolean;
  editingTitle: string;
  inputRef: React.RefObject<HTMLInputElement | null>;
  onEditingTitleChange: (next: string) => void;
  onSelect: () => void;
  onStartEdit: () => void;
  onCommitEdit: () => void;
  onCancelEdit: () => void;
  onRequestClose: (forceConfirm: boolean) => void;
  onDragStart: (e: React.DragEvent<HTMLDivElement>) => void;
  onDragOver: (e: React.DragEvent<HTMLDivElement>) => void;
  onDrop: (e: React.DragEvent<HTMLDivElement>) => void;
  onDragEnd: () => void;
}

function GridTabRow({
  tab,
  workspace,
  reconciledSurfaces,
  isActive,
  isDropHover,
  isDragSource,
  isReorderHover,
  canDragReorder,
  isEditing,
  editingTitle,
  inputRef,
  onEditingTitleChange,
  onSelect,
  onStartEdit,
  onCommitEdit,
  onCancelEdit,
  onRequestClose,
  onDragStart,
  onDragOver,
  onDrop,
  onDragEnd,
}: GridTabRowProps) {
  const sfcIds = collectGridSurfaces(tab.layout);
  const terminalBacked = isGridTabTerminalBacked(tab, workspace.surfaces, reconciledSurfaces);
  const winInfo = gridTabToWindowInfo(tab, workspace, reconciledSurfaces, isActive);

  useWindowUnread(workspace.slug, tab.id);
  const isUnread = resolveUnreadState(workspace.slug, winInfo, isActive);

  const nonTermKind = terminalBacked
    ? null
    : primaryNonTerminalKind(tab, workspace.surfaces, reconciledSurfaces);
  const nonTermGlyph = nonTermKind ? surfaceKindMeta(nonTermKind).glyph : "□";

  const visibleTags = tab.tags ? tab.tags.slice(0, 2) : [];
  const overflowTagCount = tab.tags && tab.tags.length > 2 ? tab.tags.length - 2 : 0;

  const rowSurfaceClass = isDropHover
    ? "bg-accent/20 text-text-primary ring-1 ring-inset ring-accent"
    : isActive
      ? "bg-bg-chrome-raised text-text-primary font-medium"
      : "text-text-secondary hover:text-text-primary hover:bg-bg-chrome-raised";

  const rowButtonClass = `w-full text-left flex items-center gap-1.5 py-px pl-2 pr-11 coarse:pr-20 text-xs transition-colors min-h-[24px] coarse:min-h-[36px] ${rowSurfaceClass}`;

  const leadingSlot = terminalBacked ? (
    <span className="flex items-center shrink-0" data-testid="grid-tab-status-dot">
      <StatusDot win={winInfo} server={workspace.slug} isSelected={isActive} unread={isUnread} />
    </span>
  ) : (
    <span
      aria-hidden="true"
      data-testid="grid-tab-surface-glyph"
      className="w-[15px] h-[15px] inline-flex items-center justify-center shrink-0 text-[11px] leading-none text-text-secondary"
    >
      {nonTermGlyph}
    </span>
  );

  return (
    <div
      data-grid-tab-drop={tab.id}
      data-drop-hover={isDropHover ? "true" : "false"}
      data-testid={`grid-sidebar-tab-${tab.id}`}
      draggable={!isEditing && canDragReorder}
      onDragStart={onDragStart}
      onDragOver={onDragOver}
      onDrop={onDrop}
      onDragEnd={onDragEnd}
      className={`relative group${isDragSource ? " opacity-50" : ""}`}
      style={
        isReorderHover ? { boxShadow: "0 -2px 0 0 var(--color-accent)" } : undefined
      }
    >
      {isEditing ? (
        <div className={rowButtonClass}>
          {leadingSlot}
          <input
            ref={inputRef}
            type="text"
            autoFocus
            value={editingTitle}
            aria-label={`Rename tab ${tab.title}`}
            onChange={(e) => onEditingTitleChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onCommitEdit();
              } else if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                onCancelEdit();
              }
            }}
            onBlur={onCommitEdit}
            onClick={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
            className={INLINE_RENAME_INPUT_CLASS}
          />
        </div>
      ) : (
        <button
          type="button"
          onClick={() => {
            markWindowRead(workspace.slug, tab.id);
            onSelect();
          }}
          onDoubleClick={(e) => {
            e.stopPropagation();
            onStartEdit();
          }}
          aria-current={isActive ? "page" : undefined}
          className={rowButtonClass}
        >
          {leadingSlot}
          <span
            className={`truncate min-w-0 flex-1${
              isUnread ? " font-bold text-text-primary" : ""
            }`}
          >
            {tab.title}
          </span>
          {visibleTags.length > 0 && (
            <span className="shrink-0 flex items-center gap-1">
              {visibleTags.map((tag) => {
                const style = workspace.tag_styles?.[tag];
                return (
                  <span
                    key={tag}
                    className="px-1 py-0 rounded-sm border border-border bg-bg-inset text-[9.5px] leading-[13px] text-text-muted max-w-[64px] truncate"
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
              {overflowTagCount > 0 && (
                <span
                  data-testid="grid-tab-tags-overflow"
                  className="px-1 py-0 rounded-sm border border-border bg-bg-inset text-[9.5px] leading-[13px] text-text-muted shrink-0"
                >
                  +{overflowTagCount}
                </span>
              )}
            </span>
          )}
          {sfcIds.length > 1 && (
            <span className="text-[10px] leading-none text-text-muted tabular-nums shrink-0">
              {sfcIds.length}
            </span>
          )}
        </button>
      )}

      {!isEditing && (
        <>
          <span
            aria-hidden="true"
            data-testid="row-unread-slot"
            className="absolute right-1.5 coarse:right-[70px] top-1/2 -translate-y-1/2 w-3 min-h-[24px] flex items-center justify-center pointer-events-none group-hover:hidden group-has-[:focus-visible]:hidden"
          >
            {isUnread && (
              <span
                data-testid="row-unread-dot"
                className="w-1.5 h-1.5 rounded-full bg-accent-green"
              />
            )}
          </span>

          <div className={HOVER_CLUSTER_CLASS}>
            <button
              type="button"
              title="Rename tab"
              aria-label={`Rename tab ${tab.title}`}
              data-testid={`grid-sidebar-rename-tab-${tab.id}`}
              onClick={(e) => {
                e.stopPropagation();
                onStartEdit();
              }}
              className={`${HOVER_BTN_BASE} hover:text-text-primary`}
            >
              <NotePencilIcon size={12} />
            </button>
            <button
              type="button"
              title="Close tab (Shift+Click to confirm terminate)"
              aria-label={`Close tab ${tab.title}`}
              data-testid={`grid-sidebar-close-tab-${tab.id}`}
              onClick={(e) => {
                e.stopPropagation();
                onRequestClose(e.shiftKey);
              }}
              className={`${HOVER_BTN_BASE} hover:text-signal-red`}
            >
              <CloseIcon size={12} />
            </button>
          </div>
        </>
      )}
    </div>
  );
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
  const activeTab = workspace && activeTabId ? (workspace.tabs[activeTabId] ?? null) : null;

  const [newWsName, setNewWsName] = useState("");
  const [newWsSlug, setNewWsSlug] = useState("");

  const [editingWsId, setEditingWsId] = useState<string | null>(null);
  const [editingWsName, setEditingWsName] = useState("");
  const wsInputRef = useRef<HTMLInputElement | null>(null);
  const wsOriginalNameRef = useRef("");
  const wsEditSettledRef = useRef(true);

  const [editingTabId, setEditingTabId] = useState<string | null>(null);
  const [editingTabTitle, setEditingTabTitle] = useState("");
  const tabInputRef = useRef<HTMLInputElement | null>(null);
  const tabOriginalTitleRef = useRef("");
  const tabEditSettledRef = useRef(true);

  const dragSourceTabIdRef = useRef<string | null>(null);
  const [dragSourceTabId, setDragSourceTabId] = useState<string | null>(null);
  const [dragReorderTargetId, setDragReorderTargetId] = useState<string | null>(null);

  const launchers = useGridSidebarLaunchers({
    hostData,
    workspace,
    activeTab,
    closedEntries,
    onSelectWorkspace,
    onCreateWorkspace,
    onCreateTab,
    onReopenClosed,
  });

  useEffect(() => {
    if (editingWsId && wsInputRef.current) {
      wsInputRef.current.focus();
      wsInputRef.current.select();
    }
  }, [editingWsId]);

  useEffect(() => {
    if (editingTabId && tabInputRef.current) {
      tabInputRef.current.focus();
      tabInputRef.current.select();
    }
  }, [editingTabId]);

  const startRenameWorkspace = (ws: ReconciledHostWorkspace) => {
    wsOriginalNameRef.current = ws.name;
    wsEditSettledRef.current = false;
    setEditingWsId(ws.id);
    setEditingWsName(ws.name);
  };

  const commitRenameWorkspace = () => {
    if (wsEditSettledRef.current || !editingWsId) return;
    wsEditSettledRef.current = true;
    const id = editingWsId;
    const trimmed = editingWsName.trim();
    const original = wsOriginalNameRef.current;
    setEditingWsId(null);
    if (trimmed && trimmed !== original) {
      onRenameWorkspace(id, trimmed);
    }
  };

  const cancelRenameWorkspace = () => {
    if (wsEditSettledRef.current) return;
    wsEditSettledRef.current = true;
    setEditingWsId(null);
  };

  const startRenameTab = (tab: Tab) => {
    tabOriginalTitleRef.current = tab.title;
    tabEditSettledRef.current = false;
    setEditingTabId(tab.id);
    setEditingTabTitle(tab.title);
  };

  const commitRenameTab = () => {
    if (tabEditSettledRef.current || !editingTabId) return;
    tabEditSettledRef.current = true;
    const id = editingTabId;
    const trimmed = editingTabTitle.trim();
    const original = tabOriginalTitleRef.current;
    setEditingTabId(null);
    if (trimmed && trimmed !== original) {
      onRenameTab(id, trimmed);
    }
  };

  const cancelRenameTab = () => {
    if (tabEditSettledRef.current) return;
    tabEditSettledRef.current = true;
    setEditingTabId(null);
  };

  const detachedResources = workspaceData?.detached_resources ?? [];
  const unattachedTerminals = workspaceData?.unattached_terminals ?? [];

  return (
    <GridSidebarLauncherProvider
      actions={launchers.gridLauncherActions}
      workspace={workspace}
    >
      <aside
        data-testid="grid-sidebar"
        aria-label="Grid navigation"
        className="h-full w-full flex flex-col bg-bg-chrome font-mono text-xs select-none overflow-hidden"
      >
        <GridSidebarPlans />

        {/* Workspaces section */}
        <div className="border-t-[3px] border-border shrink-0 flex flex-col">
          <div className="flex items-center justify-between gap-1.5 w-full pl-2 pr-1.5 py-1 text-xs text-text-secondary shrink-0 border-b border-border">
            <TypedLabel text="Workspaces" className="font-bold uppercase tracking-wide" />
            <GridWorkspaceNewButton
              onFallbackClick={() => launchers.setCustomWsOpen((v) => !v)}
            />
          </div>

          {launchers.customWsOpen && (
            <form
              data-testid="grid-sidebar-new-workspace-form"
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  launchers.setCustomWsOpen(false);
                }
              }}
              onSubmit={(e) => {
                e.preventDefault();
                const trimmedName = newWsName.trim() || newWsSlug.trim() || "Workspace";
                const slug = newWsSlug.trim() || slugifyWorkspaceName(trimmedName);
                onCreateWorkspace(slug, trimmedName);
                setNewWsName("");
                setNewWsSlug("");
                launchers.setCustomWsOpen(false);
              }}
              className="m-1.5 space-y-1.5 rounded border border-border bg-bg-card p-2"
            >
              <input
                type="text"
                autoFocus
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
              <div className="flex items-center gap-1.5">
                <Control
                  variant="confirm"
                  type="button"
                  onClick={() => launchers.setCustomWsOpen(false)}
                  className="px-2 py-1 text-[11px]"
                >
                  Cancel
                </Control>
                <Control
                  variant="wide"
                  type="submit"
                  disabled={mutating}
                  data-testid="grid-new-ws-submit"
                  className="flex-1 py-1 justify-center border-accent text-accent"
                >
                  Create Empty Workspace
                </Control>
              </div>
            </form>
          )}

          <div className="max-h-40 overflow-y-auto">
            {(hostData?.workspaces ?? []).map((ws) => {
              const isActive = workspace?.id === ws.id;
              const isProtected = Boolean(isActive && workspace?.protected);
              return (
                <GridWorkspaceRow
                  key={ws.id}
                  ws={ws}
                  isActive={isActive}
                  isProtected={isProtected}
                  isEditing={editingWsId === ws.id}
                  editingName={editingWsName}
                  inputRef={wsInputRef}
                  onEditingNameChange={setEditingWsName}
                  onSelect={() => onSelectWorkspace(ws.slug)}
                  onStartEdit={() => startRenameWorkspace(ws)}
                  onCommitEdit={commitRenameWorkspace}
                  onCancelEdit={cancelRenameWorkspace}
                  onDelete={() => onDeleteWorkspace(ws.id)}
                />
              );
            })}
          </div>
        </div>

        {/* Tabs + Trays scrollable body */}
        <div className="border-t-[3px] border-border flex flex-col flex-1 min-h-0">
          {workspace && (
            <div className="flex items-center justify-between gap-1.5 w-full pl-2 pr-1.5 py-1 text-xs text-text-secondary shrink-0 border-b border-border">
              <TypedLabel
                text={`Tabs (${workspace.tab_order.length})`}
                className="font-bold uppercase tracking-wide"
              />
              <GridTabNewButton onFallbackClick={() => onCreateTab("terminal")} />
            </div>
          )}

          <div className="flex-1 min-h-0 overflow-y-auto">
            {workspace && (
              <div>
                {workspace.tab_order.map((tabId) => {
                  const tab = workspace.tabs[tabId];
                  if (!tab) return null;
                  const canReorder = workspace.tab_order.length >= 2;
                  return (
                    <GridTabRow
                      key={tab.id}
                      tab={tab}
                      workspace={workspace}
                      reconciledSurfaces={workspaceData?.surfaces}
                      isActive={tab.id === activeTabId}
                      isDropHover={hoveredDropTabId === tab.id}
                      isDragSource={dragSourceTabId === tab.id}
                      isReorderHover={dragReorderTargetId === tab.id}
                      canDragReorder={canReorder}
                      isEditing={editingTabId === tab.id}
                      editingTitle={editingTabTitle}
                      inputRef={tabInputRef}
                      onEditingTitleChange={setEditingTabTitle}
                      onSelect={() => onSelectTab(tab.id)}
                      onStartEdit={() => startRenameTab(tab)}
                      onCommitEdit={commitRenameTab}
                      onCancelEdit={cancelRenameTab}
                      onRequestClose={(forceConfirm) => onRequestCloseTab(tab, forceConfirm)}
                      onDragStart={(e) => {
                        if (editingTabId === tab.id || !canReorder) {
                          e.preventDefault();
                          return;
                        }
                        dragSourceTabIdRef.current = tab.id;
                        setDragSourceTabId(tab.id);
                        e.dataTransfer.effectAllowed = "move";
                        e.dataTransfer.setData(GRID_TAB_REORDER_MIME, tab.id);
                      }}
                      onDragOver={(e) => {
                        const srcId = dragSourceTabIdRef.current;
                        const hasMime =
                          e.dataTransfer?.types?.includes(GRID_TAB_REORDER_MIME) ?? false;
                        if (!srcId && !hasMime) return;
                        // Prevent default even on self-target so HTML5 DnD never triggers snap-back.
                        e.preventDefault();
                        if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
                        if (srcId === tab.id) {
                          setDragReorderTargetId((prev) => (prev === null ? prev : null));
                          return;
                        }
                        setDragReorderTargetId((prev) => (prev === tab.id ? prev : tab.id));
                      }}
                      onDrop={(e) => {
                        const draggedId =
                          dragSourceTabIdRef.current ||
                          e.dataTransfer?.getData(GRID_TAB_REORDER_MIME) ||
                          "";
                        dragSourceTabIdRef.current = null;
                        setDragSourceTabId(null);
                        setDragReorderTargetId(null);
                        if (!draggedId || draggedId === tab.id) return;
                        e.preventDefault();
                        const nextOrder = [...workspace.tab_order];
                        const fromIdx = nextOrder.indexOf(draggedId);
                        const toIdx = nextOrder.indexOf(tab.id);
                        if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return;
                        const [moved] = nextOrder.splice(fromIdx, 1);
                        nextOrder.splice(toIdx, 0, moved);
                        onReorderTabs(nextOrder);
                      }}
                      onDragEnd={() => {
                        dragSourceTabIdRef.current = null;
                        setDragSourceTabId(null);
                        setDragReorderTargetId(null);
                      }}
                    />
                  );
                })}
              </div>
            )}

            {/* Detached Resources & Unattached Terminals tray */}
            {(detachedResources.length > 0 || unattachedTerminals.length > 0) && (
              <div
                data-testid="grid-detached-tray"
                className="space-y-1.5 px-2 py-2 border-t border-border"
              >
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
                      onClick={() =>
                        onAdoptUnattached(ut.mux_id, ut.terminal_id, ut.incarnation)
                      }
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
              <div
                data-testid="grid-closed-tray"
                className="space-y-1.5 px-2 py-2 border-t border-border"
              >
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
        </div>

        <GridSidebarLauncherOverlays
          workspaceLauncherRef={launchers.workspaceLauncherRef}
          tabLauncherRef={launchers.tabLauncherRef}
          workspace={workspace}
          servers={launchers.serverSlugs}
          sessionsByServer={launchers.launcherSessionsByServer}
          machinePresetInfo={launchers.machinePresetInfo}
          renderWorkspaceLauncher={!launchers.hasAppWorkspaceLauncher}
          onOpenNewSheet={launchers.handleOpenNewSheet}
          onCreateWorkspace={launchers.handleWorkspaceLaunchCreate}
          onJumpWorkspace={launchers.handleWorkspaceJump}
          onCreateTab={onCreateTab}
          onWorkspacePhaseChange={launchers.handleWorkspacePhaseChange}
          onTabPhaseChange={launchers.handleTabPhaseChange}
        />
      </aside>
    </GridSidebarLauncherProvider>
  );
}
