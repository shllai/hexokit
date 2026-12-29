import { describe, it, expect, beforeEach } from "vitest";
import { renderHook } from "@testing-library/react";
import { createElement, type ReactNode } from "react";
import { useBrowserTitle } from "./use-browser-title";
import { InstanceNameValueProvider } from "@/contexts/instance-name-context";

describe("useBrowserTitle", () => {
  beforeEach(() => {
    document.title = "HexoKit";
  });

  it("sets dashboard title with hostname", () => {
    renderHook(() => useBrowserTitle(undefined, undefined, "arbaaz-dev-01"));
    expect(document.title).toBe("HexoKit \u2014 arbaaz-dev-01");
  });

  it("sets dashboard title without hostname", () => {
    renderHook(() => useBrowserTitle(undefined, undefined, ""));
    expect(document.title).toBe("HexoKit");
  });

  it("sets terminal title with hostname", () => {
    renderHook(() => useBrowserTitle("myproject", "0", "arbaaz-dev-01"));
    expect(document.title).toBe("myproject/0 \u2014 arbaaz-dev-01");
  });

  it("sets terminal title without hostname", () => {
    renderHook(() => useBrowserTitle("myproject", "0", ""));
    expect(document.title).toBe("myproject/0");
  });

  it("updates title on navigation from dashboard to terminal", () => {
    const { rerender } = renderHook(
      ({ session, window, hostname }) => useBrowserTitle(session, window, hostname),
      { initialProps: { session: undefined as string | undefined, window: undefined as string | undefined, hostname: "arbaaz-dev-01" } },
    );
    expect(document.title).toBe("HexoKit \u2014 arbaaz-dev-01");

    rerender({ session: "agent-work", window: "2", hostname: "arbaaz-dev-01" });
    expect(document.title).toBe("agent-work/2 \u2014 arbaaz-dev-01");
  });

  it("uses 'HexoKit Grid' for dashboard titles on channel=grid", () => {
    const wrapper = ({ children }: { children: ReactNode }) =>
      createElement(InstanceNameValueProvider, {
        value: {
          hostname: "arbaaz-dev-01",
          instanceName: null,
          displayName: "arbaaz-dev-01",
          channel: "grid",
          setInstanceName: () => {},
        },
        children,
      });

    const { rerender } = renderHook(
      ({ hostname, override }) => useBrowserTitle(undefined, undefined, hostname, override),
      { wrapper, initialProps: { hostname: "arbaaz-dev-01", override: undefined as string | undefined } },
    );
    expect(document.title).toBe("HexoKit Grid \u2014 arbaaz-dev-01");

    rerender({ hostname: "", override: undefined });
    expect(document.title).toBe("HexoKit Grid");

    rerender({ hostname: "arbaaz-dev-01", override: "Popout Tab" });
    expect(document.title).toBe("Popout Tab");
  });
});
