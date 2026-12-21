#!/bin/sh
# Installs curlpeek into ~/.local/bin. No sudo, no shell profile edits.
#   CURLPEEK_BIN_DIR   install somewhere else
#   CURLPEEK_BASE_URL  download from a mirror or a specific release
set -eu

main() {
  dir=${CURLPEEK_BIN_DIR:-$HOME/.local/bin}
  base=${CURLPEEK_BASE_URL:-https://github.com/feskolech/curlpeek/releases/latest/download}

  [ "$(uname -s)" = Linux ] || fail "only Linux is supported"
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "unsupported CPU: $(uname -m)" ;;
  esac
  file=curlpeek_linux_${arch}.tar.gz

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  fetch "$base/$file" "$tmp/$file"
  fetch "$base/checksums.txt" "$tmp/checksums.txt"

  want=$(awk -v f="$file" '$2 == f {print $1}' "$tmp/checksums.txt")
  got=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
  [ -n "$want" ] && [ "$want" = "$got" ] || fail "checksum mismatch for $file"

  tar -xzf "$tmp/$file" -C "$tmp" curlpeek
  mkdir -p "$dir"
  mv "$tmp/curlpeek" "$dir/curlpeek"
  echo "installed $dir/curlpeek"
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) echo "note: $dir is not in your PATH" ;;
  esac
}

fetch() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    fail "curl or wget is required"
  fi
}

fail() {
  echo "curlpeek install: $*" >&2
  exit 1
}

main
