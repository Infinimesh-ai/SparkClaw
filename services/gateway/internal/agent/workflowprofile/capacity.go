package workflowprofile

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// Capacity carries the model-capacity quantities that size the call
// caps a plan freezes. All three come from the capacity profile, so swapping
// models changes the caps without a code change.
type Capacity struct {
	// CompactionBytes is the run observation compaction threshold (C): every
	// observation below it is still in full when the model judges.
	CompactionBytes int `json:"compaction_bytes"`
	// MaxObservationBytes is the run observation hard maximum (M).
	MaxObservationBytes int `json:"max_observation_bytes"`
	// EnvelopeBytes is one observation envelope (E).
	EnvelopeBytes int `json:"envelope_bytes"`
	// VisualPointing reports a Fast lane model with a configured image point
	// space: a browser step may then locate a control the snapshot does not
	// list on a screenshot.
	VisualPointing bool `json:"visual_pointing,omitempty"`
}

// FixedResultCap is the cap of a call whose result has a declared size: as
// many calls as fit the compaction threshold, at least one, at most ceiling.
func (c Capacity) FixedResultCap(actionBytes, ceiling int) int {
	value := 0
	if actionBytes > 0 {
		value = c.CompactionBytes / actionBytes
	}
	return ClampCap(value, ceiling)
}

// EnvelopeCap is the cap of a call whose result is bounded by the
// observation envelope: the envelope scales with the window, so the value is
// M / E on any model.
func (c Capacity) EnvelopeCap(ceiling int) int {
	value := 0
	if c.EnvelopeBytes > 0 {
		value = c.MaxObservationBytes / c.EnvelopeBytes
	}
	return ClampCap(value, ceiling)
}

func ClampCap(value, ceiling int) int {
	if ceiling > 0 && value > ceiling {
		value = ceiling
	}
	if value > MaxStageCap {
		value = MaxStageCap
	}
	if value < 1 {
		value = 1
	}
	return value
}

// MaxStageCap is the stage-count cap no derived budget may exceed.
const MaxStageCap = 128

// CapacityProfile resolves a plan whose caps depend on the model context
// capacity. Resolve without capacity uses the zero capacity, which yields the
// minimum caps.
type CapacityProfile interface {
	ResolveWithCapacity(app.RouteDecision, string, Capacity) (app.IntentEnvelope, app.WorkflowPlan, error)
}
