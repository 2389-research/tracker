// ABOUTME: Tests for the checked-pricing helpers that report whether a model was
// ABOUTME: in the catalog, so an uncatalogued model isn't silently priced as $0.
package llm

import (
	"math"
	"testing"
)

func TestIsPriced(t *testing.T) {
	if !IsPriced("claude-sonnet-4-5") {
		t.Error("IsPriced(claude-sonnet-4-5) = false, want true for a catalogued model")
	}
	if IsPriced("unknown-model-xyz") {
		t.Error("IsPriced(unknown-model-xyz) = true, want false for an uncatalogued model")
	}
	if IsPriced("") {
		t.Error("IsPriced(\"\") = true, want false — no model is not a priced model")
	}
}

func TestIsPricedForProvider(t *testing.T) {
	if !IsPricedForProvider("anthropic", "claude-sonnet-4-5") {
		t.Error("IsPricedForProvider(anthropic, catalogued) = false, want true")
	}
	if IsPricedForProvider("anthropic", "unknown-model-xyz") {
		t.Error("IsPricedForProvider(anthropic, unknown) = true, want false")
	}
	// $0 by design: custom-gateway provider and subscription usage label.
	if !IsPricedForProvider("openai-compat", "opaque-id") {
		t.Error("IsPricedForProvider(openai-compat, opaque) = false, want true (unpriced by design)")
	}
	if !IsPricedForProvider(OpenAISubscription, "opaque-id") {
		t.Error("IsPricedForProvider(openai-subscription, opaque) = false, want true ($0 by design)")
	}
	// An empty provider behaves like the model-only lookup.
	if !IsPricedForProvider("", "claude-sonnet-4-5") {
		t.Error(`IsPricedForProvider("", catalogued) = false, want true`)
	}
	if IsPricedForProvider("", "unknown-model-xyz") {
		t.Error(`IsPricedForProvider("", unknown) = true, want false`)
	}
	// A dated snapshot id folds to its base model and is still priced.
	if !IsPricedForProvider("anthropic", "claude-sonnet-4-5-20250929") {
		t.Error("IsPricedForProvider(anthropic, dated snapshot) = false, want true (snapshot fold)")
	}
}

func TestEstimateCostChecked_KnownModel(t *testing.T) {
	usage := Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000}
	got, priced := EstimateCostChecked("claude-sonnet-4-5", usage)
	if !priced {
		t.Error("EstimateCostChecked(claude-sonnet-4-5) priced = false, want true")
	}
	if math.Abs(got-18.00) > 0.001 {
		t.Errorf("EstimateCostChecked(claude-sonnet-4-5) cost = %f, want 18.00", got)
	}
}

func TestEstimateCostChecked_UnknownModel(t *testing.T) {
	usage := Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000}
	got, priced := EstimateCostChecked("unknown-model-xyz", usage)
	if priced {
		t.Error("EstimateCostChecked(unknown) priced = true, want false")
	}
	if got != 0 {
		t.Errorf("EstimateCostChecked(unknown) cost = %f, want 0", got)
	}
}
