// ABOUTME: Tests that Engine.emit stamps the engine's run id onto events that
// ABOUTME: omit RunID, and that a real run publishes its id before emitting (#821).
package pipeline

import (
	"context"
	"testing"
)

// TestEngineEmit_StampsRunIDWhenEmpty pins #821: an event emitted without an
// explicit RunID carries the engine's run id, while an explicit RunID is kept.
func TestEngineEmit_StampsRunIDWhenEmpty(t *testing.T) {
	var got []PipelineEvent
	e := NewEngine(NewGraph("stamp"), NewHandlerRegistry(),
		WithPipelineEventHandler(PipelineEventHandlerFunc(func(evt PipelineEvent) {
			got = append(got, evt)
		})),
	)
	e.runID = "run-821"

	e.emit(PipelineEvent{Type: EventWarning, Message: "no explicit id"})
	e.emit(PipelineEvent{Type: EventWarning, RunID: "explicit-id"})

	if len(got) != 2 {
		t.Fatalf("captured %d events, want 2", len(got))
	}
	if got[0].RunID != "run-821" {
		t.Errorf("event emitted without RunID has RunID %q, want %q", got[0].RunID, "run-821")
	}
	if got[1].RunID != "explicit-id" {
		t.Errorf("event with explicit RunID was overwritten: got %q, want %q", got[1].RunID, "explicit-id")
	}
}

// TestEngineRun_StampsRunIDOnEmittedEvents pins that initRunState publishes
// the resolved run id so events emitted through Engine.emit during a real run
// carry it without every call site setting RunID by hand.
func TestEngineRun_StampsRunIDOnEmittedEvents(t *testing.T) {
	g := NewGraph("stamp-run")
	g.AddNode(&Node{ID: "s", Shape: "Mdiamond"})
	g.AddNode(&Node{ID: "work", Shape: "box"})
	g.AddNode(&Node{ID: "end", Shape: "Msquare"})
	g.AddEdge(&Edge{From: "s", To: "work"})
	g.AddEdge(&Edge{From: "work", To: "end"})

	var events []PipelineEvent
	handler := PipelineEventHandlerFunc(func(evt PipelineEvent) {
		events = append(events, evt)
	})
	res, err := NewEngine(g, newTestRegistry(), WithPipelineEventHandler(handler)).Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.RunID == "" {
		t.Fatal("result RunID is empty")
	}
	if len(events) == 0 {
		t.Fatal("no events captured from engine run")
	}
	for _, evt := range events {
		if evt.RunID != res.RunID {
			t.Errorf("event %s (%s) carries RunID %q, want %q", evt.Type, evt.NodeID, evt.RunID, res.RunID)
		}
	}
}
