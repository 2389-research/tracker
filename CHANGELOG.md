# Changelog

All notable changes to tracker will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Entries about the companion verification binaries (`tracker-conformance`,
`tracker-swebench`) and the drift/complexity/docs gates go under a
`### Tooling & verification` group, kept separate from the product-facing
Added/Changed/Fixed groups so a reader scanning "what's new for me" is not
interleaved with harness internals.

## [Unreleased]

### Added

- **A `subgraph` node's `working_dir` scopes its child engine (#814, #420
  phase 1).** `SubgraphHandler` previously ignored a `working_dir` on the
  subgraph node, so every node in the child engine resolved against the
  parent run workdir and a parallel subgraph slot could not build in its own
  git worktree. Now a non-empty `working_dir` (including one that arrives via
  a parallel node's `branch.N.working_dir` override) is validated with the
  same rules as a tool node's `working_dir` and passed to the child registry:
  the child codergen handler's `workingDir` and the child tool environment
  root are both re-rooted there. Relative paths resolve under the parent run
  workdir like a codergen node's `working_dir`; absolute paths stay as-is.
  Absent or empty leaves existing subgraph behavior unchanged.

### Changed

- **Codebase hygiene audit (`docs/audits/2027-01-01-hygiene-audit.md`).**
  A read-only, module-by-module pass over the whole tree at `9e05ceab` —
  eight slice reports (329 findings: 47 P1, 170 P2, 112 P3) plus a
  cross-module synthesis of the recurring seams (hand-synced parallel lists,
  two drifted child-pipeline runners, no event/outcome choke point, four
  drifting provider adapters, the exported surface vs the documented one, the
  complexity ratchet's shape, duplicated utilities, dead code) and a
  prioritised Wave 1/2/3 plan. Docs only; no code changed.

- **`pipeline.RegistryFactory` gained a `workingDir string` parameter (#814).**
  Breaking exported signature change (pre-1.0, allowed by
  `docs/api-stability.md` §3): `pipeline.RegistryFactory` is now
  `func(graph *Graph, parentNodeID string, workingDir string) *HandlerRegistry`,
  and `handlers.NewRegistryFactory` returns the new shape. Custom factories
  must accept the third argument; `ManagerLoopHandler` passes `""` (its child
  behavior is unchanged). `SubgraphHandler` passes its resolved `working_dir`
  (see Added), and the child environment keeps the parent run workdir as its
  writable_paths jail session root so a scoped `working_dir` cannot relocate the
  jail anchor outside the run workdir.

- **`build_product` review fan-in stays `all` (3-of-3) — #807 decided, no
  change.** `CheckReviewsComplete` deliberately requires all three reviewer
  reports (#313: a 2-of-3 quorum would proceed with the adversarial lane
  absent), a transient 429/503 is already retried by the LLM retry middleware
  (3 retries, `Retry-After` honoured), and a genuine lane failure opens the
  `EscalateVerification` gate. ROADMAP.md and the site roadmap drop the open
  #807 note.

- **`run.json` now carries the run's redacted `--param` values (#804).**
  `Config.Capture` (and the CLI capture path) wrote the spec artifacts, but
  `spec.params` in `run.json` was always empty: `finalizeCapture` discarded the
  `SpecManifest` `WriteSpecArtifacts` returned and `applySpecToManifest` never
  filled `Spec.Params`. The redacted params are now written to
  `workflow.params.json` (0o600, via the hardened capture write path, only when
  at least one param was given — best-effort like the other spec artifacts) and
  read back into `Spec.Params`, so `AssembleRunManifest`, `WriteRunManifest` and
  the `tracker run-json` backfill all carry them. Redaction is by key name only
  (`token|secret|password|passwd|credential|api_key|access_key|private_key|auth`
  → `[redacted]`); a credential passed under an innocuous name is persisted.

- **Built-in labeled freeform gates now declare an `other` edge (#801).**
  Since #721 an unmatched freeform reply on a labeled human gate routes to an
  unconditional outgoing edge labeled `other`, or fails the gate when none is
  declared. No built-in declared one, so typed free text at a built-in gate
  halted instead of following the prompt's promised meaning — for example
  `quickfix` ReviewDiff, whose prompt already says typing anything else is
  taken as revision feedback. Added the `other` edge to: `quickfix`
  (ReviewDiff → AskRevision, FinalDecision → AbortRun), `build_product`
  (ApprovePlan → Decompose with `restart: true`, OperatorDecision →
  EscalateMilestone, EscalateMilestone → MarkMilestoneDone with
  `override: true`, EscalateReview → Cleanup with `override: true`,
  EscalateVerification → AbortRun), `build_product_with_superspec`
  (ApprovePlan → BuildPlan with `restart: true`, EscalateToHuman → AbortRun,
  MergeConflict → AbortRun), `ask_and_execute` (ApproveSpec → WriteSpec with
  `restart: true`, AllCandidatesRed → AbortRun, EscalateToHuman → AbortRun),
  and `deep_review` (ReviewPlan → WriteRemediationPlan with `restart: true`).
  Each routes to the gate's prompt-named meaning or its unattended default.
  Existing label edges that share a target with a new `other` edge carry a
  `when ctx.preferred_label = <label>` guard, because dippin's DIP009 rejects
  two unconditional edges with the same endpoints regardless of label; a label
  reply still lands on them (the guard matches the label it carries). The
  reserved `other` label is hidden from the choices and structured options
  shown to the responder — interactive gates already offer one freeform
  "other" box — while unmatched free text and a typed `other` still route to
  that edge. Updated quickfix's stale pre-#721 comments, the
  quickfix section of `site/content/workflows.html`, and the engine
  architecture note; added dippin scenario cases pinning every new `other`
  edge.

### Fixed

- **`build_product` `ShowPlan` keeps an oversized plan inside the ApprovePlan
  gate's attachment caps (#802).** The rendered `gate_attachments` JSON is
  bounded to 1,048,576 bytes (1 MiB, matching the gate's total attachment
  cap; the tool node's 2 MiB output cap remains a backstop), and no single
  document may exceed the gate's 256 KiB per-attachment cap. When a payload
  is over budget, `ShowPlan` re-emits it with a per-document raw cap of
  170,000 bytes (6 × 170,000 fits the 1 MiB total with room for the markers),
  keeping each document's head — backed off to a UTF-8 rune boundary so a
  multibyte rune is never split — and appending a
  `_… truncated: kept first N of M bytes …_` marker. The cap halves for up to
  four tries (which always fits with these constants); a single summary
  attachment naming each file and its byte size remains as a last-resort
  fallback that the shipped constants never reach. Under the budget the
  output is byte-identical to before. An oversized plan can no longer reach
  `ApprovePlan` as tail-truncated invalid JSON with zero attachments, or leave
  documents emptied past the gate's caps.

## [0.84.0] - 2026-12-31

### Added

- **Structured gate status block (#790).** A `wait.human` gate can carry an
  ordered key/scalar status block — plan `milestones` / `coverage_gaps` /
  `status`, or a review's `branches_passed` / `branches_total` — read from
  context (`status_key` attr, default `gate_status`) as a JSON object. Key
  order follows the JSON document; string, number and bool values are carried
  (non-strings in their JSON spelling) and `null`/object/array values are
  skipped. Keys and values are trimmed, control-stripped and bounded, at most
  32 tokens. `gate_opened` carries the block as `GateDetail.Status`
  (`status` on the event; `gate_status` on the activity.jsonl entry and the
  `--json` NDJSON stream). When present the responder prompt leads with one
  compact line (`milestones: 5 · coverage_gaps: 0 · status: ok`) above the
  prompt body and attachment sections; when absent the prompt is
  byte-identical to before.

- **Gate attachments: named documents on a human gate (#788).** A `wait.human`
  gate can carry its artifacts as structured named documents instead of one
  concatenated `===== file =====` prose blob. The handler reads them from
  context (`attachments_key` attr, default `gate_attachments`) as JSON — an
  array of `{"name", "content"}` objects or an object mapping name to
  content — and `gate_opened` carries them as `GateDetail.Attachments` (with
  `gate_attachments` on the activity.jsonl entry and `--json` NDJSON). Each
  attachment's content is capped at 256 KiB and the total at 1 MiB; over-cap
  content is truncated with `truncated: true`, never dropped. When attachments
  are present the responder-visible prompt appends a blank line plus
  `===== <name> =====` and the content for each, in input order; with none the
  prompt is byte-identical to before. Sits beside #631's structured gate
  `options`.
- **Site: `/trust` page consolidating the trust story (#581).** New
  `site/content/trust.html` gathers the four guardrails (budget caps,
  tamper-evident audit log, `writable_paths` sandbox, `tracker diagnose`),
  each linking the architecture doc behind it, plus an "Honest limits" section
  and a reserved Benchmarks slot (first scored SWE-bench run tracked in #465).
  Added "Trust & safety" under Concepts in `site/data/nav.yaml`. Also fixes
  the site nav partial to `hugo.Data` (`.Site.Data` was removed in Hugo 0.171)
  and corrects the budget-guard dimension list in `docs/architecture/engine.md`
  (tokens → cost → wall-time → stall).

- **Run-start warning for an unpriced model under a cost ceiling (#627).** When
  a dollar ceiling is configured (`--max-cost`, `Config.Budget.MaxCostCents`, a
  `.dip` `defaults:` `max_cost_cents`, or a positive `max_cost_usd` on the graph
  or a node) and an agent node pins a model the pricing catalog does not price,
  the run emits one `warning` event per distinct model before any node runs
  (visible in the activity log, the TUI, `--json` NDJSON and console output; a
  library caller with no event handler gets it through the diagnostic warning
  log). The warning names the model, says the ceiling cannot bound usage priced
  at $0 for it, and that `--max-tokens` still bounds the run. It never refuses
  to start. Custom-gateway providers (`openai-compat`) and subscription usage
  labels are $0 by design and stay silent. `tracker doctor <pipeline.dip>` now
  warns about the same unpriced model next to its deprecated-model warning.

- **`--profile` run-flag presets (#463).** `tracker wf.dip --profile
  interactive|overnight|ci` applies a named bundle of run flags instead of
  typing five of them. `interactive` is today's default behavior and changes
  nothing. `overnight` sets `--no-tui`, `--autopilot mid` gates,
  `--max-wall-time 8h` and `--sleep-aware-budget`. `ci` sets `--no-tui`,
  `--json`, `--auto-approve` gates, `--max-wall-time 1h` and
  `--fail-on-override`. A flag you pass explicitly always wins over the
  profile (`--profile ci --max-wall-time 30m` yields 30m): precedence is flag
  defaults, the workflow `defaults:` block, the `--profile` overlay, then
  explicit CLI flags. One pre-existing exception: an explicit zero on a budget
  flag (`--max-wall-time 0`) means "unset", so a workflow `defaults:` cap still
  applies to it. No profile sets a tool-safety escape hatch
  (`--bypass-denylist`, `--tool-allowlist`, `--tool-denylist-add`,
  `--force-bundle-mismatch`) or a token/cost cap (`--max-tokens`,
  `--max-cost`) — those stay operator decisions or live in the workflow. An
  unknown profile name is rejected at parse time with the valid values listed.
  `tracker --help` names the three profiles in one line and `tracker --help-all`
  prints the full table.

- **Per-workflow/node override for the deterministic restart fail-fast
  (#767).** The K=2 identical-signature restart fail-fast (#753) is now
  overridable with `deterministic_restart_limit: off|<n>` — `off` disables it
  so a loop that legitimately repeats an identical failure (a poll loop) keeps
  its full `max_restarts` budget, and `<n>` sets K (the next identical failure
  after n identical restarts aborts, error `... repeated n times`). Resolved
  from the restart target node's attr, then the routing node's attr (where a
  `.dip` agent `params:` block sits when the loop header is a tool node), then
  the graph-level attr (`Graph.Attrs`: DOT/programmatic callers; dippin has no
  typed `defaults` field yet, so a `.dip` workflow uses the node `params:`),
  defaulting to K=2. Values are validated fail-closed
  (`Validate` and the dippin adapter reject anything but `off` or a canonical
  positive integer; the engine fails the run on an invalid value rather than
  defaulting).

- **`tracker diagnose` and `ClassifyFailure` name a deterministic restart
  abort (#769).** A run that ends in the #753 deterministic restart fail-fast
  now classifies in `ClassifyFailure` as `Kind: "deterministic_restart"` —
  "Loop aborted — the same failure kept repeating", naming the loop target and
  repeated signature and pointing at the failing node rather than at
  `max_restarts` — instead of the `generic` "Run failed" cause. The typed
  abort is checked before the billing text scan, so a repeated failure whose
  detail quotes a quota message still reads as a loop abort. `tracker
  diagnose` detects the fail-fast from the terminal `pipeline_failed` line's
  `deterministic failure: <signature> repeated <K> times` text and raises a
  `deterministic_restart` suggestion naming the repeated signature and the
  failing node, with the fix (raising `max_restarts` will not help).

### Changed

- **Root docs refreshed against current main (ROADMAP.md, ARCHITECTURE.md,
  CLAUDE.md, trackerbot/chat READMEs).** ROADMAP.md's Now tier drops the
  shipped items (#627, #280, #458, #581, #585, #463, #450, #638, #714) and
  lists the post-v0.83.0 work plus the open audit follow-ups (#801, #802,
  #804, #771) — the v0.84.0 release prep then folds that list into the
  shipped v0.84.0 entry and moves the audit follow-ups to Next;
  ARCHITECTURE.md's Outcome sketch, edge
  priority (else/other/fallback), event list and context namespaces match
  `pipeline/`; CLAUDE.md records the autopilot default-model table, the
  deterministic restart fail-fast, the #627 unpriced-model warning, the pause
  `CheckpointDir` constraint, `--profile` and gate attachments/status;
  trackerbot/trackerchat READMEs name the real default model
  (`claude-haiku-4-5`); the `pipeline/inputs.go` `ErrUnsupportedKind` comment
  is corrected.
- **`build_product` ApprovePlan gate carries its plan documents as named gate attachments (#789).** `ShowPlan` now prints `{"gate_attachments": [{"name", "content"}, …]}` on stdout — the six `.ai/decisions/` documents (`milestones.md`, `requirement-coverage.md`, `spec-ambiguities.md`, `behavioral-contracts.md`, `spec-quality.md`, `spec-forge-log.md`) built with `jq --rawfile` (jq ≥ 1.6 is required in the tool sandbox) — and declares `writes: gate_attachments`. A missing file becomes a short "(not found)" content, so a missing artifact never fails the gate. `ApprovePlan` keeps its authored review prompt, declares `reads: gate_attachments`, and no longer interpolates `${ctx.tool_stdout}`, so the responder sees the `===== <name> =====` sections from the #788 handler with nothing duplicated. `ShowPlan`'s output cap rises to 2 MB for the JSON-escaped payload.

- **Documentation audit against 0.83.0 / current `main`.** Corrected stale and
  missing facts across `README.md`, `docs/api-stability.md`,
  `docs/architecture/**`, and the handler deep-dives — pause mode and
  `tracker answer` (`Config.GateMode`, `PausingInterviewer`, `gate.json`
  mirror, run lock, `invocation.json`), the pause-aware status/event tables,
  `deterministic_restart_limit` validation across every configured tier,
  session `Disposition`, freeform `other`-edge routing and `conditional_fallthrough`
  priority, gate attachments (`GateDetail.Attachments`, `gate_attachments`, the
  8 MiB activity-line limit), the unpriced-model run-start warning
  (`llm.IsPricedForProvider`), `EventWarning` in the TUI, the `writable_paths`
  glob + bash refusal and `IsFileScopedGlob`, token double-count node-ID
  composition (#717), inherited subgraph run ids (#718), `--profile`, the
  `--gateway-url` / `--gateway-kind` Config fields (not env vars), the
  adapter's typed IR fields (security, tool, branch, defaults), `fan_in_policy`
  / `quorum`, billing-pause and turn-breach outcomes, `report_status`, and the
  library seam (`Answer`, `ValidateAnswer`, `WaitingRuns`, `PendingGates`,
  `GateMode` constants, `ResolveProviderBaseURL*`, `ErrGatewayRouteRefused`,
  `pipeline.ParseDOTSource`). Also fixed one broken upgrade-guide anchor, two
  stale README pipeline diagrams and several duplicated/misnamed symbols. Docs
  only; no code changes.

- **`writable_paths` glob + bash now refuses to start unless the glob ends in `/**` (#280).**
  Landlock bounds the Bash subprocess to the directory ancestor of a glob's
  static prefix, so the Bash tier is exact only when the glob's final segment
  is `**` (`**`, `workspace/**`, `dir/**`). Any other shape — a plain file
  path (`workspace/out.md`), a leaf wildcard (`workspace/*.md`), a non-leaf
  metachar without `**` (`w*/out.md`), a trailing-slash directory glob
  (`dir/`), or `**` with a suffix (`**/x.md`, `a/**/b.md`) — grants bash a
  directory bound broader than the glob matches. When a node declares any such
  glob while bash is available (`tool_access` unset), session start now
  refuses with a non-retryable, routable `OutcomeFail` naming the glob, its
  Landlock bound, and the fix: narrow `tool_access` (`read_only` / `none`) to
  remove bash, or use a `/**` glob (`workspace/**`). Applies in both
  `writable_paths_mode` values; `**`-ending globs with bash are unchanged.
  Documented in `CLAUDE.md` and `docs/architecture/engine.md`.

- **Root-package assembly helpers moved into their owning packages (#450).**
  The unexported helpers that existed only to decompose the root façade now
  live with the code they serve: `positiveIntAttr` / `positiveDurationAttr` /
  `boolAttr` → `internal/attrs`, the gateway suffix tables, adapter
  constructors and provider-constructor maps → `internal/providerwire`, and
  `parseDOTSource` → `pipeline.ParseDOTSource`. No behaviour change and no change
  to the root `tracker` API surface (`tracker.GatewayKind`,
  `ResolveProviderBaseURL`, `ResolveProviderBaseURLStrict`,
  `ErrGatewayRouteRefused` and `ResolveBudgetLimits` behave identically; the one
  additive export is `pipeline.ParseDOTSource`).

- **The README and the docs homepage show the live TUI (#458).** A recorded run
  (`site/static/tui.gif`, 1200x720, ~7 s) now sits above the fold in both
  places: in the README between the intro and Quick Start, and in the
  homepage hero (`.hero-shot`). The clip is a real capture of the binary built
  from this repo running a four-node pipeline (two `tool` gates, a multi-turn
  agent node on `openai-compat`, a reporting node) in a scratch repo: it shows
  the pipeline panel with status lamps, the streaming per-node activity log of
  agent tool calls and the token/elapsed meter, then the run summary.

- **Website audit against current main: every `site/content` page checked and stale facts fixed.**
  The homepage hero now names the current release
  (v0.83.0 at the time; v0.84.0 after the release prep) and says budget caps are checked
  between nodes. `roadmap.html` matches ROADMAP.md's tiers while reflecting the issue
  tracker and the CHANGELOG: the
  shipped pause-at-gate 2a work, `#627`/`#280`/`#714`/`#463`/`#450`/`#458`/`#581`/`#638`
  and other closed items no longer sit in Now as pending, a v0.82.0 and a v0.83.0 entry
  were added to Recently shipped (the post-v0.83.0 block was later folded into the
  v0.84.0 entry), and Next/Later
  reflect what is actually open. `cli.html`: the `tracker answer`, `--gates` and exit
  code 4 version badges now say v0.83.0 (the `paused_gate` status and `gate_paused` landed in v0.82.0), `--no-tui`
  documents its `--json`/`--gates pause` selection, `tracker answer` lists its `--json`/
  `--verbose` flags, name resolution includes `estimate`, the `estimate` example matches
  current output, the Claude Code error-mapping row documents `on_permission_denial: warn`
  and `permission_denied`, and the diagnose table has a deterministic-restart-abort row.
  `architecture.html` now says six terminal statuses, widens the `paused_gate` row with
  its v0.83.0 parts, adds stall to the budget guard, documents `on_permission_denial: warn`
  and gate attachments on `wait.human`, corrects the edge-selection order (condition,
  label, suggested, `else`, weight) and the cache-rate wording, adds a deterministic
  restart fail-fast card, and gains an Emitted events section (gate payloads incl.
  `gate_attachments`, `gate_paused`, `session_end` `disposition`, `warning`) plus two
  Library API cards (sources/catalog/inspection, pause/answer/inputs) matching
  `docs/architecture/embedding.md`.
  `models.html` uses `OPENAI_COMPAT_API_KEY` / `OPENAI_COMPAT_BASE_URL` and documents the
  #627 unpriced-model warning; `glossary.html` adds the paused statuses, `IsPaused()`, the
  stall budget, gate attachments, `on_permission_denial: warn` and `verify-tests --coverage`;
  `workflows.html` corrects the quickfix review-gate wording for #721 and the
  `build_product` edge coverage (94/96, two named edges); `trackerbot.html` fixes the
  `TRACKERBOT_MODEL` default; `transport.html` lists the gate/disposition payloads, the
  `PausingInterviewer` seam and the resume file lock; `trust.html` states the
  unpriced-model ceiling warning; `changelog.html` adds the two
  missing v0.83.0 Fixed items (#762, the #758 `go list` follow-up).

### Fixed

- **`openai-compat` adapter closes the Meta Muse wire gaps (#793).** Six
  small fixes from the #782 spike: base URLs with a trailing slash (including
  `.../v1/`) normalize to `<host>/v1/chat/completions` instead of a `//v1`
  path; a tool-less request sends neither `tools` nor `tool_choice` (Meta
  accepts only `"auto"`, so `tool_choice: "none"` under restricted tool
  access was a 400); `llm.Request.SafetyIdentifier` is sent as
  `safety_identifier` when set; HTTP 413 is classified by its message —
  context-length wording stays `ContextLengthError`, otherwise a non-retryable
  `InvalidRequestError` (Meta's 413 is `payload_too_large`); the adapter reads
  the `x-ratelimit-*` headers into `RateLimitInfo` on Complete and Stream (no
  reset header → `ResetAt` nil); and `ModelContextWindow` falls back to the
  model-only pricing entry when the provider-scoped lookup is empty or has no
  context window, so `ModelContextWindow("openai-compat", "muse-spark-1.3")`
  returns 1048576.

- **Model-pin detection now covers parallel branch overrides and
  `llm_fallbacks` (#785).** The collector behind the #627 run-start unpriced
  warning and the doctor deprecated/unpriced checks read only bare node
  `llm_model` / `llm_provider` attrs, so a model pinned via a parallel
  branch (`branch.<n>.llm_model` / `branch.<n>.llm_provider`) or named in
  `llm_fallbacks` was missed. Both shapes now flow into the run-start warning
  and the doctor checks, with the same provider resolution, dedupe, sorting
  and custom-gateway/subscription exclusions.

- **Every configured `deterministic_restart_limit` is validated, not only the
  one precedence selects (#775).** A valid higher-precedence value used to hide
  an unparseable lower-precedence one: a restart-target node with
  `deterministic_restart_limit: off` plus a graph-level `soon` resolved to
  `off` without ever parsing `soon`, so a run that skipped `Validate` burned
  the full `max_restarts` budget instead of failing closed. The engine now
  parses the graph attr and both node candidates before applying precedence, so
  an invalid value anywhere fails the run at the first restart with the same
  `invalid deterministic_restart_limit` error.

- **Deterministic restart fail-fast counts alternating failing nodes (#768).**
  The consecutive-identical-restart tracker compared the whole
  `<nodeID>: <detail>` signature, so a two-node loop whose nodes alternated
  failing with the same detail reset the count on every hop and burned the
  full `max_restarts` budget. The count now compares the normalized failure
  detail across nodes (`RestartSignatureState.Detail`); a changed detail and a
  failure with no detail still keep the full budget.

## [0.83.0] - 2026-12-30

### Added

- **Session stop reasons reach hosts (#754).** `agent.EventSessionEnd` now
  carries `Disposition` — the `agent.Disposition.String()` token (`completed`,
  `error`, `empty_response`, `loop_detected`, `node_cost_exceeded`,
  `no_progress`, `max_turns`) — on every stop path, and
  `pipeline.SessionStats.Disposition` carries the same token in the trace
  (`run.json`), populated from `SessionResult.Disposition` in
  `buildSessionStats` for native sessions only — claude-code and ACP sessions
  derive no disposition and report it empty. The `--json` stream and
  `activity.jsonl` write it as `disposition` on `session_end` lines. A parallel
  node's summed stats keep `Disposition` only when every branch reports the
  same non-empty token; disagreement keeps it empty.

- **`on_permission_denial: warn` for Claude Code nodes (#749).** A node whose
  tool call Claude Code refused (a `PreToolUse` hook `deny`, a settings rule)
  used to fail even when the model worked around it and answered
  `STATUS: success` (#676). `on_permission_denial: warn` logs the refusal and
  lets the node finish on its own result (`auto_status`, declared writes,
  normal routing); the default stays `fail`. The attribute arrives through the
  agent `params:` block until dippin-lang has a typed field. The fail path now
  also records the refusal count and tool names in the `permission_denied`
  context key (`2: Bash, Write`, with `(+N more)` past 10 refusals; cleared to
  `""` by every other agent outcome, like `node_cost_exceeded`) so a
  conditional edge can route a refused-but-answered node. The key is reserved
  from declared `writes:`.

- **`tracker answer` and pause mode for human gates (#732).** Without a
  terminal on stdin (an agent's shell, CI, a script) or with `--json`, a run
  now stops at its first human gate in the resumable `paused_gate` status,
  exits **4**, and prints the gate — question, options, full prompt — and the
  exact command that answers it; `<run dir>/gate.json` mirrors it for
  agents. `tracker answer` lists waiting runs, `tracker answer <run-id>`
  shows the gate, and `tracker answer <run-id> approve` (or `--text`,
  `--default`, `--answers-file`, `--cancel`, or one `--answer <gate>=<answer>`
  per gate when parallel branches wait at several) validates the answer
  against the gate recorded in the run's checkpoint, rebuilds the run from how
  it was started (same directory, flags and `--param` values — refused if the
  workflow changed), and resumes it. `--gates auto|console|pause` picks the
  behaviour explicitly.

- **Pause at a human gate (library seam, #732).** `Config.GateMode: "pause"`
  makes every human gate pause the run in `paused_gate` instead of blocking:
  `handlers.PausingInterviewer` records exactly what the gate asked
  (`pipeline.PausedGate` — prompt, choices, default, interview questions, a
  fingerprint, a nonce) on the checkpoint in the secure state dir, mirrors it
  to the run dir's `gate.json`, and `Result.PausedGate` names the gate.
  `tracker.Answer` validates an answer (`tracker.ValidateAnswer`) against the
  checkpoint record — never `gate.json` — and resumes the run holding the answer
  in memory; `tracker.WaitingRuns` lists waiting runs and `tracker.PendingGates`
  reads one. A gate-paused resume keeps its context (no resume compaction) and
  its budget spans every answer. Parallel branch gates are all recorded (lowest
  branch first; they are answered together — `AnswerInput.Gates` — because
  answering re-runs the parallel node); a gate inside a subgraph or
  `manager_loop` child fails closed in pause mode. Every resume of an existing
  checkpoint (`tracker -r`, `Config.ResumeRunID`, `tracker.Answer`) now holds a
  per-run OS file lock in the secure state dir, released when the process
  exits however it exits, so a second resume of the same run fails with
  `pipeline.ErrRunLocked`. `gate_paused` names the waiting gate, its scope,
  how many wait, and the `tracker answer` command with the run's `-w` /
  `--artifact-dir` (`gate_node`, `gate_scope_path`, `gate_waiting`,
  `gate_answer_command`). Only the secure checkpoint counts: a checkpoint copy
  in the run dir is never listed or answered. Gate events gain
  `resolution` / `fingerprint` (activity log `gate_resolution` /
  `gate_fingerprint`, NDJSON likewise), and `GateQuestion` gains `context`.
  `handlers.GateInfoFrom(ctx)` gives an interviewer the gate's identity, full
  prompt and scope on every `Ask*Context` call.

- **Deterministic restart fail-fast (#753).** A loop that keeps failing with
  the same failure signature no longer burns the whole `max_restarts` budget:
  after 2 consecutive identical restarts the engine aborts with a typed
  `DeterministicRestartError` (`deterministic failure: <signature> repeated 2
  times`) and `OutcomeFail`, well under `max_restarts`. The signature is the
  failing node plus its normalized `FailureReason` (falling back to its
  `tool_stderr` / `tool_stdout` context updates); loops whose failure changes
  on each attempt — or success-driven progress loops such as milestone
  advances — keep the full budget. Signature state persists in the checkpoint
  (`restart_signatures`, `last_failure`) and resets with the per-target budget
  when an enclosing loop advances (#643).

### Changed

- **Unmatched freeform replies on labeled human gates no longer route by lexical target order (#721).** A freeform reply (including a zero-question interview fallback) that matches no edge label now takes an unconditional outgoing edge labeled `other` when one is declared; otherwise the gate fails with an error naming it. Both paths emit `conditional_fallthrough` (priority `other`) for `tracker diagnose`. Existing workflows that rely on arbitrary typed text at a labeled gate must add an `other`-labeled edge.

- **dippin-lang v0.83.0 → v0.84.0 (#745).** Catalog data only; the `pricing`
  API is unchanged. Mistral `mistral-large-4` (and its `mistral-large-4-0`
  alias) is about half price — input $1.36 → $0.70, output $4.18 → $2.10,
  cached input $0.14 → $0.07 per MTok (a launch discount that lapsed without
  the price reverting), so cost estimates for that model drop ~50%. Adds the
  Mistral-hosted `deepseek-v4-1-flash-1017` (preview maturity, so excluded from
  `ResolveAlias`; $0.30 input / $1.20 output / $0.007 cached input per MTok,
  1M context, 128K max output, tools + reasoning, text-only). No tracker
  catalog or fixture references either model, so cost assertions are unchanged.
  `PinnedDippinVersion` and the generated `models-table.html` bumped to match.

- **Without a terminal, human gates pause instead of reading stdin.** A
  script that piped answers into the console prompt now gets exit 4 at the
  first gate; pass `--gates console` for the old behaviour. A `--json` run
  also pauses, even at a terminal (it used to open the inline gate modal). `--auto-approve`,
  `--autopilot` and `--webhook-url` are unchanged.

### Fixed

- **The deterministic restart fail-fast abort preserves WIP and records the
  halt (#762).** `handleLoopRestart`'s `DeterministicRestartError` abort branch
  mirrored the legacy `max restarts` exit without `commitWIPBeforeRouting` or
  `recordHalt`, so the saved checkpoint had an empty `HaltedAt` with both loop
  nodes completed, and `tracker -r` skipped the failed routing node instead of
  re-entering it. The abort now preserves uncommitted work (hard-escalating an
  unrecoverable preserve failure, like `terminalFailureHalt`), records
  `HaltedAt` at the failed routing node, and keeps the same emitFailed /
  `OutcomeFail` / `*DeterministicRestartError` result.
- **`build_product` / superspec: a failed `go list` on the changed dirs no
  longer reads as "no buildable package" (#758 follow-up).** In
  `go_scope_targets`, the `go list -e ... $CHANGED_DIRS` call was piped into
  `grep . | sort -u || true`, so a FAILING `go list` (a broken module, an
  unreadable tree) produced empty output and was indistinguishable from a
  genuinely empty package set — the stack was SKIPPED (`GO_SKIP`) instead of
  falling back to `./...`. The call now captures its output in a temp file and
  checks its exit status separately, like the later `go list ./...` deps
  step: on failure it prints
  `--- go list <changed dirs> failed — cannot scope changed packages; testing ./... ---`
  and returns with `GO_TEST_TARGET=./...`; only a SUCCESSFUL empty
  result sets `GO_SKIP=1`. The go shim now honours `set_rc go list` for the
  package-scope query, and fixture V16 covers the fallback (exit 0, `./...`
  argv, no skip note). Superspec's parity copy re-synced.

- **`build_product` / superspec: a Go milestone with no changed `.go` files is
  no longer tested whole (#758).** The Go mirror of #726: in milestone mode
  `go_scope_targets` fell back to `go test ./...` when the milestone range had
  no changed `.go` files, so a milestone that touched only docs, config or
  another stack ran the whole module suite and could count the prior
  milestone's passing tests as its positive executed count — a test-less
  milestone greened on it. With a known milestone range an empty Go scope now
  SKIPS the stack (`GO_SKIP`: no `go test`, no manifest names), and so does a
  milestone whose changed `.go` files resolve to no package (`testdata/`, a
  single-file build-tag-excluded package, a nested module), including when
  every changed file sat in a dropped dir (no package in scope at all). The
  `./...` fallback applies only when the milestone range is unknown (no base —
  not a git repo), plus the existing bounded-scope failures (unreadable
  `go list`, more than `GO_SCOPE_MAX` packages). A milestone whose Go scope
  contains no package to test is then `NOT-YET-VERIFIABLE` (exit 3), not
  green (a changed package that already has tests still scopes to it).
  Fixture suite V16 (`lib/verify_test.sh`): a docs-only milestone and a
  non-package `.go` change both skip (no `go test`, prior suite out of the
  manifest, exit 3), a green control counts a changed package's own test, a
  non-git tree still falls back to `./...`; R3b (real `go`) pins a
  testdata-only change with a root package still skipping (no zero-arg
  `go list`); V2/V8 fixtures given a changed
  `.go` file so the Go stack still runs in scope, R3 updated (non-package
  change → skip), TestMilestone's Go fixture given a changed `.go` file.
  Superspec's parity copy re-synced.

- **Website builds on Hugo 0.166 (#638).** `site/hugo.toml` now sets
  `security.allowContent = ["^text/html$"]`, whitelisting the raw `.html`
  pages under `site/content/`. Hugo 0.162+ denies `text/html` content by
  default, so local `cd site && hugo server` failed while CI (pinned to Hugo
  0.161.1) still deployed. On Hugo 0.162+, the explicit allowlist denies
  `text/org`. Hugo 0.161.1 does not define `security.allowContent`, so the key
  has no effect there.
- **Subgraph events now carry the parent run's run id (#718).** A subgraph
  child engine inherited the parent's identity in its context (#657) but still
  minted a fresh `runState.runID`, so every event emitted from a node inside a
  subgraph carried a different `run_id` than the parent's nodes. Anything that
  groups or filters a run's events by `run_id` — the NDJSON log included —
  missed all subgraph events. The child engine now starts from the inherited
  run id (`initialRunID`), so its events, trace, and result correlate with the
  parent run.

- **`build_product` / superspec: an unchanged cargo member crate is no
  longer tested whole (#726).** Every `Cargo.toml` is its own stack, so in
  milestone mode an UNCHANGED member crate's stack found no changed `.rs` and
  fell back to `cargo test`, counting the prior milestone's passing suite as
  this milestone's positive executed count — a test-less milestone greened on
  it whenever Decompose declared no contract test (the #901 scoping hole).
  With a known milestone range an empty cargo scope now SKIPS the stack (no
  tests run, no names listed), and so does a root stack whose changed `.rs`
  resolve to no `[package]` crate; the whole-workspace fallback applies only
  when the milestone range is unknown (no base). A milestone whose cargo scope
  contains no crate to test is then `NOT-YET-VERIFIABLE` (exit 3), not green
  (a milestone that edits a crate which already has tests still scopes to
  `-p <crate>`). Fixture suite V15 (`lib/verify_test.sh`): an unchanged
  member crate printing real per-test lines stays out of the manifest while
  the changed test-less crate yields exit 3, a green control counts the
  changed crate's own test, and a non-git tree still falls back to the whole
  workspace; V14 updated (nothing changed / virtual-root change → skip).
  Superspec's parity copy re-synced.

- **`run.json` no longer counts a subgraph agent's tokens twice (#717).** An
  agent nested in a `subgraph` / `manager_loop` child reported the same work
  under two node ids: its call-level lines (`llm_finish`, `turn_metrics`)
  carried the subgraph's id (`"Task02"`) while its `decision_outcome` rollup
  carried the scoped child id (`"Task02/Implement"`). `pipeline/runusage.go`
  keys per-node usage by node id and takes each node's most direct tier, so it
  counted the call tier under one id and the rollup tier under the other —
  `.totals` came out at exactly twice the `cost_updated` snapshot the budget
  guard checks. Root cause: `agent.NodeScopedHandler` overwrote `Event.NodeID`,
  while its pipeline-side twin `NodeScopedPipelineHandler` prefixes. The agent
  stamp now composes the same way (`"<scope>/<existing>"`), so one node has one
  id across every stream and the subgraph container no longer double-books its
  children's spend. Logs written before this fix still carry both ids, so a run
  assembled from one keeps its inflated `.totals` — the figure is recorded at
  emission time, not recomputed from the agent's identity.

## [0.82.0] - 2026-10-27

### Added

- **`paused_gate` terminal status and `gate_paused` event.** The resumable
  terminal a run ends in when it waits at a human gate in pause mode, with the
  waiting gate in its checkpoint (the pause-mode interviewer and the answering
  side land with the rest of #732). `pipeline.TerminalStatus.IsPaused()` covers it and
  `paused_billing`; audit/list put both in the `paused` status class, and
  `RunManager` reports both as `RunPaused`.

### Changed

- **dippin-lang v0.80.0 → v0.83.0 (#737, #741).** Catalog data only; the
  `pricing` API is unchanged. v0.81.0 adds Moonshot `kimi-k3.1-pro` /
  `kimi-k3.1-pro-highspeed`, marks `glm-5v-turbo` a known model (unpriced at $0,
  like `glm-5-turbo`), flags MiniMax M2.5 / M2.7 (and highspeed) `PriceUnlisted`
  (closed to new users, retire 2026-11-18 — migrate to `MiniMax-M3` /
  `MiniMax-M3.1-Flash`), and corrects `qwen3.7-max-preview` cache reads to 1×.
  v0.82.0–v0.83.0 marks OpenAI `gpt-4.1-nano` / `o3-mini` / `o4-mini`
  `Deprecated` (retired on the first-party API, still billable via
  Bedrock/Vertex passthrough — `tracker doctor` warns on a pinned one unless a
  gateway is configured) and prices the new `gpt-6.1-terra`. No tracker catalog
  or fixture references any of these, so cost assertions are unchanged.
  `PinnedDippinVersion` bumped to match.

### Fixed

- **A checkpoint-restored safe key can no longer inject into a tool command on
  resume (#714).** The tool_command safe-key allowlist (`outcome`,
  `preferred_label`, `human_response`, `interview_answers`, `branch_id`) trusts
  those values because a human or the engine sets them *during a run* — but on
  resume they come from the checkpoint file, so a tampered checkpoint (the
  confused-deputy case: a `writable_paths`-jailed agent plants it, an unjailed
  tool node runs it) could steer a later `sh -c`. Resume now marks the
  checkpoint's safe keys shell-untrusted (`PipelineContext.MarkShellUntrusted`,
  inherited by parallel-branch, subgraph, and `manager_loop` child contexts); a
  tool node's `${ctx.<key>}` fails closed until a live node re-derives the value
  (a same-value write-back, e.g. a subgraph echoing an inherited value, does not
  launder the mark). Prompt expansion and edge routing are unchanged, a live write clears the
  mark, and a fresh run marks nothing — so no shipped pipeline changes behavior
  (none interpolate these keys into a tool command). Closes the residual the
  #708/#713 fix left open.
- **Gemini "prepayment credits are depleted" (429 RESOURCE_EXHAUSTED) now
  pauses as billing exhaustion instead of retrying (#722).** The message
  matched none of the exhaustion phrases and `RESOURCE_EXHAUSTED` is itself a
  rate-limit marker, so a depleted-credit 429 was retried as a per-minute
  throttle and (in build_product) escalated to a milestone rejection rather
  than the resumable `OutcomePausedBilling` pause. "credits are depleted" is
  now an exhaustion phrase, covering both the HTTP-429 and SSE-stream paths; a
  genuine per-minute Gemini 429 still retries.
- **A billing pause inside a subgraph or `manager_loop` child pauses the
  parent run.** It used to surface as a fatal handler error, so the run
  could not be resumed. The parent now halts at the subgraph node in
  `paused_billing` and `tracker -r` re-runs it. `Engine.Run` returns the
  `*pipeline.PauseError` itself (it unwraps to the provider error).
- **A resumed run's status comes from its latest segment.** `tracker audit`
  / `ListRuns` read the first halt in the whole log, so a run that paused and
  was later resumed to completion still showed as paused.
- **A paused node or parallel branch no longer emits `stage_failed`,** and
  its trace entry status is `paused` (was `error`). The paused terminal
  event is its only end-of-run signal.

## [0.81.0] - 2026-10-20

### Added

- **`TRACKER_CLAUDE_BIN` names the `claude` binary (#719).** An absolute
  path that overrides the PATH lookup for every claude-code use
  (`--backend claude-code`, `backend: claude-code` / `auto` nodes, the
  claude-code autopilot, `tracker doctor`), so a stale `claude` earlier on
  PATH no longer wins. A wrong value fails with its path and never falls
  back to PATH; under `backend: auto` the node refuses to start rather than
  move to an API key. Shell-only: a project `.env` can't set it.
- **Every run says which `claude` ran.** An explicitly chosen claude-code
  backend announces `backend: claude-code (claude 2.1.303 at …)` once per
  run (as `backend: auto` already did), every fatal claude-code error ends
  with `(claude <version> at <path>)`, and `tracker doctor` shows the path
  and source and warns when several `claude` binaries are on PATH, listing
  each with its version.
- **`explain` built-in — a read-only first win.** `tracker explain --param
  question="what does this repo do?"` answers one question about the repo on
  your Claude subscription (or an API key) with read-only tools, saves the
  answer to `.tracker/runs/<id>/explain.md`, and points at `quickfix`.
  Without `--param` it asks the question first. Nothing tracked is changed.
  `tracker workflows` lists the starters first, tagged `★ start here`
  (`WorkflowInfo.StartHere`).
- **`quickfix` built-in — one small change on its own branch.** `tracker
  quickfix --param change="<one sentence>"` makes the change in a separate
  git worktree on `tracker/quickfix/<run-id>` (Tracker never changes your
  checkout, branch or uncommitted work; the agent is told to stay in the
  worktree, and the review gate warns if anything outside it changed —
  a claude-code agent is not sandboxed), runs the project's tests, and shows
  the diff with **approve** (commit to that branch; nothing is merged or
  pushed), **revise** (up to 3 times; typed feedback counts as revise) or
  **reject** (remove the worktree and branch). `--auto-approve` and a
  timed-out webhook reject. Staging never trusts the worktree's index:
  Commit resets it first, so a new `.env`, private key or binary is excluded
  even if the agent ran `git add`. The branch, base SHA and worktree are
  recorded in `<run dir>/quickfix.json`.
- **A workflow can leave the user a short end-of-run message.** Text a tool
  node writes to `$TRACKER_RUN_DIR/notice.txt` is printed after the run
  summary, in the TUI and console alike (bounded to 4 KiB, control
  characters stripped). `explain` and `quickfix` use it for their next
  steps.
- **`backend: auto` on agent nodes.** The node runs on your Claude
  subscription when the `claude` CLI is installed (outside the working
  directory, answering `claude --version` within 10s), otherwise on a
  configured API key, resolved once per run and shared by parallel branches
  and subgraph children. The choice is announced
  (`backend: auto → claude-code (claude 2.1.301 at …; no API key needed)`),
  recorded in the checkpoint and `run.json` (`backend_resolved`), and reused
  on resume; a resumed run whose recorded backend is gone refuses instead of
  switching. An explicit `--backend` wins over `auto`. With neither backend
  available the node fails routably (refuse-to-start) with setup steps.
  `--backend auto` / `Config.Backend: "auto"` are rejected: it is a node
  value.
- **A run whose agent nodes never need the native backend starts without an
  API key.** If every agent node (subgraphs included) is `auto`,
  `claude-code` or `acp`, "no providers configured" no longer stops engine
  construction; any other client error still does.
- **`tool_access: read_only`.** Native: exactly `read`, `grep_search` and
  `glob`, which refuse symlinks out of the workdir and secret-looking files
  (`.env`, `.env.*` except example/sample, `id_rsa*`, `*.p12`, private-key
  `.pem`/`.key`). Claude Code: `--tools Read,Glob,Grep`,
  `--permission-mode dontAsk`, `--strict-mcp-config` and
  `--setting-sources user` (needs a Claude Code with `--tools`; tested with
  2.1.301). ACP: refused before start. Refusals don't fail the node (#676).
- **`EventBackendResolved`** in the activity log, `--json`
  (`backend_resolved`, `backend_reason`, `claude_path`, `claude_version`,
  `backend_from_record`), the TUI, the console and `tracker diagnose`.

### Changed

- **dippin-lang v0.78.0 → v0.80.0 (#698).** Pricing and catalog data only;
  the `pricing` API is unchanged. Models that used to cost $0 in the budget
  guard and `--max-cost` now carry real prices (OpenAI `chat-latest`, the
  zai GLM-4.x vision models, Cohere `c4ai-aya-expanse-32b`, `qwen3.7-plus`,
  `MiniMax-M3.1-Flash`, and MiniMax cache reads), documented xAI / Mistral /
  OpenAI aliases resolve, `gpt-5.2-codex` and `grok-code-fast-1` are
  deprecated (DIP161), and several OpenAI context windows are corrected
  (GPT-5 family to 400K, `gpt-5.6-*` to 1.05M). `glm-5-turbo` and
  `command-a-03-2025` are now unpriced, so they cost $0 under `--max-cost`.
  The site's models table is regenerated.
- **A claude-code-only run's cost reads `~$X.XX usage (included in your
  Claude plan)`** in the run summary; Claude Code reports a notional cost on
  a subscription.
- **Bare `tracker doctor` with Claude Code and no API key warns instead of
  failing.** The starters and every `backend: auto` / `claude-code` workflow
  run without a key; the warning says which need one.
- **`tool_access: read_only` no longer prints dippin's DIP139 warning** on
  load or in `tracker doctor`. dippin (through v0.80) doesn't know the value yet (dippin-lang#54)
  and says it "falls back to no-tools", which is not what tracker does;
  every other DIP139 still prints.
- **build_product's two commit nodes share one set of staging rules.**
  `CommitIfDirty` and `FinalCommit` source `lib/stage.sh`
  (`stage_build_excludes` / `stage_git`) instead of carrying byte-identical
  copies of the secret, private-key and compiled-binary excludes
  (#395/#646); `build_product_with_superspec` carries a parity-pinned copy.
  Behavior is unchanged.
- **A missing `dippin` binary is a `tracker doctor` warning, not an error.**
  Running a pipeline never needs it; linting and authoring do.
- **The `claude --version` probe is bounded**: 10s for `backend: auto` (which
  falls back, and names a `claude` that timed out or whose `--version`
  failed), 60s for an explicit claude-code backend; it used to wait
  indefinitely.

### Fixed

- **A relative per-node `working_dir` resolves under the run's workdir**, as
  tool nodes do, instead of the tracker process's cwd: `tracker -w <repo>`
  started from another directory reached the wrong directory.
- **`tracker doctor` no longer fails the provider-key check for a pipeline
  that runs on Claude Code (#716).** It works out which backends the
  pipeline's agent nodes need (including `--backend` and subgraph children):
  when none needs the native backend the check passes, `claude` is required
  whenever a node needs it, and `doctor --backend claude-code` with no
  pipeline passes too.

## [0.80.1] - 2026-10-17

### Fixed

- **Resume refuses a checkpoint whose run ID isn't one path element
  (#708).** Resume took the checkpoint's `RunID` as is, and every artifact
  path joins it under the artifact base. Since v0.80.0 the engine also
  creates `<artifactDir>/<RunID>` before the first node runs (#686), so a
  checkpoint carrying `RunID: "../x"` made it create directories, and later
  write files, outside the base. Resume reads the secure checkpoint first,
  but it falls back to the artifact-dir copy that tool nodes can write, and
  an explicit `--checkpoint` path is used as given. Resume now runs
  `validateRunID` on the checkpoint's ID and fails before any node runs or
  any directory is created. Resume compaction also skips a completed-node ID
  that isn't one path element, where it used to read a `response.md` through
  it. `validateRunID`'s messages drop their "secure activity log path"
  prefix; each secure path builder now adds its own.
- **A stream that ends before its finish event is an error, not a reply
  (#701).** Every native agent turn streams through the traced completion
  path. When a provider's stream closed before its finish event (a dropped
  connection, say), that path returned the partial reply as a success, and
  it did the same with a cancelled request's partial reply. A stream with no
  finish event is now a retryable `StreamError` wrapping
  `llm.ErrStreamTruncated`, so the retry middleware tries again, and a
  cancelled request returns the context's error. On a stream error the path
  now cancels the request and drains the stream, so the adapter's goroutine
  can't block on a full channel. ChatGPT mode's `Complete` path gets the
  same truncation check. Two finished replies that sent no finish event now
  send one: openai's `response.incomplete` (a reply cut short by
  `max_output_tokens` or a content filter) finishes with reason `length` or
  its incomplete reason, where it used to finish with no reason, and
  openai-compat emits a finish at `[DONE]` when the server sent no
  `finish_reason`.
- **A failed save or a brief auth-server failure no longer ends a ChatGPT
  sign-in early (#700).** A ChatGPT refresh token works once, and the server
  spends the old one as soon as it answers. When saving the refreshed sign-in
  failed (a full disk, say), tracker returned the error and kept the old
  tokens, so the next refresh sent the spent token, got
  `refresh_token_reused`, and the user had to run `tracker setup` again. The
  rotated tokens now stay in memory as the working sign-in, every call
  retries the save, and one warning says what to do if tracker exits before a
  save works. When the early refresh, five minutes before the access token
  expires, failed for a passing reason, the call failed although the token
  still worked; it now keeps the current token, warns, and tries again after
  30 seconds, never past the expiry. A permanent refresh failure still ends
  the sign-in.
- **Failover usage lands under the provider that served it (#702).** A
  session took its provider label from its configured provider, so when a
  billing failover lane (#486) served some turns, the trace rollup and the
  CLI summary's per-provider rows filed those tokens under the primary's
  label: paid Anthropic tokens could land in the $0 `openai-subscription`
  row, or the other way round. Totals and budgets were already right. A
  session now files each response's usage under the label it came back with
  (`agent.SessionResult.UsageByProvider`, `pipeline.SessionStats.ProviderUsage`),
  and the split survives a resume. A session one provider served keeps its
  old stats shape.
- **A parallel node's codergen branches count under their own provider
  (#711).** The parallel handler summed its branches' stats but dropped
  their provider, so the trace rollup and the CLI summary filed every branch
  under `unknown`, counted as one session. The parallel node's stats now
  carry `SessionCount` (one per branch session) and the branches' provider,
  or a `ProviderUsage` split when they differ, and they now sum the
  branches' reasoning, cache-read and cache-write tokens, which the merge
  used to drop. The `parallel_fanin`
  conformance golden trace changes accordingly: the `Fork` stats gain
  `provider` and `session_count`, and its usage moves from `unknown`
  (1 session) to `stub` (2 sessions). Downstream ports that pin the golden
  snapshots need the new file.

### Tooling & verification

- Permission tests skip only where file mode bits aren't enforced (#707).
  `internal/testutil.SkipUnlessPermissionsEnforced` runs one cached probe
  per test binary, writing a file inside a 0500 directory, so a non-root
  process with `CAP_DAC_OVERRIDE` skips them too; the old `os.Geteuid() == 0`
  checks missed it. A probe that can't run fails the test instead of
  guessing.

## [0.80.0] - 2026-10-16

### Added

- **`openai` nodes can run on a signed-in ChatGPT subscription instead of an
  API key.** `tracker setup` → OpenAI → Auth gains a `ChatGPT subscription`
  choice next to `API key`, signing in with Codex's OAuth device-code flow
  (a code shown on screen, approved on a phone) and writing
  `TRACKER_OPENAI_AUTH=chatgpt` to the config-tier `.env`
  (`~/.config/tracker/.env`; a project `.env` can't set it, #659). From then
  on every `provider: openai` node goes to ChatGPT's Codex backend
  (`chatgpt.com/backend-api/codex/responses`) as `originator: tracker`,
  identifying itself honestly instead of impersonating the Codex CLI — this
  is for your own ChatGPT account on your own machine, not for serving other
  people, such as a shared trackerbot or a hosted runner signed in to one
  account; `trackerbot` refuses to start with `TRACKER_OPENAI_AUTH=chatgpt`.
  `OPENAI_BASE_URL` and the gateway settings
  (`TRACKER_GATEWAY_URL` / `--gateway-url` / `--gateway-kind`) stop applying
  to openai while this mode is on. Usage bills to the plan and is labeled
  `openai-subscription` at $0 everywhere tracker adds up cost; hitting the
  plan's usage limit pauses the run in the resumable `paused_billing` state
  (`tracker -r` resumes it once the limit resets) instead of failing the
  run. `tracker doctor` reports the sign-in and its plan type and proves the
  refresh still works; `tracker version` lists `openai (ChatGPT
  subscription)`.

  - A dollar ceiling can't see these calls: `--max-cost`, `Config.Budget`, a
    `.dip` `defaults: max_cost_cents`, and any node's `params: max_cost_usd`
    (e.g. `build_product`'s `ReviewCodex` cap of $4.00) never count them, so
    a runaway node keeps spending plan usage until the usage-limit pause,
    not a budget halt. A run with a dollar ceiling and an `openai` node now
    prints one warning at start; `tracker estimate` prices those nodes at $0
    with a matching note.
  - The Codex backend's request has no max output tokens, temperature,
    top_p or stop sequences, so ChatGPT mode drops all four from every
    openai request: those settings do nothing in this mode.
  - Autopilot's openai default model, `gpt-4.1-mini`, isn't served under a
    ChatGPT plan — a live run returned HTTP 400 for it. Autopilot runs on the
    LLM client's default provider (anthropic, then openai, then gemini, then
    openai-compat, over whichever are configured), so with ChatGPT mode on
    and no `ANTHROPIC_API_KEY` it lands on that model. Pass
    `--autopilot-model <a model your plan serves>` (below), or configure an
    Anthropic key so autopilot defaults to Anthropic's autopilot model.

  `RunEstimate` gains a `SubscriptionNodes` field (additive API-surface
  change — `testdata/api_surface.golden` updated per
  `docs/api-stability.md`).
- **`--autopilot-model <model>` picks the model `--autopilot` uses for gate
  decisions** (#699). Empty keeps the default provider's autopilot model;
  `--autopilot-model` without `--autopilot` is a parse error. Library callers
  set `Config.AutopilotModel` (additive API-surface change —
  `testdata/api_surface.golden` updated). The claude-code autopilot ignores
  it.

### Fixed

- **Resume honors `--artifact-dir`** (#696). A run started with
  `--artifact-dir D` keeps its run dir in `D/<runID>/`, but
  `tracker -r <id> --artifact-dir D` looked only in
  `<workdir>/.tracker/runs` and failed with `cannot read runs directory`.
  The CLI now resolves the run in the artifact dir, as does the library's
  `Config.ResumeRunID` with `Config.ArtifactDir` (which before managed only a
  full run ID, never a prefix). New `tracker.ResolveCheckpointIn(runsDir,
  runID)` is the one resolver for both; `ResolveCheckpoint(workDir, runID)`
  wraps it for the default dir. When the runs dir is missing or lacks the
  run, the error now says to resume with the run's `--artifact-dir` and
  `-w`, and the resume command printed after a failed run now includes both (absolute,
  shell-quoted). `tracker -r` and `ResolveCheckpointIn` fail when the run
  is not in the artifact dir, even for a full run ID with a secure
  checkpoint: the checkpoint records neither the workdir nor the artifact
  dir, so resuming from another dir would write the run's artifacts there
  and split the run. `ResolveCheckpoint` and `Config.ResumeRunID` keep
  their full-ID secure fallback (a cleaned snapshot dir) but now warn which
  runs dir the resumed run writes to.
- **CLI resume reads the authoritative secure checkpoint** (#696, #559
  drift). `tracker -r` had its own resolver that #559 never updated, so it
  read and advanced the tool-reachable workdir snapshot instead of the
  secure copy, letting a tool node rewrite resume routing and leaving the
  secure copy stale. Upgrading from a version whose CLI resumes advanced only
  the snapshot: the next resume starts from the older secure copy and re-runs
  the nodes after it, and prints a warning naming both copies. It does not
  switch to the newer snapshot, since that copy is the one a tool node can
  tamper with. The comparison reads the snapshot bounded and non-blocking
  (`pipeline.LoadCheckpointBounded`: no symlink, regular files only, 64 MiB
  cap), so a FIFO or huge file a tool plants there can't hang the resume.
- **The artifact-dir checkpoint snapshot stays current on resume** (#696).
  A library resume (`Config.ResumeRunID` / `ResolveCheckpoint`) pinned the
  secure checkpoint and never rewrote `<artifactDir>/<runID>/checkpoint.json`,
  so `tracker diagnose`, `audit`, the run manifest and most-recent-run lookup
  saw the pre-halt state. `tracker -r`, which now also reads the secure copy,
  keeps the snapshot current the same way. The docs now also give the activity-log
  snapshot's real location (`<artifactDir>/<runID>/activity.jsonl`, written
  when the run ends) and how to watch a run live; the nonexistent
  `tracker run --follow` is gone from `docs/architecture/artifacts.md`.
- **A stream error with an unrecognized code is retried (#684).** A gateway
  ended a streamed completion with an error chunk whose code Tracker didn't
  know (`openai-compat: scheduler admission timeout`), and the agent node
  failed at once: `llm.ErrorFromOpenAICode` mapped every empty or unknown
  code to the non-retryable `InvalidRequestError`. The server had taken the
  request, so such a code is now a retryable `ServerError` and the retry
  middleware tries again. A message that reports credit or quota exhaustion
  maps to `QuotaExceededError`, so the run still pauses (#487) instead of
  retrying against an empty balance. The request-side and policy codes
  OpenAI's Responses API documents (`invalid_prompt`, the image codes,
  `bio_policy`, `misalignment_policy_violation`) still fail at once. The
  error text now names the code and type the server sent.
- **The native OpenAI adapter reads stream errors where OpenAI's spec puts
  them (#684).** An `error` event carries `code` and `message` at the top
  level, and a `response.failed` event carries them under `response.error`.
  The adapter read neither, so such an event surfaced as `unknown API error`
  with no code and no retry. A nested `error` object and
  `response.status_details.error` are still read.
- **A stream error whose code is a number is no longer lost (#684).** The
  compat adapter failed to decode an error chunk whose `code` was a JSON
  number, so the chunk read as an empty normal chunk: the gateway's message
  vanished, and a stream that then sent `[DONE]` ended as a success. Both
  adapters now decode the code as `llm.StreamErrorCode`, which takes a string
  or a number and reads any other value as no code.
- **A stream error is classified by its HTTP-status code and its type before
  it is retried (#684).** A gateway that reuses the HTTP status as the code
  (`"401"` from LiteLLM, the number `400` from vLLM, `402` from OpenRouter)
  gets the same class as over HTTP: an auth, not-found or bad-request error
  fails at once, a 402 pauses as billing, and a 429 is a retryable rate
  limit. A server that sends `code: null` is classified by `type`
  (`invalid_request_error`, `authentication_error`, ...), so an invalid key
  is not retried as a server error. HTTP 402 now maps to
  `QuotaExceededError` on the HTTP path too, and so do OpenAI's
  `billing_hard_limit_reached` code and a `billing_error` type in an
  `openai` / `openai-compat` stream; a `request_too_large` type fails at
  once as a `ContextLengthError`.
- **A stream error that would be retried still pauses on exhaustion text
  (#487, #684).** Whatever its code or type (a `"429"` or `500` code, a
  `rate_limit_error` type, or none), a retryable stream error whose text
  reports credit or quota exhaustion is a `QuotaExceededError`, so the run
  stops in the resumable billing pause instead of retrying an empty balance;
  one whose text is a subscription usage limit fails at once, so codergen
  pauses on it instead of after three middleware retries. Exhaustion text is
  `insufficient_quota`, "insufficient quota", "credit balance", "too low to
  access", "billing hard limit", or OpenAI's "exceeded your current quota"
  without a rate-limit marker. Gemini sends that same OpenAI wording for its
  per-minute limit, with a link to its rate-limits page and a
  `RESOURCE_EXHAUSTED` status, so the wording is ambiguous: with "rate-limit",
  "rate limit", "per minute", "retry in" or `RESOURCE_EXHAUSTED` in the text
  it stays a retryable rate limit. HTTP 429 uses the same test, so a bare
  OpenAI exhausted-quota message on an HTTP 429 now pauses too. A known code
  that would be retried (`rate_limit_exceeded`, `server_error`,
  `internal_error`) yields to its text the same way, so a gateway that
  relabels an upstream exhaustion as a rate limit still pauses. A stream
  error with no code, status or type Tracker knows has no rate-limit evidence
  to weigh against its text, so any billing signal without a rate-limit
  marker pauses it, a bare "Quota exceeded" included, as before this release.
  With a `"429"` code or a rate-limit type, a bare "Quota exceeded" stays a
  retryable rate limit (Gemini uses it for per-minute limits).
- **The native Anthropic adapter pauses on an in-stream `billing_error`.** It
  mapped the type to the default 500, a retryable `ServerError` that the
  retry middleware re-sent and that then hard-failed the node. It now maps to
  402, a `QuotaExceededError`, so the run stops in the resumable billing
  pause (#487).
- **The compat adapter no longer drops an error chunk it can't decode.** An
  `error` value that is a bare string (`{"error":"Internal server error"}`),
  has a non-string message, or is an object with only other fields
  (`{"detail":...}`, `{"status":"INTERNAL"}`) read as an empty normal chunk,
  so the stream ended as a success. It now surfaces as a retryable error
  naming the raw value. A chunk that mentions `error` but is not a JSON
  object (an array-wrapped Google-style error, a truncated chunk) is
  classified the same way, with the raw payload as the message and the code
  and type read from an array's first element, instead of a bare parse error
  that failed the node on the first try. A placeholder `error` value on a
  normal chunk is still no error: `{}`, `""`, `false`, `0`, `[]`, or an
  object whose fields are all null or empty (`{"message":null,"code":null}`),
  which some servers send on every successful chunk. A `status` field
  (`{"status":401,"detail":"Unauthorized"}`) stands in for a missing code, so
  an auth error fails at once instead of being retried.
- **ChatGPT-mode plan codes and OpenAI's `billing_not_active` are not retried
  in a stream (#684).** An in-stream `usage_not_included` is an
  `AccessDeniedError` and `usage_limit_reached` a `UsageLimitError` that
  pauses the run, as the Codex backend's HTTP 429 already did;
  `billing_not_active` pauses as billing (#487). A stream error whose text is
  a usage limit is now a `UsageLimitError` rather than an
  `InvalidRequestError`; both fail without a retry.
- **The native OpenAI adapter classifies an error event it can't decode.** A
  payload the strict decode rejects (a string `error`, an object `message`)
  was a bare error the retry middleware never retried. It is now classified
  like any other stream error, by whatever code and type decoded, with the raw
  payload as its message. A top-level code no longer hides the message and
  type in a nested `error` object: the adapter merges the first non-empty
  message, code and type across the shapes it reads, in this order: the top
  level, `response.error`, a nested `error` object,
  `response.status_details.error`.
- **`TRACKER_RUN_DIR` exists before the first node runs (#686).** The engine
  worked out the per-run artifact dir at run start but never created it; the
  dir only appeared as a side effect of writes made after a node finished
  (the checkpoint snapshot, `status.json`). A workflow whose start node is a
  tool node (`start: First`) got a `TRACKER_RUN_DIR` that did not exist yet,
  so `printf x > "$TRACKER_RUN_DIR/state"` failed. A passthrough start node
  hid this. The engine now creates the dir (mode `0700`; an existing dir is
  left as it is) during run setup, before the first node, on fresh runs, on
  resumes (including with an explicit `WithCheckpointPath`, which writes no
  snapshot) and in subgraph children that inherit the parent's dir. A dir
  that cannot be created now fails the run; see Changed below.
- **A resume between a parallel node and its fan-in no longer fails at the
  fan-in (#697).** When a run stopped after the parallel node finished but
  before the fan-in ran (a wall-time, cost or token budget halt, Ctrl-C, a
  kill), `tracker -r` under a `summary:high` or lower node `fidelity` or
  graph `default_fidelity` failed at the fan-in with `failed to unmarshal
  parallel.results: unexpected end of JSON input`. The halt checkpoint was
  correct; resume compaction, which rewrites the run context at one
  fidelity level below the entry node's, blanked `parallel.results`, and
  the failed resume then saved the blanked value over it. Resume compaction
  now always keeps `parallel.results` and its `node.<id>.parallel.results`
  copy, so the resume enters the fan-in with the finished branch results.
  A checkpoint that a resume under an earlier build already blanked can't
  be repaired, since the branch results are gone: recover with
  `tracker -r <run-id> --from <ParallelNode> <pipeline>`, which re-runs
  the branches (the run ID must follow `-r` directly). The fan-in now
  reports an empty `parallel.results` as lost branch results and names
  that recovery, instead of the bare JSON error.
- **Resumed runs keep declared inputs and graph attributes (#697).** The
  same resume compaction set `inputs.*` and every `graph.*` key except
  `graph.goal` to `""` under `summary:high` or lower fidelity, so after
  `tracker -r` a `${inputs.x}` or a graph `$var` silently expanded to an
  empty string and the run still reported success. Both namespaces now
  survive resume with their values; a graph attribute removed from the
  `.dip` since the run started is not brought back from the checkpoint.

### Changed

- **A run whose artifact dir cannot be created now fails at start (#686).**
  Previously an uncreatable artifact dir (for example the artifact base is a
  file or is not writable) failed the first agent or tool node only after
  that node had already run, because its stage-artifact or `status.json`
  write failed. The checkpoint snapshot ignored the error, so only a
  pipeline with no agent or tool nodes (human, conditional and passthrough
  nodes only) completed with `success`. Now `Run` returns a
  `create run artifact dir` error before `pipeline_started` and before any
  node runs, for every pipeline that has an artifact dir. Those agent- and
  tool-free pipelines, which used to succeed with an unwritable
  `.tracker/runs`, now fail; make the artifact base writable.

### Tooling & verification

- **`build_product`'s `dippin test` scenarios pass again, and a gate keeps
  them passing.** All 23 scenarios in `examples/build_product.test.json` had
  failed since the pipeline gained `Setup` / `EnsureEnv` / `SpecLint` ahead
  of `ReadSpec`: no scenario set the `env-ready` marker, so every simulated
  run aborted at `EnsureEnv`. Nothing ran the suites, so nobody noticed. The
  file now has 52 scenarios against the current routing, covering 95 of the
  96 edges (a parallel node's failure edge can't be simulated), including
  the gates the old file predates: the spec-forge loop, `EnsureEnv`, the
  operator decision, `verified_green`, the verify-fail and review-fix
  budgets, `CheckMilestoneOutputs`, and both post-build escalation gates.
  `scripts/dippin/gate.sh test` runs `dippin test` on every example with a
  `.test.json` and fails closed (no summary, zero tests, or any failure);
  `make dippin-test` runs it, and so do `make ci`, CI and the pre-commit
  hook.
- The pre-commit hook runs `goimports` through `go run
  golang.org/x/tools/cmd/goimports@v0.49.0`, so a machine without a
  `goimports` binary can run the hooks, and every file now passes the
  end-of-file, trailing-whitespace and goimports hooks (no behavior change).

## [0.79.0] - 2026-10-15

### Security

- **The credential filter checks values, not just names** (#679). The filter
  that cleans the environment of tool nodes, the native bash tool, verify
  commands, ACP terminal commands and git subprocesses (`exec.CommandEnv`)
  matched only names containing `_API_KEY`, `_SECRET`, `_TOKEN` or
  `_PASSWORD`, so `DOCKER_AUTH_CONFIG` and `DATABASE_URL=postgres://app:pw@db`
  reached model-run commands. It now also strips `DOCKER_AUTH_CONFIG` and,
  under any name, a value that is a URL with a password, an `http(s)` URL
  with any userinfo (a token used as the username), or a Docker `auths` JSON
  blob. Proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`,
  `FTP_PROXY`, `NO_PROXY`) skip the value check, as in Claude Code's own
  scrub, so commands behind an authenticated proxy keep network access.
  **Behavior change:** a tool command that relied on such a variable, such as
  a setup hook installing from an authenticated `PIP_INDEX_URL`, now needs
  `TRACKER_PASS_ENV=1`.

### Changed

- **dippin-lang v0.76.0 → v0.78.0** (#691). Cost estimates, the budget guard
  and `--max-cost` now price models that used to cost $0: the Claude 5.5
  family (`claude-opus-5-5` $4/$20, `claude-sonnet-5-5` $2/$10,
  `claude-haiku-5-5` $0.10/$0.50; `opus@latest` / `sonnet@latest` /
  `haiku@latest` resolve to them), the GPT-6 models, `gemini-4-argon`,
  `grok-4.7`, `muse-wonder-1.0` and the Qwen 3.6–3.8 line. Existing estimates
  move too:
  - `claude-sonnet-5` drops from $3/$15 to $2/$10;
  - Mistral and Cohere prices are updated;
  - cache reads are corrected: Opus/Sonnet 5.5, `gpt-6.1-sol` and
    `gemini-4-argon` at 0.05×, `o3` / `o4-mini` at 0.25× (they used tracker's
    0.1× default), `o3-mini` at 0.5×, and every OpenAI `-pro` model at 1×
    (0.1× understated cache-heavy pro runs by 10×).

  `gemini-3.5-flash`, `gemini-3.7-flash`, `grok-4-1-fast-*`, `MiniMax-M2` /
  `M2.1` and `magistral-medium` are now marked deprecated, so `tracker doctor`
  warns when a pipeline pins one; they stay priced for Bedrock/Vertex
  passthrough. Known gap (dippin-lang#329): the catalog holds one price per
  model, so long-prompt tiers bill higher than estimated (Haiku 5.5 above
  100K tokens, GPT-6 above 272K, `qwen3.7-flash` above 32K, xAI above 200K);
  keep that in mind for `--max-cost` on long-context runs. `dippin
  simulate` / `test` now route human gates by tracker's own rules.

### Fixed

- **A claude-code node fails when Claude Code refuses its tool calls** (#676).
  Under `bypassPermissions`, Tracker's default for claude-code nodes, Claude
  Code still refuses some calls: a `deny` or `ask` rule in its settings,
  `permissions.blockReadsOutsideWorkingDirectories`, or
  `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`. `claude` then exits 0 with a
  `success` result, and the node used to report success with a reply asking
  for approval nobody could give. Tracker now reads the result's
  `permission_denials`. On a node left on the default (no `tool_access`,
  `disallowed_tools` or other `permission_mode`; `allowed_tools` only
  pre-approves calls, so it doesn't count) a refusal
  fails the node: routable with `when ctx.outcome = fail`, not retried, with
  each refused call named in the failure reason. A node that narrowed its own
  tools asked for those refusals, so it keeps its outcome and only gets a
  stderr warning.
- **claude-code tool results reach the TUI and transcript** (#676). Claude
  Code nests a tool result under `message.content`, but Tracker read a
  top-level `content` field, so every claude-code tool output and tool error
  was dropped.

### Tooling & verification

- **`make test-scripts` runs the suites through the Go harness** (#675). It
  ran each suite with bash in the developer's real environment, so a global
  `core.hooksPath` hid the `pre-commit` hooks the suites install and 16
  checks failed, while `go test ./pipeline -run TestExampleScripts` passed on
  the same tree. The target now runs `TestExampleScripts`, which gives every
  suite a throwaway `HOME` and no global git config or `GIT_*` state, so the
  two can't disagree. `make test-scripts SUITE=FinalCommit_test.sh` runs one
  suite by file name.
- **Every subgraph in `examples/subgraphs/` now gets an A from
  `dippin doctor`.** Eight were below A. The fixes don't change what the
  workflows do. Each one gets an `on_failure: AbortRun` route to a new tool
  that exits 1, so a node that fails with no route of its own still ends
  the subgraph `fail`, and `Start` gets an explicit `fail` edge to
  `AbortRun`. Files with restart loops now spell out the engine's default
  `max_restarts: 5`. Nodes with `retry_target` now spell out the default
  `max_retries`. Fan-out and fan-in edges that repeated the inline
  `parallel` / `fan_in` lists are gone; the adapter already adds them. An
  unused `weight: 2` on conditional edges is gone too. Grades:
  `adaptive-ralph-stream` B 85 → A 100, `brainstorm-auto` B 85 → A 100,
  `brainstorm-human` B 85 → A 100, `interview-loop` B 85 → A 100,
  `design-review-parallel` F 5 → A 100, `final-review-consensus` F 0 → A 100,
  `implementation-cookoff` F 50 → A 100, `scenario-extraction` F 55 → A 100.

## [0.78.2] - 2026-10-12

### Security

- **The claude-code backend strips each provider key's base URL with it
  (#677).** `buildEnv` removed the five provider keys but passed
  `ANTHROPIC_BASE_URL` through, and `claude` honors it. A base URL Tracker
  loaded for the native backend (say from `~/.config/tracker/.env`) sent
  `claude`'s subscription login to that gateway, which answered
  `401 Unauthorized` minutes into the node. `ANTHROPIC_BASE_URL`,
  `OPENAI_BASE_URL`, `OPENAI_COMPAT_BASE_URL`, `GEMINI_BASE_URL` and
  `GOOGLE_BASE_URL` are now stripped too, from the launch, the claude-code
  autopilot and both `claude --version` probes. **Behavior change:** to route
  `claude` through a gateway on purpose, set `TRACKER_PASS_API_KEYS=1`, which
  keeps keys and base URLs together.

### Tooling & verification

- **chatops tests no longer race the run reaper.** Nine `transport/chatops`
  tests started a run and then looked it up with `RunManager.Get`, but the
  runner's watch goroutine `Forget`s a finished run, and a fast one (a resume
  of a completed checkpoint, a stub-LLM pipeline) could be gone first:
  `TestRunner_Resume` failed the 2026-10-11 nightly with `resumed run not
  tracked`. Delaying each lookup by 300ms failed all nine. The runner now
  hands each run to an unexported, test-only `onStart` seam before `watch`
  starts, and the tests read handles from it; the same delays now pass.

## [0.78.1] - 2026-10-09

### Security

- **The terminal commands Tracker runs for an ACP agent no longer see its
  credentials (#660).** Tracker runs an ACP agent's `terminal/create` commands
  itself, and it ran them with its whole environment, provider keys included:
  the hole v0.77.0 closed for the native bash tool. They now get
  `exec.CommandEnv` (the bash tool's credential filter) plus the variables the
  agent set on the request; `TRACKER_PASS_ENV=1` lifts that filter.
  `TRACKER_STRIP_ACP_KEYS=1` still strips its eleven names on top, so the two
  switches together never hand a terminal a key the operator stripped from the
  agent. Commands a bridge runs inside its own process tree are not covered:
  they inherit the agent's environment.
- **Every `--version` probe of a backend binary gets that binary's launch
  environment (#660).** The claude-code backend's `resolveClaudePath`,
  `tracker doctor`'s claude probe and the ACP `ensureAgentPath` probe ran the
  binary with Tracker's full environment. The claude probes now get
  `buildEnv()` (no provider keys; exported as `handlers.ClaudeCLIEnv` for
  doctor), and the ACP probe `buildEnvForACP()`, so `TRACKER_STRIP_ACP_KEYS=1`
  covers it.
- **claude-code: documented, not changed (#660).** The commands `claude` runs
  still inherit everything Tracker hands `claude` except the five provider
  keys. Claude Code's own scrub, `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`, would
  strip them, but with Claude Code 2.1.280 under `bypassPermissions` (Tracker's
  default for claude-code nodes) it also refused commands with `$VAR`
  expansions, `env`, `sh -c` and listings outside the working directory, and the
  node still reported success. Tracker leaves it off; an operator can export it,
  and it passes through to `claude`.

### Fixed

- `site/content/cli.html` listed `TRACKER_PASS_API_KEYS` and `TRACKER_PASS_ENV`
  twice; the stale second rows, one still claiming `TRACKER_PASS_API_KEYS`
  applies to `--backend acp`, are gone.

## [0.78.0] - 2026-10-06

### Added

- `--env-files=all|config|none` on `tracker run` and `tracker doctor`
  (default `all`), with the shell-only `TRACKER_ENV_FILES` as the env
  equivalent, to load only the config `.env` or no `.env` at all.
- `tracker doctor` reports the provenance of every security-relevant
  variable — `TRACKER_PASS_ENV=1 (from shell)`, `TRACKER_GATEWAY_URL=… (from
  ~/.config/tracker/.env)` — notes base URLs, gateway, `TRACKER_AUDIT_DIR`,
  `XDG_STATE_HOME`, `TRACKER_STRIP_ACP_KEYS` and `HERDR_*`, warns about every
  shell-only name a `.env` file tried to set, and warns when `<workdir>/.env`
  is tracked by git.

### Removed

- **Dead `tool_pass_env` knob removed from tool-node config (#663).**
  `ToolNodeConfig.PassEnv` parsed the `tool_pass_env` attribute but no handler
  ever read it — a parse-only per-node env passthrough with no trust policy,
  the #659/#660 credential-boundary trap. The field and its parse are gone.
  No functional change for any current pipeline: a `.dip` that set
  `tool_pass_env` previously parsed it into an unused field (no effect), and
  after removal the attribute is simply unknown (still no effect). A safe
  per-node passthrough would need a per-name allowlist tied to the #659
  env-policy work, which does not exist; the knob is not wired back.
- **`agent` and `cmd/tracker-swebench` now cross-compile for Windows (#661).**
  `agent/verify.go` (the verify-after-edit loop) was `//go:build !windows` but
  `agent/session.go` called into it unconditionally, so the whole `agent`
  package failed to build with `GOOS=windows`. The platform-neutral helpers
  (`isEditTool`, `verifyRepairPrompt`, `detectVerifyCommand`, `truncateTail`,
  the `verifyResult` type) moved to an untagged `verify_common.go` with
  identical behavior on all platforms; only the process-group runner stays
  POSIX-only, and a Windows stub makes verification a safe no-op there
  (`newVerifier`/`resolveBreachVerifier` return nil, so the loop is skipped
  rather than reporting a false pass/fail). `cmd/tracker-swebench`'s PID
  liveness probe (`syscall.Kill(pid, 0)`) moved behind a
  `processAlive` helper split into `docker_lifecycle_unix.go` /
  `docker_lifecycle_windows.go`. The Windows stub conservatively reports every
  PID as alive — Windows cannot positively prove a PID dead without the right to
  open its handle — so ownership-aware cleanup never reaps a container it cannot
  prove is orphaned (including another user's live containers). Unix/macOS
  behavior is unchanged.

### Fixed

- **`/dev/null` is writable inside a `writable_paths` Bash jail (#658).** The
  Landlock ruleset (`RODirs("/")` + `RWDirs(<glob ancestors>)`) left the
  discard device read-only, so `echo hi > /dev/null` failed `Permission
  denied` and `cmd 2>/dev/null` exited 2 *without running `cmd`* — an agent's
  ordinary stderr-silencing broke every command it was attached to. The
  ruleset now adds `RWFiles("/dev/null")`, scoped to that one inode
  (`/dev/zero` and the rest of `/dev` stay read-only; writing to `/dev/null`
  discards bytes, so nothing the jail guards gets wider).
- **`SafeMkdirAll` reports a symlink raced in after `mkdirat` as
  `ErrPathEscape`.** The re-open that follows a `mkdirat` wrapped its `ELOOP`
  / `EXDEV` as a plain error, so a symlink planted in that window was rejected
  but not classified as an escape for `errors.Is` callers. All `openat2` sites
  in the in-process tier (`OpenForWrite`, `SafeMkdirAll`, `SafeRemove`) now
  classify through one helper; `ENOENT` for a vanished component stays a
  plain, `errors.Is`-able error.

- `tracker doctor`'s `TRACKER_PASS_API_KEYS` warning said the switch passes
  API keys to tool subprocesses; it governs the claude-code backend
  subprocess. The README pointed at `~/.config/2389/tracker/.env`; the file
  is `~/.config/tracker/.env`. The website's env-var section described the
  config file as taking precedence over the project file; the loader gave
  the project file the last word. It now describes the per-source allowlist.

### Security

- **The turn-checkpoint and swebench git probes no longer inherit Tracker's
  credentials (#671).** `captureWorkTreeSHA` (`git rev-parse HEAD`, run on every
  native node with turn-checkpointing on) and `ensureBareClone`
  (`git clone --bare`, swebench) ran `git` with the full process environment,
  so a credential helper or `GIT_SSH_COMMAND` they invoked could see the
  provider keys. Both now use `exec.CommandEnv` (the same credential filter as
  the bash tool, verify commands and tool nodes); `TRACKER_PASS_ENV=1` still
  passes everything through. These were the last two unfiltered git subprocesses
  in the engine/CLI.

- **A project `.env` can no longer configure Tracker itself (#659).** The
  `.env` loader used to apply every name from `<workdir>/.env` — a file any
  committer, prior unjailed agent or model-run command can write — on equal
  footing with the operator's shell, so it could set `TRACKER_PASS_ENV=1`,
  `TRACKER_PASS_API_KEYS=1`, `TRACKER_STRIP_ACP_KEYS`, `TRACKER_FAIL_ON_OVERRIDE`,
  `<PROVIDER>_BASE_URL` / `TRACKER_GATEWAY_URL` (redirect every prompt),
  `TRACKER_AUDIT_DIR` / `XDG_STATE_HOME` (relocate the secure log and the
  authoritative checkpoint), `HERDR_BIN_PATH` (a binary Tracker executes),
  and names Go and children honor without Tracker reading them
  (`HTTPS_PROXY`, `SSL_CERT_FILE`, `LD_PRELOAD`, `PATH`). Loading is now
  source-aware: the project `.env` may set **provider `*_API_KEY`s only**;
  `~/.config/tracker/.env` may additionally set `*_BASE_URL`,
  `TRACKER_GATEWAY_URL` / `TRACKER_GATEWAY_KIND` and the cost / UX knobs;
  every other name — and every name Tracker does not read — is shell-only.
  A file that sets a name outside its tier is skipped for that key with one
  stderr line naming the file, the key and where it belongs. The shell still
  always wins. **Operators who kept a base URL or a `TRACKER_*` switch in a
  project `.env` will see that line and must move the value to the shell or
  to `~/.config/tracker/.env`.**
- The loader also refuses a symlinked `.env` (opened `O_NOFOLLOW` on Unix)
  and a group/world-writable `.env` — config or project, since the config
  file has the greater privilege to set network destinations like
  `*_BASE_URL` / `TRACKER_GATEWAY_URL` (all skipped whole, with a notice) —
  and ignores a relative `XDG_CONFIG_HOME` like it already ignored a relative
  `XDG_STATE_HOME`.
- `tracker version` no longer loads a `.env` from the current directory — it
  reads the config file only.
- `internal/envpolicy` is the new registry of every environment variable
  Tracker reads (purpose, most-permissive source, doc, since) plus the
  implicit names children honor. Its invariant tests pin the tiers
  (security switches, trusted-state and subprocess-target names are
  shell-only) and fail on any `os.Getenv` literal that is not registered.
  The four provider-key lists (`llm`, the setup wizard, the claude-code and
  ACP strip lists) are now cross-checked against it; the setup wizard's
  write allowlist consequently also knows `OPENROUTER_API_KEY` and
  `GOOGLE_BASE_URL`.

### Tooling & verification

- **Fixture suites no longer pipe into `grep -q` / `head` under `pipefail`
  (#658 part 1).** The flaky `SetupPhase1Worktrees_test.sh` CI failure
  (`want 'yes' got 'no'` for a line that was in the output) was not a git
  race: bash's builtin `printf` flushes per line, `grep -q` exits on its first
  match, the producer takes SIGPIPE (141) and `pipefail` turns a present
  needle into a false negative — 52/60,000 helper calls and 5/720 suite runs
  at 12-way parallelism on Linux, 0 after the fix. Changes:
  - `examples/scripts/build_product/test_helpers.sh` and
    `examples/scripts/dotpowers/test_helpers.sh` gain pipe-free assertion
    helpers `has` / `has_line` / `has_re` (plus `contains` / `has_line_in` /
    `has_re_in` for an explicit haystack and `first_line` / `last_line`), each
    with a unit fixture (`test_helpers_test.sh`). All 134 `| grep -q` sites and
    the 8 latent `| head -N` sites across the 46 suites are migrated; the
    per-suite `has()` / `ohas` / `vhas` / `chas` / `dhas` redefinitions are
    gone, and the three regex `grep -q` helpers (dotpowers, sprint_exec) are
    now explicitly `has_re`.
  - New `make shell-check` (`scripts/shell/gate.sh pipe-consumers`, with
    fixtures in `scripts/shell/gate_test.sh`): every `*.sh` that enables
    `pipefail` fails the gate if a line pipes into `grep -q/-l/-L/-m`, `head`,
    `sed â¦ q`, `read` or `cmp -s` unless it ends in `|| true` or carries
    `# pipefail-ok: <reason>` (reason required). FATAL on an empty scan. The
    scanner folds shell logical lines first — a physical line ending in a
    single `|` or a `\` continuation is joined onto the next before matching —
    so a pipeline split across two lines (`producer |â<consumer>`) is caught,
    not missed (#664). Wired into `make ci`, the pre-commit hook and CI.
  - `scripts/shell/pipe-stress.bash`: a `BASH_ENV` preamble that makes
    printf/echo emit one write per line with a yield between, turning the
    race into a deterministic failure. `TestExampleScripts` and
    `make test-scripts` run every suite under it by default
    (`TRACKER_SCRIPT_PIPE_STRESS=0` opts out); a Go meta-test proves the
    amplifier reproduces the false negative and that the pipe-free rewrite
    passes.
  - `lib/build-context.sh`'s `| head -N` producers carry `|| true` so a caller
    that enables `pipefail` cannot be aborted by a long listing.
  - `gotchas.md` replaces the "re-run the failed job" note with the SIGPIPE
    root cause; `CLAUDE.md` gains the before-committing rule.
- **`TestParallelBranchSymlinkRace` witnesses the race it claims to exercise
  (#658).** The old design raced a jailed `rm -rf && ln -sfn` subprocess loop
  against 200 in-process writes; a jailed re-exec costs about as much as the
  whole write loop, so at most one forge ever overlapped — when it did, GNU
  `rm` hit `Directory not empty` (uncounted, so the vacuity guard failed ~22%
  of CI attempts), and when it did not, every write landed before the symlink
  and `RESOLVE_NO_SYMLINKS` was never exercised. The test now makes exactly
  one jailed fork (asserted with exit 0 and `Lstat`), flips the component
  in-process with single-syscall steps, and writes until every witness holds
  (`ok>=1`, `rejected>=1`, both a dir and a symlink observed, `flips>=20`) or
  a 5 s deadline fails it with every counter printed. 30/30 idle, 30/30 under
  8x CPU load and 10/10 under `-race` on a Landlock host.
- **New `internal/testutil`** (`Witness`, `Overlap`, `Eventually`): named
  goroutine-safe counters with a one-line `String()`, loop-until-witnessed-
  or-deadline, and poll-until-or-fail-with-message — the shape every
  concurrency test should take.
- **`jail-linux` CI job fails closed.** The verbose suite step runs under
  `set -o pipefail` and greps for `^FAIL` (without pipefail, `tee` masked a
  failing `go test` in four red attempts that reported SUCCESS). A new stress
  step runs the Landlock-gated tests `-race -count=20` (200 on a new nightly
  schedule; `-f jail_stress_count=N` on `workflow_dispatch`) and asserts
  PASS-count *equality* per test so a skip or a single flaky iteration fails;
  failures print 30 lines of context per `--- FAIL`. The stress step rejects a
  non-positive or non-numeric `jail_stress_count` up front (so `-count=0`,
  which runs nothing and compares `0 == 0`, can no longer read as a vacuous
  green) and runs under an explicit `-timeout=60m` so a 200× nightly `-race`
  loop cannot trip Go's default 10 m harness timeout. The PASS-line record now
  includes `TestRunJailExec_AllowsDevNull`.

- **Tightened a stale complexity-baseline ceiling (#662).** The file-size
  ceiling for `pipeline/handlers/tool.go` was pinned at 600 lines while the
  file is only 564; a stale-high ceiling lets a file regrow silently. Ran
  `make complexity-update` to drop the entry to its real value. No other
  entry moved.

- CI now runs a `GOOS=windows GOARCH=amd64 go build ./agent/...` smoke step in
  the quality-gates job so the Windows build of the `agent` package cannot
  regress (#661). The full `go build ./...` does not yet pass on Windows —
  porting the agent exec core (`agent/exec/local.go`, the `pipeline/handlers`
  backends) is tracked separately.
- **Docs: backend environment policies now described as the code implements
  them.** The website's `TRACKER_PASS_API_KEYS` row claimed the switch
  covered `--backend acp`; ACP reads `TRACKER_STRIP_ACP_KEYS` instead (full
  passthrough by default since 0.17.0 — a flip this changelog never recorded;
  the 0.16.0 entry now carries an editor's note). The env table gains that
  row plus `TRACKER_AUDIT_DIR`, `XDG_STATE_HOME`, `XDG_CONFIG_HOME`,
  `OPENAI_COMPAT_API_KEY` / `OPENAI_COMPAT_BASE_URL`, the Herdr pane
  variables and `TRACKER_HERDR`, `TRACKER_DEBUG`, `TRACKER_NO_NOTIFY`,
  `TRACKER_NO_UPDATE_CHECK`, `TRACKER_ACP_CACHE_READ_RATIO`,
  `TRACKER_CODEGEN_PROVIDER` and `TRACKER_SPRINT_WRITER_PROVIDER`; the
  `TRACKER_PASS_API_KEYS` badge is corrected to v0.13.0. The backend
  comparison's native column now says `exec.CommandEnv`-filtered (v0.77.0),
  not "full process environment" — and workflow tool nodes (`buildToolEnv`)
  are described as credential-filtered under every backend, not as the native
  backend's children. The `gitSafeEnv` / `gitProbeEnv` guarantee is now
  described across all the engine's git subprocesses — artifact-commit,
  WIP-preserve, repo-preflight, bundle-export and the `tracker doctor` probe —
  with the `turn_checkpoint` HEAD-SHA probe (`captureWorkTreeSHA`) called out
  as the one unfiltered engine git call (inherited environment). The `TRACKER_ACP_CACHE_READ_RATIO` cache-read rate is
  described as the model's catalog rate (e.g. `gpt-4.1` / `gpt-4o` at
  0.25×/0.5×), with 10% only as the fallback for uncatalogued cache rates,
  not a fixed 10%. The
  `XDG_CONFIG_HOME` row names the commands that actually load the config
  `.env` (`run`, `doctor`, `version`) instead of "every command"; the
  website changelog's 0.16.0 entry mirrors the editor's note;
  `docs/architecture/handlers/codergen.md` qualifies the claude-code strip
  as the five provider keys and points at the real CLAUDE.md section.
  `docs/architecture/backends.md`,
  `architecture.html`, `glossary.html`, `models.html` and CLAUDE.md state
  that claude-code strips exactly five provider keys (a billing control, not
  a confinement boundary — `claude`'s children inherit the rest) and that
  ACP passes everything by default, terminals included. `tracker doctor`'s
  `TRACKER_PASS_API_KEYS` warning names the claude-code subprocess instead
  of "tool subprocesses". README: the config file is
  `~/.config/tracker/.env`, not `~/.config/2389/tracker/.env`. A new test
  (`tracker_docs_env_test.go`) pins these statements to the code.

## [0.77.1] - 2026-10-04

### Security

- **Verify commands now get the credential-filtered environment too.** The
  verify-after-edit loop (`verify_after_edit`) and the verify-on-breach pass
  (`verify_command`) ran their command, usually the tests the model wrote,
  with Tracker's whole environment, provider keys included. v0.77.0 missed
  this path. They now run with `exec.CommandEnv`, like the bash tool and tool
  nodes; `TRACKER_PASS_ENV=1` still passes everything through. The shipped
  `build_product` pipeline turns verification on.

## [0.77.0] - 2026-10-03

### Changed

- **Simplification pass: shared helpers replace copied code, with no change in
  behavior.**
  - `llm`: the provider adapters share one SSE read classifier, event-type
    resolver, OpenAI error-code mapper and provider-options merger instead of
    keeping a copy each. They are exported as `llm.ClassifySSERead`,
    `llm.ResolveSSEEventType`, `llm.ErrorFromOpenAICode` and
    `llm.MergeProviderOptions`.
  - `agent`: turn metrics read the optional cache-token counts through the
    package's existing nil-safe helper, and the sprint writer names its audit
    verdicts once as constants instead of retyping them in three files.
  - `pipeline`: the adapter and `Graph.RequiredDeps` clean the `requires` list
    with the trim-and-dedup helper the `writes:` keys already use, one function
    applies the verify settings for graph defaults and node overrides alike,
    and medium-fidelity compaction copies its standard and pinned keys through
    one helper instead of two copies of the loop body.
  - `pipeline` engine: the budget, pause and fail exits build their result
    through the run state's shared terminal-result builder, restart clearing
    reuses the downstream walk its sibling already uses, the dominator sets
    use `maps.Clone` and `maps.Equal`, artifact git commands run through the
    same helper as the WIP-preserve probes, and the git preflight's four
    warn-or-fail branches share one function.
  - `pipeline/handlers`: the tool allowlist and denylist additions merge
    through one order-preserving union, human-gate events get their run ID
    from the helper every other handler emitter uses, the two autopilot
    interviewers embed one pipeline-context holder and share one default-choice
    fallback, the tool handler reads workflow params through
    `pipeline.ExtractParamsFromGraphAttrs`, the claude-code and ACP backends
    share one panic-safe emit, and branch overrides and line clamping use
    `maps.Copy` and `min`/`max`.
  - root `tracker` package: `ResolveSource` tries its two candidate paths
    through one read-if-exists helper, `Audit` and `ListRuns` share one rule
    for where overrides come from, sorted-key loops use
    `slices.Sorted(maps.Keys(...))`, and `Doctor` asks dippin for its version
    once instead of once per check. The LLM-client and gateway code moves from
    `tracker.go` to `tracker_client.go`, which also stops `NewLLMClient`'s doc
    from absorbing `buildClient`'s.
  - `cmd/tracker`: the CLI builds its native LLM client with
    `tracker.NewLLMClient` instead of its own copy of the four provider
    constructors and the base-URL lookup, and drops the token-tracker argument
    its one caller always left nil. Setup compares env maps with `maps.Equal`
    and calls `collectValues` without a one-line wrapper, `simulate` sorts
    graph attributes with `slices.Sorted(maps.Keys(...))`, the run summary and
    `diagnose` reuse the node-icon and override-gate helpers their siblings
    already call, and the audit timeline printers lose their `FromLib` suffix.
  - `cmd/tracker-swebench`: agent-runner and the harness share one summary
    type from the new internal package
    `cmd/tracker-swebench/internal/agentsummary` instead of keeping a copy
    each, elapsed times parse with `time.ParseDuration` instead of a regex,
    and the three `docker exec` helpers build their argument list through one
    function.
  - `tui`: the labeled and review-hybrid gates embed one label picker instead
    of each keeping its own copy of the radio keys, rendering and reply
    handling. The Mode 1 gates run through one inline-program runner, the
    plain interviewer methods call their context-aware twins, the app and the
    status bar find the running node through one state-store helper, and the
    osascript escaper is one `strings.Replacer`. The history trail stops
    reading a long run's visits once it has filled the rows it can show.
  - `transport/chatops`, `cmd/trackerbot`, `cmd/trackerchat`: `cmp.Or`
    replaces the hand-written first-non-empty helpers, here and in the
    `agent` localizer. The status tracker copies the live card only when it
    pushes it, and trackerbot drops two unused type aliases.
  - `cmd/tracker-conformance`: the LLM subcommands build their client and run
    a completion through two shared helpers instead of repeating the same
    error reporting in seven handlers.

### Fixed

- **Simulate and subgraph child engines now run the same finalized topology as
  execution (#621, completing #606).** `pipeline.PrepareForExecution` (deep
  clone + rebuilt adjacency + final endpoint invariants) was wired only into
  `tracker.NewEngineFromGraph`; the simulate path (`tracker.Simulate` /
  `SimulateGraph`) and subgraph child engines used bare `pipeline.NewEngine`, so
  they trusted caller-maintained adjacency and skipped the endpoint-validation
  invariant — the exact execution-vs-simulation divergence #606 set out to
  close. Both paths now finalize first. A structurally-invalid graph (e.g. an
  edge to an undeclared node) that would fail execution now fails simulation and
  a subgraph call closed, instead of producing a misleading report / running on
  broken adjacency. **Behavior change for library callers:** `Simulate` /
  `SimulateGraph` now return an error for a graph that fails the final endpoint
  invariant (previously they returned a report); the real shipped pipelines are
  unaffected (`dippin doctor` A, `simulate -all-paths` still 100 paths each).
  (The clone field-drop guard, #621's second half, shipped in v0.71.0.)

- **Subgraph runs now correlate with the parent run's audit trail (#657).** A
  subgraph child engine minted a fresh run id and, having no artifact dir, left
  `InternalKeyArtifactDir` unset — so a subgraph's capture sidecars
  (prompt/transcript/status) and its tool subprocesses' `TRACKER_RUN_DIR`
  pointed at a divergent/empty location, breaking `tracker diagnose` /
  activity-log correlation for anything done inside a `subgraph` node.
  `PipelineContext.Snapshot()` copies user values only, never the internal
  namespace, and `buildSubgraphChildEngine` built the child with no artifact
  dir. The subgraph handler now re-propagates the parent's run id + artifact
  dir into the child engine (new `WithInheritedRunIdentity` option), mirroring
  the run-id hand-off the parallel handler already does for its branches.
  Product-file writes were never affected (they root at the shared working
  tree); this is audit-fidelity only. Surfaced while root-causing #420 (it is
  not #420's cause).

- **`build_product` no longer crashes on the success path when the final tree
  is already committed (#656).** `FinalCommit` was an `auto_status` agent
  (`reasoning_effort: low`) whose prompt mandated an early `STATUS:fail` that
  only a trailing well-formed `STATUS:success` overrode. On a clean /
  already-committed tree — the normal final state, since every milestone's
  `CommitIfDirty` and `ApplyReviewFixes` already committed — a truncated or
  low-effort reply left the early `fail` as the last verdict, so a GOOD build
  failed; under `--auto-approve` that failure fell back to `EscalateReview`,
  whose default `accept` looped back through `Cleanup` to `FinalCommit`, spent
  its one-shot fallback latch, and dead-stopped the run with `node
  "FinalCommit" failed with no conditional edges to handle failure`. Observed
  live on a headless tracker-runner build that produced correct, committed
  code. `FinalCommit` is now a **deterministic tool node** (`FinalCommit.sh`):
  a clean/already-committed tree reports `HEAD` and succeeds; leftover work is
  swept into one final commit (with `CommitIfDirty`'s secret/binary exclusion);
  a genuine failure (not a git repo, a clean tree with no `HEAD`, or a
  hook-rejected commit) exits non-zero and routes once, via an exhaustive
  `when ctx.outcome = fail` edge, to the `AbortRun` terminal — the conditional
  edge means the strict-failure/latch path is never entered, so there is no
  fallback loop to spend. A fixed script also cannot author unreviewed product
  source, so the former #349/#272 `writable_paths` jail + `commit_only`
  backstop are moot (the risk class is eliminated by construction). Applied
  identically to `build_product_with_superspec` (same trigger, milder
  `EscalateToHuman`/`abandon` amplifier). `dippin doctor` stays A;
  `simulate -all-paths` confirms no path re-enters `FinalCommit`.

### Security

- **The native backend's bash tool now strips credential-shaped environment
  variables (`*_API_KEY`, `*_SECRET`, `*_TOKEN`, `*_PASSWORD`) from the
  commands it runs, as workflow tool nodes already did.** Before this, a
  native agent node's shell commands inherited Tracker's whole environment,
  provider keys included. One filter, `exec.CommandEnv` in
  `agent/exec/command_env.go`, now serves the bash tool, tool nodes, git
  subprocesses and any `LocalEnvironment` command started without an explicit
  environment. Set `TRACKER_PASS_ENV=1` to pass everything through, as before.
  The claude-code and acp backends keep their own environment policies
  (`TRACKER_PASS_API_KEYS`, `TRACKER_STRIP_ACP_KEYS`).

### Tooling & verification

- **The format gates skip the gitignored local trees.** `make fmt`,
  `make fmt-check` and the `.pre-commit` hook script now leave `.claude/`,
  `.scratch/` and `.worktrees/` alone, as the complexity gate does. A
  gofmt-dirty experiment in `.scratch/` used to fail local `make ci` at its
  first step and block commits through the hook script, though CI's fresh
  checkout never saw it; `make fmt` could also rewrite files in other
  agents' worktrees. The hook script now runs `make fmt-check`, the check CI
  runs.
- **`make fmt-check` fails on a Go file gofmt cannot parse.** It used to
  print gofmt's error and still pass, because the pipe dropped gofmt's exit
  status.
- **CLAUDE.md's doctor check covers every core pipeline.** It passed three
  files to a single `dippin doctor` call, but doctor grades only its first
  file argument and ignores the rest, so the check graded
  `ask_and_execute.dip` alone. It now points at `make doctor`, which runs
  doctor once per core pipeline at the pinned dippin-lang version.
- **The complexity baseline sorts the same under every locale.**
  `scripts/complexity/gate.sh` sorted with the caller's locale, so
  `make complexity-update` under a UTF-8 locale folded case and moved about
  twenty unchanged lines, burying the real shrinks in the diff. It now sorts in
  byte order, the order the committed baseline already uses.
- **The complexity baseline drops ceilings the code had already gone below.**
  Nobody had regenerated it since 2026-08-04, so twenty entries sat above the
  code's current values (`tracker.go` at 953 lines against 941 today;
  `configureJail` listed though it no longer breaks a limit), which left room
  for those files to grow back unnoticed. It now records current values: 141
  entries, down from 145.
- **`TestSession_ToolCallEndHasDuration` no longer flakes on darwin/arm64.**
  Its instant stub tool could start and finish within one tick of the
  monotonic clock, so the measured duration read 0 and the test failed 36 of
  200 runs, blocking about one commit in five through the pre-commit hook. The
  test's tool now pauses 1 ms.

## [0.76.0] - 2026-09-19

### Added

- **Reports lifecycle state to herdr terminal panes ([herdr.dev](https://herdr.dev/docs/integrations/#integrate-your-own-agent)).**
  When tracker runs inside a herdr pane (`HERDR_ENV=1`, with `HERDR_PANE_ID` and
  `HERDR_BIN_PATH` set), it reports its run state to the pane's agent manager by
  shelling out to `$HERDR_BIN_PATH pane report-agent` — `working` while the
  pipeline runs, `blocked` while a human gate waits for an answer, and `idle` at
  the top-level terminal, then `release-agent` at teardown. Reports use source
  `custom:tracker`, agent `tracker`, and a strictly increasing `--seq`. `blocked`
  is reported only for interactive runs; autopilot, `--auto-approve`, and
  `--webhook-url` resolve gates with nobody waiting, so they never block the
  pane. Detected and wired automatically for both console and TUI runs (new
  `herdr` package); a complete no-op outside a herdr pane, and `TRACKER_HERDR=0`
  opts out even inside one. Best-effort by construction: a failed or slow herdr
  call (2s timeout) is swallowed and never affects the pipeline.
- **Human gates expose their options as structured data (#631; #634 part 3).**
  `gate_opened` (`--json` stream and `activity.jsonl`: `gate_default`,
  `gate_options`), `GateAware.BeginGate`'s `GateInfo`, and the `--webhook-url`
  POST body (`default`, `options`) now carry the gate's declared `default:` and
  one `pipeline.GateOption` per routing option — `label`, `choice` (DIP150
  key), `target`, `default`, `override`, `restart`, `meaning` — derived from the
  node's outgoing edge labels, never from the prompt text. `meaning` is
  computed by `pipeline.GateOptionMeaning`: `reject` reuses the #633 rejection
  vocabulary the engine terminates the run `fail` on, `approve` covers an
  `override: true` edge or an affirmative label, and neutral options
  (`adjust`) carry none. Consumers (tracker-runner's web / Slack gate UIs) can
  delete their prompt-parsing heuristics; the flat `choices` list is unchanged
  for older readers. `WebhookInterviewer` now implements `GateAware`, which
  also populates the long-documented but never-set `node_id` on its payload.

### Tooling & verification

- **Shell fixture suites run hermetically under the pre-commit hook.** The
  example-script suites (`pipeline/example_scripts_test.go`) now strip every
  inherited `GIT_*` var except `GIT_EXEC_PATH` before launching a fixture, so
  the pre-commit hook's relative `GIT_INDEX_FILE` and `GIT_AUTHOR_*` no longer
  leak into the throwaway repos the fixtures create — a relative index path
  broke `git worktree add` (its `.git` is a file), and an inherited author
  overrode the fixtures' deterministic commit identity. `build_product`'s
  `verify_test.sh` uv last-resort cases also mask any ambient `pytest` on
  `PATH` so their "pytest absent" precondition holds host-independently.
- **Complexity gate skips `.scratch/`.** `scripts/complexity/gate.sh` now
  excludes the gitignored `.scratch/` scratch tree alongside `.worktrees/` and
  `.claude/`, matching its "production Go only" scope. Local experiments left in
  `.scratch/` no longer register as phantom new violations (CI never saw them —
  the tree is gitignored — so this only unbreaks local `make complexity`).

## [0.75.0] - 2026-09-18

### Added

- **`tracker.ParseSource(source, format, opts...)`** — parse a pipeline into a
  `*pipeline.Graph` without constructing an engine, with the same sidecar
  resolution `Run` / `NewEngine` apply (`WithSource(SourceRef{Builtin: name})`
  resolves `prompt_file` / `command_file` from the embed FS and marks the graph
  as that built-in so `NewEngineFromGraph` materializes its
  `${graph.workflow_dir}` tree). This is the seam an embedder needs when it
  must hold and mutate the graph before `NewEngineFromGraph` — per-node model
  tiering, a forced provider — for a built-in whose sidecars are not on disk:
  parsing the raw text with `pipeline.LoadDippinWorkflow` fails at the first
  `prompt_file`, which is exactly the path tracker-runner's force-model bridge
  takes today (tracker-runner #906). `TestParseSource_*` pin the contract.
- **`build_product`: dedicated fixture suites for `lib/build-context.sh` and
  `lib/gate-integrity.sh`** (`examples/scripts/build_product/lib/
  build-context_test.sh`, 47 checks; `lib/gate-integrity_test.sh`, 79
  checks — picked up by `make test-scripts` / `go test ./pipeline`, sh and
  dash). The two helpers were only exercised indirectly through the
  Setup / TestMilestone / MarkMilestoneDone node suites. Now pinned directly:
  the seeded `build-context.md` shape (header, HEAD label, section order and
  caps, `## Milestones landed` last so MarkMilestoneDone's append lands
  under it), idempotent re-seed, Setup replacing a stale copy, and the
  best-effort contract (no git / no `.ai/build` never fails Setup); for the
  gate, `restore_gate_files` RESTORED warnings (none when identical, one per
  rewritten file, loud ERROR on an incomplete sidecar), `hatch_entries`
  comment/blank filtering, `snapshot_hatch_files` taken once and never
  overwritten, and `report_hatch_additions` printing exactly the `+ entry`
  additions and CREATED stamps — exact-line and fixed-string, empty baseline
  = everything added, missing snapshot = WARNING and never baselined. Along
  the way (red-first): the build-context `Key interfaces` grep never matched
  a Rust `pub trait` / `pub(crate) trait` (the arm only fired on a bare
  `trait`); the visibility prefix is now optional.

### Changed

- **`build_product` / superspec: milestone-scoped `cargo test`** (upstreamed
  from tracker-runner #901). `lib/verify.sh` ran the whole unscoped `cargo
  test` in milestone mode while `go test` was already scoped to the changed
  packages (#392), so a Rust milestone that authored no test of its own still
  greened on prior milestones' passing crates (21 passed / 0 authored — a
  hollow green the contract-test reconciliation could not see through).
  `run_stack_cargo` now maps every `.rs` file changed since the milestone
  base — the same base→worktree diff the Go scope uses (uncommitted edits,
  untracked new files, deletions), not the runner's committed-only
  `MS_BASE..HEAD` — to its owning crate (nearest ancestor `Cargo.toml` with a
  `[package]`; quoted / commented `name =` parsed, a `name =` in any other
  table ignored, names validated against Cargo's `[A-Za-z0-9_-]`) and runs
  `cargo test -p <crate>…`, printing `--- milestone-scoped cargo test: -p a
  -p b ---`. No changed `.rs`, or none that resolves to a package (a bare
  virtual-manifest root), tests the whole workspace with a note; `--final`
  always tests the whole workspace. The derived names are only ever `-p`
  arguments, never eval'd. The executed-test manifest and positive-count
  parse are unchanged and now come from the scoped run. Fixture suite V14
  (`lib/verify_test.sh`, sh + dash): two-crate workspace with only `featurex`
  edited → `-p featurex` and not `core`; untracked `.rs` and a `git rm`
  scope their crate; virtual-root change → whole workspace; `--final` →
  no `-p`. Superspec's parity copy re-synced.

- **dippin-lang pinned to v0.76.0** (from v0.75.0), adopting the fix for
  [dippin-lang#315](https://github.com/2389-research/dippin-lang/issues/315)
  (filed by tracker): DIP125's PATH probe now knows the `:` special builtin
  and skips functions loaded via `.` / `source`. The three shipped built-ins
  went from 25 bogus DIP125 hints (build_product 10, superspec 14,
  ask_and_execute 1) to zero, and every `examples/*.dip` is DIP125-clean
  (57 → 0 across the tree; no other hint or warning count moved). **Hint
  suppression removed:** the CLI load path (`printLoadDiagnostics`) prints
  hints again, as it did before v0.74.0 — a regression of either DIP125 fix
  now shows on every run instead of being hidden.
  `TestLoadEmbeddedBuiltins_NoDIP125Hints` pins all three built-ins loading
  with zero DIP125 hints (and no hint other than DIP165), and
  `TestDIP125_SourcedFunctionAndColonBuiltinNotFlagged` pins #315 directly
  (red under v0.75.0). The one hint a built-in still emits is
  `build_product`'s accurate DIP165 on `FinalCommit`'s deliberate
  `writable_paths_mode: prefer` (#648) — it now precedes a `build_product`
  load, which matches the "every degrade is recorded, never call a `prefer`
  node sandboxed" contract. Also ships the DeepSeek V4.1 repricing:
  `site/layouts/partials/models-table.html` regenerated (`make gen-models`;
  `deepseek-flash` added, `deepseek-v4-pro` $1.32/$3.96, the V3-era
  `deepseek-chat` / `deepseek-reasoner` / `deepseek-v4-flash` marked retired
  first-party). No tracker code pins a DeepSeek model.
- **dippin-lang pinned to v0.75.0** (from v0.73.0), adopting the fixes for the
  four issues tracker filed in v0.74.0
  ([#304](https://github.com/2389-research/dippin-lang/issues/304),
  [#305](https://github.com/2389-research/dippin-lang/issues/305),
  [#306](https://github.com/2389-research/dippin-lang/issues/306),
  [#307](https://github.com/2389-research/dippin-lang/issues/307)) — all
  closed upstream. Stopgap by stopgap:
  - **#304 removed.** `pipeline.ResolveFileDirectivesFS` is now a thin
    wrapper over dippin's `parser.ResolveFileDirectivesFS` (one cascade
    traversal shared with the disk resolver); the tracker-side mirror is
    deleted. Name and signature are unchanged, and the parity / escape /
    error-text tests in `pipeline/dippin_resolve_fs_test.go` now pin the
    contract callers rely on. Upstream adds a 4 MiB cap, directory rejection
    and `fs.ReadLinkFS` symlink checks the mirror never had.
  - **#305 confirmed, suppression kept.** DIP125 no longer misreads a
    `${graph.workflow_dir}` body as the binary `-eu`
    (`TestDIP125_PlaceholderNoLongerMisreadAsBinary` pins it), but now that
    the probe reaches the real first command it flags the `:` special
    builtin and every shell function the shipped pipelines load via
    `. "$LIB/x.sh"` (25 bogus hints across the three built-ins). The CLI
    load path therefore still drops hint-severity diagnostics; filed as
    [dippin-lang#315](https://github.com/2389-research/dippin-lang/issues/315).
    `dippin lint` still shows them.
  - **#306 adopted.** `dippin simulate --scenario X.outcome=fail` now honours
    `else ->`'s success-side-only contract like tracker's engine does;
    `TestEngine_ElseTarget_RoundTripWithDippinSimulate` pins that a failed
    node never reaches the else target in either walker, and the stale
    "simulate would walk to `else`" note in `docs/architecture/engine.md` is
    gone. (What simulate does *instead* — its first-edge fallback when no
    `on fail` edge exists — is a simulation heuristic, so only the
    else-exclusion is pinned.)
  - **#307 adopted.** `writable_paths_mode` is a typed agent-node and
    parallel-branch field (`ir.AgentConfig.WritablePathsMode` /
    `ir.BranchConfig.WritablePathsMode`, DIP163–DIP165). The adapter maps
    it; the typed field wins over the legacy `params: writable_paths_mode:`
    passthrough, which stays accepted for back-compat (dippin hints DIP133
    on it). `pipeline.ValidateWritablePathsMode` remains the single
    fail-closed point for both spellings. `build_product.dip`'s
    `FinalCommit` moves to the typed spelling (its DIP133 hint is gone;
    the informational DIP165 "runs UNJAILED without Landlock" reminder is
    expected). All three shipped pipelines stay `dippin doctor` A/100.
  - Golden traces unchanged (`TestGoldenTraces` clean, no regeneration).

## [0.74.0] - 2026-09-18

### Fixed

- **`build_product`: a milestone that authors no test no longer goes green on
  the prior suite** (tracker-runner #901 — Rust/JS/Python whole-suite runs).
  Three language-agnostic parts. (a) `lib/verify.sh` rewrites an
  **executed-test manifest** `.ai/build/executed-tests.txt` on every run: one
  executed test name per line under a `# executed tests (stack: <kind> in
  <dir>) — from verify.sh run <timestamp>` header per stack — Go `=== RUN`
  names incl. subtests as `Parent/sub`, cargo `test <name> ... ok|FAILED`
  lines (an `ignored` test did not run), pytest's short summary (`-rA` is now
  always passed; `PASSED|FAILED|ERROR <nodeid>`), and jest/vitest/mocha
  `✓`/`✕` titles when the reporter prints them (a summary-only JS reporter
  leaves the section empty and says so). The positive-executed-test count
  that decides green now comes from the SAME parse for Go, cargo and pytest,
  so the count and the names cannot disagree (cargo no longer trusts the
  `test result:` summary alone). (b) `Decompose.md` requires a
  `**Contract tests**:` line per milestone naming the exact tests that prove
  the done-when (`none — <reason>` only for a genuinely test-free milestone);
  `lib/milestones.sh` gains `milestone_contract_tests N PLAN` (as tolerant as
  the Files grammar; `lib/milestones_test.sh`) and `PickNextMilestone` writes
  them to `.ai/milestones/contract-tests`. (c) `TestMilestone` reconciles that
  list against the manifest after a green (or oracle-less) verify — exact
  match, Go-subtest / pytest-param prefix, `::`-path suffix, interior module
  segments (Rust's idiomatic `inspector::tests::test_x` for a declared
  `inspector::test_x`; a pytest method in a class), or a bare leaf only under
  a cargo section (integration tests in `tests/`) — prints `--- contract
  tests: N/M executed ---` and, for any absentee, `  MISSING: <name>` + a
  `CONTRACT-TEST-MISSING:` line and exits 1: an ordinary red routed to
  `FixMilestone` on the same fix counter (the fix is to write the named
  test). The manifest is self-describing: when an oracle ran but the runner
  listed no names (jest's default reporter over several files, vitest's
  per-file `✓ f.test.ts (3 tests)` lines — dropped, not names — pytest with
  its summary silenced, a Makefile-only oracle) it carries a
  `# names-unavailable` line and an unprovable name is a `WARNING: … not
  provable from the manifest (runner lists no names) — verifier decides`
  (gate stays green; VerifyMilestone corroborates from the test source),
  never an unfixable red loop — per stack KIND, not globally (a monorepo
  Go backend that listed names still reds on a missing `Test*` while the
  jest frontend's marker only covers npm-shaped names). Parsed names never
  write a `#` line, so a test named `# names-unavailable` cannot forge the
  marker; a declared `a::leaf` matches only whole `a::` segments (never
  `data::leaf` / `my_inspector::…`). cargo's `- should panic` annotation is
  stripped; pytest `XFAIL`/`XPASS` count as executed and a `[a - b]` param id
  is kept whole. `VerifyMilestone` gains check 8 (cite the manifest line per
  declared test; an unjustified `none` is FAIL); `Implement.md` /
  `FixMilestone.md` say to write the contract tests first and how to confirm
  them. Fixtures: Go, a Rust workspace whose milestone 2 declares
  `inspector::test_inspect_contract` without adding it (red → add it → green),
  pytest, "none", and the exit-3 case; `TestBuildProduct901ContractTest-
  MissingRoutesToFix` proves the routing on the real graph.

- **`build_product`: stack detection dropped every manifest deeper than one
  directory whenever a first-level one existed** (pre-existing fail-open,
  surfaced alongside tracker-runner #901). `lib/ci-probe.sh` expanded
  `$STACK_MANIFEST_SPECS` unquoted, so the shell globbed `*/go.mod` against
  cwd before git saw it: with `backend/go.mod` + `services/api/go.mod`,
  `detect_stacks` reported only `backend` (delete `backend/go.mod` and
  `services/api` appeared) — the deeper stack was never built or tested. The
  expansion now runs under `set -f` so the specs reach `git ls-files` as
  pathspecs (which match across `/`). `.venv` / `venv` / `site-packages` are
  also excluded from manifest detection (a hook-created `backend/.venv/`
  was detected as python stacks; verify.sh's manifest-free `find` already
  pruned them). Two-level fixtures in `lib/ci-probe_test.sh` (V13) and
  `lib/verify_test.sh` (V8: both Go stacks built and tested); superspec's
  parity copies re-synced.

- **`build_product`: hardening guards around the tracker-runner #900 symptom**
  (run_072a9cb7: milestone 8 marked done but never built). The root cause of
  that run is **not established** from the artifacts available here. The
  probable mechanism in the runner's v0.73.2 build was three-way — Pick
  redirected its extraction straight into `current.md` (a failed extraction
  left a 0-byte file), the `-> Implement when ctx.tool_stdout not contains
  all-done` edge had no outcome guard (the exit-1 pick still ran Implement),
  and MarkMilestoneDone `cp`'d `current.md` with no empty check — and every
  part was already closed by #640 A1/B5/E5 on main, so the headline checks
  pass on main too. This branch adds only the stale-file discipline:
  `PickNextMilestone` removes the previous pick's `current.md` (and
  `contract-tests`) up front, so no failing pick path (no headers,
  duplicates, an unwritable section — the extraction write is guarded and
  reports the same `ERROR:` instead of a silent `set -e` abort) can leave a
  stale milestone for `Implement` to build or `MarkMilestoneDone` to copy.
  `PickNextMilestone_test.sh` §16 reproduces the run's state (9-milestone
  plan, done markers 1..7, a stale milestone-7 `current.md`, milestone 8
  headed `## Milestone 8 — Inspector` / `## Milestone 8: Inspector`) as a
  regression pin, and adds a discriminating check against v0.73.2's
  extractor copied verbatim: it yields an EMPTY section for a
  `## Milestone #8:` header and for a numbering gap (1..7, 9, 10) — the empty
  file that build then marked done — where the shared parser extracts `#8`
  and picks 9. `TestBuildProduct900PickFailureAbortsRun` pins the routing
  half on the real graph (seven built milestones + a failed 8th pick end at
  `AbortRun` with exactly seven `Implement` / seven `MarkMilestoneDone`
  visits). `CheckMilestoneOutputs_test.sh` §21 pins the non-Go structural
  contract for 8's declared `src/inspect.rs` (missing `src/` fails; the file
  alone absent fires the named WARNING — existence-only, no `cargo build`).

- **`build_product`: a `known_failures` entry of `and` / `or` / `not` no
  longer breaks pytest.** It formed `-k "not (not)"` — pytest exit 4 (usage
  error), a red with no WARNING naming the cause. Such an entry is now
  applied to Go only, with a WARNING (`lib/verify_test.sh` V12).

- Docs: superspec README — a greenfield phase with zero tests hard-fails at
  `gate_verify` (verify.sh exit 3 is a gate FAILURE there) until a suite is
  added or the operator stamps `.ai/build/no-tests-ok`; build_product README /
  site — a `build-setup.sh` hook that needs a private registry needs
  `TRACKER_PASS_ENV=1` (tool subprocesses strip `*_TOKEN` / `*_API_KEY`);
  `site/content/workflows.html` no longer says the ship gate routes to
  `EscalateReview` (it is `EscalateVerification`, unattended default
  `abandon` → `AbortRun`).

### Added

- **`build_product`: `EnsureEnv` seed-driven environment bootstrap** (upstreamed
  from tracker-runner #846). A new tool node between `Setup` and `SpecLint`
  runs the first found of `build-setup.sh` / `.build/setup.sh` /
  `scripts/build-setup.sh` via `sh` before any agent runs — the hook a seed
  repo or operator ships to pin toolchains and dependencies (a `.venv`,
  `npm ci`, `go mod download`). The hook's output goes to
  `.tracker/env-bootstrap.log` (replayed on the node's stderr) and
  `.tracker/env-bootstrap.status` records `status`/`hook`/`exit`; stdout
  carries ONLY the `env-ready` / `env-failed` marker, extracted by
  `marker_grep` into `ctx.tool_marker`, so a hook that times out or crashes
  before printing fails LOUD (`tool_marker_missing`) instead of routing on a
  stale value. `env-failed` and a missing marker route to the new
  `EnvBootstrapFailed` reporter (replays status + log) and on to `AbortRun`,
  so the run ends `fail` uniformly with every other mechanical abort — a
  partial environment, or an agent improvising its own deps over a failed
  pin, wastes the whole run. No hook → `env-ready`. Sidecars
  `scripts/build_product/EnsureEnv.sh` + `EnvBootstrapFailed.sh` with
  fixture suites; `TestBuildProductEnsureEnvRouting` proves the three routes
  (env-ready → SpecLint, env-failed → AbortRun with no agent run, missing
  marker → AbortRun + exactly one `tool_marker_missing` event) on the real
  graph.

- **`writable_paths_mode: prefer` — degrade to unjailed with a loud, recorded
  warning where Landlock is unavailable** (#648). `writable_paths` is
  fail-closed by design (#272), and #642 made the refusal a hard, non-retryable
  fail — so a hardened node could never *run* on macOS / Linux < 6.2, and
  `build_product`'s `FinalCommit` had to drop its #349 mechanical scope guard
  entirely, losing it on Linux too. A second enforcement mode, delivered via
  the agent `params:` passthrough (`writable_paths_mode: prefer`; default
  `require`, unchanged), jails exactly as today wherever the Landlock probe
  passes; where it fails the node runs **UNJAILED** and the run says so on
  every surface: a distinct `jail_degraded` event (`jail_mode`,
  `jail_reason`, `jail_declared_globs` in activity.jsonl and `--json`), a
  `⚠ WARNING:` line in the TUI/CLI, a `tracker diagnose` suggestion
  (`jail_degraded`), a `tracker doctor <pipeline>` warning per `prefer` node
  on a host without Landlock, `jail_degraded_nodes` + `nodes[].jail` in
  `run.json`, and `stats.jail: "degraded"` on the trace entry. Only the
  **host-capability** refusal degrades: malformed globs / bad `working_dir`
  (authoring) and `claude-code` / `acp` / unknown backends (the #275 hole)
  still refuse in both modes. In-process `Write`/`Edit`/`ApplyPatch` stay
  policy-bounded to the declared globs even when degraded, backed by the
  strongest symlink-safe resolver the host has (`openat2` on Linux 5.6–6.1,
  `os.Root` elsewhere — a pre-planted symlink cannot redirect a write or
  delete outside the anchor); the Bash subprocess is the only thing that
  loses its bound. A parallel node's `branch.<n>.writable_paths_mode`
  override is validated the same way. Any value other than
  exactly `require` or `prefer` is a load error naming the node.
  `FinalCommit` re-declares `writable_paths: .git/**, .ai/**` under `prefer`.

  **Security trade-off, stated plainly:** `prefer` turns a *guarantee* into
  *best-effort*. On a host without Landlock the node has exactly the write
  reach it had before #272 — the mode only makes the degradation loud and
  recorded. An author choosing `prefer` accepts that the mechanical guard may
  be absent on some runs and that the prompt / `commit_only` backstop is what
  remains; a `prefer` node must never be described as sandboxed. It also
  creates a mixed-fleet asymmetry (Linux CI enforces, macOS dev doesn't), so
  a scope escape reproduces only on the unjailed platform. Contract:
  `docs/superpowers/specs/2026-09-17-issue-648-writable-paths-prefer.md`.

- **`tracker -r` rewinds past a fail-closed terminal (#651).** After a
  strict-failure node (`Setup`, `CommitIfDirty`, ...) routed to
  `build_product`'s `AbortRun`, the checkpoint sat AT the terminal and a
  resume re-ran `exit 1` — "start a new run" was the only recovery. The
  engine now records fail-routing provenance on the target's per-node
  `gate_states` record (extending #650's `fallback_origin` with
  `fallback_origin_outcome/_reason/_kind`, for a `when ctx.outcome = fail`
  edge, `on_failure`/`fallback_target`, an exhausted retry's
  `fallback_retry_target`, or a goal gate's redirect; an ordinary advance
  clears it so a shared escalation node keeps the latest origin) and the node
  the run died at (`halted_at`; the terminal-halt paths now save a
  checkpoint).
  On resume, a run that halted at a fail-routed **dead end** (a designated
  `on_failure` / `fallback_target` sink, or a node whose only continuation is
  the exit — #654) rewinds to the origin:
  it and its downstream are un-completed, retry counters and one-shot
  fallback latches reset, and the failed step is retried with its cause
  presumably fixed. Emits `resume_rewound` (`edge_from`, `edge_to`,
  `cleared_nodes`, `rewind_reason`). The rewind is skipped with a warning
  when the origin is a human gate (its "No" was a decision) or a
  `parallel`/`subgraph`/manager-loop node (child work may be partially
  complete). `--resume-no-rewind` (`Config.ResumeExact`) keeps the old
  behavior; `--from <node>` (`Config.ResumeFrom`) re-enters at an explicit
  node the run reached, re-running it and everything downstream, and is
  refused with a clear error otherwise. Both fields are `omitempty`, so
  pre-#651 checkpoints load and resume unchanged. Additive API:
  `Config.ResumeFrom`, `Config.ResumeExact`, `pipeline.ResumePolicy` /
  `WithResumePolicy`, `StreamEvent.RewindReason`,
  `ActivityEntry.RewindReason`.
- **`${graph.workflow_dir}` now resolves for embedded built-ins.** A bare-name
  run (`tracker build_product`) or a library run with
  `Config.Source = SourceRef{Builtin: ...}` had no on-disk directory, so the
  attr was absent and a tool body sourcing `${graph.workflow_dir}/scripts/...`
  could not work. The loader now marks the graph `workflow_builtin = <name>`
  and `NewEngineFromGraph` materializes the built-in's embedded tree (the
  `.dip`, everything under `prompts/<name>/` and `scripts/<name>/`, and every
  directive-referenced sidecar) into `<workDir>/.tracker/workflow/<name>/`
  from the binary's own `go:embed` content, refreshed on every run and resume.
  The contract is `${graph.workflow_dir}/<relpath>` resolves a
  workflow-relative file; the concrete path is implementation-defined. The
  copy is under `.tracker/`, so the artifact-repo exclude keeps it out of
  commits and bundles; `validate` / `simulate` / `doctor` / `DescribeInputs`
  never materialize. Packed `.dipx` is unchanged and still fails loud
  (#430, #467) — sourcing from an unverified sibling dir is a supply-chain
  regression for a SHA-verified bundle, an objection that does not apply to
  embedded content. Library parity (#332): a `SourceRef{Path}` load now seeds
  `workflow_dir` to the file's directory exactly as the CLI does.
  `pipeline.SeedWorkflowDir`, `pipeline.MaterializeWorkflow`,
  `pipeline.MaterializeBuiltinWorkflowDir`, `pipeline.WorkflowDirectivePaths`
  (shared with `tracker init`).
- Fixture tests for every `build_product` tool script:
  `examples/scripts/build_product/<Name>_test.sh` (17 suites, ~500 checks)
  run each sidecar under POSIX `sh` in a throwaway workdir with PATH shims for
  `go`/`npm`/`make`/`golangci-lint` and assert exit codes, LAST-line routing
  markers, on-disk counters, budget `-gt`/`-ge` semantics, LLM-written-file
  tolerance and path-escape guards. `Setup_test.sh` also exercises the
  generated `verify.sh` / `ci-probe.sh` green-gate. Known defects the suites
  surfaced are pinned as `KNOWN-BUG` expectations rather than fixed here. All
  example script suites (these plus the adversarial-review ones) now run under
  `go test ./...` via `pipeline/example_scripts_test.go` and directly via
  `make test-scripts`.
- `docs/build-product-spec-prompt.md` — an authoring prompt for the `SPEC.md`
  a `build_product` run consumes, derived from what `SpecLint` / `ReadSpec` /
  `Decompose` actually check for. A drift test pins it to the SpecLint rule
  letters.
- `SpecLint` rule (i), advisory: evidence-cited under-specification findings
  (component without an interface, prose-only numeric parameter, <3
  assertable acceptance statements, un-phased feature, missing current-state
  in a non-empty repo). Warn-only by design — the spec-forge loop must never
  invent detail; the human decides at `ApprovePlan`.

### Changed

- **`build_product` test gate converged with tracker-runner's battle-tested
  fork** (tracker-runner #857/#873/#840/#598/#885), so the runner can switch
  back to the built-in:
  - **Deny-by-default oracle — `verify.sh` exits `3` NOT-YET-VERIFIABLE.**
    A suite counts as an oracle only on a POSITIVE executed-test count:
    Go `grep -c '^=== RUN'` on `go test -v` output (milestone scoping,
    reverse deps and the anchored `-skip` are unchanged), the jest / vitest /
    mocha / TAP reporter counts (max match; an unrecognized reporter is not
    an oracle), cargo's `test result: ok. N passed` summed across binaries,
    and a pytest run that collected something (exit 5 is neither green nor
    red). `go test` / `npm test` / `cargo test` exit 0 on an EMPTY suite, so
    greening on a manifest alone was a fail-open. In milestone mode a tree
    where nothing failed but no suite executed any test and no Makefile
    `ci`/`check`/`lint`/`test` target ran exits 3 (was: a `NOTE` + pass);
    `TestMilestone.sh` maps it to a distinct `tests-not-yet-verifiable`
    marker on outcome=success (the counter resets — not a red attempt) and
    the existing success edge routes it to `VerifyMilestone`, which decides
    whether the milestone legitimately needs no executable verification.
    `--final` (FinalBuild) stays red on no oracle unless the operator stamp
    `.ai/build/no-tests-ok` is present (the stamp now passes both modes);
    the #640 D7 zero-Go-test-files rule is unchanged.
  - **Python: manifest-free discovery + interpreter chain.** `test_*.py` /
    `*_test.py` anywhere (pruning `.git`, `.venv`, `venv`, `node_modules`,
    `__pycache__`, `site-packages`, `.ai`, `.tracker`, `vendor`, `testdata`)
    run from the tree root when no `pyproject.toml` stack exists — a
    milestone-1 greenfield with tests but no packaging is a real oracle.
    Runner: `.venv/bin/python -m pytest` → `venv/bin/python -m pytest` →
    PATH `pytest` → `uv run [--frozen] pytest` (`--frozen` computed before
    the chain so the uv branch never reads an unset variable under `set -u`).
    A manifest always attempts the run; a manifest-free suite runs only when
    a runner is importable (else not-yet-verifiable, never green).
    `known_failures` entries are deselected via `pytest -k "not (A or B)"`
    (entries with characters outside `[A-Za-z0-9_./:-]` are Go-only).
  - **Language-native lint gates are ADVISORY.** `ci-probe.sh`
    `run_language_native_gates` (go vet / golangci-lint / tsc / eslint /
    ruff / mypy / cargo fmt|clippy) still runs for every detected stack and
    prints its findings, but always returns 0 and ends with one `ADVISORY:`
    line on stderr when anything reported. A whole-tree `mypy` / `clippy` /
    `tsc` / `ruff check .` blocking a milestone drove the fix loop on style
    the milestone never touched; the milestone's tests are the acceptance
    oracle. A project that WANTS lint to gate declares a Makefile
    `ci`/`check`/`lint`/`test` target — that project-authored oracle still
    blocks (#640 D8: native gates still run in addition to it; the v1/v2
    golangci-lint hatch, `--new-from-rev` scoping and `-f` are unchanged).
    Superspec's phase gates (parity copies) inherit both changes; there a
    NOT-YET-VERIFIABLE verify is a gate FAILURE (no verifier to defer to),
    named in the report.
  - **Escalate sentinel is `__ROUTE_ESCALATE__`** (line-anchored, printed
    LAST; the `.dip` routes `endswith "__ROUTE_ESCALATE__"` — quoted, because
    dippin's condition lexer drops a bare value's leading `__`). The bare
    word `escalate` is too common in test output to be a routing token (#640
    A3 kept it exact by `endswith`; the sentinel removes the collision
    entirely). The human-readable `ESCALATE:` line is unchanged.
  - **Review panel:** `ReviewCodex` runs `gpt-5.6-sol` at `medium` effort
    with `max_turns: 40` (tracker-runner #353/#598 runaway cap, alongside the
    existing `$4` cost cap); `ReviewGemini` runs `gemini-2.5-flash`.
    `max_restarts: 200` is kept with the #885 rationale recorded in the
    `.dip` (a small value marks a fully-green multi-milestone build FAILED).
  - **Stack detection** drops a manifest that is still in the git index but
    deleted from the worktree (it was counted as a live stack).

- **build_product prompts: runner's TEST-SHAPE/golden rubric, VerifyMilestone
  severity tiers + not-yet-verifiable handling, FixMilestone full-session
  steps — from tracker-runner.** `VerifyMilestone.md` now describes the three
  TestMilestone terminal markers under the current scripts — `tests-pass`
  (a real oracle ran: positive executed-test count or the project's own CI
  target), `tests-not-yet-verifiable` (verify.sh exit 3, deny-by-default:
  STATUS:fail so the fix loop ADDS tests/packaging unless the done-when is
  genuinely verification-free), `__ROUTE_ESCALATE__` (replaces the bare
  `escalate` marker) — and states that language-native lint gates are
  advisory and never count as verification. `FixMilestone.md` tells the fixer
  that a not-yet-verifiable verdict is fixed by adding tests/packaging, not by
  touching product logic. `Implement.md` already carried the runner's
  TEST-VERIFIES-CONTRACT / TEST SHAPE / golden-file rubric and is unchanged.
- **`CLAUDE.md` is gotchas + pointers again; `docs/architecture/engine.md`
  is the engine spec.** The oversized Architecture Gotchas entries — checkpoint
  resume / restart scoping (#603, #643, #642, #650, #651, #654), strict failure
  edges and the failure cascade (#653, #644, #642, #650, #652),
  `writable_paths_mode` (#648) and the jail refusal (#642),
  `${graph.workflow_dir}` for embedded built-ins (#467, #430), declared inputs
  (#553, #555, #556), the activity-log / checkpoint threat model (#213, #559),
  and cost governance (#558, #639) — moved in full into `engine.md`, merged
  with the sections already there (one authoritative text per topic; the code
  was the tiebreak where the two disagreed, e.g. the resume rewind also
  requires a fail dead end, the checkpoint file is the secure-dir copy, and
  budget limits do read the `.dip` `defaults:` block). Each `CLAUDE.md` entry
  is now a ≤6-line rule + `file:function` anchors + link. Every issue
  reference and invariant is preserved; `docs/architecture/README.md` indexes
  the moved sections. The `build_product.dip` edge-routing rule now states the
  current gate split (`AbortRun` / `EscalateMilestone` / `EscalateVerification`
  / `EscalateReview`) instead of the pre-#640 two-gate sentence.

- **`build_product`'s shared shell now lives in
  `examples/scripts/build_product/lib/` and is sourced via
  `${graph.workflow_dir}`.** A pure refactor of the sidecar scripts, zero
  behavior change (the 17 fixture suites pass with identical assertions):
  `Setup.sh` no longer carries the `.ai/build/ci-probe.sh`, `verify.sh` and
  `iface-reachability-rubric.md` bodies as heredocs — they are `lib/`
  sidecars it copies into `.ai/build/` byte-for-byte (the runtime contract
  paths `sh .ai/build/verify.sh` / `. .ai/build/ci-probe.sh` are unchanged).
  The `.gitignore` seeding, the `.git/info/exclude` append that Setup,
  `CommitIfDirty` and `ContinueWithMoreTurns` each duplicated
  (`git_exclude_add`), the #351 `.tracker/` exclusion, the #298
  build-context seeding, the guarded attempt-counter idiom of
  `TestMilestone` / `CheckSpecForgeBudget` / `ContinueWithMoreTurns`
  (`bump_counter`) and the done-milestone count of `PickNextMilestone` /
  `MarkMilestoneDone` are one function each in `lib/gitignore.sh`,
  `lib/build-context.sh`, `lib/counters.sh`, `lib/milestones.sh`. Each
  sourcing script sets `LIB="${graph.workflow_dir}/scripts/build_product/lib"`
  and fails loud if the value is empty. `CheckReviewFixBudget` and the
  milestone header regexes are deliberately untouched (their fixes are
  tracked separately). The fixture suites share
  `examples/scripts/build_product/test_helpers.sh` (`stage_script` mirrors
  the engine's `${graph.workflow_dir}` expansion; toolchain PATH shims), and
  `Setup_test.sh` is split into orchestration checks plus
  `lib/gitignore_test.sh`, `lib/verify_test.sh`, `lib/ci-probe_test.sh`,
  which `make test-scripts` and `go test ./pipeline -run TestExampleScripts`
  now pick up (`scripts/*/lib/*_test.sh`). **Consequence for packed bundles:**
  because the scripts now reference `${graph.workflow_dir}`, a packed `.dipx`
  of `build_product` is refused before any node runs (the #430/#467
  fail-loud guard — a content-addressed bundle has no source directory to
  source `lib/` from). The supported forms are the embedded built-in
  (`tracker build_product`, which materializes the tree) and a
  `tracker init build_product` disk copy.
- **`tracker init <name>` copies the same sidecar set the engine
  materializes.** `pipeline.WorkflowFiles` (exported; previously the
  materializer's private `collectWorkflowFiles`) is the single definition of
  a built-in's tree — everything under `prompts/<name>/` and
  `scripts/<name>/` plus every directive-referenced file — so an init copy
  now includes the sourced `scripts/<name>/lib/` helpers no directive names
  and its `Setup.sh` resolves them through the disk `${graph.workflow_dir}`
  exactly as an embedded run does through the materialized copy. The shell
  fixture suites beside the scripts (`*_test.sh`, `test_helpers.sh`) are
  excluded from that set, so neither init nor the runtime materialization
  ships test fixtures into a user's project.
- **CLI load path no longer prints hint-severity dippin diagnostics.**
  `tracker run` / `validate` / `simulate` print dippin errors and warnings
  only, matching the validate/simulate "Validation Warnings" listing. Hints
  are advisory — notably DIP125's PATH probe cannot parse a `${graph.x}` /
  `${ctx.x}` placeholder and reports a bogus binary `-eu` for every tool
  node that interpolates one, which would otherwise precede every
  `build_product` run. `dippin lint <file>` still shows them.
- `examples/build_product.dip` decomposed into the sidecar layout the other
  examples use (#398 follow-up): its 15 agent prompts now live in
  `examples/prompts/build_product/<NodeID>.md` (`prompt_file:`) and its 17
  tool commands in `examples/scripts/build_product/<NodeID>.sh`
  (`command_file:`, POSIX sh run via `sh -c`). A pure move — every resolved
  node body is byte-identical to the inline version, verified by a
  disk-vs-embed parity test. `build_product_with_superspec.dip`'s `SpecLint`
  node now loads the same `prompts/build_product/SpecLint.md`, so the
  cross-workflow prompt parity (#307) holds by construction; the rest of
  superspec stays inline. The sidecar dirs are embedded alongside the
  `.dip`, so `tracker build_product` outside the repo is unchanged.
- `examples/ask_and_execute.dip` and `examples/build_product_with_superspec.dip`
  decomposed the same way (#646 prerequisite): ask_and_execute's 9 agent
  prompts → `examples/prompts/ask_and_execute/<NodeID>.md`, its 5 tool
  commands → `examples/scripts/ask_and_execute/<NodeID>.sh`; superspec's 22
  prompts → `examples/prompts/build_product_with_superspec/<NodeID>.md`, its
  15 commands → `examples/scripts/build_product_with_superspec/<NodeID>.sh`.
  Superspec's `SpecLint` keeps loading the shared
  `prompts/build_product/SpecLint.md` (#307 parity unchanged). Pure moves —
  the resolved IR of each workflow (every node attr, every edge) is
  byte-identical before and after, checked by dumping and diffing; the four
  sidecar dirs are added to the `go:embed` list so the embedded built-ins and
  `tracker init` carry them. No built-in keeps inline bodies any more.
- Embedded built-in workflows now resolve `prompt_file` / `command_file` /
  `system_prompt_file` / `prompt_include` (and the `defaults` prompt cascade
  files) from the binary's embed FS instead of the process cwd, so a
  built-in can use the same sidecar layout as the rest of `examples/`.
  New seam: `pipeline.ResolveFileDirectivesFS` (an `fs.FS` mirror of
  dippin's disk resolver — a stopgap until dippin ships one upstream, pinned
  by a parity test), `pipeline.LoadDippinWorkflowFS`, and
  `tracker.EmbeddedWorkflowFS()` (#398 follow-up). Library callers anchor a
  source explicitly with the new `tracker.SourceRef{Path, Builtin}`:
  `Config.Source`, `WithSource` (new variadic option on `Simulate`,
  `EstimateRun`, `DescribeInputs`) and `WithValidateSource`; `ResolveSource`
  now fills `WorkflowInfo.Path` for a filesystem hit and `WorkflowInfo.Ref()`
  yields the ref to pass on, so a `tracker init` copy — edited sidecars
  included — resolves next to its `.dip` from any cwd, and a built-in
  resolves from the embed FS. An un-anchored source keeps working: text
  byte-identical to a built-in is treated as that built-in (last resort),
  otherwise directives resolve relative to cwd as before. `transport/chatops`
  and the CLI's `simulate` / `estimate` pass the ref.
- `tracker init <name>` now also copies every sidecar the built-in's `*_file`
  directives reference (derived from the parsed workflow, so
  `build_product_with_superspec` gets the `prompts/build_product/SpecLint.md`
  it shares) next to the `.dip`, refusing to overwrite any of them, so the
  copied workflow loads from disk unchanged.
- `tracker doctor <file.dip>` resolves the file's `*_file` directives relative
  to the file's own directory rather than cwd (a sidecar-layout example
  checked from another directory no longer fails to parse), and accepts a bare
  built-in name (`tracker doctor build_product`).

### Fixed

- **Every human gate's `abandon` now ends the run `fail`, uniformly.** In
  `build_product`, `OperatorDecision`, `EscalateMilestone` and `EscalateReview`
  routed `abandon` straight to `Done`, which ends the run `success` (the gate's
  own outcome is success and `Done` is the exit) — an abandoned build reported
  as shipped; only the new `EscalateVerification` reached the `AbortRun` fail
  terminal. All four now route `abandon -> AbortRun` (exit 1 + single edge to
  `Done` = strict-failure halt, run ends `fail`, nothing shipped), as do
  `ask_and_execute`'s and `build_product_with_superspec`'s `EscalateToHuman`.
  `AbortRun`'s notice is now generic ("a workflow step failed, or the build was
  abandoned at a human gate"). `EscalateReview`'s prompt no longer lists
  ReadSpec/Decompose/FinalBuild/FinalSpecCheck as entry points (those go to
  `AbortRun` / `EscalateVerification` since the gate split); its only entries
  are `CheckReviewFixBudget` exhausted and `FinalCommit`'s fallback. Sims drive
  each gate's `abandon` on the real graphs and assert `fail` with no
  `FinalCommit`. Docs: the website workflow diagram/gate bullets, README stamp
  routing, CLAUDE.md edge-routing rule, and `docs/architecture/artifacts.md`'s
  activity-log location (the live file is `SecureActivityLogPath`; the artifact
  copy is the close-time snapshot) and circuit-breaker link.

- **`build_product`: unattended agent failures no longer ship via the accept
  gate.** Every non-mechanical failure — `ReadSpec`/`Decompose` fail (nothing
  built yet), `FinalBuild` red, `FinalSpecCheck` fail, a reviewer /
  `CheckReviewsComplete` failing, `SynthesizeReviews`/`ApplyReviewFixes`
  catch-alls — routed to `EscalateReview`, whose `default: accept`
  (`override: true`) under `--auto-approve` ran Cleanup -> FinalCommit and
  ended the run `validation_overridden` with a red, unreviewed or EMPTY build
  behind it (the gate's own prompt said "do NOT accept a red FinalBuild", but
  auto-approve did). Pre-build agent failures now abort at the `AbortRun`
  terminal like #640 A2's mechanical failures; post-build red/unverified
  cases route to a new `EscalateVerification` gate (`mode: freeform`,
  `default: abandon` -> `AbortRun`, run ends `fail`; `retry` ->
  `ResetReviewBudget` -> `Decompose`; `accept` -> `Cleanup` with
  `override: true`, an audited override). `EscalateReview` (default `accept`)
  is kept for the ONE case it was designed for: the fix pass succeeded but
  the re-review budget is exhausted (`CheckReviewFixBudget` fail) — a green
  build reviewers still object to, where accepting unattended is a legitimate
  operator call; `FinalCommit`'s `fallback_target` stays there too (green +
  spec-checked, only the commit failed). Side effect on the #643 loop scopes:
  with `ReadSpec` no longer bypassing `Decompose`, the two re-plan edges
  (`ApprovePlan adjust`, `ResetReviewBudget retry`) are now back edges and
  `Decompose` heads an outermost re-plan loop enclosing the milestone loop,
  so a re-plan starts a fresh milestone restart count. Pinned by
  `TestBuildProductUnattendedAgentFailuresNeverShip` (every case ends `fail`
  with `Cleanup`/`FinalCommit` never run) and
  `TestBuildProductReviewBudgetExhaustedStillAccepts` (documented accept
  behaviour preserved).
- **`build_product` operator stamps are now documented where the scripts said
  they were.** `verify.sh --final` told the operator the `.ai/build/no-tests-ok`
  opt-out was "documented in the EscalateReview gate / workflow README", but
  neither mentioned it. README (`Operator stamps (build_product)`), the site's
  workflows page and the `EscalateReview` gate prompt now document both
  `.ai/build/allow-dirty` (dirty-tree preflight opt-out) and
  `.ai/build/no-tests-ok` (ship-gate opt-out; must pre-date the run or it is
  flagged as agent-created), and `verify.sh` points at the exact heading.
  `Setup`'s dirty-tree preflight no longer claims checkpoint commits use
  `git add -A` — they stage all tracked changes and untracked files except
  detected binaries and secret-looking files. Also: the pre-commit hook's
  `gotest` wrapper now drops the `GIT_AUTHOR_*` / `GIT_COMMITTER_*` idents
  `git commit` exports into hooks — they overrode the workflow scripts'
  explicit commit identity and made the `CommitIfDirty` / `CommitScaffold` /
  `CaptureAndTest` script tests fail on every hooked commit.
- **Freeform human gates ignored `default:` unattended.** The dippin adapter
  stores a gate's `default:` as `default_choice`, but freeform mode read only
  the bare `default` attr, so `--auto-approve` (and timeouts) took the FIRST
  edge label on every `.dip` freeform gate regardless of the declared
  default; workflows compensated by ordering labels. `executeFreeform` now
  resolves via `HumanConfig().DefaultChoice` (`default_choice` first, then
  `default`). Regression test pins both spellings under the interviewer
  `--auto-approve` wires.

- **Failure-cascade halt parity and resume replay (#653 follow-up).** Cascade
  step 5 (a failed node whose guards all missed and whose `fallback_target` /
  `on_failure` resolved nothing, or whose one-shot fallback was already
  consumed) is now the same terminal halt as strict failure: in-flight work is
  preserved first, a reason-carrying `stage_failed` names the consumed
  fallback when latched, `halted_at` is persisted for resume, and the run
  returns an `OutcomeFail` result whose error still carries the `no matching
  edges` diagnostic — previously it was a bare error with no checkpoint save,
  no WIP preservation and `HaltedAt=""`. The pure strict-failure fallback
  (#295) now also emits `decision_edge` with `edge_priority = "fallback"` and
  records the hop in `edge_selections`; without it, a resume that re-walked
  the completed origin re-ran edge selection and took the unconditional edge,
  silently skipping the fallback.
- **Resume rewinds only from true dead ends; kind-aware origin copy (#654).**
  `tracker -r` auto-rewound whenever the halted node had been reached by
  fail-routing, so `Test -> Fix when fail`, `Fix -> Test`, and a transient
  `Fix` death re-ran `Test` before `Fix`. The rewind now requires the halted
  node to be a dead end — one whose only continuation is the exit (no
  outgoing edges, or every edge leads to the exit node, e.g. `AbortRun -> Done`);
  a declared fallback sink with real onward routing (`EscalateMilestone`) is
  not one. Anything else resumes at the halted node in place
  (`--from` is unchanged). The terminal halt message and `tracker diagnose`
  now say HOW a node was reached: `routed from "Setup" via fail edge` for an
  authored `when ctx.outcome = fail` edge, `reached from "X" failure` for a
  fallback; `FallbackOrigin(id)`'s #650 hiding contract is unchanged (new
  kind-aware `Checkpoint.FailRouteOrigin`). Additive API:
  `NodeFailure.ReachedVia`.

- **A failed node whose conditional edges all miss now runs the failure
  cascade instead of dead-stopping (#653).** `Build -> Done when ctx.outcome =
  success` with `defaults.on_failure: Cleanup` halted with `no matching edges`
  on a failed Build: `checkStrictFailure` returned early for any node with a
  conditional edge, so node `fallback_target` and graph `on_failure` were never
  consulted. `advanceToNextNode` now runs dippin's documented order (`docs/
  edges.md` § Failure Handling) on that shape — matching `when`/`on fail` edge →
  node `fallback_target` / `fallback_retry_target` → `defaults.on_failure` →
  halt — reusing the #642 one-shot latch, the #650 self-target guard and
  `FallbackOrigin`, WIP preservation, and recording the hop as an edge selection
  for resume. The hop emits `conditional_fallthrough` (with the missed guards)
  and `decision_edge` with the new `edge_priority = "fallback"`
  (`pipeline.EdgePriorityFallback`, additive); `tracker diagnose` phrases it as
  the failure cascade. The section-level `else ->` default stays success-side
  only (#649), and the pure strict-failure rule (all edges unconditional) is
  unchanged.

- **Self-targeting graph fallback is a no-op (#650).** A graph-level
  `on_failure` that resolves to the failing node itself (build_product's
  `AbortRun` terminal, whose `exit 1` is the abort signal) no longer routes
  the node back into itself: `findFallbackTarget` skips a self-target, and
  `fallback_retry_target` gets the same guard in `handleRetryExhausted`. The
  terminal runs exactly once, consumes no one-shot latch, emits no spurious
  `fallback_latched` "would loop forever", and the run halts as a plain
  strict failure. A node *reached* via a fallback now records its origin on
  the checkpoint (`GateState.FallbackOrigin`, `fallback_origin`; cleared
  on ordinary entry, so a shared escalation node reached by a `when fail`
  edge never reports a stale origin) so the
  terminal `stage_failed` / CLI error read `node "AbortRun" (reached from
  "Setup" failure) failed …` and `tracker diagnose` prints `Reached from:`
  (`NodeFailure.ReachedFrom`, additive). A failing node with **no** outgoing
  edges is now a recognized abort terminal: `checkStrictFailure` runs before
  the no-outgoing-edges invariant, so the #302 WIP preservation and the
  reason-carrying `stage_failed` fire instead of an invariant error (a
  *success* outcome with no edges is still the invariant error).
- **Tool nodes carry a failure reason on non-zero exit (#652).** The tool
  handler sets `Outcome.FailureReason = "exit <code>: <last 3 lines of
  stderr, ≤512 bytes>"` (stdout tail when stderr is empty; bare `exit <code>`
  when both are), which #642's `failureReasonErr` already attaches to every
  `stage_failed` → activity-log `error` → TUI `FAILED:` line → `tracker
  diagnose`. `ctx.tool_stdout` / `ctx.tool_stderr` capture is unchanged.
  Diagnose no longer reports "No error details captured" for a tool node
  that exited non-zero, and it now counts one attempt per `stage_started`
  (the engine's second `stage_failed` for a strict-failure route/halt on the
  same attempt no longer reads as "Failed 2 times with identical errors").
- **Section-level `else -> Node` is now honored at run time (#649).** dippin's
  `edges` block may end with one `else -> <node>` default
  (`ir.Workflow.ElseTarget`); `dippin simulate` routed a node whose guards
  all missed (and which had no unconditional edge of its own) to that target,
  but tracker's adapter never read the field, so the same node in a real run
  hit the no-matching-edge halt — `simulate` and `run` diverged on the exact
  case `else` exists for. The adapter now stores it as `Graph.ElseTarget`
  (graph-level, not a synthesized edge, so edge listings and coverage show
  only what the author wrote) and `selectEdge` consults it after
  condition/label/suggested selection fails and before the halt. The rule
  mirrors dippin's `resolveConditionalNext` and its documented
  **success-side-only** contract: a `fail` outcome never routes via `else`
  (it still halts, and the strict-failure rule is untouched); edge-less nodes
  are never covered, and parallel branch targets are never routed by else at
  run time (they run inside `ParallelHandler`). Every engine graph walk —
  `clearDownstream`, `downstreamNodes`, the #643 restart-scope dominance and
  back-edge detection — follows the else route, so an else-only target is
  cleared by an upstream restart and its next else hop is a fresh visit, not
  a spurious `loop_restart`. The hop emits `decision_edge`
  and `conditional_fallthrough` with the new additive `edge_priority: "else"`
  (`pipeline.EdgePriorityElse`), which `tracker diagnose` explains as "took
  the section-level `else -> X` default". `tracker simulate` and the
  variable-availability validator follow the else route in their
  reachability walks. A fixture round-trip (`pipeline/testdata/else_target.dip`)
  asserts `dippin simulate` and the engine walk the same node path.
- **sibling pipelines (#646 items 1, 4, 6, 7, 8, 9, 10, 11, 12):** the
  `#640`-class shell bugs in the other shipped workflows' `command_file`
  sidecars. dippin runs them via `sh -c` (dash on Linux CI), so every fix
  is proven under both `dash` and macOS `sh` by new fixture suites
  (`examples/scripts/<workflow>/*_test.sh`, run by `make test-scripts` /
  `go test ./pipeline`; `TEST_SH=dash` selects the shell).
  - *1 adversarial-review* — `compute_diff`/`merge_findings`/`adjudicate`/
    `rank_and_filter`/`fail_closed` dropped `set -o pipefail` (dash:
    `Illegal option`, rc 2 before any work — every tool node in the subgraph,
    including the `on_failure` sink, was dead on Linux). Nothing relied on
    it (each jq pipeline writes a file and is checked). The existing
    `rank_and_filter_test.sh` now runs the gate with `sh` as production
    does, and a new `node_scripts_test.sh` covers the other four.
  - *4 dotpowers × 7* (`dotpowers`, `-auto`, `-simple`, `-simple-auto`,
    `test-kitchen`, `scenario-testing`, `kitchen-sink`) —
    `MarkTaskComplete`/`PickNextTask` anchor on `task-N:` so completing
    task-1 no longer flips task-10..19 to `[x]` and picking never re-selects
    a finished task; a missing/empty `plan.md` is a loud `no_tasks_found`
    (routes to HumanHelp/AutoRecover), not `[: Illegal number` →
    `all_complete` → reviews → ship. The seven byte-identical script sets
    now source one implementation from `examples/scripts/dotpowers/lib/`
    (`tasks.sh`, `counters.sh`, `validate.sh`) via `${graph.workflow_dir}`
    (seeded for these disk loads by `pipeline.SeedWorkflowDir`); a Go drift
    guard (`TestExampleScriptCopiesStayIdentical`) keeps the per-workflow
    wrappers — and the still-duplicated megaplan / ralph-loop helpers —
    byte-identical. Consequences: the seven must be moved together with
    `scripts/dotpowers/lib/` (each `.dip` header says so, and a wrapper
    fails loud naming the missing lib), and a packed `.dipx` of any of them
    now refuses at the first tool node (`${graph.workflow_dir}` is
    unsupported for packed workflows — the #430 guard) where it previously
    ran. `MarkTaskComplete` fails loud (exit 1) when `current_task_id.txt`
    names a task with no `- [ ] task-N:` line — the old silent no-op let
    PickNextTask re-pick the same task forever. The seven `.dip`s also gain
    `ValidateBuild -> HumanHelp` (`AutoRecover` in the headless variants)
    `when ctx.tool_stdout endswith validation-unknown`, so "no build
    system" costs zero agent rework runs (VerifyTestsFinal stays the hard
    ship-gate fail), and `ValidateBuild`/`VerifyTestsFinal` timeouts go
    2m → 5m since they now run every stack
    (`TestDotpowersFamilyValidateBuildRouting` /
    `TestDotpowersFamilyRunScenariosRoutesOnLastLine` pin the routing).
  - *6 megaplan, megaplan_quality* — `DetermineSprintId`/`SyncLedger`
    replaced `$((10#$last + 1))` (dash: `expecting EOF`, rc 2 on every
    sprint after 001; `008`/`009` invalid octal everywhere) with an awk
    decimal parse; blank ledger rows are skipped, the highest id wins
    numerically and a non-numeric ledger id fails loud.
  - *7 sprint_exec `ValidateBuild`, semport_thematic `CheckCompletion`* —
    `rg` → `grep` (an absent ripgrep made the gate false and reported
    `validation-pass-swift` / `COMPLETE` on a broken or unchecked tree);
    `validation-pass-no-known-build-system` is now a failure; a red `swift
    build` is a failure with its log shown; a missing thematic spec is
    `INCOMPLETE`. semport_thematic's `target_name`/`source_ref`/
    `target_module` environment contract is documented in the `.dip` header
    and each script fails with a clear message when one is unset.
  - *8 dotpowers-family `ValidateBuild`/`VerifyTestsFinal`* — every detected
    stack runs (the first-match chain skipped the rest of a polyglot); a
    red `go vet`/`ruff`/`mypy`/`eslint`/`biome`/`clippy` is a FAIL, never
    `*-skipped`; eslint/biome/mypy run when configured (a missing config is
    a NOTE); no known build system is exit 1 (routes to CheckReworkBudget)
    instead of `validation-unknown` exit 0 → reviews → CreatePR.
  - *9 counter guards* — `CheckImplementBudget`/`CheckReworkBudget`/
    `ValidatePlanFormat` (dotpowers family, via `lib/counters.sh`),
    `ralph-loop`/`fix-tracker-visibility`/`adaptive-ralph-stream`
    `IncrementCounter`+`CheckBudget`+`CheckVelocity`, and
    `adversarial-review/adjudicate.sh`'s round counter treat a
    non-numeric file as 0 instead of a dash `Illegal number` abort.
  - *10 ralph-loop / fix-tracker-visibility / adaptive-ralph-stream
    `CheckCompletion`* — `RALPH_COMPLETE` counts only when the LAST
    non-blank line of the append-only log contains it (the prompt's
    contract; containment, since the models print it quoted/bold/with a
    suffix); a line quoting the instruction mid-log no longer ends the loop.
    `RalphHaiku.md` now states the "final line, alone" contract.
  - *11* — `kitchen-sink`/`scenario-testing` `RunScenarios`: zero scenario
    files is a failure marker (`scenarios_fail_none_found` /
    `scenarios_fail`), and the `.dip` edges match the marker with `endswith`
    (the `=` comparison never matched once a scenario printed a log line).
    `parallel-ralph-dev/ObjectiveGates` captures each gate's output to
    `.ai/gates/<gate>.log` and echoes a red gate's tail to stderr (stdout
    stays the bare marker) instead of `2>/dev/null`, and diffs the TODO gate
    against the base `CreateBranches` records in `.ai/base-ref.txt`
    (fallback `origin/HEAD`, then `main`, else a WARN) rather than assuming
    `main`. `semport` `TryBuild`/`VerifyBuild`/`LoadErrors` and
    `semport_thematic/BuildGate` log to `.ai/semport/` in the workdir (a
    fixed `/tmp/*.log` was shared across concurrent runs); `VerifyBuild`
    computes the error count outside the `|| { }` so a red build with zero
    `error:` lines still prints `STILL_FAILING` under `set -e`.
  - *12 semport `LoadErrors`* — `grep -c … || echo 0` (printed `0\n0`) →
    `|| true`; a missing build log fails loud.
  - Not applicable: the #640 C2/C3/C4 `.gitignore` seed fixes — no sibling
    `scripts/` file writes `.gitignore` (only the `ask_and_execute` /
    superspec `.dip` bodies do, tracked separately under #646 items 2/3/5).
- **`ask_and_execute` — every candidate is captured and tested, the winner is
  parsed from a contract line, and no mechanical failure can reach the
  accept gate (#646 items 2, 3).**
  - `CaptureAndTest` ran `go build && go test` / `npm test` bare under
    `set -eu`, so the first red candidate aborted the node: no `.test` log
    for the rest, empty results, and the "TESTS FAIL (exit=N)" branch was
    unreachable. Each runner (go / npm / pytest / cargo) is now wrapped
    `|| TEST_EXIT=$?`, every candidate gets a diff + test log, and the node
    fails only when NO candidate is usable (all red, empty, or missing) —
    printing the exact `all-candidates-red` marker, which routes to a new
    `AllCandidatesRed` human gate whose unattended default is **abort**
    (`critique-anyway` is the opt-in). Diffs are taken against the fork sha
    `SetupWorktrees` now records in `.ai/candidates/base-sha` (merge-base
    fallback) — `git rev-parse --abbrev-ref HEAD` was `HEAD` on a detached
    checkout, which made every diff empty. Uncommitted candidate work is
    checkpointed on its `impl/<name>` branch (explicit identity, unsigned,
    fixed message, hooks honoured — never `--no-verify`; a rejected commit
    leaves the work STAGED so `git diff <base>` still shows it, new files
    included, and the hook's own output lands on the result line) so the
    branch `ApplyWinner` merges carries it. An empty diff is a red
    candidate.
  - `ApplyWinner` parsed the winner with `grep -iA1 winner | grep -ioE
    'claude|codex|gemini' | head -1`, so a selection like
    `## Winner / **gemini** / … beat codex …` merged **codex**. The
    `SelectWinner` prompt now mandates a `WINNER: <claude|codex|gemini>` line
    as the LAST line of `.ai/decisions/selection.md`; the script reads ONLY
    `WINNER:` lines (markdown decoration tolerated, prose never parsed) and
    exits 1 with nothing merged when the line is missing, names anything but
    exactly one candidate, or when several `WINNER:` lines disagree. The
    merge is `--no-ff` (always a real merge commit); a conflict aborts the
    merge and leaves every worktree/branch in place. Teardown happens only
    AFTER the winner is merged; loser branches are deleted with a log line
    and the candidate diffs/test logs in `.ai/candidates/` are kept as the
    decision record.
  - `SetupWorktrees` no longer `git branch -D`s a previous run's unmerged
    `impl/*` branch: merged → deleted with a log line, unmerged → renamed
    `impl/<name>-abandoned-<sha>`; a commitless repo fails loud.
    `FinalBuild` counts worktrees with the anchored `^worktree ` and only
    the three ACTIVE `impl/*` names fail its branch check (an abandoned one
    is a NOTE); a red build/test is a failure without a marker.
  - Routing (#640 A2 applied): the graph-level `on_failure` is a new
    fail-closed `AbortRun` terminal (exit 1 → run ends `fail`), and every
    pre-merge mechanical tool node routes `when ctx.outcome = fail` to it —
    the old `on_failure: EscalateToHuman` sent any unrouted failure to the
    "accept → CommitFinal" gate, which under `--auto-approve` shipped
    whatever the tree held. `EscalateToHuman` (red `FinalBuild` / failed
    `FinalVerify`) now defaults to **abandon**, listed first, so a red final
    build never ships unattended; `accept` is an audited `override: true`
    edge. `SetupWorkspace` commits its `.ai/` ignore rule (by name, only when
    that is the file's sole change) so a candidate editing `.gitignore`
    cannot fake a merge conflict. `CaptureAndTest`'s edges are exact-marker
    (`endswith`) with the terminal as the unconditional fallback.
  - `SetupWorkspace` seeds `.ai/` append-if-absent (no newline glue, no
    `sort -u` reordering — the #640 C2/C3 class) and excludes `.tracker/`
    via the LOCAL `info/exclude` using a byte-identical copy of
    build_product's `lib/gitignore.sh` under `scripts/ask_and_execute/lib/`
    (materialization ships only a built-in's own `scripts/` tree);
    `lib/parity_test.sh` fails if the copy drifts. Fixture suites
    (`*_test.sh`, bash + dash) cover every script, and engine sims
    (`pipeline/ask_and_execute_routing_646_test.go`) + the dippin
    `.test.json` scenarios pin the routing.
- **`build_product_with_superspec` — the happy path is reachable: committed
  scaffold, per-stream traceability overlays, a real merge-conflict route,
  build_product's green-gate, gated `test_ref`, fail-closed routing (#646
  item 5).**
  - (a) Stream worktrees forked at `HEAD` could not see `SPEC.md`
    (input-supplied), `docs/traceability.yaml` or the execution plan (under
    the gitignored `.ai/`), and the first phase merge died on "untracked
    working tree files would be overwritten" while its `git merge --abort`
    exited 128. A new `CommitScaffold` tool node (after `ApprovePlan`
    approve) commits `SPEC.md`, `docs/execution-plan.md` (the plan's new,
    committed path — `BuildPlan` writes it there and every stream reads it
    there) and `docs/traceability.yaml` BY NAME (never `git add -A`);
    `SetupPhaseNWorktrees` refuses to fork until they are at `HEAD`.
  - (b) `docs/traceability.yaml` is now a FLAT matrix — one
    `ID: {status, impl_ref, test_ref, note}` line per requirement (nested
    YAML is rejected at `CommitScaffold`). Parallel streams never edit it:
    each writes `docs/traceability.<stream>.yaml` holding only its IDs, and
    each phase merge folds the overlays into the master mechanically
    (`lib/traceability.sh`: overlay line wins by ID, an unknown ID is
    appended with a WARNING on stdout, a same-phase clash — two streams
    tracing one ID — is a merge FAILURE with the master untouched, overlays
    are `git rm`'d and the result committed) — no add/add conflict on one
    shared file. The fold runs BEFORE teardown, so a malformed overlay or a
    hook-rejected fold commit fails with every worktree/branch still in
    place for `retry`. `StreamD` (sequential, main tree) edits the master in
    place.
  - (c) A conflicting phase merge now `git merge --abort || true`s, prints
    the conflicting paths, leaves EVERY stream worktree/branch in place
    (teardown is all-or-nothing, after the last stream merges) and routes
    `when ctx.outcome = fail` to a new `MergeConflict` human gate whose
    unattended default is **abandon** (→ `AbortRun`); `retry` (after a
    by-hand resolution in the workdir) goes through `RetryMerge`, which
    prints the exact `retry-merge-phase<N>` marker for the phase the failed
    merge recorded, re-entering that phase's merge — branches already in
    `HEAD` are skipped. The old fail edge went to the accept gate.
  - (d) `Setup` excludes `.tracker/` via the LOCAL `info/exclude` and seeds
    `.gitignore` append-if-absent (no glue, no `sort -u`, anchored `/build/`)
    with byte-identical copies of build_product's `lib/gitignore.sh`,
    `lib/verify.sh` and `lib/ci-probe.sh` under
    `scripts/build_product_with_superspec/lib/` (materialization ships only a
    built-in's own `scripts/` tree, so the shared shell is copied, not
    sourced across workflows); `lib/parity_test.sh` fails the suite if any
    copy drifts. `Setup` also requires a git repo and resets per-run gate
    state.
  - (e) `SetupPhaseNWorktrees` no longer `git branch -D`s a previous run's
    unmerged `build/<stream>` branch: merged → deleted with a log line,
    unmerged → renamed `build/<stream>-abandoned-<sha>` (reported by
    `FinalGates` as a NOTE, not a failure). It records the phase base sha
    (`.ai/build/milestone-start-sha`) the phase gate scopes its Go tests and
    `--new-from-rev` lint against; the merge leaves it alone and a PASSING
    gate advances it to `HEAD` (advancing it in the merge would have made the
    gate see zero changed files and lint nothing).
  - (f) Every gate (`GatePhase1/2/4`, `GateStreamD`, `FinalGates`) first
    re-emits `.ai/build/verify.sh` + `ci-probe.sh` from the sidecar
    (`lib/gate-integrity.sh`, a parity-pinned copy of build_product's #640
    D6 defense — a WARNING names a file the fix agents rewrote), then runs
    the shared `lib/gates.sh` runner over `verify.sh` — every stack anywhere in
    the tree (go.work / go.mod / package.json / pyproject.toml / Cargo.toml),
    each in its own directory, plus the Makefile target AND language-native
    gates — replacing the pre-#305 first-match `if pyproject/elif go.mod`
    chains that had no npm/cargo, inverted order and let a Node/Rust project
    pass with zero tests. `FinalGates` runs `--final` (whole tree,
    `-count=1`, zero Go tests = FAIL). `NULL_TEST` is now GATED: an
    implemented requirement with `test_ref: null` fails unless waived in
    `docs/traceability-waivers.txt` (`<ID>  <reason>`; waivers are listed
    in the report and the `TraceabilityAudit` is told to challenge each);
    counts are exact (`grep -c … || echo 0` printed `0\n0`); leftover
    unmerged overlays fail; `gocyclo -over 10` is a WARNING again (its exit
    1 under `set -e` used to kill the node); the worktree count is anchored
    (`^worktree `) and only the ACTIVE `build/stream-?` names fail the
    branch check. Coverage (QG-3) and gold-dataset (QG-7) sections are
    report-only evidence.
  - Routing (#640 A2 applied): the graph-level `on_failure` is a new
    fail-closed `AbortRun` terminal and `Setup`, `CommitScaffold`, every
    `SetupPhaseNWorktrees` and `Cleanup` route `when ctx.outcome = fail` to
    it; the phase merges route to `MergeConflict` with the terminal as the
    unconditional fallback. The old `on_failure: EscalateToHuman` sent any
    unrouted failure — a stream agent dying mid-phase included — to the
    "accept → Cleanup → FinalCommit" gate, which under `--auto-approve`
    shipped whatever the tree held. `EscalateToHuman` (SpecLint / reviewers /
    FinalGates / TraceabilityAudit failing) now defaults to **abandon**, listed
    first — the freeform gate path takes the first label under
    `--auto-approve` — so red final gates never ship unattended; `accept`
    stays an audited `override: true` edge. `CommitScaffold` commits with an
    explicit pathspec so a pre-staged operator file is never swept in;
    `Setup` clears `.ai/milestones/known_failures` left by a prior
    build_product run. Fixture suites (bash + dash) cover
    `Setup`, `CommitScaffold`, the worktree/merge/retry/gate/final-gate
    scripts and the lib helpers; engine sims
    (`pipeline/superspec_routing_646_test.go`) and the dippin `.test.json`
    scenarios pin the routing; the init copy is proven to source its lib
    via `${graph.workflow_dir}` (`TestExecuteInitCopySourcesLibForDecomposedBuiltins`).

- **build_product routing (#640 A1–A6, D11):** the shipped workflow could
  ship nothing, ship a broken tree, or loop to the engine ceiling — all at
  the `.dip` routing layer.
  - *A1* — `PickNextMilestone -> Implement` is guarded by `ctx.outcome =
    success` (and the fail edge is declared first). An exit-1 pick (no
    milestone headers, extraction failure, missing `.ai/build`) used to
    route to Implement on an empty `current.md` because its stdout merely
    lacked `all-done`; a malformed plan is a mechanical failure, so it now
    aborts the run (`AbortRun`, below) — no gate option fits it.
  - *A2* — the graph-level `on_failure: EscalateReview` turned every
    strict-failure tool node (Setup, CommitIfDirty, MarkMilestoneDone,
    ClearStaleReviews, ResetReviewBudget, Cleanup — and the fail-closed
    `SpecForgeFailed` terminal) into a route to the post-build accept gate,
    whose unattended default is `accept -> Cleanup -> FinalCommit -> Done`
    ("SPEC.md not found" shipped as `validation_overridden`). Those nodes now
    route `when ctx.outcome = fail` to a new `AbortRun` tool terminal (exit 1
    + single edge to Done = strict-failure halt; the run ends `fail` in every
    mode) and `on_failure` points at that terminal as a fail-closed backstop.
    `EscalateReview` and `EscalateMilestone` now interpolate
    `${ctx.tool_stdout}` / `${ctx.tool_stderr}` / `${ctx.last_response}` and
    their copy no longer claims a post-build review flagged problems.
  - *A3* — routing markers (`all-done`, `outputs-present` / `-missing`,
    `escalate`) are matched with `endswith` (the scripts print them last with
    no trailing newline) instead of `contains` over the 64KB output tail; a
    package or log line containing `escalate` no longer skips the fix loop.
  - *A4* — new `CheckVerifyFailBudget` tool node on the `VerifyMilestone`
    fail path caps verify-driven fixes at 3 (`.ai/milestones/
    verify_fail_attempts`, gate-before-work `-gt 3`, `lib/counters.sh`
    numeric guard) then escalates; previously the loop ran to the engine
    ceiling because `fix_attempts` resets on every green test run.
  - *A5* — `FixMilestone`'s edges are exhaustive on outcome (`fail` /
    `success` to TestMilestone, `verified_green` to CommitIfDirty); the
    unconditional duplicate of the conditional loop edge is gone.
  - *A6* — `EscalateMilestone`'s unattended `mark done` default carries
    `override: true`, so an `--auto-approve` run that marks a red milestone
    done completes `validation_overridden` with an `EventValidationOverridden`
    audit record instead of a clean `success`.
  - *D11 / E10* — `FinalSpecCheck.md`'s `.ai/build/` allowlist names every
    file the workflow writes (`verify.sh`, `declared-files.*`,
    `scoped-milestones.md`, `milestone-start-sha`, `spec_forge_attempts`,
    …), and the `EscalateMilestone` "Verify currently" block is labelled
    honestly as the most recent tool output.
  - Fixture suite `CheckVerifyFailBudget_test.sh` and engine sims on the real
    graph (`pipeline/build_product_routing_640_test.go`) pin each item.
- **Word conjunctions in edge conditions (`a != x and b != y`) now route
  correctly** (#647). Tracker's condition parser split only on `&&` / `||`,
  but dippin's grammar spells conjunctions as `and` / `or` / `not`, so a
  `.dip` condition like `ctx.tool_stdout != all_complete and ctx.tool_stdout
  != no_tasks_found` arrived via `Condition.Raw` and was evaluated as ONE
  clause whose right-hand side was the literal `all_complete and
  ctx.tool_stdout != no_tasks_found` — always true. `dippin doctor` /
  `simulate` were fine (dippin evaluates its own AST), only tracker's runtime
  was wrong: the seven `dotpowers*` workflows' `PickNextTask -> ImplementTask
  when … and …` edge could never be false, so the task loop never exited on
  `all_complete` (and `ValidatePlanFormat -> DraftPlan`'s `!= format_ok and
  != fail_retries_exhausted` edge had the same shape). The adapter now treats dippin's structured
  `Condition.Parsed` as authoritative and serializes it into tracker's dialect
  (`SerializeDippinCondition`: `and`→`&&`, `or`→`||`, a nested `or` under
  `and` is distributed to DNF, bounded at 64 branches with a loud
  `ErrConditionTooComplex` naming the edge; `not` over a leaf becomes the
  negated operator — `!=`, `not contains`, `not in`, … — and `not` over a group
  applies De Morgan; values are quoted whenever a bare spelling would
  re-tokenize). `Raw` is only a fallback when dippin's own parser rejects the
  text (tracker-only operators such as `matches` / `>=` in hand-built graphs),
  and tracker's parser now also accepts ` and ` / ` or ` as quote-aware,
  whitespace-bounded synonyms so a DOT or library-built graph is not silently
  wrong either. A dangling conjunction (`ctx.a = 1 and`) is rejected at load /
  `tracker validate` instead of routing on a literal. A new conformance test
  round-trips every `when` condition in `examples/**/*.dip` through the adapter
  and a reference evaluator over dippin's AST across contexts derived from the
  condition's own literals. Runtime blast radius: only those 14 conditions
  (7 × `PickNextTask -> ImplementTask`, 7 × `ValidatePlanFormat -> DraftPlan`)
  change meaning; every other shipped condition serializes byte-identical to
  its source. A value that is a `${...}` reference is always quoted so an
  expanded value containing a bare `and` / `or` (`when ctx.out = ${ctx.marker}`
  with `marker="rock and roll"`) is compared as one literal rather than
  word-split after expansion. The `not ` clause prefix is kept for the four
  tracker-only numeric operators (`not ctx.n > 5`), since flipping to `<=`
  would differ on a non-numeric/empty left-hand value.

- **build_product git safety (#640 C1–C7, E7):** `lib/gitignore.sh` resolves
  the exclude file with `git rev-parse --git-path info/exclude`, so in a
  **linked worktree** (`git worktree add`) the `.tracker/` / turn-override
  excludes land in the common-dir file git actually reads instead of a dead
  `.git/worktrees/<n>/info/exclude` — `.tracker/inputs/api_key` and
  checkpoints are no longer committed there (C1). `.gitignore` seeding is
  append-if-absent with a trailing-newline repair: no more `*.log.ai/` glue
  onto a user file lacking a final newline (C2), no `sort -u` reordering
  `!negations` ahead of what they negate or rewriting the tracked file on
  every run — a fully seeded `.gitignore` is not opened at all, so it never
  lands in milestone 1's diff (C3). Build-output seeds are root-anchored
  (`/build/`, `/dist/`, `/target/`, `/coverage/`, `/*.test`) and `*.out` is
  dropped, so a source package like `internal/build/` or a `testdata/*.out`
  fixture is committed and reviewed again (C4). `CommitIfDirty` never stages
  untracked secret-looking files in **checkpoint commits** (C5, partial —
  the Setup dirty-tree preflight that guards user WIP is a separate fix):
  name-based for `.env`, `.env.*` (except `.env.example`/`.env.sample`),
  `id_rsa*`, `*.p12`; content-sniffed for `*.pem`/`*.key` (only a
  `-----BEGIN … PRIVATE KEY-----` block is skipped, so `testdata/cert.pem`
  or `keys/pub.key` still ship); the loud warning names each skipped file
  and the `!<path>` .gitignore escape hatch. The `ForgeSpec` prompt now
  commits only `SPEC.md` (`git add SPEC.md`, not `-A`) so the spec-forge
  commit can't sweep an operator's untracked `.env` into history first. Its
  #405 binary-artifact exclusion is now **per-invocation** (a temp
  `core.excludesFile` layered on the user's global ignore) instead of a
  permanent `info/exclude` line that matched a same-named directory forever,
  so a later `server/server.go` is staged (C6); skipped binaries and secrets
  therefore remain visible as untracked to later nodes (ComputeReviewDiff's
  "Untracked files", the agent's `git status`) rather than being permanently
  hidden by a persisted exclude;
  checkpoint commits run with `commit.gpgsign=false` (they are tracker's, not
  the user's signed history), keep the user's hooks (no `--no-verify`), echo
  hook output and exit 1 loudly on a hook failure, and fold a hook's file
  rewrite in with one amend or fail loud if the tree is still dirty (C7).
  Outside a git repo the node now exits 1 with an error instead of reading
  the failed `git status` as clean and printing `commit-if-dirty-done` (E7).

- **build_product state resets + plan parsing (#640 B1, B4–B6, C5, E3–E6, E9):**
  `Setup.sh` now wipes every per-plan state file left by a prior crashed or
  abandoned run — `.ai/milestones/` (done/ markers, `current.md`,
  `fix_attempts`, `verify_fail_attempts`, `known_failures` +
  `known_lint_failures` and their `.snapshot`s), the per-plan `.ai/build`
  counters/scratch (`milestone-start-sha`, `review_fix_attempts`,
  `declared-files.*`, `scoped-milestones.md`, `review-*.md`) and
  `.tracker/turn_overrides` — via the new `reset_plan_state` in
  `lib/milestones.sh`, which `ResetReviewBudget.sh` (EscalateReview `retry`
  → Decompose re-plan) also calls, so a fresh run or a re-plan starts at
  milestone 1 instead of "all-done"/"attempt 3 of 3" (B1). Setup adds a
  dirty-tree preflight: uncommitted or untracked files (other than `.ai/`,
  `.tracker/`, `SPEC.md`, `.gitignore`, `*.dip`) fail loud with the list,
  because `CommitIfDirty`'s `git add -A` would sweep them into milestone 1's
  commit; the whole repo is scanned (`:/`), so a root `.env` is caught from a
  subdirectory workdir; opt out with the stamp file `.ai/build/allow-dirty`
  (C5).
  `Cleanup.sh` calls the same `reset_plan_state` (plus the spec-forge counter
  and review scratch) and
  keeps the runtime gate files (`verify.sh`, `ci-probe.sh`, the rubric,
  `build-context.md`, `run-base-sha`, operator stamps) so a retry after
  Cleanup — which never re-runs Setup — still works; `PickNextMilestone.sh`
  recreates `.ai/build` before writing `milestone-start-sha` (B4).
  `MarkMilestoneDone.sh` refuses a missing OR empty `current.md` (exit 1,
  message — never a 0-byte done marker), keys the done marker by the
  section's header number, and is the one per-milestone reset point for
  `fix_attempts`, `verify_fail_attempts` and the `known_*` snapshots
  (`reset_plan_state` and Cleanup wipe them wholesale);
  `PickNextMilestone.sh` extracts to a temp file and moves it into place only
  on success (B5). `lib/counters.sh` `bump_counter` fails loud naming the
  path when the counter cannot be written (a directory in the way) instead
  of a silent `set -e` abort (B6); `CheckReviewFixBudget.sh` uses it, so a
  corrupted counter reads as 0 (E3). Plan parsing is ONE shared grammar in
  `lib/milestones.sh` (`milestone_header_re`, `milestone_numbers`,
  `milestone_duplicates`, `extract_milestone`, `milestone_number_of`,
  `parse_files_block`, `milestone_files`, `glob_static_dir`): headers accept
  `#`–`####`, a tab, `Milestone`/`MILESTONE`, `#1`, `01`, bare `## Milestone
  1`, a trailing `.`/`:`/em-dash; `## Milestone overview` is not a header
  and `## Milestone 1.1` is part of milestone 1; the NEXT milestone is the
  smallest header number without a done marker (gaps like 1, 2, 4 work) and
  a duplicate header fails loud; the header-less-plan diagnostic fires
  (no more `grep -c || echo 0` double zero) (E4/E5). `CheckMilestoneOutputs`
  reads `**Files**` through the same parser: `- **Files:** a.go`, a blank
  line after the header, sub-bullets, numbered lists, inline comma lists
  (every path, comma stripped), `[a](a)` links, `(new)`/`(modify)`
  annotations, `N/A`/`none`/`—`/`(none)` empties — one path per
  comma-separated piece, its first backticked span, after `(...)`
  annotations and ` — `/`: ` prose trailers are dropped, so a backticked
  `net/http` inside an annotation never becomes a phantom dir; the block ends at the next
  `**Bold**` field or heading so sibling `**Verify command**` lines never
  yield phantom `go`/`build`/`./cmd` paths; a glob checks only its static
  directory prefix; the #439 scope slice is by done-marker header number
  (E6). Its Go gate now detects every tracked module (`git ls-files
  'go.mod' '*/go.mod'`, minus testdata/vendor) and runs `go build ./...` in
  each (#640 D1, `CheckMilestoneOutputs` half). `echo` of LLM-written
  titles/paths → `printf '%s\n'` in `CheckMilestoneOutputs.sh` and
  `MarkMilestoneDone.sh` (E9). `Decompose.md` prescribes exactly what the
  parser guarantees: `## Milestone N: title`, one backticked path per bullet
  under `**Files**:`, `## Plan summary` instead of a `Milestone overview`
  heading. Suites: flipped KNOWN-BUG expectations in `PickNextMilestone`,
  `CheckMilestoneOutputs`, `CheckReviewFixBudget`; new cases in `Setup`,
  `Cleanup`, `ResetReviewBudget`, `MarkMilestoneDone`; new
  `lib/counters_test.sh`. All pass under bash-as-sh and under dash
  (`TEST_SH=dash`).

- **build_product verification gates (#640 D1–D12, E1, E8, B2, B3):** green
  now means green. `lib/verify.sh` / `lib/ci-probe.sh` detect every build
  stack anywhere in the tree (`git ls-files` tracked ∪ untracked, excluding
  node_modules/ vendor/ .ai/ testdata/; a `go.work` subsumes the modules
  beneath it) and run each stack's tests and language-native gates in its own
  directory (a Makefile `ci`/`check`/`lint`/`test` target counts as a stack);
  "no build system" is a loud NOTE in the milestone gate (VerifyMilestone
  judges a test-less milestone) and a FAILURE in the ship gate, unless an
  operator placed the opt-out stamp `.ai/build/no-tests-ok` — whose path is
  never printed into agent-visible gate output, and whose creation after a
  milestone started is reported as a finding (D1). The milestone Go scope is base→WORKTREE
  (uncommitted and untracked files count) plus the reverse-dependency closure
  via `go list`, filtered through `go list -e` so testdata/, `_*`, build-tag-
  excluded files and nested modules never yield a fake red, bounded to 64
  packages before falling back to `./...` (D2/D3/D9); the derivation no longer
  uses awk, so BSD awk no longer degrades scoping to `./...` (E1). The
  `known_failures` skip is anchored per path segment (`^TestA$`,
  `^TestA$/^sub$`) and validated (D7); a leading-`-` or whitespace entry in
  either hatch file is rejected, never split, never a flag (D5/E2).
  `known_lint_failures` works on golangci-lint v2 via a generated
  `linters.exclusions.rules` config (`--exclude` on v1); with a project
  `.golangci.*` (v2 cannot merge) it warns, runs unsuppressed and lists the
  entries that would have matched (D4). Language-native gates run IN ADDITION
  to a Makefile `ci`/`check`/`lint` target, so a no-op target cannot neuter
  vet/lint (D8); the Makefile is probed in GNU make's order and passed with
  `-f` (D10). TestMilestone and FinalBuild re-emit `verify.sh`/`ci-probe.sh`
  from the workflow sidecar before every run (WARNING names a file that
  differed); `PickNextMilestone` snapshots `known_failures` /
  `known_lint_failures` and the operator stamps at milestone start — before
  Implement runs — (`.ai/milestones/<file>.snapshot`, `opt-outs.snapshot`,
  removed by MarkMilestoneDone) and every gate run prints the additions for
  VerifyMilestone (D6). FinalBuild runs
  the same `verify.sh --final`: whole tree, `go test -count=1`, prints the
  still-listed `known_failures` it ignores, fails a Go product with zero test
  files, prints elapsed seconds per stack (D7/D12/D13). The make-missing
  environment case is signalled by an explicit `_TRACKER_CI_MAKE_MISSING` line
  + `.ai/build/ci-make-missing` marker instead of a reserved exit 2 that
  collided with dash's rc for a missing script; `verify.sh` guards the
  `ci-probe.sh` source (E8). The `fix_attempts` counter is bumped only after
  a completed red verify (a Ctrl-C/resume mid-verify no longer eats an
  attempt) and reset on the escalate path so a retry gets a fresh budget;
  still exactly 3 red attempts then escalate. `FixMilestone` drops
  `retry_target: TestMilestone`: an engine-level retry (transient provider
  error, `STATUS:retry`, cost/no-progress guard) now re-runs the fixer in
  place — the engine keeps the pipeline context and the working tree — instead
  of re-entering the red gate and burning a fix attempt (B2/B3, #443). Prompts:
  VerifyMilestone no longer blesses a skipped runner and treats added hatch
  entries / restored gate scripts / zero-test scopes as findings;
  Implement/FixMilestone say to remove a `known_failures` entry once its
  test passes and never to add one; FixMilestone points at
  `${ctx.last_response}` on the VerifyMilestone-fail path.
- **`auto_status` no longer fails open on realistic STATUS-line variants**
  (#645). `parseAutoStatus` required the exact `STATUS:fail`; `STATUS:fail.`,
  `STATUS: fail — 2 checks failed`, `STATUS:fail (2)`, `` `STATUS:fail` ``,
  `STATUS:fail ❌`, and any verdict after an unclosed ``` fence all yielded
  "no STATUS found", which defaulted non-`goal_gate` nodes (`VerifyMilestone`,
  `SynthesizeReviews`, `Decompose`) to success. The parser now accepts
  `^\s*#*\s*[`*_~]*\s*STATUS\s*:\s*[`*_~]*\s*(success|fail|retry)\b`
  case-insensitively, ignores everything after the value, and pairs fence
  markers so an odd trailing opener does not swallow the verdict. A STATUS
  line with an unparseable value (`STATUS: maybe`, `STATUS: failure`) is
  still not a verdict and never erases an earlier explicit one; last-line-wins
  and closed-fence skipping are unchanged. The three prompts also adopt the
  SpecLint early-`STATUS:fail` contract so a missing final verdict fails
  closed instead of defaulting to success, and the `Decompose.md` "a trailing
  count makes the parser drop the line" workaround is gone. The
  `auto_status_missing` diagnose suggestion now says the parse is tolerant,
  so a still-missing verdict means the model emitted none.
- **Retry-exhausted `fallback_retry_target` is now a one-shot latch**
  ([#642](https://github.com/2389-research/tracker/issues/642)).
  `handleRetryExhausted` routed to the fallback with no `FallbackTaken`
  guard, so a fallback path that led back into the failing node
  (`FinalCommit -> EscalateReview -> accept -> Cleanup -> FinalCommit`) cycled
  forever — `clearDownstream` un-completed the loop, the retry counter stayed
  at the ceiling, and nothing ever counted as a restart (probe: 1921 gate
  prompts in 120 s, zero `loop_restart` / `stage_failed`). The engine now
  latches the fallback exactly as `strictFailureFallback` and the goal-gate
  exhausted path do (`cp.MarkFallbackTaken`, persisted on the checkpoint so a
  resume cannot re-take it): a second exhaustion at the same node emits the
  new `fallback_latched` activity event and dead-stops with `OutcomeFail`
  naming the node and the fallback. The event now fires from **all three**
  latch sites — retry-exhausted, `strictFailureFallback`, and the goal-gate
  exhausted path — whose silent early-returns previously let the caller
  report "failed with no failure edge" when a fallback was configured and
  consumed; the `stage_failed` message names the consumed fallback instead,
  and `tracker diagnose` surfaces every case as a `fallback_latched`
  suggestion. Hard-fail rather than a `max_restarts` charge because the
  other two fallback sites already use one-shot semantics — a fallback is
  an escalation, not a loop edge. Also in this fix: a `writable_paths`
  refuse-to-start (Landlock unavailable on macOS / Linux < 6.2, malformed
  globs, and the `backend: claude-code` / `acp` dispatcher gate) was surfaced
  as `OutcomeRetry` on the native path (feeding that loop) or as an
  unroutable handler error on the non-native gate; both are now a
  **non-retryable, routable `OutcomeFail`** carrying the existing actionable
  message — retrying a host-capability check is never useful. New
  `Outcome.FailureReason` rides on the node's `stage_failed` events as `Err`,
  so the TUI failure line and `tracker diagnose` show the refusal (or the
  tool timeout) instead of "No error details captured". The Landlock error
  text and `ProbeLandlock` comments said "kernel 6.7+"; ABI v3
  (`LANDLOCK_ACCESS_FS_TRUNCATE`) shipped in 6.2 (6.7 is ABI v4, network
  rules, unused) — code, message and CLAUDE.md now agree on 6.2.
  `build_product.dip`'s `FinalCommit` no longer declares `writable_paths`:
  the jail refuses to start on macOS and build_product must run there, so
  with the latch it hard-stopped after one escalation instead of finishing.
  The `#349` mechanical scope guard is therefore off on that node until a
  degrade-with-warning jail mode exists (follow-up issue); `commit_only`
  remains the prompt/system-prompt backstop and the regression test now
  pins that decision (`TestBuildProductFinalCommitScopeGuard`).
- **Tool node timeout is a routable `OutcomeFail`, not an unroutable handler
  error** ([#644](https://github.com/2389-research/tracker/issues/644)). A
  `tool` node exceeding its `timeout:` returned `command timed out` as a
  handler error, so the engine emitted `pipeline_failed` and neither
  `when ctx.outcome = fail` edges nor `on_failure` / `fallback_target` were
  consulted — a slow `make ci` in `TestMilestone` dead-stopped the run
  instead of reaching `FixMilestone` / `EscalateMilestone`. The exec layer
  now returns a typed `exec.TimeoutError`; the handler turns it into
  `OutcomeFail` with `ctx.tool_stderr` = captured stderr tail +
  `command timed out after <timeout>` and the captured `tool_stdout` tail
  preserved, and the engine emits `tool_timeout{tool_timeout_ms,
  tool_timeout_captured_bytes}` (activity log, `--json` stream, and a
  `tracker diagnose` `tool_timeout` suggestion). The process group is still
  `SIGKILL`ed at the deadline, so the run completes in ~timeout. Strict
  failure edges still apply (timeout + only unconditional edges stops the
  run), and a mid-command cancellation of the run's context (Ctrl+C, a
  library caller's ctx, a parallel `branch_timeout`, a parent deadline — not
  `--max-wall-time`, which `BudgetGuard` checks between nodes) remains a hard
  error so the engine's cancellation path runs. Public-API surface (additive):
  `SuggestionToolTimeout`, `SuggestionFallbackLatched`, and the
  `ToolTimeoutMs` / `ToolTimeoutCaptured` fields on `StreamEvent` and
  `ActivityEntry` (wire keys `tool_timeout_ms`, `tool_timeout_captured_bytes`).

- **Restart budgets are now scoped per loop iteration (#643).** #603 keyed the
  `max_restarts` budget by restart target, but `Checkpoint.RestartCounts[target]`
  was never reset when a loop legitimately re-entered the same target for a
  new unit of work, so a milestone-style loop still died at `max_restarts`
  total: 60 clean milestones failed on milestone 51 at `PickNextMilestone`,
  30 milestones × 2 fixes failed on milestone 17 at `TestMilestone` — terminal,
  no gate, and `tracker -r` re-failed because the counts persisted. The engine
  now derives each loop header's **natural loop** from the graph (dominator
  analysis; no workflow knowledge) and, on every restart of a header, resets
  the counts of the targets nested inside its loop — a new outer iteration
  starts the inner fix loops fresh. Two consequences: (1) a **back-edge
  traversal into a loop header is always a counted restart**, even when an
  inner restart's downstream-clear already wiped the header's completed flag
  (previously the outer header was only counted on iterations that happened
  to have no inner restart, so it was neither a reliable iteration counter nor
  a reliable bound); (2) the **outermost loop's `max_restarts` is the run-wide
  bound the author must size** — it has no enclosing loop to reset it.
  Irreducible re-entries (an edge into a node that does not dominate its
  source) are not back edges and keep the pre-#643 run-wide semantics, so no
  budget can reset without bound. A new `restart_budget_reset` event
  (`NodeID` = reset target, `Decision.RestartCount` = previous count,
  `Decision.ResetBy` = the header) lands in the activity log so diagnose /
  audit show "milestone loop advanced; TestMilestone budget reset". The
  run-wide aggregate `RestartCount` is never reset. `build_product.dip` raises
  `defaults.max_restarts` 50 → 200 as the run-wide milestone-count safety
  net. Honest caveat: `max_restarts` is the ceiling for every loop, so the
  bump also raises the per-milestone engine bound on a fix loop 4×; the
  TestMilestone-red path stays tighter-bounded by the on-disk `fix_attempts`
  counter, but the Verify-fail loop (TestMilestone green → VerifyMilestone
  fail → FixMilestone) is not — `TestMilestone.sh` resets `fix_attempts` on
  green — and needs its own on-disk breaker (tracked in #640 A4, not part of
  this change). The same iteration boundary also **re-arms the one-shot
  fallback latch** (`GateState.FallbackTaken`) of every target nested in the
  restarted loop (`Checkpoint.ClearFallbackTaken`; reported as
  `fallback_latch_cleared` on the event), so a node whose fallback fired in
  milestone 1 can escalate again in milestone 3 instead of halting terminal
  `fallback_latched` — safe because the restart is counted and budgeted, and
  the fallback cycle itself never reaches `handleLoopRestart`. The event's
  `reset_by` / `fallback_latch_cleared` fields ride through `activity.jsonl`,
  `--json` (`StreamEvent`) and `tracker.ActivityEntry` (additive), the
  `tracker audit` timeline prints them, and `tracker diagnose` lists them as
  an informational `DiagnoseReport.RestartBudgetResets` section. Legacy
  checkpoints load unchanged.
- `ShowPlan` now renders `.ai/decisions/spec-quality.md` ahead of
  `ApprovePlan`, so SpecLint's warning-tier findings (d/e/i) reach the human
  instead of only surfacing when the spec-forge loop ran.

### Tooling & verification

- **CI: dedicated `jail-linux` job on `ubuntu-24.04` for the Landlock jail
  suite** (found by the #648 review). The Blacksmith `Quality Gates` runner
  has no Landlock (`landlock_create_ruleset` → ENOSYS), so every
  Landlock-gated test — `TestWritablePathsEnforcement`,
  `TestConfigureJail_HappyPathWiresEnv` / `_Closures_Rapid`,
  `TestParallelBranchSymlinkRace` (spec D6), `TestRunJailExec_*`,
  `cmd/tracker` `TestJailExecDispatch`, and now the #648 C3 prefer≡require
  equivalence — had been silently *skipping* in CI while reading as green
  (the openat2-only tests did run there; they need openat2, not Landlock).
  The new job first asserts the runner has Landlock, runs the whole
  `go test ./... -short -v` on a GitHub-hosted kernel-6.8 image, requires
  four literal PASS lines (C3, `TestWritablePathsEnforcement`,
  `TestParallelBranchSymlinkRace`, `TestJailExecDispatch`), and fails on ANY
  skip whose reason is Landlock being unavailable. `workflow_dispatch` lets
  it run on a feature branch before merge.
- CI: three Linux-only failures on `main` fixed — a stub completer for the
  sidecar engine test, GNU-first `stat` in `lib/gitignore_test.sh`, and an
  explicit `.ai/decisions` check in `Cleanup.sh` (GNU `ls` exits 2 on a
  missing path where BSD `ls` exits 1).
- dippin-lang issues filed for the stopgaps this release carries, each
  guarded tracker-side by a parity/drift test until the pin is bumped:
  [dippin-lang#304](https://github.com/2389-research/dippin-lang/issues/304)
  (`ResolveFileDirectivesFS` — resolve `*_file` directives from an `fs.FS`;
  tracker's `pipeline.ResolveFileDirectivesFS` mirror becomes a wrapper),
  [#305](https://github.com/2389-research/dippin-lang/issues/305) (DIP125
  mis-extracts the tool binary when the command body holds a `${ns.key}`
  placeholder — why the CLI load path drops hint-severity diagnostics),
  [#306](https://github.com/2389-research/dippin-lang/issues/306)
  (`simulate` should honor `else ->`'s success-side-only contract — #649),
  [#307](https://github.com/2389-research/dippin-lang/issues/307) (a typed
  `writable_paths_mode` field on agent nodes, replacing the `params:`
  passthrough — #648).

## [0.73.2] - 2026-09-17

### Changed

- **dippin-lang pinned to v0.73.0** (dippin #301 / #302) — dippin's
  `pricing.Lookup` now resolves a dated model snapshot id to its undated
  family price natively. Tracker's engine-side fold (below) stays as
  belt-and-suspenders so pricing does not regress to $0 if the upstream
  fold ever changes.

### Fixed

- Dated model snapshot ids (`claude-haiku-4-5-20251001`, `gpt-4o-2024-08-06`)
  now price against their undated pricing family instead of reporting $0 and
  flagging the run unpriced; exact catalog matches still win (#639).

## [0.73.1] - 2026-09-13

### Fixed

- OpenAI-compatible streaming completions now use a byte-idle deadline instead
  of the HTTP client's total timeout. Active responses can continue beyond five
  minutes; silent hangs remain bounded and retryable, and incomplete streams
  still fail when the `[DONE]` completion marker is missing. Non-streaming
  requests retain their configured total timeout.

## [0.73.0] - 2026-09-09

### Added

- **`adversarial-review` reusable subgraph (#623).** A read-only,
  parallel adversarial code review that a workflow embeds with `ref:` — the
  FP control from *Adversarial Review* (arXiv 2608.18167) shipped as engine
  structure + deterministic tools, not prompt discipline.
  `examples/subgraphs/adversarial-review.dip` runs three independent
  perspectives (correctness / security / design) in parallel over a frozen
  diff, merges + cross-perspective dedupes their findings, runs a typed-verdict
  critic audit, and loops a **bounded re-review** over contested findings (the
  graph's per-target `max_restarts` is the engine-side bound, enforced before
  the adjudicate round cap can exhaust it). Final verdicts come from the
  **deterministic FP gate** — ungrounded `DISAGREE_CONCERN` findings are demoted
  by `rank_and_filter.sh`, plus the caller's `severity_threshold` — and leave
  via the declared output contract `writes: review_findings, review_verdict`
  (callers read `ctx.review_findings` / `ctx.review_verdict` and route on
  `approve`/`rework`). The subgraph is read-only by construction: every agent
  only reads the frozen diff and writes findings JSON under `.ai/review/`, so
  a hostile diff cannot steer the reviewers into editing code. Failure is
  fail-closed at the approval boundary: a review that cannot complete degrades
  to `rework`, never `approve`. `examples/adversarial-review-demo.dip` is the
  drop-in caller (subgraph + report node). Scripts live in
  `examples/subgraphs/scripts/adversarial-review/` (moved from the #622 spike
  location, which now redirects); `rank_and_filter_test.sh` proves the node
  gate's threshold/verdict behavior and **lockstep parity** with the #622
  reference `rank_filter.sh` on the shared fixture corpus. Both new pipelines
  pass `dippin doctor` (A grade) and `dippin simulate -all-paths`.

## [0.72.7] - 2026-09-08

### Changed

- **dippin-lang pinned to v0.72.0** (#637 / dippin #297). `openai-compat`
  (alias `openai-compatible`) is now a first-class custom-gateway provider in
  dippin's catalog: every id under it is known-but-unpriced, so loading an
  openai-compat pipeline no longer surfaces a spurious DIP108 "model not in
  catalog" warning per agent. Cost estimation follows suit — the new
  `llm.EstimateCostForProvider` prices a catalogued id routed through the
  gateway from the catalog as before, but treats an opaque gateway id as
  *unpriced by design* ($0, no "unknown model" diagnostic) rather than a
  genuine miss; a first-party provider with an uncatalogued id still warns.
  The token tracker, agent session, and ACP backend cost paths use it.
- **dippin-lang pinned to v0.71.0** (#626 / dippin #296). Uptakes the
  catalog v0.71.0 pricing refresh; `tracker doctor`'s
  `PinnedDippinVersion` and the website models table (via `make gen-models`)
  follow. Example pipelines pick up the current stable model ids (#629):
  `claude-sonnet-5` / `claude-opus-5` / `gpt-5.5` replace the retired
  `claude-sonnet-4-6` / `claude-opus-4-6` / `gpt-5.2` pins, tiering intact.

### Fixed

- **`tracker doctor` no longer false-fails openai-compat gateway keys
  (#636).** The `sk-` prefix assertion was applied to `OPENAI_COMPAT_API_KEY`
  too, flagging a valid minted JWT / arbitrary bearer as "invalid format" even
  though runs worked. `openai-compat` now only requires a non-empty key — the
  upstream defines its own credential shape. When the key is set but neither
  `OPENAI_COMPAT_BASE_URL` nor `TRACKER_GATEWAY_URL` resolves an endpoint, the
  OK line carries an advisory hint that requests go to the adapter default
  (OpenRouter).
- **`--backend claude-code` could not start: subprocess no longer outlives
  cancellation (#635).** The claude subprocess was spawned with
  `exec.Command`, whose `cmd.Wait` ignores context cancellation — cancelling
  a claude-code agent left the process (and its children) running and the
  session turn hung. The spawn now uses `exec.CommandContext` so a cancelled
  run kills the subprocess. Regression-tested with
  `TestClaudeCodeBackend_StartsWithCancelAndWaitDelay`.

- **Operator rejection at a human gate is no longer reported as `success`
  (#633).** The exit node's passthrough handler always returns success, so a
  run that reached the exit after the operator chose the gate's
  rejection-labeled (`abandon` / `reject`) non-override edge terminated
  `success` — the rejection was invisible in `result.Status`. The exit
  success path now checks the durable checkpoint edge selections and
  terminates `fail` with a `run rejected at human gate …` message (see
  `docs/architecture/engine.md`, "Operator rejection at the exit node").
  Accepts (`override: true` edges) and unlabeled freeform/interview
  gate→exit edges are unaffected — regression-pinned in
  `pipeline/engine_accept_path_status_test.go`.

## [0.72.6] - 2026-09-04

### Fixed

- **`build_product` milestone escalation: `accept` now escapes the structural gate (#730).**
  When `CheckMilestoneOutputs` flags a milestone (`outputs-missing`), the
  `EscalateMilestone` gate's `accept` choice re-entered `CheckMilestoneOutputs`
  — the very check the operator is overriding — so a flagged tree (false
  positive on a green build, or a true positive the operator has chosen to ship
  anyway) deterministically cycled back to the gate until only `abandon`
  (discard the whole run) exited. `accept` now routes forward to
  `ClearStaleReviews`, the same ship/review entry the `outputs-present` edge
  uses: the run still earns the three-way cross-review, the `FinalBuild`
  whole-tree `go test ./...`, and the `FinalSpecCheck` compliance subgraph
  before `Cleanup` (#392 intent preserved), while `accept` is always a real
  forward exit, independent of why the gate flagged.

## [0.72.5] - 2026-09-02

### Changed

- **dippin-lang pinned to v0.70.0** (#628). Adds **Meta** as a twelfth catalog
  provider and prices the Muse Spark family — five token-priced ids the website
  models table now renders (112 → 117 entries across 11 providers as exposed by
  `pricing.Providers()`): `muse-spark-1.1` / `1.2` / `1.3` at $1.25/M in,
  $0.15/M cached read, $4.25/M out, plus `muse-spark-1.2-contributor` and
  `muse-spark-1.3-contributor` at $0.10 / $0.002 / $0.20. All carry a 1M
  `context_window`; `max_output` and `capabilities` are absent by design (Meta
  publishes no per-version values), so `llm.ModelContextWindow` resolves while
  capability queries stay unknown — dippin's absent-not-guessed contract.
  `tracker.PinnedDippinVersion` bumped in lockstep (guarded by
  `TestPinnedDippinVersionMatchesGoMod`).

  No tracker pricing code changed: the Meta entries carry an absolute
  `cached_input_per_m`, so `overlayCacheMultipliers` self-disables for them and
  the real $0.002/M contributor cache-read rate flows through instead of
  tracker's 0.1x default (which would have priced it at $0.01/M, a 5x error).
  `TestCacheOverlayScopeMatchesDippinGaps` stays green with no new gap-list
  entry.

  The `-contributor` ids are Meta's own, not synthesized: the cheaper tier is
  bought by granting Meta permission to train on your prompts and completions.
  Only the standard ids carry `family`/`rank`, so a provider-scoped
  `muse-spark@latest` resolves to `muse-spark-1.3` and can never silently land a
  run on the train-on-my-data tier.

  **Muse is priced, not yet reachable.** `llm/` still has only `anthropic`,
  `openai`, `google` and `openaicompat` adapters and no Meta provider routing —
  #627's adapter half stands.

### Tooling & verification

- `scripts/gen/models` learned a display label for the `meta` provider key, so
  the new section renders as "Meta (Muse)" rather than falling through to the
  raw lowercase key in the alphabetical tail. The generator already rendered
  unknown providers (by design, so a new dippin provider cannot silently vanish
  from the page) — only the heading was unlabeled.

## [0.72.4] - 2026-09-02

### Changed

- **dippin-lang pinned to v0.69.0.** Adds six verified models to the pricing
  catalog `llm.EstimateCost` resolves against (117 entries): `claude-fable-5-1`
  (with its 0.025x cache-read exception), `gemini-3.7-flash`, `gemini-3.8-flash`,
  `glm-5.3`, `glm-5.3-flash`, `MiniMax-M2.5-highspeed`. Also fixes dippin's daily
  pricing-sync job, which had been reporting success while silently detecting no
  new models. `tracker.PinnedDippinVersion` bumped in lockstep (guarded by
  `TestPinnedDippinVersionMatchesGoMod`) and the website models table
  regenerated. No tracker code change required — pricing is resolved from
  dippin, not a local table, and `overlayCacheMultipliers` self-disables for any
  model dippin prices cache for, so Fable 5.1's 0.025x cache-read rate flows
  through instead of tracker's 0.1x default.

## [0.72.3] - 2026-08-26

### Added

- **Deterministic false-positive gate for Adversarial Review** (#622 spike;
  `scripts/adversarial-review/`). Encodes the typed-verdict FP control from the
  Adversarial Review paper (arXiv 2608.18167) as a *tool*, not a prompt:
  `rank_filter.sh` keeps a review finding only when it is grounded — a critic's
  `DISAGREE_EVIDENCE` (contradicting code) refutes it, an `AGREE` confirms it, a
  `DISAGREE_CONCERN`-only finding is demoted (the false positive), and an
  uncontested finding survives. A 15-case fixture suite proves the demotion,
  evidence-beats-agreement, severity sort, and fail-loud behavior. Making the
  control a tool defeats the paper's instruction-brittleness failure mode. The
  full reusable `adversarial-review.dip` subgraph is #623; the real-diff
  FP-reduction measurement is deferred there.

## [0.72.2] - 2026-08-26

### Changed

- **`build_product` caps the un-cached ReviewCodex lane** (#353). ReviewCodex
  (gpt-5.2 / OpenAI) reports zero prompt-cache reads, so a slow turn loop
  re-sends the growing transcript as fresh billed input — the source of the
  case study's $7.35 runaway (legit reviewers were $0.17–$1.56). It previously
  had NO cost bound. Added `max_cost_usd: 4.00` + `cost_exceeded_action: fail`
  so a breach routes to the `EscalateReview` human gate (no retry multiplier, no
  lost work) instead of burning unbounded. $4 is a conservative floor from the
  single real case study (2.5× over the observed legit max); tighten toward p95
  once production cost-distribution data accrues (the `tracker diagnose`
  cost_asymmetry detector surfaces the peak). The cached Anthropic lane stays
  uncapped. Reversible.

## [0.72.1] - 2026-08-26

### Changed

- **`build_product` VerifyMilestone runs at `reasoning_effort: medium`** (#490,
  Option C). The per-milestone verifier was the cost hotspot (verify ≈
  implementation cost). Its work is turn-driven (git archaeology + per-literal
  grep), not reasoning-depth-driven, so lowering the effort cuts reasoning-token
  spend without dropping checks. Validated by an A/B on real runs: per-invocation
  VerifyMilestone cost fell ~20% ($0.121→$0.097) and the VM/Implement cost ratio
  dropped from 1.32 to 0.97 (verify is no longer the per-milestone hotspot);
  coverage confirmed intact (the medium verifier still reads the whole `SPEC.md`,
  runs git archaeology, and greps outputs). Reversible knob. The larger
  phase-boundary rework (B-split) remains tracked in #490.

## [0.72.0] - 2026-08-26

### Added

- **VerifyMilestone test-fidelity heuristics** (#532, #489 follow-up) — three
  additive, **advisory** detectors on top of the shipped `AnalyzeTestFidelity`
  duplicate detection (which keeps its exit-1 behavior):
  (1) **structural near-duplicate** — canonicalized-token Jaccard catching
  reordered statements / renamed locals / wrapped asserts, guarded by requiring
  the two tests to share production call targets;
  (2) **unreached path** (opt-in `tracker verify-tests --coverage`) — per-test
  coverage attribution flagging a non-skipped test that executes **zero**
  production statements (the strong, low-false-positive signal);
  (3) **production logic re-implemented in tests** — a test-local helper
  structurally matching a production function the whole suite never covers
  (coverage==0 corroboration excludes legitimate oracle/differential tests).
  All three ship advisory (exit 0) pending a corpus false-positive evaluation
  before any is promoted to gate-failing; each has known-good/known-hollow
  fixtures. New library API `tracker.AnalyzeTestReachability`.

## [0.71.0] - 2026-08-25

Post-SIFT-audit review follow-ups (the multi-agent review of v0.67.0–v0.70.0
surfaced these; the audit changes themselves held up clean).

### Added

- **Provider rate-limit metadata is now populated from response headers** (#617).
  `Response.RateLimit` was defined but never filled by any adapter. The Anthropic
  (`anthropic-ratelimit-*`) and OpenAI (`x-ratelimit-*`) adapters now parse their
  rate-limit headers via a shared `llm.RateLimitFromHeaders`, on BOTH the
  `Complete` path and the streamed (traced) path — so a traced/agent call
  surfaces the same rate-limit info a direct call does. Gemini and openai-compat
  expose no standard rate-limit headers and return nil. (Completes the #605
  parity work; `Raw` remains Complete-only — it can't be reconstructed from an
  SSE stream.)

### Fixed

- **Per-session tool-cache telemetry no longer reports 0** (#618). `Session.Run`
  finalized `ToolCacheHits`/`ToolCacheMisses` in a deferred closure but returned
  by unnamed value, so the deferred mutation landed on a discarded copy and the
  activity-log/`--json` `tool_cache_hits`/`tool_cache_misses` fields were always
  0 when tool caching was enabled. The returns are now named. (Pre-existing bug,
  observability-only — cost and routing were never affected.)

### Changed

- **`captureProgress` is skipped when turn-checkpointing is disabled** (#619) —
  it allocated a `SessionProgress` and copied maps every turn only to be
  discarded on the default (checkpoint-off) path.
- Internal: a reflection field-count guard + full-field round-trip test for the
  execution-graph clone (`PrepareForExecution`), so a newly-added `Node`/`Edge`
  field can't be silently dropped from the execution snapshot (#621).

## [0.70.0] - 2026-08-25

### Fixed

- **An empty provider response after tool calls now fails loudly** (#601,
  SIFT-SUB-07-02). The agent classified an empty final response using
  session-total tool calls, so a 0-content / 0-token response arriving *after*
  earlier tool work was accepted as a clean stop instead of a failure. Emptiness
  is now judged on the current response alone (`errEmptyResponse`), honoring the
  "empty responses fail loudly" contract.
- **Resumed agents no longer get a fresh cost/anti-loop budget** (#596,
  SIFT-SUB-07-01). A turn checkpoint stored only messages/identity, so on resume
  cumulative cost, usage, tool counts, and loop/no-progress history reset to
  zero — per-node `MaxCostUSD` / `NoProgressTurns` effectively started over and
  final stats omitted pre-interruption work. `TurnSnapshot` (schema v2) now
  carries a typed `SessionProgress` record that resume seeds once before
  continuing, so accounting and anti-loop guards persist across interruption. A
  pre-v0.70 (schema v1) snapshot resumes with progress zeroed (documented).
- **Tracing no longer strips provider response metadata** (#605, SIFT-SUB-09-02).
  Because agent calls always trace, production took the streaming path whose
  accumulator reconstructed a `Response` that dropped the provider **id** and
  reported the **requested alias instead of the returned model**, and omitted
  `Retry-After` on streaming error status. The traced path now carries the
  provider id and the returned model (plus the content/usage/finish it always
  had), and streaming errors honor `Retry-After`, matching the untraced path on
  those fields. (The raw provider body cannot be reconstructed from an SSE
  stream, and per-response `warnings`/`rate-limit` headers are not yet threaded
  through the streamed path — tracked in #617; they remain empty on traced calls
  as before, i.e. no regression.)

### Changed

- **Session outcome has one explicit `Disposition`** (#601). `SessionResult`
  gains a typed `Disposition` enum computed by a single centralized precedence
  function; the existing outcome booleans (`MaxTurnsUsed`, `LoopDetected`,
  `NodeCostExceeded`, `NoProgressDetected`, …) remain as derived, **deprecated**
  accessors for one release before removal. Non-breaking.

## [0.69.0] - 2026-08-25

### Fixed

- **Normalized token totals are now a derived invariant** (#597, SIFT-SUB-09-01).
  `Usage.Total` was an independently writable field that providers set
  inconsistently (some preserved the provider total, some summed fresh buckets),
  so identical normalized usage could breach `--max-tokens` differently by
  provider when caching was involved. `Total` is now derived as
  `fresh_input + output` uniformly across the Anthropic, OpenAI, Gemini, and
  openai-compat translators — cache-read tokens are not counted toward the budget
  total — so `BudgetGuard` is provider-neutral. Reasoning stays inside
  `OutputTokens` (not double-counted).
- **Ownership-aware SWE-bench container cleanup + a real timeout watchdog**
  (#598/#608, SIFT-SUB-13-01/02). Startup cleanup force-removed every
  `swebench`-labelled container, so a second live harness destroyed the first's
  running benchmark; cleanup now keys on collision-resistant owner/run/created-at
  labels and never removes a container owned by a live harness. Separately, host
  and child previously shared one deadline, so the host could kill Docker before
  the child emitted its result summary; the child now owns the benchmark deadline
  and the host is a watchdog at deadline + a bounded grace, with a distinct
  classification for a watchdog kill vs a clean child timeout.
- **A gate timeout no longer corrupts the rest of a run's human gates** (#599,
  SIFT-SUB-05-02). One optional `Cancel()` owned both a single gate call's
  lifetime and the run-wide interviewer's; the chatops interviewer implemented it
  by permanently closing the shared channel, so timing out gate A cancelled every
  later and concurrent sibling gate. Gate-scoped cancellation now flows through a
  per-gate context, and `Cancel()`/`Close()` are reserved for run-wide teardown.
  **Transport-boundary change** — see `docs/architecture/transport-boundary.md`;
  downstream front-ends implementing the Interviewer seam should adopt the
  gate-scoped context.
- **Chat event rendering runs behind the bounded event queue** (#600,
  SIFT-SUB-11-01). The chat runner installed the composed notifier + status-card
  sink directly as `Config.EventHandler`, and handlers are called synchronously
  on the engine goroutine — so a slow or hung Slack API call stalled unrelated
  pipeline work and held that thread's `RunManager` slot open. `Runner.attachEventSink`
  now wraps the sink in `pipeline.NewBufferedPipelineHandler` (capacity 256,
  `OverflowDropOldest`), which the transport boundary already provided for
  exactly this case; terminal and gate lifecycle events stay protected from
  dropping, so a lossy policy cannot strand a watcher or split a gate pair. The
  handler is flushed and closed when the run finishes — before the outcome is
  delivered, so the thread still reads progress-then-result — and on admission
  failure, and drops are logged rather than passing silently. Buffering is not a
  substitute for an outbound client timeout; a permanently blocked HTTP call
  still wedges the flush at `Close`.
- **Search now owns the activity-log viewport** (#611, SIFT-SUB-10-02). `n`/`N`
  updated the selected match but never moved it into view: the log always
  rendered backward from the tail, so navigating to an off-screen hit changed
  nothing on screen. The root cause sat one step earlier — the match index was
  rebuilt only while the search input was *focused*, but `Enter` hides the bar
  and keeps the term, which is exactly the state `n`/`N` navigate in, so the
  match list was empty there and went stale as the log grew. The window is now
  anchored on the current match (with context on both sides, and an oversized
  match still rendered rather than skipped) whenever a term matches, falling
  back to tail-follow otherwise. The unused `AgentLog.scroll` field and the
  `ScrollView` helper it was the only consumer of are removed.

### Changed

- **Goal-gate state is one explicit checkpoint state machine** (#602,
  SIFT-SUB-04-02). The gate's phase was inferred from four separate checkpoint
  maps (`NodeOutcomes`/`FallbackTaken`/`GateRecheckPending`/`OverriddenGates`)
  whose combinations had order-dependent meaning and had produced repeated
  recheck/override regressions in this safety-critical validation-routing path.
  It is now one per-gate state record with explicit phases and central transition
  methods; legacy checkpoints are migrated on load (derived from the old maps) so
  resume routing behaviour is unchanged.
- **DIP is the shipped-example authority** (#614, SIFT-SUB-14-01, first slice).
  Seventeen examples had same-basename `.dip` and `.dot` definitions that could
  drift (and did — `sprint_exec` used different models in each), with an
  integration test still consuming the stale `.dot`. The one live consumer now
  loads the `.dip`; DOT-parser support is preserved via a small dedicated fixture
  rather than a product workflow. (Bulk removal of the paired `.dot` copies is
  deferred pending a path-compatibility call.)
- **One authoritative Bedrock/gateway guide** (#610, SIFT-SUB-16-02). Two
  live-looking operator guides described incompatible provider matrices:
  `docs/bedrock-gateway.md` predated the `--gateway-kind` dispatch and told
  readers to leave the kind unset, use Cloudflare suffixes, prefer
  `openai-compat` and avoid `openai` — the opposite of what the runtime does
  (`bedrock` kind, native suffixes, `openai-compat` refused via
  `ErrGatewayRouteRefused`, `openai` working under the Claude masquerade).
  Since this is credential and routing guidance, following the wrong page
  produced real misconfiguration. `docs/architecture/bedrock-gateway.md` is now
  the sole authority; the unique still-accurate material (authentication,
  verification sequence, gateway request limits, cost-accounting caveats,
  troubleshooting) was merged into it, the root page was reduced to a relocation
  notice so existing links keep resolving, and the website's `--gateway-url` row
  now links to the authoritative guide. The cost-accounting note was also
  corrected while merging — prices come from `dippin-lang/pricing` (#558), not
  the retired per-provider table.

### Removed

- **Retired the undeployed `docs/site/**` website copy** (#615, SIFT-SUB-16-01).
  Six stale HTML/CSS files (`index`, `cli`, `architecture`, `workflows`,
  `changelog`, `style.css`) sat alongside the real Hugo source in `site/**`,
  looking editable but deploying nowhere — `.github/workflows/docs.yml` only ever
  built and published `site/**`. The copy had drifted badly: its changelog page
  stopped at v0.14.0 and the live site carries seven pages it never had, so a
  reader landing on a GitHub blob link got obsolete CLI, architecture, and
  workflow documentation presented as current. `site/**` is now the sole website
  source. No tracked surface referenced the removed tree; direct GitHub blob
  links to `docs/site/*.html` will 404 — use
  <https://2389-research.github.io/tracker/> instead.

## [0.68.0] - 2026-08-25

### Changed

- **Per-loop-target restart budgets** (#603, SIFT-SUB-04-01). The restart/fix
  budget was a single global `RestartCount` scalar, so a fix loop on one loop
  target drained the budget another target would need (the "restart counter is
  global" fragility). Restart budget is now tracked per resolved loop target;
  the per-target circuit breaker trips independently. Old checkpoints still load.
- **Single graph-finalization boundary before execution** (#606, SIFT-SUB-03-02).
  New `pipeline.PrepareForExecution` deep-clones the graph, rebuilds the
  adjacency indexes from the authoritative edge slice (repairing staleness from
  direct edge mutation), freezes the snapshot so post-finalization mutation can't
  desync the indexes, and enforces edge-endpoint integrity regardless of the
  `DippinValidated` flag. Wired into `NewEngineFromGraph`.
- **The activity-log reader schema is generated from one authority** (#613,
  SIFT-SUB-02-01). The reader-side types (`ActivityEntry`, the decode struct, and
  the copy code) are generated from `scripts/gen/activitylog`, retiring the
  triplicated hand-kept field lists; a new `make docs-check` gate fails on drift.
  Wire-neutral — `StreamEvent`, the pipeline writer, and `activity.jsonl` are
  untouched (`ActivityEntry` is byte-identical).
- **Conformance uses the shipped LLM client** (#609, SIFT-SUB-12-01). Live
  `tracker-conformance` commands now build the client via `tracker.NewLLMClient`
  (four providers + strict gateway routing) instead of a bespoke three-provider
  constructor, so conformance exercises the real wiring.
- **Centralized CLI command metadata** (#612, SIFT-SUB-06-01) — CLI dispatch,
  `--help`, and the docs-drift gate read command metadata from one table.

## [0.67.0] - 2026-08-25

### Fixed

- **Parallel-branch child usage now reaches the parent budget** (#595,
  SIFT-SUB-05-01). The parallel handler carried branch stats/overrides/pause
  errors but dropped `Outcome.ChildUsage`, so a subgraph or manager-loop target
  running under parallel fan-out had its aggregated token/cost spend vanish from
  `Trace.AggregateUsage` — under-counting cost and making `BudgetGuard`
  (`--max-tokens`/`--max-cost`) non-binding for parallel-nested work. Child usage
  is now folded into the aggregate outcome via `pipeline.CombineChildUsage`
  (codergen branch `Stats` stay disjoint, so no double-counting).

### Changed

- **The Dippin validation gate is now one pinned, fail-closed CI contract** (#594,
  SIFT-SUB-15-02). `make lint` and the pre-commit hook route through a single
  `scripts/dippin/gate.sh` that derives the version from `go.mod`, parses each
  check's JSON, and **fails loud** on a command error, malformed JSON, or an
  empty input glob — the previous `|| echo "0"` fail-open coercions are gone, and
  the stale unused `dippin@v0.49.0` CI install is removed. (Honors CLAUDE.md's
  "never silently swallow errors".)
- **Release binaries now stamp verifiable build identity** (#593, SIFT-SUB-15-01).
  The goreleaser `tracker` build injects `main.version`/`main.commit`/`main.date`
  (previously only `-s -w`, so release archives reported `dev`/`unknown` — which
  also disabled `tracker update` and the update-check hint); the Homebrew test
  now asserts the reported version instead of exit-only.
- **The TUI consumes the authoritative terminal status** (#604, SIFT-SUB-10-01).
  `tui/adapter.go`/`state.go` read `PipelineEvent.TerminalStatus` (including the
  budget and pause terminals) instead of reconstructing terminal state from
  override presence in two separate places.
- **One parsed condition model from load through routing** (#607, SIFT-SUB-03-01).
  Validation, lint, variable analysis, runtime evaluation, and manager-loop
  checks now share a single `pipeline.ParseCondition`/`CompiledCondition` model
  instead of each re-parsing/splitting condition text, closing the typed-vs-raw
  divergence where parenthesized parsed trees were rejected while raw equivalents
  passed.

## [0.66.0] - 2026-08-24

### Added

- **Sub-node turn checkpointing for mid-node resume** (#427). A long multi-turn
  agent node can now checkpoint between turns via a new default-off
  `turn_checkpoint` node attr, so `tracker -r` resumes mid-node instead of
  re-running the whole node from scratch. With the attr unset, behavior is
  byte-identical to before. The turn snapshot is written atomically (temp+rename,
  `O_NOFOLLOW`, 0600) to the SAME secure run dir as the activity log and
  checkpoint (`pipeline.SecureTurnCheckpointPath`, #559/#213); a moved git
  work-tree HEAD fails safe (start fresh, discard the stale snapshot) rather than
  corrupt resume.
- **Branch-scoped counter primitive for parallel milestones** (#420, engine
  half). The parallel handler seeds `ctx.branch_id` (the branch's target node ID)
  into each branch's isolated context and adds it to the `tool_command` safe-key
  allowlist, so a branch's tool node can namespace its on-disk per-loop counters
  (e.g. `.ai/milestones/${ctx.branch_id}/fix_attempts`) and two branches no longer
  clobber each other. `branch_id` is engine-set/author-controlled (never LLM
  output), so it is shell-injection-safe. The paired build_product authoring
  change is deferred (#420 stays open).
- **Tiered `--help` disclosure for the run-flag surface** (#463). `tracker --help`
  now shows the handful of flags most runs need; `--help-all` shows the full
  ~30-flag surface. (A named `--profile` preset set is proposed separately as a
  product decision — see docs/plans.)

### Changed

- **Retired the last hand-maintained model catalog; models + display names now
  derive entirely from dippin** (#570). `ListModels`/`GetModelInfo` enumerate
  every priced model from `dippin-lang/pricing` and take display names from
  `pricing.ModelPrice.DisplayName` (id fallback for the ~14 models dippin leaves
  unnamed). Pricing, capabilities, and context-window already derived from
  dippin; this removes the last piece, so the model set can never drift from the
  pin. The tracker-owned cache-multiplier overlay is preserved as its seam.
- Bumped `dippin-lang` dependency to **v0.68.0** (adds per-model `DisplayName`).

### Removed

- **tracker-only short model aliases** (`sonnet-4-6`, `claude-haiku`, `gpt5.4`,
  `4o`, `codex`, …) that only the hand-maintained catalog carried (#570). dippin
  does not carry them, so reference models by their full dippin ID (dippin's own
  `family@selector` / version-fold aliases still resolve). No example, doc, or
  built-in workflow used the dropped short forms.

### Documentation

- **build_product vs build_product_with_superspec** documented (when to use
  which); spec-coherence preflight backported into build_product; examples/ vs
  workflows/ duplication resolved (#307, #256).
- **Design analyses** (proposals, no engine change): verification cadence /
  `VerifyMilestone` cost (#490), review fan-out cost asymmetry (#353), run-flag
  presets (#463), and VerifyMilestone test-fidelity heuristics (#532).

## [0.65.0] - 2026-08-24

### Added

- **Subscription usage-limit is now a resumable pause, not a retry-then-hard-fail**
  (#590, #591). A Claude subscription usage-limit (Max/Team/Pro rolling cap —
  "you've reached your usage limit, resets at X") is a 429-shaped, time-reset
  signal that is **not** `insufficient_quota`/`credit balance`, so it previously
  slipped past `llm.IsBillingError`, got retried into the same wall, and
  eventually hard-failed — discarding the checkpoint and preserved WIP. It now
  routes to the resumable `OutcomePausedBilling` terminal (checkpoint + preserved
  work + `tracker -r` resume), **non-retrying** (retry just re-hits the cap), on
  both the native and claude-code backends. New `llm.IsUsageLimit` (kept
  deliberately separate from `IsBillingError` so it never reaches the retry
  middleware) and `llm.UsageLimitResetAt` classify the signal and parse its reset
  time. The genuine transient-429 retry path is unchanged (regression-tested).
- **`PauseError` and the `billing_paused` event carry a `ResumeAfter` reset
  timestamp** (#591). New `pipeline.NewPauseErrorAt` populates an optional
  `ResumeAfter time.Time` (zero = unknown) from the usage-limit reset; it is
  serialized as `resume_after` (RFC3339) across all three parity-locked schemas
  (`activity.jsonl`, the `--json` StreamEvent wire, and the activity reader) so a
  downstream scheduler can hold a paused run until the subscription resets rather
  than relaunching straight into the same cap. Existing `NewPauseError` callers
  are untouched.

## [0.64.0] - 2026-08-21

### Added

- **Stream-idle / read deadline on the Anthropic, OpenAI, and Gemini streaming
  adapters** (#575, #576, #577). A hung provider stream that opens then goes
  byte-silent no longer blocks the caller forever: an idle guard keyed on raw
  SSE socket bytes cancels the read after a configurable deadline
  (`llm.DefaultStreamIdleTimeout`, 10m; override per adapter via
  `WithStreamIdleTimeout`) and surfaces a **retryable** `llm.StreamError`
  (`errors.Is(err, llm.ErrStreamIdle)`) that composes with the #574 turn-level
  retry. The deadline sits comfortably above the longest observed legitimate
  turn (~304.5s for sonnet; gpt-5 has 32s+ silent reasoning gaps), and keys on
  socket bytes — not tracker StreamEvents — so a keepalive-paced but slow stream
  is never aborted (#577). Critically, `classifySSERead` no longer folds an
  idle-timeout context cancel into a clean EOF: that path previously closed the
  channel with no `EventError` and no `EventFinish`, silently truncating the
  turn instead of retrying (#576). A genuine caller/shutdown cancel still stops
  cleanly. Streaming requests are no longer bound by the crude 5-minute total
  HTTP client timeout (which would sever a legitimate 304.5s turn) — the idle
  deadline is the streaming bound.

### Tooling & verification

- **Re-bucketed the companion-binary changelog entries and gave the aux binaries
  their own labeled home (#587, #588).** `tracker-conformance` / `tracker-swebench`
  entries now live under a `### Tooling & verification` group instead of
  interleaving with product changes; `site/content/cli.html` presents them as
  companion binaries rather than peers of the product CLI; and a new
  `site/content/verify.html` ("How we verify tracker") frames golden-trace
  conformance as the lockstep drift guarantee (versioned with each tag, see
  `docs/architecture/embedding.md` §5) alongside the complexity ratchet, the
  docs-drift gate, and provider round-trip tests. Docs/positional only — no code,
  build, or release path changed.

### Changed

- **Homepage reframed around the trust story** (#578, #579, #580). The hero now
  leads with "Multi-agent pipelines you can trust to run unattended" and three
  proof bullets (halt at $5 not $500 · git-committed, tamper-evident audit +
  `tracker diagnose` · Linux `writable_paths` sandbox); all four guardrails are
  surfaced as named cards with honest-limits notes (the tamper-evident audit and
  the sandbox were previously invisible, and `diagnose` was buried in the install
  steps); a GitHub-stars badge and a reserved (empty) Benchmarks slot were added
  — with **no** SWE-bench number until #465 lands a real scored run.
- **Standardized "Tracker by 2389" and qualified "Dippin"** (#582, #584). Titles,
  OG metadata, and JSON-LD site identity now read "Tracker by 2389" (copy only —
  the `tracker` binary, module path, `TRACKER_*` env vars, and `.tracker/` state
  dirs are untouched); "Dippin" is qualified on first mention as "Dippin, our
  pipeline DSL".

## [0.63.14] - 2026-08-21

### Changed

- **Context compaction now reads the real per-model context window straight from
  dippin for every priced model** (#572). Refines the earlier catalog-only lookup:
  a new `llm.ModelContextWindow(provider, model)` resolves the window from
  `dippin-lang/pricing` for EVERY model dippin prices — not just the ~26
  hand-catalogued ones — including tail-provider models (e.g. Cohere
  `command-a-03-2025` → 256K, the case the catalog-only path missed) and
  un-pinned `family@selector` aliases (e.g. `opus@latest`). Behavior is otherwise
  preserved: the real window is used only when the operator left the generic
  200K default in place; an unknown (0) window keeps the 200K fallback; an
  explicitly configured limit is always respected.
- Bumped `dippin-lang` dependency to **v0.67.0** (adds `pricing.ResolveModelRef`
  for `family@selector` alias resolution).

## [0.63.13] - 2026-08-21

### Fixed

- **A retried mid-stream attempt no longer leaves dangling partial content in the
  trace** (#550). When a streaming call aborts mid-flight (now more common with
  the #574 completion-retry), the failed attempt emitted its partial text /
  reasoning deltas to trace observers and then just stopped — no terminal event —
  so the activity log showed the aborted partial next to the successful retry.
  The client now emits an explicit `aborted` finish boundary for the failed
  attempt's CallID, so a trace reader can collapse it. **Cost/usage was never
  affected**: usage is recorded once from the final successful response (the token
  tracker records only on success), never from streamed trace deltas — now pinned
  by a regression test.

## [0.63.12] - 2026-08-21

### Fixed

- **A single truncated / over-long / empty streamed content block no longer
  fatally aborts the whole turn** (#573). The SSE parser moved from a capped
  `bufio.Scanner` (1 MB) to an uncapped `bufio.Reader.ReadBytes` loop, so a
  >1 MB tool_use / thinking delta is read in full instead of truncated into a
  fatal `unexpected end of JSON input`; an unparseable `content_block_delta` is
  now skipped (non-fatal — the block's stop and the message finish still arrive);
  and empty keep-alive data lines are skipped. Applied to all three native
  adapters (Anthropic, OpenAI, Google) — the whole bug class.
- **A late transient stream error no longer re-runs the entire node, discarding a
  deep multi-turn episode** (#574). A genuine transient mid-stream read failure
  (connection reset / timeout / unexpected EOF) now surfaces as a retryable
  `llm.StreamError`, so the retry middleware re-issues the *completion* with the
  accumulated message history — resuming the episode — instead of the error
  escaping to a full node retry that throws away every completed turn. A ~48-turn
  agent episode that used to thrash 3× on one bad delta now continues.

## [0.63.11] - 2026-08-12

### Fixed

- **Context compaction now uses the model's real context window** (#572).
  Previously the compactor's limit was a fixed 200K default regardless of model,
  so a 1M-window model (Opus 5, Sonnet 4.6, Gemini 2.5, GPT-4.1) was compacted as
  if it had 200K — dropping context it could easily have kept — and a
  sub-200K model could overrun. The limit is now derived from the model's
  (dippin-sourced) context window whenever the operator hasn't set an explicit
  `ContextWindowLimit`; an explicit limit is always respected.

### Changed

- **Removed tracker's hand-maintained cache multipliers** (#570). dippin now
  carries verified cache read *and* write rates for every model tracker uses
  (0 write-gaps), so the catalog no longer carries cache multipliers — it is
  now pure identity (id / provider / display name / aliases). The cache-pricing
  guard test asserts the *effective billed rate* via `EstimateCost` (dippin-
  sourced) rather than a catalog field, so it still catches a wrong cache rate
  end-to-end. The only field the catalog still hand-maintains is display name
  (dippin#267).

## [0.63.10] - 2026-08-12

### Changed

- **dippin-lang pinned to v0.66.2** — dippin finished populating capability
  metadata for all 11 providers (98/111 capabilities, 88/111 context windows),
  closing the population half of dippin#267. tracker's three native providers
  already source capabilities from dippin (v0.63.9), so this bump is small: it
  refreshes the drift-gated website Models table and surfaces 5 newly-deprecated
  models (Cohere `command-r`/`command-r-plus`; Mistral `ministral-8b`/
  `mistral-medium-3-1-2508`/`mistral-nemo`) as retired. No tracker code change
  beyond the pin.

## [0.63.9] - 2026-08-12

### Fixed

- **Corrected wrong model context-window / max-output metadata by sourcing it from
  dippin.** dippin v0.66.1 populated verified capability data for Anthropic, OpenAI,
  and Gemini (49 models) — which revealed that **15 of tracker's 26 hand-maintained
  catalog entries were wrong**, some materially: `claude-fable-5` was guessed at a
  200K context window (actually **1M**), `gpt-5.2` at 128K (actually **400K**),
  `claude-sonnet-5`/`sonnet-4-6` max-output at 64K (actually **128K**). A wrong
  context window mis-tunes context compaction (premature compaction or overflow).
  All 15 are now correct because dippin is authoritative.

### Changed

- **dippin-lang pinned to v0.66.1; retired tracker's hand-maintained capability
  data (#570/#571).** `GetModelInfo` and `ListModels` now source context window,
  max output, and tool/vision/reasoning capabilities from `dippin-lang/pricing`;
  the catalog carries only identity (id / provider / display name / aliases) and
  the per-model cache-write premium. Removed 130 hand-maintained capability-field
  lines. A guard test (`TestCatalogCapabilitiesComeFromDippin`) fails if a
  capability value is ever re-added for a model dippin populates, so this can't
  regress. A catalog fallback remains only for models dippin hasn't populated yet
  (the non-big-three tail, landing in later dippin batches).

## [0.63.8] - 2026-08-12

### Changed

- **dippin-lang pinned to v0.66.0**, adopting the catalog metadata that lets
  tracker start retiring its parallel model catalog (#571 / dippin#267 + #270):
  - **Capability metadata now prefers dippin.** `GetModelInfo` reads
    `ContextWindow` / `MaxOutput` / `Capabilities` from `dippin-lang/pricing` where
    dippin has populated them, falling back to the hand-maintained catalog where it
    hasn't (dippin is filling these in verified per-provider batches — 0 populated
    at this pin, so today's behavior is unchanged, but the catalog's capability
    fields stop being consulted the moment dippin fills a model in). This is the
    incremental path to retiring the parallel catalog (#570).
  - **Cache overlay scoped to dippin's `CacheGaps()`.** tracker's default cache
    rate now demonstrably applies *only* to the exact priced models dippin still
    lacks a cache rate for; a new guard test (`TestCacheOverlayScopeMatchesDippinGaps`)
    fails if tracker ever guesses a rate for a model dippin prices, keeping the two
    gap definitions in lockstep as dippin's shrinks.
  - The website Models table regenerated from v0.66.0 (106 models). DIP161
    (deprecated-model pin lint) surfaces via `tracker validate` and complements the
    existing gateway-aware `tracker doctor` warning; `pricing.ResolveAlias`
    (family/@latest references) is available for a later adoption.

## [0.63.7] - 2026-08-12

### Added

- **Website: a canonical "Models & Providers" page** — backends, native providers
  + keys, gateway routing, cost governance, and a complete model catalog with
  prices. The model table is **generated from `dippin-lang/pricing`** (the pinned
  version) by `scripts/gen/models` and **drift-gated** (`scripts/docs/gate.sh
  models`, wired into the pre-commit hook + `make docs-check` + CI): a dippin bump
  that changes prices or models fails the build until the table is regenerated, so
  the site can never show a price or model list that disagrees with the engine.
  Models, providers, and prices are DRY-derived from dippin — never a second
  hand-maintained list.
- **`claude-opus-4-8` added to the capability catalog** — it was priced by dippin
  but missing from `llm/catalog.go`.

### Changed

- **Website navigation regrouped into sections** (Concepts / Reference / Project)
  with dropdowns, so the growing page set stays scannable; the new Models &
  Providers page lives under Reference, and the homepage provider teaser links to
  it.

## [0.63.6] - 2026-08-11

### Added

- **Claude 5 models in the capability catalog** — `claude-opus-5`,
  `claude-sonnet-5`, `claude-fable-5` (aliases `opus-5`/`sonnet-5`/`fable-5`, and
  the bare `claude-opus`/`claude-sonnet`/`claude-fable` now resolve to the Claude 5
  flagships). With #567/#568 fixed (v0.63.4/v0.63.5) and dippin v0.64.0 pricing all
  three, the Claude 5 family is fully usable. Capability metadata mirrors the prior
  flagship generation (opus-4-7 / sonnet-4-6) pending confirmed published Claude 5
  specs; `fable-5` uses a conservative 200K context window (its tier is
  unconfirmed) so it fails safe toward earlier compaction rather than overflow.
  `TestCatalogModelsArePricedByDippin` guards that all three stay priced.

### Changed

- **Docs + website refreshed for Claude 5** — the homepage model showcase and the
  illustrative `model:` examples across the site and README now lead with the
  Claude 5 family, and `docs/architecture/llm.md` documents the empty-thinking /
  empty-tool-input replay faithfulness (#567/#568) and the conformance harness.

## [0.63.5] - 2026-08-11

### Fixed

- **Anthropic: no-argument tool calls could lose the required `input` field on
  streaming replay** (#568) — the same bug class as #567, surfaced by the new
  conformance harness below. A tool call that streams no argument deltas
  accumulated an empty `Arguments`, which `omitempty` then dropped on replay
  (`tool_use` requires `"input":{}`), producing Anthropic 400 `input: Field
  required`. Fixed at the source: `StreamAccumulator` now normalizes an empty
  tool-call argument to `{}`, so every consumer — checkpoints, traces, and each
  provider's request serializer — sees a well-formed value.

### Added

- **Provider round-trip conformance harness** — a CI gate that mechanically
  catches the "`omitempty` drops a required-but-empty field on replay" bug class
  (#567/#568) across Anthropic, OpenAI, and Google, so a lossy translate struct
  fails `go test` before any model hits it in production. Two complementary
  checks: a **dynamic replay-fidelity test** per provider (parse a response block,
  re-serialize it as a request via the real translation path — including the
  stream-accumulator path — and assert every schema-required key survives), and a
  **static structural guard** that reflects over the request structs and flags any
  "empty-is-a-legitimate-value" required field that is a droppable value-type
  `omitempty` (the #567 `*string` fix is double-pinned by both). OpenAI's request
  path is already immune (no `omitempty` on required fields); Google's optional
  `thoughtSignature` round-trips in both directions.

## [0.63.4] - 2026-08-11

### Fixed

- **Anthropic: empty-thinking blocks lost their required `thinking` field on
  replay** (#567) — a compatibility break with Sonnet 5 / Opus 5 / Fable 5. Those
  models default to *omitted* thinking and return a signature-bearing block with
  an empty `thinking` string (`{"type":"thinking","thinking":"","signature":"…"}`).
  Tracker preserved the block but the request serializer's `Thinking string`
  field with `omitempty` dropped the empty string, emitting
  `{"type":"thinking","signature":"…"}`. Anthropic then rejected the next request
  (`messages.N.content.0.thinking.thinking: Field required`), breaking every
  multi-turn / tool-use run on those models. Fixed by making the shared
  `anthropicContent.Thinking` a `*string`: a signature-only block serializes
  `"thinking":""` (present), while a nil pointer keeps the field omitted for the
  text/tool blocks that share the struct. (Older models returned non-empty
  summarized thinking, so the bug stayed hidden.) Response-parse and stream paths
  were already correct and untouched.

## [0.63.3] - 2026-08-11

### Changed

- **dippin-lang pinned to v0.64.0** (from v0.63.0). v0.64 fixes all three items
  tracker filed while externalizing the bundled workflows onto file-directives:
  - **`dipx.OpenReader(ctx, io.ReaderAt, size)`** (dippin#247) — load an embedded
    `.dipx` straight from bytes, so the planned `.dipx`-built-in delivery can skip
    the interim temp-file bridge entirely. (Consumed when that switch lands.)
  - **The `defaults` prompt cascade no longer breaks passthrough** (dippin#248) —
    a `prompt_prefix`/`prompt_suffix` cascade previously synthesized a prompt on
    body-less `start:`/`exit:` agents, which tracker's `ensureStartExitNodes` then
    ran as real LLM turns. dippin now skips the cascade on any agent with no own
    prompt, so a shared-prefix-fragment refactor stays inert on structural nodes —
    **no `prompt_prefix: none` opt-out needed** (verified: Start/Exit stay at
    promptLen 0 under a `defaults: prompt_prefix_file:`, while real agents still
    receive the prefix).
  - **The fixed `\n\n` prefix→body→suffix join separator is now documented**
    (dippin#249).
  Transparent adoption — no tracker code change; all examples remain A-grade,
  golden/complexity/docs unchanged.

## [0.63.2] - 2026-08-10

### Changed

- **dippin-lang pinned to v0.63.0** (from v0.62.1). v0.63 renames the dip-2
  subgraph call-site binding keyword from `params:` to **`inputs:`** (dippin#227,
  completing the inputs epic's call-site half); dip-1 keeps `params:`, and dip-2
  now *rejects* `params:` on a subgraph (pointing to `inputs:`). Both spellings
  parse to the same IR field (`SubgraphConfig.Params`), which tracker's adapter
  already serializes to the `subgraph_params` attr the runtime reads — so the
  new keyword is adopted with **no code change**. Added a round-trip regression
  (`TestSubgraphInputs_Dip2InputsKeywordRoundTrips`) proving a dip-2 `inputs:`
  binding reaches `subgraph_params` through the real v0.63.0 parser. tracker's
  built-in examples are dip-1, so their subgraph `params:` bindings are
  unaffected; all remain A-grade.

## [0.63.1] - 2026-08-10

### Changed

- **dippin-lang pinned to v0.62.1** (from v0.62.0). v0.62.1 marks Mistral and
  Cohere as *verified* to have no cached-input discount (dippin#241, closing the
  #232 tail) by giving them a `cache_read_mult` of `1.0` — cache reads bill at the
  full input rate. tracker's cache overlay already self-disables for any model
  dippin prices cache for (the `CacheReadMult > 0` guard), so a `1.0` is deferred
  to exactly like any other supplied rate: **no code change, no drift.** The
  overlay's fallback set shrinks to just MiniMax and Qwen — the last two providers
  dippin hasn't yet verified — for which tracker still applies its `0.1×` default.

## [0.63.0] - 2026-08-10

### Added

- **`tracker doctor` warns on models retired from the first-party provider API.**
  When checking a pipeline file, doctor now flags any node that pins a model
  dippin marks `Deprecated` (`llm.IsDeprecated`, driven by dippin's
  `ModelPrice.Deprecated`) — these 404 on the first-party endpoint but still bill
  through a Bedrock/Vertex passthrough. The warning is **suppressed when a gateway
  is configured** (`TRACKER_GATEWAY_URL`/`TRACKER_GATEWAY_KIND`), since the model
  then routes to a passthrough platform where it remains available. Catches
  "you pinned a retired model" before a first-party run 404s.

## [0.62.2] - 2026-08-10

### Changed

- **dippin-lang pinned to v0.62.0** (from v0.61.0). v0.62 adds a workflow-level
  `defaults: system_prompt_file:` fallback (dippin#72) — a shared system prompt
  for agents that declare none of their own. Fully resolved by dippin's parser
  cascade into each node's `system_prompt` (an agent with its own is untouched),
  so tracker reads the resolved value with **no adapter change** — verified an
  agent without a system prompt inherits the shared default and one with its own
  keeps it. All examples remain A-grade; golden/complexity unchanged.

## [0.62.1] - 2026-08-10

### Changed

- **dippin-lang pinned to v0.61.0** (from v0.59.1). v0.61 ships cache-read rates
  for **DeepSeek/GLM/Grok/Kimi** (dippin#232, which tracker filed), so tracker's
  cache overlay self-disables for those too — it now covers only the shrinking
  remainder (Mistral, Cohere, MiniMax, Qwen) until dippin prices them. No tracker
  code change (the overlay's self-disable guard already checks the absolute
  cached-input price dippin uses for these); all examples remain A-grade;
  golden/complexity unchanged. (v0.60 was dippin-internal: pricing-sync
  suppress-list #211, doctor cross-file DIP146 #101 — no tracker impact.)

## [0.62.0] - 2026-08-10

### Added

- **Subgraph call-site input binding (#556) — the declared-inputs epic is complete.**
  A `subgraph … params:` call site now drives the referenced child's declared
  `inputs` the same way a top-level run does: `SubgraphHandler` validates the
  parent's `subgraph_params` against the child graph's declared value-kind inputs
  (text/number/bool/enum), fails closed on a missing-required or invalid value,
  and seeds the child's closed `${inputs.*}` namespace. This is the runtime half
  of dippin's DIP160 cross-file arity lint (requires dippin ≥ v0.58). `file` and
  `secret` inputs are not bindable from a subgraph call site (an inline params
  string can't be staged to a 0600 file) — they are filtered out and the child
  resolves them by its own means (a top-level staged input, a repo file, a
  default). A params key that is a workflow var, not a declared input, is not an
  error.

### Changed

- **dippin-lang pinned to v0.59.1** (from v0.58.0; #563). v0.59.0 ships Option A
  for the dip-2 retry channel (the design tracker confirmed in #560):
  `retry_target` and `fallback_retry_target` are node attributes the engine
  already reads — both the dip-1 spelling (`fallback_target`) and dip-2
  (`fallback_retry_target`) map to the same IR field (`RetryConfig.FallbackTarget`),
  which the adapter emits as `fallback_retry_target` and `handleRetryExhausted`
  reads. So `dippin fmt --migrate` is now lossless (no more silent self-retry /
  terminal-halt from dippin#186) with **no tracker engine change**.
- **Dropped tracker's OpenAI cache-rate override** — dippin **v0.59.1** fixed the
  per-family OpenAI `cache_read_mult` (gpt-4o 0.5×, gpt-4.1 0.25×; dippin#225,
  which tracker reported), so tracker's cache overlay reverts to its clean
  self-disabling form: dippin is now authoritative for Anthropic/Gemini/OpenAI
  cache pricing, and the overlay only fills the still-unpriced tail providers
  (DeepSeek, Mistral, Cohere, xAI, Z.AI, Moonshot, MiniMax, Qwen — the remaining
  half of #558). All examples remain A-grade; golden/complexity unchanged.
  (v0.59 also adds `ModelPrice.Deprecated`, dippin#224.)

## [0.61.2] - 2026-08-10

### Changed

- **dippin-lang pinned to v0.58.0** (from v0.57.0). v0.58 adds **DIP160** — a
  cross-file lint that flags a `subgraph … params:` call site omitting a required
  input of the referenced child (inputs epic #190 Phase 3). Lint-only, no
  API/schema/pricing change; all example pipelines (including the five with
  subgraph nodes) remain A-grade. This is the declaration-side half of the
  subgraph input-binding story; the engine runtime half (tracker#556) is now
  unblocked — dippin reused the existing `params:` map as the binding (dippin#227).

## [0.61.1] - 2026-08-10

### Changed

- **dippin-lang pinned to v0.57.0** (from v0.56.0; #562), adopting three fixes
  that came out of tracker's earlier adoption:
  - **`gpt-5.2-codex` now prices** (dippin#209) — it billed at $0 and escaped
    `--max-cost`; dippin added it at the `gpt-5.2` rate. The phantom
    `gpt-5.2-mini` (no pricing source anywhere) was dropped from tracker's
    capability catalog. The known-unpriced allowlist is now empty.
  - **DIP159 false-positive fixed** (dippin#215) — `file`/`secret` inputs
    consumed by staged path no longer trip the dead-input lint, so the flagships'
    cosmetic `${inputs.spec}` prompt-mention workaround was removed. All examples
    stay A-grade.
  - **Cache rates in `prices.json`** (dippin#210) — tracker now sources cache
    pricing straight from dippin for Anthropic, Gemini, and the GPT-5 family. It
    **keeps its own per-model cache overrides for the gpt-4o (0.5×) and gpt-4.1
    (0.25×) families**, because dippin v0.57 applies a flat 0.1× read to all
    OpenAI models, which would underprice those five models' cache reads 2.5–5×
    (reported dippin#225). tracker's overlay now lets an explicit per-model
    override win over dippin's rate; providers dippin hasn't priced cache for yet
    still use tracker's defaults (remaining half of #558).

## [0.61.0] - 2026-08-10

### Security

- **Authoritative checkpoint relocated out of the tool-reachable workdir (#559).**
  `checkpoint.json` is authoritative for resume — its `EdgeSelections` pick the
  next edge and its `Context` is restored — yet it lived at
  `<workDir>/.tracker/runs/<runID>/`, reachable by an unjailed tool subprocess
  (`cmd.Dir=workDir`) which could tamper it to inject control flow / context on
  the next `tracker -r`. The authoritative copy now lives in the secure state dir
  (`pipeline.SecureCheckpointPath`, the same `$XDG_STATE_HOME/tracker/runs/<runID>/`
  location as the activity log, #213), and `ResolveCheckpoint` reads it
  secure-first (legacy workdir path is a fallback for pre-#559 / archive-moved
  runs). A best-effort snapshot is still written under the artifact dir so
  read-only tooling (`diagnose`/`audit`/`run-manifest`) keeps working — that
  snapshot is not authoritative, so a tampered snapshot corrupts only
  diagnostics, never resume routing. An explicit `Config.CheckpointDir` /
  `WithCheckpointPath` is honored as-is. Residual (same as the activity log):
  relocation removes the relative-path tamper vector, not the absolute-path reach
  of a same-UID process; the `writable_paths` jail remains the boundary for an
  untrusted tool node.

## [0.60.3] - 2026-08-10

### Fixed

- **In-flight tool call no longer dropped on stream truncation (#546).**
  `StreamAccumulator` finalized a tool call into the response only on
  `EventToolCallEnd` (or the next tool's start). A stream truncated mid-tool-call
  — `ToolCallStart` + deltas with no End and no Finish (dropped connection /
  provider truncation) — left the in-flight call un-flushed, so `Response()`
  silently dropped it and the response looked like the model called no tool.
  `Response()` now flushes any in-flight tool call (with its partial arguments)
  so the fail-closed truncated-tool-call guard and tool dispatch act on it
  instead of it vanishing.

### Changed

- **dippin-lang pinned to v0.56.0** (from v0.55.0; #561). v0.56 adds inputs
  Phase 2 declaration lints (DIP158 constraint validation, DIP159 dead-input
  warning) — no API/schema/pricing change. `build_product` /
  `build_product_with_superspec` now reference `${inputs.spec}` in their
  spec-analysis prompt (provenance note, DIP157-safe) so DIP159 doesn't
  false-positive the staged `spec` file input; all examples stay A-grade.
  (The DIP159-vs-staged-input pincer is reported upstream: dippin-lang#215.)

## [0.60.2] - 2026-08-10

### Changed

- **dippin-lang pinned to v0.55.0** (from v0.54.0). All example pipelines remain
  A-grade under `dippin doctor`; golden traces, complexity, and the pricing
  integration (#558) unchanged. (The `gpt-5.2-codex` / `gpt-5.2-mini` catalog
  entries dippin still doesn't price remain in the known-unpriced allowlist.)

## [0.60.1] - 2026-08-10

### Security

- **Checkpoint atomic write is now `O_NOFOLLOW` / symlink-refusing (#559,
  partial).** `checkpoint.json` sits in the tool-reachable workdir, so an
  unjailed tool subprocess could pre-plant a symlink at `checkpoint.json.tmp` to
  redirect the runtime's own checkpoint write through it to an outside target (a
  write-anywhere primitive). The temp write now refuses a symlink at that path,
  matching the activity-log/capture-file hardening (#529). Note: this closes the
  *hijack-the-write* vector; the checkpoint remaining workdir-resident and
  authoritative-on-resume (tamper → control-flow injection) is tracked in #559 —
  keep tool nodes jailed with `writable_paths` as the mitigation.

## [0.60.0] - 2026-08-08

### Added

- **Secret inputs are now supported (#555).** A `secret`-kind input (previously
  refused) is staged to a 0600 file at `<workDir>/.tracker/inputs/<name>` and
  `${inputs.<name>}` resolves to the **path**, never the value — so the secret
  never enters a prompt, the provider wire, the trace, or the checkpoint. Supply
  it with `tracker.SecretInput(name, value)` and read it from the staged path in
  a tool (`API_KEY=$(cat "$path")`). `.tracker/` is now git-excluded from artifact
  repos (via `.git/info/exclude`) so staged inputs — especially secrets — never
  reach a commit or the exported bundle. Residuals (documented): the 0600 file on
  same-UID local disk, and the value on the provider wire once the agent uses it.

## [0.59.1] - 2026-08-08

### Fixed

- **Server `Retry-After` is now honored on rate-limit retries (#549).** The retry
  middleware's `backoffDelay` read `RateLimitError.RetryAfter`, but no code path
  populated it — a dead branch, so every 429 retry used local exponential backoff
  regardless of the server's requested delay (risking harder throttling / faster
  quota burn). Adapters now parse the `Retry-After` header (integer seconds or
  HTTP-date) and populate it; `backoffDelay` honors it via `errors.As` (so a
  *wrapped* `RateLimitError` counts too), capped at 2 minutes so a hostile/mistaken
  header can't stall a run.

## [0.59.0] - 2026-08-07

### Fixed

- **`build_product` / `build_product_with_superspec` DIP157 lint error.** The
  Setup comment explaining the spec-file staging contained the literal token
  `${inputs.spec}`; dippin's DIP157 linter scans the command body (comments
  included) and flagged it as an error, dropping the flagship workflows below
  grade A under dippin ≥ v0.51 (shipped that way in v0.58.0). Reworded — both
  back to grade A, 0 errors/0 warnings.

### Changed

- **LLM model prices now come from `dippin-lang/pricing` — the single source of
  truth (#558).** tracker's hand-maintained price table is retired: base
  input/output rates and model resolution (aliases + the dotted/dashed version
  fold) come from dippin's `pricing` package; `EstimateCost` maps `llm.Usage`
  and calls `pricing.Cost`, so there is one cost implementation and nothing to
  drift. Requires **dippin-lang ≥ v0.53** (pins v0.54.0). `llm.ModelInfo` drops
  the `InputCostPerM`/`OutputCostPerM` fields (capability metadata and cache
  multipliers stay). The #518 published-price drift test moved down to dippin.
  - **Reasoning tokens are not double-counted:** `llm.Usage.OutputTokens`
    already includes reasoning, so the mapping passes `Reasoning: 0` (dippin's
    `Cost` bills its `Reasoning` field as additional output).
  - **Cache pricing is retained in tracker for now (#558 caveat):** dippin's
    `prices.json` does not yet carry cache rates, so tracker overlays its own
    per-model cache read/write multipliers onto dippin's base input rate — the
    overlay is skipped automatically once dippin ships cache rates. Without this,
    Anthropic prompt-cache traffic would price at $0.
  - A new guard test (`TestCatalogModelsArePricedByDippin`) fails if a catalog
    model stops being priced by dippin (it would silently cost $0 and escape
    `--max-cost`); `gpt-5.2-codex` and `gpt-5.2-mini` are the two currently
    known-unpriced entries (dippin carries `gpt-5.3-codex` / no 5.2-mini).

## [0.58.1] - 2026-08-07

### Fixed

- **Pipe-to-shell denylist bypass (#554).** The built-in `tool_command` denylist
  patterns (`* | sh`, `curl * | *`, …) are written with spaces around the pipe,
  but `checkCommandDenylist` never normalized pipe spacing — so `curl x|sh`,
  `cat p|bash`, and half-spaced variants evaded every pattern. Pipe operators are
  now normalized to ` | ` before matching (statements are already split on `||`,
  so a remaining `|` is a single pipe). The Landlock jail remains the real
  enforcement; this restores the defense-in-depth guard's stated behavior.

### Security

- **`inputs.*` reserved from declared writes.** An agent node declaring
  `writes: inputs.foo` would land LLM output where `${inputs.foo}` reads it,
  forging a "caller input" downstream; declared-writes now refuses the
  caller-input namespace (alongside the existing tool_command safe-key / signal /
  route reservations).
- **Audit-log threat model clarified.** Documented that an *unjailed* tool
  subprocess (same UID, given `TRACKER_RUN_ID`) can reach and truncate/delete the
  relocated secure activity log — an inherent same-UID residual, not a new bug;
  the sentinel detects injected (not deleted) lines, and the `writable_paths`
  jail is the boundary for untrusted tool nodes.

## [0.58.0] - 2026-08-07

### Added

- **Declared pipeline inputs — introspect, validate, inject (#553).** A workflow's
  dippin `inputs` block (dippin #190, requires dippin ≥ v0.51) is now a first-class
  engine contract:
  - `tracker.DescribeInputs(source, format)` returns the declared schema
    (`[]pipeline.InputSpec`) without running — the read-only introspection a host
    uses to render a form or ask conversationally.
  - `tracker.ValidateInputs(specs, values)` returns structured, per-input errors
    (`[]pipeline.InputError`: missing_required, type_mismatch, pattern, range,
    length, enum, unknown_kind, unknown_input) so a host can gate a request and
    re-prompt precisely before committing a run.
  - `Config.Inputs` (`[]tracker.Input`, via `StringInput`/`FileInput`) supplies
    values; they are validated at run start and a missing required input or a
    constraint violation **fails closed before any node executes** (an
    `*InputValidationError`) instead of expanding to empty string mid-run.
  - Values are injected into a dedicated, closed `${inputs.name}` expansion
    namespace that is **untrusted by construction** — blocked wholesale from
    `tool_command` interpolation (the write-to-file-then-read pattern applies),
    the same posture as LLM-origin `ctx.*` keys.
  - A required input satisfied by an empty/whitespace value is rejected
    (`missing_required`) — the "run proceeds with nothing" failure this feature
    exists to prevent.
  - **File inputs are staged** into `<workDir>/.tracker/inputs/<name>` — a fixed,
    deterministic path derived from the declared name — at run start (path via
    `FileInput`, inline bytes via `FileInputBytes`), written `0600`/`O_NOFOLLOW`
    with a 10 MiB cap. `${inputs.<name>}` resolves to the staged relative path, so
    a workflow's shell reads the staged file directly (never the untrusted value —
    DIP157-safe). **`build_product` and `build_product_with_superspec` now declare
    a `spec` file input** and adopt the staged file as `SPEC.md` (falling back to a
    repo `SPEC.md` when unsupplied), so a host can drive the flagship build
    headlessly.
  - A pipeline that declares no inputs is byte-for-byte unaffected. A supplied
    `secret` value is **refused** (`unsupported_kind`) rather than persisted in
    cleartext; secret-value redaction and subgraph call-site binding are the
    remaining follow-ups (see the design spec under `docs/superpowers/specs/`).
  - **Resume-safe:** on `ResumeRunID` resume, a required input that is not
    re-supplied is not re-required (the checkpoint restores the original run's
    values and staged files persist in the run dir); a re-supplied *invalid*
    value is still rejected.
  - Requires **dippin-lang ≥ v0.51** (the `inputs` IR).

### Changed

- **dippin-lang pinned to v0.51.1** (from v0.49.0). v0.51 adds the native
  `inputs` declaration IR (dippin #190). All example pipelines remain A-grade
  under `dippin doctor`; golden traces unchanged.

### Fixed

- **RunManager.Cancel now unblocks a run parked at a webhook human gate (#551).**
  `WebhookInterviewer` did not implement `ContextSetter`, so cancelling a run's
  context left a gate parked here selecting only on its callback channel, its
  ~10-minute timeout, and an internal `canceled` channel that `Cancel` never
  touches — the run stayed `RunRunning` and leaked its capacity slot and
  `execute` goroutine until the timeout fired. The interviewer now implements
  `ContextSetter` and releases the gate on pipeline-context cancellation, matching
  the Slack `ThreadInterviewer`.
- **RunManager workdir isolation no longer collides on sanitized keys (#552).**
  Distinct run keys differing only in characters `sanitizeKey` folds to `_`
  (e.g. `feature/x` vs `feature_x`) derived the same isolated workdir under
  `WithWorkDirBase`, while the active-key guard keys on the raw key — so both
  ran concurrently and corrupted one shared working tree. The per-run directory
  now appends a short deterministic hash of the raw key, making the mapping
  injective (and stable across resume).

## [0.57.0] - 2026-08-06

### Fixed

- **Quota-exhaustion 429s now pause resumably instead of burning retries
  (#547, CRITICAL).** OpenAI/compat return account credit/quota exhaustion
  (`insufficient_quota`) as an HTTP 429, which `ErrorFromStatusCode` mapped to a
  retryable `RateLimitError` by status code alone — so an exhausted client key
  was retried against the empty balance, never recognized as billing
  (`IsBillingError` short-circuits on a retryable error), never paused (#487),
  and never failed over (#486). A 429 whose body signals exhaustion now maps to
  a non-retryable `QuotaExceededError` (a plain rate-limit 429 stays retryable),
  matching the SSE path and routing to the resumable `paused_billing` terminal.
- **claude-code auth/budget/OOM errors now hard-fail instead of retrying a dead
  credential (#548).** `collectResult` flattened `classifyError`'s verdict to a
  plain error, so `handleRunError` missed it and defaulted to retry — an invalid
  API key, a spending-limit hit, or an OOM (exit 137) was retried against a
  permanently-broken state, burning the global restart budget. A non-retry
  classification is now preserved as a fatal error and hard-fails (credit-balance
  exhaustion still routes to the resumable billing pause).

### Fixed

- **LLM provider adapters: several silent-failure classes hardened (#542, #543,
  #544, #545).** From an adversarial hunt over the SSE/streaming layer clients
  hit hardest:
  - **openai-compat truncated tool call no longer masked (#542).** A response
    truncated mid-tool-call (`finish_reason=length` with partial tool-call
    deltas) was reported as `tool_calls`, bypassing the session's fail-closed
    truncated-tool-call guard (#507) and dispatching incomplete arguments. A
    truncation/content-filter finish now wins over "has tool calls."
  - **openai-compat stream ending before `[DONE]` now fails closed (#544).** A
    clean mid-stream disconnect / proxy FIN / `Client.Timeout` dropped the
    buffered tool calls, finish, and usage and surfaced *no error* — a bogus
    "successful" empty/partial response. It now emits a truncation `EventError`.
  - **Gemini prompt-block surfaced (#543).** A safety/recitation prompt block
    (HTTP-200 with `promptFeedback.blockReason` and no candidates) was swallowed
    as a 0-token success; it now surfaces as an error.
  - **openai-compat cached/reasoning tokens counted (#545).** `cached_tokens`
    now move to the cache-read bucket (were priced at the full input rate) and
    reasoning tokens are surfaced.

## [0.56.0] - 2026-08-05

### Fixed

- **Context-window utilization now counts cache tokens, so compaction and the
  window warning actually fire under default prompt caching (#539).** With
  Anthropic auto-caching (the default), a growing conversation reports its prefix
  as `cache_read` while `InputTokens` holds only the small uncached delta. The
  tracker counted only `InputTokens`, so utilization read ~0.01 on a nearly-full
  window — the context-window warning never fired and auto-compaction never ran,
  letting context grow until a hard HTTP 400. `Update` now sums
  `InputTokens + cache-read + cache-write`. **This was silently disabling the
  entire compaction subsystem in the default configuration.**
- **Empty-response retry no longer leaves an invalid empty assistant message
  (#540).** An empty provider response left a zero-content assistant turn in
  history; on the retry it became a non-final empty-content message that
  Anthropic rejects with a 400 — so the retry meant to recover the empty response
  instead hard-failed the session. The empty assistant turn is now dropped before
  the retry prompt is injected.
- **Auto-compaction no longer progressively disables itself across repair turns
  (#541).** `compactMessages` compared an assistant-message tally to the loop's
  `currentTurn`, but planning/repair turns append assistant messages outside the
  loop counter, drifting the tally so old tool results stopped being compacted.
  It now protects the last N turns counting backward from the end, independent of
  `currentTurn`.
- **Parallel branch billing/quota pause now halts the run resumably instead of
  being masked (#538).** A fan-out branch that hit provider billing exhaustion
  returned a `PauseError` (#487), but the parallel handler flattened it to a
  plain branch fail and returned nil, so the engine's resumable-pause path never
  fired — and under the default "any" policy a sibling branch's success could
  mask the exhaustion as node **success**. The handler now propagates a branch
  `PauseError` out of `Execute` (taking precedence over the policy tally), so the
  run halts in the `paused_billing` terminal and resumes with `tracker -r`.
- **Parallel branch-target events now carry the run id (#537).** `Snapshot()`
  copies only the values namespace, so branch contexts had no `InternalKeyRunID`
  and branch-target handler events (cost-limit, manager-loop iterations) reached
  the activity log with an empty `run_id` — unattributable under a multiplexed
  event sink. `runBranch` now propagates the run id onto the branch context.
- **Memoization no longer replays a stale outcome for a node at non-full
  fidelity (#534).** The memo key hashes the node's attrs + bare-namespace
  context, but at `fidelity != full` the prompt also gets a second injected
  channel (compacted `node.<upstream>.<key>` scoped keys + `summary.<nodeID>`
  read from disk) that the key never observed — so a memo hit could replay an
  outcome produced from a now-different prompt. `computeMemoKey` now refuses
  (hard miss) when a node's effective fidelity isn't full, so memoization only
  applies where its key is sound. Over-invalidate rather than replay stale.
- **Child-propagated validation overrides no longer double-count across resume
  (#535).** A subgraph/manager_loop node's override checkpoint is saved before
  the node is marked completed, so a resume re-executed the node and appended the
  same child override again. The append now skips a child override already
  carried over from the resumed checkpoint (the seeded prior-generation window),
  while still recording a genuinely new re-occurrence in the current generation.
- **Revisited nodes no longer replay a stale edge selection on resume (#536).**
  `ClearCompleted` (the loop-restart/revisit choke point) left the node's stored
  `EdgeSelections` entry in place, so a crash in the narrow window after an
  override edge was chosen but before the new selection persisted could resume
  routing to the *prior* pass's target (silently dropping the override). The edge
  selection is now cleared whenever a node is un-completed, so resume re-evaluates.
- **Resumed runs no longer re-judge an already-passed goal gate as unsatisfied
  (#533).** `runState.nodeOutcomes` (per-node terminal status) was in-memory only
  — rebuilt empty on resume — so the exit-time goal-gate success early-return
  couldn't fire for a gate that had genuinely passed in a prior generation. A run
  interrupted after a goal gate passed but before the exit node finalized would,
  on `tracker -r`, re-enter the gate's escalation tail (wasted re-execution) or —
  with no fallback/retry target — flip the terminal status from success to
  **fail**. Node outcomes are now persisted in the checkpoint
  (`Checkpoint.NodeOutcomes`) and re-seeded on resume. Found by an adversarial
  checkpoint/resume bug-hunt; regression-tested (neuter-confirmed).

### Changed

- **Internal dedup pass (#395, partial).** Collapsed three byte-identical/
  near-identical clusters with no behavior change (golden-trace parity):
  the 6 terminal-`EngineResult` literals now go through a `runState.result()`
  helper (C3); `isStandardProvider` derives from the ordered `providerPriority`
  source instead of a duplicated switch (C4); and the byte-identical glamour
  markdown renderer shared by the review modals is now defined once (C1). The
  remaining #395 clusters (llm-adapter scaffolding, TUI runner types, engine
  emit envelope) are larger and left for opportunistic follow-up.

## [0.55.0] - 2026-08-05

### Changed

- **Grouped the tool handler's `Outcome` detail fields into a `Tool ToolDetail`
  sub-struct (#454).** `Outcome.Truncations`, `Outcome.MissingMarker`, and
  `Outcome.MissingRoute` — all populated only by the tool handler and previously
  flat on the widely-read `Outcome` struct — now live under `Outcome.Tool`, so
  the struct documents its own population rules and the zero value is
  unambiguous. Behavior-preserving (golden-trace parity). Scoped deliberately:
  `Stats`/`ChildUsage`/`ChildOverride` are cross-cutting (set by codergen *and*
  parallel), and `MissingStatus`/`OverrideActor` are single fields, so only the
  tool trio warranted grouping.

### Added

- **Numeric and regex edge-condition operators (#504).** Edge `when` conditions
  gain numeric comparison — `<`, `<=`, `>`, `>=` (float-coerced) — and a regex
  `matches` / `not matches` operator, on top of the existing
  `=`/`!=`/`contains`/`startswith`/`endswith`/`in`/`&&`/`||`. Numeric and
  `matches` operators require surrounding spaces (like `==`). Error semantics are
  split so validation stays meaningful: a malformed right-hand literal (a
  non-numeric numeric operand, an invalid regex) is an author error surfaced at
  validate time, while a non-numeric runtime value on the left warns and yields
  false (mirroring the unresolved-variable behavior) so a valid condition still
  passes `dippin doctor` against an empty context. An unspaced numeric
  comparison (`ctx.count>=5`) now fails loudly with a "use spaces" hint instead
  of silently degrading into an always-false equality.

## [0.54.0] - 2026-08-05

### Added

- **`tracker verify-tests --race` runs the Go race detector as a fidelity gate
  (#489, partial).** The `verify-tests` command already flags duplicate/
  near-duplicate test bodies; `--race` adds a `go test -race ./...` pass so a
  `VerifyMilestone`-style gate fails on tests that pass only by timing luck and
  would fail under the race detector — one of the concrete fidelity holes #489
  identified (a real data race slipped through a green verify in run
  `0aea2a4f9e95`). Opt-in (the pass compiles and runs the whole suite under
  `-race`), and a no-op for non-Go milestones (skipped when there is no `go.mod`
  or `go` toolchain). New library entry point `tracker.DetectTestRaces`. The
  race signal is anchored to the detector's `WARNING: DATA RACE` banner (not a
  bare `DATA RACE` substring, which a failing test's own output could contain),
  a cgo-unavailable / unsupported-platform run is reported as a skip rather than
  a spurious gate failure, `go.work` workspaces are recognized alongside
  `go.mod`, and a detected race's stanza is shown even when it lands mid-log
  (all from an internal fresh-eyes review of the first cut). The
  fuzzy fidelity heuristics from #489 (near-duplicate that survives literal
  normalization, tests that don't reach the code path they claim, production
  logic re-implemented inside tests) remain tracked separately as design-first
  work.

### Changed

- **Parallel fan-in join hint rides the typed `Outcome.SuggestedNextNodes`
  channel, not a raw context string (#451).** The parallel handler previously
  encoded its fan-in-join routing hint as a comma-joinable string written
  directly into the shared pipeline context (`ContextUpdates["suggested_next_nodes"]`)
  — engine-internal routing state leaking into user-visible context, with
  nothing enforcing comma-free node IDs. It now sets the typed
  `Outcome.SuggestedNextNodes []string` field (the channel that already existed
  for exactly this), and the engine's `applyOutcome` mirror is the single,
  documented serialization point into `ContextKeySuggestedNextNodes` that edge
  selection, checkpoint routing-hints, and memo replay read. Behavior-preserving
  for routing/resume/memoization (the typed field already round-trips through
  `PutMemo` + checkpoint); as a side benefit the per-stage `status.json` artifact
  now records the hint in its semantic `suggested_next_ids` field instead of
  buried in `context_updates`.

## [0.53.0] - 2026-08-04

### Added

- **Documented the "freeze and prove" process pattern for security-boundary PRs
  (#286, follow-up to #275).** New `docs/architecture/security-pr-process.md`
  captures the discipline that would have shortened #275's 13-round review:
  spec-first threat model → freeze the public API before implementing → prove
  the contract with invariant/property tests → audit-class sweep against
  `agent-tool-jail-checklist.md` → keep implementation a small patch against the
  frozen contract. Grounded in how #275/#272 were actually built (the round-8
  `os.WriteFile` audit finding, the `jail_property_test.go` invariants from
  #282) and honest about which steps are current practice versus proposed. A
  concise "Process patterns for security PRs" pointer was added to `CLAUDE.md`.
- **Linux security primitives reference doc (#284).** New
  `docs/architecture/linux-security-primitives.md` documents the kernel-level
  primitives the `writable_paths` jail relies on — Landlock ABI v3 (`RestrictPaths`,
  kernel 6.2+), the `openat2` `RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS | RESOLVE_NO_MAGICLINKS`
  flag set, the `EACCES` vs `EXDEV` vs `ELOOP` classification, the
  `mkdirat`/`unlinkat`-against-an-`openat2`-dirfd race-safe pattern,
  `PR_SET_PDEATHSIG`, the `/proc/self/exe __jail-exec` re-exec, the refuse-to-start
  gates, and the residual escape classes (network egress, reads/exfil, anything
  inside an allowed path). Every claim cites the implementing source file. Linked
  from `docs/architecture/README.md`. Follow-up to #275; docs only, no behavior
  change.
- **9-class reviewer audit checklist for `writable_paths` jail changes
  (#285).** New `docs/architecture/writable-paths-audit-checklist.md`
  enumerates the nine recurring failure classes from the #275 review rounds
  (symlink-blind string checks, validator/matcher divergence, EACCES vs
  escape misclassification, refuse-to-start gate depth, vacuous jail tests,
  dropped write/Close/Exec errors, unenforced optional-hook contracts,
  doc/signature lag, setup assuming absent state), each with what to verify,
  the audit prompt, and what pass/fail looks like — grounded in
  `agent/exec/jail*.go` and `pipeline/handlers/codergen_jail.go`. Complements
  the existing `agent-tool-jail-checklist.md` (the ExecutionEnvironment
  routing invariant + lint); both are now linked from the architecture docs
  index. Includes a copy-paste PR checklist snippet.

### Changed

- **codergen claude-code/ACP config parsers route through the typed
  `AgentNodeConfig` accessor (#393).** The claude-code / ACP backend-config
  parsers in `pipeline/handlers/codergen.go` had eight raw `node.Attrs[...]`
  reads (`backend`, `mcp_servers`, `allowed_tools`, `disallowed_tools`,
  `tool_access`, `permission_mode`, `acp_agent`, `auto_status`) that bypassed the
  typed accessor CLAUDE.md's "Typed node-config accessors" gotcha mandates. They
  now read through `node.AgentConfig(...)`. Behavior-preserving — each swap keeps
  the original default/empty-string semantics. The one remaining raw read
  (`max_budget_usd`) is retained deliberately because it surfaces a parse error
  the lenient accessor swallows; a guard test
  (`TestCodergenRoutesThroughTypedAccessors`) pins that exactly one justified raw
  read remains.
- **`cmd/tracker` run configuration is threaded through an explicit `runOptions`
  struct instead of package-level `active*` globals (#396).** The CLI previously
  smuggled per-invocation config (autopilot, budget, params, export-bundle,
  webhook gate, artifact dir, tool safety, gateway URL/kind, resume info, git
  preflight policy, fail-on-override) through ~11 mutable package globals set in
  `executeRun` and read deep in `run`/`runTUI`. These are now collapsed into a
  single `runOptions` value built once in `executeRun` (`newRunOptions`) and
  passed into `run`/`runTUI` via the `commandDeps` seam, so configuration is
  passed, not smuggled. Behavior-preserving: no user-visible CLI flag, default,
  or precedence changed.
- **Relocated the enriched-sprint domain workflow out of the primitive tool
  library (#452).** `agent/tools/write_enriched_sprint.go` (a 1,250-line
  domain workflow that hardcodes a sprint-specification prompt format and
  `go:embed`s a reference example) and its tightly-coupled companion
  `agent/tools/dispatch_sprints.go` moved to a new `agent/tools/sprintwriter`
  package, so `agent/tools` stays a library of generic primitives
  (read/write/edit/bash/glob/grep). Behavior, tool names
  (`write_enriched_sprint`, `dispatch_sprints`), argument schemas, and output
  format are unchanged — the tools remain registered via
  `pipeline/handlers/backend_native.go`, now keyed on the same
  `TRACKER_SPRINT_WRITER_MODEL` env var. The path-confinement helper
  `resolveUnderRoot` is exported as `tools.ResolveUnderRoot` so the domain
  package reuses the same primitive. The move required decomposing the
  over-threshold functions (RunOne, parseAuditResponse, the dispatch loop,
  etc.) into small pure-extraction helpers to satisfy the complexity gate; the
  1,250-line file drops out of the file-size baseline.
- **Split the 1,687-line `tracker_doctor.go` monolith into concern-based files
  (#453).** Behavior-preserving pure extraction: `tracker doctor`'s checks,
  messages, ordering, and report shape are unchanged. The preflight checks now
  live in cohesive files alongside the existing platform split
  (`tracker_doctor_unix.go` / `_windows.go`): `tracker_doctor.go` keeps the
  `Doctor()` orchestration and shared types (219 lines, down from 1,687), with
  provider, gateway/env, dippin/version, binary, workdir/artifact, git-requires,
  and pipeline/bundle checks each moved to `tracker_doctor_<concern>.go`. Every
  new file is under the 500-line ratchet ceiling. New per-check unit tests
  (`tracker_doctor_checks_test.go`) exercise the now-isolated pure helpers
  (`maskKey`, `isValidAPIKey`, `parseGitignoreEntries`, `providerBaseURLEnvVar`,
  `checkDippinVersionMismatch`, `parseVersionMajorMinor`, `trimErrMsg`,
  `isAuthError`, `checkEnvWarnings`) directly, demonstrating the testability win.

### Fixed

- **No-progress detector keys on workspace edits, not raw tool-call activity
  (#531, follow-up to #304).** The shipped detector (#304) counted a turn as
  progress whenever *any* tool was called, so a tight-looping agent that
  re-reads files or re-runs a failing command every turn — never advancing the
  workspace — reset the counter forever and never tripped, the precise runaway
  #304's AC2 set out to catch. Progress now keys on a successful edit landing
  (`turnHasEdits` — the in-session proxy for a new commit / verify-state change):
  once an agent has demonstrated it edits, only an editing turn counts as
  progress. Read-only / investigative agents (no edit signal yet) keep the
  legacy tool-call heuristic as a fallback, so their behavior is unchanged.
  `no_progress_turns` remains opt-in per node.
- **Corrected Landlock ABI-v3 kernel version in the new security docs (#284,
  #285).** ABI v3 (`LANDLOCK_ACCESS_FS_TRUNCATE`) first shipped in Linux 6.2,
  not 6.7; kernel 6.7 is ABI v4 (TCP network rules), which the jail does not
  use. Docs/prose only — the runtime `abi < 3` gate was already correct.
- **Fail closed on length-truncated tool calls (#507).** When an agent turn was
  cut off by the token limit (`FinishReason` `length`/`max_tokens`) *and* that
  partial response carried tool calls, the session executed them anyway — running
  a tool on arguments the model never finished emitting (a half-written path, a
  partial patch, a clipped command). A streaming-JSON salvage parser can make a
  truncated call parse and validate while silently missing its tail, so JSON
  validity is not a reliable signal. The turn loop now rejects *all* tool calls in
  a truncated turn without dispatching, replies to each with an error tool-result
  that asks the model to re-issue with complete arguments (mirroring the existing
  text-only truncation recovery and keeping the provider's tool_use→tool_result
  contract satisfied), and surfaces the rejection via `EventError` rather than
  swallowing it. Complete (non-truncated) tool calls are unaffected. Gate is
  `FinishReason` alone — a genuinely complete call reports `tool_calls`/`stop`,
  never `length`, so there are no false-positives on large-but-complete calls.
- **Validation-override flip-point dedup is now scoped to the current
  checkpoint generation (#279).** `overrideAlreadyRecorded` previously deduped
  own-graph override entries by `(gate node, label)` against the ENTIRE sticky
  list, spanning resume/restart generations. A workflow that legitimately
  re-traverses the same gate and accepts the same label in a later generation
  (after a resume) had that re-occurrence silently suppressed, undercounting the
  `Override:` chain and `OverrideCount` in `tracker diagnose`. The flip-point now
  seeds a per-run `overrideGenerationBaseline` (the count of overrides loaded from
  the resumed checkpoint) and deduplicates only against entries recorded in the
  current generation, via `runState.currentGenerationOverrides()`. A
  within-generation duplicate (e.g. a crash/restart replaying the same edge
  selection) is still collapsed to one entry; a cross-generation re-occurrence is
  recorded. Override-audit behavior is otherwise unchanged (OverrideDetail on
  `EngineResult.ValidationOverrides`, the `validation_overridden` event, the
  sticky checkpoint list).

## [0.52.0] - 2026-08-03

Cost-observability release closing the #519 review's pricing follow-ups. An
uncatalogued or misspelled model is no longer silently priced as `$0`:
`llm.IsPriced`/`EstimateCostChecked` and a `RunTotals.unpriced` signal make it
detectable, and a `--max-cost`-can't-bound-this warning fires (a signal, not a
hard failure — a genuinely-free local model still runs). The catalog's prices are
now pinned to published provenance with a build-time drift guard that fails,
naming the model and its source page, if a price and its source disagree. The
public website and docs are refreshed to match everything shipped since v0.46.0.

### Added

- **`unpriced` signal so an uncatalogued model isn't silently $0 (#518, part 1).**
  `llm.EstimateCost` returns $0 for a model with no catalog entry, which made a
  misspelled or missing model indistinguishable from a genuinely-free local one
  (Ollama via `openaicompat`) — and a `--max-cost` ceiling silently never tripped
  on it. New `llm.EstimateCostChecked(model, usage) (float64, bool)` and
  `llm.IsPriced(model) bool` report whether the cost was actually computed from
  the catalog, without changing the existing `EstimateCost` signature its many
  callers use. `pipeline.RunTotals` (and `run.json`) gains an `unpriced` bool plus
  the sorted `unpriced_models` set — raised when any billable usage was attributed
  to an uncatalogued model, derived from the model names already on the activity
  log alongside the existing `estimated` flag. At run finalization, when a
  `--max-cost` ceiling was configured and unpriced usage occurred, an operator
  warning names the model(s) the ceiling could not bound. **By design this is a
  signal, not a hard failure**: a genuinely-free catalogued model legitimately
  costs $0 and must keep running, and there is no way to tell it from an
  uncatalogued paid model except by adding the paid model to the catalog — so the
  fix is visibility, not a stop. (The other half of #518 — catalog entries
  carrying published prices + source URLs and a scheduled staleness job — remains
  open.)
- **Unpriced signal fires for a `defaults:`-block cost ceiling, and surfaces in
  `tracker diagnose` (#518 follow-up).** The finalization warning now derives
  "was a `--max-cost` ceiling configured" from the *resolved* budget, so a
  ceiling that comes only from a `.dip` `defaults: { max_cost: ... }` block — a
  documented, supported way to set it — arms the warning instead of silently
  passing (previously only an explicit CLI `--max-cost` / `Config.Budget` value
  counted). `tracker diagnose` now surfaces an "Unpriced Usage" section, read
  from `run.json`, naming the uncatalogued models — including on a clean run with
  no node failures, where the after-the-fact view previously showed nothing.
- **Published-price provenance + a build-time drift guard for the catalog (#518,
  part 2a).** Pricing lived as hand-entered constants in `llm/catalog.go` with no
  link to a source of truth, so the #522 cache-write bug shipped invisibly — the
  tests baked the same wrong number into their expectations. A new sidecar table
  (`llm/pricing_provenance.go`, `publishedPrices` keyed by model ID) records the
  provider-published per-million input/output prices, the cached-input price or
  multiplier convention, the cache-write premium, and the source page each catalog
  entry was derived from. A new test (`llm/pricing_published_test.go`) asserts
  every catalogued model's `InputCostPerM`/`OutputCostPerM` and its effective
  cache read/write multipliers are consistent with that provenance, and that every
  priced model carries a non-empty source URL — failing the build, naming the
  model and its source page, when a catalog price and its recorded source
  disagree. This closes the per-model cache-write and Gemini/o-series read gaps
  #522 flagged. No price value changed; this pins the existing numbers to a
  source. #518's remaining half — the scheduled staleness scraper that fetches
  each provider's pricing page — is still open and held for ops sign-off.

## [0.51.0] - 2026-08-03

Embedder ergonomics and cost-accuracy release, closing out the follow-ups from
the #519 deep-dive review. `Config.Capture` lets a library caller produce the
same on-disk run capture the CLI does without hand-wiring three handlers;
`TokenTracker` now prices per `(provider, model)` so a multi-model run isn't
mispriced; and the duplicate per-turn cost keys are converged onto one name set.

### Added

- **`Config.Capture` seam — embedders get the same on-disk run capture the CLI
  produces (#530).** Run capture (`run.json` + spec artifacts + the
  identity-bearing `activity.jsonl`) was produced only by `cmd/tracker`: a
  `tracker.Run` embedder got nothing unless it hand-wired a `JSONLEventHandler`
  into all three of `EventHandler`/`AgentEvents`/`LLMTrace` *and* remembered to
  use `LLMTraceObserver()` (not `WriteLLMEvent`) so session-owned calls are not
  double-logged. Setting `Config.Capture = &tracker.CaptureConfig{}` now wires
  the handler, the SessionOwned de-dup, and the spec/`run.json` finalization
  internally — an empty value is enough on the `Run`/`NewEngineWithContext` path
  (the library fills the spec from the parsed source). `cmd/tracker` (both the
  console and TUI paths) now routes its own capture through the same option, so
  the CLI and library share one wiring and cannot drift. The raw
  `EventHandler`/`AgentEvents`/`LLMTrace` seams keep working for callers who want
  manual control. See `docs/architecture/embedding.md` §4a.

### Changed

- **Converged the duplicate per-turn cost keys onto one name set (#520) —
  wire/log schema change.** These duplicate keys shipped in v0.50.0: after #519
  landed alongside the audit-usage work, every per-turn agent economics datum was
  written twice under two JSON names for the same value: `token_cache_read` /
  `token_cache_write` / `turn_cost_usd` (from the audit-usage work) and
  `cache_read_tokens` / `cache_write_tokens` / `estimated_cost` (from #519). Both
  were emitted on the
  NDJSON wire (`StreamEvent`) and in `activity.jsonl`, and both were consumed.
  The `cache_read_tokens` / `cache_write_tokens` / `estimated_cost` set survives
  — it is the load-bearing spelling that `pipeline/runusage.go`, `run.json`
  (`RunTotals` / `runmanifest.go`), and the `Trace`/`llm.Usage` types already use
  — and the `token_cache_read` / `token_cache_write` / `turn_cost_usd` duplicate
  is removed from the wire, the log, and the supported readers (`StreamEvent`,
  `ActivityEntry`). Values and which events carry them are unchanged. **A consumer
  that read the dropped keys must switch to the surviving ones** (they carry the
  identical number). The `AgentTurnUsage` helper type in `pipeline` (unused
  outside the writer) is removed with it.

### Fixed

- **Corrected stale "wire-only" capture docs (#530).** The `StreamEvent`
  docstring (`tracker_events.go`) and `embedding.md` still claimed the per-turn
  `token_cache_read` / `token_cache_write` / `turn_cost_usd` fields had no
  `activity.jsonl` counterpart; #519 added them to the log, so only the
  `snapshot_*` group is wire-only now.
- **`TokenTracker` prices per (provider, model), not provider-only last-model
  (#527).** The middleware keyed accumulated usage by provider alone and stored
  a single last-write-wins model per provider, so `CostByProvider` priced a
  provider's entire token bucket at whichever model happened to be observed
  last. A pipeline running two models of the same provider was mispriced and the
  total flipped on call ordering (1M input on opus at $5/M plus 1M on haiku at
  $1/M — true $6.00 — reported $2.00 if haiku was last or $10.00 if opus was).
  Usage is now keyed by `(provider, model)` and each bucket is priced at its own
  model's rate before aggregating per provider, so the total is correct and
  order-independent. `tracker.Result.Cost` and the CLI `$X.XX` summary follow.
  Public surface is preserved: `CostByProvider` still returns per-provider
  dollar totals and `ProviderUsage` / `AllProviderUsage` still aggregate per
  provider. `ModelForProvider` / `ObservedModelResolver` keep last-observed
  semantics (now documented as back-compat display/fallback only) — the resolver
  now prices only buckets whose model was never observed.

## [0.50.1] - 2026-08-03

Security patch hardening the run-capture files shipped in v0.50.0. The post-run
capture writes (spec artifacts, `run.json`) now create at mode 0600 with the
mode applied before any content and refuse a pre-planted symlink
(`O_NOFOLLOW`/symlink-refusal), matching the activity-log mirror; and
WIP-preserve no longer stages `.tracker/` into git objects or exported bundles
regardless of the user project's `.gitignore`.

### Fixed

- **WIP-preserve no longer stages `.tracker/` into git objects or exported
  bundles (#528).** On a terminal node failure, working-tree WIP preservation
  ran `git add -A` in the user's project workdir honoring only the user's
  `.gitignore`. A project that doesn't ignore `.tracker/` had tracker's own
  capture artifacts (verbatim prompts, tool output, `request_raw`) staged into
  the WIP snapshot ref — content that then traveled in `--all` bundles. The
  WIP-preserve add now excludes `.tracker/` unconditionally via exclusion-only
  pathspecs (`:(exclude).tracker` / `:(exclude).tracker/**`), independent of the
  user's `.gitignore`, while still capturing the user's real changed files. The
  `WithGitArtifacts` artifact repo is a separate tracker-owned run dir and is
  out of scope for this guard.
- **Harden post-run capture-file writes (#521, #529).** The spec artifacts
  (`workflow.dip`, `workflow.ir.json`, `inputs/<sha>`) and `run.json` are now
  created with a restrictive mode applied before any content lands and with
  `O_NOFOLLOW` plus a symlink pre-flight on the destination, matching the
  activity-log mirror. This closes a write-then-chmod ordering window that left
  a spec file briefly world-readable on a reused run directory (#521), and
  refuses a symlink a tool subprocess could pre-plant at `run.json` /
  `workflow.dip` / `inputs/<sha>` to redirect the post-run write (#529). Capture
  files land at `0o600`; their run/`inputs` directories at `0o700`.

## [0.50.0] - 2026-08-03

Run-capture and cost-correctness release. Adds run capture (#519) — a finished
run is reconstructable from the executed spec, verbatim provider request bodies,
per-call/turn/session identity, and a `run.json` manifest (`tracker run-json`
backfills archived runs). Ships alongside a batch of cost-accuracy and security
fixes surfaced by a deep-dive review of that work: pricing is now provider-aware
(no phantom cache-write premium on OpenAI/Gemini), `run.json` no longer
undercounts tokens on mixed-backend runs, session cost prices with the response's
actual model so `--max-cost` holds through a provider failover, the run-dir
activity-log mirror is no longer world-readable, and the capture identity fields
now reach the live `--json` wire, not just the audit log.

### Added

- **Run capture (#519).** Makes a finished run reconstructable: the executed
  spec (`workflow.dip` + `workflow.ir.json` + input files, since dippin expands
  subgraphs at compile time so the authored source isn't the executed graph),
  the verbatim wire request body sent to each provider (after translation and
  `ProviderOptions` merging, from all four adapters), and session/turn/call
  identity, node kind, attempt number, untruncated tool input, per-turn
  economics, finish reason, and terminal status onto every activity.jsonl line.
  A `run.json` manifest is assembled from the log at run end (goal, terminal
  status, per-node kind/attempts/outcome/turns/usage, run totals, tool-call and
  event counts, spec identity); `tracker run-json -w <dir> <runID>` backfills it
  for archived runs. `JSONLEventHandler.LLMTraceObserver()` is exported so the
  skip-`SessionOwned` rule ships with the writer. Capture is wired in
  `cmd/tracker` (activity log + trace observer + `finalizeRunCapture`).

### Fixed

- **Phantom cache-write premium on OpenAI/Gemini (#522).** The 1.25x cache-write
  multiplier from the #519 fix defaulted for every model lacking an explicit
  override — including all OpenAI and Gemini models, which charge no per-token
  write premium (OpenAI prompt-cache writes are free; Gemini bills time-based
  storage). Once `llm/openai/usage.go` began decoding `cache_write_tokens`, any
  populated bucket added a phantom charge (e.g. gpt-5.4 with 10k write tokens
  → +$0.031). The write default is now 0 (no premium); the 1.25x premium is set
  explicitly on the Anthropic catalog models that charge it. Cache-read behavior
  is unchanged. Also floored the OpenAI `InputTokens` subtraction so a gateway
  reporting a non-nested write bucket can't drive it negative, and closed the
  test gaps that hid the bug (per-model cache-write assertions, Gemini
  cached-read rate, o-series and gpt-5.2 read multipliers).
- **Run-dir activity.jsonl mirror was world-readable (#525).** The Close-time
  mirror at `<runDir>/activity.jsonl` was written `0644` in a `0755` dir. Post-#519
  it holds verbatim provider request bodies and full untruncated tool
  stdout/stderr, so on a shared host any local user could read every run's prompts
  and tool output — a regression against #213's `0600`-in-`0700` secure-log model.
  The mirror is now created `0600`-in-`0700` (force-tightened after open/MkdirAll
  since both are subject to umask and pre-existing modes), keeping the existing
  `O_NOFOLLOW`/symlink-refusal hardening intact. Same-UID bundle-export/git_artifacts
  consumers are unaffected — mode does not gate reads by the owning UID.
- **Cache-write cost priced at 0.25x instead of 1.25x (#519).** Anthropic's
  "+25% premium" was read as a 0.25x rate, understating every cached Anthropic
  run's cache-write cost by 5x. Cache multipliers moved onto `ModelInfo` with
  per-model overrides (cached reads are 0.1x on Anthropic/Gemini/GPT-5, 0.25x on
  GPT-4.1, 0.5x on GPT-4o — not a provider-wide constant).
- **Gemini dropped billed thinking tokens (#519).** `geminiUsageMeta` decoded
  only prompt/candidates/total; `candidatesTokenCount` excludes thoughts, which
  Google bills at the output rate — on a reasoning-heavy call most billed output
  could vanish, silently defeating `--max-cost`.
- **OpenAI dropped cached input tokens (#519),** charging cached tokens at the
  full rate; also now decodes `cache_write_tokens`. The provider-specific
  cache/`input_tokens` nesting rules are documented as invariants on `llm.Usage`.
- **`run.json` reported 3x its real token usage (#519).** The accumulator summed
  the same consumption across the `llm_finish` / `turn_metrics` /
  `decision_outcome` tiers; it now takes each metric from the most direct tier
  present (`pipeline/runusage.go`).
- **`run.json` undercounted tokens on mixed-backend runs (#523).** The
  most-direct-tier selection was made once for the whole run, so a run mixing a
  native node (reaching the `llm_finish` call tier) with a claude-code / ACP node
  (reaching only the `decision_outcome` node-rollup tier) picked the call tier
  and dropped every non-native node's tokens from both the run totals and its own
  per-node usage. Each node's tier is now selected independently and summed
  (`pipeline/runusage.go`).
- **Session cost accumulation priced with the config model, not the response's
  resolved model (#524).** On a provider/model failover the response carries a
  different model than config; the three sites accumulating
  `result.Usage.EstimatedCost` (`agent/session.go`, `agent/session_run.go`)
  priced from `config.Model`, so the run total (`SessionStats.CostUSD` →
  `run.json`) and the `--max-cost` `BudgetGuard` used the wrong rate table while
  the `turn_metrics` event (already fixed in #508) priced correctly — e.g. a node
  configured haiku that failed over to opus was billed ~5x under. All three sites
  now resolve via a shared `Session.pricingModel` helper (`resp.Model` wins,
  `config.Model` fallback), matching the event path.
- **Live `--json` wire dropped the run-capture identity fields (#526).** The
  session/turn/call identity, node kind, attempt number, untruncated tool input,
  finish reason, and per-turn cache/reasoning/duration/cost detail that #519
  added to `activity.jsonl` were declared on `StreamEvent` (to satisfy the parity
  name-guard) but never populated by the NDJSON handlers — they were
  `omitempty`-dead on the wire. `AgentHandler` now copies them from `agent.Event`
  and `PipelineHandler` copies `node_kind`/`attempt_no` from `PipelineEvent`, so
  the live stream that trackerbot / web front-ends consume carries the same
  parallel-branch attribution the audit log does.

## [0.49.0] - 2026-07-30

Coverage & stability release. Pins the five previously-unverified handler/terminal
contracts with golden-trace fixtures, publishes an API-stability policy backed by
an exported-surface golden snapshot that fails on any accidental signature change,
teaches `tracker audit` to distinguish a resumable paused run from a failure, and
fixes two edge cases the post-v0.48.0 cross-cutting audit surfaced (a spurious
resume-time `ErrAtCapacity` and a blank-line gap in the diagnose injection counter).

### Added

- **API stability policy + exported-surface golden snapshot (#462).** New
  `docs/api-stability.md` states the one supported embedding surface (the root
  `tracker` package), the open-enum rule (never switch exhaustively on
  `Result.Status`, `RunManager` `RunState`, or audit `Status` — classify with
  `TerminalStatus`/`RunState.Terminal()`/`StatusClass`), and the pre-1.0
  deprecation contract (a minor may break with a `CHANGELOG` note; intent toward
  semver stability at 1.0). A new golden-snapshot test (`api_surface_test.go` +
  `testdata/api_surface.golden`) enumerates every exported identifier of the root
  package via `go/ast` (no new dependency) and fails with a readable diff on any
  add/remove/signature change, so no public-API change ships silently;
  regenerate with `go test . -run APISurface -update`. README and ROADMAP now
  point at the policy. Docs + test only — no exported signature changed.

### Fixed

- `tracker diagnose` now counts blank-line padding on the secure activity log
  toward the injection counter, matching `ScanActivityLog`. Previously the
  blank-line skip ran before the counter bump, so blank padding appended to the
  integrity-protected log escaped the `SuggestionAuditLogInjection` signal that
  diagnose surfaces while `ScanActivityLog` still counted it. The two surfaces
  now agree (#517).
- **`RunManager` no longer returns a spurious `ErrAtCapacity` when a same-key run
  is resumed the instant it reaches a terminal state (#516).** A finished run
  published its terminal `RunState` under `m.mu` *before* the execute defer freed
  its capacity slot. `claim()` admits a same-key `Start` as soon as
  `State().Terminal()` is true (past the active-key guard), so a resume fired in
  that window — exactly what a control plane resuming a `paused_billing` run at
  its concurrency ceiling does — saw a still-held slot under a tight cap and got a
  retryable `ErrAtCapacity` for a slot that was about to free. The execute
  teardown now releases the slot *before* publishing the terminal state (and
  publishes the state before closing `Done()`, preserving the closed-Done⇒Terminal
  invariant), so the slot is guaranteed free by the time the resume is admitted.
  Between release and publish the state is still `running`, so a same-key `Start`
  correctly sees `ErrRunKeyActive` and no double-start is admitted; genuine
  over-capacity still returns `ErrAtCapacity`.
- **`RunManager` no longer misclassifies a genuine run failure as `RunCanceled`
  (#516 follow-up).** The execute defer cancels the run's own context during
  teardown, and `classifyFinalState` read `ctx.Err()` *after* that cancel — so it
  was non-nil for every finished run and every failure (provider hard-fail with
  `RetryPolicy: none`, strict-failure tool halt) surfaced as `RunCanceled` instead
  of `RunFailed`. The cancellation signal is now snapshotted *before* the cancel
  fires, so a caller-initiated cancel still reports `RunCanceled` while a real
  failure reports `RunFailed`. An embedder (Slack/web control plane) no longer
  shows failed runs as "canceled".
- **`tracker audit` no longer classes a resumable `paused_billing` run as
  `failed` (#514).** `statusClassFor` bucketed every run through `IsSuccess()`
  into `succeeded`/`failed`, so a credit-exhausted run that halted in the
  recoverable, resumable `paused_billing` terminal (#487) was reported as
  `failed` — the same "dead vs. add-credit-and-resume" ambiguity #511 fixed on
  the `RunManager` side. `AuditReport.StatusClass` / `RunSummary.StatusClass`
  now carry a third `paused` bucket for `paused_billing`, and `classifyStatus`
  recognizes the `billing_paused` activity event so a paused run resolves to
  Status `paused_billing` rather than falling through the checkpoint
  `CurrentNode` heuristic to `fail`. The `status_class` set is now
  `{succeeded|failed|paused}` — an open enum; the CLI run-list switch already
  defaults on unknown values.

### Tooling & verification

- **Golden-trace fixtures for the previously unverified handler/terminal
  contracts (embedding.md §5 coverage holes).** Added committed
  `tracker-conformance` golden fixtures for the five paths a control plane
  exercises but that had no drift guard: the `validation_overridden` terminal +
  `EventValidationOverridden` (`validation_overridden.dip`), the `subgraph`
  handler with child-usage rollup (`subgraph.dip`), the `stack.manager_loop`
  supervisor with scoped child events (`manager_loop.dip`), `mode=interview`
  driven by the deterministic auto-approve interviewer (`interview.dip`), and the
  recoverable `paused_billing` terminal + `EventBillingPaused` (#487)
  (`paused_billing.dip`). The harness gained two deterministic stub completers (a
  billing-error completer and a fixed structured-questions completer) and
  filesystem resolution of `subgraph_ref` / manager-loop child pipelines; the
  golden run now drives `tracker.NewEngineFromGraph` (the subgraph-aware library
  seam). Fixture/test coverage only — no engine behavior changed. The
  embedding.md §5 "not yet pinned" note is replaced with the now-pinned list.

## [0.48.0] - 2026-07-29

Policy, hygiene, and coherence release, built on the v0.47.0 embedding surface.
Adds a fail-closed pre-execution tool-call guardrail and an injectable diagnostic
sink so an embedder controls policy and logging; carries gate identity end to end
onto the interviewer callback, not just the event stream; and closes three
cross-cutting gaps a post-release audit found between the v0.47.0 event/wire
landings — per-turn agent usage now round-trips through the audit log, the
buffered event handler never splits a gate pair, and every handler-originated
event carries `run_id`.

### Fixed

- **`run_id` now stamped on all handler-originated pipeline events (audit
  finding 3).** Handler-emitted events bypass `Engine.emit` (which stamps
  `RunID: s.runID`); only the gate handler compensated, so every other
  handler-originated event — codergen node guards (`node_cost_limit_exceeded`,
  `node_no_progress_detected`), the parallel fan-out/fan-in and per-branch stage
  events, and every `manager_loop` stage/cycle event — reached the wire with an
  empty `run_id`. A control plane keying by `run_id` got inconsistent
  attribution, and under concurrent runs sharing one handler those events were
  unattributable. A new shared `handlers.stampRunID` helper reads
  `pipeline.InternalKeyRunID` from the `PipelineContext` the handler already
  holds and sets `RunID` when empty (never overwriting a non-empty value),
  applied at every non-gate emit site so it stays in parity with the gate
  handler. `Engine.emit` and `BundleIdentityStamper` are unchanged.

### Added

- **Gate identity on the interviewer callback via an optional `GateAware`
  side-interface (#509 callback side).** #509 put a `gate_id` (plus run id, mode,
  label, choices, questions) on the `gate_opened` **event**, but the **callback**
  side stayed blind: `Interviewer.Ask` / `AskFreeform` / `AskFreeformWithLabels`
  / `AskInterview` carry no run id, node id, gate id, or mode, so an
  out-of-process transport (Slack today, tracker-runner's web gates next)
  received a `gate_opened` event it could not correlate to the separate `Ask*`
  callback it then had to answer — it had only prompt text. New optional
  `handlers.GateAware` interface (`BeginGate(handlers.GateInfo)`) fixes this:
  `GateInfo` carries `{RunID, NodeID, GateID, Mode, Label}`, mirroring the #509
  event fields. The human handler calls `BeginGate` via type assertion —
  exactly like the existing `Actor()`/`Cancel()`/`ContextSetter` optional
  interfaces — immediately before invoking any `Ask*` method. Gate-id generation
  is hoisted so **one** id is shared by both the `gate_opened` event and the
  `BeginGate` callback (`GateInfo.GateID` always equals the event's `gate_id`
  for the same gate), and the callback fires whether or not an NDJSON event
  emitter is attached. Purely additive and assertion-gated: every interviewer
  that does not implement `GateAware` behaves exactly as before. The
  `transport/conformance` `RunInterviewerSuite` gains a `GateAware` sub-test that
  asserts the correlation and skips for non-`GateAware` interviewers.

- **Fail-closed pre-execution tool-call guardrail hook in the agent loop
  (#506).** Tool safety was a static allow/deny list — risk treated as
  `f(tool)` when it is really `f(tool, args, context)`. A new
  `agent.GuardrailPolicy` interface (`Check(req) -> decision`) runs BEFORE a
  tool executes: `GuardrailRequest{tool_name, tool_input, node_id, role,
  is_subagent}` in, `GuardrailDecision{allow, reason_codes, policy_id}` out.
  Wired into `Session.executeSingleTool` so on deny the tool's `Execute` is
  never reached (side effect provably does not happen) and the denial reason is
  returned to the model **as the tool result** (flagged `IsError` so the model
  adapts) rather than an error that aborts the session. Fail-closed: a policy
  that returns an error **or panics** denies exactly that one call (the panic is
  recovered to the same `guardrail_error` denial, so a bad policy can never
  unwind the session or crash an embedding host). Configured via the new
  `SessionConfig.Guardrail` / `SessionConfig.GuardrailContext` seam next to the
  existing `ToolAccess` tool-safety config; nil = no guardrail (unchanged
  dispatch). The bundled `agent.ListGuardrailPolicy` pins the None-vs-empty
  allowlist distinction — a **nil** allowlist is the only allow-all (explicit
  named absence), an **empty non-nil** allowlist denies all — and enforces the
  CLAUDE.md built-in denylist (`eval`, pipe-to-shell, `curl|sh`) first so a
  permissive policy can never soften it (defense in depth). That built-in
  denylist is scoped to command-executing tools' command field (e.g. `bash`),
  so a coding agent that merely writes a file whose CONTENT contains `eval(` or
  a `curl | sh` string is not false-positive-denied. The agent-layer denylist is
  a property of the default list policy (a fully custom policy replaces it); the
  authoritative shell denylist remains enforced downstream at the pipeline
  tool-command handler regardless. The pipeline tool-command-node half is a
  tracked follow-up.

### Changed

- **Library diagnostics route to an injectable sink instead of the process
  logger (#449).** ~40 `log.Printf` call sites in the embeddable library
  packages (`pipeline/`, `pipeline/handlers/`, `llm/`, and the root package) —
  LLM adapter empty-response warnings, unknown-model pricing warnings,
  claude-code/ACP backend subprocess notes, autopilot fallbacks, webhook gate
  timeouts, unresolved-condition-variable warnings — wrote directly to the
  global `log` logger (stderr), which an embedded control plane could not
  redirect, suppress, or level-filter, and which polluted a host service's
  structured logs. They now emit through a `log/slog` sink that defaults to a
  **no-op** (embedders get silence). Inject one with the new
  `tracker.SetDiagnosticLogger(*slog.Logger)` seam. This is purely a routing
  change: no diagnostic was downgraded and no error return was converted to a
  logged-and-ignored — an error that hard-failed before still hard-fails. The
  `tracker` CLI installs a stderr sink at startup, so its terminal output is
  unchanged. Genuine pipeline-lifecycle signals continue to ride
  `Config.EventHandler`.
- **Route the remaining root-package `tracker.Run` diagnostics onto the #449
  sink.** The `.dip` lint/validation diagnostics (`parseDIPSource`), the
  DOT-format deprecation warning (`parseDOTSource`), and the library git
  preflight warnings (`runPreflight`) still wrote to the process-global logger /
  `os.Stderr`, so an embedder that injected a sink did not get silence on the
  single most common library entry path. They now emit through `internal/diag`
  like every other converted site.

### Fixed

- **Per-turn agent usage is now written to `activity.jsonl`, not just the NDJSON
  wire (audit finding 1).** #508's per-turn token attribution reached the live
  NDJSON stream but never the audit log: `pipeline.JSONLEventHandler.WriteAgentEvent`
  had no usage parameter, so `turn_metrics` / `llm_finish` lines left
  `token_input` / `token_output` / `token_cache_read` / `token_cache_write` /
  `turn_cost_usd` at zero and `omitempty` dropped them. Replaying a finished run
  from the log via `LoadActivityLog` therefore reported zero usage per turn,
  denting v0.47.0's "readable back from the audit log" guarantee. `WriteAgentEvent`
  now takes a `pipeline.AgentTurnUsage` and persists all five fields, the supported
  reader (`ParseActivityLine` → `ActivityEntry`) decodes the three cache/cost
  extras it previously lacked, and the `StreamEvent`↔`jsonlLogEntry` parity guard
  no longer exempts them. The NDJSON wire is unchanged.

- **`BufferedPipelineHandler` no longer splits a gate pair under a lossy overflow
  policy (audit finding 2).** The buffered handler protected only terminal events
  from eviction (`isTerminal = TerminalStatus != ""`). Gate lifecycle events
  (`gate_opened` / `gate_resolved`) carry an empty `TerminalStatus`, so under
  `OverflowDropOldest` / `OverflowDropNewest` a `gate_resolved` could be dropped
  after its `gate_opened` was delivered (half-open gate), or a `gate_opened`
  evicted while its `gate_resolved` was delivered (orphan resolution) —
  contradicting the #509 transport-boundary guarantee that a consumer "never sees
  a gate stuck open," precisely for the `OverflowDropOldest` event-sourcing
  consumer the docs recommend. Eviction protection is generalized from "terminal"
  to "protected" = terminal **or** gate lifecycle event (detected via a non-nil
  `Gate`): protected events are never dropped under any policy, keep their
  relative order (so `gate_opened` still precedes `gate_resolved`), and a queue
  full of undelivered protected events applies backpressure rather than dropping
  one. Gate events are low-frequency, so this cannot unbound the queue. The public
  constructor signature is unchanged.

- **Buffered-handler eviction is now order-preserving, closing a residual gate-pair
  reordering (follow-up to the above).** The first cut kept protected events by
  rotating each to the queue tail as the eviction search passed it. That moved a
  protected head *behind* everything queued after it, so an ordinary event
  interleaved between a `gate_opened` and its `gate_resolved` — realistic under
  parallel branches or periodic cost updates while a gate is open — left the pair
  reordered (`gate_resolved` delivered before `gate_opened`) once the interleaved
  event was dropped, contradicting the "keep their relative order" guarantee the
  same entry promises. `evictOldest` now drains the queue, drops the oldest
  unprotected event, and re-enqueues the remainder in their original order, so
  eviction never reorders the stream. The all-protected backpressure path and the
  public constructor signature are unchanged.

## [0.47.0] - 2026-07-28

Embedding release — the public event surface a control plane (e.g. tracker-runner)
drives Tracker through is now complete: every structured payload the in-process
stream carries is on the documented NDJSON wire and readable back from the audit
log, gate and turn events are fully attributed, a credit-exhausted run is a
first-class resumable state rather than a failure, pipelines that reference
unproducible variables are rejected at submit time, and event handlers can be
buffered so a slow subscriber cannot block the engine.

### Added

- **The public NDJSON wire is at payload parity with `activity.jsonl` (E1).**
  `tracker.StreamEvent` — the documented stable wire format behind
  `tracker --json` and `tracker.NewNDJSONWriter` — was 12 flat string fields
  while the private `activity.jsonl` schema already serialized every structured
  payload the engine emits. A control plane consuming the *documented* stream
  therefore could not do cost rollups, reconstruct routing decisions, see the
  run-start node inventory, or detect tool-output truncation; it had to parse
  `activity.jsonl` out of band (re-implementing a private schema) or scrape the
  CLI. `StreamEvent` now carries, all `omitempty` and all purely additive: the
  cost snapshot (`total_tokens`, `total_cost_usd`, `provider_totals`,
  `wall_elapsed_ms`, `estimated`), the edge decision detail (`edge_from`,
  `edge_to`, `edge_condition`, `edge_priority`, `condition_match`,
  `outcome_status`, `context_snapshot`, `context_updates`, `restart_count`,
  `cleared_nodes`, `conditions_tried`, `token_input`, `token_output`), the
  tool-node diagnostics (`trunc_*`, `marker_*`, `route_tail`, `auto_status_*`),
  the override detail (`override_gate`, `override_label`, `override_actor`,
  `override_subgraph_path`), the full gate payload (`gate_mode`, `gate_label`,
  `gate_prompt`, `gate_choices`, `gate_questions`, `gate_response`,
  `gate_outcome`, `gate_actor`, `gate_timed_out`), the bundle identity
  (`bundle_identity`), per-turn agent usage on `turn_metrics` / `llm_finish`
  (`token_input`, `token_output`, `token_cache_read`, `token_cache_write`,
  `turn_cost_usd` — surfacing the `Provider`/`Model`/`Usage` attribution added in
  #508), and the `pipeline_started` run snapshot (`snapshot_nodes`,
  `snapshot_start_node`, `snapshot_exit_node`, `snapshot_current_node`,
  `snapshot_completed_nodes`). Field names are **identical** to the
  `activity.jsonl` line schema wherever the datum is shared — one decoder now
  serves both streams, enforced by a mechanical parity test — and the only
  wire-only names are the `snapshot_*` group and the per-turn cache/cost extras,
  which have no audit-log counterpart. No existing field was renamed, retyped, or
  removed, and events that carry no payload serialize exactly the keys they did
  before.

- **The supported activity-log reader is lossless (E2).**
  `tracker.ParseActivityLine` / `LoadActivityLog` / `ScanActivityLog` decoded
  only `ts` / `type` / `run_id` / `node_id` / `message` / `error` plus the four
  override fields, discarding every structured payload already sitting in
  `activity.jsonl`. A control plane reconstructing a finished run through the
  *supported* library API therefore got strings, and was pushed to re-implement
  the parse against tracker's private on-disk schema. `ActivityEntry` now carries
  everything the file does, purely additively: the line identity (`source`,
  `provider`, `model`, `tool_name`, `content`, `bundle_identity`), the cost
  snapshot (`total_tokens`, `total_cost_usd`, `provider_totals`,
  `wall_elapsed_ms`, `estimated`), the edge decision detail (`edge_from`,
  `edge_to`, `edge_condition`, `edge_priority`, `condition_match`,
  `outcome_status`, `context_snapshot`, `context_updates`, `restart_count`,
  `cleared_nodes`, `conditions_tried`, `token_input`, `token_output`), the
  tool-node diagnostics (`trunc_*`, `marker_*`, `route_tail`, `auto_status_*`),
  and the full gate lifecycle payload (`gate_id`, `gate_mode`, `gate_label`,
  `gate_prompt`, `gate_choices`, `gate_questions`, `gate_response`,
  `gate_outcome`, `gate_actor`, `gate_timed_out`). Go field names match the
  same-datum `StreamEvent` fields and JSON keys match the on-disk writer's, so
  the three schemas share one spelling — enforced by a mechanical parity test
  that fails if the writer emits a key the reader drops, if the reader invents
  one, or if a decoded field never reaches `ActivityEntry`. `ConditionMatch` and
  `RestartCount` are pointers so a consumer can tell `false`/`0` from "not
  carried". No existing field was renamed, retyped, or removed; sentinel /
  injection accounting on the read path is unchanged.

- **Submit-time variable-availability validation (#505).** `tracker validate` /
  `simulate` / `doctor` and the library's `ValidateSource` now walk the graph and
  report every `ctx.<key>` reference — edge `when` predicates, `${ctx.*}`
  interpolations in node attributes, and declared `reads:` entries — that no node
  in the pipeline can produce, naming the offending `(node, key)` pair. A
  misspelled routing key (`when ctx.typo_key = success`) is rejected at submit
  instead of silently evaluating empty and mis-routing at runtime.
  `pipeline.ValidateVariableAvailability` is exported for control planes that
  validate a submission before accepting it.
  **Reachability rule:** plain directed-graph reachability (transitive closure
  over edges), not topological order — so fix-loops, `manager_loop` cycles and
  self-writes are legal producers, and every loop in `examples/build_product.dip`
  stays clean. **Fail-open default:** only a key with *no* producer anywhere in
  the graph, referenced unambiguously (explicit `ctx.`/`context.`-prefixed
  condition operand, or a `reads:` entry), is an error. A producer that exists but
  cannot reach the reference, a bare condition operand, a `${ctx.*}` interpolation,
  and an unknown node id in `node.<id>.<key>` are warnings. Engine-provided keys,
  every dynamic namespace (`graph.` / `params.` / `response.` / `node.` / `steer.`
  / `stack.` / `summary.` / `parallel.` / `internal.`), and any reference reachable
  from an opaque `subgraph` / `stack.manager_loop` producer are never flagged.

- **Gate lifecycle events on the pipeline stream (#509).** The human gate handler
  now emits `gate_opened` / `gate_resolved` around every interviewer call, so an
  event-sourced consumer (replay tool, audit UI, external control plane) can
  reconstruct "which question was asked, and which answer came back" from the
  stream alone. Both carry a `GateDetail` on `PipelineEvent.Gate`, with `NodeID`
  set to the gate node: `gate_opened` describes the question (`gate_id`, `mode`,
  `label`, `prompt` — capped at `pipeline.GateMaxPromptBytes` — and `choices`),
  `gate_resolved` describes the answer (same `gate_id`, plus `response`,
  `outcome`, `actor`, `timed_out`, and an error reason when the gate could not
  collect one). Every `gate_opened` is followed by exactly one `gate_resolved`
  with the same `gate_id` — including on failure, timeout, and interviewer error
  — so a gate is never left stuck open. Interview-mode gates additionally carry
  the parsed `questions` (id, text, options), because in that mode the responder
  is shown parsed questions rather than the node prompt — without them an answer
  could not be mapped back to its question. Both events carry the run ID, read
  from the new `pipeline.InternalKeyRunID` context key, so gates stay
  attributable when one event handler serves concurrent runs. Fields land on
  `activity.jsonl` as `gate_*`; the NDJSON `StreamEvent` wire format gains
  `gate_id` (additive, empty on every non-gate event). Handlers constructed
  directly get the events by opting in via
  `handlers.WithHumanPipelineEmitter`.

- **`paused_billing` is a first-class, resumable state for embedders.**
  `RunManager` gained a `RunPaused` state, mapped from the engine's recoverable
  `paused_billing` terminal (#487). Previously any non-success outcome was
  reported as `RunFailed`, so a credit-exhausted run looked dead to an embedding
  control plane — defeating the point of the resumable pause. `RunPaused` is
  `Terminal()` (finished-but-resumable: the goroutine has exited, `Done()` is
  closed, and the key is free for the resume attempt), and the new
  `ManagedRun.ResumeRunID() string` returns the id to feed back as
  `Config.ResumeRunID`. Docs for `Result.Status`,
  `docs/architecture/embedding.md` §4, and
  `docs/architecture/transport-boundary.md` now list `paused_billing` and state
  explicitly that both the terminal-status set and `RunState` are **open enums** —
  consumers must not switch exhaustively.

- **Bounded/async event-handler seam — `pipeline.BufferedPipelineHandler` /
  `pipeline.BufferedAgentHandler`.** Event handlers are invoked synchronously on
  the engine goroutine, so a subscriber doing network I/O (a control plane
  POSTing events) blocked the engine and every embedder re-implemented the same
  bounded queue. Now shipped once in the library: a bounded queue drained by a
  background goroutine, with a caller-chosen overflow policy
  (`pipeline.OverflowBlock` / `OverflowDropOldest` / `OverflowDropNewest` — no
  usable zero value, an unset policy is a constructor error), a `Dropped()`
  counter so nothing is lost silently, and a `Close()` that flushes pending
  events, stops the goroutine, and is idempotent. **An event carrying a
  non-empty `TerminalStatus` is never dropped under any policy** — it is the
  run-finished signal `docs/architecture/transport-boundary.md` promises
  subscribers; at a full queue the wrapper searches past protected terminal
  events for an evictable one, so a drop policy only applies backpressure when
  every queued event is terminal. Delivery is serialized (the wrapped handler is
  never invoked from two goroutines at once) and `Close` waits for post-`Close`
  terminal delivery, so a non-thread-safe sink is safe to tear down once `Close`
  returns. A panicking downstream handler is contained and cannot kill the
  forwarding goroutine or the engine.

- **`Config.GitArtifacts` — enable git-backed artifacts from the library.**
  Previously `WithGitArtifacts` was an engine-only option unreachable from the
  top-level `Config`, so embedders using `tracker.Run` could not enable
  branch-per-run / PR-delivery git history at all. Setting `Config.GitArtifacts:
  true` (with `ArtifactDir` set, `git` in PATH) now makes the artifact run dir a
  git repo committed after every terminal node outcome.

- **Embedding-surface guide (`docs/architecture/embedding.md`).** Documents the
  supported library seam for downstream products — engine construction
  (`Run`/`NewEngineFromGraph`/`Config`), git artifacts + `ExportBundle`,
  cost/budget primitives (`UsageSummary`/`ProviderUsage`/`BudgetLimits`), event
  streams, and the golden-trace drift check.

- **`tracker status [runID]` — the agent's high-level run timeline (#494).**
  Prints just the agent-authored `status_update` events for a run (most recent by
  default) as a clean, skimmable timeline — timestamp · node · narration — instead
  of scrolling the multi-MB activity firehose. New library `tracker.RunStatusTimeline`.

- **Agent-authored status narration: the `report_status` tool (#494, core).** The
  agent can now emit a plain-language, high-level status — "what I'm doing / what
  I just finished, and where I am in the job" — as a first-class `status_update`
  event, distinct from the turn/tool firehose. It's cheap by design: a tool the
  agent calls as part of work it's already doing (no dedicated LLM call), nudged
  by the base system prompt to fire at meaningful moments (not every turn). The
  event surfaces live in the CLI/TUI stream (`📣 …`) and persists to the activity
  log for a queryable timeline. (A dedicated compact `tracker status` view over
  those events is a follow-up.)

- **`cost_exceeded_action: fail` — safe per-node cost caps (#353).** A per-node
  cost ceiling (`max_cost_usd`) previously always routed `retry` on breach, which
  re-runs (and multiplies the cost of) an expensive, uncached node — so capping a
  runaway review lane could make it *worse*. The new `cost_exceeded_action: fail`
  attr routes the node's fail edges immediately on breach (no retry), so a cap is
  safe to place on a lane that should escalate rather than re-run. Default stays
  `retry` (unchanged). This is the primitive #353's reviewer-cap fix needs;
  choosing the cap value + wiring it into `build_product`'s reviewers is left to a
  real run to calibrate.

- **Test-fidelity check: `tracker verify-tests [dir]` (#489, core).** Flags Go
  test functions that share a body — byte-for-byte duplicates and near-duplicates
  that differ only in literal values — the exact "a required test is a copy of
  the row above it, asserting the same path" gap the structural VerifyMilestone
  checks are blind to. Exits non-zero when any are found, so a workflow's verify
  gate can run it (`tracker verify-tests .`) and fail on hollow/copied tests.
  Library: `tracker.AnalyzeTestFidelity`. AST-based, conservative (ignores trivial
  stub bodies; zero findings on tracker's own suite), so no false-positive noise.

- **Provider/model failover on billing exhaustion (#486).** A new
  `llm.Client.CompleteFailover(req, fallbacks, onFailover)` tries an ordered list
  of provider/model lanes: on a billing/quota exhaustion it switches to the next
  lane (a dead account no longer ends a run when another lane has budget), while
  transient errors (already retried) and code/auth errors — which would fail
  identically on any lane — are returned as-is. The agent session uses it when
  `SessionConfig.Fallbacks` is set, emitting a `provider_failover` event per
  switch for the audit trail. Configure it in a workflow with an
  **`llm_fallbacks: "openai/gpt-5.2, gemini/gemini-2.5-pro"`** attr on an agent
  node (or a graph-level default). Composes with the billing pause (#487):
  failover if a lane is available, else pause.

- **Billing/quota exhaustion is now a resumable PAUSE, not a fatal abort (#487
  phase 2).** When a run hits a provider credit/quota exhaustion, it stops in a
  new `OutcomePausedBilling` terminal (`billing_paused` event) instead of
  `fail`: the checkpoint is saved with the paused node left un-completed and
  in-flight work preserved, so `tracker -r <runID> <pipeline>` resumes it from
  that node once credits are added. The run summary shows `⏸ paused —
  billing/quota (add credit, then resume)` + the `💳` cause + the resume command;
  the TUI shows an amber paused row; the Slack bot nudges "add credit, then
  retry". Mechanism: `pipeline.PauseError` / `NewPauseError` lets the (llm-aware)
  handler request a recoverable pause without the engine core importing llm;
  `haltForPause` mirrors `haltForBudget`. Supersedes the blanket "provider errors
  hard-fail" contract for billing specifically (auth / model-not-found still
  hard-fail; rate limits still retry then fail).

### Fixed

- **`turn_metrics` events now carry provider/model/usage attribution (#508).**
  The event was emitted with an empty `Model`/`Provider` and zero `Usage`, so a
  consumer building per-turn cost rollups off `turn_metrics` (a reasonable
  reading of the name) silently read zeros and concluded the run was free — the
  real numbers were only on `llm_finish`. `turn_metrics` now carries the same
  top-level attribution as `llm_finish`, taken from the LLM response and falling
  back to the session's configured model/provider for adapters that leave the
  response fields unset. The per-turn `Metrics` payload is unchanged.

- **Chat intent classifier no longer 404s on a stale model id (#496).** The
  default `TRACKERBOT_MODEL` / `TRACKERCHAT_MODEL` was a nonexistent dated snapshot
  (`claude-haiku-4-5-20251001`) that the provider rejected with `model_not_found`,
  hard-blocking natural-language routing. The default is now the catalog id
  `claude-haiku-4-5`; the resolver additionally maps a configured model through
  the model catalog (resolving aliases, falling back to `claude-haiku-4-5` for an
  unknown id) so a mistyped env var can never reach the provider as a 404, and a
  classifier outage now degrades to the deterministic `run <workflow>` grammar
  instead of leaking a raw provider error into the thread.

- **Chat front-ends auto-init git in their per-run workdirs (#497).** Each thread
  gets a fresh, empty per-thread workdir (shared `chatops.Runner`), but git was
  never initialized there, so `requires: git` workflows (`ask_and_execute`,
  `build_product`) dead-stopped at preflight with "not a git repository".
  trackerbot and trackerchat now run with `Git: {Preflight: init, AllowInit:
  true}` — safe because the dirs are always fresh and empty — so those workflows
  start cleanly with no manual `git init`.

- **Checkpoint no longer bloats with per-node episode-summary copies (#491).**
  Per-node context scoping aliased the running `episode_summaries` / `episode_summary`
  aggregate under `node.<id>.…` for *every* node, so a long build accumulated one
  bounded-but-large (~4 KB) copy per node — a 184 KB checkpoint dominated by them.
  These running-aggregate keys are now excluded from per-node scoping (they're
  global by nature, already bounded on their live key, and nothing reads the
  scoped copies). Checkpoint size stays flat instead of climbing with milestone
  count; the live summary the model sees is unchanged.

### Changed

- **Spec-less "build me X" requests route to `ask_and_execute` (#498).** The chat
  intent classifier is now biased so that when a user only describes an idea (no
  written spec) and asks to build/make/create it, it prefers a workflow that
  discovers and writes the spec itself (`ask_and_execute`) over one that hard-
  requires a pre-existing `SPEC.md` (`build_product*`, which would dead-stop at its
  spec-preflight). A user with only an idea now reaches a shipped artifact without
  pre-writing a spec. (The durable path — an embedded `idea_to_spec` interview
  workflow chained to `build_product` — remains blocked on embed-FS subgraph
  resolution and is deferred.)

- **Per-node cost in the run summary (#490 visibility).** The `tracker run`
  node-execution table now shows a **Cost** column per node, so the
  verification-vs-implementation spend is visible at a glance (e.g.
  `VerifyMilestone $1.56` next to `Implement $1.64`) instead of reverse-engineering
  the activity log — making the verify-cadence tuning a data-driven decision.

- **In-flight milestone work is preserved on node failure, by default (#488).**
  When a node fails terminally, the engine now snapshots the project working
  tree's uncommitted code — **tracked changes AND untracked new files** — to a
  recoverable ref `refs/tracker/wip/<runID>/<nodeID>`, and says so with the
  recovery command. It's **non-destructive** (a throwaway-index `commit-tree`, so
  the working tree and index are untouched — the work also stays in place for an
  in-workdir resume) and **default-on** whenever the working dir is a git repo
  (no flag needed). This replaces the earlier terse "git artifact repository
  unavailable / re-run with --git-artifacts" warning, which pointed at the wrong
  mechanism: git-artifact tracking snapshots the *artifact dir* (transcripts),
  not the project code. Wired via the new `pipeline.WithWorkDir` engine option
  (set from `Config.WorkingDir`). Git-artifact tracking stays opt-in and no
  longer warns on its absence.

- **Failures lead with the cause, not the plumbing (#492).** When a run fails,
  the `tracker run` summary now leads with a classified, human-first banner —
  e.g. `💳 Billing / quota exhausted` with the account/remediation, or
  `🔑 Authentication failed`, `⏳ Rate limited`, `📏 Context too long`,
  `🌐 Network error`, `⚙️ Configuration problem` — instead of a bare
  `ERROR: pipeline execution: handler error at node "X": …` wrapper. The final
  stderr line is a terse classified one-liner rather than the raw wrapped blob.
  The chatops (Slack) failure fallback uses the same classification. New shared
  `tracker.ClassifyFailure` / `FailureCause`, reused across surfaces (the
  mechanism behind the error-UX epic #493).

### Added

- **`tracker diagnose` flags cost asymmetry (#353).** When one backend with no
  prompt caching dominated a run's cost — the failure mode where a slow, uncached
  provider in a review fan-out silently drives most of the bill — diagnose now
  surfaces it: which provider, how much it spent, its share of the total, and the
  uncached input volume, plus how to fix it (a per-node `max_cost_usd:` cap,
  routing the lane cheaper, or reshaping a fan-out to escalate-on-fail). The
  detector is conservative (non-trivial spend, a real fan-out, a large uncached
  dominator) so healthy runs never trip it. Makes the "dominated the run
  unnoticed" problem noticed.

- **Actionable provider billing/quota errors (#487, phase 1).** When a run stops
  because a provider reports insufficient credit ("credit balance is too low",
  `insufficient_quota`), the failure message now identifies *which account* to
  top up: the provider, the env var that supplied the key (e.g.
  `$ANTHROPIC_API_KEY`), a **masked** key fingerprint (never the raw key), and
  the provider's billing URL — so a user with multiple accounts isn't left
  guessing. A billing error is now also classified as non-retryable regardless of
  how it's wrapped, so it can never be mistaken for a transient failure and
  retried into the same empty balance. New exported `llm.IsBillingError` /
  `llm.BillingHelp`. (An explicit resumable `PAUSED_BILLING` state is the planned
  phase 2.)

### Changed

- **`tracker init build_product` scaffolds a starter `SPEC.md` (#456).** The
  flagship workflow builds from a `SPEC.md`, and running it without one used to
  hard-exit with a bare `ERROR: SPEC.md not found`. Now `tracker init` for the
  build_product family also drops a small, genuinely buildable starter spec (if
  absent — never overwrites), so the documented path (init → edit → run) succeeds
  out of the box. The workflow's missing-spec message now points at
  `tracker init build_product` instead of dead-ending. The README Quick Start
  leads with a zero-prerequisite success (`tracker ask_and_execute`) and frames
  build_product as the "bring a spec" path.

### Tooling & verification

- **Golden-trace conformance fixtures for downstream port verification.** New
  `tracker-conformance golden <fixture.dip>` subcommand emits a normalized,
  deterministic trace (event sequence + per-node `SessionStats` + aggregate
  `UsageSummary` + terminal status/class) generated via a stub completer — no API
  keys, no timestamp/run-id/duration noise. Committed goldens
  (`cmd/tracker-conformance/testdata/golden/*.golden.json`) ship in lockstep with
  the `tracker` tag so an embedding project can pin a version and diff for
  event-schema / handler-contract / usage-shape drift. Regenerate with
  `go test ./cmd/tracker-conformance -run TestGoldenTraces -update-golden`.
  Fixtures cover `start`/`exit`/`tool`/`wait.human`/conditional/`codergen`/
  `parallel`/`parallel.fan_in`, the `EventStageRetrying` retry path, and the
  `success`/`fail`/`budget_exceeded` terminals. The schema (v2) groups events
  per-node plus a node-less pipeline stream and sorts trace entries by node id so
  concurrent parallel branches are deterministic; `validation_overridden` and
  subgraph/manager_loop/interview remain documented gaps
  (`docs/architecture/embedding.md` §5).

## [0.46.0] - 2026-07-21

The transport-boundary release: the core is now fully UI-agnostic, with the Slack
bot (`trackerbot`) and a terminal REPL (`trackerchat`) as two first-class peers on
one library path, plus mid-run steering, per-run cost estimation, and a full
Slack experience layer.

### Added

- **`trackerchat` — a terminal REPL transport (second boundary consumer).** A
  new `cmd/trackerchat` binary drives pipelines from stdin/stdout: type a
  request, answer gates inline (a number/label picks a choice, anything else is
  free text), watch the run. It's built from the same `transport/chatops` core
  as the Slack bot — the transport-specific code is a terminal `ThreadUI` + a
  stdin loop, so every shared feature (commands, gating, estimate/confirm,
  budget-bump, steer, resume) is inherited. The transport-neutral logic lives in
  the new `transport/cli` package and is unit-tested end-to-end via a fake
  dispatcher (no LLM/Slack). This is the "prove the boundary with a second
  transport" milestone from the transport-boundary plan.

- **`trackerbot` Slack Tier-3 surfaces: `/tracker` slash command + App Home tab.**
  `/tracker <what you want>` runs from anywhere (no `@mention`) by opening a
  thread and routing exactly like a mention, so all in-thread commands and gates
  apply. The App Home tab shows a how-to plus a live list of active runs. Both
  reuse the Runner; only Slack-specific wiring is added (`cmd/trackerbot/tier3.go`).
  They need extra Slack app config (a registered slash command + `commands`
  scope; the Home tab + `app_home_opened` subscription) — see the README. New
  `chatops.Runner.ActiveRuns()` accessor backs the dashboard.

- **`Config.SteeringChan` — mid-run context injection.** A new core `Config`
  field forwards to the engine's `WithSteeringChan`: maps sent on the channel
  merge into the pipeline context between nodes (non-blocking drain), visible to
  edge selection and the next node's prompt. Senders namespace keys (e.g.
  `steer.guidance`). Documented in the transport-boundary doc's "Control a run".

- **`trackerbot` `steer <guidance>` command.** Nudge a running workflow with a
  note mid-flight — `@trackerbot steer prefer the smaller change` injects
  `steer.guidance` into the run's steering channel, surfacing at the next node.
  A workflow acts on it only if it references `steer.guidance`; otherwise it's a
  harmless context value. The note is in the `steer.*` namespace, never on the
  tool-command interpolation allowlist.

- **`trackerbot` budget-bump recovery.** When a run hits its cost ceiling
  (`budget_exceeded`), the failure message now nudges `bump <dollars>` (with a
  suggested ceiling ~2× what was spent) instead of a plain `retry` — re-running
  at the same cap would just breach again. `@trackerbot bump 10` re-runs the
  thread's last workflow with a $10 ceiling.

- **`trackerbot` `status` reports live progress.** For transports with a live
  status card, `@trackerbot status` now appends a `5/9 steps · $1.12 · Implement`
  digest (steps done, spend so far, current node) instead of just the run state.

- **`trackerbot` suggests workflows when a request can't be resolved.** An
  unrecognized mention or unknown workflow now gets a compact "Try one of: …"
  hint (plus a pointer to `@trackerbot workflows`) instead of a dead-end error.

- **`trackerbot` `workflows` command + retry-on-failure nudge.**
  `@trackerbot workflows` (or `wf`) lists the built-in workflows (name + goal) in
  the thread, and a failed run's message now ends with "reply `retry` to run it
  again" so recovery is one word away at the moment it's needed.

- **`trackerbot` `retry` command.** `@trackerbot retry` (or `again` / `rerun`)
  re-runs the thread's most recent workflow as a fresh run — one-word failure
  recovery / iteration, pairing with the delivery card's "mention me again"
  nudge. The runner remembers the last run per thread.

- **`trackerbot` richer delivery.** A finished run now posts a results line with
  the outcome, cost, and **duration**, and surfaces the deliverable itself — if
  the run produced a URL anywhere in its output (an explicit `deploy_url` /
  `pr_url` / `preview_url` / `url`, or *any* http(s) URL found in the context) it
  becomes a `🔗` link; otherwise the artifacts dir — plus a "mention me again to
  iterate" nudge. Detection is transport-neutral (`detectDeliverable`), so other
  transports inherit it.

- **`tracker.EstimateRun` + `tracker estimate <workflow>` — a pre-run cost/scale
  ballpark.** Static analysis (via `Simulate`) prices each agent node's model
  against a turn heuristic, returning steps, agent-node count, distinct models,
  and a Low–High cost range with an expected value (`build_product` →
  `$0.65–$10.02, expected ~$3.56`). It's a rough estimate by design — actual cost
  depends on turns and loop counts — so the range is wide. The `trackerbot`
  mention flow now posts this estimate up front ("tells you the bill before you
  spend") and, above `TRACKERBOT_CONFIRM_OVER_CENTS` (default $2), requires a
  **Run it / Cancel** click before spending. Any transport / the CLI can call
  `EstimateRun`.

- **`transport/chatops` — the transport-neutral core of a chat front-end.**
  Lifted the transport-agnostic logic out of `cmd/trackerbot` (Runner, the
  `ThreadInterviewer` over a `ThreadUI` seam, the notifier, delivery, durable
  `Store`, intent) into a reusable package, so a new chat transport
  (Discord/Teams/Email) is a `ThreadUI` + auth, not a rewrite. `cmd/trackerbot`
  keeps only the Slack-specific transport. No behavior change.

- **`trackerbot` live status card.** Instead of a wall of per-event messages, a
  run now posts **one** message that updates in place (`chat.update`) into a live
  dashboard: workflow, state, a progress bar with the current node, step count,
  elapsed, and spend vs budget — driven entirely by the pipeline event stream
  (built transport-neutrally in `transport/chatops`, so future transports inherit
  it). When the card is active the notifier quiets its per-stage/cost chatter.

- **Transport conformance suite (Ship 4) — an executable definition of a correct
  transport.** New `transport/conformance` package: `RunInterviewerSuite(t,
  newSubject)` drives any `handlers.Interviewer` through every gate mode (choice /
  yes-no / freeform / interview) and asserts cancellation unblocks a waiting gate.
  Both a minimal in-package reference interviewer and the real `SlackInterviewer`
  pass the same suite, proving it is transport-neutral — a future web/mobile
  transport runs it the same way to prove conformance before shipping. The
  transport-boundary doc now lists the enforced invariants (one terminal event,
  panic containment, per-run isolation, durable resume) a transport inherits and
  must not re-implement. Follow-ups: a test pins `Config.Subgraphs` resolves
  through `NewEngineFromGraph`, and a wire-stability guard pins the NDJSON
  `StreamEvent` envelope's field set so an accidental add/rename is a reviewed
  change, not a silent break for subscribers.

- **`trackerbot` — drive Tracker pipelines from Slack (#473).** A new
  `cmd/trackerbot` binary: mention `@trackerbot make me an app that …` (or
  `run <workflow>`) and it starts a pipeline in a Slack thread, streams
  notifications and human-gate questions to that thread, and delivers the result
  — arbitrarily many runs at once, one per thread, each isolated. Natural-language
  intent routes free text onto a workflow (LLM classifier with a grammar
  fast-path); all four gate modes (choice / yes-no / freeform / interview) work
  in-thread; control commands (`status` / `cancel` / `runs` / `help`); a failed
  run posts a real diagnosis. Built as a pure consumer of the library boundary
  (`Config.Interviewer`, the event stream, `RunManager`) — plus `tracker.NewLLMClient`
  for standalone classification. Socket Mode (no public endpoint). See
  [`cmd/trackerbot/README.md`](cmd/trackerbot/README.md). Part of the Transport
  boundary workstream (#472).

- **`NewEngineFromGraph`, `Config.Subgraphs`, `Engine.TokenTracker()` (#478).**
  The engine assembly now accepts a pre-parsed `*pipeline.Graph` and a pre-loaded
  subgraph map, so a caller that loads/validates the graph and resolves
  `subgraph_ref` files itself (the CLI) can share the library's client/registry/
  budget/interviewer wiring instead of duplicating it. `Engine.TokenTracker()`
  exposes the run's token/cost tracker for an in-process transport (the TUI).
  `Config.ToolSafety` threads the tool-handler security config (denylist/
  allowlist, output limits, env passthrough) through the library, and the client
  builder now tolerates a missing native LLM client for the claude-code/acp
  backends (they run out-of-process). Groundwork for routing the CLI/TUI through
  the library `Config` path. Part of the Transport boundary workstream (#472).

- **`Config.LLMTrace` — raw LLM trace stream for library callers (#478/#475).**
  A caller can now attach an `llm.TraceObserver` via `Config.LLMTrace`; it is
  wired onto whichever `*llm.Client` backs the run (auto-created or supplied via
  `Config.LLMClient`), so a library consumer gets raw request/reasoning/text/
  tool trace events without owning the client. Previously only the CLI, which
  builds its own client, could attach a trace observer. A prerequisite for
  routing the CLI/TUI through the library `Config` path. Part of the Transport
  boundary workstream (#472).

- **`RunManager` — concurrent run owner for services (#479).** A transport-neutral
  library type that owns many pipeline runs at once, keyed by a caller-chosen
  external id (e.g. a Slack `thread_ts`). `Start` launches a run in its own
  goroutine with an isolated per-key working directory (`WithWorkDirBase`),
  honors an optional concurrency cap (`WithMaxConcurrent` → `ErrAtCapacity`) and
  an active-key guard (`ErrRunKeyActive`), and exposes lifecycle via
  `ManagedRun` (`State`, `Done`, `Result`, `RunID`) plus `Get`/`List`/`Cancel`/
  `Forget`. It provides the mechanism (isolation, lifecycle, capacity) and leaves
  admission policy to the caller. Resume-on-restart is a caller concern: each run
  has its own workdir, so a caller persists key→workdir and uses `MostRecentRunID`
  + `Config.ResumeRunID` after a restart. The direct concurrency substrate for
  the forthcoming Slack transport (#473). Part of the Transport boundary
  workstream (#472).

- **Node-attributed cost events (#475).** `EventCostUpdated` now carries the
  `NodeID` of the node whose completion triggered it (on the live stream and the
  NDJSON `node_id`). A subscriber can attribute cumulative cost to a node and
  derive per-node deltas by diffing consecutive snapshots — enough for a remote
  UI (Slack/web/mobile) to render per-node spend from the stream alone, without
  in-process access to the `llm.TokenTracker`. (The in-process TUI continues to
  read the tracker directly; retiring that side channel is deferred.) Part of
  the Transport boundary workstream (#472).

- **Run-start snapshot event (#475).** `EventPipelineStarted` now carries a
  `RunSnapshot` (`PipelineEvent.Snapshot`): the node inventory (id, label,
  handler) plus start/exit nodes and, on resume, the current node and
  already-completed nodes. A subscriber that joins at run start can seed its
  progress model directly from the stream instead of separately reading the
  graph and checkpoint. Part of the Transport boundary workstream (#472).

- **Authoritative terminal-status event (#475).** A pipeline run's terminal
  event now carries a `TerminalStatus` field — `PipelineEvent.TerminalStatus`
  on the live stream and `terminal_status` on the NDJSON (`--json`) wire format.
  It is set only on the single terminal event of a run (`pipeline_completed`,
  `pipeline_failed`, or `budget_exceeded`) to one of `success`,
  `validation_overridden`, `fail`, or `budget_exceeded`, and empty on every
  other event. A subscriber that joins mid-run can now treat "any event with a
  non-empty `TerminalStatus`" as the authoritative run-finished signal and
  headline, instead of reconstructing it from accumulated state. Part of the
  Transport boundary workstream (#472).

- **`Config.Interviewer` — custom in-process human-gate seam (#474).** Library
  callers can now inject their own `handlers.Interviewer` (optionally implementing
  the richer `FreeformInterviewer` / `LabeledFreeformInterviewer` /
  `InterviewInterviewer` extensions, plus the optional `Actor()` / `Cancel()` /
  `ContextSetter` side-interfaces). When set it takes precedence over
  `AutoApprove`, `WebhookGate`, and `Autopilot`; nil is a no-op. This is the seam
  that lets interactive transports (Slack, web, mobile) drive gates through the
  convenience `tracker.Run` / `tracker.Config` API instead of dropping to the
  lower `handlers.WithInterviewer` layer — the first step of the Transport
  boundary workstream (#472).

### Changed

- **The CLI no longer sets process-global gateway env (#478).** `--gateway-url` /
  `--gateway-kind` now flow to `run`/`runTUI` and onto `Config.GatewayURL` /
  `GatewayKind` (per-run) instead of `os.Setenv("TRACKER_GATEWAY_*")`. A
  directly-set `TRACKER_GATEWAY_URL` env var still works via the library's
  existing fallback. Completes the CLI→library unification: every config now
  flows through `Config`, nothing through process-global env.

- **Both `tracker run` paths (plain/JSON and the TUI dashboard) now route
  through the library engine (#478).** `cmd/tracker` builds a `tracker.Config`
  and calls `tracker.NewEngineFromGraph` instead of hand-assembling the LLM
  client, registry, and engine — deleting `buildTUIRegistry`/`buildTUIEngine`
  and the plain-path equivalents, making the library the single orchestration
  path. The CLI keeps its own pipeline loading (subgraph-file resolution via
  `Config.Subgraphs`), git preflight, TUI wiring (event/agent/trace handlers →
  `prog.Send`), and interviewer selection; the library owns the client, token
  tracker (shared with the dashboard via the new `Config.TokenTracker`), and
  interviewer lifecycle. No user-facing behavior change. Part of the Transport
  boundary workstream (#472).

- **`Engine.Close` cancels a cancellable interviewer it owns (#478).** When the
  library builds the human-gate interviewer (e.g. a webhook interviewer via
  `Config.WebhookGate`), `Engine.Close` now calls its `Cancel()` so the callback
  server is torn down with the run instead of leaking. Interviewers supplied via
  `Config.Interviewer` that implement `Cancel()` are also cancelled. Part of the
  Transport boundary workstream (#472).

- **Webhook gate callback port defaults to an ephemeral `:0` for library callers
  (#476).** When `Config.WebhookGate.CallbackAddr` is empty, the callback server
  now binds an OS-assigned port instead of the fixed `:8789`, so a service
  running many webhook-gated pipelines in one process no longer collides on the
  second `net.Listen`. The bound address is advertised to the external service
  via each gate payload's `callback_url`, so an ephemeral port is transparent.
  The `tracker` CLI is unchanged (its `--gate-callback-addr` still defaults to
  `:8789`); set `CallbackAddr` explicitly to pin a port. Part of the Transport
  boundary workstream (#472). (Investigation also confirmed the codergen
  `nativeOnce` is a per-handler field, not shared across runs, and the library
  path sets no process-global gateway env — so no further isolation changes were
  needed.)

- **`PromptPlain` moved from `tui/render` to `pipeline/handlers` (#477).** The
  plain-text prompt word-wrap helper used by `ConsoleInterviewer` lived under
  `tui/` but was imported only by the core human-gate handler, giving the engine
  a package-path dependency on the TUI tree. It now lives in `pipeline/handlers`
  (as `handlers.PromptPlain`) and the `tui/render` package is removed, so no
  core package imports anything under `tui/`. Behavior is unchanged. Part of the
  Transport boundary workstream (#472).

### Fixed

- **Transport hardening (Ship 3): kill the false green + a gate-button codec
  bug.** Deleted the dead `chooseInterviewer` (and `chooseAutopilotInterviewer`),
  which had no caller yet still carried five passing tests — so the CLI's live
  interviewer selection (`applyInterviewerToConfig`, `chooseTUIInterviewer`, the
  core of the #478 refactor) now has real coverage instead of misleading green.
  Fixed the Slack button action-id codec to put the gate id in the trailing field
  (`gate|<index>|<id>`) so a click never misroutes if the id contains the `|`
  separator. Added tests for gateway resolution via the `Config` *argument* path
  (previously only the env path was covered) including the fail-closed
  `ErrGatewayRouteRefused`.

- **Transport hardening (Ship 2): `trackerbot` safety, cost governance, and the
  token double-count guard.**
  - **`trackerbot` authorization** — `TRACKERBOT_ALLOWED_USERS` restricts who may
    trigger paid runs (empty = open, logged loudly). The gate lives in the
    transport (where Slack identity is), so it also blocks control commands
    (`cancel`/`status`) for unauthorized users and keeps the Runner
    transport-agnostic.
  - **Fail-closed per-run budget** — chat-triggered runs carry a default cost
    ceiling (`TRACKERBOT_MAX_COST_CENTS`, default $5) so a mention can never spend
    unbounded; the ceiling is shown in the run's ack.
  - **Workdir lifecycle** — a finished run's workdir is reaped by default
    (bounding disk under sustained load; `TRACKERBOT_KEEP_WORKDIRS=1` retains it),
    and a startup sweep removes orphaned workdirs no store record references.
  - **`TokenTracker` double-count guard** — `attachClientObservers` now attaches
    the tracker idempotently (`llm.Client.HasMiddleware` identity check), so a
    caller that supplies a `*llm.Client` already carrying the same tracker plus
    `Config.TokenTracker` no longer counts every token twice. Docs on
    `Config.TokenTracker` / `LLMTrace` / `NewLLMClient` clarified.
  - **Terminal-status guarantee scoped in the docs** — the "exactly one terminal
    event" wording now correctly scopes to the top-level run (a subgraph /
    `manager_loop` budget child emits its own scoped `budget_exceeded`); use the
    event whose `NodeID` is unscoped as the run-level finish.

- **Transport hardening (Ship 1): contain failures at the shared seams
  (multi-dimension review follow-up).** A four-dimension review of the transport-boundary +
  `trackerbot` work surfaced a cluster of missing invariants; each is now
  enforced once in the core so every transport (TUI, Slack, future web/mobile)
  inherits it:
  - **A handler panic no longer crashes the host.** `Engine.Run` now recovers a
    panic on the main run goroutine, emits a terminal fail event, and returns
    `(nil, err)` — so one panicking run can't take down every other concurrent
    run a `RunManager` owns. `RunManager.execute` additionally reaps
    (cancel/release/close) in a `defer` with its own recover, so a panic can
    never leak a capacity slot or hang `Done()`/`Result()`.
  - **Nil-result invariant errors now emit a `TerminalStatus`.** The terminal
    backstop previously early-returned on a `nil` result, so exits like
    node-not-found, no-outgoing-edges, and unresolved edge conditions (raised
    after `pipeline_started`) emitted no terminal event — a stream-only
    subscriber (Slack thread) hung forever. The backstop now emits a `fail`
    terminal event for these too, completing the #475 guarantee.
  - **`retry_target` is validated against the graph** (mirroring
    `restart_target`), so a typo fails loudly instead of routing into an opaque
    "node not found".
  - **Checkpoint and `trackerbot` state files are written atomically**
    (temp-file + rename), so a crash *during* a write can't corrupt the one file
    whose job is crash recovery; a corrupt `trackerbot` state file is preserved
    aside and logged loudly rather than silently dropping every resumable run.
    A new test also pins that a crash while a **human gate** is waiting resumes
    at the gate without re-running the completed upstream node (its output was
    checkpointed before the gate blocked) — node-granularity durability, verified.
  - **`trackerbot` rejects path-shaped workflow names** before `ResolveSource`,
    closing a traversal where the grammar intent fallback could load an
    arbitrary `.dip` off the host (e.g. `run ../../../etc/hosts`).
  - **The CLI/TUI no longer stores a typed-nil `*llm.Client`** into the
    `Config.LLMClient` interface, which had defeated the env-build fallback and
    risked a nil-deref on a native-backend override.

- **Every terminal exit now emits a `TerminalStatus` (#475 follow-up).** A
  fresh-eyes review found the strict-failure halt (a node returns `outcome=fail`
  with only unconditional edges — the common "tool step failed, no fail edge"
  stop) and several invariant-error exits emitted `EventStageFailed` but no
  terminal event, so a stream-only subscriber (Slack/web) never saw the run
  finish. `Engine.Run` now has a backstop that guarantees exactly one terminal
  event carrying `TerminalStatus` on every exit (per-path emits still fire; the
  backstop only covers the gaps, and `haltForBudget` is marked so it is not
  double-emitted).

- **`Engine.Run` / `tracker.Run` return the terminal `Result` alongside the
  error on a failed run.** Previously a handler-error / strict-failure /
  cancelled exit returned `(nil, err)`, discarding `RunID` and `Status`. It now
  returns the populated fail `Result` with the error, so callers (notably
  `RunManager`) can correlate and diagnose a failed run. Only an init/invariant
  failure before any terminal result yields `(nil, err)`. `RunManager` also no
  longer reports `RunCanceled` for a run that genuinely succeeded in the
  cancellation race window.

- **TRK102 lint no longer false-positives on plan-approval gates.** The
  "unmarked override edge" rule (#348 follow-up) used an unbounded transitive
  reverse walk for its "gate reachable from a failure" predicate, which in a
  cyclic workflow reached unrelated upstream failures on the shared forward spine
  and wrongly flagged plan-approval gates like `build_product`'s `ApprovePlan`.
  The predicate is now **direct**: a gate qualifies only if a failure escalates
  straight into it (a direct `outcome = fail` incoming edge, or the gate being a
  node/graph `fallback_target`) — matching the rule's own stated intent.

- **Goal-gate escalations honor a human override (#348 defect 2).** A human who
  chooses "accept" at a failed `goal_gate`'s escalation now resolves that gate
  as overridden, so the run completes `validation_overridden` instead of
  draining retry budget and failing with the gate still at `outcome=fail`. Only
  a human actor resolves a failed gate (autopilot/`--auto-approve`/webhook still
  fail an unsatisfied goal gate); the override is recorded against the specific
  gate (`OverrideDetail.CoveredGates`) and cleared if the gate re-executes.
  The `build_product` and `build_product_with_superspec` workflows now mark their
  post-build escalation "accept" edges (`EscalateReview`/`EscalateToHuman → Cleanup`)
  with `override: true`, so accepting a flagged `FinalSpecCheck` failure completes
  the run as `validation_overridden` (routing unchanged; clears the TRK102 lint hint).

## [0.45.0] - 2026-07-14

### Changed

- **dippin-lang bumped v0.48.0 → v0.49.0.** Reconciles tracker's condition
  handling with the parser fixes in
  [dippin v0.49.0](https://github.com/2389-research/dippin-lang/releases/tag/v0.49.0).
  All three pins move together: the go.mod library dep, the `.github/workflows/ci.yml`
  standalone `dippin` CLI, and `tracker_doctor.go`'s `PinnedDippinVersion`.
- **Condition parsing is now escape-aware (#444 reconciliation, #470).** Logical
  splitting (`||`/`&&`) and comparison-operator discovery (`=`/`==`/`!=` and the
  word operators) both ignore content inside double quotes. Exactly one surrounding
  quote pair is removed from every RHS, and `\"`/`\\` are decoded inside it. A quote
  preceded by an odd run of backslashes is escaped; an even run closes the operand;
  an **unmatched double quote is now a loud error** (carrying the original
  expression and, at load time, the `.dip` source location) instead of a silent
  mis-parse. Semantic validation applies the same quote-aware grammar to **every
  logical branch independently**, so a malformed later branch is rejected even when
  an earlier branch would short-circuit at runtime.
- **Docs:** added a rolling `ROADMAP.md` (Now/Next/Later workstreams) and a matching
  website Roadmap page; corrected inaccurate CLI/workflow examples on the site
  (`--max-tokens` takes an integer, `tracker-swebench --dataset`, Codex reviewer
  model).

### Tooling & verification

- **`tracker-swebench` `main()` decomposed (#469).** The ~200-line entrypoint
  (cyclomatic 44 / cognitive 74) was split into focused, behavior-preserving helpers,
  each under the complexity-8 gate; the two grandfathered `main()` entries burn out
  of the ratchet baseline (218 → 216). Each SWE-bench container is now bounded to
  1.0 CPU (was 2.0) so concurrent instances don't oversubscribe the host, and the
  per-instance prompt temp file is written under the run's results dir instead of the
  system temp dir.

## [0.44.0] - 2026-07-13

### Changed

- **dippin-lang bumped v0.43.0 → v0.48.0.** `dipx.Pack` migrated to its new
  `(ctx, entry, io.Writer, PackOptions)` signature. (`PackOptions.NoInline` — ship
  referenced files as bundle assets — is now available upstream.)
- **Example pipelines restored to grade A under dippin v0.48 (dippin bump follow-up).**
  After the dippin-lang bump to v0.48, `make doctor` (which runs dippin via
  `go run …@$(DIPPIN_VERSION)` read from `go.mod`) flagged redundant fan-out edges
  (DIP153), unused `weight:` attributes (DIP151), and a few missing failure-route /
  `max_restarts` hints — dropping 18 examples below A (errors stayed 0, so runtime
  was unaffected, but the grade gate was red). All fixes are behavior-preserving
  cleanups; core pipelines keep their design comments. (`.github/workflows/ci.yml`'s
  standalone `dippin` CLI pin is also bumped v0.22.0 → v0.48.0 to keep it in sync
  with the go.mod dep, though the enforcing channel is go.mod, not that install.)

### Fixed

- **Condition evaluator no longer misroutes on `||`/`&&` inside values (#444).**
  Splitting is now quote-aware, so a condition value that legitimately contains
  `||`/`&&` (a URL, regex, or stderr fragment) evaluates correctly instead of
  silently splitting into phantom clauses. `contains`/`startswith`/`endswith`/`in`
  now strip surrounding quotes on their operand like `=`/`==`/`!=` already did.
- **Human-gate timeouts no longer leak the interviewer goroutine (#446).** On
  timeout the handler now cancels the interviewer (when it implements `Cancel()`),
  turning a permanently-blocked goroutine into orderly teardown.
- **claude-code error classification is no longer flipped by benign output (#447).**
  The network/budget matchers are anchored to error-shaped phrases (e.g.
  `connection refused`, `budget exceeded`) instead of bare `connection`/`budget`,
  so an unrelated log line can't turn a hard failure into an infinite retry.
  (Parsing the CLI's NDJSON error events as the primary signal is a follow-up.)
- **The interview-result handler fails the node instead of panicking (#448).** A
  JSON marshal failure now returns an error routed as a node failure rather than
  crashing the pipeline process.
- **The canonical `make ci` complexity gate is real, green, and CI-enforced (#468).**
  It previously could not pass: `ci.yml` never ran it, the pre-commit hook only
  checked staged files, and the whole-repo scan double-counted `.worktrees/`
  copies (~10× inflation). The gate now runs a **ratchet** — a checked-in
  `scripts/complexity/baseline.txt` grandfathers the current cyclo/cognitive/
  file-size debt and may **only shrink**; a new or worsened violation fails the
  build. Analyzers are pinned (gocyclo v0.6.0, gocognit v1.2.1) and run in
  GitHub Actions. Limits are unchanged (8/8/500); the baseline burns down over
  time via `make complexity-update`.

### Changed

- **`Outcome.Status` is now typed `TerminalStatus` (#445).** Engine comparisons
  drop their `string(...)` casts and a typoed status string (`"succes"`) now fails
  to compile instead of silently routing to the wrong branch. Persisted JSON
  fields stay `string` (unchanged on-disk format).

## [0.43.0] - 2026-07-09

### Added

- **Autonomous spec-forge loop in `build_product` (spec-forge).** A failing
  `SpecLint` coherence gate no longer dead-ends at a human. An autonomous
  `ForgeSpec` agent edits `SPEC.md` to resolve the findings (reconciling, never
  deleting, requirements; elaborating only gaps with a cited seed span), a
  `CheckSpecFidelity` oracle proves no requirement was silently dropped, and the
  loop re-lints until clean — capped at 3 attempts by an on-disk budget and
  failing **closed** via a `SpecForgeFailed` hard-stop (so `--auto-approve` /
  `--autopilot` can't ship a broken spec). The original spec is snapshotted to
  `.ai/decisions/SPEC.original.md` and every ruling is logged to
  `.ai/decisions/spec-forge-log.md`, surfaced to the operator at `ApprovePlan`
  before any build spend. SpecLint also gains a "buildable substance" check so a
  too-thin spec is caught instead of reaching Decompose. This hardens
  **structural coherence**; it does not certify semantic consistency.

### Fixed

- **Packed `.dipx` runs fail loud when a workflow needs `${graph.workflow_dir}`
  (#430).** `graph.workflow_dir` is the source `.dip`'s directory, seeded only on
  source-tree loads; a content-addressed `.dipx` bundle has no source dir, so the
  value was empty and a tool body like `. "${graph.workflow_dir}/scripts/x.sh"`
  silently degraded to `. "/scripts/x.sh"` and aborted under `set -eu`. A packed
  run that references `${graph.workflow_dir}` now errors before any node executes,
  naming the offending node(s) and pointing at the fix (run from source, or drop
  the reference). Source-tree runs, `validate`, and `simulate` are unchanged.

## [0.42.0] - 2026-07-02

### Fixed

- **Milestone lint gate is now milestone-scoped (#436).** `.ai/build/ci-probe.sh`
  passes `golangci-lint run --new-from-rev "$LINT_NEW_FROM_REV"` when `verify.sh` sets the
  milestone base, so a milestone no longer fails on earlier, already-accepted
  milestones' lint debt. FinalBuild still lints the whole tree.
- **FixMilestone now sees the failing gate's real stdout (#437).** The prompt
  includes a `## Failing gate output` block with `${ctx.tool_stdout}` and
  instructs re-running `sh .ai/build/verify.sh` — the fixer is no longer blind to
  a lint/CI failure it never ran.
- **CheckMilestoneOutputs no longer flags unbuilt future milestones (#439).** The
  declared-outputs manifest is scoped to completed milestones (`.ai/milestones/done`
  count), so the early `accept` ship path stops reporting not-yet-built milestone
  directories as missing.
- **CheckMilestoneOutputs parses declared paths, not prose (#440).** Declared-file
  extraction takes the first backticked token per bullet instead of whitespace-
  tokenizing prose, eliminating phantom "missing" entries (`go.sum`, `git.Fake`).
- **Milestone retry cap is exact (#443).** A cap of 3 now runs exactly 3 attempts
  (was `-gt 3`, which ran a 4th and logged "attempt 4 of 3").
- **CheckMilestoneOutputs already probed the working tree (#438).** Verified the
  node `os.Stat`s disk (`[ -d ]`/`[ -e ]`, since #350); no git-tree probe exists.
  The post-mortem's "MISSING from disk" false positives are resolved by #439/#440.

### Changed

- **Lint failures now have an in-band escape hatch (#441).** Lines in
  `.ai/milestones/known_lint_failures` become `golangci-lint --exclude` patterns,
  and the `EscalateMilestone` gate names the exact suppression files to edit
  before retrying.
- **Absent golangci-lint warns loudly (#442).** The gate still runs when the
  linter is missing, but now emits a `WARNING` that lint enforcement is disabled
  (was a quiet `INFO … skipping (optional)`).

## [0.41.0] - 2026-07-01

### Added

- **Opt-in content-hash node-output memoization (#421).** Annotate an agent
  node with `params: { memoize: true }` and a loop-restart that re-enters the
  already-green node with identical resolved inputs now REPLAYS the stored
  successful outcome instead of re-running the handler. The memo key is a
  SHA-256 over the node's resolved attrs (post-interpolation prompt/command)
  and the bare-namespace context it reads — including the `last_response` and
  `human_response` prompt inputs injected into every agent prompt, which are
  hashed unconditionally so an intervening node's new critique invalidates the
  replay. Memoization is **agent-node-only**. A node declaring `writable_paths`
  has working-tree side effects and is **never memoized** — an unconditional hard
  cache miss, so it always re-runs (see the `writable_paths` note below for why).
  Any input change
  yields a different key and re-runs the node. Only successful outcomes are
  memoized (failures never replay), the memo table is persisted in
  `checkpoint.json` so replay survives resume. Off by default: a `.dip` file
  lacking the attr has byte-identical behavior and writes no `memo_entries`.
  Emits `node_memo_replayed` on a replay. Review hardening: the memo key now
  re-includes a bare key the node self-aliased on a prior pass once an
  intervening node OVERWRITES it (so replay can't serve stale output against a
  changed input); the persisted `MemoEntry` now carries the
  `PreferredLabel`/`SuggestedNextNodes` routing hints so a replayed node follows
  the same edge the original did; replayed trace entries are stamped with a real
  timestamp; the replay Outcome deep-copies its `ContextUpdates`/`SuggestedNextNodes`
  so downstream mutation can never corrupt the persisted memo record; and the
  replay path threads the run's `ctx` (instead of `context.Background()`) into
  `finishNode` so cancellation/deadlines still apply; and the replay lookup now
  enforces the "failures never replay" contract on the READ side too — a
  non-success memo record (only reachable via a corrupted/hand-edited checkpoint,
  since the store site is gated on `OutcomeSuccess`) is treated as a cache miss
  and the node re-runs live rather than replaying a stored failure into routing.
  A node declaring `writable_paths` is an **unconditional** hard
  miss — it always re-runs and is never replayed, with no warning (a by-design
  policy skip, not a key-computation failure). The miss is keyed on attr
  **presence**, not a non-empty value, mirroring `AgentConfig.WritablePathsSet`
  and the fs-jail gate — so the adapter's `writable_paths: ""` bypass-defense
  sentinel still refuses memoization (#425 review). Such a node mutates and reads the
  agent's session `working_dir`, but tracker can only fingerprint the ARTIFACT
  repo (`<artifactDir>/<runID>`), a different directory — so any content
  fingerprint would prove nothing about the tree the agent actually read/wrote
  and could replay against a changed working tree. Until tracker can fingerprint
  the agent's real `working_dir`, side-effecting nodes are simply not memoizable
  (the `TreeFingerprint` helper is retained as the building block for that
  follow-up, but is not used in the memo key today).
- **`build_product` now derives spec-contract artifacts (#306).** `ReadSpec`
  additionally writes `.ai/decisions/spec-ambiguities.md` (one DEFINITE ruling
  per detected SPEC.md contradiction) and `.ai/decisions/behavioral-contracts.md`
  (every non-literal prose guarantee — MUST/never/timing/cardinality — paired
  with a concrete test or grep verification method). Detection keys on the SHAPE
  of the prose (modal verbs, timing/ordering phrases, two-statement
  contradictions), never on a product/language. `ApprovePlan` surfaces both
  artifacts to the operator before the build; `Implement` cites the binding
  ruling; `VerifyMilestone` (new check 5b) and `FinalSpecCheck` disposition each
  in-scope behavioral contract with concrete evidence at the same show-your-work
  bar as the spec-literal grep — an undispositioned contract or an
  absent-but-needed ruling is `STATUS:fail`.
- **`build_product` reviewers now catch self-ratifying tests (#417).** A new
  rubric point 6 (SPEC-EMITTED-VALUE ASSERTIONS) in all three reviewers and in
  `FinalSpecCheck` requires, for every spec-prescribed emitted value (log event
  name, error code, status string), a test whose asserted expected value is the
  SPEC literal itself — `assert(emitted == prod.Constant)` is FAIL (it ratifies
  the constant rather than pinning it to the spec), `assert(emitted ==
  "review.skip")` is PASS — with a cited assertion file:line. `ReadSpec` records
  spec-marked "normative" constants in `behavioral-contracts.md` with the same
  value-asserting verification method, and `SpecLint` rule (f) / the `Decompose`
  coverage table now enumerate spec-emitted values and normative constants so
  none is silently unowned.
- **`build_product` enforces contract-fidelity at external seams (#416).** A new
  rubric point 7 (CONTRACT-FIDELITY AT EXTERNAL SEAMS) in all three reviewers and
  in `FinalSpecCheck`: for every external seam (LLM provider adapter, VCS-host CLI
  like `gh`, or a subprocess whose arg/response shape is contractual), FAIL when
  the only test exercising it uses a fake the production code also defines —
  require a recorded/golden real-provider response OR a CI-reachable real-CLI
  invocation, citing the seam file:line and the test path. Detection keys on the
  seam's ROLE, never on a specific provider/tool/language. `SpecLint` rule (g)
  records an exact external-tool invocation literal (a `gh`/`git` flag string) as
  a contract whose verification method is "the real tool accepts this literal," so
  a wrong-on-its-face literal (e.g. `gh ... -b -`) is flagged as unverifiable
  rather than silently grepped-and-passed. The `SpecLint` rule-(f)/(g) and
  Mandated-tests sentinel changes are mirrored into the intentionally-duplicated
  `SpecLint` node in `build_product_with_superspec.dip` so the two shipped copies
  keep the same prompt/rules and sentinel text in sync (dedup tracked in #307).
  The superspec copy deliberately retains its higher model tier
  (`claude-opus-4-6` / `reasoning_effort: high` vs `claude-sonnet-4-6` / `medium`
  in `build_product.dip`), so the nodes are not byte-identical — only the spec-lint
  contract they enforce is.
- **Sandbox device-node hygiene preflight (#423).** Before any git or subprocess
  handler runs — on both fresh runs and resume — `applyGitPreflight` now verifies
  standard device nodes are usable (at minimum `/dev/null` is a readable+writable
  character device). A suspended/restored sandbox can silently corrupt `/dev/null`
  (e.g. it becomes unreadable or a regular file masquerading as the device),
  which breaks git and reviewer CLIs deep mid-run; that previously surfaced only
  as an opaque `context canceled` failure during the terminal commit. The probe
  now fails fast with a specific, actionable diagnostic (including a `mknod`
  remediation) instead. The probe is portability-guarded (POSIX real check,
  Windows no-op) and injectable, so it runs ahead of and independent of the git
  policy and never touches the host device in tests. No new behavior when
  `/dev/null` is healthy.

### Changed

- **Behavior-preserving decomposition of the config parsers to satisfy the
  complexity gate (#393 follow-up).** `(*Node).AgentConfig`, `(*Node).RetryConfig`,
  `(*Node).ParallelConfig` (`pipeline/node_config.go`) and
  `(*CodergenHandler).buildConfig` (`pipeline/handlers/codergen.go`) were split
  into small focused helpers so both gocyclo and gocognit report <=8 for every
  function. Pure mechanical extraction: the graph-default-then-node-override
  order, all conditions, and evaluation semantics are unchanged — no new attrs,
  no API changes, no behavior change.
- **`build_product` review panel reads a bounded diff and tiers its models
  (#418).** A new `ComputeReviewDiff` tool node (inserted
  `ClearStaleReviews -> ComputeReviewDiff -> ReviewParallel`) computes the
  cumulative `base..worktree` diff once into `.ai/build/review-diff.md` — base is
  the run's commit captured at `Setup` (`run-base-sha`), with the same empty-tree
  fallback the per-milestone diffs already use (no hard-coded path/range). `git
  diff <base>` (no `..HEAD`) compares base to the working tree, so
  accepted-but-uncommitted milestone work is included; untracked files are listed
  separately. Each reviewer's scope sentence now points its PRIMARY read at that
  diff (full tree available on demand, not mandated). The diff-scoping and model
  tiering do not touch the reviewer rubric — its original five points are
  unchanged. (Points 6 (#417) and 7 (#416) are additive rubric extensions,
  documented in their own entries below.)
  `ReviewClaude` drops to `claude-sonnet-4-6` and `ReviewCodex` to `gpt-5.2`;
  `ReviewGemini` (adversarial) stays `gemini-2.5-pro` and `SynthesizeReviews` is
  unchanged. Steady-state this is the dominant input-token cost (reviewers no
  longer each re-walk the whole tree ×3, and 2 of 3 lanes run mid-tier). Review
  hardening: `ComputeReviewDiff` guards against running outside a git work tree
  and now captures each `git diff` exit status — most git failures
  (safe.directory, corrupt repo, bad object) exit non-zero while still printing
  error text, so an empty-output check alone would let git errors masquerade as
  a valid diff; on any failure the artifact is overwritten with an UNAVAILABLE
  header so reviewers fall back to reading the working tree directly.
- **`build_product` tiers cheaply-verified agent nodes (#419).** `SpecLint`
  (gated by its own `STATUS:fail`-first contract) and `ReadSpec` (gated by the
  `ApprovePlan` human review) drop to `claude-sonnet-4-6` + `reasoning_effort:
  medium`; their downstream gates are unchanged. `SynthesizeReviews`,
  `FinalSpecCheck`, and the adversarial `ReviewGemini` lane stay frontier/high.
- **Artifact-repo health check + reattach on the never-lose-work commit path
  (#423).** `commitWIPBeforeRouting` now probes artifact-repo availability via a
  new `gitArtifactRepo.ensureHealthy()` before committing work-in-progress; if
  the repo has gone unreachable post-suspend it attempts a single reattach
  (clear the latched failure + idempotent re-`Init`, capturing the current tree).
  The health probe compares `git rev-parse --show-toplevel` against the artifact
  dir, so a nested run dir whose own `.git` was lost is treated as unhealthy
  (and reattached) instead of silently resolving against — and committing into —
  the user's enclosing repository.
  On the **terminal** never-lose-work paths (handler-error halt and failing exit
  node) an unrecoverable repo is now surfaced as a HARD signal — a new
  dedicated `EventWorkPreserveFailed` diagnostic plus an
  `EngineResult.WorkPreserveFailed` flag — rather than degrading silently to a
  best-effort `EventWarning`. The signal is a distinct event type (not an extra
  `EventStageFailed`) precisely so `tracker diagnose` does **not** count it as
  another per-node execution attempt — emitting it as `stage_failed` would have
  inflated the failed node's `RetryCount` / `IdenticalRetries` (#428 review).
  The TUI adapter maps `EventWorkPreserveFailed` to the same `MsgNodeFailed`
  failure line, so the operator still sees it. The original node failure is never
  masked (`Status` stays `OutcomeFail`). **Mid-routing** call sites
  (strict-failure pre-decision, retry-exhausted with a `fallback_retry_target`)
  keep the warning-only behavior so the routing outcome is never changed. No
  behavior change when devices and the artifact repo are healthy. Review fixes
  (#428): the repo-unavailable diagnostic is now emitted by the caller, not
  inside `commitWIPBeforeRouting`, so a terminal halt logs the hard
  `EventWorkPreserveFailed` ONCE rather than alongside a redundant
  `EventWarning` (the mid-routing path emits the single discarded warning at its
  own site); and the device-probe remediation hint no longer presents the
  Linux-specific `mknod ... c 1 3` device numbers as if they were portable.
  Follow-up review fixes (#428): the strict-failure mid-routing fallback site
  (`strictFailureFallback`) now actually emits that discarded-preserve
  `EventWarning` — it was previously dropped silently, leaving only the
  retry-exhausted fallback branch warning; and `checkRootedHere` now includes
  git's combined output in the `rev-parse --show-toplevel` error so a
  repo-unavailable diagnostic stays actionable (e.g. surfaces `safe.directory`
  or corrupt-object causes) instead of reporting a bare exit status.

- **Sleep-aware budgets (#422, part A).** Opt-in `BudgetLimits.SleepAware` (CLI
  `--sleep-aware-budget`) excludes OS-suspend spans — e.g. a suspended laptop —
  from `max_wall_time` and `stall_timeout` accounting, so a machine that sleeps
  mid-run no longer spuriously trips `OutcomeBudgetExceeded` on resume. The
  exclusion is driven by the monotonic clock (Linux `CLOCK_MONOTONIC`, which is
  frozen during OS suspend but advances during genuine work) — there is **no**
  wall-delta threshold, so genuine long-running nodes are still budgeted: a 70m
  node correctly trips a 1h `max_wall_time`, and a 90m no-progress hang correctly
  trips a 30m `stall_timeout`. `BudgetGuard` now takes a clock exposing both a
  wall reading and a monotonic elapsed reading. New `BudgetGuard.Pause()` /
  `Resume()` subtract an explicit awake-idle window (e.g. a human gate) from
  sleep-aware accounting; engine wiring around blocking gate waits is a
  follow-up. Default behavior is byte-identical when the flag is absent: the
  wall-clock path is used and suspend time is still counted (strict semantics
  preserved). Review fixes (#422): the sleep-aware monotonic baseline now
  anchors at TRUE run start — the engine calls `BudgetGuard.AnchorRunStart()`
  before the first node executes, not guard construction and not the first
  `Check` — so pre-run awake idle is excluded from `max_wall_time` and the
  initial `stall_timeout` while the FIRST node's runtime is still counted
  (`Check` runs only at node boundaries, so anchoring on it would silently drop
  the entire first node); `Pause()` is idempotent (a double `Pause` records the
  window once); and an in-flight pause (Pause without Resume) is now subtracted
  from both wall and stall accounting, so neither trips mid-pause. `anchorMono`
  no longer initializes the stall progress baseline (`monoProgress`): that
  baseline is derived solely in `sleepAwareStall`, which clamps the last-progress
  mark up to the run-start anchor — covering "no progress yet", pre-run progress,
  and genuine post-anchor progress without the risk of overwriting a real
  progress mark with the (later) anchor time and undercounting stall (#426
  review).

### Fixed

- **`examples/human_gate_test_suite.dip` now grades A/100 under `dippin` v0.43
  doctor (#335).** Removed the unused `weight:` edge attributes (DIP151) and
  marked the routing key on each labeled human-gate edge with `choice:` (DIP150),
  leaving `label:` for display — no change to the suite's semantic purpose of
  exercising every human-gate mode.
- **Silent error swallowing in the Gemini translator, TUI review, and CLI env
  loading (#397).** The Google adapter now propagates tool-call argument
  (un)marshal errors (`translateToolCallPart`, `extractCandidateContent`, and the
  streaming `processGeminiPart` which emits an `EventError`) instead of dropping a
  malformed blob; `writeTempPlan` returns write/close errors; and `tracker version`
  / `tracker doctor` surface `loadEnvFiles` errors the same way `tracker run` does.

### Removed

- **Remove dead code and unwired middleware abstractions (#394).**
  Deleted `llm/transform.go` and `llm/activity_tracker.go` (and their test
  files). Removed exported symbols with no production callers: `GetLatestModel`,
  `matchesCapability`, `MiddlewareFunc`, `WithTraceObserver` (ClientOption),
  `FormatCoalescedLine`, `FormatModelHeader`, `Trace.Summary`, `render.Prompt`,
  and the `MsgGateAutopilot.Reasoning` and `NodeID` fields. Also removed
  unexported dead code: `retryAfterHint`, `wrapText`,
  `(*NodeList).renderNodeLine`, `DecisionString`, and the `flashDecision`
  reasoning parameter. `agent.WithSteering` was retained (review): it is the
  sole assigner of the live `drainSteering` consumer, so removing it would
  orphan the mid-session steering feature. Deletion-only — no behavior changes.

### Notes

- `sleep_aware_budget` is read from `graph.Attrs` by `ResolveBudgetLimits` for
  parity with the other budget keys, but dippin-lang v0.43.0 has no `defaults:`
  field or pass-through that delivers a bare `sleep_aware_budget` attribute to
  the graph (verified: `dippin doctor` rejects it as an unknown defaults field).
  The opt-in surface for operators is therefore the `--sleep-aware-budget` CLI
  flag / `Config.Budget.SleepAware`, not a `.dip` attribute, until a future
  dippin-lang release exposes a generic workflow-attr pass-through.
- **#422 part B (AC3) is a tracked follow-up, not in this release.** Sub-node
  turn checkpointing — letting a long-running agent node resume mid-node from
  its last turn boundary with conversation/episode state intact — requires
  net-new serialization of `agent.Session` in-memory state (`messages`,
  `episodeLog`, turn counter), provider message round-trip fidelity tests, a
  working-tree SHA capture/restore, a `pipeline/checkpoint.go` schema extension,
  and an engine + `CodergenHandler` resume path. That is ~300–700 LOC across 4+
  files with medium-high state-corruption risk, so it is deferred per the
  scope decision. See "#422 follow-up" in the PR description.

## [0.40.2] - 2026-06-24

### Fixed

- **Human gates now display their `prompt:` body, not just the `label:`.** The
  `wait.human` handler built the gate prompt from `node.Label` alone and silently
  dropped `node.Attrs["prompt"]` for freeform/choice/yes_no modes. Every human
  gate that authored a multi-line `prompt:` — including v0.40.1's
  `EscalateMilestone` "Verify currently" block (#407) and the new `ApprovePlan`
  plan review — was therefore showing only its one-line label at runtime, and any
  `${ctx.tool_stdout}` / `${ctx.*}` interpolation the gate relied on to surface
  live state never rendered. `resolveHumanPrompt` now appends the expanded prompt
  body to the label; label-only gates are unchanged. (Surfaced by automated
  review of the #414 super-PR; the prior #407 test only asserted the attribute's
  content, never that it was displayed.)

### Changed

- **`build_product` plan-approval gate now shows the actual plan.** The
  `ApprovePlan` human gate previously displayed only its one-line label, so an
  operator had no plan to review and could only rubber-stamp `approve`. A new
  `ShowPlan` tool node cats `.ai/decisions/milestones.md` (the milestone plan)
  and `.ai/decisions/requirement-coverage.md` (the spec-coverage table, with the
  `COVERAGE_GAPS` count) into `ctx.tool_stdout` (with a 1MB `output_limit` so a
  large plan isn't clipped), and `ApprovePlan` interpolates it under a
  `## Plan under review` heading — rendering the full plan in the fullscreen
  review modal (same pattern as the #407 `EscalateMilestone` gate, which this
  release also makes actually display). `Decompose` success now routes
  `-> ShowPlan -> ApprovePlan`; the approve/adjust/reject routes are unchanged.

## [0.40.1] - 2026-06-24

### Fixed

- **`build_product` dogfood hardening — green-tree durability, artifact hygiene,
  and spec-contract grading** (case study: run `634a2527ff56`; closes #405, #406,
  #407, #408, #409). One super-PR fixing a cascade where a finished, green build
  was discarded:
  - **#406 — turn-limit green fix abandoned uncommitted.** The `commit-if-green`
    breach guard (#303/#297) was never reached on the `Implement`/`FixMilestone`
    fix loop because no `verify_command` was wired, so a breach with a passing
    tree classified as `operator_decision` instead of `verified_green`. Fixed by
    wiring a single shared green gate: `Setup` writes `.ai/build/verify.sh`,
    `TestMilestone` delegates to it, and `Implement`/`FixMilestone` set
    `params: verify_command: sh .ai/build/verify.sh`. A
    `FixMilestone -> CommitIfDirty when ctx.turn_breach_class = verified_green`
    edge (`restart: true`) now commits the green tree before escalating.
  - **#405 — build artifacts swept into checkpoint commits.** `Setup` now seeds
    `.gitignore` with toolchain build outputs (not just `.ai/`), and
    `CommitIfDirty` detects untracked executable binaries (git-native
    `git diff --no-index --numstat` binary check) and gitignores them instead of
    committing, so a compiled binary like `goblin` no longer FAILs Verify as
    out-of-scope work.
  - **#407 — escalation discarded green trees silently.** `EscalateMilestone` now
    surfaces the live verify result (`${ctx.tool_stdout}`), defaults to "mark
    done" (preserving finished work on the unattended path), and reframes
    `abandon` as a destructive last resort.
  - **#408 — behaviorally-correct code FAILed over prose identifiers.**
    `VerifyMilestone` gains an ADR-aware three-tier severity system (FAIL / WARN /
    PASS). A prose-named identifier that differs from the spec wording but whose
    behavioral tests are green and which is documented in a `.ai/decisions/` ADR
    now WARNs instead of hard-FAILing. WARN is reserved for the spec-literal case;
    scope, unmet-behavior, and test-contract violations remain categorical FAILs.
  - **#409 — tests that pass but don't verify the contract.** `Implement` now
    self-applies the same `TEST-VERIFIES-CONTRACT` rubric `VerifyMilestone` grades
    against, including a test-shape rule: a "built binary" smoke test must spawn
    the built binary, not call an unexported function in-process.
  - **PR #411 review hardening** (automated multi-bot review of the super-PR).
    - `verify.sh` now collapses every non-zero language-test-runner exit to `1`,
      reserving exit `2` strictly for the "`make` present but not installed"
      escalation; a test runner that legitimately exits `2` (e.g. a pytest
      collection error) no longer masquerades as the env-missing escalate.
    - `CommitIfDirty` writes the runtime binary-artifact ignore to the local,
      untracked `.git/info/exclude` instead of the tracked `.gitignore`, so the
      skip itself is no longer an out-of-scope tree change `VerifyMilestone` FAILs.
    - The `FixMilestone` green-breach commit edge is now guarded by a
      `when ctx.outcome = fail -> TestMilestone` short-circuit declared ahead of
      it, so a stale (sticky) `verified_green` class from an earlier milestone can
      no longer route a normal fail down the commit path and checkpoint a
      non-green tree.

## [0.40.0] - 2026-06-22

### Added

- **`override:` edge attribute now wired end-to-end** (dippin-lang v0.40.0, closes #271 input
  gap). Setting `override: true` on an edge in a `.dip` file now flows through the dippin adapter
  into `pipeline.Edge.Override`, which the engine uses to produce `OutcomeValidationOverridden`
  on success. Previously the field existed in the runtime but had no `.dip` input path.

- **`last_response_truncate:` agent attribute now enforced** (dippin-lang v0.40.0, issue #56
  chain-attack mitigation). An agent node with `last_response_truncate: 500` caps the Unicode
  character count of the prior node's response injected into its prompt. Applies to both agent
  nodes and per-branch overrides in parallel nodes. The stored context value is unchanged — only
  the injected excerpt is capped.

- **`choice:` edge attribute now wired for human-gate routing** (dippin-lang v0.42.0, DIP150).
  Setting `choice: approve` on an edge declares a stable machine-readable routing key separate
  from the human-readable `label:`. The TUI always displays `label:`; `choice:` becomes the
  value stored in `ctx.preferred_label` and matched by the edge selector in both choice mode
  and freeform mode.

- **`stall_timeout` graph-level default now enforced at runtime** (issue #310).
  When no pipeline node completes within the declared wall-clock window, the run
  aborts through the same `OutcomeBudgetExceeded` / `on_failure` cascade as other
  budget breaches. Set via the `.dip` `defaults:` block (`stall_timeout: 5m`);
  the value flows through the dippin adapter into `graph.Attrs["stall_timeout"]`,
  is picked up by `ResolveBudgetLimits`, and enforced by `BudgetGuard` using a
  per-node progress clock reset by `NotifyProgress()` on each node completion.
  Closes #310 (the three graph-level budget ceilings were already wired in prior
  work; `stall_timeout` was the remaining piece).

- **`commit_only` node attribute for codergen agent nodes** (issue #349). Setting
  `params: commit_only: true` on an agent node causes the codergen handler to
  prepend a hardcoded scope-restriction block to the session's system prompt,
  preventing the agent from authoring new implementation even when failure context
  (spec violations, missing milestones) is present in the conversation window.
  The block requires `STATUS: fail` on a standalone line (no trailing text, so
  `parseStatusLine` accepts it), then the explanation on subsequent lines. Enforced
  for all three backends: native (via `SessionConfig.SystemPrompt`), `claude-code`
  (`AgentRunConfig.SystemPrompt` passed as `--system-prompt`), and ACP
  (`buildACPPromptBlocks` prepends it as a text block).

- **Per-node cost ceiling and no-progress detector for the engine** (issue #304).
  Two new guards complement the existing `max_turns` backstop. A node with
  `max_cost_usd: "0.50"` halts when its cumulative session cost exceeds that
  threshold, independent of turn count, and routes `OutcomeRetry` so the
  existing retry/escalation path handles it. A node with `no_progress_turns: 5`
  halts after five consecutive turns without any tool calls and routes
  `OutcomeRetry` — catching agents stuck generating text without taking action.
  Both limits support graph-level defaults (set as graph attrs) that individual
  nodes can override per-node. The signals are exposed as `NodeCostExceeded` and
  `NoProgressDetected` on `agent.SessionResult` and emitted as
  `EventNodeCostLimitExceeded` / `EventNodeNoProgressDetected` pipeline events.
  With these guards in place, `max_turns` serves as a coarse backstop that
  should rarely bind during normal runs.

### Changed

- **`build_product.dip` FinalCommit is now mechanically commit-only** (issue #349).
  Building on the existing `commit_only` prompt/engine guard, the FinalCommit node
  now also declares `writable_paths: .git/**, .ai/**`, wiring the native fs-jail
  (#272) so its file-mutation tools — Bash + descendants AND in-process
  Write/Edit/ApplyPatch — can only write under `.git/` and `.ai/`. `git add`/`git
  commit` still work, but the node physically cannot author product source even
  when upstream failure context primes it to "just fix it" (the case-study failure
  where FinalCommit wrote an entire unreviewed milestone that shipped through zero
  quality gates). This is the primary, mechanical defense; the `commit_only`
  prompt/system-prompt guard remains the backstop. Linux native backend only —
  see #272 platform/backend caveats.
- **dippin-lang upgraded to v0.43.0** (from v0.39.0). New IR fields wired in
  subsequent commits: `Edge.Override` (v0.40.0, closes #271 input gap),
  `AgentConfig.LastResponseTruncate` + `BranchConfig.LastResponseTruncate`
  (v0.40.0, issue #56 chain-attack mitigation), and `Edge.Choice` (v0.42.0,
  DIP150 explicit human-gate routing key). The v0.43.0 bump also adapts two
  internal load paths to the dippin API cleanup that removed `validator.Result.Errors()`
  (now counts `SeverityError` diagnostics directly) and `dipx.Bundle.Lookup`
  (replaced by `Bundle.Workflow(ctx, refPath, relativeTo)`); v0.43.0 additionally
  carries dippin validator explain-text fixes (DIP109/113/114/116). The v0.43.0
  `else ->` section-level funnel default is not yet wired in the adapter
  (tracked as a follow-up).
- **build-context.md now refreshed with active source files at each MarkMilestoneDone** (issue #351, item 3). The Setup node seeds the architecture map once; `MarkMilestoneDone` now appends an updated "Active source files" entry listing the milestone's changed files so agents reading the orientation file see which files are being actively worked, not just the initial entry-point list from project start. Tracker/build-metadata paths remain filtered (#351 items 1+2).

### Fixed

- **Git subprocesses no longer inherit leaked `GIT_DIR`/`GIT_INDEX_FILE`**
  (issue #399). When tracker runs from inside a git hook (or any context that
  exports git-internal repo pointers), git honors an inherited
  `GIT_DIR`/`GIT_INDEX_FILE` over a command's `-C <dir>`/working dir, so those
  vars would redirect the artifact-repo `git init`/`add`/`commit` — and
  `ExportBundle`'s `git -C runDir bundle create` — at the OUTER repository
  instead of the isolated run-dir, corrupting/truncating the wrong index or
  bundling the wrong repo. `gitSafeEnv` (and thus `gitProbeEnv`) now strips
  `GIT_DIR`, `GIT_INDEX_FILE`, `GIT_WORK_TREE`, `GIT_OBJECT_DIRECTORY`, and
  `GIT_COMMON_DIR`, and `ExportBundle` does the same. The redirect-pointer strip
  is unconditional — applied even under `TRACKER_PASS_ENV=1`, which only gates
  credential pass-through, never permission to re-anchor git at the outer repo;
  key comparison is case-normalized so a mixed-case pointer can't slip past.
  Git-using tests were hardened to set the same clean env, and the pre-commit
  hook runs its `go test` gates with the pointers stripped.
- **`build_product` milestone test-gate scope and `accept` verification bypass**
  (issue #392). Two structural defects in `examples/build_product.dip` are fixed:
  (T1) `TestMilestone` ran a whole-tree `go test ./...` while the fix loop
  (`Implement`/`FixMilestone`) is milestone-scoped by construction, so a failure
  in a package the milestone never touched (e.g. a later milestone's pre-seeded
  code) was un-fixable on every retry — the fix budget burned on zero-progress
  "fixes" and the run escalated. The Go test invocation is now scoped to the
  packages this milestone actually changed (derived from the diff against
  `.ai/build/milestone-start-sha`, the same boundary `MarkMilestoneDone` uses);
  the whole-tree suite still runs at `FinalBuild` before anything ships, so
  cross-milestone regressions are still caught — just not inside a loop that
  can't act on them. `go build ./...` stays whole-tree. (T2) The `accept`
  escalation option routed `EscalateMilestone -> Cleanup -> FinalCommit -> Done`,
  bypassing the entire cross-review + `FinalBuild` (whole-tree test) +
  `FinalSpecCheck` subgraph — a run could exit `Done` over a red suite with no
  compliance report. `accept` now routes through `CheckMilestoneOutputs` (the
  same entry the normal all-done path uses, `restart: true` to avoid a DIP005
  cycle), so accepting still earns the structural gate, three-way cross-review,
  final build/test, and spec-compliance check before `Cleanup`. The option's
  prompt text is relabeled to state that verification is NOT skipped. No engine
  changes.
- **Remaining example workflows now hold A grades under `dippin doctor`**
  (issue #335, scope 3). Four example `.dip` files that shipped with B or F
  grades (`megaplan`, `megaplan_quality`, `ralph-loop`, `semport`) have been
  structurally hardened: graph-level `on_failure: Exit` catch-alls added to
  each workflow's `defaults` block. `megaplan`, `megaplan_quality`, and
  `ralph-loop` also received `max_restarts` defaults; `megaplan_quality` and
  `ralph-loop` each had `max_retries` in defaults but no `max_restarts`,
  triggering DIP134 (restart-budget vs per-node retry confusion), so
  `max_restarts` was added alongside the existing `max_retries`.
  All four now reach A/100. No engine changes.

- **`build_product` FinalCommit commit scope** (issue #349). The `FinalCommit`
  agent node now carries `commit_only: true` (engine-level scope guard) to prevent
  it from authoring new implementation when failure context is present in the
  conversation window. The prompt already contained explicit "do NOT implement"
  language; the engine-level guard makes that restriction structurally enforced
  rather than advisory-only. The case-study run `b68b532619c3` demonstrated the
  failure mode: FinalCommit received a failure report and wrote an entire missing
  milestone (new files, wrong model, signal-exit race, failing lint), bypassing
  all quality gates.

- **Non-embedded example workflows now hold A grades under `dippin doctor`**
  (issue #335, scope 2). Nine example `.dip` files that shipped with D or F
  grades (`consensus_task`, `consensus_task_parity`, `sprint_exec`,
  `human_gate_showcase`, `parallel-ralph-dev`, `semport_thematic`,
  `fix-tracker-visibility`, `human_gate_test_suite`, `reasoning_effort_demo`)
  have been structurally hardened: graph-level `on_failure` catch-alls,
  `max_restarts` defaults, corrected subgraph `ref:` paths, and removal of
  `label:` edges on interview-mode nodes (DIP129). All now reach A/95–A/100.
  Core embedded pipelines (`ask_and_execute`, `build_product`,
  `build_product_with_superspec`, `deep_review`) hold their existing grades
  with no regressions.

- **`${ctx.tool_stdout}` and `${ctx.tool_stderr}` in agent prompts now render as fenced blocks** (issue #352, item 3). Previously, interpolating these context keys mid-sentence pasted raw tool output inline, garbling the instruction text. The variable expansion layer now wraps `tool_stdout`/`tool_stderr` values in a ` ```text ` fenced block under their own heading, so the output is clearly delimited regardless of which workflow uses them. Per-node scoped references (`${ctx.node.RunTests.tool_stdout}`) are also handled.

## [0.39.1] - 2026-06-12

### Fixed

- **build_product no longer leaks tracker's own issue/PR numbers into
  agent-visible text** (issue #316). The embedded built-in carried 37
  in-prompt references (`(issue #233 Gap 3)`, `STOP WHEN GREEN AND
  COMMITTED (issue #297)`, …) plus 27 in tool echo strings that reach
  agent prompts via captured tool stdout — meaningless-to-distracting
  citations for an agent building an unrelated product. Prompt text now
  states each rule on its own terms ("Pre-#233 this verifier…" → "An
  earlier version of this verifier…"); dev-facing `#`-comments keep
  their references. Doctor holds A/90.

- **Embedded deep_review built-in no longer grades F/35 under dippin doctor**
  (issue #335, scope 1). The workflow ships inside the binary
  (`tracker deep_review`), so an F-graded graph was a user's first
  contact with built-ins. Structural fixes, now A/100: a graph-level
  `on_failure: EscalateToHuman` catch-all plus a freeform escalation gate
  (11 agent nodes had no failure route — DIP144); the `SaveGoal` tool node
  is gone (its `${ctx.human_response}` interpolation is dippin's DIP124
  anti-pattern, plus no timeout — DIP111/DIP125): `.ai/review/goal.txt` is
  no longer written at all — every stage that read it now interpolates the
  per-node scoped context key `${ctx.node.DescribeGoal.human_response}`
  directly, so the goal reaches each prompt verbatim with no LLM or file
  intermediary that could drop or rewrite it; `AnalyzeParallel` declares
  `fan_in_policy: all` with a fail
  edge to the gate, so a single failed analyzer can't be masked while
  `SynthesizeFindings` silently synthesizes from two reports (#313 class);
  `ApplyFormat` failure routes to the gate instead of unconditionally to
  Done. The D/F long tail of non-embedded examples is #335 scopes 2–3.

- **Inert per-branch `fallback_target` is now refused at parallel dispatch**
  (issue #313, defect 2). A `fallback_target` declared on a parallel
  branch-target node never did anything at runtime — `runBranch` calls
  `registry.Execute` directly, bypassing the engine's strict-failure path
  (`checkStrictFailure`/`findFallbackTarget`) — so the failure route it
  promised was silently absent. The parallel handler now fails fast before
  dispatching any branch (covering the target node's own attr and every
  `branch.N.*` override group — including groups shadowed by the
  last-branch-wins duplicate-target collapse), with an error pointing at the
  supported pattern: route branch failure at the aggregating node via
  `fan_in_policy` (#344) plus a conditional fail edge. Graph-level
  `defaults: on_failure` is unaffected. No shipped example declared the
  inert attr (PR #312 already removed them from build_product).

- **build_product_with_superspec: a failed cross-reviewer can no longer be
  silently masked** (issue #313). `ReviewParallel` had no `fan_in_policy`
  and no fail edge, so the default success-if-any aggregation let a failed
  `ReviewArchitect`/`ReviewQA`/`ReviewProduct` branch vanish — the same gap
  PR #344 closed for build_product. It now declares `fan_in_policy: all`
  with a `when ctx.outcome = fail` edge to `EscalateToHuman`. Doctor holds
  A/100.

- **build_product: domain-neutral FixMilestone example** (issue #355). The
  "If a test expects story events to NOT merge" clause was leftover domain
  language from whatever product the template was first written against,
  shipping verbatim into FixMilestone's instructions on unrelated builds.
  Now reads "two records" — same root-cause-over-symptom point, no foreign
  domain anchor. Swept the rest of the file; no other "story" leftovers.

- **Per-branch `tool_access:` / `writable_paths:` overrides are no longer
  silently dropped** (issue #368). Same silent-drop class as #366:
  `extractParallelAttrs` serialized per-branch Model/Provider/Fidelity from
  block-form `parallel` branches but never read `BranchConfig.ToolAccess` or
  `BranchConfig.WritablePaths`, so the per-branch security overrides the IR
  carries and lints never reached the runtime. The adapter now writes
  `branch.N.tool_access` / `branch.N.writable_paths` using the same
  encodings as the agent-level attrs (whitespace-only tool_access stays
  unset; writable_paths comma-joined), and only when non-empty — empty
  inherits the target agent's own value, never resetting to the full tool
  catalog or unbounded writes. The parallel handler's generic branch-attr
  clone applies them, so branch values get the existing fail-closed
  treatment for free: tool_access canonicalization (#258/#366) and the
  #272 writable_paths refuse-to-start matrix (pinned by a test that a
  branch writable_paths override on a claude-code-backend target refuses
  rather than starting unjailed).

- **activity.jsonl no longer logs every llm event twice** (issue #354). The
  same LLM stream was written by two independent observers — the client-level
  trace observer (short kinds: `request_start`, `text`, `finish`,
  `provider_raw`, under source `llm`) and the agent session's re-emission
  (`llm_request_start`, `llm_text`, …, under source `agent`) — doubling
  ~92% of a 32MB / 207k-line case-study log. Trace events from requests
  carrying request-level observers (i.e. agent sessions) are now stamped
  `SessionOwned` and skipped by the client-level activity-log writer, so
  session calls log once via the `llm_*` agent family while non-session
  calls (e.g. the autopilot interviewer, which has no agent path) keep
  logging via the trace path. Additionally, raw provider streaming chunks
  (`provider_raw` / `llm_provider_raw` — per-token debugging payload that
  dominated the census) are only captured in activity.jsonl under
  `--verbose`. Diagnose continues to parse pre-existing doubled logs
  unchanged (pinned by fixture test).

## [0.39.0] - 2026-06-12

### Added

- **build_product: structural existence gate before the review fan-out**
  (issue #350). In case-study run b68b532619c3 the final milestone shipped
  empty (`cmd/goblin/` never created) and TestMilestone's `go test ./...`
  sentinel is blind to absent packages, so the pipeline spent ~$10 and 32
  minutes of review fan-out rediscovering a missing directory. A new
  sub-second `CheckMilestoneOutputs` tool node now reconciles the outputs
  Decompose declared (per-milestone `**Files**:` lines in milestones.md)
  against the disk before any reviewer token is spent, on BOTH fan-out
  entries (the all-done path and the capped re-review restart loop). It
  fails on missing declared output directories or a broken `go build ./...`
  (Go stacks; other stacks get existence checks only), routing to the
  operator-recoverable EscalateMilestone gate; missing files alone are
  warnings, not failures — Decompose Files lists legitimately include files
  to delete. Parsing follows the LLM-written-file rules: flexible header
  regex, blank stripping, loud empty/garbled guards, tokens used only in
  quoted existence tests. The superspec variant has its own per-phase
  verification gates and a different declared-outputs shape; it is
  deliberately not changed here. VerifyMilestone and FinalSpecCheck also
  now receive interpolated tool stdout as a delimited fenced block under
  its own heading instead of mid-sentence (#352 item 3, .dip-side).

- **Runtime-facts block injected into every codergen prompt** (issue #347).
  Every agent prompt is now prefixed with a machine-written `# Runtime`
  section stating the absolute working directory ("all commands already run
  here; never cd elsewhere. A failed cd is a hard error, never evidence of
  completion"), the current date (YYYY-MM-DD, host clock), and the run/node
  identity. In case-study run b68b532619c3 the absence of these facts let an
  agent `cd` to a hallucinated path, read the resulting clean tree as "the
  milestone is already complete," and ship an empty milestone — and stamped
  three of three dated decision-log artifacts with wrong dates. The block
  reflects the per-node `working_dir` override when set, covers all three
  backends (native / claude-code / acp) uniformly, and applies to codergen
  nodes only — tool and human nodes are unchanged. There is no opt-out
  attribute. Mirrors #323, which exposed the same identity to tool
  subprocess environments.

### Fixed

- **Context injection no longer pastes full prior transcripts or replays a
  stale Human Response forever** (issue #352, items 1–2). In case-study run
  b68b532619c3, every full-fidelity prompt carried the entire previous node
  output (the ~9KB Milestone-7 verification report rode along into the
  Milestone-8 Implement prompt and mis-anchored all three reviewers into
  reviewing the wrong scope), and the single ApprovePlan "approve" was
  re-injected verbatim into every subsequent prompt for the rest of the run.
  Two changes: (1) the injected "Previous Node Output" section is now capped
  (default 4096 bytes, head+tail truncation with an explicit elision marker;
  per-node `injection_cap` attr overrides — negative disables, malformed
  fails the node loudly). The cap applies at prompt-injection time only:
  stored context, `node.<id>.last_response` scoping, and checkpoints keep
  the full value. (2) `human_response` is now one-shot: the engine clears
  the bare key after the first prompt-consuming node (codergen or parallel)
  completes, the clear persists across checkpoint resume, and the gate's
  scoped `node.<gateID>.human_response` copy retains the value for explicit
  reference. Item 3 (fenced rendering of interpolated tool stdout) is
  tracked in the .dip workflows separately; #352 stays open for it.

- **FinalCommit is now explicitly commit-only in both build_product
  workflows** (issue #349, items 1–2). In case-study run b68b532619c3,
  FinalCommit's "ensure all changes are committed" prompt plus a failure
  report in context led the agent to author an entire missing milestone
  (~700 lines across 8 files) inside the commit node — shipping through
  zero quality gates; an independent audit traced essentially all shipped
  defects to that one ungated write path. Both `build_product.dip` and
  `build_product_with_superspec.dip` now give FinalCommit the
  #346-hardened early-`STATUS:fail` contract (`auto_status: true`,
  last-line-wins, fails closed on truncation) and a commit-only scope
  guard: stage and commit existing work and report the hash; if
  completing the task would require ANY new implementation, do not write
  it — fail with the reason so the pipeline escalates
  (`fallback_target: EscalateReview` / `EscalateToHuman`; the superspec
  variant gains the explicit `fallback_target`). No `goal_gate` was
  added: a failing commit gate re-entering itself (#360/#361
  `gate_recheck_pending`) cannot produce the missing implementation —
  escalation is the correct route. Items 3 (stale "Previous Node Output"
  injection) and 4 (accept ⇒ override semantics) are tracked separately
  as #352 and #348/#271.

- **CommitIfDirty no longer commits `.tracker/` run metadata into the
  product repo** (issue #351, items 1–2). In case-study run b68b532619c3,
  CommitIfDirty's `git add -A` swept `.tracker/runs/<id>/` internals
  (prompt.md/response.md/checkpoint.json) into checkpoint commits —
  polluting the product's history and dominating the #298 build-context
  `Files:` lines with tracker noise, which effectively disabled the
  per-node orientation file. `build_product.dip`'s Setup now adds
  `.tracker/` to the local `.git/info/exclude` (the same idempotent
  treatment the turn-override dir already gets) and untracks any
  `.tracker/` files a pre-fix run already committed (ignore rules only
  affect untracked paths), and MarkMilestoneDone filters `^\.tracker/`
  and `^\.ai/build/` out of the `Files:` list as
  belt-and-braces — saying "(only tracker/build metadata changed)"
  explicitly when the filter empties the list, and gating the Summary
  line on the unfiltered count so HEAD-moved detection is unchanged.
  `build_product_with_superspec.dip` has no `git add -A` tool node
  (its FinalCommit is the #349-guarded agent), so it needs no change.
  Item 3 (refreshing the architecture section at MarkMilestoneDone) is
  not included.

- **Top-level `tool_access:` on agent nodes is no longer silently dropped**
  (issue #366). The dippin parser populates the typed IR field
  `AgentConfig.ToolAccess`, but the adapter only read the `params:` form, so
  the documented top-level spelling — the one DIP139 steers authors toward —
  ran agents with full tool access. `extractAgentAttrs` now copies the typed
  field (same shape as `backend` / `working_dir`), and it takes precedence
  over a conflicting `params: tool_access`. Downstream enforcement
  (`IsToolAccessRestricted` fail-closes on any non-empty value) was already
  correct; only the adapter wire was missing.

## [0.38.1] - 2026-06-11

### Fixed

- **Goal-gate retry now re-executes the gate instead of replaying the
  escalation tail** (issue #348, defect 1). When a goal-gate retry redirected
  to the gate's fallback/escalation path and that path reached the exit
  without flowing back through the gate, the redirect's `clearDownstream`
  removed the gate from the checkpoint's completed set — and since the
  exit-time goal-gate check only scanned completed nodes, the gate vanished
  from the check and the run completed **plain success with the gate still
  at `outcome: fail`** (case-study run b68b532619c3: FinalSpecCheck never
  re-ran after FinalCommit's remediation). The engine now records a
  persisted `gate_recheck_pending` marker when a goal-gate redirect fires,
  cleared only when the gate node actually re-executes (on any execution,
  even one reporting an empty status — uncharged re-entries must never
  loop). Pending gates stay
  visible to the exit check even when cleared from the completed set, and
  a still-pending gate re-enters **at the gate itself** so it re-evaluates
  the current (possibly remediated) tree. The re-entry completes the
  redirect's retry cycle without a fresh budget charge (so it fires even
  with `max_retries: 1`); new redirects still charge `retry_counts`, the
  one-shot fallback guard is unchanged, the marker is persisted in
  checkpoint.json for deterministic resume, and retry targets whose path
  flows back through the gate behave exactly as before. Defect 2 of #348 (human "accept" at an escalation
  should mark the gate overridden) remains open, blocked on #271 /
  dippin-lang#124.
- **auto_status no longer fails open on goal gates, and heading-mangled
  STATUS lines parse** (issue #346). Two defects from the same case-study
  run: (1) `parseStatusLine` now strips leading markdown heading markers
  (`#`+space, any count) the same way it strips emphasis (#233 Gap 5.1), so
  `## STATUS:fail` and `### **STATUS: fail**` register instead of being
  silently missed; (2) when an `auto_status` node completes normally with
  NO parseable STATUS line, nodes marked `goal_gate: true` now resolve to
  `fail` (fail-closed — an unparseable verdict on a gate is an anomaly, not
  a pass) instead of the legacy success default. Plain `auto_status` nodes
  keep the success default for back-compat. Either way the anomaly is
  observable: the handler reports it via `Outcome.MissingStatus`, the
  engine emits a new `auto_status_missing` audit event to activity.jsonl,
  and `tracker diagnose` surfaces a per-node suggestion distinguishing the
  fail-closed flip from the silent default. Last-line-wins and
  code-fence-skipping semantics are unchanged.

## [0.38.0] - 2026-06-11

### Added

- **Configurable parallel fan-in aggregation policy** (issue #313, defect 1).
  Parallel and fan-in nodes accept a `params:` block (dippin-lang v0.39.0)
  with `fan_in_policy: any | all | quorum` (plus `quorum: <n>`). The default
  stays `any` (success-if-any, back-compat); `all` requires every branch to
  succeed; `quorum` requires at least `<n>` successful branches. Both
  aggregation code paths honor the policy — `ParallelHandler`'s
  `aggregateStatus` and `FanInHandler` — so the policy can be declared on
  either node. Unknown policies and `quorum` without a positive `n` are
  hard configuration errors (on a parallel node they fail before any branch
  is dispatched; on a fan_in node, when it executes). A policy-caused
  failure names the policy and the failed branch IDs in the
  `EventParallelCompleted` message, and both handlers record the same
  detail under the `fan_in.policy_detail` context key for the audit trail
  (the parallel handler writes it too, since a policy failure can skip the
  fan-in node). A policy-failed
  parallel node routes through normal `ctx.outcome = fail` edges — no new
  engine special case — and suppresses its join-node suggestion so edge
  selection cannot fall through to the fan-in and mask the failure (the
  default `any` policy keeps suggesting the join on all-fail, as before).
  `examples/build_product.dip` opts `ReviewParallel` into
  `fan_in_policy: all`, so a single failed reviewer (the canonical
  masked-adversarial-review bug) now routes to `EscalateReview` instead of
  silently proceeding with a partial review set; the `CheckReviewsComplete`
  guard from PR #326 stays as defense in depth. dippin-lang dependency
  bumped to v0.39.0.

### Fixed

- **Fresh-eyes review fixes across stream-error surfacing, pipeline core, CLI,
  handlers, TUI, and examples** (full-project subagent review, each finding
  individually verified; plan at
  `docs/superpowers/plans/2026-06-10-fresh-eyes-review-fixes.md`).
  - LLM stream errors no longer silently swallowed: the Anthropic SSE adapter
    handles mid-stream `error` events (`overloaded_error`, `rate_limit_error`);
    the Gemini adapter parses `{"error":...}` chunks (previously unmarshaled
    into an empty struct and vanished); the OpenAI adapter emits an error even
    when the SSE error payload is unparseable; the openai-compat adapter fires
    on error chunks carrying only `code`/`type` without `message`; interleaved
    tool-call starts (Start(0), Start(1), End(0)) no longer drop the first
    call's arguments.
  - Pipeline core: `ExpandGraphVariables` replaces longest names first so
    `$target` can no longer clobber `$target_name` (map-iteration-order flake);
    `InjectParamsIntoGraph` clones keep `DippinValidated` and build adjacency
    via `AddEdge` (edge-index lookups on param-injected graphs were empty);
    retry-exhaustion fallback routing now runs the same cost-emit + budget
    check as the in-budget retry path.
  - CLI/library: the library API treats `.dipx` as an explicit path in bare-name
    resolution (the CLI already did); `tracker update` uses unique
    `os.CreateTemp` names for both the write-permission probe and the staged
    binary (fixed names could truncate real files or race concurrent updates);
    the post-run update hint no longer delays error output after a failed run;
    doctor provider probes use the strict gateway resolver so doctor reports
    the same `ErrGatewayRouteRefused` a run would hard-fail on.
  - Handlers/agent/TUI: ACP `initSession` failures reap the killed subprocess
    (zombie + leaked pipe fds); webhook gate `Cancel()` aborts the in-flight
    POST instead of letting it run to the client timeout; choice-mode human
    gates error cleanly instead of panicking when constructed without a graph;
    the empty-API-response session error reports the true count of consecutive
    empties (N+1, matching observed responses); agent-log search highlighting
    no longer panics or garbles output when lowercasing changes a rune's UTF-8
    byte width (e.g. Ⱥ→ⱥ) — match offsets in the lowered string now map back
    to the original.
  - Aux binaries/examples: the SWE-bench agent-runner classifies context
    deadline/cancel as `timeout` instead of `tool_error`; dead handler-name
    filter loop removed from conformance `list-handlers`;
    `ask_and_execute.dip` hardens two printfs against format injection
    (`%b`/`%s`) and drops FinalVerify's `retry_target` into worktrees that
    ApplyWinner already tore down (exhaustion now escalates to the human
    gate); `build_product.dip` guards the `TestMilestone` `fix_attempts` read
    against non-numeric content (same idiom as the warm-continue counter) and
    adds the missing stdin operand to the SKIP_PATTERN `paste` (BSD/macOS
    paste requires it — #345 regression).
  - Test hygiene: claude-code backend env tests use `t.Setenv` (a leaked
    `PATH=/usr/bin` broke every later subprocess-spawning test in the package
    on macOS); `agent/exec` jail-hook tests no longer hardcode `/bin/true`
    (absent on macOS).

- **`build_product.dip` runs ALL detected build stacks in `TestMilestone` and
  `FinalBuild`** (closes #305). Both nodes previously detected the build
  system with a first-match `if go.mod / elif package.json / elif
  pyproject.toml / elif Cargo.toml` chain, so a polyglot repo (e.g. Go
  backend + JS frontend) never ran `npm test`. The chains are now
  independent `if` blocks: every detected stack runs, failures accumulate
  (`|| TEST_EXIT=$?` / `|| STACK_EXIT=$?` under `set -eu`), and a failure in
  any stack fails the milestone / final build. The `known_failures` skip
  pattern, `tests-pass` / `escalate` sentinels, no-build-system notice, and
  single-language behavior are unchanged (pinned by a stub-toolchain test
  harness). `build_product_with_superspec.dip` has no equivalent test-runner
  chain — its phase-gate `if/elif` blocks are coverage-oriented quality
  gates with a different shape, out of scope here.

## [0.37.0] - 2026-06-10

### Added

- **Tool subprocesses receive run identity via `TRACKER_RUN_ID` /
  `TRACKER_RUN_DIR` / `TRACKER_WORKDIR` env vars** (closes #323). Locally-
  executed tool subprocesses (the default `LocalEnvironment` path — the same
  one that applies sensitive-env filtering) now get the run identifier, the
  absolute per-run artifact directory (the same root `WriteStageArtifacts`
  uses), and the absolute workdir, so a tool node can read an upstream
  agent's output with `cat "$TRACKER_RUN_DIR/<NodeID>/response.md"` instead
  of an `ls -dt` mtime heuristic that breaks under concurrent runs in the
  same workdir. The vars are appended after sensitive-env filtering (and on
  the `TRACKER_PASS_ENV=1` path) so they are always present on that path;
  operator-exported values of the same names are removed, never duplicated.
  When the run has no artifact dir (bare library engines),
  `TRACKER_RUN_ID`/`TRACKER_RUN_DIR` are omitted and `TRACKER_WORKDIR` is
  still set. Env-only — no new `${ctx.*}` expansion keys.

- **`graph.workflow_dir` is seeded from the pipeline file's parent directory**
  (closes #332). When a pipeline loads from a real on-disk path — `.dip` or
  legacy `.dot` — (via `tracker run` / `validate`, including subgraph refs;
  each subgraph gets its own dir), the loader sets
  `graph.Attrs["workflow_dir"]` to the absolute
  parent directory, so authors can reference sibling files from any cwd:
  `command: bash ${graph.workflow_dir}/scripts/setup.sh`. `graph.*` is
  author-controlled and already allowlisted in tool_command interpolation; the
  seeded value is a literal path and is never re-scanned (single-pass
  expansion). Not seeded for embedded built-ins, `.dipx` bundles
  (content-addressed, no stable dir), or library callers passing synthetic
  sources — there the absent attr expands to empty string under the existing
  lenient-expansion semantics. An author-declared `workflow_dir` attr is never
  clobbered.

### Fixed

- **build_product: a failing `make ci`/`check`/`lint` target no longer
  escalates to a human as "make not installed"** (closes #320). GNU make
  exits 2 on any recipe error, colliding with the rc=2 code
  `run_project_ci_gate` reserves for "Makefile present but `make` not
  installed" — so an ordinary lint/test failure escaped the FixMilestone
  loop, routed to EscalateMilestone, and reset the fix-attempt circuit
  breaker. The make-run path now collapses any make failure to rc=1
  (fixable → fix loop); rc=2 is genuinely sole-sourced to the
  `command -v make` check. The make invocation is also `|| MAKE_RC=$?`
  guarded so FinalBuild's bare call under `set -eu` can't abort
  mid-function.

- **`exec *` denylist no longer false-positives on fd-only redirect
  statements** (closes #333). The built-in tool_command deny pattern `exec *`
  caught both process-replacing exec (intended) and the POSIX fd-redirect
  idiom (`exec 3>"$tmp"`, `exec 3>&-`, `exec <file` — unintended), forcing
  `--bypass-denylist` for workflows like dev_loop's atomic fd-3 env-file
  write. A statement whose first word is `exec` and whose remaining tokens
  are exclusively redirections is now exempt from the built-in pattern. The
  exemption fails closed: command substitution (`$(`, backtick), unbalanced
  quotes, or any bare command word after `exec` (`exec sh`, `exec 3>f sh`,
  `exec $CMD`, `exec 3>&1 cmd`) stays denied. User-supplied `exec *` patterns
  (via `tool_denylist_add`) get no exemption. Also tightened: statements are
  whitespace-normalized before denylist matching, so tab-separated commands
  (`exec\t/bin/sh`, `eval\tfoo`) can no longer evade space-separated deny
  patterns.
- **Raw `.dip` load path now resolves `command_file:` / `prompt_file:` /
  `system_prompt_file:` directives** (closes #331). `LoadDippinWorkflow` parsed
  the source but never called dippin's `parser.ResolveFileDirectives`, so any
  tool node using `command_file:` arrived with an empty command and the run
  failed at that node with `missing required attribute 'tool_command'` — while
  the same workflow packed to `.dipx` worked. Directive paths now resolve
  relative to the `.dip` file's own directory (matching the dippin CLI), so
  multi-file workflow trees like dev_loop run via `tracker /path/to/foo.dip`
  from any cwd. Resolution failures are fatal and name the node ID and the
  referenced path. A guard test keeps embedded built-ins free of file
  directives (no sibling files ship in the binary).

## [0.36.0] - 2026-06-10

### Added

- **Spec-coherence preflight (`SpecLint`) in both build_product workflows** (closes
  #301, completing Phase 2 of epic #308). `build_product.dip` and
  `build_product_with_superspec.dip` previously read SPEC.md and went straight into
  decomposition — every miss in the audited code-goblin run traced to a SPEC defect
  the workflow never checked. A new `SpecLint` agent gate now runs ONCE, strictly
  before any spec read or decomposition (`Setup -> SpecLint`; success continues to
  `ReadSpec`/`AnalyzeSpec`, fail routes to the existing `EscalateReview`/
  `EscalateToHuman` human gate — never silently to Done). Critical rules hard-fail
  the gate: (a) dangling doc/section/file references, (b) the same constant stated
  two ways ("max 2 retries" vs "max 2 attempts"), (c) interface contracts naming
  values their signatures never receive, (f) mandated tests too vague for any
  milestone to own. Rules (d) uncheckable guarantees and (e) example code
  contradicting declared signatures are warnings. Findings (with grep/file:line
  evidence) land in `.ai/decisions/spec-quality.md`; the rule-(f) mandated-test list
  feeds the Decompose requirement-coverage table (#300). The gate fails closed via
  the `auto_status` last-line-wins STATUS contract (truncation leaves the early
  `STATUS:fail` standing). Structural regression tests pin the routing
  (`pipeline/spec_lint_preflight_test.go`); a deliberately-broken SPEC fixture +
  manual verification procedure live in `pipeline/testdata/spec_lint_broken/`. The
  node is intentionally duplicated across the two workflows (not a shared subgraph:
  built-in delivery — embedded runs, library `tracker.Run`, `tracker init` — cannot
  resolve subgraph file refs); dedup is tracked in #307.

- **`reasoning_effort` wired through to Anthropic and Gemini** (closes #329). The
  unified `reasoning_effort` knob (`.dip` node attr) was only consumed by the OpenAI
  provider; the Anthropic and Gemini translate layers silently dropped it, so
  `reasoning_effort: low|medium|high` had no effect on Opus or Gemini. Now Anthropic
  maps it to `output_config.effort` (GA effort knob; `low|medium|high|max`, Opus 4.5+/
  Sonnet 4.6) and Gemini maps it to `generationConfig.thinkingConfig.thinkingLevel`
  (Gemini 3+; `minimal|low|medium|high`), with a reasoning-only request still building a
  `generationConfig`. The Gemini mapping is gated on the model — `thinkingLevel` is
  Gemini 3+ only, so `reasoning_effort` is dropped for Gemini 2.5 and earlier (which
  reject it), keeping shipped `gemini-2.5-pro` reviewers working. Empty `reasoning_effort`
  omits the field → provider default, so existing behavior is unchanged (and `high` is the
  Anthropic default).

- **Operator-decision node + warm `continue +N` for steady-progress turn breaches**
  (closes #318, completes the #303 PR2 / epic #308 Phase 1 turn-limit track). When a
  native-backend turn-limit breach classifies to `operator_decision` (PR1 #317: steady
  progress, verify ran but not green, no loop), the operator now gets a real choice
  instead of a bare escalation. In `build_product.dip`, `Implement` routes
  `when ctx.turn_breach_class = operator_decision` to a new `OperatorDecision`
  `wait.human` (freeform) gate — **no new handler** — with four labeled edges:
  `stop` (escalate, preserving work), `abandon` (end the run), `commit_advance`
  (persist the tree via `CommitIfDirty` and advance), and `continue` (warm retry).
  - **Deterministically safe unattended default:** the gate pins `default: stop` and
    lists `stop`/`abandon` *before* `continue`, so `--auto-approve` / `--webhook-url`
    (and the timeout path) resolve to `stop` — an unattended run never silently
    advances unverified work. (`--autopilot lax`/`mentor` bias to forward progress and
    are not deterministically safe; the gate prompt frames `continue` as the risky
    option.) A pathological breach still narrowly falls through to the existing
    `EscalateMilestone` catch-all.
  - **Warm `continue +N`:** a new node-scoped, disk-driven `MaxTurns` override
    (`.tracker/turn_overrides/<nodeID>`, consulted in `codergen.buildConfig`) lets the
    capped `ContinueWithMoreTurns` tool node re-enter `Implement` with a bumped turn
    budget while `PriorEpisodeSummaries` carry across warm. The cap is a per-loop disk
    counter (not the global engine `RestartCount`); past the cap it escalates instead
    of looping.

- **Graph-level `on_failure` default failure route** (closes #309, refs epic #308,
  pairs with the #295 strict-failure catch-all). dippin's workflow-level
  `defaults { on_failure: <NodeID> }` now reaches the engine: the adapter
  (`extractWorkflowDefaults`) maps it onto `graph.Attrs["fallback_target"]`, the
  key `Engine.findFallbackTarget` already consults on the strict-failure path. A
  bare agent failure (incl. turn exhaustion) with no node-level route now escalates
  to the declared node instead of dead-stopping. Node-level `fallback_target` still
  wins (it lands in the node's `fallback_retry_target`, consulted first). The three
  shipped example pipelines now declare `on_failure` as a catch-all
  (`ask_and_execute`/`build_product_with_superspec` → `EscalateToHuman`,
  `build_product` → `EscalateReview`).

### Changed

- **Bumped dippin-lang pin v0.35.0 → v0.38.0** (`go.mod` + `PinnedDippinVersion`).
  Pulls in the `on_failure` defaults field consumed above, plus additive advisory
  lint (DIP144 "agent node has no failure route", cross-file DIP143/DIP146
  completeness) that flows through automatically since tracker defers DIP checks to
  dippin (#239). The new DIP144 is what made the example pipelines' `on_failure`
  declarations necessary to hold their A `dippin doctor` grade. (#327 — the v0.38
  bump goal; #310's budget/stall consumption remains.)

- **build_product: no-requirement-left-behind** (closes #300, refs epic #308
  Phase 2 — second item). Stops spec-mandated verifications from vanishing from a
  build. `Decompose` now carries `auto_status: true` — which makes its previously
  **dead** `Decompose -> EscalateReview when fail` edge live (an agent node
  defaults to success unless `auto_status` reads its `STATUS:` line) — and runs a
  coverage gate: it enumerates every spec-mandated verification from `SPEC.md`
  first, decomposes, assigns owners last, and writes a
  `.ai/decisions/requirement-coverage.md` table mapping each mandated verification
  to an owning milestone. A verification that is **neither owned by a milestone
  nor a documented-deferred `DO NOT implement` item** emits `COVERAGE_GAPS:<n>` +
  `STATUS:fail`, routing to a human to re-plan instead of silently building with a
  dropped test. `VerifyMilestone` (mid-build) and `FinalSpecCheck` (final gate)
  gain the matching no-unowned-deferral rule. Mid-build, a requirement may not be
  waved through as "future work" unless a named **later** milestone owns it (the
  current or an earlier milestone owning it is not a valid deferral — it should
  already be done). At the final gate, where every planned milestone is already
  complete, "owned" is no excuse at all — only a SPEC-documented future-phase
  deferral (a `DO NOT implement` entry) qualifies, since an owned-but-unimplemented
  requirement is a failure, not future work.
  `.dip`-only change; no engine code. **Behavior change:** a
  decomposition that drops a mandated test now fails at planning time rather than
  shipping the gap.
- **build_product: language-native quality gate fallback** (closes #299, refs
  epic #308 Phase 2 — first item). Closes the no-Makefile blind spot: when a repo
  has no Makefile `ci`/`check`/`lint` target (the `code-goblin` failure mode —
  shipped with no linter ever running), `run_project_ci_gate` now falls through to
  language-native gates for **every** detected toolchain (polyglot, not
  first-match): Go `go vet ./...` (+ `golangci-lint` if present), JS/TS `tsc
  --noEmit`/`eslint` (each gated on the project's opt-in config — `tsconfig.json`
  / an eslint config — so a plain-JS repo with a global `tsc`/`eslint` on PATH is
  not spuriously failed), Python `ruff`/`mypy`, Rust `cargo fmt --check`/`cargo
  clippy`. Optional linters absent or not configured → one-line INFO skip (never
  an error); a present, configured gate that fails routes to the fix loop. The `0`/`2`/`N` return contract is preserved —
  `rc=2` stays reserved for the Makefile-present-but-`make`-missing escalation;
  language-gate failures collapse to `rc=1`. **Behavior change:** no-Makefile Go
  repos now enforce `go vet` on every milestone (previously green on tests alone).
  Both `TestMilestone` and `FinalBuild` inherit it via the shared `ci-probe.sh`
  helper. `.dip`-only change; no engine code.
- **build_product: per-node build-context file** (closes #298, refs epic #308
  Phase 1; **completes the Phase-1 track** alongside #295/#296/#302/#297/#303).
  Cures per-node rediscovery amnesia (the `code-goblin` run `7b6e08c9e2b2` burned
  ~20% of the exhausted node's turn budget re-reading `SPEC.md` and re-grepping
  the tree cold every milestone). `Setup` seeds a short, machine-written
  `.ai/build/build-context.md` — an architecture map (capped, author-controlled
  greps) plus a `## Milestones landed` header. `MarkMilestoneDone` appends one
  machine-written entry per milestone (number/title, files touched via
  `git diff --name-only` over the milestone's commit range, newest commit
  subject), using an on-disk start marker recorded by `PickNextMilestone`; the
  append is best-effort so it can never dead-stop a verified milestone.
  `Implement`/`FixMilestone`/`VerifyMilestone` read the file first for
  orientation (advisory — `SPEC.md` and the source stay authoritative), and
  `FinalSpecCheck` allowlists it. `.dip`-only change; no engine code.
- **engine: turn-limit breach = guard, not guillotine** (closes #303 PR1, refs
  epic #308 Phase 1; builds on #302/#295/#297, completes the Phase-1 turn-limit
  track). On a **native-backend** turn-limit breach the engine no longer fails
  unconditionally. It runs one verify pass (an author-specified `verify_command`
  only — never auto-detection, so a coarse/empty suite can't grant a pass) and
  classifies the breach: a **verified-green** tree returns `OutcomeSuccess` and
  advances through the pipeline's own commit-on-success node (e.g.
  `build_product`'s `CommitIfDirty`, #297) — this alone would have saved the
  `code-goblin` run `7b6e08c9e2b2` (green at turn 48 but discarded); a detected
  **loop** is classified pathological and stops; anything else fails with
  `ctx.turn_breach_class = operator_decision` for routing. `auto_status` can no
  longer manufacture success on a breach (a stale/early `STATUS:` line is
  ignored when turns are exhausted). A new `turn_breach_policy: fail` node
  attribute (declare it under a `params:` block) opts back into the previous
  always-fail behavior. The verify result is recorded on the trace
  (`SessionStats.BreachVerify`). Non-native backends (claude-code/acp) are
  unchanged.
- **engine: commit-WIP to a recoverable ref before routing a failed/exhausted
  node** (closes #302, refs epic #308 Phase 1). The engine now preserves an
  agent node's dirty (possibly green) working tree to a named, recoverable git
  ref **before** it routes away from — or halts at — a failure/exhaustion, so
  green-but-uncommitted work is no longer silently discarded (the loss in the
  `code-goblin` run `7b6e08c9e2b2`, where `Implement` was green at turn 48 but
  uncommitted when the turn budget breached). A new `gitArtifactRepo.CommitWIP`
  method commits the dirty tree (additions, modifications, **and** removals via
  `git add -A`) and points the lightweight tag `tracker/wip/<runID>/<nodeID>` at
  it, mirroring the existing `TagCheckpoint` precedent; the ref is recorded in
  both the checkpoint (`Checkpoint.WIPRefs`, additive/backward-compatible) and
  the trace (`TraceEntry.WIPRef`). A single engine helper
  (`commitWIPBeforeRouting`) is wired into every fail/exhaust routing path — the
  strict-failure path (`checkStrictFailure`, covering both the `fallback_target`
  escalation and the terminal halt), the retry-exhausted path
  (`handleRetryExhausted`), the exit-node fail path (`handleExitNode`), and the
  terminal handler-error path (`processActiveNode`, e.g. a node that wrote files
  then returned an error or was cancelled mid-write) — and always runs
  **before** the routing/halt decision. A clean tree is a no-op (no empty
  commit, no ref); when git artifacts are disabled it logs an `EventWarning` and
  skips (it never touches the user's real working repo); a WIP-commit failure is
  surfaced as a warning and never masks the original failure or changes routing.
  This completes #297's deferred exhaustion-path persistence (`CommitIfDirty`
  covered only the success path) and is the persistence layer that #303's
  verify-then-commit-on-breach builds on.
- **build_product: commit-first / stop-when-green discipline + `CommitIfDirty`
  checkpoint node** (closes #297, refs epic #308 Phase 1, builds on #296). Two
  `.dip`-only changes guard against green-but-uncommitted work being lost. (1) A
  terminal stop-when-green-and-committed rule appended to both the `Implement`
  and `FixMilestone` prompts: the agent emits `DONE` and stops the instant the
  milestone verify passes **and** it has committed — committing is the
  precondition for stopping, so turns aren't burned on redundant re-verification
  that ends with an uncommitted tree (the proximate cause of the `code-goblin`
  run `7b6e08c9e2b2` failure). (2) A new `tool CommitIfDirty` node on the
  `Implement` **success** path — the success edge changed from
  `Implement -> TestMilestone` to `Implement -> CommitIfDirty`, with a new
  `CommitIfDirty -> TestMilestone` edge — commits the working tree iff dirty so
  a success-with-dirty-tree is persisted before `TestMilestone` runs. The commit
  passes an explicit git identity and does **not** swallow failures (no
  `|| true`, per CLAUDE.md "never silently swallow errors"). `CommitIfDirty` does
  **not** run on the turn-**exhaustion** path: `Implement` failure routes
  straight to `EscalateMilestone` via the #296 catch-all / `fallback_target`
  (left unchanged), and persisting green work on the exhaustion path is the
  engine's job, tracked in #302.
- **Agent-tool jail threat model + jail-bypass lint** (closes #283, refs
  #275/#272). New doc `docs/architecture/agent-tool-jail-checklist.md`: a
  per-tool threat-model table (every `agent/tools/` tool — what it touches and
  which `ExecutionEnvironment` seam it routes through, each row verified against
  the code), the rule that any filesystem mutation **or subprocess** MUST route
  through `exec.ExecutionEnvironment`, a new-tool checklist, and the documented
  env==nil-fallback invariant. New CI gate `make tools-jail-check` (a `go/ast`
  analyzer under `tools/jailcheck/`) flags any reference to a watched mutating
  function in `agent/tools/*.go` (excluding `_test.go`) across **`os`,
  `os/exec`, `io/ioutil`, and `syscall`** — covering both jail seams (filesystem
  writes and subprocess spawn). It resolves aliased imports, matches selector
  references (so function-value capture / callback passes can't dodge it), and
  flags dot-imports of watched packages. The one legal exception — a fallback
  reachable only when `env == nil`, where no jail can be active — is whitelisted
  by a `//jail:allow-unjailed-fallback` marker on the function. Wired into the
  `ci:` target and the CI "Quality Gates" job. The two existing audited
  fallbacks (`generate_code`, `write_enriched_sprint`) carry the marker; no
  other product code changed.
- **Property/invariant tests for the `writable_paths` jail public surface**
  (closes #282, refs #275/#272). New `agent/exec/jail_property_test.go` and
  `pipeline/handlers/codergen_jail_property_test.go`, plus property additions to
  `agent/exec/jail_linux_test.go` and `agent/exec/jail_other_test.go`, all using
  the existing `pgregory.net/rapid` dev dep (no new deps). These pin the
  first-principles properties the #275 review surfaced round-by-round (~30
  findings over 13 rounds) so a regression fails fast with a shrunk
  counter-example: the escape-vs-malformed sentinel partition of
  `ValidateWritablePaths`/`validateGlobEntry`; the supported doublestar shapes
  of `matchOneGlob`/`matchWritablePath` and the matcher↔`landlockDirForGlob`
  never-escapes-anchor invariant; `OpenForWrite`/`SafeMkdirAll`/`SafeRemove`
  containment (absolute/parent/symlink-at-any-depth refusal, EACCES-vs-escape
  classification, EEXIST/ENOENT tolerance); `relPathForJail` containment incl.
  the bare-`..name` allow case; the `configureJail` G1/G2 refuse-to-start gates
  and the `WriteOpener`/`Remover` closures (glob accept/`ErrPathNotAllowed`/
  `ErrPathEscape` classes, mkdir-after-glob ordering); and the non-Linux stubs'
  input-independent fail-closed contract. Test-only — no product code changed.
- **`TRACKER_GATEWAY_KIND` routing dispatch** (refs #274, closes #276). New env
  var, `--gateway-kind` CLI flag, and `Config.GatewayKind` library option select
  the per-provider URL suffix convention used with `TRACKER_GATEWAY_URL`:
  - `cf-aig` (empty/default, backcompat) — Cloudflare AI Gateway path
    conventions: `/anthropic`, `/openai`, `/google-ai-studio`, `/compat`.
  - `bedrock` — the 2389 bedrock-gateway Worker: empty suffix for Anthropic
    (the SDK appends `/v1/messages`), `/v1` for OpenAI and Gemini.
    `openai-compat` is unsupported (the bedrock gateway has no `/compat`
    equivalent) and the resolver refuses to route (fail-closed).

  Unknown kind values refuse to route rather than silently falling through
  to `cf-aig`. Per-provider `<PROVIDER>_BASE_URL` env vars still win
  unconditionally as the surgical override.

  **Fail-closed enforcement:** when a gateway URL is configured but the
  (kind, provider) pair is unsupported (e.g. `bedrock` + `openai-compat`)
  or the kind is unknown, adapter construction fails with a wrapped
  `tracker.ErrGatewayRouteRefused`. This prevents silent fallback to the
  provider SDK's default endpoint (which would otherwise leak the gateway
  token to public hosts like `openrouter.ai`, `api.openai.com`,
  `api.anthropic.com`). The new strict resolver is exposed as
  `tracker.ResolveProviderBaseURLStrict`; the legacy
  `tracker.ResolveProviderBaseURL` is preserved for back-compat and
  returns `""` for both "no gateway" and "refuse" without distinction.

  `--gateway-kind` is validated at flag-parse time: unsupported values
  fail fast with a clear CLI error instead of propagating to
  `TRACKER_GATEWAY_KIND` and surfacing late as a routing refusal.

  Existing CF AIG callers see zero behavior change — the default behavior
  matches the prior hard-coded suffix map. Operator-facing docs + doctor
  preflight notes ship in follow-up PRs (#277, #278).

- **`tracker doctor` gateway routing notes** (refs #274, closes #277). When a
  gateway is configured (`TRACKER_GATEWAY_URL` or `TRACKER_GATEWAY_KIND` set),
  doctor adds a "Gateway Routing" check that surfaces two setup-time caveats
  as informational notes (never warnings or errors):
  - **Bedrock masquerade** — when OpenAI traffic actually traverses the
    bedrock gateway (`TRACKER_GATEWAY_KIND=bedrock` + a gateway URL +
    `OPENAI_API_KEY`, with no `OPENAI_BASE_URL` override), `gpt-*` / `o*-*`
    model strings route to Claude Sonnet 4.6 today (AWS Bedrock has no
    OpenAI models yet); the gateway re-routes automatically with no tracker
    change once AWS adds them.
  - **Per-provider precedence** — when `TRACKER_GATEWAY_URL` and one or more
    `<PROVIDER>_BASE_URL` are both set, the per-provider overrides that win
    over the gateway are listed by name. The check is omitted entirely when
    no gateway is configured, so default runs are unchanged.

- **Gateway routing operator docs** (refs #274, closes #278). New
  [`docs/architecture/bedrock-gateway.md`](docs/architecture/bedrock-gateway.md)
  setup guide covering both gateway kinds (`cf-aig` default and `bedrock`),
  their per-provider suffix conventions, `<PROVIDER>_BASE_URL` precedence, and
  the bedrock-kind caveats (OpenAI→Claude masquerade, synthesized streaming,
  `openai-compat` fail-closed). Linked from the architecture docs index and
  `llm.md`.

### Fixed

- **`build_product.dip`: a silently-missing cross-review no longer reaches
  synthesis** (refs #313, epic #308; engine half of #313 deferred). The parallel
  fan-in is success-if-any, so if one reviewer (typically the adversarial
  `ReviewGemini`) exhausts `max_turns` and never writes its report while the
  other two succeed, `ReviewParallel` aggregated to success and flowed to
  `SynthesizeReviews` with that review silently missing. A new `tool` node
  `CheckReviewsComplete` now runs after `ReviewJoin` and **fails loudly unless all
  three review reports (`.ai/build/review-{claude,codex,gemini}.md`) are present
  and non-empty**, routing a partial set to the `EscalateReview` human gate
  instead of synthesizing from it. A companion `ClearStaleReviews` node wipes the
  prior round's reports before each fan-out (on both the first-entry and capped
  re-review paths) so a reviewer that fails on a re-review pass can't be satisfied
  by a stale file. `.dip`-only change; no engine code. The engine-level fix
  (configurable fan-in aggregation policy + per-branch fallback routing) remains
  open on #313 because dippin v0.35.0 cannot carry a per-node fan-in policy
  attribute on `parallel`/`fan_in` nodes — a dippin-lang grammar change is filed
  separately.
- **Unhandled agent failure no longer dead-stops the pipeline** (closes #295,
  refs epic #308, pairs with #296). When an agent node returns `OutcomeFail`
  (including turn-limit exhaustion) and has only unconditional outgoing edges,
  the strict-failure guard now consults `findFallbackTarget` before halting:
  if a node-level or graph-level `fallback_target`/`fallback_retry_target`
  resolves, the run routes there (one-shot per node, guarded by
  `Checkpoint.FallbackTaken` and persisted across resume) instead of skipping
  every downstream safety node. A single graph-level `fallback_target` thus
  becomes a catch-all escalation route for any unhandled failure. Behavior is
  unchanged when no fallback is declared — same terminal `OutcomeFail` status
  and the same error string as before. The fallback advance applies the same
  post-node `BudgetGuard` check as the normal edge-advance path, so a failed
  node that already breached a hard token/cost ceiling halts on budget instead
  of spending more on the fallback node.
- **`build_product.dip`: every agent node now routes failure/turn-exhaustion to
  an escalation gate instead of dead-stopping** (closes #296, refs epic #308,
  pairs with the #295 engine catch-all). Six agent nodes had exactly one
  unconditional outgoing edge and no fallback, so on `max_turns` exhaustion (the
  proximate cause of the code-goblin run `7b6e08c9e2b2`, where GREEN-but-
  uncommitted work halted the pipeline before the cross-review lanes and
  FinalSpecCheck ever ran) the engine's strict-failure rule halted the whole
  run. Mirroring the `FixMilestone` precedent: `Implement` gains
  `fallback_target: EscalateMilestone`; `ApplyReviewFixes` and `FinalCommit`
  gain `fallback_target: EscalateReview`. For `Implement` and `ApplyReviewFixes`
  the primary edge is now conditional on `ctx.outcome = success` with an
  unconditional belt-and-suspenders catch-all to the escalation gate;
  `FinalCommit` relies on `fallback_target` alone because a catch-all edge there
  would close an unconditional `Cleanup → FinalCommit → EscalateReview` cycle
  (DIP005). The three cross-review reviewers run as **parallel branches**, which
  execute via `ParallelHandler` and bypass the engine's strict-failure path — a
  per-branch `fallback_target` would be inert — so their failure is routed on the
  aggregating `ReviewParallel` node with a conditional fail edge to
  `EscalateReview`. Because `aggregateStatus` is success-if-any, this fires when
  **all three** reviewers fail (previously a silent dead-stop); a single
  reviewer failing is still masked by `aggregateStatus` and is tracked as an
  engine follow-up (#313). New `pipeline/build_product_failure_routing_test.go` pins the
  invariant — every codergen node has a conditional edge or a resolvable
  fallback, with parallel branches checked against their parent's route — as the
  in-repo counterpart to dippin-lang#93's author-time lint.

## [0.35.1] - 2026-06-02

### Changed

- **Joint-release closeout for v0.35.0 ↔ dippin v0.35.0.** `go.mod` swaps the
  joint-release-window pseudo-version
  (`v0.34.1-0.20260601154018-792e6e644e9f`) for the published
  `github.com/2389-research/dippin-lang v0.35.0` tag. `PinnedDippinVersion`
  in `tracker_doctor.go` updated in lockstep. **No functional changes vs
  v0.35.0** — the underlying dippin code is byte-identical (`792e6e6` is
  the commit dippin v0.35.0 tagged). Joint-release loop closed: tracker
  v0.35.0 ships against dippin's `main` HEAD, dippin v0.35.0 tags pinning
  tracker v0.35.0, tracker v0.35.1 swaps the SHA for the tag. Same shape
  as the v0.31.0 → v0.32.0 closeout.

## [0.35.0] - 2026-06-02

### Added

- **`writable_paths` fs-jail enforcement** (closes #272, paired with dippin
  v0.35.0 / #75). Agents with `writable_paths` declared in the workflow now have
  a runtime write jail bounding all file mutations (Write/Edit/ApplyPatch AND
  Bash + descendants) to the declared globs. **Linux-only** (kernel 6.7+ for
  Landlock ABI v3); macOS/Windows/older Linux refuse-to-start when `writable_paths`
  is set. `claude-code` and `acp` backends also refuse-to-start (out-of-process
  backends tracker cannot sandbox). In-process tools enforce the **exact** globs
  via `openat2(RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS | RESOLVE_NO_MAGICLINKS)`;
  Bash subprocess is bounded at the **directory ancestors** of each glob's
  static prefix via Linux Landlock — for the sentinel-writer adopters these are
  identical because their globs are directory-scoped (e.g. `workspace/**`).

  **Operator notes:**
  - A new internal subcommand `tracker __jail-exec` exists for the runtime to
    re-exec into a Landlock-sandboxed child. Operators MUST NOT invoke it
    directly; documented for transparency only.
  - Residual escape classes (not bounded by writable_paths): network egress
    (`curl`, `cargo` crate fetches), reads / exfil-by-read, content within an
    allowed path. The agent can still poison `workspace/Cargo.toml` if
    `writable_paths: workspace/**`. Narrow globs are the strongest posture.
  - **Requires**: paired dippin-lang release with the `WritablePaths` IR field
    (tracked via #75). During cross-repo dev tracker pins `@latest` against
    dippin's `main`; the release PR bumps to the tagged version. Without a
    matching tracker, dippin's `writable_paths` field is unenforced — tracker
    fail-closes on the field, so an older tracker refuses to run rather than
    silently ignoring.

  **Library-API delta** (for embedded integrations):
  - `pipeline.AgentNodeConfig` gains `WritablePaths []string` + `WritablePathsSet bool` (typed accessor).
  - `agent.SessionConfig` gains `Backend string`, `WritablePaths []string`, `WritablePathsSet bool`.
  - `agent/exec.LocalEnvironment` gains optional `CommandWrapper`, `WriteOpener`, and `Remover` function fields.
  - `agent/exec.ExecutionEnvironment` interface gains a `RemoveFile` method (the writable_paths jail intercepts delete + apply_patch move-cleanup paths through this seam).
  - New `agent/exec` package functions: `WrapBashCmd`, `RunJailExec`, `ProbeLandlock`, `ValidateWritablePaths`, `OpenForWrite`. Linux-only; non-Linux builds get passthrough stubs that refuse-to-start.

- **New terminal `EngineResult.Status` value `validation_overridden`.** Runs that traverse a `wait.human` gate edge marked `override: true` in their `.dip` workflow now terminate with `Status == "validation_overridden"` instead of `"success"`, recording in the audit trail that a non-workflow decision (a human at the TUI, an autopilot persona, or a webhook callback) accepted a result the automated checks flagged as failed. The `Override:` line in `tracker audit` traces the routing; the `--json` output carries a stable `status_class: succeeded|failed` companion field for downstream consumers. Closes Gap 5.2 of [#233](https://github.com/2389-research/tracker/issues/233) ([#271](https://github.com/2389-research/tracker/issues/271)).
- **New edge attribute `override: true`** in `.dip` syntax, valid only on edges from `wait.human` nodes. Adapter rejects misuse at compile-time. See the `validation_overridden` design doc for the per-edge guidance.
- **New CLI flag `--fail-on-override`** (and env var `TRACKER_FAIL_ON_OVERRIDE=1`, strict-`=1` parsing matching the existing `TRACKER_PASS_*` convention). Causes `tracker run` to exit code 2 (distinguishable from generic-fail exit 1) when a run terminates as `validation_overridden`. Default unchanged: exit 0.
- **New `dippin doctor` lint rule TRK102** (warn-level): fires on `wait.human` edges with label `accept` / `mark done` / `approve` (case-insensitive) that route to a forward-progress target, are upstream-reachable from an `outcome = fail` edge, and lack `override: true`. Surfaces the migration opportunity without false-positive on plan-approval gates.
- **TUI live override rendering**: `MsgPipelineCompleted` gains a typed `Status` field; the TUI completion row renders the amber override badge in real-time. No more identical green badges for `success` and `validation_overridden`.

### Changed

- **Joint-release coordination**: `go.mod` pins `github.com/2389-research/dippin-lang` to the pseudo-version `v0.34.1-0.20260601154018-792e6e644e9f` (dippin's `main` commit `792e6e6`), which contains the matching `WritablePaths` and `Override` IR fields. dippin v0.35.0 is not yet tagged; the loop closes when dippin tags v0.35.0 pinning tracker v0.35.0 and tracker then publishes v0.35.1 swapping to the tagged dippin version (zero functional change). Same pattern as the v0.31.0 → v0.32.0 closeout.
- **Library-API delta**: `EngineResult.Status`, `tracker.Result.Status`, `tracker.AuditReport.Status`, `tracker.RunSummary.Status` are re-typed from `string` to `pipeline.TerminalStatus` (a named string type). Existing literal-string comparisons (`result.Status == "success"`) continue to compile and produce the same answer. Assignments from a `string` variable into a `Status` field require an explicit cast — this is the one breaking change in the re-typing. Embedded library callers should migrate to the new `TerminalStatus.IsSuccess()` helper for forward-compat across future status additions.
- **New exported symbols** (additive): `pipeline.TerminalStatus` (type), `pipeline.OutcomeValidationOverridden`, `pipeline.OverrideDetail`, `pipeline.Actor` (type), `pipeline.ActorHuman` / `ActorAutopilot` / `ActorWebhook` / `ActorUnknown`, `pipeline.Edge.Override`, `pipeline.Outcome.ChildOverride`, `pipeline.Outcome.OverrideActor`, `pipeline.EngineResult.ValidationOverrides`, `pipeline.Checkpoint.ValidationOverrides`, `pipeline.EventValidationOverridden`, `pipeline.PipelineEvent.Override`, `pipeline.ErrValidationOverridden`. Plus mirrored fields on `tracker.Result`, `tracker.AuditReport`, `tracker.RunSummary`, `tracker.DiagnoseReport`.
- `tracker_audit.AuditReport.Recommendations` is no longer alphabetically sorted — entries appear in priority order (override notes first, then per-override entries chronologically, then retry/budget notes). Downstream tools that sort on receipt are unaffected; tools that displayed in receive-order will see a different order.

### Fixed

- **`tracker_audit.classifyStatus` previously collapsed `budget_exceeded` events to `"fail"`**, so `tracker audit` and `tracker list` reported budget-halted runs as failures. Audit surfaces now surface `budget_exceeded` correctly. **User-visible behavior change**: scripts filtering on `status == "fail"` will see budget-halted runs move out of the `fail` bucket into a new `budget_exceeded` bucket. Update filters to `status_class == "failed"` (introduced in this release) for a stable bucket that survives future enum extensions. `EngineResult.Status` on budget-halted runs was already `budget_exceeded` since `OutcomeBudgetExceeded` shipped — this fix aligns the audit surface with the engine surface, closing a long-standing reporting gap.

### Requires

- `dippin-lang vX.Y.Z` (a real tag, not a pseudo-version pin — see release sequence in the design doc §16). `PinnedDippinVersion` bumped in lockstep with `go.mod` in the same commit.

### Migration for embedded library callers

```go
// Before:
if result.Status == pipeline.OutcomeSuccess {
    deploy()
}

// After (treats validation_overridden as success — opt into the new audit-positive semantic):
if result.Status.IsSuccess() {
    deploy()
}

// To gate deploy on overrides explicitly:
if result.Status.IsSuccess() && len(result.ValidationOverrides) == 0 {
    deploy()
}
```

If your code only ever cared about "completed cleanly without further action," no change is needed — `IsSuccess()` returns the same value for `OutcomeSuccess` as the old string comparison did. Override runs now classify as `IsSuccess() == true` (audit-positive) rather than as failures.

### Operator notes (monitoring & CI integrations)

Two surfaces silently change behavior on upgrade:

1. **Monitoring dashboards filtering JSON output on `status == "success"` will silently undercount completed runs.** Override runs surface as `status == "validation_overridden"` — update filters to `status_class == "succeeded"` (the new stable open-enum-tolerant companion field) or to the union `status IN ("success", "validation_overridden")`.
2. **Scripts counting failed runs via `status == "fail"` will see budget-halted runs disappear from the failure bucket** (the `classifyStatus` fix). Update to `status_class == "failed"` for a stable bucket.

For CI integrations that should NOT auto-deploy on overrides:

```bash
tracker run --fail-on-override workflow.dip && deploy.sh
```

Without `--fail-on-override`, override runs exit 0 and `deploy.sh` will fire — this is the intended default (an override is a deliberate operator decision), but CI integrators should opt in to strict mode.

## [0.34.0] - 2026-05-27

### Changed

- **Collapsed `workflows/` mirror into `examples/` via explicit-file `go:embed`** ([#256](https://github.com/2389-research/tracker/issues/256)). The repo previously kept four byte-identical copies of the built-in workflow .dip files under `workflows/` and `examples/`, synchronized by a Makefile target (`make sync-workflows` / `make check-workflows`), a pre-commit gate, and a CI step. This drifted three times despite the guardrails. The `//go:embed workflows/*.dip` glob is replaced with four explicit `//go:embed examples/<name>.dip` lines pointing directly at the canonical copies. The `workflows/` directory and all four sync-infrastructure pieces (Makefile targets, pre-commit gate #9, CI `Embedded workflows in sync` step) are deleted. `WorkflowInfo.File` (library API) now reports paths with the `examples/` prefix instead of `workflows/` — the only externally visible delta. No functional change for CLI users: `tracker workflows`, `tracker init`, and bare-name resolution behave identically. Closes [#256](https://github.com/2389-research/tracker/issues/256).

## [0.33.0] - 2026-05-27

### Changed

- **`build_product` re-runs reviewers after `ApplyReviewFixes` with a one-shot budget** ([#233](https://github.com/2389-research/tracker/issues/233) Gap 5.3). The original `build_product` audit observed that `ApplyReviewFixes` ran once and routed directly to `FinalBuild`, so any W4/W5/W13 regressions introduced by the fix commit (zero-assertion stubs, wrong-target tests, DI bypass in the patch) reached `Done` unchecked — `FinalSpecCheck` deliberately scopes to W17 sleep-fence + interface reachability + `SPEC.md` compliance per Gap 8 v5 and explicitly delegates W4/W5/W13 to reviewer rubric point 3, which only runs pre-fix. Fix: new tool node `CheckReviewFixBudget` increments `.ai/build/review_fix_attempts` and exits non-zero once `MAX_ATTEMPTS=1` is exceeded; new edges `ApplyReviewFixes -> CheckReviewFixBudget` then `CheckReviewFixBudget -> ReviewParallel when ctx.outcome = success restart: true` (one re-review pass) or `CheckReviewFixBudget -> EscalateReview when ctx.outcome = fail` (budget exhausted → human gate). Pattern mirrors the existing `TestMilestone` `fix_attempts` file. `FinalSpecCheck` allowlist updated to include `review_fix_attempts` as an intentional `.ai/build/` artifact. A new `ResetReviewBudget` tool node sits on the `EscalateReview "retry" -> Decompose` edge so the counter is cleared when the human picks retry — otherwise the stale counter from the prior build would immediately fail-close the retry's first re-review pass (caught by Codex / Copilot during PR review). `dippin simulate -all-paths` enumerates paths cleanly, all terminating; `dippin doctor` A grade. Closes Gap 5.3 of the #233 audit recap. Gap 5.2 (`OutcomeHumanOverride`) remains as a separate follow-up — touching `pipeline.Outcome` has wide blast radius and should be its own issue.
- **`parseAutoStatus` tolerates markdown-emphasis on STATUS lines** ([#233](https://github.com/2389-research/tracker/issues/233) Gap 5.1). The original `build_product` audit observed a `FinalSpecCheck` run where the agent emitted `**STATUS: fail**` (bold) and the parser silently fell back to the default `success` because `HasPrefix("**STATUS:", "STATUS:")` returns false. LLMs commonly bold/italicize STATUS lines when they want the verdict to draw the eye — the parser was treating these as no-STATUS-found and the inverted Gap 7 contract was the only thing preventing fail-open on a real bug. Fix: `parseStatusLine` now `strings.Trim`s the line and value with the `"*_"` cutset before the prefix check + switch, so `**STATUS: fail**` / `*STATUS: fail*` / `STATUS: **fail**` / `__STATUS: success__` / etc. all parse correctly. Locked semantics from `TestParseAutoStatus_V3FailFirstContract` are unchanged: last-line-wins + default-success-on-empty. New regression coverage in `TestParseAutoStatus_Gap5_1_AuditedShapes` (11 sub-tests) — six previously RED, now GREEN; five pin existing behavior (uppercase value, whitespace trimming, last-wins under emphasis, code-fence skip). Closes Gap 5.1 of the #233 audit recap. Gap 5.2 (`OutcomeHumanOverride`) remains as a separate follow-up.

## [0.32.0] - 2026-05-27

### Changed

- **`dippin-lang` dependency bumped to v0.32.0 tag** ([#258](https://github.com/2389-research/tracker/issues/258), joint-release follow-up). v0.31.0 shipped with a transient pseudo-version pin (`v0.31.1-0.20260526211025-53c24f13a4d0`, the dippin-lang#41 merge SHA) during the joint-release window — at the time tracker v0.31.0 was tagged, dippin v0.32.0 didn't exist yet, but tracker's `tool_access: none` enforcement code depended on the `tool_access` IR field from that unreleased dippin work. With dippin v0.32.0 now tagged, this release swaps the SHA pin for the proper tag and updates `PinnedDippinVersion` in `tracker_doctor.go`. No functional changes vs v0.31.0; the `tool_access` enforcement behavior is identical because the underlying dippin code is identical (the pseudo-version pointed at the same commit that became the v0.32.0 tag). This release closes the joint-release coordination loop: tracker v0.32.0's go.mod pins dippin v0.32.0; dippin v0.32.0's go.mod pins tracker v0.31.0; both tags are now mutually pinned and published.

## [0.31.0] - 2026-05-27

### Added

- **`tool_access: none` runtime enforcement on agent nodes** ([#258](https://github.com/2389-research/tracker/issues/258), joint with [dippin-lang#41](https://github.com/2389-research/dippin-lang/issues/41)). Bounds the v0.28.2 single-agent multi-tool-call vector: when an LLM emits multiple tool calls in one response, tracker would dispatch all of them before `max_turns` checked the cap. With `tool_access: none` set on an agent node, tracker now hands the LLM **zero tools** so the response comes back as plain text. Implementation:
  - `agent.SessionConfig.ToolAccess` (`string`) — populated from the dippin adapter; canonical case-insensitive, whitespace-trimmed. Any non-empty value disables tools (fail-closed for typos — `noen`, `None`, `off`, `x` all trip the restriction so a lint-skipped misspelling can't ship full tools). Helper: `SessionConfig.IsToolAccessRestricted()`.
  - `agent.builtInToolsForConfig` returns `nil` when restricted (no built-in tools registered).
  - `agent.NewSession` clears the tool registry after all options apply — catches `WithTools(...)` bypass. Defense in depth: built-ins gate + post-WithTools clear + executeToolCalls early-exit means three independent paths block dispatch.
  - `agent.Session.doLLMCall` sets `request.Tools = nil` and `request.ToolChoice = ToolChoiceNone()` so the API itself blocks tool invocation.
  - `agent.Session.initConversation` swaps the default `"File tool arguments (read, write, edit, glob, grep_search) MUST use paths relative..."` prefix for a tool-free variant when restricted. Scope: only the built-in prefix is scrubbed — a caller-supplied `SessionConfig.SystemPrompt` is still appended verbatim. The registry-empty + ToolChoice=none + dispatch-shortcircuit defenses do NOT depend on the prompt scrub; the scrub is defense-in-depth, not load-bearing.
  - `agent.Session.executeToolCalls` short-circuits when restricted — if the LLM emits tool calls despite `ToolChoice=none` (mock, retry, provider that ignored the signal), zero of them execute. Emits an error event for visibility.
  - **Params-bypass defense** at `pipeline/handlers/codergen.go`: `applyToolLists` and `applyPermissionMode` early-return when `tool_access` is set, so `allowed_tools`/`disallowed_tools`/`permission_mode=bypassPermissions` Params keys can't re-enable the tools the directive intends to deny.
  - **Backend compatibility:**
    - **Native backend** — full honor via `agent.SessionConfig.ToolAccess`.
    - **claude-code backend** — best-effort enumeration: `applyClaudeCodeToolAccess` populates `DisallowedTools` with the canonical Claude Code tool names (`Bash`, `Edit`, `Glob`, `Grep`, `NotebookEdit`, `Read`, `Task`, `TodoWrite`, `WebFetch`, `WebSearch`, `Write`) so the CLI denies the surface.
    - **ACP backend** — refuses session creation with a clear error pointing to #258. ACP's deny-equivalent spelling hasn't been verified against each upstream agent (claude-code-acp, codex-acp, gemini); per the spec's "fallback unsupported → refuse" rule, refusing is safer than shipping a soft-no that silently allows execution.
  - **Tests** (`agent/tool_access_test.go`, `pipeline/handlers/tool_access_test.go`):
    - `TestSessionToolAccess_RedTeamMultiToolCall` — the dispositive v0.28.2 test. Mock LLM returns a single response containing three tool calls (`bash`, `write`, `bash`). Assert: zero tool executions, `result.TotalToolCalls() == 0`, request had no tools, `ToolChoice.Mode == "none"`.
    - `TestSessionToolAccess_RestrictedRegistry_EmptyAfterWithTools` — registry is empty even when `WithTools(read, write, bash)` is called.
    - `TestSessionToolAccess_FailClosedOnTypo` — `noen`, `None`, `  none  `, `NONE`, `off`, `x` all disable tools.
    - `TestSessionToolAccess_EmptyMeansUnrestricted` — empty string leaves tools registered normally.
    - `TestSessionToolAccess_SystemPromptScrub` — assembled system prompt contains no standalone case-insensitive `read`/`write`/`edit`/`glob`/`grep_search`/`bash`/`apply_patch` for the built-in prefix path (i.e. when SystemPrompt is either empty or doesn't name tools itself).
    - `TestApplyToolLists_BypassDefense` + `TestApplyPermissionMode_BypassDefense` — Params keys ignored under `tool_access: none`.
    - `TestApplyClaudeCodeToolAccess` — DisallowedTools populated with canonical names.
    - `TestACPBackend_RefusesToolAccess` — ACP returns error referencing #258 and the directive value.
  - **Joint-release coordination:** this lands on tracker `main` but is **not** tagged. The dippin-lang #41 PR will bump `go.mod` to the new tracker tag, then tag dippin v0.32.0 immediately after. No advisory window — the dippin field doesn't ship in a tagged release until tracker enforcement is also tagged.

### Changed

- **`build_product` workflow: closed Gap 7 from the #233 audit (interface-method reachability)** ([#233](https://github.com/2389-research/tracker/issues/233)). The audit caught three Go interface methods defined and unit-tested but never called from production code: `AuthStatus(ctx) error` (Appendix A I9), `IsRebaseInProgress() bool` (I10), `DiffStat` (similar shape). Tests passed because the same agent wrote impl and tests; the workflow had no check that defined interface methods have a non-test caller. New mechanism:
  - **`Setup` now writes `.ai/build/iface-reachability-rubric.md`** — a shared discipline file mirroring PR #246's `ci-probe.sh` pattern. Contains language detection (10 static-interface languages with skip-vacuously rule for Ruby / plain JS / Elixir / Zig / C / shell), per-language enumeration grep patterns, caller-discipline rules (call-syntax targeting, common-name receiver context, broad test-file exclusion glob, generated-code-counts-as-production), stdlib/framework satisfaction principle, single-sentence waiver discipline, library-API carve-out via `.ai/decisions/library_api.md`, and known-limitation skips (Rust `dyn Trait`, Haskell typeclasses, TS bracket-notation, Swift extension conformances, etc.) with named-reason discipline.
  - **`FinalSpecCheck` owns the check** — repo-wide sweep, single owner, fires once per run at the goal-gate immediately before Cleanup/FinalCommit/Done. The prompt opens with an inverted STATUS contract: agent emits `STATUS:fail` as the FIRST line of its response, then enumerates, then emits `STATUS:success` as the LAST line only if every check passes. This defends against the `parseAutoStatus` default-to-success-on-empty fail-open shape that is exactly the original Gap 7 bug — under last-line-wins parsing, a truncated response preserves the early fail. The pre-existing `STATUS:fail with specific list of gaps` line was also fixed (parser requires the STATUS value to be exactly `success`/`fail`/`retry` — trailing prose on the same line is silently discarded). Output is prose enumeration (no markdown table — that introduced parser-fragility risk because STATUS tokens inside table cells aren't parsed).
  - **Reviewer rubric point 2 strengthened** in `ReviewClaude`, `ReviewCodex`, `ReviewGemini` — from 3-line "name a caller" to 9-line "show the grep command, paste the output, cite file:line — same show-your-work standard as SPEC LITERALS at point 1." The heavy discipline lives in the shared rubric file the reviewers reference, keeping rubric balance with the other four points (per PR #249's design).
  - **`VerifyMilestone` is unchanged.** Per-milestone iface checks were considered and rejected (squad review): the bug is a property of the terminal state not the build process, per-milestone scoping creates a cross-milestone leak shape that would have required LLM-managed `.ai/pending_wiring.md` bookkeeping (~17% reliability after 5 milestones per parser-pragmatist analysis), and the workflow is fully automated so "catch early" has no operational value when no human is debugging mid-run.
  - **New regression test:** `TestParseAutoStatus_V3FailFirstContract` in `pipeline/handlers/codergen_test.go` pins the parser's last-line-wins / default-success-on-empty semantics that the new FinalSpecCheck STATUS contract relies on. Three subtests: terminal-success-wins, mid-check-fail-remains, no-STATUS-default-success.
  - Workflow score on `dippin doctor examples/build_product.dip` stays **A / 100/100**, no new lint warnings. Gap 8 (`TestQuality` step) is closed in the next bullet below; Gap 5 (engine-level `auto_status` audit) remains the last Chunk C item.

- **`build_product` workflow: closed Gap 8 from the #233 audit (test-quality smells)** ([#233](https://github.com/2389-research/tracker/issues/233)). The audit caught five test-quality regressions that shipped green when the same agent wrote impl and tests: zero-assertion (`goblin.start` test logs an empty SHA without asserting on it — W4), wrong-target (`TestRun_SignalHandling` tests stdlib `signal.NotifyContext` not the daemon's handler — W5), DI bypass (tests call `time.Now()` directly when a `Clock` seam exists — W13), sleep-as-fence (`TestLoop_BusyDrops` uses three `time.Sleep` calls between phases — W17), subname collision (`bytes_trimSpace` shadows `bytes.TrimSpace` under Go's subtest case-fold — W21). The audit's failure mode was reviewers handwaving past prose-only checks; this PR mitigates by adding shown-work demands at the layer that catches each smell most reliably:
  - **`FinalSpecCheck` grows a TEST QUALITY section for sleep-as-fence only** — one new ~30-line block between INTERFACE REACHABILITY (Gap 7) and SPEC.md compliance. Per-language sleep-class greps (Go `time.Sleep` / `<-time.After`, Python `(time|asyncio|trio|anyio|gevent).sleep`, JS/TS `await sleep` / `setTimeout` / `waitForTimeout` / `cy.wait`, Rust `thread::sleep` / `tokio::time::sleep` / `async_std::task::sleep`, Ruby `sleep` / `Kernel.sleep`, Java/Kotlin `Thread.sleep` / `delay` / `Mono.delay` via portable `find ... -exec grep ... {} +` (POSIX-portable; avoids the GNU-only `xargs -r` flag flagged by Codex review)). Each hit needs disposition: (a) the sleep IS the SUT — cite the SPEC.md timing-contract section file:line, OR (b) replaced by a deterministic primitive — cite the primitive's introduction, OR (c) waiver per `.ai/decisions/*.md` naming the test with smell-specific rationale citing a SPEC.md section. "Intentional timing test" without a spec citation is blanket — FAIL. Covers W17.
  - **Reviewer rubric point 3 strengthened across all three reviewers** (`ReviewClaude`, `ReviewCodex`, `ReviewGemini`). Two changes: (1) The Gemini-only sentence "Tests that only validate standard-library or third-party-library behavior instead of the project's own logic are FAIL" is **promoted to ReviewClaude and ReviewCodex** — covers W5 across all three lanes. (2) Each reviewer's point 3 now demands shown-work grep evidence for two semantic smells the audit specifically found: (a) zero-assertion test bodies, (b) DI bypass to `time.Now` / `rand.Read` / stdlib-IO when production code defines a Clock/Random/IO seam. Cite the grep command and its output for each hit AND for the empty-result case (same shown-work standard as point 1 SPEC LITERALS, per PR #249). Reviewer also audits `.ai/decisions/*.md` waivers and verifies cited SPEC.md sections actually contain content supporting the waiver's rationale (defeats the "cite a real section that doesn't actually relate" forgery shape). Covers W4 and W13.
  - **Legacy `FinalSpecCheck` STATUS tail fixed.** The pre-PR-#254 framing at the bottom of FinalSpecCheck (`If fully compliant: STATUS:success / If not: emit STATUS:fail`) contradicted PR #254's inverted contract opening — under last-line-wins parsing, a passing SPEC.md section reached mid-survey could override the early `STATUS:fail` for INTERFACE REACHABILITY or TEST QUALITY. The tail is rewritten to require all three sections to pass before emitting terminal `STATUS:success`, with single-source-of-truth reference to the existing allowlist above (not inline re-enumeration).
  - **What's intentionally NOT in this PR.** W21 (Go subtest case-fold collision) is explicit non-goal — Go-specific lexical bug, golangci-lint territory. No chmod+sha tripwire on Gap 7's rubric file. No integrity preamble. No SPEC.md SHA verification. No DI-bypass cross-check folded into Gap 7's rubric heredoc. No inline TEST QUALITY rubric enumerating Smell 1 (zero-assertion) at FinalSpecCheck. The audit found honest LLM oversight, not adversarial mutation — defense is sized to the observed threat model. Three squad-review rounds taught us what to trim; the shipped PR is ~83 net prompt lines (40 sleep-as-fence block + 33 reviewer-rubric appends + 6 Gemini-sentence promotion + 4 STATUS tail rewrite) — well below v4's ~165-200 and v1's ~330.
  - Spec: `docs/superpowers/specs/2026-05-26-gap8-test-quality-design.md` (v5). Plan: `docs/superpowers/plans/2026-05-26-gap8-test-quality-plan.md`.
  - With Gap 8 landed, seven of eight #233 audit gaps are closed (1, 2, 3, 4, 6, 7, 8). Gap 5 (engine-level `auto_status` audit + `OutcomeHumanOverride` + re-run `FinalSpecCheck` after `ApplyReviewFixes`) remains as the final Chunk C work before `release: v0.31.0` closes out #233.

## [0.30.0] - 2026-05-19

### Changed

- **`build_product` workflow: closed Gaps 2 + 4 from the #233 audit (reviewer rubric overhaul + `VerifyMilestone` reads SPEC.md)** ([#233](https://github.com/2389-research/tracker/issues/233)). PR #246 shipped the cheap trio (Gaps 1, 3, 6); this PR is the next chunk. Additional audit findings from #233 Appendix A are now caught upfront by these two gaps, in addition to what PR #246 already catches (see per-gap Appendix A maps below — these overlap with the #246 set on B1, B3, B5).
  - **Gap 2 — Cross-review prompts (`ReviewClaude`, `ReviewCodex`, `ReviewGemini`, `SynthesizeReviews`) overhauled.** Pre-#233 the three reviewer prompts were 4-8 lines each of free-form focus areas. On the offending run `ReviewGemini` returned "faithful and high-quality realization — PASS / PASS / PASS / PASS" because it read the spec's own ✅ markers as evidence, missing the API-shape blocker (B1), the off-by-one retries (B3), the `fingerprints` scope creep (B4), the red `make lint` (B6), and the dead interface methods (I9, I10). `SynthesizeReviews` then weighted findings by vote count, so a 2-vote PASS could drown a 1-vote FAIL with concrete evidence — synthesis missed ~33 of the 38 real audit findings. Four changes:
    - **All three reviewers now carry the same 5-point structured rubric** (spec literals grep, interface reachability, test-verifies-contract, scope, architecture & leftovers). Each rubric question requires concrete evidence (grep output, file:line, snippet) for any FAIL — free-form lane-specific focus areas come AFTER the rubric, not instead of it.
    - **"Do not trust spec ✅ markers" warning** at the top of every reviewer prompt. Single sentence; would alone have fixed the Gemini failure mode on the offending run.
    - **`ReviewGemini` retargeted to explicit adversarial / steel-man role.** Pre-#233 Gemini's lane was "intent vs letter / advice respected / performance / UX" — the same vague focus that produced the PASS / PASS / PASS / PASS report. Post-#233 Gemini's job is to find what's wrong even when everything looks fine; "faithful and high-quality realization" is a forbidden phrase. Claude stays generalist (missing requirements, architectural violations, leftover artifacts), Codex stays quality-focused (test coverage, edge cases, regression risk). Each reviewer contributes a distinct angle but none can skip the rubric.
    - **`SynthesizeReviews` weights by evidence, not vote count.** A single reviewer with grep / file:line evidence of a contract-level FAIL now wins over two evidence-free PASSes — STATUS:fail flips on one evidence-backed finding, not on majority. The synthesis document now has a dedicated "Evidence-backed findings" section listing single-reviewer concrete-evidence flags so they can't be silently dropped into "Disputed".
    - Catches B1, B3, I3, I9, I10, W3, W6, W7, W8, W10, W14, W16, W18, W19, W20, W22 from #233 Appendix A — every contract-level finding that needed grep / file:line evidence to surface.
  - **Gap 4 — `VerifyMilestone` reads SPEC.md, runs explicit grep checks, applies the test-asserts-contract check.** Pre-#233 the verifier only read `.ai/milestones/current.md` and accepted "tests pass" as evidence of completion — inheriting the implementing agent's blind spot. If `Decompose` dropped a spec requirement during milestone planning, the verifier had no path to discover the gap. New responsibilities:
    1. **Read SPEC.md directly** (not just the milestone notes). The verifier now cross-checks every SPEC.md bullet intersecting this milestone's file list, whether or not the milestone notes mention it.
    2. **Run spec-literal greps inline.** For every literal value in the spec sections this milestone covers, grep the implementation and paste the command + result into the verification report. Missing literals are FAIL.
    3. **Apply the test-asserts-contract check.** For each test touched by the milestone, the verifier asks: "If the production code were deleted and rewritten differently but spec-conformantly, would this assertion still pass for the right reason?" The off-by-one `attempts == 2` pattern is called out by name as a FAIL pattern. Tests asserting fields marked "DO NOT implement" in the milestone (Gap 6 affordances) are FAIL.
    4. **Confirms project CI + tests both passed** by reading `${ctx.tool_stdout}` (TestMilestone already ran both per Gap 1; the verifier does NOT re-run them, just gates on the evidence).
    5. **Walks the diff for out-of-scope work** — files / functions / fields the milestone didn't ask for.
    - Catches B1, B5, I1, I2, I4, I5, W11, W12 from #233 Appendix A — every contract-level finding that should have been caught BEFORE cross-review.
  - Workflow score on `dippin doctor examples/build_product.dip` stays **A / 100/100**, 25 nodes, 49 edges, no new lint warnings. The remaining #233 gaps (5 engine-level `auto_status` audit, 7 interface reachability, 8 `TestQuality` step) are queued for a follow-up PR.

- **dippin-lang dependency bumped v0.28.0 → v0.29.0** ([#250](https://github.com/2389-research/tracker/pull/250)). Picks up the three tool-routing follow-ups deferred from #247 (closes [dippin-lang#42](https://github.com/2389-research/dippin-lang/issues/42), [#43](https://github.com/2389-research/dippin-lang/issues/43), [#44](https://github.com/2389-research/dippin-lang/issues/44)):
  - **dippin#42 (DIP138 / lint suppression):** dippin-lang now suppresses DIP101 / DIP102 coverage warnings on tool nodes that declare `marker_grep:` — the typed routing channel via `ctx.tool_marker` is now recognized as exhaustive in the same way `ctx.outcome = success/fail` pairs are. Workflows that route on `_TRACKER_ROUTE=<marker>` no longer get false-positive grade drops on `dippin doctor`. Optional new advisory DIP138 fires when a tool node uses conditional edges on `ctx.tool_stdout` but declares neither `marker_grep:` nor `outputs:`, pointing authors at the typed routing primitive. Pure dippin-internal change; no tracker code needed.
  - **dippin#43 (parseBoolAttr normalization):** `goal_gate:`, `auto_status:`, `cache_tools:`, and `route_required:` now accept canonical truthy/falsy forms (`true`/`false`, `1`/`0`, `yes`/`no`, `on`/`off`, case-insensitive). Pre-v0.29.0 only `"true"` parsed as true; `yes` / `1` / `TRUE` silently coerced to `false` — a foot-gun on `route_required` especially, where false-negative parsing silently disabled the runtime safety check. Anything outside the accepted set emits a parse diagnostic. Pure dippin-internal change; no tracker code needed.
  - **dippin#44 (Outputs DOT round-trip + adapter passthrough):** `ir.ToolConfig.Outputs` (the comma-separated `outputs:` field declaring the tool's possible stdout values for coverage analysis) is now emitted to DOT (`outputs="pass,fail"`) and parsed back by `dippin migrate`. Tracker's adapter (`pipeline/dippin_adapter.go::extractToolAttrs`) gains the matching passthrough so the field reaches `node.Attrs["outputs"]` for both `.dip` and DOT inputs. The runtime doesn't consume `outputs` yet — this PR is plumbing only, paving the way for future output-set validation. Wire contract matches dippin's `applyToolOutputsAttrs`: `strings.Join(cfg.Outputs, ",")`, omitted when empty. Two new tests (`TestExtractToolAttrs_OutputsForwarded` unit and `TestFromDippinIR_ToolConfigOutputs` end-to-end) follow the v0.28.0 pattern from PR #248.
  - `PinnedDippinVersion` in `tracker_doctor.go` bumped in lockstep so `TestPinnedDippinVersionMatchesGoMod` passes and `tracker doctor`'s dippin-version check matches. All three example pipelines (`ask_and_execute`, `build_product`, `build_product_with_superspec`) remain A grade on `dippin doctor`.

- **dippin-lang dependency bumped v0.27.0 → v0.28.0** ([#247](https://github.com/2389-research/tracker/issues/247)). Picks up the new `ir.ToolConfig` fields `MarkerGrep`, `RouteRequired`, and `OutputLimit` (closes [dippin-lang#39](https://github.com/2389-research/dippin-lang/issues/39)). `pipeline/dippin_adapter.go::extractToolAttrs` now forwards all three to `node.Attrs` using the same wire-contract names dippin-lang's DOT exporter emits (`marker_grep`, `route_required="true"`, `output_limit=<int>`), so DOT ⇄ Dippin IR round-trips stay stable. The tracker runtime already consumes these attrs (`pipeline/node_config.go` for read, `pipeline/engine_run.go` for `EventToolMarkerMissing` / `EventToolRouteMissing` emission) — this PR is the missing adapter passthrough. Pure pass-through: no runtime behavior change, fully backward compatible (workflows that don't declare the new fields produce identical adapter output). `PinnedDippinVersion` in `tracker_doctor.go` bumped in lockstep so `tracker doctor`'s dippin-version check matches.

- **`build_product` workflow: closed three gaps from the #233 audit (Gaps 1, 3, 6 — the "cheap trio")** ([#233](https://github.com/2389-research/tracker/issues/233)). The audit ran `build_product` end-to-end on a real Phase 1 spec and found 38 issues the workflow declared "Done" on — including red CI, a wrong-shape OpenAI request body, an off-by-one retry count, and a Phase-6 feature shipped in Phase 1 with green tests pinning the wrong behavior. This change addresses the three lowest-cost, highest-leverage gaps in `examples/build_product.dip`; the remaining five gaps (reviewer rubric overhaul, `VerifyMilestone` reading SPEC.md, engine-level `auto_status` audit, interface-method reachability, and a `TestQuality` step) are queued for a follow-up.
  - **Gap 1 — project CI is now part of the gate.** `TestMilestone` and `FinalBuild` previously only ran the language-stack default (`go build && go test`, `npm test`, etc.) and silently passed even when the project's own `make lint` / `golangci-lint` was red. Both nodes now probe for a `Makefile` (also `makefile`, `GNUmakefile`) and run the first target that's defined out of `ci` / `check` / `lint`, gating on its exit. Detection parses the Makefile directly via `sed s/#.*//` (strip comments) piped to an `awk` that: (a) skips tab-prefixed recipe lines, (b) skips variable assignments by checking whether the first `:` is part of `:=` / `::=` / `:::=` via `^:+=`, then (c) tokenizes everything before the first `:` and looks for TARGET as a whitespace-delimited token — so `ci:`, `ci check lint:`, and `ci: VAR := overridden` are all correctly detected while `ci := value` and substring collisions like `build-ci:` are not. The initial draft of this PR used `make -n <target>` as the existence probe, but PR #246 review (Codex P1, CodeRabbit Major, four rounds of Copilot) flagged in succession: (1) GNU Make returns 0 when the target name happens to match a file or directory on disk (so a `ci/` or `lint/` directory would false-positive), (2) a missing `make` binary or a Makefile parse error would collapse silently to "target absent" — letting CI-red projects through anyway, (3) the grep replacement missed multi-target rules like `ci check lint:`, and (4) it false-positived on `ci := value` variable assignments. The current sed+awk parser sidesteps all four. When a Makefile is present but `make` isn't installed, the probe now fails loud instead of skipping the gate. When no Makefile or no matching target exists, the node emits an `INFO: no project CI target in <Makefile>` (or `INFO: no Makefile present`) line so operators reading `tracker diagnose` can see the gap rather than assuming CI passed. `FinalBuild`'s timeout bumped from 300s → 600s to accommodate the additional lint pass on real projects. Trade-off accepted: the parser misses targets defined only in included files; CI/lint/check are by convention declared in the root Makefile.
  - **Gap 3 — `Implement` prompt now anchors on spec literals and test quality.** Added three rule blocks. (a) "Spec literals are contracts": for every literal value in the spec section (exact command strings, JSON keys, header names, integer constants, log keys), grep the implementation byte-for-byte before committing — silent paraphrase (`--head <branch>` vs spec's `--head <owner>:<branch>`) is the most common way milestones ship wrong. (b) "Tests verify the contract, not your code": every assertion must still pass for the right reason if the production code is deleted and rewritten spec-conformantly. The canonical failure mode is asserting `attempts == 2` when the spec says "max 2 retries" = 3 attempts — the test green-lights the off-by-one because it was written from the code. (c) "Snapshot tests must be hand-verified": the FIRST version of every golden file must be anchored to the spec, not regenerated from current output; only use UPDATE_GOLDEN after that.
  - **Gap 6 — `Decompose` now produces an explicit "DO NOT implement" list per milestone, and `Implement` reads it.** Added a new milestone field `**DO NOT implement**:` that names Phase 2+ features the spec defers but whose supporting types/functions live in this milestone's file list. `Implement` reads `.ai/milestones/current.md`'s DO NOT lines before writing in any file and leaves those affordances inert (no wiring into call sites, no populating fields the spec marks as empty in this phase, no non-default return values from deferred helpers). Closes the entire "wrote-future-phase-with-green-tests" failure class — e.g., the `fingerprints` field that the audit found populated in Phase 1 despite the spec deferring it to Phase 6 would now appear as a DO NOT line in any Phase 1 milestone touching the trailer file.
  - Workflow score on `dippin doctor examples/build_product.dip` is still **A / 100/100**, no new lint warnings; 25 nodes, all reachable.

### Fixed

- **`tracker validate` no longer prints every DIP1XX lint warning twice** ([#244](https://github.com/2389-research/tracker/issues/244)). Two parallel emission paths fed the same `validator.Lint()` diagnostics through the CLI: `loadDippinPipeline` printed each diagnostic in long form (with `--> file:line:col` location and `= help: ...` suggestion) to stderr, and `pipeline/validate.go`'s `validateGraph` folded the pre-formatted single-line `Graph.LintWarnings` strings into `ValidationError.Warnings`, which `printValidationResult` then re-emitted on stdout. The summary count was correctly de-duplicated (it counted via `lintResult.Diagnostics`, not the concatenation) but the printed list was not — a workflow with 5 DIP1XX warnings showed 10 warning lines. Fix is a print-time dedup at the CLI layer (issue's Option 3): `printValidationResult` builds a set from `graph.LintWarnings` and skips matching entries when iterating `result.Warnings`, leaving only tracker-side semantic warnings (e.g. `validateConditionalFailEdges`, `validateEdgeLabelConsistency`) on stdout. The long-form stderr diagnostic from the loader is the sole user-visible copy. The fix is deliberately NOT a removal of `ve.Warnings = append(ve.Warnings, g.LintWarnings...)` in `validateGraph`: non-CLI consumers of `pipeline.ValidateAll` / `ValidateAllWithLint` (`tracker.ValidateSource`, `tracker_doctor.go::checkPipelineFile` + `checkPipelineBundle`, `cmd/tracker-conformance`) rely on `ve.Warnings` as the single source of pipeline warnings and would silently lose DIP1XX signal otherwise (caught in PR #245 review by Codex P2). Two new regression tests: `TestValidateNoDuplicateLintWarnings` captures both stdout and stderr (via an `os.Pipe`-redirected `os.Stderr` with a single-pass cleanup path and a goroutine that closes its read end and surfaces `io.ReadAll` errors via `t.Fatalf`) and asserts DIP warnings appear on stderr and are not re-emitted on stdout; `TestValidateLintWarningsStillInWarningsChannel` pins the API contract — `pipeline.ValidateAll` must continue to expose DIP1XX warnings via `ValidationError.Warnings` so non-CLI consumers keep seeing them.

## [0.29.2] - 2026-05-18

### Changed

- **dippin-lang dependency bumped v0.26.0 → v0.27.0** ([#242](https://github.com/2389-research/tracker/pull/242)). Picks up the 2026-05-18 model/pricing catalog refresh and the grok-4-1-fast-* redirect fix (callable model IDs survive their target's rename). No IR or adapter changes — drop-in. `PinnedDippinVersion` in `tracker_doctor.go` updated in lockstep so `tracker doctor`'s dippin-version check matches. Combined with v0.29.1's lint deduplication, DIP108 now covers the full current catalog — workflows using `gemini-3-flash-preview`, redirected grok IDs, and other recent models validate clean.

## [0.29.1] - 2026-05-18

### Changed

- **Defer all DIP-coded lint to dippin-lang** ([#239](https://github.com/2389-research/tracker/issues/239), [#240](https://github.com/2389-research/tracker/pull/240)). Deleted `pipeline/lint_dippin.go` + `pipeline/lint_dippin_extra.go` (660+ lines covering DIP101–DIP112, DIP120, DIP121) — every one of those checks was already implemented in `dippin-lang/validator.Lint()`, which tracker has been calling at `.dip` / `.dipx` load time since v0.16. The duplicates had drifted: tracker's `knownProviderModels` catalog hadn't been updated past Gemini 2.5, so any pipeline using `gemini-3-flash-preview` or other current model names produced a false-positive DIP108 warning from `tracker validate` even though `dippin doctor` accepted the same file cleanly. Tracker's local DIP120/DIP121 also semantically collided with dippin-lang's DIP120/DIP121 (different checks under the same code numbers). `validateNodeAttributes` (which re-checked typed IR fields like `max_retries`, `cache_tool_results`, `context_compaction`, `context_compaction_threshold`) is now gated behind `!g.DippinValidated`, matching the existing pattern for DIP001–DIP009 structural checks — so for `.dip` sources tracker fully defers to dippin's typed IR + DIP116 lint instead of re-validating with different (and stricter) semantics. After this change, dippin-lang is the sole authority for DIP-coded lint and adding a new model to the catalog only requires one edit. Tracker keeps `LintTrackerRules` (TRK1XX) — those encode tracker-runtime concerns (64KB tool-output cap, tail-window routing-marker pitfalls) that don't belong upstream. Lint warnings still surface in `tracker validate` / `simulate` / `doctor` output via the new `Graph.LintWarnings` field, which `LoadDippinWorkflowFromIR` populates from `validator.Lint()` and `ValidateAll` appends to its warnings channel — so the user-visible "Validation Warnings" section is unchanged except that the warnings now come from the current dippin-lang catalog instead of tracker's stale copy.

## [0.29.0] - 2026-05-18

### Added

- **Workflow header `requires: <list>` for environmental dependencies** ([#234](https://github.com/2389-research/tracker/issues/234)). Workflows can now declare prerequisites at the top of the `.dip` file via a comma-separated list (e.g. `requires: git`). v0.29.0 implements `git`: when a workflow declares `requires: git`, tracker verifies `git` is installed AND the working directory is a git repository before any node executes. Unrecognized entries (`docker`, `gh`, `jq`, etc.) warn and continue, so workflow authors can forward-declare dependencies that future tracker versions will check. The mechanism lives at the library + CLI boundary, not inside the engine — `pipeline.Preflight` is invoked once at run start; subgraph and `manager_loop` children inherit the parent's check. Requires dippin-lang v0.26.0 ([dippin-lang#35](https://github.com/2389-research/dippin-lang/issues/35), [#36](https://github.com/2389-research/dippin-lang/pull/36)).

- **`--git=auto|off|warn|require|init` CLI flag** to override the policy per run. Default `auto` respects the workflow's `requires:` declaration. `--git=off` bypasses all git checks (escape hatch). `--git=warn` downgrades a hard failure to a warning and continues. `--git=require` forces the check even when the workflow doesn't declare it. `--git=init` (with mandatory `--allow-init` latch in non-interactive runs, or a `[Y/n]` prompt in interactive runs) auto-runs `git init` in the workdir followed by an empty initial commit (ephemeral `-c user.name=tracker -c user.email=tracker@2389.ai`, so the user's git config is not mutated). The initial commit means the resulting repo is immediately worktree-ready: the built-in workflows that run `git worktree add ... HEAD` early on (`ask_and_execute`, `build_product_with_superspec`) would otherwise pass preflight against an unborn-HEAD repo and crash deep in setup after burning user / LLM steps. Safety refusals fire for `$HOME`, `/`, and nested repos — including linked worktrees (where `.git` is a file, not a directory), submodules (same), and bare repos (no `.git` at all). The `$HOME` and root refusals use a case-aware comparison (case-insensitive on Windows so `C:\Users\Bob` and `c:\users\bob` both trip the latch). The repo-satisfaction probe (`checkGit`, "would `git commit` work here?") uses `git -C <dir> rev-parse --is-inside-work-tree`, so bare repos correctly classify as not-a-repo for `requires: git` purposes — work-tree-only operations would fail in a bare repo. The nested-repo safety latch (`safetyLatches`, "is this any kind of git context where `git init` would create a confusing duplicate?") uses `git -C <dir> rev-parse --git-dir`, which catches bare repos, linked worktrees, AND submodules. Two different probes for two different questions, neither a parent-directory walk for `.git`. All git probes run with `LANG=C LC_ALL=C LANGUAGE=C` (`pipeline.GitProbeEnv()`) so the `"not a git repository"` stderr classifier is stable on localized git installations.

- **`tracker doctor` Git Requires check** previews what would happen at run start for the current dir + workflow + flags. Status maps to the policy: `OK` (workflow satisfied, OR auto-init would succeed under `--git=init --allow-init`), `Error` (hard-fail under auto/require/init), `Warn` (downgrade under `--git=warn`), `Skip` (under `--git=off`). The check's `Hint` carries the exact remediation command (`git init`, `tracker <workflow> --git=init --allow-init`, install instructions).

- **Library API: `tracker.Config.Git *GitConfig`** for embedded callers. Zero value resolves to `GitPreflightAuto`. The `GitPreflight` constants are re-exported on the `tracker` package as type aliases of `pipeline.GitPreflight` so consumers don't need to import the pipeline package. `tracker.WithGitConfig(policy, allowInit)` is the equivalent functional option for `tracker.Doctor`. `pipeline.SafetyLatches(ctx context.Context, workDir string) error` is also exported so callers can preview auto-init outcomes without depending on `runAutoInit`; ctx threads into the underlying git subprocesses so a canceled caller aborts cleanly. New `tracker.NewEngineWithContext(ctx, source, cfg)` is the context-aware constructor — `tracker.Run(ctx, ...)` and other ctx-aware callers should use it to get end-to-end cancellation coverage of the v0.29.0 git preflight, including the `--git=init` side effect.

- **`tracker workflows` now shows a REQUIRES column** per built-in workflow.

- **Built-in workflows that commit / branch / merge mid-run declare `requires: git`** — `ask_and_execute`, `build_product`, and `build_product_with_superspec`. Running them in a non-git directory now fails in seconds with a copy-paste remediation message (`git init`, `--git=off`, `tracker <workflow> --git=init --allow-init`), instead of burning $20–$100 of LLM spend before failing at the first git operation.

### Changed

- **dippin-lang dependency bumped v0.25.0 → v0.26.0**. Picks up `ir.Workflow.Requires []string` and the parser / formatter support for the `requires:` workflow header keyword.

### Fixed

- **`manager_loop` now propagates ctx-cancellation errors instead of silently returning `(OutcomeFail, nil)`** ([#227](https://github.com/2389-research/tracker/pull/227)). When the parent context was cancelled, `ManagerLoopHandler.Execute`'s poll loop had a select race between `<-ctx.Done()` and `<-resultCh`: the child engine's handler returned `ctx.Err()`, the engine wrapped it via `fmt.Errorf("handler error at node %q: %w", ...)` (preserving `errors.Is(..., context.Canceled)`), and sent `{result: &EngineResult{Status: OutcomeFail}, err: <wrapped-cancellation>}` to `resultCh` — making both select arms ready. When `<-resultCh` won, `handleChildResult`'s `msg.result != nil` non-success branch silently discarded `msg.err` (designed for strict-failure-edges informational errors) and returned `(OutcomeFail, nil)` — visually indistinguishable from a normal child failure that conditional edges could route on. Surfaced as a `TestManagerLoopHandler_CtxCancellation` flake (3/5 runs failed under `go test ./... -short -count=1` parallelism) but the underlying bug affected production: a `tracker run` with a `manager_loop` node + Ctrl+C during the first poll cycle could see the handler return a clean "fail" outcome and route through conditional failure edges before the parent engine's next-loop `ctx.Err()` check fired. Fix: targeted cancellation guard at the top of `handleChildResult` — scoped on `ctx.Err() != nil` (i.e. the manager_loop's own ctx was canceled), NOT on the shape of `msg.err`, so a child handler's own `context.WithTimeout` firing while the manager_loop ctx is alive still routes through normal failure edges as an ordinary child-internal timeout. Companion fix in `executeNode` captures `outcome.ChildUsage` into the trace entry even when the handler returns a non-nil error, so cancelled child runs contribute their accumulated spend to the parent's `AggregateUsage` and `BudgetGuard` rollup. Non-cancellation `msg.err` (strict-failure-edges) still drops through to the existing path unchanged. Cancellation event audit message normalized to `ctx.Err()` (matches the `<-ctx.Done()` arm; pre-fix the two paths emitted different lines for the same observable event). Four deterministic unit tests pin the contract: parent-ctx cancellation, parent-ctx deadline, child-internal `DeadlineExceeded` with parent-ctx alive (P1 regression guard), and non-cancellation `msg.err` pass-through.

- **`executeNode` now captures `ChildUsage` from handler outcome even on handler error**. Previously, when a handler returned both a non-nil `ChildUsage` and a non-nil error (e.g. the `manager_loop` cancellation path), the engine's error branch set `traceEntry.Status = "error"` and added the entry without setting `traceEntry.ChildUsage`, silently dropping the child's token/cost data from `AggregateUsage` and `BudgetGuard` rollups.

- **Preflight + Doctor now catch unborn HEAD (no commits) up front** (PR #235 round 7, Copilot:3260568737; probe choice refined in PR #237 round 8, Copilot:3260797018 + CodeRabbit:3260803531 + Codex:3260803910). `git rev-parse --is-inside-work-tree` returns true for a `git init`'d repo that has no commits, so pre-fix a `requires: git` workflow could pass preflight against an unborn-HEAD repo and crash mid-run on `git worktree add ... HEAD`, `git merge`, or `git log` after burning LLM turns. The new `pipeline.HasBornHEAD` probe runs `git rev-parse --verify HEAD^{commit}` after `--is-inside-work-tree` succeeds — `^{commit}` forces commit peeling so a HEAD pointing at a non-commit OID (dangling/corrupt) doesn't masquerade as born. Stderr inspection via `isUnbornHEADStderr` matches the two upstream-stable phrases (`"Needed a single revision"`, `"unknown revision or path not in the working tree"`) to distinguish the benign unborn case from real failures (corrupt refs, permissions); corruption-class errors surface as wrapped errors rather than collapsing to "unborn." On unborn HEAD Preflight returns `ErrGitUnbornHEAD` and Doctor reports Error with copy-paste remediation (`git commit --allow-empty -m initial` for an empty baseline, or `git add . && git commit -m initial` to capture existing files). The manual not-a-repo remediation in `buildWorkdirNotRepoMessage` offers both paths explicitly so users with files already in the workdir don't end up with a born-but-empty HEAD that re-trips the worktree workflows. `--git=warn` downgrades to a warning as before.

- **Auto-init refuses in non-empty workdirs** (PR #235 round 7, Copilot:3260568814). `--git=init --allow-init` creates an empty initial commit so HEAD is born, but it does NOT stage user files — in a non-empty workdir that left user content outside HEAD, and worktrees created from HEAD by workflows like `build_product_with_superspec` were silently empty (missing `SPEC.md`, `.ai/decisions/execution-plan.md`, etc.). New Latch 3 in `runAutoInit`: if the workdir contains any entry other than `.git`, refuse with `ErrGitAutoInitRefused` and tell the user to stage their own initial commit (`git init && git add . && git commit -m initial`) so they control what lands in HEAD. The refusal fires **before** `git init` runs — the workdir is unchanged on refusal. We don't auto-`git add -A` because user content can include secrets (`.env`), build artifacts, or anything else they hadn't yet decided to track. `pipeline.WorkdirHasContent` is exported so the Doctor preview can model the same latch and avoid the false-OK case where Doctor reported success but the runtime would refuse.

- **Auto-init `[Y/n]` prompt no longer treats EOF as consent** (PR #235 round 7, Copilot:3260568794). `defaultPromptYN` returned `true` when `bufio.Scanner.Scan()` returned `false` (EOF or read error), so a piped run with no stdin could satisfy the consent latch without the user typing anything. Now `readPromptYN` (the testable inner half) returns `false` on `Scan() == false`; only an actual empty line — successful read of the user pressing Enter — defaults to yes, matching the uppercase Y in `[Y/n]`. The test matrix pins all six outcomes (`eof_refuses`, `blank_line_accepts`, `yes_lower`, `yes_upper`, `no_lower`, `no_upper`).

- **Spec test-plan corrected** (PR #235 round 7, Copilot:3260568849). `docs/superpowers/specs/2026-05-15-tracker-git-preflight-design.md` line 280 previously claimed `--git=init` without `--allow-init` is caught at flag-parse time. It isn't — the `--allow-init` requirement is a preflight-time latch (`pipeline.Preflight` → `runAutoInit`), because interactive (TTY) runs may satisfy it via the `[Y/n]` prompt. Updated to describe the actual behavior and point at the existing `TestRunAutoInit_NeedsAllowInit_NonInteractive` test.

## [0.28.2] - 2026-05-14

Patch release fixing a runaway-agent bug in three of the four built-in workflows. No engine changes.

### Fixed

- **Built-in workflows no longer run an unconstrained agent in `Start` / `Done`** ([#230](https://github.com/2389-research/tracker/issues/230)). `workflows/ask_and_execute.dip`, `workflows/build_product.dip`, and `workflows/build_product_with_superspec.dip` (and their `examples/` mirrors) defined Start/Done as `agent` nodes with `prompt: Initialize pipeline.` / `prompt: Pipeline complete.`. Because the prompt attribute was present, `ensureStartExitNodes` skipped the passthrough handler and these nodes became real codergen sessions — system message limited to the file-path reminder, full tool access (read/write/bash/glob/edit/grep_search), no per-node turn cap. A real `build_product` run was observed spending ~10 minutes and ~39k output tokens inside `Start`, implementing an entire separate Go project from a SPEC.md found on disk, before getting `context canceled` and being classified `outcome: retry`. Dropping the prompt lines makes Start/Done passthroughs (matching `deep_review.dip`, which was already correct). `dippin doctor` scores went A → 100/100 on both `build_product` files; `ask_and_execute` stays at 95 (unrelated warning). The broader engine policy gaps surfaced by this incident — `outcome: retry` on cancellation, no default `max_turns` cap, runaway nodes invisible to `tracker diagnose`, missing tool-call args in `activity.jsonl`, suspect per-node token accounting — are tracked in [#230](https://github.com/2389-research/tracker/issues/230) for separate follow-up.

## [0.28.1] - 2026-05-14

Maintenance release picking up dippin-lang v0.25.0's bundle-load fixes. No tracker-side feature changes; no breaking changes.

### Changed

- **dippin-lang dependency bumped v0.24.0 → v0.25.0**. Picks up the v1.1 `.dipx` format clarifications and three bug fixes that affect tracker's bundle-load path: cycle detection now walks every manifest-listed workflow (was: only entry-reachable, could miss cycles in unreachable workflows that `parseAllWorkflows` had already loaded); `dipx.Open` enriches `ErrManifestInvalid` / `ErrUnsupportedFormatVersion` errors with the bundle path; `dipx.Pack` correctly classifies subgraph parse failures as `ErrSubgraphParse` instead of `ErrEntryParse`. Also adds context-cancellation checks through Open/Pack hot paths. `Source.Workflow` gained a `ctx` parameter (breaking for `Source`-interface consumers); tracker uses `Bundle.Entry()` / `Bundle.Lookup()` directly so no code change needed at the call sites. `PinnedDippinVersion` constant updated to match.

## [0.28.0] - 2026-05-13

This release closes the five-issue follow-up arc from the [#208](https://github.com/2389-research/tracker/issues/208) design review. All additions are backward-compatible: the activity-log relocation (#213) falls back to the legacy path for archived runs, and the new lint (#211) / routing channels (#210, #212) are opt-in.

### Added

- **Activity log integrity hardening** (closes [#213](https://github.com/2389-research/tracker/issues/213)). The audit log used to live at `<workDir>/.tracker/runs/<runID>/activity.jsonl` mode `0o644`, reachable via relative path from any tool subprocess running with `cmd.Dir = workDir` — opening the door to injected `decision_edge` lines, truncated `tool_output_truncated` events, and forged `pipeline_completed` records. Two-part fix: **(A)** live writes now go to `$XDG_STATE_HOME/tracker/runs/<runID>/activity.jsonl` (default `$HOME/.local/state/tracker/`, mode `0o600`; `TRACKER_AUDIT_DIR` override; `%LOCALAPPDATA%` fallback on Windows) — outside any tool subprocess's `cmd.Dir`, so the most common LLM-tool-mistake attack vectors (shell redirection from project root, `find . -name activity.jsonl`) no longer reach it. **(B)** Every line the runtime writes is prefixed with `\x1f\x1e` (`pipeline.ActivityLogSentinel`); `tracker diagnose` and `tracker.Audit` validate the sentinel and surface non-sentinel lines as `SuggestionAuditLogInjection`. On `JSONLEventHandler.Close()` a sentinel-stripped snapshot is written to the legacy run-dir path (mode `0o644`, `O_NOFOLLOW` on unix) so bundle export and git_artifacts still find a readable JSONL file in the run dir. Pre-#213 runs and archived runs without the secure file fall through to the legacy path via `tracker.ResolveActivityLogPath` and parse unchanged — backward compatible. The sentinel scheme is **detection, not authentication**: an attacker who reads tracker's source can emit the bytes, by design. Per-line HMAC (option C in the issue) is explicitly out of scope; the key-management cost is too high for the marginal gain. The threat model is documented in CLAUDE.md under "Activity log integrity."

- **`_TRACKER_ROUTE=` reserved sentinel for convention-based routing** (closes [#212](https://github.com/2389-research/tracker/issues/212)). Complement to `marker_grep:` (#210) for tools that can't change schema or want to opt into typed routing without a node attribute. The runtime scans every tool node's captured stdout for lines matching `^\s*_TRACKER_ROUTE=(.+?)\s*$`, takes the LAST match's captured value, and populates `ctx.tool_route`. Anchored on both ends so an arbitrary `_TRACKER_ROUTE` substring inside other text doesn't match; CRLF-tolerant per-line. Author pattern: emit `printf '_TRACKER_ROUTE=tests-pass\n'` from the tool once the routing decision is known, then route via `when ctx.tool_route = tests-pass`. New optional `route_required: true` node attribute opts in to strict mode — when set AND no sentinel was emitted, the node fails with `OutcomeFail` and emits `EventToolRouteMissing` (with the captured stdout tail for diagnosis) rather than silently falling through. `ctx.tool_route` is LLM-origin (the subprocess emitted it), so it is **not** in the `tool_command` safe-key allowlist and **cannot** be declared as a `writes:` target (the runtime owns it). `tracker diagnose` surfaces a `SuggestionToolRouteMissing` with the recommended fix copy.

- **`TRK101` validate-time lint for risky tool-stdout routing** (closes [#211](https://github.com/2389-research/tracker/issues/211)). New tracker-specific lint rule (TRK1XX namespace, distinct from dippin's DIP1XX) that surfaces the #208 foot-gun shape at `tracker validate` and `tracker doctor` time — before a pipeline ships. Fires on a tool node when ALL of: (1) routes on `ctx.tool_stdout` via exactly one conditional edge, (2) has an unconditional fallback edge, (3) has no `marker_grep:` declared, (4) has no explicit `output_limit:`, (5) command body emits volume (`tee` or `2>&1`). Suggests `marker_grep` (the #210 structural fix) as the primary remediation, then `output_limit:`, then splitting the volume-emitting body from the routing-signal printf, then enumerating every expected marker as its own conditional edge. Heuristics tuned for low false-positive rate via sweep across `examples/*.dip`: skips nodes that also route on `ctx.outcome` (exit code primary signal) and nodes with 2+ conditional edges on `tool_stdout` (exhaustive enumeration is the safely-structured pattern, as in `parallel-ralph-dev.dip`'s `ContractCheck` / `IntegrationTest` validators). Eight unit tests pin the positive case and each skip condition individually.

- **`marker_grep:` node attribute on tool nodes** (closes [#210](https://github.com/2389-research/tracker/issues/210)). Typed routing channel separate from `ctx.tool_stdout`: the runtime applies the declared regex line-by-line to captured stdout, last match wins, and `ctx.tool_marker` is populated with capture group 1 (or the full match if the regex has no groups). With `marker_grep: '^tests-(pass|fail)$'`, routing reads `when ctx.tool_marker = pass` (the captured group), not the whole line — explicit intent, not "whatever the tool happened to print last." If you want the full token, drop the group: `marker_grep: '^tests-pass$|^tests-fail$'` then `when ctx.tool_marker = tests-pass`. If the regex matches nothing, the node fails with `OutcomeFail` and emits `EventToolMarkerMissing` (with the configured pattern + the last 256 bytes of captured stdout for diagnosis) rather than silently falling through to an unconditional edge — the foot-gun removal that's the whole point. Bad regex on the node surfaces via `ctx.tool_marker_error` plus a node fail. `ctx.tool_marker` is LLM-origin (the subprocess emitted it), so it is **not** in the `tool_command` safe-key allowlist — conditions can read it, but tool_command interpolation cannot. Compatible with the existing `output_limit` tail-window: the regex runs over the captured tail, so an end-of-output routing marker survives by construction.

- **Property-based tests for `tailBuffer`** (closes [#214](https://github.com/2389-research/tracker/issues/214)). New dev dep `pgregory.net/rapid` v1.3.0 and `agent/exec/tail_buffer_property_test.go` cover the tail-window invariant across arbitrary write sequences: for any sequence of `Write` calls with total `N` bytes and `limit` `L`, `tb.String()` equals the last `min(N, L)` bytes of the concatenation. A second property pins `Truncated()` and `BytesDropped()` against the same invariant. Generalizes the ~12 hand-rolled example-based boundary tests in `tail_buffer_test.go` to the full state space — catches off-by-one boundary errors, write-boundary state corruption, and ring-buffer wrap-around bugs (the class of bugs PR #215 went through several iterations to get right). 100 random cases per property; fast (< 2ms per property).

## [0.27.0] - 2026-05-13

### Fixed

- **Tool stdout/stderr truncation now keeps the tail, not the head** (closes
  [#208](https://github.com/2389-research/tracker/issues/208)). Pre-fix, the
  per-stream 64KB cap in `agent/exec/local.go` kept the *first* 64KB of
  output, which silently dropped routing markers (`printf 'tests-pass'`)
  past the boundary — pipeline routing then fell through the unconditional
  fallback edge and could ship broken code as if it had passed. The
  notebook_smoke pipeline reproduced this twice in one day. New
  `tailBuffer` ring-buffer keeps the trailing `limit` bytes (O(1) amortized
  per-byte cost, single `limit`-sized allocation, exact tail match
  regardless of write boundaries). `CommandResult` gains structured
  `StdoutTruncated` / `StdoutBytesDropped` / `StderrTruncated` /
  `StderrBytesDropped` fields so callers no longer have to pattern-match
  on an in-band sentinel string. Symmetric for stderr — closes a
  pre-existing zero-stderr-truncation-tests coverage gap. The in-band
  `"...(output truncated at N bytes)"` suffix is gone; consumers must
  read the new flags (or the new `EventToolOutputTruncated` event,
  below) to detect truncation. Drops the unintended-defense head pattern
  surfaced by the security reviewer (head-keep accidentally defended
  against a different attack — see follow-up issue
  [#212](https://github.com/2389-research/tracker/issues/212) for the
  reserved routing-sentinel hardening that closes the new threat-model
  delta).

### Added

- **`EventToolOutputTruncated` activity event** ([#208](https://github.com/2389-research/tracker/issues/208) Tier 1).
  Emitted once per truncated stream after each tool node, with
  `TruncationDetail{Stream, Limit, CapturedBytes, DroppedBytes,
  TotalBytes}`. Written to `activity.jsonl` so `tracker diagnose`,
  `tracker.Audit`, and NDJSON consumers can detect truncation
  retrospectively. `tracker diagnose` surfaces a
  `SuggestionToolOutputTruncated` suggestion explaining the elision,
  pointing at `output_limit` as the escape hatch, and noting the
  tail-window preserves trailing routing markers by construction.

- **`EventConditionalFallthrough` activity event** ([#208](https://github.com/2389-research/tracker/issues/208) Tier 2).
  Fires when at least one conditional outgoing edge from a node was
  evaluated, all evaluated false, and routing fell through to a
  fallback (`label`, `suggested`, or `weight`). Carries the list of
  `ConditionEval{EdgeTo, Condition}` entries that missed. Does NOT
  fire on intentional all-unconditional routing — distinguishes
  "stated routing intent missed" from "fallback is the only option."
  `tracker diagnose` correlates this with `EventToolOutputTruncated`
  on the same node and surfaces a combined suggestion when both
  fire — the canonical diagnostic narrative for the #208 failure
  shape ("your routing marker may have been dropped").

- **Five follow-up issues filed for the broader hardening surface**
  ([#210](https://github.com/2389-research/tracker/issues/210) marker_grep
  primitive · [#211](https://github.com/2389-research/tracker/issues/211)
  validate-time lint for risky stdout-routing patterns ·
  [#212](https://github.com/2389-research/tracker/issues/212) `_TRACKER_ROUTE`
  reserved sentinel · [#213](https://github.com/2389-research/tracker/issues/213)
  activity.jsonl integrity ·
  [#214](https://github.com/2389-research/tracker/issues/214) property tests
  via `pgregory.net/rapid`). Each came out of the 6-expert design panel that
  reviewed the #208 proposed fixes.
## [0.26.0] - 2026-05-12

### Added

- **Native `.dipx` bundle support** (closes the `docs/requests/native-dipx-bundle-support.md` request from the pipelines team). Tracker now accepts content-addressed `.dipx` bundles (produced by `dippin pack`) anywhere it accepts a pipeline file: `tracker validate`, `tracker simulate`, `tracker run`, `tracker doctor`, and `tracker -r <runID>` resume. Pre-fix, tracker read the bundle's ZIP bytes as `.dip` source and failed with bogus `DIP001`/`DIP002` validation errors — the runtime didn't share dippin's understanding of the format, so the integrity guarantees, single-artifact distribution, and audit-trail provenance value of `.dipx` only landed at lint time. New `pipeline.LoadDipxBundle` opens the bundle via `dipx.Open` (SHA-256 verifies every file in `manifest.json` before any content reaches the parser), uses the bundle's pre-parsed `*ir.Workflow` directly (no re-parse of bundled sources), and bypasses the filesystem subgraph walker entirely since dipx already verifies ref closure + acyclicity on `Open`. The bundle's content-addressed identity (`sha256:<hex>`) is stamped onto every line of `activity.jsonl` (engine emissions, parallel/manager_loop emissions that bypass the engine's emit chokepoint, and agent/llm JSONL writes that bypass both — three composable layers so every line of audit output carries provenance), persisted into `checkpoint.json` for resume verification, and surfaced in `tracker list` (new `Bundle` column) and `tracker audit` (new `Bundle:` header line). Bundle identity is exposed on `tracker.Result.BundleIdentity` and `tracker.RunSummary.BundleIdentity` for embedded library callers. Resume against a `.dipx` strictly verifies the stored identity matches the one being resumed — mismatch aborts with both hashes shown so the operator can pick the right artifact; `--force-bundle-mismatch` is the escape hatch (loud warning to stderr). Bare-name resolution (`tracker build_product`) still resolves `.dip` first, then file, then built-in — `.dipx` is dispatched explicitly by extension on full paths. Because the identity is computed deterministically over manifest bytes and verified on every `Open`, a `tracker validate` pass on a CI bundle gives the same answer as the production run.

### Changed

- **dippin-lang dependency bumped v0.23.0 → v0.24.0** for the new `dipx` package (`Open`, `Bundle.Workflow`, `Bundle.Identity`). `PinnedDippinVersion` in `tracker_doctor.go` updated to match so `tracker doctor`'s version-mismatch check reflects the new pin.
- **`pipeline.LoadDipxBundle` now returns diagnostics instead of writing to `os.Stderr`.** The library API no longer prints to the process-global stderr; the signature gains a `[]validator.Diagnostic` return so embedded callers can route them through their own logger. CLI callers (`cmd/tracker/loadDipxPipeline`, `tracker doctor`'s bundle check) print to stderr as before. Mirrors the existing `pipeline.LoadDippinWorkflow` contract for the `.dip` path.

## [0.25.1] - 2026-05-11

### Changed

- **Gemini SSE parser coalesces split finish + usage chunks into a single
  `EventFinish`.** Follow-up polish to the earlier trailing-usage fix:
  when an upstream emits the finish reason and the `usageMetadata` in
  two separate chunks (the 2389 Bedrock Gateway does this; real Google
  can too), the parser now buffers the finish reason in
  `geminiStreamState.pendingFinish` instead of emitting it immediately.
  When the trailing usage chunk arrives, both are emitted together as
  one event. A `flushPendingFinish` helper on `*geminiStreamState`
  guarantees the buffered reason is emitted before every early-return
  path — clean stream exit, scanner error, and JSON parse error — so
  partial-failure streams still produce a terminal `EventFinish` ahead
  of the `EventError`, preserving the prior behavior for accumulator
  bookkeeping. The combined-chunk path also defensively clears
  `pendingFinish` to guard against a hypothetical split-then-combined
  upstream emitting a duplicate finish at stream end. Net effect: the
  `llm finish` trace line now prints exactly once per turn regardless of
  upstream chunking shape, fixing the duplicate-line cosmetic artifact
  called out in the Fixed entry below. Four new regression tests pin the
  behavior end to end (`TestAdapterStreamTrailingUsageChunkEmitsSingleFinish`
  for the split case; `TestAdapterStreamFinishWithoutUsageChunk` for the
  no-trailing-usage case; `TestAdapterStreamCombinedAfterSplitClearsPending`
  for the defensive pending-clear; `TestAdapterStreamParseErrorFlushesPendingFinish`
  for the parse-error flush ordering). Also extracts a `usageFromMeta`
  helper since the same `geminiUsageMeta` → `*llm.Usage` conversion now
  happens at three call sites.

- **Bedrock Gateway integration guide refreshed** for upstream gateway fixes
  [#4](https://github.com/2389-research/gateway/issues/4) and
  [#5](https://github.com/2389-research/gateway/issues/5) (closed
  2026-04-30). The gateway now accepts both Cloudflare AI Gateway native
  routing prefixes (`/anthropic`, `/openai`, `/google-ai-studio`,
  `/compat`) and Gemini's `/v1beta/models/...` paths, so tracker's
  `--gateway-url` flag works end-to-end against
  `https://bedrock-gateway.2389-research-inc.workers.dev` and
  `provider: gemini` is no longer broken. Smoke-tested with a
  single-agent dip pipeline: `provider: anthropic` and `provider: gemini`
  both completed against the live gateway. `docs/bedrock-gateway.md`
  rewritten to lead with the recommended `--gateway-url` recipe; the old
  "Why not `--gateway-url`?" section removed; the compatibility matrix
  flips Gemini to working; the "404 on every request" and "Gemini
  `/v1beta` 404" troubleshooting entries dropped. The `provider: openai`
  (Responses API) row stays as broken pending gateway
  [#3](https://github.com/2389-research/gateway/issues/3), which was
  reopened after we discovered it had been auto-closed by an unrelated
  commit's "Fix #3" wording referring to a bot-review item, not the
  GitHub issue.

### Fixed

- **Gemini token usage no longer reports 0 when the upstream emits
  `usageMetadata` as a standalone trailing SSE chunk.** Tracker's
  `llm/google/adapter.go` SSE parser bailed on any chunk with no
  `candidates` array, which dropped trailing usage-only chunks on the
  floor — so `StreamAccumulator` only saw the candidate chunks (with no
  usage attached) and the final `Usage{}` came out empty. Surfaced while
  smoke-testing tracker against the [2389 Bedrock Gateway](https://github.com/2389-research/gateway)
  where the gateway's `:streamGenerateContent?alt=sse` reply is three
  chunks: text → `finishReason:"STOP"` → `usageMetadata`. The accumulator
  contract already supports `processFinish` being called twice (first
  sets `finishReason`, second updates `usage` without overwriting
  reason), so the fix is a 10-line patch in `processSSELine`: when a
  candidate-less chunk carries `UsageMetadata`, emit a usage-only
  `EventFinish`. End-to-end verified against the live bedrock gateway —
  a single-agent `provider: gemini` smoke run now reports
  `1,408 in / 4 out` instead of `0 in / 0 out`, and tracker's
  per-provider cost rollup is correct (no double-counting because
  `AggregateUsage` folds per-node `SessionStats`, not per `TraceEvent`).
  Net visible artifact: the `llm finish` trace line now prints twice on
  affected gateways — first with `reason=stop` and no tokens, second
  with `tokens=N/N` and no reason — but the final accumulated state is
  correct. New regression test `TestAdapterStreamTrailingUsageChunk`
  pins the trailing-chunk case end-to-end through
  `StreamAccumulator.Response()`.

## [0.25.0] - 2026-05-05

### Added

- **Architect-side machinery for local codegen** (PR #198). New agent-tool primitive `TerminalTool` lets a tool flag itself as the terminal step of an agent session — the runtime breaks the loop the moment it succeeds (after the same turn's tool batch, but before the next LLM call), avoiding wasted post-dispatch turns. New `agent/tools/dispatch_sprints` reads a `{path, description}` JSONL plan and runs the per-sprint author+audit pipeline once per line via a deterministic in-tool loop with bounded retry+backoff for retryable provider errors (5xx / rate-limit / timeout / network); non-retryable errors bubble out so the agent can react. New `agent/tools/write_enriched_sprint` calls a mid-tier LLM (Sonnet by default) once per sprint with a 4-strategy SEARCH/REPLACE matcher (exact → indent-preserving → whitespace-insensitive → fuzzy with Levenshtein ratio ≥ 0.9), partial-apply semantics that distinguish `PATCHED-PARTIAL` from clean `PATCHED`, and a tolerant audit-verdict parser that handles `AUDIT-VERDICT:` anywhere in the first 10 non-empty lines (markdown decoration, leading prose, fence-wrapped output all tolerated). Companion `agent/tools/generate_code` calls a cheap/fast model (default `gpt-4o-mini`, override via `TRACKER_CODEGEN_MODEL`) to expand a contract into one or more files. All four tools land via env-gated registration in `pipeline/handlers/backend_native.go` keyed on `TRACKER_SPRINT_WRITER_MODEL` / `TRACKER_CODEGEN_MODEL`. Validated end-to-end on Notebook synthetic (41/41 pytest passing, ~$2, 28min) and NIFB architect-only (16 sprints, Pattern B autonomously, ~$5, 47min). Includes path-traversal guards (new `resolveUnderRoot` helper with symlink evaluation) covering both write paths and contract-file reads, and uniform reservation of the `Completer` interface across the agent and tools packages via a type alias to prevent silent divergence.

- **Self-healing JSON extraction cascade for declared writes** (PR #201). When an LLM responds with prose instead of valid JSON for a node with `writes:`, the runner now attempts: (1) direct JSON parse; (2) extraction of any ```...``` fenced block whose content parses as a JSON object — iterating fences via a strict-shape regex so a `text`/`bash` preamble doesn't block discovery of a later `json` fence and stray inline backticks in prose don't kick off extraction; (3) balanced-brace scan for the first top-level `{…}` span that parses as an object (handles prose with stray brace pairs around real JSON without picking the wrong span; `{` inside JSON-string values and inside `[…]` arrays are correctly skipped via state tracking); (4) single-key fallback to the raw response with a `writes_warning` so the pipeline survives. Multi-key writes still hard-fail since prose can't be distributed. The fallback is gated on "no extractable JSON found" — a model that returned valid JSON missing the declared key gets a hard contract failure with a specific error, not a silent fallback. Fallback values are capped at 8 KiB to keep large tool stdout out of `status.json` / `activity.jsonl` / checkpoints. Driven by an `analyze_spec` failure on the NIFB run where the agent wrote `.ai/spec_analysis.md` but responded "Done — …" in prose; the runner used to hard-fail on the first character of the response, now heals and surfaces a warning.

- **Bedrock Gateway integration guide** (PR #200). New `docs/bedrock-gateway.md` walks through pointing tracker at the [2389 Bedrock Gateway](https://github.com/2389-research/gateway) Cloudflare Worker — per-provider `*_BASE_URL` recipes, a provider compatibility matrix (anthropic and openai-compat work; openai's Responses API and gemini's `/v1beta` paths don't, with workarounds), authentication via Cloudflare AI Gateway tokens, and verification guidance pointing at the CF AI Gateway dashboard rather than `tracker doctor` (which doesn't echo the resolved base URL).

### Changed

- **`writes:` declarations are rejected when they collide with reserved key names** (PR #201). Two reserved sets: (a) the `tool_command` safe-key allowlist (`outcome`, `preferred_label`, `human_response`, `interview_answers`), exposed via the new `pipeline.IsToolCommandSafeCtxKey` accessor — letting a workflow declare `writes: outcome` would funnel LLM-controlled content into a reserved name and bypass the sanitization that keeps LLM output out of shell input; (b) the writes-signal keys (`writes_error`, `writes_warning`) — runtime observability that `tracker diagnose` and `when ctx.writes_error != ""` edges branch on; allowing a workflow to set them via writes would let an LLM spoof failure/healed signals. Collision rejection runs before any value is written and fails the node. No existing pipelines used these collisions.

### Fixed

- **`tracker doctor` provider probe restored to 16-token max output** (PR #199, mdagost). The probe had been using `maxTok := 1`, but OpenAI's Responses API requires `max_output_tokens >= 16` and returns HTTP 400 (`Invalid 'max_output_tokens': integer below minimum`) below that — breaking `tracker doctor` for OpenAI keys entirely.

## [0.24.2] - 2026-05-03

### Fixed

- **ACP `CreateTerminal` now validates commands against the built-in denylist and constrains `cwd` to the working directory** (PR #197). Previously an LLM-directed ACP agent could execute arbitrary commands via `CreateTerminal`, completely bypassing the denylist/allowlist that protects `tool_command`. Bare denylisted commands (e.g. `eval` with no args) are also blocked. Error code corrected to `-32602` (Invalid Params) matching `ReadTextFile`/`WriteTextFile`.
- **Claude Code backend kills subprocess process group on pipeline cancellation** (PR #197). Added `SysProcAttr.Setpgid`, `cmd.Cancel` (SIGKILL to process group), and `WaitDelay` to prevent orphaned `claude` subprocesses consuming API credits after ctrl-C or budget breach.
- **`TRACKER_PASS_API_KEYS` now requires `=1`** instead of any non-empty value (PR #197). Previously `TRACKER_PASS_API_KEYS=false` or `=0` silently leaked all API keys to the claude subprocess. `tracker doctor` env warning updated to match.
- **Engine fails on unknown outcome status instead of treating as success** (PR #197). The `default:` case in `handleOutcomeStatus` previously called `MarkCompleted`, silently promoting handler bugs to success. Now emits `EventStageFailed` and sets `OutcomeFail`.
- **Pipeline goroutine panic recovery** (PR #197). `runPipelineAsync` now has `defer/recover` so a handler panic produces a clean error instead of crashing the TUI without checkpoint save.
- **`PinnedDippinVersion` updated to `v0.23.0`** to match `go.mod` (PR #197). `tracker doctor` was telling users to install v0.21.0.
- **`DefaultModel` updated to `claude-sonnet-4-6`** (PR #197). Was still `claude-sonnet-4-5`.
- **Autopilot LLM calls now respect pipeline context cancellation** (PR #197). All call sites used `context.Background()` — pipeline cancellation had no effect on in-flight autopilot requests. New `ContextSetter` interface threads the pipeline context without changing the `LabeledFreeformInterviewer` contract.
- **Example `manager_loop_child.dip` updated for `steer.*` namespace** (PR #197). References `${ctx.steer.hint}` instead of the broken `${ctx.hint}` after PR #196's rename.
- **`escapeOsascript` now escapes newlines** to prevent injection in macOS notification strings (PR #197).
- **Removed stale comment in `human.go`** that incorrectly claimed CLAUDE.md was wrong about `questions_key` (PR #197).

### Changed

- **`stack.manager_loop` `steer_context` keys are now namespaced under `steer.*`** (closes #177). Previously a manager_loop's `steer_context: { outcome: "fail" }` injected a bare `outcome` key into the running child's `PipelineContext`, which collided with the four safe-allowlisted bare ctx keys (`outcome`, `preferred_label`, `human_response`, `interview_answers`) that `tool_command` variable expansion permits. The threat: today `steer_context` is static at `.dip` parse time so collisions are author-controlled, but if a future feature lets steer values come from LLM output an attacker-controlled value could reach a shell command via `${ctx.outcome}`. Fix is option B from the issue: a new `namespaceSteerKeys` helper in `pipeline/handlers/manager_loop.go` rewrites every parsed key with the `SteerContextKeyPrefix = "steer."` prefix before it lands in `cfg.steerKeys`, so the collision is impossible by construction — bare safe-allowlist keys stay reserved for legitimate node-level outcomes, steered values flow through `steer.*` and are blocked from tool_command expansion (the namespace isn't on the allowlist). The transform is idempotent (already-namespaced keys aren't double-prefixed) and applies uniformly via `parseManagerLoopConfig`. Authors who want to read steered values in prompts / conditions / `--max-cost` lookups now reference `${ctx.steer.<key>}`. **Behavior change:** any pipeline that today reads a steer-injected value via the bare-key form (e.g. `${ctx.hint}` after `steer_context: { hint: "..." }`) needs updating to `${ctx.steer.hint}`. Mixed-form input (`hint=a,steer.hint=b` in the same `steer_context`) is rejected at parse time with `ErrAmbiguousSteerKey` rather than picked nondeterministically by Go map iteration order. Five regression tests pin (a) bare keys get prefixed, (b) the transform is idempotent and nil-safe, (c) attempting to steer one of the four safe-allowlist keys (`outcome`, `preferred_label`, `human_response`, `interview_answers`) lands as `steer.<safekey>` so the bypass is closed end-to-end, and (d) the bare/prefixed collision case is rejected loudly.

## [0.24.1] - 2026-04-24

### Fixed

- **Claude Code backend now reports cache-token usage from the NDJSON result envelope** (closes #185 Track A). The Claude CLI already emits `cache_read_input_tokens` and `cache_creation_input_tokens` in its `result` NDJSON message, but `storeResult` was silently dropping them — so `llm.EstimateCost` priced every input token at the fresh rate. For the canonical heavy-cache workload (Sonnet 4.5 + CLAUDE.md injection on every turn with stable prompt caching, typically 60–90% cache-read by input token count) that resulted in a ~3× overcount on the input side of per-node cost. Fix: `ndjsonUsage` gains `CacheReadInputTokens` + `CacheCreationInputTokens` JSON fields; `storeResult` populates the matching `*int` pointers on `llm.Usage` when non-zero so `EstimateCost` prices cache reads at 10% and cache writes at 25% of the input rate (Anthropic pricing convention). `TotalTokens` stays fresh-input + output to match the convention in `llm/anthropic/translate_response.go` — cache tokens are tracked separately, priced independently, and deliberately kept out of the token total so `BudgetGuard`'s `--max-tokens` semantics stay consistent across backends. Two new regression tests pin the populated-from-NDJSON case and the back-compat case (no cache fields → nil pointers, unchanged total).

### Added

- **`TRACKER_ACP_CACHE_READ_RATIO` env var for ACP cost-estimate tuning** (closes #185 Track B). The ACP protocol doesn't report cache tokens and the tracker-side heuristic can't observe them, so estimated ACP input was priced entirely as fresh — conservative (never under-reports) but up to ~3× high for workloads where the bridge keeps a stable context cached. Setting `TRACKER_ACP_CACHE_READ_RATIO` to a value in `(0, 1]` tells `estimateACPUsage` what fraction of the estimated input tokens to route to `CacheReadTokens` (priced at 10% of the input rate) instead of `InputTokens`. Typical values: `0.5`–`0.8` for stable-context Claude workloads. Default (unset or out-of-range) keeps the conservative behavior. Out-of-range values log a one-time warning and are ignored. Seven regression tests pin the split math across unset, sub-1, exactly-1, negative, >1, and non-numeric inputs.
- **`--tool-denylist-add <glob>` CLI flag + `tool_denylist_add` graph attribute** (closes #168; completes the deferred `WorkflowDefaults.ToolDenylistAdd` adapter wiring from v0.24.0 #181). Operators and workflow authors can now extend the built-in tool-command denylist (eval, pipe-to-shell, curl|sh, etc.) with additional glob patterns for defense in depth — previously the only way to block a new pattern without forking tracker was to restrict via `--tool-allowlist`, which inverts the default. `CheckToolCommand` now takes an extra-deny-patterns arg that checks alongside the built-ins. Interaction rules: user-added patterns cannot remove any built-in, `--bypass-denylist` still disables everything (built-in + user-added — it's the all-or-nothing escape hatch), and user-added patterns are evaluated before the allowlist so a command must pass both gates. Plumbing mirrors the allowlist exactly: repeatable CLI flag with comma-separated value support, `handlers.GraphAttrToolDenylistAdd = "tool_denylist_add"` constant, `mergeToolDenylistAdd` union-with-dedup of CLI + graph patterns, adapter-side wiring from `ir.WorkflowDefaults.ToolDenylistAdd` into `graph.Attrs["tool_denylist_add"]`, `parseGraphCommaList` shared parser factored out so the allowlist and denylist-add paths can't drift on whitespace/trim semantics. Help text + preamble logging note the security posture (additive block for defense in depth; `--bypass-denylist` still disables).
- **Estimated-usage flag plumbed from ACP backend through trace → CLI → TUI → NDJSON** (closes #186). The `ACPUsageMarker` introduced in v0.24.0 was written into `llm.Usage.Raw` but had no downstream readers — `llm.Usage.Add` and `buildSessionStats` both dropped `Usage.Raw`, so the CLI summary, TUI header, and NDJSON cost events saw a single dollar figure with no way to distinguish heuristic ACP spend from metered native/claude-code spend. Fix: `pipeline.SessionStats` gains `Estimated bool` + `EstimateSource string`; `pipeline.ProviderUsage` and `pipeline.UsageSummary` gain `Estimated bool`; `pipeline.CostSnapshot` gains `Estimated bool`. `buildSessionStats` calls a new `extractEstimateMarker` helper to populate `Estimated`/`EstimateSource` from `Usage.Raw` before the value is lost. `Trace.AggregateUsage` OR-propagates the flag across sessions and child-usage rollups — a single estimated session taints both its per-provider bucket and the summary-level flag, so a mixed native+ACP run is correctly labeled as "not fully metered". Surfaces: CLI "Tokens by Provider" table suffixes estimated providers with `(estimated)` and renders total cost as `~$X.XXXX (estimated — heuristic spend on at least one provider)`; `printTotalTokens` now emits `~$X.XX usage` whenever any session was heuristic (not just the pre-existing Max-subscription-only case); TUI header's cost badge prefixes with `~` for estimated runs; NDJSON `cost_updated` and `budget_exceeded` events carry `CostSnapshot.Estimated`. Three new test suites cover the propagation — `TestBuildSessionStats_PropagatesACPEstimatedMarker` in transcript_test.go, `TestTraceAggregateUsage_EstimatedPropagation` in trace_test.go (4 sub-tests), and `TestPrintTotalTokens_*` in cmd/tracker (3 tests). Not in scope (per the issue): changes to `llm.Usage.Add`'s `Raw` handling — the flag is now carried by `SessionStats` forward; `Usage.Raw` remains an implementation detail only read by `extractEstimateMarker` at the single point where `agent.SessionResult` is consumed.

## [0.24.0] - 2026-04-24

### Added

- **ACP estimator counts reasoning chunks and tool-call payloads** (closes #184). Previously `estimateACPUsage` only saw the collected assistant text (`handler.textParts`), so multi-turn tool-heavy sessions systematically under-reported usage — often by 10–100× for the canonical coding-agent workload (extended-thinking models, repeated tool loops). `acpClientHandler` now tracks three additional rune counters advanced at event time: `reasoningRunes` (advanced by `handleThoughtChunk`), `toolArgRunes` (advanced by `handleToolCallStart` from the JSON-formatted `RawInput`), and `toolResultRunes` (advanced by `handleToolCallUpdate` on completed or failed status from the tool's content + `RawOutput`). Counters are `int` — we store sums, not the underlying text — so memory cost is O(1) per channel regardless of output volume. `estimateACPUsage` folds them in: reasoning + tool-args contribute to `Usage.OutputTokens` (matching how providers price extended thinking today), tool-results contribute to `Usage.InputTokens` (the bridge re-sends tool output as next-turn input context), and reasoning additionally populates `Usage.ReasoningTokens` for future catalog-level per-reasoning pricing. The remaining intrinsic undercount — bridge-injected system prompt + tool-schema definitions — is documented in `docs/architecture/backends.md` and requires a bridge-specific `Meta` extension we don't have.
- **ACP backend surfaces approximate per-prompt token usage** (closes #167). The Agent Client Protocol spec (github.com/coder/acp-go-sdk v0.6.x) has no usage surface — `PromptResponse` carries only `StopReason`+`Meta`, and no `SessionUpdate` subtype reports tokens — so ACP-backed nodes previously returned `SessionResult.Usage` zero-valued. `CodergenHandler.trackExternalBackendUsage` routes ACP usage to `llm.TokenTracker.AddUsage("acp", ..., model)` (the model arg is new this release — see the `claude-code`/`acp` Provider-wiring bullet below). `estimateACPUsage` synthesizes `llm.Usage` from rune counts (UTF-8 aware via `unicode/utf8`; `ceil(runes/4)` applied per side) and populates `EstimatedCost` via `llm.EstimateCost`. The estimator's channel coverage is described in full in the #184 entry above; the initial cut counted only the assistant text stream and the PR #189 follow-up extended it to reasoning + tool-call argument/result payloads. Remaining intrinsic undercount: the bridge's own injected system prompt + tool schemas are invisible to the heuristic (they never flow through `cfg.Prompt`/`cfg.SystemPrompt`). A one-time log line per `ACPBackend` instance announces that ACP token/cost numbers are estimates. `--max-tokens` now enforces against ACP sessions; `--max-cost` enforces when `cfg.Model` is a catalog-known ID (see `EstimateCost` warning below). `Usage.Raw` is tagged with `ACPUsageMarker{Estimated:true, Source:"acp-chars-heuristic", Ratio:4}` for consumers that inspect `SessionResult.Usage` directly, but `llm.Usage.Add` and `pipeline/handlers/transcript.go:buildSessionStats` both drop `Usage.Raw`, so the marker is currently write-only from the trace/CLI/TUI perspective — plumbing an explicit "estimated" flag through `SessionStats`/`ProviderUsage`/the TUI header is tracked as a follow-up.
- **`Provider` field now set on `SessionResult` for `claude-code` and `acp` backends.** Previously `backend_claudecode_ndjson.storeResult` and `buildACPResult` left `SessionResult.Provider` empty, which caused `pipeline.Trace.AggregateUsage` to bucket their usage under the `"unknown"` provider in per-provider rollups and CLI summaries. Set to `"claude-code"` / `"acp"` respectively, matching what `trackExternalBackendUsage` already uses as the `TokenTracker` provider key. Dashboards and library consumers reading `EngineResult.Usage.ProviderTotals` will now see a populated `"claude-code"` / `"acp"` bucket instead of everything collapsing into `"unknown"`.
- **`trackExternalBackendUsage` now threads `cfg.Model` into `TokenTracker.AddUsage`** for the `claude-code` and `acp` backends. Previously the model arg was omitted, so `TokenTracker.CostByProvider`'s resolver fell back to `graph.Attrs["llm_model"]` (often empty for workflows that set models per-node) and priced at $0. As a result, library consumers reading `tracker.Result.Cost.ByProvider["claude-code"|"acp"]` saw `$0.00` even when the session computed a nonzero `EstimatedCost`, and `BudgetGuard`'s `--max-cost` ceiling was silently non-binding for those backends. Both paths now price correctly against the model the node actually ran under.
- **`llm.EstimateCost` logs a one-time warning per unknown model** when `GetModelInfo` returns nil and usage is non-zero. Previously returned `$0` silently, which violates the project's "never silently swallow errors" rule (CLAUDE.md) and hid the real consequence: `--max-cost` ceilings can't apply to usage priced under a model that isn't in the catalog. The warning names the unknown model once and spells out the budget implication.
- **Built-in example pipelines for `stack.manager_loop`** (closes #175). `examples/manager_loop_demo.dip` + `examples/subgraphs/manager_loop_child.dip` exercise the full `subgraph_ref` + poll interval + steering path against a real child pipeline. Both grade A via `dippin doctor`, and the Makefile doctor target runs them so adapter-path regressions on the new v0.22.0 IR attrs trip CI instead of silently rotting.
- **Diagnostic warning when both unprefixed + legacy `manager.*` attrs are set** on the same manager_loop node (closes #176). Surfaces accidental shadowing (author migrates some attrs to the v0.22.0 unprefixed contract but leaves the legacy form in place) without changing the unprefixed-wins precedence.
- **`warnUnknownStackChildKeys` diagnostic** on `stop_condition` and `steer_condition` expressions (closes #176). Scans for `stack.child.<word>` references and warns when the subkey isn't one of the three tracker actually publishes (`status`, `cycles`, `exit_status`). Catches typos that would silently evaluate to empty.

### Changed

- **dippin-lang dependency bumped v0.22.0 → v0.23.0**. Upstream ships [DIP28 tool-safety defaults](https://github.com/2389-research/dippin-lang/releases/tag/v0.23.0): `ir.WorkflowDefaults` now exposes `ToolCommandsAllow` and `ToolDenylistAdd` fields so `.dip` authors can declare tool-safety constraints at the workflow level instead of reaching for DOT or the library API. `extractWorkflowDefaults` in `pipeline/dippin_adapter.go` wires `WorkflowDefaults.ToolCommandsAllow` → `graph.Attrs["tool_commands_allow"]` (the consumer side has been ready since #164). Closes the adapter-side follow-up noted in v0.23.0's own #164 entry. `ToolDenylistAdd` wiring is deferred until the matching `--tool-denylist-add` CLI flag lands (#168).
- **Docs relocated under `docs/architecture/`** (closes #165). `docs/pipeline-context-flow.md` → `docs/architecture/context-flow.md` and `docs/manager-loop.md` → `docs/architecture/handlers/manager-loop.md`. Every inbound link in `README.md`, `ARCHITECTURE.md`, `CLAUDE.md`, `CHANGELOG.md`, and the `docs/architecture/` tree is updated; the `handlers.md` "tracked in #165 for a later PR" placeholder is removed and `architecture/README.md`'s "may move under `architecture/` in a later PR" note is retired.

### Fixed

- **`stack.manager_loop` nodes no longer bypass `--max-tokens` / `--max-cost` budgets** (closes #188). Same shape of bug as #183 / PR #187 fixed for the subgraph handler: `ManagerLoopHandler.Execute` was constructing its child engine without `WithBudgetGuard` + `WithBaselineUsage`, and the handler's `Outcome` returned no `ChildUsage`. Operator-configured token and cost ceilings were therefore silently non-binding for any work nested in a manager_loop supervisor — the canonical place where long-running token piles form, since manager_loop is specifically designed for cycle-heavy async supervision (Attractor spec 4.11). Fix mirrors PR #187: `Execute` now reads `pipeline.ChildRunContextFromContext(ctx)` and threads the parent's `BudgetGuard` + baseline usage into the child engine, and `handleChildResult` sets `Outcome.ChildUsage = result.Usage` on every return path (success, fail, budget-exceeded). A child-side `OutcomeBudgetExceeded` is mapped to parent `OutcomeSuccess` (with ChildUsage attached) — the same strict-failure-edges avoidance reasoning as the subgraph fix. Three new regression tests mirror the subgraph suite's coverage: usage rollup into parent `ProviderTotals`, delayed parent-halt after the manager_loop overspends, and mid-loop child-guard halt via baseline + partial trace exceeding the ceiling.
- **Subgraph nodes no longer bypass `--max-tokens` / `--max-cost` budgets** (closes #183). Pre-fix, a pipeline author could place cost-intensive nodes inside a subgraph and both the token and cost ceilings became silently non-binding: the child `pipeline.Engine` was constructed without `WithBudgetGuard`, so its between-node checks were no-ops; and `SubgraphHandler.Execute` returned an `Outcome` with no usage rollup, so the parent trace's `AggregateUsage` missed all child spend, preventing the parent's guard from firing either. Fix: (a) `Outcome` and `TraceEntry` gain a new `ChildUsage *UsageSummary` field; `Trace.AggregateUsage` folds it into both the running totals and per-provider buckets so parent-level rollups see child spend; (b) the engine stashes its `BudgetGuard` plus a snapshot of already-consumed `UsageSummary` on `ctx` via `ChildRunContextFromContext` (only when a guard is configured — no overhead for unbudgeted runs), so handlers that launch child runs can propagate them; (c) the engine gains `WithBaselineUsage(*UsageSummary)`, which folds an external baseline into the child's `checkBudgetAfterEmit` snapshot — child guards now evaluate `parent-consumed + child-trace` against the limits, matching the operator's intent; (d) `SubgraphHandler.Execute` wires its child engine with `WithBudgetGuard` + `WithBaselineUsage` from the ctx, and returns `Outcome.ChildUsage = result.Usage` regardless of child outcome. A child-side `OutcomeBudgetExceeded` is propagated to the parent as `OutcomeSuccess` with child usage attached so the parent's own guard fires on the next between-node check (returning `OutcomeFail` here would trip the strict-failure-edges rule before the budget check could run). Four regression tests pin the three enforcement paths (parent-level rollup, late parent-halt after subgraph overspends, mid-subgraph child halt via baseline) and a two-level-nested case. Not yet addressed: mid-stream enforcement inside a single `Prompt()` call — the guard still fires only between nodes; and `manager_loop` handler has the same shape and likely needs the same treatment (filing as a follow-up).
- **CLAUDE.md `questions_key` default matches code** (closes #163). CLAUDE.md § Interview mode now accurately states `questions_key` defaults to `interview_questions` with `last_response` as a read-time fallback inside `resolveAgentOutput`. Previously claimed `last_response` as the primary default, which contradicted `resolveInterviewKeys` in `pipeline/handlers/human.go`. The drift-note block in `docs/architecture/handlers/human.md` flagging this mismatch is removed.
- **"Escalation" terminology reconciled across docs** (closes #166). CLAUDE.md § Claude Code backend no longer lists `escalate` as a pipeline outcome (actual outcomes: `success`, `fail`, `retry`, plus engine-level `budget_exceeded`) and cross-links to `docs/architecture/engine.md#escalate` for the routing-convention framing. The outcome table in `context-flow.md` is updated to match. This completes the audit started in `engine.md:370` which already had the canonical "not a distinct outcome status" framing.
- **`steer_context` keys with `:` rejected at adapter time** (closes #171). Dippin-lang's block-form formatter writes entries as `key: value`, so a colon in a `steer_context` key breaks `.dip → IR → .dip` round-trip; the upstream parser drops such keys with a diagnostic. `flattenSteerContext` in `pipeline/dippin_adapter.go` now returns `ErrInvalidSteerContextKey` so authors fail loudly at graph-build time instead of silently losing keys downstream.
- **`manager_loop` nodes with nil `ir.ManagerLoopConfig` fail at graph-build time** (closes #174). `convertNode` previously let a nil Config flow through `extractNodeAttrs` as a no-op, producing a graph node without `subgraph_ref` that only surfaced at Execute-time as a vague "subgraph not found" error. Returns `ErrMissingManagerLoopCfg` instead. Scoped to `manager_loop` only; same pattern may extend to other kinds in follow-ups.
- **Adapter rejects Parsed-only conditions that format to parenthesized expressions**. The pipeline edge evaluator tokenizes on plain `strings.Split("||")` / `strings.Split("&&")` and does not support parens — `a || (b && c)` silently mis-evaluates as unknown variables with empty-string results. `convertEdge` now returns `ErrParenthesizedParsedCondition` at adapter time so authors get a hard error up front; workaround is to populate `Condition.Raw` with a flat form (`a=1 || b=2 || c=3`) or simplify the Parsed tree to not emit parens.

## [0.23.0] - 2026-04-22

### Fixed

- **`formatManagerLoopConditionExpr` now emits `&&` / `||` instead of English `and` / `or`** (PR #170 round-2 review; closes part of #172). The formatter is called when an `ir.Condition` has only `Parsed` populated (Raw empty), producing the text that flows into `pipeline.EvaluateCondition`. The evaluator only recognizes Go-style boolean operators, so a Parsed-only fallback was silently mis-evaluated as a single opaque clause. Programmatically-built IR workflows that didn't populate `Raw` are now correctly evaluated. `CondNot` continues to emit `not ` (the evaluator's native negation). New test `TestFormatManagerLoopCondition_EvaluatorCompatibility` pins the formatter→evaluator round-trip for `CondAnd`, `CondOr`, and `CondNot`.
- **`managerAttr` uses comma-ok lookup** so an explicit empty string on the unprefixed key wins over a non-empty legacy `manager.*` value (closes #173). The previous zero-value check (`if v := attrs[key]; v != ""`) silently fell through to the legacy prefix, letting authors accidentally resurrect values they thought they had cleared. New test `TestManagerAttr_EmptyStringPrecedence` pins all four combinations (explicit empty, missing, legacy-only, unprefixed-wins).
- **`parseManagerLoopConfig` distinguishes "empty" from "invalid" `steer_context`** (PR #170 round-2 review). When `steer_condition` is set and `steer_context` parses to zero entries, the error now reports "steer_context %q is invalid" with the raw value if it was non-empty, and "steer_context is empty — nothing to inject" only when truly unset.
- **`tool_commands_allow` graph attribute is now wired into the tool handler allowlist** (closes #164). CLAUDE.md documented this path ("`--tool-allowlist` CLI flag or `tool_commands_allow` graph attr"), but the graph-attr side was never plumbed. `registerToolHandler` now reads `graph.Attrs["tool_commands_allow"]` (comma-separated glob patterns, whitespace tolerant), unions it with the CLI-supplied `--tool-allowlist` patterns, and passes the combined list to `NewToolHandlerWithConfig`. Authors can set the attr via DOT (`graph [tool_commands_allow="git *,make *"]`) or programmatically on `Graph.Attrs`; denylist-wins invariant is preserved (a graph attr of `*` does NOT unblock `eval` or `curl | sh`). Dippin-lang IR does not yet expose this field — `.dip` authors must use DOT or the library API until upstream ships `ir.WorkflowDefaults.ToolCommandsAllow`.

### Added

- **`ir.NodeManagerLoop` adapter support + dippin-lang v0.22.0 bump** (closes #162). `.dip` authors can now declare `stack.manager_loop` supervisors directly via the new IR kind. `pipeline/dippin_adapter.go` maps `ir.NodeManagerLoop` → `shape=house` → `handler=stack.manager_loop` and flattens `ir.ManagerLoopConfig` into the six unprefixed DOT attrs the handler consumes: `subgraph_ref`, `poll_interval`, `max_cycles`, `stop_condition`, `steer_condition`, `steer_context`. `steer_context` uses canonical sorted `k=v,k=v` with percent-encoding for the three reserved chars (`,` → `%2C`, `=` → `%3D`, `%` → `%25`) — mirrors dippin-lang v0.22.0 `export.flattenSteerContext` exactly so DOT round-trips (adapter ↔ dippin-lang migrator) stay lossless. When a manager_loop is the workflow's Start or Exit, `ensureStartExitNodes` overrides the shape to `Mdiamond`/`Msquare` but the handler (`stack.manager_loop`) and flat attrs are preserved so the supervisor still executes. The `ManagerLoopHandler` now accepts both the unprefixed v0.22.0 contract names and the legacy `manager.*` prefixed variants for backward compatibility; unprefixed wins when both are set. `parseSteerContext` percent-decodes reserved chars so lossless round-trips complete through the handler. Semantic note: `PollInterval == 0` and `MaxCycles == 0` in the IR degrade to tracker's handler defaults (45s / 1000) rather than the IR-documented "event-driven" / "unbounded" modes; tracker has no such modes today. Partial steering configs (`steer_condition` without `steer_context`, or vice versa) are now rejected at parse time — previously one half of the pair would silently render the supervisor inert.
- **`--bypass-denylist`, `--tool-allowlist`, `--max-output-limit` CLI flags for tool command sandboxing.** The underlying denylist, allowlist, and per-stream output ceiling were already enforced by `pipeline/handlers/tool_safety.go` and `ToolHandlerConfig`, but only via node-attr and library APIs — the CLI paths were missing. `--bypass-denylist` (bool, default `false`) disables the built-in denylist and prints a loud stderr warning on startup; use only in sandboxed environments where dangerous patterns (eval, pipe-to-shell, curl|sh) are intentional. `--tool-allowlist <pattern>` is repeatable and accepts comma-separated glob patterns; every tool command statement must match at least one allowlist entry when the flag is set. Allowlist entries are additive with any `tool_commands_allow` graph attr and never override the denylist. `--max-output-limit <bytes>` sets the hard ceiling (default 10MB) applied to per-node `output_limit:` attrs. Node-attr and graph-attr paths remain unchanged; these flags are additive CLI surface.

## [0.22.0] - 2026-04-22

### Added

- **Typed `NodeConfig` accessors on `*pipeline.Node`** (closes #142, #143, #144; partial #19). New methods `AgentConfig(graphAttrs)`, `ToolConfig()`, `HumanConfig()`, `ParallelConfig()`, and `RetryConfig(graphAttrs)` return typed structs parsed from `Node.Attrs` with the graph-default-then-node-override merge centralized. Numeric parse failures are lenient (zero-value, no panic) to preserve existing permissive behavior. Three-state booleans (e.g. `ReflectOnError`, `VerifyAfterEdit`, `PlanBeforeExecute`, `CacheToolResults`) expose companion `*Set` flags so callers can distinguish "explicitly configured" from "absent".

### Changed

- **Codergen handler now consumes `AgentNodeConfig`** instead of calling 8 separate `apply*` methods that each re-parsed `Node.Attrs` directly. Graph→node override resolution happens once in the accessor; `buildConfig` just copies typed fields into `agent.SessionConfig`. Replaces `applyModelProvider`, `applySessionLimits`, `applyReasoningEffort`, `applyResponseFormat`, `applyCacheAndCompaction`, `applyReflectOnError`, `applyVerifyConfig`, and `applyPlanningConfig` with a single typed consumer. No behavior change; existing codergen tests pass unchanged.
- **`Engine.maxRetries` uses the typed `RetryConfig` accessor** instead of duplicating `strconv.Atoi` over `node.Attrs["max_retries"]` → `graph.Attrs["default_max_retry"]`. The fallback default (3) is unchanged.
- **Human, tool, and parallel handlers now consume typed configs** (closes #145; finishes #19). `human.go` (12 → 3 `node.Attrs[...]` reads), `tool.go` (4 → 2), and `parallel.go` (5 → 0) route through `HumanConfig()`, `ToolConfig()`, and `ParallelConfig()` accessors. The remaining direct reads are semantically distinct: `tool.parseTimeout` / `parseOutputLimit` return errors on malformed values that the silent-default accessor can't express, and the three `human.go` holdouts (`default` vs `default_choice` disambiguation) each have an inline comment explaining why the typed accessor's unified `DefaultChoice` can't be used in that specific call site. `parseBranchOverrides` in `parallel.go` still receives the full `Attrs` map by design because it scans for a `branch.N.*` key prefix rather than specific fields.
- **`HumanNodeConfig.DefaultChoice`** now resolves `default_choice` first, then falls back to `default` — centralizes a two-key lookup that was duplicated across the human handler.
- **`ToolNodeConfig` gains `Timeout time.Duration`**; **`ParallelNodeConfig` gains `JoinID string`, `MaxConcurrency int`, `BranchTimeout time.Duration`** so the remaining tool and parallel reads can go through the typed accessor.
- **Tool node `timeout` attribute now errors when the tool node executes if set to a zero or negative duration** (closes #151). This is a behavior change. Previously such values reached `context.WithTimeout` and caused immediate cancellation with a confusing "command timed out" error; `ToolHandler.parseTimeout` now returns `node %q has non-positive timeout %q: must be > 0` instead. Validation runs inside `ToolHandler.Execute` (before the command is dispatched), not at workflow load time. Pipelines that wrote `timeout: "0"` (unlikely but possible) will now error when the run reaches that tool node — configure a positive duration or omit the attr to use the handler default.

### Tooling & verification

- **`tracker-swebench analyze <results-dir>` subcommand** (closes #141). Bulk-triage tool for completed SWE-bench runs: reads `predictions.jsonl`, `logs/*.log`, and the optional empty-patch diagnostic files from PR #150, then emits a structured report covering (1) overall resolved/unresolved/empty/error counts with percentages, (2) per-repo breakdown matching the #116 baseline table, (3) top-10 empty-patch instances with termination reason and final-message snippets from #139 diagnostics, (4) top-10 longest unresolved instances sorted by turns and elapsed time, and (5) error class distribution consuming the setup/patch/harness split from #140. Auto-detects a SWE-bench evaluator JSON report (`resolved_ids` field) to distinguish resolved from unresolved; gracefully degrades to "patched but unverified" classification when no evaluator report is present. Gracefully degrades on missing empty-patch diagnostics with a one-line note pointing to the PR #150 runtime. `--json` emits the structured `AnalyzeReport` for downstream tools. Pure artifact analysis — does not require access to the SWE-bench dataset.

## [0.21.0] - 2026-04-21

### Added

- **Declarative `writes:` / `reads:` unified structured output** (closes #85). Agent, human, and tool nodes can now declare the keys they produce and consume. Declared writes are extracted from handler output into the pipeline context and validated — missing required fields fail the node. `reads:` pins fidelity for the keys a node consumes so downstream nodes see consistent data. New helpers: `pipeline/context_writes.go`, `pipeline/handlers/declared_writes.go`. Replaces node-type-specific workarounds previously needed to thread typed outputs through.
- **`tracker.SimulateGraph(ctx, graph)`** (closes #108) — graph-in variant of `Simulate` that accepts a pre-parsed `*pipeline.Graph` and returns a `SimulateReport`. Lets callers that already parsed the pipeline (CLI flows that also run `ValidateSource`, tooling that builds a graph programmatically) avoid a second parse. `Simulate(ctx, source)` is now a thin wrapper over `parsePipelineSource` + `SimulateGraph`; signature and behavior unchanged.
- **Repository localization pre-processing** (agent, closes #95): optional pre-processing phase that scans the working directory for files relevant to the task prompt and injects a structured context block before the first LLM turn. Pure text analysis + filesystem scan — zero LLM calls. Opt-in via `SessionConfig.Localize` (default `false`). Extracts file paths, camelCase/snake_case identifiers, quoted phrases, and error-line excerpts from the prompt; capped at 10 files / ~2KB injected context with 5-line snippets. Reduces wasted turns on `glob`/`grep` for repository-level tasks.
- **Agent episodic memory across retries/resumes** (closes #96): native codergen sessions now record a structured per-tool episode log (`tool`, args, success/fail, summary), publish `episode_summary` and rolling `episode_summaries` context keys at session end, and inject prior summaries into subsequent retry/resume attempts so the model can avoid repeating failed approaches.
- **Plan-before-execute phase** (agent, closes #97): optional single planning LLM call before the main execution loop. Opt-in via `SessionConfig.PlanBeforeExecute` (default `false`) or codergen node attrs (`plan_before_execute: "true"` or `plan: "true"`). The generated plan is retained in conversation context for subsequent execution turns.
- **Library API godoc, stability policy, and runnable examples** (closes #110). Package-level `doc.go` now documents pre-1.0 API stability expectations; README gains a stability callout; `tracker_examples_test.go` ships runnable `ExampleDiagnose` / `ExampleAudit` / `ExampleDoctor` examples that double as godoc content.
- **Test coverage close-out for `Diagnose` / `Audit` / `Doctor`** (closes #107). Covers `DiagnoseMostRecent`, `MostRecentRunID`, `ResolveRunDir` no-match path, corrupted `status.json` warning, `Audit` error paths (missing / malformed / empty run dir), `Doctor` warnings sentinel, and `checkArtifactDirs` non-ENOENT stat errors.

### Changed

- **`tracker simulate` output is now deterministic** (closes #111). Graph-level attributes in the simulate header are now sorted alphabetically; orphan/unreachable nodes in the node table are appended in sorted order. Previously both depended on Go's random map iteration order, producing different diffs on each run.
- **`MostRecentRunID` no longer writes to `os.Stderr`** from library paths (#107 follow-up). Parse warnings now route through `DiagnoseConfig.LogWriter` so library callers aren't surprised by stray stderr.

### Fixed

- **`tracker simulate` now parses the pipeline source exactly once** (closes #108). Previously `runSimulateCmd` parsed twice — once for the validation-warnings section, again inside `tracker.Simulate`. That risked a TOCTOU mismatch between the two views, duplicated dippin-lang parser side effects (lint warnings printed twice), and burned extra CPU on large `.dip` files. The CLI now reads the source once, calls `tracker.ValidateSource` for `{Graph, Errors, Warnings}`, and hands the same graph to `tracker.SimulateGraph`. CLI stdout is byte-identical to before; only the duplicated parser-logging lines are gone.
- **Cost accounting and reporting are now consistent across runtime and CLI summaries** (closes #128):
  - CLI run summaries now read token/cost totals from `EngineResult.Usage` (trace aggregate) instead of `TokenTracker.TotalUsage().EstimatedCost`, so cost is shown correctly.
  - Repair turns now apply the same `EstimateCost` compensation path used by normal turns when providers omit `EstimatedCost`.
  - OpenAI SSE `response.completed` now preserves `ReasoningTokens` in finish usage events.
  - Gemini adapter now falls back to the requested model when `modelVersion` is absent in API responses.
  - Trace usage aggregation now attributes missing providers to `unknown` instead of dropping those sessions from per-provider totals.
  - External backend usage tracking now records sessions with non-zero input/output tokens even when `TotalTokens` is zero.

## [0.20.0] - 2026-04-21

### Added

- **`stack.manager_loop` handler — async child-pipeline supervision** (PR #126, Attractor spec 4.11). A supervisor node that launches a child pipeline in a goroutine, polls at a configurable interval, and optionally steers the running child by injecting context mid-execution. New attributes: `subgraph_ref`, `manager.poll_interval`, `manager.max_cycles`, `manager.stop_condition`, `manager.steer_condition`, `manager.steer_context`. Exposes `stack.child.status` / `stack.child.cycles` / `stack.child.exit_status` to parent context. Emits `EventStageStarted` on launch, `EventManagerCycleTick` per poll cycle, and `EventStageCompleted` / `EventStageFailed` on terminal outcomes (success, child fail, child crash, max_cycles exceeded, cancellation, stop/steer condition invalid). Bounded `childJoinGrace` (30 s) protects against non-context-aware child handlers hanging the manager. See `docs/architecture/handlers/manager-loop.md`.
- **Engine steering channel** (PR #126): new `pipeline.WithSteeringChan(chan map[string]string)` engine option. Between node executions, the engine drains the channel and merges updates into the run's `PipelineContext`. Used by `manager_loop` to inject context into running children; available to any supervisor. Non-blocking drain; nil channel is a no-op.
- **`PipelineContext.MergeWithoutDirty`** (PR #126): writes updates without marking keys as dirty, so externally-injected values never leak into any node's per-node scope. Used by the engine's steering drain so injected keys stay in the global/bare namespace.
- **Accurate cost estimation via catalog + cache token pricing** (PRs #127, #128): `EstimateCost` now resolves prices through the model catalog (`GetModelInfo`) instead of a duplicated hardcoded map. Adds cache token pricing: cache reads at 10% of input rate, cache writes at 25%. `TokenTracker` now records the observed model per provider (`AddUsage` takes an optional model arg, normalized through the catalog to match `WrapComplete`) so per-provider cost estimates use the right rate sheet instead of a global fallback.
- **Model catalog April 2026 refresh** (PR #128): adds `claude-opus-4-7`, `gpt-5.4-mini` / `gpt-5.4-nano`, `gpt-4.1` family, `o3`, `o4-mini`, GA Gemini 2.5 models, and `gemini-3.1-pro-preview` (replaces the shut-down `gemini-3-pro-preview`). Fixes `claude-opus-4-6` pricing (was incorrectly $15/$75; now $5/$25). Context windows for Sonnet/Opus 4.6 bumped to 1M. `claude-sonnet` / `claude-opus` aliases now point at the latest 4.7 entries. `claude-haiku-4-5`, `gpt-4o`, and `gpt-4o-mini` added (they were in the old pricing map but not the catalog).
- **`docs/architecture/handlers/manager-loop.md`**: user-facing documentation for the manager-loop handler — lifecycle diagram, configuration reference, context outputs, event semantics, steering contract, and tuning guidance.

### Fixed

- **ACP path validation rejects `..` path segments before symlink resolution** (PR #126, security hardening). Previously, a symlink pointing outside the work dir plus a `..` in the target path could escape the sandbox: symlink resolution occurred before the check, and `..` in the resolved path was not filtered. `validatePathInWorkDir` now splits on both `/` and `\` so Windows paths are also protected.
- **Manager loop: poll timer vs. child-completion race** (PR #126 review): when `pollTimer.C` and `resultCh` are both ready, Go's `select` is nondeterministic. The timer path could trigger `max_cycles` failure even though the child had already finished. The timer case now does a non-blocking drain of `resultCh` first and dispatches to the child-result handler if the child is done.
- **Manager loop: crash path always returns a non-nil error** (PR #126 review). If the child goroutine delivered neither a result nor an error, the handler synthesizes `"manager_loop: child exited with no result and no error"` so callers never see `(OutcomeFail, nil)`.
- **Manager loop: config validation now hard-fails on malformed values** (PR #126 review). `manager.poll_interval` and `manager.max_cycles` with invalid or non-positive values now error at parse time instead of silently falling back to defaults (previously: `time.ParseDuration` error swallowed, zero/negative values ignored).
- **Manager loop: `EvaluateCondition` errors surface for both `stop_condition` and `steer_condition`** (PR #126 review). A malformed expression now fails the loop with a clear error plus an `EventStageFailed` emission, instead of being treated as "never match" until `max_cycles`.
- **Manager loop: emit `EventStageFailed` on context cancellation and condition-parse errors** (PR #126 review). Parity with other terminal failure paths (max_cycles, child fail, child crash) so the TUI surfaces every failure mode.
- **Manager loop: `handleChildResult` returns `OutcomeFail` on child failure** (PR #126 review). Handler-level outcome values must be from the handler set (`success`/`fail`/`retry`); engine-level statuses like `OutcomeBudgetExceeded` would have fallen through the outcome switch and been silently treated as success. The real child status remains available via `pctx.Set("stack.child.exit_status", ...)`.

### Tooling & verification

- **`tracker-swebench` now captures the active provider base-URL override** in `run_meta.json` (`BaseURLOverride`). Derived from `${PROVIDER}_BASE_URL` with hyphens normalized to underscores, so `--provider openai-compat` maps to `OPENAI_COMPAT_BASE_URL` consistently with `ResolveProviderBaseURL`. Useful for reproducing SWE-bench runs that routed through a Cloudflare AI Gateway or custom endpoint.

## [0.19.0] - 2026-04-20

### Added

- **Library API hardening for v1.0** (#102, #103, #104, #106, #109):
  - Typed enum-like strings for `CheckStatus` and `SuggestionKind` so consumers can switch-exhaust. Existing constants (`SuggestionRetryPattern`, etc.) retain their underlying string values.
  - `tracker.WithVersionInfo(version, commit)` functional option replaces the CLI-only `DoctorConfig.TrackerVersion` / `TrackerCommit` fields.
  - `DiagnoseConfig.LogWriter` / `AuditConfig.LogWriter` — optional `io.Writer` for non-fatal parse warnings. Nil is treated as `io.Discard` so library callers no longer see stray warnings on `os.Stderr`. The `tracker` CLI sets this to `io.Discard` for user-facing commands. `Doctor` has no warnings to suppress so it deliberately does not carry a `LogWriter` field.
  - `Doctor`, `Diagnose`, `DiagnoseMostRecent`, `Audit`, `Simulate` now accept `context.Context`, honored by provider probes and binary version lookups. `getBinaryVersion` now uses `exec.CommandContext` with a 5-second timeout, matching `getDippinVersion`.
  - Provider probe error bodies are now sanitized (API keys and bearer tokens stripped) before they land in `CheckDetail.Message`.
  - `NDJSON` handler closures (pipeline, agent, LLM trace) now `recover()` from panics in the underlying writer so a misbehaving sink cannot crash the caller goroutine. Panic suppression is per-`NDJSONWriter` instance (not package-level), so one misbehaving sink cannot silence unrelated writers in the same process.
  - `Diagnose` now streams `activity.jsonl` with `bufio.Scanner` instead of `os.ReadFile` → `strings.Split`, matching `LoadActivityLog` and avoiding a memory spike on large runs. Scanner errors (1 MB line-length overflow, I/O) and `ctx.Err()` now propagate out of `Diagnose` as a real error — partial reports are never returned as success, so automation with deadlines can distinguish complete from truncated analysis.
- **Workflow params via `${params.*}` with CLI/library overrides** (closes #81): top-level Dippin `vars` now map to graph attrs under `params.<key>`, making them available in agent prompts, tool commands, and edge conditions through `${params.key}` interpolation. Added repeatable `--param key=value` on the CLI plus `tracker.Config.Params` for library callers; overrides hard-fail on unknown keys at startup and run summaries print effective overridden params. New lint rules DIP120 (undeclared `${params.*}` reference) and DIP121 (declared but unused var).
- **Per-human-gate timeout / timeout_action in `.dip`** (closes #112): the dippin-lang v0.21.0 IR exposes `HumanConfig.Timeout` and `HumanConfig.TimeoutAction`; the adapter copies them into `node.Attrs["timeout"]` / `node.Attrs["timeout_action"]` where `pipeline/handlers/human.go` already consumed them. The `examples/human_gate_test_suite.dip` Makefile lint skip is removed.
- **Workflow-level budget ceilings from `.dip`** (closes #67): dippin-lang v0.21.0 adds `WorkflowDefaults.MaxTotalTokens`, `WorkflowDefaults.MaxCostCents`, and `WorkflowDefaults.MaxWallTime`. The adapter now maps them to `graph.Attrs["max_total_tokens"]` / `["max_cost_cents"]` / `["max_wall_time"]`, and `tracker.ResolveBudgetLimits` uses them as a fallback when `Config.Budget` and the matching `--max-*` CLI flags are zero. Explicit config values still win. Wired through both the library engine builder and the CLI's console/TUI engine builders.
- **TUI pre-populates subgraph children in the sidebar** (closes #118): subgraph reference nodes previously appeared as opaque single rows until child `stage_started` events arrived. `buildNodeList` now accepts the `subgraphs` map and recursively flattens child graphs with prefixed IDs (`Parent/Child/...`), preserving user-set labels and parallel/fan-in flags. Lazy insertion remains as a fallback with a cycle guard for self-referential subgraph maps.
- **Agent quality-of-life improvements from SWE-bench work**:
  - **Turn-budget checkpoints**: optional guidance messages injected at configurable fractions of the turn budget (50%, 75%) to reduce thrashing on hard instances.
  - **Two-phase verify-after-edit**: focused test first, broad regression test second, with a configurable repair retry budget. Models the pattern top SWE-bench agents use.
  - **Tool polish**: `grep` gets context lines, noise-dir filtering, and truncated-match count; `read` gets `offset`/`limit` for paged access; `edit` shows nearby context on a miss.
  - **Process safety**: tool subprocess groups are killed after the shell command completes, preventing orphan zombies on timeouts.
  - **SWE-bench harness**: agent event logging + transcript capture; checkpoint and verify config threaded into `agent-runner`.
  - **Config defaults promoted**: `DefaultConfig()` now uses `MaxTokens: 16384`, auto-continue on truncation, and `LoopDetectionThreshold: 4` — values measured effective in SWE-bench Lite (59.0% → 70.3% baseline shift).
  - New CLI flag `--artifact-dir` overrides the node state directory.

### Changed

- **dippin-lang dependency bumped from `v0.20.0` → `v0.21.0`.** Picks up three upstream fixes tracked as dippin-lang#18/#20/#21 (PRs #22/#23) plus release issue #25. `PinnedDippinVersion` constant updated to match. Closes tracker#75 transitively — dippin lint now recognizes `${ctx.node.<id>.*}` scoped reads as valid without tracker-side changes.
- **BREAKING** (library):
  - `tracker.Doctor(cfg)` → `tracker.Doctor(ctx, cfg, opts...)`.
  - `tracker.Diagnose(runDir)` → `tracker.Diagnose(ctx, runDir, opts...)`.
  - `tracker.DiagnoseMostRecent(workdir)` → `tracker.DiagnoseMostRecent(ctx, workdir, opts...)`.
  - `tracker.Audit(runDir)` → `tracker.Audit(ctx, runDir)`. (No config struct — Audit emits no suppressible warnings. Use `ListRuns` + `AuditConfig{LogWriter}` for bulk enumeration.)
  - `tracker.Simulate(source)` → `tracker.Simulate(ctx, source)`.
  - `tracker.ListRuns(workdir)` now accepts optional `...AuditConfig`.
  - `tracker.NDJSONEvent` → `tracker.StreamEvent`. Wire-format JSON tags unchanged.
  - `NDJSONWriter.Write` now returns `error` so callers can detect a broken stream. First failure is still logged to `os.Stderr` once (unchanged behavior); subsequent failures are surfaced via the return value.
  - `DoctorConfig.TrackerVersion` and `DoctorConfig.TrackerCommit` removed — use `tracker.WithVersionInfo(version, commit)` instead.
  - `CheckResult.Status` and `CheckDetail.Status` are now typed as `tracker.CheckStatus` (underlying string). Untyped string literal comparisons (`status == "ok"`) keep working.
  - `Suggestion.Kind` is now typed as `tracker.SuggestionKind` (underlying string).
- `tracker diagnose` suggestion order is now deterministic (alphabetical by node ID). Previously suggestions printed in Go map-iteration order, which varied between runs.

### Fixed

- **OpenAI Responses API: `function_call_output` and `function_call` items now always serialize required fields** (closes #114). Previously the shared `openaiInput` struct used `omitempty` on every field, so a tool returning an empty-string result produced `{"type":"function_call_output","call_id":"..."}` with no `output` field, and a no-argument tool call produced `function_call` with no `arguments`. OpenAI's endpoint tolerated this, but OpenRouter's strict Zod validator rejected the requests with `invalid_prompt` / `invalid_union` errors, symptomatic on GLM, Qwen, and Kimi via OpenRouter. Fixed by replacing the `omitempty`-tagged single struct with a `MarshalJSON` method that emits only fields valid per item type, with required fields always present. Reported by @Nopik.

## [0.18.0] - 2026-04-17

### Added

- **CLI↔library feature parity — Phase 1 (NDJSON) + Phase 2** (#76, PR #101). Four CLI commands (`diagnose`, `audit`, `doctor`, `simulate`) and the NDJSON event writer are now public library APIs. Library consumers can reuse the CLI's behavior without shelling to a binary and parsing printed output.
  - `tracker.NewNDJSONWriter(io.Writer)` — public NDJSON event writer producing the same wire format as `tracker --json`. Factory methods `PipelineHandler`, `AgentHandler`, `TraceObserver` return handlers that plug into `Config.EventHandler`, `Config.AgentEvents`, and the LLM trace hook. Closes Phase 1.
  - `tracker.Diagnose(runDir)` / `tracker.DiagnoseMostRecent(workDir)` — structured `*DiagnoseReport` with node failures, budget halt, and typed suggestions (`Kind: "retry_pattern" | "escalate_limit" | "no_output" | "shell_command" | "go_test" | "suspicious_timing" | "budget"`).
  - `tracker.Audit(runDir)` — structured `*AuditReport` with timeline, retries, errors, and recommendations.
  - `tracker.ListRuns(workDir)` — sorted `[]RunSummary` for enumerating past runs (newest first).
  - `tracker.Doctor(cfg)` — structured `*DoctorReport` for preflight health checks. `ProbeProviders` defaults to false; set true to make real API calls for auth verification. `CheckDetail.Status` has four values: `"ok"`, `"warn"`, `"error"`, and `"hint"` (informational sub-items such as optional providers not configured).
  - `tracker.PinnedDippinVersion` — exported constant exposing the dippin-lang version pinned in `go.mod`.
  - `tracker.Simulate(source)` — structured `*SimulateReport` with nodes, edges, execution plan, graph attributes, and unreachable-node list.
  - `tracker.ResolveRunDir(workDir, runID)` / `tracker.MostRecentRunID(workDir)` — exposed run-directory resolution helpers.
  - `tracker.ActivityEntry` / `tracker.LoadActivityLog(runDir)` / `tracker.ParseActivityLine(line)` / `tracker.SortActivityByTime(entries)` — shared activity.jsonl parsing used by CLI and library.

- **`WithExtraHeaders` option for Anthropic and OpenAI adapters**: injects custom HTTP headers (e.g., `cf-aig-token`) for gateway auth. Used by the swebench harness to forward `CF_AIG_TOKEN` from the host through the container to the agent-runner.

### Fixed

- `classifyStatus` now correctly returns `"fail"` for budget-halted runs (runs with a `budget_exceeded` activity event were previously mis-classified as `"success"`).
- `NDJSONWriter.AgentHandler` now preserves the original `agent.Event.Timestamp` instead of re-stamping with `time.Now()`, preventing event reordering in the NDJSON stream.
- `simBFSNodeOrder` now sorts orphan nodes by ID before appending, making `SimulateReport.Nodes` ordering deterministic.
- `ResolveRunDir` now always returns an absolute path via `filepath.Abs`, matching its documented contract.
- `MostRecentRunID` no longer writes to `os.Stderr` from a library function; invalid checkpoint directories are silently skipped.
- `checkWorkdirLib` now correctly propagates `warn` details to the section-level `Status` field.
- `checkProvidersLib` now propagates individual provider `error` details to the section-level `Status` (was always `"ok"` when any provider was configured).
- `getDippinVersion` now uses `exec.CommandContext` with a 5-second timeout to prevent hangs on unresponsive dippin binaries.
- `PinnedDippinVersion` constant updated to `v0.20.0` to match the `go.mod` requirement.
- `checkPipelineFileLib` no longer warns when the pipeline file has a `.dot` extension (both `.dip` and `.dot` are valid input formats).
- Fixed ineffectual assignment to `suffix` in `cmd/tracker/doctor.go` `maybeFixGitignore`.
- `checkDiskSpaceLib` moved to platform-specific files (`tracker_doctor_unix.go` / `tracker_doctor_windows.go`) to avoid a Windows build failure from `syscall.Statfs`.
- `enrichFromEntryNF` and `updateFailureTimingNF` now guard against zero timestamps to prevent incorrect duration calculations in `DiagnoseReport`.
- `claude-sonnet-4-6` added to the LLM model catalog — the model was in `pricing.go` but missing from `catalog.go`, causing `GetModelInfo` to return nil and cost reporting to show `$0.00` for the swebench harness default model.
- ACP backend: `validatePathInWorkDir` now resolves symlinks on both `path` and `workDir`. On macOS `/var` is a symlink to `/private/var`, which was causing path validation to reject files inside `t.TempDir()`.

### Changed

- `cmd/tracker/diagnose.go`, `audit.go`, `doctor.go`, `simulate.go` are now thin printers over the new library APIs. CLI stdout and `--json` wire format are byte-identical. Closes Phase 2 of #76.
- `dippin-lang` dependency bumped from `v0.19.1` → `v0.20.0`. CI installs the matching CLI version (was stale at `v0.10.0`). `examples/human_gate_test_suite.dip` renamed `default_choice:` → `default:` to match the IR field. The file is temporarily skipped from `make lint` because v0.20.0's stricter parser rejects `timeout:` / `timeout_action:` on human nodes — tracker supports those attrs at the node level but dippin-lang's `HumanConfig` IR doesn't expose them yet. Tracked upstream at dippin-lang#18.

- **Structured reflection prompt on tool failure** (issue #93): when a tool call returns an error, the agent session now automatically injects a user-role reflection message before the next LLM turn. The prompt asks the model to identify what went wrong, what assumption was incorrect, and what minimal change will fix it — matching the pattern used by top SWE-bench agents (~10-15% recovery improvement). The feature is enabled by default (`ReflectOnError: true` in `DefaultConfig()`) and capped at three consecutive reflection turns to prevent infinite loops; the counter resets after any clean (no-error) turn. Pipeline authors can opt individual nodes out via `reflect_on_error: false` in their `.dip` file.
- **Verify-after-edit loop with auto-test** (closes #94): agent sessions can now automatically run tests after any turn that includes file-edit tool calls (`write`, `edit`, `apply_patch`, `notebook_edit`). Modelled on top SWE-bench agent behaviour (~15-20% improvement on benchmark), this transparent inner loop catches regressions before the LLM moves on.
  - `SessionConfig.VerifyAfterEdit bool` — opt-in flag (default: false).
  - `SessionConfig.VerifyCommand string` — explicit command; if empty, auto-detection runs: `go.mod` → `go test ./...`, `Cargo.toml` → `cargo test`, `package.json` → `npm test`, `Makefile` with `test:` target → `make test`, `pytest.ini`/`pyproject.toml[tool.pytest]` → `pytest`.
  - `SessionConfig.MaxVerifyRetries int` — max verify→repair cycles per edit turn (default: 2). After exhaustion the session proceeds without blocking.
  - Repair turns do NOT count toward `MaxTurns` — they are a transparent sub-loop.
  - Verification output is capped at 4 KB (tail kept — most relevant errors appear at the end).
  - Pipeline nodes wire the feature via `verify_after_edit`, `verify_command`, and `max_verify_retries` node attributes. `verify_command` can also be set at graph level as a default for all nodes.
  - New file `agent/verify.go`; 8 new tests in `agent/verify_test.go` and `agent/session_test.go`.

### Tooling & verification

- **SWE-bench harness (`cmd/tracker-swebench`)**: a new orchestrator binary that evaluates tracker's agent against the SWE-bench dataset. Includes a Dockerfile and build script for the base image, container lifecycle management with SIGTERM handling and orphan cleanup, dataset JSONL parsing, results writer with resumability, container resource limits (CPU/memory) and `--platform` pinning, secure `--env-file` for API keys (replacing `-e` flags), instance-ID validation + scoped container names, integration test for the dataset-to-results pipeline, and an in-container `agent-runner` binary that captures all changes via `git diff` (including new files).

## [0.17.0] - 2026-04-16

### Added

- **Library API for workflow catalog and resolution** (partial #76 — Phase 1): library consumers can now list, open, and resolve built-in workflows without shelling out to the CLI.
  - `tracker.Workflows() []WorkflowInfo` returns every embedded workflow sorted by name.
  - `tracker.LookupWorkflow(name) (WorkflowInfo, bool)` looks up a single built-in by bare name.
  - `tracker.OpenWorkflow(name) ([]byte, WorkflowInfo, error)` returns the raw `.dip` source for a built-in.
  - `tracker.ResolveSource(name, workDir) (source, WorkflowInfo, error)` mirrors the CLI's bare-name resolution — filesystem first, then embedded — and returns the actual source bytes.
  - `tracker.ResolveCheckpoint(workDir, runID) (path, error)` resolves a run ID (or unique prefix) to its `checkpoint.json` path under `.tracker/runs/<runID>/`.
  - `tracker.Config.ResumeRunID` lets library consumers set `cfg.ResumeRunID = "abc123"` and `NewEngine` resolves it to `CheckpointDir` automatically — equivalent to the CLI's `-r/--resume` flag. An explicit `CheckpointDir` on the same config still wins as a manual override.
  - Embedded workflow files moved from `cmd/tracker/workflows/` to top-level `workflows/` so they can be shared by both the tracker library and the CLI binary. The CLI continues to embed them via thin wrappers over the library functions.

- **`ExportBundle(runDir, outPath string) error` library API and `--export-bundle` CLI flag** (issue #77, Layer 2): after a run completes, `ExportBundle` calls `git bundle create <outPath> --all` against the artifact run directory to produce a single portable `.bundle` file capturing every commit and tag (including `checkpoint/*` tags) produced by `WithGitArtifacts`. The bundle can be cloned on any machine with `git clone <bundle>` and inspected with `git log`. `Result.ArtifactRunDir` is now populated when `Config.ArtifactDir` is set, giving callers a direct path to the run directory. `Result.BundlePath` is available for callers that populate it after calling `ExportBundle`. The CLI `--export-bundle <path>` flag invokes `ExportBundle` as a post-run step; failures print a warning and do not affect the run's exit code. No new dependencies — implemented with `os/exec`.
- **`WithGitArtifacts(bool)` engine option** (issue #77, Layer 1): when enabled alongside `WithArtifactDir`, the artifact run directory is initialized as a (non-bare) git repository at run start and a commit is created after every terminal-outcome node — including success, fail, retry-exhausted, goal-gate fallback, and goal-gate unsatisfied paths. Commits carry a structured message (`node(<id>): <handler> outcome=<status>`) plus duration, edge, and token/cost metadata. `git log` gives a human-readable audit trail of execution order. Successful node advances also create lightweight checkpoint tags (`checkpoint/<runID>/<nodeID>`) enabling future replay support. On checkpoint resume, `Init()` detects an existing HEAD and skips the "run started" commit so replay doesn't add noise. All git operations are best-effort — git failures emit `EventWarning` events and do not crash the engine. Requires `git` in PATH; silently no-ops if `artifactDir` is unset or git is missing.

### Fixed

- **`tracker doctor` robustness fixes** (PR #83 review round 2):
  - Writability probes now use `os.CreateTemp` instead of fixed filenames (`.tracker_test_write`, `.tracker_write_probe`) — probes can't collide with real user files and are always cleaned up.
  - `checkProviders` no longer emits ✗ lines for unconfigured providers when at least one provider is already configured. Missing providers are shown as an informational hint line (e.g. "not configured: OpenAI, Gemini (optional)"). The ✗ lines appear only when zero providers are configured.
  - `checkGitignore` parses the `.gitignore` file line-by-line with exact (trimmed, slash-stripped) comparison instead of `strings.Contains` to prevent false positives (`runsheet` → `runs`, `my.tracker.bak` → `.tracker`).
  - Removed spurious `TRACKER_ARTIFACT_DIR` check — that env var is not wired into any CLI code path; checking it was misleading.
  - Disk space threshold confirmed at 10 GB (was already correct in code and CHANGELOG; the initial PR description saying 100 MB was wrong and has been corrected).
  - `resolveProviderBaseURL` in `doctor.go` was a duplicate of the canonical function. The duplicate is removed; `doctor.go` now calls the exported `tracker.ResolveProviderBaseURL`. The Gemini gateway suffix is corrected to `/google-ai-studio` (was `/gemini`).
  - `parseDoctorFlags` now validates `--backend` against the allowed set (`native`, `claude-code`, `acp`), consistent with `parseRunFlags`.

- **Per-node backend selection now overrides global `--backend` flag** (issue #70): A node with `backend: native` always uses the native LLM client even when `--backend claude-code` is set globally, enabling mixed-backend pipelines (e.g. some nodes on claude-code subscription, others on OpenAI native API). The `selectBackend` priority is now documented: per-node attr > global flag > default native. The registry also registers the CodergenHandler when per-node backend attrs are present in the graph, even if the global default is native and no `--backend` flag is passed. Error messages for missing native client when using `--backend claude-code` now include actionable guidance.
- **Start/exit node handler overwrite broadened fix**: `ensureStartExitNodes` previously checked only the `prompt` attribute to decide whether to preserve a node's handler, which meant tool nodes (`tool_command`) and human nodes (`mode`) designated as start/exit would still have their handlers silently overwritten. The helper now bases the decision on the resolved `Handler` field: any handler other than `codergen` is always preserved; only a bare `codergen` node with no `prompt` gets the passthrough. This fixes cases like `parallel` with `parallel_targets`, `parallel.fan_in` with `fan_in_sources`, `conditional`, `subgraph`, `stack.manager_loop`, and `wait.human` nodes used as start/exit. Closes #69.

### Added

- **Cloudflare AI Gateway support** (`TRACKER_GATEWAY_URL` env var, `--gateway-url` CLI flag): set one gateway root URL and tracker routes every provider through Cloudflare's AI Gateway — Anthropic, OpenAI, Gemini, OpenAI-compat — avoiding 429 rate limits and enabling gateway-side analytics, caching, and model routing. The new `ResolveProviderBaseURL(provider)` helper resolves the per-provider base URL with priority `<PROVIDER>_BASE_URL` > `TRACKER_GATEWAY_URL` + provider suffix > empty (SDK default), so per-provider env var overrides still work. Closes #64.
- **`tracker doctor` comprehensive preflight checks** (closes #61): `tracker doctor` now runs a structured series of checks with clear pass/warn/fail status, actionable fix messages, and documented exit codes (0=all pass, 1=any failure, 2=warnings only). New checks include:
  - Per-provider API key validation with format hints (key prefix, length)
  - `--probe` flag for live auth validation (makes a minimal 1-token API call per configured provider; offline-safe by default). The probe adapters honor `<PROVIDER>_BASE_URL` env vars (and `TRACKER_GATEWAY_URL`) so probing through a Cloudflare gateway works.
  - `dippin` binary version detection; `checkVersionCompat` compares the installed CLI's major.minor against the `go.mod`-pinned version (`v0.18.0`) and warns on divergence.
  - `.ai/` subdirectory writability check (note: `TRACKER_ARTIFACT_DIR` env var is not checked — it is not wired into the CLI and was removed to avoid misleading output)
  - Disk space warning (warn if < 10 GB free — threshold confirmed in code; the initial PR description that said 100 MB was incorrect)
  - `.gitignore` check for `.tracker/`, `runs/`, and `.ai/` entries (line-by-line exact match — no more false positives from substrings like `runsheet`)
  - Environment variable warnings for dangerous override keys (`TRACKER_PASS_ENV`, `TRACKER_PASS_API_KEYS`)
  - `--backend claude-code` awareness: hard-fails (exit 1) if the `claude` CLI is not found; without `--backend` the missing binary is a warning only.
  - `tracker doctor [pipeline.dip]`: optional positional arg validates the pipeline file with full lint (same as `tracker validate`)
  - Human-readable composite result lines per check group (providers, binaries, dirs)
  - `-w/--workdir` and `--backend` flags on `tracker doctor` so `tracker -w /path doctor` and `tracker --backend claude-code doctor` work as expected.
  - OpenAI-Compat provider now has a real `--probe` implementation (previously silently skipped).
  - Probe default models updated to current catalog entries: Anthropic → `claude-haiku-4-5`, Gemini → `gemini-2.0-flash`.
  - Exit code 2 is emitted when doctor finishes with warnings but no hard failures (was always 0). `DoctorWarningsError` sentinel returned from `runDoctorWithConfig`; `main.go` maps it to `os.Exit(2)`.

- **Webhook-based human gates for headless execution** (Closes #63, Closes #86): new `tracker.Config.WebhookGate` library field and matching CLI flags wire a `WebhookInterviewer` that POSTs gate prompts to a user-configured webhook URL and blocks on a callback. The interviewer starts a local HTTP server on a configurable address, tracks pending gates by UUID with per-gate shared-secret tokens (`X-Tracker-Gate-Token`) to authenticate inbound callbacks (mismatches return 401), supports a per-gate timeout with configurable action (`fail` / `success`), optional `Authorization` header for outbound requests, server-side HTTP timeouts (`ReadHeaderTimeout` 10s / `ReadTimeout` 30s / `WriteTimeout` 30s / `IdleTimeout` 60s), 64 KB callback body cap via `http.MaxBytesReader`, wildcard-address rewrite (`0.0.0.0` / `[::]` → `127.0.0.1`) so the outbound payload carries a dialable callback URL, and an explicit `Cancel()` that closes the server and unblocks pending gates. Implements both `FreeformInterviewer` and `LabeledFreeformInterviewer` so it drops into existing pipeline flows unchanged. CLI flags added: `--webhook-url` (required to enable), `--gate-callback-addr` (default `:8789`), `--gate-timeout` (default `10m`), `--gate-timeout-action` (`fail`/`success`), `--webhook-auth` (outbound `Authorization` header). Mutual exclusion with `--autopilot` and `--auto-approve` is enforced at parse time. Validation rejects invalid `--gate-timeout-action` values at parse time.
- **Per-node context scoping** (`PipelineContext.ScopeToNode`): after each node's handler completes, the engine copies every key written during that node's execution into a `node.<nodeID>.<key>` namespace. Downstream nodes can read `node.MyAgent.last_response` to get a specific upstream node's output without being affected by later writes to the bare `last_response` key. Bare keys retain their last-writer-wins global semantics for full backward compatibility. New convenience method `GetScoped(nodeID, key)`. Closes #32.
- `pipeline.ContextKeyNodePrefix` constant (`"node."`), the namespace prefix for per-node scoped keys.

- `Result.Cost` on the library API with per-provider rollup (`map[string]llm.ProviderCost`) and `TotalUSD`. Populated from the `llm.TokenTracker` middleware and priced via `llm.EstimateCost`. Closes #62.
- `pipeline.BudgetGuard` enforcing `MaxTotalTokens`, `MaxCostCents`, and `MaxWallTime` limits. Halts the run with `pipeline.OutcomeBudgetExceeded` when any dimension trips. Closes #17.
- New `tracker.Config.Budget` field (type `pipeline.BudgetLimits`) for library consumers.
- New CLI flags on `tracker run`: `--max-tokens`, `--max-cost` (cents), `--max-wall-time`.
- New pipeline events `cost_updated` (streaming per-node cost snapshots) and `budget_exceeded` (fired on halt). Both carry a `CostSnapshot` payload with `TotalTokens`, `TotalCostUSD`, `ProviderTotals`, and `WallElapsed`.
- `tracker diagnose` surfaces a "Budget halt detected" section when a run halts on budget.
- `UsageSummary.ProviderTotals` (per-provider token and cost rollup) on `pipeline.Trace.AggregateUsage()` output.

### Notes

- Reading budget limits from `.dip` workflow attrs is blocked on dippin-lang IR support; tracked in #67.

## [0.16.4] - 2026-04-09

### Fixed

- **Turn-limit exhaustion treated as success**: Agents that exhausted their turn limit (or entered a tool call loop) were silently treated as `OutcomeSuccess`, allowing pipelines to advance past nodes that wrote zero files. Now returns `OutcomeFail` so the engine routes through explicit `when ctx.outcome = fail` edges (or stops via strict-failure-edge when no failure edge exists).
- **Loop detection produces distinct diagnostic**: `turn_limit_msg` context key now distinguishes "agent entered tool call loop" from "agent exhausted turn limit" for clearer `tracker diagnose` output.

### Added

- **`ContextKeyTurnLimitMsg` constant**: New `pipeline.ContextKeyTurnLimitMsg` context key for turn-limit and loop-detection diagnostics. Added to `reservedContextKeys()` for linter recognition.
- **Turn-limit and loop-detection tests**: `TestCodergenHandlerMaxTurnsExhaustedIsFail`, `TestCodergenHandlerMaxTurnsWithAutoStatusSuccess`, `TestCodergenHandlerMaxTurnsWithAutoStatusFail`, `TestCodergenHandlerLoopDetectedMessage`.

## [0.16.3] - 2026-04-06

### Fixed

- **Thinking signature dropped in streaming**: The Anthropic SSE handler now captures `signature_delta` events. Previously, thinking block signatures were silently lost during streaming, causing multi-turn sessions with extended thinking (Opus 4.6) to crash with `messages.N.content: Input should be a valid list` when the API rejected the signature-less thinking block on the next turn.
- **Redacted thinking blocks dropped in streaming**: The SSE handler now captures `redacted_thinking` content blocks and round-trips them through the `StreamAccumulator`. Previously, these opaque blocks were silently dropped, breaking conversation continuity.
- **Nil message content serialized as `null`**: `translateMessage` now initializes content as an empty slice so JSON serializes to `[]` instead of `null` when all content parts are skipped.

## [0.16.2] - 2026-04-05

### Added

- **Comprehensive human gate test suite**: `examples/human_gate_test_suite.dip` exercises all 4 gate modes (choice, yes_no, freeform, interview) plus timeout, default_choice, ctx.outcome routing, hybrid freeform, and interview cancel. 100 simulated paths, all reaching Exit.
- **Backend selection precedence test**: Verifies node attr overrides global `--backend` CLI flag.

### Changed

- **dippin-lang v0.18.0**: Updated from v0.17.0. Adds `flatten` package for inlining subgraph refs into a single flat workflow.

### Fixed

- **human_gate_showcase.dip**: EchoFreeform agent no longer asks follow-up questions that conflict with the next gate's choices.

## [0.16.1] - 2026-04-04

### Fixed

- **`mode: yes_no` human gate outcome mapping**: Yes now returns `OutcomeSuccess`, No returns `OutcomeFail`. Previously, `yes_no` fell through to choice mode which always returned `OutcomeSuccess` regardless of selection, causing `ctx.outcome = fail` conditions to never match. Pipelines using `mode: yes_no` with `ctx.outcome` edge conditions now route correctly.

### Added

- **`executeYesNo` handler**: Dedicated handler for `mode: yes_no` human gates. Presents fixed "Yes"/"No" choices and maps selection to outcome status. Comprehensive test coverage for all four human gate modes (choice, yes_no, freeform, interview).

## [0.16.0] - 2026-04-04

### Added

- **ACP (Agent Client Protocol) backend**: Third execution backend alongside native and claude-code. Spawns ACP-compatible coding agents as subprocesses via JSON-RPC 2.0 over stdio using `github.com/coder/acp-go-sdk`. Per-node selection via `backend: acp` + `acp_agent` params in .dip files, global override via `--backend acp` CLI flag.
- **ACP agent routing**: Provider-based binary mapping (`anthropic` → `claude-agent-acp`, `openai` → `codex-acp`, `gemini` → `gemini --acp`). The `acp_agent` node attribute overrides provider-based selection.
- **ACP model bridging**: `mapModelToBridge` maps tracker model names (e.g. `claude-sonnet-4-6`) to bridge model IDs via substring matching against `NewSession` advertised models.
- **ACP environment scoping**: API keys and base URLs stripped from subprocess environment by default so agents use native auth (subscription/OAuth). Override with `TRACKER_PASS_API_KEYS=1`.
  - _[Editor's note, 2026-10-05: superseded in 0.17.0 by commit `6f8ff7b` (2026-04-14), which flipped the ACP default to full environment passthrough and replaced the switch with an opt-in `TRACKER_STRIP_ACP_KEYS=1` (strips eleven provider key / base-URL names). That change was never recorded here. `TRACKER_PASS_API_KEYS` applies to the claude-code backend only.]_
- **ACP terminal management**: Full `CreateTerminal`, `TerminalOutput`, `KillTerminalCommand`, `ReleaseTerminal` implementation with process group isolation (`Setpgid`) and goroutine-safe output buffering.
- **ACP file operations**: `ReadTextFile` and `WriteTextFile` handlers scoped to the node's working directory.
- **`ACPConfig` type**: Backend-specific config carrying explicit agent binary name, extracted from `params.acp_agent` in .dip files.
- **`--backend acp` CLI flag**: Routes all agent nodes through ACP without per-node attrs.

### Fixed

- **ACP data race on empty response check**: `handler.mu` now locked before reading `textParts`/`toolCount` after prompt completes.
- **ACP terminal output data race**: Replaced `bytes.Buffer` with `syncBuffer` (mutex-protected writer) for subprocess stdout/stderr.
- **ACP protocol version validation**: `InitializeResponse.ProtocolVersion` checked against `ProtocolVersionNumber` with warning on mismatch.
- **ACP empty Cwd fallback**: `os.Getwd()` used when `WorkingDir` is empty, preventing ACP SDK validation failure.
- **ACP process kill safety**: `Pid > 0` guard before `syscall.Kill(-pid, SIGKILL)` at all 3 call sites to prevent killing pid 0 process group.
- **`TRACKER_PASS_API_KEYS` truthiness**: Changed from `!= ""` to `== "1"` so `"false"` and `"0"` correctly strip keys.

## [0.15.0] - 2026-04-03

### Added

- **Per-node response context keys**: Codergen and human handlers now write `response.<nodeID>` alongside `last_response`/`human_response`, enabling downstream nodes to reference specific upstream outputs instead of only the most recent. (#24)
- **Parallel concurrency limits**: `max_concurrency` attr on parallel nodes limits concurrent branch goroutines via semaphore. Context-aware acquisition aborts on cancellation. (#27)
- **Parallel branch timeout**: `branch_timeout` attr on parallel nodes sets per-branch context deadline. Slow branches fail without blocking fan-in. (#27)
- **Human gate timeout**: `timeout` attr on human nodes with `timeout_action` (default/fail) and `default_choice` fallback. Applied to freeform, choice, and interview modes. (#30)
- **Edge adjacency indexes**: `OutgoingEdges`/`IncomingEdges` now use O(1) map lookup via adjacency indexes built by `AddEdge`, with O(E) fallback for graphs built without `AddEdge`. Returns defensive copies. (#31)
- **Format constants**: `FormatDip` and `FormatDOT` typed constants for pipeline format identification. (#9)
- **Pipeline package documentation**: `pipeline/doc.go` with package overview and dual-format documentation. (#12)

### Fixed

- **P0: Goal-gate infinite fallback loop**: `FallbackTaken` guard persisted in checkpoint prevents one-shot fallback/escalation from looping. Separate fallback routing path in `handleExitNode` doesn't increment retry counts. (#15)
- **P0: Parallel branch context loss on fan-in**: `PipelineContext.DiffFrom()` captures side effects from parallel branches. (#20)
- **Adapter nil pointer guards**: Nil checks for IR nodes, edges, and all 6 pointer config types in `extractNodeAttrs`. Also guards in `synthesizeImplicitEdges` and `buildFanInSourceMap`. (#38)
- **Adapter sentinel errors**: `ErrNilWorkflow`, `ErrMissingStart`, `ErrMissingExit`, `ErrUnknownNodeKind`, `ErrUnknownConfig` with `%w` wrapping for `errors.Is` support. (#33)
- **Deterministic map iteration**: `extractSubgraphAttrs` and `serializeStylesheet` sort keys before iteration via `slices.Sorted(maps.Keys(...))`. (#8)
- **Workflow.Version mapping**: `ir.Workflow.Version` now mapped to `g.Attrs["version"]`. (#25)
- **Validation bypass removed**: Deleted `DippinValidated` field — all 5 structural validation checks always run for defense-in-depth. (#4)
- **Library stderr cleanup**: Replaced `fmt.Fprintf(os.Stderr, ...)` with `log.Printf(...)` in library code (tracker.go, condition.go, autopilot handlers). (#7)
- **Case-insensitive auto_status**: `parseAutoStatus` now matches STATUS prefix case-insensitively and skips STATUS lines inside code fences. (#23)
- **Word-boundary fidelity truncation**: `truncateAtWordBoundary` cuts at whitespace (unicode.IsSpace) instead of mid-word, with `...` suffix and named `DefaultTruncateLimit` constant. (#34)
- **Condition parser hardening**: Support `==` operator (space-delimited), strip surrounding double quotes from values in `=`/`==`/`!=` comparisons. (#21)
- **Consensus pipeline parallelized**: `consensus_task.dip` now uses parallel fan-out/fan-in for DoD, Planning, and Review phases. (#26)
- **CLI format detection default**: Unknown extensions now default to `.dip` instead of `.dot`, with case-insensitive extension matching. (#9)
- **Empty API response retry**: Empty API responses (0 output tokens, 0 tool calls) now trigger `OutcomeRetry` instead of hard-failing. (#23)
- **POSIX build constraint**: `//go:build !windows` on `agent/exec/local.go`. (#28)
- **ConsoleInterviewer IsYesNo priority**: Yes/no check now runs before option list check, matching TUI behavior. (#48 review)
- **Test rename**: `TestListBuiltinWorkflowsReturnsThree` → `ReturnsFour`. (#48 review)

### Changed

- **Retry backoff jitter**: `ExponentialBackoff` and `LinearBackoff` now apply ±25% random jitter to prevent thundering herd when multiple pipelines retry simultaneously. (#29)
- **Code cleanup**: Unexported `NodeKindToShape`, removed `make([]*Edge, 0)`, replaced custom `contains` helper with `strings.Contains`, replaced bubble sort with `slices.SortFunc`. (#10)

### Deprecated

- **DOT format support**: `ParseDOT` is deprecated. Use `.dip` format with `FromDippinIR` instead. DOT support will be removed in v1.0. (#12)

## [0.14.0] - 2026-03-31

### Added

- **Interview mode for human gates**: New `mode: interview` on human nodes enables structured multi-field form collection. An upstream agent generates markdown questions; the interview handler parses them into individual fields (select with inline options, yes/no confirm, freeform textarea). Answers are stored as JSON at a configurable context key and as a markdown summary at `human_response`. Supports retry pre-fill, cancellation with partial answers, and 0-question fallback to freeform.
- **Interview question parser**: `ParseQuestions()` extracts structured questions from agent markdown — numbered items, bulleted questions, imperative prompts. Trailing parentheticals like `(option1, option2)` become select field options. Yes/no patterns auto-detected. Fenced code blocks skipped.
- **TUI interview modal**: Fullscreen one-question-at-a-time form with progress bar, answered summary, selection feedback (filled dot + checkmark), elaboration textareas (Tab), submit (Ctrl+S), cancel (Esc), and PgUp/PgDn jump navigation. Pre-fills from previous answers on retry.
- **Interview autopilot support**: `AutopilotInterviewer`, `ClaudeCodeAutopilotInterviewer`, and `AutopilotTUIInterviewer` all implement `AskInterview`. LLM-backed autopilot sends all questions in a single prompt, parses JSON response, retries once on parse failure, hard-fails on double failure.
- **Console interview support**: `ConsoleInterviewer.AskInterview` presents questions one at a time with option selection by name or number, blank-line skip, and previous-answer hints on retry.
- **`deep_review` built-in workflow**: Interview-driven codebase review pipeline with 3 structured interview gates (scope, findings, priority), parallel analysis (correctness, security, design), and remediation plan generation. Run with `tracker deep_review`.
- **`interview-loop.dip` subgraph**: Reusable interview loop pattern (ask → answer → assess → loop) in `examples/subgraphs/`. Parameterized with `topic` and `focus` for embedding via `subgraph` nodes.
- **Structured JSON question format**: `ParseStructuredQuestions()` parses JSON questions from agent output with validation. Handles code fences, preamble text, and extracts `{"questions": [...]}` objects. Falls back to markdown heuristic parsing. "Other" option variants are auto-filtered since the UI always provides its own.
- **One-question-at-a-time TUI**: Interview form shows one question with full context, progress bar, answered summary, and remaining count. Selection feedback with filled dot and checkmark. Enter confirms and advances.
- **`response_format` support**: Agent nodes can set `response_format: json_object` or `response_format: json_schema` with `response_schema:` to force structured output at the LLM API level. Plumbed from `.dip` files through dippin IR → adapter → codergen → agent session → all three providers (Anthropic, OpenAI, Gemini).
- **Agent `params` map**: Generic key-value pass-through from `.dip` files via `AgentConfig.Params` (dippin-lang v0.16.0). Enables runtime features like `backend: claude-code` without IR schema changes.
- **Empty API response diagnostics**: Anthropic adapter logs raw response body, HTTP status, stop_reason, model, and request-id when API returns 0 output tokens. Session layer retries completely empty responses with diagnostic event emission.
- **EngineResult.Usage**: Pipeline runs now expose aggregated token counts and cost via `EngineResult.Usage` (`*UsageSummary`). Downstream consumers can read `TotalInputTokens`, `TotalOutputTokens`, `TotalTokens`, `TotalCostUSD`, and `SessionCount` directly from the result.
- **Per-node token tracking in SessionStats**: `InputTokens`, `OutputTokens`, `TotalTokens`, `CostUSD`, `ReasoningTokens`, `CacheReadTokens`, `CacheWriteTokens` fields on `SessionStats` in trace entries.
- **Parallel branch stats aggregation**: Parallel handler now collects and aggregates `SessionStats` from branch outcomes into its own trace entry.
- **Consistent JSON tags**: All fields on `SessionStats`, `TraceEntry`, and `Trace` now have `json:"snake_case"` tags for consistent serialization.

### Fixed

- **Interview cancellation returns OutcomeFail**: Canceled interviews now return `fail` status instead of `success`, allowing pipeline edges to route canceled interviews differently from completed ones.
- **ClaudeCode autopilot hard-fails on parse error**: `ClaudeCodeAutopilotInterviewer.AskInterview` now retries once on JSON parse failure and hard-fails on double failure, matching the native autopilot behavior. Previously silently fell back to first-option defaults.
- **SerializeInterviewResult enforced**: Panics on marshal failure instead of silently returning empty string, preventing downstream deserialization corruption.
- **Goroutine leak in autopilot flash**: `flashDecision` goroutine now exits immediately when the caller unblocks via a `done` channel, instead of sleeping for the full 2-second timer. Includes `defer/recover` for panic safety per CLAUDE.md.
- **Mode 1 tea.Cmd propagation**: All three TUI runner types (choice, freeform, interview) now propagate `tea.Cmd` from `content.Update()` instead of discarding it.
- **Context leak in retry loop**: `ClaudeCodeAutopilotInterviewer.AskInterview` uses explicit `cancel()` calls instead of `defer cancel()` inside a for loop, preventing context timer goroutine leaks on retry.
- **Empty API response guard**: Agent sessions that receive completely empty responses (0 content parts, 0 output tokens, no prior tool calls) now retry with a continuation prompt instead of silently succeeding with empty `last_response`. Codergen handler also fails the node when the session produces empty text with zero tool calls.
- **Start/exit agent nodes preserved**: `ensureStartExitNodes` no longer overwrites the `codergen` handler on agent nodes designated as start or exit. Agent start/exit nodes now execute their LLM prompts instead of being silently replaced with no-op passthroughs. (Closes #42)
- **DecisionDetail token mapping**: `TokenInput`/`TokenOutput` in pipeline events now correctly map from `InputTokens`/`OutputTokens` instead of `CacheHits`/`CacheMisses`.
- **Native backend double-counting**: Token usage from the native backend is no longer reported twice to the `TokenTracker`.
- **Cancel/fail EndTime**: Cancelled and retry-exhausted runs now set `trace.EndTime` so the run summary shows duration.
- **failResult atomicity**: `failResult()` now accepts a `*Trace` parameter and sets both `Trace` and `Usage` internally, preventing silent data loss.
- **Built-in pipeline prompts**: Removed trivial placeholder prompts from Start/Done nodes in built-in workflows that were causing unnecessary LLM calls.

## [0.13.0] - 2026-03-28

### Added

- **TUI: Progress bar with ETA**: Amber ASCII bar (`━━━──────`) in the status bar shows completed/total nodes. ETA appears after 2+ real LLM nodes complete, based on rolling average of node durations.
- **TUI: Desktop notification**: Fires OS-native notification on pipeline completion (macOS `osascript`, Linux `notify-send`). Disable with `TRACKER_NO_NOTIFY=1`.
- **TUI: Log verbosity cycling (`v`)**: Cycle through All → Tools → Errors → Reasoning. View-level filter only — all lines always stored (append-only per CLAUDE.md).
- **TUI: Zen mode (`z`)**: Hide sidebar, agent log gets full terminal width. Status bar and modal gates still work.
- **TUI: Help overlay (`?`)**: Modal showing all keyboard shortcuts in a styled two-column table.
- **TUI: Agent log search (`/`)**: Inline search bar with real-time highlighting. `n`/`N` jump between matches. Search intersects with verbosity filter.
- **TUI: Per-node cost tracking**: Shows cost badge on completed nodes in the sidebar. Uses delta snapshots from `TokenTracker`. Parallel branches show `~` prefix (approximate). Max subscription shows "usage" not "cost".
- **TUI: Node drill-down (`Enter`)**: Arrow keys navigate the node list, Enter focuses the log on that node, Esc returns to full view.
- **TUI: Copy to clipboard (`y`)**: Copies visible (filtered) log text. Uses `pbcopy`/`xclip`. Error message includes diagnostic on failure.
- **TUI: Status bar flash**: "Copied!" confirmation that auto-clears after 2 seconds.
- **Claude-code autopilot**: New `ClaudeCodeAutopilotInterviewer` routes autopilot gate decisions through the `claude` CLI subprocess instead of direct API calls. No API key needed for `--autopilot` with `--backend claude-code`.
- **`--auto-approve` works with TUI**: No longer forces `--no-tui`. Gates auto-dismiss in the dashboard.

### Changed

- **Claude-code env: API keys stripped**: `buildEnv()` strips `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY` from the subprocess environment so the `claude` CLI uses Max/Pro subscription auth instead of consuming API credits. Override with `TRACKER_PASS_API_KEYS=1`.
- **Lazy LLM client**: `buildLLMClient()` failure is non-fatal with `--backend claude-code`. The native client is only required when something actually needs it (native backend nodes, native autopilot).
- **Claude-code backend handles all providers**: With `--backend claude-code`, nodes with `provider: openai` or `provider: gemini` also route through the claude CLI. Non-Anthropic model names are stripped so the CLI uses its default.
- **Max subscription cost labeling**: Header, sidebar, and exit summary show "~$X.XX usage" instead of "$X.XX" when all usage is from `claude-code` provider. Exit summary adds "(Max subscription — no actual charge)".
- **Strict failure edges**: When a node's outcome is "fail" and all outgoing edges are unconditional, the pipeline now stops instead of silently continuing. Pipelines that intentionally handle failure must use explicit `when ctx.outcome = fail` edges.
- **Status bar hints**: Updated to show all new shortcuts (`v filter  z zen  / search  ? help  q quit`).

### Fixed

- **TUI: Sidebar connector alignment**: Connectors (`│`) now align with node lamps when selection mode is active.
- **TUI: Scroll follows selection**: Up/Down navigation scrolls the node list viewport to keep the selected node visible.
- **Search: `formatMatchStatus` bug**: Rune arithmetic broke for 10+ matches. Now uses `fmt.Sprintf`.
- **Search: Match consistency with filters**: Search matches against the filtered view, not the full line buffer.
- **Verbosity: Separators preserved**: Node separator lines pass through all verbosity filters for structural context.
- **Zen mode: `relayout()` fix**: Terminal resize in zen mode now gives the agent log full width.
- **Exit hang**: `runTUI()` waits at most 5 seconds for the pipeline goroutine after the TUI closes.
- **Notification zombie**: `SendNotification` uses `cmd.Run()` in a goroutine instead of `cmd.Start()` without `Wait()`.

## [0.12.1] - 2026-03-27

### Fixed

- **Claude Code subprocess killed after 10 seconds**: `exec.CommandContext` + `WaitDelay` created a race where Go's process management sent SIGKILL to the Claude Code subprocess after exactly 10 seconds, despite no context cancellation. Switched to plain `exec.Command`.
- **Claude Code auth failure from stripped environment**: The minimal env allowlist prevented Claude Code from finding its OAuth token / config directory. Now passes the full parent environment.
- **NDJSON unmarshal error on subagent results**: Claude Code's subagent tool results return `content` as an array of blocks, not a string. The parser now handles both formats.

### Added

- **Autopilot runs inside the TUI**: `--autopilot` no longer forces `--no-tui`. Gate decisions flash in a modal for 2 seconds showing "AUTOPILOT" header, the prompt, and the chosen option in green. Press Enter to dismiss early.
- **Backend and autopilot tags in TUI header**: Orange tag for `claude-code`, purple tag for autopilot persona — always visible next to the pipeline name.
- **"Agent backend:" startup message**: Prints the active backend before the TUI starts (visible in `--no-tui` mode).

## [0.12.0] - 2026-03-27

### Added

- **Claude Code backend**: Pluggable `AgentBackend` interface with `--backend claude-code` flag. Spawns the `claude` CLI as a subprocess, parses NDJSON output, and maps exit codes to pipeline outcomes. Per-node via `backend: claude-code` in `.dip` files, or global via CLI flag. Includes environment scoping, token tracking, and retryable init.
- **`tracker update`**: Self-update command downloads the latest GitHub release, verifies SHA256 checksum, extracts the binary, smoke-tests it, and atomically replaces the current binary with a `.bak` rollback. Detects install method (Homebrew → advises `brew upgrade`, go install → advises `go install @latest`, binary → self-replaces).
- **Non-blocking update check**: On every `tracker run`, a background goroutine checks for new releases (24h file-based cache). Prints a one-line hint to stderr if an update is available. Disabled in CI (`CI` env) or with `TRACKER_NO_UPDATE_CHECK`.

### Changed

- Upgraded dippin-lang dependency v0.10.0 → v0.12.0 (preferred_label fix, immediately_after assertions, tool command lint, subgraph validation, test coverage)
- Tightened 5 dippin test assertions with `immediately_after` for stricter edge verification

## [0.11.2] - 2026-03-27

### Fixed

- **PickNextMilestone silent skip**: Flexible milestone header matching now handles `## Milestone 1: Title`, `### Milestone 1 — Setup`, and other LLM formatting variations. Fails loudly if no milestones found or extraction produces an empty file.
- **Removed `eval` of LLM-generated verify commands**: TestMilestone no longer evals commands extracted from milestone specs — this was arbitrary code execution from free-form LLM text. Verification is now the Implement agent's responsibility.
- **TestMilestone known_failures parsing**: Strip comments and blank lines, use `go test -skip` instead of unsupported `(?!` negative lookahead.
- **PickBest winner parsing hardened**: Uses `grep -ioE 'claude|codex|gemini'` regardless of markdown formatting.

## [0.11.1] - 2026-03-27

### Fixed

- Provider errors hard-fail per CLAUDE.md (autopilot review fixes)
- Default autopilot model picks cheapest from configured provider
- Autopilot forces `--no-tui`, `matchChoice` uses longest-match, `decide()` returns errors

## [0.11.0] - 2026-03-26

### Added

- **`--autopilot <persona>`**: Replace all human gates with LLM-backed decisions. Four personas encode different risk tolerances:
  - **lax**: Bias toward forward progress. Approves plans, marks done on escalation, accepts reviews.
  - **mid**: Balanced engineering judgment. The default persona if none specified.
  - **hard**: High quality bar. Pushes back on gaps, demands fixes, retries before accepting.
  - **mentor**: Approves forward progress but writes detailed constructive feedback.
- **`--auto-approve`**: Deterministic auto-approval of all human gates. No LLM calls — always picks the default or first option. For testing pipeline flow and CI.
- Uses the pipeline's existing LLM client with low temperature (0.1) for consistent decisions. Structured JSON output with fallback-to-default on error.

## [0.10.3] - 2026-03-26

### Fixed

- **Signature collision in retry detection**: Failure signatures now use null byte separator instead of pipe, preventing false "identical" matches when error strings contain `|`.
- **Duration label clarity**: Shows "Duration (last):" instead of "Duration:" when a node had multiple retries, so users know the value is the last attempt's duration, not total.

## [0.10.2] - 2026-03-26

### Added

- **Deterministic failure detection in `tracker diagnose`**: When a tool node fails multiple times with identical errors, diagnose now flags it as a deterministic bug — "Failed 5 times with identical errors — this is a deterministic bug in the command, not a transient failure. Retrying won't help. Fix the tool command in the .dip file and re-run." Distinguishes deterministic failures (same error every time) from flaky failures (varying errors across retries).
- **Retry count in diagnose output**: Failed nodes now show "Attempts: N failures (all identical — deterministic)" in the diagnosis, so the retry pattern is visible at a glance without reading suggestions.

## [0.10.1] - 2026-03-26

### Changed

- **README rewritten**: Added v0.10.0 features (workflows, init, bare names), mermaid diagrams for build_product milestone loop and architecture layers, full CLI reference section, development section with `dippin test`.
- **CLAUDE.md updated**: Fixed stale `EscalateToHuman` reference in edge routing rules, added `tracker workflows`/`tracker init` docs and bare name resolution section.

### Fixed

- **`suggested_next_nodes` string literal**: Extracted `ContextKeySuggestedNextNodes` constant in `pipeline/context.go`, eliminating 6 scattered string literals across engine and handler code.
- **`enrichFromActivity` cognitive complexity (34 → 18)**: Extracted `enrichFromEntry()` helper for per-line processing.
- **`printDiagnoseSuggestions` cyclomatic complexity (16 → 8)**: Extracted `suggestionsForFailure()` helper. All functions now pass complexity thresholds.

## [0.10.0] - 2026-03-26

### Added

- **Embedded built-in workflows**: The 3 flagship pipelines (`ask_and_execute`, `build_product`, `build_product_with_superspec`) are now embedded in the binary via `go:embed`. Users who install via `brew` or `go install` can run them without cloning the repo.
- **`tracker workflows`**: Lists all built-in workflows with their display names and goals.
- **`tracker init <workflow>`**: Copies a built-in workflow to the current directory for customization. Refuses to overwrite existing files.
- **Bare name resolution**: `tracker build_product`, `tracker validate build_product`, and `tracker simulate build_product` all work with bare workflow names. Local `.dip` files always take precedence over built-ins.
- **`make sync-workflows` / `make check-workflows`**: Makefile targets to keep embedded copies in sync with `examples/`. CI enforces sync.

### Changed

- **Split `EscalateToHuman` into two context-specific gates** in `build_product.dip`:
  - `EscalateMilestone` (mid-build): offers **mark done** (override test, continue to next milestone), **retry** (re-implement from scratch), **accept** (skip to cleanup), **abandon**. Defaults to "mark done".
  - `EscalateReview` (post-build): offers **accept** (ship it), **retry** (back to Decompose), **abandon**. Defaults to "accept".
- **Escalation gates now have `prompt:` blocks** with rich context explaining each option (requires dippin-lang v0.9.0+).

### Fixed

- **TestMilestone early-exit bug**: Previously, the attempt counter was checked *before* running tests. A milestone that was genuinely fixed on attempt 4 would escalate instead of succeeding. Tests now run first; the counter is only checked on failure.
- **Milestone escalation was a dead end**: `EscalateToHuman` had no edge back into the build loop. Choosing "accept" ended the entire build instead of continuing to the next milestone. `EscalateMilestone -> MarkMilestoneDone` now enables "mark done and move on."

### Tests

- **23 dippin simulation tests** for `build_product.dip` covering every edge from both escalation gates, all human gate label selections, fix loop mechanics, and cross-review routing. Uses dippin-lang v0.9.0 features: `preferred_label`, `immediately_after`, and `prompt:` blocks on human gates.
- **18 Go unit tests** for the embedded workflow system: catalog lookup, resolution order (filesystem > local .dip > embedded > error), flag parsing for `workflows`/`init`, init file creation and overwrite protection.

## [0.9.2] - 2026-03-26

### Added

- **`tracker diagnose [runID]`**: Deep failure analysis for pipeline runs. Reads per-node status files and activity logs to surface tool stdout/stderr, error messages, and timing anomalies. Provides actionable suggestions (e.g., stale fix_attempts counter, suspiciously fast execution, missing tools). Without a run ID, analyzes the most recent run.
- **`tracker doctor`**: Preflight health check verifying LLM provider API keys (masked in output), dippin binary availability, and working directory access. Shows actionable hints for every failure.
- **Provider status in `tracker version`**: Shows which LLM providers have API keys configured, or prompts `tracker setup` if none are found.
- **VCS-aware local builds**: `go install` builds now show the git commit hash and build timestamp via Go's embedded VCS metadata, instead of `unknown`. GoReleaser ldflags still take precedence for release builds.
- **Freeform "other" option in review hybrid**: ReviewHybridContent now includes an "other (provide feedback)" option with a textarea, so users can provide custom retry instructions at labeled escalation gates — not just pick from predefined labels.
- **Runtime error surfacing in TUI**: The activity log now shows `FAILED:` and `RETRYING:` messages inline when nodes fail or retry. Previously, tool node failures only updated the sidebar icon with no details visible.

### Fixed

- **ReviewHybridContent phantom cursor**: `totalOptions()` returned `len(labels)+1` creating an unreachable dead-end cursor position. Now correctly bounded to label count + 1 (for "other").
- **Glamour rendering in review hybrid**: The prompt label portion was rendered with plain lipgloss bold, bypassing glamour. Now the full prompt (label + context) goes through glamour so headings, code blocks, and lists render correctly in the viewport.
- **Actionable "no providers" error**: The bare `error: create LLM client: no providers configured` message is replaced with specific env var names and a `tracker setup` hint.

## [0.9.1] - 2026-03-25

### Fixed

- **ReviewHybridContent phantom cursor position**: `totalOptions()` returned `len(labels)+1` creating an unreachable "other" slot with no textarea — cursor could land on a dead-end position that couldn't be submitted. Now correctly bounded to label count only.
- **RadioHeight off-by-one in review hybrid**: Viewport height calculation reserved space for a non-existent "other" option line, wasting a terminal row.

## [0.9.0] - 2026-03-25

### Added

- **Subgraph Loading**: CLI now loads and executes subgraph references from `.dip` files. Path resolution tries relative to parent file, with `.dip` extension auto-appended, recursive loading with cycle detection
- **Hybrid Radio+Freeform Gate**: Human gates with labeled outgoing edges present a radio list of labels plus an "other" option for custom freeform feedback
- **Split-Pane Review View**: Long human gate prompts (20+ lines) use a fullscreen split-pane with glamour-rendered scrollable viewport and textarea
- **Upfront Subgraph Validation**: Every subgraph node is validated at load time — missing refs, empty refs, and circular refs all fail immediately with clear messages

### Fixed

- **Subgraph handler was never wired**: The CLI had SubgraphHandler and WithSubgraphs but never called either — subgraph nodes always failed at runtime with "subgraph not found"
- **Child registry used wrong graph for human gates**: RegistryFactory now overrides WithInterviewer with the child graph so human gates inside subgraphs see the correct edge labels
- **Circular subgraph refs caused runtime stack overflow**: Now detected at load time via absolute-path cycle detection
- **Concurrent subgraph executions shared mutable state**: InjectParamsIntoGraph now deep-clones Attrs, Edges, and NodeOrder instead of sharing pointers
- **Gate deadlocks on cancel**: Ctrl+C and Esc close reply channels on all gate types (Choice, Freeform, Hybrid, Review)
- **Labels hidden by long prompt**: Labeled gates always use hybrid radio view regardless of prompt length
- **Activity log indicator pushed off viewport**: Fixed terminal row budget calculation
- **67 root-level analysis markdown files removed**: Cleaned repo of stale LLM analysis artifacts

## [0.8.0] - 2026-03-25

### Added

- **Decision Audit Trail**: Engine emits structured decision events to activity.jsonl
  - `decision_edge`: which edge was selected, at what priority level, with context snapshot
  - `decision_condition`: every condition evaluated with match result and context values
  - `decision_outcome`: node outcome status, context updates, token counts
  - `decision_restart`: restart count, cleared nodes, context snapshot
- **Skipped Node State**: Unvisited nodes show ⊘ (dim) when pipeline completes
- **Topological Node Ordering**: TUI sidebar uses execution order (Kahn's algorithm), not declaration order or BFS
- **Complexity Enforcement**: Makefile targets and pre-commit hooks enforce cyclomatic ≤ 15, cognitive ≤ 25, file size ≤ 500 LOC
- **Pre-commit Quality Gates**: Format, vet, build, test, race detector, coverage, dippin lint — all enforced on every commit
- **Pipeline Test Scenarios**: `.test.json` files for all three core pipelines with happy path and failure scenarios
- **CLAUDE.md**: Project rules, versioning policy, and architecture gotchas for AI-assisted development
- **Subgraph Event Propagation**: Child pipeline engines emit events visible to the parent TUI
- **Per-Branch Parallel Config**: Parallel fan-out nodes can override target node attributes per branch
- **Per-Node Working Directory**: `working_dir` attribute on agent and tool nodes for git worktree isolation
- **Variable Interpolation**: Full `${namespace.key}` syntax — `ctx.*`, `params.*`, `graph.*` namespaces
- **Pipeline Examples**: `ask_and_execute.dip`, `build_product.dip`, `build_product_with_superspec.dip`

### Changed

- **Major complexity refactoring**: 35 cyclomatic violations → 0, 30 cognitive violations → 0, 7 oversized files → 0
  - `engine.go` (1002 lines, cyclomatic 61) → 4 files, max cyclomatic 12
  - `main.go` (1228 lines) → 8 focused files, max 378 lines
  - All 3 LLM adapters, codergen handler, parallel handler, condition evaluator, dippin adapter decomposed
- **dippin-lang upgraded** to v0.8.0 (explain, unused, graph, test commands; DIP121/DIP122 lint rules; exhaustive condition detection; model catalog with verified pricing)
- **GoReleaser**: quality gates in before hooks, grouped changelog (Features/Fixes/Other)
- **CI workflow**: full gate suite (format, vet, build, test, race, coverage, lint, doctor, complexity)
- **TUI activity log**: rewritten — per-node streams, line-level styling (no glamour), append-only with 10k line cap
- **TUI human input**: bubbles/textarea with wrapping, multiline, Ctrl+S submit, Esc cancel
- **Build product pipeline**: opus fix agent with 50 turns, per-milestone circuit breaker (3 attempts then escalate), known test failures support

### Fixed

- **OpenAI SSE error handling**: `error` and `response.failed` events parsed and surfaced as typed errors (was silently dropped)
- **Non-retryable provider errors**: quota, auth, model not found now crash immediately (was `OutcomeRetry`)
- **Empty agent responses**: zero-output sessions return `OutcomeFail` (was `OutcomeSuccess`)
- **Parallel handler**: navigates to join node via `suggested_next_nodes`; dispatches only branch targets; panic recovery in goroutines; emits stage events per branch
- **Condition evaluator**: resolves `ctx.*`, `context.*`, `internal.*` prefixes; handles infix negation; warns on unresolved variables
- **Variable expansion**: single-pass prevents infinite loops; malformed tokens skipped instead of stopping all expansion
- **Freeform human gates**: match response text against edge labels for routing
- **Thinking spinner**: emitted from agent events (with nodeID) not global LLM trace
- **Activity log viewport**: counts terminal rows, reserves indicator line, stable rendering
- **Pipeline routing**: removed unconditional fallbacks that caused infinite loops; merge conflicts escalate to human; ReadSpec/Decompose gated on success
- **Provider naming**: `gemini` not `google` everywhere
- **Checkpoint**: save failures use correct event type; per-node edge selections for deterministic resume
- **All 25 example pipelines**: grade A on `dippin doctor` (was 10 F's)

## [0.7.0] - 2026-03-25

(See GitHub release for v0.7.0 changelog)

## [Previous Versions]

See [GitHub releases](https://github.com/2389-research/tracker/releases) for earlier versions.
