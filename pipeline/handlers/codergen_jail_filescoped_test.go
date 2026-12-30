// ABOUTME: Tests for the #280 file-scoped glob + bash refuse-to-start gate.
// ABOUTME: Cross-platform: the refusal fires in G1 authoring before any Landlock probe.
package handlers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/2389-research/tracker/agent"
	execpkg "github.com/2389-research/tracker/agent/exec"
	"github.com/2389-research/tracker/pipeline"
)

// TestConfigureJail_RefusesFileScopedGlobWithBash pins the #280 refusal: any
// file-scoped writable_paths glob (plain file path, leaf wildcard, or a mixed
// list containing one) with bash available is refused at G1 on every host and
// in both writable_paths_mode values.
func TestConfigureJail_RefusesFileScopedGlobWithBash(t *testing.T) {
	cases := []struct {
		name      string
		globs     []string
		offending string
		ancestor  string
	}{
		{"plain file path", []string{"workspace/out.md"}, "workspace/out.md", "workspace/"},
		{"leaf wildcard", []string{"workspace/*.md"}, "workspace/*.md", "workspace/"},
		{"root leaf wildcard", []string{"*.md"}, "*.md", "session anchor"},
		{"mixed list, file glob last", []string{"workspace/**", "workspace/out.md"}, "workspace/out.md", "workspace/"},
		{"mixed list, file glob first", []string{"workspace/*.md", ".ai/sprints/**"}, "workspace/*.md", "workspace/"},
	}
	for _, mode := range []string{"", pipeline.WritablePathsModeRequire, pipeline.WritablePathsModePrefer} {
		for _, tc := range cases {
			name := tc.name
			if mode != "" {
				name += " (" + mode + ")"
			}
			t.Run(name, func(t *testing.T) {
				cwd := t.TempDir()
				env := execpkg.NewLocalEnvironment(cwd)
				cfg := agent.SessionConfig{
					WorkingDir:        cwd,
					WritablePaths:     tc.globs,
					WritablePathsSet:  true,
					WritablePathsMode: mode,
					Backend:           "native",
				}
				setup, err := setupJail(&cfg, env, cwd)
				if err == nil {
					t.Fatalf("setupJail accepted file-scoped globs %v with bash available; want refusal", tc.globs)
				}
				if errors.Is(err, execpkg.ErrLandlockUnavailable) {
					t.Fatalf("refusal is the host probe (%v); the file-scoped check must fire in G1 before G3", err)
				}
				if setup.Enabled || setup.Degraded != nil {
					t.Fatalf("setup = %+v on a refusal, want zero setup", setup)
				}
				if env.CommandWrapper != nil || env.WriteOpener != nil || env.Remover != nil {
					t.Fatal("env hooks wired despite the refusal")
				}
				msg := err.Error()
				for _, want := range []string{tc.offending, "file-scoped", "directory ancestor", "tool_access", "directory-scoped", tc.ancestor} {
					if !strings.Contains(msg, want) {
						t.Errorf("refusal message missing %q: %s", want, msg)
					}
				}
			})
		}
	}
}

// TestConfigureJail_AcceptsDirectoryScopedOrNoBash pins the accepted side:
// directory-scoped globs with bash are unchanged, and a file-scoped glob is
// accepted once bash is removed via tool_access.
func TestConfigureJail_AcceptsDirectoryScopedOrNoBash(t *testing.T) {
	cases := []struct {
		name       string
		globs      []string
		toolAccess string
	}{
		{"directory glob + bash", []string{"workspace/**"}, ""},
		{"nested directory glob + bash", []string{".ai/sprints/**"}, ""},
		{"trailing slash directory + bash", []string{"dir/"}, ""},
		{"file glob + tool_access read_only", []string{"workspace/out.md"}, "read_only"},
		{"leaf wildcard + tool_access none", []string{"workspace/*.md"}, "none"},
		{"file glob + typo tool_access (fail-closed restricted)", []string{"workspace/out.md"}, "noen"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cwd := t.TempDir()
			env := execpkg.NewLocalEnvironment(cwd)
			cfg := agent.SessionConfig{
				WorkingDir:       cwd,
				WritablePaths:    tc.globs,
				WritablePathsSet: true,
				ToolAccess:       tc.toolAccess,
				Backend:          "native",
			}
			_, err := setupJail(&cfg, env, cwd)
			if err != nil && !errors.Is(err, execpkg.ErrLandlockUnavailable) {
				t.Fatalf("setupJail refused accepted config %v (tool_access=%q): %v", tc.globs, tc.toolAccess, err)
			}
		})
	}
}

// TestExecute_FileScopedGlobBashRefusalIsRoutableFail runs the full refusal
// path: node attrs → buildConfig → NativeBackend.resolveRunEnv (jailRefusedError)
// → handleRunError → non-retryable, routable OutcomeFail.
func TestExecute_FileScopedGlobBashRefusalIsRoutableFail(t *testing.T) {
	workdir := t.TempDir()
	h := NewCodergenHandler(&fakeCompleter{responseText: "done"}, workdir)
	h.env = execpkg.NewLocalEnvironment(workdir)
	node := &pipeline.Node{ID: "FileWriter", Shape: "box", Handler: "codergen", Attrs: map[string]string{
		"prompt":         "write the file",
		"writable_paths": "workspace/out.md",
	}}
	outcome, err := h.Execute(context.Background(), node, pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("Execute returned handler error %v; want a routable OutcomeFail", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Fatalf("Status = %q, want %q", outcome.Status, pipeline.OutcomeFail)
	}
	for _, want := range []string{"FileWriter", "workspace/out.md", "file-scoped", "tool_access"} {
		if !strings.Contains(outcome.FailureReason, want) {
			t.Errorf("FailureReason missing %q: %s", want, outcome.FailureReason)
		}
	}
}
