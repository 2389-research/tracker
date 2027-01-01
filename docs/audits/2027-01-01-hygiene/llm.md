# Hygiene audit — llm

## Scope

Read-only audit at `main` **9e05ceab** (working tree clean).

| path | prod files | LOC |
|---|---|---|
| `llm/*.go` (22 files: client, client_trace_stream, errors, stream, stream_errors, stream_idle, types, trace, trace_logger, pricing, catalog, billing, usage_limit, ratelimit, retry, failover, token_tracker, token_tracker_cost, format, provider, provider_options, middleware) | 22 | 4,461 |
| `llm/anthropic/` (adapter, adapter_sse, translate, translate_response) | 4 | 1,091 |
| `llm/openai/` (adapter, adapter_sse, chatgpt, translate, usage) | 5 | 1,520 |
| `llm/google/` (adapter, translate, usage) | 3 | 993 |
| `llm/openaicompat/` (adapter, adapter_stream, stream_error, translate) | 4 | 1,292 |
| **total** | **38** | **8,550** |

Tests read for seam context (`*_test.go` in the same five directories, ~15.7k LOC) but not audited line-by-line.

---

## 1. SEAMS & STRUCTURE

### F1 [P1] Four SSE read loops, two implementations — one of them is the pre-#573 shape
- `anthropic/adapter.go:275-302`, `openai/adapter.go:296-318`, `google/adapter.go:234-255` all use `bufio.NewReaderSize(body, 256*1024)` + `llm.ReadSSELine` + `llm.ClassifySSERead`.
- `openaicompat/adapter_stream.go:101-113` uses `bufio.NewScanner` with a hard `1024*1024` cap (`:103`) plus its own `streamProgressReader` (`:57`, `:79-90`) and its own error classifier `streamReadError` (`:115-126`).
- `llm/stream_idle.go:82-85` states: *"It is the single read primitive every adapter SSE loop uses so the idle reset lives in one place."* That is false for `git grep ReadSSELine` — openaicompat never calls it.
- Consequence: an openai-compat SSE `data:` line over 1 MiB is still truncated into `"openai-compat: SSE scan error"` — the exact defect #573 fixed in the other three adapters (`anthropic/adapter.go:271-274` documents it).
- **Seam:** one exported `llm.SSEEventLoop` (see F37) that all four call with a payload callback. *Why it smooths development:* a 5th adapter is a decoder, not a loop, and an SSE-transport fix lands once.

### F2 [P1] Adapter HTTP envelope duplicated 4× (~170 LOC each, near-identical)
Side-by-side, these blocks are the same code with different names:

| element | anthropic | openai | google | openaicompat |
|---|---|---|---|---|
| `WithBaseURL`/`WithHTTPClient`/`WithStreamIdleTimeout` + `New` | `adapter.go:39-87` | `adapter.go:37-90` | `adapter.go:34-74` | `adapter.go:39-75` + `adapter_stream.go:19-21` |
| apiKey/baseURL quote-trim | `:83-85` | `:81-88` | `:70-72` | `:65-73` |
| `Complete` (translate→Do→status→translateResponse→Provider/Latency/RateLimit) | `:95-135` | `:99-141` | `:92-134` | `:83-127` |
| `Stream` + `streamRequest` | `:154-212` | `:154-202` | `:137-186` | `adapter_stream.go:24-69` |
| `streamClient` (copy with `Timeout = 0`) | `:227-231` | `:210-217` | `:192-196` | `adapter_stream.go:73-77` |
| `buildStreamBody` (marshal, set `stream:true`) | `:234-245` | `:262-273` | (folded into translate) | (`translateRequest(req,true)`) |
| `parseSSE` + `processSSELine` line dispatch | `:275-324` | `:296-335` | `:234-265` | `adapter.go:168-179` |
| `&http.Client{Timeout: 5 * time.Minute}` | `:75-77` | `:73-75` | `:62-64` | `:58-60` |

`llm` already hosts the shared adapter primitives (`stream_idle.go`, `provider_options.go`, `ratelimit.go`), so the seam exists — it just stops short. Candidates: `llm.StreamClient(*http.Client)`, `llm.DefaultHTTPTimeout`, `llm.BuildStreamBody(translate, ...)`. *Why it smooths development:* the four adapters' drift (F27, F28, F29, F30) is all "one of four copies changed".

### F3 [P2] Provider-name literals repeated 4-5× per package
`"anthropic"` at `anthropic/adapter.go:91,120,128,197` and `adapter_sse.go:47,60`; `"openai"` at `openai/adapter.go:94,128,258` and `openai/chatgpt.go:182,252,287,312`; `"gemini"` at `google/adapter.go:78,119,130,176,357`; `"openai-compat"` at `openaicompat/adapter.go:79,114,122`, `stream_error.go:166`, `adapter_stream.go:60`. One `const providerName = "..."` per package used by `Name()` and every error/status call would make the accounting label (`Client.UsageLabel`, `client.go:270-289`) a one-line change.

### F4 [P2] `WithExtraHeaders` is missing from the one adapter that needs it most
Present in `anthropic/adapter.go:46-52` and `openai/adapter.go:44-50` ("gateway authentication (e.g., cf-aig-token for Cloudflare AI Gateway)"). Absent from `openaicompat/adapter.go:35-50`, which is *the* custom-gateway adapter (`pricing.CustomProvider`, `pricing.go:52`, `pricing.go:101`). Callers: `cmd/tracker-swebench/agent-runner/providers.go:29,40`; `internal/providerwire/adapters.go:53-63` cannot pass headers to openaicompat at all.

### F5 [P2] Layering: the `llm` library imports the app's `internal/diag`
`llm/pricing.go:9,290` (`diag.Warnf`) and `llm/anthropic/adapter.go:17,142-150` (`diag.Warnf` + direct `os.Getenv("TRACKER_DEBUG")` at `:144`). `internal/envpolicy/table.go:41` registers the same env var. `llm` is imported by `llm/*`, `internal/providerwire`, `cmd/tracker-swebench`; a diagnostics callback (one `llm.Logger`/`func(string, ...any)` option) keeps the library free of the app's output policy and makes the two warning sites testable without a capture pipe.

### F6 [P3] Naming: `llm/google` reports provider `"gemini"`
`google/adapter.go:78` returns `"gemini"`; `client.go:88-89,93` (`providerEnvKeys`, `providerPriority`) key on `"gemini"` while the package/dir is `google` and `internal/providerwire/adapters.go:42` has both names in one function (`NewGeminiAdapter` → `google.New`). The ABOUTME (`google/adapter.go:1`) already says Gemini, so the package name could have matched.

### F7 [P3] Dead wire fields: `Response.Warnings`, `Usage.Raw`
`types.go:329` `Warnings []Warning` and `types.go:243` `Raw any` are never populated by any adapter (`grep` prod+test: no assignment). `Warnings` is nevertheless plumbed through `StreamAccumulator` (`stream.go:125,165-166,311`) for a producer that does not exist.

### F8 [P3] `stream_errors.go` ABOUTME is narrower than the file; one export is dead
`stream_errors.go:1` says "Classification of in-stream error events (OpenAI and OpenAI-compatible SSE)", but the file also exports `StreamErrorCode` (`:15-31`) and is the classifier for `openai/adapter_sse.go:308-313` and `openaicompat/stream_error.go:166`. `ErrorFromOpenAICode` (`stream_errors.go:36-38`) has zero references repo-wide (prod and test).

### F9 [P3] `isContextError` defined twice
`llm/stream_idle.go:124-126` and `openaicompat/adapter.go:309-313` — identical bodies; the second reimplements an unexported package-private helper of the package it imports. Falls out for free when F1 lands.

---

## 2. DUPLICATION

### F10 [P1] Two overlapping "is this billing/exhaustion text" tables, plus three copies of the same contains-any helper
- `errors.go:264-275` `exhaustionPhrases` vs `billing.go:17-24` `billingSignals`: 4 of 6 entries shared (`credit balance`, `too low to access`, `insufficient_quota`, `insufficient quota`); each owns one the other lacks (`billingSignals` adds `quota exceeded`, `exceeded your current quota`; `exhaustionPhrases` adds `billing hard limit`, `credits are depleted`).
- Two classifiers consume them: `isExhaustionText` (`errors.go:293-300`, used by `errorFor429` and `errorForRetryableText`) and `hasBillingSignal` (`billing.go:53-61`, used by `IsBillingError` and `errorForUnclassified` at `stream_errors.go:98`). A one-line edit to a phrase list changes "pause the run" behaviour in one path and not the other.
- Three identical loop helpers: `containsAny` (`errors.go:307-314`), `hasBillingSignal` (`billing.go:53-61`), `hasUsageLimitSignal` (`usage_limit.go:39-47`).
- **Seam:** one `signalPhrases` table (`llm/errors.go`) + one `containsAny`, with `isExhaustionText`/`hasBillingSignal` derived from it. *Why it smooths development:* one place to add a provider's new quota wording, and `billing_test.go`/`errors_test.go` stop asserting two different vocabularies.

### F11 [P1] Test harness duplicated per adapter: ~300 identical test lines
- `anthropic/adapter_idle_test.go` (117), `openai/adapter_idle_test.go` (114), `google/adapter_idle_test.go` (113): **95 lines are literally common**; the diff between anthropic and openai is 4 hunks (opening frame + model string). `openaicompat/adapter_idle_test.go` (155) is a 4th restatement with a different ABOUTME (`:1-2`).
- All four `*/traced_parity_test.go` (121/118/99/112 = 450 LOC) share **59 exact lines**: build `llm.NewClient(WithProvider(New("test-key", WithBaseURL(url))))`, run untraced `Complete` and traced `Complete` (`TraceObservers: []llm.TraceObserver{llm.TraceObserverFunc(...)}`), assert ID/Model parity, then assert a streamed 429 keeps `Retry-After`.
- **Seam:** `internal/llmtest` (or `llm/llmtest`) exporting `HangingSSEServer`, `Collect`, `ParityClient`, `AssertRetryAfter`, `DrainUntilClose`. *Why it smooths development:* a new provider adapter starts with 2 test files instead of 8, and the parity invariant is asserted in one place.

### F12 [P2] `drainStream` + `completeChatGPT` re-implement `llm.drainEvents` + `Client.completeWithTrace`
- `openai/chatgpt.go:109-113` `drainStream` is a verbatim copy of `llm/client_trace_stream.go:17-20` `drainEvents`.
- `openai/chatgpt.go:82-108` `completeChatGPT` re-does the fold: `context.WithCancel` (`:84-85`), cancel+drain on error (`:90-93`), `sawFinish` (`:94`), `llm.StreamEndError` (`:97`), `acc.Response()`, `resp.Provider =`, `resp.Latency = time.Since` — compare `client.go:331-397`. Only `llm.StreamEndError` was shared; the rest was copied.
- **Seam:** `llm.CompleteFromStream(ctx, provider, events) (*Response, error)` used by both. *Why it smooths development:* the "stream that closed without finish is retryable" rule (#701) is stated twice today and will be fixed twice.

### F13 [P2] Two crypto/rand hex ID generators
`openai/chatgpt.go:70-75` `newSessionID` (16 bytes, ignores `rand.Read` error with a comment) vs `llm/trace.go:22-28` `NewCallID` (8 bytes, returns `""` on error). Same intent, two implementations three files apart.

### F14 [P2] `compatRateLimit` is a byte-copy of `openaiRateLimit`
`openaicompat/adapter.go:129-138` vs `openai/adapter.go:146-151` — same five header names, same `llm.ResetDuration`. The compat copy also contradicts its own comment (see F21).

### F15 [P2] `ProviderOptions` map-lookup boilerplate ×3
`anthropic/translate.go:222-240` (`autoCacheEnabled`), `anthropic/translate.go:286-298` (`extractUserBetaHeaders`) and `openai/translate.go:246-256` (`reasoningEffortFromProviderOptions`) each repeat: nil-map check → `opts, ok := ProviderOptions[p]` → `map[string]any` assertion → key read → default. ~25 lines that one `llm.ProviderOption(req, provider, key) (any, bool)` replaces.

### F16 [P3] `Complete` body ×4 including the same error-prefix strings
`anthropic/adapter.go:95-135`, `openai/adapter.go:99-141`, `google/adapter.go:92-134`, `openaicompat/adapter.go:83-127`: identical sequence and identical `fmt.Errorf("<pkg>: translate request: %w")` / `"<pkg>: create request: %w"` shape. `openaicompat/adapter.go:102-111` additionally has a unique 10 MB `io.LimitReader` guard (`maxResponseSize`, `:24`) that no sibling has — another asymmetry hiding in the copy.

---

## 3. COMPLEXITY HOTSPOTS

### F17 [P2] The 500-line gate is being managed by hand-carving files, not by seams
Largest prod files: `google/translate.go` 502, `openai/translate.go` 495, `anthropic/translate.go` 466, `google/adapter.go` 448, `openaicompat/translate.go` 406. Two files say so out loud: `anthropic/adapter_sse.go:2` *"Split from adapter.go (file-size ratchet); behavior-preserving."* and `openai/adapter_sse.go:2` *"Split from adapter.go to keep files under 500 lines."* That works for the gate but leaves transport and SSE semantics in two files joined by an unexported method pair. `google/adapter.go` is the outlier: it refuses to split (transport `:34-196` + SSE state machine `:203-448` in one file, `geminiStreamState` at `:210`).

### F18 [P2] Positional parameter lists that are quietly mis-orderable
- `llm.RateLimitFromHeaders(h, reqRemaining, reqLimit, tokRemaining, tokLimit, reset string, resetKind)` — `ratelimit.go:42-49`: five adjacent `string` params of which swapping `remaining`/`limit` type-checks and silently inverts the metrics. Call sites: `anthropic/adapter.go:217-220`, `openai/adapter.go:147-150`, `openaicompat/adapter.go:134-137`.
- `anthropic.Adapter.processSSELine(line, eventType string, ch, emitProviderEvents bool, blockTypes map[int]string, inputUsage **anthropicUsage)` — `anthropic/adapter.go:305` — 6 params including a `**anthropicUsage` out-parameter. Its three siblings thread a state struct (`openaicompat/adapter.go:159-165` `sseState`, `google/adapter.go:210-215` `geminiStreamState`); anthropic is the odd one out and the hardest of the four to extend.
- `google.Adapter.processCandidate(candidate, chunk, ch, state)` — `google/adapter.go:362` — passes both a candidate and its parent chunk so one field of the chunk is reachable.

### F19 [P2] Densest logic clusters
- `openai/adapter_sse.go:70-114` — dispatch split across `handleSSEData` → `handleSSEDataCoreEvents` → `handleSSEDataOtherEvents` (three functions for one switch, with a `default:` in the last that emits a provider event the other two never do); plus `sseErrorEvent.detail()` (`:261-275`) merging four error shapes through a 5-element slice and `firstNonEmpty` (`:277-281`).
- `openaicompat/stream_error.go:56-153` — five-function "is this JSON value empty" recursion (`isEmptyErrorValue` → `isEmptyJSON` → `allEmpty`/`allEmptySlice`, `:74-115`) plus a three-fallback classifier (`streamErrorFromRaw`, `:122-139`) and an array-wrapping recovery (`undecodableErrorChunk`, `:146-153`). Correct and well-commented, but it is 100 lines of structural guessing that no sibling adapter has: openai handles the same problem in 4 lines (`openai/adapter_sse.go:284-306`).
- `anthropic/adapter_sse.go:12-29` is the cleanest of the four dispatch layers — worth making the template.

### F20 [P3] `StreamAccumulator` carries three concerns in one 13-field struct
`stream.go:91-127`: text/reasoning content (`textOrder`/`textParts`/`reasoning*`/`redactedThinking`), tool call state (`toolCalls`/`activeToolCall`/`activeToolArgs`), and response metadata overlay (`respID`/`respModel`/`respRaw`/`respWarnings`/`respRateLimit`). `mergeFullResponse` (`:152-171`) and the overlay block in `Response()` (`:306-312`) exist only for the third concern; pulling those into a `responseMeta` value would shrink both and give F12's `CompleteFromStream` something to reuse.

---

## 4. DEAD / STALE

### F21 [P2] Comment describes the opposite of the code — `compatRateLimit`
`openaicompat/adapter.go:129-133`: *"Compat endpoints (Meta included) send the OpenAI header names but no reset header, so the reset lookup name is empty and ResetAt stays nil when no reset header is present."* The call at `:134-137` passes `"x-ratelimit-reset-requests"` with `llm.ResetDuration`, and `llm.RateLimitFromHeaders` (`ratelimit.go:42-49`) will populate `ResetAt`. A reader trusting the comment will mis-debug the first non-nil `ResetAt`.

### F22 [P2] Stale invariant: "the single read primitive every adapter SSE loop uses"
`llm/stream_idle.go:82-85`; contradicted by `openaicompat/adapter_stream.go:57,79-90,102-109`. Same file's ABOUTME (`:1`) claims the helpers are "shared by the provider adapters". Either finish the sharing (F1/F37) or scope the claim to three adapters.

### F23 [P2] Three exported error types with no producer and no consumer
`errors.go:176` `AbortError`, `:181` `InvalidToolCallError`, `:186` `NoObjectGeneratedError` — zero references anywhere in the repo, prod or test. They sit in the "Non-provider SDK errors" block (`:173`) that `tracker_failure.go` classifies from; the live entries there (`RequestTimeoutError` `:144`, `ContentFilterError` `:104`) are referenced from `tracker_failure.go:103,125`.

### F24 [P2] Dead exports
`stream_errors.go:36-38` `ErrorFromOpenAICode` — 0 callers repo-wide (prod and test). `trace.go:229-233` `TraceBuilder.Events` — only `llm/trace_test.go:31,69,94,119`; production uses `processAndNotify`'s slice arithmetic (`client.go:409-414`) instead.

### F25 [P3] Doc comments attached to the wrong declaration
- `client.go:81-84` — *"NewClientFromEnv creates a Client by reading API keys…"* is glued above `var providerEnvKeys` (`:85`); the real `func NewClientFromEnv` at `:95` has no doc. (`go doc` shows the sentence on the var.)
- `errors.go:14-16` — *"// SDKError is the base error type for all errors in the LLM package."* sits above `var ErrNoProviders` (`:18`) and gets merged into the ErrNoProviders comment; `type SDKError` (`:20`) is undocumented.
- `usage_limit.go:49` — *"// resetTimestampRe matchers extract the reset/resume-after time…"* names a symbol that does not exist; the vars are `rfc3339ResetRe` (`:56`) and `epochResetRe` (`:60`).

### F26 [P3] Issue numbers are the only record of several invariants
`#573` (`anthropic/adapter.go:274`), `#575/#576/#577` (`stream_idle.go:19,22`), `#605` (`stream.go:121`, `client.go:355`), `#617` (`ratelimit.go:2`), `#684` (`stream_errors.go:50`), `#701` (`client_trace_stream.go:1`), `#487` (`billing.go:2`), `#558/#570` (`catalog.go:1`). Not wrong, but there is no in-repo index; each comment is a dangling pointer for anyone without GitHub access. Low-cost fix: one `llm/doc.go` table mapping each `#NNN` to the invariant it guards.

---

## 5. CONSISTENCY

### F27 [P1] Three different in-stream error classifiers → different typed errors for the same text
- openai: `openAIStreamError` → `llm.ErrorFromOpenAIStreamError` (`openai/adapter_sse.go:308-313`) — includes the text overrides: exhaustion → `QuotaExceededError`, usage-limit → non-retryable `UsageLimitError` (`stream_errors.go:206-214`), and appends `(code=%q, type=%q)` (`:164`).
- openaicompat: `compatStreamError` → same function (`openaicompat/stream_error.go:157-166`) — agrees with openai.
- anthropic: `llm.ErrorFromStatusCode(anthropicErrorTypeToStatus(errType), msg, "anthropic")` (`anthropic/adapter_sse.go:58-61`), where the type→status map is local (`:67-77`). This routes a 429 through `errorFor429` (`errors.go:281-286`) only: an Anthropic stream error whose text is a subscription usage-limit stays a **retryable `RateLimitError`** instead of the non-retryable `UsageLimitError` the OpenAI-shaped paths return, so the retry middleware re-hits the cap. No `(code, type)` annotation either.
- google: `llm.ErrorFromStatusCode(chunk.Error.Code, "google: "+msg, "gemini")` (`google/adapter.go:357`) — same gap, plus no `Retry-After` and no annotation; `:350-352` hard-codes `"unknown stream error"` where openai/anthropic synthesize a similar string differently.
- **Seam:** one `llm.ClassifyProviderStreamError(provider, code, errType, msg string) error` wrapping today's `stream_errors.go` chain, called by all four. *Why it smooths development:* it closes a live mis-classification for anthropic/google and makes "which errors pause the run" a property of `llm` alone.

### F28 [P2] A failed stream connect is `NetworkError` on three adapters, `StreamError` on openaicompat
`anthropic/adapter.go:187-189`, `openai/adapter.go:244-247` (via `postStream`), `google/adapter.go:165-169` return `*llm.NetworkError`. `openaicompat/adapter_stream.go:50-53,92-97` returns `*llm.StreamError` when the idle guard fired and `*llm.NetworkError` otherwise. Both are `Retryable() == true` (`errors.go:160-168`), so retry behaviour agrees, but a caller type-asserting `*llm.NetworkError` (or a log line naming the kind) sees different results for the same condition. The three `ClassifySSERead` adapters surface idle as `StreamError` only *after* headers (`parseSSE`'s `transient` path), so the type depends on which side of the response headers the timeout landed.

### F29 [P2] Error-message prefix convention differs per adapter
`anthropic/adapter.go:110` `"anthropic: %s"` and `google/adapter.go:108` `"google: %s"` fold the adapter name into the `NetworkError` `Msg`; `openaicompat/adapter_stream.go:96` (`err.Error()`) and `openai/adapter.go:246` do not. Same split for SSE read errors: `"anthropic: SSE read error: %v"` (`anthropic:295`), `"openai: SSE read error: %v"` (`openai:311`), `"google: SSE read error: %v"` (`google:274`) — all `%v`-formatted into `SDKError.Msg` *and* kept as `Cause` — vs openaicompat's `"openai-compat: SSE scan error: %w"` (`adapter_stream.go:120`, `%w`).

### F30 [P2] The two timeout knobs live in four files
Each adapter hard-codes the non-stream cap `&http.Client{Timeout: 5 * time.Minute}` (`anthropic:75-77`, `openai:73-75`, `google:62-64`, `openaicompat:58-60`) and independently zeroes it for streams (`streamClient` ×4). The idle default *is* shared (`llm.DefaultStreamIdleTimeout`, `stream_idle.go:23`) — which is exactly why the non-stream cap has no excuse. `llm.DefaultHTTPTimeout` + `llm.StreamClient(*http.Client)` collapses 4×2 sites into one, and makes the "total cap vs idle bound" reasoning (`stream_idle.go:15-22`) readable in one place.

### F31 [P3] `WithStreamIdleTimeout` lives in different files per adapter
`anthropic/adapter.go:64`, `openai/adapter.go:62`, `google/adapter.go:51` declare it with the other options; `openaicompat/adapter_stream.go:19-21` declares it 40 lines away from `WithBaseURL`/`WithHTTPClient` in `openaicompat/adapter.go:39-50`. A reader of adapter.go for openaicompat cannot discover it.

### F32 [P3] Adapters stamp the plain provider name; the accounting label is a `Client`-only concern
`anthropic:128`, `openai:136`, `google:130`, `openaicompat:122` all set `resp.Provider = "<provider"`. `Client.Complete` overwrites it with `c.UsageLabel(adapter.Name())` (`client.go:226,389`). An adapter used directly (any caller outside `Client` — e.g. `cmd/tracker-swebench`, `internal/providerwire` tests) returns a `Provider` that is not the label pricing uses. The asymmetry is documented only in `provider.go:23-34`.

### F33 [P3] Empty-reply diagnostics differ with no stated reason
`anthropic/adapter.go:132,138-151` (`logEmptyResponseIfNeeded`: warns on 0 output tokens with a `TRACKER_DEBUG` raw preview); google instead surfaces `promptFeedback.blockReason` as an error (`google/adapter.go:342-345`); openai and openaicompat have neither. Same user-visible symptom (a silent empty completion), three different treatments.

---

## 6. TEST SEAMS

### F34 [P2] Per-provider fixture sprawl (see F11 for the counts)
Beyond the idle/parity copies, every adapter package carries its own `translate_parity_test.go`, `roundtrip_conformance_test.go`, `adapter_test.go` (+ anthropic's `omitempty_static_conformance_test.go`). `anthropic/adapter_test.go` alone declares `intPtr` (`:1294`) that other packages re-declare.

### F35 [P2] Hand-rolled stdlib in tests
`anthropic/adapter_resilience_test.go:176`: `func errorsAs(err error, target any) bool { return stderrors.As(err, target) }` — a wrapper around the function it aliases, existing only because the test cannot reach `llm`'s internals. `go vet`/`staticcheck` will not flag it as dead.

### F36 [P3] No shared conformance table across adapters
Each provider gets its own copy of the same suites (`*/roundtrip_conformance_test.go`, `*/traced_parity_test.go`, `*/translate_parity_test.go`). `go test ./llm/...` therefore cannot tell you whether four adapters satisfy one invariant table, and adding a 5th adapter means cloning 6 test files. A `llmtest.RunProviderConformance(t, factory)` table would invert it: providers are data, invariants are code.

---

## 7. SEAM OPPORTUNITIES

### F37 [P1] `llm.SSEEventLoop(reader io.Reader, guard *StreamIdleGuard, ctx context.Context, onData func(data []byte, eventType string) bool) error`
One read loop all four adapters call; each keeps only its payload decoder. Deletes `openaicompat`'s `bufio.Scanner`/`streamProgressReader`/`streamReadError` trio (`adapter_stream.go:57-126`) and the three copies of the `ReadSSELine`/`ClassifySSERead`/`transient`-wrapping loop (`anthropic:284-301`, `openai:301-317`, `google:239-254`). *Why it smooths development:* F1's 1 MiB truncation and F22's false invariant both disappear by construction.

### F38 [P2] Two small typed helpers instead of positional string lists
`llm.RateLimitHeaders{RequestsRemaining, RequestsLimit, TokensRemaining, TokensLimit, Reset string; Kind ResetKind}` (F18) and `llm.ProviderOption(req, provider, key) (any, bool)` (F15).

### F39 [P2] `llm.CompleteFromStream(ctx, providerName string, events <-chan StreamEvent) (*Response, error)`
Used by `client.go:331-397` (`completeWithTrace` minus its trace-observer loop) and `openai/chatgpt.go:82-108` (`completeChatGPT`). Also absorbs `drainEvents`/`drainStream` (F12).

### F40 [P3] `llm.DefaultHTTPTimeout` + `llm.StreamClient(*http.Client)`
One home for the non-stream cap and the stream-copy rule (F30), replacing 8 sites across 4 adapters.

---

## Top 5 proposals

| # | title | what changes | cost | risk | payoff |
|---|---|---|---|---|---|
| 1 | One SSE read loop in `llm` | Add `llm.SSEEventLoop` (F37); move openaicompat off `bufio.Scanner`/`streamProgressReader` onto it and onto `llm.ReadSSELine`/`ClassifySSERead`; keep each adapter's payload decoder. Fix `stream_idle.go:82-85`'s claim (F22). | M | Low-med — existing per-adapter idle/resilience tests are the safety net; the 1 MiB change is a behaviour change for oversized compat lines, so land it with its own test | High: kills the 1 MiB truncation, 4→1 loops, 2→1 error classifiers (F28/F29) |
| 2 | One provider stream-error classifier | Add `llm.ClassifyProviderStreamError(provider, code, errType, msg)` over `stream_errors.go`; call it from `anthropic/adapter_sse.go:60` and `google/adapter.go:357` (F27). | S-M | Low — pure refactor plus one intended behaviour change (anthropic/google usage-limit text now yields `UsageLimitError`) | High: closes a real mis-classification; makes "what pauses a run" a property of `llm` |
| 3 | One phrase table + one contains-any | Merge `exhaustionPhrases` (`errors.go:264-275`) and `billingSignals` (`billing.go:17-24`) into one table; derive `isExhaustionText`/`hasBillingSignal` from it; fold `hasUsageLimitSignal` onto `containsAny` (F10). | S | Low — tests already cover both vocabularies (`billing_test.go`, `errors_test.go`) | Med-high: one edit point for new quota wording; removes a latent pause/no-pause disagreement |
| 4 | Shared `internal/llmtest` harness | Move `hangingSSEServer`, `collect`, `drainUntilClose`, parity client + ID/Model/Retry-After assertions into one package; delete the 95 common idle-test lines ×3 and 59 common parity lines ×4 (F11, F34-36). | M | None (test-only) | High: ~300 fewer duplicated test lines; a new adapter starts with 2 test files, not 8 |
| 5 | Per-adapter constant + shared transport helpers | `const providerName` per package (F3); `llm.DefaultHTTPTimeout` + `llm.StreamClient` (F30/F40); `openaicompat.WithExtraHeaders` (F4); move `openaicompat.WithStreamIdleTimeout` into `adapter.go` (F31). | S | Low — mechanical, compile-checked | Med: a provider rename/5th adapter is a handful of edits, not 20 |

### Suggested order
4 (test-only, no prod risk) → 5 (mechanical, unblocks 1) → 3 (S) → 2 (S-M) → 1 (M, the only one with a behaviour change).

### Counts
- P1: 5 findings (F1, F2, F10, F11, F27) + 1 seam (F37) = 6 items
- P2: 19 findings (F3, F4, F5, F12, F13, F14, F15, F17, F18, F19, F21, F22, F23, F24, F28, F29, F30, F34, F35) + 2 seams (F38, F39) = 21 items
- P3: 12 findings (F6, F7, F8, F9, F16, F20, F25, F26, F31, F32, F33, F36) + 1 seam (F40) = 13 items
