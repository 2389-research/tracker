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
		stats := buildSessionStats(agent.SessionResult{Disposition: d})
		if stats.Disposition != d.String() {
			t.Errorf("buildSessionStats(%v).Disposition = %q, want %q", d, stats.Disposition, d.String())
		}
	}
}

func TestMergeSessionStatsDisposition(t *testing.T) {
	newDst := func() *pipeline.SessionStats {
		return &pipeline.SessionStats{ToolCalls: map[string]int{}}
	}

	t.Run("all agree keeps the token", func(t *testing.T) {
		dst := newDst()
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "completed"})
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "completed"})
		if dst.Disposition != "completed" {
			t.Errorf("Disposition = %q, want completed", dst.Disposition)
		}
	})

	t.Run("disagree leaves empty", func(t *testing.T) {
		dst := newDst()
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "completed"})
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "max_turns"})
		if dst.Disposition != "" {
			t.Errorf("Disposition = %q, want empty when sessions disagree", dst.Disposition)
		}
	})

	t.Run("empty contributor leaves empty", func(t *testing.T) {
		dst := newDst()
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: ""})
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "completed"})
		if dst.Disposition != "" {
			t.Errorf("Disposition = %q, want empty when one contributor reports none", dst.Disposition)
		}
	})

	t.Run("disagreement stays empty after a matching later branch", func(t *testing.T) {
		dst := newDst()
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "completed"})
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "max_turns"})
		mergeSessionStats(dst, &pipeline.SessionStats{Disposition: "completed"})
		if dst.Disposition != "" {
			t.Errorf("Disposition = %q, want empty (disagreement must stay sticky)", dst.Disposition)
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
