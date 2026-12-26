import type { PlanBucket, PlanIssue, PlanPR } from "@/api/client";

export const PLAN_BUCKETS_ORDER: readonly PlanBucket[] = [
  "HITL_ACTIONABLE",
  "AI_READY",
  "AI_RUNNING",
  "IN_REVIEW",
  "WAITING_CAPACITY",
  "BLOCKED",
  "CONTAINER",
  "BACKLOG",
  "DONE",
  "CANCELED",
] as const;

export interface FrontierBucketGroup {
  id: "active" | "queued" | "terminal";
  label: string;
  buckets: readonly PlanBucket[];
}

/** Semantic status tiers for the desktop Frontier Filter Strip (excludes structural CONTAINER frames). */
export const FRONTIER_FILTER_GROUPS: readonly FrontierBucketGroup[] = [
  {
    id: "active",
    label: "Active",
    buckets: ["HITL_ACTIONABLE", "AI_RUNNING", "IN_REVIEW", "AI_READY"],
  },
  {
    id: "queued",
    label: "Queued",
    buckets: ["WAITING_CAPACITY", "BLOCKED", "BACKLOG"],
  },
  {
    id: "terminal",
    label: "Terminal",
    buckets: ["DONE", "CANCELED"],
  },
] as const;

export interface BucketMeta {
  bucket: PlanBucket;
  label: string;
  short: string;
  color: string;
  chipClass: string;
  nodeAccentClass: string;
}

export const BUCKET_META: Record<PlanBucket, BucketMeta> = {
  HITL_ACTIONABLE: {
    bucket: "HITL_ACTIONABLE",
    label: "Needs You",
    short: "Needs You",
    color: "var(--color-signal-yellow)",
    chipClass: "border-signal-yellow/60 text-signal-yellow bg-signal-yellow/10",
    nodeAccentClass: "border-l-[3.5px] border-l-signal-yellow",
  },
  AI_READY: {
    bucket: "AI_READY",
    label: "AI Ready",
    short: "AI Ready",
    color: "var(--color-signal-blue)",
    chipClass: "border-signal-blue/60 text-signal-blue bg-signal-blue/10",
    nodeAccentClass: "border-l-[3.5px] border-l-signal-blue",
  },
  AI_RUNNING: {
    bucket: "AI_RUNNING",
    label: "Running",
    short: "Running",
    color: "#22d3ee",
    chipClass: "border-cyan-400/60 text-cyan-400 bg-cyan-400/10",
    nodeAccentClass: "border-l-[3.5px] border-l-cyan-400",
  },
  IN_REVIEW: {
    bucket: "IN_REVIEW",
    label: "In Review",
    short: "In Review",
    color: "var(--color-accent-green)",
    chipClass: "border-accent-green/60 text-accent-green bg-accent-green/10",
    nodeAccentClass: "border-l-[3.5px] border-l-accent-green",
  },
  WAITING_CAPACITY: {
    bucket: "WAITING_CAPACITY",
    label: "Waiting Cap",
    short: "Wait Cap",
    color: "var(--color-marker-ink)",
    chipClass: "border-marker-ink/60 text-marker-ink bg-marker-ink/10",
    nodeAccentClass: "border-l-[3.5px] border-l-marker-ink",
  },
  BLOCKED: {
    bucket: "BLOCKED",
    label: "Blocked",
    short: "Blocked",
    color: "var(--color-text-secondary)",
    chipClass: "border-border text-text-secondary bg-bg-inset",
    nodeAccentClass: "border-l-[3.5px] border-l-text-secondary",
  },
  CONTAINER: {
    bucket: "CONTAINER",
    label: "Container",
    short: "Container",
    color: "var(--color-signal-purple)",
    chipClass: "border-signal-purple/60 text-signal-purple bg-signal-purple/10",
    nodeAccentClass: "border-l-[3.5px] border-l-signal-purple",
  },
  BACKLOG: {
    bucket: "BACKLOG",
    label: "Backlog",
    short: "Backlog",
    color: "var(--color-text-secondary)",
    chipClass: "border-border/70 text-text-secondary bg-bg-inset",
    nodeAccentClass: "border-l-[3.5px] border-l-border opacity-85",
  },
  DONE: {
    bucket: "DONE",
    label: "Done",
    short: "Done",
    color: "#818cf8",
    chipClass: "border-indigo-400/55 text-indigo-400 bg-indigo-400/10",
    nodeAccentClass: "border-l-[3.5px] border-l-indigo-400 opacity-85",
  },
  CANCELED: {
    bucket: "CANCELED",
    label: "Canceled",
    short: "Canceled",
    color: "var(--color-signal-red)",
    chipClass: "border-signal-red/50 text-signal-red bg-signal-red/10",
    nodeAccentClass: "border-l-[3.5px] border-l-signal-red opacity-65",
  },
};

export const KIND_BADGE_CLASS: Record<string, string> = {
  decision: "text-signal-yellow border-border bg-bg-inset",
  prototype: "text-signal-purple border-border bg-bg-inset",
  research: "text-signal-blue border-border bg-bg-inset",
  build: "text-accent-green border-border bg-bg-inset",
  gate: "text-signal-red border-border bg-bg-inset",
};

const VALID_BUCKETS = new Set<string>(PLAN_BUCKETS_ORDER);

export function isPlanBucket(value: unknown): value is PlanBucket {
  return typeof value === "string" && VALID_BUCKETS.has(value);
}

/** Resolve an issue's PlanBucket safely, falling back from canonical_state if absent. */
export function normalizeBucket(issue: PlanIssue): PlanBucket {
  if (isPlanBucket(issue.bucket)) return issue.bucket;
  if (issue.has_sub_issues) return "CONTAINER";
  switch (issue.canonical_state) {
    case "Done":
      return "DONE";
    case "Canceled":
    case "Duplicate":
      return "CANCELED";
    case "In Progress":
      return "AI_RUNNING";
    case "In Review":
      return "IN_REVIEW";
    case "Needs Input":
      return "HITL_ACTIONABLE";
    case "Backlog":
      return "BACKLOG";
    default:
      return (issue.unmet_blockers?.length ?? 0) > 0 ? "BLOCKED" : "AI_READY";
  }
}

export function computeBucketCounts(issues: readonly PlanIssue[]): Record<PlanBucket, number> {
  const counts: Record<PlanBucket, number> = {
    HITL_ACTIONABLE: 0,
    AI_READY: 0,
    AI_RUNNING: 0,
    IN_REVIEW: 0,
    WAITING_CAPACITY: 0,
    BLOCKED: 0,
    CONTAINER: 0,
    BACKLOG: 0,
    DONE: 0,
    CANCELED: 0,
  };
  for (const issue of issues) {
    counts[normalizeBucket(issue)]++;
  }
  return counts;
}

export function describePRPill(pr: PlanPR | null): { text: string; toneClass: string } | null {
  if (!pr) return null;
  let glyph = "◌";
  let toneClass = "border-signal-yellow/45 text-signal-yellow bg-bg-inset";
  if (pr.state === "merged") {
    glyph = "⎇";
    toneClass = "border-indigo-400/50 text-indigo-400 bg-bg-inset";
  } else if (pr.checks === "passing" || pr.checks === "pass") {
    glyph = "✓";
    toneClass = "border-accent-green/50 text-accent-green bg-bg-inset";
  } else if (pr.checks === "failing" || pr.checks === "fail") {
    glyph = "✕";
    toneClass = "border-signal-red/50 text-signal-red bg-bg-inset";
  }
  const draft = pr.is_draft ? " draft" : "";
  const rev =
    pr.review === "approved"
      ? " · ✓rev"
      : pr.review === "changes_requested"
        ? " · !rev"
        : "";
  return {
    text: `PR #${pr.number}${draft} ${glyph}${rev}`,
    toneClass,
  };
}
