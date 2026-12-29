#!/usr/bin/env bash
set -euo pipefail

# scripts/release-grid.sh — Compute the next Grid canary tag, create it, and push it.
#
# CI takes over from the tag push to cross-compile, package, and create
# the Grid Canary GitHub Prerelease.
# (see .github/workflows/release-grid.yml)
#
# This script is tag-driven: it does NOT modify any tracked files
# (no VERSION file write, no commit). The git tag itself is the
# version source of truth.
#
# Usage: release-grid.sh [base_version] [--tag <vX.Y.Z-grid.N>] [--quiet]
#   (no args)        — auto-bump v<next-minor>-grid.<N+1> (e.g. v4.1.0-grid.2)
#   <X.Y.Z>          — use explicit base version (e.g. 4.2.0 -> v4.2.0-grid.1)
#   --tag <tag>      — push an explicit vX.Y.Z-grid.N tag
#   --quiet          — print only the created tag to stdout (for CI workflows)

usage() {
  echo "Usage: release-grid.sh [base_version] [--tag <vX.Y.Z-grid.N>] [--quiet]"
  echo ""
  echo "  (no args)        auto-compute next vX.Y.Z-grid.N from latest stable tag"
  echo "  base_version     explicit X.Y.Z (or vX.Y.Z) base version for -grid.N"
  echo "  --tag <tag>      explicit vX.Y.Z-grid.N tag (overrides auto-increment)"
  echo "  --quiet          print only the created tag to stdout"
}

# ── Parse arguments ──────────────────────────────────────────────────

base_version=""
explicit_tag=""
quiet=0

while [ $# -gt 0 ]; do
  case "$1" in
    --tag)
      if [ $# -lt 2 ] || [ -z "$2" ]; then
        echo "ERROR: --tag requires a vX.Y.Z-grid.N value." >&2
        exit 1
      fi
      if [ -n "$explicit_tag" ]; then
        echo "ERROR: Multiple --tag values specified." >&2
        exit 1
      fi
      explicit_tag="$2"
      shift 2
      ;;
    --tag=*)
      if [ -n "$explicit_tag" ]; then
        echo "ERROR: Multiple --tag values specified." >&2
        exit 1
      fi
      explicit_tag="${1#--tag=}"
      if [ -z "$explicit_tag" ]; then
        echo "ERROR: --tag requires a vX.Y.Z-grid.N value." >&2
        exit 1
      fi
      shift
      ;;
    --quiet|-q)
      quiet=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    -*)
      echo "ERROR: Unknown option '$1'." >&2
      echo "" >&2
      usage >&2
      exit 1
      ;;
    *)
      if [ -n "$base_version" ]; then
        echo "ERROR: Multiple base versions specified: '$base_version' and '$1'." >&2
        echo "" >&2
        usage >&2
        exit 1
      fi
      base_version="$1"
      shift
      ;;
  esac
done

if [ -n "$explicit_tag" ] && [ -n "$base_version" ]; then
  echo "ERROR: Cannot combine positional base_version '$base_version' with --tag '$explicit_tag'." >&2
  exit 1
fi

# ── Resolve repo root ────────────────────────────────────────────────

repo_root="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"

# ── Pre-flight ───────────────────────────────────────────────────────

if [ -n "$(git -C "$repo_root" status --porcelain)" ]; then
  echo "ERROR: Working tree not clean. Commit or stash changes first." >&2
  exit 1
fi

branch=$(git -C "$repo_root" branch --show-current)
if [ -z "$branch" ]; then
  echo "ERROR: Not on a branch (detached HEAD). Check out branch 'grid' before releasing a canary." >&2
  exit 1
fi
if [ "$branch" != "grid" ]; then
  echo "ERROR: Grid canary releases must run from branch 'grid' (currently on '$branch')." >&2
  if [ "$branch" = "main" ]; then
    echo "Hint: run 'just release' for a stable release on 'main', or check out 'grid'." >&2
  fi
  exit 1
fi

# ── Compute canary tag ───────────────────────────────────────────────

if [ -n "$explicit_tag" ]; then
  if [[ ! "$explicit_tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-grid\.[0-9]+$ ]]; then
    echo "ERROR: Invalid explicit tag '$explicit_tag' (expected vX.Y.Z-grid.N)." >&2
    exit 1
  fi
  new_tag="$explicit_tag"
  base_display="${explicit_tag#v}"
  base_display="${base_display%-grid.*}"
else
  base="${base_version#v}"
  if [ -z "$base" ]; then
    tags=$(git -C "$repo_root" tag -l 'v*' --sort=-v:refname)
    latest_stable=""
    while IFS= read -r t; do
      if [[ "$t" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        latest_stable="$t"
        break
      fi
    done <<< "$tags"
    if [ -n "$latest_stable" ]; then
      IFS='.' read -r maj min _ <<< "${latest_stable#v}"
      base="${maj}.$((min + 1)).0"
    else
      base="0.1.0"
    fi
  fi

  if [[ ! "$base" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "ERROR: Invalid base_version '$base_version' (expected X.Y.Z)." >&2
    exit 1
  fi

  max_n=0
  grid_tags=$(git -C "$repo_root" tag -l "v${base}-grid.*")
  while IFS= read -r t; do
    [ -z "$t" ] && continue
    suffix="${t#v${base}-grid.}"
    if [[ "$suffix" =~ ^[0-9]+$ ]] && (( suffix > max_n )); then
      max_n="$suffix"
    fi
  done <<< "$grid_tags"

  new_tag="v${base}-grid.$((max_n + 1))"
  base_display="$base"
fi

existing=$(git -C "$repo_root" tag -l "$new_tag")
if [ -n "$existing" ]; then
  echo "ERROR: Tag '$new_tag' already exists." >&2
  exit 1
fi

if [ "$quiet" -eq 0 ]; then
  echo "Releasing Grid canary $new_tag (base $base_display)"
fi

# ── Tag and push ─────────────────────────────────────────────────────

git -C "$repo_root" tag "$new_tag"
git -C "$repo_root" push origin "$new_tag"

if [ "$quiet" -eq 1 ]; then
  echo "$new_tag"
else
  echo ""
  echo "Done — $new_tag pushed. CI will cross-compile and create the Grid Canary GitHub Prerelease."
fi
