import { AnnouncementsProvider, useAnnouncements } from "@/contexts/announcements-context";
import { AnnouncementPreview, useAnnouncementPreviewPlacement } from "@/components/announcement-preview";
import { NoticeStrip } from "@/components/notice-strip";
import { lazy, Suspense, useEffect, useRef, useMemo, useState, useCallback } from "react";
import { useNavigate, useRouter, Outlet } from "@tanstack/react-router";
import { ChromeProvider, useChromeDispatch } from "@/contexts/chrome-context";
import { ZenProvider, useZenState } from "@/contexts/zen-context";
import { FocusedTerminalProvider } from "@/contexts/focused-terminal-context";
import { TopBarSlotProvider, useTopBarSlot, useTopBarPopout, useTopBarPopoutTitle } from "@/contexts/top-bar-slot-context";
import { FocusedPaneProvider } from "@/contexts/focused-pane-context";
import { requestQuakeTerminal, findOperatorWindow } from "@/lib/quake-terminal";
import { useKeybindingDispatch, type KeybindingHoldHandlers } from "@/hooks/use-keybinding-dispatch";
import {
  canCloseShellWindow,
  canNewShellWindow,
  canOpenShellHostPath,
  closeShellWindow,
  isShell,
  listShellHosts,
  listShellServers,
  newShellWindow,
  onShellNavigate,
  openShellHostPath,
  switchShellServer,
} from "@/lib/shell";
import { BrowserHostStrip, ShellTitlebarStrip } from "@/components/desktop-shell/titlebar-strip";
import { ShellHostsProvider } from "@/components/desktop-shell/shell-hosts-context";
import { ModifierHintsProvider } from "@/hooks/use-modifier-hints";
import { ShellAccentReporter } from "@/components/desktop-shell/accent-reporter";
import { ShellBadgeReporter } from "@/components/desktop-shell/badge-reporter";
import { ShellCanonicalUrlReporter } from "@/components/desktop-shell/canonical-url-reporter";
import { ShellNameplateReporter } from "@/components/desktop-shell/nameplate-reporter";
import { copyToClipboard } from "@/lib/clipboard";
import { ThemeProvider } from "@/contexts/theme-context";
import { InstanceAccentProvider, useInstanceAccent } from "@/contexts/instance-accent-context";
import { InstanceNameProvider, useOptionalInstanceName } from "@/contexts/instance-name-context";
import { SettingsDialogProvider } from "@/contexts/settings-dialog-context";
import { PlanProvider } from "@/contexts/plan-context";
import { ClearQueueHost } from "@/components/plan-clear-queue/host";
import { GuiOffRequestProvider, type GuiOffRequest } from "@/contexts/gui-off-context";
import { GuiOffDialog } from "@/components/gui-off-dialog";
import { GuiRestartRequestProvider, type GuiRestartRequest } from "@/contexts/gui-restart-context";
import { GuiRestartDialog } from "@/components/gui-restart-dialog";
import { MajorUpdateConfirmProvider } from "@/contexts/major-update-context";
import { NewSheetProvider, useNewSheet } from "@/contexts/new-sheet-context";
import { PaletteActionsProvider, usePaletteActions } from "@/contexts/palette-actions-context";
import { NewSheetHost } from "@/components/new-sheet-host";
import { useGlobalPaletteActions } from "@/hooks/use-global-palette-actions";
import { useTopBarMode } from "@/hooks/use-top-bar-mode";
import { ScreenBreakController } from "@/components/screen-break";
import { registerGlass } from "@/lib/screen-break-store";
import { SessionProvider, useSessionContext } from "@/contexts/session-context";
import { ToastProvider, useToast } from "@/components/toast";
import { OptimisticProvider } from "@/contexts/optimistic-context";
import { useIsMobile } from "@/hooks/use-is-mobile";
import { TopBar } from "@/components/top-bar";
import { useVisualViewport } from "@/hooks/use-visual-viewport";
import {
  WorkspaceLauncherOverlay,
  type WorkspaceLauncherController,
  type WorkspaceLauncherPhase,
} from "@/components/workspace-launcher-overlay";
import { subscribeWorkspaceLauncher, type WorkspaceBootMode } from "@/lib/workspace-launcher";
import { isModalOpen } from "@/lib/overlay-presence";
import { CommandPalette, type PaletteAction } from "@/components/command-palette";
import { getHosts, DAEMON_SERVER } from "@/api/client";
import { fetchGridHost, resolveGridTarget } from "@/api/grid-client";
import { parseGridCanonicalRef } from "@/lib/grid-chords";
import {
  resolvePasteJumpAction,
  type PasteJumpHost,
} from "@/lib/palette/tab-link";
import { useTabLinkContext } from "@/hooks/use-tab-link-context";
import { useCloneHopWorkspace, useCreateWorkspace } from "@/hooks/use-create-workspace";
import { gridRoutePath, tabRefFragment } from "@/lib/tab-ref";
import {
  TERMINAL_LINK_EVENT,
  classifyTerminalLink,
  isTerminalLinkOpenDetail,
} from "@/lib/terminal-links";
import { type SpaRouteFirstSegment } from "@/lib/web-url";
import { useShellTerminalLinkHosts } from "@/hooks/use-shell-terminal-link-hosts";
import { useShellNotifications } from "@/hooks/use-shell-notifications";
import type { ProjectSession } from "@/types";
import type { ReconciledHost } from "@/types/grid";

const SettingsDialog = lazy(() => import("@/components/settings-dialog").then((m) => ({ default: m.SettingsDialog })));
const QuakeTerminal = lazy(() => import("@/components/quake-terminal").then((m) => ({ default: m.QuakeTerminal })));
const QuakeTerminalTongue = lazy(() => import("@/components/quake-terminal").then((m) => ({ default: m.QuakeTerminalTongue })));

function safeDecodeRouteSegment(seg: string): string {
  try {
    return decodeURIComponent(seg);
  } catch {
    return seg;
  }
}

function parseSpaRouteSearch(rawSearch: string): Record<string, string> {
  if (!rawSearch) return {};
  const out: Record<string, string> = {};
  const params = new URLSearchParams(rawSearch);
  for (const [k, v] of params.entries()) {
    out[k] = v;
  }
  return out;
}

function navigateToClassifiedSpaRoute(
  navigateFn: ReturnType<typeof useNavigate>,
  route: {
    segment: SpaRouteFirstSegment;
    pathname: string;
    search: string;
    hash: string;
  },
): void {
  const hash = route.hash.replace(/^#/, "") || undefined;
  const search = parseSpaRouteSearch(route.search);
  const segs = route.pathname.slice(1).split("/").filter(Boolean);
  switch (route.segment) {
    case "":
      void navigateFn({ to: "/", search, hash });
      return;
    case "workspace":
    case "grid":
      if (segs.length >= 3) {
        void navigateFn({
          to: "/workspace/$workspace/$tab",
          params: {
            workspace: safeDecodeRouteSegment(segs[1]),
            tab: safeDecodeRouteSegment(segs[2]),
          },
          search,
          hash,
        });
      } else if (segs.length === 2) {
        void navigateFn({
          to: "/workspace/$workspace",
          params: { workspace: safeDecodeRouteSegment(segs[1]) },
          search,
          hash,
        });
      } else {
        void navigateFn({ to: "/workspace", search, hash });
      }
      return;
    case "plan":
      if (segs.length >= 2) {
        void navigateFn({
          to: "/plan/$id",
          params: { id: safeDecodeRouteSegment(segs[1]) },
          search,
          hash,
        });
      } else {
        void navigateFn({ to: "/", search, hash });
      }
      return;
  }
}

/** Root wrapper — provides theme, chrome, session, focused-terminal, and
 *  optimistic contexts above ALL routes. */
export function RootWrapper() {
  useVisualViewport();
  return (
    <ThemeProvider>
      <ToastProvider>
        <InstanceAccentProvider>
          <InstanceNameProvider>
            <ChromeProvider>
              <ZenProvider>
                <SessionProvider>
                  <FocusedTerminalProvider>
                    <OptimisticProvider>
                      <TopBarSlotProvider>
                        <FocusedPaneProvider>
                          <Outlet />
                        </FocusedPaneProvider>
                      </TopBarSlotProvider>
                    </OptimisticProvider>
                  </FocusedTerminalProvider>
                </SessionProvider>
              </ZenProvider>
            </ChromeProvider>
          </InstanceNameProvider>
        </InstanceAccentProvider>
      </ToastProvider>
    </ThemeProvider>
  );
}

/**
 * `AppLayout` — the persistent-chrome layout. It is the component of a pathless
 * layout route that uniformly parents every page route (`/`, `/workspace*`,
 * `/plan/$id`, and `NotFoundPage`) so the single root `TopBar` persists across
 * navigation without remounting.
 */
export function AppLayout() {
  const { dismissSidebar } = useChromeDispatch();
  const isMobile = useIsMobile();
  const dismissMobileNavigation = useCallback(() => {
    if (isMobile) dismissSidebar();
  }, [isMobile, dismissSidebar]);

  return (
    <SettingsDialogProvider onOpenRequest={dismissMobileNavigation}>
      <NewSheetProvider>
        <AnnouncementsProvider>
          <MajorUpdateConfirmProvider>
            <ModifierHintsProvider>
              <ShellHostsProvider>
                <PlanProvider onOpenRequest={dismissMobileNavigation}>
                  <AppLayoutContent />
                </PlanProvider>
              </ShellHostsProvider>
            </ModifierHintsProvider>
          </MajorUpdateConfirmProvider>
        </AnnouncementsProvider>
      </NewSheetProvider>
    </SettingsDialogProvider>
  );
}

function AppLayoutContent() {
  const { increaseTerminalFont, decreaseTerminalFont, resetTerminalFont } = useChromeDispatch();
  const {
    preview, readPreview, dismissPreview, notice, noticeExpanded, toggleNoticeDetails, dismissNotice,
    reportNoticeShown, followNoticeLink,
  } = useAnnouncements();
  const previewPlacement = useAnnouncementPreviewPlacement();
  useShellNotifications();

  const layoutNavigate = useNavigate();
  const layoutTabLinkCtx = useTabLinkContext();
  const { addToast: layoutAddToast } = useToast();
  const layoutShellHosts = useShellTerminalLinkHosts();

  // Root-level terminal-link listener: handles Grid canonical tab links,
  // same-origin SPA routes, external links, and fallback file-link copy toast.
  useEffect(() => {
    const handleTerminalLink = (event: Event) => {
      if (event.defaultPrevented) return;
      if (!(event instanceof CustomEvent) || !isTerminalLinkOpenDetail(event.detail)) return;
      const detail = event.detail;
      event.preventDefault();

      if (detail.kind === "file") {
        layoutAddToast("File link copied or open in Code surface", "info", {
          label: "Copy",
          onSelect: () => {
            void copyToClipboard(detail.uri);
          },
        });
        return;
      }

      if (detail.mode === "external") {
        window.open(detail.uri, "_blank", "noopener,noreferrer");
        return;
      }

      const selfOrigins = [layoutTabLinkCtx.canonicalUrl, layoutTabLinkCtx.windowOrigin];
      const classification = classifyTerminalLink(detail.uri, selfOrigins, layoutShellHosts);
      if (classification.kind === "tab") {
        const frag = tabRefFragment(classification);
        if (classification.isGrid && classification.tabId) {
          if (classification.scope === "self") {
            void layoutNavigate({
              to: "/workspace/$workspace/$tab",
              params: {
                workspace: classification.server,
                tab: classification.tabId,
              },
              search: {},
              hash: frag || undefined,
            });
            return;
          }
          if (classification.scope === "remote" && isShell() && classification.hostId) {
            const path = gridRoutePath(classification.server, classification.tabId, frag);
            if (canOpenShellHostPath()) void openShellHostPath(classification.hostId, path);
            else void switchShellServer(classification.hostId);
            return;
          }
        }
        window.open(detail.uri, "_blank", "noopener,noreferrer");
        return;
      }

      if (classification.kind === "app-route") {
        navigateToClassifiedSpaRoute(layoutNavigate, classification);
        return;
      }

      window.open(detail.uri, "_blank", "noopener,noreferrer");
    };

    window.addEventListener(TERMINAL_LINK_EVENT, handleTerminalLink);
    return () => window.removeEventListener(TERMINAL_LINK_EVENT, handleTerminalLink);
  }, [
    layoutNavigate,
    layoutTabLinkCtx.canonicalUrl,
    layoutTabLinkCtx.windowOrigin,
    layoutShellHosts,
    layoutAddToast,
  ]);

  const [guiOffOpen, setGuiOffOpen] = useState(false);
  const guiOffResolveRef = useRef<((confirmed: boolean) => void) | null>(null);
  const guiOffSelfPostsRef = useRef(true);
  const guiOff = useMemo<GuiOffRequest>(
    () => ({
      open: () => {
        guiOffSelfPostsRef.current = true;
        setGuiOffOpen(true);
      },
      request: () =>
        new Promise<boolean>((resolve) => {
          guiOffResolveRef.current = resolve;
          guiOffSelfPostsRef.current = false;
          setGuiOffOpen(true);
        }),
    }),
    [],
  );

  const [guiRestartOpen, setGuiRestartOpen] = useState(false);
  const guiRestartResolveRef = useRef<((confirmed: boolean) => void) | null>(null);
  const guiRestart = useMemo<GuiRestartRequest>(
    () => ({
      request: () =>
        new Promise<boolean>((resolve) => {
          guiRestartResolveRef.current = resolve;
          setGuiRestartOpen(true);
        }),
    }),
    [],
  );

  const { stripeHex, washHex } = useInstanceAccent();

  const [paletteOpen, setPaletteOpen] = useState(false);
  const topBarSlot = useTopBarSlot();
  const [leftSlot, setLeftSlot] = useState<HTMLDivElement | null>(null);
  const [toolSlot, setToolSlot] = useState<HTMLDivElement | null>(null);
  const isMobileLayout = useIsMobile();
  const { openNewSheet: openLayoutNewSheet, newSheetOpen: layoutNewSheetOpen } = useNewSheet();
  const createWorkspaceLayout = useCreateWorkspace();
  const cloneHopWorkspaceLayout = useCloneHopWorkspace();
  const {
    servers: layoutServers,
    isConnectedByServer: layoutConnectedByServer,
    attachServer: layoutAttachServer,
  } = useSessionContext();
  useEffect(() => {
    layoutAttachServer(DAEMON_SERVER);
  }, [layoutAttachServer]);

  const [gridHost, setGridHost] = useState<ReconciledHost | null>(null);
  const refreshGridHost = useCallback(() => {
    void fetchGridHost()
      .then((res) => setGridHost(res))
      .catch(() => {});
  }, []);

  useEffect(() => {
    refreshGridHost();
  }, [refreshGridHost]);

  const fallbackConnected =
    layoutServers.length > 0 && layoutServers.every((s) => layoutConnectedByServer.get(s.name));
  const stripConnected =
    topBarSlot?.connected ?? topBarSlot?.terminalToolbar?.connected ?? fallbackConnected;
  const globalActions = useGlobalPaletteActions(paletteOpen, topBarSlot);
  const navigate = useNavigate();
  const router = useRouter();
  useEffect(() => {
    return onShellNavigate((path) => {
      void router.navigate({ href: path });
    });
  }, [router]);

  const { zenActive } = useZenState();
  const { mode: routeMode, workspaceParam, tabParam } = useTopBarMode();

  const workspaceLauncherRef = useRef<WorkspaceLauncherController | null>(null);
  const workspaceLauncherPhaseRef = useRef<WorkspaceLauncherPhase>("idle");
  useEffect(() => {
    return subscribeWorkspaceLauncher((opts) => {
      refreshGridHost();
      workspaceLauncherRef.current?.openBloomed(opts);
    });
  }, [refreshGridHost]);

  const gridWorkspaceSlugs = useMemo(
    () => (gridHost?.workspaces ?? []).map((ws) => ws.slug),
    [gridHost],
  );
  const gridSessionsRecord = useMemo(() => {
    const rec: Record<string, ProjectSession[] | undefined> = {};
    for (const ws of gridHost?.workspaces ?? []) {
      const sessionPath = ws.default_cwd || ws.path;
      rec[ws.slug] = sessionPath
        ? [{ name: ws.name, sessionPath, windows: [] }]
        : [];
    }
    return rec;
  }, [gridHost]);
  const layoutActiveWorkspace = workspaceParam ?? "";
  const layoutCurrentPath = useMemo(() => {
    if (!layoutActiveWorkspace) return undefined;
    return gridHost?.workspaces.find((ws) => ws.slug === layoutActiveWorkspace)?.default_cwd;
  }, [gridHost, layoutActiveWorkspace]);

  const handleLauncherCreateWorkspace = useCallback(
    (name: string, path: string | undefined, bootMode: WorkspaceBootMode) => {
      createWorkspaceLayout(name, path, bootMode);
    },
    [createWorkspaceLayout],
  );

  const handleLauncherJumpWorkspace = useCallback(
    (slug: string) => {
      void navigate({
        to: "/workspace/$workspace",
        params: { workspace: slug },
      });
    },
    [navigate],
  );

  const popoutChromeless = useTopBarPopout();
  const popoutTitle = useTopBarPopoutTitle();
  const hideTopBar = (zenActive && routeMode === "workspace" && tabParam !== undefined) || popoutChromeless;
  const showDesktopStrip = !isMobileLayout && !hideTopBar;
  const showQuickHostSwitcher =
    !hideTopBar && (isMobileLayout || !(topBarSlot?.sidebarOpen ?? false));

  const layoutHoldHandlers = useMemo<KeybindingHoldHandlers>(
    () => ({
      "create-server":
        !isMobileLayout && !popoutChromeless
          ? {
              onHoldStart: () => {
                if (
                  isModalOpen() ||
                  layoutNewSheetOpen ||
                  paletteOpen ||
                  workspaceLauncherPhaseRef.current !== "idle"
                ) {
                  return;
                }
                refreshGridHost();
                workspaceLauncherRef.current?.startHold();
              },
              onHoldRelease: () => {
                workspaceLauncherRef.current?.releaseHold();
              },
            }
          : undefined,
    }),
    [isMobileLayout, popoutChromeless, layoutNewSheetOpen, paletteOpen, refreshGridHost],
  );

  useKeybindingDispatch(
    {
      "new-app-window": canNewShellWindow() ? () => void newShellWindow() : undefined,
      "close-app-window": canCloseShellWindow() ? () => void closeShellWindow() : undefined,
      "quake-terminal": () => requestQuakeTerminal({ action: "toggle" }),
      "terminal-font-increase": increaseTerminalFont,
      "terminal-font-decrease": decreaseTerminalFont,
      "terminal-font-reset": resetTerminalFont,
      "create-server": isMobileLayout
        ? () => {
            if (
              isModalOpen() ||
              layoutNewSheetOpen ||
              paletteOpen ||
              workspaceLauncherPhaseRef.current !== "idle"
            ) {
              return;
            }
            openLayoutNewSheet({ level: "workspace" });
          }
        : undefined,
    },
    layoutHoldHandlers,
  );

  return (
    <GuiOffRequestProvider value={guiOff}>
      <GuiRestartRequestProvider value={guiRestart}>
        <PaletteActionsProvider globalActions={globalActions}>
          <div
            className="app-root flex flex-col"
            style={{ height: "var(--app-height, 100vh)" }}
            ref={registerGlass}
          >
            {isShell() && (
              <ShellTitlebarStrip
                connected={popoutChromeless ? undefined : stripConnected}
                leftRef={showDesktopStrip ? setLeftSlot : undefined}
                toolRef={showDesktopStrip ? setToolSlot : undefined}
                showQuickHostSwitcher={showQuickHostSwitcher}
                title={popoutChromeless ? (popoutTitle ?? undefined) : undefined}
              />
            )}
            {isShell() && <ShellBadgeReporter />}
            {isShell() && <ShellAccentReporter />}
            {isShell() && <ShellNameplateReporter />}
            {isShell() && <ShellCanonicalUrlReporter />}
            <div
              role={!isShell() && showDesktopStrip ? "banner" : undefined}
              className="shrink-0 bg-bg-chrome"
              style={!isShell() && washHex ? { backgroundColor: washHex } : undefined}
            >
              {!isShell() && stripeHex && (
                <div aria-hidden="true" style={{ height: "2px", backgroundColor: stripeHex }} />
              )}
              {!isShell() && showDesktopStrip && (
                <BrowserHostStrip
                  connected={stripConnected}
                  leftRef={setLeftSlot}
                  toolRef={setToolSlot}
                />
              )}
              {!hideTopBar && (
                <RootTopBar
                  leftSlot={showDesktopStrip ? leftSlot : undefined}
                  toolSlot={showDesktopStrip ? toolSlot : undefined}
                />
              )}
            </div>
            {!popoutChromeless && notice && (
              <NoticeStrip
                notice={notice}
                expanded={noticeExpanded}
                onToggleDetails={toggleNoticeDetails}
                onDismiss={dismissNotice}
                onShown={reportNoticeShown}
                onFollowLink={followNoticeLink}
              />
            )}
            {!popoutChromeless && preview && previewPlacement === "ticker" && (
              <AnnouncementPreview post={preview} placement="ticker" onRead={readPreview} onDismiss={dismissPreview} />
            )}
            <div className="rk-app-stage relative flex-1 min-h-0">
              <Suspense fallback={null}>
                <Outlet />
              </Suspense>
              {!popoutChromeless && (
                <Suspense fallback={null}>
                  <QuakeTerminal />
                </Suspense>
              )}
              {!popoutChromeless && (
                <Suspense fallback={null}>
                  <QuakeTerminalTongue />
                </Suspense>
              )}
              <Suspense fallback={null}>
                <SettingsDialog />
              </Suspense>
              <ClearQueueHost />
              {!popoutChromeless && preview && previewPlacement === "card" && (
                <AnnouncementPreview post={preview} placement="card" onRead={readPreview} onDismiss={dismissPreview} />
              )}
            </div>
          </div>
          <NewSheetHost />
          {!popoutChromeless && (
            <WorkspaceLauncherOverlay
              controllerRef={workspaceLauncherRef}
              activeServer={layoutActiveWorkspace}
              currentPath={layoutCurrentPath}
              sidebarOpen={topBarSlot?.sidebarOpen ?? false}
              hasActiveWorkspace={false}
              servers={gridWorkspaceSlugs}
              sessionsByServer={gridSessionsRecord}
              canNewAppWindow={canNewShellWindow()}
              onOpenNewSheet={() => openLayoutNewSheet({ level: "workspace" })}
              onNewGroup={() => {}}
              onNewAppWindow={() => void newShellWindow()}
              onCreateWorkspace={handleLauncherCreateWorkspace}
              onCloneWorkspace={cloneHopWorkspaceLayout}
              onJumpWorkspace={handleLauncherJumpWorkspace}
              onPhaseChange={(nextPhase) => {
                workspaceLauncherPhaseRef.current = nextPhase;
              }}
            />
          )}
          {!popoutChromeless && <LayoutCommandPalette onOpenChange={setPaletteOpen} />}
          <ScreenBreakController />
          {guiOffOpen && (
            <GuiOffDialog
              postOnConfirm={guiOffSelfPostsRef.current}
              onClose={(confirmed) => {
                setGuiOffOpen(false);
                guiOffResolveRef.current?.(confirmed);
                guiOffResolveRef.current = null;
              }}
            />
          )}
          {guiRestartOpen && (
            <GuiRestartDialog
              onClose={(confirmed) => {
                setGuiRestartOpen(false);
                guiRestartResolveRef.current?.(confirmed);
                guiRestartResolveRef.current = null;
              }}
            />
          )}
        </PaletteActionsProvider>
      </GuiRestartRequestProvider>
    </GuiOffRequestProvider>
  );
}

function LayoutCommandPalette({ onOpenChange }: { onOpenChange: (open: boolean) => void }) {
  const allActions = usePaletteActions();
  const navigate = useNavigate();
  const tabLinkCtx = useTabLinkContext();
  const optionalInstance = useOptionalInstanceName();
  const [isPaletteOpen, setIsPaletteOpen] = useState(false);
  const [remoteHosts, setRemoteHosts] = useState<PasteJumpHost[]>([]);
  const [selfHints, setSelfHints] = useState<{
    hostname?: string;
    instanceName?: string;
    canonicalUrl?: string;
  } | null>(null);
  const hostsLoadedRef = useRef(false);

  const handleOpenChange = useCallback(
    (open: boolean) => {
      setIsPaletteOpen(open);
      onOpenChange(open);
    },
    [onOpenChange],
  );

  useEffect(() => {
    if (!isPaletteOpen) return;
    let cancelled = false;
    if (isShell()) {
      void listShellHosts()
        .then((hosts) => hosts ?? listShellServers())
        .then((hosts) => {
          if (cancelled || !hosts) return;
          setRemoteHosts(
            hosts.map((h) => ({
              id: h.id,
              name: h.name,
              url: h.url,
              canonicalUrl: h.canonicalUrl,
              machine: h.machine,
              current: h.current,
              active: h.active,
            })),
          );
        })
        .catch(() => {});
    } else if (!hostsLoadedRef.current) {
      hostsLoadedRef.current = true;
      void getHosts()
        .then((res) => {
          if (cancelled) return;
          setSelfHints({
            hostname: res.self.hostname,
            instanceName: res.self.instanceName,
            canonicalUrl: res.self.canonicalUrl,
          });
          setRemoteHosts(
            res.hosts.map((h) => ({
              id: h.name,
              name: h.name,
              url: h.url,
              canonicalUrl: h.canonicalUrl,
            })),
          );
        })
        .catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  }, [isPaletteOpen]);

  const { sessionsByServer } = useSessionContext();
  const hasOperator =
    findOperatorWindow(sessionsByServer.get(DAEMON_SERVER) ?? []) !== undefined;
  const askOperator = useMemo(
    () => ({
      hasOperator,
      onAsk: (query: string) =>
        requestQuakeTerminal({
          action: "open",
          send: query,
        }),
    }),
    [hasOperator],
  );

  const resolveQueryAction = useCallback(
    (query: string): PaletteAction | null => {
      const gridRef = parseGridCanonicalRef(query);
      if (gridRef) {
        return {
          id: "grid-paste-jump",
          label: `Grid: Jump to ${gridRef.workspace}${gridRef.tab ? `/${gridRef.tab}` : ""}${gridRef.fragment ? `#${gridRef.fragment}` : ""}`,
          onSelect: () => {
            if (!gridRef.tab) {
              void navigate({
                to: "/workspace/$workspace",
                params: { workspace: gridRef.workspace },
              });
              return;
            }
            void resolveGridTarget({
              workspace: gridRef.workspace,
              tab: gridRef.tab,
              fragment: gridRef.fragment,
            })
              .then((resolved) => {
                void navigate({
                  to: "/workspace/$workspace/$tab",
                  params: {
                    workspace: resolved.workspace_slug,
                    tab: resolved.tab_id,
                  },
                  hash: resolved.surface_id || gridRef.fragment || undefined,
                });
              })
              .catch(() => {
                void navigate({
                  to: "/workspace/$workspace/$tab",
                  params: {
                    workspace: gridRef.workspace,
                    tab: gridRef.tab!,
                  },
                  hash: gridRef.fragment || undefined,
                });
              });
          },
        };
      }
      return resolvePasteJumpAction({
        query,
        selfOrigins: [tabLinkCtx.canonicalUrl, tabLinkCtx.windowOrigin, selfHints?.canonicalUrl],
        selfNames: [
          tabLinkCtx.shortHostName,
          optionalInstance?.hostname,
          optionalInstance?.instanceName,
          selfHints?.hostname,
          selfHints?.instanceName,
        ],
        sessionsByServer,
        inShell: isShell(),
        remoteHosts,
        onNavigateLocal: (targetServer, windowId, fragment) => {
          void resolveGridTarget({
            workspace: targetServer,
            tab: windowId,
            fragment,
          })
            .then((resolved) => {
              void navigate({
                to: "/workspace/$workspace/$tab",
                params: {
                  workspace: resolved.workspace_slug,
                  tab: resolved.tab_id,
                },
                hash: resolved.surface_id || fragment || undefined,
              });
            })
            .catch(() => {
              void navigate({
                to: "/workspace/$workspace",
                params: { workspace: targetServer },
              });
            });
        },
        onNavigateShellHost: (hostId, path) => {
          if (canOpenShellHostPath()) {
            void openShellHostPath(hostId, path);
          } else {
            void switchShellServer(hostId);
          }
        },
        onOpenExternal: (url) => {
          window.open(url, "_blank", "noopener,noreferrer");
        },
      });
    },
    [
      tabLinkCtx.canonicalUrl,
      tabLinkCtx.windowOrigin,
      tabLinkCtx.shortHostName,
      optionalInstance?.hostname,
      optionalInstance?.instanceName,
      selfHints?.canonicalUrl,
      selfHints?.hostname,
      selfHints?.instanceName,
      sessionsByServer,
      remoteHosts,
      navigate,
    ],
  );

  return (
    <CommandPalette
      actions={allActions}
      askOperator={askOperator}
      resolveQueryAction={resolveQueryAction}
      onOpenChange={handleOpenChange}
    />
  );
}

function RootTopBar({
  leftSlot,
  toolSlot,
}: {
  leftSlot?: HTMLDivElement | null;
  toolSlot?: HTMLDivElement | null;
}) {
  const { mode, serverParam, planId } = useTopBarMode();
  const slot = useTopBarSlot();

  return (
    <TopBar
      mode={mode}
      leftSlot={leftSlot}
      toolSlot={toolSlot}
      terminalToolbar={slot?.terminalToolbar}
      planId={planId}
      planName={slot?.planName}
      onRefreshPlan={slot?.onRefreshPlan}
      sessions={slot?.sessions ?? []}
      currentSession={slot?.currentSession ?? null}
      currentWindow={slot?.currentWindow ?? null}
      sessionName={slot?.sessionName ?? ""}
      windowName={slot?.windowName ?? ""}
      sidebarOpen={slot?.sidebarOpen ?? false}
      server={slot?.server ?? serverParam ?? ""}
      onNavigate={slot?.onNavigate ?? (() => {})}
      onToggleSidebar={slot?.onToggleSidebar ?? (() => {})}
    />
  );
}
