import { describe, expect, it } from "vitest";
import { validateAppLayoutSearch } from "./settings-address";

describe("?plan=queue", () => {
  it("survives the app-layout search, beside settings", () => {
    expect(validateAppLayoutSearch({ plan: "queue", tab: "@1" })).toEqual({ plan: "queue" });
    expect(validateAppLayoutSearch({ plan: "queue", settings: "hosts" })).toEqual({ plan: "queue", settings: "hosts" });
    expect(validateAppLayoutSearch({ plan: "other" })).toEqual({});
  });
});
