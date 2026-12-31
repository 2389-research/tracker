// ABOUTME: Tests for the OpenAI Chat Completions compatible adapter (Complete and Stream).
// ABOUTME: Validates HTTP transport, SSE parsing, tool call accumulation, and error handling.
package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/2389-research/tracker/llm"
)

func TestComplete_TextResponse(t *testing.T) {
	var capturedPath string
	var capturedAuth string
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")

		bodyBytes, _ := io.ReadAll(r.Body)
		json.Unmarshal(bodyBytes, &capturedBody)

		resp := `{
			"id": "chatcmpl-abc123",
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
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, resp)
	}))
	defer srv.Close()

	adapter := New("test-api-key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("Hi")},
	}

	resp, err := adapter.Complete(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify request hit the correct endpoint
	if capturedPath != "/v1/chat/completions" {
		t.Errorf("expected path /v1/chat/completions, got %s", capturedPath)
	}

	// Verify authorization header
	if capturedAuth != "Bearer test-api-key" {
		t.Errorf("expected Authorization 'Bearer test-api-key', got %s", capturedAuth)
	}

	// Verify request body uses "messages" (Chat Completions), NOT "input" (Responses API)
	if _, ok := capturedBody["input"]; ok {
		t.Error("request body must not have 'input' field (that's Responses API)")
	}
	if _, ok := capturedBody["messages"]; !ok {
		t.Error("request body must have 'messages' field (Chat Completions format)")
	}

	// Verify response parsing
	if resp.ID != "chatcmpl-abc123" {
		t.Errorf("expected ID 'chatcmpl-abc123', got %s", resp.ID)
	}
	if resp.Provider != "openai-compat" {
		t.Errorf("expected Provider 'openai-compat', got %s", resp.Provider)
	}
	if resp.Text() != "Hello there!" {
		t.Errorf("expected text 'Hello there!', got %s", resp.Text())
	}
	if resp.Usage.InputTokens != 10 {
		t.Errorf("expected InputTokens 10, got %d", resp.Usage.InputTokens)
	}
	if resp.Usage.OutputTokens != 5 {
		t.Errorf("expected OutputTokens 5, got %d", resp.Usage.OutputTokens)
	}
	if resp.Usage.TotalTokens != 15 {
		t.Errorf("expected TotalTokens 15, got %d", resp.Usage.TotalTokens)
	}
	if resp.FinishReason.Reason != "stop" {
		t.Errorf("expected finish reason 'stop', got %s", resp.FinishReason.Reason)
	}
	if resp.Latency <= 0 {
		t.Error("expected positive latency")
	}
}

func TestComplete_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"Invalid API key","type":"auth_error"}}`)
	}))
	defer srv.Close()

	adapter := New("bad-key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("Hi")},
	}

	_, err := adapter.Complete(context.Background(), req)
	if err == nil {
		t.Fatal("expected error for 401 response")
	}

	// Verify it's an AuthenticationError
	var authErr *llm.AuthenticationError
	if !errors.As(err, &authErr) {
		t.Errorf("expected AuthenticationError, got %T: %v", err, err)
	}
}

func TestStream_TextResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			// First chunk: role only
			`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
			"",
			// Text delta: "Hello"
			`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]}`,
			"",
			// Text delta: " world"
			`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":" world"},"finish_reason":null}]}`,
			"",
			// Finish with usage
			`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":2,"total_tokens":10}}`,
			"",
			// Done sentinel
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("test-key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("Hi")},
	}

	ch := adapter.Stream(context.Background(), req)

	var events []llm.StreamEvent
	for evt := range ch {
		events = append(events, evt)
	}

	// Expect: stream_start, text_delta("Hello"), text_delta(" world"), finish
	var gotStreamStart bool
	var textAccum string
	var gotFinish bool
	var finishReason string

	for _, evt := range events {
		switch evt.Type {
		case llm.EventStreamStart:
			gotStreamStart = true
		case llm.EventTextDelta:
			textAccum += evt.Delta
		case llm.EventFinish:
			gotFinish = true
			if evt.FinishReason != nil {
				finishReason = evt.FinishReason.Reason
			}
		case llm.EventError:
			t.Fatalf("unexpected error event: %v", evt.Err)
		}
	}

	if !gotStreamStart {
		t.Error("expected EventStreamStart")
	}
	if textAccum != "Hello world" {
		t.Errorf("expected accumulated text 'Hello world', got %q", textAccum)
	}
	if !gotFinish {
		t.Error("expected EventFinish")
	}
	if finishReason != "stop" {
		t.Errorf("expected finish reason 'stop', got %q", finishReason)
	}
}

func TestStream_ToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			// Role-only delta
			`data: {"id":"chatcmpl-2","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
			"",
			// Tool call start: index=0, id, name
			`data: {"id":"chatcmpl-2","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_abc","type":"function","function":{"name":"read_file","arguments":""}}]},"finish_reason":null}]}`,
			"",
			// Tool call args delta 1
			`data: {"id":"chatcmpl-2","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"pa"}}]},"finish_reason":null}]}`,
			"",
			// Tool call args delta 2
			`data: {"id":"chatcmpl-2","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"foo.txt\"}"}}]},"finish_reason":null}]}`,
			"",
			// Finish with tool_calls reason
			`data: {"id":"chatcmpl-2","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":15,"completion_tokens":20,"total_tokens":35}}`,
			"",
			// Done sentinel
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("test-key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("Read foo.txt")},
	}

	ch := adapter.Stream(context.Background(), req)

	var events []llm.StreamEvent
	for evt := range ch {
		events = append(events, evt)
	}

	var gotToolStart bool
	var toolStartName string
	var toolDeltaCount int
	var gotToolEnd bool
	var toolEndArgs string
	var toolEndID string

	for _, evt := range events {
		switch evt.Type {
		case llm.EventToolCallStart:
			gotToolStart = true
			if evt.ToolCall != nil {
				toolStartName = evt.ToolCall.Name
			}
		case llm.EventToolCallDelta:
			toolDeltaCount++
		case llm.EventToolCallEnd:
			gotToolEnd = true
			if evt.ToolCall != nil {
				toolEndArgs = string(evt.ToolCall.Arguments)
				toolEndID = evt.ToolCall.ID
			}
		case llm.EventError:
			t.Fatalf("unexpected error event: %v", evt.Err)
		}
	}

	if !gotToolStart {
		t.Error("expected EventToolCallStart")
	}
	if toolStartName != "read_file" {
		t.Errorf("expected tool name 'read_file', got %q", toolStartName)
	}
	if toolDeltaCount != 2 {
		t.Errorf("expected 2 EventToolCallDelta events, got %d", toolDeltaCount)
	}
	if !gotToolEnd {
		t.Error("expected EventToolCallEnd")
	}
	if toolEndID != "call_abc" {
		t.Errorf("expected tool call ID 'call_abc', got %q", toolEndID)
	}
	expectedArgs := `{"path":"foo.txt"}`
	if toolEndArgs != expectedArgs {
		t.Errorf("expected accumulated args %q, got %q", expectedArgs, toolEndArgs)
	}
}

func TestStream_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"message":"Rate limit exceeded"}}`)
	}))
	defer srv.Close()

	adapter := New("test-key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))

	req := &llm.Request{
		Model:    "gpt-4.1",
		Messages: []llm.Message{llm.UserMessage("Hi")},
	}

	ch := adapter.Stream(context.Background(), req)

	var gotError bool
	for evt := range ch {
		if evt.Type == llm.EventError {
			gotError = true
			// Verify it's a RateLimitError
			var rateErr *llm.RateLimitError
			if !errors.As(evt.Err, &rateErr) {
				t.Errorf("expected RateLimitError, got %T: %v", evt.Err, evt.Err)
			}
		}
	}

	if !gotError {
		t.Error("expected EventError for 429 response")
	}
}

func TestStream_FinishAfterToolCallEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
			"",
			`data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":""}}]},"finish_reason":null}]}`,
			"",
			`data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":\"a.txt\"}"}}]},"finish_reason":null}]}`,
			"",
			// Finish arrives BEFORE [DONE] — adapter must defer it.
			`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":5,"completion_tokens":10,"total_tokens":15}}`,
			"",
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	var events []llm.StreamEvent
	for evt := range ch {
		events = append(events, evt)
	}

	// Find positions of ToolCallEnd and Finish.
	toolEndIdx := -1
	finishIdx := -1
	for i, evt := range events {
		if evt.Type == llm.EventToolCallEnd {
			toolEndIdx = i
		}
		if evt.Type == llm.EventFinish {
			finishIdx = i
		}
	}

	if toolEndIdx == -1 {
		t.Fatal("expected EventToolCallEnd")
	}
	if finishIdx == -1 {
		t.Fatal("expected EventFinish")
	}
	if finishIdx <= toolEndIdx {
		t.Errorf("EventFinish (idx=%d) must come after EventToolCallEnd (idx=%d)", finishIdx, toolEndIdx)
	}
}

func TestStream_MultipleToolCalls_OrderedByIndex(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			`data: {"id":"c2","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
			"",
			// Tool call 0 starts
			`data: {"id":"c2","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read_file","arguments":""}}]},"finish_reason":null}]}`,
			"",
			// Tool call 1 starts (interleaved)
			`data: {"id":"c2","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"write_file","arguments":""}}]},"finish_reason":null}]}`,
			"",
			// Args for call 0
			`data: {"id":"c2","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"p\":\"a\"}"}}]},"finish_reason":null}]}`,
			"",
			// Args for call 1
			`data: {"id":"c2","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{\"p\":\"b\"}"}}]},"finish_reason":null}]}`,
			"",
			`data: {"id":"c2","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			"",
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	var events []llm.StreamEvent
	for evt := range ch {
		events = append(events, evt)
	}

	// Collect ToolCallEnd events in order.
	var endNames []string
	for _, evt := range events {
		if evt.Type == llm.EventToolCallEnd && evt.ToolCall != nil {
			endNames = append(endNames, evt.ToolCall.Name)
		}
	}

	if len(endNames) != 2 {
		t.Fatalf("expected 2 EventToolCallEnd events, got %d", len(endNames))
	}
	// Index 0 = read_file must come before index 1 = write_file.
	if endNames[0] != "read_file" {
		t.Errorf("first ToolCallEnd name = %q, want 'read_file'", endNames[0])
	}
	if endNames[1] != "write_file" {
		t.Errorf("second ToolCallEnd name = %q, want 'write_file'", endNames[1])
	}
}

func TestStream_StreamOptionsInRequest(t *testing.T) {
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		json.Unmarshal(bodyBytes, &capturedBody)

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, `data: {"id":"c3","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`)
		fmt.Fprintln(w, "")
		fmt.Fprintln(w, `data: {"id":"c3","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
		fmt.Fprintln(w, "")
		fmt.Fprintln(w, `data: [DONE]`)
		fmt.Fprintln(w, "")
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})
	for range ch {
	}

	if capturedBody["stream"] != true {
		t.Errorf("expected stream=true in request body, got %v", capturedBody["stream"])
	}
	so, ok := capturedBody["stream_options"].(map[string]any)
	if !ok {
		t.Fatal("expected 'stream_options' in request body")
	}
	if so["include_usage"] != true {
		t.Errorf("expected stream_options.include_usage=true, got %v", so["include_usage"])
	}
}

func TestStream_SSEInStreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`,
			"",
			`data: {"error":{"message":"Rate limit exceeded","type":"rate_limit_error","code":"rate_limit_exceeded"}}`,
			"",
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	var gotText bool
	var gotError bool
	var errorMsg string
	for evt := range ch {
		switch evt.Type {
		case llm.EventTextDelta:
			gotText = true
		case llm.EventError:
			gotError = true
			if evt.Err != nil {
				errorMsg = evt.Err.Error()
			}
		}
	}

	if !gotText {
		t.Error("expected text delta before error")
	}
	if !gotError {
		t.Error("expected EventError for in-stream error")
	}
	if !strings.Contains(errorMsg, "Rate limit exceeded") {
		t.Errorf("error message should contain 'Rate limit exceeded', got: %s", errorMsg)
	}
}

func TestStream_TextLifecycleEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
			"",
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]}`,
			"",
			`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			"",
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	var types []llm.StreamEventType
	for evt := range ch {
		types = append(types, evt.Type)
	}

	var gotTextStart, gotTextEnd bool
	for _, tp := range types {
		if tp == llm.EventTextStart {
			gotTextStart = true
		}
		if tp == llm.EventTextEnd {
			gotTextEnd = true
		}
	}
	if !gotTextStart {
		t.Error("expected EventTextStart before text deltas")
	}
	if !gotTextEnd {
		t.Error("expected EventTextEnd before finish")
	}
}

func TestComplete_OversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		// Write more than the 10MB limit
		for i := 0; i < 11*1024; i++ {
			w.Write(make([]byte, 1024))
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	_, err := adapter.Complete(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	if err == nil {
		t.Fatal("expected error for oversized response")
	}
	if !strings.Contains(err.Error(), "exceeds 10MB limit") {
		t.Errorf("expected size-limit error, got: %v", err)
	}
}

func TestStream_ContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		fmt.Fprintln(w, `data: {"id":"c1","choices":[{"index":0,"delta":{"content":"Hi"},"finish_reason":null}]}`)
		fmt.Fprintln(w, "")
		if flusher != nil {
			flusher.Flush()
		}

		// Block until the request context is done
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(ctx, &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	// Read first event(s) to confirm stream started
	<-ch

	// Cancel the context
	cancel()

	// Drain remaining — should NOT see context error events
	var gotContextError bool
	for evt := range ch {
		if evt.Type == llm.EventError {
			if errors.Is(evt.Err, context.Canceled) || errors.Is(evt.Err, context.DeadlineExceeded) {
				gotContextError = true
			}
		}
	}

	if gotContextError {
		t.Error("context cancellation errors should be suppressed, not emitted as EventError")
	}
}

func TestStream_MalformedSSEChunk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]}`,
			"",
			`data: {this is not valid json}`,
			"",
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":" world"},"finish_reason":null}]}`,
			"",
			`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			"",
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	var textAccum string
	var errorCount int
	var gotFinish bool
	for evt := range ch {
		switch evt.Type {
		case llm.EventTextDelta:
			textAccum += evt.Delta
		case llm.EventError:
			errorCount++
		case llm.EventFinish:
			gotFinish = true
		}
	}

	if textAccum != "Hello world" {
		t.Errorf("expected 'Hello world', got %q", textAccum)
	}
	if errorCount != 1 {
		t.Errorf("expected 1 error event for malformed chunk, got %d", errorCount)
	}
	if !gotFinish {
		t.Error("expected EventFinish after malformed chunk recovery")
	}
}

func TestComplete_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":{"message":"Internal server error"}}`)
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	_, err := adapter.Complete(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	if err == nil {
		t.Fatal("expected error for 500 response")
	}
	var serverErr *llm.ServerError
	if !errors.As(err, &serverErr) {
		t.Errorf("expected ServerError, got %T: %v", err, err)
	}
}

func TestNew_BaseURLNormalization(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"http://localhost:1234/v1", "http://localhost:1234"},
		{"http://localhost:1234/v1/", "http://localhost:1234"},
		{"http://localhost:1234", "http://localhost:1234"},
		{"https://openrouter.ai/api", "https://openrouter.ai/api"},
		{"https://api.example.com/v1", "https://api.example.com"},
		{"https://api.meta.ai/", "https://api.meta.ai"},
		{"https://api.meta.ai/v1/", "https://api.meta.ai"},
		{"https://api.meta.ai", "https://api.meta.ai"},
	}

	for _, tt := range tests {
		adapter := New("key", WithBaseURL(tt.input))
		if adapter.baseURL != tt.expected {
			t.Errorf("New(WithBaseURL(%q)).baseURL = %q, want %q", tt.input, adapter.baseURL, tt.expected)
		}
		if got := adapter.baseURL + chatCompletePath; got != tt.expected+"/v1/chat/completions" {
			t.Errorf("New(WithBaseURL(%q)) endpoint = %q, want %q", tt.input, got, tt.expected+"/v1/chat/completions")
		}
	}
}

// TestComplete_TrailingSlashBaseURL: a base URL with a trailing slash (or
// .../v1/) must still hit /v1/chat/completions, never //v1 or /v1/v1.
func TestComplete_TrailingSlashBaseURL(t *testing.T) {
	for _, suffix := range []string{"/", "/v1/", "//"} {
		t.Run(suffix, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			}))
			defer srv.Close()

			adapter := New("key", WithBaseURL(srv.URL+suffix), WithHTTPClient(srv.Client()))
			if _, err := adapter.Complete(context.Background(), &llm.Request{
				Model:    "m",
				Messages: []llm.Message{llm.UserMessage("hi")},
			}); err != nil {
				t.Fatalf("Complete: %v", err)
			}
			if gotPath != "/v1/chat/completions" {
				t.Errorf("path = %q, want /v1/chat/completions", gotPath)
			}
		})
	}
}

// TestComplete_SafetyIdentifierAndOmittedToolChoice: safety_identifier is sent
// when set, and a tool-less request with ToolChoice=none sends neither tools
// nor tool_choice (Meta rejects tool_choice "none").
func TestComplete_SafetyIdentifierAndOmittedToolChoice(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	none := llm.ToolChoiceNone()
	adapter := New("key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	if _, err := adapter.Complete(context.Background(), &llm.Request{
		Model:            "m",
		Messages:         []llm.Message{llm.UserMessage("hi")},
		ToolChoice:       &none,
		SafetyIdentifier: "user-123",
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if captured["safety_identifier"] != "user-123" {
		t.Errorf("safety_identifier = %v, want user-123", captured["safety_identifier"])
	}
	if _, ok := captured["tools"]; ok {
		t.Error("tool-less request must not send 'tools'")
	}
	if _, ok := captured["tool_choice"]; ok {
		t.Error("tool-less request must not send 'tool_choice'")
	}
}

// TestComplete_RateLimitHeaders: x-ratelimit-* headers populate RateLimit on
// Complete, and the stream path carries the same metadata; Meta sends no reset
// header, so ResetAt stays nil.
func TestComplete_RateLimitHeaders(t *testing.T) {
	setHeaders := func(w http.ResponseWriter) {
		w.Header().Set("x-ratelimit-limit-requests", "200")
		w.Header().Set("x-ratelimit-remaining-requests", "199")
		w.Header().Set("x-ratelimit-limit-tokens", "150000")
		w.Header().Set("x-ratelimit-remaining-tokens", "149000")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setHeaders(w)
		body, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(body, &parsed)
		if parsed["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, strings.Join([]string{
				`data: {"id":"x","model":"m","choices":[{"index":0,"delta":{"content":"ok"}}]}`,
				"",
				`data: {"id":"x","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				"",
				"data: [DONE]",
				"",
			}, "\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	adapter := New("key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	resp, err := adapter.Complete(context.Background(), &llm.Request{
		Model:    "m",
		Messages: []llm.Message{llm.UserMessage("hi")},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	assertMetaRateLimit(t, resp.RateLimit)

	var streamRL *llm.RateLimitInfo
	for evt := range adapter.Stream(context.Background(), &llm.Request{
		Model:    "m",
		Messages: []llm.Message{llm.UserMessage("hi")},
	}) {
		if evt.FullResponse != nil && evt.FullResponse.RateLimit != nil {
			streamRL = evt.FullResponse.RateLimit
		}
		if evt.Type == llm.EventError {
			t.Fatalf("stream error: %v", evt.Err)
		}
	}
	assertMetaRateLimit(t, streamRL)
}

func assertMetaRateLimit(t *testing.T, rl *llm.RateLimitInfo) {
	t.Helper()
	if rl == nil {
		t.Fatal("expected non-nil RateLimitInfo from x-ratelimit-* headers")
	}
	if rl.RequestsLimit == nil || *rl.RequestsLimit != 200 {
		t.Errorf("RequestsLimit = %v, want 200", rl.RequestsLimit)
	}
	if rl.RequestsRemaining == nil || *rl.RequestsRemaining != 199 {
		t.Errorf("RequestsRemaining = %v, want 199", rl.RequestsRemaining)
	}
	if rl.TokensLimit == nil || *rl.TokensLimit != 150000 {
		t.Errorf("TokensLimit = %v, want 150000", rl.TokensLimit)
	}
	if rl.TokensRemaining == nil || *rl.TokensRemaining != 149000 {
		t.Errorf("TokensRemaining = %v, want 149000", rl.TokensRemaining)
	}
	if rl.ResetAt != nil {
		t.Errorf("ResetAt = %v, want nil (no reset header)", rl.ResetAt)
	}
}

func TestCompatRateLimit_AbsentReturnsNil(t *testing.T) {
	if compatRateLimit(http.Header{}) != nil {
		t.Error("expected nil when no rate-limit headers present")
	}
}

// TestComplete_413Classification: a payload_too_large 413 is a non-context
// InvalidRequestError; a 413 with context-length wording stays ContextLengthError.
func TestComplete_413Classification(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantType string
	}{
		{"meta payload_too_large", `{"error":{"message":"payload_too_large: request body too large","type":"invalid_request_error","code":"payload_too_large"}}`, "*llm.InvalidRequestError"},
		{"context length wording", `{"error":{"message":"This model's maximum context length is 8192 tokens","type":"invalid_request_error"}}`, "*llm.ContextLengthError"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()

			adapter := New("key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
			_, err := adapter.Complete(context.Background(), &llm.Request{
				Model:    "m",
				Messages: []llm.Message{llm.UserMessage("hi")},
			})
			if got := fmt.Sprintf("%T", err); got != tt.wantType {
				t.Fatalf("error type = %s, want %s (%v)", got, tt.wantType, err)
			}
			if pe, ok := err.(llm.ProviderErrorInterface); !ok || pe.GetStatusCode() != 413 {
				t.Errorf("expected status 413 provider error, got %v", err)
			}
		})
	}
}

// TestStream_SSEInStreamErrorUnknownCode: an in-stream error whose code Tracker
// doesn't know is retryable, and its text names the code and type, so the log
// shows what the gateway sent (#684).
func TestStream_SSEInStreamErrorUnknownCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, line := range []string{
			`data: {"error":{"message":"scheduler admission timeout","type":"gateway_error","code":"brand_new_code"}}`,
			"",
			`data: [DONE]`,
			"",
		} {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	var streamErr error
	for evt := range adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	}) {
		if evt.Type == llm.EventError && streamErr == nil {
			streamErr = evt.Err
		}
	}

	var pe llm.ProviderErrorInterface
	if !errors.As(streamErr, &pe) || !pe.Retryable() {
		t.Fatalf("expected a retryable provider error, got %T: %v", streamErr, streamErr)
	}
	for _, want := range []string{"scheduler admission timeout", "brand_new_code", "gateway_error"} {
		if !strings.Contains(streamErr.Error(), want) {
			t.Errorf("error %q should contain %q", streamErr.Error(), want)
		}
	}
}

// TestStream_SSEInStreamErrorNumericCode: a numeric code must not stop the
// error chunk from parsing. Otherwise the chunk reads as an empty normal
// chunk, the gateway's message is dropped, and the stream ends as a success.
func TestStream_SSEInStreamErrorNumericCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, line := range []string{
			`data: {"error":{"message":"upstream overloaded","code":500}}`,
			"",
			`data: [DONE]`,
			"",
		} {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	var streamErr error
	for evt := range adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	}) {
		if evt.Type == llm.EventError && streamErr == nil {
			streamErr = evt.Err
		}
	}

	var pe llm.ProviderErrorInterface
	if !errors.As(streamErr, &pe) || !pe.Retryable() {
		t.Fatalf("expected a retryable provider error, got %T: %v", streamErr, streamErr)
	}
	for _, want := range []string{"upstream overloaded", "500"} {
		if !strings.Contains(streamErr.Error(), want) {
			t.Errorf("error %q should contain %q", streamErr.Error(), want)
		}
	}
}

// streamFirstError streams one SSE data payload followed by [DONE] through the
// compat adapter and returns the first EventError's error, or nil.
func streamFirstError(t *testing.T, payload string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", payload)
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	var streamErr error
	for evt := range adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	}) {
		if evt.Type == llm.EventError && streamErr == nil {
			streamErr = evt.Err
		}
	}
	return streamErr
}

// TestStream_SSEInStreamErrorClassification: an in-stream error is classified
// by its type when the code is null, and by HTTP status when the code is one,
// so an auth or bad-request error fails at once, a 402 pauses as billing (#487),
// and a Gemini per-minute 429 stays a retryable rate limit.
func TestStream_SSEInStreamErrorClassification(t *testing.T) {
	tests := []struct {
		name          string
		payload       string
		wantType      string
		wantRetryable bool
		wantBilling   bool
	}{
		{"null code, invalid_request_error type", `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":null}}`, "*llm.InvalidRequestError", false, false},
		{"no code, authentication_error type", `{"error":{"message":"invalid x-api-key","type":"authentication_error"}}`, "*llm.AuthenticationError", false, false},
		{"string 401 (LiteLLM)", `{"error":{"message":"bad key","type":"auth_error","code":"401"}}`, "*llm.AuthenticationError", false, false},
		{"numeric 401", `{"error":{"code":401,"message":"Invalid API key"}}`, "*llm.AuthenticationError", false, false},
		{"numeric 400 (vLLM)", `{"error":{"message":"This model's maximum context length is 4096 tokens","type":"BadRequestError","code":400}}`, "*llm.InvalidRequestError", false, false},
		{"numeric 402 (OpenRouter)", `{"error":{"code":402,"message":"Insufficient credits. Add more using https://openrouter.ai/credits"}}`, "*llm.QuotaExceededError", false, true},
		// LiteLLM reuses the status as a string code and forwards OpenAI's
		// exhausted-quota text: a pause (#487), not a retried rate limit.
		{"string 429 with OpenAI exhaustion text (LiteLLM)", `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"None","code":"429"}}`, "*llm.QuotaExceededError", false, true},
		{"numeric 429 (Gemini per-minute)", `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details. /gemini-api/docs/rate-limits","status":"RESOURCE_EXHAUSTED"}}`, "*llm.RateLimitError", true, false},
		// A numeric or string `status` stands in for a missing code, so an
		// auth failure hard-fails instead of being retried.
		{"status-only 401", `{"error":{"status":401,"detail":"Unauthorized"}}`, "*llm.AuthenticationError", false, false},
		{"message and string status 403", `{"error":{"message":"Forbidden","status":"403"}}`, "*llm.AccessDeniedError", false, false},
		// Gemini's status names, as a code, keep the per-minute 429 retryable.
		{"message and RESOURCE_EXHAUSTED status", `{"error":{"message":"Quota exceeded for metric generate_content_requests","status":"RESOURCE_EXHAUSTED"}}`, "*llm.ServerError", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			streamErr := streamFirstError(t, tt.payload)
			if streamErr == nil {
				t.Fatal("expected an EventError, got none")
			}
			if got := fmt.Sprintf("%T", streamErr); got != tt.wantType {
				t.Fatalf("error type = %s, want %s (%v)", got, tt.wantType, streamErr)
			}
			var pe llm.ProviderErrorInterface
			if !errors.As(streamErr, &pe) || pe.Retryable() != tt.wantRetryable {
				t.Errorf("Retryable mismatch: want %v (%v)", tt.wantRetryable, streamErr)
			}
			if got := llm.IsBillingError(streamErr); got != tt.wantBilling {
				t.Errorf("IsBillingError = %v, want %v", got, tt.wantBilling)
			}
		})
	}
}

// TestStream_SSEInStreamErrorUndecodable: an error chunk whose `error` value
// does not decode as the usual object (a bare string, or a non-string message)
// must still surface as an error. Otherwise it reads as an empty normal chunk
// and the stream ends as a success.
func TestStream_SSEInStreamErrorUndecodable(t *testing.T) {
	tests := []struct {
		name     string
		payload  string
		wantText []string
	}{
		{"string error", `{"error":"Internal server error"}`, []string{"Internal server error"}},
		{"non-string message", `{"error":{"message":["a","b"],"code":"server_error"}}`, []string{"server_error", `["a","b"]`}},
		// An object with none of message/type/code still carries the server's
		// text in other fields; it must not end the stream as a success.
		{"object code", `{"error":{"code":{"a":1}}}`, []string{`{"a":1}`}},
		{"status and details", `{"error":{"status":"INTERNAL","details":[]}}`, []string{"INTERNAL"}},
		{"FastAPI detail", `{"error":{"detail":"scheduler admission timeout"}}`, []string{"scheduler admission timeout"}},
		// A chunk that is not a JSON object at all: Google-style array-wrapped
		// errors and a truncated chunk name the raw payload and are retried,
		// not a bare parse error that fails the node on the first try.
		{"array-wrapped error", `[{"error":{"code":503,"message":"The model is overloaded","status":"UNAVAILABLE"}}]`, []string{"The model is overloaded", `code="503"`}},
		{"truncated error chunk", `{"error":{"message":"upstream reset","code":"server_err`, []string{"upstream reset"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			streamErr := streamFirstError(t, tt.payload)
			if streamErr == nil {
				t.Fatal("expected an EventError, got none")
			}
			var pe llm.ProviderErrorInterface
			if !errors.As(streamErr, &pe) || !pe.Retryable() {
				t.Errorf("expected a retryable provider error, got %T: %v", streamErr, streamErr)
			}
			for _, want := range tt.wantText {
				if !strings.Contains(streamErr.Error(), want) {
					t.Errorf("error %q should contain %q", streamErr.Error(), want)
				}
			}
		})
	}
}

// TestStream_SSEInStreamErrorNotJSONObjectBilling: a chunk that is not a JSON
// object still reaches the classifier, so exhaustion text in it pauses the run
// as billing (#487) instead of failing it as a parse error.
func TestStream_SSEInStreamErrorNotJSONObjectBilling(t *testing.T) {
	streamErr := streamFirstError(t, `[{"error":{"code":429,"message":"insufficient_quota: add credit"}}]`)
	if streamErr == nil {
		t.Fatal("expected an EventError, got none")
	}
	if !llm.IsBillingError(streamErr) {
		t.Errorf("IsBillingError = false, want true (%T: %v)", streamErr, streamErr)
	}
}

// TestStream_SSEEmptyErrorObjectIgnored: an empty or placeholder `error` value
// on a normal chunk is no error, so the chunk's text comes through and the
// stream ends without an EventError. Some servers and proxies serialize "no
// error" as `""`, `false`, `0`, `[]`, `{}`, or an object whose fields are all
// null or empty; failing on those would turn every successful request into a
// retry storm.
func TestStream_SSEEmptyErrorObjectIgnored(t *testing.T) {
	for _, value := range []string{
		`{}`, `""`, `false`, `0`, `[]`,
		`{"message":null,"code":null,"type":null}`,
		`{"message":""}`,
		`{"message":"","code":"","type":"","param":null}`,
	} {
		t.Run(value, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				fmt.Fprintf(w, `data: {"id":"c1","model":"test","error":%s,"choices":[{"index":0,"delta":{"content":"hello"}}]}`+"\n\n", value)
				fmt.Fprint(w, `data: {"id":"c1","model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()

			adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
			var text strings.Builder
			for evt := range adapter.Stream(context.Background(), &llm.Request{
				Model:    "test",
				Messages: []llm.Message{llm.UserMessage("go")},
			}) {
				if evt.Type == llm.EventError {
					t.Fatalf("unexpected EventError: %v", evt.Err)
				}
				if evt.Type == llm.EventTextDelta {
					text.WriteString(evt.Delta)
				}
			}
			if text.String() != "hello" {
				t.Errorf("text = %q, want %q", text.String(), "hello")
			}
		})
	}
}

func TestStream_SSEInStreamErrorWithoutMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		lines := []string{
			`data: {"error":{"type":"rate_limit_error","code":"rate_limit_exceeded"}}`,
			"",
			`data: [DONE]`,
			"",
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
		}
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{
		Model:    "test",
		Messages: []llm.Message{llm.UserMessage("go")},
	})

	var streamErr error
	for evt := range ch {
		if evt.Type == llm.EventError && streamErr == nil {
			streamErr = evt.Err
		}
	}

	if streamErr == nil {
		t.Fatal("expected EventError for message-less in-stream error, got none")
	}
	if !strings.Contains(streamErr.Error(), "rate_limit") {
		t.Errorf("error %q should reference the error code/type", streamErr.Error())
	}
}

// A stream that ends WITHOUT the [DONE] sentinel (clean EOF / proxy FIN /
// mid-stream timeout) is truncated: the deferred finish, usage, and accumulated
// tool-call ends were never flushed. It must surface as an error, not a bogus
// "successful" empty/partial response.
func TestStream_TruncatedBeforeDONE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// A tool-call delta, then the connection just ends — no [DONE].
		fmt.Fprintln(w, `data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read","arguments":"{\"path\":"}}]},"finish_reason":null}]}`)
		fmt.Fprintln(w, "")
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{Model: "test", Messages: []llm.Message{llm.UserMessage("go")}})

	gotError := false
	for evt := range ch {
		if evt.Type == llm.EventError {
			gotError = true
		}
	}
	if !gotError {
		t.Error("a stream ending before [DONE] must surface an EventError (truncated), not a silent success")
	}
}

// TestStream_DoneWithoutFinishReasonFinishes: a server that sends [DONE]
// without a finish_reason or a usage chunk still finished its reply. The
// adapter emits a bare EventFinish, so the traced client path doesn't reject
// the reply as truncated (#701).
func TestStream_DoneWithoutFinishReasonFinishes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, `data: {"id":"c1","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`)
		fmt.Fprintln(w, "")
		fmt.Fprintln(w, "data: [DONE]")
		fmt.Fprintln(w, "")
	}))
	defer srv.Close()

	adapter := New("k", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	ch := adapter.Stream(context.Background(), &llm.Request{Model: "test", Messages: []llm.Message{llm.UserMessage("go")}})

	finishes := 0
	for evt := range ch {
		if evt.Type == llm.EventError {
			t.Fatalf("unexpected stream error: %v", evt.Err)
		}
		if evt.Type == llm.EventFinish {
			finishes++
		}
	}
	if finishes != 1 {
		t.Fatalf("EventFinish count = %d, want 1", finishes)
	}
}
