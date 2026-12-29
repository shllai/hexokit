#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
test_root="$(mktemp -d)"
trap 'rm -rf -- "$test_root"' EXIT
mkdir -p "$test_root"/{scripts,bin}
cp "$repo_root/scripts/release-grid.sh" "$test_root/scripts/"
chmod +x "$test_root/scripts/release-grid.sh"
export RELEASE_TEST_ROOT="$test_root"
export PATH="$test_root/bin:$PATH"

cat > "$test_root/bin/git" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1" == "-C" && "$2" == "$RELEASE_TEST_ROOT"* ]]
shift 2
case "$1" in
  rev-parse) echo "$RELEASE_TEST_ROOT" ;;
  status)
    if [[ -n "${RELEASE_TEST_DIRTY:-}" ]]; then
      echo " M README.md"
    fi
    ;;
  branch)
    printf '%s\n' "${RELEASE_TEST_BRANCH-grid}"
    ;;
  tag)
    if [[ "$2" == "-l" ]]; then
      pattern="${3:-}"
      tags="${RELEASE_TEST_TAGS:-}"
      while IFS= read -r t; do
        [[ -z "$t" ]] && continue
        # shellcheck disable=SC2053
        if [[ "$t" == $pattern ]]; then
          echo "$t"
        fi
      done <<< "$tags"
    else
      echo "$*" >> "$RELEASE_TEST_ROOT/git-calls"
    fi
    ;;
  push) echo "$*" >> "$RELEASE_TEST_ROOT/git-calls" ;;
  *) exit 1 ;;
esac
STUB
chmod +x "$test_root/bin/git"

fail() {
  echo "$*" >&2
  exit 1
}

run_ok() {
  local expected_tag="$1"
  shift
  : > "$test_root/git-calls"
  local output
  output="$("$test_root/scripts/release-grid.sh" "$@" 2>&1)" || fail "release-grid.sh $* failed: $output"
  [[ "$(cat "$test_root/git-calls")" == "$(printf 'tag %s\npush origin %s' "$expected_tag" "$expected_tag")" ]] ||
    fail "release-grid.sh $* expected tag+push $expected_tag, got: $(cat "$test_root/git-calls")"
  echo "Verified grid canary release $expected_tag${*:+ ($*)}"
}

run_fail() {
  local expected_substr="$1"
  shift
  : > "$test_root/git-calls"
  local output status=0
  output="$("$test_root/scripts/release-grid.sh" "$@" 2>&1)" || status=$?
  [[ "$status" -ne 0 ]] || fail "expected release-grid.sh $* to fail, but it succeeded: $output"
  [[ "$output" == *"$expected_substr"* ]] ||
    fail "expected failure containing '$expected_substr', got: $output"
  [[ ! -s "$test_root/git-calls" ]] || fail "failed release-grid.sh $* should not tag or push"
  echo "Verified grid canary refusal: $expected_substr"
}

# Auto-bump next minor above latest stable tag with existing canary tags.
RELEASE_TEST_TAGS=$'v4.1.0-grid.2\nv4.1.0-grid.1\nv4.0.27\nv4.0.26' run_ok v4.1.0-grid.3

# First canary for next minor when no canary tags exist yet.
RELEASE_TEST_TAGS=$'v4.0.27\nv4.0.26' run_ok v4.1.0-grid.1

# No stable tags yet defaults base to 0.1.0.
RELEASE_TEST_TAGS="" run_ok v0.1.0-grid.1

# Explicit base_version (bare and v-prefixed).
RELEASE_TEST_TAGS=$'v4.2.0-grid.1\nv4.0.27' run_ok v4.2.0-grid.2 4.2.0
RELEASE_TEST_TAGS=$'v4.0.27' run_ok v4.2.0-grid.1 v4.2.0

# Explicit --tag.
RELEASE_TEST_TAGS=$'v4.1.0-grid.1\nv4.0.27' run_ok v4.1.0-grid.9 --tag v4.1.0-grid.9

# --quiet prints only the created tag to stdout.
: > "$test_root/git-calls"
quiet_out="$(RELEASE_TEST_TAGS=$'v4.1.0-grid.1\nv4.0.27' "$test_root/scripts/release-grid.sh" --quiet)"
[[ "$quiet_out" == "v4.1.0-grid.2" ]] || fail "expected --quiet stdout 'v4.1.0-grid.2', got: '$quiet_out'"
echo "Verified grid canary --quiet output"

# Refusals: wrong branch, detached HEAD, dirty tree, invalid args, duplicate tag.
RELEASE_TEST_BRANCH=main RELEASE_TEST_TAGS=$'v4.0.27' run_fail "just release"
RELEASE_TEST_BRANCH="" RELEASE_TEST_TAGS=$'v4.0.27' run_fail "detached HEAD"
RELEASE_TEST_DIRTY=1 RELEASE_TEST_TAGS=$'v4.0.27' run_fail "Working tree not clean"
RELEASE_TEST_TAGS=$'v4.0.27' run_fail "Invalid base_version" "not-a-version"
RELEASE_TEST_TAGS=$'v4.0.27' run_fail "Invalid explicit tag" --tag v4.1.0
RELEASE_TEST_TAGS=$'v4.1.0-grid.1\nv4.0.27' run_fail "already exists" --tag v4.1.0-grid.1
