// ABOUTME: Tests the provider-agnostic stream-error classifier (issue #831).
// ABOUTME: Table over provider x code/type/message classes pins pause/retry routing.
package llm

import (
	"errors"
	"fmt"
	"testing"
)

// TestClassifyProviderStreamError pins the single stream-error classifier all
// four adapters call. A usage-limit phrase becomes a non-retryable
// UsageLimitError on every provider (anthropic and gemini included), exhaustion
// text pauses as QuotaExceededError (#487), a plain rate limit stays a
// retryable RateLimitError, and an unknown stream error stays retryable
// ServerError (#684).
func TestClassifyProviderStreamError(t *testing.T) {
	const (
		usageLimitText = "You've reached your usage limit, resets at 2026-08-24T15:00:00Z"
		creditLowText  = "Your credit balance is too low to access the Anthropic API."
		geminiPerMin   = "You exceeded your current quota, please check your plan and billing details. /gemini-api/docs/rate-limits"
	)
	tests := []struct {
		name           string
		provider       string
		code           string
		errType        string
		msg            string
		wantType       string
		wantRetryable  bool
		wantStatus     int
		wantBilling    bool
		wantUsageLimit bool
	}{
		{"openai unknown code stays retryable", "openai", "brand_new_code", "gateway_error", "openai: scheduler admission timeout", "*llm.ServerError", true, 0, false, false},
		{"openai-compat null code invalid request", "openai-compat", "", "invalid_request_error", "openai-compat: Incorrect API key provided", "*llm.InvalidRequestError", false, 0, false, false},
		{"openai-compat numeric 402 pauses as billing", "openai-compat", "402", "", "openai-compat: Insufficient credits", "*llm.QuotaExceededError", false, 402, true, false},
		{"openai numeric 429 with exhaustion text pauses", "openai", "429", "", "openai: You exceeded your current quota, please check your plan and billing details.", "*llm.QuotaExceededError", false, 429, true, false},
		{"openai rate_limit_exceeded with usage limit", "openai", "rate_limit_exceeded", "", "openai: usage limit reached", "*llm.UsageLimitError", false, 0, false, true},
		{"anthropic plain rate limit stays retryable", "anthropic", "", "rate_limit_error", "anthropic: rate_limit_error: Number of requests has exceeded your rate limit", "*llm.RateLimitError", true, 0, false, false},
		{"anthropic rate_limit_error with usage limit", "anthropic", "", "rate_limit_error", "anthropic: rate_limit_error: " + usageLimitText, "*llm.UsageLimitError", false, 0, false, true},
		{"anthropic api_error with usage limit", "anthropic", "", "api_error", "anthropic: api_error: " + usageLimitText, "*llm.UsageLimitError", false, 0, false, true},
		{"anthropic rate_limit_error with credit balance text", "anthropic", "", "rate_limit_error", "anthropic: rate_limit_error: " + creditLowText, "*llm.QuotaExceededError", false, 0, true, false},
		{"anthropic billing_error pauses as billing", "anthropic", "", "billing_error", "anthropic: billing_error: payment method declined", "*llm.QuotaExceededError", false, 0, true, false},
		{"anthropic overloaded_error stays retryable", "anthropic", "", "overloaded_error", "anthropic: overloaded_error: Overloaded", "*llm.ServerError", true, 0, false, false},
		{"anthropic invalid_request_error fails at once", "anthropic", "", "invalid_request_error", "anthropic: invalid_request_error: bad request", "*llm.InvalidRequestError", false, 0, false, false},
		{"anthropic unknown type stays retryable", "anthropic", "", "gateway_error", "anthropic: gateway_error: upstream reset", "*llm.ServerError", true, 0, false, false},
		{"gemini 429 resource exhausted stays retryable", "gemini", "429", "RESOURCE_EXHAUSTED", "google: Resource has been exhausted (e.g. check quota). (RESOURCE_EXHAUSTED)", "*llm.RateLimitError", true, 429, false, false},
		{"gemini 429 per-minute quota stays retryable", "gemini", "429", "RESOURCE_EXHAUSTED", "google: " + geminiPerMin, "*llm.RateLimitError", true, 429, false, false},
		{"gemini 429 with usage limit", "gemini", "429", "RESOURCE_EXHAUSTED", "google: " + usageLimitText, "*llm.UsageLimitError", false, 429, false, true},
		{"gemini 429 credits are depleted pauses", "gemini", "429", "RESOURCE_EXHAUSTED", "google: credits are depleted", "*llm.QuotaExceededError", false, 429, true, false},
		{"gemini 401 unauthenticated fails at once", "gemini", "401", "UNAUTHENTICATED", "google: invalid API key", "*llm.AuthenticationError", false, 401, false, false},
		{"gemini 500 stays retryable", "gemini", "500", "", "google: upstream overloaded", "*llm.ServerError", true, 500, false, false},
		{"gemini no code with status stays retryable", "gemini", "", "RESOURCE_EXHAUSTED", "google: Resource has been exhausted (e.g. check quota).", "*llm.ServerError", true, 0, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ClassifyProviderStreamError(tt.provider, tt.code, tt.errType, tt.msg)
			if got := fmt.Sprintf("%T", err); got != tt.wantType {
				t.Fatalf("type = %s, want %s (%v)", got, tt.wantType, err)
			}
			var pe ProviderErrorInterface
			if !errors.As(err, &pe) {
				t.Fatalf("error %T is not a ProviderErrorInterface", err)
			}
			if pe.Retryable() != tt.wantRetryable {
				t.Errorf("Retryable = %v, want %v", pe.Retryable(), tt.wantRetryable)
			}
			if pe.GetProvider() != tt.provider {
				t.Errorf("Provider = %q, want %q", pe.GetProvider(), tt.provider)
			}
			if pe.GetStatusCode() != tt.wantStatus {
				t.Errorf("StatusCode = %d, want %d", pe.GetStatusCode(), tt.wantStatus)
			}
			if got := IsBillingError(err); got != tt.wantBilling {
				t.Errorf("IsBillingError = %v, want %v", got, tt.wantBilling)
			}
			if got := IsUsageLimit(err); got != tt.wantUsageLimit {
				t.Errorf("IsUsageLimit = %v, want %v", got, tt.wantUsageLimit)
			}
			if err.Error() != tt.msg {
				t.Errorf("message = %q, want %q", err.Error(), tt.msg)
			}
		})
	}
}
