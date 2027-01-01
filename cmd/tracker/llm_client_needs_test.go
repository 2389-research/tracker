// ABOUTME: The TUI path builds the LLM client early (native autopilot needs an
// ABOUTME: interviewer) and leaves the fatal-or-tolerated decision to the library.
package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/2389-research/tracker/llm"
)

func clearProviderEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OPENAI_COMPAT_API_KEY", "TRACKER_OPENAI_AUTH", "TRACKER_GATEWAY_URL"} {
		t.Setenv(k, "")
	}
}

// TestResolveLLMClientEarly_NoKeysDefersToLibrary: with no provider env the
// early build fails, and the error carries llm.ErrNoProviders so runTUI can
// hand the fatal-or-tolerated decision to tracker's resolveCompleter (which
// owns the rule; see tracker_client_needs_test.go for the policy itself).
func TestResolveLLMClientEarly_NoKeysDefersToLibrary(t *testing.T) {
	clearProviderEnv(t)
	client, err := resolveLLMClientEarly("native")
	if client != nil || err == nil {
		t.Fatalf("no keys: client=%v err=%v, want nil client and a build error", client, err)
	}
	if !errors.Is(err, llm.ErrNoProviders) {
		t.Fatalf("err = %v, want wrapping llm.ErrNoProviders so the library can classify it", err)
	}
}

// TestResolveLLMClientEarly_HeadlessBackendPrintsNote: a claude-code/acp global
// backend prints the CLI's note: line and still returns no client + the error,
// because the note is the CLI's only responsibility here.
func TestResolveLLMClientEarly_HeadlessBackendPrintsNote(t *testing.T) {
	for _, backend := range []string{"claude-code", "acp"} {
		t.Run(backend, func(t *testing.T) {
			clearProviderEnv(t)
			var (
				client *llm.Client
				err    error
			)
			out := captureStderr(t, func() { client, err = resolveLLMClientEarly(backend) })
			if client != nil || err == nil {
				t.Fatalf("client=%v err=%v, want nil client and the deferred error", client, err)
			}
			if !strings.Contains(out, "note: no native LLM client") {
				t.Errorf("stderr = %q, want the note: line", out)
			}
			if !strings.Contains(out, backend) {
				t.Errorf("stderr = %q, want the backend name %q in the note", out, backend)
			}
		})
	}
}

// TestResolveLLMClientEarly_NativeBackendSilent: a non-headless backend never
// prints the note — the library's error is the user-facing message.
func TestResolveLLMClientEarly_NativeBackendSilent(t *testing.T) {
	clearProviderEnv(t)
	out := captureStderr(t, func() { _, _ = resolveLLMClientEarly("") })
	if strings.Contains(out, "note:") {
		t.Errorf("stderr = %q, want no note: line for a non-headless backend", out)
	}
}

func TestCLIBackendAutoRejected(t *testing.T) {
	err := validateBackend("auto")
	if err == nil || !strings.Contains(err.Error(), "auto") {
		t.Fatalf("--backend auto: err = %v, want rejection", err)
	}
}

// TestEngineStartError_NoProvidersHint: when the library rejects the early
// client as fatal for lack of providers, the CLI shows its setup hint; any
// other failure — or a run where no early client build failed — passes through.
func TestEngineStartError_NoProvidersHint(t *testing.T) {
	llmErr := errors.New("early build failed")
	noProviders := fmt.Errorf("create LLM client: %w", llm.ErrNoProviders)

	if got := engineStartError(noProviders, llmErr).Error(); !strings.Contains(got, "export ANTHROPIC_API_KEY=") {
		t.Errorf("no-providers rejection: got %q, want the setup hint", got)
	}
	if got := engineStartError(errors.New("boom"), llmErr).Error(); got != "boom" {
		t.Errorf("other error: got %q, want %q", got, "boom")
	}
	if got := engineStartError(noProviders, nil).Error(); got != noProviders.Error() {
		t.Errorf("no early failure: got %q, want the library error verbatim", got)
	}
}
