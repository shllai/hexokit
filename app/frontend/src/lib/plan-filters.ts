/**
 * Pure filter engine, localStorage persistence, facet derivation, and tokenized
 * search helpers for the PLANS sidebar filter system and LinkPlanDialog.
 */

import type { PlanLead, PlanRow } from "@/api/client";
import { normalizeHostHex } from "@/lib/host-colors";

export const PLAN_FILTERS_STORAGE_KEY = "hexokit-plan-filters-v1";
export const PLAN_FILTER_ME = "$me";
export const PLAN_FILTER_SELF_HOST = "$self";
export const PLAN_FILTER_UNASSIGNED = "$unassigned";

export interface PlanFilterState {
  leads: string[];
  hosts: string[];
  orgs: string[];
  needsYouOnly: boolean;
}

export const EMPTY_PLAN_FILTER: PlanFilterState = {
  leads: [],
  hosts: [],
  orgs: [],
  needsYouOnly: false,
};

export const DEFAULT_PLAN_FILTER: PlanFilterState = {
  leads: [PLAN_FILTER_ME],
  hosts: [],
  orgs: [],
  needsYouOnly: false,
};

export interface PlanLeadFacetOption {
  token: string;
  label: string;
  sublabel?: string;
  count: number;
  isMe?: boolean;
  unassigned?: boolean;
}

export interface PlanHostFacetOption {
  token: string;
  label: string;
  count: number;
  isSelf?: boolean;
  unassigned?: boolean;
}

export interface PlanOrgFacetOption {
  slug: string;
  label: string;
  count: number;
}

export interface PlanFilterFacets {
  leads: PlanLeadFacetOption[];
  hosts: PlanHostFacetOption[];
  orgs: PlanOrgFacetOption[];
  needsYouCount: number;
}

export interface PlanExtraFilterChip {
  key: string;
  axis: "lead" | "host" | "org" | "needsYou";
  token: string;
  label: string;
}

function cloneDefaultFilter(): PlanFilterState {
  return {
    leads: [...DEFAULT_PLAN_FILTER.leads],
    hosts: [...DEFAULT_PLAN_FILTER.hosts],
    orgs: [...DEFAULT_PLAN_FILTER.orgs],
    needsYouOnly: DEFAULT_PLAN_FILTER.needsYouOnly,
  };
}

function uniqueStringList(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of raw) {
    if (typeof item !== "string") continue;
    const trimmed = item.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

export function normalizePlanFilter(raw: unknown): PlanFilterState {
  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) {
    return cloneDefaultFilter();
  }
  const obj = raw as Record<string, unknown>;
  return {
    leads: uniqueStringList(obj.leads),
    hosts: uniqueStringList(obj.hosts),
    orgs: uniqueStringList(obj.orgs),
    needsYouOnly: Boolean(obj.needsYouOnly),
  };
}

export function loadPlanFilter(): PlanFilterState {
  try {
    const raw = localStorage.getItem(PLAN_FILTERS_STORAGE_KEY);
    if (raw === null) return cloneDefaultFilter();
    const parsed: unknown = JSON.parse(raw);
    return normalizePlanFilter(parsed);
  } catch {
    return cloneDefaultFilter();
  }
}

export function savePlanFilter(filter: PlanFilterState): void {
  try {
    localStorage.setItem(PLAN_FILTERS_STORAGE_KEY, JSON.stringify(normalizePlanFilter(filter)));
  } catch {
    // localStorage unavailable
  }
}

export function toggleFilterToken(list: readonly string[], token: string): string[] {
  return list.includes(token) ? list.filter((item) => item !== token) : [...list, token];
}

export function leadDisplayLabel(lead?: PlanLead | null): string {
  if (!lead) return "";
  return lead.name.trim() || lead.display_name?.trim() || lead.email?.trim() || "";
}

export function leadTokenFor(lead: PlanLead): string {
  return lead.id.trim() || lead.email?.trim().toLowerCase() || lead.name.trim();
}

export function effectivePlanHost(plan: PlanRow, localHost?: string): string {
  const owner = plan.owner_host?.trim();
  if (owner) return owner;
  if (plan.workspaces.length > 0 && localHost?.trim()) {
    return localHost.trim();
  }
  return "";
}

export function isPlanOnSelfHost(plan: PlanRow, localHost?: string): boolean {
  if (plan.workspaces.length > 0) return true;
  const eff = effectivePlanHost(plan, localHost);
  return Boolean(localHost?.trim() && eff.toLowerCase() === localHost.trim().toLowerCase());
}

export function matchesLeadFilter(plan: PlanRow, leadTokens: readonly string[]): boolean {
  if (leadTokens.length === 0) return true;
  if (!plan.lead) return leadTokens.includes(PLAN_FILTER_UNASSIGNED);
  if (plan.lead.is_me && leadTokens.includes(PLAN_FILTER_ME)) return true;
  const token = leadTokenFor(plan.lead);
  return token !== "" && leadTokens.includes(token);
}

export function matchesHostFilter(
  plan: PlanRow,
  hostTokens: readonly string[],
  localHost?: string,
): boolean {
  if (hostTokens.length === 0) return true;
  if (hostTokens.includes(PLAN_FILTER_SELF_HOST) && isPlanOnSelfHost(plan, localHost)) {
    return true;
  }
  const eff = effectivePlanHost(plan, localHost);
  if (!eff) return hostTokens.includes(PLAN_FILTER_UNASSIGNED);
  const effLower = eff.toLowerCase();
  return hostTokens.some(
    (t) =>
      t !== PLAN_FILTER_SELF_HOST &&
      t !== PLAN_FILTER_UNASSIGNED &&
      t.toLowerCase() === effLower,
  );
}

export function matchesOrgFilter(plan: PlanRow, orgTokens: readonly string[]): boolean {
  if (orgTokens.length === 0) return true;
  return Boolean(plan.org_slug && orgTokens.includes(plan.org_slug));
}

export function planNeedsYouCount(plan: PlanRow): number {
  return !plan.error && plan.counts ? plan.counts.needs_you : 0;
}

export function filterPlans(
  plans: readonly PlanRow[],
  filter: PlanFilterState,
  localHost?: string,
): PlanRow[] {
  return plans.filter(
    (plan) =>
      matchesLeadFilter(plan, filter.leads) &&
      matchesHostFilter(plan, filter.hosts, localHost) &&
      matchesOrgFilter(plan, filter.orgs) &&
      (!filter.needsYouOnly || planNeedsYouCount(plan) > 0),
  );
}

export function hasActivePlanFilters(filter: PlanFilterState): boolean {
  return (
    filter.leads.length > 0 ||
    filter.hosts.length > 0 ||
    filter.orgs.length > 0 ||
    filter.needsYouOnly
  );
}

export function hasExtraPlanFilters(filter: PlanFilterState): boolean {
  return (
    filter.leads.some((l) => l !== PLAN_FILTER_ME) ||
    filter.hosts.some((h) => h !== PLAN_FILTER_SELF_HOST) ||
    filter.orgs.length > 0 ||
    filter.needsYouOnly
  );
}

function deriveLeadFacets(plans: readonly PlanRow[]): PlanLeadFacetOption[] {
  let meCount = 0;
  let meSublabel = "";
  let unassignedCount = 0;
  const others = new Map<string, { label: string; sublabel?: string; count: number }>();

  for (const plan of plans) {
    if (!plan.lead) {
      unassignedCount++;
      continue;
    }
    const label = leadDisplayLabel(plan.lead);
    if (plan.lead.is_me) {
      meCount++;
      if (!meSublabel && label) meSublabel = label;
      continue;
    }
    const token = leadTokenFor(plan.lead);
    if (!token) continue;
    const prev = others.get(token);
    if (prev) {
      prev.count++;
    } else {
      others.set(token, {
        label: label || token,
        sublabel: plan.lead.display_name && plan.lead.name !== plan.lead.display_name ? plan.lead.display_name : undefined,
        count: 1,
      });
    }
  }

  const options: PlanLeadFacetOption[] = [
    {
      token: PLAN_FILTER_ME,
      label: "Me",
      ...(meSublabel ? { sublabel: meSublabel } : {}),
      count: meCount,
      isMe: true,
    },
  ];
  const sortedOthers = [...others.entries()].sort((a, b) =>
    a[1].label.localeCompare(b[1].label),
  );
  for (const [token, info] of sortedOthers) {
    options.push({ token, label: info.label, sublabel: info.sublabel, count: info.count });
  }
  if (unassignedCount > 0) {
    options.push({
      token: PLAN_FILTER_UNASSIGNED,
      label: "Unassigned",
      count: unassignedCount,
      unassigned: true,
    });
  }
  return options;
}

function deriveHostFacets(
  plans: readonly PlanRow[],
  localHost?: string,
  knownHosts?: readonly string[],
): PlanHostFacetOption[] {
  const normalizedLocal = localHost?.trim() || "";
  const localLower = normalizedLocal.toLowerCase();
  let selfCount = 0;
  let unassignedCount = 0;
  const hostCounts = new Map<string, { label: string; count: number }>();

  for (const host of knownHosts ?? []) {
    const trimmed = host.trim();
    const lower = trimmed.toLowerCase();
    if (!trimmed || (localLower && lower === localLower)) continue;
    if (!hostCounts.has(lower)) hostCounts.set(lower, { label: trimmed, count: 0 });
  }

  for (const plan of plans) {
    if (isPlanOnSelfHost(plan, normalizedLocal)) {
      selfCount++;
    }
    const eff = effectivePlanHost(plan, normalizedLocal);
    if (!eff) {
      unassignedCount++;
      continue;
    }
    const effLower = eff.toLowerCase();
    if (localLower && effLower === localLower) continue;
    const prev = hostCounts.get(effLower);
    if (prev) {
      prev.count++;
    } else {
      hostCounts.set(effLower, { label: eff, count: 1 });
    }
  }

  const options: PlanHostFacetOption[] = [
    {
      token: PLAN_FILTER_SELF_HOST,
      label: normalizedLocal || "This host",
      count: selfCount,
      isSelf: true,
    },
  ];
  const sortedHosts = [...hostCounts.values()].sort((a, b) => a.label.localeCompare(b.label));
  for (const entry of sortedHosts) {
    options.push({ token: entry.label, label: entry.label, count: entry.count });
  }
  if (unassignedCount > 0) {
    options.push({
      token: PLAN_FILTER_UNASSIGNED,
      label: "Unassigned",
      count: unassignedCount,
      unassigned: true,
    });
  }
  return options;
}

function deriveOrgFacets(plans: readonly PlanRow[]): PlanOrgFacetOption[] {
  const bySlug = new Map<string, { label: string; count: number }>();
  for (const plan of plans) {
    const slug = plan.org_slug?.trim();
    if (!slug) continue;
    const prev = bySlug.get(slug);
    if (prev) {
      prev.count++;
    } else {
      bySlug.set(slug, { label: plan.org_name?.trim() || slug, count: 1 });
    }
  }
  return [...bySlug.entries()]
    .sort((a, b) => a[0].localeCompare(b[0]))
    .map(([slug, info]) => ({ slug, label: info.label, count: info.count }));
}

export function derivePlanFilterFacets(
  plans: readonly PlanRow[],
  localHost?: string,
  knownHosts?: readonly string[],
): PlanFilterFacets {
  let needsYouCount = 0;
  for (const plan of plans) {
    if (planNeedsYouCount(plan) > 0) needsYouCount++;
  }
  return {
    leads: deriveLeadFacets(plans),
    hosts: deriveHostFacets(plans, localHost, knownHosts),
    orgs: deriveOrgFacets(plans),
    needsYouCount,
  };
}

export function deriveExtraFilterChips(
  filter: PlanFilterState,
  facets: PlanFilterFacets,
): PlanExtraFilterChip[] {
  const chips: PlanExtraFilterChip[] = [];
  for (const token of filter.leads) {
    if (token === PLAN_FILTER_ME) continue;
    const match = facets.leads.find((o) => o.token === token);
    chips.push({
      key: `lead:${token}`,
      axis: "lead",
      token,
      label: match?.label ?? (token === PLAN_FILTER_UNASSIGNED ? "Unassigned" : token),
    });
  }
  for (const token of filter.hosts) {
    if (token === PLAN_FILTER_SELF_HOST) continue;
    const match = facets.hosts.find((o) => o.token === token);
    chips.push({
      key: `host:${token}`,
      axis: "host",
      token,
      label: match?.label ?? (token === PLAN_FILTER_UNASSIGNED ? "No host" : token),
    });
  }
  for (const slug of filter.orgs) {
    const match = facets.orgs.find((o) => o.slug === slug);
    chips.push({
      key: `org:${slug}`,
      axis: "org",
      token: slug,
      label: match?.slug ?? slug,
    });
  }
  if (filter.needsYouOnly) {
    chips.push({
      key: "needsYou",
      axis: "needsYou",
      token: "needsYou",
      label: "Needs You",
    });
  }
  return chips;
}

export function removeExtraFilterChip(
  filter: PlanFilterState,
  chip: PlanExtraFilterChip,
): PlanFilterState {
  switch (chip.axis) {
    case "lead":
      return { ...filter, leads: filter.leads.filter((t) => t !== chip.token) };
    case "host":
      return { ...filter, hosts: filter.hosts.filter((t) => t !== chip.token) };
    case "org":
      return { ...filter, orgs: filter.orgs.filter((t) => t !== chip.token) };
    case "needsYou":
      return { ...filter, needsYouOnly: false };
  }
}

export function resolveShellHostSwatch(
  hostName: string,
  servers:
    | readonly { name: string; machine?: string; accentColor?: string; current?: boolean; active?: boolean }[]
    | null
    | undefined,
  preferSelf = false,
): string | null {
  if (!servers || servers.length === 0) return null;
  if (preferSelf) {
    const self = servers.find((s) => s.current) ?? servers.find((s) => s.active);
    const hex = normalizeHostHex(self?.accentColor);
    if (hex) return hex;
  }
  const target = hostName.trim().toLowerCase();
  if (!target) return null;
  const targetShort = target.split(".")[0] ?? target;
  const match = servers.find((s) => {
    const n = s.name.trim().toLowerCase();
    const m = s.machine?.trim().toLowerCase() ?? "";
    const nShort = n.split(".")[0] ?? n;
    const mShort = m.split(".")[0] ?? m;
    return n === target || m === target || nShort === targetShort || (mShort !== "" && mShort === targetShort);
  });
  return normalizeHostHex(match?.accentColor);
}

export function matchesSearchTokens(
  query: string,
  fields: readonly (string | null | undefined)[],
): boolean {
  const trimmed = query.trim().toLowerCase();
  if (!trimmed) return true;
  const tokens = trimmed.split(/\s+/).filter(Boolean);
  if (tokens.length === 0) return true;
  const lowerFields = fields
    .map((f) => (typeof f === "string" ? f.trim().toLowerCase() : ""))
    .filter(Boolean);
  return tokens.every((tok) => lowerFields.some((field) => field.includes(tok)));
}
