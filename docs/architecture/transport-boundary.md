# Transport Boundary

A **transport** is a front-end that drives Tracker runs and relays them to a
human: the terminal TUI, the Slack bot ([`cmd/trackerbot`](../../cmd/trackerbot)),
or a future web/mobile app. This doc describes the boundary those front-ends
plug into — a small, deliberate library surface (`tracker.Config` → `Engine`,
plus `RunManager`) that the core exposes so **every transport is a first-class
peer**, none privileged.

The design goal: what the library can do and what the product can do are the
same set. The `tracker` CLI proves it — since the CLI→library unification it
runs on nothing but this boundary (see the run/TUI paths in
[`cmd/tracker/run.go`](../../cmd/tracker/run.go)).

Source: top-level [`tracker.go`](../../tracker.go), [`tracker_runmanager.go`](../../tracker_runmanager.go),
[`pipeline/events.go`](../../pipeline/events.go), [`pipeline/handlers/human.go`](../../pipeline/handlers/human.go).

## The shape

```mermaid
flowchart TB
    subgraph transports["Transports (peers)"]
        tui["TUI<br/>BubbleteaInterviewer"]
        slack["Slack<br/>SlackInterviewer"]
        web["web / mobile<br/>(future)"]
    end
    subgraph boundary["Boundary (this doc)"]
        cfg["tracker.Config<br/>NewEngineFromGraph / Run"]
        rm["RunManager<br/>(N concurrent runs)"]
        iv["handlers.Interviewer<br/>(gate answering)"]
        ev["PipelineEvent + agent.Event<br/>(progress stream)"]
    end
    subgraph core["Core (UI-agnostic)"]
        eng["pipeline.Engine"]
        reg["HandlerRegistry"]
    end
    transports --> cfg
    transports --> rm
    transports -->|implement| iv
    transports -->|subscribe| ev
    cfg --> eng
    rm --> cfg
    iv --> reg
    eng --> ev
```

The core (`pipeline.Engine`) knows nothing about LLMs, subprocesses, human
gates, terminals, or Slack — see [`engine.md`](./engine.md). A transport is
fully described by **six interaction categories**, all composed from existing
public types.

## 1. Start a run

| Entry | Use |
|---|---|
| `tracker.Run(ctx, source, cfg)` | one-call convenience (parses, runs, closes) |
| `tracker.NewEngineWithContext(ctx, source, cfg)` → `Engine.Run(ctx)` | parse + run, holding the engine |
| `tracker.NewEngineFromGraph(ctx, graph, cfg)` → `Engine.Run(ctx)` | run a **pre-parsed** graph; the caller resolved the source (and any `subgraph_ref` files → `Config.Subgraphs`) itself |

Everything a transport supplies is a field on `tracker.Config` (all optional):

- `Interviewer handlers.Interviewer` — the human-gate seam (category 2).
- `EventHandler pipeline.PipelineEventHandler`, `AgentEvents agent.EventHandler`,
  `LLMTrace llm.TraceObserver` — the progress streams (category 3).
- `Subgraphs`, `ToolSafety`, `Budget`, `Backend`, `Model`, `Provider`,
  `GatewayURL`/`GatewayKind`, `Params`, `Context`, `Git`, `CheckpointDir`,
  `ResumeRunID`, `TokenTracker`, `LLMClient`. (`Backend: "auto"` is rejected:
  `backend: auto` is a node value, and an explicit `Backend` overrides it.)
- `Inputs []tracker.Input` — the workflow's declared input values (#553). A
  transport enumerates what to collect with `tracker.DescribeInputs(source,
  format)` (the introspection seam — render a form / ask conversationally),
  validates a request with `tracker.ValidateInputs` (structured per-input
  errors) *before* starting, then passes the values here. Missing-required /
  invalid inputs fail closed at run start. See [`embedding.md` §1a](./embedding.md).

`Config.TokenTracker` lets an in-process transport (the TUI) share one token/cost
tracker with the engine for its live spend readout.

## 2. Answer human gates — the key seam

`Config.Interviewer` accepts anything implementing the interviewer family in
[`pipeline/handlers/human.go`](../../pipeline/handlers/human.go); the human
handler upgrades to the richest supported mode via type assertion:

```go
type Interviewer interface { Ask(prompt string, choices []string, def string) (string, error) }
type FreeformInterviewer interface { Interviewer; AskFreeform(prompt string) (string, error) }
type LabeledFreeformInterviewer interface { FreeformInterviewer; AskFreeformWithLabels(...) (string, error) }
type InterviewInterviewer interface { FreeformInterviewer; AskInterview([]Question, *InterviewResult) (*InterviewResult, error) }
```

Optional side-interfaces (checked by assertion): `Actor() pipeline.Actor` (override
auditing), `Cancel()` (**run-wide teardown only** — see below), `SetPipelineContext(ctx)`
(a run cancellation unblocks a waiting gate), and `GateAware`
(`BeginGate(GateInfo)`). The handler calls `BeginGate` immediately before any
`Ask*` method, handing over `{RunID, NodeID, GateID, Mode, Label, Default,
Options}` — the same `GateID` (and the same `Default` / `Options`) that ride
the `gate_opened` event (see §3) — so an out-of-process transport can correlate
the blind `Ask*` callback with the event stream, key a pending-gate record, and
render the gate's buttons from structure. `WebhookInterviewer` implements it
and forwards `node_id` / `default` / `options` on its POST body. It fires with or without an event emitter attached;
interviewers that do not implement it are unaffected.

#### Gate-scoped cancellation vs. run-wide teardown (#599)

Two lifetimes meet at the interviewer, and each has exactly one cancellation
source:

- **A single gate call** — canceled when *that gate* times out
  (`HumanConfig.Timeout` / `timeout:` on the node). This is scoped through a
  **per-gate context**, carried by the context-aware gate variants:

  ```go
  type ChoiceContextInterviewer          interface { AskContext(ctx, prompt, choices, def) (string, error) }
  type FreeformContextInterviewer        interface { AskFreeformContext(ctx, prompt) (string, error) }
  type LabeledFreeformContextInterviewer interface { AskFreeformWithLabelsContext(ctx, prompt, labels, def) (string, error) }
  type InterviewContextInterviewer       interface { AskInterviewContext(ctx, questions, prev) (*InterviewResult, error) }
  ```

  The handler prefers a context variant when the interviewer implements it and
  cancels **only that gate's context** on timeout, unblocking that one `Ask*Context`
  call. Later gates and concurrent sibling gates (parallel-branch human gates
  share one interviewer instance) are untouched.

- **The whole run** — torn down once, on `Engine.Close`, via optional `Cancel()`
  (or `Close()`). A run-wide implementation (Slack `ThreadInterviewer`,
  `WebhookInterviewer`) satisfies it by closing its one shared channel, abandoning
  every pending gate. `Cancel()` is therefore **reserved for run-wide teardown**
  and MUST NOT be a gate's timeout path.

Before #599 a gate timeout reached the interviewer through `Cancel()`, so one
gate's timeout permanently tore the run's whole gate machinery down — killing all
later and sibling gates. The context variants split those two lifetimes.

**Legacy fallback.** An interviewer that implements only the non-context `Ask*`
methods still works: the handler falls back to the pre-#599 behaviour — legacy
`Cancel()`-on-timeout (which for a run-wide implementation is the coarse teardown,
and for a non-cancellable one is a no-op that lets the underlying I/O unblock,
#446). No interviewer is *required* to adopt the context variants, but any
interviewer whose `Cancel()` is run-wide (closes a shared channel / stops a
server) SHOULD, or a per-gate timeout degrades a whole run.

**Migration (downstream transports).** In-repo interviewers (`ThreadInterviewer`,
`WebhookInterviewer`, `tui.BubbleteaInterviewer`) implement the context variants.
An out-of-repo interviewer with a run-wide `Cancel()` — e.g. in `tracker-runner`
— should add the context variants it needs (a thin ctx-aware wrapper over its
existing gate wait) so gate timeouts stay gate-scoped; this ships with a
tracker-runner migration ticket. Until it does, it keeps working on the legacy
fallback, with the pre-#599 coarse-teardown-on-timeout behaviour.

Every `Ask*Context` call carries the gate's identity on its context:
`handlers.GateInfoFrom(ctx)` returns the same `GateInfo` `BeginGate` receives,
plus the full prompt, the `ScopePath` (enclosing subgraph node IDs, then the
parallel branch) and the branch index. An interviewer serving concurrent branch
gates should read the gate from the call, not from the last `BeginGate`.

#### Pause mode

`handlers.PausingInterviewer` is the interviewer for a front-end that is not
there while the run waits (an agent's shell, CI). Each gate pauses the run in
the resumable `paused_gate` terminal with a `pipeline.PausedGate` record of
exactly what it asked (`Checkpoint.PausedGates`, mirrored to the run dir's
`gate.json`), and the front-end answers later with `tracker.Answer`, which
resumes the run holding the answer in memory (`AnswerInput.Gates` answers
every gate of a paused parallel node at once). The `gate_paused` event names
the gate (`Gate.Node`, `Gate.ScopePath`), how many wait (`Gate.Waiting`) and the
command that answers them (`Gate.AnswerCommand`). Select it with
`Config.GateMode: "pause"` (requires `Config.ArtifactDir`); list waiting runs with
`tracker.WaitingRuns` and read a run's gate with `tracker.PendingGates` — both
read the checkpoint, never `gate.json`. A gate inside a subgraph or
`manager_loop` child fails closed in pause mode (routable `OutcomeFail`). Full
contract: [`handlers/human.md`](handlers/human.md#pause-mode).

Reference implementations prove the seam is transport-neutral: `ConsoleInterviewer`,
`tui.BubbleteaInterviewer`, `WebhookInterviewer`, `PausingInterviewer`, the
autopilot interviewers, and `trackerbot.SlackInterviewer`.

## 3. Observe progress

Three Config-wired streams (a transport merges them):

- **`pipeline.PipelineEventHandler`** — lifecycle: `pipeline_started` (carries a
  `RunSnapshot` — node inventory + resume state, so a mid-run subscriber can seed
  its model), `stage_*`, `cost_updated` (carries a `NodeID` for per-node
  attribution + a `CostSnapshot`), `budget_exceeded`, `validation_overridden`,
  and the terminal event (carries an authoritative `TerminalStatus` — `success` /
  `validation_overridden` / `fail` / `budget_exceeded` / `paused_billing` /
  `paused_gate`; the set is an **open enum**, so classify with
  `pipeline.TerminalStatus(s).IsSuccess()` / `.IsPaused()` rather than switching
  exhaustively, and note both pauses are *resumable* stops, not failures). The **top-level** engine
  emits exactly one terminal event carrying `TerminalStatus` for its own run —
  including panic and invariant-error exits, which the backstop covers — so "any
  event with a non-empty `TerminalStatus` **and an unscoped `NodeID`**" is the
  run-finished signal. (A subgraph / `manager_loop` child that trips the shared
  budget guard emits its own scoped `budget_exceeded`, which also carries a
  `TerminalStatus`; its `NodeID` is scoped with a `/`.)
  Gate lifecycle (#509): `gate_opened` / `gate_resolved` bracket every
  interviewer call, carrying a `GateDetail` on `PipelineEvent.Gate` with `NodeID`
  set to the gate node. `gate_opened` describes the question (`GateID`, `Mode`,
  `Label`, `Prompt`, `Choices`, and — #631 — `Default` plus structured
  `Options`; #788 named documents in `Attachments`, with `gate_attachments` on
  the activity log / NDJSON); `gate_resolved` repeats the same `GateID` and
  adds `Response`, `Outcome`, `Actor`, `TimedOut`, `Error`, plus (#732)
  `Resolution` (`"paused"` in pause mode) and `Fingerprint`. Exactly one
  resolution follows each open — on failure, timeout, and interviewer error too —
  so an event-sourced consumer can reconstruct which question got which answer
  without owning the gate lifecycle itself, and never sees a gate stuck open.
  This atomicity is preserved end-to-end: the buffered handler (below) protects
  gate events from overflow eviction exactly as it protects terminals, so a lossy
  policy can never split a `gate_opened`/`gate_resolved` pair.
  **Structured options (#631).** A front-end must never parse `Prompt` to
  recover a gate's buttons. `GateDetail.Options` (`[]pipeline.GateOption`) is
  derived by the handler from the gate node's outgoing labeled edges and its
  declared `default:`, in edge order and in lockstep with the flat `Choices`:
  each option carries `Label` (what to answer with), `Choice` (the DIP150
  routing key when the edge declares one), `Target` (the node it routes to),
  `Default`, `Override` (an audited validation-override edge), `Restart` (a
  loop-back edge) and `Meaning`. `Meaning` comes from
  `pipeline.GateOptionMeaning` — `reject` reuses the #633 rejection vocabulary
  the engine itself terminates the run `fail` on, `approve` covers an override
  edge or an affirmative label (`approve` / `accept` / `yes`), and `""` is
  neutral (`adjust`, `retry`) — so every transport shows the semantics the
  engine routes on. `yes_no` gates carry the fixed `Yes` (default, approve) /
  `No` (reject) pair; interview gates carry `Question` instead and no options.
- **`agent.EventHandler`** — per-tool-call activity: `session_*`, `tool_call_*`,
  `text_delta`, usage, provider/model. `session_end` carries the native
  session's stop-reason token (`Event.Disposition`) as `disposition` on the wire
  (#754; claude-code and ACP derive none). `turn_metrics` carries per-turn
  `Provider`/`Model`/`Usage` attribution alongside its `Metrics` payload, the
  same shape as `llm_finish` (#508) — either event is a valid basis for per-turn
  cost rollups.
- **`llm.TraceObserver`** (via `Config.LLMTrace`) — raw request/reasoning/text
  trace, for a transport that wants live tokens without owning the client.

`StreamEvent` (NDJSON, `tracker.NewNDJSONWriter`) is the flat wire form of all
three streams, and it is at **payload parity with `activity.jsonl`**: alongside
`terminal_status` / `node_id` / `gate_id` it carries the cost snapshot
(`total_cost_usd`, `provider_totals`, `wall_elapsed_ms`, `estimated`), the
decision detail (`edge_from`, `edge_to`, `edge_priority`, `condition_match`,
`context_snapshot`, `conditions_tried`), the tool diagnostics (`trunc_*`,
`marker_*`, `route_tail`, `auto_status_*`), the override detail (`override_*`),
the full `GateDetail` (`gate_mode`, `gate_label`, `gate_prompt`, `gate_choices`,
`gate_default`, `gate_options`, `gate_attachments`, `gate_status`, `gate_questions`, `gate_response`,
`gate_outcome`, `gate_actor`, `gate_timed_out`, `gate_resolution`,
`gate_fingerprint`, and the `gate_paused` names `gate_node`, `gate_scope_path`,
`gate_waiting`, `gate_answer_command`), per-turn agent usage (`token_input`, `token_output`,
`cache_read_tokens`, `cache_write_tokens`, `estimated_cost`), and the
`pipeline_started` node inventory (`snapshot_nodes`, `snapshot_start_node`,
`snapshot_exit_node`, `snapshot_current_node`, `snapshot_completed_nodes`).
Field names match the `activity.jsonl` schema wherever the datum is shared, so a
control plane needs one decoder and never has to parse the audit log out of
band; only the `snapshot_*` group is wire-only. Every field is `omitempty`, so a
given event carries only the fields documented for its `type`.

### Don't block the engine: buffered handlers

Handlers are called **synchronously on the engine goroutine**. A subscriber that
does network I/O (a control plane POSTing events) therefore slows or stalls the
run, and several handler sources sharing one sink serialize against each other.
Wrap such a subscriber instead of hand-rolling a queue:

```go
h, err := pipeline.NewBufferedPipelineHandler(mySink, 256, pipeline.OverflowDropOldest)
if err != nil { return err }
defer h.Close()            // flushes pending events; idempotent
cfg.EventHandler = h
// ... after the run:
log.Printf("dropped %d events", h.Dropped())
```

- Hands events to a background goroutine over a bounded queue;
  `pipeline.NewBufferedAgentHandler` is the `agent.EventHandler` equivalent.
- The overflow policy is **explicit** — `OverflowBlock` (backpressure, drops
  nothing), `OverflowDropOldest` (freshest view; for progress UIs), or
  `OverflowDropNewest` (keeps the earliest prefix). There is no usable zero
  value: an unset policy is a constructor error, so no caller loses events by
  omission. `Dropped()` accounts for every discarded event.
- **Invariant: protected events are never dropped**, on any policy. Two classes
  are protected: an event with a non-empty `TerminalStatus` (the run-finished
  signal above) and a gate lifecycle event (`gate_opened` / `gate_resolved`,
  carrying a non-nil `Gate`) — so a lossy policy cannot split a gate pair and
  strand an event-sourced consumer with a half-open gate. At a full queue a
  protected event evicts the oldest *unprotected* event instead, preserving the
  relative order of every retained event; only a queue holding nothing but
  undelivered protected events applies backpressure. Gate events are
  low-frequency, so this cannot unbound the queue. Eviction never reorders the
  stream — the retained events keep their original order, so a `gate_opened`
  always precedes its `gate_resolved`. A protected event submitted after `Close`
  is delivered synchronously rather than dropped, and `Close` waits for it.
- Delivery is serialized — the wrapper never invokes the wrapped handler from
  two goroutines at once, so the sink need not be thread-safe on its own account.
- A panicking downstream handler is recovered (logged once to stderr) and
  neither the forwarding goroutine nor the engine dies. `Close` waits for the
  flush, so a subscriber that never returns keeps `Close` waiting — bound your
  I/O.

The in-tree chat front-end is the reference consumer: `Runner.attachEventSink`
([transport/chatops/runner.go](../../transport/chatops/runner.go)) composes the
notifier and the live status card, wraps them at capacity 256 with
`OverflowDropOldest`, and closes the handler when the run finishes — before
delivering the outcome, so the thread reads progress-then-result. Buffering is
not a substitute for an outbound client timeout: a permanently blocked HTTP call
still wedges the flush at `Close`.


## 4. Control a run

- Cancel: cancel the `ctx` passed to `Run` (or `RunManager.Cancel(key)`).
- Resume: set `Config.ResumeRunID` with the run's `WorkingDir` and
  `Config.ArtifactDir` (it resolves the run in that artifact dir, #696), or
  point `Config.CheckpointDir` at an existing checkpoint, an explicit path that
  bypasses `ResumeRunID` resolution; the engine replays from it automatically.
- Steer: set `Config.SteeringChan` to a `<-chan map[string]string`. Each map
  sent is merged into the pipeline context at the next inter-node boundary
  (drained non-blockingly, so sends never stall the engine), visible to edge
  selection and the next node's prompt. Senders namespace their keys (e.g.
  `steer.guidance`); a workflow acts on a steered value only if it references
  that key. The `trackerbot` `steer <text>` command is a consumer of this seam.

## 5. Deliver results & inspect state

- `tracker.Result` — `RunID`, `Status`, `PausedGate`, `Context`,
  `ValidationOverrides`, `Cost`, `ArtifactRunDir`, `BundleIdentity`,
  `BundlePath`, `TokensByProvider`, `ToolCallsByName`, `EngineResult`, `Trace`.
  `Engine.Run` returns the fail `Result` **alongside**
  the error, so a failed run is still correlatable.
- Read-only APIs any transport can serialize: `ListRuns`, `Audit`, `Diagnose`,
  `Simulate`, `ResolveRunDir`, `MostRecentRunID`, `LoadActivityLog`.
- `ExportBundle` for a portable run history; `NewLLMClient(cfg)` for a standalone
  model call outside a run (e.g. request classification).

## 6. Resolve what to run

`ResolveSource(name, workDir)` (path → local `.dip` → built-in catalog), the
`Workflows()` catalog, `LookupWorkflow`, `OpenWorkflow` — for a transport that
offers a workflow picker or maps free text onto a built-in. The catalog lists
the starters (`explain`, `quickfix`) first; `WorkflowInfo.StartHere` marks them.

## Concurrency: RunManager

[`tracker_runmanager.go`](../../tracker_runmanager.go) owns **N concurrent runs**
keyed by a caller-chosen external id, so a service (Slack, web) can drive many at
once from one process:

- `Start(ctx, key, source, cfg)` launches a run in its own goroutine, keyed by
  `key` (e.g. a Slack `thread_ts`); an atomic claim guards the active-key and an
  optional concurrency cap (`WithMaxConcurrent` → `ErrAtCapacity` /
  `ErrRunKeyActive` — mechanism, not policy).
- `ManagedRun` exposes `State`/`Done`/`Result`/`RunID`/`ResumeRunID`; the manager
  exposes `Get`/`List`/`Cancel`/`Forget`.
- `RunState` is an **open enum** (`starting`, `running`, `succeeded`, `failed`,
  `canceled`, `paused`) — use `State().Terminal()` plus the states you care about
  rather than an exhaustive switch. `RunPaused` maps from the engine's
  `paused_billing` and `paused_gate` terminals: the run is *finished-but-resumable*, so `Terminal()`
  is **true** (its goroutine exited, `Done()` is closed, the key is free for the
  resume attempt) while `ResumeRunID()` returns the id to resume with. **How you
  resume depends on which pause it is** — the two `RunPaused` terminals are not
  resumed the same way. A `paused_billing` run just needs the balance topped up:
  feed `ResumeRunID()` into `Config.ResumeRunID` and re-run. A `paused_gate` run
  is waiting for an *answer*, so `Config.ResumeRunID` alone would pause again at
  the same gate — hand the id to `tracker.Answer` (read the question first with
  `tracker.PendingGates`), which resumes the run holding the answer. Check
  `Result().Status` (`paused_billing` vs `paused_gate`) to choose. A control
  plane must also distinguish `paused` from `failed` — "resume it" vs "this run
  is dead".
- Per-run isolation makes concurrency safe: distinct `WorkingDir` per run
  (`WithWorkDirBase`), no shared mutable state, and the webhook interviewer's
  callback port defaults to `:0` so two webhook-gated runs never collide.

## The transports as instances

| Transport | Interviewer | Progress | Concurrency |
|---|---|---|---|
| **TUI** ([`tui.md`](./tui.md)) | `BubbleteaInterviewer` via `Config.Interviewer` | `EventHandler`/`AgentEvents` → `prog.Send`; shares `Config.TokenTracker` | one run per process |
| **Slack** ([`cmd/trackerbot`](../../cmd/trackerbot/README.md)) | `ThreadInterviewer` (thread gates) | `notifier` filters events → thread | `RunManager`, one run per thread |
| **CLI REPL** ([`cmd/trackerchat`](../../cmd/trackerchat/README.md)) | `ThreadInterviewer` (inline text gates) | messages printed to the terminal | one conversation per process |
| **web / mobile** | implement `handlers.Interviewer` | subscribe to the streams | `RunManager` |

Both the Slack bot and the CLI REPL share `transport/chatops` (the `Runner`,
interviewer, notifier, delivery, commands); each supplies only a `ThreadUI` +
its inbound loop. `cmd/trackerchat` (a ~200-line terminal front-end + the
`transport/cli` package) is the concrete demonstration that a second transport
is I/O-only.

## Building a new transport

1. Implement `handlers.Interviewer` (+ the richer extensions you support) to
   present gates in your medium; pass it as `Config.Interviewer`.
2. Provide a `PipelineEventHandler` (and optionally `AgentEvents` / `LLMTrace`)
   that renders progress; pass via `Config`.
3. For many concurrent runs, hold a `RunManager` keyed by your session id, with
   `WithWorkDirBase` for isolation.
4. Resolve requests to a workflow with `ResolveSource` / `Workflows`; deliver
   with `Result` + `Diagnose` / `ExportBundle`.
5. **Prove it with the conformance suite.** Run
   [`transport/conformance`](../../transport/conformance) `RunInterviewerSuite`
   from a test to verify your interviewer honours every gate mode (choice /
   yes-no / freeform / interview), unblocks on run-wide cancellation, and — when
   it implements the context-aware variants (#599) — keeps a per-gate timeout
   gate-scoped instead of tearing the run down (supply `Subject.AwaitPost` to
   enable that sub-test). It is the executable definition of a correct
   interviewer, the same suite `SlackInterviewer` passes.

Nothing above touches the engine — the boundary is the whole contract.

## The invariants a transport inherits (enforced, not by convention)

These hold in the **core** regardless of transport — a front-end cannot violate
them, and gets them for free:

- **Exactly one top-level terminal event** carries `TerminalStatus` — including
  panic and invariant-error exits (the engine's backstop). Your run-finished
  signal never goes missing.
- **A handler panic is contained** — it becomes a `fail` terminal event, never a
  crashed host, so a `RunManager` driving many runs survives one bad run.
- **Per-run isolation** — distinct `WorkingDir`, no shared mutable state, per-run
  webhook port; N concurrent runs never collide.
- **Durable resume** — checkpoints are written atomically and keyed
  deterministically, so a process crash resumes from the last completed node.

Your transport's job is presentation and identity (who may run, how gates look);
these safety and durability properties are not yours to re-implement.
