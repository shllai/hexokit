# Plan: Upgrade Grid Workspace Store to Embedded SQLite (WAL + FULL)

**Change**: 261227-lty5-grid-store-embedded-sqlite
**Intake**: `intake.md`

## Requirements

### Governance: Constitution II & Code Quality

#### R1: Narrow Embedded SQLite Carve-Out
`fab/project/constitution.md` Principle II (*Disposable Daemon*) SHALL be amended (`Version: 3.5.0`, `Last Amended: 2026-12-27`) to permit a single local embedded SQLite file (`$XDG_STATE_HOME/hexokit/grid/state.db`, pure Go / zero CGo, WAL + `synchronous=FULL`) for transactional Grid workspace metadata (`host`, `workspaces`, `idempotency`, `closed`), while continuing to prohibit database servers, ORMs, and migration frameworks. `fab/project/code-quality.md` SHALL align its database anti-pattern bullet with this narrow carve-out for `internal/gridstore`.

- **GIVEN** `fab/project/constitution.md` and `fab/project/code-quality.md`
- **WHEN** reviewed against Principle II and project anti-patterns
- **THEN** the single local embedded SQLite file at `$XDG_STATE_HOME/hexokit/grid/state.db` is explicitly permitted for `internal/gridstore`
- **AND** database servers, ORMs, and migration frameworks remain explicitly prohibited.

### Backend Storage: Embedded SQLite Engine (`internal/gridstore`)

#### R2: Pure-Go SQLite Backend, PRAGMAs & Bounded WAL Checkpointing
`app/backend/internal/gridstore` SHALL use `modernc.org/sqlite` (zero CGo, `database/sql` driver `"sqlite"`) backed by `<dir>/state.db` (default `$XDG_STATE_HOME/hexokit/grid/state.db`, parent dir `0o700`, DB file `0o600`). Every opened SQLite connection SHALL enforce `PRAGMA journal_mode=WAL;`, `PRAGMA synchronous=FULL;`, `PRAGMA foreign_keys=ON;`, `PRAGMA busy_timeout=5000;`, and `PRAGMA wal_autocheckpoint=1000;`. WAL growth SHALL be bounded off the terminal hot path via autocheckpoint plus periodic `PRAGMA wal_checkpoint(PASSIVE)` on write count thresholds and `PRAGMA wal_checkpoint(TRUNCATE)` on `Store.Close()`.

- **GIVEN** a newly opened `gridstore.Store` built with `CGO_ENABLED=0`
- **WHEN** the first read or write opens `<dir>/state.db`
- **THEN** `journal_mode` is `wal`, `synchronous` is `2` (`FULL`), `foreign_keys` is `1`, `busy_timeout` is `5000`, and `wal_autocheckpoint` is `1000`
- **AND WHEN** `Store.Close()` is called, **THEN** pending WAL frames are checkpointed (`TRUNCATE`) and `*sql.DB` is closed cleanly.

#### R3: Unified Relational Schema & Storage-Layer Constraints
`state.db` SHALL bootstrap idempotently with plain `CREATE TABLE IF NOT EXISTS` DDL (no ORM, no migration framework) defining five tables: `meta`, `host` (singleton `CHECK (id = 1)`, `rev >= 0`), `workspaces` (`id PRIMARY KEY`, `slug NOT NULL UNIQUE`, `name`, `mux_id`, `schema_version`, `rev >= 0`, `updated_at`, `doc_json`), `idempotency` (`seq INTEGER PRIMARY KEY AUTOINCREMENT`, `scope`, nullable `workspace_id REFERENCES workspaces(id) ON DELETE CASCADE`, `op_id`, `digest`, `rev`, `result_json`, `created_at`, `UNIQUE (scope, op_id)`, scope/FK `CHECK`), and `closed` (`workspace_id REFERENCES workspaces(id) ON DELETE CASCADE`, `id`, `closed_at_ns`, `kind CHECK (kind IN ('tab', 'surface'))`, `entry_json`, `PRIMARY KEY (workspace_id, id)`). All revision updates SHALL enforce CAS at the SQL statement level (`WHERE id = ? AND rev = ?` with `RowsAffected() == 1`).

- **GIVEN** a `state.db` initialized by `gridstore.Store`
- **WHEN** a mutation attempts to insert a duplicate workspace `slug`, duplicate `(scope, op_id)`, orphan `closed` row, or update a row with a stale `rev`
- **THEN** SQLite constraints and CAS `WHERE ... AND rev = ?` checks reject the write and map cleanly to `ErrDuplicateSlug`, `*IdempotencyConflictError`, foreign-key error, or `*RevConflictError`
- **AND WHEN** a workspace is deleted, **THEN** its workspace-scoped `idempotency` and `closed` rows are removed atomically via `ON DELETE CASCADE`.

#### R4: Single-Transaction ACID Mutations & Cross-Workspace Atomicity
All store mutations SHALL execute inside a single `BEGIN IMMEDIATE ... COMMIT` SQLite transaction (with rollback on any error):
- `CreateWorkspace` and `DeleteWorkspace` SHALL commit `workspaces`, `host`, and host `idempotency` (plus cascaded cleanup on delete) atomically.
- `MutateHost`, `MutateWorkspace`, and `MutateWorkspaceWithHost` SHALL check `idempotency` before CAS `expected_rev`, validate invariants, commit table updates and bounded 128-entry `idempotency` pruning in one transaction.
- `MutateWorkspaceWithClosed` SHALL allow `Service.CloseTab` (`CloseTerminate`), `Service.CloseSurface` (`CloseTerminate`), and `Service.ReopenClosed` to commit `workspaces`, `idempotency`, and `closed` insert+prune (cap 10) or delete inside **one** SQLite transaction.
- `MutateTwoWorkspaces` SHALL allow atomic cross-workspace mutations updating two `workspaces` rows (checking both `expected_rev` CAS values and validating both documents) plus `idempotency` in **one** SQLite transaction.
- `CheckOpReplay(scope string, op OpSpec)` SHALL query SQLite `idempotency` for pre-spawn replay detection in `Service`.

- **GIVEN** a workspace with a live tab or surface and an `op_id`
- **WHEN** `CloseTab` (`CloseTerminate`) or `ReopenClosed` executes
- **THEN** the `workspaces` update, `idempotency` entry, and `closed` push/delete commit together in one SQLite transaction — if the mutation fails or rolls back, none of `workspaces`, `idempotency`, or `closed` changes
- **AND WHEN** a committed `op_id` is retried with its original stale `expected_rev` and identical digest, **THEN** the stored result replays without re-running the mutation or spawning duplicate terminals (and a different digest returns `*IdempotencyConflictError`)
- **AND WHEN** `MutateTwoWorkspaces` moves a surface/resource between two workspaces, **THEN** either both workspaces and `idempotency` commit atomically or neither changes.

#### R5: Automatic One-Time Legacy Plain-JSON Import & Safe Rollback
On first open when `<dir>/state.db` does not exist, `Store` SHALL inspect `<dir>` for legacy `SHL-98` plain-JSON files (`host.json`, `workspaces/*.json`, `idempotency/*.json`, `closed/<ws_id>/*.json`). If any exist, `Store` SHALL import all valid records into `state.db` inside a single atomic transaction, preserving `rev`, `workspace_order`, workspace documents, idempotency entries (capped at 128), and closed entries (capped at 10). Corrupt authoritative legacy JSON (`host.json` or `workspaces/*.json`) SHALL abort import with `*CorruptError` without leaving a partial `state.db` or modifying legacy files. Legacy JSON files SHALL remain untouched on disk for safe rollback; once `state.db` exists, subsequent opens SHALL read `state.db` exclusively and never re-import. `snapshots/` and live `tmux` SHALL remain untouched.

- **GIVEN** a grid directory containing legacy `SHL-98` `host.json`, `workspaces/*.json`, `idempotency/*.json`, and `closed/<ws_id>/*.json` with no `state.db`
- **WHEN** `Store` is opened and queried for the first time
- **THEN** `state.db` is created and contains the exact host rev/order, workspaces, idempotency entries, and closed entries
- **AND** the legacy JSON files remain unmodified on disk
- **AND** subsequent opens read `state.db` without re-importing even if legacy files remain present.

#### R6: Corrupt DB Protection, Partial WAL Recovery & External-Writes-Win
Every read and mutation SHALL query `state.db` directly (zero authoritative in-memory document cache) so external writers (concurrent `Store` instances or `xk` CLI invocations) win immediately. Corrupt `state.db` files (`SQLITE_NOTADB`, `SQLITE_CORRUPT`, invalid `doc_json`/`workspace_order_json`, or failed `ValidateHost`/`ValidateWorkspace`) SHALL return `*CorruptError{Path: s.DBPath(), Err: err}` and SHALL NEVER delete, truncate, or overwrite `state.db`; `ReconcileHost` and `ReconcileWorkspace` SHALL surface `StoreCorrupt`. Partial/truncated uncommitted trailing WAL frames in `state.db-wal` SHALL recover cleanly to the last committed transaction on open.

- **GIVEN** a `state.db` with committed workspaces
- **WHEN** an uncommitted partial/truncated frame is appended to `state.db-wal` and a fresh `Store` opens `state.db`
- **THEN** SQLite WAL recovery discards the incomplete frame and all committed workspaces read back intact
- **AND WHEN** `state.db` is overwritten with corrupt non-SQLite bytes (or a row's `doc_json` is corrupted), **THEN** `ReadWorkspace`/`ReadHost`/`MutateWorkspace` return `*CorruptError` without altering `state.db`, and `ReconcileHost`/`ReconcileWorkspace` report `StoreCorrupt`.

### Compatibility, Lifecycle & Isolation

#### R7: Interface Preservation, HTTP Parity & Daemon Shutdown Wiring
All `SHL-98` exported types, sentinel errors, constants, Go `Store` method signatures (`NewStore`, `OpenDefaultStore`, `Dir`, `EnsureDirs`, `ReadHost`, `ReadWorkspace`, `ListWorkspaceIDs`, `ResolveWorkspaceID`, `MutateHost`, `MutateWorkspace`, `MutateWorkspaceWithHost`, `CreateWorkspace`, `DeleteWorkspace`, `PushClosed`, `ListClosed`, `LoadClosed`, `DeleteClosed`), and `/api/grid/*` HTTP routes/status codes SHALL remain backwards-compatible so `SHL-100` (`GR3`) and existing callers (`api`, `cmd/xk`, `internal/autopilot`, `internal/riff`) require zero API changes. `Service.Close()` and `api.Server.CloseGridService()` SHALL be wired into `app/backend/cmd/xk/serve.go` graceful shutdown.

- **GIVEN** all existing `SHL-98` callers (`api/grid_store_test.go`, `api/gig_presets_test.go`, `cmd/xk/*_test.go`, `internal/autopilot/grid_spawn_test.go`, `internal/riff/grid_test.go`)
- **WHEN** run against the SQLite-backed `gridstore.Store`
- **THEN** every test compiles and passes with zero HTTP or Go interface breakage
- **AND** `xk serve` cleanly closes/checkpoints `state.db` on shutdown.

#### R8: Sharded `agent-state/` Sidecars & Terminal Hot-Path Isolation
`$XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json` (`app/backend/internal/gridstore/agentstate.go`) SHALL remain sharded per-terminal plain JSON files untouched by SQLite. The terminal relay hot path (`app/backend/internal/hexomux/*` and `/ws/grid/terminals`) SHALL remain 100% free of `gridstore` and `sqlite` imports or calls, ensuring zero impact on terminal relay latency. Full backend + race verification SHALL complete within Constitution § Fast Feedback (`<= 5 min` target, `6 min` wall-clock cap).

- **GIVEN** the compiled backend packages `internal/hexomux` and the `/ws/grid/terminals` relay path
- **WHEN** package imports and runtime paths are checked and backend + race tests run
- **THEN** neither `internal/hexomux` nor the terminal relay loop imports `gridstore` or `sqlite`
- **AND** `agent-state/<mux_id>/<terminal_id>.json` reads/writes bypass SQLite completely.

### Non-Goals

- **No ORM or migration framework** — schema uses idempotent `CREATE TABLE IF NOT EXISTS` DDL only (Constitution II).
- **No HTTP API route additions or schema breaking changes** — `/api/grid/*` stays identical for `SHL-100` (`GR3`).
- **No changes to legacy tmux stores, `snapshots/`, or `/ws/terminals`** — legacy surfaces remain completely untouched.
- **No moving `agent-state/` sidecars into SQLite** — sharded per-terminal JSON files avoid writer-lock contention at 256 concurrent streams.

### Design Decisions

#### Embedded Single-File SQLite (`modernc.org/sqlite`) with WAL + `synchronous=FULL`
**Decision**: Replace the multi-file plain-JSON persistence backend under `<state>/grid/` with a single local embedded SQLite file (`<state>/grid/state.db`) using pure-Go `modernc.org/sqlite` (zero CGo), `PRAGMA journal_mode=WAL`, `PRAGMA synchronous=FULL`, `PRAGMA foreign_keys=ON`, `PRAGMA busy_timeout=5000`, and `BEGIN IMMEDIATE` write transactions.
**Why**: Eliminates multi-file crash windows between `host.json`, `workspaces/<ws_id>.json`, `idempotency/*.json`, and `closed/<ws_id>/*.json`, enforces `PRIMARY KEY`/`UNIQUE`/`FOREIGN KEY` invariants at the storage layer, enables atomic cross-workspace mutations in one ACID transaction, and keeps `CGO_ENABLED=0` cross-compilation intact.
**Rejected**: Retaining multi-file `flock` + `os.Rename` (cannot commit host + workspace + idempotency + closed atomically on crash) or CGo `mattn/go-sqlite3` (breaks zero-CGo cross-compilation).
*Introduced by*: 261227-lty5-grid-store-embedded-sqlite

#### Hybrid Relational Index + JSON Document Column (`workspaces.doc_json`)
**Decision**: Store normalized relational keys (`id`, `slug`, `name`, `mux_id`, `rev`, `updated_at`, `scope`, `op_id`, `closed_at_ns`, `kind`) as indexed SQLite columns with `PRIMARY KEY`/`UNIQUE`/`FOREIGN KEY` constraints while keeping full layout/surface/resource subtrees serialized in `workspaces.doc_json` (and `host.workspace_order_json`, `closed.entry_json`).
**Why**: Delivers storage-layer uniqueness, cascading deletes, and SQL-level revision CAS without an ORM or a brittle 10-table normalized layout-tree schema that would complicate recursive `SplitNode`/`StackNode` tree updates.
**Rejected**: Fully normalized SQL tables for `tabs`/`stacks`/`splits`/`surfaces`/`resources` (heavy boilerplate for recursive split trees with zero query benefit at ~40–80 KB per workspace) or opaque single-blob KV table (loses `UNIQUE(slug)`, `UNIQUE(scope, op_id)`, and `ON DELETE CASCADE`).
*Introduced by*: 261227-lty5-grid-store-embedded-sqlite

#### Lazy `ensureOpen()` with Non-Destructive First-Open Legacy JSON Auto-Import
**Decision**: Keep `NewStore(dir string) *Store` non-erroring via lazy mutex-guarded `ensureOpen()`, which on first open when `state.db` is absent imports any existing `SHL-98` plain-JSON files in a single SQLite transaction while leaving legacy files untouched on disk.
**Why**: Preserves every existing Go caller signature unchanged for `SHL-100` (`GR3`), upgrades existing installs automatically with zero manual steps, and keeps rollback atomic (removing `state.db` restores pre-upgrade files).
**Rejected**: Changing `NewStore` to return `(*Store, error)` (breaks callers across `api`, `cmd/xk`, `autopilot`, `riff`) or deleting legacy JSON files immediately on import (destroys easy rollback).
*Introduced by*: 261227-lty5-grid-store-embedded-sqlite

### Deprecated Requirements

#### Multi-File Plain-JSON Grid Persistence (`host.json` + `workspaces/*.json` + `idempotency/*.json` + `closed/*/*.json` with Per-File `flock`)
**Reason**: Multi-file `os.Rename()` + `flock` cannot guarantee single-transaction ACID atomicity across host index, workspace doc, idempotency ring, and closed-tab undo ring, nor cleanly support atomic cross-workspace moves.
**Migration**: Replaced by `<dir>/state.db` (`modernc.org/sqlite`, WAL + `FULL`) with automatic one-time import of existing legacy plain-JSON files on first open.

## Tasks

### Phase 1: Setup

- [x] T001 Amend Constitution II (`fab/project/constitution.md`, Governance `3.4.0` → `3.5.0`, `Last Amended: 2026-12-27`) and update `fab/project/code-quality.md` anti-pattern bullet for the narrow embedded SQLite carve-out at `$XDG_STATE_HOME/hexokit/grid/state.db` <!-- R1 -->
- [x] T002 [P] Add pure-Go `modernc.org/sqlite` (zero CGo) to `app/backend/go.mod` and `app/backend/go.sum` <!-- R2 -->

### Phase 2: Core Implementation

- [x] T003 Implement SQLite connection bootstrap, DSN PRAGMAs (`WAL`, `FULL`, `foreign_keys=ON`, `busy_timeout=5000`, `wal_autocheckpoint=1000`), DDL schema (`meta`, `host`, `workspaces`, `idempotency`, `closed`), bounded off-hot-path WAL checkpointing, `DBPath()`, `Close()`, and `*CorruptError` classification in `app/backend/internal/gridstore/sqlite.go` <!-- R2 -->
- [x] T004 Implement automatic one-time legacy `SHL-98` plain-JSON import (`host.json`, `workspaces/*.json`, `idempotency/*.json`, `closed/<ws_id>/*.json`) on first open when `state.db` is absent in `app/backend/internal/gridstore/import_legacy.go` <!-- R5 -->
- [x] T005 Re-implement `app/backend/internal/gridstore/store.go`, `app/backend/internal/gridstore/idempotency.go`, and `app/backend/internal/gridstore/closed.go` over single-transaction `BEGIN IMMEDIATE` SQLite ACID operations (`ReadHost`, `ReadWorkspace`, `ListWorkspaceIDs`, `ResolveWorkspaceID`, `MutateHost`, `MutateWorkspace`, `MutateWorkspaceWithHost`, `MutateWorkspaceWithClosed`, `MutateTwoWorkspaces`, `CreateWorkspace`, `DeleteWorkspace`, `CheckOpReplay`, `PushClosed`, `ListClosed`, `LoadClosed`, `DeleteClosed`) <!-- R3 -->

### Phase 3: Integration & Edge Cases

- [x] T006 Update `app/backend/internal/gridstore/service.go` (`CloseTab`, `CloseSurface`, `ReopenClosed` single-tx closed mutations; `CheckOpReplay` pre-spawn checks; `Service.Close()`), `app/backend/api/grid_store.go` (`CloseGridService()`), and `app/backend/cmd/xk/serve.go` graceful shutdown wiring while keeping `agentstate.go` and `internal/hexomux` untouched <!-- R4 -->
- [x] T007 Adapt white-box plain-file test helpers in `app/backend/internal/gridstore/store_test.go` and `app/backend/internal/gridstore/integration_test.go` to inject external SQLite writes and corrupt `state.db`/row states against `state.db` and create the parent workspace for FK-enforced `PushClosed` testing <!-- R6 -->

### Phase 4: Verification & Polish

- [x] T008 Add comprehensive SQLite tests in `app/backend/internal/gridstore/sqlite_test.go` covering PRAGMAs, multi-table ACID atomicity & rollback (`host`/`workspaces`/`idempotency`/`closed` + `MutateTwoWorkspaces`), concurrent writer CAS/slug conflict races, idempotent retry after simulated lost response, partial/truncated WAL recovery & corrupt DB non-overwrite, legacy JSON auto-import & corrupt-legacy abort, bounded WAL checkpointing, and terminal hot-path import isolation <!-- R8 -->
- [x] T009 Run `just lint`, `just test-backend`, `just test-backend-race`, and `CGO_ENABLED=0` backend build verification to confirm all existing `SHL-98` and new SQLite tests pass cleanly within Fast Feedback limits <!-- R7 -->

## Execution Order

- T001 and T002 can run in parallel (Phase 1).
- T002 blocks T003, T004, T005.
- T003 blocks T004 and T005; T004 and T005 block T006 and T007.
- T006 and T007 block T008 and T009.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `fab/project/constitution.md` Principle II (`Version: 3.5.0`) and `fab/project/code-quality.md` document the narrow single-file embedded SQLite carve-out at `$XDG_STATE_HOME/hexokit/grid/state.db` while continuing to forbid database servers, ORMs, and migration frameworks
- [x] A-002 R2: `app/backend/go.mod` uses pure-Go `modernc.org/sqlite` (zero CGo, `CGO_ENABLED=0` build succeeds), opens `<dir>/state.db` (`0o700` dir / `0o600` file) with `journal_mode=WAL`, `synchronous=FULL`, `foreign_keys=ON`, `busy_timeout=5000`, and bounded WAL checkpointing off the terminal hot path
- [x] A-003 R3: `state.db` defines `meta`, `host`, `workspaces`, `idempotency`, and `closed` with `PRIMARY KEY`, `UNIQUE(slug)`, `UNIQUE(scope, op_id)`, `FOREIGN KEY ... ON DELETE CASCADE`, and SQL-level CAS `WHERE ... AND rev = ?`
- [x] A-004 R4: `CreateWorkspace`, `DeleteWorkspace`, `MutateHost`, `MutateWorkspace`, `MutateWorkspaceWithHost`, `CloseTab`/`CloseSurface`/`ReopenClosed` (`MutateWorkspaceWithClosed`), and `MutateTwoWorkspaces` each commit all touched tables in one ACID SQLite transaction
- [x] A-005 R5: First open on a legacy `SHL-98` JSON directory without `state.db` automatically imports `host.json`, `workspaces/*.json`, `idempotency/*.json`, and `closed/*/*.json` in one transaction without modifying legacy files, `snapshots/`, or live `tmux`, and subsequent opens never re-import
- [x] A-006 R7: All existing `SHL-98` Go `Store` interfaces and `/api/grid/*` HTTP contracts remain unchanged, and `cmd/xk/serve.go` cleanly closes `gridstore.Store` on graceful shutdown
- [x] A-007 R8: `agent-state/<mux_id>/<terminal_id>.json` remains sharded per-terminal JSON files, and `internal/hexomux` + `/ws/grid/terminals` remain 100% free of `gridstore` and `sqlite` imports/calls

### Behavioral Correctness

- [x] A-008 R4: `CloseTab` (`CloseTerminate`), `CloseSurface` (`CloseTerminate`), and `ReopenClosed` no longer split workspace mutation and closed-ring persistence across separate operations — failure rolls back workspace, idempotency, and closed tables together
- [x] A-009 R6: External writes to `state.db` from a separate `Store` instance or direct SQLite connection are observed immediately on the next read or CAS mutation without stale in-memory cache overwrite

### Removal Verification

- [x] A-010 R3: Multi-file `host.json.lock` / `<ws_id>.json.lock` flock-and-rename persistence and `idempotency/<id>.json` file-write paths are removed from active `Store` mutations (`store.go`, `idempotency.go`, `closed.go`), retaining only read-only legacy JSON parsing in `import_legacy.go`

### Scenario Coverage

- [x] A-011 R4: Tests prove multi-table ACID atomicity (workspace + idempotency + closed, host + workspace + cascade delete, and `MutateTwoWorkspaces` cross-workspace move) including rollback on fault
- [x] A-012 R4: Tests prove concurrent writer conflict and CAS rejection under `-race` with zero `SQLITE_BUSY` errors (exactly one winner, others receive `*RevConflictError` or `ErrDuplicateSlug`)
- [x] A-013 R4: Tests prove idempotent retry after simulated lost response (stale `expected_rev` + same `op_id` + matching digest replays cleanly; mismatched digest returns `*IdempotencyConflictError`; ring caps at `128`)
- [x] A-014 R6: Tests prove partial/truncated WAL frame recovery restores the last committed transaction cleanly on fresh open
- [x] A-015 R7: All existing `SHL-98` tests (`api/grid_store_test.go`, `api/gig_presets_test.go`, `cmd/xk/*_test.go`, `internal/autopilot/grid_spawn_test.go`, `internal/riff/grid_test.go`, `internal/gridstore/*_test.go`) pass under `just lint`, `just test-backend`, and `just test-backend-race` within Fast Feedback limits

### Edge Cases & Error Handling

- [x] A-016 R6: Corrupt `state.db` bytes or malformed `doc_json` returns `*CorruptError` without overwriting `state.db`, and `ReconcileHost`/`ReconcileWorkspace` surface `StoreCorrupt` honestly
- [x] A-017 R5: Corrupt legacy `host.json` or `workspaces/*.json` aborts first-open auto-import with `*CorruptError`, leaves no partial `state.db`, and leaves legacy JSON files untouched

### Code Quality

- [x] A-018 Pattern consistency: New SQLite code follows `internal/gridstore` naming, error wrapping, `//exhaustive:enforce` closed-set discipline, and `just lint` passes cleanly
- [x] A-019 No unnecessary duplication: Shared transaction/idempotency/closed SQL helpers avoid duplicating CAS, idempotency-ring pruning, or JSON validation logic across store methods
- [x] A-020 Focused functions & comments: Functions remain focused and readable, with comments stating invariants/contracts rather than narrating code or citing change IDs / PR numbers
- [x] A-021 Fast Feedback compliance: Test suite runs cleanly through `just` recipes well within the 5-minute target / 6-minute wall-clock limit

### Security

- [x] A-022 R3: All SQL queries use parameterized `?` placeholders (zero string interpolation of user input), all IDs/slugs/op_ids/closed_ids pass existing allowlist validators, and `state.db` is created under a `0o700` directory with `0o600` file permissions

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/fsatomic/fsatomic.go:37` (`WriteFileSync` and private helper `syncParentDir` at line 97) — introduced for the plain-file Grid store; after migrating `internal/gridstore` to embedded SQLite, it has zero production call sites (referenced only in `fsatomic_test.go`).
- `app/backend/internal/fsatomic/fsatomic.go:111` (`CleanTempFiles`) — introduced for locked plain-file Grid store orphan cleanup; after migrating `internal/gridstore` to embedded SQLite, it has zero production call sites (referenced only in `fsatomic_test.go`).

## Deferred Findings

- should-fix — `app/backend/internal/gridstore/sqlite.go:135-143` — In `ensureOpen()`, if two processes race to open a brand-new directory before `state.db` exists and the second fails during bootstrap/import after the first already created `state.db`, `cleanupFreshOnFail()` relies on its earlier `!existed` stat and could unlink the newly created DB files; guard first-open creation (e.g., `O_CREAT|O_EXCL` ownership or temp-file build + atomic link/rename) so a concurrent loser never removes another process's `state.db`.
- should-fix — `app/backend/internal/gridstore/reconcile.go:220-237` — When `state.db` itself is corrupt and `ReconcileWorkspace` is called with a workspace slug rather than a `ws_<ulid>`, `ResolveWorkspaceID` returns `*CorruptError` before `ReadWorkspace`, causing `ReconcileWorkspace` to return a raw error instead of `ReconciledWorkspace{StoreState: StoreCorrupt, Path: ce.Path}` (pre-existing behavior, slightly more exposed now that host/workspace metadata share `state.db`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `SetMaxOpenConns(1)` with `BEGIN IMMEDIATE` write transactions and per-connection DSN PRAGMAs | Guarantees every connection holds `foreign_keys=ON` and `busy_timeout=5000`, prevents in-process write-upgrade `SQLITE_BUSY` races, and lets cross-process writers (`xk` CLI) queue cleanly | S:90 R:85 A:95 D:90 |
| 2 | Confident | Trigger explicit `PRAGMA wal_checkpoint(PASSIVE)` every 64 committed writes (in addition to `wal_autocheckpoint=1000`) and `PRAGMA wal_checkpoint(TRUNCATE)` on `Store.Close()` | Keeps WAL bounded off the terminal hot path without blocking readers or incurring per-write truncate overhead | S:70 R:90 A:85 D:75 |
| 3 | Confident | Import legacy JSON via a temporary SQLite build or rollback-and-remove-on-error inside `ensureOpen()` so a corrupt legacy JSON file never leaves an empty `state.db` behind | Guarantees failed first-open import returns `*CorruptError` cleanly on repeated attempts and preserves safe rollback | S:80 R:85 A:90 D:80 |
| 4 | Certain | Keep `ValidateWorkspaceID`/`ValidateOpID`/`ValidateClosedID` allowlist checks ahead of every SQL query and use `?` bind parameters exclusively | Preserves Constitution I defense-in-depth and eliminates any SQL injection surface | S:95 R:95 A:100 D:95 |

4 assumptions (2 certain, 2 confident, 0 tentative).
