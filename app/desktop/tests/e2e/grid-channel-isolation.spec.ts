/**
 * Desktop Grid channel isolation e2e: stable HexoKit and canary HexoKit Grid
 * share one `XDG_CONFIG_HOME` (`appData`) root without colliding on Chromium's
 * `SingletonLock` or sharing `userData`, Grid's welcome surface renders Grid
 * channel branding (`HexoKit Grid`, `xk-grid`, `:6133`), and an explicit
 * `--user-data-dir` switch is preserved without clobbering.
 *
 * Shared setup: each test creates a fresh temp `appData` root (`XDG_CONFIG_HOME`)
 * plus a disposable Grid app directory containing a copy of the compiled
 * `app/desktop/dist` and a `package.json` with `"name": "hexokit-desktop"` and
 * `"hexokitChannel": "grid"` — deliberately keeping `"name": "hexokit-desktop"`
 * to prove `main.ts`'s pre-lock `resolveUserDataIsolation` isolates `userData`
 * and `SingletonLock` on its own even before `extraMetadata.name` is applied.
 * `afterEach` closes every launched Electron instance and removes all temp dirs.
 * No developer config, live daemon, or host-global state is touched.
 */
import { test, expect, _electron, type ElectronApplication } from "@playwright/test";
import { spawn } from "node:child_process";
import { cpSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";

const DESKTOP_DIR = join(__dirname, "..", "..");
const READY_TIMEOUT = process.env.CI ? 20_000 : 10_000;
const requireFromDesktop = createRequire(join(DESKTOP_DIR, "package.json"));
const ELECTRON_BIN: string = requireFromDesktop("electron");

const cleanupApps: ElectronApplication[] = [];
const cleanupDirs: string[] = [];

function makeTempDir(prefix: string): string {
  const dir = mkdtempSync(join(tmpdir(), prefix));
  cleanupDirs.push(dir);
  return dir;
}

/** Build a disposable Grid app directory pointing at the compiled dist/ with
 *  `package.json` keeping `"name": "hexokit-desktop"` and `hexokitChannel: "grid"`. */
function createGridAppDir(): string {
  const dir = makeTempDir("rk-desktop-grid-app-");
  cpSync(join(DESKTOP_DIR, "dist"), join(dir, "dist"), { recursive: true });
  writeFileSync(
    join(dir, "package.json"),
    JSON.stringify({
      name: "hexokit-desktop",
      version: "4.1.0-grid.0",
      main: "dist/main.js",
      hexokitChannel: "grid",
    }),
  );
  return dir;
}

async function launchChannelApp(
  appDir: string,
  xdgConfigHome: string,
  extraArgs: string[] = [],
): Promise<ElectronApplication> {
  const app = await _electron.launch({
    args: [".", "--no-sandbox", ...extraArgs],
    cwd: appDir,
    env: {
      ...process.env,
      XDG_CONFIG_HOME: xdgConfigHome,
      RK_CONFIG_DIR: join(xdgConfigHome, "rk-config"),
    },
  });
  cleanupApps.push(app);
  return app;
}

test.afterEach(async () => {
  while (cleanupApps.length > 0) {
    const app = cleanupApps.pop();
    await app?.close().catch(() => {});
  }
  while (cleanupDirs.length > 0) {
    const dir = cleanupDirs.pop();
    if (dir) rmSync(dir, { recursive: true, force: true });
  }
});

/**
 * Proves: launching HexoKit Grid while stable HexoKit is running on the same
 * `appData` root isolates Grid's `userData` (`hexokit-grid-desktop`) and
 * `SingletonLock`, keeps both apps open side by side with Grid branding on the
 * welcome page, and routes a second Grid launch to Grid rather than stable.
 *
 * Steps:
 * 1. Launch stable HexoKit against a fresh `XDG_CONFIG_HOME` with no
 *    `--user-data-dir`; wait for its welcome window and verify `userData` is
 *    `<xdg>/hexokit-desktop` with 1 window.
 * 2. Launch HexoKit Grid (`hexokitChannel: "grid"`, `name: "hexokit-desktop"`)
 *    against the same `XDG_CONFIG_HOME`; wait for its welcome window.
 * 3. Verify Grid stays alive with `app.getName() === "HexoKit Grid"` and
 *    `userData === <xdg>/hexokit-grid-desktop`, while stable still has only 1 window.
 * 4. Assert Grid's welcome page displays `HexoKit Grid`, `:6133`, and exposes
 *    `runkitShell.{channel,productName,cliName,defaultPort}` for Grid.
 * 5. Spawn a second Grid process against the same `XDG_CONFIG_HOME`; verify it
 *    exits cleanly after triggering `second-instance` on Grid (2 Grid windows)
 *    while stable remains untouched at 1 window.
 */
test("stable and Grid run side-by-side with isolated userData, locks, and Grid branding", async () => {
  const xdgHome = makeTempDir("rk-desktop-shared-xdg-");
  const gridAppDir = createGridAppDir();

  const stableApp = await launchChannelApp(DESKTOP_DIR, xdgHome);
  const stablePage = await stableApp.firstWindow();
  await stablePage.waitForLoadState("load");

  const stableInfo = await stableApp.evaluate(({ app, BrowserWindow }) => ({
    userData: app.getPath("userData"),
    windows: BrowserWindow.getAllWindows().length,
  }));
  expect(stableInfo.userData).toBe(join(xdgHome, "hexokit-desktop"));
  expect(stableInfo.windows).toBe(1);

  const gridApp = await launchChannelApp(gridAppDir, xdgHome);
  const gridPage = await gridApp.firstWindow();
  await gridPage.waitForLoadState("load");

  const gridInfo = await gridApp.evaluate(({ app, BrowserWindow }) => ({
    name: app.getName(),
    userData: app.getPath("userData"),
    windows: BrowserWindow.getAllWindows().length,
  }));
  expect(gridInfo.name).toBe("HexoKit Grid");
  expect(gridInfo.userData).toBe(join(xdgHome, "hexokit-grid-desktop"));
  expect(gridInfo.windows).toBe(1);

  // Stable must NOT have received a second-instance duplicate window.
  const stableWindowsAfterGrid = await stableApp.evaluate(
    ({ BrowserWindow }) => BrowserWindow.getAllWindows().length,
  );
  expect(stableWindowsAfterGrid).toBe(1);

  // Grid welcome page renders Grid branding and preload channel metadata.
  await expect(gridPage.locator("#welcome-title")).toHaveText("HexoKit Grid", {
    timeout: READY_TIMEOUT,
  });
  await expect(gridPage.locator("#tagline")).toHaveText(
    "Connect to a running HexoKit Grid instance.",
  );
  await expect(gridPage.locator("#url")).toHaveAttribute(
    "placeholder",
    "http://100.101.2.3:6133",
  );
  expect(await gridPage.title()).toBe("HexoKit Grid — Connect");

  const gridShellMeta = await gridPage.evaluate(() => {
    const s: unknown = Reflect.get(window, "runkitShell");
    if (typeof s !== "object" || s === null) return null;
    return {
      channel: Reflect.get(s, "channel"),
      productName: Reflect.get(s, "productName"),
      cliName: Reflect.get(s, "cliName"),
      defaultPort: Reflect.get(s, "defaultPort"),
    };
  });
  expect(gridShellMeta).toEqual({
    channel: "grid",
    productName: "HexoKit Grid",
    cliName: "xk-grid",
    defaultPort: 6133,
  });

  // Launching a second Grid instance forwards second-instance to Grid, not stable.
  const secondGridExit = await new Promise<number | null>((resolve, reject) => {
    const child = spawn(ELECTRON_BIN, [".", "--no-sandbox"], {
      cwd: gridAppDir,
      env: {
        ...process.env,
        XDG_CONFIG_HOME: xdgHome,
        RK_CONFIG_DIR: join(xdgHome, "rk-config"),
      },
      stdio: "ignore",
    });
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error("second Grid launch did not quit after failing single-instance lock"));
    }, READY_TIMEOUT);
    child.once("error", (err) => {
      clearTimeout(timer);
      reject(err);
    });
    child.once("exit", (code) => {
      clearTimeout(timer);
      resolve(code);
    });
  });
  expect(secondGridExit).toBe(0);

  await expect
    .poll(() => gridApp.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().length), {
      timeout: READY_TIMEOUT,
    })
    .toBe(2);

  const stableWindowsAfterSecondGrid = await stableApp.evaluate(
    ({ BrowserWindow }) => BrowserWindow.getAllWindows().length,
  );
  expect(stableWindowsAfterSecondGrid).toBe(1);
});

/**
 * Proves: an explicit `--user-data-dir` CLI flag passed to a Grid launch is
 * preserved untouched rather than being overwritten to `hexokit-grid-desktop`.
 *
 * Steps:
 * 1. Create a disposable Grid app directory and a custom temp `userData` path.
 * 2. Launch Grid with `--user-data-dir=<customDir>`.
 * 3. Verify `app.getPath("userData")` equals `<customDir>`.
 */
test("explicit --user-data-dir override is preserved on Grid launches", async () => {
  const xdgHome = makeTempDir("rk-desktop-xdg-");
  const customUserData = makeTempDir("rk-desktop-custom-userdata-");
  const gridAppDir = createGridAppDir();

  const gridApp = await launchChannelApp(gridAppDir, xdgHome, [
    `--user-data-dir=${customUserData}`,
  ]);
  const page = await gridApp.firstWindow();
  await page.waitForLoadState("load");

  const actualUserData = await gridApp.evaluate(({ app }) => app.getPath("userData"));
  expect(actualUserData).toBe(customUserData);
});
