// ABOUTME: The environment the ACP backend hands an agent process and its --version probe: full passthrough by default,
// ABOUTME: provider keys and base URLs stripped with TRACKER_STRIP_ACP_KEYS=1, which also applies on top of terminal commands' exec.CommandEnv.
// ABOUTME: Also the one credential prefix filter in this package (filterEnvByPrefixes/hasPrefixFrom) that both backends' lists feed.
package handlers

import (
	"os"
	"strings"
)

// acpStrippedPrefixes are env var prefixes stripped from ACP agent subprocesses.
// ACP agents (Claude Code, Codex, Gemini CLI) handle their own auth natively
// via subscription/OAuth — injecting tracker's API keys and base URLs overrides
// the agent's own auth and can redirect it to the wrong endpoint (e.g. a
// Cloudflare AI Gateway that doesn't support the agent's protocol).
//
// It is the claude-code list (providerKeyPrefixes) plus OPENROUTER_API_KEY: an
// ACP bridge may honor an OpenRouter key, and TRACKER_STRIP_ACP_KEYS=1 is the
// operator's credential strip for third-party bridges. The claude CLI never
// reads OPENROUTER_API_KEY, so providerKeyPrefixes deliberately leaves it out
// (#834). envpolicy_test.go pins the difference.
var acpStrippedPrefixes = []string{
	"ANTHROPIC_API_KEY=",
	"OPENAI_API_KEY=",
	"OPENAI_COMPAT_API_KEY=",
	"GEMINI_API_KEY=",
	"GOOGLE_API_KEY=",
	"ANTHROPIC_BASE_URL=",
	"OPENAI_BASE_URL=",
	"OPENAI_COMPAT_BASE_URL=",
	"GEMINI_BASE_URL=",
	"GOOGLE_BASE_URL=",
	"OPENROUTER_API_KEY=",
}

// buildEnvForACP returns the environment for ACP agent subprocesses.
// ACP bridges handle their own credential routing internally, so the full
// environment (including API keys) is passed through by default.
// Set TRACKER_STRIP_ACP_KEYS=1 to strip provider keys (e.g., when bridges
// should use subscription auth instead of API key auth).
func buildEnvForACP() []string {
	if stripACPKeys() {
		return filterEnvForACP(os.Environ())
	}
	return os.Environ()
}

// stripACPKeys reports whether the operator set TRACKER_STRIP_ACP_KEYS=1.
func stripACPKeys() bool {
	return os.Getenv("TRACKER_STRIP_ACP_KEYS") == "1"
}

// filterEnvForACP strips the ACP credential prefixes from env. Stripping an
// environment the caller already built (a terminal's exec.CommandEnv) is the
// same rule as stripping os.Environ for the agent, so both go through the one
// filter below.
func filterEnvForACP(env []string) []string {
	return filterEnvByPrefixes(env, acpStrippedPrefixes)
}

// filterEnvByPrefixes returns env without every entry whose variable name plus
// "=" is one of prefixes. The prefixes carry their trailing "=", so a match is
// the whole name: OPENAI_API_KEY= drops OPENAI_API_KEY and leaves a lookalike
// (OPENAI_API_KEY_EXTRA, MY_OPENAI_API_KEY) in place.
func filterEnvByPrefixes(env, prefixes []string) []string {
	clean := make([]string, 0, len(env))
	for _, e := range env {
		if !hasPrefixFrom(e, prefixes) {
			clean = append(clean, e)
		}
	}
	return clean
}

// hasPrefixFrom reports whether envVar starts with any of prefixes.
func hasPrefixFrom(envVar string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(envVar, prefix) {
			return true
		}
	}
	return false
}
