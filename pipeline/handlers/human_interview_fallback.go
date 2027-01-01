// ABOUTME: Interview-mode human gate fallback — zero generated questions falls back to freeform input.
package handlers

import (
	"context"

	"github.com/2389-research/tracker/pipeline"
)

// executeInterviewFallback handles the zero-questions case by falling back to
// freeform input and also storing the response under answersKey.
func (h *HumanHandler) executeInterviewFallback(ctx context.Context, node *pipeline.Node, pctx *pipeline.PipelineContext, agentOutput, answersKey string) (pipeline.Outcome, error) {
	prompt := node.HumanConfig().Prompt
	if prompt == "" {
		prompt = node.Label
	}
	if prompt == "" {
		prompt = "No questions were generated. Please provide any input."
	}
	if agentOutput != "" {
		prompt = prompt + pipeline.GatePromptSeparator + agentOutput
	}
	// A gate's named attachments (#788) are shown to the freeform fallback too.
	prompt = appendGateAttachmentsPrompt(node, pctx, prompt)
	// Its structured status block (#790) renders as the leading compact line.
	prompt = withGateStatusPrompt(node, pctx, prompt)
	outcome, err := h.executeFreeform(ctx, node, prompt)
	if err != nil {
		return outcome, err
	}
	// Also persist the freeform response under answers_key so downstream
	// nodes that read the interview answers can find it.
	if outcome.ContextUpdates != nil {
		if resp, ok := outcome.ContextUpdates[pipeline.ContextKeyHumanResponse]; ok {
			outcome.ContextUpdates[answersKey] = resp
		}
	}
	return outcome, nil
}
