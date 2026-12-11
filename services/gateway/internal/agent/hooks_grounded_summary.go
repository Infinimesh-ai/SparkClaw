package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// groundedSummaryPhase places a domain's grounded summary in the ordered
// strategy chain of groundedSummaryWithStrategy. Each phase is one fixed
// position between the core's own builders.
type groundedSummaryPhase int

const (
	// groundedSummaryReceipt sources write the whole answer from a domain
	// tool's receipt; they are checked before every other strategy.
	groundedSummaryReceipt groundedSummaryPhase = iota + 1
	// groundedSummaryCompletedAction sources are checked after a complete
	// model answer and before the failure summaries.
	groundedSummaryCompletedAction
	// groundedSummaryToolFailure sources write a domain's reply for its
	// failed tool; they follow groundedSummaryCompletedAction and precede
	// the owner's own incomplete answer.
	groundedSummaryToolFailure
	// groundedSummaryPendingAction sources are checked after the failure
	// summaries and before the generic tool-result summaries.
	groundedSummaryPendingAction
	// groundedSummaryResultCard sources render a domain result as a card;
	// they follow groundedSummaryPendingAction.
	groundedSummaryResultCard
)

// A groundedSummarySource writes the grounded answer of a run from its
// tool calls; fallback is the run's own final answer. The composition files
// (domains*.go) register them; within a phase they are checked in
// registration order.
type groundedSummarySource struct {
	Phase groundedSummaryPhase
	// Strategy is the fallback strategy recorded when the source answers.
	Strategy  string
	Summarize func(goal, fallback string, calls []app.ToolCall) (string, bool)
}

var groundedSummarySources []groundedSummarySource

// groundedSummaryFrom is the answer of the first source of phase that
// answers, with its strategy.
func groundedSummaryFrom(phase groundedSummaryPhase, goal, fallback string, calls []app.ToolCall) (string, string, bool) {
	for _, source := range groundedSummarySources {
		if source.Phase != phase {
			continue
		}
		if grounded, ok := source.Summarize(goal, fallback, calls); ok {
			return grounded, source.Strategy, true
		}
	}
	return "", "", false
}
