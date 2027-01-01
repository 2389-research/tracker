# Hygiene audit — tui-transport

Audited at main `9e05ceab`, clean tree. Read-only: no repo file was modified.

## Scope

| package | prod files | prod LOC | test files | test LOC |
|---|---|---|---|---|
| `tui/` | 26 | 6220 | 30 | 5205 |
| `transport/chatops/` | 11 | 1959 | 22 | 1849 |
| `transport/cli/` | 1 | 166 | 1 | 115 |
| `transport/conformance/` | 1 | 321 | 1 | 145 |
| `cmd/trackerbot/` | 4 | 655 | 5 | 223 |
| `cmd/trackerchat/` | 1 | 88 | 0 | 0 |
| **total** | **44** | **9409** | **59** | **7537** |

Consumers outside the slice: `cmd/tracker` is the only other importer of `tui`
(19 identifiers), `transport/chatops` is imported by both bots + `transport/cli`.
Complexity gate (`scripts/complexity/baseline.txt`) grandfathers exactly 3 entries
in this slice: `filesize|./tui/interview_content.go|-|927`,
`filesize|./tui/agentlog.go|-|736`,
`cyclo|./tui/agentlog.go|(*AgentLog).applyStreamMsgContent|9`.
Everything else is under the gate (verified with local `gocyclo -over 8` and
`gocognit -over 8`: one hit, the grandfathered one).

---

## Findings

### 1. SEAMS & STRUCTURE

#### F1.1 — `transport/chatops` is documented as transport-neutral but the copy, the mention grammar, and the identifiers are all Slack (P1)
The package doc (`transport/chatops/doc.go:1-8`) says "transport-neutral core … a new chat
transport is a ThreadUI + auth, not a rewrite". The reality:

- `transport/chatops/runner_commands.go:14-23` — `helpText` says "*trackerbot* — run Tracker
  pipelines from Slack" and tells the reader to type ``@trackerbot status``. Two more
  `@trackerbot` strings at `:94` and `:112`.
- `transport/chatops/intent.go:177-186` — `stripMention` parses Slack's `<@BOTID>` token; it
  runs on every text path (`:39`, `:88`), including the CLI REPL where it can never match.
- `transport/chatops/interviewer.go:18` — `errGateCanceled = errors.New("slack gate canceled")`.
- `transport/chatops/store.go:17`, `:22`, `views.go:8`, `runner.go:57,60,63,66` — the neutral
  core's identity key is literally named `ThreadTS` and carries `json:"thread_ts"`.
- 53 lines across `transport/chatops/*.go` mention Slack / `thread_ts` / `@trackerbot`.
- All core output is Slack mrkdwn (`*bold*`, `` `cmd` ``, `_italic_`, emoji): e.g.
  `delivery.go:52-64`, `runner_commands.go:89-95`, `runner.go:139`, `status.go:187-202`.

`transport/cli/cli.go:100-103` posts those strings verbatim (`fmt.Fprintln`), so
`trackerchat` → `help` prints "*trackerbot* — run Tracker pipelines from Slack" and
"`@trackerbot retry`" to a terminal user. The boundary is real for *gate rendering*
(`cli.go:129-141` `renderGate` is genuinely transport-specific) but not for copy.

*Fix (S):* add `Tokenizer`/`Name`/`HelpText` fields to `RunnerDeps` (or a
`Renderer` interface) and move `helpText`, the `@bot` strings, and `stripMention` into
`cmd/trackerbot`; keep `chatops` strings plain. *Why:* makes a third transport a
config job, and fixes visible wrong output in `trackerchat` today.

#### F1.2 — `adaptEvent`'s "sole importer" claim is false; 7 of 26 tui files import the engine (P2)
`tui/adapter.go:2` states "The ONLY file in the TUI package that imports pipeline, agent,
and llm engine types." Actual importers of `pipeline`/`llm`/`handlers`:
`adapter.go:8-10`, `autopilot_interviewer.go:10-11`, `interview_content.go:13`,
`interviewer.go:14-15`, `messages.go:6-7`, `state.go:10-11`, `statusbar.go:11`
(6 files beyond the adapter). `tui/messages.go:7` and `tui/statusbar.go:11` are the
interesting ones: the message DTOs and the status bar are welded to engine types
(`handlers.Question`, `pipeline.TerminalStatus`, `pipeline.OverrideDetail`).

*Fix (S):* correct the ABOUTME to "the adapter is the *mapping* seam; engine types also
appear in messages.go, state.go, statusbar.go". *Why:* the comment is the only guide a
newcomer has to the intended layering, and it currently misstates it.

#### F1.3 — chatops' "no pipeline types" claim is false at package level (P3)
`transport/chatops/views.go:5-6`: "It is decoupled from the engine's `*ManagedRun` so the
transport layer needs no pipeline types." True for `RunView` alone, false for the package:
`delivery.go:14`, `runner.go:17`, `interviewer.go:12-13`, `intent.go:13-14`, `notify.go:10`,
`status.go:11` all import `pipeline`/`handlers`/`agent`/`llm`/root `tracker`. The package
cannot be built without the engine.

#### F1.4 — `transport/conformance` is a production package that depends on `testing` (P2)
`transport/conformance/conformance.go:1-321` imports `"testing"` at `:6` and exposes only
`RunInterviewerSuite(t *testing.T, …)` (`:57`). It is imported by exactly one file:
`transport/chatops/conformance_test.go:7`. Because it is not a `_test` package, `testing`
and its flag registration become part of the module's non-test API, and the package shows
up in every `go build ./...` / govulncheck / dependency scan.

*Fix (S):* either accept a `testing.TB` and move it to `transport/conformance/conformancetest`
(or `internal/…` so it can't be depended on externally). *Why:* removes a test-only
dependency from the production build graph and labels the package's purpose.

#### F1.5 — the shared conformance suite covers one of the two gate interviewers (P2)
`transport/chatops/conformance_test.go:15` is the only run of the suite. `tui.BubbleteaInterviewer`
declares the identical 8-interface family (`tui/interviewer.go:20-27`) but never runs it,
even though Mode 2 is trivially drivable with a fake `SendFunc` — `tui/interviewer_test.go:19`
already does exactly that in miniature. So the "executable definition of a correct
interviewer" (conformance.go:53-56) does not actually guard the TUI.

*Fix (S):* add `tui/interviewer_conformance_test.go` (≈40 lines, mirroring the chatops one:
`Answer` delivers on the captured `ReplyCh`). *Why:* one suite, both implementations; a
future gate-contract change is then verified once for both.

#### F1.6 — interviewer capability matrix is inconsistent across the three implementations (P2)
- `tui.BubbleteaInterviewer`: all 4 base + 4 context interfaces (`tui/interviewer.go:20-27`), **no** `GateAware`.
- `tui.AutopilotTUIInterviewer`: only 4 base (`tui/autopilot_interviewer.go:15-18`) — no context variants, so
  a per-gate timeout (`handlers.ChoiceContextInterviewer`, `pipeline/handlers/interviewer_context.go:22`)
  cannot cancel an autopilot gate; `flashDecision` blocks on its own timer (`:117`, `:131`).
- `chatops.ThreadInterviewer`: 8 + `GateAware` + `Cancel` + `SetPipelineContext` (`transport/chatops/interviewer.go:52-59, 81, 103`).

Consequence: the human handler's capability probing (`pipeline/handlers/human_gate_aware.go:82`,
and the #599 context assertions) gives different behaviour per transport.

*Fix (S):* add the 4 context variants to `AutopilotTUIInterviewer` delegating to the inner
autopilot when it supports them, or document it as a deliberate downgrade. *Why:* the #599
gate-timeout contract currently holds for 1 of 3 implementations.

#### F1.7 — `tui.Modal` is coupled to all 5 content types by a type switch (P2)
`tui/modal.go:83-97` — `propagateSize` type-switches over `*FreeformContent`,
`*HybridContent`, `*ReviewContent`, `*ReviewHybridContent`, `*InterviewContent` and calls
`SetWidth` or `SetSize` on each. Every new modal type must edit `Modal`. Sizes are also
pushed a second, different way from the App (`tui/app.go:224-230` passes width/height into
the constructors). Two propagation mechanisms, one of them a closed switch.

*Fix (S):* add `type Sizable interface{ SetSize(w, h int) }` next to `ModalContent`
(`tui/modal.go:15`), implement on the 5 types, and collapse `propagateSize` to one
assertion. *Why:* new gate content stops needing a `Modal` edit, and the constructor
width/height args can go away.

#### F1.8 — export surface of `tui` is ~10× the surface its one consumer uses (P2)
`tui` exports 184 top-level identifiers; `cmd/tracker` (the only external consumer)
references 19 of them: `AdaptAgentEvent, AdaptLLMTraceEvent, AppModel, BubbleteaInterviewer,
ColorOverride, MsgGateAutopilot, MsgNodeCompleted, MsgPipelineDone, NewAppModel,
NewAutopilotTUIInterviewer, NewBubbleteaInterviewer, NewMode1Interviewer,
NewPipelineAdapter, NewStateStore, NodeEntry, NodeFlags, SendFunc, SendNotification,
StateStore`. The remaining ~165 (all 36 `Msg*` except 2, `ProgressTracker`, `SearchBar`,
`HistoryTrail`, `StyleRegistry`, `CompletionRow`, `SubgraphDepth`, `AdaptPipelineEvent`
outside the package, …) are internal to the package plus its own tests. `tui/doc.go:1`
calls itself "the tracker pipeline dashboard"; it is not a library.

*Fix (M):* nothing needs moving *yet*, but `internal/`-ing the package (or at least
declaring the 19-identifier contract in the doc) stops accidental growth. *Why:* the
package's public API is currently unowned.

---

### 2. DUPLICATION

#### F2.1 — the `"\n\n---\n"` gate-prompt delimiter is a protocol constant with no constant (P1)
Produced by: `pipeline/handlers/human.go:319`, `pipeline/handlers/human_interview_fallback.go:21`,
`pipeline/handlers/codergen.go:942` (and `pipeline/transforms.go:165`, a different suffix
with the same prefix). Parsed by: `tui/review.go:214` (`splitPromptAndPlan`, which documents
the convention at `:212`) and `tui/app.go:445` (a second inline `strings.Index` in
`buildLabeledFreeformContent`). `tui/review_hybrid.go:68` re-joins with the `---` variant.
Five call sites, five literal copies, two sides of a package boundary, zero shared symbol.

*Fix (S):* export `handlers.GatePromptSeparator` (or a `SplitGatePrompt(prompt) (label, body string)`
helper) and have both tui parse sites call it. *Why:* a change to the handler's prompt layout
today silently breaks the review/hybrid modal selection with no compile error.

#### F2.2 — textarea construction repeated 5×, plus 2 copies of the size clamp and 2 of the scroll divider (P1)
`textarea.New()` + Placeholder/Prompt/`ShowLineNumbers=false`/`SetWidth`/`SetHeight`/
`CharLimit = 0`/`FocusedStyle.CursorLine` appears at:
`tui/hybrid.go:20-32`, `tui/review.go:71-86`, `tui/review_hybrid.go:74-88`,
`tui/modal.go:333-345`, `tui/interview_content.go:119-134` (`makeTextarea` — the only one
already extracted). `FocusedStyle.Base = lipgloss.NewStyle().BorderForeground(ColorLabel)`
is repeated at `tui/review_hybrid.go:83-84` and `tui/hybrid.go:30-31`.
The default-size clamp `if width < 40 { width = 80 }; if height < 10 { height = 24 }` appears twice
(`tui/review.go:49-54`, `tui/review_hybrid.go:41-46`).
The `"─── … (%d%%) ───"` scroll-percent divider appears twice
(`tui/review.go:165-172`, `tui/review_hybrid.go:138-141`).

*Fix (S):* generalise the existing `makeTextarea` (`interview_content.go:119`) into
`newGateTextarea(width, height int, placeholder string) textarea.Model` plus two tiny
helpers (`clampReviewSize`, `reviewDivider`). Note `label_picker.go` is already the
successful precedent for exactly this kind of extraction. *Why:* five modals currently
drift independently on focus color, placeholder policy and char limit.

#### F2.3 — three duration formatters in the slice, two of them byte-identical (P2)
`tui/header.go:143-150` (`formatDuration` → `1m02s`), `transport/chatops/delivery.go:125-131`
(`shortDur` → `1m02s`), `cmd/trackerbot/slack.go:351-357` (`fmtDuration` → `1m 02s`).
The first two are the same function; the third differs by one space.
Fourth variant: `tui/progress.go:104-113` (`formatETA` → `"1m5s left"`).

*Fix (S):* one `internal/…` or `tui`-level `FormatDuration(d) string` + a caller-supplied
suffix/separator. *Why:* three copies of a rounding rule is three places to get minutes wrong.

#### F2.4 — `extractJSON` exists twice, byte-for-byte equivalent (P2)
`transport/chatops/intent.go:189-197` and `pipeline/handlers/interview_parse.go:88`.
Both brace-scan and tolerate surrounding prose/fences. `truncate` likewise:
`transport/chatops/delivery.go:224-230` vs `herdr/herdr.go:211` (cross-slice copy).

#### F2.5 — bot↔REPL wiring helpers duplicated between the two `cmd/` binaries (P1)
Identical functions in `cmd/trackerbot/main.go` and `cmd/trackerchat/main.go`:
`buildIntentResolver` (`main.go:135` / `:60`), `envOr` (`:146` / `:70`),
`envInt` (`:161` / `:74`), `newGateID` (`:171` / `:84`).
The `"claude-haiku-4-5"` default model string is written three times:
`cmd/trackerbot/main.go:141`, `cmd/trackerchat/main.go:66`, `transport/chatops/intent.go:20`
(where it is the private `defaultIntentModel` that `resolveIntentModel` falls back to).
The two `main()` bodies also duplicate the `tracker.Config` construction
(`cmd/trackerbot/main.go:51-60` vs `cmd/trackerchat/main.go:33-43`), including the
`#497` git-preflight workaround, and have drifted: `trackerchat` wires no `Store`
(no resume-after-restart), no `ConfirmOverUSD`, no `SweepOrphans`, no allowlist.

*Fix (S):* one `transport/chatops/wire` (or `cmd/internal/botwire`) helper —
`chatops.EnvOr/EnvInt/NewGateID/DefaultIntentResolver(cfg, envPrefix)` — and let both
`main()`s be ~30 lines. *Why:* the two transports drift apart silently today (trackerchat
already lacks three RunnerDeps).

#### F2.6 — `SearchBar` has two near-identical match builders (P2)
`tui/search.go:127-145` (`UpdateMatches`) and `:146-163` (`UpdateMatchesFiltered`) differ only
by an indirection through `filteredIndices`; the clamp block at `:142-144` is repeated at
`:160-162`. ~19 duplicated lines.

*Fix (S):* `UpdateMatches(lines)` = `UpdateMatchesFiltered(lines, identityIndices(len(lines)))`.
*Why:* the two copies are already subtly different in what `matches` indices mean, and
`agentlog_viewport.go:28` only calls the filtered one.

#### F2.7 — `StateStore` has ~10 copies of the same 5-line guarded accessor (P2)
`tui/state.go:137-208`: `NodeStatus`, `NodeError`, `NodeRetryMessage`, `IsThinking`,
`IsWaiting`, `GetPhase`, `PhaseElapsed`, `NodeDuration`, `NodeCost`, `NodeTokens` are all
`if ni, ok := s.nodeState[id]; ok { return ni.field }; return zero`. ~70 LOC.
Nobody can tell from a call site which of these is actually live (see F4.1).
*Fix (S):* one `func (s *StateStore) info(id string) (nodeInfo, bool)` and let the
surviving accessors be one-liners. *Why:* the dead ones then delete in 1 line each.

#### F2.8 — `postRuns` and `homeBlocks` re-implement the same run-list formatting (P3)
`transport/chatops/runner_commands.go:275-289` builds ``• `key` — state`` per run, and
`cmd/trackerbot/tier3.go:109-113` builds the identical string for the App Home tab, both
repeating the header/empty-state copy.

---

### 3. COMPLEXITY HOTSPOTS

#### F3.1 — `tui/interview_content.go` is 927 LOC / 47 functions and is the slice's only size violation (P2)
Gate budget is 500 (`scripts/complexity/gate.sh:10`); the baseline grandfathers
`filesize|./tui/interview_content.go|-|927`. The file is a modal content type in one
package, with 8 `render*` methods (`:607-870`) and 9 `handle*`/`update*` methods
(`:274-531`), plus helpers that belong with their siblings:
`makeTextarea` (`:119`), `interviewReply` (`:553`), `pluralS` (`:922`),
`yesNoAnswerText`/`optionAnswerText` (`:900`, `:911`).
*Fix (S, reversible):* split `interview_content_view.go` (all `render*`, `:607-870`, ~270 LOC)
exactly like the existing `agentlog_lifecycle.go` / `agentlog_viewport.go` split
(whose ABOUTMEs at `tui/agentlog_lifecycle.go:1-2` and `tui/agentlog_viewport.go:1-2`
state the ratchet as the reason) and move `makeTextarea` to the shared textarea helper
(F2.2). *Why:* drops the file under the gate and shrinks the diff surface for any gate-UI change.

#### F3.2 — `Runner.launch` is the longest function (79 LOC) with a 7-parameter signature (P2)
`transport/chatops/runner.go:209-287` — 79 lines, params `(ctx, ui, source, ref, rec, ack,
budgetOverrideCents)`. It also owns the whole per-thread lifecycle: mkdir, config overlay,
steering channel, event sink, `rm.Start`, 4 registrations, store put, recall, ack, goroutine
`watch`. `OnMention` is second at 56 lines (`:88-143`).
*Fix (S):* introduce `type launchSpec struct { ctx; ui; source; ref; rec; ack string; budgetOverrideCents int }`
and split the registration block (`:246-257`) into `r.registerRun(spec)`. *Why:* a 7-arg
call is where parameter-order bugs live; the struct also carries F3.3's fix.

#### F3.3 — `Runner` is a 5-map god struct: 4 mutexes, 8 getter/setter methods, and cleanup that must be hand-synced (P1)
`transport/chatops/runner.go:56-66` declares `mu/byThread`, `lastMu/last`, `stMu/trackers`,
`steerMu/steerCh` — four independent lock+map pairs protected by four different mutexes, with
accessors spread over two files: `register`/`unregister` (`runner.go:449-459`),
`registerSteering`/`unregisterSteering` (`runner_commands.go:199-214`),
`remember`/`recall` (`:216-227`), `trackStatus`/`untrackStatus` (`:255-265`). The symmetry is
maintained by hand: 4 registrations at `runner.go:250-253` must be matched by 4 drops at
`runner.go:418-421` (plus `Store.put` `:256` ↔ `Store.remove` `:421`, plus `rm.Forget` `:430`).
Adding a fifth per-thread resource means editing both, and forgetting the drop leaks it for
the thread's lifetime. `confirmRun` also borrows the same `byThread` map for a temporary
interviewer (`runner.go:168-172`), which only stays safe because of the admission guard at `:100`.
*Fix (S):* one `type threadRun struct { iv; rec RunRecord; card *statusTracker; steer chan map[string]string }`
in `mu sync.Mutex; runs map[string]*threadRun`, plus `r.runFor(threadTS)` and
`r.dropRun(threadTS)`. *Why:* one lock, one registration, one cleanup; the four-mutex dance
and 8 accessors (~55 LOC) collapse, and `watch`'s ordering comment (`:413-431`) gets simpler.

#### F3.4 — one grandfathered cognitive/cyclomatic violation, no function over the gate (P3)
`gocyclo -over 8` on the slice returns only `(*AgentLog).applyStreamMsgContent`
(`tui/agentlog.go:182`) at 9. `gocognit -over 8` returns nothing. The slice is otherwise
within the 8/8 gate — the complexity debt here is file size (F3.1) and structural height
(F3.3), not branching.

#### F3.5 — `tui/app.go` computes the same layout geometry twice, with divergent formulas (P1)
`contentHeight` is computed in `View()` (`tui/app.go:305-307`) and again in `relayout()`
(`:387-391`) with the same three-term expression. Worse, the sidebar split differs:
`renderSplitContent` (`:355-358`) does `nodeHeight := contentHeight * 3 / 5`,
`histHeight := contentHeight - nodeHeight`, `nodeList.SetSize(nodeWidth, nodeHeight-1)`,
`history.SetSize(nodeWidth, histHeight)`; `relayout` (`:397-398`) does
`nodeList.SetSize(nodeWidth, contentHeight)` and **never resizes `history`**.
Because `View()` runs on every Bubble Tea render, `relayout`'s numbers are overwritten on the
next frame — so the split branch of `relayout` is effectively dead code that also disagrees
with the live formula. Related: `View()` mutates component state (`agentLog.SetSize` at `:334`,
`nodeList.SetSize`/`history.SetSize` at `:357-358`), and so do `StatusBar.View()`
(`tui/statusbar.go:48` → `syncProgressDurations` `:155-164`, `progress.SetWidth` at `:90`)
and `NodeList.View()` (`tui/nodelist.go:103` `autoScroll`).
*Fix (S):* one `func (a *AppModel) layoutFor(w, h int) layoutDims` used by both `relayout`
and `renderSplitContent`; delete the divergent branch. *Why:* a resize-only bug (history
pane keeps its stale height) disappears, and render stays a pure read.

---

### 4. DEAD / STALE

#### F4.1 — the entire `NodePhase` machinery is dead (P2)
`tui/state.go:26-37` defines `NodePhase` + 7 constants (`PhaseIdle` … `PhaseRouting`);
`nodeInfo` carries `phase` and `phaseStarted` (`:141-142`); `GetPhase` (`:178-182`) and
`PhaseElapsed` (`:186-191`) read them. `ni.phase` is **never assigned** anywhere in production
code, and `GetPhase`/`PhaseElapsed` have zero callers anywhere in the repo (production *or*
tests). `PhasePreparing`, `PhaseCompacting`, `PhaseRouting` appear only in the const block.
*Fix (S):* delete the type, the 7 constants, 2 fields and 2 accessors (~25 LOC). *Why:* a
reader reasonably believes the status bar tracks a node phase; it does not.

#### F4.2 — `AgentLog.SetFocusedNode` is a no-op justified by a nonexistent interface (P2)
`tui/agentlog.go:144-146`: `// SetFocusedNode is a no-op kept for interface compatibility.`
The only caller is `tui/app.go:275` (`onThinkingStarted`) and it is *not* part of any interface —
the real API is `SetFocusNodeID` (`:131-134`), which `applyControlMsg` uses for the
`MsgFocusNode`/`MsgClearFocus` path (`:213-225`). So drill-down focus works through the message
bus while thinking-start focus silently does nothing.
*Fix (S):* delete the method and the call at `app.go:275`, or have it call `SetFocusNodeID`.
*Why:* removes a lie and one of two competing focus paths.

#### F4.3 — `ProgressTracker`'s public API is bypassed and one field is write-only (P2)
`RecordNodeDuration` (`tui/progress.go:32-34`) has one caller, in a test
(`tui/progress_test.go:43`). Production instead writes the private field directly:
`tui/statusbar.go:156-163` (`sb.progress.durations = sb.progress.durations[:0]` … append).
`ProgressTracker.startedAt` (`progress.go:18`, set at `:27`) is never read.
*Fix (S):* add `SetDurations([]time.Duration)` (or `Reset`/`Record`) and route the status bar
through it; delete `startedAt`. *Why:* a public method with no production caller and a
cross-struct field pokes are both signals the type's boundary is wrong.

#### F4.4 — `tui/doc.go` is not a package doc and its status note is stale (P3)
`tui/doc.go:1-3`: two ABOUTME lines and `package tui` — no `Package tui …` comment, so
`go doc` shows nothing (contrast `transport/chatops/doc.go:3-8`, a real package doc). Line 2
says "Clean-room rewrite in progress — components being added incrementally", which
contradicts a 26-file, 6220-LOC package consumed by `cmd/tracker`. Per-file ABOUTMEs
otherwise carry meaning; `tui/adapter.go:2` (F1.2) is the second stale one.

#### F4.5 — `MsgGateAutopilot` lives outside the file that claims to hold all messages (P3)
`tui/messages.go:1` claims "All typed Bubbletea message constants for the TUI", but
`MsgGateAutopilot` is defined at `tui/autopilot_interviewer.go:20-26`. Harmless, but the
file's contract is then untrue; one grep for "the Gate messages" misses it.

---

### 5. CONSISTENCY

#### F5.1 — `time.Sleep` in production, plus a timer used as a render race workaround (P1)
`tui/autopilot_interviewer.go:133` — `time.Sleep(100 * time.Millisecond)` ("Small gap so the
dismiss renders before the next node starts"), inside `flashDecision`, and `:117`
`time.After(2 * time.Second)` for the auto-close. This is in the client goroutine path, so
every autopilot gate pays 100 ms and the whole dance is un-cancellable (no ctx parameter —
see F1.6). Other timing in the slice: `tui/app.go:102` hard-coded 2 s flash tick,
`tui/agentlog.go:616,623` (150 ms / 1 s ticks), `transport/chatops/status.go:55`
(1200 ms push throttle), `transport/chatops/notify.go:16` (`costThrottle = 30s` — the only
one of these that is a named constant).
*Fix (S):* make the auto-close a Bubble Tea command (`tea.Tick`) posted by the App when it
shows `MsgGateAutopilot`, so the pause is driven by the render loop rather than sleeping the
caller. *Why:* removes the sleep and the render race together, and makes the autopilot gate
ctx-cancellable like every other gate.

#### F5.2 — `ThreadUI.Post`'s error return is decorative: 39 discards, 0 checks (P2)
`transport/chatops/gate.go:38-42` declares `PostGate(Gate) error` and `Post(string) error`.
In the non-test package, `Post` is called 39 times and every single one is `_ = ui.Post(...)`
(39/39, e.g. `runner.go:112,130,146,196,237`, `delivery.go:23,26,63,157,163,168`,
`runner_commands.go:31-45,84,95,113,123,131,145,152,173,182,185,231,236,270,277,285`).
`PostGate` is checked exactly once (`interviewer.go:249`), which is the only place it matters.
So a revoked token / dead socket silently swallows every user-facing message.
*Fix (S):* either document `Post` on the interface as best-effort (`// Post is best-effort;
callers ignore the error`), or drop the `error` from `Post` and keep it on `PostGate`.
*Why:* the signature currently implies a failure path that no caller has ever taken.

#### F5.3 — the CLI transport's "other" answer is silently dropped on choice gates (P1, behavioural)
`transport/cli/cli.go:150-165` (`mapGateAnswer`) deliberately maps unmatched text on a
choice gate to `GateAnswer{Freeform: line}` — the comment at `:163-164` says "so a user is
never trapped among fixed labels". But `ThreadInterviewer.AskContext`
(`transport/chatops/interviewer.go:100-107`) returns `ans.Choice` only; only
`AskFreeformWithLabelsContext` (`:135-138`) prefers `Freeform`. So for a plain
`Ask(prompt, choices, default)` gate (the `GateChoice`/`GateYesNo` path), free text typed in
the REPL resolves the gate with an **empty** choice.
*Fix (S):* in `AskContext`, `if ans.Freeform != "" { return ans.Freeform, nil }` before
returning `ans.Choice`, or have the CLI map unmatched text to the default/choice. *Why:*
the documented escape hatch at `cli.go:163` does not work today.

#### F5.4 — log prefix and store doc drift inside `chatops` (P3)
`transport/chatops/store.go:46` logs `"trackerbot: state file …"`; the other four log lines
in the package use `"chatops: …"` (`intent.go:82,138`, `runner.go:307,315`).
`store.go:20` documents "a nil `*Store` is a valid no-op" while the type is `Store` (`:26`);
the nil-receiver guards at `:66,81,95` are real but the doc points at a different type than
the exported constructor `OpenStore` returns.

#### F5.5 — test-injection styles are inconsistent across the slice (P3)
Four different seams for the same job: a package-level `var` (`tui/review.go:203-205`
`createTempPlanFile`, said to exist for `#397`), a func field on an unexported struct
(`transport/chatops/notify.go:33` `now`), an unexported test-only field on the exported
`Runner` (`runner.go:70-74` `onStart`, documented as "Test seam"), and a constructor
parameter (`transport/chatops/status.go:49` `newStatusTracker`). *Fix (S):* pick the field
form and note it in the package doc. *Why:* a new contributor has to guess which seam to copy.

---

### 6. TEST SEAMS

#### F6.1 — the conformance suite's timeouts are three unreferenced literals (P2)
`transport/conformance/conformance.go:78`, `:166`, `:229` — `time.After(3 * time.Second)`
three times with no named constant, plus `t.Fatal("interviewer did not return within 3s")`
repeating the same sentence. A slow CI box fails 3 different subtests for one reason.
*Fix (S):* `const gateTimeout = 3 * time.Second`, used by all three. *Why:* one knob, one message.

#### F6.2 — chatops tests fake the whole transport through a single shared `fakeUI` (P3, fine — noted for the record)
`transport/chatops/interviewer_test.go:21-31` defines `fakeUI`; `command_test.go:13,19`,
`delivery_test.go:39`, `fixes_test.go:16`, `runner_test.go:22-48` build on it, plus
`blockingUI` (`buffered_events_test.go:25`) and `autoUI` (`integration_test.go:21`).
That's a healthy shape (one fake per capability), worth keeping. The gap is not the fake —
it is that the second transport (`transport/cli`) is never exercised by the same suite
(F1.5).

#### F6.3 — `Runner` tests need the `onStart` backdoor because the run can vanish (P3)
`runner.go:70-74` exists because "a fast run can finish and leave the `RunManager` before a
caller's `rm.Get`" — the tests then use `runRecorder` (`runner_test.go:70-82`). The
degenerate `watch`/`Forget` ordering (`runner.go:413-431`) is what forces it. F3.3's
per-thread struct would let the recorder live on the session instead.

---

### 7. SEAM OPPORTUNITIES (small, reversible)

1. **`chatops.Renderer`** (F1.1): 3 methods — `Help()`, `BotHandle()`, `Bold(s)` — with a
   Slack impl in `cmd/trackerbot` and a plain impl in `transport/cli`. Unblocks a third
   transport and fixes `trackerchat`'s help text.
2. **`handlers.SplitGatePrompt`** (F2.1): one exported helper owning the `---` convention.
3. **`chatops.threadRun`** (F3.3): one mutex, one map, one register/drop pair.
4. **`tui.newGateTextarea`** (F2.2): replace 5 copies; the file-already-done precedent is
   `labelPicker` (`tui/label_picker.go`).
5. **`tui.layoutFor`** (F3.5): one geometry function for `View` and `relayout`.
6. **`chatops.WithEnv(prefix)`** (F2.5): collapses the two `cmd/` `main()` wiring blocks.
7. **`handlers.Sizable`** (F1.7): removes `Modal.propagateSize`'s closed type switch.

---

## Top 5 proposals

| # | title | what changes | cost | risk | payoff |
|---|---|---|---|---|---|
| 1 | Pull Slack copy out of `chatops` | `RunnerDeps` gains a `Renderer`/`Strings` + `BotHandle`; move `helpText`, `@trackerbot` strings, `stripMention` to `cmd/trackerbot`; `errGateCanceled` loses "slack" (F1.1) | S | low — additive field, default plain | Fixes visibly wrong help/command text in `trackerchat` and makes the boundary claim true; the 53 Slack-coupled lines drop to 0 |
| 2 | One owner for the `---` gate-prompt delimiter | export `handlers.SplitGatePrompt`/`GatePromptSeparator`; replace `tui/review.go:214`, `tui/app.go:445`, `tui/review_hybrid.go:68` (F2.1) | S | low — behaviour identical today | Removes a cross-package silent-breakage seam between `pipeline/handlers` and the 5 TUI modals |
| 3 | Collapse `Runner`'s four mutex+map registries | one `threadRun` struct + one `mu`/map; `registerRun`/`dropRun` replace 4 registrations (`runner.go:250-253`) and 4 drops (`:418-421`); ~55 LOC removed (F3.3) | M | medium — concurrency code; covered by `runner_test.go` + `buffered_events_test.go` | Makes per-thread lifecycle impossible to leak, shortens `launch` and `watch`, kills 8 accessors |
| 4 | De-duplicate the tui gate-UI helpers and split the 927-LOC modal | `newGateTextarea` + `clampReviewSize` + `reviewDivider` replace 5/2/2 copies; move `render*` block to `interview_content_view.go` (F2.2, F3.1) | S | low — pure moves, tests unchanged | Clears the slice's only size-gate violation and stops 5 modals drifting on focus/placeholder style |
| 5 | Delete the dead and half-wired TUI state | remove `NodePhase`+7 consts+`GetPhase`/`PhaseElapsed`; `SetFocusedNode`; `ProgressTracker.startedAt`; route `syncProgressDurations` through `SetDurations`; `layoutFor` unifies `View`/`relayout` (F4.1-F4.3, F3.5) | S | low — dead code + one formula merge | ~50 LOC gone, the resize bug (history pane never resized) fixed, `View` stops mutating state |
