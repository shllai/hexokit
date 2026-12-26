import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { answerPlanIssue, chartPlanIssue, movePlanIssue, type BlockerCard, type PlanDetail } from "@/api/client";
import type { PlanQueueState } from "@/contexts/plan-context";
import ClearQueueDrawer from "./drawer";
import { useSweep } from "./use-sweep";

const mockNavigate = vi.fn();
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => mockNavigate }));
vi.mock("@/api/client", () => ({
  answerPlanIssue: vi.fn(),
  movePlanIssue: vi.fn(),
  chartPlanIssue: vi.fn(),
}));

function card(key: string, over: Partial<BlockerCard> = {}): BlockerCard {
  return {
    key,
    title: `${key} title`,
    url: `https://linear.app/x/${key}`,
    kind: "decision",
    type: "decision",
    unlock_count: 2,
    reason: "",
    question: `${key} title`,
    options: [
      { label: "Ship both", detail: "", recommended: true, source: key },
      { label: "Sidebar only", detail: "", recommended: false, source: key },
    ],
    upstream: [],
    actions: ["answer", "chart"],
    ...over,
  };
}

const stuck = card("X-3", { type: "stuck_agent", options: [], actions: ["retry", "cancel", "chart"] });

function detail(cards: BlockerCard[]): PlanDetail {
  return {
    project: { slug_id: "abc", name: "Plan Machine", url: "" },
    workspaces: ["p2p"],
    issues: [],
    clear_queue: cards,
    hitl_quiescent: false,
    plan_complete: false,
  };
}

const counts = { needs_you: 0, ai_ready: 0, running: 2, in_review: 0, waiting_capacity: 0, blocked: 3, backlog: 0, done: 0 };
const closeQueue = vi.fn();

function Harness({ data }: { data: PlanDetail }) {
  const row = { slug_id: "abc", workspaces: ["p2p"], counts };
  const sweep = useSweep({ row, detail: data, server: "p2p", isOpen: true, currentSession: "work" });
  const plan: PlanQueueState = {
    row,
    unknownReason: null,
    detail: data,
    detailError: null,
    refetch: vi.fn(),
    server: "p2p",
    isOpen: true,
    openQueue: vi.fn(),
    closeQueue,
    sweep,
  };
  return <ClearQueueDrawer plan={plan} sweep={sweep} />;
}

const mount = (...cards: BlockerCard[]) => render(<Harness data={detail(cards)} />);
const heading = () => screen.getByRole("heading", { level: 3 }).textContent;
const press = (key: string, init: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { key, ...init });
const woke = (loop = true) => ({ woke: [{ workspace: "p2p", loop }], unreadable: [] });

beforeEach(() => {
  vi.mocked(answerPlanIssue).mockResolvedValue(woke());
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("ClearQueueDrawer", () => {
  it("answers with the keyboard and advances before the write lands", async () => {
    vi.mocked(answerPlanIssue).mockReturnValue(new Promise(() => {}));
    mount(card("X-1"), card("X-2"));
    expect(screen.getByText("1 of 2")).toBeTruthy();
    press("2");
    press("Enter", { ctrlKey: true });
    expect(answerPlanIssue).toHaveBeenCalledWith("abc", "X-1", {
      result: "- **Outcome:** Sidebar only",
      gist: "Sidebar only",
    });
    expect(heading()).toBe("X-2 X-2 title");
    expect(screen.getByText("2 of 2")).toBeTruthy();
  });

  it("brings a failed save back with its error and typed text", async () => {
    vi.mocked(answerPlanIssue).mockRejectedValue(new Error("Linear is down"));
    mount(card("X-1"), card("X-2"));
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "because" } });
    fireEvent.click(screen.getByRole("button", { name: "Save & Next" }));
    expect((await screen.findByRole("alert")).textContent).toContain("Linear is down");
    expect(heading()).toBe("X-1 X-1 title");
    expect(screen.getByRole<HTMLTextAreaElement>("textbox").value).toBe("because");
  });

  it("keeps letters in the text box", () => {
    mount(card("X-1"), card("X-2"));
    screen.getByRole("textbox").focus();
    press("s");
    expect(heading()).toBe("X-1 X-1 title");
    screen.getByRole("button", { name: "Skip" }).focus();
    press("s");
    expect(heading()).toBe("X-2 X-2 title");
  });

  it("confirms before canceling and offers retry only on a stuck agent", async () => {
    vi.mocked(movePlanIssue).mockResolvedValue(woke());
    mount(stuck);
    expect(screen.queryByRole("button", { name: "Save & Next" })).toBeNull();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Cancel issue…" }));
    expect(movePlanIssue).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Cancel issue" }));
    await waitFor(() => expect(movePlanIssue).toHaveBeenCalledWith("abc", "X-3", "Canceled"));
    expect(await screen.findByText("Nothing needs you")).toBeTruthy();
    expect(screen.getByText("2 running · 3 blocked")).toBeTruthy();
  });

  it("charts in the current session and follows the new tab", async () => {
    vi.mocked(chartPlanIssue).mockResolvedValue({ server: "p2p", session: "work", window_id: "@7", created: true });
    mount(card("X-1"));
    await act(async () => void press("c"));
    expect(chartPlanIssue).toHaveBeenCalledWith("abc", "X-1", { server: "p2p", session: "work" });
    expect(mockNavigate).toHaveBeenCalledWith({
      to: "/$server/$window",
      params: { server: "p2p", window: "@7" },
      search: {},
    });
  });

  it("says once that a woken workspace has no loop", async () => {
    vi.mocked(answerPlanIssue).mockResolvedValue(woke(false));
    mount(card("X-1"), card("X-2"));
    fireEvent.click(screen.getByRole("button", { name: "Save & Next" }));
    expect((await screen.findByRole("status")).textContent).toContain("p2p has no running loop");
  });

  it("renders Linear text without raw HTML or images", () => {
    mount(
      card("X-1", { question: '<img src="x" onerror="alert(1)"> [docs](https://example.com) ![i](https://e.com/i.png)' }),
    );
    const dialog = screen.getByRole("dialog");
    expect(dialog.querySelector("img")).toBeNull();
    expect(screen.getByRole("link", { name: "docs" }).getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("closes on Escape", () => {
    mount(card("X-1"));
    press("Escape");
    expect(closeQueue).toHaveBeenCalled();
  });
});
