// ABOUTME: Golden tests for the shared per-instance log schema — writer output and parser round-trip.
package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/2389-research/tracker/cmd/tracker-swebench/internal/agentsummary"
)

// TestInstanceLogGoldenFixture parses the existing synthetic `.log` fixture
// (writeInstanceLog in analyze_test.go) through the shared schema.
func TestInstanceLogGoldenFixture(t *testing.T) {
	dir := t.TempDir()
	writeInstanceLog(t, dir, "django__django-11099", 12, "2m3s", 120000, 4000,
		"clone repo: docker exec swe: exit status 128\nstderr: fatal: repository not found")

	d := &perInstanceData{}
	if err := parseInstanceLog(filepath.Join(dir, "django__django-11099.log"), d); err != nil {
		t.Fatalf("parseInstanceLog: %v", err)
	}
	if d.InstanceID != "django__django-11099" {
		t.Errorf("InstanceID = %q", d.InstanceID)
	}
	if d.Turns != 12 {
		t.Errorf("Turns = %d, want 12", d.Turns)
	}
	if d.Elapsed != "2m3s" || d.ElapsedSecs != 123 {
		t.Errorf("Elapsed = %q / %d, want 2m3s / 123", d.Elapsed, d.ElapsedSecs)
	}
	if d.InputTokens != 120000 || d.OutputTokens != 4000 {
		t.Errorf("Tokens = %d/%d, want 120000/4000", d.InputTokens, d.OutputTokens)
	}
	wantErr := "clone repo: docker exec swe: exit status 128\nstderr: fatal: repository not found"
	if d.ErrorMsg != wantErr {
		t.Errorf("ErrorMsg = %q, want %q", d.ErrorMsg, wantErr)
	}
	if d.ErrorClass != "setup" {
		t.Errorf("ErrorClass = %q, want setup", d.ErrorClass)
	}
}

// TestWriteInstanceRunLogGolden pins the writer's exact output and proves it
// round-trips through the shared parser. Legacy patch_lines keys in old logs
// are ignored by the parser.
func TestWriteInstanceRunLogGolden(t *testing.T) {
	dir := t.TempDir()
	inst := Instance{InstanceID: "sympy__sympy-11870"}
	summary := agentsummary.Summary{Turns: 3, InputTokens: 100, OutputTokens: 20}
	writeInstanceRunLog(dir, inst, 90*time.Second, summary,
		errors.New("agent-runner: boom"), errors.New("disk full"))

	path := filepath.Join(dir, "sympy__sympy-11870.log")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	want := "instance_id: sympy__sympy-11870\n" +
		"elapsed: 1m30s\n" +
		"turns: 3\n" +
		"input_tokens: 100\n" +
		"output_tokens: 20\n" +
		"write_prediction_error: disk full\n" +
		"error: agent-runner: boom\n"
	if got := string(raw); got != want {
		t.Errorf("log content:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(string(raw), "patch_lines") {
		t.Errorf("dropped patch_lines key still written: %s", raw)
	}

	d := &perInstanceData{}
	if err := parseInstanceLog(path, d); err != nil {
		t.Fatalf("parseInstanceLog: %v", err)
	}
	if d.Turns != 3 || d.InputTokens != 100 || d.OutputTokens != 20 {
		t.Errorf("parsed stats = turns %d tokens %d/%d", d.Turns, d.InputTokens, d.OutputTokens)
	}
	if d.ErrorClass != "harness" {
		t.Errorf("write_prediction_error class = %q, want harness", d.ErrorClass)
	}
	if d.ErrorMsg != "disk full\nagent-runner: boom" {
		t.Errorf("ErrorMsg = %q, want disk full + run error", d.ErrorMsg)
	}

	// Legacy fixture line must still parse.
	legacy := filepath.Join(dir, "legacy.log")
	content := "instance_id: legacy__x-1\nelapsed: 5s\nturns: 2\npatch_lines: 9\n"
	if err := os.WriteFile(legacy, []byte(content), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	ld := &perInstanceData{}
	if err := parseInstanceLog(legacy, ld); err != nil {
		t.Fatalf("parse legacy: %v", err)
	}
	if ld.InstanceID != "legacy__x-1" || ld.Turns != 2 {
		t.Errorf("legacy parse = %+v", ld)
	}
}
