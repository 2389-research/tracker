// ABOUTME: Regression guard for #646 items 8 and 11 in the dotpowers-family
// ABOUTME: workflows: the RunScenarios and ValidateBuild edges route on the
// ABOUTME: LAST line of multi-line tool stdout (endswith), and "no build
// ABOUTME: system" goes to the help/recover node instead of a rework loop.
package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadExampleWorkflow(t *testing.T, name string) *Graph {
	t.Helper()
	path := filepath.Join("..", "examples", name)
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	g, _, err := LoadDippinWorkflow(string(source), path)
	if err != nil {
		t.Fatalf("LoadDippinWorkflow(%s): %v", name, err)
	}
	SeedWorkflowDir(g, path)
	return g
}

// routeFrom runs the engine's edge selection for node `from` against a tool
// outcome (ctx.outcome + ctx.tool_stdout) and returns the chosen target.
func routeFrom(t *testing.T, g *Graph, from, outcome, stdout string) string {
	t.Helper()
	engine := NewEngine(g, newTestRegistryWithOutcomes(nil))
	pctx := NewPipelineContextFrom(map[string]string{"outcome": outcome, "tool_stdout": stdout})
	edge, err := engine.selectEdge("run", g.OutgoingEdges(from), pctx)
	if err != nil {
		t.Fatalf("selectEdge(%s): %v", from, err)
	}
	if edge == nil {
		t.Fatalf("selectEdge(%s): no edge selected", from)
	}
	return edge.To
}

// TestDotpowersFamilyRunScenariosRoutesOnLastLine pins #646 item 11: the
// RunScenarios scripts print per-scenario log lines before the marker, so an
// exact `= scenarios_pass` never matched once a scenario ran. The edges now
// use endswith, and zero scenario files is a failure marker.
func TestDotpowersFamilyRunScenariosRoutesOnLastLine(t *testing.T) {
	cases := []struct {
		dip    string
		stdout string
		want   string
	}{
		{"scenario-testing.dip", "=== Running: .scratch/scenario_a.sh ===\nPASS: .scratch/scenario_a.sh\nResults: 1 passed, 0 failed\nscenarios_pass", "ExtractScenarioPatterns"},
		{"scenario-testing.dip", "=== Running: .scratch/scenario_a.sh ===\nFAIL: .scratch/scenario_a.sh\nResults: 0 passed, 1 failed\nscenarios_fail", "FixScenarioFailures"},
		{"scenario-testing.dip", "ERROR: no .scratch/scenario_* files — WriteScenarios produced nothing to validate\nscenarios_fail", "FixScenarioFailures"},
		// #835: the scenario-extraction subgraph shipped the same body with the
		// pre-#646 `= scenarios_pass` edge and an `ls -A .scratch/` guard, so a
		// WriteScenarios pass that validated nothing routed to extraction.
		{"subgraphs/scenario-extraction.dip", "=== Running: .scratch/scenario_a.sh ===\nPASS: .scratch/scenario_a.sh\nResults: 1 passed, 0 failed\nscenarios_pass", "ExtractScenarioPatterns"},
		{"subgraphs/scenario-extraction.dip", "=== Running: .scratch/scenario_a.sh ===\nFAIL: .scratch/scenario_a.sh\nResults: 0 passed, 1 failed\nscenarios_fail", "FixScenarioFailures"},
		{"subgraphs/scenario-extraction.dip", "ERROR: no .scratch/scenario_* files — WriteScenarios produced nothing to validate\nscenarios_fail", "FixScenarioFailures"},
		{"kitchen-sink.dip", "=== Running .scratch/scenario_a.py ===\nResults: 1 passed, 0 failed\nscenarios_pass", "ExtractScenarioPatterns"},
		{"kitchen-sink.dip", "=== Running .scratch/scenario_a.py ===\nscenarios_fail_1_of_2", "FixScenarioFailures"},
		{"kitchen-sink.dip", "ERROR: no .scratch/scenario_* files — WriteScenarios produced nothing to validate\nscenarios_fail_none_found", "FixScenarioFailures"},
	}
	for _, tc := range cases {
		g := loadExampleWorkflow(t, tc.dip)
		if got := routeFrom(t, g, "RunScenarios", "success", tc.stdout); got != tc.want {
			t.Errorf("%s RunScenarios stdout %q routed to %s, want %s", tc.dip, tc.stdout, got, tc.want)
		}
	}
}

// TestRunScenariosEdgesMatchTheLastLine pins the operator half of #646 item 11
// (#835, audit F5.4): every RunScenarios edge in the dotpowers family and its
// scenario-extraction subgraph routes on `endswith`, never on an exact `=` of
// the whole stdout. The scripts print a `Results:` line before the marker, so
// an `=` edge silently never matches and the run falls through to the failure
// route — the same defect re-appearing in a sibling copy.
func TestRunScenariosEdgesMatchTheLastLine(t *testing.T) {
	// Every example .dip that carries a RunScenarios node — the glob keeps a
	// new workflow from shipping the `=` edge unnoticed.
	var paths []string
	for _, pattern := range []string{"*.dip", "subgraphs/*.dip"} {
		matches, err := filepath.Glob(filepath.Join("..", "examples", pattern))
		if err != nil {
			t.Fatalf("glob %s: %v", pattern, err)
		}
		paths = append(paths, matches...)
	}
	checked := 0
	for _, path := range paths {
		name, err := filepath.Rel(filepath.Join("..", "examples"), path)
		if err != nil {
			t.Fatalf("rel %s: %v", path, err)
		}
		t.Run(name, func(t *testing.T) {
			g := loadExampleWorkflow(t, name)
			if _, ok := g.Nodes["RunScenarios"]; !ok {
				return // workflow without the scenario step
			}
			checked++
			guarded := 0
			for _, e := range g.OutgoingEdges("RunScenarios") {
				if e.Condition == "" || !strings.Contains(e.Condition, "tool_stdout") {
					continue // fallback/loop edge, no marker condition
				}
				guarded++
				if !strings.Contains(e.Condition, "endswith") {
					t.Errorf("RunScenarios -> %s guards on %q; must match the last line with endswith", e.To, e.Condition)
				}
			}
			if guarded == 0 {
				t.Errorf("RunScenarios has no tool_stdout-guarded edge")
			}
		})
	}
	if checked == 0 {
		t.Fatalf("no example .dip with a RunScenarios node found under %v", paths)
	}
}

// TestDotpowersFamilyValidateBuildRouting pins #646 items 4/8: a green build
// reaches the reviews, a red build the rework budget, and "no known build
// system" (exit 1 + `validation-unknown` marker) the help/recover node —
// never the reviews (the old `validation-unknown` exit 0 shipped) and not the
// agent-driven rework loop (nothing for an agent to fix).
func TestDotpowersFamilyValidateBuildRouting(t *testing.T) {
	cases := []struct {
		dip, pass, help string
	}{
		{"dotpowers.dip", "ReviewFanOut", "HumanHelp"},
		{"dotpowers-auto.dip", "ReviewFanOut", "AutoRecover"},
		{"dotpowers-simple.dip", "FinalReview", "HumanHelp"},
		{"dotpowers-simple-auto.dip", "FinalReview", "AutoRecover"},
		{"test-kitchen.dip", "ReviewFanOut", "HumanHelp"},
		{"scenario-testing.dip", "ReviewFanOut", "HumanHelp"},
		{"kitchen-sink.dip", "ReviewFanOut", "AutoRecover"},
	}
	const noStack = "=== Running full validation ===\nERROR: no known build system (pyproject.toml / package.json / go.mod / Cargo.toml) — nothing can be validated; fix the project layout or add a build system\nvalidation-unknown"
	const red = "=== Running full validation ===\ndetected stacks: go \n--- go vet ---\na.go:1: unreachable\nVET_FAIL\nvalidation-fail"
	const green = "=== Running full validation ===\ndetected stacks: go \n--- go test ---\nok\nvalidation-pass"
	for _, tc := range cases {
		g := loadExampleWorkflow(t, tc.dip)
		if got := routeFrom(t, g, "ValidateBuild", "success", green); got != tc.pass {
			t.Errorf("%s green ValidateBuild routed to %s, want %s", tc.dip, got, tc.pass)
		}
		if got := routeFrom(t, g, "ValidateBuild", "fail", red); got != "CheckReworkBudget" {
			t.Errorf("%s red ValidateBuild routed to %s, want CheckReworkBudget", tc.dip, got)
		}
		if got := routeFrom(t, g, "ValidateBuild", "fail", noStack); got != tc.help {
			t.Errorf("%s no-build-system ValidateBuild routed to %s, want %s", tc.dip, got, tc.help)
		}
		for _, node := range []string{"ValidateBuild", "VerifyTestsFinal"} {
			if to := g.Nodes[node].Attrs["timeout"]; to != "5m0s" {
				t.Errorf("%s %s timeout = %q, want 5m0s (runs every detected stack)", tc.dip, node, to)
			}
		}
	}
}
