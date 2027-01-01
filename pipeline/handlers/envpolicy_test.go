// ABOUTME: Cross-check that the claude-code and ACP strip lists agree with the env registry (#659).
// ABOUTME: Every name a backend strips from a child must be a registered provider key or base URL.
// ABOUTME: Pins the shared prefix filter both lists feed and the deliberate OPENROUTER_API_KEY difference (#834).
package handlers

import (
	"slices"
	"strings"
	"testing"

	"github.com/2389-research/tracker/internal/envpolicy"
)

func TestBackendStripListsRegisteredInEnvpolicy(t *testing.T) {
	registered := map[string]bool{}
	for _, n := range envpolicy.ProviderKeyVars() {
		registered[n] = true
	}
	for _, n := range envpolicy.ProviderBaseURLVars() {
		registered[n] = true
	}
	lists := map[string][]string{
		"backend_claudecode providerKeyPrefixes": providerKeyPrefixes,
		"backend_acp acpStrippedPrefixes":        acpStrippedPrefixes,
	}
	for list, prefixes := range lists {
		for _, p := range prefixes {
			name := strings.TrimSuffix(p, "=")
			if !registered[name] {
				t.Errorf("%s strips %s, which envpolicy does not list as a provider key or base URL", list, name)
			}
		}
	}
}

// TestFilterEnvByPrefixesStripsOnlyPrefixedEntries pins the one credential env
// filter (#834): an entry goes when its name plus "=" is a listed prefix, and
// every other entry survives in order. The prefix carries the "=", so a
// lookalike variable name is not stripped, and the match is anchored at the
// start of the name.
func TestFilterEnvByPrefixesStripsOnlyPrefixedEntries(t *testing.T) {
	env := []string{
		"ANTHROPIC_API_KEY=sk-ant",
		"OPENAI_API_KEY=sk",
		"OPENAI_API_KEY_EXTRA=kept",
		"MY_OPENAI_API_KEY=kept",
		"HOME=/home/me",
		"PATH=/usr/bin",
	}
	want := []string{
		"OPENAI_API_KEY_EXTRA=kept",
		"MY_OPENAI_API_KEY=kept",
		"HOME=/home/me",
		"PATH=/usr/bin",
	}
	if got := filterEnvByPrefixes(env, providerKeyPrefixes); !slices.Equal(got, want) {
		t.Errorf("filterEnvByPrefixes(providerKeyPrefixes) = %q, want %q", got, want)
	}
	if got := filterEnvByPrefixes(env, acpStrippedPrefixes); !slices.Equal(got, want) {
		t.Errorf("filterEnvByPrefixes(acpStrippedPrefixes) = %q, want %q", got, want)
	}
	if got := filterEnvByPrefixes(nil, acpStrippedPrefixes); len(got) != 0 {
		t.Errorf("filterEnvByPrefixes(nil) = %q, want empty", got)
	}
}

// TestHasPrefixFrom pins the predicate behind the filter: it matches an
// assignment to a listed name (prefix plus "=") and refuses a longer name.
func TestHasPrefixFrom(t *testing.T) {
	cases := []struct {
		envVar string
		want   bool
	}{
		{"ANTHROPIC_API_KEY=sk", true},
		{"ANTHROPIC_API_KEY=", true},
		{"ANTHROPIC_API_KEY", false},
		{"ANTHROPIC_API_KEY_EXTRA=sk", false},
		{"MY_ANTHROPIC_API_KEY=sk", false},
		{"ANTHROPIC_BASE_URL=https://gw.invalid", true},
		{"MY_SERVICE_BASE_URL=https://svc.invalid", false},
		{"HOME=/home/me", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := hasPrefixFrom(tc.envVar, acpStrippedPrefixes); got != tc.want {
			t.Errorf("hasPrefixFrom(%q, acpStrippedPrefixes) = %v, want %v", tc.envVar, got, tc.want)
		}
		if got := hasPrefixFrom(tc.envVar, providerKeyPrefixes); got != tc.want {
			t.Errorf("hasPrefixFrom(%q, providerKeyPrefixes) = %v, want %v", tc.envVar, got, tc.want)
		}
	}
}

// TestStripListsAgreeExceptOpenRouter records the one deliberate difference
// between the two backend strip lists (#834). The ACP list is the claude list
// plus OPENROUTER_API_KEY: an ACP bridge may honor an OpenRouter key, while the
// claude CLI never reads it and its list is a billing/routing control for the
// keys claude honors. A change to either side has to state itself here.
func TestStripListsAgreeExceptOpenRouter(t *testing.T) {
	for _, list := range []struct {
		name     string
		prefixes []string
	}{
		{"providerKeyPrefixes", providerKeyPrefixes},
		{"acpStrippedPrefixes", acpStrippedPrefixes},
	} {
		seen := map[string]bool{}
		for _, p := range list.prefixes {
			if !strings.HasSuffix(p, "=") {
				t.Errorf("%s: prefix %q must end with \"=\" so it matches the whole variable name", list.name, p)
			}
			if seen[p] {
				t.Errorf("%s: duplicate prefix %q", list.name, p)
			}
			seen[p] = true
		}
	}

	claude := slices.Clone(providerKeyPrefixes)
	acp := slices.Clone(acpStrippedPrefixes)
	slices.Sort(claude)
	slices.Sort(acp)

	wantACP := append(slices.Clone(claude), "OPENROUTER_API_KEY=")
	slices.Sort(wantACP)
	if !slices.Equal(acp, wantACP) {
		t.Errorf("acpStrippedPrefixes = %q, want providerKeyPrefixes plus OPENROUTER_API_KEY (%q)", acpStrippedPrefixes, wantACP)
	}
	if hasPrefixFrom("OPENROUTER_API_KEY=sk-or", providerKeyPrefixes) {
		t.Error("providerKeyPrefixes strips OPENROUTER_API_KEY; if that is the new decision, say so in both list comments and this test")
	}
}

// TestOpenRouterKeyReachesClaudeButNotACP holds the asymmetry #834 resolves to
// the running behaviour: claude's environment keeps OPENROUTER_API_KEY (claude
// never reads it, so the strip would buy nothing), and an ACP agent's
// environment under TRACKER_STRIP_ACP_KEYS=1 drops it with the other provider
// credentials.
func TestOpenRouterKeyReachesClaudeButNotACP(t *testing.T) {
	t.Setenv("TRACKER_PASS_API_KEYS", "")
	t.Setenv("TRACKER_STRIP_ACP_KEYS", "1")
	t.Setenv("OPENROUTER_API_KEY", "sk-or-sentinel")

	carries := func(env []string) bool {
		for _, e := range env {
			if strings.HasPrefix(e, "OPENROUTER_API_KEY=") {
				return true
			}
		}
		return false
	}
	if !carries(buildEnv()) {
		t.Error("claude env: OPENROUTER_API_KEY stripped, want it passed through (claude never reads it; see providerKeyPrefixes)")
	}
	if carries(buildEnvForACP()) {
		t.Error("ACP env with TRACKER_STRIP_ACP_KEYS=1: OPENROUTER_API_KEY kept, want it stripped with the other provider keys")
	}
}
