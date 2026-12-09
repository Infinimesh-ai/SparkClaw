package agent

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// email.query finds or counts mail already synchronized to this device. The
// model picks the filter for the first page; the runtime reads every later
// page with the persisted cursor and sums the matches itself.
type emailQueryProfile struct{}

const (
	emailQueryNodeID       = app.WorkflowNodeID("email_list")
	emailQueryStage        = "list_mail"
	emailQueryMaxPages     = 10
	emailQueryMetricsKind  = "page_metrics"
	emailQueryAggregateKey = "messages_matched"
)

func (emailQueryProfile) ID() app.WorkflowID           { return app.WorkflowEmailQuery }
func (emailQueryProfile) Revision() int                { return 2 }
func (emailQueryProfile) Capability() app.CapabilityID { return app.CapabilityEmailQuery }
func (emailQueryProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "search", ClarifyLabel: workflowClarifyLabel{ZH: "查找或统计已同步的邮件", EN: "Find or count synchronized mail"},
		Route: workflowRouteTemplate{Operation: app.RouteOperationSearch},
		EmbedTexts: []string{
			"我一共收到过几封 alice@example.com 的邮件", "统计一下来自招商银行的邮件有多少封", "邮箱里有多少封主题包含发票的邮件",
			"找一下张三发给我的邮件", "How many emails did I get from GitHub?", "List the emails from my landlord",
			"最近同步的邮件里有没有快递通知", "数一数收件箱里来自 HR 的邮件",
		},
		TreeDescription: "Find, list or count emails already synchronized to this device (QQ Mail, Outlook, Gmail), filtered by a sender, recipient or subject keyword. Reads stored mail headers only; it does not open the browser mailbox, send, reply, or read full bodies.",
		HardNegatives: []string{
			"给 alice@example.com 发一封邮件", "回复这封邮件", "读取同步时间范围内的一封邮件并保存附件", "打开 QQ 邮箱网页", "邮件营销怎么做",
		},
	}}}
}
func (emailQueryProfile) Finalization() workflowFinalizationMode { return workflowFinalizationModel }

func (p emailQueryProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	return p.ResolveRevision(route, sourceTurnID, p.Revision())
}

// ResolveRevision keeps revision 1's single filter; revision 2 lets the
// model judge a listing and try one other filter after zero matches
// (email_query_gather.go).
func (p emailQueryProfile) ResolveRevision(route app.RouteDecision, sourceTurnID string, revision int) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent, plan, err := p.revision1Plan(route, sourceTurnID)
	if err != nil {
		return intent, plan, err
	}
	plan.ProfileRevision = revision
	if revision >= 2 {
		emailQueryGather(&plan)
	}
	return intent, plan, nil
}

func (p emailQueryProfile) revision1Plan(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	if route.Slots.Operation != app.RouteOperationSearch {
		return app.IntentEnvelope{}, app.WorkflowPlan{}, errors.New("email.query only supports search")
	}
	intent := singleObjectiveIntent(sourceTurnID, app.IntentDomainWorkspace, app.IntentOperationRead, app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal)
	return intent, app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: 1, InitialNodeIDs: []app.WorkflowNodeID{emailQueryNodeID},
		Completion: app.CompletionEvidence, Budget: &app.WorkflowBudget{MaxToolCalls: emailQueryMaxPages + 2},
		Nodes: []app.WorkflowNode{{
			ID: emailQueryNodeID, InitialStage: emailQueryStage,
			Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "List synchronized mail headers matching the request across every page", Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: app.ToolCapabilityEmailList}}},
			ArgumentBindings: []app.ArgumentBinding{
				{Capability: app.ToolCapabilityEmailList, Argument: "cursor", ResourceKind: workflowPageCursorRefKind, Source: app.ArgumentBindingOutcomeRef},
			},
			AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 1,
			Repeat: &app.NodeRepeat{
				Source: app.NodeRepeatResultCursor, Capability: app.ToolCapabilityEmailList, Argument: "cursor",
				CursorRefKind: workflowPageCursorRefKind, MaxItems: emailQueryMaxPages,
				Aggregates: []app.NodeRepeatAggregate{{Name: emailQueryAggregateKey, RefKind: emailQueryMetricsKind, Attribute: "count", Op: app.NodeRepeatAggregateSum}},
			},
		}},
	}, nil
}

func (emailQueryProfile) Prepare(*app.WorkflowState) (workflowPreparation, error) {
	return workflowPreparation{}, nil
}

func (emailQueryProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := terminalGenericAssessment(outcome, "email_page_listed", "email_list_failed")
	if emailQueryGathers(state) {
		return assessEmailQueryListing(outcome, assessment)
	}
	return assessment
}

func (emailQueryProfile) StageContext(state *app.WorkflowState) workflowStageContext {
	instruction := "Call email.list once with query set to the sender address or name, recipient, or subject keyword the request is about; leave query empty when the request covers all mail. Runtime reads the remaining pages and counts the matches."
	if emailQueryGathers(state) {
		instruction = emailQueryGatherInstruction
	}
	stage := workflowStageContextForState(state, "email_query", "local_mail_headers", "local", "", instruction)
	stage.EstimatedRisk = app.RiskRead
	return stage
}

func (emailQueryProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}

// adaptEmailListOutcome records the page's match count and, when there is a
// next page, its cursor together with the query that produced it.
func adaptEmailListOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	if !toolCallCompleted(call) {
		return outcome
	}
	output, _ := anyMap(call.Result)
	count := emailListCount(output["count"])
	if count > 0 {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalResultsAvailable}
	} else {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalNoResults}
	}
	outcome.Refs = []app.ResourceRef{{Kind: emailQueryMetricsKind, Ref: call.ID, Provenance: call.ID, Attributes: map[string]string{"count": strconv.Itoa(count)}}}
	if next := strings.TrimSpace(stringValue(output["next_cursor"])); next != "" && next != "<nil>" {
		query := strings.TrimSpace(stringValue(output["query"]))
		if query == "<nil>" {
			query = ""
		}
		outcome.Refs = append(outcome.Refs, app.ResourceRef{Kind: workflowPageCursorRefKind, Ref: next, Provenance: call.ID, Attributes: map[string]string{"query": query}})
	}
	return outcome
}

func emailListCount(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		parsed, _ := typed.Int64()
		return int(parsed)
	}
	return 0
}
