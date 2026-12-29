import { describe, it, expect } from "vitest";
import { TERMINAL_FIND_OPEN_EVENT } from "@/lib/terminal-find";

describe("terminal-find", () => {
  it("exports the open-event name", () => {
    expect(TERMINAL_FIND_OPEN_EVENT).toBe("terminal-find:open");
  });
});
