// ABOUTME: Tests the #754 SessionStats.Disposition trace round-trip and its
// ABOUTME: omitempty behavior in run.json / --json trace entries.
package pipeline

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSessionStatsDispositionTraceRoundTrip(t *testing.T) {
	tr := Trace{
		RunID: "run-1",
		Entries: []TraceEntry{{
			NodeID:      "Build",
			HandlerName: "codergen",
			Status:      "success",
			Stats:       &SessionStats{Disposition: "loop_detected", Turns: 3},
		}},
	}
	raw, err := json.Marshal(tr)
	if err != nil {
		t.Fatalf("marshal trace: %v", err)
	}
	if !strings.Contains(string(raw), `"disposition":"loop_detected"`) {
		t.Fatalf("marshalled trace missing disposition: %s", raw)
	}
	var got Trace
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal trace: %v", err)
	}
	if len(got.Entries) != 1 || got.Entries[0].Stats == nil {
		t.Fatalf("decoded trace lost stats: %+v", got)
	}
	if got.Entries[0].Stats.Disposition != "loop_detected" {
		t.Errorf("Disposition = %q, want loop_detected", got.Entries[0].Stats.Disposition)
	}
}

func TestSessionStatsDispositionOmittedWhenEmpty(t *testing.T) {
	raw, err := json.Marshal(&SessionStats{})
	if err != nil {
		t.Fatalf("marshal stats: %v", err)
	}
	if strings.Contains(string(raw), `"disposition"`) {
		t.Errorf("empty Disposition should be omitted: %s", raw)
	}
}
