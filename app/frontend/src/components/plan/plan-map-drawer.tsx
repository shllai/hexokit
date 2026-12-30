import type { PlanProjectPolicy } from "@/api/client";
import { Markdown } from "@/components/plan-clear-queue/markdown";

interface ParsedSection {
  heading: string;
  body: string;
}

function splitMarkdownSections(content: string): ParsedSection[] {
  const lines = content.split("\n");
  const sections: ParsedSection[] = [];
  let currentHeading = "Overview";
  let buf: string[] = [];

  for (const line of lines) {
    const m = /^##\s+(.+?)\s*$/.exec(line);
    if (m) {
      if (buf.join("\n").trim()) {
        sections.push({ heading: currentHeading, body: buf.join("\n").trim() });
      }
      currentHeading = m[1];
      buf = [];
    } else {
      buf.push(line);
    }
  }
  if (buf.join("\n").trim()) {
    sections.push({ heading: currentHeading, body: buf.join("\n").trim() });
  }
  return sections;
}

export function PlanMapDrawer({
  open,
  content,
  policy,
  openReviewPRs,
}: {
  open: boolean;
  content?: string;
  policy?: PlanProjectPolicy;
  openReviewPRs: number;
}) {
  if (!open) return null;

  const sections = content ? splitMarkdownSections(content) : [];
  const nonPolicySections = sections.filter(
    (s) => !/^policy$/i.test(s.heading) && !/^defaults$/i.test(s.heading),
  );

  return (
    <section
      aria-label="Project Map"
      data-testid="plan-map-drawer"
      className="border-b border-border bg-bg-card px-4 py-3 text-xs"
    >
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
        {nonPolicySections.length > 0 ? (
          nonPolicySections.map((sec) => (
            <div key={sec.heading} className="min-w-0">
              <h3 className="mb-1.5 font-mono text-[10.5px] font-bold uppercase tracking-wider text-accent-green">
                ## {sec.heading}
              </h3>
              <div className="text-text-secondary">
                <Markdown source={sec.body} />
              </div>
            </div>
          ))
        ) : (
          <div className="min-w-0">
            <h3 className="mb-1.5 font-mono text-[10.5px] font-bold uppercase tracking-wider text-accent-green">
              ## Overview
            </h3>
            <p className="text-text-secondary">No Project.content map recorded in Linear yet.</p>
          </div>
        )}

        <div className="min-w-0">
          <h3 className="mb-1.5 font-mono text-[10.5px] font-bold uppercase tracking-wider text-accent-green">
            ## Policy (Live)
          </h3>
          {policy ? (
            <ul className="space-y-1 font-mono text-[11px] text-text-secondary">
              <li>
                <code>authority: {policy.authority}</code>
              </li>
              <li>
                <code>merge_mode: {policy.merge_mode}</code>
              </li>
              <li>
                <code>
                  review_cap: {policy.review_cap} ({openReviewPRs}/{policy.review_cap} open)
                </code>
              </li>
              {policy.default_repo && (
                <li>
                  <code>default_repo: {policy.default_repo}</code>
                </li>
              )}
              {policy.owner_host && (
                <li>
                  <code>owner_host: {policy.owner_host}</code>
                </li>
              )}
              {policy.base_branch && (
                <li>
                  <code>base_branch: {policy.base_branch}</code>
                </li>
              )}
            </ul>
          ) : (
            <p className="text-text-secondary">Default policy active</p>
          )}
        </div>
      </div>
    </section>
  );
}
