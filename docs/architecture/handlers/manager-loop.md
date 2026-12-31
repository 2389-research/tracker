# Manager Loop Handler (`stack.manager_loop`)

The manager loop implements Attractor spec 4.11 — a supervisor node that
launches a child pipeline asynchronously, polls at intervals, and optionally
steers the running child by injecting context mid-execution.

## Lifecycle

```text
┌─────────────────────────────────────────────┐
│  Manager Node (parent pipeline)             │
│                                             │
│  1. Look up child graph by subgraph_ref     │
│  2. Build child Engine with scoped events   │
│  3. Launch child in goroutine               │
│  4. Enter poll loop ─────────────┐          │
│     │                            │          │
│     ├─ ctx.Done? → cancel+wait → fail      │
│     ├─ child finished? → return result      │
│     └─ poll tick (every 45s default):       │
│         ├─ increment cycle counter          │
│         ├─ check max_cycles → fail if hit   │
│         ├─ evaluate stop_condition → early  │
│         │   success if matched              │
│         └─ evaluate steer_condition →       │
│             inject keys into child channel  │
└─────────────────────────────────────────────┘
```

## Configuration (node attributes)

Attribute names are the unprefixed form — the authoritative contract emitted
by the dippin-lang v0.22.0+ adapter. The legacy `manager.*` prefixed form is
still accepted for hand-authored DOT files that predate the IR migration;
when both are present the unprefixed form wins.

| Attribute | Legacy alias | Default | Purpose |
|-----------|--------------|---------|---------|
| `subgraph_ref` | — | (required) | Name of the child graph to launch |
| `poll_interval` | `manager.poll_interval` | `45s` | How often to check conditions |
| `max_cycles` | `manager.max_cycles` | `1000` | Safety limit before forced stop |
| `stop_condition` | `manager.stop_condition` | (none) | Expression evaluated against parent context each tick |
| `steer_condition` | `manager.steer_condition` | (none) | When true, inject `steer_context` into child |
| `steer_context` | `manager.steer_context` | (none) | `key=value,key=value` pairs sent to child |

`steer_condition` and `steer_context` must be set together or neither —
partial steering configs are rejected at parse time because one half of the
pair renders the supervisor inert.

**Percent-encoding for `steer_context` reserved chars.** The three delimiter
characters used by the flat representation must be percent-encoded when they
appear inside a key or value: `,` → `%2C`, `=` → `%3D`, `%` → `%25` (the
escape character itself). The adapter emits this form automatically from
`ir.ManagerLoopConfig.SteerContext`; hand-authored DOT files need to do the
encoding manually. Example: a value `speed,up` is written as `speed%2Cup`.

**`steer.*` namespacing on injection (#177 option B).** Every steer_context
key is rewritten with a `steer.` prefix before it lands in the child's
`PipelineContext`. So an author-written
`steer_context: { hint: "speed_up", outcome: "fail" }` becomes
`steer.hint = "speed_up"` and `steer.outcome = "fail"` in the child run —
*never* bare `hint` or `outcome`. This is a security gate, not a stylistic
choice: the four safe-allowlisted bare ctx keys that `tool_command` variable
expansion permits (`outcome`, `preferred_label`, `human_response`,
`interview_answers`) live in the global namespace, and a bare-key steer
write would let an attacker-controlled value reach a shell command via
`${ctx.outcome}` etc. Putting steered keys under `steer.*` makes the
collision impossible by construction. The transform happens in
`pipeline/handlers/manager_loop.go:namespaceSteerKeys` at
`parseManagerLoopConfig` time and is idempotent (already-namespaced keys
aren't double-prefixed). Authors who want to read steered values in
prompts or conditions reference them as `${ctx.steer.<key>}`.

## Key Design Decisions

### Isolation

The child gets a *snapshot* of the parent context (`pctx.Snapshot()`), not a
shared reference. Parent writes (`stack.child.status`, `stack.child.cycles`)
don't bleed into the child, and child writes don't pollute the parent until the
child finishes and its context is merged back via `ContextUpdates`.

### Steering Channel

The manager creates a buffered channel (`chan map[string]string`, cap 1) and
passes it to the child engine via `WithSteeringChan`. The engine drains this
channel *between* nodes (after one node's outcome is applied, before the next
node starts). This means steering takes effect at node boundaries, not
mid-execution.

The drain uses a non-blocking loop:

```go
func (e *Engine) drainSteering(s *runState) {
    if e.steeringCh == nil { return }
    for {
        select {
        case update, ok := <-e.steeringCh:
            if !ok { return }
            s.pctx.MergeWithoutDirty(update)
        default:
            return
        }
    }
}
```

This mirrors the `agent/session_run.go:drainSteering()` pattern. Steering
updates use `MergeWithoutDirty` so they are not attributed to any node's
scoped namespace.

### Goroutine Safety

The child runs in a goroutine with `defer/recover` for panic protection. On
all early-exit paths (cancel, max_cycles, stop_condition), the manager calls
`cancelChild()` then waits for the child with a bounded grace period (30s).
If the child is stuck in a non-context-aware handler, the manager returns
after the grace period rather than blocking indefinitely. This is a
best-effort join — cooperative cancellation from child handlers is required
for prompt cleanup.

### Status Preservation

Non-success child exit statuses (e.g. `OutcomeBudgetExceeded`) are recorded
in `stack.child.exit_status` for inspection and routing. The handler itself
always returns `OutcomeFail` for non-success children because handler-level
outcomes must be from the handler-outcome set (`success`/`fail`/`retry`) —
engine-level statuses would be misinterpreted by the parent engine's outcome
switch. One exception: a child that ends **paused** returns its `PauseError`
to the parent (`stack.child.status = "paused"`), so a billing pause pauses the
parent at the manager-loop node and `tracker -r` re-runs it. In pause mode a
human gate inside a `manager_loop` child fails closed (routable `OutcomeFail`),
because re-running the child would regenerate the question (#732). The child
inherits the parent's run id (#718), so its events and trace correlate with
the parent run.

### Stop Condition Semantics

A stop condition match returns `OutcomeSuccess` — it's an intentional early
exit ("I've seen enough"), not a failure. Pipelines can distinguish this via
`stack.child.status = stop_condition_met`.

## Context Keys Written

| Key | Values | Description |
|-----|--------|-------------|
| `stack.child.status` | `running`, `success`, `failed`, `error`, `cancelled`, `paused`, `max_cycles_exceeded`, `stop_condition_met`, `stop_condition_invalid`, `steer_condition_invalid` | Current child lifecycle state (`paused` = child ended in a billing/gate pause; the parent returns its `PauseError`) |
| `stack.child.cycles` | integer string | Number of poll ticks elapsed |
| `stack.child.exit_status` | outcome string | Raw outcome status from child engine |

## Example `.dip` Usage

```dot
Manager [shape=house handler="stack.manager_loop"
         subgraph_ref="agent_loop"
         poll_interval="30s"
         max_cycles="20"
         stop_condition="stack.child.cycles = 10"
         steer_condition="stack.child.cycles = 5"
         steer_context="hint=speed_up,priority=high"]
```

The legacy `manager.*` prefix is equivalent and still accepted:

```dot
Manager [shape=house handler="stack.manager_loop"
         subgraph_ref="agent_loop"
         manager.poll_interval="30s"
         manager.max_cycles="20"
         manager.stop_condition="stack.child.cycles = 10"
         manager.steer_condition="stack.child.cycles = 5"
         manager.steer_context="hint=speed_up,priority=high"]
```

This launches the `agent_loop` subgraph, checks every 30s, injects
`hint=speed_up` + `priority=high` into the child at cycle 5, and stops early
at cycle 10 if the child hasn't finished yet.

## Relationship to SubgraphHandler

The manager loop shares construction patterns with `SubgraphHandler`:
- Both use `NodeScopedPipelineHandler` for event scoping
- Both use `RegistryFactory` for child registry construction
- Both pass `WithInitialContext(pctx.Snapshot())` to isolate the child

The key difference: `SubgraphHandler` runs the child synchronously (blocking
the parent), while the manager loop runs it asynchronously and polls. This
enables long-running children that the parent can observe, steer, or
terminate.

## Events Emitted

| Event Type | When |
|------------|------|
| `EventStageStarted` | Child launched |
| `EventManagerCycleTick` | Each poll tick; also when steering is injected |
| `EventStageCompleted` | Child succeeded or stop_condition met |
| `EventStageFailed` | Child failed, max_cycles reached, or error |

## File Locations

- Handler: `pipeline/handlers/manager_loop.go`
- Engine steering: `pipeline/engine_run.go` (`drainSteering`)
- Engine option: `pipeline/engine.go` (`WithSteeringChan`)
- Tests: `pipeline/handlers/manager_loop_test.go`, `pipeline/engine_steering_test.go`
