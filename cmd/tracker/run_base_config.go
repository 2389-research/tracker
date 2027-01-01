// ABOUTME: The tracker.Config wiring shared by run() (console) and runTUI()
// ABOUTME: (dashboard): baseRunConfig plus the engine-assembly helper.
package main

import (
	"context"

	tracker "github.com/2389-research/tracker"
	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/pipeline"
	"github.com/2389-research/tracker/pipeline/handlers"

	tea "github.com/charmbracelet/bubbletea"
)

// baseRunConfig builds the tracker.Config fields shared by run() (console) and
// runTUI() (dashboard). Per-mode wiring stays with the caller: EventHandler,
// AgentEvents, LLMTrace, and — where the mode has them — TokenTracker,
// Interviewer and LLMClient. One constructor means a new Config field lands
// once and the two modes cannot silently diverge on it.
func baseRunConfig(
	opts *runOptions,
	subgraphs map[string]*pipeline.Graph,
	bundleInfo pipeline.BundleInfo,
	effectiveParams map[string]string,
	artifactDir string,
) tracker.Config {
	return tracker.Config{
		WorkingDir:     opts.workdir,
		ArtifactDir:    artifactDir,
		Backend:        opts.backend,
		Budget:         opts.budget,
		GatewayURL:     opts.gatewayURL,
		GatewayKind:    tracker.GatewayKind(opts.gatewayKind),
		Subgraphs:      subgraphs,
		BundleIdentity: bundleInfo.Identity,
		ToolSafety:     &opts.toolSafety,
		// Effective --param values ride Config for Config.Capture to persist.
		Params: effectiveParams,
		// loadAndPreflightPipeline already ran the CLI git preflight (with TTY
		// prompting); disable the library's non-interactive one.
		Git: &tracker.GitConfig{Preflight: tracker.GitPreflightOff},
		// Library-owned run capture (run.json + spec + activity.jsonl) via
		// Config.Capture — one wiring shared with embedders.
		Capture: buildCaptureConfig(opts.verbose, opts.resume),
	}
}

// newRunEngine applies the resume options, attaches herdr lifecycle reporting,
// and builds the engine from the finished Config. The returned release func
// undoes all three (engine close, then herdr detach) and must be deferred by
// the caller; on error the herdr attach is already released.
func newRunEngine(ctx context.Context, graph *pipeline.Graph, cfg tracker.Config, opts *runOptions) (*tracker.Engine, func(), error) {
	opts.applyResume(&cfg)
	// Report run lifecycle to herdr when inside a herdr pane; a no-op otherwise.
	releaseHerdr := attachHerdr(&cfg, humanAnswersGates(opts))
	eng, err := tracker.NewEngineFromGraph(ctx, graph, cfg)
	if err != nil {
		releaseHerdr()
		return nil, nil, err
	}
	return eng, func() {
		eng.Close()
		releaseHerdr()
	}, nil
}

// consoleRunConfig attaches the console/NDJSON presentation handlers to the
// shared base Config. These are the per-mode fields baseRunConfig leaves zero.
func consoleRunConfig(base tracker.Config, verbose, jsonOut bool) tracker.Config {
	agentHandler, pipelineHandler, traceObs := buildConsoleEventHandlers(verbose, jsonOut)
	base.EventHandler = pipelineHandler
	base.AgentEvents = agentHandler
	base.LLMTrace = traceObs
	return base
}

// tuiRunConfig attaches the dashboard wiring to the shared base Config: the
// prog.Send handlers (capture writes stay library-owned via Config.Capture),
// the shared token tracker, the interviewer, and — when one was built — the
// early LLM client.
func tuiRunConfig(
	base tracker.Config,
	prog *tea.Program,
	tokenTracker *llm.TokenTracker,
	interviewer handlers.Interviewer,
	llmClient *llm.Client,
	verbose bool,
) tracker.Config {
	base.EventHandler = buildTUIPipelineHandler(prog)
	base.AgentEvents = buildTUIAgentHandler(prog)
	base.LLMTrace = buildTUITraceObserver(prog, verbose)
	base.TokenTracker = tokenTracker
	base.Interviewer = interviewer // cancelled by eng.Close() if it is a canceller
	// Guard the typed-nil trap: a nil *llm.Client assigned to the
	// agent.Completer interface is non-nil, defeating resolveCompleter's
	// fallback and risking a nil-deref. Only set a real client.
	if llmClient != nil {
		base.LLMClient = llmClient
	}
	return base
}
