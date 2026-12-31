set -u
# Emit the six plan/review documents as named gate attachments (#789) in the
# shape the ApprovePlan gate reads from ctx.gate_attachments (#788):
#   {"gate_attachments": [{"name": "...", "content": "..."}, ...]}
# The tool node declares `writes: gate_attachments`, so the engine extracts the
# array into the context key. Every document always exists: a missing file
# becomes a short "(not found)" note inside the attachment, never a non-zero
# exit that would route ShowPlan -> AbortRun.
# Requires jq >= 1.6 (--rawfile) on PATH: it builds the escaped JSON.

TMP="$(mktemp -d)" || exit 1
trap 'rm -rf "$TMP"' EXIT

# write_doc NAME SOURCE_PATH FALLBACK [LEAD_NOTE]
# A present file is copied verbatim (with the optional lead note above it); a
# missing file becomes the fallback note.
write_doc() {
  doc_name="$1"
  doc_path="$2"
  doc_fallback="$3"
  doc_lead="${4:-}"
  if [ -f "$doc_path" ]; then
    if [ -n "$doc_lead" ]; then
      printf '%s\n\n' "$doc_lead" > "$TMP/$doc_name"
    else
      : > "$TMP/$doc_name"
    fi
    cat "$doc_path" >> "$TMP/$doc_name"
  else
    printf '%s\n' "$doc_fallback" > "$TMP/$doc_name"
  fi
}

write_doc milestones.md .ai/decisions/milestones.md \
  '_(milestones.md not found — Decompose did not write a plan)_'

write_doc requirement-coverage.md .ai/decisions/requirement-coverage.md \
  '_(requirement-coverage.md not found)_'

write_doc spec-ambiguities.md .ai/decisions/spec-ambiguities.md \
  '_(spec-ambiguities.md not found — ReadSpec did not write rulings)_'

write_doc behavioral-contracts.md .ai/decisions/behavioral-contracts.md \
  '_(behavioral-contracts.md not found)_'

# shellcheck disable=SC2016 # the backticks are literal markdown, not a command substitution
write_doc spec-quality.md .ai/decisions/spec-quality.md \
  '_(spec-quality.md not found — SpecLint did not write findings)_' \
  '_Warnings here (rules d/e/i) did not block the build — they are the spots where agents will guess. Enrich SPEC.md and choose `adjust` if a guess would be wrong._'

write_doc spec-forge-log.md .ai/decisions/spec-forge-log.md \
  '_(no auto-hardening — SPEC.md passed coherence as written)_' \
  '_NOTE: SPEC.md was auto-edited by the spec-forge loop. Each ruling below changed the source of truth — review before approving._'

# Budget for the rendered JSON payload in bytes. Two caps sit above this tool:
#   - the ShowPlan node in examples/build_product.dip declares output_limit:
#     2097152, and the engine keeps the TAIL when a run exceeds the tool cap —
#     an oversized payload reaches ApprovePlan as invalid JSON and the gate
#     opens with zero attachments (#802);
#   - the ApprovePlan gate itself bounds every attachment to 256 KiB and the
#     TOTAL attachment content to 1 MiB (pipeline/events_gate.go,
#     boundGateAttachments in pipeline/handlers/human_attachments.go): once
#     the total is spent, later attachments keep their Name with empty Content
#     and Truncated true, so a payload in that band still loses documents.
# JSON encoding is never shorter than the decoded content (quotes, keys and
# escapes only add bytes; non-ASCII UTF-8 passes through), so keeping the JSON
# at or under 1 MiB keeps the total content under the gate's 1 MiB total cap.
# BUDGET equals pipeline.GateMaxAttachmentsTotalBytes; the tool cap stays a
# backstop.
BUDGET=1048576
# Per-attachment content cap the gate enforces
# (pipeline.GateMaxAttachmentBytes, 256 KiB). A single document over this is
# clipped by the gate without a marker, so it also forces the truncation path.
MAX_ATTACHMENT_BYTES=262144
# Per-document raw cap for the first truncation retry. 6 * 170000 = 1,020,000
# bytes of kept content leaves ~28 KiB under BUDGET for the six marker lines,
# the JSON keys/names and any escaping; the cap halves if the rebuilt JSON is
# still over budget (bounded loop, then the summary fallback below).
INITIAL_CAP=170000

DOCS="milestones.md requirement-coverage.md spec-ambiguities.md behavioral-contracts.md spec-quality.md spec-forge-log.md"

# byte_size PATH — the file's byte length, digits only.
byte_size() {
  wc -c < "$1" | tr -d '[:space:]'
}

# emit_json DIR OUT — render the gate_attachments JSON from the documents in
# DIR to OUT. The shape and key order are unchanged from #789 (array order is
# the review order: plan first, forge log last).
emit_json() {
  jq -c -n \
    --rawfile milestones "$1/milestones.md" \
    --rawfile coverage "$1/requirement-coverage.md" \
    --rawfile ambiguities "$1/spec-ambiguities.md" \
    --rawfile contracts "$1/behavioral-contracts.md" \
    --rawfile quality "$1/spec-quality.md" \
    --rawfile forge "$1/spec-forge-log.md" \
    '{gate_attachments: [
      {name: "milestones.md", content: $milestones},
      {name: "requirement-coverage.md", content: $coverage},
      {name: "spec-ambiguities.md", content: $ambiguities},
      {name: "behavioral-contracts.md", content: $contracts},
      {name: "spec-quality.md", content: $quality},
      {name: "spec-forge-log.md", content: $forge}
    ]}' > "$2"
}

# partial_utf8_bytes PATH — how many trailing bytes (0-4) of PATH form an
# incomplete UTF-8 sequence. A byte-offset cut can land mid-rune; dropping
# those bytes keeps the kept text valid UTF-8 (the Go side's truncateUTF8
# backs off the same way), so the marker never follows a split rune.
partial_utf8_bytes() {
  ps="$(byte_size "$1")"
  if [ "$ps" -le 0 ]; then
    echo 0
    return 0
  fi
  start=$((ps - 4))
  [ "$start" -lt 0 ] && start=0
  tail_bytes="$(od -An -tu1 -v -j "$start" -N $((ps - start)) "$1")"
  printf '%s\n' "$tail_bytes" | awk '
    { for (i = 1; i <= NF; i++) b[++n] = $i }
    END {
      if (n == 0) { print 0; exit }
      c = 0; k = n
      while (k >= 1 && b[k] >= 128 && b[k] <= 191) { c++; k-- }
      if (c == 0) {
        # ASCII last byte is complete; a lead or invalid byte (>=192) starts a
        # sequence that never finished.
        print (b[n] >= 192 ? 1 : 0); exit
      }
      lead = (k >= 1) ? b[k] : 0
      if (lead >= 240 && lead <= 247) need = 4
      else if (lead >= 224 && lead <= 239) need = 3
      else if (lead >= 194 && lead <= 223) need = 2
      else need = 0
      if (need == 0) { print c; exit }   # orphan continuation bytes
      have = c + 1                       # continuations + the lead itself
      print ((have < need) ? have : 0)
    }'
}

# cut_head SRC OUT CAP — copy at most the first CAP bytes of SRC to OUT,
# backing off to a UTF-8 rune boundary when CAP lands inside a rune.
cut_head() {
  dd if="$1" of="$2" bs="$3" count=1 2>/dev/null
  drop="$(partial_utf8_bytes "$2")"
  [ "$drop" -gt 0 ] || return 0
  keep=$(($3 - drop))
  if [ "$keep" -gt 0 ]; then
    dd if="$1" of="$2" bs="$keep" count=1 2>/dev/null
  else
    : > "$2"
  fi
}

# truncate_docs CAP — stage each document into $TMP/trunc keeping only its
# first CAP bytes (on a rune boundary); a cut document gains a visible marker
# line naming the kept and original byte counts. A document at or under CAP is
# copied whole.
truncate_docs() {
  mkdir -p "$TMP/trunc"
  for doc in $DOCS; do
    total="$(byte_size "$TMP/$doc")"
    if [ "$total" -le "$1" ]; then
      cp "$TMP/$doc" "$TMP/trunc/$doc"
    else
      cut_head "$TMP/$doc" "$TMP/trunc/$doc" "$1"
      kept="$(byte_size "$TMP/trunc/$doc")"
      printf '\n_… truncated: kept first %s of %s bytes …_\n' "$kept" "$total" >> "$TMP/trunc/$doc"
    fi
  done
}

# attachment_over_cap FILE — true when any attachment's DECODED content in
# the rendered JSON FILE exceeds MAX_ATTACHMENT_BYTES. jq --rawfile rewrites
# each invalid UTF-8 byte to U+FFFD (3 bytes), so the raw staged file size
# understates what the gate receives.
attachment_over_cap() {
  jq -e --argjson cap "$MAX_ATTACHMENT_BYTES" \
    '[.gate_attachments[].content | utf8bytelength] | max > $cap' "$1" >/dev/null
}

# over_gate_caps — true when $TMP/plan.json exceeds BUDGET or any rendered
# attachment's decoded content exceeds the gate's per-attachment cap, so the
# payload must be truncated before it reaches ApprovePlan.
over_gate_caps() {
  [ "$(byte_size "$TMP/plan.json")" -gt "$BUDGET" ] && return 0
  attachment_over_cap "$TMP/plan.json" && return 0
  return 1
}

emit_json "$TMP" "$TMP/plan.json" || exit 1
if ! over_gate_caps; then
  cat "$TMP/plan.json"
  exit 0
fi

# Over budget (or a single document over the gate's per-attachment cap):
# re-emit with a per-document cap, halving the cap while the rebuilt JSON is
# still over the budget (4 tries; with these constants try 4 always fits).
cap="$INITIAL_CAP"
tries=0
while [ "$tries" -lt 4 ]; do
  truncate_docs "$cap"
  if emit_json "$TMP/trunc" "$TMP/plan.json"; then
    if [ "$(byte_size "$TMP/plan.json")" -le "$BUDGET" ] && \
       ! attachment_over_cap "$TMP/plan.json"; then
      cat "$TMP/plan.json"
      exit 0
    fi
  fi
  cap=$((cap / 2))
  tries=$((tries + 1))
done

# Final fallback, kept as a defensive last resort (unreachable with the
# shipped constants: cap 21250 yields at most ~766 KiB even if every byte
# expands to a six-byte \uXXXX escape): one summary document naming every
# file and its byte size.
summary="$TMP/plan-summary.md"
printf '_(ShowPlan output stayed over the %s-byte budget even with every document truncated; document sizes below)_\n' "$BUDGET" > "$summary"
for doc in $DOCS; do
  printf '\n- %s: %s bytes\n' "$doc" "$(byte_size "$TMP/$doc")" >> "$summary"
done
jq -c -n --rawfile summary "$summary" \
  '{gate_attachments: [{name: "plan-summary.md", content: $summary}]}'
