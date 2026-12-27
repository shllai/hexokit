import { safeHttpUrl, type BlockerCard, type PlanDetail, type PlanIssue } from "@/api/client";
import { rewriteSelfOriginUrl } from "@/lib/web-url";

export interface PlanArtifactSource {
  text: string;
  sourceKey?: string;
  repo?: string;
}

export interface PlanArtifact {
  label: string;
  displayPath: string;
  previewUrl: string;
  sourceKey?: string;
  sameOrigin: boolean;
}

export interface ExtractPlanArtifactsOptions {
  planSlug: string;
  sources: ReadonlyArray<PlanArtifactSource>;
  defaultRepo?: string;
  selfOrigins?: ReadonlyArray<string | null | undefined>;
}

const DOC_EXT_RE = /\.(?:html|htm|md|markdown|pdf)$/i;
const EXTERNAL_DOC_EXT_RE = /\.(?:html|htm|pdf)$/i;
const REPO_REL_PATH_RE =
  /^(?:\.\/)?(?:[A-Za-z0-9_.-]+\/)+[A-Za-z0-9_.-]+\.(?:html|htm|md|markdown|pdf)(?:[?#][^\s<>"')`\]]*)?$/;
const SCHEME_PREFIX_RE = /^[A-Za-z][A-Za-z0-9+.-]*:/;

// Single-pass token scanner preserving source order:
// 1-2: Markdown links [label](target)
// 3:   Inline code `...`
// 4:   Bare http(s):// URLs
// 5:   Bare same-origin /present/, /files/, /proxy/ URLs
// 6:   Bare path-qualified repo-relative doc paths
const ARTIFACT_TOKEN_RE =
  /\[([^\]]*)\]\(([^)\s]+)\)|`([^`\n]+)`|(https?:\/\/[^\s<>"')`\]]+)|(\/(?:present|files|proxy)\/[^\s<>"')`\]]+)|((?:\.\/)?(?:[A-Za-z0-9_.-]+\/)+[A-Za-z0-9_.-]+\.(?:html|htm|md|markdown|pdf)(?:[?#][^\s<>"')`\]]*)?)/g;

function stripTrailingPunctuation(token: string): string {
  return token.replace(/[.,;:!?)'"\]]+$/, "");
}

function hasTraversalSegment(raw: string): boolean {
  const pathOnly = raw.split(/[?#]/, 1)[0];
  const check = (value: string) =>
    value.split(/[/\\]/).some((seg) => seg === "..");
  if (check(pathOnly)) return true;
  try {
    const decoded = decodeURIComponent(pathOnly);
    if (check(decoded)) return true;
  } catch {
    return true;
  }
  return false;
}

function basenameOf(path: string): string {
  const clean = path.split(/[?#]/, 1)[0].replace(/\/+$/, "");
  const idx = clean.lastIndexOf("/");
  const base = idx >= 0 ? clean.slice(idx + 1) : clean;
  return base || path;
}

function encodeRepoPath(relPath: string): string {
  return relPath
    .split("/")
    .filter((seg) => seg.length > 0 && seg !== ".")
    .map((seg) => encodeURIComponent(seg))
    .join("/");
}

function defaultSelfOrigins(): Array<string | null> {
  if (typeof window !== "undefined" && window.location?.origin) {
    return [window.location.origin];
  }
  return [];
}

function classifyCandidate(
  rawToken: string,
  explicitLabel: string | undefined,
  planSlug: string,
  repo: string,
  sourceKey: string | undefined,
  selfOrigins: ReadonlyArray<string | null | undefined>,
): PlanArtifact | null {
  const trimmed = rawToken.trim();
  if (!trimmed || hasTraversalSegment(trimmed)) return null;

  const rewritten = rewriteSelfOriginUrl(trimmed, selfOrigins);
  const labelFromExplicit = explicitLabel?.trim() || undefined;

  if (
    rewritten.startsWith("/present/") ||
    rewritten.startsWith("/files/") ||
    rewritten.startsWith("/proxy/")
  ) {
    return {
      label: labelFromExplicit || basenameOf(rewritten),
      displayPath: rewritten,
      previewUrl: rewritten,
      sourceKey,
      sameOrigin: true,
    };
  }

  if (/^https?:\/\//i.test(rewritten)) {
    const safe = safeHttpUrl(rewritten);
    if (!safe) return null;
    try {
      const parsed = new URL(safe);
      if (parsed.protocol !== "https:") return null;
      if (!EXTERNAL_DOC_EXT_RE.test(parsed.pathname)) return null;
      return {
        label: labelFromExplicit || basenameOf(parsed.pathname),
        displayPath: safe,
        previewUrl: safe,
        sourceKey,
        sameOrigin: false,
      };
    } catch {
      return null;
    }
  }

  if (SCHEME_PREFIX_RE.test(rewritten) || rewritten.startsWith("/") || rewritten.startsWith("~")) {
    return null;
  }

  if (!REPO_REL_PATH_RE.test(rewritten)) return null;

  const hashIdx = rewritten.indexOf("#");
  const withoutHash = hashIdx >= 0 ? rewritten.slice(0, hashIdx) : rewritten;
  const fragment = hashIdx >= 0 ? rewritten.slice(hashIdx) : "";
  const queryIdx = withoutHash.indexOf("?");
  const rawPath = queryIdx >= 0 ? withoutHash.slice(0, queryIdx) : withoutHash;
  const rawQuery = queryIdx >= 0 ? withoutHash.slice(queryIdx + 1) : "";

  const normalizedRel = rawPath.replace(/^\.\//, "");
  if (!DOC_EXT_RE.test(normalizedRel) || hasTraversalSegment(normalizedRel)) {
    return null;
  }

  const encodedPath = encodeRepoPath(normalizedRel);
  if (!encodedPath) return null;

  const trimmedSource = sourceKey?.trim() || undefined;
  const params = new URLSearchParams(rawQuery);
  if (repo && !params.has("repo")) {
    params.set("repo", repo);
  }
  if (trimmedSource && !params.has("source")) {
    params.set("source", trimmedSource);
  }
  const qs = params.toString();
  const previewUrl = `/api/plans/${encodeURIComponent(planSlug)}/artifacts/${encodedPath}${qs ? `?${qs}` : ""}${fragment}`;

  return {
    label: labelFromExplicit || basenameOf(normalizedRel),
    displayPath: normalizedRel,
    previewUrl,
    sourceKey: trimmedSource,
    sameOrigin: true,
  };
}

function artifactDedupeKey(artifact: PlanArtifact): string {
  if (!artifact.previewUrl.startsWith("/api/plans/")) {
    return artifact.previewUrl;
  }
  const hashIdx = artifact.previewUrl.indexOf("#");
  const withoutHash = hashIdx >= 0 ? artifact.previewUrl.slice(0, hashIdx) : artifact.previewUrl;
  const fragment = hashIdx >= 0 ? artifact.previewUrl.slice(hashIdx) : "";
  const queryIdx = withoutHash.indexOf("?");
  if (queryIdx < 0) return artifact.previewUrl;
  const basePath = withoutHash.slice(0, queryIdx);
  const params = new URLSearchParams(withoutHash.slice(queryIdx + 1));
  params.delete("source");
  const qs = params.toString();
  return `${basePath}${qs ? `?${qs}` : ""}${fragment}`;
}

export function extractPlanArtifacts(opts: ExtractPlanArtifactsOptions): PlanArtifact[] {
  if (!opts.planSlug) return [];
  const effectiveSelfOrigins = opts.selfOrigins ?? defaultSelfOrigins();
  const seen = new Set<string>();
  const out: PlanArtifact[] = [];

  const pushIfValid = (
    token: string,
    explicitLabel: string | undefined,
    source: PlanArtifactSource,
  ) => {
    const repo = source.repo?.trim() || opts.defaultRepo?.trim() || "";
    const artifact = classifyCandidate(
      token,
      explicitLabel,
      opts.planSlug,
      repo,
      source.sourceKey,
      effectiveSelfOrigins,
    );
    const key = artifact ? artifactDedupeKey(artifact) : "";
    if (!artifact || seen.has(key)) return;
    seen.add(key);
    out.push(artifact);
  };

  for (const source of opts.sources) {
    if (!source.text) continue;
    ARTIFACT_TOKEN_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = ARTIFACT_TOKEN_RE.exec(source.text)) !== null) {
      if (match[2] !== undefined) {
        pushIfValid(match[2], match[1], source);
      } else if (match[3] !== undefined) {
        const inner = match[3].trim();
        for (const part of inner.split(/\s+/)) {
          const cleaned = stripTrailingPunctuation(part);
          if (cleaned) pushIfValid(cleaned, undefined, source);
        }
      } else if (match[4] !== undefined) {
        pushIfValid(stripTrailingPunctuation(match[4]), undefined, source);
      } else if (match[5] !== undefined) {
        pushIfValid(stripTrailingPunctuation(match[5]), undefined, source);
      } else if (match[6] !== undefined) {
        const idx = match.index;
        const prevChar = idx > 0 ? source.text[idx - 1] : "";
        // Bare repo-relative paths must begin at a token boundary so substrings
        // inside traversal paths (`../../etc/passwd.html`) or schemes never match.
        if (prevChar && !/[\s([<"']/.test(prevChar)) {
          continue;
        }
        pushIfValid(stripTrailingPunctuation(match[6]), undefined, source);
      }
    }
  }

  return out;
}

export function extractIssueArtifacts(
  detail: PlanDetail | null | undefined,
  issue: PlanIssue | null | undefined,
  card?: BlockerCard | null,
  selfOrigins?: ReadonlyArray<string | null | undefined>,
): PlanArtifact[] {
  if (!detail) return [];
  const kind = issue?.kind ?? card?.kind;
  const type = card?.type;
  if (kind !== "gate" && kind !== "decision" && type !== "gate" && type !== "decision") {
    return [];
  }

  const byKey = new Map(detail.issues.map((i) => [i.identifier, i]));
  const sources: PlanArtifactSource[] = [];
  const seenUpstream = new Set<string>();

  if (card?.upstream) {
    for (const u of card.upstream) {
      seenUpstream.add(u.key);
      if (u.result) {
        sources.push({
          text: u.result,
          sourceKey: u.key,
          repo: byKey.get(u.key)?.repo,
        });
      }
    }
  }

  for (const depKey of issue?.blocked_by ?? []) {
    if (seenUpstream.has(depKey)) continue;
    const dep = byKey.get(depKey);
    if (dep?.result?.body) {
      sources.push({
        text: dep.result.body,
        sourceKey: dep.identifier,
        repo: dep.repo,
      });
    }
  }

  if (issue?.description) {
    sources.push({
      text: issue.description,
      sourceKey: issue.identifier,
      repo: issue.repo,
    });
  }
  if (card?.question && card.question !== issue?.description) {
    sources.push({
      text: card.question,
      sourceKey: card.key,
      repo: issue?.repo,
    });
  }

  return extractPlanArtifacts({
    planSlug: detail.project.slug_id,
    sources,
    defaultRepo: detail.project.policy?.default_repo,
    selfOrigins,
  });
}

export function buildDiscussPrompt(
  detail: Pick<PlanDetail, "project">,
  issue: Pick<PlanIssue, "identifier" | "title">,
): string {
  return `Let's discuss ${issue.identifier} (${issue.title}) in plan ${detail.project.name} (${detail.project.slug_id}).`;
}
