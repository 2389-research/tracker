// ABOUTME: Event types emitted by the agent session for UI rendering and logging.
// ABOUTME: Defines EventType constants, Event struct, EventHandler interface, and multi-handler fan-out.
package agent

import (
	"encoding/json"
	"time"

	"github.com/2389-research/tracker/llm"
)

// EventType identifies the kind of event emitted during an agent session.
type EventType string

const (
	EventSessionStart         EventType = "session_start"
	EventSessionEnd           EventType = "session_end"
	EventTurnStart            EventType = "turn_start"
	EventTurnEnd              EventType = "turn_end"
	EventToolCallStart        EventType = "tool_call_start"
	EventToolCallEnd          EventType = "tool_call_end"
	EventTextDelta            EventType = "text_delta"
	EventError                EventType = "error"
	EventContextWindowWarning EventType = "context_window_warning"
	EventSteeringInjected     EventType = "steering_injected"
	EventProviderFailover     EventType = "provider_failover"
	// EventStatusUpdate is an agent-authored, plain-language status the model
	// emits via the report_status tool — a high-level "what I'm doing / what I
	// just finished" narration, distinct from the low-level turn/tool plumbing (#494).
	EventStatusUpdate        EventType = "status_update"
	EventLLMRequestStart     EventType = "llm_request_start"
	EventLLMReasoning        EventType = "llm_reasoning"
	EventLLMText             EventType = "llm_text"
	EventLLMToolPrepare      EventType = "llm_tool_prepare"
	EventLLMFinish           EventType = "llm_finish"
	EventLLMProviderRaw      EventType = "llm_provider_raw"
	EventToolCacheHit        EventType = "tool_cache_hit"
	EventContextCompaction   EventType = "context_compaction"
	EventTurnMetrics         EventType = "turn_metrics"
	EventLLMRequestPreparing EventType = "llm_request_preparing"
	// EventVerify is emitted for verify-after-edit status updates (pass/fail/retry).
	// Use EventError only for infrastructure failures (binary not found, etc.).
	EventVerify EventType = "verify"
	// EventCheckpoint is emitted when a turn-budget checkpoint fires and its
	// message is injected into the conversation as a user message.
	EventCheckpoint EventType = "checkpoint"
)

// TurnMetrics captures per-turn token and performance data.
type TurnMetrics struct {
	InputTokens        int
	OutputTokens       int
	CacheReadTokens    int
	CacheWriteTokens   int
	ContextUtilization float64
	ToolCacheHits      int
	ToolCacheMisses    int
	TurnDuration       time.Duration
	EstimatedCost      float64
}

// Event carries data about something that happened during an agent session.
type Event struct {
	Type               EventType
	Timestamp          time.Time
	SessionID          string
	NodeID             string // Pipeline node that owns this session (empty for standalone sessions).
	Turn               int
	ToolName           string
	ToolInput          string
	ToolOutput         string
	ToolError          string
	Text               string
	Err                error
	ContextUtilization float64
	Provider           string
	Model              string
	Preview            string
	ProviderEvent      string
	FinishReason       string
	// Disposition is the session's stop-reason token on EventSessionEnd (#754)
	// — agent.Disposition.String(). Empty on every other event type.
	Disposition  string
	Usage        llm.Usage
	Metrics      *TurnMetrics
	ToolDuration time.Duration
	// CallID groups every event belonging to one LLM request. Carried from
	// llm.TraceEvent because the session re-emits every trace event as an
	// agent llm_* event, and in a normal run that re-emission is the only
	// path the activity log sees — the client-level writer skips
	// session-owned events. Without the field here the id is dropped
	// exactly where it matters.
	CallID string
	// RequestRaw is the verbatim wire body, set on the request-start event.
	// Carried for the same reason as CallID.
	RequestRaw json.RawMessage
}

// EventHandler receives events emitted by the agent session.
type EventHandler interface {
	HandleEvent(evt Event)
}

// EventHandlerFunc is an adapter to allow the use of ordinary functions as EventHandlers.
type EventHandlerFunc func(evt Event)

func (f EventHandlerFunc) HandleEvent(evt Event) {
	f(evt)
}

type noopHandler struct{}

func (noopHandler) HandleEvent(Event) {}

// NoopHandler silently discards all events.
var NoopHandler EventHandler = noopHandler{}

// MultiHandler returns an EventHandler that fans out each event to all provided handlers.
func MultiHandler(handlers ...EventHandler) EventHandler {
	return multiHandler(handlers)
}

type multiHandler []EventHandler

func (m multiHandler) HandleEvent(evt Event) {
	for _, h := range m {
		if h != nil {
			h.HandleEvent(evt)
		}
	}
}

// NodeScopedHandler wraps an EventHandler and stamps every event with a
// pipeline NodeID. This lets parallel branches identify their events without
// the agent layer needing to know about pipeline concepts.
//
// A node id already on the event is an ENCLOSING scope, so the stamp composes
// as "<scope>/<existing>" rather than overwriting — the same rule
// pipeline.NodeScopedPipelineHandler applies to pipeline events. Only handlers
// stamp Event.NodeID (a session never sets it), and a nested scope is applied
// by wrapping the handler the enclosing scope already wrapped: a subgraph's
// registry factory scopes the parent's handler to "Task02", then the child's
// codergen handler scopes that to "Implement". Overwriting there labelled the
// agent's events "Implement" (then "Task02" once the outer wrapper ran), while
// every pipeline event for the same node — its decision_outcome rollup
// included — read "Task02/Implement". run.json keys per-node usage by that id,
// so the mismatch counted the same agent's tokens under two different nodes;
// composing keeps one node with one id across every stream (#717).
func NodeScopedHandler(nodeID string, inner EventHandler) EventHandler {
	if inner == nil {
		return NoopHandler
	}
	return &nodeScopedHandler{nodeID: nodeID, inner: inner}
}

type nodeScopedHandler struct {
	nodeID string
	inner  EventHandler
}

func (h *nodeScopedHandler) HandleEvent(evt Event) {
	evt.NodeID = scopeNodeID(h.nodeID, evt.NodeID)
	h.inner.HandleEvent(evt)
}

// scopeNodeID composes an enclosing scope with the id already on the event the
// way NodeScopedPipelineHandler does: prefix when the event already names a
// node, adopt the scope when it does not. Anything more clever — keying off
// whether the existing path already starts with the scope, say — would disagree
// with the pipeline events for a child whose id repeats its parent's
// ("Review/Review" there, "Review" here), which is the mismatch this fixes. An
// empty scope is a no-op rather than a leading separator; only a caller with no
// pipeline node at all could pass one.
func scopeNodeID(scope, existing string) string {
	switch {
	case existing == "":
		return scope
	case scope == "":
		return existing
	default:
		return scope + "/" + existing
	}
}
