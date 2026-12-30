// ABOUTME: Budget-limit defaults read from workflow-level graph attrs when a
// ABOUTME: Config field is zero; attr parsing moved to internal/attrs (#450).
package tracker

import (
	"github.com/2389-research/tracker/internal/attrs"
	"github.com/2389-research/tracker/pipeline"
)

// ResolveBudgetLimits fills any zero field on cfg from the matching
// workflow-level default in graph.Attrs. Config values take precedence —
// the graph attrs are only consulted for fields the caller left unset.
// Returns the original cfg unchanged if graph is nil or has no attrs.
//
// The graph-level keys consulted are max_total_tokens, max_cost_cents,
// max_wall_time, and stall_timeout, which the dippin adapter writes from
// WorkflowDefaults fields in v0.21.0+.
//
// Exported so the tracker CLI can merge its --max-* flag values with
// workflow defaults without re-implementing the same logic.
func ResolveBudgetLimits(cfg pipeline.BudgetLimits, graph *pipeline.Graph) pipeline.BudgetLimits {
	if graph == nil || len(graph.Attrs) == 0 {
		return cfg
	}
	if cfg.MaxTotalTokens == 0 {
		cfg.MaxTotalTokens = attrs.PositiveInt(graph.Attrs, "max_total_tokens")
	}
	if cfg.MaxCostCents == 0 {
		cfg.MaxCostCents = attrs.PositiveInt(graph.Attrs, "max_cost_cents")
	}
	if cfg.MaxWallTime == 0 {
		cfg.MaxWallTime = attrs.PositiveDuration(graph.Attrs, "max_wall_time")
	}
	if cfg.StallTimeout == 0 {
		cfg.StallTimeout = attrs.PositiveDuration(graph.Attrs, "stall_timeout")
	}
	// Opt-in sleep-awareness (#422). A bool can't use the == 0 zero gate, so a
	// Config value of true wins; otherwise consult the attr. A malformed bool
	// falls through to the default (off) — it does not silently mis-enable.
	if !cfg.SleepAware {
		cfg.SleepAware = attrs.Bool(graph.Attrs, "sleep_aware_budget")
	}
	return cfg
}
