// ABOUTME: writable_paths_mode (#648) — the two jail enforcement modes and the
// ABOUTME: exact-match validator shared by the dippin adapter and validateGraph.
package pipeline

import (
	"fmt"
	"sort"
	"strings"
)

// AttrWritablePathsMode is the agent-node attribute selecting the jail's
// enforcement mode (#648). Delivered from a .dip file via the agent `params:`
// passthrough until dippin grows a typed field.
const AttrWritablePathsMode = "writable_paths_mode"

const (
	// WritablePathsModeRequire is the default: every refuse-to-start gate
	// (bad globs / working_dir, non-native backend, Landlock unavailable)
	// refuses the node. Byte-identical to the pre-#648 behaviour (#272, #642).
	WritablePathsModeRequire = "require"
	// WritablePathsModePrefer degrades ONLY a host-capability refusal (Landlock
	// ABI < 3, non-Linux) to an UNJAILED run with a recorded jail_degraded
	// event. Authoring errors (malformed globs, bad working_dir) and backend
	// refusals (claude-code / acp / unknown) still refuse. A prefer node is
	// never sandboxed on a host without Landlock — see the #648 spec §3.
	WritablePathsModePrefer = "prefer"
)

// ValidateWritablePathsMode reports whether raw is exactly one of the two
// legal modes. Fail-closed on purpose: no trimming, no case-folding — "Prefer",
// "prefer " and "" (present-but-empty) are all rejected, so a typo can never
// silently select a mode the author did not write. Callers wrap the error with
// the node ID.
func ValidateWritablePathsMode(raw string) error {
	switch raw {
	case WritablePathsModeRequire, WritablePathsModePrefer:
		return nil
	}
	return fmt.Errorf("invalid %s %q: must be exactly %q or %q", AttrWritablePathsMode, raw, WritablePathsModeRequire, WritablePathsModePrefer)
}

// validateWritablePathsModeAttr rejects a writable_paths_mode (#648) that is
// not exactly one of the two modes. The key arrives from the typed IR field
// (dippin-lang#307) or the legacy Params spill; either way this is the
// load-time fail-closed point: a typo ("Prefer", "prefer ") can never reach
// the jail as a not-require value. addIRNodes prefixes the error with
// `node <id>:`.
func validateWritablePathsModeAttr(attrs map[string]string) error {
	for _, key := range writablePathsModeKeys(attrs) {
		if err := ValidateWritablePathsMode(attrs[key]); err != nil {
			return fmt.Errorf("%w (attr %q)", err, key)
		}
	}
	return nil
}

// validateWritablePathsMode is the tracker-owned graph check for #648: any
// node carrying the attr — or a parallel node carrying a per-branch
// `branch.<n>.writable_paths_mode` override (the parallel handler copies
// branch.<n>.* onto the target's attrs, so a bogus value there would reach
// the jail as a not-"prefer" string and silently mean require) — with a
// value other than the two constants fails validation, naming the node and
// the key. Runs on every graph source (dip, DOT, programmatic) — it is not
// covered by dippin's own validation, so it is not gated on DippinValidated.
// A branch that carries no override inherits the target node's mode.
func validateWritablePathsMode(g *Graph, ve *ValidationError) {
	for _, node := range g.Nodes {
		for _, key := range writablePathsModeKeys(node.Attrs) {
			if err := ValidateWritablePathsMode(node.Attrs[key]); err != nil {
				ve.add(fmt.Sprintf("node %q has %v (attr %q)", node.ID, err, key))
			}
		}
	}
}

// writablePathsModeKeys returns, sorted, every attr key that selects a jail
// mode: the bare `writable_paths_mode` and any `branch.<n>.writable_paths_mode`.
func writablePathsModeKeys(attrs map[string]string) []string {
	var keys []string
	for k := range attrs {
		if isWritablePathsModeKey(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// isWritablePathsModeKey matches `writable_paths_mode` and
// `branch.<digits>.writable_paths_mode`.
func isWritablePathsModeKey(k string) bool {
	if k == AttrWritablePathsMode {
		return true
	}
	_, attr, ok := ParseBranchAttrKey(k)
	return ok && attr == AttrWritablePathsMode
}

// ParseBranchAttrKey parses a "branch.N.attrName" key into (N, attrName,
// true), or (0, "", false) for any other key. N must be a bare non-negative
// decimal index (digits only — no sign, no whitespace), so the same key is
// recognised by the parallel handler's per-branch override grouping and by
// the #648 mode validator; a key one side parsed and the other did not would
// let an override slip past validation.
func ParseBranchAttrKey(key string) (int, string, bool) {
	rest, ok := strings.CutPrefix(key, "branch.")
	if !ok {
		return 0, "", false
	}
	idxStr, attr, ok := strings.Cut(rest, ".")
	if !ok || idxStr == "" || attr == "" {
		return 0, "", false
	}
	idx := 0
	for _, c := range idxStr {
		if c < '0' || c > '9' {
			return 0, "", false
		}
		idx = idx*10 + int(c-'0')
	}
	return idx, attr, true
}

// writablePathsMode resolves the node's mode for AgentConfig (#648):
// absent/empty normalizes to require. A present-but-invalid value is a load
// error (adapter + validateGraph), so by the time a handler reads this it is
// one of the two constants; the raw value is carried through untouched (no
// trimming / case-folding — see ValidateWritablePathsMode).
func (n *Node) writablePathsMode() string {
	if raw := n.Attrs[AttrWritablePathsMode]; raw != "" {
		return raw
	}
	return WritablePathsModeRequire
}
