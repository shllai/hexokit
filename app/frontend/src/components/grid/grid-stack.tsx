import type { ReactNode } from "react";
import { useEffect, useRef, useState } from "react";
import { Control } from "@/components/control";
import { POPOVER_SECTION_LABEL, POPOVER_SHELL } from "@/components/controls";
import { Tip } from "@/components/tip";
import {
  LinkGlyph,
  MoreGlyph,
  SendHomeGlyph,
  SplitHorizontalGlyph,
  SplitVerticalGlyph,
  TileCloseGlyph,
  ZoomGlyph,
} from "@/components/top-bar-icons";
import { useOccludes } from "@/hooks/use-occludes";
import {
  reorderSurfaceInArray,
  surfaceKindMeta,
} from "@/lib/grid-layout";
import type {
  LayoutStackNode,
  ReconciledResource,
  ReconciledSurface,
  Resource,
  SplitDir,
  Surface,
  SurfaceKind,
  Tab,
} from "@/types/grid";
import { GridSurfaceView } from "./surfaces/grid-surface-view";

export function AddSurfaceGlyph() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 24 24"
      data-icon="add-surface"
      aria-hidden="true"
      className="shrink-0"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M12 5v14" />
      <path d="M5 12h14" />
    </svg>
  );
}

const SURFACE_KINDS: SurfaceKind[] = ["terminal", "webview", "vscode", "gui"];

export function GridAddSurfaceMenuItems({
  stackId,
  detachedResources = [],
  getKindTestId,
  onAddSurface,
  onAttachResource,
  onCloseMenu,
}: {
  stackId: string;
  detachedResources?: ReconciledResource[];
  getKindTestId?: (kind: SurfaceKind) => string;
  onAddSurface: (stackId: string, kind: SurfaceKind) => void;
  onAttachResource: (stackId: string, resourceId: string) => void;
  onCloseMenu: () => void;
}) {
  return (
    <>
      <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
        Add Surface
      </div>
      {SURFACE_KINDS.map((kind) => {
        const meta = surfaceKindMeta(kind);
        return (
          <Control
            key={kind}
            variant="menu-row"
            type="button"
            data-testid={getKindTestId?.(kind)}
            onClick={() => {
              onCloseMenu();
              onAddSurface(stackId, kind);
            }}
          >
            <span className="text-text-muted w-5">{meta.glyph}</span>
            <span>{meta.label}</span>
          </Control>
        );
      })}

      {detachedResources.length > 0 && (
        <>
          <div className="my-1 border-t border-border" />
          <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
            Attach Detached
          </div>
          {detachedResources.map((res) => (
            <Control
              key={res.id}
              variant="menu-row"
              type="button"
              onClick={() => {
                onCloseMenu();
                onAttachResource(stackId, res.id);
              }}
            >
              <span className="text-accent">
                <SendHomeGlyph />
              </span>
              <span className="truncate">
                {res.kind} (
                {res.terminal?.terminal_id ? `#${res.terminal.terminal_id}` : res.id})
              </span>
            </Control>
          ))}
        </>
      )}
    </>
  );
}

export function GridSurfaceActionsMenuItems({
  surfaceId,
  otherTabs,
  leadingContent,
  onMoveSurfaceToTab,
  onCopySurfaceLink,
  onDetachSurface,
  onRequestTerminateSurface,
  onCloseMenu,
}: {
  surfaceId: string;
  otherTabs: Tab[];
  leadingContent?: ReactNode;
  onMoveSurfaceToTab: (surfaceId: string, targetTabId: string) => void;
  onCopySurfaceLink: (surfaceId: string) => void;
  onDetachSurface: (surfaceId: string) => void;
  onRequestTerminateSurface: (surfaceId: string) => void;
  onCloseMenu: () => void;
}) {
  return (
    <>
      {leadingContent}

      {otherTabs.length > 0 && (
        <>
          {leadingContent && <div className="my-1 border-t border-border" />}
          <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
            Move to Tab
          </div>
          {otherTabs.map((t) => (
            <Control
              key={t.id}
              variant="menu-row"
              type="button"
              onClick={() => {
                onCloseMenu();
                onMoveSurfaceToTab(surfaceId, t.id);
              }}
            >
              <SendHomeGlyph />
              <span className="truncate">{t.title}</span>
            </Control>
          ))}
        </>
      )}

      {(leadingContent || otherTabs.length > 0) && (
        <div className="my-1 border-t border-border" />
      )}
      <Control
        variant="menu-row"
        type="button"
        onClick={() => {
          onCloseMenu();
          onCopySurfaceLink(surfaceId);
        }}
      >
        <LinkGlyph />
        <span>Copy Canonical Link</span>
      </Control>
      <Control
        variant="menu-row"
        type="button"
        onClick={() => {
          onCloseMenu();
          onDetachSurface(surfaceId);
        }}
      >
        <SendHomeGlyph />
        <span>Detach View (keep running)</span>
      </Control>
      <Control
        variant="menu-row"
        type="button"
        onClick={() => {
          onCloseMenu();
          onRequestTerminateSurface(surfaceId);
        }}
        className="text-red-400 hover:text-red-300"
      >
        <TileCloseGlyph />
        <span>Terminate Resource…</span>
      </Control>
    </>
  );
}

export interface GridStackChipDragStart {
  surfaceId: string;
  stackId: string;
  title: string;
  startX: number;
  startY: number;
}

export interface GridStackProps {
  stack: LayoutStackNode;
  tabs: Tab[];
  activeTabId: string;
  surfaces: Record<string, Surface>;
  resources: Record<string, Resource>;
  reconciledSurfaces?: Record<string, ReconciledSurface>;
  detachedResources?: ReconciledResource[];
  defaultCwd?: string;
  isFocused: boolean;
  isMaximized: boolean;
  solo?: boolean;
  guiCapture: boolean;
  mutating?: boolean;
  canSplitMore?: boolean;
  shouldReclaimChord?: (kind: SurfaceKind, e: KeyboardEvent) => boolean;
  onFocusStack: (stackId: string) => void;
  onSelectSurface: (surfaceId: string) => void;
  onReorderStack: (stackId: string, surfaceIds: string[]) => void;
  onAddSurface: (stackId: string, kind: SurfaceKind) => void;
  onAttachResource: (stackId: string, resourceId: string) => void;
  onSplitOutSurface: (
    surfaceId: string,
    stackId: string,
    dir: SplitDir,
    after: boolean,
  ) => void;
  onMoveSurfaceToTab: (surfaceId: string, targetTabId: string) => void;
  onSmartCloseSurface: (surfaceId: string) => void;
  onDetachSurface: (surfaceId: string) => void;
  onRequestTerminateSurface: (surfaceId: string) => void;
  onToggleMaximize: (stackId: string) => void;
  onCopySurfaceLink: (surfaceId: string) => void;
  onRespawnResource: (resourceId: string) => void;
  onRetryReconcile: () => void;
  onUpdateWebviewUrl: (surfaceId: string, url: string) => void;
  onToggleGuiCapture: () => void;
  onStartChipStageDrag: (info: GridStackChipDragStart) => void;
}

function liveDotColor(
  surface: Surface,
  reconciled?: ReconciledSurface,
): string {
  if (surface.kind === "terminal") {
    const st = reconciled?.terminal?.state;
    if (st === "live") return "bg-accent";
    if (st === "exited" || st === "restorable") return "bg-amber-400";
    if (st === "missing" || st === "daemon_unavailable") return "bg-red-400";
    return "bg-text-muted";
  }
  const st = reconciled?.state;
  if (st === "ready" || !st) return "bg-accent";
  if (st === "loading" || st === "code_server_unavailable" || st === "gui_unavailable") {
    return "bg-amber-400";
  }
  return "bg-red-400";
}

function surfaceTooltip(
  surface: Surface,
  resource?: Resource,
  reconciled?: ReconciledSurface,
): string {
  const parts = [surface.id, surface.resource_id];
  if (surface.kind === "terminal") {
    const tid = reconciled?.terminal?.terminal_id ?? resource?.terminal?.terminal_id;
    const inc = reconciled?.terminal?.incarnation ?? resource?.terminal?.last_incarnation;
    const st = reconciled?.terminal?.state ?? "loading";
    if (tid) parts.push(`term #${tid}`);
    if (inc) parts.push(`inc #${inc}`);
    parts.push(st);
  } else if (reconciled?.state) {
    parts.push(reconciled.state);
  }
  return parts.join(" · ");
}

export function GridStack({
  stack,
  tabs,
  activeTabId,
  surfaces,
  resources,
  reconciledSurfaces,
  detachedResources = [],
  defaultCwd,
  isFocused,
  isMaximized,
  solo = false,
  guiCapture,
  mutating = false,
  canSplitMore = true,
  shouldReclaimChord,
  onFocusStack,
  onSelectSurface,
  onReorderStack,
  onAddSurface,
  onAttachResource,
  onSplitOutSurface,
  onMoveSurfaceToTab,
  onSmartCloseSurface,
  onDetachSurface,
  onRequestTerminateSurface,
  onToggleMaximize,
  onCopySurfaceLink,
  onRespawnResource,
  onRetryReconcile,
  onUpdateWebviewUrl,
  onToggleGuiCapture,
  onStartChipStageDrag,
}: GridStackProps) {
  const headerRef = useRef<HTMLDivElement>(null);
  const chipRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const [addMenuOpen, setAddMenuOpen] = useState(false);
  const [overflowOpen, setOverflowOpen] = useState(false);
  const [reorderTargetIdx, setReorderTargetIdx] = useState<number | null>(null);
  const menuWrapRef = useRef<HTMLDivElement>(null);

  useOccludes("transient", !solo && (addMenuOpen || overflowOpen));

  useEffect(() => {
    if (!addMenuOpen && !overflowOpen) return;
    const onDocDown = (e: MouseEvent) => {
      if (menuWrapRef.current && !menuWrapRef.current.contains(e.target as Node)) {
        setAddMenuOpen(false);
        setOverflowOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setAddMenuOpen(false);
        setOverflowOpen(false);
      }
    };
    document.addEventListener("mousedown", onDocDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDocDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [addMenuOpen, overflowOpen]);

  const activeSurface =
    surfaces[stack.active_surface_id] ??
    (stack.surface_ids[0] ? surfaces[stack.surface_ids[0]] : undefined);

  const handleChipPointerDown = (
    e: React.PointerEvent<HTMLButtonElement>,
    surface: Surface,
  ) => {
    if (e.button !== 0) return;
    const startX = e.clientX;
    const startY = e.clientY;
    let dragged = false;
    let enteredStageDrag = false;
    let latestIds = [...stack.surface_ids];

    const onMove = (mv: PointerEvent) => {
      const dist = Math.hypot(mv.clientX - startX, mv.clientY - startY);
      if (!dragged && dist < 5) return;
      dragged = true;

      const hdrRect = headerRef.current?.getBoundingClientRect();
      const insideHeaderBand =
        hdrRect &&
        mv.clientY >= hdrRect.top - 12 &&
        mv.clientY <= hdrRect.bottom + 12 &&
        mv.clientX >= hdrRect.left - 8 &&
        mv.clientX <= hdrRect.right + 8;

      if (insideHeaderBand && stack.surface_ids.length > 1) {
        // Compute target index inside chip list.
        let targetIdx = stack.surface_ids.length - 1;
        for (let i = 0; i < stack.surface_ids.length; i++) {
          const el = chipRefs.current.get(stack.surface_ids[i]);
          if (!el) continue;
          const r = el.getBoundingClientRect();
          if (mv.clientX < r.left + r.width / 2) {
            targetIdx = i;
            break;
          }
        }
        setReorderTargetIdx(targetIdx);
        const curIdx = stack.surface_ids.indexOf(surface.id);
        if (curIdx >= 0 && targetIdx !== curIdx) {
          const next = [...stack.surface_ids];
          const [moved] = next.splice(curIdx, 1);
          next.splice(targetIdx, 0, moved);
          latestIds = next;
        }
        return;
      }

      if (!enteredStageDrag) {
        enteredStageDrag = true;
        setReorderTargetIdx(null);
        cleanup();
        const meta = surfaceKindMeta(surface.kind);
        onStartChipStageDrag({
          surfaceId: surface.id,
          stackId: stack.id,
          title: surface.title || meta.label,
          startX: mv.clientX,
          startY: mv.clientY,
        });
      }
    };

    const onUp = () => {
      cleanup();
      setReorderTargetIdx(null);
      if (dragged && !enteredStageDrag) {
        const changed = latestIds.some((id, idx) => id !== stack.surface_ids[idx]);
        if (changed) {
          onReorderStack(stack.id, latestIds);
        }
      }
    };

    const cleanup = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  };

  const otherTabs = tabs.filter((t) => t.id !== activeTabId);

  return (
    <div
      data-testid={`grid-stack-${stack.id}`}
      data-grid-stack-id={stack.id}
      data-focused={isFocused ? "true" : "false"}
      data-solo={solo ? "true" : "false"}
      onPointerDown={() => onFocusStack(stack.id)}
      className={`h-full w-full min-h-0 min-w-0 flex flex-col bg-bg-primary overflow-hidden transition-colors ${
        solo
          ? "border-0 rounded-none"
          : `border rounded-md ${isFocused ? "border-accent/80" : "border-border"}`
      }`}
    >
      {/* Compact 30px folder-style stack header (omitted on solo surfaces) */}
      {!solo && (
      <div
        ref={headerRef}
        data-testid={`grid-stack-header-${stack.id}`}
        className="h-[30px] shrink-0 flex items-center justify-between gap-1 px-1.5 bg-bg-chrome border-b border-border select-none"
      >
        <div className="flex items-center gap-0.5 min-w-0 overflow-x-auto no-scrollbar h-full pt-0.5">
          {stack.surface_ids.map((sfcId, idx) => {
            const sfc = surfaces[sfcId];
            if (!sfc) return null;
            const meta = surfaceKindMeta(sfc.kind);
            const rec = reconciledSurfaces?.[sfc.id];
            const res = resources[sfc.resource_id];
            const isActive = sfc.id === activeSurface?.id;
            const label = sfc.title || meta.label;
            const isReorderHighlight = reorderTargetIdx === idx;

            return (
              <button
                key={sfc.id}
                ref={(el) => {
                  if (el) chipRefs.current.set(sfc.id, el);
                  else chipRefs.current.delete(sfc.id);
                }}
                type="button"
                data-testid={`grid-surface-chip-${sfc.id}`}
                data-active={isActive ? "true" : "false"}
                title={surfaceTooltip(sfc, res, rec)}
                onPointerDown={(e) => handleChipPointerDown(e, sfc)}
                onClick={() => {
                  onFocusStack(stack.id);
                  onSelectSurface(sfc.id);
                }}
                className={`h-[26px] px-2 rounded-t flex items-center gap-1.5 text-[11px] font-mono shrink-0 max-w-[160px] border border-b-0 transition-colors ${
                  isActive
                    ? "bg-bg-primary text-text-primary border-border border-t-2 border-t-accent"
                    : "bg-bg-card/60 text-text-secondary border-transparent hover:text-text-primary hover:bg-bg-card"
                } ${isReorderHighlight ? "ring-1 ring-accent" : ""}`}
              >
                <span
                  className={`inline-block w-1.5 h-1.5 rounded-full shrink-0 ${liveDotColor(sfc, rec)}`}
                />
                <span className="text-[10px] text-text-muted shrink-0">{meta.glyph}</span>
                <span className="truncate">{label}</span>
              </button>
            );
          })}
        </div>

        {/* Right-side compact action cluster */}
        <div ref={menuWrapRef} className="flex items-center gap-1 shrink-0 relative">
          <Tip label={addMenuOpen ? undefined : "Add surface to stack"}>
            <Control
              variant="icon"
              type="button"
              aria-label="Add surface"
              aria-expanded={addMenuOpen}
              data-testid={`grid-stack-add-${stack.id}`}
              onClick={() => {
                setOverflowOpen(false);
                setAddMenuOpen((v) => !v);
              }}
              className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
            >
              <AddSurfaceGlyph />
            </Control>
          </Tip>

          <Tip label={isMaximized ? "Restore stack (Esc)" : "Maximize stack (Alt+M)"}>
            <Control
              variant="icon"
              type="button"
              pressed={isMaximized}
              aria-label={isMaximized ? "Restore stack" : "Maximize stack"}
              data-testid={`grid-stack-maximize-${stack.id}`}
              onClick={() => onToggleMaximize(stack.id)}
              className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
            >
              <ZoomGlyph />
            </Control>
          </Tip>

          <Tip label={overflowOpen ? undefined : "Stack & surface actions"}>
            <Control
              variant="icon"
              type="button"
              aria-label="Stack actions"
              aria-expanded={overflowOpen}
              data-testid={`grid-stack-menu-${stack.id}`}
              onClick={() => {
                setAddMenuOpen(false);
                setOverflowOpen((v) => !v);
              }}
              className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
            >
              <MoreGlyph />
            </Control>
          </Tip>

          {activeSurface && (
            <Tip label="Close view" note="⇧click: terminate">
              <Control
                variant="icon"
                type="button"
                aria-label="Close surface"
                data-testid={`grid-stack-close-${stack.id}`}
                onClick={(e) => {
                  if (e.shiftKey) {
                    onRequestTerminateSurface(activeSurface.id);
                  } else {
                    onSmartCloseSurface(activeSurface.id);
                  }
                }}
                className="h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]"
              >
                <TileCloseGlyph />
              </Control>
            </Tip>
          )}

          {addMenuOpen && (
            <div
              data-testid={`grid-stack-add-menu-${stack.id}`}
              className={`absolute right-0 top-full mt-1 w-52 font-mono ${POPOVER_SHELL}`}
            >
              <GridAddSurfaceMenuItems
                stackId={stack.id}
                detachedResources={detachedResources}
                getKindTestId={(kind) => `grid-add-surface-${kind}-${stack.id}`}
                onAddSurface={onAddSurface}
                onAttachResource={onAttachResource}
                onCloseMenu={() => setAddMenuOpen(false)}
              />
            </div>
          )}

          {overflowOpen && activeSurface && (
            <div
              data-testid={`grid-stack-overflow-menu-${stack.id}`}
              className={`absolute right-0 top-full mt-1 w-56 font-mono max-h-[70vh] overflow-y-auto ${POPOVER_SHELL}`}
            >
              <GridSurfaceActionsMenuItems
                surfaceId={activeSurface.id}
                otherTabs={otherTabs}
                onMoveSurfaceToTab={onMoveSurfaceToTab}
                onCopySurfaceLink={onCopySurfaceLink}
                onDetachSurface={onDetachSurface}
                onRequestTerminateSurface={onRequestTerminateSurface}
                onCloseMenu={() => setOverflowOpen(false)}
                leadingContent={
                  stack.surface_ids.length > 1 ? (
                    <>
                      <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
                        Split Out Active
                      </div>
                      {(
                        [
                          ["Split Right", "h", true],
                          ["Split Left", "h", false],
                          ["Split Down", "v", true],
                          ["Split Up", "v", false],
                        ] as Array<[string, SplitDir, boolean]>
                      ).map(([lbl, dir, after]) => (
                        <Control
                          key={lbl}
                          variant="menu-row"
                          type="button"
                          disabled={!canSplitMore}
                          onClick={() => {
                            setOverflowOpen(false);
                            onSplitOutSurface(activeSurface.id, stack.id, dir, after);
                          }}
                        >
                          {dir === "h" ? <SplitHorizontalGlyph /> : <SplitVerticalGlyph />}
                          <span>{lbl}</span>
                        </Control>
                      ))}

                      <div className="my-1 border-t border-border" />
                      <div aria-hidden="true" className={POPOVER_SECTION_LABEL}>
                        Reorder in Stack
                      </div>
                      <Control
                        variant="menu-row"
                        type="button"
                        disabled={stack.surface_ids.indexOf(activeSurface.id) <= 0}
                        onClick={() => {
                          const next = reorderSurfaceInArray(stack.surface_ids, activeSurface.id, -1);
                          setOverflowOpen(false);
                          if (next) onReorderStack(stack.id, next);
                        }}
                      >
                        <span>Move Chip Left</span>
                      </Control>
                      <Control
                        variant="menu-row"
                        type="button"
                        disabled={
                          stack.surface_ids.indexOf(activeSurface.id) >=
                          stack.surface_ids.length - 1
                        }
                        onClick={() => {
                          const next = reorderSurfaceInArray(stack.surface_ids, activeSurface.id, 1);
                          setOverflowOpen(false);
                          if (next) onReorderStack(stack.id, next);
                        }}
                      >
                        <span>Move Chip Right</span>
                      </Control>
                    </>
                  ) : undefined
                }
              />
            </div>
          )}
        </div>
      </div>
      )}

      {/* Active surface body */}
      <div className="flex-1 min-h-0 min-w-0 relative bg-bg-primary">
        {activeSurface ? (
          <GridSurfaceView
            key={activeSurface.id}
            surface={activeSurface}
            resource={resources[activeSurface.resource_id]}
            reconciled={reconciledSurfaces?.[activeSurface.id]}
            defaultCwd={defaultCwd}
            activeInStack={true}
            focused={isFocused}
            guiCapture={guiCapture}
            mutating={mutating}
            shouldReclaimChord={shouldReclaimChord}
            onFocusRequest={() => onFocusStack(stack.id)}
            onRespawn={onRespawnResource}
            onRetry={onRetryReconcile}
            onDetach={onDetachSurface}
            onCloseView={onSmartCloseSurface}
            onTerminate={onRequestTerminateSurface}
            onUpdateWebviewUrl={onUpdateWebviewUrl}
            onToggleGuiCapture={onToggleGuiCapture}
          />
        ) : (
          <div className="h-full w-full flex items-center justify-center text-xs font-mono text-text-muted">
            Empty stack
          </div>
        )}
      </div>
    </div>
  );
}
