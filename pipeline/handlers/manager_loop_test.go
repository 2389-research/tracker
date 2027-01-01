// ABOUTME: Tests for the manager loop handler that supervises a child pipeline asynchronously.
// ABOUTME: Validates child launch, polling, context merge, max_cycles exit, and cancellation.
package handlers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/2389-research/tracker/pipeline"
)

// buildChildGraph creates a minimal child pipeline graph (start → step → exit)
// where "step" uses the given handler name. Uses Mdiamond/Msquare shapes so
// AddNode auto-assigns start/exit nodes. The step handler is set after AddNode
// to prevent shape-based auto-resolution from overriding it.
func buildChildGraph(stepHandlerName string) *pipeline.Graph {
	g := pipeline.NewGraph("child")
	g.AddNode(&pipeline.Node{ID: "start", Shape: "Mdiamond", Attrs: map[string]string{}})
	g.AddNode(&pipeline.Node{ID: "step", Shape: "box", Attrs: map[string]string{}})
	g.Nodes["step"].Handler = stepHandlerName
	g.AddNode(&pipeline.Node{ID: "exit", Shape: "Msquare", Attrs: map[string]string{}})
	g.AddEdge(&pipeline.Edge{From: "start", To: "step"})
	g.AddEdge(&pipeline.Edge{From: "step", To: "exit"})
	return g
}

// collectingEventHandler captures pipeline events for assertion.
type collectingEventHandler struct {
	mu     sync.Mutex
	events []pipeline.PipelineEvent
}

func (h *collectingEventHandler) HandlePipelineEvent(evt pipeline.PipelineEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, evt)
}

func (h *collectingEventHandler) Events() []pipeline.PipelineEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := make([]pipeline.PipelineEvent, len(h.events))
	copy(cp, h.events)
	return cp
}

func TestManagerLoopHandler_Name(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, nil, nil)
	if h.Name() != "stack.manager_loop" {
		t.Errorf("Name() = %q, want %q", h.Name(), "stack.manager_loop")
	}
}

func TestManagerLoopHandler_MissingSubgraphRef(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, nil, nil)
	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if err == nil {
		t.Fatal("expected error for missing subgraph_ref")
	}
}

func TestManagerLoopHandler_SubgraphNotFound(t *testing.T) {
	graphs := map[string]*pipeline.Graph{}
	h := NewManagerLoopHandler(graphs, nil, nil, nil)
	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref": "nonexistent",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if err == nil {
		t.Fatal("expected error for missing graph")
	}
}

func TestManagerLoopHandler_ChildSucceeds(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	// Build a registry with a stub that succeeds and writes a context key.
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "step_handler",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			return pipeline.Outcome{
				Status:         pipeline.OutcomeSuccess,
				ContextUpdates: map[string]string{"child_key": "child_value"},
			}, nil
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":          "child_pipeline",
		"manager.poll_interval": "1ms",
		"manager.max_cycles":    "100",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected OutcomeSuccess, got %q", outcome.Status)
	}

	// Child context should be merged into outcome.
	if outcome.ContextUpdates["child_key"] != "child_value" {
		t.Errorf("expected child_key=child_value in ContextUpdates, got %v", outcome.ContextUpdates)
	}

	// Parent context should have status keys.
	if v, _ := pctx.Get("stack.child.status"); v != "success" {
		t.Errorf("expected stack.child.status=success, got %q", v)
	}
}

func TestManagerLoopHandler_ChildFails(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "step_handler",
		outcome: pipeline.Outcome{
			Status:         pipeline.OutcomeFail,
			ContextUpdates: map[string]string{"fail_key": "fail_value"},
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":          "child_pipeline",
		"manager.poll_interval": "1ms",
		"manager.max_cycles":    "100",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, _ := h.Execute(context.Background(), node, pctx)
	// The child engine may return both a result (Status=fail) and an error (strict
	// failure edges). Either way the manager should report OutcomeFail.
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "failed" {
		t.Errorf("expected stack.child.status=failed, got %q", v)
	}
}

func TestManagerLoopHandler_MaxCyclesExceeded(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	// Stub that blocks until context is cancelled.
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "step_handler",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			<-ctx.Done()
			return pipeline.Outcome{Status: pipeline.OutcomeFail}, ctx.Err()
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":          "child_pipeline",
		"manager.poll_interval": "1ms",
		"manager.max_cycles":    "3",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err == nil {
		t.Fatal("expected error for max_cycles exceeded")
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "max_cycles_exceeded" {
		t.Errorf("expected stack.child.status=max_cycles_exceeded, got %q", v)
	}
	if v, _ := pctx.Get("stack.child.cycles"); v != "3" {
		t.Errorf("expected stack.child.cycles=3, got %q", v)
	}
}

func TestManagerLoopHandler_CtxCancellation(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "step_handler",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			<-ctx.Done()
			return pipeline.Outcome{Status: pipeline.OutcomeFail}, ctx.Err()
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":          "child_pipeline",
		"manager.poll_interval": "1ms",
		"manager.max_cycles":    "10000",
	}}
	pctx := pipeline.NewPipelineContext()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(5 * time.Millisecond)
		cancel()
	}()

	outcome, err := h.Execute(ctx, node, pctx)
	if err == nil {
		t.Fatal("expected error for context cancellation")
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "cancelled" {
		t.Errorf("expected stack.child.status=cancelled, got %q", v)
	}
}

// TestManagerLoopHandler_HandleChildResult_CancellationPropagates pins the
// cancellation contract on the resultCh-wins branch deterministically, without
// relying on a goroutine-scheduling race.
//
// Background: when the parent ctx is canceled, both `<-ctx.Done()` and
// `<-resultCh` in Execute's poll loop become ready, because the child engine's
// handler returns ctx.Err() which the engine wraps and forwards. Go's select
// is nondeterministic between ready cases, so under load `<-resultCh` can win.
// Before the fix, handleChildResult discarded msg.err on the `result != nil`
// non-success path and returned (OutcomeFail, nil) — silently corrupting
// the audit trail by making a cancellation indistinguishable from a normal
// child failure. The cancellation guard at the top of handleChildResult fixes
// this; this test pins the contract directly by feeding in the synthetic
// engineResultMsg the engine would produce on a cancellation cascade.
func TestManagerLoopHandler_HandleChildResult_CancellationPropagates(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, pipeline.PipelineNoopHandler, nil)
	pctx := pipeline.NewPipelineContext()

	// Simulate parent ctx cancellation — the gating signal that classifies
	// the result as a manager-loop cancellation rather than a normal failure.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Mirror what the child engine emits when its handler returned ctx.Err():
	// a non-nil result with Status=OutcomeFail plus a wrapped context.Canceled
	// error (engine.go's executeNode does `fmt.Errorf("handler error at node %q: %w", ...)`).
	msg := engineResultMsg{
		result: &pipeline.EngineResult{Status: pipeline.OutcomeFail},
		err:    fmt.Errorf("handler error at node %q: %w", "step", context.Canceled),
	}

	outcome, err := h.handleChildResult(ctx, "mgr", msg, 0, pctx)
	if err == nil {
		t.Fatal("expected non-nil error when parent ctx is canceled")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected errors.Is(err, context.Canceled) to be true, got err=%v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "cancelled" {
		t.Errorf("expected stack.child.status=cancelled, got %q", v)
	}
}

// TestManagerLoopHandler_HandleChildResult_DeadlineExceededFromParentCtx pins
// the parent-ctx-deadline case: the manager_loop's own ctx hit its deadline,
// so handleChildResult sees ctx.Err() == context.DeadlineExceeded and must
// classify the result as cancellation. (Note: the gating now reads ctx.Err()
// rather than introspecting msg.err — so msg.err's shape doesn't drive the
// decision, which is the point of the P1 fix.)
func TestManagerLoopHandler_HandleChildResult_DeadlineExceededFromParentCtx(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, pipeline.PipelineNoopHandler, nil)
	pctx := pipeline.NewPipelineContext()

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-1*time.Second))
	defer cancel()

	msg := engineResultMsg{
		result: &pipeline.EngineResult{Status: pipeline.OutcomeFail},
		err:    fmt.Errorf("handler error at node %q: %w", "step", context.DeadlineExceeded),
	}

	outcome, err := h.handleChildResult(ctx, "mgr", msg, 0, pctx)
	if err == nil {
		t.Fatal("expected non-nil error when parent ctx hit its deadline")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected errors.Is(err, context.DeadlineExceeded) to be true, got err=%v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "cancelled" {
		t.Errorf("expected stack.child.status=cancelled, got %q", v)
	}
}

// TestManagerLoopHandler_HandleChildResult_ChildInternalDeadlineNotCancellation
// pins the P1 fix from PR review: a child handler's own context.WithTimeout
// hitting DeadlineExceeded while the manager_loop's ctx is still alive must
// NOT be reclassified as a manager-loop cancellation. The expected behavior
// is "ordinary child failure" — falls through to the result-driven branch,
// returns (OutcomeFail, nil), and conditional failure edges can route on it.
// Regression guard for the over-broad cancellation classification that
// returned a non-nil handler error and short-circuited failure-edge routing
// (Codex P1 review comment 3242442233).
func TestManagerLoopHandler_HandleChildResult_ChildInternalDeadlineNotCancellation(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, pipeline.PipelineNoopHandler, nil)
	pctx := pipeline.NewPipelineContext()

	// Parent ctx is ALIVE. Simulates the child engine surfacing its own
	// internal `context.WithTimeout` firing while the manager loop is fine.
	ctx := context.Background()

	msg := engineResultMsg{
		result: &pipeline.EngineResult{Status: pipeline.OutcomeFail},
		err:    fmt.Errorf("handler error at node %q: %w", "step", context.DeadlineExceeded),
	}

	outcome, err := h.handleChildResult(ctx, "mgr", msg, 0, pctx)
	if err != nil {
		t.Errorf("child-internal DeadlineExceeded with parent ctx alive must NOT return handler error, got %v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail (normal failure-edge routing), got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "failed" {
		t.Errorf("expected stack.child.status=failed (NOT cancelled — parent ctx wasn't canceled), got %q", v)
	}
}

// TestManagerLoopHandler_HandleChildResult_NonCancellationErrPreserved pins
// the other half of the contract: when msg.err is a non-cancellation error
// (e.g. strict-failure-edges informational error) and parent ctx is alive,
// the existing behavior is preserved — the handler returns (OutcomeFail, nil)
// and uses the result's status/context, not the err.
func TestManagerLoopHandler_HandleChildResult_NonCancellationErrPreserved(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, pipeline.PipelineNoopHandler, nil)
	pctx := pipeline.NewPipelineContext()

	ctx := context.Background()

	msg := engineResultMsg{
		result: &pipeline.EngineResult{Status: pipeline.OutcomeFail},
		// Synthetic strict-failure-edges-style error: not wrapped around any
		// context error, no %w on a cancellation sentinel.
		err: fmt.Errorf("node %q failed with no conditional edges to handle failure", "step"),
	}

	outcome, err := h.handleChildResult(ctx, "mgr", msg, 0, pctx)
	if err != nil {
		t.Errorf("expected nil error (informational err discarded for non-cancellation), got %v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "failed" {
		t.Errorf("expected stack.child.status=failed (non-cancellation path), got %q", v)
	}
}

func TestManagerLoopHandler_ChildPanic(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "step_handler",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			panic("test panic in child")
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":          "child_pipeline",
		"manager.poll_interval": "1ms",
		"manager.max_cycles":    "100",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err == nil {
		t.Fatal("expected error from panic in child")
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected OutcomeFail, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "error" {
		t.Errorf("expected stack.child.status=error, got %q", v)
	}
}

func TestManagerLoopHandler_EventsEmitted(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	// Block the child on a channel until the manager has ticked at least
	// one cycle. This replaces a fragile time.Sleep — the manager's
	// EventManagerCycleTick is what the assertion below is looking for,
	// and it is emitted from a goroutine we can synchronise on via the
	// collector.
	releaseChild := make(chan struct{})
	registry.Register(&stubHandler{
		name: "step_handler",
		execFunc: func(ctx context.Context, _ *pipeline.Node, _ *pipeline.PipelineContext) (pipeline.Outcome, error) {
			select {
			case <-releaseChild:
			case <-ctx.Done():
				return pipeline.Outcome{}, ctx.Err()
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})

	collector := &collectingEventHandler{}
	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, collector, nil)

	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":          "child_pipeline",
		"manager.poll_interval": "1ms",
		"manager.max_cycles":    "100",
	}}
	pctx := pipeline.NewPipelineContext()

	// Watch the collector for the first cycle tick, then release the
	// child. Poll on a short interval that's still fast enough to be
	// effectively instantaneous but doesn't race against the test harness.
	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			for _, evt := range collector.Events() {
				if evt.Type == pipeline.EventManagerCycleTick {
					close(releaseChild)
					return
				}
			}
			time.Sleep(500 * time.Microsecond)
		}
		// Safety valve: release anyway so the test fails loudly on the
		// assertion below rather than hanging indefinitely.
		close(releaseChild)
	}()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}

	events := collector.Events()
	if len(events) == 0 {
		t.Fatal("expected at least one event")
	}

	// Upgrade to ordered slice assertion (issue #176.5): the prior boolean
	// flags accepted any interleaving, so a regression firing
	// EventStageCompleted before EventStageStarted or duplicating
	// EventStageStarted would slip past. Collect the relevant event types in
	// order and assert exact position / count invariants:
	//
	//   1. The first relevant event is EventStageStarted (child launch).
	//   2. Exactly one EventStageStarted (no duplicate-launch regression).
	//   3. Exactly one EventStageCompleted (terminal completion event).
	//   4. EventStageCompleted is the LAST relevant event (no tick/started
	//      events after completion).
	//   5. At least one EventManagerCycleTick between started and completed.
	//
	// Filter to the MANAGER node's own events (NodeID = "mgr"). The child
	// engine also emits StageStarted/StageCompleted per inner node and those
	// are scoped through NodeScopedPipelineHandler but still land on the same
	// collector — they'd drown out the manager's own lifecycle.
	var seq []pipeline.PipelineEventType
	for _, evt := range events {
		if evt.NodeID != node.ID {
			continue
		}
		switch evt.Type {
		case pipeline.EventStageStarted,
			pipeline.EventManagerCycleTick,
			pipeline.EventStageCompleted:
			seq = append(seq, evt.Type)
		}
	}
	if len(seq) < 2 {
		t.Fatalf("expected at least started+completed events, got %v", seq)
	}
	if seq[0] != pipeline.EventStageStarted {
		t.Errorf("expected first relevant event to be EventStageStarted, got %q (full seq: %v)", seq[0], seq)
	}
	if seq[len(seq)-1] != pipeline.EventStageCompleted {
		t.Errorf("expected last relevant event to be EventStageCompleted, got %q (full seq: %v)", seq[len(seq)-1], seq)
	}
	// Count occurrences — starting or completing more than once would
	// indicate a handler-level duplication bug.
	var startedCount, completedCount, tickCount int
	for _, typ := range seq {
		switch typ {
		case pipeline.EventStageStarted:
			startedCount++
		case pipeline.EventStageCompleted:
			completedCount++
		case pipeline.EventManagerCycleTick:
			tickCount++
		}
	}
	if startedCount != 1 {
		t.Errorf("EventStageStarted count = %d, want 1 (full seq: %v)", startedCount, seq)
	}
	if completedCount != 1 {
		t.Errorf("EventStageCompleted count = %d, want 1 (full seq: %v)", completedCount, seq)
	}
	if tickCount < 1 {
		t.Errorf("EventManagerCycleTick count = %d, want >= 1 (full seq: %v)", tickCount, seq)
	}
}

func TestManagerLoopHandler_DefaultConfig(t *testing.T) {
	// Verify default parsing when no attrs are specified (except subgraph_ref).
	cfg, err := parseManagerLoopConfig("Supervise", map[string]string{
		"subgraph_ref": "test",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.subgraphRef != "test" {
		t.Errorf("subgraphRef = %q, want %q", cfg.subgraphRef, "test")
	}
	if cfg.pollInterval != 45*time.Second {
		t.Errorf("pollInterval = %v, want 45s", cfg.pollInterval)
	}
	if cfg.maxCycles != 1000 {
		t.Errorf("maxCycles = %d, want 1000", cfg.maxCycles)
	}
}

func TestManagerLoopHandler_CustomConfig(t *testing.T) {
	cfg, err := parseManagerLoopConfig("Supervise", map[string]string{
		"subgraph_ref":            "my_child",
		"manager.poll_interval":   "10s",
		"manager.max_cycles":      "50",
		"manager.stop_condition":  "stack.child.cycles = 5",
		"manager.steer_condition": "stack.child.cycles = 3",
		"manager.steer_context":   "hint=speed_up,priority=high",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.subgraphRef != "my_child" {
		t.Errorf("subgraphRef = %q, want %q", cfg.subgraphRef, "my_child")
	}
	if cfg.pollInterval != 10*time.Second {
		t.Errorf("pollInterval = %v, want 10s", cfg.pollInterval)
	}
	if cfg.maxCycles != 50 {
		t.Errorf("maxCycles = %d, want 50", cfg.maxCycles)
	}
	if cfg.stopCondition != "stack.child.cycles = 5" {
		t.Errorf("stopCondition = %q, want %q", cfg.stopCondition, "stack.child.cycles = 5")
	}
	if cfg.steerExpr != "stack.child.cycles = 3" {
		t.Errorf("steerExpr = %q, want %q", cfg.steerExpr, "stack.child.cycles = 3")
	}
	// Keys are namespaced under "steer." per #177 option B so steered values
	// can never collide with the safe-allowlisted bare ctx keys
	// (`outcome`, `preferred_label`, `human_response`, `interview_answers`)
	// that tool_command variable expansion permits.
	if cfg.steerKeys["steer.hint"] != "speed_up" {
		t.Errorf("steerKeys[steer.hint] = %q, want %q", cfg.steerKeys["steer.hint"], "speed_up")
	}
	if cfg.steerKeys["steer.priority"] != "high" {
		t.Errorf("steerKeys[steer.priority] = %q, want %q", cfg.steerKeys["steer.priority"], "high")
	}
	// The bare-key form must NOT be present — that's the whole point of the
	// namespacing.
	if _, bare := cfg.steerKeys["hint"]; bare {
		t.Error("steerKeys contains bare 'hint' key; want only 'steer.hint' (#177 namespacing)")
	}
}

func TestManagerLoopHandler_StopConditionMet(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	// Stub that blocks until context is cancelled.
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "step_handler",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			<-ctx.Done()
			return pipeline.Outcome{Status: pipeline.OutcomeFail}, ctx.Err()
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	// Stop condition triggers when cycles reaches 3.
	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":           "child_pipeline",
		"manager.poll_interval":  "1ms",
		"manager.max_cycles":     "100",
		"manager.stop_condition": "stack.child.cycles = 3",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Stop condition returns success — intentional early exit.
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected OutcomeSuccess, got %q", outcome.Status)
	}
	if v, _ := pctx.Get("stack.child.status"); v != "stop_condition_met" {
		t.Errorf("expected stack.child.status=stop_condition_met, got %q", v)
	}
	if v, _ := pctx.Get("stack.child.cycles"); v != "3" {
		t.Errorf("expected stack.child.cycles=3, got %q", v)
	}
}

func TestManagerLoopHandler_StopConditionNotMet(t *testing.T) {
	childGraph := buildChildGraph("step_handler")

	// Child completes quickly — stop condition never fires.
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "step_handler",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	// Stop condition would fire at cycles=100, but child finishes first.
	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":           "child_pipeline",
		"manager.poll_interval":  "1ms",
		"manager.max_cycles":     "1000",
		"manager.stop_condition": "stack.child.cycles = 100",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected OutcomeSuccess, got %q", outcome.Status)
	}
	// Child completed normally, not via stop condition.
	if v, _ := pctx.Get("stack.child.status"); v != "success" {
		t.Errorf("expected stack.child.status=success, got %q", v)
	}
}

func TestManagerLoopHandler_SteeringInjection(t *testing.T) {
	// Build a two-step child graph: start → step1 → step2 → exit.
	// step1 blocks so the manager has time to send steering.
	// The engine drains the steering channel between step1 and step2.
	// step2 reads the steered value.
	g := pipeline.NewGraph("child")
	g.AddNode(&pipeline.Node{ID: "start", Shape: "Mdiamond", Attrs: map[string]string{}})
	g.AddNode(&pipeline.Node{ID: "step1", Shape: "box", Attrs: map[string]string{}})
	g.Nodes["step1"].Handler = "step1_handler"
	g.AddNode(&pipeline.Node{ID: "step2", Shape: "box", Attrs: map[string]string{}})
	g.Nodes["step2"].Handler = "step2_handler"
	g.AddNode(&pipeline.Node{ID: "exit", Shape: "Msquare", Attrs: map[string]string{}})
	g.AddEdge(&pipeline.Edge{From: "start", To: "step1"})
	g.AddEdge(&pipeline.Edge{From: "step1", To: "step2"})
	g.AddEdge(&pipeline.Edge{From: "step2", To: "exit"})

	var childSawHint string
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	// step1 blocks on a channel rather than sleeping — the watcher
	// goroutine closes the channel as soon as the manager has injected
	// "hint" into the parent context (which is the observable signal
	// that steering fired). Synchronising on the actual state change
	// makes the test deterministic across slow CI runners.
	releaseStep1 := make(chan struct{})
	registry.Register(&stubHandler{
		name: "step1_handler",
		execFunc: func(ctx context.Context, _ *pipeline.Node, _ *pipeline.PipelineContext) (pipeline.Outcome, error) {
			select {
			case <-releaseStep1:
			case <-ctx.Done():
				return pipeline.Outcome{}, ctx.Err()
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})
	registry.Register(&stubHandler{
		name: "step2_handler",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			// By now the engine has drained the steering channel (between
			// step1 and step2). Steered keys land under the "steer."
			// namespace per #177 option B — never bare — so a future
			// dynamic steer_context can never collide with the safe-
			// allowlisted bare ctx keys (outcome / preferred_label /
			// human_response / interview_answers) that tool_command
			// expansion permits.
			val, _ := pctx.Get("steer.hint")
			childSawHint = val
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})

	// Collect events so the watcher can observe when the manager emitted
	// "steered N keys into child" — the deterministic signal that the
	// steering channel was written to and ready to be drained by the
	// engine between step1 and step2.
	steerCollector := &collectingEventHandler{}
	graphs := map[string]*pipeline.Graph{"child_pipeline": g}
	h := NewManagerLoopHandler(graphs, registry, steerCollector, nil)

	// Steer condition fires at cycles=1, injecting "hint=go_faster".
	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":            "child_pipeline",
		"manager.poll_interval":   "1ms",
		"manager.max_cycles":      "100",
		"manager.steer_condition": "stack.child.cycles = 1",
		"manager.steer_context":   "hint=go_faster",
	}}
	pctx := pipeline.NewPipelineContext()

	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			for _, evt := range steerCollector.Events() {
				if strings.Contains(evt.Message, "steered") {
					close(releaseStep1)
					return
				}
			}
			time.Sleep(500 * time.Microsecond)
		}
		close(releaseStep1) // safety valve
	}()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected OutcomeSuccess, got %q", outcome.Status)
	}

	// step2 should have seen the steered value (drained between step1 and step2).
	if childSawHint != "go_faster" {
		t.Errorf("child saw hint=%q, want %q", childSawHint, "go_faster")
	}
}

func TestParseSteerContext(t *testing.T) {
	tests := []struct {
		input string
		want  map[string]string
	}{
		{"", nil},
		{"key=val", map[string]string{"key": "val"}},
		{"a=1,b=2", map[string]string{"a": "1", "b": "2"}},
		{" a = 1 , b = 2 ", map[string]string{"a": "1", "b": "2"}},
		{"noequals", nil},
	}
	for _, tt := range tests {
		got := parseSteerContext(tt.input)
		if tt.want == nil {
			if got != nil {
				t.Errorf("parseSteerContext(%q) = %v, want nil", tt.input, got)
			}
			continue
		}
		for k, v := range tt.want {
			if got[k] != v {
				t.Errorf("parseSteerContext(%q)[%q] = %q, want %q", tt.input, k, got[k], v)
			}
		}
	}
}

// TestParseSteerContext_PercentDecoding verifies the decoder reverses the
// percent-encoding applied by pipeline.flattenSteerContext (mirroring
// dippin-lang v0.22.0 export.flattenSteerContext). Required for lossless
// DOT → IR → adapter → handler round-trips when keys/values contain the
// three reserved delimiter chars.
func TestParseSteerContext_PercentDecoding(t *testing.T) {
	// Encoded form produced by the adapter for keys/values with reserved chars.
	in := "hint=speed%2Cup,priority=high%3Dcritical,tag=50%25off"
	got := parseSteerContext(in)
	want := map[string]string{
		"hint":     "speed,up",
		"priority": "high=critical",
		"tag":      "50%off",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("parseSteerContext[%q] = %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("parseSteerContext returned %d entries, want %d (%v)", len(got), len(want), got)
	}
}

// TestParseSteerContext_LiteralPercentEncodedSequenceIsPreserved proves the
// decoder does not double-decode a literal `%2C` sequence that the encoder
// wrote as `%252C`. The encoder replaces `%` first (so `%` becomes `%25`,
// and `%2C` becomes `%252C`); the decoder uses strings.NewReplacer with
// non-overlapping left-to-right scanning, so on `%252C` it matches `%25`
// at position 0, emits `%`, advances past the match, and the trailing `2C`
// is copied verbatim — result `%2C`, not `,`.
//
// This is a regression guard against a re-ordering of the decoder replacer
// arguments (a Copilot review raised this as a suspected bug in PR #170
// round-2; the test confirms the current implementation is correct).
func TestParseSteerContext_LiteralPercentEncodedSequenceIsPreserved(t *testing.T) {
	// Note `literal=keep%252Cexact`: the source value was `keep%2Cexact`,
	// encoded to `keep%252Cexact`. The decoder must yield `keep%2Cexact`,
	// NOT `keep,exact`.
	in := "hint=speed%2Cup,priority=high%3Dcritical,tag=50%25off,literal=keep%252Cexact"
	got := parseSteerContext(in)
	want := map[string]string{
		"hint":     "speed,up",
		"priority": "high=critical",
		"tag":      "50%off",
		"literal":  "keep%2Cexact",
	}
	if len(got) != len(want) {
		t.Fatalf("parseSteerContext returned %d entries, want %d (%v)", len(got), len(want), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("parseSteerContext[%q] = %q, want %q", k, got[k], v)
		}
	}
}

// TestParseManagerLoopConfig_UnprefixedAttrs verifies the handler reads the
// unprefixed DOT contract attrs emitted by the v0.22.0 adapter. These are
// the authoritative names; the legacy "manager.*" forms remain for manually
// authored DOT files.
func TestParseManagerLoopConfig_UnprefixedAttrs(t *testing.T) {
	cfg, err := parseManagerLoopConfig("Supervise", map[string]string{
		"subgraph_ref":    "child",
		"poll_interval":   "15s",
		"max_cycles":      "20",
		"stop_condition":  "stack.child.cycles = 9",
		"steer_condition": "stack.child.cycles = 3",
		"steer_context":   "hint=speed%2Cup,priority=high",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.subgraphRef != "child" {
		t.Errorf("subgraphRef = %q, want %q", cfg.subgraphRef, "child")
	}
	if cfg.pollInterval != 15*time.Second {
		t.Errorf("pollInterval = %v, want 15s", cfg.pollInterval)
	}
	if cfg.maxCycles != 20 {
		t.Errorf("maxCycles = %d, want 20", cfg.maxCycles)
	}
	if cfg.stopCondition != "stack.child.cycles = 9" {
		t.Errorf("stopCondition = %q, want %q", cfg.stopCondition, "stack.child.cycles = 9")
	}
	if cfg.steerExpr != "stack.child.cycles = 3" {
		t.Errorf("steerExpr = %q, want %q", cfg.steerExpr, "stack.child.cycles = 3")
	}
	// Namespaced under "steer." per #177 option B (safe-key collision fix).
	if cfg.steerKeys["steer.hint"] != "speed,up" {
		t.Errorf("steerKeys[steer.hint] = %q, want %q (expected percent-decoded)", cfg.steerKeys["steer.hint"], "speed,up")
	}
	if cfg.steerKeys["steer.priority"] != "high" {
		t.Errorf("steerKeys[steer.priority] = %q, want %q", cfg.steerKeys["steer.priority"], "high")
	}
}

// TestParseManagerLoopConfig_PartialSteeringRejected verifies that supplying
// only one half of the steering pair (condition without context, or context
// without condition) is rejected at parse time. A half-configured steering
// mechanism is inert (channel creation in Execute requires both), so silently
// accepting the partial config would violate CLAUDE.md's "never silently
// swallow errors" rule.
func TestParseManagerLoopConfig_PartialSteeringRejected(t *testing.T) {
	t.Run("steer_condition without steer_context", func(t *testing.T) {
		_, err := parseManagerLoopConfig("Supervise", map[string]string{
			"subgraph_ref":    "child",
			"steer_condition": "stack.child.cycles = 3",
		})
		if err == nil {
			t.Fatal("expected error when steer_condition is set without steer_context")
		}
		if !strings.Contains(err.Error(), "steer_condition is set but steer_context is empty") {
			t.Errorf("error = %q, want message about steer_context being empty", err.Error())
		}
	})

	t.Run("steer_context without steer_condition", func(t *testing.T) {
		_, err := parseManagerLoopConfig("Supervise", map[string]string{
			"subgraph_ref":  "child",
			"steer_context": "hint=go_faster",
		})
		if err == nil {
			t.Fatal("expected error when steer_context is set without steer_condition")
		}
		if !strings.Contains(err.Error(), "steer_context is set but steer_condition is empty") {
			t.Errorf("error = %q, want message about steer_condition being empty", err.Error())
		}
	})

	t.Run("malformed steer_context surfaces as invalid, not empty", func(t *testing.T) {
		// A non-empty value with no `=` pairs parses to nil — the prior
		// error message conflated this with "unset". The message must now
		// cite the raw value and call out invalidity.
		_, err := parseManagerLoopConfig("Supervise", map[string]string{
			"subgraph_ref":    "child",
			"steer_condition": "stack.child.cycles = 3",
			"steer_context":   "bad",
		})
		if err == nil {
			t.Fatal("expected error for malformed steer_context")
		}
		if !strings.Contains(err.Error(), "invalid") {
			t.Errorf("error = %q, want message to call out invalid steer_context", err.Error())
		}
		if !strings.Contains(err.Error(), "\"bad\"") {
			t.Errorf("error = %q, want message to include the raw invalid value %q", err.Error(), "bad")
		}
	})

	t.Run("malformed steer_context is rejected even without steer_condition", func(t *testing.T) {
		// Edge case: author sets steer_context with malformed content and
		// no steer_condition. Previously this slipped through both
		// validation branches (neither fires when both sides are empty
		// from the validator's perspective) and the malformed input was
		// silently discarded. The invalid-steer-context check runs
		// independently of steer_condition, so this must now error.
		_, err := parseManagerLoopConfig("Supervise", map[string]string{
			"subgraph_ref":  "child",
			"steer_context": "bad",
		})
		if err == nil {
			t.Fatal("expected error for malformed steer_context even without steer_condition")
		}
		if !strings.Contains(err.Error(), "invalid") {
			t.Errorf("error = %q, want message to call out invalid steer_context", err.Error())
		}
		if !strings.Contains(err.Error(), "\"bad\"") {
			t.Errorf("error = %q, want message to include the raw invalid value %q", err.Error(), "bad")
		}
	})
}

// TestParseManagerLoopConfig_UnprefixedWinsOverPrefixed verifies that when an
// attr is present in both the unprefixed (v0.22.0+) and legacy "manager.*"
// forms, the unprefixed value is used. This matters for migrated pipelines
// that may carry leftover "manager.*" attrs — the new contract takes priority.
func TestParseManagerLoopConfig_UnprefixedWinsOverPrefixed(t *testing.T) {
	cfg, err := parseManagerLoopConfig("Supervise", map[string]string{
		"subgraph_ref":          "child",
		"poll_interval":         "5s",
		"manager.poll_interval": "99s",
		"max_cycles":            "3",
		"manager.max_cycles":    "999",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.pollInterval != 5*time.Second {
		t.Errorf("pollInterval = %v, want 5s (unprefixed must win)", cfg.pollInterval)
	}
	if cfg.maxCycles != 3 {
		t.Errorf("maxCycles = %d, want 3 (unprefixed must win)", cfg.maxCycles)
	}
}

// TestManagerAttr_EmptyStringPrecedence pins the comma-ok behavior of
// managerAttr: an explicit empty string on the unprefixed key must win over
// a non-empty legacy `manager.*` value. This was the issue #173 footgun —
// the prior zero-value check silently fell through to the legacy prefix,
// letting authors "accidentally" resurrect legacy values they thought they
// had cleared.
func TestManagerAttr_EmptyStringPrecedence(t *testing.T) {
	t.Run("explicit empty unprefixed beats non-empty legacy", func(t *testing.T) {
		attrs := map[string]string{
			"poll_interval":         "",
			"manager.poll_interval": "60s",
		}
		if got := managerAttr(attrs, "poll_interval"); got != "" {
			t.Errorf("managerAttr = %q, want %q (explicit empty must win over legacy)", got, "")
		}
	})

	t.Run("missing entirely returns empty", func(t *testing.T) {
		attrs := map[string]string{
			"subgraph_ref": "child",
		}
		if got := managerAttr(attrs, "poll_interval"); got != "" {
			t.Errorf("managerAttr = %q, want %q (missing key)", got, "")
		}
	})

	t.Run("only legacy present is returned", func(t *testing.T) {
		attrs := map[string]string{
			"manager.poll_interval": "60s",
		}
		if got := managerAttr(attrs, "poll_interval"); got != "60s" {
			t.Errorf("managerAttr = %q, want %q (legacy fallback)", got, "60s")
		}
	})

	t.Run("non-empty unprefixed wins over legacy", func(t *testing.T) {
		attrs := map[string]string{
			"poll_interval":         "5s",
			"manager.poll_interval": "60s",
		}
		if got := managerAttr(attrs, "poll_interval"); got != "5s" {
			t.Errorf("managerAttr = %q, want %q (unprefixed wins)", got, "5s")
		}
	})
}

// buildManagerLoopParentGraph constructs a parent graph containing a
// house-shape node that references a child subgraph. Used by the #188
// budget-bypass regression suite to exercise the full parent-engine →
// ChildRunContextFromContext → manager_loop handler → child engine path.
func buildManagerLoopParentGraph() *pipeline.Graph {
	g := pipeline.NewGraph("parent")
	g.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond"})
	g.AddNode(&pipeline.Node{ID: "mgr", Shape: "house", Attrs: map[string]string{
		"subgraph_ref":  "child",
		"poll_interval": "1ms",
		"max_cycles":    "1000",
	}})
	g.AddNode(&pipeline.Node{ID: "follow", Shape: "box", Attrs: map[string]string{}})
	g.AddNode(&pipeline.Node{ID: "e", Shape: "Msquare"})
	g.AddEdge(&pipeline.Edge{From: "s", To: "mgr"})
	g.AddEdge(&pipeline.Edge{From: "mgr", To: "follow"})
	g.AddEdge(&pipeline.Edge{From: "follow", To: "e"})
	g.Nodes["mgr"].Handler = "stack.manager_loop"
	g.Nodes["follow"].Handler = "codergen"
	return g
}

// TestManagerLoop_BudgetBypass_Fix_UsageRollup pins that a codergen node
// nested under a stack.manager_loop supervisor contributes its Stats to
// the parent's EngineResult.Usage.ProviderTotals. Pre-fix, the child
// engine's trace ran in isolation and its usage never reached the parent.
func TestManagerLoop_BudgetBypass_Fix_UsageRollup(t *testing.T) {
	const childTokens = 500
	const childCost = 0.05

	childGraph := buildChildGraph("codergen")

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "codergen",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			if node.ID == "step" {
				return pipeline.Outcome{
					Status: pipeline.OutcomeSuccess,
					Stats: &pipeline.SessionStats{
						InputTokens:  childTokens / 2,
						OutputTokens: childTokens / 2,
						TotalTokens:  childTokens,
						CostUSD:      childCost,
						Provider:     "anthropic",
					},
				}, nil
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})
	graphs := map[string]*pipeline.Graph{"child": childGraph}
	registry.Register(NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil))

	g := buildManagerLoopParentGraph()
	engine := pipeline.NewEngine(g, registry)
	result, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("engine run failed: %v", err)
	}
	if result.Usage == nil {
		t.Fatal("result.Usage is nil; want child spend rolled up")
	}
	if result.Usage.TotalTokens != childTokens {
		t.Errorf("TotalTokens = %d, want %d (child spend must fold into parent)", result.Usage.TotalTokens, childTokens)
	}
	got := result.Usage.ProviderTotals["anthropic"]
	if got.TotalTokens != childTokens {
		t.Errorf("ProviderTotals[anthropic].TotalTokens = %d, want %d", got.TotalTokens, childTokens)
	}
	if got.CostUSD != childCost {
		t.Errorf("ProviderTotals[anthropic].CostUSD = %f, want %f", got.CostUSD, childCost)
	}
	if _, hasUnknown := result.Usage.ProviderTotals["unknown"]; hasUnknown {
		t.Errorf("ProviderTotals contains \"unknown\"; child Stats.Provider should carry through")
	}
}

// TestManagerLoop_BudgetBypass_Fix_ParentGuardHaltsAfterOverspend pins that
// a manager_loop supervisor that overspends the parent's budget causes the
// parent's between-node check to halt the run before the following node
// runs. Pre-fix the parent guard never saw the child's spend at all.
func TestManagerLoop_BudgetBypass_Fix_ParentGuardHaltsAfterOverspend(t *testing.T) {
	childGraph := buildChildGraph("codergen")

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "codergen",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			if node.ID == "step" {
				return pipeline.Outcome{Status: pipeline.OutcomeSuccess, Stats: &pipeline.SessionStats{
					TotalTokens: 10_000,
					Provider:    "anthropic",
				}}, nil
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})
	graphs := map[string]*pipeline.Graph{"child": childGraph}
	registry.Register(NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil))

	g := buildManagerLoopParentGraph()
	guard := pipeline.NewBudgetGuard(pipeline.BudgetLimits{MaxTotalTokens: 100})
	engine := pipeline.NewEngine(g, registry, pipeline.WithBudgetGuard(guard))
	result, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("engine run failed: %v", err)
	}
	if result.Status != pipeline.OutcomeBudgetExceeded {
		t.Fatalf("Status = %q, want %q (parent should halt after manager_loop overspends)", result.Status, pipeline.OutcomeBudgetExceeded)
	}
	if len(result.BudgetLimitsHit) == 0 {
		t.Error("BudgetLimitsHit is empty; want tokens breach recorded")
	}
	for _, id := range result.CompletedNodes {
		if id == "follow" {
			t.Error("completed node 'follow' after manager_loop budget overspend; parent guard did not halt")
		}
	}
}

// TestManagerLoop_BudgetBypass_Fix_ChildGuardHaltsMidLoop pins the mid-loop
// enforcement path: parent consumes 50 in parent_pre, manager_loop child
// consumes 60 (combined 110 > 100), child's guard halts the child engine
// mid-run with OutcomeBudgetExceeded. Manager_loop maps that to parent
// OutcomeSuccess + ChildUsage so the parent's own check fires with the
// correct OutcomeBudgetExceeded status — same mapping as SubgraphHandler
// in #187.
func TestManagerLoop_BudgetBypass_Fix_ChildGuardHaltsMidLoop(t *testing.T) {
	childGraph := buildChildGraph("codergen")

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "codergen",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			switch node.ID {
			case "parent_pre":
				return pipeline.Outcome{Status: pipeline.OutcomeSuccess, Stats: &pipeline.SessionStats{TotalTokens: 50, Provider: "anthropic"}}, nil
			case "step":
				return pipeline.Outcome{Status: pipeline.OutcomeSuccess, Stats: &pipeline.SessionStats{TotalTokens: 60, Provider: "anthropic"}}, nil
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})
	graphs := map[string]*pipeline.Graph{"child": childGraph}
	registry.Register(NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil))

	// Parent: start -> parent_pre -> mgr -> exit.
	g := pipeline.NewGraph("parent")
	g.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond"})
	g.AddNode(&pipeline.Node{ID: "parent_pre", Shape: "box"})
	g.AddNode(&pipeline.Node{ID: "mgr", Shape: "house", Attrs: map[string]string{
		"subgraph_ref":  "child",
		"poll_interval": "1ms",
		"max_cycles":    "1000",
	}})
	g.AddNode(&pipeline.Node{ID: "e", Shape: "Msquare"})
	g.AddEdge(&pipeline.Edge{From: "s", To: "parent_pre"})
	g.AddEdge(&pipeline.Edge{From: "parent_pre", To: "mgr"})
	g.AddEdge(&pipeline.Edge{From: "mgr", To: "e"})
	g.Nodes["parent_pre"].Handler = "codergen"
	g.Nodes["mgr"].Handler = "stack.manager_loop"

	guard := pipeline.NewBudgetGuard(pipeline.BudgetLimits{MaxTotalTokens: 100})
	engine := pipeline.NewEngine(g, registry, pipeline.WithBudgetGuard(guard))
	result, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("engine run failed: %v", err)
	}
	if result.Status != pipeline.OutcomeBudgetExceeded {
		t.Fatalf("Status = %q, want %q (child guard should halt on combined 50+60=110)", result.Status, pipeline.OutcomeBudgetExceeded)
	}
	if result.Usage == nil {
		t.Fatal("result.Usage is nil")
	}
	// Parent_pre (1 session) + child step (1 session) = 2.
	if result.Usage.SessionCount != 2 {
		t.Errorf("Usage.SessionCount = %d, want 2 (parent_pre + one child session)", result.Usage.SessionCount)
	}
}

// TestNamespaceSteerKeys_* pin the #177 option B fix: steer_context keys
// MUST land under the "steer." namespace before they reach the child
// engine's PipelineContext. Without this, a future feature that lets
// steer_context values come from LLM output could collide with the four
// safe-allowlisted bare ctx keys (outcome, preferred_label,
// human_response, interview_answers) that tool_command variable
// expansion permits — letting attacker-controlled values reach shell
// commands.

func TestNamespaceSteerKeys_PrefixesBareKeys(t *testing.T) {
	bare := map[string]string{
		"outcome":        "fail",     // collides with safe-key allowlist!
		"hint":           "speed_up", // benign author key
		"human_response": "all yes",  // also collides
	}
	got, err := namespaceSteerKeys(bare)
	if err != nil {
		t.Fatalf("namespaceSteerKeys: %v", err)
	}
	want := map[string]string{
		"steer.outcome":        "fail",
		"steer.hint":           "speed_up",
		"steer.human_response": "all yes",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("namespaceSteerKeys[%q] = %q, want %q", k, got[k], v)
		}
	}
	// The bare-key forms must NOT be present — that's the security gate.
	for k := range bare {
		if _, ok := got[k]; ok {
			t.Errorf("namespaceSteerKeys leaked bare key %q (would collide with safe-key allowlist)", k)
		}
	}
}

func TestNamespaceSteerKeys_Idempotent(t *testing.T) {
	already := map[string]string{
		"steer.hint": "speed_up",
	}
	got, err := namespaceSteerKeys(already)
	if err != nil {
		t.Fatalf("namespaceSteerKeys: %v", err)
	}
	if got["steer.hint"] != "speed_up" {
		t.Errorf("namespaceSteerKeys re-prefixed an already-namespaced key; got=%v", got)
	}
	// No "steer.steer.hint" double-prefix.
	if _, dbl := got["steer.steer.hint"]; dbl {
		t.Error("namespaceSteerKeys produced double-prefixed key 'steer.steer.hint'")
	}
}

func TestNamespaceSteerKeys_NilEmpty(t *testing.T) {
	got, err := namespaceSteerKeys(nil)
	if err != nil {
		t.Errorf("namespaceSteerKeys(nil) error = %v", err)
	}
	if got != nil {
		t.Errorf("namespaceSteerKeys(nil) = %v, want nil", got)
	}
	got, err = namespaceSteerKeys(map[string]string{})
	if err != nil {
		t.Errorf("namespaceSteerKeys({}) error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("namespaceSteerKeys({}) = %v, want empty", got)
	}
}

// TestNamespaceSteerKeys_RejectsAmbiguousCollision pins the deterministic-
// failure contract: when the input contains both a bare key and the same
// key already namespaced (e.g., "hint" + "steer.hint"), Go map iteration
// order would otherwise pick a nondeterministic winner. Returning
// ErrAmbiguousSteerKey forces the author to disambiguate up front rather
// than letting two runs of the same .dip silently inject different
// values.
func TestNamespaceSteerKeys_RejectsAmbiguousCollision(t *testing.T) {
	conflict := map[string]string{
		"hint":       "from_bare",
		"steer.hint": "from_namespaced",
	}
	got, err := namespaceSteerKeys(conflict)
	if err == nil {
		t.Fatalf("expected ErrAmbiguousSteerKey, got nil and result=%v", got)
	}
	if !errors.Is(err, ErrAmbiguousSteerKey) {
		t.Errorf("error = %v, want ErrAmbiguousSteerKey", err)
	}
	if got != nil {
		t.Errorf("got = %v, want nil on error", got)
	}
}

// TestParseManagerLoopConfig_SteerKeysCannotCollideWithSafeAllowlist is the
// end-to-end pin for #177: an author-written steer_context attempting to
// inject a value under one of the four safe-allowlisted ctx keys
// (outcome / preferred_label / human_response / interview_answers) lands
// in the namespaced form, never bare. A downstream tool_command using
// `${ctx.outcome}` reads the legitimate node-level outcome, not the
// steered value — closing the bypass that #177 was filed to prevent.
func TestParseManagerLoopConfig_SteerKeysCannotCollideWithSafeAllowlist(t *testing.T) {
	attrs := map[string]string{
		"subgraph_ref":    "child",
		"steer_condition": "stack.child.cycles = 1",
		// All four safe-allowlist keys exercised end-to-end so the
		// regression covers the full attack surface, not just three of
		// them. Adding a key here also asserts it lands in the steer.*
		// namespace below.
		"steer_context": "outcome=fail,human_response=approved,preferred_label=Yes,interview_answers=q1=A;q2=B",
	}
	cfg, err := parseManagerLoopConfig("mgr", attrs)
	if err != nil {
		t.Fatalf("parseManagerLoopConfig: %v", err)
	}
	for _, safe := range []string{"outcome", "human_response", "preferred_label", "interview_answers"} {
		if _, leaked := cfg.steerKeys[safe]; leaked {
			t.Errorf("cfg.steerKeys[%q] was set to a bare safe-allowlist key — this is the #177 bypass we're trying to close", safe)
		}
	}
	if cfg.steerKeys["steer.outcome"] != "fail" {
		t.Errorf("cfg.steerKeys[steer.outcome] = %q, want %q", cfg.steerKeys["steer.outcome"], "fail")
	}
	if cfg.steerKeys["steer.human_response"] != "approved" {
		t.Errorf("cfg.steerKeys[steer.human_response] = %q, want %q", cfg.steerKeys["steer.human_response"], "approved")
	}
	if cfg.steerKeys["steer.preferred_label"] != "Yes" {
		t.Errorf("cfg.steerKeys[steer.preferred_label] = %q", cfg.steerKeys["steer.preferred_label"])
	}
	if got := cfg.steerKeys["steer.interview_answers"]; got == "" {
		t.Errorf("cfg.steerKeys[steer.interview_answers] is empty; want a populated value")
	}
}

// TestManagerLoop_ChildOverridePropagates pins the propagation contract:
// when a manager_loop child terminates with Status=OutcomeValidationOverridden,
// the manager_loop handler returns Outcome.Status=OutcomeSuccess for parent
// routing (audit-only signal — the override does not redirect parent edges),
// populates Outcome.ChildOverride with the child's ValidationOverrides each
// prepended with the manager_loop node's ID, and sets
// stack.child.exit_status=validation_overridden in parent context so operator
// introspection sees the underlying child terminal status.
//
// Mirrors TestSubgraph_ChildOverridePropagates in pipeline/subgraph_test.go
// for the manager_loop handler.
func TestManagerLoop_ChildOverridePropagates(t *testing.T) {
	// Child graph: Start -> Gate (wait.human, override edge) -> End.
	// The HumanHandler stub returns Actor=human and PreferredLabel=accept,
	// so the child engine takes the override edge and terminates with
	// Status=OutcomeValidationOverridden via the terminal-status rule.
	childGraph := pipeline.NewGraph("child_pipeline")
	childGraph.AddNode(&pipeline.Node{ID: "Start", Shape: "Mdiamond", Label: "Start"})
	childGraph.AddNode(&pipeline.Node{ID: "Gate", Shape: "hexagon", Label: "Gate", Attrs: map[string]string{"label": "Accept?"}})
	childGraph.AddNode(&pipeline.Node{ID: "End", Shape: "Msquare", Label: "End"})
	childGraph.AddEdge(&pipeline.Edge{From: "Start", To: "Gate"})
	childGraph.AddEdge(&pipeline.Edge{From: "Gate", To: "End", Label: "accept", Override: true})

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	// Stub wait.human that simulates a human selecting the override-labeled edge.
	registry.Register(&stubHandler{
		name: "wait.human",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			return pipeline.Outcome{
				Status:         pipeline.OutcomeSuccess,
				PreferredLabel: "accept",
				OverrideActor:  pipeline.ActorHuman,
			}, nil
		},
	})

	graphs := map[string]*pipeline.Graph{"child_pipeline": childGraph}
	h := NewManagerLoopHandler(graphs, registry, pipeline.PipelineNoopHandler, nil)

	node := &pipeline.Node{ID: "mgr", Handler: "stack.manager_loop", Attrs: map[string]string{
		"subgraph_ref":          "child_pipeline",
		"manager.poll_interval": "1ms",
		"manager.max_cycles":    "100",
	}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Parent routing: success (audit-only override signal — see #271 spec).
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("Status = %q, want %q", outcome.Status, pipeline.OutcomeSuccess)
	}
	// ChildOverride must carry exactly one entry with the manager_loop node
	// ID prepended to SubgraphPath. The leaf gate stays on GateNodeID.
	if len(outcome.ChildOverride) != 1 {
		t.Fatalf("ChildOverride length = %d, want 1: %+v", len(outcome.ChildOverride), outcome.ChildOverride)
	}
	got := outcome.ChildOverride[0]
	if got.GateNodeID != "Gate" {
		t.Errorf("GateNodeID = %q, want Gate", got.GateNodeID)
	}
	if got.Label != "accept" {
		t.Errorf("Label = %q, want accept", got.Label)
	}
	if got.Actor != pipeline.ActorHuman {
		t.Errorf("Actor = %q, want %q", got.Actor, pipeline.ActorHuman)
	}
	if len(got.SubgraphPath) != 1 || got.SubgraphPath[0] != "mgr" {
		t.Errorf("SubgraphPath = %v, want [mgr]", got.SubgraphPath)
	}
	// Parent context records the child's true terminal status so operator
	// introspection sees what really happened (mirrors budget exit-status
	// recording at handleChildResult line ~695).
	if v, _ := pctx.Get("stack.child.exit_status"); v != string(pipeline.OutcomeValidationOverridden) {
		t.Errorf("stack.child.exit_status = %q, want %q", v, pipeline.OutcomeValidationOverridden)
	}
}

// A child that pauses (billing) must pause the parent, not read as a child
// failure the parent routes on.
func TestManagerLoop_ChildPausePropagates(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, pipeline.PipelineNoopHandler, nil)
	pctx := pipeline.NewPipelineContext()
	pe := pipeline.NewPauseError(pipeline.OutcomePausedBilling, errors.New("credit balance is too low"))
	usage := &pipeline.UsageSummary{TotalTokens: 42, TotalCostUSD: 0.5}
	msg := engineResultMsg{
		result: &pipeline.EngineResult{Status: pipeline.OutcomePausedBilling, Usage: usage},
		err:    pe,
	}
	out, err := h.handleChildResult(context.Background(), "mgr", msg, 0, pctx)
	if out.ChildUsage != usage {
		t.Errorf("ChildUsage = %+v, want the child's spend before the pause", out.ChildUsage)
	}
	var got *pipeline.PauseError
	if !errors.As(err, &got) {
		t.Fatalf("err = %v, want a *PauseError", err)
	}
	if got.Status != pipeline.OutcomePausedBilling {
		t.Errorf("pause status = %q", got.Status)
	}
}

// A child that pauses just as the loop aborts (max_cycles, invalid or met
// stop condition) still pauses the parent: the abort must not swallow it.
func TestManagerLoop_AbortKeepsChildPause(t *testing.T) {
	h := NewManagerLoopHandler(nil, nil, pipeline.PipelineNoopHandler, nil)
	resultCh := make(chan engineResultMsg, 1)
	resultCh <- engineResultMsg{
		result: &pipeline.EngineResult{Status: pipeline.OutcomePausedBilling},
		err:    pipeline.NewPauseError(pipeline.OutcomePausedBilling, errors.New("credit balance is too low")),
	}
	_, err := h.abortLoop(func() {}, resultCh, pipeline.NewPipelineContext(), "mgr", "max_cycles_exceeded", "max cycles", errors.New("max cycles"))
	var pe *pipeline.PauseError
	if !errors.As(err, &pe) {
		t.Fatalf("abort with a paused child: err = %v, want the child's PauseError", err)
	}
}

// managerLoopNode builds a manager_loop node pointing at the given child ref.
func managerLoopNode(id, ref string, extra map[string]string) *pipeline.Node {
	attrs := map[string]string{
		"subgraph_ref":  ref,
		"poll_interval": "1ms",
		"max_cycles":    "100",
	}
	for k, v := range extra {
		attrs[k] = v
	}
	return &pipeline.Node{ID: id, Handler: "stack.manager_loop", Shape: "house", Attrs: attrs}
}

// TestManagerLoop_InheritsParentRunIdentity mirrors TestSubgraph_InheritsParentRunIdentity
// (#657): a node inside a manager_loop child must observe the parent run's
// InternalKeyRunID and InternalKeyArtifactDir. Before #820 the manager_loop
// child engine minted a fresh run id and left the artifact dir unset, so its
// capture sidecars and tool TRACKER_RUN_DIR diverged from the parent run.
func TestManagerLoop_InheritsParentRunIdentity(t *testing.T) {
	childGraph := buildChildGraph("child_probe")

	var parentRunID, parentArtifactDir string
	var childRunID, childArtifactDir string

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{name: "parent_probe", execFunc: func(_ context.Context, _ *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
		parentRunID, _ = pctx.GetInternal(pipeline.InternalKeyRunID)
		parentArtifactDir, _ = pctx.GetInternal(pipeline.InternalKeyArtifactDir)
		return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
	}})
	registry.Register(&stubHandler{name: "child_probe", execFunc: func(_ context.Context, _ *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
		childRunID, _ = pctx.GetInternal(pipeline.InternalKeyRunID)
		childArtifactDir, _ = pctx.GetInternal(pipeline.InternalKeyArtifactDir)
		return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
	}})
	mgr := NewManagerLoopHandler(map[string]*pipeline.Graph{"child": childGraph}, registry, pipeline.PipelineNoopHandler, nil)
	registry.Register(mgr)

	parent := pipeline.NewGraph("parent")
	parent.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	parent.AddNode(&pipeline.Node{ID: "parent_probe", Shape: "box", Label: "ParentProbe"})
	parent.Nodes["parent_probe"].Handler = "parent_probe" // set after AddNode so shape resolution does not override it
	parent.AddNode(managerLoopNode("mgr", "child", nil))
	parent.AddNode(&pipeline.Node{ID: "end", Shape: "Msquare", Label: "End"})
	parent.AddEdge(&pipeline.Edge{From: "s", To: "parent_probe"})
	parent.AddEdge(&pipeline.Edge{From: "parent_probe", To: "mgr"})
	parent.AddEdge(&pipeline.Edge{From: "mgr", To: "end"})

	if _, err := pipeline.NewEngine(parent, registry, pipeline.WithArtifactDir(t.TempDir())).Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if parentArtifactDir == "" || parentRunID == "" {
		t.Fatalf("parent identity not captured: runID=%q artifactDir=%q", parentRunID, parentArtifactDir)
	}
	if childArtifactDir != parentArtifactDir {
		t.Errorf("manager_loop child InternalKeyArtifactDir = %q, want the parent's %q — child capture / TRACKER_RUN_DIR diverges from the parent run (#820)", childArtifactDir, parentArtifactDir)
	}
	if childRunID != parentRunID {
		t.Errorf("manager_loop child InternalKeyRunID = %q, want the parent's %q — child events attribute to a divergent run id (#820)", childRunID, parentRunID)
	}
}

// TestManagerLoop_ChildEventsCarryParentRunID mirrors the #718 subgraph event
// guard for manager_loop children (#820): every event emitted from inside the
// child engine (node IDs prefixed "<mgr>/") must carry the parent run's id.
func TestManagerLoop_ChildEventsCarryParentRunID(t *testing.T) {
	childGraph := buildChildGraph("step_handler")
	events := &collectingEventHandler{}

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{name: "step_handler", execFunc: func(_ context.Context, _ *pipeline.Node, _ *pipeline.PipelineContext) (pipeline.Outcome, error) {
		return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
	}})
	mgr := NewManagerLoopHandler(map[string]*pipeline.Graph{"child": childGraph}, registry, events, nil)
	registry.Register(mgr)

	parent := pipeline.NewGraph("parent")
	parent.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	parent.AddNode(managerLoopNode("mgr", "child", nil))
	parent.AddNode(&pipeline.Node{ID: "end", Shape: "Msquare", Label: "End"})
	parent.AddEdge(&pipeline.Edge{From: "s", To: "mgr"})
	parent.AddEdge(&pipeline.Edge{From: "mgr", To: "end"})

	res, err := pipeline.NewEngine(parent, registry, pipeline.WithArtifactDir(t.TempDir()), pipeline.WithPipelineEventHandler(events)).Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.RunID == "" {
		t.Fatal("parent run id is empty")
	}
	childEvents := 0
	for _, evt := range events.Events() {
		if strings.HasPrefix(evt.NodeID, "mgr/") {
			childEvents++
			if evt.RunID != res.RunID {
				t.Errorf("manager_loop child event %s (%s) carries run_id %q, want parent's %q (#820)", evt.Type, evt.NodeID, evt.RunID, res.RunID)
			}
		} else if evt.RunID != "" && evt.RunID != res.RunID {
			t.Errorf("parent event %s (%s) carries run_id %q, want parent's %q", evt.Type, evt.NodeID, evt.RunID, res.RunID)
		}
	}
	if childEvents == 0 {
		t.Fatal("no manager_loop child events observed; the child action surface was not exercised")
	}
}

// TestManagerLoop_InheritsParentBranchScope mirrors the #734 subgraph guard:
// when the manager_loop node carries a parallel branch scope on its context,
// the child engine must observe the same branch (ScopePath + BranchIndex).
func TestManagerLoop_InheritsParentBranchScope(t *testing.T) {
	childGraph := buildChildGraph("branch_probe")

	var childBranch string
	var childIdx int
	var childOK bool
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{name: "branch_probe", execFunc: func(_ context.Context, _ *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
		childBranch, childIdx, childOK = pipeline.BranchScope(pctx)
		return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
	}})
	h := NewManagerLoopHandler(map[string]*pipeline.Graph{"child": childGraph}, registry, pipeline.PipelineNoopHandler, nil)

	pctx := pipeline.NewPipelineContext()
	pctx.SetInternal(pipeline.InternalKeyRunID, "run-branch")
	pctx.SetInternal(pipeline.InternalKeyBranchScope, "BR")
	pctx.SetInternal(pipeline.InternalKeyBranchIndex, "3")

	outcome, err := h.Execute(context.Background(), managerLoopNode("mgr", "child", nil), pctx)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", outcome.Status)
	}
	if !childOK || childBranch != "BR" || childIdx != 3 {
		t.Fatalf("manager_loop child BranchScope = (%q,%d,%v), want (BR,3,true) — branch scope not propagated across the manager_loop boundary (#734/#820)", childBranch, childIdx, childOK)
	}
}

// TestManagerLoop_ChildUsesNodeWorkingDir pins #814/#820: the child registry is
// scoped to the manager_loop node's working_dir (not "") and to the node ID.
func TestManagerLoop_ChildUsesNodeWorkingDir(t *testing.T) {
	childGraph := buildChildGraph("step_handler")
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{name: "step_handler", execFunc: func(_ context.Context, _ *pipeline.Node, _ *pipeline.PipelineContext) (pipeline.Outcome, error) {
		return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
	}})

	var gotGraph *pipeline.Graph
	var gotNodeID, gotWorkDir string
	factory := func(g *pipeline.Graph, nodeID, workingDir string) *pipeline.HandlerRegistry {
		gotGraph, gotNodeID, gotWorkDir = g, nodeID, workingDir
		return registry
	}
	h := NewManagerLoopHandler(map[string]*pipeline.Graph{"child": childGraph}, nil, pipeline.PipelineNoopHandler, factory)

	outcome, err := h.Execute(context.Background(), managerLoopNode("mgr", "child", map[string]string{"working_dir": "wt/slot-a"}), pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", outcome.Status)
	}
	if gotWorkDir != "wt/slot-a" {
		t.Errorf("registryFactory working_dir = %q, want %q (#814/#820)", gotWorkDir, "wt/slot-a")
	}
	if gotNodeID != "mgr" {
		t.Errorf("registryFactory parentNodeID = %q, want mgr", gotNodeID)
	}
	if gotGraph == nil || gotGraph.Name != "child" {
		t.Errorf("registryFactory graph = %v, want the prepared child graph", gotGraph)
	}
}

// TestManagerLoop_UnsafeWorkingDirRejected pins that manager_loop applies the
// same working_dir attribute rules as a subgraph node (#814).
func TestManagerLoop_UnsafeWorkingDirRejected(t *testing.T) {
	childGraph := buildChildGraph("step_handler")
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{name: "step_handler", execFunc: func(_ context.Context, _ *pipeline.Node, _ *pipeline.PipelineContext) (pipeline.Outcome, error) {
		return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
	}})
	h := NewManagerLoopHandler(map[string]*pipeline.Graph{"child": childGraph}, registry, pipeline.PipelineNoopHandler, nil)

	for _, wd := range []string{"../escape", "wt/$(id)"} {
		outcome, err := h.Execute(context.Background(), managerLoopNode("mgr", "child", map[string]string{"working_dir": wd}), pipeline.NewPipelineContext())
		if err == nil {
			t.Fatalf("working_dir %q accepted, want rejection", wd)
		}
		if outcome.Status != pipeline.OutcomeFail {
			t.Errorf("working_dir %q: status = %q, want fail", wd, outcome.Status)
		}
	}
}

// TestManagerLoop_ChildBindsDeclaredInputs pins #556/#820: a manager_loop call
// site's subgraph_params bind the child's declared inputs.* namespace, and a
// missing required input fails closed.
func TestManagerLoop_ChildBindsDeclaredInputs(t *testing.T) {
	childGraph := buildChildGraph("input_probe")
	childGraph.Inputs = []pipeline.InputSpec{{Name: "topic", Kind: pipeline.InputText, Required: true}}

	var seen string
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{name: "input_probe", execFunc: func(_ context.Context, _ *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
		seen, _ = pctx.Get("inputs.topic")
		return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
	}})
	h := NewManagerLoopHandler(map[string]*pipeline.Graph{"child": childGraph}, registry, pipeline.PipelineNoopHandler, nil)

	outcome, err := h.Execute(context.Background(), managerLoopNode("mgr", "child", map[string]string{"subgraph_params": "topic=migrations"}), pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", outcome.Status)
	}
	if seen != "migrations" {
		t.Errorf("child inputs.topic = %q, want migrations (#556/#820)", seen)
	}

	outcome, err = h.Execute(context.Background(), managerLoopNode("mgr", "child", nil), pipeline.NewPipelineContext())
	if err == nil {
		t.Fatal("missing required child input accepted, want fail-closed rejection")
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("status = %q, want fail", outcome.Status)
	}
}

// TestManagerLoop_ChildGraphFinalized pins #621/#820: the manager_loop child
// engine runs the same finalized topology as a subgraph, so a structurally
// invalid child graph fails closed instead of running.
func TestManagerLoop_ChildGraphFinalized(t *testing.T) {
	child := pipeline.NewGraph("child")
	child.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond", Label: "S"})
	child.AddNode(&pipeline.Node{ID: "e", Shape: "Msquare", Label: "E"})
	child.AddEdge(&pipeline.Edge{From: "s", To: "e"})
	child.AddNode(&pipeline.Node{ID: "orphan", Shape: "box", Label: "Orphan"})
	child.AddEdge(&pipeline.Edge{From: "orphan", To: "ghost"})

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	h := NewManagerLoopHandler(map[string]*pipeline.Graph{"child": child}, registry, pipeline.PipelineNoopHandler, nil)

	outcome, err := h.Execute(context.Background(), managerLoopNode("mgr", "child", nil), pipeline.NewPipelineContext())
	if err == nil {
		t.Fatal("manager_loop ran a non-execution-ready child graph; PrepareForExecution was not applied (#820)")
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("status = %q, want fail", outcome.Status)
	}
	if !strings.Contains(err.Error(), "execution-ready") && !strings.Contains(err.Error(), "ghost") {
		t.Errorf("error = %v, want the child-graph finalization failure", err)
	}
}

// TestManagerLoop_ChildToolRunsInNodeWorkingDir is the #814 end-to-end guard
// for manager_loop: a child tool node with no working_dir of its own writes
// under the manager_loop node's working_dir, not the parent run workdir.
func TestManagerLoop_ChildToolRunsInNodeWorkingDir(t *testing.T) {
	requireSh(t)
	parentWork := t.TempDir()
	slotDir := filepath.Join(parentWork, "wt", "slot-a")
	if err := os.MkdirAll(slotDir, 0o755); err != nil {
		t.Fatal(err)
	}

	child := toolWriteChildGraph("manager-marker")
	parent := pipeline.NewGraph("parent")
	parent.AddNode(managerLoopNode("mgr", "child", map[string]string{"working_dir": "wt/slot-a"}))
	parent.AddNode(&pipeline.Node{ID: "end", Shape: "Msquare", Label: "End"})
	parent.AddEdge(&pipeline.Edge{From: "mgr", To: "end"})
	parent.StartNode = "mgr"

	reg := subgraphTestRegistry(parent, child, parentWork)
	engine := pipeline.NewEngine(parent, reg, pipeline.WithArtifactDir(t.TempDir()))
	res, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", res.Status)
	}
	postFactoAssertMarker(t,
		filepath.Join(slotDir, "marker.txt"), "manager-marker",
		filepath.Join(parentWork, "marker.txt"))
}
