# Plan: Plan Clear Queue: batch clearing of human blockers

**Change**: 261226-n47q-plan-clear-queue-hitl-clearing
**Intake**: `intake.md`

## Requirements

### Plan Machine: blocker cards

#### R1: One card model
`internal/planmachine` MUST provide a pure `ClearQueue(g *linear.PlanGraph) []BlockerCard` that returns one card per item of `linear.ComputeFrontier(g).HumanFrontier`, in that order. Card type and actions MUST be closed named types and follow the table in intake § 1. The CLI and the API MUST both use it.

- **GIVEN** a graph with a decision unlocking 3 issues, a gate unlocking 1 and an escalated `build` in Needs Input
- **WHEN** `ClearQueue` runs
- **THEN** it returns cards typed `decision`, `gate` and `stuck_agent` in human-frontier order
- **AND** a human kind with a canceled blocker is typed `canceled_edge` with `answer`, `cancel` and `chart`
- **AND** a Needs Input issue without a kind is `stuck_agent` without `retry`

#### R2: Question and options from Markdown
The question MUST come from `## Question`, else the description, else the title. Options MUST follow the five-step order in intake § 1, first match wins, with `recommended` and `source` set. Malformed text MUST degrade to fewer or no options, never to an error or a wrong recommendation. Within the source that supplies the options, marks and `Recommendation:` lines that disagree MUST yield no recommendation, and so MUST upstream results that recommend different things. A line names an option only when its whole label matches, up to sentence punctuation or the end. An option built from a `Recommendation:` line alone, with no `## Options` list, MUST be offered with its source but MUST NOT be marked recommended or preselected: free text has to be picked. Text that opens with an unambiguous placeholder (`TBD`, `to be decided`, `not decided`, `no recommendation` and similar) MUST NOT become an option or a recommendation, whatever follows. A word that can also be a real answer (`none`, `pending`, `unknown`) is a placeholder only when a list item gives it no detail. In a `Recommendation:` line such a word is a real answer when the card lists an option of that name. A line that opens with the label of the option marked `(recommended)` and goes on with a reason (because, since, due to) agrees with the mark.

- **GIVEN** a decision whose upstream `## Result` has an `## Options` list with one `(recommended)` item
- **WHEN** its own description has no options
- **THEN** the card lists the upstream options, names the upstream key as source and marks that one recommended
- **AND** a decision with no options anywhere has an empty (non-null) list
- **AND** a gate with none has the single option `Approve`

#### R3: Agents write options
`BuildContextPacket` MUST tell a `research` or `prototype` worker whose issue blocks a `decision` to end its `## Result` with the options considered and a `Recommendation:` line. Other packets MUST NOT change.

- **GIVEN** a `research` issue that blocks a `decision`
- **WHEN** its packet is built
- **THEN** the completion rule carries that instruction

### Plan Machine: answering

#### R4: One answer implementation
The comment, map bullet, Done sequence MUST live in `planmachine.RecordAnswer` with typed errors, used by the API route and the CLI fallback. It MUST stay retryable after a failure at any step. The HTTP contract of `POST …/answer` MUST NOT change, and its existing tests MUST pass unedited apart from moved unit tests.

- **GIVEN** an answer whose map update fails
- **WHEN** the same answer is sent again
- **THEN** no second comment is posted and the issue reaches Done

#### R5: Clear queue in the plan detail
`GET /api/plans/{id}` and `POST …/refresh` MUST return `clear_queue: BlockerCard[]`, never null, in `human_queue` order. `human_queue` MUST stay unchanged. `docs/specs/api.md` MUST document it.

- **GIVEN** a plan with two human blockers
- **WHEN** the detail is read
- **THEN** `clear_queue` holds two cards whose keys match `human_queue`

### Plan Machine: releasing work

#### R6: Immediate tick after a write
After a successful `answer` or `state`, the daemon MUST write the wake marker first and then start one background plan tick per bound workspace. The response MUST NOT wait for the tick. Kicks MUST coalesce to one running and one pending per workspace. No kick when the workspace's operator-loop entry is muted or `cron_ticker` is off. A workspace with no loop entry MUST still get the kick.

- **GIVEN** three answers sent within one second
- **WHEN** the first kick is still running
- **THEN** at most one more tick follows it
- **AND** the last answer is always covered by a tick that starts after it was written

#### R7: One tick at a time
`runBoundWorkspacePlanTick` MUST hold a per-workspace lock shared by the kick and the cron path, so two ticks of one workspace never overlap in the daemon. Ticks of different workspaces MUST NOT block each other.

- **GIVEN** a cron-driven tick in progress
- **WHEN** a kick arrives for the same workspace
- **THEN** it runs after the first finishes

#### R8: Retry of a dead attempt
`Tick` MUST drop the unfinished, escalated queue item of a **Ready** AI issue when its pane is gone, then dispatch the issue normally in the same pass. With a live pane, the existing repair to In Progress MUST still apply. `autopilot.Remove` MUST keep refusing an item that has a pane, but accepts an interrupted spawn, which nothing else can clear; a separate operation drops a spawned item and MUST refuse when its pane is alive or its liveness cannot be read. A dry run MUST NOT drop anything. The new attempt MAY reuse a worktree or branch only when this workspace's engine recorded it for the attempt it just dropped, and MUST NOT reuse one in which a live pane is working. Every other dispatch MUST ask for a new worktree. An attempt whose worktree setup failed MUST NOT be resumed silently in the half-prepared worktree, by a retry or by the engine's own respawn. A refusal that will not clear by itself MUST be found before the issue is claimed and MUST move it to Needs Input with the reason and a remedy that works and warns of any work it would delete; a refusal the next tick can resolve (a busy queue, unreadable panes, a queue that changed meanwhile) leaves it Ready with a warning. Releasing a claim MUST NOT overwrite a state set by someone else meanwhile.

- **GIVEN** an escalated issue whose tab is closed
- **WHEN** a human moves it to Ready and a tick runs
- **THEN** the old item is dropped and a new tab is dispatched with the same `plan-<key>` id
- **AND** when the pane snapshot failed, nothing is dropped and a warning is reported
- **AND** a second workspace bound to the same plan never opens an agent in the first one's worktree

### Plan Machine: notifications

#### R9: Quiescence and re-surfaced blockers
`Tick` MUST send one push when a plan enters HITL Quiescence, even if no blocker is new, and no further push until it leaves and re-enters. A blocker that leaves the human frontier and returns MUST notify again. A pass with both events MUST send one push that says both. The push names the top blocker and its unlock count and links to `/<workspace>?plan=queue`. A dry run MUST NOT send or mark anything.

- **GIVEN** a blocker already announced while an agent was running
- **WHEN** that agent finishes and nothing else can start
- **THEN** one push announces that the plan is waiting on the human
- **AND** the next pass sends nothing

### CLI

#### R10: `inbox`, `answer`, `chart`
`xk plan inbox [<project>]`, `xk plan answer <KEY> <text|->` and `xk plan chart <KEY>` MUST behave as in intake § 6, with `-L/--server` and `--json`. `answer` MUST go to the daemon first and fall back to `RecordAnswer` plus wake markers only when the daemon is unreachable, lacks the route, or has no key; an unknown plan or issue MUST be an error. `--option <n>` MUST reject a number the card does not have. `chart` MUST fail with a clear message when there is no daemon.

- **GIVEN** no running daemon
- **WHEN** `xk plan answer SHL-105 "Ship both"` runs
- **THEN** the answer is recorded in Linear and every bound workspace gets a wake marker
- **AND** `xk plan chart SHL-105` exits non-zero and says that the daemon is needed

#### R11: `clear`
`xk plan clear [<project>]` MUST step through the cards with accept, pick, custom, chart, skip, quit, and `retry`/`cancel` where the card allows them. It MUST re-read the queue before each card, confirm a cancel, keep going after a failed write, and end with a summary. Without a TTY it MUST exit with a usage error naming `inbox --json` and `answer`. It MUST NOT be an MCP tool.

- **GIVEN** three cards and the input accept, skip, custom
- **WHEN** the sweep runs
- **THEN** two answers are written, the skipped card is offered once more or reported as skipped, and the summary counts both

### Workspace UI

#### R12: Plan data without polling
The client MUST have typed calls for the list, detail, `answer`, `state` and `chart` routes, and a generation context for the `plans` event like `hosts`. The current workspace's plan MUST refetch on the event and on reconnect, never on a timer. The detail MUST be fetched only while the drawer is open.

- **GIVEN** an open drawer
- **WHEN** a `plans` event arrives
- **THEN** the list and the detail are fetched once each

#### R13: Pill
The top bar MUST show `Plan · Needs You (N)` in `server` and `terminal` modes for a workspace with a bound plan: amber when `N > 0`, green at `0`, neutral with a reason when the count is unknown. Unbound workspaces MUST show nothing. It MUST be reachable at 375px and open the drawer.

- **GIVEN** a plan row with an `error`
- **WHEN** the bar renders
- **THEN** the pill is neutral, not green, and explains why

#### R14: Drawer
The Clear Queue drawer MUST be a right side drawer on desktop and a full-screen sheet on mobile, on the current route, opened by `?plan=queue`, with the content in intake § 7. It MUST trap focus, close on `Esc`, and give text controls and pills accessible names and 36px coarse-pointer targets. Issue text MUST be rendered with raw HTML disabled, and links MUST carry `rel="noopener noreferrer"`.

- **GIVEN** an issue description containing `<img src=x onerror=…>`
- **WHEN** its card renders
- **THEN** the markup appears as text and no element is created

#### R15: Sweep behavior
**Save & Next** MUST advance at once and send in the background. One gesture MUST answer at most one card: a double click, a double tap or a held key MUST NOT act on the card that follows. A failed save MUST bring the card back with its error and the typed text. A refetch MUST NOT replace the card being read or its draft; it drops cards cleared elsewhere and appends new ones. A list or detail that briefly lacks the plan MUST NOT reset the sweep; only a different plan does. **Skip** moves the card to the end. **Chart in Tab** opens the returned tab and closes the drawer. A **Released** line MUST list issues that started since the drawer opened. A `loop: false` wake MUST show one notice.

- **GIVEN** the human is typing on card 2
- **WHEN** a `plans` event reports that card 3 was answered elsewhere and card 4 is new
- **THEN** card 2 and its text stay, card 3 is gone and card 4 is last

#### R16: Keyboard and palette
Drawer keys MUST be `1`–`9`, `Cmd/Ctrl+Enter`, `Esc`, and `S`/`C` outside text fields. The palette MUST offer `Plan: Clear queue` when a plan is bound and `Plan: Save and next`, `Plan: Skip blocker`, `Plan: Chart in tab`, `Plan: Retry agent` and `Plan: Cancel issue` while the drawer is open. Cancel from the palette MUST ask for the same confirmation as the button.

- **GIVEN** focus in the custom answer box
- **WHEN** the human types `s`
- **THEN** the letter is typed and the card is not skipped

### Verification

#### R17: Evidence without touching live Linear
Tests and recordings MUST use a fake Linear endpoint or mocked routes, never the live Linear workspace, a live `xk serve` or the user's tmux server. The change MUST ship a demo spec for desktop and mobile and a CLI transcript.

- **GIVEN** the CLI demo rig
- **WHEN** `just demo plan-clear` runs
- **THEN** the `xk` binary built for the rig talks only to the fake endpoint

### Non-Goals

- PR review cards, merging or approving PRs — left to SHL-13 by the user
- Drift cards, `xk plan propose`, authority exceptions beyond showing the card
- `xk skill plan`, the `/plan/$id` route, binding from the UI
- Retry hint text
- New environment variables or settings

### Design Decisions

#### Cards are computed on the server
**Decision**: `planmachine.ClearQueue` builds the cards, and the API and CLI serve the same value.
**Why**: Options and types come from Markdown and graph rules. Two parsers would drift.
**Rejected**: Parsing in the frontend — a second implementation that the CLI could not share.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

#### Marker first, then an in-process kick
**Decision**: Keep the durable wake marker and add a coalesced background tick in the daemon.
**Why**: The marker survives a crash but waits up to 30 s. The kick makes release immediate, and `Tick` is idempotent, so running both is safe.
**Rejected**: A shorter cron interval — it speeds up every workspace's idle work to serve one action.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

#### Retry is inferred from Ready plus a dead escalated item
**Decision**: `Tick` drops the old item when a Ready AI issue has an escalated attempt with no pane.
**Why**: `Tick` moves escalated issues to Needs Input itself, so only a human can put one back in Ready. No new API or state is needed.
**Rejected**: A dedicated retry route — moving the issue in Linear directly would still be stuck.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

#### CLI answers go through the daemon first
**Decision**: Post to the daemon and fall back to the shared function.
**Why**: The daemon holds the per-plan answer lock, the cache and the kick. The fallback keeps the CLI usable without a daemon.
**Rejected**: Always writing directly — viewers stay stale and concurrent map edits can lose a bullet.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

## Tasks

### Phase 1: Shared backend core

- [x] T001 Add `app/backend/internal/planmachine/blocker.go` with `BlockerType`, `BlockerAction`, `BlockerCard`, `BlockerOption`, `UpstreamResult` and `ClearQueue`, reusing `directUpstream` from `prompt.go`; table tests in `blocker_test.go` for every type and action set <!-- R1 -->
- [x] T002 Add question and option parsing (`app/backend/internal/planmachine/options.go`, `options_test.go`): section lookup, list items with label/detail split, `(recommended)`, `Recommendation:` lines, gate default, malformed input <!-- R2 --> <!-- rework: free-text recommendations preselected; see R2 -->
- [x] T003 [P] Extend the completion rule in `app/backend/internal/planmachine/prompt.go` for `research`/`prototype` issues that block a `decision`; extend `prompt_test.go` <!-- R3 -->
- [x] T004 Move the answer sequence from `app/backend/api/plans.go` to `app/backend/internal/planmachine/answer.go` as `RecordAnswer` with typed errors; map them back to the same statuses in `api/plans.go`; delete the old helpers; move or add unit tests for a failure at each step <!-- R4 -->
- [x] T005 Add `clear_queue` to the detail in `app/backend/api/plans_view.go` with a handler test, and document the field and card shape in `docs/specs/api.md` § Plans <!-- R5 -->

### Phase 2: Tick behavior

- [x] T006 Add the per-workspace tick lock around `runBoundWorkspacePlanTick` in `app/backend/cmd/xk/plan_tick.go`; test that same-workspace ticks serialize and different ones do not <!-- R7 -->
- [x] T007 Add the coalesced kick: a hook on `api.Server` called after the marker write in `handlePlanAnswer` and `handlePlanState` (`app/backend/api/plans.go`), wired in `app/backend/cmd/xk/serve.go`, bounded by a timeout, detached from the request and stopped on daemon shutdown; honor muted loops and `cron_ticker`; tests for coalescing, not waiting, muted, ticker off and no loop entry <!-- R6 -->
- [x] T008 Add `RemoveDead` (or a better-fitting name) in `app/backend/internal/autopilot/rm.go` with tests for dead, live, unreadable, unspawned and finished items <!-- R8 --> <!-- rework: failed setup must be remembered on the item; see R8 -->
- [x] T009 Use it in `app/backend/internal/planmachine/tick.go` for Ready AI issues with a dead escalated item, through a new `Env` function wired in `plan_tick.go`; check how re-dispatch treats the first attempt's surviving branch and worktree and handle it; tests for dead, live and unreadable panes and dry run <!-- R8 --> <!-- rework: refusals that never clear, and claim release; see R8 -->
- [x] T010 Add quiescence and re-surface notifications in `tick.go` and `dedupe.go`; give `Env.Notify` the deep link and send it through `sendNotifyWithURL`; keep dry runs from marking keys; tests for each scenario in R9 <!-- R9 -->

### Phase 3: CLI

- [x] T011 Add `xk plan inbox`, `answer` and `chart` in `app/backend/cmd/xk/plan_clear.go`, with a small daemon client over `resolveOrigin` and the fallback rules; register them in `plan.go`; tests over a fake daemon and fake Linear for each fallback case <!-- R10 -->
- [x] T012 Add `xk plan clear` (`app/backend/cmd/xk/plan_clear_sweep.go`): card rendering, prompt loop over injected input and output, TTY guard; scripted sweep tests including failed write, external clear, cancel confirmation and end of input <!-- R11 --> <!-- rework: no test for retry or a successful chart in the sweep -->
- [x] T013 Check the new verbs against the toolkit standards (`shll standards principles`, `help-dump`, `skill`); update `docs/site/skill.md` and any command inventory tests that cover `xk plan`; confirm no MCP row is added <!-- R11 -->

### Phase 4: Frontend

- [x] T014 Add plan types and calls to `app/frontend/src/api/client.ts` with tests; add the `plans` generation context to `src/contexts/session-context.tsx` and `emitPlans` to `tests/e2e/_state-socket-mock.ts` <!-- R12 -->
- [x] T015 Add `app/frontend/src/hooks/use-plan.ts` (current workspace's plan, detail only while open, refetch on event and reconnect, stale responses ignored) with tests <!-- R12 --> <!-- rework: a list without the workspace resets the sweep; see R15 -->
- [x] T016 Add the pill as a `rightItems` entry in `src/components/top-bar.tsx` with compact forms, `dropLast` and a menu row; unit tests for amber, green, neutral and unbound <!-- R13 -->
- [x] T017 Add the sweep reducer `src/components/plan-clear-queue/sweep.ts` (order, drafts, skip, optimistic save, failure return, refetch merge, released list) with tests <!-- R15 --> <!-- rework: double activation and reset rules; see R15 -->
- [x] T018 Add the drawer and card in `src/components/plan-clear-queue/`, lazy-loaded, with `useFocusTrap`, `useOccludes`, an `html: false` Markdown renderer, cancel confirmation, empty state and notices; component tests including the HTML-as-text case <!-- R14 R15 --> <!-- rework: double click answers two cards; a failed save after switching plans is silent; no retry test -->
- [x] T019 Add the `?plan=queue` search param next to `?settings=` (`src/router.tsx`, `src/app.tsx`), open and close through it, and navigate for Chart in Tab <!-- R14 -->
- [x] T020 Add drawer keys and `src/lib/palette/plan.ts`, wired where the other palette builders are; tests, including letters typed in a text field <!-- R16 --> <!-- rework: Retry and Cancel issue missing from the palette; see R16 -->

### Phase 5: Verification

- [x] T021 Add `app/frontend/tests/e2e/plan-clear-queue.spec.ts` (pill, three-card sweep, failed save, chart navigation, palette) at desktop and 375px, with JSDoc Proves/Steps comments; run it through `just test-e2e "plan-clear-queue"` <!-- R13 R14 R15 R16 --> <!-- rework: cover double click, retry and the two new palette entries -->
- [x] T022 Add `app/frontend/tests/demo/plan-clear-queue.demo.ts` and `app/backend/tests/demo/plan-clear.demo`; point the rig's `xk` at a fake Linear by linking `main.planEndpoint` in `build_cli` (`scripts/demo.sh`), never by an environment variable; run both once and `just test-demo` <!-- R17 -->
- [x] T023 Run the qualification checks that apply, one at a time: `just lint`, `just test-backend` and `just test-backend-race` for the touched packages, frontend type check and `just test-frontend` for the touched files; fix failures <!-- R17 --> <!-- rework: rerun the targeted checks for the reworked parts -->

## Execution Order

- T001 and T002 block T005, T011 and T012; T004 blocks T007 and T011
- T006 blocks T007; T008 blocks T009
- T005 blocks T014; T017 blocks T018
- Frontend tasks do not depend on Phase 3

## Acceptance

### Functional Completeness

- [x] A-001 R1: `ClearQueue` returns every human-frontier item once, in frontier order, with the type and actions from the intake table, and both the API and the CLI use it
- [x] A-002 R2: Options, recommendation and source follow the documented order for each source, with tests per source
- [x] A-003 R3: Only `research`/`prototype` packets that block a `decision` carry the options instruction
- [x] A-004 R4: `planmachine.RecordAnswer` is the only implementation of the answer sequence
- [x] A-005 R5: `clear_queue` is served by the detail and refresh routes and documented in `docs/specs/api.md`
- [x] A-006 R6: A successful `answer` or `state` starts a background tick per bound workspace after the marker is written
- [x] A-007 R8: A Ready issue with a dead escalated attempt is dispatched again in one pass
- [x] A-008 R9: Entering quiescence and a re-surfaced blocker each notify once, with a link that opens the drawer
- [x] A-009 R10: `inbox`, `answer` and `chart` work with `--json`, `-L` and an explicit project
- [x] A-010 R11: `clear` completes a scripted sweep using every action
- [x] A-011 R12: Plan data refetches on the `plans` event and on reconnect, with no timer
- [x] A-012 R13: The pill shows the four states correctly and opens the drawer
- [x] A-013 R14: The drawer opens from the pill, the palette and `?plan=queue`, as a side drawer on desktop and a full-screen sheet at 375px
- [x] A-014 R15: Save & Next, Skip, Chart in Tab, the Released line and the loop notice work as specified
- [x] A-015 R16: Every drawer action is reachable by keyboard and from the palette
- [x] A-016 R17: Demo specs exist and run against mocks or the fake endpoint only

### Behavioral Correctness

- [x] A-017 R4: The `answer` route's statuses, body and retry behavior are unchanged
- [x] A-018 R5: `human_queue` is unchanged
- [x] A-019 R8: `autopilot.Remove` still refuses a spawned item, and a live pane is still repaired to In Progress — **Verified against the revised R8: `Remove` refuses an item with a pane and accepts an interrupted spawn**

### Scenario Coverage

- [x] A-020 R6: A test shows that rapid answers produce at most one running and one pending tick, and that the last answer is covered
- [x] A-021 R7: A test shows that two ticks of one workspace never overlap
- [x] A-022 R15: Tests cover a refetch while a draft is being typed and a failed save returning with its text
- [x] A-023 R14: A Playwright spec covers the sweep at desktop and 375px

### Edge Cases & Error Handling

- [x] A-024 R6: No kick runs for a muted loop or with the cron ticker off, and shutdown does not leave a kick running
- [x] A-025 R8: An unreadable pane snapshot never drops a queue item
- [x] A-026 R10: A daemon `404` for an unknown issue is reported and does not trigger a direct write
- [x] A-027 R11: `clear` without a TTY, and at end of input, exits cleanly without writing anything unconfirmed
- [x] A-028 R13: An unknown count is never shown as green

### Code Quality

- [x] A-029 Pattern consistency: New code follows naming and structural patterns of surrounding code
- [x] A-030 No unnecessary duplication: Existing utilities reused where applicable, including `Capacity`, `ResolveRepoRoot`, `BuildChartPacket`, `directUpstream` and the frontend API client
- [x] A-031 Closed sets: New closed sets are named types with constants; switches over them pass `exhaustive`
- [x] A-032 Type narrowing: Frontend code prefers guards and discriminated unions over `as` casts
- [x] A-033 Durable first: Every acknowledged write is in Linear or on disk before the response
- [x] A-034 Focused functions: No new function over 50 lines without a clear reason, and no magic strings or numbers
- [x] A-035 Tests: Every new behavior has tests, and UI behavior has Playwright coverage
- [x] A-036 Comments: Comments state constraints and never narrate code or cite change IDs or PR numbers
- [x] A-037 No client polling and no new routes, settings or environment variables

### Security

- [x] A-038 R14: Issue text cannot inject HTML or script into the drawer
- [x] A-039 R10: The Linear API key never appears in CLI output, logs, errors or the demo transcript

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change leaves no existing code redundant; the earlier candidates (`maxPlanGistBytes`, `refetch` in `use-plan.ts`) are removed

## Deferred Findings

- should-fix — `app/backend/internal/planmachine/tick.go:526` (`releaseClaim`) — a failed read is tried again, but a failed write to Ready is not, and its warning does not say what to do: the issue stays In Progress with no queue item, never dispatched and never shown to the human
- should-fix — `app/backend/internal/autopilot/repo.go:209` (`reuseLeftover`) — the advice for a branch held by another worktree (`wt delete … --branch false`) does not say that uncommitted changes there are lost; the worktree can be a human's own

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | The kick lives behind a hook on `api.Server` and calls `runBoundWorkspacePlanTick` | `SetPlanLinear` and `planTickChangedFn` already wire the two packages this way | S:60 R:80 A:85 D:75 |
| 2 | Confident | A tick started by hand with `xk plan tick` is not covered by the daemon's lock | It is a separate process; the claim check in `Tick` stays the guard, as today | S:45 R:75 A:75 D:65 |
| 3 | Confident | The rig's fake Linear is reached by linking `main.planEndpoint` into the demo binary | The variable is initialized from a constant, so `-X` applies, and no environment variable is added | S:50 R:85 A:80 D:70 |
| 4 | Confident | An unreadable pane snapshot blocks the retry drop | Treating it as dead could start a second agent beside a live one | S:55 R:80 A:90 D:80 |
| 5 | Confident | Skipped cards return at the end of the drawer's sweep; the CLI may offer them once more or report them | The intake fixes the drawer's behavior and leaves the CLI's open | S:50 R:90 A:75 D:60 |
| 6 | Confident | Options are offered only on cards that take an answer, and a gate's implicit `Approve` is never marked recommended | A sign-off should be picked, not accepted by pressing Enter | S:50 R:85 A:75 D:65 |
| 7 | Confident | A recommendation is preselected only when everything said agrees: a `Recommendation:` line naming no option counts as disagreement, and a description that recommends outranks its upstream results for the options it lists | R2 asks for none over a wrong one; the decision's author writes the description after reading the research | S:65 R:90 A:80 D:70 |
| 8 | Confident | A card that is both a scope exception and a stuck agent is a scope exception, with no Retry | Retrying would dispatch the same out-of-scope work again | S:50 R:80 A:75 D:65 |
| 9 | Confident | `xk plan answer` and `chart` take the plan as `--project`, since the positional argument is the issue key | Follows the other verbs' default of the workspace's bound plan | S:55 R:85 A:80 D:70 |
| 10 | Confident | A one-line CLI answer is recorded as an `Outcome` bullet; longer Markdown is written as given | Matches what the drawer records while leaving authored results intact | S:50 R:85 A:75 D:65 |
| 11 | Confident | The CLI writes to Linear directly only when the daemon cannot take the write (no listener, no plan routes, no key), never after a timeout | A timed-out write may have happened, and repeating it could double the comment | S:55 R:70 A:85 D:75 |
| 12 | Confident | Retry reuses only the worktree or branch the dropped item recorded, without init or prepare, and refuses when a pane of any tmux server works there; a failed init forgets the recorded path; the dead item is dropped only at dispatch | R8 limits reuse to the record; another workspace is another tmux server, and dropping earlier would lose the record while capacity holds the retry | S:70 R:70 A:75 D:65 |
| 13 | Tentative | Retry does not special-case a closed PR | R8 covers dead attempts only; a PR closed unmerged can send the issue back to Needs Input | S:35 R:75 A:60 D:50 |
| 14 | Confident | The push names the first blocker of the human frontier, plus `new: KEY` when a different one just appeared | One push per pass has to carry both the most valuable item and the news | S:55 R:90 A:75 D:65 |
| 15 | Confident | The open drawer counts as a dialog for URL write-back, and `?plan=queue` survives app-layout navigations like `?settings=` | A tab opened by the next wave must not move the page under the sweep | S:45 R:90 A:80 D:70 |
| 16 | Confident | Save, Skip and Chart stay in the palette whenever the drawer is open and do nothing on a card that does not allow them; Retry and Cancel issue are listed only for a card that does | R16 names both behaviors | S:70 R:95 A:80 D:70 |
| 17 | Confident | A card takes actions 400 ms after it appears, and the second click of a double click is ignored | Longer than a double tap, shorter than reading a card; the click count covers a slower double-click setting | S:50 R:95 A:75 D:65 |
| 18 | Confident | `autopilot rm` accepts an interrupted spawn | Its escalation already sends the human to remove the item, and no command could; `wt` refuses a taken worktree name, so a missed tab is not doubled | S:50 R:80 A:80 D:70 |
| 19 | Confident | An option read from a `Recommendation:` line alone is offered but not preselected, with its origin in `detail` | Free text cannot be told from a hedge reliably, and a wrong preselection records a decision and marks the issue Done | S:55 R:90 A:80 D:70 |

19 assumptions (0 certain, 18 confident, 1 tentative).
