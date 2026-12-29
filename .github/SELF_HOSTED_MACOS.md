# Self-hosted macOS releases

Mac desktop release jobs target `[self-hosted, parallels-macos]`, the custom
label registered on `parallels-macos-arm64` in the shllai organization. Linux,
Windows, and pull-request CI remain on GitHub-hosted runners. This is explicit
routing, not automatic fallback: an offline or busy local runner means queued
macOS jobs. One runner processes one job at a time.

## Before merging / first release

- In organization Settings → Actions → Runner groups, allow `shllai/hexokit`
  access to the runner's group. This repository is public: allowing public
  repositories requires an explicit group setting. Prefer a dedicated group
  restricted to this repository and trusted release workflows.
- Verify the runner is **Idle** and has the `self-hosted` and `parallels-macos`
  labels. Do not route untrusted pull-request code to this persistent VM.
- Inside the guest, use the `parallels` account, not root. The runner is in
  `~/actions-runner`; `./svc.sh status` checks its LaunchAgent. It requires a
  guest login after a cold boot; VM autostart alone does not start this agent.
- Keep Parallels idle pause disabled and window-close behavior set to keep
  running. Keep both host and guest awake and connected. Host boot and guest
  login recovery must be tested separately before unattended operation.
- The runner PATH must include `$HOME/.local/bin`,
  `/opt/homebrew/opt/node@24/bin`, and `/opt/homebrew/bin`. The guest needs
  Command Line Tools (Git/clang/codesign), hdiutil, and GitHub CLI. Workflow
  actions install Node 24 and the package.json-pinned pnpm version.

## Operations

- Check `~/Library/Logs/actions.runner.shllai.parallels-macos-arm64/stdout.log`
  for `Connected to GitHub` and `Listening for Jobs`.
- Keep the runner updated and monitor disk space. Checkout's default clean
  behavior must remain enabled so persistent workspace artifacts are removed.
- The ARM64 runner still packages both ARM64 and x64 DMGs using the existing
  electron-builder configuration; the first full release build remains the
  end-to-end validation of packaging and signing.
- If the VM is unavailable, deliberately restore `runs-on: macos-latest` in
  the affected workflow and dispatch a new run from that updated revision.
  Rerunning an old release tag does not pick up newer workflow changes.
- Keep registration tokens out of source control, screenshots, and shell
  command history; enter them at config.sh's interactive prompt.
