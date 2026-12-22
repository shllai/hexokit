# The Grid Project

**22 December 2026 · High-level plan · Design in review**

Build a native pane stream for HexoKit that keeps hundreds of terminal sessions running and streaming together. A user should be able to type in one surface while others redraw, open another without changing anyone else's active window, and recover the view after a disconnect.

[Workspace and surface specification](grid/workspace-model.md) · [Terminal feature inventory](grid/feature-inventory.md) · [Protocol draft v0](https://github.com/shllai/tmux/blob/a7f5ab17eb435eb33bae9242cc723e85d60fba57/docs/grid/protocol-v0.md) · [Working protocol](https://github.com/shllai/tmux/blob/grid/docs/grid/protocol-v0.md)

| Repository | Working branch | Starting point | Owns |
|---|---|---|---|
| shllai/tmux | [grid](https://github.com/shllai/tmux/tree/grid) | `hexokit` at `798e2488` | Pane state, subscriptions, protocol, standalone measurements and fixtures |
| shllai/hexokit | [grid](https://github.com/shllai/hexokit/tree/grid) | `main` at `04cc98cfa` | Project plan, feature inventory, later relay, renderer and user-facing qualification |

The previous [performance experiment](https://github.com/shllai/hexokit/blob/6044674b0bf20013e81f63c61a9580b0f29e1aed/fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md) remains on hold. Its stream-mux implementation is a comparison point. Neither working branch inherits it. HexoKit starts with its existing hk5 pin and the tmux branch starts at hk8. Use explicit isolated binaries for tests and record their hashes.

## Architecture and scope

```text
Applications → pane PTYs → tmux parser and authoritative pane grids
                                    ↓
                       subscriptions and binary updates
                                    ↓
                  one daemon connection per tmux server
                                    ↓
                   one multiplexed WebSocket per browser tab
                                    ↓
                  live pane replicas → shared renderer
```

- A workspace contains tabs. Each tab arranges one or more fixed-type surfaces in stacks and splits. A webview, VS Code or GUI surface needs no terminal. The diagram shows the terminal path only. See the [workspace specification](grid/workspace-model.md) for identity, lifetime and restore rules.
- A managed terminal initially uses one tmux window with one pane. A terminal surface presents its normal or alternate screen. HexoKit owns layout and focus. Count tmux sessions, distinct terminals, subscriptions, active producers and visible surfaces separately.
- Use native pane grids exclusively in this project. Drop traditional terminal presentation, tmux decorations and Board rendering from scope. Keep the existing application PTY, tmux session management and external clients intact. No extra attach process, viewer PTY or synthetic session per subscription.
- Prioritize focused input and keep every visible neighbor live. Idle subscriptions should do no periodic screen scans or redraws. Slow viewers must have bounded costs. Coalesce superseded visual state while protecting application input, retained history and ordered events.
- Keep the protocol in tmux, with versioned fixtures and an independent decoder. Revise v0 while testing actual workloads. Freeze a version only after independent implementations agree. No third repository is needed.
- Complete the tmux path and its before/after evidence first. Browser feasibility work may use synthetic fixtures independently. Product integration starts after the tmux review.

## Delivery sequence

| Milestone | Work and exit evidence |
|---|---|
| **Design** | The workspace specification, feature inventory and v0 draft define the first slice. Review identity, ownership, input semantics and the measurement contract. |
| **TM1 · Baseline** | Build an isolated standalone driver, deterministic workload generators and correctness oracle. Capture existing attach and prior stream-mux on the same host. Publish raw data, limits and proposed acceptance budgets before tuning. |
| **TM2 · Read-only stream** | Negotiate capabilities. Subscribe by window and pane. Deliver an atomic snapshot, changed rows, cursor and modes to a reference decoder outside tmux. Verify two sibling streams, detach, exit, server loss and fresh snapshots. |
| **TM3 · Interactive pane** | Add text, special keys, paste and safe resize. Validate normal and alternate screens, Unicode, synchronized output and identity races. Exercise a shell and an editor without a browser. |
| **TM4 · Scale and recovery** | Index subscribers by pane. Track actual damage. Bound staging, rotate service, prioritize input and resync slow consumers. Profile before adding spans, scroll copies, compression or shared encoding. Repeat the baseline at each meaningful change. |
| **TM5 · tmux review** | Publish the before/after scorecard, protocol fixtures, known gaps and sustainable scale. Confirm correctness, clean teardown and resource bounds under load. Decide whether the measured gains justify browser integration. |
| **HK1 · Relay** | Connect the authenticated Go relay to the native feed. Preserve route identity, isolate each downstream consumer, replace attach-based viewer accounting, bound queues and verify daemon restart. |
| **HK2 · Renderer** | Decode the same fixture corpus. Prototype shared GPU resources, batched draws and damage-based updates. Compare with the existing renderer on the same content. Choose the graphics API from measured results. |
| **HK3 · Adoption review** | Resolve the remaining [inventory](grid/feature-inventory.md) items, including history, input, sizing and accessibility. Validate real devices, WAN conditions, recovery and rollback. Require a separate human release decision. |

**First usable milestone is TM3.** The reference client should open a pane, display a live shell, accept input and survive a resync. A successful prototype establishes feasibility. It leaves the scaling and adoption decisions open.

### Workspace state work

Review the [storage proposal and recovery checks](grid/workspace-model.md#persistence-proposal) separately from the terminal benchmarks. First inventory the existing session, operator, URL and restore dependencies. Then test atomic tab moves, concurrent edits and crash recovery on a small prototype. Keep workspace commits outside the terminal event loop and measure typing during slow writes. Resolve the storage policy before adopting a backend. TM1 can proceed independently.

## Measurement contract

Use one deterministic producer per distinct pane. For the headline test create one session, window and pane per producer. Separately test many panes in one session and duplicate observers of the same pane. Use private sockets, disposable workloads, fixed geometry, seeds, output rates and timing barriers. Record CPU model, OS, build options, limits, versions and workload parameters.

| Comparison | Purpose |
|---|---|
| Running panes without viewers | Isolate application and tmux costs common to all variants |
| A · `hexokit` at `798e2488`, ordinary sized attaches | Establish the cost of the starting architecture |
| B · `hexokit-perf` at `8f08bb29`, stream-mux | Separate the benefit of removing attach PTYs from the benefit of sending grids |
| C · `grid` at a recorded revision | Measure native subscriptions with the reference decoder |

Keep the same application output and visible geometry across variants. For A and B decode terminal output with a terminal emulator and compare the application region with decorations disabled. For C apply the binary transactions. Report tmux server, relay or attach helpers, decoder and workload CPU separately. Include both server-only and complete receiver costs. Check against independent expected screens and tmux state at controlled barriers outside timed samples. A fast run with missing output, silent fallback or stalled viewers fails.

### Scale and workloads

- Begin at 1 and 16. Qualify 64, 100 and 256 distinct sessions. Probe 500 as a stretch point. State the largest verified count per workload and record any host limit. Never extrapolate a 16-pane result to hundreds.
- Measure idle, one active among idle, all streaming numbered log lines at a fixed rate, all redrawing TUIs, and focused typing beside a flood. Vary the offered rate to find saturation. Include subscription churn, resize, stalled reader, reconnect and multiple watchers of the same pane.
- Separately measure how many panes the browser can display at once. Keep all subscriptions live during that test. A stream count alone says nothing about GPU presentation capacity.

### What to report

| Question | Measurements |
|---|---|
| What does a viewer cost? | CPU at rest, incremental RSS, descriptors, helper processes, extra PTYs, queue peaks and cleanup after churn |
| What does an update cost? | CPU per MB of application output, bytes transmitted, changed cells, snapshots, resyncs and sustained updates per second |
| Does typing stay responsive? | Input to echo applied at the receiver, p50/p95/p99, maximum and sample count. Report browser input to presentation separately later |
| Are neighbors live? | Worst subscriber age of last expected update, per-stream delivery gaps, fairness, time to first correct screen and recovery time |
| Is it correct? | Mismatched cells, wraps, styles, cursor and modes, wrong-pane input, stale updates, history loss beyond configured retention and leaked resources |

For each scenario publish **A / B / C / absolute and relative changes**, repeated samples and observed spread. Alternate run order. Keep raw machine-readable results and reproduction commands. Report insufficient samples explicitly. A single short run cannot establish tail latency.

**Proposed tmux acceptance criteria.** Require zero correctness failures, zero extra attach processes or viewer PTYs on C, bounded memory under backpressure and continued progress for every healthy subscriber. Demonstrate 100 and 256 simultaneous distinct streams at declared rates. Compare focused latency and worst-neighbor freshness against A and B alongside resource savings. Set numerical latency, memory and CPU budgets from TM1 before candidate tuning. Any missed budget, unsupported comparison or reduced workload stays visible at TM5.

Follow [Fast Feedback](../../project/constitution.md#fast-feedback). Start with a sub-minute probe. Each ordinary unit targets five minutes or less and enforces six minutes including setup, execution and cleanup. Split the matrix by variant, scale and workload. Each unit reports independently. Preserve diagnostics and release resources on timeout before investigating. Any later endurance run needs its own stop time, progress checkpoints, stall watchdog and cleanup.

## Decisions to revisit with evidence

1. **Ownership.** Start with one interactive owner and any number of observers within resource limits. Existing shared window sizing needs explicit replacement rules before wider use.
2. **Wire efficiency.** Start with replacement rows and one outstanding frame per stream. Measure narrow edits, scrolling and WAN latency. Record where cost or round trips justify more complex deltas or a wider credit window.
3. **History and events.** Keep tmux authoritative. Add paged history and any required ordered events before browser adoption. A visible snapshot cannot reconstruct discarded history or clipboard events.
4. **Rendering.** Compare a shared GPU renderer against the current xterm.js path as a baseline. No second terminal compatibility mode is planned for Grid.

**Next action after design review** is TM1 on the tmux `grid` branch. This plan does not change production defaults, the pinned binary or release policy.
