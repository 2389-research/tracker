# Artifacts and Run Directory Layout

Every tracker run leaves behind a self-describing directory on disk. This directory is the single source of truth for:

- **Audit** — `tracker audit` / `tracker.Audit` builds a timeline, retry list, and error summary from it.
- **Diagnose** — `tracker diagnose` / `tracker.Diagnose` inspects it to explain why a run failed.
- **Resume** — the checkpoint file lets a new run pick up where the previous one stopped.
- **Handoff** — with `WithGitArtifacts(true)`, the directory is a git repo and `ExportBundle` packages it as a portable `.bundle` file.

Everything about a run — prompts, responses, event stream, per-node outcomes, edge selections, restart counter — lives here. Callers do not need to hold on to in-memory state; the on-disk layout is durable and debuggable.

## Purpose

- Record **what the LLM saw** (`prompt.md`) and **what it produced** (`response.md`) per node so post-hoc review and retro-prompting are possible.
- Record **how the engine decided** via the JSONL activity log — every edge choice, context update, and outcome.
- Provide a **resumable** representation of run state via `checkpoint.json`.
- Optionally provide a **git-versioned** history of all of the above, suitable for bundle export to another machine.

## Layout

```text
.tracker/
  runs/
    <runID>/                      ← one directory per run
      activity.jsonl              ← Close-time snapshot of the secure activity log (pipeline + agent + llm events); not live
      checkpoint.json             ← snapshot of the secure checkpoint (completed nodes, retry counts, context, edge selections); not read by resume when a secure copy exists, but resume falls back to it for a legacy run with no secure copy
      gate.json                   ← pause-mode mirror of the waiting gate(s) (0600, best-effort, #732); a mirror for agents, NEVER read back — the secure checkpoint is authoritative (removed when the paused node completes)
      workflow.dip                ← verbatim executed source (with Config.Capture; pipeline.SpecSourceFile)
      workflow.ir.json            ← expanded IR (pipeline.SpecIRFile)
      workflow.params.json        ← redacted --param values, only when at least one was passed (pipeline.SpecParamsFile, #804); read back into run.json's spec.params. Redaction is by key name only: secret-named keys become [redacted], an innocuous name is stored verbatim
      inputs/<sha256>.<ext>       ← caller-supplied spec documents when captured (pipeline.SpecInputsDir)
      run.json                    ← post-run manifest (Config.Capture / tracker run-json)
      <nodeID>/                   ← per-node artifact directory
        prompt.md                 ← the resolved prompt sent to the LLM / tool
        response.md               ← the final response or command output
        status.json               ← outcome, preferred label, suggested next nodes, context updates
      <anotherNode>/
        ...
      .git/                       ← only when WithGitArtifacts(true)
      .gitignore                  ← created when the run is a git repo
```

Subdirectory names are node IDs verbatim. A subgraph child's nodes write into the parent run's directory under their own bare node IDs (`<child>/`), so two subgraph instances with overlapping node IDs collide. The `<parent>/<child>` form is only how child events are labeled (`NodeScopedPipelineHandler`) — see [tui.md §Node list](./tui.md). The secure state dir beside the activity log also holds `<runID>/invocation.json` (the recorded argv, cwd and `GraphDigest` that `tracker answer` rebuilds from, `pipeline.SecureInvocationPath`) and `<runID>/run.lock` (the per-run resume lock, `pipeline.AcquireRunLock`).

## Run identity env vars for tool subprocesses

Tool subprocesses executed locally (the default `LocalEnvironment` exec path — the same path that applies sensitive-env filtering) receive the active run's identity in their environment (#323):

- `TRACKER_RUN_ID` — the run identifier; matches the `.tracker/runs/<runID>/` directory name.
- `TRACKER_RUN_DIR` — absolute path to the per-run artifact directory (the same root `WriteStageArtifacts` writes to).
- `TRACKER_WORKDIR` — absolute path to the workflow's workdir, so scripts resolve paths unambiguously regardless of CWD.

`<runDir>/notice.txt`, when a tool node writes it, is the workflow's end-of-run message for the user; the CLI prints it after the run summary (bounded to 4 KiB, control characters stripped except newline and tab).

Nodes inside a `subgraph` see the parent run's `TRACKER_RUN_ID` and `TRACKER_RUN_DIR`: the subgraph handler hands the parent's run identity to the child engine (`WithInheritedRunIdentity`, #657).

This lets a tool node read a specific upstream node's output directly:

```bash
cat "$TRACKER_RUN_DIR/PlanAgent/response.md"
```

without an `ls -dt .tracker/runs/ | head -1` mtime heuristic, which is unsafe under concurrent runs in the same workdir (a second invocation creates a newer run dir and the first run's tools pick up the wrong artifacts).

Semantics:

- The vars are injected after sensitive-env filtering and also on the `TRACKER_PASS_ENV=1` path, so they are always present on the local exec path. Non-local `ExecutionEnvironment` implementations run via `ExecCommand`, which passes no custom environment — they get neither the filtering nor these vars.
- Operator-exported values of these three names are removed from the inherited environment — a stale export can never masquerade as run identity.
- When the run has no artifact directory (bare library engines without `WithArtifactDir`), `TRACKER_RUN_ID` and `TRACKER_RUN_DIR` are omitted entirely; `TRACKER_WORKDIR` is always set.
- Env-only: the values are not exposed as `${ctx.*}` expansion keys in `tool_command`.
- The directory exists before the first node runs (#686). The engine creates it during run setup (`initRunState` → `seedRunIdentity` / `ensureRunDir`, mode `0700`, an existing dir left untouched) on fresh runs, resumes and subgraph children that inherit the parent's dir, so a `start:` tool node can write into `$TRACKER_RUN_DIR` right away. A dir that cannot be created fails `Run` before `pipeline_started`.

## Files written per node

[pipeline/artifacts.go](../../pipeline/artifacts.go) is the single writer:

```go
WriteStageArtifacts(rootDir, nodeID, prompt, response, outcome) // prompt.md + response.md + status.json
WriteStatusArtifact(rootDir, nodeID, outcome)                   // status.json only (tool nodes without response)
```

`prompt.md` and `response.md` are plain UTF-8 markdown — line-for-line what the LLM or tool produced. They are meant to be cat-able and grep-able.

`status.json` is a structured snapshot of the outcome:

```json
{
  "outcome": "success",
  "preferred_next_label": "approve",
  "suggested_next_ids": ["NextNode"],
  "context_updates": {
    "last_response": "…",
    "response.Plan": "…"
  }
}
```

This is what `tracker diagnose` reads to reconstruct per-node status and what `tracker audit` cross-references against the activity log.

## Event log (`activity.jsonl`)

One JSON object per line, written by `pipeline/events_jsonl.go:JSONLEventHandler`. The live file is opened lazily on the first event at `pipeline.SecureActivityLogPath(runID)` — `$TRACKER_AUDIT_DIR` / `$XDG_STATE_HOME/tracker/runs/<runID>/activity.jsonl` (see [engine.md §Activity log (#213)](engine.md#activity-log-213)) — with every runtime-written line prefixed by the `\x1f\x1e` sentinel, and appended to for the life of the run. On close a sentinel-stripped snapshot is written (best-effort) to `<artifactDir>/<runID>/activity.jsonl` for `--export-bundle` / git artifacts; `tracker.ResolveActivityLogPath` finds the live file first and falls back to the snapshot.

Sources:

- `source: "pipeline"` — engine lifecycle events (stage started/completed/failed/retrying, edge decisions, checkpoint saved/failed, cost updated, budget exceeded, pipeline completed/failed).
- `source: "agent"` — `agent.Event` values forwarded via `WriteAgentEvent` (tool calls, text deltas, LLM request/finish, errors).
- `source: "llm"` — provider-level trace (`TraceRequestStart`, `TraceFinish`, etc.).
- `source: "cli"` — CLI-level audit entries that precede engine emissions (`bundle_mismatch_forced` when resume proceeds past a bundle-identity mismatch via `--force-bundle-mismatch`).

Each entry carries `ts`, `type`, optional `run_id` / `node_id` / `message` / `error`, and type-specific fields:

- **Edge decisions**: `edge_from`, `edge_to`, `edge_condition`, `edge_priority`, `condition_match`, `outcome_status`, `context_snapshot`, `context_updates`, `restart_count`, `cleared_nodes`.
- **Cost snapshots**: `total_tokens`, `total_cost_usd`, `provider_totals`, `wall_elapsed_ms`.
- **Tokens per request**: `token_input`, `token_output`.
- **Tool output**: `tool_name`, `content`, `provider`, `model`.
- **Gate lifecycle / pause (#509/#631/#732/#788)**: `gate_id`, `gate_mode`, `gate_label`, `gate_prompt`, `gate_choices`, `gate_default`, `gate_options`, `gate_attachments`, `gate_questions`, `gate_response`, `gate_outcome`, `gate_actor`, `gate_timed_out`, `gate_resolution`, `gate_fingerprint`; on `gate_paused`: `gate_node`, `gate_scope_path`, `gate_waiting`, `gate_answer_command`.
- **Session stop reason (#754)**: `disposition` on `session_end` lines (native sessions only).
- **Bundle identity** (v0.26.0+): `bundle_identity` (`sha256:<hex>`) on every line when the run was started against a `.dipx` bundle. Empty for plain `.dip` runs. Stamped via three composable layers in `pipeline/handlers/stamping.go` (engine emit, parallel/manager_loop emissions, raw agent/llm JSONL writes) so post-hoc auditors can group activity by bundle.

`tracker.ParseActivityLine` ([tracker_activity.go](../../tracker_activity.go)) is the canonical decoder. It handles two timestamp formats (RFC3339Nano and `2006-01-02T15:04:05.000Z07:00`) because the file has both historically — do not feed `ActivityEntry` through `json.Unmarshal` directly. The reader accepts lines up to 8 MiB (`maxActivityLineBytes`) so a worst-case escaped 1 MiB gate-attachment event (#788) does not stop replay.

## Checkpoint (`checkpoint.json`)

Defined in [pipeline/checkpoint.go](../../pipeline/checkpoint.go):

```go
type Checkpoint struct {
    RunID          string
    CurrentNode    string
    CompletedNodes []string
    RetryCounts    map[string]int
    Context        map[string]string
    Timestamp      time.Time
    RestartCount   int
    EdgeSelections map[string]string      // nodeID → selected edge target
    GateStates     map[string]*GateState  // per-node goal-gate state (#602)
    BundleIdentity string                 // sha256:<hex>, empty for non-.dipx runs (v0.26.0+)
}

// GateState is the single per-node goal-gate record (#602). It replaced the
// four pre-#602 scattered maps (node_outcomes / fallback_taken /
// gate_recheck_pending / overridden_gates), whose independent combinations
// could represent contradictory gate states.
type GateState struct {
    Phase         GatePhase // "" (active) | "recheck_pending" | "overridden"
    LastOutcome   string    // gate's last terminal status, durable across resume (#533)
    FallbackTaken bool      // one-shot fallback/escalation latch
    FallbackOrigin string   // node whose fallback routed the run INTO this node (#650)
}
```

The struct above is the original shape; the current checkpoint also persists `RestartCounts` (#603), `RestartSignatures` + `LastFailure` (#753), `WIPRefs` (#302), `ValidationOverrides`, `MemoEntries` (#421), `HaltedAt` (#651), `BackendResolved`, and `PausedGates` + `PriorUsage` (#732); `GateState` also carries `FallbackOriginOutcome` / `FallbackOriginReason` / `FallbackOriginKind` (#651). `WriteStageArtifacts` is still the per-node writer. Written after every terminal node outcome via `engine.saveCheckpoint`. The authoritative copy is the secure one at `pipeline.SecureCheckpointPath(runID)` (#559); `<runDir>/checkpoint.json` is a non-authoritative snapshot of it, refreshed on every save, resumes included (#696), for diagnose / audit / run-manifest tooling. On the next `tracker -r <runID>` (with the run's `--artifact-dir` and `-w`, if it used them) the engine loads the secure copy (the snapshot only for a legacy run with no secure copy) and picks up at `CurrentNode`, skipping any node already in `CompletedNodes` (completed set rebuilt lazily for O(1) lookup).

`EdgeSelections` is what makes resume deterministic. Conditions that depended on context values from the previous attempt might evaluate differently after restart, so the engine replays the stored edge choice instead of re-evaluating. See CLAUDE.md §Checkpoint resume is fragile for the restart-counter caveat.

## Sequence: what happens when a node completes

```mermaid
sequenceDiagram
    participant Engine as pipeline.Engine
    participant Handler
    participant Artifacts as artifacts.go
    participant Git as gitArtifactRepo
    participant JSONL as events_jsonl.go
    participant CP as checkpoint.go

    Handler-->>Engine: Outcome{status, context_updates, ...}
    Engine->>Artifacts: WriteStageArtifacts(rootDir, nodeID, prompt, response, outcome)
    Artifacts->>Artifacts: write prompt.md, response.md, status.json
    Engine->>JSONL: emit EventStageCompleted / Failed
    JSONL->>JSONL: append jsonlLogEntry
    opt WithGitArtifacts
        Engine->>Git: CommitNode(nodeID, handler, status, traceEntry)
        Git->>Git: git add . ; git commit -m "node(...): ..."
        opt terminal outcome
            Engine->>Git: TagCheckpoint(nodeID)
            Git->>Git: git tag -f checkpoint/<runID>/<nodeID>
        end
    end
    Engine->>CP: saveCheckpoint(cp, pctx.Snapshot())
    CP->>CP: write checkpoint.json (atomic rename)
```

The order is: artifacts first (so the commit captures them), then JSONL, then git, then checkpoint. Git and checkpoint failures do not halt the run — they log a warning via `EventCheckpointFailed` and continue.

## Git artifacts (opt-in)

`WithGitArtifacts(true)` ([pipeline/engine.go](../../pipeline/engine.go)) enables the full git-backed workflow implemented in [pipeline/git_artifacts.go](../../pipeline/git_artifacts.go).

Initialization (`gitArtifactRepo.Init`):

1. Verify `git` is in `PATH`.
2. `mkdir -p` the artifact dir.
3. `git init --quiet` if `.git` is absent. Any non-`ErrNotExist` error on the stat is fatal (we do not silently skip init).
4. `git config user.name tracker` / `user.email tracker@local` locally (no global pollution).
5. Create `.gitignore` (`*.tmp`, `checkpoint.json`) if absent.
6. If `HEAD` does not exist (fresh repo), stage everything and make an initial empty commit "tracker: run <runID> started". If `HEAD` already exists (this is a resume against an existing dir), skip the initial commit so we don't accumulate noise.

After every terminal node outcome, `CommitNode` runs:

```
git add .
git commit --allow-empty -m "node(<id>): <handler> outcome=<status>

duration: <d>
edge_to: <to>
tokens: <n> cost: $<usd>
"
```

Failures here are logged but do not mark the repo as `failed=true` — one bad commit should not take down the whole run.

At checkpoint save points, `TagCheckpoint(nodeID)` creates a lightweight tag `checkpoint/<runID>/<nodeID>` at `HEAD`. Tags are idempotent (`-f`) so retrying the same node replaces the previous tag. These tags are the basis for future Layer-2 checkpoint-replay support (issue #77).

Environment safety: `gitSafeEnv()` applies the same filter as `exec.CommandEnv` (`exec.FilterSensitiveEnv`): names containing `_API_KEY` / `_SECRET` / `_TOKEN` / `_PASSWORD`, `DOCKER_AUTH_CONFIG`, and (#679) any value that is a URL with a password, an `http(s)` URL with userinfo, or a Docker `auths` blob (proxy variables skip the value check) to the git subprocess env, respecting the `TRACKER_PASS_ENV=1` escape hatch.

## Bundle export

`tracker.ExportBundle(runDir, outPath)` in [tracker_bundle.go](../../tracker_bundle.go):

```go
git -C <runDir> bundle create <outPath> --all
```

Captures every commit and every tag — including checkpoint tags — as a single portable file. On the receiving side:

```bash
git clone run.bundle recovered-run
cd recovered-run
git log --oneline
git show checkpoint/<runID>/<finalNode>
```

The bundle is stand-alone: no network access, no remote repo. This is the canonical way for a factory-worker instance to hand a completed run back to the user. The `--export-bundle` CLI flag calls this as a post-run step — failures are warnings and do not affect the exit code.

`Result.ArtifactRunDir` on the library `tracker.Result` is the canonical path callers pass to `ExportBundle`. It is populated when `WithArtifactDir` is set (directly via `Config.ArtifactDir` or indirectly via the default auto-generated directory).

## Use cases

- **Live view**: there is no `--follow` command. The artifact dir's `activity.jsonl` is a snapshot written when the run ends (#213); a live watcher reads the secure file that `tracker.ResolveActivityLogPath(<artifactDir>/<runID>)` returns, or consumes the `tracker --json` / `tracker.NewNDJSONWriter` event stream.
- **Diagnose**: `tracker diagnose` (or `tracker diagnose <runID>`) reads `checkpoint.json` + `status.json` files + `activity.jsonl`, correlates `stage_failed` events with node status, classifies identical-retries (deterministic bug vs flaky), names a deterministic restart fail-fast abort from the terminal `pipeline_failed` line (a `deterministic_restart` suggestion with the repeated signature), and emits actionable suggestions.
- **Audit**: `tracker audit` produces an `AuditReport` with timeline, retries, errors, and durations from the same sources.
- **Resume**: `tracker -r <runID>` (pass the same `--artifact-dir` the run used) loads the authoritative secure `checkpoint.json` (the artifact-dir copy is only a fallback for runs without one), skips completed nodes, replays stored `EdgeSelections`.
- **Retro**: `cat .tracker/runs/<runID>/<nodeID>/prompt.md` to re-inspect exactly what the LLM saw.
- **Factory handoff**: `tracker run --export-bundle /path/run.bundle`, ship the bundle, `git clone run.bundle`.
- **Forensics**: `git log --all --grep='outcome=fail'` inside an exported run shows every failing node in commit order.

## Integration points

- **Write side** — [pipeline/engine.go](../../pipeline/engine.go) (checkpoint save, git commit hooks), [pipeline/artifacts.go](../../pipeline/artifacts.go) (per-node files), [pipeline/events_jsonl.go](../../pipeline/events_jsonl.go) (activity log), [pipeline/git_artifacts.go](../../pipeline/git_artifacts.go) (git repo and commits), [pipeline/handlers/transcript.go](../../pipeline/handlers/transcript.go) (session-level transcript buffering inside codergen).
- **Read side** — [tracker_activity.go](../../tracker_activity.go) (resolve run dir, load activity log), [tracker_audit.go](../../tracker_audit.go) (`AuditReport` shape), [tracker_diagnose.go](../../tracker_diagnose.go) (`DiagnoseReport` shape), [tracker_bundle.go](../../tracker_bundle.go) (bundle export).
- **CLI** — `cmd/tracker/audit.go`, `cmd/tracker/diagnose.go`, `cmd/tracker/run.go` (sets `WithArtifactDir`, `WithCheckpointPath`, optional `WithGitArtifacts`).

## Gotchas and invariants

- **`status.json` writes happen even on failure.** `WriteStageArtifacts` is called on every terminal outcome, success or failure; diagnose depends on this.
- **`activity.jsonl` is append-only.** Never rewrite or truncate during a run — callers tailing the file rely on monotonically growing offsets. The file is opened with `O_APPEND`.
- **`checkpoint.json` is overwritten in place.** `SaveCheckpoint` writes atomically via temp-file-then-rename so a crash mid-write cannot corrupt the file.
- **Fresh-vs-resume detection uses `git rev-parse --verify HEAD`.** An existing HEAD means "resume" and the initial commit is skipped. Do not add new init steps above this check or the resume semantics change.
- **`.gitignore` excludes `checkpoint.json` and `*.tmp`.** This keeps commits focused on prompts / responses / status and avoids reserializing run state. If checkpoint.json changes need to be durable, export via bundle (which captures the tree at each commit, not the checkpoint).
- **`EdgeSelections` makes resume deterministic.** Without it, a condition over `ctx.last_response` (which may have changed in a later run) would re-evaluate and possibly pick a different edge than the original run. Do not bypass this map when implementing new edge types.
- **`GateState.FallbackTaken` persists across checkpoint saves.** Goal-gate fallback/escalation is one-shot per node per run — even across resumes. (Pre-#602 this was a top-level `FallbackTaken` map; it, along with `node_outcomes` / `gate_recheck_pending` / `overridden_gates`, folded into the per-node `GateStates` record. A pre-#602 checkpoint is migrated one-way on load, so old checkpoints resume with identical routing.)
- **Per-milestone circuit breakers are separate.** `build_product.dip` uses an on-disk `fix_attempts` file counter that **is not reset by resume**. This is a deliberate design tradeoff; [engine.md §Restart](engine.md#restart) documents it (on-disk breakers are belt-and-suspenders over the per-target `RestartCounts` budget, #603).
- **Git operations are best-effort.** `gitArtifactRepo.failed=true` after init failure turns subsequent ops into no-ops. Callers should not depend on `git show` succeeding — use `tracker diagnose` on the JSONL/status files instead.
- **Sensitive env is stripped from git subprocesses.** Everything matched by the same filter as `exec.CommandEnv` (`exec.FilterSensitiveEnv`): names containing `_API_KEY` / `_SECRET` / `_TOKEN` / `_PASSWORD`, `DOCKER_AUTH_CONFIG`, and (#679) any value that is a URL with a password, an `http(s)` URL with userinfo, or a Docker `auths` blob (proxy variables skip the value check) is filtered unless `TRACKER_PASS_ENV=1`. Do not reintroduce these implicitly.
- **Timestamps in the log come in two formats.** Parse via `ParseActivityLine` / `parseActivityTimestamp`; do not write `time.Time` fields directly.
- **`ArtifactRunDir` is the canonical path for external callers.** Construct it from `Result.ArtifactRunDir`, not from manual string manipulation. Not every path in tracker includes `/runs/` — embedded subdirectories may differ.

## Files

- [pipeline/artifacts.go](../../pipeline/artifacts.go) — `WriteStageArtifacts`, `WriteStatusArtifact`, `stageStatus` JSON shape.
- [pipeline/checkpoint.go](../../pipeline/checkpoint.go) — `Checkpoint`, `SaveCheckpoint`, `LoadCheckpoint`, edge-selection helpers.
- [pipeline/events_jsonl.go](../../pipeline/events_jsonl.go) — `JSONLEventHandler`, `jsonlLogEntry`, `buildLogEntry`, `WriteAgentEvent`.
- [pipeline/git_artifacts.go](../../pipeline/git_artifacts.go) — `gitArtifactRepo`, `Init`, `CommitNode`, `TagCheckpoint`, `gitSafeEnv`.
- [pipeline/engine.go](../../pipeline/engine.go) — `WithArtifactDir`, `WithCheckpointPath`, `WithGitArtifacts`, `WithBudgetGuard`.
- [pipeline/engine_checkpoint.go](../../pipeline/engine_checkpoint.go) — `saveCheckpoint`, `loadOrCreateCheckpoint`, `clearDownstream`.
- [pipeline/handlers/transcript.go](../../pipeline/handlers/transcript.go) — per-node transcript buffer feeding `response.md`.
- [tracker_bundle.go](../../tracker_bundle.go) — `ExportBundle`.
- [tracker_activity.go](../../tracker_activity.go) — `ResolveRunDir`, `MostRecentRunID`, `LoadActivityLog`, `ParseActivityLine`.
- [tracker_audit.go](../../tracker_audit.go) — `Audit`, `AuditReport`, `TimelineEntry`, `RetryRecord`, `ActivityError`.
- [tracker_diagnose.go](../../tracker_diagnose.go) — `Diagnose`, `DiagnoseReport`, `NodeFailure`, `Suggestion`, budget-halt detection.

## See also

- [../ARCHITECTURE.md](../../ARCHITECTURE.md) — where the artifact layer sits in the stack.
- [./engine.md](./engine.md) — engine lifecycle that emits events written here.
- [./handlers.md](./handlers.md) — handlers that produce node-level prompts and responses.
- [./context-flow.md](./context-flow.md) — context snapshot model (the same snapshot written to `checkpoint.json`).
- [./tui.md](./tui.md) — the TUI reads the same event stream live via the `tea.Program.Send` path.
