# ABOUTME: Build, test, and quality gate targets for the tracker project.
# ABOUTME: Provides build targets, quality enforcement, and release helpers.

.PHONY: build test test-race test-short test-scripts lint dippin-test fmt fmt-check vet coverage \
        doctor complexity complexity-update complexity-report docs-check shell-check gen-models gen-activity-schema ci install clean setup-hooks \
        tools-jail-check gate-tests windows-build-smoke verify-binaries

GOCACHE ?= $(CURDIR)/.gocache
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS  = -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)
COVERAGE_THRESHOLD ?= 80

# Complexity thresholds
CYCLO_MAX     ?= 8
COGNITIVE_MAX ?= 8
FILE_MAX_LINES ?= 500
GOCYCLO_VERSION   ?= v0.6.0
GOCOGNIT_VERSION  ?= v1.2.1

# ─── Build ───────────────────────────────────────────────

build:
	mkdir -p bin
	GOCACHE=$(GOCACHE) go build -ldflags "$(LDFLAGS)" -o bin/tracker ./cmd/tracker
	GOCACHE=$(GOCACHE) go build -o bin/tracker-conformance ./cmd/tracker-conformance

INSTALL_DIR ?= $(if $(XDG_BIN_HOME),$(XDG_BIN_HOME),$(HOME)/.local/bin)

install: build
	mkdir -p "$(INSTALL_DIR)"
	cp bin/tracker "$(INSTALL_DIR)/tracker"
	@echo "Installed tracker to $(INSTALL_DIR)/tracker"

clean:
	rm -rf bin/ .gocache/

# ─── Quality Gates ───────────────────────────────────────

# The Go-file scope lives in one place: scripts/complexity/gate.sh. It owns
# list_go_files() (prunes local/generated trees) and list_files() (production
# only); the format targets, complexity-report, and the complexity gate all read
# it, so no target can drift onto a different file set (#838).
# LIST_GO_FILES is NUL-separated for xargs -0; PROD_GO_FILES is newline-separated.
LIST_GO_FILES = bash scripts/complexity/gate.sh files0
PROD_GO_FILES = bash scripts/complexity/gate.sh prod-files

fmt:
	$(LIST_GO_FILES) | xargs -0 gofmt -w

# A file gofmt cannot parse fails the check: gofmt prints the error, and xargs
# passes on its non-zero exit.
fmt-check:
	@UNFORMATTED=$$($(LIST_GO_FILES) | xargs -0 gofmt -l) || { echo "gofmt: failed (see errors above)"; exit 1; }; \
	test -z "$$UNFORMATTED" || { echo "gofmt: files need formatting:"; echo "$$UNFORMATTED"; exit 1; }

vet:
	go vet ./...

test:
	GOCACHE=$(GOCACHE) go test ./...

test-short:
	GOCACHE=$(GOCACHE) go test ./... -short

# Shell fixture suites that live beside the example workflow scripts
# (examples/scripts/<workflow>/<Name>_test.sh and the subgraph script tests).
# This target runs them through the Go harness (TestExampleScripts,
# pipeline/example_scripts_test.go) rather than with bash directly, so both
# ways of running the suites get the same hermetic environment: a throwaway
# HOME, no global/system git config, no inherited GIT_* state. Run directly,
# a global core.hooksPath hid the hooks the suites install and 16 checks
# failed (#675). The harness also applies the SIGPIPE stress preamble
# (scripts/shell/pipe-stress.bash, #658); TRACKER_SCRIPT_PIPE_STRESS=0 opts
# out. SUITE=<Name>_test.sh runs only the suites with that file name.
# go test exits 0 when -run matches nothing (a misspelled SUITE) or when the
# harness skips for a missing dependency, so the target fails unless at least
# one suite actually started.
test-scripts:
	@out=$$(mktemp) rcf=$$(mktemp); \
	{ GOCACHE=$(GOCACHE) go test ./pipeline -count=1 -v -run 'TestExampleScripts$(if $(SUITE),/$(SUITE))'; echo $$? > "$$rcf"; } 2>&1 | tee "$$out"; \
	rc=$$(cat "$$rcf"); \
	if ! grep -q '^=== RUN   TestExampleScripts/' "$$out"; then \
	  echo "test-scripts: no suite ran$(if $(SUITE), (SUITE=$(SUITE) matched nothing),) — see the output above"; rc=1; \
	fi; \
	rm -f "$$out" "$$rcf"; exit $$rc

test-race:
	GOCACHE=$(GOCACHE) go test -race -short ./pipeline/... ./tui/... ./agent/... ./cmd/tracker-conformance/...

coverage:
	@go test ./pipeline/... -short -coverprofile=coverage.out > /dev/null 2>&1
	@TOTAL=$$(go tool cover -func=coverage.out | tail -1 | awk '{print $$NF}' | tr -d '%'); \
	echo "Pipeline coverage: $${TOTAL}%"; \
	if [ $$(echo "$${TOTAL} < $(COVERAGE_THRESHOLD)" | bc -l) -eq 1 ]; then \
		echo "FAIL: coverage $${TOTAL}% < $(COVERAGE_THRESHOLD)% threshold"; \
		exit 1; \
	fi
	@rm -f coverage.out

# ─── Complexity ──────────────────────────────────────────

# Complexity ratchet (#468): grandfathered baseline that may only shrink.
# Fails only on NEW or WORSE violations vs scripts/complexity/baseline.txt.
complexity:
	@bash scripts/complexity/gate.sh gate

# Regenerate the grandfathered baseline after a legitimate decomposition.
# The committed baseline may only shrink (enforced in CI).
complexity-update:
	@bash scripts/complexity/gate.sh update

# Doc-drift gate: every CLI command must be documented on the website.
# (The release-version half runs in release.yml, gated on the tag.)
docs-check:
	@bash scripts/docs/gate.sh cli-coverage
	@bash scripts/docs/gate.sh models
	@bash scripts/docs/gate.sh activity-schema

# Shell-hygiene gate (#658): no script that enables pipefail may pipe into an
# early-exiting consumer (grep -q/-l/-L/-m, head, `sed … q`, read, cmp -s) —
# the producer's SIGPIPE (141) turns a present needle into a false negative.
# Fixture suites use the pipe-free helpers in examples/scripts/*/test_helpers.sh.
# Contract fixtures: scripts/shell/gate_test.sh (run in CI).
shell-check:
	@bash scripts/shell/gate.sh pipe-consumers

# gen-models: regenerate the website's Models & Providers table from llm/catalog.go.
# Run this after changing the model catalog; the docs-check gate enforces it.
gen-models:
	@go run ./scripts/gen/models

# gen-activity-schema: regenerate the activity-log reader sources from the single
# field authority (scripts/gen/activitylog/schema.go). Run this after adding a
# field; the docs-check gate (activity-schema) enforces it.
gen-activity-schema:
	@go run ./scripts/gen/activitylog

complexity-report:
	@echo "═══ Complexity Report ═══"
	@echo ""
	@echo "--- Top 10 cyclomatic complexity (production code) ---"
	@gocyclo -top 10 $$($(PROD_GO_FILES)) 2>&1 | head -10
	@echo ""
	@echo "--- Top 10 cognitive complexity (production code) ---"
	@gocognit -top 10 $$($(PROD_GO_FILES)) 2>&1 | head -10
	@echo ""
	@echo "--- Files over $(FILE_MAX_LINES) code lines (production code) ---"
	@for f in $$($(PROD_GO_FILES)); do \
		LINES=$$(bash scripts/complexity/gate.sh code-lines "$$f"); \
		if [ "$$LINES" -gt $(FILE_MAX_LINES) ]; then \
			printf "  %6d  %s\n" "$$LINES" "$$f"; \
		fi; \
	done | sort -rn
	@echo ""
	@echo "--- Summary ---"
	@echo "  Cyclomatic > $(CYCLO_MAX):  $$(gocyclo -over $(CYCLO_MAX) $$($(PROD_GO_FILES)) 2>&1 | wc -l | tr -d ' ') functions"
	@echo "  Cognitive > $(COGNITIVE_MAX): $$(gocognit -over $(COGNITIVE_MAX) $$($(PROD_GO_FILES)) 2>&1 | wc -l | tr -d ' ') functions"
	@echo "  Files > $(FILE_MAX_LINES) LOC:  $$(for f in $$($(PROD_GO_FILES)); do \
		N=$$(bash scripts/complexity/gate.sh code-lines "$$f"); \
		[ "$$N" -gt $(FILE_MAX_LINES) ] && echo 1; \
	done | wc -l | tr -d ' ') files"

# ─── Lint ────────────────────────────────────────────────

# DIPPIN_VERSION is derived from go.mod so the local `dippin` binary and
# the go module always match. This avoids "unrecognized field" failures
# when a contributor's PATH binary lags behind the dep bump.
DIPPIN_VERSION := $(shell awk '/github.com\/2389-research\/dippin-lang/ {print $$2}' go.mod)
DIPPIN := go run github.com/2389-research/dippin-lang/cmd/dippin@$(DIPPIN_VERSION)

# The Dippin lint gate is fail-closed: scripts/dippin/gate.sh derives the pinned
# version from go.mod (single authority), parses each check's JSON, and fails
# loudly on a command error, malformed output, or an empty input set — never
# coercing failure to zero errors. See scripts/dippin/gate_test.sh for the
# contract fixtures.
lint:
	@bash scripts/dippin/gate.sh lint 'examples/*.dip'

# Scenario suites: `dippin test` on every example .dip with a sibling
# .test.json, through the same fail-closed gate (no summary, zero tests or any
# failure fails it). Nothing ran them before, and build_product's rotted.
dippin-test:
	@bash scripts/dippin/gate.sh test 'examples/*.dip'

doctor:
	@FAIL=0; \
	for f in examples/explain.dip examples/quickfix.dip examples/ask_and_execute.dip examples/build_product.dip examples/build_product_with_superspec.dip examples/manager_loop_demo.dip; do \
		GRADE=$$($(DIPPIN) doctor "$$f" 2>&1 | grep 'Grade' | sed 's/.*Grade: //' | sed 's/  .*//'); \
		SCORE=$$($(DIPPIN) doctor "$$f" 2>&1 | grep 'Score' | sed 's/.*Score: //' | sed 's/\/100//'); \
		printf "%-50s %s  %s/100\n" "$$(basename $$f)" "$$GRADE" "$$SCORE"; \
		if [ "$$GRADE" != "A" ]; then \
			FAIL=1; \
		fi; \
	done; \
	if [ "$$FAIL" -gt 0 ]; then echo "FAIL: core pipelines must be grade A"; exit 1; fi
	@echo "All core pipelines grade A (via $(DIPPIN_VERSION))"

# ─── Agent-tool jail lint ────────────────────────────────

# tools-jail-check flags direct filesystem-mutation / subprocess calls in
# agent/tools/ that bypass the ExecutionEnvironment seam guarding the
# writable_paths jail (#283, refs #275/#272). It watches os, os/exec, io/ioutil,
# and syscall. The single legal exception — an env==nil fallback — must carry a
# //jail:allow-unjailed-fallback marker on its function. See
# docs/architecture/agent-tool-jail-checklist.md.
tools-jail-check:
	@GOCACHE=$(GOCACHE) go run ./tools/jailcheck agent/tools

# ─── CI (all gates in sequence) ──────────────────────────

# Contract fixtures for every scripts/*/gate.sh. One loop over the glob so a new
# gate cannot ship without its gate_test.sh and CI never needs a matching edit
# (#838). Fails closed when the glob matches nothing.
gate-tests:
	@set -e; found=0; for t in scripts/*/gate_test.sh; do \
		[ -f "$$t" ] || continue; \
		found=1; echo "== $$t"; bash "$$t"; \
	done; \
	if [ "$$found" -eq 0 ]; then echo "FATAL: no scripts/*/gate_test.sh found" >&2; exit 1; fi

# Cross-compile smoke test for Windows (#661). Scoped to ./agent/... — the
# package whose verify-after-edit loop is now Windows-portable; the full
# `GOOS=windows go build ./...` is tracked as a follow-up (#661, ci.yml).
windows-build-smoke:
	GOOS=windows GOARCH=amd64 go build ./agent/...

verify-binaries:
	./bin/tracker --help
	./bin/tracker-conformance list-handlers | grep -F stack.manager_loop

# One gate list, shared by local `make ci` and .github/workflows/ci.yml (which
# calls this target). CI adds only the PR-only baseline-shrinks comparison and
# artifact upload; the gates themselves are defined here and nowhere else.
ci: fmt-check vet build windows-build-smoke test-short test-race coverage gate-tests lint dippin-test doctor tools-jail-check docs-check shell-check complexity verify-binaries
	@echo ""
	@echo "═══ All CI gates passed ═══"

# ─── Setup ───────────────────────────────────────────────

setup-hooks:
	ln -sf ../../.pre-commit .git/hooks/pre-commit
	@echo "Pre-commit hook installed"
