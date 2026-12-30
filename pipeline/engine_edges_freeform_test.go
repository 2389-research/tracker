// ABOUTME: Tests for #721 — an unmatched freeform reply on a labeled human gate
// ABOUTME: routes only to an explicitly labeled "other" edge, never lexical target order.
package pipeline

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

func freeformGateGraph() *Graph {
	g := NewGraph("freeform_other")
	g.AddNode(&Node{ID: "start", Shape: "Mdiamond"})
	g.AddNode(&Node{ID: "Gate", Shape: "hexagon", Attrs: map[string]string{"mode": "freeform"}})
	g.AddNode(&Node{ID: "Commit", Shape: "box"})
	g.AddNode(&Node{ID: "Discard", Shape: "box"})
	g.AddNode(&Node{ID: "MakeChange", Shape: "box"})
	g.AddNode(&Node{ID: "end", Shape: "Msquare"})
	g.AddEdge(&Edge{From: "start", To: "Gate"})
	g.AddEdge(&Edge{From: "Gate", To: "Commit", Label: "approve"})
	g.AddEdge(&Edge{From: "Gate", To: "Discard", Label: "reject"})
	g.AddEdge(&Edge{From: "Gate", To: "MakeChange", Label: "revise"})
	g.AddEdge(&Edge{From: "Commit", To: "end"})
	g.AddEdge(&Edge{From: "Discard", To: "end"})
	g.AddEdge(&Edge{From: "MakeChange", To: "end"})
	return g
}

func runGateWithOutcome(t *testing.T, g *Graph, outcome Outcome) ([]string, []PipelineEvent, error) {
	t.Helper()
	var mu sync.Mutex
	var events []PipelineEvent
	handler := PipelineEventHandlerFunc(func(evt PipelineEvent) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})
	reg := newTestRegistryWithOutcomes(map[string]Outcome{"Gate": outcome})
	engine := NewEngine(g, reg, WithPipelineEventHandler(handler))
	res, err := engine.Run(context.Background())
	var path []string
	if res != nil && res.Trace != nil {
		for _, e := range res.Trace.Entries {
			path = append(path, e.NodeID)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return path, append([]PipelineEvent(nil), events...), err
}

func runFreeformGate(t *testing.T, g *Graph) ([]string, []PipelineEvent, error) {
	t.Helper()
	return runGateWithOutcome(t, g, Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{
		ContextKeyHumanResponse: "please break the commit into smaller pieces",
	}})
}

func addOtherTarget(g *Graph) {
	g.AddNode(&Node{ID: "ZOther", Shape: "box"})
	g.AddEdge(&Edge{From: "ZOther", To: "end"})
}

func TestSelectEdge_UnmatchedFreeform_UsesOtherEdge(t *testing.T) {
	g := freeformGateGraph()
	addOtherTarget(g)
	// The explicit "other" edge targets ZOther, which sorts after Commit so the
	// old lexical fallback would have selected Commit instead.
	g.AddEdge(&Edge{From: "Gate", To: "ZOther", Label: "other"})
	path, events, err := runFreeformGate(t, g)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	joined := strings.Join(path, ",")
	if !strings.Contains(joined, "ZOther") {
		t.Fatalf("path = %v, want the edge labeled other (ZOther)", path)
	}
	if strings.Contains(joined, "Commit") {
		t.Fatalf("path = %v, must not fall back to lexically first target Commit", path)
	}
	edges := findEvents(events, EventDecisionEdge)
	var gateEdge *DecisionDetail
	for _, evt := range edges {
		if evt.NodeID == "Gate" && evt.Decision != nil {
			gateEdge = evt.Decision
			break
		}
	}
	if gateEdge == nil || gateEdge.EdgeTo != "ZOther" || gateEdge.EdgePriority != EdgePriorityOther {
		t.Fatalf("gate decision = %+v, want Gate -> ZOther via %s", gateEdge, EdgePriorityOther)
	}
	fts := findEvents(events, EventConditionalFallthrough)
	if len(fts) != 1 {
		t.Fatalf("conditional_fallthrough events = %d, want 1", len(fts))
	}
	if fts[0].NodeID != "Gate" || fts[0].Decision == nil || fts[0].Decision.EdgeTo != "ZOther" || fts[0].Decision.EdgePriority != EdgePriorityOther {
		t.Errorf("fallthrough event = %+v, want Gate -> ZOther via %s", fts[0], EdgePriorityOther)
	}
}

func TestSelectEdge_UnmatchedFreeform_NoOtherFailsWithoutLexicalFallback(t *testing.T) {
	g := freeformGateGraph()
	path, events, err := runFreeformGate(t, g)
	if err == nil {
		t.Fatalf("expected failure when no other edge is declared, got path %v", path)
	}
	var nm *noMatchingEdgesError
	if !errors.As(err, &nm) {
		t.Errorf("error %v is %T, want *noMatchingEdgesError", err, err)
	}
	if !strings.Contains(err.Error(), "Gate") {
		t.Errorf("error %q should name the gate", err)
	}
	if !strings.Contains(err.Error(), "other") {
		t.Errorf("error %q should mention the missing other edge", err)
	}
	for _, id := range path {
		if id == "Commit" || id == "Discard" || id == "MakeChange" {
			t.Fatalf("unmatched freeform routed to %q instead of failing; path = %v", id, path)
		}
	}
	fts := findEvents(events, EventConditionalFallthrough)
	if len(fts) != 1 {
		t.Fatalf("conditional_fallthrough events = %d, want 1", len(fts))
	}
	if fts[0].NodeID != "Gate" || fts[0].Decision == nil || fts[0].Decision.EdgeTo != "" {
		t.Errorf("fallthrough event = %+v, want Gate with no edge target", fts[0])
	}
	// The gate's outcome is still success, so this failure must still finalize
	// like a dead-ended failed node: a stage_failed event and a non-nil result
	// carrying the trace (the resume hint needs it). Codex #752 review.
	failed := findEvents(events, EventStageFailed)
	if len(failed) != 1 || failed[0].NodeID != "Gate" {
		t.Errorf("stage_failed events = %+v, want 1 on Gate", failed)
	}
}

// #721 follow-up: the freeform mode may come from a stylesheet or a graph
// variable, so the graph node's raw mode attr is not "freeform"; the handler
// marks the outcome from its resolved config and routing still protects it.
func TestSelectEdge_UnmatchedFreeform_ResolvedModeNotOnGraphNode(t *testing.T) {
	g := freeformGateGraph()
	g.Nodes["Gate"].Attrs = map[string]string{"mode": "$gate_mode"}
	addOtherTarget(g)
	g.AddEdge(&Edge{From: "Gate", To: "ZOther", Label: "other"})
	path, events, err := runGateWithOutcome(t, g, Outcome{
		Status:         OutcomeSuccess,
		FreeformReply:  true,
		ContextUpdates: map[string]string{ContextKeyHumanResponse: "typed text"},
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if !strings.Contains(strings.Join(path, ","), "ZOther") {
		t.Fatalf("path = %v, want the other edge on a gate whose mode was resolved", path)
	}
	fts := findEvents(events, EventConditionalFallthrough)
	if len(fts) != 1 || fts[0].Decision == nil || fts[0].Decision.EdgePriority != EdgePriorityOther {
		t.Fatalf("fallthrough = %+v, want one routed by %s", fts, EdgePriorityOther)
	}
}

func TestSelectEdge_UnmatchedFreeform_OtherLabelCaseAndChoice(t *testing.T) {
	tests := []struct {
		name string
		edge Edge
	}{
		{name: "case-insensitive label", edge: Edge{From: "Gate", To: "ZOther", Label: " OTHER "}},
		{name: "choice routing key", edge: Edge{From: "Gate", To: "ZOther", Label: "fallback", Choice: "Other"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := freeformGateGraph()
			addOtherTarget(g)
			e := tc.edge
			g.AddEdge(&e)
			_, events, err := runFreeformGate(t, g)
			if err != nil {
				t.Fatalf("run failed: %v", err)
			}
			fts := findEvents(events, EventConditionalFallthrough)
			if len(fts) != 1 || fts[0].Decision == nil || fts[0].Decision.EdgeTo != "ZOther" || fts[0].Decision.EdgePriority != EdgePriorityOther {
				t.Fatalf("fallthrough = %+v, want Gate -> ZOther via %s", fts, EdgePriorityOther)
			}
		})
	}
}

func TestSelectEdge_UnmatchedFreeform_GuardedOtherIsNotTaken(t *testing.T) {
	g := freeformGateGraph()
	addOtherTarget(g)
	g.AddEdge(&Edge{From: "Gate", To: "ZOther", Label: "other", Condition: "ctx.outcome = fail"})
	path, events, err := runFreeformGate(t, g)
	if err == nil {
		t.Fatalf("expected failure, got path %v", path)
	}
	for _, id := range path {
		if id == "ZOther" {
			t.Fatalf("guarded other edge was taken; path = %v", path)
		}
	}
	fts := findEvents(events, EventConditionalFallthrough)
	if len(fts) != 1 || fts[0].Decision == nil || fts[0].Decision.EdgeTo != "" {
		t.Fatalf("fallthrough = %+v, want failure with no selected edge", fts)
	}
	if len(fts[0].Decision.ConditionsTried) != 1 {
		t.Errorf("conditions tried = %v, want the false guarded other edge", fts[0].Decision.ConditionsTried)
	}
}

func TestSelectEdge_UnmatchedFreeform_MatchedLabelStillWins(t *testing.T) {
	g := freeformGateGraph()
	addOtherTarget(g)
	g.AddEdge(&Edge{From: "Gate", To: "ZOther", Label: "other"})
	path, events, err := runGateWithOutcome(t, g, Outcome{
		Status:         OutcomeSuccess,
		PreferredLabel: "revise",
		ContextUpdates: map[string]string{ContextKeyHumanResponse: "revise"},
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if !strings.Contains(strings.Join(path, ","), "MakeChange") || strings.Contains(strings.Join(path, ","), "ZOther") {
		t.Fatalf("path = %v, want matched revise label -> MakeChange, not other", path)
	}
	if fts := findEvents(events, EventConditionalFallthrough); len(fts) != 0 {
		t.Fatalf("matched label emitted conditional_fallthrough: %+v", fts)
	}
}

func TestSelectEdge_TimeoutFailure_DoesNotRouteToOther(t *testing.T) {
	g := NewGraph("freeform_timeout_fail")
	g.AddNode(&Node{ID: "start", Shape: "Mdiamond"})
	g.AddNode(&Node{ID: "Gate", Shape: "hexagon", Attrs: map[string]string{"mode": "freeform", "fallback_target": "Rescue"}})
	for _, id := range []string{"Commit", "Discard", "MakeChange", "ZOther", "Rescue", "end"} {
		shape := "box"
		if id == "end" {
			shape = "Msquare"
		}
		g.AddNode(&Node{ID: id, Shape: shape})
	}
	g.AddEdge(&Edge{From: "start", To: "Gate"})
	// Conditions all false force the failure cascade; the other edge is also
	// conditional so only a correct failure early-return reaches Rescue.
	for _, edge := range []*Edge{
		{From: "Gate", To: "Commit", Label: "approve", Condition: `ctx.human_response = __never__`},
		{From: "Gate", To: "Discard", Label: "reject", Condition: `ctx.human_response = __never__`},
		{From: "Gate", To: "MakeChange", Label: "revise", Condition: `ctx.human_response = __never__`},
		{From: "Gate", To: "ZOther", Label: "other", Condition: `ctx.human_response = __never__`},
		{From: "Commit", To: "end"},
		{From: "Discard", To: "end"},
		{From: "MakeChange", To: "end"},
		{From: "ZOther", To: "end"},
		{From: "Rescue", To: "end"},
	} {
		g.AddEdge(edge)
	}
	path, events, err := runGateWithOutcome(t, g, Outcome{
		Status:         OutcomeFail,
		ContextUpdates: map[string]string{ContextKeyHumanResponse: "timed out"},
	})
	if err != nil {
		t.Fatalf("failure cascade should route to Rescue, got err %v path %v", err, path)
	}
	if !strings.Contains(strings.Join(path, ","), "Rescue") {
		t.Fatalf("path = %v, want failure cascade to Rescue", path)
	}
	if strings.Contains(strings.Join(path, ","), "ZOther") {
		t.Fatalf("failed gate routed to other; path = %v", path)
	}
	if fts := findEvents(events, EventConditionalFallthrough); len(fts) == 0 {
		t.Error("want fallback conditional_fallthrough event")
	}
}

func TestSelectEdge_NonFreeformGateWithLabeledEdges_NotUnmatchedFreeform(t *testing.T) {
	tests := []struct {
		name string
		mode string
	}{
		{name: "interview with stale response summary", mode: "interview"},
		{name: "choice with stale human response", mode: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := freeformGateGraph()
			attrs := map[string]string{}
			if tc.mode != "" {
				attrs["mode"] = tc.mode
			}
			g.Nodes["Gate"].Attrs = attrs
			_, events, err := runGateWithOutcome(t, g, Outcome{
				Status: OutcomeSuccess,
				ContextUpdates: map[string]string{
					ContextKeyHumanResponse:      "unrelated earlier response",
					ContextKeySuggestedNextNodes: "Discard",
				},
			})
			if err != nil {
				t.Fatalf("non-freeform gate was misrouted as unmatched freeform: %v", err)
			}
			if fts := findEvents(events, EventConditionalFallthrough); len(fts) != 0 {
				t.Fatalf("non-freeform gate emitted conditional_fallthrough: %+v", fts)
			}
		})
	}
}

func TestSelectEdge_UnmatchedInterviewFreeformFallback(t *testing.T) {
	tests := []struct {
		name     string
		addOther bool
		wantPath string
		wantErr  bool
	}{
		{name: "without other fails without lexical fallback", addOther: false, wantErr: true},
		{name: "with other routes to other", addOther: true, wantPath: "ZOther"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := freeformGateGraph()
			// Zero-question interview gates fall back to freeform input while
			// keeping mode="interview" on the node.
			g.Nodes["Gate"].Attrs = map[string]string{"mode": "interview"}
			if tc.addOther {
				addOtherTarget(g)
				g.AddEdge(&Edge{From: "Gate", To: "ZOther", Label: "other"})
			}
			path, events, err := runGateWithOutcome(t, g, Outcome{
				Status:        OutcomeSuccess,
				FreeformReply: true,
				ContextUpdates: map[string]string{
					ContextKeyHumanResponse: "unmatched freeform fallback reply",
				},
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected failure, got path %v", path)
				}
				if !strings.Contains(err.Error(), "Gate") || !strings.Contains(err.Error(), "other") {
					t.Errorf("error %q should name the gate and the missing other edge", err)
				}
				for _, id := range path {
					if id == "Commit" || id == "Discard" || id == "MakeChange" {
						t.Fatalf("interview fallback routed to %q instead of failing; path = %v", id, path)
					}
				}
			} else {
				if err != nil {
					t.Fatalf("run failed: %v", err)
				}
				if !strings.Contains(strings.Join(path, ","), tc.wantPath) {
					t.Fatalf("path = %v, want %s", path, tc.wantPath)
				}
				if strings.Contains(strings.Join(path, ","), "Commit") {
					t.Fatalf("path = %v, must not fall back to lexically first target Commit", path)
				}
			}
			fts := findEvents(events, EventConditionalFallthrough)
			if len(fts) != 1 || fts[0].NodeID != "Gate" || fts[0].Decision == nil {
				t.Fatalf("fallthrough events = %+v, want 1 on Gate with decision", fts)
			}
			if tc.wantErr {
				if fts[0].Decision.EdgeTo != "" {
					t.Errorf("fallthrough EdgeTo = %q, want empty", fts[0].Decision.EdgeTo)
				}
			} else if fts[0].Decision.EdgeTo != tc.wantPath || fts[0].Decision.EdgePriority != EdgePriorityOther {
				t.Errorf("fallthrough = %+v, want Gate -> %s via %s", fts[0].Decision, tc.wantPath, EdgePriorityOther)
			}
		})
	}
}
