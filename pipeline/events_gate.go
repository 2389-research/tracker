// ABOUTME: Gate lifecycle payload types — GateDetail on gate_opened/gate_resolved (#509),
// ABOUTME: plus the structured GateOption / GateAttachment / GateStatus / GateQuestion a front-end renders from.
package pipeline

// GateMaxPromptBytes caps the resolved gate prompt carried on GateDetail.
// A gate prompt can embed an entire upstream agent response (the human handler
// appends ctx.last_response), and this payload lands on every activity.jsonl
// line for the gate — so the tail beyond the cap is dropped. Consumers that
// need the full text read it from the gate node's prompt plus context.
const GateMaxPromptBytes = 4096

// GateMaxAttachmentBytes caps one attachment's Content on GateDetail (#788).
// An attachment can carry a whole document, so the tail beyond the cap is
// truncated and the entry's Truncated flag set — never dropped silently.
const GateMaxAttachmentBytes = 256 * 1024

// GateMaxAttachmentsTotalBytes caps the sum of Content across every
// attachment on one gate (#788). Attachments past the remaining budget keep
// their Name with an empty Content and Truncated true.
const GateMaxAttachmentsTotalBytes = 1024 * 1024

// GateMaxStatusTokens caps the number of GateStatusToken entries carried on a
// gate (#790). The block is a compact summary, not a document: tokens past the
// cap are dropped (the rest of the JSON document is still validated).
const GateMaxStatusTokens = 32

// GateDetail is the payload for EventGateOpened and EventGateResolved (#509).
//
// GateID correlates the pair: generated when the gate opens, repeated on the
// resolution, scoped to one open/resolve pair (a loop re-entry gets a fresh ID).
// Open-time fields (Mode, Label, Prompt, Choices) describe the question;
// resolve-time fields (Response, Outcome, Actor, TimedOut, Error) describe the
// answer. The two sets are disjoint in practice, but Mode is repeated on the
// resolution so a consumer can interpret Response without joining.
type GateDetail struct {
	GateID string `json:"gate_id"`
	// Mode is the gate's HumanConfig mode: "choice" (the default), "freeform",
	// "yes_no", or "interview".
	Mode string `json:"mode,omitempty"`
	// Label is the gate node's short title (node.Label) — the question, without
	// the appended prompt body or upstream context.
	Label string `json:"label,omitempty"`
	// Prompt is the fully resolved prompt shown to the responder: label, plus
	// the authored prompt body, plus upstream context, after variable
	// expansion. Truncated to GateMaxPromptBytes.
	Prompt string `json:"prompt,omitempty"`
	// Choices are the selectable options derived from outgoing edge labels.
	// Empty for an unlabeled freeform gate; ["Yes","No"] for yes_no mode.
	// Kept for consumers that predate Options; the two are always in lockstep.
	Choices []string `json:"choices,omitempty"`
	// Default is the option an unattended run (--auto-approve / timeout_action
	// default) picks: the node's declared `default:`, or "Yes" in yes_no mode.
	// Empty when the gate declares none.
	Default string `json:"default,omitempty"`
	// Options is the structured form of Choices (#631): one entry per outgoing
	// labeled edge (or the fixed pair in yes_no mode), carrying the routing
	// target, the default flag, and the edge's override/restart facts, so a
	// consumer renders buttons from structure instead of parsing Prompt.
	// Nil for an unlabeled freeform gate and for interview mode.
	Options []GateOption `json:"options,omitempty"`
	// Attachments are the named documents a workflow attached to this gate
	// (#788): read by the human handler from the context key named by the
	// node's attachments_key attr (default gate_attachments), bounded, and in
	// input order. The responder's prompt renders them as ===== <name> =====
	// sections after the authored prompt. Nil when the workflow attached none.
	Attachments []GateAttachment `json:"attachments,omitempty"`
	// Status is the gate's structured status block (#790): read by the human
	// handler from the context key named by the node's status_key attr
	// (default gate_status) as a JSON object of key -> scalar, bounded and in
	// JSON document order (e.g. milestones/coverage_gaps/status for a plan
	// gate, or branches_passed/branches_total for a review gate). The
	// responder's prompt renders it as one compact line above the prompt body
	// and attachment sections. Nil when the workflow set no status block.
	Status []GateStatusToken `json:"status,omitempty"`
	// Question is the parsed question set for an interview-mode gate — what the
	// responder is actually shown, which in that mode is NOT Prompt (the
	// interview handler passes parsed questions to AskInterview and never shows
	// the node prompt). Nil for every other mode, and for an interview gate
	// that parsed zero questions and fell back to freeform against Prompt.
	Question []GateQuestion `json:"questions,omitempty"`
	// Response is what came back: the selected choice/label in choice and
	// yes_no modes, the entered text in freeform mode, or the markdown answer
	// summary in interview mode. Empty when the gate failed to resolve.
	Response string `json:"response,omitempty"`
	// Outcome is the gate's resulting Outcome.Status ("success" / "fail").
	Outcome string `json:"outcome,omitempty"`
	// Actor is the interviewer classification that answered (human, autopilot,
	// webhook, unknown) — the same value carried on OverrideDetail.Actor.
	Actor Actor `json:"actor,omitempty"`
	// TimedOut is true when the gate's timeout fired and the timeout_action
	// decided the outcome rather than a responder.
	TimedOut bool `json:"timed_out,omitempty"`
	// Error is non-empty when the gate failed to collect an answer at all
	// (e.g. the bound interviewer does not support the node's mode).
	Error string `json:"error,omitempty"`
	// Resolution is GateResolutionPaused when the gate paused the run (pause
	// mode) instead of being answered; empty otherwise.
	Resolution string `json:"resolution,omitempty"`
	// Fingerprint identifies the question a paused gate asked
	// (pipeline.GateFingerprint); set with Resolution "paused".
	Fingerprint string `json:"fingerprint,omitempty"`
	// Set on gate_paused only: the waiting gate's node (the event's NodeID is
	// the node the run paused at, which for a branch gate is its parallel
	// node), its scope path, how many gates wait, and the `tracker answer`
	// command that answers them all.
	Node          string   `json:"node,omitempty"`
	ScopePath     []string `json:"scope_path,omitempty"`
	Waiting       int      `json:"waiting,omitempty"`
	AnswerCommand string   `json:"answer_command,omitempty"`
}

// GateResolutionPaused marks a gate that paused the run rather than being
// answered (GateDetail.Resolution).
const GateResolutionPaused = "paused"

// Gate option meanings (#631). Derived by the engine so every front-end
// renders the same semantics the engine routes on: GateMeaningReject is the
// same classification that makes a gate → exit selection terminate the run
// `fail` (#633); GateMeaningApprove covers an audited `override: true` edge
// and the small affirmative label set. An empty Meaning is a neutral option
// (e.g. "adjust", "retry").
const (
	GateMeaningApprove = "approve"
	GateMeaningReject  = "reject"
)

// GateOption is one selectable option of a human gate, derived from the
// node's outgoing edges and its declared default (#631). Label is what the
// responder answers with (the edge label — the same string Choices carries).
type GateOption struct {
	Label string `json:"label"`
	// Choice is the edge's stable DIP150 routing key when it declares one; the
	// engine routes on it instead of Label. A responder may answer with either.
	Choice string `json:"choice,omitempty"`
	// Target is the node this option routes to (edge.To). Empty for the fixed
	// yes_no pair, which routes on ctx.outcome rather than a labeled edge.
	Target string `json:"target,omitempty"`
	// Default is true for the option an unattended run picks.
	Default bool `json:"default,omitempty"`
	// Override is true when the edge is an audited validation override.
	Override bool `json:"override,omitempty"`
	// Restart is true when the edge loops back (`restart: true`) — an
	// "adjust and try again" option rather than a forward one.
	Restart bool `json:"restart,omitempty"`
	// Meaning is GateMeaningApprove, GateMeaningReject, or "" (neutral).
	Meaning string `json:"meaning,omitempty"`
}

// GateAttachment is one named document carried on a gate (#788) — the
// structured form of the ===== file ===== prose blobs workflows used to
// concatenate into the gate prompt. Name is the document's title (trimmed,
// control runes dropped, length-bounded); Content is its text, capped per
// attachment and in total (see GateMaxAttachmentBytes /
// GateMaxAttachmentsTotalBytes); Truncated is true when the cap cut Content.
// The content is responder-visible text only — it is never interpolated into a
// shell command or any other interpreted context.
type GateAttachment struct {
	Name      string `json:"name"`
	Content   string `json:"content,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// GateStatusToken is one key/value pair of a gate's status block (#790). Key
// is the trimmed, control-stripped, length-bounded label; Value is a bounded
// scalar rendered compactly (numbers and bools in their JSON spelling). Both
// are responder-visible text only — never interpolated into a shell command
// and JSON-escaped on the wire.
type GateStatusToken struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// GateQuestion is one question of an interview-mode gate, as parsed from the
// upstream agent's output and presented to the responder. ID matches the answer
// ID in the resolved interview result ("q<index>"), so a consumer can map an
// answer back to the question that produced it.
type GateQuestion struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Context string   `json:"context,omitempty"`
	Options []string `json:"options,omitempty"`
	IsYesNo bool     `json:"is_yes_no,omitempty"`
}
