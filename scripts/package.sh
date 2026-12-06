#!/usr/bin/env bash
# package.sh — cross-compile the release artifacts into dist/ and checksum them.
#
# ONE implementation, three callers: the Test job of ci.yml uploads what this
# produces, the release downloads it, and $make package$ works locally. The list of
# targets lives here so CI and a human cannot drift.
#
# Pure Go, so CGO stays off and one runner produces every target. -trimpath keeps
# the build reproducible: the same commit gives the same bytes, which is what makes
# "promote, never rebuild" a claim that can be checked.
set -euo pipefail

cd "$(dirname "$0")/.."
rm -rf dist
mkdir -p dist

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os="${target%%/*}"
  arch="${target##*/}"
  out="dist/gitdash_${os}_${arch}"
  echo "building $out"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags '-s -w' -o "$out" ./cmd/gitdash
  tar -czf "$out.tar.gz" -C dist "$(basename "$out")"
done

cd dist
sha256sum ./*.tar.gz > checksums.txt
cat checksums.txt
