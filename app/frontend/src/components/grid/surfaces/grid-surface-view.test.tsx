import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { validateGridWebviewUrl } from "@/lib/web-url";
import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { GridSurfaceView } from "./grid-surface-view";

afterEach(cleanup);

vi.mock("@/components/grid-terminal/grid-terminal", () => ({
  GridTerminal: ({
    muxId,
    terminalId,
    incarnation,
    priority,
    focused,
    testId,
  }: {
    muxId: string;
    terminalId: number;
    incarnation?: number;
    priority?: string;
    focused?: boolean;
    testId?: string;
  }) => (
    <div
      data-testid={testId ?? "mock-grid-terminal"}
      data-mux-id={muxId}
      data-terminal-id={String(terminalId)}
      data-incarnation={String(incarnation ?? 0)}
      data-priority={priority ?? ""}
      data-focused={String(Boolean(focused))}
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

  it("assigns priority='high' only when activeInStack && focused, 'normal' when unfocused, and 'paused' when hidden in stack", () => {
    const sfc: Surface = { id: "sfc_p", kind: "terminal", resource_id: "res_p", title: "Shell" };
    const res: Resource = {
      id: "res_p",
      kind: "terminal",
      terminal: { mux_id: "ws_1", terminal_id: 9, last_incarnation: 1 },
    };
    const reconciled: ReconciledSurface = {
      ...sfc,
      terminal: { mux_id: "ws_1", terminal_id: 9, incarnation: 1, state: "live" },
    };

    const { rerender } = renderSurface(sfc, res, reconciled, {
      activeInStack: true,
      focused: true,
    });
    expect(screen.getByTestId("grid-terminal-sfc_p")).toHaveAttribute("data-priority", "high");
    expect(screen.getByTestId("grid-terminal-sfc_p")).toHaveAttribute("data-focused", "true");

    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={res}
        reconciled={reconciled}
        activeInStack={true}
        focused={false}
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
    expect(screen.getByTestId("grid-terminal-sfc_p")).toHaveAttribute("data-priority", "normal");
    expect(screen.getByTestId("grid-terminal-sfc_p")).toHaveAttribute("data-focused", "false");

    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={res}
        reconciled={reconciled}
        activeInStack={false}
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
    expect(screen.getByTestId("grid-terminal-sfc_p")).toHaveAttribute("data-priority", "paused");
    expect(screen.getByTestId("grid-terminal-sfc_p")).toHaveAttribute("data-focused", "false");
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

  it("blocks same-origin SPA self-embed routes on both submit and stored render while permitting content prefixes", () => {
    // Pure validator checks
    expect(validateGridWebviewUrl("/present/doc.html", "http://localhost:3000").allowed).toBe(true);
    expect(validateGridWebviewUrl("/proxy/3000/", "http://localhost:3000").allowed).toBe(true);
    expect(validateGridWebviewUrl("/files/out.png", "http://localhost:3000").allowed).toBe(true);
    expect(
      validateGridWebviewUrl("/api/plans/p1/artifacts/report.html", "http://localhost:3000").allowed,
    ).toBe(true);
    expect(validateGridWebviewUrl("https://example.com", "http://localhost:3000").allowed).toBe(true);

    for (const bad of [
      "/",
      "/workspace",
      "/workspace/ws_1",
      "/workspace/ws_1/tab_01JH8888888888888888888888",
      "/grid",
      "/grid/ws_1",
      "/plan/p1",
      "/board/b1",
      "/api/health",
      "/present/../workspace/ws_1",
      "/present/../grid/ws_1",
      "http://localhost:3000/workspace/ws_1",
      "http://localhost:3000/grid/ws_1",
    ]) {
      expect(validateGridWebviewUrl(bad, "http://localhost:3000").allowed, bad).toBe(false);
    }

    const sfc: Surface = { id: "sfc_guard", kind: "webview", resource_id: "res_guard", title: "Docs" };
    const onUpdateWebviewUrl = vi.fn();
    const { rerender } = renderSurface(
      sfc,
      { id: "res_guard", kind: "webview", webview: { url: "/present/doc.html" } },
      { ...sfc, state: "ready" },
      { onUpdateWebviewUrl },
    );
    expect(screen.getByTestId("mock-webframe")).toHaveAttribute("data-url", "/present/doc.html");

    const input = screen.getByTestId("grid-webview-url-sfc_guard");
    for (const badInput of ["/workspace/ws_1", "/grid/ws_1", "/present/../workspace/ws_1", "/"]) {
      fireEvent.change(input, { target: { value: badInput } });
      fireEvent.submit(input.closest("form")!);
      expect(onUpdateWebviewUrl).not.toHaveBeenCalled();
      expect(screen.getByText(/Cannot embed HexoKit app routes/i)).toBeInTheDocument();
    }

    // Stored disallowed URL renders blocked overlay with zero iframe mounted
    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={{ id: "res_guard", kind: "webview", webview: { url: "/workspace/ws_1" } }}
        reconciled={{ ...sfc, state: "ready" }}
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
    expect(screen.queryByTestId("mock-webframe")).not.toBeInTheDocument();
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
