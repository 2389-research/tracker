# #782 — Meta Muse Model API wire compatibility

**Status:** research memo (evidence for the next child; changes no code)
**Date checked:** 2026-12-31 (UTC); pricing/[DONE]/context-window corrections added 2026-12-31
**Issue:** [#782](https://github.com/2389-research/tracker/issues/782) (parent: #627)
**Sources:** public documentation and announcements only; listed in §6. No Meta API key is present on this machine (see §5), so no live call was made.

## 0. Verdict

**OpenAI-wire-compatible.** Meta Model API exposes `POST https://api.meta.ai/v1/chat/completions` with the OpenAI `messages` array, OpenAI request and response shapes, Bearer auth, OpenAI tool-call shape, and OpenAI usage fields. Meta's own documentation calls the Chat Completions endpoint "OpenAI-compatible" and says Model API is drop-in compatible with the OpenAI SDK (`dev.meta.ai/docs/protocols/chat-completions`, `dev.meta.ai/docs/overview`).

So tracker's existing `openai-compat` adapter can drive Muse Spark with:

```
OPENAI_COMPAT_API_KEY=<MODEL_API_KEY>
OPENAI_COMPAT_BASE_URL=https://api.meta.ai
```

No new adapter is needed for the core chat loop. The adapter strips a trailing `/v1` from the base URL and appends `/v1/chat/completions`, so `https://api.meta.ai` and `https://api.meta.ai/v1` both resolve to the right endpoint (`llm/openaicompat/adapter.go:72,88`). A **trailing slash is not normalized** (`a.baseURL + chatCompletePath`, adapter.go:88), so `https://api.meta.ai/` or `.../v1/` would request `//v1/chat/completions`; do not add one (Meta's docs use `https://api.meta.ai/v1`).

Caveats to carry into the next child:

1. **`tool_choice` only accepts `"auto"`.** Meta returns 400 for `"none"`, `"required"`, and named choices. Tracker sends `tool_choice: "none"` whenever `tool_access` restricts tools (`agent/session_run.go:94-103`), and its adapter translates `none` and `required` verbatim (`llm/openaicompat/translate.go:269-286`). An agent session with restricted tool access on Meta would fail with 400. This is the one real incompatibility for the openai-compat path.
2. **`stop` is unsupported on reasoning models.** Meta returns 400 if `stop` is set ([chat completions](https://dev.meta.ai/docs/protocols/chat-completions)). Tracker only sends `stop` when the request carries stop sequences, which the agent loop does not set. Pipelines or callers that do set stop sequences would fail on Muse.
3. **`safety_identifier` may be required by the team.** Meta can require a per-end-user identifier on every request ([quickstart](https://dev.meta.ai/docs/quickstart) / [error handling](https://dev.meta.ai/docs/error-handling)). Tracker's `openai-compat` request has no field for it and never sends it. A team with the requirement enabled would get 400.
4. **`data: [DONE]` is documented.** The chat-completions page's raw SSE example ends its loop with `if data == "[DONE]": break` ([chat completions](https://dev.meta.ai/docs/protocols/chat-completions#streaming)), which matches the parser's requirement (`llm/openaicompat/adapter_stream.go:117`, error text at :118). Only the exact Chat Completions mid-stream error frame still needs a live key.
5. **Rate-limit headers are documented but not read by tracker.** Meta sends `x-ratelimit-limit-tokens`, `x-ratelimit-remaining-tokens`, `x-ratelimit-limit-requests`, and `x-ratelimit-remaining-requests`. The `openai-compat` adapter does not build `RateLimitInfo` (only the `anthropic` and `openai` adapters call `llm.RateLimitFromHeaders`).
6. **Reasoning does not carry across turns on Chat Completions.** Meta states this explicitly ([chat completions](https://dev.meta.ai/docs/protocols/chat-completions)); the Responses API and Messages API carry it. Tracker's stream delta struct also ignores `reasoning_content` (usage reasoning tokens are still parsed from `usage.completion_tokens_details.reasoning_tokens`).
7. **Pricing is no longer gapped (dippin-lang#294 shipped; corrected 2026-12-31).** The v0.84.0 pin catalogs `muse-spark-1.3` (1.25 in / 0.15 cached / 4.25 out, context_window 1048576). `EstimateCostForProvider("openai-compat", "muse-spark-1.3", …)` calls `lookupModel` before the custom-provider $0 path (`llm/pricing.go:64-70`), so Muse is priced under `openai-compat` and `--max-cost` binds. Only an uncatalogued id stays $0-by-design — and because `IsPricedForProvider` reports true for any custom-gateway id, no unknown-model warning fires for a truly unknown one.
8. **Context window is not picked up for Meta through `openai-compat` (corrected 2026-12-31).** `ModelContextWindow("openai-compat", "muse-spark-1.3")` returns 0. The catalog already holds the Meta-provider entry (`meta`, context_window 1048576), but `lookupModelPrice` is provider-first and `pricing.LookupProvider("openai-compat", …)` returns a successful **empty** entry for a custom-gateway provider (`ok=true`, zero `ModelPrice`), so `ModelContextWindow` returns 0 at `p.ContextWindow <= 0`. The agent therefore uses its default window instead of Meta's 1,048,576. A fix needs `ModelContextWindow` to fall back to the model-only lookup when the provider-scoped entry is empty or has a zero context window (not just when the lookup fails).

Nothing else blocks: error envelope, HTTP status codes, `Retry-After`, usage fields, tool-call JSON, streaming chunk shape, and base-URL normalization line up with what the adapter already sends and parses.

## 1. The six questions

All answers were read from Meta's public pages on **2026-12-31 (UTC)**.

| # | Question | Answer | Status | Source |
|---|---|---|---|---|
| 1 | Base URL and endpoint path | Base URL `https://api.meta.ai/v1`. Chat Completions is `POST https://api.meta.ai/v1/chat/completions` with an OpenAI `messages` array (`user`, `assistant`, `developer`, `system`, `tool`). A Responses API (`POST /v1/responses`) and an Anthropic-style Messages API (`POST /v1/messages`) also exist on the same host. `GET /v1/models` lists enabled models. | Documented | [overview](https://dev.meta.ai/docs/overview), [protocols](https://dev.meta.ai/docs/protocols), [chat completions](https://dev.meta.ai/docs/protocols/chat-completions), [models](https://dev.meta.ai/docs/models) |
| 2 | Auth | `Authorization: Bearer $MODEL_API_KEY`. Keys are created in the Model API dashboard and have the form `LLM_{numeric_id}_{secret}`. One key and header scheme cover all three request formats. | Documented | [overview](https://dev.meta.ai/docs/overview), [error handling](https://dev.meta.ai/docs/error-handling#401), [quickstart](https://dev.meta.ai/docs/quickstart) |
| 3 | Streaming format (SSE), end marker, error events | `stream: true` returns `text/event-stream` chunks of `chat.completion.chunk`. Text deltas arrive at `choices[0].delta.content`. The final chunk carries `finish_reason`; `choices` can be empty on usage-only or keep-alive chunks. Tool-call arguments stream as `tool_calls` deltas keyed by `index`. `stream_options: {"include_usage": true}` adds a final chunk with `usage` and empty `choices`. Mid-stream failures are documented as a terminal `error` SSE event with `code` and `message` (`response.failed` is Responses-only). The raw SSE example ends with `if data == "[DONE]": break`. **Not verified:** the exact Chat Completions mid-stream error frame is not shown. | SSE shape and `[DONE]` documented; Chat Completions error frame unverified | [chat completions](https://dev.meta.ai/docs/protocols/chat-completions#streaming), [chat completions schemas](https://dev.meta.ai/docs/api-reference/chat-completions/schemas), [streaming cookbook](https://dev.meta.ai/docs/cookbook/streaming-responses), [error handling](https://dev.meta.ai/docs/error-handling#streaming-errors) |
| 4 | Tool / function calling shape | Fully supported on Chat Completions with the OpenAI nested shape: `tools: [{"type": "function", "function": {name, description, parameters}}]`. The model returns an assistant `tool_calls` array (`id`, `type`, `function.name`, `function.arguments` as a JSON string) with `finish_reason: "tool_calls"`. Results go back as `tool` messages with `tool_call_id`. `parallel_tool_calls` defaults to true. `tool_choice` supports only `"auto"`; other values return 400. Function names must match `^[a-zA-Z0-9_.-]+$` with at most one dot. Custom tools (`{"type":"custom"}`) are Responses-API only (Chat Completions answers 400); tool search is on Responses and Messages. | Documented | [tool calling](https://dev.meta.ai/docs/tool-calling), [chat completions schemas](https://dev.meta.ai/docs/api-reference/chat-completions/schemas) |
| 5 | Usage, token accounting, rate-limit headers | Usage fields: `prompt_tokens`, `completion_tokens`, `total_tokens`, plus `prompt_tokens_details.cached_tokens` and `completion_tokens_details.reasoning_tokens`. Rate-limit headers on successful token-based responses: `x-ratelimit-limit-tokens`, `x-ratelimit-remaining-tokens`, `x-ratelimit-limit-requests`, `x-ratelimit-remaining-requests`. `429` and `503` carry `Retry-After`. No reset-time header is documented. | Documented (reset header absent by omission) | [pricing and rate limits](https://dev.meta.ai/docs/pricing-rate-limits#handle-rate-limits), [chat completions schemas](https://dev.meta.ai/docs/api-reference/chat-completions/schemas) |
| 6 | "OpenAI-compatible" claims | Meta: "The endpoint is OpenAI-compatible: point the OpenAI Python SDK or any OpenAI-compatible client at the Model API base URL"; "Model API is drop-in compatible with the OpenAI SDK, the Anthropic SDK, and OpenAI-compatible agent CLIs"; launch blog says "drop-in compatible ... OpenAI SDK and OpenAI-compatible tooling through the Chat Completions and Responses formats". Third parties: Replit CEO quote in Meta's launch post calls it "a clean OpenAI-compatible package"; TypingMind guide repeats "drop-in compatible with the OpenAI SDK". | Documented (Meta and third party) | [chat completions](https://dev.meta.ai/docs/protocols/chat-completions), [overview](https://dev.meta.ai/docs/overview), [build with Muse Spark](https://dev.meta.ai/resources/blog/build-with-muse-spark), [TypingMind guide](https://www.typingmind.com/guide/meta/muse-spark-1.3) |

## 2. Wire shape against tracker's `openai-compat` adapter

| Wire feature | Meta Model API | Tracker `llm/openaicompat` | Result |
|---|---|---|---|
| Endpoint | `https://api.meta.ai/v1/chat/completions` | Strips trailing `/v1` from base URL, appends `/v1/chat/completions` | Match. `OPENAI_COMPAT_BASE_URL=https://api.meta.ai` or `.../v1` both work. |
| Auth | `Authorization: Bearer <MODEL_API_KEY>` | Sets `Authorization: Bearer <key>` and `Content-Type: application/json` | Match. |
| Request fields | `model`, `messages`, `tools`, `max_tokens` (deprecated alias still accepted), `max_completion_tokens`, `temperature`, `top_p`, `response_format`, `stream`, `stream_options` | Sends `model`, `messages`, nested `tools`, `max_tokens` (default 16384), `temperature`/`top_p` when set, `stop` only when set, `response_format` (`json_object` passed; `json_schema` dropped), `stream`, `stream_options.include_usage=true` | Match for normal requests. See caveats below. |
| `stop` | 400 on reasoning models | `stop` is omitted unless the request sets stop sequences | Match in normal agent runs; fails if a caller sets stop sequences. |
| `tool_choice` | Only `"auto"`; `"none"`, `"required"`, named return 400 | Translates `none`, `required`, named choices verbatim to JSON | **Mismatch** when `tool_access` restricts tools (`tool_choice: "none"`). Normal runs omit `tool_choice` unless set. |
| Roles | `user`, `assistant`, `developer`, `system`, `tool`; `system` is accepted and treated at the same level as `developer` | Maps both `system` and `developer` to `system` | Works; Meta recommends `developer`, but `system` carries the same precedence. |
| Streaming | `chat.completion.chunk` SSE, text deltas, tool-call deltas by `index`, final `finish_reason`, optional usage chunk | Parses `data: ` lines, text deltas, tool-call deltas by `index`, usage from the finish or usage-only chunk, requires `[DONE]` | Shape matches; `[DONE]` documented in the page's SSE example. |
| Errors | OpenAI-style `{"error":{message,type,param,code}}`; 400, 401, 402 `billing_error`, 403, 404 `model_not_found`, 413, 429 `rate_limit_error`, 500/503 with `Retry-After` | Maps status codes to typed errors and parses `Retry-After`; 402 maps to `QuotaExceededError`, 429 to `RateLimitError`, 5xx to retryable errors; also handles in-band `{"error":...}` SSE chunks | Match, with one two-sided classification nuance: Meta returns context-window overflow as HTTP 400, which tracker maps to `InvalidRequestError`, not `ContextLengthError`; and tracker's only `ContextLengthError` mapping is 413 (`llm/errors.go:267-268`), while Meta's 413 is `payload_too_large`, so a Meta 413 would be mislabelled as a context overflow. |
| Usage | `prompt_tokens`, `completion_tokens`, `total_tokens`, cached and reasoning details | Parses all four buckets (cached tokens subtracted from input, reasoning tokens recorded) | Match. |
| Rate-limit headers | `x-ratelimit-limit-tokens`, `x-ratelimit-remaining-tokens`, `x-ratelimit-limit-requests`, `x-ratelimit-remaining-requests` | `openai-compat` does not call `RateLimitFromHeaders`; headers are ignored | Gap (metadata only, not routing). |
| Reasoning replay | Not carried across turns on Chat Completions for external keys; Responses and Messages carry it | Stream delta ignores `reasoning_content`; usage reasoning tokens are parsed | Works as plain agent loop; no cross-turn reasoning continuity. |
| Pricing | Pay-as-you-go; Muse Spark 1.3 $1.25 input / $0.15 cached / $4.25 output per M (Standard mode) | `pricing.CustomProvider("openai-compat")` treats unknown ids as unpriced by design ($0, no warning) | Match — the catalog at the v0.84.0 pin prices `muse-spark-1.3` and the provider-aware path checks `lookupModel` first, so `--max-cost` binds; see §3. |

## 3. Consequences for tracker

**`openai-compat` suffices for the wire.** Meta's Chat Completions endpoint matches every shape the adapter sends and parses. The smallest useful follow-up is documentation and example config, not a new `llm/` adapter. The gaps listed in §0 are small, local fixes or live checks.

**`TRACKER_GATEWAY_URL` and suffixes.** `internal/providerwire/gateway.go` maps `openai-compat` to suffix `/compat` under the default `cf-aig` kind, producing `<gateway>/compat`; the adapter then appends `/v1/chat/completions`. There is no Meta-specific suffix. To route Muse through a gateway, the gateway's compat route must target Meta, or `OPENAI_COMPAT_BASE_URL` must point at the gateway path directly. The per-provider env var always wins over `TRACKER_GATEWAY_URL` (`providerwire.ResolveProviderBaseURLWithGateway`). No tracker change is needed for a gateway that speaks OpenAI-compatible chat completions.

**`bedrock` gateway refuses `openai-compat`.** Under `TRACKER_GATEWAY_KIND=bedrock`, the suffix map has no `/compat`, so adapter construction fails closed with `ErrGatewayRouteRefused` (`internal/providerwire/gateway.go:78-81` refusal, `:124-125` bedrockSuffix; `docs/architecture/bedrock-gateway.md`). A Meta-on-openai-compat node therefore cannot use the bedrock gateway path as it stands. The documented workaround is an explicit `OPENAI_COMPAT_BASE_URL`, which bypasses the gateway for that provider. Supporting Meta under bedrock kind is a separate design question and out of scope here.

**Pricing (dippin-lang#294 shipped; corrected 2026-12-31).** What the catalog now holds:

- Meta removed the Contributor-mode model IDs from Model API on 2026-12-16 (`muse-spark-1.3-contributor` and `muse-spark-1.2-contributor` now fail; [contributor tier](https://dev.meta.ai/help/policies-and-privacy/contributor-tier)). Standard mode is the only mode on Model API, with $1.25 input / $0.15 cached / $4.25 output per M for all three Muse Spark versions. The two-tier pricing question in #294 no longer applies to Model API.
- The v0.84.0 pin catalogs the Meta provider: `muse-spark-1.1`, `muse-spark-1.2`, `muse-spark-1.3` at 1.25 input / 0.15 cached / 4.25 output per M, and `muse-spark-1.2-contributor` / `muse-spark-1.3-contributor` at 0.10 in / 0.002 cached / 0.20 out (no 1.1-contributor id); every entry has context_window 1048576. `EstimateCostForProvider` calls `lookupModel` before the custom-provider $0 path, so a Muse run on `openai-compat` is priced and `--max-cost` binds. Only an uncatalogued id stays $0-by-design (and `IsPricedForProvider` returns true for any custom-gateway id, so no unknown-model warning fires). The "unpriced model under an explicit cost ceiling" question from #627 is still independent of Meta and still open.
- **Context window gap:** `ModelContextWindow("openai-compat", "muse-spark-1.3")` returns 0 — `pricing.LookupProvider("openai-compat", …)` returns a successful empty entry for a custom-gateway provider (ok=true, zero ContextWindow), and `ModelContextWindow` returns 0 at `ContextWindow <= 0` — so the agent uses its default window rather than Meta's 1M. A model-only fallback when the provider-scoped entry is empty would close it.

**Rate-limit metadata gap.** Meta's header names match OpenAI's `x-ratelimit-*` names (with no reset header). A small follow-up could make `openaicompat` call `llm.RateLimitFromHeaders` with an empty reset name, so operators get remaining quota on Meta and other compat endpoints. Not required to run Muse.

**`tool_choice: "none"` is the one functional mismatch.** If tracker wants restricted-tool agent sessions on Muse through `openai-compat`, the adapter needs to omit `tool_choice` (and `tools`) for providers that reject `none`, or the restriction path needs a per-provider wire choice like the one already noted for Anthropic, OpenAI, and Gemini in `agent/session_run.go:93-100`. Default agent runs do not set `tool_choice`, so they should work.

**Error classification.** Meta reports context-window overflow as HTTP 400 (`error.type = invalid_request_error`). Tracker maps 400 to `InvalidRequestError`, not `ContextLengthError`, so failure classification in `tracker_failure.go` would miss the context-window signal unless message matching is added. Not a blocker for first contact.

**Public preview and versions.** Meta Model API opened in public preview for US developers on 2026-07-09 with Muse Spark 1.1. Muse Spark 1.3 was announced 2026-09-02 and is now the recommended model id in Meta's docs. Muse Spark 1.1, 1.2, and 1.3 all accept the same Chat Completions request shape.

## 4. What still needs a live API key to confirm

Everything below is unverified from docs alone:

(Resolved from docs: the page's raw SSE example uses `if data == "[DONE]": break`, so item 1 is no longer open.)
2. The exact mid-stream error frame for Chat Completions (the docs describe terminal `error` events under the Responses API and say a mid-stream shutdown arrives as a terminal `error` event; the Chat Completions frame is not shown). Tracker does handle in-band `{"error": ...}` payloads in SSE.
3. Whether the team requires `safety_identifier`, and whether requests without it are rejected by default.
4. Observed `x-ratelimit-*` headers on real responses, including whether any reset header appears.
5. `max_tokens` alias acceptance and `max_completion_tokens` behavior in a real agent turn (documented as accepted; worth a smoke test).
6. Tool-call replay strictness with tracker's serialized history (assistant message with `tool_calls`, omitted `content` vs null, matching `tool_call_id` ordering). Meta states it validates conversation structure more strictly than some providers and returns 400 on mismatch.
7. Streaming usage chunk shape with `stream_options.include_usage=true` (empty `choices`, populated `usage`) as observed on the wire.
8. Context-window overflow status and body shape (documented as 400 with an `invalid_request_error` envelope).
9. `[DONE]` timing relative to the usage chunk and `finish_reason` chunk (the terminator itself is documented; its order is not).
10. Whether Chat Completions emits `reasoning_content` deltas and how that affects latency before the first visible token.

**No key on this machine.** `MODEL_API_KEY`, `META_API_KEY`, `META_MODEL_API_KEY`, `OPENAI_COMPAT_API_KEY`, and `OPENAI_COMPAT_BASE_URL` were all unset in this environment on 2026-12-31. No live request was sent. Every claim above comes from the public pages in §6.

## 5. What this memo does not decide

- Whether tracker should add a first-class `meta` provider name, or document `openai-compat` plus environment variables. The wire evidence says `openai-compat` is enough for the transport.
- How to handle `tool_choice: "none"` for providers that reject it.
- Whether to wire `RateLimitFromHeaders` into `openaicompat`.
- Whether to add Meta models to the pricing catalog (that belongs to dippin-lang#294) or how to treat unpriced models under `--max-cost` (a tracker decision opened in #627).

## 6. Sources

All fetched on 2026-12-31 (UTC).

**Meta official docs**
- Overview: https://dev.meta.ai/docs/overview
- Protocols and choosing an API: https://dev.meta.ai/docs/protocols
- Chat Completions guide: https://dev.meta.ai/docs/protocols/chat-completions
- Chat Completions API reference: https://dev.meta.ai/docs/api-reference/chat-completions/create-chat-completion
- Chat Completions schemas: https://dev.meta.ai/docs/api-reference/chat-completions/schemas
- Tool calling: https://dev.meta.ai/docs/tool-calling
- Error handling: https://dev.meta.ai/docs/error-handling
- Pricing and rate limits: https://dev.meta.ai/docs/pricing-rate-limits
- Quickstart: https://dev.meta.ai/docs/quickstart
- Models: https://dev.meta.ai/docs/models
- Muse Spark model page: https://dev.meta.ai/docs/muse-spark
- Contributor-tier help page (removal notice dated 2026-12-16): https://dev.meta.ai/help/policies-and-privacy/contributor-tier
- Streaming cookbook: https://dev.meta.ai/docs/cookbook/streaming-responses
- Chat completions cookbook: https://dev.meta.ai/docs/cookbook/quickstart-chat-completions

**Meta announcements**
- Build with Muse Spark, now available on Meta Model API (2026-07-08): https://dev.meta.ai/resources/blog/build-with-muse-spark
- Introducing Muse Spark 1.1 (2026-07-09): https://ai.meta.com/blog/introducing-muse-spark-meta-model-api/
- Introducing Muse Spark 1.3 (announced 2026-09-02): https://research.meta.ai/blog/introducing-muse-spark-1-3

**Third party**
- TypingMind Muse Spark 1.3 setup guide (release date 2026-09-02; OpenAI-compatible claim): https://www.typingmind.com/guide/meta/muse-spark-1.3
- Reuters, Meta debuts Muse Spark 1.1 with preview open to developers (2026-07-09): https://www.reuters.com/business/meta-debuts-muse-spark-11-with-preview-open-developers-2026-07-09/

**Tracker code referenced**
- `llm/openaicompat/adapter.go` (base URL normalization, auth header, request path)
- `llm/openaicompat/adapter_stream.go` (SSE parser, `[DONE]` requirement)
- `llm/openaicompat/translate.go` (request/response translation, usage, tool choice)
- `llm/openaicompat/stream_error.go` (in-band SSE error handling)
- `llm/pricing.go` (`EstimateCostForProvider`, `IsPricedForProvider`, `pricing.CustomProvider`)
- `llm/ratelimit.go` (`RateLimitFromHeaders`)
- `llm/errors.go` (status-code error mapping)
- `internal/providerwire/gateway.go` (suffix map, `ErrGatewayRouteRefused`)
- `agent/session_run.go` (`tool_choice: "none"` under restricted tool access)
- `docs/architecture/llm.md` and `docs/architecture/bedrock-gateway.md` (base URL and gateway rules)
