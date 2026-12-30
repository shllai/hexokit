import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { PlanRow } from "@/api/client";
import {
  DEFAULT_PLAN_FILTER,
  EMPTY_PLAN_FILTER,
  PLAN_FILTER_ME,
  PLAN_FILTER_SELF_HOST,
  PLAN_FILTER_UNASSIGNED,
  PLAN_FILTERS_STORAGE_KEY,
  deriveExtraFilterChips,
  derivePlanFilterFacets,
  filterPlans,
  hasActivePlanFilters,
  hasExtraPlanFilters,
  loadPlanFilter,
  matchesSearchTokens,
  removeExtraFilterChip,
  savePlanFilter,
  toggleFilterToken,
} from "./plan-filters";

const samplePlans: PlanRow[] = [
  {
    slug_id: "plan-me-aws1",
    name: "My AWS-01 Plan",
    org_slug: "shllai",
    org_name: "shll.ai",
    workspaces: [],
    owner_host: "aws-01",
    lead: { id: "u-me", name: "Sahil", display_name: "sahil", email: "sahil@shll.ai", is_me: true },
    counts: { needs_you: 2, ai_ready: 1, running: 0, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 0, done: 1 },
  },
  {
    slug_id: "plan-priya-bound",
    name: "Priya Bound Plan",
    org_slug: "shllai",
    org_name: "shll.ai",
    workspaces: ["work"],
    lead: { id: "u-priya", name: "Priya", display_name: "priya", email: "priya@shll.ai", is_me: false },
    counts: { needs_you: 0, ai_ready: 2, running: 1, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 0, done: 0 },
  },
  {
    slug_id: "plan-me-aws2",
    name: "My AWS-02 Plan",
    org_slug: "acme",
    org_name: "Acme",
    workspaces: [],
    owner_host: "aws-02",
    lead: { id: "u-me", name: "Sahil", display_name: "sahil", email: "sahil@shll.ai", is_me: true },
    counts: { needs_you: 0, ai_ready: 0, running: 0, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 1, done: 0 },
  },
  {
    slug_id: "plan-unassigned",
    name: "Unassigned Plan",
    org_slug: "acme",
    org_name: "Acme",
    workspaces: [],
    counts: { needs_you: 1, ai_ready: 0, running: 0, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 0, done: 0 },
  },
];

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  localStorage.clear();
});

describe("plan-filters persistence", () => {
  it("defaults to Mine on first visit and falls back safely on corrupt JSON", () => {
    expect(loadPlanFilter()).toEqual(DEFAULT_PLAN_FILTER);

    localStorage.setItem(PLAN_FILTERS_STORAGE_KEY, "{not-valid-json");
    expect(loadPlanFilter()).toEqual(DEFAULT_PLAN_FILTER);

    localStorage.setItem(PLAN_FILTERS_STORAGE_KEY, JSON.stringify(["bad-array"]));
    expect(loadPlanFilter()).toEqual(DEFAULT_PLAN_FILTER);
  });

  it("persists explicit All across reloads without snapping back to Mine", () => {
    savePlanFilter(EMPTY_PLAN_FILTER);
    expect(loadPlanFilter()).toEqual(EMPTY_PLAN_FILTER);

    const custom = {
      leads: ["u-priya", PLAN_FILTER_UNASSIGNED],
      hosts: [PLAN_FILTER_SELF_HOST, "aws-02"],
      orgs: ["acme"],
      needsYouOnly: true,
    };
    savePlanFilter(custom);
    expect(loadPlanFilter()).toEqual(custom);
  });
});

describe("filterPlans", () => {
  it("strictly obeys Mine across bound and unbound plans (Lead only)", () => {
    const res = filterPlans(samplePlans, DEFAULT_PLAN_FILTER, "aws-01");
    expect(res.map((p) => p.slug_id)).toEqual(["plan-me-aws1", "plan-me-aws2"]);
    // Priya's locally bound plan is hidden when Mine is active.
    expect(res.some((p) => p.slug_id === "plan-priya-bound")).toBe(false);
  });

  it("resolves $self dynamically when localHost changes", () => {
    const filter = { ...EMPTY_PLAN_FILTER, leads: [PLAN_FILTER_ME], hosts: [PLAN_FILTER_SELF_HOST] };
    expect(filterPlans(samplePlans, filter, "aws-01").map((p) => p.slug_id)).toEqual([
      "plan-me-aws1",
    ]);
    expect(filterPlans(samplePlans, filter, "aws-02").map((p) => p.slug_id)).toEqual([
      "plan-me-aws2",
    ]);
  });

  it("combines OR within an axis and AND across axes, including Unassigned and Needs You", () => {
    const multiLead = { ...EMPTY_PLAN_FILTER, leads: [PLAN_FILTER_ME, "u-priya"] };
    expect(filterPlans(samplePlans, multiLead, "aws-01").map((p) => p.slug_id)).toEqual([
      "plan-me-aws1",
      "plan-priya-bound",
      "plan-me-aws2",
    ]);

    const unassignedHostAndNeedsYou = {
      leads: [PLAN_FILTER_UNASSIGNED],
      hosts: [PLAN_FILTER_UNASSIGNED],
      orgs: ["acme"],
      needsYouOnly: true,
    };
    expect(filterPlans(samplePlans, unassignedHostAndNeedsYou, "aws-01").map((p) => p.slug_id)).toEqual([
      "plan-unassigned",
    ]);
  });
});

describe("facets, extra-filter chips, and tokenized search", () => {
  it("derives sorted Lead, Host (including knownHosts), Org, and Needs You facets", () => {
    const facets = derivePlanFilterFacets(samplePlans, "aws-01", ["aws-01", "aws-02", "mac-mini"]);
    expect(facets.leads.map((l) => [l.token, l.count])).toEqual([
      [PLAN_FILTER_ME, 2],
      ["u-priya", 1],
      [PLAN_FILTER_UNASSIGNED, 1],
    ]);
    expect(facets.hosts.map((h) => [h.token, h.count])).toEqual([
      [PLAN_FILTER_SELF_HOST, 2], // plan-me-aws1 (owner_host) + plan-priya-bound (workspaces)
      ["aws-02", 1],
      ["mac-mini", 0],
      [PLAN_FILTER_UNASSIGNED, 1],
    ]);
    expect(facets.orgs.map((o) => [o.slug, o.count])).toEqual([
      ["acme", 2],
      ["shllai", 2],
    ]);
    expect(facets.needsYouCount).toBe(2);

    // Mixed-case knownHosts and owner_host normalize case-insensitively without duplicates.
    const mixedFacets = derivePlanFilterFacets(samplePlans, "AWS-01", ["aws-01", "AWS-02"]);
    expect(mixedFacets.hosts.map((h) => [h.token, h.count])).toEqual([
      [PLAN_FILTER_SELF_HOST, 2],
      ["AWS-02", 1],
      [PLAN_FILTER_UNASSIGNED, 1],
    ]);
  });

  it("distinguishes preset-bar filters from extra filters and builds removable chips", () => {
    expect(hasActivePlanFilters(DEFAULT_PLAN_FILTER)).toBe(true);
    expect(hasExtraPlanFilters(DEFAULT_PLAN_FILTER)).toBe(false);
    expect(hasExtraPlanFilters({ ...EMPTY_PLAN_FILTER, leads: [PLAN_FILTER_ME], hosts: [PLAN_FILTER_SELF_HOST] })).toBe(false);

    const withExtras = {
      leads: [PLAN_FILTER_ME, "u-priya"],
      hosts: ["aws-02"],
      orgs: ["acme"],
      needsYouOnly: true,
    };
    expect(hasExtraPlanFilters(withExtras)).toBe(true);
    const facets = derivePlanFilterFacets(samplePlans, "aws-01", ["aws-01", "aws-02"]);
    const chips = deriveExtraFilterChips(withExtras, facets);
    expect(chips.map((c) => c.label)).toEqual(["Priya", "aws-02", "acme", "Needs You"]);

    const afterRemove = removeExtraFilterChip(withExtras, chips[0]);
    expect(afterRemove.leads).toEqual([PLAN_FILTER_ME]);
    expect(toggleFilterToken(["a"], "a")).toEqual([]);
    expect(toggleFilterToken(["a"], "b")).toEqual(["a", "b"]);
  });

  it("matches whitespace-tokenized AND queries across project fields including middle dots", () => {
    const fields = ["Grid · Discussion backlog", "51817d4c0aaf", "shllai", "Priya"];
    expect(matchesSearchTokens("", fields)).toBe(true);
    expect(matchesSearchTokens("grid discussion", fields)).toBe(true);
    expect(matchesSearchTokens("priya backlog", fields)).toBe(true);
    expect(matchesSearchTokens("grid nonexistent", fields)).toBe(false);
  });
});
