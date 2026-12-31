// ABOUTME: Doctor checks for pipeline files (.dip/.dot) and .dipx bundles.
// ABOUTME: Split from tracker_doctor.go (#453) — behavior-preserving extraction.
package tracker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	execpkg "github.com/2389-research/tracker/agent/exec"
	"github.com/2389-research/tracker/llm"
	"github.com/2389-research/tracker/pipeline"
)

// checkPipelineFile parses and validates a pipeline file.
func checkPipelineFile(pipelineFile string) CheckResult {
	out := CheckResult{Name: "Pipeline File"}
	if _, err := os.Stat(pipelineFile); err != nil {
		// A bare built-in name (`tracker doctor build_product`) has no file on
		// disk: load it from the embedded catalog, sidecars included.
		if info, ok := builtinForDoctor(pipelineFile); ok {
			return checkEmbeddedPipeline(out, info)
		}
		return pipelineFileStatError(out, pipelineFile, err)
	}
	// .dipx bundles are ZIP archives produced by `dippin pack`, not text source.
	// dispatch through LoadDipxBundle so dipx.Open can verify the manifest and
	// every embedded workflow before we report success. parsePipelineSource
	// below would choke on the ZIP bytes if we fell through.
	if strings.EqualFold(filepath.Ext(pipelineFile), ".dipx") {
		return checkPipelineBundle(pipelineFile)
	}
	hasWarn := false
	if !strings.HasSuffix(pipelineFile, ".dip") && !strings.HasSuffix(pipelineFile, ".dot") {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusWarn,
			Message: fmt.Sprintf("%s is not a .dip, .dot, or .dipx file — may not be a valid pipeline", pipelineFile),
		})
		hasWarn = true
	}
	fileBytes, err := os.ReadFile(pipelineFile)
	if err != nil {
		out.Status = CheckStatusError
		out.Message = fmt.Sprintf("%s: read error: %v", pipelineFile, err)
		out.Hint = "check file permissions"
		return out
	}
	graph, err := parsePipelineFile(string(fileBytes), pipelineFile)
	if err != nil {
		out.Status = CheckStatusError
		out.Message = fmt.Sprintf("%s: parse error: %v", pipelineFile, err)
		out.Hint = "run `tracker validate " + pipelineFile + "` for full details"
		return out
	}
	return validatePipelineGraph(out, pipelineFile, graph, hasWarn)
}

// checkEmbeddedPipeline is the built-in-name branch of checkPipelineFile.
func checkEmbeddedPipeline(out CheckResult, info WorkflowInfo) CheckResult {
	graph, err := loadEmbeddedGraph(info)
	if err != nil {
		out.Status = CheckStatusError
		out.Message = fmt.Sprintf("built-in %s: parse error: %v", info.Name, err)
		out.Hint = "run `tracker validate " + info.Name + "` for full details"
		return out
	}
	return validatePipelineGraph(out, info.Name, graph, false)
}

// builtinForDoctor maps a bare name to a built-in workflow. Path-shaped names
// (a separator or a pipeline extension) are never built-ins — a missing
// `./build_product.dip` must report as missing, not silently fall through to
// the embedded copy.
func builtinForDoctor(name string) (WorkflowInfo, bool) {
	if isExplicitFilePath(name) {
		return WorkflowInfo{}, false
	}
	return LookupWorkflow(name)
}

// loadEmbeddedGraph loads a built-in workflow with its *_file directives
// resolved from the embed FS.
func loadEmbeddedGraph(info WorkflowInfo) (*pipeline.Graph, error) {
	data, _, err := OpenWorkflow(info.Name)
	if err != nil {
		return nil, err
	}
	return parseDIPSource(string(data), SourceRef{Builtin: info.Name})
}

// parsePipelineFile parses a source read from pipelineFile, resolving *_file
// directives relative to the file's own directory (not the process cwd) so a
// sidecar-layout workflow checks correctly from any cwd. DOT sources take the
// usual DOT path.
func parsePipelineFile(source, pipelineFile string) (*pipeline.Graph, error) {
	if detectSourceFormat(source) == "dot" {
		return pipeline.ParseDOTSource(source)
	}
	return parseDIPSource(source, SourceRef{Path: pipelineFile})
}

// pipelineFileStatError maps an os.Stat failure on the pipeline file to an
// error result with path-specific guidance.
func pipelineFileStatError(out CheckResult, pipelineFile string, err error) CheckResult {
	out.Status = CheckStatusError
	switch {
	case os.IsNotExist(err):
		out.Message = fmt.Sprintf("%s does not exist", pipelineFile)
		out.Hint = fmt.Sprintf("check the file path: %s", pipelineFile)
	case os.IsPermission(err):
		out.Message = fmt.Sprintf("permission denied reading %s", pipelineFile)
		out.Hint = fmt.Sprintf("check permissions: chmod +r %s", pipelineFile)
	default:
		out.Message = fmt.Sprintf("cannot stat %s: %v", pipelineFile, err)
		out.Hint = "check the file path and permissions"
	}
	return out
}

// validatePipelineGraph runs tracker's semantic validation + lint on a parsed
// graph and renders the result (errors, warnings-only, or clean).
func validatePipelineGraph(out CheckResult, pipelineFile string, graph *pipeline.Graph, hasWarn bool) CheckResult {
	registry := buildDoctorValidationRegistry()
	ve := pipeline.ValidateAllWithLint(graph, registry)
	if ve != nil && len(ve.Errors) > 0 {
		return pipelineValidationErrors(out, pipelineFile, ve)
	}
	if ve != nil && len(ve.Warnings) > 0 {
		out = pipelineValidationWarnings(out, pipelineFile, graph, ve)
		appendDeprecatedModelWarnings(&out, graph)
		appendUnpricedModelWarnings(&out, graph)
		appendJailDegradeWarnings(&out, graph, execpkg.ProbeLandlock)
		return out
	}
	out.Details = append(out.Details, CheckDetail{
		Status:  CheckStatusOK,
		Message: fmt.Sprintf("%s valid (%d nodes, %d edges)", pipelineFile, len(graph.Nodes), len(graph.Edges)),
	})
	if hasWarn {
		out.Status = CheckStatusWarn
		out.Message = fmt.Sprintf("%s is valid but has warnings", pipelineFile)
	} else {
		out.Status = CheckStatusOK
		out.Message = fmt.Sprintf("%s is valid", pipelineFile)
	}
	appendDeprecatedModelWarnings(&out, graph)
	appendUnpricedModelWarnings(&out, graph)
	appendJailDegradeWarnings(&out, graph, execpkg.ProbeLandlock)
	return out
}

// appendJailDegradeWarnings warns, once per node, when a workflow declares
// writable_paths with writable_paths_mode: prefer on the native backend and
// THIS host cannot enforce the Landlock jail (#648): the node will run
// UNJAILED here — its Bash subprocess unbounded by the declared globs — with a
// jail_degraded event rather than refusing. probe is execpkg.ProbeLandlock in
// production; injected so the warning is testable on a Landlock host. Nothing
// is emitted when the probe passes (the node will be jailed), for require-mode
// nodes (doctor does not predict their run-time refusal today — that surfaces
// at run time as the #642 routable OutcomeFail), or for prefer nodes pinned to
// a non-native backend (those REFUSE in both modes, they never degrade). A
// warning bumps the check status to warn if it was OK.
func appendJailDegradeWarnings(out *CheckResult, graph *pipeline.Graph, probe func() error) {
	probeErr := probe()
	if probeErr == nil {
		return
	}
	warned := false
	for _, id := range preferModeNodes(graph) {
		out.Details = append(out.Details, CheckDetail{
			Status: CheckStatusWarn,
			Message: fmt.Sprintf("node %q declares writable_paths with writable_paths_mode: prefer, but this host cannot enforce the jail (%v) — "+
				"it will run UNJAILED here (Bash unbounded by writable_paths; only in-process Write/Edit/ApplyPatch keep the glob policy) and emit jail_degraded. "+
				"Run on Linux >= 6.2 with the native backend to enforce, or set writable_paths_mode: require to refuse instead (#648)", id, probeErr),
		})
		warned = true
	}
	if warned && out.Status == CheckStatusOK {
		out.Status = CheckStatusWarn
		out.Message = strings.TrimSuffix(out.Message, " is valid") + " is valid but a prefer-mode jail will run UNJAILED on this host"
	}
}

// preferModeNodes returns the sorted IDs of agent nodes that declare
// writable_paths under writable_paths_mode: prefer AND can actually degrade:
// a node whose `backend:` is claude-code / acp / unknown is refused by the
// backend gate in both modes, so it is not a degrade candidate. (The global
// --backend flag is not visible to doctor; a native-by-default node is
// reported as a candidate.)
func preferModeNodes(graph *pipeline.Graph) []string {
	var ids []string
	for id, n := range graph.Nodes {
		cfg := n.AgentConfig(graph.Attrs)
		if !cfg.WritablePathsSet || cfg.WritablePathsMode != pipeline.WritablePathsModePrefer {
			continue
		}
		// Only the names the jail's G2 gate accepts ("" and "native"); the
		// documented "codergen" alias is normalized to "native" by the codergen
		// handler before the gate, so it degrades too.
		switch cfg.Backend {
		case "", "native", "codergen":
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// appendDeprecatedModelWarnings warns when a workflow pins a model that dippin
// marks Deprecated — retired on its first-party provider API (it 404s there),
// though still billable via a Bedrock/Vertex passthrough. Suppressed entirely
// when a gateway is configured (TRACKER_GATEWAY_URL/KIND), since the model then
// routes to a passthrough platform where it remains available. A warning bumps
// the check status to warn if it was OK.
func appendDeprecatedModelWarnings(out *CheckResult, graph *pipeline.Graph) {
	if os.Getenv("TRACKER_GATEWAY_URL") != "" || os.Getenv("TRACKER_GATEWAY_KIND") != "" {
		return // routing away from first-party — a deprecated model is intentional
	}
	warned := false
	for _, model := range graphModels(graph) {
		if !llm.IsDeprecated(model) {
			continue
		}
		out.Details = append(out.Details, CheckDetail{
			Status: CheckStatusWarn,
			Message: fmt.Sprintf("model %q is retired on the first-party provider API (it 404s there); "+
				"it still bills through a Bedrock/Vertex passthrough — set TRACKER_GATEWAY_URL (or a *_BASE_URL override) or pick a current model", model),
		})
		warned = true
	}
	if warned && out.Status == CheckStatusOK {
		out.Status = CheckStatusWarn
		out.Message = strings.TrimSuffix(out.Message, " is valid") + " is valid but pins a retired model"
	}
}

// appendUnpricedModelWarnings warns, once per distinct model, when an agent
// node (or the workflow default it inherits) pins a model the pricing catalog
// does not price. Custom-gateway providers (openai-compat) and subscription
// usage labels are $0 by design and never warned (#627). A warning bumps the
// check status to warn if it was OK.
func appendUnpricedModelWarnings(out *CheckResult, graph *pipeline.Graph) {
	warned := false
	for _, model := range unpricedModelsForGraph(graph) {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusWarn,
			Message: unpricedModelDoctorWarning(model),
		})
		warned = true
	}
	if warned && out.Status == CheckStatusOK {
		out.Status = CheckStatusWarn
		out.Message = strings.TrimSuffix(out.Message, " is valid") + " is valid but pins an unpriced model"
	}
}

// graphModels returns the distinct model names referenced by a graph — the
// workflow-level default plus every pin the collector finds (direct node
// pins, parallel branch overrides and llm_fallbacks) — sorted for stable
// output. The graph default is included even when nodes override it, matching
// the deprecated-model check's existing conservative scope.
func graphModels(graph *pipeline.Graph) []string {
	if graph == nil {
		return nil
	}
	var models []string
	for _, pin := range graphModelPins(graph) {
		models = append(models, pin.model)
	}
	models = append(models, graph.Attrs["llm_model"])
	return sortedDistinct(models)
}

// pipelineValidationErrors renders the failed-validation result, listing every
// error and warning detail.
func pipelineValidationErrors(out CheckResult, pipelineFile string, ve *pipeline.ValidationError) CheckResult {
	for _, e := range ve.Errors {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusError,
			Message: fmt.Sprintf("error: %s", e),
		})
	}
	for _, w := range ve.Warnings {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusWarn,
			Message: w,
		})
	}
	out.Status = CheckStatusError
	out.Message = fmt.Sprintf("%s failed validation (%d error(s))", pipelineFile, len(ve.Errors))
	out.Hint = "run `tracker validate " + pipelineFile + "` for full details"
	return out
}

// pipelineValidationWarnings renders the warnings-only result for a graph that
// validated with no errors.
func pipelineValidationWarnings(out CheckResult, pipelineFile string, graph *pipeline.Graph, ve *pipeline.ValidationError) CheckResult {
	for _, w := range ve.Warnings {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusWarn,
			Message: w,
		})
	}
	out.Details = append(out.Details, CheckDetail{
		Status: CheckStatusOK,
		Message: fmt.Sprintf("%s valid (%d nodes, %d edges, %d warning(s))",
			pipelineFile, len(graph.Nodes), len(graph.Edges), len(ve.Warnings)),
	})
	out.Status = CheckStatusWarn
	out.Message = fmt.Sprintf("%s valid with %d warning(s)", pipelineFile, len(ve.Warnings))
	return out
}

// checkPipelineBundle handles the .dipx branch of checkPipelineFile. It loads
// the bundle via pipeline.LoadDipxBundle, which verifies SHA-256 hashes and
// converts every embedded workflow. A successful load is sufficient evidence
// that the bundle parses and has a valid shape — doctor does not need to run
// the pipeline.
func checkPipelineBundle(bundlePath string) CheckResult {
	out := CheckResult{Name: "Pipeline File"}
	entry, subgraphs, info, diags, err := pipeline.LoadDipxBundle(context.Background(), bundlePath)
	if err != nil {
		out.Status = CheckStatusError
		out.Message = fmt.Sprintf("%s: bundle load failed: %v", bundlePath, err)
		out.Hint = "run `tracker validate " + bundlePath + "` for full details"
		return out
	}
	for _, d := range diags {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusWarn,
			Message: d.String(),
		})
	}
	// Run tracker's semantic validation + lint on the bundled entry graph
	// so .dipx gets the same coverage as the .dip path in checkPipelineFile.
	// dipx.Open + LoadDippinWorkflowFromIR already covered structural
	// validation; this layer adds tracker's handler-aware checks.
	registry := buildDoctorValidationRegistry()
	tracerWarnings, failed := appendBundleValidation(&out, bundlePath, pipeline.ValidateAllWithLint(entry, registry))
	if failed {
		return out
	}
	totalWarnings := len(diags) + tracerWarnings
	out.Details = append(out.Details, CheckDetail{
		Status: CheckStatusOK,
		Message: fmt.Sprintf("%s valid (%d nodes, %d edges, %d subgraph(s), identity %s)",
			bundlePath, len(entry.Nodes), len(entry.Edges), len(subgraphs), info.Identity),
	})
	if totalWarnings > 0 {
		out.Status = CheckStatusWarn
		out.Message = fmt.Sprintf("%s valid with %d warning(s)", bundlePath, totalWarnings)
	} else {
		out.Status = CheckStatusOK
		out.Message = fmt.Sprintf("%s is valid", bundlePath)
	}
	return out
}

// appendBundleValidation renders tracker-side validation diagnostics onto the
// bundle result. It returns the warning count (when clean) and whether errors
// were found — in which case the caller returns out immediately.
func appendBundleValidation(out *CheckResult, bundlePath string, ve *pipeline.ValidationError) (tracerWarnings int, failed bool) {
	if ve == nil {
		return 0, false
	}
	for _, e := range ve.Errors {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusError,
			Message: fmt.Sprintf("error: %s", e),
		})
	}
	for _, w := range ve.Warnings {
		out.Details = append(out.Details, CheckDetail{
			Status:  CheckStatusWarn,
			Message: w,
		})
	}
	if len(ve.Errors) > 0 {
		out.Status = CheckStatusError
		out.Message = fmt.Sprintf("%s failed validation (%d error(s))", bundlePath, len(ve.Errors))
		out.Hint = "run `tracker validate " + bundlePath + "` for full details"
		return 0, true
	}
	return len(ve.Warnings), false
}

// buildDoctorValidationRegistry creates a handler registry stocked with
// every known handler name. Used for pipeline validation without actually
// executing any handlers.
func buildDoctorValidationRegistry() *pipeline.HandlerRegistry {
	registry := pipeline.NewHandlerRegistry()
	names := []string{
		"codergen", "tool", "subgraph", "spawn",
		"start", "exit", "conditional",
		"wait.human", "parallel", "parallel.fan_in", "manager_loop",
	}
	for _, name := range names {
		registry.Register(&doctorMockHandler{name: name})
	}
	return registry
}

type doctorMockHandler struct{ name string }

func (h *doctorMockHandler) Name() string { return h.name }

func (h *doctorMockHandler) Execute(_ context.Context, _ *pipeline.Node, _ *pipeline.PipelineContext) (pipeline.Outcome, error) {
	return pipeline.Outcome{Status: pipeline.OutcomeSuccess}, nil
}
