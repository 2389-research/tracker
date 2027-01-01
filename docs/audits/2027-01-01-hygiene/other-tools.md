# Hygiene audit — other-tools

Repo: 2389-research/tracker @ `9e05ceab` (clean tree, read-only audit).

## Scope

Production Go in the assigned slice: **46 files, 8,035 LOC** (35 test files, 7,000 LOC read for seam context).

| Area | Prod files | Prod LOC | Notes |
|---|---|---|---|
| `cmd/tracker-conformance/**` | 3 | 1,501 | `main.go` 1,111 (16 subcommands), `golden.go` 267, `golden_stubs.go` 123 |
| `cmd/tracker-swebench/**` | 9 | 2,676 | `analyze.go` 1,139, `main.go` 483, `docker.go` 316, `results.go` 288, `agent-runner` 309, `dataset.go` 89, `docker_lifecycle*.go` 244, `agentsummary` 45 |
| `herdr/` | 1 | 222 | single public package |
| `internal/chatgptauth/` | 13 | 1,424 | store/lock split unix+windows, 11 test files |
| `internal/envpolicy/` + `providerwire/` + `attrs/` + `diag/` + `xdgconfig/` + `bundleid/` + `testutil/` + `dipxtest/` | 12 | 807 | all small, leaf-tier |
| `scripts/gen/**` | 3 | 581 | 2 generators + one schema |
| `tools/jailcheck/` | 1 | 381 | AST lint gate |

What is already healthy (do not churn): `internal/*` leaf packages are small, single-purpose, and genuinely leaf (`providerwire` never imports `tracker`, `diag` is a 58-line injectable sink); the swebench Docker seam is well factored (injected `runnerFunc`-style fields on `DockerRunner`, `selectContainersForCleanup` takes an `ownerAlive func` so cleanup policy is unit-testable — `docker_lifecycle.go:110`); `agentsummary` exists precisely to stop encoder/decoder drift (`agentsummary.go:1-3`); `internal/envpolicy` is a real single authority with an AST guard test.

---

## Findings

### 1. SEAMS & STRUCTURE

**F1 [P1] — `cmd/tracker-conformance` is excluded from the complexity gate, so the largest prod file in the slice is the only ungated one.**
`scripts/complexity/gate.sh:26` (`-not -path './cmd/tracker-conformance/*'`) and `Makefile:148,158` exclude the whole directory; the gate comment at `gate.sh:18` calls it "the research conformance harness". Consequence: `main.go` is **1,111 LOC / 33 functions / 16 subcommands** with zero ratchet, while `analyze.go` (1,139 LOC) is at least baseline-listed. The file most likely to keep growing is the one nothing measures.
*Fix:* drop the exclusion and add today's violations to `scripts/complexity/baseline.txt` (the ratchet grandfathers them and only lets them shrink), or split `main.go` first (C2) and then drop the exclusion.
*Smoothes:* the harness stops being the place where size/cyclomatic debt accumulates unnoticed.

**F2 [P2] — One handler signature forces an unused `stderr` through 8 of 16 handlers, and the error-reporting convention is split.**
Handlers declaring `stderr io.Writer` and never writing to it (counted by body refs == 1): `handleToolDispatch` `main.go:550`, `handleTestEndpoint` `main.go:646`, `handleSteering` `main.go:729`, `handleEvents` `main.go:760`, `handleParse` `main.go:798`, `handleValidate` `main.go:871`, `handleRun` `main.go:946`, `handleListHandlers` `main.go:1023`. Meanwhile the other 8 write errors to **both** stdout JSON and stderr (`main.go:215,234,346,371,406,426,463`). The package doc statement at `main.go:32-33` ("errors and usage go to stderr") is therefore half-implemented.
*Fix:* either give every handler one `fail(stdout, stderr, code, err)` helper, or drop `stderr` from the handlers that don't use it and report through one channel.
*Smoothes:* adding subcommand #17 no longer means replicating a 50/50 convention guess.

**F3 [P2] — The provider→env-var table is typed a third time.**
`main.go:1055-1063` hardcodes `anthropic→ANTHROPIC_API_KEY`, `openai→OPENAI_API_KEY`, `gemini→GEMINI_API_KEY,GOOGLE_API_KEY`, `openai-compat→OPENAI_COMPAT_API_KEY`. That is byte-identical to `llm/client.go:85-90` (`providerEnvKeys`, the table `tryBuildProvider` actually uses at `llm/client.go:177-193,223`) and overlaps `internal/envpolicy/policy.go:136-143`, whose doc says it "is the single list the provider-key tables in llm, tracker, cmd/tracker and the claude-code / ACP backends must agree with". `providerwire/gateway.go:24-36` holds a fourth copy of the same mapping (unexported).
Consequence: `client-from-env` can answer "no API keys configured" for a provider the production constructor would happily build, or claim a provider is configured and then fail in `requireClient` (`main.go:1090`). Test `main_test.go:1092-1126` was added precisely because a fourth provider was once silently dropped.
*Fix:* export one helper (`llm.ProviderEnvVars()` or `envpolicy`-driven) and derive both the report and `providerwire.providerBaseURLEnvKey` from it.
*Smoothes:* a new provider is one table row, not four edits plus a test.

**F4 [P2] — The conformance harness only parses the deprecated DOT format, while its newest subcommand uses the current `.dip` loader.**
`handleParse` `main.go:806`, `handleValidate` `main.go:883`, `handleRun` `main.go:958` all call `pipeline.ParseDOT`, which is marked `Deprecated: Use .dip format with FromDippinIR instead. DOT support will be removed in v1.0.` (`pipeline/parser.go:15-16`). `handleGolden` uses the current path: `pipeline.LoadDippinWorkflow` (`golden_stubs.go:117`). `ParseDOTSource` (`pipeline/parse_dot_source.go:11-13`) exists to emit the deprecation warning and is bypassed. The usage text advertises the old format too (`main.go:46-48`: "Parse a pipeline DOT file"). Same issue in `herdr/integration_test.go:31`.
Consequence: the conformance surface that downstream ports diff against exercises a format scheduled for removal, and gets no deprecation signal.
*Fix:* have `parse`/`validate`/`run` accept `.dip` via `LoadDippinWorkflow` (fall back to `ParseDOTSource` only for a `.dot`/`digraph` input), and make the usage string format-agnostic.
*Smoothes:* v1.0 DOT removal becomes a one-file change instead of breaking the bench binary.

**F5 [P2] — A validation rule lives in the test harness instead of `pipeline`.**
`main.go:900-910` invents the warning `node %q (shape=box) has no prompt attribute` and merges it into the diagnostics built from `pipeline.ValidateAll` (`main.go:886-943`). Nothing in `pipeline/validate.go` knows about prompt-less box nodes (grep for "prompt" in `pipeline/validate.go` is empty). So `tracker-conformance validate` does **not** report what `tracker validate` reports — the harness has its own opinion.
*Fix:* move the rule into `pipeline.ValidateAll` (or delete it and let the shared validator decide).
*Smoothes:* one validation authority; downstream diffing `validate` output against the product stops finding a phantom difference.

**F6 [P2] — `herdr` is a public top-level package with one in-repo consumer, no package doc, and one exported type nobody constructs.**
`herdr/herdr.go:1-3` is only `// ABOUTME:` lines — no `// Package herdr` doc and no `doc.go` (only the root, `pipeline` and `tui` have one). Its sole external use is `cmd/tracker/run_config.go:75,83`. `api_surface_test.go:29-38` pins only package `tracker`, so `herdr`'s exported surface (`Detect`, `Reporter`, `Env`, `HandlePipelineEvent`, `Release`) has no stability guard despite sitting in the public module tree. `herdr.Env` (`herdr.go:43-46`) is exported but only ever built inside the package (`herdr.go:93`).
*Fix:* add `doc.go` with a package comment, unexport `Env`, and either keep `herdr` public deliberately (then extend the api-surface golden) or move it under `internal/`.
*Smoothes:* module surface shrinks to what is really supported, and `go doc` stops showing a type consumers cannot build.

**F7 [P3] — Stale tool pointer.** `internal/envpolicy/getenv_scan_test.go:2` says "The AST gate tool (tools/envcheck) will replace this" — `tools/` contains only `jailcheck`. Either build `envcheck` or reword.

---

### 2. DUPLICATION

**D1 [P1] — The per-instance log file has a writer and a reader in different files with no shared schema, and one written field is never read.**
Writer: `cmd/tracker-swebench/main.go:384-391` emits `instance_id`, `elapsed`, `turns`, `input_tokens`, `output_tokens`, `patch_lines`, `write_prediction_error`, `error`. Reader: `analyze.go:508-537` re-types all of those except `patch_lines`. `patch_lines` is written on every run and read nowhere in the package (no `case "patch_lines"`). The reader ignores unknown keys (`analyze.go:505-537`), so a rename on the writer side silently degrades the report instead of failing.
Contrast: the summary JSON got `internal/agentsummary` for exactly this reason ("Both binaries import this one definition, so the encoder and the decoder cannot drift apart", `agentsummary.go:1-3`).
*Fix:* one small `instancelog.go` in the package — `const key…`, plus `Write(d, …)` / `Parse(path) (*perInstanceData, error)` used by both sides.
*Smoothes:* `analyze` becomes trustworthy against future `run` changes; `patch_lines` can either be read or dropped.

**D2 [P1] — `EmptyPatchEntry` is a field-for-field copy of `EmptyPatchDiagnostic`, in the same package.**
`analyze.go:83-89` vs `results.go:25-31`: identical five-field struct with identical json tags. A field added to the diagnostic silently vanishes from the JSON report.
*Fix:* use `EmptyPatchDiagnostic` directly in `EmptyPatchSection`, or embed it.
*Smoothes:* adding a diagnostic field is one edit and it shows up in the report automatically.

**D3 [P2] — The same 14-line classification switch is duplicated in the two aggregations.**
`analyze.go:673-686` (`computeCounts`) and `analyze.go:724-737` (`computePerRepo`) both do `ErrorMsg != "" → Errors`, `PatchEmpty → Empty`, `resolvedKnown → Resolved/Unresolved`, else `PatchedUnverified`. Two copies means two places to update when the taxonomy changes (and the percentages at `analyze.go:688-696` already carry a parallel set of fields).
*Fix:* one `func classify(d *perInstanceData, resolvedSet map[string]struct{}) outcome` and a small counter struct both loops bump.
*Smoothes:* a new outcome class is one switch arm, not two.

**D4 [P2] — The error-class vocabulary is spelled three times, with a comment admitting the coupling.**
`analyze.go:572-581` (`classNameFor`: `runErrorClass → string`), `results.go:198-208` (`RunStats.addError`: `runErrorClass → counter`), `analyze.go:896-903` (string → counter). The doc at `analyze.go:569-570` literally says "Keep these in sync with the handler in results.go".
*Fix:* give `runErrorClass` a `String()` and a `count(*ErrorCounts)` method; delete the string switch and `classNameFor`.
*Smoothes:* one enum, one vocabulary, no sync comment needed.

**D5 [P2] — The 10 MB JSONL scanner buffer is re-declared three times in one package.**
`results.go:50`, `dataset.go:63`, `analyze.go:352` — same literal, same `scanner.Buffer(make([]byte, maxBuf), maxBuf)` line. (`analyze.go:488` is a separate 1 MB budget for logs.)
*Fix:* one `const maxJSONLLineBytes = 10 << 20` in the package plus a `newJSONLScanner(io.Reader)` helper.
*Smoothes:* one place to raise the limit when a 10 MB patch shows up in a dataset.

**D6 [P2] — The conformance stdin-request boilerplate is copy-pasted seven times, inside a file with 28 hand-written error-JSON sites.**
Four identical 9-line blocks: `main.go:342-350`, `367-375`, `402-410`, `422-430` (`readBenchRequest` → `writeJSON(stdout, {"error": …})` → `Fprintf(stderr, …)` → `return 1`). Three identical 12-line blocks: `main.go:483-495`, `551-563`, `730-742` (`io.ReadAll` + `json.Unmarshal` + two error branches). `grep -c 'writeJSON(stdout, map[string]string{"error"'` = **28**.
*Fix:* `func readStdinJSON[T any](r io.Reader) (T, error)` plus `func fail(stdout, stderr io.Writer, msg error) int`.
*Smoothes:* a new subcommand is ~5 lines, and the two error conventions in K1 collapse into one.

**D7 [P2] — `handleComplete` and `handleToolCall` are the same function.**
`main.go:342-365` vs `main.go:402-420`: identical except the `_test_endpoint` branch at `main.go:352-354`. 19 lines duplicated.
*Fix:* `handleComplete` calls `handleToolCall` after the endpoint branch, or both call one `completeAndEmit`.
*Smoothes:* one code path for "complete and print", one place to change the response shape.

**D8 [P2] — Four near-identical `docker exec` wrappers.**
`docker.go:118` (`dockerCmd`), `142` (`dockerExec`), `154` (`dockerExecCapture`), `167` (`dockerExecOutput`). `dockerExecOutput` re-implements `dockerExecCapture` with `envFilePath` hardcoded to `""` and stdout-only capture; the only line that differs is which buffers get `cmd.Stdout`/`cmd.Stderr`.
*Fix:* let `dockerExecOutput` delegate to `dockerExecCapture` (it then also returns stderr — better for a patch capture path) or take a capture mode.
*Smoothes:* one exec helper means one place where argv, error text and timeouts are decided.

**D9 [P2] — Two truncate helpers, two semantics: bytes vs runes.**
`herdr/herdr.go:211-216` (`truncate(s, max)` slices bytes → can split a UTF-8 rune) vs `agentsummary/agentsummary.go:22-30` (`TruncateRunes`). herdr's `--message` carries user-visible gate labels and prompts (`herdr.go:196-202` → `gateMessage`), so a cut multi-byte rune is possible. `herdr/herdr.go:36` even documents the cap as bytes.
*Fix:* rune-safe truncation (reuse `agentsummary.TruncateRunes` or a tiny local copy) and document the cap in runes.
*Smoothes:* one truncation contract; no mojibake in pane messages.

**D10 [P3] — A test helper re-creates the production encoder.**
`golden_test.go:21-30` (`encodeGolden`) rebuilds `json.NewEncoder` + `SetIndent("", "  ")`, with the comment "serializes a goldenTrace with the same settings as writeJSON". `writeJSON` is `main.go:1107-1111`. Changing `writeJSON`'s indent silently breaks the promise that a committed `.golden.json` is byte-identical to `tracker-conformance golden` stdout (`golden_test.go:18-20`).
*Fix:* `encodeGolden` calls `writeJSON(&buf, gt)`.
*Smoothes:* the golden-vs-binary invariant is enforced by construction, not by comment.

**D11 [P3] — The two code generators re-implement the same out-path override, and one has three comment renderers for two behaviours.**
`scripts/gen/models/main.go:28-33` (`GEN_MODELS_OUT`) and `scripts/gen/activitylog/main.go:32-37` (`GEN_ACTIVITY_OUT`) are the same 6-line function. `activitylog/main.go:82-84` (`blockComment`) and `201-203` (`indentComment`) are both thin aliases over `commentLines` at `207-217`.
*Fix:* trivial — inline the two aliases; leave the two generators separate (they are separate `main` packages by design).

**D12 [P3] — `parseDiffOutput` is a one-line wrapper with one caller.**
`docker.go:80-83` (`return strings.TrimSpace(raw)`) called only at `docker.go:277`.

---

### 3. COMPLEXITY HOTSPOTS

**C1 [P1] — `analyze.go` (1,139 LOC) is one file holding five separable concerns, and the whole file is baseline-grandfathered.**
`scripts/complexity/baseline.txt:22-38,82-92,118` lists 14 cognitive + 10 cyclomatic + the 1,139-line filesize entry for `cmd/tracker-swebench/analyze.go`. Worst functions: `parseInstanceLog` cognitive 27 / cyclo 19 (`analyze.go:478-538`), `scanLogsDir` cognitive 23 (`analyze.go:400-441`), `computePerRepo` cognitive 22 (`analyze.go:710-760`), `computeTopEmpty` cognitive 19 (`analyze.go:766-800`), `findEvaluatorReport` cognitive 19 (`analyze.go:588-620`). Concerns inside one file: report types (`33-120`), path discovery + IO (`208-345`, `366-500`), aggregations (`669-921`), text renderer plus `errWriter` (`923-1139`).
*Fix:* pure file moves, no behaviour change — `analyze_types.go`, `analyze_scan.go`, `analyze_aggregate.go`, `analyze_render.go`. Each new file is under the 500-line cap; the ratchet then only lets the individual function values shrink.
*Smoothes:* a change to the report shape stops requiring a 1,139-line scroll, and new functions in the file start under the gate instead of joining the baseline.

**C2 [P2] — `cmd/tracker-conformance/main.go` (1,111 LOC, 33 functions, 16 subcommands) is unmeasured and unmeasured-by-design.**
See F1. Largest handler: `handleToolDispatch` `main.go:550-644` (95 lines, four nesting levels: registry build → alias map → `registry.Get` → the `"path escapes"` fallback with nested unmarshal, `os.Getwd` and `os.ReadFile` at `main.go:609-631`). Also `handleValidate` `main.go:871-944` (74 lines) with the three-branch diagnostics tail at `main.go:921-943`.
*Fix:* split by group — `conformance_llm.go` (`main.go:111-451`), `conformance_agent.go` (`452-644`), `conformance_graph.go` (`798-1021`), `conformance_misc.go` (`729-796`, `1023-1111`). `handleToolDispatch`'s "path escapes" fallback is a standalone 30-line helper (`readOutsideWorkdir`).
*Smoothes:* the file becomes diff-able per subcommand, and F1 can then land.

**C3 [P2] — `(*DockerRunner).RunInstance` is a 118-line linear function with a 20-line deferred teardown.**
`docker.go:198-316`; cognitive 23 / cyclo 21 (`baseline.txt:37,91`). Six numbered steps, five early returns each repeating `return "", agentsummary.Summary{}, "", fmt.Errorf(...)`, plus a `defer` that constructs a fresh 30 s context to stop and remove the container (`docker.go:202-212`).
*Fix:* extract `createAndStart`, `cloneRepo`, `installPackage`, `runAgent`, `captureDiff` as methods returning the same tuples. Pure extraction; the step comments become function names.
*Smoothes:* a change to one step (e.g. the pip fallback at `docker.go:255-262`) no longer requires reading the whole lifecycle.

**C4 [P3] — Long parameter lists where a bundle already exists.**
`writeInstanceRunLog(logsDir, inst, elapsed, summary, patch, runErr, predErr)` — 7 params, `main.go:383` (and its sibling `writeArtifacts(logsDir, inst, transcript, patch, summary)` at `main.go:400`) — while `runDeps` (`main.go:43-51`) is already threaded through `processInstance`. `DockerRunner.RunInstance(ctx, inst, agentEnv, useCache, promptPath)` returns 4 values (`docker.go:198`). `selectContainersForCleanup(containers, now, staleTTL, ownerAlive)` (`docker_lifecycle.go:110`).
*Fix:* hang the two writers off `runDeps`; group RunInstance's returns into a `runOutcome` struct.
*Smoothes:* callers stop re-deriving the same 5-arg prefix.

---

### 4. DEAD / STALE

**S1 [P2] — Two doc comments are attached to the wrong function.**
- `cmd/tracker-conformance/main.go:31-34` — a three-line comment describing `run` ("dispatches on args[1] … Returns the exit code") sits directly above `func printConformanceUsage`; `run` (`main.go:56`) has no doc comment.
- `cmd/tracker-swebench/main.go:459-464` — the first line "ensureBareClone clones repoURL as a bare repo to path if path does not already exist" is attached to `func bareCloneCommand`; `ensureBareClone` is 7 lines below with no doc.
Both read like a doc block split by an insertion. *Fix:* move each line to its function. *Smoothes:* `go doc` stops describing the wrong symbol.

**S2 [P2] — A comment points at a symbol that does not exist, and the handler list is a hand-copied literal.**
`main.go:1024-1026`: "Use the shapeHandlerMap as the source of truth for handler names." There is no `shapeHandlerMap` anywhere in the repo (grep, repo-wide). What follows is a hardcoded 10-name slice (`main.go:1026-1030`) duplicating what `pipeline/handlers/registry.go:261-278` actually registers. The test only checks 4 of the 10 (`main_test.go:966-975`), so drift is invisible.
*Fix:* add `Names() []string` to `pipeline.HandlerRegistry` (`pipeline/handler.go:106-134` has Register/Has/Get/Execute but no enumeration), build a default registry and list `Names()`.
*Smoothes:* adding a handler updates `list-handlers` for free; downstream ports stop hardcoding the same ten names too.

**S3 [P2] — Three conformance subcommands report success without exercising the product.**
- `handleSteering` `main.go:729-747` echoes `{"status":"acknowledged"}` and never touches any steering API.
- `handleEvents` `main.go:760-796` fabricates a synthetic `session_start`/`session_end` pair when the client cannot be built (`main.go:763-769`), so a no-API-key run still exits 0 with plausible events.
- `handleEvents` also drops `sess.Run(ctx, "ok")`'s error (`main.go:782`) and both `enc.Encode` errors (`main.go:787-791`).
A conformance harness that returns exit 0 for behaviour it never called is a false green for every downstream port diffing against it.
*Fix:* make the synthetic fallback opt-in (e.g. only when a `--offline` flag is passed) and return non-zero on a dropped run error.

**S4 [P3] — `BuildAnalyzeReport` is an exported wrapper whose only callers are tests.**
`analyze.go:196-202`; callers: `analyze_test.go:128,221,273,290,296,303,470`. In `package main` the export earns nothing (`BuildAnalyzeReportWithPredictions` is the real API).

**S5 [P3] — `herdr.Env` is exported with no external constructor** (`herdr.go:43-46`; only built at `herdr.go:93`).

**S6 [P3] — Dead parameters:** 8 handler `stderr` params (F2). `handleListHandlers` also ignores its own `stdout` write error via `writeJSON` (K2).

---

### 5. CONSISTENCY

**K1 [P2] — Two error-reporting conventions coexist in `tracker-conformance`.**
Bench-request paths write `{"error": …}` to stdout **and** `error: …` to stderr: `main.go:215,234,346,371,406,426,463`. Everything else writes stdout JSON only, no stderr: `main.go:487,491,556,560,790-796,800-815,875-891,950-966,1024-1037`. The package doc claims stderr (`main.go:32-33`).
*Fix:* one `fail()` (D6). *Smoothes:* a bench parser can rely on one shape.

**K2 [P2] — `writeJSON`'s error is discarded at 28 sites, and the streaming paths lose write errors entirely.**
`writeJSON` returns `error` (`main.go:1107-1111`) and 28 call sites drop it. `handleStream` (`main.go:381-397`) and `handleEvents` (`main.go:787-791`) also drop `enc.Encode` errors — a broken pipe mid-NDJSON stream still exits 0. Compare `analyze.go:923-945`, where the same problem was solved on purpose: the `errWriter` doc says it exists "so broken-pipe / short-write failures surface instead of being silently dropped by `fmt.Fprint*`'s unchecked return value".
*Fix:* have `handle*` return the `writeJSON` error through the same `fail()` path (or adopt an `errWriter` for the NDJSON loops).
*Smoothes:* the harness stops hiding the one class of failure a pipe-based bench actually produces.

**K3 [P2] — `handleTestEndpoint` bypasses every seam the rest of the binary uses.**
`main.go:646-695`: `http.DefaultClient.Do` with **no timeout** (`main.go:668`), `http.NewRequest` with no context (`main.go:660`), direct `os.Getenv("OPENAI_BASE_URL")` / `os.Getenv("OPENAI_API_KEY")` (`main.go:647,666`) instead of `providerwire.ResolveProviderBaseURLWithGateway` (`providerwire/gateway.go:57`), and `strings.TrimSuffix(baseURL, "/v1")` re-implementing suffix handling (`main.go:651`). Two errors ignored: `json.Marshal` (`main.go:652`) and `io.ReadAll` (`main.go:672`). The rest of the file deliberately routes through the production constructor (`main.go:199-205`, and `main_test.go:1075-1090` enforces it).
*Fix:* pass a context, use a bounded client, and resolve the base URL via the shared resolver.

**K4 [P2] — The swebench exit-code contract flips on interrupt.**
`runBenchmark` returns `nil` on `ctx.Done()` (`main.go:196-206`) even when `stats.Errors > 0`, but returns `fmt.Errorf("%d instance(s) errored", stats.Errors)` when the loop finishes (`main.go:211-214`). A Ctrl+C'd run with 10 patch errors exits 0; the same run completed exits 1.
*Fix:* share one tail: print the summary, then return the same error whether interrupted or finished.

**K5 [P3] — `log.Fatalf` inside helper functions that main() expects to return errors.**
`loadInstances` (`main.go:218-228`), `filterToInstance` (`231-241`), `setupResultsDirs` (`243-257`), `writeRunMetadata` (`259-280`) all `log.Fatal*`, bypassing the `runBenchmark → os.Exit(1)` path at `main.go:67-73`. Besides the exit-code inconsistency (log.Fatal exits from wherever it is), those four cannot be unit-tested without a subprocess.
*Fix:* return errors and let `main` print once.
*Smoothes:* `filterToInstance` and `setupResultsDirs` become testable, and `--instance nonsense` gets a clean message.

**K6 [P3] — Per-instance log prefixes are hand-built at 12 sites, with gaps.**
`log.Printf("[%s] …", inst.InstanceID, …)` in `main.go:317,321,332,337` and `docker.go:206,210,223,257,259,297,303,308`; `docker_lifecycle.go:154` logs `"cleaning up orphaned container: %s"` with no run/instance identity at all. *Fix:* one per-instance logger (`log.Printf` wrapper on `runDeps`).

**K7 [P3] — `analyze` swallows two degraded-mode conditions it has a field for.**
Unparsable predictions lines are skipped (`analyze.go:357-366`, comment "Skip unparseable lines rather than aborting") and per-log parse failures are skipped (`analyze.go:434-437`), but the report's `Notes` field (`analyze.go:31-34`, `analyze.go:74`) — documented as existing for exactly this — is never set for either. A corrupt run reports clean totals.
*Fix:* count skipped lines and set `Notes` when non-zero.

---

### 6. TEST SEAMS

**T1 [P2] — The golden fixture list is hardcoded, so adding a fixture means editing the test.**
`golden_test.go:33-36` enumerates 11 names by hand (`agent_linear` … `manager_loop`). The fixtures live at `cmd/tracker-conformance/testdata/golden/` (11 `.dip` + 11 `.golden.json` + `subgraphs/`, 96 KB total — healthy size, no sprawl). *Fix:* `filepath.Glob("testdata/golden/*.dip")` and derive the `.golden.json` name. *Smoothes:* a new fixture is a file drop; nothing can be added to `testdata` and forgotten by the test.

**T2 [P2] — `internal/testutil/eventually.go` is the only `time.Sleep` in the slice's non-test code, and it has 2 callers.**
`eventually.go:25`. Callers: `internal/chatgptauth/source_test.go:407`, `device_test.go:161`. `overlap.go:20-30` covers the other three concurrency tests (`pipeline/handlers/writable_paths_e2e_test.go:363`, `source_test.go:250`, `source_race_test.go:231`) without sleeping. Under the standing no-`time.Sleep` rule, `Eventually` should wait on a signal/channel or be folded into `Overlap`'s caller-renders-the-verdict shape.
*Smoothes:* one wait helper with one contract, no clock in tests.

**T3 [P2] — Eight tests hand-blank four provider env vars each; adding a provider means editing all of them.**
The identical 4-line block `t.Setenv("ANTHROPIC_API_KEY","") … ("GOOGLE_API_KEY","")` appears at `main_test.go:145-148, 551-554, 600-603, 622-625, 760-763, 808-811` plus `1097-1102`, and the `ANTHROPIC_API_KEY=""` line 6 times. `OPENAI_COMPAT_API_KEY` is not blanked in most of them, so a developer shell with that var set silently changes results (the test at `main_test.go:1092-1126` was added when exactly that gap let a provider be dropped).
*Fix:* a `clearProviderEnv(t)` helper driven by the same provider table as F3 — which also makes the table edit automatic.
*Smoothes:* host-env leakage stops producing phantom failures, and the provider list has one source in tests too.

**T4 [P3] — `main_test.go` is 1,126 LOC for a 1,111-LOC `main.go`, in one file with no subtests grouping.**
47 top-level `Test*` functions (`main_test.go:19-1126`) covering every subcommand, as against a prod file already flagged as oversized (C2). Splitting tests along the same lines as C2 keeps the pairing obvious.

**T5 [P3] — `herdr/integration_test.go` and the conformance DOT tests pin the deprecated parser** (`herdr/integration_test.go:31`, `main_test.go:824` etc.) — see F4. When DOT is removed, the tests need the same migration the production code does.

---

### 7. SEAM OPPORTUNITIES

**O1 [P1] — A shared per-instance log schema in `cmd/tracker-swebench`** (constant keys + one writer, one reader) removes D1's silent drift. ~40 LOC, replaces two hand-synced string literal sets.

**O2 [P2] — `Names() []string` on `pipeline.HandlerRegistry`** (`pipeline/handler.go:106`) removes S2's hardcoded list and the nonexistent-`shapeHandlerMap` comment. ~10 LOC in the library.

**O3 [P2] — One provider env-var authority** (F3 + T3): a single table drives `llm` key detection, `providerwire`'s base-URL lookup, `client-from-env`'s report, and the tests' env clearing. Kills three copies.

**O4 [P2] — A tiny conformance request layer** (D6 + F2 + K1 + K2): `readStdinJSON[T]`, `fail(stdout, stderr, code, err)`, and a `subcommands` table instead of a 16-case switch. Removes ~120 duplicated lines from `main.go` and gives one error convention.

**O5 [P2] — Apply the complexity gate to `cmd/tracker-conformance`** (F1) after the split in C2, so the harness is ratcheted like the rest of the repo.

---

## Top 5 proposals

| # | Title | What changes | Cost | Risk | Payoff |
|---|---|---|---|---|---|
| 1 | Shared instance-log schema (O1/D1) | One `instancelog.go` in `cmd/tracker-swebench`: key constants + writer + parser used by `main.go:384` and `analyze.go:508`; also settle `patch_lines` (read it or drop it at `main.go:384`) | S (~40 LOC) | Low — pure refactor + a golden test on the existing `.log` fixture | Removes the only writer/reader pair in the slice with no shared authority; `analyze` can no longer silently lose a field |
| 2 | Kill the three duplicate tables (F3/D4/O3) | One provider env-var table driving `llm`, `providerwire`, `client-from-env`, tests; one `runErrorClass.String()` replacing `classNameFor` + the two switches | M (~120 LOC touched, 4 files + tests) | Medium — touches `llm/client.go` and `providerwire`; both are covered by existing tests | A new provider or error class becomes one row; ends the "Keep these in sync" comments at `analyze.go:569` and `policy.go:136` |
| 3 | Split `analyze.go` and `main.go` by concern (C1/C2) | File moves only: 4 `analyze_*.go` (~1,139 → ~250 each), 4 `conformance_*.go` (~1,111 → ~300 each) | M (no logic change) | Low — no behaviour change; `go build` decides | Both 1,100-line files drop under the 500-line cap; C3's `RunInstance` extraction becomes reviewable |
| 4 | Un-gate `cmd/tracker-conformance` (F1/O5) | Drop `-not -path './cmd/tracker-conformance/*'` at `scripts/complexity/gate.sh:26` and `Makefile:148,158`; add current values to `baseline.txt` | S (3 lines + baseline entries) | Low — ratchet only shrinks; do it after #3 so the baseline is small | The largest ungated prod file in the slice gets the same ratchet as everything else |
| 5 | Conformance request/error layer (D6/F2/K1/K2) | `readStdinJSON[T]`, `fail()`, a subcommand table; collapse `handleComplete`/`handleToolCall` (D7) | S–M (~120 lines deleted) | Low — the 47 existing tests in `main_test.go` pin every subcommand's stdout | One error convention (stdout JSON + stderr), write errors surfaced, new subcommand ≈ 5 lines |

Runner-up worth doing opportunistically (no design needed): **S1** (two misplaced doc comments), **S2** (`Names()` on `HandlerRegistry`), **D5** (one scanner-buffer constant), **D10** (`encodeGolden` calls `writeJSON`), **K4** (one exit path on interrupt), **D9** (rune-safe herdr truncation).
