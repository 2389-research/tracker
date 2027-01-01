#!/usr/bin/env bash
# ABOUTME: Fixture tests for the complexity ratchet's compare logic (gate.sh check),
# ABOUTME: the code-line filesize counter, and the newly-in-scope allowance.
set -uo pipefail
cd "$(dirname "$0")"
GATE=./gate.sh
fails=0
check() { # desc expected_exit baseline_content current_content
  local desc="$1" want="$2"; shift 2
  local b c; b=$(mktemp); c=$(mktemp)
  printf '%s\n' "$1" > "$b"; printf '%s\n' "$2" > "$c"
  bash "$GATE" check "$b" "$c" >/dev/null 2>&1; local got=$?
  if [ "$got" != "$want" ]; then echo "FAIL: $desc (want exit $want, got $got)"; fails=$((fails+1)); else echo "ok: $desc"; fi
  rm -f "$b" "$c"
}
BASE=$'cyclo|./pipeline/a.go|Foo|12\ncognitive|./pipeline/a.go|Bar|20\nfilesize|./x.go|-|700'
check "subset passes"        0 "$BASE" "$BASE" "cyclo|./pipeline/a.go|Foo|12"
check "improved-but-over passes" 0 "$BASE" "cyclo|./pipeline/a.go|Foo|10"
check "new violation fails"  1 "$BASE" "cyclo|./pipeline/b.go|New|9"
check "worse value fails"    1 "$BASE" "cyclo|./pipeline/a.go|Foo|13"
check "grown file fails"     1 "$BASE" "filesize|./x.go|-|900"
check "empty current passes" 0 "$BASE" ""

# filesize metric counts code lines: blank and //-comment-only lines excluded.
f=$(mktemp)
printf '// ABOUTME: header\n\npackage p\n\nfunc F() {\n\t// comment\n\tx := 1\n\t_ = x\n}\n' > "$f"
got=$(bash "$GATE" code-lines "$f")
if [ "$got" != "5" ]; then echo "FAIL: code-lines counts code only (want 5, got $got)"; fails=$((fails+1)); else echo "ok: code-lines counts code only"; fi
rm -f "$f"

# A new entry for a path newly in scope (matched by the allowed-new patterns
# file, as baseline-shrinks passes for paths the base excluded) is ALLOWED.
b=$(mktemp); c=$(mktemp); allow=$(mktemp)
printf '%s\n' "$BASE" > "$b"
printf '%s\n' 'cyclo|./cmd/tracker-conformance/main.go|Handle|9' > "$c"
printf '%s\n' './cmd/tracker-conformance/*' > "$allow"
bash "$GATE" check "$b" "$c" "$allow" >/dev/null 2>&1; got=$?
if [ "$got" != 0 ]; then echo "FAIL: newly-in-scope new entry allowed (want exit 0, got $got)"; fails=$((fails+1)); else echo "ok: newly-in-scope new entry allowed"; fi
bash "$GATE" check "$b" "$c" >/dev/null 2>&1; got=$?
if [ "$got" != 1 ]; then echo "FAIL: new entry without allowance still fails (want exit 1, got $got)"; fails=$((fails+1)); else echo "ok: new entry without allowance still fails"; fi
rm -f "$b" "$c" "$allow"
[ "$fails" -eq 0 ] && { echo "ALL PASS"; exit 0; } || { echo "$fails FAILED"; exit 1; }
