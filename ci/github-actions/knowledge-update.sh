#!/usr/bin/env bash
# The checkout must be the push's after commit, even when a later push is queued.
set -euo pipefail
[[ "$BEFORE" =~ ^[0-9a-f]{40}$ && "$AFTER" =~ ^[0-9a-f]{40}$ ]] || exit 2
[[ "$(git rev-parse HEAD)" == "$AFTER" ]] || { echo "Unexpected checkout" >&2; exit 2; }
bin="$RUNNER_TEMP/harness"
out="$RUNNER_TEMP/knowledge-report"
mkdir -p "$out"
base="$BEFORE"
mode=incremental
if [[ "$base" =~ ^0+$ ]] || ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  # New branch or unreachable pre-force-push history: review all current files.
  base=$(git hash-object -w -t tree --stdin </dev/null)
  mode=full
  echo "::warning::No previous snapshot. Reviewing all current source files. Historical deletions require manual verification."
fi
printf 'before=%s\nafter=%s\nbase=%s\nmode=%s\n' "$BEFORE" "$AFTER" "$base" "$mode" > "$out/event.txt"
status=0
check() {
  local file=$1
  shift
  "$bin" "$@" > "$out/$file" || status=1
  cat "$out/$file"
}
check knowledge-update.json tool knowledge-map changes "$base"
check coverage.json tool knowledge-map check
check consumers.txt check knowledge-impact-check . "$base"
check evidence.txt check knowledge-anchor-check .
check links.txt check link-check .
{
  echo "## Knowledge impact ($mode)"
  echo "Push: $BEFORE → $AFTER"
  echo
  python3 - "$out" <<'PY'
import json, pathlib, sys
root = pathlib.Path(sys.argv[1])
plan = json.loads((root / "knowledge-update.json").read_text())
report = json.loads((root / "coverage.json").read_text())
print("Source files: %d · Entries: %d · Base documents: %d · Mapped rules: %d/%d" %
      (len(plan["Files"] or []), len(plan["EntryPoints"]), len(plan["Recheck"]),
       report["Covered"], report["Total"]))
PY
  echo
  echo "Check exit status: $status. Inspect the knowledge-impact artifact for details."
} >> "$GITHUB_STEP_SUMMARY"
exit "$status"
