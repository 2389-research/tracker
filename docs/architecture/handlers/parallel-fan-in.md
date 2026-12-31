# Parallel and Fan-In Handlers (`parallel`, `parallel.fan_in`)

## Purpose

Parallel fan-out runs multiple branches concurrently and fan-in collects the
results. The parallel handler is the dispatch point: it spins up one
goroutine per branch target, hands each a fresh context snapshot, executes
them in parallel (subject to an optional concurrency cap), and stores the
collected `ParallelResult` array in context for the fan-in node to merge.

Use parallel+fan-in when the branches are independent — for example,
running the same review across three different models, or gathering
diagnostics from several sources before a human gate. When branches need to
pass data between themselves, use sequential nodes instead; each branch runs
with an isolated context and their writes only merge at fan-in.

Ground truth:
[`pipeline/handlers/parallel.go`](../../../pipeline/handlers/parallel.go),
[`pipeline/handlers/fanin.go`](../../../pipeline/handlers/fanin.go).

## Architectural note

From `CLAUDE.md`:

> The engine doesn't know about parallel/fan-in. The engine treats every
> node the same: execute handler, select edge, advance. The parallel
> handler does concurrent dispatch internally and hints the engine where to
> go next via `suggested_next_nodes`.

This matters for understanding the edge-routing flow: outgoing graph edges
from the parallel node are **ignored for branch dispatch** — dispatch
targets come from the `parallel_targets` attr. But outgoing edges to the
join node are still used by the engine's normal edge selector once the
parallel handler suggests the join.

## Node attributes — parallel

| Attribute | Type | Default | Behavior |
|-----------|------|---------|----------|
| `parallel_targets` | string (comma-separated) | — | Branch target node IDs. Required unless outgoing graph edges carry the targets. |
| `parallel_join` | string | empty | Node ID of the fan-in node branches should reconverge on. Written into `suggested_next_nodes` for engine routing. |
| `max_concurrency` | int | 0 (unbounded) | Cap on concurrent branch goroutines. Used as a semaphore. |
| `branch_timeout` | duration | 0 (none) | Per-branch wall-clock timeout applied via `context.WithTimeout`. |
| `branch.N.target` | string | — | Declares override group N applies to the given target node ID. |
| `branch.N.<attr>` | string | — | Attrs to override on branch N's target node (e.g. `branch.0.llm_model=gpt-4o`, `branch.1.fidelity=full`). |
| `fan_in_policy` | string | `any` | Aggregate policy: `any` (≥1 branch succeeds), `all` (every branch), or `quorum` (at least `quorum` successes). Evaluated by both the parallel and fan-in handlers (#313). |
| `quorum` | int | — | Required success count when `fan_in_policy: quorum`; a quorum policy without a positive value is a config error. |

Typed accessor: [`Node.ParallelConfig`](../../../pipeline/node_config.go).

## Node attributes — fan-in

| Attribute | Type | Default | Behavior |
|-----------|------|---------|----------|
| `fan_in_sources` | string (comma-separated) | — | Upstream source node IDs — documented for dippin adapter; reads happen from the shared `parallel.results` key. |
| `fan_in_policy` | string | `any` | Aggregate policy (`any` / `all` / `quorum`) re-evaluated at the join (#313). |
| `quorum` | int | — | Required success count for `fan_in_policy: quorum`. |

The fan-in handler reads `parallel.results` out of context directly; it
doesn't inspect its own attrs at runtime.

`parallel.results` survives a checkpoint resume at every fidelity level
(#697): a run stopped between the parallel node and its fan-in (budget
halt, Ctrl-C, kill) resumes into the fan-in with the branch results the
checkpoint holds, without re-running the branches. An empty
`parallel.results` (results lost, e.g. by a resume under a build before
the fix) fails the fan-in with an error that says so; recover with
`tracker -r <run-id> --from <parallel node> <pipeline>`, which re-runs
the fan-out. `-r` takes the run ID as its value, so the ID must come
right after it.

## Execute lifecycle

```mermaid
sequenceDiagram
    participant E as Engine
    participant P as ParallelHandler
    participant B0 as Branch 0 goroutine
    participant B1 as Branch 1 goroutine
    participant F as FanInHandler

    E->>P: Execute parallelNode
    P->>P: resolveBranchEdges from parallel_targets or outgoing
    P->>P: parseBranchOverrides
    P->>P: emit EventParallelStarted
    par branch 0
        P->>B0: runBranch with snapshot timeout semaphore
        B0->>B0: emit EventStageStarted
        B0->>B0: registry.Execute on target
        B0-->>P: ParallelResult via resultsCh
        B0->>B0: emit EventStageCompleted
    and branch 1
        P->>B1: runBranch
        B1->>B1: registry.Execute
        B1-->>P: ParallelResult
    end
    P->>P: wg.Wait then aggregate
    P->>P: pctx.Set parallel.results JSON
    P-->>E: Outcome status SuggestedNextNodes=joinID
    E->>F: Execute joinNode
    F->>F: unmarshal parallel.results
    F->>F: mergeSuccessfulBranches
    F-->>E: Outcome status ContextUpdates=merged
```

## Branch dispatch

[`collectBranchEdges`](../../../pipeline/handlers/parallel.go) picks one of
two sources for branch targets:

1. **`parallel_targets` attr** — when non-empty, split on commas, trim, and
   build synthetic `Edge{From: parallelNode.ID, To: target}` entries.
2. **Outgoing graph edges** — fallback when no `parallel_targets` attr is
   set. The edge to `parallel_join` is filtered out so it doesn't run as a
   branch.

In practice, dippin-lang `.dip` files carry `parallel_targets` via
`ParallelConfig.Targets`, which the adapter translates into the node attr.
The fallback exists for hand-written graphs and older DOT files.

## Branch context isolation

Each branch goroutine calls
[`pipeline.NewPipelineContextFrom(snapshot)`](../../../pipeline/context.go)
to build a fresh context from a snapshot of the parent's context at dispatch
time. This means:

- Branches see all parent context at launch (including `graph.*` attrs,
  previous node writes, `_artifact_dir`).
- Branch writes do not bleed into each other. Two branches writing the same
  key don't collide.
- Branch writes only flow back to the parent at fan-in, via the merge
  described below.

The artifact directory internal key is explicitly re-seeded on the branch
context so branches write into the same run artifact root as the parent.

Each branch context is also seeded with `ctx.branch_id` — the branch's target
node ID (#420). Because branches share one working tree but their writes do not
merge until fan-in, any *on-disk* per-loop state (a fix-attempt / restart
counter file) must be namespaced by branch or two concurrent fix-loops clobber
one shared path. A branch's tool node keys its counter as
`.ai/milestones/${ctx.branch_id}/fix_attempts`. `branch_id` is engine-set to an
author-controlled node ID (never LLM output), so it is on the `tool_command`
safe-key allowlist — unlike LLM-origin `ctx.*` keys, it may interpolate into a
shell command. A branch that fans out to a subgraph inherits this snapshot, so
the child's tool nodes read the same `branch_id`; the subgraph also runs a child
engine with its own checkpoint/`RestartCount`, giving that branch an independent
restart budget.

## Branch overrides

[`parseBranchOverrides`](../../../pipeline/handlers/parallel.go) harvests
`branch.N.*` attrs on the parallel node and groups them by the `branch.N.target`
field. For each target node ID, the handler builds an override map applied
via a shallow clone of the target node:

```dip
parallel Review
  parallel_targets: "ReviewFast, ReviewDeep"
  parallel_join: "Merge"
  branch.0.target: "ReviewFast"
  branch.0.llm_model: "gpt-4o-mini"
  branch.1.target: "ReviewDeep"
  branch.1.llm_model: "o1"
```

Override semantics: node attrs are overlaid onto a clone of the target
node's `Attrs`; other fields (`Shape`, `Label`, `Handler`) are preserved.
The original target node in the graph is untouched, so a second parallel
node pointing at the same target isn't affected.

## Concurrency and timeout

- `max_concurrency` → a buffered `chan struct{}` used as a semaphore
  ([`makeSemaphore`](../../../pipeline/handlers/parallel.go)). A value of 0
  disables the semaphore (unbounded). Each goroutine acquires a slot before
  starting real work and releases it on exit via `defer`.
- `branch_timeout` → wraps each branch's execution context with
  `context.WithTimeout`. On timeout, the branch returns with whatever
  outcome the registry produced — typically a context-cancellation error
  that the handler treats as `OutcomeFail`.

The semaphore wait itself is cancellable: if the parent context cancels
while a branch is blocked waiting for a slot, the branch records
`context canceled while waiting for concurrency slot` and returns.
`wg.Done()` is deferred before the semaphore wait, so this early-exit path
still releases the WaitGroup — a prior bug where the defer sat after the
select could deadlock `wg.Wait()` on cancellation.

## Panic safety

Every branch goroutine has a deferred
[`recoverBranch`](../../../pipeline/handlers/parallel.go) that converts a
panic into a `ParallelResult{Status: OutcomeFail, Error: "panic in branch..."}`
plus an `EventStageFailed` event. The parent goroutine never crashes because
of a misbehaving branch handler.

## ParallelResult

```go
type ParallelResult struct {
    NodeID         string
    Status         string
    ContextUpdates map[string]string
    Error          string
    Stats          *pipeline.SessionStats
}
```

Each branch's result combines:

- The target node's `Outcome.Status` and `Outcome.ContextUpdates`.
- **Diff** of context writes applied to the branch context during
  execution (`branchCtx.DiffFrom(snapshot)`) — catches writes that
  happen inside sub-handlers but aren't in the outcome's explicit
  `ContextUpdates`. Both are merged with outcome updates winning on
  conflicts.
- `Stats` — the target handler's session stats (if codergen), so the parent
  node's trace entry can carry combined tokens/cost from all branches.

## Aggregate outcome from parallel handler

[`aggregateStatus`](../../../pipeline/handlers/parallel.go) evaluates the node's
`fan_in_policy`: `any` (default) succeeds if at least one branch succeeded,
`all` requires every branch, and `quorum` requires `quorum` successes; an
unknown policy or a quorum without a positive value is a config error. A
non-`any` policy also records `fan_in.policy_detail`.

The outcome sets `SuggestedNextNodes = [parallel_join]` (the typed field the
engine mirrors into `suggested_next_nodes`) so the edge selector prefers the
join node — except when a non-default `fan_in_policy` is unsatisfied, which
suppresses the join hint so a policy failure is not masked. Any outgoing edges
from the parallel node that don't point to the join are ignored (they were used
for branch dispatch, not for post-fan-out routing).

## Fan-in merge

[`FanInHandler.Execute`](../../../pipeline/handlers/fanin.go):

1. Reads the JSON-encoded `parallel.results` from context.
2. Iterates in order. For each **successful** branch, merges its
   `ContextUpdates` into an accumulator map — later successful branches
   overwrite earlier ones on key conflict.
3. Evaluates the node's `fan_in_policy` (`any` default / `all` / `quorum`) and
   returns `OutcomeSuccess` when satisfied, else `OutcomeFail`; a non-`any`
   policy also writes `fan_in.policy_detail`.

**Failed branches' context updates are discarded.** If you need data from a
failed branch, have the branch itself write to a non-conflicting key
(e.g. `<branchID>.error`) and it'll still be in `parallel.results` JSON
for inspection — but it won't be merged into the fan-in outcome.

## Events emitted

Parallel handler:

| Event | When |
|-------|------|
| `EventParallelStarted` | Before dispatch. `Message` lists branch IDs. |
| `EventStageStarted` | One per branch, inside `runBranch`, for TUI visibility. |
| `EventStageCompleted` / `EventStageFailed` | One per branch, emitted via `emitBranchComplete` based on the branch's status. |
| `EventParallelCompleted` | After all branches return, `Message` gives the aggregate status. |
| `EventStageFailed` (panic) | From `recoverBranch` when a goroutine panics. |

Fan-in handler emits none directly — engine emits the normal stage
lifecycle events.

## Aggregate session stats

[`aggregateBranchStats`](../../../pipeline/handlers/parallel_stats.go) sums
`SessionStats` across branches: turns, tool calls, input/output tokens,
reasoning and cache-read/cache-write tokens, cost, compactions, cache
hits/misses, longest turn (max), and the per-tool
call map (additive). `FilesModified`/`FilesCreated` lists are concatenated.
This single aggregated `Stats` is attached to the parallel node's outcome so
the parent trace entry reflects the full cost of the fan-out. It keeps the
branches' attribution too (#711, `SessionStats.AttributeBranches`):
`SessionCount` counts their sessions, `Provider` is set when every branch
names the same provider, and `ProviderUsage` splits the usage when they
differ, with a branch that failed over contributing its own split. The usage
rollup then files each branch under its own provider. `Disposition` (#754) is
kept only when every branch reports the same non-empty token; disagreement or
a missing token leaves it empty. `Estimated` is OR-propagated (and
`EstimateSource` carried from the first estimated branch), so one heuristic ACP
branch taints the aggregated stats.

## Edge cases and gotchas

- **Parallel targets do not share context during execution.** Two branches
  writing to `last_response` are independent — neither sees the other. The
  fan-in sees both via `parallel.results[].context_updates`.
- **Pauses propagate out of branches.** A branch that hits a billing/quota
  exhaustion returns a `PauseError` and pauses the parent at the parallel node
  instead of flattening to a branch fail or a masked success under the `any`
  policy. In pause mode every branch gate is recorded (lowest branch first) and
  answered together (`AnswerInput.Gates`; a billing pause in any branch outranks
  the gates). A gate inside a subgraph below a branch fails closed in pause
  mode (#732).
- **The adapter synthesizes implicit edges.** Dippin IR doesn't emit
  explicit edges for parallel target fan-out; the adapter generates them so
  the graph is structurally complete. See `CLAUDE.md` § Dippin-lang
  compatibility.
- **`fallback_target` on a branch-target node is refused at dispatch.**
  Branch nodes execute via `registry.Execute` inside `runBranch` and never
  pass through the engine's strict-failure path
  (`checkStrictFailure`/`findFallbackTarget`), so a node-level
  `fallback_target` on a branch target would be silently inert. The parallel
  handler fails fast before dispatching any branch instead (#313). Route
  branch failure at the aggregating node: declare `fan_in_policy: all` (or
  `quorum`) and add a conditional `when ctx.outcome = fail` edge. Graph-level
  `defaults: on_failure` is unaffected.
- **Branch overrides are keyed by target node ID, not by branch index.**
  Two parallel nodes pointing at the same target with different overrides
  will collide if they run concurrently — make the targets distinct node
  IDs instead.
- **`max_concurrency` can cause silent serialization.** Setting
  `max_concurrency=1` runs branches sequentially inside goroutines;
  correctness is preserved but you lose the parallelism benefit.
  Log inspection should confirm actual parallel execution before trusting
  throughput claims.

## Example

```dip
parallel ReviewFanOut
  parallel_targets: "ReviewArch, ReviewSec, ReviewPerf"
  parallel_join: "Merge"
  max_concurrency: "3"
  branch_timeout: "5m"
  branch.0.target: "ReviewArch"
  branch.0.llm_model: "gpt-4o"
  branch.1.target: "ReviewSec"
  branch.1.llm_model: "claude-sonnet-4"
  branch.2.target: "ReviewPerf"
  branch.2.llm_model: "o1-mini"

parallel.fan_in Merge
  fan_in_sources: "ReviewArch, ReviewSec, ReviewPerf"

Plan -> ReviewFanOut
ReviewFanOut -> Merge
Merge -> Done when: ctx.outcome = success
Merge -> Escalate when: ctx.outcome = fail
```

Three reviewer branches run concurrently with different models. Each gets
its own context snapshot at launch. `Merge` collects the results and merges
the writes from any branch that succeeded. Each branch has a 5-minute
ceiling.

## See also

- [`pipeline/handlers/parallel.go`](../../../pipeline/handlers/parallel.go)
  — dispatch, goroutines, overrides
- [`pipeline/handlers/fanin.go`](../../../pipeline/handlers/fanin.go) —
  merge
- [`pipeline/node_config.go`](../../../pipeline/node_config.go) —
  `ParallelNodeConfig`
- [`pipeline/dippin_adapter_edges.go`](../../../pipeline/dippin_adapter_edges.go)
  — synthesized edges from `ParallelConfig.Targets`
- [Conditional (edge evaluator)](./conditional.md) — how
  `suggested_next_nodes` is matched during edge selection
- [Pipeline Context Flow](../context-flow.md) — the
  `parallel.results` key shape
- `CLAUDE.md` § `Parallel execution`
