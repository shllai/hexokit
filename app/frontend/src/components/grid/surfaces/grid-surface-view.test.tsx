import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useEffect } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "@/components/toast";
import { ChromeProvider } from "@/contexts/chrome-context";
import { FocusedTerminalProvider } from "@/contexts/focused-terminal-context";
import { hydrateComposeDrafts, hydrateComposeSentHistory } from "@/lib/compose-draft-store";
import type { GridTerminalMux } from "@/lib/hexomux/grid-mux";
import { openSafeTerminalUrl } from "@/lib/hexomux/safe-url";
import { TERMINAL_FIND_OPEN_EVENT } from "@/lib/terminal-find";
import { Opcode } from "@/lib/hexomux/types";
import { validateGridWebviewUrl } from "@/lib/web-url";
import type { FrameChromeState, WebFrameEngineHandle } from "@/lib/web-frame-engine";
import { WEB_NATIVE_ENGINE_PREF_KEY } from "@/lib/web-engine-pref";
import type { ReconciledSurface, Resource, Surface } from "@/types/grid";
import { getActiveGridTerminal } from "./grid-active-terminal";
import { GridSurfaceView } from "./grid-surface-view";
import { GridTerminalSurface } from "./grid-terminal-surface";

const routerMock = vi.hoisted(() => ({
  navigate: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => routerMock.navigate,
}));

const streamMocks = vi.hoisted(() => ({
  isOwner: true,
  readOnly: false,
  incarnation: 2,
  inputKey: vi.fn(() => true),
  inputPaste: vi.fn(() => true),
  inputText: vi.fn(() => true),
  inputRaw: vi.fn(() => true),
  focus: vi.fn(),
  unsubscribe: vi.fn(),
  retryIframe: vi.fn(),
  destroyNative: vi.fn(),
  destroyIframe: vi.fn(),
}));

beforeEach(() => {
  localStorage.clear();
  hydrateComposeDrafts();
  hydrateComposeSentHistory();
  streamMocks.isOwner = true;
  streamMocks.readOnly = false;
  streamMocks.incarnation = 2;
  streamMocks.inputKey.mockClear().mockReturnValue(true);
  streamMocks.inputPaste.mockClear().mockReturnValue(true);
  streamMocks.inputText.mockClear().mockReturnValue(true);
  streamMocks.inputRaw.mockClear().mockReturnValue(true);
  streamMocks.focus.mockClear();
  streamMocks.unsubscribe.mockClear();
  streamMocks.retryIframe.mockClear();
  streamMocks.destroyNative.mockClear();
  streamMocks.destroyIframe.mockClear();
  routerMock.navigate.mockClear();
});

afterEach(() => {
  cleanup();
  delete (window as unknown as { runkitShell?: unknown }).runkitShell;
  vi.restoreAllMocks();
});

vi.mock("@/components/grid-terminal/grid-terminal", () => ({
  GridTerminal: ({
    mux,
    muxId,
    terminalId,
    incarnation,
    priority,
    focused,
    findOpen,
    onFindOpenChange,
    testId,
  }: {
    mux?: GridTerminalMux;
    muxId: string;
    terminalId: number;
    incarnation?: number;
    priority?: string;
    focused?: boolean;
    findOpen?: boolean;
    onFindOpenChange?: (open: boolean) => void;
    testId?: string;
  }) => {
    useEffect(() => {
      if (!mux) return;
      const sub = mux.subscribe({ muxId, terminalId, incarnation }, {});
      return () => sub.unsubscribe();
    }, [mux, muxId, terminalId, incarnation]);

    return (
      <div
        data-testid={testId ?? "mock-grid-terminal"}
        data-mux-id={muxId}
        data-terminal-id={String(terminalId)}
        data-incarnation={String(incarnation ?? 0)}
        data-priority={priority ?? ""}
        data-focused={String(Boolean(focused))}
        data-find-open={String(Boolean(findOpen))}
      >
        Live GridTerminal
        {findOpen && (
          <div data-testid="mock-grid-find-bar">
            FindBar Open
            <button type="button" onClick={() => onFindOpenChange?.(false)}>
              Close Find
            </button>
          </div>
        )}
      </div>
    );
  },
}));

vi.mock("@/lib/hexomux/grid-mux", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hexomux/grid-mux")>();
  const fakeMux = new actual.GridTerminalMux();
  fakeMux.subscribe = (opts) => ({
    id: 1,
    muxId: opts.muxId,
    terminalId: opts.terminalId,
    get incarnation() {
      return streamMocks.incarnation;
    },
    get readOnly() {
      return streamMocks.readOnly;
    },
    get isOwner() {
      return streamMocks.isOwner;
    },
    setCallbacks: () => {},
    focus: streamMocks.focus,
    resync: () => {},
    setPriority: () => {},
    setOffscreenPaused: () => {},
    inputText: streamMocks.inputText,
    inputKey: streamMocks.inputKey,
    inputPaste: streamMocks.inputPaste,
    inputRaw: streamMocks.inputRaw,
    inputMouse: () => true,
    inputFocus: () => true,
    resize: () => true,
    scrollbackGet: async () => ({
      opcode: Opcode.ScrollbackPage,
      ref: {
        muxId: opts.muxId,
        terminalId: BigInt(opts.terminalId),
        incarnation: BigInt(opts.incarnation ?? 0),
      },
      totalLines: 0,
      offsetFromBottom: 0,
      historyEpoch: 0n,
      earliestLineId: 0n,
      firstLineId: 0n,
      truncatedLines: 0n,
      flags: 0,
      cols: 80,
      rows: [],
    }),
    unsubscribe: streamMocks.unsubscribe,
  });
  return {
    ...actual,
    getGridTerminalMux: () => fakeMux,
  };
});

vi.mock("@/components/web-frame-iframe", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/components/web-frame-iframe")>();
  return {
    ...actual,
    WebFrameIframe: ({
      url,
      zoom,
      onState,
      registerHandle,
      unregisterHandle,
    }: {
      url: string;
      zoom?: number;
      onState?: (u: string, next: FrameChromeState) => void;
      registerHandle?: (u: string, h: WebFrameEngineHandle) => void;
      unregisterHandle?: (u: string) => void;
    }) => {
      useEffect(() => {
        registerHandle?.(url, {
          kind: "iframe",
          reload: () => {},
          retry: () => streamMocks.retryIframe(url),
          back: () => {},
          forward: () => {},
          find: () => {},
          stopFind: () => {},
          destroy: () => streamMocks.destroyIframe(url),
        });
        return () => unregisterHandle?.(url);
      }, [url, registerHandle, unregisterHandle]);
      return (
        <div data-testid="mock-webframe" data-url={url} data-zoom={String(zoom ?? 1)}>
          Mock WebFrameIframe
          <button
            type="button"
            data-testid="mock-trigger-tile-error"
            onClick={() =>
              onState?.(url, {
                loading: false,
                supports: actual.WEB_FRAME_IFRAME_DEFAULT_CAPABILITIES,
                trackedLocation: url,
                title: null,
                favicon: null,
                tileError: { kind: "unreachable", host: "localhost", reason: "connection refused" },
                canGoBack: false,
                canGoForward: false,
                find: null,
              })
            }
          >
            Trigger Error
          </button>
        </div>
      );
    },
  };
});

vi.mock("@/components/web-frame-native", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/components/web-frame-native")>();
  return {
    ...actual,
    WebFrameNative: ({
      url,
      zoom,
      retentionScope,
      registerHandle,
      unregisterHandle,
    }: {
      url: string;
      zoom?: number;
      retentionScope?: { server: string; windowId: string };
      registerHandle?: (u: string, h: WebFrameEngineHandle) => void;
      unregisterHandle?: (u: string) => void;
    }) => {
      useEffect(() => {
        registerHandle?.(url, {
          kind: "native",
          reload: () => {},
          retry: () => {},
          back: () => {},
          forward: () => {},
          find: () => {},
          stopFind: () => {},
          destroy: () => streamMocks.destroyNative(url),
        });
        return () => unregisterHandle?.(url);
      }, [url, registerHandle, unregisterHandle]);
      return (
        <div
          data-testid="mock-webframe-native"
          data-url={url}
          data-zoom={String(zoom ?? 1)}
          data-retention={retentionScope ? `${retentionScope.server}:${retentionScope.windowId}` : ""}
        >
          Mock WebFrameNative
        </div>
      );
    },
  };
});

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

  it("wires docked ComposeStrip (submit, insert, enter, and read-only draft retention) + active terminal registry", async () => {
    localStorage.setItem("hexokit-compose-strip", "true");
    const sfc: Surface = { id: "sfc_cmp", kind: "terminal", resource_id: "res_cmp", title: "Agent Shell" };
    const res: Resource = { id: "res_cmp", kind: "terminal", terminal: { mux_id: "ws_1", terminal_id: 11, last_incarnation: 2 } };
    const rec: ReconciledSurface = {
      ...sfc,
      terminal: { mux_id: "ws_1", terminal_id: 11, incarnation: 2, state: "live" },
    };

    const { unmount } = render(
      <ToastProvider>
        <ChromeProvider>
          <FocusedTerminalProvider>
            <GridSurfaceView
              surface={sfc}
              resource={res}
              reconciled={rec}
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
            />
          </FocusedTerminalProvider>
        </ChromeProvider>
      </ToastProvider>,
    );

    expect(getActiveGridTerminal()?.surfaceId).toBe("sfc_cmp");
    const composeInput = screen.getByTestId("compose-strip-input") as HTMLTextAreaElement;

    // Empty Enter -> bare Enter
    await act(async () => {
      fireEvent.keyDown(composeInput, { key: "Enter" });
    });
    expect(streamMocks.inputKey).toHaveBeenLastCalledWith("Enter");

    // Non-empty Alt+Enter -> inputPaste without Enter
    fireEvent.change(composeInput, { target: { value: "npm test" } });
    await act(async () => {
      fireEvent.keyDown(composeInput, { key: "Enter", altKey: true });
    });
    expect(streamMocks.inputPaste).toHaveBeenLastCalledWith("npm test", "utf8");
    expect(composeInput.value).toBe("");

    // Non-empty Enter -> inputPaste + Enter
    fireEvent.change(composeInput, { target: { value: "echo hi" } });
    await act(async () => {
      fireEvent.keyDown(composeInput, { key: "Enter" });
    });
    expect(streamMocks.inputPaste).toHaveBeenLastCalledWith("echo hi", "utf8");
    expect(streamMocks.inputKey).toHaveBeenLastCalledWith("Enter");
    expect(composeInput.value).toBe("");

    // Read-only stream rejects cleanly and keeps unsent draft
    streamMocks.readOnly = true;
    fireEvent.change(composeInput, { target: { value: "unsent draft" } });
    await act(async () => {
      fireEvent.keyDown(composeInput, { key: "Enter" });
    });
    expect(composeInput.value).toBe("unsent draft");

    unmount();
    expect(getActiveGridTerminal()).toBeNull();
  });

  it("opens terminal FindBar via TtyOverflowMenu and TERMINAL_FIND_OPEN_EVENT, and projects TtyUsagePopover telemetry", () => {
    const sfc: Surface = { id: "sfc_tty", kind: "terminal", resource_id: "res_tty", title: "Claude" };
    const res: Resource = { id: "res_tty", kind: "terminal", terminal: { mux_id: "ws_1", terminal_id: 5, last_incarnation: 1 } };
    const rec: ReconciledSurface = {
      ...sfc,
      terminal: {
        mux_id: "ws_1",
        terminal_id: 5,
        incarnation: 1,
        state: "live",
        agent: {
          mux_id: "ws_1",
          terminal_id: 5,
          state: "active",
          agent_session: "claude:sess-1",
          context_usage: "86000|200000|68.4|1765516060|1234|claude:sess-1|claude-opus-4-6|400|high",
        },
      },
    };

    renderSurface(sfc, res, rec);
    // TtyUsagePopover telemetry renders percentage and tokens
    expect(screen.getByTestId("tty-hdr-ctx")).toHaveTextContent("43%");
    expect(screen.getByTestId("tty-hdr-ctx-tokens")).toHaveTextContent("86k/200k");

    // TtyOverflowMenu opens Find in terminal
    fireEvent.click(screen.getByRole("button", { name: "More terminal actions" }));
    fireEvent.click(screen.getByRole("menuitem", { name: /Find in terminal/i }));
    expect(screen.getByTestId("grid-terminal-sfc_tty")).toHaveAttribute("data-find-open", "true");
    expect(screen.getByTestId("mock-grid-find-bar")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Close Find" }));
    expect(screen.getByTestId("grid-terminal-sfc_tty")).toHaveAttribute("data-find-open", "false");

    // TERMINAL_FIND_OPEN_EVENT also opens FindBar
    act(() => {
      document.dispatchEvent(new CustomEvent(TERMINAL_FIND_OPEN_EVENT));
    });
    expect(screen.getByTestId("grid-terminal-sfc_tty")).toHaveAttribute("data-find-open", "true");
  });

  it("handles TERMINAL_LINK_EVENT with single-open internal/external routing and blocks unsafe URLs", () => {
    const openSpy = vi.spyOn(window, "open").mockImplementation(() => null);
    const onOpenWebviewLink = vi.fn();
    const sfc: Surface = { id: "sfc_lnk", kind: "terminal", resource_id: "res_lnk", title: "Links" };
    const res: Resource = { id: "res_lnk", kind: "terminal", terminal: { mux_id: "ws_1", terminal_id: 3, last_incarnation: 1 } };
    const rec: ReconciledSurface = {
      ...sfc,
      terminal: { mux_id: "ws_1", terminal_id: 3, incarnation: 1, state: "live" },
    };

    render(
      <GridTerminalSurface
        surface={sfc}
        resource={res}
        reconciled={rec}
        activeInStack={true}
        focused={true}
        onOpenWebviewLink={onOpenWebviewLink}
        onFocusRequest={noop}
        onRespawn={noop}
        onRetry={noop}
        onDetach={noop}
        onCloseView={noop}
        onTerminate={noop}
      />,
    );

    // Unsafe URLs never dispatch to webview or window.open
    expect(openSafeTerminalUrl("javascript:alert(1)", { mode: "internal" })).toBe(false);
    expect(onOpenWebviewLink).not.toHaveBeenCalled();
    expect(openSpy).not.toHaveBeenCalled();

    // Internal HTTP(S) click opens once via webview handler (never window.open)
    expect(openSafeTerminalUrl("https://docs.example.com/guide", { mode: "internal" })).toBe(true);
    expect(onOpenWebviewLink).toHaveBeenCalledTimes(1);
    expect(onOpenWebviewLink).toHaveBeenCalledWith("https://docs.example.com/guide");
    expect(openSpy).not.toHaveBeenCalled();

    // External Cmd/Ctrl+click calls window.open strictly once
    expect(openSafeTerminalUrl("https://docs.example.com/guide", { mode: "external" })).toBe(true);
    expect(openSpy).toHaveBeenCalledTimes(1);
    expect(openSpy).toHaveBeenCalledWith(
      "https://docs.example.com/guide",
      "_blank",
      "noopener,noreferrer",
    );

    // Internal canonical Grid link navigates in-app without window.open
    const gridUrl = `${window.location.origin}/workspace/alpha/tab_01JH8888888888888888888888#sfc_01JH8888888888888888888888`;
    expect(openSafeTerminalUrl(gridUrl, { mode: "internal" })).toBe(true);
    expect(routerMock.navigate).toHaveBeenCalledWith({
      to: "/workspace/$workspace/$tab",
      params: { workspace: "alpha", tab: "tab_01JH8888888888888888888888" },
      hash: "sfc_01JH8888888888888888888888",
    });
    expect(openSpy).toHaveBeenCalledTimes(1);
  });

  it("selects WebFrameNative in Electron shell vs WebFrameIframe in browser, renders SVG URL bar + empty prompt, and destroys guest on URL replace", () => {
    const sfc: Surface = { id: "sfc_web_eng", kind: "webview", resource_id: "res_web_eng", title: "Web" };

    // 1. Blank URL renders clean onboarding prompt even when backend reports unreachable ("empty webview url")
    const { rerender } = renderSurface(
      sfc,
      { id: "res_web_eng", kind: "webview", webview: { url: "" } },
      { ...sfc, state: "unreachable", reason: "empty webview url" },
    );
    expect(screen.getByTestId("grid-webview-empty")).toBeInTheDocument();
    expect(screen.queryByTestId("grid-surface-overlay")).toBeNull();
    // No raw Unicode arrow buttons
    expect(screen.queryByText("◀")).toBeNull();
    expect(screen.queryByText("▶")).toBeNull();

    // 2. Desktop Shell with runkitShell.web mounts WebFrameNative + retentionScope + WebOverflowMenu zoom
    (window as unknown as { runkitShell?: unknown }).runkitShell = {
      web: {
        create: vi.fn(),
        destroy: vi.fn(),
        bounds: vi.fn(),
        visible: vi.fn(),
        load: vi.fn(),
        reload: vi.fn(),
        back: vi.fn(),
        forward: vi.fn(),
        find: vi.fn(),
        stopFind: vi.fn(),
        zoom: vi.fn(),
        chords: vi.fn(),
        devtools: vi.fn(),
        onEvent: vi.fn(() => () => {}),
      },
    };
    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={{ id: "res_web_eng", kind: "webview", webview: { url: "https://shll.ai/docs" } }}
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
        onUpdateWebviewUrl={noop}
        onToggleGuiCapture={noop}
      />,
    );
    expect(screen.getByTestId("mock-webframe-native")).toHaveAttribute(
      "data-retention",
      "grid:sfc_web_eng",
    );
    expect(screen.getByTestId("web-kind-chip")).toHaveTextContent("external");
    expect(screen.getByTestId("grid-webview-url-sfc_web_eng")).toHaveValue("shll.ai/docs");

    // Replacing URL calls destroy() on outgoing native guest
    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={{ id: "res_web_eng", kind: "webview", webview: { url: "/present/@0/a.html" } }}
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
        onUpdateWebviewUrl={noop}
        onToggleGuiCapture={noop}
      />,
    );
    expect(streamMocks.destroyNative).toHaveBeenCalledWith("https://shll.ai/docs");
    expect(screen.getByTestId("web-kind-chip")).toHaveTextContent("present");

    // Opting out of native engine falls back to WebFrameIframe
    act(() => {
      localStorage.setItem(WEB_NATIVE_ENGINE_PREF_KEY, "false");
      window.dispatchEvent(new StorageEvent("storage", { key: WEB_NATIVE_ENGINE_PREF_KEY, newValue: "false" }));
    });
    expect(screen.getByTestId("mock-webframe")).toBeInTheDocument();
  });

  it("recovers cleanly from frameState.tileError on Retry and on subsequent storedUrl navigation", () => {
    const sfc: Surface = { id: "sfc_err", kind: "webview", resource_id: "res_err", title: "Preview" };
    const onRetry = vi.fn();

    const { rerender } = renderSurface(
      sfc,
      { id: "res_err", kind: "webview", webview: { url: "/proxy/3000/" } },
      { ...sfc, state: "ready" },
      { onRetry },
    );

    // 1. Engine reports tileError -> overlay renders over mounted engine
    fireEvent.click(screen.getByTestId("mock-trigger-tile-error"));
    expect(screen.getByTestId("grid-surface-overlay")).toHaveAttribute("data-state", "unreachable");

    // Clicking Retry invokes handle.retry() + onRetry() and clears the wedged error overlay
    fireEvent.click(screen.getByTestId("grid-overlay-retry-btn"));
    expect(streamMocks.retryIframe).toHaveBeenCalledWith("/proxy/3000/");
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId("grid-surface-overlay")).toBeNull();
    expect(screen.getByTestId("mock-webframe")).toBeInTheDocument();

    // 2. Subsequent storedUrl change after a tileError also clears the error overlay
    fireEvent.click(screen.getByTestId("mock-trigger-tile-error"));
    expect(screen.getByTestId("grid-surface-overlay")).toHaveAttribute("data-state", "unreachable");

    rerender(
      <GridSurfaceView
        surface={sfc}
        resource={{ id: "res_err", kind: "webview", webview: { url: "/present/@0/fresh.html" } }}
        reconciled={{ ...sfc, state: "ready" }}
        activeInStack={true}
        focused={true}
        guiCapture={false}
        onFocusRequest={noop}
        onRespawn={noop}
        onRetry={onRetry}
        onDetach={noop}
        onCloseView={noop}
        onTerminate={noop}
        onUpdateWebviewUrl={noop}
        onToggleGuiCapture={noop}
      />,
    );
    expect(screen.queryByTestId("grid-surface-overlay")).toBeNull();
    expect(screen.getByTestId("mock-webframe")).toHaveAttribute("data-url", "/present/@0/fresh.html");
  });

  it("uses registry chord hint (without retired Shift+Alt+G) in GridGUISurface capture banner", async () => {
    const sfcGui: Surface = { id: "sfc_g2", kind: "gui", resource_id: "res_g2", title: "GUI" };
    const resGui: Resource = { id: "res_g2", kind: "gui", gui: { target: "host" } };
    renderSurface(sfcGui, resGui, { ...sfcGui, state: "ready" }, { guiCapture: true });
    const banner = await screen.findByTestId("grid-gui-capture-banner");
    expect(banner.textContent).not.toContain("Shift+Alt+G");
    expect(banner.textContent).toContain("Shift+Ctrl+G");
  });
});
