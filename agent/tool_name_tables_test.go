// ABOUTME: Registry-agreement test for tool-name tables in package agent.
// ABOUTME: Ensures every registered built-in tool is covered by the format and
// ABOUTME: compaction tables and by the tools capability specs, with no dead entries.
package agent

import (
	"sort"
	"testing"
	"time"

	"github.com/2389-research/tracker/agent/exec"
	"github.com/2389-research/tracker/agent/tools"
	"github.com/2389-research/tracker/agent/tools/sprintwriter"
)

func registeredBuiltinToolsForTest(t *testing.T) []tools.Tool {
	t.Helper()
	env := exec.NewLocalEnvironment(t.TempDir())
	writer := sprintwriter.NewWriteEnrichedSprintTool(nil)
	return []tools.Tool{
		tools.NewReadTool(env),
		tools.NewWriteTool(env),
		tools.NewEditTool(env),
		tools.NewApplyPatchTool(env),
		tools.NewGlobTool(env),
		tools.NewGrepSearchTool(env),
		tools.NewBashTool(env, time.Second, time.Second),
		tools.NewSpawnAgentTool(nil),
		tools.NewReportStatusTool(nil),
		tools.NewGenerateCodeTool(nil),
		writer,
		sprintwriter.NewDispatchSprintsTool(writer, t.TempDir()),
	}
}

func TestToolNameTablesCoverEveryRegisteredTool(t *testing.T) {
	toolsList := registeredBuiltinToolsForTest(t)
	registered := make(map[string]bool, len(toolsList))
	for _, tool := range toolsList {
		name := tool.Name()
		if registered[name] {
			t.Errorf("duplicate registered tool name %q", name)
		}
		registered[name] = true

		spec, ok := tools.ToolSpecForName(name)
		if !ok {
			t.Errorf("tools.ToolSpecForName(%q) has no entry", name)
			continue
		}
		if spec.OutputLimit <= 0 {
			t.Errorf("tool %q: spec.OutputLimit = %d, want > 0", name, spec.OutputLimit)
		}
		if got := tools.DefaultToolOutputLimit(name); got <= 0 {
			t.Errorf("tool %q: DefaultToolOutputLimit = %d, want > 0", name, got)
		}
		if got := isEditTool(name); got != spec.Writing {
			t.Errorf("tool %q: isEditTool = %v, spec.Writing = %v", name, got, spec.Writing)
		}
		if _, ok := toolStartFormatters[name]; !ok {
			t.Errorf("toolStartFormatters missing registered tool %q", name)
		}
		if compactSummary(name, "some output") == "" {
			t.Errorf("compactSummary(%q) returned empty", name)
		}
	}

	// The built-in name authority must match the registered set exactly.
	authority := tools.BuiltinToolNames()
	for _, name := range authority {
		if !registered[name] {
			t.Errorf("tools.BuiltinToolNames lists %q but no registered tool has that name", name)
		}
	}
	if len(authority) != len(registered) {
		t.Errorf("tools.BuiltinToolNames has %d names, registered %d: authority=%v", len(authority), len(registered), authority)
	}

	// No dead entries in the format or compaction tables.
	for name := range toolStartFormatters {
		if !registered[name] {
			t.Errorf("toolStartFormatters has dead entry %q", name)
		}
	}
	for name := range compactSpecial {
		if !registered[name] {
			t.Errorf("compactSpecial has dead entry %q", name)
		}
	}

	// The generated tools must be explicitly classified as writing tools.
	for _, name := range []string{
		tools.ToolWrite,
		tools.ToolEdit,
		tools.ToolApplyPatch,
		tools.ToolGenerateCode,
		tools.ToolWriteEnrichedSprint,
	} {
		if !isEditTool(name) {
			t.Errorf("isEditTool(%q) = false, want true", name)
		}
	}
	if field, ok := tools.CommandFieldForName(tools.ToolBash); !ok || field != "command" {
		t.Errorf("CommandFieldForName(bash) = (%q, %v), want (command, true)", field, ok)
	}
}

func TestBuiltinToolNamesSorted(t *testing.T) {
	names := tools.BuiltinToolNames()
	if !sort.StringsAreSorted(names) {
		t.Errorf("BuiltinToolNames not sorted: %v", names)
	}
}
