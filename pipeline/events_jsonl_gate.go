// ABOUTME: Maps the gate lifecycle payload onto the activity.jsonl entry (#509).
// ABOUTME: Kept separate so the gate schema can grow without inflating events_jsonl.go.
package pipeline

// applyGateFields copies the gate lifecycle payload into the log entry (#509).
func applyGateFields(entry *jsonlLogEntry, g *GateDetail) {
	entry.GateID = g.GateID
	entry.GateMode = g.Mode
	entry.GateLabel = g.Label
	entry.GatePrompt = g.Prompt
	entry.GateResponse = g.Response
	entry.GateOutcome = g.Outcome
	entry.GateActor = g.Actor
	entry.GateTimedOut = g.TimedOut
	entry.GateResolution = g.Resolution
	entry.GateFingerprint = g.Fingerprint
	entry.GateNode = g.Node
	entry.GateScopePath = gateCopy(g.ScopePath)
	entry.GateWaiting = g.Waiting
	entry.GateAnswerCommand = g.AnswerCommand
	// Copy slices to defend against later mutation of the source payload.
	entry.GateChoices = gateCopy(g.Choices)
	entry.GateDefault = g.Default
	entry.GateOptions = gateCopy(g.Options)
	entry.GateAttachments = gateCopy(g.Attachments)
	entry.GateStatus = gateCopy(g.Status)
	entry.GateQuestions = gateCopy(g.Question)
	if g.Error != "" && entry.Error == "" {
		entry.Error = g.Error
	}
}

// gateCopy returns a defensive copy of src, nil when src is empty (keeps the
// omitempty/nil behavior of the log fields).
func gateCopy[T any](src []T) []T {
	if len(src) == 0 {
		return nil
	}
	return append([]T(nil), src...)
}
