// ABOUTME: Tests for OpenAI Chat Completions API request/response translation.
// ABOUTME: Validates message format, tool wrapping, response format, and finish reason mapping.
package openaicompat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/2389-research/tracker/llm"
)

func TestTranslateRequest_BasicUserMessage(t *testing.T) {
	req := &llm.Request{
		Model: "gpt-4.1",
		Messages: []llm.Message{
			llm.SystemMessage("You are helpful."),
			llm.UserMessage("Hello"),
		},
	}

	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}

	// Chat Completions uses "messages" array, NOT "input"
	if _, ok := raw["input"]; ok {
		t.Error("Chat Completions must not have 'input' field (that's Responses API)")
	}

	msgs, ok := raw["messages"].([]any)
	if !ok {
		t.Fatal("expected 'messages' array")
	}

	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages (system + user), got %d", len(msgs))
	}

	// System message stays in messages array (not extracted to instructions)
	msg0 := msgs[0].(map[string]any)
	if msg0["role"] != "system" {
		t.Errorf("messages[0] role = %v, want 'system'", msg0["role"])
	}
	if msg0["content"] != "You are helpful." {
		t.Errorf("messages[0] content = %v, want 'You are helpful.'", msg0["content"])
	}

	msg1 := msgs[1].(map[string]any)
	if msg1["role"] != "user" {
		t.Errorf("messages[1] role = %v, want 'user'", msg1["role"])
	}
	if msg1["content"] != "Hello" {
		t.Errorf("messages[1] content = %v, want 'Hello'", msg1["content"])
	}

	// Model
	if raw["model"] != "gpt-4.1" {
		t.Errorf("model = %v, want 'gpt-4.1'", raw["model"])
	}

	// Default max_tokens
	maxTokens, ok := raw["max_tokens"].(float64)
	if !ok {
		t.Fatal("expected 'max_tokens' to be present")
	}
	if int(maxTokens) != 16384 {
		t.Errorf("max_tokens = %v, want 16384", maxTokens)
	}

	// No instructions field (that's Responses API)
	if _, ok := raw["instructions"]; ok {
		t.Error("Chat Completions must not have 'instructions' field")
	}
}

func TestTranslateRequest_AssistantWithToolCalls(t *testing.T) {
	req := &llm.Request{
		Model: "gpt-4.1",
		Messages: []llm.Message{
			llm.UserMessage("List files"),
			{
				Role: llm.RoleAssistant,
				Content: []llm.ContentPart{
					{Kind: llm.KindText, Text: "I'll list files."},
					{Kind: llm.KindToolCall, ToolCall: &llm.ToolCallData{
						ID:        "call_abc123",
						Name:      "bash",
						Arguments: json.RawMessage(`{"command":"ls"}`),
					}},
				},
			},
			llm.ToolResultMessage("call_abc123", "file1.txt\nfile2.txt", false),
		},
	}

	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}

	msgs := raw["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}

	// messages[1]: assistant message with nested tool_calls
	asstMsg := msgs[1].(map[string]any)
	if asstMsg["role"] != "assistant" {
		t.Errorf("messages[1] role = %v, want 'assistant'", asstMsg["role"])
	}
	if asstMsg["content"] != "I'll list files." {
		t.Errorf("messages[1] content = %v, want assistant text", asstMsg["content"])
	}

	// tool_calls nested in the assistant message
	toolCalls, ok := asstMsg["tool_calls"].([]any)
	if !ok {
		t.Fatal("expected 'tool_calls' array in assistant message")
	}
	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(toolCalls))
	}

	tc := toolCalls[0].(map[string]any)
	if tc["id"] != "call_abc123" {
		t.Errorf("tool_call id = %v, want 'call_abc123'", tc["id"])
	}
	if tc["type"] != "function" {
		t.Errorf("tool_call type = %v, want 'function'", tc["type"])
	}

	fn := tc["function"].(map[string]any)
	if fn["name"] != "bash" {
		t.Errorf("function name = %v, want 'bash'", fn["name"])
	}
	if fn["arguments"] != `{"command":"ls"}` {
		t.Errorf("function arguments = %v, want json", fn["arguments"])
	}

	// messages[2]: tool result with tool_call_id
	toolMsg := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" {
		t.Errorf("messages[2] role = %v, want 'tool'", toolMsg["role"])
	}
	if toolMsg["tool_call_id"] != "call_abc123" {
		t.Errorf("messages[2] tool_call_id = %v, want 'call_abc123'", toolMsg["tool_call_id"])
	}
	if toolMsg["content"] != "file1.txt\nfile2.txt" {
		t.Errorf("messages[2] content = %v, want tool output", toolMsg["content"])
	}
}

func TestTranslateRequest_ToolDefsWrapping(t *testing.T) {
	params := json.RawMessage(`{"type":"object","properties":{"cmd":{"type":"string"}}}`)
	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("hi")},
		Tools: []llm.ToolDefinition{
			{Name: "bash", Description: "Run a shell command", Parameters: params},
		},
	}

	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}

	tools, ok := raw["tools"].([]any)
	if !ok {
		t.Fatal("expected 'tools' array")
	}
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(tools))
	}

	tool := tools[0].(map[string]any)
	// Chat Completions wraps in {type:"function", function:{...}}
	if tool["type"] != "function" {
		t.Errorf("tool type = %v, want 'function'", tool["type"])
	}

	fn, ok := tool["function"].(map[string]any)
	if !ok {
		t.Fatal("expected 'function' object nested in tool")
	}
	if fn["name"] != "bash" {
		t.Errorf("function name = %v, want 'bash'", fn["name"])
	}
	if fn["description"] != "Run a shell command" {
		t.Errorf("function description = %v, want 'Run a shell command'", fn["description"])
	}
	if fn["parameters"] == nil {
		t.Error("expected function parameters to be present")
	}
}

func TestTranslateRequest_ResponseFormatJSON(t *testing.T) {
	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("hi")},
		ResponseFormat: &llm.ResponseFormat{
			Type: "json_object",
		},
	}

	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}

	rf, ok := raw["response_format"].(map[string]any)
	if !ok {
		t.Fatal("expected 'response_format' object")
	}
	if rf["type"] != "json_object" {
		t.Errorf("response_format type = %v, want 'json_object'", rf["type"])
	}
}

func TestTranslateRequest_JSONSchemaDropped(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("hi")},
		ResponseFormat: &llm.ResponseFormat{
			Type:       "json_schema",
			JSONSchema: schema,
			Strict:     true,
		},
	}

	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}

	// json_schema is silently dropped for Chat Completions compat endpoints
	if _, ok := raw["response_format"]; ok {
		t.Error("expected response_format to be omitted for json_schema type")
	}
}

func TestTranslateResponse_TextOnly(t *testing.T) {
	respJSON := `{
		"id": "chatcmpl-123",
		"model": "gpt-4.1",
		"choices": [{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": "Hello there!"
			},
			"finish_reason": "stop"
		}],
		"usage": {
			"prompt_tokens": 10,
			"completion_tokens": 5,
			"total_tokens": 15
		}
	}`

	resp, err := translateResponse([]byte(respJSON))
	if err != nil {
		t.Fatal(err)
	}

	if resp.ID != "chatcmpl-123" {
		t.Errorf("id = %v, want 'chatcmpl-123'", resp.ID)
	}
	if resp.Model != "gpt-4.1" {
		t.Errorf("model = %v, want 'gpt-4.1'", resp.Model)
	}
	if resp.Message.Role != llm.RoleAssistant {
		t.Errorf("role = %v, want assistant", resp.Message.Role)
	}
	if resp.Message.Text() != "Hello there!" {
		t.Errorf("text = %v, want 'Hello there!'", resp.Message.Text())
	}
	if resp.FinishReason.Reason != "stop" {
		t.Errorf("finish_reason = %v, want 'stop'", resp.FinishReason.Reason)
	}
	if resp.Usage.InputTokens != 10 {
		t.Errorf("input_tokens = %d, want 10", resp.Usage.InputTokens)
	}
	if resp.Usage.OutputTokens != 5 {
		t.Errorf("output_tokens = %d, want 5", resp.Usage.OutputTokens)
	}
	if resp.Usage.TotalTokens != 15 {
		t.Errorf("total_tokens = %d, want 15", resp.Usage.TotalTokens)
	}
}

func TestTranslateResponse_WithToolCalls(t *testing.T) {
	respJSON := `{
		"id": "chatcmpl-456",
		"model": "gpt-4.1",
		"choices": [{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": null,
				"tool_calls": [{
					"id": "call_xyz",
					"type": "function",
					"function": {
						"name": "bash",
						"arguments": "{\"command\":\"ls\"}"
					}
				}]
			},
			"finish_reason": "tool_calls"
		}],
		"usage": {
			"prompt_tokens": 20,
			"completion_tokens": 10,
			"total_tokens": 30
		}
	}`

	resp, err := translateResponse([]byte(respJSON))
	if err != nil {
		t.Fatal(err)
	}

	if resp.FinishReason.Reason != "tool_calls" {
		t.Errorf("finish_reason = %v, want 'tool_calls'", resp.FinishReason.Reason)
	}

	calls := resp.Message.ToolCalls()
	if len(calls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(calls))
	}

	if calls[0].ID != "call_xyz" {
		t.Errorf("tool call id = %v, want 'call_xyz'", calls[0].ID)
	}
	if calls[0].Name != "bash" {
		t.Errorf("tool call name = %v, want 'bash'", calls[0].Name)
	}
	if string(calls[0].Arguments) != `{"command":"ls"}` {
		t.Errorf("tool call arguments = %v, want json", string(calls[0].Arguments))
	}
}

func TestTranslateRequest_StreamFlagAndOptions(t *testing.T) {
	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("hi")},
	}

	// Non-streaming: no stream field or stream_options.
	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["stream"]; ok {
		t.Error("non-streaming request must not have 'stream' field")
	}
	if _, ok := raw["stream_options"]; ok {
		t.Error("non-streaming request must not have 'stream_options' field")
	}

	// Streaming: stream=true and stream_options.include_usage=true.
	body, err = translateRequest(req, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["stream"] != true {
		t.Errorf("stream = %v, want true", raw["stream"])
	}
	so, ok := raw["stream_options"].(map[string]any)
	if !ok {
		t.Fatal("expected 'stream_options' object in streaming request")
	}
	if so["include_usage"] != true {
		t.Errorf("stream_options.include_usage = %v, want true", so["include_usage"])
	}
}

func TestTranslateRequest_SafetyIdentifier(t *testing.T) {
	req := &llm.Request{
		Model:            "gpt-4.1",
		Messages:         []llm.Message{llm.UserMessage("hi")},
		SafetyIdentifier: "user-abc",
	}
	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["safety_identifier"] != "user-abc" {
		t.Errorf("safety_identifier = %v, want user-abc", raw["safety_identifier"])
	}

	// Unset: omitted from the wire body.
	req.SafetyIdentifier = ""
	body, err = translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}
	raw = nil
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["safety_identifier"]; ok {
		t.Error("expected safety_identifier to be omitted when empty")
	}
}

func TestTranslateRequest_ToolChoiceWithAndWithoutTools(t *testing.T) {
	none := llm.ToolChoiceNone()
	auto := llm.ToolChoiceAuto()
	tools := []llm.ToolDefinition{{
		Name:       "bash",
		Parameters: json.RawMessage(`{"type":"object"}`),
	}}
	tests := []struct {
		name       string
		tools      []llm.ToolDefinition
		choice     *llm.ToolChoice
		wantChoice any
	}{
		{"no tools, none -> omit both", nil, &none, nil},
		{"no tools, auto -> omit both", nil, &auto, nil},
		{"tools present, none -> keep translation", tools, &none, "none"},
		{"tools present, auto -> auto", tools, &auto, "auto"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &llm.Request{
				Model:      "gpt-4.1",
				Messages:   []llm.Message{llm.UserMessage("hi")},
				Tools:      tt.tools,
				ToolChoice: tt.choice,
			}
			body, err := translateRequest(req, false)
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]any
			if err := json.Unmarshal(body, &raw); err != nil {
				t.Fatal(err)
			}
			gotChoice, hasChoice := raw["tool_choice"]
			_, hasTools := raw["tools"]
			if tt.wantChoice == nil {
				if hasChoice || hasTools {
					t.Errorf("tool-less request must omit tools and tool_choice (tools=%v tool_choice=%v)", hasTools, gotChoice)
				}
				return
			}
			if !hasTools {
				t.Error("expected tools to be sent when present")
			}
			if gotChoice != tt.wantChoice {
				t.Errorf("tool_choice = %v, want %v", gotChoice, tt.wantChoice)
			}
		})
	}
}

func TestTranslateRequest_OptionalFields(t *testing.T) {
	temp := 0.7
	topP := 0.9
	maxTok := 4096
	req := &llm.Request{
		Model:         "gpt-4.1",
		Messages:      []llm.Message{llm.UserMessage("hi")},
		Temperature:   &temp,
		TopP:          &topP,
		MaxTokens:     &maxTok,
		StopSequences: []string{"END", "STOP"},
	}

	body, err := translateRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}

	if raw["temperature"] != 0.7 {
		t.Errorf("temperature = %v, want 0.7", raw["temperature"])
	}
	if raw["top_p"] != 0.9 {
		t.Errorf("top_p = %v, want 0.9", raw["top_p"])
	}
	if int(raw["max_tokens"].(float64)) != 4096 {
		t.Errorf("max_tokens = %v, want 4096", raw["max_tokens"])
	}
	stop, ok := raw["stop"].([]any)
	if !ok || len(stop) != 2 {
		t.Fatalf("stop = %v, want [END, STOP]", raw["stop"])
	}
	if stop[0] != "END" || stop[1] != "STOP" {
		t.Errorf("stop = %v, want [END, STOP]", stop)
	}
}

func TestTranslateResponse_EmptyChoices(t *testing.T) {
	respJSON := `{
		"id": "chatcmpl-789",
		"model": "gpt-4.1",
		"choices": [],
		"usage": {
			"prompt_tokens": 5,
			"completion_tokens": 0,
			"total_tokens": 5
		}
	}`

	_, err := translateResponse([]byte(respJSON))
	if err == nil {
		t.Fatal("expected error for empty choices, got nil")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("error should mention 'empty', got: %s", err)
	}
}

// A truncation finish (length) must NOT be masked as tool_calls when partial
// tool-call deltas accumulated, or the session's #507 truncated-tool-call guard
// never fires and incomplete arguments get dispatched.
func TestTranslateFinishReason_TruncationWinsOverToolCalls(t *testing.T) {
	fr := translateFinishReason("length", true)
	if fr.Reason != "length" {
		t.Errorf("finish reason = %q, want %q (truncation must not be masked as tool_calls)", fr.Reason, "length")
	}
	// A clean stop WITH tool calls is still promoted to tool_calls.
	if got := translateFinishReason("stop", true); got.Reason != "tool_calls" {
		t.Errorf("stop+toolcalls = %q, want tool_calls", got.Reason)
	}
	// A plain tool_calls finish is preserved.
	if got := translateFinishReason("tool_calls", true); got.Reason != "tool_calls" {
		t.Errorf("tool_calls = %q, want tool_calls", got.Reason)
	}
}

// Cached prompt tokens are billed at a discount; they must land in the
// cache-read bucket (subtracted from InputTokens), and reasoning tokens surface.
func TestTranslateUsage_CacheAndReasoning(t *testing.T) {
	u := translateUsage(chatUsage{
		PromptTokens:            1000,
		CompletionTokens:        200,
		TotalTokens:             1200,
		PromptTokensDetails:     &chatPromptTokDetails{CachedTokens: 800},
		CompletionTokensDetails: &chatComplTokDetails{ReasoningTokens: 150},
	})
	if u.CacheReadTokens == nil || *u.CacheReadTokens != 800 {
		t.Errorf("CacheReadTokens = %v, want 800", u.CacheReadTokens)
	}
	if u.InputTokens != 200 { // 1000 prompt - 800 cached
		t.Errorf("InputTokens = %d, want 200 (uncached remainder)", u.InputTokens)
	}
	if u.ReasoningTokens == nil || *u.ReasoningTokens != 150 {
		t.Errorf("ReasoningTokens = %v, want 150", u.ReasoningTokens)
	}
	// SIFT-SUB-09-01: the normalized total is fresh input + output (200 + 200),
	// never the reported total_tokens (1200), which folds the cached slice in.
	if u.TotalTokens != 400 {
		t.Errorf("TotalTokens = %d, want 400 (200 fresh input + 200 output, cache read excluded)", u.TotalTokens)
	}
}

// TestTranslateUsageTotalCacheNeutral pins that a cached and an uncached response
// with identical fresh input/output carry the identical normalized total, so a
// token budget behaves the same regardless of cache state (SIFT-SUB-09-01).
func TestTranslateUsageTotalCacheNeutral(t *testing.T) {
	cached := translateUsage(chatUsage{
		PromptTokens:        1000, // includes 800 cached
		CompletionTokens:    50,
		TotalTokens:         1050,
		PromptTokensDetails: &chatPromptTokDetails{CachedTokens: 800},
	})
	uncached := translateUsage(chatUsage{
		PromptTokens:     200,
		CompletionTokens: 50,
		TotalTokens:      250,
	})
	if cached.TotalTokens != 250 {
		t.Errorf("cached TotalTokens = %d, want 250 (200 fresh input + 50 output)", cached.TotalTokens)
	}
	if cached.TotalTokens != uncached.TotalTokens {
		t.Errorf("cache read changed the total: cached %d vs uncached %d — budgets must be cache-neutral",
			cached.TotalTokens, uncached.TotalTokens)
	}
}
