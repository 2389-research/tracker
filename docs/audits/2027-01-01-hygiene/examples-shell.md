# Hygiene audit — examples-shell

Read-only audit. Repo `/Users/clint/code/tracker` @ `9e05ceab` (main, clean).
No files modified; nothing committed, pushed, or posted.

## Scope

| Area | Files | LOC |
|---|---:|---:|
| `examples/**` (total) | 798 | 47,872 |
| — `*.dip` (32 top-level + 10 subgraph) | 42 | 8,685 |
| — `*.dot` | 18 | 10,823 |
| — `prompts/**/*.md` + `subgraphs/prompts/**/*.md` | 434 | 9,056 |
| — `scripts/**/*.sh` + `subgraphs/scripts/**/*.sh` | 297 | 18,177 |
| — `*.test.json` | 6 | 494 |
| — `*.png` | 1 | — |
| `scripts/**` (repo gates: complexity, dippin, docs, shell, gen) | 13 | 1,479 |
| `Makefile` | 1 | 216 |

Context read for seams: `tracker_workflows.go` (embedded catalog), `pipeline/example_scripts_test.go`,
`pipeline/example_scripts_drift_test.go`, `pipeline/example_scripts_stress_test.go`,
`pipeline/handlers/integration_test.go`, `.github/workflows/ci.yml`, `CLAUDE.md:30,202-207`,
`docs/sift-audit-2026-08-24.md:641-670`.

Headline numbers established by measurement:
- **25 duplicate shell groups → 83 redundant files / 2,852 redundant LOC** (of 108 `examples/**/*.sh`).
- **84 duplicate prompt groups → 185 redundant files / 3,441 redundant LOC** (of 269 prompt `.md`).
- **136 of 194 `command_file:` targets have no sibling `_test.sh`** (70%), against `CLAUDE.md:202`.
- **18 `.dot` files hold 361 inline `prompt=` attributes = 253 KB of prompt text** that also lives in
  `examples/prompts/**.md`: 301 byte-identical, **20 already drifted**, 40 have no sidecar at all.
- **72 same-name prompts across the 7+2 dotpowers/megaplan-family workflows; 22 (30%) already drifted.**
- 6 of 9 `examples/subgraphs/*.dip` are referenced by **no** example workflow (only `docs/plans/`).

---

## Findings

### 1. Seams & structure

**F1.1 — Subgraph extraction is half-done: 6 of 9 subgraphs are orphan library pieces while the shipped
workflows inline the same graphs. (P1)**
- Referenced by an example workflow: `adaptive-ralph-stream`, `brainstorm-human`
  (`examples/parallel-ralph-dev.dip:39,70,78`), `adversarial-review`
  (`examples/adversarial-review-demo.dip:26`), `manager_loop_child`
  (`examples/manager_loop_demo.dip:12`).
- Referenced **only** by `docs/plans/2026-03-21-*.md`: `brainstorm-auto.dip`, `design-review-parallel.dip`,
  `final-review-consensus.dip`, `implementation-cookoff.dip`, `interview-loop.dip`,
  `scenario-extraction.dip` (grep for each basename outside `docs/`: 0 hits).
- Meanwhile `examples/kitchen-sink.dip`, `test-kitchen.dip`, `scenario-testing.dip`,
  `dotpowers*.dip` inline the equivalent nodes, and their prompts are byte-identical copies of the
  subgraph prompts, e.g. `examples/prompts/kitchen-sink/DesignExploreOpus.md` ==
  `examples/subgraphs/prompts/design-review-parallel/DesignExploreOpus.md` (md5 match),
  `examples/prompts/scenario-testing/WriteScenarios.md` ==
  `examples/subgraphs/prompts/scenario-extraction/WriteScenarios.md`.
- Why this matters: the "one definition, many callers" seam exists in the tree and 2/3 of it is un-owned —
  a reader cannot tell which copy is authoritative, and `docs/plans/` is the only backlink.
- Small reversible move: add an `examples/subgraphs/README.md` table marking each subgraph
  `used-by: <workflow>` or `library/unwired`, and wire the 4 cookoff/review subgraphs into
  `kitchen-sink`/`test-kitchen` one at a time (paths already exist).

**F1.2 — `examples/` has no index; 32 workflows, 6 embedded, 26 reference, undocumented. (P2)**
- Only 6 `.dip` are `go:embed`ed (`tracker_workflows.go:26-31`); the other 26 top-level workflows +
  subgraphs have no map from "what is shipped in the binary" to "what is a reference example".
  `examples/README.md` does not exist (`find examples -maxdepth 1 -name 'README*'` → empty).
- CLAUDE.md:30 says "Built-in workflows: `examples/` (embedded into the binary)" — reads as if the whole
  directory is embedded, which is wrong for 36 of 42 `.dip` files.
- Why this smooths development: a one-page `examples/README.md` (name | embedded? | goal | sidecar dirs)
  makes "is this shipped?" answerable without reading `tracker_workflows.go`.

**F1.3 — Two divergent `bump_counter` implementations with the same name and different contracts. (P1)**
- `examples/scripts/build_product/lib/counters.sh:16` sets **`ATTEMPTS`**, error text goes to **stdout**
  (`:25`).
- `examples/scripts/dotpowers/lib/counters.sh:14` sets **`COUNT`**, error text goes to **stderr** (`:23`).
- Callers depend on the difference: `examples/scripts/dotpowers/CheckImplementBudget.sh:14`,
  `CheckReworkBudget.sh:13`, `ValidatePlanFormat.sh:24` read `$COUNT`;
  `examples/scripts/build_product/CheckVerifyFailBudget.sh:22`,
  `CheckSpecForgeBudget.sh:19`, `CheckReviewFixBudget.sh:27` read `$ATTEMPTS`.
- Only 2 call sites of each family were needed to notice; a copy-paste from one lib to the other compiles
  fine and silently breaks the caller (`set -u` fires with "parameter not set", no diagnostic naming the
  counter).
- Small fix: standardize the output variable to ONE name in both libs (a 1-word rename in one file) and
  document it in the header both files already carry.

**F1.4 — Package-level docs vs reality: `CLAUDE.md:207` over-claims the copy drift guard. (P2)**
- CLAUDE.md:207 states "`pipeline/example_scripts_drift_test.go` fails if any wrapper set … drifts from
  byte-identical".
- The guard's sets (`pipeline/example_scripts_drift_test.go:21-55`) list 16 script names; three
  duplicated script names are **not** in it:
  - `CheckBrainstormDone.sh` — 7 byte-identical copies (5 workflow dirs + under
    `examples/subgraphs/scripts/brainstorm-auto|brainstorm-human/`, which the guard's `root` at
    `examples/scripts` could not even address).
  - `ArchiveOldPlans.sh` — 5 copies (dotpowers family) plus 2 more (kitchen-sink/test-kitchen, a
    *different* content set).
  - `CheckImplementerReady.sh` — 4 copies.
- Measured coverage: 16 guarded names vs 21 duplicated names (the remaining 5 groups are `lib/` files
  covered by the `parity_test.sh` fixtures, so those are fine).
- Small fix: extend `exampleScriptCopySets` with the three missing names; add a `scripts dir` per set
  instead of one hardcoded `root` so subgraph copies can be listed.

**F1.5 — Gate scripts have no shared entry contract: 2 gate fixture suites run in CI, 1 is never run. (P2)**
- `.github/workflows/ci.yml:74` runs `bash scripts/dippin/gate_test.sh`; `:92` runs
  `bash scripts/shell/gate_test.sh`.
- `scripts/complexity/gate_test.sh` (22 lines, 6 contract checks) is run by **nothing** — not in
  ci.yml, not in the `ci:` make target, and not matched by the Go harness globs
  (`pipeline/example_scripts_test.go:22-26` only globs `examples/...`).
- `scripts/docs/gate.sh` has **no** fixture suite at all (111 lines, 4 subcommands).
- Small fix: add `bash scripts/complexity/gate_test.sh` to ci.yml and to the `ci:` target, and put
  `scripts/*/gate_test.sh` in one Makefile loop so a new gate cannot ship without its fixture.

**F1.6 — `make ci` and `ci.yml` are two hand-maintained gate lists. (P2)**
- `Makefile:208` (`ci:`) = fmt-check vet build test-short test-race coverage lint dippin-test doctor
  complexity docs-check shell-check tools-jail-check.
- ci.yml adds, and `make ci` never runs: the Windows build smoke (`ci.yml:61-62`), both `gate_test.sh`
  contract suites (`:74,:92`), and `complexity/gate.sh baseline-shrinks` (`:101-102`).
- Why this smooths development: `make ci` is what contributors run before pushing; a gate that only CI
  knows about turns into a surprise red. One list (have `ci.yml` call `make ci` plus the 3 extra steps,
  or add them to `make ci`).

### 2. Duplication

**F2.1 — 72 same-name prompts across the dotpowers/megaplan family; 22 have already drifted. (P1)**
- Measured across `dotpowers`, `dotpowers-auto`, `dotpowers-simple`, `dotpowers-simple-auto`,
  `test-kitchen`, `scenario-testing`, `kitchen-sink`, `megaplan`, `megaplan_quality`:
  72 prompt basenames appear in ≥2 workflow dirs; 22 of them have differing content.
- Concrete accidental drift:
  - `examples/prompts/dotpowers/SetupProject.md:27` vs
    `examples/prompts/test-kitchen/SetupProject.md:27` — the `.cookoff/` gitignore entry was added to
    one copy only (4 variants of this file now exist: 3 distinct md5s across the family).
  - `examples/prompts/dotpowers/FailureSummary.md:3` "why the final review failed" vs
    `examples/prompts/dotpowers-auto/FailureSummary.md:3` "why the pipeline failed" — divergent in 2 of
    the 7 copies only (`dotpowers-auto`, `dotpowers-simple-auto`, `kitchen-sink`).
  - `CommitBrief.md` has 3 distinct contents across 7 copies (12 lines each).
- Total: 84 prompt groups / 185 redundant files / 3,441 redundant LOC.
- Nothing checks them: no test/gate compares prompt copies. (The only parity machinery —
  `pipeline/example_scripts_drift_test.go` and `lib/parity_test.sh` — covers `.sh` only.)
- Small reversible move: extend `exampleScriptCopySets` with a prompt set (same `dirs` + list of
  basenames) so at minimum the byte-identical groups stay locked; the 22 drifted ones get reconciled once
  and then guarded.

**F2.2 — 18 `.dot` files duplicate 253 KB of prompt text that also lives in `.md` sidecars. (P1)**
- 17 of 18 `examples/*.dot` carry `prompt="…"` inline: **361 attributes, 258,974 chars (~253 KB)**.
- 301 of them are byte-identical to the matching `examples/prompts/<wf>/<Node>.md`; **20 already
  differ**; 40 have no sidecar counterpart at all.
- Concrete divergence: `examples/sprint_exec.dot:79` `llm_model="claude-opus-4-6"` vs
  `examples/sprint_exec.dip:69` `model: claude-sonnet-4-6`, and the `.dot` inlines prompts that the
  `.dip` reads from `prompt_file:`.
- 10 of the 18 `.dot` files are referenced **nowhere** in the repo (0 hits outside themselves):
  `consensus_task_parity.dot`, `consensus_task.dot`, `dotpowers-simple-auto.dot`, `megaplan_quality.dot`,
  `megaplan.dot`, `scenario-testing.dot`, `semport_thematic.dot`, `semport.dot`, `test-kitchen.dot`,
  `vulnerability_analyzer.dot`.
- This is an open, documented recommendation: `docs/sift-audit-2026-08-24.md:649-660`
  (`SIFT-SUB-14-01`) says "Keep one DIP source per shipped example"; its first slice (migrating
  `pipeline/handlers/integration_test.go:69` to the `.dip`) is done, the paired-DOT deletion is not.
- Small reversible move: delete one unreferenced `.dot` pair now (e.g. `semport.dot`, 122 lines, 0 refs)
  and add an inventory test that rejects any *new* `X.dot` + `X.dip` same-basename pair — exactly the
  "additional validation" the audit asked for.

**F2.3 — `RunScenarios.sh`: 3 divergent copies, 3 marker vocabularies, and one re-introduced #646 bug. (P1)**
- `examples/scripts/kitchen-sink/RunScenarios.sh:27,32,34` emits `scenarios_fail_none_found` /
  `scenarios_fail_<n>_of_<total>` / `scenarios_pass`.
- `examples/scripts/scenario-testing/RunScenarios.sh:23,28,30` emits `scenarios_fail` / `scenarios_pass`.
- `examples/subgraphs/scripts/scenario-extraction/RunScenarios.sh:5,24,26` emits `scenarios_fail` /
  `scenarios_pass` — and its empty-set guard (`:4`) tests `ls -A .scratch/` rather than the scenario
  count. If `.scratch/` holds any non-scenario file, `pass=0 fail=0` falls through to
  `printf 'scenarios_pass'` (`:26`) — the exact "a WriteScenarios pass that produced nothing validated
  nothing" defect that kitchen-sink's `:25-28` and scenario-testing's `:21-24` were fixed for
  (`#646 item 11`, stated at kitchen-sink's own header `:5-6`).
- Routing also differs: `examples/scenario-testing.dip:465-466` and `examples/kitchen-sink.dip:469-470`
  match with `endswith`, `examples/subgraphs/scenario-extraction.dip:62-63` matches with `=`.
- `RunScenarios.sh` is not in `exampleScriptCopySets`, so nothing keeps the three in step.
- Small fix: make scenario-extraction's copy the scenario-testing body (`[ "$((pass+fail))" -eq 0 ]`
  guard) and add `RunScenarios.sh` to a guard set.

**F2.4 — 66 of 76 fixture suites each re-define the same `check()` + counter + `ALL PASS` epilogue. (P2)**
- `grep -rl "^check()" examples --include='*_test.sh'` → **66 of 76** suites; `ALL PASS` epilogue in
  **65**.
- Identical bodies in the repo gate fixtures: `scripts/dippin/gate_test.sh:20-30`,
  `scripts/shell/gate_test.sh:23-31`, `scripts/complexity/gate_test.sh:6-14`; the suite-level variant is
  at e.g. `examples/scripts/build_product/CheckMilestoneOutputs_test.sh:9-11`.
- The assertion mini-framework is duplicated twice over: `contains/has/has_line_in/has_line/has_re_in/
  has_re/first_line/last_line`, `set_rc`, `calls` are literal copies between
  `examples/scripts/build_product/test_helpers.sh:125-134` and
  `examples/scripts/dotpowers/test_helpers.sh:74-83`; `reset_rc` differs only by `lint-config`
  (build_product `:105` vs dotpowers `:56`).
- Why this smooths development: one shared `suite_init` (temp `WORK`/`STATE`, trap, `check`, epilogue)
  removes ~10 lines × 66 files and one place to fix a harness bug.

**F2.5 — 10 shell wrappers copied 7× each in the dotpowers family. (P3, accepted duplication)**
- `PickNextTask.sh`, `MarkTaskComplete.sh`, `ValidateBuild.sh`, `VerifyTestsFinal.sh`,
  `CheckImplementBudget.sh`, `CheckReworkBudget.sh`, `ValidatePlanFormat.sh`, `VerifyBaseline.sh`,
  `CheckExistingPlans.sh`, `CheckBrainstormDone.sh` — 10 names × 7 dirs = 70 files (2,852 redundant LOC
  across all groups).
- Already deliberate and documented at `examples/scripts/dotpowers/CheckReworkBudget.sh:2-5` and
  `examples/scripts/dotpowers/test_helpers.sh:11-16` (materialization ships only a workflow's own
  `scripts/<name>/` tree). The guard (`pipeline/example_scripts_drift_test.go`) is the right seam; see
  F1.4 for the 3 names it misses. No action beyond the guard.

### 3. Complexity hotspots

**F3.1 — Largest files in the slice. (P2, informational + one action)**
- Shell: `examples/scripts/build_product/lib/verify_test.sh` 989, `examples/scripts/build_product/lib/verify.sh`
  692 (=`build_product_with_superspec/lib/verify.sh` 692),
  `examples/scripts/build_product/TestMilestone_test.sh` 530,
  `examples/scripts/build_product/lib/milestones.sh` 454,
  `examples/scripts/build_product/lib/ci-probe.sh` 452 (×2 copies).
- Prompt: `examples/prompts/build_product/VerifyMilestone.md` **429 lines** — one prompt is 38% of the
  whole `build_product` prompt corpus (429 of ~1,110 lines).
- Graph: `examples/build_product.dip` **1,096 lines** (single file, 42 `parallel`/`fan_in`/agent nodes
  inlined); next largest `build_product_with_superspec.dip` 593.
- `build_product.dip` is the one file in the slice where a split is cheap: `ReviewParallel`/`ReviewJoin`
  (`:431,487`) and the implement→commit→test→verify→mark loop are self-contained node clusters that
  already have subgraph counterparts on disk (F1.1).
- Action: none of the shell files needs splitting (functions are small — `verify.sh` has 13 functions
  over 692 lines, `ci-probe.sh` 14 over 452, `milestones.sh` 15 over 454); the hotspot is
  `VerifyMilestone.md` (429 lines) and `build_product.dip` (1,096).

**F3.2 — `make doctor` starts the pinned dippin toolchain 12× for 6 files. (P2)**
- `Makefile:185-186` runs `$(DIPPIN) doctor "$$f"` **twice per file** (once for Grade, once for Score)
  and `Makefile:166` defines `DIPPIN := go run …@$(DIPPIN_VERSION)`. 6 files → 12 `go run` invocations,
  each re-resolving the pinned module.
- Fix: one invocation per file captured to a variable (or a temp file) — halves the gate's wall time and
  removes the chance the two parses disagree.

**F3.3 — Shell "ERROR" goes to stdout in 229 of 248 places. (P2)**
- `grep -c 'ERROR:'` over `examples/scripts/**/*.sh` → 248 hits; only 19 redirect `>&2`.
- Same message, three conventions inside one shared family: `counters.sh` stdout
  (`build_product/lib/counters.sh:25`) vs stderr (`dotpowers/lib/counters.sh:23`); the `graph.workflow_dir`
  fail-loud preambles are all stdout, e.g. `examples/scripts/dotpowers/CheckReworkBudget.sh:6,8`.
- This matters because the `.dip` routes on `ctx.tool_stdout` (`endswith`/`=`): an operator-facing
  diagnostic on stdout is indistinguishable from a routing marker. All the fatal paths `exit 1`, so
  today it is only noise — but the convention is a trap.
- Fix: `>&2` in the shared libs first (2 files), then the preamble text if it is touched anyway.

### 4. Dead / stale

**F4.1 — Stale ABOUTME headers in 4 of the byte-identical lib copies. (P2)**
- `examples/scripts/quickfix/lib/gitignore.sh:1-2`, `examples/scripts/ask_and_execute/lib/gitignore.sh:1-2`,
  `examples/scripts/build_product_with_superspec/lib/gitignore.sh:1-2` all say
  "Shared .gitignore / git info/exclude helpers **for build_product**" and "Sourced … via
  `${graph.workflow_dir}/scripts/build_product/lib`" — while `examples/scripts/quickfix/Preflight.sh:20`
  and `examples/scripts/build_product_with_superspec/Setup.sh:9` source their **own** lib dir.
- Same for `examples/scripts/quickfix/lib/stage.sh:1-4` (names build_product and
  `scripts/build_product/lib`) and `examples/scripts/quickfix/lib/counters.sh:1-2`.
- These files must stay byte-identical to the build_product originals (parity tests), so the header
  cannot be fixed by editing the copy — the originals' wording should stop naming one workflow
  ("Shared … helpers (sourced via `<workflow>/lib`)").

**F4.2 — Dangling make target in a comment. (P3)**
- `scripts/shell/pipe-stress.bash:20-21`: "`make test-scripts-stress` does the same from the shell" —
  no such target exists (`grep -n 'test-scripts-stress' Makefile` → only `test-scripts` at `:78`;
  repo-wide the string appears only in that comment).
- Measured: `make test-scripts` at `Makefile:78-86` is the only shell-harness entry point;
  `TRACKER_SCRIPT_PIPE_STRESS=0` is the documented opt-out (`Makefile:72-74`) and has no shell entry
  point at all. Either add the target or drop the sentence.

**F4.3 — `scripts/docs/gate.sh` header lists 2 of its 4 subcommands. (P3)**
- Header usage block `scripts/docs/gate.sh:7-10` documents `cli-coverage` and `release-version <tag>`;
  the dispatcher `:105-110` also has `models` and `activity-schema` (added later, documented only in
  their own function comments at `:65-70` and `:84-88`).
- Also at `:70` and `:76` the models messages name the authority as `dippin-lang/pricing` while the
  comment above (`:65-67`) and `Makefile:129-130` both name `llm/catalog.go` as the source of truth. Pick one
  wording.

**F4.4 — `scripts/dippin/gate.sh` header usage block omits `test`. (P3)**
- `scripts/dippin/gate.sh:7-10` documents `version` and `lint <glob>…`; the dispatcher `:156-160` and the
  `scenarios()` docblock `:95-100` cover `test`. The `lint`/`test` split is the gate's main seam and the
  top-of-file usage does not show it.

**F4.5 — `examples/scripts/adversarial-review` vs `examples/subgraphs/scripts/adversarial-review`. (P3)**
- The `.dip` at `examples/subgraphs/adversarial-review.dip` resolves `scripts/adversarial-review/*.sh`
  relative to its own dir; my naive path check flagged 5 nonexistent
  `examples/scripts/adversarial-review/*.sh` paths (they only exist under
  `examples/subgraphs/scripts/`). Directives resolve fine (0 unresolved of 194), but the two-level
  `examples/{{scripts,subgraphs/scripts}}` layout means a reader has to know that `.dip` sidecars are
  relative to the `.dip`, while `prompt_file`/`command_file` in the top-level workflows are relative to
  `examples/`. Worth one line in the (missing, F1.2) `examples/README.md`.

**F4.6 — Orphan binary asset. (P3)**
- `examples/parallel-ralph-dev.png` (202,351 bytes, added Aug 25) has **0** references anywhere in the
  repo.

**F4.7 — ABOUTME header convention applied to 111 of 304 shell files (63% missing). (P3)**
- Repo gates are consistent (7/7 in `scripts/`); the examples sidecars are not:
  `examples/scripts/build_product` 37/60, `quickfix` 12/19, `dotpowers` 12/24,
  `ask_and_execute` 7/12, `build_product_with_superspec` 17/37.
- Worst case is within one directory: the `*_test.sh` sibling has an ABOUTME
  (`examples/scripts/build_product/CheckMilestoneOutputs_test.sh:2-5`) while the script it tests does
  not (`examples/scripts/build_product/CheckMilestoneOutputs.sh`).
- Convention is not stated in `CLAUDE.md` (grep: 0 hits for "ABOUTME"), which is why it drifted.

**F4.8 — 136 of 194 `command_file:` sidecars have no sibling suite, against `CLAUDE.md:202`. (P2)**
- `CLAUDE.md:202` ends with "Add a `<Name>_test.sh` when adding a `command_file:` sidecar"; 136 of 194
  targets violate it (0 unresolved directives, so these are real files).
- Concentration: `scenario-testing` 12, `dotpowers-simple` 12, `dotpowers-auto` 11,
  `dotpowers-simple-auto` 11, `test-kitchen` 11, `kitchen-sink` 10.
- The dotpowers-family wrappers are thin and covered via the shared lib's suites
  (`examples/scripts/dotpowers/{ValidateBuild,PickNextTask,...}_test.sh`), so the rule as written is
  stricter than the intent. Either soften the CLAUDE.md sentence to "a `command_file` whose logic is
  non-trivial", or point at the shared-lib suites.

**F4.9 — `examples/scripts/posix-tool-command/Exit.sh` prints `done` and is referenced fine; the
`glimpser-port.dot` orphan remains open by decision. (P3)**
- `examples/glimpser-port.dot` (75 lines, 1 ref: `docs/sift-audit-2026-08-24.md:655`) is a
  machine-specific absolute-path DOT example; the audit explicitly defers it. Not a defect to fix here,
  just noting it is the only `.dot` without a `.dip` twin.

### 5. Consistency

**F5.1 — `dippin` version pin derived in two places. (P3)**
- `Makefile:165` (`awk` regex on `go.mod`) and `scripts/dippin/gate.sh:27` (`awk $1==` on `$GO_MOD`).
- `scripts/dippin/gate.sh:12-13` claims go.mod is "the single authority … so the gate, the module
  dependency, and CI can never disagree" — true only for the gate; the Makefile re-implements it and has
  no fail-loud branch if the pin is missing (the gate does, `:28-31`).
- Fix: `DIPPIN_VERSION := $(shell bash scripts/dippin/gate.sh version)`.

**F5.2 — Three different exclude lists for "which Go files count". (P2)**
- `Makefile:45` (`LIST_GO_FILES`): prunes `.claude`, `.scratch`, `.worktrees`.
- `scripts/complexity/gate.sh:19-26` (`list_files`, the declared "one source of truth"): excludes
  `vendor`, `.worktrees`, `.scratch`, `.claude`, `cmd/tracker-conformance`, `*_test.go`.
- `Makefile:141-158` (`complexity-report`): two more inline `find` variants — one at `:148` (prunes
  `vendor`, `cmd/tracker-conformance`, `.worktrees`, `.claude` but **not** `.scratch`) and one inside the
  summary count at `:158`. Neither matches `list_files` (which also skips `*_test.go`).
- Also 4 identical `grep -v '_test.go' | grep -v -e '/.worktrees/' -e '/.claude/'` pipelines at
  `Makefile:142,145,156,157`.
- Why this smooths development: `make complexity-report` and the ratchet can report different
  file sets; a new local scratch dir gets counted by one and not the other. Fix: single
  `list_files`-equivalent variable used by both, or have `complexity-report` call
  `scripts/complexity/gate.sh scan`.

**F5.3 — `make test-race` races a hardcoded package subset. (P2)**
- `Makefile:88-89`: `./pipeline/... ./tui/... ./agent/... ./cmd/tracker-conformance/...`.
- `go list ./...` shows 33 packages; excluded from race include `cmd/tracker`, `cmd/trackerbot`,
  `cmd/trackerchat`, `cmd/tracker-swebench/...`, `llm/...` (5), `transport/...` (3), `internal/...` (10),
  `herdr`, `tools/jailcheck`.
- A new package is silently un-raced. Fix: `go test -race -short ./...` with an explicit exclusion list
  for the known-unraceable ones (or annotate why each is excluded).

**F5.4 — Marker vocabulary and comparison operator differ for the same step. (P1, see F2.3)**
- `endswith` at `examples/scenario-testing.dip:465-466` and `examples/kitchen-sink.dip:469-470` vs `=`
  at `examples/subgraphs/scenario-extraction.dip:62-63`. Across all `examples/**:` 124 `tool_stdout =`
  vs 20 `tool_stdout endswith` — the corpus itself is split, so a script that gains a trailing newline
  silently breaks the `=` sites only.

**F5.5 — `graph.workflow_dir` fail-loud preamble text is cloned, with 2 variants. (P3)**
- dotpowers family (`examples/scripts/dotpowers/CheckReworkBudget.sh:6-8`, 7 copies × 10 scripts):
  "cannot locate scripts/dotpowers/lib/ (packed .dipx: unsupported, see #430)".
- build_product (`examples/scripts/build_product/CheckVerifyFailBudget.sh:4-5`): "cannot locate
  build_product's scripts/build_product/lib/ (embedded built-in: engine failed to materialize
  .tracker/workflow/; packed .dipx: unsupported, see #430)".
- superspec (`examples/scripts/build_product_with_superspec/Setup.sh:5-8`) has a third wording.
- Each is 2-3 lines copied up to 70 times. A tiny `require_workflow_lib <name>` helper could not live
  outside the workflow tree (F2.5 constraint), but the message text can be generated in
  `examples/scripts/dotpowers/test_helpers.sh`'s parity guard; at minimum keep the wording identical.

**F5.6 — `Makefile:184` doctor list is hardcoded and has drifted from the embedded catalog. (P2)**
- `go:embed` set (`tracker_workflows.go:26-31`): `ask_and_execute`, `build_product`,
  `build_product_with_superspec`, `deep_review`, `explain`, `quickfix`.
- `Makefile:184` grades `explain`, `quickfix`, `ask_and_execute`, `build_product`,
  `build_product_with_superspec`, **`manager_loop_demo`** — so the shipped built-in `deep_review.dip`
  is never graded, and a non-embedded example gates the build.
- Fix: derive the list from the embed list (e.g. `$(wildcard ...)` is too wide; a single variable
  `CORE_PIPELINES` next to `DIPPIN_VERSION`, or read `tracker_workflows.go`).

### 6. Test seams

**F6.1 — Suites that duplicate production logic. (P3)**
- `examples/scripts/build_product/lib/verify_test.sh` (989 lines, the largest file in the slice) and
  `examples/scripts/build_product/TestMilestone_test.sh` (530) rely on PATH shims written inline in each
  suite rather than the shared `install_tool_shims`
  (`examples/scripts/build_product/test_helpers.sh:61`): e.g.
  `examples/scripts/build_product/CheckMilestoneOutputs_test.sh:19-26` hand-writes a `go` shim that logs
  argv and reads `$STATE/go-rc`. That shim pattern appears in many suites; `install_tool_shims` exists
  for exactly this and is not used there.
- Fix: fold the hand-written `go` shim into `install_tool_shims` and have suites name the tool.

**F6.2 — `stage_script` exists in 2 copies with different semantics. (P2)**
- `examples/scripts/build_product/test_helpers.sh:29` (134-line file) vs
  `examples/scripts/dotpowers/test_helpers.sh:25` (83-line file): both expand
  `${graph.workflow_dir}` the way the engine does, but annotate different things and support different
  helpers (`set_out` present only in build_product `:104`; `reset_rc` clears `lint-config` only in
  build_product `:105`).
- These are test-only, so the "materialization ships only one workflow tree" constraint (F2.5) does
  **not** apply — the suites run from the repo checkout. A single
  `examples/scripts/test_helpers.sh` sourced by relative path would remove ~100 duplicated lines and one
  drift risk.

**F6.3 — Fixture sprawl: 76 suites, 3 glob patterns, 1 Go harness. (P3)**
- `pipeline/example_scripts_test.go:22-26` globs three patterns; adding a new sidecar layout (e.g. a
  second lib level) silently runs nothing (the harness does fail on an empty total set, `:60-61`, but not
  on a per-pattern miss).
- Suites are all-or-nothing per file: `runExampleScriptTest` (`:66-89`) gives each one a 2-minute timeout
  and detects failure by exit code **and** a `FAIL:` line, while 3 suites print `SOME FAILED`
  (`examples/subgraphs/scripts/adversarial-review/rank_filter_test.sh:63`,
  `rank_and_filter_test.sh:127`, `node_scripts_test.sh:125`) — safe only because they exit 1.

**F6.4 — No scenario suites for the biggest graphs. (P3)**
- 6 `.test.json` files cover 6 of 42 `.dip`: `ask_and_execute` 10 tests, `build_product` 57,
  `build_product_with_superspec` 12, `deep_review` 1, `explain` 4, `quickfix` 10.
- `kitchen-sink.dip` (493 lines), `scenario-testing.dip` (489), `test-kitchen.dip` (495),
  `dotpowers*.dip` and both `megaplan*.dip` have no routing scenarios at all — the only coverage of their
  many conditional edges is `pipeline/dotpowers_family_routing_test.go` (Go-side) for some of it.
- `examples/deep_review.test.json` scenario name carries an issue number
  (`"#801: unmatched freeform at ReviewPlan …"`), a small departure from the descriptive names used in
  `build_product.test.json`.

### 7. Seam opportunities (small, reversible)

1. **`examples/README.md`** — name/embedded/sidecars index (F1.2, F4.5). Cost S.
2. **Extend `exampleScriptCopySets`** with the 3 missing script names + a prompt set + a `RunScenarios`
   set (F1.4, F2.1, F2.3). Cost S, high payoff.
3. **One `bump_counter` contract** (`COUNT` or `ATTEMPTS`, stderr for the error) in both libs (F1.3).
   Cost S.
4. **One `make ci` list** including both `gate_test.sh` suites, `complexity/gate_test.sh`, and
   `baseline-shrinks`; single Go-file-list variable for complexity (F1.5, F1.6, F5.2). Cost S.
5. **DOT inventory test + delete one unreferenced pair** (F2.2). Cost S.
6. **Derive `make doctor`'s pipeline list from the embed list**; one `dippin doctor` invocation per file
   (F5.6, F3.2). Cost S.
7. **Shared `examples/scripts/test_helpers.sh`** for the fixture suites (F2.4, F6.2). Cost M.
8. **Wire the 4 orphan cookoff/review subgraphs into the kitchen-sink family** (F1.1). Cost L.

---

## Top 5 proposals

| # | Title | What changes | Cost | Risk | Payoff |
|---|---|---|---:|---|---|
| 1 | Lock the prompt + script copies that are already byte-identical | Add prompt sets, `RunScenarios.sh`, `CheckBrainstormDone.sh`, `ArchiveOldPlans.sh`, `CheckImplementerReady.sh` to `pipeline/example_scripts_drift_test.go`'s `exampleScriptCopySets`; reconcile the 22 drifted prompts once (F2.1, F1.4, F2.3) | S | Low — test-only change, fails loudly on the already-drifted set | Stops the 30% prompt drift that already exists; makes "fix once, copy to every dir" (CLAUDE.md:207) true |
| 2 | Fix the scenario-extraction `RunScenarios.sh` + unify the marker family | Replace its `ls -A .scratch/` guard with the `pass+fail == 0` guard (`examples/subgraphs/scripts/scenario-extraction/RunScenarios.sh:4`), align markers with `scenario-testing`'s copy, add the file to the drift guard (F2.3, F5.4) | S | Low — one script, one subgraph `.dip` edge condition to re-verify | Closes a re-introduced #646 "validated nothing, shipped" hole |
| 3 | One Go-file scope + one gate list for Makefile and CI | Single `LIST_GO_FILES`-style variable (or `gate.sh scan`) for `complexity-report` (F5.2); add `complexity/gate_test.sh` to ci.yml and `make ci`; put both `gate_test.sh` suites in the `ci:` target (F1.5, F1.6) | S | Low — build tooling only | `make ci` becomes the same gate set as CI; no orphan fixture suite |
| 4 | Retire the paired `.dot` examples (start with the 10 that 0 references point at) | Delete `semport.dot`/`megaplan.dot`/`consensus_task.dot`/`consensus_task_parity.dot`/`dotpowers-simple-auto.dot`/`megaplan_quality.dot`/`scenario-testing.dot`/`semport_thematic.dot`/`test-kitchen.dot`/`vulnerability_analyzer.dot`; add an inventory test rejecting new `X.dot`+`X.dip` pairs (F2.2) | S | Medium — direct links/automation may name these paths; do it one file per commit with a link search, as `SIFT-SUB-14-01` prescribes | Removes 10,823 LOC of second-authority graphs and 253 KB of duplicated prompt text; 20 prompts already disagree with the `.md` sidecars |
| 5 | One `bump_counter` contract and one error stream | Rename the dotpowers lib's `COUNT` to `ATTEMPTS` (or vice versa) and send the fatal message to `>&2` in `examples/scripts/build_product/lib/counters.sh:25` (F1.3, F3.3) | S | Low — 3 dotpowers call sites + 1 lib; the fixture suites cover both families | Removes a silent copy-paste trap between two sibling libs and makes the ERROR convention stderr-first |
