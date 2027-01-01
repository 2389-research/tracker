// ABOUTME: Shared schema for tracker-swebench per-instance `<id>.log` files — key constants, writer, and parser.
// ABOUTME: Used by the run loop (writer) and `analyze` (parser) so the two sides cannot drift apart.
package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/2389-research/tracker/cmd/tracker-swebench/internal/agentsummary"
)

// Per-instance log keys. The writer emits `key: value` lines; the parser reads
// them back by these names. Keep all key literals here.
const (
	logKeyInstanceID           = "instance_id"
	logKeyElapsed              = "elapsed"
	logKeyTurns                = "turns"
	logKeyInputTokens          = "input_tokens"
	logKeyOutputTokens         = "output_tokens"
	logKeyWritePredictionError = "write_prediction_error"
	logKeyError                = "error"
)

// instanceLogScanMaxBytes bounds one line of a per-instance log. Error lines
// may carry a multi-line stderr dump, so give the scanner a generous buffer.
const instanceLogScanMaxBytes = 1 * 1024 * 1024

// writeInstanceRunLog writes the per-instance summary log. predErr, when
// non-nil, records a prediction-write failure in the log body.
func writeInstanceRunLog(logsDir string, inst Instance, elapsed time.Duration, summary agentsummary.Summary, runErr, predErr error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", logKeyInstanceID, inst.InstanceID)
	fmt.Fprintf(&b, "%s: %s\n", logKeyElapsed, elapsed)
	fmt.Fprintf(&b, "%s: %d\n", logKeyTurns, summary.Turns)
	fmt.Fprintf(&b, "%s: %d\n", logKeyInputTokens, summary.InputTokens)
	fmt.Fprintf(&b, "%s: %d\n", logKeyOutputTokens, summary.OutputTokens)
	if predErr != nil {
		fmt.Fprintf(&b, "%s: %v\n", logKeyWritePredictionError, predErr)
	}
	if runErr != nil {
		fmt.Fprintf(&b, "%s: %v\n", logKeyError, runErr)
	}
	logPath := filepath.Join(logsDir, inst.InstanceID+".log")
	if err := os.WriteFile(logPath, []byte(b.String()), 0o644); err != nil {
		// Best-effort: a log write failure must not abort the run loop.
		log.Printf("[%s] write log: %v", inst.InstanceID, err)
	}
}

// parseInstanceLog extracts known `key: value` pairs from a tracker-swebench
// per-instance log file. Unknown keys (including legacy keys from older runs)
// are ignored. Errors in one line don't stop the parse — we collect what we
// can.
func parseInstanceLog(path string, d *perInstanceData) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, instanceLogScanMaxBytes), instanceLogScanMaxBytes)

	// The "error:" field is intentionally collected across the rest of the
	// file — the harness writes it last and doesn't cap its length. But for
	// classification we only need the first ~8KB.
	var errorBuf strings.Builder
	inErrorSection := false

	for sc.Scan() {
		if inErrorSection {
			appendLogErrorLine(&errorBuf, sc.Text())
			continue
		}
		k, v := splitKV(sc.Text())
		if k == logKeyError {
			inErrorSection = true
			appendLogErrorLine(&errorBuf, v)
			continue
		}
		applyLogField(d, k, v, &errorBuf)
	}
	finishLogError(d, &errorBuf)
	return sc.Err()
}

// appendLogErrorLine appends one line to the capped error message buffer.
func appendLogErrorLine(errorBuf *strings.Builder, line string) {
	if errorBuf.Len() < classifyErrorScanLimit {
		errorBuf.WriteString(line)
		errorBuf.WriteByte('\n')
	}
}

// applyLogField applies one non-error key/value pair to d.
func applyLogField(d *perInstanceData, k, v string, errorBuf *strings.Builder) {
	if k == logKeyWritePredictionError {
		// Treat write-prediction errors as harness errors too.
		if errorBuf.Len() == 0 {
			appendLogErrorLine(errorBuf, v)
		}
		d.ErrorClass = "harness"
		return
	}
	if set, ok := instanceLogFieldSetters[k]; ok {
		set(d, v)
	}
}

// finishLogError folds the collected error text into d and classifies it when
// no explicit class has been recorded yet.
func finishLogError(d *perInstanceData, errorBuf *strings.Builder) {
	if errorBuf.Len() == 0 {
		return
	}
	msg := strings.TrimSpace(errorBuf.String())
	d.ErrorMsg = msg
	if d.ErrorClass == "" {
		d.ErrorClass = classNameFor(classifyRunError(fmt.Errorf("%s", msg)))
	}
}

var instanceLogFieldSetters = map[string]func(*perInstanceData, string){
	logKeyInstanceID:   setLogInstanceID,
	logKeyElapsed:      setLogElapsed,
	logKeyTurns:        setLogTurns,
	logKeyInputTokens:  setLogInputTokens,
	logKeyOutputTokens: setLogOutputTokens,
}

func setLogInstanceID(d *perInstanceData, v string) {
	if d.InstanceID == "" {
		d.InstanceID = v
	}
}

func setLogElapsed(d *perInstanceData, v string) {
	d.Elapsed = v
	d.ElapsedSecs = parseElapsedSecs(v)
}

func setLogTurns(d *perInstanceData, v string) {
	if n, err := strconv.Atoi(v); err == nil {
		d.Turns = n
	}
}

func setLogInputTokens(d *perInstanceData, v string) {
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		d.InputTokens = n
	}
}

func setLogOutputTokens(d *perInstanceData, v string) {
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		d.OutputTokens = n
	}
}

// splitKV parses a "key: value" line. Returns ("", "") for lines without a
// colon so the caller can skip them.
func splitKV(line string) (string, string) {
	idx := strings.Index(line, ":")
	if idx < 0 {
		return "", ""
	}
	return strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:])
}

// parseElapsedSecs converts a Go-style duration string like "2m3s" or "45s",
// as the harness writes it with time.Duration.String(), to whole seconds.
// Returns 0 for unparseable input.
func parseElapsedSecs(s string) int64 {
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return int64(d / time.Second)
}
