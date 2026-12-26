import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  answerPlanIssue,
  chartPlanIssue,
  movePlanIssue,
  type BlockerCard,
  type PlanWakes,
} from "@/api/client";
import { useOptionalToast } from "@/components/toast";
import type { WorkspacePlan } from "@/hooks/use-plan";
import { answerFor, EMPTY_SWEEP, sweepReducer, type SweepState } from "./sweep";

export type SweepController = {
  state: SweepState;
  /** The card on screen. */
  current: BlockerCard | null;
  chartError: string | null;
  choose: (option: string | null) => void;
  setText: (text: string) => void;
  /** Each write advances at once and reports back later. */
  save: () => void;
  retry: () => void;
  cancel: (key: string) => void;
  skip: () => void;
  chart: () => void;
};

type SweepInput = Pick<WorkspacePlan, "row" | "detail"> & {
  server: string | null;
  isOpen: boolean;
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
  const slug = input.row?.slug_id ?? null;
  const { detail, isOpen } = input;

  // The callbacks stay stable and read whatever is current when they run.
  const latest = useRef({ state, input, slug, toast });
  latest.current = { state, input, slug, toast };
  const charting = useRef(false);

  useEffect(() => dispatch({ type: "reset" }), [slug]);
  useEffect(() => {
    if (!isOpen) {
      dispatch({ type: "close" });
      setChartError(null);
    }
  }, [isOpen]);
  useEffect(() => {
    if (detail) dispatch({ type: "refetch", cards: detail.clear_queue, issues: detail.issues });
  }, [detail]);

  const onScreen = useCallback(() => {
    const { state, slug } = latest.current;
    const card = state.cards[state.order[0]];
    return card && slug !== null ? { card, slug, draft: state.drafts[card.key] } : null;
  }, []);

  const write = useCallback((key: string, run: () => Promise<PlanWakes>) => {
    dispatch({ type: "save", key });
    run().then(
      (wakes) => dispatch({ type: "saved", key, wakes }),
      (error: unknown) => {
        dispatch({ type: "failed", key, error: message(error) });
        // With the drawer closed nothing else would show the failure.
        if (!latest.current.input.isOpen) {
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
    const at = onScreen();
    if (!at?.card.actions.includes("answer")) return;
    const answer = answerFor(at.card, at.draft);
    if (answer) write(at.card.key, () => answerPlanIssue(at.slug, at.card.key, answer));
  }, [onScreen, write]);
  const retry = useCallback(() => {
    const at = onScreen();
    if (at?.card.actions.includes("retry")) {
      write(at.card.key, () => movePlanIssue(at.slug, at.card.key, "Ready"));
    }
  }, [onScreen, write]);
  // Takes the key the human confirmed: the card on screen may have changed.
  const cancel = useCallback((key: string) => {
    const at = onScreen();
    if (at?.card.key === key && at.card.actions.includes("cancel")) {
      write(key, () => movePlanIssue(at.slug, key, "Canceled"));
    }
  }, [onScreen, write]);
  const skip = useCallback(() => {
    const at = onScreen();
    if (at) dispatch({ type: "skip", key: at.card.key });
  }, [onScreen]);

  const chart = useCallback(() => {
    const at = onScreen();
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
  }, [navigate, onScreen]);

  const current = state.cards[state.order[0]] ?? null;
  return useMemo(
    () => ({ state, current, chartError, choose, setText, save, retry, cancel, skip, chart }),
    [state, current, chartError, choose, setText, save, retry, cancel, skip, chart],
  );
}
