import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor } from "@testing-library/react";
import { SpawnAgentDialog } from "./spawn-agent-dialog";
import * as client from "@/api/client";

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    getRiffPresets: vi.fn(),
    getGigPresets: vi.fn(),
    showGigPreset: vi.fn(),
    spawnRiff: vi.fn(),
  };
});

const getRiffPresets = client.getRiffPresets as unknown as ReturnType<typeof vi.fn>;
const getGigPresets = client.getGigPresets as unknown as ReturnType<typeof vi.fn>;
const showGigPreset = client.showGigPreset as unknown as ReturnType<typeof vi.fn>;
const spawnRiff = client.spawnRiff as unknown as ReturnType<typeof vi.fn>;

// The role names `gig role ls` lists, shipped roles first.
const GIG_ROLES = ["session", "worker", "review", "fast"];

// The dialog takes an explicit `server` prop (no SessionContext read since gsmu),
// so tests supply the target server directly — this is also what enables the
// cross-server-spawn assertion below.
function renderDialog(overrides?: { server?: string; onSpawned?: () => void; onClose?: () => void }) {
  const server = overrides?.server ?? "work";
  const onSpawned = overrides?.onSpawned ?? vi.fn();
  const onClose = overrides?.onClose ?? vi.fn();
  render(
    <SpawnAgentDialog server={server} session="mysess" onSpawned={onSpawned} onClose={onClose} />,
  );
  return { onSpawned, onClose };
}

describe("SpawnAgentDialog", () => {
  beforeEach(() => {
    getRiffPresets.mockReset();
    getGigPresets.mockReset();
    showGigPreset.mockReset();
    spawnRiff.mockReset();
    getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES });
    getGigPresets.mockResolvedValue({ installed: false });
    showGigPreset.mockRejectedValue(new Error("unscripted"));
    spawnRiff.mockResolvedValue({ server: "work", session: "mysess", window: "riff-x", windowId: "@9" });
  });
  afterEach(cleanup);

  it("titles the dialog with the target session and fetches the preflight on open", async () => {
    renderDialog();
    expect(screen.getByRole("dialog", { name: "Spawn agent in mysess" })).toBeInTheDocument();
    expect(screen.getByLabelText("Task")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /spawn/i })).toBeInTheDocument();
    await waitFor(() => expect(getRiffPresets).toHaveBeenCalledWith("work", "mysess"));
  });

  it("renders the Where radio (new worktree default), the Worktree field, and the Agent dropdown", async () => {
    renderDialog();
    // Where radio — new worktree is the default selection.
    const newWorktree = screen.getByRole("radio", { name: /new worktree/i });
    const thisCheckout = screen.getByRole("radio", { name: /this checkout/i });
    expect(newWorktree).toBeChecked();
    expect(thisCheckout).not.toBeChecked();
    // Worktree field visible in worktree mode.
    expect(screen.getByLabelText("Worktree name")).toBeInTheDocument();
    // Agent dropdown defaults to "session" once the roles arrive.
    expect(screen.getByText("Agent Role:")).toBeInTheDocument();
    await waitFor(() => expect((screen.getByLabelText("Agent role") as HTMLSelectElement).value).toBe("session"));
  });

  it("hides the Worktree field when 'this checkout' is selected", async () => {
    renderDialog();
    expect(screen.getByLabelText("Worktree name")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: /this checkout/i }));
    expect(screen.queryByLabelText("Worktree name")).not.toBeInTheDocument();
  });

  it("shows the RIFF PRESET dropdown only when riff presets are defined", async () => {
    getRiffPresets.mockResolvedValue({ riffPresets: [{ name: "ship", layout: "deck-h", paneCount: 2 }], roles: GIG_ROLES });
    renderDialog();
    await waitFor(() => expect(screen.getByLabelText("Riff preset")).toBeInTheDocument());
    expect(screen.getByRole("option", { name: /ship/i })).toBeInTheDocument();
  });

  it("does not render the RIFF PRESET dropdown when there are no riff presets", async () => {
    getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES });
    renderDialog();
    await waitFor(() => expect(getRiffPresets).toHaveBeenCalled());
    expect(screen.queryByLabelText("Riff preset")).not.toBeInTheDocument();
  });

  it("Enter from the task field submits with the trimmed task and worktree defaults", async () => {
    const { onSpawned, onClose } = renderDialog();
    const task = screen.getByLabelText("Task");
    fireEvent.change(task, { target: { value: "  fix the bug  " } });
    fireEvent.keyDown(task, { key: "Enter" });
    await waitFor(() =>
      expect(spawnRiff).toHaveBeenCalledWith("work", "mysess", {
        task: "fix the bug",
        riffPreset: undefined,
        where: "worktree",
        worktreeName: undefined,
        role: "session",
      }),
    );
    await waitFor(() => expect(onSpawned).toHaveBeenCalledWith("@9"));
    expect(onClose).toHaveBeenCalled();
  });

  it("submits checkout + a chosen role, dropping the worktree name", async () => {
    renderDialog();
    await waitFor(() => expect((screen.getByLabelText("Agent role") as HTMLSelectElement).value).toBe("session"));
    fireEvent.click(screen.getByRole("radio", { name: /this checkout/i }));
    fireEvent.change(screen.getByLabelText("Agent role"), { target: { value: "review" } });
    fireEvent.change(screen.getByLabelText("Task"), { target: { value: "explore" } });
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() =>
      expect(spawnRiff).toHaveBeenCalledWith("work", "mysess", {
        task: "explore",
        riffPreset: undefined,
        where: "checkout",
        worktreeName: undefined,
        role: "review",
      }),
    );
  });

  it("forwards a typed worktree name in worktree mode", async () => {
    renderDialog();
    fireEvent.change(screen.getByLabelText("Worktree name"), { target: { value: "my-agent" } });
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() =>
      expect(spawnRiff).toHaveBeenCalledWith("work", "mysess", {
        task: undefined,
        riffPreset: undefined,
        where: "worktree",
        worktreeName: "my-agent",
        role: "session",
      }),
    );
  });

  it("empty task submits as a blank session (task arg undefined)", async () => {
    renderDialog();
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() =>
      expect(spawnRiff).toHaveBeenCalledWith("work", "mysess", expect.objectContaining({ task: undefined })),
    );
  });

  it("shows a busy pipeline label and disables the submit while spawning", async () => {
    let resolve!: (v: unknown) => void;
    spawnRiff.mockReturnValue(new Promise((r) => { resolve = r; }));
    renderDialog();
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() => expect(screen.getByText(/worktree → tab → agent/i)).toBeInTheDocument());
    expect(screen.getByRole("button", { name: /spawning/i })).toBeDisabled();
    resolve({ server: "work", session: "mysess", window: "riff-x", windowId: "@9" });
  });

  it("closes without navigating when the returned windowId is empty (best-effort backend)", async () => {
    // The backend windowId is best-effort — "" on a display-message resolve
    // failure. An empty id must NOT navigate (would hit a junk /$server/@ URL);
    // the dialog closes and the SSE stream surfaces the new row.
    spawnRiff.mockResolvedValue({ server: "work", session: "mysess", window: "riff-x", windowId: "" });
    const { onSpawned, onClose } = renderDialog();
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(onSpawned).not.toHaveBeenCalled();
  });

  it("renders a 400/500 error in-dialog and keeps the dialog open", async () => {
    spawnRiff.mockRejectedValue(new Error("The session's working directory is not inside a git repository"));
    const { onClose, onSpawned } = renderDialog();
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() =>
      expect(screen.getByText(/not inside a git repository/i)).toBeInTheDocument(),
    );
    expect(onClose).not.toHaveBeenCalled();
    expect(onSpawned).not.toHaveBeenCalled();
    // Submit is re-enabled for correction.
    expect(screen.getByRole("button", { name: /^spawn$/i })).not.toBeDisabled();
  });

  it("falls back to the session role when the preflight fetch fails", async () => {
    getRiffPresets.mockRejectedValue(new Error("non-repo cwd"));
    renderDialog();
    // Agent dropdown still has a usable "session" option and no preset dropdown.
    await waitFor(() => expect(getRiffPresets).toHaveBeenCalled());
    expect((screen.getByLabelText("Agent role") as HTMLSelectElement).value).toBe("session");
    expect(screen.queryByLabelText("Riff preset")).not.toBeInTheDocument();
  });

  // gig missing or failing: the backend returns `roles: []`, which hides the
  // Agent Role field entirely and omits `role` from the POST body.
  it("hides the Agent Role field when the fetched roles are empty (gig missing)", async () => {
    getRiffPresets.mockResolvedValue({ riffPresets: [], roles: [] });
    renderDialog();
    await waitFor(() => expect(getRiffPresets).toHaveBeenCalled());
    // The field is absent entirely — no label, no control.
    await waitFor(() => expect(screen.queryByLabelText("Agent role")).not.toBeInTheDocument());
    // Task-only spawn still works (the field's absence doesn't block it).
    expect(screen.getByLabelText("Task")).toBeInTheDocument();
  });

  it("omits role from the POST body when the Agent Role field is hidden", async () => {
    getRiffPresets.mockResolvedValue({ riffPresets: [], roles: [] });
    renderDialog();
    await waitFor(() => expect(screen.queryByLabelText("Agent role")).not.toBeInTheDocument());
    fireEvent.change(screen.getByLabelText("Task"), { target: { value: "do it" } });
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() =>
      expect(spawnRiff).toHaveBeenCalledWith("work", "mysess", {
        task: "do it",
        riffPreset: undefined,
        where: "worktree",
        worktreeName: undefined,
        role: undefined,
      }),
    );
  });

  // gsmu: the dialog runs preflight + spawn against the passed `server` prop
  // (not the current route server), which is what makes cross-server spawn from
  // the sidebar work.
  it("uses the passed target server for preflight and spawn (cross-server)", async () => {
    renderDialog({ server: "otherbox" });
    await waitFor(() => expect(getRiffPresets).toHaveBeenCalledWith("otherbox", "mysess"));
    fireEvent.change(screen.getByLabelText("Task"), { target: { value: "cross" } });
    fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
    await waitFor(() =>
      expect(spawnRiff).toHaveBeenCalledWith("otherbox", "mysess", expect.objectContaining({ task: "cross" })),
    );
  });

  describe("Agent preset field", () => {
    const PRESETS = [
      { name: "claude", description: "All roles on Claude", source: "built-in" },
      { name: "codex-review", description: "Only the review role on Codex", source: "built-in" },
    ];

    it("is hidden when the preflight carries no agent presets", async () => {
      renderDialog();
      await waitFor(() => expect(getRiffPresets).toHaveBeenCalled());
      expect(screen.queryByLabelText("Agent preset")).not.toBeInTheDocument();
    });

    it("labels the inherit option with the machine setting when nothing is inherited", async () => {
      getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES, agentPresets: PRESETS });
      renderDialog();
      const select = (await screen.findByLabelText("Agent preset")) as HTMLSelectElement;
      expect(select.selectedOptions[0].textContent).toBe("Default (machine setting)");
      expect(Array.from(select.options).map((o) => o.textContent)).toEqual([
        "Default (machine setting)",
        "claude — All roles on Claude",
        "codex-review — Only the review role on Codex",
        "none — no preset, even the machine default",
      ]);
    });

    it.each([
      ["group", "Group default: codex-review"],
      ["workspace", "Workspace default: codex-review"],
    ] as const)("labels the inherit option with the %s default", async (from, label) => {
      getRiffPresets.mockResolvedValue({
        riffPresets: [],
        roles: GIG_ROLES,
        agentPresets: PRESETS,
        agentPresetInherited: { name: "codex-review", from },
      });
      renderDialog();
      const select = (await screen.findByLabelText("Agent preset")) as HTMLSelectElement;
      expect(select.selectedOptions[0].textContent).toBe(label);
    });

    it("sends no agent preset while the inherit option is selected", async () => {
      getRiffPresets.mockResolvedValue({
        riffPresets: [],
        roles: GIG_ROLES,
        agentPresets: PRESETS,
        agentPresetInherited: { name: "codex-review", from: "group" },
      });
      renderDialog();
      await screen.findByLabelText("Agent preset");
      fireEvent.click(screen.getByRole("button", { name: /spawn/i }));
      await waitFor(() => expect(spawnRiff).toHaveBeenCalled());
      expect(spawnRiff.mock.calls[0][2].agentPreset).toBeUndefined();
    });

    it("sends an explicit pick, including none", async () => {
      getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES, agentPresets: PRESETS });
      renderDialog();
      const select = await screen.findByLabelText("Agent preset");
      fireEvent.change(select, { target: { value: "claude" } });
      fireEvent.click(screen.getByRole("button", { name: /spawn/i }));
      await waitFor(() => expect(spawnRiff).toHaveBeenCalledTimes(1));
      expect(spawnRiff.mock.calls[0][2].agentPreset).toBe("claude");
    });

    it("sends none when the none option is picked", async () => {
      getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES, agentPresets: PRESETS });
      renderDialog();
      const select = await screen.findByLabelText("Agent preset");
      fireEvent.change(select, { target: { value: "none" } });
      fireEvent.click(screen.getByRole("button", { name: /spawn/i }));
      await waitFor(() => expect(spawnRiff).toHaveBeenCalledTimes(1));
      expect(spawnRiff.mock.calls[0][2].agentPreset).toBe("none");
    });
  });

  describe("Approval mode field", () => {
    const GIG_DOC: Extract<client.GigPresetsDocument, { installed: true }> = {
      installed: true,
      machine_default: "claude",
      presets: [
        { name: "claude", source: "shipped", builtin: true, default: true, session: { cli: "claude", model: "opus", effort: "high" } },
        { name: "codex", source: "shipped", builtin: false, default: false, session: { cli: "codex", model: "gpt-6", effort: "high" } },
        { name: "pi-gemini", source: "shipped", builtin: false, default: false, session: { cli: "pi", model: "gemini", effort: "high" } },
      ],
      roles: [
        { name: "session", source: "shipped", by: [], about: "" },
        { name: "review", source: "shipped", by: [], about: "" },
      ],
      clis: [
        { name: "claude", source: "shipped", can: { run: true, approval: ["bypass", "ask", "plan"], resume: true, native: true } },
        { name: "codex", source: "shipped", can: { run: true, approval: ["bypass", "ask"], resume: true, native: false } },
        { name: "pi", source: "shipped", can: { run: true, approval: ["bypass"], resume: true, native: false } },
      ],
    };

    const AGENT_PRESETS = [
      { name: "claude", source: "shipped", session: { cli: "claude", model: "opus", effort: "high" } },
      { name: "codex", source: "shipped", session: { cli: "codex", model: "gpt-6", effort: "high" } },
      { name: "pi-gemini", source: "shipped", session: { cli: "pi", model: "gemini", effort: "high" } },
    ];

    it("hides Approval selector when gig is absent", async () => {
      getGigPresets.mockResolvedValue({ installed: false });
      renderDialog();
      await waitFor(() => expect(getGigPresets).toHaveBeenCalled());
      expect(screen.queryByRole("radiogroup", { name: "Approval mode" })).not.toBeInTheDocument();
    });

    it("shows 3 modes for claude (bypass default), 2 for codex, and hides for single-mode pi", async () => {
      getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES, agentPresets: AGENT_PRESETS });
      getGigPresets.mockResolvedValue(GIG_DOC);
      renderDialog();

      const group = await screen.findByRole("radiogroup", { name: "Approval mode" });
      expect(group).toBeInTheDocument();
      expect(screen.getByRole("radio", { name: "bypass" })).toHaveAttribute("aria-checked", "true");
      expect(screen.getByRole("radio", { name: "ask" })).toHaveAttribute("aria-checked", "false");
      expect(screen.getByRole("radio", { name: "plan" })).toHaveAttribute("aria-checked", "false");

      // Switch to codex -> only bypass and ask shown.
      fireEvent.change(screen.getByLabelText("Agent preset"), { target: { value: "codex" } });
      await waitFor(() => expect(screen.queryByRole("radio", { name: "plan" })).not.toBeInTheDocument());
      expect(screen.getByRole("radio", { name: "bypass" })).toBeInTheDocument();
      expect(screen.getByRole("radio", { name: "ask" })).toBeInTheDocument();

      // Switch to pi-gemini -> Approval selector hidden completely.
      fireEvent.change(screen.getByLabelText("Agent preset"), { target: { value: "pi-gemini" } });
      await waitFor(() => expect(screen.queryByRole("radiogroup", { name: "Approval mode" })).not.toBeInTheDocument());
    });

    it("resets unsupported approval mode to bypass on preset or role change and submits chosen mode", async () => {
      getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES, agentPresets: AGENT_PRESETS });
      getGigPresets.mockResolvedValue(GIG_DOC);
      showGigPreset.mockResolvedValue({
        name: "claude",
        source: "shipped",
        default: true,
        editable: false,
        roles: {},
        applies: {
          session: { cli: "claude", model: "opus", effort: "high" },
          review: { cli: "codex", model: "gpt-6", effort: "high" },
        },
        options: {},
      });

      renderDialog();
      await screen.findByRole("radiogroup", { name: "Approval mode" });

      // Pick "plan" on claude.
      fireEvent.click(screen.getByRole("radio", { name: "plan" }));
      expect(screen.getByRole("radio", { name: "plan" })).toHaveAttribute("aria-checked", "true");

      // Switch role to review (resolved to codex via showGigPreset) -> plan unsupported, resets to bypass.
      fireEvent.change(screen.getByLabelText("Agent role"), { target: { value: "review" } });
      await waitFor(() => expect(screen.queryByRole("radio", { name: "plan" })).not.toBeInTheDocument());
      expect(screen.getByRole("radio", { name: "bypass" })).toHaveAttribute("aria-checked", "true");

      // Pick "ask" and submit -> sends approval: "ask".
      fireEvent.click(screen.getByRole("radio", { name: "ask" }));
      fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
      await waitFor(() => expect(spawnRiff).toHaveBeenCalledTimes(1));
      expect(spawnRiff.mock.calls[0][2].approval).toBe("ask");
    });

    it("omits approval when default bypass is kept", async () => {
      getRiffPresets.mockResolvedValue({ riffPresets: [], roles: GIG_ROLES, agentPresets: AGENT_PRESETS });
      getGigPresets.mockResolvedValue(GIG_DOC);
      renderDialog();
      await screen.findByRole("radiogroup", { name: "Approval mode" });

      fireEvent.click(screen.getByRole("button", { name: /^spawn$/i }));
      await waitFor(() => expect(spawnRiff).toHaveBeenCalledTimes(1));
      expect(spawnRiff.mock.calls[0][2]).not.toHaveProperty("approval");
    });
  });
});
