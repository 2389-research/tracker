// ABOUTME: Tests for the parallel fan-out handler that spawns concurrent goroutines per branch.
// ABOUTME: Validates concurrency, context isolation, result collection, and success/failure semantics.
package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/2389-research/tracker/pipeline"
)

// stubHandler is a configurable test handler that returns a fixed outcome or error.
type stubHandler struct {
	name    string
	outcome pipeline.Outcome
	err     error
	// called is incremented each time Execute runs, for concurrency verification.
	called atomic.Int32
	// execFunc, if set, overrides outcome/err with custom logic.
	execFunc func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error)
}

func (s *stubHandler) Name() string { return s.name }

func (s *stubHandler) Execute(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
	s.called.Add(1)
	if s.execFunc != nil {
		return s.execFunc(ctx, node, pctx)
	}
	return s.outcome, s.err
}

// buildTestGraph creates a graph with a parallel node and the given branch target node IDs.
func buildTestGraph(branchNodeIDs []string, branchHandlerName string) *pipeline.Graph {
	g := pipeline.NewGraph("test")
	parallelNode := &pipeline.Node{
		ID:      "parallel_node",
		Shape:   "component",
		Handler: "parallel",
		Attrs: map[string]string{
			"parallel_targets": strings.Join(branchNodeIDs, ","),
		},
	}
	g.AddNode(parallelNode)

	for _, id := range branchNodeIDs {
		targetNode := &pipeline.Node{
			ID:    id,
			Shape: "box",
			Attrs: map[string]string{},
		}
		g.AddNode(targetNode)
		// Override the handler after AddNode, since AddNode maps shape->handler
		// automatically (box -> "codergen"), but tests use custom stub handlers.
		g.Nodes[id].Handler = branchHandlerName
		g.AddEdge(&pipeline.Edge{From: "parallel_node", To: id})
	}
	return g
}

func TestParallelHandlerName(t *testing.T) {
	h := NewParallelHandler(nil, nil, nil)
	if h.Name() != "parallel" {
		t.Errorf("expected 'parallel', got %q", h.Name())
	}
}

func TestParallelHandlerNoEdges(t *testing.T) {
	g := pipeline.NewGraph("test")
	g.AddNode(&pipeline.Node{ID: "parallel_node", Shape: "component", Handler: "parallel"})
	registry := pipeline.NewHandlerRegistry()

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	_, err := h.Execute(context.Background(), node, pctx)
	if err == nil {
		t.Fatal("expected error for no outgoing edges")
	}
}

func TestParallelHandlerSuccess(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_success")
	registry := pipeline.NewHandlerRegistry()
	stub := &stubHandler{
		name:    "stub_success",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess, ContextUpdates: map[string]string{"done": "yes"}},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected 'success', got %q", outcome.Status)
	}
	if stub.called.Load() != 2 {
		t.Errorf("expected stub called 2 times, got %d", stub.called.Load())
	}
}

func TestParallelHandlerPartialFailure(t *testing.T) {
	g := buildTestGraph([]string{"branch_ok", "branch_fail"}, "stub_mixed")
	registry := pipeline.NewHandlerRegistry()

	callCount := atomic.Int32{}
	mixed := &stubHandler{
		name: "stub_mixed",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			n := callCount.Add(1)
			if node.ID == "branch_fail" {
				return pipeline.Outcome{Status: pipeline.OutcomeFail}, nil
			}
			_ = n
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	}
	registry.Register(mixed)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// At least one succeeded, so overall should be success.
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected 'success' (partial failure), got %q", outcome.Status)
	}
}

func TestParallelHandlerAllFail(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_fail")
	registry := pipeline.NewHandlerRegistry()
	stub := &stubHandler{
		name:    "stub_fail",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeFail},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected 'fail' (all failed), got %q", outcome.Status)
	}
}

func TestParallelHandlerContextIsolation(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_writer")
	registry := pipeline.NewHandlerRegistry()

	writer := &stubHandler{
		name: "stub_writer",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			// Each branch writes its own ID to the same key.
			pctx.Set("writer", node.ID)
			// Small sleep to increase chance of race detection under -race.
			time.Sleep(5 * time.Millisecond)
			// Read back -- should see its own write, not the other branch's.
			val, _ := pctx.Get("writer")
			if val != node.ID {
				return pipeline.Outcome{Status: pipeline.OutcomeFail}, fmt.Errorf("context leak: expected %q, got %q", node.ID, val)
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	}
	registry.Register(writer)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()
	pctx.Set("shared_key", "original")

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected 'success', got %q — branches may have leaked context", outcome.Status)
	}

	// The parent context should not have been mutated by branches.
	val, _ := pctx.Get("writer")
	if val != "" {
		t.Errorf("parent context was mutated by branch: writer=%q", val)
	}
	// Original value should still be intact.
	shared, _ := pctx.Get("shared_key")
	if shared != "original" {
		t.Errorf("parent context shared_key changed: got %q", shared)
	}
}

func TestParallelHandlerResultsInContext(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_ctx")
	registry := pipeline.NewHandlerRegistry()
	stub := &stubHandler{
		name: "stub_ctx",
		outcome: pipeline.Outcome{
			Status:         pipeline.OutcomeSuccess,
			ContextUpdates: map[string]string{"result": "done"},
		},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	_, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	raw, ok := pctx.Get("parallel.results")
	if !ok {
		t.Fatal("expected parallel.results to be set in context")
	}

	var results []ParallelResult
	if err := json.Unmarshal([]byte(raw), &results); err != nil {
		t.Fatalf("failed to unmarshal parallel.results: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}

	// Verify each result has the correct status and node ID.
	nodeIDs := map[string]bool{}
	for _, r := range results {
		nodeIDs[r.NodeID] = true
		if r.Status != string(pipeline.OutcomeSuccess) {
			t.Errorf("expected success for %q, got %q", r.NodeID, r.Status)
		}
	}
	if !nodeIDs["branch_a"] || !nodeIDs["branch_b"] {
		t.Errorf("expected results for branch_a and branch_b, got %v", nodeIDs)
	}
}

func TestParseBranchOverrides(t *testing.T) {
	attrs := map[string]string{
		"branch.0.target":       "AgentA",
		"branch.0.llm_model":    "gpt-4",
		"branch.0.llm_provider": "openai",
		"branch.1.target":       "AgentB",
		"branch.1.llm_model":    "claude-opus-4",
		"branch.1.fidelity":     "compact",
		"parallel_targets":      "AgentA,AgentB", // unrelated attr, should be ignored
	}

	overrides := parseBranchOverrides(attrs)

	if len(overrides) != 2 {
		t.Fatalf("expected 2 branch overrides, got %d", len(overrides))
	}
	if overrides["AgentA"]["llm_model"] != "gpt-4" {
		t.Errorf("AgentA llm_model = %q, want gpt-4", overrides["AgentA"]["llm_model"])
	}
	if overrides["AgentA"]["llm_provider"] != "openai" {
		t.Errorf("AgentA llm_provider = %q, want openai", overrides["AgentA"]["llm_provider"])
	}
	if overrides["AgentB"]["llm_model"] != "claude-opus-4" {
		t.Errorf("AgentB llm_model = %q, want claude-opus-4", overrides["AgentB"]["llm_model"])
	}
	if overrides["AgentB"]["fidelity"] != "compact" {
		t.Errorf("AgentB fidelity = %q, want compact", overrides["AgentB"]["fidelity"])
	}
	// "target" should not be in the override attrs
	if _, ok := overrides["AgentA"]["target"]; ok {
		t.Error("target key should not be in override attrs")
	}
}

func TestParseBranchOverrides_Empty(t *testing.T) {
	overrides := parseBranchOverrides(map[string]string{"some_attr": "value"})
	if len(overrides) != 0 {
		t.Errorf("expected 0 overrides, got %d", len(overrides))
	}
}

func TestParallelHandlerBranchOverrides(t *testing.T) {
	g := pipeline.NewGraph("test")
	parallelNode := &pipeline.Node{
		ID:      "fanout",
		Shape:   "component",
		Handler: "parallel",
		Attrs: map[string]string{
			"parallel_targets":   "AgentA,AgentB",
			"branch.0.target":    "AgentA",
			"branch.0.llm_model": "gpt-4",
			"branch.1.target":    "AgentB",
			"branch.1.llm_model": "claude-opus-4",
		},
	}
	g.AddNode(parallelNode)

	// Both branches use the same handler but we'll capture which model each sees.
	agentA := &pipeline.Node{
		ID:    "AgentA",
		Shape: "box",
		Attrs: map[string]string{"llm_model": "default-model"},
	}
	agentB := &pipeline.Node{
		ID:    "AgentB",
		Shape: "box",
		Attrs: map[string]string{"llm_model": "default-model"},
	}
	g.AddNode(agentA)
	g.AddNode(agentB)
	// Override handler after AddNode (AddNode auto-maps shape→handler)
	g.Nodes["AgentA"].Handler = "stub_branch"
	g.Nodes["AgentB"].Handler = "stub_branch"
	g.AddEdge(&pipeline.Edge{From: "fanout", To: "AgentA"})
	g.AddEdge(&pipeline.Edge{From: "fanout", To: "AgentB"})

	// Track which model each branch received.
	models := make(map[string]string)
	var mu sync.Mutex

	registry := pipeline.NewHandlerRegistry()
	registry.Register(&stubHandler{
		name: "stub_branch",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			mu.Lock()
			models[node.ID] = node.Attrs["llm_model"]
			mu.Unlock()
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})

	h := NewParallelHandler(g, registry, nil)
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), parallelNode, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}

	if models["AgentA"] != "gpt-4" {
		t.Errorf("AgentA saw model %q, want gpt-4", models["AgentA"])
	}
	if models["AgentB"] != "claude-opus-4" {
		t.Errorf("AgentB saw model %q, want claude-opus-4", models["AgentB"])
	}
}

func TestParallelHandlerBranchOverridesPreserveOriginal(t *testing.T) {
	g := pipeline.NewGraph("test")
	parallelNode := &pipeline.Node{
		ID:      "fanout",
		Shape:   "component",
		Handler: "parallel",
		Attrs: map[string]string{
			"parallel_targets":   "Agent",
			"branch.0.target":    "Agent",
			"branch.0.llm_model": "overridden-model",
		},
	}
	g.AddNode(parallelNode)

	originalAttrs := map[string]string{"llm_model": "original-model", "prompt": "do stuff"}
	agent := &pipeline.Node{
		ID:      "Agent",
		Shape:   "box",
		Handler: "stub_preserve",
		Attrs:   originalAttrs,
	}
	g.AddNode(agent)
	g.AddEdge(&pipeline.Edge{From: "fanout", To: "Agent"})

	registry := pipeline.NewHandlerRegistry()
	registry.Register(&stubHandler{
		name:    "stub_preserve",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
	})

	h := NewParallelHandler(g, registry, nil)
	pctx := pipeline.NewPipelineContext()

	_, err := h.Execute(context.Background(), parallelNode, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify the original node was NOT mutated.
	if g.Nodes["Agent"].Attrs["llm_model"] != "original-model" {
		t.Errorf("original node was mutated: llm_model = %q", g.Nodes["Agent"].Attrs["llm_model"])
	}
}

func TestParallelHandlerAggregatesBranchStats(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_stats")
	registry := pipeline.NewHandlerRegistry()

	stub := &stubHandler{
		name: "stub_stats",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			stats := &pipeline.SessionStats{
				Turns:          3,
				TotalToolCalls: 5,
				InputTokens:    1000,
				OutputTokens:   500,
				TotalTokens:    1500,
				CostUSD:        0.05,
				Compactions:    1,
				CacheHits:      10,
				CacheMisses:    2,
				LongestTurn:    100 * time.Millisecond,
				FilesModified:  []string{node.ID + "/main.go"},
				FilesCreated:   []string{node.ID + "/new.go"},
				ToolCalls:      map[string]int{"read": 3, "write": 2},
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess, Stats: stats}, nil
		},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}
	if outcome.Stats == nil {
		t.Fatal("expected aggregated stats on outcome, got nil")
	}

	s := outcome.Stats
	// Two branches, each with 3 turns → 6 total
	if s.Turns != 6 {
		t.Errorf("Turns = %d, want 6", s.Turns)
	}
	if s.TotalToolCalls != 10 {
		t.Errorf("TotalToolCalls = %d, want 10", s.TotalToolCalls)
	}
	if s.InputTokens != 2000 {
		t.Errorf("InputTokens = %d, want 2000", s.InputTokens)
	}
	if s.OutputTokens != 1000 {
		t.Errorf("OutputTokens = %d, want 1000", s.OutputTokens)
	}
	if s.TotalTokens != 3000 {
		t.Errorf("TotalTokens = %d, want 3000", s.TotalTokens)
	}
	if s.CostUSD != 0.10 {
		t.Errorf("CostUSD = %f, want 0.10", s.CostUSD)
	}
	if s.Compactions != 2 {
		t.Errorf("Compactions = %d, want 2", s.Compactions)
	}
	if s.CacheHits != 20 {
		t.Errorf("CacheHits = %d, want 20", s.CacheHits)
	}
	if s.CacheMisses != 4 {
		t.Errorf("CacheMisses = %d, want 4", s.CacheMisses)
	}
	if s.LongestTurn != 100*time.Millisecond {
		t.Errorf("LongestTurn = %v, want 100ms", s.LongestTurn)
	}
	if len(s.FilesModified) != 2 {
		t.Errorf("FilesModified count = %d, want 2", len(s.FilesModified))
	}
	if len(s.FilesCreated) != 2 {
		t.Errorf("FilesCreated count = %d, want 2", len(s.FilesCreated))
	}
	if s.ToolCalls["read"] != 6 {
		t.Errorf("ToolCalls[read] = %d, want 6", s.ToolCalls["read"])
	}
	if s.ToolCalls["write"] != 4 {
		t.Errorf("ToolCalls[write] = %d, want 4", s.ToolCalls["write"])
	}
}

func TestParallelHandlerNilStatsWhenNoBranchStats(t *testing.T) {
	g := buildTestGraph([]string{"branch_a"}, "stub_nostats")
	registry := pipeline.NewHandlerRegistry()

	stub := &stubHandler{
		name:    "stub_nostats",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Stats != nil {
		t.Errorf("expected nil stats when no branches have stats, got %+v", outcome.Stats)
	}
}

func TestParallelHandlerStatsInJSON(t *testing.T) {
	// Verify ParallelResult JSON round-trips the Stats field
	pr := ParallelResult{
		NodeID: "test",
		Status: string(pipeline.OutcomeSuccess),
		Stats:  &pipeline.SessionStats{InputTokens: 500, CostUSD: 0.01},
	}
	data, err := json.Marshal(pr)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	var decoded ParallelResult
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if decoded.Stats == nil {
		t.Fatal("expected Stats to survive JSON round-trip")
	}
	if decoded.Stats.InputTokens != 500 {
		t.Errorf("InputTokens = %d, want 500", decoded.Stats.InputTokens)
	}
}

func TestParallelHandlerCapturesSideEffectWrites(t *testing.T) {
	g := buildTestGraph([]string{"branch_a"}, "stub_sideeffect")
	registry := pipeline.NewHandlerRegistry()

	// Handler writes via pctx.Set() only — does NOT return ContextUpdates.
	stub := &stubHandler{
		name: "stub_sideeffect",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			pctx.Set("side_key", "side_value")
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	_, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	raw, _ := pctx.Get("parallel.results")
	var results []ParallelResult
	if err := json.Unmarshal([]byte(raw), &results); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].ContextUpdates["side_key"] != "side_value" {
		t.Errorf("side-effect write not captured: got %v", results[0].ContextUpdates)
	}
}

func TestParallelHandlerExplicitOverridesSideEffects(t *testing.T) {
	g := buildTestGraph([]string{"branch_a"}, "stub_both")
	registry := pipeline.NewHandlerRegistry()

	// Handler writes via both pctx.Set() and ContextUpdates for the same key.
	stub := &stubHandler{
		name: "stub_both",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			pctx.Set("key", "from_set")
			return pipeline.Outcome{
				Status:         pipeline.OutcomeSuccess,
				ContextUpdates: map[string]string{"key": "from_outcome"},
			}, nil
		},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	_, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	raw, _ := pctx.Get("parallel.results")
	var results []ParallelResult
	if err := json.Unmarshal([]byte(raw), &results); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// Explicit ContextUpdates should win over side-effect writes.
	if results[0].ContextUpdates["key"] != "from_outcome" {
		t.Errorf("expected explicit ContextUpdates to win, got %q", results[0].ContextUpdates["key"])
	}
}

func TestParallelHandlerPreservesInternalArtifactDir(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_internal")
	registry := pipeline.NewHandlerRegistry()
	stub := &stubHandler{
		name: "stub_internal",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			dir, ok := pctx.GetInternal(pipeline.InternalKeyArtifactDir)
			if !ok || dir == "" {
				return pipeline.Outcome{Status: pipeline.OutcomeFail}, fmt.Errorf("missing internal artifact dir")
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()
	pctx.SetInternal(pipeline.InternalKeyArtifactDir, "/tmp/artifacts/run-123")

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}
}

func TestParallelHandlerMaxConcurrency(t *testing.T) {
	const numBranches = 6
	const maxConcurrency = 2

	branchIDs := make([]string, numBranches)
	for i := range branchIDs {
		branchIDs[i] = fmt.Sprintf("branch_%d", i)
	}

	g := pipeline.NewGraph("test")
	parallelNode := &pipeline.Node{
		ID:      "parallel_node",
		Shape:   "component",
		Handler: "parallel",
		Attrs: map[string]string{
			"parallel_targets": strings.Join(branchIDs, ","),
			"max_concurrency":  fmt.Sprintf("%d", maxConcurrency),
		},
	}
	g.AddNode(parallelNode)
	for _, id := range branchIDs {
		g.AddNode(&pipeline.Node{ID: id, Shape: "box", Attrs: map[string]string{}})
		g.Nodes[id].Handler = "stub_semaphore"
		g.AddEdge(&pipeline.Edge{From: "parallel_node", To: id})
	}

	var peakConcurrent atomic.Int32
	var currentConcurrent atomic.Int32

	registry := pipeline.NewHandlerRegistry()
	registry.Register(&stubHandler{
		name: "stub_semaphore",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			cur := currentConcurrent.Add(1)
			defer currentConcurrent.Add(-1)

			// Update peak.
			for {
				peak := peakConcurrent.Load()
				if cur <= peak || peakConcurrent.CompareAndSwap(peak, cur) {
					break
				}
			}

			// Sleep long enough that concurrency is observable.
			time.Sleep(30 * time.Millisecond)
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})

	h := NewParallelHandler(g, registry, nil)
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), parallelNode, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}

	peak := peakConcurrent.Load()
	if peak > maxConcurrency {
		t.Errorf("peak concurrent branches = %d, want <= %d (max_concurrency)", peak, maxConcurrency)
	}
	if peak == 0 {
		t.Error("no branches ran (peak concurrency = 0)")
	}
}

func TestParallelHandlerBranchTimeout(t *testing.T) {
	const numBranches = 3

	branchIDs := make([]string, numBranches)
	for i := range branchIDs {
		branchIDs[i] = fmt.Sprintf("branch_%d", i)
	}

	g := pipeline.NewGraph("test")
	parallelNode := &pipeline.Node{
		ID:      "parallel_node",
		Shape:   "component",
		Handler: "parallel",
		Attrs: map[string]string{
			"parallel_targets": strings.Join(branchIDs, ","),
			"branch_timeout":   "50ms",
		},
	}
	g.AddNode(parallelNode)
	for _, id := range branchIDs {
		g.AddNode(&pipeline.Node{ID: id, Shape: "box", Attrs: map[string]string{}})
		g.Nodes[id].Handler = "stub_slow"
		g.AddEdge(&pipeline.Edge{From: "parallel_node", To: id})
	}

	registry := pipeline.NewHandlerRegistry()
	registry.Register(&stubHandler{
		name: "stub_slow",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			select {
			case <-time.After(500 * time.Millisecond):
				return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
			case <-ctx.Done():
				return pipeline.Outcome{Status: pipeline.OutcomeFail}, ctx.Err()
			}
		},
	})

	h := NewParallelHandler(g, registry, nil)
	pctx := pipeline.NewPipelineContext()

	start := time.Now()
	outcome, err := h.Execute(context.Background(), parallelNode, pctx)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// All branches should fail due to timeout.
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected fail (all branches timed out), got %q", outcome.Status)
	}
	// Should complete well before the 500ms sleep.
	if elapsed > 300*time.Millisecond {
		t.Errorf("expected fast failure due to branch_timeout, took %v", elapsed)
	}
}

func TestParallelHandlerBranchTimeoutNoEffect(t *testing.T) {
	// Verify that when no branch_timeout is set, fast branches still succeed.
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_fast")
	registry := pipeline.NewHandlerRegistry()
	registry.Register(&stubHandler{
		name:    "stub_fast",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
	})

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected success, got %q", outcome.Status)
	}
}

// TestMergeSessionStats_PropagatesEstimatedFlag pins the #192 review
// finding: parallel fan-out aggregates branch SessionStats via
// mergeSessionStats, which previously dropped Estimated. Any
// ACP-backed branch inside a parallel block would have its heuristic
// flag lost before aggregation, causing CLI/TUI surfaces to render
// the combined parallel stats as fully metered.
func TestMergeSessionStats_PropagatesEstimatedFlag(t *testing.T) {
	t.Run("estimated branch taints aggregated stats", func(t *testing.T) {
		dst := &pipeline.SessionStats{ToolCalls: map[string]int{}}
		var disp dispositionAggregate
		mergeSessionStats(dst, &pipeline.SessionStats{
			TotalTokens: 100,
			Provider:    "anthropic",
			ToolCalls:   map[string]int{},
		}, &disp)
		mergeSessionStats(dst, &pipeline.SessionStats{
			TotalTokens:    200,
			Provider:       "acp",
			Estimated:      true,
			EstimateSource: "acp-chars-heuristic",
			ToolCalls:      map[string]int{},
		}, &disp)
		if !dst.Estimated {
			t.Error("Estimated = false; want true (one estimated branch taints aggregate)")
		}
		if dst.EstimateSource != "acp-chars-heuristic" {
			t.Errorf("EstimateSource = %q, want %q", dst.EstimateSource, "acp-chars-heuristic")
		}
	})

	t.Run("all metered stays unmarked", func(t *testing.T) {
		dst := &pipeline.SessionStats{ToolCalls: map[string]int{}}
		var disp dispositionAggregate
		mergeSessionStats(dst, &pipeline.SessionStats{TotalTokens: 100, ToolCalls: map[string]int{}}, &disp)
		mergeSessionStats(dst, &pipeline.SessionStats{TotalTokens: 200, ToolCalls: map[string]int{}}, &disp)
		if dst.Estimated {
			t.Error("Estimated = true on all-metered merge; want false")
		}
	})

	t.Run("later metered branch does not clear EstimateSource", func(t *testing.T) {
		dst := &pipeline.SessionStats{ToolCalls: map[string]int{}}
		var disp dispositionAggregate
		mergeSessionStats(dst, &pipeline.SessionStats{
			Estimated:      true,
			EstimateSource: "acp-chars-heuristic",
			ToolCalls:      map[string]int{},
		}, &disp)
		mergeSessionStats(dst, &pipeline.SessionStats{TotalTokens: 50, ToolCalls: map[string]int{}}, &disp)
		if !dst.Estimated {
			t.Error("Estimated cleared by later metered merge; want sticky")
		}
		if dst.EstimateSource != "acp-chars-heuristic" {
			t.Errorf("EstimateSource = %q, want sticky at %q", dst.EstimateSource, "acp-chars-heuristic")
		}
	})
}

// TestParallel_BranchOverrideAggregates pins the propagation contract: when a
// single parallel branch returns Outcome.ChildOverride (e.g. its target is a
// subgraph child whose engine terminated with a validation override), the
// ParallelHandler aggregates that ChildOverride into the parent's returned
// Outcome so the engine's applyOutcome path can absorb it into the run's
// sticky list.
//
// Clean branches (no ChildOverride) contribute nothing to the aggregate, so the
// parent sees exactly the entries the overridding branch produced.
//
// This is the third sticky-write site (own-graph flip-point in advanceToNext,
// subgraph/manager_loop absorption in handleNodeResult, parallel aggregation
// here). See pipeline/subgraph_test.go TestSubgraph_ChildOverridePropagates
// for the analogous single-branch contract on the subgraph handler.
func TestParallel_BranchOverrideAggregates(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_override")
	registry := pipeline.NewHandlerRegistry()

	// Branch A simulates a subgraph child that propagated an override up via
	// ChildOverride. Branch B is clean.
	registry.Register(&stubHandler{
		name: "stub_override",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			if node.ID == "branch_a" {
				return pipeline.Outcome{
					Status: pipeline.OutcomeSuccess,
					ChildOverride: []pipeline.OverrideDetail{{
						GateNodeID:   "Gate",
						Label:        "accept",
						Actor:        pipeline.ActorHuman,
						SubgraphPath: []string{"branch_a"},
					}},
				}, nil
			}
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("Status = %q, want success", outcome.Status)
	}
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
	if len(got.SubgraphPath) != 1 || got.SubgraphPath[0] != "branch_a" {
		t.Errorf("SubgraphPath = %v, want [branch_a]", got.SubgraphPath)
	}
}

// TestParallel_BothBranchesOverride verifies that when multiple branches each
// propagate a ChildOverride, the parent's Outcome.ChildOverride contains every
// entry in branch-result-order (matching the deterministic ordering enforced by
// the indexed results slice in executeBranches).
func TestParallel_BothBranchesOverride(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_both_override")
	registry := pipeline.NewHandlerRegistry()

	registry.Register(&stubHandler{
		name: "stub_both_override",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			return pipeline.Outcome{
				Status: pipeline.OutcomeSuccess,
				ChildOverride: []pipeline.OverrideDetail{{
					GateNodeID:   "Gate_" + node.ID,
					Label:        "accept",
					Actor:        pipeline.ActorHuman,
					SubgraphPath: []string{node.ID},
				}},
			}, nil
		},
	})

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("Status = %q, want success", outcome.Status)
	}
	if len(outcome.ChildOverride) != 2 {
		t.Fatalf("ChildOverride length = %d, want 2: %+v", len(outcome.ChildOverride), outcome.ChildOverride)
	}
	// Branch-result-order: branch_a (index 0) before branch_b (index 1).
	if outcome.ChildOverride[0].GateNodeID != "Gate_branch_a" {
		t.Errorf("ChildOverride[0].GateNodeID = %q, want Gate_branch_a (branch-result-order)", outcome.ChildOverride[0].GateNodeID)
	}
	if outcome.ChildOverride[1].GateNodeID != "Gate_branch_b" {
		t.Errorf("ChildOverride[1].GateNodeID = %q, want Gate_branch_b (branch-result-order)", outcome.ChildOverride[1].GateNodeID)
	}
}

// TestParallel_NoBranchOverrides_NilAggregate verifies the no-op path: when no
// branch propagates a ChildOverride, the parent's Outcome.ChildOverride is nil
// (not an empty non-nil slice). The engine's `if len(outcome.ChildOverride) > 0`
// guard treats both identically, but the nil-result contract keeps the
// in-memory shape minimal and matches PrependSubgraphPath's nil-for-empty
// convention used by subgraph/manager_loop.
func TestParallel_NoBranchOverrides_NilAggregate(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_clean")
	registry := pipeline.NewHandlerRegistry()
	registry.Register(&stubHandler{
		name:    "stub_clean",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
	})

	h := NewParallelHandler(g, registry, nil)
	node := g.Nodes["parallel_node"]
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.ChildOverride != nil {
		t.Errorf("ChildOverride = %+v, want nil (no branches propagated overrides)", outcome.ChildOverride)
	}
}

// TestParallelHandlerBranchSecurityOverrides verifies end-to-end that
// branch.N.tool_access / branch.N.writable_paths flow through the generic
// branch-override clone onto the executed node, and that a branch WITHOUT
// the attrs inherits the target agent's own values — branch-if-non-empty-
// else-agent, never resetting to full catalog / unbounded (issue #368).
func TestParallelHandlerBranchSecurityOverrides(t *testing.T) {
	g := pipeline.NewGraph("test")
	parallelNode := &pipeline.Node{
		ID:      "fanout",
		Shape:   "component",
		Handler: "parallel",
		Attrs: map[string]string{
			"parallel_targets":        "AgentA,AgentB",
			"branch.0.target":         "AgentA",
			"branch.0.tool_access":    "none",
			"branch.0.writable_paths": "src/**,docs/*.md",
			"branch.1.target":         "AgentB",
			// AgentB: no security overrides — must inherit its own attrs.
		},
	}
	g.AddNode(parallelNode)

	agentA := &pipeline.Node{ID: "AgentA", Shape: "box", Attrs: map[string]string{}}
	agentB := &pipeline.Node{
		ID:    "AgentB",
		Shape: "box",
		// Agent-level security config that the branch must NOT reset.
		Attrs: map[string]string{"tool_access": "none", "writable_paths": "lib/**"},
	}
	g.AddNode(agentA)
	g.AddNode(agentB)
	g.Nodes["AgentA"].Handler = "stub_security"
	g.Nodes["AgentB"].Handler = "stub_security"
	g.AddEdge(&pipeline.Edge{From: "fanout", To: "AgentA"})
	g.AddEdge(&pipeline.Edge{From: "fanout", To: "AgentB"})

	configs := make(map[string]pipeline.AgentNodeConfig)
	var mu sync.Mutex

	registry := pipeline.NewHandlerRegistry()
	registry.Register(&stubHandler{
		name: "stub_security",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			mu.Lock()
			configs[node.ID] = node.AgentConfig(nil)
			mu.Unlock()
			return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
		},
	})

	h := NewParallelHandler(g, registry, nil)
	outcome, err := h.Execute(context.Background(), parallelNode, pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}

	a := configs["AgentA"]
	if a.ToolAccess != "none" {
		t.Errorf("AgentA ToolAccess = %q, want none (branch override)", a.ToolAccess)
	}
	if !a.WritablePathsSet {
		t.Error("AgentA WritablePathsSet = false, want true (branch override)")
	}
	if len(a.WritablePaths) != 2 || a.WritablePaths[0] != "src/**" || a.WritablePaths[1] != "docs/*.md" {
		t.Errorf("AgentA WritablePaths = %v, want [src/** docs/*.md]", a.WritablePaths)
	}

	b := configs["AgentB"]
	if b.ToolAccess != "none" {
		t.Errorf("AgentB ToolAccess = %q, want none (inherited from agent attrs)", b.ToolAccess)
	}
	if !b.WritablePathsSet || len(b.WritablePaths) != 1 || b.WritablePaths[0] != "lib/**" {
		t.Errorf("AgentB WritablePaths = %v (set=%v), want [lib/**] (inherited)", b.WritablePaths, b.WritablePathsSet)
	}
}

// TestParallelHandlerBranchWritablePathsRefusesClaudeCode verifies the #272
// refuse-to-start matrix applies to branch-override values: a branch
// writable_paths override on a target node that selects a non-native
// backend must refuse (out-of-process backends cannot be jailed) rather
// than starting unjailed.
//
// The branch node is built through the SAME clone path ParallelHandler
// uses (parseBranchOverrides + applyBranchOverrides) and pinned against
// the dispatcher-layer gate directly. A full handler-level run with
// `backend: claude-code` is not hermetic: when the claude CLI is absent
// (CI), selectBackend refuses first with "claude CLI not found" — also a
// refuse-to-start, but it would mask whether the jail gate sees the
// branch-override value.
func TestParallelHandlerBranchWritablePathsRefusesClaudeCode(t *testing.T) {
	parallelAttrs := map[string]string{
		"parallel_targets":        "AgentA",
		"branch.0.target":         "AgentA",
		"branch.0.writable_paths": "src/**",
	}
	target := &pipeline.Node{
		ID:    "AgentA",
		Shape: "box",
		Attrs: map[string]string{
			"prompt":  "do work",
			"backend": "claude-code",
		},
	}

	overrides := parseBranchOverrides(parallelAttrs)
	branchNode := applyBranchOverrides(target, overrides)

	if got := branchNode.Attrs["writable_paths"]; got != "src/**" {
		t.Fatalf("cloned branch node writable_paths = %q, want src/**", got)
	}
	cfg := branchNode.AgentConfig(nil)
	if !cfg.WritablePathsSet {
		t.Fatal("branch-override writable_paths did not set WritablePathsSet")
	}

	// The gate dispatches on the concrete backend type; ClaudeCodeBackend
	// (any non-*NativeBackend) must refuse the branch-override value.
	err := refuseWritablePathsOnUnsupportedBackend(branchNode, &ClaudeCodeBackend{})
	if err == nil {
		t.Fatal("expected refusal for branch writable_paths + claude-code backend, got nil")
	}
	if !strings.Contains(err.Error(), "writable_paths refuses backend") {
		t.Errorf("err = %v, want writable_paths refusal", err)
	}

	// And the inherit side: without the branch attr, no gate fires.
	plain := applyBranchOverrides(&pipeline.Node{ID: "B", Shape: "box", Attrs: map[string]string{"backend": "claude-code"}}, overrides)
	if err := refuseWritablePathsOnUnsupportedBackend(plain, &ClaudeCodeBackend{}); err != nil {
		t.Errorf("node without writable_paths refused unexpectedly: %v", err)
	}
}

// TestParseBranchOverrides_DuplicateTargetLastBranchWins pins deterministic
// resolution when multiple branches name the same target: the highest
// branch index wins (matching dippin's "last value wins" convention for
// duplicate keys). Before this pin the winner was Go map iteration order —
// nondeterministic, which matters for security overrides like tool_access
// (Codex review on #375).
func TestParseBranchOverrides_DuplicateTargetLastBranchWins(t *testing.T) {
	attrs := map[string]string{}
	for i := 0; i < 8; i++ {
		attrs[fmt.Sprintf("branch.%d.target", i)] = "AgentA"
		attrs[fmt.Sprintf("branch.%d.tool_access", i)] = fmt.Sprintf("value-%d", i)
	}

	for run := 0; run < 20; run++ {
		overrides := parseBranchOverrides(attrs)
		if got := overrides["AgentA"]["tool_access"]; got != "value-7" {
			t.Fatalf("run %d: tool_access = %q, want value-7 (last branch wins)", run, got)
		}
	}
}

// TestParallelHandlerRefusesBranchFallbackTarget pins the refuse-loudly
// semantics for issue #313 defect 2: a branch-target node declaring a
// node-level fallback_target gets a hard error at parallel dispatch instead
// of silent inertness (runBranch bypasses Engine.checkStrictFailure, so the
// attr would never be honored). Branch failure must be routed at the
// aggregating node via fan_in_policy instead.
func TestParallelHandlerRefusesBranchFallbackTarget(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_success")
	g.Nodes["branch_a"].Attrs["fallback_target"] = "EscalateToHuman"
	registry := pipeline.NewHandlerRegistry()
	stub := &stubHandler{
		name:    "stub_success",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	pctx := pipeline.NewPipelineContext()

	_, err := h.Execute(context.Background(), g.Nodes["parallel_node"], pctx)
	if err == nil {
		t.Fatal("expected error for branch target with fallback_target, got nil")
	}
	for _, want := range []string{"branch_a", "fallback_target", "fan_in_policy"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err.Error(), want)
		}
	}
	if stub.called.Load() != 0 {
		t.Errorf("no branch should run after refusal, got %d calls", stub.called.Load())
	}
}

// TestParallelHandlerRefusesBranchFallbackTargetViaOverride covers the same
// refusal when fallback_target arrives through a branch.N.* override rather
// than the target node's own attrs.
func TestParallelHandlerRefusesBranchFallbackTargetViaOverride(t *testing.T) {
	g := buildTestGraph([]string{"branch_a"}, "stub_success")
	g.Nodes["parallel_node"].Attrs["branch.0.target"] = "branch_a"
	g.Nodes["parallel_node"].Attrs["branch.0.fallback_target"] = "EscalateToHuman"
	registry := pipeline.NewHandlerRegistry()
	stub := &stubHandler{
		name:    "stub_success",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	pctx := pipeline.NewPipelineContext()

	_, err := h.Execute(context.Background(), g.Nodes["parallel_node"], pctx)
	if err == nil {
		t.Fatal("expected error for branch override fallback_target, got nil")
	}
	if !strings.Contains(err.Error(), "fallback_target") {
		t.Errorf("error %q should mention fallback_target", err.Error())
	}
	if stub.called.Load() != 0 {
		t.Errorf("no branch should run after refusal, got %d calls", stub.called.Load())
	}
}

// TestParallelHandlerGraphLevelFallbackAllowed pins that a graph-level
// fallback_target (dippin `defaults: on_failure`) does NOT trigger the
// branch-level refusal — it lives on graph attrs, applies via the engine's
// main loop, and pipelines like build_product_with_superspec rely on it.
func TestParallelHandlerGraphLevelFallbackAllowed(t *testing.T) {
	g := buildTestGraph([]string{"branch_a", "branch_b"}, "stub_success")
	g.Attrs["fallback_target"] = "EscalateToHuman"
	registry := pipeline.NewHandlerRegistry()
	stub := &stubHandler{
		name:    "stub_success",
		outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
	}
	registry.Register(stub)

	h := NewParallelHandler(g, registry, nil)
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), g.Nodes["parallel_node"], pctx)
	if err != nil {
		t.Fatalf("graph-level fallback_target must not refuse dispatch: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected success, got %q", outcome.Status)
	}
	if stub.called.Load() != 2 {
		t.Errorf("expected 2 branch executions, got %d", stub.called.Load())
	}
}

// TestParallelHandlerRefusesBranchFallbackRetryTarget pins the second attr
// spelling: a .dip node-level `fallback_target:` is stored by the adapter as
// fallback_retry_target (extractRetryAttrs), and Engine.findFallbackTarget
// honors both. The refusal must fire on either spelling, on the node's own
// attrs and via branch.N.* overrides (Codex P1, PR #377).
func TestParallelHandlerRefusesBranchFallbackRetryTarget(t *testing.T) {
	cases := []struct {
		name  string
		setup func(g *pipeline.Graph)
	}{
		{"node attr", func(g *pipeline.Graph) {
			g.Nodes["branch_a"].Attrs["fallback_retry_target"] = "EscalateToHuman"
		}},
		{"branch override", func(g *pipeline.Graph) {
			g.Nodes["parallel_node"].Attrs["branch.0.target"] = "branch_a"
			g.Nodes["parallel_node"].Attrs["branch.0.fallback_retry_target"] = "EscalateToHuman"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := buildTestGraph([]string{"branch_a"}, "stub_success")
			tc.setup(g)
			registry := pipeline.NewHandlerRegistry()
			stub := &stubHandler{
				name:    "stub_success",
				outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
			}
			registry.Register(stub)

			h := NewParallelHandler(g, registry, nil)
			_, err := h.Execute(context.Background(), g.Nodes["parallel_node"], pipeline.NewPipelineContext())
			if err == nil {
				t.Fatal("expected error for branch fallback_retry_target, got nil")
			}
			for _, want := range []string{"branch_a", "fallback_retry_target", "fan_in_policy"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q should mention %q", err.Error(), want)
				}
			}
			if stub.called.Load() != 0 {
				t.Errorf("no branch should run after refusal, got %d calls", stub.called.Load())
			}
		})
	}
}

// TestParallelHandlerRefusesFallbackOnShadowedDuplicateTargetBranch pins the
// duplicate-target edge of the #313 refusal (Copilot, PR #377): when two
// branch.N.* groups name the same target, groupBranchOverridesByTarget keeps
// only the highest index wholesale — an earlier branch's fallback_target /
// fallback_retry_target is dropped before the collapsed-map check sees it.
// The declaration in the workflow is still silently dead, so the guard must
// scan the raw indexed branch attrs, not just the collapsed overrides.
func TestParallelHandlerRefusesFallbackOnShadowedDuplicateTargetBranch(t *testing.T) {
	for _, attr := range []string{"fallback_target", "fallback_retry_target"} {
		t.Run(attr, func(t *testing.T) {
			g := buildTestGraph([]string{"branch_a"}, "stub_success")
			pn := g.Nodes["parallel_node"]
			pn.Attrs["branch.0.target"] = "branch_a"
			pn.Attrs["branch.0."+attr] = "EscalateToHuman"
			// branch.1 shadows branch.0 wholesale (last-branch-wins, #368).
			pn.Attrs["branch.1.target"] = "branch_a"
			pn.Attrs["branch.1.llm_model"] = "gpt-4o"
			registry := pipeline.NewHandlerRegistry()
			stub := &stubHandler{
				name:    "stub_success",
				outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
			}
			registry.Register(stub)

			h := NewParallelHandler(g, registry, nil)
			_, err := h.Execute(context.Background(), pn, pipeline.NewPipelineContext())
			if err == nil {
				t.Fatalf("expected refusal for shadowed %s on duplicate-target branch, got nil", attr)
			}
			if !strings.Contains(err.Error(), attr) {
				t.Errorf("error %q should mention %q", err.Error(), attr)
			}
			if stub.called.Load() != 0 {
				t.Errorf("no branch should run after refusal, got %d calls", stub.called.Load())
			}
		})
	}
}

// TestParallelHandlerRefusalReportsHighestBranchIndexFallback pins
// deterministic refusal output (Copilot, PR #380): when multiple branch.N.*
// groups declare a fallback for the same target, the guard must visit
// indices in ascending order so the highest index's value is the one
// reported — matching the last-branch-wins duplicate-target convention
// (#368) — instead of whichever group map iteration yields. Looped to catch
// map-order flakiness, mirroring the #368 determinism test.
func TestParallelHandlerRefusalReportsHighestBranchIndexFallback(t *testing.T) {
	for run := 0; run < 20; run++ {
		g := buildTestGraph([]string{"branch_a"}, "stub_success")
		pn := g.Nodes["parallel_node"]
		for i := 0; i < 8; i++ {
			pn.Attrs[fmt.Sprintf("branch.%d.target", i)] = "branch_a"
			pn.Attrs[fmt.Sprintf("branch.%d.fallback_target", i)] = fmt.Sprintf("Escalate%d", i)
		}
		registry := pipeline.NewHandlerRegistry()
		registry.Register(&stubHandler{
			name:    "stub_success",
			outcome: pipeline.Outcome{Status: pipeline.OutcomeSuccess},
		})

		h := NewParallelHandler(g, registry, nil)
		_, err := h.Execute(context.Background(), pn, pipeline.NewPipelineContext())
		if err == nil {
			t.Fatalf("run %d: expected refusal, got nil", run)
		}
		if !strings.Contains(err.Error(), `"Escalate7"`) {
			t.Fatalf("run %d: refusal should report highest-index value Escalate7, got: %v", run, err)
		}
	}
}

// buildParallelChildUsageParentGraph builds a parent graph
// start -> P (parallel over branch_a, branch_b) -> J (fan-in) -> exit.
// Branch targets use the given handler name so a stub can report per-branch
// ChildUsage (as a subgraph/manager_loop branch would).
func buildParallelChildUsageParentGraph(branchHandler string) *pipeline.Graph {
	g := pipeline.NewGraph("parent")
	g.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond"})
	g.AddNode(&pipeline.Node{ID: "P", Shape: "component", Attrs: map[string]string{
		"parallel_targets": "branch_a,branch_b",
		"parallel_join":    "J",
	}})
	g.AddNode(&pipeline.Node{ID: "branch_a", Shape: "box"})
	g.AddNode(&pipeline.Node{ID: "branch_b", Shape: "box"})
	g.AddNode(&pipeline.Node{ID: "J", Shape: "tripleoctagon"})
	g.AddNode(&pipeline.Node{ID: "e", Shape: "Msquare"})
	g.AddEdge(&pipeline.Edge{From: "s", To: "P"})
	g.AddEdge(&pipeline.Edge{From: "P", To: "J"})
	g.AddEdge(&pipeline.Edge{From: "J", To: "e"})
	g.Nodes["branch_a"].Handler = branchHandler
	g.Nodes["branch_b"].Handler = branchHandler
	return g
}

// TestParallel_ChildUsage_RollsUpToParent pins #595: when a parallel branch's
// target reports its spend via Outcome.ChildUsage (as a subgraph or
// manager_loop branch does), that usage must reach the parent's
// EngineResult.Usage. Pre-fix, the parallel handler carried branch stats and
// overrides but dropped ChildUsage, so nested parallel spend vanished from
// per-provider rollups and BudgetGuard — making parent budgets
// topology-dependent.
func TestParallel_ChildUsage_RollsUpToParent(t *testing.T) {
	const perBranchTokens = 500
	const perBranchCost = 0.05

	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "childspend",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			return pipeline.Outcome{
				Status: pipeline.OutcomeSuccess,
				ChildUsage: &pipeline.UsageSummary{
					TotalInputTokens:  perBranchTokens / 2,
					TotalOutputTokens: perBranchTokens / 2,
					TotalTokens:       perBranchTokens,
					TotalCostUSD:      perBranchCost,
					SessionCount:      1,
					ProviderTotals: map[string]pipeline.ProviderUsage{
						"anthropic": {
							InputTokens:  perBranchTokens / 2,
							OutputTokens: perBranchTokens / 2,
							TotalTokens:  perBranchTokens,
							CostUSD:      perBranchCost,
							SessionCount: 1,
						},
					},
				},
			}, nil
		},
	})

	registry.Register(NewFanInHandler())
	g := buildParallelChildUsageParentGraph("childspend")
	registry.Register(NewParallelHandler(g, registry, nil))

	engine := pipeline.NewEngine(g, registry)
	result, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("engine run failed: %v", err)
	}
	if result.Usage == nil {
		t.Fatal("result.Usage is nil; want parallel-branch child spend rolled up")
	}
	// Two branches, each contributing perBranchTokens of child usage.
	if want := 2 * perBranchTokens; result.Usage.TotalTokens != want {
		t.Errorf("TotalTokens = %d, want %d (both branches' child spend must fold into parent exactly once)", result.Usage.TotalTokens, want)
	}
	got := result.Usage.ProviderTotals["anthropic"]
	if want := 2 * perBranchTokens; got.TotalTokens != want {
		t.Errorf("ProviderTotals[anthropic].TotalTokens = %d, want %d", got.TotalTokens, want)
	}
	if want := 2 * perBranchCost; got.CostUSD != want {
		t.Errorf("ProviderTotals[anthropic].CostUSD = %f, want %f", got.CostUSD, want)
	}
	if got.SessionCount != 2 {
		t.Errorf("ProviderTotals[anthropic].SessionCount = %d, want 2", got.SessionCount)
	}
	if _, hasUnknown := result.Usage.ProviderTotals["unknown"]; hasUnknown {
		t.Errorf("ProviderTotals contains \"unknown\"; child provider attribution should carry through")
	}
}

// TestParallel_ChildUsage_ParentGuardHaltsAfterOverspend pins the enforcement
// half of #595: when parallel-nested branches overspend the parent's budget,
// the parent's between-node BudgetGuard check (which runs after the parallel
// node) must halt the run. Pre-fix the guard never saw the dropped child
// spend, so a token/cost limit was silently non-binding for parallel-nested
// work.
func TestParallel_ChildUsage_ParentGuardHaltsAfterOverspend(t *testing.T) {
	registry := pipeline.NewHandlerRegistry()
	registry.Register(NewStartHandler())
	registry.Register(NewExitHandler())
	registry.Register(&stubHandler{
		name: "childspend",
		execFunc: func(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext) (pipeline.Outcome, error) {
			return pipeline.Outcome{
				Status: pipeline.OutcomeSuccess,
				ChildUsage: &pipeline.UsageSummary{
					TotalTokens:  10_000,
					SessionCount: 1,
					ProviderTotals: map[string]pipeline.ProviderUsage{
						"anthropic": {TotalTokens: 10_000, SessionCount: 1},
					},
				},
			}, nil
		},
	})

	registry.Register(NewFanInHandler())
	g := buildParallelChildUsageParentGraph("childspend")
	registry.Register(NewParallelHandler(g, registry, nil))

	guard := pipeline.NewBudgetGuard(pipeline.BudgetLimits{MaxTotalTokens: 100})
	engine := pipeline.NewEngine(g, registry, pipeline.WithBudgetGuard(guard))
	result, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("engine run failed: %v", err)
	}
	if result.Status != pipeline.OutcomeBudgetExceeded {
		t.Fatalf("Status = %q, want %q (parent should halt after parallel branches overspend)", result.Status, pipeline.OutcomeBudgetExceeded)
	}
	if len(result.BudgetLimitsHit) == 0 {
		t.Error("BudgetLimitsHit is empty; want tokens breach recorded")
	}
	for _, id := range result.CompletedNodes {
		if id == "J" || id == "e" {
			t.Errorf("completed node %q after parallel budget overspend; parent guard did not halt", id)
		}
	}
}
