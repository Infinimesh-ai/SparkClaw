package config

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"

// Content budgets size the channels that carry persisted tool content into a
// model prompt (workflow finalization and stage evidence provisioning). They
// are shares of the consuming model's input window, so one deployment never
// starves a long-context model nor overflows a short one. Observation
// envelopes are history indexes and stay fixed; run observation accumulation
// is a share of the workflow input window like the other channels.
const (
	// ContentBytesPerToken converts a token share to bytes. Chinese text costs
	// three UTF-8 bytes per rune and roughly one token per rune, so three bytes
	// per token is a near-lower bound for CJK documents and conservative for
	// Latin text. Prompts outside ContextBuilder admission still confirm the
	// rendered request with the model tokenizer before dispatch.
	ContentBytesPerToken = 3
	// FinalEvidenceSharePercent is the input share for completed evidence in
	// a final answer; the remainder covers instructions, the goal and margin.
	FinalEvidenceSharePercent = 60
	// StageEvidenceSharePercent is the input share for evidence provisioned
	// to one workflow step or decision, which also carries tools, history and
	// the newest observations.
	StageEvidenceSharePercent = 30
	// RunObservationCompactionSharePercent and RunObservationMaxSharePercent
	// bound the observations one workflow run accumulates: past the first the
	// run compacts older observations, past the second it stops.
	RunObservationCompactionSharePercent = 15
	RunObservationMaxSharePercent        = 30
	// HistorySharePercent is the input share for the recent conversation in
	// the session snapshot shared by routing, workflow steps and answers.
	HistorySharePercent = 10
	// MaxDocumentExtractionBytes bounds one complete document extraction
	// regardless of model capacity; larger text needs a retrieval strategy.
	MaxDocumentExtractionBytes = 2 << 20

	minContentBudgetBytes = 1024
)

// InputTokens is the context window left after reserving the output budget of
// class. It is zero when the profile cannot serve that class.
func (p ModelProfile) InputTokens(class modelcapacity.OutputBudgetClass) int {
	output := p.OutputBudgets[class]
	if p.ContextTokens <= 0 || output <= 0 || output >= p.ContextTokens {
		return 0
	}
	return p.ContextTokens - output
}

// ContentBudgetBytes converts sharePercent of the class input window to bytes.
func (p ModelProfile) ContentBudgetBytes(class modelcapacity.OutputBudgetClass, sharePercent int) int {
	tokens := p.InputTokens(class) * sharePercent / 100
	return max(minContentBudgetBytes, tokens*ContentBytesPerToken)
}

// FinalEvidenceBytes is the completed-evidence budget of a final answer
// rendered on profile.
func (c Config) FinalEvidenceBytes(profile ModelProfile) int {
	return c.Runtime.capContentBudget(profile.ContentBudgetBytes(modelcapacity.OutputAnswer, FinalEvidenceSharePercent))
}

// StageEvidenceBytes is the provisioned-evidence budget of one workflow step
// or decision rendered on profile.
func (c Config) StageEvidenceBytes(profile ModelProfile) int {
	return c.Runtime.capContentBudget(profile.ContentBudgetBytes(modelcapacity.OutputWorkflowStructured, StageEvidenceSharePercent))
}

// ObservationSummaryBytes is the cap of one observation summary: a quarter
// of the smaller chat lane's stage evidence share, so several fresh
// observations fit one step. A positive runtime value is an operator ceiling.
func (c Config) ObservationSummaryBytes() int {
	derived := min(c.StageEvidenceBytes(c.Model.Fast), c.StageEvidenceBytes(c.Model.Deep)) / 4
	if ceiling := c.Runtime.ObservationSummaryMaxBytes; ceiling > 0 {
		return min(derived, ceiling)
	}
	return derived
}

// RunObservationBudget returns the compaction trigger and the hard cap of
// the observations one workflow run accumulates. Both are shares of the
// smaller chat lane's workflow window; positive runtime values are operator
// ceilings below them.
func (c Config) RunObservationBudget() (compaction, maximum int) {
	window := func(share int) int {
		return min(
			c.Model.Fast.ContentBudgetBytes(modelcapacity.OutputWorkflowStructured, share),
			c.Model.Deep.ContentBudgetBytes(modelcapacity.OutputWorkflowStructured, share),
		)
	}
	maximum = window(RunObservationMaxSharePercent)
	if ceiling := c.Runtime.RunMaxObservationBytes; ceiling > 0 {
		maximum = min(maximum, ceiling)
	}
	compaction = window(RunObservationCompactionSharePercent)
	if ceiling := c.Runtime.RunObservationCompactionBytes; ceiling > 0 {
		compaction = min(compaction, ceiling)
	}
	if compaction >= maximum {
		compaction = maximum / 2
	}
	return compaction, maximum
}

// StageEvidenceShareBytes is percent of the smaller chat lane's stage
// evidence budget, never below floor: the bound of one kind of evidence that
// shares a step with others. The floor is what a short window always kept.
func (c Config) StageEvidenceShareBytes(percent, floor int) int {
	stage := min(c.StageEvidenceBytes(c.Model.Fast), c.StageEvidenceBytes(c.Model.Deep))
	return max(floor, stage*percent/100)
}

// EmailAnalysisInputBytes bounds one mail analysis or presentation request
// on the Fast lane: the stage evidence share, never below the historical
// 48000-byte bound.
func (c Config) EmailAnalysisInputBytes() int {
	return max(48000, c.StageEvidenceBytes(c.Model.Fast))
}

// HistoryBytes is the budget of the recent conversation in the session
// snapshot. The snapshot is shared by every consumer, so it is sized for the
// smaller of the two chat lanes' workflow windows.
func (c Config) HistoryBytes() int {
	return min(
		c.Model.Fast.ContentBudgetBytes(modelcapacity.OutputWorkflowStructured, HistorySharePercent),
		c.Model.Deep.ContentBudgetBytes(modelcapacity.OutputWorkflowStructured, HistorySharePercent),
	)
}

// DocumentExtractionBytes is the largest complete extraction a document read
// accepts: whatever any finalizing lane can carry, never below floor (the
// smallest extraction the pipeline guarantees) nor above
// MaxDocumentExtractionBytes. The operator evidence ceiling does not apply:
// extraction is not model-visible and stays available to later windows.
func (c Config) DocumentExtractionBytes(floor int) int {
	visible := max(
		c.Model.Fast.ContentBudgetBytes(modelcapacity.OutputAnswer, FinalEvidenceSharePercent),
		c.Model.Deep.ContentBudgetBytes(modelcapacity.OutputAnswer, FinalEvidenceSharePercent),
	)
	return min(MaxDocumentExtractionBytes, max(floor, visible))
}

// capContentBudget applies workflow_stage_evidence_max_bytes, an optional
// operator ceiling; zero derives the budget from model capacity alone.
func (rt RuntimeConfig) capContentBudget(derived int) int {
	if rt.StageEvidenceMaxBytes > 0 && rt.StageEvidenceMaxBytes < derived {
		return rt.StageEvidenceMaxBytes
	}
	return derived
}

// DocumentStructureBytes reserves a configurable share of the Fast evidence
// channel for navigation. It never raises a small model's evidence budget.
func (c Config) DocumentStructureBytes() int {
	share := c.Runtime.DocumentStructureSharePercent
	if share <= 0 || share > 100 {
		share = 25
	}
	return c.StageEvidenceBytes(c.Model.Fast) * share / 100
}
