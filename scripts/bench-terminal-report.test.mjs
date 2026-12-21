import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import {
  buildSchemaV1,
  formatDelta,
  mergeSchemaV1Docs,
  parseGoBench,
  renderMarkdownReport,
  validateComparison,
} from "./bench-terminal-report.mjs";
import {
  buildCanonicalSurfaceLayout,
  evaluateSurfaceHealth,
} from "./bench-surface-detector.mjs";

const REPORT_SCRIPT = fileURLToPath(
  new URL("./bench-terminal-report.mjs", import.meta.url),
);

test("parseGoBench aggregates -count=3 samples by median and normalizes package + CPU suffix", () => {
  const sample = `
goos: linux
goarch: amd64
pkg: hexokit/internal/tmux
cpu: AMD EPYC 7B13
BenchmarkFetchSessions_SubprocessVsGlobalCmdPipe/subprocess-16      100   1500000 ns/op   12000 B/op   150 allocs/op
BenchmarkFetchSessions_SubprocessVsGlobalCmdPipe/subprocess-16      100   1200000 ns/op   10000 B/op   120 allocs/op
BenchmarkFetchSessions_SubprocessVsGlobalCmdPipe/subprocess-16      100   1800000 ns/op   14000 B/op   180 allocs/op
pkg: hexokit/internal/tmuxmux
BenchmarkStreamMuxOpenClose-8                                      500     42000 ns/op     512 B/op     9 allocs/op
BenchmarkStreamMuxOpenClose-8                                      500     40000 ns/op     512 B/op     8 allocs/op
BenchmarkStreamMuxOpenClose-8                                      500     44000 ns/op     512 B/op    10 allocs/op
PASS
`;

  const parsed = parseGoBench(sample);
  assert.equal(parsed.length, 2);
  assert.deepEqual(parsed[0], {
    pkg: "internal/tmux",
    name: "BenchmarkFetchSessions_SubprocessVsGlobalCmdPipe/subprocess",
    ns_op: 1500000,
    b_op: 12000,
    allocs_op: 150,
  });
  assert.deepEqual(parsed[1], {
    pkg: "internal/tmuxmux",
    name: "BenchmarkStreamMuxOpenClose",
    ns_op: 42000,
    b_op: 512,
    allocs_op: 9,
  });
  assert.deepEqual(parseGoBench(""), []);
});

test("formatDelta formats signed absolute + percentage deltas and handles zero baselines safely", () => {
  assert.equal(formatDelta(100, 40, 1), "-60.0 (-60.0%)");
  assert.equal(formatDelta(50, 75, 1), "+25.0 (+50.0%)");
  assert.equal(formatDelta(0, 0, 1), "0");
  assert.equal(formatDelta(0, 12.5, 1), "+12.5");
  assert.equal(formatDelta(10, 0, 1), "-10.0 (-100.0%)");
  assert.equal(formatDelta(undefined, 10, 1), "—");
  assert.equal(formatDelta(10, NaN, 1), "—");
});

test("buildSchemaV1 assembles Contract B JSON with optional degraded WAN note", () => {
  const doc = buildSchemaV1({
    browser: {
      switch_same_session_ms: { p50: 12.3, p95: 25.4, p99: 31.1, mask_rate: 0.05 },
      board_scale: [
        {
          panes: 1,
          paint_all_ms: 80,
          daemon_rss_mb: 34.2,
          attach_procs: 1,
          pty_fds: 1,
          renderer_cpu_pct: 1.5,
          webgl_count: 1,
          dom_fallback_count: 0,
        },
      ],
    },
    goText: "pkg: hexokit/internal/tmux\nBenchmarkFoo-16 10 200 ns/op 64 B/op 2 allocs/op\n",
    meta: {
      timestamp: "2026-12-18T16:30:00Z",
      label: "baseline-main",
      git_sha: "abc1234",
      tmux_version: "tmux 3.8a-hk5",
      tmux_features: ["option-notify", "no-target", "no-pty"],
      relay_mode: "auto",
      host: { os: "linux", arch: "x64", cpus: 16 },
      wan: {
        enabled: false,
        rtt_ms: 0,
        mbit: 0,
        note: "degraded: passwordless sudo/tc unavailable",
      },
    },
  });

  assert.equal(doc.schema, 1);
  assert.equal(doc.timestamp, "2026-12-18T16:30:00Z");
  assert.equal(doc.label, "baseline-main");
  assert.equal(doc.git_sha, "abc1234");
  assert.equal(doc.tmux_version, "tmux 3.8a-hk5");
  assert.deepEqual(doc.tmux_features, ["option-notify", "no-target", "no-pty"]);
  assert.equal(doc.relay_mode, "auto");
  assert.deepEqual(doc.host, { os: "linux", arch: "x64", cpus: 16 });
  assert.equal(doc.wan.enabled, false);
  assert.equal(doc.wan.note, "degraded: passwordless sudo/tc unavailable");
  assert.equal(doc.metrics.switch_same_session_ms.p50, 12.3);
  assert.equal(doc.metrics.go_bench.length, 1);
  assert.equal(doc.metrics.echo_idle_ms, undefined);
  assert.equal(doc.metrics.outliers, undefined);
});

test("buildSchemaV1 preserves non-empty outliers and omits empty outliers arrays", () => {
  const withOutliers = buildSchemaV1({
    browser: {
      switch_isolated_ms: { p50: 45, p95: 800, p99: 1200 },
      outliers: [
        {
          workload: "switch_isolated",
          trial: 4,
          target_window_id: "@8",
          duration_ms: 1200.5,
          frames: [
            {
              rel_ms: 0.4,
              dir: "send",
              kind: "open",
              stream_id: 2,
              summary: "+0.4ms send open(@8,iso)#2",
            },
            {
              rel_ms: 1180.2,
              dir: "recv",
              kind: "data",
              bytes: 1420,
              stream_id: 2,
              summary: "+1180.2ms recv data(1420B)#2",
            },
          ],
        },
      ],
    },
  });
  assert.equal(withOutliers.metrics.outliers.length, 1);
  assert.equal(withOutliers.metrics.outliers[0].trial, 4);
  assert.equal(withOutliers.metrics.outliers[0].frames.length, 2);

  const emptyOutliers = buildSchemaV1({
    browser: {
      switch_same_session_ms: { p50: 14, p95: 20, p99: 24, mask_rate: 0 },
      outliers: [],
    },
  });
  assert.equal(emptyOutliers.metrics.outliers, undefined);
});

test("renderMarkdownReport renders board WS msg/s and KB/s rows and falls back to em-dash for older snapshots", () => {
  const legacyBefore = buildSchemaV1({
    browser: {
      board_scale: [
        {
          panes: 4,
          paint_all_ms: 800,
          daemon_rss_mb: 48.0,
          attach_procs: 4,
          pty_fds: 4,
          renderer_cpu_pct: 8.0,
          webgl_count: 0,
          dom_fallback_count: 4,
        },
      ],
    },
  });
  const afterWithWs = buildSchemaV1({
    browser: {
      board_scale: [
        {
          panes: 4,
          paint_all_ms: 720,
          daemon_rss_mb: 42.0,
          attach_procs: 0,
          pty_fds: 0,
          renderer_cpu_pct: 6.5,
          ws_msg_per_sec: 12.5,
          ws_kb_per_sec: 4.2,
          webgl_count: 0,
          dom_fallback_count: 4,
        },
      ],
    },
  });
  const beforeWithWs = buildSchemaV1({
    browser: {
      board_scale: [
        {
          panes: 4,
          paint_all_ms: 800,
          daemon_rss_mb: 48.0,
          attach_procs: 4,
          pty_fds: 4,
          renderer_cpu_pct: 8.0,
          ws_msg_per_sec: 25.0,
          ws_kb_per_sec: 8.4,
          webgl_count: 0,
          dom_fallback_count: 4,
        },
      ],
    },
  });

  const singleMd = renderMarkdownReport(afterWithWs);
  assert.match(singleMd, /\| Board 4p WS \(msg\/s\) \| 12\.5 \|/);
  assert.match(singleMd, /\| Board 4p WS \(KB\/s\) \| 4\.2 \|/);

  const compatDiffMd = renderMarkdownReport(afterWithWs, legacyBefore);
  assert.match(compatDiffMd, /\| Board 4p WS \(msg\/s\) \| — \| 12\.5 \| — \|/);
  assert.match(compatDiffMd, /\| Board 4p WS \(KB\/s\) \| — \| 4\.2 \| — \|/);

  const fullDiffMd = renderMarkdownReport(afterWithWs, beforeWithWs);
  assert.match(
    fullDiffMd,
    /\| Board 4p WS \(msg\/s\) \| 25\.0 \| 12\.5 \| -12\.5 \(-50\.0%\) \|/,
  );
  assert.match(
    fullDiffMd,
    /\| Board 4p WS \(KB\/s\) \| 8\.4 \| 4\.2 \| -4\.2 \(-50\.0%\) \|/,
  );

  // Older snapshots on both sides omit the new WS rows rather than printing empty placeholders.
  const oldSingleMd = renderMarkdownReport(legacyBefore);
  assert.doesNotMatch(oldSingleMd, /Board 4p WS/);
});

test("renderMarkdownReport supports single-run baseline, --compare Before/After/Delta, and partial --only snapshots", () => {
  const before = buildSchemaV1({
    browser: {
      switch_cross_session_ms: { p50: 120, p95: 200, p99: 240, mask_rate: 0.5 },
      board_scale: [
        {
          panes: 16,
          paint_all_ms: 1400,
          daemon_rss_mb: 98.4,
          attach_procs: 16,
          pty_fds: 16,
          renderer_cpu_pct: 12.0,
          webgl_count: 16,
          dom_fallback_count: 0,
        },
      ],
    },
    meta: {
      git_sha: "1111111",
      label: "legacy",
      tmux_version: "tmux 3.8a-hk5",
      tmux_features: ["option-notify"],
      relay_mode: "legacy",
      host: { os: "linux", arch: "x64", cpus: 16 },
      wan: { enabled: false, rtt_ms: 0, mbit: 0 },
    },
  });

  const after = buildSchemaV1({
    browser: {
      switch_cross_session_ms: { p50: 8, p95: 14, p99: 18, mask_rate: 0 },
      board_scale: [
        {
          panes: 16,
          paint_all_ms: 350,
          daemon_rss_mb: 52.0,
          attach_procs: 0,
          pty_fds: 0,
          renderer_cpu_pct: 6.0,
          webgl_count: 16,
          dom_fallback_count: 0,
        },
      ],
    },
    goText: "pkg: hexokit/internal/tmux\nBenchmarkFoo-16 10 100 ns/op 32 B/op 1 allocs/op\n",
    meta: {
      git_sha: "2222222",
      label: "mux",
      tmux_version: "tmux 3.8a-hk7",
      tmux_features: ["option-notify", "stream-mux"],
      relay_mode: "mux",
      host: { os: "linux", arch: "x64", cpus: 16 },
      wan: { enabled: false, rtt_ms: 0, mbit: 0 },
    },
  });

  const singleMd = renderMarkdownReport(before);
  assert.match(singleMd, /^### Terminal Benchmark \(`just bench-terminal`\)/);
  assert.match(singleMd, /\| Metric \| Value \|/);
  assert.match(singleMd, /\| Switch cross-session p50 \(ms\) \| 120\.0 \|/);
  assert.doesNotMatch(singleMd, /Echo idle/);

  const diffMd = renderMarkdownReport(after, before);
  assert.match(diffMd, /\| Metric \| Before \| After \| Delta \|/);
  assert.match(diffMd, /\| Switch cross-session p50 \(ms\) \| 120\.0 \| 8\.0 \| -112\.0 \(-93\.3%\) \|/);
  assert.match(diffMd, /\| Board 16p attach procs \| 16 \| 0 \| -16 \(-100\.0%\) \|/);
  assert.match(diffMd, /\| Go internal\/tmux BenchmarkFoo \(ns\/op\) \| — \| 100\.0 \| — \|/);
});

test("CLI saves Schema v1 JSON and compares two files cleanly", () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "rk-bench-report-test-"));
  try {
    const browserPath = path.join(tmpDir, "browser.json");
    const goPath = path.join(tmpDir, "go.txt");
    const metaPath = path.join(tmpDir, "meta.json");
    const outPath = path.join(tmpDir, "saved.json");

    fs.writeFileSync(
      browserPath,
      JSON.stringify({
        echo_idle_ms: { p50: 10, p95: 18, p99: 22 },
        echo_baseline_ms: 4,
        echo_tax_ms: 6,
      }),
    );
    fs.writeFileSync(
      goPath,
      "pkg: hexokit/internal/tmux\nBenchmarkCmd-8 100 500 ns/op 128 B/op 3 allocs/op\n",
    );
    fs.writeFileSync(
      metaPath,
      JSON.stringify({
        label: "cli-test",
        git_sha: "deadbeef",
        tmux_version: "tmux 3.8a-hk5",
        tmux_features: ["option-notify"],
        relay_mode: "auto",
        host: { os: "linux", arch: "x64", cpus: 8 },
        wan: { enabled: false, rtt_ms: 0, mbit: 0 },
      }),
    );

    const md = execFileSync(
      process.execPath,
      [
        REPORT_SCRIPT,
        "--browser",
        browserPath,
        "--go",
        goPath,
        "--meta",
        metaPath,
        "--save",
        outPath,
      ],
      { encoding: "utf8", timeout: 10_000 },
    );
    assert.match(md, /\| Echo run-kit tax \(ms\) \| 6\.0 \|/);
    const saved = JSON.parse(fs.readFileSync(outPath, "utf8"));
    assert.equal(saved.schema, 1);
    assert.equal(saved.label, "cli-test");
    assert.equal(saved.metrics.go_bench[0].ns_op, 500);

    const compareMd = execFileSync(
      process.execPath,
      [REPORT_SCRIPT, "--compare", outPath, "--after", outPath],
      { encoding: "utf8", timeout: 10_000 },
    );
    assert.match(compareMd, /\| Metric \| Before \| After \| Delta \|/);
    assert.match(compareMd, /\| Echo idle p50 \(ms\) \| 10\.0 \| 10\.0 \| 0\.0 \(0\.0%\) \|/);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test("buildSchemaV1 records extended metadata, detects relay/encoding fallbacks, and verifies WAN shaping", () => {
  const fullSha = "b18944e29e1070f8a87826c684bd2134825839b5";
  const tmuxSha = "5f4b3f91e9c7343f0ae13ef4fe061381e3ad032d7fccbcd8142bcee6c542e489";

  // 1) Clean mux + zstd + verified Linux hex tc WAN shaping
  const cleanWan = buildSchemaV1({
    browser: {
      transport: {
        observed_relay: "mux",
        observed_encoding: "zstd",
        terminals_sockets: 1,
        opened_mux_true: 2,
        opened_mux_false: 0,
        hello_zstd_sockets: 1,
      },
      switch_cross_session_ms: {
        p50: 14.2,
        p95: 19.8,
        p99: 22.1,
        mask_rate: 0,
        n: 20,
        min: 9.4,
        max: 22.1,
        gt_500ms: 0,
        gt_1000ms: 0,
        trials_ms: Array.from({ length: 20 }, (_, i) => 10 + i * 0.5),
        write_complete_ms: {
          p50: 8.1,
          p95: 12.3,
          p99: 14.0,
          n: 20,
          min: 5.2,
          max: 14.0,
          trials_ms: Array.from({ length: 20 }, () => 8.1),
        },
        raf_wait_ms: {
          p50: 6.1,
          p95: 11.4,
          p99: 13.8,
          n: 20,
          min: 0.4,
          max: 13.8,
          trials_ms: Array.from({ length: 20 }, () => 6.1),
        },
      },
    },
    meta: {
      git_sha: fullSha,
      git_dirty: false,
      tmux_bin: "/tmp/hk-tmux/tmux",
      tmux_sha256: tmuxSha,
      tmux_revision: "b2eb1b7504f97863175de261dd8ead21b8380305",
      tmux_version: "tmux 3.8a-hk7",
      tmux_features: ["option-notify", "stream-mux", "stream-mux-paced"],
      relay_mode: "mux",
      enc_mode: "zstd",
      wan: { enabled: true, rtt_ms: 100, mbit: 20 },
    },
    wanState: {
      port: 21102,
      requested: { enabled: true, rtt_ms: 100, mbit: 20 },
      before: "qdisc noqueue 0: root refcnt 2",
      active: [
        "qdisc prio 1: root refcnt 2 bands 3 priomap 0 0 0",
        "qdisc netem 30: parent 1:3 limit 1000 delay 50ms rate 20Mbit",
        "filter parent 1: protocol ip pref 1 u32 fh 800::800 order 2048 key ht 800 bkt 0 flowid 1:3 match 0000526e/0000ffff at 20",
        "filter parent 1: protocol ip pref 1 u32 fh 800::801 order 2049 key ht 800 bkt 0 flowid 1:3 match 526e0000/ffff0000 at 20",
      ].join("\n"),
      after: "qdisc noqueue 0: root refcnt 2",
    },
  });

  assert.equal(cleanWan.git_sha, fullSha);
  assert.equal(cleanWan.git_dirty, false);
  assert.equal(cleanWan.tmux_sha256, tmuxSha);
  assert.deepEqual(cleanWan.relay, { requested: "mux", observed: "mux", fallback: false });
  assert.deepEqual(cleanWan.encoding, { requested: "zstd", observed: "zstd", fallback: false });
  assert.equal(cleanWan.wan.enabled, true);
  assert.equal(cleanWan.wan.observed.verified, true);
  assert.equal(cleanWan.wan.observed.port, 21102);
  assert.equal(cleanWan.metrics.switch_cross_session_ms.n, 20);
  assert.equal(cleanWan.metrics.switch_cross_session_ms.trials_ms.length, 20);

  const md = renderMarkdownReport(cleanWan);
  assert.match(md, /Switch cross-session write-complete p50 \(ms\) \| 8\.1/);
  assert.match(md, /Switch cross-session rAF-wait p50 \(ms\) \| 6\.1/);
  assert.doesNotMatch(md, /Comparison Validity/);

  // 2) Missing zstd hello negotiation + unexpected legacy relay + unverified WAN
  const fallbackDoc = buildSchemaV1({
    browser: {
      transport: {
        observed_relay: "legacy",
        observed_encoding: "none",
      },
      switch_cross_session_ms: { p50: 40, p95: 60, p99: 80, mask_rate: 0 },
    },
    meta: {
      git_sha: fullSha,
      git_dirty: false,
      tmux_version: "tmux 3.8a-hk7",
      tmux_features: ["stream-mux"],
      relay_mode: "auto",
      enc_mode: "zstd",
      wan: { enabled: true, rtt_ms: 100, mbit: 20 },
    },
    wanState: {
      port: 21102,
      requested: { enabled: true, rtt_ms: 100, mbit: 20 },
      before: "qdisc noqueue 0: root",
      active: "qdisc noqueue 0: root",
      after: "qdisc noqueue 0: root",
    },
  });

  assert.equal(fallbackDoc.relay.fallback, true);
  assert.match(fallbackDoc.relay.fallback_reason, /stream-mux/);
  assert.equal(fallbackDoc.encoding.fallback, true);
  assert.match(fallbackDoc.encoding.fallback_reason, /missing zstd hello negotiation/);
  assert.equal(fallbackDoc.wan.enabled, false);
  assert.equal(fallbackDoc.wan.observed.verified, false);

  // 3) Degraded --wan regression: meta.wan.requested.enabled=true with wanState.requested.enabled=false
  const degradedWan = buildSchemaV1({
    browser: {
      switch_cross_session_ms: { p50: 45, p95: 65, p99: 85, mask_rate: 0, n: 20 },
    },
    meta: {
      git_sha: fullSha,
      git_dirty: false,
      tmux_version: "tmux 3.8a-hk7",
      tmux_features: ["stream-mux"],
      relay_mode: "mux",
      enc_mode: "zstd",
      wan: {
        enabled: false,
        rtt_ms: 0,
        mbit: 0,
        requested: { enabled: true, rtt_ms: 100, mbit: 20 },
        note: "degraded: passwordless sudo/tc unavailable",
      },
    },
    wanState: {
      port: 21102,
      requested: { enabled: false, rtt_ms: 0, mbit: 0 },
      before: "qdisc noqueue 0: root",
      active: "qdisc noqueue 0: root",
      after: "qdisc noqueue 0: root",
    },
  });

  assert.deepEqual(degradedWan.wan.requested, { enabled: true, rtt_ms: 100, mbit: 20 });
  assert.equal(degradedWan.wan.enabled, false);
  assert.equal(degradedWan.wan.observed.verified, false);
  assert.equal(degradedWan.wan.note, "degraded: passwordless sudo/tc unavailable");
  const degradedFindings = validateComparison(null, degradedWan);
  assert.ok(
    degradedFindings.some((f) => f.code === "wan_mismatch"),
    "expected validateComparison to flag wan_mismatch on degraded --wan run",
  );
});

test("renderMarkdownReport remains backward-compatible with legacy Schema v1 reference snapshots", () => {
  const legacyBefore = {
    schema: 1,
    timestamp: "2026-12-19T08:34:30Z",
    label: "wan-legacy",
    git_sha: "8b14f3cbb",
    tmux_version: "tmux 3.8a-hk7",
    tmux_features: ["option-notify", "no-target", "no-pty", "stream-mux", "stream-mux-paced"],
    relay_mode: "legacy",
    host: { os: "linux", arch: "x64", cpus: 8 },
    wan: { enabled: true, rtt_ms: 100, mbit: 20 },
    metrics: {
      switch_cross_session_ms: { p50: 150.2, p95: 170.0, p99: 185.0, mask_rate: 0 },
      echo_idle_ms: { p50: 113.6, p95: 136.59, p99: 206.51 },
    },
  };
  const legacyAfter = {
    ...legacyBefore,
    label: "wan-mux",
    relay_mode: "mux",
    metrics: {
      switch_cross_session_ms: { p50: 147.25, p95: 153.11, p99: 159.42, mask_rate: 0 },
      echo_idle_ms: { p50: 110.0, p95: 130.0, p99: 190.0 },
    },
  };

  const md = renderMarkdownReport(legacyAfter, legacyBefore);
  assert.match(md, /\| Switch cross-session p50 \(ms\) \| 150\.2 \| 147\.3 \| -2\.9 \(-2\.0%\) \|/);
  assert.doesNotMatch(md, /write-complete/);
  assert.doesNotMatch(md, /rAF-wait/);
  assert.doesNotMatch(md, /Comparison Validity/);
});

test("validateComparison detects every invalid comparison condition and CLI --strict exits non-zero", () => {
  const base = buildSchemaV1({
    browser: {
      switch_cross_session_ms: { p50: 10, p95: 15, p99: 20, mask_rate: 0, n: 20 },
    },
    meta: {
      git_sha: "b18944e29e1070f8a87826c684bd2134825839b5",
      git_dirty: false,
      tmux_sha256: "aaaa",
      tmux_version: "tmux 3.8a-hk7",
      tmux_features: ["stream-mux"],
      relay_mode: "mux",
      enc_mode: "zstd",
      observed_relay: "mux",
      observed_encoding: "zstd",
      host: { os: "linux", arch: "x64", cpus: 8 },
      wan: { enabled: false, rtt_ms: 0, mbit: 0 },
    },
  });

  const broken = buildSchemaV1({
    browser: {
      echo_idle_ms: { p50: 5, p95: 8, p99: 9, n: 0 },
    },
    meta: {
      git_sha: "unknown",
      git_dirty: true,
      tmux_sha256: "bbbb",
      tmux_version: "tmux 3.8a-hk5",
      tmux_features: ["option-notify"],
      relay_mode: "mux",
      enc_mode: "zstd",
      observed_relay: "legacy",
      observed_encoding: "none",
      host: { os: "linux", arch: "arm64", cpus: 4 },
      wan: { enabled: true, rtt_ms: 100, mbit: 20 },
    },
  });

  const findings = validateComparison(base, broken);
  const codes = new Set(findings.map((f) => f.code));
  for (const expected of [
    "dirty_tree",
    "unknown_sha",
    "wan_mismatch",
    "relay_fallback",
    "encoding_fallback",
    "tmux_mismatch",
    "host_mismatch",
    "missing_samples",
  ]) {
    assert.ok(codes.has(expected), `expected finding code ${expected}, got ${[...codes].join(",")}`);
  }

  const md = renderMarkdownReport(broken, base);
  assert.match(md, /#### Comparison Validity/);
  assert.match(md, /`dirty_tree`/);
  assert.match(md, /`encoding_fallback`/);

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "rk-bench-strict-"));
  try {
    const baseFile = path.join(tmpDir, "base.json");
    const brokenFile = path.join(tmpDir, "broken.json");
    fs.writeFileSync(baseFile, JSON.stringify(base));
    fs.writeFileSync(brokenFile, JSON.stringify(broken));
    let exitedNonZero = false;
    try {
      execFileSync(
        process.execPath,
        [REPORT_SCRIPT, "--compare", baseFile, "--after", brokenFile, "--strict"],
        { encoding: "utf8", stdio: "pipe", timeout: 10_000 },
      );
    } catch (err) {
      exitedNonZero = err.status !== 0;
    }
    assert.equal(exitedNonZero, true);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test("renderMarkdownReport renders side-by-side click-to-buffer vs animation-frame table with G2 verdict note when write_complete_ms is present", () => {
  const before = buildSchemaV1({
    browser: {
      switch_cross_session_ms: {
        p50: 66.5,
        p95: 77.4,
        p99: 78.3,
        mask_rate: 0,
        n: 20,
        write_complete_ms: { p50: 54.2, p95: 63.7, p99: 69.2, n: 20 },
        raf_wait_ms: { p50: 12.6, p95: 16.6, p99: 17.4, n: 20 },
      },
    },
    meta: {
      git_sha: "1111111111111111111111111111111111111111",
      git_dirty: false,
      tmux_version: "tmux 3.8a-hk7",
      tmux_features: ["stream-mux", "stream-mux-paced"],
      relay_mode: "mux",
      enc_mode: "zstd",
      observed_relay: "mux",
      observed_encoding: "zstd",
      host: { os: "linux", arch: "x64", cpus: 8 },
      wan: { enabled: false, rtt_ms: 0, mbit: 0 },
    },
  });

  const after = buildSchemaV1({
    browser: {
      switch_cross_session_ms: {
        p50: 27.3,
        p95: 35.2,
        p99: 36.1,
        mask_rate: 0,
        n: 20,
        write_complete_ms: { p50: 6.2, p95: 8.2, p99: 8.4, n: 20 },
        raf_wait_ms: { p50: 21.1, p95: 27.0, p99: 27.7, n: 20 },
      },
    },
    meta: {
      git_sha: "2222222222222222222222222222222222222222",
      git_dirty: false,
      tmux_version: "tmux 3.8a-hk7",
      tmux_features: ["stream-mux", "stream-mux-paced"],
      relay_mode: "mux",
      enc_mode: "zstd",
      observed_relay: "mux",
      observed_encoding: "zstd",
      host: { os: "linux", arch: "x64", cpus: 8 },
      wan: { enabled: false, rtt_ms: 0, mbit: 0 },
    },
  });

  const single = renderMarkdownReport(after);
  assert.match(single, /#### Switch Latency Measures \(Click-to-Buffer vs Animation-Frame\)/);
  assert.match(single, /\| Cross-session \(G2\) \| 6\.2 \/ 8\.2 \/ 8\.4 \| 27\.3 \/ 35\.2 \/ 36\.1 \| 21\.1 \/ 27\.0 \|/);
  assert.match(single, /Original G2 verdict uses the animation-frame click-to-target-glyph metric/);

  const diff = renderMarkdownReport(after, before);
  assert.match(diff, /\| Cross-session \(G2\) \(Before\) \| 54\.2 \/ 63\.7 \/ 69\.2 \| 66\.5 \/ 77\.4 \/ 78\.3 \| 12\.6 \/ 16\.6 \|/);
  assert.match(diff, /\| Cross-session \(G2\) \(After\) \| 6\.2 \/ 8\.2 \/ 8\.4 \| 27\.3 \/ 35\.2 \/ 36\.1 \| 21\.1 \/ 27\.0 \|/);
});

test("buildSchemaV1, renderMarkdownReport, and validateComparison handle surface-echo and surfaces schemas without mixing legacy echo", () => {
  const mkMeta = (label, relay, enc) => ({
    git_sha: "4e0573c36db33d0d5d9ca8ba89b289ff9700a5a0",
    git_dirty: false,
    tmux_sha256: "5f4b3f91e9c7343f0ae13ef4fe061381e3ad032d7fccbcd8142bcee6c542e489",
    tmux_version: "tmux 3.8a-hk7",
    tmux_features: ["option-notify", "stream-mux", "stream-mux-paced"],
    relay_mode: relay,
    enc_mode: enc,
    observed_relay: relay,
    observed_encoding: enc,
    label,
    host: { os: "linux", arch: "x64", cpus: 8 },
    wan: { enabled: false, rtt_ms: 0, mbit: 0 },
  });

  const before = buildSchemaV1({
    browser: {
      surface_echo_idle_ms: { p50: 21.0, p95: 32.0, p99: 38.0, n: 30 },
      surface_echo_baseline_ms: 4.5,
      surface_echo_tax_ms: 16.5,
      surface_echo_under_flood_ms: { p50: 35.0, p95: 60.0, p99: 75.0, n: 25 },
      surfaces_scale: [
        {
          surfaces: 4,
          focus_tile_index: 0,
          cold_open_ms: 210.4,
          daemon_rss_mb: 44.0,
          attach_procs: 0,
          pty_fds: 0,
          webgl_count: 4,
          canvas_count: 0,
          dom_fallback_count: 0,
          webgl_context_losses: 0,
          idle: { renderer_cpu_pct: 0.6, ws_kb_per_sec: 0.1 },
          mixed: {
            renderer_cpu_pct: 6.4,
            ws_kb_per_sec: 14.0,
            focused_echo_ms: { p50: 22.0, p95: 34.0, p99: 41.0, n: 80 },
            worst_neighbor_update_p99_ms: 26.5,
            total_missing_markers: 0,
          },
          valid: true,
          failures: [],
        },
      ],
      surfaces_stress: {
        flooding_neighbor: [
          {
            surfaces: 4,
            focused_echo_ms: { p99: 82.0, n: 20 },
            worst_neighbor_update_p99_ms: 33.0,
            renderer_cpu_pct: 18.0,
            ws_kb_per_sec: 420.0,
            valid: true,
            failures: [],
          },
        ],
        all_redraw: [
          {
            surfaces: 4,
            wall_ms: 5100.0,
            renderer_cpu_pct: 42.0,
            raf_p99_ms: 21.0,
            ws_kb_per_sec: 190.0,
            valid: true,
            failures: [],
          },
        ],
      },
    },
    meta: mkMeta("r1-A", "legacy", "none"),
  });

  const after = buildSchemaV1({
    browser: {
      surface_echo_idle_ms: { p50: 19.0, p95: 28.0, p99: 34.0, n: 30 },
      surface_echo_baseline_ms: 4.5,
      surface_echo_tax_ms: 14.5,
      surface_echo_under_flood_ms: { p50: 29.0, p95: 48.0, p99: 58.0, n: 25 },
      surfaces_scale: [
        {
          surfaces: 4,
          focus_tile_index: 0,
          cold_open_ms: 180.0,
          daemon_rss_mb: 39.5,
          attach_procs: 0,
          pty_fds: 0,
          webgl_count: 4,
          canvas_count: 0,
          dom_fallback_count: 0,
          webgl_context_losses: 0,
          idle: { renderer_cpu_pct: 0.4, ws_kb_per_sec: 0.1 },
          mixed: {
            renderer_cpu_pct: 5.0,
            ws_kb_per_sec: 6.0,
            focused_echo_ms: { p50: 18.0, p95: 27.0, p99: 33.0, n: 80 },
            worst_neighbor_update_p99_ms: 19.5,
            total_missing_markers: 0,
          },
          valid: true,
          failures: [],
        },
      ],
      surfaces_stress: {
        flooding_neighbor: [
          {
            surfaces: 4,
            focused_echo_ms: { p99: 54.0, n: 20 },
            worst_neighbor_update_p99_ms: 22.0,
            renderer_cpu_pct: 14.0,
            ws_kb_per_sec: 110.0,
            valid: true,
            failures: [],
          },
        ],
        all_redraw: [
          {
            surfaces: 4,
            wall_ms: 5020.0,
            renderer_cpu_pct: 36.0,
            raf_p99_ms: 17.5,
            ws_kb_per_sec: 70.0,
            valid: true,
            failures: [],
          },
        ],
      },
    },
    meta: mkMeta("r1-D", "mux", "zstd"),
  });

  const md = renderMarkdownReport(after, before);
  assert.match(md, /\| Surface echo idle p50 \(ms\) \| 21\.0 \| 19\.0 \| -2\.0 \(-9\.5%\) \|/);
  assert.match(md, /\| Surface echo under flood p99 \(ms\) \| 75\.0 \| 58\.0 \| -17\.0 \(-22\.7%\) \|/);
  assert.match(md, /\| Surfaces 4p cold open \(ms\) \| 210\.4 \| 180\.0 \|/);
  assert.match(md, /\| Surfaces 4p worst neighbor p99 \(ms\) \| 26\.5 \| 19\.5 \|/);
  assert.match(md, /\| Surfaces 4p valid \| true \| true \| — \|/);
  assert.match(md, /\| Surfaces stress 4p flood-neighbor focused echo p99 \(ms\) \| 82\.0 \| 54\.0 \|/);
  assert.match(md, /\| Surfaces stress 4p all-redraw wall \(ms\) \| 5100\.0 \| 5020\.0 \|/);
  assert.doesNotMatch(md, /Comparison Validity/);

  // Cross-schema comparison between legacy `echo_*` and new `surface_echo_*` must not pool/compare silently.
  const legacyOnly = buildSchemaV1({
    browser: {
      echo_idle_ms: { p50: 20.0, p95: 30.0, p99: 35.0, n: 30 },
      echo_under_flood_ms: { p50: 40.0, p95: 55.0, p99: 70.0, n: 25 },
    },
    meta: mkMeta("legacy-echo", "legacy", "none"),
  });
  const crossFindings = validateComparison(legacyOnly, after);
  assert.ok(crossFindings.some((f) => f.code === "missing_samples"));

  // Failed surface health trips surfaces_failure validation.
  const invalidSurf = buildSchemaV1({
    browser: {
      surfaces_scale: [
        {
          surfaces: 4,
          valid: false,
          failures: [{ kind: "stalled", tile_index: 2, leaf_id: "@9/tty", window_id: "@9", detail: "stalled" }],
          mixed: { focused_echo_ms: { p50: 18, p95: 25, p99: 30, n: 80 } },
        },
      ],
    },
    meta: mkMeta("bad-surf", "mux", "zstd"),
  });
  const invalidFindings = validateComparison(null, invalidSurf);
  assert.ok(invalidFindings.some((f) => f.code === "surfaces_failure"));
});

test("evaluateSurfaceHealth catches stalled, misrouted, blank, hidden, and overlapping tiles while passing clean 16-tile split", () => {
  assert.equal(buildCanonicalSurfaceLayout([]), "tty");
  assert.equal(buildCanonicalSurfaceLayout(["@2"]), "h(tty,@2/tty)");
  assert.equal(
    buildCanonicalSurfaceLayout(["@2", "@3", "@4"]),
    "v(h(tty,@2/tty),h(@3/tty,@4/tty))",
  );

  // Clean 4-tile layout passes with prefix-safe markers (including 1 vs 10 check).
  const cleanTiles = [
    {
      tile_index: 0,
      leaf_id: "tty",
      window_id: "@1",
      expected_marker: "BENCH_SURF_00_READY",
      visible: true,
      rect: { x: 240, y: 40, width: 510, height: 370 },
      buffer_text: "BENCH_SURF_00_READY\nx\no",
      is_focused: true,
      expected_keys: 80,
      observed_keys: 80,
    },
    {
      tile_index: 1,
      leaf_id: "@2/tty",
      window_id: "@2",
      expected_marker: "BENCH_SURF_01_READY",
      visible: true,
      rect: { x: 756, y: 40, width: 510, height: 370 },
      buffer_text: "BENCH_SURF_01_READY\nBENCH_UPD_01_10",
      expected_updates: 10,
      observed_updates: 10,
      missing_markers: 0,
    },
    {
      tile_index: 10,
      leaf_id: "@11/tty",
      window_id: "@11",
      expected_marker: "BENCH_SURF_10_READY",
      visible: true,
      rect: { x: 240, y: 416, width: 510, height: 370 },
      buffer_text: "BENCH_SURF_10_READY\nBENCH_UPD_10_10",
      expected_updates: 10,
      observed_updates: 10,
      missing_markers: 0,
    },
  ];
  const clean = evaluateSurfaceHealth({ viewport: { width: 1280, height: 800 }, tiles: cleanTiles });
  assert.equal(clean.valid, true);
  assert.deepEqual(clean.failures, []);

  // 1) Deliberately stalled neighbor
  const stalled = evaluateSurfaceHealth({
    viewport: { width: 1280, height: 800 },
    tiles: [
      cleanTiles[0],
      { ...cleanTiles[1], observed_updates: 0, missing_markers: 10 },
      cleanTiles[2],
    ],
  });
  assert.equal(stalled.valid, false);
  assert.ok(stalled.failures.some((f) => f.kind === "stalled" && f.tile_index === 1));

  // 2) Deliberately misrouted marker (tile 1 renders tile 10's marker)
  const misrouted = evaluateSurfaceHealth({
    viewport: { width: 1280, height: 800 },
    tiles: [
      cleanTiles[0],
      { ...cleanTiles[1], buffer_text: "BENCH_SURF_10_READY\n" },
      cleanTiles[2],
    ],
  });
  assert.equal(misrouted.valid, false);
  assert.ok(misrouted.failures.some((f) => f.kind === "misrouted" && f.tile_index === 1));

  // 3) Blank, hidden, and overlapping tiles
  const brokenLayout = evaluateSurfaceHealth({
    viewport: { width: 1280, height: 800 },
    tiles: [
      { ...cleanTiles[0], buffer_text: "   \n  " },
      { ...cleanTiles[1], visible: false, rect: { x: 0, y: 0, width: 0, height: 0 } },
      { ...cleanTiles[2], rect: { x: 240, y: 40, width: 510, height: 370 } },
      {
        tile_index: 3,
        leaf_id: "@4/tty",
        window_id: "@4",
        expected_marker: "BENCH_SURF_03_READY",
        visible: true,
        rect: { x: 300, y: 80, width: 510, height: 370 },
        buffer_text: "BENCH_SURF_03_READY",
      },
    ],
  });
  assert.equal(brokenLayout.valid, false);
  const kinds = new Set(brokenLayout.failures.map((f) => f.kind));
  assert.ok(kinds.has("blank"));
  assert.ok(kinds.has("hidden"));
  assert.ok(kinds.has("overlap"));
});

test("mergeSchemaV1Docs and CLI --merge combine per-unit snapshots cleanly with provenance", () => {
  const mkMeta = (label) => ({
    timestamp: "2026-12-21T08:00:00Z",
    label,
    git_sha: "0bef1798b0000000000000000000000000000000",
    git_dirty: false,
    tmux_sha256: "5f4b3f91e9c7343f0ae13ef4fe061381e3ad032d7fccbcd8142bcee6c542e489",
    tmux_version: "tmux 3.8a-hk7",
    tmux_features: ["option-notify", "stream-mux", "stream-mux-paced"],
    relay_mode: "mux",
    enc_mode: "zstd",
    observed_relay: "mux",
    observed_encoding: "zstd",
    host: { os: "linux", arch: "x64", cpus: 8 },
    wan: { enabled: false, rtt_ms: 0, mbit: 0 },
  });

  const uCore = buildSchemaV1({
    browser: {
      switch_cross_session_ms: { p50: 14, p95: 19, p99: 22, mask_rate: 0, n: 20 },
      surface_echo_idle_ms: { p50: 20, p95: 30, p99: 35, n: 30 },
    },
    meta: mkMeta("local-r2-D-core"),
  });
  const u16 = buildSchemaV1({
    browser: {
      surfaces_scale: [
        { surfaces: 16, cold_open_ms: 1900, valid: true, failures: [], mixed: { focused_echo_ms: { n: 80, p50: 22, p95: 40, p99: 60 } } },
      ],
      surfaces_stress: {
        flooding_neighbor: [{ surfaces: 16, focused_echo_ms: { p99: 55, n: 20 }, valid: true, failures: [] }],
        all_redraw: [{ surfaces: 16, wall_ms: 5100, valid: true, failures: [] }],
      },
    },
    meta: mkMeta("local-r2-D-surfaces-16"),
  });
  const u1 = buildSchemaV1({
    browser: {
      surfaces_scale: [
        { surfaces: 1, cold_open_ms: 150, valid: true, failures: [], mixed: { focused_echo_ms: { n: 80, p50: 19, p95: 25, p99: 30 } } },
      ],
      surfaces_stress: {
        flooding_neighbor: [],
        all_redraw: [{ surfaces: 1, wall_ms: 5010, valid: true, failures: [] }],
      },
    },
    meta: mkMeta("local-r2-D-surfaces-1"),
  });

  const merged = mergeSchemaV1Docs([uCore, u16, u1], { label: "local-r2-D-mux-zstd" });
  assert.equal(merged.label, "local-r2-D-mux-zstd");
  assert.equal(merged.units.length, 3);
  assert.deepEqual(
    merged.metrics.surfaces_scale.map((s) => s.surfaces),
    [1, 16],
  );
  assert.deepEqual(
    merged.metrics.surfaces_stress.all_redraw.map((s) => s.surfaces),
    [1, 16],
  );
  assert.equal(merged.metrics.switch_cross_session_ms.n, 20);
  assert.equal(merged.metrics.surface_echo_idle_ms.n, 30);

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "rk-bench-merge-"));
  try {
    const f1 = path.join(tmpDir, "u1.json");
    const f2 = path.join(tmpDir, "u2.json");
    const out = path.join(tmpDir, "merged.json");
    fs.writeFileSync(f1, JSON.stringify(uCore));
    fs.writeFileSync(f2, JSON.stringify(u1));
    const md = execFileSync(
      process.execPath,
      [REPORT_SCRIPT, "--merge", f1, "--merge", f2, "--label", "cli-merged", "--save", out],
      { encoding: "utf8", timeout: 10_000 },
    );
    assert.match(md, /\| Surfaces 1p cold open \(ms\) \| 150\.0 \|/);
    const saved = JSON.parse(fs.readFileSync(out, "utf8"));
    assert.equal(saved.label, "cli-merged");
    assert.equal(saved.units.length, 2);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});
