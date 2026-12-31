// ABOUTME: Guard for the ApprovePlan human gate — it must surface the actual
// ABOUTME: milestone plan + review documents as named gate attachments so the
// ABOUTME: operator can review them without a duplicated prompt blob.
package pipeline

import (
	"strings"
	"testing"
)

// The ApprovePlan gate historically showed only the static label "Review the
// milestone plan. Approve, adjust, or reject." with no plan content, so an
// operator had nothing to review and could only rubber-stamp `approve`.
// Decompose/ReadSpec/SpecLint/the spec-forge loop write the documents under
// .ai/decisions/; ShowPlan emits them as named gate attachments (#788/#789)
// into ctx.gate_attachments, and ApprovePlan reads that key (the default
// attachments_key), so the handler appends each as a `===== <name> =====`
// section.

// TestBuildProductShowPlanSurfacesPlanFiles pins that ShowPlan reads every plan
// and review document the operator needs and declares the writes contract the
// ApprovePlan gate reads.
func TestBuildProductShowPlanSurfacesPlanFiles(t *testing.T) {
	g := loadBuildProduct(t)
	cmd := toolCmd(t, "ShowPlan")
	for _, want := range []string{
		".ai/decisions/milestones.md",
		".ai/decisions/requirement-coverage.md",
		".ai/decisions/spec-ambiguities.md",
		".ai/decisions/behavioral-contracts.md",
		".ai/decisions/spec-quality.md",
		".ai/decisions/spec-forge-log.md",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("ShowPlan command does not surface %s — the operator can't review it at the ApprovePlan gate", want)
		}
	}
	n := g.Nodes["ShowPlan"]
	if !strings.Contains(n.Attrs["writes"], "gate_attachments") {
		t.Error("ShowPlan does not declare `writes: gate_attachments` — its JSON output never lands in the key the ApprovePlan gate reads")
	}
}

// TestBuildProductApprovePlanSurfacesPlan pins that the ApprovePlan gate reads
// the attachments key and no longer interpolates a concatenated artifact blob
// into its prompt, so the review modal shows named sections and nothing is
// duplicated.
func TestBuildProductApprovePlanSurfacesPlan(t *testing.T) {
	g := loadBuildProduct(t)
	n := g.Nodes["ApprovePlan"]
	p := nodePrompt(t, g, "ApprovePlan")
	if strings.Contains(p, "${ctx.tool_stdout}") {
		t.Error("ApprovePlan prompt still interpolates ${ctx.tool_stdout} — the documents are appended as named attachments, so this duplicates the dump")
	}
	if !strings.Contains(n.Attrs["reads"], "gate_attachments") {
		t.Error("ApprovePlan does not declare `reads: gate_attachments` — the attachments contract is invisible to the graph")
	}
	for _, want := range []string{"approve", "adjust", "reject", "COVERAGE_GAPS", "auto-hardened"} {
		if !strings.Contains(p, want) {
			t.Errorf("ApprovePlan prompt lost review guidance %q — only the artifact dump interpolation should go", want)
		}
	}
}

// TestBuildProductApprovePlanRoutedThroughShowPlan pins the wiring: Decompose's
// success path goes through ShowPlan (which populates the plan into context)
// before reaching ApprovePlan, and the three approve/adjust/reject routes off
// ApprovePlan are preserved.
func TestBuildProductApprovePlanRoutedThroughShowPlan(t *testing.T) {
	g := loadBuildProduct(t)

	if !hasEdgeWithCondition(g, "Decompose", "ShowPlan", "ctx.outcome = success") {
		t.Error("Decompose success no longer routes through ShowPlan — the plan files are never read into context for the ApprovePlan gate")
	}
	if !hasEdgeTo(g, "ShowPlan", "ApprovePlan") {
		t.Error("ShowPlan must route to ApprovePlan so the read plan is shown for review")
	}
	labels := map[string]bool{}
	for _, e := range g.OutgoingEdges("ApprovePlan") {
		if e.Label != "" {
			labels[e.Label] = true
		}
	}
	for _, lbl := range []string{"approve", "adjust", "reject"} {
		if !labels[lbl] {
			t.Errorf("ApprovePlan lost its %q labeled edge", lbl)
		}
	}
}
