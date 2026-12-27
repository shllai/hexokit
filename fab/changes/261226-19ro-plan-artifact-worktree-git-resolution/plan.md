# Plan: Plan Artifact Worktree and Git-Ref Resolution

**Change**: 261226-19ro-plan-artifact-worktree-git-resolution
**Intake**: `intake.md`

## Requirements

### Frontend: Artifact Source Query Propagation

#### R1: Include `?source=<sourceKey>` on generated plan artifact URLs
`extractPlanArtifacts` (`app/frontend/src/lib/plan-artifacts.ts`) SHALL append `source=<trimmed sourceKey>` to generated `/api/plans/{planSlug}/artifacts/{encodedPath}` URLs whenever `sourceKey` is non-empty and the raw link does not already specify a `source` query parameter, while preserving `repo`, existing query parameters, and hash fragments. Deduplication across sources MUST key on canonical artifact identity excluding the `source` query parameter so that when multiple sources (e.g., an upstream `## Result` and a gate description) reference the same repo path, the first source wins and no duplicate preview button is emitted.

- **GIVEN** an upstream `## Result` from `SHL-82` in repo `hexomux` referencing `` `bench/results/SUMMARY.md#top` `` and a gate issue `SHL-84` mentioning the same path
- **WHEN** `extractPlanArtifacts` runs over both sources in priority order
- **THEN** it emits a single artifact with `previewUrl: "/api/plans/<slug>/artifacts/bench/results/SUMMARY.md?repo=hexomux&source=SHL-82#top"` and `sourceKey: "SHL-82"`
- **AND** when `sourceKey` is absent or whitespace-only, no `source` query parameter is added

### Backend: Source Parameter Validation & Multi-Tier Artifact Resolution

#### R2: Validate optional `?source=` query parameter
`GET /api/plans/{id}/artifacts/*` (`app/backend/api/plans_artifacts.go`) SHALL accept an optional `source` query parameter. When non-empty, it MUST validate `source` with `validate.ValidateIssueKey` (`^[A-Z][A-Z0-9]*-[0-9]+$`) before any filesystem or git operation, returning `400 Bad Request` (`invalid source parameter`) on path traversal, slashes, control characters, lowercase keys, or any non-Linear-key format.

- **GIVEN** a request to `GET /api/plans/{id}/artifacts/docs/ok.html?source=../etc` or `?source=shl-82` or `?source=SHL-82%00`
- **WHEN** `handlePlanArtifact` processes the request
- **THEN** it responds `400 Bad Request` without executing any filesystem read or git subprocess

#### R3: Tier 1 — Verified source worktree resolution
When `source` is non-empty and valid, `handlePlanArtifact` MUST first attempt to resolve `rel` from a verified live git worktree of `root` before falling back to the base checkout. Candidate worktrees MUST be checked in priority order:
1. Autopilot attempt's recorded `Worktree` from host operator state (`operator.Load(operator.HostStatePath())`, injectable on `planDeps` for tests) matching `IssueKey == source` (preferring attempts for the bound workspace, then any workspace).
2. Conventional sibling path `filepath.Join(filepath.Dir(root), filepath.Base(root)+".worktrees", wtName)` where `wtName` is derived via `operator.WorktreeNameFor` (`plan-<lower(source)>`).
3. Any live worktree in `gitinfo.ListWorktrees(ctx, root)` whose `Branch == wtName` or `filepath.Base(wt.Path) == wtName`.

Every candidate MUST be verified by symlink-evaluated path membership in `gitinfo.ListWorktrees(ctx, root)` so a forged, pruned, or cross-repo worktree path is never served (Constitution I). When `rel` exists cleanly inside the verified worktree under symlink-resolved containment (`resolvePresentFile`), it MUST be served with `servePresentFile` semantics (`.md`/`.markdown`/`.excalidraw` viewer shell + `X-Present-Format`, `?raw=1` raw bytes, direct MIME serving otherwise).

- **GIVEN** an unmerged `research` or `In Review` artifact `bench/results/SUMMARY.md` existing only inside `<parent>/<repo>.worktrees/plan-shl-82` (a real git worktree of `root`)
- **WHEN** a client requests `GET /api/plans/{id}/artifacts/bench/results/SUMMARY.md?source=SHL-82`
- **THEN** the handler serves the viewer shell with `X-Present-Format: markdown` (and raw bytes from the worktree on `?raw=1`)
- **AND** if an attempt records a `Worktree` pointing outside `root`'s git worktrees (e.g. an unrelated temp directory), that path is ignored and never read

#### R4: Tier 2 — Base checkout on disk
When `source` is absent, no verified source worktree exists, or `rel` is absent from the verified source worktree, `handlePlanArtifact` MUST check the base repository checkout `<root>/<rel>` on disk via `resolvePresentFile` (preserving strict symlink-resolved containment) and serve it with `servePresentFile` semantics if present.

- **GIVEN** `docs/notes.md` exists inside `<root>` and no `source` worktree holds it
- **WHEN** a client requests `GET /api/plans/{id}/artifacts/docs/notes.md`
- **THEN** the handler serves it from `<root>` via the present-file path without running git blob fallback or `git fetch`

#### R5: Tier 3 — Git-ref blob fallback with miss-only bounded fetch
When neither Tier 1 nor Tier 2 finds `rel` on disk, `handlePlanArtifact` MUST validate `rel` strictly (rejecting empty paths, leading `/` or `\`, any `\`, any control character `< 0x20` or `0x7f`, any `..` segment, leading `-`, or `:` pathspec-magic prefix) and fall back to reading regular file blobs from git using `exec.CommandContext` with bounded timeouts and explicit argument slices (Constitution I, never shell strings):
1. Resolve local candidate refs in order: `origin/<default-branch>` (via `git -C <root> symbolic-ref --quiet --short refs/remotes/origin/HEAD`, falling back to `origin/main` and `origin/master`), then when `source != ""` local/remote `plan-<lower(source)>` branches (`refs/heads/<wtName>`, `refs/remotes/origin/<wtName>`), then `HEAD`.
2. Inspect each candidate ref with `git --literal-pathspecs -C <root> ls-tree -z <ref> -- <cleanRel>`, accepting ONLY regular file blobs (`100644` or `100755`), checking `<cleanRel>/index.html` once on directory trees (`040000`), and rejecting symlinks (`120000`) and submodules (`160000`).
3. If all local refs miss, `origin` remote exists, and `root` has not been fetched within a per-root 30s in-memory cooldown (disposable per Constitution II), run one bounded `git -C <root> fetch --quiet --no-tags origin <defaultBranch>` (5s timeout, never mutating the working tree) and retry `origin/<defaultBranch>`.
4. Serve matched regular blobs (capped at 32 MiB) using the identical viewer-shell contract as `servePresentFile`: set `X-Present-Format` for `.md`/`.markdown`/`.excalidraw`, return the viewer shell unless `?raw=1`, and otherwise read via `git -C <root> cat-file blob <oid>` and serve via `http.ServeContent` with proper `Content-Type`. Return `404 Not Found` on any miss or rejection.

- **GIVEN** a repo whose base working tree is checked out at an older commit lacking `docs/protocol-v1.md`, while `origin/main` contains `docs/protocol-v1.md`
- **WHEN** a client requests `GET /api/plans/{id}/artifacts/docs/protocol-v1.md` and then `?raw=1`
- **THEN** the first request returns `200` with `X-Present-Format: markdown` and the HTML viewer shell, and the `?raw=1` request returns `200` with the markdown bytes from `origin/main`
- **AND** a git symlink (`120000`) committed at `docs/link.md` is rejected with `404 Not Found`

### Design Decisions

#### Verified worktree membership via `gitinfo.ListWorktrees`
**Decision**: Validate every candidate worktree path (recorded Attempt worktree or derived sibling `<repo>.worktrees/plan-<lower(source)>`) by comparing its symlink-evaluated path against `gitinfo.ListWorktrees(ctx, root)`.
**Why**: A single cheap local `git worktree list --porcelain -z` call proves git ownership under `root`, skips prunable/bare entries, handles symlinked paths, and prevents forged or cross-repo `Attempt.Worktree` entries from leaking files (Constitution I).
**Rejected**: Trusting `Attempt.Worktree` directly or checking lexical path prefixes — both allow cross-repo or symlink-escape leaks.
*Introduced by*: 261226-19ro-plan-artifact-worktree-git-resolution

#### Blob mode inspection via `git --literal-pathspecs ls-tree` before `cat-file blob`
**Decision**: Resolve git fallback entries with `git --literal-pathspecs -C <root> ls-tree -z <ref> -- <cleanRel>` and read only regular file blobs (`100644`/`100755`) via `git cat-file blob <oid>` instead of calling `git show <ref>:<rel>` directly.
**Why**: `ls-tree` exposes the exact git mode so symlinks (`120000`) and submodules (`160000`) are rejected cleanly, `--literal-pathspecs` prevents git pathspec magic injection, and viewer-shell requests avoid reading blob bytes unless needed.
**Rejected**: Raw `git show <ref>:<rel>` — returns raw symlink target text for `120000` entries and mixes user path input directly into git's `<rev>:<path>` parser.
*Introduced by*: 261226-19ro-plan-artifact-worktree-git-resolution

## Tasks

### Phase 1: Frontend Artifact URL Propagation

- [x] T001 Update `app/frontend/src/lib/plan-artifacts.ts` to append `?source=<sourceKey>` on generated `/api/plans/{slug}/artifacts/*` URLs (preserving `repo`, existing query params, and `#fragment`) and deduplicate repo-relative artifact URLs ignoring `source` so upstream `sourceKey` wins <!-- R1 -->
- [x] T002 [P] Update and expand unit tests in `app/frontend/src/lib/plan-artifacts.test.ts` covering `?source=` propagation, preservation of `?repo=`/query/fragment, absent `sourceKey`, explicit `source` param, and cross-source deduplication <!-- R1 -->

### Phase 2: Backend Multi-Tier Artifact Resolution

- [x] T003 Extract reusable `servePresentOpenedFile` helper in `app/backend/api/present.go` (preserving `/present/*` behavior verbatim) and add optional `operatorAttempts` test seam plus per-root fetch-cooldown state on `planDeps` in `app/backend/api/plans.go` <!-- R3 -->
- [x] T004 Implement `?source=` validation (`validate.ValidateIssueKey`) and three-tier artifact resolution (verified source worktree → base checkout on disk → git-ref blob fallback with `ls-tree`/`cat-file`, viewer shell/`?raw=1`, and miss-only bounded `git fetch`) in `app/backend/api/plans_artifacts.go` <!-- R2 -->

### Phase 3: Backend Unit Tests & Verification

- [x] T005 Add comprehensive Go unit tests in `app/backend/api/plans_artifacts_test.go` covering source worktree resolution (derived + Attempt-recorded + cross-repo rejection), base-checkout hit, git-ref fallback (`origin/<default-branch>`, miss-only fetch against bare origin, `HEAD`), viewer shell vs `?raw=1` vs `.html`/`.pdf` on git fallback, and security/containment rejections (bad `source`, bad `repo`, traversal, disk symlinks, git symlinks) <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `extractPlanArtifacts` appends `?source=<sourceKey>` to generated `/api/plans/{slug}/artifacts/*` URLs while preserving `repo`, extra query params, and `#fragment`, and deduplicates across sources keeping the first `sourceKey`
- [x] A-002 R2: `handlePlanArtifact` validates optional `?source=` with `validate.ValidateIssueKey` and rejects invalid/traversal/control-char values with `400 Bad Request`
- [x] A-003 R3: When `source` is provided, `handlePlanArtifact` resolves artifacts from verified live git worktrees of `root` (Attempt-recorded worktree or `<parent>/<repo>.worktrees/plan-<lower(source)>` via `operator.WorktreeNameFor`), rejecting unverified/cross-repo paths
- [x] A-004 R4: When no verified source worktree holds `rel`, `handlePlanArtifact` serves `rel` from the base checkout `<root>` on disk via the shared present-file path
- [x] A-005 R5: When disk resolution misses, `handlePlanArtifact` reads regular file blobs from git (`origin/<default-branch>`, source branch, `HEAD`, plus miss-only bounded `git fetch` on 30s per-root cooldown) and serves viewer shell + `X-Present-Format` for `.md`/`.markdown`/`.excalidraw`, raw bytes on `?raw=1`, and proper `Content-Type` for non-gated extensions

### Behavioral Correctness

- [x] A-006 R1: Frontend Vitest unit tests (`just test-frontend`) pass including updated and new `?source=` test cases in `app/frontend/src/lib/plan-artifacts.test.ts`
- [x] A-007 R5: Backend Go unit tests (`just test-backend`) pass including all new worktree, base-checkout, git-ref fallback, viewer-shell, and security tests in `app/backend/api/plans_artifacts_test.go`

### Scenario Coverage

- [x] A-008 R3: Unmerged worktree-only artifacts (`research`/`prototype` and `In Review`) preview successfully when `?source=<KEY>` is supplied
- [x] A-009 R5: Merged PR artifacts preview successfully via git-ref fallback even when the base checkout working tree lags `origin/<default-branch>` (both with local `origin/<default-branch>` and via miss-only fetch)

### Edge Cases & Error Handling

- [x] A-010 R5: All subprocess calls in `plans_artifacts.go` use `exec.CommandContext` with bounded timeouts and explicit argument slices (zero shell strings), and miss-only `git fetch` never runs on disk or local-ref hits

### Code Quality

- [x] A-011 Pattern consistency: New code follows existing Go (`api/`, `internal/gitinfo`, `internal/validate`, `internal/operator`) and TypeScript (`src/lib/`) naming, error-handling, and test conventions; `just lint` passes cleanly
- [x] A-012 No unnecessary duplication: Reuses `validate.ValidateIssueKey`, `operator.WorktreeNameFor`, `gitinfo.ListWorktrees`, and shared present-file serving helpers rather than duplicating logic

### Security

- [x] A-013 R2: Path traversal (`..`, `%2e%2e`, absolute paths, control chars), invalid `source`/`repo` params, disk symlinks escaping root/worktree, git symlinks (`120000`), and unverified `Attempt.Worktree` paths are all rejected (`400` on invalid params, `404` on traversal/escapes/symlinks)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change extends artifact URL generation and resolution without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extract `servePresentOpenedFile` in `api/present.go` to share post-open serving between `servePresentFile` and `plans_artifacts.go` | Eliminates double open/stat between Tier 1/2 lookup and serving while keeping `/present/*` byte-for-byte identical | S:92 R:98 A:98 D:95 |
| 2 | Confident | Cap git fallback blob reads at 32 MiB (`maxGitArtifactBytes`) | Protects daemon memory against huge committed binaries while comfortably covering HTML studies, Markdown docs, Excalidraw scenes, and PDFs | S:85 R:95 A:92 D:88 |
| 3 | Confident | Check `git remote get-url origin` (or attempt fetch only when `origin` remote exists) before miss-only fetch, and coalesce/cooldown per `root` at 30s | Avoids pointless fetch attempts on local-only repos and bounds network calls under repeated 404 traffic | S:85 R:92 A:92 D:88 |

3 assumptions (1 certain, 2 confident, 0 tentative).
