import { describe, expect, it } from "vitest";
import type { PlanDetail, PlanIssue } from "@/api/client";
import { extractIssueArtifacts, extractPlanArtifacts } from "./plan-artifacts";

describe("extractPlanArtifacts", () => {
  it("extracts repo-relative HTML and Markdown paths mapped to /api/plans/{slug}/artifacts/*", () => {
    const out = extractPlanArtifacts({
      planSlug: "7ecdbd410aff",
      defaultRepo: "hexokit",
      sources: [
        {
          sourceKey: "SHL-20",
          text: [
            "Design study at `docs/wiki/host-operator-studies.html`.",
            "See also [Notes](docs/specs/plan-to-plan/design-mock.md#s2).",
          ].join("\n"),
        },
      ],
    });

    expect(out).toEqual([
      {
        label: "host-operator-studies.html",
        displayPath: "docs/wiki/host-operator-studies.html",
        previewUrl:
          "/api/plans/7ecdbd410aff/artifacts/docs/wiki/host-operator-studies.html?repo=hexokit&source=SHL-20",
        sourceKey: "SHL-20",
        sameOrigin: true,
      },
      {
        label: "Notes",
        displayPath: "docs/specs/plan-to-plan/design-mock.md",
        previewUrl:
          "/api/plans/7ecdbd410aff/artifacts/docs/specs/plan-to-plan/design-mock.md?repo=hexokit&source=SHL-20#s2",
        sourceKey: "SHL-20",
        sameOrigin: true,
      },
    ]);
  });

  it("extracts /present/, /files/, and /proxy/ same-origin URLs and rewrites self-origin URLs", () => {
    const out = extractPlanArtifacts({
      planSlug: "7ecdbd410aff",
      selfOrigins: ["https://mbp.tail.ts.net"],
      sources: [
        {
          sourceKey: "SHL-20",
          text: [
            "Presented: /present/ws/abcdef12/study.html",
            "Uploaded: `/files/upload-1.html`",
            "Canonical: https://mbp.tail.ts.net/present/ws/abcdef12/alt.html?v=2#s4",
            "External: https://example.com/report.html",
          ].join("\n"),
        },
      ],
    });

    expect(out).toEqual([
      {
        label: "study.html",
        displayPath: "/present/ws/abcdef12/study.html",
        previewUrl: "/present/ws/abcdef12/study.html",
        sourceKey: "SHL-20",
        sameOrigin: true,
      },
      {
        label: "upload-1.html",
        displayPath: "/files/upload-1.html",
        previewUrl: "/files/upload-1.html",
        sourceKey: "SHL-20",
        sameOrigin: true,
      },
      {
        label: "alt.html",
        displayPath: "/present/ws/abcdef12/alt.html?v=2#s4",
        previewUrl: "/present/ws/abcdef12/alt.html?v=2#s4",
        sourceKey: "SHL-20",
        sameOrigin: true,
      },
      {
        label: "report.html",
        displayPath: "https://example.com/report.html",
        previewUrl: "https://example.com/report.html",
        sourceKey: "SHL-20",
        sameOrigin: false,
      },
    ]);
  });

  it("deduplicates by previewUrl across sources and ignores traversal, non-doc tokens, and unsafe schemes", () => {
    const out = extractPlanArtifacts({
      planSlug: "7ecdbd410aff",
      sources: [
        {
          sourceKey: "SHL-20",
          text: [
            "Good: docs/wiki/study.html.",
            "Dup: [Study link](docs/wiki/study.html)",
            "Traversal: ../secret.html docs/../../etc/passwd.html docs/%2e%2e/secret.html",
            "Non-doc: `app/backend/api/plans.go` `README.md`",
            "Unsafe: [xss](javascript:alert(1)/foo.html) http://external.example/insecure.html",
          ].join("\n"),
        },
        {
          sourceKey: "SHL-22",
          text: "Repeated again: `docs/wiki/study.html`",
        },
      ],
    });

    expect(out).toHaveLength(1);
    expect(out[0]).toMatchObject({
      label: "study.html",
      displayPath: "docs/wiki/study.html",
      previewUrl: "/api/plans/7ecdbd410aff/artifacts/docs/wiki/study.html?source=SHL-20",
      sourceKey: "SHL-20",
      sameOrigin: true,
    });
  });

  it("prefers per-source repo over defaultRepo and preserves existing query params and explicit source", () => {
    const out = extractPlanArtifacts({
      planSlug: "7ecdbd410aff",
      defaultRepo: "hexokit",
      sources: [
        {
          sourceKey: "SHL-30",
          repo: "shll-cli",
          text: "See docs/design.md?v=2#intro",
        },
        {
          sourceKey: "SHL-31",
          text: "Explicit: docs/other.md?source=SHL-99&raw=1#end",
        },
        {
          text: "No source: docs/plain.md",
        },
      ],
    });
    expect(out[0]?.previewUrl).toBe(
      "/api/plans/7ecdbd410aff/artifacts/docs/design.md?v=2&repo=shll-cli&source=SHL-30#intro",
    );
    expect(out[1]?.previewUrl).toBe(
      "/api/plans/7ecdbd410aff/artifacts/docs/other.md?source=SHL-99&raw=1&repo=hexokit#end",
    );
    expect(out[2]?.previewUrl).toBe(
      "/api/plans/7ecdbd410aff/artifacts/docs/plain.md?repo=hexokit",
    );
    expect(out[2]?.sourceKey).toBeUndefined();
  });
});

describe("extractIssueArtifacts", () => {
  const upstream: PlanIssue = {
    identifier: "SHL-20",
    title: "Design study",
    url: "https://linear.app/x/issue/SHL-20",
    kind: "prototype",
    repo: "hexokit",
    canonical_state: "Done",
    result: {
      comment_id: "c-20",
      body: "Approved study: `docs/wiki/host-operator-studies.html`",
      hash: "abc123",
      updated_at: "2026-12-26T10:00:00Z",
    },
    tabs: [],
    pr: null,
  };

  const gate: PlanIssue = {
    identifier: "SHL-21",
    title: "Approve study",
    url: "https://linear.app/x/issue/SHL-21",
    description: "Review upstream study",
    kind: "gate",
    canonical_state: "Ready",
    blocked_by: ["SHL-20"],
    tabs: [],
    pr: null,
  };

  const build: PlanIssue = {
    ...gate,
    identifier: "SHL-24",
    kind: "build",
    description: "Implement docs/wiki/host-operator-studies.html",
  };

  const detail: PlanDetail = {
    project: {
      slug_id: "7ecdbd410aff",
      name: "Host Operator",
      url: "https://linear.app/x/project/7ecdbd410aff",
      policy: {
        authority: "build",
        merge_mode: "merge-auto",
        review_cap: 2,
        default_repo: "hexokit",
      },
    },
    workspaces: ["hexokit"],
    issues: [upstream, gate, build],
    clear_queue: [],
    hitl_quiescent: false,
    plan_complete: false,
  };

  it("extracts upstream ## Result artifacts for gate and decision issues, and skips build issues", () => {
    const gateArtifacts = extractIssueArtifacts(detail, gate);
    expect(gateArtifacts).toHaveLength(1);
    expect(gateArtifacts[0]?.sourceKey).toBe("SHL-20");

    expect(extractIssueArtifacts(detail, build)).toEqual([]);
  });
});
