import { useRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import {
  DEFAULT_PLAN_FILTER,
  PLAN_FILTER_ME,
  PLAN_FILTER_SELF_HOST,
  PLAN_FILTER_UNASSIGNED,
  derivePlanFilterFacets,
} from "@/lib/plan-filters";
import type { PlanRow } from "@/api/client";
import { PlanFilterPopover } from "./plan-filter-popover";

const samplePlans: PlanRow[] = [
  {
    slug_id: "p1",
    name: "My Plan",
    org_slug: "shllai",
    org_name: "shll.ai",
    workspaces: ["work"],
    owner_host: "aws-01",
    lead: { id: "u-me", name: "Sahil", display_name: "sahil", is_me: true },
    counts: { needs_you: 1, ai_ready: 0, running: 0, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 0, done: 0 },
  },
  {
    slug_id: "p2",
    name: "Priya Plan",
    org_slug: "acme",
    org_name: "Acme",
    workspaces: [],
    owner_host: "aws-02",
    lead: { id: "u-priya", name: "Priya", display_name: "priya", is_me: false },
    counts: { needs_you: 0, ai_ready: 1, running: 0, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 0, done: 0 },
  },
  {
    slug_id: "p3",
    name: "Unassigned Plan",
    org_slug: "acme",
    org_name: "Acme",
    workspaces: [],
  },
];

afterEach(() => {
  cleanup();
});

function Harness({
  open = true,
  filter = DEFAULT_PLAN_FILTER,
  onChange = vi.fn(),
  onClear = vi.fn(),
  onClose = vi.fn(),
}: {
  open?: boolean;
  filter?: typeof DEFAULT_PLAN_FILTER;
  onChange?: (next: typeof DEFAULT_PLAN_FILTER) => void;
  onClear?: () => void;
  onClose?: () => void;
}) {
  const anchorRef = useRef<HTMLButtonElement | null>(null);
  const facets = derivePlanFilterFacets(samplePlans, "aws-01", ["aws-01", "aws-02"]);
  return (
    <div>
      <button ref={anchorRef} type="button" data-testid="anchor-btn">
        Filter
      </button>
      <div data-testid="outside">outside</div>
      <PlanFilterPopover
        open={open}
        anchorRef={anchorRef}
        filter={filter}
        facets={facets}
        onChange={onChange}
        onClear={onClear}
        onClose={onClose}
      />
    </div>
  );
}

describe("PlanFilterPopover", () => {
  it("renders Lead, Host, multi-org Org, and Needs You facets and toggles values", () => {
    const onChange = vi.fn();
    const onClear = vi.fn();
    const onClose = vi.fn();
    render(<Harness onChange={onChange} onClear={onClear} onClose={onClose} />);

    expect(screen.getByTestId(`plan-filter-lead-${PLAN_FILTER_ME}`)).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("plan-filter-lead-u-priya")).toHaveAttribute("aria-checked", "false");
    expect(screen.getByTestId(`plan-filter-lead-${PLAN_FILTER_UNASSIGNED}`)).toBeInTheDocument();
    expect(screen.getByTestId(`plan-filter-host-${PLAN_FILTER_SELF_HOST}`)).toHaveTextContent("aws-01 (this host)");
    expect(screen.getByTestId("plan-filter-host-aws-02")).toBeInTheDocument();
    expect(screen.getByTestId("plan-filter-org-shllai")).toBeInTheDocument();
    expect(screen.getByTestId("plan-filter-org-acme")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("plan-filter-lead-u-priya"));
    expect(onChange).toHaveBeenCalledWith({
      ...DEFAULT_PLAN_FILTER,
      leads: [PLAN_FILTER_ME, "u-priya"],
    });

    fireEvent.click(screen.getByTestId("plan-filter-host-aws-02"));
    expect(onChange).toHaveBeenCalledWith({
      ...DEFAULT_PLAN_FILTER,
      hosts: ["aws-02"],
    });

    fireEvent.click(screen.getByTestId("plan-filter-needs-you"));
    expect(onChange).toHaveBeenCalledWith({
      ...DEFAULT_PLAN_FILTER,
      needsYouOnly: true,
    });

    fireEvent.click(screen.getByTestId("plan-filter-show-all"));
    expect(onClear).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("closes on Escape and outside pointerdown, and stays closed when open=false", () => {
    const onClose = vi.fn();
    const { rerender } = render(<Harness onClose={onClose} />);

    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);

    fireEvent.pointerDown(screen.getByTestId("outside"));
    expect(onClose).toHaveBeenCalledTimes(2);

    rerender(<Harness open={false} onClose={onClose} />);
    expect(screen.queryByTestId("plan-filter-popover")).not.toBeInTheDocument();
  });
});
