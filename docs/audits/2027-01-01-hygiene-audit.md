# Tracker hygiene audit — 2027-01-01

A read-only, module-by-module hygiene pass over the whole codebase at `main`
`9e05ceab`, then a cross-module synthesis looking for seams that cost
development time: duplicated authorities, missing choke points, layering
leaks, files the gates force into odd shapes, dead code, and tests that pin
drift.

The eight slice audits (full detail, every finding with file:line evidence)
live beside this file in [`./2027-01-01-hygiene/`](./2027-01-01-hygiene/):

| slice | report | prod files | prod LOC | P1 | P2 | P3 |
|---|---|---|---:|---:|---:|---:|
| engine core (`pipeline/*.go`) | [pipeline-core.md](./2027-01-01-hygiene/pipeline-core.md) | 100 | 21,235 | 2 | 15 | 19 |
| handlers (`pipeline/handlers`) | [pipeline-handlers.md](./2027-01-01-hygiene/pipeline-handlers.md) | 71 | 13,627 | 4 | 33 | 14 |
| agent (`agent`, `agent/exec`, `agent/tools`) | [agent.md](./2027-01-01-hygiene/agent.md) | 59 | 10,460 | 8 | 24 | 12 |
| llm (client + 4 adapters) | [llm.md](./2027-01-01-hygiene/llm.md) | 38 | 8,550 | 6 | 21 | 13 |
| root + CLI (`tracker*.go`, `cmd/tracker`) | [root-cli.md](./2027-01-01-hygiene/root-cli.md) | 106 | 20,991 | 8 | 22 | 19 |
| tui + transport (`tui`, `transport`, trackerbot/chat) | [tui-transport.md](./2027-01-01-hygiene/tui-transport.md) | 44 | 9,409 | 8 | 13 | 9 |
| other tools (conformance, swebench, internal, herdr, gen, jailcheck) | [other-tools.md](./2027-01-01-hygiene/other-tools.md) | 46 | 8,035 | 5 | 28 | 13 |
| examples + shell (`examples/**`, `scripts/**`, Makefile) | [examples-shell.md](./2027-01-01-hygiene/examples-shell.md) | 798 files | 49,351 | 6 | 14 | 13 |
| **total** | | | **~142k** | **47** | **170** | **112** |

329 findings in total. A **P1** is a clear win worth doing soon, **P2** real
but optional, **P3** a nit. Every finding in the slice files names its
`file:line`.

Method: eight read-only auditors ran in parallel on the same rubric (one
slice each), each wrote its findings file; the lead session verified the
cross-cutting claims directly against `main` before this synthesis (the
`Graph` clone fields, `Engine.emit`, `manager_loop` child options, the
openaicompat scanner, the tool-name table) and ranked the plan. No code was
changed by the audit.

---

## The seams that repeat across modules

These are the patterns that show up in more than one slice — the ones worth
fixing at the level where they recur, not slice by slice.

### 1. Hand-synced parallel lists are the dominant failure mode

Almost every slice found two or more places that must agree and nothing
checks:

- **Tool names**: five hard-coded name tables in `agent` (`agent/format.go`,
  `agent/compaction.go`, …); `agent/format.go:90` matches `"grep"` while the
  tool's real name is `grep_search` (`agent/tools/grep.go:44`), so that case
  can never fire, and `agent/format_test.go:85` pins the wrong name. (agent S-1)
- **Provider names and env tables**: the same provider name written 4–5× per
  adapter (`llm/anthropic/adapter.go:91,120,128,197`, …) and the provider
  env-var table typed out four times across `llm`, `internal/providerwire`
  and the conformance harness. (llm F3; other-tools F3/D4/O3)
- **Billing / exhaustion wording**: two overlapping phrase tables —
  `exhaustionPhrases` (`llm/errors.go:264-275`) and `billingSignals`
  (`llm/billing.go:17-24`) — plus three copies of the same contains-any
  helper, feeding two classifiers. A new quota wording changes pause
  behaviour in one path and not the other. (llm F10)
- **Flag bags**: `runConfig` (47 fields) and `runOptions` (28) in
  `cmd/tracker` are two hand-copied views of the same flags; one new run flag
  needs four edit sites. (root-cli S1)
- **Gate lists**: `make ci` (Makefile:208) and `ci.yml` are two hand-kept gate
  lists; three different Go-file exclude lists disagree (`Makefile:45`,
  `scripts/complexity/gate.sh:19-26`, `Makefile:148-158`); a gate's own
  fixture suite `scripts/complexity/gate_test.sh` is run by nothing.
  (examples-shell F5.2/F1.5/F1.6)
- **Copied prompts / scripts**: 72 same-name prompts across the
  dotpowers/megaplan family, **22 already drifted**; 18 `.dot` files carry
  253 KB of prompt text that also lives in `.md` sidecars (20 already
  drifted); `RunScenarios.sh` has three copies with three marker vocabularies
  and one has re-introduced the #646 zero-scenario bug. (examples-shell F2.x)
- **The gate-prompt delimiter** `"\n\n---\n"` is produced by three
  `pipeline/handlers` sites and parsed by two `tui` sites with no shared
  constant — a silent cross-package protocol. (tui-transport F2.1)
- **Open-enum status literals**: `tracker_audit_status.go:98-121` hard-codes
  `"fail"` / `"success"` / `"validation_overridden"` while already importing
  `pipeline.OutcomePausedBilling` for two of the six outcomes — the repo's own
  §2 rule in `docs/api-stability.md`. (root-cli K1)

**Remedy pattern**: derive one list/const/table from a single authority, and
where the copies are data (prompts, scripts) add an agreement test to the
drift guard that already exists (`pipeline/example_scripts_drift_test.go`).

### 2. Two child-pipeline runners, already drifted

`SubgraphHandler.buildSubgraphChildEngine` (`pipeline/subgraph.go:303-325`)
threads the parent's run identity, branch scope, inputs and working dir into
the child engine. `ManagerLoopHandler.buildChildEngine`
(`pipeline/handlers/manager_loop.go:485-509`) does not: no
`inheritedRunIdentityOpts`, no `inheritedBranchScopeOpts`, no
`PrepareForExecution`, no `injectSubgraphParams` / `bindSubgraphInputs`, and
`resolveChildGraph` passes `""` as the working dir (`manager_loop.go:470`).
So a manager-loop child mints a fresh run ID (#657) and loses branch scope
(#734) and the #814 working_dir fix. The fix is one shared `runChildGraph`
used by both. (pipeline-handlers S1)

### 3. No choke point for events and outcomes

- `Engine.emit` (`pipeline/engine.go:793-798`) stamps `BundleIdentity` but
  **not `RunID`**, so 53 call sites assign `RunID:` by hand and handlers
  carry a `stampRunID` helper of their own — while two comments say the
  engine stamps it. Handler-emitted events are only attributable because of
  that fallback. (pipeline-core O-emit)
- Outcome construction is hand-rolled in `pipeline/handlers`: 6 guard-flag
  maps, 7 `WriteStageArtifacts` tails, 22 inline event emissions with no
  shared `emitEvent` helper (pipeline-handlers D2/D3).
- `agent` writes `EventError` 14 different ways; 6 of the 14 are invisible to
  `formatErrorLine` and 12 omit `Event.Turn`. (agent X-1/K-1)

**Remedy**: stamp `RunID` in `Engine.emit` and delete the 53 assignments;
add `baseOutcome`/`writeStage`/`emitEvent` helpers; one `emitError` helper in
`agent`.

### 4. Four provider adapters that drift

`llm` hosts some shared adapter primitives (`stream_idle.go`,
`provider_options.go`), but stops short of the rest:

- **Four SSE read loops, two implementations.** `anthropic`, `openai`,
  `google` use `bufio.NewReaderSize` + `llm.ReadSSELine` + `ClassifySSERead`;
  `openaicompat/adapter_stream.go:101-113` still uses `bufio.NewScanner` with
  a 1 MiB cap plus its own `streamProgressReader` and error classifier — so
  the #573 oversized-SSE-line truncation is **still live for openai-compat**,
  and `stream_idle.go:82-85`'s claim that it is "the single read primitive
  every adapter uses" is false. (llm F1)
- **The HTTP envelope is duplicated 4×** (~170 LOC each: options, key trim,
  `Complete`, `Stream`, `streamClient`, `buildStreamBody`, `parseSSE`). (llm F2)
- **Three different in-stream error classifiers**: anthropic/google 429
  usage-limit text does not become `UsageLimitError`, while openai's does.
  (llm F27)
- ~300 lines of the same adapter tests are copied per provider (llm F11), and
  `openaicompat.WithExtraHeaders` — the custom-gateway adapter — is missing
  entirely (llm F4).

**Remedy**: one `llm.SSEEventLoop`, one provider stream-error classifier, one
phrase table, a shared `internal/llmtest` harness, `const providerName` per
package.

### 5. The exported surface is far bigger than the documented one; layering leaks

Exported declarations not referenced by non-test code outside their own
package (approximate, from the audit): `pipeline` 232 exported / 109
unreferenced outside, `pipeline/handlers` 108 / 49, root `tracker` 126 / 38.
`docs/api-stability.md` documents a small fraction of that; `registry.go`'s
exported constructors and options are effectively public API with no contract.

Layering reach:

- `pipeline` imports `agent` and `llm` (for `agent.Event`,
  `agent.SessionResult`, `llm.Usage`) — the implicit shared kernel has no
  package of its own.
- `llm` imports the app's `internal/diag` (`llm/pricing.go:9,290`,
  `llm/anthropic/adapter.go:17,142-150`, one direct `os.Getenv("TRACKER_DEBUG")`).
- `pipeline/handlers` imports `agent/tools/sprintwriter`
  (`backend_native.go:15,212-224`) — a workflow-specific tool inside the
  generic `agent/tools` tree, promoted by the native backend.
- `transport/chatops` claims to be transport-neutral but ships Slack mrkdwn,
  `@trackerbot` copy and `<@BOTID>` parsing (53 lines) — `trackerchat` prints
  Slack help text in a terminal (tui-transport F1.1).
- `tui` depends on `pipeline/handlers`' prompt delimiter (see §1).

### 6. The complexity ratchet shapes the code as much as the code shapes it

- `scripts/complexity/gate.sh` measures **raw lines** (comments included), so
  comment-heavy files hit the 500-line cap and 26 of 100 `pipeline` prod files
  are now under 60 LOC (pipeline-core O5).
- Seven `pipeline/handlers` files are pinned at their baseline ceiling with
  **zero headroom** (`codergen.go` 945, `manager_loop.go` 850, `human.go` 666,
  `backend_acp.go` 593, `backend_acp_client.go` 592, `tool.go` 564,
  `autopilot.go` 544) — any fix there needs a compensating extraction first
  (pipeline-handlers X1).
- `cmd/tracker-conformance` is **excluded** from the gate
  (`scripts/complexity/gate.sh:26`, `Makefile:148,158`), leaving its 1,111-line
  `main.go` the only ungated prod file; `cmd/tracker-swebench/analyze.go`
  (1,139) is baseline-grandfathered holding five concerns. (other-tools F1/C1)
- `make ci` and CI are two hand-kept gate lists (§1).

**Remedy**: count non-comment lines, break the ceiling files with pure moves,
un-gate the conformance harness.

### 7. Duplicated utilities across packages

Small helpers copied instead of shared:

- Seven copies of "resolve a path, prove it stays under root" in `agent`
  (`GrepSearchTool.safePath`, `safePatchPath`, `withinDir`, `isSubpathOf`,
  `sprintPathWithin`, `exec`'s own, …) — ~120 LOC removable (agent S-2).
- `writeFile` / `writeSprintFile` byte-identical (agent D-1).
- `ExecCommand` duplicates `ExecCommandWithLimit`'s setup; the capped exec is
  reached from `pipeline/handlers/tool.go:457` by type-asserting
  `*LocalEnvironment` because `ExecutionEnvironment` is too narrow
  (agent S-3/S-4).
- Three `Graph` clones; `InjectParamsIntoGraph` (`pipeline/expand.go:370-401`)
  drops `Inputs`, `ElseTarget`, `LintWarnings` — see the bug list.
- Run-dir prefix matching twice (`pickRunDirMatch` / `findRunDirMatchLib`);
  `isExplicitFilePath` + `buildPipelineNotFoundError` byte-identical across
  root and CLI; `maskKey`, `newGateID`, `isContextError` each defined twice.
- The credential env filter exists twice and has diverged (`OPENROUTER_API_KEY`
  only in `backend_acp_env.go:26`) (pipeline-handlers D1).
- Five copies of textarea construction and two of the review size clamp in
  `tui` (tui-transport F2.2); bot/REPL wiring helpers duplicated between
  `cmd/trackerbot` and `cmd/trackerchat` (F2.5).

### 8. Dead, stale, or contradicted code and docs

- `pipeline.ParseDOT` is the only parser the CLI `parse`/`validate`/`run`
  use (deprecated; other-tools).
- `llm.Response.Warnings` and `llm.Usage.Raw` are never populated; exported
  `ErrorFromOpenAICode` has zero references (llm F7/F8).
- `tui`'s `NodePhase` + 7 consts + `GetPhase`/`PhaseElapsed`, `SetFocusedNode`,
  `ProgressTracker.startedAt` are dead; `View` mutates state; the history
  pane never resizes (tui-transport F4.1-F4.3, F3.5).
- `--from` and `--resume-no-rewind` (`cmd/tracker/flags.go:341-342`) have no
  row in `printUsageAll` and no gate checks flag-help coverage (root-cli D8).
- Comments that contradict the code: `Engine.emit` "stamps RunID";
  `stream_idle.go:82-85` "single read primitive every adapter uses";
  `scripts/shell/pipe-stress.bash:21` cites a nonexistent
  `make test-scripts-stress`; `list-handlers` hardcodes 10 names with a
  comment pointing at a nonexistent `shapeHandlerMap` (other-tools).
- `make doctor` grades the non-embedded `manager_loop_demo.dip`, skips the
  embedded `deep_review.dip`, and runs `dippin doctor` twice per file
  (examples-shell).

---

## Latent bugs surfaced (fix first — independent of any refactor)

These are real behaviour defects the audit found. Each wants a failing test
first, then the small fix.

1. **`else ->` routing is dead inside every subgraph.** `InjectParamsIntoGraph`
   (`pipeline/expand.go:370-401`) builds a `Graph` literal that omits
   `Inputs`, `ElseTarget`, `LintWarnings` (compare `cloneForExecution`,
   `pipeline/graph.go:223-238`), and `subgraph.go:145` runs the child from
   that clone — a subgraph child's section-level `else` target is lost.
   Fix: one `Graph.clone()` shared by both. (pipeline-core 1.1)
2. **Manager-loop children mint a fresh run ID** and lose the #734 branch
   scope and the #814 working_dir (missing child-engine options —
   `manager_loop.go:485-509`; see §2).
3. **openai-compat still truncates >1 MiB SSE lines** (`bufio.Scanner` +
   1 MiB cap, `openaicompat/adapter_stream.go:102-103`) — the #573 defect
   survives there. (llm F1)
4. **anthropic / google in-stream usage-limit text is misclassified** — no
   `UsageLimitError`, unlike openai (llm F27).
5. **`Engine.emit` does not stamp `RunID`**, so any event emitted without a
   manual `RunID:` has none (see §3).
6. **`agent/format.go:90`'s `"grep"` case can never match** (`grep_search`
   is the real name) and 6 of the 14 `EventError` emissions are invisible to
   `formatErrorLine` (agent X-1/S-1).
7. **Production `time.Sleep` in `tui`** (used as a render race workaround) and
   the CLI transport silently drops the free-text "other" answer on choice
   gates (tui-transport F5.1/F5.3).
8. **`scenario-extraction/RunScenarios.sh:4` re-introduces the #646
   zero-scenario pass** — its empty-set guard tests `ls -A .scratch/` rather
   than `pass+fail == 0`, so a WriteScenarios that produced no scenario files
   can still print `scenarios_pass`. Its graph edge also compares the whole
   stdout with equality (`scenario-extraction.dip:62-63`: `ctx.tool_stdout =
   scenarios_pass`) while the script prints a `Results: …` line before the
   marker, so even a genuine pass never matches and always falls through to
   `FixScenarioFailures`. Fix both the guard and the operator (`endswith`,
   as the sibling copies use). (examples-shell F2.3)

---

## Prioritised plan

### Wave 1 — small, low-risk, do first (S)

| # | item | slice | cost | why now |
|---|---|---|---|---|
| 1 | `Graph.clone()` shared by both clones (fixes #1 in the bug list) | pipeline-core 1.1 | S | latent bug + removes the drop-on-clone class |
| 2 | `Engine.emit` stamps `RunID`; delete the 53 manual stamps — but keep `stampRunID` for handler-originated events, which bypass `Engine.emit` (`HumanHandler.emit`, `human_gate_events.go:78-88`), or route them through a run-aware stamper; fix the stale comment that says `Engine.emit` stamps it | pipeline-core | S | one edit, event attribution |
| 3 | One child-pipeline run path (`runChildGraph`) for subgraph + manager_loop | handlers S1 | M | fixes the run-ID bug and five missing options in one edit |
| 4 | `baseRunConfig()` for `run`/`runTUI`; the CLI's `llm_client_needs.go` policy copy can go only if `runTUI`'s early client resolution (`run.go:353-370`, needed for native autopilot) is preserved | root-cli 1/2 | S | 18 fields wired in one place; one policy owner |
| 5 | Open-enum status literals → `pipeline.Outcome*` + `TerminalStatus` helpers | root-cli K1/K2 | S | the repo's own §2 rule |
| 6 | Merge the two billing/exhaustion phrase tables + one contains-any — keep the context-specific rules (`isExhaustionText` deliberately excludes bare `quota exceeded` for a retryable Gemini 429 per-minute limit; `billingSignals` includes it) | llm F10 | S | one edit point for quota wording |
| 7 | One provider stream-error classifier (anthropic/google usage-limit becomes `UsageLimitError`) | llm F27 | S–M | closes a real misclassification |
| 8 | Tool-name tables → exported consts / capability interfaces + agreement test | agent S-1 | M | fixes the dead `"grep"` case + drift pin |
| 9 | One `emitError` helper; `formatErrorLine` renders `Text`; carry `Turn` | agent K-1/X-1 | S | 6 error events become visible |
| 10 | One credential env filter (resolve the `OPENROUTER_API_KEY` asymmetry) | handlers D1 | S | security-adjacent duplication → one diff |
| 11 | Prompt/script copy sets added to the drift guard; reconcile the 22 drifted prompts; fix `RunScenarios.sh` | examples-shell 1/2 | S | stops the 30% prompt drift; closes #646 regression |
| 12 | Pull Slack copy out of `transport/chatops` (`Renderer` seam) | tui-transport 1 | S | `trackerchat` stops printing Slack text |
| 13 | One gate-prompt delimiter constant (`handlers.GatePromptSeparator`) | tui-transport 2 | S | removes a silent cross-package private protocol |
| 14 | Unify the gate lists (Makefile ↔ ci.yml, one Go-file scope), un-gate conformance, complexity counts code lines | examples-shell 3 / other-tools 4 / pipeline-core 5 | S | the gates become the same set; stops prose-driven splits |
| 15 | Shared per-instance log schema in `tracker-swebench` | other-tools 1 | S | writer/reader drift + dead `patch_lines` |

### Wave 2 — seam extractions (M)

- **llm**: one `SSEEventLoop` (move openaicompat off `bufio.Scanner`), shared
  adapter HTTP envelope helpers, shared `internal/llmtest` harness, per-package
  `providerName` const, `openaicompat.WithExtraHeaders`.
- **engine**: `loopResult` return instead of 4-value tuples; one validation
  entry point (`ValidateAll`); `attrs.go` key constants for the stringly-typed
  attribute seam; `UsageSummary` addition in one place.
- **handlers**: one outcome-construction choke point (`baseOutcome`/`writeStage`
  /`emitEvent`); break the seven ceiling files with pure moves
  (`interviewer.go`, `autopilot_prompt.go`); one path-containment helper;
  `ExecCommand` → `ExecCommandWithLimit(…, 0)` + `LimitedExecutor` capability;
  interviewer/completer test helpers.
- **tui**: collapse the `Runner`'s four mutex+map registries into one
  `threadRun` map; split the 927-line modal; delete dead state.
- **agent**: move `localize.go` (540 LOC, one caller) to its own package;
  split `tools/completer.go`; promote `sprintwriter` out of `agent/tools`;
  one path resolver.
- **root/CLI**: one run-dir resolver + `DefaultRunsDir`; derive `--help-all`
  from the FlagSet + a flag-help coverage gate.
- **other tools**: split `analyze.go` / `conformance/main.go` by concern; one
  conformance request/error layer; one provider env table.

### Wave 3 — structural (L)

- Shrink the exported surface of `pipeline` / `pipeline/handlers` toward the
  documented `docs/api-stability.md` surface (unexport or move behind a
  capability interface); give the shared kernel (`Event`, `Usage`,
  `SessionResult`) a package of its own so `pipeline → agent` is not needed;
  detach `llm` from `internal/diag`.
- Retire the `.dot` second authority (start with the 10 zero-reference files);
  reconcile the dotpowers/megaplan prompt family.
- Move the `transport/chatops` boundary to be genuinely transport-neutral and
  move `sprintwriter` / any workflow-specific tools out of `agent/tools`.

---

## Per-slice top proposals (index)

| slice | top proposal | cost |
|---|---|---|
| pipeline-core | one `Graph.clone()`; `emit` stamps RunID; `loopResult`; one validation entry; ratchet counts code lines | S |
| pipeline-handlers | one child-pipeline run path; break the seven ceiling files; outcome choke point; one credential filter; shared test helpers | M |
| agent | tool-name tables → capability interfaces; `emitError`; one path-containment helper; `ExecCommand` unification; split the grab-bag files | M |
| llm | one SSE read loop; one stream-error classifier; one phrase table; `internal/llmtest`; per-adapter const + shared transport helpers | M |
| root + CLI | `baseRunConfig`; drop the CLI's LLM-client policy copy; status literals; run-dir resolver; derive `--help-all` from the FlagSet | S |
| tui + transport | pull Slack copy out of `chatops`; one gate-prompt delimiter; collapse `Runner`'s four registries; de-duplicate gate-UI helpers + split the 927-line modal; delete dead TUI state | S |
| other tools | shared instance-log schema; kill the duplicate provider/error tables; split `analyze.go`/`conformance main.go`; un-gate conformance; conformance request layer | S |
| examples + shell | lock the prompt/script copies in the drift guard; fix `RunScenarios.sh` + unify markers; one gate list; retire zero-ref `.dot`s; one `bump_counter` contract | S |
