// ABOUTME: Tests for the codergen handler that invokes Layer 2 agent sessions.
// ABOUTME: Uses a mock Completer to verify session creation, prompt passing, and result capture.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/2389-research/tracker/agent"
	agentexec "github.com/2389-research/tracker/agent/exec"
	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/pipeline"
)

type fakeCompleter struct {
	responseText string
	err          error
}

func (f *fakeCompleter) Complete(ctx context.Context, req *llm.Request) (*llm.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &llm.Response{
		Message:      llm.AssistantMessage(f.responseText),
		FinishReason: llm.FinishReason{Reason: "stop"},
		Usage:        llm.Usage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30},
	}, nil
}

type scriptedCompleter struct {
	responses  []*llm.Response
	index      int
	onComplete func(req *llm.Request)
}

func (s *scriptedCompleter) Complete(ctx context.Context, req *llm.Request) (*llm.Response, error) {
	if s.onComplete != nil {
		s.onComplete(req)
	}
	if s.index >= len(s.responses) {
		return nil, context.DeadlineExceeded
	}
	resp := s.responses[s.index]
	s.index++
	return resp, nil
}

func TestCodergenHandler_PersistsEpisodeSummary(t *testing.T) {
	workdir := t.TempDir()
	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message: llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.ContentPart{{
						Kind: llm.KindToolCall,
						ToolCall: &llm.ToolCallData{
							ID:        "call_1",
							Name:      "read",
							Arguments: json.RawMessage(`{"path":"go.mod"}`),
						},
					}},
				},
				FinishReason: llm.FinishReason{Reason: "tool_calls"},
			},
			{
				Message:      llm.AssistantMessage("done"),
				FinishReason: llm.FinishReason{Reason: "stop"},
			},
		},
	}
	h := NewCodergenHandler(client, workdir)
	h.env = agentexec.NewLocalEnvironment(workdir)
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "inspect repo"},
	}

	outcome, err := h.Execute(context.Background(), node, pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(outcome.ContextUpdates[pipeline.ContextKeyEpisodeSummary]) == "" {
		t.Fatalf("expected %s context update", pipeline.ContextKeyEpisodeSummary)
	}
	if got := outcome.ContextUpdates[pipeline.ContextKeyEpisodeSummaries]; !strings.Contains(got, "read") {
		t.Fatalf("expected %s to include episode data, got %q", pipeline.ContextKeyEpisodeSummaries, got)
	}
}

func TestCodergenHandler_InjectsPriorEpisodeSummaries(t *testing.T) {
	workdir := t.TempDir()
	var captured []llm.Message
	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message:      llm.AssistantMessage("done"),
				FinishReason: llm.FinishReason{Reason: "stop"},
			},
		},
		onComplete: func(req *llm.Request) {
			captured = append(captured, req.Messages...)
		},
	}
	h := NewCodergenHandler(client, workdir)
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "try again"},
	}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyEpisodeSummaries, `["1. read args={\"path\":\"x\"} outcome=fail summary=file missing"]`)

	if _, err := h.Execute(context.Background(), node, pctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	found := false
	for _, msg := range captured {
		if msg.Role == llm.RoleUser && strings.Contains(msg.Text(), "Prior attempts summary") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected prior episodes to be injected; messages=%v", captured)
	}
}

func TestCodergenHandler_CapsEpisodeSummariesGrowth(t *testing.T) {
	workdir := t.TempDir()
	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message: llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.ContentPart{{
						Kind: llm.KindToolCall,
						ToolCall: &llm.ToolCallData{
							ID:        "call_1",
							Name:      "read",
							Arguments: json.RawMessage(`{"path":"go.mod"}`),
						},
					}},
				},
				FinishReason: llm.FinishReason{Reason: "tool_calls"},
			},
			{
				Message:      llm.AssistantMessage("done"),
				FinishReason: llm.FinishReason{Reason: "stop"},
			},
		},
	}
	h := NewCodergenHandler(client, workdir)
	h.env = agentexec.NewLocalEnvironment(workdir)
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "inspect repo"},
	}
	var prior []string
	for i := 1; i <= 20; i++ {
		prior = append(prior, fmt.Sprintf("summary %d", i))
	}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyEpisodeSummaries, agent.SerializeEpisodeSummaries(prior))

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := agent.ParseEpisodeSummaries(outcome.ContextUpdates[pipeline.ContextKeyEpisodeSummaries])
	if len(got) > 8 {
		t.Fatalf("expected capped episode summaries, got %d", len(got))
	}
	if !strings.Contains(got[len(got)-1], "read args=") {
		t.Fatalf("expected latest session summary in capped list, got %#v", got)
	}
}

func TestCodergenHandler_ClearsEpisodeSummaryWhenSessionHasNoEpisodes(t *testing.T) {
	workdir := t.TempDir()
	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message:      llm.AssistantMessage("done"),
				FinishReason: llm.FinishReason{Reason: "stop"},
			},
		},
	}
	h := NewCodergenHandler(client, workdir)
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "no tools needed"},
	}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyEpisodeSummary, "stale summary")
	pctx.Set(pipeline.ContextKeyEpisodeSummaries, `["stale summary"]`)

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := outcome.ContextUpdates[pipeline.ContextKeyEpisodeSummary]; got != "" {
		t.Fatalf("expected %s to be cleared, got %q", pipeline.ContextKeyEpisodeSummary, got)
	}
	if _, ok := outcome.ContextUpdates[pipeline.ContextKeyEpisodeSummaries]; ok {
		t.Fatalf("did not expect %s to be appended when summary is empty", pipeline.ContextKeyEpisodeSummaries)
	}
}

func TestCodergenHandlerName(t *testing.T) {
	h := NewCodergenHandler(nil, "")
	if h.Name() != "codergen" {
		t.Errorf("expected 'codergen', got %q", h.Name())
	}
}

func TestTrackExternalBackendUsageTracksWhenTotalTokensMissing(t *testing.T) {
	tracker := llm.NewTokenTracker()
	h := &CodergenHandler{tokenTracker: tracker}

	h.trackExternalBackendUsage(&ACPBackend{}, llm.Usage{
		InputTokens:  12,
		OutputTokens: 8,
		TotalTokens:  0,
	}, "claude-sonnet-4-5")

	got := tracker.ProviderUsage("acp")
	if got.InputTokens != 12 || got.OutputTokens != 8 {
		t.Fatalf("acp usage = %+v, want input=12 output=8", got)
	}
}

func TestCodergenHandlerMissingPrompt(t *testing.T) {
	client := &fakeCompleter{responseText: "done"}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{}}
	pctx := pipeline.NewPipelineContext()
	_, err := h.Execute(context.Background(), node, pctx)
	if err == nil {
		t.Fatal("expected error for missing prompt")
	}
}

func TestCodergenHandlerSuccess(t *testing.T) {
	client := &fakeCompleter{responseText: "Hello, World!"}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "Write hello world"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected 'success', got %q", outcome.Status)
	}
	// The handler returns last_response via ContextUpdates for the engine
	// to merge, rather than writing directly to pctx.
	lastResp := outcome.ContextUpdates[pipeline.ContextKeyLastResponse]
	if lastResp != "Hello, World!" {
		t.Errorf("expected 'Hello, World!', got %q", lastResp)
	}
}

func TestCodergenHandlerCapturesOutcomeInContext(t *testing.T) {
	client := &fakeCompleter{responseText: "completed task"}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "do something"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.ContextUpdates[pipeline.ContextKeyLastResponse] != "completed task" {
		t.Errorf("expected context update for last_response")
	}
}

func TestCodergenHandlerLLMError(t *testing.T) {
	client := &fakeCompleter{err: context.DeadlineExceeded}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "do something"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("handler should not return error on LLM failure, got: %v", err)
	}
	if outcome.Status != pipeline.OutcomeRetry {
		t.Errorf("expected 'retry', got %q", outcome.Status)
	}
}

// A subscription usage-limit ("usage limit reached, resets at …") is a
// RECOVERABLE pause, not a retry and not a hard fail: it must surface as a
// *pipeline.PauseError with OutcomePausedBilling, carrying the parsed reset time
// so a scheduler can hold the resume until the subscription resets (#590/#591).
func TestCodergenHandlerUsageLimitPausesWithResetTime(t *testing.T) {
	client := &fakeCompleter{err: errors.New("Claude AI usage limit reached. Your limit will reset at 2026-08-24T15:00:00Z")}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "do something"}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err == nil {
		t.Fatalf("expected a PauseError for a usage-limit, got nil (outcome=%q)", outcome.Status)
	}
	var pe *pipeline.PauseError
	if !errors.As(err, &pe) {
		t.Fatalf("expected *pipeline.PauseError, got %T: %v", err, err)
	}
	if pe.Status != pipeline.OutcomePausedBilling {
		t.Errorf("pause status = %q, want %q", pe.Status, pipeline.OutcomePausedBilling)
	}
	want := time.Date(2026, 8, 24, 15, 0, 0, 0, time.UTC)
	if !pe.ResumeAfter.Equal(want) {
		t.Errorf("ResumeAfter = %v, want %v", pe.ResumeAfter, want)
	}
}

// A genuine transient 429 rate limit must STILL retry — the usage-limit routing
// must not divert it into the pause path (retrying a rate limit is correct;
// retrying a usage-limit is not).
func TestCodergenHandlerTransientRateLimitStillRetries(t *testing.T) {
	client := &fakeCompleter{err: llm.ErrorFromStatusCode(429, "rate limit exceeded", "anthropic")}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "do something"}}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("a retryable rate limit must not hard-fail or pause, got: %v", err)
	}
	if outcome.Status != pipeline.OutcomeRetry {
		t.Errorf("expected 'retry' for a transient 429, got %q", outcome.Status)
	}
}

func TestCodergenHandlerConfigurationErrorIsFatal(t *testing.T) {
	cfgErr := &llm.ConfigurationError{SDKError: llm.SDKError{Msg: `unknown provider: "gemini"`}}
	client := &fakeCompleter{err: cfgErr}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "do something"}}
	pctx := pipeline.NewPipelineContext()
	_, err := h.Execute(context.Background(), node, pctx)
	if err == nil {
		t.Fatal("expected hard error for ConfigurationError, got nil")
	}
}

func TestCodergenHandlerAutoStatusSuccess(t *testing.T) {
	client := &fakeCompleter{responseText: "STATUS:success\nAll tests pass."}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "run tests", "auto_status": "true"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected 'success', got %q", outcome.Status)
	}
}

func TestCodergenHandlerAutoStatusFail(t *testing.T) {
	client := &fakeCompleter{responseText: "STATUS:fail\nTests failed."}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "run tests", "auto_status": "true"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected 'fail', got %q", outcome.Status)
	}
}

func TestCodergenHandlerAutoStatusRetry(t *testing.T) {
	client := &fakeCompleter{responseText: "STATUS:retry\nNeed more context."}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "analyze code", "auto_status": "true"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeRetry {
		t.Errorf("expected 'retry', got %q", outcome.Status)
	}
}

func TestCodergenHandlerAutoStatusMultiTurn(t *testing.T) {
	// Simulates a multi-turn agent session where the LLM emits conversational
	// text in early turns and the STATUS: line only in the final turn.
	client := &fakeCompleter{responseText: "I'll fix the failing tests now.\nLet me read the conformance output.\nSTATUS:retry\nSome tests still failing."}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "fix", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "fix failures", "auto_status": "true"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeRetry {
		t.Errorf("expected 'retry' from last STATUS line, got %q", outcome.Status)
	}
}

func TestCodergenHandlerAutoStatusLastWins(t *testing.T) {
	// When multiple STATUS: lines exist, the last one wins.
	client := &fakeCompleter{responseText: "STATUS:success\nFirst pass done.\nSTATUS:retry\nActually needs another pass."}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "fix", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "fix failures", "auto_status": "true"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeRetry {
		t.Errorf("expected 'retry' (last STATUS line wins), got %q", outcome.Status)
	}
}

func TestCodergenHandlerSystemPrompt(t *testing.T) {
	client := &fakeCompleter{responseText: "done"}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "gen", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "do work", "system_prompt": "You are helpful."}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected 'success', got %q", outcome.Status)
	}
}

func TestCodergenHandlerWritesArtifacts(t *testing.T) {
	workdir := t.TempDir()
	client := &fakeCompleter{responseText: "Hello, World!"}
	h := NewCodergenHandler(client, workdir)
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "Write hello world"},
	}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}

	promptBytes, err := os.ReadFile(filepath.Join(workdir, "gen", "prompt.md"))
	if err != nil {
		t.Fatalf("expected prompt artifact: %v", err)
	}
	// #347: the runtime block is prepended; the authored prompt follows it.
	if !strings.HasPrefix(string(promptBytes), "# Runtime\n") || !strings.HasSuffix(string(promptBytes), "Write hello world") {
		t.Fatalf("prompt artifact = %q", string(promptBytes))
	}

	responseBytes, err := os.ReadFile(filepath.Join(workdir, "gen", "response.md"))
	if err != nil {
		t.Fatalf("expected response artifact: %v", err)
	}
	response := string(responseBytes)
	if !containsAll(response, "TURN 1", "TEXT:", "Hello, World!") {
		t.Fatalf("response artifact = %q", response)
	}

	statusBytes, err := os.ReadFile(filepath.Join(workdir, "gen", "status.json"))
	if err != nil {
		t.Fatalf("expected status artifact: %v", err)
	}
	var status map[string]any
	if err := json.Unmarshal(statusBytes, &status); err != nil {
		t.Fatalf("status artifact should be valid json: %v", err)
	}
	if status["outcome"] != string(pipeline.OutcomeSuccess) {
		t.Fatalf("status outcome = %v", status["outcome"])
	}
}

func TestCodergenHandlerForwardsAgentEvents(t *testing.T) {
	workdir := t.TempDir()
	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message: llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.ContentPart{
						{
							Kind: llm.KindToolCall,
							ToolCall: &llm.ToolCallData{
								ID:        "call_1",
								Name:      "read",
								Arguments: json.RawMessage(`{"path":"go.mod"}`),
							},
						},
					},
				},
				FinishReason: llm.FinishReason{Reason: "tool_calls"},
			},
			{
				Message:      llm.AssistantMessage("done"),
				FinishReason: llm.FinishReason{Reason: "stop"},
			},
		},
	}
	h := NewCodergenHandler(client, workdir)

	var got []agent.EventType
	h.eventHandler = agent.EventHandlerFunc(func(evt agent.Event) {
		got = append(got, evt.Type)
	})

	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "inspect repo"},
	}
	pctx := pipeline.NewPipelineContext()

	if _, err := h.Execute(context.Background(), node, pctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !containsAgentEvent(got, agent.EventToolCallStart) {
		t.Fatalf("expected forwarded tool call start event, got %v", got)
	}
	if !containsAgentEvent(got, agent.EventToolCallEnd) {
		t.Fatalf("expected forwarded tool call end event, got %v", got)
	}
}

func containsAgentEvent(events []agent.EventType, want agent.EventType) bool {
	for _, evt := range events {
		if evt == want {
			return true
		}
	}
	return false
}

func TestCodergenHandlerExpandsGoalFromContext(t *testing.T) {
	workdir := t.TempDir()
	client := &fakeCompleter{responseText: "ok"}
	h := NewCodergenHandler(client, workdir)
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "Plan for $goal"},
	}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyGoal, "ship a hello world script")

	_, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	promptBytes, err := os.ReadFile(filepath.Join(workdir, "gen", "prompt.md"))
	if err != nil {
		t.Fatalf("expected prompt artifact: %v", err)
	}
	// #347: the runtime block is prepended; the expanded prompt follows it.
	if !strings.HasSuffix(string(promptBytes), "Plan for ship a hello world script") {
		t.Fatalf("expanded prompt = %q", string(promptBytes))
	}
}

func TestCodergenHandlerWritesTranscriptForToolOnlyRun(t *testing.T) {
	workdir := t.TempDir()
	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message: llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.ContentPart{{
						Kind: llm.KindToolCall,
						ToolCall: &llm.ToolCallData{
							ID:        "call_1",
							Name:      "write",
							Arguments: json.RawMessage(`{"path":"note.txt","content":"hello from tool"}`),
						},
					}},
				},
				FinishReason: llm.FinishReason{Reason: "tool_calls"},
			},
			{
				// A tool-only run: the agent stops with no final text. A real
				// provider stop still reports output tokens, which distinguishes it
				// from the empty-response anomaly (0 content AND 0 output tokens)
				// that must fail loudly (#601).
				Message:      llm.Message{Role: llm.RoleAssistant},
				FinishReason: llm.FinishReason{Reason: "stop"},
				Usage:        llm.Usage{OutputTokens: 1},
			},
		},
	}
	h := NewCodergenHandler(client, workdir)
	h.env = agentexec.NewLocalEnvironment(workdir)
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "create a note"},
	}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("expected success, got %q", outcome.Status)
	}

	written, err := os.ReadFile(filepath.Join(workdir, "note.txt"))
	if err != nil {
		t.Fatalf("expected tool-created file: %v", err)
	}
	if string(written) != "hello from tool" {
		t.Fatalf("tool-created file = %q", string(written))
	}

	responseBytes, err := os.ReadFile(filepath.Join(workdir, "gen", "response.md"))
	if err != nil {
		t.Fatalf("expected response artifact: %v", err)
	}
	response := string(responseBytes)
	if response == "" {
		t.Fatal("expected non-empty response transcript")
	}
	if !containsAll(response,
		"TURN 1",
		"TOOL CALL: write",
		`{"path":"note.txt","content":"hello from tool"}`,
		"TOOL RESULT: write",
		"wrote 15 bytes to note.txt",
	) {
		t.Fatalf("response artifact missing tool transcript:\n%s", response)
	}

	if outcome.ContextUpdates[pipeline.ContextKeyLastResponse] != "" {
		t.Fatalf("expected empty last_response for tool-only run, got %q", outcome.ContextUpdates[pipeline.ContextKeyLastResponse])
	}
}

func TestCodergenHandlerFidelityCompactMode(t *testing.T) {
	workdir := t.TempDir()
	client := &fakeCompleter{responseText: "done"}
	h := NewCodergenHandler(client, workdir, WithGraphAttrs(map[string]string{}))
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "do work", "fidelity": "compact"},
	}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyGoal, "build a widget")
	pctx.Set(pipeline.ContextKeyOutcome, "success")
	pctx.Set(pipeline.ContextKeyLastResponse, "long prior response that should be excluded")

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected success, got %q", outcome.Status)
	}

	// Verify prompt artifact was written with context summary prepended.
	promptBytes, err := os.ReadFile(filepath.Join(workdir, "gen", "prompt.md"))
	if err != nil {
		t.Fatalf("expected prompt artifact: %v", err)
	}
	promptStr := string(promptBytes)

	// Compact mode: should include goal and outcome but NOT last_response.
	if !strings.Contains(promptStr, "Context Summary") {
		t.Errorf("expected context summary header in prompt, got:\n%s", promptStr)
	}
	if !strings.Contains(promptStr, "build a widget") {
		t.Errorf("expected goal in context summary, got:\n%s", promptStr)
	}
	if strings.Contains(promptStr, "long prior response that should be excluded") {
		t.Errorf("compact mode should NOT include last_response in context summary")
	}
}

func TestCodergenHandlerFidelityFullUsesStandardInjection(t *testing.T) {
	workdir := t.TempDir()
	client := &fakeCompleter{responseText: "done"}
	h := NewCodergenHandler(client, workdir, WithGraphAttrs(map[string]string{}))
	node := &pipeline.Node{
		ID:      "gen",
		Shape:   "box",
		Handler: "codergen",
		Attrs:   map[string]string{"prompt": "do work", "fidelity": "full"},
	}
	pctx := pipeline.NewPipelineContext()
	pctx.Set(pipeline.ContextKeyLastResponse, "prior output")

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("expected success, got %q", outcome.Status)
	}

	// Full fidelity: should use standard InjectPipelineContext, not context summary.
	promptBytes, err := os.ReadFile(filepath.Join(workdir, "gen", "prompt.md"))
	if err != nil {
		t.Fatalf("expected prompt artifact: %v", err)
	}
	promptStr := string(promptBytes)

	if strings.Contains(promptStr, "Context Summary") {
		t.Errorf("full fidelity should NOT have Context Summary header")
	}
	if !strings.Contains(promptStr, "prior output") {
		t.Errorf("full fidelity should include prior output via standard injection")
	}
}

func TestBuildConfig_CacheToolResults_FromGraphAttrs(t *testing.T) {
	h := &CodergenHandler{
		graphAttrs: map[string]string{"cache_tool_results": "true"},
	}
	node := &pipeline.Node{
		ID:    "test",
		Attrs: map[string]string{},
	}
	config := h.buildConfig(node)
	if !config.CacheToolResults {
		t.Error("expected CacheToolResults=true from graph attrs")
	}
}

func TestBuildConfig_CacheToolResults_NodeOverridesGraph(t *testing.T) {
	h := &CodergenHandler{
		graphAttrs: map[string]string{"cache_tool_results": "true"},
	}
	node := &pipeline.Node{
		ID:    "test",
		Attrs: map[string]string{"cache_tool_results": "false"},
	}
	config := h.buildConfig(node)
	if config.CacheToolResults {
		t.Error("expected CacheToolResults=false (node override)")
	}
}

func TestBuildConfig_CacheToolResults_DefaultFalse(t *testing.T) {
	h := &CodergenHandler{}
	node := &pipeline.Node{
		ID:    "test",
		Attrs: map[string]string{},
	}
	config := h.buildConfig(node)
	if config.CacheToolResults {
		t.Error("expected CacheToolResults=false by default")
	}
}

func TestBuildConfig_PlanBeforeExecute_FromNodeAttr(t *testing.T) {
	h := &CodergenHandler{}
	node := &pipeline.Node{
		ID:    "test",
		Attrs: map[string]string{"plan_before_execute": "true"},
	}
	config := h.buildConfig(node)
	if !config.PlanBeforeExecute {
		t.Error("expected PlanBeforeExecute=true from node attr plan_before_execute")
	}
}

func TestBuildConfig_PlanBeforeExecute_FromPlanAlias(t *testing.T) {
	h := &CodergenHandler{}
	node := &pipeline.Node{
		ID:    "test",
		Attrs: map[string]string{"plan": "true"},
	}
	config := h.buildConfig(node)
	if !config.PlanBeforeExecute {
		t.Error("expected PlanBeforeExecute=true from node attr plan")
	}
}

func TestBuildConfig_PlanBeforeExecute_ExplicitKeyBeatsAlias(t *testing.T) {
	h := &CodergenHandler{}
	node := &pipeline.Node{
		ID: "test",
		Attrs: map[string]string{
			"plan_before_execute": "false",
			"plan":                "true",
		},
	}
	config := h.buildConfig(node)
	if config.PlanBeforeExecute {
		t.Error("expected plan_before_execute to take precedence over plan alias")
	}
}

func TestParseClaudeCodeToolAttrsAllowed(t *testing.T) {
	node := &pipeline.Node{
		ID: "test",
		Attrs: map[string]string{
			"allowed_tools": "Read,Write",
		},
	}
	ccCfg := &pipeline.ClaudeCodeConfig{}
	if err := parseClaudeCodeToolAttrs(node, ccCfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ccCfg.AllowedTools) != 2 {
		t.Errorf("expected 2 allowed tools, got %d", len(ccCfg.AllowedTools))
	}
}

func TestParseClaudeCodeToolAttrsBothFails(t *testing.T) {
	node := &pipeline.Node{
		ID: "test",
		Attrs: map[string]string{
			"allowed_tools":    "Read,Write",
			"disallowed_tools": "Bash",
		},
	}
	ccCfg := &pipeline.ClaudeCodeConfig{}
	err := parseClaudeCodeToolAttrs(node, ccCfg)
	if err == nil {
		t.Fatal("expected error when both allowed and disallowed tools are set")
	}
}

func TestParseClaudeCodeBudgetAttrs(t *testing.T) {
	node := &pipeline.Node{
		ID: "test",
		Attrs: map[string]string{
			"max_budget_usd":  "5.50",
			"permission_mode": "plan",
		},
	}
	ccCfg := &pipeline.ClaudeCodeConfig{}
	if err := parseClaudeCodeBudgetAttrs(node, ccCfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ccCfg.MaxBudgetUSD != 5.50 {
		t.Errorf("expected budget 5.50, got %f", ccCfg.MaxBudgetUSD)
	}
	if ccCfg.PermissionMode != pipeline.PermissionPlan {
		t.Errorf("expected plan mode, got %q", ccCfg.PermissionMode)
	}
}

func TestParseClaudeCodeBudgetAttrsInvalid(t *testing.T) {
	node := &pipeline.Node{
		ID:    "test",
		Attrs: map[string]string{"max_budget_usd": "not-a-number"},
	}
	ccCfg := &pipeline.ClaudeCodeConfig{}
	if err := parseClaudeCodeBudgetAttrs(node, ccCfg); err == nil {
		t.Fatal("expected error for invalid budget")
	}
}

func TestParseClaudeCodeBudgetAttrsInvalidPermission(t *testing.T) {
	node := &pipeline.Node{
		ID:    "test",
		Attrs: map[string]string{"permission_mode": "yolo"},
	}
	ccCfg := &pipeline.ClaudeCodeConfig{}
	if err := parseClaudeCodeBudgetAttrs(node, ccCfg); err == nil {
		t.Fatal("expected error for invalid permission mode")
	}
}

// TestBuildClaudeCodeConfig is in backend_claudecode_test.go (more comprehensive version).

func TestWithRegistryOptions(t *testing.T) {
	// Test that With* option functions set config fields correctly.
	cfg := &registryConfig{}

	WithLLMClient(nil, "/tmp")(cfg)
	if cfg.workingDir != "/tmp" {
		t.Errorf("expected workingDir /tmp, got %q", cfg.workingDir)
	}

	WithDefaultBackend("claude-code")(cfg)
	if cfg.defaultBackend != "claude-code" {
		t.Errorf("expected defaultBackend claude-code, got %q", cfg.defaultBackend)
	}

	WithSubgraphs(map[string]*pipeline.Graph{"sub": nil})(cfg)
	if len(cfg.subgraphs) != 1 {
		t.Errorf("expected 1 subgraph, got %d", len(cfg.subgraphs))
	}

	WithInterviewer(nil, nil)(cfg)
	// Just verifying it doesn't panic.

	WithAgentEventHandler(nil)(cfg)
	WithPipelineEventHandler(nil)(cfg)
	WithExecEnvironment(nil)(cfg)
}

func TestCodergenHandler_WritesPerNodeResponse(t *testing.T) {
	client := &fakeCompleter{responseText: "per-node output"}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{ID: "mynode", Shape: "box", Handler: "codergen", Attrs: map[string]string{"prompt": "test"}}
	pctx := pipeline.NewPipelineContext()
	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.ContextUpdates[pipeline.ContextKeyLastResponse] != "per-node output" {
		t.Errorf("last_response = %q, want %q", outcome.ContextUpdates[pipeline.ContextKeyLastResponse], "per-node output")
	}
	perNodeKey := pipeline.ContextKeyResponsePrefix + "mynode"
	if outcome.ContextUpdates[perNodeKey] != "per-node output" {
		t.Errorf("%s = %q, want %q", perNodeKey, outcome.ContextUpdates[perNodeKey], "per-node output")
	}
}

func TestCodergenHandler_DeclaredWritesExtracted(t *testing.T) {
	client := &fakeCompleter{responseText: `{"milestone_id":"m1","files":["a.go"]}`}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{
		ID:      "planner",
		Shape:   "box",
		Handler: "codergen",
		Attrs: map[string]string{
			"prompt": "test",
			"writes": "milestone_id,files",
		},
	}

	outcome, err := h.Execute(context.Background(), node, pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Fatalf("status = %q, want success", outcome.Status)
	}
	if got := outcome.ContextUpdates["milestone_id"]; got != "m1" {
		t.Fatalf("milestone_id = %q, want m1", got)
	}
	if got := outcome.ContextUpdates["files"]; got != `["a.go"]` {
		t.Fatalf("files = %q, want [\"a.go\"]", got)
	}
}

func TestCodergenHandler_DeclaredWritesMissingKeyFails(t *testing.T) {
	client := &fakeCompleter{responseText: `{"milestone_id":"m1"}`}
	h := NewCodergenHandler(client, t.TempDir())
	node := &pipeline.Node{
		ID:      "planner",
		Shape:   "box",
		Handler: "codergen",
		Attrs: map[string]string{
			"prompt": "test",
			"writes": "milestone_id,files",
		},
	}

	outcome, err := h.Execute(context.Background(), node, pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Fatalf("status = %q, want fail", outcome.Status)
	}
	if outcome.ContextUpdates[contextKeyWritesError] == "" {
		t.Fatal("expected writes_error to be set")
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

func TestParseAutoStatus_CaseInsensitive(t *testing.T) {
	tests := []struct {
		input string
		want  pipeline.TerminalStatus
	}{
		{"STATUS: Success\nDone.", pipeline.OutcomeSuccess},
		{"STATUS: FAIL\nBroken.", pipeline.OutcomeFail},
		{"STATUS: Retry\nNeed more.", pipeline.OutcomeRetry},
		{"STATUS: SUCCESS\nAll good.", pipeline.OutcomeSuccess},
	}
	for _, tt := range tests {
		got, _ := parseAutoStatus(tt.input)
		if got != tt.want {
			t.Errorf("parseAutoStatus(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestParseAutoStatus_SkipsCodeBlock(t *testing.T) {
	input := "Here is how to set status:\n```\nSTATUS:fail\n```\nSTATUS:success\nDone."
	got, _ := parseAutoStatus(input)
	if got != pipeline.OutcomeSuccess {
		t.Errorf("parseAutoStatus with code block = %q, want %q", got, pipeline.OutcomeSuccess)
	}
}

func TestParseAutoStatus_OnlyCodeBlockDefaultsToSuccess(t *testing.T) {
	input := "Some output.\n```\nSTATUS:fail\n```\nNo real status here."
	got, _ := parseAutoStatus(input)
	if got != pipeline.OutcomeSuccess {
		t.Errorf("parseAutoStatus code-block-only = %q, want %q", got, pipeline.OutcomeSuccess)
	}
}

// alwaysToolCallCompleter returns a tool call on every turn, forcing the agent
// to exhaust its turn limit without stopping naturally.
type alwaysToolCallCompleter struct {
	turn int
}

func (c *alwaysToolCallCompleter) Complete(ctx context.Context, req *llm.Request) (*llm.Response, error) {
	c.turn++
	return &llm.Response{
		Message: llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.ContentPart{
				{Kind: llm.KindText, Text: "I'm still working on it..."},
				{
					Kind: llm.KindToolCall,
					ToolCall: &llm.ToolCallData{
						ID:        fmt.Sprintf("call_%d", c.turn),
						Name:      "read",
						Arguments: json.RawMessage(`{"path":"go.mod"}`),
					},
				},
			},
		},
		FinishReason: llm.FinishReason{Reason: "tool_calls"},
		Usage:        llm.Usage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30},
	}, nil
}

func TestCodergenHandlerMaxTurnsExhaustedIsFail(t *testing.T) {
	workdir := t.TempDir()
	client := &alwaysToolCallCompleter{}
	h := NewCodergenHandler(client, workdir)

	node := &pipeline.Node{
		ID:      "busy_agent",
		Shape:   "box",
		Handler: "codergen",
		Attrs: map[string]string{
			"prompt":    "Build the auth screens",
			"max_turns": "3",
		},
	}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected outcome %q when agent exhausts turn limit, got %q",
			pipeline.OutcomeFail, outcome.Status)
	}

	// The turn_limit_msg context update should explain what happened.
	msg := outcome.ContextUpdates[pipeline.ContextKeyTurnLimitMsg]
	if !strings.Contains(msg, "turn limit") {
		t.Errorf("expected turn_limit_msg to mention turn limit, got %q", msg)
	}

	// last_response preserves whatever the collector captured (may be empty
	// when agent only produced tool calls with no standalone text output).

	// Diagnostic context should be present with correct value.
	if outcome.ContextUpdates["last_turns"] != "3" {
		t.Errorf("expected last_turns to be %q, got %q", "3", outcome.ContextUpdates["last_turns"])
	}

	// turn_limit_msg must NOT be present on normal success outcomes, only failures.
	// This test exercises the failure path; the success test below verifies absence.
}

func TestCodergenHandlerMaxTurnsWithAutoStatus_BreachIgnoresAutoStatus(t *testing.T) {
	// #303: auto_status MUST NOT manufacture success on a turn-limit breach.
	// Here the agent emits STATUS:success but then keeps making tool calls and
	// exhausts its turn budget — a stale/unreliable success claim. Under the
	// graduated guard (default policy) with no explicit verify_command, the
	// breach verify is NotRun, so the breach classifies to operator_decision
	// and the outcome is FAIL — never a silent advance past unverified work.
	// (Previously auto_status overrode this to success; that hole is closed.)
	workdir := t.TempDir()

	// Both responses include tool calls, so with max_turns=2 the agent
	// exhausts its turn limit. But the second response includes STATUS:success.
	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message: llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.ContentPart{
						{Kind: llm.KindText, Text: "working..."},
						{Kind: llm.KindToolCall, ToolCall: &llm.ToolCallData{ID: "c1", Name: "read", Arguments: json.RawMessage(`{"path":"go.mod"}`)}},
					},
				},
				FinishReason: llm.FinishReason{Reason: "tool_calls"},
				Usage:        llm.Usage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30},
			},
			{
				Message: llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.ContentPart{
						{Kind: llm.KindText, Text: "STATUS:success\nAll done."},
						{Kind: llm.KindToolCall, ToolCall: &llm.ToolCallData{ID: "c2", Name: "read", Arguments: json.RawMessage(`{"path":"go.mod"}`)}},
					},
				},
				FinishReason: llm.FinishReason{Reason: "tool_calls"},
				Usage:        llm.Usage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30},
			},
		},
	}
	h := NewCodergenHandler(client, workdir)
	node := &pipeline.Node{
		ID:      "agent_with_status",
		Shape:   "box",
		Handler: "codergen",
		Attrs: map[string]string{
			"prompt":      "Build the thing",
			"max_turns":   "2",
			"auto_status": "true",
		},
	}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected outcome %q (auto_status must not rescue a breach), got %q",
			pipeline.OutcomeFail, outcome.Status)
	}

	// The breach is classified for routing: no explicit verify command → NotRun
	// → operator_decision (steady progress, non-green).
	if got := outcome.ContextUpdates[pipeline.ContextKeyTurnBreachClass]; got != pipeline.TurnBreachClassOperatorDecision {
		t.Errorf("turn_breach_class = %q, want operator_decision", got)
	}

	// turn_limit_msg is still set (MaxTurnsUsed was true) for diagnostics.
	if outcome.ContextUpdates[pipeline.ContextKeyTurnLimitMsg] == "" {
		t.Error("expected turn_limit_msg to be set for diagnostics on a breach")
	}
}

func TestCodergenHandlerMaxTurnsWithAutoStatusFail(t *testing.T) {
	// When auto_status is true and the agent emitted STATUS:fail on its
	// final text-only response, the outcome should be OutcomeFail.
	//
	// Note: auto_status only sees text from EventTextDelta, which is only
	// emitted on turns without tool calls. When an agent exhausts turns
	// entirely via tool calls, auto_status can't see the STATUS line.
	// This test exercises the realistic case: agent does tool work, then
	// emits a final STATUS:fail text response that stops the session.
	workdir := t.TempDir()

	client := &scriptedCompleter{
		responses: []*llm.Response{
			{
				Message: llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.ContentPart{
						{Kind: llm.KindText, Text: "working on it..."},
						{Kind: llm.KindToolCall, ToolCall: &llm.ToolCallData{ID: "c1", Name: "read", Arguments: json.RawMessage(`{"path":"go.mod"}`)}},
					},
				},
				FinishReason: llm.FinishReason{Reason: "tool_calls"},
				Usage:        llm.Usage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30},
			},
			{
				Message: llm.Message{
					Role:    llm.RoleAssistant,
					Content: []llm.ContentPart{{Kind: llm.KindText, Text: "STATUS:fail\nCould not complete the task."}},
				},
				FinishReason: llm.FinishReason{Reason: "end_turn"},
				Usage:        llm.Usage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30},
			},
		},
	}
	h := NewCodergenHandler(client, workdir)
	node := &pipeline.Node{
		ID:      "agent_fail_status",
		Shape:   "box",
		Handler: "codergen",
		Attrs: map[string]string{
			"prompt":      "Build the thing",
			"max_turns":   "3",
			"auto_status": "true",
		},
	}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected outcome %q when auto_status emits fail, got %q",
			pipeline.OutcomeFail, outcome.Status)
	}

	// Agent stopped naturally (text-only response), so no turn_limit_msg.
	if outcome.ContextUpdates[pipeline.ContextKeyTurnLimitMsg] != "" {
		t.Error("expected no turn_limit_msg when agent stops naturally with STATUS:fail")
	}
}

func TestCodergenHandlerLoopDetectedMessage(t *testing.T) {
	// When the agent enters a tool call loop, the turn_limit_msg should
	// mention "tool call loop" rather than "turn limit".
	workdir := t.TempDir()

	// Use alwaysToolCallCompleter with identical tool calls on every turn.
	// The agent's loop detection threshold defaults to 10, so max_turns=12
	// gives enough turns for the loop detector to trigger.
	client := &alwaysToolCallCompleter{}
	h := NewCodergenHandler(client, workdir)

	node := &pipeline.Node{
		ID:      "loop_agent",
		Shape:   "box",
		Handler: "codergen",
		Attrs: map[string]string{
			"prompt":    "Build something",
			"max_turns": "12",
		},
	}
	pctx := pipeline.NewPipelineContext()

	outcome, err := h.Execute(context.Background(), node, pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("expected outcome %q for loop-detected agent, got %q",
			pipeline.OutcomeFail, outcome.Status)
	}

	msg := outcome.ContextUpdates[pipeline.ContextKeyTurnLimitMsg]
	if !strings.Contains(msg, "tool call loop") {
		t.Errorf("expected turn_limit_msg to mention 'tool call loop', got %q", msg)
	}
	if strings.Contains(msg, "turn limit") {
		t.Errorf("loop-detected message should NOT mention 'turn limit', got %q", msg)
	}
}

// TestParseAutoStatus_V3FailFirstContract locks in the parser behavior
// that Gap 7 design v3 §4.7 depends on: agent emits STATUS:fail first
// and only flips to STATUS:success at the end if every check passed.
// If parseAutoStatus's last-wins semantics changes, this contract breaks
// and Gap 7's check becomes fail-open (the original bug shape).
func TestParseAutoStatus_V3FailFirstContract(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		expect pipeline.TerminalStatus
	}{
		{
			name: "agent completes all checks: terminal success wins",
			input: "STATUS:fail\n" +
				"Default fail per Gap 7 §4.7 contract.\n" +
				"... full enumeration ...\n" +
				"All checks passed.\n" +
				"STATUS:success",
			expect: pipeline.OutcomeSuccess,
		},
		{
			name: "agent gives up mid-check: only initial fail remains",
			input: "STATUS:fail\n" +
				"Default fail per Gap 7 §4.7 contract.\n" +
				"... partial enumeration, ran out of context ...",
			expect: pipeline.OutcomeFail,
		},
		{
			name:   "agent emits no STATUS line at all (legacy default)",
			input:  "Some narrative without any STATUS marker.",
			expect: pipeline.OutcomeSuccess,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := parseAutoStatus(tc.input)
			if got != tc.expect {
				t.Fatalf("parseAutoStatus = %v, want %v", got, tc.expect)
			}
		})
	}
}

// TestParseAutoStatus_Gap5_1_AuditedShapes covers the LLM-emitted STATUS-line
// variations the original #233 audit named as parser misses:
// `**STATUS: fail**` (markdown bold) and `STATUS: FAIL` (uppercase value).
// Plus adjacent shapes that exercise the same parsing seams: italic, value-
// only bold, leading/trailing whitespace, mid-response position.
//
// Discipline: these tests MUST go RED before they go GREEN if the parser
// is changing semantics. Tests that go GREEN on first run document existing
// behavior — flagged inline.
//
// Locked semantics from TestParseAutoStatus_V3FailFirstContract that this
// test must NOT break: (a) last-line-wins, (b) default success on no STATUS.
//
// Issue: github.com/2389-research/tracker#233 Gap 5.1.
func TestParseAutoStatus_Gap5_1_AuditedShapes(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		expect pipeline.TerminalStatus
		note   string
	}{
		// --- The two shapes the audit named ---
		{
			name:   "bold full-line: **STATUS: fail**",
			input:  "**STATUS: fail**",
			expect: pipeline.OutcomeFail,
			note:   "RED→GREEN: parser pre-Gap-5.1 rejects because HasPrefix('**STATUS:', 'STATUS:') is false. Audit-named regression.",
		},
		{
			name:   "uppercase value: STATUS: FAIL",
			input:  "STATUS: FAIL",
			expect: pipeline.OutcomeFail,
			note:   "GREEN-on-first-run: parser already lowercases the value via strings.ToLower — pin existing behavior. Audit's uppercase claim may have predated the lower-case normalization.",
		},

		// --- Variations on the bold shape (incidental coverage from same fix) ---
		{
			name:   "bold no space: **STATUS:fail**",
			input:  "**STATUS:fail**",
			expect: pipeline.OutcomeFail,
			note:   "RED→GREEN: same surrounding-emphasis miss as audit-named case.",
		},
		{
			name:   "italic full-line: *STATUS: fail*",
			input:  "*STATUS: fail*",
			expect: pipeline.OutcomeFail,
			note:   "RED→GREEN: same shape as bold; LLMs sometimes italicize for emphasis instead.",
		},
		{
			name:   "bold value only: STATUS: **fail**",
			input:  "STATUS: **fail**",
			expect: pipeline.OutcomeFail,
			note:   "RED→GREEN: prefix matches, but value 'fail' is wrapped in '**' so the switch falls through.",
		},
		{
			name:   "bold success: **STATUS: success**",
			input:  "**STATUS: success**",
			expect: pipeline.OutcomeSuccess,
			note:   "RED→GREEN: success value via the same emphasis shape (verifies the fix isn't fail-specific).",
		},

		// --- Position + whitespace variants (mostly GREEN-on-first-run) ---
		{
			name: "mid-response bold STATUS line surrounded by prose",
			input: "I have completed the enumeration.\n" +
				"Several interface methods lack production callers.\n" +
				"**STATUS: fail**\n" +
				"Recommend escalating to human review.",
			expect: pipeline.OutcomeFail,
			note:   "RED→GREEN: parser scans every non-fenced line so position is fine, but bold formatting still trips the prefix check.",
		},
		{
			name:   "trailing whitespace: STATUS:fail   ",
			input:  "STATUS:fail   ",
			expect: pipeline.OutcomeFail,
			note:   "GREEN-on-first-run: parseStatusLine trims the value via strings.TrimSpace — pin existing behavior.",
		},
		{
			name:   "leading whitespace on line: '   STATUS:fail'",
			input:  "   STATUS:fail",
			expect: pipeline.OutcomeFail,
			note:   "GREEN-on-first-run: parseAutoStatus trims each line before parseStatusLine — pin existing behavior.",
		},

		// --- Last-wins invariant must survive the emphasis-handling change ---
		{
			name: "last-wins still holds with bold mid-response",
			input: "**STATUS: fail**\n" +
				"... agent recovers and continues ...\n" +
				"STATUS:success",
			expect: pipeline.OutcomeSuccess,
			note:   "Locked semantics: last-line-wins. The bold fail mid-response must not override a clean terminal success.",
		},
		{
			name: "last-wins with bold terminal",
			input: "STATUS:fail\n" +
				"... checks ran ...\n" +
				"**STATUS: success**",
			expect: pipeline.OutcomeSuccess,
			note:   "RED→GREEN: terminal bold success must override the early plain fail (Gap 7 inverted-contract case wearing bold).",
		},

		// --- Edge cases that should stay misses (NOT a regression to fix) ---
		{
			name:   "code-fence-wrapped bold STATUS stays ignored",
			input:  "```text\n**STATUS: success**\n```",
			expect: pipeline.OutcomeSuccess,
			note:   "Behavior pinned: lines inside ``` fences are skipped regardless of emphasis. The default-success on no-STATUS-found rule applies. Locked from TestParseAutoStatus_V3FailFirstContract.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := parseAutoStatus(tc.input)
			if got != tc.expect {
				t.Errorf("parseAutoStatus(%q) = %q; want %q\n  note: %s", tc.input, got, tc.expect, tc.note)
			}
		})
	}
}

// #B: handleRunError must hard-fail a backendFatalError (claude-code auth/budget/
// OOM), not route it to the default retry path — retrying a dead credential
// burns the global restart budget.
func TestHandleRunError_BackendFatalNotRetried(t *testing.T) {
	h := &CodergenHandler{}
	node := &pipeline.Node{ID: "n"}
	fatal := &backendFatalError{err: fmt.Errorf("claude CLI failed (exit 1, outcome=fail): Invalid API key · Please run /login")}

	outcome, err := h.handleRunError(fatal, node, "prompt", "", agent.SessionResult{}, nil, nil)
	if err == nil {
		t.Fatal("a backend fatal (auth) must return a hard error, not a nil-error retry outcome")
	}
	if outcome.Status == pipeline.OutcomeRetry {
		t.Errorf("outcome.Status = %q, want a non-retry fatal", outcome.Status)
	}
}

func TestApplyOnPermissionDenial(t *testing.T) {
	parse := func(raw string) (pipeline.PermissionDenialAction, error) {
		node := &pipeline.Node{ID: "test", Attrs: map[string]string{}}
		if raw != "" {
			node.Attrs["on_permission_denial"] = raw
		}
		ccCfg := &pipeline.ClaudeCodeConfig{}
		err := applyOnPermissionDenial(node, ccCfg)
		return ccCfg.OnPermissionDenial, err
	}

	got, err := parse("warn")
	if err != nil || got != pipeline.PermissionDenialWarn {
		t.Errorf("warn: got %q, err %v", got, err)
	}
	got, err = parse("fail")
	if err != nil || got != pipeline.PermissionDenialFail {
		t.Errorf("fail: got %q, err %v", got, err)
	}
	if got, err = parse(""); err != nil || got != "" {
		t.Errorf("absent: got %q, err %v; want zero value left to the default", got, err)
	}
	for _, bad := range []string{"Warn", "yolo", "warn "} {
		if _, err := parse(bad); err == nil {
			t.Errorf("invalid %q should be rejected", bad)
		}
	}
}

func TestBuildClaudeCodeConfigOnPermissionDenial(t *testing.T) {
	h := NewCodergenHandler(nil, t.TempDir())

	absent, err := h.buildClaudeCodeConfig(&pipeline.Node{ID: "n", Attrs: map[string]string{}})
	if err != nil {
		t.Fatalf("absent attr: %v", err)
	}
	if absent.OnPermissionDenial != pipeline.PermissionDenialFail {
		t.Errorf("absent attr: OnPermissionDenial = %q, want fail default", absent.OnPermissionDenial)
	}

	warn, err := h.buildClaudeCodeConfig(&pipeline.Node{ID: "n", Attrs: map[string]string{"on_permission_denial": "warn"}})
	if err != nil {
		t.Fatalf("warn attr: %v", err)
	}
	if warn.OnPermissionDenial != pipeline.PermissionDenialWarn {
		t.Errorf("warn attr: OnPermissionDenial = %q, want warn", warn.OnPermissionDenial)
	}

	if _, err := h.buildClaudeCodeConfig(&pipeline.Node{ID: "n", Attrs: map[string]string{"on_permission_denial": "yolo"}}); err == nil {
		t.Error("invalid on_permission_denial must fail the node config")
	}
}
