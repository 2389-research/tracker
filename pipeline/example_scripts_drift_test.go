package pipeline_test

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// exampleCopySet is one group of example sidecars that ship as byte-identical
// copies under several workflow dirs. Each dir is a path relative to examples/
// ("scripts/dotpowers" for a workflow script, "prompts/kitchen-sink" for a
// prompt, "subgraphs/scripts/brainstorm-auto" for a subgraph script), so one
// set can span the two-level layout.
type exampleCopySet struct {
	name  string
	dirs  []string
	files []string
	// libRelative compares the copies with each one's own
	// scripts/<dir>/lib path normalized, since materialization ships only a
	// built-in's own scripts/<name>/ tree and each copy sources its own lib.
	libRelative bool
}

// exampleScriptCopySets lists example workflow scripts that are shipped as
// byte-identical copies under several workflow directories (each .dip
// references its own scripts/<workflow>/ sidecar dir, and only build_product
// is embedded). A fix landed in one copy must land in all of them — #646
// item 4 found the dotpowers-family task-id bug in seven places. The logic
// for the dotpowers family now lives once in scripts/dotpowers/lib/ (sourced
// via ${graph.workflow_dir}), so these copies are thin wrappers; this test
// keeps the wrappers (and the still-duplicated helpers) in lockstep.
var exampleScriptCopySets = []exampleCopySet{
	{
		name: "dotpowers family",
		dirs: []string{"scripts/dotpowers", "scripts/dotpowers-auto", "scripts/dotpowers-simple",
			"scripts/dotpowers-simple-auto", "scripts/test-kitchen", "scripts/scenario-testing",
			"scripts/kitchen-sink"},
		files: []string{"PickNextTask.sh", "MarkTaskComplete.sh", "ValidateBuild.sh", "VerifyTestsFinal.sh",
			"CheckImplementBudget.sh", "CheckReworkBudget.sh", "ValidatePlanFormat.sh",
			"VerifyBaseline.sh", "CheckExistingPlans.sh"},
	},
	{
		// #835 (audit F1.4): the three wrappers the guard above missed.
		name: "dotpowers CheckBrainstormDone",
		dirs: []string{"scripts/dotpowers", "scripts/dotpowers-auto", "scripts/dotpowers-simple",
			"scripts/dotpowers-simple-auto", "scripts/scenario-testing",
			"subgraphs/scripts/brainstorm-auto", "subgraphs/scripts/brainstorm-human"},
		files: []string{"CheckBrainstormDone.sh"},
	},
	{
		name:  "dotpowers CheckImplementerReady",
		dirs:  []string{"scripts/dotpowers", "scripts/dotpowers-simple", "scripts/scenario-testing", "scripts/test-kitchen"},
		files: []string{"CheckImplementerReady.sh"},
	},
	{
		// The interactive family removes the brainstorm conversation
		// (brainstorm.md); the omakase pair (kitchen-sink, test-kitchen)
		// removes brainstorm-context.md and the three design explorations.
		name: "dotpowers ArchiveOldPlans",
		dirs: []string{"scripts/dotpowers", "scripts/dotpowers-auto", "scripts/dotpowers-simple",
			"scripts/dotpowers-simple-auto", "scripts/scenario-testing"},
		files: []string{"ArchiveOldPlans.sh"},
	},
	{
		name:  "omakase ArchiveOldPlans",
		dirs:  []string{"scripts/kitchen-sink", "scripts/test-kitchen"},
		files: []string{"ArchiveOldPlans.sh"},
	},
	{
		// #835 (audit F2.3): the subgraph copy carried the pre-#646
		// `ls -A .scratch/` guard and printed scenarios_pass on an empty set.
		// kitchen-sink's copy is deliberately its own body: it detects the
		// project runtime (uv/node/go/python3) and prints the richer
		// `scenarios_fail_<n>_of_<total>` marker, which its .dip matches with
		// `endswith scenarios_pass` / `not endswith scenarios_pass`.
		name:  "scenario-testing RunScenarios",
		dirs:  []string{"scripts/scenario-testing", "subgraphs/scripts/scenario-extraction"},
		files: []string{"RunScenarios.sh"},
	},
	{
		name:  "megaplan",
		dirs:  []string{"scripts/megaplan", "scripts/megaplan_quality"},
		files: []string{"DetermineSprintId.sh", "SyncLedger.sh", "PersistSprintPlaceholder.sh", "SetupEnvironment.sh"},
	},
	{
		// #656: FinalCommit.sh is the deterministic final committer, identical
		// across the two build_product variants except for the workflow name
		// in its LIB= path: each sources its own lib/stage.sh (a parity copy,
		// pinned by superspec's lib/parity_test.sh). Fix once, copy to both.
		name:        "build_product FinalCommit",
		dirs:        []string{"scripts/build_product", "scripts/build_product_with_superspec"},
		files:       []string{"FinalCommit.sh"},
		libRelative: true,
	},
	{
		name:  "ralph-loop",
		dirs:  []string{"scripts/ralph-loop", "scripts/fix-tracker-visibility"},
		files: []string{"CheckCompletion.sh", "IncrementCounter.sh"},
	},
}

// examplePromptFamilyDirs are the workflow prompt dirs of the dotpowers /
// megaplan family: the shared-prompt set the #835 audit measured (72 basenames
// in two or more of these dirs, 22 of them drifted). The copies exist because
// a workflow's prompts are read from its own prompts/<workflow>/ dir; the same
// prompt text must not fork per workflow.
var examplePromptFamilyDirs = []string{"dotpowers", "dotpowers-auto", "dotpowers-simple",
	"dotpowers-simple-auto", "test-kitchen", "scenario-testing", "kitchen-sink",
	"megaplan", "megaplan_quality"}

// examplePromptDivergences are the shared prompt basenames that are
// deliberately NOT one text, keyed by basename with the reason. Everything
// else in the family is byte-identical and locked by examplePromptCopySets;
// TestExamplePromptCopiesCoverEverySharedPrompt fails on a new divergence.
var examplePromptDivergences = map[string]string{
	"CommitBrief.md": "the staged design artifacts differ: the interactive family commits " +
		"docs/plans/brainstorm.md, the omakase pair (test-kitchen, kitchen-sink) commits " +
		"brainstorm-context.md and the three design-explore-* files. A shared `git add` would " +
		"name a file the workflow never wrote.",
	"CommitPlan.md": "dotpowers-simple has no AuditPlanSpec node, so docs/plans/plan-audit.txt " +
		"never exists there; the other six stage it.",
	"ExploreIdea.md": "the output file differs: the interactive family writes " +
		"docs/plans/brainstorm.md (grepped by CheckBrainstormDone.sh), the omakase pair writes " +
		"docs/plans/brainstorm-context.md for the three design explorers.",
	"ImplementTask.md": "interactive workflows let the implementer ask a question through " +
		"docs/plans/implementer-status.txt (CheckImplementerReady routes it to a human gate); " +
		"the two -auto workflows run headless and must decide on their own.",
}

// examplePromptCopySets lists the prompt basenames that must stay byte-identical
// across the listed workflow prompt dirs. One set = the dirs that ship one
// text; the sets partition the family's shared prompts (the 22 that had drifted
// was reconciled to one text per set in #835).
var examplePromptCopySets = []exampleCopySet{
	{
		name: "dotpowers family (7 workflows)",
		dirs: promptDirs("dotpowers", "dotpowers-auto", "dotpowers-simple", "dotpowers-simple-auto",
			"test-kitchen", "scenario-testing", "kitchen-sink"),
		files: []string{"CreatePR.md", "DebugInvestigate.md", "DraftPlan.md", "FailureSummary.md",
			"ReplanTask.md", "SetupProject.md", "SpecReview.md"},
	},
	{
		// dotpowers-simple has no plan-audit node, so it shares 4 of the
		// others' prompts but not CommitPlan.md (see examplePromptDivergences).
		name: "dotpowers family without dotpowers-simple",
		dirs: promptDirs("dotpowers", "dotpowers-auto", "dotpowers-simple-auto",
			"test-kitchen", "scenario-testing", "kitchen-sink"),
		files: []string{"AuditPlanSpec.md", "CommitPlan.md", "PatchPlan.md", "QualityReview.md"},
	},
	{
		name: "interactive + auto brainstorm.md family",
		dirs: promptDirs("dotpowers", "dotpowers-auto", "dotpowers-simple", "dotpowers-simple-auto",
			"scenario-testing"),
		files: []string{"CommitBrief.md", "ExploreIdea.md", "WriteDesignBrief.md"},
	},
	{
		name: "review consensus family",
		dirs: promptDirs("dotpowers", "dotpowers-auto", "test-kitchen", "scenario-testing", "kitchen-sink"),
		files: []string{"CritiqueGPTOnGemini.md", "CritiqueGPTOnOpus.md", "CritiqueGeminiOnGPT.md",
			"CritiqueGeminiOnOpus.md", "CritiqueOpusOnGPT.md", "CritiqueOpusOnGemini.md",
			"FinalReviewGPT.md", "FinalReviewGemini.md", "FinalReviewOpus.md", "ReviewConsensus.md"},
	},
	{
		name:  "human-gate family",
		dirs:  promptDirs("dotpowers", "dotpowers-simple", "test-kitchen", "scenario-testing"),
		files: []string{"IncorporateDesignFeedback.md", "ResumeAfterHelp.md"},
	},
	{
		name:  "interactive implement family",
		dirs:  promptDirs("dotpowers", "dotpowers-simple", "scenario-testing"),
		files: []string{"ImplementTask.md", "RefineUnderstanding.md"},
	},
	{
		name:  "headless implement family",
		dirs:  promptDirs("dotpowers-auto", "dotpowers-simple-auto"),
		files: []string{"ImplementTask.md"},
	},
	{
		name:  "auto recovery family",
		dirs:  promptDirs("dotpowers-auto", "dotpowers-simple-auto", "kitchen-sink"),
		files: []string{"AutoRecover.md"},
	},
	{
		name:  "auto brainstorm family",
		dirs:  promptDirs("dotpowers-auto", "dotpowers-simple-auto"),
		files: []string{"AutoBrainstorm.md"},
	},
	{
		name:  "dotpowers-simple final review",
		dirs:  promptDirs("dotpowers-simple", "dotpowers-simple-auto"),
		files: []string{"FinalReview.md"},
	},
	{
		// The canonical text is the scenario-extraction subgraph's; scenario-testing
		// already shipped it and kitchen-sink's copies were reconciled to it in #835.
		name:  "scenario family",
		dirs:  promptDirs("scenario-testing", "kitchen-sink"),
		files: []string{"ExtractScenarioPatterns.md", "FixScenarioFailures.md", "WriteScenarios.md"},
	},
	{
		// kitchen-sink's copies are the ones the design-review-parallel and
		// implementation-cookoff subgraphs ship; test-kitchen's were reconciled to
		// them in #835. PickWinner.md is the exception: test-kitchen's text is the
		// canonical one (it writes READY_TO_IMPLEMENT for its CheckImplementerReady
		// gate and stages with .cookoff/.tracker/.env excluded), so kitchen-sink's
		// copy differs from its orphan subgraph twin until that subgraph is wired.
		name: "omakase cookoff family",
		dirs: promptDirs("test-kitchen", "kitchen-sink"),
		files: []string{"CommitBrief.md", "ConsolidateDesigns.md", "DesignExploreGPT.md",
			"DesignExploreGemini.md", "DesignExploreOpus.md", "ExploreIdea.md",
			"ImplementTaskGPT.md", "ImplementTaskGemini.md", "ImplementTaskOpus.md", "PickWinner.md"},
	},
	{
		name: "megaplan",
		dirs: promptDirs("megaplan", "megaplan_quality"),
		files: []string{"CaptureInterview.md", "CompareArchitectures.md", "CritiqueClaudeOnCodex.md",
			"CritiqueClaudeOnGemini.md", "CritiqueCodexOnClaude.md", "CritiqueCodexOnGemini.md",
			"CritiqueGeminiOnClaude.md", "CritiqueGeminiOnCodex.md", "DraftClaude.md", "DraftCodex.md",
			"DraftGemini.md", "ExtractBestIdeas.md", "IntentClaude.md", "IntentCodex.md",
			"IntentGemini.md", "OrientConventions.md", "OrientLedger.md", "OrientRecent.md",
			"OrientSeedExplore.md", "QuestionsClaude.md", "QuestionsCodex.md", "QuestionsGemini.md",
			"ReviseClaude.md", "ReviseCodex.md", "ReviseGemini.md", "SkipInterview.md",
			"SynthesizeCritiques.md", "SynthesizeOrientation.md", "WriteFinalSprint.md",
			"WriteMergeNotes.md"},
	},
}

// promptDirs prefixes each workflow dir with the prompts/ root so a prompt set
// and a script set share one dir spelling.
func promptDirs(workflows ...string) []string {
	dirs := make([]string, 0, len(workflows))
	for _, wf := range workflows {
		dirs = append(dirs, filepath.Join("prompts", wf))
	}
	return dirs
}

func TestExampleScriptCopiesStayIdentical(t *testing.T) {
	assertCopiesIdentical(t, exampleScriptCopySets)
}

func TestExamplePromptCopiesStayIdentical(t *testing.T) {
	assertCopiesIdentical(t, examplePromptCopySets)
}

// assertCopiesIdentical fails when any copy in a set differs from the set's
// first dir — the copies must stay byte-identical (fix once, copy to every dir).
func assertCopiesIdentical(t *testing.T, sets []exampleCopySet) {
	t.Helper()
	for _, set := range sets {
		if len(set.dirs) < 2 {
			t.Errorf("%s: a copy set needs at least two dirs, got %v", set.name, set.dirs)
			continue
		}
		if len(set.files) == 0 {
			t.Errorf("%s: a copy set needs at least one file", set.name)
			continue
		}
		for _, file := range set.files {
			refPath := filepath.Join("..", "examples", set.dirs[0], file)
			ref, err := os.ReadFile(refPath)
			if err != nil {
				t.Errorf("%s: %v", set.name, err)
				continue
			}
			for _, dir := range set.dirs[1:] {
				path := filepath.Join("..", "examples", dir, file)
				got, err := os.ReadFile(path)
				if err != nil {
					t.Errorf("%s: %v", set.name, err)
					continue
				}
				refCmp, gotCmp := ref, got
				if set.libRelative {
					refCmp = normalizeLibPath(ref, filepath.Base(set.dirs[0]))
					gotCmp = normalizeLibPath(got, filepath.Base(dir))
				}
				if !bytes.Equal(refCmp, gotCmp) {
					t.Errorf("%s: %s drifted from %s — the copies must stay byte-identical (fix once, copy to every dir)", set.name, path, refPath)
				}
			}
		}
	}
}

// TestExamplePromptCopiesCoverEverySharedPrompt is the inventory half of the
// prompt guard (#835): a prompt basename that two or more family workflows
// ship must either be one text locked by examplePromptCopySets, or a
// documented divergence. A new fork fails here even if no set lists it yet,
// and a stale divergence entry fails once the copies are unified.
func TestExamplePromptCopiesCoverEverySharedPrompt(t *testing.T) {
	// basename -> workflow dir -> content
	shared := map[string]map[string][]byte{}
	for _, wf := range examplePromptFamilyDirs {
		dir := filepath.Join("..", "examples", "prompts", wf)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}
			body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				t.Fatalf("read %s/%s: %v", dir, entry.Name(), err)
			}
			if shared[entry.Name()] == nil {
				shared[entry.Name()] = map[string][]byte{}
			}
			shared[entry.Name()][wf] = body
		}
	}

	for _, name := range sortedKeys(shared) {
		byDir := shared[name]
		if len(byDir) < 2 {
			continue // a lone prompt cannot drift from anything
		}
		classes := contentClasses(byDir)
		if len(classes) == 1 {
			if _, documented := examplePromptDivergences[name]; documented {
				t.Errorf("%s is listed in examplePromptDivergences but every copy is identical — drop the entry", name)
			}
			if !promptSetCovers(name, byDir) {
				t.Errorf("%s is shared by %s and identical, but no examplePromptCopySets entry locks it", name, sortedKeys(byDir))
			}
			continue
		}
		reason, documented := examplePromptDivergences[name]
		if !documented {
			t.Errorf("%s has %d different texts across %s and is not in examplePromptDivergences — reconcile the copies or document the divergence with its reason",
				name, len(classes), sortedKeys(byDir))
			continue
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("%s is in examplePromptDivergences without a reason", name)
		}
		for _, class := range classes {
			if len(class) >= 2 && !promptSetCovers(name, class) {
				t.Errorf("%s: copies in %s are identical but no examplePromptCopySets entry locks them together", name, sortedKeys(class))
			}
		}
	}
}

// promptSetCovers reports whether some prompt copy set lists `name` and holds
// every dir in `dirs`.
func promptSetCovers(name string, dirs map[string][]byte) bool {
	for _, set := range examplePromptCopySets {
		found := false
		for _, file := range set.files {
			if file == name {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		inSet := map[string]bool{}
		for _, dir := range set.dirs {
			inSet[filepath.Base(dir)] = true
		}
		covered := true
		for wf := range dirs {
			if !inSet[wf] {
				covered = false
				break
			}
		}
		if covered {
			return true
		}
	}
	return false
}

// contentClasses groups a basename's workflow dirs by identical content.
func contentClasses(byDir map[string][]byte) []map[string][]byte {
	var classes []map[string][]byte
	for _, wf := range sortedKeys(byDir) {
		placed := false
		for i := range classes {
			for _, other := range classes[i] {
				if bytes.Equal(other, byDir[wf]) {
					classes[i][wf] = byDir[wf]
					placed = true
					break
				}
			}
			if placed {
				break
			}
		}
		if !placed {
			classes = append(classes, map[string][]byte{wf: byDir[wf]})
		}
	}
	return classes
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// normalizeLibPath replaces a copy's own scripts/<dir>/lib path with a
// placeholder so two copies that differ only in which lib they source compare
// equal.
func normalizeLibPath(b []byte, dir string) []byte {
	return bytes.ReplaceAll(b, []byte("scripts/"+dir+"/lib"), []byte("scripts/<workflow>/lib"))
}
