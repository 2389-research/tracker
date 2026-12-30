// ABOUTME: Handler interface and registry for pipeline node execution dispatch.
// ABOUTME: Each node shape maps to a handler; the registry resolves and executes them.
package pipeline

import (
	"context"
	"fmt"
)

const (
	OutcomeSuccess TerminalStatus = "success"
	OutcomeRetry   TerminalStatus = "retry"
	OutcomeFail    TerminalStatus = "fail"
)

// Outcome represents the result of executing a handler on a pipeline node.
type Outcome struct {
	Status             TerminalStatus
	ContextUpdates     map[string]string
	PreferredLabel     string
	SuggestedNextNodes []string
	// FreeformReply marks a human gate whose reply came from freeform input:
	// `mode: freeform`, or an interview-mode gate that parsed zero questions
	// and fell back to freeform (#721). Edge routing treats an unmatched reply
	// from such a gate as an unmatched freeform reply, never falling back to
	// lexical target order. The handler sets it from the resolved node config,
	// so a stylesheet- or graph-variable-supplied mode is covered too.
	FreeformReply bool
	Stats         *SessionStats // optional, populated by codergen handler
	// FailureReason is an optional short, human-readable reason for an
	// OutcomeFail (e.g. "command timed out after 5m0s", a writable_paths
	// refuse-to-start). The engine attaches it as Err on the node's
	// stage_failed events so the TUI failure line and `tracker diagnose`
	// surface the cause instead of "no error details captured" (#642 review).
	// Empty on success and on failures whose cause is already in tool_stderr.
	FailureReason string
	// ChildUsage is the aggregated usage of a child run that executed under
	// this node (subgraph, manager_loop). When non-nil, Trace.AggregateUsage
	// folds it into totals and per-provider rollups so the parent trace
	// reflects spend that happened inside the child. Required for
	// BudgetGuard enforcement to see child spend once control returns to
	// the parent.
	ChildUsage *UsageSummary
	// Tool groups the tool handler's per-node observations. Every field is
	// populated ONLY by the tool handler; on any other handler's outcome the
	// zero value (nil slice, nil pointers) means "not a tool node" — grouping
	// removes the old ambiguity of these fields sitting flat on Outcome (#454).
	Tool ToolDetail
	// MissingStatus records an auto_status node that completed normally but
	// produced no parseable STATUS line (#346). When non-nil the engine emits
	// EventAutoStatusMissing. On goal_gate nodes the handler also sets
	// Status = OutcomeFail (fail-closed: an unparseable verdict on a gate is
	// an anomaly, not a pass); on plain auto_status nodes the legacy success
	// default is kept and this field is the only signal. Populated only by
	// the codergen handler.
	MissingStatus *AutoStatusDetail
	// OverrideActor is the Actor classification of the interviewer that produced
	// this outcome. Populated by HumanHandler from its bound interviewer's
	// Actor() method (via actorOf helper). The engine reads this at edge-selection
	// time when an override edge is traversed, to populate OverrideDetail.Actor.
	// Empty for non-wait.human handlers (they cannot originate override edges).
	OverrideActor Actor
	// ChildOverride carries OverrideDetail entries propagated up from a child
	// run (subgraph, manager_loop, or parallel branch with a subgraph child).
	// The engine's applyOutcome path appends these to the parent's
	// runState.validationOverrides after the handler returns.
	ChildOverride []OverrideDetail
}

// ToolDetail groups the tool handler's per-node observations. All fields are
// populated only by the tool handler (#454); the zero value denotes a non-tool
// node or a tool node with no anomalies.
type ToolDetail struct {
	// Truncations records output streams that exceeded their per-stream cap
	// during this node's execution. The engine emits one
	// EventToolOutputTruncated per entry so `tracker diagnose` and the audit
	// log can correlate routing misses with truncation (issue #208).
	Truncations []TruncationDetail
	// MissingMarker records a marker_grep regex that produced no match (issue
	// #210). When non-nil the engine emits EventToolMarkerMissing before its
	// normal post-node accounting; the handler also sets Status = OutcomeFail so
	// routing does not silently fall through to an unconditional edge.
	MissingMarker *MarkerDetail
	// MissingRoute records the absence of a _TRACKER_ROUTE= sentinel in captured
	// stdout when the node had route_required: true (#212). Same flow as
	// MissingMarker: handler sets Status = Fail, engine emits EventToolRouteMissing.
	// Sentinel extraction runs unconditionally; this is populated only when the
	// missing-sentinel + route_required combination triggers a fail.
	MissingRoute *RouteDetail
	// Timeout records that the command exceeded the node's `timeout:` and was
	// killed (#644). The handler sets Status = OutcomeFail and appends
	// "command timed out after <timeout>" to ctx.tool_stderr; the engine emits
	// EventToolTimeout so `tracker diagnose` can name the cause.
	Timeout *ToolTimeoutDetail
}

// Handler defines the interface for pipeline node execution. Each handler has
// a unique name and an Execute method that processes a node within a pipeline context.
type Handler interface {
	Name() string
	Execute(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error)
}

// HandlerRegistry stores named handlers and dispatches execution to the
// appropriate handler based on a node's Handler field.
type HandlerRegistry struct {
	handlers map[string]Handler
}

// NewHandlerRegistry creates an empty handler registry.
func NewHandlerRegistry() *HandlerRegistry {
	return &HandlerRegistry{handlers: make(map[string]Handler)}
}

// Register adds a handler to the registry, keyed by its Name(). If a handler
// with the same name already exists, it is overwritten.
func (r *HandlerRegistry) Register(h Handler) {
	r.handlers[h.Name()] = h
}

// Has reports whether a handler with the given name is registered.
func (r *HandlerRegistry) Has(name string) bool {
	_, ok := r.handlers[name]
	return ok
}

// Get returns the handler registered under the given name, or nil if not found.
func (r *HandlerRegistry) Get(name string) Handler {
	return r.handlers[name]
}

// Execute looks up the handler for the given node and delegates execution to it.
// Returns an error if no handler is registered for the node's Handler field.
func (r *HandlerRegistry) Execute(ctx context.Context, node *Node, pctx *PipelineContext) (Outcome, error) {
	h := r.Get(node.Handler)
	if h == nil {
		return Outcome{}, fmt.Errorf("no handler registered for %q (node %q)", node.Handler, node.ID)
	}
	return h.Execute(ctx, node, pctx)
}
