import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import type { PlanDetail, PlanList } from "@/api/client";
import { StandaloneSessionContextProvider } from "@/contexts/session-context";
import { NO_LINEAR_KEY_REASON, usePlan, usePlanDetail, usePlanList } from "./use-plan";

const api = vi.hoisted(() => ({
  listPlans: vi.fn(),
  getPlan: vi.fn(),
  refreshPlan: vi.fn(),
}));

vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  ...api,
}));

const counts = {
  needs_you: 2,
  ai_ready: 0,
  running: 0,
  in_review: 0,
  waiting_capacity: 0,
  blocked: 0,
  backlog: 0,
  done: 0,
};

function list(over: Partial<PlanList> = {}): PlanList {
  return { configured: true, plans: [{ slug_id: "abc", workspaces: ["p2p"], counts }], ...over };
}

function detail(name: string): PlanDetail {
  return {
    project: { slug_id: "abc", name, url: "" },
    workspaces: ["p2p"],
    issues: [],
    clear_queue: [],
    hitl_quiescent: false,
    plan_complete: false,
  };
}

let gen = 0;

function wrapper({ children }: { children: ReactNode }) {
  return (
    <StandaloneSessionContextProvider value={{}} plansGen={gen}>
      {children}
    </StandaloneSessionContextProvider>
  );
}

function setup(server: string | null = "p2p", open = false) {
  return renderHook((props) => usePlan(props.server, props.open), {
    wrapper,
    initialProps: { server, open },
  });
}

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  gen = 0;
});

describe("usePlan", () => {
  it("finds the workspace's plan and reads the detail only while open", async () => {
    api.listPlans.mockResolvedValue(list());
    api.getPlan.mockResolvedValue(detail("Plan"));
    const hook = setup();
    await waitFor(() => expect(hook.result.current.row?.slug_id).toBe("abc"));
    expect(api.getPlan).not.toHaveBeenCalled();

    hook.rerender({ server: "p2p", open: true });
    await waitFor(() => expect(hook.result.current.detail?.project.name).toBe("Plan"));
    expect(api.getPlan).toHaveBeenCalledTimes(1);
  });

  it("shows no plan for an unbound workspace and reads nothing off a workspace", async () => {
    api.listPlans.mockResolvedValue(list());
    const unbound = setup("other");
    await waitFor(() => expect(api.listPlans).toHaveBeenCalledTimes(1));
    expect(unbound.result.current.row).toBeNull();

    setup(null);
    expect(api.listPlans).toHaveBeenCalledTimes(1);
  });

  it("reads the list and the detail once each on a plans event", async () => {
    api.listPlans.mockResolvedValue(list());
    api.getPlan.mockResolvedValue(detail("Plan"));
    const hook = setup("p2p", true);
    await waitFor(() => expect(hook.result.current.detail).not.toBeNull());

    gen = 1;
    hook.rerender({ server: "p2p", open: true });
    await waitFor(() => expect(api.getPlan).toHaveBeenCalledTimes(2));
    expect(api.listPlans).toHaveBeenCalledTimes(2);
  });

  it("ignores a response a newer read replaced", async () => {
    api.listPlans.mockResolvedValue(list());
    let finishFirst: (d: PlanDetail) => void = () => {};
    api.getPlan
      .mockImplementationOnce(() => new Promise<PlanDetail>((resolve) => (finishFirst = resolve)))
      .mockResolvedValueOnce(detail("new"));
    const hook = setup("p2p", true);
    await waitFor(() => expect(api.getPlan).toHaveBeenCalledTimes(1));

    gen = 1;
    hook.rerender({ server: "p2p", open: true });
    await waitFor(() => expect(hook.result.current.detail?.project.name).toBe("new"));
    await act(async () => finishFirst(detail("old")));
    expect(hook.result.current.detail?.project.name).toBe("new");
  });

  it.each([
    ["no key", list({ configured: false }), NO_LINEAR_KEY_REASON],
    ["a failed row", list({ plans: [{ slug_id: "abc", workspaces: ["p2p"], error: "Linear is down" }] }), "Linear is down"],
  ])("says why the count is unknown with %s", async (_name, payload, reason) => {
    api.listPlans.mockResolvedValue(payload);
    const hook = setup();
    await waitFor(() => expect(hook.result.current.unknownReason).toBe(reason));
  });

  it("keeps the plan but distrusts its count when a later read fails", async () => {
    api.listPlans.mockResolvedValueOnce(list()).mockRejectedValueOnce(new Error("offline"));
    const hook = setup();
    await waitFor(() => expect(hook.result.current.row).not.toBeNull());
    gen = 1;
    hook.rerender({ server: "p2p", open: false });
    await waitFor(() => expect(hook.result.current.unknownReason).toBe("offline"));
    expect(hook.result.current.row?.slug_id).toBe("abc");
  });
});

describe("usePlanList", () => {
  it("fetches bound plans and refetches when plansGen increments", async () => {
    api.listPlans.mockResolvedValue(list());
    const hook = renderHook(() => usePlanList(), { wrapper });
    await waitFor(() => expect(hook.result.current.plans).toHaveLength(1));
    expect(hook.result.current.configured).toBe(true);
    expect(api.listPlans).toHaveBeenCalledWith(undefined);

    gen = 1;
    hook.rerender();
    await waitFor(() => expect(api.listPlans).toHaveBeenCalledTimes(2));
  });

  it("passes includeUnbound option through to listPlans", async () => {
    api.listPlans.mockResolvedValue(list());
    const hook = renderHook(() => usePlanList(true, { includeUnbound: true }), { wrapper });
    await waitFor(() => expect(hook.result.current.plans).toHaveLength(1));
    expect(api.listPlans).toHaveBeenCalledWith({ includeUnbound: true });
  });
});

describe("usePlanDetail", () => {
  it("fetches detail, refreshes via POST /refresh, and supports setDetail", async () => {
    api.getPlan.mockResolvedValue(detail("Initial"));
    api.refreshPlan.mockResolvedValue(detail("Refreshed"));
    const hook = renderHook(({ slug }) => usePlanDetail(slug), {
      wrapper,
      initialProps: { slug: "abc" as string | null },
    });
    await waitFor(() => expect(hook.result.current.detail?.project.name).toBe("Initial"));

    await act(async () => {
      await hook.result.current.refresh();
    });
    expect(api.refreshPlan).toHaveBeenCalledWith("abc");
    expect(hook.result.current.detail?.project.name).toBe("Refreshed");

    act(() => {
      hook.result.current.setDetail(detail("Patched"));
    });
    expect(hook.result.current.detail?.project.name).toBe("Patched");
  });
});
