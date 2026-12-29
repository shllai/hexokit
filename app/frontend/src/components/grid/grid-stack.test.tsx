import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { stubMatchMedia } from "@/test-utils/match-media";
import type { LayoutStackNode, Resource, Surface, Tab } from "@/types/grid";
import { GridStack } from "./grid-stack";

vi.mock("./surfaces/grid-surface-view", () => ({
  GridSurfaceView: ({ surface }: { surface: Surface }) => (
    <div data-testid={`mock-surface-${surface.id}`}>{surface.title ?? surface.kind}</div>
  ),
}));

const baseTabs: Tab[] = [
  { id: "tab_1", title: "Tab 1", focused_stack_id: "stk_1", layout: null },
  { id: "tab_2", title: "Tab 2", focused_stack_id: "stk_2", layout: null },
];

const surfaces: Record<string, Surface> = {
  sfc_1: { id: "sfc_1", kind: "terminal", resource_id: "res_1", title: "Shell" },
  sfc_2: { id: "sfc_2", kind: "webview", resource_id: "res_2", title: "Docs" },
};

const resources: Record<string, Resource> = {
  res_1: {
    id: "res_1",
    kind: "terminal",
    terminal: { mux_id: "ws_1", terminal_id: 1, last_incarnation: 1, spawn: {} },
  },
  res_2: {
    id: "res_2",
    kind: "webview",
    webview: { url: "/present/@0/docs.html" },
  },
};

function makeProps(
  stack: LayoutStackNode,
  overrides: Partial<React.ComponentProps<typeof GridStack>> = {},
): React.ComponentProps<typeof GridStack> {
  return {
    stack,
    tabs: baseTabs,
    activeTabId: "tab_1",
    surfaces,
    resources,
    isFocused: true,
    isMaximized: false,
    guiCapture: false,
    onFocusStack: vi.fn(),
    onSelectSurface: vi.fn(),
    onReorderStack: vi.fn(),
    onAddSurface: vi.fn(),
    onAttachResource: vi.fn(),
    onSplitOutSurface: vi.fn(),
    onMoveSurfaceToTab: vi.fn(),
    onSmartCloseSurface: vi.fn(),
    onDetachSurface: vi.fn(),
    onRequestTerminateSurface: vi.fn(),
    onToggleMaximize: vi.fn(),
    onCopySurfaceLink: vi.fn(),
    onRespawnResource: vi.fn(),
    onRetryReconcile: vi.fn(),
    onUpdateWebviewUrl: vi.fn(),
    onToggleGuiCapture: vi.fn(),
    onStartChipStageDrag: vi.fn(),
    ...overrides,
  };
}

beforeEach(() => {
  stubMatchMedia((q) => !q.includes("pointer: coarse"));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("GridStack", () => {
  it("omits the 30px folder header and renders borderless when solo={true}", () => {
    const stack: LayoutStackNode = {
      type: "stack",
      id: "stk_1",
      active_surface_id: "sfc_1",
      surface_ids: ["sfc_1"],
    };

    render(<GridStack {...makeProps(stack, { solo: true })} />);

    const root = screen.getByTestId("grid-stack-stk_1");
    expect(root).toHaveAttribute("data-solo", "true");
    expect(root.className).toContain("border-0");
    expect(root.className).toContain("rounded-none");
    expect(root.className).not.toContain("rounded-sm");
    expect(screen.queryByTestId("grid-stack-header-stk_1")).toBeNull();
    expect(screen.getByTestId("mock-surface-sfc_1")).toBeInTheDocument();
  });

  it("renders the compact 30px header, single rounded-md border, and shared SVG icons (no Unicode glyphs) when non-solo", () => {
    const stack: LayoutStackNode = {
      type: "stack",
      id: "stk_1",
      active_surface_id: "sfc_1",
      surface_ids: ["sfc_1", "sfc_2"],
    };

    const { rerender } = render(<GridStack {...makeProps(stack, { solo: false })} />);

    const root = screen.getByTestId("grid-stack-stk_1");
    expect(root).toHaveAttribute("data-solo", "false");
    expect(root.className).toContain("rounded-md");
    expect(root.className).toContain("border-accent/80");
    expect(root.className).not.toContain("rounded-sm");

    const header = screen.getByTestId("grid-stack-header-stk_1");
    expect(header).toBeInTheDocument();

    const addBtn = screen.getByTestId("grid-stack-add-stk_1");
    const maxBtn = screen.getByTestId("grid-stack-maximize-stk_1");
    const menuBtn = screen.getByTestId("grid-stack-menu-stk_1");
    const closeBtn = screen.getByTestId("grid-stack-close-stk_1");

    expect(addBtn.querySelector('svg[data-icon="add-surface"]')).not.toBeNull();
    expect(maxBtn.querySelector('svg[data-icon="zoom"]')).not.toBeNull();
    expect(menuBtn.querySelector('svg[data-icon="more"]')).not.toBeNull();
    expect(closeBtn.querySelector('svg[data-icon="tile-close"]')).not.toBeNull();

    for (const btn of [addBtn, maxBtn, menuBtn, closeBtn]) {
      expect(btn.textContent).toBe("");
      expect(btn.textContent).not.toMatch(/[+⤢⤡⋯×]/);
    }

    // Unfocused & maximized states
    rerender(<GridStack {...makeProps(stack, { solo: false, isFocused: false, isMaximized: true })} />);
    expect(screen.getByTestId("grid-stack-stk_1").className).toContain("border-border");
    expect(screen.getByTestId("grid-stack-maximize-stk_1")).toHaveAttribute("aria-pressed", "true");
    expect(
      screen.getByTestId("grid-stack-maximize-stk_1").querySelector('svg[data-icon="zoom"]'),
    ).not.toBeNull();
  });

  it("opens add-surface and overflow menus with SVG icons and dismisses on Escape", () => {
    const stack: LayoutStackNode = {
      type: "stack",
      id: "stk_1",
      active_surface_id: "sfc_1",
      surface_ids: ["sfc_1", "sfc_2"],
    };

    render(<GridStack {...makeProps(stack)} />);

    fireEvent.click(screen.getByTestId("grid-stack-add-stk_1"));
    expect(screen.getByTestId("grid-stack-add-menu-stk_1")).toBeInTheDocument();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("grid-stack-add-menu-stk_1")).toBeNull();

    fireEvent.click(screen.getByTestId("grid-stack-menu-stk_1"));
    const overflowMenu = screen.getByTestId("grid-stack-overflow-menu-stk_1");
    expect(overflowMenu.querySelector('svg[data-icon="split-horizontal"]')).not.toBeNull();
    expect(overflowMenu.querySelector('svg[data-icon="split-vertical"]')).not.toBeNull();
    expect(overflowMenu.querySelector('svg[data-icon="copy-link"]')).not.toBeNull();
    expect(overflowMenu.querySelector('svg[data-icon="send-home"]')).not.toBeNull();
    expect(overflowMenu.querySelector('svg[data-icon="tile-close"]')).not.toBeNull();

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("grid-stack-overflow-menu-stk_1")).toBeNull();
  });
});
