// ABOUTME: Tests the run-start and doctor warnings for an unpriced model under
// ABOUTME: an explicit cost ceiling (#627).
package tracker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/pipeline"
)

// eventRecorder captures every pipeline event in emission order.
type eventRecorder struct {
	mu     sync.Mutex
	events []pipeline.PipelineEvent
}

func (r *eventRecorder) HandlePipelineEvent(evt pipeline.PipelineEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, evt)
}

func (r *eventRecorder) warnings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, evt := range r.events {
		if evt.Type == pipeline.EventWarning {
			out = append(out, evt.Message)
		}
	}
	return out
}

// warningBeforeFirstStage reports whether every warning event was emitted
// before the first stage_started event.
func (r *eventRecorder) warningBeforeFirstStage() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	firstStage := -1
	lastWarning := -1
	for i, evt := range r.events {
		if evt.Type == pipeline.EventStageStarted && firstStage == -1 {
			firstStage = i
		}
		if evt.Type == pipeline.EventWarning {
			lastWarning = i
		}
	}
	return firstStage == -1 || lastWarning < firstStage
}

// twoNodeDip builds a two-agent pipeline with the given model/provider pin on
// both nodes (so the same unpriced model is pinned twice).
func twoNodeDip(model, provider string) string {
	return fmt.Sprintf(`workflow unpriced
  start: A
  exit: B

  agent A
    label: A
    model: %s
    provider: %s

  agent B
    label: B
    model: %s
    provider: %s

  edges
    A -> B
`, model, provider, model, provider)
}

// TestRunStartWarningForUnpricedModel covers the acceptance matrix: an explicit
// cost ceiling plus an unpriced pinned model emits one warning per model before
// any node runs; priced models, no ceiling, custom-gateway providers and
// subscription usage labels stay silent.
func TestRunStartWarningForUnpricedModel(t *testing.T) {
	tests := []struct {
		name     string
		model    string
		provider string
		budget   pipeline.BudgetLimits
		want     int
	}{
		{
			name:     "ceiling + unpriced model warns once for the model",
			model:    "totally-made-up-model",
			provider: "anthropic",
			budget:   pipeline.BudgetLimits{MaxCostCents: 400},
			want:     1,
		},
		{
			name:     "ceiling + priced model is silent",
			model:    "claude-sonnet-4-6",
			provider: "anthropic",
			budget:   pipeline.BudgetLimits{MaxCostCents: 400},
			want:     0,
		},
		{
			name:     "no ceiling + unpriced model is silent",
			model:    "totally-made-up-model",
			provider: "anthropic",
			want:     0,
		},
		{
			name:     "ceiling + custom-gateway provider is silent",
			model:    "some-gateway-model",
			provider: "openai-compat",
			budget:   pipeline.BudgetLimits{MaxCostCents: 400},
			want:     0,
		},
		{
			name:     "ceiling + subscription usage label is silent",
			model:    "some-subscription-model",
			provider: llm.OpenAISubscription,
			budget:   pipeline.BudgetLimits{MaxCostCents: 400},
			want:     0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := &eventRecorder{}
			_, err := Run(context.Background(), twoNodeDip(tc.model, tc.provider), Config{
				Format:       "dip",
				WorkingDir:   t.TempDir(),
				LLMClient:    successStub(),
				Budget:       tc.budget,
				EventHandler: rec,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			got := rec.warnings()
			if len(got) != tc.want {
				t.Fatalf("warnings = %v, want %d warning(s)", got, tc.want)
			}
			if tc.want == 0 {
				return
			}
			msg := got[0]
			for _, want := range []string{tc.model, "cost ceiling", "$0", "--max-tokens"} {
				if !strings.Contains(msg, want) {
					t.Errorf("warning %q missing %q", msg, want)
				}
			}
			if !rec.warningBeforeFirstStage() {
				t.Errorf("warning must be emitted before any node runs")
			}
		})
	}
}

// TestUnpricedCeilingWarningsOnePerModel pins "one warning per unpriced model"
// across distinct models and subgraphs, with deterministic ordering.
func TestUnpricedCeilingWarningsOnePerModel(t *testing.T) {
	graph := pipeline.NewGraph("multi")
	graph.AddNode(&pipeline.Node{ID: "A", Handler: "codergen", Attrs: map[string]string{
		"llm_model": "made-up-a", "llm_provider": "anthropic",
	}})
	graph.AddNode(&pipeline.Node{ID: "B", Handler: "codergen", Attrs: map[string]string{
		"llm_model": "made-up-a", "llm_provider": "anthropic",
	}})
	graph.AddNode(&pipeline.Node{ID: "C", Handler: "codergen", Attrs: map[string]string{
		"llm_model": "made-up-b", "llm_provider": "openai",
	}})
	sub := pipeline.NewGraph("sub")
	sub.AddNode(&pipeline.Node{ID: "S", Handler: "codergen", Attrs: map[string]string{
		"llm_model": "made-up-c", "llm_provider": "anthropic",
	}})

	got := unpricedCeilingWarnings(pipeline.BudgetLimits{MaxCostCents: 500}, graph, map[string]*pipeline.Graph{"sub": sub})
	if len(got) != 3 {
		t.Fatalf("got %d warnings, want 3: %v", len(got), got)
	}
	for i, model := range []string{"made-up-a", "made-up-b", "made-up-c"} {
		if !strings.Contains(got[i], model) {
			t.Errorf("warning[%d] = %q, want model %q", i, got[i], model)
		}
	}
}

// TestDoctor_WarnsOnUnpricedModel: doctor warns for an agent node pinning a
// model the pricing catalog does not price, and bumps the check to warn.
func TestDoctor_WarnsOnUnpricedModel(t *testing.T) {
	graph := pipeline.NewGraph("unpriced")
	graph.AddNode(&pipeline.Node{ID: "A", Handler: "codergen", Attrs: map[string]string{
		"llm_model": "totally-made-up-model", "llm_provider": "anthropic",
	}})
	out := CheckResult{Name: "Pipeline File", Status: CheckStatusOK, Message: "x is valid"}
	appendUnpricedModelWarnings(&out, graph)
	if len(out.Details) != 1 || out.Details[0].Status != CheckStatusWarn {
		t.Fatalf("expected one warning detail, got %v", out.Details)
	}
	if !strings.Contains(out.Details[0].Message, "totally-made-up-model") {
		t.Errorf("warning %q should name the model", out.Details[0].Message)
	}
	if out.Status != CheckStatusWarn {
		t.Errorf("status = %q, want warn", out.Status)
	}
}

// TestDoctor_UnpricedModelExclusions: priced models and custom-gateway providers
// do not produce an unpriced-model warning.
func TestDoctor_UnpricedModelExclusions(t *testing.T) {
	cases := []struct {
		name     string
		model    string
		provider string
	}{
		{name: "priced model", model: "claude-sonnet-4-6", provider: "anthropic"},
		{name: "custom gateway provider", model: "opaque-gateway-id", provider: "openai-compat"},
		{name: "subscription usage label", model: "opaque-id", provider: llm.OpenAISubscription},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			graph := pipeline.NewGraph("ok")
			graph.AddNode(&pipeline.Node{ID: "A", Handler: "codergen", Attrs: map[string]string{
				"llm_model": tc.model, "llm_provider": tc.provider,
			}})
			out := CheckResult{Name: "Pipeline File", Status: CheckStatusOK, Message: "x is valid"}
			appendUnpricedModelWarnings(&out, graph)
			if len(out.Details) != 0 {
				t.Fatalf("expected no warning, got %v", out.Details)
			}
			if out.Status != CheckStatusOK {
				t.Errorf("status = %q, want OK", out.Status)
			}
		})
	}
}

// TestGraphModelPins_ParallelBranchOverride: a branch.<n>.llm_model pin on a
// parallel node is collected like a direct pin, and its provider resolves
// from the branch override, else the target node, else the graph default.
func TestGraphModelPins_ParallelBranchOverride(t *testing.T) {
	g := pipeline.NewGraph("branchpin")
	g.Attrs = map[string]string{"llm_provider": "openai"}
	g.AddNode(&pipeline.Node{ID: "P", Handler: "parallel", Attrs: map[string]string{
		"branch.0.target":       "A",
		"branch.0.llm_model":    "unpriced-branch-model",
		"branch.0.llm_provider": "anthropic",
	}})
	g.AddNode(&pipeline.Node{ID: "A", Handler: "codergen", Attrs: map[string]string{
		"llm_model": "claude-sonnet-4-6", "llm_provider": "anthropic",
	}})

	pins := graphModelPins(g)
	want := modelPin{provider: "anthropic", model: "unpriced-branch-model"}
	if !slicesContainsPin(pins, want) {
		t.Fatalf("pins = %v, want branch pin %v", pins, want)
	}
	got := unpricedModelsForGraph(g)
	if len(got) != 1 || got[0] != "unpriced-branch-model" {
		t.Fatalf("unpricedModelsForGraph = %v, want [unpriced-branch-model]", got)
	}
}

// TestGraphModelPins_BranchOverrideInheritsTargetProvider: with no provider on
// the branch, the pin uses the target node's provider (mirroring the clone the
// parallel handler builds at execution); a custom-gateway target stays silent.
func TestGraphModelPins_BranchOverrideInheritsTargetProvider(t *testing.T) {
	g := pipeline.NewGraph("branchpin")
	g.AddNode(&pipeline.Node{ID: "P", Handler: "parallel", Attrs: map[string]string{
		"branch.0.target":    "A",
		"branch.0.llm_model": "unpriced-branch-model",
	}})
	g.AddNode(&pipeline.Node{ID: "A", Handler: "codergen", Attrs: map[string]string{
		"llm_model": "claude-sonnet-4-6", "llm_provider": "openai-compat",
	}})

	pins := graphModelPins(g)
	want := modelPin{provider: "openai-compat", model: "unpriced-branch-model"}
	if !slicesContainsPin(pins, want) {
		t.Fatalf("pins = %v, want branch pin %v", pins, want)
	}
	if got := unpricedModelsForGraph(g); len(got) != 0 {
		t.Fatalf("custom-gateway branch pin must stay silent, got %v", got)
	}
}

// TestGraphModelPins_LLMFallbacks: llm_fallbacks entries on the node or the
// graph are collected as pins with their own provider; malformed entries are
// skipped and priced/gateway fallbacks stay silent.
func TestGraphModelPins_LLMFallbacks(t *testing.T) {
	g := pipeline.NewGraph("fallbacks")
	g.Attrs = map[string]string{"llm_fallbacks": "openai/graph-fallback"}
	g.AddNode(&pipeline.Node{ID: "A", Handler: "codergen", Attrs: map[string]string{
		"llm_model":     "claude-sonnet-4-6",
		"llm_provider":  "anthropic",
		"llm_fallbacks": "badentry, anthropic/unpriced-fallback, openai-compat/gateway-fallback",
	}})

	pins := graphModelPins(g)
	for _, want := range []modelPin{
		{provider: "anthropic", model: "unpriced-fallback"},
		{provider: "openai-compat", model: "gateway-fallback"},
	} {
		if !slicesContainsPin(pins, want) {
			t.Errorf("pins = %v, missing %v", pins, want)
		}
	}
	got := unpricedModelsForGraph(g)
	if len(got) != 1 || got[0] != "unpriced-fallback" {
		t.Fatalf("unpricedModelsForGraph = %v, want [unpriced-fallback]", got)
	}
}

// TestGraphModelPins_GraphLLMFallbacks: graph-level llm_fallbacks apply when a
// node declares none of its own.
func TestGraphModelPins_GraphLLMFallbacks(t *testing.T) {
	g := pipeline.NewGraph("graphfallbacks")
	g.Attrs = map[string]string{
		"llm_model":     "claude-sonnet-4-6",
		"llm_provider":  "anthropic",
		"llm_fallbacks": "openai/unpriced-graph-fallback",
	}
	g.AddNode(&pipeline.Node{ID: "A", Handler: "codergen"})

	got := unpricedModelsForGraph(g)
	if len(got) != 1 || got[0] != "unpriced-graph-fallback" {
		t.Fatalf("unpricedModelsForGraph = %v, want [unpriced-graph-fallback]", got)
	}
}

// slicesContainsPin reports whether pins contains want.
func slicesContainsPin(pins []modelPin, want modelPin) bool {
	for _, p := range pins {
		if p == want {
			return true
		}
	}
	return false
}

const parallelBranchModelDip = `workflow branchpin
  start: Split
  exit: Done

  agent Worker
    label: Worker
    model: claude-sonnet-4-6
    provider: anthropic
    prompt: "work"

  parallel Split
    branch: Worker
      model: totally-made-up-model
      provider: anthropic

  fan_in Join <- Worker

  agent Done
    label: Done

  edges
    Split -> Worker
    Worker -> Join
    Join -> Done
`

const fallbackModelDip = `workflow fallbackpin
  start: A
  exit: B

  agent A
    label: A
    model: claude-sonnet-4-6
    provider: anthropic
    prompt: "hi"
    params:
      llm_fallbacks: anthropic/totally-made-up-fallback

  agent B
    label: B
    prompt: "bye"

  edges
    A -> B
`

// TestRunStartWarningForParallelBranchOverride: the #627 run-start warning
// fires for an unpriced model pinned only via a parallel branch override, with
// the branch override attr naming coming through the real dippin adapter.
func TestRunStartWarningForParallelBranchOverride(t *testing.T) {
	rec := &eventRecorder{}
	_, err := Run(context.Background(), parallelBranchModelDip, Config{
		Format:       "dip",
		WorkingDir:   t.TempDir(),
		LLMClient:    successStub(),
		Budget:       pipeline.BudgetLimits{MaxCostCents: 400},
		EventHandler: rec,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := rec.warnings()
	if len(got) != 1 || !strings.Contains(got[0], "totally-made-up-model") {
		t.Fatalf("warnings = %v, want one naming totally-made-up-model", got)
	}
	if !rec.warningBeforeFirstStage() {
		t.Errorf("warning must be emitted before any node runs")
	}
}

// TestRunStartWarningForLLMFallbacks: the #627 run-start warning fires for an
// unpriced llm_fallbacks entry supplied through the dippin adapter.
func TestRunStartWarningForLLMFallbacks(t *testing.T) {
	rec := &eventRecorder{}
	_, err := Run(context.Background(), fallbackModelDip, Config{
		Format:       "dip",
		WorkingDir:   t.TempDir(),
		LLMClient:    successStub(),
		Budget:       pipeline.BudgetLimits{MaxCostCents: 400},
		EventHandler: rec,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := rec.warnings()
	if len(got) != 1 || !strings.Contains(got[0], "totally-made-up-fallback") {
		t.Fatalf("warnings = %v, want one naming totally-made-up-fallback", got)
	}
}

// TestDoctor_PipelineFileUnpricedModelWarning is the end-to-end doctor check:
// a .dip pinning an unpriced model surfaces the warning in the Pipeline File
// check's details (not only the append helper).
func TestDoctor_PipelineFileUnpricedModelWarning(t *testing.T) {
	workdir := t.TempDir()
	pf := filepath.Join(workdir, "unpriced.dip")
	const src = `workflow U
  goal: "u"
  start: S
  exit: E
  agent S
    label: "S"
    model: totally-made-up-model
    prompt: "hi"
  agent E
    label: "E"
    prompt: "bye"
  edges
    S -> E
`
	must(t, os.WriteFile(pf, []byte(src), 0o644))

	r, err := Doctor(context.Background(), DoctorConfig{WorkDir: workdir, PipelineFile: pf, ProbeProviders: false})
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	found := false
	for _, c := range r.Checks {
		if c.Name != "Pipeline File" {
			continue
		}
		for _, d := range c.Details {
			if d.Status == CheckStatusWarn && strings.Contains(d.Message, "totally-made-up-model") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("doctor did not warn about the unpriced model; checks = %+v", r.Checks)
	}
}
