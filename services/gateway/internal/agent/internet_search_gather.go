package agent

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// browser.internet_search revision 3 (docs/evidence-gathering-loop-design.md,
// G2). The routed query stays frozen and runs first, without a model step;
// then the model judges the results and may write follow-up queries. A
// follow-up passes the routed query's canonicalization and may not add a
// time scope the request does not state.
const (
	internetSearchQueryRefKind = "web_search_query"
	// internetSearchMaxQueries is the routed query plus two follow-ups
	// (design section 9, decision 2).
	internetSearchMaxQueries = 3
)

func internetSearchGather(node *app.WorkflowNode) {
	// The model writes follow-up queries; only the first call is bound to
	// the routed query, through DirectStageArguments.
	node.ArgumentBindings = nil
	node.Gather = &app.NodeGather{
		Judge:        app.GatherJudgeModel,
		Capabilities: []string{app.ToolCapabilityWebDiscovery},
		Floor:        []app.GatherFloor{{RefKind: internetSearchQueryRefKind, Min: 1, Capability: app.ToolCapabilityWebDiscovery}},
		MaxActions:   internetSearchMaxQueries,
		FrozenFirst:  true,
		OnExhausted:  app.GatherExhaustedPartial,
	}
}

func internetSearchGathers(state *app.WorkflowState) bool {
	return state != nil && state.Plan.ProfileID == app.WorkflowBrowserInternetSearch && state.Plan.ProfileRevision >= 3
}

// DirectStage is false: the gathering loop runs the frozen first query
// itself and asks the model afterwards.
func (browserInternetSearchProfile) DirectStage(*app.WorkflowState) bool { return false }

// DirectStageArguments binds the frozen first query to the routed query.
func (browserInternetSearchProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	if state == nil {
		return nil
	}
	return map[string]any{"query": state.Route.Slots.Query}
}

// assessInternetSearchQuery keeps every returned query, including one with
// no results, as evidence for the floor. A failed follow-up does not discard
// the earlier results; a failed first query still blocks.
func assessInternetSearchQuery(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := workflowprofile.BaseNodeAssessment(outcome)
	if workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalResultsAvailable) || workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalNoResults) {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "info_search_returned"
		assessment.SelectedRefs = append(append([]app.ResourceRef(nil), outcome.Refs...), app.ResourceRef{Kind: internetSearchQueryRefKind, Ref: outcome.ToolCallID, Provenance: outcome.ToolCallID})
		return assessment
	}
	for _, ref := range state.Nodes[outcome.NodeID].OutcomeRefs {
		if ref.Kind == internetSearchQueryRefKind {
			assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "info_follow_up_failed"
			return assessment
		}
	}
	assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "info_search_failed"
	return assessment
}

const internetSearchFollowUpInstruction = "Internet search. The routed query already ran; its results are in the observations. " +
	"A follow-up web.search query is a short query in the language of the request for a part of the request the results do not answer, such as another name for the same subject or one item of a comparison. " +
	"A query may state a date, a year or words such as latest or 今天 only when the request states them; Runtime adds the request's own date when the request asks about the present."

var (
	searchYearPattern     = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)[0-9]{2})(?:[^0-9]|$)`)
	searchFullDatePattern = regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

// GatherCallCheck admits a follow-up query only within the request's time
// scope and canonicalizes it like the routed query.
func (browserInternetSearchProfile) GatherCallCheck(state *app.WorkflowState, tool string, args map[string]any) (map[string]any, string) {
	if !internetSearchGathers(state) || tool != toolspec.WebSearch {
		return args, ""
	}
	query := strings.TrimSpace(workflowprofile.StringValue(args["query"]))
	if query == "" || query == "<nil>" {
		return args, "query_rejected: web.search needs a query."
	}
	request := state.Route.Slots.Query
	if added := searchTimeScopeAdded(request, query); len(added) > 0 {
		return args, fmt.Sprintf("query_rejected: the query adds %s, which the request does not state. Write the query without it.", strings.Join(added, ", "))
	}
	out := make(map[string]any, len(args))
	for key, value := range args {
		out[key] = value
	}
	if date := searchFullDatePattern.FindString(strings.TrimSpace(request)); date != "" {
		out["query"] = canonicalizeWebSearchQuery(query, date)
	} else {
		out["query"] = query
	}
	return out, ""
}

// searchTimeScopeAdded lists the time-scope terms of a follow-up query that
// the routed request does not contain: years, calendar dates and words of
// the present such as latest or 今天.
func searchTimeScopeAdded(request, query string) []string {
	scopeRequest := strings.ToLower(foldFullWidth(request))
	scopeQuery := strings.ToLower(foldFullWidth(query))
	added := []string{}
	add := func(term string) {
		term = strings.TrimSpace(term)
		if term != "" && !strings.Contains(scopeRequest, strings.ToLower(term)) && !containsString(added, term) {
			added = append(added, term)
		}
	}
	for _, match := range calendarDatePattern.FindAllString(scopeQuery, -1) {
		add(match)
	}
	for _, match := range searchYearPattern.FindAllStringSubmatch(scopeQuery, -1) {
		add(match[1])
	}
	for _, term := range presentTimeTermsCJK {
		if strings.Contains(scopeQuery, term) {
			add(term)
		}
	}
	for _, match := range presentTimePatternEN.FindAllString(scopeQuery, -1) {
		add(match)
	}
	return added
}
