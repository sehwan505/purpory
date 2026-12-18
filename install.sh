#!/bin/sh
set -eu

mode=release
uninstall=false
repository=${PURPORY_REPOSITORY:-sehwan505/purpory}
version=${PURPORY_VERSION:-latest}
release_base=${PURPORY_RELEASE_BASE_URL:-}
bin_dir=${PURPORY_BIN_DIR:-$HOME/.local/bin}
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" 2>/dev/null && pwd || pwd)

die() {
  printf 'purpory install: %s\n' "$*" >&2
  exit 1
}

for argument in "$@"; do
  case "$argument" in
    cli) ;;
    --local) mode=local ;;
    --uninstall) uninstall=true ;;
    -h|--help)
      printf '%s\n' 'usage: install.sh [--local|--uninstall]'
      exit 0
      ;;
    *) die "unknown argument: $argument" ;;
  esac
done

case $(uname -s) in
  Darwin) platform=darwin ;;
  Linux) platform=linux ;;
  *) die 'use install.ps1 on Windows; install.sh supports macOS and Linux' ;;
esac

case $(uname -m) in
  arm64|aarch64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *) die "unsupported architecture: $(uname -m)" ;;
esac

if [ "$uninstall" = true ]; then
  rm -f -- "$bin_dir/purpory"
  printf 'Removed CLI: %s\n' "$bin_dir/purpory"
  printf '%s\n' 'Kept project data in ~/.purpory.'
  exit 0
fi

temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/purpory-install.XXXXXX")
cleanup() { rm -rf -- "$temp_dir"; }
trap cleanup EXIT HUP INT TERM

release_url() {
  if [ -n "$release_base" ]; then
    printf '%s/%s' "${release_base%/}" "$1"
    return
  fi
  if [ "$version" = latest ]; then
    printf 'https://github.com/%s/releases/latest/download/%s' "$repository" "$1"
  else
    printf 'https://github.com/%s/releases/download/%s/%s' "$repository" "$version" "$1"
  fi
}

sha256() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    die 'shasum or sha256sum is required'
  fi
}

download() {
  asset=$1
  destination=$2
  command -v curl >/dev/null 2>&1 || die 'curl is required'
  curl -fL --retry 3 --progress-bar "$(release_url "$asset")" -o "$destination"
  checksums=$temp_dir/checksums.txt
  if [ ! -f "$checksums" ]; then
    curl -fsSL --retry 3 "$(release_url checksums.txt)" -o "$checksums"
  fi
  expected=$(awk -v name="$asset" '$2 == name { print $1 }' "$checksums")
  [ -n "$expected" ] || die "checksum missing for $asset"
  actual=$(sha256 "$destination")
  [ "$actual" = "$expected" ] || die "checksum mismatch for $asset"
}

if [ "$mode" = local ]; then
  [ -f "$script_dir/go.mod" ] || die '--local must run from the Purpory source directory'
  command -v go >/dev/null 2>&1 || die 'Go is required for a local CLI build'
  (cd "$script_dir" && go build -o "$temp_dir/purpory" ./cmd/purpory)
else
  asset=purpory-cli-$platform-$arch.tar.gz
  download "$asset" "$temp_dir/$asset"
  tar -xzf "$temp_dir/$asset" -C "$temp_dir"
  [ -x "$temp_dir/purpory" ] || die "invalid CLI archive: $asset"
fi

mkdir -p -- "$bin_dir"
install -m 755 "$temp_dir/purpory" "$bin_dir/purpory"
printf 'Installed CLI: %s\n' "$bin_dir/purpory"
case :$PATH: in
  *:"$bin_dir":*) ;;
  *) printf 'Add this to your shell profile: export PATH="%s:$PATH"\n' "$bin_dir" ;;
esac
