import { createContext, useContext, useEffect, useMemo, useRef, useState } from "react";

/** Pane info carried on a focused pane entry. */
export interface FocusedPaneInfo {
  paneId: string;
  paneIndex: number;
  cwd: string;
  command: string;
  isActive: boolean;
  gitBranch?: string;
}

/**
 * Focused-pane context — publication channel for a multi-pane view's focused
 * tile, so the sidebar's bottom PANE panel can follow it.
 *
 * Distinct from `FocusedTerminalContext` (which registers the focused xterm's
 * imperative send/focus surface for the compose strip); this context carries
 * declarative pane *identity/data*, not a terminal handle.
 */
export type FocusedPane = {
  server: string;
  windowId: string;
  windowName: string;
  panes: FocusedPaneInfo[];
} | null;

type FocusedPaneContextValue = {
  focusedPane: FocusedPane;
  setFocusedPane: (pane: FocusedPane) => void;
};

const FocusedPaneContext = createContext<FocusedPaneContextValue | null>(null);

/**
 * Provider for `FocusedPaneContext`. Mount in `RootWrapper` above all routes
 * (alongside `TopBarSlotProvider`) so the registered value survives navigation
 * and is readable from both the AppShell and board sidebars.
 */
export function FocusedPaneProvider({ children }: { children: React.ReactNode }) {
  const [focusedPane, setFocusedPaneState] = useState<FocusedPane>(null);

  // Keep the dispatcher referentially stable so registering pages can pass it
  // straight into a `useEffect` dep list without retriggering every render.
  // Mirrors `TopBarSlotProvider`.
  const setFocusedPaneRef = useRef<((pane: FocusedPane) => void) | null>(null);
  if (!setFocusedPaneRef.current) {
    setFocusedPaneRef.current = (next: FocusedPane) => setFocusedPaneState(next);
  }

  const value = useMemo<FocusedPaneContextValue>(
    () => ({
      focusedPane,
      setFocusedPane: setFocusedPaneRef.current!,
    }),
    [focusedPane],
  );

  return (
    <FocusedPaneContext.Provider value={value}>
      {children}
    </FocusedPaneContext.Provider>
  );
}

/** Read the currently-registered focused pane (`null` when no board page has
 *  registered one). Throws outside a provider. */
export function useFocusedPane(): FocusedPane {
  const ctx = useContext(FocusedPaneContext);
  if (!ctx) {
    throw new Error("useFocusedPane must be used within FocusedPaneProvider");
  }
  return ctx.focusedPane;
}

/**
 * Register a page's focused pane into the context (last-writer-wins) and clear
 * it on unmount. Call once per page from its render body with a MEMOIZED value
 * (`null` is valid — an empty board publishes `null` while mounted); the
 * effect re-publishes whenever the value changes and resets the shared value
 * to `null` when the page unmounts, so a route with no registration never sees
 * stale board data. Throws outside a provider.
 */
export function useRegisterFocusedPane(pane: FocusedPane): void {
  const ctx = useContext(FocusedPaneContext);
  if (!ctx) {
    throw new Error("useRegisterFocusedPane must be used within FocusedPaneProvider");
  }
  const { setFocusedPane } = ctx;
  useEffect(() => {
    setFocusedPane(pane);
    return () => setFocusedPane(null);
  }, [setFocusedPane, pane]);
}
