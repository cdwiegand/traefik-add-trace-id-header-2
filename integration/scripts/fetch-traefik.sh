#!/usr/bin/env bash
# Downloads an official Traefik release binary for the end-to-end tests into
# integration/.bin/, after verifying it against the release's checksum file.
# Usage: scripts/fetch-traefik.sh [version]   (default: the version below)
set -euo pipefail

version="${1:-v3.8.2}"
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

here="$(cd "$(dirname "$0")/.." && pwd)"
dest="$here/.bin/traefik-$version"
if [[ -x "$dest/traefik" ]]; then
  echo "$dest/traefik"
  exit 0
fi

archive="traefik_${version}_${os}_${arch}.tar.gz"
base="https://github.com/traefik/traefik/releases/download/$version"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

curl -fsSL -o "$work/$archive" "$base/$archive"
curl -fsSL -o "$work/checksums.txt" "$base/traefik_${version}_checksums.txt"
expected="$(awk -v f="$archive" '$2 == f { print $1 }' "$work/checksums.txt")"
actual="$(shasum -a 256 "$work/$archive" | awk '{ print $1 }')"
if [[ -z "$expected" || "$expected" != "$actual" ]]; then
  echo "checksum mismatch for $archive: expected '$expected', got '$actual'" >&2
  exit 1
fi

mkdir -p "$work/extract" "$dest"
tar -xzf "$work/$archive" -C "$work/extract" traefik
mv "$work/extract/traefik" "$dest/traefik"
chmod +x "$dest/traefik"
echo "$dest/traefik"
