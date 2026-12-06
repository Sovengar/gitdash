#!/usr/bin/env bash
# ci-metrics.sh — the pipeline's own numbers, written to the step summary.
#
# H3 of the rubric: a pipeline that is not measured cannot be improved. This script
# reports, without gating anything:
#   - per-stage duration of THIS run (which stage sets the wall clock),
#   - the red rate over the last runs of main (how often the line breaks),
#   - the repair time: from a red run on main to the next green one (how long a red
#     actually lives).
#
# It is informational on purpose: it is not a required check, and it exits non-zero
# only when it cannot report at all, because a silent metrics job is worse than none.
#
# Usage: ci-metrics.sh   (in CI: GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_STEP_SUMMARY, GH_TOKEN)
set -euo pipefail

: "${GITHUB_REPOSITORY:?}"
: "${GITHUB_RUN_ID:?}"
: "${GITHUB_STEP_SUMMARY:?}"

API="repos/${GITHUB_REPOSITORY}"

jobs_json="$(gh api "$API/actions/runs/$GITHUB_RUN_ID/jobs?per_page=100")"
runs_json="$(gh api "$API/actions/workflows/ci.yml/runs?branch=main&per_page=20")"

{
  echo "## Pipeline metrics"
  echo
  echo "### This run — duration per stage"
  echo
  printf '%s' "$jobs_json" | jq -r '
    "| Stage | Conclusion | Duration |",
    "| --- | --- | --- |",
    (.jobs[] |
      (if .completed_at and .started_at
       then (((.completed_at | fromdateiso8601) - (.started_at | fromdateiso8601)) | tostring) + "s"
       else "-" end) as $d
      | "| \(.name) | \(.conclusion // .status) | \($d) |")'
  echo
  echo "### Last runs of main"
  echo
  printf '%s' "$runs_json" | jq -r '
    .workflow_runs as $r
    | ($r | length) as $n
    | ($r | map(select(.conclusion == "failure")) | length) as $red
    | ([.workflow_runs[] | {c: .conclusion, at: (.updated_at | fromdateiso8601)}] | sort_by(.at)) as $s
    | ([range(1; ($s | length))
        | select($s[. - 1].c == "failure" and $s[.].c == "success")
        | ($s[.].at - $s[. - 1].at)]) as $repairs
    | "| Metric | Value |",
      "| --- | --- |",
      "| Runs sampled | \($n) |",
      "| Reds | \($red) |",
      "| Red rate | \(if $n > 0 then (100 * $red / $n | floor) else 0 end)% |",
      "| Mean repair time (red -> next green) | \(if ($repairs | length) > 0 then (($repairs | add) / ($repairs | length) | floor | tostring) + "s" else "no completed red/green pair in the sample" end) |"'
} >> "$GITHUB_STEP_SUMMARY"

echo "ci-metrics: reported to the step summary"
