# Intake: Plan Clear Queue: batch clearing of human blockers

**Change**: 261226-n47q-plan-clear-queue-hitl-clearing
**Created**: 2026-12-26

## Origin

One-shot `/fab-new` invocation carrying the Plan Machine context packet for Linear issue **SHL-12** (https://linear.app/shllai/issue/SHL-12/phase-2b-batch-hitl-clearing-xk-plan-inboxclearanswerchart-workspace), dispatched on branch `plan-shl-12`. No prior conversation. The user answered three questions during intake: options use a Markdown `## Options` section, PR review cards are left out, and verification uses a fake Linear only. Other decisions come from the brief, `docs/specs/plan-to-plan/spec-plan-machine.md` § 5, `docs/memory/hexokit/plan-machine.md`, and a read of the merged SHL-6 (#1516), SHL-10 (#1517, #1518) and SHL-8 (#1519) code.

> **SHL-12 — Phase 2b: Batch HITL Clearing (xk plan inbox/clear/answer/chart + Workspace Clear Queue Drawer)** (kind `build`, repo `hexokit`)
>
> One focused surface to return after hours away and clear every human blocker in one sweep:
>
> * CLI: `xk plan inbox` (ranked by `unlock_count`), `xk plan clear` (interactive sequential sweep with accept/custom/chart/skip), `xk plan answer <KEY>`, `xk plan chart <KEY>`.
> * Deduped `xk notify` when new `HITL_ACTIONABLE` items surface or workspace reaches **HITL Quiescence**.
> * Workspace UI (inside existing workspace route, Constitution IV compliant):
>   * `Plan · Needs You (N)` pill in bound workspace header/sidebar (amber when `N > 0`, green at `0`).
>   * Stepped **Clear Queue Drawer** (desktop side drawer + 375px mobile full-screen sheet): `1 of N` cards sorted by unlock impact, pre-packaged upstream `## Result`s & recommended options, option pills + custom answer box, **Save & Next** (triggers streaming background `tick`), **Skip**, and **Chart in Tab**.
>
> **Exit test (Phase 2):** Run a mixed AI + Human plan until HITL Quiescence; return, clear 3 blockers in <5 minutes from the Clear Queue, and observe Wave 2 AI tabs launch immediately while clearing.

Plan policy: authority `build`, merge mode `cherry-pick-ladder`.

**Upstream invariants that bind this change**

- SHL-10: every dispatched AI leaf has the Autopilot ID `plan-<key>` with `depends_on: []`; `Tick` is idempotent and verifies GitHub PRs directly.
- SHL-8: render `human_queue` from `GET /api/plans/{id}` in order; refetch on the `plans` event and on reconnect. `answer` takes only `decision`/`gate` and is safe to retry. `state` never sets Done. Reuse `planmachine.Capacity`, `ResolveRepoRoot` and `BuildChartPacket`.
- SHL-8 caveats this change has to deal with: `chart` returns `500` and opens nothing while any tmux server is unreadable and no tab is visible; `loop: false` means the workspace never ticks; an escalated issue moved to Ready is not re-dispatched while its `plan-<key>` queue item exists.

The packet says PR #1519 is not merged yet. It is: this branch starts at `acb347547`, its merge commit.

**Completion and handoff rules**

- Exactly **1 scoped PR**, with `(SHL-12)` in the title and `Closes SHL-12` in the body. No AI attribution in commits, PR or code (user's global rule).
- If the work needs more PRs or another repo, do NOT open untracked PRs: propose Backlog sub-issues via `xk plan issue create 573761b6c268 --parent SHL-12 ...` and escalate.
- Before finishing, record a concise (<10 lines) handoff via `xk plan result SHL-12 "<outcome, invariants, caveats>"`.

## Why

1. **Problem.** The loop now runs AI work until only human blockers remain, but there is no place to clear them. `xk plan show` prints a list; answering takes three separate commands (`xk plan result`, `xk plan map update`, `xk plan issue state <KEY> Done`) or a visit to Linear. The web UI shows nothing about the plan at all, although its API exists.
2. **Consequence of not doing it.** The human is the bottleneck of every plan, and each blocker costs a context hunt across Linear, GitHub and tmux tabs. SHL-7 and SHL-13 are blocked on this change.
3. **Why this approach.** One card model, computed once on the server and used by both the CLI and the drawer, so they cannot disagree about what is blocked, what the options are or what an answer writes. The drawer is an overlay on the existing workspace route, so the fixed route set (Constitution IV) is unchanged. Answers release work while the human is still reading the next card.

## What Changes

### 1. The blocker card (`internal/planmachine/blocker.go`, new)

A pure function `ClearQueue(g *linear.PlanGraph) []BlockerCard`, in `linear.ComputeFrontier(g).HumanFrontier` order. No re-ranking anywhere.

```go
type BlockerCard struct {
    Key         string          `json:"key"`
    Title       string          `json:"title"`
    URL         string          `json:"url"`
    Kind        string          `json:"kind"`
    Type        BlockerType     `json:"type"`
    UnlockCount int             `json:"unlock_count"`
    Reason      string          `json:"reason"`
    Question    string          `json:"question"`
    Options     []BlockerOption `json:"options"`   // {label, detail, recommended, source}
    Upstream    []UpstreamResult `json:"upstream"` // {key, title, url, result}
    Actions     []BlockerAction `json:"actions"`
}
```

`BlockerType` and `BlockerAction` are closed named types (`code-quality.md`).

| `type` | When | `actions` |
|---|---|---|
| `decision` | human-owned `decision` | `answer`, `chart` |
| `gate` | human-owned `gate` | `answer`, `cancel`, `chart` |
| `stuck_agent` | AI kind in Needs Input | `retry`, `cancel`, `chart` |
| `canceled_edge` | any kind with a canceled or duplicate blocker (wins over the rows above) | `answer` for human kinds; `cancel`, `chart` |
| `scope_exception` | `build` under `authority: explore` | `cancel`, `chart` |

Skip is always available and is client-side only; it writes nothing.

An issue with no `kind` label in Needs Input is typed `stuck_agent` without `retry`, since nothing would dispatch it.

**Question**: the body of the description's `## Question` section, else the whole description, else the title.

**Options** come from Markdown that people and agents already write. First match wins:

1. An `## Options` section (any heading level) in the issue's own description: one option per top-level list item.
2. The same section in a direct upstream `## Result`.
3. A `Recommendation:` or `Recommended:` line (optional list marker and bold) in the description or a direct upstream `## Result`: one option, recommended.
4. A `gate` with none of these: the single option `Approve`.
5. A `decision` with none of these: no options, custom answer only.

```markdown
## Question
Which workspace switching model should SHL-107 implement?

## Options
- **Ship both** — sidebar badges stay visible, Cmd+K jumps fast (recommended)
- **Sidebar only** — simpler to maintain
```

The bold lead, or the text before ` — `, is the `label`; the rest is `detail`. An item is recommended when it contains `(recommended)`, or when a `Recommendation:` line names its label. No existing decision issue (SHL-2, SHL-3, SHL-4) uses this format, so the no-options path must read well.
<!-- clarified: Markdown `## Options` convention, chosen by the user over a fenced YAML block and over a recommendation line alone -->

Add one line to `BuildContextPacket`'s completion rule for `research` and `prototype` issues that block a `decision`: end the `## Result` with the options considered and a `Recommendation:` line. That makes Path B of spec § 5.2 produce cards with options.

### 2. One answer implementation (`internal/planmachine/answer.go`, new)

`recordPlanAnswer`, `checkAnswerable`, `postPlanResult`, `sameMarkdown`, `firstContentLine` and `recordPlanDecision` live in `api/plans.go` today. Move them to `planmachine.RecordAnswer` with typed errors, so the CLI and the API run the same sequence: `## Result` comment, map bullet (decisions only), Done. The HTTP contract and its existing tests must not change.

### 3. API additions

- `GET /api/plans/{id}` (and `refresh`) gains `clear_queue: BlockerCard[]`. `human_queue` stays as it is.
- `POST …/state` with `Ready` keeps its contract. Its effect on a stuck issue changes through § 5.
- `docs/specs/api.md` documents the new field and the card shape.

No new routes.

### 4. Immediate release while clearing

Today an answer writes a cron wake marker that the daemon reads on its next 30 s tick, and only if the workspace has an operator-loop entry. Add an in-process kick so the unlocked work starts at once:

- After a successful `answer` or `state`, the daemon still writes the marker first (durable, Constitution II), then starts one plan tick per bound workspace in the background. The request does not wait for it.
- Wire it as a hook on `Server`, set by `xk serve` to `runBoundWorkspacePlanTick`.
- `runBoundWorkspacePlanTick` takes a per-workspace lock, shared by the kick and the cron path. Two concurrent ticks are not safe: both can claim the same Ready issue, the second `Enqueue` fails on the duplicate id, and its rollback moves a running issue back to Ready.
- Kicks coalesce: at most one running and one pending per workspace, so clearing three cards quickly never queues three ticks.
- No kick when the operator-loop entry is muted or the `cron_ticker` setting is off: the user stopped the loop on purpose.
- The later marker-driven tick finds nothing to do, since `Tick` is idempotent.

A workspace with no operator-loop entry gets its first wave from the kick. Dispatching should create the operator state file that makes the daemon seed the loop entry; verify this during apply. If it does not, the drawer's notice (§ 7) is the only signal.

### 5. Retry of a stuck agent

`Tick` skips any issue whose `plan-<key>` item is still queued, so moving an escalated issue to Ready does nothing, and a stuck card could never be cleared. Fix it in `Tick`:

- A **Ready** AI issue whose queue item is unfinished, escalated, and has no live pane can only be a human retry, because `Tick` itself moves escalated issues to Needs Input. Drop that item, then dispatch normally.
- `autopilot.Remove` refuses items that have spawned. Add a narrow engine operation (working name `RemoveDead`) that drops a spawned item only when its pane is gone. Keep `Remove`'s behavior.
- When the pane is still alive, today's repair path applies: the issue goes back to In Progress and the agent keeps its tab. The card's first action is then to open that tab.
- During apply, check that re-dispatch copes with the first attempt's surviving branch and worktree.

Retry carries no hint text in this change. The human can edit the issue description, or use Chart in Tab.

### 6. CLI

New file `cmd/xk/plan_clear.go`. All verbs follow the existing `xk plan` pattern: `-L/--server` and an optional project argument to choose the plan, `--json` for the standard envelope.

| Verb | Behavior |
|---|---|
| `xk plan inbox [<project>]` | Ranked cards: key, type, unlock count, title, recommended option. `--json` returns the cards. An empty queue exits 0. |
| `xk plan answer <KEY> <text \| ->` | Records the answer. `--option <n>` takes the nth card option instead of text; `--gist` sets the map line. Decision and gate only. |
| `xk plan chart <KEY>` | Focuses or opens the issue's tab and prints its canonical tab URL. |
| `xk plan clear [<project>]` | Interactive sweep, below. |

```text
[1/3] SHL-105 · DECISION · unlocks 3
Which workspace switching model should SHL-107 implement?
  SHL-102 result: Built Sidebar + Cmd+K prototypes (docs/specs/.../nav.html)
  1) Ship both (recommended)   sidebar badges stay visible, Cmd+K jumps fast
  2) Sidebar only              simpler to maintain
[a] accept 1  [1-2] pick  [e] custom  [c] chart  [s] skip  [q] quit > a
✓ SHL-105 Done · 1 workspace woken
```

- `clear` needs a TTY. Without one it exits with a usage error naming `inbox --json` and `answer`. It has no `--json`.
- The prompt letters follow the card's `actions` (`r` retry, `x` cancel). Cancel asks for confirmation.
- Before each card, the queue is re-read, so an item answered elsewhere is dropped and a new one is appended.
- `chart` goes through the daemon's `POST …/chart`, because the per-issue lock and the refusal rules live there. With no daemon it fails and says so.
- `answer`, and the writes in `clear`, go to the daemon first. That gives one per-plan lock, a fresh cache for viewers and the kick from § 4. When the daemon is unreachable or answers `404` for the route or `503` for a missing key, the CLI calls `planmachine.RecordAnswer` directly and writes the wake marker for every bound workspace. A `404` for an unknown plan or issue is an error, not a fallback. Falling back is safe because the sequence is retryable.
- `clear` is interactive and must not be exposed as an MCP tool. Check the other verbs against the toolkit standards (`shll standards principles`, `help-dump`, `skill`), and update `docs/site/skill.md` if it covers `xk plan`.

### 7. Workspace UI

**Data.** `src/api/client.ts` gains typed calls for the list, detail, `answer`, `state` and `chart` routes. `session-context.tsx` handles the global `plans` event with a generation context, exactly like `hosts` / `useHostsGen`. A `usePlan(server)` hook finds the plan whose `workspaces` contains the current server and refetches on the event and on reconnect. The client never polls. The detail is fetched only while the drawer is open.

**Pill.** `Plan · Needs You (N)`, one entry in the top bar's right-cluster registry (`rightItems` in `top-bar.tsx`), in `server` and `terminal` modes:

- Hidden when the workspace has no bound plan.
- Amber (`signal-yellow`) when `N > 0`, green at `0`. The label carries the meaning too, so color is not the only cue.
- With no Linear key or a failed plan load it is neutral and its tooltip gives the reason. It must never show green for an unknown count.
- `dropLast`, with compact bar forms, and a menu row when it overflows. At 375px it must stay reachable.
- It goes in the top bar, not the sidebar: the brief allows either, and the sidebar hides the workspace header when one workspace is shown.

**Drawer** (`components/plan-clear-queue/`, new), an overlay on the current route:

- Desktop: right side drawer. Mobile: full-screen sheet with safe-area padding. Reuse `useFocusTrap` and `useOccludes("modal", …)`; no Sheet primitive exists.
- URL-addressable as `?plan=queue`, following the `?settings=` precedent. It is an overlay, not a route. Notifications link to it.
- Header: plan name, `1 of N`, close. The card shows type, `Unlocks N`, key and title, the question, upstream results (collapsible) and evidence links (Linear issue, PR, live tab).
- Option pills are a radio group with the recommended one marked and preselected. A text box takes a custom answer, or a note when a pill is selected.
- The recorded result is `- **Outcome:** <option or custom text>` plus `- **Notes:** <note>` when present. The gist is the option label or the first line of the custom text.
- **Save & Next** advances at once and sends the answer in the background. A failed save puts the card back with its error and the typed text intact. Closing the drawer with a save still pending does not cancel it.
- **Skip** moves the card to the end of this sweep. **Chart in Tab** calls the route with the current server and session, closes the drawer and navigates to the returned tab. **Cancel issue** asks for confirmation.
- The sweep keeps its own order: a refetch updates cards, drops those cleared elsewhere and appends new ones, but never swaps the card being read or its draft.
- A **Released** line lists issues that started since the drawer opened, each linking to its tab. This is what makes the exit test's "Wave 2 launches while clearing" visible.
- If `woke` reports `loop: false`, show one notice that the workspace has no running loop and later waves will not start by themselves.
- Empty state: "Nothing needs you", with counts of running and blocked issues, or plan complete.

**Text rendering.** Issue text comes from Linear, so it is untrusted markup. `viewer/markdown.ts` renders raw HTML by design and must not be reused. Use `markdown-it` with `html: false`, loaded lazily with the drawer, and open links with `rel="noopener noreferrer"`.

**Keyboard** (Constitution V): `1`–`9` pick an option, `Cmd/Ctrl+Enter` saves, `Esc` closes; `S` skips and `C` charts when focus is outside the text box. Palette: `Plan: Clear queue` whenever a plan is bound, plus `Plan: Save and next`, `Plan: Skip blocker` and `Plan: Chart in tab` while the drawer is open. No new global chord.

### 8. Notifications

`Tick` already sends one deduplicated push for newly surfaced blockers. Two gaps against the brief:

- **Quiescence is never announced by itself.** If the last blocker surfaced while an agent was still running, nothing is sent when that agent finishes and the plan stops. Track a `quiescent:<slug>` key: notify on entering quiescence, clear the key on leaving it. When a blocker surfaces in the same pass, send one push that says both.
- **A blocker that returns is silent.** The dedupe key is cleared only when an issue reaches a terminal state, so an agent that is retried and gets stuck again never notifies. Clear the key whenever the issue is not on the human frontier in a pass.

The push names the top item and its unlock count, as in spec § 4.3, and links to `/<workspace>?plan=queue` through the existing `sendNotifyWithURL`. Deduplication stays in memory for the daemon's lifetime, so a restart can repeat one push.

### 9. Tests and evidence

- **Go unit**: option parsing (each source, none, malformed), card types and actions, `RecordAnswer` with a failure at each step, retry with a dead, live and absent pane, quiescence and re-surface notifications.
- **Go HTTP / daemon**: `clear_queue` shape; an answer kicks a tick without the response waiting; coalescing; no concurrent ticks for one workspace; no kick when muted.
- **CLI**: scripted `clear` sweeps over a fake Linear, non-TTY refusal, daemon-first with each fallback case.
- **Frontend unit**: sweep reducer (skip, failed save, refetch mid-card, external clear), pill states, HTML in issue text rendered as text.
- **Playwright**: pill, a three-card sweep, failed save, chart navigation and the palette, at desktop and 375px, with JSDoc intent comments.
- **Evidence**: `just demo` recordings on desktop and mobile, and a CLI transcript (`app/backend/tests/demo/plan-clear.demo`). The rig needs a fake Linear endpoint; `planEndpoint` is only a Go variable today, so a built binary cannot be pointed at one.

**Do not write to the live Linear workspace to test this.** The user chose a fake Linear on the rig plus read-only live calls. The PR states that the live exit test is still open for them to run. The required SHL-12 `## Result` handoff is not a test and still applies.

Run through `just` recipes only, within the budgets in Constitution § Fast Feedback.

### Out of scope

- **PR review cards** (approve, merge, request changes), confirmed by the user. PRs waiting on the human do not count in the pill. `ComputeFrontier` puts In Review issues in their own bucket, not on the human frontier, and the API has no merge action. Merging also needs its own authority rules, which SHL-13 owns.
- Upstream-drift cards, `xk plan propose` and authority exceptions beyond showing the card (SHL-13).
- `xk skill plan` (SHL-7), the `/plan/$id` route (SHL-9).
- Binding a workspace from the UI.

## Affected Memory

- `hexokit/plan-machine`: (modify) blocker cards and the options convention, shared answer implementation, in-process kick and per-workspace tick lock, retry of a dead attempt, quiescence notifications, new CLI verbs. The "never dispatched again" and "nothing consumes it" statements change.
- `hexokit/operator-autopilot`: (modify) the operation that drops a spawned item whose pane is gone.
- `hexokit/api-and-sockets`: (modify) `clear_queue` on the plan detail.
- `hexokit/ui/top-bar`: (modify) the plan pill in the right cluster.
- `hexokit/ui/dialogs-and-state`: (modify) the Clear Queue drawer, `?plan=queue`, the `plans` generation context.
- `hexokit/ui/keyboard-and-palette`: (modify) the `Plan:` palette actions and drawer keys.

## Impact

- **Backend, new**: `internal/planmachine/{blocker,answer}.go`, `cmd/xk/plan_clear.go`.
- **Backend, modified**: `api/{plans,plans_view,router}.go`, `cmd/xk/{plan,plan_tick,serve}.go`, `internal/planmachine/{tick,prompt,dedupe}.go`, `internal/autopilot/rm.go`.
- **Frontend, new**: `components/plan-clear-queue/`, `hooks/use-plan.ts`, `lib/palette/plan.ts`.
- **Frontend, modified**: `api/client.ts`, `contexts/session-context.tsx`, `components/top-bar.tsx`, `app.tsx`, `router.tsx` (search param).
- **Docs**: `docs/specs/api.md`. The `## Options` convention belongs in `spec-plan-machine.md` § 5.2; specs are human-curated, so propose it in the PR rather than rewriting the spec silently.
- **Dependencies**: none new (`markdown-it` is already a dependency). No plan state on disk.
- **External load**: one extra Linear graph read per kick, bounded by coalescing. No added `gh` calls outside `Tick`.
- **Size**: large for one PR, but the parts are useful only together, and the plan allows one PR for this issue.

## Open Questions

- How should the rig point a built binary at the fake Linear? Constitution IV limits environment variables to deployment binding, so an env override needs care. A test-only build of the rig binary is the first thing to try.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Four CLI verbs, the pill and the drawer exactly as named in the brief | Brief and spec § 5.2 list them | S:95 R:80 A:95 D:95 |
| 2 | Certain | Queue order is `ComputeFrontier`'s human frontier; no client or CLI re-sorts | Stated SHL-8 invariant | S:95 R:85 A:95 D:95 |
| 3 | Certain | The drawer is an overlay on the existing route, addressable as `?plan=queue` | Brief requires the existing route; `?settings=` is the precedent | S:75 R:85 A:90 D:80 |
| 4 | Confident | One card model computed in `internal/planmachine` and served as `clear_queue` | CLI and drawer must agree; the frontend would otherwise parse Markdown a second time | S:60 R:80 A:85 D:75 |
| 5 | Certain | Options come from an `## Options` list or a `Recommendation:` line in Markdown | Asked — user chose it over YAML and over a recommendation line alone | S:95 R:70 A:85 D:95 |
| 6 | Certain | Move the answer sequence into `planmachine` and share it | No-duplication rule; the sequence is already tested | S:70 R:85 A:90 D:85 |
| 7 | Confident | CLI answers go to the daemon first and fall back to the shared function | One lock, fresh viewers and the kick; the fallback keeps the CLI usable without a daemon | S:45 R:80 A:75 D:55 |
| 8 | Confident | An in-process tick follows an answer, with a per-workspace lock and coalescing | Brief says "immediately"; the marker alone waits up to 30 s | S:75 R:70 A:80 D:65 |
| 9 | Confident | No kick when the loop is muted or the cron ticker is off | Both are explicit user switches | S:40 R:85 A:75 D:65 |
| 10 | Confident | Retry drops the dead Autopilot item inside `Tick` | Without it a stuck-agent card cannot be cleared; SHL-8 named the gap | S:60 R:65 A:75 D:65 |
| 11 | Certain | PR review cards are out of scope | Asked — user left them to SHL-13, although spec § 5.1 lists the card | S:95 R:80 A:85 D:95 |
| 12 | Confident | The pill lives in the top bar's right cluster | Brief allows header or sidebar; the sidebar header is hidden for a single workspace | S:55 R:85 A:75 D:55 |
| 13 | Confident | Save & Next is optimistic, and a failed save returns the card with its draft | An answer takes several Linear calls; waiting on each would break the sweep | S:65 R:85 A:80 D:70 |
| 14 | Confident | Issue text renders with `markdown-it` and `html: false` | Linear text is untrusted, and the present viewer allows raw HTML | S:45 R:85 A:90 D:75 |
| 15 | Confident | Notification dedupe stays in memory; add quiescence and re-surface keys | Matches documented behavior; a repeated push after a restart is minor | S:65 R:85 A:75 D:65 |
| 16 | Certain | Evidence runs against a fake Linear; the live exit test is left open in the PR | Asked — user declined a scratch Linear project; how the rig reaches the fake is an open question | S:95 R:75 A:75 D:90 |

16 assumptions (7 certain, 9 confident, 0 tentative, 0 unresolved).
