//go:build !windows

// ABOUTME: Re-roots a LocalEnvironment at a new working dir for a subgraph child (#814).
package exec

import "path/filepath"

// WithWorkingDir returns a copy of the environment rooted at dir. Every other
// field (CommandWrapper, WriteOpener, Remover) is preserved so a scoped child
// keeps the parent environment's policy hooks. The path is made absolute the
// same way NewLocalEnvironment resolves it.
func (e *LocalEnvironment) WithWorkingDir(dir string) ExecutionEnvironment {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	clone := *e
	clone.workDir = abs
	return &clone
}
