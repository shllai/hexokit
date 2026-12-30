import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { PlanDiscoverResponse, PlanLinkResponse } from "@/api/client";
import { ToastProvider } from "@/components/toast";
import { LinkPlanDialog } from "./link-plan-dialog";

const mockFetchDiscoverPlans = vi.fn<() => Promise<PlanDiscoverResponse>>();
const mockLinkPlan = vi.fn<(slug: string, opts?: { account?: string }) => Promise<PlanLinkResponse>>();

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    fetchDiscoverPlans: () => mockFetchDiscoverPlans(),
    linkPlan: (slug: string, opts?: { account?: string }) => mockLinkPlan(slug, opts),
  };
});

beforeEach(() => {
  mockFetchDiscoverPlans.mockReset();
  mockLinkPlan.mockReset();
});

afterEach(() => {
  cleanup();
});

function renderDialog(open = true, onClose = vi.fn()) {
  return {
    onClose,
    ...render(
      <ToastProvider>
        <LinkPlanDialog open={open} onClose={onClose} />
      </ToastProvider>,
    ),
  };
}

describe("LinkPlanDialog", () => {
  it("does not fetch when closed", () => {
    renderDialog(false);
    expect(mockFetchDiscoverPlans).not.toHaveBeenCalled();
    expect(screen.queryByTestId("link-plan-dialog")).not.toBeInTheDocument();
  });

  it("loads projects, renders multi-org badges, filters by search, and links in place with toast", async () => {
    mockFetchDiscoverPlans.mockResolvedValue({
      configured: true,
      projects: [
        {
          slug_id: "aaaa1111aaaa",
          name: "Already Linked",
          state: "started",
          url: "https://linear.app/shllai/project/linked-aaaa1111aaaa",
          org_slug: "shllai",
          org_name: "shll.ai",
          updated_at: "2026-12-30T10:00:00Z",
          linked: true,
        },
        {
          slug_id: "bbbb2222bbbb",
          name: "Alpha Plan",
          state: "planned",
          url: "https://linear.app/acme/project/alpha-bbbb2222bbbb",
          org_slug: "acme",
          org_name: "Acme Corp",
          updated_at: "2026-12-30T09:00:00Z",
          linked: false,
          bound_workspaces: ["ws-alpha"],
        },
      ],
    });
    mockLinkPlan.mockResolvedValue({
      slug_id: "bbbb2222bbbb",
      name: "Alpha Plan",
      org_slug: "acme",
      label: "plan",
      linked: true,
      changed: true,
    });

    const { onClose } = renderDialog(true);
    await waitFor(() => expect(screen.getByTestId("link-plan-row-aaaa1111aaaa")).toBeInTheDocument());

    expect(screen.getByTestId("link-plan-org-aaaa1111aaaa")).toHaveTextContent("shllai");
    expect(screen.getByTestId("link-plan-org-bbbb2222bbbb")).toHaveTextContent("acme");
    expect(screen.getByTestId("link-plan-linked-aaaa1111aaaa")).toHaveTextContent("Linked");
    expect(screen.getByTestId("link-plan-row-aaaa1111aaaa")).toBeDisabled();
    expect(screen.getByTestId("link-plan-row-bbbb2222bbbb")).toHaveTextContent("bound: ws-alpha");

    // Filter by query -> narrows to Alpha Plan.
    const input = screen.getByTestId("link-plan-search-input");
    fireEvent.change(input, { target: { value: "alpha" } });
    expect(screen.queryByTestId("link-plan-row-aaaa1111aaaa")).not.toBeInTheDocument();
    expect(screen.getByTestId("link-plan-row-bbbb2222bbbb")).toBeInTheDocument();

    // Press Enter to link the highlighted Alpha Plan row.
    await act(async () => {
      fireEvent.keyDown(input, { key: "Enter" });
    });

    await waitFor(() =>
      expect(mockLinkPlan).toHaveBeenCalledWith("bbbb2222bbbb", { account: "acme" }),
    );
    expect(screen.getByTestId("link-plan-linked-bbbb2222bbbb")).toHaveTextContent("Linked");
    expect(screen.getByText("Linked Alpha Plan")).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();

    // Escape closes the dialog.
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("supports ArrowUp/ArrowDown keyboard selection and handles fetch errors + retry", async () => {
    mockFetchDiscoverPlans
      .mockRejectedValueOnce(new Error("Linear unreachable"))
      .mockResolvedValueOnce({
        configured: true,
        projects: [
          {
            slug_id: "111122223333",
            name: "First Project",
            state: "started",
            url: "https://linear.app/shllai/project/first-111122223333",
            updated_at: "2026-12-30T10:00:00Z",
            linked: false,
          },
          {
            slug_id: "444455556666",
            name: "Second Project",
            state: "started",
            url: "https://linear.app/shllai/project/second-444455556666",
            updated_at: "2026-12-30T09:00:00Z",
            linked: false,
          },
        ],
      });
    mockLinkPlan.mockResolvedValue({
      slug_id: "444455556666",
      name: "Second Project",
      label: "plan",
      linked: true,
      changed: true,
    });

    renderDialog(true);
    await waitFor(() => expect(screen.getByTestId("link-plan-error")).toHaveTextContent("Linear unreachable"));

    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    });
    await waitFor(() => expect(screen.getByTestId("link-plan-row-111122223333")).toBeInTheDocument());

    const input = screen.getByTestId("link-plan-search-input");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(screen.getByTestId("link-plan-row-444455556666")).toHaveAttribute("aria-selected", "true");

    await act(async () => {
      fireEvent.keyDown(input, { key: "Enter" });
    });
    await waitFor(() => expect(mockLinkPlan).toHaveBeenCalledWith("444455556666", undefined));
  });

  it("renders unconfigured state cleanly", async () => {
    mockFetchDiscoverPlans.mockResolvedValue({ configured: false, projects: [] });
    renderDialog(true);
    await waitFor(() =>
      expect(screen.getByTestId("link-plan-unconfigured")).toBeInTheDocument(),
    );
  });

  it("supports tokenized search, Mine and org quick-filter chips, and lead subtitles", async () => {
    mockFetchDiscoverPlans.mockResolvedValue({
      configured: true,
      projects: [
        {
          slug_id: "51817d4c0aaf",
          name: "Grid · Discussion backlog",
          state: "started",
          url: "https://linear.app/shllai/project/grid-51817d4c0aaf",
          org_slug: "shllai",
          org_name: "shll.ai",
          lead: { id: "u-me", name: "Sahil", display_name: "sahil", is_me: true },
          updated_at: "2026-12-30T10:00:00Z",
          linked: false,
        },
        {
          slug_id: "777788889999",
          name: "Acme Infra",
          state: "planned",
          url: "https://linear.app/acme/project/infra-777788889999",
          org_slug: "acme",
          org_name: "Acme Corp",
          lead: { id: "u-priya", name: "Priya", display_name: "priya", is_me: false },
          updated_at: "2026-12-30T09:00:00Z",
          linked: false,
        },
      ],
    });

    renderDialog(true);
    await waitFor(() => expect(screen.getByTestId("link-plan-row-51817d4c0aaf")).toBeInTheDocument());

    // Lead subtitles render on rows.
    expect(screen.getByTestId("link-plan-lead-51817d4c0aaf")).toHaveTextContent("lead: Sahil");
    expect(screen.getByTestId("link-plan-lead-777788889999")).toHaveTextContent("lead: Priya");

    // Tokenized search "grid discussion" matches "Grid · Discussion backlog".
    const input = screen.getByTestId("link-plan-search-input");
    fireEvent.change(input, { target: { value: "grid discussion" } });
    expect(screen.getByTestId("link-plan-row-51817d4c0aaf")).toBeInTheDocument();
    expect(screen.queryByTestId("link-plan-row-777788889999")).not.toBeInTheDocument();

    // Clear search and test Mine + org quick-filter chips.
    fireEvent.change(input, { target: { value: "" } });
    expect(screen.getByTestId("link-plan-row-777788889999")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("link-plan-filter-mine"));
    expect(screen.getByTestId("link-plan-row-51817d4c0aaf")).toBeInTheDocument();
    expect(screen.queryByTestId("link-plan-row-777788889999")).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId("link-plan-filter-mine"));
    fireEvent.click(screen.getByTestId("link-plan-filter-org-acme"));
    expect(screen.queryByTestId("link-plan-row-51817d4c0aaf")).not.toBeInTheDocument();
    expect(screen.getByTestId("link-plan-row-777788889999")).toBeInTheDocument();
  });
});
