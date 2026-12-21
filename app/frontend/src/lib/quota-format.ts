export const CONTEXT_WARN_PERCENT = 70;
export const CONTEXT_HIGH_PERCENT = 85;

/** Format a cumulative session USD cost, using `$` for exact transcript costs
 *  and `~$` for estimated (`family_table` or unknown) costs. */
export function formatSessionCost(usd: number, costSource?: string): string {
  const prefix = costSource === "transcript" ? "" : "~";
  if (!Number.isFinite(usd) || usd <= 0) return `${prefix}$0.00`;
  if (usd < 0.005) return `${prefix}<$0.01`;
  return `${prefix}$${usd.toFixed(2)}`;
}

/** Format cumulative turn count with singular/plural noun. */
export function formatSessionTurns(turns: number): string {
  return turns === 1 ? "1 turn" : `${turns} turns`;
}

/** Format cumulative session duration (`45s`, `14m`, `1h 24m`, `2h`). */
export function formatSessionDuration(durationMs: number): string {
  const ms = Number.isFinite(durationMs) && durationMs > 0 ? durationMs : 0;
  if (ms < 60_000) return `${Math.round(ms / 1000)}s`;
  if (ms < 3_600_000) return `${Math.round(ms / 60_000)}m`;
  const totalMinutes = Math.floor(ms / 60_000);
  const h = Math.floor(totalMinutes / 60);
  const m = totalMinutes % 60;
  return m > 0 ? `${h}h ${m}m` : `${h}h`;
}

/** Format a quota window duration in minutes (`10080` → `7d`, `300` → `5h`, `45` → `45m`). */
export function formatQuotaWindowDuration(minutes?: number): string | undefined {
  if (!minutes || !Number.isFinite(minutes) || minutes <= 0) return undefined;
  if (minutes >= 1440 && minutes % 1440 === 0) return `${minutes / 1440}d`;
  if (minutes >= 60 && minutes % 60 === 0) return `${minutes / 60}h`;
  return `${minutes}m`;
}

/** Format an RFC3339 quota reset timestamp into a concise relative label and
 *  a full timestamp title. */
export function formatQuotaReset(
  resetAt?: string,
  nowMs: number = Date.now(),
): { label: string; title: string } | undefined {
  if (!resetAt) return undefined;
  const parsed = Date.parse(resetAt);
  if (Number.isNaN(parsed)) return undefined;
  const title = `${new Date(parsed).toLocaleString()} (${resetAt})`;
  const diffMs = parsed - nowMs;
  if (diffMs < 60_000) return { label: "resets soon", title };
  if (diffMs < 3_600_000) {
    return { label: `resets in ${Math.max(1, Math.round(diffMs / 60_000))}m`, title };
  }
  if (diffMs < 86_400_000) {
    return { label: `resets in ${Math.max(1, Math.round(diffMs / 3_600_000))}h`, title };
  }
  return { label: `resets in ${Math.max(1, Math.round(diffMs / 86_400_000))}d`, title };
}

/** Map a quota used percentage to the shared context occupancy color tier. */
export function quotaPercentColor(usedPercent: number): string {
  if (usedPercent >= CONTEXT_HIGH_PERCENT) return "text-signal-red";
  if (usedPercent >= CONTEXT_WARN_PERCENT) return "text-signal-yellow";
  return "text-text-primary";
}
