// ABOUTME: The environment the claude-code backend hands the claude CLI: Tracker's environment with the five provider
// ABOUTME: keys and their base URLs stripped so the CLI uses subscription auth (TRACKER_PASS_API_KEYS=1 keeps them).
package handlers

import "os"

// providerKeyPrefixes are environment variable prefixes that should be stripped
// from the claude subprocess environment. When these keys are present, the
// claude CLI uses them for API auth instead of the user's Max/Pro subscription
// OAuth token. Stripping them ensures the subprocess uses subscription auth.
// Each key's base URL goes with it: claude honors ANTHROPIC_BASE_URL, and a
// gateway URL Tracker loaded for the native backend would otherwise receive
// claude's subscription login (#677). Users who need API key auth, or route
// claude through a gateway on purpose, set TRACKER_PASS_API_KEYS=1 to keep
// both.
//
// OPENROUTER_API_KEY is deliberately not on this list (#834): claude never
// reads it, so keeping or stripping it cannot move claude's auth or routing,
// and this list is the billing/routing control for the keys claude honors, not
// a credential boundary. acpStrippedPrefixes does strip it — an ACP bridge may
// honor it. envpolicy_test.go pins the difference.
var providerKeyPrefixes = []string{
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
}

// buildEnv constructs the environment for the claude subprocess.
// Strips LLM provider API keys and their base URLs so the claude CLI uses subscription auth
// (Max/Pro OAuth) instead of consuming API credits. The full parent
// environment is passed through otherwise — Claude Code needs access to
// its config directory, SSH agent, and other system state.
//
// The Bash commands, hooks and MCP servers claude starts inherit this
// environment, and Tracker can't filter them from outside. Tracker does not
// set Claude Code's own scrub (CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1): under the
// bypassPermissions mode Tracker defaults to, it also makes claude refuse
// $VAR expansions, env and sh -c (#660). An operator can export it; it
// passes through like any other variable.
func buildEnv() []string {
	if os.Getenv("TRACKER_PASS_API_KEYS") == "1" {
		return os.Environ()
	}
	return filterEnvByPrefixes(os.Environ(), providerKeyPrefixes)
}

// ClaudeCLIEnv is the environment the claude-code backend launches the claude
// CLI with (buildEnv). Callers outside this package that run the same binary,
// such as tracker doctor's --version probe, use it so a probe never gets keys
// the launch strips.
func ClaudeCLIEnv() []string {
	return buildEnv()
}
