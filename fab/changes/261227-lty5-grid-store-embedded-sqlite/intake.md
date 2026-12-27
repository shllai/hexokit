# Intake: Upgrade Grid Workspace Store to Embedded SQLite (WAL + FULL)

**Change**: 261227-lty5-grid-store-embedded-sqlite
**Created**: 2026-12-27

## Origin

> **Plan**: The Grid Project (`a8be2eda5241`) — base branch `grid`
> **Linear Issue**: `SHL-106` — *GR1c · Upgrade Grid workspace store to embedded SQLite (WAL + FULL) for transactional accuracy*
> **URL**: https://linear.app/shllai/issue/SHL-106/gr1c-upgrade-grid-workspace-store-to-embedded-sqlite-wal-full-for
>
> Replace the multi-file plain-JSON persistence backend introduced in `SHL-98` (`GR1b`, PR #1553) with a single local embedded SQLite database (`modernc.org/sqlite`, zero CGo) behind the same Go store interface so workspace, host index, idempotency, and closed-tab mutations commit atomically in one ACID transaction. Runs in parallel with `SHL-100` (`GR3`) and lands before `SHL-101` (`GR4`) qualification.

Initiated as a one-shot issue intake for `SHL-106` following `SHL-98` (`261227-ccfm-grid-workspace-store-legacy-bridge`).

## Why

1. **Multi-file crash inconsistency in `SHL-98`:** The plain-file JSON backend splits durable state across four separate files/directories (`grid/host.json`, `grid/workspaces/<ws_id>.json`, `grid/idempotency/<id>.json`, and `grid/closed/<ws_id>/<nanos>.json`). Even with `fsatomic.WriteFileSync` and per-file `flock`, mutations that touch more than one file cannot commit atomically:
   - `CreateWorkspace`, `DeleteWorkspace`, and `MutateWorkspaceWithHost` write `<ws_id>.json`, `idempotency/*.json`, and `host.json` as separate `os.Rename()` calls — a crash between renames can leave an orphaned workspace file, a recorded `op_id` without its workspace mutation (causing false idempotent replays), or a diverged host slug index.
   - `CloseTab` (`CloseTerminate`), `CloseSurface` (`CloseTerminate`), and `ReopenClosed` in `service.go` execute `MutateWorkspace` first and then call `PushClosed` or `DeleteClosed` outside the mutation — a crash between them loses the undo-close record or leaves a stale closed entry.
   - Atomic cross-workspace moves require mutating two workspace documents simultaneously without lock-order deadlocks or split-brain partial writes.
2. **Consequence of not upgrading:** Under concurrent UI/API/CLI/operator writes (`SHL-100` GR3 and `SHL-101` GR4 qualification at 1–256 live streams), crash-between-files races and multi-file lock coordination undermine transactional accuracy and complicate cross-workspace operations.
3. **Why embedded SQLite (`modernc.org/sqlite`, WAL + `synchronous=FULL`):**
   - Pure Go / zero CGo preserves HexoKit's existing cross-compilation and single-binary release pipeline (`CGO_ENABLED=0`).
   - Single local file (`$XDG_STATE_HOME/hexokit/grid/state.db`) requires no database server, no ORM, and no external migration framework — preserving Constitution Principle II's disposable-daemon and zero-server invariants.
   - SQLite WAL + `synchronous=FULL` delivers strict single-transaction ACID durability across `host`, `workspaces`, `idempotency`, and `closed`, storage-layer `PRIMARY KEY`/`UNIQUE`/`FOREIGN KEY` enforcement, and multi-reader / single-writer concurrency (`busy_timeout=5000`) across `xk serve` and concurrent `xk` CLI invocations.
   - Keeping `agent-state/<mux_id>/<terminal_id>.json` as sharded per-terminal sidecar files and keeping `/ws/grid/terminals` + `internal/hexomux` completely free of DB calls ensures 256 concurrent agent hooks and terminal I/O never contend on the SQLite writer lock.

## What Changes

### 1. Constitution II Amendment & Code Quality Alignment

- **`fab/project/constitution.md`** (Principle II — *Disposable Daemon*, Governance version `3.4.0` → `3.5.0`, `Last Amended: 2026-12-27`):
  - Add a crisp, narrow clarification to the plain-files sentence:
    > HexoKit SHALL NOT introduce a database server, ORM, or migration framework. Durable state the daemon owns lives as plain files, with one narrow carve-out: a single local embedded SQLite file (`$XDG_STATE_HOME/hexokit/grid/state.db`, pure Go / zero CGo, WAL + `synchronous=FULL`) for transactional Grid workspace metadata (`host`, `workspaces`, `idempotency`, `closed`).
  - Keep all other Principle II invariants unchanged: durable before acknowledged, external writes win, killable at any instant, no database server/ORM/migration framework, and legacy `snapshots/` / tmux / `agent-state/` sidecars remain plain files.
- **`fab/project/code-quality.md`**:
  - Update the `Database/ORM/migration imports` anti-pattern bullet to note the narrow Constitution II carve-out permitting `modernc.org/sqlite` exclusively inside `internal/gridstore` (still banning database servers, ORMs, and migration frameworks).

### 2. Pure-Go Embedded SQLite Dependency & Connection Configuration

- **`app/backend/go.mod` / `go.sum`**:
  - Add `modernc.org/sqlite` (pure Go, zero CGo, registered as `database/sql` driver `"sqlite"`).
- **Database file & permissions (`app/backend/internal/gridstore/`)**:
  - Single SQLite database file at `<dir>/state.db` (default `$XDG_STATE_HOME/hexokit/grid/state.db` via `apphome.GridDir()`).
  - Parent directory created with `0o700`; database file permissions tightened to `0o600` on creation.
  - Expose `func (s *Store) DBPath() string` returning `filepath.Join(s.dir, "state.db")`, while keeping `Dir() string`, `NewStore(dir string) *Store`, `OpenDefaultStore() (*Store, error)`, and `EnsureDirs() error` unchanged.
- **Connection PRAGMAs & pool discipline**:
  - Configure PRAGMAs via DSN parameters (so every connection opened by `database/sql` applies per-connection pragmas) and verify on bootstrap:
    ```sql
    PRAGMA journal_mode=WAL;
    PRAGMA synchronous=FULL;
    PRAGMA foreign_keys=ON;
    PRAGMA busy_timeout=5000;
    PRAGMA wal_autocheckpoint=1000;
    ```
  - Use `SetMaxOpenConns(1)` on the `*sql.DB` writer pool (or serialize in-process writes cleanly) combined with `BEGIN IMMEDIATE` for every write transaction so concurrent goroutines and external CLI processes (`xk`) queue deterministically under `busy_timeout=5000` without SQLite read-to-write lock-upgrade `SQLITE_BUSY` errors.
  - Open lazily inside `ensureOpen()` (guarded by `sync.Mutex`) so `NewStore(dir string) *Store` remains error-free for all existing callers.
  - Provide `func (s *Store) Close() error` (and `func (sv *Service) Close() error` + `api.Server.CloseGridService() error`) wired into `cmd/xk/serve.go` graceful shutdown to run a bounded `PRAGMA wal_checkpoint(TRUNCATE)` and close `*sql.DB`.
  - **Bounded WAL checkpointing off the terminal hot path**: rely on `PRAGMA wal_autocheckpoint=1000` (~4 MB WAL cap) plus a bounded periodic `PRAGMA wal_checkpoint(PASSIVE)` triggered off the terminal hot path (e.g., after every N committed store writes or on `Close()`) — never on `/ws/grid/terminals` or `internal/hexomux`.

### 3. Unified Relational Schema (`state.db`)

Bootstrapped idempotently with plain `CREATE TABLE IF NOT EXISTS` statements inside `ensureOpen()` (no ORM, no migration framework):

```sql
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS host (
    id                   INTEGER PRIMARY KEY CHECK (id = 1),
    schema_version       INTEGER NOT NULL DEFAULT 1,
    rev                  INTEGER NOT NULL DEFAULT 0 CHECK (rev >= 0),
    updated_at           TEXT    NOT NULL,
    workspace_order_json TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS workspaces (
    id             TEXT    PRIMARY KEY,
    slug           TEXT    NOT NULL UNIQUE,
    name           TEXT    NOT NULL,
    mux_id         TEXT    NOT NULL,
    schema_version INTEGER NOT NULL DEFAULT 1,
    rev            INTEGER NOT NULL CHECK (rev >= 0),
    updated_at     TEXT    NOT NULL,
    doc_json       TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS idempotency (
    seq          INTEGER PRIMARY KEY AUTOINCREMENT,
    scope        TEXT    NOT NULL,
    workspace_id TEXT    REFERENCES workspaces(id) ON DELETE CASCADE,
    op_id        TEXT    NOT NULL,
    digest       TEXT    NOT NULL,
    rev          INTEGER NOT NULL,
    result_json  TEXT    NOT NULL,
    created_at   TEXT    NOT NULL,
    UNIQUE (scope, op_id),
    CHECK ((scope = 'host' AND workspace_id IS NULL) OR (scope = workspace_id))
);
CREATE INDEX IF NOT EXISTS idx_idempotency_scope_seq
    ON idempotency(scope, seq DESC);

CREATE TABLE IF NOT EXISTS closed (
    workspace_id TEXT    NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    id           TEXT    NOT NULL,
    closed_at_ns INTEGER NOT NULL,
    kind         TEXT    NOT NULL CHECK (kind IN ('tab', 'surface')),
    entry_json   TEXT    NOT NULL,
    PRIMARY KEY (workspace_id, id)
);
CREATE INDEX IF NOT EXISTS idx_closed_ws_time
    ON closed(workspace_id, closed_at_ns DESC);
```

- **Storage-layer constraints**:
  - `workspaces.id` (`PRIMARY KEY`) and `workspaces.slug` (`UNIQUE`) enforce workspace ID and host-wide slug uniqueness in SQLite; constraint violations map cleanly to `ErrDuplicateSlug`.
  - `idempotency (scope, op_id)` (`UNIQUE`) enforces operation-ID uniqueness per scope (`'host'` or `ws_id`); `workspace_id REFERENCES workspaces(id) ON DELETE CASCADE` removes workspace idempotency rows automatically when a workspace is deleted.
  - `closed (workspace_id, id)` (`PRIMARY KEY`) with `workspace_id REFERENCES workspaces(id) ON DELETE CASCADE` enforces closed-entry uniqueness and cascades cleanup on workspace deletion.
  - Revision CAS is enforced both in-tx against the freshly read row AND in the SQL `UPDATE ... WHERE id = ? AND rev = ?` statement (verifying `RowsAffected() == 1`).

### 4. Single-Transaction ACID Store & Service Operations

All multi-table mutations execute inside a single `BEGIN IMMEDIATE ... COMMIT` SQLite transaction (with `defer tx.Rollback()`):

- **`ReadHost() (HostDoc, error)`**: queries `host` + `workspaces` summaries directly from `state.db` (fresh read on every call, no authoritative in-memory cache so external writes win). Missing `host` row (empty fresh DB) returns valid rev-0 empty `HostDoc`. Validates via `ValidateHost`; corrupt DB or invalid JSON/invariants return `*CorruptError{Path: s.DBPath(), Err: err}`.
- **`ReadWorkspace(wsID string) (WorkspaceDoc, error)`**: validates `wsID`, queries `workspaces.doc_json` directly from `state.db`, returns `ErrNotFound` when absent, validates via `ValidateWorkspace`, and maps corrupt DB/JSON/invariants to `*CorruptError{Path: s.DBPath(), Err: err}`.
- **`ListWorkspaceIDs()` / `ResolveWorkspaceID(wsIDOrSlug)`**: query `workspaces` directly (`ORDER BY id` / `WHERE slug = ?`).
- **`MutateHost(expectedRev, op, fn)`**: inside one tx — check `idempotency` for `scope = 'host'` before CAS (replay matching digest, `*IdempotencyConflictError` on mismatch), check `expectedRev == current.Rev` (`*RevConflictError` with `CurrentHost` on mismatch), run `fn`, validate `HostDoc`, `UPDATE host ... WHERE id = 1 AND rev = ?`, insert + prune `idempotency` to `IdempotencyRingCap = 128`, `COMMIT`.
- **`CreateWorkspace(doc, expectedHostRev, op)`**: inside one tx — check host `idempotency`, check `expectedHostRev == host.Rev`, check/enforce `slug` uniqueness (`ErrDuplicateSlug`), `INSERT INTO workspaces`, `UPDATE host` (`workspace_order_json`, `rev + 1`), insert + prune host `idempotency`, `COMMIT`.
- **`DeleteWorkspace(wsID, expectedHostRev, force, op)`**: inside one tx — check host `idempotency`, check `expectedHostRev == host.Rev`, load workspace to enforce `Protected && !force -> ErrProtected`, `DELETE FROM workspaces WHERE id = ?` (cascading `idempotency` and `closed`), `UPDATE host`, insert + prune host `idempotency`, `COMMIT`.
- **`MutateWorkspace` / `MutateWorkspaceWithHost`**: inside one tx — check workspace `idempotency`, check `expectedRev == current.Rev`, run `fn`, validate `WorkspaceDoc`, enforce `summaryChanged && !withHost -> ErrValidation`, `UPDATE workspaces ... WHERE id = ? AND rev = ?` (mapping `UNIQUE(slug)` to `ErrDuplicateSlug`), if `withHost && summaryChanged` also `UPDATE host` (`rev + 1`), insert + prune workspace `idempotency` to `128`, `COMMIT`.
- **Single-tx workspace + closed + idempotency commits** (closing the `SHL-98` crash window):
  - Extend `Store` with transactional closed-entry support used by `Service`:
    - `MutateWorkspaceWithClosed(wsID string, expectedRev int64, op OpSpec, deleteClosedID string, fn func(*WorkspaceDoc) ([]byte, *ClosedEntry, error)) (WorkspaceDoc, []byte, *ClosedEntry, bool, error)` (or equivalent `WorkspaceTxOpts` hook):
      - `Service.CloseTab` (`CloseTerminate`) and `Service.CloseSurface` (`CloseTerminate`) return the `*ClosedEntry` from `fn` so `workspaces`, `idempotency`, and `closed` (insert + oldest-first prune to `ClosedRingCap = 10`) commit in **one** SQLite transaction.
      - `Service.ReopenClosed` passes `deleteClosedID = closedID` so `workspaces`, `idempotency`, and `DELETE FROM closed WHERE workspace_id = ? AND id = ?` commit in **one** SQLite transaction.
  - Keep standalone `PushClosed`, `ListClosed`, `LoadClosed`, and `DeleteClosed` methods on `*Store` backed by the `closed` table (preserving full API compatibility; `PushClosed` validates workspace existence / handles standalone calls cleanly — note: check `TestClosedUndoRingCapAndOrder` in `store_test.go` which calls `PushClosed(wsID, ...)` without first calling `CreateWorkspace`; either create the workspace in that test or ensure FK enforcement is respected cleanly!).
    - *Important detail for apply*: In `store_test.go` line 154, `TestClosedUndoRingCapAndOrder` currently calls `store.PushClosed(wsID, ...)` on an empty store without creating `wsID` first. With `PRAGMA foreign_keys=ON` and `closed.workspace_id REFERENCES workspaces(id) ON DELETE CASCADE`, that test should create the workspace first so the storage-layer FK constraint is genuinely enforced rather than weakened!
- **Atomic cross-workspace mutation primitive**:
  - Add `MutateTwoWorkspaces(srcID, dstID string, expectedSrcRev, expectedDstRev int64, op OpSpec, fn func(src, dst *WorkspaceDoc) ([]byte, error)) (WorkspaceDoc, WorkspaceDoc, []byte, bool, error)` on `*Store` so cross-workspace surface/resource moves commit both `workspaces` rows and `idempotency` inside a single ACID SQLite transaction (ordered deterministically by ID, validating both docs and checking both `expected_rev` CAS guards before committing).
- **Pre-spawn idempotency lookup helper**:
  - Add `CheckOpReplay(scope string, op OpSpec) ([]byte, bool, error)` on `*Store` so `Service` (`CreateTab`, `AddSurface`, `RespawnResource`, `ReopenClosed`) checks SQLite `idempotency` before spawning `hexomuxd` PTYs instead of reading `idempotency/<ws_id>.json`.

### 5. Automatic One-Time Legacy Plain-JSON Import & Safe Rollback

- On first open when `<dir>/state.db` does **not** exist:
  - Inspect `<dir>` for legacy `SHL-98` plain-JSON artifacts: `host.json`, `workspaces/*.json`, `idempotency/*.json`, and `closed/<ws_id>/*.json`.
  - If any legacy JSON file exists:
    1. Parse and validate `host.json` (if present) and every `workspaces/<ws_id>.json`. If any authoritative legacy JSON file (`host.json` or `workspaces/<ws_id>.json`) is corrupt, abort before committing `state.db` (removing any half-initialized `state.db` temp/file) and return `*CorruptError{Path: badFile, Err: err}` — never mutating or deleting legacy files.
    2. If `workspaces/*.json` exist without `host.json`, synthesize `HostDoc` from the sorted valid workspaces so nothing is lost.
    3. Load legacy `idempotency/{host,<ws_id>}.json` (tolerantly skipping corrupt ring files, matching `SHL-98`) and `closed/<ws_id>/<nanos>.json` (preserving IDs, timestamps, newest `ClosedRingCap` entries).
    4. Populate `host`, `workspaces`, `idempotency`, and `closed` in **one** SQLite transaction and commit `state.db`.
    5. Leave legacy JSON files untouched on disk for safe rollback; once `state.db` exists, all subsequent opens use `state.db` exclusively and never re-import.
- Keep `$XDG_STATE_HOME/hexokit/snapshots/`, `$XDG_STATE_HOME/hexokit/mux/`, `$XDG_STATE_HOME/hexokit/agent-state/`, and live `tmux` servers completely untouched.

### 6. Corrupt DB Protection & Partial WAL Recovery

- If `state.db` exists on disk and cannot be opened/queried as a valid SQLite database (`SQLITE_NOTADB`, `SQLITE_CORRUPT`, header garbage) or any row's `doc_json` / `workspace_order_json` fails JSON decoding or `ValidateHost` / `ValidateWorkspace`:
  - Return `*CorruptError{Path: s.DBPath(), Err: err}`.
  - **Never** unlink, recreate, or overwrite `state.db`.
  - `ReconcileHost` and `ReconcileWorkspace` continue surfacing `StoreCorrupt` honestly via `*CorruptError`.
- If `state.db-wal` has a partial/truncated uncommitted trailing frame (simulated crash mid-write), SQLite's WAL recovery discards the incomplete frame on open and serves the last committed ACID state cleanly.

### 7. Sharded Sidecars & Hot-Path Isolation

- `app/backend/internal/gridstore/agentstate.go` (`$XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json`) stays untouched as sharded per-terminal files — 256 concurrent agent hooks never touch `state.db`.
- Terminal relay hot path (`/ws/grid/terminals`, `app/backend/internal/hexomux/*`) stays 100% free of `gridstore` and `database/sql` / SQLite calls.

### 8. Tests & Verification

- All existing `SHL-98` tests pass against the SQLite backend (`just lint`, `just test-backend`, `just test-backend-race`):
  - `app/backend/api/grid_store_test.go` (unchanged HTTP API contract)
  - `app/backend/api/gig_presets_test.go`
  - `app/backend/cmd/xk/{grid_test,tab_url_test,gig_context_grid_test,agent_hook_grid_test}.go`
  - `app/backend/internal/autopilot/grid_spawn_test.go`
  - `app/backend/internal/riff/grid_test.go`
  - `app/backend/internal/gridstore/*_test.go` (adapting the two white-box plain-file-path injections in `store_test.go` and `integration_test.go` to target `state.db`, plus updating `TestClosedUndoRingCapAndOrder` to satisfy the `workspaces` FK).
- New SQLite-specific tests in `app/backend/internal/gridstore/`:
  1. **Multi-table ACID atomicity**: verify `CloseTab`/`CloseSurface` (`workspaces` + `idempotency` + `closed`), `ReopenClosed` (`workspaces` + `idempotency` + delete `closed`), `CreateWorkspace`/`DeleteWorkspace` (`host` + `workspaces` + cascade `idempotency`/`closed`), and `MutateTwoWorkspaces` (cross-workspace move) commit or roll back all tables atomically on validation/callback error.
  2. **Concurrent writer conflict & CAS rejection**: concurrent goroutines and multiple `*Store` instances against the same `state.db` racing on the same `expected_rev` and on duplicate slugs — exactly one commits, others get `*RevConflictError` / `ErrDuplicateSlug`, zero `SQLITE_BUSY` errors, `-race` clean.
  3. **Idempotent retry after simulated lost response**: committed `CreateWorkspace`, `MutateWorkspace`, `CloseTab`, and `ReopenClosed` retried with original stale `expected_rev` and same `op_id` + digest replay cleanly without duplicate side effects; mismatched digest returns `*IdempotencyConflictError`; ring bounds at `128`.
  4. **Corrupt DB & partial WAL recovery**:
     - Appending a partial/truncated WAL frame to `state.db-wal` recovers cleanly to the last committed transaction on fresh `NewStore(dir)` open.
     - Corrupting `state.db` bytes or corrupting `doc_json` returns `*CorruptError` without modifying `state.db`, and `ReconcileHost`/`ReconcileWorkspace` surface `StoreCorrupt`.
  5. **Automatic legacy plain-JSON import**: seed a directory with `SHL-98` `host.json`, `workspaces/*.json`, `idempotency/*.json`, and `closed/<ws_id>/*.json`, open `Store`, assert all records (revs, order, tabs, surfaces, resources, idempotency replay, closed undo ring) imported into `state.db`, assert legacy files untouched, assert second open does not re-import, and assert corrupt legacy `workspaces/*.json` aborts import with `*CorruptError`.
  6. **PRAGMA & WAL checkpoint verification + zero terminal hot-path impact**: verify `journal_mode=wal`, `synchronous=2` (`FULL`), `foreign_keys=1`, `busy_timeout=5000`, bounded WAL checkpointing on `Close()` / write threshold, and verify zero `gridstore`/`sqlite` dependency in `internal/hexomux` + relay latency smoke test within Constitution § Fast Feedback (`<= 5 min` target, `6 min` wall-clock cap).

## Affected Memory

- `hexokit/grid-store`: (modify) Replace the plain-file JSON persistence layout and flock/rename design decisions with the embedded SQLite (`state.db`, `modernc.org/sqlite`, WAL + `synchronous=FULL`, `foreign_keys=ON`, `busy_timeout=5000`) relational schema, single-transaction ACID commits across `host`/`workspaces`/`idempotency`/`closed`, atomic cross-workspace mutation primitive, legacy JSON auto-import on first open, WAL checkpointing & recovery semantics, and Constitution II carve-out while documenting unchanged `agent-state/` sidecars and terminal hot-path isolation.

## Impact

- **Governance / Project Docs**:
  - `fab/project/constitution.md` (Principle II narrow carve-out + Governance version `3.5.0`)
  - `fab/project/code-quality.md` (anti-pattern bullet updated to match Constitution II carve-out)
- **Go Dependencies**:
  - `app/backend/go.mod`, `app/backend/go.sum` (`modernc.org/sqlite`, zero CGo)
- **Backend Store & Service (`app/backend/internal/gridstore/`)**:
  - `store.go`, `idempotency.go`, `closed.go`, `service.go`, plus new `sqlite.go` / `import_legacy.go` (exact file split decided in plan)
  - `store_test.go`, `integration_test.go`, plus new `sqlite_test.go`
  - Unchanged: `agentstate.go`, `daemon.go`, `id.go`, `layout.go`, `types.go`, `schema.go`, `validate.go`, `resolve.go`, `presets.go`, `operator_bridge.go`, `import_tmux.go`, `reconcile.go` (minor doc comment updates only if referencing `host.json`)
- **Daemon Shutdown & HTTP API**:
  - `app/backend/api/grid_store.go` (add `CloseGridService()` helper; HTTP routes and JSON contracts unchanged — zero impact on `SHL-100` GR3)
  - `app/backend/cmd/xk/serve.go` (call `apiServer.CloseGridService()` during graceful shutdown)
- **Unchanged / Untouched**:
  - `app/backend/internal/hexomux/*` and `/ws/grid/terminals` (terminal hot path)
  - `app/backend/internal/snapshot/*` and `$XDG_STATE_HOME/hexokit/snapshots/`
  - All legacy tmux routes, `/ws/terminals`, and `agent-state/<mux_id>/<terminal_id>.json` sidecars

## Open Questions

None — all architectural, schema, compatibility, and acceptance requirements are explicitly specified in `SHL-106` and grounded in `SHL-98`'s existing `internal/gridstore` contracts.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Amend Constitution II (`3.4.0` → `3.5.0`) and `code-quality.md` with a narrow carve-out for `$XDG_STATE_HOME/hexokit/grid/state.db` | Explicitly required by SHL-106 Scope; no database server, ORM, or migration framework permitted | S:95 R:90 A:95 D:95 |
| 2 | Certain | Use `modernc.org/sqlite` (zero CGo) with `WAL`, `synchronous=FULL`, `foreign_keys=ON`, `busy_timeout=5000` | Explicitly required by SHL-106 Scope; preserves `CGO_ENABLED=0` builds | S:100 R:85 A:95 D:95 |
| 3 | Certain | Store `host`, `workspaces` (indexed columns + `doc_json`), `idempotency` (bounded 128), and `closed` (bounded 10) in `state.db` with PK/UNIQUE/FK constraints | Explicitly specified by SHL-106 Scope ("workspaces (revisioned state + layout JSON)") and matches SHL-98 schema without ORM | S:95 R:75 A:95 D:90 |
| 4 | Certain | Keep `NewStore(dir string) *Store` non-erroring via lazy `ensureOpen()` and add `Close() error` for clean shutdown | Preserves SHL-98 Go store interface across all 15+ callers and `SHL-100` (GR3) without breaking changes | S:90 R:80 A:90 D:85 |
| 5 | Certain | Keep `agent-state/<mux_id>/<terminal_id>.json` as sharded files and keep terminal relay hot path free of SQLite calls | Explicitly required by SHL-106 Scope to prevent lock contention at 256 concurrent streams | S:100 R:85 A:100 D:100 |
| 6 | Confident | Leave legacy `grid/{host.json,workspaces/*.json,...}` files untouched after one-time auto-import into `state.db` | Makes rollback atomic (delete `state.db` to revert) and avoids destructive migration; `state.db` existence gates import | S:70 R:85 A:80 D:70 |
| 7 | Confident | Bound WAL growth via `PRAGMA wal_autocheckpoint=1000` plus periodic `PASSIVE` checkpoint off hot path and `TRUNCATE` on `Close()` | Satisfies "bounded WAL checkpointing off the terminal hot path" using standard SQLite WAL defaults; easily tuned | S:70 R:85 A:80 D:70 |
| 8 | Confident | Add `Store.MutateTwoWorkspaces` (in addition to single-tx `MutateWorkspaceWithClosed`) for atomic cross-workspace moves | Satisfies SHL-106 cross-workspace atomicity requirement at the storage layer without altering SHL-98 HTTP endpoints | S:75 R:85 A:80 D:70 |
| 9 | Certain | Update white-box plain-file-path test helpers in `store_test.go`/`integration_test.go` to inject external writes and corruption against `state.db` and create parent workspace for FK-enforced `PushClosed` test | Preserves all black-box store/HTTP tests unchanged while genuinely testing SQLite FK, external-writes-win, and `CorruptError` invariants | S:80 R:90 A:90 D:80 |

9 assumptions (6 certain, 3 confident, 0 tentative, 0 unresolved).
