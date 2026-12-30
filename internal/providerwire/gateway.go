// ABOUTME: Gateway base-URL resolution and suffix tables moved from the root
// ABOUTME: tracker package (#450). Leaf package: never imports package tracker.
package providerwire

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrGatewayRouteRefused is returned by the strict resolver functions when
// a gateway URL is configured but the (kind, provider) pair is unsupported
// or the kind is unknown. Surfacing this as an error prevents the silent
// SDK-default fallback (e.g. openai-compat defaulting to openrouter.ai)
// that contradicts the documented fail-closed semantics of #276.
//
// The root tracker package re-exports this error as
// tracker.ErrGatewayRouteRefused.
var ErrGatewayRouteRefused = errors.New("gateway route refused: kind/provider combination unsupported or unknown")

// providerBaseURLEnvKey returns the per-provider *_BASE_URL env var name, or
// "" for an unknown provider.
func providerBaseURLEnvKey(provider string) string {
	switch provider {
	case "anthropic":
		return "ANTHROPIC_BASE_URL"
	case "openai":
		return "OPENAI_BASE_URL"
	case "gemini":
		return "GEMINI_BASE_URL"
	case "openai-compat":
		return "OPENAI_COMPAT_BASE_URL"
	}
	return ""
}

// ResolveProviderBaseURLWithGateway resolves the base URL for a provider,
// consulting sources in priority order:
//
//  1. Per-provider env var (*_BASE_URL) — always wins.
//  2. gatewayURL argument (from Config.GatewayURL) with kind-dependent suffix appended.
//  3. TRACKER_GATEWAY_URL env var with kind-dependent suffix appended.
//  4. Empty string — use provider SDK default.
//
// The kind argument (from Config.GatewayKind) selects the suffix map; if
// empty, TRACKER_GATEWAY_KIND env var is consulted, and if that is also
// empty the default is cf-aig.
//
// **Fail-closed contract:** when a gateway URL is configured (either via
// the gatewayURL argument or TRACKER_GATEWAY_URL) AND the (kind,
// provider) pair is unsupported OR the kind is unknown, this function
// returns ErrGatewayRouteRefused. Adapter constructors propagate the
// error so client construction fails — preventing the silent SDK-default
// fallback that would otherwise leak requests (carrying the gateway
// token) to the public default endpoint.
func ResolveProviderBaseURLWithGateway(provider, gatewayURL, gatewayKind string) (string, error) {
	envKey := providerBaseURLEnvKey(provider)
	if envKey == "" {
		return "", nil
	}
	if v := os.Getenv(envKey); v != "" {
		return v, nil
	}

	gateway := strings.TrimRight(gatewayURL, "/")
	if gateway == "" {
		gateway = strings.TrimRight(os.Getenv("TRACKER_GATEWAY_URL"), "/")
	}
	if gateway == "" {
		return "", nil
	}

	kind := gatewayKind
	if kind == "" {
		kind = os.Getenv("TRACKER_GATEWAY_KIND")
	}
	suffix, ok := gatewaySuffix(kind, provider)
	if !ok {
		return "", fmt.Errorf("%w: kind=%q provider=%q", ErrGatewayRouteRefused, kind, provider)
	}
	return gateway + suffix, nil
}

// gatewaySuffix returns the per-provider URL path suffix for the given
// gateway kind. Returns ok=false when the (kind, provider) pair is
// unsupported — callers should treat this as "do not route via gateway"
// and emit an actionable error. Unknown kind values also return ok=false
// (fail-closed) rather than silently falling through to the cf-aig default.
func gatewaySuffix(kind, provider string) (string, bool) {
	switch kind {
	case "", "cf-aig":
		return cfAIGSuffix(provider)
	case "bedrock":
		return bedrockSuffix(provider)
	}
	return "", false
}

// cfAIGSuffix maps a provider to its Cloudflare AI Gateway path suffix.
func cfAIGSuffix(provider string) (string, bool) {
	switch provider {
	case "anthropic":
		return "/anthropic", true
	case "openai":
		return "/openai", true
	case "gemini":
		return "/google-ai-studio", true
	case "openai-compat":
		return "/compat", true
	}
	return "", false
}

// bedrockSuffix maps a provider to its Bedrock gateway path suffix.
func bedrockSuffix(provider string) (string, bool) {
	switch provider {
	case "anthropic":
		return "", true // Anthropic SDK appends /v1/messages itself
	case "openai":
		return "/v1", true
	case "gemini":
		return "/v1", true
	case "openai-compat":
		return "", false // refuse: bedrock gateway has no /compat
	}
	return "", false
}
