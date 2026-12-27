#!/usr/bin/env bash
# Download, SHA256-verify (fail-closed), and cache the pinned shllai/hexomux
# release defined in configs/hexomux/pinned-version.env, then print the cached
# bin directory path on stdout (suitable for PATH prepending).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
PIN_FILE="${RK_HEXOMUX_PIN_FILE:-$REPO_ROOT/configs/hexomux/pinned-version.env}"

if [[ ! -f "$PIN_FILE" ]]; then
  echo "ERROR: pinned hexomux manifest not found at $PIN_FILE" >&2
  exit 1
fi

# shellcheck disable=SC1090
source "$PIN_FILE"

if [[ -z "${HEXOMUX_VERSION:-}" || ! "$HEXOMUX_VERSION" =~ ^[A-Za-z0-9._-]+$ ]]; then
  echo "ERROR: invalid or missing HEXOMUX_VERSION in $PIN_FILE" >&2
  exit 1
fi

case "$(uname -s)" in
  Linux)  os="linux";  os_upper="LINUX" ;;
  Darwin) os="darwin"; os_upper="DARWIN" ;;
  *)      echo "ERROR: unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
  x86_64|amd64)  arch="amd64"; arch_upper="AMD64" ;;
  aarch64|arm64) arch="arm64"; arch_upper="ARM64" ;;
  *)             echo "ERROR: unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

checksum_var="SHA256_${os_upper}_${arch_upper}"
expected_sha="${!checksum_var:-}"
if [[ ! "$expected_sha" =~ ^[0-9a-f]{64}$ ]]; then
  echo "ERROR: missing or invalid ${checksum_var} in $PIN_FILE" >&2
  exit 1
fi

cache_root="${RK_HEXOMUX_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/hexokit/hexomux}"
bin_dir="$cache_root/$HEXOMUX_VERSION/bin"
target_bin="$bin_dir/hexomuxd"
want_version="hexomuxd version v$HEXOMUX_VERSION"

if [[ -x "$target_bin" ]] && [[ "$("$target_bin" --version 2>/dev/null || true)" == "$want_version" ]]; then
  printf '%s\n' "$bin_dir"
  exit 0
fi

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    echo "ERROR: neither sha256sum nor shasum found — cannot verify hexomux archive" >&2
    return 1
  fi
}

tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/rk-pinned-hexomux.XXXXXXXX")"
staged_files=()
cleanup() {
  rm -rf -- "$tmp_dir"
  for f in "${staged_files[@]+"${staged_files[@]}"}"; do
    rm -f -- "$f"
  done
}
trap cleanup EXIT

base_url="${RK_HEXOMUX_DOWNLOAD_BASE_URL:-https://github.com/shllai/hexomux/releases/download}"
tarball_name="hexomux-${HEXOMUX_VERSION}-${os}-${arch}.tar.gz"
url="${base_url%/}/v${HEXOMUX_VERSION}/${tarball_name}"
archive="$tmp_dir/$tarball_name"

echo "ensure-pinned-hexomux: downloading $url" >&2
curl -fsSL --retry 3 --connect-timeout 20 --max-time 120 "$url" -o "$archive"

actual_sha="$(sha256_file "$archive")"
if [[ "$actual_sha" != "$expected_sha" ]]; then
  echo "ERROR: SHA256 mismatch for $tarball_name: got $actual_sha, expected $expected_sha" >&2
  exit 1
fi

mkdir -p "$tmp_dir/extract"
tar -xzf "$archive" -C "$tmp_dir/extract"
if [[ -f "$tmp_dir/extract/hexomuxd" ]]; then
  extracted_dir="$tmp_dir/extract"
elif [[ -f "$tmp_dir/extract/bin/hexomuxd" ]]; then
  extracted_dir="$tmp_dir/extract/bin"
else
  echo "ERROR: archive $tarball_name does not contain hexomuxd or bin/hexomuxd" >&2
  exit 1
fi

extracted_daemon="$extracted_dir/hexomuxd"
chmod 0755 "$extracted_daemon"
got_version="$("$extracted_daemon" --version 2>/dev/null || true)"
if [[ "$got_version" != "$want_version" ]]; then
  echo "ERROR: extracted hexomuxd reported '$got_version', expected '$want_version'" >&2
  exit 1
fi

mkdir -p "$bin_dir"
staged_daemon="$bin_dir/.hexomuxd.tmp.$$.$RANDOM"
staged_files+=("$staged_daemon")
cp "$extracted_daemon" "$staged_daemon"
chmod 0755 "$staged_daemon"
mv -f "$staged_daemon" "$target_bin"

if [[ -f "$extracted_dir/hexomux" ]]; then
  extracted_cli="$extracted_dir/hexomux"
  chmod 0755 "$extracted_cli"
  got_cli_version="$("$extracted_cli" --version 2>/dev/null || true)"
  want_cli_version="hexomux version v$HEXOMUX_VERSION"
  if [[ "$got_cli_version" != "$want_cli_version" ]]; then
    echo "ERROR: extracted hexomux reported '$got_cli_version', expected '$want_cli_version'" >&2
    exit 1
  fi
  staged_cli="$bin_dir/.hexomux.tmp.$$.$RANDOM"
  staged_files+=("$staged_cli")
  cp "$extracted_cli" "$staged_cli"
  chmod 0755 "$staged_cli"
  mv -f "$staged_cli" "$bin_dir/hexomux"
fi
staged_files=()

printf '%s\n' "$bin_dir"
