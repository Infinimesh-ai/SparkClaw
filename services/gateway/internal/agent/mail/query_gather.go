package mail

import (
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// email.query revision 2 (docs/evidence-gathering-loop-design.md, G3). A
// round is one filter read to its last page. A listing with matches proves
// the answer structurally; after zero matches the model judges and may try
// one other filter, such as a name instead of an address.
const (
	emailQueryRunRefKind = "email_query_run"
	// QueryMaxFilters is the first filter plus one other.
	QueryMaxFilters = 2
)

const emailQueryGatherInstruction = "Call email.list with query set to the sender address or name, recipient, or subject keyword the request is about; leave query empty when the request covers all mail. Runtime reads the remaining pages and counts the matches. " +
	"When a filter matched no mail, you may try one other filter for the same request, such as the person's name instead of the address or the address instead of the name; zero matches is itself an answer."

func emailQueryGather(plan *app.WorkflowPlan) {
	node := &plan.Nodes[0]
	node.Gather = &app.NodeGather{
		Judge:        app.GatherJudgeModel,
		Capabilities: []string{app.ToolCapabilityEmailList},
		Floor:        []app.GatherFloor{{RefKind: emailQueryRunRefKind, Min: 1, Capability: app.ToolCapabilityEmailList}},
		MaxActions:   QueryMaxFilters,
		OnExhausted:  app.GatherExhaustedPartial,
		Round:        &app.GatherRound{Stage: QueryStage, Scope: node.InitialScope},
	}
	// One zero-match listing is a single page, so the second filter adds at
	// most one page beyond revision 1's budget.
	plan.Budget = &app.WorkflowBudget{MaxToolCalls: emailQueryMaxPages + 3}
}

func emailQueryGathers(state *app.WorkflowState) bool {
	return state != nil && state.Plan.ProfileID == app.WorkflowEmailQuery && state.Plan.ProfileRevision >= 2
}

// assessEmailQueryListing marks the last page of a filter as a finished
// listing, the evidence the floor asks for.
func assessEmailQueryListing(outcome app.ToolOutcome, assessment app.NodeAssessment) app.NodeAssessment {
	if assessment.Status != app.AssessmentComplete {
		return assessment
	}
	for _, ref := range outcome.Refs {
		if ref.Kind == workflowprofile.PageCursorRefKind {
			return assessment
		}
	}
	assessment.SelectedRefs = append(append([]app.ResourceRef(nil), outcome.Refs...), app.ResourceRef{Kind: emailQueryRunRefKind, Ref: outcome.ToolCallID, Provenance: outcome.ToolCallID})
	return assessment
}

// GatherRoundSufficient ends the node when the finished listing matched
// mail: the count is the answer. A listing with no match goes to the judge.
func (QueryProfile) GatherRoundSufficient(state *app.WorkflowState, outcome app.ToolOutcome) bool {
	if !emailQueryGathers(state) {
		return true
	}
	matched := 0
	if it := state.Nodes[outcome.NodeID].Iteration; it != nil {
		for _, item := range it.Items {
			matched += emailQueryMatches(item.Refs)
		}
	}
	return matched+emailQueryMatches(outcome.Refs) > 0
}

func emailQueryMatches(refs []app.ResourceRef) int {
	total := 0
	for _, ref := range refs {
		if ref.Kind != emailQueryMetricsKind {
			continue
		}
		count, _ := strconv.Atoi(strings.TrimSpace(ref.Attributes["count"]))
		total += count
	}
	return total
}
