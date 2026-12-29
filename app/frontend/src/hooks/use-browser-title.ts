import { useEffect } from "react";
import type { BuildChannel } from "@/api/client";
import { useBuildChannel } from "@/contexts/instance-name-context";

/**
 * Sets document.title based on route params, hostname, and build channel.
 *
 * Dashboard: "HexoKit — {hostname}" (or "HexoKit Grid — {hostname}" on grid),
 *            or plain product name if hostname is empty.
 * Terminal:  "{session}/{window} — {hostname}" or "{session}/{window}" if empty.
 * `override` (the popout window's tab/session/server title — popoutTitle in
 * lib/popout.ts) wins outright when present.
 */
export function useBrowserTitle(
  sessionName: string | undefined,
  windowIndex: string | undefined,
  hostname: string,
  override?: string,
  channel?: BuildChannel,
): void {
  const contextChannel = useBuildChannel();
  const resolvedChannel = channel ?? contextChannel;

  useEffect(() => {
    // The popout window's title (tab name + number, session, server) wins
    // outright when present — it names the popped tab, not the route pair.
    if (override !== undefined) {
      document.title = override;
      return;
    }
    const suffix = hostname ? ` \u2014 ${hostname}` : "";
    if (sessionName && windowIndex) {
      document.title = `${sessionName}/${windowIndex}${suffix}`;
    } else {
      const productName = resolvedChannel === "grid" ? "HexoKit Grid" : "HexoKit";
      document.title = `${productName}${suffix}`;
    }
  }, [sessionName, windowIndex, hostname, override, resolvedChannel]);
}
