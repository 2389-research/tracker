// ABOUTME: Tests that the --json wire carries the #754 session stop-reason token
// ABOUTME: on session_end events.
package tracker

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/2389-research/tracker/agent"
)

func TestNDJSONWriter_AgentHandlerCarriesSessionDisposition(t *testing.T) {
	var buf bytes.Buffer
	NewNDJSONWriter(&buf).AgentHandler().HandleEvent(agent.Event{
		Type:        agent.EventSessionEnd,
		Timestamp:   time.Now(),
		NodeID:      "Build",
		SessionID:   "sess-1",
		Disposition: agent.DispositionLoopDetected.String(),
	})
	line := strings.TrimSpace(buf.String())
	if !strings.Contains(line, `"disposition":"loop_detected"`) {
		t.Fatalf("session_end line missing disposition: %s", line)
	}
	var got StreamEvent
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Disposition != "loop_detected" {
		t.Errorf("Disposition = %q, want loop_detected", got.Disposition)
	}
}
