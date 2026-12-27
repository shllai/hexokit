# Plan: Fix Post-Reboot Plan Binding Durability and Operator Workspace GC

**Change**: 261227-z2t9-reboot-plan-bind-and-operator-gc
**Intake**: `intake.md`

## Requirements

### Layout Snapshots: Durable Workspace & Worker Options

#### R1: Capture and restore durable `@rk_srv_*` workspace options (`@rk_srv_plan_project`, `@rk_srv_protected`)
`snapshot.Snapshot` SHALL add `PlanProject string` (`json:"planProject,omitempty"`) mirroring `@rk_srv_plan_project` and `Protected bool` (`json:"protected,omitempty"`) mirroring `@rk_srv_protected`. `CaptureServer` MUST read both via injectable best-effort seams (`tmux.GetPlanProject`, `tmux.IsProtectedServer`) where read failures degrade to `slog.Debug` with zero-valued fields rather than failing the capture. `RestoreWithOptions` MUST reapply `@rk_srv_plan_project` via `tmux.SetPlanProject` when `snap.PlanProject != ""` and `@rk_srv_protected` via `tmux.MarkServerProtected` when `snap.Protected` is true, recording failures as non-fatal `Report.Notes`. Ephemeral/host-specific/birth-stamped server options (`@rk_srv_origin`, `@rk_srv_operator_root`, `@rk_srv_managed`, `@rk_srv_ephemeral`) MUST remain excluded from capture and restore.

- **GIVEN** a live tmux server with `@rk_srv_plan_project=a8be2eda5241` and `@rk_srv_protected=1`
- **WHEN** `CaptureServer` captures it and `RestoreWithOptions` restores the snapshot onto a dead server
- **THEN** the captured snapshot records `PlanProject: "a8be2eda5241"` and `Protected: true`
- **AND** `RestoreWithOptions` invokes `SetPlanProject(ctx, server, "a8be2eda5241")` and `MarkServerProtected(ctx, server)`
- **AND** an older snapshot omitting `planProject` and `protected` restores without invoking either mutator

#### R2: Capture and restore `@rk_win_plan_issue` on worker tabs
`tmux.LayoutWindow` and `snapshot.Window` SHALL add `PlanIssue string` (`json:"planIssue,omitempty"`) mirroring `@rk_win_plan_issue`. `layoutWindowFormat` MUST include `#{" + PlanIssueOption + "}` immediately after `WindowAgentPresetOption` and immediately before `legacyNoteOption` (preserving `legacyNoteOption` last for free-text tail rejoin), and `parseLayoutWindows` MUST parse `PlanIssue` on full-format lines while keeping pre-16-slot legacy line parsing intact. `layoutWindowToSnapshot` MUST propagate `PlanIssue` (covering both `CaptureServer` and `CaptureWindow`), and `WindowOptionOps` MUST emit `@rk_win_plan_issue` when non-empty (covering server restore, boot autorestore, and closed-window reopen/resume).

- **GIVEN** a tmux window stamped with `@rk_win_plan_issue=SHL-97`
- **WHEN** `ListLayoutWindows` / `CaptureServer` / `CaptureWindow` captures the window and `RestoreWithOptions` or `WindowOptionOps` restores it
- **THEN** `Window.PlanIssue` equals `"SHL-97"` and `WindowOptionOps` emits `{Key: "@rk_win_plan_issue", Value: "SHL-97"}`
- **AND** legacy shorter layout lines without the `PlanIssue` field continue to parse cleanly with `PlanIssue == ""`

#### R3: Snapshot restorability predicate (`Store.HasRestorableSnapshot`)
`snapshot.Store` SHALL expose `HasRestorableSnapshot(server string) bool` returning `true` iff `s != nil`, `server` is non-empty and passes `validate.ValidateServerName`, `!infraServerName(server)`, and `LoadLatest(server)` returns a non-nil snapshot with `DiedAt == nil`. Tombstoned snapshots (`Tombstone` / `Dismiss`), retired snapshots (`RetireLatest`), infra servers, missing files, and corrupt JSON MUST return `false`. This predicate is a read-only disaster-recovery safety guard and MUST NOT answer any live-state query (Constitution II).

- **GIVEN** a snapshot store where `hexokit` has a non-tombstoned `hexokit.json` (post-reboot pending restore), `killed` was tombstoned via `Tombstone` or `Dismiss`, and `scratch` was retired via `RetireLatest`
- **WHEN** `HasRestorableSnapshot` is queried for each server
- **THEN** it returns `true` for `hexokit` and `false` for `killed`, `scratch`, `rk-daemon`, and nonexistent servers

### Operator State: Hardened Stale Workspace GC

#### R4: Multi-layer protection in `GCStaleWorkspacesWithOptions`
`DefaultStaleWorkspaceGrace` SHALL be raised from `5 * time.Minute` to `30 * time.Minute`. `internal/operator` SHALL provide `GCStaleOptions{Grace, PreserveWorkspace, DeferPurge}` and `GCStaleWorkspacesWithOptions(path, liveWorkspaces, opts)` (with `GCStaleWorkspaces(path, liveWorkspaces, grace)` delegating with `GCStaleOptions{Grace: grace}`):
1. When `opts.PreserveWorkspace` is non-nil, `GCStaleWorkspacesWithOptions` MUST evaluate `opts.PreserveWorkspace(ws)` outside `state.yaml.lock` (using a lock-free `Load` of referenced absent workspaces) and, for any preserved workspace, skip purging and clear any `WorkspaceMissingSince[ws]` entry.
2. For any absent workspace that still holds an active/open inline PR on any `Attempt` (`a.PR != nil && a.PR.Terminal == ""`) or an unfinished `WatchKindGitHubPR` watch (`w.Kind == WatchKindGitHubPR && !w.IsDone()`), `GCStaleWorkspacesWithOptions` MUST skip purging and clear any `WorkspaceMissingSince[ws]` entry.
3. When `opts.DeferPurge` is true, `GCStaleWorkspacesWithOptions` MUST NOT purge any workspace even if `now.Sub(since) >= opts.Grace`, while still clearing stamps for live/preserved workspaces and recording `WorkspaceMissingSince` for newly absent workspaces.
4. For any absent workspace that is neither preserved nor holding an open PR, once `opts.DeferPurge` is false and `now.Sub(since) >= opts.Grace` (requiring at least one prior missing sweep when `opts.Grace > 0`), `GCStaleWorkspacesWithOptions` MUST purge the workspace cleanly. Explicit `GCWorkspace(path, workspace)` MUST remain immediate and unconditional.

- **GIVEN** `state.yaml` with `plan:hexokit:SHL-97` carrying an open Draft PR (`PR: {Number: 1550, Terminal: ""}`) and another absent workspace `ws-pending` where `PreserveWorkspace("ws-pending") == true`, plus a genuinely dead workspace `ws-dead` with no snapshot and no open PR
- **WHEN** `GCStaleWorkspacesWithOptions` runs across sweeps spanning more than `30m`
- **THEN** `hexokit` and `ws-pending` are preserved with no `workspace_missing_since` stamp
- **AND** `ws-dead` is stamped on first miss and purged cleanly once `30m` has elapsed and `DeferPurge` is `false`

#### R5: HostLoop GC wiring and daemon startup ordering
`operatorloop.HostLoop` SHALL add `DefaultStartupGCGrace = 5 * time.Minute`, `HasRestorableSnapshot func(workspace string) bool`, `StartupGCGrace time.Duration`, and `GCStaleWorkspacesWithOptions` on `HostLoopDeps`. During each step after `ListServers` succeeds, `HostLoop` MUST pass `PreserveWorkspace` (using `HasRestorableSnapshot`, falling back hermetically to a `snapshot.Store` at sibling `<stateDir>/snapshots` when nil) and `DeferPurge: startupGrace > 0 && now.Sub(h.createdAt) < startupGrace` into `GCStaleWorkspacesWithOptions` (continuing to honor a custom `GCStaleWorkspaces` test seam when injected). `cmd/xk/cron_operator_loop.go` SHALL accept `snapStore *snapshot.Store` and wire `HasRestorableSnapshot`. `cmd/xk/serve.go` SHALL start `hostLoop.Start(ctx)` AFTER `supervisor.Start(ctx)`, `snapStore.ReconcileOnStartup(...)`, `snapshotter.Start(ctx)`, and `startAutorestoreOnBoot(...)` (while keeping `apiServer.SetHostWakeNotify` wired before HTTP listen).

- **GIVEN** a newly started `HostLoop` with a pending-restore snapshot for `hexokit` in the snapshot store and `hexokit` absent from `ListServers`
- **WHEN** `HostLoop.Step` runs immediately after boot and again 45 minutes later before `hexokit` is restored
- **THEN** `hexokit`'s attempts and watches in `state.yaml` are never purged
- **AND** once `hexokit` is dismissed/tombstoned (and has no open PRs), `HostLoop.Step` purges `hexokit` cleanly after `DefaultStaleWorkspaceGrace`

### Non-Goals
- Changing `xk mux snapshot show` CLI output formatting — no CLI text output changes are needed and keeping it unchanged avoids gratuitous CLI churn.
- Capturing or restoring ephemeral/host-runtime options (`@rk_srv_origin`, `@rk_srv_operator_root`, `@rk_srv_managed`, `@rk_srv_ephemeral`, `@rk_win_operator_run`, `@rk_win_operator_workspace`).
- Changing explicit user kill semantics (`POST /api/servers/kill` → `GCWorkspace`).

### Design Decisions

#### Preserve workspaces with restorable snapshots or open PRs in background GC
**Decision**: Gate `GCStaleWorkspacesWithOptions` on three orthogonal holds: (1) `Store.HasRestorableSnapshot` (non-tombstoned `{server}.json`), (2) workspace open-PR presence (`Attempt.PR != nil && Attempt.PR.Terminal == ""` or unfinished `WatchKindGitHubPR`), and (3) a 30-minute default absence grace plus a 5-minute post-startup `DeferPurge` window in `HostLoop`.
**Why**: After a host reboot, workspaces stay absent from `tmux.ListServers` until autorestore or manual recovery completes (which can take 30+ minutes). Consulting the snapshot store's non-tombstoned latest files distinguishes reboot/pending-restore workspaces from killed/dismissed workspaces without answering any live-state query (Constitution II), while open-PR protection prevents losing GitHub PR automation even when no snapshot exists.
**Rejected**: Only increasing the numeric grace timer (still wipes workspaces restored manually an hour after reboot); disabling background GC entirely (leaks state for workspaces killed via raw `tmux kill-server`).
*Introduced by*: 261227-z2t9-reboot-plan-bind-and-operator-gc

## Tasks

### Phase 1: Layout Format & Snapshot Options

- [x] T001 Capture and parse `@rk_win_plan_issue` (`PlanIssue`) in `app/backend/internal/tmux/layout.go` (`layoutWindowFormat`, field offset constants, `parseLayoutWindows`) and add unit tests covering full-format and legacy lines in `app/backend/internal/tmux/layout_test.go` <!-- R2 -->
- [x] T002 Add `@rk_srv_plan_project` (`PlanProject`), `@rk_srv_protected` (`Protected`), and `@rk_win_plan_issue` (`PlanIssue`) capture/restore in `app/backend/internal/snapshot/snapshot.go` and `app/backend/internal/snapshot/restore.go`, add `(*Store).HasRestorableSnapshot` in `app/backend/internal/snapshot/store.go`, and add unit tests in `app/backend/internal/snapshot/snapshot_test.go`, `app/backend/internal/snapshot/restore_test.go`, and `app/backend/internal/snapshot/store_test.go` <!-- R1, R2, R3 -->

### Phase 2: Hardened Operator Workspace GC & Daemon Wiring

- [x] T003 Raise `DefaultStaleWorkspaceGrace` to `30 * time.Minute` and implement `GCStaleOptions` + `GCStaleWorkspacesWithOptions` (lock-free `PreserveWorkspace` evaluation, open-PR workspace hold, `DeferPurge`, conservative grace) in `app/backend/internal/operator/gc.go`, with comprehensive unit tests in `app/backend/internal/operator/gc_test.go` <!-- R4 -->
- [x] T004 Wire `HasRestorableSnapshot` and `DefaultStartupGCGrace` (`5m`) into `app/backend/internal/operatorloop/host_loop.go`, thread `snapStore` through `app/backend/cmd/xk/cron_operator_loop.go` (`cron_operator_loop_test.go`) and reorder `hostLoop.Start(ctx)` after `ReconcileOnStartup` + `startAutorestoreOnBoot` in `app/backend/cmd/xk/serve.go`, and add unit tests in `app/backend/internal/operatorloop/host_loop_test.go` <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `CaptureServer` captures `@rk_srv_plan_project` and `@rk_srv_protected` best-effort onto `Snapshot`, `RestoreWithOptions` reapplies both non-fatally when present, and excluded `@rk_srv_*` options remain omitted
- [x] A-002 R2: `ListLayoutWindows`, `CaptureServer`, `CaptureWindow`, and `WindowOptionOps` round-trip `@rk_win_plan_issue` while preserving backward compatibility with legacy shorter format lines
- [x] A-003 R3: `Store.HasRestorableSnapshot` returns `true` only for valid non-infra workspaces with a non-tombstoned `{server}.json` (`DiedAt == nil`) and `false` for tombstoned, dismissed, retired, missing, or corrupt entries
- [x] A-004 R4: `GCStaleWorkspacesWithOptions` preserves workspaces with restorable snapshots or open non-terminal PRs (`Attempt.PR` or unfinished `WatchKindGitHubPR`), honors `DeferPurge`, enforces `DefaultStaleWorkspaceGrace = 30m`, and purges genuinely dead workspaces cleanly
- [x] A-005 R5: `HostLoop` passes snapshot restorability and post-startup `DeferPurge` into GC, and `cmd/xk/serve.go` starts `hostLoop` after `ReconcileOnStartup` and `startAutorestoreOnBoot`

### Behavioral Correctness

- [x] A-006 R1: Existing snapshots without `planProject`/`protected`/`planIssue` decode and restore identically without invoking `SetPlanProject` or `MarkServerProtected`
- [x] A-007 R4: `PreserveWorkspace` executes outside `state.yaml.lock` so no external I/O runs while holding the lock, and `GCWorkspace` remains immediate and unconditional on explicit kill

### Scenario Coverage

- [x] A-008 R1: Unit tests exercise capture, `ContentEqual`, restore, and best-effort error notes for `@rk_srv_plan_project` and `@rk_srv_protected`
- [x] A-009 R2: Unit tests exercise `parseLayoutWindows`, `CaptureServer`, `CaptureWindow`, `WindowOptionOps`, and `Restore` for `@rk_win_plan_issue`
- [x] A-010 R3: Unit tests exercise `Store.HasRestorableSnapshot` for live, tombstoned, dismissed, retired, infra, missing, and corrupt states
- [x] A-011 R4: Unit tests exercise GC preservation for restorable snapshots, open Draft PRs (`Attempt.PR` + `WatchKindGitHubPR`), `DeferPurge`, PR terminal transition enabling GC, and clean purge of dead workspaces after 30m
- [x] A-012 R5: `HostLoop` tests verify preservation across a >30m pending-restore window, startup deferral, and clean purge after tombstone/dismiss

### Edge Cases & Error Handling

- [x] A-013 R1: Best-effort read failures on `GetPlanProject` / `IsProtectedServer` log at debug without failing `CaptureServer`, and write failures on restore add `Report.Notes` without failing `RestoreWithOptions`
- [x] A-014 R4: When a preserved or open-PR workspace ceases to be preserved/open, `workspace_missing_since` starts fresh rather than immediately expiring from a stale prior stamp

### Code Quality

- [x] A-015 Pattern consistency: New code follows surrounding Go idioms, naming, injectable test seams, and Constitution I/II invariants
- [x] A-016 Verification passes: `just test-backend` and `just lint` pass cleanly with zero failures

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

None — this change adds new durability coverage and GC guards without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Evaluate `PreserveWorkspace` outside `state.yaml.lock` using a lock-free `Load` before `Mutate` | Matches `operator-state.md` invariant ("no subprocess or external I/O under `state.yaml.lock`") and is race-safe because any newly appearing workspace has no prior `workspace_missing_since` stamp and can only be stamped, never purged | S:90 R:95 A:95 D:95 |
| 2 | Confident | Default `HostLoopDeps.StartupGCGrace` to `DefaultStartupGCGrace = 5 * time.Minute` when zero, with negative values disabling deferral for tests | Protects production daemon restarts against stale pre-restart `workspace_missing_since` stamps while keeping unit tests fast and deterministic | S:85 R:95 A:90 D:85 |

2 assumptions (1 certain, 1 confident, 0 tentative).
