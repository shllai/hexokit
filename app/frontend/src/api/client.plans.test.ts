import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { http, HttpResponse } from "msw";
import { server as mswServer } from "../../tests/msw/server";
import {
  answerPlanIssue,
  ApiError,
  chartPlanIssue,
  getPlan,
  listPlans,
  movePlanIssue,
  rejectPlanIssue,
} from "./client";

beforeAll(() => mswServer.listen({ onUnhandledFrame: "error" }));
afterEach(() => mswServer.resetHandlers());
afterAll(() => mswServer.close());

describe("plan calls", () => {
  it("reads the list and one plan afresh on every call", async () => {
    let lists = 0;
    mswServer.use(
      http.get("/api/plans", () => HttpResponse.json({ configured: ++lists > 0, plans: [] })),
      http.get("/api/plans/:id", ({ params }) =>
        HttpResponse.json({ project: { slug_id: params.id }, clear_queue: [] }),
      ),
    );
    await Promise.all([listPlans(), listPlans()]);
    expect(lists).toBe(2);
    expect((await getPlan("abc123")).project.slug_id).toBe("abc123");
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
    await chartPlanIssue("abc", "SHL-1", { server: "p2p" });
    expect(seen).toEqual([
      ["abc/SHL-1/answer", { result: "r", gist: "g" }],
      ["abc/SHL-2/reject", { reason: "Over budget" }],
      ["abc/SHL-1/state", { state: "Ready" }],
      ["abc/SHL-1/chart", { server: "p2p" }],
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
