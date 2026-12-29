import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { TestSettingsDialogProvider } from "@/test-utils/settings-dialog";
import { serializeSettingsAddress, SETTINGS_PLACES } from "@/lib/settings-address";

// Visible in-context controls must emit the same Settings place as their
// palette twins. Each test clicks the real control under the test Settings
// provider and compares the emitted `settings` value with the palette's.

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => vi.fn(),
}));
vi.mock("@/api/client", async (importActual) => ({
  ...(await importActual<typeof import("@/api/client")>()),
  getDaemonAutostart: vi.fn().mockResolvedValue({ supported: true, summary: "on (boot)", platform: "linux" }),
}));

import { HostSwatchPopover } from "@/components/host-swatch-popover";
import { SystemCard } from "@/components/system-card";
import { ThemeProvider } from "@/contexts/theme-context";
import { StandaloneSessionContextProvider } from "@/contexts/session-context";
import { ToastProvider } from "@/components/toast";

let emitted: string | undefined;

function renderWithSettings(node: ReactNode) {
  emitted = undefined;
  return render(
    <ToastProvider>
      <TestSettingsDialogProvider onSearchChange={(search) => { emitted = search.settings; }}>
        {node}
      </TestSettingsDialogProvider>
    </ToastProvider>,
  );
}

beforeEach(() => {
  vi.stubGlobal("matchMedia", vi.fn().mockReturnValue({
    matches: true,
    media: "(prefers-color-scheme: dark)",
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    dispatchEvent: vi.fn(),
    onchange: null,
  }));
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("in-context Settings links match their palette twins", () => {
  it("the System card's autostart Settings link opens the autostart row", async () => {
    renderWithSettings(
      <StandaloneSessionContextProvider
        value={{ daemonVersion: "3.9.1", daemonStarted: null, daemonPort: null, sessionsByServer: new Map() }}
      >
        <SystemCard />
      </StandaloneSessionContextProvider>,
    );
    await waitFor(() => expect(screen.getByTestId("system-card-autostart")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    expect(emitted).toBe(serializeSettingsAddress(SETTINGS_PLACES.autostart));
  });

  it("HostSwatchPopover's More in Settings link opens the hostColor row", () => {
    const onClose = vi.fn();
    renderWithSettings(
      <ThemeProvider>
        <HostSwatchPopover onSelect={vi.fn()} onClose={onClose} />
      </ThemeProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "More in Settings" }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(emitted).toBe(serializeSettingsAddress(SETTINGS_PLACES.hostColor));
  });
});
