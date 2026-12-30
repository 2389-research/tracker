// ABOUTME: Restart-related records surfaced by Diagnose — restart-budget resets
// ABOUTME: (#643) and deterministic restart fail-fast aborts (#753/#769).
package tracker

import (
	"regexp"
	"strconv"
	"strings"
)

// RestartBudgetReset is one restart_budget_reset activity entry (#643): an
// enclosing loop header restarted and reset a nested target's per-target
// restart budget (and possibly its one-shot fallback latch). A reset is the
// engine working as designed, not a failure, so it raises no Suggestion; it is
// what lets an operator read "milestone loop advanced; TestMilestone budget
// reset" next to a later `max restarts exceeded` on that same target and know
// the exhaustion happened within ONE iteration.
type RestartBudgetReset struct {
	// NodeID is the nested restart target whose budget was reset.
	NodeID string `json:"node_id"`
	// ResetBy is the enclosing loop header whose restart triggered the reset.
	ResetBy string `json:"reset_by"`
	// PreviousCount is the per-target restart count before the reset (0 when
	// only the fallback latch was cleared).
	PreviousCount int `json:"previous_count"`
	// FallbackLatchCleared is true when the node's one-shot fallback latch was
	// re-armed by the same reset.
	FallbackLatchCleared bool `json:"fallback_latch_cleared,omitempty"`
}

// deterministicRestartLogPattern matches DeterministicRestartError.Error():
// "deterministic failure: <signature> repeated <K> times", optionally preceded
// by a wrapper prefix such as `subgraph "x" execution failed: ` (a child
// engine's terminal error is wrapped when it crosses a subgraph boundary). The
// greedy signature group keeps a failure detail that itself ends in "repeated N
// times" intact; the trailing count is the engine's.
var deterministicRestartLogPattern = regexp.MustCompile(`(?:^|: )deterministic failure: (.+) repeated (\d+) times$`)

// deterministicRestartObservation is the deterministic restart fail-fast
// (#753) recovered from the run's terminal `pipeline_failed` activity-log
// line: the repeated failure signature and its repeat count. The signature is
// "<nodeID>: <normalized failure detail>", so FailingNode names the node to fix.
type deterministicRestartObservation struct {
	Signature   string
	Repeated    int
	FailingNode string
}

// parseDeterministicRestartLog extracts the signature and repeat count from a
// terminal line's error/message text. ok is false for any other error text.
func parseDeterministicRestartLog(text string) (deterministicRestartObservation, bool) {
	m := deterministicRestartLogPattern.FindStringSubmatch(text)
	if m == nil {
		return deterministicRestartObservation{}, false
	}
	repeated, err := strconv.Atoi(m[2])
	if err != nil {
		return deterministicRestartObservation{}, false
	}
	node, _, hasNode := strings.Cut(m[1], ": ")
	if !hasNode {
		node = ""
	}
	return deterministicRestartObservation{Signature: m[1], Repeated: repeated, FailingNode: node}, true
}
