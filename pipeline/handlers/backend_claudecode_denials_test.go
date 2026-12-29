// ABOUTME: Tests for Claude Code permission denials (#676): parsing real NDJSON,
// ABOUTME: failing a node only when it did not ask for refusals, and the routable fail outcome.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/2389-research/tracker/agent"
	"github.com/2389-research/tracker/pipeline"
)

// Lines captured from Claude Code 2.1.300 refusing a Bash call under
// bypassPermissions with --disallowedTools "Bash(date:*)", trimmed to the
// fields Tracker reads.
const (
	realDeniedToolUse = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_012Q","name":"Bash","input":{"command":"date > out.txt"}}]}}`
	realDeniedResult  = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"Permission to use Bash with command date > out.txt has been denied.","is_error":true,"tool_use_id":"toolu_012Q"}]},"parent_tool_use_id":null}`
	realDenialsResult = `{"type":"result","subtype":"success","is_error":false,"num_turns":2,"result":"I didn't run it because permission to use the Bash tool was denied.","permission_denials":[{"tool_name":"Bash","tool_use_id":"toolu_012Q","tool_input":{"command":"date > out.txt","description":"Write current date to out.txt"}}],"usage":{"input_tokens":10,"output_tokens":20}}`
)

// Claude Code nests a user message's tool_result blocks under message.content.
// Before #676 the parser read only a top-level content field, so every
// claude-code tool result (output and error alike) was dropped.
func TestParseNDJSONToolResult_NestedMessageContent(t *testing.T) {
	state := &runState{toolUseIDs: map[string]string{}}
	parseMessage(json.RawMessage(realDeniedToolUse), state)
	events := parseMessage(json.RawMessage(realDeniedResult), state)

	if len(events) != 1 || events[0].Type != agent.EventToolCallEnd {
		t.Fatalf("events = %+v, want one EventToolCallEnd", events)
	}
	if events[0].ToolName != "Bash" {
		t.Errorf("ToolName = %q, want Bash", events[0].ToolName)
	}
	if !strings.Contains(events[0].ToolError, "has been denied") {
		t.Errorf("ToolError = %q, want the denial text", events[0].ToolError)
	}
}

func TestStoreResult_RecordsPermissionDenials(t *testing.T) {
	state := &runState{toolUseIDs: map[string]string{}}
	parseMessage(json.RawMessage(realDenialsResult), state)

	if len(state.permissionDenials) != 1 {
		t.Fatalf("permissionDenials = %+v, want 1", state.permissionDenials)
	}
	d := state.permissionDenials[0]
	if d.ToolName != "Bash" || !strings.Contains(string(d.ToolInput), "date > out.txt") {
		t.Errorf("denial = %+v, want Bash with its input", d)
	}
}

func TestRefusalsExpected(t *testing.T) {
	bypass := func(mut func(*pipeline.ClaudeCodeConfig)) pipeline.AgentRunConfig {
		cc := &pipeline.ClaudeCodeConfig{PermissionMode: pipeline.PermissionBypassPermissions}
		if mut != nil {
			mut(cc)
		}
		return pipeline.AgentRunConfig{Extra: cc}
	}
	cases := []struct {
		name string
		cfg  pipeline.AgentRunConfig
		want bool
	}{
		{"default bypass, no tool lists", bypass(nil), false},
		{"disallowed tools", bypass(func(c *pipeline.ClaudeCodeConfig) { c.DisallowedTools = []string{"Bash(rm:*)"} }), true},
		// --allowedTools only pre-approves calls; it never refuses one, so it
		// must not mask a refusal the node did not ask for.
		{"allowed tools", bypass(func(c *pipeline.ClaudeCodeConfig) { c.AllowedTools = []string{"Read"} }), false},
		{"acceptEdits", bypass(func(c *pipeline.ClaudeCodeConfig) { c.PermissionMode = pipeline.PermissionAcceptEdits }), true},
		{"plan", bypass(func(c *pipeline.ClaudeCodeConfig) { c.PermissionMode = pipeline.PermissionPlan }), true},
		{"tool_access", pipeline.AgentRunConfig{ToolAccess: "read-only", Extra: &pipeline.ClaudeCodeConfig{PermissionMode: pipeline.PermissionBypassPermissions}}, true},
		{"no claude-code config (claude's own default mode)", pipeline.AgentRunConfig{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := refusalsExpected(c.cfg); got != c.want {
				t.Errorf("refusalsExpected = %v, want %v", got, c.want)
			}
		})
	}
}

// fakeClaude writes a claude stand-in that prints lines and exits 0.
func fakeClaude(t *testing.T, lines ...string) *ClaudeCodeBackend {
	t.Helper()
	script := filepath.Join(t.TempDir(), "claude-fake")
	body := "#!/bin/sh\ncat <<'EOF'\n" + strings.Join(lines, "\n") + "\nEOF\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("writing fake claude: %v", err)
	}
	return &ClaudeCodeBackend{claudePath: script}
}

func TestClaudeCodeRun_UnaskedDenialIsAnError(t *testing.T) {
	b := fakeClaude(t, realDeniedToolUse, realDeniedResult, realDenialsResult)
	cfg := pipeline.AgentRunConfig{Prompt: "go", Extra: &pipeline.ClaudeCodeConfig{PermissionMode: pipeline.PermissionBypassPermissions}}

	var ends int
	res, err := b.Run(context.Background(), cfg, func(e agent.Event) {
		if e.Type == agent.EventToolCallEnd && e.ToolError != "" {
			ends++
		}
	})
	var denied *permissionDeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("err = %v (%T), want *permissionDeniedError", err, err)
	}
	if !strings.Contains(err.Error(), "Bash") || !strings.Contains(err.Error(), "date > out.txt") {
		t.Errorf("error %q should name the refused tool and its input", err)
	}
	if ends != 1 {
		t.Errorf("refused tool_result events = %d, want 1", ends)
	}
	if res.Turns != 2 || res.Usage.OutputTokens != 20 {
		t.Errorf("result should still carry the session's stats, got %+v", res)
	}
}

func TestClaudeCodeRun_AskedDenialOnlyWarns(t *testing.T) {
	b := fakeClaude(t, realDeniedToolUse, realDeniedResult, realDenialsResult)
	cfg := pipeline.AgentRunConfig{Prompt: "go", Extra: &pipeline.ClaudeCodeConfig{
		PermissionMode:  pipeline.PermissionBypassPermissions,
		DisallowedTools: []string{"Bash(date:*)"},
	}}
	if _, err := b.Run(context.Background(), cfg, func(agent.Event) {}); err != nil {
		t.Fatalf("a refusal the node asked for must not fail the run, got %v", err)
	}
}

// A refusal the node did not ask for is a routable, non-retryable fail: a
// headless run has nobody to approve the call, and retrying re-hits the same
// permission rule.
func TestHandleRunError_PermissionDeniedIsRoutableFail(t *testing.T) {
	h := NewCodergenHandler(nil, t.TempDir())
	node := &pipeline.Node{ID: "Build", Attrs: map[string]string{}}
	runErr := &permissionDeniedError{denials: []permissionDenial{{ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"make"}`)}}}
	sess := agent.SessionResult{Turns: 3}

	outcome, err := h.handleRunError(runErr, node, "prompt", "", sess, &transcriptCollector{}, nil)
	if err != nil {
		t.Fatalf("handleRunError returned a handler error (would abort the run): %v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Fatalf("status = %s, want fail", outcome.Status)
	}
	if !strings.Contains(outcome.FailureReason, "Bash") {
		t.Errorf("FailureReason = %q, want the refused tool", outcome.FailureReason)
	}
	if outcome.Stats == nil || outcome.Stats.Turns != 3 {
		t.Errorf("Stats = %+v, want the session's stats kept", outcome.Stats)
	}
}

// A quoted input is cut on a rune boundary, so the failure reason stays valid
// UTF-8 however long the refused Write payload was.
func TestPermissionDenialString_TruncatesOnRuneBoundary(t *testing.T) {
	input := `{"content":"` + strings.Repeat("é", denialInputLimit) + `"}`
	got := permissionDenial{ToolName: "Write", ToolInput: json.RawMessage(input)}.String()
	if !utf8.ValidString(got) {
		t.Fatalf("truncated denial is not valid UTF-8: %q", got)
	}
	if len(got) > len("Write ")+denialInputLimit+len("…") {
		t.Errorf("denial not truncated: %d bytes", len(got))
	}
}

// A run that hits one rule over and over names the first few calls and counts
// the rest, so FailureReason stays readable.
func TestPermissionDeniedError_CapsListedCalls(t *testing.T) {
	denials := make([]permissionDenial, denialListLimit+5)
	for i := range denials {
		denials[i] = permissionDenial{ToolName: "Bash"}
	}
	msg := (&permissionDeniedError{denials: denials}).Error()
	if n := strings.Count(msg, "Bash"); n != denialListLimit {
		t.Errorf("listed %d calls, want %d", n, denialListLimit)
	}
	if !strings.Contains(msg, "and 5 more") {
		t.Errorf("message %q should count the calls it left out", msg)
	}
}

// #749: on_permission_denial: warn lets a node whose refusals the author chose
// to tolerate finish on its own result instead of failing.
func TestClaudeCodeRun_OnPermissionDenialWarnContinues(t *testing.T) {
	b := fakeClaude(t, realDeniedToolUse, realDeniedResult, realDenialsResult)
	cfg := pipeline.AgentRunConfig{Prompt: "go", Extra: &pipeline.ClaudeCodeConfig{
		PermissionMode:     pipeline.PermissionBypassPermissions,
		OnPermissionDenial: pipeline.PermissionDenialWarn,
	}}
	res, err := b.Run(context.Background(), cfg, func(agent.Event) {})
	if err != nil {
		t.Fatalf("on_permission_denial: warn must not fail the run, got %v", err)
	}
	if res.Turns != 2 || res.Usage.OutputTokens != 20 {
		t.Errorf("result should still carry the session's stats, got %+v", res)
	}
}

// #749: the fail path still names the refusals in last_response and records
// them in permission_denied so a conditional edge can route on them.
func TestHandleRunError_PermissionDeniedSetsContextKey(t *testing.T) {
	h := NewCodergenHandler(nil, t.TempDir())
	node := &pipeline.Node{ID: "Build", Attrs: map[string]string{}}
	denied := &permissionDeniedError{denials: []permissionDenial{
		{ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"make"}`)},
		{ToolName: "Write", ToolInput: json.RawMessage(`{"file_path":"a.go"}`)},
	}}

	outcome, err := h.handleRunError(denied, node, "prompt", "", agent.SessionResult{Turns: 3}, &transcriptCollector{}, nil)
	if err != nil {
		t.Fatalf("handleRunError returned a handler error (would abort the run): %v", err)
	}
	if got := outcome.ContextUpdates[pipeline.ContextKeyPermissionDenied]; got != "2: Bash, Write" {
		t.Errorf("permission_denied = %q, want %q", got, "2: Bash, Write")
	}
	if got := outcome.ContextUpdates[pipeline.ContextKeyLastResponse]; !strings.Contains(got, "Claude Code refused") {
		t.Errorf("last_response = %q, want the refusal message", got)
	}
}

// #749: permission_denied lists at most denialListLimit tool names and counts
// the rest, like the failure message does.
func TestPermissionDeniedSummary_CapsNames(t *testing.T) {
	denials := make([]permissionDenial, denialListLimit+5)
	for i := range denials {
		denials[i] = permissionDenial{ToolName: "Bash"}
	}
	got := permissionDeniedSummary(denials)
	if !strings.HasPrefix(got, "15: Bash") {
		t.Errorf("summary %q should start with the refusal count and tool name", got)
	}
	if n := strings.Count(got, "Bash"); n != denialListLimit {
		t.Errorf("listed %d tool names, want %d: %q", n, denialListLimit, got)
	}
	if !strings.Contains(got, "(+5 more)") {
		t.Errorf("summary %q should count the names it left out", got)
	}
}

// #749/#304: a clean node clears the permission_denied guard so a later node
// or edge cannot read a stale refusal value.
func TestBuildSuccessOutcome_ClearsPermissionDenied(t *testing.T) {
	h := NewCodergenHandler(nil, t.TempDir())
	node := &pipeline.Node{ID: "Build", Attrs: map[string]string{}}
	outcome, err := h.buildSuccessOutcome(node, "prompt", t.TempDir(), "done", "done", agent.SessionResult{Turns: 1}, nil, true)
	if err != nil {
		t.Fatalf("buildSuccessOutcome: %v", err)
	}
	v, ok := outcome.ContextUpdates[pipeline.ContextKeyPermissionDenied]
	if !ok {
		t.Fatal("success outcome must clear permission_denied")
	}
	if v != "" {
		t.Errorf("permission_denied = %q, want empty on success", v)
	}
}

// #749 end to end: with on_permission_denial: warn, the node finishes on the
// model's own answer — auto_status reads STATUS: success, last_response holds
// the model's text, and the refusal leaves no stale permission_denied value.
func TestCodergen_OnPermissionDenialWarnUsesModelAnswer(t *testing.T) {
	answer := `{"type":"assistant","message":{"content":[{"type":"text","text":"Worked around the refusal.\nSTATUS: success"}]}}`
	h := NewCodergenHandler(nil, t.TempDir())
	h.claudeCodeBackend = fakeClaude(t, realDeniedToolUse, realDeniedResult, answer, realDenialsResult)
	node := &pipeline.Node{ID: "Repair", Attrs: map[string]string{
		"backend":              "claude-code",
		"prompt":               "fix it",
		"on_permission_denial": "warn",
		"auto_status":          "true",
	}}

	outcome, err := h.Execute(context.Background(), node, pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if outcome.Status != pipeline.OutcomeSuccess {
		t.Errorf("status = %s, want success (auto_status reads the model's STATUS: success), reason=%q", outcome.Status, outcome.FailureReason)
	}
	last := outcome.ContextUpdates[pipeline.ContextKeyLastResponse]
	if !strings.Contains(last, "Worked around the refusal") {
		t.Errorf("last_response = %q, want the model's own answer", last)
	}
	if v, ok := outcome.ContextUpdates[pipeline.ContextKeyPermissionDenied]; !ok || v != "" {
		t.Errorf("permission_denied = %q (present=%v), want cleared on a warn node", v, ok)
	}
}

// #749: without the attr the same node still fails, with permission_denied set.
func TestCodergen_OnPermissionDenialDefaultStillFails(t *testing.T) {
	h := NewCodergenHandler(nil, t.TempDir())
	h.claudeCodeBackend = fakeClaude(t, realDeniedToolUse, realDeniedResult, realDenialsResult)
	node := &pipeline.Node{ID: "Repair", Attrs: map[string]string{
		"backend":     "claude-code",
		"prompt":      "fix it",
		"auto_status": "true",
	}}

	outcome, err := h.Execute(context.Background(), node, pipeline.NewPipelineContext())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if outcome.Status != pipeline.OutcomeFail {
		t.Errorf("status = %s, want fail (default on_permission_denial is fail)", outcome.Status)
	}
	if got := outcome.ContextUpdates[pipeline.ContextKeyPermissionDenied]; got != "1: Bash" {
		t.Errorf("permission_denied = %q, want %q", got, "1: Bash")
	}
}

// #749: the backend fails closed for a programmatic config: only an explicit
// "warn" continues.
func TestPermissionDenialAction_ProgrammaticConfig(t *testing.T) {
	cases := []struct {
		name string
		cfg  pipeline.AgentRunConfig
		want pipeline.PermissionDenialAction
	}{
		{"nil extra", pipeline.AgentRunConfig{}, pipeline.PermissionDenialFail},
		{"zero value", pipeline.AgentRunConfig{Extra: &pipeline.ClaudeCodeConfig{}}, pipeline.PermissionDenialFail},
		{"explicit fail", pipeline.AgentRunConfig{Extra: &pipeline.ClaudeCodeConfig{OnPermissionDenial: pipeline.PermissionDenialFail}}, pipeline.PermissionDenialFail},
		{"bogus value", pipeline.AgentRunConfig{Extra: &pipeline.ClaudeCodeConfig{OnPermissionDenial: "Warn"}}, pipeline.PermissionDenialFail},
		{"warn", pipeline.AgentRunConfig{Extra: &pipeline.ClaudeCodeConfig{OnPermissionDenial: pipeline.PermissionDenialWarn}}, pipeline.PermissionDenialWarn},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := permissionDenialAction(c.cfg); got != c.want {
				t.Errorf("permissionDenialAction = %q, want %q", got, c.want)
			}
		})
	}
}
