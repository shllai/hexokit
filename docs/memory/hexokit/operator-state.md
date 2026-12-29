---
type: memory
description: "The host-level operator state ledger (`state.yaml`, `version: 2`) and `internal/operator` engine. Covers unified `attempts` and `watches` schemas, notes, atomic writes, `xk operator track`, read-only adopt, one-time legacy migration, workspace GC, two-phase `Check`/`CheckHost`, probe deltas and mergeability retention, idle-floor rechecks, reminder conditions, and the single `operator/host.wake` door."
---
# Operator State

**Domain**: run-kit

## Overview

The operator's durable ledger is a single host-level YAML file at `<apphome.StateDir()>/operator/state.yaml` (`$XDG_STATE_HOME/hexokit/operator/state.yaml`, `version: 2`). `internal/operator` (`app/backend/internal/operator`) is the shared engine behind it — unified `attempts` + `watches` schema, host store, track verbs, legacy migration, workspace GC, two-phase check, brief renderer, host wake marker, and importer — and `xk operator track …` / `xk operator adopt` / `xk operator check` / `xk operator wake` (`cmd/xk/operator_track.go`, `operator_adopt.go`, `operator_check.go`, `operator_wake.go`) are its CLI doors. `xk operator brief` is a read-only consumer: it loads `state.yaml` and renders the run brief ([operator-brief](/hexokit/operator-brief.md)). `internal/autopilot` ([operator-autopilot](/hexokit/operator-autopilot.md)) reads and writes `Attempt` records directly inside `state.yaml` with no separate engine file and no projection sync. `operator.CheckHost` / `operator.Check` is the deterministic gate of the operator loop — clock → check (Go, no model) → nothing changed → stop; changed → a model run — called by `operatorloop.HostLoop` ([operator-loop](/hexokit/operator-loop.md)) and `xk operator check` from the CLI. There is no HTTP route for `Check`. The file is also the display source: the sessions payload (the watchlist join, the staleness facts, `operatorTracked`) and `GET /api/operator/notes` read `state.yaml` read-only through the tolerant cron reader filtered by workspace whenever it exists, with fab's per-server file read only while `state.yaml` does not exist ([cron](/hexokit/cron.md) § External Contracts); nothing on the read path creates, converts, or writes it, and nothing adopts on read. `state.yaml` is a plain-file durable source under Constitution II — a fresh daemon rebuilds from it with no cache.

## Requirements

### Requirement: Schema

Top-level `state.yaml` (`version: 2`) carries typed owned sections plus any unknown top-level keys preserved verbatim:
- `version` (`2`), `migrated_legacy` (`bool`, omitempty)
- `attempts` (`[]Attempt`) — execution attempts managed by `internal/autopilot` and observed by `operator.Check`
- `watches` (`[]Watch`) — ad-hoc single-item watches (`pane`, `github-pr`, `shell`, `note`)
- `branch_map` (`{<change-id>: {branch, repo, workspace?, pr_url?}}`)
- `last_check_at` (RFC3339 UTC of the last successful host or workspace check; omitted until first check)
- `workspace_last_check_at` (`{<workspace>: <RFC3339 UTC>}`, omitempty)
- `workspace_missing_since` (`{<workspace>: <RFC3339 UTC>}`, omitempty — background stale-workspace GC tracking)
- `plan_done` (`{<workspace>:<group>: <RFC3339 UTC>}`, omitempty)

IDs are unique across `attempts` and `watches` combined (`State.HasID`); neither carries `depends_on` (Linear Plan Machine owns multi-step DAGs per decision D2). Unknown top-level keys survive every `Mutate`, while owned sections marshal from typed structs. There is no `text` field and no `clock_override`.

- **`Attempt` schema**:
  - Identity: `id`, `workspace`, `issue_key`, `group`, `queue`. Plan Machine attempts use canonical keys `plan:<ws>:<KEY>` via `AttemptID(workspace, issueKey)` (parsed by `ParseAttemptID`). `WorktreeNameFor(attempt)` derives git-safe worktree and branch names (`plan-<lower(KEY)>` for `plan:<ws>:<KEY>`, or `:` → `-` for non-plan IDs) so `:` never enters git refs or macOS paths.
  - Orthogonal execution contract: `repo`, `change`, `task`, `plain`, `bare`, `runner` (`RunnerKind`: `fab` | `plain`, via `ParseRunnerKind`), `deliverable` (`DeliverableKind`: `pr` | `result`, via `ParseDeliverableKind`), `needs_code_from`, `stack_strategy` (`StackStrategy`: `none` | `stacked` | `cherry-pick`, via `ParseStackStrategy`), `auto_merge` (`*bool`), `merge_mode`, `base`, `stop_stage`, `spawned_by`.
  - Crash/retry guards & runtime bindings: `spawning`, `respawned`, `skipped`, `failed_worktree`, `reuse_worktree`, `reuse_branch`, `worktree`, `branch`, `base_sha`, `pane`, `pane_pid`, `session`, `stage`, `agent`, `done_at`, `paused`, `escalated`, `upstream_results` (`map[string]UpstreamResultSnapshot` `{hash, summary}`).
  - Inline PR observation (`pr: *AttemptPR`, omitempty): `number`, `repo_nwo`, `terminal` (`""` | `"merged"` | `"closed"`), `check_every`, `done_when`, `then`, `last`, `checked_at`, `unchanged`, `failures`.
  - Triage & observation state: `reported`, `quiet`, `answered_note_at`, `notes`, `checked_at`, `unchanged`, `failures`, `added_at`, `updated_at`.
- **`Watch` schema**: `id, workspace (omitempty), kind, probe{mode, argv, fields}, check_every, done_when, then, scope, last, seen (omitempty), notes (omitempty), reported (omitempty), answered_note_at (omitempty), quiet (omitempty), checked_at, unchanged, failures, paused, done_at, added_at, updated_at`.
  - **Closed `WatchKind` set**: `pane`, `github-pr`, `shell`, `note` via `ParseWatchKind`. Retired kinds (`linear`, `slack`, `task`) and unknown strings return `*InvalidError`. Each kind allows exactly its default probe mode — `pane`→`pane`, `github-pr`/`shell`→`shell`, `note`→`none` — and a non-default `--probe` is rejected. `pane` watches require a non-empty `workspace`; `github-pr`, `shell`, and `note` watches accept an optional `workspace` (`""` = host-wide). `github-pr` defaults `done_when` to `state == "MERGED"` and probe fields to `state,mergedAt,mergeable`; `shell` requires `--argv`, `--fields`, and `--done-when`.
- **Shared triage fields (`reported`, `answered_note_at`, `quiet`)**: `reported` holds the condition keys the last check surfaced (`Check` writes it; `adopt` never sets it). `answered_note_at` and `quiet` are written only by `RecordRunEnd` after a clean run ([operator-loop](/hexokit/operator-loop.md) § Run-end update) and preserved by all other writers across both `Attempt` and `Watch`.
  - `answered_note_at` is the `at` of the newest instruction note a clean run has answered; the run's judgment set stops treating an instruction at or before it as a reason to run, while `PendingInstruction` keeps its drawer/check meaning.
  - `quiet` is `{kinds: {<reason kind>: <consecutive quiet runs>}, keys: [<reported keys at the last quiet run>], at: <last quiet run's started_at>}`.
- **Constants**: probe subprocess timeout 10s, failure-pause cap 3 (the third consecutive failure sets `paused`), `seen` cap 200 (oldest pruned), `check_every` floor 1m and default `5m` (shell watches; forced `null` for pane/none), `DefaultStaleWorkspaceGrace` 30m.
- **Pane scope** on `WatchKindPane` seeds ten pinned keys as `null`: `pane, pane_pid, change, repo, session, branch, stage, agent, stop_stage, spawned_by`.
- **Completion**: `done_at` is set once and never cleared; any writer may set it.
- **`done_when` grammar** (`predicate.go`, `Parse` / `Predicate.Eval`): one or more `<path> <op> <literal>` clauses joined by ` and `; `<op>` is `==` or `!=`; the literal is a JSON scalar; the path is a field name or dotted path, and a path absent from the evaluated object compares as null. `or`, comparison operators, regex, and functions are parse errors. A watch is *done* when its persisted `done_at` is set or its `done_when` holds against `last`.
- **Errors** split into `InvalidError` (a caller mistake — bad flag value, schema violation, invalid `WatchKind`, colliding ID, non-empty `depends_on`) and everything else (IO, lock, missing item); the CLI maps the first to exit 2 and the rest to exit 1.

### Requirement: Notes

Every `Attempt` and `Watch` carries `notes: [{at, by, text}]`, an append-only memory list. `at` is RFC3339 UTC set by the library; `by` is `user | run | chat` — `user` notes come from `xk operator track note`, from the daemon on the user's behalf (`POST /api/operator/notes` appends one through `operator.AddNote` to host `state.yaml` only, never fab's; [api-and-sockets](/hexokit/api-and-sockets.md)), and from the importer; `text` is trimmed, non-empty, and at most 1000 runes — over-length is an error, never truncated. At most 50 notes are kept per item: the 51st append drops the oldest. Appending touches `updated_at`. There is no per-note delete: a note leaves only by cap pruning or with its item (`track rm` for watches, `autopilot rm` or GC for attempts). A `kind: note` watch is a watch whose content is its notes list, created with its first note.

`PendingInstruction(notes)` is the one owner of the unanswered-instruction rule: it returns the `at` of the newest `by: user` or `by: chat` note when that note is strictly newer than the newest `by: run` note (or no run note exists). Notes whose `at` does not parse are ignored, and so are run failure notes — a `by: run` note whose text starts with `FailureNotePrefix` (`run failed: `), which the loop writes when a launch or run fails — so a failure never answers an instruction and it stays pending for the next run that actually starts. Both the check's `note` condition and the run's judgment set read it.

`PendingFailure(notes)` is the one owner of the unanswered-failure rule: it returns the `at` of the item's newest `by: run` note when that note's text starts with `FailureNotePrefix`, and reports nothing when no run note exists or the newest run note is anything else. Only `by: run` notes with a parseable `at` count; `by: user` and `by: chat` notes neither set nor clear it. Among run notes with the same `at` the one appended last counts as newest (RFC3339 has one-second resolution and notes are append-only), so a success written in the same second as a failure clears it. Any later non-failure run note clears it — a run's own note and an `escalated:` note alike. The check's `failed` condition reads it.

### Requirement: Store — path, tolerant read, locked atomic write

- **Path**: `HostStatePath()` joins `<apphome.StateDir()>`, `operator/`, and `state.yaml` (`$XDG_STATE_HOME/hexokit/operator/state.yaml`). All library operations accept an explicit `path string` so tests stay hermetic under `t.TempDir()`. `ServerLabel(server)` maps `""` → `"default"`. `ServerSocketPath` and `cron.FabOperatorSlug` remain for `xk operator adopt` and display-fallback resolution. The directory is mode `0700`, and `state.yaml` and `state.yaml.lock` are mode `0600` (notes can carry agent output).
- **Display read**: the daemon's read is not `Load` but the tolerant `cron.ReadOperatorStateForWorkspace` over `state.yaml` selected by existence (`sessions.resolveOperatorStatePath`): `state.yaml` existing on disk — even empty or corrupt — makes it the authoritative source and never falls back to fab's per-server file. A note's `at` is read tolerantly to unix seconds, and the newest note and the note count ride the sessions payload while the full list is served on demand ([api-and-sockets](/hexokit/api-and-sockets.md) § `/api/operator/notes`).
- **Read** (`Load`): lock-free. A missing file returns an empty `version: 2` `*State` without creating any file or directory; an unparsable file is a hard error naming the path. `fsatomic` writes guarantee a reader sees the old or the complete new file.
- **Typed write**: `state.yaml` is decoded into typed `attempts`, `watches`, `branch_map`, `last_check_at`, `workspace_last_check_at`, `workspace_missing_since`, `plan_done`, `migrated_legacy`, and `version` fields plus unknown top-level keys (`extra`). Mutations re-marshal owned sections from the typed fields and write unknown top-level keys back verbatim.
- **Mutate**: `Mutate(path, fn)` creates the directory (`0700`), takes an exclusive `flock` on the sidecar `state.yaml.lock`, re-reads `state.yaml` inside the lock (external writes win), invokes the one-time legacy migration hook when targeting `state.yaml` with `!st.MigratedLegacy` and legacy files present, applies `fn` to the typed state, writes with `fsatomic.WriteFile` (`0600`), and releases the lock on every return path. A failing `fn` writes nothing; an `fn` returning `errNoWrite` writes nothing and succeeds. Success is returned only after the atomic rename — no cache, no write-behind. The lock is polled non-blocking every 25ms for at most 5s, then fails with `ErrBusy` ("operator state file busy"). Subprocesses (`git`, `gh`, `wt`, `tmux`) never run while holding `state.yaml.lock`.
- **Per-workspace pass lock**: `internal/autopilot` serializes per-workspace execution passes (`Step`, `Enqueue`, `Stop`, `Remove`, `Resume`, `Pause`) using non-blocking `flock` on `<dir>/pass-<ws>.lock` (`0600`) beside `state.yaml` ([operator-autopilot](/hexokit/operator-autopilot.md) § Single-writer pass lock). Distinct workspaces run passes concurrently without blocking each other, while `state.yaml.lock` is taken only for brief atomic `Mutate` calls.
- **Timestamps** (`added_at`, `updated_at`, `checked_at`, note `at`, `workspace_missing_since`) come from one injectable `clock`, formatted `time.RFC3339` in UTC; no verb accepts a timestamp.

### Requirement: Workspace GC and legacy migration

- **`GCWorkspace(path, workspace)`**: atomically removes all `Attempts` and `Watches` with `Workspace == workspace`, `WorkspaceLastCheckAt[workspace]`, `WorkspaceMissingSince[workspace]`, `<workspace>:` keys in `PlanDone`, and `BranchMap` entries with `Workspace == workspace`. Host-wide watches (`workspace: ""`) and all other workspaces remain untouched. Returns `errNoWrite` when nothing matched; returns immediately without creating `state.yaml` if absent. Wired into `POST /api/servers/kill` after `KillServer` succeeds ([api-and-sockets](/hexokit/api-and-sockets.md)).
- **`GCStaleWorkspaces(path, liveWorkspaces, grace)` / `GCStaleWorkspacesWithOptions(path, liveWorkspaces, opts)`**: clears `WorkspaceMissingSince[ws]` for every workspace present in `liveWorkspaces`, preserves any absent workspace for which `opts.PreserveWorkspace(ws)` returns `true` (evaluated lock-free before acquiring `state.yaml.lock`; wired by `operatorloop.HostLoop` to `snapshot.Store.HasRestorableSnapshot` so post-reboot pending-restore workspaces are never pruned) or which still holds an open non-terminal PR (`Attempt.PR != nil && Attempt.PR.Terminal == ""` or unfinished `WatchKindGitHubPR`), clearing their `WorkspaceMissingSince` stamps so grace starts fresh only after restorability/PRs clear; stamps `now` on first miss for remaining absent non-empty workspaces; defers purges when `opts.DeferPurge` is `true` (used by `HostLoop` during `DefaultStartupGCGrace = 5m` after startup, started after `snapStore.ReconcileOnStartup` and `startAutorestoreOnBoot`); and purges remaining absent workspaces once missing for `>= grace` (`DefaultStaleWorkspaceGrace = 30m`, or immediately when `grace <= 0 && !DeferPurge`). Never runs when server discovery fails; never removes host-wide watches (`workspace: ""`). Invoked by `operatorloop.HostLoop` right after `ListServers` succeeds ([operator-loop](/hexokit/operator-loop.md)).
- **`MigrateLegacy(statePath)`**: performs a crash-safe, idempotent, one-time migration of legacy `<slug>.yaml` and `<slug>.autopilot.yaml` files in `filepath.Dir(statePath)` into `state.yaml`, guarded by `migrated_legacy: true` under `state.yaml.lock`. When `state.yaml` is absent and no legacy files exist, returns early without creating the `operator/` directory, `state.yaml.lock`, or `state.yaml` (preserving fab fallback until HexoKit state exists). `WorkspaceFromSlug(slug)` bijectively inverts `cron.FabOperatorSlug`. For each discovered `<slug>` in sorted order:
  - Merges `<slug>.autopilot.yaml` `queue:` items with their matching `<slug>.yaml` projection (`notes`, `reported`, `quiet`, `answered_note_at`, `stage`, `agent`, `pane_pid`, `change`, `branch`, `paused`, `done_at`, `checked_at`, `unchanged`, `failures`) into `Attempt` records with `Workspace: ws`; normalizes `plan-<key>` IDs to `plan:<ws>:<KEY>` with `IssueKey: <KEY>`; folds `pr_tracked` ledger `pr-<n>` items into inline `Attempt.PR` (or `"merged"`/`"closed"` into `Attempt.PR.Terminal`); drops `projected` and `depends_on`.
  - Migrates supported remaining ledger items (`pane`, `github-pr`, `shell`, `note`) into `Watches` with `Workspace: ws` (dropping `depends_on`; disambiguating cross-workspace ID collisions as `<ws>:<id>`). Skips retired kinds (`linear`, `slack`, `task`) and corrupt legacy files with warnings without aborting other workspaces.
  - Merges `branch_map` (with `Workspace: ws`), `workspace_last_check_at[ws]` (advancing `last_check_at`), and `plan_done` (`<ws>:<group>`), never clobbering IDs already present in `state.yaml`.
  - Atomically writes `state.yaml` with `migrated_legacy: true` first, then renames migrated files to `*.migrated` and removes legacy `*.lock` files best-effort. Invoked at daemon startup (`cmd/xk/serve.go`) and lazily inside `Mutate`.

### Requirement: `xk operator track`

`track` is a child of `operatorCmd` with `-L/--server` as a persistent flag (`operatorOptionalWorkspace` validates explicit `-L` values via `validate.ValidateServerName`, usage error on failure; `operatorWorkspaceOrCaller` resolves explicit non-daemon `-L` or the caller's workspace when inside a non-`rk-daemon` tmux pane and exits 2 otherwise). Verbs, each a thin flag-to-library layer against `HostStatePath()`:

| Verb | Behavior |
|---|---|
| `add <id> --kind <k>` | Flags `--probe --argv (repeatable) --fields --check-every --done-when --then --scope (JSON object)`, the pane flags `--pane --repo --session --branch --stage --agent --stop-stage --spawned-by --change`, and `--text`/`--by` (kind `note` only; `--by` defaults to `user`). Validation: `ParseWatchKind` (`pane`, `github-pr`, `shell`, `note`), kind-allowed probe, shell argv/fields/done-when, parseable `done_when`, unique id across `attempts` and `watches`, normalized `check_every`. `github-pr` builds `gh pr view <n> [--repo <nwo>] --json state,mergedAt,mergeable` from `scope.pr`; `--repo` resolves via `gh repo view --json nameWithOwner` in `scope.repo` (argv-only `exec.CommandContext` under 10s timeout, seam `ghNameWithOwnerFn`) and failure is an add-time error. A `pane` watch resolves its workspace via `operatorWorkspaceOrCaller` (requiring a non-`rk-daemon` workspace via `-L` or caller pane, exiting 2 inside `rk-daemon` or outside tmux without `-L`, and refusing `-L rk-daemon`), records `scope.pane_pid` via `tmux.PanePIDCtx` (seam `panePIDFn`, 5s bound; failure stores `null`), and with both `branch` and `repo` writes `branch_map` (carrying `workspace`) keyed by `scope.change`, else the watch id. Non-pane kinds (`github-pr`, `shell`, `note`) default to host-wide (`workspace: ""`) when `-L` is omitted and scope to `<ws>` when `-L <ws>` is passed. Pane flags on a non-pane kind, `--depends-on`, `--mode`, and `--force` are usage errors. External lookups run before `state.yaml.lock` is acquired. |
| `update <id>` | `--check-every --done-when --then --scope`; only flags given change; empty `--done-when`/`--then` clears to null; `--scope` merges per key (`scope.memo` merges per member). A `scope.pane` change pre-resolves `pane_pid` before acquiring `state.yaml.lock` (using `-L` when supplied, else falling back to the watch's stored `Workspace`) so no tmux subprocess runs under the lock. Refuses `Attempt` IDs with `*InvalidError`. |
| `observe <id>` | Exactly one of `--json <object>` (observed fields, not an output switch) or `--error <msg>`; `--seen <id>` repeatable. Operates directly on host `state.yaml` by ID (optional `-L` validated): stores `last` per `probe.fields` (dotted paths, absent ⇒ null), applying `retainUnknownMergeability`; increments `unchanged` when `last` is unchanged else resets it, zeroes `failures`, appends unseen `seen` ids and prunes to 200. Failure counts toward the pause cap. |
| `rm <id>` | Operates directly on host `state.yaml` by ID: removes a watch and its notes (`branch_map` untouched). Refuses `Attempt` IDs with `*InvalidError` pointing to `xk operator autopilot rm`. |
| `show <id>` | Pure read across both `Attempts` and `Watches` by ID (no `-L` required) — no lock, no write, no state directory created. Plain output renders the item's `list` line followed by one blank line and the detail block with every note (`operator.ItemBlock` / `AttemptBlock`). `--json` emits the `outputSink` envelope around the full item. Missing item or absent state file exits 1 (`no tracked item <id>`). |
| `list [--kind k]` | Pure read — when `-L` is omitted, lists all `Attempts` across every workspace and all `Watches` (workspace-scoped and host-wide), appending ` · [<workspace>]` on workspace-scoped lines in human output; when `-L <ws>` is passed, filters attempts to `Workspace == ws` and watches to `Workspace == ws || Workspace == ""` (plus `--kind` when set). Human output lists attempts and watches (`id · kind · state · checked-age · next`; states `done, paused, pending, live, watching` — no `held` state); `--json` emits the filtered `watches` array. |
| `note <id> <text> [--by user\|run\|chat]` | Operates directly on host `state.yaml` by ID: appends a note to either an `Attempt` or a `Watch`; `<text>` of `-` reads stdin (capped at 64 KiB). |
| `pause <id>` / `resume <id>` | Operates directly on host `state.yaml` by ID: uniformly sets or clears `paused` (and zeroes `failures` / `pr.failures` on resume) on either an `Attempt` or a `Watch`. |

Mutating verbs print one `<action> <id>` line or, with `--json`, the shared `outputSink` envelope around `{id, action}`. Exit codes: 0 ok, 1 operational (duplicate id, no such item, state file busy or unreadable), 2 usage.

### Requirement: Scope memo on watches

`track add --scope` and `track update --scope` merge any key per key on `Watch` records: the watch scope has no allow-list, no key owner and no identity immutability. `scope.memo` is a free-form map owned by AI and people (`--scope '{"memo":{"why":"…"}}'`), merged per member on update (a null member deletes it, null clears the map) and required to be a JSON object. No code path reads it for a decision; the run brief renders it on its own `memo:` line ([operator-brief](/hexokit/operator-brief.md)). Execution attempts live directly in `Attempts` as typed fields in `state.yaml` with no ledger projection items. Notes are append-only and **code never decides anything from note text**.

#### Scenario: Any scope key merges
- **GIVEN** a watch `x`
- **WHEN** `xk operator track update x --scope '{"foo":1,"memo":{"why":"test"}}'` runs
- **THEN** it exits 0 and both keys are set on the watch

#### Scenario: Colliding ID across attempts and watches is rejected
- **GIVEN** an attempt `plan:ws:SHL-22` in `state.yaml`
- **WHEN** `xk operator track add plan:ws:SHL-22 --kind pane` runs
- **THEN** it exits 2 and nothing is written

#### Scenario: `--force` and `--depends-on` do not exist
- **GIVEN** any `xk operator track` verb
- **WHEN** `--force` or `--depends-on` is passed
- **THEN** cobra reports an unknown flag (exit 2)

### Requirement: Read-only consumers

`xk operator brief` reads `state.yaml` through `operator.Load` — lock-free, never writing — defaulting to `operator.HostScope` (`"_rk-host"`) when `-L` is omitted or scoped to `-L <ws>` (with optional `--state <path>`). A missing file is an empty ledger; a malformed one is exit 1. Brief rendering renders both `Attempts` (including their execution metadata directly from the attempt struct) and `Watches`. See [operator-brief](/hexokit/operator-brief.md).

### Requirement: `xk operator adopt`

`xk operator adopt [--from <fab-state.yaml>] [-L <server>] [--dry-run] [--json]` is the explicit import of fab's per-server operator state file into host `state.yaml` as `Watches` for the target workspace (`operatorAdoptWorkspace`: explicit `-L` validated and refusing `rk-daemon`, else caller's workspace when inside a non-`rk-daemon` tmux pane, refusing inside `rk-daemon`, and defaulting to `"default"` outside tmux). Nothing else calls `operator.Adopt`.

- **Source**: `--from`, else `cron.FabOperatorStatePath(cron.FabOperatorSlug(socketPath))`. A missing source prints `nothing to adopt (no fab operator state at <path>)` (under `--json`, the envelope with empty lists), exits 0, and creates no host file.
- **Read-only against fab's file**: opened with `os.ReadFile` — never written, locked, renamed, or converted on disk; conversion happens in memory.
- **Conversion & D2 filtering**: legacy shapes (`monitored`, `watches`, `autopilot`, `notes`) convert in memory when `tracked` is absent; retired `fab-change` converts to `WatchKindPane` (`scope.pane_pid: null`). Retired kinds (`linear`, `slack`, `task`) are skipped and reported in `invalid`; `depends_on` edges are dropped. A legacy file whose autopilot `state` is `running` is refused — exit 1, nothing written.
- **Notes seed**: a fab `kind: note` item's `text` becomes its first note `{at: updated_at (fallback added_at), by: user, text}`; `text` is not carried. A note item with no text is invalid.
- **Not carried / carried**: `clock_override` is dropped; `branch_map` is carried with `Workspace: workspace` (added only when absent); unknown top-level keys of fab's file are ignored.
- **Merge, never clobber**: runs through `Mutate`. Items are checked against `State.HasID` across both `Attempts` and `Watches`; existing IDs are skipped untouched, new IDs append to `Watches` in source order. No-op runs write nothing.
- **Validation on the way in**: each converted item passes `validateWatch`; invalid/unreadable items or duplicate source IDs report `{id, reason}` without failing the run. Over-cap legacy note prose trims (1000 runes, newest 50 notes, unknown `by` ⇒ `user`) with stderr warnings.
- **`--dry-run`** loads `state.yaml` (no directory, no lock), computes the merge, and writes nothing.
- **Output**: `adopted <n> item(s), skipped <m> (already present)[, <k> invalid][ [dry run]]` plus per-id skip/invalid lines; `--json` emits `{source, target, adopted, skipped, invalid, dry_run}` through the envelope. Exit codes: 0 ok, 1 operational, 2 usage.

### Requirement: `operator.Check` and `CheckHost` — two-phase gate

`Check(ctx, server, CheckOptions)` / `CheckAt(ctx, path, server, CheckOptions)` probes every due item for `server`, diffs against stored baselines, writes new baselines in one locked write, and returns `CheckResult`. `CheckHost(ctx, path, servers, CheckOptions)` sweeps all supplied live workspace servers plus host-wide watches (`workspace: ""`) in a single two-phase pass returning `HostCheckResult{CheckedAt, Changed, ByServer, HostWide, ServerErrors}`. `CheckOptions` carries `Budget` (zero ⇒ 60s), `IgnoreIdleFloor` (waives the 3m idle floor globally), `IgnoreIdleFloorServers map[string]bool` (waives the idle floor strictly for targeted `manual` wake workspaces during a host sweep), and `SkipHostWide bool` (omits `workspace == ""` watches in `observeHost` and `applyCheckHost` while a `_rk-host` run is pending or active). Test seams are package-level vars (`paneSnapshotFn`, `agentAliveFn`, `probeRunnerFn`, `ghAvailableFn`, `gitBranchFn`) plus `clock`.

- **Phase 1 — observe, lock-free**: `Load` `state.yaml`; for each target server with unfinished `Attempts` carrying `Pane != ""` (excluding attempts that already reached `ship` with an attached inline `Attempt.PR`) or `WatchKindPane` watches with non-null `scope.pane`, take ONE pane snapshot of that server, resolve `agent_exited` (process-tree walk) and git branch lookups (queried per distinct `Cwd` even when `branch_map[change]` already exists), then run due shell probes sequentially (both inline `Attempt.PR` probes on unpaused attempts with `PR.Terminal == ""` — regardless of whether `DoneAt` is set or deferred — and due `WatchKindGitHubPR` / `WatchKindShell` watches). No subprocess or `/proc` walk ever runs under `state.yaml.lock`.
- **Phase 2 — apply, under one `Mutate`**: re-read `state.yaml` (external writes win), apply probe outcomes (matching `Attempt.PR` argv+checked_at or `Watch.Probe.Argv`+checked_at, else discarding stale probe outcomes), apply pane baselines to `Attempts` and `Watches`, derive condition sets and edge verdicts, and write `Reported`, `DoneAt`, `Attempt.PR`, `BranchMap`, `LastCheckAt`, and `WorkspaceLastCheckAt[server]` once. An attempt/watch added or re-pointed (`Pane` / `scope.pane` changed) during phase 1 skips the pane diff that round and preserves stored pane condition keys.
- Empty items for a server still stamp `LastCheckAt` and `WorkspaceLastCheckAt[server]` with `changed: false`.
- A dead tmux server (empty session list failing `ServerAlive`) fails `Check`/`CheckAt` (and records in `ServerErrors` in `CheckHost`), never fabricating `pane_death`.

### Requirement: Pane state comes from rk's own data

The pane snapshot is `tmux.ListSessions` + `ListWindowsStrict` on the server: per pane `PaneID`, its window's `WindowID`, `Cwd, Command, PanePID, AgentPID`, reconciled `AgentState` and `AgentStateEpoch`, plus change / stage / display state from `fabstatus.Memo.Derive(cwd)`. fab's CLI is never invoked. Both unfinished `Attempts` with a non-empty `Pane` and `WatchKindPane` watches with a non-null `scope.pane` evaluate in priority order (first match wins):

- **`pane_death`** — pane id absent from snapshot; baselines untouched.
- **`pane_mismatch`** — recorded non-zero `PanePID` (`scope.pane_pid` on watches) differs from the pane's current `PanePID` (tmux recycled `%N`); `found` is the observed change id or null.
- **`agent_exited`** — foreground `Command` is a shell (`tmux.IsShellCommand`) and no live agent exists in reconciled state or `proctree` walk from `PanePID` (walk errors fail toward alive).
- **Clean join**, in order: (a) *change appear/switch* — non-empty observed change id differing from stored `Change` emits `changed` `fields: {change: {from, to}}` and updates baseline; (b) *`branch_map` & branch refresh* — for every observed change with non-empty `Repo`, updates `branch_map[change]` (`{branch, repo, workspace, pr_url?}`) from `git -C <cwd> branch --show-current` (10s bound) and `fabstatus.State.PRURL` (preserving an existing `pr_url` when `row.PRURL` is empty), and updates `Attempt.Branch` or `Watch.Scope["branch"]` whenever the worktree switches to a different non-empty branch; (c) *built-in completion* — with non-empty `Change` and resolved stage (`stop_stage` null ⇒ `ship` `done`/`skipped`, `stop_stage` set ⇒ past it or at it with `done`/`skipped`, `intake` stop also at `ready`): sets `DoneAt` in the same write except when `Attempt.DeferDoneUntilPRTerminal()` holds (`DeliverablePR` + `EffectiveAutoMerge()` + `StopStage` empty or `"ship"` + `PR == nil || PR.Terminal == ""`), in which case `DoneAt` stays unset until the PR reaches a terminal state (`merged`/`closed`); (d) *`stage_advance` / `review_fail`* — empty `Stage` seeds silently; stage changes emit `pane, from, to` (`review → apply` is `review_fail`); (e) *agent state* — `Agent` ← observed state (`waiting` ⇒ `agent:waiting` immediately; `idle` ⇒ `agent:idle` once held `idleFloor` = 3m and no sibling pane in the same `WindowID` is `active`; `agent:<state>:aged` at 30m).
- A user-paused item still advances baselines and events (so resume does not fire a burst) without yielding pane conditions; an `Attempt` whose agent work is done (`IsDone()`) or that reached `ship` with an attached inline `Attempt.PR` runs no pane diff (inline PR probing owns tracking).

### Requirement: Shell probe runner

- **Due rule**: not paused, not terminal/done, and `checked_at` null/unparsable or `now − checked_at ≥ check_every` (missing/invalid `check_every` ⇒ 5m). Applies identically to inline open `Attempt.PR` (`PR != nil && PR.Terminal == ""`) and `Watch` items with `probe.mode == shell`.
- **Runner**: argv-only `exec.CommandContext` bounded by 10s `probeTimeout`, inherited env, `exec.LookPath(argv[0])` first. Errors compose to one line — `exit <n>: <first stderr line>`, `timeout after 10s`, or lookup error. Probes run sequentially.
- **`Attempt.PR` and `github-pr` watches** first consult `ghprobe.Available`; when gh is missing or logged out the item skips with `checked_at` and `failures` untouched and a `gh_unavailable` notice.
- **Outcome** (`checked_at` ← completion time): failure increments `failures` (setting `paused` at cap 3) and emits a `probe_error` notice; success zeroes `failures`, extracts `probe.fields` (or `AttemptPR` fields `state,mergedAt,mergeable,isDraft,mergeStateStatus`), applies `retainUnknownMergeability`, increments `unchanged` if equal else emits `changed` with per-field `{from, to}` (plus `"first": true` when prior `last` was empty), resets `unchanged`, stores `last`, and sets `updated_at`. On an `Attempt.PR`, `state == "MERGED"` / `"CLOSED"` sets `Attempt.PR.Terminal` (`"merged"`/`"closed"`) and stamps `Attempt.DoneAt` when unset.
- **Budget**: items still due past `CheckOptions.Budget` record a `skipped` notice (`skipped (check budget)`) with `failures` untouched.

#### Mergeability retention

Both `operator.Check` and `operator.Observe` use `retainUnknownMergeability` before comparing fields. An incoming string `UNKNOWN` for top-level `mergeable` or `mergeStateStatus` keeps that field's stored value if it is non-null. A missing or null stored value accepts `UNKNOWN`, including on the first probe, and a later known value is an ordinary field change.

If retention leaves `last` equal, the check increments `unchanged`, updates `checked_at`, resets `failures`, and keeps `updated_at` without emitting a probe delta. A PR moving from `OPEN` to `MERGED` while `mergeStateStatus` reads `UNKNOWN` retains the stored status, emits only `state` in `changed.fields`, and produces the `done` edge (`condPRDone` on attempts, `condDone` on watches).

### Requirement: Conditions and edge-triggered verdicts

Each check derives every item's current condition-key set and compares it with the item's stored `reported`:

| Key | Holds when |
|---|---|
| `done` | `Watch` has `done_at` set or `done_when` holds against `last`; `Attempt` has `IsDone()` with `PR == nil` |
| `pr_done` | `Attempt` has `IsDone()` and inline `PR` with non-empty `Terminal` (distinct from `done` so a prior agent completion does not suppress the later PR-merged `DeltaDone` edge) |
| `pane_death`, `pane_mismatch`, `agent_exited` | the pane cases above |
| `agent:waiting` | clean join with observed state `waiting` (`agent_state` delta) |
| `agent:idle` | clean join with observed state `idle` held ≥ `idleFloor` (3m; no epoch ⇒ held) and no other `active` pane in the same tmux window (`agent_state` delta); `CheckOptions.IgnoreIdleFloor` — set by the loop for a `trigger:manual` fire — waives the floor, never the sibling rule |
| `agent:waiting:aged:<n>`, `agent:idle:aged` | the state held for `agentAgedAfter` (30m) by the pane's agent-state epoch (`agent_aged` delta: `pane`, `to`, `duration`); waiting carries its reminder-ladder index (`waitingLadderIndex`: 0 for [30m, 1h), 1 for [1h, 2h), 2 for [2h, 4h), 3 for [4h, 8h), then one more per 4h); idle fires once per stretch |
| `paused` | `paused` with `failures ≥ 3` (the probe-failure pause) |
| `note@<at>` | `PendingInstruction` holds: newest user or chat note is newer than newest run note; `<at>` is that instruction note's own `at` (`note` delta: `at`) |
| `failed@<at>` | `PendingFailure` holds: newest run note is a failure note; `<at>` is that failure note's own `at` (`failed` delta: `at`) |

A done watch yields only `done`; an attempt with an open inline PR (`IsDone()` and `PR.Terminal == ""`) yields `paused` when at the failure-pause cap and suppresses pane conditions while inline PR probes run; a user-paused item below the failure cap yields no standing pane/done conditions; `note@<at>` and `failed@<at>` derive for every item, done and paused included. A key absent from `reported` is **new** (`changes`); a key already in `reported` is **open** (`open`). After evaluation `reported` is replaced by the current set, sorted (empty ⇒ omitted). **Event deltas** — `changed` probe fields, change appear/switch, `stage_advance`, `review_fail` — are always new; their baselines are consumed in the same write. **Notices** never gate. `changed = len(changes) > 0`.

#### Idle-floor recheck

`operator.PendingIdleRecheck(state, server, windows)` returns the earliest pending `AgentStateEpoch + idleFloor` across both unfinished, unpaused `Attempts` and `WatchKindPane` `Watches` belonging to `server`. Eligible items join to their current pane, have `idle` state with a positive epoch, share the active-sibling rule, and skip recycled panes whose shell PID differs from the stored PID. A crossing strictly after `WorkspaceLastCheckAt[server]` (falling back to `LastCheckAt`, else zero time) is pending until a check records a timestamp at or after the crossing or the pane stops qualifying.

### Requirement: `CheckResult` shape

`{checked_at, changed, changes, open, notices}`; the three lists marshal as `[]` when empty and are ordered by item order, then emission order. `CheckDelta` carries `kind, id` plus the kind's fields in pinned key order: `pane` (pane kinds, `agent_state`, `agent_aged`), `fields` (`changed`), optional `first` (`changed` probe), `then` (`done`: the watch's `then` or `Attempt.PR.Then`, else null), `error`/`failures`/`paused` (`paused`), `at` (`note`, `failed`), `found` (`pane_mismatch`, nullable), `command` (`agent_exited`, nullable), `from`/`to` (`stage_advance`, `review_fail`, `agent_state`; `agent_aged` carries only `to`), `duration` (`agent_state`, `agent_aged`). Kinds: `changed, done, pane_death, pane_mismatch, agent_exited, stage_advance, review_fail, agent_state, agent_aged, paused, note, failed`. `CheckNotice` is `{id, kind, error, failures}` with kinds `probe_error`, `skipped`, `gh_unavailable`.

### Requirement: `xk operator check`

`xk operator check [-L <server>] [--json]` runs in-process (no daemon needed) against `HostStatePath()`. When `-L` is omitted, it lists live tmux servers via `tmux.ListServers` (excluding `rk-daemon`) and runs `operator.CheckHost` across all live workspace servers plus host-wide watches (`workspace: ""`), printing per-workspace `[<ws>]` and `[_rk-host]` summaries (and `HostCheckResult` under `--json`). When `-L <ws>` is passed (`-L _rk-host` maps to `""` for host-wide watches only), it runs `operator.Check` for that scope, stamping `LastCheckAt` and `WorkspaceLastCheckAt[server]` through `Mutate`. Human output prints `no change` or `changed <n>`, `, open <n>`, `, notices <n>`, and one `<new|open|note>  <id>  <kind>  <detail>` row per change, open condition, and notice. `--json` emits `HostCheckResult` (host-wide) or `CheckResult` (`-L <ws>`) through `outputSink`. Exit codes: 0 checked, 1 operational, 2 usage.

### Requirement: `xk operator wake`

`xk operator wake [-L <server>] [--reason <text>] [--json]` writes to the single host wake door (`$XDG_STATE_HOME/hexokit/operator/host.wake`, `operator.HostWakePath()`) via `operator.WriteHostWake` (mode `0600`, serialized under `host.wake.lock`), and the host operator loop (`HostLoop`) consumes it with `trigger:<reason>`. `HostScope = "_rk-host"` is the scope key for host-wide watches (`workspace: ""`). Omitting `-L` defaults `server` to `operator.HostScope` (`"_rk-host"`); explicit `-L <ws>` validates via `validate.ValidateServerName` (accepting `_rk-host`). `--reason` normalizes via `operator.NormalizeWakeReason` (delegating to `cron.NormalizeWakeReason`, default `manual`, max 120 runes, no control chars). `operator.ConsumeHostWake` atomically reads and deletes `host.wake`, recovering a corrupt file as a single `_rk-host` `"manual"` trigger. Exit codes: 0 written, 1 operational, 2 usage. `POST /api/operator/wake` is the HTTP twin ([api-and-sockets](/hexokit/api-and-sockets.md) § `/api/operator/wake`).

### Requirement: Surface conformance

`xk help-dump` walks the cobra tree, so `operator adopt`, `operator brief`, `operator check`, `operator wake`, and `operator track` verbs appear automatically. Help text follows toolkit conventions ([toolkit-standards](/hexokit/toolkit-standards.md)). The verbs, `check`, `wake`, and `brief` are CLI-only (absent from the MCP proxy's allowlist).

## Design Decisions

### Sidecar lock, locked re-read, lock-free reads
**Decision**: Writers hold `flock` on `state.yaml.lock` and re-read `state.yaml` inside it; readers take no lock; no subprocess runs under `state.yaml.lock`.
**Why**: `fsatomic` replaces `state.yaml` by rename, so a lock on the data file would be orphaned; atomic rename gives readers a complete file; re-read inside the lock makes external writes win (Constitution II). Separating the brief `state.yaml.lock` from per-workspace `pass-<ws>.lock` lets chat, runs, checks, and concurrent workspace passes update the shared host file without hitting `ErrBusy`.
**Rejected**: Locking the data file; an in-memory cache; holding `state.yaml.lock` across `git`/`gh`/`wt`/`tmux` subprocesses.
*Introduced by*: 261111-7iz0-operator-state-engine; 261226-ki7c-unified-host-operator-state

### Single host `state.yaml` with typed `attempts` and `watches`
**Decision**: Persist all operator state in one host-level `$XDG_STATE_HOME/hexokit/operator/state.yaml` (`version: 2`) holding typed `attempts` (`plan:<ws>:<KEY>`, inline `pr`) and `watches` (`pane`, `github-pr`, `shell`, `note` with optional `workspace`).
**Why**: Eliminates per-workspace dual-file projection sync, removes socket-slug fragility on workspace rename or stop, supports automatic workspace GC, and gives host-level daemon checks one Constitution-II-compliant plain-file store.
**Rejected**: Per-workspace `<slug>.yaml` + `<slug>.autopilot.yaml` pairs or SQLite storage.
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Inline `Attempt.PR` for execution attempts
**Decision**: Store an attempt's discovered PR probe state directly on `Attempt.PR` (`number`, `repo_nwo`, `terminal`, `last`, `checked_at`) rather than projecting a separate `pr-<n>` watch item.
**Why**: Keeps an attempt's entire lifecycle (spawn, pane diff, completion, PR probing, merge authority) on one record with zero cross-record drift and uses a distinct `pr_done` condition key so prior agent completion never suppresses the PR-merged `done` edge.
**Rejected**: Projecting separate `github-pr` watches linked by `scope.item`.
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Safe worktree naming from canonical `plan:<ws>:<KEY>`
**Decision**: Key Plan Machine attempts as `plan:<ws>:<KEY>` in `state.yaml` and derive git worktree/branch names via `WorktreeNameFor` (`plan-<lower(KEY)>`).
**Why**: Git forbids `:` in branch names and `planmachine` PR probes match `plan-<key>` branches; decoupling state identity from branch naming keeps multi-workspace attempt keys unambiguous without breaking git or macOS paths.
**Rejected**: Passing `plan:<ws>:<KEY>` directly to git/wt or dropping the workspace segment from state keys.
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Retire standalone `depends_on` queues and legacy agent watch kinds
**Decision**: Reject `depends_on` edges on both `Attempt` queues and `Watch` records, and narrow `WatchKind` to the closed set `pane`, `github-pr`, `shell`, `note` (`ParseWatchKind`), skipping `linear`/`slack`/`task` with warnings during legacy migration.
**Why**: Linear Plan Machine owns all multi-step DAGs (`blocks` edges and `needs_code_from`), keeping operator watches lightweight and free of queue-chaining state.
**Rejected**: Retaining parallel `depends_on` queue resolution alongside Plan Machine.
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Early-exit guard in `MigrateLegacy` preserves absent `state.yaml`
**Decision**: `MigrateLegacy` checks `os.Stat(statePath)` and `discoverLegacyFiles` up front and returns early without creating `operator/`, `state.yaml.lock`, or `state.yaml` when `state.yaml` is absent and no legacy files exist.
**Why**: Avoids creating an empty `operator/` state directory on clean startup or home migration, preserving the fab fallback signal in `internal/sessions` until actual HexoKit operator state is created.
**Rejected**: Creating `state.yaml` unconditionally with `migrated_legacy: true` at daemon startup.
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Named servers resolve explicitly in `StateFileExists` and check targets
**Decision**: Workspace-scoped reads and checks normalize explicit server names cleanly while preserving `default` when unspecified, and `StateFileExists` seeds an `operator-loop` cron entry only when `state.yaml` exists and holds data (`Attempts`, `Watches`, or `WorkspaceLastCheckAt`) for that workspace.
**Why**: In a shared host `state.yaml`, unrelated workspaces must not falsely match existence or receive spurious `operator-loop` cron entries.
**Rejected**: Checking only `os.Stat(statePath)` for loop seeding.
*Introduced by*: 261114-qxos-operator-run-explicit-server; 261226-ki7c-unified-host-operator-state

### Notes replace `text`; `kind: note` stays
**Decision**: Prose lives only in `notes`; a note item is an item whose content is its notes list; adopt turns fab's old `text` into the first note.
**Why**: One concept and one place for prose; the notes list is the operator's memory across runs.
**Rejected**: Keeping both `text` and `notes` (two concepts for the same prose).
*Introduced by*: 261111-7iz0-operator-state-engine

### Count-capped, append-only notes
**Decision**: 50 notes per item (oldest pruned) and 1000 runes per note (error, never truncation); no per-note delete verb.
**Why**: Readers (run brief, drawer) want a bounded number of entries; the rune cap bounds bytes indirectly; literal append-only keeps a chat and a run from erasing each other's memory. A delete verb can be added later without a migration.
**Rejected**: A byte budget (harder to explain to a writer); a delete verb (a race over memory).
*Introduced by*: 261111-7iz0-operator-state-engine

### Adopt is explicit and merge-never-clobber
**Decision**: Adopt is invoked only by the user, reads fab's file read-only, matches by id, and never overwrites an id rk already holds; there is no `--force`.
**Why**: Until cutover the live operator keeps using fab's file through the installed binaries, so import must not disturb it; rk's copy may already have progressed past fab's (Constitution II — external/rk writes win); a legacy file on disk may be hand-drifted, so one bad item is skipped, not fatal.
**Rejected**: Automatic adopt on read (hidden writes, races the live operator); replace-on-readopt (clobbers progress).
*Introduced by*: 261111-7iz0-operator-state-engine

### Display reads `state.yaml` when it exists, never adopting
**Decision**: The sessions payload and `GET /api/operator/notes` read host `state.yaml` (filtered by workspace) whenever it exists on disk (even empty or corrupt, with no fallback) and fab's per-server file otherwise; the read is tolerant and read-only.
**Why**: Once `state.yaml` exists on disk it is the authoritative host ledger, so fab's copy must not override it; while `state.yaml` is absent, live drawers keep reading fab's file unchanged.
**Rejected**: Auto-adopting on read (hidden writes); falling back to fab's file when `state.yaml` is empty or corrupt.
*Introduced by*: 261111-0982-operator-tasks-rk-state-notes; 261226-ki7c-unified-host-operator-state

### Port fab's schema caps and predicate grammar, drop clock and text
**Decision**: The schema caps, `done_when` predicate grammar, and legacy adoption conversion stay compatible with fab-kit, while `clock_override`/`track clock` and note `text` are omitted; `branch_map` is carried with workspace attribution.
**Why**: Preserves safe import of live operator files via `xk operator adopt` while keeping `state.yaml` free of redundant prose or clock-override state.
**Rejected**: Dropping `branch_map` or altering the predicate grammar.
*Introduced by*: 261111-7iz0-operator-state-engine; 261226-ki7c-unified-host-operator-state

### Edge-triggered standing conditions
**Decision**: Standing conditions (done, pr_done, pane death/mismatch, agent exited, waiting/idle, failure-pause, unanswered note, unanswered failure) are reported in `changes` once, when their key first appears in an item's condition set, then listed in `open`; the item's `reported` field holds the last-reported set.
**Why**: Under the run loop every change launches a paid model run; fab's level-triggered re-emission would relaunch a run on every fire for a condition a run chose to leave alone.
**Rejected**: Porting fab's level-triggered deltas (cost repeats until a run acks); a separate cursor sidecar (memory split from the item, extra file to reconcile).
*Introduced by*: 261111-zm04-operator-check-probe-diff

### Probe outside the lock
**Decision**: The check observes (pane listing, process walk, probes) lock-free, then applies all results in one `Mutate`, discarding a probe outcome whose item's `checked_at` or argv moved meanwhile.
**Why**: Probes can take up to the 60s budget while the lock gives up after 5s; the chat, runs, and daemon all write the same file, and external writes must win (Constitution II).
**Rejected**: Probing inside the mutation as fab does (writers hit `ErrBusy`); raising the lock timeout (still blocks the chat for a minute).
*Introduced by*: 261111-zm04-operator-check-probe-diff

### Pane facts from rk, not fab
**Decision**: Pane state comes from rk's tmux listing, its reconciled agent state, its `.fab-status.yaml` derivation, and its process-tree walk, living in `internal/fabstatus` and `internal/proctree` so `internal/operator` can import them.
**Why**: The operator must work without fab; `cmd/xk` is package main and `internal/sessions` will import `internal/operator`, so the shared pieces need neutral homes.
**Rejected**: Shelling out to `fab pane map` (fab dependency, a subprocess per check); importing `internal/sessions` from `operator` (import cycle once the sessions payload reads operator state).
*Introduced by*: 261111-zm04-operator-check-probe-diff

### Scope writes on watches are free, with a free-form `memo`
**Decision**: `track add/update --scope` merge any key on `Watch` records with no allow-list, owner table or `--force`; `scope.memo` is the free-form area for AI and people, merged per member.
**Why**: Execution attempts carry their own typed `Attempt` structs in `state.yaml` with no ledger projection items, so watch scope keys cannot interfere with autopilot execution state.
**Rejected**: Keeping a deny-by-default allow-list with `--force`.
*Introduced by*: 261116-rxic-autopilot-own-state-mechanical-runs; 261226-ki7c-unified-host-operator-state

### Code never decides from note text
**Decision**: Autopilot's escalation de-duplication uses the `escalated` map on the `Attempt` record in `state.yaml`; notes are still written for humans and the run brief but are never read by a decision.
**Why**: Note text is an append-only log anyone may write; deciding from it lets a user note suppress or forge an escalation.
**Rejected**: Prefix-matching `escalated: …` notes.
*Introduced by*: 261114-8w1x-operator-autopilot-go

### Idle means the work stopped
**Decision**: `agent:idle` is a condition only when the idle has held `idleFloor` (3 minutes) and no other pane in the same tmux window is `active`; until then `scope.agent` advances silently, so the first idle past the gate is the edge and carries the real duration. `waiting` stays immediate and the 30-minute aged conditions are unchanged.
**Why**: 48 of 56 no-op operator runs fired on an idle under 60 s with a worker pane active in the same window — a `/fab-fff` parent idling between stages while its pane worker runs. Both facts are in the one pane snapshot the check already takes (Constitution X: derive, don't push).
**Rejected**: same worktree in another window as a sibling (start narrow; widen only if the data shows the gap); a model-side rule to ignore short idles (still pays for the run); a debounce in the cron wake path (the check, not the wake, decides whether a run launches).
*Introduced by*: 261120-9ypa-operator-check-idle-floor-stage-seed

### The ledger settles idle-floor crossings
**Decision**: Derive the crossing from the pane's epoch and settle it with the ledger's `last_check_at`. An unavailable crossing is zero time. The evaluator compares the deadline with its supplied tick time.
**Why**: A check can observe an idle pane under the floor even when the resulting run's log line is transcribed after the crossing. The ledger and pane epoch let the daemon derive the same crossing after a restart.
**Rejected**: The latest cron log timestamp conflates check and transcription time. An in-memory timer loses its deadline on a daemon restart.
*Introduced by*: 261206-g5vb-operator-loop-outcome-idle-recheck

### Aged agent states are a second condition, waiting on a lengthening ladder
**Decision**: A waiting state held 30 minutes adds `agent:waiting:aged:<n>`, where `<n>` is a ladder index over the thresholds 30m · 1h · 2h · 4h and then every 4h (`waitingLadderIndex`, named constants), reported as `agent_aged` once per rung and open in between; an idle state adds `agent:idle:aged` once per stretch. The keys drop out when the state changes, so each stretch starts over.
**Why**: Conditions are edge-triggered, so a prompt a run left open, or an idle agent nobody moved, never started another run; the brief rules' 30-minute auto-default and the stuck nudge need a run at that point. A prompt the user has not answered in two hours does not need a run every half hour, but it never goes quiet — the lengthening spacing keeps the escalation alive at a fraction of the model cost.
**Rejected**: re-reporting open conditions on every check (a model run per check while anything waits); a timer outside the check (a second clock beside the cron entry); a single aged report per stretch for waiting (a run that could not resolve the prompt went quiet for hours — on `loom`, five hours after two notifies — while the operator's job is to keep escalating until the agent moves); a fixed 30-minute bucket (an unanswered prompt cost a run, and a phone notification, every half hour indefinitely); repeating rungs for idle too (the check cannot tell finished work from stuck work, so every finished ad-hoc agent would cost a no-op run until untracked).
*Introduced by*: PR #1144 (direct change, no fab intake); ladder — 261202-wkzm-operator-condition-lifecycle

### An unanswered note is a condition with one owner
**Decision**: A user or chat note newer than the item's newest run note is the edge-triggered `note@<at>` condition on every item, and `PendingInstruction` is the only place the rule lives; run failure notes (`FailureNotePrefix`) are not answers.
**Why**: A note written from the drawer must start a run without waiting for an unrelated edge, and a key per instruction note makes each new note fire once. Judgment and check must never disagree about what is pending, so one helper serves both. The failure-note skip reads only `by: run` notes, which cannot suppress anyone's instruction — a forged one merely keeps it pending — so it does not break the rule that decisions never read note text for escalations.
**Rejected**: Leaving notes out of the check (a note alone never started a run); a second copy of the rule in the judgment scan; counting a failure note as an answer (the instruction would be dropped by a run that never read it).
*Introduced by*: 261120-pgns-operator-trigger-door-failure-streaks

### A failed run is retried, not forgotten
**Decision**: The wrapper's `run failed:` note is itself the condition: `failed@<at>` holds while the item's newest run note is a failure note, keyed by that note's `at`, on every item. The next fire reports it once as a judgment reason `failed <at>`. A newer non-failure `by: run` note clears it, including an escalation that records the retry in its diagnosis. A failed retry writes a newer failure note with a new key and one more fire. See [Operator Run Brief](/hexokit/operator-brief.md#requirement-exit-contract).
**Why**: The check consumes the edges it reports, so a run that failed after the check left the item's condition open forever — on a done item, permanently, because a done item yields no further edge. The failure note is already durable state on the item (Constitution II), so deriving the condition from it needs no new file, counter or timer; the failure-streak ladder already spaces consecutive failing fires.
**Rejected**: Un-consuming the edge on failure (the wrapper would have to rewrite `reported` and the check would need to know run outcomes); a forced re-run (the plan's no-forced-run rule); a fallback scan in the judgment set (an un-noted failure would ride every later run); counting a failure note as an answer to `note@` (see "An unanswered note is a condition with one owner" — the two rules stay separate).
*Introduced by*: 261124-5j8o-retry-after-failed-run

### A clean run answers what it was shown
**Decision**: The run wrapper (Go), not the model, records `answered_note_at` on each judgment-set item after a clean exit (exit 0 plus an `outcome:` line from a launcher that actually ran), for instructions dated at or before the run's `started_at`, in the same locked `Mutate` that updates the quiet streak. An instruction written during the run stays pending. Failed and lost runs and mechanical-only ends write nothing, so a retry (`failed@<at>`) still carries the note.
**Why**: Only a later `by: run` note cleared `PendingInstruction`, and a run that does nothing writes no note (the exit contract), so a standing instruction rode every run forever — on one server each of five plan notes was in 84 runs. The model cannot be trusted to write "I saw it" notes (exactly the no-op note the exit contract removed); the wrapper already writes the failure notes and knows the judgment set it rendered.
**Rejected**: Model-written acknowledgement notes (re-introduces no-op notes); clearing `PendingInstruction` itself (the drawer's pending marker means "no run note since"); recording the answer in the check (the check does not know which items a run was shown or how it ended).
*Introduced by*: 261202-wkzm-operator-condition-lifecycle

### Quiet streak on the ledger item
**Decision**: Per-item, per-reason-kind consecutive quiet-run counts live on the ledger item (`quiet`), wrapper-written under the ledger lock; a streak suppresses its kind at 3 until a new condition key or a newer user/chat note arrives.
**Why**: Ledger writes are already lock-serialized with `Check`, so contention is not a problem; the item is where the judgment set already reads from; "no run note, no notify, no autopilot action" is a mechanical no-op definition given the exit contract.
**Rejected**: A sidecar file beside the run records (a second source to reconcile, no contention benefit); a pre-run decision model (cost and a second judge before the judge).
*Introduced by*: 261202-wkzm-operator-condition-lifecycle

### A manual trigger waives the idle floor, not the sibling rule
**Decision**: `CheckOptions.IgnoreIdleFloor` reports an idle agent regardless of how long it has been idle; the operator loop sets it for a `trigger:manual` fire (Check now, `xk operator wake` with the default reason). An `active` pane in the same window still suppresses the idle.
**Why**: The floor filters automatic edges — a `/fab-fff` parent idles for seconds between stages. A manual trigger is the user saying "look now": on loom a Check now pressed 24 s after an agent finished its intake was a free no-op, and the `/fab-fff` send waited six minutes for the ladder. A worker still running beside the pane is "not stopped" whoever asked.
**Rejected**: lowering `idleFloor` (brings the no-op runs back for every automatic edge); waiving the floor for every `trigger:` reason (a PR event says nothing about the agent's idle).
*Introduced by*: PR (direct change, no fab intake) — manual-trigger-ignores-idle-floor

### Preserve workspaces with restorable snapshots or open PRs in background GC
**Decision**: Gate `GCStaleWorkspacesWithOptions` on three orthogonal holds: (1) `snapshot.Store.HasRestorableSnapshot` (non-tombstoned `{server}.json`), (2) workspace open-PR presence (`Attempt.PR != nil && Attempt.PR.Terminal == ""` or unfinished `WatchKindGitHubPR`), and (3) a 30-minute default absence grace (`DefaultStaleWorkspaceGrace`) plus a 5-minute post-startup `DeferPurge` window in `HostLoop` (`DefaultStartupGCGrace`), with `HostLoop.Start` ordered after `ReconcileOnStartup` and `startAutorestoreOnBoot`.
**Why**: After a host reboot, workspaces stay absent from `tmux.ListServers` until autorestore or manual recovery completes (which can take 30+ minutes). Consulting non-tombstoned snapshot latest files distinguishes pending-restore workspaces from killed/dismissed workspaces without answering any live-state query (Constitution II), while open-PR protection prevents losing GitHub PR automation even when no snapshot exists.
**Rejected**: Only raising the numeric grace timer (still wipes workspaces restored manually an hour after reboot); disabling background GC entirely (leaks state for workspaces killed via raw `tmux kill-server`).
*Introduced by*: 261227-z2t9-reboot-plan-bind-and-operator-gc

### Live `branch_map` refresh with PR URL preservation
**Decision**: Resolve `git branch --show-current` per live pane `Cwd` even when `branch_map[change]` already exists, update `branch_map[change]`, `Attempt.Branch`, and `Watch.Scope["branch"]` whenever a worktree switches to a different non-empty branch, preserve `fabstatus.State.PRURL` on `BranchMapEntry.PRURL`, and allow `autopilot.trackPR` to fall back to `BranchMapEntry.PRURL` on branch lookup miss.
**Why**: `/fab-new` writes `.fab-status.yaml` before `/git-branch` switches out of `plan-<key>`; a write-once `branch_map` freezes the stale branch permanently and breaks PR discovery.
**Rejected**: Ignoring `plan-*` branch names in `branch_map` (breaks plain/non-fab workers whose legitimate PR branch is `plan-<key>`).
*Introduced by*: 261227-dbl7-fix-draft-pr-branchmap-doneat

### Defer `Attempt.DoneAt` until PR terminal for `deliverable: pr` + `auto_merge: true`
**Decision**: Gate built-in `ship: done` completion in `operator.Check` and `autopilot.recordDone` behind `!Attempt.DeferDoneUntilPRTerminal()`, keep inline `Attempt.PR` probes active regardless of `DoneAt`, stamp `DoneAt` when `Attempt.PR.Terminal` becomes `"merged"` or `"closed"`, treat `Attempt.PR != nil` as `QueueDone` in `autopilot.attemptDone`, and suppress pane-death alerts in `livePaneAttempt` once `a.PR != nil && a.Stage == "ship"`.
**Why**: Stamping `DoneAt` at `ship: done` while an auto-merge PR is still open or draft causes `reported: [done]` to stop watching before the PR is tracked, readied, and merged, while keeping non-auto-merge, `deliverable: result`, and early `stop_stage` completion unchanged.
**Rejected**: Introducing a parallel `PRDoneAt` timestamp (splits completion truth across two fields).
*Introduced by*: 261227-dbl7-fix-draft-pr-branchmap-doneat
