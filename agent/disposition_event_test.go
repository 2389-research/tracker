// ABOUTME: Tests that EventSessionEnd carries the #754 session Disposition token
// ABOUTME: on every stop path, matching the returned SessionResult.
package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/2389-research/tracker/llm"
)

type errorCompleter struct{ err error }

func (e errorCompleter) Complete(context.Context, *llm.Request) (*llm.Response, error) {
	return nil, e.err
}

func TestSessionEndEventCarriesDispositionOnEveryStopPath(t *testing.T) {
	empty := &llm.Response{
		Message:      llm.Message{Role: llm.RoleAssistant},
		FinishReason: llm.FinishReason{Reason: "stop"},
	}
	stuck := &llm.Response{
		Message:      llm.AssistantMessage("still working"),
		FinishReason: llm.FinishReason{Reason: "length"},
	}
	costly := makeToolCallResponse("work")
	costly.Usage = llm.Usage{InputTokens: 10, OutputTokens: 5, EstimatedCost: 1.0}

	cases := []struct {
		name    string
		want    string
		wantErr bool
		newSess func(t *testing.T, h EventHandler) *Session
	}{
		{
			name: "completed",
			want: DispositionCompleted.String(),
			newSess: func(t *testing.T, h EventHandler) *Session {
				client := &mockCompleter{responses: []*llm.Response{
					{Message: llm.AssistantMessage("all done"), FinishReason: llm.FinishReason{Reason: "stop"}, Usage: llm.Usage{OutputTokens: 3}},
				}}
				return mustNewSession(t, client, DefaultConfig(), WithEventHandler(h))
			},
		},
		{
			name:    "error",
			want:    DispositionError.String(),
			wantErr: true,
			newSess: func(t *testing.T, h EventHandler) *Session {
				return mustNewSession(t, errorCompleter{err: errors.New("provider down")}, DefaultConfig(), WithEventHandler(h))
			},
		},
		{
			name:    "empty_response",
			want:    DispositionEmptyResponse.String(),
			wantErr: true,
			newSess: func(t *testing.T, h EventHandler) *Session {
				client := &mockCompleter{responses: []*llm.Response{empty, empty, empty}}
				return mustNewSession(t, client, DefaultConfig(), WithEventHandler(h))
			},
		},
		{
			name: "loop_detected",
			want: DispositionLoopDetected.String(),
			newSess: func(t *testing.T, h EventHandler) *Session {
				threshold := 3
				responses := make([]*llm.Response, threshold+2)
				for i := range responses {
					responses[i] = makeToolCallResponse("read")
				}
				cfg := DefaultConfig()
				cfg.MaxTurns = 50
				cfg.LoopDetectionThreshold = threshold
				return mustNewSession(t, &mockCompleter{responses: responses}, cfg,
					WithTools(&stubTool{name: "read", output: "x"}), WithEventHandler(h))
			},
		},
		{
			name: "node_cost_exceeded",
			want: DispositionNodeCostExceeded.String(),
			newSess: func(t *testing.T, h EventHandler) *Session {
				cfg := DefaultConfig()
				cfg.MaxTurns = 10
				cfg.MaxCostUSD = 0.01
				return mustNewSession(t, &mockCompleter{responses: []*llm.Response{costly}}, cfg,
					WithTools(&stubTool{name: "work", output: "ok"}), WithEventHandler(h))
			},
		},
		{
			name: "no_progress",
			want: DispositionNoProgress.String(),
			newSess: func(t *testing.T, h EventHandler) *Session {
				cfg := DefaultConfig()
				cfg.MaxTurns = 10
				cfg.NoProgressTurns = 2
				return mustNewSession(t, &mockCompleter{responses: []*llm.Response{stuck, stuck}}, cfg, WithEventHandler(h))
			},
		},
		{
			name: "max_turns",
			want: DispositionMaxTurns.String(),
			newSess: func(t *testing.T, h EventHandler) *Session {
				responses := []*llm.Response{makeToolCallResponse("a"), makeToolCallResponse("b")}
				cfg := DefaultConfig()
				cfg.MaxTurns = 2
				return mustNewSession(t, &mockCompleter{responses: responses}, cfg,
					WithTools(&stubTool{name: "a", output: "x"}, &stubTool{name: "b", output: "y"}), WithEventHandler(h))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var endEvents []Event
			h := EventHandlerFunc(func(evt Event) {
				if evt.Type == EventSessionEnd {
					endEvents = append(endEvents, evt)
					return
				}
				if evt.Disposition != "" {
					t.Errorf("%s event carries Disposition %q; only session_end should", evt.Type, evt.Disposition)
				}
			})
			sess := tc.newSess(t, h)
			result, err := sess.Run(context.Background(), "go")
			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := result.Disposition.String(); got != tc.want {
				t.Errorf("SessionResult.Disposition = %q, want %q", got, tc.want)
			}
			if len(endEvents) != 1 {
				t.Fatalf("got %d session_end events, want 1", len(endEvents))
			}
			if got := endEvents[0].Disposition; got != tc.want {
				t.Errorf("session_end Disposition = %q, want %q", got, tc.want)
			}
		})
	}
}
