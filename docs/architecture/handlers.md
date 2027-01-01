# Handlers

Pipeline handlers are the unit of execution. Each node in a graph is
dispatched to a handler by name; the handler does the work (call an LLM,
run a shell command, wait on a human, fan out branches, …) and returns an
`Outcome`. The engine consumes the outcome and moves on. Handlers are where
all non-trivial behavior lives — the engine itself stays narrow (see
[`engine.md`](./engine.md)).

## Contents

1. [Interface](#interface)
2. [Registry](#registry)
3. [Shape to handler mapping](#shape-to-handler-mapping)
4. [Handler index](#handler-index)
5. [Writes and reads contract](#writes-and-reads-contract)

## Interface

The contract is minimal. From [`pipeline/handler.go`](../../pipeline/handler.go):

```go
const (
    OutcomeSuccess TerminalStatus = "success"
    OutcomeRetry   TerminalStatus = "retry"
    OutcomeFail    TerminalStatus = "fail"
)

type Outcome struct {
    Status             TerminalStatus    // one of the consts above, or a handler-specific value
    ContextUpdates     map[string]string // merged into PipelineContext (dirty-tracked)
    PreferredLabel     string            // picks an outgoing edge by Edge.Label
    SuggestedNextNodes []string          // picks an outgoing edge by Edge.To
    FreeformReply      bool              // human gate reply came from freeform input (#721)
    Stats              *SessionStats     // optional; populated by codergen
    FailureReason      string            // short cause surfaced on stage_failed/diagnose (#642/#652)
    ChildUsage         *UsageSummary     // child-run usage rolled into the parent trace
    Tool               ToolDetail        // tool-only anomalies (truncation, marker, route, timeout)
    MissingStatus      *AutoStatusDetail // auto_status verdict absent (#346)
    OverrideActor      Actor             // interviewer classification for an override edge
    ChildOverride      []OverrideDetail  // overrides propagated up from a child run
}

type Handler interface {
    Name() string
    Execute(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error)
}
```

A handler's `Name()` is its registry key — the engine resolves
`node.Handler` to an implementation via this name. `Execute` is pure with
respect to the engine: it receives the resolved node (after stylesheet and
variable expansion) and the shared `*PipelineContext`, and returns an
outcome or an error. Errors halt the pipeline (after a checkpoint save) — except
a `*pipeline.PauseError`, which stops the run in the resumable
`paused_billing` / `paused_gate` terminal (see
[`engine.md#pausing-paused_billing-paused_gate`](./engine.md#pausing-paused_billing-paused_gate));
`OutcomeFail` is a routable status that participates in edge selection.

The pseudo-status `OutcomeRetry` tells the engine to consult the retry
policy for this node, increment the counter, wait the backoff, and
re-dispatch — see [`engine.md#retry-restart-escalate`](./engine.md#retry-restart-escalate).

## Registry

`HandlerRegistry` ([`pipeline/handler.go`](../../pipeline/handler.go)) is a
name→handler map with `Register`, `Has`, `Get`, and `Execute` operations.
The engine holds a single registry and calls
`registry.Execute(ctx, node, pctx)` at dispatch time.

Registration happens once, up-front, in
[`pipeline/handlers/registry.go`](../../pipeline/handlers/registry.go).
`NewDefaultRegistry(graph, opts...)` builds a fully wired registry with:

```mermaid
flowchart LR
    reg[("HandlerRegistry")]
    start["start<br/>NewStartHandler"] --> reg
    exit["exit<br/>NewExitHandler"] --> reg
    cond["conditional<br/>NewConditionalHandler"] --> reg
    fin["parallel.fan_in<br/>NewFanInHandler"] --> reg
    par["parallel<br/>NewParallelHandler(graph, registry)"] --> reg
    cg["codergen<br/>registerCodergenHandler"] --> reg
    tool["tool<br/>registerToolHandler"] --> reg
    hum["wait.human<br/>registerHumanHandler"] --> reg
    sub["subgraph<br/>registerSubgraphHandler<br/>(only if len(subgraphs) > 0)"] --> reg
    mgr["stack.manager_loop<br/>registerManagerLoopHandler"] --> reg
```

Registration has conditional branches driven by `RegistryOption`:

- **`WithLLMClient`** — enables the native codergen backend. Absent, per-node
  `backend: claude-code`, `backend: acp` or `backend: auto` can still be used
  as long as `WithDefaultBackend` or the node's `backend` attr picks an
  external backend; an `auto` node with no `claude` available refuses to
  start (a routable `OutcomeFail`).
- **`WithExecEnvironment`** — registers the real tool handler. If neither
  `WithExecEnvironment` nor `WithToolExecFunc` is supplied, the `tool`
  handler is **not registered at all**, and tool nodes will error at
  dispatch with `no handler registered for "tool" (node "<nodeID>")`
  (from `HandlerRegistry.Execute` in
  [`pipeline/handler.go`](../../pipeline/handler.go)).
  `WithToolExecFunc` is the test-stub path (used when `execEnv` is nil).
- **`WithInterviewer`** — required to register the human handler.
- **`WithSubgraphs`** — enables the `subgraph` handler when the provided
  map is non-empty (`len(subgraphs) > 0`). An empty or nil map leaves
  `subgraph` unregistered. The `stack.manager_loop` handler is always
  registered, but falls back to a clear-error stub when no subgraphs are
  available (so `tracker validate` and conformance tests can still reach
  it).
- **`WithCodergenFunc` / `WithToolExecFunc` / `WithHumanCallback`** — stub
  overrides for tests.
- **`WithTokenTracker` / `WithAgentEventHandler` / `WithPipelineEventHandler`** —
  observability wiring.
- **`WithDefaultBackend`** — the global backend name from `--backend` /
  `Config.Backend` (default for nodes without a per-node `backend:`).
- **`WithToolHandlerConfig`** — tool-safety overrides (`--bypass-denylist`,
  allowlist, denylist additions, output limits).
- **`WithBackendResolver`** — the per-run resolver shared by parallel branches
  and subgraph children so `backend: auto` resolves once per run.
- **`WithHandlerBundleIdentity`** — stamps the `.dipx` bundle identity onto
  handler-emitted events.

The `NewRegistryFactory` helper returns a `pipeline.RegistryFactory` used
by the subgraph and manager-loop handlers to create child registries whose
event handlers are namespaced under a parent node ID (e.g.
`SubgraphNode/ChildAgent`). That way the TUI can keep nested-pipeline
events attributable to their wrapper node. The factory's third argument is a
`workingDir` (#814): when non-empty, the child registry's codergen handler and
tool environment are rooted there (subgraph node `working_dir`); an env that
does not implement `exec.WorkingDirScoper` is left unchanged.

## Shape to handler mapping

Dippin-lang IR `NodeKind` values compile (via the adapter) to DOT-style
shapes on each `Node`. The shape is what the engine uses to derive the
handler name. Mapping lives in
[`pipeline/graph.go`](../../pipeline/graph.go):

```go
var shapeHandlerMap = map[string]string{
    "Mdiamond":      "start",
    "Msquare":       "exit",
    "box":           "codergen",
    "hexagon":       "wait.human",
    "diamond":       "conditional",
    "component":     "parallel",
    "tripleoctagon": "parallel.fan_in",
    "parallelogram": "tool",
    "house":         "stack.manager_loop",
    "tab":           "subgraph",
}
```

| `.dip` keyword | IR NodeKind | Shape | Handler name |
|---|---|---|---|
| `start` | (no IR NodeKind — workflow-level `ir.Workflow.Start` field; shape forced by `ensureStartExitNodes` in the adapter) | `Mdiamond` | `start` |
| `exit` | (no IR NodeKind — workflow-level `ir.Workflow.Exit` field; shape forced by `ensureStartExitNodes` in the adapter) | `Msquare` | `exit` |
| `agent` | `NodeAgent` | `box` | `codergen` |
| `human` | `NodeHuman` | `hexagon` | `wait.human` |
| `conditional` | `NodeConditional` | `diamond` | `conditional` |
| `parallel` | `NodeParallel` | `component` | `parallel` |
| `fan_in` | `NodeFanIn` | `tripleoctagon` | `parallel.fan_in` |
| `tool` | `NodeTool` | `parallelogram` | `tool` |
| `stack.manager_loop` | `NodeManagerLoop` | `house` | `stack.manager_loop` |
| `subgraph` | `NodeSubgraph` | `tab` | `subgraph` |

The adapter's `nodeKindToShapeMap` in [`pipeline/dippin_adapter.go`](../../pipeline/dippin_adapter.go)
maps exactly `{NodeAgent, NodeHuman, NodeTool, NodeParallel, NodeFanIn, NodeSubgraph, NodeConditional, NodeManagerLoop}`.
`start` / `exit` are workflow-level fields (not NodeKinds) whose shapes are
forced by `ensureStartExitNodes`. `stack.manager_loop` is reachable via the
`NodeManagerLoop` IR kind (dippin-lang v0.22.0+) — `ir.ManagerLoopConfig` is
flattened into the six DOT-style attrs the handler consumes by
[`extractManagerLoopAttrs`](../../pipeline/dippin_adapter.go). Hand-authored
DOT graphs with a `type: stack.manager_loop` override continue to work.

Two overrides handled by `applyDiamondOverrides` ([`graph.go`](../../pipeline/graph.go)):

- A `diamond` node with a `tool_command` attr is reclassified to the
  `tool` handler (some graph generators emit diamond-shaped tool nodes).
- A `diamond` node with a `prompt` attr (but no `tool_command`) is
  reclassified to `codergen` and gets `auto_status: "true"` defaulted in.

An explicit `type:` attribute on any node overrides shape-based resolution
entirely — useful for edge cases or pipelines hand-authored in DOT.

### `auto_status` STATUS-line grammar

`auto_status: true` on an agent node makes `codergen` derive the node's
outcome from a `STATUS:` verdict in the response text
([`parseAutoStatus`](../../pipeline/handlers/codergen_autostatus.go)). The accepted
grammar (#233, #346, #645), applied per line and case-insensitively:

```
^\s*#*\s*[`*_~]*\s*STATUS\s*[`*_~]*\s*:\s*[`*_~]*\s*(success|fail|retry)\b
```

- Leading heading markers (`## STATUS:fail`), emphasis (`**STATUS: fail**`,
  `_STATUS: fail_`, `~~…~~`) and inline-code backticks (`` `STATUS:fail` ``)
  are skipped before the keyword and before the value.
- Everything after the value is ignored — `STATUS:fail.`, `STATUS: fail — 2
  checks failed`, `STATUS:fail (2)`, `STATUS:fail ❌` all parse as `fail`.
  The trailing `\b` keeps `STATUS: failure` / `STATUS: successful` from
  parsing; such a line (or `STATUS: maybe`) is not a verdict — it neither
  counts as found nor erases an earlier explicit verdict.
- **Last-line-wins**: every non-fenced line is scanned and the last verdict
  is the result. The SpecLint / ForgeSpec / VerifyMilestone /
  SynthesizeReviews / Decompose prompts rely on this — they emit
  `STATUS:fail` as the first line and override it with a final
  `STATUS:success` only when every check passes, so a truncated or
  verdict-less response keeps the early fail.
- **Fences**: a STATUS line inside a properly closed ``` block is ignored.
  Fence markers are paired in document order; when the count is odd the
  final marker is an unclosed opener (pasted grep/test output) and is
  ignored, so a verdict emitted after it still counts.
- **Missing verdict**: no parseable line at all → `EventAutoStatusMissing`
  (`auto_status_missing` audit event, `tracker diagnose` suggestion).
  `goal_gate: true` nodes fail closed; plain `auto_status` nodes keep the
  legacy success default, which is why gate-like prompts carry the
  early-`STATUS:fail` contract above.

## Handler index

Each per-handler doc goes deep on configuration attrs, outcomes, edge-case
behavior, and invariants. This table is the flat index.

| Handler | Source | Deep dive | Purpose |
|---|---|---|---|
| `codergen` | [`pipeline/handlers/codergen.go`](../../pipeline/handlers/codergen.go) | [`handlers/codergen.md`](./handlers/codergen.md) | LLM agent sessions: resolves prompt, picks backend, runs a session, captures response into `last_response` / `response.<nodeID>`, optionally parses `STATUS:` tokens. |
| `tool` | [`pipeline/handlers/tool.go`](../../pipeline/handlers/tool.go) | [`handlers/tool.md`](./handlers/tool.md) | Shell command execution with safe-key variable expansion, timeouts, output caps, denylist/allowlist enforcement, and sensitive-env stripping. |
| `wait.human` | [`pipeline/handlers/human.go`](../../pipeline/handlers/human.go) | [`handlers/human.md`](./handlers/human.md) | Blocking human gate: choice, freeform, yes/no, interview, hybrid review modes. Routed through a pluggable interviewer (TUI, autopilot, webhook). Carries structured attachments (`attachments_key`, #788) and a compact status block (`status_key`, #790) from context. |
| `parallel` | [`pipeline/handlers/parallel.go`](../../pipeline/handlers/parallel.go) | [`handlers/parallel-fan-in.md`](./handlers/parallel-fan-in.md) | Concurrent fan-out over `parallel_targets`. Spawns one goroutine per branch with an isolated context snapshot; records the fan-in join hint on the typed `Outcome.SuggestedNextNodes` field (#451). The engine's `applyOutcome` is the single point that mirrors that slice into the `suggested_next_nodes` context key, which the edge selector reads. |
| `parallel.fan_in` | [`pipeline/handlers/fanin.go`](../../pipeline/handlers/fanin.go) | [`handlers/parallel-fan-in.md`](./handlers/parallel-fan-in.md) | Join/aggregation node after a `parallel` dispatch. Reads `parallel.results` JSON, merges successful-branch context, and evaluates `fan_in_policy` (the parallel handler attaches the aggregated branch stats). |
| `subgraph` | [`pipeline/subgraph.go`](../../pipeline/subgraph.go) | [`handlers/subgraph.md`](./handlers/subgraph.md) | Executes a named child graph inline. Merges `subgraph_params` with child `vars` defaults, runs a child `Engine` with scoped event handlers, propagates the result outcome. |
| `conditional` | [`pipeline/handlers/conditional.go`](../../pipeline/handlers/conditional.go) | [`handlers/conditional.md`](./handlers/conditional.md) | Pure routing node: returns `OutcomeSuccess` with no writes and lets the engine's edge condition evaluator pick the next node based on existing context. |
| `stack.manager_loop` | [`pipeline/handlers/manager_loop.go`](../../pipeline/handlers/manager_loop.go) | [`handlers/manager-loop.md`](./handlers/manager-loop.md) | Async child-pipeline supervisor: launches a child in a goroutine, polls at intervals, evaluates `steer_condition`, and injects the `steer_context` map through the engine's steering channel (legacy `manager.*`-prefixed aliases are still accepted; the unprefixed names win when both are set). Attractor spec 4.11. |
| `start` | [`pipeline/handlers/start.go`](../../pipeline/handlers/start.go) | — | Pass-through entry node. Always returns `OutcomeSuccess` with no writes. Dispatches to whatever edge is selected. |
| `exit` | [`pipeline/handlers/exit.go`](../../pipeline/handlers/exit.go) | — | Pass-through terminal node. Returns `OutcomeSuccess`; the engine's `handleExitNode` takes over to run the goal-gate retry check and finalize the trace. |

`start` and `exit` are internal and don't get deep-dive docs — they're
pure pass-throughs whose behavior lives in the engine rather than in the
handler (see [`engine.md#run-loop`](./engine.md#run-loop)).

## Writes and reads contract

Handlers — notably `codergen`, `tool`, and `wait.human` in interview mode —
support declarative `writes:` and `reads:` attributes for structured I/O:

- `writes:` — a list of keys the node promises to produce in
  `Outcome.ContextUpdates`. After each handler returns,
  [`pipeline/handlers/declared_writes.go`](../../pipeline/handlers/declared_writes.go)
  extracts those keys from the handler's output, validates required fields,
  and fails the node if anything declared is missing or malformed.
- `reads:` — a list of keys the node consumes. When a node's fidelity
  keeps only a fixed key set (`summary:medium`, `truncate`), its `reads:`
  keys are kept as well, both in its prompt view and when resume
  compaction (which degrades the entry node's fidelity one level) rewrites
  the run context. At `truncate` they are cut to 500 characters like every
  other key; `summary:low` and `compact` do not keep them. See
  [`context-flow.md`](./context-flow.md#fidelity-levels).

The user-facing model (including examples, `response_format: json_object`
integration, and the safe-key restrictions on tool `command:` fields) is
documented in full at
[`context-flow.md`](./context-flow.md#returning-custom-data-from-a-node).

## Related docs

- [`engine.md`](./engine.md) — how the engine invokes handlers and consumes
  outcomes.
- [`context-flow.md`](./context-flow.md) — how
  handlers write and read the shared context.
- [`handlers/tool.md`](./handlers/tool.md#shell-execution-model) — how tool
  `command:` / `tool_command` bodies run through `sh -c`, including the
  POSIX `sh` requirement and shebang caveat.
- [`backends.md`](./backends.md) — how `codergen` delegates to pluggable
  agent backends.
- [`adapter.md`](./adapter.md) — how dippin-lang IR maps to the shapes
  this doc describes.
