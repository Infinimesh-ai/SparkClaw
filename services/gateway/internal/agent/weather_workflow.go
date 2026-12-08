package agent

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type browserWeatherProfile struct{}

func (browserWeatherProfile) ID() app.WorkflowID           { return app.WorkflowBrowserWeather }
func (browserWeatherProfile) Revision() int                { return 4 }
func (browserWeatherProfile) Capability() app.CapabilityID { return app.CapabilityBrowserWeather }
func (browserWeatherProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "read", ClarifyLabel: workflowClarifyLabel{ZH: "查询指定地点的天气", EN: "Check the weather for named locations"},
		Route: workflowRouteTemplate{Operation: app.RouteOperationRead, FactScope: app.RouteFactScopeWeatherSnapshot},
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
func (browserWeatherProfile) Finalization() workflowFinalizationMode {
	return workflowFinalizationGrounded
}

func ordinaryWeatherRequest(content string) bool {
	lower := strings.ToLower(strings.TrimSpace(content))
	if lower == "" || len(extractURLs(content)) != 0 || !weatherIntent(lower) {
		return false
	}
	if weatherResearchRequest(lower) {
		return false
	}
	if containsEnglishSemanticTerm(lower, "text only", "plain text", "no image", "no card") ||
		containsAny(lower, "只要文字", "纯文字", "不要图片", "不要卡片") {
		return false
	}
	return true
}

func weatherResearchRequest(lower string) bool {
	environmentalData := containsEnglishSemanticTerm(lower, "air quality", "aqi") || containsAny(lower, "空气质量", "污染指数")
	return environmentalData || weatherIntent(lower) && (containsEnglishSemanticTerm(lower, "warning", "alert", "news", "source", "sources", "compare", "comparison", "website", "websites", "official") ||
		containsAny(lower, "预警", "警报", "新闻", "来源", "出处", "对比", "比较", "网站", "网页", "官方"))
}

func weatherIntent(lower string) bool {
	return containsEnglishSemanticTerm(lower, "weather", "forecast", "temperature", "rain", "snow", "wind", "umbrella") ||
		containsAny(lower, "天气", "气温", "温度", "预报", "下雨", "降雨", "下雪", "降雪", "刮风", "风力", "带伞")
}

func (p browserWeatherProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	target := app.TargetRef{Kind: app.TargetKindLocation, Ref: route.Slots.TargetRef}
	intent := singleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperationRead, target, app.DataScopePublic)
	intent.Objectives[0].Output = app.OutputKindImage
	nodeID := app.WorkflowNodeID("weather")
	renderScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: app.ToolCapabilityWeatherRender}}}
	return intent, app.WorkflowPlan{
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
	}, nil
}

func (browserWeatherProfile) Prepare(*app.WorkflowState) (workflowPreparation, error) {
	return workflowPreparation{}, nil
}

func (browserWeatherProfile) DirectStage(state *app.WorkflowState) bool {
	return state != nil && state.Plan.ProfileRevision >= 3
}

func (browserWeatherProfile) alwaysDirectWorkflowProfile() {}

func (browserWeatherProfile) DirectStageArguments(*app.WorkflowState) map[string]any {
	return nil
}

func (browserWeatherProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	node := state.Nodes[outcome.NodeID]
	switch {
	case node.Stage == "lookup_weather" && containsOutcomeSignal(outcome.Signals, app.OutcomeSignalWeatherPayloadAvailable):
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "weather_payload_available"
	case node.Stage == "render_card" && containsOutcomeSignal(outcome.Signals, app.OutcomeSignalWeatherCardAvailable):
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "weather_card_available"
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "weather_stage_failed"
	}
	return assessment
}

func (browserWeatherProfile) StageContext(state *app.WorkflowState) workflowStageContext {
	return workflowStageContextForState(state, "weather", "info", "public", "", "Dispatched by the browser.weather workflow contract.")
}

func (browserWeatherProfile) TransitionInstruction(outcome app.ToolOutcome, _ app.NodeAssessment) string {
	switch {
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalWeatherPayloadAvailable):
		return "workflow_requirement: Render the bound typed weather payload. Call media.render_weather_card without adding, rewriting, or reinterpreting weather fields."
	default:
		return ""
	}
}
