# Code Quality

## Principles

- Readability and maintainability over cleverness
- Follow existing project patterns unless there's compelling reason to deviate
- Prefer composition over inheritance
- **Go backend**: Use `exec.CommandContext` with timeouts for all subprocess calls — never shell strings
- **Go backend**: A new closed set is a named type with constants and a `Parse` function, never a bare string; setters take the type.
- **Frontend**: Type narrowing over type assertions — prefer `if` guards and discriminated unions over `as` casts
- Disposable daemon (Constitution II) — in-memory state MAY serve reads, but writes are durable (tmux/filesystem) before acknowledgement and the in-memory copy yields to external changes; never write-behind
- Follow Constitution § PR Evidence. Use `just demo` to collect UI recordings, with a spec under `app/desktop/tests/demo/` for desktop-shell changes, and Before/After text transcripts for CLI output or exit changes.
- New features and bug fixes MUST include tests covering the added/changed behavior
- UI changes SHOULD include Playwright e2e tests where possible

## Anti-Patterns

- God functions (>50 lines without clear reason)
- Duplicating existing utilities — check `internal/tmux/`, `internal/sessions/`, `internal/fab/`, `internal/inject/` (Go) and `src/api/client.ts` (frontend) first
- Magic strings or numbers without named constants
- Shell string construction for subprocess calls — always use `exec.CommandContext` with argument slices (Go)
- Inline tmux command construction — all tmux interaction goes through `internal/tmux/` (Go)
- Polling from the client — use the SSE stream, not `setInterval` + fetch
- Database/ORM/migration imports — database servers, ORMs, and migration frameworks are banned by constitution; the sole narrow carve-out is pure-Go embedded SQLite (`modernc.org/sqlite`, WAL + `synchronous=FULL`) exclusively inside `internal/gridstore` for `$XDG_STATE_HOME/hexokit/grid/state.db`
- Adding routes without explicit spec justification
- Comment narration — comments must state constraints the code can't show (invariants, cross-file contracts, non-obvious "why"); never narrate the next line, mirror sibling code, address the reviewer ("this preserves X"), or cite change IDs / PR numbers (git history owns provenance)

## Verification

Follow Constitution § Fast Feedback. Run tests through the repository's `just` recipes on the isolated rig. State the question and expected signal before choosing a check.

| Scope | Target | Deadline |
|---|---|---|
| One hypothesis | 30 seconds | 60 seconds |
| Targeted regression | 1 minute | 2 minutes |
| Suite shard or benchmark workload | 5 minutes | 6 minutes |

- **Iteration** — Start with one failing case, package, spec or benchmark workload. Use file and line filters on `just test-e2e` or `--only` on `just bench-terminal`. Run a small fixture check before a matrix. A full E2E run is never a prerequisite for trying a hypothesis.
- **Qualification** — Before merge, verify lint, backend including race checks, frontend types and tests, release checks, pinned tmux, CLI demos, E2E, production build and applicable desktop checks. Use the full CI results on the current head and bounded local checks for any gaps. `just test` is full local qualification. Keep measurement runs serial on an idle machine.
- **Partitioning** — Split by historical runtime, with setup and cleanup headroom. Preserve assertions, sample counts, ordering constraints and representative inputs. Save results per unit with revision and configuration. Resume only unchanged, valid units within a run. A missing shard, timeout or incomplete measurement is never a pass.
- **Diagnosis** — Record the failing stage, elapsed time, last progress and artifact path. Distinguish a busy rig from a slow test. Isolate the cause and change one variable before retrying. Keep full logs in artifacts and send concise results to the agent.

**Control-gallery screenshot baselines**: the `/__controls` gallery drift guard is enforced by committed PNG baselines — `app/frontend/tests/e2e/control-gallery.spec.ts` compares fine- and coarse-pointer screenshots against `app/frontend/tests/e2e/control-gallery.spec.ts-snapshots/`. Any change to `control-gallery.tsx` or to classes the Control primitive emits is changed surface for that spec: run `just test-e2e "control-gallery"`, regenerate both baselines, and visually review the PNG diff (only the intended cells should change).

**Terminal Benchmark PR Contract**: any change touching `shllai/tmux` integration, `app/backend/api/terminals_ws.go`, `app/backend/internal/tmux*`, `app/frontend/src/components/terminal-client.tsx`, or `app/frontend/src/lib/relay-mux.ts` SHOULD run `just bench-terminal --before main` (or `--relay legacy` vs `--relay mux` for same-build A/B) and paste the resulting `### Terminal Benchmark (\`just bench-terminal\`)` Markdown table into the PR body.

## Test Strategy

### Go backend (`app/backend/`)
Tests live alongside the code they test using Go conventions (`*_test.go` in the same package).

```
api/
  sessions.go
  sessions_test.go
internal/tmux/
  tmux.go
  tmux_test.go
```

### Frontend (`app/frontend/src/`)
Tests use `.test.ts` or `.test.tsx` extension, colocated with source files.

```
src/components/
  sidebar.tsx
  sidebar.test.tsx
  command-palette.tsx
  command-palette.test.tsx
src/api/
  client.ts
  client.test.ts
```
