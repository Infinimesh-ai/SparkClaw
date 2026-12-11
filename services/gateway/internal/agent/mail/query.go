package mail

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// QueryProfile is email.query: it finds or counts mail already synchronized to this device. The
// model picks the filter for the first page; the runtime reads every later
// page with the persisted cursor and sums the matches itself.
type QueryProfile struct{}

const (
	QueryNodeID            = app.WorkflowNodeID("email_list")
	QueryStage             = "list_mail"
	emailQueryMaxPages     = 10
	emailQueryMetricsKind  = "page_metrics"
	emailQueryAggregateKey = "messages_matched"
)

func (QueryProfile) ID() app.WorkflowID           { return app.WorkflowEmailQuery }
func (QueryProfile) Revision() int                { return 2 }
func (QueryProfile) Capability() app.CapabilityID { return app.CapabilityEmailQuery }
func (QueryProfile) RoutingSemantics() semanticrouting.WorkflowSemantics {
	return semanticrouting.WorkflowSemantics{Variants: []semanticrouting.IntentVariant{{
		Key: "search", ClarifyLabel: semanticrouting.ClarifyLabel{ZH: "查找或统计已同步的邮件", EN: "Find or count synchronized mail"},
		Route: semanticrouting.RouteTemplate{Operation: app.RouteOperationSearch},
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
func (QueryProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationModel
}

// Resolve lets the model judge a listing and try one other filter after
// zero matches (query_gather.go).
func (p QueryProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent, plan, err := p.basePlan(route, sourceTurnID)
	if err != nil {
		return intent, plan, err
	}
	emailQueryGather(&plan)
	return intent, plan, nil
}

func (p QueryProfile) basePlan(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	if route.Slots.Operation != app.RouteOperationSearch {
		return app.IntentEnvelope{}, app.WorkflowPlan{}, errors.New("email.query only supports search")
	}
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainWorkspace, app.IntentOperationRead, app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal)
	return intent, app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(), InitialNodeIDs: []app.WorkflowNodeID{QueryNodeID},
		Completion: app.CompletionEvidence, Budget: &app.WorkflowBudget{MaxToolCalls: emailQueryMaxPages + 2},
		Nodes: []app.WorkflowNode{{
			ID: QueryNodeID, InitialStage: QueryStage,
			Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "List synchronized mail headers matching the request across every page", Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: app.ToolCapabilityEmailList}}},
			ArgumentBindings: []app.ArgumentBinding{
				{Capability: app.ToolCapabilityEmailList, Argument: "cursor", ResourceKind: workflowprofile.PageCursorRefKind, Source: app.ArgumentBindingOutcomeRef},
			},
			AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 1,
			Repeat: &app.NodeRepeat{
				Source: app.NodeRepeatResultCursor, Capability: app.ToolCapabilityEmailList, Argument: "cursor",
				CursorRefKind: workflowprofile.PageCursorRefKind, MaxItems: emailQueryMaxPages,
				Aggregates: []app.NodeRepeatAggregate{{Name: emailQueryAggregateKey, RefKind: emailQueryMetricsKind, Attribute: "count", Op: app.NodeRepeatAggregateSum}},
			},
		}},
	}, nil
}

func (QueryProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}

func (QueryProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := workflowprofile.TerminalGenericAssessment(outcome, "email_page_listed", "email_list_failed")
	if emailQueryGathers(state) {
		return assessEmailQueryListing(outcome, assessment)
	}
	return assessment
}

func (QueryProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	instruction := "Call email.list once with query set to the sender address or name, recipient, or subject keyword the request is about; leave query empty when the request covers all mail. Runtime reads the remaining pages and counts the matches."
	if emailQueryGathers(state) {
		instruction = emailQueryGatherInstruction
	}
	stage := workflowprofile.StageContextForState(state, "email_query", "local_mail_headers", "local", "", instruction)
	stage.EstimatedRisk = app.RiskRead
	return stage
}

func (QueryProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}

// AdaptListOutcome records the page's match count and, when there is a
// next page, its cursor together with the query that produced it.
// It refines the generic outcome of the email.list call.
func AdaptListOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !workflowprofile.ToolCallCompleted(call) {
		return outcome
	}
	output, _ := workflowprofile.AnyMap(call.Result)
	count := emailListCount(output["count"])
	if count > 0 {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalResultsAvailable}
	} else {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalNoResults}
	}
	outcome.Refs = []app.ResourceRef{{Kind: emailQueryMetricsKind, Ref: call.ID, Provenance: call.ID, Attributes: map[string]string{"count": strconv.Itoa(count)}}}
	if next := strings.TrimSpace(workflowprofile.StringValue(output["next_cursor"])); next != "" && next != "<nil>" {
		query := strings.TrimSpace(workflowprofile.StringValue(output["query"]))
		if query == "<nil>" {
			query = ""
		}
		outcome.Refs = append(outcome.Refs, app.ResourceRef{Kind: workflowprofile.PageCursorRefKind, Ref: next, Provenance: call.ID, Attributes: map[string]string{"query": query}})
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
