// ABOUTME: Gate attachment parsing, bounds, and prompt rendering for human gates
// ABOUTME: (#788) — named structured documents carried on gate_opened.
package handlers

import (
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/2389-research/tracker/pipeline"
)

// maxAttachmentNameBytes bounds an attachment's Name after trimming. A name is
// a section header in the rendered prompt, not a document.
const maxAttachmentNameBytes = 256

// resolveAttachmentsKey returns the context key carrying a gate's attachments:
// the node's attachments_key attr when set, else gate_attachments. Mirrors
// resolveInterviewKeys for questions_key/answers_key.
func resolveAttachmentsKey(node *pipeline.Node) string {
	if key := strings.TrimSpace(node.HumanConfig().AttachmentsKey); key != "" {
		return key
	}
	return pipeline.ContextKeyGateAttachments
}

// gateAttachments reads a gate's named attachments off the context (#788),
// bounded and in input order. Returns nil when the key is absent, blank, or
// holds nothing parseable — the caller then behaves exactly as before.
func gateAttachments(node *pipeline.Node, pctx *pipeline.PipelineContext) []pipeline.GateAttachment {
	if pctx == nil {
		return nil
	}
	raw, ok := pctx.Get(resolveAttachmentsKey(node))
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	parsed := parseGateAttachments(raw)
	if len(parsed) == 0 {
		return nil
	}
	return boundGateAttachments(parsed)
}

// parseGateAttachments decodes the ctx JSON in either accepted shape: an array
// of {"name","content"} objects, or an object mapping name -> content string.
// Malformed entries are skipped; input order is preserved for both shapes.
func parseGateAttachments(raw string) []pipeline.GateAttachment {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") {
		return parseAttachmentMap(trimmed)
	}
	return parseAttachmentArray(trimmed)
}

// parseAttachmentArray decodes the array shape. An entry that does not decode
// as {"name": string, "content": string}, or whose name is empty after
// sanitizing, is skipped without affecting the others.
func parseAttachmentArray(raw string) []pipeline.GateAttachment {
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil
	}
	out := make([]pipeline.GateAttachment, 0, len(items))
	for _, item := range items {
		// Content is a *string so a missing field or a JSON null is skipped
		// like the map form's non-string value; an explicit "" is valid.
		var entry struct {
			Name    string  `json:"name"`
			Content *string `json:"content"`
		}
		if err := json.Unmarshal(item, &entry); err != nil || entry.Content == nil {
			continue
		}
		if att, ok := newAttachment(entry.Name, *entry.Content); ok {
			out = append(out, att)
		}
	}
	return out
}

// parseAttachmentMap decodes the object shape name -> content string in the
// JSON document's own key order (a Go map would lose it). A key whose value is
// not a string is skipped; the decoder stays aligned because the value is
// always consumed as raw JSON first.
func parseAttachmentMap(raw string) []pipeline.GateAttachment {
	dec := json.NewDecoder(strings.NewReader(raw))
	if _, err := dec.Token(); err != nil { // opening '{'
		return nil
	}
	var out []pipeline.GateAttachment
	for dec.More() {
		att, ok := decodeMapEntry(dec)
		if !ok {
			return nil
		}
		if att.Name != "" {
			out = append(out, att)
		}
	}
	// A map whose stream is malformed (a trailing `}` missing, or garbage after
	// it) yields no attachments at all, like an unparseable array does.
	if !mapStreamClosed(dec) {
		return nil
	}
	return out
}

// mapStreamClosed reports whether dec sits on a clean closing '}' with nothing
// after it.
func mapStreamClosed(dec *json.Decoder) bool {
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

// decodeMapEntry reads one name -> content pair off dec. Reports ok=false when
// the stream is no longer readable (the caller stops). An entry whose value is
// not a string, or whose name sanitizes to empty, comes back with a zero Name
// and ok=true so the caller skips just that entry.
func decodeMapEntry(dec *json.Decoder) (pipeline.GateAttachment, bool) {
	keyTok, err := dec.Token()
	if err != nil {
		return pipeline.GateAttachment{}, false
	}
	name, ok := keyTok.(string)
	if !ok {
		return pipeline.GateAttachment{}, false
	}
	var value json.RawMessage
	if err := dec.Decode(&value); err != nil {
		return pipeline.GateAttachment{}, false
	}
	if strings.TrimSpace(string(value)) == "null" {
		return pipeline.GateAttachment{}, true
	}
	var content string
	if err := json.Unmarshal(value, &content); err != nil {
		return pipeline.GateAttachment{}, true
	}
	att, _ := newAttachment(name, content)
	return att, true
}

// newAttachment builds one attachment with its name sanitized and bounded.
// Reports false for an entry with no usable name.
func newAttachment(name, content string) (pipeline.GateAttachment, bool) {
	name = sanitizeAttachmentName(name)
	if name == "" {
		return pipeline.GateAttachment{}, false
	}
	return pipeline.GateAttachment{Name: name, Content: content}, true
}

// sanitizeAttachmentName trims the name, drops control runes (a name must not
// forge a newline-delimited section header in the rendered prompt), and caps
// its length at maxAttachmentNameBytes without splitting a rune.
func sanitizeAttachmentName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		// C0 controls, DEL, NEL and the Unicode line/paragraph separators: a
		// name must not break the rendered section header.
		if r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 {
			return -1
		}
		return r
	}, name))
	return truncateUTF8(name, maxAttachmentNameBytes)
}

// truncateUTF8 cuts s to at most max bytes, backing off to a rune boundary so
// the result stays valid UTF-8 (at most three iterations).
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := s[:max]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// boundGateAttachments applies the per-attachment and total content caps
// (#788). Over-long content is truncated — never dropped — and the entry is
// marked Truncated. Attachments past the total budget keep their Name with an
// empty Content and Truncated true.
func boundGateAttachments(atts []pipeline.GateAttachment) []pipeline.GateAttachment {
	remaining := pipeline.GateMaxAttachmentsTotalBytes
	for i := range atts {
		content := atts[i].Content
		if len(content) > pipeline.GateMaxAttachmentBytes || len(content) > remaining {
			limit := pipeline.GateMaxAttachmentBytes
			if remaining < limit {
				limit = remaining
			}
			content = truncateUTF8(content, limit)
			atts[i].Truncated = true
		}
		atts[i].Content = content
		remaining -= len(content)
	}
	return atts
}

// appendGateAttachmentsPrompt appends each attachment to the
// responder-visible prompt, in input order, as a blank line plus a
// ===== <name> ===== header and the content. Returns prompt byte-identical to
// the input when there are no attachments.
func appendGateAttachmentsPrompt(node *pipeline.Node, pctx *pipeline.PipelineContext, prompt string) string {
	atts := gateAttachments(node, pctx)
	if len(atts) == 0 {
		return prompt
	}
	var b strings.Builder
	b.WriteString(prompt)
	for _, att := range atts {
		b.WriteString("\n\n===== ")
		b.WriteString(att.Name)
		b.WriteString(" =====\n")
		b.WriteString(att.Content)
	}
	return b.String()
}
