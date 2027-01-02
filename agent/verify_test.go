// ABOUTME: Tests for detectVerifyCommand build-system auto-detection.
package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveBreachVerifier_ExplicitCommandOnly(t *testing.T) {
	// Explicit command → a verifier is returned regardless of VerifyAfterEdit.
	v := resolveBreachVerifier(SessionConfig{
		VerifyAfterEdit: false,
		VerifyCommand:   "true",
		WorkingDir:      t.TempDir(),
	})
	if v == nil {
		t.Fatal("expected a verifier when VerifyCommand is set, got nil")
	}
	if v.cmd != "true" {
		t.Errorf("verifier.cmd = %q, want %q", v.cmd, "true")
	}

	// No explicit command → nil, even in a Go module dir (NO auto-detection).
	goModDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(goModDir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolveBreachVerifier(SessionConfig{VerifyCommand: "", WorkingDir: goModDir}); got != nil {
		t.Errorf("expected nil (no auto-detect for breach verify), got verifier cmd=%q", got.cmd)
	}
}

func TestDetectVerifyCommand_GoProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := detectVerifyCommand(dir)
	want := "go test ./..."
	if got != want {
		t.Errorf("detectVerifyCommand = %q, want %q", got, want)
	}
}

func TestDetectVerifyCommand_NodeProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"test","scripts":{"test":"jest"}}`), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := detectVerifyCommand(dir)
	want := "npm test"
	if got != want {
		t.Errorf("detectVerifyCommand = %q, want %q", got, want)
	}
}

func TestDetectVerifyCommand_CargoProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]\nname = \"test\"\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := detectVerifyCommand(dir)
	want := "cargo test"
	if got != want {
		t.Errorf("detectVerifyCommand = %q, want %q", got, want)
	}
}

func TestDetectVerifyCommand_MakefileWithTestTarget(t *testing.T) {
	dir := t.TempDir()
	makefile := ".PHONY: test\ntest:\n\techo running tests\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := detectVerifyCommand(dir)
	want := "make test"
	if got != want {
		t.Errorf("detectVerifyCommand = %q, want %q", got, want)
	}
}

func TestDetectVerifyCommand_MakefileWithoutTestTarget(t *testing.T) {
	dir := t.TempDir()
	// Makefile exists but has no "test:" target — should fall through to "".
	makefile := ".PHONY: build\nbuild:\n\tgo build ./...\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := detectVerifyCommand(dir)
	if got != "" {
		t.Errorf("detectVerifyCommand = %q, want %q (Makefile without test: target)", got, "")
	}
}

func TestDetectVerifyCommand_MakefileNoFalsePositive(t *testing.T) {
	// Targets like "unittest:" or "integration_test:" must NOT match.
	dir := t.TempDir()
	makefile := ".PHONY: unittest\nunittest:\n\tgo test ./...\n\n.PHONY: integration_test\nintegration_test:\n\tgo test -tags integration ./...\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := detectVerifyCommand(dir)
	if got != "" {
		t.Errorf("detectVerifyCommand = %q, want %q (unittest: and integration_test: must not match test:)", got, "")
	}
}

func TestDetectVerifyCommand_PytestIni(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pytest.ini"), []byte("[pytest]\n"), 0o644) //nolint:errcheck
	cmd := detectVerifyCommand(dir)
	if cmd != "pytest" {
		t.Errorf("got %q, want pytest", cmd)
	}
}

func TestDetectVerifyCommand_PyprojectToml(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[tool.pytest.ini_options]\n"), 0o644) //nolint:errcheck
	cmd := detectVerifyCommand(dir)
	if cmd != "pytest" {
		t.Errorf("got %q, want pytest", cmd)
	}
}

func TestDetectVerifyCommand_PyprojectWithoutPytest(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[tool.black]\nline-length = 88\n"), 0o644) //nolint:errcheck
	cmd := detectVerifyCommand(dir)
	if cmd != "" {
		t.Errorf("pyproject without pytest section should return empty, got %q", cmd)
	}
}

func TestDetectVerifyCommand_NoMarkers(t *testing.T) {
	dir := t.TempDir()
	// Completely empty directory.

	got := detectVerifyCommand(dir)
	if got != "" {
		t.Errorf("detectVerifyCommand = %q, want %q (empty dir)", got, "")
	}
}

func TestDetectVerifyCommand_PriorityGoOverNode(t *testing.T) {
	// go.mod takes priority over package.json (Go first in the list).
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatalf("WriteFile go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{}`), 0644); err != nil {
		t.Fatalf("WriteFile package.json: %v", err)
	}

	got := detectVerifyCommand(dir)
	want := "go test ./..."
	if got != want {
		t.Errorf("detectVerifyCommand = %q, want %q (go.mod should take priority)", got, want)
	}
}

func TestTruncateTail(t *testing.T) {
	tests := []struct {
		name string
		s    string
		n    int
		want string
	}{
		{
			name: "short string unchanged",
			s:    "hello",
			n:    10,
			want: "hello",
		},
		{
			name: "exact length unchanged",
			s:    "hello",
			n:    5,
			want: "hello",
		},
		{
			// prefix is "...(truncated)\n" (15 bytes); n=20 → keep=5 → last 5 chars kept.
			// Total returned: 15+5 = 20 bytes, within the cap.
			name: "long string truncated from front",
			s:    "abcdefghijklmnopqrstuvwxyz567890",
			n:    20,
			want: "...(truncated)\n67890",
		},
		{
			// n smaller than prefix: no room for prefix, return raw tail (within n bytes)
			name: "n smaller than prefix",
			s:    "abcdefghij",
			n:    5,
			want: "fghij",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateTail(tc.s, tc.n)
			if got != tc.want {
				t.Errorf("truncateTail(%q, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
			}
		})
	}
}

func TestIsEditTool(t *testing.T) {
	editTools := []string{"write", "edit", "apply_patch", "generate_code", "write_enriched_sprint", "dispatch_sprints"}
	for _, name := range editTools {
		if !isEditTool(name) {
			t.Errorf("isEditTool(%q) = false, want true", name)
		}
	}

	nonEditTools := []string{"read", "grep_search", "glob", "bash", "spawn_agent", "report_status", "notebook_edit"}
	for _, name := range nonEditTools {
		if isEditTool(name) {
			t.Errorf("isEditTool(%q) = true, want false", name)
		}
	}
}

func TestTwoPhaseVerify_BroadRunsAfterFocusedPasses(t *testing.T) {
	dir := t.TempDir()

	// Create a script that always passes for focused, fails for broad.
	focusedScript := filepath.Join(dir, "focused.sh")
	os.WriteFile(focusedScript, []byte("#!/bin/sh\nexit 0\n"), 0755) //nolint:errcheck

	broadScript := filepath.Join(dir, "broad.sh")
	os.WriteFile(broadScript, []byte("#!/bin/sh\necho 'FAIL: test_regression'\nexit 1\n"), 0755) //nolint:errcheck

	v := &verifier{
		cmd:      focusedScript,
		broadCmd: broadScript,
		workDir:  dir,
	}

	res, err := v.run(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Broad test fails, so overall verification should fail.
	if res.Passed {
		t.Error("expected verification to fail due to broad test failure")
	}
	if res.ExitCode == 0 {
		t.Error("expected non-zero exit code from broad test")
	}
	if !strings.Contains(res.Output, "test_regression") {
		t.Errorf("expected broad test output, got %q", res.Output)
	}
}

func TestTwoPhaseVerify_NoBroadCommand(t *testing.T) {
	dir := t.TempDir()

	script := filepath.Join(dir, "pass.sh")
	os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0755) //nolint:errcheck

	v := &verifier{
		cmd:     script,
		workDir: dir,
	}

	res, err := v.run(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Passed {
		t.Error("expected verification to pass with no broad command")
	}
}

// The verify command runs tests the model wrote, so it gets the
// credential-filtered environment, never Tracker's provider keys.
func TestVerifierRunCommandStripsSensitiveEnv(t *testing.T) {
	t.Setenv("TRACKER_PASS_ENV", "")
	t.Setenv("OPENAI_COMPAT_API_KEY", "sentinel-provider-key")
	t.Setenv("TRACKER_TEST_PLAIN_VAR", "plain-value")
	v := &verifier{
		cmd:     `printf '%s|%s' "${OPENAI_COMPAT_API_KEY-unset}" "${TRACKER_TEST_PLAIN_VAR-unset}"`,
		workDir: t.TempDir(),
	}

	res, err := v.run(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(res.Output, "sentinel-provider-key") {
		t.Fatalf("verify command saw the provider key: %q", res.Output)
	}
	if !strings.Contains(res.Output, "unset|plain-value") {
		t.Errorf("expected the key unset and the plain variable kept, got %q", res.Output)
	}
}
