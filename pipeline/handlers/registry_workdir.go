// ABOUTME: Scopes a child registry's codergen workingDir + tool env root to a
// ABOUTME: subgraph node's working_dir (#814, #420 phase 1).
package handlers

import "github.com/2389-research/tracker/agent/exec"

// appendWorkingDirScope adds child-registry overrides that root the child's
// codergen sessions and tool environment at a subgraph node's working_dir
// (#814). workingDir is the raw attr from the subgraph node. It resolves
// against the parent registry's codergen working dir (WithLLMClient). When no
// codergen working dir is configured but an exec environment is, the env root
// is used as the base instead — unlike CodergenHandler.effectiveWorkingDir,
// which leaves a relative wd as-is when h.workingDir is empty. Empty
// workingDir returns opts unchanged, so a subgraph with no attr inherits the
// parent's directory (existing behavior).
func appendWorkingDirScope(opts []RegistryOption, parentCfg *registryConfig, workingDir string) []RegistryOption {
	if workingDir == "" {
		return opts
	}
	base := parentCfg.workingDir
	if base == "" && parentCfg.execEnv != nil {
		base = parentCfg.execEnv.WorkingDir()
	}
	resolved := resolveWorkingDir(base, workingDir)
	opts = append(opts, WithLLMClient(parentCfg.llmClient, resolved))
	if env := scopeExecutionEnv(parentCfg.execEnv, resolved); env != nil {
		opts = append(opts, WithExecEnvironment(env))
	}
	return opts
}

// scopeExecutionEnv returns env rooted at dir when it supports re-rooting
// (agent/exec.WorkingDirScoper, implemented by LocalEnvironment). A nil env or
// one that cannot be re-rooted is returned unchanged.
func scopeExecutionEnv(env exec.ExecutionEnvironment, dir string) exec.ExecutionEnvironment {
	if env == nil {
		return nil
	}
	if scoper, ok := env.(exec.WorkingDirScoper); ok {
		return scoper.WithWorkingDir(dir)
	}
	return env
}
