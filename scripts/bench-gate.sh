#!/usr/bin/env bash
# bench-gate.sh — run the benchmarks and gate the ALLOCATION budget.
#
# Why allocations and not time: ns/op changes with the runner, the kernel and the
# neighbours, so a timing threshold in CI either fails green trees or gets raised
# until it means nothing. allocs/op and B/op are properties of the code, stable
# across machines, so they are what a budget can honestly hold. ns/op is printed
# for the reader and never gated.
#
# Budget: scripts/bench-budget.txt, one line per benchmark:
#   <name> <max allocs/op> <max bytes/op>
# A budgeted benchmark that does not run is a red (a silently skipped bench is a
# gate that stopped gating); a benchmark with no budget line is a red too, so a new
# benchmark lands with its numbers in the same commit.
#
# Usage: scripts/bench-gate.sh
set -euo pipefail

cd "$(dirname "$0")/.."
BUDGET="scripts/bench-budget.txt"
OUT="$(mktemp)"
trap 'rm -f "$OUT"' EXIT

echo "==> running benchmarks"
go test -run '^$' -bench . -benchmem -benchtime "${BENCHTIME:-200ms}" ./... | tee "$OUT" >/dev/null

fail=0
declare -A SEEN=()
while read -r name allocs bytes; do
  [ -z "${name:-}" ] && continue
  case "$name" in "${#}"*) : ;; esac
  line="$(grep -E "^${name}(-[0-9]+)?[[:space:]]" "$OUT" | head -1 || true)"
  if [ -z "$line" ]; then
    echo "bench-gate: $name is budgeted but did not run" >&2
    fail=1
    continue
  fi
  SEEN["$name"]=1
  got_allocs="$(printf '%s' "$line" | awk '{for(i=1;i<=NF;i++) if($i=="allocs/op") print $(i-1)}')"
  got_bytes="$(printf '%s' "$line" | awk '{for(i=1;i<=NF;i++) if($i=="B/op") print $(i-1)}')"
  wall="$(printf '%s' "$line" | awk '{for(i=1;i<=NF;i++) if($i=="ns/op") print $(i-1)}')"
  printf '%-34s allocs %4s/%-4s  bytes %8s/%-8s  %s ns/op\n' \
    "$name" "$got_allocs" "$allocs" "$got_bytes" "$bytes" "$wall"
  if [ "${got_allocs:-0}" -gt "$allocs" ]; then
    echo "bench-gate: $name allocates $got_allocs/op, budget is $allocs/op" >&2
    fail=1
  fi
  # Bytes carry a rounding wobble between runs (11840 vs 11842 on the same code),
  # so they are held to +25%: the gate is for a real growth, not for the last byte.
  # allocs/op has no such wobble and is compared exactly.
  if [ $(( ${got_bytes:-0} * 4 )) -gt $(( bytes * 5 )) ]; then
    echo "bench-gate: $name allocates $got_bytes B/op, budget is $bytes B/op (+25% tolerance)" >&2
    fail=1
  fi
done < <(grep -vE '^#|^[[:space:]]*$' "$BUDGET")

while read -r name; do
  [ -z "$name" ] && continue
  if [ -z "${SEEN[$name]:-}" ]; then
    echo "bench-gate: $name ran but has no line in $BUDGET" >&2
    fail=1
  fi
done < <(grep -oE '^Benchmark[A-Za-z0-9_]+' "$OUT" | sed -E 's/-[0-9]+$//' | sort -u)

if [ "$fail" -ne 0 ]; then
  echo "bench-gate: FAIL" >&2
  exit 1
fi
echo "bench-gate: ok (allocation budget respected)"
