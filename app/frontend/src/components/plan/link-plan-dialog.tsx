import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  fetchDiscoverPlans,
  linkPlan,
  type PlanDiscoverRow,
} from "@/api/client";
import { INPUT_COARSE, INPUT_FOCUS } from "@/components/controls";
import { Dialog } from "@/components/dialog";
import { useOptionalToast } from "@/components/toast";
import { leadDisplayLabel, matchesSearchTokens } from "@/lib/plan-filters";

export type LinkPlanDialogProps = {
  open: boolean;
  onClose: () => void;
  multiOrg?: boolean;
};

export function LinkPlanDialog({ open, onClose, multiOrg }: LinkPlanDialogProps) {
  if (!open) return null;
  return <LinkPlanDialogBody onClose={onClose} multiOrg={multiOrg} />;
}

function LinkPlanRow({
  project,
  showOrgBadge,
  isHighlighted,
  isInFlight,
  disabled,
  onHighlight,
  onSelect,
}: {
  project: PlanDiscoverRow;
  showOrgBadge: boolean;
  isHighlighted: boolean;
  isInFlight: boolean;
  disabled: boolean;
  onHighlight: () => void;
  onSelect: () => void;
}) {
  return (
    <button
      type="button"
      role="option"
      aria-selected={isHighlighted}
      disabled={disabled}
      data-testid={`link-plan-row-${project.slug_id}`}
      onMouseEnter={onHighlight}
      onClick={onSelect}
      className={`flex w-full items-center justify-between gap-2 rounded border px-2.5 py-1.5 text-left transition-colors min-h-[36px] coarse:min-h-[44px] ${
        project.linked
          ? "border-border/60 bg-bg-inset/60 text-text-secondary cursor-default"
          : isHighlighted
            ? "border-accent-green/60 bg-bg-chrome-raised text-text-primary cursor-pointer"
            : "border-border bg-bg-card/40 text-text-primary hover:border-accent-green/60 hover:bg-bg-chrome-raised cursor-pointer"
      } ${isInFlight ? "opacity-60" : ""}`}
    >
      <div className="min-w-0 flex-1 flex flex-col gap-0.5">
        <div className="flex items-center gap-1.5 min-w-0">
          <span className="truncate text-xs font-medium text-text-primary">
            {project.name}
          </span>
          {showOrgBadge && project.org_slug && (
            <span
              data-testid={`link-plan-org-${project.slug_id}`}
              className="shrink-0 rounded border border-border/80 bg-bg-inset px-1 py-px text-[9.5px] leading-tight text-text-secondary"
            >
              {project.org_slug}
            </span>
          )}
        </div>
        <div className="flex items-center gap-1.5 text-[10px] text-text-secondary truncate">
          <span>{project.state}</span>
          <span>·</span>
          <span>{project.slug_id}</span>
          {leadDisplayLabel(project.lead) && (
            <>
              <span>·</span>
              <span data-testid={`link-plan-lead-${project.slug_id}`} className="truncate">
                lead: {leadDisplayLabel(project.lead)}
              </span>
            </>
          )}
          {project.bound_workspaces && project.bound_workspaces.length > 0 && (
            <>
              <span>·</span>
              <span className="truncate">
                bound: {project.bound_workspaces.join(", ")}
              </span>
            </>
          )}
        </div>
      </div>

      <span className="shrink-0 text-[11px] font-medium">
        {project.linked ? (
          <span
            data-testid={`link-plan-linked-${project.slug_id}`}
            className="inline-flex items-center gap-1 rounded border border-accent-green/40 bg-accent-green/10 px-1.5 py-0.5 text-[10px] text-accent-green"
          >
            Linked ✓
          </span>
        ) : isInFlight ? (
          <span className="text-[10px] text-text-secondary">Linking…</span>
        ) : (
          <span className="rounded border border-border bg-bg-inset px-1.5 py-0.5 text-[10px] text-text-primary">
            + Link
          </span>
        )}
      </span>
    </button>
  );
}

function LinkPlanDialogBody({
  onClose,
  multiOrg,
}: {
  onClose: () => void;
  multiOrg?: boolean;
}) {
  const toast = useOptionalToast();
  const [loading, setLoading] = useState(true);
  const [configured, setConfigured] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [projects, setProjects] = useState<PlanDiscoverRow[]>([]);
  const [query, setQuery] = useState("");
  const [mineOnly, setMineOnly] = useState(false);
  const [selectedOrg, setSelectedOrg] = useState<string | null>(null);
  const [activeIndex, setActiveIndex] = useState(0);
  const [linkingKey, setLinkingKey] = useState<string | null>(null);
  const mountedRef = useRef(true);
  const loadSeqRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const load = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    setLoading(true);
    setError(null);
    try {
      const res = await fetchDiscoverPlans();
      if (!mountedRef.current || seq !== loadSeqRef.current) return;
      setConfigured(res.configured);
      setProjects(res.projects);
    } catch (err: unknown) {
      if (!mountedRef.current || seq !== loadSeqRef.current) return;
      setError(
        err instanceof Error && err.message ? err.message : "Failed to load Linear projects",
      );
    } finally {
      if (mountedRef.current && seq === loadSeqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const orgSlugs = useMemo(() => {
    const orgs = new Set<string>();
    for (const p of projects) {
      if (p.org_slug) orgs.add(p.org_slug);
    }
    return [...orgs].sort((a, b) => a.localeCompare(b));
  }, [projects]);

  const showOrgBadges = Boolean(multiOrg) || orgSlugs.length > 1;
  const hasLeadMetadata = useMemo(() => projects.some((p) => p.lead != null), [projects]);

  const filtered = useMemo(() => {
    return projects.filter((p) => {
      if (mineOnly && !p.lead?.is_me) return false;
      if (selectedOrg && p.org_slug !== selectedOrg) return false;
      return matchesSearchTokens(query, [
        p.name,
        p.slug_id,
        p.org_slug,
        p.org_name,
        p.lead?.name,
        p.lead?.display_name,
        p.lead?.email,
      ]);
    });
  }, [projects, query, mineOnly, selectedOrg]);

  const clampedIndex =
    filtered.length > 0 ? Math.min(Math.max(activeIndex, 0), filtered.length - 1) : 0;

  const handleLink = useCallback(
    async (project: PlanDiscoverRow) => {
      if (project.linked || linkingKey !== null) return;
      const key = `${project.org_slug ?? ""}:${project.slug_id}`;
      setLinkingKey(key);
      try {
        const res = await linkPlan(
          project.slug_id,
          project.org_slug ? { account: project.org_slug } : undefined,
        );
        if (!mountedRef.current) return;
        setProjects((prev) =>
          prev.map((p) =>
            p.slug_id === project.slug_id &&
            (p.org_slug ?? "") === (project.org_slug ?? "")
              ? { ...p, linked: true }
              : p,
          ),
        );
        toast?.addToast(`Linked ${res.name || project.name || project.slug_id}`, "info");
      } catch (err: unknown) {
        if (!mountedRef.current) return;
        toast?.addToast(
          err instanceof Error && err.message ? err.message : "Failed to link Linear project",
          "error",
        );
      } finally {
        if (mountedRef.current) {
          setLinkingKey(null);
        }
      }
    },
    [linkingKey, toast],
  );

  const handleInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      if (filtered.length === 0) return;
      e.preventDefault();
      setActiveIndex((clampedIndex + 1) % filtered.length);
    } else if (e.key === "ArrowUp") {
      if (filtered.length === 0) return;
      e.preventDefault();
      setActiveIndex((clampedIndex - 1 + filtered.length) % filtered.length);
    } else if (e.key === "Enter") {
      const target = filtered[clampedIndex];
      if (!target || target.linked || linkingKey !== null) return;
      e.preventDefault();
      void handleLink(target);
    }
  };

  return (
    <Dialog
      title="Link Linear project"
      onClose={onClose}
      size="sheet"
      headerEnd={
        <span className="ml-auto font-mono text-[10px] text-text-secondary">
          adds &ldquo;plan&rdquo; label
        </span>
      }
    >
      <div data-testid="link-plan-dialog" className="flex flex-col gap-2 font-mono">
        <div className="flex items-center gap-1.5">
          <input
            type="text"
            autoFocus
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActiveIndex(0);
            }}
            onKeyDown={handleInputKeyDown}
            placeholder="Filter Linear projects by name, slug, org, or lead…"
            aria-label="Filter Linear projects"
            data-testid="link-plan-search-input"
            className={`w-full rounded border border-border bg-bg-inset px-2.5 py-1.5 text-xs text-text-primary placeholder:text-text-secondary ${INPUT_COARSE} ${INPUT_FOCUS}`}
          />
        </div>

        {!loading && !error && configured && (hasLeadMetadata || orgSlugs.length > 1) && (
          <div
            data-testid="link-plan-quick-filters"
            className="flex flex-wrap items-center gap-1"
          >
            {hasLeadMetadata && (
              <button
                type="button"
                data-testid="link-plan-filter-mine"
                aria-pressed={mineOnly}
                onClick={() => {
                  setMineOnly((prev) => !prev);
                  setActiveIndex(0);
                }}
                className={`rounded border px-1.5 py-0.5 text-[10px] transition-colors cursor-pointer min-h-[22px] coarse:min-h-[32px] ${
                  mineOnly
                    ? "border-accent-green/60 bg-accent-green/12 text-accent-green font-medium"
                    : "border-border bg-bg-inset text-text-secondary hover:text-text-primary"
                }`}
              >
                Mine
              </button>
            )}
            {orgSlugs.length > 1 &&
              orgSlugs.map((slug) => {
                const active = selectedOrg === slug;
                return (
                  <button
                    key={slug}
                    type="button"
                    data-testid={`link-plan-filter-org-${slug}`}
                    aria-pressed={active}
                    onClick={() => {
                      setSelectedOrg((prev) => (prev === slug ? null : slug));
                      setActiveIndex(0);
                    }}
                    className={`rounded border px-1.5 py-0.5 text-[10px] transition-colors cursor-pointer min-h-[22px] coarse:min-h-[32px] ${
                      active
                        ? "border-accent-green/60 bg-accent-green/12 text-accent-green font-medium"
                        : "border-border bg-bg-inset text-text-secondary hover:text-text-primary"
                    }`}
                  >
                    {slug}
                  </button>
                );
              })}
          </div>
        )}

        <div
          role="listbox"
          aria-label="Linear projects"
          className="flex max-h-[320px] flex-col gap-1 overflow-y-auto pr-0.5"
        >
          {loading && (
            <div
              data-testid="link-plan-loading"
              className="py-4 text-center text-xs text-text-secondary"
            >
              Loading Linear projects…
            </div>
          )}

          {!loading && error && (
            <div
              data-testid="link-plan-error"
              className="flex items-center justify-between gap-2 rounded border border-signal-red/40 bg-signal-red/10 px-2.5 py-2 text-xs text-signal-red"
            >
              <span className="min-w-0 truncate">{error}</span>
              <button
                type="button"
                onClick={() => void load()}
                className="shrink-0 rounded border border-border bg-bg-card px-2 py-0.5 text-[11px] text-text-primary hover:border-accent-green/60 cursor-pointer min-h-[24px] coarse:min-h-[36px]"
              >
                Retry
              </button>
            </div>
          )}

          {!loading && !error && !configured && (
            <div
              data-testid="link-plan-unconfigured"
              className="py-4 text-center text-xs text-text-secondary"
            >
              Linear is not configured. Connect a Linear account in Settings.
            </div>
          )}

          {!loading && !error && configured && filtered.length === 0 && (
            <div
              data-testid="link-plan-empty"
              className="py-4 text-center text-xs text-text-secondary"
            >
              {query.trim()
                ? `No Linear projects match "${query.trim()}"`
                : "No active Linear projects found"}
            </div>
          )}

          {!loading &&
            !error &&
            configured &&
            filtered.map((project, idx) => {
              const rowKey = `${project.org_slug ?? ""}:${project.slug_id}`;
              return (
                <LinkPlanRow
                  key={rowKey}
                  project={project}
                  showOrgBadge={showOrgBadges}
                  isHighlighted={idx === clampedIndex}
                  isInFlight={linkingKey === rowKey}
                  disabled={project.linked || linkingKey !== null}
                  onHighlight={() => setActiveIndex(idx)}
                  onSelect={() => void handleLink(project)}
                />
              );
            })}
        </div>

        <div className="flex items-center justify-between pt-1 border-t border-border/60 text-[10px] text-text-secondary">
          <span>↑↓ navigate · Enter link · Esc close</span>
          <button
            type="button"
            data-testid="link-plan-close-btn"
            onClick={onClose}
            className="rounded border border-border bg-bg-card px-2 py-1 text-[11px] text-text-primary hover:border-text-secondary cursor-pointer min-h-[24px] coarse:min-h-[36px]"
          >
            Done
          </button>
        </div>
      </div>
    </Dialog>
  );
}
