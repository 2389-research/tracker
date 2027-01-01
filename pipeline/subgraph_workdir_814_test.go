// ABOUTME: Tests for subgraph working_dir validation (#814) — the attribute
// ABOUTME: keeps the existing tool working_dir safety rules, no wider escape.
package pipeline

import (
	"context"
	"testing"
)

// TestSubgraph_RejectsUnsafeWorkingDir pins that a subgraph node's working_dir
// is held to the same attribute-level rules as a tool node's working_dir:
// shell metacharacters and path traversal are rejected before the child runs.
func TestSubgraph_RejectsUnsafeWorkingDir(t *testing.T) {
	subGraph := NewGraph("sub")
	subGraph.AddNode(&Node{ID: "sub_s", Shape: "Mdiamond"})
	subGraph.AddNode(&Node{ID: "sub_step", Shape: "box"})
	subGraph.AddNode(&Node{ID: "sub_e", Shape: "Msquare"})
	subGraph.AddEdge(&Edge{From: "sub_s", To: "sub_step"})
	subGraph.AddEdge(&Edge{From: "sub_step", To: "sub_e"})

	reg := newTestRegistry()
	h := NewSubgraphHandler(map[string]*Graph{"child": subGraph}, reg, nil, nil)

	for _, wd := range []string{"../escape", "bad;rm -rf", "$(pwd)"} {
		node := &Node{
			ID: "sg", Shape: "tab",
			Attrs: map[string]string{"subgraph_ref": "child", "working_dir": wd},
		}
		outcome, err := h.Execute(context.Background(), node, NewPipelineContext())
		if err == nil {
			t.Fatalf("working_dir %q accepted; want a validation error", wd)
		}
		if outcome.Status != OutcomeFail {
			t.Errorf("working_dir %q outcome status = %q, want fail", wd, outcome.Status)
		}
	}
}
