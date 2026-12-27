import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { GridSurfaceView } from "./grid-surface-view";

afterEach(cleanup);

vi.mock("@/components/grid-terminal/grid-terminal", () => ({
  GridTerminal: ({
    muxId,
    terminalId,
    incarnation,
    testId,
  }: {
    muxId: string;
    terminalId: number;
    incarnation?: number;
    testId?: string;
  }) => (
    <div
      data-testid={testId ?? "mock-grid-terminal"}
      data-mux-id={muxId}
      data-terminal-id={String(terminalId)}
      data-incarnation={String(incarnation ?? 0)}
    >
      Live GridTerminal
    </div>
  ),
}));

vi.mock("@/components/web-frame-iframe", () => ({
  WebFrameIframe: ({ url }: { url: string }) => (
    <div data-testid="mock-webframe" data-url={url}>
      Mock WebFrameIframe
    </div>
  ),
}));

vi.mock("@/components/code-surface", () => ({
  codeServerSrc: (folder: string) => `/code/?folder=${encodeURIComponent(folder)}`,
  codeServerWorkspaceSrc: (ws: string) => `/code/?workspace=${encodeURIComponent(ws)}`,
  CodeSurface: ({ workspaceSrc, reachable }: { workspaceSrc: string | null; reachable: boolean }) => (
    <div data-testid="mock-code-surface" data-src={workspaceSrc} data-reachable={String(reachable)}>
      Mock CodeSurface
    </div>
  ),
}));

vi.mock("@/components/gui-surface", () => ({
  default: ({ capture }: { capture?: boolean }) => (
    <div data-testid="mock-gui-surface" data-capture={String(Boolean(capture))}>
      Mock GuiSurface
    </div>
  ),
}));

const noop = () => {};

function renderSurface(
  surface: Surface,
  resource: Resource,
  reconciled?: ReconciledSurface,
  overrides?: Partial<React.ComponentProps<typeof GridSurfaceView>>,
) {
  return render(
    <GridSurfaceView
      surface={surface}
      resource={resource}
      reconciled={reconciled}
      activeInStack={true}
      focused={true}
      guiCapture={false}
      onFocusRequest={noop}
      onRespawn={noop}
      onRetry={noop}
      onDetach={noop}
      onCloseView={noop}
      onTerminate={noop}
      onUpdateWebviewUrl={noop}
      onToggleGuiCapture={noop}
      {...overrides}
    />,
  );
}

describe("GridSurfaceView", () => {
  it("mounts GridTerminal when terminal is live and honest overlay when exited/restorable/daemon_unavailable", () => {
    const sfc: Surface = { id: "sfc_t", kind: "terminal", resource_id: "res_t", title: "Shell" };
    const res: Resource = {
      id: "res_t",
      kind: "terminal",
      terminal: { mux_id: "ws_1", terminal_id: 7, last_incarnation: 2, spawn: { cwd: "/tmp" } },
    };

    const { rerender } = renderSurface(sfc, res, {
      ...sfc,
      terminal: { mux_id: "ws_1", terminal_id: 7, incarnation: 2, state: "live" },
    });
    expect(screen.getByTestId("grid-terminal-sfc_t")).toHaveAttribute("data-terminal-id", "7");

    const onRespawn = vi.fn();
    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={res}
        reconciled={{
          ...sfc,
          terminal: {
            mux_id: "ws_1",
            terminal_id: 7,
            incarnation: 2,
            state: "restorable",
            manifest_cwd: "/work/repo",
            manifest_argv: ["/bin/zsh"],
          },
        }}
        activeInStack={true}
        focused={true}
        guiCapture={false}
        onFocusRequest={noop}
        onRespawn={onRespawn}
        onRetry={noop}
        onDetach={noop}
        onCloseView={noop}
        onTerminate={noop}
        onUpdateWebviewUrl={noop}
        onToggleGuiCapture={noop}
      />,
    );
    expect(screen.getByTestId("grid-surface-overlay")).toHaveAttribute("data-state", "restorable");
    expect(screen.getByText("/work/repo")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("grid-overlay-restore-btn"));
    expect(onRespawn).toHaveBeenCalledWith("res_t");

    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={res}
        reconciled={{
          ...sfc,
          terminal: { mux_id: "ws_1", terminal_id: 7, incarnation: 2, state: "daemon_unavailable" },
        }}
        activeInStack={true}
        focused={true}
        guiCapture={false}
        onFocusRequest={noop}
        onRespawn={onRespawn}
        onRetry={noop}
        onDetach={noop}
        onCloseView={noop}
        onTerminate={noop}
        onUpdateWebviewUrl={noop}
        onToggleGuiCapture={noop}
      />,
    );
    expect(screen.getByTestId("grid-surface-overlay")).toHaveAttribute(
      "data-state",
      "daemon_unavailable",
    );
    expect(screen.getByText(/remain unaffected/i)).toBeInTheDocument();
  });

  it("renders Webview address bar updates and blocked states", () => {
    const sfc: Surface = { id: "sfc_w", kind: "webview", resource_id: "res_w", title: "Docs" };
    const res: Resource = {
      id: "res_w",
      kind: "webview",
      webview: { url: "https://example.com" },
    };
    const onUpdateWebviewUrl = vi.fn();
    const { rerender } = renderSurface(
      sfc,
      res,
      { ...sfc, state: "ready" },
      { onUpdateWebviewUrl },
    );

    expect(screen.getByTestId("mock-webframe")).toHaveAttribute("data-url", "https://example.com");
    const input = screen.getByTestId("grid-webview-url-sfc_w");
    fireEvent.change(input, { target: { value: "shll.ai/docs" } });
    fireEvent.submit(input.closest("form")!);
    expect(onUpdateWebviewUrl).toHaveBeenCalledWith("sfc_w", "https://shll.ai/docs");

    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={res}
        reconciled={{ ...sfc, state: "blocked", reason: "unsafe scheme" }}
        activeInStack={true}
        focused={true}
        guiCapture={false}
        onFocusRequest={noop}
        onRespawn={noop}
        onRetry={noop}
        onDetach={noop}
        onCloseView={noop}
        onTerminate={noop}
        onUpdateWebviewUrl={onUpdateWebviewUrl}
        onToggleGuiCapture={noop}
      />,
    );
    expect(screen.getByTestId("grid-surface-overlay")).toHaveAttribute("data-state", "blocked");
  });

  it("renders VS Code and GUI surfaces including unavailable states and capture banner", async () => {
    const sfcCode: Surface = { id: "sfc_c", kind: "vscode", resource_id: "res_c", title: "Code" };
    const resCode: Resource = { id: "res_c", kind: "vscode", vscode: { folder: "/repo" } };
    const { rerender } = renderSurface(sfcCode, resCode, { ...sfcCode, state: "ready" });
    expect(screen.getByTestId("mock-code-surface")).toHaveAttribute(
      "data-src",
      "/code/?folder=%2Frepo",
    );

    rerender(
      <GridSurfaceView
        surface={sfcCode}
        resource={resCode}
        reconciled={{ ...sfcCode, state: "code_server_unavailable" }}
        activeInStack={true}
        focused={true}
        guiCapture={false}
        onFocusRequest={noop}
        onRespawn={noop}
        onRetry={noop}
        onDetach={noop}
        onCloseView={noop}
        onTerminate={noop}
        onUpdateWebviewUrl={noop}
        onToggleGuiCapture={noop}
      />,
    );
    expect(screen.getByTestId("grid-surface-overlay")).toHaveAttribute(
      "data-state",
      "code_server_unavailable",
    );

    const sfcGui: Surface = { id: "sfc_g", kind: "gui", resource_id: "res_g", title: "GUI" };
    const resGui: Resource = { id: "res_g", kind: "gui", gui: { target: "host" } };
    const onToggleGuiCapture = vi.fn();
    rerender(
      <GridSurfaceView
        surface={sfcGui}
        resource={resGui}
        reconciled={{ ...sfcGui, state: "ready" }}
        activeInStack={true}
        focused={true}
        guiCapture={true}
        onFocusRequest={noop}
        onRespawn={noop}
        onRetry={noop}
        onDetach={noop}
        onCloseView={noop}
        onTerminate={noop}
        onUpdateWebviewUrl={noop}
        onToggleGuiCapture={onToggleGuiCapture}
      />,
    );
    expect(await screen.findByTestId("mock-gui-surface")).toHaveAttribute("data-capture", "true");
    expect(screen.getByTestId("grid-gui-capture-banner")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("grid-gui-capture-toggle"));
    expect(onToggleGuiCapture).toHaveBeenCalledTimes(1);
  });
});
