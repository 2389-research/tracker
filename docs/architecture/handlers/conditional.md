# Conditional (Edge Condition Evaluator)

## Purpose

A "conditional" node in tracker is a diamond-shaped router. The node itself does
no real work — its handler is a no-op that returns `OutcomeSuccess` — but its
outgoing edges carry `when` conditions that the engine evaluates to pick the
next step. The actual routing logic lives in
[`pipeline/condition.go`](../../../pipeline/condition.go), and every handler
(not just conditional nodes) is routed through the same evaluator. Use a
conditional node when you want an explicit branch point that doesn't execute an
agent or a tool — just inspects context and picks a path.

## Node attributes

Conditional nodes have no specific attributes. The routing lives on outgoing
edges via the `when` clause (see the dippin-lang spec). The handler
implementation is a single-file [`ConditionalHandler`](../../../pipeline/handlers/conditional.go)
that always returns success; everything below is about the evaluator that runs
on every edge, not just on edges out of a conditional node.

## Operators and syntax

Supported forms, parsed in priority order: `||` (lowest) → `&&` → clause.

| Operator | Form | Semantics |
|----------|------|-----------|
| `=` / `==` | `ctx.outcome = success` | String equality |
| `!=` | `ctx.outcome != fail` | String inequality |
| `contains` | `ctx.last_response contains error` | Substring match |
| `startswith` | `ctx.tool_stdout startswith ERROR` | Prefix match |
| `endswith` | `ctx.last_response endswith .json` | Suffix match |
| `in` | `ctx.outcome in success,retry` | Membership against comma-separated set |
| `matches` | `ctx.branch matches ^feature/` | Regex match (spaced) |
| `>` `<` `>=` `<=` | `ctx.count >= 5` | Numeric comparison (surrounding spaces required) |
| `not <op>` | `ctx.x not contains foo` | Negated form of `contains`, `startswith`, `endswith`, `in`, `matches` |
| `not <clause>` | `not ctx.outcome = success` | Clause-level negation |
| `&&` / `and` | `ctx.a = 1 && ctx.b = 2` | Logical AND, short-circuited (`and` is a spaced synonym) |
| `\|\|` / `or` | `ctx.a = 1 \|\| ctx.b = 2` | Logical OR, short-circuited (`or` is a spaced synonym) |

Empty or whitespace-only conditions evaluate to `true` (equivalent to an
unconditional edge).

Double-quoted right-hand operands may contain operator text and logical
delimiters literally. Tracker removes exactly one surrounding quote pair and
decodes `\"` as `"`, then `\\` as `\`, for equality and word operators alike.
Logical splitting and comparison-operator discovery both ignore content inside
double quotes. A quote preceded by an odd run of backslashes is escaped; a quote
preceded by an even run closes the operand. An unmatched double quote is an
error that includes the original expression.

Semantic validation applies the same quote-aware grammar to every logical
branch independently. An invalid later branch is rejected even when runtime
evaluation of an earlier branch would short-circuit.

### Known limitations

Documented at the top of
[`pipeline/condition.go`](../../../pipeline/condition.go):

- No parentheses for grouping. Precedence is fixed: `||` < `&&` < clause.
- Only double quotes define quoted operands. Single quotes retain their existing
  literal behavior.

## Namespace handling

The evaluator resolves variable references on the LHS of a clause with
[`resolveVariable`](../../../pipeline/condition.go), which walks four lookup
strategies:

1. Bare key: `outcome`, `last_response` — looks up directly in the pipeline
   context.
2. `ctx.<key>`: strips the `ctx.` prefix, then falls through to the bare-key
   lookup. This is the form emitted by dippin-lang IR.
3. `context.<key>`: alias for `ctx.` — same behavior.
4. `internal.<key>` (or `ctx.internal.<key>` / `context.internal.<key>`):
   routed to the engine-only `internal` namespace, which stores bookkeeping
   like `_artifact_dir`.

Unresolved references log a warning and default to the empty string — not a
silent success, but execution continues. See
[`resolveAndWarnVar`](../../../pipeline/condition.go).

## Outcomes produced

The `ConditionalHandler` itself always returns
`pipeline.Outcome{Status: OutcomeSuccess}`. No `ContextUpdates`,
`PreferredLabel`, or `SuggestedNextNodes` are written. Routing is entirely the
engine's job, so the handler exists only to satisfy the graph-traversal
contract.

## Events emitted

Emitted by the engine (not by the handler) in
[`pipeline/engine_edges.go`](../../../pipeline/engine_edges.go) while it walks
outgoing edges:

| Event | When |
|-------|------|
| `EventDecisionCondition` | One per conditional edge evaluated — records the expression, match result, and a context snapshot |
| `EventDecisionEdge` | Emitted once when an edge is selected; records `EdgePriority` (condition / label / other / suggested / else / weight / lexical / fallback / override) |
| `EventEdgeTiebreaker` | Emitted when two or more equal-weight unconditional edges force a lexical tiebreak |
| `EventStageFailed` | Emitted by the engine on strict-failure-edge enforcement — node outcome was `fail` and no outgoing edge had a condition (see below) — and on the failure cascade's terminal halt (#653: guards all missed and no `fallback_target` / `on_failure` resolved) |

## Strict failure edges

[`checkStrictFailure`](../../../pipeline/engine.go) halts the pipeline when the
current node's `outcome` is `fail` and every outgoing edge is unconditional.
This is deliberate: an unconditional edge from a failed node almost always
means the pipeline author forgot to handle failure. To route on failure,
explicitly add `when ctx.outcome = fail` on one of the outgoing edges.

From
[`hasAnyConditionalEdge`](../../../pipeline/engine.go):

> When a node has conditional edges, the pipeline author has intentionally
> designed routing for different outcomes. When all edges are unconditional,
> a failure outcome would blindly continue — which is almost always a bug.

## Edge selection priority

Evaluated top-down in [`selectEdge`](../../../pipeline/engine_edges.go):

1. **Condition**: first edge whose `when` expression evaluates to true.
2. **Preferred label**: matches `pctx[preferred_label]` against `edge.Label`
   (human gate choice-mode). On a labeled `wait.human` gate whose reply came
   from freeform input, an unmatched reply routes to the first unconditional
   edge labeled `other` (priority `other`) or fails the gate (#721).
3. **Suggested next nodes**: matches `pctx[suggested_next_nodes]` against
   `edge.To` (parallel handler's join hint).
4. **Else**: the section-level `else ->` target when every guard/label/suggested
   match failed and `ctx.outcome != fail` (success-side only, #649).
5. **Weight**: highest `weight` attr wins.
6. **Lexical**: tie-break among equal-weight unconditional edges.

## Example

```dip
agent Verify
  prompt: "Check that the build succeeds."
  auto_status: true

conditional Gate

Verify -> Gate
Gate -> Retry when: ctx.outcome = retry
Gate -> Escalate when: ctx.outcome = fail
Gate -> Done when: ctx.outcome = success
```

The `Verify` agent emits a `STATUS:` directive that gets parsed into the
`outcome` context key (via `auto_status: true`). `Gate` is a conditional node
— its handler is a no-op, but the three outgoing edges are mutually exclusive
and exhaustive across the three outcomes. No unconditional fallback is needed
because the three conditions cover every value `auto_status` can produce.

## Gotchas

- **Dippin-lang emits `ctx.` prefix.** The evaluator strips it. Always use
  `ctx.X` in `.dip` files; bare `X` works in tests but is inconsistent with
  the IR.
- **The adapter synthesizes implicit edges.** For parallel/fan-in nodes, the
  adapter in
  [`pipeline/dippin_adapter_edges.go`](../../../pipeline/dippin_adapter_edges.go)
  generates unconditional edges from `ParallelConfig.Targets` /
  `FanInConfig.Sources`. These implicit edges participate in the same
  routing priority but are not visible in the source `.dip` file.
- **No unconditional fallback to a loop target.** Pairing
  `when ctx.outcome = fail -> FixX` with an unconditional `-> FixX` creates
  an infinite loop when `outcome` is not `fail` (the fallback catches the
  success case and routes right back). Send fallbacks to an escalation gate
  or Done instead.

## See also

- [`pipeline/condition.go`](../../../pipeline/condition.go) — evaluator
- [`pipeline/engine_edges.go`](../../../pipeline/engine_edges.go) — edge
  selection priority
- [`pipeline/handlers/conditional.go`](../../../pipeline/handlers/conditional.go)
  — the no-op handler
- [Parallel and Fan-In](./parallel-fan-in.md) — how `suggested_next_nodes`
  works
- [Human Gate](./human.md) — how `preferred_label` works
- `CLAUDE.md` — `### Edge routing — no unconditional fallbacks to loop targets`
  and `### Strict failure edges (v0.13.0)`
