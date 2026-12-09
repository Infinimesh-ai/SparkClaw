package app

// GatherJudge names who decides that a gathering node has enough evidence.
type GatherJudge string

const (
	// GatherJudgeModel lets the model judge sufficiency above the floor.
	GatherJudgeModel GatherJudge = "model"
	// GatherJudgeStructural keeps the Profile's typed completion rule; the
	// node only gains the ledger, deduplication and the gap statement.
	GatherJudgeStructural GatherJudge = "structural"
)

// GatherExhaustion decides what an exhausted gathering node does.
type GatherExhaustion string

const (
	GatherExhaustedPartial GatherExhaustion = "partial"
	GatherExhaustedBlock   GatherExhaustion = "block"
)

// GatherMaxActionsCeiling bounds any declared per-capability ceiling.
const GatherMaxActionsCeiling = 12

// GatherFloor is evidence that must exist before the model may judge the
// node sufficient: at least Min outcome refs of RefKind.
type GatherFloor struct {
	RefKind string `json:"ref_kind"`
	Min     int    `json:"min"`
	// Capability is the gathering capability whose completed call yields
	// this evidence. The step contract names its tools, so the model knows
	// what meets the floor.
	Capability string `json:"capability"`
	// Alternatives are other gathering capabilities whose completed call
	// yields the same evidence, such as a whole-source summary beside a
	// range read.
	Alternatives []string `json:"alternatives,omitempty"`
}

// GatherRound makes a model-judged node gather in rounds. A round is a
// Profile's own sequence of stages that ends when the Profile assesses it
// complete; the model judges only between rounds. A round the Profile
// proves sufficient structurally ends the node without a judgment.
type GatherRound struct {
	// Stage and Scope are where the next round starts.
	Stage string          `json:"stage"`
	Scope CapabilityScope `json:"scope"`
}

type NodeGather struct {
	Judge GatherJudge `json:"judge"`
	// Capabilities are the read-only capabilities the loop may call.
	Capabilities []string      `json:"capabilities"`
	Floor        []GatherFloor `json:"floor,omitempty"`
	// ActionBytes declares the observation bytes one call of a capability
	// adds. A capability without a value is bounded by the observation
	// envelope.
	ActionBytes map[string]int `json:"action_bytes,omitempty"`
	// MaxActions is an optional hard ceiling per capability.
	MaxActions int `json:"max_actions,omitempty"`
	// Caps holds the per-capability call caps derived from the model
	// capacity when the plan is frozen; a resumed run keeps them.
	Caps map[string]int `json:"caps"`
	// FrozenFirst runs the first call directly with Runtime-bound
	// arguments, without a model step.
	FrozenFirst bool             `json:"frozen_first,omitempty"`
	OnExhausted GatherExhaustion `json:"on_exhausted"`
	// Round is set when the node gathers in rounds.
	Round *GatherRound `json:"round,omitempty"`
}

// GatherVerdictStatus is the judge's verdict on the gathered evidence.
type GatherVerdictStatus string

const (
	GatherSufficient  GatherVerdictStatus = "sufficient"
	GatherPartial     GatherVerdictStatus = "partial"
	GatherUnavailable GatherVerdictStatus = "unavailable"
)

// Gather verdict reason codes set by Runtime rather than the judge.
const (
	GatherReasonJudged     = "judged"
	GatherReasonExhausted  = "gather_limit_reached"
	GatherReasonDuplicates = "repeated_calls"
	// GatherReasonStructural marks a node the Profile's typed result proved
	// complete without a judgment.
	GatherReasonStructural = "structural"
)

type GatherVerdict struct {
	Status GatherVerdictStatus `json:"status"`
	// Missing lists short phrases for what was not obtained. They are used
	// only in the closing statement, never as facts.
	Missing []string `json:"missing,omitempty"`
	Reason  string   `json:"reason"`
}

// NodeGatherState is the persisted progress of one gathering node.
type NodeGatherState struct {
	// Calls counts executed calls per capability against Caps.
	Calls map[string]int `json:"calls,omitempty"`
	// Duplicates counts rejected duplicate calls; they consume no budget.
	Duplicates int            `json:"duplicates,omitempty"`
	Evidence   map[string]int `json:"evidence,omitempty"`
	Verdict    *GatherVerdict `json:"verdict,omitempty"`
	// Rounds counts completed rounds of a round-gathering node.
	Rounds int `json:"rounds,omitempty"`
	// Past keeps the verdicts of earlier items of a repeated node; each item
	// gathers under fresh caps.
	Past []GatherItemVerdict `json:"past,omitempty"`
}

// GatherItemVerdict is the verdict one repeated item ended with.
type GatherItemVerdict struct {
	Item    string        `json:"item"`
	Calls   int           `json:"calls"`
	Verdict GatherVerdict `json:"verdict"`
}

// GatherEntry is one ledger record.
type GatherEntry struct {
	Fingerprint  string         `json:"fingerprint"`
	Tool         string         `json:"tool"`
	CallID       string         `json:"call_id"`
	NodeID       WorkflowNodeID `json:"node_id"`
	Status       ToolCallStatus `json:"status"`
	ResultDigest string         `json:"result_digest,omitempty"`
	Generation   int            `json:"generation"`
}

// GatherLedger is the run-level record of executed calls. Generation
// advances with every non-read call, so earlier entries stop matching.
type GatherLedger struct {
	Generation int           `json:"generation"`
	Entries    []GatherEntry `json:"entries,omitempty"`
}
