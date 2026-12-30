// ABOUTME: Author override for the deterministic restart fail-fast (#767):
// ABOUTME: `deterministic_restart_limit: off|<n>`, graph default with node override.
package pipeline

import (
	"fmt"
	"strconv"
)

// AttrDeterministicRestartLimit is the #767 attribute that overrides the
// deterministic restart fail-fast K (#753): "off" disables the fail-fast and a
// positive integer sets K. Unset keeps the K=2 default.
const AttrDeterministicRestartLimit = "deterministic_restart_limit"

// DeterministicRestartOff is the deterministic_restart_limit value that
// disables the fail-fast.
const DeterministicRestartOff = "off"

// DeterministicRestartLimitConfig is a parsed deterministic_restart_limit
// value (#767). Off=true disables the fail-fast, so a loop that legitimately
// repeats an identical failure keeps its full max_restarts budget. Otherwise
// Limit (always > 0) is K: the number of consecutive identical-signature
// restarts allowed before the next identical failure aborts.
type DeterministicRestartLimitConfig struct {
	Off   bool
	Limit int
}

// ParseDeterministicRestartLimit parses one deterministic_restart_limit value.
// Fail-closed on purpose: the accepted forms are exactly "off" or a canonical
// positive decimal integer — no trimming, sign, leading zero, or other
// spelling — so a typo can never silently select K=2 or another limit.
func ParseDeterministicRestartLimit(raw string) (DeterministicRestartLimitConfig, error) {
	if raw == DeterministicRestartOff {
		return DeterministicRestartLimitConfig{Off: true}, nil
	}
	n, err := strconv.ParseUint(raw, 10, 31)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != raw {
		return DeterministicRestartLimitConfig{}, fmt.Errorf(
			"invalid %s %q: must be %q or a positive integer", AttrDeterministicRestartLimit, raw, DeterministicRestartOff)
	}
	return DeterministicRestartLimitConfig{Limit: int(n)}, nil
}

// DeterministicRestartLimit resolves this node's #767 fail-fast override. ok is
// false when the node does not set the attr. A present-but-invalid value is an
// error (fail-closed): load-time validation rejects it before any run, and the
// engine fails the run rather than falling back to the default.
func (n *Node) DeterministicRestartLimit() (cfg DeterministicRestartLimitConfig, ok bool, err error) {
	raw, ok := n.Attrs[AttrDeterministicRestartLimit]
	if !ok {
		return DeterministicRestartLimitConfig{}, false, nil
	}
	cfg, err = ParseDeterministicRestartLimit(raw)
	if err != nil {
		return DeterministicRestartLimitConfig{}, true, fmt.Errorf("node %q: %w", n.ID, err)
	}
	return cfg, true, nil
}

// restartLimitFor resolves the #767 fail-fast setting governing a restart of
// restartTarget triggered by routingNode. Precedence: the restart target node
// (the loop header the per-target tracker is keyed by), then the routing node
// (the back-edge source — a .dip `params:` block exists only on agent /
// parallel / fan-in nodes, so a tool loop header's override is authored on the
// node that loops back), then the graph-level attr, then the #753 default K=2.
//
// Every configured tier is validated before precedence is applied (#775): a
// valid higher-precedence value must not hide an unparseable lower-precedence
// one, which would leave an invalid configuration running to max_restarts.
func (e *Engine) restartLimitFor(restartTarget, routingNode string) (DeterministicRestartLimitConfig, error) {
	if err := e.validateConfiguredRestartLimits(restartTarget, routingNode); err != nil {
		return DeterministicRestartLimitConfig{}, err
	}
	for _, id := range []string{restartTarget, routingNode} {
		cfg, ok, err := e.nodeRestartLimit(id)
		if err != nil {
			return DeterministicRestartLimitConfig{}, err
		}
		if ok {
			return cfg, nil
		}
	}
	return e.graphRestartLimit()
}

// validateConfiguredRestartLimits reports the first configured-and-invalid
// deterministic_restart_limit value across every tier that can supply one: the
// graph attr, the restart-target node and the routing node (#775). Nodes that
// do not set the attr are skipped, and a node named in both roles is checked
// once. The error is the same fail-closed error a caller that reaches
// resolution would see.
func (e *Engine) validateConfiguredRestartLimits(restartTarget, routingNode string) error {
	if _, err := e.graphRestartLimit(); err != nil {
		return err
	}
	seen := make(map[string]bool, 2)
	for _, id := range []string{restartTarget, routingNode} {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, _, err := e.nodeRestartLimit(id); err != nil {
			return err
		}
	}
	return nil
}

// nodeRestartLimit returns nodeID's #767 override; ok is false when the node
// does not exist or does not set the attr.
func (e *Engine) nodeRestartLimit(nodeID string) (DeterministicRestartLimitConfig, bool, error) {
	node, exists := e.graph.Nodes[nodeID]
	if !exists {
		return DeterministicRestartLimitConfig{}, false, nil
	}
	return node.DeterministicRestartLimit()
}

// graphRestartLimit resolves the #767 graph-level default, or the #753 K=2
// default when the attr is unset.
func (e *Engine) graphRestartLimit() (DeterministicRestartLimitConfig, error) {
	raw, ok := e.graph.Attrs[AttrDeterministicRestartLimit]
	if !ok {
		return DeterministicRestartLimitConfig{Limit: deterministicRestartLimit}, nil
	}
	cfg, err := ParseDeterministicRestartLimit(raw)
	if err != nil {
		return DeterministicRestartLimitConfig{}, fmt.Errorf("graph: %w", err)
	}
	return cfg, nil
}

// validateDeterministicRestartLimit is the tracker-owned fail-closed check for
// #767: the graph-level attr and every node's attr must parse. Runs for every
// graph source (dippin, DOT, programmatic) — dippin does not validate this
// params key, so it is not gated on DippinValidated.
func validateDeterministicRestartLimit(g *Graph, ve *ValidationError) {
	if err := validateDeterministicRestartLimitAttr(g.Attrs); err != nil {
		ve.add(fmt.Sprintf("graph has %v", err))
	}
	for _, node := range g.Nodes {
		if err := validateDeterministicRestartLimitAttr(node.Attrs); err != nil {
			ve.add(fmt.Sprintf("node %q has %v", node.ID, err))
		}
	}
}

// validateDeterministicRestartLimitAttr rejects a present-but-invalid #767
// attr value. The key arrives via a node `params:` block until dippin-lang
// has a typed field; the dippin adapter calls this at load time (addIRNodes
// prefixes the error with `node <id>:`), and validateGraph calls it for the
// graph-level attr and every node.
func validateDeterministicRestartLimitAttr(attrs map[string]string) error {
	if raw, ok := attrs[AttrDeterministicRestartLimit]; ok {
		if _, err := ParseDeterministicRestartLimit(raw); err != nil {
			return err
		}
	}
	return nil
}
