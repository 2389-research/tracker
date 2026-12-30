// ABOUTME: Tests for the deterministic_restart_limit override (#767): off, a
// ABOUTME: custom K, graph/node precedence, fail-closed validation, adapter params.
package pipeline

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/2389-research/dippin-lang/parser"
)

// failingCheckRegistry returns a registry whose conditional handler fails
// every execution with the same signature ("exit 1: tests red"), so every
// restart in deterministicRestartLoopGraph is an identical-signature restart.
func failingCheckRegistry(attempts *atomic.Int32) *HandlerRegistry {
	reg := newTestRegistry()
	reg.Register(&testHandler{
		name: "conditional",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			attempts.Add(1)
			return Outcome{
				Status:         OutcomeFail,
				FailureReason:  "exit 1: tests red",
				ContextUpdates: map[string]string{"outcome": "fail"},
			}, nil
		},
	})
	return reg
}

// TestEngineDeterministicRestartLimitGraphOffKeepsMaxRestartsBudget pins the
// #767 acceptance: `deterministic_restart_limit: off` disables the fail-fast,
// so the identical-failure loop runs until max_restarts instead of aborting
// with a DeterministicRestartError after K=2 restarts.
func TestEngineDeterministicRestartLimitGraphOffKeepsMaxRestartsBudget(t *testing.T) {
	g := deterministicRestartLoopGraph("4")
	g.Attrs[AttrDeterministicRestartLimit] = DeterministicRestartOff
	var attempts atomic.Int32

	_, err := NewEngine(g, failingCheckRegistry(&attempts)).Run(context.Background())
	if err == nil || err.Error() != "max restarts (4) exceeded" {
		t.Fatalf("err = %v, want max restarts (4) exceeded", err)
	}
	var derr *DeterministicRestartError
	if errors.As(err, &derr) {
		t.Fatalf("fail-fast must be disabled with %s: %v", AttrDeterministicRestartLimit, err)
	}
	if got := attempts.Load(); got != 5 {
		t.Errorf("check executions = %d, want 5 (initial + 4 restarts)", got)
	}
}

// TestEngineDeterministicRestartLimitGraphNAbortsAfterN pins the #767
// acceptance: `deterministic_restart_limit: <n>` aborts on the (n+1)th
// identical failure, after n identical restarts.
func TestEngineDeterministicRestartLimitGraphNAbortsAfterN(t *testing.T) {
	g := deterministicRestartLoopGraph("10")
	g.Attrs[AttrDeterministicRestartLimit] = "3"
	var attempts atomic.Int32
	cpPath := filepath.Join(t.TempDir(), "cp.json")

	_, err := NewEngine(g, failingCheckRegistry(&attempts), WithCheckpointPath(cpPath)).Run(context.Background())
	if err == nil {
		t.Fatal("expected deterministic failure error")
	}
	var derr *DeterministicRestartError
	if !errors.As(err, &derr) {
		t.Fatalf("err = %v (%T), want *DeterministicRestartError", err, err)
	}
	if want := "deterministic failure: check: exit 1: tests red repeated 3 times"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
	if got := attempts.Load(); got != 4 {
		t.Errorf("check executions = %d, want 4 (initial + 3 restarts)", got)
	}
	cp, loadErr := LoadCheckpoint(cpPath)
	if loadErr != nil {
		t.Fatalf("load checkpoint: %v", loadErr)
	}
	if got := cp.RestartCountFor("a"); got != 3 {
		t.Errorf("RestartCounts[a] = %d, want 3", got)
	}
}

// TestEngineDeterministicRestartLimitNodeOverridesGraph pins the graph/node
// precedence: the restart target node's attr wins over the graph attr, and the
// routing node's attr (the back-edge source, where a .dip agent `params:`
// block sits when the loop header is a tool node) applies when the target
// node does not set one.
func TestEngineDeterministicRestartLimitNodeOverridesGraph(t *testing.T) {
	t.Run("target node overrides graph off", func(t *testing.T) {
		g := deterministicRestartLoopGraph("10")
		g.Attrs[AttrDeterministicRestartLimit] = DeterministicRestartOff
		g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = "2"
		var attempts atomic.Int32

		_, err := NewEngine(g, failingCheckRegistry(&attempts)).Run(context.Background())
		var derr *DeterministicRestartError
		if !errors.As(err, &derr) {
			t.Fatalf("err = %v (%T), want *DeterministicRestartError", err, err)
		}
		if want := "deterministic failure: check: exit 1: tests red repeated 2 times"; err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
		if got := attempts.Load(); got != 3 {
			t.Errorf("check executions = %d, want 3 (initial + 2 restarts)", got)
		}
	})

	t.Run("target node raises graph limit", func(t *testing.T) {
		g := deterministicRestartLoopGraph("20")
		g.Attrs[AttrDeterministicRestartLimit] = "2"
		g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = "4"
		var attempts atomic.Int32

		_, err := NewEngine(g, failingCheckRegistry(&attempts)).Run(context.Background())
		var derr *DeterministicRestartError
		if !errors.As(err, &derr) {
			t.Fatalf("err = %v (%T), want *DeterministicRestartError", err, err)
		}
		if want := "deterministic failure: check: exit 1: tests red repeated 4 times"; err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
		if got := attempts.Load(); got != 5 {
			t.Errorf("check executions = %d, want 5 (initial + 4 restarts)", got)
		}
	})

	t.Run("routing node attr applies when target unset", func(t *testing.T) {
		g := deterministicRestartLoopGraph("4")
		g.Nodes["check"].Attrs[AttrDeterministicRestartLimit] = DeterministicRestartOff
		var attempts atomic.Int32

		_, err := NewEngine(g, failingCheckRegistry(&attempts)).Run(context.Background())
		if err == nil || err.Error() != "max restarts (4) exceeded" {
			t.Fatalf("err = %v, want max restarts (4) exceeded", err)
		}
		if got := attempts.Load(); got != 5 {
			t.Errorf("check executions = %d, want 5 (initial + 4 restarts)", got)
		}
	})

	t.Run("target node beats routing node", func(t *testing.T) {
		g := deterministicRestartLoopGraph("10")
		g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = DeterministicRestartOff
		g.Nodes["check"].Attrs[AttrDeterministicRestartLimit] = "2"
		var attempts atomic.Int32

		_, err := NewEngine(g, failingCheckRegistry(&attempts)).Run(context.Background())
		if err == nil || err.Error() != "max restarts (10) exceeded" {
			t.Fatalf("err = %v, want max restarts (10) exceeded", err)
		}
		if got := attempts.Load(); got != 11 {
			t.Errorf("check executions = %d, want 11 (initial + 10 restarts)", got)
		}
	})
}

// TestEngineDeterministicRestartLimitInvalidFailsClosed: even when a graph
// reaches the engine without validation, an invalid configured value fails the
// run instead of silently falling back to K=2.
func TestEngineDeterministicRestartLimitInvalidFailsClosed(t *testing.T) {
	cases := []struct {
		name  string
		apply func(*Graph)
	}{
		{"graph attr", func(g *Graph) { g.Attrs[AttrDeterministicRestartLimit] = "soon" }},
		{"target node attr", func(g *Graph) { g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = "0" }},
		{"routing node attr", func(g *Graph) { g.Nodes["check"].Attrs[AttrDeterministicRestartLimit] = "Off" }},
		// #775: a valid higher-precedence value must not hide an invalid one
		// on a lower-precedence tier.
		{"valid target hides invalid graph", func(g *Graph) {
			g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = DeterministicRestartOff
			g.Attrs[AttrDeterministicRestartLimit] = "soon"
		}},
		{"valid target hides invalid routing node", func(g *Graph) {
			g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = DeterministicRestartOff
			g.Nodes["check"].Attrs[AttrDeterministicRestartLimit] = "soon"
		}},
		{"valid routing node hides invalid graph", func(g *Graph) {
			g.Nodes["check"].Attrs[AttrDeterministicRestartLimit] = DeterministicRestartOff
			g.Attrs[AttrDeterministicRestartLimit] = "soon"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := deterministicRestartLoopGraph("5")
			tc.apply(g)
			var attempts atomic.Int32

			_, err := NewEngine(g, failingCheckRegistry(&attempts)).Run(context.Background())
			if err == nil || !strings.Contains(err.Error(), "invalid deterministic_restart_limit") {
				t.Fatalf("err = %v, want invalid deterministic_restart_limit error", err)
			}
			var derr *DeterministicRestartError
			if errors.As(err, &derr) {
				t.Fatalf("invalid config must not report a fail-fast abort: %v", err)
			}
			if got := attempts.Load(); got != 1 {
				t.Errorf("check executions = %d, want 1 (abort at the first restart)", got)
			}
		})
	}
}

// TestParseDeterministicRestartLimit pins the exact-match grammar: "off" or a
// canonical positive decimal integer, everything else rejected.
func TestParseDeterministicRestartLimit(t *testing.T) {
	valid := map[string]DeterministicRestartLimitConfig{
		"off": {Off: true},
		"1":   {Limit: 1},
		"5":   {Limit: 5},
		"42":  {Limit: 42},
	}
	for raw, want := range valid {
		got, err := ParseDeterministicRestartLimit(raw)
		if err != nil {
			t.Errorf("ParseDeterministicRestartLimit(%q) error = %v, want nil", raw, err)
			continue
		}
		if got != want {
			t.Errorf("ParseDeterministicRestartLimit(%q) = %+v, want %+v", raw, got, want)
		}
	}

	invalid := []string{"", "0", "-1", "+2", "02", " 2", "2 ", "Off", "OFF", "abc", "2.0", "1e3", "2147483648"}
	for _, raw := range invalid {
		if _, err := ParseDeterministicRestartLimit(raw); err == nil {
			t.Errorf("ParseDeterministicRestartLimit(%q) error = nil, want rejection", raw)
		}
	}
}

// TestValidateDeterministicRestartLimit: Validate rejects an invalid graph or
// node value (load-time fail-closed) and accepts off / positive integers.
func TestValidateDeterministicRestartLimit(t *testing.T) {
	for _, raw := range []string{DeterministicRestartOff, "1", "7"} {
		g := deterministicRestartLoopGraph("5")
		g.Attrs[AttrDeterministicRestartLimit] = raw
		g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = raw
		if err := Validate(g); err != nil {
			t.Errorf("Validate(%q) error = %v, want nil", raw, err)
		}
	}

	g := deterministicRestartLoopGraph("5")
	g.Attrs[AttrDeterministicRestartLimit] = "soon"
	if err := Validate(g); err == nil || !strings.Contains(err.Error(), `graph has invalid deterministic_restart_limit "soon"`) {
		t.Errorf("graph invalid value: err = %v", err)
	}

	g = deterministicRestartLoopGraph("5")
	g.Nodes["a"].Attrs[AttrDeterministicRestartLimit] = "0"
	if err := Validate(g); err == nil || !strings.Contains(err.Error(), `node "a" has invalid deterministic_restart_limit "0"`) {
		t.Errorf("node invalid value: err = %v", err)
	}
}

// TestDippinAdapterDeterministicRestartLimitParam: the attr arrives from a
// .dip agent `params:` block (dippin has no typed field) and an invalid value
// is rejected by the adapter at load time, naming the node.
func TestDippinAdapterDeterministicRestartLimitParam(t *testing.T) {
	parse := func(value string) (*Graph, error) {
		src := "workflow restart_limit_param\n  start: start\n  exit: done\n\n" +
			"  agent start\n    label: \"Start\"\n\n" +
			"  agent fix\n    label: \"Fix\"\n    prompt: \"fix it\"\n    params:\n      " +
			AttrDeterministicRestartLimit + ": " + value + "\n\n" +
			"  agent done\n    label: \"Done\"\n\n  edges\n    start -> fix\n    fix -> done\n"
		p := parser.NewParser(src, "restart_limit_param.dip")
		workflow, err := p.Parse()
		if err != nil {
			t.Fatalf("parser.Parse() failed: %v", err)
		}
		return FromDippinIR(workflow)
	}

	for _, value := range []string{DeterministicRestartOff, "3"} {
		g, err := parse(value)
		if err != nil {
			t.Fatalf("FromDippinIR(%q) failed: %v", value, err)
		}
		if got := g.Nodes["fix"].Attrs[AttrDeterministicRestartLimit]; got != value {
			t.Errorf("fix node %s = %q, want %q", AttrDeterministicRestartLimit, got, value)
		}
	}

	if _, err := parse("soon"); err == nil ||
		!strings.Contains(err.Error(), `node fix: invalid deterministic_restart_limit "soon"`) {
		t.Errorf("invalid params value: err = %v, want node fix rejection", err)
	}
}
