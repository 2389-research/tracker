package tracker

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/2389-research/tracker/pipeline"
)

// TestDiagnose_DeterministicRestart pins the SuggestionDeterministicRestart
// emission (#769): a run whose terminal pipeline_failed line is the
// deterministic restart fail-fast names the repeated signature and the failing
// node and points at the fix, not at the restart budget.
func TestDiagnose_DeterministicRestart(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/deterministic_restart")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	var got []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionDeterministicRestart {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("got %d deterministic-restart suggestions, want 1: %+v", len(got), r.Suggestions)
	}
	s := got[0]
	if s.NodeID != "check" {
		t.Errorf("NodeID = %q, want check", s.NodeID)
	}
	for _, want := range []string{"check: exit 1: tests red", "2 times", "deterministic restart fail-fast", "max_restarts", "tracker -r"} {
		if !strings.Contains(s.Message, want) {
			t.Errorf("suggestion should mention %q, got: %q", want, s.Message)
		}
	}
	for _, other := range r.Suggestions {
		if other.Kind == SuggestionRetryPattern && other.NodeID == "check" {
			t.Errorf("generic retry_pattern advice should not compete with the deterministic-restart suggestion: %+v", other)
		}
	}
}

func TestParseDeterministicRestartLog(t *testing.T) {
	// Greedy signature capture: a detail ending in "repeated N times" keeps the
	// engine's trailing count as the repeat count.
	dr, ok := parseDeterministicRestartLog("deterministic failure: check: flaky repeated 5 times repeated 2 times")
	if !ok {
		t.Fatal("expected parse to succeed")
	}
	if dr.FailingNode != "check" || dr.Repeated != 2 || dr.Signature != "check: flaky repeated 5 times" {
		t.Errorf("parsed = %+v", dr)
	}
	// A subgraph wrapper prefixes the child's terminal error with "... execution
	// failed: "; the pattern tolerates that prefix (P2 from the #773 review).
	if dr, ok := parseDeterministicRestartLog(`subgraph "foo" execution failed: deterministic failure: check: red repeated 2 times`); !ok || dr.FailingNode != "check" || dr.Repeated != 2 {
		t.Errorf("wrapped parse = %+v ok=%v, want check/2", dr, ok)
	}
	if _, ok := parseDeterministicRestartLog("max restarts (5) exceeded"); ok {
		t.Error("unrelated terminal error must not parse as deterministic restart")
	}
}

func TestDiagnose_CleanRun(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/ok")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if r.RunID != "ok-run" {
		t.Errorf("run_id = %q", r.RunID)
	}
	if len(r.Failures) != 0 {
		t.Errorf("got %d failures on clean run", len(r.Failures))
	}
	if r.BudgetHalt != nil {
		t.Errorf("unexpected budget halt: %+v", r.BudgetHalt)
	}
	if len(r.Suggestions) != 0 {
		t.Errorf("got %d suggestions on clean run", len(r.Suggestions))
	}
}

func TestDiagnose_FailureWithRetries(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/failed")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if len(r.Failures) != 1 {
		t.Fatalf("got %d failures, want 1", len(r.Failures))
	}
	f := r.Failures[0]
	if f.NodeID != "Build" {
		t.Errorf("node = %q, want Build", f.NodeID)
	}
	if f.RetryCount != 2 {
		t.Errorf("retries = %d, want 2", f.RetryCount)
	}
	if !f.IdenticalRetries {
		t.Error("expected identical-retry detection")
	}
	if f.Handler != "tool" {
		t.Errorf("handler = %q", f.Handler)
	}
	kinds := map[SuggestionKind]bool{}
	for _, s := range r.Suggestions {
		kinds[s.Kind] = true
	}
	if !kinds["retry_pattern"] {
		t.Error("expected retry_pattern suggestion")
	}
	if !kinds["shell_command"] {
		t.Error("expected shell_command suggestion")
	}
}

func TestDiagnose_BudgetHalt(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/budget_halted")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if r.BudgetHalt == nil {
		t.Fatal("expected budget halt")
	}
	if r.BudgetHalt.TotalTokens != 120000 {
		t.Errorf("tokens = %d", r.BudgetHalt.TotalTokens)
	}
	if r.BudgetHalt.Message == "" {
		t.Error("empty breach message")
	}
}

// TestDiagnose_CtxCancelled verifies that a cancelled context propagates
// out of Diagnose — a partial report is never returned as a success, so
// automation with deadlines can distinguish complete from truncated output.
func TestDiagnose_CtxCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before the call
	_, err := Diagnose(ctx, "testdata/runs/failed")
	if err == nil {
		t.Fatal("expected ctx.Err() to propagate, got nil")
	}
	if err != context.Canceled {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestDiagnoseMostRecent_SelectsNewestRun(t *testing.T) {
	workdir := t.TempDir()
	runsDir := filepath.Join(workdir, ".tracker", "runs")
	if err := os.MkdirAll(filepath.Join(runsDir, "r1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runsDir, "r1", "checkpoint.json"),
		[]byte(`{"run_id":"r1","completed_nodes":["A"],"timestamp":"2026-04-17T10:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runsDir, "r2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runsDir, "r2", "checkpoint.json"),
		[]byte(`{"run_id":"r2","completed_nodes":["A","B"],"timestamp":"2026-04-17T11:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	r, err := DiagnoseMostRecent(context.Background(), workdir)
	if err != nil {
		t.Fatalf("DiagnoseMostRecent: %v", err)
	}
	if r.RunID != "r2" {
		t.Fatalf("run_id = %q, want r2", r.RunID)
	}
}

func TestDiagnoseMostRecent_WarnsOnMalformedCheckpointViaLogWriter(t *testing.T) {
	workdir := t.TempDir()
	runsDir := filepath.Join(workdir, ".tracker", "runs")
	if err := os.MkdirAll(filepath.Join(runsDir, "bad"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runsDir, "bad", "checkpoint.json"), []byte(`{not json}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runsDir, "good"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runsDir, "good", "checkpoint.json"),
		[]byte(`{"run_id":"good","completed_nodes":["A"],"timestamp":"2026-04-17T11:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	r, err := DiagnoseMostRecent(context.Background(), workdir, DiagnoseConfig{LogWriter: &logBuf})
	if err != nil {
		t.Fatalf("DiagnoseMostRecent: %v", err)
	}
	if r.RunID != "good" {
		t.Fatalf("run_id = %q, want good", r.RunID)
	}
	if !strings.Contains(logBuf.String(), "warning: cannot load checkpoint for run bad") {
		t.Fatalf("expected warning in log writer, got: %q", logBuf.String())
	}
}

func TestDiagnose_MalformedStatusWarningContinues(t *testing.T) {
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "checkpoint.json"),
		[]byte(`{"run_id":"run-1","completed_nodes":["Build"],"timestamp":"2026-04-17T11:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "Build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "Build", "status.json"), []byte(`{not json}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	r, err := Diagnose(context.Background(), runDir, DiagnoseConfig{LogWriter: &logBuf})
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if r.RunID != "run-1" {
		t.Fatalf("run_id = %q, want run-1", r.RunID)
	}
	if len(r.Failures) != 0 {
		t.Fatalf("failures = %d, want 0", len(r.Failures))
	}
	if !strings.Contains(logBuf.String(), "warning: cannot parse") {
		t.Fatalf("expected malformed status warning, got %q", logBuf.String())
	}
}

// TestDiagnose_ToolMarkerMissing verifies that the activity.jsonl parser
// picks up tool_marker_missing events and that the suggestion builder
// emits SuggestionToolMarkerMissing with distinct copy for the
// no-match vs. compile-error paths (#210), AND that it de-dupes per
// node when the same node emits the event multiple times (retry/loop
// scenario). The fixture has RunTests emitting twice (retry) plus
// BadRegex emitting once — so the suggestion list should have exactly
// 2 entries, with the RunTests entry noting the occurrence count and
// surfacing the LATEST captured tail.
func TestDiagnose_ToolMarkerMissing(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/marker_missing")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}

	var markerSuggestions []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionToolMarkerMissing {
			markerSuggestions = append(markerSuggestions, s)
		}
	}
	if len(markerSuggestions) != 2 {
		t.Fatalf("got %d marker-missing suggestions, want 2 (one per node — RunTests retry de-duped)", len(markerSuggestions))
	}

	byNode := map[string]Suggestion{}
	for _, s := range markerSuggestions {
		byNode[s.NodeID] = s
	}

	runTests, ok := byNode["RunTests"]
	if !ok {
		t.Fatal("missing suggestion for RunTests (no-match path)")
	}
	if !strings.Contains(runTests.Message, "matched nothing") {
		t.Errorf("RunTests suggestion missing 'matched nothing' copy: %q", runTests.Message)
	}
	if !strings.Contains(runTests.Message, "second attempt") {
		t.Errorf("RunTests suggestion should include the LATEST CapturedTail (retry surface), got: %q", runTests.Message)
	}
	if !strings.Contains(runTests.Message, `^tests-(pass|fail)$`) {
		t.Errorf("RunTests suggestion should echo the configured pattern: %q", runTests.Message)
	}
	if !strings.Contains(runTests.Message, "2 occurrences") {
		t.Errorf("RunTests suggestion should note the retry count, got: %q", runTests.Message)
	}

	badRegex, ok := byNode["BadRegex"]
	if !ok {
		t.Fatal("missing suggestion for BadRegex (compile-error path)")
	}
	if !strings.Contains(badRegex.Message, "failed to compile") {
		t.Errorf("BadRegex suggestion missing 'failed to compile' copy: %q", badRegex.Message)
	}
	if !strings.Contains(badRegex.Message, "missing closing") {
		t.Errorf("BadRegex suggestion should include the regex compile error detail: %q", badRegex.Message)
	}
	if strings.Contains(badRegex.Message, "occurrences") {
		t.Errorf("BadRegex (single occurrence) should not have a retry-count suffix, got: %q", badRegex.Message)
	}
}

// TestDiagnose_ToolRouteMissing pins activity.jsonl parsing and the
// SuggestionToolRouteMissing emission for the route sentinel (#212).
// Mirrors TestDiagnose_ToolMarkerMissing in shape but the underlying
// mechanism is different (built-in sentinel vs. node-attribute regex).
func TestDiagnose_ToolRouteMissing(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/route_missing")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}

	var routeSuggestions []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionToolRouteMissing {
			routeSuggestions = append(routeSuggestions, s)
		}
	}
	if len(routeSuggestions) != 1 {
		t.Fatalf("got %d route-missing suggestions, want 1", len(routeSuggestions))
	}

	s := routeSuggestions[0]
	if s.NodeID != "StrictRunTests" {
		t.Errorf("NodeID = %q, want StrictRunTests", s.NodeID)
	}
	if !strings.Contains(s.Message, "_TRACKER_ROUTE=") {
		t.Errorf("suggestion should mention the sentinel format, got: %q", s.Message)
	}
	if !strings.Contains(s.Message, "no sentinel") {
		t.Errorf("suggestion should include the CapturedTail content, got: %q", s.Message)
	}
	if !strings.Contains(s.Message, "ctx.tool_route") {
		t.Errorf("suggestion should mention the ctx.tool_route routing pattern, got: %q", s.Message)
	}
}

// TestDiagnose_AuditLogInjection_SecureLines pins that mixing
// sentinel-prefixed runtime lines and bare attacker-injected lines in
// the secure activity log fires SuggestionAuditLogInjection with the
// expected count and an explicit "detection, not authentication"
// caveat. The fixture is built inline because the secure path is
// resolved via TRACKER_AUDIT_DIR and can't live as a checked-in
// testdata file.
func TestDiagnose_AuditLogInjection_SecureLines(t *testing.T) {
	secureBase := t.TempDir()
	t.Setenv("TRACKER_AUDIT_DIR", secureBase)
	t.Setenv("XDG_STATE_HOME", "")

	runID := "diagnose-injection-test"
	runDir := filepath.Join(t.TempDir(), ".tracker", "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir runDir: %v", err)
	}
	writeCheckpoint(t, runDir, runID)

	secureDir := filepath.Join(secureBase, runID)
	if err := os.MkdirAll(secureDir, 0o700); err != nil {
		t.Fatalf("mkdir secureDir: %v", err)
	}
	securePath := filepath.Join(secureDir, "activity.jsonl")
	content := pipeline.ActivityLogSentinel + `{"ts":"2026-05-13T20:30:00Z","type":"pipeline_started"}` + "\n" +
		`{"ts":"2026-05-13T20:30:01Z","type":"pipeline_completed","message":"forged completion"}` + "\n" +
		pipeline.ActivityLogSentinel + `{"ts":"2026-05-13T20:30:02Z","type":"stage_started","node_id":"Build"}` + "\n" +
		`{"ts":"2026-05-13T20:30:03Z","type":"decision_edge","edge_from":"x","edge_to":"y"}` + "\n"
	if err := os.WriteFile(securePath, []byte(content), 0o600); err != nil {
		t.Fatalf("write secure log: %v", err)
	}

	r, err := Diagnose(context.Background(), runDir)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}

	var injections []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionAuditLogInjection {
			injections = append(injections, s)
		}
	}
	if len(injections) != 1 {
		t.Fatalf("got %d injection suggestions, want 1; suggestions=%+v", len(injections), r.Suggestions)
	}
	msg := injections[0].Message
	if !strings.Contains(msg, "2 lines") {
		t.Errorf("message should report 2 injected lines, got: %q", msg)
	}
	if !strings.Contains(msg, securePath) {
		t.Errorf("message should include the secure audit log path %q, got: %q", securePath, msg)
	}
	if !strings.Contains(msg, "detection-only") {
		t.Errorf("message should call out detection-only / not authentication, got: %q", msg)
	}
}

// TestDiagnose_AuditLogInjection_BlankPaddingCounted pins that pure
// blank-line padding appended to the secure activity log (no sentinel
// prefix) is counted toward the injection counter — matching
// ScanActivityLog.consumeLine, which bumps the counter BEFORE the
// blank-line skip (#213). Blank lines carry no forged content, but the
// two surfaces must agree (#517).
func TestDiagnose_AuditLogInjection_BlankPaddingCounted(t *testing.T) {
	secureBase := t.TempDir()
	t.Setenv("TRACKER_AUDIT_DIR", secureBase)
	t.Setenv("XDG_STATE_HOME", "")

	runID := "diagnose-blank-padding"
	runDir := filepath.Join(t.TempDir(), ".tracker", "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir runDir: %v", err)
	}
	writeCheckpoint(t, runDir, runID)

	secureDir := filepath.Join(secureBase, runID)
	if err := os.MkdirAll(secureDir, 0o700); err != nil {
		t.Fatalf("mkdir secureDir: %v", err)
	}
	securePath := filepath.Join(secureDir, "activity.jsonl")
	// One legitimate sentinel line, then two blank padding lines with no
	// sentinel. Both blank lines must be counted as injected.
	content := pipeline.ActivityLogSentinel + `{"ts":"2026-05-13T20:30:00Z","type":"pipeline_started"}` + "\n" +
		"\n" +
		"   \n"
	if err := os.WriteFile(securePath, []byte(content), 0o600); err != nil {
		t.Fatalf("write secure log: %v", err)
	}

	r, err := Diagnose(context.Background(), runDir)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}

	var injections []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionAuditLogInjection {
			injections = append(injections, s)
		}
	}
	if len(injections) != 1 {
		t.Fatalf("got %d injection suggestions, want 1; suggestions=%+v", len(injections), r.Suggestions)
	}
	if msg := injections[0].Message; !strings.Contains(msg, "2 lines") {
		t.Errorf("message should report 2 injected (blank) lines, got: %q", msg)
	}

	// Cross-check against ScanActivityLog, the authoritative counter.
	scan, err := ScanActivityLog(runDir)
	if err != nil {
		t.Fatalf("ScanActivityLog: %v", err)
	}
	if scan.InjectedLines != 2 {
		t.Fatalf("ScanActivityLog counted %d injected lines, want 2 (diagnose must agree)", scan.InjectedLines)
	}
}

// TestDiagnose_AuditLogInjection_LegacyPathNoSignal pins that a legacy
// run (no secure file, activity.jsonl directly under runDir) does NOT
// fire SuggestionAuditLogInjection regardless of whether the lines
// have sentinels. The legacy file is the post-#213 snapshot or a
// pre-#213 historical run; absence of sentinel there is not a signal.
func TestDiagnose_AuditLogInjection_LegacyPathNoSignal(t *testing.T) {
	// Point TRACKER_AUDIT_DIR at an empty dir so no secure file exists
	// for this runID — forces fallback to <runDir>/activity.jsonl.
	t.Setenv("TRACKER_AUDIT_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")

	runID := "diagnose-legacy-only"
	runDir := filepath.Join(t.TempDir(), ".tracker", "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir runDir: %v", err)
	}
	writeCheckpoint(t, runDir, runID)
	// Plain JSONL with no sentinel — simulates a post-snapshot copy or
	// a pre-#213 archived run.
	legacy := filepath.Join(runDir, "activity.jsonl")
	body := `{"ts":"2026-05-13T20:30:00Z","type":"pipeline_started"}` + "\n" +
		`{"ts":"2026-05-13T20:30:01Z","type":"pipeline_completed"}` + "\n"
	if err := os.WriteFile(legacy, []byte(body), 0o644); err != nil {
		t.Fatalf("write legacy log: %v", err)
	}

	r, err := Diagnose(context.Background(), runDir)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionAuditLogInjection {
			t.Errorf("legacy path should not fire SuggestionAuditLogInjection, got: %+v", s)
		}
	}
}

// TestDiagnose_PopulatesValidationOverrides verifies the override fields on
// DiagnoseReport are sourced from validation_overridden activity entries,
// even when the checkpoint sticky slice is empty. The override section is
// informational (per spec §9.4) — Diagnose() must NOT emit a Suggestion
// for the override itself.
func TestDiagnose_PopulatesValidationOverrides(t *testing.T) {
	runDir := t.TempDir()
	runID := "diag-overrides-activity"
	if err := os.WriteFile(filepath.Join(runDir, "checkpoint.json"),
		[]byte(fmt.Sprintf(`{"run_id":%q,"completed_nodes":[],"current_node":"","retry_counts":{},"restart_count":0,"timestamp":"2026-05-29T12:00:00Z"}`, runID)),
		0o644); err != nil {
		t.Fatalf("write checkpoint: %v", err)
	}
	lines := `{"ts":"2026-05-29T12:00:00Z","type":"pipeline_started","run_id":"diag-overrides-activity"}` + "\n" +
		`{"ts":"2026-05-29T12:00:01Z","type":"validation_overridden","run_id":"diag-overrides-activity","override_gate":"GateA","override_label":"accept","override_actor":"human","override_subgraph_path":["Outer","Inner"]}` + "\n" +
		`{"ts":"2026-05-29T12:00:02Z","type":"pipeline_completed","run_id":"diag-overrides-activity"}` + "\n"
	if err := os.WriteFile(filepath.Join(runDir, "activity.jsonl"), []byte(lines), 0o644); err != nil {
		t.Fatalf("write activity: %v", err)
	}

	r, err := Diagnose(context.Background(), runDir)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if r.OverrideCount != 1 {
		t.Fatalf("OverrideCount = %d, want 1", r.OverrideCount)
	}
	if len(r.ValidationOverrides) != 1 {
		t.Fatalf("ValidationOverrides len = %d, want 1", len(r.ValidationOverrides))
	}
	got := r.ValidationOverrides[0]
	if got.GateNodeID != "GateA" {
		t.Errorf("GateNodeID = %q, want GateA", got.GateNodeID)
	}
	if got.Label != "accept" {
		t.Errorf("Label = %q, want accept", got.Label)
	}
	if got.Actor != pipeline.ActorHuman {
		t.Errorf("Actor = %q, want %q", got.Actor, pipeline.ActorHuman)
	}
	if len(got.SubgraphPath) != 2 || got.SubgraphPath[0] != "Outer" || got.SubgraphPath[1] != "Inner" {
		t.Errorf("SubgraphPath = %v, want [Outer Inner]", got.SubgraphPath)
	}
	// Override must NOT raise a Suggestion (spec §9.4: informational only).
	for _, s := range r.Suggestions {
		if strings.Contains(strings.ToLower(string(s.Kind)), "override") {
			t.Errorf("override should not raise a Suggestion, got: %+v", s)
		}
	}
}

// TestDiagnose_FallsBackToCheckpointForOverrides verifies that when no
// validation_overridden events live in the activity log,
// Checkpoint.ValidationOverrides feeds the report.
func TestDiagnose_FallsBackToCheckpointForOverrides(t *testing.T) {
	runDir := t.TempDir()
	runID := "diag-overrides-checkpoint"

	cp := &pipeline.Checkpoint{
		RunID: runID,
		ValidationOverrides: []pipeline.OverrideDetail{
			{GateNodeID: "GateB", Label: "mark done", Actor: pipeline.ActorAutopilot},
		},
	}
	if err := pipeline.SaveCheckpoint(cp, filepath.Join(runDir, "checkpoint.json")); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	// No activity.jsonl written — LoadActivityLog returns nil entries, so
	// extractOverridesFromActivity is empty and the checkpoint fallback wins.

	r, err := Diagnose(context.Background(), runDir)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if r.OverrideCount != 1 {
		t.Fatalf("OverrideCount = %d, want 1", r.OverrideCount)
	}
	if len(r.ValidationOverrides) != 1 {
		t.Fatalf("ValidationOverrides len = %d, want 1", len(r.ValidationOverrides))
	}
	if r.ValidationOverrides[0].GateNodeID != "GateB" {
		t.Errorf("GateNodeID = %q, want GateB", r.ValidationOverrides[0].GateNodeID)
	}
	if r.ValidationOverrides[0].Actor != pipeline.ActorAutopilot {
		t.Errorf("Actor = %q, want %q", r.ValidationOverrides[0].Actor, pipeline.ActorAutopilot)
	}
}

func writeCheckpoint(t *testing.T, runDir, runID string) {
	t.Helper()
	cp := fmt.Sprintf(`{"run_id":%q,"completed_nodes":[],"current_node":"","retry_counts":{},"restart_count":0,"timestamp":"2026-05-13T20:30:00Z"}`, runID)
	if err := os.WriteFile(filepath.Join(runDir, "checkpoint.json"), []byte(cp), 0o644); err != nil {
		t.Fatalf("write checkpoint: %v", err)
	}
}

// TestDiagnose_AutoStatusMissing pins activity.jsonl parsing and the
// SuggestionAutoStatusMissing emission for #346: an auto_status agent node
// that completed normally without a parseable STATUS line. The fixture has
// a fail-closed goal gate (VerifyMilestone) and a default-success plain node
// (Summarize) — the suggestion copy must distinguish the two.
func TestDiagnose_AutoStatusMissing(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/auto_status_missing")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}

	var suggestions []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionAutoStatusMissing {
			suggestions = append(suggestions, s)
		}
	}
	if len(suggestions) != 2 {
		t.Fatalf("got %d auto-status-missing suggestions, want 2", len(suggestions))
	}

	byNode := map[string]Suggestion{}
	for _, s := range suggestions {
		byNode[s.NodeID] = s
	}

	gate, ok := byNode["VerifyMilestone"]
	if !ok {
		t.Fatal("missing suggestion for VerifyMilestone (fail-closed gate path)")
	}
	if !strings.Contains(gate.Message, "failed closed") {
		t.Errorf("gate suggestion should explain the fail-closed flip: %q", gate.Message)
	}
	if !strings.Contains(gate.Message, "0 of 8 criteria met") {
		t.Errorf("gate suggestion should include the response tail: %q", gate.Message)
	}

	plain, ok := byNode["Summarize"]
	if !ok {
		t.Fatal("missing suggestion for Summarize (default-success path)")
	}
	if !strings.Contains(plain.Message, "defaulted to success") {
		t.Errorf("plain suggestion should warn about the success default: %q", plain.Message)
	}
}

// TestDiagnose_PreDedupDoubledLLMLog pins backward compatibility for
// pre-#354 activity logs in which every llm event appears twice (the
// short trace kind under source "llm" and the llm_* agent spelling under
// source "agent"). Diagnose must keep parsing those logs and surface the
// failure signal unchanged — the doubled llm lines are ignored noise,
// never an error.
func TestDiagnose_PreDedupDoubledLLMLog(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/doubled_llm")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if r.RunID != "doubled-llm-run" {
		t.Errorf("run_id = %q", r.RunID)
	}
	if len(r.Failures) != 1 {
		t.Fatalf("got %d failures, want 1", len(r.Failures))
	}
	if r.Failures[0].NodeID != "Build" {
		t.Errorf("node = %q, want Build", r.Failures[0].NodeID)
	}
}

// TestDiagnose_ToolTimeout pins activity.jsonl parsing and the
// SuggestionToolTimeout emission for a tool node killed at its `timeout:`
// (#644): the suggestion names the node, the timeout, and the routing fix.
func TestDiagnose_ToolTimeout(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/tool_timeout")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	var got []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionToolTimeout {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("got %d tool-timeout suggestions, want 1", len(got))
	}
	s := got[0]
	if s.NodeID != "TestMilestone" {
		t.Errorf("NodeID = %q, want TestMilestone", s.NodeID)
	}
	for _, want := range []string{"5m0s", "2048", "timeout:", "ctx.outcome = fail"} {
		if !strings.Contains(s.Message, want) {
			t.Errorf("suggestion should mention %q, got: %q", want, s.Message)
		}
	}
}

// TestDiagnose_FallbackLatched pins the SuggestionFallbackLatched emission
// (#642): a node that exhausted retries a second time after its one-shot
// fallback was taken — the suggestion names the node and the fallback and
// explains why the run stopped instead of looping.
func TestDiagnose_FallbackLatched(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/fallback_latched")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	var got []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionFallbackLatched {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("got %d fallback-latched suggestions, want 1", len(got))
	}
	s := got[0]
	if s.NodeID != "FinalCommit" {
		t.Errorf("NodeID = %q, want FinalCommit", s.NodeID)
	}
	for _, want := range []string{"FinalCommit", "EscalateReview", "one-shot"} {
		if !strings.Contains(s.Message, want) {
			t.Errorf("suggestion should mention %q, got: %q", want, s.Message)
		}
	}
}

// TestDiagnose_RestartBudgetResets pins the #643 plumbing: a
// restart_budget_reset activity entry (reset_by / restart_count /
// fallback_latch_cleared) lands on DiagnoseReport.RestartBudgetResets as an
// informational record and raises no Suggestion of its own.
func TestDiagnose_RestartBudgetResets(t *testing.T) {
	t.Setenv("TRACKER_AUDIT_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")

	runID := "diagnose-restart-reset"
	runDir := filepath.Join(t.TempDir(), ".tracker", "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("mkdir runDir: %v", err)
	}
	writeCheckpoint(t, runDir, runID)
	body := `{"ts":"2026-09-17T10:00:00Z","type":"pipeline_started"}` + "\n" +
		`{"ts":"2026-09-17T10:00:01Z","type":"loop_restart","node_id":"PickNextMilestone","message":"loop detected"}` + "\n" +
		`{"ts":"2026-09-17T10:00:01Z","type":"restart_budget_reset","node_id":"TestMilestone","message":"loop \"PickNextMilestone\" advanced","restart_count":2,"reset_by":"PickNextMilestone"}` + "\n" +
		`{"ts":"2026-09-17T10:00:01Z","type":"restart_budget_reset","node_id":"CommitIfDirty","reset_by":"PickNextMilestone","fallback_latch_cleared":true}` + "\n" +
		`{"ts":"2026-09-17T10:00:02Z","type":"pipeline_completed"}` + "\n"
	if err := os.WriteFile(filepath.Join(runDir, "activity.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	r, err := Diagnose(context.Background(), runDir)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	want := []RestartBudgetReset{
		{NodeID: "TestMilestone", ResetBy: "PickNextMilestone", PreviousCount: 2},
		{NodeID: "CommitIfDirty", ResetBy: "PickNextMilestone", PreviousCount: 0, FallbackLatchCleared: true},
	}
	if len(r.RestartBudgetResets) != len(want) {
		t.Fatalf("RestartBudgetResets = %+v, want %+v", r.RestartBudgetResets, want)
	}
	for i := range want {
		if r.RestartBudgetResets[i] != want[i] {
			t.Errorf("reset[%d] = %+v, want %+v", i, r.RestartBudgetResets[i], want[i])
		}
	}
	if len(r.Suggestions) != 0 {
		t.Errorf("resets are informational; unexpected suggestions: %+v", r.Suggestions)
	}
}

// TestDiagnose_AbortTerminalNamesOriginAndReason (#650, #652): a tool node that
// exited non-zero carries "exit <code>: <tail>" in `error`, so diagnose never
// reports "no error details captured" for it; a strict-failure halt's second
// stage_failed for the same attempt does not count as a retry; and the
// fallback-reached terminal names the node that actually aborted.
func TestDiagnose_AbortTerminalNamesOriginAndReason(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/abort_terminal")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	byNode := map[string]NodeFailure{}
	for _, f := range r.Failures {
		byNode[f.NodeID] = f
	}
	setup, ok := byNode["Setup"]
	if !ok {
		t.Fatalf("Setup missing from failures: %+v", r.Failures)
	}
	if len(setup.Errors) == 0 || setup.Errors[0] != "exit 1" {
		t.Errorf("Setup.Errors = %v, want the exit code from the tool FailureReason (#652)", setup.Errors)
	}
	if setup.RetryCount != 1 {
		t.Errorf("Setup.RetryCount = %d, want 1 — the fallback-routing stage_failed is the same attempt, not a retry", setup.RetryCount)
	}
	abort := byNode["AbortRun"]
	if abort.ReachedFrom != "Setup" {
		t.Errorf("AbortRun.ReachedFrom = %q, want Setup (#650)", abort.ReachedFrom)
	}
	if abort.RetryCount != 1 || abort.IdenticalRetries {
		t.Errorf("AbortRun retry analysis = (%d, identical=%v), want a single attempt", abort.RetryCount, abort.IdenticalRetries)
	}
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionNoOutput {
			t.Errorf("no_output suggestion fired for %s although the tool error is captured: %s", s.NodeID, s.Message)
		}
		if s.Kind == SuggestionRetryPattern {
			t.Errorf("retry_pattern suggestion fired for a single attempt: %s", s.Message)
		}
	}
}

// TestDiagnose_ElseFallthrough pins #649: a conditional_fallthrough entry whose
// edge_priority is "else" is explained as the section-level default, not as a
// generic "fell back to" edge, so an operator can tell why the funnel fired.
func TestDiagnose_ElseFallthrough(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/else_fallthrough")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	var got []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionConditionalFallthrough {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("got %d conditional-fallthrough suggestions, want 1: %+v", len(got), r.Suggestions)
	}
	s := got[0]
	if s.NodeID != "Classify" {
		t.Errorf("NodeID = %q, want Classify", s.NodeID)
	}
	for _, want := range []string{"else -> Fallback", "ctx.tool_marker = ok", "no unconditional edge"} {
		if !strings.Contains(s.Message, want) {
			t.Errorf("suggestion should mention %q, got: %q", want, s.Message)
		}
	}
}

// TestTruncationSuggestion_PairedElseFallthrough (#649): the paired
// truncation+fallthrough message uses the else phrasing when the routing hop
// was the section-level default, matching the standalone suggestion.
func TestTruncationSuggestion_PairedElseFallthrough(t *testing.T) {
	trs := []truncObservation{{NodeID: "Classify", Stream: "stdout", Limit: 64, CapturedBytes: 64, DroppedBytes: 10, TotalBytes: 74}}
	fb := &fallthroughObservation{
		NodeID: "Classify", EdgeTo: "Fallback", EdgePriority: "else",
		ConditionsTried: []pipeline.ConditionEval{{EdgeTo: "Passthrough", Condition: "ctx.tool_marker = ok"}},
	}
	got := truncationSuggestion(trs, fb).Message
	if !strings.Contains(got, "took the section-level `else -> Fallback` default") {
		t.Errorf("paired message should use the else phrasing, got: %q", got)
	}
	fb.EdgePriority = "weight"
	got = truncationSuggestion(trs, fb).Message
	if !strings.Contains(got, `fell through to "Fallback"`) {
		t.Errorf("non-else pairing keeps the generic phrasing, got: %q", got)
	}
}

// TestFallthroughSuggestion_FailureCascade pins #653: a conditional_fallthrough
// whose edge_priority is "fallback" is explained as the failure cascade
// (fallback_target / defaults.on_failure), not as a generic "fell back to"
// edge, and the paired truncation message uses the same phrasing.
func TestFallthroughSuggestion_FailureCascade(t *testing.T) {
	fb := fallthroughObservation{
		NodeID: "Build", EdgeTo: "Cleanup", EdgePriority: pipeline.EdgePriorityFallback,
		ConditionsTried: []pipeline.ConditionEval{{EdgeTo: "Done", Condition: "ctx.outcome = success"}},
	}
	got := fallthroughSuggestion(fb).Message
	for _, want := range []string{"defaults.on_failure", "-> Cleanup", "ctx.outcome = success", "on fail"} {
		if !strings.Contains(got, want) {
			t.Errorf("suggestion should mention %q, got: %q", want, got)
		}
	}
	trs := []truncObservation{{NodeID: "Build", Stream: "stdout", Limit: 64, CapturedBytes: 64, DroppedBytes: 10, TotalBytes: 74}}
	if got := truncationSuggestion(trs, &fb).Message; !strings.Contains(got, "failure cascade's fallback") {
		t.Errorf("paired message should use the fallback phrasing, got: %q", got)
	}
}

// TestDiagnose_C7_JailDegradedSuggestion pins the SuggestionJailDegraded
// emission (#648): a writable_paths_mode: prefer node that ran UNJAILED on a
// host without Landlock — the suggestion names the node, the declared globs,
// the host reason, says UNJAILED, and never calls the node sandboxed.
func TestDiagnose_C7_JailDegradedSuggestion(t *testing.T) {
	r, err := Diagnose(context.Background(), "testdata/runs/jail_degraded")
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	var got []Suggestion
	for _, s := range r.Suggestions {
		if s.Kind == SuggestionJailDegraded {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("got %d jail-degraded suggestions, want 1", len(got))
	}
	s := got[0]
	if s.NodeID != "FinalCommit" {
		t.Errorf("NodeID = %q, want FinalCommit", s.NodeID)
	}
	for _, want := range []string{"FinalCommit", ".git/**", ".ai/**", "UNJAILED", "Linux kernel 6.2+", "writable_paths_mode: require"} {
		if !strings.Contains(s.Message, want) {
			t.Errorf("suggestion should mention %q, got: %q", want, s.Message)
		}
	}
	if strings.Contains(strings.ToLower(s.Message), "is sandboxed") {
		t.Errorf("suggestion must not describe the node as sandboxed: %q", s.Message)
	}
}
