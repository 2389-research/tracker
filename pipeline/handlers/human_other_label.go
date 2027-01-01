// ABOUTME: Reserved `other` edge-label predicate shared by the human gate handler
// ABOUTME: and its gate event/options builders (#801).
package handlers

import "strings"

// isReservedOtherLabel reports whether label is the reserved `other` route
// (#801). The engine routes an unmatched freeform reply to an edge labeled
// `other` (findOtherEdge), so it must not also appear as a selectable option:
// interactive gates already present one freeform "other" action, and picking a
// literal `other` would bypass the freeform text box. Compare the same way
// findOtherEdge does (case-insensitive, trimmed).
func isReservedOtherLabel(label string) bool {
	return strings.EqualFold(strings.TrimSpace(label), "other")
}
