import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, cleanup, waitFor, fireEvent, within } from "@testing-library/react";
import type { GigClisStatusDocument, GigCliStatusRow } from "@/api/client";
import { AgentClisSection } from "./settings-agent-clis";

vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  getGigClisStatus: vi.fn(),
  getGigQuota: vi.fn(),
  installGigCli: vi.fn(),
  upgradeGigCli: vi.fn(),
}));
vi.mock("@/lib/clipboard", () => ({
  copyToClipboard: vi.fn().mockResolvedValue(true),
}));

import { getGigClisStatus, getGigQuota, installGigCli, upgradeGigCli } from "@/api/client";
import { copyToClipboard } from "@/lib/clipboard";

function clisDoc(clis: GigCliStatusRow[], warnings: string[] = []): GigClisStatusDocument {
  return { installed: true, clis, warnings };
}

const CLAUDE_ROW: GigCliStatusRow = {
  name: "claude",
  display_name: "Claude Code",
  homepage: "https://docs.anthropic.com/en/docs/claude-code",
  icon: "claude",
  installed: true,
  verified: "2.1.352",
  auth: { status: "ready", method: "file", login: ["claude", "auth", "login"] },
  install: {
    methods: [
      { manager: "brew", install: ["brew", "install", "--cask", "claude-code"], upgrade: ["brew", "upgrade", "--cask", "claude-code"] },
      { manager: "npm", install: ["npm", "install", "-g", "@anthropic-ai/claude-code"] },
    ],
    acp_adapter: {
      binary: "claude-agent-acp",
      installed: false,
      methods: [{ manager: "npm", install: ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp"] }],
    },
  },
  can: { run: true, effort: ["low", "high"], approval: ["bypass", "ask", "plan"], resume: true, fork: true, export: true, import: true, acp: true, native: true },
};

const CODEX_ROW: GigCliStatusRow = {
  name: "codex",
  display_name: "OpenAI Codex CLI",
  homepage: "javascript:alert(1)",
  icon: "codex",
  installed: true,
  verified: "0.179.0",
  auth: { status: "unauthenticated", login: ["codex", "login"] },
  install: {
    methods: [{ manager: "brew", upgrade: ["brew", "upgrade", "--cask", "codex"] }],
    acp_adapter: {
      binary: "codex-acp",
      installed: true,
      methods: [{ manager: "brew", upgrade: ["brew", "upgrade", "codex-acp"] }],
    },
  },
  can: { run: true, approval: ["bypass", "ask"], resume: true, fork: true, export: true, import: true, acp: true, native: false },
};

const PI_ROW: GigCliStatusRow = {
  name: "pi",
  display_name: "pi",
  icon: "pi",
  installed: false,
  auth: { status: "not_installed" },
  install: {
    methods: [
      { manager: "brew", install: ["brew", "install", "pi-coding-agent"] },
      { manager: "npm", install: ["npm", "install", "-g", "@earendil-works/pi-coding-agent"] },
    ],
  },
  can: { run: true, resume: true, native: false },
};

beforeEach(() => {
  vi.mocked(getGigClisStatus).mockReset();
  vi.mocked(getGigQuota).mockReset().mockResolvedValue({ installed: false });
  vi.mocked(installGigCli).mockReset();
  vi.mocked(upgradeGigCli).mockReset();
  vi.mocked(copyToClipboard).mockReset().mockResolvedValue(true);
});

afterEach(cleanup);

describe("AgentClisSection", () => {
  it("renders identity, safe homepage links, auth pills, and copyable login hints", async () => {
    vi.mocked(getGigClisStatus).mockResolvedValue(clisDoc([CLAUDE_ROW, CODEX_ROW, PI_ROW]));
    render(<AgentClisSection />);

    const claude = await screen.findByTestId("agent-cli-row-claude");
    expect(within(claude).getByText("Claude Code")).toBeInTheDocument();
    expect(within(claude).getByText("v2.1.352")).toBeInTheDocument();
    const link = within(claude).getByRole("link", { name: "Open Claude Code homepage" });
    expect(link).toHaveAttribute("href", "https://docs.anthropic.com/en/docs/claude-code");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
    expect(within(claude).getByTestId("agent-cli-auth-claude")).toHaveTextContent("Ready");
    expect(within(claude).getByTestId("agent-cli-auth-claude")).toHaveAttribute("title", "Authenticated via file");
    expect(within(claude).queryByRole("button", { name: "Copy" })).not.toBeInTheDocument();

    // Unsafe javascript: homepage must not render as a link.
    const codex = screen.getByTestId("agent-cli-row-codex");
    expect(within(codex).queryByRole("link")).not.toBeInTheDocument();
    expect(within(codex).getByTestId("agent-cli-auth-codex")).toHaveTextContent("Sign in");
    expect(within(codex).getByText("codex login")).toBeInTheDocument();

    fireEvent.click(within(codex).getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(copyToClipboard).toHaveBeenCalledWith("codex login"));
    expect(within(codex).getByRole("button", { name: "Copied" })).toBeInTheDocument();

    const pi = screen.getByTestId("agent-cli-row-pi");
    expect(within(pi).getByTestId("agent-cli-auth-pi")).toHaveAttribute("data-auth-status", "not_installed");
    expect(within(pi).getByRole("button", { name: "Install" })).toBeInTheDocument();
  });

  it("supports method selection, per-row in-flight state, Install/Upgrade + ACP actions, and refreshes status + presets on success", async () => {
    const onChanged = vi.fn().mockResolvedValue(undefined);
    let resolveInstall: (v: Awaited<ReturnType<typeof installGigCli>>) => void = () => {};
    vi.mocked(getGigClisStatus).mockResolvedValue(clisDoc([CLAUDE_ROW, PI_ROW]));
    vi.mocked(installGigCli).mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveInstall = resolve;
        }),
    );
    vi.mocked(upgradeGigCli).mockResolvedValue({
      cli: "claude",
      target: "cli",
      binary: "claude",
      action: "upgrade",
      manager: "npm",
      argv: ["npm", "install", "-g", "@anthropic-ai/claude-code@latest"],
      dry_run: false,
    });

    render(<AgentClisSection onChanged={onChanged} />);
    const pi = await screen.findByTestId("agent-cli-row-pi");
    const claude = screen.getByTestId("agent-cli-row-claude");

    // Pick method for pi and start Install.
    fireEvent.change(within(pi).getByLabelText("Install method for pi"), { target: { value: "npm" } });
    fireEvent.click(within(pi).getByRole("button", { name: "Install" }));

    expect(installGigCli).toHaveBeenCalledWith({ cli: "pi", method: "npm" });
    expect(within(pi).getByRole("button", { name: "Installing…" })).toBeDisabled();
    // Other rows stay interactive.
    expect(within(claude).getByRole("button", { name: "Upgrade" })).toBeEnabled();

    resolveInstall({
      cli: "pi",
      target: "cli",
      binary: "pi",
      action: "install",
      manager: "npm",
      argv: ["npm", "install", "-g", "@earendil-works/pi-coding-agent"],
      dry_run: false,
    });

    expect(await within(pi).findByRole("status")).toHaveTextContent("Installed via npm");
    await waitFor(() => expect(getGigClisStatus).toHaveBeenCalledTimes(2));
    expect(onChanged).toHaveBeenCalledTimes(1);

    // ACP install button on claude uses claude-agent-acp (npm) even if brew is selected for CLI.
    vi.mocked(installGigCli).mockResolvedValueOnce({
      cli: "claude",
      target: "acp",
      binary: "claude-agent-acp",
      action: "install",
      manager: "npm",
      argv: ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp"],
      dry_run: false,
    });
    fireEvent.change(within(claude).getByLabelText("Install method for Claude Code"), { target: { value: "brew" } });
    fireEvent.click(within(claude).getByRole("button", { name: "Install ACP" }));
    await waitFor(() => expect(installGigCli).toHaveBeenLastCalledWith({ cli: "claude", acp: true }));
    expect(await within(claude).findByRole("status")).toHaveTextContent("Installed ACP adapter via npm");
  });

  it("shows inline error on HTTP rejection or structured non-zero exit_code without clearing other rows", async () => {
    vi.mocked(getGigClisStatus).mockResolvedValue(clisDoc([CODEX_ROW, PI_ROW]));
    vi.mocked(installGigCli).mockResolvedValue({
      cli: "pi",
      target: "cli",
      binary: "pi",
      action: "install",
      manager: "brew",
      argv: ["brew", "install", "pi-coding-agent"],
      dry_run: false,
      exit_code: 1,
      error: "brew failed",
    });
    vi.mocked(upgradeGigCli).mockRejectedValue(new Error("gig is not installed on this host"));

    render(<AgentClisSection />);
    const pi = await screen.findByTestId("agent-cli-row-pi");
    const codex = screen.getByTestId("agent-cli-row-codex");

    fireEvent.click(within(pi).getByRole("button", { name: "Install" }));
    expect(await within(pi).findByRole("alert")).toHaveTextContent("brew failed (exit 1)");
    expect(getGigClisStatus).toHaveBeenCalledTimes(1);

    fireEvent.click(within(codex).getByRole("button", { name: "Upgrade ACP" }));
    expect(await within(codex).findByRole("alert")).toHaveTextContent("gig is not installed on this host");
    expect(screen.getByTestId("agent-cli-row-pi")).toBeInTheDocument();
  });

  it("re-fetches when Refresh is clicked", async () => {
    vi.mocked(getGigClisStatus).mockResolvedValue(clisDoc([CLAUDE_ROW]));
    render(<AgentClisSection />);
    await screen.findByTestId("agent-cli-row-claude");

    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(getGigClisStatus).toHaveBeenCalledTimes(2));
    expect(getGigQuota).toHaveBeenCalledTimes(2);
  });

  it("renders quota window badges with warn/high color tiers for available CLIs and omits unavailable CLIs", async () => {
    vi.mocked(getGigClisStatus).mockResolvedValue(clisDoc([CLAUDE_ROW, CODEX_ROW, PI_ROW]));
    vi.mocked(getGigQuota).mockResolvedValue({
      installed: true,
      quotas: [
        {
          cli: "codex",
          available: true,
          windows: [
            {
              name: "primary",
              used_percent: 72,
              window_minutes: 10080,
              reset_at: new Date(Date.now() + 5 * 86_400_000).toISOString(),
            },
            {
              name: "burst",
              used_percent: 90,
              window_minutes: 300,
            },
          ],
          reset_at: new Date(Date.now() + 5 * 86_400_000).toISOString(),
          note: "plan: self_serve_business_prolite",
        },
        {
          cli: "claude",
          available: false,
          windows: [],
          note: "no local non-secret quota source",
        },
      ],
      warnings: [],
    });

    render(<AgentClisSection />);
    const codexQuota = await screen.findByTestId("agent-cli-quota-codex");
    expect(codexQuota).toHaveTextContent("Quota:");
    expect(codexQuota).toHaveTextContent("primary 72% (7d)");
    expect(codexQuota).toHaveTextContent("burst 90% (5h)");
    expect(codexQuota).toHaveTextContent("resets in 5d");
    expect(codexQuota).toHaveTextContent("plan: self_serve_business_prolite");
    expect(within(codexQuota).getByText("primary 72% (7d)")).toHaveClass("text-signal-yellow");
    expect(within(codexQuota).getByText("burst 90% (5h)")).toHaveClass("text-signal-red");

    expect(screen.queryByTestId("agent-cli-quota-claude")).toBeNull();
    expect(screen.queryByTestId("agent-cli-quota-pi")).toBeNull();
  });

  it("renders CLI rows cleanly even when getGigQuota rejects", async () => {
    vi.mocked(getGigClisStatus).mockResolvedValue(clisDoc([CLAUDE_ROW, CODEX_ROW]));
    vi.mocked(getGigQuota).mockRejectedValue(new Error("quota endpoint failed"));

    render(<AgentClisSection />);
    expect(await screen.findByTestId("agent-cli-row-claude")).toBeInTheDocument();
    expect(screen.getByTestId("agent-cli-row-codex")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByTestId("agent-cli-quota-codex")).toBeNull();
  });
});

describe("operator agent note", () => {
  beforeEach(() => {
    vi.mocked(getGigQuota).mockResolvedValue({ installed: false });
  });
  afterEach(cleanup);

  it("warns with the login command when the operator's agent is signed out, and refetches on a new machine default", async () => {
    vi.mocked(getGigClisStatus).mockResolvedValue({ installed: true, clis: [CLAUDE_ROW, CODEX_ROW], operator_cli: "codex" });
    const { rerender } = render(<AgentClisSection machineDefault="codex" />);
    const note = await screen.findByTestId("operator-agent-note");
    expect(note.textContent).toContain("Operator runs use OpenAI Codex CLI");
    expect(note.textContent).toContain("Run codex login on this host");
    expect(note.textContent).toContain("unless the workspace's environment has its API key");

    vi.mocked(getGigClisStatus).mockResolvedValue({ installed: true, clis: [CLAUDE_ROW, CODEX_ROW], operator_cli: "claude" });
    rerender(<AgentClisSection machineDefault="claude" />);
    await waitFor(() =>
      expect(screen.getByTestId("operator-agent-note").textContent).toContain("Operator runs use Claude Code"),
    );
    expect(screen.getByTestId("operator-agent-note").textContent).not.toContain("will fail");
  });
});
