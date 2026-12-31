// ABOUTME: Run-start and doctor warnings for agent nodes pinning a model the
// ABOUTME: pricing catalog does not price (#627) — an explicit cost ceiling
// ABOUTME: cannot bound usage the run prices at $0.
package tracker

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/2389-research/tracker/internal/diag"
	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/pipeline"
)

// modelPin is the effective (provider, model) an agent node will call.
type modelPin struct {
	provider string
	model    string
}

// startupWarningOpts returns the engine option that emits one EventWarning per
// unpriced-model message when pipeline_started passes through the run's event
// handler, so the warning lands on the existing event stream (activity log,
// --json NDJSON and console) before any node executes (#627). Empty when there
// is no warning to emit or no event handler to carry it.
func startupWarningOpts(cfg Config, graph *pipeline.Graph, budget pipeline.BudgetLimits) []pipeline.EngineOption {
	warnings := unpricedCeilingWarnings(budget, graph, cfg.Subgraphs)
	if len(warnings) == 0 {
		return nil
	}
	if cfg.EventHandler == nil {
		// A library caller with no event handler would otherwise see nothing
		// (the sibling subscription-ceiling warning falls back the same way).
		for _, msg := range warnings {
			diag.Warnf("[tracker] %s", msg)
		}
		return nil
	}
	handler := emitWarningsAfterStart(warnings, cfg.EventHandler, cfg.BundleIdentity)
	return []pipeline.EngineOption{pipeline.WithPipelineEventHandler(handler)}
}

// emitWarningsAfterStart wraps next so that, once pipeline_started reaches it
// (and the run has a RunID), each message is emitted as an EventWarning. The
// started event is forwarded first so an activity-log handler opens its file
// before the warning is written.
func emitWarningsAfterStart(warnings []string, next pipeline.PipelineEventHandler, bundleIdentity string) pipeline.PipelineEventHandler {
	return pipeline.PipelineEventHandlerFunc(func(evt pipeline.PipelineEvent) {
		next.HandlePipelineEvent(evt)
		if evt.Type != pipeline.EventPipelineStarted {
			return
		}
		for _, msg := range warnings {
			next.HandlePipelineEvent(pipeline.PipelineEvent{
				Type:           pipeline.EventWarning,
				Timestamp:      time.Now(),
				RunID:          evt.RunID,
				Message:        msg,
				BundleIdentity: bundleIdentity,
			})
		}
	})
}

// unpricedCeilingWarnings returns one operator-facing message per distinct
// unpriced model pinned by an agent node (or the workflow default when no node
// pins one) across graph and its subgraphs, when an explicit cost ceiling is
// configured. Empty when there is no ceiling or every pinned model is priced or
// priced at $0 by design (custom-gateway provider, subscription usage label).
//
// Warn only: never an error. The ceiling stays inert for the model, but the run
// still starts (CLAUDE.md cost governance; #627 decision on record).
func unpricedCeilingWarnings(budget pipeline.BudgetLimits, graph *pipeline.Graph, subgraphs map[string]*pipeline.Graph) []string {
	if !dollarCeilingConfigured(budget, graph, subgraphs) {
		return nil
	}
	models := unpricedModelsForGraph(graph)
	for _, sg := range subgraphs {
		for _, m := range unpricedModelsForGraph(sg) {
			models = append(models, m)
		}
	}
	models = sortedDistinct(models)
	out := make([]string, 0, len(models))
	for _, model := range models {
		out = append(out, unpricedCeilingWarningMessage(model))
	}
	return out
}

// dollarCeilingConfigured reports whether the run carries any dollar ceiling:
// the resolved cost-cap budget (CLI --max-cost or the workflow's
// max_cost_cents), or a positive max_cost_usd on the graph or any node, in
// this graph or a subgraph. Reuses hasDollarCeiling so this and the sibling
// subscription-ceiling warning never disagree.
func dollarCeilingConfigured(budget pipeline.BudgetLimits, graph *pipeline.Graph, subgraphs map[string]*pipeline.Graph) bool {
	if graph != nil && hasDollarCeiling(budget, graph) {
		return true
	}
	for _, sg := range subgraphs {
		if sg != nil && hasDollarCeiling(pipeline.BudgetLimits{}, sg) {
			return true
		}
	}
	return false
}

// unpricedCeilingWarningMessage is the exact operator wording for one unpriced
// model under an explicit cost ceiling. Named separately so tests can pin it.
func unpricedCeilingWarningMessage(model string) string {
	return fmt.Sprintf(
		"model %q has no pricing entry: the cost ceiling will not bound usage priced at $0 for it. --max-tokens still bounds this run.",
		model,
	)
}

// unpricedModelDoctorWarning is the doctor detail wording for one unpriced
// model pinned by a workflow.
func unpricedModelDoctorWarning(model string) string {
	return fmt.Sprintf(
		"model %q has no pricing entry in the model catalog, so its usage is priced at $0 and an explicit cost ceiling cannot bound it; --max-tokens still bounds the run",
		model,
	)
}

// unpricedModelsForGraph returns the sorted distinct unpriced model names the
// graph's agent nodes will use (or the resolved workflow default when no node
// pins one). A model is skipped when its provider-aware pricing lookup says it
// is priced, a custom-gateway provider (openai-compat) or a subscription usage
// label (both priced at $0 by design), or when the model name is empty.
func unpricedModelsForGraph(graph *pipeline.Graph) []string {
	if graph == nil {
		return nil
	}
	var unpriced []string
	for _, pin := range graphModelPins(graph) {
		if pin.model == "" || llm.IsPricedForProvider(pin.provider, pin.model) {
			continue
		}
		unpriced = append(unpriced, pin.model)
	}
	return sortedDistinct(unpriced)
}

// graphModelPins returns the effective (provider, model) pairs for the graph's
// agent (codergen) nodes — direct node pins, parallel branch overrides
// (branch.<n>.llm_model / branch.<n>.llm_provider on the parallel node, which
// the parallel handler copies onto the target node clone at execution) and
// llm_fallbacks entries (graph default, then node override) — using
// AgentConfig's graph-default fallback. When no agent node yields a model, the
// workflow default (graph llm_model/llm_provider plus graph llm_fallbacks) is
// the resolved default and is returned instead.
func graphModelPins(graph *pipeline.Graph) []modelPin {
	seen := map[modelPin]bool{}
	var pins []modelPin
	for _, n := range graph.Nodes {
		if graphNodePinsModel(n) {
			cfg := n.AgentConfig(graph.Attrs)
			appendPin(&pins, seen, modelPin{provider: cfg.Provider, model: cfg.Model})
			appendFallbackPins(&pins, seen, cfg.Fallbacks)
		}
		appendBranchOverridePins(graph, n, &pins, seen)
	}
	if len(pins) > 0 {
		return pins
	}
	appendFallbackPins(&pins, seen, graph.Attrs["llm_fallbacks"])
	pins = append(pins, modelPin{provider: graph.Attrs["llm_provider"], model: graph.Attrs["llm_model"]})
	return pins
}

// appendBranchOverridePins collects model pins declared as branch.<n>.*
// overrides on a node. The parallel node names a target per branch and the
// parallel handler clones that target with the branch attrs copied onto it at
// execution, so each group's effective pin is resolved the same way: target
// attrs overlaid with the branch overrides, then AgentConfig's graph-default
// fallback (branch provider wins, else the target node's, else the graph's).
// Every branch.<n>.* group is scanned, including a group the runtime would not
// execute (a target-less group, a target not among the parallel node's edges,
// or a lower-index duplicate target). That can warn about a phantom model, which
// is the conservative direction: a warning about a non-running pin costs
// nothing, a missed warning about a running one costs a ceiling.
func appendBranchOverridePins(graph *pipeline.Graph, n *pipeline.Node, pins *[]modelPin, seen map[modelPin]bool) {
	for _, branchAttrs := range branchAttrGroups(n.Attrs) {
		if !branchGroupPinsModel(branchAttrs) {
			continue
		}
		cfg := (&pipeline.Node{Attrs: branchEffectiveAttrs(graph, branchAttrs)}).AgentConfig(graph.Attrs)
		appendPin(pins, seen, modelPin{provider: cfg.Provider, model: cfg.Model})
		appendFallbackPins(pins, seen, cfg.Fallbacks)
	}
}

// branchAttrGroups groups a node's branch.<n>.* attrs by branch index, in
// ascending index order for deterministic output.
func branchAttrGroups(attrs map[string]string) []map[string]string {
	indexed := map[int]map[string]string{}
	for key, val := range attrs {
		idx, attr, ok := pipeline.ParseBranchAttrKey(key)
		if !ok {
			continue
		}
		if indexed[idx] == nil {
			indexed[idx] = map[string]string{}
		}
		indexed[idx][attr] = val
	}
	out := make([]map[string]string, 0, len(indexed))
	for _, idx := range slices.Sorted(maps.Keys(indexed)) {
		out = append(out, indexed[idx])
	}
	return out
}

// branchGroupPinsModel reports whether a branch.<n>.* group overrides a model,
// provider, or fallback lane; a group that overrides none of them is already
// covered by the target node's own pin.
func branchGroupPinsModel(branchAttrs map[string]string) bool {
	return branchAttrs["llm_model"] != "" || branchAttrs["llm_provider"] != "" || branchAttrs["llm_fallbacks"] != ""
}

// branchEffectiveAttrs returns the target node's attrs overlaid with a
// branch.<n>.* group (minus its target key), mirroring applyBranchOverrides in
// the parallel handler. A group naming an unknown target falls back to the
// branch attrs alone.
func branchEffectiveAttrs(graph *pipeline.Graph, branchAttrs map[string]string) map[string]string {
	attrs := map[string]string{}
	if target := graph.Nodes[branchAttrs["target"]]; target != nil {
		maps.Copy(attrs, target.Attrs)
	}
	for k, v := range branchAttrs {
		if k != "target" {
			attrs[k] = v
		}
	}
	return attrs
}

// appendFallbackPins parses the raw llm_fallbacks attr (an ordered
// comma-separated "provider/model" list) and appends each well-formed lane as
// a pin. Malformed entries (no "/" or an empty side) are skipped, matching the
// codergen handler's parser.
func appendFallbackPins(pins *[]modelPin, seen map[modelPin]bool, raw string) {
	for _, part := range strings.Split(raw, ",") {
		provider, model, ok := strings.Cut(part, "/")
		provider = strings.TrimSpace(provider)
		model = strings.TrimSpace(model)
		if !ok || provider == "" || model == "" {
			continue
		}
		appendPin(pins, seen, modelPin{provider: provider, model: model})
	}
}

// appendPin adds pin to pins unless the model is empty or the pair is a
// duplicate.
func appendPin(pins *[]modelPin, seen map[modelPin]bool, pin modelPin) {
	if pin.model == "" || seen[pin] {
		return
	}
	seen[pin] = true
	*pins = append(*pins, pin)
}

// graphNodePinsModel reports whether a node is an agent node or carries a model
// pin. A start/exit node can be a bare agent (its handler becomes start/exit),
// so key off the model attrs and the codergen handler rather than Handler alone.
func graphNodePinsModel(n *pipeline.Node) bool {
	if n.Handler == "codergen" {
		return true
	}
	return n.Attrs["llm_model"] != "" || n.Attrs["llm_provider"] != ""
}

// sortedDistinct returns the sorted deduplicated union of the input slices.
func sortedDistinct(values []string) []string {
	set := make(map[string]bool, len(values))
	for _, v := range values {
		if v != "" {
			set[v] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}
