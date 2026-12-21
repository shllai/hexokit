import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, cleanup, waitFor, fireEvent, within } from "@testing-library/react";
import type { GigMcpDocument } from "@/api/client";
import { AgentMcpSection } from "./settings-agent-mcp";

vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  getGigMcp: vi.fn(),
  installGigMcp: vi.fn(),
  removeGigMcp: vi.fn(),
}));

import { getGigMcp, installGigMcp, removeGigMcp } from "@/api/client";

const SAMPLE_DOC: GigMcpDocument = {
  installed: true,
  clis: [
    {
      cli: "claude",
      installed: true,
      installer: "json-map",
      path: "~/.claude.json",
      key: "mcpServers",
      found: true,
      servers: [
        {
          name: "personal",
          transport: "http",
          owner: "user",
          url: "https://user.example.com/mcp",
          header_keys: ["Authorization"],
        },
        {
          name: "linear",
          transport: "stdio",
          owner: "hexokit",
          command: ["npx", "-y", "linear-mcp"],
          env_keys: ["LINEAR_API_KEY"],
        },
      ],
    },
    {
      cli: "codex",
      installed: true,
      installer: "toml-table",
      path: "~/.codex/config.toml",
      key: "mcp_servers",
      found: true,
      servers: [
        {
          name: "linear",
          transport: "stdio",
          owner: "hexokit",
          command: ["npx", "-y", "linear-mcp"],
          env_keys: ["LINEAR_API_KEY"],
        },
      ],
    },
    {
      cli: "pi",
      installed: false,
      installer: "json-map",
      path: "~/.pi/agent/mcp.json",
      key: "mcpServers",
      found: false,
      servers: [],
    },
  ],
  status: [
    {
      cli: "claude",
      tool: "hexokit",
      server: "linear",
      present: true,
      current: true,
      runnable: true,
      state: "current",
    },
    {
      cli: "codex",
      tool: "hexokit",
      server: "linear",
      present: true,
      current: false,
      runnable: true,
      state: "stale",
      detail: "spec differs from mcp.d/hexokit.yaml",
    },
  ],
  warnings: [],
};

beforeEach(() => {
  vi.mocked(getGigMcp).mockReset();
  vi.mocked(installGigMcp).mockReset();
  vi.mocked(removeGigMcp).mockReset();
});

afterEach(cleanup);

describe("AgentMcpSection", () => {
  it("renders aggregated user (read-only) and tool-owned (removable) MCP servers with status pills and key chips", async () => {
    vi.mocked(getGigMcp).mockResolvedValue(SAMPLE_DOC);
    render(<AgentMcpSection />);

    const userRow = await screen.findByTestId("agent-mcp-row-user-personal");
    expect(within(userRow).getByTestId("agent-mcp-owner-user-personal")).toHaveTextContent("user");
    expect(within(userRow).getByText("https://user.example.com/mcp")).toBeInTheDocument();
    expect(within(userRow).getByText("header: Authorization")).toBeInTheDocument();
    expect(within(userRow).queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();

    const hexRow = screen.getByTestId("agent-mcp-row-hexokit-linear");
    expect(within(hexRow).getByTestId("agent-mcp-owner-hexokit-linear")).toHaveTextContent("hexokit");
    expect(within(hexRow).getByText("npx -y linear-mcp")).toBeInTheDocument();
    expect(within(hexRow).getByText("env: LINEAR_API_KEY")).toBeInTheDocument();
    expect(within(hexRow).getByText("claude · current")).toHaveClass("text-signal-green");
    expect(within(hexRow).getByText("codex · stale")).toHaveClass("text-signal-yellow");
    expect(within(hexRow).getByRole("button", { name: "Remove" })).toBeInTheDocument();
  });

  it("handles gig not installed and empty server lists cleanly", async () => {
    vi.mocked(getGigMcp).mockResolvedValueOnce({ installed: false });
    const { rerender } = render(<AgentMcpSection />);
    expect(await screen.findByText(/gig isn't installed/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "+ Add server" })).not.toBeInTheDocument();

    vi.mocked(getGigMcp).mockResolvedValueOnce({
      installed: true,
      clis: [],
      status: [],
      warnings: [],
    });
    rerender(<AgentMcpSection />);
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByText(/No MCP servers configured/i)).toBeInTheDocument();
  });

  it("installs a stdio server with $VAR env refs and target CLIs, and surfaces inline 400 errors on literal secrets", async () => {
    vi.mocked(getGigMcp).mockResolvedValue(SAMPLE_DOC);
    vi.mocked(installGigMcp)
      .mockRejectedValueOnce(new Error("MCP env \"API_KEY\" value must be a $NAME reference or boolean toggle — literal secrets are not allowed"))
      .mockResolvedValueOnce({
        by: "hexokit",
        name: "github",
        spec: { transport: "stdio", argv: ["npx", "-y", "github-mcp"], env: { GITHUB_TOKEN: "$GITHUB_TOKEN" } },
        dry_run: false,
        clis: [{ cli: "claude", action: "written", server: "github" }],
      });

    render(<AgentMcpSection />);
    await screen.findByTestId("agent-mcp-row-user-personal");

    fireEvent.click(screen.getByRole("button", { name: "+ Add server" }));
    const form = screen.getByTestId("agent-mcp-add-form");

    fireEvent.change(within(form).getByLabelText("MCP server name"), { target: { value: "github" } });
    fireEvent.change(within(form).getByLabelText("MCP command"), { target: { value: "npx -y github-mcp" } });
    fireEvent.click(within(form).getByRole("button", { name: "+ Add env" }));
    fireEvent.change(within(form).getByLabelText("Env var name"), { target: { value: "API_KEY" } });
    fireEvent.change(within(form).getByLabelText("Env var value"), { target: { value: "sk-live-secret" } });
    fireEvent.click(within(form).getByRole("checkbox", { name: "claude" }));

    fireEvent.click(within(form).getByRole("button", { name: "Install" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(/literal secrets are not allowed/i);

    fireEvent.change(within(form).getByLabelText("Env var name"), { target: { value: "GITHUB_TOKEN" } });
    fireEvent.change(within(form).getByLabelText("Env var value"), { target: { value: "$GITHUB_TOKEN" } });
    fireEvent.click(within(form).getByRole("button", { name: "Install" }));

    await waitFor(() =>
      expect(installGigMcp).toHaveBeenLastCalledWith({
        name: "github",
        argv: ["npx", "-y", "github-mcp"],
        env: { GITHUB_TOKEN: "$GITHUB_TOKEN" },
        clis: ["claude"],
      }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent('Installed "github" across 1 CLI.');
    await waitFor(() => expect(getGigMcp).toHaveBeenCalledTimes(2));
  });

  it("installs an HTTP URL server", async () => {
    vi.mocked(getGigMcp).mockResolvedValue(SAMPLE_DOC);
    vi.mocked(installGigMcp).mockResolvedValue({
      by: "hexokit",
      name: "remote",
      spec: { transport: "http", url: "https://mcp.example.com/sse" },
      dry_run: false,
      clis: [
        { cli: "claude", action: "written", server: "remote" },
        { cli: "codex", action: "written", server: "remote" },
      ],
    });

    render(<AgentMcpSection />);
    await screen.findByTestId("agent-mcp-row-user-personal");

    fireEvent.click(screen.getByRole("button", { name: "+ Add server" }));
    const form = screen.getByTestId("agent-mcp-add-form");
    fireEvent.click(within(form).getByRole("radio", { name: "URL" }));
    fireEvent.change(within(form).getByLabelText("MCP server name"), { target: { value: "remote" } });
    fireEvent.change(within(form).getByLabelText("MCP server URL"), { target: { value: "https://mcp.example.com/sse" } });
    fireEvent.click(within(form).getByRole("button", { name: "Install" }));

    await waitFor(() =>
      expect(installGigMcp).toHaveBeenCalledWith({
        name: "remote",
        url: "https://mcp.example.com/sse",
      }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent('Installed "remote" across 2 CLIs.');
  });

  it("removes a tool-owned server with in-flight state and reloads", async () => {
    let resolveRemove: (v: Awaited<ReturnType<typeof removeGigMcp>>) => void = () => {};
    vi.mocked(getGigMcp).mockResolvedValue(SAMPLE_DOC);
    vi.mocked(removeGigMcp).mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveRemove = resolve;
        }),
    );

    render(<AgentMcpSection />);
    const hexRow = await screen.findByTestId("agent-mcp-row-hexokit-linear");

    fireEvent.click(within(hexRow).getByRole("button", { name: "Remove" }));
    expect(removeGigMcp).toHaveBeenCalledWith({ by: "hexokit", name: "linear" });
    expect(within(hexRow).getByRole("button", { name: "Removing…" })).toBeDisabled();

    resolveRemove({
      by: "hexokit",
      name: "linear",
      dry_run: false,
      record_removed: true,
      clis: [{ cli: "claude", action: "removed", server: "linear" }],
    });

    expect(await screen.findByRole("status")).toHaveTextContent('Removed "linear".');
    await waitFor(() => expect(getGigMcp).toHaveBeenCalledTimes(2));
  });
});
