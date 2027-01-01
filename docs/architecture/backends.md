# Agent Backends (`pipeline/backend.go`, `pipeline/handlers/backend_*.go`)

An agent backend executes a single agent-node run and streams back `agent.Event` values. Tracker ships three:

- **native** — wraps `agent.Session` in-process, uses `llm.Client`, full turn loop with tool registry and compaction.
- **claude-code** — spawns the `claude` CLI as a subprocess, parses NDJSON stream output.
- **acp** — spawns an Agent Client Protocol server (claude-agent-acp, codex-acp, gemini) and talks JSON-RPC over stdio.

All three implement the same `AgentBackend` interface so the `CodergenHandler`, engine, and TUI are backend-agnostic. Selection is per-node (attr `backend: claude-code`) or global (`--backend claude-code`), with a concrete per-node value winning — except `backend: auto`, which an explicit `--backend` overrides.

## Purpose

- Abstract the question "how do we talk to an agent?" behind one interface so pipeline handlers do not branch on backend.
- Let pipelines mix backends — e.g. most agents native, one agent claude-code — in a single run.
- Preserve the live event stream (`agent.Event`) regardless of transport so the TUI, JSONL logger, and transcript collector have identical contracts.

## Interface

```go
// pipeline/backend.go
type AgentBackend interface {
    Run(ctx context.Context, cfg AgentRunConfig, emit func(agent.Event)) (agent.SessionResult, error)
}

type AgentRunConfig struct {
    Prompt       string
    SystemPrompt string
    Model        string
    Provider     string
    WorkingDir   string
    MaxTurns     int
    Timeout      time.Duration
    Extra        any // backend-specific: *ClaudeCodeConfig, *ACPConfig, or *agent.SessionConfig
}
```

One method. One struct. Backends put their own rich config in `Extra`:

- `*agent.SessionConfig` — native backend, lets the caller pass a fully-built session config instead of rebuilding defaults.
- `*ClaudeCodeConfig` — claude-code backend, carries MCP server list, allowed/disallowed tools, budget, permission mode.
- `*ACPConfig` — ACP backend, carries an explicit agent binary override.

## Native model-turn limit

Set `max_turns: -1` on an agent node with `backend: native` (or the
`codergen` alias) to run without a model-turn ceiling:

```text
  agent Work
    backend: native
    max_turns: -1
    prompt: Complete the task and verify the result.
```

This mode stops on normal model completion, cancellation, or the existing
loop, progress, and cost guards. It preserves the caller's context deadline,
tool timeouts, and durable turn snapshots. Fractional turn-budget messages do
not fire because there is no turn budget. Warm continuation overrides cannot
replace unlimited turns with a finite limit.

Omitting `max_turns`, or setting it to zero, keeps the native default of 80.
Positive limits keep their existing behavior. A direct `agent.SessionConfig`
requires a positive `MaxTurns` or exactly `-1`; zero and other negatives are
invalid. The `claude-code` and ACP backends reject negative `max_turns` before
starting an agent; this option describes Tracker's native loop only.

`tracker estimate` uses its existing eight-turn heuristic when a node has no
positive turn limit, including `-1`. Its high estimate is not a spending ceiling
for unlimited nodes; use the existing runtime budgets or a context deadline.

## Comparison

| Dimension | native | claude-code | ACP |
|-----------|--------|-------------|-----|
| Transport | in-process Go | `exec.Command` + NDJSON stdout | `exec.Command` + JSON-RPC over stdio |
| Auth | API keys via `llm.Client`, or for `openai` the ChatGPT subscription (`TRACKER_OPENAI_AUTH=chatgpt`, see [below](#chatgpt-subscription-for-openai)) | Claude Max/Pro OAuth (or API key) | Agent handles auth internally |
| Environment the children see | `exec.CommandEnv` (`agent/exec/command_env.go`, v0.77.0): tracker's env minus names containing `_API_KEY` / `_SECRET` / `_TOKEN` / `_PASSWORD`, `DOCKER_AUTH_CONFIG`, and credential-bearing values (#679) — the agent's bash tool and verify commands. (Workflow tool nodes get the same `CommandEnv` via `buildToolEnv`, and git subprocesses the same credential patterns via `gitSafeEnv`, under every backend — see below) | full env minus five provider keys and their base URLs (`buildEnv`); the Bash commands, hooks and MCP servers `claude` starts inherit what `claude` received, unless the operator exports `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1` | agent process: full env (`buildEnvForACP`); terminal commands Tracker runs for the agent: `exec.CommandEnv` plus the request's variables |
| Env switch | `TRACKER_PASS_ENV=1` passes everything | `TRACKER_PASS_API_KEYS=1` keeps the five keys and base URLs | `TRACKER_STRIP_ACP_KEYS=1` strips eleven provider key / base-URL names from the agent process and from terminal commands; `TRACKER_PASS_ENV=1` lifts the credential filter on terminal commands, never the eleven-name strip |
| Tool registry | tracker's built-ins + custom | claude CLI's built-ins | agent's built-ins |
| Cost accounting | `llm.Usage` via middleware | Parsed from NDJSON `result` message | **Rune-count estimate** (`estimateACPUsage` in `backend_acp.go`): rune counts are summed across all channels per side, then `ceil(runes/4)` applied once per side. Input side = `cfg.Prompt` + `cfg.SystemPrompt` + tool-result payloads (bridge re-sends tool output as next-turn context); output side = collected assistant text + reasoning chunks + tool-call arguments (LLM-produced invocations). `Usage.ReasoningTokens` is derived from reasoning runes alone. The ceiling gives an implicit 1-token minimum for any non-empty side so TokenTracker's zero-early-return doesn't drop short sessions. ACP protocol exposes no native usage surface (`PromptResponse` only carries `StopReason`+`Meta`; no `SessionUpdate` subtype reports tokens). `Usage.Raw` is tagged with `ACPUsageMarker{Estimated:true, Source:"acp-chars-heuristic", Ratio:4}`; `buildSessionStats` reads the marker and copies `Estimated` + `EstimateSource` onto `SessionStats`, from which `Trace.AggregateUsage` OR-propagates the flag into `ProviderUsage.Estimated` and `UsageSummary.Estimated`. The CLI "Tokens by Provider" table suffixes estimated providers with `(estimated)`, `printTotalTokens` renders cost as `~$X.XX usage` when any session was estimated, the TUI header prefixes its cost badge with `~`, and NDJSON `cost_updated` / `budget_exceeded` events carry `CostSnapshot.Estimated` end-to-end. Budget guards (`--max-tokens`, `--max-cost`) enforce against the estimate. `Provider` is set to `"acp"` so per-provider rollups don't bucket ACP under `"unknown"`. |
| Supported models | any provider in tracker's catalog | Anthropic (non-Claude names stripped) | Depends on agent |
| Response format / schema | full `response_format` support | not exposed via CLI flag | agent-dependent |
| MCP servers | not supported directly | `--mcpServers` JSON | node-attr MCP passthrough is not implemented yet (`buildACPMcpServers` returns an empty list; tracked as C8) — `NewSession` gets an empty `McpServers` slice |
| Permission modes | n/a | `plan`, `acceptEdits`, `bypassPermissions`, `default`, `dontAsk`, `auto` | protocol-level |
| Sandbox enforcement | `agent/exec.ExecutionEnvironment` | none from tracker (the `writable_paths` G2 gate refuses this backend) | handler validates paths (v0.20.0) |
| Failure surface | error return; session-level retries | exit-code classification → `OutcomeSuccess`/`Fail`/`Retry` | JSON-RPC error / empty response → error |
| Event stream | full (`EventTurnMetrics`, `EventTurnEnd`, etc.) | NDJSON-derived subset | SessionUpdate-derived subset |

## Selection logic

```mermaid
flowchart TD
    Start([CodergenHandler.Execute]) --> Select[selectBackend]
    Select --> NodeAttr{"node.Attrs['backend']<br/>set?"}
    NodeAttr -- yes --> Value{"value"}
    Value -- claude-code --> EnsureCC[ensureClaudeCodeBackend]
    Value -- acp --> EnsureAcp[ensureACPBackend]
    Value -- "native or codergen" --> EnsureNative[ensureNativeBackend]
    Value -- auto --> Auto[resolveAutoBackend<br/>once per run]
    Auto -- "claude-code" --> EnsureCC
    Auto -- native --> EnsureNative
    Auto -- neither --> Refuse[refuse-to-start<br/>routable OutcomeFail]
    Value -- other --> Err[error: unknown backend]
    NodeAttr -- no --> DefaultFlag{"h.defaultBackendName<br/>(from --backend flag)"}
    DefaultFlag -- claude-code --> EnsureCC
    DefaultFlag -- acp --> EnsureAcp
    DefaultFlag -- "(empty / native)" --> EnsureNative
    EnsureCC --> Run[backend.Run]
    EnsureAcp --> Run
    EnsureNative --> Run
```

A per-node `backend: native|claude-code|acp` wins over the global flag; the one exception is `backend: auto`, which an explicit `--backend` overrides (no probe, nothing recorded). A pipeline with `--backend claude-code` can still mark a node `backend: native` and it will use the in-process session — enabling mixed pipelines.

Backends are lazy:

- `ensureClaudeCodeBackend` mutex-guards construction; retries on failure so installing `claude` mid-run recovers without restarting tracker.
- `ensureNativeBackend` uses `sync.Once` because it needs a single `llm.Client`. If the client is nil *and* the global flag is `claude-code`/`acp`, the error says no API keys are configured and names the provider keys to configure for a native node alongside `--backend <name>`. If no external backend and no client, it says `native backend requires an LLM client — configure API keys or use --backend acp/claude-code`.
- `ensureACPBackend` is mutex-guarded; path validation happens at first `Run` call.

### Lazy LLM client build

Failing to construct an `llm.Client` is **non-fatal** in two cases, because no node will need it:

- the global `--backend` is `claude-code` or `acp` (any client error), or
- `pipeline.ComputeBackendNeeds` finds no agent node — subgraph children included — that resolves to the native backend, i.e. every agent node is `backend: auto`, `claude-code` or `acp`. Only "no providers configured" (`llm.ErrNoProviders`) is deferred here; any other client error (an invalid `TRACKER_OPENAI_AUTH`, a bad gateway kind) still fails construction.

The library owns the rule (`resolveCompleter` / `toleratesMissingClient`, `tracker_client_needs.go`). The CLI builds a client early only to print the headless `note:` line and to have one for a native autopilot interviewer; it leaves `Config.LLMClient` nil when that early build fails and lets the library decide whether the run can start (a reject maps through `engineStartError` to the `no LLM providers configured` hint). A later node that does need native without a client produces the actionable error above.

### `backend: auto`

A per-node value (never a run-wide `--backend` / `Config.Backend`, which reject it). `resolveAutoBackend` (`pipeline/handlers/backend_select.go`) asks the run's `pipeline.BackendResolver`, one per run, shared by pointer with every child registry `NewRegistryFactory` builds, so parallel branches and subgraphs resolve once:

1. An explicit `--backend` wins outright: no probe, nothing recorded, no announcement.
2. On resume, the value recorded in `Checkpoint.BackendResolved` (only `native` or `claude-code` are accepted; anything else fails the resume).
3. `claude` on `PATH`, **not inside the working directory** (a repo-planted binary on an absolute PATH entry is refused), answering `claude --version` within 10 s (`exec.CommandContext` + `WaitDelay`) → `claude-code`, reusing the probed path.
4. The native client exists → `native`; the reason names a slow or refused `claude`.
5. Otherwise a routable refuse-to-start: `no backend available: install Claude Code and run "claude /login" (no API key needed), or run "tracker setup" to add an API key`.

The first resolution emits `EventBackendResolved` once per run (`BackendResolver.ClaimAnnouncement`), e.g. `backend: auto → claude-code (claude 2.1.301 at /opt/homebrew/bin/claude; no API key needed)`; it reaches the activity log, `--json`, the TUI (an info line), the console and `tracker diagnose`. The value is stamped on every checkpoint save and copied to `run.json` as `backend_resolved`. A recorded value that is no longer available refuses with `this run resolved backend: auto to claude-code, which is no longer available; resume with --backend native to switch deliberately` — it never switches silently. If the process dies before the first checkpoint save after resolution, nothing is recorded and a resume probes again. A signed-out `claude` keeps its non-retryable auth failure, with `run "claude /login", or use --backend native with an API key` appended for auto nodes.

### `tool_access: read_only`

The second recognized `tool_access` value (spelled as dippin-lang#54 plans). It stays "restricted" for every #258 bypass guard (`params: permission_mode`, `params: allowed_tools`, `mcp_servers` are ignored); unknown values still disable every tool.

| Backend | Enforcement |
|---|---|
| native | Exactly `read`, `grep_search`, `glob`, filtered after every registration path. The three resolve symlinks and refuse paths outside the workdir and secret-looking files (`.env`, `.env.*` except `.example`/`.sample`, `id_rsa*`, `*.p12`, private-key `.pem`/`.key`): `read` errors, `grep_search` skips, `glob` filters. The request keeps its tools and a read-only base prompt. |
| claude-code | `--tools Read,Glob,Grep`, `--permission-mode dontAsk` with `--allowedTools Read,Glob,Grep`, `--disallowedTools` (the canonical list minus those three), `--strict-mcp-config` with no servers, `--setting-sources user` (a repo's `.claude` hooks don't run). Needs a Claude Code that supports `--tools` and `dontAsk` (tested with 2.1.301). Claude Code's own `Read` is not secret-filtered. |
| acp | Refused before start (`refuseOnUnsupportedBackend`): Tracker can't restrict an out-of-process agent's tools. |

## Native backend

[pipeline/handlers/backend_native.go](../../pipeline/handlers/backend_native.go) is a thin wrapper around `agent.Session`:

1. `buildSessionConfig` — if `cfg.Extra` is a `*agent.SessionConfig`, use it; otherwise start from `agent.DefaultConfig` and overlay `cfg`'s simple fields. This preserves everything the codergen handler built (reasoning effort, compaction, tool-output limits, etc.).
2. `resolveRunEnv` — without `writable_paths` this is the shared env. With it (#272), a fresh `*LocalEnvironment` is built and `setupJail` runs the three refuse-to-start gates (G1 authoring, G2 backend, G3 Landlock probe); a refusal is a `*jailRefusedError` (non-retryable, #642). Under `writable_paths_mode: prefer` (#648) a G3 failure **degrades** instead: the env carries the glob policy on `WriteOpener`/`Remover` but no `CommandWrapper` (Bash is unjailed), and `Run` emits an internal `jail_degraded` agent event **before** the session so the codergen handler can surface `pipeline.EventJailDegraded` ahead of the first turn. G1/G2 refuse in both modes.
3. Wrap the `emit` callback in `agent.EventHandlerFunc`.
4. Create the session with `WithEnvironment(env)` if the backend was given one.
5. Call `sess.Run(ctx, cfg.Prompt)` and return.

No subprocess, no parsing, no re-implementation. This is the reference backend — it gets new features first.

Environment of the commands it runs: the bash tool and verify commands start with `exec.CommandEnv` ([agent/exec/command_env.go](../../agent/exec/command_env.go), v0.77.0) — this process's environment without any variable whose name contains `_API_KEY`, `_SECRET`, `_TOKEN` or `_PASSWORD`, without `DOCKER_AUTH_CONFIG`, and (#679) without any variable whose value carries a credential: a URL with a password, an `http(s)` URL with userinfo, or a Docker `auths` blob (proxy variables are exempt from that value check); `TRACKER_PASS_ENV=1` passes everything through.

That filter is not native-only. Workflow tool nodes start from the same `exec.CommandEnv` (`buildToolEnv`, [pipeline/handlers/tool.go](../../pipeline/handlers/tool.go)) under every backend, `--backend claude-code` and `acp` included. The engine's git subprocesses apply the same credential patterns through `gitSafeEnv` (or its locale-forcing wrapper `gitProbeEnv`): the artifact-commit helpers ([pipeline/git_artifacts.go](../../pipeline/git_artifacts.go)), the WIP-preserve helpers ([pipeline/wip_preserve.go](../../pipeline/wip_preserve.go)), the repo-preflight init/commit/clone/rev-parse calls ([pipeline/git_preflight.go](../../pipeline/git_preflight.go)), `ExportBundle`'s `git bundle create` ([tracker_bundle.go](../../tracker_bundle.go)), and `tracker doctor`'s git probe ([tracker_doctor_git.go](../../tracker_doctor_git.go)). Two git calls use `exec.CommandEnv` directly rather than `gitSafeEnv` (#671): `captureWorkTreeSHA` in [agent/turn_checkpoint.go](../../agent/turn_checkpoint.go), the `turn_checkpoint` HEAD-SHA probe, and the standalone `tracker-swebench` benchmark binary's bare clone. Both live outside the `pipeline` package (which owns `gitSafeEnv`), so they get the credential filter but not the `GIT_*` repo-anchoring strip. Every engine/CLI git subprocess therefore drops credential-shaped variables. `TRACKER_PASS_ENV=1` lifts the credential filter on the tool-subprocess and `gitSafeEnv`/`gitProbeEnv` paths, but those git helpers additionally drop `GIT_DIR`, `GIT_INDEX_FILE`, `GIT_WORK_TREE`, `GIT_OBJECT_DIRECTORY` and `GIT_COMMON_DIR` unconditionally — that strip is a repo-anchoring guard, not a credential one, so the flag does not restore it. What differs per backend is the agent process itself: the `claude` process is never filtered this way, because the substring rule would also remove `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_AUTH_TOKEN` and `AWS_SECRET_ACCESS_KEY`, which it needs for its own API calls. `CommandEnv` reaches the native agent's own children and the terminal commands Tracker runs for an ACP agent; it never reaches the `claude` process or an ACP agent process, nor what those processes run themselves.

### ChatGPT subscription for `openai`

With `TRACKER_OPENAI_AUTH=chatgpt` (set in the shell or `~/.config/tracker/.env`, never a project `.env`), `buildClient` ([tracker_client.go](../../tracker_client.go)) registers `openai` from the ChatGPT sign-in that `tracker setup` saves to `chatgpt-auth.json` in the tracker config dir (`$XDG_CONFIG_HOME/tracker/`, by default `~/.config/tracker/`), not from `OPENAI_API_KEY`, so a machine with no API keys still builds a client. The provider keeps the name `openai`, so pipelines need no edits. CLI runs, `tracker.Run` and `tracker.NewLLMClient` all build their client this way.

- **Fixed destination.** The access token goes only to `https://chatgpt.com/backend-api/codex` (`openai.ChatGPTBaseURL`) and the refresh token only to `https://auth.openai.com`. In this mode `OPENAI_BASE_URL`, `TRACKER_GATEWAY_URL`, `--gateway-url` and `--gateway-kind` never apply to openai, and `OPENAI_API_KEY` goes unused. Tests aim the package variable `chatgptBackendURL` at an httptest server; no env var can move it.
- **One token source per token file per process** (`chatgptTokenSource`). A refresh token works once, and Windows has no file lock, so every client the process builds refreshes through the same source.
- **Refresh failures that leave a working token** (#700). A refresh whose save fails (a full disk, say) keeps the rotated tokens in memory, because the server has already spent the file's refresh token: each call retries the save under the file lock, refreshes start from memory meanwhile, and one warning says to run `tracker setup` if tracker exits before a save works. A transient refresh failure before the access token's `exp` keeps handing out that token and tries again after 30 s, never past `exp`; a permanent failure, a cancelled caller or an expired token still returns the error.
- **Not signed in** is no build error: openai still registers, and its first call fails with a fatal `*llm.ConfigurationError` that says to run `tracker setup`. A pipeline that never calls openai runs as before.
- **Dropped request settings.** `reshapeForChatGPT` ([llm/openai/chatgpt.go](../../llm/openai/chatgpt.go)) deletes `max_output_tokens`, `temperature`, `top_p` and `stop` from every request, because the Codex backend's request has none of them; a node's max-tokens and sampling settings do nothing in this mode.
- **Usage** carries the label `openai-subscription`, which prices at $0: `llm.Client` stamps it on each response, and `agent.Session` puts it in `SessionResult.Provider`, so session stats and the trace's per-provider totals bucket under it. When a failover lane serves some turns, each response's usage is filed under the label it came back with (`SessionResult.UsageByProvider`, #702), so paid fallback tokens never land in the $0 row.
- The sign-in is for one person on their own machine ([design](../superpowers/specs/2026-10-15-chatgpt-subscription-design.md)).

## Claude-code backend

[pipeline/handlers/backend_claudecode.go](../../pipeline/handlers/backend_claudecode.go) spawns the `claude` CLI in stream-JSON mode.

Lifecycle:

1. Binary selection (`claudeBinary`, [backend_claude_bin.go](../../pipeline/handlers/backend_claude_bin.go)) then `claude --version` verification (`probeClaude`). `TRACKER_CLAUDE_BIN=/absolute/path/to/claude` names the binary for **every** claude-code use: explicit claude-code nodes, `--backend claude-code`, `backend: auto`, the claude-code autopilot and `tracker doctor` (#719). It must be absolute and executable; a broken value is the error (it never falls back to PATH, and under `backend: auto` it refuses to start rather than moving to a native client). It is shell-only in the env policy (`SubprocessTarget`), so a project `.env` can't set it, and `auto`'s refusal of a `claude` inside the workdir applies only to one found on PATH. Without it, `exec.LookPath("claude")`; a missing binary surfaces as "claude CLI not found in PATH — install with: npm install -g @anthropic-ai/claude-code (or set TRACKER_CLAUDE_BIN)".

   Which binary ran is always visible: an explicitly chosen claude-code backend announces itself once per run through `EventBackendResolved` (`explicit: true`, `claude_source`: `backend: claude-code (claude 2.1.303 (Claude Code) at ~/.local/bin/claude, from TRACKER_CLAUDE_BIN)`), on its own claim so it never swallows `backend: auto`'s announcement; every fatal claude-code error ends with `(claude <version> at <path>)`; and `tracker doctor` shows the path and source and warns when several `claude` binaries are on PATH, listing each with its version. A stale CLI earlier on PATH otherwise fails every node with an error such as `unrecognized_model` that names only the model.
2. `buildArgs` — composes `--print --verbose -p <prompt> --output-format stream-json` plus optional `--model`, `--max-turns`, `--system-prompt`, `--permission-mode`, `--allowedTools`, `--disallowedTools`, `--budget`, `--mcpServers`.
3. `buildEnv` — starts from `os.Environ()` and **strips** `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `OPENAI_COMPAT_API_KEY`, `GEMINI_API_KEY`, `GOOGLE_API_KEY` and their base URLs (`ANTHROPIC_BASE_URL`, `OPENAI_BASE_URL`, `OPENAI_COMPAT_BASE_URL`, `GEMINI_BASE_URL`, `GOOGLE_BASE_URL`). Without the key strip, the claude CLI prefers `ANTHROPIC_API_KEY` over the user's Max/Pro subscription and burns API credits. Without the base-URL strip, a gateway URL Tracker loaded for the native backend (say from `~/.config/tracker/.env`) redirects `claude` — subscription login included — to that gateway, which answers 401 (#677). Override both with `TRACKER_PASS_API_KEYS=1`, which is also how to route `claude` through a gateway on purpose: key and base URL together. This is a billing and routing control, not a confinement boundary: the strip is exact-name on those ten, and every other variable (`*_TOKEN`, `AWS_*`, `GITHUB_TOKEN`, …) passes through to `claude`. The Bash commands, hooks and stdio MCP servers that `claude` starts inherit all of it. Tracker sets no `CLAUDE_CODE_*` variable and passes no sandbox flag (`buildEnv`, [backend_claudecode_env.go](../../pipeline/handlers/backend_claudecode_env.go)).

Claude Code has its own credential scrub, `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`: it strips credentials from those children and keeps them for `claude`'s own API calls. Its rule is not Tracker's: it matches names and values, and it keeps `GITHUB_TOKEN`, `GH_TOKEN` and proxy settings ([Claude Code docs](https://code.claude.com/docs/en/env-vars#what-the-subprocess-environment-scrub-removes)). An operator can export it, and `buildEnv` passes it through. Tracker doesn't set it (#660). With Claude Code 2.1.280 under `bypassPermissions`, which Tracker defaults claude-code nodes to, the scrub also made `claude` refuse commands with `$VAR` expansions (`Contains simple_expansion`), `env`, `sh -c`, and listings outside the working directory. Without it, the same commands ran. Before #676 the node then reported success after `claude` replied that it needed approval; it now fails (step 7).

The `claude --version` probe in `resolveClaudePath`, and `tracker doctor`'s `claude --version` probe (`handlers.ClaudeCLIEnv`, [tracker_doctor_binaries.go](../../tracker_doctor_binaries.go)), get the same `buildEnv()` environment as the launch.
4. `cmd.Start()`, wait for `stdout` pipe.
5. `decodeNDJSON` consumes the pipe line-by-line via `json.Decoder`. Each line goes through `parseMessage` ([backend_claudecode_ndjson.go](../../pipeline/handlers/backend_claudecode_ndjson.go)) which maps NDJSON message types onto `agent.Event` values (`user_message`, `assistant_text`, `tool_use`, `tool_result`, `result`, etc.). A user message's `tool_result` blocks sit under `message.content`; before #676 Tracker read only a top-level `content`, so no claude-code tool output or tool error reached the TUI or the transcript. `safeEmit` recovers from handler panics so a bad emit handler cannot kill the decode loop.
6. `cmd.Wait()` then `classifyError` maps exit code + stderr to a pipeline outcome:
   - Exit 0 → `OutcomeSuccess`.
   - Auth errors ("authentication", "unauthorized", "invalid api key") → `OutcomeFail`.
   - Credit-balance errors → `classifyError` returns `OutcomeFail` and logs the actionable ANTHROPIC_API_KEY hint ("claude CLI may be using ANTHROPIC_API_KEY instead of Max subscription. Unset ANTHROPIC_API_KEY to use subscription auth."); `CodergenHandler.handleRunError` then routes it through `recoverablePause` (`llm.BillingHelp` matches the billing signal), so the run ends in the resumable `paused_billing` terminal (checkpoint + `tracker -r`) instead of hard-failing. A Claude subscription usage limit is likewise a `paused_billing` pause.
   - Rate limits ("rate limit", "429", "throttled"/"throttling" not preceded by "un") → `OutcomeRetry`.
   - Budget / spending limit hit → `OutcomeFail`.
   - Network errors → `OutcomeRetry`.
   - Exit 137 (SIGKILL) → `OutcomeFail`.
   - Anything else → `OutcomeFail` with "unclassified error" log.
7. Permission denials (#676). Claude Code refuses some tool calls even under `bypassPermissions`: a `deny` or `ask` rule in its settings, `permissions.blockReadsOutsideWorkingDirectories`, or `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`. `claude` still exits 0 with a `success` result, and lists each refused call in the result's `permission_denials`. Tracker logs every one to stderr; the refused call's tool error already shows in the TUI and transcript. Whether it fails the node depends on whether the node asked for refusals (`refusalsExpected`, [backend_claudecode_denials.go](../../pipeline/handlers/backend_claudecode_denials.go)):
   - On the plain default (`bypassPermissions`, no `tool_access`, no `disallowed_tools`) a refusal fails the node. `allowed_tools` doesn't change this: `--allowedTools` only pre-approves calls and never refuses one. The fail is routable and non-retryable: an `OutcomeFail` whose `FailureReason` and `last_response` name each refused call. A headless run has nobody to approve the call, and a retry re-hits the same rule. The session's stats and transcript are kept.
   - A node that narrowed its own tools or chose another permission mode only gets the warning: it asked for those refusals, and the model may work around them.
   - `on_permission_denial: warn` (#749) opts a node out of the failure: each refusal is still logged, and the node finishes on its own result (`auto_status`, declared writes, normal routing). Use it where the model is expected to work around a refused call, such as a `PreToolUse` hook that answers `deny` on one command. The default is `fail`. Delivered through the agent `params:` block until dippin-lang has a typed field.
   - On the fail path the refusal count and the refused tool names are also in the `permission_denied` context key (e.g. `2: Bash, Write`, with `(+N more)` past 10 refusals; cleared to `""` by every other agent outcome path, tool and human nodes leave it unchanged), so a conditional edge can route a refused-but-answered node. `last_response` stays the refusal message.

```mermaid
sequenceDiagram
    participant Handler as CodergenHandler
    participant CC as ClaudeCodeBackend
    participant CLI as claude subprocess
    participant Handler2 as emit (pipeline)

    Handler->>CC: Run(ctx, cfg, emit)
    CC->>CC: resolve claude path, buildArgs, buildEnv
    CC->>CLI: exec.Start()
    loop while decoder.More()
        CLI-->>CC: NDJSON line
        CC->>CC: parseMessage → []agent.Event
        CC->>Handler2: safeEmit(evt) per event
    end
    CC->>CLI: Wait()
    CC->>CC: classifyError(stderr, exitCode)
    alt success
        CC-->>Handler: SessionResult (from result NDJSON)
    else retry-class
        CC-->>Handler: error (maps to OutcomeRetry)
    else fail-class
        CC-->>Handler: error (maps to OutcomeFail)
    end
```

### Model name handling

`isClaudeModel(model)` returns true for model names starting with `claude` or `anthropic`. Anything else (`gpt-*`, `gemini-*`) causes `--model` to be omitted so the CLI uses its default model under the subscription. This is the safe default when `--backend claude-code` is set globally and the graph names non-Anthropic models.

## ACP backend

[pipeline/handlers/backend_acp.go](../../pipeline/handlers/backend_acp.go) uses the [`github.com/coder/acp-go-sdk`](https://github.com/coder/acp-go-sdk) package to speak the Agent Client Protocol over stdio with an external agent binary. The client-side handler is in [backend_acp_client.go](../../pipeline/handlers/backend_acp_client.go).

Default provider → binary mapping:

| Provider | Binary | Install |
|----------|--------|---------|
| `anthropic` | `claude-agent-acp` | `npm i -g @agentclientprotocol/claude-agent-acp` |
| `openai` | `codex-acp` | `npm i -g @zed-industries/codex-acp` |
| `gemini` | `gemini` (native ACP via `--acp`) | `npm i -g @google/gemini-cli` |

`ACPConfig.Agent` (set via node attr `acp_agent`) overrides the mapping — useful for testing a specific bridge build or a fork.

Lifecycle:

1. `resolveAgentName(cfg)` — explicit `ACPConfig.Agent` wins, otherwise provider mapping, otherwise `claude-agent-acp`.
2. `ensureAgentPath(name)` — `exec.LookPath`, optional `--version` probe (non-fatal — some bridges don't support it).
3. `startProcess` — spawn with stdin/stdout pipes, `buildEnvForACP()` environment.
4. `acp.NewClientSideConnection(handler, stdin, stdout)` wires up the JSON-RPC transport.
5. `initSession(ctx, conn, …)` — `Initialize` with `ClientCapabilities{Fs, Terminal}`, then `NewSession` with `Cwd` and MCP servers, optionally `SetSessionModel` if the tracker model maps to a bridge model via `mapModelToBridge` (direct match then substring like `sonnet` in `claude-sonnet-4-5`).
6. `sendPromptAndCollect` — `conn.Prompt(…)` with `buildACPPromptBlocks` (system prompt first as a separate block, then user prompt).
7. `waitForProcess` — close stdin, wait 5 seconds, then force-kill if the bridge didn't exit.
8. `buildACPResult` aggregates handler state into `agent.SessionResult`.

### Session update mapping

`acpClientHandler.SessionUpdate` converts ACP updates into `agent.Event` values:

- `AgentMessageChunk` → `EventTextDelta`.
- `AgentThoughtChunk` → reasoning (logged).
- `ToolCall` → `EventToolCallStart`.
- `ToolCallUpdate` → `EventToolCallEnd` when terminal.
- `Plan`, `AvailableCommandsUpdate`, `CurrentModeUpdate`, `UserMessageChunk` → informational / ignored.

Tool call counts feed `toolNames` and `toolCount`; `isEmpty()` checks both text and tool count so an empty response causes "acp: %s returned empty response (0 text, 0 tool calls)".

### Sandbox path validation (v0.20.0 security)

ACP agents request file reads/writes via the protocol; the tracker-side handler owns those operations. `validatePathInWorkDir` in [backend_acp_client.go](../../pipeline/handlers/backend_acp_client.go):

1. Rejects raw paths containing `..` components before any resolution.
2. Resolves symlinks on the longest existing ancestor of the path.
3. Requires the resolved path to be a descendant of the resolved working directory.

Step 1 blocks the symlink-plus-`..` escape where a symlink points outside the sandbox and a subsequent `..` traversal exits. Step 2 handles legitimate symlinks inside the sandbox.

### Environment handling

By default `buildEnvForACP` passes the full parent environment. ACP bridges generally manage their own credential routing (subscription-aware), and stripping everything can break that. Set `TRACKER_STRIP_ACP_KEYS=1` to strip `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `OPENAI_COMPAT_API_KEY`, `GEMINI_API_KEY`, `GOOGLE_API_KEY`, `ANTHROPIC_BASE_URL`, `OPENAI_BASE_URL`, `OPENAI_COMPAT_BASE_URL`, `GEMINI_BASE_URL`, `GOOGLE_BASE_URL`, `OPENROUTER_API_KEY` — useful when the bridge should use subscription auth instead of API-key auth. The strip is exact-name on those eleven; `GITHUB_TOKEN`, `AWS_SECRET_ACCESS_KEY` and other non-provider credentials pass in both modes. The `--version` probe in `ensureAgentPath` gets the same `buildEnvForACP()` environment as the agent launch ([backend_acp_env.go](../../pipeline/handlers/backend_acp_env.go)).

Terminal commands are different. The agent asks Tracker to run them through `CreateTerminal` (`buildTerminalCmd` in [backend_acp_client_terminal.go](../../pipeline/handlers/backend_acp_client_terminal.go)), and the model chooses what they run, so Tracker gives them `exec.CommandEnv()` — the native bash tool's credential filter — plus the request's own variables (#660). `TRACKER_PASS_ENV=1` lifts the credential filter; `TRACKER_STRIP_ACP_KEYS=1` still removes its eleven names on top, so the stricter switch wins when both are set. The request's variables are appended unfiltered: the agent chooses them and already holds its own environment, so filtering them would not be a boundary. Commands the agent runs inside its own process tree inherit the agent's environment, and Tracker can't filter that from outside. `TRACKER_PASS_API_KEYS` is not read by this backend.

## Token accounting

Native backend usage flows through the `TokenTracker` middleware on the `llm.Client`. The other two backends cannot use that path because they do not call the client. Instead:

- **Claude-code**: the NDJSON `result` message includes token usage *and* cache-token breakdown (`cache_read_input_tokens`, `cache_creation_input_tokens`); `storeResult` builds the `SessionResult.Usage`, populates `CacheReadTokens` / `CacheWriteTokens` (as `*int`) when non-zero, sets `SessionResult.Provider = "claude-code"`, and `CodergenHandler.trackExternalBackendUsage` passes both (with `runCfg.Model`) to `TokenTracker.AddUsage("claude-code", usage, model)`. `TotalTokens` stays fresh input + output to match the convention in `llm/anthropic/translate_response.go` — cache tokens are priced independently by `llm.EstimateCost` via the separate `*int` fields (the cache-read rate is the model's catalog rate; tracker's cache overlay only supplies a fallback for models dippin has no cache rate for — 10% of input for cache reads, 1.25× on Anthropic for cache writes / 0 elsewhere, #558). Dated/aliased IDs resolve through `dippin-lang/pricing`'s `Lookup` (which base prices come from), so they price correctly.
- **ACP**: the ACP protocol does not currently expose per-prompt token usage (see the `estimateACPUsage` / `ACPUsageMarker` row in the Comparison table above for the full heuristic). `buildACPResult` synthesizes an `llm.Usage` from rune counts, sets `Provider: "acp"`, and `trackExternalBackendUsage` forwards that estimate to `TokenTracker.AddUsage("acp", usage, cfg.Model)`. Passing the model is load-bearing: without it, `TokenTracker.CostByProvider` would fall back to `graph.Attrs["llm_model"]` (often empty for per-node model selection) and `EstimateCost` would return `$0`, silently disabling `--max-cost` enforcement for ACP nodes. `--max-tokens` enforces against ACP estimates today; `--max-cost` enforces when `cfg.Model` resolves to a catalog-known entry (otherwise `EstimateCost` logs a one-time unknown-model warning and returns 0). The heuristic now counts four channels: (1) the assistant text in `textParts`, (2) reasoning chunks via a `reasoningRunes` counter advanced by `handleThoughtChunk`, (3) tool-call arguments via `toolArgRunes` (advanced by `handleToolCallStart`), and (4) tool-call output via `toolResultRunes` (advanced by `handleToolCallUpdate` on completed/failed status). Channels (2)–(3) fold into the output side, (4) into the input side. Remaining intrinsic undercount: the bridge's own injected system prompt + tool schema definitions are invisible (they never flow through `cfg.Prompt`/`cfg.SystemPrompt`), so every turn still "misses" a constant block of input overhead — typically several KB for the bridges we target. This is fundamental to operating outside the protocol; closing it would require a bridge-specific `Meta` extension we don't have.

Cache-token tuning (`TRACKER_ACP_CACHE_READ_RATIO`): the ACP heuristic defaults to pricing all estimated input as fresh — that avoids applying a cache discount to the input it counts, but the estimate can still be low (it never sees the bridge's injected system prompt and tool schemas, above), and it can be up to ~3× high for bridges (like `claude-agent-acp`) that keep a stable prompt cache. Operators who know their workload can set `TRACKER_ACP_CACHE_READ_RATIO` to a value in `(0, 1]` to route that fraction of the estimated input to `Usage.CacheReadTokens`, which `llm.EstimateCost` prices at the model's catalog cache-read rate (e.g. `gpt-4.1` / `gpt-4o` at 0.25×/0.5×), falling back to 10% of the input rate only for models the catalog has no cache rate for. Typical values for stable-context Claude workloads: `0.5`–`0.8`. Out-of-range or non-numeric values log a one-time warning and are ignored. The native claude-code backend reads real cache-token counts from the NDJSON `result` envelope (no heuristic needed); the tuning knob is ACP-only because ACP has no equivalent surface. The `ACPUsageMarker{Estimated:true}` tag on `Usage.Raw` is the in-memory handoff: `buildSessionStats` calls `extractEstimateMarker(r.Usage.Raw)` to copy `Estimated` + `EstimateSource` onto `SessionStats` before `Usage.Raw` is dropped by later `llm.Usage.Add` calls. From `SessionStats` the flag flows forward: `Trace.AggregateUsage` OR-propagates it into `ProviderUsage.Estimated` and the summary-level `UsageSummary.Estimated`; the CLI "Tokens by Provider" table suffixes estimated providers with `(estimated)` and the inline `Tokens:` readout renders cost as `~$X.XX usage` (`~$X.XX usage (included in your Claude plan)` when claude-code is the only provider, since Claude Code's reported cost is notional on a subscription); the TUI header renders the cost badge with a `~` prefix (`~$X.XX usage`) when any active provider is heuristic; and the NDJSON `cost_updated` / `budget_exceeded` events carry `CostSnapshot.Estimated`. A mixed-backend run (native anthropic + acp estimate) reports the total as estimated with per-provider detail preserved.

## Gotchas and invariants

- **A per-node concrete `backend` wins over `--backend`; `--backend` wins over `backend: auto`.** A global flag is a default, not a mandate. Test both paths when changing handler selection logic.
- **API-key stripping for claude-code is on by default.** Subscription users burn through API credits when `ANTHROPIC_API_KEY` leaks into the subprocess. If you add a new claude-code option, do not re-introduce the key implicitly. `TRACKER_PASS_API_KEYS=1` is the only escape hatch. It strips exactly ten names (five keys, five base URLs) and nothing else — do not describe it as sandboxing.
- **Don't turn on Claude Code's subprocess scrub by default.** `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1` keeps credentials out of `claude`'s children, but under `bypassPermissions` it also refuses `$VAR` expansions, `env` and `sh -c` (#660). Since #676 those refusals fail a default node, so the scrub turns working commands into failed nodes. It stays an operator opt-in that `buildEnv` passes through.
- **ACP agents pass env through by default.** The opposite of claude-code — bridges handle their own auth and stripping can break them. `TRACKER_STRIP_ACP_KEYS=1` strips when a deployment needs it. Terminal commands Tracker runs for the agent get `exec.CommandEnv`, never the agent's environment, and `TRACKER_STRIP_ACP_KEYS=1` applies on top of it.
- **Exit codes map to outcomes, not return values.** A `retry`-class error from claude-code must surface as a retryable error so the engine's retry policy runs. Do not swallow.
- **Provider errors hard-fail — except recoverable billing pauses.** CLAUDE.md: provider errors (quota, auth, model not found) must not silently retry. `classifyError` respects this — auth errors are `OutcomeFail`, not `OutcomeRetry`. Exception: billing/quota **exhaustion** and Claude subscription usage limits are recoverable — `handleRunError` converts them to `paused_billing` via `recoverablePause` (`llm.IsBillingError` / `llm.IsUsageLimit`) before the fatal path, non-retrying.
- **NDJSON decode errors count.** If the subprocess crashes mid-stream and no `result` message ever arrives, `collectResult` returns "claude CLI produced N NDJSON decode errors and no result message" rather than pretending the run succeeded.
- **ACP sandbox rejects `..` before symlink resolution.** Reordering this check would re-open the symlink-escape vector.
- **ACP force-kill after 5s grace.** A bridge that ignores stdin close gets killed. The logged force-kill is informational; the prompt's result still returns.
- **Lazy construction allows mid-run install.** `ensureClaudeCodeBackend` and `ensureACPBackend` retry on failure so a user can `npm install` the bridge while a pipeline is partway through and the next dispatch picks it up.
- **`writable_paths` refuses claude-code / acp in both enforcement modes.** `writable_paths_mode: prefer` (#648) degrades only the *host-capability* refusal (no Landlock) on the native backend; an out-of-process backend cannot be sandboxed and silently ignoring the declaration is the #275 hole, so it still refuses at the dispatcher-layer type check.
- **Non-Anthropic model names are stripped for claude-code.** If you need a specific non-Anthropic model, use the native backend (or ACP with a matching bridge). The CLI cannot run non-Anthropic models.

## Files

- [pipeline/backend.go](../../pipeline/backend.go) — `AgentBackend`, `AgentRunConfig`, `ClaudeCodeConfig`, `ACPConfig`, `PermissionMode`, MCP helpers.
- [pipeline/handlers/backend_native.go](../../pipeline/handlers/backend_native.go) — native (agent.Session) backend.
- [pipeline/handlers/backend_claudecode.go](../../pipeline/handlers/backend_claudecode.go) — claude CLI subprocess backend.
- [pipeline/handlers/backend_claudecode_ndjson.go](../../pipeline/handlers/backend_claudecode_ndjson.go) — NDJSON parsing.
- [pipeline/handlers/backend_acp.go](../../pipeline/handlers/backend_acp.go) — ACP backend (agent selection, process lifecycle).
- [pipeline/handlers/backend_acp_client.go](../../pipeline/handlers/backend_acp_client.go) — ACP client handler, path validation, tool calls.
- [pipeline/handlers/codergen.go](../../pipeline/handlers/codergen.go) — `ensureClaudeCodeBackend`, `ensureNativeBackend`, `ensureACPBackend`.
- [pipeline/handlers/backend_select.go](../../pipeline/handlers/backend_select.go) — `selectBackend`, `backend: auto` resolution (`resolveAutoBackend`, `probeAutoBackend`, `dispatchResolved`), the `claude --version` probe (bounded: 10 s for `auto`, 60 s for an explicit claude-code backend via `claudeExplicitProbeTimeout`).
- [pipeline/handlers/backend_claude_bin.go](../../pipeline/handlers/backend_claude_bin.go) — which `claude` runs (`TRACKER_CLAUDE_BIN` or PATH), the chosen-claude announcement, naming the binary in errors, doctor's PATH scan.
- [pipeline/handlers/codergen_refuse.go](../../pipeline/handlers/codergen_refuse.go) — the routable, non-retryable refuse-to-start outcome (no backend, recorded backend gone, ACP + `read_only`, `writable_paths`).
- [pipeline/backend_resolver.go](../../pipeline/backend_resolver.go) / [pipeline/backend_needs.go](../../pipeline/backend_needs.go) — the per-run `BackendResolver` and `ComputeBackendNeeds`.

## See also

- [../ARCHITECTURE.md](../../ARCHITECTURE.md) — system-level view.
- [./agent.md](./agent.md) — the in-process backend's turn loop.
- [./llm.md](./llm.md) — the client the native backend uses (and the others do not).
- [./handlers.md](./handlers.md) — the codergen handler that picks a backend.
