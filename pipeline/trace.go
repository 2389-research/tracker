// ABOUTME: Structured execution trace recording for pipeline runs.
// ABOUTME: Captures node execution timing, handler outcomes, edge selections, and errors.
package pipeline

import (
	"strings"
	"time"
)

// JailDegraded is the SessionStats.Jail value for a node attempt that ran
// with an UNJAILED Bash subprocess under writable_paths_mode: prefer (#648).
const JailDegraded = "degraded"

// SessionStats captures agent session metrics for a pipeline node.
// Only populated for codergen (LLM agent) nodes.
type SessionStats struct {
	Turns            int            `json:"turns"`
	ToolCalls        map[string]int `json:"tool_calls,omitempty"`
	TotalToolCalls   int            `json:"total_tool_calls"`
	FilesModified    []string       `json:"files_modified,omitempty"`
	FilesCreated     []string       `json:"files_created,omitempty"`
	Compactions      int            `json:"compactions"`
	LongestTurn      time.Duration  `json:"longest_turn"`
	CacheHits        int            `json:"cache_hits"`
	CacheMisses      int            `json:"cache_misses"`
	InputTokens      int            `json:"input_tokens"`
	OutputTokens     int            `json:"output_tokens"`
	TotalTokens      int            `json:"total_tokens"`
	CostUSD          float64        `json:"cost_usd"`
	ReasoningTokens  int            `json:"reasoning_tokens"`
	CacheReadTokens  int            `json:"cache_read_tokens"`
	CacheWriteTokens int            `json:"cache_write_tokens"`
	Provider         string         `json:"provider,omitempty"`
	// ProviderUsage splits this session's usage by the provider that served
	// it, when a failover lane served some turns (#702); the usage rollup then
	// files each part under its own provider. Nil when Provider served it all.
	ProviderUsage map[string]ProviderUsage `json:"provider_usage,omitempty"`
	// SessionCount is how many agent sessions these stats sum: a parallel
	// node's aggregate sums one per branch (#711). Zero means one.
	SessionCount int `json:"session_count,omitempty"`
	// Estimated is true when the token/cost numbers come from a heuristic
	// rather than metered usage (e.g. the ACP backend's rune-count
	// estimator). Downstream consumers — CLI summary, TUI header, tracker
	// diagnose — use this to mark provider rollups with an "(estimated)"
	// suffix so operators don't confuse approximate spend with metered
	// spend. EstimateSource names the heuristic (e.g. "acp-chars-heuristic")
	// and is reserved for future per-source reporting. Derived in
	// buildSessionStats from llm.Usage.Raw.
	Estimated      bool   `json:"estimated,omitempty"`
	EstimateSource string `json:"estimate_source,omitempty"`
	// Jail records a writable_paths enforcement degradation on this node's
	// attempt (#648): "degraded" when the node declared writable_paths_mode:
	// prefer and ran UNJAILED because the host cannot enforce Landlock.
	// Empty (omitted) on every other node, including fully-jailed ones, so
	// require-mode traces are unchanged.
	Jail string `json:"jail,omitempty"`
	// BreachVerify is the verify-on-breach result (#303): 0=not-run, 1=passed,
	// 2=failed. Mirrors agent.BreachVerifyState as an int so the trace JSON is
	// self-contained. Non-zero only on a turn-limit breach under guard policy.
	BreachVerify int `json:"breach_verify,omitempty"`
	// Disposition is the session's stop-reason token (#754) — the
	// agent.Disposition.String() value ("completed", "error",
	// "empty_response", "loop_detected", "node_cost_exceeded", "no_progress",
	// "max_turns"). Populated by buildSessionStats for native sessions only;
	// on an aggregate it is set only when every contributing session agrees
	// (the parallel handler's branch aggregate).
	Disposition string `json:"disposition,omitempty"`
}

// TraceEntry records the execution of a single pipeline node.
type TraceEntry struct {
	Timestamp   time.Time     `json:"timestamp"`
	NodeID      string        `json:"node_id"`
	HandlerName string        `json:"handler_name"`
	Status      string        `json:"status"`
	Duration    time.Duration `json:"duration"`
	EdgeTo      string        `json:"edge_to,omitempty"`
	Error       string        `json:"error,omitempty"`
	Stats       *SessionStats `json:"stats,omitempty"`
	// ChildUsage is the aggregated usage of a child run that executed under
	// this node (subgraph, manager_loop). Populated when the handler's
	// Outcome carries child-run totals so AggregateUsage can include them
	// in the parent's rollup. Omitted from JSON when nil.
	ChildUsage *UsageSummary `json:"child_usage,omitempty"`
	// WIPRef is the recoverable git ref (tag tracker/wip/<runID>/<nodeID>)
	// where this node's uncommitted work was preserved before the engine
	// routed away from a failure/exhaustion (#302). Empty when the tree was
	// clean or no git artifact adapter was configured.
	WIPRef string `json:"wip_ref,omitempty"`
}

// Trace captures the full execution history of a pipeline run.
type Trace struct {
	RunID     string       `json:"run_id"`
	Entries   []TraceEntry `json:"entries"`
	StartTime time.Time    `json:"start_time"`
	EndTime   time.Time    `json:"end_time"`
}

// AddEntry appends a trace entry to the trace log.
func (tr *Trace) AddEntry(entry TraceEntry) {
	tr.Entries = append(tr.Entries, entry)
}

// ProviderUsage is the per-provider rollup embedded in UsageSummary.
// Estimated is true when at least one contributing session reported
// heuristic-derived usage (e.g. the ACP rune-count estimator). A mixed
// bucket — some sessions metered, some estimated — still flags Estimated
// so the operator knows the total is not fully trustworthy.
type ProviderUsage struct {
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	ReasoningTokens  int     `json:"reasoning_tokens"`
	CacheReadTokens  int     `json:"cache_read_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	SessionCount     int     `json:"session_count"`
	Estimated        bool    `json:"estimated,omitempty"`
}

const unknownProvider = "unknown"

// UsageSummary aggregates token usage and cost across all pipeline nodes.
// Estimated is true when any contributing session was heuristic-derived.
// CLI / TUI / diagnose surfaces render the run total with an "~" or
// "(estimated)" marker when this is set, so operators don't interpret
// mixed metered+estimated totals as fully metered.
type UsageSummary struct {
	TotalInputTokens      int                      `json:"total_input_tokens"`
	TotalOutputTokens     int                      `json:"total_output_tokens"`
	TotalTokens           int                      `json:"total_tokens"`
	TotalCostUSD          float64                  `json:"total_cost_usd"`
	TotalReasoningTokens  int                      `json:"total_reasoning_tokens"`
	TotalCacheReadTokens  int                      `json:"total_cache_read_tokens"`
	TotalCacheWriteTokens int                      `json:"total_cache_write_tokens"`
	SessionCount          int                      `json:"session_count"`
	ProviderTotals        map[string]ProviderUsage `json:"provider_totals,omitempty"`
	Estimated             bool                     `json:"estimated,omitempty"`
}

// AggregateUsage sums token usage and cost from all trace entries with
// session stats and any child-run rollups. Child usage is folded in so that
// subgraph/manager_loop spend is visible in the parent's budget snapshots
// and CLI summaries rather than disappearing into the child engine's own
// trace. Without this fold, BudgetGuard evaluating on the parent's trace
// could never see child spend and --max-tokens / --max-cost would be
// silently non-binding for any node that runs a child pipeline.
func (tr *Trace) AggregateUsage() *UsageSummary {
	if tr == nil {
		return nil
	}
	s := &UsageSummary{ProviderTotals: make(map[string]ProviderUsage)}
	for _, e := range tr.Entries {
		if e.Stats != nil {
			foldStatsIntoSummary(s, e.Stats)
		}
		if e.ChildUsage != nil {
			foldChildUsageIntoSummary(s, e.ChildUsage)
		}
	}
	if s.SessionCount == 0 {
		return nil
	}
	return s
}

// foldStatsIntoSummary adds a single node's SessionStats to the running
// totals and its per-provider buckets: one, or one per provider in its
// ProviderUsage split when a failover lane served some turns (#702). Estimated propagates with
// OR semantics so any heuristic session "taints" both the provider bucket
// and the summary-level flag, letting downstream surfaces show an
// "(estimated)" marker on mixed metered+estimated runs.
func foldStatsIntoSummary(s *UsageSummary, stats *SessionStats) {
	s.TotalInputTokens += stats.InputTokens
	s.TotalOutputTokens += stats.OutputTokens
	s.TotalTokens += stats.TotalTokens
	s.TotalCostUSD += stats.CostUSD
	s.TotalReasoningTokens += stats.ReasoningTokens
	s.TotalCacheReadTokens += stats.CacheReadTokens
	s.TotalCacheWriteTokens += stats.CacheWriteTokens
	s.SessionCount += stats.sessions()
	if stats.Estimated {
		s.Estimated = true
	}

	for provider, part := range stats.providerParts() {
		s.ProviderTotals[provider] = s.ProviderTotals[provider].plus(part)
	}
}

// providerParts returns the session's usage by provider, one session each:
// its ProviderUsage split when one exists (#702), else all of it under
// Provider, or "unknown" when that is unset.
func (stats *SessionStats) providerParts() map[string]ProviderUsage {
	if len(stats.ProviderUsage) > 0 {
		return stats.ProviderUsage
	}
	provider := strings.TrimSpace(stats.Provider)
	if provider == "" {
		provider = unknownProvider
	}
	return map[string]ProviderUsage{provider: {
		InputTokens:      stats.InputTokens,
		OutputTokens:     stats.OutputTokens,
		TotalTokens:      stats.TotalTokens,
		CostUSD:          stats.CostUSD,
		ReasoningTokens:  stats.ReasoningTokens,
		CacheReadTokens:  stats.CacheReadTokens,
		CacheWriteTokens: stats.CacheWriteTokens,
		SessionCount:     stats.sessions(),
		Estimated:        stats.Estimated,
	}}
}

// sessions returns how many agent sessions stats sums: SessionCount, or one
// when it is unset.
func (stats *SessionStats) sessions() int {
	if stats.SessionCount > 0 {
		return stats.SessionCount
	}
	return 1
}

// AttributeBranches sets the provider attribution of stats, a parallel node's
// sum of its branches' stats (#711): SessionCount counts the branches'
// sessions, Provider is set when every branch names the same one provider,
// and ProviderUsage splits the usage when they differ. Branches that name no
// provider leave Provider and ProviderUsage unset, as before.
func (stats *SessionStats) AttributeBranches(branches []*SessionStats) {
	split := make(map[string]ProviderUsage)
	stats.SessionCount = 0
	for _, b := range branches {
		stats.SessionCount += b.sessions()
		for provider, part := range b.providerParts() {
			split[provider] = split[provider].plus(part)
		}
	}
	if len(split) > 1 {
		stats.ProviderUsage = split
		return
	}
	for provider := range split {
		if provider != unknownProvider {
			stats.Provider = provider
		}
	}
}

// plus returns p with q's counts added. Estimated ORs, so one estimated part
// marks the whole bucket.
func (p ProviderUsage) plus(q ProviderUsage) ProviderUsage {
	p.InputTokens += q.InputTokens
	p.OutputTokens += q.OutputTokens
	p.TotalTokens += q.TotalTokens
	p.CostUSD += q.CostUSD
	p.ReasoningTokens += q.ReasoningTokens
	p.CacheReadTokens += q.CacheReadTokens
	p.CacheWriteTokens += q.CacheWriteTokens
	p.SessionCount += q.SessionCount
	p.Estimated = p.Estimated || q.Estimated
	return p
}

// foldChildUsageIntoSummary adds a child run's pre-aggregated UsageSummary
// to the running totals, preserving per-provider attribution. SessionCount
// from the child contributes to the parent's SessionCount so rollups
// accurately reflect how many billable sessions participated. Estimated
// propagates with OR semantics (same rule as foldStatsIntoSummary) so a
// subgraph or manager_loop nesting estimated sessions taints the parent.
func foldChildUsageIntoSummary(s *UsageSummary, child *UsageSummary) {
	s.TotalInputTokens += child.TotalInputTokens
	s.TotalOutputTokens += child.TotalOutputTokens
	s.TotalTokens += child.TotalTokens
	s.TotalCostUSD += child.TotalCostUSD
	s.TotalReasoningTokens += child.TotalReasoningTokens
	s.TotalCacheReadTokens += child.TotalCacheReadTokens
	s.TotalCacheWriteTokens += child.TotalCacheWriteTokens
	s.SessionCount += child.SessionCount
	if child.Estimated {
		s.Estimated = true
	}

	for provider, cpu := range child.ProviderTotals {
		s.ProviderTotals[provider] = s.ProviderTotals[provider].plus(cpu)
	}
}

// CombineChildUsage folds one or more child-run usage summaries into a single
// aggregate, or returns nil when every input is nil. The parallel handler uses
// it to roll up ChildUsage from concurrent subgraph/manager_loop branches into
// one Outcome.ChildUsage, so the parent's Trace.AggregateUsage and BudgetGuard
// see nested child spend exactly once (issue #595) — the same vertical
// accounting channel subgraph and manager_loop already use for direct nesting.
func CombineChildUsage(children []*UsageSummary) *UsageSummary {
	var agg *UsageSummary
	for _, child := range children {
		if child == nil {
			continue
		}
		if agg == nil {
			agg = &UsageSummary{ProviderTotals: make(map[string]ProviderUsage)}
		}
		foldChildUsageIntoSummary(agg, child)
	}
	return agg
}

// AggregateToolCalls sums tool call counts from all trace entries with session stats.
func (t *Trace) AggregateToolCalls() map[string]int {
	if t == nil {
		return nil
	}
	calls := make(map[string]int)
	for _, entry := range t.Entries {
		if entry.Stats == nil {
			continue
		}
		for name, count := range entry.Stats.ToolCalls {
			calls[name] += count
		}
	}
	return calls
}
