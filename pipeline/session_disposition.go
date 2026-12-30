// ABOUTME: Aggregates session Disposition tokens for summed SessionStats (#754).
// ABOUTME: An aggregate keeps a token only when every contributing session reported
// ABOUTME: the same non-empty value; disagreement or a missing token leaves it empty.
package pipeline

// dispositionAggregate tracks whether the sessions merged into a SessionStats
// agree on one Disposition token. It is unexported (and ignored by JSON) so the
// exported stats shape stays a single string field.
type dispositionAggregate struct {
	seen     bool
	mismatch bool
}

// MergeDisposition folds one contributing session's stop-reason token into the
// aggregate rule (#754): the aggregate SessionStats.Disposition equals that
// token only when every contributing session reports the same non-empty value.
// Any disagreement, or any contributor with an empty token, leaves Disposition
// empty so a host never mistakes one session's stop reason for the sum's.
//
// mergeSessionStats calls this for every branch merged into a parallel node's
// stats; a single-session SessionStats sets Disposition directly.
func (stats *SessionStats) MergeDisposition(disposition string) {
	if stats.dispositionAgg.mismatch {
		return
	}
	if !stats.dispositionAgg.seen {
		stats.dispositionAgg.seen = true
		stats.Disposition = disposition
		return
	}
	if disposition == "" || stats.Disposition != disposition {
		stats.Disposition = ""
		stats.dispositionAgg.mismatch = true
	}
}
