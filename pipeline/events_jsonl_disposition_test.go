// ABOUTME: Tests that activity.jsonl session_end lines carry the #754 session
// ABOUTME: stop-reason token.
package pipeline

import (
	"testing"
	"time"

	"github.com/2389-research/tracker/agent"
)

func TestWriteAgentEventSessionEndCarriesDisposition(t *testing.T) {
	dir := t.TempDir()
	isolateSecureLog(t)
	h := NewJSONLEventHandler(dir)
	h.HandlePipelineEvent(PipelineEvent{
		Type:      EventPipelineStarted,
		Timestamp: time.Now(),
		RunID:     "disp1",
	})
	h.WriteAgentEvent(agent.Event{
		Type:        agent.EventSessionEnd,
		NodeID:      "Build",
		SessionID:   "sess-1",
		Disposition: agent.DispositionMaxTurns.String(),
	})
	h.Close()

	entry := lastAgentEntry(t, dir, "disp1")
	if entry.Disposition != "max_turns" {
		t.Errorf("disposition = %q, want max_turns", entry.Disposition)
	}
}
