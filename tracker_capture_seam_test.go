// ABOUTME: Tests the Config.Capture seam — the library produces the same on-disk run capture the CLI does, without the caller hand-wiring the three JSONL handlers.
// ABOUTME: Guards the double-log trap: LLM calls are logged exactly once even though capture wires EventHandler + AgentEvents + LLMTrace to one handler.
package tracker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/pipeline"
)

// TestConfigCaptureProducesArtifactsWithoutHandlerWiring is the TDD anchor for
// the embedder seam: an embedder that sets Config.Capture and wires no event
// handlers of its own still gets run.json, spec artifacts, and an
// identity-bearing activity.jsonl — exactly what the CLI produces.
//
// It runs through a real llm.Client (tracingStubAdapter) so the trace path is
// live and the SessionOwned de-dup rule is actually exercised: a session
// re-emits its trace as agent llm_* events, so wiring the raw trace to the same
// handler would log every call twice. The adapter's own call count is the
// oracle for "exactly once".
func TestConfigCaptureProducesArtifactsWithoutHandlerWiring(t *testing.T) {
	adapter := &tracingStubAdapter{}
	client, err := llm.NewClient(
		llm.WithProvider(adapter),
		llm.WithDefaultProvider("anthropic"),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	workDir := t.TempDir()

	// No EventHandler / AgentEvents / LLMTrace — Config.Capture wires them.
	result, err := Run(context.Background(), captureDip, Config{
		Format:     "dip",
		WorkingDir: workDir,
		LLMClient:  client,
		Model:      "stub-model",
		Provider:   "anthropic",
		Capture:    &CaptureConfig{},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	runDir := filepath.Join(workDir, ".tracker", "runs", result.RunID)
	if result.ArtifactRunDir != runDir {
		t.Errorf("ArtifactRunDir = %q, want %q", result.ArtifactRunDir, runDir)
	}

	t.Run("spec artifacts and run.json are on disk", func(t *testing.T) {
		for _, name := range []string{
			pipeline.RunManifestFile,
			pipeline.SpecSourceFile,
			pipeline.SpecIRFile,
			"activity.jsonl",
		} {
			if _, statErr := os.Stat(filepath.Join(runDir, name)); statErr != nil {
				t.Errorf("expected %s in run dir: %v", name, statErr)
			}
		}
	})

	t.Run("activity.jsonl carries session identity", func(t *testing.T) {
		entries := readRunLog(t, workDir)
		var sawSession bool
		for _, e := range entries {
			if e.Source == "agent" && sessionScopedType(e.Type) && e.SessionID != "" {
				sawSession = true
			}
		}
		if !sawSession {
			t.Error("no session-scoped agent event carried a session_id")
		}
	})

	t.Run("every LLM call is logged exactly once", func(t *testing.T) {
		data, readErr := os.ReadFile(filepath.Join(runDir, pipeline.RunManifestFile))
		if readErr != nil {
			t.Fatalf("read run.json: %v", readErr)
		}
		var m pipeline.RunManifest
		if jsonErr := json.Unmarshal(data, &m); jsonErr != nil {
			t.Fatalf("unmarshal run.json: %v", jsonErr)
		}
		adapter.mu.Lock()
		want := adapter.calls
		adapter.mu.Unlock()
		if m.Totals.LLMCalls != want {
			t.Errorf("run.json llm_calls = %d, adapter streamed %d call(s) — a mismatch means the trace was double-logged or dropped", m.Totals.LLMCalls, want)
		}

		// run.json's LLMCalls is call_id-deduped, so it is duplication-robust and
		// stays correct even if the raw log doubles. Assert directly on the raw
		// activity.jsonl lines: the capture trace observer drops SessionOwned
		// events, so a session's own llm trace must NOT appear as source:"llm"
		// finish lines (those are duplicates of the agent llm_finish events). If
		// the SessionOwned filter regresses, these reappear and this fails even
		// though the manifest count does not.
		var rawLLMFinish int
		for _, e := range readRunLog(t, workDir) {
			if e.Source == "llm" && e.Type == string(llm.TraceFinish) {
				rawLLMFinish++
			}
		}
		if rawLLMFinish != 0 {
			t.Errorf("activity.jsonl has %d source:\"llm\" finish line(s); want 0 — the SessionOwned de-dup filter dropped, so the session trace is double-logged", rawLLMFinish)
		}
	})
}

// captureParamsDip declares two workflow vars so Config.Params can override
// them: one innocuous (model) and one secret-named (api_key).
const captureParamsDip = `workflow captureparams
  start: A
  exit: A

  vars
    model: default-model
    api_key: default-key

  agent A
    label: A
    prompt:
      Do the thing.
`

// TestConfigCapturePersistsRedactedParamsInRunJSON pins #804 end to end: a
// library run with Config.Capture and Config.Params records spec.params in
// run.json with a secret-named param withheld, and leaves the params artifact
// on disk owner-only.
func TestConfigCapturePersistsRedactedParamsInRunJSON(t *testing.T) {
	workDir := t.TempDir()
	result, err := Run(context.Background(), captureParamsDip, Config{
		Format:     "dip",
		WorkingDir: workDir,
		LLMClient:  &toolCallingStub{},
		Params: map[string]string{
			"model":   "claude-haiku-4-5",
			"api_key": "sk-live-abc123",
		},
		Capture: &CaptureConfig{},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	runDir := result.ArtifactRunDir
	data, err := os.ReadFile(filepath.Join(runDir, pipeline.RunManifestFile))
	if err != nil {
		t.Fatalf("read run.json: %v", err)
	}
	if strings.Contains(string(data), "sk-live-abc123") {
		t.Errorf("run.json persists the secret verbatim: %s", data)
	}
	var m pipeline.RunManifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal run.json: %v", err)
	}
	if m.Spec.Params["model"] != "claude-haiku-4-5" {
		t.Errorf("run.json spec.params[model] = %q, want the passed value", m.Spec.Params["model"])
	}
	if m.Spec.Params["api_key"] != "[redacted]" {
		t.Errorf("run.json spec.params[api_key] = %q, want [redacted]", m.Spec.Params["api_key"])
	}

	info, err := os.Stat(filepath.Join(runDir, pipeline.SpecParamsFile))
	if err != nil {
		t.Fatalf("%s not written: %v", pipeline.SpecParamsFile, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("%s mode = %#o, want 0600", pipeline.SpecParamsFile, got)
	}
}
