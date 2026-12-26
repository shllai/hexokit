import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  answerPlanIssue,
  chartPlanIssue,
  movePlanIssue,
  rejectPlanIssue,
  type BlockerCard,
  type PlanWakes,
} from "@/api/client";
import { useOptionalToast } from "@/components/toast";
import type { WorkspacePlan } from "@/hooks/use-plan";
import { answerFor, EMPTY_SWEEP, sweepReducer, type SweepState } from "./sweep";

/** How long a card is on screen before it takes an action, so a double tap
 *  meant for the card before it cannot act on it. */
export const ARM_MS = 400;

export type SweepController = {
  state: SweepState;
  /** The card on screen. */
  current: BlockerCard | null;
  /** Whether the actions showing have been on screen long enough to act. */
  armed: boolean;
  /** Whether the card on screen is asking to confirm its cancel. */
  confirming: boolean;
  /** Whether the card on screen is asking for a gate rejection reason. */
  rejecting: boolean;
  rejectReason: string;
  setRejectReason: (reason: string) => void;
  chartError: string | null;
  choose: (option: string | null) => void;
  setText: (text: string) => void;
  /** Each write advances at once and reports back later. */
  save: () => void;
  retry: () => void;
  askReject: () => void;
  cancelReject: () => void;
  confirmReject: () => void;
  askCancel: () => void;
  keep: () => void;
  /** Cancels the card whose confirmation is showing. */
  cancel: () => void;
  skip: () => void;
  chart: () => void;
};

type SweepInput = Pick<WorkspacePlan, "row" | "detail"> & {
  server: string | null;
  isOpen: boolean;
  /** Optional card key to place first when the drawer opens. */
  focusKey?: string | null;
  /** The session on screen, where Chart in Tab opens a new tab. */
  currentSession: string | undefined;
};

function message(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/** The sweep over one workspace's plan. It outlives the drawer, so closing it
 *  neither cancels a save nor loses what was typed. */
export function useSweep(input: SweepInput): SweepController {
  const [state, dispatch] = useReducer(sweepReducer, EMPTY_SWEEP);
  const [chartError, setChartError] = useState<string | null>(null);
  const toast = useOptionalToast();
  const navigate = useNavigate();
  const slug = input.row?.slug_id ?? input.detail?.project.slug_id ?? null;
  const { detail, isOpen, focusKey } = input;
  const current = state.cards[state.order[0]] ?? null;

  const [confirmingKey, setConfirmingKey] = useState<string | null>(null);
  const [rejectingKey, setRejectingKey] = useState<string | null>(null);
  const [rejectReason, setRejectReason] = useState("");
  const confirming = current !== null && confirmingKey === current.key;
  const rejecting = current !== null && rejectingKey === current.key;
  // What the actions belong to: a card, its reject prompt, or its cancel confirmation.
  const face = current ? `${confirming ? "confirm" : rejecting ? "reject" : "card"}:${current.key}` : null;
  const [armedFace, setArmedFace] = useState<string | null>(null);
  const armed = face !== null && armedFace === face;
  useEffect(() => {
    setArmedFace(null);
    if (face === null) return;
    const timer = setTimeout(() => setArmedFace(face), ARM_MS);
    return () => clearTimeout(timer);
  }, [face]);
  useEffect(() => {
    setConfirmingKey(null);
    setRejectingKey(null);
    setRejectReason("");
  }, [current?.key]);

  // The callbacks stay stable and read whatever is current when they run.
  const latest = useRef({ state, input, toast, armed, confirming, rejecting, rejectReason });
  latest.current = { state, input, toast, armed, confirming, rejecting, rejectReason };
  const charting = useRef(false);

  useEffect(() => {
    if (slug !== null) dispatch({ type: "plan", slug });
  }, [slug]);
  useEffect(() => {
    if (!isOpen) {
      dispatch({ type: "close" });
      setConfirmingKey(null);
      setRejectingKey(null);
      setRejectReason("");
      setChartError(null);
    }
  }, [isOpen]);
  useEffect(() => {
    if (isOpen && detail) {
      dispatch({ type: "refetch", cards: detail.clear_queue, issues: detail.issues });
    }
  }, [isOpen, detail]);
  useEffect(() => {
    if (isOpen && focusKey) {
      dispatch({ type: "focus", key: focusKey });
    }
  }, [isOpen, focusKey]);

  const onScreen = useCallback(() => {
    const { state } = latest.current;
    const card = state.cards[state.order[0]];
    return card && state.plan !== null ? { card, slug: state.plan, draft: state.drafts[card.key] } : null;
  }, []);
  /** `onScreen`, once it has been there long enough to be acted on. */
  const ready = useCallback(() => (latest.current.armed ? onScreen() : null), [onScreen]);

  const write = useCallback((key: string, run: () => Promise<PlanWakes>) => {
    dispatch({ type: "save", key });
    run().then(
      (wakes) => dispatch({ type: "saved", key, wakes }),
      (error: unknown) => {
        // A closed drawer, or one now on another plan, shows no failure.
        const shown = latest.current.input.isOpen && latest.current.state.pending.includes(key);
        dispatch({ type: "failed", key, error: message(error) });
        if (!shown) {
          latest.current.toast?.addToast(`${key} was not saved: ${message(error)}`);
        }
      },
    );
  }, []);

  const choose = useCallback((option: string | null) => {
    const at = onScreen();
    if (at?.card.actions.includes("answer")) dispatch({ type: "choose", key: at.card.key, option });
  }, [onScreen]);
  const setText = useCallback((text: string) => {
    const at = onScreen();
    if (at) dispatch({ type: "text", key: at.card.key, text });
  }, [onScreen]);
  const save = useCallback(() => {
    const at = ready();
    if (!at?.card.actions.includes("answer")) return;
    const answer = answerFor(at.card, at.draft);
    if (answer) write(at.card.key, () => answerPlanIssue(at.slug, at.card.key, answer));
  }, [ready, write]);
  const retry = useCallback(() => {
    const at = ready();
    if (at?.card.actions.includes("retry")) {
      write(at.card.key, () => movePlanIssue(at.slug, at.card.key, "Ready"));
    }
  }, [ready, write]);
  const askReject = useCallback(() => {
    const at = ready();
    if (at?.card.actions.includes("reject")) {
      setConfirmingKey(null);
      setRejectReason("");
      setRejectingKey(at.card.key);
    }
  }, [ready]);
  const cancelReject = useCallback(() => {
    setRejectingKey(null);
    setRejectReason("");
  }, []);
  const confirmReject = useCallback(() => {
    const at = ready();
    const reason = latest.current.rejectReason.trim();
    if (latest.current.rejecting && reason !== "" && at?.card.actions.includes("reject")) {
      setRejectingKey(null);
      setRejectReason("");
      write(at.card.key, () => rejectPlanIssue(at.slug, at.card.key, reason));
    }
  }, [ready, write]);
  const askCancel = useCallback(() => {
    const at = ready();
    if (at?.card.actions.includes("cancel")) {
      setRejectingKey(null);
      setConfirmingKey(at.card.key);
    }
  }, [ready]);
  const keep = useCallback(() => setConfirmingKey(null), []);
  const cancel = useCallback(() => {
    const at = ready();
    if (latest.current.confirming && at?.card.actions.includes("cancel")) {
      setConfirmingKey(null);
      write(at.card.key, () => movePlanIssue(at.slug, at.card.key, "Canceled"));
    }
  }, [ready, write]);
  const skip = useCallback(() => {
    const at = ready();
    if (at) dispatch({ type: "skip", key: at.card.key });
  }, [ready]);

  const chart = useCallback(() => {
    const at = ready();
    const { server, currentSession } = latest.current.input;
    if (!at?.card.actions.includes("chart") || server === null || charting.current) return;
    charting.current = true;
    setChartError(null);
    chartPlanIssue(at.slug, at.card.key, { server, session: currentSession })
      .then(
        (tab) =>
          // Leaving the search behind closes the drawer.
          navigate({
            to: "/$server/$window",
            params: { server: tab.server, window: tab.window_id },
            search: {},
          }),
        (error: unknown) => setChartError(`${at.card.key}: ${message(error)}`),
      )
      .finally(() => {
        charting.current = false;
      });
  }, [navigate, ready]);

  return useMemo(
    () => ({
      state,
      current,
      armed,
      confirming,
      rejecting,
      rejectReason,
      setRejectReason,
      chartError,
      choose,
      setText,
      save,
      retry,
      askReject,
      cancelReject,
      confirmReject,
      askCancel,
      keep,
      cancel,
      skip,
      chart,
    }),
    [
      state,
      current,
      armed,
      confirming,
      rejecting,
      rejectReason,
      chartError,
      choose,
      setText,
      save,
      retry,
      askReject,
      cancelReject,
      confirmReject,
      askCancel,
      keep,
      cancel,
      skip,
      chart,
    ],
  );
}
