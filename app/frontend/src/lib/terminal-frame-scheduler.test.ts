import { describe, expect, it, vi } from "vitest";
import {
  MULTI_STREAM_SLICE_BYTES,
  SINGLE_STREAM_SLICE_BYTES,
  TerminalFrameScheduler,
} from "./terminal-frame-scheduler";

function createTestHarness(frameBudgetMs = 2) {
  let timeMs = 0;
  let nextId = 1;
  const scheduled = new Map<number, () => void>();
  const requestFrame = vi.fn((cb: () => void) => {
    const id = nextId++;
    scheduled.set(id, cb);
    return id;
  });
  const cancelFrame = vi.fn((id: number) => {
    scheduled.delete(id);
  });

  const scheduler = new TerminalFrameScheduler({
    frameBudgetMs,
    now: () => timeMs,
    requestFrame,
    cancelFrame,
  });

  const runNextFrame = () => {
    const first = scheduled.entries().next();
    if (first.done) return false;
    const [id, cb] = first.value;
    scheduled.delete(id);
    cb();
    return true;
  };

  return {
    scheduler,
    requestFrame,
    cancelFrame,
    scheduled,
    advanceTime: (ms: number) => {
      timeMs += ms;
    },
    runNextFrame,
  };
}

describe("TerminalFrameScheduler", () => {
  it("coalesces multiple dirty streams into a single requestAnimationFrame callback", () => {
    const h = createTestHarness();
    const calls: string[] = [];
    const s1 = h.scheduler.register({
      flushSlice: (maxBytes) => {
        calls.push(`s1:${maxBytes}`);
        return { outcome: "flushed", hasMore: false };
      },
    });
    const s2 = h.scheduler.register({
      flushSlice: (maxBytes) => {
        calls.push(`s2:${maxBytes}`);
        return { outcome: "flushed", hasMore: false };
      },
    });

    h.scheduler.markDirty(s1);
    h.scheduler.markDirty(s2);

    expect(h.requestFrame).toHaveBeenCalledTimes(1);
    expect(h.runNextFrame()).toBe(true);
    expect(calls).toEqual([
      `s1:${MULTI_STREAM_SLICE_BYTES}`,
      `s2:${MULTI_STREAM_SLICE_BYTES}`,
    ]);
    expect(h.scheduled.size).toBe(0);
  });

  it("gives a single dirty stream the full 64 KiB slice quantum", () => {
    const h = createTestHarness();
    const seenMaxBytes: number[] = [];
    const s1 = h.scheduler.register({
      flushSlice: (maxBytes) => {
        seenMaxBytes.push(maxBytes);
        return { outcome: "flushed", hasMore: false };
      },
    });
    h.scheduler.register({
      flushSlice: () => ({ outcome: "drained", hasMore: false }),
    });

    h.scheduler.markDirty(s1);
    h.runNextFrame();

    expect(seenMaxBytes).toEqual([SINGLE_STREAM_SLICE_BYTES]);
  });

  it("services prioritized focused stream ahead of busy neighbors", () => {
    const h = createTestHarness();
    const order: string[] = [];
    let focused = false;

    const neighborA = h.scheduler.register({
      flushSlice: () => {
        order.push("A");
        return { outcome: "flushed", hasMore: false };
      },
    });
    const focusedStream = h.scheduler.register({
      getPriority: () => (focused ? 2 : 0),
      flushSlice: () => {
        order.push("focused");
        return { outcome: "flushed", hasMore: false };
      },
    });
    const neighborB = h.scheduler.register({
      flushSlice: () => {
        order.push("B");
        return { outcome: "flushed", hasMore: false };
      },
    });

    focused = true;
    h.scheduler.markDirty(neighborA);
    h.scheduler.markDirty(neighborB);
    h.scheduler.markDirty(focusedStream);
    h.runNextFrame();

    expect(order).toEqual(["focused", "A", "B"]);
  });

  it("stops when the frame budget is exhausted and rotates round-robin cursor across frames without starving any neighbor", () => {
    const h = createTestHarness(2);
    const serviced: string[] = [];
    const remaining = new Map<string, number>([
      ["n1", 2],
      ["n2", 2],
      ["n3", 2],
      ["n4", 2],
    ]);

    const registerNeighbor = (name: string) =>
      h.scheduler.register({
        flushSlice: () => {
          serviced.push(name);
          h.advanceTime(1.1); // 2 slices = 2.2 ms >= 2 ms budget
          const left = (remaining.get(name) ?? 0) - 1;
          remaining.set(name, left);
          return { outcome: "flushed", hasMore: left > 0 };
        },
      });

    const ids = ["n1", "n2", "n3", "n4"].map(registerNeighbor);
    for (const id of ids) h.scheduler.markDirty(id);

    // Frame 1: services n1 (1.1 ms) and n2 (2.2 ms >= 2 ms) then yields.
    h.runNextFrame();
    expect(serviced).toEqual(["n1", "n2"]);
    expect(h.scheduler.dirtyCount()).toBe(4);
    expect(h.scheduled.size).toBe(1);

    // Frame 2: resumes from n3, then n4 (not restarting at n1).
    h.runNextFrame();
    expect(serviced).toEqual(["n1", "n2", "n3", "n4"]);

    // Frame 3 & Frame 4 complete the remaining slice for each neighbor.
    h.runNextFrame();
    h.runNextFrame();
    expect(serviced).toEqual(["n1", "n2", "n3", "n4", "n1", "n2", "n3", "n4"]);
    expect(h.scheduler.dirtyCount()).toBe(0);
    expect(h.scheduled.size).toBe(0);
  });

  it("executes at least one slice per frame even if a single slice exceeds the budget", () => {
    const h = createTestHarness(1);
    const runs: number[] = [];
    const s1 = h.scheduler.register({
      flushSlice: () => {
        h.advanceTime(5);
        runs.push(1);
        return { outcome: "flushed", hasMore: runs.length < 2 };
      },
    });

    h.scheduler.markDirty(s1);
    h.runNextFrame();
    expect(runs).toEqual([1]);
    expect(h.scheduled.size).toBe(1);

    h.runNextFrame();
    expect(runs).toEqual([1, 1]);
    expect(h.scheduled.size).toBe(0);
  });

  it("handles yield, backpressure, clearDirty, and unregister with clean rAF cancellation", () => {
    const h = createTestHarness(2);
    let yieldedOnce = false;
    const events: string[] = [];

    const s1 = h.scheduler.register({
      flushSlice: () => {
        if (!yieldedOnce) {
          yieldedOnce = true;
          events.push("s1:yield");
          return { outcome: "yielded", hasMore: true };
        }
        events.push("s1:backpressured");
        return { outcome: "backpressured", hasMore: false };
      },
    });
    const s2 = h.scheduler.register({
      flushSlice: () => {
        events.push("s2:flushed");
        return { outcome: "flushed", hasMore: false };
      },
    });

    h.scheduler.markDirty(s1);
    h.scheduler.markDirty(s2);
    h.runNextFrame();
    // s1 yielded (remains dirty without consuming budget), s2 flushed.
    expect(events).toEqual(["s1:yield", "s2:flushed"]);
    expect(h.scheduler.dirtyCount()).toBe(1);

    h.runNextFrame();
    expect(events).toEqual(["s1:yield", "s2:flushed", "s1:backpressured"]);
    expect(h.scheduler.dirtyCount()).toBe(0);
    expect(h.scheduled.size).toBe(0);

    // Unregistering the only dirty stream cancels the pending rAF.
    h.scheduler.markDirty(s2);
    expect(h.scheduler.isScheduled()).toBe(true);
    h.scheduler.unregister(s2);
    expect(h.cancelFrame).toHaveBeenCalledTimes(1);
    expect(h.scheduler.isScheduled()).toBe(false);
  });
});
