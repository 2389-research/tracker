// ABOUTME: Early LLM client resolution for the TUI path — the client is built
// ABOUTME: up front so native autopilot has an interviewer; the library owns
// ABOUTME: the "is a missing client fatal?" rule (tracker_client_needs.go).
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/2389-research/tracker/llm"
)

// resolveLLMClientEarly builds the LLM client for the TUI's own consumers
// (autopilot interviewer, setupTUIProgram). It never decides whether a missing
// client is fatal: the library's resolveCompleter — tracker_client_needs.go:20-47
// — owns that rule, applied when NewEngineFromGraph assembles the engine. The
// caller leaves Config.LLMClient nil on failure so the library makes the call.
//
// A headless global backend (claude-code / acp) never uses the native client,
// so the CLI prints its note here. The build error is returned so runTUI can
// show the CLI's no-providers setup hint when the library does reject it.
func resolveLLMClientEarly(backend string) (*llm.Client, error) {
	llmClient, err := buildLLMClient()
	if err == nil {
		return llmClient, nil
	}
	if backend == "claude-code" || backend == "acp" {
		fmt.Fprintf(os.Stderr, "note: no native LLM client (%v) — using %s for all LLM calls\n", err, backend)
	}
	return nil, err
}

// engineStartError picks the CLI-facing message for a NewEngineFromGraph
// failure when the early client build also failed. The library rejected the
// missing client as fatal, so the CLI shows its actionable no-providers setup
// hint instead of the bare wrapped error; every other failure passes through.
func engineStartError(err, llmErr error) error {
	if llmErr != nil && errors.Is(err, llm.ErrNoProviders) {
		return formatLLMClientError(err)
	}
	return err
}
