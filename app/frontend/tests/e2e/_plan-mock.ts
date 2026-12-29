/**
 * The stub behind the Clear Queue spec and demo: a stateful plan of three
 * decision blockers on workspace `default`, with a `home-win` tab and the
 * `chart-win` tab Chart in Tab returns. An accepted answer removes its card and
 * pushes a `plans` event, as the backend does.
 */
import type { Page } from "@playwright/test";
import { emitPlans, mockStateSocket } from "./_state-socket-mock";

export const SERVER = "default";
export const DAEMON = "rk-daemon";

function tmuxWindow(n: number, name: string) {
  return {
    windowId: `@${n}`,
    index: n - 1,
    name,
    worktreePath: "/tmp/plan",
    activity: "idle",
    isActiveWindow: n === 1,
    activityTimestamp: 0,
  };
}

const SESSIONS = JSON.stringify([
  { name: "dev", windows: [tmuxWindow(1, "home-win"), tmuxWindow(2, "chart-win")] },
]);

const DAEMON_SESSIONS = JSON.stringify([
  {
    name: "_rk-operator",
    hidden: true,
    windows: [
      {
        windowId: "@99",
        index: 0,
        name: "operator",
        worktreePath: "/tmp/plan",
        activity: "idle",
        isActiveWindow: true,
        activityTimestamp: 0,
        role: "operator",
        agentState: "waiting",
      },
    ],
  },
]);

type UpstreamStub = { key: string; title: string; url: string; result: string };

function card(
  key: string,
  question: string,
  options: string[],
  upstream: UpstreamStub[] = [],
  explanation = {
    why: "unblocked decision awaiting human choice",
    next_to_run: "human answers via Clear Queue or xk plan answer",
  },
) {
  return {
    key,
    title: question,
    url: `https://linear.app/fake/issue/${key}`,
    kind: "decision",
    type: "decision",
    unlock_count: 2,
    reason: "",
    explanation,
    question,
    options: options.map((label, i) => ({ label, detail: "", recommended: i === 0, source: key })),
    upstream,
    actions: ["answer", "chart"],
  };
}

export type PlanStub = {
  answers: { key: string; result: string }[];
  rejects: { key: string; reason: string }[];
  moves: { key: string; state: string }[];
  chartBodies: unknown[];
};

/** A stuck agent, which offers retry and cancel instead of an answer. */
const STUCK = {
  ...card("X-4", "The build agent stopped", [], [], {
    why: "needs human input",
    next_to_run: "human resolves blocker and moves to Ready (retry) or Canceled",
  }),
  kind: "build",
  type: "stuck_agent",
  reason: "autopilot escalated: pane died",
  actions: ["retry", "cancel", "chart"],
};

/** A human gate card, which offers Approve (`answer`) and Reject (`reject`). */
const GATE = {
  ...card(
    "G-1",
    "Approve production rollout?",
    [],
    [
      {
        key: "G-0",
        title: "Design study",
        url: "https://linear.app/fake/issue/G-0",
        result: "Approved study: `docs/wiki/host-operator-studies.html`",
      },
    ],
    {
      why: "unblocked gate awaiting human authorization",
      next_to_run: "human approves (xk plan answer) or rejects (xk plan reject)",
    },
  ),
  kind: "gate",
  type: "gate",
  actions: ["answer", "reject", "chart"],
};

/** `failFirst` rejects the first answer with that message; `stuckFirst` puts a
 *  stuck agent ahead of the decisions; `gateFirst` puts a gate ahead. */
export async function mockPlan(
  page: Page,
  {
    failFirst,
    stuckFirst,
    gateFirst,
    unbound,
  }: { failFirst?: string; stuckFirst?: boolean; gateFirst?: boolean; unbound?: boolean } = {},
): Promise<PlanStub> {
  let cards = [
    card("X-1", "Where should the queue live?", ["Top bar", "Sidebar"], [
      {
        key: "X-0",
        title: "Research the placement",
        url: "https://linear.app/fake/issue/X-0",
        result: "**Finding:** the top bar is visible on every route.",
      },
    ]),
    card("X-2", "Which key skips a card?", ["S", "Tab"]),
    card("X-3", "Who signs off the launch?", []),
  ];
  if (gateFirst) cards.unshift(GATE);
  if (stuckFirst) cards.unshift(STUCK);
  let failure = failFirst;
  let gen = 0;
  const stub: PlanStub = { answers: [], rejects: [], moves: [], chartBodies: [] };
  const counts = () => ({
    needs_you: cards.length,
    ai_ready: 0,
    running: 1,
    in_review: 0,
    waiting_capacity: 0,
    blocked: 2,
    backlog: 0,
    done: 0,
  });
  const project = {
    slug_id: "abc",
    name: "Fake plan",
    url: "https://linear.app/fake",
    policy: {
      authority: "build",
      merge_mode: "merge-auto",
      review_cap: 2,
      default_repo: "hexokit",
    },
  };
  const workspaces = unbound ? [] : [SERVER];
  const issues = stuckFirst
    ? [
        {
          identifier: "X-4",
          title: "The build agent stopped",
          url: "https://linear.app/fake/issue/X-4",
          kind: "build",
          canonical_state: "Needs Input",
          tabs: [
            {
              server: SERVER,
              session: "dev",
              window_id: "@2",
              name: "chart-win",
              agent_state: "waiting",
              idle_duration: "9m",
              pane_tail: "FAIL internal/operator/state_test.go:118\nBody Timeout Error",
            },
          ],
          pr: null,
        },
      ]
    : [];

  await page.routeWebSocket(/\/ws\/terminals/, () => {});
  await page.routeWebSocket(/\/ws\/grid\/terminals/, () => {});
  await page.route("**/api/windows/*/select*", (route) => route.fulfill({ json: { ok: true } }));
  await page.route("**/api/grid/host", (route) =>
    route.fulfill({
      json: {
        store_state: "ok",
        host: {
          schema_version: 1,
          rev: 1,
          updated_at: "2026-12-29T00:00:00Z",
          workspace_order: [`ws_${SERVER}`],
          workspaces: {},
        },
        workspaces: [
          {
            id: `ws_${SERVER}`,
            slug: SERVER,
            name: SERVER,
            mux_id: `ws_${SERVER}`,
            store_state: "ok",
            tab_count: 2,
            mux_running: false,
          },
        ],
      },
    }),
  );
  await page.route("**/api/grid/workspaces/*/closed", (route) =>
    route.fulfill({ json: { entries: [] } }),
  );
  await page.route("**/api/grid/workspaces/*", (route) =>
    route.fulfill({
      json: {
        store_state: "ok",
        workspace: {
          schema_version: 1,
          rev: 1,
          updated_at: "2026-12-29T00:00:00Z",
          id: `ws_${SERVER}`,
          slug: SERVER,
          name: SERVER,
          mux_id: `ws_${SERVER}`,
          tab_order: ["tab_home", "tab_chart"],
          tabs: {
            tab_home: {
              id: "tab_home",
              title: "home-win",
              origin_group: "dev",
              focused_stack_id: "stk_1",
              layout: {
                type: "stack",
                id: "stk_1",
                active_surface_id: "sfc_1",
                surface_ids: ["sfc_1"],
              },
            },
            tab_chart: {
              id: "tab_chart",
              title: "chart-win",
              origin_group: "dev",
              legacy_window_id: "@2",
              focused_stack_id: "stk_2",
              layout: {
                type: "stack",
                id: "stk_2",
                active_surface_id: "sfc_2",
                surface_ids: ["sfc_2"],
              },
            },
          },
          surfaces: {
            sfc_1: { id: "sfc_1", kind: "webview", resource_id: "res_1", title: "home-win" },
            sfc_2: { id: "sfc_2", kind: "webview", resource_id: "res_2", title: "chart-win" },
          },
          resources: {
            res_1: { id: "res_1", kind: "webview", webview: { url: "about:blank" } },
            res_2: { id: "res_2", kind: "webview", webview: { url: "about:blank" } },
          },
        },
        surfaces: {
          sfc_1: { id: "sfc_1", kind: "webview", resource_id: "res_1", state: "ready" },
          sfc_2: { id: "sfc_2", kind: "webview", resource_id: "res_2", state: "ready" },
        },
        daemons: { [`ws_${SERVER}`]: { mux_id: `ws_${SERVER}`, reachable: false } },
      },
    }),
  );
  await page.route("**/api/grid/resolve*", (route) =>
    route.fulfill({
      json: {
        workspace_id: `ws_${SERVER}`,
        workspace_slug: SERVER,
        tab_id: "tab_chart",
        surface_id: "sfc_2",
        canonical_path: `/workspace/${SERVER}/tab_chart#sfc_2`,
      },
    }),
  );
  await page.route("**/api/servers", (route) =>
    route.fulfill({
      json: [
        { name: SERVER, sessionCount: 1 },
        { name: DAEMON, sessionCount: 1 },
      ],
    }),
  );
  await page.route(/\/api\/plans(\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        configured: true,
        plans: [{ slug_id: "abc", workspaces, name: project.name, counts: counts() }],
      },
    }),
  );
  await page.route("**/api/plans/abc", (route) =>
    route.fulfill({
      json: {
        project,
        workspaces,
        issues,
        clear_queue: cards,
        hitl_quiescent: false,
        plan_complete: false,
      },
    }),
  );
  await page.route("**/api/plans/abc/artifacts/**", (route) =>
    route.fulfill({
      status: 200,
      contentType: "text/html; charset=utf-8",
      body: "<!doctype html><html><body><h1>Mock Artifact Preview</h1></body></html>",
    }),
  );
  await page.route("**/api/plans/abc/issues/*/answer", async (route) => {
    const key = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    if (failure) {
      const error = failure;
      failure = undefined;
      await route.fulfill({ status: 502, json: { error } });
      return;
    }
    stub.answers.push({ key, result: route.request().postDataJSON().result });
    cards = cards.filter((c) => c.key !== key);
    await route.fulfill({ json: { woke: [{ workspace: SERVER, loop: true }], unreadable: [] } });
    emitPlans(++gen, ["abc"]);
  });
  await page.route("**/api/plans/abc/issues/*/reject", async (route) => {
    const key = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    stub.rejects.push({ key, reason: route.request().postDataJSON().reason });
    cards = cards.filter((c) => c.key !== key);
    await route.fulfill({ json: { woke: [{ workspace: SERVER, loop: true }], unreadable: [] } });
    emitPlans(++gen, ["abc"]);
  });
  await page.route("**/api/plans/abc/issues/*/state", async (route) => {
    const key = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    stub.moves.push({ key, state: route.request().postDataJSON().state });
    cards = cards.filter((c) => c.key !== key);
    await route.fulfill({ json: { woke: [{ workspace: SERVER, loop: true }], unreadable: [] } });
    emitPlans(++gen, ["abc"]);
  });
  await page.route("**/api/plans/abc/issues/*/chart", async (route) => {
    stub.chartBodies.push(route.request().postDataJSON());
    await route.fulfill({
      json: {
        server: SERVER,
        workspace: SERVER,
        session: "dev",
        window_id: "tab_chart",
        tab_id: "tab_chart",
        surface_id: "sfc_2",
        created: true,
      },
    });
  });
  await mockStateSocket(page, {
    sessions: SESSIONS,
    sessionsByServer: { [DAEMON]: DAEMON_SESSIONS },
  });
  return stub;
}
