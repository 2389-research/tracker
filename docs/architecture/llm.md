# LLM Subsystem (`llm/`)

The `llm` package is tracker's unified provider-agnostic client. Above it, every LLM-consuming subsystem (the agent session, the autopilot interviewer, the transcript collector) talks to one `llm.Client`. Below it, provider-native adapters translate the shared `Request`/`Response`/`StreamEvent` shapes into Anthropic Messages, OpenAI Responses, Gemini GenerateContent, and OpenAI-compat Chat Completions calls.

The package has three jobs:

1. **Dispatch** — route a `Request` to the right `ProviderAdapter` and run it through a middleware chain.
2. **Translate** — each provider adapter converts between tracker's canonical types and the provider's native wire format, including SSE stream parsing.
3. **Observe** — usage tracking, cost estimation, live trace observation, and retry all plug in as middleware or trace observers.

## Purpose

- Present one `Complete(ctx, req) → resp` API regardless of provider.
- Normalize usage accounting across providers that report tokens differently.
- Price results via `dippin-lang/pricing` (the single source of truth for base input/output rates, #558), with tracker overlaying per-model cache multipliers until dippin ships cache rates.
- Surface provider error classes (auth, quota, rate limit, context length, content filter) as typed errors the pipeline and agent layers can route on.
- Provide a live token-level trace (`TraceObserver`) the TUI and JSONL logger consume without the consumers having to re-parse provider SSE payloads.

## Key types

| Type | File | Description |
|------|------|-------------|
| `Client` | [client.go](../../llm/client.go) | Holds a provider map, default provider, middleware chain, trace observers. |
| `ProviderAdapter` | [provider.go](../../llm/provider.go) | Four methods: `Name`, `Complete`, `Stream`, `Close`. |
| `Request` / `Response` | [types.go](../../llm/types.go) | Canonical request and response envelopes. |
| `Message` / `ContentPart` | [types.go](../../llm/types.go) | Tagged-union content model (text, image, audio, document, tool call, tool result, thinking, redacted thinking). |
| `Usage` | [types.go](../../llm/types.go) | Input / output / total / reasoning / cache-read / cache-write tokens, `EstimatedCost`. |
| `Middleware` / `CompleteHandler` | [middleware.go](../../llm/middleware.go) | One-method interface; onion composition. |
| `TokenTracker` | [token_tracker.go](../../llm/token_tracker.go) | Per-`(provider, model)` `Usage` accumulator (last-observed model retained for back-compat accessors); also a `Middleware`. |
| `RetryMiddleware` | [retry.go](../../llm/retry.go) | Exponential backoff for `Retryable()` errors; honors `RateLimitError.RetryAfter`. |
| `StreamEvent` / `StreamAccumulator` | [stream.go](../../llm/stream.go) | Canonical stream events plus the accumulator that folds them back into a `Response`. |
| `TraceEvent` / `TraceObserver` | [trace.go](../../llm/trace.go) | High-level live trace events (`TraceRequestStart`, `TraceText`, `TraceReasoning`, `TraceToolPrepare`, `TraceFinish`, `TraceProviderRaw`). |
| `ModelInfo` / catalog | [catalog.go](../../llm/catalog.go) | `ID + aliases + context window + max output + capabilities + cache read/write multipliers`. **Base prices are NOT here** — they come from `dippin-lang/pricing` (#558); the catalog carries only capability metadata + the cache-rate overlay. |
| `EstimateCost` | [pricing.go](../../llm/pricing.go) | Canonical cost function — maps `llm.Usage` and calls `dippin-lang/pricing`'s `Cost`; used by `TokenTracker`, agent cost estimation, and CLI summary. |

Errors and their classifications (all implement `Retryable()`):

| Type | Retryable | Typical cause |
|------|-----------|---------------|
| `AuthenticationError` | no | Missing / invalid API key. |
| `NotFoundError` | no | Unknown model ID. |
| `InvalidRequestError` | no | Malformed request, tool schema problem. |
| `ContextLengthError` | no | Request exceeded model context window. |
| `ContentFilterError` | no | Provider refused the request. |
| `QuotaExceededError` | no | Credit/quota exhaustion (incl. HTTP 402): never retried; the run stops in the resumable `OutcomePausedBilling` terminal (#487), detected by `llm.IsBillingError`. |
| `RateLimitError` | yes | Backoff per `RetryAfter` if present. |
| `ServerError` | yes | Provider 5xx, or a stream error whose code is empty or unrecognized (#684). |
| `AccessDeniedError` | no | Forbidden / access denied (e.g. ChatGPT `usage_not_included`). |
| `UsageLimitError` | no | Account usage limit reached (e.g. ChatGPT-plan limit); a non-retryable limit, where a billing pause applies. |
| `RequestTimeoutError` | yes | Client-side request timeout. |
| `NetworkError` | yes | Transport / connection failure. |
| `StreamError` | yes | Mid-stream failure with an unclassified cause (see #684 classification). |
| `ConfigurationError` | no | Missing default provider, unknown provider name. |

All live in [errors.go](../../llm/errors.go).

## Core flow

```mermaid
sequenceDiagram
    participant Caller as agent.Session
    participant Client as llm.Client
    participant MW as Middleware chain
    participant Adapter as ProviderAdapter
    participant HTTP as Provider HTTP API

    Caller->>Client: Complete(ctx, Request)
    Client->>Client: resolveProvider(req)
    Client->>Client: wrap innermost handler<br/>in reverse middleware order
    Client->>MW: invoke outermost handler
    MW->>MW: retry / token-tracking / custom
    MW->>Adapter: Complete(ctx, req)
    alt trace observers present
        Adapter->>HTTP: POST + SSE stream
        HTTP-->>Adapter: events
        loop each SSE event
            Adapter->>Client: StreamEvent
            Client->>Client: TraceBuilder.Process
            Client->>Caller: TraceEvent (live)
        end
        Client->>Client: StreamAccumulator → Response
    else no trace observers
        Adapter->>HTTP: POST (buffered)
        HTTP-->>Adapter: response
    end
    Adapter-->>MW: Response + Usage
    MW->>MW: TokenTracker.AddUsage<br/>(post-response)
    MW-->>Client: Response
    Client-->>Caller: Response
```

The dispatch logic is:

1. `Client.resolveProvider` picks the adapter by `req.Provider` or `c.defaultProvider`. Unknown provider → `ConfigurationError`.
2. `collectTraceObservers` merges client-level and request-level observers.
3. The innermost handler either calls `adapter.Complete` directly (no trace observers) or streams via `completeWithTrace` — the latter enables `ProviderOptions["tracker_emit_provider_events"] = true`, walks the SSE stream through `TraceBuilder`, notifies observers per event, and accumulates into a `Response` via `StreamAccumulator`. Enabling tracing must not downgrade the result: adapters attach the provider `id`/returned `model` (and any `raw`/`warnings`/`rate_limit`) to the stream-start event's `StreamEvent.FullResponse`, which the accumulator retains and overlays so a traced (streamed) completion returns the **same** `Response` metadata as the untraced `Complete` path — agent sessions always trace, so this is the production path (#605). Streaming HTTP-status errors likewise preserve the `Retry-After` hint (`ErrorFromStatusCodeRetryAfter`), matching `Complete`.
   The traced path accepts a stream only once it has seen an `EventFinish` (#701). On an error event it cancels the request and drains the channel before returning, so the adapter's goroutine can finish. A stream that closes without a finish event returns the context's error when the request was cancelled, and otherwise a retryable `StreamError` wrapping `ErrStreamTruncated` (`StreamEndError`, which ChatGPT mode's `Complete` path uses too). So every adapter emits a finish for a finished reply: openai maps `response.incomplete` to finish reason `length` (or its incomplete reason), and openai-compat emits a bare finish at `[DONE]` when the server sent no `finish_reason`.
4. Middleware wraps the handler outside-in (reverse order for onion pattern).
5. The result gets `resp.Provider = adapter.Name()` and `resp.Latency = time.Since(start)` stamped.

Only `Complete` runs through middleware. `Client.Stream` bypasses middleware and returns the adapter's raw event channel directly — streaming callers handle their own retry and accounting.

## Middleware chain

The chain is composed in `Client.Complete`:

```go
handler := CompleteHandler(func(ctx, req) { /* adapter */ })
for i := len(c.middleware) - 1; i >= 0; i-- {
    handler = c.middleware[i].WrapComplete(handler)
}
return handler(ctx, req)
```

Typical chain in the tracker library wiring (see [tracker_client.go](../../tracker_client.go)):

```mermaid
flowchart LR
    Req[Request] --> Retry[RetryMiddleware]
    Retry --> Track[TokenTracker]
    Track --> TraceHook[Trace hook in client]
    TraceHook --> Adapter[ProviderAdapter]
    Adapter --> Resp[Response]
```

- `RetryMiddleware` retries on retryable errors with exponential backoff; it uses `RateLimitError.RetryAfter` when present.
- `TokenTracker` accumulates `resp.Usage` into a per-`(provider, model)` map (a last-observed model is retained for back-compat accessors) — later used for cost attribution.
- The trace hook inside `Client.completeWithTrace` fires even when no middleware is registered.

`Client.AddMiddleware` exists so callers can register a `TokenTracker` after building a client from env (tracker's default path uses this).

## Token tracker and cost

`TokenTracker` has two entry points:

- **Middleware path** — `WrapComplete` captures `resp.Usage` after every successful call, normalizing the model string through the catalog (`normalizeModelID`). This maps versioned IDs like `claude-sonnet-4-5-20250514` back to the canonical catalog entry `claude-sonnet-4-5`. Introduced in v0.20.0 to fix cost underreporting on dated IDs.
- **Manual path** — `AddUsage(provider, usage, model...)` is called by the claude-code and ACP backends, which bypass the unified client. The same normalization runs so external-backend costs show up correctly in the TUI header and CLI summary.

Cost rollup lives in [token_tracker_cost.go](../../llm/token_tracker_cost.go):

- `CostByProvider(resolver)` prices each `(provider, model)` bucket with `EstimateCost`; the resolver supplies a fallback model only for buckets whose model is `""`. The typical resolver is `tracker.Result.Cost` built over `TokenTracker.ObservedModelResolver(fallbackModel)`.
- `TotalCostUSD(resolver)` sums the above.

`EstimateCost(model, usage)` in [pricing.go](../../llm/pricing.go) resolves the model via `dippin-lang/pricing` (`pricing.Lookup`, which handles ID/alias + the dotted/dashed version fold), maps `llm.Usage → pricing.Usage`, and calls `pricing.Cost` for the base input/output charge (#558). It leaves `pricing.Usage.Reasoning` at 0 because `llm.Usage.OutputTokens` already includes reasoning — passing it would double-count. Cache tokens are priced by a tracker overlay (`overlayCacheMultipliers`): **cache reads default to 10% of input; cache writes are 0 by default and 1.25× on Anthropic** (the published 5-minute rate; a per-model `CacheReadMultiplier`/`CacheWriteMultiplier` in the catalog overrides). The overlay is applied only while dippin's `prices.json` carries no cache rates; once it does, dippin's numbers win. A model dippin does not price returns 0 (no hallucinated cost) and logs a one-time warning. `EstimateCostForProvider` and `IsPricedForProvider(provider, model)` (`llm/pricing.go`) are provider-aware: subscription usage labels and custom-gateway providers (`openai-compat`, #637) are priced at $0 **by design** and count as priced, so they never warn. Tracker's run-start unpriced-model warning under a cost ceiling (#627) calls `IsPricedForProvider` to decide.

`dippin-lang/pricing` is the single source of truth for base prices (#558) — tracker retired its own price table. Before that, tracker maintained per-model `InputCostPerM`/`OutputCostPerM` constants in the catalog; those fields are gone.

## Catalog

[catalog.go](../../llm/catalog.go) is a single `defaultCatalog` slice of `ModelInfo` entries ordered **newest-first per provider** so `ListModels(provider)` surfaces the freshest match first. Each entry carries:

- `ID` (canonical).
- `Aliases` (short names users type; resolved by `GetModelInfo`).
- `Provider` (`anthropic`, `openai`, `gemini`, `openai-compat` — note **`gemini`**, not `google`).
- `ContextWindow` and `MaxOutput`.
- `SupportsTools`, `SupportsVision`, `SupportsReasoning`.
- `CacheReadMultiplier` / `CacheWriteMultiplier` (the cache-rate overlay; base input/output prices are NOT in the catalog — they come from `dippin-lang/pricing`, #558).

The v0.20.0 refresh added Claude Opus 4.7 / Sonnet 4.6, GPT-5.4 family, Gemini 3 Flash preview, and Gemini 3.1 Pro preview. See `CHANGELOG.md` entries under v0.20.0.

## Provider adapters

Each adapter under `llm/<provider>/` implements `ProviderAdapter`. The layout is uniform:

- `adapter.go` — HTTP client, `Complete`/`Stream`, `Name`, `Close`.
- `translate.go` — `Request` → provider JSON.
- `translate_response.go` / inline — provider JSON / SSE → `Response`.
- `adapter_sse.go` (OpenAI only) — SSE event handlers split out to keep the adapter file small.

### Anthropic ([llm/anthropic/adapter.go](../../llm/anthropic/adapter.go))

- Endpoint: `POST /v1/messages`, SSE when streaming.
- `response_format: json_object` is injected as a system-level instruction (Anthropic has no native "force JSON" flag in Messages).
- Thinking blocks (`thinking`, `redacted_thinking`) round-trip through the canonical `ContentPart` variants. The request serializer preserves a **present-but-empty** thinking field (`"thinking":""`): Claude 5 (Opus 5 / Sonnet 5 / Fable 5) default to *omitted* thinking and return signature-only blocks that Anthropic requires be replayed unchanged, so `anthropicContent.Thinking` is a `*string` — an empty value serializes as present, while non-thinking blocks that share the struct omit it (#567). A no-argument tool call's `input` is normalized to `{}` at the stream accumulator for the same reason (#568). Both are locked by a **provider round-trip conformance harness** (`roundtrip_conformance_test.go` per provider + a static `omitempty` guard) that fails CI if any translate struct becomes lossy for a required-but-empty field — a mechanical, model-agnostic gate for the whole bug class.
- **`WithExtraHeaders`** lets callers add arbitrary headers (e.g. `cf-aig-token` for Cloudflare AI Gateway). Tracker itself never sets it; `tracker-swebench`'s agent runner sends `cf-aig-token` when `CF_AIG_TOKEN` is set (`cmd/tracker-swebench/agent-runner/providers.go`).

### OpenAI ([llm/openai/adapter.go](../../llm/openai/adapter.go))

- Endpoint: `POST /v1/responses` (the Responses API, not Chat Completions). `openai-compat` targets Chat Completions.
- `response_format: json_object` maps to the native OpenAI `response_format.type = "json_object"` parameter.
- SSE event types include `response.created`, `response.output_item.added`, `response.output_text.delta`, `response.function_call_arguments.delta`, `response.output_item.done`, `response.completed`, `response.in_progress`, and — critically — `error` and `response.failed`.
- **200-OK-with-error gotcha**: the Responses API returns HTTP 200 and signals failure by sending an `error` or `response.failed` SSE event. `handleSSEError` in [adapter_sse.go](../../llm/openai/adapter_sse.go) parses these and converts the `code` field into the right typed error (`AuthenticationError`, `QuotaExceededError`, `RateLimitError`, `ContextLengthError`, `ContentFilterError`, `ServerError`, etc.). Failing to do this would look like a successful empty response. This is an explicit CLAUDE.md invariant: never silently swallow errors.
- OpenAI's spec puts an `error` event's `code` and `message` at the top level and a `response.failed` event's under `response.error`; `sseErrorEvent` merges the first non-empty message, code and type in this order: the top level, `response.error`, a nested `error` object, `response.status_details.error` (pinned by `TestSSEErrorEventDetailOrder`). Both adapters decode the code as `llm.StreamErrorCode`, which takes a JSON string or number, so an odd code can't stop the event, and its message, from being read.
- `llm.ErrorFromOpenAIStreamError` (shared with `openai-compat`; `ErrorFromOpenAICode` is the type-less form) classifies in order: a known code; a code that is an HTTP status (`"401"`, or the number `400` vLLM and OpenRouter send), mapped exactly as that status is over HTTP, so 400/401/403/404 fail at once, 402 pauses as billing, and 429 stays a retryable `RateLimitError` unless its text reports exhaustion (`errorFor429`); the error `type`, for servers that send `code: null` (`invalid_request_error`, `authentication_error` / `auth_error`, `permission_error`, `not_found_error`, `insufficient_quota`, `rate_limit_error`, `billing_error` → `QuotaExceededError`, `request_too_large` → `ContextLengthError`); and otherwise a retryable `ServerError`, because the server took the request before it failed (#684). Whichever step classified it, a known code included (`rate_limit_exceeded`, `server_error`, `internal_error`), an error that would be retried yields to its text (`errorForRetryableText`): exhaustion text maps to `QuotaExceededError`, so the run still pauses (#487; `IsBillingError` never counts a retryable error as billing), and a subscription usage limit maps to a non-retryable `UsageLimitError` so codergen pauses on it at once. The known codes include the Codex backend's plan codes (ChatGPT mode), classified as over HTTP: `usage_not_included` → `AccessDeniedError`, `usage_limit_reached` → `UsageLimitError` (its text gets "usage limit reached" appended when it lacks the words, so `IsUsageLimit` pauses on it); and `billing_not_active` → `QuotaExceededError`. Exhaustion text (`isExhaustionText`, also used by HTTP 429's `errorFor429`) is `insufficient_quota`, "insufficient quota", "credit balance", "too low to access", "billing hard limit", or "exceeded your current quota" without a rate-limit marker ("rate-limit", "rate limit", "per minute", "retry in", `RESOURCE_EXHAUSTED`): Gemini's per-minute 429 uses OpenAI's exhausted-quota wording plus its rate-limits link, so the wording alone is ambiguous. A bare "quota exceeded", which Gemini also uses for per-minute limits, is not exhaustion text, so with a `"429"` code or a rate-limit type it stays retryable. The last step (`errorForUnclassified`: no code, status or type this package knows) has no rate-limit evidence to weigh against the text, so there any billing signal without a rate-limit marker pauses, a bare "quota exceeded" included, as before #684. The compat adapter also surfaces an `error` value that is not the usual object (a bare string, a non-string message, an object with only other fields such as `detail`) instead of reading it as an empty chunk, and a chunk that mentions `error` but is not a JSON object (an array-wrapped error, a truncated chunk) is classified with its raw payload as the message. A placeholder `error` value is no error (`isEmptyErrorValue`): `{}`, `""`, `false`, `0`, `[]`, or an object whose fields are all null or empty, since some servers send one on every successful chunk. A `status` field stands in for a missing code, so `{"status":401,"detail":"Unauthorized"}` fails at once as an `AuthenticationError`. The native Anthropic adapter maps an in-stream `billing_error` to 402, a `QuotaExceededError`. The native adapter merges the first non-empty message, code and type across the shapes it reads, and an event its strict decode rejects is still classified (by whatever code decoded, with the raw payload as the message), not a bare error the retry middleware can't read. The request-side and policy codes the Responses API documents (`invalid_prompt`, the image codes, `bio_policy`, `misalignment_policy_violation`) stay non-retryable. The error text names the code and type.

### Gemini ([llm/google/adapter.go](../../llm/google/adapter.go))

- Endpoints: `POST /v1beta/models/{model}:generateContent` and `:streamGenerateContent?alt=sse`.
- Provider name is `gemini` (the adapter package is `google` but `Name()` returns `gemini`).
- `response_format: json_object` maps to `generationConfig.responseMimeType = "application/json"`.
- `response_format: json_schema` also sets `responseSchema`.

### OpenAI-compat ([llm/openaicompat/adapter.go](../../llm/openaicompat/adapter.go))

- Endpoint: `POST /v1/chat/completions`. Targets any OpenAI-Chat-Completions-shaped API (OpenRouter, LM Studio, vLLM, Together, etc.).
- Maps `ResponseFormat` through the Chat Completions `response_format` field.
- The translator in [openaicompat/translate.go](../../llm/openaicompat/translate.go) preserves tool-call arguments as `json.RawMessage` to avoid re-serialization drift.

## Streaming model

`StreamEvent` ([stream.go](../../llm/stream.go)) is the normalized event enum every adapter emits:

- Text: `stream_start`, `text_start`, `text_delta`, `text_end`.
- Reasoning: `reasoning_start`, `reasoning_delta`, `reasoning_signature`, `reasoning_end`, `redacted_thinking`.
- Tool calls: `tool_call_start`, `tool_call_delta` (argument JSON fragments), `tool_call_end`.
- Terminal: `finish`, `error`.
- Pass-through: `provider_event` (opaque raw bytes).

`StreamAccumulator.Process` folds the event sequence back into a fully-formed `Response.Message` with `ContentPart` entries in insertion order. Adapters that buffer internally (non-streaming path) short-circuit and emit a single `stream_start`, text, tool calls, then `finish`.

## Base URL resolution

Tracker's library entry point (`tracker.Run`, `tracker.NewEngine`) resolves each provider's base URL via `tracker.ResolveProviderBaseURL(provider)` (lax) / `ResolveProviderBaseURLStrict` in [tracker_client.go](../../tracker_client.go); adapter constructors go through `internal/providerwire` with the run's `Config.GatewayURL` / `Config.GatewayKind`. Adapters do not call the resolver themselves.

```mermaid
flowchart TD
    Start([ResolveProviderBaseURLWithGateway])
    KeyCheck{"$PROVIDER_BASE_URL set?"}
    UseKey["Return value"]
    ArgCheck{"gatewayURL arg<br/>(Config.GatewayURL) set?"}
    EnvCheck{"TRACKER_GATEWAY_URL set?"}
    Append["Trim trailing /<br/>+ provider suffix"]
    Empty["Return ''<br/>(SDK default)"]

    Start --> KeyCheck
    KeyCheck -- yes --> UseKey
    KeyCheck -- no --> ArgCheck
    ArgCheck -- yes --> Append
    ArgCheck -- no --> EnvCheck
    EnvCheck -- yes --> Append
    EnvCheck -- no --> Empty
```

Provider → env key / suffix mapping:

| Provider | Env var | Gateway suffix |
|----------|---------|----------------|
| `anthropic` | `ANTHROPIC_BASE_URL` | `/anthropic` |
| `openai` | `OPENAI_BASE_URL` | `/openai` |
| `gemini` | `GEMINI_BASE_URL` | `/google-ai-studio` |
| `openai-compat` | `OPENAI_COMPAT_BASE_URL` | `/compat` |

Per-provider env vars always win. `providerwire.ResolveProviderBaseURLWithGateway` (in `internal/providerwire/gateway.go`) takes a `gatewayURL` / `gatewayKind` argument; the `--gateway-url` / `--gateway-kind` CLI flags set `tracker.Config.GatewayURL` / `GatewayKind` for that run (they do not set process env vars), which take precedence over the `TRACKER_GATEWAY_URL` / `TRACKER_GATEWAY_KIND` fallbacks.

The suffix column above is the `cf-aig` (default) gateway kind. `TRACKER_GATEWAY_KIND=bedrock` selects a different suffix map and fails closed on unsupported (kind, provider) pairs via `ErrGatewayRouteRefused`. See [`bedrock-gateway.md`](./bedrock-gateway.md) for the operator setup recipe, both kinds' suffix conventions, and the bedrock caveats.

OpenAI has an extra normalization step: trailing `/v1` is stripped from the base URL because `responsesPath` already includes the `/v1` prefix. Without this, `OPENAI_BASE_URL=http://localhost:9999/v1` would produce `/v1/v1/responses`.

## Construction

Two paths:

### Explicit

```go
c, err := llm.NewClient(
    llm.WithProvider(anthropic.New(apiKey, anthropic.WithBaseURL(base))),
    llm.WithProvider(openai.New(apiKey)),
    llm.WithDefaultProvider("anthropic"),
    llm.WithMiddleware(llm.NewRetryMiddleware(llm.WithMaxRetries(3))),
)
```

### From environment

```go
c, err := llm.NewClientFromEnv(map[string]func(string) (llm.ProviderAdapter, error){
    "anthropic":     func(k string) (llm.ProviderAdapter, error) { return anthropic.New(k), nil },
    "openai":        func(k string) (llm.ProviderAdapter, error) { return openai.New(k), nil },
    "gemini":        func(k string) (llm.ProviderAdapter, error) { return google.New(k), nil },
    "openai-compat": func(k string) (llm.ProviderAdapter, error) { return openaicompat.New(k), nil },
})
```

`NewClientFromEnv` walks `providerPriority` (`anthropic`, `openai`, `gemini`, `openai-compat`), reads `providerEnvKeys` (including `GOOGLE_API_KEY` as a `GEMINI_API_KEY` alias), and picks the first configured provider as the default. No providers configured → `ConfigurationError` ("no providers configured"). The tracker CLI wraps this error with actionable instructions (see CLAUDE.md §Error surfacing).

## Integration points

- **Above**: `agent.Session.doLLMCall` builds a `Request` with messages, tools, reasoning effort, response format, and registered `TraceObservers` that fan out into `agent.Event`s.
- **Above**: `pipeline/handlers/autopilot.go` reuses the same client for headless gate decisions.
- **Above**: `cmd/tracker/summary.go` reads `TokenTracker.AllProviderUsage()` and `CostByProvider` for the CLI summary.
- **Sideways**: `pipeline/handlers/backend_claudecode.go` and `backend_acp.go` do not use the client at all — they pipe `TokenTracker.AddUsage` directly after parsing their subprocess output.
- **Below**: every adapter owns its own `http.Client` with a 5-minute timeout.

## Gotchas and invariants

- **Provider name is `gemini`, not `google`.** The package path is `llm/google/` for historical reasons, but `Name()` returns `gemini`, the env var is `GEMINI_API_KEY` (with `GOOGLE_API_KEY` as a fallback alias), and every other layer uses `gemini`.
- **OpenAI errors come as 200 + SSE events.** `handleSSEError` is the only place that handles this. Adding a new OpenAI SSE event type without routing it through `handleSSEDataOtherEvents` will silently drop errors.
- **Middleware runs only on `Complete`.** `Stream` bypasses everything — no retry, no token tracking. Callers that stream manually are responsible.
- **Pricing presence lives in dippin now (#558).** A model `dippin-lang/pricing` does not price returns `EstimateCost` = 0 (and a one-time unknown-model warning); adding a tracker `defaultCatalog` entry supplies capability metadata but NOT a price. New/repriced models are adopted by bumping the dippin pin. A guard test (`TestCatalogModelsArePricedByDippin`) fails if a catalog model stops being priced by dippin so it can't silently cost $0. `IsPricedForProvider(provider, model)` is the provider-aware predicate (subscription labels and `openai-compat` count as priced at $0 by design); the engine's #627 run-start warning and `tracker doctor` use it to flag an unpriced model under a cost ceiling.
- **Cache tokens price via the tracker overlay.** Reads default to 10% of input; writes are 0 by default and 1.25× on Anthropic (per-model overrides in the catalog). This overlay applies only while dippin carries no cache rates (`overlayCacheMultipliers` skips it once a dippin entry has a non-zero cache rate). If a provider adds a new cache tier, update the overlay — or dippin, once it owns cache rates.
- **Retry middleware does not reorder errors.** A non-retryable error (auth, quota, context length) is surfaced on the first try, unchanged. `QuotaExceededError` is intentionally non-retryable per CLAUDE.md — retrying against an empty balance is worse than a resumable pause (`OutcomePausedBilling`, #487).
- **Trace observers may block.** `processAndNotify` calls them synchronously on the stream goroutine. Heavy observers should buffer.
- **Base URL resolution order matters at startup only.** Adapters capture their base URL at construction. Changing env vars after `NewClient` has run will not retarget existing adapters.

## Files

- [llm/client.go](../../llm/client.go) — `Client`, `Complete`, `Stream`, middleware composition, env-based construction.
- [llm/middleware.go](../../llm/middleware.go) — `Middleware` interface and `CompleteHandler`.
- [llm/provider.go](../../llm/provider.go) — `ProviderAdapter` interface.
- [llm/types.go](../../llm/types.go) — `Request`, `Response`, `Message`, `ContentPart`, `Usage`.
- [llm/stream.go](../../llm/stream.go) — `StreamEvent`, `StreamAccumulator`.
- [llm/token_tracker.go](../../llm/token_tracker.go) — per-provider accumulator and model normalization.
- [llm/token_tracker_cost.go](../../llm/token_tracker_cost.go) — `CostByProvider`, `TotalCostUSD`.
- [llm/pricing.go](../../llm/pricing.go) — `EstimateCost`.
- [llm/catalog.go](../../llm/catalog.go) — `ModelInfo`, `GetModelInfo`, `ListModels`.
- [llm/retry.go](../../llm/retry.go) — `RetryMiddleware` with `Retryable()` detection.
- [llm/errors.go](../../llm/errors.go) — typed error hierarchy.
- [llm/trace.go](../../llm/trace.go) / [llm/trace_logger.go](../../llm/trace_logger.go) — `TraceBuilder`, `TraceObserver`, file logger.
- [llm/anthropic/](../../llm/anthropic) / [llm/openai/](../../llm/openai) / [llm/google/](../../llm/google) / [llm/openaicompat/](../../llm/openaicompat) — provider adapters.
- [tracker_client.go](../../tracker_client.go) — `ResolveProviderBaseURL` and per-provider adapter factories.

## See also

- [../ARCHITECTURE.md](../../ARCHITECTURE.md) — top-level system view.
- [./agent.md](./agent.md) — the primary consumer of `Complete`.
- [./backends.md](./backends.md) — when the LLM client is *not* on the hot path (claude-code, ACP).
- [./artifacts.md](./artifacts.md) — where per-turn usage lands in `activity.jsonl` and audit reports.
