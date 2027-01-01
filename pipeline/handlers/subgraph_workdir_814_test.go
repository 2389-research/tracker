// ABOUTME: Tests for subgraph working_dir propagation (#814, #420 phase 1) —
// ABOUTME: a subgraph node's working_dir scopes every node in its child engine.
package handlers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentexec "github.com/2389-research/tracker/agent/exec"
	"github.com/2389-research/tracker/pipeline"
)

// toolWriteChildGraph builds a child graph whose only work is a tool node that
// writes marker.txt in whatever directory its environment is rooted at. The
// node carries NO working_dir of its own, so the file lands in the child
// engine's default working dir (the registry's env root).
func toolWriteChildGraph(marker string) *pipeline.Graph {
	child := pipeline.NewGraph("child")
	child.AddNode(&pipeline.Node{ID: "cs", Shape: "Mdiamond", Label: "ChildStart"})
	child.AddNode(&pipeline.Node{
		ID: "write", Shape: "parallelogram", Label: "Write",
		Attrs: map[string]string{"tool_command": "printf " + marker + " > marker.txt"},
	})
	child.AddNode(&pipeline.Node{ID: "ce", Shape: "Msquare", Label: "ChildEnd"})
	child.AddEdge(&pipeline.Edge{From: "cs", To: "write"})
	child.AddEdge(&pipeline.Edge{From: "write", To: "ce"})
	return child
}

// subgraphTestRegistry builds the real default registry (real tool handler,
// real subgraph handler via NewRegistryFactory) rooted at workDir.
func subgraphTestRegistry(parent, child *pipeline.Graph, workDir string) *pipeline.HandlerRegistry {
	return NewDefaultRegistry(parent,
		WithLLMClient(nil, workDir),
		WithExecEnvironment(agentexec.NewLocalEnvironment(workDir)),
		WithSubgraphs(map[string]*pipeline.Graph{"child": child}),
	)
}

func postFactoAssertMarker(t *testing.T, wantPath, marker string, forbidden ...string) {
	t.Helper()
	got, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("child tool output not at %s: %v", wantPath, err)
	}
	if string(got) != marker {
		t.Errorf("file content = %q, want %q", got, marker)
	}
	for _, path := range forbidden {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("child tool output leaked to %s (stat err=%v)", path, err)
		}
	}
}

// TestSubgraph_ChildToolNodeRunsInSubgraphWorkingDir is the #814 acceptance
// test: a subgraph child tool node with no working_dir of its own writes a
// file, and it lands under the subgraph node's relative working_dir (resolved
// under the parent run workdir), not the parent workdir.
func TestSubgraph_ChildToolNodeRunsInSubgraphWorkingDir(t *testing.T) {
	requireSh(t)
	parentWork := t.TempDir()
	slotDir := filepath.Join(parentWork, "wt", "slot-a")
	if err := os.MkdirAll(slotDir, 0o755); err != nil {
		t.Fatal(err)
	}

	child := toolWriteChildGraph("subgraph-marker")
	parent := pipeline.NewGraph("parent")
	parent.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	parent.AddNode(&pipeline.Node{
		ID: "sg", Shape: "tab", Label: "Sub",
		Attrs: map[string]string{"subgraph_ref": "child", "working_dir": "wt/slot-a"},
	})
	parent.AddNode(&pipeline.Node{ID: "end", Shape: "Msquare", Label: "End"})
	parent.AddEdge(&pipeline.Edge{From: "s", To: "sg"})
	parent.AddEdge(&pipeline.Edge{From: "sg", To: "end"})

	reg := subgraphTestRegistry(parent, child, parentWork)
	engine := pipeline.NewEngine(parent, reg, pipeline.WithArtifactDir(t.TempDir()))
	res, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", res.Status)
	}

	postFactoAssertMarker(t,
		filepath.Join(slotDir, "marker.txt"), "subgraph-marker",
		filepath.Join(parentWork, "marker.txt"))
}

// TestParallel_BranchWorkingDirScopesSubgraphSlot pins the #420 seam: a
// parallel node's branch.0.working_dir override lands on its target subgraph
// node and scopes that slot's child engine to the directory (absolute here, so
// both resolution branches of effectiveWorkingDir are covered).
func TestParallel_BranchWorkingDirScopesSubgraphSlot(t *testing.T) {
	requireSh(t)
	parentWork := t.TempDir()
	slotDir := t.TempDir()

	child := toolWriteChildGraph("slot-marker")
	parent := pipeline.NewGraph("parent")
	parent.AddNode(&pipeline.Node{
		ID: "P", Shape: "component", Label: "Parallel",
		Attrs: map[string]string{
			"parallel_targets":     "SlotA",
			"branch.0.target":      "SlotA",
			"branch.0.working_dir": slotDir,
		},
	})
	parent.AddNode(&pipeline.Node{
		ID: "SlotA", Shape: "tab", Label: "SlotA",
		Attrs: map[string]string{"subgraph_ref": "child"},
	})
	parent.AddEdge(&pipeline.Edge{From: "P", To: "SlotA"})

	reg := subgraphTestRegistry(parent, child, parentWork)
	pctx := pipeline.NewPipelineContext()
	pctx.SetInternal(pipeline.InternalKeyArtifactDir, t.TempDir())
	outcome, err := reg.Execute(context.Background(), parent.Nodes["P"], pctx)
	if err != nil {
		t.Fatalf("parallel execute: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", outcome.Status)
	}

	postFactoAssertMarker(t,
		filepath.Join(slotDir, "marker.txt"), "slot-marker",
		filepath.Join(parentWork, "marker.txt"))
}

// TestSubgraph_NoWorkingDirKeepsParentWorkdir pins that an absent working_dir
// leaves the existing subgraph behavior unchanged: the child tool still runs
// in the parent run workdir.
func TestSubgraph_NoWorkingDirKeepsParentWorkdir(t *testing.T) {
	requireSh(t)
	parentWork := t.TempDir()

	child := toolWriteChildGraph("parent-marker")
	parent := pipeline.NewGraph("parent")
	parent.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	parent.AddNode(&pipeline.Node{
		ID: "sg", Shape: "tab", Label: "Sub",
		Attrs: map[string]string{"subgraph_ref": "child"},
	})
	parent.AddNode(&pipeline.Node{ID: "end", Shape: "Msquare", Label: "End"})
	parent.AddEdge(&pipeline.Edge{From: "s", To: "sg"})
	parent.AddEdge(&pipeline.Edge{From: "sg", To: "end"})

	reg := subgraphTestRegistry(parent, child, parentWork)
	engine := pipeline.NewEngine(parent, reg, pipeline.WithArtifactDir(t.TempDir()))
	res, err := engine.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", res.Status)
	}

	postFactoAssertMarker(t,
		filepath.Join(parentWork, "marker.txt"), "parent-marker")
}

// TestRegistryFactory_ReRootsChildCodergenWorkingDir pins that the scoped
// working_dir reaches the child CODEGEN handler: a child codergen node's
// effectiveWorkingDir resolves under the subgraph working_dir (the existing
// tool-node tests only prove the tool environment root).
func TestRegistryFactory_ReRootsChildCodergenWorkingDir(t *testing.T) {
	parentWork := t.TempDir()
	child := pipeline.NewGraph("child")
	plain := &pipeline.Node{ID: "plain", Shape: "box", Label: "Plain"}
	nested := &pipeline.Node{
		ID: "nested", Shape: "box", Label: "Nested",
		Attrs: map[string]string{"working_dir": "sub"},
	}
	child.AddNode(plain)
	child.AddNode(nested)

	factory := NewRegistryFactory(WithLLMClient(&fakeCompleter{}, parentWork))
	childReg := factory(child, "sg", filepath.Join("wt", "slot-a"))

	codergen := codergenFrom(t, childReg)
	wantRoot := filepath.Join(parentWork, "wt", "slot-a")
	if codergen.workingDir != wantRoot {
		t.Errorf("child codergen workingDir = %q, want %q", codergen.workingDir, wantRoot)
	}
	if got := codergen.effectiveWorkingDir(plain); got != wantRoot {
		t.Errorf("child codergen effectiveWorkingDir(plain) = %q, want %q", got, wantRoot)
	}
	wantNested := filepath.Join(wantRoot, "sub")
	if got := codergen.effectiveWorkingDir(nested); got != wantNested {
		t.Errorf("child codergen effectiveWorkingDir(nested) = %q, want %q", got, wantNested)
	}
}

// codergenWritablePathsChildGraph builds a child graph whose only work is a
// codergen node declaring writable_paths: "**" and no working_dir of its own,
// so the codergen handler's (scoped) workingDir becomes the jail anchor unless
// the escape gate refuses it.
func codergenWritablePathsChildGraph() *pipeline.Graph {
	child := pipeline.NewGraph("child")
	child.AddNode(&pipeline.Node{ID: "cs", Shape: "Mdiamond", Label: "ChildStart"})
	child.AddNode(&pipeline.Node{
		ID: "agent", Shape: "box", Label: "Agent",
		Attrs: map[string]string{
			"prompt":         "hi",
			"writable_paths": "**",
		},
	})
	child.AddNode(&pipeline.Node{ID: "ce", Shape: "Msquare", Label: "ChildEnd"})
	child.AddEdge(&pipeline.Edge{From: "cs", To: "agent"})
	child.AddEdge(&pipeline.Edge{From: "agent", To: "ce"})
	return child
}

// TestSubgraph_EscapingWorkingDirRefusedForWritablePathsChild is the #814
// containment test: a subgraph working_dir outside the parent run workdir must
// not relocate a child writable_paths jail anchor. The child codergen node is
// refused fail-closed (ErrPathEscape) rather than anchoring the jail at the
// outside directory.
func TestSubgraph_EscapingWorkingDirRefusedForWritablePathsChild(t *testing.T) {
	parentWork := t.TempDir()
	outside := t.TempDir()
	if outside == parentWork {
		t.Fatal("test setup error: outside dir equals parent run workdir")
	}

	child := codergenWritablePathsChildGraph()
	parent := pipeline.NewGraph("parent")
	parent.AddNode(&pipeline.Node{ID: "s", Shape: "Mdiamond", Label: "Start"})
	parent.AddNode(&pipeline.Node{
		ID: "sg", Shape: "tab", Label: "Sub",
		Attrs: map[string]string{"subgraph_ref": "child", "working_dir": outside},
	})
	parent.AddNode(&pipeline.Node{ID: "end", Shape: "Msquare", Label: "End"})
	parent.AddEdge(&pipeline.Edge{From: "s", To: "sg"})
	parent.AddEdge(&pipeline.Edge{From: "sg", To: "end"})

	opts := []RegistryOption{
		WithLLMClient(&fakeCompleter{responseText: "ok"}, parentWork),
		WithExecEnvironment(agentexec.NewLocalEnvironment(parentWork)),
		WithSubgraphs(map[string]*pipeline.Graph{"child": child}),
	}
	reg := NewDefaultRegistry(parent, opts...)
	baseFactory := NewRegistryFactory(opts...)
	subgraph := pipeline.NewSubgraphHandler(
		map[string]*pipeline.Graph{"child": child}, reg, nil, baseFactory,
	)

	pctx := pipeline.NewPipelineContext()
	pctx.SetInternal(pipeline.InternalKeyArtifactDir, t.TempDir())
	node := parent.Nodes["sg"]
	outcome, err := subgraph.Execute(context.Background(), node, pctx)
	if outcome.Status != pipeline.OutcomeFail {
		t.Fatalf("subgraph status = %q, want fail (escaping subgraph working_dir must not relocate the jail anchor)", outcome.Status)
	}
	if err == nil {
		t.Fatal("subgraph returned nil error; child failure should propagate out of a graph with no failure edge")
	}

	// Execute the child codergen node through the same scoped registry the
	// subgraph built, so the refusal reason is observable: it must be the
	// working_dir escape, not some unrelated failure.
	childReg := baseFactory(child, "sg", outside)
	agentNode := child.Nodes["agent"]
	childOutcome, childErr := childReg.Execute(context.Background(), agentNode, pipeline.NewPipelineContext())
	if childErr != nil {
		t.Fatalf("child codergen execute returned error %v; want a routable OutcomeFail", childErr)
	}
	if childOutcome.Status != pipeline.OutcomeFail {
		t.Fatalf("child status = %q, want fail", childOutcome.Status)
	}
	if !strings.Contains(childOutcome.FailureReason, "escapes") {
		t.Errorf("child FailureReason = %q, want the working_dir escape refusal", childOutcome.FailureReason)
	}
	if !strings.Contains(childOutcome.ContextUpdates[pipeline.ContextKeyLastResponse], "escapes") {
		t.Errorf("child last_response = %q, want the working_dir escape refusal", childOutcome.ContextUpdates[pipeline.ContextKeyLastResponse])
	}
}

// TestSubgraph_ContainedWorkingDirKeepsJailAnchorInsideRunWorkdir pins the
// other side: a relative subgraph working_dir inside the parent run workdir
// scopes the child codergen handler to that slot and validates cleanly against
// the parent run workdir jail root.
func TestSubgraph_ContainedWorkingDirKeepsJailAnchorInsideRunWorkdir(t *testing.T) {
	parentWork := t.TempDir()
	slot := filepath.Join(parentWork, "wt", "slot-a")
	if err := os.MkdirAll(slot, 0o755); err != nil {
		t.Fatal(err)
	}

	child := codergenWritablePathsChildGraph()
	childReg := NewRegistryFactory(WithLLMClient(&fakeCompleter{}, parentWork))(
		child, "sg", filepath.Join("wt", "slot-a"))

	codergen := codergenFrom(t, childReg)
	if got := codergen.effectiveWorkingDir(child.Nodes["agent"]); got != slot {
		t.Errorf("child codergen workingDir = %q, want %q", got, slot)
	}
	// The scoped env reports the subgraph dir as its WorkingDir but keeps the
	// parent run workdir as its SessionRoot, so the jail anchor stays inside
	// the run workdir.
	env, ok := agentexec.NewLocalEnvironment(parentWork).WithWorkingDir(slot).(*agentexec.LocalEnvironment)
	if !ok {
		t.Fatal("WithWorkingDir did not return *LocalEnvironment")
	}
	if env.WorkingDir() != slot {
		t.Errorf("scoped env WorkingDir = %q, want %q", env.WorkingDir(), slot)
	}
	if env.SessionRoot() != parentWork {
		t.Errorf("scoped env SessionRoot = %q, want parent run workdir %q", env.SessionRoot(), parentWork)
	}
	if err := agentexec.ValidateWritablePaths(slot, []string{"**"}, env.SessionRoot()); err != nil {
		t.Errorf("contained slot dir refused by jail validation: %v", err)
	}
}
