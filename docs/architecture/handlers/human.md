# Human Gate Handler (`wait.human`)

## Purpose

A human gate pauses the pipeline for a decision. The handler presents a
prompt to an `Interviewer` implementation, captures the response, and maps it
onto either a `PreferredLabel` (used by the engine to pick a labeled outgoing
edge) or a context write that downstream nodes read directly. The same
handler serves five input modes — choice, freeform, yes/no, interview, and
hybrid — routed via the `mode` attr. The `Interviewer` is swappable: a real
TUI for interactive runs, `AutoApproveInterviewer` for tests,
`AutopilotInterviewer` for LLM-backed headless runs, or `WebhookInterviewer`
for external callback systems.

Ground truth:
[`pipeline/handlers/human.go`](../../../pipeline/handlers/human.go).

## Node attributes

| Attribute | Type | Default | Behavior |
|-----------|------|---------|----------|
| `mode` | string | `choice` | One of `choice`, `freeform`, `yes_no`, `interview`. Absent or unknown falls through to choice. |
| `prompt` | string | node `Label` | Text shown to the user. Variable expansion applied (`${ctx.foo}`, `${graph.bar}`, `${params.baz}`). |
| `default_choice` | string | falls back to `default` | Pre-selected option in choice mode. `default_choice` wins if both are present. |
| `default` | string | — | Used by freeform-label mode (matches against edge labels); also secondary for `default_choice`. |
| `timeout` | duration | 0 (no timeout) | Max wait for user input. On timeout, behavior depends on `timeout_action`. |
| `timeout_action` | string | `default` | `fail` → `OutcomeFail` with `human_response=timed out`; `default` → pick `default_choice` with `OutcomeSuccess` (or fail if no default set). |
| `questions_key` | string | `interview_questions` | Context key to read structured questions from (interview mode). Falls back to `last_response` if the primary key is empty. |
| `answers_key` | string | `interview_answers` | Context key to write serialized answers under (interview mode). |
| `attachments_key` | string | `gate_attachments` | Context key holding the gate's named attachments JSON (#788). See § Gate attachments. |
| `status_key` | string | `gate_status` | Context key holding the gate's structured status JSON object (#790). See § Gate status. |
| `writes` | string | — | Comma-separated JSON key list; interview answers are extracted and written as top-level context keys. |

Typed accessor: [`Node.HumanConfig`](../../../pipeline/node_config.go).

## Mode dispatch

```mermaid
flowchart TD
    A[HumanHandler.Execute] --> B[resolveHumanPrompt]
    B --> C{cfg.Mode}
    C -->|interview| I[executeInterview]
    C -->|freeform| F[executeFreeform]
    C -->|yes_no| Y[executeYesNo]
    C -->|choice / empty| H[executeChoice]
    I --> IR[runInterview or fallback]
    F --> FR[interviewer.AskFreeform or AskFreeformWithLabels]
    Y --> YR[interviewer.Ask choices=Yes,No]
    H --> HR[interviewer.Ask choices=edge labels]
```

## Execute lifecycle

```mermaid
sequenceDiagram
    participant E as Engine
    participant H as HumanHandler
    participant I as Interviewer
    participant P as PipelineContext

    E->>H: Execute(ctx, node, pctx)
    H->>P: Get last_response (optional)
    H->>H: resolveHumanPrompt (expand vars, append last_response)
    H->>H: dispatchHumanMode (switch on cfg.Mode)
    alt choice mode
        H->>H: collect outgoing edge labels
        H->>I: Ask with prompt choices default_choice
        I-->>H: selected label
        H-->>E: Outcome Success PreferredLabel=selected
    else freeform mode
        H->>I: AskFreeform or AskFreeformWithLabels
        I-->>H: response text
        H-->>E: Outcome Success human_response PreferredLabel matched
    else yes_no mode
        H->>I: Ask prompt with Yes/No choices
        I-->>H: Yes or No
        H-->>E: Outcome Success if Yes else Fail PreferredLabel
    else interview mode
        H->>P: Get questions_key with last_response fallback
        H->>H: ParseStructuredQuestions then ParseQuestions fallback
        alt zero questions
            H->>I: AskFreeform fallback
            I-->>H: response
            H-->>E: Outcome Success human_response answers_key=response
        else
            H->>I: AskInterview questions prev
            I-->>H: InterviewResult
            H-->>E: Outcome Success or Fail on cancel answers_key=JSON summary
        end
    end
```

## Mode details

### Choice (default)

- `executeChoice` collects labels from outgoing edges (falling back to edge
  `To` node ID when a label is empty).
- Presents them via `Interviewer.Ask(prompt, choices, default_choice)`.
- Returns `OutcomeSuccess` with `PreferredLabel=selected`. Routing picks
  the edge whose `Label` matches.
- Uses the bare `default_choice` attr (not the `HumanConfig.DefaultChoice`
  accessor) to avoid the fallback to `default`, which has different
  semantics in freeform mode.

### Freeform

- `executeFreeform` asks the `FreeformInterviewer` interface for open text.
- If the interviewer also implements `LabeledFreeformInterviewer` AND the
  node has labeled outgoing edges, it calls `AskFreeformWithLabels` — the
  TUI shows a hybrid radio+textarea modal (see `CLAUDE.md` § Human gate UX).
- Writes `human_response` and `response.<nodeID>` context keys.
- Attempts to match the freeform text against an edge label via
  `matchFreeformLabel` (case-insensitive, trimmed); sets `PreferredLabel`
  when a match is found.
- **Unmatched replies on a labeled gate (#721).** When no label matches and
  the gate has labeled outgoing edges, the engine never picks an edge by
  lexical target order. It routes to the first unconditional outgoing edge
  labeled `other` (or whose `choice:` routing key is `other`, case-insensitive)
  if one is declared; otherwise the gate fails with an error naming the missing
  `other` edge. Both paths emit `conditional_fallthrough` with
  `edge_priority: other` for `tracker diagnose`. A zero-question interview
  gate's freeform fallback is covered the same way (`Outcome.FreeformReply`).
  Existing workflows that rely on arbitrary typed text at a labeled gate must
  add an `other`-labeled edge. A freeform gate with no labeled edges keeps the
  plain behaviour: the text is stored as `human_response`.

### Yes/No

- `executeYesNo` presents a fixed `["Yes", "No"]` choice via
  `Interviewer.Ask`.
- **Yes → `OutcomeSuccess`, No → `OutcomeFail`**. Pipelines route with
  `when ctx.outcome = success` / `when ctx.outcome = fail` conditions.
- This distinction from choice mode is load-bearing: choice mode always
  returns success and routes on `PreferredLabel`.
- `AutoApproveInterviewer` picks "Yes" (the first choice) by default —
  forward-progress semantics for unattended runs.

### Interview

- `executeInterview` requires the interviewer to implement
  `InterviewInterviewer`.
- Reads structured questions from `questions_key` (default
  `interview_questions`), falling back to `last_response`.
- [`parseInterviewQuestions`](../../../pipeline/handlers/human.go) tries
  `ParseStructuredQuestions` (JSON) first, then falls back to the
  markdown-heuristic `ParseQuestions`. Upstream agents should use
  `response_format: json_object` to force valid JSON.
- If zero questions parse, the handler falls back to
  `executeInterviewFallback` — freeform input with the node's `prompt`, and
  the response is also persisted under `answers_key` for downstream nodes.
- On success: writes `answers_key` (serialized JSON), `human_response` (a
  markdown summary), and `response.<nodeID>`.
- **Canceled interviews return `OutcomeFail`**, not `OutcomeSuccess`.
  Pipeline edges can route on cancellation via `when ctx.outcome = fail`.
- Previous answers (from a prior run of the same node during a retry) are
  loaded from `answers_key` via `DeserializeInterviewResult` and passed to
  `AskInterview` as pre-fill.

### Hybrid (labeled freeform)

Not a distinct `mode`, but the shape of `executeFreeform` when the
interviewer implements `LabeledFreeformInterviewer` and the node has labeled
edges. The TUI shows radio buttons for the labels plus an "other" textarea.
`CLAUDE.md` § Human gate UX specifies the threshold rules for when the TUI
picks `HybridContent` vs. `ReviewHybridContent` (prompt length, label
count).

## Interviewer implementations

| Interviewer | Source | Use |
|-------------|--------|-----|
| `ConsoleInterviewer` | [interviewer_console.go](../../../pipeline/handlers/interviewer_console.go) | Stdin/stdout interactive prompts (non-TUI). |
| `TUIInterviewer` | `tui/` | Default interactive mode. Implements `InterviewInterviewer` + `LabeledFreeformInterviewer`. |
| `AutoApproveInterviewer` / `AutoApproveFreeformInterviewer` | `human.go` | Deterministic — picks `default_choice`, first option, or "Yes". Used by `--auto-approve`. |
| `CallbackInterviewer` / `QueueInterviewer` | [interviewer_callback.go](../../../pipeline/handlers/interviewer_callback.go) | Test harness / fixtures: delegate `Ask` to a callback, or return pre-seeded answers in order. |
| `PausingInterviewer` | [interviewer_pausing.go](../../../pipeline/handlers/interviewer_pausing.go) | Pause mode (#732): records a `pipeline.PausedGate` for `tracker answer` instead of waiting. |
| `AutopilotInterviewer` | [autopilot.go](../../../pipeline/handlers/autopilot.go) | LLM-backed decisions with one of four personas. |
| `ClaudeCodeAutopilotInterviewer` | [autopilot_claudecode.go](../../../pipeline/handlers/autopilot_claudecode.go) | Autopilot via the `claude` CLI subprocess. |
| `WebhookInterviewer` | [webhook_interviewer.go](../../../pipeline/handlers/webhook_interviewer.go) | POSTs gates to an external URL and blocks on a signed callback. |

## Autopilot mode

From `CLAUDE.md` § Autopilot mode:

- `--autopilot <persona>` swaps the default interviewer for
  [`AutopilotInterviewer`](../../../pipeline/handlers/autopilot.go).
- Four personas:
  - `lax` — forward-progress bias; approve unless something is broken.
  - `mid` (default) — balanced; treats decisions like a senior engineer.
  - `hard` — high quality bar; scrutinize, push back on gaps.
  - `mentor` — always approve + provide detailed feedback in reasoning.
- Uses prompt-constrained JSON (`{"choice": "...", "reasoning": "..."}`),
  parsed by `extractJSONObject` / `parseDecision` with one retry on a parse
  failure; no `response_format` field is set on the request.
- **Provider errors hard-fail** per CLAUDE.md — only parse failures fall
  back to the default choice.
- `--backend claude-code` routes autopilot through
  `ClaudeCodeAutopilotInterviewer`, which shells out to `claude` — no API
  key needed.
- Default model is picked by `resolveModel` from a per-provider cheap-model
  table keyed by `Client.DefaultProvider()` (`claude-sonnet-4-6`,
  `gpt-4.1-mini`, `gemini-2.5-flash`), falling back to `claude-sonnet-4-6`;
  override with `WithAutopilotModel`.

## Webhook mode

`--webhook-url <URL>` swaps in
[`WebhookInterviewer`](../../../pipeline/handlers/webhook_interviewer.go).
The flow:

1. Handler calls `Ask` / `AskFreeform` / `AskFreeformWithLabels`.
2. Interviewer generates a per-gate ID and token, POSTs a
   `WebhookGatePayload` (prompt, choices, callback URL, timeout — plus the
   gate `node_id`, `default` and structured `options` handed over by
   `GateAware.BeginGate`, #631) to the configured webhook URL.
3. Interviewer blocks on an internal reply channel with the configured
   timeout (default 10m).
4. External system responds by POSTing a `WebhookGateResponse` back to the
   local callback server at `/gate/<gateID>` — with the per-gate token
   echoed in `X-Tracker-Gate-Token`.
5. Interviewer delivers the response to the waiting handler.

Used for fully headless execution where a real human responds over email /
Slack / push. See CLAUDE.md § Autopilot mode for the distinction between
autopilot (LLM judge) and webhook (human over a transport).

## Auto-approve mode

`--auto-approve` uses `AutoApproveFreeformInterviewer`:

- `Ask` → `default_choice` if set, else first choice.
- `AskFreeform` → canned `"auto-approved"`.
- `AskFreeformWithLabels` → `default_label` if set, else first label.
- `AskInterview` → "yes" for yes/no questions, first option for options,
  `"auto-approved"` for open-ended.

This is deterministic — no LLM call. It's the fastest way to smoke-test a
pipeline end-to-end.

## Pause mode

`handlers.PausingInterviewer` (CLI: no terminal on stdin, `--json`, or
`--gates pause`; library: `Config.GateMode: "pause"`) answers no gate itself.
From the CLI, `tracker answer <run-id> <label>` (or `--text`, `--default`,
`--answers-file`, `--cancel`, `--answer <gate>=<answer>` per gate for several
branch gates) answers a paused run; the run exits 4
while it waits. See `site/content/cli.html#answer`.

- **At a gate with no answer** it returns `pipeline.NewPausedGateError(record)`:
  a `PauseError` with status `paused_gate` carrying a `pipeline.PausedGate` — the
  gate's node, `ScopePath` (from `GateInfoFrom(ctx)`), mode, label, full prompt,
  the exact `choices` / `default` the handler passed, interview questions, a
  fingerprint (`pipeline.GateFingerprint`, over what was asked) and a random
  nonce. The record's mode is the call kind, so an interview that parsed zero
  questions records `freeform`. The handler emits `gate_resolved` with
  `resolution: "paused"` and no error, and the engine stores the record on
  `Checkpoint.PausedGates`, writes `<run dir>/gate.json` (0600, never read back)
  and ends the run with `gate_paused`. No `stage_failed` is emitted.
- **On resume with an answer** (`tracker answer` / `tracker.Answer`) the answer
  is held in memory only. It applies once, to the gate with the same node, scope
  and fingerprint; a gate whose question changed drops it and pauses again with
  the note "the question changed since you answered — answer again". The gate's
  `timeout:` does not run while paused — the process has exited — and
  `--default` takes the declared default explicitly.
- **Parallel branches:** every branch gate is recorded (lowest branch first)
  and they are **answered together** (`AnswerInput.Gates`; CLI `--answer
  <gate>=<answer>`, repeated): answering re-runs the parallel node, siblings
  and their side effects included, so a gate left unanswered would pause it
  again and discard the others. Each gate's fingerprint decides whether its
  answer still fits; when one gate's question changed and it pauses again, the
  node's other gates are recorded as waiting again too (their answers were
  used in that pass, and the node re-runs). A branch gate whose prompt changes
  on every run (e.g. it shows `${ctx.parallel.results}`) can never match its
  answer — keep branch gate prompts to the pre-fan-out context. A billing pause in any branch
  outranks the gates.
- **Subgraphs and `manager_loop`:** a gate inside a child fails closed — a
  routable, non-retryable `OutcomeFail` with "a gate inside a subgraph can't
  pause yet" — because re-running the subgraph would regenerate the question.

The record lives in the checkpoint in the secure state dir, out of the
tool-reachable workdir. That does not make it tamper-proof: a same-UID,
unjailed process that knows the run ID and `$HOME` can still change it (see
`engine.md` § Run-state integrity); the `writable_paths` jail is the real
boundary.

## Gate attachments (#788)

A gate can carry named documents — a spec, a plan, a diff — as structured
attachments rather than one prose blob concatenated into the `prompt:` attr.
This sits beside `options` (#631, the structured form of `choices`): the gate
payload carries both the parseable routing facts and the documents the
responder decides on.

**Source.** `attachments_key` node attr, default `gate_attachments`. The
context value is JSON in either shape:

```json
[{"name": "spec.md", "content": "# Spec\n..."}, {"name": "diff.patch", "content": "..."}]
```

```json
{"spec.md": "# Spec\n...", "diff.patch": "..."}
```

The array form uses the entry order; the object form uses the JSON document's
key order. A malformed entry (not an object in the array form, a non-string or
`null` value in the map form, an empty name) is skipped without disturbing the
rest. An absent, blank or unparseable key yields no attachments and changes
nothing; a malformed map document (missing `}` or trailing data) yields none
either, like an unparseable array. Names are trimmed, control runes dropped (C0,
DEL, NEL, U+2028/U+2029 — a name must not forge a section header), and capped
at 256 bytes on a rune boundary.

**Bounds.** Each attachment's `content` is capped at 256 KiB
(`pipeline.GateMaxAttachmentBytes`); the total across all attachments is capped
at 1 MiB (`pipeline.GateMaxAttachmentsTotalBytes`). Over-cap content is
truncated on a UTF-8 boundary and the entry's `truncated` flag set — an
attachment is never dropped silently. Attachments past the total budget keep
their name with an empty content and `truncated: true`.

**Prompt rendering.** `resolveHumanPrompt` appends, in attachment order, a
blank line plus `===== <name> =====` and the content for each attachment — so
the TUI modal, console and webhook responders see the documents as prose, and
`gate_attachments` carries them structurally. (Interview mode passes its parsed
questions to the interviewer instead, so a `mode: interview` gate's attachments
appear on `gate_opened` / `gate_attachments` and in its zero-questions freeform
fallback, but not in its question UI.) With
no attachments the prompt is byte-identical to the authored one. Content is
untrusted text: a `===== … =====` line inside a document is not escaped in the
rendered prompt, so a consumer that needs structure reads `gate_attachments`.

**Payload.** `gate_opened` carries the attachments as `GateDetail.Attachments`
(`attachments` on the event); the `activity.jsonl` gate entry carries
`gate_attachments` (copied, like `gate_options`) and the `--json` NDJSON
`StreamEvent` inherits it. The responder prompt is still truncated to
`GateMaxPromptBytes` on `gate_prompt`; consumers that need the full documents
read them from `gate_attachments`. Attachment content is responder-visible text
only: it is never interpolated into a shell command and is JSON-escaped on the
wire. The activity-log readers accept lines up to 8 MiB
(`maxActivityLineBytes`) so a worst-case escaped 1 MiB attachment event does
not stop them.

## Gate status (#790)

A gate can carry a compact structured status block — plan milestones / coverage
gaps / status, or a review's branches passed out of total — so a consumer
(tracker-runner's scannable header) reads the numbers from structure instead of
counting artifacts.

**Source.** `status_key` node attr, default `gate_status`. The context value is
a JSON object mapping key to scalar:

```json
{"milestones": 5, "coverage_gaps": 0, "status": "ok"}
```

Keys keep the JSON document's own order (a Go map would lose it). String,
number and bool values are carried — numbers and bools in their JSON spelling
(`"5"`, `"true"`) — and a `null`, object or array value is skipped, leaving
its neighbours intact. Keys and values are trimmed, control runes dropped (C0,
DEL, NEL, U+2028/U+2029 — a value must not inject a prompt line) and capped (64
and 128 bytes on a rune boundary); a key that sanitizes to empty is skipped. An
absent, blank or unparseable key yields no status block and changes nothing; a
malformed document (not an object, missing `}`, trailing data) yields none. At
most 32 tokens (`pipeline.GateMaxStatusTokens`) are kept; the rest of the
document is still consumed and validated.

**Prompt rendering.** `resolveHumanPrompt` (and the interview zero-questions
freeform fallback) prepends one compact line above the prompt body and
attachment sections:

```
milestones: 5 · coverage_gaps: 0 · status: ok
```

With no status block the prompt is byte-identical to before. Interview mode's
question UI shows its parsed questions instead, so a status block appears on
`gate_opened` / `gate_status` and in the fallback, not in the question UI. Keys
and values are responder-visible text only: never shell-interpolated and
JSON-escaped on the wire. In the rendered compact line neither is escaped — a
` · ` or `: ` inside a key or value is ambiguous there — so a consumer that
needs structure reads `gate_status`.

**Payload.** `gate_opened` carries the block as `GateDetail.Status` (`status`
on the event, an ordered `[{"key", "value"}]` array); the `activity.jsonl` gate
entry carries `gate_status` (copied, like `gate_attachments`) and the `--json`
NDJSON `StreamEvent` inherits it.

## Outcomes produced

| Mode | Status | PreferredLabel | ContextUpdates |
|------|--------|----------------|----------------|
| choice | `OutcomeSuccess` | selected label | — |
| freeform | `OutcomeSuccess` | matched label (if any); otherwise the `other` edge on a labeled gate, or the gate fails with an error | `human_response`, `response.<nodeID>` |
| yes_no | `OutcomeSuccess` (Yes) or `OutcomeFail` (No) | `"Yes"` or `"No"` | — |
| interview | `OutcomeSuccess`, or `OutcomeFail` on cancel | — | `answers_key` (JSON), `human_response` (summary), `response.<nodeID>` |
| interview (fallback) | `OutcomeSuccess` (`FreeformReply`) | matched label (if any); same unmatched `other` / fail rule on a labeled gate (#721) | `human_response`, `response.<nodeID>`, `answers_key` (same as response) |

On timeout with `timeout_action=default` and a `default_choice` set, the
handler returns `OutcomeSuccess` with `PreferredLabel=<default>` and
writes `human_response=<default>`. Without a default: `OutcomeFail` with
`human_response=timed out (no default)`.

## Events emitted

The handler emits `EventGateOpened` / `EventGateResolved` (correlated by
`GateDetail.GateID`) through the pipeline event handler when one is wired
(`WithHumanPipelineEmitter`); the engine emits `EventStageStarted` /
`Completed` / `Failed` around `Execute`. The cancel path in interview mode
is a specific concern:

- All modal content types in the TUI must implement `Cancellable` so
  Ctrl+C calls `Cancel()` to close reply channels.
- **Never block a handler goroutine on a channel with no cancellation
  path**. Gate timeouts use `runGate` (`human_gate_call.go`), which derives a
  per-gate cancelable context and cancels only that gate on timeout so
  context-aware interviewers unblock; legacy interviewers without a
  `*Context` method get `Cancel()`/`Close()` as the fallback.

## Edge cases and gotchas

- **Choice mode requires outgoing edges.** `executeChoice` errors with
  `human gate node %q has no outgoing edges to derive choices from` if the
  node is a terminal sink.
- **`default` vs `default_choice` have different fallback chains.** Choice
  mode reads the raw `default_choice` attr only. Freeform mode reads the
  raw `default` attr only. `HumanConfig.DefaultChoice` (the typed
  accessor) unifies the two by preferring `default_choice` with fallback
  to `default` — used by timeout handling.
- **Timeouts are per-gate.** `runGate` cancels only that gate's context, so
  context-aware interviewers unblock; a legacy interviewer (no `*Context`
  method) is told to cancel via `Cancel()`/`Close()`, and one that ignores
  cancellation can leave its call goroutine blocked. The old `withTimeout`
  helper no longer exists.
- **Freeform mode + no `FreeformInterviewer`** is an error. The handler
  checks interface assertion and returns a hard error if the configured
  interviewer doesn't support freeform input.
- **Interview JSON parsing filters "other"-variant options.** The TUI always
  provides its own "Other" escape hatch, so upstream agents should list
  only the real options. `ParseStructuredQuestions` drops redundant "other"
  entries via `filterOtherOption`.
- **Canceled interview returns OutcomeFail.** Downstream edges should route
  on `when ctx.outcome = fail` if you want to handle cancellation — a
  retry of the node pre-fills previous answers.

## Example

```dip
wait.human ApprovePlan
  mode: "yes_no"
  prompt: "Approve this plan?\n\n${ctx.last_response}"
  timeout: "15m"
  timeout_action: "default"
  default_choice: "No"

Planner -> ApprovePlan
ApprovePlan -> Execute when: ctx.outcome = success
ApprovePlan -> Escalate when: ctx.outcome = fail
```

Presents a Yes/No prompt with the planner's output embedded. On 15-minute
timeout, takes the `No` default and routes to `Escalate`.

```dip
wait.human InterviewConstraints
  mode: "interview"
  prompt: "Answer the planner's questions:"
  questions_key: "interview_questions"
  answers_key: "constraint_answers"
  writes: "timeout_seconds,retry_strategy"

QuestionGen -> InterviewConstraints
InterviewConstraints -> Build when: ctx.outcome = success
InterviewConstraints -> Cancel when: ctx.outcome = fail
```

`QuestionGen` writes JSON questions to `interview_questions`. The gate
parses them, runs a form UI, serializes answers to `constraint_answers`,
and additionally extracts `timeout_seconds` and `retry_strategy` as
top-level context keys via `writes`.

## See also

- [`pipeline/handlers/human.go`](../../../pipeline/handlers/human.go) —
  handler core
- [`pipeline/handlers/human_attachments.go`](../../../pipeline/handlers/human_attachments.go)
  — gate attachment parsing, bounds and prompt rendering (#788)
HEAD
- [`pipeline/handlers/interviewer_pausing.go`](../../../pipeline/handlers/interviewer_pausing.go) /
  [`human_gate_pause.go`](../../../pipeline/handlers/human_gate_pause.go) —
  pause-mode interviewer and the subgraph/manager_loop refusal (#732)
- [`pipeline/handlers/human_gate_status.go`](../../../pipeline/handlers/human_gate_status.go)
  — gate status parsing, bounds and prompt rendering (#790)
- [`pipeline/handlers/autopilot.go`](../../../pipeline/handlers/autopilot.go)
  — LLM autopilot
- [`pipeline/handlers/webhook_interviewer.go`](../../../pipeline/handlers/webhook_interviewer.go)
  — external webhook
- [`pipeline/handlers/interview_parse.go`](../../../pipeline/handlers/interview_parse.go)
  — question parser
- [`pipeline/handlers/interview_result.go`](../../../pipeline/handlers/interview_result.go)
  — answer serialization
- [`tui/`](../../../tui/) — interactive modals (HybridContent,
  ReviewHybridContent, ReviewContent)
- [Pipeline Context Flow](../context-flow.md) —
  `human_response` / `preferred_label` semantics
- `CLAUDE.md` §§ `Human gate UX`, `Yes/No mode`, `Interview mode`,
  `Autopilot mode`
