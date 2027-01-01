// ABOUTME: Tests the `tracker run-json` backfill — re-assembling run.json from the run dir alone.
// ABOUTME: Covers #804: the params record WriteSpecArtifacts wrote must reach spec.params.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/2389-research/tracker/pipeline"
)

// TestRunJSONBackfillCarriesSpecParams pins #804's backfill half: `tracker
// run-json` re-assembles run.json from the run dir alone, so the params
// artifact on disk — not an in-memory manifest — is the source of spec.params.
func TestRunJSONBackfillCarriesSpecParams(t *testing.T) {
	workdir := t.TempDir()
	runID := "run-backfill-804"
	runDir := filepath.Join(workdir, ".tracker", "runs", runID)
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	activity := `{"ts":"2026-01-01T00:00:01.000Z","source":"pipeline","type":"pipeline_completed","terminal_status":"success"}` + "\n"
	if err := os.WriteFile(filepath.Join(runDir, "activity.jsonl"), []byte(activity), 0o600); err != nil {
		t.Fatal(err)
	}
	params := `{"model": "claude-haiku-4-5", "api_key": "[redacted]"}`
	if err := os.WriteFile(filepath.Join(runDir, pipeline.SpecParamsFile), []byte(params), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := executeRunJSON(runConfig{workdir: workdir, resumeID: runID}); err != nil {
		t.Fatalf("executeRunJSON: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(runDir, pipeline.RunManifestFile))
	if err != nil {
		t.Fatalf("read run.json: %v", err)
	}
	var m pipeline.RunManifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal run.json: %v", err)
	}
	if m.Spec.Params["model"] != "claude-haiku-4-5" {
		t.Errorf("spec.params[model] = %q, want the value from %s", m.Spec.Params["model"], pipeline.SpecParamsFile)
	}
	if m.Spec.Params["api_key"] != "[redacted]" {
		t.Errorf("spec.params[api_key] = %q, want [redacted]", m.Spec.Params["api_key"])
	}
}
