# Agent-tool jail checklist & threat model

Follow-up to [#275](https://github.com/2389-research/tracker/pull/275) /
[#272](https://github.com/2389-research/tracker/issues/272). This doc pins the
invariant the `writable_paths` jail depends on — **every agent tool routes its
filesystem mutations and subprocesses through `exec.ExecutionEnvironment`** —
and the CI lint (`make tools-jail-check`) that keeps it from rotting.

## Why this exists

When an agent node sets `writable_paths`, tracker wires a Landlock + `openat2`
sandbox into a single seam: the `ExecutionEnvironment` interface
(`agent/exec/env.go`). `pipeline/handlers/codergen_jail.go` populates
`LocalEnvironment.WriteOpener` / `Remover` / `CommandWrapper`, so any write,
delete, or subprocess that flows through `env.WriteFile` / `env.RemoveFile` /
`env.ExecCommand` is bounded to the declared globs. A tool that instead calls
`os.WriteFile` / `os.Remove` / `os.MkdirAll` directly **bypasses the jail
entirely** — the write lands wherever the path points, with no glob check and
no Landlock.

That is not hypothetical. The #275 round-8 audit found exactly this bug in two
tools (`generate_code`, `write_enriched_sprint`) that called `os.WriteFile`
directly. They had been in the tree for months; the only reason they were
caught is a manual grep for `os.WriteFile` in `agent/tools/`. This lint
replaces that luck with a gate.

## The rule

> Any `agent/tools/` tool that mutates the filesystem **or spawns a
> subprocess** MUST route through `exec.ExecutionEnvironment`. **Any** direct
> mutating call in `agent/tools/*.go` is a **review-blocker**, across all of:
>
> - **`os`** — `WriteFile`, `Create`, `CreateTemp`, `OpenFile`, `Mkdir`,
>   `MkdirAll`, `MkdirTemp`, `Remove`, `RemoveAll`, `Rename`, `Truncate`,
>   `Symlink`, `Link`, `Chmod`, `Chown`, `Lchown`, `Chtimes`, `StartProcess`,
>   `OpenRoot`, `NewRoot`.
> - **`os/exec`** — `Command`, `CommandContext` (every `*exec.Cmd` starts here;
>   use `env.ExecCommand`).
> - **`io/ioutil`** — `WriteFile`, `TempFile`, `TempDir` (deprecated, but still
>   bypass `env`).
> - **`syscall`** — the mutating/spawning surface (`Unlink`, `Rmdir`, `Rename`,
>   `Mkdir`, `Link`, `Symlink`, `Truncate`, `Chmod`, `Chown`, `Creat`, `Open`,
>   `Exec`, `ForkExec`, …).
>
> The exact set the analyzer flags is `mutatingFuncs` in
> `tools/jailcheck/jailcheck.go` — that map is the source of truth; this list is
> a summary.

The one legal exception is an **unjailed fallback** — see
[The env==nil-fallback invariant](#the-envnil-fallback-invariant).

Read-only entry points (`os.ReadFile`/`Open`/`Stat`/`ReadDir`, `exec.LookPath`,
`ioutil.ReadFile`, `syscall.Read`/`Stat`) are **not** covered by this rule. The
jail bounds *writes and subprocesses*, not reads; read/exfil is an accepted
residual risk of the design (see the activity-log threat model in `CLAUDE.md`
and the `writable_paths` spec). The lint deliberately ignores read-only calls.

## Threat-model table

One row per LLM-callable tool in `agent/tools/` (the 12 types that implement a
`Name()` method and can be registered for the model to call; `spawn_agent`
registers only with a session runner). Verified against the
code at the cited lines — re-verify with `grep -nE 'os\.[A-Z]|env\.' agent/tools/<file>.go`
before trusting a row after a refactor.

| Tool (`Name()`)        | File                       | Reads                          | Writes                              | Deletes            | Subprocess                       | Routes through `ExecutionEnvironment`? |
| ---------------------- | -------------------------- | ------------------------------ | ----------------------------------- | ------------------ | -------------------------------- | -------------------------------------- |
| `read`                 | `read.go`                  | `env.ReadFile`                 | —                                   | —                  | —                                | ✅ yes                                  |
| `write`                | `write.go`                 | —                              | `env.WriteFile`                     | —                  | —                                | ✅ yes                                  |
| `edit`                 | `edit.go`                  | `env.ReadFile`                 | `env.WriteFile`                     | —                  | —                                | ✅ yes                                  |
| `apply_patch`          | `apply_patch.go`           | `env.ReadFile`                 | `env.WriteFile`                     | `env.RemoveFile`   | —                                | ✅ yes (add/update/delete + move)       |
| `glob`                 | `glob.go`                  | `env.Glob`                     | —                                   | —                  | —                                | ✅ yes                                  |
| `grep_search`          | `grep.go`                  | `os.Stat` / `os.Open` (read-only, scoped under `env.WorkingDir()`) | — | — | — | ➖ read-only (no mutation; reads bypass jail by design) |
| `bash`                 | `bash.go`                  | —                              | (subprocess)                        | (subprocess)       | `env.ExecCommand` (→ `CommandWrapper` → `__jail-exec`) | ✅ yes |
| `generate_code`        | `generate_code.go`         | —                              | `env.WriteFile` **+ annotated `os.*` fallback when `env==nil`** | — | — | ✅ yes (guarded fallback) |
| `write_enriched_sprint`| `sprintwriter/tool.go`     | —                              | `env.WriteFile` **+ annotated `os.*` fallback when `env==nil`** | — | — | ✅ yes (guarded fallback) |
| `dispatch_sprints`     | `sprintwriter/dispatch.go` | `os.Open` (reads the JSONL plan, read-only) | (delegated)            | —                  | —                                | ✅ yes (writes delegated to the jailed `write_enriched_sprint` tool) |
| `spawn_agent`          | `spawn.go`                 | —                              | (child session)                     | (child session)    | child via `SessionRunner`        | ✅ inherited (child session carries its own `env`; no direct `os.*`) |
| `report_status`        | `report_status.go`         | —                              | — (emits `EventStatusUpdate`)       | —                  | —                                | n/a (no filesystem or subprocess surface) |

Infrastructure files in `agent/tools/` that are **not** LLM-callable tools and
hold no filesystem-mutation surface: `completer.go` (the `Completer` LLM-client
interface + a read-only symlink-resolution helper using `os.Stat`),
`registry.go` (the tool dispatch registry), `truncate.go` (in-memory output
truncation). The lint still scans them; they contain no mutating `os.*` calls.

## The env==nil-fallback invariant

`generate_code` and `write_enriched_sprint` keep a deliberate direct-`os.*`
fallback for the unjailed path:

```go
func (t *GenerateCodeTool) writeFile(ctx context.Context, path, content string) error {
	if t.env != nil {
		// jailed path: env.WriteFile → WriteOpener → openat2 glob check
		rel, _ := filepath.Rel(t.env.WorkingDir(), path)
		return t.env.WriteFile(ctx, rel, content)
	}
	// fallback: only reachable when env == nil (no jail can be active)
	dir := filepath.Dir(path)
	os.MkdirAll(dir, 0o755)
	return os.WriteFile(path, []byte(content), 0o644)
}
```

(Abbreviated; the real `writeFile` in `generate_code.go` propagates the
`filepath.Rel` error rather than discarding it.)

**This fallback is not a bypass.** The invariant, traced end-to-end:

1. `pipeline/handlers/backend_native.go` builds `env`. When
   `sessionCfg.WritablePathsSet` is **true**, it requires `b.env` to be a
   `*LocalEnvironment` (else it **refuses to start** — `backend_native.go:108-111`),
   builds a fresh jailed env via `configureJail`, and assigns it to `env`.
2. That same `env` is then passed into **both** tools via
   `tools.WithGenerateEnv(env)` / `sprintwriter.WithSprintWriterEnv(env)`
   (`backend_native.go:191,215`).
3. So whenever a jail is active, `t.env` is the **jailed** `*LocalEnvironment`,
   non-nil, and the tool takes the `env.WriteFile` branch.
4. The `os.*` fallback is therefore reachable **only** when `t.env == nil`,
   which can happen only when `b.env` is nil — and that state cannot coexist
   with `WritablePathsSet == true` (step 1 refuses it). **`env == nil` ⟹ no
   active jail ⟹ nothing to bypass.**
5. **`writable_paths_mode: prefer` degrade (#648) preserves this.** When a
   `prefer` node degrades on a host without Landlock, `resolveRunEnv` still
   returns the fresh `*LocalEnvironment` (non-nil) with `WriteOpener` /
   `Remover` installed by `installDegradedPolicy` — so every env-routed tool
   takes its policy-bounded `env.WriteFile` branch. Only `CommandWrapper` is
   absent (the Bash subprocess is unjailed). The fallback stays unreachable.

Because the invariant is real but invisible to a grep, each fallback function
carries a marker comment:

```go
//jail:allow-unjailed-fallback env==nil ⟹ no active jail; see agent-tool-jail-checklist.md
```

The lint whitelists mutating `os.*` calls inside any function whose doc comment
or body contains that marker. A new tool that adds an `os.WriteFile` **without**
the marker fails the gate.

> If you ever find a path where a writing tool can reach its `os.*` fallback
> **while `writable_paths` is active** (i.e. `env` should have been wired but
> wasn't), that is a real jail bypass — **stop and file it**, don't add a
> marker. The marker asserts the env==nil invariant above; it is not a mute
> button.

## Checklist for adding a new tool

When you add a tool to `agent/tools/` that touches the filesystem:

- [ ] If the tool **writes** files, it takes an `exec.ExecutionEnvironment`
      (not a bare `workDir string`) and writes via `env.WriteFile`.
- [ ] If the tool **deletes** files, it uses `env.RemoveFile`, not `os.Remove`.
- [ ] If the tool **renames/moves** files, it composes `env.ReadFile` +
      `env.WriteFile` + `env.RemoveFile` (see `apply_patch.go`'s move path) —
      there is no `env.Rename`.
- [ ] If the tool **spawns subprocesses**, it uses `env.ExecCommand`, not
      `os/exec.Cmd` directly, so the jail's `CommandWrapper` can re-exec through
      `__jail-exec` with Landlock applied.
- [ ] The tool's writes work when `env` is a jailed `*LocalEnvironment` — add a
      `writable_paths` e2e fixture exercising the new tool.
- [ ] If the tool genuinely needs a direct-`os.*` unjailed fallback, gate it on
      `env == nil`, prove the [env==nil invariant](#the-envnil-fallback-invariant)
      holds for it, and annotate the function with
      `//jail:allow-unjailed-fallback`.
- [ ] `make tools-jail-check` passes.

## Checklist for a jail test that races two sides

A test that claims to exercise a TOCTOU / symlink-swap window must *witness*
the window, not hope for it (#658 — the first `TestParallelBranchSymlinkRace`
passed vacuously for months and flaked on ~22% of CI attempts):

- [ ] Both sides have positive counters (`internal/testutil.Witness`): at
      least one operation succeeded, at least one was rejected for the reason
      under test, and the adversary's mutation was observed.
- [ ] The loop terminates on witness-or-deadline (`testutil.Overlap`), never
      on "the other side finished" — coupling termination to one side's
      progress is what made the original overlap at most once.
- [ ] The number of jailed forks is stated and bounded (one, in the shipped
      test); a jailed re-exec is too slow to race an in-process loop and too
      expensive to spawn in bulk (the #272/#275 fork bomb).
- [ ] Every failure message prints every counter plus the adversary's exit
      code and stderr, so a red run is diagnosable from the log alone.
- [ ] It ran `-count=20` or more, under `-race`, on a Landlock host before
      merge (the `jail-linux` CI job's stress step, or a local container).

## The lint

`make tools-jail-check` runs the `go/ast` analyzer at `tools/jailcheck/`. It
parses every non-`_test.go` file in `agent/tools/` and reports any reference to
a watched mutating function across **`os`, `os/exec`, `io/ioutil`, and
`syscall`** (the `mutatingFuncs` map), exiting non-zero with
`file:line: pkg.Func in <func> — …` for each. Its robustness properties:

- **AST, not grep** — a mention of `os.WriteFile` inside a doc comment or string
  does not false-positive.
- **Selector reference, not just calls** — hoisting the symbol into a variable
  (`wf := os.WriteFile; wf(...)`) or passing it as a callback (`f(os.Remove)`)
  is flagged just like a direct call.
- **Import-resolved** — qualifiers are matched against the file's imports, so an
  aliased import (`import stdos "os"` → `stdos.WriteFile`) is caught while a
  non-stdlib package that happens to share a name is not.
- **Dot-import flagged** — `import . "os"` (or any watched package) would hide
  every mutating call behind a bare identifier, so the dot-import itself is a
  violation.

The single exemption is the `//jail:allow-unjailed-fallback` marker described
above.

It is wired into the `ci:` Makefile target and the CI "Quality Gates" job, and
is unit-tested against `clean` / `violation` / `aliased` / `funcvalue` /
`subprocess` / `dotimport` fixtures under `tools/jailcheck/testdata/`.

## Residual risks (not covered by this lint)

- **Reads / exfil-by-read.** The jail bounds writes, not reads. A tool that
  reads outside the workspace (or `grep_search`/`dispatch_sprints` reading an
  attacker-chosen path within it) is not flagged.
- **Network egress.** Out of scope for the filesystem jail entirely.
- **Reflective / indirect dispatch.** Reaching a mutating call via `reflect`,
  `plugin`, `//go:linkname`, `golang.org/x/sys/unix`, or a wrapper that names
  none of the watched packages is out of scope — the lint is a static guardrail
  against the easy mistake (a direct `os.*` / `exec.Command` / raw `syscall.*`),
  not a sandbox. The jail itself (Landlock + `openat2` + the `__jail-exec`
  CommandWrapper) is the actual enforcement boundary.
- **Out-of-process backends.** `claude-code` and `acp` run the agent in a
  separate process tracker cannot Landlock; `writable_paths` refuses them at
  start (see `CLAUDE.md` → Agent backends) — in **both** enforcement modes.
  This lint only governs the in-process `native` tool surface.
- **`/dev/null` is writable from the Bash tier by design (#658).** The
  Landlock ruleset is `RODirs("/")` + `RWDirs(<glob ancestors>)` +
  `RWFiles("/dev/null")`. The single-file rule exists because without it
  `echo hi > /dev/null` failed `Permission denied` and `cmd 2>/dev/null`
  exited 2 without running `cmd`. It is scoped to that one inode (no ioctl
  right; `/dev/zero` and everything else under `/dev` stay read-only —
  `TestRunJailExec_AllowsDevNull` pins both halves) and discards bytes, so
  it widens nothing the jail guards. Any further carve-out needs the same
  scoping argument, a positive AND a negative test, and a line here.
- **`writable_paths_mode: prefer` on a host without Landlock (#648).** By
  the author's explicit choice the Bash subprocess runs **unjailed** there
  (pre-#272 reach) and the in-process tier uses the strongest resolver the
  host has (`openat2` on Linux 5.6–6.1, else `os.Root` plus a per-component
  no-symlink `Lstat` walk; residual there is the TOCTOU window between the
  walk and the open, same-UID only). The run records it (`jail_degraded` event, TUI/CLI
  warning, `tracker diagnose` / `doctor`, `run.json`); nothing about a
  `prefer` node may be described as sandboxed on such a host. Contract:
  `docs/superpowers/specs/2026-09-17-issue-648-writable-paths-prefer.md`.

## See also

- `CLAUDE.md` → "Tool node safety", "writable_paths"/`__jail-exec`, "Agent
  backends".
- `docs/superpowers/specs/2026-06-01-issue-272-writable-paths-enforcement-design.md`
  — full jail design and threat model.
- `agent/exec/env.go`, `agent/exec/local.go` — the `ExecutionEnvironment` seam.
- `pipeline/handlers/codergen_jail.go` — where the jail is wired into `env`.
