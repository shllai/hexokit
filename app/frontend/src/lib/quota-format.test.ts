import { describe, expect, it } from "vitest";
import {
  formatQuotaReset,
  formatQuotaWindowDuration,
  formatSessionCost,
  formatSessionDuration,
  formatSessionTurns,
  quotaPercentColor,
} from "./quota-format";

describe("quota-format", () => {
  it("formats exact vs approximate session cost across zero, tiny, and normal amounts", () => {
    expect(formatSessionCost(0.64, "transcript")).toBe("$0.64");
    expect(formatSessionCost(0.64, "family_table")).toBe("~$0.64");
    expect(formatSessionCost(0.64)).toBe("~$0.64");
    expect(formatSessionCost(0, "transcript")).toBe("$0.00");
    expect(formatSessionCost(0, "family_table")).toBe("~$0.00");
    expect(formatSessionCost(0.002, "transcript")).toBe("<$0.01");
    expect(formatSessionCost(0.002, "family_table")).toBe("~<$0.01");
    expect(formatSessionCost(12.4, "transcript")).toBe("$12.40");
  });

  it("formats singular and plural turns", () => {
    expect(formatSessionTurns(1)).toBe("1 turn");
    expect(formatSessionTurns(14)).toBe("14 turns");
  });

  it("formats session durations across seconds, minutes, and hours", () => {
    expect(formatSessionDuration(45_000)).toBe("45s");
    expect(formatSessionDuration(842_000)).toBe("14m");
    expect(formatSessionDuration(3_600_000)).toBe("1h");
    expect(formatSessionDuration(5_040_000)).toBe("1h 24m");
  });

  it("formats quota window durations", () => {
    expect(formatQuotaWindowDuration(10080)).toBe("7d");
    expect(formatQuotaWindowDuration(1440)).toBe("1d");
    expect(formatQuotaWindowDuration(300)).toBe("5h");
    expect(formatQuotaWindowDuration(45)).toBe("45m");
    expect(formatQuotaWindowDuration(0)).toBeUndefined();
    expect(formatQuotaWindowDuration(undefined)).toBeUndefined();
  });

  it("formats quota reset timestamps relative to nowMs", () => {
    const now = Date.parse("2026-12-22T03:03:29Z");
    const in5d = formatQuotaReset("2026-12-27T03:03:29Z", now);
    expect(in5d?.label).toBe("resets in 5d");
    expect(in5d?.title).toContain("2026-12-27T03:03:29Z");

    expect(formatQuotaReset("2026-12-22T07:03:29Z", now)?.label).toBe("resets in 4h");
    expect(formatQuotaReset("2026-12-22T03:23:29Z", now)?.label).toBe("resets in 20m");
    expect(formatQuotaReset("2026-12-22T03:03:50Z", now)?.label).toBe("resets soon");
    expect(formatQuotaReset("2026-12-21T00:00:00Z", now)?.label).toBe("resets soon");
    expect(formatQuotaReset("not-a-date", now)).toBeUndefined();
    expect(formatQuotaReset(undefined, now)).toBeUndefined();
  });

  it("maps quota percentages to shared warn/high color tiers", () => {
    expect(quotaPercentColor(0)).toBe("text-text-primary");
    expect(quotaPercentColor(69)).toBe("text-text-primary");
    expect(quotaPercentColor(70)).toBe("text-signal-yellow");
    expect(quotaPercentColor(84)).toBe("text-signal-yellow");
    expect(quotaPercentColor(85)).toBe("text-signal-red");
    expect(quotaPercentColor(100)).toBe("text-signal-red");
  });
});
