#!/usr/bin/env bash
# ABOUTME: Complexity ratchet — grandfathers a baseline of gocyclo/gocognit/file-size
# ABOUTME: violations that may only shrink; fails on NEW or WORSE debt (#468).
set -euo pipefail

CYCLO_MAX="${CYCLO_MAX:-8}"
COGNITIVE_MAX="${COGNITIVE_MAX:-8}"
FILE_MAX_LINES="${FILE_MAX_LINES:-500}"
GOCYCLO_VERSION="${GOCYCLO_VERSION:-v0.6.0}"
GOCOGNIT_VERSION="${GOCOGNIT_VERSION:-v1.2.1}"
BASELINE="${BASELINE:-scripts/complexity/baseline.txt}"

# Sort in byte order so baseline.txt comes out the same under any locale; a
# UTF-8 locale folds case and reorders lines, which buries real shrinks in noise.
export LC_ALL=C

# The one source of truth for the Go file scope shared by the Makefile
# (fmt/fmt-check), complexity-report, and this gate's scan. Prunes only local or
# generated trees; tests are included here and filtered by list_files() for the
# metrics. cmd/tracker-conformance is in scope: the conformance harness is
# ratcheted like the rest of the repo (#838).
list_go_files() {
  find . -type f -name '*.go' \
    -not -path './vendor/*' \
    -not -path './.git/*' \
    -not -path './.worktrees/*' \
    -not -path './.scratch/*' \
    -not -path './.claude/*' \
    -not -path './.gocache/*' \
    -not -path './bin/*' \
    -not -path './node_modules/*' | sort
}

# Production Go only (no *_test.go): the scope of the complexity metrics.
list_files() {
  list_go_files | grep -v '_test\.go$'
}

# Code lines for the file-size ratchet: non-blank, non-comment-only lines (a
# leading // marks a comment line, so ABOUTME headers do not count). Matches the
# audit's "code" column (pipeline-core §1.6/J) so prose no longer drives file
# splits (#838).
code_lines() { # <file>
  grep -cvE '^[[:space:]]*(//.*)?$' "$1" || true
}

# Verify a pinned analyzer actually builds and runs before we trust an empty
# result to mean "no violations". A trivial file with an impossible threshold
# exits 0 iff the tool ran; a module-fetch/build failure exits non-zero and we
# hard-fail loudly instead of silently scanning nothing (#468).
ensure_tool() { # <module> <version>
  local tmp; tmp=$(mktemp -d)
  printf 'package p\nfunc F() {}\n' > "$tmp/x.go"
  if ! go run "$1@$2" -over 999 "$tmp/x.go" >/dev/null 2>&1; then
    rm -rf "$tmp"
    echo "FATAL: cannot run $1@$2 (module fetch / build failure?) — the complexity gate cannot verify anything, refusing to pass" >&2
    exit 1
  fi
  rm -rf "$tmp"
}

# Emit current violations, normalized to metric|file|func|value (line-insensitive:
# file path only, no :line:col, so entries survive ordinary edits).
scan() {
  ensure_tool "github.com/fzipp/gocyclo/cmd/gocyclo" "$GOCYCLO_VERSION"
  ensure_tool "github.com/uudashr/gocognit/cmd/gocognit" "$GOCOGNIT_VERSION"
  local files; files=$(list_files)
  [ -n "$files" ] || { echo "FATAL: complexity scan matched no Go files — scope is empty, refusing to pass" >&2; exit 1; }

  # gocyclo/gocognit exit 1 when they find over-threshold functions (by design,
  # for use as a CI gate); under pipefail that would abort the scan early via
  # xargs's propagated failure, so tolerate it here — we WANT their findings.
  # But that same exit-1 is indistinguishable by code alone from a real abort
  # (unparseable file etc), which prints NOTHING to stdout and would silently
  # scan as "0 findings". The discriminator is stderr: normal findings runs
  # write nothing to stderr from the tool itself (go run's own "exit status N"
  # trailer, which it always emits when the wrapped binary exits non-zero, is
  # filtered out as expected noise); real errors (parse failure, bad args,
  # build failure) additionally write a message before that trailer. Capture
  # stderr, strip the trailer, and FATAL if anything real remains — instead of
  # letting `|| true` swallow a broken scan (#468).
  run_metric() { # <module> <version> <threshold> <metric-label>
    local err; err=$(mktemp)
    { printf '%s\n' "$files" | xargs go run "$1@$2" -over "$3" 2>"$err" | awk -v m="$4" '{ split($4,a,":"); print m "|" a[1] "|" $3 "|" $1 }'; } || true
    grep -vE '^exit status [0-9]+$' "$err" > "$err.real" || true
    if [ -s "$err.real" ]; then
      cat "$err.real" >&2
      rm -f "$err" "$err.real"
      echo "FATAL: $1 errored during scan (see above) — refusing to scan nothing (#468)" >&2
      exit 1
    fi
    rm -f "$err" "$err.real"
  }
  run_metric "github.com/fzipp/gocyclo/cmd/gocyclo" "$GOCYCLO_VERSION" "$CYCLO_MAX" cyclo
  run_metric "github.com/uudashr/gocognit/cmd/gocognit" "$GOCOGNIT_VERSION" "$COGNITIVE_MAX" cognitive
  printf '%s\n' "$files" | while IFS= read -r f; do
    n=$(code_lines "$f")
    if [ "$n" -gt "$FILE_MAX_LINES" ]; then printf 'filesize|%s|-|%s\n' "$f" "$n"; fi
  done
}

# compare <baseline-file> <current-file> [allowed-new-patterns-file]: prints and
# exits 1 if any CURRENT entry is absent from BASELINE (NEW) or exceeds its
# baselined value (WORSE). Entries in BASELINE but not CURRENT (fixed / improved
# below threshold) are fine. NEW entries whose file path matches a glob in the
# optional allowed-new-patterns file are printed as ALLOWED and do not fail:
# baseline-shrinks uses this for files that an earlier revision excluded from the
# scan scope, so a scope expansion (un-gating a directory) is not misread as
# baseline growth (#838).
compare() {
  awk -F'|' -v allowfile="${3:-}" '
    function globmatch(path, pat,   i, c, re) {
      re = "^"
      for (i = 1; i <= length(pat); i++) {
        c = substr(pat, i, 1)
        if (c == "*") re = re ".*"
        else if (c == "?") re = re "."
        else if (index("\\^$.[]()+{}|", c) > 0) re = re "\\" c
        else re = re c
      }
      return path ~ (re "$")
    }
    BEGIN {
      npat = 0
      if (allowfile != "") {
        while ((getline line < allowfile) > 0) {
          if (line != "") patterns[++npat] = line
        }
        close(allowfile)
      }
    }
    NR==FNR { if (NF<4) next; base[$1"|"$2"|"$3]=$4; next }
    {
      if (NF<4) next
      key=$1"|"$2"|"$3; val=$4+0
      if (!(key in base)) {
        allowed = 0
        for (i = 1; i <= npat; i++) if (globmatch($2, patterns[i])) { allowed = 1; break }
        if (allowed) { print "  ALLOWED " $0 "  (newly in scope)"; next }
        print "  NEW    " $0; bad=1
      }
      else if (val > base[key]+0) { print "  WORSE  " $0 "  (baseline " base[key] ")"; bad=1 }
    }
    END { exit bad?1:0 }
  ' "$1" "$2"
}

cmd="${1:-gate}"
case "$cmd" in
  files)       list_go_files ;;
  files0)      list_go_files | tr '\n' '\0' ;;
  prod-files)  list_files ;;
  code-lines)  [ -f "${2:-}" ] || { echo "usage: gate.sh code-lines <file>" >&2; exit 2; }; code_lines "$2" ;;
  scan)   scan | sort ;;
  update) scan | sort > "$BASELINE"; echo "wrote $BASELINE ($(wc -l < "$BASELINE" | tr -d ' ') grandfathered violations)" ;;
  check)  if compare "$2" "$3" "${4:-}"; then echo "complexity gate OK: no new or worsened violations"; else
            echo "FAIL: new/worsened complexity or file-size violations above the grandfathered baseline."; echo "Fix them, or if a legitimate decomposition LOWERED a value, run 'make complexity-update' and commit the shrunk baseline."; exit 1; fi ;;
  gate)   tmp=$(mktemp); scan | sort > "$tmp"; rc=0; compare "$BASELINE" "$tmp" || rc=$?
          if [ "$rc" -eq 0 ]; then echo "complexity gate OK ($(wc -l < "$BASELINE" | tr -d ' ') grandfathered, 0 new)"; else
            echo "FAIL: new/worsened violations above the grandfathered baseline (see above)."; fi
          rm -f "$tmp"; exit "$rc" ;;
  baseline-shrinks)
          base=$(mktemp); allow=$(mktemp)
          git show "$2:$BASELINE" > "$base" 2>/dev/null || : > "$base"
          # A path the base revision excluded from the scan is newly in scope: its
          # first baseline entries are legitimate, not growth. Extract the base
          # gate.sh's -not -path patterns so baseline-shrinks enforces "no growth
          # for already-gated files" without blocking a scope expansion (#838).
          { git show "$2:scripts/complexity/gate.sh" 2>/dev/null \
              | sed -n "s/.*-not -path '\\([^']*\\)'.*/\\1/p" | sort -u > "$allow"; } || true
          rc=0; compare "$base" "$BASELINE" "$allow" || rc=$?
          if [ "$rc" -eq 0 ]; then echo "baseline OK: did not grow vs $2"; else
            echo "FAIL: $BASELINE grew (new or raised entries) vs $2 — the baseline may only shrink."; fi
          rm -f "$base" "$allow"; exit "$rc" ;;
  *) echo "usage: gate.sh [files|files0|prod-files|code-lines <file>|scan|update|gate|check <baseline> <current> [allowed-new-patterns]|baseline-shrinks <ref>]"; exit 2 ;;
esac
