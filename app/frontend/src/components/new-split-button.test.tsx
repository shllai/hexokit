import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, cleanup, fireEvent, within } from "@testing-library/react";
import { NewSplitButton } from "./new-split-button";
import type { PaletteAction } from "@/components/command-palette";
import type { EffectiveBinding } from "@/lib/keybindings";

let mockActions: PaletteAction[] = [];
let mockSlot: { server: string; sessionName: string } | null = null;
let mockRouteServer: string | null = null;
let mockBindings = new Map<string, Partial<EffectiveBinding>>();

vi.mock("@/contexts/palette-actions-context", () => ({
  usePaletteActionsApi: () => ({ getAllActions: () => mockActions, setRouteActions: () => {} }),
}));
vi.mock("@/contexts/top-bar-slot-context", () => ({
  useTopBarSlot: () => mockSlot,
}));
vi.mock("@/contexts/session-context", () => ({
  useCurrentServerFromRoute: () => mockRouteServer,
}));
vi.mock("@/hooks/use-keybindings", () => ({
  useKeybindings: () => ({ byAction: mockBindings, host: { platform: "mac", shell: false } }),
}));
vi.mock("@/hooks/use-occludes", () => ({ useOccludes: () => {} }));

function action(id: string, onSelect = vi.fn()): PaletteAction & { onSelect: ReturnType<typeof vi.fn> } {
  return { id, label: id, onSelect };
}

beforeEach(() => {
  mockActions = [];
  mockSlot = null;
  mockRouteServer = null;
  mockBindings = new Map();
});
afterEach(cleanup);

describe("NewSplitButton trigger", () => {
  it("workspace and plan render a single + New ▾ menu trigger", () => {
    for (const mode of ["workspace", "plan"] as const) {
      cleanup();
      render(<NewSplitButton mode={mode} />);
      const trigger = screen.getByTestId("new-split-caret");
      expect(trigger).toHaveTextContent("+ New");
      expect(trigger).toHaveAttribute("aria-haspopup", "menu");
      expect(screen.queryByTestId("new-split-primary")).not.toBeInTheDocument();
    }
  });

  it("host: a plain `+ Workspace` button with no caret runs create-server", () => {
    const createServer = action("create-server");
    mockActions = [createServer];
    render(<NewSplitButton mode="host" />);
    expect(screen.getByTestId("new-split-primary")).toHaveTextContent("+ Workspace");
    expect(screen.queryByTestId("new-split-caret")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("new-split-primary"));
    expect(createServer.onSelect).toHaveBeenCalledTimes(1);
  });

  it("iconOnly hides the label but keeps the accessible name and opens the menu", () => {
    mockActions = [action("create-server")];
    render(<NewSplitButton mode="workspace" iconOnly />);
    const trigger = screen.getByTestId("new-split-caret");
    expect(trigger).not.toHaveTextContent("+ New");
    expect(trigger).toHaveAttribute("aria-label", "Create tab, split, or workspace");
    fireEvent.click(trigger);
    expect(screen.getByTestId("new-split-menu")).toBeInTheDocument();
  });

  it("rk-daemon renders plain + Workspace with no caret across workspace and plan modes", () => {
    const createServer = action("create-server");
    mockActions = [createServer, action("create-window"), action("create-session-instant")];

    mockRouteServer = "rk-daemon";
    mockSlot = { server: "rk-daemon", sessionName: "rk-daemon" };
    const { rerender } = render(<NewSplitButton mode="workspace" />);
    expect(screen.getByTestId("new-split-primary")).toHaveTextContent("+ Workspace");
    expect(screen.queryByTestId("new-split-caret")).not.toBeInTheDocument();

    rerender(<NewSplitButton mode="plan" />);
    expect(screen.getByTestId("new-split-primary")).toHaveTextContent("+ Workspace");
    expect(screen.queryByTestId("new-split-caret")).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId("new-split-primary"));
    expect(createServer.onSelect).toHaveBeenCalledTimes(1);
  });
});

describe("NewSplitButton Creation Triad menu", () => {
  const terminalActions = () => [
    action("create-window"),
    action("tab-launcher-open"),
    action("split-new-tab"),
    action("reopen-window"),
    action("create-server"),
    action("create-session"),
    action("create-session-at-folder"),
    action("create-window-at-folder"),
    action("create-iframe-window"),
  ];

  it("workspace route: renders Creation Triad sections and omits unregistered ids", () => {
    mockRouteServer = "work";
    mockActions = terminalActions();
    render(<NewSplitButton mode="workspace" />);
    fireEvent.click(screen.getByTestId("new-split-caret"));
    const menu = screen.getByTestId("new-split-menu");
    expect(within(menu).getByText("IN work")).toBeInTheDocument();
    expect(within(menu).getAllByRole("menuitem").map((r) => r.getAttribute("data-action-id"))).toEqual([
      "create-window",
      "tab-launcher-open",
      "split-new-tab",
      "reopen-window",
      "create-server",
      "create-session",
      "create-window-at-folder",
      "create-iframe-window",
    ]);
  });

  it("omits rows whose palette id is not registered on the route (omit-not-disable)", () => {
    mockRouteServer = "work";
    mockActions = terminalActions().filter((a) => a.id !== "reopen-window" && a.id !== "split-new-tab");
    render(<NewSplitButton mode="workspace" />);
    fireEvent.click(screen.getByTestId("new-split-caret"));
    const ids = within(screen.getByTestId("new-split-menu"))
      .getAllByRole("menuitem")
      .map((r) => r.getAttribute("data-action-id"));
    expect(ids).not.toContain("reopen-window");
    expect(ids).not.toContain("split-new-tab");
    expect(ids).toContain("create-window");
  });

  it("shows trailing keycaps only for enabled bindings", () => {
    mockRouteServer = "work";
    mockActions = terminalActions();
    mockBindings = new Map<string, Partial<EffectiveBinding>>([
      ["create-session", { enabled: true, code: "KeyT", tier: "optcmd" }],
      ["create-window", { enabled: true, code: "KeyT", tier: "cmd" }],
      ["create-server", { enabled: false, code: "KeyN", tier: "cmd" }],
    ]);
    render(<NewSplitButton mode="workspace" />);
    fireEvent.click(screen.getByTestId("new-split-caret"));
    const menu = screen.getByTestId("new-split-menu");
    expect(within(within(menu).getByText("New group").closest("button")!).getByText("⌥⌘T")).toBeInTheDocument();
    expect(within(within(menu).getByText("New tab").closest("button")!).getByText("⌘T")).toBeInTheDocument();
    expect(within(within(menu).getByText("Workspaces & repos…").closest("button")!).queryByText("⌘N")).not.toBeInTheDocument();
  });

  it("section headers keep the real case of workspace names (no uppercase transform)", () => {
    mockRouteServer = "Work";
    mockActions = terminalActions();
    render(<NewSplitButton mode="workspace" />);
    fireEvent.click(screen.getByTestId("new-split-caret"));
    const header = within(screen.getByTestId("new-split-menu")).getByText("IN Work");
    expect(header.className).not.toMatch(/(^|\s)uppercase(\s|$)/);
  });

  it("align=end opens the menu leftward from the control's right edge; the default opens rightward", () => {
    mockActions = terminalActions();
    const { unmount } = render(<NewSplitButton mode="workspace" align="end" />);
    fireEvent.click(screen.getByTestId("new-split-caret"));
    expect(screen.getByTestId("new-split-menu").className).toContain("right-0");
    expect(screen.getByTestId("new-split-menu").className).not.toContain("left-0");
    unmount();
    render(<NewSplitButton mode="workspace" />);
    fireEvent.click(screen.getByTestId("new-split-caret"));
    expect(screen.getByTestId("new-split-menu").className).toContain("left-0");
  });

  it("Escape closes the menu and returns focus to the trigger", () => {
    mockActions = terminalActions();
    render(<NewSplitButton mode="workspace" />);
    fireEvent.click(screen.getByTestId("new-split-caret"));
    expect(screen.getByTestId("new-split-menu")).toBeInTheDocument();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("new-split-menu")).not.toBeInTheDocument();
    expect(screen.getByTestId("new-split-caret")).toHaveFocus();
  });
});
