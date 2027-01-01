//go:build !windows

// ABOUTME: Tests for LocalEnvironment.WithWorkingDir (#814) — a scoped copy
// ABOUTME: must not mutate the parent env and must keep the parent SessionRoot.
package exec

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLocalEnvironment_WithWorkingDirDoesNotMutateParent(t *testing.T) {
	parentDir := t.TempDir()
	childDir := t.TempDir()
	otherDir := t.TempDir()
	parent := NewLocalEnvironment(parentDir)
	parent.CommandWrapper = func(c *exec.Cmd) *exec.Cmd { return c }

	scopedRaw := parent.WithWorkingDir(childDir)
	scoped, ok := scopedRaw.(*LocalEnvironment)
	if !ok {
		t.Fatalf("WithWorkingDir returned %T, want *LocalEnvironment", scopedRaw)
	}

	if parent.WorkingDir() != parentDir {
		t.Errorf("parent WorkingDir mutated to %q, want %q", parent.WorkingDir(), parentDir)
	}
	if parent.SessionRoot() != parentDir {
		t.Errorf("parent SessionRoot = %q, want %q", parent.SessionRoot(), parentDir)
	}
	if scoped.WorkingDir() != childDir {
		t.Errorf("scoped WorkingDir = %q, want %q", scoped.WorkingDir(), childDir)
	}
	if scoped.SessionRoot() != parentDir {
		t.Errorf("scoped SessionRoot = %q, want parent root %q", scoped.SessionRoot(), parentDir)
	}
	if scoped.CommandWrapper == nil {
		t.Error("scoped env dropped the parent's CommandWrapper hook")
	}

	// A nested scope keeps the original parent root, not the intermediate one.
	nested, ok := scoped.WithWorkingDir(otherDir).(*LocalEnvironment)
	if !ok {
		t.Fatalf("nested WithWorkingDir returned %T, want *LocalEnvironment", nested)
	}
	if nested.WorkingDir() != otherDir {
		t.Errorf("nested WorkingDir = %q, want %q", nested.WorkingDir(), otherDir)
	}
	if nested.SessionRoot() != parentDir {
		t.Errorf("nested SessionRoot = %q, want original parent root %q", nested.SessionRoot(), parentDir)
	}
	if got := filepath.Base(nested.WorkingDir()); got != filepath.Base(otherDir) {
		t.Errorf("nested WorkingDir base = %q, want %q", got, filepath.Base(otherDir))
	}
}
