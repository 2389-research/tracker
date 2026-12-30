// ABOUTME: Tests for the diagnose subcommand render path — verifies stdout sections appear in expected order.
// ABOUTME: Override section is informational (spec §9.4) and appears between BudgetHalt and Failures.
package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tracker "github.com/2389-research/tracker"
	"github.com/2389-research/tracker/pipeline"
)

// captureDiagnoseStdout runs fn while capturing os.Stdout and returns the bytes
// written. Mirrors the pattern used in audit_test.go but reads everything via
// io.ReadAll so reports larger than a fixed buffer don't get truncated.
func captureDiagnoseStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()

	done := make(chan []byte, 1)
	go func() {
		buf, _ := io.ReadAll(r)
		done <- buf
	}()

	// Wrap fn so w.Close() runs even if fn panics. Without this, a panic
	// before w.Close() would leave the io.ReadAll goroutine waiting for
	// EOF forever — defer at line 26 unwinds the test fast but the reader
	// goroutine still leaks.
	func() {
		defer w.Close()
		fn()
	}()
	return string(<-done)
}

// TestPrintDiagnoseReport_RendersOverrideSection pins the "Validation Override"
// section's presence, fields, and placement between BudgetHalt and Failures.
// Per spec §9.4 this section is informational only — it must NOT short-circuit
// the early-return-on-clean-run path even when no failures are present.
func TestPrintDiagnoseReport_RendersOverrideSection(t *testing.T) {
	report := &tracker.DiagnoseReport{
		RunID:          "render-test",
		CompletedNodes: 5,
		ValidationOverrides: []pipeline.OverrideDetail{
			{
				GateNodeID:   "FinalSpecCheck",
				Label:        "mark spec done",
				Actor:        pipeline.ActorHuman,
				SubgraphPath: []string{"OuterBuild", "InnerVerify"},
			},
			{
				GateNodeID: "BudgetGate",
				Label:      "approve over-budget",
				Actor:      pipeline.ActorAutopilot,
			},
		},
		OverrideCount: 2,
	}

	out := captureDiagnoseStdout(t, func() { printDiagnoseReport(report, nil) })

	if !strings.Contains(out, "Validation Override") {
		t.Fatalf("expected 'Validation Override' header, got:\n%s", out)
	}
	if !strings.Contains(out, "OuterBuild/InnerVerify/FinalSpecCheck") {
		t.Errorf("expected subgraph-joined gate path, got:\n%s", out)
	}
	if !strings.Contains(out, `"mark spec done"`) {
		t.Errorf("expected labeled override label in output, got:\n%s", out)
	}
	if !strings.Contains(out, "human") {
		t.Errorf("expected human actor in output, got:\n%s", out)
	}
	if !strings.Contains(out, "BudgetGate") {
		t.Errorf("expected second gate node ID, got:\n%s", out)
	}
	if !strings.Contains(out, "autopilot") {
		t.Errorf("expected autopilot actor in output, got:\n%s", out)
	}
	// Clean-run early-return must NOT fire when overrides are present.
	if strings.Contains(out, "No failures found") {
		t.Errorf("override-only report should not render clean-run early-return, got:\n%s", out)
	}
}

// TestPrintDiagnoseReport_OverrideSectionBetweenBudgetAndFailures verifies the
// section ordering: BudgetHalt → Validation Override → Failures.
func TestPrintDiagnoseReport_OverrideSectionBetweenBudgetAndFailures(t *testing.T) {
	report := &tracker.DiagnoseReport{
		RunID:          "render-order-test",
		CompletedNodes: 3,
		BudgetHalt: &tracker.BudgetHalt{
			TotalTokens: 100000,
			Message:     "max_total_tokens exceeded",
		},
		ValidationOverrides: []pipeline.OverrideDetail{
			{GateNodeID: "MidRun", Label: "continue", Actor: pipeline.ActorHuman},
		},
		OverrideCount: 1,
		Failures: []tracker.NodeFailure{
			{NodeID: "BrokenNode", Outcome: "fail"},
		},
	}

	out := captureDiagnoseStdout(t, func() { printDiagnoseReport(report, nil) })

	idxBudget := strings.Index(out, "Budget halt detected")
	idxOverride := strings.Index(out, "Validation Override")
	idxFailures := strings.Index(out, "BrokenNode")

	if idxBudget < 0 || idxOverride < 0 || idxFailures < 0 {
		t.Fatalf("missing section in output (budget=%d override=%d failures=%d):\n%s",
			idxBudget, idxOverride, idxFailures, out)
	}
	if !(idxBudget < idxOverride && idxOverride < idxFailures) {
		t.Errorf("section ordering wrong: budget=%d override=%d failures=%d (want budget<override<failures)",
			idxBudget, idxOverride, idxFailures)
	}
}

// TestPrintDiagnoseReport_NoOverrideSectionWhenEmpty verifies the override
// header does NOT appear when ValidationOverrides is empty — keeping the
// clean-run report unchanged for non-override pipelines.
func TestPrintDiagnoseReport_NoOverrideSectionWhenEmpty(t *testing.T) {
	report := &tracker.DiagnoseReport{
		RunID:          "no-override-test",
		CompletedNodes: 4,
	}

	out := captureDiagnoseStdout(t, func() { printDiagnoseReport(report, nil) })

	if strings.Contains(out, "Validation Override") {
		t.Errorf("override header should be absent when no overrides, got:\n%s", out)
	}
	if !strings.Contains(out, "No failures found") {
		t.Errorf("expected clean-run early-return, got:\n%s", out)
	}
}

// TestRunDiagnose_DeterministicRestartSuggestion pins the CLI surface for
// #769: a run whose activity log ends in the deterministic restart fail-fast
// prints the actionable suggestion naming the repeated signature.
func TestRunDiagnose_DeterministicRestartSuggestion(t *testing.T) {
	t.Setenv("TRACKER_AUDIT_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")

	const runID = "deterministic-restart-cli"
	workdir := t.TempDir()
	runDir := filepath.Join(workdir, ".tracker", "runs", runID)
	if err := os.MkdirAll(filepath.Join(runDir, "check"), 0o755); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}
	files := map[string]string{
		"checkpoint.json":   `{"run_id":"` + runID + `","completed_nodes":["check"],"current_node":"check","retry_counts":{},"restart_count":2,"halted_at":"check"}`,
		"check/status.json": `{"outcome":"fail","context_updates":{"outcome":"fail"}}`,
		"activity.jsonl": strings.Join([]string{
			`{"ts":"2026-12-30T11:00:00Z","type":"pipeline_started"}`,
			`{"ts":"2026-12-30T11:00:01Z","type":"stage_started","node_id":"check"}`,
			`{"ts":"2026-12-30T11:00:02Z","type":"stage_failed","node_id":"check","error":"exit 1: tests red"}`,
			`{"ts":"2026-12-30T11:00:03Z","type":"pipeline_failed","message":"deterministic failure: check: exit 1: tests red repeated 2 times","error":"deterministic failure: check: exit 1: tests red repeated 2 times","terminal_status":"fail"}`,
		}, "\n") + "\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(runDir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	out := captureDiagnoseStdout(t, func() {
		if err := runDiagnose(workdir, runID); err != nil {
			t.Errorf("runDiagnose: %v", err)
		}
	})
	for _, want := range []string{"deterministic restart fail-fast", "check: exit 1: tests red", "max_restarts", "tracker -r"} {
		if !strings.Contains(out, want) {
			t.Errorf("diagnose output missing %q:\n%s", want, out)
		}
	}
}
