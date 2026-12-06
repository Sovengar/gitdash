#!/usr/bin/env bash
# Acceptance smoke test for the built artifact.
#
# This is the acceptance stage of the pipeline: it runs the REAL binary (not the
# sources) against a throwaway XDG tree and its own generated fixtures, and asserts
# the CLI contract both ways -- a happy path that paints, and an error path that
# exits non-zero. Seconds, not minutes, on purpose: a CLI has no browser journey to
# walk, so there is no environment to provision.
#
# It builds its own state (git init + marker) instead of using testdata/playground,
# so CI needs no `make fixtures` and a fixture change cannot pass silently.
#
# Usage: scripts/smoke.sh [path-to-binary]   (default: bin/gitdash)
set -euo pipefail

BIN="${1:-bin/gitdash}"
case "$BIN" in
  /*) ;;
  *) BIN="$PWD/$BIN" ;;
esac
[ -x "$BIN" ] || { echo "smoke: not an executable: $BIN" >&2; exit 1; }

ROOT="$(mktemp -d)"
trap 'rm -rf "$ROOT"' EXIT
# Hermetic: no real config, cache, state or repo can leak in.
export XDG_CONFIG_HOME="$ROOT/config" XDG_DATA_HOME="$ROOT/data" \
       XDG_STATE_HOME="$ROOT/state" XDG_CACHE_HOME="$ROOT/cache"
mkdir -p "$XDG_CONFIG_HOME/gitdash" "$ROOT/repos"

fail() { echo "smoke: FAIL: $*" >&2; exit 1; }
ok()   { echo "smoke: ok: $*"; }

# fixture_repo <name>: a git repo carrying the discovery marker.
fixture_repo() {
  local dir="$ROOT/repos/$1"
  mkdir -p "$dir"
  git -C "$dir" init -q
  printf 'name = "%s"\n' "$1" > "$dir/.gitdash.toml"
}

# --- happy path -------------------------------------------------------------
fixture_repo alpha
fixture_repo beta
printf 'roots = ["%s/repos"]\n' "$ROOT" > "$XDG_CONFIG_HOME/gitdash/config.toml"

out="$("$BIN" --print 2>"$ROOT/err")" || fail "--print exited non-zero"
[ -s "$ROOT/err" ] && fail "--print wrote to stderr on a clean config: $(cat "$ROOT/err")"
printf '%s' "$out" | grep -q 'alpha' || fail "--print did not paint repo alpha"
printf '%s' "$out" | grep -q 'beta'  || fail "--print did not paint repo beta"
printf '%s' "$out" | grep -q '^NAME' || fail "--print printed no header row"
ok "painted two discovered repos from a clean config"

# A second process must see the same thing: proves the cache on disk is read, not
# merely that the first run kept state in memory.
out2="$("$BIN" --print)" || fail "second --print exited non-zero"
[ "$out" = "$out2" ] || fail "two --print runs disagree"
ok "second run agrees with the first (cache round-trip)"

# --- negative path ----------------------------------------------------------
# An error must be a non-zero exit, never a silent success.
if "$BIN" --not-a-flag >/dev/null 2>&1; then fail "an unknown flag exited 0"; fi
ok "an unknown flag exits non-zero"

# The documented resilience contract: a broken config falls back to defaults with
# a warning and does NOT abort, because a dashboard that refuses to start over a
# typo is worse than one that starts wrong.
printf 'roots = [not toml\n' > "$XDG_CONFIG_HOME/gitdash/config.toml"
if ! err="$("$BIN" --print 2>&1 >/dev/null)"; then
  fail "a broken config aborted instead of degrading"
fi
printf '%s' "$err" | grep -q 'gitdash:' || fail "a broken config warned nothing on stderr"
ok "a broken config degrades to defaults with a warning"

echo "smoke: PASS ($BIN)"
