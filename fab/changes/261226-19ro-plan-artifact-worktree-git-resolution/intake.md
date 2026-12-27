# Intake: Plan Artifact Worktree and Git-Ref Resolution

**Change**: 261226-19ro-plan-artifact-worktree-git-resolution
**Created**: 2026-12-26

## Origin

One-shot `/fab-proceed` invocation with a detailed bug report, root-cause diagnosis, and desired fix:

> Fix Plan Machine artifact preview 404s when the base repo checkout is stale or artifacts live in a worker's git worktree.
>
> Problem observed in production:
> - Clicking "Preview SUMMARY.md" (`bench/results/SUMMARY.md`, `from SHL-82`) or "Preview protocol-v1.md" (`docs/protocol-v1.md`, `from SHL-83`) in `/plan/$id` (`ArtifactPreviewModal`) returned `404 page not found`.
> - Root cause: `GET /api/plans/{id}/artifacts/*` (`app/backend/api/plans_artifacts.go`) resolves the repo root via `hop` (base checkout, e.g. `/home/ubuntu/code/shllai/hexomux`) and serves directly from disk via `servePresentFile(w, r, root, rel)`.
> - Plan Machine workers run in git worktrees (`<repo>.worktrees/plan-<lower(key)>`) and merge PRs on GitHub (`merge-auto`). Nobody pulls the base checkout automatically, so:
>   1. Merged PR artifacts 404 until someone manually runs `git pull` on the base checkout.
>   2. `In Review` PR artifacts 404 before merge (they only exist in the worker's worktree).
>   3. `research` / `prototype` artifacts 404 forever (they never merge to `main`; they only live in their worktree).
>
> Desired fix:
> 1. Frontend (`app/frontend/src/lib/plan-artifacts.ts`): include `?source=<sourceKey>` (e.g. `source=SHL-82`) on generated `/api/plans/{id}/artifacts/...` URLs whenever `sourceKey` is present (and preserve existing `?repo=...`, query params, and hash fragments).
> 2. Backend (`app/backend/api/plans_artifacts.go` + tests in `plans_artifacts_test.go`):
>    - Validate optional `source` query param (safe Linear issue key format; reject path traversal / control chars / invalid keys with `400`).
>    - Resolve the artifact in priority order while preserving strict containment (Constitution I) and `servePresentFile` viewer-shell behavior (`.md`/`.markdown`/`.excalidraw` still render via the viewer shell and `?raw=1` still serves raw bytes):
>      a. If `source` is provided, first check the source issue's worktree (check the Autopilot attempt's recorded worktree path if available, and/or `<parent>/<repo>.worktrees/plan-<lower(source)>` derived via `operator.WorktreeNameFor`, validating it is a real worktree of `root`). If the file exists cleanly inside that worktree, serve it via `servePresentFile`.
>      b. Otherwise, check the base repo checkout `<root>/<rel>` on disk and serve via `servePresentFile` if present.
>      c. Otherwise, fall back to reading the file from git (`git show origin/<default-branch>:<rel>` or `HEAD:<rel>`, with bounded timeout via `exec.CommandContext` and no shell strings) — serving the viewer shell for gated extensions (`.md`/`.markdown`/`.excalidraw`) and `X-Present-Format`, or raw bytes on `?raw=1` / non-gated extensions (`.html`, `.pdf`, etc.), with proper Content-Type and symlink/path-traversal rejection (`..`, absolute paths, control chars).
>    - Keep `handlePlanArtifact` fast (do NOT run `git fetch` on every request, or if fetching on miss, bound it tightly and only do it when local refs miss).
> 3. Add thorough Go unit tests covering: worktree resolution for `source`, base-checkout hit, git-ref fallback when base working tree lags `origin/<default-branch>`, viewer-shell vs `?raw=1` on git fallback, and security/containment rejections (traversal, bad `source`, bad `repo`). Update frontend unit tests in `plan-artifacts.test.ts` for `?source=`.

## Why

In Plan Machine workflows, workers execute inside linked git worktrees (`<parent>/<repo>.worktrees/plan-<lower(key)>`) rather than the base repository checkout registered in `hop`. Because PRs merge on GitHub (`merge-auto`) without pulling the local base checkout, and because `In Review` PRs plus `research`/`prototype` deliverables never land on the base checkout's working tree at all, `GET /api/plans/{id}/artifacts/*` systematically returns `404 page not found` in `/plan/$id`'s `ArtifactPreviewModal`.

Without this fix, human gate and decision reviewers cannot preview upstream design studies, benchmark summaries, or protocol docs in-app unless they manually `git pull` the base checkout — and even manual pulls cannot fix `In Review`, `research`, or `prototype` artifacts.

Extending the artifact endpoint with an optional `?source=<KEY>` hint and a three-tier resolver (verified source worktree → base checkout on disk → git-ref blob fallback with miss-only throttled fetch) eliminates all three 404 modes without mutating any working tree, without adding external dependencies or database state (Constitution II), and while preserving strict symlink-resolved containment and argument-slice `exec.CommandContext` subprocess execution (Constitution I).

## What Changes

### 1. Frontend Artifact URL Generation (`app/frontend/src/lib/plan-artifacts.ts`)
- In `classifyCandidate`, when building `/api/plans/{planSlug}/artifacts/{encodedPath}` URLs:
  - Trim `sourceKey`; if non-empty and `!params.has("source")`, set `params.set("source", trimmedSource)`.
  - Preserve existing `?repo=...` (when `repo` is non-empty and `!params.has("repo")`), any query parameters present in the raw link, and any `#fragment`.
- In `extractPlanArtifacts` deduplication:
  - Deduplicate repo-relative `/api/plans/.../artifacts/...` entries by canonical artifact identity excluding the `source` query parameter (i.e. path + `repo` + non-`source` query params + fragment), while keeping `previewUrl` intact for non-artifact URLs (`/present/`, `/files/`, `/proxy/`, external `https://`).
  - Rationale: `extractIssueArtifacts` scans upstream `## Result` comments before the gate/decision's own description/question. Deduplicating without `source` guarantees that when both an upstream issue (`SHL-82`) and the gate (`SHL-84`) mention the same repo path, the first (upstream) `sourceKey` wins and the user does not see duplicate preview buttons.
- Note: The viewer shell (`app/frontend/src/viewer/format.ts` `rawDocumentUrl`) already preserves all query parameters when appending `raw=1`, so `?repo=...&source=SHL-82` automatically flows through to `?repo=...&source=SHL-82&raw=1`.

### 2. Backend `source` Parameter Validation (`app/backend/api/plans_artifacts.go`)
- Read `sourceParam := r.URL.Query().Get("source")`.
- When non-empty, validate with `validate.ValidateIssueKey(sourceParam)` (`^[A-Z][A-Z0-9]*-[0-9]+$`). Reject path traversal, slashes, control characters, lowercase, or malformed keys with `400 Bad Request` (`writeError(w, http.StatusBadRequest, "invalid source parameter")`).

### 3. Backend Three-Tier Artifact Resolution (`app/backend/api/plans_artifacts.go`)
After resolving `root` via `planmachine.ResolveRepoRoot`, resolve `rel` in strict priority order:

1. **Tier 1 — Source issue worktree (only when `sourceParam != ""`)**:
   - Query `gitinfo.ListWorktrees(ctx, root)` once to obtain the canonical (symlink-evaluated) set of live, non-bare, non-prunable worktrees belonging to `root`.
   - Derive the canonical worktree/branch name `wtName := operator.WorktreeNameFor(operator.Attempt{ID: operator.AttemptID("ws", sourceParam), IssueKey: sourceParam})` (yielding `plan-<lower(source)>`).
   - Build candidate worktree paths in priority order, accepting each ONLY if its symlink-evaluated path matches an entry in `root`'s live `git worktree list`:
     1. Autopilot attempt's recorded `Worktree` from host operator state (`operator.Load(operator.HostStatePath())`, injectable via `planDeps` for unit tests), matching `IssueKey == sourceParam` (preferring `Workspace == boundServer`, then any workspace).
     2. Conventional sibling path `filepath.Join(filepath.Dir(root), filepath.Base(root)+".worktrees", wtName)`.
     3. Any live worktree in `root`'s `ListWorktrees` whose `Branch == wtName` or `filepath.Base(wt.Path) == wtName`.
   - For the first verified candidate where `resolvePresentFile(wtDir, rel)` succeeds cleanly (symlink-resolved containment under `wtDir`), serve it through the shared present-file response path (identical viewer-shell / `X-Present-Format` / `?raw=1` / `http.ServeContent` behavior as `servePresentFile`).

2. **Tier 2 — Base repository checkout on disk (`<root>/<rel>`)**:
   - Try `resolvePresentFile(root, rel)` with symlink-resolved containment.
   - If found, serve it through the same present-file response path.

3. **Tier 3 — Git-ref fallback**:
   - Validate `rel` strictly before running any git command: reject empty, leading `/` or `\`, any `\`, any control character (`< 0x20` or `0x7f`), any `..` segment, leading `-`, or git pathspec magic (`:` prefix). Clean into a normalized slash-separated repo-relative path (`cleanRel`).
   - Resolve local candidate refs without network I/O (all `exec.CommandContext` calls bounded by a short timeout, e.g. 5s, explicit argument slices, no shell strings):
     1. Default remote branch via `git -C <root> symbolic-ref --quiet --short refs/remotes/origin/HEAD` (e.g. `origin/main`), falling back to `origin/main` and `origin/master` if `origin/HEAD` is unset.
     2. When `sourceParam != ""`, local/remote source branch refs (`refs/heads/<wtName>`, `refs/remotes/origin/<wtName>`).
     3. `HEAD`.
   - For each candidate ref, look up the entry via `git --literal-pathspecs -C <root> ls-tree -z <ref> -- <cleanRel>`:
     - Accept ONLY regular file blobs (`100644` or `100755`); reject symlinks (`120000`) and submodules (`160000`).
     - For a directory tree (`040000`), check `<cleanRel>/index.html` once (matching `resolvePresentFile` directory-index semantics, no directory listings).
   - **Miss-only bounded fetch**: if all local refs miss, `origin` remote exists, and `root` has not been fetched within a per-root in-memory cooldown (30s, stored in `planDeps`, disposable per Constitution II), run one tightly bounded `git -C <root> fetch --quiet --no-tags origin <defaultBranch>` (5s timeout, never mutating the working tree) and retry `origin/<defaultBranch>`.
   - When a regular file blob `<oid>` is resolved (subject to a 32 MiB safety cap):
     - Set `X-Present-Format` when `presentResolvedFormat(resolvedRel)` is non-empty (`.md`, `.markdown`, `.excalidraw`).
     - If `wantsPresentViewerShell(r, resolvedRel)` is true, serve `presentShellForRequest(r)` with `Content-Type: text/html; charset=utf-8` and `Cache-Control: spaHTMLCacheControl` (falling back to blob bytes only if the viewer shell fails to load).
     - Otherwise read the blob via `git -C <root> cat-file blob <oid>` and serve with `http.ServeContent(w, r, path.Base(resolvedRel), time.Time{}, bytes.NewReader(data))` (preserving MIME Content-Type detection and `?raw=1` raw byte delivery).
   - On any miss or rejection across all three tiers, return `404 Not Found`.

### 4. Unit Tests
- Backend (`app/backend/api/plans_artifacts_test.go`):
  - Source worktree resolution via derived `<repo>.worktrees/plan-<lower(source)>` path (both `research`/unmerged file and worktree-newer-than-base override).
  - Source worktree resolution via Autopilot attempt's recorded `Worktree` path, plus rejection of a recorded worktree path outside `root`'s git worktrees.
  - Base-checkout hit (no `source` and/or when `source` worktree is absent).
  - Git-ref fallback when base working tree lags `origin/<default-branch>` (both local `origin/main` hit and miss-only fetch against a local bare origin remote), plus `HEAD` fallback when no `origin` remote exists.
  - Git-ref fallback viewer shell (`.md` sets `X-Present-Format: markdown` and returns HTML viewer shell) vs `?raw=1` (returns raw markdown bytes) vs non-gated `.html`/`.pdf` (returns raw bytes with proper `Content-Type`).
  - Security & containment rejections: bad `source` (traversal, slashes, control chars, lowercase, invalid format → `400`), bad `repo` (`400`), path traversal (`..`, `%2e%2e`, absolute paths, control chars → `404`), escaping symlinks on disk (`404`), git symlink (`120000`) entries rejected (`404`).
- Frontend (`app/frontend/src/lib/plan-artifacts.test.ts`):
  - Verifies `?source=<sourceKey>` is appended alongside `?repo=...`, existing query params, and `#fragment`.
  - Verifies omitting `sourceKey` omits `source`.
  - Verifies explicit `source` query param in a raw link is preserved.
  - Verifies cross-source deduplication keeps the first (upstream) `sourceKey`.

## Affected Memory

- `hexokit/plan-machine`: (modify) Update `GET /api/plans/{id}/artifacts/*` requirement in `## Requirements > ### Requirement: HTTP join` to document `?source=<KEY>` validation, 3-tier resolution (verified source worktree → base checkout → git-ref fallback with miss-only bounded fetch), and frontend `?source=` emission.
- `hexokit/api-and-sockets`: (modify) Update the `/api/plans/{id}/artifacts/*` route entry if it documents query parameters or serving behavior.

## Impact

- `app/frontend/src/lib/plan-artifacts.ts` & `app/frontend/src/lib/plan-artifacts.test.ts`
- `app/backend/api/plans_artifacts.go` & `app/backend/api/plans_artifacts_test.go`
- `app/backend/api/present.go` (extract a tiny helper `servePresentOpenedFile` / `servePresentBytes` if cleaner, zero behavioral change to `/present/*`)
- `app/backend/api/plans.go` (optional `planDeps` fields for operator state seam and per-root miss-fetch cooldown map)
- `docs/memory/hexokit/plan-machine.md` (and `docs/memory/hexokit/api-and-sockets.md` if applicable)

## Open Questions

None — all requirements, fallback tiers, security invariants, and test cases are specified.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Validate `?source=` with `validate.ValidateIssueKey` (`^[A-Z][A-Z0-9]*-[0-9]+$`) and return `400` on invalid values | Existing canonical validator in `internal/validate/validate.go` used by `plans.go`; strictly rejects traversal, slashes, control chars, and non-Linear keys | S:95 R:95 A:98 D:95 |
| 2 | Certain | Verify candidate worktrees against `gitinfo.ListWorktrees(ctx, root)` (symlink-evaluated) before serving | Reuses existing `internal/gitinfo/worktrees.go` utility (`5s` timeout, `--porcelain -z`); guarantees Constitution I containment so forged/cross-repo attempt worktrees can never be read | S:90 R:90 A:95 D:90 |
| 3 | Confident | Deduplicate repo-relative artifacts in `extractPlanArtifacts` ignoring the `source` query param so the first (upstream) `sourceKey` wins | `extractIssueArtifacts` scans upstream `## Result` before the gate's own description/question; without this, a path mentioned in both would duplicate preview buttons and point one at the gate's non-existent worktree | S:85 R:90 A:92 D:85 |
| 4 | Confident | Check git entry mode via `git --literal-pathspecs ls-tree -z <ref> -- <cleanRel>` and read regular blobs (`100644`/`100755`) via `git cat-file blob <oid>` with a 32 MiB cap | Rejects git symlinks (`120000`) and submodules (`160000`), avoids pathspec-magic injection, and mirrors `resolvePresentFile` directory `index.html` behavior cleanly | S:85 R:90 A:95 D:88 |
| 5 | Confident | Throttle miss-only `git fetch --quiet --no-tags origin <defaultBranch>` to at most once per 30s per `root` with a 5s timeout, only when all local refs miss | Keeps hits zero-network and repeated 404s fast, while still healing a freshly merged PR whose `origin/<default-branch>` has never been fetched locally; never touches the working tree | S:82 R:90 A:90 D:80 |
| 6 | Certain | Serve git fallback responses through the same `X-Present-Format` + `wantsPresentViewerShell` + `presentShellForRequest` + `http.ServeContent` contract as `servePresentFile` | Explicitly requested by user; preserves Markdown/Excalidraw viewer shell, `?raw=1` escape hatch, and stdlib MIME detection | S:95 R:95 A:98 D:95 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
