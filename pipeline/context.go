// ABOUTME: Thread-safe key-value store shared across all pipeline nodes during execution.
// ABOUTME: Provides Get/Set/Merge/Snapshot operations and separate internal state for engine bookkeeping.
// ABOUTME: Supports per-node namespace scoping via ScopeToNode — dirty keys are copied into node.<id>.<key>
// ABOUTME: after each node completes, preserving individual node outputs without breaking global backward compat.
package pipeline

import (
	"fmt"
	"strings"
	"sync"
)

// Built-in context keys used by the engine and handlers.
const (
	ContextKeyOutcome        = "outcome"
	ContextKeyPreferredLabel = "preferred_label"
	ContextKeyGoal           = "graph.goal"
	ContextKeyLastResponse   = "last_response"
	ContextKeyHumanResponse  = "human_response"
	ContextKeyToolStdout     = "tool_stdout"
	ContextKeyToolStderr     = "tool_stderr"
	// ContextKeyToolMarker holds the routing marker extracted from a tool
	// node's stdout via the marker_grep attr (#210). The value is the last
	// regex match in stdout (capture group 1 if the regex has groups, full
	// match otherwise). LLM-origin (the tool subprocess emitted it), so
	// NOT in the tool_command safe-key allowlist; conditions can read it,
	// tool_command interpolation cannot.
	ContextKeyToolMarker = "tool_marker"
	// ContextKeyToolMarkerError carries the regex-compile error message
	// when marker_grep is configured with an invalid pattern. The runtime
	// owns this key; declared writes cannot collide with it (same model
	// as writes_error / writes_warning).
	ContextKeyToolMarkerError = "tool_marker_error"
	// ContextKeyToolRoute is the convention-based routing channel
	// (issue #212): the tool handler scans captured stdout for lines
	// matching `^\s*_TRACKER_ROUTE=(.+?)\s*$` and populates this key
	// with the LAST match's captured value (anchored, so an arbitrary
	// "_TRACKER_ROUTE" substring in the middle of another line does
	// not match). The complement to marker_grep (#210): same routing
	// channel idea, but author opts in by emitting the sentinel line
	// instead of declaring a regex on the node. LLM-origin (the
	// subprocess emitted the value), so NOT in the tool_command
	// safe-key allowlist and reserved from declared writes.
	ContextKeyToolRoute = "tool_route"
	// ContextKeySuggestedNextNodes is engine-internal routing state — the
	// mirror of the typed Outcome.SuggestedNextNodes hint. Handlers set the
	// typed field (the source of truth); the engine writes this key at
	// applyOutcome time (#451). Do not write it directly from a handler.
	ContextKeySuggestedNextNodes = "suggested_next_nodes"

	// ContextKeyFanInPolicyDetail records the most recent fan-in policy
	// evaluation (#313) — policy name, success tally, and failed branch IDs.
	// Written by both the parallel and fan-in handlers for non-default
	// (all/quorum) policies, on success and failure, so the audit trail and
	// diagnose can explain policy-caused routing.
	ContextKeyFanInPolicyDetail = "fan_in.policy_detail"

	// ContextKeyParallelResults holds the JSON array of branch results a
	// parallel node writes for its fan-in to merge. It is engine-structural
	// state, so resume compaction always keeps it (#697).
	ContextKeyParallelResults = "parallel.results"

	// ContextKeyBranchID identifies the parallel branch a node is executing
	// inside (#420). The parallel handler seeds it — the branch target node
	// ID — into each branch's isolated context before dispatch, so tool/agent
	// nodes (and any subgraph a branch fans out to, which inherits the branch
	// context snapshot) can namespace their on-disk per-loop state by branch
	// (e.g. `.ai/milestones/${ctx.branch_id}/fix_attempts`). Two concurrent
	// milestone fix-loops then keep independent, non-clobbering counters.
	// Engine-set to an author-controlled graph node ID (never LLM output), so
	// it is on the tool_command safe-key allowlist — unlike LLM-origin ctx.*
	// keys, it may interpolate into a shell command. Empty outside a parallel
	// branch.
	ContextKeyBranchID = "branch_id"

	// ContextKeyResponsePrefix is prepended to a node ID to form a per-node
	// response key (e.g. "response.mynode"). Downstream nodes can reference
	// specific upstream outputs without relying on last_response being current.
	ContextKeyResponsePrefix = "response."

	// ContextKeyTurnLimitMsg holds a diagnostic message when an agent exhausts
	// its turn limit or enters a tool call loop. Present only in failure outcomes
	// from turn-limit exhaustion; absent on normal success.
	ContextKeyTurnLimitMsg = "turn_limit_msg"

	// ContextKeyTurnBreachClass classifies a turn-limit breach under the guard
	// policy (#303). Set by the codergen handler on a breach; read by pipeline
	// edge conditions (e.g. `when ctx.turn_breach_class = operator_decision`).
	// Absent on normal success and on the turn_breach_policy: fail opt-out path
	// (which reproduces today's guillotine exactly).
	ContextKeyTurnBreachClass = "turn_breach_class"

	// ContextKeyNodeCostExceeded is set to "true" when the per-node MaxCostUSD
	// ceiling is breached; cleared to "" by all other outcome paths so downstream
	// conditional routing sees a clean state after recovery. (#304)
	ContextKeyNodeCostExceeded = "node_cost_exceeded"

	// ContextKeyNodeNoProgress is set to "true" when the no-progress detector
	// fires; cleared to "" by all other outcome paths. (#304)
	ContextKeyNodeNoProgress = "node_no_progress"

	// ContextKeyPermissionDenied records the Claude Code tool calls refused on
	// the current node when it failed for that reason (#676, #749): the
	// refusal count and the refused tool names, e.g. "2: Bash, Write". Cleared
	// to "" by every other codergen (agent) outcome path, like
	// node_cost_exceeded / node_no_progress; tool and human nodes leave it
	// unchanged.
	ContextKeyPermissionDenied = "permission_denied"

	// Turn-breach classification values (#303).
	TurnBreachClassPathological     = "pathological"      // loop / no-progress → stop
	TurnBreachClassVerifiedGreen    = "verified_green"    // breach verify passed → advance as success
	TurnBreachClassOperatorDecision = "operator_decision" // steady progress, non-green → operator/fallback

	// ContextKeyEpisodeSummary stores the most recent codergen session's episode
	// summary (tool attempts + outcomes).
	ContextKeyEpisodeSummary = "episode_summary"

	// ContextKeyEpisodeSummaries stores the running list of prior episode
	// summaries encoded as a JSON array of strings.
	ContextKeyEpisodeSummaries = "episode_summaries"

	// Interview mode context keys. Overridable via questions_key/answers_key
	// node attributes in .dip files. These are the defaults when the attrs
	// are not specified.
	ContextKeyInterviewQuestions = "interview_questions"
	ContextKeyInterviewAnswers   = "interview_answers"

	// ContextKeyGateAttachments is the default context key holding a human
	// gate's named attachments JSON (#788). Overridable per node via the
	// attachments_key attr.
	ContextKeyGateAttachments = "gate_attachments"

	// ContextKeyGateStatus is the default context key holding a human gate's
	// structured status JSON object (#790). Overridable per node via the
	// status_key attr.
	ContextKeyGateStatus = "gate_status"

	// ContextKeyNodePrefix is the prefix for per-node scoped context keys.
	// After each node completes, ScopeToNode copies dirty keys into this namespace
	// so downstream nodes can read e.g. "node.MyAgent.last_response" without
	// colliding with the global "last_response" written by later nodes.
	ContextKeyNodePrefix = "node."
)

// Internal context keys used by the engine for bookkeeping.
const (
	InternalKeyArtifactDir = "_artifact_dir"
	// InternalKeyRunID is the active run's ID. Handlers that emit pipeline
	// events directly — bypassing Engine.emit, which stamps RunID itself —
	// read it from here so their events stay attributable when one event
	// handler serves concurrent runs.
	//
	// initRunState publishes it *after* loadCheckpointAndMerge, so a resumed
	// run carries the resumed ID rather than the freshly generated one. Any
	// future write must preserve that ordering.
	InternalKeyRunID = "_run_id"
	// internalKeyFreeformReply marks that the current node's reply came from
	// freeform input (mode: freeform, or an interview gate's zero-question
	// fallback, #721). Set per outcome by mergeOutcomeContext.
	internalKeyFreeformReply = "_freeform_reply"
)

// PipelineContext is a thread-safe key-value store shared across all pipeline
// nodes during execution. It has two namespaces: user-visible values and
// internal engine bookkeeping (retry counters, loop state).
//
// Per-node scoping: every key written via Set or Merge is recorded in a dirty
// set. After a node's handler completes, the engine calls ScopeToNode(nodeID)
// to copy those dirty keys into "node.<nodeID>.<key>" entries. The dirty set is
// then cleared, ready for the next node. Bare keys continue to be overwritten
// globally (last-writer-wins), preserving full backward compatibility.
type PipelineContext struct {
	mu       sync.RWMutex
	values   map[string]string
	internal map[string]string
	dirty    map[string]struct{}
	// shellUntrusted marks keys whose current value originated in a restored
	// checkpoint and must not expand into a tool_command until a live node
	// re-derives them (#714). A tool_command-safe key is trusted for shell
	// interpolation only because a human or the engine set it *during a run*;
	// after resume the value comes from a file, so the mark fails the shell
	// path closed while leaving prompt expansion and routing untouched. A
	// Set/Merge that CHANGES a key's value clears its mark — a live node
	// re-derived it; a write of the same value (e.g. a subgraph child echoing an
	// inherited value back on merge) leaves the mark in place.
	shellUntrusted map[string]struct{}
}

// NewPipelineContext creates an empty pipeline context.
func NewPipelineContext() *PipelineContext {
	return &PipelineContext{
		values:         make(map[string]string),
		internal:       make(map[string]string),
		dirty:          make(map[string]struct{}),
		shellUntrusted: make(map[string]struct{}),
	}
}

// Get retrieves a value from the user-visible context.
func (c *PipelineContext) Get(key string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.values[key]
	return v, ok
}

// Set stores a value in the user-visible context and marks the key as dirty
// so it will be included in the next ScopeToNode call.
func (c *PipelineContext) Set(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.values[key]; !ok || old != value {
		delete(c.shellUntrusted, key) // a changed value is a live re-derivation (#714)
	}
	c.values[key] = value
	c.dirty[key] = struct{}{}
}

// MarkShellUntrusted records that key's current value came from a restored
// checkpoint, so tool_command expansion of the key is rejected until a live
// Set/Merge re-derives it (#714). It does not affect prompt expansion or
// routing — only the shell path.
func (c *PipelineContext) MarkShellUntrusted(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shellUntrusted == nil {
		c.shellUntrusted = make(map[string]struct{})
	}
	c.shellUntrusted[key] = struct{}{}
}

// IsShellUntrusted reports whether key's value originated in a restored
// checkpoint and has not since been re-derived by a live node (#714).
func (c *PipelineContext) IsShellUntrusted(key string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.shellUntrusted[key]
	return ok
}

// ShellUntrustedKeys returns the keys currently marked shell-untrusted (#714).
// Used to hand a resumed parent's marks to a child engine via
// WithInitialShellUntrusted, since a child context is seeded from values only.
func (c *PipelineContext) ShellUntrustedKeys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	keys := make([]string, 0, len(c.shellUntrusted))
	for k := range c.shellUntrusted {
		keys = append(keys, k)
	}
	return keys
}

// CopyShellUntrustedTo propagates this context's shell-untrust marks onto dst
// (#714). A parallel branch context is built from the parent's value snapshot
// (NewPipelineContextFrom copies values only), so without this a
// checkpoint-restored safe value would lose its mark on the way into a branch.
// A key the branch later re-derives via a live Set clears its own mark.
func (c *PipelineContext) CopyShellUntrustedTo(dst *PipelineContext) {
	if dst == nil {
		return
	}
	c.mu.RLock()
	keys := make([]string, 0, len(c.shellUntrusted))
	for k := range c.shellUntrusted {
		keys = append(keys, k)
	}
	c.mu.RUnlock()
	for _, k := range keys {
		dst.MarkShellUntrusted(k)
	}
}

// Merge applies all key-value pairs from updates into the user-visible context
// and marks each key as dirty so it will be included in the next ScopeToNode call.
func (c *PipelineContext) Merge(updates map[string]string) {
	if updates == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range updates {
		if old, ok := c.values[k]; !ok || old != v {
			delete(c.shellUntrusted, k) // a changed value is a live re-derivation (#714)
		}
		c.values[k] = v
		c.dirty[k] = struct{}{}
	}
}

// MergeWithoutDirty applies updates to the user-visible context without
// marking keys as dirty. Used for externally-injected values (e.g. steering
// channel updates from a supervisor) that should be globally visible but not
// attributed to any node's scoped namespace.
func (c *PipelineContext) MergeWithoutDirty(updates map[string]string) {
	if updates == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range updates {
		if old, ok := c.values[k]; !ok || old != v {
			delete(c.shellUntrusted, k) // a changed value is a live re-derivation (#714)
		}
		c.values[k] = v
	}
}

// Snapshot returns a shallow copy of the user-visible context values.
func (c *PipelineContext) Snapshot() map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	snap := make(map[string]string, len(c.values))
	for k, v := range c.values {
		snap[k] = v
	}
	return snap
}

// GetInternal retrieves a value from the internal engine namespace.
func (c *PipelineContext) GetInternal(key string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.internal[key]
	return v, ok
}

// SetInternal stores a value in the internal engine namespace.
func (c *PipelineContext) SetInternal(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.internal[key] = value
}

// DiffFrom returns all keys in the current context whose values differ from
// the given baseline snapshot, including keys that exist in the context but
// not in baseline. Keys present in baseline but absent here are not reported
// (PipelineContext has no delete operation).
func (c *PipelineContext) DiffFrom(baseline map[string]string) map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	diff := make(map[string]string)
	for k, v := range c.values {
		if baseVal, exists := baseline[k]; !exists || baseVal != v {
			diff[k] = v
		}
	}
	return diff
}

// ScopeToNode copies all dirty (recently-written) keys into the per-node
// namespace "node.<nodeID>.<key>" and then clears the dirty set. This lets
// downstream nodes read a specific upstream node's output — for example
// "node.MyAgent.last_response" — without being affected by later writes to
// the bare "last_response" key. The bare keys are NOT removed; they retain
// their last-writer-wins global semantics for backward compatibility.
//
// Keys that already start with ContextKeyNodePrefix (e.g. "node.X.foo") are
// skipped — scoping them would create confusing doubly-nested keys like
// "node.<id>.node.X.foo". The engine passes the node's graph ID directly.
func (c *PipelineContext) ScopeToNode(nodeID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prefix := fmt.Sprintf("%s%s.", ContextKeyNodePrefix, nodeID)
	for k := range c.dirty {
		if strings.HasPrefix(k, ContextKeyNodePrefix) || unscopedContextKeys[k] {
			continue
		}
		c.values[prefix+k] = c.values[k]
	}
	c.dirty = make(map[string]struct{})
}

// unscopedContextKeys are running-aggregate keys that must NOT be aliased into
// the per-node namespace. They are global by nature and already bounded on their
// live key, so a per-node copy is meaningless AND (over many milestones)
// accumulates one bounded-but-large blob per node — the checkpoint bloat in #491
// (a 184 KB checkpoint dominated by per-node episode-summary copies). Nothing
// reads the scoped copies; the live key is the only consumer.
var unscopedContextKeys = map[string]bool{
	ContextKeyEpisodeSummaries: true,
	ContextKeyEpisodeSummary:   true,
}

// ClearDirty resets the dirty set without scoping any keys. Call this after
// all bootstrap writes (graph attrs, initial context, checkpoint restore) are
// done and before the main engine loop starts, so that baseline values are not
// copied into the first node's scoped namespace.
func (c *PipelineContext) ClearDirty() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dirty = make(map[string]struct{})
}

// GetScoped retrieves the value of key from the per-node namespace for nodeID.
// It is equivalent to Get("node.<nodeID>.<key>") but more readable at call
// sites. Returns ("", false) if the scoped key has not been written.
func (c *PipelineContext) GetScoped(nodeID, key string) (string, bool) {
	return c.Get(fmt.Sprintf("%s%s.%s", ContextKeyNodePrefix, nodeID, key))
}

// NewPipelineContextFrom creates a PipelineContext pre-populated with the
// given values. Used by the parallel handler to give each branch an isolated
// snapshot of the shared context.
//
// Preloaded values are written directly without marking them dirty, so the
// first ScopeToNode call after construction only scopes keys that were written
// after construction — not the entire baseline snapshot.
func NewPipelineContextFrom(values map[string]string) *PipelineContext {
	ctx := NewPipelineContext()
	for k, v := range values {
		ctx.values[k] = v
	}
	return ctx
}
