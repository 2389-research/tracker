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
run() { OUT="$( (cd "$WORK" && sh "$SCRIPT") 2>"$STATE/stderr")"; RC=$?; }
# content_of NAME — the attachment's content from the JSON stdout (pipe-free
# here-string; the suite runs under pipefail / the SIGPIPE amplifier).
content_of() { jq -r --arg n "$1" '.gate_attachments[] | select(.name == $n) | .content' <<<"$OUT"; }
names() { jq -r '.gate_attachments | map(.name) | join(",")' <<<"$OUT"; }
WANT_NAMES="milestones.md,requirement-coverage.md,spec-ambiguities.md,behavioral-contracts.md,spec-quality.md,spec-forge-log.md"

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

# 3. Oversized plan: six ~400 KiB documents exceed the 1,800,000-byte guard
# budget (#802). The script must exit 0, emit valid JSON under the budget,
# keep all six attachments in review order, and mark every truncated document
# with its original byte count.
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
big_doc "$WORK/.ai/decisions/milestones.md" milestones
big_doc "$WORK/.ai/decisions/requirement-coverage.md" coverage
big_doc "$WORK/.ai/decisions/spec-ambiguities.md" ambiguities
big_doc "$WORK/.ai/decisions/behavioral-contracts.md" contracts
big_doc "$WORK/.ai/decisions/spec-quality.md" quality
big_doc "$WORK/.ai/decisions/spec-forge-log.md" forge
run
out_bytes="$(printf '%s\n' "$OUT" | wc -c | tr -d '[:space:]')"
check "oversized: exit 0"            "0" "$RC"
check "oversized: valid JSON"        "array" "$(jq -r '.gate_attachments | type' <<<"$OUT" 2>/dev/null || echo invalid)"
check "oversized: jq -e parses"      "0" "$(jq -e . >/dev/null 2>&1 <<<"$OUT"; echo $?)"
check "oversized: six attachments"   "6" "$(jq -r '.gate_attachments | length' <<<"$OUT")"
check "oversized: names in order"    "$WANT_NAMES" "$(names)"
check "oversized: under budget"      "yes" "$([ "$out_bytes" -lt 1800000 ] && echo yes || echo no)"
check "oversized: head retained"     "yes" "$(contains "$(content_of milestones.md)" 'milestones line 0 ')"
MILESTONES_SIZE="$(wc -c < "$WORK/.ai/decisions/milestones.md" | tr -d '[:space:]')"
check "oversized: marker names byte count" "yes" \
  "$(contains "$(content_of milestones.md)" "of $MILESTONES_SIZE bytes")"
for doc in milestones.md requirement-coverage.md spec-ambiguities.md behavioral-contracts.md spec-quality.md spec-forge-log.md; do
  doc_content="$(content_of "$doc")"
  check "oversized $doc non-empty"    "yes" "$([ -n "$doc_content" ] && echo yes || echo no)"
  check "oversized $doc marker"       "yes" "$(has_re_in "$doc_content" '_… truncated: kept first [0-9]+ of [0-9]+ bytes …_')"
done

if [ "$fail" = 0 ]; then echo "ALL PASS"; else echo "SOME FAILED"; exit 1; fi
