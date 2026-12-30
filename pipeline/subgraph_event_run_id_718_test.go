// ABOUTME: Regression guard for issue #718 — pipeline events emitted from nodes
// ABOUTME: inside a subgraph must carry the parent run's run_id, not an id the
// ABOUTME: child engine minted on its own.
package pipeline

import (
	"context"
	"testing"
)

// TestSubgraph_ChildEventsCarryParentRunID pins #718: a subgraph child engine
// inherits the parent's run identity in its context (#657), but its runState
// still minted a fresh runID, so every event from a child node carried that
// fresh id. Anything grouping a run's events by run_id missed all subgraph
// events. The child's node events (NodeID prefixed "<sg>/" by the scoped
// handler) must carry the parent run's id.
func TestSubgraph_ChildEventsCarryParentRunID(t *testing.T) {
	subGraph := NewGraph("sub")
	subGraph.AddNode(&Node{ID: "sub_s", Shape: "Mdiamond", Label: "SubStart"})
	subGraph.AddNode(&Node{ID: "sub_probe", Shape: "box", Label: "Probe"})
	subGraph.AddNode(&Node{ID: "sub_end", Shape: "Msquare", Label: "SubEnd"})
	subGraph.AddEdge(&Edge{From: "sub_s", To: "sub_probe"})
	subGraph.AddEdge(&Edge{From: "sub_probe", To: "sub_end"})

	reg := newTestRegistry()
	reg.Register(&testHandler{name: "codergen", executeFn: func(_ context.Context, _ *Node, _ *PipelineContext) (Outcome, error) {
		return Outcome{Status: OutcomeSuccess}, nil
	}})
	var events []PipelineEvent
	handler := PipelineEventHandlerFunc(func(evt PipelineEvent) { events = append(events, evt) })
	reg.Register(&testHandler{
		name:      "subgraph",
		executeFn: NewSubgraphHandler(map[string]*Graph{"child": subGraph}, reg, handler, nil).Execute,
	})

	g := NewGraph("parent")
	g.AddNode(&Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	g.AddNode(&Node{ID: "sg", Shape: "tab", Label: "SubgraphNode", Attrs: map[string]string{"subgraph_ref": "child"}})
	g.AddNode(&Node{ID: "end", Shape: "Msquare", Label: "End"})
	g.AddEdge(&Edge{From: "s", To: "sg"})
	g.AddEdge(&Edge{From: "sg", To: "end"})

	res, err := NewEngine(g, reg, WithArtifactDir(t.TempDir()), WithPipelineEventHandler(handler)).Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.RunID == "" {
		t.Fatal("parent run id is empty")
	}

	childEvents := 0
	for _, evt := range events {
		if len(evt.NodeID) >= 3 && evt.NodeID[:3] == "sg/" {
			childEvents++
			if evt.RunID != res.RunID {
				t.Errorf("child event %s (%s) carries run_id %q, want parent's %q (issue #718)", evt.Type, evt.NodeID, evt.RunID, res.RunID)
			}
		} else if evt.RunID != "" && evt.RunID != res.RunID {
			t.Errorf("parent event %s (%s) carries run_id %q, want parent's %q", evt.Type, evt.NodeID, evt.RunID, res.RunID)
		}
	}
	if childEvents == 0 {
		t.Fatal("no subgraph child events observed; the child action surface was not exercised")
	}
}
