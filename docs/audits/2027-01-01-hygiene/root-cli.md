# Hygiene audit — root-cli

Read-only audit, no files modified. Workdir `/Users/clint/code/tracker`, main `9e05ceab`, clean tree.

## Scope

| Area | Files | Prod LOC |
|---|---|---|
| Root package `tracker*.go` (excluding `*_test.go`) | 54 | 12,118 |
| `cmd/tracker/*.go` (excluding `*_test.go`) | 52 | 8,873 |
| **Total** | **106** | **20,991** |

Sub-families measured inside the root slice (prod only):

| Family | Files | Prod LOC | Share of root |
|---|---|---|---|
| `tracker_doctor*.go` | 13 | 2,607 | 21.5% |
| `tracker_diagnose*.go` | 6 | 1,557 | 12.8% |
| test-quality (`testfidelity*`, `testreach*`, `testrace`) | 5 | 1,397 | 11.5% |
| `tracker_activity*` / `tracker_events*` | 5 | 1,449 | 12.0% |
| façade + engine assembly (`tracker.go`, `tracker_resolve.go`, `tracker_source.go`, `tracker_resume.go`, `tracker_engine_opts.go`, `tracker_client*.go`, `tracker_capture.go`, `tracker_runmanager.go`, …) | rest | ~5,100 | 42% |

Cross-checked against `docs/api-stability.md` (129 LOC), `testdata/api_surface.golden` (656 lines: 62 funcs, 64 types, 44 consts/vars), `doc.go` (7 LOC), `ARCHITECTURE.md` (294 LOC), `scripts/complexity/baseline.txt`.

P-count: **P1 = 8, P2 = 22, P3 = 20**.

---

## 1. SEAMS & STRUCTURE

### S1. `runConfig` and `runOptions` are two overlapping copies of the same flag bag — **P1**
- `cmd/tracker/main.go:21-97` — `runConfig`, **47 fields** (the largest hand-written struct in the slice).
- `cmd/tracker/run_options.go:33-66` — `runOptions`, **28 fields**, ~20 of which restate a `runConfig` field under the same or a near-same name (`pipelineFile`, `workdir`, `workdirExplicit`, `format`, `backend`, `verbose`, `jsonOut`, `autopilot*`, `params`, `exportBundle`, `artifactDir`, `gatewayURL`, `gatewayKind`, `git`, `failOnOverride`, `gates`, `argv`, `pendingAnswers`, `expectDigest`).
- `cmd/tracker/run_options.go:73-109` — `newRunOptions` is a 37-line hand-written field-by-field copy.
- Cost of one new run flag: 4–5 edit sites. Verified for `--from`: `cmd/tracker/main.go:37` (field) → `cmd/tracker/flags.go:341` (registration) → `cmd/tracker/run_options.go:40` (copy target) → `cmd/tracker/run_options.go:116` (Config write). Same shape for `--resume-no-rewind` (`main.go:41`, `flags.go:342`, `run_options.go:41`, `run_options.go:117`).
- Why this smooths development: one struct (or `runOptions` embedding `runConfig`) removes the copy step and the silent "I added the flag but forgot to thread it" class of bug.

### S2. The "tolerate a missing native client" policy is implemented twice, once per package — **P1**
- Library: `tracker_client_needs.go:20-47` — `resolveCompleter` + `toleratesMissingClient` (headless backend short-circuit; else `errors.Is(err, llm.ErrNoProviders) && !pipeline.ComputeBackendNeeds(...).NeedsNativeClient()`).
- CLI: `cmd/tracker/llm_client_needs.go:18-32` — `resolveLLMClient` re-derives the same two branches (`headless := backend == "claude-code" || backend == "acp"` at :23, `noNative := errors.Is(err, llm.ErrNoProviders) && !pipeline.ComputeBackendNeeds(...)` at :24, same `!headless && !noNative` gate at :25).
- Both tested: `tracker_client_needs_test.go` (54 LOC, 3 tests) and `cmd/tracker/llm_client_needs_test.go` (47 LOC, 3 tests) — 101 LOC of parallel tests for one rule.
- The rule itself is a documented behaviour (docs/api-stability.md §2, "backend: auto nodes"). Two copies means a policy change lands in one place and drifts in the other.
- Why this smooths development: delete the CLI copy, let `NewEngineFromGraph`'s `resolveCompleter` own the decision; the CLI only needs to print its `note:` line.

### S3. `run()` and `runTUI()` build the same `tracker.Config` twice — **P1**
- `cmd/tracker/run.go:137-158` (console) vs `cmd/tracker/run.go:372-394` (TUI).
- `diff` of the two literals: **12 of 18 fields are byte-identical** (`WorkingDir`, `ArtifactDir`, `Backend`, `Budget`, `GatewayURL`, `GatewayKind`, `Subgraphs`, `BundleIdentity`, `ToolSafety`, `Params`, `Git`, `Capture`); only 6 differ (`EventHandler`, `AgentEvents`, `LLMTrace`, `TokenTracker`, `Interviewer`, `LLMClient`).
- The tails are also duplicated: `opts.applyResume(&cfg)` (`:160` / `:401`), `defer attachHerdr(&cfg, humanAnswersGates(opts))()` (`:162` / `:403`), `tracker.NewEngineFromGraph(ctx, graph, cfg)` (`:164` / `:405`), `printRunNotice(...)` (`:185` / `:426`), `maybeExportBundle(...)` (`:188` / `:429`).
- Note the comment at `:142-143` in the console literal explains a fact ("loadAndPreflightPipeline already ran the CLI git preflight") that the TUI literal omits — that comment asymmetry is exactly how the two blocks drift.
- Why this smooths development: one `baseRunConfig(opts, graph, subgraphs, bundleInfo, effectiveParams, artifactDir) *tracker.Config` plus per-mode handler attachment; a new `Config` field then lands once.

### S4. The documented embedding boundary is not the boundary the CLI uses — **P2**
- `docs/api-stability.md` §1: "The **root** package is the one supported embedding surface. **Import only it**."
- The CLI — the reference front-end — imports past it in 32 of its 52 prod files: `tracker/pipeline` in **19**, `tracker/internal/*` in **9**, `tracker/pipeline/handlers` in **5**, `tracker/tui` in **4**, `tracker/llm` in **2**, `tracker/agent` in **1**.
- Not a defect (in-repo front-end, same module), but the doc never says the CLI is exempt, so "import only the root" reads as unverified advice rather than a rule with a stated exception.
- Why this smooths development: one sentence in §1 ("the in-repo CLI is exempt and is the largest internal consumer") makes the policy honest and prevents a reviewer from "fixing" CLI imports.

### S5. `docs/api-stability.md` names 12 of the 64 exported types — **P2**
- Surface: `testdata/api_surface.golden` — 62 funcs, 64 types, 44 consts/vars.
- Functions: 57 of 62 are named in the doc (missing: `WithDoctorGraphs`, `WithGitConfig`, `WithValidateFormat`, `WithVersionInfo`; `ResolveProviderBaseURLStrict` is covered by the "+ …Strict" shorthand).
- Types: **52 of 64 are not named anywhere in the doc** — including types that appear in the listed entry points' own signatures: `Engine` (`tracker.go:236`), `CostReport` (`tracker.go:196`), `DiagnoseReport`, `DoctorConfig`/`DoctorOption`/`DoctorReport`, `DiagnoseConfig`, `SimulateReport`, `RunEstimate`, `ActivityLogScan`, `RunSummary`, `TestFidelityReport`, `ValidationResult`, `SourceOption`, `ValidateOption`, `NDJSONWriter`, `CaptureConfig`, `FailureCause`, `CheckResult`, `TimelineEntry`, `WaitingRun`, `GitConfig`, `StatusEntry`, `WebhookGateConfig`, `GatewayKind`, plus the whole `Suggestion*`/`CheckStatus*` const families (44 consts/vars: 40 unnamed).
- §4 says the golden snapshot guards "every exported identifier of the root tracker package" — so the mechanical guard's scope (170 identifiers) is stated, while §1's "supported surface" list covers ~12 types. An embedder cannot tell from the doc whether `DiagnoseReport`'s fields are contract.
- Why this smooths development: add a one-line rule ("every type in a listed entry point's signature is in the surface; const families are open enums per §2") and the doc stops needing a hand-maintained type list.

### S6. 11.5% of the root package exists to serve one in-repo CLI command — **P2**
- test-quality family: `tracker_testfidelity.go` (287), `tracker_testfidelity_structural.go` (407), `tracker_testreach.go` (233), `tracker_testreach_cover.go` (329), `tracker_testrace.go` (141) = **1,397 prod LOC, 5 files**.
- Exports 3 funcs (`AnalyzeTestFidelity` `tracker_testfidelity.go:79`, `AnalyzeTestReachability` `tracker_testreach.go:76`, `DetectTestRaces` `tracker_testrace.go:46`) and **8 exported types** (`TestFidelityReport`, `DuplicateTestGroup`, `StructuralTestGroup`, `TestLocation`, `TestReachabilityReport`, `TestReachability`, `NameAttribution`, `ReimplementedFinding`, `TestRaceReport`).
- Only consumer in the repo: `cmd/tracker/verify_tests.go` (the `tracker verify-tests` contributor gate). No other package or CLI command touches them.
- These symbols are in the golden surface and therefore under the documented 1.0 stability promise — a contributor-facing dev gate has the same contract weight as `Run`.
- Why this smooths development: move the 5 files behind `internal/testquality` and keep only what `verify-tests` needs (or drop them from the §1 stable list). Deleting 8 types from the public surface makes future refactors of the analyzers free.

### S7. `doc.go` is 7 lines for a 54-file, 12k-LOC package — **P2**
- `doc.go:1-7` says only "the public library API for running and inspecting tracker pipelines" plus the pre-1.0 notice. No map of what lives where, no grouping of the 5 sub-domains (run/engine assembly, audit, diagnose, doctor, test-quality, activity-log).
- `ARCHITECTURE.md:52-70` documents the *layer* diagram (`cmd/tracker` → root → `pipeline` → `handlers` → `agent` → `llm`) but not the root package's own 54-file organisation.
- `CLAUDE.md:24` names **7 of cmd/tracker's 52 files** (`main.go`, `flags.go`, `run.go`, `resolve.go`, `doctor.go`, `diagnose.go`, `summary.go`) as if that were the layout.
- Consequence observed live: `cmd/tracker` has no discoverable owner for e.g. `paused_gate.go`, `run_options.go`, `run_config.go`, `command_table.go`, `gates.go`, `profiles.go`.
- Why this smooths development: a 15-line "where things live" list in `doc.go` (or a `docs/architecture/root-package.md`) is the cheapest onboarding win in this slice.

### S8. 21 exported identifiers in `package main` are unreachable by design — **P3**
- Interface implementations are fine (`String`/`Set`/`Error`/`Enabled`/`Handle`/`Init`/`Update`/`View`/`Name`/`Execute` — 16 of the 21).
- The other 5 are not: `WorkflowInfo` alias (`cmd/tracker/embed.go:11`), `ErrDeviceNodeUnusable` (`cmd/tracker/device_probe.go:13`), `DoctorWarningsError` (`cmd/tracker/doctor.go:19`), `DoctorConfig` (`cmd/tracker/doctor.go:31`), `DoctorResult` (`cmd/tracker/doctor.go:41`).
- `DoctorConfig` in particular shadows the library's `tracker.DoctorConfig` under the same name in a sibling package — a reader grepping for `DoctorConfig` gets two hits with different field conventions (`doctor.go:27-30` explains why, but the name is still a trap).
- Why this smooths development: rename to `doctorCLIConfig` (or make it unexported — nothing outside the package can import it anyway).

### S9. File granularity inside the report commands is uneven — **P3**
- `summary.go` 486 + `summary_usage.go` 39 + `summary_notice.go` 56 — the summary is split into 3 files, and two of them are explicitly "Extracted from printTokensByProvider (complexity gate)" (`summary_usage.go:2-3`, `:12`; `summary_notice.go:49-50`) — extraction fragments left behind by the complexity ratchet rather than by design.
- Meanwhile `diagnose.go` (333) and `doctor.go` (318) stay whole.
- Why this smooths development: either fold the two 40–56-line fragments back into `summary.go` (its hotspots are already split), or extract diagnose/doctor the same way. Pick one convention.

### S10. `NewEngine` is described as legacy but carries no deprecation marker — **P3**
- `tracker.go:272-275`: "This wrapper exists for backward compatibility: … New callers … should use NewEngineWithContext instead."
- No `// Deprecated:` line, so `go doc`/IDEs do not flag it; `docs/api-stability.md` §1 lists both forms as equally stable, and §3 promises `// Deprecated:` aliases where practical.
- Why this smooths development: either mark it deprecated or state in §1 that both forms are first-class.

---

## 2. DUPLICATION

### D1. `isExplicitFilePath` + `buildPipelineNotFoundError` are byte-identical across the two packages — **P1**
- `tracker_resolve.go:98-100` vs `cmd/tracker/resolve.go:46-48` — `isExplicitFilePath` is **character-for-character identical** (`strings.ContainsAny(name, "/\\") || HasSuffix .dip || .dipx || .dot`).
- `tracker_resolve.go:104-117` vs `cmd/tracker/resolve.go:51-64` — `buildPipelineNotFoundError`: same 11-line body, same `len(available) == 0` branch, differing only in the tail wording (`… workflows: %s` vs `… workflows: %s\n  Run 'tracker workflows' to see details`).
- The enclosing resolvers are also siblings: `ResolveSource` (`tracker_resolve.go:35-78`, 44 lines, grandfathered cognitive-18) vs `resolvePipelineSource` (`cmd/tracker/resolve.go:24-43`) implement the same 5-step order (explicit path → `<name>.dip` → `<name>` → built-in → not-found), differing only in returning text vs a path.
- Why this smooths development: one exported `tracker.IsExplicitFilePath` + one `tracker.LookupName(name, workDir)`; the CLI keeps only its "Run 'tracker workflows'" tail.

### D2. Run-dir prefix matching exists twice inside the root package, with different error text — **P1**
- `tracker_activity.go:41-52` `findRunDirMatchLib` + `tracker_activity.go:54-72` `pickRunDirMatch`
- `tracker_resolve.go:271-297` `resolveRunIDToDir`
- The `switch len(matches)` block (`tracker_activity.go:58-71` vs `tracker_resolve.go:284-296`) is duplicated verbatim — exact same "one wins / exact match breaks ties / ambiguous error" algorithm, exact same ambiguous-error string.
- Two behaviour differences ride on the copy: `resolveRunIDToDir` appends `missingRunsDirHint(err)` on read failure (`:274`) and `runDirHint` on zero matches (`:286`); `pickRunDirMatch` has neither. So `tracker.ResolveCheckpoint("missing-dir", id)` tells you about `--artifact-dir`, while `tracker.ResolveRunDir` gives the bare "cannot read runs directory".
- Why this smooths development: one `resolveRunIDToDir(runsDir, runID) (string, error)` used by all three callers; the hint becomes universal and prefix-resolution has one test surface.

### D3. The `<workdir>/.tracker/runs` default is re-derived in 6 places — **P2**
- `tracker_activity.go:25`, `tracker_activity.go:79`, `tracker_audit.go:239`, `tracker_resolve.go:135`, `tracker_resolve.go:204` (`resumeRunsDir`), `cmd/tracker/summary_notice.go:55` (`resolveArtifactDir`).
- `resumeRunsDir` (library) and `resolveArtifactDir` (CLI) are the same 4-line function with the same precedence (config value wins, else join) in two packages.
- Plus one more occurrence in `pipeline/paused_gate_answer.go:103`, which compares against the literal to decide whether to print an `--artifact-dir` flag.
- Why this smooths development: one `tracker.DefaultRunsDir(workDir)`; a change to the on-disk layout currently needs 6 coordinated edits and 12 test fixtures.

### D4. Eight copies of the "one suggestion per node, latest wins" loop — **P2**
- `tracker_diagnose_suggestions.go` at `:38` (`seen`), `:65`, `:90`, `:113`, `:238`, `:323`, `:348`, `:386` — **8 distinct `emitted := map[string]bool{}` dedupe loops** in one 487-line file.
- Five of them share the identical frame: `latestBySeq(...)` → `emitted` map → `if emitted[x.NodeID] { continue }` → `msg := …` → `if count[x.NodeID] > 1 { msg += … }` → append `Suggestion{NodeID, Kind, Message}`. See `:86-108` (tool timeouts), `:319-341` (route missing), `:344-380` (marker missing), `:382-420` (status missing), `:61-84` (jail degraded).
- The occurrence suffix template is copy-pasted 4×: `" (%d occurrences across retries/loop; showing the most recent)"` at `:101`, `:334`, `:358`, `:396`, plus the variant `" (%d attempts degraded; showing the most recent)"` at `:76`.
- Inconsistency inside the family: `fallbackLatchSuggestions` (`:112-125`) uses the `emitted` map but *not* `latestBySeq`, so it silently drops the occurrence count the siblings show.
- Why this smooths development: one generic `onePerNode[T](obs []T, node func(T) string, seq func(T) int, kind SuggestionKind, msg func(T, int) string) []Suggestion`; the 8 loops collapse to 8 calls and the suffix is emitted in one place.

### D5. "Resolve the run ID or fall back to the most recent" is duplicated verbatim in the CLI — **P2**
- `cmd/tracker/status_cmd.go:15-26` and `cmd/tracker/runjson_cmd.go:21-32` — identical 12-line block (found by an automated 8-line-window duplicate scan; every line matches, including `return fmt.Errorf("no runs found: %w", err)`).
- Two more commands do the same job with different code: `cmd/tracker/diagnose.go:21-32` (`tracker.DiagnoseMostRecent`) and `cmd/tracker/audit.go:17-29` (`tracker.ListRuns`).
- Why this smooths development: one `func (cfg runConfig) runDir() (runID, runDir string, err error)` in the package; four commands stop repeating the fallback.

### D6. Two format detectors and two DOT parsers across the seam — **P2**
- Detectors: `tracker_source.go:94-100` `detectSourceFormat` (**content**-based: `digraph` / `strict digraph` prefix) vs `cmd/tracker/loading.go:23-35` `detectPipelineFormat` (**extension**-based: `.dip` / `.dot`).
- Parsers: `tracker_source.go:85` and `tracker_doctor_pipeline.go:100` call `pipeline.ParseDOTSource`; `cmd/tracker/loading.go:58` calls `pipeline.ParseDOT` directly (and re-implements the deprecation warning at `cmd/tracker/loading.go:46` via `emitDOTDeprecationWarning`).
- `ParseDOTSource` is the documented exported DOT seam (`docs/api-stability.md` #450) and *is* a thin wrapper over `ParseDOT` (`pipeline/parse_dot_source.go:13-16`), so the divergence is currently cosmetic — but a `Config{Format:"dot"}` library run and a `tracker run foo.dot` CLI run take two different code paths to the same parser.
- Meanwhile `FormatDip`/`FormatDOT` (`tracker.go:21-24`) are used exactly **once** in the whole slice; the format vocabulary is hardcoded as `"dot"`/`"dip"` literals at `tracker_source.go:84,87`, `tracker_doctor_pipeline.go:99`, `cmd/tracker/loading.go:44,57`.
- Why this smooths development: make the CLI call `tracker.ParseSource(source, format, WithSource(...))`; one format policy, one deprecation warning.

### D7. `captureStderr` is defined twice and one copy can deadlock — **P2**
- `cmd/tracker/validate_test.go:185` — concurrent reader goroutine, `t.Cleanup` restore, explicit close ordering.
- `tracker_events_test.go:575` — calls `fn()`, then `w.Close()`, **then** `io.ReadAll(r)` with no concurrent reader: >64 KiB of output during `fn` fills the pipe buffer and blocks forever.
- Same helper name, same signature, same package-level intent (different packages, so the compiler cannot notice).
- Related: 16 raw `os.Pipe()`/`os.Stdout = w` blocks remain (`cmd/tracker/audit_test.go` ×10, `main_test.go` ×4, `diagnose_test.go` ×1, `summary_test.go` ×1) while the safe `captureStdout` (`cmd/tracker/summary_test.go:26-45`) already exists and is used 30× elsewhere.
- Why this smooths development: one `internal/testio` (or per-package `capture.go`) helper with the concurrent-reader shape; the pipe-buffer deadlock class goes away and 16 swaps become 16 calls.

### D8. `--help-all` hand-restates the flag table, and it has already drifted — **P2**
- `cmd/tracker/flags.go:306-364` (`newRunFlagSet`) registers **39 distinct flags**; `cmd/tracker/usage.go:50-111` (`printUsageAll`) restates ~40 rows by hand, plus the profile table (`usage.go:62-73`) which restates `cmd/tracker/profiles.go` behaviour in prose.
- Proven drift: `--from` (`flags.go:341`) and `--resume-no-rewind` (`flags.go:342`) — both shipped in #651 — have **no row in `printUsageAll`** and no row in `printUsage`. `tracker --help-all` does not mention them at all.
- No gate catches this: `scripts/docs/gate.sh cli-coverage` only checks `commandMode` constants against `site/content/cli.html` (`docs/gate.sh:22-42`); `cmd/tracker/profiles_test.go:208-227` only checks a handful of profile strings appear in `--help-all`.
- Same pattern in `printUsage` (`usage.go:25-45`): the "Common flags" list is a third hand-maintained copy of flag text.
- Why this smooths development: build the groups from `fs.VisitAll` + a `map[string]group` (name → section) so a new flag is documented by construction; add one gate assertion that every flag in `newRunFlagSet` appears in `printUsageAll`.

### D9. `.env` is read two different ways in the same CLI package — **P3**
- `cmd/tracker/envfiles.go:125-151` (`readEnvFileSecurely`) — `Lstat`, symlink refusal, group/world-writable refusal, `O_NOFOLLOW` open (`envfiles_unix.go:12`).
- `cmd/tracker/config_env.go:55-68` (`readEnvFile`) — plain `os.Stat` + `godotenv.Read`, no symlink or mode check.
- The second one is the `tracker setup` writer's read-modify-write path (`cmd/tracker/setup.go:24`). Defensible (the wizard owns the file) but undocumented as an intentional exemption, so it reads as one loader that forgot its hygiene.
- Why this smooths development: one comment at `config_env.go:55` stating why the wizard skips the hygiene checks, or route the wizard through `readEnvFileSecurely`.

---

## 3. COMPLEXITY HOTSPOTS

### C1. Grandfathered in-slice debt (ratchet entries) — **P2**

From `scripts/complexity/baseline.txt` (thresholds: cyclo 8, cognitive 8, file 500):

| Kind | File | Function | Value |
|---|---|---|---|
| filesize | `cmd/tracker/run.go` | – | 691 |
| filesize | `tracker.go` | – | 685 |
| cognitive | `tracker_workflows.go:166` | `parseWorkflowHeaderReader` | 20 |
| cognitive | `tracker_resolve.go:35` | `ResolveSource` | 18 |
| cognitive | `tracker_simulate.go` | `buildExecutionPlan` | 14 |
| cognitive | `cmd/tracker/simulate.go:32` | `runSimulateCmd` | 14 |
| cognitive | `tracker_simulate.go` | `simBFSNodeOrder` | 13 |
| cognitive | `cmd/tracker/doctor.go:130` | `printCheckResult` | 12 |
| cognitive | `cmd/tracker/nodes.go` | `expandSubgraphChildren` | 12 |
| cognitive | `cmd/tracker/simulate.go` | `runSimulateBundle` | 12 |
| cognitive | `tracker_resolve.go:271` | `resolveRunIDToDir` | 11 |
| cognitive | `cmd/tracker/doctor.go:223` | `checkGitignore` | 11 |
| cognitive | `cmd/tracker/doctor.go:205` | `maybeFixGitignore` | 9 |
| cyclo | `cmd/tracker/doctor.go:130` | `printCheckResult` | 15 |
| cyclo | `cmd/tracker/simulate.go:32` | `runSimulateCmd` | 14 |
| cyclo | `tracker_resolve.go:35` | `ResolveSource` | 13 |
| cyclo | `cmd/tracker/doctor.go:223` | `checkGitignore` | 10 |
| cyclo | `tracker_resolve.go:271` | `resolveRunIDToDir` | 9 |
| cyclo | `tracker_simulate.go` | `buildExecutionPlan` | 9 |
| cyclo | `tracker_workflows.go:166` | `parseWorkflowHeaderReader` | 9 |
| cyclo | `cmd/tracker/nodes.go` | `expandSubgraphChildren` | 9 |

- 21 entries for this slice (11 in `cmd/tracker`, 6 in root, 4 filesizes → 21 total incl. both metrics for the same function).
- The two filesizes are the two files this audit flags most: `cmd/tracker/run.go` (S3) and `tracker.go` (S1/S3's library side). Both would drop below 500 if S3 and the `injectGraphAttrIfAbsent`/`optionalRegistryOpts`/`buildRegistry` cluster were split.
- `resolveRunIDToDir` (11/9) is grandfathered **and** duplicated (D2): adopting D2 removes 4 baseline lines.
- Why this smooths development: the baseline may only shrink; the P1 seams above are the shrink path.

### C2. Function lengths — no runaway, but two outliers — **P3**
Largest prod functions in the slice (declaration line to `}`):

| Lines | Location | Function |
|---|---|---|
| 104 | `tracker_activity_raw_gen.go:182` | `toEntry` (generated — excluded from the ratchet) |
| 83 | `cmd/tracker/run.go:335` | `runTUI` |
| 75 | `cmd/tracker/simulate.go:32` | `runSimulateCmd` |
| 62 | `tracker_runmanager.go:232` | `(*RunManager).execute` |
| 62 | `cmd/tracker/usage.go:50` | `printUsageAll` |
| 58 | `cmd/tracker/run.go:118` | `run` |
| 54 | `tracker_diagnose_scan.go:85` | `recordAnomalyEvent` |
| 53 | `cmd/tracker/doctor.go:72` | `runDoctorWithConfig` |
| 52 | `tracker.go:381` | `buildEngine` |

`runTUI` (83) is the longest hand-written function and is mostly the duplicated Config literal from S3 — splitting `baseRunConfig` out drops it into the 40s. `printUsageAll` (62) is 60 lines of `fmt.Fprintf` (D8).

### C3. God structs — **P2**
| Fields | Location | Struct |
|---|---|---|
| 103 | `tracker_events.go:41` | `StreamEvent` (generated schema — expected) |
| 98 | `tracker_activity_entry_gen.go:30` | `ActivityEntry` (generated — expected) |
| 98 | `tracker_activity_raw_gen.go:21` | `activityRawLine` (generated — expected) |
| **47** | `cmd/tracker/main.go:21` | `runConfig` — the largest hand-written struct in the slice |
| 36 | `tracker.go:29` | `Config` — the wiring struct |
| 32 | `tracker_diagnose_scan.go:294` | `diagnoseEntry` |
| **28** | `cmd/tracker/run_options.go:33` | `runOptions` — overlaps `runConfig` (S1) |

`Config` at 36 fields is the intended wiring surface, but it has **no validation seam**: field-level validity is split across `validateConfigBackend` (`tracker_client_needs.go:52`), the CLI's `runFlagValidators` (`cmd/tracker/flags.go:193-203`), `ResolveBudgetLimits` (`tracker_attrs.go:21`), and `ResolveGitConfig` (`tracker.go:178`). A library caller gets no single "is this Config valid" call.
- Why this smooths development: a `func (c Config) validate() error` on the library side gives both the CLI validators and embedders one place, and `runFlagValidators` can shrink to the CLI-only cross-flag rules (mutual exclusions).

### C4. The complexity ratchet excludes test files, so they grew unbounded — **P3**
- The gate's file list is `find … -not -name '*_test.go'` (`scripts/complexity/gate.sh:21`). No size limit applies to tests.
- Result in this slice: `tracker_test.go` **1,358 LOC / 60 test funcs**, `tracker_doctor_test.go` 1,163, `tracker_audit_test.go` 983, `tracker_diagnose_test.go` 895, `tracker_events_test.go` 593, `tracker_resolve_test.go` 573, `cmd/tracker/*_test.go` ≈ 9,000 LOC.
- `tracker_test.go` covers the whole façade in one file: `NewEngine*` (`:49-206`), `Run` (`:207-253`), `ValidateSource` (`:375-441`), budget (`:511`), resume (`:579-636`), `ResolveProviderBaseURL` (`:637-690`), … — 60 funcs with no file-per-source-file correspondence.
- Why this smooths development: split `tracker_test.go` by the source file it exercises (`tracker_run_test.go`, `tracker_validate_test.go`, …) — pure move, no behaviour change, and `-run` targeting becomes obvious.

---

## 4. DEAD / STALE

### X1. `runDoctor` is dead — **P2**
- `cmd/tracker/doctor.go:65-67` defines `runDoctor(workdir string) error`; **no caller anywhere** (prod or test) in the repo. The live entry is `runDoctorWithConfig` (`:72`), called from `cmd/tracker/commands.go:140`.
- It is a 2-line wrapper around `runDoctorWithConfig(workdir, DoctorConfig{})` — left behind when the CLI switched to carrying a `DoctorConfig`.
- Why this smooths development: delete it; it is one of only two dead functions in the whole slice and it sits 3 lines above the function a reader actually needs.

### X2. `claudeAvailableFor` is dead — **P2**
- `tracker_doctor_backends.go:127-129` — `func claudeAvailableFor(ctx, cfg) bool { return probeClaudeForDoctor(ctx, cfg).ok }`, referenced nowhere (prod or test).
- `probeClaudeForDoctor` itself is live (it is the shared `claude --version` probe, `:142`), so the wrapper is pure residue.
- Why this smooths development: delete; also one fewer path a future reader may "fix" instead of using `probeClaudeForDoctor` directly.

### X3. `FormatDOT` has zero references — **P3**
- `tracker.go:21-24` declares `FormatDip`/`FormatDOT`; the whole repo references `FormatDOT` **0 times** beyond its declaration and `FormatDip` once. Every comparison uses the literal `"dot"`/`"dip"` (see D6).
- Why this smooths development: use the constants at the 6 literal sites, or drop them from §1.

### X4. `DoctorResult` is documented as a legacy shim — **P3**
- `cmd/tracker/doctor.go:39-44`: "DoctorResult retains counts exposed to older tests. The authoritative tally lives on tracker.DoctorReport." The struct still round-trips through `toDoctorResult` (`:192-204`) and `printSummary` (`:281`).
- Why this smooths development: either print from `tracker.DoctorReport` directly (deleting `toDoctorResult` + `DoctorResult`), or note which tests still need it.

### X5. Stale comment on a live function — **P3**
- `cmd/tracker/doctor.go:47-48`: "formatLLMClientError … **Used by run.go** when building the LLM client."
- Actual caller: `cmd/tracker/llm_client_needs.go:26`. `run.go` no longer builds a client itself (`cmd/tracker/run.go:137-158` delegates to `tracker.NewEngineFromGraph`).
- Same class: `docs/api-stability.md` still describes `injectGraphAttrIfAbsent`'s graph attrs as "written from WorkflowDefaults fields in v0.21.0+" (`tracker_attrs.go:16-17`) — harmless, but version-pinned prose in a doc comment dates fast.

### X6. One prod file in the slice has no `ABOUTME` header — **P3**
- `cmd/tracker/config_env.go:1` starts straight at `package main`. All 51 other prod files in `cmd/tracker` and 52 of 54 in root carry one (the two exceptions are the generated `tracker_activity_*_gen.go`, which correctly carry a "Code generated" banner instead).
- Why this smooths development: the ABOUTME-first convention is what makes `grep ABOUTME` a working index for both packages.

### X7. Five production files are named as if they were tests — **P3**
- `tracker_testfidelity.go`, `tracker_testfidelity_structural.go`, `tracker_testreach.go`, `tracker_testreach_cover.go`, `tracker_testrace.go` — 5 prod files whose names begin `tracker_test`.
- The repo's own gates use `-not -name '*_test.go'` (`scripts/complexity/gate.sh:21`, `Makefile:148,158`) so they are safe, but any `grep -v _test` / `*_test*` glob misclassifies all 5 as test files. I hit exactly this while measuring family LOC (first pass reported "testfidelity: 0 files, 0 LOC prod").
- Why this smooths development: `tracker_testquality_fidelity.go` / `tracker_testquality_reach.go` / `tracker_testquality_race.go` — 5 renames, and the family name in S6 becomes greppable.

### X8. `ARCHITECTURE.md` / `CLAUDE.md` file maps are stale relative to reality — **P3**
- `CLAUDE.md:24` lists 7 `cmd/tracker` files out of 52 (`main.go`, `flags.go`, `run.go`, `resolve.go`, `doctor.go`, `diagnose.go`, `summary.go`). Missing from the map: `command_table.go` (the "single source of truth" for commands, per its own ABOUTME), `run_options.go`, `paused_gate.go`, `envfiles.go`, `profiles.go`, `setup*.go`, `update.go`, `gates.go`.
- `CLAUDE.md:317` places `autopilotCfg` "in `cmd/tracker/run.go`" — it lives in `cmd/tracker/run_options.go:22`.
- Why this smooths development: one accurate table in `doc.go` or `ARCHITECTURE.md` (§S7) makes both stale lines unnecessary.

---

## 5. CONSISTENCY

### K1. Open-enum status strings hardcoded in a file that already imports the constants for two of them — **P1**
- `tracker_audit_status.go:98-108` `terminalHaltStatus`: returns `"fail"`, `"budget_exceeded"` as raw literals but `string(pipeline.OutcomePausedBilling)` and `string(pipeline.OutcomePausedGate)` for the other two.
- `tracker_audit_status.go:113-121` `statusFromCheckpoint`: returns raw `"validation_overridden"`, `"fail"`, `"success"` (no constant reference at all).
- All 6 constants exist and are exported: `pipeline.OutcomeSuccess` (`pipeline/handler.go:11`), `OutcomeFail` (`:13`), `OutcomeBudgetExceeded` (`pipeline/engine.go:42`), `OutcomeValidationOverridden` (`:48`), `OutcomePausedBilling` (`pipeline/pause.go:16`), `OutcomePausedGate`.
- This is the exact hazard `docs/api-stability.md` §2 warns embedders about ("classify, not switch exhaustively… treat an unrecognized value fail-closed") — and the library's own status derivation is the place where a typo silently produces an unknown status.
- Why this smooths development: use the constants at all 6 sites; the classifier and the producer then cannot disagree by spelling.

### K2. The CLI switches on the raw terminal-status string — **P2**
- `cmd/tracker/audit.go:45-56` — `switch r.Status { case "success": … case "validation_overridden": … case "budget_exceeded": … case "fail": … default: icon = r.Status }`.
- There is a `default`, so no exhaustiveness bug today, but the two pause statuses (`paused_billing`, `paused_gate`) render their raw snake_case token in the run list while the four above get icons — i.e. the two *recoverable* states are the ones displayed worst.
- `docs/api-stability.md` §2 names the fix: `pipeline.TerminalStatus(r.Status).IsSuccess()` / `.IsPaused()`.
- Why this smooths development: classify instead of switch; new statuses degrade to a sensible icon instead of a raw token.

### K3. The output seam is split: 50 of 61 report printers hardcode `os.Stdout` — **P2**
| File | `print*`/`format*` helpers | take `io.Writer` |
|---|---|---|
| `cmd/tracker/summary.go` | 19 | 0 |
| `cmd/tracker/diagnose.go` | 12 | 0 |
| `cmd/tracker/audit.go` | 11 | 0 |
| `cmd/tracker/doctor.go` | 6 | 0 |
| `cmd/tracker/simulate.go` | 9 | **8** |
| `cmd/tracker/answer.go` | 2 | **2** |
| `cmd/tracker/paused_gate.go` | 2 | 1 |

- 202 raw `fmt.Print*` calls write directly to stdout in `cmd/tracker` prod code (`summary.go` 44, `diagnose.go` 42, `audit.go` 42, `update.go` 17, …).
- The cost shows up in the test suite: **16 raw `os.Pipe()`/`os.Stdout = w` swaps** (D7) exist because there is no writer seam to inject. Testing any summary/audit/diagnose rendering requires mutating process-global stdout (and `-race` tests then depend on no parallel output).
- Two conventions in one package (`simulate.go` vs `diagnose.go`) for the same job is the tell that this was never decided.
- Why this smooths development: one package-level `var stdout io.Writer = os.Stdout` (or a `*printer{w}` threaded through), mirroring what `simulate.go` already does; tests stop touching `os.Stdout`.

### K4. Brand palette drift — **P3**
- `cmd/tracker/branding.go:17-30` defines the named palette (`colorNeon`, `colorHot`, `colorElec`, `colorSky`, `colorWarm` #FFB800, `colorMuted`, `colorOverride`).
- Two sites bypass it with raw literals: `cmd/tracker/doctor.go:274` uses `lipgloss.Color("#FFAA00")` (a *different* amber from `colorWarm` #FFB800, for the warning glyph), and `cmd/tracker/status_cmd.go:44` uses `lipgloss.Color("240")` — a 256-colour ANSI index in a package that otherwise uses hex true-colour.
- Also 13 sites build an inline `lipgloss.NewStyle()` for a one-off render instead of reusing/factoring a named style (`diagnose.go:94,238,239,329`, `doctor.go:267,269,296,298`, `summary.go:188,219`, `status_cmd.go:36,43`).
- Why this smooths development: `colorWarn` + `colorDim` in the palette; the two raw literals disappear and the brand stays one file.

### K5. Diagnostic sink is split between the library's logger and raw stderr — **P3**
- Library route: `SetDiagnosticLogger` (`tracker_diag.go:26`) → `diag.Warnf` at `tracker_source.go:109`, `tracker_resolve.go:192`, `tracker_resolve.go:236`, `tracker.go:375`.
- CLI route: 6 direct `fmt.Fprintf(os.Stderr, …)` calls (`cmd/tracker/run.go:111,600,668,674,687`, `cmd/tracker/paused_gate.go:196`), with three different prefixes across the slice: `"warning: "` (`run.go:600,668,687`), `"WARNING: "` (`commands.go:301-302`, `commands.go:399`), `"note: "` (`llm_client_needs.go:29`), plus `"tracker: "` from `envNotice` (`envfiles.go:194`).
- Defensible (CLI-facing vs library diagnostics), but `docs/api-stability.md` §1 presents `SetDiagnosticLogger` as the way embedders capture "tracker's internal diagnostics" — a CLI user gets no equivalent, and the prefix vocabulary is not pinned anywhere.
- Why this smooths development: a 3-line `warnf`/`notef` pair in the CLI (one prefix each) and a note in §1 saying CLI-visible warnings bypass the sink on purpose.

### K6. Three shapes for a usage error — **P3**
- `cmd/tracker/commands.go:222` — `fmt.Errorf("usage: tracker validate <pipeline.dip|pipeline.dot|bundle.dipx>")`
- `cmd/tracker/commands.go:229` — `fmt.Errorf("usage: tracker simulate <pipeline.dip|pipeline.dot|bundle.dipx>")`
- `cmd/tracker/estimate.go:24` — `fmt.Errorf("usage: tracker estimate <pipeline.dip|name>")` (a *different* synopsis vocabulary)
- `cmd/tracker/main.go:113` — `var errUsage = errors.New("usage")`, printed as `Error: usage` then the whole usage text (`main.go:236-240`), and not special-cased in `handleFlagsError` (`main.go:227-238`).
- Meanwhile `commandSpec.args` (`cmd/tracker/command_table.go:49`, `:65-87`) already holds the canonical argument hint for every command — the `usage:` strings are a hand-copy of it.
- Why this smooths development: derive `fmt.Errorf("usage: tracker %s %s", mode, spec.args)` from `commandTable`; three strings become one.

### K7. Build-tag/ABOUTME ordering and suffix convention differ between sibling platform files — **P3**
- ABOUTME first, then `//go:build`: `tracker_doctor_unix.go:1-2`, `tracker_doctor_windows.go:1-2`.
- `//go:build` first, then ABOUTME: `cmd/tracker/device_probe_posix.go:1-5`, `cmd/tracker/envfiles_unix.go:1-5`, `cmd/tracker/envfiles_windows.go:1-5`, `cmd/tracker/device_probe_windows.go:1-3`.
- Same job, two filename suffixes: `_unix.go` (`envfiles_unix.go`, `tracker_doctor_unix.go`) vs `_posix.go` (`device_probe_posix.go`, which carries a comment at `:4-5` explaining that `_posix` has no Go meaning).
- Why this smooths development: pick `//go:build`-first + `_unix.go`; the build-constraint line is then always line 1 and grep-able, and one suffix reads the same everywhere.

### K8. `validateGatesFlag` iterates a map, so its error message is nondeterministic — **P3**
- `cmd/tracker/gates.go:46-52` — `for flag, set := range map[string]bool{"--auto-approve": …, "--webhook-url": …, "--autopilot": …}`.
- With two flags set, which name appears in `"--gates %s and %s are mutually exclusive"` varies run to run. Every other validator in `flags.go` (`validateWebhookFlags:260-278`, `validateResumeFlags:215-226`) is deterministic and ordered.
- Why this smooths development: a slice of `struct{name string; set bool}`; the message becomes testable without ordering assumptions.

---

## 6. TEST SEAMS

### T1. `captureStdout` exists, yet 16 raw stdout swaps remain — **P2**
(Details in D7.) `cmd/tracker/summary_test.go:26-45` is the good one (concurrent reader, `t.Cleanup`); `cmd/tracker/audit_test.go` uses it 9× **and** hand-rolls `os.Pipe()` 10× (`:85,156,207,298,350,393,429, …`); `main_test.go` 4×; `diagnose_test.go` 1×.
- Why this smooths development: replace the 16 hand-rolls with the 1 helper; a future fix to the helper then reaches every test.

### T2. One business rule, two test suites — **P2**
(Details in S2.) `tracker_client_needs_test.go` (54 LOC) and `cmd/tracker/llm_client_needs_test.go` (47 LOC) assert the same three behaviours about the same policy in two packages. A third test would be added twice.
- Why this smooths development: one library test; the CLI's test becomes "does the CLI print its note and not fail", which is the CLI's actual responsibility.

### T3. Fixture writers have no shared home — **P3**
Root test helpers, one file each, no common `fixtures_test.go`: `writeReachModule`, `writeModule`, `writeGo` (testreach/testfidelity), `writePipelineEvent` (events), `writeCheckpoint` (resume/audit), `writeDoctorFixture` (doctor), `twoNodeDip`, `successStub`, `syntheticFullActivityLine`. `simpleDip`/`simpleDOT` live at `tracker_test.go:29-47` and are re-declared in spirit elsewhere.
- 216 `t.TempDir()` calls in root tests and 122 in `cmd/tracker` — volume is fine; discoverability is not (a contributor writing a new diagnose test has no obvious fixture to reuse).
- Why this smooths development: a `tracker_fixtures_test.go` holding the 6–8 shared writers; new tests stop inventing a ninth way to write a checkpoint.

### T4. `tracker_test.go` is the whole façade's test file — **P3**
- 1,358 LOC, 60 test funcs spanning `NewEngine`/`Run`/`ValidateSource`/`ResolveProviderBaseURL`/budget/resume/close/diag/examples. See C4.
- Why this smooths development: split by source file; `go test -run` and review diffs both get smaller.

### T5. Random tagline injects nondeterminism into stdout-capturing tests — **P3**
- `cmd/tracker/branding.go:119-122` `randomTagline` uses `math/rand/v2` over a 10-entry list.
- Any test that captures the banner (`renderStartupBanner` is printed by `printUsageHeader` → `printUsage`/`printUsageAll`, `cmd/tracker/usage.go:13`) gets a different first block per run. `cmd/tracker/branding_test.go` exists, so the surface is known.
- Why this smooths development: a package-level `taglinesOverride []string` var (or seeding from a fixed value in tests) makes the banner assertable without `strings.Contains` guessing.

---

## 7. SEAM OPPORTUNITIES

### O1. One `baseRunConfig()` for `run` and `runTUI` — **P1**
Collapses S3's 12 identical fields + 5 identical tail calls into one constructor.
`why`: a new `tracker.Config` field lands once instead of twice, and the two modes cannot silently diverge on wiring.

### O2. Delete `cmd/tracker/llm_client_needs.go`; let the library own the rule — **P1**
Either drop the CLI file (rely on `resolveCompleter`, `tracker_client_needs.go:20`) or export one predicate (`tracker.ToleratesMissingClient(err, backend, graph, subgraphs) bool`) so the CLI prints its note without re-deciding.
`why`: one policy, one test suite (removes S2 + T2 + `llm_client_needs_test.go` 47 LOC).

### O3. Derive `--help-all` from the FlagSet — **P2**
`fs.VisitAll` + `map[string]section` in `cmd/tracker/usage.go`; add a gate assertion in `scripts/docs/gate.sh` that every registered flag appears in `printUsageAll`.
`why`: kills D8 (a proven `--from`/`--resume-no-rewind` documentation hole) and makes future flags self-documenting.

### O4. One `onePerNode` helper for the 8 dedupe loops — **P2**
`tracker_diagnose_suggestions.go` `:38,65,90,113,238,323,348,386` → 8 calls to one generic; suffix template moves into the helper.
`why`: D4's 8 copies become 1, the `fallbackLatchSuggestions` inconsistency (no occurrence count) is fixed by construction, and adding a 13th suggestion kind is a one-liner.

### O5. One `tracker.DefaultRunsDir(workDir)` — **P2**
Replace the 6 in-slice occurrences (D3).
`why`: the on-disk layout is currently encoded 6 times and pinned by 12 test fixtures; one helper makes a layout change a one-line edit.

### O6. One run-dir prefix resolver inside the root package — **P2**
Merge `findRunDirMatchLib`/`pickRunDirMatch` (`tracker_activity.go:41-72`) into `resolveRunIDToDir` (`tracker_resolve.go:271-297`).
`why`: D2's duplication, the differing hints (`--artifact-dir` guidance only on one path), and 2 grandfathered baseline entries (C1) all go at once.

### O7. One `resolveRequestedRun(cfg)` in the CLI — **P2**
Replaces the duplicated 12-line blocks at `status_cmd.go:15-26` and `runjson_cmd.go:21-32`, and gives `diagnose.go:21` / `audit.go:17` the same fallback path.
`why`: D5; four commands get identical "no run ID → most recent" behaviour and error text.

### O8. A writer seam for the report printers — **P2**
Either thread `w io.Writer` (what `simulate.go` already does, 8/9) or add one package-level `var stdout io.Writer = os.Stdout` used by all 50 stdout-bound print helpers.
`why`: K3 + D7 — removes 16 process-global stdout swaps from the test suite and makes summary/audit/diagnose output assertable without `os.Pipe`.

### O9. Move the test-quality family behind `internal/testquality` — **P2**
5 files / 1,397 LOC / 8 exported types (S6) leave the public surface; `cmd/tracker/verify_tests.go` calls the internal package; `docs/api-stability.md` §1 loses 3 entries.
`why`: shrinks the 1.0 stability promise by 8 types and makes the analyzers free to refactor.

### O10. `Config.validate()` on the library side — **P2**
One `func (c Config) validate() error` covering the backend/gateway/budget/git rules that are today split across `tracker_client_needs.go:52`, `tracker_attrs.go:21`, `tracker.go:178`, and the CLI's `runFlagValidators` (`cmd/tracker/flags.go:193-203`).
`why`: embedders currently get no single validation call (C3), and `runFlagValidators` shrinks to the CLI-only mutual-exclusion rules.

---

## Top 5 proposals

| # | Title | What changes | Cost | Risk | Payoff |
|---|---|---|---|---|---|
| 1 | One `baseRunConfig()` for `run`/`runTUI` (S3, O1) | Extract the 12 shared `tracker.Config` fields + 5 shared tail calls from `cmd/tracker/run.go:137-158` / `:372-394` into one constructor; per-mode handlers stay in the callers | S | Low — pure code motion; behaviour pinned by existing `run_test.go`/`resume_*_test.go` | One wiring site for 18 fields; `runTUI` (83 lines, longest hand-written fn) drops to ~40; `run.go` (691, grandfathered) shrinks toward the 500 limit |
| 2 | Delete the CLI's LLM-client policy copy (S2, T2, O2) | Remove `cmd/tracker/llm_client_needs.go` (or reduce it to the `note:` print + `formatLLMClientError`) so `tracker_client_needs.go:20-47` owns the rule | S | Low–Medium — must confirm the CLI's `note:` line and `formatLLMClientError` wording survive | Removes one duplicated policy, one 47-LOC test file, and the "which copy is authoritative" question |
| 3 | Fix the open-enum status literals (K1, K2) | Use `pipeline.OutcomeSuccess`/`OutcomeFail`/`OutcomeBudgetExceeded`/`OutcomeValidationOverridden` at all 6 sites in `tracker_audit_status.go:98-121`; classify with `TerminalStatus.IsSuccess()/IsPaused()` in `cmd/tracker/audit.go:45-56` | S | Low — same string values, mechanical | Enforces the repo's own documented §2 rule in the file that derives statuses; paused runs stop rendering raw tokens in the run list |
| 4 | One run-dir resolver + one default-runs-dir helper (D2, D3, O5, O6) | Merge `pickRunDirMatch`/`findRunDirMatchLib` into `resolveRunIDToDir`; add `DefaultRunsDir(workDir)` used by the 6 in-slice sites | M | Low — error text changes on two paths (check `tracker_resolve_test.go`, `tracker_activity_test.go` golden strings) | Removes a verbatim-duplicated algorithm, unifies the `--artifact-dir` hint across resume paths, shrinks 2 complexity-baseline entries, and makes the run-dir layout a one-line change |
| 5 | Derive `--help-all` from the FlagSet (D8, O3) | Build `printUsageAll` groups from `fs.VisitAll` + a name→section map; add a `scripts/docs/gate.sh` assertion that every registered flag has a help row | M | Medium — the rendered layout is golden-ish in `profiles_test.go:217`; expect a one-time diff to approve | Closes a live documentation hole (`--from`, `--resume-no-rewind` are invisible in `--help-all` today) and makes every future flag documented by construction |

---

## Method notes

- Function/struct/LOC counts from `python3`/`awk` over `tracker*.go` and `cmd/tracker/*.go`, `*_test.go` excluded.
- Duplication found by an 8-line exact-window hash scan across all prod files in both packages (`D5`, `D1`, `D2` were its hits); everything else by targeted diff/grep.
- Dead functions found mechanically: every package-level `func` in the slice whose name occurs exactly once in the whole directory tree (`X1`, `X2`). Exported-but-unreferenced consts scanned the same way repo-wide (`X3`).
- Exported surface compared against `testdata/api_surface.golden` (170 identifiers) and `docs/api-stability.md`.
- Complexity figures read from `scripts/complexity/baseline.txt` and `scripts/complexity/gate.sh` (thresholds cyclo 8 / cognitive 8 / file 500).
