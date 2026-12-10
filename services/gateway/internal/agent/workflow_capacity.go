package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

// workflowCapacity carries the model-capacity quantities that size the call
// caps a plan freezes.
type workflowCapacity = workflowprofile.Capacity

func workflowCapacityFromConfig(cfg config.Config) workflowCapacity {
	compaction, maximum := cfg.RunObservationBudget()
	return workflowCapacity{
		CompactionBytes:     compaction,
		MaxObservationBytes: maximum,
		EnvelopeBytes:       cfg.ObservationSummaryBytes(),
	}
}

// maxWorkflowStageCap is the stage-count cap no derived budget may exceed.
const maxWorkflowStageCap = workflowprofile.MaxStageCap

// workflowCapacityProfile resolves a plan whose caps depend on the model
// context capacity.
type workflowCapacityProfile = workflowprofile.CapacityProfile

func (r workflowProfileRegistry) WithCapacity(capacity workflowCapacity) workflowProfileRegistry {
	r.capacity = capacity
	return r
}
