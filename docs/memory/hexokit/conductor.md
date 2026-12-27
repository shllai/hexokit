---
type: memory
description: "D1 Conductor retirement: `xk conductor` is a hidden deprecated alias delegating to the singleton Host Operator on `rk-daemon/_rk-operator` with stderr-routed warnings, `xk skill conductor` redirects to `xk skill operator`, `conductor-plan` is retired, and legacy `_rk-conductor`/`RoleConductor`/`BoardConductors` symbols remain read-only."
---
# Conductor (Retired into Host Operator)

**Domain**: run-kit

## Overview

Under decision D1 (keep Operator), the standalone Conductor is unified into the singleton Host Operator on `rk-daemon/_rk-operator` ([tmux-sessions](/hexokit/tmux-sessions.md#operator-session-_rk-operator---move-based-operator-home)). No production code path creates `_rk-conductor`, stamps `@rk_win_role=conductor`, or serves `conductor-plan`.

## Requirements

### Requirement: Deprecated `xk conductor` CLI alias

`xk conductor [--json]` (`app/backend/cmd/xk/conductor.go`) is a hidden, deprecated Cobra alias (`Hidden: true`, `Deprecated: "use `xk operator` instead (Conductor is unified into the Host Operator on rk-daemon)"`) that delegates directly to the singleton Host Operator launcher (`runOperatorWithExitCode`) on `rk-daemon/_rk-operator`.

- Cobra's deprecation notice is routed to `cmd.ErrOrStderr()` via `deprecatedAliasOutput` (`app/backend/cmd/xk/code.go`), keeping stdout strictly valid single-document JSON under `--json`.
- Because the command is hidden, `xk help-dump` excludes `conductor` from the command tree.
- Output receipts (`{server: "rk-daemon", window, pane, created, url[, dir, dir_rung]}`) and exit codes match `xk operator`.

#### Scenario: `xk conductor --json` delegates cleanly

- **GIVEN** the daemon is running on `rk-daemon`
- **WHEN** a caller invokes `xk conductor --json`
- **THEN** stderr carries Cobra's deprecation warning naming `xk operator`, stdout emits one valid JSON receipt with `server: "rk-daemon"` pointing to the Host Operator window in `_rk-operator`, and no `_rk-conductor` session is created

### Requirement: Retired `xk skill conductor` and `conductor-plan`

- `docs/site/skill/conductor.md` and `app/backend/cmd/xk/skill/conductor.md` are absent, and `"conductor"` is excluded from `skillTopics` (`cmd/xk/skill.go`), `skillTopicIDs` (`internal/mcp/policy.go`), `xk skill topics`, and the Topics index in `docs/site/skill.md`.
- Invoking `xk skill conductor` writes `"xk skill conductor is deprecated; printing 'xk skill operator' instead.\n"` to stderr and emits `skillOperatorTopic` on stdout with exit `0`, so pre-upgrade sessions that compact seamlessly load the Host Operator skill.
- `"conductor-plan"` (along with `AcceptsMode` / `--mode` / `mode`) is absent from `operatorTemplates` (`api/operator.go`), `operatorTemplateIDs` (`internal/mcp/policy.go`), and `xk operator request` (`cmd/xk/operator_request.go`).

### Requirement: Legacy read-only compatibility

`tmux.ConductorSessionName` (`"_rk-conductor"`), `validate.RoleConductor` (`"conductor"`), `tmux.SessionRoleConductor`, `tmux.BoardConductors` (`"conductors"`), `tmux.ParseReservedBoardName`, and `sessions.agentSessionHidden`'s `_rk-conductor` branch remain read-only so any pre-upgrade `_rk-conductor` session stays hidden from `WORK` sidebar session trees and pinning to reserved role-board names stays rejected. In the web UI, `FleetStrip` and `/board/conductors` (along with `/board/operators`) are absent — navigating directly to `/board/conductors` or `/board/operators` renders `NotFoundPage` ([boards](/hexokit/ui/boards.md)). (261226-joq3)

## Design Decisions

### Hidden deprecated `xk conductor` alias with stderr-routed warning

**Decision**: Keep `xk conductor` as a hidden deprecated Cobra command delegating to the Host Operator launcher while routing Cobra's deprecation line to stderr (via `deprecatedAliasOutput`), and redirect `xk skill conductor` to `skillOperatorTopic` with a stderr warning while removing `"conductor"` from `skillTopics`/`skillTopicIDs`.
**Why**: Preserves `--json` stdout purity for existing scripts and cron respawn entries while giving clear migration guidance and seamlessly transitioning surviving Conductor sessions on compaction.
**Rejected**: Hard-deleting `xk conductor` immediately (breaks existing respawn crons/scripts) or letting Cobra write deprecation text to stdout (corrupts `--json` envelopes).
*Introduced by*: 261226-kgra-singleton-host-operator-launcher-skill
