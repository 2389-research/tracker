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

# Budget for the rendered JSON payload in bytes. The ShowPlan tool node in
# examples/build_product.dip declares output_limit: 2097152, and the engine
# keeps the TAIL when a run exceeds the cap — an oversized payload then reaches
# ApprovePlan as invalid JSON and the gate opens with zero attachments (#802).
# Stay safely under the cap so the payload is always valid JSON.
BUDGET=1800000
# Per-document raw cap for the first truncation retry; halved if the rebuilt
# JSON is still over budget (bounded loop, then the summary fallback below).
INITIAL_CAP=250000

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

# truncate_docs CAP — stage each document into $TMP/trunc keeping only its
# first CAP bytes; a cut document gains a visible marker line naming the kept
# and original byte counts. A document at or under CAP is copied whole.
truncate_docs() {
  mkdir -p "$TMP/trunc"
  for doc in $DOCS; do
    total="$(byte_size "$TMP/$doc")"
    if [ "$total" -le "$1" ]; then
      cp "$TMP/$doc" "$TMP/trunc/$doc"
    else
      dd if="$TMP/$doc" of="$TMP/trunc/$doc" bs="$1" count=1 2>/dev/null
      printf '\n_… truncated: kept first %s of %s bytes …_\n' "$1" "$total" >> "$TMP/trunc/$doc"
    fi
  done
}

emit_json "$TMP" "$TMP/plan.json" || exit 1
if [ "$(byte_size "$TMP/plan.json")" -le "$BUDGET" ]; then
  cat "$TMP/plan.json"
  exit 0
fi

# Over budget: re-emit with a per-document cap, halving the cap while the
# rebuilt JSON is still over the budget (4 tries).
cap="$INITIAL_CAP"
tries=0
while [ "$tries" -lt 4 ]; do
  truncate_docs "$cap"
  if emit_json "$TMP/trunc" "$TMP/plan.json"; then
    if [ "$(byte_size "$TMP/plan.json")" -le "$BUDGET" ]; then
      cat "$TMP/plan.json"
      exit 0
    fi
  fi
  cap=$((cap / 2))
  tries=$((tries + 1))
done

# Final fallback: one summary document naming every file and its byte size.
summary="$TMP/plan-summary.md"
printf '_(ShowPlan output stayed over the %s-byte budget even with every document truncated; document sizes below)_\n' "$BUDGET" > "$summary"
for doc in $DOCS; do
  printf '\n- %s: %s bytes\n' "$doc" "$(byte_size "$TMP/$doc")" >> "$summary"
done
jq -c -n --rawfile summary "$summary" \
  '{gate_attachments: [{name: "plan-summary.md", content: $summary}]}'
