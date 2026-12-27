/**
 * Demo: `<GridTerminal>` shared GPU/glyph-atlas browser renderer wired directly
 * to an isolated `hexomuxd` daemon via `/ws/grid/terminals` — showcasing
 * truecolor ANSI, wide CJK, color emoji, OSC 9;4 progress, OSC 52 clipboard
 * consent, theme switching, FindBar highlights, and multi-pane streaming on
 * both desktop and mobile viewports (`just demo grid-terminal-renderer`).
 *
 * Shared setup:
 * - `beforeAll` starts an isolated `hexomuxd` daemon under the rig's
 *   `$XDG_STATE_HOME/hexokit/mux/<muxId>` and spawns two scripted terminals.
 * - `afterAll` cleanly terminates the isolated `hexomuxd`.
 */
import { beat, expect, test } from "./_demo";
import { startIsolatedHexomux, type IsolatedHexomux } from "../e2e/_hexomux";

const MUX_ID = `demo-grid-${process.pid}`;
let mux: IsolatedHexomux;

test.beforeAll(async () => {
  mux = await startIsolatedHexomux(MUX_ID);
});

test.afterAll(async () => {
  await mux?.stop();
});

test("grid browser terminal renderer wired to live hexomuxd", async ({ page }) => {
  const s1 = await mux.createScriptedTerminal({ cols: 80, rows: 24 });
  const s2 = await mux.createScriptedTerminal({ cols: 80, rows: 24 });
  const t1 = String(s1.info.ref.terminalId);
  const t2 = String(s2.info.ref.terminalId);

  const params = new URLSearchParams({ muxId: MUX_ID, t: `${t1},${t2}` });
  await page.goto(`/__grid-terminal?${params.toString()}`);

  const term0 = page.getByTestId("grid-terminal-0");
  const term1 = page.getByTestId("grid-terminal-1");
  await expect(term0).toHaveAttribute("data-is-owner", "true");
  await expect(term1).toHaveAttribute("data-is-owner", "true");

  // Stream rich truecolor, CJK, emoji, OSC 9;4 progress, and OSC 52 consent
  s1.runScript(
    `printf '\\033[1;38;2;34;197;94mHexoMux Grid Renderer\\033[0m · 中文テスト 🚀\\r\\n'` +
      ` && printf '\\033[38;2;91;138;240mTruecolor RGB\\033[0m · \\033[4:3;38;2;245;158;11mCurly Underline\\033[0m\\r\\n'` +
      ` && printf '\\033]9;4;1;72\\007'` +
      ` && printf '\\033]52;c;aGV4b2tpdC1ncmlk\\007'`,
  );
  s2.runScript(`printf '\\033[38;2;192;132;252mPane #2 independent stream\\033[0m\\r\\nready> \\r\\n'`);

  await expect(term0.getByTestId("grid-accessible-layer")).toContainText("HexoMux Grid Renderer");
  await expect(term1.getByTestId("grid-accessible-layer")).toContainText("Pane #2 independent stream");
  await expect(term0.getByTestId("grid-clipboard-consent-bar")).toBeVisible();
  await beat(page, 900);

  // Dismiss OSC 52 consent safely
  await term0.getByTestId("grid-clipboard-deny").click();
  await expect(term0.getByTestId("grid-clipboard-consent-bar")).toBeHidden();
  await beat(page, 600);

  // Switch light / dark themes live
  await page.getByTestId("harness-theme-select").selectOption("default-light");
  await beat(page, 700);
  await page.getByTestId("harness-theme-select").selectOption("default-dark");
  await beat(page, 700);

  // Open FindBar and highlight match
  await page.getByTestId("harness-pane-0-find").click();
  const findBar = term0.getByTestId("grid-find-bar");
  await expect(findBar).toBeVisible();
  await findBar.getByLabel("Find query").fill("Truecolor");
  await expect(findBar.getByLabel("Match count")).toContainText("1/1");
  await beat(page, 900);
});
