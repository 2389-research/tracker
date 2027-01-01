# Hygiene audit — agent

## Scope

Audited at `9e05ceab` (clean tree), read-only.

| package | prod files | prod LOC | test LOC (slice total 13,457) |
|---|---|---|---|
| `agent` | 28 | 4,563 | |
| `agent/exec` | 11 | 1,799 | |
| `agent/tools` | 14 | 2,322 | |
| `agent/tools/sprintwriter` | 6 | 1,776 | |
| **total** | **59** | **10,460** | |

Verified facts used throughout:

- **Layering is clean.** `agent` → `{agent/exec, agent/tools, llm}`; `tools` → `{exec, llm}`; `sprintwriter` → `{tools, exec, llm}`; `exec` → `{llm}` only. No cycles, no upward imports. Nothing to fix here.
- **Complexity gate is holding.** Largest function in the slice is 76 LOC (`agent/tools/grep.go:323`). Top files: `session.go` 608, `localize.go` 540, `exec/local.go` 497, `session_run.go` 493, `exec/jail_linux.go` 443, `tools/grep.go` 430, `turn_checkpoint.go` 410.
- **Comment volume is high.** 2,313 comment lines / 10,460 = 22%; 219 `#NNN` issue references in non-test comments. Worst: `exec/parent_death_linux.go` 56/77 (72%), `exec/jail.go` 158/334 (47%).
- **No package docs.** None of the 4 packages has a `// Package …` doc comment; 3 files have no ABOUTME at all (`agent/memory.go:1`, `agent/tools/apply_patch.go:1`, `agent/profile.go:1`) while 56 do.
- **Churn (last 3 months, `agent/`)**: `session.go` 5 commits, `exec/command_env.go` 5, `tools/readonly_paths.go` 4, `exec/local.go` 4, `session_usage_label.go` 3, `exec/local_workdir.go` 3, `exec/jail.go` 3.

Verdict up front: this slice is well-factored at the *function* level and poorly factored at the *name/capability* level. The wins are in the seams between packages, not inside functions.

---

## Findings

### 1. Seams & structure

#### S-1 [P1] Tool names are hard-coded string tables in 5 places in 2 packages, and 3 of the 5 have already drifted

| table | where | drift |
|---|---|---|
| `compactSummary` switch | `agent/compaction.go:19-23` | includes `"read_file"` and `"execute_command"` — no tool exports those names |
| `formatKnownToolStart` switch | `agent/format.go:84-97` | `case "grep"` (`:86`) but the tool's `Name()` is `"grep_search"` (`agent/tools/grep.go:44`) |
| `editToolNames` map | `agent/verify_common.go:33-38` | includes `"notebook_edit"` (no such tool); omits `generate_code` / `write_enriched_sprint`, which do write files |
| `defaultToolOutputLimit` switch | `agent/tools/registry.go:165-176` | no case for `glob`, `spawn_agent`, `generate_code`, `write_enriched_sprint` |
| `commandBearingTools` map | `agent/guardrail.go:74-76` | one entry (`bash`) in a map |

Two of these have visible consequences:

- `grep_search` start events never reach `formatGrepStart`; they fall through to `extractInputSummary`, which prefers `"path"` over `"pattern"` (`agent/format.go:159-161`), so the console line reads `━ grep_search: <path>` with the pattern omitted. `agent/format_test.go:85` asserts on `ToolName: "grep"` — **the test pins the drift**.
- Adding a new file-writing tool silently neither triggers verify-after-edit (`turnHasEdits` → `isEditTool`, `agent/verify_common.go:41`) nor gets a sensible output cap.

Capability interfaces for exactly this already exist in the same package — `CachePolicyProvider` (`tools/registry.go:36`) and `TerminalTool` (`tools/registry.go:56`). The tables are the leftovers.

*Why it smooths development:* one new tool = one `WritingTool()` method instead of five switch edits across two packages.

#### S-2 [P1] Seven copies of "resolve a path, prove it stays under root"

| # | implementation | symlink-aware? |
|---|---|---|
| 1 | `agent/exec/local.go:77` `safePath` | no |
| 2 | `agent/tools/grep.go:157` `safePath` | no |
| 3 | `agent/tools/apply_patch.go:377` `safePatchPath` | no |
| 4 | `agent/tools/completer.go:44` `resolveUnderRoot` (+ `:84` `evalSymlinksLeniently`) | yes |
| 5 | `agent/tools/readonly_paths.go:33` `CheckReadOnlyPath` + `:57` `withinDir` | yes |
| 6 | `agent/exec/jail.go:154` `isSubpathOf` + `:68` `validateWorkingDirEscape` | yes |
| 7 | `agent/tools/sprintwriter/runone.go:72` `sprintPathClean` + `:86` `sprintPathWithin` | no |

`diff` of #1 vs #2: identical except the receiver field access (`e.workDir` vs `t.env.WorkingDir()`) — same error strings, byte-for-byte, ~25 LOC duplicated. #2 is pure dead weight: `env.ReadFile`/`Glob` re-validate through #1 anyway. Two of the seven use `strings.HasPrefix(abs, root+sep)` while two others use `filepath.Rel` (`readonly_paths.go:57`, `runone.go:86`) — three different answers to the same question, and only three of seven follow symlinks.

*Why it smooths development:* one `exec.Resolve(root, rel)` (or `tools.ResolveUnderRoot` for the tools side) means a future escape fix lands once, not seven times. Also removes ~120 LOC.

#### S-3 [P1] `ExecCommand` duplicates `ExecCommandWithLimit` setup and error translation

`agent/exec/local.go:178-250` (76 LOC) rebuilds the same cmd as `ExecCommandWithLimit` (`local.go:365-…`): `Dir`, `Env=CommandEnv()`, `SysProcAttr{Setpgid}`, `applyParentDeathSig`, `Cancel`, `WaitDelay`, the `CommandWrapper` in-place-mutation check, `pinCallingThreadForParentDeath`, `reapProcessGroup`. It then re-implements `translateExecError` inline (`local.go:241-250` vs the real one at `local.go:461`).

Fix: `ExecCommand` → `return e.ExecCommandWithLimit(ctx, command, args, timeout, 0)`. Deletes ~50-60 LOC and one of two places a future `exec.Cmd` field must be added.

#### S-4 [P1] `ExecutionEnvironment` is too narrow: the output-capped exec is a concrete-type privilege reached by type assertion from another package

- Interface: `agent/exec/env.go:41-52` — only `ExecCommand`.
- `ExecCommandWithLimit` exists only on `*exec.LocalEnvironment` (`exec/local.go:365`), whose optional env is a varargs hack: `env ...[]string` checked as `len(env) > 0 && env[0] != nil` (`exec/local.go:382`).
- `pipeline/handlers/tool.go:457` type-asserts `h.env.(*exec.LocalEnvironment)` to reach it; any other implementation silently loses output capping *and* gets no buildToolEnv.

`env.go:55` already sets the precedent (`WorkingDirScoper` as a capability interface). A `CommandSpec{Timeout, OutputLimit, Env}` + `LimitedExecutor` interface would make the cap part of the contract instead of a downcast. Also collapses `ExecCommand` / `ExecCommandWithLimit` into one method (see S-3).

#### S-5 [P1] `agent/localize.go` is 540 LOC (5% of the slice) of stateless subsystem with exactly one caller

- `agent/localize.go:1-540`: 14 tuning constants, 4 regexes, `extractRefs`, `scanFiles`, `scoreFiles`, `scoreFileContent`, `buildInjection`, `extractSnippet`. Imports only stdlib — no `llm`, no `Session`.
- Single caller: `agent/session_run_helpers.go:87` inside `assembleUserInput`.
- Entry point `localize()` is already a pure function of `(ctx, workingDir, prompt)` (`localize.go:174`).

*Why it smooths development:* move to `agent/localize` (or `internal/localize`) with one exported `Localize`. `package agent` drops 540 LOC (12%), and the scoring heuristics get their own compile/test unit instead of riding along with every session-package test run. `session_run_helpers.go` — already documented as "extracted to keep that file under the complexity ratchet" — loses its biggest dependency.

#### S-6 [P2] verify-after-edit is a standalone command runner sitting in `package agent`, re-implementing exec's process discipline

- `agent/verify.go:1-133` builds its own `exec.Cmd`: `sh -c` (`:96`), `SysProcAttr{Setpgid}` (`:101`), `Cancel` killing `-pgid` (`:103-107`), `WaitDelay` (`:108`), `execpkg.CommandEnv()` (`:99`) — the same discipline as `exec/local.go:190-204` and `:371-380`.
- `5 * time.Second` is hardcoded three times with no shared const: `exec/local.go:204`, `exec/local.go:380`, `verify.go:108`.
- Naming: the POSIX implementation is `verify.go` with `//go:build !windows`; its sibling is `verify_windows.go` and the shared half is `verify_common.go`. Go convention puts platform code in `verify_unix.go`.

Fix: move the runner into `agent/exec` as `RunShell(ctx, dir, command, outputLimit)` (it already imports `execpkg`); `agent` keeps `verifyRepairPrompt` and `detectVerifyCommand` (`verify_common.go`).

#### S-7 [P2] `agent/tools/sprintwriter` is a domain workflow nested inside the generic tool library

- 6 files / 1,776 LOC. Only external importer is `pipeline/handlers/backend_native.go` (constructors + options).
- It imports `agent/tools` for exactly two symbols: `Completer` (`agent/tools/completer.go:11`) and `ResolveUnderRoot` (`completer.go:47`).
- That `ResolveUnderRoot` exists *only* for this package is stated in its own doc: "exported seam for the sibling domain package agent/tools/sprintwriter" (`completer.go:45-47`), and `Completer`'s doc says the same (`completer.go:22-25`).

A domain package that has to export seams into the generic library it lives under is a package in the wrong place. Making it a sibling (`agent/sprintwriter` or `pipeline/sprintwriter`) removes the awkward direction of the seam.

#### S-8 [P2] `tools/completer.go` is a grab-bag: the Completer interface + path confinement + symlink resolution

`completer.go:11` (interface), `:44` (`resolveUnderRoot`), `:84` (`evalSymlinksLeniently`). Its ABOUTME lists only the interface (`:1-3`). Split into `pathguard.go` so the filename tells you where a helper lives.

#### S-9 [P2] `agent/profile.go` is misnamed and duplicates its own tool list

`agent/profile.go:1-54` holds `builtInToolsForConfig` + `resolvedProvider` — a per-provider built-in tool set, not a "profile", and the only file in `agent` without an ABOUTME. The two 6-element `[]tools.Tool` literals (`:20-28` and `:30-39`) are identical except for `tools.NewEditTool`. Build once, conditionally insert the edit tool; rename to `builtin_tools.go`.

#### S-10 [P2] Two different "checkpoint" concepts share a name, a type, and an event type

- Turn-budget checkpoints: `agent/checkpoint.go:11` `evalCheckpoint`, `agent/config.go:74` `Checkpoints []Checkpoint`, emitted as `EventCheckpoint` at `agent/session.go:306`.
- Durable turn snapshots: `agent/turn_checkpoint.go:249` emits **the same** `EventCheckpoint` with text `"turn-checkpoint: resumed mid-node at turn N"`.

`format.go:51` renders both as `⏱ checkpoint: …`, and `EventCheckpoint`'s doc (`agent/events.go:44-46`) describes only the turn-budget meaning — the doc is wrong for one of its two producers. Any consumer counting checkpoints will count resumes.

#### S-11 [P2] Per-turn state is threaded as a 6-to-11-parameter bundle through the whole loop

Functions with ≥ 8 parameters (measured): **6**.

| function | params |
|---|---|
| `agent/session.go:393` `handleToolCalls` | 11 |
| `agent/session.go:351` `handleNoTools` | 9 |
| `agent/session_run.go:297` `rejectTruncatedToolCalls` | 9 |
| `agent/session.go:250` `runOneTurn` | 7 |
| `agent/session.go:299` `executeTurn` | 7 |
| `agent/session_events.go:19` `emitTurnMetrics` | 7 |

All of them carry the same tuple `(turn, turnStart, tracker, prevCacheHits, prevCacheMisses, result, ts)`. `emitTurnMetrics` is called with the identical 7-argument spell at 5 sites (`session.go:411,418`; `session_run.go:247,257,324`).

The function bodies are small (gate works). The width is what remains. One `turnCtx` built per turn collapses 7 signatures and gives a place to hang the *next* per-turn signal without another parameter.

#### S-12 [P2] `SessionConfig` is a 38-field god struct mixing five unrelated concerns

`agent/config.go:18-215`. Groups that do not belong together:

- sandbox/jail: `WritablePaths` `:127`, `WritablePathsSet` (`:132`-ish), `WritablePathsMode` `:143`, `Backend` `:150`
- verify: `VerifyAfterEdit` `:51`, `VerifyCommand` `:57`, `MaxVerifyRetries` (`:70`-ish), `VerifyOnBreach` (`:65`), `VerifyBroadCommand` `:79`
- guards: `MaxCostUSD` `:155`, `NoProgressTurns` `:160`
- guardrail: `Guardrail` `:167`, `GuardrailContext` `:172`
- tool access: `ToolAccess` `:118`

Also a doc-ordering casualty: `VerifyBroadCommand`'s doc block (`:76-79`) sits *after* `Checkpoints` (`:74`), so the verify fields are not contiguous. Grouping into `JailConfig` / `VerifyConfig` / `GuardConfig` sub-structs keeps field access identical and puts each `validate*` next to the fields it validates (today `Validate` walks five helpers at `config.go:274-294`).

#### S-13 [P2] `GuardrailRequest` re-declares `GuardrailContext`'s three fields and copies them one by one

`agent/guardrail.go:19-25` (`NodeID`, `Role`, `IsSubagent`) vs `guardrail.go:46-50` (same three), copied at `guardrail.go:179-183`. Embed `GuardrailContext` in `GuardrailRequest`; one field can't drift.

#### S-14 [P3] `session_loop.go`'s ABOUTME claims ownership it does not have

`agent/session_loop.go:2`: "Owns the per-turn durable snapshot lifecycle for sub-node resume (#427)". The lifecycle lives entirely in `agent/turn_checkpoint.go` (`:231` restore, `:257`/`:375` persist/clear). `session_loop.go` only calls it (`:32,36,42`).

#### S-15 [P3] sprintwriter over-exports internals; no package docs anywhere

`RunOne` (`runone.go:18`), `LoadContract` (`tool.go:107`), `SprintRunResult` (`tool.go:88`) are documented as "used by callers (Execute and dispatch_sprints)" — both in the same package (`tool.go:225`, `dispatch.go:255`). An external grep of `sprintwriter.` finds only `NewWriteEnrichedSprintTool`, `NewDispatchSprintsTool`, and the `With*` options. Un-export or document them as embedder API. Combined with the missing package doc comments in all four packages (see Scope), the exported surface of `agent` (165 exported funcs, 58 without doc comments, boilerplate `Name/Description/Parameters/Execute` excluded) is larger than it needs to be and only `package tracker` has an API-surface golden (`api_surface_test.go`).

---

### 2. Duplication

#### D-1 [P1] `writeFile` and `writeSprintFile` are byte-identical (diff = 1 line: the receiver)

- `agent/tools/generate_code.go:342-356` vs `agent/tools/sprintwriter/tool.go:257-271`.
- Both carry the identical 11-line `//jail:allow-unjailed-fallback env==nil ⟹ no active jail` rationale — a **security-relevant audit marker duplicated verbatim**, so a future linter/tooling change has two places to satisfy.
- Same pair of tools also duplicates:
  - option triples: `WithGenerateModel/Provider/WorkDir/Env` (`generate_code.go:29-62`) vs `WithSprintWriterModel/Provider/WorkDir/Env` (`tool.go:30-79`) — same bodies, different names, ~50 LOC;
  - output-dir defaulting + clamping: inline at `generate_code.go:137-159` vs `resolveOutputDir`+`absOutputDirNoRoot` at `tool.go:179-207`;
  - LLM-call-then-write scaffolding: `generateSequential`/`generateSingleCall` (`generate_code.go:165-279`) vs `authorPass`/`auditPass` (`runone.go:112-181`).

Fix: one exported `tools.WriteViaEnv(ctx, env, absPath, content)` owning the jail marker, and one `resolveOutputDir(workDir, arg)` helper. Removes ~60 LOC and exactly one copy of the security comment.

#### D-2 [P2] Two markdown-fence strippers with different rules

`agent/tools/generate_code.go:306` `stripMarkdownFences` (strips if the *first* line has a fence; scans back for the last fence) vs `agent/tools/sprintwriter/audit.go:197` `trimEnclosingMarkdownFence` (requires the *last* line to be exactly ```` ``` ````). `runone.go:33` applies the second to author output. A trailing blank line after the fence is handled differently in the two paths. One helper.

#### D-3 [P2] Truncation implemented four ways, three marker formats

- `agent/tools/truncate.go:12` `truncateOutput` (keeps `maxLen/2` tail + `[... truncated N characters ...]`)
- `agent/verify_common.go:119` `truncateTail` (keeps `n` bytes but counts the prefix inside the budget, `...(truncated)`)
- `agent/exec/local.go:265` `tailBuffer` (streaming ring, no marker; `StdoutTruncated`/`BytesDropped` flags on `CommandResult`)
- `agent/localize.go` scanner caps (`scannerInitialBuf`/`scannerMaxLineBytes`, `:19-30`)

The streaming one has a real reason to exist; the other three are one job.

#### D-4 [P2] `drainSteering` exists twice and only one copy is reachable

- `agent/session_run.go:57` `drainSteering` over `<-chan string`.
- `pipeline/engine_run.go:615-619` `drainSteering` over `map[string]string`, with the comment "Mirrors agent/session_run.go:drainSteering()".
- `agent.WithSteering` (`agent/steering.go:6`) has **no production caller**: nothing outside `agent/*_test.go` references it, and the pipeline's `WithSteeringChan` (`pipeline/engine_options.go:87`) never reaches a `Session`. Same for `EventSteeringInjected` (`agent/events.go:25`), emitted only from the dead path (`session_run.go:64`).

`agent/steering.go` is a 10-line file for one option function whose feature is never wired. Delete it (+ `drainSteering`, + the event constant + `Session.steering`) or wire it from the pipeline; either ends the ambiguity about which layer owns steering.

#### D-5 [P2] `spawn_agent` is a tool with no production implementation of its runner

- `tools.SessionRunner.RunChild` (`agent/tools/spawn.go:15`): **no non-test type implements it anywhere in the repo.**
- `agent.WithSessionRunner` (`agent/session.go:49`): no non-test caller (only a comment reference at `pipeline/events_jsonl_entry.go:170`).
- Therefore `registerSpawnTool` (`agent/session_tools.go:19-27`) never registers anything in production, and `Session.sessionRunner` is always nil.
- Dead downstream: `format.go:92-96` spawn_agent rendering, the `SessionRunner` plumbing in `session.go:47-51`, and the tool's whole JSON schema.

~90 LOC of prod code + a tool the model is told about only when it can never exist. Either delete, or implement the runner in the pipeline (the only place that could build a child session).

#### D-6 [P2] Two JSON field scrapers for tool input

`agent/format.go:140` `parseToolInput` (map[string]RawMessage → map[string]string) vs `agent/guardrail.go:139` `commandField` (same decode idiom, one field, different failure policy: guardrail returns the raw payload on malformed JSON, format returns an empty map). One `toolInputFields(raw) (map[string]string, error)`; the caller decides the fallback.

#### D-7 [P2] `SessionProgress` is a third hand-maintained copy of session state

- Struct: `agent/turn_checkpoint.go:76` — 18 fields.
- Written by `captureProgress` (`turn_checkpoint.go:284-313`), unpacked by `applyResumeProgress` (`turn_checkpoint.go:315-345`), both ~30 lines of field-by-field assignment against `result`, `s`, `ts`, `tracker`.
- The same state is *also* the live fields on `Session` (`session.go:57-80`, 16 fields) and `turnState` (`session.go:162-170`).

Adding one accounting field means three edits and no compiler help; a missed line silently drops state on resume (the exact class of bug #596 was written to fix). Cheapest guard: a reflection test asserting `captureProgress` sets every `SessionProgress` field to a non-zero value when all inputs are populated.

#### D-8 [P3] Small repeated literals and helpers

- `"no matches for pattern %q"` — `tools/glob.go:63` and `tools/grep.go:147`.
- nil-or-zero int helpers: `agent/context_window.go:40` `intVal` vs `agent/session_usage_label.go:66` `positive`.
- `const maxEmptyResponseRetries = 2` declared inside a function body (`session.go:355`) while every other cap is a package const (`session.go:159` `maxReflectionTurns`, `compaction.go:13` `defaultProtectedTurns`).
- Duplicated comment: the `latestToolResultErrors` doc (`session.go:423-427`) is repeated almost verbatim inside `turnHasEdits` (`session.go:461-464`).
- `agent/session_pricing.go:6-14`: `pricingProvider`'s doc comment is fused into `pricingModel`'s — the ABOUTME paragraph runs straight into the provider description with no blank line, so `pricingProvider` has no doc of its own.

---

### 3. Complexity hotspots

No function exceeds 76 LOC, so there is nothing for the gate to grandfather. The hotspots are widths, not depths.

#### C-1 [P2] Struct widths

| type | fields | file |
|---|---|---|
| `SessionConfig` | 38 | `agent/config.go:18-215` (see S-12) |
| `Event` | 23 | `agent/events.go:63-97` |
| `SessionResult` | 23 (incl. 4 deprecated bools) | `agent/result.go:125-161` |
| `SessionProgress` | 18 | `agent/turn_checkpoint.go:76-99` (see D-7) |
| `Session` | 16 | `agent/session.go:57-80` |
| `turnState` | 7 | `agent/session.go:162-170` |

`Event` (23 fields, `agent/events.go:63-97`) is the widest single carrier in the slice and it is written as a struct literal at **every** emission site (≈35 `s.emit(Event{…})` literals across `agent/*.go`), which is what makes the field-attribution inconsistency in K-1 possible.

#### C-2 [P2] Parameter width — see S-11 (6 functions with ≥8 params, 5 identical 7-arg call sites).

#### C-3 [P3] Largest files, all near the gate: `session.go` 608, `localize.go` 540, `exec/local.go` 497, `session_run.go` 493, `exec/jail_linux.go` 443, `tools/grep.go` 430, `turn_checkpoint.go` 410, `tools/apply_patch.go` 397. Four files carry an explicit "extracted to satisfy the gate" note:
- `agent/session_loop.go:1` "extracted from session.go to keep it under the file-size gate"
- `agent/session_run.go:1` "extracted to reduce session.go file size"
- `agent/session_run_helpers.go:1` "extracted … to keep that file and its functions under the complexity ratchet"
- `agent/tools/sprintwriter/tool.go:195` "Split out of resolveOutputDir to keep that method's branching within the complexity budget"

The gate is being satisfied by *splitting*, not by *simplifying*, which is why `session_run_helpers.go` is now a grab-bag (assembleSystemPrompt, appendPriorEpisodeSummaries, writeSummaryLines, assembleUserInput, runOneToolCall, isTerminalSuccess, readOnlyBasePrompt) with no shared theme. Worth watching; nothing to do now.

---

### 4. Dead / stale

#### X-1 [P1] Six of fourteen `EventError` emissions are invisible to the formatter

`Event` carries the error message in two different fields — `Err error` and `Text string`. `FormatEventLine` routes `EventError` to `formatErrorLine` (`agent/format.go:21-22`), which returns `""` unless `evt.Err != nil` (`agent/format.go:34-40`).

- With `Err` (8): `session.go:316,382,409`, `session_run.go:40,48,302,371`, `guardrail.go:210`.
- With `Text` only (6): `session.go:342` (verify-after-edit failure), `session.go:370` (empty-response diagnostic), `turn_checkpoint.go:237,244,274,380` (all four turn-checkpoint warnings).

So the empty-response retry diagnostic, the verify-after-edit warning, and every turn-checkpoint restore/save/cleanup warning render as nothing in the console/TUI. A struct literal accepts both fields, so nothing catches it — a `s.emitError(turn, err)` helper would (see K-1).

#### X-2 [P2] Deprecated stop-reason booleans are still read by two production consumers

`agent/result.go:125-146` marks `MaxTurnsUsed`, `LoopDetected`, `NodeCostExceeded`, `NoProgressDetected` as "DEPRECATED derived views kept for one release" and points at `Disposition`. Still read in production at:
- `pipeline/handlers/codergen.go:400` (`sessResult.NodeCostExceeded`) and `:403` (`NoProgressDetected`)
- `cmd/tracker-swebench/agent-runner/main.go:228` (`result.MaxTurnsUsed`)

and still set at `session.go:238,261,268,410` (which then re-derives `Disposition` from them at `result.go:107`). The removal window is already open; the two read sites are the whole remaining work.

#### X-3 [P2] `compaction.go` branches on tool names that never existed as tools

`agent/compaction.go:19-23` matches `"read_file"`, `"execute_command"`, `"grep"` alongside the live `"read"`, `"bash"`, `"grep_search"`. The legacy alternatives are unreachable. Harmless at runtime, but it misleads a reader into thinking those tools exist and it is the reason nobody noticed `format.go`'s `"grep"` case is also dead (S-1).

#### X-4 [P2] `editToolNames` contains `notebook_edit`, which is not a tool

`agent/verify_common.go:37`. Verified: no `notebook_edit` tool exists in the repo. `verify_test.go:220-228` asserts the table, so the dead entry is pinned.

#### X-5 [P3] Comment volume and issue-number density is now a reading tax

22% comment lines; 219 `#NNN` references. Worst offenders:
- `exec/parent_death_linux.go` 56/77 lines (72%) — including a paragraph correcting a *past review's* claim ("the earlier coderabbitai review (#272 round 2 …) cited a web result claiming the signal is thread-scoped — that result was outdated …"). That is PR history, not source documentation.
- `exec/jail.go` 158/334 (47%) — much of it enumerating rejected review comments (`#275 review, Copilot jail.go:162`, `:95`, `:101`, `:225`).

*Why it smooths development:* the load-bearing invariants should stay; the review archaeology belongs in the commit message. A reader currently has to separate the contract from the history in three of the four heaviest-commented files.

#### X-6 [P3] No package doc comment in any of the 4 packages; 3 files have no ABOUTME

`agent/memory.go:1`, `agent/tools/apply_patch.go:1`, `agent/profile.go:1`. The other 56 files carry one, so the convention is one grep away from being enforceable (`grep -L ABOUTME`). Also no `// Package exec …` doc, which is where the "future extensibility to Docker/SSH/K8s" claim (`exec/env.go:1-2`) should be qualified — `LocalEnvironment` is `//go:build !windows` and is the *only* `ExecutionEnvironment` implementation in the repo, so on Windows the interface has zero implementations.

---

### 5. Consistency

#### K-1 [P1] `EventError` is written two ways, and only 2 of 14 sites carry `Event.Turn`

- Field split: 8 sites use `Err`, 6 use `Text` (see X-1).
- Attribution: only `session_run.go:302` and `:371` set `Turn`. The other 12 (`session.go:316,342,370,382,409`, `session_run.go:40,48`, `guardrail.go:210`, `turn_checkpoint.go:237,244,274,380`) leave `Turn: 0`, so a post-hoc reader (activity log, run.json rollups) cannot attribute them to a turn even though the turn is in scope at every one of those sites (`turn` is a parameter of `executeTurn`, `handleNoTools`, `handleToolCalls`, `runOneToolCall`).
- `SessionID` is set at all 14 by hand.

Fix: `func (s *Session) emitError(turn int, err error)` and `emitErrorText(turn int, text string)` next to `emit` (`session_events.go:12`). That is one helper that fixes X-1 and K-1 together, and removes 14 hand-written literals.

#### K-2 [P2] Two tool-registration semantics in one package, chosen by call order

- Overwrite: `WithTools` (`session.go:33-39`) calls `s.registry.Register(t)` unconditionally.
- Skip-if-present: `registerBuiltinTools` (`session.go:127-134`), `registerStatusTool` (`session_tools.go:13-15`), `registerSpawnTool` (`session_tools.go:24-26`) all do `if s.registry.Get(name) == nil { Register }`.

So the same `SessionOption` overrides a built-in if applied before `NewSession`'s built-in pass, and is silently ignored if a custom tool of the same name was registered by another option earlier. `NewSession` then throws the whole registry away under `IsToolAccessRestricted` (`session.go:119`) and rebuilds via `restrictedRegistry` (`session_tool_access.go:20`), which re-derives `NewReadOnlyTools` a second time — the comment calls this "defense in depth" (`session.go:112-118`, rebuild at `:119`) while the code path is simply double work.

Fix: one `Registry.RegisterIfAbsent` used by all four, and build the registry in the restricted shape from the start.

#### K-3 [P2] `LocalEnvironment`'s file operations ignore the `ctx` they accept

`ReadFile` `exec/local.go:96`, `WriteFile` `:119`, `RemoveFile` `:164`, `Glob` `:476` all take `ctx context.Context` and never read it; `ExecCommand` does. `ExecutionEnvironment` (`exec/env.go:41-52`) advertises ctx on every method, and `localize`/`verify` both pass real contexts. Either check `ctx.Err()` at entry or document the file ops as non-cancellable in the interface comment.

#### K-4 [P2] `glob`'s advertised `**` is not implemented

- `agent/tools/glob.go:38` tells the model: `"The glob pattern to match (e.g. '*.go', 'src/**/*.ts')."`
- `t.env.Glob` → `filepath.Glob` (`exec/local.go:476-480`). In Go's `filepath.Match`, `**` is just two `*` in a single segment.
- Verified: `filepath.Glob("src/**/*.ts")` returns `[src/deep/b.ts]` and **not** `src/a.ts`.
- `agent/session_run_helpers.go:29` tells the model to use relative paths with this tool, so the wrong hint is in the prompt path the model actually reads.

Fix: either drop the `**` example from the schema or implement doublestar in `exec.Glob`.

#### K-5 [P3] Two error-prefix conventions in `Registry.Execute`

`"error: unknown tool %q"` (`tools/registry.go:135`) vs `"Tool error (%s): %s"` (`:145`). Cosmetic, but both strings go straight to the model as the tool result.

#### K-6 [P3] Two safety postures for `cmd.Process` in the same kill path

`exec/local.go:198-200` and `:377-379` dereference `cmd.Process.Pid` unguarded; `verify.go:92-96` guards `if cmd.Process == nil`. Both end up in `cmd.Cancel`; only one of the three is defensive.

#### K-7 [P3] `Event.ToolError` is a `string` carrying a bool

`boolToErrStr` (`session.go:594`) returns `"true"` or `""` so that `formatToolEnd` can test `evt.ToolError != ""` (`format.go:128`). `ToolResult.IsError` is a bool; the event re-encodes it as a sentinel empty string, which then makes an empty *error message* indistinguishable from "no error".

#### K-8 [P3] `report_status` declares `CachePolicyMutating` but its comment says "never cache"

`tools/report_status.go:50` with the comment at `:49`. `CachePolicyMutating` does more than skip caching: it calls `s.cache.invalidateAll()` (`session_run.go:474-477`), so narrating progress wipes every cached tool result. `CachePolicyNone` also never caches and does not nuke the cache — which is what the comment claims the intent is.

---

### 6. Test seams

#### T-1 [P2] `agent/session_test.go` is 2,294 LOC — 17% of all slice test code in one file

It holds the whole loop contract: empty-response handling, loop detection, truncation rejection, verify-after-edit, compaction, disposition, cache stats, observability. It is the file every turn-loop change touches, and its size is why it needs a `mustNewSession` helper (`session_test.go:59`) and a single `mockCompleter` (`:37`) shared by 40+ tests.

The helpers are good; the file is the problem. Splitting by concern (`session_loop_test.go`, `session_verify_test.go`, `session_compaction_test.go`) with the existing helpers in `session_helpers_test.go` is a pure move.

#### T-2 [P2] Two tests pin the drift instead of catching it, and nothing cross-checks the tables

- `agent/format_test.go:85` uses `ToolName: "grep"` — a name no tool has (`tools/grep.go:44` is `grep_search`), so the test passes against a branch that never runs in production.
- `agent/verify_test.go:220-228` asserts `isEditTool` for the `editToolNames` map, including the nonexistent `notebook_edit`.

Missing test (15 lines, would have caught S-1 and X-4): walk every `tools.Tool` the session can register, and assert each has (a) a `formatKnownToolStart` case that isn't the generic fallback, (b) an `isEditTool` classification consistent with whether it calls `env.WriteFile`, (c) a `compactSummary` branch. This kind of capability/registry agreement test is cheap because the registry is already enumerable via `Registry.Definitions()` (`tools/registry.go:108`).

#### T-3 [P3] Two conventions for test-only seams

- package-level mutable var: `exec/jail_linux.go:302` `safeMkdirAllAfterMkdirat` (documented as "a test seam … Always nil outside tests").
- struct field with no production writer: `sprintwriter/dispatch.go:31` `retryBackoff`, overridden by same-package tests (`dispatch_sprints_test.go`).

Both work; the slice would be easier to reason about with one convention (the field is preferable — it can't leak across parallel tests).

#### T-4 [P3] The verify loop is only reachable through a real shell

`verifier.run(ctx)` (`agent/verify.go:71`) always spawns `sh -c` via `runCommand` (`:88`, `:96`). Testing the retry/repair logic therefore requires writing a real counting script (`buildCountedVerifyCmd` in the tests) instead of a 3-line stub. A `runFn func(context.Context) (verifyResult, error)` field on `verifier` (nil → the real runner) would make `runVerifyLoop`/`runVerifyAttempt`/`finalVerifyPass` (`session.go:502-570`) unit-testable without process spawning.

---

### 7. Seam opportunities (all small, all reversible)

| # | change | why it smooths development |
|---|---|---|
| O-1 | `WritingTool` / `CommandTool` capability interfaces (or exported name consts) replacing the 5 name tables (S-1) | new tool = one method, not 5 switch edits in 2 packages; the `format`/`verify`/`compaction` drift becomes impossible |
| O-2 | one `exec.Resolve(root, rel)` used by all 7 containment sites (S-2) | an escape fix lands once instead of seven times; kills the symlink-awareness asymmetry |
| O-3 | `turnCtx{turn, start, tracker, resp, cacheHits0, cacheMisses0, result, ts}` (S-11) | collapses 6 signatures and gives the next per-turn signal a home |
| O-4 | `s.emitError(turn, err)` / `s.emitErrorText(turn, text)` on `Session` (K-1, X-1) | 14 hand-written literals → 1 helper; fixes the invisible-error bug and the missing `Turn` attribution at once |
| O-5 | `SessionProgress` round-trip reflection test (D-7) | the 3-copy field list stops silently dropping state on resume |
| O-6 | `exec.RunShell(ctx, dir, cmd, limit)` for verify (S-6) | one place for Setpgid/Cancel/WaitDelay/CommandEnv instead of 3 |
| O-7 | delete `agent/steering.go` + `drainSteering` + `spawn_agent` or wire them (D-4, D-5) | ~100 LOC of unreachable surface the model/pipeline is told about but can never reach |
| O-8 | move `localize.go` to its own package (S-5) | `package agent` loses 540 LOC and localize gets its own test unit |

---

## Top 5 proposals

| # | title | what changes | cost | risk | payoff |
|---|---|---|---|---|---|
| 1 | Tool-name tables → capability interfaces (S-1, T-2) | add `WritingTool`/`CommandTool` optional interfaces (mirroring the existing `CachePolicyProvider`/`TerminalTool`) or export tool-name consts from `tools`; derive `editToolNames`, `formatKnownToolStart`, `compactSummary`, `defaultToolOutputLimit`, `commandBearingTools`; add the registry-agreement test | M | low — pure derivation, plus one test that will fail until `format.go`'s `"grep"` and `verify_common.go`'s `notebook_edit` are fixed | fixes a live formatting miss (`grep_search`), a pinned-by-test drift, and the missing verify trigger for `generate_code`/`write_enriched_sprint`; one place to register a tool |
| 2 | One `emitError` helper + event-attribution sweep (K-1, X-1) | add `emitError(turn, err)` / `emitErrorText(turn, text)`; replace the 14 `EventError` literals; make `formatErrorLine` render `Text` too | S | very low — additive helper, mechanical replacement | 6 error events currently render as nothing in the console/TUI start showing; 12 events gain the `Turn` the rollups need |
| 3 | Collapse the 7 path-containment copies onto one helper (S-2) | `exec.Resolve(root, rel)` + `tools.ResolveUnderRoot` delegation; delete `GrepSearchTool.safePath` and `safePatchPath`; align `withinDir`/`isSubpathOf`/`sprintPathWithin` | S–M | low — each copy already has tests; keep the error strings stable | ~120 LOC removed; symlink awareness becomes uniform instead of per-copy; one place for the next escape fix |
| 4 | `ExecCommand` → `ExecCommandWithLimit(…, 0)` + `CommandSpec` on the interface (S-3, S-4) | delete the duplicated cmd setup and the inline error translation; move the capped exec onto `ExecutionEnvironment` (or a `LimitedExecutor` capability) so `pipeline/handlers/tool.go:457` stops type-asserting `*LocalEnvironment` | M | medium — touches the exec interface and one caller in `pipeline/handlers`; the varargs `env ...[]string` becomes a field | ~60 LOC removed, one place for every `exec.Cmd` safety field, output capping stops being a concrete-type privilege |
| 5 | Split the ratchet-file grab-bag and re-home the stateless subsystems (S-5, S-7, S-8) | move `localize.go` (540 LOC) to its own package; split `tools/completer.go` into `completer.go` + `pathguard.go`; promote `sprintwriter` to a sibling of `tools` | M | low — no behavior change, imports only | `package agent` loses 12% (540 LOC) of unrelated code; two misnamed/grab-bag files stop misleading; `sprintwriter` stops exporting seams *up* into the library it lives under |

Deferred / not proposed: the `SessionConfig` god-struct split (S-12) and the `SessionProgress` de-duplication (D-7) are real but larger; a round-trip reflection test (O-5) is the cheap first step on the latter.
