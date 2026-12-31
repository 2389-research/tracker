# Tool Handler (`tool`)

## Purpose

The tool handler runs a shell command in the workflow's working directory
(the `--workdir`, which defaults to the current directory), captures
stdout/stderr, and maps the exit code to a pipeline outcome. It's how a
pipeline node executes something that's not an LLM agent — running tests,
invoking a formatter, generating a file, reading a directory, etc. Because
tool commands can embed LLM-generated content via variable expansion, the
handler applies multiple safety layers before dispatch.

Ground truth:
[`pipeline/handlers/tool.go`](../../../pipeline/handlers/tool.go).

## Node attributes

| Attribute | Type | Default | Behavior |
|-----------|------|---------|----------|
| `tool_command` | string (required) | — | Shell command to execute. `${ctx.foo}`, `${graph.bar}`, `${params.baz}` variable refs are expanded before execution. |
| `working_dir` | string | `--workdir` | Prepends `cd "<dir>" && ` to the command. An absolute path is used as-is; a relative path resolves against the workflow's working directory. Rejected if it contains shell metacharacters or `..` path traversal. |
| `timeout` | duration | 30s | Per-command wall-clock limit (e.g. `30s`, `5m`). Non-positive or unparseable values error at execution time. |
| `output_limit` | bytes | 64KB | Per-stream (stdout or stderr) cap. Accepts raw bytes (`65536`), `KB`, or `MB` suffix. Capped at `max_output_limit` (default 10MB, configurable via `--max-output-limit`). |
| `marker_grep` | string (regex) | — | Matched line-by-line against stdout; the last match populates `ctx.tool_marker` (capture group 1 when present). |
| `route_required` | bool | false | When true, a command that emits no recognized `_TRACKER_ROUTE=` sentinel fails the node (`EventToolRouteMissing`). |
| `outputs` | string (comma-separated) | — | Declared possible `ctx.tool_route` values, used by coverage analysis. |

Typed accessor: [`Node.ToolConfig`](../../../pipeline/node_config.go).

## Execute lifecycle

```mermaid
sequenceDiagram
    participant E as Engine
    participant T as ToolHandler
    participant V as ExpandVariables
    participant C as CheckToolCommand
    participant X as Env (LocalEnvironment)

    E->>T: Execute ctx node pctx
    T->>V: expand tool_command with safe-key allowlist
    V-->>T: expanded command or error fails closed
    T->>C: denylist and allowlist check
    C-->>T: ok or error aborts
    T->>T: applyWorkingDir sanitize and prepend cd
    T->>T: parseTimeout and parseOutputLimit
    T->>X: ExecCommandWithLimit sh -c with env stripped
    X-->>T: exit code stdout stderr
    T-->>E: Outcome status tool_stdout tool_stderr
```

## Shell execution model

Tool command bodies run through `sh -c <command>`. This applies to the
runtime `tool_command` attribute and to Dippin `command:` blocks that compile
into a tool command body. If a command block starts with a shebang such as
`#!/usr/bin/env bash`, the shebang is passed to `sh -c` as command text; it is
not used to select an interpreter. In practice that first line is only a shell
comment.

Write command bodies as portable POSIX `sh` unless the command explicitly
invokes another interpreter itself:

```dip
tool PortableCheck
  command:
    #!/bin/sh
    set -eu
    if [ -f go.mod ]; then
      go test ./...
    fi
    printf 'tests-pass'
```

On Ubuntu and many CI hosts, `/bin/sh` is `dash`, not Bash. Avoid Bash-only
syntax in tool command bodies, including:

- `[[ ... ]]`
- arrays such as `items=(a b)`
- `local`
- `trap ... ERR`
- `${var,,}` case conversion
- `${var:offset:length}` substring expansion
- process substitution such as `<(cmd)`

`set -o pipefail` is not portable to all `/bin/sh` implementations. If a
pipeline needs Bash-specific behavior, wrap it explicitly, for example
`bash -c 'set -euo pipefail; ...'`, and make that dependency clear in the
workflow.

## Variable expansion and safe-key allowlist

[`expandAndValidateCommand`](../../../pipeline/handlers/tool.go) calls
`pipeline.ExpandVariables` with `toolCommandMode=true`. This mode enforces a
**safe-key allowlist** for `ctx.*` references:

- Allowed: `ctx.outcome`, `ctx.preferred_label`, `ctx.human_response`,
  `ctx.interview_answers`, `ctx.branch_id` (#420 — engine-set to the parallel
  branch's target node ID, never LLM output) — all structurally
  author-controlled via gate edges or fixed handler outputs.
- Always allowed: `graph.*` and `params.*` — both are declared in the
  `.dip` file, so they're author-controlled by definition.
- Blocked: any other `ctx.*` key, including LLM-origin keys like
  `ctx.last_response`, `ctx.tool_stdout`, `ctx.response.*`, and the whole
  `inputs.*` namespace (#553; dippin lints it as DIP157).
- On resume, checkpoint-restored safe keys are marked shell-untrusted (#714):
  `${ctx.<safe-key>}` fails closed until a live node re-derives the value.

The safe pattern for consuming LLM output in a tool command is to have a
prior tool node write the LLM response to a file on disk, then read from
that file in the tool command:

```dip
tool SaveResponse
  tool_command: 'printf "%s" "${ctx.last_response}" > .ai/output.json'  # blocked — fails closed

tool SaveResponseSafe
  tool_command: 'cat .ai/output.json | jq .field'  # LLM file already written by a previous agent
```

Expansion is **single-pass**: resolved values are not re-scanned. A value
containing literal `${...}` syntax is left alone, not recursively expanded.

If expansion fails or the expanded command is empty after trimming
whitespace, the handler fails closed with an error — it does not run `sh -c
""` or a command with literal `${...}` placeholders.

## Denylist and allowlist

[`CheckToolCommand`](../../../pipeline/handlers/tool_safety.go) runs after
expansion, before working-dir prepend:

- **Denylist** (built-in): patterns like `eval`, pipe-to-shell, `curl | sh`.
  Matches abort the command unless `--bypass-denylist` was passed at startup.
- **Allowlist** (optional): set via `--tool-allowlist` CLI flag or the
  `tool_commands_allow` graph attr. When non-empty, commands must match at
  least one allowlist pattern. The allowlist cannot override the denylist —
  a denylisted command is still blocked even if it matches an allowlist
  entry.
- **Denylist additions** (optional, additive): `--tool-denylist-add` or the
  `tool_denylist_add` graph attr add patterns to the built-in denylist; CLI
  and graph lists are unioned and deduped, and `--bypass-denylist` disables
  both the built-ins and the additions.

The check runs on the expanded user command, not the final `cd <dir> && <cmd>`
string, so allowlist patterns don't need to account for the injected `cd`
prefix.

## Working directory handling

[`applyWorkingDir`](../../../pipeline/handlers/tool.go) rejects unsafe values
before prepending `cd`:

- Any shell metacharacter in the set `` `$;|&()<>\n\r `` → error.
- `filepath.Clean`-normalized path that contains `..` → error.

The final command becomes `cd "<cleaned>" && <command>`. The double-quote
around `<cleaned>` protects path values with spaces.

The subprocess working directory starts as the workflow's working directory —
the execution environment's `workDir`, which is the `--workdir` passed to
`tracker` (defaulting to the current directory). This is not the
`.tracker/runs/<runID>` artifacts directory. When `working_dir` is set, the
handler prepends the `cd` command above, so the effective command still runs
through `sh -c`.

## Timeout

[`parseTimeout`](../../../pipeline/handlers/tool.go):

- Missing attr → 30-second default (overridable at handler construction).
- Parseable positive duration → used as-is.
- **Zero or negative** → hard error at execute time with a message naming
  the node and the offending value. Previously these passed through to
  `context.WithTimeout`, which produced confusing "command timed out"
  failures immediately; this changed in v0.22.0 to surface misconfiguration
  instead of silently breaking.
- Unparseable string → error.

**A timeout is a routable failure, not a crash (#644).** When the command
exceeds its timeout the whole process group is `SIGKILL`ed and the node
completes with `OutcomeFail`: `ctx.tool_stderr` is the captured stderr tail
with `command timed out after <timeout>` appended, `ctx.tool_stdout` keeps the
captured stdout tail, and the engine emits `EventToolTimeout{timeout,
captured_bytes}` (`tracker diagnose` surfaces it as a `tool_timeout`
suggestion). So `when ctx.outcome = fail` edges, `fallback_target`, and the
graph `on_failure` route a slow test suite to the fix/escalate step exactly as
a non-zero exit would. Strict-failure-edge enforcement still applies: a timed-
out node with only unconditional edges stops the pipeline. Only the node's
own timeout is a fail outcome — a mid-command cancellation of the run's
context (Ctrl+C, a library caller's ctx, a parallel `branch_timeout`, a parent
deadline) is still a hard handler error so the engine's cancellation path runs.
(`--max-wall-time` is not one of these: `BudgetGuard` checks it between nodes,
never mid-command.)

## Output limits

[`parseOutputLimit`](../../../pipeline/handlers/tool.go):

- Missing attr → handler's configured `outputLimit` (default 64KB).
- `parseByteSize` accepts raw digits, `KB` suffix, or `MB` suffix
  (case-insensitive).
- Capped at `maxOutputLimit` (default 10MB, configurable via
  `--max-output-limit`).

Limits apply per stream (stdout and stderr are capped independently). When a
stream exceeds the limit, `exec.LocalEnvironment.ExecCommandWithLimit` keeps
the **last** `limit` bytes (the tail) and discards the head. This matches
the routing convention where conditional edges read the trailing region of
the captured output for a marker like `printf 'tests-pass'`; pre-#208 the
runtime kept the head instead, which silently dropped trailing routing
markers under verbose output. The tool handler surfaces truncation via the
structured `EventToolOutputTruncated` event so `tracker diagnose` can
correlate routing misses with dropped bytes.

## Sensitive environment variable stripping

[`buildToolEnv`](../../../pipeline/handlers/tool.go) takes its environment
from [`exec.CommandEnv`](../../../agent/exec/command_env.go), which filters
`os.Environ()` against the patterns `*_API_KEY`, `*_SECRET`, `*_TOKEN`,
`*_PASSWORD` (case-insensitive `strings.Contains` match on the variable name)
and the name `DOCKER_AUTH_CONFIG`. Since #679 it also checks values, under any
name: a URL with a password (`DATABASE_URL=postgres://app:pw@db/app`), an
`http(s)` URL with any userinfo (a token used as the username), or a Docker
`{"auths": …}` JSON blob. Proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`,
`ALL_PROXY`, `FTP_PROXY`, `NO_PROXY`, any case) skip the value check: stripping
an authenticated proxy would cut every command off the network.
Matching variables are removed from the subprocess environment. The native
agent backend's bash tool gets the same filtered environment through
`LocalEnvironment.ExecCommand`; the claude-code and acp agent
processes keep their own environment policies, but the terminal commands
Tracker runs for an ACP agent get `exec.CommandEnv` too (#660). The
variables the terminal request itself names are appended after that filter
(and after `TRACKER_STRIP_ACP_KEYS`) unfiltered: the agent chose those values,
so the filter only governs what the command inherits from Tracker. The override env var `TRACKER_PASS_ENV=1`
disables filtering entirely — set it explicitly when a tool command needs an
API key.

Stripping applies to `*exec.LocalEnvironment` only. Other
`exec.ExecutionEnvironment` implementations call `ExecCommand` without the
filtered env, because they have their own isolation model (sandbox, container).

## Run identity env vars (#323)

After filtering (and on the `TRACKER_PASS_ENV=1` path), `buildToolEnv` appends
the run's identity so a tool subprocess can locate the active run's artifacts
without an `ls -dt` mtime heuristic (unsafe under concurrent runs in the same
workdir):

- `TRACKER_RUN_ID` — the run identifier (matches the `.tracker/runs/<runID>/`
  directory name).
- `TRACKER_RUN_DIR` — absolute per-run artifact dir, the same root
  `WriteStageArtifacts` uses; `cat "$TRACKER_RUN_DIR/<NodeID>/response.md"`
  reads a specific upstream node's output. The engine creates this dir during
  run setup, before the first node runs (#686), on fresh runs, resumes and
  subgraph children, so even a `start:` tool node can write into it.
- `TRACKER_WORKDIR` — absolute workdir.

A tool node may leave the user a short end-of-run message by writing
`$TRACKER_RUN_DIR/notice.txt`. The CLI prints it after the run summary (TUI
and console; capped at 4 KiB, control characters stripped except newline and tab; `printRunNotice`,
`cmd/tracker/summary_notice.go`). Embedders read it from the run dir
themselves. `explain` and `quickfix` use it for their next steps.

Operator-exported values of these three names are removed from the inherited
environment before appending — a stale export can never masquerade as run
identity. When the run has no artifact dir (bare library engines without
`WithArtifactDir`), `TRACKER_RUN_ID`/`TRACKER_RUN_DIR` are omitted and
`TRACKER_WORKDIR` is still set. Like sensitive stripping, injection applies to
the `LocalEnvironment` path only, and the values are env-only — they are not
`${ctx.*}` expansion keys. See
[artifacts.md §Run identity env vars](../artifacts.md#run-identity-env-vars-for-tool-subprocesses).

## Outcomes produced

| Field | Value |
|-------|-------|
| `Status` | `OutcomeSuccess` on exit code 0, `OutcomeFail` on any non-zero exit. |
| `ContextUpdates.tool_stdout` | Right-trimmed *tail* of stdout, capped at `output_limit` bytes (default 64KB). Trailing whitespace / newlines are stripped so edge conditions match reliably; if the stream exceeded the cap, head bytes were elided (see `EventToolOutputTruncated`). |
| `ContextUpdates.tool_stderr` | Right-trimmed tail of stderr, same cap and truncation behavior as stdout. |
| `ContextUpdates.response.<nodeID>` | Not written by tool handler. |

[`applyDeclaredWrites`](../../../pipeline/handlers/declared_writes.go) — if
the node declares a `writes:` attr listing expected JSON fields, the handler
parses stdout as JSON and writes each declared key into context. A parse
failure or missing declared field flips status to `OutcomeFail`.

Routing sees both the exit-code outcome and any captured stdout markers:

- `ctx.outcome` is `success` for exit code 0 and `fail` for any non-zero exit.
- `ctx.tool_stdout` and `ctx.tool_stderr` receive the right-trimmed captured
  tail of each stream.
- If `marker_grep` is set, the regex scans captured stdout line by line; the
  last match populates `ctx.tool_marker`. When the regex has a capture group,
  group 1 is used; otherwise the full match — e.g. `^workspace-(ready|missing)$`
  sets `ctx.tool_marker` to `ready` or `missing`, not `workspace-ready`. No
  match (or an invalid regex) fails the node (`OutcomeFail`) with
  `EventToolMarkerMissing` and `ctx.tool_marker_error`.
- `_TRACKER_ROUTE=<value>` sentinel lines are always scanned from captured
  stdout, and the last match populates `ctx.tool_route`. With
  `route_required: true`, no sentinel fails the node (`OutcomeFail`,
  `EventToolRouteMissing`).

When a tool exits non-zero, the engine dead-stops the node only when it has
**no** conditional outgoing edge **and** no resolvable `fallback_target`. Any
conditional edge counts as intentional routing and disables the halt — even one
unrelated to failure, such as a `ctx.tool_marker = …` route. So marker routing
and strict-failure protection are not automatic together: a node with only
marker edges (like the `CheckWorkspace` example, which has no `fallback_target`)
would not strict-halt on a non-zero exit. To catch failures explicitly, add an
edge guarded by `ctx.outcome = fail` or configure a `fallback_target`.

## Events emitted

The tool handler emits no pipeline events directly (the engine emits
`EventStageStarted` before `Execute`, `EventStageCompleted`/`Failed` from the
returned outcome, and the tool diagnostics `EventToolOutputTruncated`,
`EventToolMarkerMissing`, `EventToolRouteMissing`, `EventToolTimeout` from the
outcome's `Tool` detail — `EventToolTimeout` is constructed in the handler for
the outcome and emitted by the engine).

## Edge cases and gotchas

- **LLM output injection is the #1 attack surface.** The safe-key allowlist
  + denylist + env stripping are layered defenses; never pass
  `--bypass-denylist` in CI.
- **Output limits are per-stream, not combined.** A tool that writes 63KB
  to stdout and 63KB to stderr fits well within limits; 65KB to either
  alone gets truncated.
- **Tool nodes participate in strict-failure-edge enforcement.** A tool
  node that exits non-zero with only unconditional outgoing edges stops
  the pipeline. Route on `when ctx.outcome = fail` explicitly to handle
  failure.
- **Exit code 124 is not special.** A 30s timeout kills the subprocess
  group with `SIGKILL` via context cancellation; the outcome is a routable
  `OutcomeFail` with `command timed out after 30s` appended to
  `ctx.tool_stderr` and an `EventToolTimeout` event (#644) — not a handler
  error and not a special timeout status.
- **Comments and blank lines in LLM-generated pattern lists** must be
  stripped before use (`grep -v '^#'`). See `CLAUDE.md` § `Tool node
  safety` for the recommended patterns.

## Example

```dip
tool RunTests
  tool_command: "go test ./... -short"
  working_dir: "src/${graph.subpath}"
  timeout: "2m"
  output_limit: "256KB"

tool ExtractResults
  tool_command: 'cat test-results.json | jq -r .summary'
  timeout: "10s"
```

`RunTests` scopes into `src/<subpath>` (param-expanded at load time) and
runs `go test` with a 2-minute timeout and a 256KB per-stream capture. On
non-zero exit, `outcome=fail` and any edge without `when ctx.outcome =
fail` triggers strict-failure-edge shutdown. `ExtractResults` safely reads
a file produced by a prior node and emits its `.summary` field — no
LLM content crosses the shell.

## See also

- [`pipeline/handlers/tool.go`](../../../pipeline/handlers/tool.go) — handler
- [`pipeline/handlers/tool_safety.go`](../../../pipeline/handlers/tool_safety.go)
  — denylist, allowlist
- [`pipeline/expand.go`](../../../pipeline/expand.go) — variable expansion,
  safe-key allowlist
- [`pipeline/node_config.go`](../../../pipeline/node_config.go) —
  `ToolNodeConfig`
- [`agent/exec`](../../../agent/exec/) — `ExecCommandWithLimit`
- [Pipeline Context Flow](../context-flow.md) — how
  `tool_stdout` / `tool_stderr` are consumed by downstream nodes
- `CLAUDE.md` § `Tool node safety — LLM output as shell input`
