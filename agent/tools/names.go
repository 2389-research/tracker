// ABOUTME: Single authority for built-in tool names and their capability specs
// ABOUTME: (writing, command-bearing, default output limit) shared across packages.
package tools

import "sort"

// Built-in tool names. Every Name() method and cross-package table references
// these constants so a rename or a new tool cannot drift between packages.
const (
	ToolRead                = "read"
	ToolWrite               = "write"
	ToolEdit                = "edit"
	ToolApplyPatch          = "apply_patch"
	ToolBash                = "bash"
	ToolGrepSearch          = "grep_search"
	ToolGlob                = "glob"
	ToolSpawnAgent          = "spawn_agent"
	ToolReportStatus        = "report_status"
	ToolGenerateCode        = "generate_code"
	ToolWriteEnrichedSprint = "write_enriched_sprint"
	ToolDispatchSprints     = "dispatch_sprints"
)

// ToolSpec describes the non-display capabilities the agent runtime needs to
// know about a built-in tool: whether it writes files, which input field
// carries a shell command, and its default output truncation limit.
type ToolSpec struct {
	Writing      bool
	CommandField string
	OutputLimit  int
}

// builtinToolSpecs is the single table of built-in tool capabilities. Adding a
// tool means adding its name constant above and one entry here.
var builtinToolSpecs = map[string]ToolSpec{
	ToolRead:                {OutputLimit: 50000},
	ToolWrite:               {Writing: true, OutputLimit: 1000},
	ToolEdit:                {Writing: true, OutputLimit: 10000},
	ToolApplyPatch:          {Writing: true, OutputLimit: 10000},
	ToolBash:                {CommandField: "command", OutputLimit: 30000},
	ToolGrepSearch:          {OutputLimit: 20000},
	ToolGlob:                {OutputLimit: maxToolOutputLen},
	ToolSpawnAgent:          {OutputLimit: maxToolOutputLen},
	ToolReportStatus:        {OutputLimit: maxToolOutputLen},
	ToolGenerateCode:        {Writing: true, OutputLimit: maxToolOutputLen},
	ToolWriteEnrichedSprint: {Writing: true, OutputLimit: maxToolOutputLen},
	ToolDispatchSprints:     {Writing: true, OutputLimit: maxToolOutputLen},
}

// ToolSpecForName returns the capability spec for a built-in tool name and
// whether the name has an explicit entry.
func ToolSpecForName(name string) (ToolSpec, bool) {
	spec, ok := builtinToolSpecs[name]
	return spec, ok
}

// BuiltinToolNames returns every built-in tool name, sorted.
func BuiltinToolNames() []string {
	names := make([]string, 0, len(builtinToolSpecs))
	for name := range builtinToolSpecs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// IsWritingToolName reports whether the named tool modifies files on disk and
// should trigger verify-after-edit.
func IsWritingToolName(name string) bool {
	spec, ok := builtinToolSpecs[name]
	return ok && spec.Writing
}

// CommandFieldForName returns the JSON input field carrying the shell command
// for a command-bearing tool.
func CommandFieldForName(name string) (string, bool) {
	spec, ok := builtinToolSpecs[name]
	if !ok || spec.CommandField == "" {
		return "", false
	}
	return spec.CommandField, true
}

// DefaultToolOutputLimit returns the default output truncation limit in bytes
// for a tool name. Tools without an explicit entry fall back to maxToolOutputLen.
func DefaultToolOutputLimit(name string) int {
	if spec, ok := builtinToolSpecs[name]; ok && spec.OutputLimit > 0 {
		return spec.OutputLimit
	}
	return maxToolOutputLen
}
