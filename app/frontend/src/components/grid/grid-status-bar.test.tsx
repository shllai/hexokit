import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChromeProvider } from "@/contexts/chrome-context";
import { InstanceNameValueProvider } from "@/contexts/instance-name-context";
import {
  HostMetricsProvider,
  MetricsProvider,
  StandaloneSessionContextProvider,
} from "@/contexts/session-context";
import { ToastProvider } from "@/components/toast";
import { QUAKE_TERMINAL_EVENT, setQuakeMachineState } from "@/lib/quake-terminal";
import { stubMatchMedia } from "@/test-utils/match-media";
import { TestSettingsDialogProvider } from "@/test-utils/settings-dialog";
import type { ReconciledSurface, Surface, WorkspaceDoc } from "@/types/grid";
import { GridStatusBar } from "./grid-status-bar";

vi.mock("@/hooks/use-cron", () => ({
  useCronData: () => ({
    entries: [
      {
        id: "cron-1",
        name: "nightly",
        nextFire: Math.floor(Date.now() / 1000) + 300,
      },
    ],
    loading: false,
  }),
}));

const sampleWorkspace: WorkspaceDoc = {
  schema_version: 1,
  rev: 12,
  updated_at: "2026-12-29T00:00:00Z",
  id: "ws_1",
  slug: "alpha",
  name: "Alpha",
  mux_id: "mux_alpha",
  tab_order: ["tab_1"],
  tabs: {},
  surfaces: {},
  resources: {},
};

const sampleTermSurface: Surface = {
  id: "sfc_term_1",
  kind: "terminal",
  resource_id: "res_term_1",
  title: "Shell",
};

const sampleTermReconciled: ReconciledSurface = {
  ...sampleTermSurface,
  terminal: {
    mux_id: "mux_alpha",
    terminal_id: 7,
    incarnation: 3,
    state: "live",
  },
};

function renderGridStatusBar(
  props: Partial<React.ComponentProps<typeof GridStatusBar>> = {},
) {
  return render(
    <ToastProvider>
      <TestSettingsDialogProvider>
        <ChromeProvider>
          <StandaloneSessionContextProvider value={{}}>
            <MetricsProvider value={null}>
              <HostMetricsProvider value={null}>
                <InstanceNameValueProvider
                  value={{
                    instanceName: "devbox",
                    hostname: "devbox.local",
                    displayName: "devbox",
                    canonicalUrl: null,
                    setInstanceName: vi.fn(),
                  }}
                >
                  <GridStatusBar
                    workspace={sampleWorkspace}
                    daemonHealth={{ mux_id: "mux_alpha", reachable: true }}
                    focusedSurface={sampleTermSurface}
                    focusedReconciled={sampleTermReconciled}
                    onOpenShortcuts={vi.fn()}
                    expanded={false}
                    onToggleExpanded={vi.fn()}
                    sidebarOpen={true}
                    {...props}
                  />
                </InstanceNameValueProvider>
              </HostMetricsProvider>
            </MetricsProvider>
          </StandaloneSessionContextProvider>
        </ChromeProvider>
      </TestSettingsDialogProvider>
    </ToastProvider>,
  );
}

beforeEach(() => {
  stubMatchMedia((q) => !q.includes("pointer: coarse"));
  setQuakeMachineState("rest");
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("GridStatusBar", () => {
  it("renders compact collapsed posture without inline debug IDs and toggles expanded", () => {
    const onToggleExpanded = vi.fn();
    renderGridStatusBar({ expanded: false, onToggleExpanded });

    const bar = screen.getByTestId("grid-status-bar");
    expect(bar).toHaveAttribute("data-expanded", "false");
    expect(screen.getByRole("button", { name: "Open settings" })).toBeInTheDocument();
    const expandBtn = screen.getByRole("button", { name: "Expand status bar" });
    expect(screen.getByTestId("quake-launcher")).toBeInTheDocument();
    expect(screen.getByTestId("grid-diagnostics-trigger")).toBeInTheDocument();

    // Resting bar never renders raw internal debug IDs inline
    const restingText = bar.textContent ?? "";
    expect(restingText).not.toContain("mux:");
    expect(restingText).not.toContain("rev ");
    expect(restingText).not.toContain("sfc_");
    expect(restingText).not.toContain("res_");

    fireEvent.click(expandBtn);
    expect(onToggleExpanded).toHaveBeenCalledWith(true);
  });

  it("renders main's StatusBar with cron chip and collapse control when expanded", () => {
    const onToggleExpanded = vi.fn();
    renderGridStatusBar({ expanded: true, onToggleExpanded, sidebarOpen: true });

    const bar = screen.getByTestId("grid-status-bar");
    expect(bar).toHaveAttribute("data-expanded", "true");
    expect(screen.getByTestId("status-bar")).toBeInTheDocument();
    expect(screen.getByTestId("status-bar-clock")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open command palette" })).toBeInTheDocument();
    expect(screen.getByTestId("quake-launcher")).toBeInTheDocument();

    const restingText = bar.textContent ?? "";
    expect(restingText).not.toContain("mux:");
    expect(restingText).not.toContain("rev ");
    expect(restingText).not.toContain("sfc_");
    expect(restingText).not.toContain("res_");

    fireEvent.click(screen.getByRole("button", { name: "Collapse status bar" }));
    expect(onToggleExpanded).toHaveBeenCalledWith(false);
  });

  it("dispatches rk:quake-terminal when clicking the Quake launcher", () => {
    const events: unknown[] = [];
    const onQuake = (e: Event) => {
      events.push((e as CustomEvent).detail);
    };
    document.addEventListener(QUAKE_TERMINAL_EVENT, onQuake);

    renderGridStatusBar({ expanded: false });
    fireEvent.click(screen.getByTestId("quake-launcher"));
    expect(events).toEqual([{ action: "toggle" }]);

    document.removeEventListener(QUAKE_TERMINAL_EVENT, onQuake);
  });

  it("shows workspace/mux/surface diagnostics in on-demand popover and handles edge states", () => {
    const onOpenShortcuts = vi.fn();
    const { rerender } = renderGridStatusBar({ onOpenShortcuts });

    // Open diagnostics popover
    fireEvent.click(screen.getByTestId("grid-diagnostics-trigger"));
    const popover = screen.getByTestId("grid-diagnostics-popover");
    expect(popover).toHaveTextContent("alpha · rev 12");
    expect(popover).toHaveTextContent("live (mux_alpha)");
    expect(popover).toHaveTextContent("sfc_term_1 · res_term_1");
    expect(popover).toHaveTextContent("term #7 · inc #3 (live)");

    // Clicking ? Keyboard shortcuts invokes onOpenShortcuts and closes popover
    fireEvent.click(screen.getByTestId("grid-shortcuts-trigger"));
    expect(onOpenShortcuts).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId("grid-diagnostics-popover")).toBeNull();

    // Reopen and dismiss via Escape
    fireEvent.click(screen.getByTestId("grid-diagnostics-trigger"));
    expect(screen.getByTestId("grid-diagnostics-popover")).toBeInTheDocument();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("grid-diagnostics-popover")).toBeNull();

    // Edge case: workspace === null, daemonHealth === undefined, non-terminal surface
    rerender(
      <ToastProvider>
        <TestSettingsDialogProvider>
          <ChromeProvider>
            <StandaloneSessionContextProvider value={{}}>
              <MetricsProvider value={null}>
                <HostMetricsProvider value={null}>
                  <InstanceNameValueProvider
                    value={{
                      instanceName: null,
                      hostname: "",
                      displayName: "",
                      canonicalUrl: null,
                      setInstanceName: vi.fn(),
                    }}
                  >
                    <GridStatusBar
                      workspace={null}
                      daemonHealth={undefined}
                      focusedSurface={{
                        id: "sfc_web_1",
                        kind: "webview",
                        resource_id: "res_web_1",
                      }}
                      focusedReconciled={{
                        id: "sfc_web_1",
                        kind: "webview",
                        resource_id: "res_web_1",
                        state: "ready",
                      }}
                      onOpenShortcuts={onOpenShortcuts}
                      expanded={false}
                      onToggleExpanded={vi.fn()}
                    />
                  </InstanceNameValueProvider>
                </HostMetricsProvider>
              </MetricsProvider>
            </StandaloneSessionContextProvider>
          </ChromeProvider>
        </TestSettingsDialogProvider>
      </ToastProvider>,
    );

    fireEvent.click(screen.getByTestId("grid-diagnostics-trigger"));
    const nullPopover = screen.getByTestId("grid-diagnostics-popover");
    expect(nullPopover).toHaveTextContent("None");
    expect(nullPopover).toHaveTextContent("no workspace");
    expect(nullPopover).toHaveTextContent("sfc_web_1 · res_web_1");

    // Outside mousedown dismisses popover
    fireEvent.mouseDown(document.body);
    expect(screen.queryByTestId("grid-diagnostics-popover")).toBeNull();
  });
});
