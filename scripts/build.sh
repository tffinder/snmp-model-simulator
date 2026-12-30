#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version="${1:-${VERSION:-dev}}"
if [[ ! "$version" =~ ^[A-Za-z0-9._+-]+$ ]]; then
  echo 'Version may contain only letters, digits, dot, underscore, plus and hyphen.' >&2
  exit 1
fi
for directory in docs examples; do
  if [[ ! -d "$directory" ]]; then
    echo "Missing release content directory: $directory" >&2
    exit 1
  fi
done
commit="$(git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)"
build_date="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
output="$PWD/dist"
mkdir -p "$output"
checksums="$output/SHA256SUMS"
: > "$checksums"
for platform in linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64; do
  target_os="${platform%/*}"
  target_arch="${platform#*/}"
  name="snmpsim_${version}_${target_os}_${target_arch}"
  stage="$(mktemp -d)"
  executable=snmpsim
  if [[ "$target_os" == windows ]]; then executable=snmpsim.exe; fi
  echo "Building $platform"
  CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$version -X main.commit=$commit -X main.date=$build_date" \
    -o "$stage/$executable" ./cmd/snmpsim
  cp README.md LICENSE "$stage/"
  cp -R docs examples "$stage/"
  if [[ "$target_os" == windows ]]; then
    archive="$name.zip"
    (cd "$stage" && zip -q -r "$output/$archive" .)
  else
    archive="$name.tar.gz"
    tar -czf "$output/$archive" -C "$stage" .
  fi
  (cd "$output" && sha256sum "$archive") >> "$checksums"
  rm -r -- "$stage"
done
echo "Archives and SHA256SUMS: $output"
