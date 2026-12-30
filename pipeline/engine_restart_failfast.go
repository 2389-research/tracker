// ABOUTME: Deterministic restart fail-fast (#753): tracks each restart target's
// ABOUTME: failure signature and aborts when K consecutive restarts repeat it.
package pipeline

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

// deterministicRestartLimit is the default K in #753: the number of
// consecutive loop restarts allowed to repeat the same failure signature. The
// next identical restart aborts the run instead of spending the rest of
// max_restarts. K=2 lets a loop that needs two identical fix rounds still
// converge on its third attempt while stopping a genuinely deterministic
// failure after ~2 restarts. Authors can override it per workflow or node via
// deterministic_restart_limit (#767, see restart_limit.go).
const deterministicRestartLimit = 2

// maxFailureSignatureLen bounds the normalized failure detail stored in the
// checkpoint and named in the terminal error (in runes).
const maxFailureSignatureLen = 200

// DeterministicRestartError is the typed terminal failure (#753) returned when
// a loop restart would repeat the same failure signature the resolved limit K
// consecutive times (#767). Hosts can detect it with errors.As; Error() is the
// operator-facing reason.
type DeterministicRestartError struct {
	Target    string
	Signature string
	Repeated  int
}

// Error renders the typed reason: "deterministic failure: <signature> repeated K times".
func (e *DeterministicRestartError) Error() string {
	return fmt.Sprintf("deterministic failure: %s repeated %d times", e.Signature, e.Repeated)
}

// FailureSignature identifies a failing node and the normalized detail of its
// failure (#753). Signature includes the node ID ("<nodeID>: <detail>").
type FailureSignature struct {
	NodeID    string `json:"node_id,omitempty"`
	Signature string `json:"signature,omitempty"`
}

// RestartSignatureState is one restart target's consecutive-identical-restart
// tracker (#753): the signature of its most recent restart's failure and how
// many consecutive restarts carried it.
type RestartSignatureState struct {
	Signature string `json:"signature,omitempty"`
	Count     int    `json:"count,omitempty"`
}

// RestartSignatureFor returns target's consecutive-identical-restart tracker.
// The zero value means the target has no recorded failure signature.
func (cp *Checkpoint) RestartSignatureFor(target string) RestartSignatureState {
	if cp.RestartSignatures == nil {
		return RestartSignatureState{}
	}
	return cp.RestartSignatures[target]
}

// SetRestartSignature records target's failure signature tracker. An empty
// signature clears the entry instead.
func (cp *Checkpoint) SetRestartSignature(target string, state RestartSignatureState) {
	if state.Signature == "" {
		cp.ClearRestartSignature(target)
		return
	}
	if cp.RestartSignatures == nil {
		cp.RestartSignatures = make(map[string]RestartSignatureState)
	}
	cp.RestartSignatures[target] = state
}

// ClearRestartSignature removes target's failure signature tracker and reports
// whether one was stored.
func (cp *Checkpoint) ClearRestartSignature(target string) bool {
	if cp.RestartSignatures == nil {
		return false
	}
	if _, ok := cp.RestartSignatures[target]; !ok {
		return false
	}
	delete(cp.RestartSignatures, target)
	return true
}

// GetLastFailure returns the most recent failing node's signature record.
func (cp *Checkpoint) GetLastFailure() (FailureSignature, bool) {
	if cp.LastFailure == nil || cp.LastFailure.Signature == "" {
		return FailureSignature{}, false
	}
	return *cp.LastFailure, true
}

// SetLastFailure records nodeID as the most recent failing node. An empty
// signature clears nodeID's record instead.
func (cp *Checkpoint) SetLastFailure(nodeID, signature string) {
	if signature == "" {
		cp.ClearLastFailure(nodeID)
		return
	}
	cp.LastFailure = &FailureSignature{NodeID: nodeID, Signature: signature}
}

// ClearLastFailure drops the record only when it belongs to nodeID: a later
// node's failure stays put, while nodeID's own success supersedes its failure.
func (cp *Checkpoint) ClearLastFailure(nodeID string) {
	if cp.LastFailure != nil && cp.LastFailure.NodeID == nodeID {
		cp.LastFailure = nil
	}
}

// recordRestartFailure updates the most-recent-failure mirror after a node
// finishes (#753). Only OutcomeFail with an observable failure detail is
// recorded; a node's own success supersedes its failure.
func (e *Engine) recordRestartFailure(s *runState, nodeID string, outcome *Outcome) {
	switch outcome.Status {
	case OutcomeFail:
		if sig := failureOutcomeSignature(nodeID, outcome); sig != "" {
			s.cp.SetLastFailure(nodeID, sig)
		} else {
			s.cp.ClearLastFailure(nodeID)
		}
	case OutcomeSuccess:
		s.cp.ClearLastFailure(nodeID)
	}
}

// failureOutcomeSignature derives a bounded normalized signature for a failed
// outcome: "<nodeID>: <detail>", preferring the handler's FailureReason and
// falling back to the node's own tool output context updates. Returns "" when
// the outcome carries no failure detail at all — an opaque failure cannot be
// judged deterministic, so it keeps the legacy max_restarts budget.
func failureOutcomeSignature(nodeID string, outcome *Outcome) string {
	detail := outcome.FailureReason
	if detail == "" {
		detail = outcome.ContextUpdates[ContextKeyToolStderr]
	}
	if detail == "" {
		detail = outcome.ContextUpdates[ContextKeyToolStdout]
	}
	detail = normalizeFailureSignature(detail)
	if detail == "" {
		return ""
	}
	return nodeID + ": " + detail
}

// normalizeFailureSignature collapses runs of whitespace to single spaces and
// bounds the display to maxFailureSignatureLen runes, keeping the TAIL: the
// last line carries the most specific detail (exitFailureReason already keeps
// the last lines). A bounded detail also carries a short fingerprint of the
// COMPLETE normalized text, so two long failures that differ only outside the
// kept tail can never collapse into one signature.
func normalizeFailureSignature(raw string) string {
	joined := strings.Join(strings.Fields(raw), " ")
	if joined == "" {
		return ""
	}
	runes := []rune(joined)
	if len(runes) <= maxFailureSignatureLen {
		return joined
	}
	sum := sha256.Sum256([]byte(joined))
	return "…" + string(runes[len(runes)-maxFailureSignatureLen:]) + fmt.Sprintf(" #%x", sum[:6])
}

// restartFailureSignature resolves the signature of the failure that caused
// this restart: the routing node's own failure when it failed, otherwise the
// recorded most recent failure if it was the restart target itself.
func (e *Engine) restartFailureSignature(s *runState, restartTarget, routingNode string) string {
	if s.lastOutcome.Status == OutcomeFail {
		if sig := failureOutcomeSignature(routingNode, &s.lastOutcome); sig != "" {
			return sig
		}
	}
	if lf, ok := s.cp.GetLastFailure(); ok && lf.NodeID == restartTarget {
		return lf.Signature
	}
	return ""
}

// trackRestartFailureSignature computes the failure signature that motivated
// this restart and advances the target's consecutive tracker (#753).
//
// The routing node (the node whose edge selected the restart target) is
// usually the failing node itself (check -> a). In a fix loop
// (test -> fix -> test) the routing node succeeded, so the signature falls
// back to the recorded most recent failure when that failure WAS the restart
// target. A restart with no failure signature — a success-driven progress
// restart such as MarkMilestoneDone -> PickNextMilestone — clears the tracker
// instead, so progress loops never trip the fail-fast.
//
// Returns a non-nil *DeterministicRestartError when the same signature has
// already driven the resolved deterministic_restart_limit (#767, default
// deterministicRestartLimit) consecutive restarts; the caller aborts without
// counting another restart. A limit of `off` disables the fail-fast (the
// tracker is cleared); an invalid configured value is returned as an error
// (fail-closed) rather than silently falling back to the default.
func (e *Engine) trackRestartFailureSignature(s *runState, restartTarget, routingNode string) error {
	limit, err := e.restartLimitFor(restartTarget, routingNode)
	if err != nil {
		return err
	}
	sig := e.restartFailureSignature(s, restartTarget, routingNode)
	if sig == "" || limit.Off {
		s.cp.ClearRestartSignature(restartTarget)
		return nil
	}
	prev := s.cp.RestartSignatureFor(restartTarget)
	if prev.Signature == sig && prev.Count >= limit.Limit {
		return &DeterministicRestartError{Target: restartTarget, Signature: sig, Repeated: prev.Count}
	}
	count := 1
	if prev.Signature == sig {
		count = prev.Count + 1
	}
	s.cp.SetRestartSignature(restartTarget, RestartSignatureState{Signature: sig, Count: count})
	return nil
}

// handleLoopRestart processes a loop-back to an already-completed node.
// Returns (nextNodeID, shouldContinue, result, error).
func (e *Engine) handleLoopRestart(s *runState, nextTo string, traceEntry *TraceEntry) (string, bool, *EngineResult, error) {
	maxRestarts := e.maxRestartsAllowed()

	// Resolve the restart target BEFORE the budget check so the max_restarts
	// ceiling is enforced PER target (#603): a fix loop on one milestone must
	// not drain the restart budget a later, unrelated loop needs.
	restartTarget := nextTo
	if rt, ok := e.graph.Attrs["restart_target"]; ok && rt != "" {
		if _, exists := e.graph.Nodes[rt]; exists {
			restartTarget = rt
		}
	}

	if s.cp.RestartCountFor(restartTarget) >= maxRestarts {
		e.emitFailed(s, fmt.Sprintf("max restarts (%d) exceeded", maxRestarts), nil)
		e.saveCheckpoint(s.cp, s.pctx, s.runID)
		s.trace.EndTime = time.Now()
		return "", false, s.result(OutcomeFail), fmt.Errorf("max restarts (%d) exceeded", maxRestarts)
	}

	// Deterministic fail-fast (#753, overridable per #767): abort before
	// spending the rest of the budget when this restart repeats the same
	// failure signature K times.
	if derr := e.trackRestartFailureSignature(s, restartTarget, traceEntry.NodeID); derr != nil {
		return e.abortDeterministicRestart(s, traceEntry, derr)
	}

	// targetRestarts is this loop's own attempt count (the meaningful "N/max"
	// for the diagnostics below); s.cp.RestartCount stays the run-wide aggregate.
	targetRestarts := s.cp.IncrementRestart(restartTarget)

	e.emit(PipelineEvent{
		Type:      EventLoopRestart,
		Timestamp: time.Now(),
		RunID:     s.runID,
		NodeID:    restartTarget,
		Message:   fmt.Sprintf("loop detected, restarting from %q (restart %d/%d)", restartTarget, targetRestarts, maxRestarts),
	})

	// A restart of this header begins a new iteration of its loop: every
	// restart target nested inside it gets a fresh budget (#643).
	e.resetEnclosedRestartBudgets(s, restartTarget, maxRestarts)

	clearedNodes := append([]string{restartTarget}, downstreamNodes(e.graph, restartTarget)...)

	e.emit(PipelineEvent{
		Type:      EventDecisionRestart,
		Timestamp: time.Now(),
		RunID:     s.runID,
		NodeID:    restartTarget,
		Message:   fmt.Sprintf("restart %d: clearing %d nodes from %q", targetRestarts, len(clearedNodes), restartTarget),
		Decision: &DecisionDetail{
			RestartCount:    targetRestarts,
			ClearedNodes:    clearedNodes,
			ContextSnapshot: e.routingContextSnapshot(s.pctx),
		},
	})

	e.clearDownstream(restartTarget, s.cp)
	e.clearDownstreamRetryCounts(restartTarget, s.cp)

	s.cp.CurrentNode = restartTarget
	e.saveCheckpoint(s.cp, s.pctx, s.runID)
	return restartTarget, true, nil, nil
}

// abortDeterministicRestart is handleLoopRestart's #753 terminal tail: it takes
// the same never-lose-work and halt-persistence steps as terminalFailureHalt
// (#762). Without them the checkpoint left the routing node completed with an
// empty HaltedAt, so `tracker -r` skipped the failed node instead of
// re-entering it. Preserves uncommitted WIP, hard-escalates an unrecoverable
// preserve failure (#423), emits the failure, records the halt (which also
// persists the checkpoint) and returns the OutcomeFail result with runErr as
// the run error — the typed *DeterministicRestartError on a fail-fast abort, or
// the fail-closed invalid-limit error (#767).
func (e *Engine) abortDeterministicRestart(s *runState, traceEntry *TraceEntry, runErr error) (string, bool, *EngineResult, error) {
	nodeID := traceEntry.NodeID
	preserveErr := e.commitWIPBeforeRouting(s, nodeID, traceEntry)
	// advanceToNextNode already appended this node's trace entry, so mirror
	// the recorded ref onto it (same as handleNodeError, #302).
	if traceEntry.WIPRef != "" && len(s.trace.Entries) > 0 {
		s.trace.Entries[len(s.trace.Entries)-1].WIPRef = traceEntry.WIPRef
	}
	workPreserveFailed := e.escalateWorkPreserve(s, nodeID, preserveErr)
	e.emitFailed(s, runErr.Error(), runErr)
	e.recordHalt(s, nodeID) // #651: resume re-enters the failed routing node
	s.trace.EndTime = time.Now()
	res := s.result(OutcomeFail)
	res.WorkPreserveFailed = workPreserveFailed
	return "", false, res, runErr
}
