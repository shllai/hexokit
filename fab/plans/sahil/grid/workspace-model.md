# The Grid Project | Workspace and surface specification

22 December 2026 · [Project plan](../26-12-22-the-grid-project.md) · [Terminal feature inventory](feature-inventory.md) · [Native pane protocol v0](https://github.com/shllai/tmux/blob/a7f5ab17eb435eb33bae9242cc723e85d60fba57/docs/grid/protocol-v0.md)

**Design status.** The tab, surface and layout model below is the target for Grid. Omitting Groups, using embedded SQLite and the precise close and recovery rules are proposals for review. This document defines product behavior and the capabilities it requires from tmux. It does not freeze the storage format or change the v0 terminal wire protocol.

## Product model

A host runs workspaces. Each workspace owns tabs and resources. Each tab arranges one or more surfaces in a layout. A surface presents one resource of a fixed type. A tab can contain **zero terminals**, including when it contains only webviews.

| Term | Meaning and ownership |
|---|---|
| Host | A machine running HexoKit and one or more tmux servers. |
| Workspace | One independent tmux server with a stable workspace ID. The server PID identifies a running instance and may change after restart. |
| Tab | A named, ordered collection of surfaces with its own layout and identity. A tab is independent of any tmux window, terminal or browser tab. |
| Layout | A tree of horizontal or vertical splits. Each split has ordered children and relative sizes. Each leaf is a stack. The root may itself be a stack. |
| Stack | An ordered set of surfaces sharing a region with one selected surface. A stack is internal layout structure. Only its selected surface is shown in that region. |
| Surface | A movable view with a stable ID, exactly one type and one resource reference. Its type is fixed at creation. Changing type creates a new surface. |
| Resource | The terminal, webview, VS Code view or GUI endpoint behind a surface. Resource identity and lifetime are separate from placement. |

### Example

One tab named “Grid development” contains five surfaces and shows three at once.

```text
Tab: Grid development
└── Vertical split (70% / 30%)
    ├── Horizontal split (50% / 50%)
    │   ├── Stack [Claude •, Shell]        two terminal surfaces
    │   └── Stack [VS Code •, Docs]        a code surface and a webview
    └── Stack [Test logs •]                one terminal surface
```

The dot marks the selected surface in each stack. Changing the left stack from Claude to Shell leaves Claude running. Moving Docs beside Test logs changes only placement. A browser window can display several Grid tabs over one multiplexed connection.

### Surface types

| Type | Resource | What can be reconstructed |
|---|---|---|
| Terminal | A running application with a PTY, base grid, alternate screen and retained history in tmux | Reattach to a live instance or offer a safe restart from its saved description. |
| Webview | An independent browser tab with navigation state | Reopen a permitted, saved location. Browser credentials, form state and the DOM belong to the browser. |
| VS Code | An editor instance or view and its project location | Reconnect to the editor or reopen the project. VS Code handles unsaved buffers. |
| GUI | A graphical application or desktop endpoint | Reconnect if available. Show an unavailable resource when the endpoint is gone. |

A shell inside an embedded VS Code view stays part of that editor. A shell managed directly by Grid is a terminal resource. The provider defines how to reconnect, render and accept input.

## Placement and lifetime rules

- Every saved surface belongs to exactly one stack in one tab. A committed tab has at least one surface. Every stack is nonempty and selects one of its members. The layout is the single source of placement and ordering.
- Support stacking, reordering, splitting left/right or above/below, moving between tabs and maximizing a surface. Remove empty stacks and collapse single-child splits. Moving the last surface out of a tab removes the empty tab in the same operation. A workspace may have zero tabs.
- Each device routes keyboard input to one focused visible surface. Persist a selected surface per stack as the restore default. Transient focus and local navigation on another device must never redirect keystrokes.
- Hiding, moving or closing a surface releases any unneeded rendering or subscription resources. Terminating a running terminal is an explicit resource operation. Provide a way to list and reopen detached terminals before shipping close-without-terminate.
- Start with one resource per surface. Keep separate IDs so a future second view can refer to the same resource without duplicating a process. Multiple observers can watch one terminal. One interactive owner per terminal is the initial input and sizing policy. Different terminals may all have independent owners.
- The initial mutation boundary is one workspace. Cross-workspace views can later reference a remote resource without transferring ownership. A cross-workspace move needs separate failure and permission semantics.

### Organization proposal

Start with an ordered list of tabs directly under the workspace. A mandatory Group adds no capability needed for layout, streaming or restore. Allow optional tags and saved filters later. Tags suit overlapping classifications. Revisit a first-class collection if users need **empty named destinations, inherited settings, exclusive membership or ordered batch actions**.

Existing operator `--group` targets, tmux sessions, session-scoped presets and [current addresses](../../../../docs/site/skill/address.md) remain supported during migration. Inventory these workflows before removing their existing implementation. A Grid tab ID can no longer be inferred from a tmux window ID. Preserve old links through an explicit mapping, and report ambiguous targets.

## Required tmux capabilities

HexoKit defines tab and surface semantics. tmux owns each workspace's authoritative records and terminal runtime. A replacement HexoKit daemon can reconstruct the view from tmux. A web-only tab needs no dummy terminal or session.

| Capability | Required behavior |
|---|---|
| Independent terminals | Create, list, inspect, resize, capture, signal, respawn and close terminals by logical ID. Initially use one tmux window and one pane per managed terminal. Split the HexoKit layout independently. |
| Safe addressing | Resolve logical IDs to a live server instance, window, pane and process generation. Revalidate before input. Reject stale targets after restart, move or respawn. Never replay uncertain input. |
| Communication | Support targeted input, paste, capture and wait even when a terminal has no visible surface. Preserve existing agent delivery checks and daemon-independent CLI access. Keep structured messaging separate from screen updates. |
| Streaming | Provide native grid snapshots, changes, cursor, modes, history access and recovery. Multiplex many subscriptions with bounded memory, fair service and focused-input priority. Visible neighbors stay live. Background views can resync on visibility. |
| Workspace records | Expose namespaced read, list, snapshot, atomic batch mutation and revision checks. Only the workspace owner writes its store. HexoKit validates layout semantics. tmux can treat layout payloads as opaque data. |
| Notifications | Send committed revisions and terminal lifecycle changes independently of bulk grid frames. Allow a snapshot plus events since its revision. Resnapshot on a gap. |

A **workspace revision** orders committed metadata changes. A **grid sequence** orders updates to one subscription. Typing, rendering and moving a cursor do not advance the workspace revision.

## Persistence proposal

**Use tmux's native C structures for live state. Evaluate embedded SQLite for durable workspace records. Omit Redis.** Keep terminal traffic independent of disk latency. tmux already uses [trees and queues](https://github.com/shllai/tmux/blob/798e2488cbe1b4fa8b56460268b305174f195761/tmux.h#L1431-L1433) for pane lookup and ordering. Measure idle CPU, memory per subscription and scheduling fairness at 100 and 256 terminals before adding infrastructure.

| State | Owner and recovery |
|---|---|
| Workspace ID, tab order, layouts, surfaces, resource descriptions, explicit closures and revision | One local durable store per workspace owned by tmux. Persist only the information needed for reconstruction. |
| Live process, PTY, grid, scrollback, damage tracking and subscriber queues | tmux memory. Reattach while tmux lives. Crash-persistent scrollback would require a separate retention design. |
| Socket mappings, caches, device focus, in-progress drag, GPU resources | Ephemeral. Rebuild or discard. Commit the final drop once. |
| Browser sessions, credentials, editor buffers and GUI application memory | Respective application. Keep secrets, raw keystrokes and arbitrary command replay out of the workspace store. |

### What “restore latest” means

Recover the newest **committed workspace revision** from intact durable storage, including every acknowledged edit. A commit can survive even when its response never reached the caller. A restore cannot promise to resume an arbitrary process at its last instruction.

1. The client submits a mutation with a unique operation ID and expected workspace revision. A move includes the source and destination layouts, stack selection and any resulting tab deletion.
2. Validate the entire mutation. Reject stale revisions with the current revision. Commit the changed records, new revision and retry result together. Serialize commits through one bounded writer off the tmux terminal event loop.
3. Publish the new in-memory view, notify watchers and report success only after durable commit. On disk full or failed commit, report failure and keep the previous committed view. Retry an uncertain operation with the same ID and return its prior outcome.
4. If the HexoKit daemon restarts, read the live tmux workspace and resubscribe. If tmux or the machine restarts, recover the committed metadata first, revalidate resources and show unavailable resources explicitly. Never silently replace a valid empty workspace with an older nonempty backup.
5. A database transaction cannot create or kill a process atomically. Record intent, reconcile it with identified live resources and record the outcome. Distinguish “saved” from “running”. Never rerun arbitrary commands to resolve an uncertain launch.

For a prototype, use a local file with [SQLite WAL](https://sqlite.org/wal.html) and [synchronous FULL](https://www.sqlite.org/pragma.html#pragma_synchronous) on the writer. Validate persistence on the target filesystems, bound checkpoint work and test disk errors. A lost disk requires a backup. Keep one write path for workspace metadata to avoid conflicts with tmux options. Existing external tmux operations remain authoritative for observed process state.

The [current snapshotter](../../../../app/backend/internal/snapshot/snapshotter.go) batches recovery backups. Its two-second checks and 15-second churn threshold leave a window between a change and a backup. Keep backups for explicit recovery. [Constitution II](../../../project/constitution.md#ii-disposable-daemon) requires durable-before-acknowledgment, plain files for daemon-owned state and excludes a database server, ORM or migration system. This proposal puts embedded storage inside the tmux boundary. Document that boundary and review the policy before adopting it. This spec makes no policy change.

## Acceptance checks

- Restore a webview-only tab without creating a PTY. Restore a workspace with zero tabs without resurrecting deleted tabs.
- Move a terminal between tabs during output. Verify the same process, history and input target survive. Crash before and after commit and verify exactly one placement.
- Race two clients at the same revision. One succeeds, the other refreshes. Retry after a lost response without creating a duplicate.
- Kill and restart HexoKit while terminals run. Then test tmux restart separately. Verify live reattachment in the first case and latest committed structure with honest resource status in the second.
- Inject a slow or full disk during a layout edit while terminals stream. Check for false success, blocked input and stalled neighbors. Report commit latency separately from input-to-visible latency.
