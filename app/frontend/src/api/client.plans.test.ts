import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { http, HttpResponse } from "msw";
import { server as mswServer } from "../../tests/msw/server";
import {
  answerPlanIssue,
  ApiError,
  bindPlan,
  chartPlanIssue,
  completeLinearOAuth,
  fetchDiscoverPlans,
  getLinearAuthStatus,
  getPlan,
  linkPlan,
  listPlans,
  movePlanIssue,
  refreshPlan,
  rejectPlanIssue,
  removeLinearAccount,
  saveLinearAPIKey,
  startLinearOAuth,
  unlinkPlan,
  updatePlanExecutionHost,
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

  it("posts updatePlanExecutionHost to POST /api/plans/:id/execution-host and surfaces errors", async () => {
    let posted: unknown = null;
    mswServer.use(
      http.post("/api/plans/:id/execution-host", async ({ request, params }) => {
        posted = { id: params.id, body: await request.json() };
        return HttpResponse.json({
          project_slug: params.id,
          owner_host: "aws-01",
          previous_owner: "mac-mini",
          workspace: "ws-remote",
          policy: {
            authority: "build",
            merge_mode: "merge-auto",
            review_cap: 3,
            owner_host: "aws-01",
          },
          execution_host: {
            current: "aws-01",
            owner_host: "aws-01",
            local_host: "mac-mini",
            is_local: false,
            active_workers: [],
            hosts: [
              { name: "mac-mini", is_local: true, configured: true },
              { name: "aws-01", url: "https://aws-01.tail1234.ts.net", is_local: false, configured: true },
            ],
          },
        });
      }),
    );

    const res = await updatePlanExecutionHost("573761b6c268", { host: "aws-01" });
    expect(res.owner_host).toBe("aws-01");
    expect(res.workspace).toBe("ws-remote");
    expect(res.execution_host.current).toBe("aws-01");
    expect(posted).toEqual({ id: "573761b6c268", body: { host: "aws-01" } });

    mswServer.use(
      http.post("/api/plans/:id/execution-host", () =>
        HttpResponse.json(
          { error: 'destination host "aws-01" is unavailable: connection refused' },
          { status: 502 },
        ),
      ),
    );
    await expect(updatePlanExecutionHost("573761b6c268", { host: "aws-01" })).rejects.toThrow(
      new ApiError('destination host "aws-01" is unavailable: connection refused', 502),
    );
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

  it("calls all /api/linear/auth/* endpoints with GET/POST and typed JSON bodies", async () => {
    const seen: [string, unknown][] = [];
    mswServer.use(
      http.get("/api/linear/auth/status", () => {
        seen.push(["GET /api/linear/auth/status", null]);
        return HttpResponse.json({
          configured: true,
          oauth_client_id_configured: true,
          using_default_oauth_app: true,
          oauth_redirect_uri: "https://shll.ai/oauth/linear/callback/",
          accounts: [
            { org_slug: "shllai", org_name: "shll.ai", auth_kind: "oauth", source: "accounts", removable: true },
          ],
        });
      }),
      http.post("/api/linear/auth/key", async ({ request }) => {
        seen.push(["POST /api/linear/auth/key", await request.json()]);
        return HttpResponse.json({
          org_slug: "acme",
          org_name: "Acme Corp",
          auth_kind: "api_key",
          source: "accounts",
          removable: true,
        });
      }),
      http.post("/api/linear/auth/oauth/start", async ({ request }) => {
        seen.push(["POST /api/linear/auth/oauth/start", await request.json()]);
        return HttpResponse.json({
          authorize_url: "https://linear.app/oauth/authorize?state=s1",
          state: "s1",
          redirect_uri: "http://127.0.0.1:6123/api/linear/auth/oauth/callback",
          expires_at: "2026-12-30T10:00:00Z",
        });
      }),
      http.post("/api/linear/auth/oauth/complete", async ({ request }) => {
        seen.push(["POST /api/linear/auth/oauth/complete", await request.json()]);
        return HttpResponse.json({
          org_slug: "shllai",
          org_name: "shll.ai",
          auth_kind: "oauth",
          source: "accounts",
          removable: true,
        });
      }),
      http.post("/api/linear/auth/remove", async ({ request }) => {
        seen.push(["POST /api/linear/auth/remove", await request.json()]);
        return HttpResponse.json({
          configured: false,
          oauth_client_id_configured: true,
          accounts: [],
        });
      }),
    );

    const status = await getLinearAuthStatus();
    expect(status.accounts).toHaveLength(1);
    expect(status.using_default_oauth_app).toBe(true);
    expect(status.oauth_redirect_uri).toBe("https://shll.ai/oauth/linear/callback/");
    const keyMeta = await saveLinearAPIKey("lin_api_test_123456");
    expect(keyMeta.org_slug).toBe("acme");
    const oauthStart = await startLinearOAuth({ client_id: "cid_1", popup: true });
    expect(oauthStart.state).toBe("s1");
    const oauthDone = await completeLinearOAuth({ callback_url: "http://localhost/cb?code=c1&state=s1" });
    expect(oauthDone.org_slug).toBe("shllai");
    const afterRemove = await removeLinearAccount("acme");
    expect(afterRemove.accounts).toEqual([]);

    expect(seen).toEqual([
      ["GET /api/linear/auth/status", null],
      ["POST /api/linear/auth/key", { api_key: "lin_api_test_123456" }],
      ["POST /api/linear/auth/oauth/start", { client_id: "cid_1", popup: true }],
      ["POST /api/linear/auth/oauth/complete", { callback_url: "http://localhost/cb?code=c1&state=s1" }],
      ["POST /api/linear/auth/remove", { org_slug: "acme" }],
    ]);
  });

  it("fetches /api/plans/discover and posts linkPlan / unlinkPlan", async () => {
    const requestedUrls: string[] = [];
    const posted: [string, unknown][] = [];
    mswServer.use(
      http.get("/api/plans/discover", ({ request }) => {
        const url = new URL(request.url);
        requestedUrls.push(`${url.pathname}${url.search}`);
        return HttpResponse.json({
          configured: true,
          projects: [
            {
              slug_id: "111122223333",
              name: "Alpha Plan",
              state: "started",
              url: "https://linear.app/shllai/project/alpha-111122223333",
              org_slug: "shllai",
              org_name: "shll.ai",
              updated_at: "2026-12-30T10:00:00Z",
              linked: false,
            },
          ],
        });
      }),
      http.post("/api/plans/:id/:verb", async ({ request, params }) => {
        const body = await request.json();
        posted.push([`${params.id}/${params.verb}`, body]);
        return HttpResponse.json({
          slug_id: params.id,
          name: "Alpha Plan",
          org_slug: "shllai",
          label: "plan",
          linked: params.verb === "link",
          changed: true,
        });
      }),
    );

    const d1 = await fetchDiscoverPlans();
    const d2 = await fetchDiscoverPlans({ account: "shllai", q: "alpha" });
    expect(d1.configured).toBe(true);
    expect(d2.projects).toHaveLength(1);
    expect(requestedUrls).toEqual([
      "/api/plans/discover",
      "/api/plans/discover?account=shllai&q=alpha",
    ]);

    const linked = await linkPlan("111122223333", { account: "shllai" });
    const unlinked = await unlinkPlan("111122223333");
    expect(linked.linked).toBe(true);
    expect(unlinked.linked).toBe(false);
    expect(posted).toEqual([
      ["111122223333/link", { account: "shllai" }],
      ["111122223333/unlink", {}],
    ]);
  });

  it("decodes local_host, known_hosts, lead, and owner_host on listPlans and fetchDiscoverPlans", async () => {
    mswServer.use(
      http.get("/api/plans", () =>
        HttpResponse.json({
          configured: true,
          local_host: "aws-01",
          known_hosts: ["aws-01", "aws-02"],
          plans: [
            {
              slug_id: "573761b6c268",
              name: "My Plan",
              workspaces: ["work"],
              owner_host: "aws-01",
              lead: { id: "u1", name: "Sahil", display_name: "sahil", email: "sahil@shll.ai", is_me: true },
            },
          ],
        }),
      ),
      http.get("/api/plans/discover", () =>
        HttpResponse.json({
          configured: true,
          projects: [
            {
              slug_id: "51817d4c0aaf",
              name: "Grid · Discussion backlog",
              state: "started",
              url: "https://linear.app/shllai/project/grid-51817d4c0aaf",
              lead: { id: "u2", name: "Priya", display_name: "priya" },
              updated_at: "2026-12-30T10:00:00Z",
              linked: false,
            },
          ],
        }),
      ),
    );

    const list = await listPlans({ includeUnbound: true });
    expect(list.local_host).toBe("aws-01");
    expect(list.known_hosts).toEqual(["aws-01", "aws-02"]);
    expect(list.plans[0]?.lead?.is_me).toBe(true);
    expect(list.plans[0]?.owner_host).toBe("aws-01");

    const discover = await fetchDiscoverPlans({ q: "grid discussion" });
    expect(discover.projects[0]?.lead?.name).toBe("Priya");
  });
});
