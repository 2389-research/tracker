// ABOUTME: Root-facing DOT source parsing moved into package pipeline (#450).
// ABOUTME: parseDOTSource used to live in the root tracker façade (tracker_source.go).
package pipeline

import (
	"fmt"

	"github.com/2389-research/tracker/internal/diag"
)

// ParseDOTSource parses a DOT-format pipeline source. It logs the DOT
// deprecation warning through the diagnostic sink before delegating to ParseDOT.
func ParseDOTSource(source string) (*Graph, error) {
	diag.Warnf("WARNING: DOT format is deprecated. Migrate pipelines to .dip format.")
	graph, err := ParseDOT(source)
	if err != nil {
		return nil, fmt.Errorf("parse DOT: %w", err)
	}
	return graph, nil
}
