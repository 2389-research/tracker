// ABOUTME: Root-level coverage that a gateway refusal through NewLLMClient's
// ABOUTME: explicit Config.GatewayURL/GatewayKind path surfaces ErrGatewayRouteRefused.
package tracker

import (
	"errors"
	"testing"
)

// TestNewLLMClient_GatewayArgumentRefusalMatchesRootSentinel pins the root
// contract the #450 refactor must preserve: a refusal reached through
// Config.GatewayURL + Config.GatewayKind (not the TRACKER_GATEWAY_* env path)
// must match the exported ErrGatewayRouteRefused under errors.Is, even though
// the refusal is produced in the internal providerwire package.
func TestNewLLMClient_GatewayArgumentRefusalMatchesRootSentinel(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OPENAI_COMPAT_API_KEY", "sk-test-compat")
	t.Setenv("OPENAI_COMPAT_BASE_URL", "")
	t.Setenv("TRACKER_GATEWAY_URL", "")
	t.Setenv("TRACKER_GATEWAY_KIND", "")

	_, err := NewLLMClient(Config{
		Provider:    "openai-compat",
		GatewayURL:  "https://gateway.example.com",
		GatewayKind: GatewayKindBedrock, // openai-compat is refused under bedrock
	})
	if err == nil {
		t.Fatal("NewLLMClient with Config.GatewayURL + bedrock on openai-compat must refuse, got nil")
	}
	if !errors.Is(err, ErrGatewayRouteRefused) {
		t.Fatalf("errors.Is(err, ErrGatewayRouteRefused) = false; err = %v", err)
	}
}
