# Intake: Fix Post-Reboot Plan Binding Durability and Operator Workspace GC

**Change**: 261227-z2t9-reboot-plan-bind-and-operator-gc
**Created**: 2026-12-27

## Origin

> /fab-proceed Fix two post-reboot durability bugs observed in production after a host restart: (1) layout-snapshot capture/restore dropping `@rk_srv_plan_project` (and audit other `@rk_srv_*` workspace options), and (2) operator workspace GC prematurely pruning active `attempts` / `watches` before workspaces finish restoring after boot.

Initiated as a one-shot `/fab-proceed` request with concrete production incident details:
1. After a machine reboot at 11:30 and tmux layout autorestore, workspaces `hexokit` (`@rk_srv_plan_project=a8be2eda5241`) and `hexomux` (`@rk_srv_plan_project=197a36e80684`) came back with only `@rk_srv_managed 1` and `@rk_srv_origin ...` — `@rk_srv_plan_project` was gone, leaving both Linear plans unbound (`xk plan list`) and stalled until manually re-bound. Window-level `@rk_win_plan_issue` was also absent from snapshot capture/restore.
2. While `hexokit` had not yet finished restoring (`11:48` and `12:12`, restored at `12:13`), `rk-daemon`'s `HostLoop` ran `operator.GCStaleWorkspaces` with a 5-minute grace window, saw no live `hexokit` tmux server, and deleted `plan:hexokit:SHL-97` (which had `auto_merge: true` and an open Draft PR #1550 with 19/19 green CI checks) from `~/.local/state/hexokit/operator/state.yaml` (`attempts: []`). Once `hexokit` restored at `12:13`, the Host Operator had lost all state for `SHL-97` / PR #1550, never ran `gh pr ready 1550`, and `The Grid Project` deadlocked in `In Review`.

## Why

1. **Silent loss of workspace plan bindings and worker issue links across reboots**: Layout snapshots (`internal/snapshot` + `internal/tmux/layout.go`) already capture `@rk_srv_rank`, `@rk_srv_session_order`, and `@rk_srv_agent_preset`, plus most `@rk_win_*` presentation options, but omit `@rk_srv_plan_project`, `@rk_srv_protected`, and `@rk_win_plan_issue`. Every host reboot silently unbinds all Linear Plan Machine workspaces, drops user-configured server kill-guard protection, and strips `@rk_win_plan_issue` from restored worker tabs.
2. **Irreversible data loss in Host Operator state during post-boot recovery windows**: `operator.GCStaleWorkspaces` uses an unconditional 5-minute timer keyed solely on absence from `tmux.ListServers`. On a host reboot (where workspaces remain pending in `.last-shutdown.json` / `{server}.json` for autorestore or manual recovery), or when a workspace has an open GitHub PR whose lifecycle outlives a temporary tmux absence, a 5-minute absence deletes durable `attempts` and `watches` from `state.yaml`. Furthermore, `cmd/xk/serve.go` starts `hostLoop.Start(ctx)` before `supervisor.Start(ctx)` and `snapStore.ReconcileOnStartup(...)`, allowing an early loop tick to race startup reconciliation.
3. **Why this approach over alternatives**:
   - Capturing durable `@rk_srv_*` (`@rk_srv_plan_project`, `@rk_srv_protected`) and `@rk_win_plan_issue` directly in the existing JSON snapshot schema (with `omitempty` fields) preserves backward compatibility with existing snapshot files, requires no new store, and automatically covers restore, boot autorestore, and closed-window reopen/resume via `WindowOptionOps`.
   - Hardening `GCStaleWorkspaces` with three orthogonal, fail-safe layers — (a) snapshot restorability check (`Store.HasRestorableSnapshot`), (b) active/open PR preservation on attempts and `github-pr` watches, and (c) a conservative 30-minute default grace + post-startup GC purge deferral in `HostLoop` — guarantees reboot/pending-restore and open-PR work is never wiped while genuinely killed or dismissed workspaces still GC cleanly. It honors Constitution II (Disposable Daemon): snapshot restorability is a read-only recovery safety hold, never answering any live-state query, and corrupt/missing snapshot files degrade safely.

## What Changes

### 1. Audit & Snapshot Capture/Restore of `@rk_srv_*` and `@rk_win_plan_issue`

#### Complete `@rk_srv_*` Option Audit (against `docs/memory/hexokit/tmux-sessions.md` § Server-Scoped User Options)

| Option | Constant | Disposition | Rationale |
|--------|----------|-------------|-----------|
| `@rk_srv_session_order` | `tmux.SessionOrderOption` | Already captured & restored | Durable user sidebar ordering (`Snapshot.SessionOrder`) |
| `@rk_srv_rank` | `tmux.ServerRankOption` | Already captured & restored | Durable user server-tile rank (`Snapshot.ServerRank`) |
| `@rk_srv_agent_preset` | `tmux.ServerAgentPresetOption` | Already captured & restored | Durable workspace agent preset (`Snapshot.ServerAgentPreset`) |
| `@rk_srv_plan_project` | `tmux.PlanProjectOption` | **Add capture & restore** | Durable Linear project binding (`Snapshot.PlanProject`, `json:"planProject,omitempty"`) |
| `@rk_srv_protected` | `tmux.ProtectedOption` | **Add capture & restore** | Durable user kill-guard opt-in (`Snapshot.Protected`, `json:"protected,omitempty"`) |
| `@rk_srv_operator_root` | `tmux.OperatorRootOption` | **Exclude** | Explicitly excluded per `tmux-sessions.md` (server-lifetime/host path, superseded by singleton `rk-daemon/_rk-operator`) |
| `@rk_srv_origin` | `tmux.OriginOption` | **Exclude** | Ephemeral deployment origin re-stamped by `tmuxctl.productionDial` on every dial/reconnect |
| `@rk_srv_managed` | `tmux.ManagedOption` | **Exclude** | Automatically re-stamped on restore birth by `CreateSessionForRestore` (`stampManagedOnBirth`) |
| `@rk_srv_ephemeral` | `tmux.EphemeralOption` | **Exclude** | Ephemeral servers opt out of snapshotting entirely (`RetireLatest`); never in snapshots |

#### Complete `@rk_win_*` Option Audit
All durable presentation/workflow `@rk_win_*` options are already captured and restored except `@rk_win_plan_issue` (`tmux.PlanIssueOption`), which links worker tabs to their Linear plan issue. Ephemeral run-window options (`@rk_win_operator_run`, `@rk_win_operator_workspace`) belong exclusively to `operator-run` windows, which `CaptureServer` and `CaptureWindow` deliberately skip.

#### Schema & Capture (`app/backend/internal/snapshot/snapshot.go`, `app/backend/internal/tmux/layout.go`)
- Add to `snapshot.Snapshot`:
  - `PlanProject string` (`json:"planProject,omitempty"`) — mirrors `@rk_srv_plan_project`
  - `Protected bool` (`json:"protected,omitempty"`) — mirrors `@rk_srv_protected`
- Add injectable capture seams in `internal/snapshot/snapshot.go`:
  - `getPlanProject = tmux.GetPlanProject`
  - `isProtectedServer = tmux.IsProtectedServer`
  - Read both best-effort in `CaptureServer` (errors log at `slog.Debug` and leave the field zero-valued, matching `getSessionOrder`/`getServerRank`/`getServerAgentPreset`).
- Add `PlanIssue string` to `tmux.LayoutWindow` and `snapshot.Window` (`json:"planIssue,omitempty"`):
  - Append `"#{" + PlanIssueOption + "}"` to `layoutWindowFormat` immediately after `WindowAgentPresetOption` and immediately before `legacyNoteOption` (keeping `legacyNoteOption` LAST for free-text tail rejoin).
  - Add `layoutWindowPlanIssueField = layoutWindowWebActiveField + 8` and shift `layoutWindowLegacyNoteField = layoutWindowWebActiveField + 9`, `layoutWindowFullFields = layoutWindowLegacyNoteField + 1`.
  - Parse `win.PlanIssue = strings.TrimSpace(parts[webActiveField+8])` on full-format lines in `parseLayoutWindows` while keeping pre-16-slot legacy line parsing intact.
  - Map `PlanIssue: w.PlanIssue` in `layoutWindowToSnapshot` (shared by `CaptureServer` and `CaptureWindow`).

#### Restore & Reopen (`app/backend/internal/snapshot/restore.go`)
- Add to `restoreOps` (and `productionRestoreOps()`):
  - `setPlanProject func(ctx context.Context, server, projectSlug string) error` → `tmux.SetPlanProject`
  - `markServerProtected func(ctx context.Context, server string) error` → `tmux.MarkServerProtected`
- In `restoreWithOptions`, right beside `@rk_srv_session_order`, `@rk_srv_rank`, and `@rk_srv_agent_preset`:
  - If `snap.PlanProject != ""` (and `ops.setPlanProject != nil`), call `ops.setPlanProject(ctx, server, snap.PlanProject)`; failure adds a non-fatal report note (`"plan project not reapplied: ..."`).
  - If `snap.Protected` (and `ops.markServerProtected != nil`), call `ops.markServerProtected(ctx, server)`; failure adds a non-fatal report note (`"server protection not reapplied: ..."`).
- In `WindowOptionOps(win Window)`:
  - Add `add(tmux.PlanIssueOption, win.PlanIssue)` so `@rk_win_plan_issue` is automatically re-applied on server restore, boot autorestore, and closed-window reopen/resume.

### 2. Harden Operator Workspace GC (`internal/snapshot`, `internal/operator`, `internal/operatorloop`, `cmd/xk`)

#### Snapshot Restorability Predicate (`app/backend/internal/snapshot/store.go`)
- Add `(*Store).HasRestorableSnapshot(server string) bool`:
  - Returns `true` iff `s != nil`, `server` is non-empty, valid (`validate.ValidateServerName(server) == ""`), not infrastructure (`!infraServerName(server)`), and `s.LoadLatest(server)` succeeds with `snap != nil && snap.DiedAt == nil`.
  - Tombstoned snapshots (`{server}.died-*`, where `{server}.json` was removed by `Store.Tombstone` or `Store.Dismiss`), retired ephemeral snapshots (`RetireLatest`), missing files, and corrupt JSON all return `false`.
  - Read-only recovery guard; never answers live-state queries (Constitution II).

#### Hardened Stale Workspace GC (`app/backend/internal/operator/gc.go`)
- Raise `DefaultStaleWorkspaceGrace` from `5 * time.Minute` to `30 * time.Minute`.
- Add `GCStaleOptions`:
  ```go
  type GCStaleOptions struct {
      // Grace is how long an absent, non-preserved workspace must stay missing
      // before purge (<= 0 purges immediately unless preserved or DeferPurge).
      Grace time.Duration
      // PreserveWorkspace, when non-nil and returning true for a workspace
      // (e.g., snapshot.Store.HasRestorableSnapshot), holds the workspace out
      // of GC and clears any workspace_missing_since stamp so grace only starts
      // after the workspace ceases to be restorable.
      PreserveWorkspace func(workspace string) bool
      // DeferPurge prevents purging expired workspaces on this sweep (e.g.,
      // during a daemon's initial post-startup grace window) while still
      // clearing live/preserved stamps and recording newly absent workspaces.
      DeferPurge bool
  }
  ```
- Keep `GCStaleWorkspaces(path string, liveWorkspaces []string, grace time.Duration) (GCResult, error)` calling `GCStaleWorkspacesWithOptions(path, liveWorkspaces, GCStaleOptions{Grace: grace})` for full backward compatibility.
- Implement `GCStaleWorkspacesWithOptions(path string, liveWorkspaces []string, opts GCStaleOptions) (GCResult, error)` with three layered guards:
  1. **Restorable workspace hold**: Before acquiring `state.yaml.lock` (so filesystem reads never run under the lock), or for each referenced workspace absent from `live`, evaluate `opts.PreserveWorkspace(ws)` (collect preserved set outside `Mutate` or evaluate safely — since `LoadLatest` is a single fast local JSON read, collecting candidate workspaces or passing a non-blocking local reader; better yet: `Load` state lock-free first to find referenced absent workspaces and evaluate `opts.PreserveWorkspace` outside `Mutate`, preserving the strict "no I/O under `state.yaml.lock`" invariant, AND re-check nothing breaks if a new workspace appeared!). Wait — even simpler: if `opts.PreserveWorkspace != nil`, load state once lock-free to get referenced absent workspaces, call `opts.PreserveWorkspace(ws)` for each, and pass the resulting `preserved map[string]bool` into `Mutate`! If a brand-new absent workspace appeared between `Load` and `Mutate`, it has no `workspace_missing_since` stamp yet anyway, so on that sweep it only gets stamped (never purged!). When `preserved[ws]` is true, clear any existing `st.WorkspaceMissingSince[ws]` and skip purging `ws`.
  2. **Open PR preservation**: Inside `Mutate`, compute `workspaceHasOpenPR(st, ws) bool` — true if any `Attempt` with `a.Workspace == ws` has `a.PR != nil && a.PR.Terminal == ""` (an active/open inline PR, such as Draft PR #1550) OR any `Watch` with `w.Workspace == ws` has `w.Kind == WatchKindGitHubPR && !w.IsDone()`. If `workspaceHasOpenPR(st, ws)` is true, do NOT purge `ws` and clear any `st.WorkspaceMissingSince[ws]` stamp (so grace starts only after all PRs reach a terminal state).
  3. **Post-startup deferral & conservative grace**: If `opts.DeferPurge` is true, record `st.WorkspaceMissingSince[ws] = nowStr` for newly absent non-preserved workspaces, clear stamps for live/preserved workspaces, and do NOT purge even if an old `workspace_missing_since` predates daemon restart. Once `opts.DeferPurge` is false and `now.Sub(since) >= opts.Grace`, purge `ws` cleanly.
- `GCWorkspace(path, workspace)` (explicit user server kill via `POST /api/servers/kill`) remains immediate and unconditional.

#### HostLoop & Daemon Startup Wiring (`app/backend/internal/operatorloop/host_loop.go`, `app/backend/cmd/xk/cron_operator_loop.go`, `app/backend/cmd/xk/serve.go`)
- Add `DefaultStartupGCGrace = 5 * time.Minute` to `operatorloop`.
- Add to `HostLoopDeps`:
  - `HasRestorableSnapshot func(workspace string) bool`
  - `StartupGCGrace time.Duration` (negative disables deferral; zero defaults to `DefaultStartupGCGrace` in production; tests can set `StartupGCGrace: -1` or advance `Now` past `StartupGCGrace`)
  - Keep `GCStaleWorkspaces` seam compatible, and add `GCStaleWorkspacesWithOptions func(path string, live []string, opts operator.GCStaleOptions) (operator.GCResult, error)` (or invoke `GCStaleWorkspaces` when explicitly injected by legacy tests, else call `operator.GCStaleWorkspacesWithOptions` with `PreserveWorkspace` + `DeferPurge: h.deps.StartupGCGrace > 0 && now.Sub(h.createdAt) < h.deps.StartupGCGrace`!).
  - When `deps.HasRestorableSnapshot == nil`, derive a hermetic store from `filepath.Join(filepath.Dir(filepath.Dir(statePath)), "snapshots")` (which points to `<stateDir>/snapshots` in production and `<t.TempDir()>/snapshots` in tests).
- In `cmd/xk/cron_operator_loop.go`, pass `snapStore *snapshot.Store` into `buildHostOperatorLoop(resolveSelf, snapStore)` and wire `HasRestorableSnapshot: snapStore.HasRestorableSnapshot` (when `snapStore != nil`).
- In `cmd/xk/serve.go`, start `hostLoop.Start(ctx)` AFTER `supervisor.Start(ctx)`, `snapStore.ReconcileOnStartup(liveServers, bootID)`, `snapshotter.Start(ctx)`, and `startAutorestoreOnBoot(...)` (while keeping `apiServer.SetHostWakeNotify(hostLoop.NotifyWake)` registered before `http.Server.ListenAndServe`), eliminating the startup race where `HostLoop` could tick before `ReconcileOnStartup` ran.

### 3. Tests & Documentation
- Go unit tests:
  - `app/backend/internal/tmux/layout_test.go`: `parseLayoutWindows` capturing `@rk_win_plan_issue` on current-format lines and preserving backward compatibility on legacy/short lines.
  - `app/backend/internal/snapshot/snapshot_test.go`: `CaptureServer` capturing `@rk_srv_plan_project`, `@rk_srv_protected`, and `@rk_win_plan_issue` (plus best-effort degradation when reads error, and `ContentEqual` sensitivity to those fields); `CaptureWindow` capturing `@rk_win_plan_issue`.
  - `app/backend/internal/snapshot/restore_test.go`: `Restore` re-applying `@rk_srv_plan_project`, `@rk_srv_protected`, and `@rk_win_plan_issue` (plus non-fatal report notes on failure, and omission when unset / older snapshots); `WindowOptionOps` emitting `@rk_win_plan_issue`.
  - `app/backend/internal/snapshot/store_test.go`: `Store.HasRestorableSnapshot` returning `true` for live/pending-restore non-tombstoned latest, `false` for tombstoned (`Tombstone` / `Dismiss`), `false` for retired (`RetireLatest`), `false` for infra/missing/corrupt.
  - `app/backend/internal/operator/gc_test.go`: `GCStaleWorkspacesWithOptions` preserving workspaces with restorable snapshots (and clearing `workspace_missing_since`), preserving workspaces with open non-terminal `Attempt.PR` or unfinished `WatchKindGitHubPR` (and purging once terminal), honoring `DeferPurge`, and cleanly purging genuinely tombstoned/absent workspaces after `DefaultStaleWorkspaceGrace` (30m).
  - `app/backend/internal/operatorloop/host_loop_test.go`: `HostLoop` preserving state during post-boot pending-restore window (snapshot present in store), deferring purge during startup grace, and purging tombstoned workspaces after grace once startup deferral elapses.
- Hydrate memory docs:
  - `docs/memory/hexokit/layout-snapshots.md`
  - `docs/memory/hexokit/operator-state.md`
  - `docs/memory/hexokit/tmux-sessions.md` (update `@rk_srv_plan_project`, `@rk_srv_protected`, `@rk_win_plan_issue` durability notes where they currently say "Dies with the server")

## Affected Memory

- `hexokit/layout-snapshots`: (modify) Document `@rk_srv_plan_project`, `@rk_srv_protected`, and `@rk_win_plan_issue` in capture set, `layoutWindowFormat`, `RestoreWithOptions`, `WindowOptionOps`, and `Store.HasRestorableSnapshot`.
- `hexokit/operator-state`: (modify) Document hardened `GCStaleWorkspacesWithOptions` (`DefaultStaleWorkspaceGrace = 30m`, snapshot restorability hold, open-PR preservation, post-startup `DeferPurge`) and `HostLoop` startup ordering.
- `hexokit/tmux-sessions`: (modify) Update `@rk_srv_plan_project`, `@rk_srv_protected`, and `@rk_win_plan_issue` notes to reflect layout-snapshot persistence across reboot/restore.

## Impact

- **Backend packages**:
  - `app/backend/internal/tmux/layout.go`, `app/backend/internal/tmux/layout_test.go`
  - `app/backend/internal/snapshot/snapshot.go`, `app/backend/internal/snapshot/restore.go`, `app/backend/internal/snapshot/store.go`, `app/backend/internal/snapshot/*_test.go`
  - `app/backend/internal/operator/gc.go`, `app/backend/internal/operator/gc_test.go`
  - `app/backend/internal/operatorloop/host_loop.go`, `app/backend/internal/operatorloop/host_loop_test.go`
  - `app/backend/cmd/xk/cron_operator_loop.go`, `app/backend/cmd/xk/cron_operator_loop_test.go`, `app/backend/cmd/xk/serve.go`
- **No frontend, desktop shell, or CLI output format changes** — pure backend durability and recovery hardening.
- **Backward compatibility**: All new JSON fields use `omitempty`; existing snapshots and `state.yaml` files load cleanly with zero migration.

## Open Questions

None — all requirements, options, and failure modes are grounded in the codebase and production incident details.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Capture and restore `@rk_srv_plan_project` (`Snapshot.PlanProject`) and `@rk_win_plan_issue` (`Window.PlanIssue`) using `omitempty` JSON fields and `WindowOptionOps` | Directly requested in prompt and follows exact pattern of `ServerAgentPreset`/`Window.AgentPreset` in `internal/snapshot` and `internal/tmux/layout.go` | S:95 R:90 A:95 D:95 |
| 2 | Confident | Include `@rk_srv_protected` (`Snapshot.Protected`) in snapshot capture/restore while excluding `@rk_srv_operator_root`, `@rk_srv_origin`, `@rk_srv_managed`, and `@rk_srv_ephemeral` | Audit of `tmux-sessions.md` § Server-Scoped User Options shows `@rk_srv_protected` is durable user kill-guard intent whereas the other four are explicitly documented as excluded, re-stamped on dial/birth, or opted out of snapshots | S:80 R:90 A:85 D:80 |
| 3 | Confident | Implement `Store.HasRestorableSnapshot(server)` checking for a non-tombstoned `{server}.json` (`DiedAt == nil`) and use it as a GC hold that clears `workspace_missing_since` | Matches `Store.Tombstone`/`Dismiss`/`ReconcileOnStartup` lifecycle: rebooted pending-restore workspaces keep `{server}.json` (`DiedAt == nil`), while explicitly killed/dismissed/stray workspaces are tombstoned (`{server}.json` removed) | S:85 R:85 A:90 D:85 |
| 4 | Confident | Preserve workspaces with any open non-terminal inline `Attempt.PR` (`PR != nil && PR.Terminal == ""`) or unfinished `WatchKindGitHubPR` (`!w.IsDone()`) in `GCStaleWorkspacesWithOptions` | Prevents background GC from wiping active PR tracking even without a snapshot; explicit `GCWorkspace` (`POST /api/servers/kill`) still purges immediately on user kill | S:85 R:90 A:85 D:80 |
| 5 | Confident | Raise `DefaultStaleWorkspaceGrace` from 5m to 30m and add a 5m post-startup `DeferPurge` window in `HostLoop` plus start `hostLoop` after `ReconcileOnStartup` in `serve.go` | Gives conservative absence confirmation across multiple sweeps and prevents a stale `workspace_missing_since` from purging on the first post-boot/post-restart sweep | S:80 R:90 A:85 D:75 |

5 assumptions (1 certain, 4 confident, 0 tentative, 0 unresolved).
