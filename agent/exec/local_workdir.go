//go:build !windows

// ABOUTME: Re-roots a LocalEnvironment at a new working dir for a subgraph child (#814).
package exec

import "path/filepath"

// SessionRoot returns the directory the writable_paths jail validates against:
// the parent run workdir for an environment re-rooted by WithWorkingDir, else
// WorkingDir(). NativeBackend.jailSessionRoot uses it so a scoped subgraph
// working_dir cannot relocate the jail anchor outside the parent run workdir.
func (e *LocalEnvironment) SessionRoot() string {
	if e.sessionRoot != "" {
		return e.sessionRoot
	}
	return e.workDir
}

// WithWorkingDir returns a copy of the environment rooted at dir. Every other
// field (CommandWrapper, WriteOpener, Remover) is preserved so a scoped child
// keeps the parent environment's policy hooks. The path is made absolute the
// same way NewLocalEnvironment resolves it. The copy's SessionRoot stays the
// parent env's root (preserved across nested scopes) so a subgraph working_dir
// cannot relocate the writable_paths jail anchor outside the run workdir.
func (e *LocalEnvironment) WithWorkingDir(dir string) ExecutionEnvironment {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	clone := *e
	clone.workDir = abs
	clone.sessionRoot = e.SessionRoot()
	return &clone
}
