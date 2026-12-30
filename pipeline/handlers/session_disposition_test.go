// ABOUTME: Tests that pipeline.SessionStats carries the #754 session stop-reason
// ABOUTME: token and that multi-session aggregates keep it only on full agreement.
package handlers

import (
	"testing"

	"github.com/2389-research/tracker/agent"
	"github.com/2389-research/tracker/pipeline"
)

func TestBuildSessionStatsCarriesDisposition(t *testing.T) {
	for _, d := range []agent.Disposition{
		agent.DispositionCompleted,
		agent.DispositionError,
		agent.DispositionEmptyResponse,
		agent.DispositionLoopDetected,
		agent.DispositionNodeCostExceeded,
		agent.DispositionNoProgress,
		agent.DispositionMaxTurns,
	} {
		stats := buildSessionStats(agent.SessionResult{SessionID: "sess-1", Disposition: d})
		if stats.Disposition != d.String() {
			t.Errorf("buildSessionStats(%v).Disposition = %q, want %q", d, stats.Disposition, d.String())
		}
	}

	t.Run("non-native session reports no disposition", func(t *testing.T) {
		stats := buildSessionStats(agent.SessionResult{Turns: 2, Provider: "claude-code"})
		if stats.Disposition != "" {
			t.Errorf("Disposition = %q, want empty: only the native session derives a stop reason", stats.Disposition)
		}
	})
}

func TestMergeSessionStatsDisposition(t *testing.T) {
	newDst := func() *pipeline.SessionStats {
		return &pipeline.SessionStats{ToolCalls: map[string]int{}}
	}
	merge := func(dst *pipeline.SessionStats, disposition *dispositionAggregate, token string) {
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: token}, disposition)
	}

	t.Run("all agree keeps the token", func(t *testing.T) {
		dst := newDst()
		var disp dispositionAggregate
		merge(dst, &disp, "completed")
		merge(dst, &disp, "completed")
		if dst.Disposition != "completed" {
			t.Errorf("Disposition = %q, want completed", dst.Disposition)
		}
	})

	t.Run("disagree leaves empty", func(t *testing.T) {
		dst := newDst()
		var disp dispositionAggregate
		merge(dst, &disp, "completed")
		merge(dst, &disp, "max_turns")
		if dst.Disposition != "" {
			t.Errorf("Disposition = %q, want empty when sessions disagree", dst.Disposition)
		}
	})

	t.Run("empty contributor leaves empty", func(t *testing.T) {
		dst := newDst()
		var disp dispositionAggregate
		merge(dst, &disp, "")
		merge(dst, &disp, "completed")
		if dst.Disposition != "" {
			t.Errorf("Disposition = %q, want empty when one contributor reports none", dst.Disposition)
		}
	})

	t.Run("disagreement stays empty after a matching later branch", func(t *testing.T) {
		dst := newDst()
		var disp dispositionAggregate
		merge(dst, &disp, "completed")
		merge(dst, &disp, "max_turns")
		merge(dst, &disp, "completed")
		if dst.Disposition != "" {
			t.Errorf("Disposition = %q, want empty (disagreement must stay sticky)", dst.Disposition)
		}
	})

	t.Run("pre-set destination token seeds the latch", func(t *testing.T) {
		dst := newDst()
		dst.Disposition = "completed"
		var disp dispositionAggregate
		merge(dst, &disp, "completed")
		if dst.Disposition != "completed" {
			t.Errorf("Disposition = %q, want completed: a pre-set token must seed the latch", dst.Disposition)
		}
		merge(dst, &disp, "max_turns")
		if dst.Disposition != "" {
			t.Errorf("Disposition = %q, want empty when a later branch disagrees with the seed", dst.Disposition)
		}
	})
}

func TestAggregateBranchStatsDisposition(t *testing.T) {
	same := aggregateBranchStats([]ParallelResult{
		{Stats: &pipeline.SessionStats{Disposition: "completed"}},
		{Stats: &pipeline.SessionStats{Disposition: "completed"}},
	})
	if same == nil || same.Disposition != "completed" {
		t.Fatalf("same-disposition aggregate = %+v, want completed", same)
	}

	mixed := aggregateBranchStats([]ParallelResult{
		{Stats: &pipeline.SessionStats{Disposition: "completed"}},
		{Stats: &pipeline.SessionStats{Disposition: "loop_detected"}},
	})
	if mixed == nil || mixed.Disposition != "" {
		t.Fatalf("mixed-disposition aggregate = %+v, want empty", mixed)
	}
}
