/**
 * Pure builder for the command-palette navigation actions:
 * browser-history `Go: Back` / `Go: Forward` and global Grid navigation
 * entries (`Go: Workspaces` / `Go: Host`).
 */

export type NavPaletteAction = {
  id: string;
  label: string;
  onSelect: () => void;
};

export type NavMode = "host" | "workspace" | "plan";

/**
 * Build the navigation palette actions. Returns the two history actions
 * (always) followed by `Go: Workspaces` (when provided/applicable) and
 * `Go: Host`.
 */
export function buildNavActions(
  mode: NavMode,
  _workspace: string,
  handlers: {
    onBack: () => void;
    onForward: () => void;
    onWorkspaces?: () => void;
    onHost: () => void;
  },
): NavPaletteAction[] {
  const actions: NavPaletteAction[] = [
    { id: "go-back", label: "Go: Back", onSelect: handlers.onBack },
    { id: "go-forward", label: "Go: Forward", onSelect: handlers.onForward },
  ];

  if (mode !== "workspace" && handlers.onWorkspaces) {
    actions.push({
      id: "go-workspaces",
      label: "Go: Workspaces",
      onSelect: handlers.onWorkspaces,
    });
  }

  actions.push({
    id: "go-host",
    label: "Go: Host",
    onSelect: handlers.onHost,
  });

  return actions;
}
