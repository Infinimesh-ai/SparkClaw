// Package weather is the weather Workflow domain: the browser.weather
// Profile, the location rules its route grounding reads, and its grounded
// summaries.
package weather

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// Profile is the browser.weather Workflow.
type Profile struct{}

func (Profile) ID() app.WorkflowID           { return app.WorkflowBrowserWeather }
func (Profile) Revision() int                { return 4 }
func (Profile) Capability() app.CapabilityID { return app.CapabilityBrowserWeather }
func (Profile) RoutingSemantics() semanticrouting.WorkflowSemantics {
	return semanticrouting.WorkflowSemantics{Variants: []semanticrouting.IntentVariant{{
		Key: "read", ClarifyLabel: semanticrouting.ClarifyLabel{ZH: "查询指定地点的天气", EN: "Check the weather for named locations"},
		Route: semanticrouting.RouteTemplate{Operation: app.RouteOperationRead, FactScope: app.RouteFactScopeWeatherSnapshot},
		EmbedTexts: []string{
			"上海今天的天气怎么样", "杭州明天会下雨吗", "Show me the weather in London", "北京未来三天的天气预报",
			"成都现在多少度", "出门要不要带伞，地点是深圳", "武汉这周末天气好吗", "青岛今天风大不大",
			"北京、上海和广州明天的天气", "Weather in Paris and Rome tomorrow",
		},
		TreeDescription: "Return weather cards with current conditions or a short forecast for the places named in the request (one card per place, up to five), through Info.",
		HardNegatives: []string{
			"比较北京和上海的天气", "查询台风天气预警", "查一下空气质量", "一分钟后查询上海天气", "解释天气是怎么形成的",
		},
	}}}
}
func (Profile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationGrounded
}

// FormatText is the route format of a run that answers in words. Every other
// route renders cards.
const FormatText = "text"

// RouteFinalization has the model answer a text run from the looked-up
// weather, so the answer covers the whole request ("... and list what to pack").
func (p Profile) RouteFinalization(route app.RouteDecision) workflowprofile.FinalizationMode {
	if route.Slots.Format == FormatText {
		return workflowprofile.FinalizationModel
	}
	return p.Finalization()
}

// Intent reports whether lower-cased text asks about the weather.
func Intent(lower string) bool {
	return workflowprofile.ContainsEnglishSemanticTerm(lower, "weather", "forecast", "temperature", "rain", "snow", "wind", "umbrella") ||
		workflowprofile.ContainsAny(lower, "天气", "气温", "温度", "预报", "下雨", "降雨", "下雪", "降雪", "刮风", "风力", "带伞")
}

func (p Profile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	target := app.TargetRef{Kind: app.TargetKindLocation, Ref: route.Slots.TargetRef}
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperationRead, target, app.DataScopePublic)
	intent.Objectives[0].Output = app.OutputKindImage
	nodeID := app.WorkflowNodeID("weather")
	renderScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: app.ToolCapabilityWeatherRender}}}
	plan := app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(),
		InitialNodeIDs: []app.WorkflowNodeID{nodeID}, Completion: app.CompletionEvidence, ResultProjection: app.WorkflowResultOutputsOnly,
		Nodes: []app.WorkflowNode{{
			ID: nodeID, InitialStage: "lookup_weather",
			Goal: app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Read normalized Info weather data and render one weather card per grounded location", Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
				Name: app.ToolCapabilityInfoQuestion, Qualifiers: map[string]string{app.CapabilityQualifierProvider: app.CapabilityProviderInfo},
			}}},
			Transitions: []app.ScopeTransition{
				{ID: "weather_payload_ready", NextStage: "render_card", On: app.TransitionPredicate{OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalWeatherPayloadAvailable}, Assessments: []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence}}, Replace: &renderScope, MaxActivations: 1},
			},
			ArgumentBindings: []app.ArgumentBinding{
				{Capability: app.ToolCapabilityInfoQuestion, Argument: "location", ResourceKind: "location", Source: app.ArgumentBindingRouteSlot, SourceKey: "target_ref"},
				{Capability: app.ToolCapabilityWeatherRender, Argument: "weather_payload_ref", ResourceKind: "weather_payload", Source: app.ArgumentBindingOutcomeRef},
			},
			AllowedRisks: []app.RiskLevel{app.RiskRead, app.RiskDraft}, MaxAttempts: 3,
			// One card per grounded location. Info retries its own requests, so a
			// failed place is reported at once while the others still render.
			Repeat: &app.NodeRepeat{
				Source: app.NodeRepeatRouteTargets, Capability: app.ToolCapabilityInfoQuestion, Argument: "location",
				MaxItems: 5,
			},
		}},
	}
	if route.Slots.Format == FormatText {
		intent.Objectives[0].Output = app.OutputKindText
		plan.ResultProjection = app.WorkflowResultTextAndOutputs
		node := &plan.Nodes[0]
		node.Goal.Summary = "Read normalized Info weather data for each grounded location"
		node.Transitions, node.ArgumentBindings = nil, node.ArgumentBindings[:1]
		node.AllowedRisks = []app.RiskLevel{app.RiskRead}
	}
	return intent, plan, nil
}

func (Profile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}

func (Profile) DirectStage(state *app.WorkflowState) bool {
	return state != nil
}

func (Profile) AlwaysDirectWorkflowProfile() {}

func (Profile) DirectStageArguments(*app.WorkflowState) map[string]any {
	return nil
}

func (Profile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := workflowprofile.BaseNodeAssessment(outcome)
	node := state.Nodes[outcome.NodeID]
	switch {
	case node.Stage == "lookup_weather" && state.Route.Slots.Format == FormatText && workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalWeatherPayloadAvailable):
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "weather_payload_available"
	case node.Stage == "lookup_weather" && workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalWeatherPayloadAvailable):
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "weather_payload_available"
	case node.Stage == "render_card" && workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalWeatherCardAvailable):
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "weather_card_available"
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "weather_stage_failed"
	}
	return assessment
}

func (Profile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	return workflowprofile.StageContextForState(state, "weather", "info", "public", "", "Dispatched by the browser.weather workflow contract.")
}

func (Profile) TransitionInstruction(outcome app.ToolOutcome, _ app.NodeAssessment) string {
	switch {
	case workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalWeatherPayloadAvailable):
		return "workflow_requirement: Render the bound typed weather payload. Call media.render_weather_card without adding, rewriting, or reinterpreting weather fields."
	default:
		return ""
	}
}

// StructuralGatherNodes declares the structurally judged lookup node
// (design Section 5.2).
func (Profile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"weather": {app.ToolCapabilityInfoQuestion}}
}
