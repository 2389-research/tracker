// ABOUTME: Gate status parsing, bounds, and prompt rendering for human gates
// ABOUTME: (#790) — a compact ordered key/scalar status block carried on gate_opened.
package handlers

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/2389-research/tracker/pipeline"
)

// Bounds on one status token's rendered key and value. The status line is a
// compact summary, not a document: keys are labels and values are short scalars.
const (
	maxStatusKeyBytes   = 64
	maxStatusValueBytes = 128
)

// resolveStatusKey returns the context key carrying a gate's status block: the
// node's status_key attr when set, else gate_status. Mirrors
// resolveAttachmentsKey for attachments_key.
func resolveStatusKey(node *pipeline.Node) string {
	if key := strings.TrimSpace(node.HumanConfig().StatusKey); key != "" {
		return key
	}
	return pipeline.ContextKeyGateStatus
}

// gateStatus reads a gate's structured status block off the context (#790),
// bounded and in JSON document order. Returns nil when the key is absent,
// blank, or not a well-formed JSON object — the caller then behaves exactly as
// before.
func gateStatus(node *pipeline.Node, pctx *pipeline.PipelineContext) []pipeline.GateStatusToken {
	if pctx == nil {
		return nil
	}
	raw, ok := pctx.Get(resolveStatusKey(node))
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	parsed := parseGateStatus(raw)
	if len(parsed) == 0 {
		return nil
	}
	return parsed
}

// parseGateStatus decodes the ctx JSON object key -> scalar in the document's
// own key order (a Go map would lose it). Only string, number and bool values
// are carried; a null, object or array value is skipped consistently, and the
// decoder stays aligned because the value is always consumed as raw JSON first.
// A malformed document (not an object, missing '}' or trailing data) yields no
// status block at all. At most pipeline.GateMaxStatusTokens tokens are kept;
// the rest of the document is still consumed and validated.
func parseGateStatus(raw string) []pipeline.GateStatusToken {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	if _, err := dec.Token(); err != nil { // opening '{'
		return nil
	}
	out, ok := collectStatusTokens(dec)
	if !ok || !statusStreamClosed(dec) {
		return nil
	}
	return out
}

// collectStatusTokens drains the object off dec into at most
// GateMaxStatusTokens tokens, preserving document order. Reports ok=false when
// the stream stops being readable (the caller treats the document as malformed).
func collectStatusTokens(dec *json.Decoder) ([]pipeline.GateStatusToken, bool) {
	var out []pipeline.GateStatusToken
	for dec.More() {
		tok, ok := decodeStatusToken(dec)
		if !ok {
			return nil, false
		}
		if tok.Key != "" && len(out) < pipeline.GateMaxStatusTokens {
			out = append(out, tok)
		}
	}
	return out, true
}

// statusStreamClosed reports whether dec sits on a clean closing '}' with
// nothing after it.
func statusStreamClosed(dec *json.Decoder) bool {
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

// decodeStatusToken reads one key -> scalar pair off dec. Reports ok=false when
// the stream is no longer readable (the caller stops). A non-scalar value or a
// key that sanitizes to empty comes back with a zero Key and ok=true so the
// caller skips just that entry.
func decodeStatusToken(dec *json.Decoder) (pipeline.GateStatusToken, bool) {
	keyTok, err := dec.Token()
	if err != nil {
		return pipeline.GateStatusToken{}, false
	}
	rawKey, ok := keyTok.(string)
	if !ok {
		return pipeline.GateStatusToken{}, false
	}
	var value json.RawMessage
	if err := dec.Decode(&value); err != nil {
		return pipeline.GateStatusToken{}, false
	}
	val, ok := statusScalar(value)
	if !ok {
		return pipeline.GateStatusToken{}, true
	}
	key := sanitizeStatusText(rawKey, maxStatusKeyBytes)
	if key == "" {
		return pipeline.GateStatusToken{}, true
	}
	return pipeline.GateStatusToken{Key: key, Value: sanitizeStatusText(val, maxStatusValueBytes)}, true
}

// statusScalar turns one JSON value into its compact textual form. A string is
// unquoted; a number or bool keeps its JSON spelling ("5", "true"). A null,
// object or array reports ok=false and is skipped — a status token is a scalar.
func statusScalar(raw json.RawMessage) (string, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return "", false
	}
	switch s[0] {
	case '{', '[':
		return "", false
	case '"':
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return "", false
		}
		return str, true
	default:
		return s, true
	}
}

// sanitizeStatusText trims s, drops control runes (a key or value must not
// forge a newline or split the compact status line), and caps its length at
// maxBytes without splitting a rune.
func sanitizeStatusText(s string, maxBytes int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		// C0 controls, DEL, NEL and the Unicode line/paragraph separators.
		if r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 {
			return -1
		}
		return r
	}, s))
	return truncateUTF8(s, maxBytes)
}

// withGateStatusPrompt prepends the gate's compact status line (#790) above
// the prompt body and attachment sections:
//
//	milestones: 5 · coverage_gaps: 0 · status: ok
//
// Returns prompt byte-identical to the input when the gate carries no status.
// Keys and values are already sanitized and bounded; the line is rendered as
// plain text (never interpreted, never shell-interpolated) and JSON-escaped on
// the wire.
func withGateStatusPrompt(node *pipeline.Node, pctx *pipeline.PipelineContext, prompt string) string {
	status := gateStatus(node, pctx)
	if len(status) == 0 {
		return prompt
	}
	var b strings.Builder
	for i, tok := range status {
		if i > 0 {
			b.WriteString(" · ")
		}
		b.WriteString(tok.Key)
		b.WriteString(": ")
		b.WriteString(tok.Value)
	}
	b.WriteString("\n\n")
	b.WriteString(prompt)
	return b.String()
}
