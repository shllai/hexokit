/**
 * Stateful Plan Machine stub for `/plan/$id` DAG E2E and demo specs.
 * Exposes all 10 Plan Machine buckets, a parent CONTAINER (`SHL-9` wrapping
 * `SHL-15` and `SHL-16`), a `WAITING_CAPACITY` leaf (`SHL-22`), a same-repo
 * build dependency (`SHL-8 -> SHL-7`) reactive to `merge_mode`, and live
 * `/ws/state` `event: plans` invalidations.
 */
import type { Page } from "@playwright/test";
import { emitPlans, mockStateSocket } from "./_state-socket-mock";

export const PLAN_ID = "573761b6c268";
export const PLAN_SERVER = "default";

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

export type PlanDagStub = {
  policyPatches: Array<{ merge_mode?: string; authority?: string }>;
  answers: Array<{ key: string; result: string }>;
  moves: Array<{ key: string; state: string }>;
  refreshes: number;
};

export async function mockPlanDag(
  page: Page,
  opts: { failPolicy?: string } = {},
): Promise<PlanDagStub> {
  let gen = 7;
  let policyFailure = opts.failPolicy;
  const stub: PlanDagStub = {
    policyPatches: [],
    answers: [],
    moves: [],
    refreshes: 0,
  };

  let policy = {
    authority: "build",
    merge_mode: "merge-auto",
    review_cap: 1,
    default_repo: "hexokit",
  };

  const issues = [
    {
      identifier: "SHL-6",
      title: "internal/linear Go client & host cache",
      url: "https://linear.app/shllai/issue/SHL-6",
      description: "Core Linear GraphQL client and shared host cache.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "Done",
      bucket: "DONE",
      unlock_count: 0,
      reason: "",
      blocks: ["SHL-8", "SHL-22"],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: {
        comment_id: "c-shl6",
        body: "## Result\nMerged PR #1421.",
        hash: "4a19d0e1",
        updated_at: "2026-12-24T19:15:00Z",
      },
      tabs: [],
      pr: {
        number: 1421,
        url: "https://github.com/shllai/hexokit/pull/1421",
        state: "merged",
        is_draft: false,
        checks: "passing",
        review: "approved",
      },
    },
    {
      identifier: "SHL-8",
      title: "Backend Plan API & /ws/state plans watcher",
      url: "https://linear.app/shllai/issue/SHL-8",
      description: "Serve GET /api/plans/{id} and event: plans watcher.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "In Review",
      bucket: "IN_REVIEW",
      unlock_count: 1,
      reason: "",
      blocks: ["SHL-7"],
      blocked_by: ["SHL-6"],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [
        {
          server: PLAN_SERVER,
          session: "dev",
          window_id: "@1",
          name: "home-win",
          agent_state: "idle",
        },
      ],
      pr: {
        number: 1518,
        url: "https://github.com/shllai/hexokit/pull/1518",
        state: "open",
        is_draft: false,
        checks: "passing",
        review: "none",
      },
    },
    {
      identifier: "SHL-7",
      title: "Charting skill & fog graduation workflow",
      url: "https://linear.app/shllai/issue/SHL-7",
      description: "Same-repo build blocked by SHL-8 under merge-auto.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "Ready",
      bucket: "BLOCKED",
      unlock_count: 0,
      reason: "blocked by SHL-8",
      blocks: [],
      blocked_by: ["SHL-8"],
      unmet_blockers: ["SHL-8"],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-12",
      title: "Batch HITL Clearing (Clear Queue Drawer)",
      url: "https://linear.app/shllai/issue/SHL-12",
      description: "Workspace Clear Queue side-drawer.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "In Progress",
      bucket: "AI_RUNNING",
      unlock_count: 0,
      reason: "",
      blocks: [],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [
        {
          server: PLAN_SERVER,
          session: "dev",
          window_id: "@2",
          name: "chart-win",
          agent_state: "active",
        },
      ],
      pr: {
        number: 1529,
        url: "https://github.com/shllai/hexokit/pull/1529",
        state: "open",
        is_draft: true,
        checks: "pending",
        review: "none",
      },
    },
    {
      identifier: "SHL-14",
      title: "Approve refreshed /plan/$id DAG UI mock",
      url: "https://linear.app/shllai/issue/SHL-14",
      description: "## Question\nLock the /plan/$id DAG design mock for SHL-9?",
      kind: "decision",
      actor: "human",
      repo: "",
      canonical_state: "Ready",
      bucket: "HITL_ACTIONABLE",
      unlock_count: 2,
      reason: "unblocked decision (ready for human)",
      blocks: ["SHL-15"],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-13",
      title: "Policy API & drift guardrails",
      url: "https://linear.app/shllai/issue/SHL-13",
      description: "## Question\nWorker escalated after test failure; retry or inspect.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "Needs Input",
      bucket: "HITL_ACTIONABLE",
      unlock_count: 1,
      reason: "needs human input (escalated worker)",
      blocks: [],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-22",
      title: "Add plan tick latency & capacity hold counters",
      url: "https://linear.app/shllai/issue/SHL-22",
      description: "Held while openReviewPRs >= review_cap.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "Ready",
      bucket: "WAITING_CAPACITY",
      unlock_count: 0,
      reason: "review_cap 1 reached",
      blocks: [],
      blocked_by: ["SHL-6"],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-21",
      title: "Benchmark topological DAG layout perf",
      url: "https://linear.app/shllai/issue/SHL-21",
      description: "Unblocked research leaf.",
      kind: "research",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "Ready",
      bucket: "AI_READY",
      unlock_count: 0,
      reason: "unblocked research",
      blocks: [],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-9",
      title: "Phase 4: /plan/$id Frontend DAG View & Policy Controls",
      url: "https://linear.app/shllai/issue/SHL-9",
      description: "Parent container tracking multi-PR /plan/$id delivery.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      has_sub_issues: true,
      canonical_state: "In Progress",
      bucket: "CONTAINER",
      unlock_count: 0,
      reason: "parent container (1/2 sub-issues Done — never dispatched)",
      blocks: [],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-15",
      title: "/plan/$id DAG canvas, Inspector & merge_mode selector",
      url: "https://linear.app/shllai/issue/SHL-15",
      description: "Sub-issue 1 of SHL-9.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      parent_key: "SHL-9",
      canonical_state: "Done",
      bucket: "DONE",
      unlock_count: 0,
      reason: "",
      blocks: ["SHL-16"],
      blocked_by: ["SHL-14"],
      unmet_blockers: [],
      canceled_blockers: [],
      result: {
        comment_id: "c-shl15",
        body: "## Result\nImplemented desktop DAG canvas and Inspector.",
        hash: "11aa22bb",
        updated_at: "2026-12-26T09:00:00Z",
      },
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-16",
      title: "Mobile 375px Frontier|Graph toggle & E2E",
      url: "https://linear.app/shllai/issue/SHL-16",
      description: "Sub-issue 2 of SHL-9.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      parent_key: "SHL-9",
      canonical_state: "Backlog",
      bucket: "BACKLOG",
      unlock_count: 0,
      reason: "",
      blocks: [],
      blocked_by: ["SHL-15"],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-19",
      title: "Spike: Linear webhook relay ingress",
      url: "https://linear.app/shllai/issue/SHL-19",
      description: "Superseded by FetchIfChanged polling.",
      kind: "research",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "Canceled",
      bucket: "CANCELED",
      unlock_count: 0,
      reason: "",
      blocks: [],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
  ];

  const recomputeReactive = () => {
    const shl7 = issues.find((i) => i.identifier === "SHL-7");
    if (shl7 && shl7.canonical_state === "Ready") {
      const stacked =
        policy.merge_mode === "stacked-prs" || policy.merge_mode === "cherry-pick-ladder";
      shl7.bucket = stacked ? "AI_READY" : "BLOCKED";
      shl7.unmet_blockers = stacked ? [] : ["SHL-8"];
      shl7.reason = stacked ? "unblocked build (stacked)" : "blocked by SHL-8";
    }
  };

  const buildClearQueue = () => {
    const queue = [];
    const shl14 = issues.find((i) => i.identifier === "SHL-14")!;
    if (shl14.bucket === "HITL_ACTIONABLE") {
      queue.push({
        key: "SHL-14",
        title: shl14.title,
        url: shl14.url,
        kind: "decision",
        type: "decision",
        unlock_count: 2,
        reason: shl14.reason,
        question: "Lock the /plan/$id DAG design mock for SHL-9?",
        options: [
          {
            label: "Approve & build",
            detail: "Proceed with /plan/$id implementation",
            recommended: true,
            source: "SHL-5",
          },
          {
            label: "Defer mobile",
            detail: "Ship desktop first",
            recommended: false,
            source: "SHL-5",
          },
        ],
        upstream: [],
        actions: ["answer", "chart"],
      });
    }
    const shl13 = issues.find((i) => i.identifier === "SHL-13")!;
    if (shl13.bucket === "HITL_ACTIONABLE") {
      queue.push({
        key: "SHL-13",
        title: shl13.title,
        url: shl13.url,
        kind: "build",
        type: "stuck_agent",
        unlock_count: 1,
        reason: shl13.reason,
        question: "Worker escalated after test failure; retry or inspect.",
        options: [],
        upstream: [],
        actions: ["retry", "cancel", "chart"],
      });
    }
    return queue;
  };

  const buildCounts = () => ({
    needs_you: issues.filter((i) => i.bucket === "HITL_ACTIONABLE").length,
    ai_ready: issues.filter((i) => i.bucket === "AI_READY").length,
    running: issues.filter((i) => i.bucket === "AI_RUNNING").length,
    in_review: issues.filter((i) => i.bucket === "IN_REVIEW").length,
    waiting_capacity: issues.filter((i) => i.bucket === "WAITING_CAPACITY").length,
    blocked: issues.filter((i) => i.bucket === "BLOCKED").length,
    backlog: issues.filter((i) => i.bucket === "BACKLOG").length,
    done: issues.filter((i) => i.bucket === "DONE").length,
  });

  const buildDetail = () => {
    recomputeReactive();
    const clearQueue = buildClearQueue();
    return {
      project: {
        slug_id: PLAN_ID,
        name: "Plan to Plan",
        url: `https://linear.app/shllai/project/p-${PLAN_ID}`,
        content:
          "## Goal\nRun multi-session plans from one Linear Project bound to a Workspace.\n\n## Decisions So Far\n- SHL-2: Linear Project = Plan, Issue = Node.\n\n## Fog\n- Multi-host lock semantics.",
        policy: { ...policy },
      },
      workspaces: [PLAN_SERVER],
      issues,
      human_queue: clearQueue.map((c) => c.key),
      clear_queue: clearQueue,
      hitl_quiescent: false,
      plan_complete: false,
      fetched_at: "2026-12-26T10:00:00Z",
    };
  };

  await page.routeWebSocket(/\/ws\/terminals/, () => {});
  await page.route("**/api/windows/*/select*", (route) => route.fulfill({ json: { ok: true } }));
  await page.route("**/api/servers", (route) =>
    route.fulfill({ json: [{ name: PLAN_SERVER, sessionCount: 1 }] }),
  );
  await page.route("**/api/plans", (route) =>
    route.fulfill({
      json: {
        configured: true,
        plans: [
          {
            slug_id: PLAN_ID,
            workspaces: [PLAN_SERVER],
            name: "Plan to Plan",
            url: `https://linear.app/shllai/project/p-${PLAN_ID}`,
            counts: buildCounts(),
            hitl_quiescent: false,
            plan_complete: false,
          },
        ],
      },
    }),
  );
  await page.route(`**/api/plans/${PLAN_ID}`, (route) =>
    route.fulfill({ json: buildDetail() }),
  );
  await page.route(`**/api/plans/${PLAN_ID}/refresh`, (route) => {
    stub.refreshes++;
    const payload = buildDetail();
    emitPlans(++gen, [PLAN_ID]);
    return route.fulfill({ json: payload });
  });
  await page.route(`**/api/plans/${PLAN_ID}/policy`, async (route) => {
    if (policyFailure) {
      const msg = policyFailure;
      policyFailure = undefined;
      await route.fulfill({ status: 502, json: { error: msg } });
      return;
    }
    const patch = route.request().postDataJSON() as { merge_mode?: string; authority?: string };
    stub.policyPatches.push(patch);
    policy = { ...policy, ...patch };
    recomputeReactive();
    await route.fulfill({
      json: {
        project_slug: PLAN_ID,
        policy: { ...policy },
        woke: [{ workspace: PLAN_SERVER, loop: true }],
        unreadable: [],
      },
    });
    emitPlans(++gen, [PLAN_ID]);
  });
  await page.route(`**/api/plans/${PLAN_ID}/issues/*/answer`, async (route) => {
    const key = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const body = route.request().postDataJSON() as { result: string };
    stub.answers.push({ key, result: body.result });
    const iss = issues.find((i) => i.identifier === key);
    if (iss) {
      iss.canonical_state = "Done";
      iss.bucket = "DONE";
      iss.result = {
        comment_id: `c-${key}`,
        body: `## Result\n${body.result}`,
        hash: "deadbeef",
        updated_at: "2026-12-26T10:05:00Z",
      };
    }
    await route.fulfill({
      json: { woke: [{ workspace: PLAN_SERVER, loop: true }], unreadable: [] },
    });
    emitPlans(++gen, [PLAN_ID]);
  });
  await page.route(`**/api/plans/${PLAN_ID}/issues/*/state`, async (route) => {
    const key = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const body = route.request().postDataJSON() as { state: string };
    stub.moves.push({ key, state: body.state });
    const iss = issues.find((i) => i.identifier === key);
    if (iss) {
      iss.canonical_state = body.state;
      if (body.state === "Ready") iss.bucket = "AI_READY";
      else if (body.state === "Backlog") iss.bucket = "BACKLOG";
      else if (body.state === "Canceled") iss.bucket = "CANCELED";
    }
    await route.fulfill({
      json: { woke: [{ workspace: PLAN_SERVER, loop: true }], unreadable: [] },
    });
    emitPlans(++gen, [PLAN_ID]);
  });
  await page.route(`**/api/plans/${PLAN_ID}/issues/*/chart`, async (route) => {
    await route.fulfill({
      json: { server: PLAN_SERVER, session: "dev", window_id: "@2", created: true },
    });
  });

  await mockStateSocket(page, { sessions: SESSIONS });
  return stub;
}
