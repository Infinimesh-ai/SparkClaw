package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

// workflowCapacity carries the model-capacity quantities that size the call
// caps a plan freezes. All three come from the capacity profile, so swapping
// models changes the caps without a code change.
type workflowCapacity struct {
	// CompactionBytes is the run observation compaction threshold (C): every
	// observation below it is still in full when the model judges.
	CompactionBytes int `json:"compaction_bytes"`
	// MaxObservationBytes is the run observation hard maximum (M).
	MaxObservationBytes int `json:"max_observation_bytes"`
	// EnvelopeBytes is one observation envelope (E).
	EnvelopeBytes int `json:"envelope_bytes"`
}

func workflowCapacityFromConfig(cfg config.Config) workflowCapacity {
	compaction, maximum := cfg.RunObservationBudget()
	return workflowCapacity{
		CompactionBytes:     compaction,
		MaxObservationBytes: maximum,
		EnvelopeBytes:       cfg.ObservationSummaryBytes(),
	}
}

// fixedResultCap is the cap of a call whose result has a declared size: as
// many calls as fit the compaction threshold, at least one, at most ceiling.
func (c workflowCapacity) fixedResultCap(actionBytes, ceiling int) int {
	value := 0
	if actionBytes > 0 {
		value = c.CompactionBytes / actionBytes
	}
	return clampWorkflowCap(value, ceiling)
}

// envelopeCap is the cap of a call whose result is bounded by the
// observation envelope: the envelope scales with the window, so the value is
// M / E on any model.
func (c workflowCapacity) envelopeCap(ceiling int) int {
	value := 0
	if c.EnvelopeBytes > 0 {
		value = c.MaxObservationBytes / c.EnvelopeBytes
	}
	return clampWorkflowCap(value, ceiling)
}

func clampWorkflowCap(value, ceiling int) int {
	if ceiling > 0 && value > ceiling {
		value = ceiling
	}
	if value > maxWorkflowStageCap {
		value = maxWorkflowStageCap
	}
	if value < 1 {
		value = 1
	}
	return value
}

// maxWorkflowStageCap is the stage-count cap no derived budget may exceed.
const maxWorkflowStageCap = 128

// workflowCapacityProfile resolves a plan whose caps depend on the model
// context capacity. Resolve without capacity uses the zero capacity, which
// yields the minimum caps.
type workflowCapacityProfile interface {
	ResolveWithCapacity(app.RouteDecision, string, workflowCapacity) (app.IntentEnvelope, app.WorkflowPlan, error)
}

func (r workflowProfileRegistry) WithCapacity(capacity workflowCapacity) workflowProfileRegistry {
	r.capacity = capacity
	return r
}
