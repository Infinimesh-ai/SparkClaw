package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

func workflowCapacityFromConfig(cfg config.Config) workflowprofile.Capacity {
	compaction, maximum := cfg.RunObservationBudget()
	return workflowprofile.Capacity{
		CompactionBytes:     compaction,
		MaxObservationBytes: maximum,
		EnvelopeBytes:       cfg.ObservationSummaryBytes(),
	}
}

func (r workflowProfileRegistry) WithCapacity(capacity workflowprofile.Capacity) workflowProfileRegistry {
	r.capacity = capacity
	return r
}
