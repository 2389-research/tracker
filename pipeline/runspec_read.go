// ABOUTME: Reads the spec artifacts WriteSpecArtifacts stored back out of a run directory.
// ABOUTME: Feeds run.json's spec block: redacted params and content-addressed inputs.
package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// readSpecParams reads back the redacted params written by WriteSpecArtifacts.
// Values are already redacted on disk, so the manifest carries the placeholder
// rather than the secret. Absent or unreadable file means the run passed no
// params (or predates the params file) — nil, not an empty map, so the
// manifest's omitempty keeps it out.
func readSpecParams(runDir string) map[string]string {
	data, err := os.ReadFile(filepath.Join(runDir, SpecParamsFile)) //nolint:gosec // composed from a validated run dir
	if err != nil {
		return nil
	}
	var params map[string]string
	if err := json.Unmarshal(data, &params); err != nil {
		return nil
	}
	if len(params) == 0 {
		return nil
	}
	return params
}

// readSpecInputs lists stored input documents by digest.
func readSpecInputs(runDir string) []SpecInput {
	entries, err := os.ReadDir(filepath.Join(runDir, SpecInputsDir))
	if err != nil {
		return nil
	}
	out := make([]SpecInput, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := filepath.Ext(name)
		in := SpecInput{
			Name:   name,
			SHA256: strings.TrimSuffix(name, ext),
			Ext:    ext,
		}
		if info, err := e.Info(); err == nil {
			in.Size = int(info.Size())
		}
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SHA256 < out[j].SHA256 })
	if len(out) == 0 {
		return nil
	}
	return out
}
