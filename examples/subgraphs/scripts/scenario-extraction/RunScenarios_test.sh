#!/usr/bin/env bash
# ABOUTME: Fixture tests for RunScenarios.sh (#646 item 11, #835) — zero
# ABOUTME: scenario files is a loud failure marker, "Results:" never leaks into
# ABOUTME: the routing marker, and the marker is the LAST line the .dip
# ABOUTME: matches with `endswith`.
set -uo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
fail=0
check() { # name expected actual
  if [ "$2" = "$3" ]; then echo "ok: $1"; else echo "FAIL: $1 — want '$2' got '$3'"; fail=1; fi
}
# Pipe-free assertions (#658): never `printf | grep -q` under pipefail.
has() { case "$OUT" in *"$1"*) echo yes ;; *) echo no ;; esac; }
has_in() { case "$1" in *"$2"*) echo yes ;; *) echo no ;; esac; }
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
run() { OUT="$( (cd "$WORK" && ${TEST_SH:-sh} "$DIR/RunScenarios.sh") 2>&1)"; RC=$?; }
last() { printf '%s\n' "$OUT" | tail -1; }

# 1. No .scratch/ directory at all — nothing was written, nothing validated.
run
check "no scratch dir -> scenarios_fail" "scenarios_fail" "$(last)"
check "no scratch dir exit 0"            "0" "$RC"

# 2. .scratch/ holds only a non-scenario file. The old guard tested
#    `ls -A .scratch/`, so a stray file made pass=0 fail=0 fall through to
#    scenarios_pass — a WriteScenarios pass that validated nothing shipped.
mkdir -p "$WORK/.scratch"
printf 'notes\n' > "$WORK/.scratch/notes.txt"
run
check "non-scenario file -> scenarios_fail" "scenarios_fail" "$(last)"
check "non-scenario file exit 0"            "0" "$RC"

# 3. Two scenarios, one red -> scenarios_fail with the counts on the line above.
printf 'exit 0\n' > "$WORK/.scratch/scenario_a.sh"
printf 'exit 1\n' > "$WORK/.scratch/scenario_b.sh"
run
check "one red marker"  "scenarios_fail" "$(last)"
check "one red summary" "yes" "$(has 'Results: 1 passed, 1 failed')"
check "one red exit 0"  "0" "$RC"

# 4. All green -> scenarios_pass, still the LAST line (earlier lines are logs).
printf 'exit 0\n' > "$WORK/.scratch/scenario_b.sh"
run
check "all green marker" "scenarios_pass" "$(last)"
check "all green exit 0" "0" "$RC"

# 5. The Results: line prints BEFORE the marker and the marker prints once — a
#    script that emitted anything after the marker would break the `endswith`
#    edge, and a marker printed twice would rely on which one came last.
mapfile -t LINES <<<"$OUT"
check "marker is the last line"      "scenarios_pass" "${LINES[-1]}"
check "Results: precedes the marker" "yes" "$(has_in "${LINES[-2]}" 'Results:')"
check "marker printed once"          "1" "$(printf '%s\n' "$OUT" | grep -c 'scenarios_pass')"

if [ "$fail" = 0 ]; then echo "ALL PASS"; else echo "SOME FAILED"; exit 1; fi
