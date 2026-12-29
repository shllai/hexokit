import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { makeWindowWithPanes } from "@/test-utils/fixtures";
import {
  resetAgentQuotaCacheForTests,
  TtyOverflowMenu,
  TtyUsagePopover,
} from "./minimal-terminal";

vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  getGigQuota: vi.fn(),
}));

import { getGigQuota } from "@/api/client";

beforeEach(() => {
  resetAgentQuotaCacheForTests();
  vi.mocked(getGigQuota).mockResolvedValue({ installed: false });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

it("TtyOverflowMenu opens Find, omits Copy pane ID / legacy exports, and hides when canFindAndExport is false", async () => {
  const onFind = vi.fn();
  const { rerender } = render(<TtyOverflowMenu onFind={onFind} />);

  fireEvent.click(screen.getByRole("button", { name: "More terminal actions" }));
  const menu = await screen.findByRole("menu", { name: "More terminal actions" });
  expect(menu).toBeVisible();
  expect(screen.queryByRole("menuitem", { name: /Copy pane ID/ })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: /Export terminal output/ })).toBeNull();

  // Trigger Find
  fireEvent.click(screen.getByRole("menuitem", { name: /Find in terminal/ }));
  expect(onFind).toHaveBeenCalledTimes(1);

  // Non-primary / foreign split tiles hide the chevron completely
  rerender(<TtyOverflowMenu canFindAndExport={false} onFind={onFind} />);
  expect(screen.queryByRole("button", { name: "More terminal actions" })).toBeNull();
});

it("TtyUsagePopover renders [bar] pct · tokens · t/s, applies warn/high tiers, folds progressively by width, and keeps tokensText when capacity is absent", () => {
  const win = makeWindowWithPanes({
    agentProvider: "pi",
    contextUsage: {
      usedTokens: 253_000,
      capacityTokens: 1_000_000,
      percent: 25,
      tps: 29,
      model: "google/gemini-2.5-pro",
      observedAt: "2026-12-12T12:00:00Z",
      agentSession: "pi:abc",
    },
  });
  // Wide (>= 720): bar + pct + tokens + t/s
  const { rerender } = render(<TtyUsagePopover win={win} tileWidth={800} compact hasRightActions />);
  const bar = screen.getByTestId("tty-hdr-ctx-bar");
  const fill = bar.firstElementChild as HTMLElement;
  expect(fill.className).toContain("bg-text-secondary");
  expect(fill.style.width).toBe("25%");
  expect(screen.getByTestId("tty-hdr-ctx")).toHaveTextContent("25%");
  expect(screen.getByTestId("tty-hdr-ctx-tokens")).toHaveTextContent("253k/1M");
  expect(screen.getByTestId("tty-hdr-ctx-tps")).toHaveTextContent("29t/s");

  // 680px (< 720, >= 640): drops tokens, keeps bar + pct + t/s
  rerender(<TtyUsagePopover win={win} tileWidth={680} compact hasRightActions />);
  expect(screen.getByTestId("tty-hdr-ctx-bar")).toBeVisible();
  expect(screen.queryByTestId("tty-hdr-ctx-tokens")).toBeNull();
  expect(screen.getByTestId("tty-hdr-ctx-tps")).toHaveTextContent("29t/s");

  // 580px (< 640, >= 540): drops bar, keeps pct + t/s
  rerender(<TtyUsagePopover win={win} tileWidth={580} compact hasRightActions />);
  expect(screen.queryByTestId("tty-hdr-ctx-bar")).toBeNull();
  expect(screen.queryByTestId("tty-hdr-ctx-tokens")).toBeNull();
  expect(screen.getByTestId("tty-hdr-ctx-tps")).toHaveTextContent("29t/s");

  // 480px (< 540): drops t/s, keeps pct (works identically without compact too)
  rerender(<TtyUsagePopover win={win} tileWidth={480} hasRightActions />);
  expect(screen.getByTestId("tty-hdr-ctx")).toHaveTextContent("25%");
  expect(screen.queryByTestId("tty-hdr-ctx-bar")).toBeNull();
  expect(screen.queryByTestId("tty-hdr-ctx-tokens")).toBeNull();
  expect(screen.queryByTestId("tty-hdr-ctx-tps")).toBeNull();

  // Warn tier (>= 70%) + clamping > 100%
  const warnWin = makeWindowWithPanes({
    agentProvider: "pi",
    contextUsage: {
      usedTokens: 148_000,
      capacityTokens: 200_000,
      percent: 74,
      observedAt: "2026-12-12T12:00:00Z",
      agentSession: "pi:warn",
    },
  });
  rerender(<TtyUsagePopover win={warnWin} tileWidth={800} />);
  expect(screen.getByText("74%")).toHaveClass("text-signal-yellow");
  expect((screen.getByTestId("tty-hdr-ctx-bar").firstElementChild as HTMLElement).className).toContain("bg-signal-yellow");

  const overWin = makeWindowWithPanes({
    agentProvider: "pi",
    contextUsage: {
      usedTokens: 220_000,
      capacityTokens: 200_000,
      percent: 110,
      observedAt: "2026-12-12T12:00:00Z",
      agentSession: "pi:over",
    },
  });
  rerender(<TtyUsagePopover win={overWin} tileWidth={800} />);
  expect((screen.getByTestId("tty-hdr-ctx-bar").firstElementChild as HTMLElement).style.width).toBe("100%");
  expect((screen.getByTestId("tty-hdr-ctx-bar").firstElementChild as HTMLElement).className).toContain("bg-signal-red");

  // Unknown capacity: omits bar, keeps tokensText even at narrow widths
  const noCap = makeWindowWithPanes({
    agentProvider: "pi",
    contextUsage: {
      usedTokens: 45_000,
      observedAt: "2026-12-12T12:00:00Z",
      agentSession: "pi:nocap",
    },
  });
  rerender(<TtyUsagePopover win={noCap} tileWidth={340} compact />);
  expect(screen.queryByTestId("tty-hdr-ctx-bar")).toBeNull();
  expect(screen.getByTestId("tty-hdr-ctx-tokens")).toHaveTextContent("45k tok");
});

it("TtyOverflowMenu shows flat agent chat export rows only when canExportChat is true", async () => {
  const onExport = vi.fn();
  const { rerender } = render(<TtyOverflowMenu canExportChat={false} onExport={onExport} />);

  fireEvent.click(screen.getByRole("button", { name: "More terminal actions" }));
  expect(await screen.findByRole("menuitem", { name: /Find in terminal/ })).toBeVisible();
  expect(screen.queryByRole("menuitem", { name: /Download chat transcript/ })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: /Export chat bundle/ })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: /Download snapshot/ })).toBeNull();

  rerender(<TtyOverflowMenu canExportChat={true} onExport={onExport} />);
  const chatMd = screen.getByRole("menuitem", { name: "Download chat transcript (.md)" });
  const chatBundle = screen.getByRole("menuitem", { name: "Export chat bundle (.tar.gz)" });
  expect(chatMd).toBeVisible();
  expect(chatBundle).toBeVisible();
  fireEvent.click(chatMd);
  expect(onExport).toHaveBeenCalledWith("chat-md");

  fireEvent.click(screen.getByRole("button", { name: "More terminal actions" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Export chat bundle (.tar.gz)" }));
  expect(onExport).toHaveBeenCalledWith("chat-bundle");
});

it("renders cumulative session stats and lazily fetches cached CLI quota only when AgentDetailsContent opens", async () => {
  vi.mocked(getGigQuota).mockResolvedValue({
    installed: true,
    quotas: [
      {
        cli: "codex",
        available: true,
        windows: [
          {
            name: "primary",
            used_percent: 12,
            window_minutes: 10080,
            reset_at: new Date(Date.now() + 5 * 86_400_000).toISOString(),
          },
        ],
        reset_at: new Date(Date.now() + 5 * 86_400_000).toISOString(),
        note: "plan: pro",
      },
    ],
    warnings: [],
  });

  const win = makeWindowWithPanes({
    agentProvider: "codex",
    panes: [
      {
        paneId: "%1",
        paneIndex: 0,
        cwd: "/work",
        command: "codex",
        isActive: true,
        contextUsage: {
          usedTokens: 40_000,
          capacityTokens: 200_000,
          percent: 20,
          observedAt: "2026-12-21T12:00:00Z",
          agentSession: "codex:sess-1",
          turns: 14,
          sessionInputTokens: 182_400,
          sessionOutputTokens: 19_320,
          estimatedCostUSD: 0.64,
          sessionDurationMs: 842_000,
          costSource: "family_table",
        },
      },
    ],
  });

  const { unmount } = render(<TtyUsagePopover win={win} tileWidth={800} />);
  // Closed popover must never trigger getGigQuota.
  expect(getGigQuota).not.toHaveBeenCalled();

  fireEvent.click(screen.getByRole("button", { name: "Agent usage details: Codex" }));
  const details = await screen.findByRole("dialog", { name: "Agent details" });
  expect(details).toHaveTextContent("14 turns · 14m");
  expect(details).toHaveTextContent("182k in / 19k out");
  expect(details).toHaveTextContent("Est. cost");
  expect(details).toHaveTextContent("~$0.64");

  const quotaEl = await screen.findByTestId("agent-details-quota");
  expect(quotaEl).toHaveTextContent("primary 12% (7d)");
  expect(quotaEl).toHaveTextContent("resets in 5d");
  expect(getGigQuota).toHaveBeenCalledTimes(1);

  // Re-opening within the 30s TTL reuses the cached quota without another API call.
  unmount();
  render(<TtyUsagePopover win={win} tileWidth={800} />);
  fireEvent.click(screen.getByRole("button", { name: "Agent usage details: Codex" }));
  expect(await screen.findByTestId("agent-details-quota")).toHaveTextContent("primary 12% (7d)");
  expect(getGigQuota).toHaveBeenCalledTimes(1);
});

it("omits quota silently in AgentDetailsContent when getGigQuota fails or reports unavailable", async () => {
  vi.mocked(getGigQuota).mockRejectedValueOnce(new Error("quota failed"));
  const win = makeWindowWithPanes({
    agentProvider: "claude",
    panes: [
      {
        paneId: "%1",
        paneIndex: 0,
        cwd: "/work",
        command: "claude",
        isActive: true,
        contextUsage: {
          usedTokens: 10_000,
          capacityTokens: 200_000,
          percent: 5,
          observedAt: "2026-12-21T12:00:00Z",
          agentSession: "claude:sess-1",
          turns: 1,
          estimatedCostUSD: 0.05,
          costSource: "transcript",
        },
      },
    ],
  });

  render(<TtyUsagePopover win={win} tileWidth={800} />);
  fireEvent.click(screen.getByRole("button", { name: "Agent usage details: Claude" }));
  const details = await screen.findByRole("dialog", { name: "Agent details" });
  expect(details).toHaveTextContent("Cost");
  expect(details).toHaveTextContent("$0.05");
  expect(screen.queryByTestId("agent-details-quota")).toBeNull();
});
