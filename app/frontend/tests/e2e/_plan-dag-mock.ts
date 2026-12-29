/**
 * Stateful Plan Machine stub for `/plan/$id` DAG E2E and demo specs.
 * Exposes all 10 Plan Machine buckets, `explanation` (`why` + `next_to_run`) on
 * issues and cards, a parent CONTAINER (`SHL-9` wrapping `SHL-15` and `SHL-16`),
 * a `WAITING_CAPACITY` leaf (`SHL-22`), a gate (`SHL-18` blocking `SHL-17`) with
 * `POST .../reject` fail-closed cascading, a same-repo build dependency
 * (`SHL-8 -> SHL-7`) reactive to `merge_mode`, and live `/ws/state`
 * `event: plans` invalidations.
 */
import type { Page } from "@playwright/test";
import type { BlockerCard, PlanBucket, PlanIssue, PlanRow } from "../../src/api/client";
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
        panes: [{ paneId: "%99", paneIndex: 0, cwd: "/tmp/plan", command: "claude", isActive: true }],
      },
    ],
  },
]);

export type PlanDagStub = {
  policyPatches: Array<{ merge_mode?: string; authority?: string }>;
  answers: Array<{ key: string; result: string }>;
  rejects: Array<{ key: string; reason: string }>;
  moves: Array<{ key: string; state: string }>;
  binds: Array<{ slug: string; server: string }>;
  sends: Array<Record<string, unknown>>;
  refreshes: number;
};

export async function mockPlanDag(
  page: Page,
  options?: {
    excludeBuckets?: readonly PlanBucket[];
    unbound?: boolean;
    extraServers?: readonly string[];
    extraPlans?: readonly PlanRow[];
    duplicateArtifacts?: boolean;
    stale?: boolean;
  },
): Promise<PlanDagStub> {
  let gen = 7;
  const stub: PlanDagStub = {
    policyPatches: [],
    answers: [],
    rejects: [],
    moves: [],
    binds: [],
    sends: [],
    refreshes: 0,
  };

  const duplicateArtifacts = Boolean(options?.duplicateArtifacts);
  const stale = Boolean(options?.stale);
  const staleFields = stale
    ? {
        stale: true,
        stale_reason: "Linear API rate-limited until 2026-12-29T12:05:00Z; showing cached data",
        rate_limited_until: "2026-12-29T12:05:00Z",
      }
    : {};
  const shl6ResultBody = duplicateArtifacts
    ? [
        "## Result",
        "Merged PR #1421.",
        "Presented: /present/hexokit/abc12345/gr-p1-grid-layout-prototype.html?v=1735000100",
        "Repo file: `docs/wiki/gr-p1-grid-layout-prototype.html`",
      ].join("\n")
    : "## Result\nMerged PR #1421.\nStudy: `docs/wiki/host-operator-studies.html`";

  let policy = {
    authority: "build",
    merge_mode: "merge-auto",
    review_cap: 1,
    default_repo: duplicateArtifacts ? "" : "hexokit",
  };

  const allIssues: PlanIssue[] = [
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
      explanation: {
        why: "terminal state Done",
        next_to_run: "completed",
      },
      blocks: ["SHL-8", "SHL-22"],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: {
        comment_id: "c-shl6",
        body: shl6ResultBody,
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
      explanation: {
        why: "PR #1518 open in review",
        next_to_run: "merge PR #1518 or wait for authority=deliver auto-merge",
      },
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
      explanation: {
        why: "waiting on SHL-8 under merge-auto",
        next_to_run: "merge SHL-8 or switch merge_mode to stacked-prs",
      },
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
      explanation: {
        why: "agent actively executing in @2",
        next_to_run: "wait for PR or worker completion",
      },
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
      explanation: {
        why: "unblocked decision awaiting human choice",
        next_to_run: "human answers via Clear Queue or xk plan answer",
      },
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
      explanation: {
        why: "AI worker escalated into Needs Input",
        next_to_run: "human retries via Clear Queue or xk plan retry SHL-13",
      },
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
          agent_state: "waiting",
          idle_duration: "9m",
          pane_tail:
            "FAIL internal/operator/state_test.go:118\nBody Timeout Error",
        },
      ],
      pr: null,
    },
    {
      identifier: "SHL-18",
      title: "Gate: Approve Constitution IV /plan/$id route amendment",
      url: "https://linear.app/shllai/issue/SHL-18",
      description: duplicateArtifacts
        ? [
            "## Question",
            "Confirm admitting /plan/$id to Constitution Principle IV?",
            "Preview: /present/hexokit/abc12345/gr-p1-grid-layout-prototype.html?v=1735000999",
            "File: `docs/wiki/gr-p1-grid-layout-prototype.html`",
          ].join("\n")
        : "## Question\nConfirm admitting /plan/$id to Constitution Principle IV?",
      kind: "gate",
      actor: "human",
      repo: "",
      canonical_state: "Ready",
      bucket: "HITL_ACTIONABLE",
      unlock_count: 1,
      reason: "unblocked gate (ready for human)",
      explanation: {
        why: "unblocked gate awaiting human authorization",
        next_to_run: "human approves (xk plan answer) or rejects (xk plan reject)",
      },
      blocks: ["SHL-17"],
      blocked_by: ["SHL-6"],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
    {
      identifier: "SHL-17",
      title: "Ship /plan/$id route & production build",
      url: "https://linear.app/shllai/issue/SHL-17",
      description: "Gated behind SHL-18 authorization.",
      kind: "build",
      actor: "ai",
      repo: "hexokit",
      canonical_state: "Ready",
      bucket: "BLOCKED",
      unlock_count: 0,
      reason: "blocked by SHL-18",
      explanation: {
        why: "waiting on gate SHL-18",
        next_to_run: "approve or reject SHL-18",
      },
      blocks: [],
      blocked_by: ["SHL-18"],
      unmet_blockers: ["SHL-18"],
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
      explanation: {
        why: "held by review_cap 1 reached",
        next_to_run: "merge or close an open PR to free review capacity",
      },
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
      explanation: {
        why: "unblocked research leaf ready for dispatch",
        next_to_run: "xk plan tick dispatches to Autopilot",
      },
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
      explanation: {
        why: "parent container (1/2 sub-issues Done)",
        next_to_run: "complete remaining sub-issues under SHL-9",
      },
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
      explanation: {
        why: "terminal state Done",
        next_to_run: "completed",
      },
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
      explanation: {
        why: "parked in Backlog",
        next_to_run: "move to Ready to enter frontier",
      },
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
      explanation: {
        why: "terminal state Canceled",
        next_to_run: "closed",
      },
      blocks: [],
      blocked_by: [],
      unmet_blockers: [],
      canceled_blockers: [],
      result: null,
      tabs: [],
      pr: null,
    },
  ];

  const excluded = new Set<string>(options?.excludeBuckets ?? []);
  const issues: PlanIssue[] = allIssues.filter((i) => !i.bucket || !excluded.has(i.bucket));

  const recomputeReactive = () => {
    const shl7 = issues.find((i) => i.identifier === "SHL-7");
    if (shl7 && shl7.canonical_state === "Ready") {
      const stacked =
        policy.merge_mode === "stacked-prs" || policy.merge_mode === "cherry-pick-ladder";
      shl7.bucket = stacked ? "AI_READY" : "BLOCKED";
      shl7.unmet_blockers = stacked ? [] : ["SHL-8"];
      shl7.reason = stacked ? "unblocked build (stacked)" : "blocked by SHL-8";
      shl7.explanation = stacked
        ? {
            why: "unblocked build (SHL-8 In Review under stacked mode)",
            next_to_run: "xk plan tick dispatches to Autopilot",
          }
        : {
            why: "waiting on SHL-8 under merge-auto",
            next_to_run: "merge SHL-8 or switch merge_mode to stacked-prs",
          };
    }

    const shl18 = issues.find((i) => i.identifier === "SHL-18");
    const shl17 = issues.find((i) => i.identifier === "SHL-17");
    if (shl18 && shl17 && shl17.canonical_state === "Ready") {
      if (shl18.canonical_state === "Canceled" || shl18.canonical_state === "Duplicate") {
        shl17.bucket = "HITL_ACTIONABLE";
        shl17.unmet_blockers = [];
        shl17.canceled_blockers = ["SHL-18"];
        shl17.reason = "fail-closed: blocker canceled (SHL-18)";
        shl17.explanation = {
          why: "fail-closed: blocker canceled (SHL-18)",
          next_to_run: "human resolves canceled blocker via Clear Queue",
        };
      }
    }
  };

  const buildClearQueue = (): BlockerCard[] => {
    const queue: BlockerCard[] = [];
    const shl14 = issues.find((i) => i.identifier === "SHL-14");
    if (shl14?.bucket === "HITL_ACTIONABLE") {
      queue.push({
        key: "SHL-14",
        title: shl14.title,
        url: shl14.url,
        kind: "decision",
        type: "decision",
        unlock_count: 2,
        reason: shl14.reason ?? "",
        explanation: shl14.explanation,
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
    const shl13 = issues.find((i) => i.identifier === "SHL-13");
    if (shl13?.bucket === "HITL_ACTIONABLE") {
      queue.push({
        key: "SHL-13",
        title: shl13.title,
        url: shl13.url,
        kind: "build",
        type: "stuck_agent",
        unlock_count: 1,
        reason: shl13.reason ?? "",
        explanation: shl13.explanation,
        question: "Worker escalated after test failure; retry or inspect.",
        options: [],
        upstream: [],
        actions: ["retry", "cancel", "chart"],
      });
    }
    const shl18 = issues.find((i) => i.identifier === "SHL-18");
    if (shl18?.bucket === "HITL_ACTIONABLE") {
      queue.push({
        key: "SHL-18",
        title: shl18.title,
        url: shl18.url,
        kind: "gate",
        type: "gate",
        unlock_count: 1,
        reason: shl18.reason ?? "",
        explanation: shl18.explanation,
        question: "Confirm admitting /plan/$id to Constitution Principle IV?",
        options: [
          {
            label: "Approve",
            detail: "Mark gate Done and release downstream work",
            recommended: false,
            source: "SHL-18",
          },
        ],
        upstream: [
          {
            key: "SHL-6",
            title: "internal/linear Go client & host cache",
            url: "https://linear.app/shllai/issue/SHL-6",
            result: shl6ResultBody,
          },
        ],
        actions: ["answer", "reject", "chart"],
      });
    }
    const shl17 = issues.find((i) => i.identifier === "SHL-17");
    if (shl17?.bucket === "HITL_ACTIONABLE") {
      queue.push({
        key: "SHL-17",
        title: shl17.title,
        url: shl17.url,
        kind: "build",
        type: "canceled_edge",
        unlock_count: 0,
        reason: shl17.reason ?? "",
        explanation: shl17.explanation,
        question: shl17.description ?? shl17.title,
        options: [],
        upstream: [],
        actions: ["cancel", "chart"],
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

  const workspaces = options?.unbound ? [] : [PLAN_SERVER];
  const extraPlans: PlanRow[] = (options?.extraPlans ?? []).map((p) => ({
    ...p,
    workspaces: [...p.workspaces],
    counts: p.counts ? { ...p.counts } : undefined,
  }));
  const serverNames = Array.from(new Set([PLAN_SERVER, "rk-daemon", ...(options?.extraServers ?? [])]));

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
      workspaces,
      issues,
      human_queue: clearQueue.map((c) => c.key),
      clear_queue: clearQueue,
      hitl_quiescent: false,
      plan_complete: false,
      fetched_at: "2026-12-26T10:00:00Z",
      ...staleFields,
    };
  };

  await page.routeWebSocket(/\/ws\/terminals/, () => {});
  await page.routeWebSocket(/\/ws\/grid\/terminals/, () => {});
  await page.route("**/api/windows/*/select*", (route) => route.fulfill({ json: { ok: true } }));
  const gridSlugs = Array.from(new Set([PLAN_SERVER, ...(options?.extraServers ?? [])]));
  await page.route("**/api/grid/host", (route) =>
    route.fulfill({
      json: {
        store_state: "ok",
        host: {
          schema_version: 1,
          rev: gridSlugs.length,
          updated_at: "2026-12-29T00:00:00Z",
          workspace_order: gridSlugs.map((s) => `ws_${s}`),
          workspaces: {},
        },
        workspaces: gridSlugs.map((s) => ({
          id: `ws_${s}`,
          slug: s,
          name: s,
          mux_id: `ws_${s}`,
          store_state: "ok",
          tab_count: 1,
          mux_running: false,
        })),
      },
    }),
  );
  await page.route("**/api/grid/workspaces/*/closed", (route) =>
    route.fulfill({ json: { entries: [] } }),
  );
  await page.route("**/api/grid/workspaces/*", (route) => {
    const seg = new URL(route.request().url()).pathname.split("/").pop() ?? PLAN_SERVER;
    const slug = seg.startsWith("ws_") ? seg.slice(3) : seg;
    const wsId = `ws_${slug}`;
    return route.fulfill({
      json: {
        store_state: "ok",
        workspace: {
          schema_version: 1,
          rev: 1,
          updated_at: "2026-12-29T00:00:00Z",
          id: wsId,
          slug,
          name: slug,
          mux_id: wsId,
          tab_order: ["tab_1"],
          tabs: {
            tab_1: {
              id: "tab_1",
              title: "home-win",
              focused_stack_id: "stk_1",
              layout: {
                type: "stack",
                id: "stk_1",
                active_surface_id: "sfc_1",
                surface_ids: ["sfc_1"],
              },
            },
          },
          surfaces: {
            sfc_1: { id: "sfc_1", kind: "webview", resource_id: "res_1", title: "home-win" },
          },
          resources: {
            res_1: { id: "res_1", kind: "webview", webview: { url: "about:blank" } },
          },
        },
        surfaces: {
          sfc_1: { id: "sfc_1", kind: "webview", resource_id: "res_1", state: "ready" },
        },
        daemons: { [wsId]: { mux_id: wsId, reachable: false } },
      },
    });
  });
  await page.route("**/api/servers", (route) =>
    route.fulfill({ json: serverNames.map((name) => ({ name, sessionCount: 1 })) }),
  );
  await page.route(/\/api\/plans(\?.*)?$/, (route) => {
    const url = new URL(route.request().url());
    const inc = url.searchParams.get("include_unbound");
    const includeUnbound = inc === "1" || inc?.toLowerCase() === "true";
    const allRows: PlanRow[] = [
      {
        slug_id: PLAN_ID,
        workspaces,
        name: "Plan to Plan",
        url: `https://linear.app/shllai/project/p-${PLAN_ID}`,
        counts: buildCounts(),
        hitl_quiescent: false,
        plan_complete: false,
        ...staleFields,
      },
      ...extraPlans,
    ];
    const plans = includeUnbound ? allRows : allRows.filter((p) => p.workspaces.length > 0);
    return route.fulfill({
      json: {
        configured: true,
        plans,
      },
    });
  });
  await page.route("**/api/plans/*/bind", async (route) => {
    const slug = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const body = route.request().postDataJSON() as { server?: string };
    const server = body.server ?? "";
    stub.binds.push({ slug, server });
    if (slug === PLAN_ID) {
      if (!workspaces.includes(server)) workspaces.push(server);
    } else {
      const target = extraPlans.find((p) => p.slug_id === slug);
      if (target && !target.workspaces.includes(server)) {
        target.workspaces = [...target.workspaces, server].sort();
      }
    }
    await route.fulfill({
      json: {
        workspace: server,
        slug_id: slug,
        name: extraPlans.find((p) => p.slug_id === slug)?.name ?? "Plan to Plan",
        previous: "",
      },
    });
    emitPlans(++gen, [slug]);
  });
  await page.route(`**/api/plans/${PLAN_ID}/artifacts/**`, (route) =>
    route.fulfill({
      status: 200,
      contentType: "text/html; charset=utf-8",
      body: "<!doctype html><html><body><h1>Mock Study Option A</h1></body></html>",
    }),
  );
  await page.route("**/present/**", (route) =>
    route.fulfill({
      status: 200,
      contentType: "text/html; charset=utf-8",
      body: "<!doctype html><html><body><h1>Presented Prototype</h1></body></html>",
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
  await page.route(`**/api/plans/${PLAN_ID}/issues/*/reject`, async (route) => {
    const key = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const body = route.request().postDataJSON() as { reason?: string };
    const reason = (body.reason ?? "").trim();
    if (!reason) {
      await route.fulfill({ status: 400, json: { error: "reason is required" } });
      return;
    }
    const iss = issues.find((i) => i.identifier === key);
    if (!iss || iss.kind !== "gate" || iss.bucket === "DONE" || iss.bucket === "CANCELED") {
      await route.fulfill({ status: 409, json: { error: "issue is not an open gate" } });
      return;
    }
    stub.rejects.push({ key, reason });
    iss.canonical_state = "Canceled";
    iss.bucket = "CANCELED";
    iss.result = {
      comment_id: `c-reject-${key}`,
      body: `## Result\nGate rejected: ${reason}`,
      hash: "cafebabe",
      updated_at: "2026-12-26T10:06:00Z",
    };
    recomputeReactive();
    await route.fulfill({
      json: {
        issue: key,
        state: "Canceled",
        woke: [{ workspace: PLAN_SERVER, loop: true }],
        unreadable: [],
      },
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

  await page.route("**/api/windows/*/send*", async (route) => {
    const body = route.request().postDataJSON() as Record<string, unknown>;
    stub.sends.push(body);
    return route.fulfill({ json: { ok: true } });
  });
  await page.route("**/api/cron*", (route) =>
    route.fulfill({
      json: {
        entries: [
          {
            id: "op-tick",
            name: "operator tick",
            schedule: { kind: "backoff", min: "60s", max: "30m" },
            target: { kind: "role", role: "operator" },
            payload: "tick",
            lastFired: 0,
            nextFire: Math.floor(Date.now() / 1000) + 600,
            server: PLAN_SERVER,
          },
        ],
        deliveries: [],
      },
    }),
  );
  await page.route("**/api/operator/activity*", (route) =>
    route.fulfill({
      json: {
        server: PLAN_SERVER,
        in_flight: null,
        rows: [
          {
            ts: Math.floor(Date.now() / 1000) - 60,
            entry: "lp01",
            reason: "schedule",
            outcome: "no change",
            rung: 1,
            server: PLAN_SERVER,
          },
        ],
      },
    }),
  );
  await mockStateSocket(page, {
    sessions: SESSIONS,
    sessionsByServer: { "rk-daemon": DAEMON_SESSIONS },
  });
  return stub;
}
