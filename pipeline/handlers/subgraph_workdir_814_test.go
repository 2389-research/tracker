// ABOUTME: Tests for subgraph working_dir propagation (#814, #420 phase 1) —
// ABOUTME: a subgraph node's working_dir scopes every node in its child engine.
package handlers

import (
	"context"
	"os"
	"path/filepath"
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
