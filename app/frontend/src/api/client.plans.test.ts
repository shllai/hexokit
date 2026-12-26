import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { http, HttpResponse } from "msw";
import { server as mswServer } from "../../tests/msw/server";
import {
  answerPlanIssue,
  ApiError,
  bindPlan,
  chartPlanIssue,
  getPlan,
  listPlans,
  movePlanIssue,
  refreshPlan,
  rejectPlanIssue,
  updatePlanPolicy,
} from "./client";

beforeAll(() => mswServer.listen({ onUnhandledFrame: "error" }));
afterEach(() => mswServer.resetHandlers());
afterAll(() => mswServer.close());

describe("plan calls", () => {
  it("reads the list (with optional includeUnbound) and one plan afresh on every call", async () => {
    const requestedUrls: string[] = [];
    mswServer.use(
      http.get("/api/plans", ({ request }) => {
        const url = new URL(request.url);
        requestedUrls.push(`${url.pathname}${url.search}`);
        return HttpResponse.json({ configured: true, plans: [] });
      }),
      http.get("/api/plans/:id", ({ params }) =>
        HttpResponse.json({ project: { slug_id: params.id }, clear_queue: [] }),
      ),
    );
    await Promise.all([listPlans(), listPlans({ includeUnbound: true })]);
    expect(requestedUrls).toEqual(["/api/plans", "/api/plans?include_unbound=1"]);
    expect((await getPlan("abc123")).project.slug_id).toBe("abc123");
  });

  it("posts bindPlan to POST /api/plans/:id/bind", async () => {
    let posted: unknown = null;
    mswServer.use(
      http.post("/api/plans/:id/bind", async ({ request, params }) => {
        posted = { id: params.id, body: await request.json() };
        return HttpResponse.json({
          workspace: "hexokit",
          slug_id: params.id,
          name: "Host-Level Unified Operator",
          previous: "",
        });
      }),
    );
    const res = await bindPlan("7ecdbd410aff", "hexokit");
    expect(res.workspace).toBe("hexokit");
    expect(res.slug_id).toBe("7ecdbd410aff");
    expect(posted).toEqual({ id: "7ecdbd410aff", body: { server: "hexokit" } });
  });

  it("posts each write to its route", async () => {
    const seen: [string, unknown][] = [];
    mswServer.use(
      http.post("/api/plans/:id/issues/:key/:verb", async ({ request, params }) => {
        seen.push([`${params.id}/${params.key}/${params.verb}`, await request.json()]);
        return HttpResponse.json({ woke: [], unreadable: [] });
      }),
    );
    await answerPlanIssue("abc", "SHL-1", { result: "r", gist: "g" });
    await rejectPlanIssue("abc", "SHL-2", "Over budget");
    await movePlanIssue("abc", "SHL-1", "Ready");
    await movePlanIssue("abc", "SHL-1", "Backlog");
    await movePlanIssue("abc", "SHL-1", "Needs Input");
    await chartPlanIssue("abc", "SHL-1", { server: "p2p" });
    expect(seen).toEqual([
      ["abc/SHL-1/answer", { result: "r", gist: "g" }],
      ["abc/SHL-2/reject", { reason: "Over budget" }],
      ["abc/SHL-1/state", { state: "Ready" }],
      ["abc/SHL-1/state", { state: "Backlog" }],
      ["abc/SHL-1/state", { state: "Needs Input" }],
      ["abc/SHL-1/chart", { server: "p2p" }],
    ]);
  });

  it("refreshes a plan and updates policy", async () => {
    const seen: [string, unknown][] = [];
    mswServer.use(
      http.post("/api/plans/:id/refresh", ({ params }) => {
        seen.push([`${params.id}/refresh`, null]);
        return HttpResponse.json({
          project: { slug_id: params.id, name: "Plan", url: "" },
          workspaces: [],
          issues: [],
          clear_queue: [],
          hitl_quiescent: false,
          plan_complete: false,
        });
      }),
      http.post("/api/plans/:id/policy", async ({ request, params }) => {
        const body = await request.json();
        seen.push([`${params.id}/policy`, body]);
        return HttpResponse.json({
          project_slug: params.id,
          policy: { authority: "build", merge_mode: "stacked-prs", review_cap: 3 },
          woke: [{ workspace: "p2p", loop: true }],
          unreadable: [],
        });
      }),
    );

    const refreshed = await refreshPlan("abc");
    expect(refreshed.project.slug_id).toBe("abc");

    const updated = await updatePlanPolicy("abc", { merge_mode: "stacked-prs" });
    expect(updated.policy.merge_mode).toBe("stacked-prs");
    expect(seen).toEqual([
      ["abc/refresh", null],
      ["abc/policy", { merge_mode: "stacked-prs" }],
    ]);
  });

  it("surfaces the server's message", async () => {
    mswServer.use(
      http.post("/api/plans/:id/issues/:key/answer", () =>
        HttpResponse.json({ error: "SHL-1 is already Done" }, { status: 409 }),
      ),
    );
    await expect(answerPlanIssue("abc", "SHL-1", { result: "r", gist: "g" })).rejects.toThrow(
      new ApiError("SHL-1 is already Done", 409),
    );
  });
});
