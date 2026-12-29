import { useEffect, useState } from "react";
import {
  DAEMON_SERVER,
  getHealth,
  type HealthResponse,
} from "@/api/client";
import { useDaemonAutostart } from "@/hooks/use-daemon-autostart";
import { useSettingsDialog } from "@/contexts/settings-dialog-context";
import { useSessionContext } from "@/contexts/session-context";
import { formatUptime } from "@/components/host-metrics";
import { useToast } from "@/components/toast";
import type { ProjectSession } from "@/types";
import type { ReconciledHost } from "@/types/grid";
import { SETTINGS_PLACES } from "@/lib/settings-address";

type ServiceRow = {
  key: string;
  label: string;
  status: string;
};

const AUTOSTART_OFF_PREFIX = "off";

function deriveServiceRows(sessions: ProjectSession[]): ServiceRow[] {
  const jobs = sessions.find((s) => s.name === "rk-jobs");
  const codeServer = sessions.find((s) => s.name === "rk-code-server");
  return [
    {
      key: "jobs",
      label: "jobs",
      status: jobs
        ? `${jobs.windows.length} job${jobs.windows.length === 1 ? "" : "s"}`
        : "not running",
    },
    {
      key: "code-server",
      label: "code-server",
      status: codeServer ? "up" : "not running",
    },
  ];
}

function formatHexomuxVersion(raw?: string): string {
  if (!raw) return "available";
  return raw.replace(/^hexomuxd\s+version\s+/i, "").trim() || raw;
}

function deriveHexomuxStatus(
  health: HealthResponse | null,
  hostData?: ReconciledHost | null,
): { text: string; degraded: boolean } {
  const storeState = hostData?.store_state;
  const storeError = storeState && storeState !== "ok";
  const storeSuffix = storeState
    ? storeError
      ? `store ${storeState}`
      : "store ok"
    : null;

  if (health?.hexomux) {
    if (!health.hexomux.available) {
      const parts = ["unavailable", storeSuffix].filter(Boolean);
      return { text: parts.join(" · "), degraded: true };
    }
    const ver = formatHexomuxVersion(health.hexomux.version);
    const active = `${health.hexomux.running} active`;
    const parts = [ver, active, storeSuffix].filter(Boolean);
    return { text: parts.join(" · "), degraded: Boolean(storeError) };
  }

  if (hostData) {
    const running = hostData.workspaces.filter((w) => w.mux_running).length;
    const parts = [`${running} active`, storeSuffix].filter(Boolean);
    return { text: parts.join(" · "), degraded: Boolean(storeError) };
  }

  return { text: "checking…", degraded: false };
}

function deriveTmuxStatus(health: HealthResponse | null): string {
  if (health?.tmux) {
    if (health.tmux.available) {
      const ver = health.tmux.version?.trim() || "available";
      return `${ver} · internal services`;
    }
    return "not installed · optional";
  }
  return "optional · internal services";
}

/**
 * The HexoKit system card (mounted inside the Host Overview HOST HEALTH zone):
 * daemon version / uptime / port with Restart, read-only autostart summary +
 * Settings shortcut, primary hexomuxd runtime + Grid store health, sibling
 * daemon services (jobs, code-server), and optional internal tmux status.
 */
export function SystemCard({ hostData }: { hostData?: ReconciledHost | null }) {
  const { daemonVersion, daemonStarted, daemonPort, sessionsByServer, restartNow } =
    useSessionContext();
  const { addToast } = useToast();
  const { openSettings } = useSettingsDialog();
  const autostart = useDaemonAutostart();
  const [health, setHealth] = useState<HealthResponse | null>(null);

  useEffect(() => {
    let cancelled = false;
    void getHealth()
      .then((res) => {
        if (!cancelled) setHealth(res);
      })
      .catch(() => {
        // Optional health metadata — fall back cleanly when unserved.
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const rows = deriveServiceRows(sessionsByServer.get(DAEMON_SERVER) ?? []);
  const hexomuxStatus = deriveHexomuxStatus(health, hostData);
  const tmuxStatus = deriveTmuxStatus(health);
  const uptime =
    daemonStarted !== null
      ? formatUptime(Math.max(0, Math.floor(Date.now() / 1000) - daemonStarted))
      : null;

  return (
    <div
      aria-label="HexoKit system"
      className="bg-bg-card border border-border rounded p-3 mb-2 text-xs font-mono flex flex-col gap-1"
    >
      <div className="flex items-center gap-[1ch]">
        <span className="text-text-primary shrink-0">HexoKit</span>
        <span className="text-text-secondary truncate">
          {daemonVersion ? `v${daemonVersion}` : "v…"}
          {uptime !== null && ` · up ${uptime}`}
          {daemonPort !== null && ` · :${daemonPort}`}
        </span>
        <button
          type="button"
          onClick={() =>
            void restartNow().catch((err: unknown) => {
              addToast(err instanceof Error ? err.message : "Failed to restart HexoKit");
            })
          }
          className="ml-auto shrink-0 border border-border rounded px-1.5 text-text-secondary hover:text-text-primary hover:border-text-secondary transition-colors"
        >
          Restart
        </button>
      </div>
      {autostart && (
        <div
          data-testid="system-card-autostart"
          className="flex items-baseline gap-[1ch]"
        >
          <span className="text-text-secondary shrink-0">autostart</span>
          <span className="text-text-secondary min-w-0 break-words">
            {!autostart.supported
              ? autostart.error
                ? `unavailable — ${autostart.error}`
                : "unavailable"
              : autostart.summary.startsWith(AUTOSTART_OFF_PREFIX)
                ? `${autostart.summary} — xk daemon autostart on`
                : autostart.summary}
          </span>
        </div>
      )}
      {autostart && (
        <div className="flex justify-end">
          <button
            type="button"
            onClick={() => openSettings(SETTINGS_PLACES.autostart)}
            className="shrink-0 border border-border rounded px-1.5 text-text-secondary hover:text-text-primary hover:border-text-secondary transition-colors"
          >
            Settings
          </button>
        </div>
      )}
      <div data-testid="system-card-hexomux" className="flex items-center gap-[1ch]">
        <span className="text-text-primary shrink-0">hexomuxd</span>
        <span
          className={`truncate ${
            hexomuxStatus.degraded ? "text-signal-yellow" : "text-accent-green"
          }`}
        >
          {hexomuxStatus.text}
        </span>
      </div>
      {rows.map((row) => (
        <div key={row.key} className="flex items-center gap-[1ch]">
          <span className="text-text-secondary shrink-0">{row.label}</span>
          <span className="text-text-secondary truncate">{row.status}</span>
        </div>
      ))}
      <div data-testid="system-card-tmux" className="flex items-center gap-[1ch]">
        <span className="text-text-secondary shrink-0">tmux (optional)</span>
        <span className="text-text-secondary truncate">{tmuxStatus}</span>
      </div>
    </div>
  );
}
