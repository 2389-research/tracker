// ABOUTME: Tests for gate status blocks (#790) — ctx parsing (order, scalars,
// ABOUTME: malformed), bounds, prompt rendering above attachments, and gate_opened.
package handlers

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/2389-research/tracker/pipeline"
)

// ctxWithStatus returns a PipelineContext holding raw at gate_status.
func ctxWithStatus(raw string) *pipeline.PipelineContext {
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyGateStatus, raw)
	return pctx
}

func TestGateStatus_ObjectOrderPreserved(t *testing.T) {
	g := freeformGate(nil)
	pctx := ctxWithStatus(`{"zebra": 1, "alpha": "ok", "mid": true}`)

	got := gateStatus(g.Nodes["gate"], pctx)
	want := []pipeline.GateStatusToken{
		{Key: "zebra", Value: "1"},
		{Key: "alpha", Value: "ok"},
		{Key: "mid", Value: "true"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gateStatus = %+v, want %+v (document order)", got, want)
	}
}

func TestGateStatus_MalformedOrAbsentYieldsNone(t *testing.T) {
	g := freeformGate(nil)
	node := g.Nodes["gate"]

	for name, pctx := range map[string]*pipeline.PipelineContext{
		"absent":        pipeline.NewPipelineContext(),
		"empty":         ctxWithStatus(""),
		"blank":         ctxWithStatus("   \n"),
		"not json":      ctxWithStatus("[[[not json"),
		"array":         ctxWithStatus(`["not","an","object"]`),
		"scalar":        ctxWithStatus(`42`),
		"empty object":  ctxWithStatus("{}"),
		"missing brace": ctxWithStatus(`{"a": 1`),
		"trailing data": ctxWithStatus(`{"a": 1} trailing`),
		"nil context":   nil,
	} {
		if got := gateStatus(node, pctx); got != nil {
			t.Errorf("%s: gateStatus = %+v, want nil", name, got)
		}
	}

	// The rendered prompt is byte-identical to the authored one.
	prompt := "Review the documents"
	for name, pctx := range map[string]*pipeline.PipelineContext{
		"absent":          pipeline.NewPipelineContext(),
		"empty object":    ctxWithStatus("{}"),
		"malformed":       ctxWithStatus(`{"a":`),
		"only non-scalar": ctxWithStatus(`{"obj": {"x": 1}}`),
	} {
		if got := withGateStatusPrompt(node, pctx, prompt); got != prompt {
			t.Errorf("%s: prompt changed: %q, want byte-identical %q", name, got, prompt)
		}
	}
}

func TestGateStatus_NonStringScalarsStringifiedNonScalarsSkipped(t *testing.T) {
	g := freeformGate(nil)
	raw := `{"n": 5, "f": 1.5, "neg": -2, "exp": 1e3, "b": true, "s": "ok", ` +
		`"obj": {"nested": 1}, "arr": [1, 2], "nil": null}`

	got := gateStatus(g.Nodes["gate"], ctxWithStatus(raw))
	want := []pipeline.GateStatusToken{
		{Key: "n", Value: "5"},
		{Key: "f", Value: "1.5"},
		{Key: "neg", Value: "-2"},
		{Key: "exp", Value: "1e3"},
		{Key: "b", Value: "true"},
		{Key: "s", Value: "ok"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gateStatus = %+v, want %+v (non-scalars skipped, scalars stringified)", got, want)
	}
}

func TestGateStatus_Bounds(t *testing.T) {
	g := freeformGate(nil)
	node := g.Nodes["gate"]

	// Key sanitize: trimmed, control runes (incl. newline + Unicode separators)
	// dropped, and capped at maxStatusKeyBytes on a rune boundary.
	longKey := strings.Repeat("k", maxStatusKeyBytes+10)
	raw := `{"  a\n\r\tb\u2028\u2029\u0085c  ": "v", "` + longKey + `": "v"}`
	got := gateStatus(node, ctxWithStatus(raw))
	if len(got) != 2 {
		t.Fatalf("gateStatus = %+v, want 2 tokens", got)
	}
	if got[0].Key != "abc" {
		t.Errorf("sanitized key = %q, want abc", got[0].Key)
	}
	if len(got[1].Key) != maxStatusKeyBytes {
		t.Errorf("long key len = %d, want %d", len(got[1].Key), maxStatusKeyBytes)
	}

	// Value truncation on a rune boundary.
	longValue := strings.Repeat("é", maxStatusValueBytes)
	got = gateStatus(node, ctxWithStatus(`{"k": "`+longValue+`"}`))
	if len(got) != 1 || len(got[0].Value) > maxStatusValueBytes {
		t.Fatalf("value len = %d, want <= %d", len(got[0].Value), maxStatusValueBytes)
	}
	if !utf8.ValidString(got[0].Value) {
		t.Errorf("truncated value is not valid UTF-8: %q", got[0].Value)
	}

	// Value control runes are dropped so a value cannot inject a prompt line.
	got = gateStatus(node, ctxWithStatus(`{"k": "line1\nline2\r\t"}`))
	if len(got) != 1 || got[0].Value != "line1line2" {
		t.Errorf("sanitized value = %+v, want line1line2", got)
	}

	// Empty key after sanitizing is skipped; other keys survive.
	got = gateStatus(node, ctxWithStatus(`{" \n ": "v", "keep": "yes"}`))
	if len(got) != 1 || got[0].Key != "keep" {
		t.Errorf("blank-key skip = %+v, want only keep", got)
	}

	// Token count is capped at GateMaxStatusTokens; the first tokens win.
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i < pipeline.GateMaxStatusTokens+10; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"k`)
		b.WriteByte(byte('a' + i%26))
		b.WriteString(`": 1`)
	}
	b.WriteString("}")
	got = gateStatus(node, ctxWithStatus(b.String()))
	if len(got) != pipeline.GateMaxStatusTokens {
		t.Errorf("token count = %d, want cap %d", len(got), pipeline.GateMaxStatusTokens)
	}
}

func TestGateStatus_PromptLinePresentAboveBodyAndAttachments(t *testing.T) {
	g := freeformGate(map[string]string{"prompt": "Please review the plan."})
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyGateStatus, `{"milestones": 5, "coverage_gaps": 0, "status": "ok"}`)
	pctx.Set(pipeline.ContextKeyGateAttachments, `[{"name":"plan.md","content":"# Plan body"}]`)

	got := withGateStatusPrompt(g.Nodes["gate"], pctx,
		appendGateAttachmentsPrompt(g.Nodes["gate"], pctx, "Review the documents\n\nPlease review the plan."))

	wantPrefix := "milestones: 5 · coverage_gaps: 0 · status: ok\n\n"
	if !strings.HasPrefix(got, wantPrefix) {
		t.Errorf("prompt does not start with the status line:\n%q", got)
	}
	statusIdx := strings.Index(got, wantPrefix)
	bodyIdx := strings.Index(got, "Please review the plan.")
	attIdx := strings.Index(got, "===== plan.md =====")
	if statusIdx < 0 || bodyIdx < 0 || attIdx < 0 {
		t.Fatalf("prompt missing a section:\n%s", got)
	}
	if !(statusIdx < bodyIdx && bodyIdx < attIdx) {
		t.Errorf("order wrong: status=%d body=%d attachments=%d", statusIdx, bodyIdx, attIdx)
	}
}

func TestGateStatus_StatusKeyAttrOverridesDefault(t *testing.T) {
	g := freeformGate(map[string]string{"status_key": "custom_status"})
	pctx := pipeline.NewPipelineContext()
	pctx.Set("custom_status", `{"branches_passed": 2, "branches_total": 3}`)
	pctx.Set(pipeline.ContextKeyGateStatus, `{"should": "not be read"}`)

	got := gateStatus(g.Nodes["gate"], pctx)
	want := []pipeline.GateStatusToken{
		{Key: "branches_passed", Value: "2"},
		{Key: "branches_total", Value: "3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gateStatus = %+v, want %+v from the custom status_key", got, want)
	}
}

// TestHumanGate_StatusReachesInterviewerAndGateEvent is the end-to-end check:
// the responder sees the compact status line above the prompt, and gate_opened
// carries the structured status tokens.
func TestHumanGate_StatusReachesInterviewerAndGateEvent(t *testing.T) {
	g := freeformGate(nil)
	pctx := ctxWithStatus(`{"milestones": 5, "coverage_gaps": 0, "status": "ok"}`)

	iv := &gatePromptRecorder{}
	emitter, got := collectGateEvents()
	h := NewHumanHandler(iv, g, WithHumanPipelineEmitter(emitter))

	if _, err := h.Execute(context.Background(), g.Nodes["gate"], pctx); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	wantPrompt := "milestones: 5 · coverage_gaps: 0 · status: ok\n\nReview the documents"
	if iv.prompt != wantPrompt {
		t.Errorf("interviewer prompt =\n%q\nwant\n%q", iv.prompt, wantPrompt)
	}

	opened := gateEventsOfType(*got, pipeline.EventGateOpened)
	if len(opened) != 1 || opened[0].Gate == nil {
		t.Fatalf("got %d gate_opened events, want 1 with a payload", len(opened))
	}
	wantStatus := []pipeline.GateStatusToken{
		{Key: "milestones", Value: "5"},
		{Key: "coverage_gaps", Value: "0"},
		{Key: "status", Value: "ok"},
	}
	if !reflect.DeepEqual(opened[0].Gate.Status, wantStatus) {
		t.Errorf("gate_opened Status = %+v, want %+v", opened[0].Gate.Status, wantStatus)
	}
}

// TestInterviewFallbackShowsStatusLine: an interview gate's zero-questions
// freeform fallback also leads with the status line, above its attachments.
func TestInterviewFallbackShowsStatusLine(t *testing.T) {
	rec := &recordingFreeformInterviewer{}
	h := NewHumanHandler(rec, freeformGate(nil))
	node := &pipeline.Node{ID: "gate", Shape: "hexagon", Label: "Review", Attrs: map[string]string{
		"mode":   "interview",
		"prompt": "Answer the interview.",
	}}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyGateStatus, `{"status": "ok"}`)
	pctx.Set(pipeline.ContextKeyGateAttachments, `[{"name":"spec.md","content":"# Spec body"}]`)
	if _, err := h.executeInterviewFallback(context.Background(), node, pctx, "", "interview_answers"); err != nil {
		t.Fatalf("executeInterviewFallback: %v", err)
	}
	if !strings.HasPrefix(rec.freeformPromptReceived, "status: ok\n\n") {
		t.Errorf("fallback prompt %q missing leading status line", rec.freeformPromptReceived)
	}
	if strings.Index(rec.freeformPromptReceived, "status: ok") > strings.Index(rec.freeformPromptReceived, "===== spec.md =====") {
		t.Errorf("status line must precede the attachment section:\n%s", rec.freeformPromptReceived)
	}
}
