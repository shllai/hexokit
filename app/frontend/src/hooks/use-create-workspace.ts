import { useCallback } from "react";
import { useNavigate } from "@tanstack/react-router";
import { bindPlan, type CloneHopWorkspaceRequest } from "@/api/client";
import {
  createGridTab,
  createGridWorkspace,
  fetchGridHost,
} from "@/api/grid-client";
import { slugifyWorkspaceName } from "@/components/grid/grid-empty-states";
import { useToast } from "@/components/toast";
import type { WorkspaceBootMode } from "@/lib/workspace-launcher";

export type CreateWorkspaceOptions = {
  bindPlanSlug?: string;
};

function shellSingleQuote(value: string): string {
  return `'${value.replace(/'/g, `'\\''`)}'`;
}

/**
 * Pure Grid create-workspace lifecycle shared by NewSheet, ⌘N
 * WorkspaceLauncherOverlay, HostOverviewPage, and palette Hop actions.
 * Creates a Grid workspace in `state.db`, adds an initial terminal tab, and
 * navigates directly to `/workspace/$workspace/$tab`.
 */
export function useCreateWorkspace(): (
  name: string,
  cwd: string | undefined,
  bootMode?: WorkspaceBootMode,
  opts?: CreateWorkspaceOptions,
) => void {
  const { addToast } = useToast();
  const navigate = useNavigate();

  return useCallback(
    (
      name: string,
      cwd: string | undefined,
      bootMode: WorkspaceBootMode = "shell",
      opts?: CreateWorkspaceOptions,
    ) => {
      const displayName = name.trim() || "Workspace";
      const slug = slugifyWorkspaceName(displayName);

      void (async () => {
        const hostData = await fetchGridHost();
        const created = await createGridWorkspace({
          expected_rev: hostData.host.rev,
          slug,
          name: displayName,
          ...(cwd ? { default_cwd: cwd } : {}),
          ...(opts?.bindPlanSlug ? { plan_project: opts.bindPlanSlug } : {}),
        });

        if (opts?.bindPlanSlug) {
          void bindPlan(opts.bindPlanSlug, created.workspace.slug)
            .then((res) => {
              addToast(`Bound ${res.name || res.slug_id} to ${created.workspace.slug}`, "info");
            })
            .catch((err: unknown) => {
              addToast(
                err instanceof Error && err.message
                  ? err.message
                  : "Created workspace, failed to bind plan",
                "error",
              );
            });
        }

        const tabTitle = bootMode === "agent" ? "Agent" : "Terminal";
        const argv =
          bootMode === "agent"
            ? ["sh", "-lc", 'xk riff || exec "${SHELL:-sh}"']
            : undefined;

        const tabRes = await createGridTab(created.workspace.id, {
          expected_rev: created.workspace.rev,
          title: tabTitle,
          surface: {
            kind: "terminal",
            title: tabTitle,
            terminal: {
              ...(cwd ? { cwd } : {}),
              ...(argv ? { argv } : {}),
            },
          },
        });

        void navigate({
          to: "/workspace/$workspace/$tab",
          params: { workspace: created.workspace.slug, tab: tabRes.tab.id },
        });
      })().catch((err: unknown) => {
        addToast(
          err instanceof Error && err.message
            ? err.message
            : "Failed to create workspace",
          "error",
        );
      });
    },
    [navigate, addToast],
  );
}

/**
 * Grid clone workspace launcher: creates a Grid workspace whose initial
 * terminal surface runs `hop clone` visibly in `<GridTerminal>` and navigates to
 * `/workspace/$workspace/$tab`.
 */
export function useCloneHopWorkspace(): (req: CloneHopWorkspaceRequest) => void {
  const { addToast } = useToast();
  const navigate = useNavigate();

  return useCallback(
    (req: CloneHopWorkspaceRequest) => {
      const displayName = req.server.trim() || req.name?.trim() || "Workspace";
      const slug = slugifyWorkspaceName(displayName);
      const target = req.name?.trim() || req.url?.trim() || "";
      const groupFlag =
        req.url && req.group?.trim()
          ? ` --group ${shellSingleQuote(req.group.trim())}`
          : "";
      const cloneCmd = target
        ? `hop clone${groupFlag} ${shellSingleQuote(target)}`
        : "";
      const argv = cloneCmd
        ? ["sh", "-lc", `${cloneCmd}; exec "\${SHELL:-sh}"`]
        : undefined;
      const tabTitle = req.name?.trim() || "Clone";

      void (async () => {
        const hostData = await fetchGridHost();
        const created = await createGridWorkspace({
          expected_rev: hostData.host.rev,
          slug,
          name: displayName,
        });
        const tabRes = await createGridTab(created.workspace.id, {
          expected_rev: created.workspace.rev,
          title: tabTitle,
          surface: {
            kind: "terminal",
            title: tabTitle,
            terminal: {
              ...(argv ? { argv } : {}),
            },
          },
        });
        void navigate({
          to: "/workspace/$workspace/$tab",
          params: { workspace: created.workspace.slug, tab: tabRes.tab.id },
        });
      })().catch((err: unknown) => {
        addToast(
          err instanceof Error && err.message
            ? err.message
            : "Failed to start clone workspace",
          "error",
        );
      });
    },
    [navigate, addToast],
  );
}
