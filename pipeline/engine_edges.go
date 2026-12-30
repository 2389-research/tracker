// ABOUTME: Edge selection logic extracted from engine.go to reduce function complexity.
// ABOUTME: Implements priority-based edge routing: condition > label > suggested > weight > lexical > section-level else.
package pipeline

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// EdgePriorityOther marks a hop on a labeled human gate whose unmatched
// freeform reply was routed by the reserved `other` edge label (#721).
const EdgePriorityOther = "other"

// selectEdge picks the best outgoing edge using priority: condition > preferred label > suggested IDs > weight > lexical,
// and finally the graph's section-level `else ->` default (#649) when the node has no unconditional edge of its own.
// runID is stamped on every emitted decision/fallthrough event so activity.jsonl consumers can group every line by run.
func (e *Engine) selectEdge(runID string, edges []*Edge, pctx *PipelineContext) (*Edge, error) {
	ctxSnap := e.routingContextSnapshot(pctx)

	edge, conditionsTried, err := e.selectByCondition(runID, edges, pctx, ctxSnap)
	if edge != nil || err != nil {
		return edge, err
	}

	if edge, err, handled := e.selectByLabelOrFreeform(runID, edges, pctx, conditionsTried, ctxSnap); handled {
		return edge, err
	}

	if edge := e.selectBySuggested(runID, edges, pctx, ctxSnap); edge != nil {
		e.emitFallthroughIfNeeded(runID, edge, "suggested", conditionsTried, ctxSnap)
		return edge, nil
	}

	if edge := e.selectByElse(runID, edges, ctxSnap); edge != nil {
		e.emitFallthroughIfNeeded(runID, edge, EdgePriorityElse, conditionsTried, ctxSnap)
		return edge, nil
	}

	edge, weightPriority, err := e.selectByWeight(runID, edges, pctx, ctxSnap)
	if err == nil && edge != nil {
		e.emitFallthroughIfNeeded(runID, edge, weightPriority, conditionsTried, ctxSnap)
	}
	return edge, attachConditionsTried(err, conditionsTried)
}

// attachConditionsTried hands the missed guards to a noMatchingEdgesError so
// the failure cascade (#653) can report them on its conditional_fallthrough
// event. Any other error (or nil) passes through untouched.
func attachConditionsTried(err error, conditionsTried []ConditionEval) error {
	var nm *noMatchingEdgesError
	if errors.As(err, &nm) {
		nm.conditionsTried = conditionsTried
	}
	return err
}

// selectByElse routes to the section-level `else ->` default (Graph.ElseTarget)
// when every explicit selection step has failed. It mirrors dippin's
// simulate.resolveConditionalNext: the node must have at least one outgoing
// edge and no unconditional edge of its own (Graph.ElseRoute) — a node with an
// unconditional edge falls to selectByWeight instead, so ordering this before
// the weight step is safe. It is success-side only per dippin's contract
// (docs/edges.md § Section-level default): a "fail" outcome never routes via
// else and instead reaches the existing no-matching-edge halt, so a genuine
// failure can never be swallowed by the funnel default. The returned edge is
// synthesized in memory for this hop only (never added to the graph) and is
// tagged Attrs["synthesized"]="else" for any consumer that inspects it.
func (e *Engine) selectByElse(runID string, edges []*Edge, ctxSnap map[string]string) *Edge {
	if len(edges) == 0 || ctxSnap[ContextKeyOutcome] == string(OutcomeFail) {
		return nil
	}
	target, ok := e.graph.ElseRoute(edges[0].From)
	if !ok {
		return nil
	}
	edge := &Edge{From: edges[0].From, To: target, Attrs: map[string]string{"synthesized": "else"}}
	e.emitEdgeSelected(runID, edge, EdgePriorityElse, ctxSnap)
	return edge
}

// emitFallthroughIfNeeded fires EventConditionalFallthrough when conditionals
// were tried but an unconditional fallback edge was selected instead. Skip the
// event when the selected edge itself has a Condition (re-selection by label
// or weight on a conditional edge is not a fallthrough).
func (e *Engine) emitFallthroughIfNeeded(runID string, selected *Edge, priority string, conditionsTried []ConditionEval, ctxSnap map[string]string) {
	if len(conditionsTried) == 0 || selected == nil || selected.Condition != "" {
		return
	}
	e.emit(PipelineEvent{
		Type:      EventConditionalFallthrough,
		Timestamp: time.Now(),
		RunID:     runID,
		NodeID:    selected.From,
		Message:   fallthroughMessage(selected, priority, len(conditionsTried)),
		Decision: &DecisionDetail{
			EdgeFrom:        selected.From,
			EdgeTo:          selected.To,
			EdgePriority:    priority,
			ContextSnapshot: ctxSnap,
			ConditionsTried: conditionsTried,
		},
	})
}

// fallthroughMessage renders the human-readable line for a conditional
// fallthrough. The else route is named explicitly so the activity log reads
// "routed by the section-level else default" rather than "fell back to else edge";
// the failure-cascade route (#653) likewise names the fallback_target / on_failure.
func fallthroughMessage(selected *Edge, priority string, tried int) string {
	if priority == EdgePriorityElse {
		return fmt.Sprintf("conditional fallthrough on node %q: %d condition(s) evaluated false and no unconditional edge; routed by the section-level else default -> %q", selected.From, tried, selected.To)
	}
	if priority == EdgePriorityFallback {
		return fmt.Sprintf("conditional fallthrough on node %q: outcome is fail, %d condition(s) evaluated false and no unconditional edge; routed by the failure cascade (fallback_target / defaults.on_failure) -> %q", selected.From, tried, selected.To)
	}
	return fmt.Sprintf("conditional fallthrough on node %q: %d condition(s) evaluated false, fell back to %s edge -> %q", selected.From, tried, priority, selected.To)
}

// selectByCondition evaluates condition expressions on edges, returning the
// first match. Also returns the list of conditionals that evaluated false
// (in declaration order) so the caller can emit a fallthrough signal if
// routing ends up picking an unconditional fallback.
func (e *Engine) selectByCondition(runID string, edges []*Edge, pctx *PipelineContext, ctxSnap map[string]string) (*Edge, []ConditionEval, error) {
	params := ExtractParamsFromGraphAttrs(e.graph.Attrs)
	var triedFalse []ConditionEval
	for _, edge := range edges {
		if edge.Condition == "" {
			continue
		}
		match, err := e.evaluateEdgeCondition(runID, edge, pctx, params, ctxSnap)
		if err != nil {
			return nil, nil, err
		}
		if match {
			e.emitEdgeSelected(runID, edge, "condition", ctxSnap)
			return edge, nil, nil
		}
		triedFalse = append(triedFalse, ConditionEval{EdgeTo: edge.To, Condition: edge.Condition})
	}
	return nil, triedFalse, nil
}

// evaluateEdgeCondition expands and evaluates a single conditional edge,
// emits the decision event, and returns whether the condition matched.
func (e *Engine) evaluateEdgeCondition(runID string, edge *Edge, pctx *PipelineContext, params map[string]string, ctxSnap map[string]string) (bool, error) {
	expandedCondition, err := ExpandVariables(edge.Condition, pctx, params, e.graph.Attrs, false)
	if err != nil {
		return false, fmt.Errorf("expand condition on edge %s->%s: %w", edge.From, edge.To, err)
	}
	match, err := EvaluateCondition(expandedCondition, pctx)
	if err != nil {
		return false, fmt.Errorf("evaluate condition on edge %s->%s: %w", edge.From, edge.To, err)
	}
	e.emit(PipelineEvent{
		Type:      EventDecisionCondition,
		Timestamp: time.Now(),
		RunID:     runID,
		NodeID:    edge.From,
		Message:   fmt.Sprintf("condition %q on edge %s->%s evaluated to %v", edge.Condition, edge.From, edge.To, match),
		Decision: &DecisionDetail{
			EdgeFrom:        edge.From,
			EdgeTo:          edge.To,
			EdgeCondition:   edge.Condition,
			ConditionMatch:  match,
			ContextSnapshot: ctxSnap,
		},
	})
	return match, nil
}

// edgeRoutingKey returns the routing key for an edge: Choice when non-empty,
// Label when non-empty, otherwise To. Used so edges with an explicit choice:
// attribute route on the choice key, not the display label (DIP150).
func edgeRoutingKey(edge *Edge) string {
	if edge.Choice != "" {
		return edge.Choice
	}
	if edge.Label != "" {
		return edge.Label
	}
	return edge.To
}

// selectByLabel matches edges by the preferred label stored in context.
// When an edge has a Choice key, the preferred label is compared against
// Choice (the stable routing key) rather than Label (the display string).
func (e *Engine) selectByLabel(runID string, edges []*Edge, pctx *PipelineContext, ctxSnap map[string]string) *Edge {
	preferred, ok := pctx.Get(ContextKeyPreferredLabel)
	if !ok || preferred == "" {
		return nil
	}
	for _, edge := range edges {
		if edgeRoutingKey(edge) == preferred {
			e.emitEdgeSelected(runID, edge, "label", ctxSnap)
			return edge
		}
	}
	return nil
}

// selectByLabelOrFreeform tries normal preferred-label routing, then handles
// the #721 unmatched-freeform case on a labeled human gate. handled is true
// when routing was decided here (either an edge was selected or an error was
// returned).
func (e *Engine) selectByLabelOrFreeform(runID string, edges []*Edge, pctx *PipelineContext, conditionsTried []ConditionEval, ctxSnap map[string]string) (*Edge, error, bool) {
	if edge := e.selectByLabel(runID, edges, pctx, ctxSnap); edge != nil {
		e.emitFallthroughIfNeeded(runID, edge, "label", conditionsTried, ctxSnap)
		return edge, nil, true
	}
	if !e.isUnmatchedFreeformReply(edges, pctx) {
		return nil, nil, false
	}
	edge, err := e.selectUnmatchedFreeform(runID, edges, conditionsTried, ctxSnap)
	return edge, attachConditionsTried(err, conditionsTried), true
}

// isUnmatchedFreeformReply reports whether routing reached an unconditional
// fallback on a labeled freeform human gate after its reply matched no edge
// label. Only a successful freeform gate (including an interview gate that
// fell back to freeform input with zero questions) can be an unmatched
// freeform reply: other modes (choice, yes/no, structured interview) and
// failed/timed-out gates must follow normal routing and the failure cascade.
// The engine must route such a reply only to an explicit `other` edge (or fail
// the gate), never by lexical target order (#721).
func (e *Engine) isUnmatchedFreeformReply(edges []*Edge, pctx *PipelineContext) bool {
	if len(edges) == 0 {
		return false
	}
	node := e.graph.Nodes[edges[0].From]
	if node == nil || node.Handler != "wait.human" || !hasAnyLabeledEdge(edges) {
		return false
	}
	freeformReply, _ := pctx.GetInternal(internalKeyFreeformReply)
	if freeformReply != "true" && node.HumanConfig().Mode != "freeform" {
		return false
	}
	outcome, _ := pctx.Get(ContextKeyOutcome)
	return outcome == string(OutcomeSuccess)
}

// hasAnyLabeledEdge reports whether any outgoing edge carries a label or Choice
// routing key, marking the gate as a labeled gate.
func hasAnyLabeledEdge(edges []*Edge) bool {
	for _, edge := range edges {
		if edge.Label != "" || edge.Choice != "" {
			return true
		}
	}
	return false
}

// selectUnmatchedFreeform routes an unmatched freeform reply on a labeled
// gate to the edge labeled `other` when declared; otherwise it fails the gate
// with a clear error naming it. Both paths emit EventConditionalFallthrough
// for `tracker diagnose` (#721).
func (e *Engine) selectUnmatchedFreeform(runID string, edges []*Edge, conditionsTried []ConditionEval, ctxSnap map[string]string) (*Edge, error) {
	from := edges[0].From
	if edge := findOtherEdge(edges); edge != nil {
		e.emitEdgeSelected(runID, edge, EdgePriorityOther, ctxSnap)
		e.emit(PipelineEvent{
			Type:      EventConditionalFallthrough,
			Timestamp: time.Now(),
			RunID:     runID,
			NodeID:    from,
			Message:   fmt.Sprintf("conditional fallthrough on node %q: freeform reply matched no label; routed by edge labeled %q -> %q", from, "other", edge.To),
			Decision: &DecisionDetail{
				EdgeFrom:        from,
				EdgeTo:          edge.To,
				EdgePriority:    EdgePriorityOther,
				ContextSnapshot: ctxSnap,
				ConditionsTried: conditionsTried,
			},
		})
		return edge, nil
	}
	msg := fmt.Sprintf("human gate %q: freeform reply matched no label and no unconditional edge labeled %q was available", from, "other")
	e.emit(PipelineEvent{
		Type:      EventConditionalFallthrough,
		Timestamp: time.Now(),
		RunID:     runID,
		NodeID:    from,
		Message:   msg,
		Decision: &DecisionDetail{
			EdgeFrom:        from,
			EdgePriority:    EdgePriorityOther,
			ContextSnapshot: ctxSnap,
			ConditionsTried: conditionsTried,
		},
	})
	return nil, &noMatchingEdgesError{msg: msg, unmatchedFreeform: true}
}

// findOtherEdge returns the first unconditional outgoing edge labeled `other`
// (or whose Choice routing key is `other`), case-insensitively. Label wins
// over Choice. Conditional edges were already evaluated by selectByCondition,
// so a guarded `other` edge whose guard failed must not be selected here.
func findOtherEdge(edges []*Edge) *Edge {
	if edge := findOtherRoute(edges, func(e *Edge) string { return e.Label }); edge != nil {
		return edge
	}
	return findOtherRoute(edges, func(e *Edge) string { return e.Choice })
}

// findOtherRoute returns the first unconditional edge whose route key reads
// "other" (case-insensitive, trimmed).
func findOtherRoute(edges []*Edge, routeKey func(*Edge) string) *Edge {
	for _, edge := range edges {
		if edge.Condition == "" && strings.EqualFold(strings.TrimSpace(routeKey(edge)), "other") {
			return edge
		}
	}
	return nil
}

// mergeOutcomeContext merges the outcome's context updates into the run
// context and records the per-node freeform-fallback marker (#721) that edge
// selection reads. The marker is cleared on every outcome so a prior node's
// fallback cannot leak into the next node's routing.
func mergeOutcomeContext(pctx *PipelineContext, outcome *Outcome) {
	pctx.Merge(outcome.ContextUpdates)
	pctx.SetInternal(internalKeyFreeformReply, "")
	if outcome.FreeformReply {
		pctx.SetInternal(internalKeyFreeformReply, "true")
	}
}

// selectBySuggested matches edges by handler-suggested next node IDs.
func (e *Engine) selectBySuggested(runID string, edges []*Edge, pctx *PipelineContext, ctxSnap map[string]string) *Edge {
	suggested, ok := pctx.Get(ContextKeySuggestedNextNodes)
	if !ok || suggested == "" {
		return nil
	}
	for _, edge := range edges {
		for _, sid := range strings.Split(suggested, ",") {
			if strings.TrimSpace(sid) == edge.To {
				e.emitEdgeSelected(runID, edge, "suggested", ctxSnap)
				return edge
			}
		}
	}
	return nil
}

// selectByWeight picks the highest-weight unconditional edge, breaking ties
// lexically. Returns the selected edge plus the priority label used
// ("weight" or "lexical"); the caller needs the priority to keep the
// fallthrough event consistent with the edge-selected event.
func (e *Engine) selectByWeight(runID string, edges []*Edge, pctx *PipelineContext, ctxSnap map[string]string) (*Edge, string, error) {
	var unconditional []*Edge
	for _, edge := range edges {
		if edge.Condition == "" {
			unconditional = append(unconditional, edge)
		}
	}
	if len(unconditional) == 0 {
		return nil, "", e.noMatchingEdgesError(edges, pctx)
	}

	sort.SliceStable(unconditional, func(i, j int) bool {
		wi := edgeWeight(unconditional[i])
		wj := edgeWeight(unconditional[j])
		if wi != wj {
			return wi > wj
		}
		return unconditional[i].To < unconditional[j].To
	})

	priority := "weight"
	if len(unconditional) > 1 && edgeWeight(unconditional[0]) == edgeWeight(unconditional[1]) {
		priority = "lexical"
		e.emit(PipelineEvent{
			Type:      EventEdgeTiebreaker,
			Timestamp: time.Now(),
			RunID:     runID,
			NodeID:    unconditional[0].From,
			Message:   fmt.Sprintf("lexical tiebreaker used: %d unconditional edges from %q with equal weight; selected %q", len(unconditional), unconditional[0].From, unconditional[0].To),
		})
	}

	e.emitEdgeSelected(runID, unconditional[0], priority, ctxSnap)
	return unconditional[0], priority, nil
}

// noMatchingEdgesError is the typed halt for "every edge is conditional and
// none matched". It carries the missed guards so advanceToNextNode can run the
// failure cascade (#653) on a fail outcome before surfacing the halt.
type noMatchingEdgesError struct {
	msg             string
	conditionsTried []ConditionEval
	// unmatchedFreeform marks the #721 case: a labeled human gate's freeform
	// reply matched no edge label and no unconditional `other` edge exists.
	// selectEdgeFailed finalizes it as a terminal gate failure.
	unmatchedFreeform bool
}

func (e *noMatchingEdgesError) Error() string { return e.msg }

// noMatchingEdgesError builds a diagnostic error when all edges have false conditions.
func (e *Engine) noMatchingEdgesError(edges []*Edge, pctx *PipelineContext) error {
	var diag []string
	for _, edge := range edges {
		if edge.Condition != "" {
			outcomeVal, _ := pctx.Get(ContextKeyOutcome)
			diag = append(diag, fmt.Sprintf("  %s->%s condition=%q (outcome=%q)", edge.From, edge.To, edge.Condition, outcomeVal))
		}
	}
	return &noMatchingEdgesError{msg: fmt.Sprintf("no matching edges: all %d edges have conditions that evaluated to false:\n%s", len(edges), strings.Join(diag, "\n"))}
}

// emitEdgeSelected emits a decision_edge event recording which edge was selected and why.
// Override-marked edges always emit EdgePriorityOverride regardless of which selection
// path (label, condition, weight, etc.) actually picked them — external NDJSON consumers
// keying off edge_priority can identify the traversal as an override without watching
// the dedicated EventValidationOverridden event that rides alongside.
func (e *Engine) emitEdgeSelected(runID string, edge *Edge, priority string, ctxSnap map[string]string) {
	if edge.Override {
		priority = EdgePriorityOverride
	}
	e.emit(PipelineEvent{
		Type:      EventDecisionEdge,
		Timestamp: time.Now(),
		RunID:     runID,
		NodeID:    edge.From,
		Message:   fmt.Sprintf("edge selected %s->%s via %s", edge.From, edge.To, priority),
		Decision: &DecisionDetail{
			EdgeFrom:        edge.From,
			EdgeTo:          edge.To,
			EdgeCondition:   edge.Condition,
			EdgePriority:    priority,
			ContextSnapshot: ctxSnap,
		},
	})
}

// routingContextSnapshot returns a map of the key context values relevant to edge routing.
func (e *Engine) routingContextSnapshot(pctx *PipelineContext) map[string]string {
	snap := make(map[string]string)
	for _, key := range []string{ContextKeyOutcome, ContextKeyPreferredLabel, ContextKeyToolStdout, ContextKeyHumanResponse, ContextKeySuggestedNextNodes} {
		if val, ok := pctx.Get(key); ok && val != "" {
			snap[key] = val
		}
	}
	return snap
}

// edgeWeight parses the "weight" attribute as an integer, defaulting to 0.
func edgeWeight(e *Edge) int {
	if w, ok := e.Attrs["weight"]; ok {
		if n, err := strconv.Atoi(w); err == nil {
			return n
		}
	}
	return 0
}
