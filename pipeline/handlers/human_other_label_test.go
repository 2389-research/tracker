// ABOUTME: Tests that the reserved `other` edge (#801) is hidden from the choices
// ABOUTME: and options offered to a responder, while routing still reaches it.
package handlers

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/2389-research/tracker/pipeline"
)

// gateWithOtherGraph is a freeform gate with a default, a label edge, and the
// reserved `other` route (plus a guarded label edge sharing the other target,
// as in the built-in workflows).
func gateWithOtherGraph() *pipeline.Graph {
	g := pipeline.NewGraph("other")
	g.AddNode(&pipeline.Node{ID: "ReviewDiff", Shape: "hexagon", Label: "Review the diff",
		Attrs: map[string]string{"mode": "freeform", "default_choice": "approve"}})
	g.AddNode(&pipeline.Node{ID: "Commit", Shape: "box"})
	g.AddNode(&pipeline.Node{ID: "AskRevision", Shape: "box"})
	g.AddEdge(&pipeline.Edge{From: "ReviewDiff", To: "Commit", Label: "approve"})
	g.AddEdge(&pipeline.Edge{From: "ReviewDiff", To: "AskRevision", Label: "revise",
		Condition: "ctx.preferred_label = revise"})
	g.AddEdge(&pipeline.Edge{From: "ReviewDiff", To: "AskRevision", Label: "other"})
	return g
}

func TestCollectEdgeLabels_ExcludesReservedOther(t *testing.T) {
	g := gateWithOtherGraph()
	if got := collectEdgeLabels(g, "ReviewDiff"); !slices.Equal(got, []string{"approve", "revise"}) {
		t.Errorf("collectEdgeLabels = %v, want [approve revise] (no other)", got)
	}

	// Matching is case-insensitive and trimmed, like findOtherEdge.
	for _, spelling := range []string{"other", "Other", " OTHER "} {
		g2 := pipeline.NewGraph("case")
		g2.AddNode(&pipeline.Node{ID: "G", Shape: "hexagon", Attrs: map[string]string{"mode": "freeform"}})
		g2.AddNode(&pipeline.Node{ID: "A", Shape: "box"})
		g2.AddNode(&pipeline.Node{ID: "B", Shape: "box"})
		g2.AddEdge(&pipeline.Edge{From: "G", To: "A", Label: "approve"})
		g2.AddEdge(&pipeline.Edge{From: "G", To: "B", Label: spelling})
		if got := collectEdgeLabels(g2, "G"); !slices.Equal(got, []string{"approve"}) {
			t.Errorf("collectEdgeLabels with label %q = %v, want [approve]", spelling, got)
		}
	}
}

func TestGateOpened_ExcludesReservedOther(t *testing.T) {
	g := gateWithOtherGraph()
	rec := &gateAwareRecorder{}
	gate := openedGate(t, g, "ReviewDiff", rec)

	if gate.Default != "approve" {
		t.Errorf("Default = %q, want approve", gate.Default)
	}
	wantOpts := []pipeline.GateOption{
		{Label: "approve", Target: "Commit", Default: true, Meaning: pipeline.GateMeaningApprove},
		{Label: "revise", Target: "AskRevision"},
	}
	if !reflect.DeepEqual(gate.Options, wantOpts) {
		t.Errorf("Options =\n%+v\nwant\n%+v", gate.Options, wantOpts)
	}
	if got := []string{"approve", "revise"}; !slices.Equal(gate.Choices, got) {
		t.Errorf("Choices = %v, want %v", gate.Choices, got)
	}
	// GateInfo carries the same filtered options and default.
	if rec.info.Default != gate.Default || !reflect.DeepEqual(rec.info.Options, gate.Options) {
		t.Errorf("GateInfo Default/Options = %q/%+v, want %q/%+v", rec.info.Default, rec.info.Options, gate.Default, gate.Options)
	}
}

func TestHumanGate_PauseRecordExcludesReservedOther(t *testing.T) {
	g := gateWithOtherGraph()
	h := NewHumanHandler(NewPausingInterviewer(nil), g)
	_, err := h.Execute(context.Background(), g.Nodes["ReviewDiff"], pipeline.NewPipelineContext())
	rec := pausedGateOf(t, err)

	if rec.Mode != "freeform" {
		t.Fatalf("Mode = %q, want freeform", rec.Mode)
	}
	if !slices.Equal(rec.Choices, []string{"approve", "revise"}) {
		t.Errorf("paused Choices = %v, want [approve revise] (no other)", rec.Choices)
	}
	if rec.Default != "approve" {
		t.Errorf("paused Default = %q, want approve", rec.Default)
	}
}

// Hiding the reserved `other` from the choices does not change routing: a
// picked label still matches (the guarded edge), and a typed "other" still
// matches the reserved edge label. An unmatched reply still routes to the
// `other` edge through findOtherEdge (pipeline/engine_edges_freeform_test.go).
func TestHumanGate_OtherHiddenButStillMatched(t *testing.T) {
	g := gateWithOtherGraph()
	node := g.Nodes["ReviewDiff"]
	if got := matchFreeformLabel(g, node, "revise"); got != "revise" {
		t.Errorf("matchFreeformLabel(revise) = %q, want revise", got)
	}
	if got := matchFreeformLabel(g, node, "other"); got != "other" {
		t.Errorf("matchFreeformLabel(other) = %q, want other", got)
	}
}
