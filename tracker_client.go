// ABOUTME: LLM client provider-adapter construction and gateway base-URL resolution.
// ABOUTME: Split from tracker.go to keep the root API file under the size ceiling (#450).
package tracker

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/2389-research/tracker/internal/chatgptauth"
	"github.com/2389-research/tracker/internal/providerwire"
	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/llm/openai"
)

// ResolveProviderBaseURL returns the base URL a provider's HTTP client should
// use. Resolution order:
//
//  1. The provider-specific env var (ANTHROPIC_BASE_URL, OPENAI_BASE_URL,
//     GEMINI_BASE_URL, OPENAI_COMPAT_BASE_URL).
//  2. TRACKER_GATEWAY_URL with a per-provider suffix appended; the suffix
//     map is selected by TRACKER_GATEWAY_KIND (default cf-aig — Cloudflare
//     AI Gateway conventions).
//  3. Empty string, meaning the provider's SDK default.
//
// Per-provider env vars always win over TRACKER_GATEWAY_URL.
//
// **Lax variant.** This function returns the empty string for BOTH "no
// gateway configured" AND "gateway configured but routing refused." It
// is preserved for backward compatibility with library callers that
// existed before #276 added kind dispatch. New code on the adapter
// construction path MUST use [ResolveProviderBaseURLStrict] so that
// refuse-to-route surfaces as an error rather than a silent SDK-default
// fallback.
func ResolveProviderBaseURL(provider string) string {
	base, _ := ResolveProviderBaseURLStrict(provider)
	return base
}

// ResolveProviderBaseURLStrict is the fail-closed sibling of
// [ResolveProviderBaseURL]. It returns the same URL resolution but
// distinguishes "no gateway needed" (returns "", nil) from "gateway
// configured but routing refused" (returns "", [ErrGatewayRouteRefused]
// wrapped). Adapter constructors call this so a misconfigured gateway
// cannot silently leak requests to public SDK default endpoints.
func ResolveProviderBaseURLStrict(provider string) (string, error) {
	base, err := providerwire.ResolveProviderBaseURLWithGateway(provider, "", "")
	return base, wrapGatewayRouteRefused(err)
}

// chatgptBackendURL is where ChatGPT mode sends the bearer: in production,
// always openai.ChatGPTBaseURL. It is a package variable rather than an env
// var or a Config field, so tests can aim it at an httptest server while
// nothing a user or a planted .env sets can move it (design §2 "Fixed
// destination").
var chatgptBackendURL = openai.ChatGPTBaseURL

// newChatGPTOpenAIAdapter hands a *chatgptauth.TokenSource to the adapter as
// its credentials.
var _ openai.ChatGPTCredentials = (*chatgptauth.TokenSource)(nil)

// chatgptTokenSources holds the process's one TokenSource per token-file
// path, so every client buildClient makes reads and refreshes the sign-in
// through the same one. A refresh token works only once. On Unix a file lock
// stops two sources from spending it twice; Windows has no such lock, and
// there only a shared source's mutex does.
var (
	chatgptTokenSourcesMu sync.Mutex
	chatgptTokenSources   = map[string]*chatgptauth.TokenSource{}
)

// chatgptTokenSource returns the process's TokenSource for the token file at
// path, creating it on first use. Its refreshes go to auth.openai.com
// (chatgptauth.Issuer) and nowhere else.
func chatgptTokenSource(path string) *chatgptauth.TokenSource {
	chatgptTokenSourcesMu.Lock()
	defer chatgptTokenSourcesMu.Unlock()
	src, ok := chatgptTokenSources[path]
	if !ok {
		src = chatgptauth.NewTokenSource(path, chatgptauth.NewAuthClient())
		chatgptTokenSources[path] = src
	}
	return src
}

// newChatGPTOpenAIAdapter builds the openai adapter for
// TRACKER_OPENAI_AUTH=chatgpt. It signs requests with the ChatGPT sign-in in
// the token file and sends them only to chatgptBackendURL. It reads no API
// key, base URL or gateway setting, so the bearer never reaches a planted or
// stale one. A missing token file is no error here: the adapter's first call
// fails with chatgptauth.ErrNotSignedIn, and a pipeline that never calls
// openai still runs.
func newChatGPTOpenAIAdapter() (llm.ProviderAdapter, error) {
	path, err := chatgptauth.DefaultPath()
	if err != nil {
		return nil, fmt.Errorf("openai ChatGPT sign-in: %w", err)
	}
	return openai.New("",
		openai.WithChatGPTAuth(chatgptTokenSource(path), chatgptauth.UserAgent()),
		openai.WithBaseURL(chatgptBackendURL),
	), nil
}

// NewLLMClient builds a standalone LLM client from Config for embedders that need
// model calls outside a pipeline run — e.g. request classification or routing.
// Only Provider, GatewayURL, and GatewayKind are consulted; Model, LLMClient, and
// the rest are ignored. It carries the same transport-retry middleware as a run's
// client. The caller owns Close(). With TRACKER_OPENAI_AUTH=chatgpt, openai uses
// the ChatGPT sign-in, and no gateway or base-URL setting applies to it.
func NewLLMClient(cfg Config) (*llm.Client, error) {
	return buildClient(cfg.Provider, cfg.GatewayURL, cfg.GatewayKind)
}

// buildClient creates an LLM client from environment variables with
// base URL support and retry middleware. If provider is non-empty, only
// that provider is configured (returns error if unknown).
// gatewayURL is the gateway root URL from Config.GatewayURL; gatewayKind
// is the matching Config.GatewayKind (empty = cf-aig default). Both are
// consulted after per-provider *_BASE_URL env vars and before the
// TRACKER_GATEWAY_URL / TRACKER_GATEWAY_KIND env-var fallbacks (see
// providerwire.ResolveProviderBaseURLWithGateway).
//
// TRACKER_OPENAI_AUTH=chatgpt changes how openai registers: from the ChatGPT
// sign-in (newChatGPTOpenAIAdapter) instead of OPENAI_API_KEY, so a machine
// with no API keys still builds a client. An invalid switch value is an
// error whichever provider is asked for.
func buildClient(provider, gatewayURL string, gatewayKind GatewayKind) (*llm.Client, error) {
	mode, err := chatgptauth.ModeFromEnv()
	if err != nil {
		return nil, err
	}
	constructors, err := providerwire.ProviderConstructors(provider, gatewayURL, string(gatewayKind))
	if err != nil {
		return nil, err
	}
	var extra []llm.ProviderAdapter
	if mode == chatgptauth.ModeChatGPT {
		// The env-built openai adapter never registers in this mode, and with
		// it go OPENAI_API_KEY, OPENAI_BASE_URL and every gateway setting.
		delete(constructors, "openai")
		extra, err = chatgptExtraAdapters(provider)
		if err != nil {
			return nil, err
		}
	}

	client, err := llm.NewClientFromEnvWith(constructors, extra...)
	if err != nil {
		return nil, wrapGatewayRouteRefused(err)
	}

	// LLM transport retries handle transient API errors (rate limits, 5xx).
	client.AddMiddleware(llm.NewRetryMiddleware(
		llm.WithMaxRetries(3),
		llm.WithBaseDelay(2*time.Second),
	))

	return client, nil
}

// chatgptExtraAdapters returns what ChatGPT mode registers beside the
// env-built adapters: the ChatGPT-mode openai adapter, or nothing when the
// caller asked for a different provider.
func chatgptExtraAdapters(provider string) ([]llm.ProviderAdapter, error) {
	if provider != "" && provider != "openai" {
		return nil, nil
	}
	adapter, err := newChatGPTOpenAIAdapter()
	if err != nil {
		return nil, err
	}
	return []llm.ProviderAdapter{adapter}, nil
}

// GatewayKind selects the path convention used when TRACKER_GATEWAY_URL is
// set. The default (cf-aig) matches Cloudflare AI Gateway's per-provider
// subpath convention; bedrock targets the 2389 bedrock-gateway Worker which
// uses native SDK URL paths.
//
// See docs/superpowers/specs/2026-06-01-issue-274-bedrock-gateway-integration-design.md.
type GatewayKind string

const (
	// GatewayKindCFAIG routes via Cloudflare AI Gateway path conventions:
	// /anthropic, /openai, /google-ai-studio, /compat. Default.
	GatewayKindCFAIG GatewayKind = "cf-aig"

	// GatewayKindBedrock routes via the 2389 bedrock-gateway Worker which
	// translates SDK requests to AWS Bedrock Converse. Uses native SDK
	// URL conventions: empty suffix for Anthropic, /v1 for OpenAI and
	// Gemini. openai-compat is not supported on this gateway.
	GatewayKindBedrock GatewayKind = "bedrock"
)

// ErrGatewayRouteRefused is returned by the strict resolver functions when
// a gateway URL is configured but the (kind, provider) pair is unsupported
// or the kind is unknown. Surfacing this as an error prevents the silent
// SDK-default fallback (e.g. openai-compat defaulting to openrouter.ai)
// that contradicts the documented fail-closed semantics of #276.
var ErrGatewayRouteRefused = errors.New("gateway route refused: kind/provider combination unsupported or unknown")

// wrapGatewayRouteRefused makes an error carrying the internal
// providerwire.ErrGatewayRouteRefused match the exported
// ErrGatewayRouteRefused sentinel. The root declaration stays the public
// errors.New value (unchanged exported symbol); Error() and Unwrap() are
// passed through unchanged.
func wrapGatewayRouteRefused(err error) error {
	if err == nil || !errors.Is(err, providerwire.ErrGatewayRouteRefused) {
		return err
	}
	return &gatewayRouteRefusedError{err: err}
}

// gatewayRouteRefusedError forwards Error()/Unwrap() to the wrapped error and
// matches the root sentinel under errors.Is.
type gatewayRouteRefusedError struct{ err error }

func (e *gatewayRouteRefusedError) Error() string { return e.err.Error() }
func (e *gatewayRouteRefusedError) Unwrap() error { return e.err }
func (e *gatewayRouteRefusedError) Is(target error) bool {
	return target == ErrGatewayRouteRefused
}
