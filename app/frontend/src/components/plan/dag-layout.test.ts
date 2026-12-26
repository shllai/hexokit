import { describe, expect, it } from "vitest";
import type { PlanIssue, PlanProjectPolicy } from "@/api/client";
import { classifyBlockerEdge, computeDagLayout } from "./dag-layout";
import { computeBucketCounts, normalizeBucket } from "./plan-buckets";

function makeIssue(
  identifier: string,
  over: Partial<PlanIssue> = {},
): PlanIssue {
  return {
    identifier,
    title: `Issue ${identifier}`,
    url: `https://linear.app/x/issue/${identifier}`,
    kind: "build",
    actor: "ai",
    repo: "hexokit",
    canonical_state: "Ready",
    bucket: "AI_READY",
    unlock_count: 0,
    blocks: [],
    blocked_by: [],
    unmet_blockers: [],
    canceled_blockers: [],
    tabs: [],
    pr: null,
    ...over,
  };
}

describe("computeDagLayout", () => {
  it("handles empty graphs without error", () => {
    const res = computeDagLayout([]);
    expect(res).toEqual({
      nodes: [],
      containers: [],
      edges: [],
      waves: [],
      width: 0,
      height: 0,
    });
  });

  it("assigns left-to-right topological waves across longest dependency chains", () => {
    const issues = [
      makeIssue("SHL-1", { canonical_state: "Done", bucket: "DONE" }),
      makeIssue("SHL-2", { blocked_by: ["SHL-1"] }),
      makeIssue("SHL-3", { blocked_by: ["SHL-1", "SHL-2"] }),
      makeIssue("SHL-4", { blocked_by: [] }),
    ];

    const res = computeDagLayout(issues);
    const byKey = new Map(res.nodes.map((n) => [n.issue.identifier, n]));
    expect(byKey.get("SHL-1")?.wave).toBe(0);
    expect(byKey.get("SHL-4")?.wave).toBe(0);
    expect(byKey.get("SHL-2")?.wave).toBe(1);
    expect(byKey.get("SHL-3")?.wave).toBe(2);
    expect(byKey.get("SHL-3")!.x).toBeGreaterThan(byKey.get("SHL-2")!.x);
    expect(byKey.get("SHL-2")!.x).toBeGreaterThan(byKey.get("SHL-1")!.x);
    expect(res.edges).toHaveLength(3);
  });

  it("packs CONTAINER parent frames tightly around sub-issues without overlapping leaves", () => {
    const issues = [
      makeIssue("SHL-14", { kind: "decision", actor: "human", bucket: "HITL_ACTIONABLE" }),
      makeIssue("SHL-9", {
        canonical_state: "In Progress",
        bucket: "CONTAINER",
        has_sub_issues: true,
      }),
      makeIssue("SHL-15", {
        parent_key: "SHL-9",
        blocked_by: ["SHL-14"],
        canonical_state: "Done",
        bucket: "DONE",
      }),
      makeIssue("SHL-16", {
        parent_key: "SHL-9",
        blocked_by: ["SHL-15"],
        bucket: "BLOCKED",
      }),
      makeIssue("SHL-22", {
        blocked_by: ["SHL-14"],
        bucket: "WAITING_CAPACITY",
      }),
    ];

    const res = computeDagLayout(issues);
    expect(res.containers).toHaveLength(1);
    const cont = res.containers[0];
    expect(cont.issue.identifier).toBe("SHL-9");
    expect(cont.doneCount).toBe(1);
    expect(cont.totalCount).toBe(2);
    expect(cont.childKeys).toEqual(["SHL-15", "SHL-16"]);

    const node15 = res.nodes.find((n) => n.issue.identifier === "SHL-15")!;
    const node16 = res.nodes.find((n) => n.issue.identifier === "SHL-16")!;
    const node22 = res.nodes.find((n) => n.issue.identifier === "SHL-22")!;

    // Both sub-issues sit strictly inside the container frame.
    expect(node15.x).toBeGreaterThanOrEqual(cont.x);
    expect(node15.y).toBeGreaterThanOrEqual(cont.y);
    expect(node16.x + node16.width).toBeLessThanOrEqual(cont.x + cont.width);
    expect(node16.y + node16.height).toBeLessThanOrEqual(cont.y + cont.height);

    // Standalone Wave-1 sibling SHL-22 does not overlap container frame SHL-9.
    const overlapsY = node22.y < cont.y + cont.height && node22.y + node22.height > cont.y;
    const overlapsX = node22.x < cont.x + cont.width && node22.x + node22.width > cont.x;
    expect(overlapsX && overlapsY).toBe(false);
  });

  it("handles cyclic blocked_by references and missing parent_key safely", () => {
    const issues = [
      makeIssue("SHL-1", { blocked_by: ["SHL-2"], parent_key: "SHL-999" }),
      makeIssue("SHL-2", { blocked_by: ["SHL-1"] }),
    ];

    const res = computeDagLayout(issues);
    expect(res.nodes).toHaveLength(2);
    expect(res.containers).toHaveLength(0);
    expect(res.edges).toHaveLength(2);
  });

  it("classifies edges dynamically under merge-auto vs stacked-prs vs canceled blockers", () => {
    const done = makeIssue("SHL-6", { canonical_state: "Done", bucket: "DONE" });
    const inReviewBuild = makeIssue("SHL-8", {
      kind: "build",
      repo: "hexokit",
      canonical_state: "In Review",
      bucket: "IN_REVIEW",
    });
    const canceled = makeIssue("SHL-19", {
      kind: "research",
      canonical_state: "Canceled",
      bucket: "CANCELED",
    });
    const depBuild = makeIssue("SHL-7", { kind: "build", repo: "hexokit" });
    const otherRepoBuild = makeIssue("SHL-23", { kind: "build", repo: "other" });

    const autoPolicy: PlanProjectPolicy = {
      authority: "build",
      merge_mode: "merge-auto",
      review_cap: 3,
      default_repo: "hexokit",
    };
    const stackedPolicy: PlanProjectPolicy = {
      ...autoPolicy,
      merge_mode: "stacked-prs",
    };

    expect(classifyBlockerEdge(done, depBuild, autoPolicy)).toBe("satisfied");
    expect(classifyBlockerEdge(canceled, depBuild, stackedPolicy)).toBe("canceled");
    expect(classifyBlockerEdge(inReviewBuild, depBuild, autoPolicy)).toBe("pending");
    expect(classifyBlockerEdge(inReviewBuild, depBuild, stackedPolicy)).toBe("stacked");
    expect(classifyBlockerEdge(inReviewBuild, otherRepoBuild, stackedPolicy)).toBe("pending");
  });
});

describe("plan-buckets", () => {
  it("counts all 10 Plan Machine buckets accurately", () => {
    const issues = [
      makeIssue("A-1", { bucket: "HITL_ACTIONABLE" }),
      makeIssue("A-2", { bucket: "AI_READY" }),
      makeIssue("A-3", { bucket: "AI_RUNNING" }),
      makeIssue("A-4", { bucket: "IN_REVIEW" }),
      makeIssue("A-5", { bucket: "WAITING_CAPACITY" }),
      makeIssue("A-6", { bucket: "BLOCKED" }),
      makeIssue("A-7", { bucket: "CONTAINER", has_sub_issues: true }),
      makeIssue("A-8", { bucket: "BACKLOG" }),
      makeIssue("A-9", { bucket: "DONE", canonical_state: "Done" }),
      makeIssue("A-10", { bucket: "CANCELED", canonical_state: "Canceled" }),
    ];
    const counts = computeBucketCounts(issues);
    expect(Object.values(counts).reduce((sum, v) => sum + v, 0)).toBe(10);
    expect(counts.CONTAINER).toBe(1);
    expect(counts.WAITING_CAPACITY).toBe(1);
    expect(normalizeBucket(makeIssue("X", { bucket: undefined, canonical_state: "In Review" }))).toBe(
      "IN_REVIEW",
    );
  });
});
