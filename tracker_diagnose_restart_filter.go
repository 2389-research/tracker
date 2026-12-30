// ABOUTME: Precedence filter for deterministic-restart suggestions (#769): drop
// ABOUTME: the generic retry_pattern advice for a node the fail-fast aborted.
package tracker

import "slices"

// dropDeterministicRetryPatterns removes the generic identical-retry advice
// for nodes whose repeated failure the deterministic restart fail-fast turned
// into a terminal abort (#769), so the specific deterministic-restart
// suggestion leads. A no-op when no deterministic restart was observed.
func dropDeterministicRetryPatterns(out []Suggestion, anomalies runtimeAnomalies) []Suggestion {
	if len(anomalies.DeterministicRestarts) == 0 {
		return out
	}
	aborted := make(map[string]bool, len(anomalies.DeterministicRestarts))
	for _, dr := range anomalies.DeterministicRestarts {
		if dr.FailingNode != "" {
			aborted[dr.FailingNode] = true
		}
	}
	return slices.DeleteFunc(out, func(sg Suggestion) bool {
		return sg.Kind == SuggestionRetryPattern && aborted[sg.NodeID]
	})
}
