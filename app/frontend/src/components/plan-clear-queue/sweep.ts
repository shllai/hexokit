/**
 * One pass through the Clear Queue: its own order, the drafts, and the saves in
 * flight. A refetch updates this state; only another plan resets it.
 */
import type { BlockerCard, BlockerOption, PlanIssue, PlanWakes } from "@/api/client";

/** `option` is the chosen label, `null` for a custom answer, and `undefined`
 *  until the human picks. `text` is the custom answer, or a note on a choice. */
export type Draft = { option?: string | null; text: string };

export type SweepState = {
  /** The plan being swept; a read that briefly lacks it changes nothing. */
  plan: string | null;
  /** Keys still to be read, the card on screen first. */
  order: string[];
  cards: Record<string, BlockerCard>;
  /** Keys the latest refetch listed. */
  listed: string[];
  drafts: Record<string, Draft>;
  /** Keys whose write is in flight. */
  pending: string[];
  /** Keys written in this sweep, until a refetch stops listing them. */
  written: string[];
  /** How many writes landed in this sweep. */
  cleared: number;
  errors: Record<string, string>;
  /** Workspaces a write woke that have no running loop. */
  loopless: string[];
  /** Issues already started when the sweep first saw the plan. */
  startedAtOpen: string[] | null;
  /** Key requested by `openQueue(focusKey)` before cards arrived. */
  pendingFocus?: string | null;
};

export type SweepAction =
  | { type: "refetch"; cards: BlockerCard[]; issues: PlanIssue[] }
  | { type: "focus"; key: string | null }
  | { type: "choose"; key: string; option: string | null }
  | { type: "text"; key: string; text: string }
  | { type: "save"; key: string }
  | { type: "saved"; key: string; wakes: PlanWakes }
  | { type: "failed"; key: string; error: string }
  | { type: "skip"; key: string }
  | { type: "close" }
  | { type: "plan"; slug: string };

export const EMPTY_SWEEP: SweepState = {
  plan: null,
  order: [],
  cards: {},
  listed: [],
  drafts: {},
  pending: [],
  written: [],
  cleared: 0,
  errors: {},
  loopless: [],
  startedAtOpen: null,
};

const STARTED_STATES = new Set(["In Progress", "In Review"]);

function startedKeys(issues: PlanIssue[]): string[] {
  return issues.filter((i) => STARTED_STATES.has(i.canonical_state)).map((i) => i.identifier);
}

/** Issues that started since the sweep first saw the plan. */
export function releasedSince(state: SweepState, issues: PlanIssue[]): PlanIssue[] {
  if (state.startedAtOpen === null) return [];
  const before = new Set(state.startedAtOpen);
  return issues.filter((i) => STARTED_STATES.has(i.canonical_state) && !before.has(i.identifier));
}

function without(keys: string[], key: string): string[] {
  return keys.filter((k) => k !== key);
}

function omit<T>(record: Record<string, T>, key: string): Record<string, T> {
  const next = { ...record };
  delete next[key];
  return next;
}

function refetch(state: SweepState, cards: BlockerCard[], issues: PlanIssue[]): SweepState {
  const listed = new Map(cards.map((c) => [c.key, c]));
  // A written card leaves the list only once the refetch agrees, so it can
  // come back later as a new blocker.
  const written = state.written.filter((k) => listed.has(k));
  const gone = new Set([...written, ...state.pending]);
  // The card on screen stays even when cleared elsewhere: its text is the
  // human's, and saving it reports what happened.
  let order = state.order.filter((key, i) => !gone.has(key) && (i === 0 || listed.has(key)));
  const known = new Set([...order, ...gone]);
  for (const card of cards) {
    if (!known.has(card.key)) order.push(card.key);
  }
  let pendingFocus = state.pendingFocus ?? null;
  if (pendingFocus && order.includes(pendingFocus)) {
    order = [pendingFocus, ...without(order, pendingFocus)];
    pendingFocus = null;
  }
  return {
    ...state,
    order,
    written,
    listed: [...listed.keys()],
    cards: { ...state.cards, ...Object.fromEntries(listed) },
    startedAtOpen: state.startedAtOpen ?? startedKeys(issues),
    pendingFocus,
  };
}

function failed(state: SweepState, key: string, error: string): SweepState {
  if (!state.pending.includes(key)) return state;
  const [current, ...rest] = state.order;
  const draft = current === undefined ? undefined : state.drafts[current];
  // It comes straight back unless the human is already writing on the next one.
  const order = draft?.text ? [current, key, ...rest] : [key, ...state.order];
  return {
    ...state,
    order,
    pending: without(state.pending, key),
    errors: { ...state.errors, [key]: error },
  };
}

export function sweepReducer(state: SweepState, action: SweepAction): SweepState {
  switch (action.type) {
    case "refetch":
      return refetch(state, action.cards, action.issues);
    case "focus": {
      if (!action.key) return { ...state, pendingFocus: null };
      if (state.order.includes(action.key)) {
        return {
          ...state,
          order: [action.key, ...without(state.order, action.key)],
          pendingFocus: null,
        };
      }
      return { ...state, pendingFocus: action.key };
    }
    case "choose":
    case "text": {
      const draft = state.drafts[action.key] ?? { text: "" };
      const next = action.type === "choose" ? { ...draft, option: action.option } : { ...draft, text: action.text };
      return { ...state, drafts: { ...state.drafts, [action.key]: next } };
    }
    case "save":
      return {
        ...state,
        order: without(state.order, action.key),
        pending: [...state.pending, action.key],
        errors: omit(state.errors, action.key),
      };
    case "saved":
      if (!state.pending.includes(action.key)) return state;
      return {
        ...state,
        pending: without(state.pending, action.key),
        // The refetch may have arrived before the response did.
        written: state.listed.includes(action.key) ? [...state.written, action.key] : state.written,
        cleared: state.cleared + 1,
        drafts: omit(state.drafts, action.key),
        loopless: [
          ...new Set([...state.loopless, ...action.wakes.woke.filter((w) => !w.loop).map((w) => w.workspace)]),
        ],
      };
    case "failed":
      return failed(state, action.key, action.error);
    case "skip":
      return state.order.length > 1
        ? { ...state, order: [...without(state.order, action.key), action.key] }
        : state;
    // The next opening reads the queue in the frontier's order again; drafts
    // and writes in flight stay.
    case "close":
      return { ...state, order: [], cleared: 0, loopless: [], startedAtOpen: null, pendingFocus: null };
    case "plan":
      if (state.plan === action.slug) return state;
      return { ...(state.plan === null ? state : EMPTY_SWEEP), plan: action.slug };
  }
}

export function selectedOption(card: BlockerCard, draft: Draft | undefined): BlockerOption | null {
  if (draft?.option === null) return null;
  if (draft?.option !== undefined) return card.options.find((o) => o.label === draft.option) ?? null;
  return card.options.find((o) => o.recommended) ?? null;
}

/** Continuation lines are indented so they stay inside their bullet. */
function bullet(name: string, text: string): string {
  return `- **${name}:** ${text.split("\n").join("\n  ")}`;
}

/** Format an option + optional note (or custom text) as `## Result` markdown + gist. */
export function formatAnswer(
  option: BlockerOption | null,
  rawText: string,
): { result: string; gist: string } | null {
  const text = rawText.trim();
  if (option) {
    const notes = text ? `\n${bullet("Notes", text)}` : "";
    return { result: `${bullet("Outcome", option.label)}${notes}`, gist: option.label };
  }
  if (!text) return null;
  return { result: bullet("Outcome", text), gist: text.split("\n")[0].trim() };
}

/** What saving the card records, or `null` while there is nothing to say. */
export function answerFor(card: BlockerCard, draft: Draft | undefined): { result: string; gist: string } | null {
  return formatAnswer(selectedOption(card, draft), draft?.text ?? "");
}
