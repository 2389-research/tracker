#!/usr/bin/env bash
# ABOUTME: Fixture tests for ShowPlan.sh — emits the six plan/review documents
# ABOUTME: as named gate attachments in the JSON shape ctx.gate_attachments
# ABOUTME: carries (#788/#789). Every attachment must always exist; a missing
# ABOUTME: file yields a placeholder content, never a strict-failure exit that
# ABOUTME: would knock the run out before ApprovePlan.
set -uo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
fail=0
check() { # name expected actual
  if [ "$2" = "$3" ]; then echo "ok: $1"; else echo "FAIL: $1 — want '$2' got '$3'"; fail=1; fi
}
WORK="$(mktemp -d)"
STATE="$(mktemp -d)"
trap 'rm -rf "$WORK" "$STATE"' EXIT
. "$DIR/test_helpers.sh"
SCRIPT="$(stage_script "$DIR/ShowPlan.sh")"   # ${graph.workflow_dir} expanded as the engine does
run_script() { OUT="$( (cd "$WORK" && sh "$1") 2>"$STATE/stderr")"; RC=$?; }
run() { run_script "$SCRIPT"; }
# BUDGET in ShowPlan.sh: equal to pipeline.GateMaxAttachmentsTotalBytes (1 MiB),
# so the six attachments also fit the ApprovePlan gate's total content cap.
BUDGET=1048576
# content_of NAME — the attachment's content from the JSON stdout (pipe-free
# here-string; the suite runs under pipefail / the SIGPIPE amplifier).
content_of() { jq -r --arg n "$1" '.gate_attachments[] | select(.name == $n) | .content' <<<"$OUT"; }
names() { jq -r '.gate_attachments | map(.name) | join(",")' <<<"$OUT"; }
DOCS="milestones.md requirement-coverage.md spec-ambiguities.md behavioral-contracts.md spec-quality.md spec-forge-log.md"
WANT_NAMES="milestones.md,requirement-coverage.md,spec-ambiguities.md,behavioral-contracts.md,spec-quality.md,spec-forge-log.md"
# gate_total_bytes / attachment max byte size of the rendered contents (the
# gate bounds these: 1 MiB total, 256 KiB each).
gate_total_bytes() { jq -r '[.gate_attachments[].content | utf8bytelength] | add' <<<"$OUT"; }
gate_max_bytes() { jq -r '[.gate_attachments[].content | utf8bytelength] | max' <<<"$OUT"; }
bytes_of() { printf '%s\n' "$OUT" | wc -c | tr -d '[:space:]'; }

# 1. Empty workdir: exit 0, valid JSON, all six names in review order, all placeholders.
run
check "exit 0 with nothing"         "0" "$RC"
check "valid gate_attachments JSON" "array" "$(jq -r '.gate_attachments | type' <<<"$OUT" 2>/dev/null || echo invalid)"
check "six attachments in order"    "$WANT_NAMES" "$(names)"
check "plan placeholder"            "yes" "$(contains "$(content_of milestones.md)" 'milestones.md not found — Decompose did not write a plan')"
check "coverage placeholder"        "yes" "$(contains "$(content_of requirement-coverage.md)" 'requirement-coverage.md not found')"
check "ambiguities placeholder"     "yes" "$(contains "$(content_of spec-ambiguities.md)" 'spec-ambiguities.md not found')"
check "contracts placeholder"       "yes" "$(contains "$(content_of behavioral-contracts.md)" 'behavioral-contracts.md not found')"
check "quality placeholder"         "yes" "$(contains "$(content_of spec-quality.md)" 'spec-quality.md not found')"
check "no-hardening note"           "yes" "$(contains "$(content_of spec-forge-log.md)" 'no auto-hardening — SPEC.md passed coherence as written')"

# 2. All artifacts present: contents verbatim, placeholders gone, lead notes kept.
mkdir -p "$WORK/.ai/decisions"
# shellcheck disable=SC2016 # the backticks are literal markdown, not a command substitution
printf '## Milestone 1: Core\n**Files**: `a.go`\n' > "$WORK/.ai/decisions/milestones.md"
printf '| req | owner |\nCOVERAGE_GAPS: 0\n' > "$WORK/.ai/decisions/requirement-coverage.md"
printf 'RULING-1: retries are 3\n' > "$WORK/.ai/decisions/spec-ambiguities.md"
printf 'CONTRACT-1: p99 < 50ms\n' > "$WORK/.ai/decisions/behavioral-contracts.md"
printf 'WARN(d): vague timeout\n' > "$WORK/.ai/decisions/spec-quality.md"
printf 'forge attempt 1: pinned timeout to 30s\n' > "$WORK/.ai/decisions/spec-forge-log.md"
run
check "exit 0 with artifacts"       "0" "$RC"
check "six attachments in order"    "$WANT_NAMES" "$(names)"
check "plan content"                "yes" "$(contains "$(content_of milestones.md)" '## Milestone 1: Core')"
check "coverage content"            "yes" "$(contains "$(content_of requirement-coverage.md)" 'COVERAGE_GAPS: 0')"
check "ruling content"              "yes" "$(contains "$(content_of spec-ambiguities.md)" 'RULING-1: retries are 3')"
check "contract content"            "yes" "$(contains "$(content_of behavioral-contracts.md)" 'CONTRACT-1: p99 < 50ms')"
check "quality content + advisory"  "yes" "$(contains "$(content_of spec-quality.md)" 'did not block the build')"
check "forge log content"           "yes" "$(contains "$(content_of spec-forge-log.md)" 'forge attempt 1: pinned timeout to 30s')"
check "forge NOTE"                  "yes" "$(contains "$(content_of spec-forge-log.md)" 'SPEC.md was auto-edited by the spec-forge loop')"
check "plan placeholder gone"       "no"  "$(contains "$(content_of milestones.md)" 'Decompose did not write a plan')"
check "no-hardening note gone"      "no"  "$(contains "$(content_of spec-forge-log.md)" 'no auto-hardening')"
check "no marker under budget"     "no"  "$(contains "$OUT" 'truncated: kept first')"

# 3. Oversized plan: six ~420 KiB documents exceed the 1 MiB guard budget
# (#802). The script must exit 0, emit valid JSON under the budget AND inside
# the gate's content caps (1 MiB total, 256 KiB per attachment), keep all six
# attachments in review order, and mark every truncated document with its
# original byte count.
big_doc() { # path label — ~420000 bytes of labeled lines, pipe-free
  awk -v lab="$2" -v want=420000 'BEGIN{
    i = 0; n = 0
    while (n < want) {
      s = lab " line " i " ................................................"
      print s
      n += length(s) + 1
      i++
    }
  }' > "$1"
}
for doc in $DOCS; do big_doc "$WORK/.ai/decisions/$doc" "$doc"; done
run
out_bytes="$(bytes_of)"
check "oversized: exit 0"            "0" "$RC"
check "oversized: valid JSON"        "array" "$(jq -r '.gate_attachments | type' <<<"$OUT" 2>/dev/null || echo invalid)"
check "oversized: jq -e parses"      "0" "$(jq -e . >/dev/null 2>&1 <<<"$OUT"; echo $?)"
check "oversized: six attachments"   "6" "$(jq -r '.gate_attachments | length' <<<"$OUT")"
check "oversized: names in order"    "$WANT_NAMES" "$(names)"
check "oversized: under budget"      "yes" "$([ "$out_bytes" -le "$BUDGET" ] && echo yes || echo no)"
check "oversized: gate total cap"    "yes" "$([ "$(gate_total_bytes)" -le 1048576 ] && echo yes || echo no)"
check "oversized: gate per-doc cap"  "yes" "$([ "$(gate_max_bytes)" -le 262144 ] && echo yes || echo no)"
check "oversized: head retained"     "yes" "$(contains "$(content_of milestones.md)" 'milestones.md line 0 ')"
MILESTONES_SIZE="$(wc -c < "$WORK/.ai/decisions/milestones.md" | tr -d '[:space:]')"
check "oversized: marker names byte count" "yes" \
  "$(contains "$(content_of milestones.md)" "of $MILESTONES_SIZE bytes")"
for doc in $DOCS; do
  doc_content="$(content_of "$doc")"
  check "oversized $doc non-empty"    "yes" "$([ -n "$doc_content" ] && echo yes || echo no)"
  check "oversized $doc marker"       "yes" "$(has_re_in "$doc_content" '_… truncated: kept first [0-9]+ of [0-9]+ bytes …_')"
done

# 4. Halving retry: six 400,000-byte "a\n" documents. JSON escaping doubles
# each newline, so try 1 (cap 170000 → ~1.53 MB of JSON) is over the 1 MiB
# budget and try 2 (cap 85000 → ~766 KB) must fit (#802).
an_doc() { awk -v n="$2" 'BEGIN{ for (i = 0; i < n; i++) printf "a\n" }' > "$1"; }
for doc in $DOCS; do an_doc "$WORK/.ai/decisions/$doc" 200000; done
run
out_bytes="$(bytes_of)"
check "halving: exit 0"             "0" "$RC"
check "halving: valid JSON"         "array" "$(jq -r '.gate_attachments | type' <<<"$OUT" 2>/dev/null || echo invalid)"
check "halving: six attachments"    "6" "$(jq -r '.gate_attachments | length' <<<"$OUT")"
check "halving: names in order"     "$WANT_NAMES" "$(names)"
check "halving: under budget"       "yes" "$([ "$out_bytes" -le "$BUDGET" ] && echo yes || echo no)"
check "halving: gate total cap"     "yes" "$([ "$(gate_total_bytes)" -le 1048576 ] && echo yes || echo no)"
check "halving: marker uses halved cap" "yes" \
  "$(contains "$(content_of milestones.md)" 'kept first 85000 of 400000 bytes')"
for doc in $DOCS; do
  doc_content="$(content_of "$doc")"
  check "halving $doc non-empty"     "yes" "$([ -n "$doc_content" ] && echo yes || echo no)"
  check "halving $doc marker"        "yes" "$(has_re_in "$doc_content" '_… truncated: kept first 85000 of [0-9]+ bytes …_')"
done

# 5. Budget boundary: at exactly BUDGET the script prints as-is with no marker;
# one byte more enters the truncation path. Six equal ASCII documents keep
# each attachment under the gate's 256 KiB per-attachment cap.
x_doc() { awk -v n="$2" 'BEGIN{ for (i = 0; i < n; i++) printf "x" }' > "$1"; }
for doc in $DOCS; do x_doc "$WORK/.ai/decisions/$doc" 1000; done
run
base_bytes="$(bytes_of)"
delta=$((BUDGET - base_bytes))
each=$((delta / 6))
rem=$((delta % 6))
idx=0
for doc in $DOCS; do
  n=$((1000 + each))
  [ "$idx" -lt "$rem" ] && n=$((n + 1))
  x_doc "$WORK/.ai/decisions/$doc" "$n"
  idx=$((idx + 1))
done
run
out_bytes="$(bytes_of)"
check "boundary: exit 0"            "0" "$RC"
check "boundary: exactly BUDGET"    "$BUDGET" "$out_bytes"
check "boundary: no marker at BUDGET" "no" "$(contains "$OUT" 'truncated: kept first')"
check "boundary: valid JSON"        "array" "$(jq -r '.gate_attachments | type' <<<"$OUT" 2>/dev/null || echo invalid)"
printf 'y' >> "$WORK/.ai/decisions/spec-forge-log.md"
run
out_bytes="$(bytes_of)"
check "boundary+1: exit 0"          "0" "$RC"
check "boundary+1: under budget"    "yes" "$([ "$out_bytes" -le "$BUDGET" ] && echo yes || echo no)"
check "boundary+1: marker present"  "yes" "$(contains "$OUT" 'truncated: kept first')"

# 6. Summary fallback: with the shipped constants the four truncation tries
# always fit, so the defensive fallback is exercised through a copy whose
# BUDGET is forced to 200 bytes (too small for six marker-only documents).
sed 's/^BUDGET=1048576$/BUDGET=200/' "$SCRIPT" > "$STATE/tiny-budget.sh"
check "fallback: budget override applied" "1" "$(grep -c '^BUDGET=200$' "$STATE/tiny-budget.sh")"
run_script "$STATE/tiny-budget.sh"
check "fallback: exit 0"            "0" "$RC"
check "fallback: valid JSON"        "array" "$(jq -r '.gate_attachments | type' <<<"$OUT" 2>/dev/null || echo invalid)"
check "fallback: single summary"    "plan-summary.md" "$(names)"
check "fallback: summary names budget" "yes" \
  "$(contains "$(content_of plan-summary.md)" 'stayed over the 200-byte budget')"
for doc in $DOCS; do
  check "fallback summary lists $doc" "yes" "$(contains "$(content_of plan-summary.md)" "- $doc: ")"
done

# 7. UTF-8 boundary: a document of U+2500 box-drawing runes (3 bytes each)
# cut at 170000 bytes lands mid-rune. The script must back off to a rune
# boundary so the marker follows clean text with no U+FFFD replacement char
# (170000 - 2 = 169998 bytes kept).
box_doc() { awk -v n="$2" 'BEGIN{ for (i = 0; i < n; i++) printf "\342\224\200" }' > "$1"; }
for doc in $DOCS; do printf 'small %s\n' "$doc" > "$WORK/.ai/decisions/$doc"; done
box_doc "$WORK/.ai/decisions/milestones.md" 100000
run
box_content="$(content_of milestones.md)"
out_bytes="$(bytes_of)"
REPLACEMENT="$(printf '\357\277\275')"
printf '%s' "$box_content" > "$STATE/box-content.txt"
check "utf8: exit 0"                 "0" "$RC"
check "utf8: under budget"           "yes" "$([ "$out_bytes" -le "$BUDGET" ] && echo yes || echo no)"
check "utf8: marker reports backed-off kept count" "yes" \
  "$(contains "$box_content" 'kept first 169998 of 300000 bytes')"
check "utf8: box rune retained"      "yes" "$(contains "$box_content" '─')"
check "utf8: no U+FFFD"              "no" "$(contains "$box_content" "$REPLACEMENT")"
if command -v iconv >/dev/null 2>&1; then
  iconv -f UTF-8 -t UTF-8 < "$STATE/box-content.txt" > "$STATE/box-valid.txt" 2>/dev/null
  box_rc=$?
  check "utf8: content is valid UTF-8" "0" "$box_rc"
  check "utf8: valid iconv produced bytes" "yes" \
    "$([ "$(wc -c < "$STATE/box-valid.txt" | tr -d '[:space:]')" -gt 0 ] && echo yes || echo no)"
else
  echo "ok: skipped (no iconv): utf8: content is valid UTF-8"
  echo "ok: skipped (no iconv): utf8: valid iconv produced bytes"
fi

# 8. Invalid UTF-8: 100,000 bytes of 0xFF. jq --rawfile rewrites each invalid
# byte to U+FFFD (3 bytes), so the emitted content is 300,000 decoded bytes —
# over the gate's 256 KiB per-attachment cap even though the raw file
# (100,000) is under it. The guard must measure DECODED sizes, truncate to a
# cap that decodes inside the gate cap, and emit the marker (#802).
for doc in $DOCS; do printf 'small %s\n' "$doc" > "$WORK/.ai/decisions/$doc"; done
bad_doc() { awk -v n="$2" 'BEGIN{ for (i = 0; i < n; i++) printf "\377" }' > "$1"; }
bad_doc "$WORK/.ai/decisions/milestones.md" 100000
run
out_bytes="$(bytes_of)"
check "invalid-utf8: exit 0"         "0" "$RC"
check "invalid-utf8: valid JSON"     "array" "$(jq -r '.gate_attachments | type' <<<"$OUT" 2>/dev/null || echo invalid)"
check "invalid-utf8: six attachments" "6" "$(jq -r '.gate_attachments | length' <<<"$OUT")"
check "invalid-utf8: names in order" "$WANT_NAMES" "$(names)"
check "invalid-utf8: under budget"   "yes" "$([ "$out_bytes" -le "$BUDGET" ] && echo yes || echo no)"
check "invalid-utf8: gate per-doc cap" "yes" "$([ "$(gate_max_bytes)" -le 262144 ] && echo yes || echo no)"
check "invalid-utf8: gate total cap" "yes" "$([ "$(gate_total_bytes)" -le 1048576 ] && echo yes || echo no)"
check "invalid-utf8: marker present" "yes" \
  "$(contains "$(content_of milestones.md)" '_… truncated: kept first ')"
check "invalid-utf8: other docs intact" "yes" \
  "$(contains "$(content_of requirement-coverage.md)" 'small requirement-coverage.md')"

if [ "$fail" = 0 ]; then echo "ALL PASS"; else echo "SOME FAILED"; exit 1; fi
