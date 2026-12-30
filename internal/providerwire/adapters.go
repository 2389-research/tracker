// ABOUTME: Provider adapter constructors moved from the root tracker package
// ABOUTME: (#450). Leaf package: wire this into the root façade, never import tracker.
package providerwire

import (
	"fmt"

	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/llm/anthropic"
	"github.com/2389-research/tracker/llm/google"
	"github.com/2389-research/tracker/llm/openai"
	"github.com/2389-research/tracker/llm/openaicompat"
)

// NewAnthropicAdapter builds the Anthropic provider adapter, applying the
// resolved base URL (per-provider env var or gateway suffix) when set.
func NewAnthropicAdapter(key, gatewayURL, gatewayKind string) (llm.ProviderAdapter, error) {
	base, err := ResolveProviderBaseURLWithGateway("anthropic", gatewayURL, gatewayKind)
	if err != nil {
		return nil, fmt.Errorf("anthropic adapter: %w", err)
	}
	var opts []anthropic.Option
	if base != "" {
		opts = append(opts, anthropic.WithBaseURL(base))
	}
	return anthropic.New(key, opts...), nil
}

// NewOpenAIAdapter builds the OpenAI provider adapter.
func NewOpenAIAdapter(key, gatewayURL, gatewayKind string) (llm.ProviderAdapter, error) {
	base, err := ResolveProviderBaseURLWithGateway("openai", gatewayURL, gatewayKind)
	if err != nil {
		return nil, fmt.Errorf("openai adapter: %w", err)
	}
	var opts []openai.Option
	if base != "" {
		opts = append(opts, openai.WithBaseURL(base))
	}
	return openai.New(key, opts...), nil
}

// NewGeminiAdapter builds the Gemini provider adapter.
func NewGeminiAdapter(key, gatewayURL, gatewayKind string) (llm.ProviderAdapter, error) {
	base, err := ResolveProviderBaseURLWithGateway("gemini", gatewayURL, gatewayKind)
	if err != nil {
		return nil, fmt.Errorf("gemini adapter: %w", err)
	}
	var opts []google.Option
	if base != "" {
		opts = append(opts, google.WithBaseURL(base))
	}
	return google.New(key, opts...), nil
}

// NewOpenAICompatAdapter builds the OpenAI-compatible provider adapter.
func NewOpenAICompatAdapter(key, gatewayURL, gatewayKind string) (llm.ProviderAdapter, error) {
	base, err := ResolveProviderBaseURLWithGateway("openai-compat", gatewayURL, gatewayKind)
	if err != nil {
		return nil, fmt.Errorf("openai-compat adapter: %w", err)
	}
	var opts []openaicompat.Option
	if base != "" {
		opts = append(opts, openaicompat.WithBaseURL(base))
	}
	return openaicompat.New(key, opts...), nil
}

// ProviderConstructors returns the adapter constructors buildClient may
// register: every provider's, or only provider's when it names one. An
// unknown name is an error.
func ProviderConstructors(provider, gatewayURL, gatewayKind string) (map[string]func(string) (llm.ProviderAdapter, error), error) {
	constructors := AllProviderConstructors(gatewayURL, gatewayKind)
	if provider == "" {
		return constructors, nil
	}
	constructor, ok := constructors[provider]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q (valid: anthropic, openai, gemini, openai-compat)", provider)
	}
	return map[string]func(string) (llm.ProviderAdapter, error){
		provider: constructor,
	}, nil
}

// AllProviderConstructors returns the full map of provider constructor functions.
// gatewayURL is the explicit gateway root URL (from Config.GatewayURL) and
// gatewayKind is the matching path-convention selector (from
// Config.GatewayKind). Both are passed to the adapter constructors so
// library consumers don't need to mutate os.Environ.
func AllProviderConstructors(gatewayURL, gatewayKind string) map[string]func(string) (llm.ProviderAdapter, error) {
	return map[string]func(string) (llm.ProviderAdapter, error){
		"anthropic":     func(k string) (llm.ProviderAdapter, error) { return NewAnthropicAdapter(k, gatewayURL, gatewayKind) },
		"openai":        func(k string) (llm.ProviderAdapter, error) { return NewOpenAIAdapter(k, gatewayURL, gatewayKind) },
		"gemini":        func(k string) (llm.ProviderAdapter, error) { return NewGeminiAdapter(k, gatewayURL, gatewayKind) },
		"openai-compat": func(k string) (llm.ProviderAdapter, error) { return NewOpenAICompatAdapter(k, gatewayURL, gatewayKind) },
	}
}
