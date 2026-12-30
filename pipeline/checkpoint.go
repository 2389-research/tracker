// ABOUTME: Checkpoint serialization for pipeline execution resume support.
// ABOUTME: Tracks completed nodes, retry counts, and context state as JSON on disk.
package pipeline

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Checkpoint captures the execution state of a pipeline run for resume support.
type Checkpoint struct {
	RunID          string            `json:"run_id"`
	CurrentNode    string            `json:"current_node"`
	CompletedNodes []string          `json:"completed_nodes"`
	RetryCounts    map[string]int    `json:"retry_counts"`
	Context        map[string]string `json:"context"`
	Timestamp      time.Time         `json:"timestamp"`
	RestartCount   int               `json:"restart_count"`

	// RestartCounts records loop restarts keyed by the resolved restart target
	// (#603). Enforcement of the max_restarts ceiling is PER target, so a fix
	// loop on one milestone no longer drains the restart budget a later,
	// unrelated loop needs — the "restart counter is global" fragility called
	// out in CLAUDE.md / engine.md. RestartCount above is retained as the
	// run-wide aggregate for manifests/events/serialization. omitempty keeps
	// pre-#603 checkpoints byte-identical; a legacy checkpoint has a scalar
	// RestartCount but no RestartCounts, and its scalar cannot be attributed to
	// a target, so per-target budgets start fresh on resume (RestartCountFor
	// returns 0 for the nil map) — a conservative reset, never a false trip.
	RestartCounts map[string]int `json:"restart_counts,omitempty"`

	// RestartSignatures tracks the deterministic-failure signature of each
	// resolved restart target's most recent restart (#753): the signature that
	// triggered it and how many consecutive restarts carried it. K consecutive
	// identical signatures abort the run instead of spending max_restarts on a
	// deterministic failure. Reset alongside RestartCounts by
	// resetEnclosedRestartBudgets so a fresh enclosing iteration starts clean.
	// omitempty keeps pre-#753 checkpoints byte-identical.
	RestartSignatures map[string]RestartSignatureState `json:"restart_signatures,omitempty"`

	// LastFailure records the most recent node to finish with OutcomeFail and
	// its normalized failure signature (#753), so a loop restart routed by a
	// succeeding node (fix -> test) still sees the failure that motivated the
	// cycle, across a checkpoint/resume boundary too. Cleared when that node
	// next succeeds. omitempty keeps pre-#753 checkpoints byte-identical.
	LastFailure *FailureSignature `json:"last_failure,omitempty"`

	// EdgeSelections stores the selected outgoing edge target for each
	// completed node (nodeID -> selected edge To). Used on resume to
	// replay routing decisions instead of re-evaluating stale conditions.
	EdgeSelections map[string]string `json:"edge_selections,omitempty"`

	// GateStates is the single per-gate state record (#602) that replaced the
	// four pre-#602 scattered maps (node_outcomes / fallback_taken /
	// gate_recheck_pending / overridden_gates) whose order-dependent
	// combinations could represent contradictory gate states. One GateState per
	// node ID carries the gate's explicit lifecycle phase, its last terminal
	// outcome, and the one-shot fallback latch — so impossible flag
	// combinations (e.g. pending AND overridden) cannot be expressed and all
	// transitions run through the central methods below. A pre-#602 checkpoint
	// is folded into this map on load by migrateLegacyGateState (one-way), so
	// old checkpoints resume with identical routing. omitempty keeps a run that
	// touched no gate byte-identical to a pre-feature checkpoint.
	GateStates map[string]*GateState `json:"gate_states,omitempty"`

	// WIPRefs maps a failed/exhausted node ID to the recoverable git ref
	// (a tag tracker/wip/<runID>/<nodeID>) where its uncommitted work was
	// preserved before the engine routed away from it (#302). Additive;
	// omitempty keeps older checkpoints without the field loading cleanly.
	WIPRefs map[string]string `json:"wip_refs,omitempty"`

	// BundleIdentity is the content-addressed identity of the .dipx bundle
	// the run was started against ("sha256:<hex>"). Empty for runs started
	// from a plain .dip file. Used for strict resume verification.
	BundleIdentity string `json:"bundle_identity,omitempty"`

	// BackendResolved is what backend: auto resolved to for this run
	// ("native" or "claude-code"). A resume reuses it instead of probing
	// again; a dedicated field (not a context key) so resume compaction and
	// tool interpolation never touch it.
	BackendResolved string `json:"backend_resolved,omitempty"`

	// ValidationOverrides persists the override sticky list across resume and
	// bundle export. Appended at the flip-point in advanceToNextNode whenever
	// an override edge is traversed; never cleared by clearDownstream or
	// handleLoopRestart. omitempty for backwards compat with pre-v0.35
	// checkpoints (absent = "no overrides happened").
	ValidationOverrides []OverrideDetail `json:"validation_overrides,omitempty"`

	// MemoEntries maps a content-hash memo key to a stored SUCCESSFUL outcome
	// projection (#421). Deliberately NOT cleared by clearDownstream — replay
	// must survive loop restarts; a changed input yields a different key and
	// misses naturally. The map round-trips natively through JSON (no derived
	// set to rebuild, unlike completedSet). omitempty keeps pre-feature
	// checkpoints byte-identical (default-off acceptance criterion).
	MemoEntries map[string]MemoEntry `json:"memo_entries,omitempty"`

	// HaltedAt is the node at which the run dead-stopped (#651), recorded by
	// the terminal-halt paths just before they return. Resume consumes it
	// (see Engine.resumeEntryNode). Empty for a run that was cancelled,
	// paused, or is still in flight.
	HaltedAt string `json:"halted_at,omitempty"`

	// PausedGates is the authoritative record of the human gate(s) a
	// paused_gate run is waiting at; `tracker answer` validates against it.
	// Cleared when the paused node completes.
	PausedGates []PausedGate `json:"paused_gates,omitempty"`

	// PriorUsage is the run's cumulative usage at its last pause. A resume of
	// a gate-paused run seeds its budget from it, so the budget bounds the
	// whole run rather than each answer.
	PriorUsage *UsageSummary `json:"prior_usage,omitempty"`

	// completedSet provides O(1) lookup for IsCompleted. It is rebuilt from
	// CompletedNodes on deserialization and kept in sync by MarkCompleted.
	completedSet map[string]bool `json:"-"`
}

// MemoEntry is the JSON-tagged, serializable projection of a successful Outcome
// (which has no JSON tags) persisted in the checkpoint for memoization (#421).
// Status, ContextUpdates, and the routing hints (PreferredLabel,
// SuggestedNextNodes) are replayed — the hints are required so a memoized node
// that selected its next edge via them replays onto the SAME path the original
// execution took (#425 review). Other Outcome fields are accounting artifacts
// the replay path does not need.
type MemoEntry struct {
	Status             string            `json:"status"`
	ContextUpdates     map[string]string `json:"context_updates,omitempty"`
	PreferredLabel     string            `json:"preferred_label,omitempty"`
	SuggestedNextNodes []string          `json:"suggested_next_nodes,omitempty"`
}

// ensureSet lazily initializes the completed set from the slice.
func (cp *Checkpoint) ensureSet() {
	if cp.completedSet == nil {
		cp.completedSet = make(map[string]bool, len(cp.CompletedNodes))
		for _, id := range cp.CompletedNodes {
			cp.completedSet[id] = true
		}
	}
}

// IsCompleted returns true if the given node ID has been marked as completed.
func (cp *Checkpoint) IsCompleted(nodeID string) bool {
	cp.ensureSet()
	return cp.completedSet[nodeID]
}

// RetryCount returns the number of retries recorded for the given node.
// Returns 0 if the node has no retry history or if the map is nil.
func (cp *Checkpoint) RetryCount(nodeID string) int {
	if cp.RetryCounts == nil {
		return 0
	}
	return cp.RetryCounts[nodeID]
}

// IncrementRetry increments the retry counter for the given node by one.
func (cp *Checkpoint) IncrementRetry(nodeID string) {
	if cp.RetryCounts == nil {
		cp.RetryCounts = make(map[string]int)
	}
	cp.RetryCounts[nodeID]++
}

// RestartCountFor returns the number of loop restarts recorded for the given
// resolved restart target (#603). Returns 0 if the target has no restart
// history or the map is nil (including a legacy pre-#603 checkpoint, whose
// scalar RestartCount cannot be attributed to a target).
func (cp *Checkpoint) RestartCountFor(target string) int {
	if cp.RestartCounts == nil {
		return 0
	}
	return cp.RestartCounts[target]
}

// IncrementRestart records one loop restart of the given resolved target (#603).
// It bumps both the per-target counter (which governs the max_restarts ceiling)
// and the run-wide aggregate scalar (retained for manifests/events), and returns
// the new per-target count.
func (cp *Checkpoint) IncrementRestart(target string) int {
	if cp.RestartCounts == nil {
		cp.RestartCounts = make(map[string]int)
	}
	cp.RestartCounts[target]++
	cp.RestartCount++
	return cp.RestartCounts[target]
}

// ResetRestartCount zeroes the per-target restart counter for target and
// returns the count it had (#643). Called by the engine when the loop
// ENCLOSING target restarts — a new iteration of the outer loop starts the
// inner loop's budget fresh. The run-wide aggregate RestartCount is never
// reset; it stays the total-restarts figure for manifests/events. Deleting
// the key (rather than storing 0) keeps the checkpoint JSON minimal.
func (cp *Checkpoint) ResetRestartCount(target string) int {
	if cp.RestartCounts == nil {
		return 0
	}
	previous := cp.RestartCounts[target]
	delete(cp.RestartCounts, target)
	return previous
}

// MarkCompleted adds the given node ID to the completed nodes list.
// Duplicate IDs are ignored.
func (cp *Checkpoint) MarkCompleted(nodeID string) {
	cp.ensureSet()
	if cp.completedSet[nodeID] {
		return
	}
	cp.completedSet[nodeID] = true
	cp.CompletedNodes = append(cp.CompletedNodes, nodeID)
}

// SetEdgeSelection records the selected outgoing edge for a completed node.
func (cp *Checkpoint) SetEdgeSelection(nodeID, edgeTo string) {
	if cp.EdgeSelections == nil {
		cp.EdgeSelections = make(map[string]string)
	}
	cp.EdgeSelections[nodeID] = edgeTo
}

// RecordWIPRef records the recoverable git ref where a failed/exhausted node's
// uncommitted work was preserved (#302).
func (cp *Checkpoint) RecordWIPRef(nodeID, ref string) {
	if cp.WIPRefs == nil {
		cp.WIPRefs = make(map[string]string)
	}
	cp.WIPRefs[nodeID] = ref
}

// GetEdgeSelection returns the stored edge selection for a node, if any.
func (cp *Checkpoint) GetEdgeSelection(nodeID string) (string, bool) {
	if cp.EdgeSelections == nil {
		return "", false
	}
	v, ok := cp.EdgeSelections[nodeID]
	return v, ok
}

// ClearCompleted removes a node from the completed set so it will re-execute.
// It also drops the node's stored edge selection: a revisited node produces a
// fresh routing decision, and a stale prior-pass selection must not be replayed
// on resume (#536 — e.g. an override edge silently reverting to the pass-1 target).
func (cp *Checkpoint) ClearCompleted(nodeID string) {
	cp.ensureSet()
	if !cp.completedSet[nodeID] {
		return
	}
	delete(cp.completedSet, nodeID)
	delete(cp.EdgeSelections, nodeID) // #536: stale edge must not survive a revisit
	for i, id := range cp.CompletedNodes {
		if id == nodeID {
			cp.CompletedNodes = append(cp.CompletedNodes[:i], cp.CompletedNodes[i+1:]...)
			break
		}
	}
}

// PutMemo records a successful outcome under the given content-hash key (#421).
// ContextUpdates is deep-copied so a later pctx mutation cannot retroactively
// corrupt the stored record.
func (cp *Checkpoint) PutMemo(key string, o *Outcome) {
	if cp.MemoEntries == nil {
		cp.MemoEntries = make(map[string]MemoEntry)
	}
	cu := make(map[string]string, len(o.ContextUpdates))
	for k, v := range o.ContextUpdates {
		cu[k] = v
	}
	var snn []string
	if len(o.SuggestedNextNodes) > 0 {
		snn = append(snn, o.SuggestedNextNodes...)
	}
	cp.MemoEntries[key] = MemoEntry{
		Status:             string(o.Status),
		ContextUpdates:     cu,
		PreferredLabel:     o.PreferredLabel,
		SuggestedNextNodes: snn,
	}
}

// GetMemo returns the stored outcome projection for a key, if any (#421).
func (cp *Checkpoint) GetMemo(key string) (MemoEntry, bool) {
	if cp.MemoEntries == nil {
		return MemoEntry{}, false
	}
	e, ok := cp.MemoEntries[key]
	return e, ok
}

// SaveCheckpoint writes the checkpoint to disk as JSON, creating directories as needed.
func SaveCheckpoint(cp *Checkpoint, path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create checkpoint directory: %w", err)
	}

	data, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal checkpoint: %w", err)
	}

	// Write atomically: a crash *during* a plain WriteFile could truncate the
	// one file whose job is crash recovery, leaving LoadCheckpoint unable to
	// resume. Write a temp file, fsync it, then rename over the target — the
	// rename is atomic on POSIX same-directory, so a reader always sees either
	// the old-complete or new-complete checkpoint, never a partial one.
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("write checkpoint: %w", err)
	}
	return nil
}

// writeFileAtomic writes data to a sibling temp file, then renames it over path.
// The rename is atomic on POSIX same-directory, so a reader (and a resume after a
// crash) always sees either the old-complete or new-complete file, never a
// partial one. This targets the stated threat — a *process* crash (OOM, SIGKILL,
// deploy) during a write — for which the surviving kernel page cache makes the
// rename sufficient; it deliberately does not fsync (power-loss durability is a
// non-goal here and the added latency is not worth it). Cleans up on error.
//
// The temp write is O_NOFOLLOW + symlink-refusing (#559): the checkpoint sits in
// the tool-reachable workdir, so a subprocess could pre-plant a symlink at
// <path>.tmp to redirect the runtime's own write to an outside target. (The
// final os.Rename over path replaces a symlink at path itself rather than
// following it, so only the temp needs guarding.) snapshotNoFollow is 0 on
// platforms lacking O_NOFOLLOW, matching the activity-log mirror's degradation.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := refuseIfSymlink(tmp); err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|snapshotNoFollow, perm)
	if err != nil {
		return err
	}
	_ = f.Chmod(perm) // O_CREATE perm is subject to umask; force-tighten (#529 pattern)
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// LoadCheckpoint reads a checkpoint from a JSON file on disk.
func LoadCheckpoint(path string) (*Checkpoint, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read checkpoint: %w", err)
	}
	return decodeCheckpoint(data)
}

// LoadCheckpointBounded reads a checkpoint from a path a tool node can write,
// such as the artifact-dir snapshot. Unlike LoadCheckpoint it cannot be made to
// hang or exhaust memory: the open is non-blocking and refuses a symlink
// (unix), the opened file must be a regular file (a FIFO or device is refused),
// and a file larger than maxBytes is refused before it is read.
func LoadCheckpointBounded(path string, maxBytes int64) (*Checkpoint, error) {
	data, err := readRegularBounded(path, maxBytes)
	if err != nil {
		return nil, err
	}
	return decodeCheckpoint(data)
}

// readRegularBounded returns the contents of path when it is a regular file of
// at most maxBytes. The type and size checks run on the opened file, so a swap
// between a check and the open cannot slip past them.
func readRegularBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|snapshotNoFollow|untrustedReadNonBlock, 0)
	if err != nil {
		return nil, fmt.Errorf("read checkpoint: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("read checkpoint: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("read checkpoint %s: not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read checkpoint: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("read checkpoint %s: larger than %d bytes", path, maxBytes)
	}
	return data, nil
}

// decodeCheckpoint parses checkpoint JSON, folding pre-#602 gate maps.
func decodeCheckpoint(data []byte) (*Checkpoint, error) {
	var cp Checkpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, fmt.Errorf("unmarshal checkpoint: %w", err)
	}
	// One-way migration (#602): fold a pre-#602 checkpoint's four scattered gate
	// maps into the unified GateStates record so old checkpoints resume with
	// identical routing. A new-format checkpoint has no legacy keys, so this is a
	// no-op there.
	var legacy legacyGateMaps
	if err := json.Unmarshal(data, &legacy); err != nil {
		return nil, fmt.Errorf("unmarshal legacy gate maps: %w", err)
	}
	cp.migrateLegacyGateState(legacy)
	return &cp, nil
}
