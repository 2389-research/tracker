// ABOUTME: Core data model for pipeline graphs: Graph, Node, Edge structs.
// ABOUTME: Provides shape-to-handler mapping and graph traversal helpers.
package pipeline

import "strings"

// shapeHandlerMap maps DOT node shapes to handler names.
var shapeHandlerMap = map[string]string{
	"Mdiamond":      "start",
	"Msquare":       "exit",
	"box":           "codergen",
	"hexagon":       "wait.human",
	"diamond":       "conditional",
	"component":     "parallel",
	"tripleoctagon": "parallel.fan_in",
	"parallelogram": "tool",
	"house":         "stack.manager_loop",
	"tab":           "subgraph",
}

// ShapeToHandler returns the handler name for a DOT node shape.
// Returns ("", false) if the shape is not recognized.
func ShapeToHandler(shape string) (string, bool) {
	h, ok := shapeHandlerMap[shape]
	return h, ok
}

// Graph represents a parsed pipeline as a directed graph.
type Graph struct {
	Name      string
	Nodes     map[string]*Node
	Edges     []*Edge
	Attrs     map[string]string
	StartNode string
	ExitNode  string

	// NodeOrder preserves the declaration order of nodes from the source file.
	// Used by the TUI to display nodes in a sensible order (declaration order)
	// rather than BFS order which puts "Done" in the middle.
	NodeOrder []string

	// Inputs is the caller-supplied run signature declared by the workflow
	// (dippin `inputs` block, #553/#190). Empty for a pipeline that declares no
	// inputs — behavior is then identical to before the feature existed.
	Inputs []InputSpec

	// ElseTarget is the section-level `else -> <node>` default of the dippin
	// edges block (ir.Workflow.ElseTarget, #649): the destination for a node
	// whose guard edges all fail to match and which has no unconditional edge
	// of its own. It is deliberately NOT materialized as an Edge — the edge
	// list stays what the source declared (matching dippin, whose EdgesFrom
	// never exposes it) — and it is success-side only: a node whose outcome is
	// "fail" never routes here (see Engine.selectByElse). Empty when the
	// source declares no `else`; DOT graphs never set it.
	ElseTarget string

	// DippinValidated is set to true when the graph was produced from a .dip
	// source that has already passed dippin-lang's structural validator
	// (DIP001–DIP009). Tracker's own validateGraph skips checks that overlap
	// with those diagnostics, preventing false positives and divergence between
	// `dippin doctor` and `tracker validate`.
	//
	// CONTRACT: this flag reflects the graph's state at the moment dippin
	// validation ran. If the graph is subsequently mutated (nodes or edges
	// added/removed programmatically), callers MUST clear this flag or
	// re-run dippin validation before calling Validate again — otherwise
	// tracker's structural checks will be skipped for a shape that has
	// changed since dippin last validated it.
	DippinValidated bool

	// LintWarnings carries pre-formatted warning lines from dippin-lang's
	// lint pass (DIP1XX). Populated by LoadDippinWorkflowFromIR for .dip /
	// .dipx sources and empty for DOT graphs. tracker.ValidateAll surfaces
	// these alongside its own structural warnings so callers (validate /
	// simulate / doctor) see a single warnings list without re-running any
	// DIP-coded check on the tracker side. Format matches tracker's
	// single-line convention ("warning[DIPxxx]: ...") to render cleanly
	// inside bulleted "Validation Warnings" output.
	LintWarnings []string

	// Adjacency indexes for O(1) edge lookup. Built by AddEdge.
	outgoing map[string][]*Edge
	incoming map[string][]*Edge

	// finalized marks a graph produced by PrepareForExecution. A finalized
	// graph is the execution snapshot: its adjacency indexes were rebuilt from
	// Edges and must stay consistent, so the AddNode/AddEdge mutators become
	// no-ops on it (SIFT-SUB-03-02). Hiding the public Nodes/Edges fields to
	// close direct-field mutation is deferred; the mutator freeze plus the
	// deep clone in PrepareForExecution are the boundary today.
	finalized bool
}

// NewGraph creates an empty Graph with the given name.
func NewGraph(name string) *Graph {
	return &Graph{
		Name:     name,
		Nodes:    make(map[string]*Node),
		Attrs:    make(map[string]string),
		outgoing: make(map[string][]*Edge),
		incoming: make(map[string][]*Edge),
	}
}

// AddNode adds a node to the graph and resolves its handler from its shape.
// If the node has an Mdiamond shape, it is set as the start node.
// If the node has an Msquare shape, it is set as the exit node.
// Duplicate node IDs silently replace the previous node; use Validate to enforce uniqueness.
func (g *Graph) AddNode(n *Node) {
	if g.finalized {
		return
	}
	if n.Attrs == nil {
		n.Attrs = make(map[string]string)
	}
	resolveNodeHandler(n)
	g.Nodes[n.ID] = n

	switch n.Shape {
	case "Mdiamond":
		g.StartNode = n.ID
	case "Msquare":
		g.ExitNode = n.ID
	}
}

// resolveNodeHandler assigns n.Handler based on shape, explicit type, and diamond overrides.
func resolveNodeHandler(n *Node) {
	explicitType := n.Attrs["type"]
	if explicitType != "" {
		n.Handler = explicitType
		return
	}
	if handler, ok := ShapeToHandler(n.Shape); ok {
		n.Handler = handler
	}
	applyDiamondOverrides(n)
}

// applyDiamondOverrides adjusts the handler for diamond-shaped nodes that carry
// a tool_command or prompt attribute. These are special cases where the DOT graph
// generator uses the diamond shape but intends tool or codergen semantics.
func applyDiamondOverrides(n *Node) {
	if n.Handler != "conditional" {
		return
	}
	// Diamond nodes with a tool_command should use the tool handler.
	if n.Attrs["tool_command"] != "" {
		n.Handler = "tool"
		return
	}
	// Diamond nodes with a prompt (but no tool_command) should use codergen.
	if n.Shape == "diamond" && n.Attrs["prompt"] != "" {
		n.Handler = "codergen"
		if n.Attrs["auto_status"] == "" {
			n.Attrs["auto_status"] = "true"
		}
	}
}

// AddEdge adds a directed edge to the graph.
// No referential integrity check is performed; use Validate to enforce that endpoints exist.
func (g *Graph) AddEdge(e *Edge) {
	if g.finalized {
		return
	}
	g.addEdge(e)
}

// addEdge appends an edge and updates the adjacency indexes, bypassing the
// finalized freeze. Used both by the public AddEdge (which gates on finalized)
// and by PrepareForExecution to rebuild indexes on the clone before it is
// frozen.
func (g *Graph) addEdge(e *Edge) {
	if e.Attrs == nil {
		e.Attrs = make(map[string]string)
	}
	g.Edges = append(g.Edges, e)
	if g.outgoing == nil {
		g.outgoing = make(map[string][]*Edge)
	}
	if g.incoming == nil {
		g.incoming = make(map[string][]*Edge)
	}
	g.outgoing[e.From] = append(g.outgoing[e.From], e)
	g.incoming[e.To] = append(g.incoming[e.To], e)
}

// PrepareForExecution returns a finalized, execution-ready snapshot of g. It is
// the single graph-finalization boundary before a run (SIFT-SUB-03-02). The
// returned graph:
//
//   - is a deep clone, isolated from any later mutation of the caller's graph
//     (clone isolation);
//   - has its adjacency indexes rebuilt from Edges, so a caller that appended to
//     Edges directly (bypassing AddEdge) cannot leave the indexes stale
//     (stale-index repair);
//   - is frozen: AddNode/AddEdge become no-ops on it, so post-finalization
//     mutation cannot desync the indexes again;
//   - has passed the tracker-owned final invariants — checks that hold for any
//     execution graph regardless of loader provenance. DippinValidated suppresses
//     the source-overlapping structural checks in validateGraph, but it is never
//     permission to skip these execution-critical invariants.
//
// The caller's graph is left untouched. Callers keep running Validate on the
// returned graph for the full (provenance-aware) structural + tracker checks;
// PrepareForExecution only guarantees the invariants that must never be bypassed.
func PrepareForExecution(g *Graph) (*Graph, error) {
	if g == nil {
		return nil, &ValidationError{Errors: []string{"graph is nil"}}
	}
	clone := g.cloneForExecution()
	if err := finalInvariants(clone); err != nil {
		return nil, err
	}
	clone.finalized = true
	return clone, nil
}

// Clone deep-copies g: nodes, edges, attrs, and slices are independent copies,
// and the adjacency indexes are rebuilt from Edges. It is the single Graph
// clone implementation (#819) — every execution/param-injection clone goes
// through it, so a new Graph field cannot be dropped by one call site only.
func (g *Graph) Clone() *Graph {
	clone := &Graph{
		Name:            g.Name,
		Nodes:           make(map[string]*Node, len(g.Nodes)),
		Edges:           make([]*Edge, 0, len(g.Edges)),
		Attrs:           copyStringMap(g.Attrs),
		StartNode:       g.StartNode,
		ExitNode:        g.ExitNode,
		NodeOrder:       append([]string(nil), g.NodeOrder...),
		Inputs:          append([]InputSpec(nil), g.Inputs...),
		ElseTarget:      g.ElseTarget,
		DippinValidated: g.DippinValidated,
		LintWarnings:    append([]string(nil), g.LintWarnings...),
		outgoing:        make(map[string][]*Edge),
		incoming:        make(map[string][]*Edge),
		finalized:       g.finalized,
	}
	for id, n := range g.Nodes {
		clone.Nodes[id] = &Node{
			ID:      n.ID,
			Shape:   n.Shape,
			Label:   n.Label,
			Handler: n.Handler,
			Attrs:   copyStringMap(n.Attrs),
		}
	}
	// Rebuild the indexes from the authoritative Edges slice (in order), so any
	// staleness in the source graph's indexes is discarded, not carried over.
	for _, e := range g.Edges {
		clone.addEdge(&Edge{
			From:      e.From,
			To:        e.To,
			Label:     e.Label,
			Choice:    e.Choice,
			Condition: e.Condition,
			Override:  e.Override,
			Attrs:     copyStringMap(e.Attrs),
		})
	}
	return clone
}

// cloneForExecution deep-clones g via Clone and returns an unfinalized copy
// (PrepareForExecution sets the finalized flag after the final invariants pass).
func (g *Graph) cloneForExecution() *Graph {
	clone := g.Clone()
	clone.finalized = false
	return clone
}

// finalInvariants enforces the tracker-owned invariants that must hold for any
// execution graph regardless of loader provenance. Edge-endpoint integrity is
// execution-critical — edge selection dereferences g.Nodes[e.To], so a dangling
// edge crashes the run — and cannot false-positive on a valid graph, so it runs
// even when DippinValidated would suppress validateGraph's structural checks
// (SIFT-SUB-03-02). It deliberately does NOT rerun dippin-owned lint/diagnostics.
func finalInvariants(g *Graph) error {
	ve := &ValidationError{}
	validateEdgeEndpoints(g, ve)
	if ve.hasErrors() {
		return ve
	}
	return nil
}

// ElseRoute reports whether nodeID is covered by the section-level `else`
// default and, if so, the target. A node qualifies exactly when dippin's
// simulator would route it to ElseTarget after every guard misses: it has at
// least one outgoing edge and none of them is unconditional. An edge-less node
// is a dead end in both runtimes (never rescued by else), and a node with its
// own unconditional edge always takes that edge instead. The caller still has
// to establish that no guard/label matched and that the outcome is not a
// failure — this is the static half of the rule only.
func (g *Graph) ElseRoute(nodeID string) (string, bool) {
	if g.ElseTarget == "" {
		return "", false
	}
	edges := g.OutgoingEdges(nodeID)
	if len(edges) == 0 {
		return "", false
	}
	for _, e := range edges {
		if e.Condition == "" {
			return "", false
		}
	}
	return g.ElseTarget, true
}

// successorIDs lists the nodes one hop from nodeID: every explicit outgoing
// edge plus the section-level else target when the node is covered by it
// (#649) — a producer upstream of such a node does reach the else target at
// runtime, so the availability walk must follow that implicit edge too.
func successorIDs(g *Graph, nodeID string) []string {
	edges := g.OutgoingEdges(nodeID)
	out := make([]string, 0, len(edges)+1)
	for _, e := range edges {
		out = append(out, e.To)
	}
	if target, ok := g.ElseRoute(nodeID); ok {
		out = append(out, target)
	}
	return out
}

// predecessorIDs is the reverse of successorIDs: every explicit incoming edge
// source plus each node whose section-level else route lands on nodeID (#649).
func predecessorIDs(g *Graph, nodeID string) []string {
	edges := g.IncomingEdges(nodeID)
	out := make([]string, 0, len(edges))
	for _, e := range edges {
		out = append(out, e.From)
	}
	if g.ElseTarget != nodeID {
		return out
	}
	for id := range g.Nodes { // set semantics; callers intersect, so order is irrelevant
		if _, ok := g.ElseRoute(id); ok {
			out = append(out, id)
		}
	}
	return out
}

// OutgoingEdges returns all edges originating from the given node ID.
// Returns a copy to prevent callers from mutating internal state.
func (g *Graph) OutgoingEdges(nodeID string) []*Edge {
	if g.outgoing != nil {
		src := g.outgoing[nodeID]
		if len(src) == 0 {
			return nil
		}
		out := make([]*Edge, len(src))
		copy(out, src)
		return out
	}
	var result []*Edge
	for _, e := range g.Edges {
		if e.From == nodeID {
			result = append(result, e)
		}
	}
	return result
}

// IncomingEdges returns all edges terminating at the given node ID.
// Returns a copy to prevent callers from mutating internal state.
func (g *Graph) IncomingEdges(nodeID string) []*Edge {
	if g.incoming != nil {
		src := g.incoming[nodeID]
		if len(src) == 0 {
			return nil
		}
		out := make([]*Edge, len(src))
		copy(out, src)
		return out
	}
	var result []*Edge
	for _, e := range g.Edges {
		if e.To == nodeID {
			result = append(result, e)
		}
	}
	return result
}

// RequiredDeps returns the parsed comma-separated list from
// g.Attrs["requires"]. Whitespace around each entry is trimmed; empty
// entries are dropped; duplicates are removed in declaration order.
// Returns nil for empty/missing attrs.
//
// The "requires" attr is populated by the dippin adapter from the
// workflow header's `requires:` field (dippin-lang v0.26.0+). The
// adapter's extractRequires also deduplicates, so RequiredDeps is
// defensive: a caller that synthesizes a Graph directly (or reads
// pre-v0.29.0 attrs) still gets a clean list. pipeline.Preflight
// consumes this list and emits one warning per unrecognized dep —
// without dedup, duplicates would surface duplicate warnings.
func (g *Graph) RequiredDeps() []string {
	return normalizeDeclaredKeys(strings.Split(g.Attrs["requires"], ","))
}

// Node represents a single step in the pipeline.
type Node struct {
	ID      string
	Shape   string
	Label   string
	Attrs   map[string]string
	Handler string
}

// Edge represents a directed connection between two nodes.
type Edge struct {
	From  string
	To    string
	Label string
	// Choice is the stable routing key for human-gate edges (DIP150, dippin-lang
	// v0.42.0). When non-empty, edge selection uses Choice instead of Label.
	// Display in the TUI uses Label when set, falling back to To.
	Choice    string
	Condition string
	// Override marks the edge as a validation-override path. When the engine
	// traverses an override edge from a wait.human gate, the run's terminal
	// EngineResult.Status becomes OutcomeValidationOverridden (audit-only;
	// routing is unaffected). Valid only on edges from wait.human-handler
	// nodes; enforced by the adapter at graph construction time.
	Override bool
	Attrs    map[string]string
}
