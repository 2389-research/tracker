// ABOUTME: Tests for deterministic restart fail-fast (#753): a loop repeating the
// ABOUTME: same failure signature aborts after K restarts; changing signatures keep max_restarts.
package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// deterministicRestartLoopGraph builds the minimal failing loop:
//
//	s -> a -> check --(outcome=fail)--> a
//	          check --(outcome=success)--> end
func deterministicRestartLoopGraph(maxRestarts string) *Graph {
	g := NewGraph("deterministic_restart")
	g.Attrs["max_restarts"] = maxRestarts
	g.AddNode(&Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	g.AddNode(&Node{ID: "a", Shape: "box", Label: "A"})
	g.AddNode(&Node{ID: "check", Shape: "diamond", Label: "Check"})
	g.AddNode(&Node{ID: "end", Shape: "Msquare", Label: "End"})
	g.AddEdge(&Edge{From: "s", To: "a"})
	g.AddEdge(&Edge{From: "a", To: "check"})
	g.AddEdge(&Edge{From: "check", To: "end", Condition: "outcome=success"})
	g.AddEdge(&Edge{From: "check", To: "a", Condition: "outcome=fail"})
	return g
}

// TestEngineDeterministicRestartAbortsAfterTwoIdenticalRestarts is the #753
// repro: a node failing identically every attempt must stop after
// deterministicRestartLimit (2) identical restarts, not burn max_restarts.
func TestEngineDeterministicRestartAbortsAfterTwoIdenticalRestarts(t *testing.T) {
	g := deterministicRestartLoopGraph("5")
	cpPath := filepath.Join(t.TempDir(), "cp.json")

	reg := newTestRegistry()
	var mu sync.Mutex
	checkAttempts := 0
	reg.Register(&testHandler{
		name: "conditional",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			mu.Lock()
			checkAttempts++
			mu.Unlock()
			return Outcome{
				Status:         OutcomeFail,
				FailureReason:  "exit 1: tests red",
				ContextUpdates: map[string]string{"outcome": "fail"},
			}, nil
		},
	})

	var eventMu sync.Mutex
	var failedMsg string
	handler := PipelineEventHandlerFunc(func(evt PipelineEvent) {
		if evt.Type == EventPipelineFailed {
			eventMu.Lock()
			failedMsg = evt.Message
			eventMu.Unlock()
		}
	})

	result, err := NewEngine(g, reg, WithCheckpointPath(cpPath), WithPipelineEventHandler(handler)).Run(context.Background())
	if err == nil {
		t.Fatal("expected deterministic failure error")
	}
	var derr *DeterministicRestartError
	if !errors.As(err, &derr) {
		t.Fatalf("err = %v (%T), want *DeterministicRestartError", err, err)
	}
	if want := "deterministic failure: check: exit 1: tests red repeated 2 times"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
	if result == nil || result.Status != OutcomeFail {
		t.Fatalf("result status = %v, want fail", statusOf(result))
	}
	// Two identical restarts were performed (initial attempt + 2 re-runs); the
	// third failure aborts instead of spending the remaining max_restarts.
	mu.Lock()
	gotAttempts := checkAttempts
	mu.Unlock()
	if gotAttempts != 3 {
		t.Errorf("check executions = %d, want 3 (initial + 2 restarts)", gotAttempts)
	}
	cp, err := LoadCheckpoint(cpPath)
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if got := cp.RestartCountFor("a"); got != 2 {
		t.Errorf("RestartCounts[a] = %d, want 2 (well under max_restarts=5)", got)
	}
	eventMu.Lock()
	defer eventMu.Unlock()
	if failedMsg != "deterministic failure: check: exit 1: tests red repeated 2 times" {
		t.Errorf("pipeline_failed message = %q", failedMsg)
	}
}

// TestEngineDeterministicRestartAbortRecordsHaltForResume (#762): the
// deterministic abort writes HaltedAt at the failed routing node and the
// resume re-enters that node instead of skipping it as previously completed.
func TestEngineDeterministicRestartAbortRecordsHaltForResume(t *testing.T) {
	g := deterministicRestartLoopGraph("5")
	cpPath := filepath.Join(t.TempDir(), "cp.json")

	var mu sync.Mutex
	var visits []string
	checkFails := true
	reg := newTestRegistry()
	reg.Register(&testHandler{
		name: "conditional",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			mu.Lock()
			visits = append(visits, node.ID)
			fail := checkFails
			mu.Unlock()
			if fail {
				return Outcome{
					Status:         OutcomeFail,
					FailureReason:  "exit 1: tests red",
					ContextUpdates: map[string]string{"outcome": "fail"},
				}, nil
			}
			return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
		},
	})

	_, err := NewEngine(g, reg, WithCheckpointPath(cpPath)).Run(context.Background())
	var derr *DeterministicRestartError
	if !errors.As(err, &derr) {
		t.Fatalf("err = %v (%T), want *DeterministicRestartError", err, err)
	}
	cp := loadCP(t, cpPath)
	if cp.CurrentNode != "check" || cp.HaltedAt != "check" {
		t.Fatalf("abort checkpoint: CurrentNode=%q HaltedAt=%q, want check/check", cp.CurrentNode, cp.HaltedAt)
	}

	mu.Lock()
	checkFails = false
	visits = nil
	mu.Unlock()

	res, err := NewEngine(g, reg, WithCheckpointPath(cpPath)).Run(context.Background())
	if err != nil || res == nil || res.Status != OutcomeSuccess {
		t.Fatalf("resume must succeed: err=%v status=%v visits=%v", err, statusOf(res), visits)
	}
	mu.Lock()
	got := append([]string(nil), visits...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "check" {
		t.Errorf("resume visits = %v, want [check] (re-enter the failed routing node, not skip it as completed)", got)
	}
}

// TestEngineChangingFailureSignatureUsesFullRestartBudget pins the other half
// of #753: when each retry fails differently, the loop keeps the whole
// max_restarts budget and trips the ceiling exactly as before.
func TestEngineChangingFailureSignatureUsesFullRestartBudget(t *testing.T) {
	g := deterministicRestartLoopGraph("4")

	reg := newTestRegistry()
	var mu sync.Mutex
	checkAttempts := 0
	reg.Register(&testHandler{
		name: "conditional",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			mu.Lock()
			checkAttempts++
			attempt := checkAttempts
			mu.Unlock()
			return Outcome{
				Status:         OutcomeFail,
				FailureReason:  fmt.Sprintf("exit 1: failure %d", attempt),
				ContextUpdates: map[string]string{"outcome": "fail"},
			}, nil
		},
	})

	_, err := NewEngine(g, reg).Run(context.Background())
	if err == nil {
		t.Fatal("expected max-restarts failure")
	}
	if want := "max restarts (4) exceeded"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
	mu.Lock()
	defer mu.Unlock()
	if checkAttempts != 5 {
		t.Errorf("check executions = %d, want 5 (initial + 4 restarts)", checkAttempts)
	}
}

// alternatingFailureLoopGraph builds a loop whose restart target `h` is fed by
// two different failing nodes (#768):
//
//	s -> h -> a --(outcome=fail)--> h
//	          a --(outcome=success)--> b --(outcome=fail)--> h
//	                                   b --(outcome=success)--> end
func alternatingFailureLoopGraph(maxRestarts string) *Graph {
	g := NewGraph("alternating_failure_restart")
	g.Attrs["max_restarts"] = maxRestarts
	g.AddNode(&Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	g.AddNode(&Node{ID: "h", Shape: "diamond", Label: "Header"})
	g.AddNode(&Node{ID: "a", Shape: "box", Label: "A"})
	g.AddNode(&Node{ID: "b", Shape: "box", Label: "B"})
	g.AddNode(&Node{ID: "end", Shape: "Msquare", Label: "End"})
	g.AddEdge(&Edge{From: "s", To: "h"})
	g.AddEdge(&Edge{From: "h", To: "a"})
	g.AddEdge(&Edge{From: "a", To: "h", Condition: "outcome=fail"})
	g.AddEdge(&Edge{From: "a", To: "b", Condition: "outcome=success"})
	g.AddEdge(&Edge{From: "b", To: "h", Condition: "outcome=fail"})
	g.AddEdge(&Edge{From: "b", To: "end", Condition: "outcome=success"})
	return g
}

// TestEngineAlternatingFailingNodesAbortDeterministically is the #768 repro:
// nodes `a` and `b` take turns failing with the SAME failure detail while both
// restart target `h`. The node ID must not reset the consecutive tracker, so
// the run aborts after K identical details instead of burning max_restarts.
func TestEngineAlternatingFailingNodesAbortDeterministically(t *testing.T) {
	g := alternatingFailureLoopGraph("6")
	cpPath := filepath.Join(t.TempDir(), "cp.json")

	reg := newTestRegistry()
	var mu sync.Mutex
	aAttempts, bAttempts := 0, 0
	reg.Register(&testHandler{
		name: "codergen",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			mu.Lock()
			defer mu.Unlock()
			switch node.ID {
			case "a":
				aAttempts++
				if aAttempts%2 == 1 {
					return Outcome{Status: OutcomeFail, FailureReason: "exit 1: tests red", ContextUpdates: map[string]string{"outcome": "fail"}}, nil
				}
				return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
			case "b":
				bAttempts++
				return Outcome{Status: OutcomeFail, FailureReason: "exit 1: tests red", ContextUpdates: map[string]string{"outcome": "fail"}}, nil
			}
			return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
		},
	})

	_, err := NewEngine(g, reg, WithCheckpointPath(cpPath)).Run(context.Background())
	var derr *DeterministicRestartError
	if !errors.As(err, &derr) {
		t.Fatalf("err = %v (%T), want *DeterministicRestartError (alternating nodes must not reset the tracker)", err, err)
	}
	if derr.Target != "h" {
		t.Errorf("Target = %q, want h", derr.Target)
	}
	mu.Lock()
	gotA, gotB := aAttempts, bAttempts
	mu.Unlock()
	// a fails (restart 1), then a succeeds and b fails (restart 2), then a
	// fails again and is the third identical detail: abort instead of spending
	// the remaining max_restarts=6 budget.
	if gotA != 3 || gotB != 1 {
		t.Errorf("attempts a=%d b=%d, want a=3 b=1 (abort on the third identical detail)", gotA, gotB)
	}
	cp, err := LoadCheckpoint(cpPath)
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if got := cp.RestartCountFor("h"); got != 2 {
		t.Errorf("RestartCounts[h] = %d, want 2 (well under max_restarts=6)", got)
	}
}

// TestEngineAlternatingFailingNodesChangingDetailsKeepFullBudget pins the
// other half of #768: when the detail changes on every restart, alternating
// nodes still get the whole max_restarts budget.
func TestEngineAlternatingFailingNodesChangingDetailsKeepFullBudget(t *testing.T) {
	g := alternatingFailureLoopGraph("4")

	reg := newTestRegistry()
	var mu sync.Mutex
	aAttempts, bAttempts, failures := 0, 0, 0
	reg.Register(&testHandler{
		name: "codergen",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			mu.Lock()
			defer mu.Unlock()
			switch node.ID {
			case "a":
				aAttempts++
				if aAttempts%2 == 1 {
					failures++
					return Outcome{Status: OutcomeFail, FailureReason: fmt.Sprintf("exit 1: failure %d", failures), ContextUpdates: map[string]string{"outcome": "fail"}}, nil
				}
				return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
			case "b":
				bAttempts++
				failures++
				return Outcome{Status: OutcomeFail, FailureReason: fmt.Sprintf("exit 1: failure %d", failures), ContextUpdates: map[string]string{"outcome": "fail"}}, nil
			}
			return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
		},
	})

	_, err := NewEngine(g, reg).Run(context.Background())
	if err == nil {
		t.Fatal("expected max-restarts failure")
	}
	if want := "max restarts (4) exceeded"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
	mu.Lock()
	defer mu.Unlock()
	if aAttempts != 5 || bAttempts != 2 {
		t.Errorf("attempts a=%d b=%d, want a=5 b=2 (initial + 4 restarts)", aAttempts, bAttempts)
	}
}

// TestEngineDeterministicRestartResetsPerEnclosingIteration (#643 + #753): the
// inner fix loop fails with the SAME signature twice per milestone and then
// goes green. It runs 3 milestones, so 6 identical-signature restarts happen
// overall; only the enclosing restart's reset of the signature tracker keeps
// the run alive (without it, milestone 2 would abort deterministically).
func TestEngineDeterministicRestartResetsPerEnclosingIteration(t *testing.T) {
	const iterations = 3
	const failsPerIteration = 2
	g := nestedLoopGraph("5")

	sim := &deterministicNestedSim{failsPerIteration: failsPerIteration}
	result, attempts, err := runDeterministicNestedSim(t, g, sim, iterations)
	if err != nil {
		t.Fatalf("run failed after %d test runs: %v", attempts, err)
	}
	if result.Status != OutcomeSuccess {
		t.Fatalf("status = %q, want success", result.Status)
	}
	if sim.pickRuns != iterations {
		t.Errorf("pick runs = %d, want %d", sim.pickRuns, iterations)
	}
	if attempts != iterations*(failsPerIteration+1) {
		t.Errorf("test attempts = %d, want %d", attempts, iterations*(failsPerIteration+1))
	}
}

// TestEngineDeterministicRestartAbortsWithinOneIteration: the same nested
// graph but a fix loop that fails identically three times in a row trips the
// deterministic fail-fast inside the first milestone (after 2 restarts), long
// before max_restarts=5 and without an enclosing reset ever firing.
func TestEngineDeterministicRestartAbortsWithinOneIteration(t *testing.T) {
	const iterations = 3
	const failsPerIteration = 3
	g := nestedLoopGraph("5")

	sim := &deterministicNestedSim{failsPerIteration: failsPerIteration}
	_, attempts, err := runDeterministicNestedSim(t, g, sim, iterations)
	if err == nil {
		t.Fatal("expected deterministic failure on the non-converging fix loop")
	}
	var derr *DeterministicRestartError
	if !errors.As(err, &derr) {
		t.Fatalf("err = %v (%T), want *DeterministicRestartError", err, err)
	}
	if derr.Target != "test" || derr.Repeated != 2 {
		t.Errorf("error = %+v, want Target=test Repeated=2", derr)
	}
	if sim.pickRuns != 1 {
		t.Errorf("pick runs = %d, want 1 (aborted inside the first iteration)", sim.pickRuns)
	}
	if attempts != failsPerIteration {
		t.Errorf("test attempts = %d, want %d (2 restarts then abort)", attempts, failsPerIteration)
	}
}

// deterministicNestedSim drives nestedLoopGraph with an identical failure
// signature ("exit 1: tests red") on every failing `test` execution.
type deterministicNestedSim struct {
	mu                sync.Mutex
	iterations        int
	pickRuns          int
	iterFailuresLeft  int
	failsPerIteration int
}

func runDeterministicNestedSim(t *testing.T, g *Graph, sim *deterministicNestedSim, iterations int) (*EngineResult, int, error) {
	t.Helper()
	sim.iterations = iterations
	attempts := 0
	reg := newTestRegistry()
	// `test` and `pick` are parallelograms (tool handler in these fixtures).
	reg.Register(&testHandler{
		name: "tool",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			sim.mu.Lock()
			defer sim.mu.Unlock()
			switch node.ID {
			case "pick":
				sim.pickRuns++
				sim.iterFailuresLeft = sim.failsPerIteration
				return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
			case "test":
				attempts++
				if sim.iterFailuresLeft > 0 {
					sim.iterFailuresLeft--
					return Outcome{
						Status:         OutcomeFail,
						FailureReason:  "exit 1: tests red",
						ContextUpdates: map[string]string{"outcome": "fail"},
					}, nil
				}
				return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
			}
			return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"outcome": "success"}}, nil
		},
	})
	reg.Register(&testHandler{
		name: "conditional",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			sim.mu.Lock()
			defer sim.mu.Unlock()
			allDone := "false"
			if sim.pickRuns >= sim.iterations {
				allDone = "true"
			}
			return Outcome{Status: OutcomeSuccess, ContextUpdates: map[string]string{"all_done": allDone}}, nil
		},
	})
	result, err := NewEngine(g, reg).Run(context.Background())
	return result, attempts, err
}

// TestEngineDeterministicRestartSignatureSurvivesResume: the persisted
// signature tracker is honored on resume — a checkpoint that already spent its
// two identical restarts aborts on the next identical failure instead of
// getting a fresh fail-fast budget.
func TestEngineDeterministicRestartSignatureSurvivesResume(t *testing.T) {
	g := deterministicRestartLoopGraph("5")
	cpPath := filepath.Join(t.TempDir(), "cp.json")
	const sig = "check: exit 1: tests red"

	// Resume at `a` with two identical restarts already recorded on target `a`.
	cp := &Checkpoint{
		RunID:             "resume-753",
		CurrentNode:       "a",
		CompletedNodes:    []string{"s"},
		RetryCounts:       map[string]int{},
		Context:           map[string]string{},
		RestartCount:      2,
		RestartCounts:     map[string]int{"a": 2},
		RestartSignatures: map[string]RestartSignatureState{"a": {Signature: sig, Count: 2}},
	}
	if err := SaveCheckpoint(cp, cpPath); err != nil {
		t.Fatal(err)
	}

	reg := newTestRegistry()
	attempts := 0
	reg.Register(&testHandler{
		name: "conditional",
		executeFn: func(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
			attempts++
			return Outcome{
				Status:         OutcomeFail,
				FailureReason:  "exit 1: tests red",
				ContextUpdates: map[string]string{"outcome": "fail"},
			}, nil
		},
	})

	_, err := NewEngine(g, reg, WithCheckpointPath(cpPath)).Run(context.Background())
	var derr *DeterministicRestartError
	if !errors.As(err, &derr) {
		t.Fatalf("err = %v (%T), want *DeterministicRestartError from the resumed signature state", err, err)
	}
	if attempts != 1 {
		t.Errorf("check executions = %d, want 1 (abort on the first identical failure after resume)", attempts)
	}
	loaded, err := LoadCheckpoint(cpPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.RestartCountFor("a"); got != 2 {
		t.Errorf("RestartCounts[a] = %d, want 2 (no restart performed before abort)", got)
	}
}

// TestCheckpointRestartSignatureRoundTrip pins the checkpoint primitives and
// the omitempty backward-compat property (#753).
func TestCheckpointRestartSignatureRoundTrip(t *testing.T) {
	empty, _ := json.Marshal(&Checkpoint{})
	if strings.Contains(string(empty), "restart_signatures") || strings.Contains(string(empty), "last_failure") {
		t.Fatalf("empty checkpoint JSON contains #753 fields: %s", empty)
	}

	cp := &Checkpoint{}
	if got := cp.RestartSignatureFor("test"); got.Signature != "" || got.Count != 0 {
		t.Errorf("nil-map signature = %+v, want zero", got)
	}
	cp.SetRestartSignature("test", RestartSignatureState{Signature: "test: red", Detail: "red", Count: 2})
	cp.SetLastFailure("test", "test: red")

	path := filepath.Join(t.TempDir(), "cp.json")
	if err := SaveCheckpoint(cp, path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadCheckpoint(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.RestartSignatureFor("test"); got.Signature != "test: red" || got.Detail != "red" || got.Count != 2 {
		t.Errorf("resumed signature state = %+v, want {test: red red 2}", got)
	}
	lf, ok := loaded.GetLastFailure()
	if !ok || lf.NodeID != "test" || lf.Signature != "test: red" {
		t.Errorf("last failure = %+v ok=%v, want {test test: red}", lf, ok)
	}

	// Clearing is scoped: a different node's failure stays put.
	loaded.ClearLastFailure("other")
	if _, ok := loaded.GetLastFailure(); !ok {
		t.Error("ClearLastFailure for an unrelated node must not clear the record")
	}
	loaded.ClearLastFailure("test")
	if _, ok := loaded.GetLastFailure(); ok {
		t.Error("ClearLastFailure for the recorded node must clear it")
	}
	if !loaded.ClearRestartSignature("test") {
		t.Error("ClearRestartSignature should report the previous state existed")
	}
	if loaded.ClearRestartSignature("test") {
		t.Error("second ClearRestartSignature should report false")
	}
}

// TestNormalizeFailureSignature_LongDetailsKeepFullIdentity pins the bounded
// signature: long details keep their tail for display AND a fingerprint of the
// complete text, so two failures that differ only outside the kept tail never
// share a signature (Codex review on #753).
func TestNormalizeFailureSignature_LongDetailsKeepFullIdentity(t *testing.T) {
	prefix := strings.Repeat("same prefix ", 40)
	if sa, sb := normalizeFailureSignature(prefix+"tail one"), normalizeFailureSignature(prefix+"tail two"); sa == sb {
		t.Errorf("different tails share a signature: %q", sa)
	}
	ha := strings.Repeat("x", 300) + " middle-a " + strings.Repeat("y", 300)
	hb := strings.Repeat("x", 300) + " middle-b " + strings.Repeat("y", 300)
	if normalizeFailureSignature(ha) == normalizeFailureSignature(hb) {
		t.Error("details differing before the kept tail must not share a signature")
	}
	if normalizeFailureSignature(ha) != normalizeFailureSignature(ha) {
		t.Error("identical details must normalize identically")
	}
	if s := normalizeFailureSignature("short detail"); s != "short detail" {
		t.Errorf("short detail = %q, want unchanged", s)
	}
}
