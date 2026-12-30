// ABOUTME: Aggregates session Disposition tokens for summed parallel-node SessionStats (#754).
// ABOUTME: An aggregate keeps a token only when every contributing session reported
// ABOUTME: the same non-empty value; disagreement or a missing token leaves it empty.
package handlers

import "github.com/2389-research/tracker/pipeline"

// dispositionAggregate folds branch stop-reason tokens into a parallel node's
// summed SessionStats (#754). The latch lives here rather than on
// pipeline.SessionStats so the exported stats struct stays a plain value type
// (no unexported field breaking external composite literals or DeepEqual).
type dispositionAggregate struct {
	started  bool
	value    string
	hasValue bool
	mismatch bool
}

// merge folds one contributing session's stop-reason token into the aggregate
// rule (#754): the aggregate Disposition equals that token only when every
// contributing session reports the same non-empty value. Any disagreement, or
// any contributor with an empty token, leaves it empty so a host never
// mistakes one session's stop reason for the sum's. Once mismatched, the
// aggregate stays empty. On the first call the latch is seeded from
// dst.Disposition, so a directly-set token is never overwritten by a
// contributor.
func (a *dispositionAggregate) merge(dst *pipeline.SessionStats, disposition string) {
	if !a.started {
		a.started = true
		a.value = dst.Disposition
		a.hasValue = dst.Disposition != ""
	}
	if a.mismatch {
		return
	}
	if !a.hasValue {
		if disposition == "" {
			a.mismatch = true
			return
		}
		a.hasValue = true
		a.value = disposition
		return
	}
	if disposition == "" || disposition != a.value {
		a.value = ""
		a.mismatch = true
	}
}
