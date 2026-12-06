#!/usr/bin/env bash
# init.sh — one idempotent entry point to set up a fresh clone.
#
# Everything a clone needs that git does NOT carry: the hook wiring lives in
# .git/config, which is machine state, so the scripts can be versioned while the
# activation still has to be performed once per machine. This script performs it.
#
# Usage: scripts/init.sh   (or 'make init')
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

echo "==> git hooks: core.hooksPath=.githooks"
git config core.hooksPath .githooks
chmod +x .githooks/* 2>/dev/null || true
echo "    pre-commit  -> gofmt on staged Go files + go vet (seconds)"
echo "    pre-push    -> make pre-push, the CI commit stage (minutes)"

echo "==> tools"
missing=0
for t in git go jq; do
  if command -v "$t" >/dev/null 2>&1; then
    echo "    ok: $t"
  else
    echo "    MISSING: $t" >&2
    missing=1
  fi
done
# The linter is resolved by the Makefile (go run ...@v2.13.2), so it is not required.
command -v golangci-lint >/dev/null 2>&1 || echo "    note: golangci-lint comes from 'make lint' (go run)"

if [ "$missing" -ne 0 ]; then
  echo "init: install the missing tools, then run this again" >&2
  exit 1
fi

echo "==> next"
echo "    make pre-push   # the CI commit stage, before you push"
echo "    make smoke      # acceptance on the built binary"
echo "    scripts/watch-ci.sh <PR>   # wait for the remote verdict (background job)"
echo "✓ repo ready"
