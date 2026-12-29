---
type: memory
description: "The `xk operator autopilot` execution engine in `internal/autopilot`. Covers per-workspace pass locks over host `state.yaml`, host-wide `StatusHost` aggregation and non-daemon mutation workspace rules, orthogonal execution fields, `WorktreeNameFor`, Q1–Q5 rules, inline `Attempt.PR` tracking, `needs_code_from` ancestry skip/stack/cherry-pick, wt-pinned spawn/respawn, and escalations."
---
# Operator Autopilot

**Domain**: run-kit

## Overview

`internal/autopilot` (`app/backend/internal/autopilot`, CLI in `cmd/xk/operator_autopilot.go` and `operator_autopilot_admin.go`) is the operator's deterministic execution engine: wt-fetched spawn, one respawn, completion recording, and inline PR tracking for `Attempt` records. It reads and writes `operator.Attempt` records directly inside host `state.yaml` ([operator-state](/hexokit/operator-state.md)), scoped to `attempt.Workspace == env.Server` and serialized per workspace by `pass-<ws>.lock`. There is no separate engine file and no projection sync. Every pass re-derives what to do from `state.yaml` plus facts read from tmux, git, and GitHub, then acts. Statuses are derived, never stored; behavior is a row in the `Q1`–`Q5` table. The operator-loop wrapper runs a pass before any model call ([operator-loop](/hexokit/operator-loop.md)), and chat runs the same verbs; the daemon never runs one. An escalation appends a `by: run` note directly onto `attempt.Notes` plus a notification.

The engine tracks each done attempt's open PR inline on `Attempt.PR` (§ Inline PR tracking). The operator run readies, arms, merges, and restacks PRs and handles red checks and conflicts.

## Requirements

### Requirement: Verbs and exit codes

`xk operator autopilot` has seven children, each with `-L/--server` and `--json` (the shared `{"ok":true,"result":{…}}` envelope): `queue`, `step`, `stop`, `status`, `rm`, `resume`, `pause`. `status` is a pure read that defaults to all workspaces present in `state.yaml` via `autopilot.StatusHost` when `-L` is omitted and scopes to one workspace when `-L <ws>` is passed. Every mutating verb (`queue`, `step`, `stop`, `rm`, `resume`, `pause`) resolves a concrete non-`rk-daemon` workspace via `operatorWorkspaceOrCaller` (explicit `-L <ws>` refusing `rk-daemon`, else caller's workspace when inside a regular workspace pane, else exit `2` requiring `-L <workspace>`). `queue` takes a JSON array on stdin; `rm <id>`, `resume <id>` and `pause <id>` take one attempt id. `queue`, `step`, `stop`, `rm`, `resume` and `pause` take the workspace pass lock; `status` takes none and writes nothing; `queue --dry-run` and `step --dry-run` read but neither write nor lock. No verb waits for CI. Exit codes: 0 ok (a `busy` result included, except `queue`), 1 operational (state file busy or unreadable, a state write failed, a gh lookup failed, `queue` finding the lock held), 2 usage or invalid input. Human output caps every list at 20 entries with an exact total, a truncation notice and `--all`; `--json` is always complete. `step --dry-run` prints each decided row as an action `dry-run: <action> <item> (<row>)` (e.g. `dry-run: spawn plan:ws:AB12 (Q2)`) and lists no waits. Help text states exactly what the implementation does, pinned by CLI tests.

`Env` is the engine's seam set: a `Runner` (argv-slice `exec.CommandContext` with a per-class timeout — git/gh/wt 30s, fab 10s), a `Spawner`, a `Panes` snapshot (`Snapshot` and `PID`), a `Session` resolver, `StatePath` (defaulting to `operator.HostStatePath()`), `Server` (workspace label), a clock, `Notify func(ctx, title, body)`, and `ReportPlanDone`. The engine never injects text into a pane. `cmd/xk` builds one production Env for `step`, `queue`, `stop`, `rm`, `resume`, `pause` and the run wrapper, wiring `Notify` to `sendNotify`; tests may pass nil. Git behaviour is tested against real temp repos (bare origin plus clones) with a hermetic git identity pinned by `main_test.go`; `gh` and `fab` go through a scripted runner fake.

### Requirement: Host state storage

Execution state lives directly on `Attempt` records and `plan_done` in host `<state>/hexokit/operator/state.yaml` (`version: 2`, mode `0600` via `operator.Mutate` and `fsatomic`, never holding `state.yaml.lock` across subprocesses). Every `Attempt` belongs to a workspace (`Workspace`), uses canonical key `plan:<ws>:<KEY>` for Plan Machine dispatches (or a validated custom ID), and carries `queue`, `group`, `merge_mode`, `task` | `change` | `bare`, `plain`, `runner` (`fab`|`plain`), `deliverable` (`pr`|`result`), `needs_code_from`, `stack_strategy` (`none`|`stacked`|`cherry-pick`), `auto_merge` (`*bool`), `base`, `repo`, `stop_stage`, `paused`, `spawning`, `respawned`, `skipped`, runtime binding `pane`/`pane_pid`/`session`/`branch`/`worktree`/`base_sha`, `reuse_worktree`/`reuse_branch`, `failed_worktree`, `spawned_by`, `stage`, `agent`, `done_at`, `escalated`, `upstream_results` (shared `operator.UpstreamResultSnapshot`), inline `pr` (`*operator.AttemptPR`), `reported`, `quiet`, `answered_note_at`, `notes`, `checked_at`, `unchanged`, `failures`, `added_at`, and `updated_at`. `plan_done` maps `<workspace>:<group>` to the newest reported `done_at` timestamp (pruned when the workspace's queue has no remaining items in that group).

Non-monotone PR facts (`state`, `mergedAt`, `mergeable`, `isDraft`, `mergeStateStatus`) are probed by `operator.Check` onto `Attempt.PR.Last` and read fresh every pass; `Attempt.PR.Terminal` (`"merged"` | `"closed"`) marks a finished PR. `OwnedIDs` returns attempt IDs for the workspace. Legacy `<slug>.autopilot.yaml` and `<slug>.yaml` files are folded into `state.yaml` once by `operator.MigrateLegacy` ([operator-state](/hexokit/operator-state.md)).

#### Scenario: Unified state.yaml without sidecar engine files
- **GIVEN** a host with no `<slug>.autopilot.yaml`
- **WHEN** `xk operator autopilot queue` writes items for workspace `ws`
- **THEN** `state.yaml` exists with mode `0600` holding the new `Attempt` records with `workspace: ws`, and no `.autopilot.yaml` file is created

### Requirement: Inline PR tracking

Row `Q1` (`ActionRecordDone`) records `Attempt.DoneAt` when unset and, while `needsPRTrack(a)` holds (`EffectiveDeliverable() != DeliverableResult && a.PR == nil`), looks up the finished attempt's branch PR and records it inline on `Attempt.PR` directly in `state.yaml` (no separate `pr-<n>` watch is created).

- `trackPR` runs `gh pr view <branch> --json number,url,state,headRefName` in `a.Repo` using `itemBranch(st, a)` (`st.BranchMap[a.Change].Branch` when non-empty, else `a.Branch`).
- The guard compares `headRefName` to the expected branch before persisting `Attempt.PR`. A missing or mismatched head leaves `Attempt.PR` nil and escalates once per key.
- With a matching head:
  - `MERGED` writes `&operator.AttemptPR{Number: v.Number, Terminal: "merged"}`.
  - `CLOSED` writes `&operator.AttemptPR{Number: v.Number, Terminal: "closed"}`.
  - `OPEN` resolves `owner/name` via `gh repo view --json nameWithOwner -q .nameWithOwner`, derives `Then` via `a.EffectiveAutoMerge()` (`merge-auto: ready and merge this PR when its required checks are green` when true, `watch: route conflicts and red checks to the authoring agent; merge only on the user's word` when false), writes `&operator.AttemptPR{Number: v.Number, RepoNWO: nwo, CheckEvery: "5m", DoneWhen: 'state == "MERGED"', Then: then, Last: {}}` onto `Attempt.PR`, and reports `ActPRTracked` (`pr-<n>`).
- A `no pull requests found` result or unhandled state leaves `Attempt.PR` nil for a quiet retry on the next pass. A failed state write escalates and leaves `Attempt.PR` nil.
- `operator.Check` probes `Attempt.PR` directly while `a.IsDone() && a.PR != nil && a.PR.Terminal == ""` and `!a.Paused` ([operator-state](/hexokit/operator-state.md)).

#### Scenario: Inline PR tracking
- **GIVEN** a done attempt `plan:ws:A1` on branch `plan-a1` whose PR #41 is `OPEN` in `owner/name`
- **WHEN** `step` runs
- **THEN** `plan:ws:A1` carries `pr: {number: 41, repo_nwo: owner/name, check_every: "5m", done_when: 'state == "MERGED"', then: …}`, no separate `pr-41` watch exists in `watches`, `ActPRTracked` reports `pr-41`, and a second `step` skips `trackPR` for `plan:ws:A1`

#### Scenario: No PR yet, or an ended PR
- **GIVEN** a done attempt whose branch has no PR
- **WHEN** `step` runs
- **THEN** `pr` remains nil and nothing is escalated; the next pass retries once it exists
- **AND** a PR that reads `MERGED` or `CLOSED` sets `pr.terminal` to `merged` or `closed`

### Requirement: Single-writer pass lock

`Step`, `Enqueue`, `Stop`, `Remove`, `Resume` and `Pause` each take an exclusive, non-blocking `flock` (`LOCK_EX|LOCK_NB`) on `<state dir>/pass-<ws>.lock` (`0600`, beside `state.yaml`) for the whole verb. Distinct workspaces execute passes concurrently without blocking each other. A caller finding its workspace lock held writes nothing and returns `Busy: true`: exit 0, one human line saying another autopilot pass is running on this server and to retry later, `"busy":true` in `--json`. `queue` is the exception: it prints `busy: another autopilot pass is running on this server; queue not written, retry` and exits 1. The OS releases a `flock` when the process dies, so a crash never leaves the lock held. `state.yaml.lock` is separate and never held across a subprocess; every `operator.Mutate` loads fresh state inside the lock and updates atomically, so `xk operator track`, `xk operator check`, the daemon, and concurrent workspace passes never lose writes.

- **GIVEN** a process holds `pass-ws1.lock` **WHEN** `step`, `stop`, `rm` or `resume` runs on `ws1` **THEN** it returns `busy`, makes no state write and runs no git/gh/wt/fab/tmux mutation
- **GIVEN** a process holds `pass-ws1.lock` **WHEN** `step` runs on `ws2` **THEN** `ws2` acquires `pass-ws2.lock` and completes without waiting for `ws1`

### Requirement: Pass shape

The pass used by `step`, `queue`, `stop`, `rm`, `resume`, and the operator run wrapper runs under the workspace pass lock:

1. **Observe** — load `state.yaml` via `operator.Load`, take one pane snapshot, and evaluate completion for each unfinished attempt in `workspace` with a live or recorded pane: a `deliverable: "result"` attempt completes when `panesKnown` is true and the pane is gone or its `AgentState` is `idle`, `stopped`, or `exited` (never calling `plainAgentDone` / `gh pr view`); a fab attempt completes when its pane stage reaches `ship` or its `stop_stage` (read from `fabstatus.Memo.Derive`); a plain-agent PR attempt (`plain` or `runner: plain`, or any task in a repo without `fab/`) completes when its branch PR is merged or open with required checks not pending (`gh pr view <branch> --json url,state`, then `gh pr checks <branch> --required --json state`). A branch with no PR is not yet done ("no pull requests found"); any other failed lookup escalates (`completion PR lookup failed: …`, `completion checks lookup failed: …`).
2. **Derive** — a queue status per attempt in `workspace`: first match, pure (`deriveQueue`).
3. **Decide** — `decide(st, facts, workspace)` is pure (no I/O, no `ctx`) and walks the `Q1`–`Q5` rule table; at most one decision per attempt, first matching row in table order. Every reachable status has a row or an explicit entry in `waitTable`; an undeclared combination reports `unmatched` (pinned by table test).
4. **Execute** — one executor per typed action (`record-done`, `spawn`, `respawn`, `skip`, `escalate`) in attempt order. No action sees another's effect through a status: a successor acts on the next pass. A hard error in one executor does not stop later actions.
5. **Report completed plans** — re-read `state.yaml` and publish eligible group completions for `workspace`. The pass joins execution and reporting errors.

**Executors act on a re-read item.** Before acting, an executor re-reads the `Attempt` from `state.yaml` and skips it with `item <id> changed externally; skipped` when it vanished or its decision fingerprint changed since observe. Non-idempotent actions (`spawn`, `respawn`, `skip`, `escalate`) write intent to `state.yaml` first (`spawning`; `respawned` with `spawning`; `skipped`; the `escalated` key). Idempotent `record-done` writes `done_at` while unset and populates inline `Attempt.PR` when `pr` is nil.

### Requirement: Plan completion reporting

After execution, the pass re-reads `state.yaml`. A named group in `workspace` qualifies when every stored attempt in it has a valid RFC 3339 `done_at` and none is paused or skipped. Completion means the queue's stopping criteria are met, so a pipeline plan can report while its PRs are ready for review. The stable report ID is `plan-done:<group>:<latest done_at in Unix seconds>`. The suppression marker is stored at `st.PlanDone[workspace+":"+group]` and pruned when `workspace` has no remaining attempts in that group.

The report carries the group name, item count, and PR URLs in attempt order. Each lookup runs `gh pr view <branch> --json url,headRefName` in the attempt's repo using `itemBranch(st, a)`. A URL counts only if the lookup succeeds, the returned head equals that effective branch, and the URL is nonempty.

`Env.ReportPlanDone` appends the event to the server's cron history. A successful report adds the `plan-done` action with the group as its item and `<count> items` as its detail, then persists the marker in `state.yaml`. A failed publish returns a pass error and leaves that group's completion unrecorded, while other groups can still report. Reporting runs only in writing passes with the reporter wired. [Cron](/hexokit/cron.md)

### Requirement: Derived statuses

Statuses are derived every pass, never stored. **Attempt status** (`deriveQueue`), first match: `done` (`done_at` set, or completion observed this pass) › `paused` › `skipped` › `pending` (no pane, no `spawning`) › `spawn-unknown` (`spawning` set and no live pane, including a stale dead pane id left by a crashed respawn) › `spawned` (pane alive) › `dead` (pane recorded, not alive).

### Requirement: Rule table

The rule table selects per-attempt actions from derived statuses (`Q1`–`Q5`):

| Row | Status | Guard | Action |
|---|---|---|---|
| Q1 | `done` | `attempt.DoneAt` unset or `needsPRTrack(attempt)` (`deliverable != result && attempt.PR == nil`) | `record-done` (writes `done_at` when unset and looks up the PR when `pr` is nil) |
| Q2 | `pending` | — | `spawn` (writes `spawning`) |
| Q3 | `spawn-unknown` | not yet escalated | `escalate` `spawn interrupted: …` |
| Q4 | `dead` | respawn unspent | `respawn` (writes `respawned` and `spawning`) |
| Q5 | `dead` | respawn spent | `skip` (writes `skipped`, then escalates) |

`waitTable` covers `done` once `done_at` and PR tracking are settled, `paused`, `skipped`, `spawn-unknown` after Q3, and `spawned`. Stuck agents surface through `operator.Check`'s `agent_aged` condition. See [Operator State](/hexokit/operator-state.md#requirement-conditions-and-edge-triggered-verdicts).

**Escalate-once** rows (`Q3`) guard on and write `attempt.Escalated` keyed by reason. A persisting condition decides an explicit `wait` on later passes and appears in `StepResult.Escalations` only on its first sighting. Note text is written for humans and the brief but never read by an engine decision.

### Requirement: Escalations

An `escalate` action, on the first sighting of its dedupe key only, appends a note `by: run` with text `escalated: <reason>` (capped at `operator.NoteTextCap`) directly to `attempt.Notes` and sends a fail-silent notification through `Env.Notify` (title = the attempt id, or `autopilot` for an item-less escalation; body = the reason). Notes are always `by: run`; there is no `--by` flag on `queue` or `step`. `StepResult.Escalations` remains for CLI output and for the wrapper's judgment set ([operator-loop](/hexokit/operator-loop.md)).

A `step` pass reports its decided actions in attempt order: `spawned`, `respawned`, `cherry-picked`, `paused`, `done`, `pr-tracked`, `removed`, `resumed`, and escalations. `pr-tracked` is reported when `trackPR` records an open PR inline on `Attempt.PR`.

`escalatePRTracking` checks the re-read attempt's `Escalated` map under the pass lock. Missing repo or branch, a failed PR lookup, a head-branch mismatch, a missing PR number for an open PR, and a failed or malformed `nameWithOwner` lookup enter `StepResult.Escalations` only on the first sighting of each key, while leaving `Attempt.PR` nil so the tracking attempt stays eligible on each pass.

### Requirement: Queue

`xk operator autopilot queue [--mode <m>] [--group <name>] [--dry-run] < entries.json` takes the workspace pass lock, validates entries, writes N pending `Attempt` records into `state.yaml` in one `Mutate`, and then runs one pass. Entries are `id`, `repo`, `change` | `task` | neither (bare), optional `plain`, `runner` (`RunnerKind`: `fab`|`plain`), `deliverable` (`DeliverableKind`: `pr`|`result`), `needs_code_from` (`[]string`), `stack_strategy` (`StackStrategy`: `none`|`stacked`|`cherry-pick`), `auto_merge` (`*bool`), `base`, `depends_on` (rejected if non-empty per D2; empty/omitted accepted), `stop_stage` and `paused` (`true` queues the entry held until `resume`). Unknown keys are a usage error. `ParseRunnerKind`, `ParseDeliverableKind`, and `ParseStackStrategy` validate closed-set values before any write. Entry IDs may be canonical `plan:<ws>:<KEY>` (parsed via `operator.ParseAttemptID`, rejecting mismatched workspace when `-L` is set) or standard `itemIDRe` strings. A lock held by another pass writes nothing and exits 1 with the busy line (§ Single-writer pass lock). Once `state.yaml` write succeeded, an error in the follow-up pass does not fail the queue: the receipt reports the queued items plus the pass's actions and escalations (the pass error as an escalation) and the command exits 0.

- **D2 retirement of standalone `depends_on` queues**: entries are never chained implicitly onto predecessors, and any entry with non-empty `depends_on` is rejected with `*operator.InvalidError` (`standalone autopilot depends_on queues are retired; use Linear Plan Machine blocks edges for multi-step DAGs`). Linear Plan Machine owns all multi-step DAGs and supplies unmerged predecessor branches via `needs_code_from`.
- **Orthogonal resolution and legacy mapping**:
  - `plain: true` with empty `runner` maps to `runner: "plain"`; `plain: true` with `runner: "fab"` is rejected (`*InvalidError`). Empty `runner` with `!plain` preserves auto-detection (`fab/` present → `fab`, absent → `plain` for task entries). Explicit `runner: "plain"` or `deliverable: "result"` with a `change` or non-empty `stop_stage` is rejected.
  - Empty `deliverable` defaults to `pr`.
  - `--mode` defaults `stack_strategy` and `auto_merge` when omitted: `merge-auto` → `none`, `auto_merge: true`; `integration-branch` → `none`, `auto_merge: false`; `stacked-prs` → `stacked`, `auto_merge: false`; `cherry-pick-ladder` → `cherry-pick`, `auto_merge: false`. Explicit `stack_strategy` and `auto_merge != nil` override mode defaults.
  - Every `needs_code_from` ref must pass `safeBranch`. `stack_strategy: "none"` rejects non-empty `needs_code_from`; `stack_strategy: "stacked"` rejects `len(needs_code_from) > 1` (and conflicts with `base` when `len == 1`); `stack_strategy: "cherry-pick"` permits `0..N` refs.
- **Stamping**: every attempt gets `Workspace`, optional `IssueKey`, `queue` (the queue id), and `merge_mode`, resolved once as `--mode` > rk setting `operator.merge_mode` > `cherry-pick-ladder`; the receipt prints `mode: <name> (flag|setting|default)`. An invalid setting value is an error naming the valid set.
- **Group**: `--group <name>` stamps `group` on every item of that call (`omitempty`). The name must pass `tmux.ValidateGroupName` (including the reserved `_rk-` prefix guard); an explicitly empty `--group ""` is refused. The receipt carries `group` and prints `group: <name>` beside `mode:`.
- **Rejected before any write** (usage error, `--dry-run` included): non-empty `depends_on`, duplicate ids (checked against both `Attempts` and `Watches` in `state.yaml`), repos that are not absolute git roots, invalid branches, invalid `base` on `origin`, and the `plain` / `runner` / `deliverable` / `needs_code_from` / `stack_strategy` conflicts above.
- **Explicit membership**: queue work for a workspace is `st.Attempts` filtered by `Workspace == env.Server`. A `Watch` created with `xk operator track add` is never spawned or listed by `autopilot status`; `track add` rejects IDs that collide with existing `Attempt` IDs.

### Requirement: Remove, pause, resume and stop

`xk operator autopilot rm <id>` takes the workspace pass lock and drops an **attempt with no `pane`** from `state.yaml`, then runs one pass. Any spawned attempt or non-attempt id is a usage error (exit 2). An attempt with `spawning` and no pane qualifies: under the pass lock its spawn was interrupted, and only a human can tell whether a window was left behind.

`xk operator autopilot pause <id>` takes the pass lock and sets `paused` on one unspawned attempt (no `pane`, no `spawning`, not done); a spawned, done or non-attempt id is a usage error (exit 2) and an already-paused one a no-op.

`xk operator autopilot resume <id>` takes the pass lock, clears `skipped` or `paused` on that one attempt, and runs one pass. An item with neither flag set, or an unknown id, is a usage error (exit 2) that writes nothing.

`stop` sets `paused` on every unspawned, unfinished attempt for the workspace in `state.yaml` (live panes are untouched), then runs the full pass.

#### Scenario: Spawned attempt is not removable
- **GIVEN** spawned `plan:ws:A1`
- **WHEN** `rm plan:ws:A1` runs
- **THEN** it exits 2 with a message that it has spawned

#### Scenario: Non-attempt id
- **GIVEN** a watch `pr-41` in `state.yaml`
- **WHEN** `rm pr-41` or `resume pr-41` runs
- **THEN** the command exits 2 naming an unknown id and writes nothing

### Requirement: Dropping a dead attempt

`autopilot.RemoveDead` drops an unfinished attempt whose pane is gone so its id can be queued again, and returns the worktree and branch it recorded (`Leftover`). `autopilot.RemoveRetryable` and `autopilot.CheckRetryable` provide the corresponding seam for dead finished attempts (`done_at` set with no live pane, such as closed-PR or drifted-upstream retries), returning an empty `Leftover` when `done_at` is set so retries start in a fresh worktree while `RemoveDead` continues to refuse finished items. Both paths enforce the same safety guards (live pane, unreadable pane snapshot, interrupted spawn `StuckError`), run no pass, and answer `ErrQueueBusy` when the workspace pass lock is held. Both have no autopilot CLI verb; the [Plan Machine](/hexokit/plan-machine.md#requirement-retry-of-a-dead-attempt) calls them for retries. `CheckDead` gives the same answer as `RemoveDead` without changing anything. A `StuckError` is a refusal only a human can clear, and its text says how.

An entry queued with a `Leftover` (`reuse_worktree`, `reuse_branch`) opens in that worktree, else on that branch, without init or `Prepare`. The spawn escalates instead when a pane of any tmux server works in the worktree, when that cannot be read, or when the branch is checked out elsewhere.

#### Scenario: Occupied worktree
- **GIVEN** a retry whose recorded worktree holds a pane of another tmux server
- **WHEN** the item is spawned
- **THEN** no window opens and the escalation names the worktree

### Requirement: Completion and code inheritance

Completion and code-inheritance checks during `Observe` and `Spawn`:

- a fab attempt completes when `done_at` is set, `.status.yaml` `ship` is done or skipped, or `stop_stage` is reached;
- a change-less PR attempt (`plain` or `runner: plain`, or a task in a repo without `fab/`, with `deliverable != "result"`) completes when its branch has an open PR whose **required** checks pass (`gh pr checks <n> --required`) or a merged PR, persisted as `done_at`;
- a `deliverable == "result"` attempt completes when `done_at` is set or `resultDeliverableDone` observes pane exit or `AgentState` in `{idle, stopped, exited}`.
- Code inheritance uses `needs_code_from` + `stack_strategy` (`none`, `stacked`, `cherry-pick`) exclusively; every branch read from shared state (`Attempt.Branch`, `BranchMap`, `needs_code_from`) passes `safeBranch` before any fetch, worktree, push or gh call, with invalid branches escalating without mutation.

### Requirement: Spawn

For each `pending`, unpaused attempt in the workspace, in order, the engine:

1. targets the item's `repo` and picks the base ref `origin/<base>` — the item's `base`, else the default branch (resolved through verified `origin/HEAD` → `gh repo view` → a `main`/`master` probe, all local reads). When `needs_code_from` is empty, the engine runs no `git fetch` and no `git rev-parse` of the base: wt fetches and pins it (step 3). When `needs_code_from` is non-empty, `filterUnmergedRefs` runs `git fetch origin` in `repo` and filters each ref via `git merge-base --is-ancestor origin/<ref> origin/<base>`, skipping already-merged refs silently and escalating without spawning if any ref is missing or git fails. For `stacked` with one surviving unmerged ref in `needs_code_from`, `BaseRef` becomes `origin/<ref>`.
2. applies the confidence gate: an existing fab change whose `.status.yaml` score is below 3.0 is not spawned (escalation); raw-text entries skip it.
3. writes `spawning` (RFC 3339) to `state.yaml`, then opens the worktree and tab through `internal/riff` in-process ([rk-riff](/hexokit/xk-riff.md) § `wt create` Invocation and Receipt): `WorktreeName` = `operator.WorktreeNameFor(attempt)` (`plan-<lower(KEY)>` for `plan:<ws>:<KEY>` so `:` never enters git branch names or macOS paths), `WorktreeBase` = the base ref with `WorktreeFetch` and `WorktreeNoUpstream`, the landing session, window marked `auto` with note `"<id> · <stage>"`. The landing session is the item's `group` when set — ensured by the spawner (`SpawnRequest.EnsureSession` → `tmux.EnsureSessionOnServer`) — else the role-aware default session. The spawn's agent preset follows the group → workspace ladder. wt fetches `origin`, resolves the base ref, cuts the branch, and returns a receipt with no upstream tracking. A wt failure opens no window, clears `spawning`, leaves the item `pending`, and escalates by wt exit code (exit 3 fetch failed, exit 2 unresolved base ref, exit 7 init failed storing `failed_worktree`, or wt version gate `< v0.1.8`).
4. adds dependency code from `needs_code_from` by `stack_strategy` (`StackStrategy`):
   - **`cherry-pick` (`cherry-pick-ladder`)**: when `needs_code_from` is non-empty, `prepareWorktree` cherry-picks each surviving unmerged `origin/<ref>` onto `origin/<base>` in order (`git cherry-pick --no-commit origin/<base>..origin/<ref>`, skipping ancestors of `origin/<base>` or `HEAD`, committing `"operator: cherry-pick <ref> dependency"`). Conflicts run `git cherry-pick --abort`, roll back the worktree, escalate, and open no tab.
   - **`stacked` (`stacked-prs`)**: when `needs_code_from` holds one surviving unmerged ref, `BaseRef` is `origin/<ref>` and PR target base is `<ref>`; when already merged into `origin/<base>`, spawn falls back cleanly to `origin/<base>`. Base is recorded via `fab status set-base-branch` or a trailing `/fab-new` instruction. An explicit `base` while stacking escalates with nothing spawned.
   - **`none` (`merge-auto`)**: no chaining; `origin/<base>` independently; non-empty `needs_code_from` escalates without spawning.
5. activates the pointer for an existing change (`fab change switch <change>`, fail-soft) and records non-default base via `fab status set-base-branch`.
6. builds the prompt (`buildPrompt`): items with `deliverable == "result"` receive `task` verbatim. For `deliverable == "pr"` items, using the target repo's skill prefix from `gig who session --json` (under the ladder-picked agent preset): existing change → `<prefix>fab-fff <change>`; raw text in a fab repo → `<prefix>fab-new <text>` (plus `set-base-branch` when non-default base); `plain` / `runner: "plain"` task or repo without `fab/` → task plus "Commit on this branch, push, and open a draft PR against `<pr-base>`."; bare → no prompt token. `respawn` uses the same precedence.
7. attaches directly onto `Attempt` in `state.yaml`: `pane`, `pane_pid`, `session`, `worktree`, `branch`, `base_sha`, and `branch_map[<change-or-id>]` (with `Workspace: ws`), clearing `spawning`. Only a respawn, which runs no `wt create`, reads its branch from git and records no `base_sha`.

**`spawning` marker.** Written to `state.yaml` before launch and cleared by attach. A pass finding `spawning` set with no live pane never relaunches: it escalates `spawn interrupted: <id> — check for an orphaned window before resuming or removing the queue item` once (`Q3`). Failures before window creation clear `spawning`. Failed attach writes escalate naming the pane and leave `spawning` set.

**Respawn.** A spawned attempt whose pane is gone and not done gets one existing-branch respawn (`respawned: true` and `spawning` written first, using `WorktreeNameFor(attempt)`). Afterwards (`Q5`) the item is marked `skipped` before escalating.

### Requirement: Merge mode

A queue's merge mode shapes spawn defaults and gives the operator run its merge rules (`auto_merge: true` authorizes merging green PRs without asking; `cherry-pick-ladder`, `stacked-prs`, or `auto_merge: false` requires a `by: user`/`by: chat` note). See [Configuration](/hexokit/configuration.md) for `operator.merge_mode`.

### Requirement: Status

`status` is read-only — no pass lock, no escalations, no writes, live gh probes. With `-L <ws>`, `autopilot.Status` runs observe and derive for `env.Server`'s attempts in `state.yaml`. When `-L` is omitted, `autopilot.StatusHost` discovers every non-empty `Attempt.Workspace` present in `state.yaml` sorted alphabetically, runs `Status` per workspace, merges `Items` (`workspace` field populated) and `SummaryItems`, deduplicates `MergeOrder`, and sets `Complete` when all workspaces are complete (human output prefixes `[<workspace>] ` onto each line). It shows the derived status (`done`, `paused`, `skipped`, `pending`, `spawn-unknown`, `spawned`, `dead`) with mode, repo and branch; `--json` adds `workspace`, `task`, `change`, `stop_stage`, `plain`, `runner`, `deliverable`, `needs_code_from`, `stack_strategy`, `auto_merge`, `base`, `group`, `upstream_results`, and `pr` (`*operator.AttemptPR`). The human table appends ` · plain`, ` · base <b>`, and ` · group <name>` when set. A failed pane snapshot reads recorded panes as alive instead of failing. When every attempt in scope is done it adds the Queue Completion Summary.

### Requirement: Out of scope

- The operator run handles readying, arming, merging, restacking and rebasing PRs, as well as red checks and conflict recovery. The engine reads PR and repository state through `gh pr view`, `gh pr checks` and `gh repo view`.
- Daemon-driven passes and MCP tools for the verbs do not exist; the pass runs in the run wrapper and in CLI verbs.
- Hardening against hand edits of `state.yaml` is out of scope: `operator.Mutate` serializes all writes under `state.yaml.lock`.
- No code in the engine claims, leases or compare-and-sets work: the per-workspace pass lock and `spawning` marker are the whole concurrency model.

## Design Decisions

### PR work returned to the operator
**Decision**: The engine handles readiness, wt-pinned spawn, one respawn, completion and read-only PR tracking. Readying, arming, merging, restacking, CI fixes and conflict recovery belong to the operator run.
**Why**: The PR rows never armed a PR on gh 2.103 (`autoMergeAllowed` is not a field there), and their escalations became model runs that could only re-explain them. The PR half has the widest outcome space (conflicts, red CI, retargets), which is where judgment pays; the queue half has one right answer, and keeping it in Go is what makes "item done → next starts" free.
**Rejected**: Keeping PR-mutation executors in fixed rows.
*Introduced by*: 261120-7uqm-engine-rescope-pr-work-to-operator

### Inline PR tracking covers every merge mode
**Decision**: Q1 records inline `Attempt.PR` directly on finished attempts in every merge mode; `trackPR` verifies `headRefName` matches `itemBranch` and gates `Attempt.PR.Then` by `a.EffectiveAutoMerge()`, while merge authority derives from `a.AutoMerge`.
**Why**: Conflicts and red checks need attention in all three modes, and checking `headRefName` avoids `gh pr view` numeric-branch misresolution while keeping PR state and attempt ownership together on one record.
**Rejected**: Projecting separate `github-pr` watch items linked by `pr_tracked` and `scope.item`.
*Introduced by*: 261202-dt2l-operator-conflict-sweep; 261202-4lv2-conflict-sweep-review-followups; 261226-ki7c-unified-host-operator-state

### Single-writer per-workspace pass lock instead of claims
**Decision**: Serialize writing autopilot verbs per workspace with a non-blocking `flock` on `pass-<ws>.lock` beside `state.yaml`; a second caller for the same workspace returns `busy` and exits 0 (`queue` exits 1), while distinct workspaces proceed concurrently. Crash safety rests on the `spawning` intent marker, which never auto-relaunches.
**Why**: Eliminates overlapping-pass races on a workspace while avoiding cross-workspace serialization and keeping `state.yaml.lock` free of slow subprocesses; `flock` is released by the OS on process death (Constitution II).
**Rejected**: One global pass lock across all workspaces; holding `state.yaml.lock` across `git`/`gh`/`wt` subprocesses; durable leases with CAS snapshots.
*Introduced by*: 261114-8w1x-operator-autopilot-go; 261226-ki7c-unified-host-operator-state

### Direct `Attempt` persistence in host `state.yaml`
**Decision**: Store execution attempts (`Attempt`, inline `Attempt.PR`) directly in host `state.yaml` and drop `<slug>.autopilot.yaml`, projection sync (`projected`, `X0`/`X1`, `engineView`), and the `pr_tracked` split.
**Why**: One record owns the attempt's full lifecycle (spawn, pane diff, completion, inline PR probing, merge authority) with zero cross-file or projection drift.
**Rejected**: Maintaining dual per-workspace files with projection synchronization.
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Escalations are notes plus notify
**Decision**: An escalation appends a `by: run` `escalated: …` note directly onto `attempt.Notes` plus `Env.Notify`, once per dedupe key kept in `attempt.Escalated`.
**Why**: The note is what the brief, drawer, and judgment set read directly from `Attempt` in `state.yaml`.
**Rejected**: Returning escalations for callers to notify without durable recording.
*Introduced by*: 261116-rxic-autopilot-own-state-mechanical-runs; 261226-ki7c-unified-host-operator-state

### One pure `decide` over the Q1–Q5 rule table
**Decision**: Row selection is a pure function over the five-row `Q1`–`Q5` table plus `waitTable`; executors never decide, and a table test enumerates every reachable `QueueStatus`.
**Why**: Table tests need no git or `gh` fakes, and removing projection sync leaves a compact, verifiable state table.
**Rejected**: Imperative per-phase loops or keeping projection-sync rows `X0`/`X1`.
*Introduced by*: 261116-qtgq-autopilot-status-rule-table; 261226-ki7c-unified-host-operator-state

### Executors re-read and guard their writes
**Decision**: Each executor re-reads its `Attempt` from `state.yaml` and skips it (`changed externally; skipped`) when it vanished or its decision fingerprint changed since observe.
**Why**: A user can pause, remove, or edit an attempt via `xk operator track` or `GCWorkspace` between observe and execute.
**Rejected**: Trusting the observe snapshot across subprocesses.
*Introduced by*: 261116-qtgq-autopilot-status-rule-table; 261226-ki7c-unified-host-operator-state

### `rm` drops only unspawned attempts
**Decision**: `rm` removes an unspawned `Attempt` (`Pane == ""`) from `state.yaml` without a dependents check, refusing spawned attempts or non-attempt watches.
**Why**: Removing a spawned attempt would orphan a live agent, while Linear Plan Machine owns all multi-step DAG dependencies (decision D2).
**Rejected**: Removing spawned attempts or tracking `depends_on` edges inside `autopilot`.
*Introduced by*: 261116-rxic-autopilot-own-state-mechanical-runs; 261226-ki7c-unified-host-operator-state

### The receipt is the spawn's record
**Decision**: A spawn passes wt `--base origin/<base> --fetch` (the item's `base`, else the default branch; `origin/<dep-branch>` for `stacked-prs` with `needs_code_from`) and records the `branch` and `base_sha` of wt's `--json` receipt on the `Attempt`. A failed fetch (wt exit 3) stops the spawn with the item `pending`. The engine runs no `git fetch` and no `git rev-parse` of the base when `needs_code_from` is empty.
**Why**: wt owns worktree creation (Constitution III), and its receipt states the commit the branch was actually cut from.
**Rejected**: Keeping a redundant pre-fetch plus SHA `--base` when `needs_code_from` is empty.
*Introduced by*: 261124-ulm8-adopt-wt-receipt-riff-engine

### Spawned branches have no upstream
**Decision**: The engine runs `wt create` with `branch.autoSetupMerge=false` (`GIT_CONFIG_*` in the child environment, riff's `WorktreeNoUpstream`), so a branch cut from `origin/<base>` records no `branch.<b>.remote`/`merge`; hand `xk riff` keeps wt's default.
**Why**: Prevents bare `git push` from targeting the base branch instead of pushing with `-u`.
**Rejected**: Unsetting the upstream in the prepare hook or accepting upstream tracking.
*Introduced by*: 261124-ulm8-adopt-wt-receipt-riff-engine

### Merge mode resolves once at queue time
**Decision**: `operator.merge_mode` lives in rk settings and is read only by `queue`, then stamped on each `Attempt`.
**Why**: Later passes must not change an attempt's mode when a setting flips; fab's `autopilot.merge_mode` is never read.
**Rejected**: Reading the mode on every pass; falling back to fab's key.
*Introduced by*: 261114-8w1x-operator-autopilot-go

### Branch names prefer `branch_map[<change>]` over spawn-time branch
**Decision**: `itemBranch` resolves `st.BranchMap[a.Change].Branch` when non-empty, else `a.Branch`.
**Why**: `/fab-new` can rename a spawn-time branch to the change name, which `operator.Check` records in `branch_map`; reading `branch_map` keeps PR lookups and cherry-picks pointing at the real branch without rewriting `Attempt.Branch` on every pass.
**Rejected**: Duplicating `branch_map` writes inside every `Check` pass.
*Introduced by*: PR #1147 (direct change, no fab intake); 261226-ki7c-unified-host-operator-state

### A plan's user gate is a paused attempt entry
**Decision**: A queue entry may start `"paused": true`, and `xk operator autopilot pause <id>` holds any unspawned attempt later; `resume` releases either.
**Why**: A paused entry derives `paused` and suppresses spawn until explicitly released.
**Rejected**: Introducing a separate `gate` status beside `paused`.
*Introduced by*: PR #1150 (direct change, no fab intake)

### Plain and base fields select workflow and start point per entry
**Decision**: `plain: true` / `runner: "plain"` selects the plain-agent prompt even in a fab repo, and `base` picks the start point and PR base explicitly.
**Why**: Allows plain agents and non-default integration branches without repo-global settings.
**Rejected**: Inferring "plain" from task wording or using a repo-level setting.
*Introduced by*: 261123-ostd-plain-spawn-base-field

### A plan is a group
**Decision**: `xk operator autopilot queue --group <name>` stamps a tmux session name on every item of the call; spawn and respawn open the item's window in that session, creating it on demand (placeholder window removed) and joining it when it exists.
**Why**: Keeps parallel plans' tabs grouped cleanly in tmux without coupling the engine to plan documents.
**Rejected**: Parsing plan files inside the engine.
*Introduced by*: 261124-latu-queue-group-per-plan

### Separate RemoveRetryable from RemoveDead for finished attempts
**Decision**: Keep `autopilot.CheckDead` and `RemoveDead` refusing `done_at != nil` and provide `CheckRetryable` and `RemoveRetryable` for dead finished attempts (`done_at != nil` with a dead pane), returning an empty `Leftover`.
**Why**: Preserves `RemoveDead`'s unfinished-item contract while supporting retries of closed-PR and `In Review`-drift attempts; starting finished-attempt retries in a fresh worktree avoids colliding with a closed-PR branch.
**Rejected**: Relaxing `RemoveDead` to accept `done_at != nil` (breaks the existing finished-item refusal contract and risks reusing a closed-PR branch).
*Introduced by*: 261226-boq6-plan-guardrails-drift-retry-policy

### Support `integration-branch` directly in `operator.MergeModes`
**Decision**: Include `MergeModeIntegrationBranch = "integration-branch"` in `operator.MergeModes` and `settings.OperatorMergeModes` (mapping to `StackStrategyNone` and default `auto_merge: false`, overridden by explicit `Entry.AutoMerge`).
**Why**: Preserves faithful `Attempt.MergeMode` in `state.yaml`, `autopilot status`, and operator briefs, and lets Plan Machine and standalone `xk operator autopilot queue --mode integration-branch --base <branch>` enqueue cleanly without rewriting the mode.
**Rejected**: Rewriting `integration-branch` to `merge-auto` inside `planmachine.Tick` (loses mode fidelity and leaves CLI `--mode integration-branch` rejected).
*Introduced by*: 261229-ylhc-linear-rationing-oauth

### Orthogonal execution contract with `auto_merge *bool`
**Decision**: Model agent workflow (`RunnerKind`), output (`DeliverableKind`), code inheritance (`StackStrategy` + `NeedsCodeFrom`), and unattended PR merge authority (`AutoMerge *bool`) as orthogonal fields on `autopilot.Entry` and `operator.Attempt`, resolving nil `AutoMerge` and unset `StackStrategy` from `--mode` (`merge-auto` → `auto_merge: true`, others → `false`) while preserving legacy `plain` mapping.
**Why**: Decouples `research`/`prototype` tasks (`deliverable: "result"`) from PR prompt suffixes and `gh pr view` tracking, enables Plan Machine to pass unmerged predecessor branches via `needs_code_from`, and prevents unauthorized auto-merges under Plan Machine `authority: build` when `merge_mode: merge-auto`.
**Rejected**: Inferring result deliverables or merge authority globally from `plain` or `merge_mode` (breaks standalone `--mode merge-auto` users or forces non-PR tasks through PR checks), or using a non-pointer `bool` for `auto_merge` (cannot distinguish omitted vs. explicit `false` during `--mode merge-auto` resolution).
*Introduced by*: 261226-vw1l-plan-autopilot-contract-reject-explainability
