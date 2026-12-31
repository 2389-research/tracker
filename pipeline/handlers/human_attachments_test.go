// ABOUTME: Tests for gate attachments (#788) — ctx parsing (array + map shapes),
// ABOUTME: bounds/truncation, prompt rendering, and the gate_opened payload.
package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/2389-research/tracker/pipeline"
)

// freeformGate builds a one-node freeform gate graph.
func freeformGate(attrs map[string]string) *pipeline.Graph {
	if attrs == nil {
		attrs = map[string]string{}
	}
	attrs["mode"] = "freeform"
	g := pipeline.NewGraph("attachments")
	g.AddNode(&pipeline.Node{ID: "gate", Shape: "hexagon", Label: "Review the documents", Attrs: attrs})
	return g
}

// ctxWithAttachments returns a PipelineContext holding raw at gate_attachments.
func ctxWithAttachments(raw string) *pipeline.PipelineContext {
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyGateAttachments, raw)
	return pctx
}

func TestGateAttachments_ArrayFormParsesInOrder(t *testing.T) {
	g := freeformGate(nil)
	pctx := ctxWithAttachments(`[
		{"name": "spec.md", "content": "# Spec\nhello"},
		{"name": "diff.patch", "content": "--- a\n+++ b"}
	]`)

	got := gateAttachments(g.Nodes["gate"], pctx)
	want := []pipeline.GateAttachment{
		{Name: "spec.md", Content: "# Spec\nhello"},
		{Name: "diff.patch", Content: "--- a\n+++ b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gateAttachments = %+v, want %+v", got, want)
	}
}

func TestGateAttachments_ObjectMapFormPreservesInputOrder(t *testing.T) {
	g := freeformGate(nil)
	pctx := ctxWithAttachments(`{"zebra.txt": "last alphabetically", "alpha.txt": "first alphabetically", "mid.txt": "middle"}`)

	got := gateAttachments(g.Nodes["gate"], pctx)
	want := []pipeline.GateAttachment{
		{Name: "zebra.txt", Content: "last alphabetically"},
		{Name: "alpha.txt", Content: "first alphabetically"},
		{Name: "mid.txt", Content: "middle"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gateAttachments = %+v, want %+v (input order)", got, want)
	}
}

func TestGateAttachments_MalformedEntriesSkipped(t *testing.T) {
	g := freeformGate(nil)
	// Array: a good entry, a non-object, a missing-name object, a numeric
	// content, and another good entry. Only the two good ones survive.
	pctx := ctxWithAttachments(`[
		{"name": "keep1.txt", "content": "one"},
		"not an object",
		{"content": "no name"},
		{"name": "badcontent.txt", "content": 42},
		{"name": "   ", "content": "blank name"},
		{"name": "keep2.txt", "content": "two"}
	]`)

	got := gateAttachments(g.Nodes["gate"], pctx)
	want := []pipeline.GateAttachment{
		{Name: "keep1.txt", Content: "one"},
		{Name: "keep2.txt", Content: "two"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gateAttachments = %+v, want %+v", got, want)
	}

	// Object map: a non-string value is skipped without losing its neighbours.
	got = gateAttachments(g.Nodes["gate"], ctxWithAttachments(`{"a.txt": "A", "b.txt": 7, "c.txt": "C"}`))
	want = []pipeline.GateAttachment{
		{Name: "a.txt", Content: "A"},
		{Name: "c.txt", Content: "C"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("map form: gateAttachments = %+v, want %+v", got, want)
	}
}

func TestGateAttachments_AbsentOrEmptyKeyLeavesEverythingUnchanged(t *testing.T) {
	g := freeformGate(nil)
	node := g.Nodes["gate"]

	for name, pctx := range map[string]*pipeline.PipelineContext{
		"absent":         pipeline.NewPipelineContext(),
		"empty":          ctxWithAttachments(""),
		"blank":          ctxWithAttachments("   \n"),
		"not json":       ctxWithAttachments("[[[not json"),
		"empty array":    ctxWithAttachments("[]"),
		"empty object":   ctxWithAttachments("{}"),
		"only malformed": ctxWithAttachments(`[{"content": "no name"}]`),
		"nil context":    nil,
	} {
		if got := gateAttachments(node, pctx); got != nil {
			t.Errorf("%s: gateAttachments = %+v, want nil", name, got)
		}
	}

	// The rendered prompt is byte-identical to the authored one.
	prompt := "Review the documents"
	for name, pctx := range map[string]*pipeline.PipelineContext{
		"absent": pipeline.NewPipelineContext(),
		"empty":  ctxWithAttachments("[]"),
	} {
		if got := appendGateAttachmentsPrompt(node, pctx, prompt); got != prompt {
			t.Errorf("%s: prompt changed: %q, want byte-identical %q", name, got, prompt)
		}
	}
}

func TestHumanGate_AttachmentsKeyAttrOverridesDefault(t *testing.T) {
	g := freeformGate(map[string]string{"attachments_key": "custom_docs"})
	pctx := pipeline.NewPipelineContext()
	pctx.Set("custom_docs", `[{"name": "custom.txt", "content": "from the custom key"}]`)

	got := gateAttachments(g.Nodes["gate"], pctx)
	if len(got) != 1 || got[0].Name != "custom.txt" {
		t.Fatalf("gateAttachments = %+v, want the custom_docs attachment", got)
	}
	if strings.Contains(appendGateAttachmentsPrompt(g.Nodes["gate"], pctx, "P"), "gate_attachments") {
		t.Fatal("default key must not be consulted when attachments_key is set")
	}
}

func TestGateAttachments_PromptRendersNamedSectionsInOrder(t *testing.T) {
	g := freeformGate(nil)
	pctx := ctxWithAttachments(`[
		{"name": "spec.md", "content": "# Spec\nbuild it"},
		{"name": "diff.patch", "content": "--- a\n+++ b"}
	]`)

	got := appendGateAttachmentsPrompt(g.Nodes["gate"], pctx, "Review the documents")
	want := "Review the documents" +
		"\n\n===== spec.md =====\n# Spec\nbuild it" +
		"\n\n===== diff.patch =====\n--- a\n+++ b"
	if got != want {
		t.Fatalf("rendered prompt =\n%q\nwant\n%q", got, want)
	}
}

// gatePromptRecorder captures the prompt handed to the interviewer
// so a test can assert what the responder actually sees.
type gatePromptRecorder struct{ prompt string }

func (r *gatePromptRecorder) Ask(prompt string, _ []string, _ string) (string, error) {
	r.prompt = prompt
	return "approve", nil
}

func (r *gatePromptRecorder) AskFreeform(prompt string) (string, error) {
	r.prompt = prompt
	return "approve", nil
}

// TestHumanGate_AttachmentsReachInterviewerAndGateEvent is the end-to-end
// check: the responder sees the sections and gate_opened carries the names.
func TestHumanGate_AttachmentsReachInterviewerAndGateEvent(t *testing.T) {
	g := freeformGate(nil)
	pctx := ctxWithAttachments(`[{"name": "plan.md", "content": "step 1\nstep 2"}]`)

	iv := &gatePromptRecorder{}
	emitter, got := collectGateEvents()
	h := NewHumanHandler(iv, g, WithHumanPipelineEmitter(emitter))

	if _, err := h.Execute(context.Background(), g.Nodes["gate"], pctx); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	wantPrompt := "Review the documents\n\n===== plan.md =====\nstep 1\nstep 2"
	if iv.prompt != wantPrompt {
		t.Errorf("interviewer prompt =\n%q\nwant\n%q", iv.prompt, wantPrompt)
	}

	opened := gateEventsOfType(*got, pipeline.EventGateOpened)
	if len(opened) != 1 || opened[0].Gate == nil {
		t.Fatalf("got %d gate_opened events, want 1 with a payload", len(opened))
	}
	wantAtts := []pipeline.GateAttachment{{Name: "plan.md", Content: "step 1\nstep 2"}}
	if !reflect.DeepEqual(opened[0].Gate.Attachments, wantAtts) {
		t.Errorf("gate_opened Attachments = %+v, want %+v", opened[0].Gate.Attachments, wantAtts)
	}
}

func TestGateAttachments_PerAttachmentCapTruncatesAndFlags(t *testing.T) {
	g := freeformGate(nil)
	big := strings.Repeat("x", pipeline.GateMaxAttachmentBytes+1000)
	raw, err := json.Marshal(map[string]string{"big.txt": big})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(string(raw)))
	if len(got) != 1 {
		t.Fatalf("gateAttachments = %d entries, want 1", len(got))
	}
	if !got[0].Truncated {
		t.Error("Truncated = false, want true for over-cap content")
	}
	if len(got[0].Content) != pipeline.GateMaxAttachmentBytes {
		t.Errorf("Content length = %d, want %d", len(got[0].Content), pipeline.GateMaxAttachmentBytes)
	}
	if got[0].Name != "big.txt" {
		t.Errorf("Name = %q, want big.txt", got[0].Name)
	}
}

func TestGateAttachments_TotalCapAppliesAcrossAttachments(t *testing.T) {
	g := freeformGate(nil)
	// Five 250 KiB attachments: 4 fit under 1 MiB (1000 KiB), the fifth gets
	// the remaining 24 KiB and is flagged — it is never dropped.
	chunk := strings.Repeat("y", 250*1024)
	var entries []string
	for i := 0; i < 5; i++ {
		entries = append(entries, fmt.Sprintf(`{"name":"doc%d.txt","content":%q}`, i, chunk))
	}
	raw := "[" + strings.Join(entries, ",") + "]"

	got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(raw))
	if len(got) != 5 {
		t.Fatalf("gateAttachments = %d entries, want all 5 kept", len(got))
	}
	total := 0
	for _, att := range got {
		total += len(att.Content)
	}
	if total > pipeline.GateMaxAttachmentsTotalBytes {
		t.Errorf("total content = %d bytes, exceeds cap %d", total, pipeline.GateMaxAttachmentsTotalBytes)
	}
	if total != pipeline.GateMaxAttachmentsTotalBytes {
		t.Errorf("total content = %d bytes, want the cap fully used (%d)", total, pipeline.GateMaxAttachmentsTotalBytes)
	}
	for i := 0; i < 4; i++ {
		if got[i].Truncated {
			t.Errorf("doc%d Truncated = true, want false (fits in the budget)", i)
		}
	}
	if !got[4].Truncated || len(got[4].Content) != pipeline.GateMaxAttachmentsTotalBytes-4*(250*1024) {
		t.Errorf("doc4 = %d bytes truncated=%v, want the remaining budget flagged truncated", len(got[4].Content), got[4].Truncated)
	}
}

func TestGateAttachments_NameIsTrimmedSanitizedAndBounded(t *testing.T) {
	g := freeformGate(nil)
	longName := strings.Repeat("n", maxAttachmentNameBytes+50)
	rawBytes, err := json.Marshal([]map[string]string{{"name": "  gate\nname\x00  ", "content": "x"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	raw := string(rawBytes)

	got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(raw))
	if len(got) != 1 || got[0].Name != "gatename" {
		t.Fatalf("Name = %+v, want trimmed with control runes dropped", got)
	}

	raw = fmt.Sprintf(`[{"name":%q,"content":"x"}]`, longName)
	got = gateAttachments(g.Nodes["gate"], ctxWithAttachments(raw))
	if len(got) != 1 || len(got[0].Name) != maxAttachmentNameBytes {
		t.Errorf("Name length = %d, want %d", len(got[0].Name), maxAttachmentNameBytes)
	}
}

// TestGateAttachments_TruncationKeepsValidUTF8: an over-cap content or name
// made of multi-byte runes truncates on a rune boundary and stays valid UTF-8.
func TestGateAttachments_TruncationKeepsValidUTF8(t *testing.T) {
	g := freeformGate(nil)
	content := strings.Repeat("é", pipeline.GateMaxAttachmentBytes/2+10) // 2 bytes each, over the cap
	rawBytes, _ := json.Marshal([]map[string]string{{"name": "doc", "content": content}})
	got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(string(rawBytes)))
	if len(got) != 1 {
		t.Fatalf("got %d attachments, want 1", len(got))
	}
	if len(got[0].Content) > pipeline.GateMaxAttachmentBytes {
		t.Errorf("content length %d > cap %d", len(got[0].Content), pipeline.GateMaxAttachmentBytes)
	}
	if !utf8.ValidString(got[0].Content) {
		t.Error("truncated content is not valid UTF-8")
	}
	if !got[0].Truncated {
		t.Error("Truncated = false, want true")
	}

	name := strings.Repeat("é", maxAttachmentNameBytes) // 2 bytes each: 512 bytes of 256-rune name
	raw := fmt.Sprintf(`[{"name":%q,"content":"x"}]`, name)
	got = gateAttachments(g.Nodes["gate"], ctxWithAttachments(raw))
	if len(got) != 1 || len(got[0].Name) > maxAttachmentNameBytes || !utf8.ValidString(got[0].Name) {
		t.Errorf("name = %q (len %d), want <= %d bytes, valid UTF-8", got[0].Name, len(got[0].Name), maxAttachmentNameBytes)
	}
}

// TestGateAttachments_MapNullAndMalformed: a null map value is skipped like a
// non-string one, and a malformed map document yields no attachments at all.
func TestGateAttachments_MapNullAndMalformed(t *testing.T) {
	g := freeformGate(nil)
	got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(`{"a":null,"b":"B"}`))
	if len(got) != 1 || got[0].Name != "b" {
		t.Errorf("null value: got %+v, want only b", got)
	}
	for _, raw := range []string{`{"a":"A"`, `{"a":"A"} garbage`, `{"a":"A",`} {
		if got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(raw)); len(got) != 0 {
			t.Errorf("malformed map %q: got %+v, want none", raw, got)
		}
	}
}

// TestGateAttachments_NameDropsUnicodeLineSeparators: NEL, U+2028 and U+2029 in
// a name are dropped like C0 controls so a name cannot break the section header.
func TestGateAttachments_NameDropsUnicodeLineSeparators(t *testing.T) {
	g := freeformGate(nil)
	raw := fmt.Sprintf(`[{"name":%q,"content":"x"}]`, "a\u2028b\u2029c\u0085d")
	got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(raw))
	if len(got) != 1 || got[0].Name != "abcd" {
		t.Errorf("name = %q, want abcd", got[0].Name)
	}
}

// TestGateAttachments_ArrayNullOrMissingContentSkipped: the array form skips an
// entry whose content is null or missing (like the map form's non-string
// value); an explicit empty string is still valid content.
func TestGateAttachments_ArrayNullOrMissingContentSkipped(t *testing.T) {
	g := freeformGate(nil)
	raw := `[{"name":"doc","content":null},{"name":"nocontent"},{"name":"empty","content":""}]`
	got := gateAttachments(g.Nodes["gate"], ctxWithAttachments(raw))
	if len(got) != 1 || got[0].Name != "empty" || got[0].Content != "" {
		t.Errorf("got %+v, want only the explicit-empty-content attachment", got)
	}
}

// TestInterviewFallbackShowsAttachments: an interview gate with zero parsed
// questions falls back to freeform and shows the gate's named attachments in
// the fallback prompt.
func TestInterviewFallbackShowsAttachments(t *testing.T) {
	rec := &recordingFreeformInterviewer{}
	h := NewHumanHandler(rec, freeformGate(nil))
	node := &pipeline.Node{ID: "gate", Shape: "hexagon", Label: "Review", Attrs: map[string]string{
		"mode":   "interview",
		"prompt": "Answer the interview.",
	}}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyGateAttachments, `[{"name":"spec.md","content":"# Spec body"}]`)
	out, err := h.executeInterviewFallback(context.Background(), node, pctx, "", "interview_answers")
	if err != nil {
		t.Fatalf("executeInterviewFallback: %v", err)
	}
	_ = out
	if !strings.Contains(rec.freeformPromptReceived, "===== spec.md =====") || !strings.Contains(rec.freeformPromptReceived, "# Spec body") {
		t.Errorf("fallback prompt %q missing the attachment section", rec.freeformPromptReceived)
	}
}
