import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor, cleanup } from "@testing-library/react";
import type { ReactNode } from "react";
import { ToastProvider } from "@/components/toast";
import { useCloneHopWorkspace, useCreateWorkspace } from "./use-create-workspace";

const mockNavigate = vi.fn();

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => mockNavigate,
}));

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    bindPlan: vi.fn(),
  };
});

vi.mock("@/api/grid-client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/grid-client")>();
  return {
    ...actual,
    fetchGridHost: vi.fn(),
    createGridWorkspace: vi.fn(),
    createGridTab: vi.fn(),
  };
});

import * as client from "@/api/client";
import * as gridClient from "@/api/grid-client";

const bindPlan = vi.mocked(client.bindPlan);
const fetchGridHost = vi.mocked(gridClient.fetchGridHost);
const createGridWorkspace = vi.mocked(gridClient.createGridWorkspace);
const createGridTab = vi.mocked(gridClient.createGridTab);

describe("useCreateWorkspace (Grid)", () => {
  function Wrapper({ children }: { children: ReactNode }) {
    return <ToastProvider>{children}</ToastProvider>;
  }

  beforeEach(() => {
    vi.clearAllMocks();
    fetchGridHost.mockResolvedValue({
      store_state: "ok",
      host: {
        schema_version: 1,
        rev: 3,
        updated_at: "2026-12-29T00:00:00Z",
        workspace_order: [],
        workspaces: {},
      },
      workspaces: [],
    });
  });

  afterEach(() => {
    cleanup();
  });

  it("shell mode: creates Grid workspace + terminal tab and navigates to /workspace/$workspace/$tab", async () => {
    createGridWorkspace.mockResolvedValue({
      host: { schema_version: 1, rev: 4, updated_at: "", workspace_order: ["ws_1"], workspaces: {} },
      workspace: {
        schema_version: 1,
        rev: 1,
        updated_at: "",
        id: "ws_1",
        slug: "api",
        name: "api",
        mux_id: "ws_1",
        default_cwd: "~/code/api",
        tab_order: [],
        tabs: {},
        surfaces: {},
        resources: {},
      },
      idempotent_replay: false,
    });
    createGridTab.mockResolvedValue({
      workspace: {
        schema_version: 1,
        rev: 2,
        updated_at: "",
        id: "ws_1",
        slug: "api",
        name: "api",
        mux_id: "ws_1",
        tab_order: ["tab_1"],
        tabs: {},
        surfaces: {},
        resources: {},
      },
      tab: { id: "tab_1", title: "Terminal", layout: null },
      idempotent_replay: false,
    });

    const { result } = renderHook(() => useCreateWorkspace(), { wrapper: Wrapper });

    act(() => {
      result.current("api", "~/code/api");
    });

    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({
        to: "/workspace/$workspace/$tab",
        params: { workspace: "api", tab: "tab_1" },
      }),
    );
    expect(createGridWorkspace).toHaveBeenCalledWith({
      expected_rev: 3,
      slug: "api",
      name: "api",
      default_cwd: "~/code/api",
    });
    expect(createGridTab).toHaveBeenCalledWith("ws_1", {
      expected_rev: 1,
      title: "Terminal",
      surface: {
        kind: "terminal",
        title: "Terminal",
        terminal: { cwd: "~/code/api" },
      },
    });
  });

  it("stays on current route and does not navigate on creation error", async () => {
    createGridWorkspace.mockRejectedValue(new Error("duplicate workspace slug"));
    const { result } = renderHook(() => useCreateWorkspace(), { wrapper: Wrapper });

    act(() => {
      result.current("api", "~/code/api");
    });

    await waitFor(() => expect(createGridWorkspace).toHaveBeenCalled());
    await Promise.resolve();
    expect(mockNavigate).not.toHaveBeenCalled();
  });

  it("binds plan when bindPlanSlug is provided", async () => {
    createGridWorkspace.mockResolvedValue({
      host: { schema_version: 1, rev: 4, updated_at: "", workspace_order: ["ws_2"], workspaces: {} },
      workspace: {
        schema_version: 1,
        rev: 1,
        updated_at: "",
        id: "ws_2",
        slug: "sync",
        name: "sync",
        mux_id: "ws_2",
        tab_order: [],
        tabs: {},
        surfaces: {},
        resources: {},
      },
      idempotent_replay: false,
    });
    createGridTab.mockResolvedValue({
      workspace: {
        schema_version: 1,
        rev: 2,
        updated_at: "",
        id: "ws_2",
        slug: "sync",
        name: "sync",
        mux_id: "ws_2",
        tab_order: ["tab_2"],
        tabs: {},
        surfaces: {},
        resources: {},
      },
      tab: { id: "tab_2", title: "Terminal", layout: null },
      idempotent_replay: false,
    });
    bindPlan.mockResolvedValue({
      workspace: "sync",
      slug_id: "9a4f12e01234",
      name: "Multi-Host Sync",
      previous: "",
    });

    const { result } = renderHook(() => useCreateWorkspace(), { wrapper: Wrapper });

    act(() => {
      result.current("sync", "~/code/sync", "shell", { bindPlanSlug: "9a4f12e01234" });
    });

    await waitFor(() => expect(bindPlan).toHaveBeenCalledWith("9a4f12e01234", "sync"));
    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({
        to: "/workspace/$workspace/$tab",
        params: { workspace: "sync", tab: "tab_2" },
      }),
    );
  });
});

describe("useCloneHopWorkspace (Grid)", () => {
  function Wrapper({ children }: { children: ReactNode }) {
    return <ToastProvider>{children}</ToastProvider>;
  }

  beforeEach(() => {
    vi.clearAllMocks();
    fetchGridHost.mockResolvedValue({
      store_state: "ok",
      host: {
        schema_version: 1,
        rev: 1,
        updated_at: "2026-12-29T00:00:00Z",
        workspace_order: [],
        workspaces: {},
      },
      workspaces: [],
    });
  });

  afterEach(() => {
    cleanup();
  });

  it("creates Grid workspace + hop clone terminal tab and navigates to /workspace/$workspace/$tab", async () => {
    createGridWorkspace.mockResolvedValue({
      host: { schema_version: 1, rev: 2, updated_at: "", workspace_order: ["ws_3"], workspaces: {} },
      workspace: {
        schema_version: 1,
        rev: 1,
        updated_at: "",
        id: "ws_3",
        slug: "rocket",
        name: "rocket",
        mux_id: "ws_3",
        tab_order: [],
        tabs: {},
        surfaces: {},
        resources: {},
      },
      idempotent_replay: false,
    });
    createGridTab.mockResolvedValue({
      workspace: {
        schema_version: 1,
        rev: 2,
        updated_at: "",
        id: "ws_3",
        slug: "rocket",
        name: "rocket",
        mux_id: "ws_3",
        tab_order: ["tab_clone"],
        tabs: {},
        surfaces: {},
        resources: {},
      },
      tab: { id: "tab_clone", title: "rocket", layout: null },
      idempotent_replay: false,
    });

    const { result } = renderHook(() => useCloneHopWorkspace(), { wrapper: Wrapper });

    act(() => {
      result.current({ server: "rocket", name: "rocket", bootMode: "agent" });
    });

    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({
        to: "/workspace/$workspace/$tab",
        params: { workspace: "rocket", tab: "tab_clone" },
      }),
    );
    expect(createGridTab).toHaveBeenCalledWith("ws_3", {
      expected_rev: 1,
      title: "rocket",
      surface: {
        kind: "terminal",
        title: "rocket",
        terminal: {
          argv: ["sh", "-lc", "hop clone 'rocket'; exec \"${SHELL:-sh}\""],
        },
      },
    });
  });
});
