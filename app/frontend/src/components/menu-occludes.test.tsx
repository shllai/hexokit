import { describe, it, expect, vi, afterEach, beforeEach } from "vitest";
import { render, screen, fireEvent, cleanup } from "@testing-library/react";
import { TtyOverflowMenu } from "./minimal-terminal";
import { DetailsPopover } from "./details-popover";
import { WebOverflowMenu } from "./web-overflow-menu";
import { ComposeHistoryFlyout } from "./compose-history-flyout";
import { _resetForTests, count, isModalOpen, isOccludingOpen } from "@/lib/overlay-presence";

// Click-opened menus register `transient` with the overlay-presence registry
// so a native web guest composited above the DOM hides while one is open.
// These cases prove acquire-on-open / release-on-close for a representative
// spread of live menus and popovers.
vi.mock("@/api/client", () => ({
  openInApp: vi.fn().mockResolvedValue({ ok: true }),
}));

describe("menu overlay-presence registration", () => {
  beforeEach(() => {
    localStorage.clear();
    _resetForTests();
  });

  afterEach(() => {
    cleanup();
    _resetForTests();
  });

  it("TtyOverflowMenu holds a transient count from open to close", () => {
    render(<TtyOverflowMenu onFind={vi.fn()} />);
    expect(count("transient")).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "More terminal actions" }));
    expect(screen.getByRole("menu", { name: "More terminal actions" })).toBeInTheDocument();
    expect(count("transient")).toBe(1);
    expect(isOccludingOpen()).toBe(true);
    expect(isModalOpen()).toBe(false);

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(count("transient")).toBe(0);
    expect(isOccludingOpen()).toBe(false);
  });

  it("DetailsPopover holds a transient count from open to close", () => {
    render(
      <DetailsPopover label="Agent details" name="Claude" trigger={<span>Claude</span>}>
        <div>Details</div>
      </DetailsPopover>,
    );
    expect(count("transient")).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "Agent details: Claude" }));
    expect(screen.getByRole("dialog", { name: "Agent details" })).toBeInTheDocument();
    expect(count("transient")).toBe(1);

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(count("transient")).toBe(0);
  });

  it("WebOverflowMenu registers for its whole mount (it mounts only while open)", () => {
    const anchorRef = { current: null };
    const { unmount } = render(
      <WebOverflowMenu
        anchorRef={anchorRef}
        supports={{ history: true, find: true, meta: true, zoomGestures: false, devtools: false }}
        canGoBack={false}
        canGoForward={false}
        mobile={false}
        zoom={1}
        onZoom={vi.fn()}
        onBack={vi.fn()}
        onForward={vi.fn()}
        onFind={vi.fn()}
        onOpenExternal={vi.fn()}
        onInspect={vi.fn()}
        onClose={vi.fn()}
      />,
    );
    expect(count("transient")).toBe(1);
    expect(isOccludingOpen()).toBe(true);

    unmount();
    expect(count("transient")).toBe(0);
    expect(isOccludingOpen()).toBe(false);
  });

  it("ComposeHistoryFlyout registers for its whole mount (it mounts only while open)", () => {
    const anchor = document.createElement("button");
    document.body.appendChild(anchor);
    const { unmount } = render(
      <ComposeHistoryFlyout
        anchor={anchor}
        entries={["ls -la"]}
        onSelect={vi.fn()}
        onClose={vi.fn()}
      />,
    );
    expect(count("transient")).toBe(1);

    unmount();
    expect(count("transient")).toBe(0);
    anchor.remove();
  });
});
