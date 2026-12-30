// ABOUTME: --profile run-flag presets (#463): the overlay table, the overlay
// ABOUTME: application (explicit flags win), and profile-name validation.
package main

import (
	"flag"
	"fmt"
	"strings"
	"time"
)

// profileSpec is one --profile bundle: the flag values the profile applies to
// the fields the operator did NOT set explicitly. A zero value means "leave
// that flag at its default" — `interactive` is deliberately all-zero, so
// it reproduces today's defaults exactly and never changes a field.
//
// The struct is the audit surface: it carries no field for a tool-safety
// escape hatch (--bypass-denylist, --tool-allowlist, --tool-denylist-add,
// --force-bundle-mismatch) and none for a token or cost cap (--max-tokens,
// --max-cost), so no profile can ever set one. Those stay operator decisions,
// or live in the workflow's `defaults:` block.
// TestProfilesSetNoEscapeHatchOrCostCap pins the resolved runConfig too.
type profileSpec struct {
	noTUI          bool          // --no-tui
	jsonOut        bool          // --json
	autopilot      string        // --autopilot <persona>; "" leaves human gates human
	autoApprove    bool          // --auto-approve
	maxWallTime    time.Duration // --max-wall-time (0 = no cap)
	sleepAware     bool          // --sleep-aware-budget
	failOnOverride bool          // --fail-on-override
}

// namedProfile pairs a profile name with its bundle so the table stays in one
// ordered, auditable place.
type namedProfile struct {
	name string
	spec profileSpec
}

// runProfiles is THE --profile overlay table (#463). One row per named bundle,
// one column per flag a profile is allowed to touch:
//
//	Flag                  interactive  overnight         ci
//	TUI                   on (default) --no-tui          --no-tui
//	--json                off          off               on
//	Human gates           human        --autopilot mid   --auto-approve
//	--max-wall-time       0            8h                1h
//	--sleep-aware-budget  off          on                off
//	--fail-on-override    off          off               on
//
// Precedence, lowest to highest: flag zero-values < workflow `defaults:` <
// --profile overlay < explicit CLI flags (see applyProfileOverlay).
var runProfiles = []namedProfile{
	{name: "interactive", spec: profileSpec{}},
	{name: "overnight", spec: profileSpec{
		noTUI:       true,
		autopilot:   "mid",
		maxWallTime: 8 * time.Hour,
		sleepAware:  true,
	}},
	{name: "ci", spec: profileSpec{
		noTUI:          true,
		jsonOut:        true,
		autoApprove:    true,
		maxWallTime:    time.Hour,
		failOnOverride: true,
	}},
}

// lookupProfile returns the bundle for a profile name, and whether the name is
// one of the valid profiles ("") is never a valid profile).
func lookupProfile(name string) (profileSpec, bool) {
	for _, p := range runProfiles {
		if p.name == name {
			return p.spec, true
		}
	}
	return profileSpec{}, false
}

// profileNames returns the valid --profile values in table order, for help and
// error text.
func profileNames() []string {
	names := make([]string, 0, len(runProfiles))
	for _, p := range runProfiles {
		names = append(names, p.name)
	}
	return names
}

// validateProfileFlag rejects an unknown --profile value at flag-parse time,
// naming the valid values (same shape as validateGitFlag). The empty string
// means "no profile", so no overlay is applied.
func validateProfileFlag(profile string) error {
	if profile == "" {
		return nil
	}
	if _, ok := lookupProfile(profile); ok {
		return nil
	}
	return fmt.Errorf("invalid --profile=%q: must be one of: %s", profile, strings.Join(profileNames(), ", "))
}

// visitedFlags returns the set of flag names the operator passed explicitly.
// flag.FlagSet.Visit visits only the flags that were set, so this is the
// "explicit wins" side of the profile precedence: the overlay may write only
// the fields whose flag name is absent from the set.
func visitedFlags(fs *flag.FlagSet) map[string]bool {
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// applyProfileOverlay applies the named profile's bundle to cfg, skipping every
// field whose flag the operator set explicitly (set, from visitedFlags). An
// empty or unknown --profile leaves cfg untouched (an unknown name is reported
// by validateProfileFlag).
func applyProfileOverlay(cfg *runConfig, set map[string]bool) {
	spec, ok := lookupProfile(cfg.profile)
	if !ok {
		return
	}
	if !set["no-tui"] {
		cfg.noTUI = spec.noTUI
	}
	if !set["json"] {
		cfg.jsonOut = spec.jsonOut
	}
	applyProfileGateOverlay(cfg, set, spec)
	if !set["max-wall-time"] {
		cfg.maxWallTime = spec.maxWallTime
	}
	if !set["sleep-aware-budget"] {
		cfg.sleepAware = spec.sleepAware
	}
	if !set["fail-on-override"] {
		cfg.failOnOverride = spec.failOnOverride
	}
}

// applyProfileGateOverlay applies the profile's human-gate choice, unless the
// operator named a gate strategy themselves. --gates console/pause and
// --webhook-url are mutually exclusive with the automation flags, so an
// explicit one of those must win over the profile's --autopilot /
// --auto-approve rather than turning into a parse-time conflict. An explicit
// --autopilot-model is a modifier of the profile's --autopilot, not a
// competing strategy, so the profile still supplies the persona it pairs with.
func applyProfileGateOverlay(cfg *runConfig, set map[string]bool, spec profileSpec) {
	if set["autopilot"] || set["auto-approve"] ||
		set["webhook-url"] || set["gates"] {
		return
	}
	if spec.autopilot != "" {
		cfg.autopilot = spec.autopilot
		return
	}
	if spec.autoApprove {
		cfg.autoApprove = true
	}
}
