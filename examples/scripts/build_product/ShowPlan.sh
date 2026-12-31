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

# The array order is the review order: plan first, forge log last.
jq -c -n \
  --rawfile milestones "$TMP/milestones.md" \
  --rawfile coverage "$TMP/requirement-coverage.md" \
  --rawfile ambiguities "$TMP/spec-ambiguities.md" \
  --rawfile contracts "$TMP/behavioral-contracts.md" \
  --rawfile quality "$TMP/spec-quality.md" \
  --rawfile forge "$TMP/spec-forge-log.md" \
  '{gate_attachments: [
    {name: "milestones.md", content: $milestones},
    {name: "requirement-coverage.md", content: $coverage},
    {name: "spec-ambiguities.md", content: $ambiguities},
    {name: "behavioral-contracts.md", content: $contracts},
    {name: "spec-quality.md", content: $quality},
    {name: "spec-forge-log.md", content: $forge}
  ]}'
