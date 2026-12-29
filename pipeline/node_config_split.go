// ABOUTME: Comma-list attribute helpers shared by the typed node-config accessors.
package pipeline

import "strings"

// splitCommaNoEmpty splits s on commas, trims whitespace from each entry, and
// drops empty entries. Mirrors dippin's parser/parse_nodes.go splitCommaNoEmpty
// so the round-trip from .dip → IR → adapter → AgentNodeConfig produces identical
// slices regardless of which path was taken.
func splitCommaNoEmpty(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
