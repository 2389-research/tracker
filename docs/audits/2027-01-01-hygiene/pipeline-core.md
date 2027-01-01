# Hygiene audit — pipeline-core

Read-only audit of the engine core of `2389-research/tracker` at main `9e05ceab`
(clean tree). No files were modified.

## Scope

| | |
|---|---|
| Files | 100 prod `.go` files in `pipeline/` (excluding `pipeline/handlers/`, excluding `*_test.go`) |
| LOC | 21 235 total — 6 431 comment (30.3 %), 1 626 blank, 13 178 code |
| Functions | 884 (mean ≈ 15 LOC; longest 94 LOC) |
| Tests read for seam context | 142 files, 42 088 LOC (2.0× prod), 139 internal (`package pipeline`), 3 external |
| Exported surface | 368 exported declarations; 171 (46 %) unreferenced outside `./pipeline`; 56 unreferenced outside `package pipeline` itself |
| Deps | `agent` (4 files), `llm` (3), `agent/exec` (1), `internal/diag` (3). One-way: `agent`/`llm` never import `pipeline` |
| Complexity baseline | 43 `pipeline*` entries in `scripts/complexity/baseline.txt` (10 filesize, 33 cyclo/cognitive) |

Overall: this is disciplined code — no exact-duplicate function bodies anywhere in
the slice, no dead exports, one shared condition parser, and mechanical parity
guards for the activity-log schema (`tracker_events_parity_test.go`). The findings
below are about a few real drift seams, not rot.

---

## 1. Seams & structure

### 1.1 P1 — Three graph-clone implementations, and one of them silently drops 3 fields

`Graph` has 14 fields (`pipeline/graph.go:31-91`). It is deep-cloned in **two**
hand-written places, and the second one is incomplete:

- `pipeline/graph.go:223-263` `cloneForExecution` — copies Name, Nodes, Edges,
  Attrs, StartNode, ExitNode, NodeOrder, `Inputs`, `ElseTarget`, DippinValidated,
  `LintWarnings`, and rebuilds adjacency.
- `pipeline/expand.go:371-382` `InjectParamsIntoGraph` — copies 8 of those 11:
  **drops `Inputs`, `ElseTarget`, `LintWarnings`**.

`InjectParamsIntoGraph` is on a live execution path: `SubgraphHandler.Execute` →
`injectSubgraphParams` (`pipeline/subgraph.go:145`) → `PrepareForExecution`
(`pipeline/subgraph.go:80`) → child engine. So a subgraph node whose graph relies on
the section-level `else ->` default loses `ElseTarget` before the child engine runs,
and `Graph.ElseRoute` (`pipeline/graph.go:288`) returns false from then on — the
`else` route is dead inside every subgraph. `LintWarnings` is likewise dropped from
any validated clone.

Why this smooths development: one `Graph.clone()` (or a `cloneWith(mutate func(*Graph))`)
means a new `Graph` field is added in exactly one place instead of three, and the
"3 fields quietly lost" class of bug stops recurring.

### 1.2 P2 — `Engine` is a 23-field god struct whose configuration arrives three different ways

`pipeline/engine.go:87-119` — 23 fields mixing: run policy (`resumePolicy`,
`answerFlags`, `resolveStylesheet`), child-engine inheritance (`inheritedRunID`,
`inheritedArtifactDir`, `inheritedBranchScope`, `inheritedBranchIndex`), derived
caches (`restartScopes`), injected collaborators (`backendResolver`, `budgetGuard`,
`steeringCh`, `registry`, `eventHandler`).

Its construction is split across four files with no single home:

- `pipeline/engine_options.go` (104 LOC, 12 `With*` options — self-described as "the
  functional options (With...) that configure an Engine")
- `pipeline/backend_resolver.go:104` — `WithBackendResolver`, elsewhere
- `pipeline/engine_resume.go:41` — `WithResumePolicy`, elsewhere
- `pipeline/subgraph.go:226,241` — `WithInheritedRunIdentity`, `WithInheritedBranchScope`, elsewhere

and the four `inherited*` fields are *also* set by direct field assignment
(`pipeline/subgraph.go:228-229,246-247`) — bypassing the options that exist for them.

Why this smooths development: a new per-run knob needs one obvious place to land.
Grouping the inheritance quartet into one `inheritedIdentity` struct would also cut
4 fields to 1 and remove the "mirror the last with* option" copy-paste
(pattern already visible in `inheritedBranchScopeOpts`, `pipeline/subgraph.go:255`).

### 1.3 P2 — `pipeline` imports `agent` + `llm`, but only through the observability seam

Layering is clean (no cycle) and narrow: 6 of 100 files reach outward —
`backend.go:16` (`agent.SessionResult`, `AgentBackend`), `events_buffered.go:316-339`,
`events_jsonl.go` + `events_jsonl_entry.go` (`agent.Event`, `llm.Usage`,
`llm.TraceEvent`), `runusage.go:248` (`llm.IsPriced`), `git_artifacts.go:467`
(`agent/exec.FilterSensitiveEnv`).

The remaining `internal/diag` usage (3 files) is the only other internal dep.
Assessment: acceptable. The one awkward edge is `pipeline` owning ~2 100 LOC of
*agent/LLM event serialization* (`events.go` 444, `events_jsonl.go` 461,
`events_jsonl_entry.go` 326, `events_buffered.go` 346, `events_gate.go` 183,
`events_jsonl_snapshot.go` 153, `events_logger.go` 66, `events_backend.go` 69,
`events_jail.go` 27, `events_jsonl_gate.go` 40 = **2 115 LOC, 10 % of the slice**),
which is the reason `pipeline` must know `agent.Event`'s shape at all. It is a
cohesive sub-module living in the wrong package: it could move to
`pipeline/obs` (or `internal/activitylog`) without touching engine logic, leaving
`pipeline` dependent on `agent`/`llm` only via `backend.go`.

### 1.4 P3 — Deprecated DOT path still in the core package and still a direct dependency

`pipeline/doc.go:12-15` says DOT "is deprecated, will be removed in v1.0. Use
ParseDOT for backward compatibility only." Yet `pipeline/parser.go` (229 LOC,
`gographviz.Parse/Analyse`, `dotCollector`, `var _ gographviz.Interface` at
`parser.go:229`) and `pipeline/parse_dot_source.go` (20) live in `package pipeline`,
and `github.com/awalterschulze/gographviz v2.0.3+incompatible` is a **direct**
require in `go.mod:5` (the only direct dep outside the second require block, i.e.
the only "top-level" dep).

Moving DOT support to `pipeline/dot` (or an internal package) makes the removal a
one-line delete and unblocks dropping the dependency; today `dotCollector` and
`copyAttrs` (`parser.go:220`) are reachable from every file in the package.

### 1.5 P3 — Exported surface is unguarded and 46 % unused outside the package

`api_surface_test.go:24-46` pins the exported identifiers of the **root** `tracker`
package only (`docs/api-stability.md` §1: "the root package is the one supported
embedding surface"). `pipeline` exports 368 declarations, of which 171 (46 %) have
no reference outside `./pipeline`, and 56 have no reference outside `package
pipeline` at all (only `pipeline/handlers` and the package's own tests use them) —
e.g. `ParseCondition` (`condition_ast.go:49`), `ShapeToHandler` (`graph.go:23`),
`ExpandGraphVariables`/`GraphVarMap` (`transforms.go:43,25`), `SecureRunLockPath`
(`run_lock.go:21`), `ValidPreflight` (`git_preflight.go:32`), `MaterializeWorkflow`
(`workflow_materialize.go:119`).

Combined with 139/142 test files using `package pipeline` (only 3 external), nothing
pins or exercises the boundary. A cheap guard — copy `api_surface_test.go` to a
`pipeline` golden, or simply mark the intended-external set — turns "is this export
needed?" from a judgement call into a diff.

### 1.6 P3 — The 500-line ratchet counts comments, so prose drives file splits

`scripts/complexity/gate.sh:79` uses `wc -l`. Comment density in the files that
breach 500:

| file | total | comment | code | comment % |
|---|---|---|---|---|
| `git_preflight.go` | 760 | 331 | 397 | **43.6 %** |
| `engine.go` | 808 | 276 | 465 | 34.2 % |
| `engine_run.go` | 919 | 232 | 624 | 25.2 % |
| `node_config.go` | 602 | 166 | 383 | 27.6 % |
| `dippin_adapter.go` | 872 | 224 | 590 | 25.7 % |

Five files say so in their own ABOUTME (`engine_options.go:2`, `node_config_parse.go:2`,
`snapshot.go:2`, `terminal_emit.go:2`, `engine_resume.go:17`) — "split out of X to keep
that file under the size gate". The result: **26 of 100 prod files are < 60 LOC**,
including `node_config_parse.go` (18 LOC — one 12-line `parseBoolAttr`),
`node_config_split.go` (26 LOC — one `splitCommaNoEmpty`), `engine_resume_paused.go`
(19), `engine_initctx.go` (23), `engine_handler_error.go` (37), `events_jail.go`
(27), `terminal_status.go` (38), `events_jsonl_gate.go` (40).

The ratchet sets a 500-line cap while the baseline averages ~1 200 comment lines per
breaching file, so the *only* way to land new logic in a hot file is to create an
18-line file. Measuring code lines (or excluding `//`) would keep the same protection
without the fragmentation and without punishing the documentation style the repo
otherwise enforces.

### 1.7 P3 — `HandlerRegistry` is a 4-method map; `Graph` freeze is half-enforced

`pipeline/handler.go:104-140`: `NewHandlerRegistry/Register/Has/Get/Execute` — thin
wrappers over `map[string]Handler` (fine as a seam, but `Has` + `Get` +
`Execute` give three ways to ask the same question; `validate_semantic.go:55` uses
`Has`, engine uses `Execute`).

`pipeline/graph.go:110-112,164-166`: `AddNode`/`AddEdge` become **silent no-ops** on a
finalized graph, while `Nodes`/`Edges` stay public and directly mutable — the comment
at `graph.go:87-90` admits this is deferred ("Hiding the public Nodes/Edges fields to
close direct-field mutation is deferred"). A caller that builds a graph after
`PrepareForExecution` gets no error and no node.

---

## 2. Duplication

### 2.1 P1 — `UsageSummary` field-by-field addition written four times

- `pipeline/trace.go:174-192` `foldStatsIntoSummary` — 7 `+=` + SessionCount +
  Estimated + provider loop
- `pipeline/trace.go:271-286` `foldChildUsageIntoSummary` — the same 8 `+=` + flag +
  provider loop
- `pipeline/trace.go:245-256` `ProviderUsage.plus` — the same 8 fields + `||`
- `pipeline/budget.go:385-395` `cloneUsageSummary` — a 4th copy of the field list

Adding one usage dimension (there have been several: reasoning, cache-read,
cache-write, estimated, session-count) means editing 4 sites
(`SessionStats`→`ProviderUsage`→`UsageSummary` mapping in
`trace.go:196-219` is a 5th). One `func (s *UsageSummary) addCounts(in counts)`
plus `ProviderUsage.plus` delegating to it collapses 1, 2 and 3.

### 2.2 P2 — `copyStringMap` has three copies

`pipeline/expand.go:437` (`copyStringMap`), `pipeline/parser.go:220` (`copyAttrs` —
byte-identical body, different name), `tracker_simulate.go:255` (`copyStringMap`,
outside this slice but the same package-level helper). Two names for one behaviour in
one package is the drift vector; pick `copyStringMap` and delete `copyAttrs`.

### 2.3 P2 — `not ` prefix stripping has three implementations with three semantics

`pipeline/condition.go:91-99` (recurses — handles `not not x`),
`pipeline/validate_semantic.go:138-142` (strips **once**),
`pipeline/validate_vars_refs.go:125-128` (loops, `for HasPrefix`).
All three claim to describe the same dialect. `not not a = 1` validates differently
from how it evaluates. A single `stripNot(clause) (inner string, negated bool)` used
by all three (evaluation folds the bool into its own recursion) removes the
divergence risk.

### 2.4 P2 — `filterBundleLintNoise` and `filterBundleLintWarnings` are a lockstep pair

`pipeline/dipx_load.go:131-144` filters `[]validator.Diagnostic` on `DIP126`;
`pipeline/dipx_load.go:146-163` filters the already-formatted `[]string` by prefix —
its own comment says the two must "stay[] in lockstep". The pair exists only because
`LoadDippinWorkflowFromIR` formats warnings inside the loader
(`pipeline/dippin_load.go:109`, using `formatLintWarnings`, `dippin_load.go:124`)
instead of letting the caller filter the diagnostics first. Threading a
`dropCodes` set (or returning diagnostics unformatted) deletes 16 LOC and the
lockstep contract.

### 2.5 P2 — The `tool_command` safe-key list is spelled in three places

`pipeline/expand.go:12-24` (`toolCommandSafeCtxKeys` map, keys as raw literals that
duplicate `ContextKeyOutcome`, `ContextKeyPreferredLabel`,
`ContextKeyHumanResponse`, `ContextKeyInterviewAnswers`, `ContextKeyBranchID` from
`context.go:15-127`), `pipeline/expand.go:197` (the same five names in the error
text), `pipeline/handlers/declared_writes.go:47` (the same five again in a different
error message). Adding a safe key means editing a map and two prose strings; building
the error text from the map (sorted) makes the list single-source.

### 2.6 P3 — Attribute keys are 118 raw string literals; the 4 constants follow 2 conventions

`Attrs["..."]` appears with 118 distinct keys read and 96 written across
`pipeline/` + `pipeline/handlers/`. Only four keys have constants, and they disagree
on naming:

- prefix style: `AttrDeterministicRestartLimit` (`restart_limit.go:13`),
  `AttrWritablePathsMode` (`writable_paths_mode.go:14`)
- suffix style: `WorkflowDirAttr` (`workflow_materialize.go:25`),
  `WorkflowBuiltinAttr` (`workflow_materialize.go:31`)

The writer (`dippin_adapter.go`, 58 distinct keys) and the readers
(`node_config.go`, `validate_semantic.go`, handlers) agree only by convention; a
typo is caught by tests at best. An `attrs.go` of key constants (or a table used by
the adapter and the validator) is the single highest-leverage seam in the slice for
new-workflow-feature velocity.

### 2.7 P3 — `CommitNode` re-takes two fields it already has via `TraceEntry`

`pipeline/git_artifacts.go:144` `CommitNode(nodeID, handler, status string, entry
*TraceEntry)`; the only caller (`pipeline/engine_run.go:15-27`) computes `handler`
and `status` by pulling them back out of the same `traceEntry` it then passes in.
`CommitNode(nodeID string, entry *TraceEntry)` is the honest signature.

### 2.8 P3 — Four copies of the secure-file-open recipe (3 in this slice)

`capture_write.go:26-52` is the shared helper, but three sites re-implement
"O_NOFOLLOW open + force chmod 0o600/0o700 because OpenFile's mode only applies at
creation": `events_jsonl.go:105-119`, `events_jsonl_snapshot.go:65-106`,
`checkpoint.go:339` (plus `workflow_materialize.go:285` for the O_EXCL variant). The
comments explaining *why* the chmod is needed are themselves duplicated three times,
which is how the two drift apart later.

### 2.9 P3 — Handler names are 21 raw literals

`"codergen"`, `"tool"`, `"subgraph"`, `"wait.human"`, `"parallel.fan_in"` etc. appear
as literals 21 times in `pipeline/` prod (e.g. `graph.go:8-18` shape map,
`graph.go:141-151` diamond overrides, `node_config.go`), with no shared constants —
so the adapter, the shape map, the validators and the engine agree by string.

---

## 3. Complexity hotspots

Method: 884 functions, mean ≈ 15 LOC, longest 94 LOC — function length is not the
problem. The hotspots are *files* and *structs*, and the baseline quantifies them.

### 3.1 P2 — `git_preflight.go` is the complexity outlier (760 LOC, 43.6 % comments)

Baseline entries: `Preflight` cyclo 21 / cognitive 26 (`git_preflight.go:77`),
`safetyLatches` cognitive 24 / cyclo 15 (`git_preflight.go:482`, 94 LOC — the longest
function in the slice), `runAutoInit` cyclo 10 / cog 12 (`:379`), `checkGit` cog 10
(`:719`).

`safetyLatches` alone carries four distinct behaviours with long inline remediation
prose (latch messages are 300+ char literals inside the control flow at `:498`,
`:511`, `:569`), and `Preflight` re-checks `ctx.Err()` three times (`:123,141,156`)
around a 4-step pipeline of probes. Two concrete seams: extract the latch messages
into the existing `build*Message` family (`:180,201,226,256` already do this for
three other errors — the latches are the inconsistent hold-outs), and fold the
repeated `ctx.Err(); if err != nil` into a small guard helper.

### 3.2 P2 — `Engine` method sprawl across 16 files / 4 402 LOC

`engine*.go` = 16 files. Largest: `engine_run.go` 919, `engine.go` 808,
`engine_edges.go` 458, `engine_checkpoint.go` 381, `engine_restart_failfast.go` 358,
`engine_resume.go` 299, `engine_restart_scope.go` 294. `engine_run.go` is a grab-bag
covering five unrelated concerns: WIP/git emission (`:15-148`), checkpoint save
(`:149-172`), budget (`:173-268`), engine init (`:291-421`), node prep/exec
(`:456-550`), outcome application (`:551-638`), retry handling (`:639-835`), exit
handling (`:858-919`).

`runState` (`engine_run.go:215-264`) is a 12-field mutable carrier passed as an
argument to **84 signatures** across 18 files alongside `*Engine` — the
"Engine + runState + (nodeID, execNode, traceEntry)" parameter train is everywhere
(`handleRetryExhausted(s, currentNodeID, execNode, traceEntry)` → 4 params,
`finishNode` → 8 params at `engine.go:364`).

Cheapest seam: give `runState` the methods (it already owns the data; `result()` at
`engine_run.go:269` is precedent), which drops one parameter from ~40 signatures.

### 3.3 P2 — Four-value tuple returns, with inverted orders, where `loopResult` already exists

`engine.go:151-157` defines `loopResult{action, nextNodeID, result, err}` and the
main loop consumes it. But five helpers return the raw tuple instead, and two of them
order it `(bool, string, ...)`:

| site | signature |
|---|---|
| `engine_run.go:639` `handleRetry` | `(string, bool, *EngineResult, error)` |
| `engine_run.go:663` `handleRetryWithinBudget` | `(string, bool, *EngineResult, error)` |
| `engine_run.go:728` `handleRetryExhausted` | `(string, bool, *EngineResult, error)` |
| `engine_restart_failfast.go:268` `handleLoopRestart` | `(string, bool, *EngineResult, error)` |
| `engine_restart_failfast.go:343` `abortDeterministicRestart` | `(string, bool, *EngineResult, error)` |
| `engine_run.go:858` `handleExitNode` | **`(bool, string, *EngineResult)`** |
| `engine_exit_rejection.go:136` `handleGoalGateRetry` | **`(bool, string, *EngineResult)`** |
| `engine_run.go:714` `resolveRetryFallback` | `(string, bool, bool)` — two bools |

Every call site unpacks `target, again, res, err` positionally (e.g.
`engine_run.go:698-701`) while `handleExitNode` callers unpack `done, next, res` — one
transposition is a silent routing bug. Returning `loopResult` (whose `loopAction`
already encodes continue/break/return) makes the two orders impossible.

### 3.4 P3 — `PipelineEvent` is a 23-field tagged union with 11 single-event payloads

`events.go:302-380`: 23 fields, 11 of which are pointers documented as "non-nil for
EventX" (`Decision`, `Cost`, `Truncation`, `Marker`, `Route`, `ToolTimeout`, `Jail`,
`BackendResolved`, `AutoStatus`, `Gate`, `Override`, `Snapshot` actually 12).
Adding an audit event touches: the event-type const (`events.go:1-21` has 21), a
field here, a field on `jsonlLogEntry` (98 fields, `events_jsonl_entry.go:11`), an
`apply*Fields` helper, and the payload type. `Snapshot` — the largest payload, built
only on `EventPipelineStarted` (`snapshot.go`) — is a clear first candidate to put
behind an `any`/`Payload` field, which would prove the pattern for the other 11.

### 3.5 P3 — `Checkpoint` is 20 fields and the on-disk schema has no version

`checkpoint.go:16-127`: run identity, routing replay (`EdgeSelections`), gate state
(`GateStates`), memoization (`MemoEntries`), WIP refs, bundle identity, resolved
backend, override list, halt point, paused gates, prior usage. Every field's
doc-comment ends "omitempty keeps pre-#NNN checkpoints byte-identical", and
compatibility is handled by presence-sniffing plus one-way migration
(`checkpoint_gate.go:250-256 migrateLegacyGateState`, `checkpoint.go:408-421
decodeCheckpoint`).

Meanwhile `run.json` in the same package *does* carry a version
(`runmanifest.go:17-20 RunManifestSchemaVersion`, `:31 SchemaVersion`). Two on-disk
formats, two policies. A `schema_version` on `Checkpoint` would let the next
migration be a switch instead of another `ifstatus == ""` sniff.

---

## 4. Dead / stale

### 4.1 P2 — `Engine.emit` doesn't stamp `RunID`, but two comments say it does

`pipeline/engine.go:793-798`:
```go
func (e *Engine) emit(evt PipelineEvent) {
	if evt.BundleIdentity == "" { evt.BundleIdentity = e.bundleIdentity }
	e.eventHandler.HandlePipelineEvent(evt)
}
```
`RunID` is **not** stamped. Yet `pipeline/context.go:150-152` says handlers emit
"bypassing Engine.emit, which stamps RunID itself", and
`pipeline/handlers/human_gate_events.go:79` repeats the claim. Reality: all 53
`e.emit(PipelineEvent{...})` sites in the engine set `RunID: s.runID` by hand, and
handlers need a helper that lives *outside* this slice
(`handlers/event_runid.go:15` `stampRunID`).

Why this smooths development: `Engine` has no per-run field, which is why the stamp
cannot happen in `emit`. Adding `e.runID` (set once in `initRunState`,
`engine_run.go:306`) and stamping in `emit` like `BundleIdentity` removes 53 manual
assignments, deletes `stampRunID` from handlers, and makes the two stale comments
true.

### 4.2 P2 — Two "full validation" entry points with different, non-overlapping coverage

- `pipeline/validate.go:48` `Validate(g) error` — structural only
- `pipeline/validate.go:58` `ValidateAll(g) *ValidationError` — structural **+**
  `ValidateVariableAvailability` (`validate_vars.go:59`), **no** semantic
- `pipeline/validate.go:81` `ValidateAllWithLint(g, registry)` — structural **+**
  `ValidateSemantic` (`validate_semantic.go:26`), **no** variable availability

Neither `*All*` function is a superset of the other. Consequence in the tree:
`tracker.go:647` (`ValidateSource`, the embedding seam) and
`cmd/tracker-conformance/main.go:898` run `ValidateAll` and never run semantic /
registry checks; `cmd/tracker/validate.go:25`, `cmd/tracker/simulate.go:133`,
`tracker_doctor_pipeline.go:127` run `ValidateAllWithLint` and never run the #505
variable-availability walk. "Is this workflow valid?" has three different answers
depending on the caller.

Collapse to one entry point with the union of both (the comment at `validate.go:61-66`
explains why variable availability is excluded from the *run* path — that argument
does not apply to `validate`/`simulate`/`doctor`).

### 4.3 P3 — `TerminalStatus`'s own doc omits a declared value

`terminal_status.go:5-16` enumerates the known values (success, fail,
budget_exceeded, validation_overridden, paused_billing, paused_gate) and says
"Consumers should use IsSuccess() to classify rather than switching on the raw
string" — but `OutcomeRetry` (`handler.go:17`) is declared as a `TerminalStatus` and
is not in the list. The type is doing double duty: node outcome (`retry`) and run
terminal status (`paused_gate`). Either document `retry` as node-only or split
`NodeStatus` out.

### 4.4 P3 — `TerminalStatus` used in 4 places, plain `string` in 6

`TerminalStatus` typed: `EngineResult.Status` (`engine.go:17`), `Outcome.Status`
(`handler.go:18`), `PauseError.Status` (`pause.go:39`), plus params
(`engine_run.go:858`, `engine.go:522`).
Plain `string`: `TraceEntry.Status` (`trace.go:75`), `MemoEntry.Status`
(`checkpoint.go:131`), `PipelineEvent.OutcomeStatus`/`TerminalStatus`
(`events.go:262,348`), `jsonlLogEntry` (`events_jsonl_entry.go:31,230`),
`RunManifest.TerminalStatus` (`runmanifest.go:50`).

Cost of the split: 14 `string(Outcome…)` casts (`engine.go:313`,
`engine_checkpoint.go:228,301`, `engine_edges.go:73,242`,
`engine_failure_cascade.go:77`, `engine_resume.go:281`, `engine_run.go:827`,
`engine.go:667`, `terminal_emit.go:48,68,118`, …) and comparisons that spell the
value as a literal.

### 4.5 P3 — A live magic string `"partial_success"` that exists nowhere else

`engine_checkpoint.go:228`: `if status == string(OutcomeSuccess) || status ==
"partial_success"`. The literal appears once in code and once in a comment
(`checkpoint_gate.go:46`); it is not a `TerminalStatus` constant, so the gate-outcome
vocabulary ("success"/"fail"/"partial_success", written by the codergen handler) and
the `TerminalStatus` enum overlap without being one type. Naming it (or typing
gate outcomes) removes the last unlabelled value in the routing decision.

### 4.6 P3 — 11 issue-numbered test files that are now just feature tests

`ask_and_execute_routing_646_test.go`, `build_product_pick_900_test.go`,
`build_product_routing_640_test.go`, `failure_cascade_653_test.go`,
`resume_path_708_test.go`, `subgraph_branch_scope_734_test.go`,
`subgraph_event_run_id_718_test.go`, `subgraph_finalize_621_test.go`,
`subgraph_run_identity_657_test.go`, `subgraph_workdir_814_test.go`,
`superspec_routing_646_test.go`. The `_<issue>_` suffix makes it impossible to find
the test for a behaviour by name; the issue number belongs in a comment.

---

## 5. Consistency

### 5.1 P2 — Git subprocess invocation: two harnesses, one of which ignores `ctx`

`git_preflight.go` builds six `exec.CommandContext(ctx, "git", "-C", …, …)` calls,
each with `cmd.Env = gitProbeEnv()` (`:419-420, 432-436, 532-533, 559-560, 675-676,
727-728`). Every other git call in the package goes through `runGitDir`
(`wip_preserve.go:133-142`), which uses `exec.Command` — **no context** — while
`git_artifacts.go` (484 LOC) calls it for `add`, `commit`, `tag`, `update-ref`,
`write-tree`, `commit-tree`.

So the un-cancellable path is the one the *user* waits on (WIP snapshot of a whole
working tree, artifact commits) while the probe path is cancellable. `runGitDir(ctx,
dir, env, args…)` unifies them and makes the artifact/WIP git calls abortable.

### 5.2 P2 — Error wrapping: `%w` is the norm (160 sites), `wip_preserve.go` is the hold-out

`fmt.Errorf` with `%w` — 160 occurrences in the slice; with `%v` — 11, of which 4 are
in `wip_preserve.go` (`:83, 87, 104, 122`), e.g.
`fmt.Errorf("stage working tree: %v (%s)", err, …)`. Those four break
`errors.Is/As` for the WIP path, which is exactly the path that
`escalateWorkPreserve` (`engine_run.go:107`) needs to classify. One-line fix each.

### 5.3 P3 — `time.After` in a retry select leaks the timer until it fires

`engine_run.go:669`: `case <-time.After(backoff):` with a sibling `ctx.Done()` case.
The only timer use in the slice. `t := time.NewTimer(backoff); defer t.Stop()` is the
idiomatic form for a cancellable wait. (The repo's standing "no `time.Sleep`" rule is
respected everywhere else.)

### 5.4 P3 — `dippin_adapter.go` dispatches every IR config type twice

`extractValueNodeAttrs` (`:229-258`, 8 cases, returns `(bool, error)`) and
`extractPtrNodeAttrs` (`:261-284`, the same 8 cases, returns `error`) must both be
edited for every new `ir.NodeConfig` variant, and they disagree on the unknown case
(`(false, nil)` vs `ErrUnknownConfig`). `extractNodeAttrsPtr`
(`:287`) already dereferences; a single switch that normalises pointers first (or a
generics helper) halves the file's dispatch surface.

### 5.5 P3 — `ctx.Err()` guard repeated 3× inside `Preflight`, 7× in the file

`git_preflight.go:123,141,156,544,563,681,749` — the same 3-line block. A `guardCtx(ctx)
error` helper (or checking once per stage) keeps the flow readable; today the copy at
`:141` has different wording from the other two.

---

## 6. Test seams

### 6.1 P2 — No shared graph builder; 1 914 fixture-wiring calls across 142 files

`NewGraph(` 288 sites, `AddNode(` 899, `AddEdge(` 727 in `pipeline/*_test.go`.
`internal/testutil` exists (used by 3 test files) but only holds timing/permission
helpers (`eventually.go`, `permissions.go`, `overlap.go`) — no graph builder. A
`testutil.Graph("start", "exit")…` builder would remove the most-repeated 6-line
blocked in the suite and make graph-shape tests read as intent.

### 6.2 P2 — 139/142 tests are internal, so the public seam is never exercised

Only 3 files use `package pipeline_test`. This is convenient (the tests reach
`runState`, `gitArtifactRepo`, `engine.maxRetries`) but means: (a) the exported
surface has no consumer-shaped test (see §1.5), and (b) an unexport of any of the 56
package-only exports is invisible to the suite. One external smoke test that builds a
graph, runs `NewEngine` + `Run`, and asserts `EngineResult` would pin the real seam.

### 6.3 P3 — Test-only seams already exist and are good; keep extending them

The slice exposes `EngineOption`s and package-level test hooks that avoid heavy
setup: `newBudgetGuardWithClock` (`budget.go:133`) with `Clock` interface
(`budget.go:80-87`), `PreflightConfig.PromptYN`/`Warner` (`git_preflight.go:65-68`),
`setSnapshotNoFollow`-style consts (`snapshot_unix.go:12`), `gitSafeEnv`/
`gitProbeEnv` overridable via `TRACKER_PASS_ENV` (`git_artifacts.go:466`). The
missing equivalent is the **git subprocess runner**: `runGitDir` is a package-level
func, not a seam, so tests either `git init` a real repo
(`git_preflight_test.go` 1 205 LOC, `git_artifacts_test.go` 985 LOC, `mustGitInit*`
helpers) or cannot test the path. A package-level `var runGit = runGitDir` would let
the artifact/WIP tests drop to table tests.

### 6.4 P3 — Duplicated event-capture stubs

`collector` (`events_buffered_test.go:14`), `parkingSink`
(`events_buffered_review_test.go:16`), `overlapSink` (`:174`), `agentCollector`
(`events_buffered_test.go:442`), `humanResponseRecorder`
(`engine_human_response_test.go:15`) — five near-identical `PipelineEventHandler`
recorders, and 10 test files implementing `HandlePipelineEvent` inline. One
`testutil.RecordingHandler` with `Events()`/`Types()` would subsume them.

---

## 7. Seam opportunities (small, reversible)

| # | Seam | Concrete change | LOC touched | Why it smooths development |
|---|---|---|---|---|
| A | One graph clone | `Graph.clone()` in `graph.go`; delete the hand-rolled `&Graph{…}` in `expand.go:371` and `cloneForExecution` field list | ~40 | A new `Graph` field cannot be silently dropped by a clone (§1.1) |
| B | `emit` stamps RunID | add `Engine.runID`, stamp in `emit` like `BundleIdentity`; delete `handlers.stampRunID` | ~20 | 53 manual `RunID:` lines go away; the two stale comments become true (§4.1) |
| C | `loopResult` for engine helpers | return `loopResult` from the 8 handlers in §3.3 | ~60 | kills the `(string,bool,…)` vs `(bool,string,…)` transposition class |
| D | One validation entry point | `ValidateAll(g, registry)` running structural + semantic + var-availability; keep `Validate` as the run-path subset | ~50 | `validate`/`simulate`/`doctor`/embedding all get the same verdict (§4.2) |
| E | `attrs.go` key constants | constants for the ~30 keys used by >1 file; adopt the four existing ones under one naming rule | ~40 + call sites | adapter↔accessor↔validator typos become compile errors (§2.6) |
| F | `UsageSummary.addCounts` | one field-list adder; `foldStats`, `foldChild`, `plus`, `clone` use it | ~40 | one place to add a usage dimension (§2.1) |
| G | `runGit(ctx, …)` | context + env + output in one helper; `git_preflight` and `wip_preserve` both use it | ~60 | artifact/WIP git calls become cancellable; one place to change env posture (§5.1) |
| H | `stripNot` helper | one `not`-prefix stripper for eval + 2 validators | ~15 | removes a semantic divergence between validation and evaluation (§2.3) |
| I | Git runner var seam | `var runGit = runGitDir` (or an interface) | ~5 | artifact/WIP tests stop needing real `git init` repos (§6.3) |
| J | Ratchet counts code lines | `gate.sh`: count non-comment non-blank lines for `filesize` | ~5 (script) + baseline regen | stops 18-line file splits and prose-driven module boundaries (§1.6) |

---

## Top 5 proposals

| # | Title | What changes | Cost | Risk | Payoff |
|---|---|---|---|---|---|
| 1 | One `Graph` clone; stop dropping `Inputs`/`ElseTarget`/`LintWarnings` | `Graph.clone()` in `graph.go`; `cloneForExecution` and `InjectParamsIntoGraph` call it, then apply their extra step | S | Low — pure refactor plus a latent-bug fix; existing tests at `expand_test.go:848` already check clone preservation | Fixes dead `else ->` routing inside subgraphs and removes a 3-field drop-on-clone class of bug |
| 2 | `emit` stamps `RunID` (and delete `handlers.stampRunID`) | add `Engine.runID` set in `initRunState`; stamp in `Engine.emit` next to `BundleIdentity` | S | Low — every engine site already sets the same value; handlers keep their fallback | Deletes 53 manual `RunID:` assignments, fixes two comments that describe behaviour that doesn't exist, and makes handler-emitted events attributable by construction |
| 3 | Return `loopResult` instead of 4-value tuples | engine's 8 routing/retry helpers return `loopResult` (`engine.go:151`) | M | Low–Medium — mechanical but touches every retry/exit call site; existing engine tests cover the paths | Removes the inverted `(bool, string, …)` ordering and two-bool returns from the most-edited code in the slice; also lets `runState` own ~84 method receivers instead of being a parameter |
| 4 | One validation entry point | `ValidateAll(g, registry)` = structural + semantic + var-availability; `Validate` stays the run-path subset; update the 5 callers | M | Medium — `tracker validate`/`simulate`/`doctor` will start reporting #505 var findings and registry errors they ignored; expect new warnings in fixtures | One answer to "is this workflow valid?" for CLI, doctor, simulate and the embedding API |
| 5 | Ratchet counts code lines + `attrs.go` key constants | `gate.sh` filesize uses non-comment/non-blank lines; add `attrs.go` constants for multi-file keys and unify the four existing names | S–M | Low for the script (regenerates the baseline once); low for constants (mechanical, compiler-checked) | Stops prose-driven 18-line file splits, and turns the largest stringly-typed seam (96–118 attribute keys) into compile-time-checked names |
