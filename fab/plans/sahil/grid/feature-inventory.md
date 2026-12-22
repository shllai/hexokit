# The Grid Project | HexoKit feature inventory

[Project plan](../26-12-22-the-grid-project.md) · [Native pane protocol v0](https://github.com/shllai/tmux/blob/a7f5ab17eb435eb33bae9242cc723e85d60fba57/docs/grid/protocol-v0.md) · Source review of HexoKit `04cc98cfa` and tmux `798e2488`, 22 December 2026.

The first milestone is an interactive native pane in a reference client. Product readiness comes later. These proposed priorities come from code inspection. Runtime verification is still pending. Traditional tmux presentation and Board rendering are outside the project.

## What a terminal surface represents

The [workspace specification](workspace-model.md) defines four immutable surface types. This inventory covers terminal surfaces. A Grid tab can hold several terminals or none. Keep its identity independent of the window ID.

A managed terminal uses one tmux window and one pane initially. Existing tmux windows may be linked across sessions or contain multiple panes. Preserve old routes through an explicit mapping. Resolve the intended pane once and reject ambiguous targets. Never follow subsequent active-pane changes implicitly.

A stream is scoped to a live server connection plus window and pane IDs. Duplicate views may observe the same pane. Distinct panes are the primary scaling workload. Rendering a grid never selects a window or changes another user's session.

## Required in the first reference client

| Existing behavior or dependency | Native pane responsibility | Small verification |
|---|---|---|
| [Window and pane discovery](../../../../app/backend/internal/tmux/tmux.go) and [pane membership check](../../../../app/backend/api/windows.go) | HexoKit chooses server, @window and %pane. tmux rechecks membership and life at subscribe and dispatch. | Move a pane or restart its server while input is queued. No input reaches a replacement. |
| [One browser tab socket, multiple streams](../../../../app/frontend/src/lib/relay-mux.ts) and [relay lifecycle](../../../../app/backend/api/terminals_ws.go) | Many independent IDs on one pipe per server. Open, priority, unsubscribe, error, snapshot and reconnect. Browser adapter follows later. | Close a flooding stream while typing in a sibling. Check cleanup and latency. |
| [Terminal display](../../../../app/frontend/src/components/terminal-client.tsx) | tmux owns graphemes, width, styles, palette, blanks, wraps, cursor, normal and alternate screens. Stage updates atomically. | Compare a shell, editor, progress loop, combined accents, CJK and emoji with authoritative cells after each barrier. |
| [Keyboard and mobile controls](../../../../app/frontend/src/components/bottom-bar.tsx) | Start with text, common navigation, modifiers, interrupt, Enter and bounded paste. tmux applies application modes. | Arrow keys in an editor, Ctrl-C, multiline paste with bracketed paste on and off. Check application input bytes. |
| [Fit and multiple viewers](../../../../docs/memory/hexokit/tmux-sessions.md) | One interactive owner per pane initially. Observers never resize. Only resize an uncontested single-pane window. Always report actual geometry. | Open a narrow observer, resize the owner, attach an external client and verify conflicts are explicit. |
| [Independent tiles and focus](../../../../app/frontend/src/contexts/focused-terminal-context.tsx) | Focus controls input routing and scheduling. Every visible surface keeps receiving changes. | Display two independent terminals. Switch focus during a flood. Verify both advance and input stays on target. |
| [Agent delivery](../../../../app/backend/api/send.go) and [mode checks](../../../../app/backend/internal/tmux/pane_target.go) | Preserve existing agent and shell automation outside the protocol. Reject unsafe interactive delivery while tmux copy mode or synchronized pane input is active. | Run an existing agent delivery probe beside an observer. Verify no duplicate paste or Enter and no mode cancellation. |

## Needed for HexoKit adoption

| Capability | Where it belongs | What must be checked before cutover |
|---|---|---|
| Splits, sizing and co-viewers | HexoKit owns tile geometry. tmux owns actual PTY size. | Decide how shared terminals resize and how to handle existing split windows. Today's smallest-client rule depends on attached clients. Define input takeover, disconnect release and observer clipping. |
| Viewer identity | Daemon joins server subscription facts to ephemeral device metadata. | [Current PID registry](../../../../app/backend/api/terminals_ws.go) and `list-clients` stop describing Grid viewers. Preserve external clients, avoid double counting, rebuild after reconnect. |
| History, touch scroll, selection, copy, [find](../../../../app/frontend/src/lib/terminal-find.ts) and [export](../../../../app/frontend/src/lib/terminal-export.ts) | tmux supplies bounded, anchored history pages. Browser owns selection, search and serialization. | Reflow, truncation, wraps, stale anchors, alternate screen export rules and isolation across switches. Define whether find covers loaded rows or all retained history. |
| Input completeness | Browser handles IME, mobile keyboard, Option-as-Meta, shortcuts, drag and paste UI. tmux encodes supported keys and application events. | Test F-keys, large paste, modifiers, mouse drag/wheel, focus reporting and bracketed paste. Keep shortcut and touch-scroll ownership explicit. |
| Application events | Define ordered events for bells, clipboard and progress where required. Store hyperlink destinations as metadata. | Audit OSC 8, 9;4 and 52 end to end, including what tmux consumes. Never infer side effects from screen diffs or replay them on resync. Keep clipboard and link permission checks in the UI. |
| [URLs](../../../../app/frontend/src/lib/terminal-links.ts), [file paths](../../../../app/frontend/src/lib/terminal-file-links.ts), images pasted as files | Browser resolves links from cells and metadata. Existing upload and editor routes remain separate. | Preserve click ownership when mouse tracking is active, safe link handling and mobile affordances. |
| [Visibility](../../../../app/frontend/src/lib/terminal-visibility.ts), disconnection and wake | HexoKit releases hidden subscriptions, reconnects, revalidates targets and requests snapshots. | A frozen tab must release sizing and input ownership. Resuming cannot reselect a window or replay keystrokes. Test daemon restart with applications running. |
| Renderer and test instrumentation | Browser supplies shared glyph caching, theme, zoom, clipboard selection, accessible text and context recovery. | [Current benchmark](../../../../app/frontend/tests/bench/terminal-bench.spec.ts) reads xterm buffers. Add equivalent grid and presentation probes. Verify actual presentation on hardware, including a low-power device. |
| Existing session, window and agent controls | Keep [tmux control mode](../../../../app/backend/internal/tmuxctl/client.go), REST operations, state updates and app orchestration separate. | Window selection remains explicit. Verify pin/isolated session assumptions, activity tracking and external tmux commands. A subscription cannot create helper sessions solely for viewing. |

## Intentionally excluded

- Recreating tmux status lines, borders, popups, prefix bindings, menus or copy-mode UI. Use native surface controls and browser selection. Existing external tmux clients remain free to use their own UI.
- A second ANSI presentation path inside Grid, xterm.js buffer mutation, Board-specific rendering, a new release or a production default change.
- Moving durable session state to the daemon. A daemon restart must leave the running applications and tmux history intact.

## Source anchors for the tmux work

At the [tmux base](https://github.com/shllai/tmux/tree/798e2488cbe1b4fa8b56460268b305174f195761), start with [pane base versus mode screen](https://github.com/shllai/tmux/blob/798e2488cbe1b4fa8b56460268b305174f195761/tmux.h#L1399-L1408), [application input parsing](https://github.com/shllai/tmux/blob/798e2488cbe1b4fa8b56460268b305174f195761/input.c#L922-L946), [write collection](https://github.com/shllai/tmux/blob/798e2488cbe1b4fa8b56460268b305174f195761/screen-write.c#L379-L431) and [key dispatch](https://github.com/shllai/tmux/blob/798e2488cbe1b4fa8b56460268b305174f195761/window.c#L2074-L2106). Audit alternate buffers, erase, scroll, palette, resize and history reflow separately. The write collector alone may miss changes. The browser should never need tmux's private C struct layout.
