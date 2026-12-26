import { describe, expect, it } from "vitest";
import type { BlockerCard, PlanIssue } from "@/api/client";
import { answerFor, EMPTY_SWEEP, releasedSince, sweepReducer, type SweepAction, type SweepState } from "./sweep";

function card(key: string, over: Partial<BlockerCard> = {}): BlockerCard {
  return {
    key,
    title: key,
    url: "",
    kind: "decision",
    type: "decision",
    unlock_count: 1,
    reason: "",
    question: key,
    options: [
      { label: "Ship both", detail: "", recommended: true, source: key },
      { label: "Sidebar only", detail: "", recommended: false, source: key },
    ],
    upstream: [],
    actions: ["answer", "chart"],
    ...over,
  };
}

function issue(identifier: string, canonical_state: string): PlanIssue {
  return { identifier, title: identifier, url: "", kind: "build", canonical_state, tabs: [], pr: null };
}

function run(state: SweepState, ...actions: SweepAction[]): SweepState {
  return actions.reduce(sweepReducer, state);
}

const listing = (...keys: string[]): SweepAction => ({ type: "refetch", cards: keys.map((k) => card(k)), issues: [] });
const loaded = (...keys: string[]) => run(EMPTY_SWEEP, listing(...keys));
const woke = (loop: boolean) => ({ woke: [{ workspace: "p2p", loop }], unreadable: [] });

describe("sweepReducer", () => {
  it("keeps the frontier's order and moves a skipped card to the end", () => {
    const state = run(loaded("A", "B", "C"), { type: "skip", key: "A" });
    expect(state.order).toEqual(["B", "C", "A"]);
  });

  it("keeps the card being typed on, drops cards cleared elsewhere and appends new ones", () => {
    const typing = run(loaded("A", "B", "C"), { type: "skip", key: "A" }, { type: "text", key: "B", text: "half" });
    const state = run(typing, listing("A", "B", "D"));
    expect(state.order).toEqual(["B", "A", "D"]);
    expect(state.drafts.B.text).toBe("half");
    // Even the card on screen survives being cleared elsewhere.
    expect(run(state, listing("A", "D")).order[0]).toBe("B");
  });

  it("advances at once on save and hides the card until the plan agrees", () => {
    const saving = run(loaded("A", "B"), { type: "save", key: "A" });
    expect(saving.order).toEqual(["B"]);
    expect(run(saving, listing("A", "B")).order).toEqual(["B"]);

    const saved = run(saving, { type: "saved", key: "A", wakes: woke(true) });
    expect(run(saved, listing("A", "B")).order).toEqual(["B"]);
    // Once unlisted it is forgotten, so it may block again later.
    expect(run(saved, listing("B"), listing("B", "A")).order).toEqual(["B", "A"]);
    expect(saved.cleared).toBe(1);
  });

  it("forgets a write the plan had already dropped when it was confirmed", () => {
    const saving = run(loaded("A", "B"), { type: "save", key: "A" }, listing("B"));
    const saved = run(saving, { type: "saved", key: "A", wakes: woke(true) });
    expect(run(saved, listing("B", "A")).order).toEqual(["B", "A"]);
  });

  it("keeps drafts over a close and drops them for another plan", () => {
    const typing = run(loaded("A"), { type: "text", key: "A", text: "half" });
    const closed = run(typing, { type: "close" });
    expect(closed.order).toEqual([]);
    expect(run(closed, listing("A")).drafts.A.text).toBe("half");
    const swept = run(typing, { type: "plan", slug: "abc" });
    expect(swept.drafts.A.text).toBe("half");
    expect(run(swept, { type: "plan", slug: "abc" })).toBe(swept);
    expect(run(swept, { type: "plan", slug: "def" })).toEqual({ ...EMPTY_SWEEP, plan: "def" });
  });

  it("brings a failed card back with its error and text", () => {
    const state = run(
      loaded("A", "B"),
      { type: "text", key: "A", text: "because" },
      { type: "save", key: "A" },
      { type: "failed", key: "A", error: "Linear is down" },
    );
    expect(state.order).toEqual(["A", "B"]);
    expect(state.errors.A).toBe("Linear is down");
    expect(state.drafts.A.text).toBe("because");
  });

  it("does not take the screen from a card being written on", () => {
    const state = run(
      loaded("A", "B", "C"),
      { type: "save", key: "A" },
      { type: "text", key: "B", text: "half" },
      { type: "failed", key: "A", error: "x" },
    );
    expect(state.order).toEqual(["B", "A", "C"]);
  });

  it("remembers workspaces without a loop once", () => {
    const state = run(
      loaded("A", "B"),
      { type: "save", key: "A" },
      { type: "saved", key: "A", wakes: woke(false) },
      { type: "save", key: "B" },
      { type: "saved", key: "B", wakes: woke(false) },
    );
    expect(state.loopless).toEqual(["p2p"]);
  });

  it("lists what started since the sweep opened", () => {
    const state = run(EMPTY_SWEEP, { type: "refetch", cards: [], issues: [issue("X-1", "In Progress")] });
    const now = [issue("X-1", "In Progress"), issue("X-2", "In Review"), issue("X-3", "Ready")];
    expect(releasedSince(state, now).map((i) => i.identifier)).toEqual(["X-2"]);
  });

  it("focuses a requested card immediately or on subsequent refetch", () => {
    const immediate = run(loaded("A", "B", "C"), { type: "focus", key: "C" });
    expect(immediate.order).toEqual(["C", "A", "B"]);

    const deferred = run(EMPTY_SWEEP, { type: "focus", key: "B" }, listing("A", "B", "C"));
    expect(deferred.order).toEqual(["B", "A", "C"]);
    expect(deferred.pendingFocus).toBeNull();
  });
});

describe("answerFor", () => {
  it("takes the recommended option until the human chooses", () => {
    expect(answerFor(card("A"), undefined)).toEqual({ result: "- **Outcome:** Ship both", gist: "Ship both" });
    expect(answerFor(card("A"), { option: "Sidebar only", text: "for now\nrevisit" })).toEqual({
      result: "- **Outcome:** Sidebar only\n- **Notes:** for now\n  revisit",
      gist: "Sidebar only",
    });
  });

  it("uses the text as a custom answer", () => {
    expect(answerFor(card("A"), { option: null, text: " Wait a week\nthen ship " })).toEqual({
      result: "- **Outcome:** Wait a week\n  then ship",
      gist: "Wait a week",
    });
    expect(answerFor(card("A"), { option: null, text: "  " })).toBeNull();
    expect(answerFor(card("A", { options: [] }), undefined)).toBeNull();
  });
});
