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
  await page.route("**/api/windows/*/select*", (route) => route.fulfill({ json: { ok: true } }));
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
        plans: [
          {
            slug_id: "abc",
            workspaces,
            name: project.name,
            lead: { id: "u-me", name: "Sahil", display_name: "sahil", email: "sahil@shll.ai", is_me: true },
            counts: counts(),
          },
        ],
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
    await route.fulfill({ json: { server: SERVER, session: "dev", window_id: "@2", created: true } });
  });
  await mockStateSocket(page, {
    sessions: SESSIONS,
    sessionsByServer: { [DAEMON]: DAEMON_SESSIONS },
  });
  return stub;
}
