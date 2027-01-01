# Hygiene audit — pipeline-handlers

Read-only audit of `pipeline/handlers/` at `main 9e05ceab` (clean tree). No repo file was
modified, nothing committed, nothing posted.

## Scope

- **71 production Go files, 13,627 LOC** (`pipeline/handlers/*.go`, excluding `*_test.go`).
- **84 test files, 24,716 LOC, 843 `Test*` functions** — a 1.8:1 test:prod ratio.
- Verified composition: `grep '^package'` on the 71 prod files → 71 × `package handlers`
  (one package; no sub-packages).
- **There is no `subgraph.go` in this package** (the slice note was stale).
  `SubgraphHandler` lives in `pipeline/subgraph.go`; `handlers` only holds
  `subgraph_workdir_814_test.go`. This is the root of finding **S1** below.
- Cross-package import surface of the slice: `pipeline` (120 imports), `agent` (33),
  `agent/exec` (25), `llm` (23), `internal/diag` (10), `internal/testutil` (1, test file
  only), `internal/envpolicy` (1, test file only), `agent/tools` (1), 
  `agent/tools/sprintwriter` (1). Layering: no prod import of `internal/testutil` or
  `internal/envpolicy` (clean); the one layering reach is **`agent/tools*`**
  (`backend_native.go:14-15`, finding C7).

Method: full reads of the largest files, four parallel sub-audits (backends / human+interviewer /
control-flow / tests), then first-hand verification of every finding ranked P1 below.

---

# Findings

## 1. SEAMS & STRUCTURE

### S1 — P1 — The two child-pipeline runners live in different packages and have already drifted

`ManagerLoopHandler` re-implements what `SubgraphHandler` does, in a different package, with no
shared code. Evidence (`pipeline/handlers/manager_loop.go:460-509` vs `pipeline/subgraph.go:63-100,
295-328`):

| SubgraphHandler does | ManagerLoopHandler does |
|---|---|
| `injectSubgraphParams` (`subgraph.go:69`) | absent |
| `PrepareForExecution` (#621, `subgraph.go:80`) | absent |
| `bindSubgraphInputs` (#556, `subgraph.go:91`) | absent |
| `validateSubgraphWorkingDir` (#814, `subgraph.go:119`) | absent |
| `h.registryFactory(graph, nodeID, workingDir)` (`subgraph.go:309`) | `h.registryFactory(childGraph, nodeID, "")` (`manager_loop.go:470`) — empty workingDir |
| `inheritedRunIdentityOpts(pctx)` (#657/#718, `subgraph.go:324`) | absent |
| `inheritedBranchScopeOpts(pctx)` (#734, `subgraph.go:325`) | absent |

`buildChildEngine` (`manager_loop.go:485-509`) sets only `WithInitialContext`,
`WithInitialShellUntrusted`, `WithPipelineEventHandler`, steering, `WithBudgetGuard`,
`WithBaselineUsage`. Because no inherited run identity is passed, `initialRunID()`
(`pipeline/engine_run_identity.go:63-67`) mints a **fresh random run ID** for every manager_loop
child: the child's events, `TRACKER_RUN_DIR` and artifact dir do not correlate with the parent run.
Result mapping is duplicated too: `handleChildEngineResult` (`manager_loop.go:744-835`) vs
`mapSubgraphResult` (`subgraph.go:347-365`).

Also untested: no test asserts a manager_loop child shares the parent run ID (grep for `RunID`
in `manager_loop_test.go` returns nothing) — which is why it could drift silently.

**Refactor (small):** extract one `runChildGraph(...)` in `pipeline` used by both, or at minimum
append `inheritedRunIdentityOpts(pctx)` + `inheritedBranchScopeOpts(pctx)` and pass the real
`workingDir` at `manager_loop.go:470`. *Why this smooths development:* one child-execution path —
the next engine fix lands once instead of twice, and attribution holds.

### S2 — P2 — `AgentRunConfig.Extra any` is a hand-dispatched union, asserted at 6 sites

Producer switch: `codergen.go:291-316`. Consumer assertions with `_, _ =` discards:
`backend_acp.go:361`, `backend_claudecode.go:251`, `backend_claudecode_denials.go:79`,
`backend_claudecode_denials.go:93`, `backend_native.go:238`.

**Refactor:** add `claudeCodeConfig(cfg)` / `acpConfig(cfg)` typed accessors next to the configs,
mirroring `pipeline/node_config.go`. *Why:* a new Extra field is threaded at one accessor instead
of re-asserted per call site.

### S3 — P2 — `registerCodergenHandler` bypasses the `CodergenOption` seam it declares

`codergen.go:55-71` defines `CodergenOption` + 2 constructors (`WithGraphAttrs`,
`WithPipelineEmitter`). `registry.go:410-421` then pokes **7 private fields directly**
(`handler.env`, `handler.eventHandler`, `handler.pipelineEmitter`, `handler.nativeBackend`,
`handler.defaultBackendName`, `handler.backendResolver`, `handler.tokenTracker`) after passing
only `WithGraphAttrs` to the constructor. Two construction mechanisms for one struct, and
`pipelineEmitter` is settable both ways.

**Refactor:** add the 6 missing `With…` options and build the handler with them. *Why:* the
constructor becomes the only place a CodergenHandler is shaped; tests can build the same object.

### S4 — P2 — 34 exported symbols have zero cross-package consumers

Repo-wide grep (all `*.go` outside `pipeline/handlers/`) finds no reference to:
`PromptPlain`, `ResolvePrompt`, `ParallelResult`, `DefaultOutputLimit`, `MaxOutputLimit`,
`SteerContextKeyPrefix`, `ErrAmbiguousSteerKey`, `NewToolHandlerWithTimeout` (referenced only by
`tool_test.go`), `NewFanInHandler`, `NewParallelHandler`, `NewManagerLoopHandler`,
`NewCodergenHandler`, `NewNativeBackend`, `NewStartHandler`, `NewExitHandler`,
`NewConditionalHandler`, `NewToolHandler`, `NewACPBackend`, `NewClaudeCodeBackend`,
`WithCodergenFunc`, `WithToolExecFunc`, `WithHumanCallback`, `WithGraphAttrs`,
`WithPipelineEmitter`, `WithGateInfo`, `ParseQuestions`, `BuildMarkdownSummary`,
`CheckToolCommand`, `ClaudeAvailable`, `ClaudeCLIEnv`, `ValidPersonas`, `PausesGates`,
`WriteTextFile`, `ReadTextFile`, `KillTerminalCommand`, `ReleaseTerminal`, `RequestPermission`,
`TerminalOutput`, `SessionUpdate`, `WaitForTerminalExit`, `GateInfoFrom`.
Many are legitimately package-internal API; a few (`ACPUsageMarker`,
`backend_acp.go:76-87` — whose own doc says "Treat the shape as an implementation detail")
contradict their own documentation.

**Refactor:** un-export the ~10 with no external caller or stated API intent. *Why:* the real API
surface (Interviewer family, `ToolHandlerConfig`, registry options) becomes visible.

### S5 — P2 — The gate handler depends on a transport file for its own identity primitive

`newGateID()` lives in `webhook_interviewer.go:354` but is called from the handler's gate
lifecycle at `human_gate_aware.go:79`. `HumanOption` / `WithHumanPipelineEmitter` live in
`human_gate_events.go:13-22` while `NewHumanHandler` is `human.go:180`.

**Refactor:** move `newGateID` next to `beginGate`; move the option type next to the constructor.
*Why:* the gate lifecycle stops requiring a read of the webhook transport.

### S6 — P2 — `human.go` holds the whole interviewer family, not the handler

`human.go` = 666 lines and pinned at its ceiling (see X1). It contains 5 interfaces
(`human.go:42,67,74,82,90`), 2 AutoApprove interviewers, prompt resolution, 4 mode paths and the
interview plumbing. Its ABOUTME (`human.go:1-2`, "presents choices derived from outgoing edge
labels") describes only choice mode. `autopilot.go` = 544 lines, also at ceiling.

**Refactor:** move `human.go:42-166` to a new `interviewer.go`; move `autopilot.go:388-534`
(pure prompt/parse helpers) to `autopilot_prompt.go`. *Why:* restores one-file-per-concern and
buys the ratchet headroom that every other fix here needs.

### S7 — P3 — Two home-grown "store the run context" mechanisms

`pipelineContextHolder` (`autopilot_context.go:12`) and `WebhookInterviewer.pctx` + `mu`
(`webhook_interviewer.go:120-121`, whose mutex also guards `gate`). *Why:* one mechanism means a
cancellation-propagation fix lands in one place.

### S8 — P3 — Interface family census (11 exported + 2 anonymous, 12 assertion sites)

`Interviewer` (`human.go:42`), `ContextSetter` (`:67`), `FreeformInterviewer` (`:74`),
`LabeledFreeformInterviewer` (`:82`), `InterviewInterviewer` (`:90`),
`ChoiceContextInterviewer` (`interviewer_context.go:22`), `FreeformContextInterviewer` (`:28`),
`LabeledFreeformContextInterviewer` (`:34`), `InterviewContextInterviewer` (`:40`),
`GateAware` (`human_gate_aware.go:68`), `GatePauser` (`interviewer_pausing.go:23`) —
plus anonymous `interface{ Cancel() }` (`human.go:29`) and
`interface{ Actor() pipeline.Actor }` (`human.go:53`).

**Do not merge these.** The family is deliberate public API: `tracker.Config.Interviewer` is
`handlers.Interviewer` (`tracker.go:118`), the omit-and-skip contract is asserted per
sub-interface by `transport/conformance/conformance.go:109-145,279`, and two out-of-package
implementations exist (`transport/chatops`, `tui`). Third-party width is already 1 method.
Small fixes: name the two anonymous interfaces; un-export `GatePauser` (no cross-package
consumer); see D10 for the 4× repeated ladder.

### S9 — P3 — Over-general / delegating one-liners

`parseBranchAttrKey` (`parallel.go:443-445`) only forwards to `pipeline.ParseBranchAttrKey`;
`parallel_pause.go:21` calls `firstPause(pauses, func(*pipeline.PauseError) bool { return true })`.

---

## 2. DUPLICATION

### D1 — P1 — The credential env filter exists twice and the two copies have diverged

`backend_acp_env.go:15-64` vs `backend_claudecode_env.go:19-77`:

| Function | ACP | Claude |
|---|---|---|
| prefix list | `acpStrippedPrefixes` (11 entries, `:15-27`) | `providerKeyPrefixes` (10 entries, `:19-30`) |
| strip fn | `filterEnvForACP` (`:47-56`) | `filterProviderKeys` (`:60-69`) |
| predicate | `hasACPStrippedPrefix` (`:58-64`) | `hasProviderKeyPrefix` (`:71-77`) |
| gate | `stripACPKeys` (`:41-45`) | inline `os.Getenv("TRACKER_PASS_API_KEYS")` (`:45`) |

`filterEnvForACP` and `filterProviderKeys` are byte-identical 8-line copy/filter loops;
`hasACPStrippedPrefix` and `hasProviderKeyPrefix` are byte-identical 6-line prefix loops. ~25
identical lines plus two parallel lists totalling 21 strings (10 shared). The lists **differ**:
`OPENROUTER_API_KEY=` is in `backend_acp_env.go:26` and in no claude list. Both lists are pinned
by tests (`pipeline/handlers/envpolicy_test.go:21-22`, `internal/envpolicy/policy_test.go:78-92`),
so the asymmetry is frozen as "expected" by accident of coverage.

**Refactor:** `filterEnvByPrefixes(env, prefixes)` + `hasPrefixFrom(var, prefixes)` in one file;
keep the two lists as the documented data lines; update the two pinning tests in the same change.
*Why:* adding a provider key becomes one edit, and the "claude strips X, ACP strips Y" diff stays
readable.

### D2 — P1 — Outcome construction has no single choke point (3 patterns, 16 copies)

Every codergen outcome builder re-states the same three things by hand:

1. **The guard-flag reset map — 6 copies** (`codergen.go:475-478`, `:523-527`, `:560-564`,
   `codergen_errors.go:100-103`, `:140-143`, `codergen_refuse.go:50-53`). Each is a
   `map[string]string{ ContextKeyLastResponse, ContextKeyResponsePrefix+node.ID,
   ContextKeyNodeCostExceeded:"", ContextKeyNodeNoProgress:"", ContextKeyPermissionDenied:"" }`
   literal. A new guard flag must be added to all 6 or a stale flag leaks into downstream
   conditional routing (`#304` comment at `codergen.go:472-473`).
2. **The `WriteStageArtifacts` tail — 7 copies** (`codergen.go:450,488,529,587`,
   `codergen_errors.go:112,147`, `codergen_refuse.go:55`), each
   `if err := pipeline.WriteStageArtifacts(...); err != nil { return pipeline.Outcome{}, err }`.
3. **`last_cost` / `last_turns` stamping — 3 copies** (`codergen.go:443-448`, `:481-486`,
   `:581-586`).

Plus the `fmt.Sprintf("node %q: …")` prefix repeated **73 times** across 16 prod files
(`human.go` 10, `codergen.go` 8, `tool.go` 6, `prompt.go` 5, `declared_writes.go` 5,
`codergen_errors.go` 5, `codergen_claudecode_config.go` 5, …).

**Refactor:** `func baseOutcome(nodeID, msg string, guard guardFlags) pipeline.Outcome` and
`func (h *CodergenHandler) writeStage(outcome pipeline.Outcome, artifactRoot, nodeID, prompt,
artifact string) (pipeline.Outcome, error)`. *Why:* the "clear the sibling guard flags" rule is
stated once, and a fifth outcome path can't forget it.

### D3 — P2 — 22 hand-rolled pipeline-event emissions

`grep -c 'HandlePipelineEvent(stampRunID'` = **22 production sites**: `manager_loop.go` 9,
`parallel_events.go` 4, `codergen.go` 3, `parallel.go` 2, `manager_loop_child.go` 1,
`human_gate_events.go` 1, `backend_claude_bin.go` 1, `backend_select.go` 1. Each re-states
`Timestamp: time.Now()` + the run-id stamp + the handler call. `stampRunID`
(`event_runid.go:15`) exists precisely because one forgotten stamp breaks attribution.

**Refactor:** `emitEvent(pctx, h, pipeline.PipelineEvent{Type, NodeID, Message})` (fills Timestamp,
stamps RunID, calls the handler, nil-guards). *Why:* a new emitter cannot forget attribution.

### D4 — P2 — 19 raw `"stack.child.*"` context-key literals

`manager_loop.go` 17 occurrences (`:528,556,572,645,696,728,746,747,777,778,804,805,842` …) and
`manager_loop_child.go` 2 (`:19,64`), plus the `stackChildObservables` map
(`manager_loop.go:177-179`) and the warning string (`:201`). Every other handler writes context
through `pipeline.ContextKey*` constants (`parallel.go:86,152`, `tool.go:389-391`). One typo here
is a key no condition observes and no test catches.

**Refactor:** `contextKeyStackChildStatus/Cycles/ExitStatus` constants + `setChildStatus` helper.
*Why:* conditions, diagnose and the map share one spelling.

### D5 — P2 — Byte-identical JSON-stream helpers and a security-relevant sanitizer, twice each

- `parseAttachmentMap`/`mapStreamClosed` (`human_attachments.go:87-122`) and
  `parseGateStatus`/`statusStreamClosed` (`human_gate_status.go:56-100`) — the two `*StreamClosed`
  helpers are line-for-line identical.
- The control-rune filter `r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029`
  appears twice: `sanitizeAttachmentName` (`human_attachments.go:161-173`) and
  `sanitizeStatusText` (`human_gate_status.go:152-164`).

**Refactor:** `orderedObjectClosed(dec)` and `stripControlRunes(s)` in one place. *Why:* the rune
filter exists so a name can't forge a section header (`human_attachments.go:166-168` comment) —
two copies of a security rule can drift.

### D6 — P2 — Question-ID convention and `GateQuestion` conversion repeated

`fmt.Sprintf("q%d", q.Index)` at **6 sites**: `human.go:135`, `interviewer_console.go:133`,
`:177`, `autopilot.go:497`, `human_gate_events.go:68`, `interviewer_pausing.go:203`.
The `[]Question` → `[]pipeline.GateQuestion` conversion at **2 sites**:
`human_gate_events.go:56-70` (`interviewGateQuestions`) and `interviewer_pausing.go:199-208`
(`gateQuestionsOf`) — and they disagree on nil vs empty slice.

**Refactor:** `questionID(index int) string` and `gateQuestionsFrom([]Question)` next to
`Question` in `interview_parse.go`. *Why:* `q<N>` is a cross-component contract (prompt, result,
pause record, TUI) with 6 producers.

### D7 — P2 — Autopilot decision/retry logic duplicated across the two interviewers

`autopilot.go:120-163` vs `autopilot_claudecode.go:46-86` (~35 lines each, same shape modulo the
LLM call); "call LLM, on parse failure retry once with a fresh 30s timeout" at **4 sites**:
`autopilot.go:165-204` (`callLLM`), `autopilot.go:356-381` (`callInterviewLLM`),
`autopilot_claudecode.go:153-177`, `autopilot_claudecode.go:179-211`.

**Refactor:** one `decideVia(prompt, options, def, call func(...))` in `autopilot.go`. *Why:* the
"match or fall back with a warning" rule is currently stated twice.

### D8 — P2 — Branch attribute grouping implemented twice (~85 LOC, 5 functions)

`parallel.go:425-479` (`indexBranchAttrs`, `groupBranchOverridesByTarget`, `branchAttrsToOverrides`)
vs `parallel_fallback.go:39-83` (`collectDeclaredBranchFallbacks`, `recordBranchFallbacks`). Both
build `map[int]map[string]string`, both iterate `slices.Sorted(maps.Keys(indexed))`, both read
`branchAttrs["target"]`, both carry the same duplicate-target/last-branch-wins rationale comment.
They differ only in which attrs they keep.

**Refactor:** `forEachBranchGroup(nodeAttrs, fn)`. *Why:* the "#368 last-branch-wins" rule has one
home.

### D9 — P2 — Fan-in policy evaluation implemented twice

`parallel.go:407-415` (`aggregateStatus`) and `fanin.go:56-62` both tally results, call
`policy.satisfied`, ladder the status, and write `ContextKeyFanInPolicyDetail` only when
`policy.name != "any"` (`parallel.go:157-159`, `fanin.go:64-70`).

**Refactor:** `func (p fanInPolicy) evaluate(results []ParallelResult) (TerminalStatus, string)`.
*Why:* any/all/quorum semantics change once.

### D10 — P2 — The context-aware interviewer ladder is written out four times

`human_gate_call.go:60-111`. Each of `askChoice`, `askFreeform`, `runFreeformLabeled`,
`askInterview` repeats "assert context variant → `runGate(ctx, timeout, nil, …)`; else
`runGate(ctx, timeout, legacyCancel(x), …)`. Note the latent asymmetry at `:74-85`: `askFreeform`
checks `LabeledFreeformInterviewer` *before* `FreeformContextInterviewer`, so an interviewer that
implements only `LabeledFreeformContextInterviewer` silently loses labels and context. And
`askInterview` asserts on `h.interviewer` (`:102-103`) while `askFreeform` asserts on its
parameter (`:75`).

**Refactor:** `preferContext[T](ctx, timeout, legacy, withCtx, withoutCtx)`.
*Why:* a fifth gate mode is one interface + one call instead of a fifth hand-written ladder.

### D11 — P2 — 4 option matchers with 4 different rules

`matchChoice` (`autopilot.go:283-303`), `matchWebhookChoice` (`webhook_choice.go:10-20`),
`matchConsoleChoice` (`interviewer_console.go:88-100`), `matchEdgeByLabelOrChoice`
(`human.go:400-414`).

### D12 — P2 — `SessionStats` field enumeration in three places

`transcript.go:88-135` (build), `parallel_stats.go:38-66` (`mergeSessionStats` hand-sums 15 fields,
appends slices, ORs `Estimated`, merges disposition), `pipeline/trace.go:174`
(`foldStatsIntoSummary`). A new `SessionStats` field silently drops from parallel aggregation.

**Refactor:** one shared fold helper, or a compile-time field-count guard test. *Why:* adding a
field stops being a silent data loss.

### D13 — P3 — Smaller copies

- `[]string` → `[]WebhookGateChoice{Label: s, Value: s}` (`webhook_interviewer_context.go:18-21`
  and `:53-56`).
- "default else first else empty" fallback ×3: `autopilot.go:306-315`,
  `webhook_interviewer.go:432-446`, `human.go:152-161`.
- Pause extraction `var pe *pipeline.PauseError; errors.As` ×3: `parallel.go:369-371`,
  `manager_loop_child.go:43-47`, `human_gate_pause.go:33-36`.
- Four truncation helpers with four rule sets: `tailForDiag` (`tool.go:225-230`, raw bytes),
  `failureReasonTail` (`tool.go:420-440`, rune-aware), `capFallbackValue`
  (`declared_writes.go:171-180`, 8192 bytes), inline cut in `formatWritesError`
  (`declared_writes.go:186-192`, 512 bytes).
- `derefInt` duplicated across packages: `transcript.go:76-81` and `llm/pricing.go:273`.
- Working-dir validation duplicated across packages: `tool.go:344-356` and
  `pipeline/subgraph.go:281-293` (same metacharacter + `..` checks).
- `manager_loop` cancellation reporting: `manager_loop.go:419-423` (`<-ctx.Done()` arm) and
  `handleChildCancelled` (`manager_loop_child.go:14-35`) — the comment at `:20-25` even says it
  mirrors the other arm.
- `appendCodegenTools` (`backend_native.go:176-201`) and `appendSprintWriterTools` (`:203-235`):
  identical 5-param signature, identical env-lookup → default-provider → `runWorkDir` block, ~26
  LOC each.
- An allowlist/denylist kind map where the label equals the kind:
  `refuseLabels[refuseWritablePaths] = "writable_paths"` (`codergen_refuse.go:19-24`).
- Gate options derived twice per gate: `emitGateOpened` → `h.gateChoices` + `h.gateOptions`
  (`human_gate_events.go:32,36`) and `gateInfo` → `h.gateOptions` (`human_gate_aware.go:95`).

---

## 3. COMPLEXITY HOTSPOTS

### X1 — P1 — Seven files are pinned at their complexity-ratchet ceiling: zero headroom

`scripts/complexity/baseline.txt` filesize entries matching the current line counts exactly:

| File | Lines | baseline line |
|---|---|---|
| `codergen.go` | 945 | `baseline.txt` |
| `manager_loop.go` | 850 | `baseline.txt` |
| `human.go` | 666 | `baseline.txt:129` |
| `backend_acp.go` | 593 | `baseline.txt` |
| `backend_acp_client.go` | 592 | `baseline.txt` |
| `tool.go` | 564 | `baseline.txt` |
| `autopilot.go` | 544 | `baseline.txt:125` |

Any added line to any of these fails `make complexity`. This is the structural reason the fixes in
this report need compensating extractions, and why the "extract to keep the file under the ratchet"
comments exist (`manager_loop_child.go:1-2`, `backend_acp_client_terminal.go:1-2`).

**Refactor:** split the two files whose contents are genuinely two concerns — `human.go` (S6) and
`autopilot.go` (S6) — then re-baseline. *Why:* the gate stops blocking the next bug fix.

### X2 — P2 — Three functions are grandfathered at their cognitive/cyclo ceiling

| Function | cognitive | cyclo |
|---|---|---|
| `matchOneGlob` (`codergen_jail.go:238+`) | 16 | 11 |
| `applyDeclaredWrites` (`declared_writes.go:22`) | 15 | 13 |
| `checkCommandDenylist` / `isExecFdRedirectOnly` (`tool_safety.go:196`, `:?`) | 16 / 14 | 14 |

`applyDeclaredWrites` is 92 lines. *Why:* these three are the known wall for any change in the
jail, declared-writes, or denylist logic.

### X3 — P2 — Long parameter lists: 18 functions with 6+ params

Worst: `finishRun` and `buildOutcome` (`codergen.go:147`, `:391`) — 9 params;
`handleRunError` (`codergen_errors.go:54`) and `permissionDeniedOutcome`
(`codergen_errors.go:132`) — 8; `startChildRun` (`manager_loop.go:511`) and `pollCycle` (`:596`) —
8; `sendPromptAndCollect` (`backend_acp.go:181`) — 7; `runBranch` (`parallel.go:297`) — 10 params,
84 lines; `buildParallelOutcome` (`parallel.go:125`) — 7; `estimateACPUsage` (`backend_acp.go:514`)
— 6 over 55 lines; `emitGateResolved` (`human_gate_events.go:94`) — 8.

`ManagerLoopHandler` threads the same 7-8 values (`cfg`, `cycles`, `resultCh`, `cancelChild`,
`steeringCh`, `nodeID`, `pctx`) through 8 methods, several returning `(Outcome, error, bool)`
triples (`manager_loop.go:570,596,628,661`). `executeBranches` (`parallel.go:245`) returns a
4-tuple. `pausedForUsageLimit` (`backend_claudecode_usage_limit.go:21`) returns
`(result, error, bool)` — a "found" bool after an error, which is non-idiomatic Go.

**Refactor:** a `runResult`/`managerLoopRun`/`branchRunner` struct per family. *Why:* the poll
loop and branch fan-out become readable, and adding a field stops touching 8 signatures.

### X4 — P3 — Largest single functions

`handleChildEngineResult` (`manager_loop.go:744-835`, ~92 lines), `applyDeclaredWrites`
(`declared_writes.go:22`, 92), `runBranch` (`parallel.go:297-380`, 84),
`parseACPCacheReadRatio` (`backend_acp.go`, 72), `ParallelHandler.Execute`
(`parallel.go:297`+, 68), `CodergenHandler.Execute` (`codergen.go:86-153`, 68),
`ParsePersona` (`autopilot.go`, 68), `sendPromptAndCollect` (`backend_acp.go:181`+).
`handleCallback` (`webhook_interviewer.go:221-267`) is the deepest at 4 nesting levels — a linear
run of independent guards, so extraction is optional.

Clean and flat: `fanin.go`, `fanin_policy.go`, `conditional.go`, `start.go`, `exit.go`,
`stamping.go`, `event_runid.go`, `runtime_facts.go`, `prompt_render.go`,
`human_other_label.go`, `webhook_choice.go`.

---

## 4. DEAD / STALE

### Z1 — P2 — `WebhookGatePayload.Context` is never populated

Field at `webhook_interviewer.go:41`; the `contextStr` parameter is at `webhook_interviewer.go:391`
(`ask(ctx, prompt, contextStr string, choices)`) and **all three callers pass `""`**
(`webhook_interviewer_context.go:23,37,53`). It is a documented wire field
(`docs/architecture/handlers/human.md:214`). No test asserts it.

**Refactor:** populate it from `GateInfo.Prompt`/`GateDetail.Prompt`, or delete the parameter and
field. *Why:* a webhook consumer either gets the field or stops reading a field that cannot exist.

### Z2 — P2 — `executeChoice` disagrees with `collectEdgeLabels` (behaviour, not just hygiene)

`human.go:613-619` builds choices from all outgoing edges, falling back to `e.To` for unlabeled
edges and **not** filtering the reserved `other` label. `collectEdgeLabels` (`human.go:368-374`)
filters both (`e.Label != "" && !isReservedOtherLabel(e.Label)`), and `edgeGateOptions`
(`human_gate_events.go:157-170`) does too. So a choice-mode gate offers the human an `other`
option that `gate_opened.Choices/Options` hide, and offers node IDs that the event reports as
empty. Only freeform is covered by `human_other_label_test.go:30,50,74`.

Also inconsistent: `gateOptions` derives `Default` from `HumanConfig().DefaultChoice`
(`human_gate_events.go:139`, which falls back to the `default` attr) while `executeChoice` passes
only `node.Attrs["default_choice"]` (`human.go:626`).

**Refactor:** one `choiceOptions(graph, node)` used by both. *Why:* the event, the UI and the
matcher agree by construction. Needs an owner decision on intended choice-mode semantics — the
test blind spot is why it survived.

### Z3 — P2 — `pipeline/handlers/declared_writes.go` has no ABOUTME header

`head -1 declared_writes.go` → `package handlers`. It is the **only** one of 71 prod files without
the repo's two-line ABOUTME convention.

### Z4 — P3 — Stale comments and ABOUTMEs that contradict the code

- `parallel.go:1-2` says "for each outgoing edge … spawns a goroutine"; branches come from the
  `parallel_targets` attr when present (`parallel.go:185-200`) and spawning is in
  `executeBranches:245-279`.
- `manager_loop.go:182-187` says the unknown-key warning "fires once at graph-build /
  handler-parse time, not on every cycle"; `parseManagerLoopConfig` is called from `Execute`
  (`:413`).
- `human_gate_call.go:51-57`: `legacyCancel`'s doc says it returns "nil when i is context-aware
  for gates"; the body unconditionally returns a non-nil closure.
- `human_gate_call.go:1` claims "mode dispatch", which lives in `human.go:231`.
- `human.go:1-2` describes only choice-mode label derivation; the file is now the interviewer
  family + 4 modes.
- `event_runid.go:2` cites "(audit finding 3)", unreferenced anywhere.
- `stamping.go:15-18` says "Fields are exported so external callers can construct the wrapper
  directly" — no external caller exists; only `registry.go:256` and `stamping_test.go`.
- `backend_acp_client_terminal.go:1-2` is a provenance note ("Helpers extracted … to keep
  CreateTerminal … within the complexity ratchet (#449 sweep)"), not a contract.
- `backend_acp.go:374-377` "Retries on failure (binary may be installed mid-run)" — there is no
  retry, only "failures are not cached".
- `parallel_events.go:44-45` says a paused branch "gets no event", but `runBranch`
  (`parallel.go:319-323`) always emits `EventStageStarted` for it and no matching end event.
- `backend_acp.go:581-587` `buildACPMcpServers` cites "issue C8 in the review doc" — an external
  doc, not an issue number.
- `docs/architecture/handlers/human.md:174` lists a `TUIInterviewer` that does not exist (it is
  `BubbleteaInterviewer`, `tui/interviewer.go:37`).

### Z5 — P3 — Dead parameter, stub, and test-only helpers in production files

- `buildACPResult(handler, resp acp.PromptResponse, cfg)` (`backend_acp.go:466`) never reads
  `resp`; all 8 test call sites pass `acp.PromptResponse{}`.
- `buildACPMcpServers(cfg)` (`backend_acp.go:581-587`) ignores `cfg` and always returns an empty
  slice.
- `collectedText` (`backend_acp_client.go:506-511`) has no production caller — only
  `backend_acp_test.go:445,1319`.
- `NewToolHandlerWithTimeout` (`tool.go:105-107`) is referenced only by `tool_test.go:248,304,724`.
- `parseHumanTimeout` (`human.go:35`) has one caller (`human.go:655`) and is a one-line
  `node.HumanConfig().Timeout`.
- `human.go:297` reads `node.Attrs["prompt"]` where `HumanConfig().Prompt` exists
  (`pipeline/node_config.go:411`) and is used correctly at `human_interview_fallback.go:15` — a
  typed-accessor rule violation. (The other two raw reads, `human.go:395` `Attrs["default"]` and
  `:626` `Attrs["default_choice"]`, are deliberate and commented.)

### Z6 — P3 — Provenance-style, issue-numbered *file* names in the test tree

`human_gate_branch_scope_734_test.go`, `parallel_resume_697_test.go`,
`subgraph_workdir_814_test.go`, `tool_resume_trust_714_test.go`. No production file is misnamed
and there are no `*_pole` files. No `TODO`/`FIXME`/`HACK` anywhere in the slice.

---

## 5. CONSISTENCY

### C1 — P2 — "negative max_turns requires the native backend" is written three times

`codergen.go:288`, `backend_claudecode.go:232`, `backend_acp_config.go:14` — identical literal,
three validation placements (dispatch, `Run` config, `Run` validation).

**Refactor:** one `checkMaxTurns(backendName, n)` helper. *Why:* a backend that grows
unlimited-turn support changes one condition and the message cannot drift.

### C2 — P2 — ACP subprocess launch lacks the process-group cancellation contract

`ClaudeCodeBackend.Run` sets `cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`, a
`cmd.Cancel` that SIGKILLs the group, and `cmd.WaitDelay = 5 * time.Second`
(`backend_claudecode.go:89-99`; regression guard `backend_claudecode_test.go:1130`).
`ACPBackend.startProcess` (`backend_acp.go:227-235`) sets **none** of the three, so cancellation
kills only the bridge parent and `waitForProcess` falls back to a 5s `time.After`
(`backend_acp.go:319-336`).

**Refactor:** the same 3 lines in `startProcess`. *Why:* one cancellation contract for every
subprocess backend.

### C3 — P2 — ACP binary resolution has a different trust posture than claude's

`ensureAgentPath` (`backend_acp.go:374-403`) is bare `exec.LookPath(name)` with a
`context.Background()` 5s `--version` probe — no workdir-plant refusal, no operator override,
ctx-less probe. Claude has `claudeBinary()` with a validated `TRACKER_CLAUDE_BIN`
(`backend_claude_bin.go:29-57`), workdir containment (`backend_select.go:280-284`), and explicit
probe timeouts (`backend_select.go:22-26`).

**Refactor:** add the `pathInside` check and a ctx-taking probe to `ensureAgentPath`. *Why:* one
documented trust rule instead of "claude safe, ACP not".

### C4 — P2 — Event-emit panic safety is per-backend, not shared

`claude-code` routes every event through `safeEmit("claude-code", emit, evt)`
(`backend_claudecode.go:130-157`). ACP guards its handler notifications
(`backend_acp_client.go:513-516`) but calls `emit` bare at `backend_acp.go:158,177`, and
`NativeBackend.Run` calls `emit` bare at `backend_native.go:53,58-60`.

**Refactor:** route those 3 sites through the existing `safeEmit`. *Why:* a panic in a caller's
handler cannot kill a node in one backend and not another.

### C5 — P2 — Timer policy conflict inside one package

`manager_loop.go:425-432` deliberately uses `time.NewTimer` + `Reset` and documents why
`time.After` is wrong (timer not GC'd until it fires). Then `manager_loop_child.go:81` uses
`time.After(childJoinGrace)` (30s) and `human_gate_call.go:42` uses `time.After(timeout)` — a
human gate timeout is minutes, and the timer stays armed after the gate is answered.

**Refactor:** `t := time.NewTimer(d); defer t.Stop()` at both sites. *Why:* matches the stated
policy; no per-gate timer lingers for the whole run.

### C6 — P2 — Two diagnostic channels for handler diagnostics

`manager_loop.go:201,274` uses `diag.Warnf`, while every other handler diagnostic is an emitted
event (`human_gate_events.go`, `parallel_events.go`). Under a library embedder the `diag` lines
are silently discarded and the TUI/diagnose never see them. Also `diag.Warnf("WARNING: …")`
(`autopilot.go:154`, `autopilot_claudecode.go:79`) bakes a redundant `WARNING:` into a `Warnf`,
while webhook uses `[webhook] …` (`webhook_interviewer_context.go:31,43,64`).

### C7 — P2 — A pipeline-layer handler depends on concrete tool packages

`backend_native.go:14-15` imports `agent/tools` and `agent/tools/sprintwriter` from production
code, while `tool.go:14` depends only on the narrow `agent/exec`. Tool selection is
env-var-driven (`TRACKER_CODEGEN_MODEL` at `backend_native.go:177`,
`TRACKER_SPRINT_WRITER_MODEL` at `:204`) in a package that is otherwise option/flag-driven —
an env-handling inconsistency, and the two append functions are the D13 twins.

**Refactor:** a small `sessionOptionProvider` interface (or a `[]func(...) []agent.SessionOption`
slot on `NativeBackend`) so optional tools are injected, not imported. *Why:* the handlers package
stops depending on tool implementations, and tests can inject a trivial provider.

### C8 — P3 — Error-shape and wrapping conventions differ

- Pre-execution errors: `parallel.Execute` returns `pipeline.Outcome{}, err` (`parallel.go:62-73`);
  `manager_loop.Execute` returns `pipeline.Outcome{Status: OutcomeFail}, err` (`manager_loop.go:413-419`).
- `human.go:496` returns a non-zero `Outcome{Status: OutcomeFail}` **and** an error, while every
  other error path in that file returns the zero outcome.
- Wrapping prefixes: ACP `"acp: …"` (`backend_acp.go:207-214,232-249`), claude `"claude CLI failed …"`
  (`backend_claudecode.go:211-214`) or bare `"failed to start claude CLI"` (`:117`), native returns
  the session error unchanged (`backend_native.go:83`), ACP's `Run` returns `validateACPConfig`'s
  message unwrapped (`backend_acp.go:144`) while claude wraps `"invalid claude-code config: %w"`
  (`:78`).
- `postWebhook` returns `webhook returned HTTP %d` with no body (`webhook_interviewer.go:306`)
  while `handleCallback` includes `err.Error()` verbatim (`:249`) — a 4xx is undiagnosable from
  `tracker diagnose`.
- `cfg.Timeout` means "subprocess deadline" for ACP/claude (`backend_acp.go:149-154`,
  `backend_claudecode.go:84-88`) but NativeBackend never reads it — only
  `codergen.go:306-309` sets it. A direct `NativeBackend.Run` caller's `cfg.Timeout` is silently
  ignored.
- `errGateCanceled` (`webhook_interviewer.go:334`) is bare for three distinct causes (gate ctx
  cancel, pipeline cancel, run-wide `Cancel()`).
- `diag` verbosity: ACP logs stderr at `Infof` even on failure (`backend_acp.go:345-350`); claude
  logs `Errorf` per classification branch (`backend_claudecode.go:354-379`) and `state=%v` — the
  whole `runState` struct including every NDJSON tool-use id map — on every non-zero exit
  (`:160`).

### C9 — P3 — Event-model inconsistencies

- `EventManagerCycleTick` is emitted for per-cycle ticks (`manager_loop.go:573`) and again for
  steering injection (`:677`), so a consumer cannot count cycles from events; steering has no
  dedicated event type.
- `emitBranchComplete` (`parallel_events.go:49-53`) emits `EventStageFailed` with
  `Message: pr.Error`, which is `""` when a branch returns `OutcomeFail` with `err == nil`
  (`buildBranchResult:381-389`); `manager_loop` always formats a message.
- Two exported event constants with the same string and different types:
  `handlers.EventJailDegraded agent.EventType = "jail_degraded"` (`backend_native.go:88`) vs
  `pipeline.EventJailDegraded PipelineEventType = "jail_degraded"`
  (`pipeline/events_jail.go:16`); the only converter is `codergen.go:124`.

### C10 — P3 — Package-global mutable state used as lazy init

`autoResolverMu sync.Mutex` + lazy write to `h.backendResolver` inside `resolver()`
(`backend_select.go:35,107-115`) and process-global `acpCacheRatioWarned sync.Once`
(`backend_acp.go:51`). Both are shared across handlers and tests.

### C11 — P3 — Interview pre-fill silently dropped by two of four interview-capable interviewers

`PausingInterviewer.AskInterview` ignores `previous *InterviewResult`
(`interviewer_pausing.go:137`) and `ClaudeCodeAutopilotInterviewer.AskInterview` does
`_ = prev` (`autopilot_claudecode.go:154`), while `AutopilotInterviewer.AskInterview` threads
history (`autopilot.go:345`). The comment says "autopilot starts fresh each time", which
contradicts the interface contract. Needs an explicit decision, not a silent divergence.

### C12 — P3 — Unchecked type assertion asymmetric with the checked sibling

`webhook_interviewer.go:315-316`: `val, _ := w.pending.Load(gateID); pending := val.(*webhookPending)`
is safe today because `registerPending` runs first, but `handleCallback` (`:232-235`) checks `ok`
for the same map. Add the `ok` check.

### Positive consistency notes (worth preserving)

- Error strings use `node %q` / `manager_loop:` / `fan-in node %q` prefixes uniformly.
- `applyToolTimeout` / `classifyToolTimeout` / `toolTimeoutDetail` (`tool_limits.go:76-130`) are
  single-purpose and well-commented; `walkLines` (`tool.go:209-223`) is reused by both the marker
  and route extractors.
- Event emission in the human gate is centralised behind one `emit` helper
  (`human_gate_events.go:81-89`) that stamps run ID, and every exit path emits `gate_resolved`
  (`human.go:206,212,222`, `human_gate_pause.go:26,43`) — this is the pattern D3 should follow.
- `applyDeclaredWrites` is one shared helper called by codergen (`codergen.go:574`), tool
  (`tool.go:398`) and human (`human.go:544`).

---

## 6. TEST SEAMS

### T1 — P2 — 13 hand-rolled interviewer stubs and 7 Completer stubs

Interviewer-shaped test types: `recordingInterviewer` (`human_test.go:123`),
`recordingFreeformInterviewer` (`:160`), `mockInterviewInterviewer` (`:439`),
`blockingInterviewer` (`:997`), `yesNoInterviewer` (`:1112`), `blockingCancelInterviewer`
(`:1477`), `contextGateInterviewer` (`:1527`), `recordingGateAware`
(`human_gate_aware_test.go:14`), `ctxRecordingInterviewer` (`human_gate_ctx_test.go:15`),
`retryCapturingInterviewer` (`interview_integration_test.go:139`),
`stubInterviewerWithActor` / `stubInterviewerWithoutActor` (`interviewer_test.go:14,26`), plus
two in `human_attachments_test.go:165` and `human_gate_options_test.go:116` — **13**.

Completer-shaped test types: `nopCompleter` (`backend_claudecode_test.go:23`),
`modelCapturingCompleter` (`backend_native_test.go:147`), `codergenInspectingCompleter`
(`codergen_parity_test.go:15`), `fakeCompleter` (`codergen_test.go:22`), `scriptedCompleter`
(`:38`), `alwaysToolCallCompleter` (`:1046`), `requestCapturingCompleter`
(`reasoning_effort_test.go:97`) — **7**.

**Refactor:** one `stubInterviewer` with func fields and one `stubCompleter` in a shared
`helpers_test.go`. *Why:* every new sub-interface currently touches 13 structs.

### T2 — P2 — Event collectors are re-implemented four times plus ~10 inline closures

`collectingEventHandler` (`manager_loop_test.go:33-47`, mutex-guarded),
`stubPipelineEmitter` (`codergen_guards_test.go:184-190`, **no mutex**),
`collectGateEvents()` (`human_gate_events_test.go:14-20`), `autoEnv.events`
(`backend_auto_test.go:49-52,63-66`). Inline `PipelineEventHandlerFunc(...)` slice-appends at
`stamping_test.go:18,35,67,94`, `retry_fallback_latch_test.go:55`, `quickfix_routing_test.go:110`,
`tool_failure_reason_test.go:113`, `tool_timeout_test.go:129`, `expand_integration_test.go:212,308`.

**Refactor:** one thread-safe `eventRecorder` with `types()`, `find(type)` accessors. *Why:* the
one non-mutex copy is a latent `-race` failure in a parallel test.

### T3 — P2 — Four fake-binary builders, and helpers living in the "wrong" file

`fakeAutoClaude` (`backend_auto_test.go:21-33`), `fakeClaude`
(`backend_claudecode_denials_test.go:93-102`), `installEnvDumpingBinary`
(`backend_acp_env_test.go:83-94`), `twoClaudes` (`backend_claude_bin_test.go:19-27`).
`installEnvDumpingBinary`/`readEnvDump` are **defined in `backend_acp_env_test.go` but consumed by
`backend_claudecode_env_test.go:191-198`**, and `withPathPrefix` (`backend_auto_test.go:95-98`) is
used by `backend_claude_bin_test.go:25,117,167`. Same package, so it compiles — but a reader of the
claude test file cannot find the helper it calls.
`TestAuto_*` repeats the `fakeAutoClaude` + `withPathPrefix` preamble 10 times.

**Refactor:** one `writeFakeBinary(t, dir, name, body)` + `readEnvDump` in a shared
`backend_helpers_test.go`; give `autoEnv` a `withFakeClaude(t, body)` method. *Why:* a new backend
test stops re-inventing the shell-stub writer.

### T4 — P2 — 16 `time.Sleep` waits in tests, against the repo's no-sleep rule

`backend_claudecode_test.go`, `manager_loop_test.go`, `parallel_test.go`, `tool_timeout_test.go`,
`webhook_interviewer_test.go` — 16 occurrences, including `parallel_test.go:178` (`5ms`), `:696`
(`30ms`), `manager_loop_test.go:237,478,785` (`5ms`, `500µs`), `tool_timeout_test.go:89`
(`200ms`).

**Refactor:** replace with channel signals or `internal/testutil` (`Eventually`/`Witness`).
*Why:* removes CI timing flake and matches the standing rule.

### T5 — P2 — Missing seam that lets drift go unnoticed

Nothing asserts a manager_loop child shares the parent run ID, branch scope, or working_dir
(grep `RunID` in `manager_loop_test.go` → 0 hits; the #814 coverage is
`subgraph_workdir_814_test.go` only). **Refactor:** one parity test per child-run path, table-driven
over {subgraph, manager_loop}. *Why:* it would have caught S1 the day #657/#734/#814 landed.

### T6 — P2 — Two test files carry most of the weight

`manager_loop_test.go` 1515 lines, `parallel_test.go` 1503, `human_test.go` 1618,
`backend_acp_test.go` 1525, `codergen_test.go` 1524, `tool_test.go` 1207,
`backend_claudecode_test.go` 1203. All 84 test files are `package handlers` (0 external test
packages), so white-box tests pin unexported helpers as de-facto API: `mergeSessionStats`
(`parallel_test.go:811-849`), `mergeBranchPauses` (`parallel_pause_test.go:19,45`),
`prependRuntimeFacts` (`codergen_runtime_facts_test.go:20-67`), `applyDeclaredWrites`
(`declared_writes_test.go:49-245`), `ParseSteerContext`/`namespaceSteerKeys`
(`manager_loop_test.go`).

### T7 — P3 — Coverage gaps found while reading

- `matchWebhookChoice` (`webhook_choice.go:10-20`) has no direct unit test — only indirect
  coverage via `TestWebhookInterviewer_PostsAndReceivesResponse`. Its substring fallback wants a
  table test.
- No test covers choice-mode reserved-`other` filtering or unlabeled edges (Z2).
- No test asserts `WebhookGatePayload.Context` (consistent with it being dead, Z1).
- No test for an interviewer implementing only a context variant (the D10 ladder asymmetry).
- Fixture sprawl is minimal: `testdata/` contains **one** file (`dot_parser_fixture.dot`).

### Positive test-seam note

The in-repo `transport/conformance` suite (`conformance.go:55`) is the correct home for
interface-level assertions; new gate modes belong there, not in `human_test.go`.

---

# Top 5 proposals

| # | Title | What changes | Cost | Risk | Payoff |
|---|---|---|---|---|---|
| 1 | **One child-pipeline run path** (S1, T5) | Append `inheritedRunIdentityOpts(pctx)` + `inheritedBranchScopeOpts(pctx)` to `buildChildEngine` (`manager_loop.go:485-509`), pass the real `workingDir` at `:470`, call `PrepareForExecution` / `injectSubgraphParams` / `bindSubgraphInputs` in `resolveChildGraph` (`:460-483`); then extract a shared `runChildGraph` used by `subgraph.go` and `manager_loop.go`. Add one parity test over {subgraph, manager_loop}. | M | Low — additive engine options, one new test | Fixes a live attribution bug (manager_loop children mint a fresh run ID) and five missing fixes in one edit; future engine work lands once |
| 2 | **Break the seven-file ratchet ceiling** (X1, S6) | Move `human.go:42-166` → new `interviewer.go`; move `autopilot.go:388-534` → `autopilot_prompt.go`; re-baseline `scripts/complexity/baseline.txt`. No behaviour change. | S | Very low — pure moves in one package | Every later fix to `human.go` / `autopilot.go` stops needing a compensating extraction; the complexity gate stops blocking work |
| 3 | **One outcome-construction choke point** (D2, D3) | Add `baseOutcome(nodeID, msg, guard)` + `writeStage(...)` for codergen (collapsing 6 guard-flag maps, 7 `WriteStageArtifacts` tails, 3 `last_cost` blocks) and `emitEvent(pctx, h, evt)` for the 22 inline emissions. | S–M | Low — mechanical, behaviour-preserving | A new outcome path or emitter can no longer forget to clear a guard flag, stamp a timestamp, or stamp the run ID |
| 4 | **One credential env filter** (D1) | Extract `filterEnvByPrefixes` + `hasPrefixFrom` into one file; keep `acpStrippedPrefixes` / `providerKeyPrefixes` as data lines; update `envpolicy_test.go:21-22` and `internal/envpolicy/policy_test.go:78-92` in the same commit. Resolve the `OPENROUTER_API_KEY=` asymmetry explicitly. | S | Medium — two pinning tests must move with it; the asymmetry is a product call | ~25 duplicated security-adjacent lines become one function; "what does claude strip vs ACP" becomes a one-line diff |
| 5 | **Collapse the interviewer/option test helpers and the 4× gate ladder** (T1, T2, T3, D10) | One `stubInterviewer` + `stubCompleter` + thread-safe `eventRecorder` + `writeFakeBinary` in `helpers_test.go`; `preferContext[T]` replacing `human_gate_call.go:60-111` and fixing the labeled-vs-context ordering at `:74-85`. | S–M | Low — test-only, plus one ladder rewrite covered by existing `human_test.go` | 13 interviewer stubs, 7 completers, 4 event collectors and 4 fake-binary builders become 4 shared helpers; a 5th gate mode becomes one interface + one call |

### Runners-up (P2, do next)

`executeChoice` / `collectEdgeLabels` reserved-`other` + unlabeled-edge divergence (Z2, needs an
owner decision); `Extra any` typed accessors (S2); ACP `Setpgid`/`Cancel`/`WaitDelay` parity (C2);
`safeEmit` on all backend emit sites (C4); `stack.child.*` context-key constants (D4);
`questionID` / `gateQuestionsFrom` (D6); autopilot `decideVia` (D7); `forEachBranchGroup` (D8);
`fanInPolicy.evaluate` (D9); `SessionStats` fold helper (D12); 16 `time.Sleep` test waits (T4);
`agent/tools` injection seam (C7); `buildACPResult` dead `resp` param (Z5); `ACPUsageMarker`
un-export (S4).

### Notes on method and limits

- Every P1 above was re-verified first-hand after the sub-audits (grep/read), including the missing
  `inheritedRunIdentityOpts` at `manager_loop.go:485-509`, the `""` workingDir at `:470`, the
  byte-identical env-filter bodies, the three `negative max_turns` literals, the 6 guard-flag maps,
  the 22 emit sites, the 19 `stack.child.*` literals, and the 7 filesize baselines in
  `scripts/complexity/baseline.txt`.
- The complexity gate was read from `scripts/complexity/baseline.txt` but `make complexity` was not
  run (read-only audit). `human.go:666` and `autopilot.go:544` match the baseline exactly, so treat
  X1 as measured, but confirm with the gate before landing any extraction.
- Line numbers for a few small files (`webhook_interviewer_context.go`, `webhook_gate_info.go`,
  `human_gate_pause.go`) come from grep start offsets; end lines may be off by one or two.
