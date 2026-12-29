import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import {
  answerPlanIssue,
  chartPlanIssue,
  movePlanIssue,
  rejectPlanIssue,
  type BlockerCard,
  type PlanDetail,
} from "@/api/client";
import type { PlanQueueState } from "@/contexts/plan-context";
import { _resetForTests as resetOverlayPresence, count as overlayCount } from "@/lib/overlay-presence";
import { QUAKE_TERMINAL_EVENT, type QuakeTerminalRequest } from "@/lib/quake-terminal";
import ClearQueueDrawer from "./drawer";
import { ARM_MS, useSweep, type SweepController } from "./use-sweep";

const mockNavigate = vi.fn();
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => mockNavigate }));
const addToast = vi.fn();
vi.mock("@/components/toast", () => ({ useOptionalToast: () => ({ addToast }) }));
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  answerPlanIssue: vi.fn(),
  rejectPlanIssue: vi.fn(),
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

function detail(cards: BlockerCard[], over: Partial<PlanDetail> = {}): PlanDetail {
  return {
    project: {
      slug_id: "abc",
      name: "Plan Machine",
      url: "",
      policy: { authority: "build", merge_mode: "merge-auto", review_cap: 2, default_repo: "hexokit" },
    },
    workspaces: ["p2p"],
    issues: [],
    clear_queue: cards,
    hitl_quiescent: false,
    plan_complete: false,
    ...over,
  };
}

const counts = { needs_you: 0, ai_ready: 0, running: 2, in_review: 0, waiting_capacity: 0, blocked: 3, backlog: 0, done: 0 };
const closeQueue = vi.fn();

let controller: SweepController;

function Harness({
  data,
  slug = "abc",
  server = "p2p",
  isOpen = true,
  focusKey = null,
}: {
  data: PlanDetail;
  slug?: string | null;
  server?: string | null;
  isOpen?: boolean;
  focusKey?: string | null;
}) {
  const row = slug === null ? null : { slug_id: slug, workspaces: server ? [server] : [], counts };
  const shown = slug === null ? null : data;
  const sweep = useSweep({ row, detail: shown, server, isOpen, focusKey, currentSession: "work" });
  controller = sweep;
  const plan: PlanQueueState = {
    row,
    unknownReason: null,
    detail: shown,
    detailError: null,
    server,
    isOpen,
    openQueue: vi.fn(),
    closeQueue,
    sweep,
  };
  return isOpen ? <ClearQueueDrawer plan={plan} sweep={sweep} /> : null;
}

const mount = (...cards: BlockerCard[]) => render(<Harness data={detail(cards)} />);
const heading = () => screen.getByRole("heading", { level: 3 }).textContent;
const press = (key: string, init: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement ?? document.body, { key, ...init });
const woke = (loop = true) => ({ woke: [{ workspace: "p2p", loop }], unreadable: [] });
/** Waits until the card on screen takes actions. */
const ready = () => act(() => vi.advanceTimersByTimeAsync(ARM_MS));
const button = (name: string) => screen.getByRole("button", { name });

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.mocked(answerPlanIssue).mockResolvedValue(woke());
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.useRealTimers();
  resetOverlayPresence();
});

describe("ClearQueueDrawer", () => {
  it("answers with the keyboard and advances before the write lands", async () => {
    vi.mocked(answerPlanIssue).mockReturnValue(new Promise(() => {}));
    mount(card("X-1"), card("X-2"));
    await ready();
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
    await ready();
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "because" } });
    fireEvent.click(button("✓ Finalize & Next"));
    expect((await screen.findByRole("alert")).textContent).toContain("Linear is down");
    expect(heading()).toBe("X-1 X-1 title");
    expect(screen.getByRole<HTMLTextAreaElement>("textbox").value).toBe("because");
  });

  it("keeps letters in the text box", async () => {
    mount(card("X-1"), card("X-2"));
    await ready();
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
    await ready();
    expect(screen.queryByRole("button", { name: "✓ Finalize & Next" })).toBeNull();
    fireEvent.click(button("Cancel issue…"));
    // The second tap of a double tap lands on the confirmation.
    fireEvent.click(button("Cancel issue"));
    expect(movePlanIssue).not.toHaveBeenCalled();
    await ready();
    fireEvent.click(button("Cancel issue"));
    await waitFor(() => expect(movePlanIssue).toHaveBeenCalledWith("abc", "X-3", "Canceled"));
    expect(await screen.findByText("Nothing needs you")).toBeTruthy();
    expect(screen.getByText("2 running · 3 blocked")).toBeTruthy();
  });

  it("charts in the current session and follows the new Grid workspace", async () => {
    vi.mocked(chartPlanIssue).mockResolvedValue({ server: "p2p", session: "work", window_id: "@7", created: true });
    mount(card("X-1"));
    await ready();
    await act(async () => void press("c"));
    expect(chartPlanIssue).toHaveBeenCalledWith("abc", "X-1", { server: "p2p", session: "work" });
    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({
        to: "/workspace/$workspace",
        params: { workspace: "p2p" },
        search: {},
      }),
    );
  });

  it("says once that a woken workspace has no loop", async () => {
    vi.mocked(answerPlanIssue).mockResolvedValue(woke(false));
    mount(card("X-1"), card("X-2"));
    await ready();
    fireEvent.click(button("✓ Finalize & Next"));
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

  it("retries a stuck agent", async () => {
    vi.mocked(movePlanIssue).mockResolvedValue(woke());
    mount(stuck, card("X-1"));
    await ready();
    await act(async () => void fireEvent.click(button("↺ Retry → Ready")));
    expect(movePlanIssue).toHaveBeenCalledWith("abc", "X-3", "Ready");
    expect(heading()).toBe("X-1 X-1 title");
  });

  it("renders upstream_drift label and retries it", async () => {
    vi.mocked(movePlanIssue).mockResolvedValue(woke());
    const drift = card("X-4", {
      kind: "build",
      type: "upstream_drift",
      reason: "Upstream SHL-1 changed",
      options: [],
      actions: ["retry", "cancel", "chart"],
    });
    mount(drift, card("X-1"));
    await ready();
    expect(screen.getByText(/Upstream drift/)).toBeTruthy();
    await act(async () => void fireEvent.click(button("↺ Retry → Ready")));
    expect(movePlanIssue).toHaveBeenCalledWith("abc", "X-4", "Ready");
  });

  it("answers one card per gesture", async () => {
    mount(card("X-1"), card("X-2"), card("X-3"));
    await ready();
    const save = button("✓ Finalize & Next");
    // A double click, then the taps a touch screen reports one by one.
    fireEvent.click(save, { detail: 1 });
    fireEvent.click(save, { detail: 2 });
    fireEvent.click(save, { detail: 1 });
    fireEvent.click(button("Skip"));
    press("Enter", { ctrlKey: true });
    expect(answerPlanIssue).toHaveBeenCalledTimes(1);
    expect(heading()).toBe("X-2 X-2 title");

    await ready();
    fireEvent.click(save, { detail: 2 });
    press("Enter", { ctrlKey: true, repeat: true });
    button("✓ Finalize & Next").focus();
    expect(press("Enter", { repeat: true })).toBe(false);
    expect(answerPlanIssue).toHaveBeenCalledTimes(1);
    fireEvent.click(save, { detail: 1 });
    expect(answerPlanIssue).toHaveBeenCalledTimes(2);
  });

  it("keeps the draft when a read briefly lacks the plan", async () => {
    const data = detail([card("X-1")]);
    const view = render(<Harness data={data} />);
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "half typed" } });
    view.rerender(<Harness data={data} slug={null} />);
    expect(screen.getByRole<HTMLTextAreaElement>("textbox").value).toBe("half typed");
    view.rerender(<Harness data={detail([card("X-1")])} />);
    expect(screen.getByRole<HTMLTextAreaElement>("textbox").value).toBe("half typed");
    await ready();
    await act(async () => controller.save());
    expect(vi.mocked(answerPlanIssue).mock.calls[0][0]).toBe("abc");
  });

  it("names the issue of a save that fails after another plan opened", async () => {
    let fail: (error: Error) => void = () => {};
    vi.mocked(answerPlanIssue).mockReturnValue(new Promise((_, reject) => (fail = reject)));
    const view = render(<Harness data={detail([card("X-1")])} />);
    await ready();
    fireEvent.click(button("✓ Finalize & Next"));
    view.rerender(<Harness data={detail([card("Y-1")])} slug="def" />);
    await act(async () => fail(new Error("Linear is down")));
    expect(addToast).toHaveBeenCalledWith("X-1 was not saved: Linear is down");
    expect(heading()).toBe("Y-1 Y-1 title");
  });

  it("renders Explanation (why and next_to_run) on cards", () => {
    mount(
      card("X-1", {
        explanation: {
          why: "unblocked decision awaiting human choice",
          next_to_run: "human answers via Clear Queue or xk plan answer",
        },
      }),
    );
    const exp = screen.getByTestId("card-explanation");
    expect(exp.textContent).toContain("Why: unblocked decision awaiting human choice");
    expect(exp.textContent).toContain("Next: human answers via Clear Queue or xk plan answer");
  });

  it("rejects a gate card with an inline denial reason and arms Confirm Reject", async () => {
    vi.mocked(rejectPlanIssue).mockResolvedValue(woke());
    const gate = card("G-1", {
      kind: "gate",
      type: "gate",
      options: [],
      actions: ["answer", "reject", "chart"],
      explanation: {
        why: "unblocked gate awaiting human authorization",
        next_to_run: "human approves (xk plan answer) or rejects (xk plan reject)",
      },
    });
    mount(gate);
    await ready();
    expect(button("✓ Approve Gate → Done")).toBeTruthy();
    fireEvent.click(button("✕ Reject → Canceled"));
    // Unarmed double tap does not fire Confirm Reject yet, and empty reason disables it.
    const input = screen.getByPlaceholderText("Why is this gate denied?");
    expect((button("Confirm Reject") as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(input, { target: { value: "Scope exceeds Q1 budget" } });
    fireEvent.click(button("Confirm Reject"));
    expect(rejectPlanIssue).not.toHaveBeenCalled();

    // Wait for arming, then confirm reject.
    await ready();
    fireEvent.click(button("Confirm Reject"));
    await waitFor(() => expect(rejectPlanIssue).toHaveBeenCalledWith("abc", "G-1", "Scope exceeds Q1 budget"));
    expect(await screen.findByText("Nothing needs you")).toBeTruthy();
  });

  it("allows canceling the inline gate reject prompt via Keep without writing", async () => {
    const gate = card("G-1", {
      kind: "gate",
      type: "gate",
      options: [],
      actions: ["answer", "reject", "chart"],
    });
    mount(gate);
    await ready();
    fireEvent.click(button("✕ Reject → Canceled"));
    fireEvent.change(screen.getByPlaceholderText("Why is this gate denied?"), { target: { value: "draft" } });
    fireEvent.click(button("Keep"));
    expect(rejectPlanIssue).not.toHaveBeenCalled();
    expect(button("✕ Reject → Canceled")).toBeTruthy();
  });

  it("closes drawer and pre-fills Operator draft on Discuss with Operator, and shows unbound Chart in Tab hint", async () => {
    const requests: QuakeTerminalRequest[] = [];
    const onQuake = (e: Event) => {
      requests.push((e as CustomEvent<QuakeTerminalRequest>).detail);
    };
    document.addEventListener(QUAKE_TERMINAL_EVENT, onQuake);
    try {
      render(<Harness data={detail([card("X-1")], { workspaces: [] })} server={null} />);
      expect((button("Chart in Tab") as HTMLButtonElement).disabled).toBe(true);
      expect(screen.getByTestId("clear-queue-unbound-chart-hint").textContent).toContain(
        "Bind a workspace to chart in tab — Discuss with Operator works now.",
      );
      await ready();
      fireEvent.click(button("Discuss with Operator"));
      expect(closeQueue).toHaveBeenCalledTimes(1);
      expect(requests).toHaveLength(1);
      expect(requests[0]).toMatchObject({
        action: "open",
        draft: "Let's discuss X-1 (X-1 title) in plan Plan Machine (abc).",
      });
    } finally {
      document.removeEventListener(QUAKE_TERMINAL_EVENT, onQuake);
    }
  });

  it("renders stuck_agent pane tail in CardView and layers ArtifactPreviewModal Escape cleanly above ClearQueueDrawer", async () => {
    const gate = card("G-1", {
      kind: "gate",
      type: "gate",
      options: [],
      upstream: [
        {
          key: "P-1",
          title: "Prototype",
          url: "https://linear.app/x/P-1",
          result: "Approved study: `docs/wiki/host-operator-studies.html`",
        },
      ],
      actions: ["answer", "reject", "chart"],
    });
    const stuckWithTail = detail([gate, stuck], {
      issues: [
        {
          identifier: "X-3",
          title: "Stuck worker",
          url: "https://linear.app/x/X-3",
          kind: "build",
          canonical_state: "Needs Input",
          tabs: [
            {
              server: "p2p",
              session: "main",
              window_id: "@64",
              name: "worker",
              agent_state: "waiting",
              idle_duration: "9m",
              pane_tail: "Body Timeout Error",
            },
          ],
          pr: null,
        },
      ],
    });

    render(<Harness data={stuckWithTail} />);
    await ready();

    // Open Artifact Preview Modal above Clear Queue
    fireEvent.click(screen.getByTestId("clear-queue-preview-artifact-btn"));
    const modal = screen.getByTestId("artifact-preview-modal");
    expect(modal).toBeInTheDocument();
    expect(overlayCount("modal")).toBe(2); // ClearQueueDrawer + ArtifactPreviewModal

    // Escape closes ONLY ArtifactPreviewModal, leaving ClearQueueDrawer open on G-1
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("artifact-preview-modal")).toBeNull();
    expect(screen.getByRole("dialog", { name: "Clear Queue" })).toBeInTheDocument();
    expect(heading()).toBe("G-1 G-1 title");
    expect(closeQueue).not.toHaveBeenCalled();

    // Skip to stuck_agent X-3 and verify StuckPaneTail renders
    fireEvent.click(button("Skip"));
    const tail = screen.getByTestId("stuck-pane-tail");
    expect(tail.textContent).toContain("LIVE PANE TAIL (p2p/@64 · idle 9m)");
    expect(screen.getByTestId("stuck-pane-tail-pre").textContent).toContain("Body Timeout Error");
  });

  it("repopulates order and applies focusKey when reopened with the same cached detail", () => {
    const cached = detail([card("X-1"), card("X-2"), card("X-3")]);
    const view = render(<Harness data={cached} isOpen={true} />);
    expect(heading()).toBe("X-1 X-1 title");

    // Close with cached detail unchanged
    view.rerender(<Harness data={cached} isOpen={false} />);
    expect(screen.queryByRole("dialog")).toBeNull();

    // Reopen without focusKey -> X-1 shows (never "Nothing needs you")
    view.rerender(<Harness data={cached} isOpen={true} />);
    expect(heading()).toBe("X-1 X-1 title");

    // Close and reopen targeting X-2 -> X-2 shows first
    view.rerender(<Harness data={cached} isOpen={false} />);
    view.rerender(<Harness data={cached} isOpen={true} focusKey="X-2" />);
    expect(heading()).toBe("X-2 X-2 title");
  });

  it("navigates Grid live tabs and Grid chart responses to /workspace/$workspace/$tab#sfc_id", async () => {
    const gridTabId = "tab_01JXYZ00000000000000000010";
    const gridSfcId = "sfc_01JXYZ00000000000000000011";
    const chartedTabId = "tab_01JXYZ00000000000000000012";
    const chartedSfcId = "sfc_01JXYZ00000000000000000013";

    const d = detail([card("X-1"), card("X-2")], {
      workspaces: ["ws.grid"],
      issues: [
        {
          identifier: "X-1",
          title: "X-1 title",
          url: "https://linear.app/x/X-1",
          kind: "decision",
          canonical_state: "Needs Input",
          tabs: [
            {
              server: "ws.grid",
              session: "ws.grid",
              window_id: gridTabId,
              workspace: "ws.grid",
              tab_id: gridTabId,
              surface_id: gridSfcId,
              name: "X-1",
            },
          ],
          pr: null,
        },
      ],
    });

    vi.mocked(chartPlanIssue).mockResolvedValue({
      server: "ws.grid",
      session: "ws.grid",
      window_id: chartedTabId,
      workspace: "ws.grid",
      tab_id: chartedTabId,
      surface_id: chartedSfcId,
      created: true,
    });

    render(<Harness data={d} server="ws.grid" />);
    await ready();

    fireEvent.click(button("↗ Focus X-1"));
    expect(mockNavigate).toHaveBeenCalledWith({
      to: "/workspace/$workspace/$tab",
      params: { workspace: "ws.grid", tab: gridTabId },
      hash: gridSfcId,
      search: {},
    });

    mockNavigate.mockClear();
    fireEvent.click(button("Skip"));
    await ready();
    await act(async () => void press("c"));
    expect(mockNavigate).toHaveBeenCalledWith({
      to: "/workspace/$workspace/$tab",
      params: { workspace: "ws.grid", tab: chartedTabId },
      hash: chartedSfcId,
      search: {},
    });
  });

  it("renders a single Clear Queue preview button when upstream and question duplicate the same artifact via /present/ and repo path", async () => {
    const dupGate = detail(
      [
        card("G-2", {
          type: "gate",
          kind: "gate",
          question:
            "Approve /present/hexokit/abc12345/gr-p1-grid-layout-prototype.html?v=999 (`docs/wiki/gr-p1-grid-layout-prototype.html`)?",
          upstream: [
            {
              key: "P-1",
              title: "Prototype",
              url: "https://linear.app/shllai/issue/P-1",
              result:
                "Presented: /present/hexokit/abc12345/gr-p1-grid-layout-prototype.html?v=100\nFile: `docs/wiki/gr-p1-grid-layout-prototype.html`",
            },
          ],
          options: [{ label: "Approve", detail: "", recommended: false, source: "G-2" }],
          actions: ["answer", "reject", "chart"],
        }),
      ],
      {
        issues: [
          {
            identifier: "P-1",
            title: "Prototype",
            url: "https://linear.app/shllai/issue/P-1",
            kind: "prototype",
            repo: "hexokit",
            canonical_state: "Done",
            tabs: [],
            pr: null,
          },
          {
            identifier: "G-2",
            title: "G-2 title",
            url: "https://linear.app/shllai/issue/G-2",
            kind: "gate",
            canonical_state: "Ready",
            blocked_by: ["P-1"],
            tabs: [],
            pr: null,
          },
        ],
      },
    );

    render(<Harness data={dupGate} />);
    await ready();

    const previewButtons = screen.getAllByRole("button", { name: /Preview/ });
    expect(previewButtons).toHaveLength(1);
    expect(previewButtons[0]).toHaveAttribute("data-testid", "clear-queue-preview-artifact-btn");
    expect(previewButtons[0]).toHaveTextContent("↗ Preview Artifact");
  });
});
