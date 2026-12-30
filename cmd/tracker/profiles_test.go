// ABOUTME: Tests for the --profile run-flag presets (#463): each bundle's
// ABOUTME: resolved runConfig, explicit-flag precedence, and the no-escape-hatch invariant.
package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestParseFlags_ProfileInteractiveIsDefaults pins that `interactive` is exactly
// today's default behavior: it must not change a single field.
func TestParseFlags_ProfileInteractiveIsDefaults(t *testing.T) {
	bare, err := parseFlags([]string{"tracker", "run.dip"})
	if err != nil {
		t.Fatalf("bare run: unexpected error: %v", err)
	}
	got, err := parseFlags([]string{"tracker", "run.dip", "--profile", "interactive"})
	if err != nil {
		t.Fatalf("interactive profile: unexpected error: %v", err)
	}
	got.profile = ""
	got.argv = nil // argv records the raw command line, so it differs by construction
	bare.argv = nil
	if !reflect.DeepEqual(got, bare) {
		t.Errorf("interactive profile changed the config:\n want %+v\n  got %+v", bare, got)
	}
	if got.noTUI || got.jsonOut || got.autopilot != "" || got.autoApprove ||
		got.maxWallTime != 0 || got.sleepAware || got.failOnOverride {
		t.Errorf("interactive profile must set nothing, got %+v", got)
	}
}

func TestParseFlags_ProfileOvernight(t *testing.T) {
	cfg, err := parseFlags([]string{"tracker", "run.dip", "--profile", "overnight"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.noTUI {
		t.Error("noTUI: want true")
	}
	if cfg.jsonOut {
		t.Error("jsonOut: want false")
	}
	if cfg.autopilot != "mid" {
		t.Errorf("autopilot: want %q, got %q", "mid", cfg.autopilot)
	}
	if cfg.autoApprove {
		t.Error("autoApprove: want false")
	}
	if cfg.maxWallTime != 8*time.Hour {
		t.Errorf("maxWallTime: want %v, got %v", 8*time.Hour, cfg.maxWallTime)
	}
	if !cfg.sleepAware {
		t.Error("sleepAware: want true")
	}
	if cfg.failOnOverride {
		t.Error("failOnOverride: want false")
	}
}

func TestParseFlags_ProfileCI(t *testing.T) {
	cfg, err := parseFlags([]string{"tracker", "run.dip", "--profile", "ci"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.noTUI {
		t.Error("noTUI: want true")
	}
	if !cfg.jsonOut {
		t.Error("jsonOut: want true")
	}
	if !cfg.autoApprove {
		t.Error("autoApprove: want true")
	}
	if cfg.autopilot != "" {
		t.Errorf("autopilot: want empty, got %q", cfg.autopilot)
	}
	if cfg.maxWallTime != time.Hour {
		t.Errorf("maxWallTime: want %v, got %v", time.Hour, cfg.maxWallTime)
	}
	if cfg.sleepAware {
		t.Error("sleepAware: want false")
	}
	if !cfg.failOnOverride {
		t.Error("failOnOverride: want true")
	}
}

// TestParseFlags_ProfileExplicitFlagWins is the precedence contract: an
// explicitly passed flag beats the profile's value for that flag, while the
// rest of the bundle still applies.
func TestParseFlags_ProfileExplicitFlagWins(t *testing.T) {
	cfg, err := parseFlags([]string{"tracker", "run.dip", "--profile", "ci", "--max-wall-time", "30m"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.maxWallTime != 30*time.Minute {
		t.Errorf("maxWallTime: want %v, got %v", 30*time.Minute, cfg.maxWallTime)
	}
	if !cfg.jsonOut || !cfg.autoApprove || !cfg.noTUI || !cfg.failOnOverride {
		t.Errorf("the rest of the ci bundle must still apply, got %+v", cfg)
	}

	// --no-tui=false must turn the TUI back on under a profile that sets --no-tui.
	tui, err := parseFlags([]string{"tracker", "run.dip", "--profile", "overnight", "--no-tui=false"})
	if err != nil {
		t.Fatalf("--no-tui=false: unexpected error: %v", err)
	}
	if tui.noTUI {
		t.Error("explicit --no-tui=false must beat the overnight profile")
	}
	if tui.autopilot != "mid" {
		t.Errorf("the rest of the overnight bundle must still apply, got autopilot %q", tui.autopilot)
	}

	// An explicit gate strategy wins instead of colliding with the profile's
	// --autopilot / --auto-approve (they are mutually exclusive at parse time).
	wh, err := parseFlags([]string{"tracker", "run.dip", "--profile", "overnight", "--webhook-url", "https://example.test/gate"})
	if err != nil {
		t.Fatalf("explicit --webhook-url must win over the profile's gate automation: %v", err)
	}
	if wh.autopilot != "" {
		t.Errorf("autopilot: want empty with explicit --webhook-url, got %q", wh.autopilot)
	}
	if wh.webhookURL != "https://example.test/gate" {
		t.Errorf("webhookURL: got %q", wh.webhookURL)
	}

	// --autopilot-model is a modifier of the profile's --autopilot, not a
	// competing gate strategy: the profile still supplies the persona.
	model, err := parseFlags([]string{"tracker", "run.dip", "--profile", "overnight", "--autopilot-model", "test-model"})
	if err != nil {
		t.Fatalf("--profile overnight --autopilot-model must not error: %v", err)
	}
	if model.autopilot != "mid" || model.autopilotModel != "test-model" {
		t.Errorf("autopilot/model: want mid/test-model, got %q/%q", model.autopilot, model.autopilotModel)
	}
}

// TestParseFlags_ProfileInvalid rejects an unknown profile and names the valid
// ones.
func TestParseFlags_ProfileInvalid(t *testing.T) {
	_, err := parseFlags([]string{"tracker", "run.dip", "--profile", "turbo"})
	if err == nil {
		t.Fatal("expected an error on an unknown --profile value")
	}
	for _, want := range []string{"interactive", "overnight", "ci"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error must name the valid profiles, missing %q: %v", want, err)
		}
	}
}

// TestProfilesSetNoEscapeHatchOrCostCap pins the safety invariant: no profile
// may enable a tool-safety escape hatch or set a token/cost cap, whatever the
// table is edited to later.
func TestProfilesSetNoEscapeHatchOrCostCap(t *testing.T) {
	for _, p := range runProfiles {
		cfg, err := parseFlags([]string{"tracker", "run.dip", "--profile", p.name})
		if err != nil {
			t.Fatalf("profile %q: unexpected error: %v", p.name, err)
		}
		if cfg.bypassDenylist {
			t.Errorf("profile %q sets --bypass-denylist", p.name)
		}
		if len(cfg.toolAllowlist) != 0 {
			t.Errorf("profile %q sets --tool-allowlist: %v", p.name, cfg.toolAllowlist)
		}
		if len(cfg.toolDenylistAdd) != 0 {
			t.Errorf("profile %q sets --tool-denylist-add: %v", p.name, cfg.toolDenylistAdd)
		}
		if cfg.forceBundleMismatch {
			t.Errorf("profile %q sets --force-bundle-mismatch", p.name)
		}
		if cfg.maxTokens != 0 {
			t.Errorf("profile %q sets --max-tokens: %d", p.name, cfg.maxTokens)
		}
		if cfg.maxCostCents != 0 {
			t.Errorf("profile %q sets --max-cost: %d", p.name, cfg.maxCostCents)
		}
	}
}

// TestProfilesTableMatchesLookup keeps the ordered name list and the lookup
// function in agreement. Help documentation is pinned by
// TestHelpDocumentsProfiles.
func TestProfilesTableMatchesLookup(t *testing.T) {
	for _, want := range []string{"interactive", "overnight", "ci"} {
		if _, ok := lookupProfile(want); !ok {
			t.Errorf("lookupProfile(%q): not found", want)
		}
		if !strings.Contains(strings.Join(profileNames(), ","), want) {
			t.Errorf("profileNames() missing %q: %v", want, profileNames())
		}
	}
	if _, ok := lookupProfile(""); ok {
		t.Error("the empty profile must not resolve to a bundle")
	}
	if _, ok := lookupProfile("turbo"); ok {
		t.Error("an unknown profile must not resolve to a bundle")
	}
}

// TestHelpDocumentsProfiles pins the docs contract: --help names the three
// profiles in one line, --help-all prints the full table.
func TestHelpDocumentsProfiles(t *testing.T) {
	var common bytes.Buffer
	printUsage(&common)
	if !strings.Contains(common.String(), "--profile interactive|overnight|ci") {
		t.Errorf("--help must name --profile interactive|overnight|ci:\n%s", common.String())
	}

	var all bytes.Buffer
	printUsageAll(&all)
	for _, want := range []string{
		"--profile name",
		"interactive", "overnight", "ci",
		"--autopilot mid", "--auto-approve", "8h", "1h",
		"--sleep-aware-budget", "--fail-on-override",
		"--max-tokens", "--bypass-denylist",
	} {
		if !strings.Contains(all.String(), want) {
			t.Errorf("--help-all must document %q:\n%s", want, all.String())
		}
	}
}
