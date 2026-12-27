/**
 * Demo: Host Operator UI cutover — retired FleetStrip / Conductors & Operators
 * role boards / per-workspace sidebar operator rows, singleton `rk-daemon`
 * Host Operator `⌘J` Quake Drawer with route context chips (`server/@N` +
 * `+ Re-attach context`) and `Current workspace | All` filter across
 * `Tasks | Activity | Cron`, and `/plan/$id` desktop `DAG | Operator` &
 * 375px mobile `Frontier | Graph | Operator` embedded Operator tab.
 *
 * Runs under `just demo host-operator-ui` (`playwright.demo.config.ts`), once
 * per project (desktop 1280x800 and mobile 375x812).
 */
import { beat, expect, test } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";
import { mockStateSocket } from "../e2e/_state-socket-mock";

const READY_TIMEOUT = 30_000;
const QUAKE_CHORD = process.platform === "darwin" ? "Meta+j" : "Shift+Control+j";
const NOW = Math.floor(Date.now() / 1000);

function workspaceSessions(server: string, suffix: string) {
  return JSON.stringify([
    {
      name: "dev",
      operatorLastTickAt: NOW - 45,
      operatorTracked: [
        {
          id: `wuiu${suffix}`,
          kind: "fab-change",
          pane: "%2",
          windowId: "@2",
          repo: "/home/user/code/hexokit",
          stage: "review",
          updatedAt: NOW - 120,
        },
      ],
      windows: [
        {
          windowId: "@1",
          index: 0,
          name: `${server}-work`,
          worktreePath: "/tmp/wt",
          activity: "active",
          isActiveWindow: true,
          activityTimestamp: 0,
          agentState: "idle",
          panes: [{ paneId: "%1", paneIndex: 0, cwd: "/tmp/wt", command: "zsh", isActive: true }],
        },
        {
          windowId: "@2",
          index: 1,
          name: `${server}-worker`,
          worktreePath: "/tmp/wt2",
          activity: "idle",
          isActiveWindow: false,
          activityTimestamp: 0,
          monitored: true,
          monitoredChange: `wuiu${suffix}`,
          monitoredStage: "review",
          monitoredRepo: "/home/user/code/hexokit",
          agentState: "waiting",
          agentIdleDuration: "4m",
          panes: [{ paneId: "%2", paneIndex: 0, cwd: "/tmp/wt2", command: "claude", isActive: true }],
        },
      ],
    },
  ]);
}

const DAEMON_SESSIONS = JSON.stringify([
  {
    name: "_rk-operator",
    hidden: true,
    operatorLastTickAt: NOW - 45,
    windows: [
      {
        windowId: "@9",
        index: 0,
        name: "operator",
        worktreePath: "/tmp/op",
        activity: "idle",
        isActiveWindow: true,
        activityTimestamp: 0,
        role: "operator",
        agentState: "waiting",
        panes: [{ paneId: "%9", paneIndex: 0, cwd: "/tmp/op", command: "claude", isActive: true }],
      },
    ],
  },
]);

/**
 * Proves: desktop and 375px mobile surfaces reflect the Host Operator UI
 * cutover cleanly — no FleetStrip or per-workspace operator rows, singleton
 * rk-daemon Quake Drawer with route context chips + Current workspace | All
 * filter, and `/plan/$id` embedded Operator tab (`DAG | Operator` on desktop,
 * `Frontier | Graph | Operator` on mobile).
 *
 * Steps:
 * 1. Mock workspaces (`default`, `other`), singleton `rk-daemon` Host Operator,
 *    multi-workspace Activity & Cron payloads, and `/plan/573761b6c268`.
 * 2. On desktop (1280x800): showcase Host Overview without FleetStrip, open
 *    `/default/%401` and toggle `⌘J` Quake Drawer (`Host Operator · rk-daemon`,
 *    `from: default/@1` chip dismiss + `+ Re-attach context`), inspect `Tasks`,
 *    `Activity`, and `Cron` under `All`, then navigate to `/plan/$id` and
 *    click `Discuss with Operator` to switch to the embedded `Operator` tab.
 * 3. On mobile (375x812): open `/default/%401` with compose strip enabled,
 *    tap the hanging tongue to jump to `/rk-daemon/9?from=default/@1`, return
 *    via the chip, then open `/plan/$id` and switch to `Operator`.
 */
test("host operator UI cutover across desktop and mobile", async ({ page }, testInfo) => {
  const mobile = testInfo.project.name.includes("mobile");

  const stub = await mockPlanDag(page, { extraServers: ["other"] });
  void stub;

  await page.route("**/api/cron*", (route) => {
    const srv = new URL(route.request().url()).searchParams.get("server");
    const entries = [
      {
        id: "tick-default",
        name: "operator tick",
        schedule: { kind: "backoff", min: "60s", max: "30m" },
        target: { kind: "role", role: "operator" },
        payload: "tick",
        lastFired: NOW - 120,
        nextFire: NOW + 1800,
        server: "default",
      },
      ...(srv === "all"
        ? [
            {
              id: "tick-other",
              name: "other tick",
              schedule: { kind: "every", interval: "5m" },
              target: { kind: "role", role: "operator" },
              payload: "tick",
              lastFired: NOW - 60,
              nextFire: NOW + 300,
              server: "other",
            },
          ]
        : []),
    ];
    return route.fulfill({ json: { entries, deliveries: [] } });
  });

  await page.route("**/api/operator/activity*", (route) => {
    const srv = new URL(route.request().url()).searchParams.get("server");
    const rows = [
      {
        ts: NOW - 120,
        entry: "lp01",
        reason: "schedule",
        outcome: "no change",
        rung: 1,
        server: "default",
      },
      ...(srv === "all"
        ? [
            {
              ts: NOW - 60,
              entry: "lp02",
              reason: "trigger:manual",
              outcome: "ran · updated PR · 12s",
              rung: 0,
              server: "other",
            },
          ]
        : []),
    ];
    return route.fulfill({ json: { server: srv ?? "default", in_flight: null, rows } });
  });

  await mockStateSocket(page, {
    sessions: workspaceSessions("default", ""),
    sessionsByServer: {
      "rk-daemon": DAEMON_SESSIONS,
      other: workspaceSessions("other", "-other"),
    },
  });

  if (!mobile) {
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
    });

    await page.goto("/");
    await expect(page.getByTestId("host-plans-section")).toBeVisible({ timeout: READY_TIMEOUT });
    await beat(page, 1_500);

    await page.goto("/default/%401");
    await expect(page.getByText("default-work").first()).toBeVisible({ timeout: READY_TIMEOUT });
    await beat(page, 1_200);

    await page.keyboard.press(QUAKE_CHORD);
    const drawer = page.getByTestId("quake-terminal");
    await expect(drawer).toBeVisible();
    await expect(drawer.getByTestId("quake-terminal-host-label")).toHaveText(
      "Host Operator · rk-daemon",
    );
    await expect(drawer.getByTestId("quake-terminal-context")).toContainText(
      'from: default/@1 "default-work"',
    );
    await beat(page, 1_500);

    await drawer.getByRole("button", { name: "Detach tab context" }).click();
    await expect(drawer.getByTestId("quake-terminal-context-restore")).toBeVisible();
    await beat(page, 1_000);
    await drawer.getByTestId("quake-terminal-context-restore").click();
    await expect(drawer.getByTestId("quake-terminal-context")).toBeVisible();
    await beat(page, 1_000);

    await drawer.getByRole("tab", { name: "Tasks" }).click();
    await beat(page, 1_200);
    await drawer.getByTestId("quake-scope-all").click();
    await expect(drawer.getByTestId("watched-row-workspace").filter({ hasText: "other" })).toBeVisible();
    await beat(page, 1_500);

    await drawer.getByRole("tab", { name: "Activity" }).click();
    await beat(page, 1_200);
    await drawer.getByRole("tab", { name: "Cron" }).click();
    await beat(page, 1_200);

    await page.keyboard.press(QUAKE_CHORD);
    await expect(drawer).toHaveCount(0);

    await page.goto(`/plan/${PLAN_ID}`);
    await expect(page.getByTestId("plan-view-tabs")).toBeVisible({ timeout: READY_TIMEOUT });
    await beat(page, 1_400);

    await page.getByRole("button", { name: "Discuss with Operator" }).click();
    const pane = page.getByTestId("plan-operator-pane");
    await expect(pane).toBeVisible();
    await expect(pane.getByTestId("quake-terminal-context")).toContainText("Plan: Plan to Plan");
    await beat(page, 1_600);

    await pane.getByRole("tab", { name: "Activity" }).click();
    await beat(page, 1_400);
    return;
  }

  await page.addInitScript(() => {
    window.localStorage.setItem("hexokit-compose-strip", "true");
  });
  await page.goto("/default/%401");
  const tongue = page.getByTestId("quake-terminal-tongue");
  await expect(tongue).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(page, 1_400);

  await tongue.click();
  await expect(page).toHaveURL(/\/rk-daemon\/9\?from=default%2F%401/, { timeout: READY_TIMEOUT });
  await expect(page.getByTestId("quake-terminal-context")).toContainText(
    'from: default/@1 "default-work"',
  );
  await beat(page, 1_600);

  await page.goto(`/plan/${PLAN_ID}`);
  const mobileView = page.getByTestId("mobile-plan-view");
  await expect(mobileView).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(page, 1_400);

  await mobileView.getByRole("tab", { name: "Operator" }).click();
  const mobilePane = mobileView.getByTestId("plan-operator-pane");
  await expect(mobilePane).toBeVisible();
  await expect(mobilePane.getByTestId("quake-terminal-context")).toContainText(
    "Plan: Plan to Plan",
  );
  await beat(page, 1_600);
});
