package agent

// Model-capability evaluation bridge.
//
// eval/model-capability/scenarios.json holds production inputs only. These
// tests render every scenario through the production request path (prompt
// builders, context admission, structured-output schema, sampling and the
// profile's thinking switch) by capturing the HTTP body the model router
// sends, and they judge a model's output with the production parsers and
// validators. A model swap therefore needs no change to prompts, cases, or
// parsing here: the evaluation always asks what production would ask and
// accepts what production would accept.
//
//	go test ./internal/agent -run TestModelCapabilityRequestsCurrent
//	    fails when eval/model-capability/requests.json is stale.
//	SPARKCLAW_UPDATE_MODEL_CAPABILITY_REQUESTS=1 go test ./internal/agent -run TestModelCapabilityRequestsCurrent
//	    regenerates it.
//	SPARKCLAW_MODEL_CAPABILITY_RESULTS=<results.json> SPARKCLAW_MODEL_CAPABILITY_ACCEPTANCE=<out.json> \
//	    go test ./internal/agent -run TestModelCapabilityProductionAcceptance
//	    writes production acceptance for every recorded response.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

const (
	modelCapabilityScenariosSchema = "sparkclaw_model_capability_scenarios_v2"
	modelCapabilityRequestsSchema  = "sparkclaw_model_capability_requests_v2"
	modelCapabilityAcceptSchema    = "sparkclaw_model_capability_acceptance_v2"
)

func modelCapabilityEvalDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "eval", "model-capability"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

type mcScenarioFile struct {
	SchemaVersion  string       `json:"schema_version"`
	Description    string       `json:"description"`
	TemporalAnchor string       `json:"temporal_anchor"`
	Timezone       string       `json:"timezone"`
	Scenarios      []mcScenario `json:"scenarios"`
}

type mcScenario struct {
	ID             string               `json:"id"`
	Surface        string               `json:"surface"`
	Category       string               `json:"category"`
	Language       string               `json:"language"`
	Dimensions     []string             `json:"dimensions"`
	Source         string               `json:"source"`
	Checks         []json.RawMessage    `json:"checks"`
	IntentDecision *mcDecisionInput     `json:"intent_decision,omitempty"`
	WorkflowStep   *mcStepInput         `json:"workflow_step,omitempty"`
	FinalAnswer    *mcFinalInput        `json:"final_answer,omitempty"`
	Conversation   *mcConversationInput `json:"conversation,omitempty"`
}

type mcHistory struct {
	Messages    []app.Message        `json:"messages,omitempty"`
	Episodes    []app.EpisodeSummary `json:"episodes,omitempty"`
	ToolResults []app.ToolCall       `json:"tool_results,omitempty"`
}

// snapshot summarizes recorded tool results with the production adapter, as
// runToolPlan does, so the context projection sees production observations.
func (history mcHistory) snapshot(runtime Runtime) agentContextSnapshot {
	cfg := runtime.tools.Config()
	results := append([]app.ToolCall(nil), history.ToolResults...)
	for index, call := range results {
		if call.ObservationSummary == "" {
			var callErr error
			if call.Error != "" {
				callErr = errors.New(call.Error)
			}
			results[index].ObservationSummary = adaptToolResult(toolResultAdapterInput{
				Call: call, Output: call.Result, Err: callErr, MaxBytes: cfg.ObservationSummaryBytes(),
			})
		}
	}
	return agentContextSnapshot{
		Messages: history.Messages, MessageRunes: runtime.contextMessageRunes(),
		Episodes: history.Episodes, ToolResults: results,
	}
}

type mcDocumentRef struct {
	Ref         string `json:"ref"`
	Name        string `json:"name"`
	Format      string `json:"format"`
	ContentType string `json:"content_type"`
	Source      string `json:"source"`
	Activity    string `json:"activity"`
	Provenance  string `json:"provenance"`
}

type mcDecisionInput struct {
	Query      string            `json:"query"`
	Source     string            `json:"source"`
	Candidates []string          `json:"candidates"`
	Resources  []app.MessagePart `json:"resources,omitempty"`
	Documents  []mcDocumentRef   `json:"documents,omitempty"`
	History    mcHistory         `json:"history,omitempty"`
}

// mcDocumentEditInput is the edit step of document.edit: the profile's
// plan and stage context, every registered editor of the format through
// production exposure, and the locate node's structured evidence.
type mcDocumentEditInput struct {
	Format   string `json:"format"`
	Target   string `json:"target"`
	Evidence string `json:"evidence"`
	// Facts are further frozen route facts, such as the PPTX scope.
	Facts map[string]string `json:"facts,omitempty"`
}

type mcStage struct {
	WorkflowID           string   `json:"workflow_id"`
	NodeID               string   `json:"node_id"`
	TaskType             string   `json:"task_type"`
	EvidenceNeed         string   `json:"evidence_need"`
	ToolMode             string   `json:"tool_mode"`
	RequiresToolEvidence bool     `json:"requires_tool_evidence"`
	EstimatedRisk        string   `json:"estimated_risk"`
	ModelLaneHint        string   `json:"model_lane_hint"`
	Reason               string   `json:"reason"`
	SemanticVariables    []string `json:"semantic_variables,omitempty"`
}

func (stage mcStage) context() workflowprofile.StageContext {
	return workflowprofile.StageContext{
		TaskType: stage.TaskType, EvidenceNeed: stage.EvidenceNeed, ToolMode: stage.ToolMode,
		RequiresToolEvidence: stage.RequiresToolEvidence, EstimatedRisk: app.RiskLevel(stage.EstimatedRisk),
		ModelLaneHint: stage.ModelLaneHint, Reason: stage.Reason, WorkflowID: app.WorkflowID(stage.WorkflowID),
		WorkflowNodeID: app.WorkflowNodeID(stage.NodeID), ScopeRevision: 1, SemanticVariables: stage.SemanticVariables,
	}
}

type mcObservation struct {
	ToolCall   *app.ToolCall `json:"tool_call,omitempty"`
	ParseError string        `json:"parse_error,omitempty"`
	// Duplicate is a repeated identical call Runtime rejected without
	// running it.
	Duplicate *mcDuplicate `json:"duplicate,omitempty"`
}

type mcDuplicate struct {
	Tool           string `json:"tool"`
	OriginalCallID string `json:"original_call_id"`
}

// mcGatherStage marks an evidence-gathering stage: the step's final carries
// a verdict, and only "unavailable" is offered until the floor is met.
type mcGatherStage struct {
	FloorMet bool `json:"floor_met"`
	// FloorTools are the tools one completed call of which meets the floor.
	FloorTools []string `json:"floor_tools"`
	// ExhaustedTools are gathering tools whose call cap is used up.
	ExhaustedTools []string `json:"exhausted_tools,omitempty"`
}

type mcStepInput struct {
	Tools        []string        `json:"tools"`
	Stage        mcStage         `json:"stage"`
	Goal         string          `json:"goal"`
	Step         int             `json:"step"`
	Observations []mcObservation `json:"observations"`
	History      mcHistory       `json:"history,omitempty"`
	Gather       *mcGatherStage  `json:"gather,omitempty"`
	// BrowserSnapshot is the latest browser.snapshot call of a
	// browser.interaction step-loop stage; the stage context, the
	// provisioned snapshot and the decoding enums come from the profile.
	BrowserSnapshot *app.ToolCall `json:"browser_snapshot,omitempty"`
	// BrowserActions are the loop's earlier actions on the page.
	BrowserActions []app.BrowserActionRecord `json:"browser_actions,omitempty"`
	// DocumentEdit is the edit step of document.edit; its tools and stage
	// come from the profile.
	DocumentEdit *mcDocumentEditInput `json:"document_edit,omitempty"`
}

type mcFinalInput struct {
	Goal  string         `json:"goal"`
	Calls []app.ToolCall `json:"calls"`
	// Gather is the gathering node's verdict Runtime hands to synthesis.
	Gather *app.GatherVerdict `json:"gather,omitempty"`
}

type mcConversationInput struct {
	Request string    `json:"request"`
	History mcHistory `json:"history,omitempty"`
}

func loadModelCapabilityScenarios(t *testing.T) (mcScenarioFile, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(modelCapabilityEvalDir(t), "scenarios.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file mcScenarioFile
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		t.Fatalf("scenarios.json: %v", err)
	}
	if file.SchemaVersion != modelCapabilityScenariosSchema {
		t.Fatalf("scenarios.json schema_version=%q", file.SchemaVersion)
	}
	seen := map[string]bool{}
	for _, scenario := range file.Scenarios {
		inputs := 0
		for _, present := range []bool{scenario.IntentDecision != nil, scenario.WorkflowStep != nil, scenario.FinalAnswer != nil, scenario.Conversation != nil} {
			if present {
				inputs++
			}
		}
		if scenario.ID == "" || seen[scenario.ID] || inputs != 1 || len(scenario.Checks) == 0 {
			t.Fatalf("scenario %q must have a unique id, exactly one surface input and checks", scenario.ID)
		}
		seen[scenario.ID] = true
	}
	return file, raw
}

// mcHarness is a production Runtime whose model endpoint records requests.
type mcHarness struct {
	runtime  Runtime
	graph    *semanticrouting.Graph
	tools    *toolhub.ToolHub
	cfg      config.Config
	mu       sync.Mutex
	captured [][]byte
	reply    string
	server   *httptest.Server
}

func newModelCapabilityHarness(t *testing.T) *mcHarness {
	t.Helper()
	h := &mcHarness{}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		// Keep the exact request bytes: decoding into a map would reorder
		// object keys (including schema properties) alphabetically, and the
		// order is part of what production asks the model.
		body, err := io.ReadAll(request.Body)
		if err != nil || !json.Valid(body) {
			http.Error(w, "request body is not JSON", http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		h.captured = append(h.captured, body)
		reply := h.reply
		h.mu.Unlock()
		var envelope struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &envelope)
		if envelope.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"delta": map[string]string{"content": reply}, "finish_reason": "stop"}},
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": reply}, "finish_reason": "stop"}},
		})
	}))
	t.Cleanup(h.server.Close)

	// Requests are rendered with the capacity profile production deploys, so
	// context shares and output budgets match what the model actually sees.
	cfg := configtest.MustLoadProfile(productCapacityProfile(t))
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL = h.server.URL
	if cfg.Model.Deep.BaseURL != "" {
		cfg.Model.Deep.BaseURL = h.server.URL
	}
	// The product runs the managed browser (client_embedded); its tools
	// must be registered for browser.interaction scenarios.
	cfg.Tools.BrowserAutomation.Enabled = true
	h.cfg = cfg
	catalog := capability.MustDefaultCatalog()
	profiles := defaultWorkflowProfileRegistry()
	graph, err := profiles.SemanticGraph(catalog)
	if err != nil {
		t.Fatal(err)
	}
	h.graph = graph
	st := store.NewMemoryStore()
	h.tools = toolhub.New(cfg, st)
	policyEngine := policy.New(cfg)
	h.runtime = Runtime{
		store: st, models: modelrouter.New(cfg), tools: h.tools, profiles: profiles, policy: policyEngine,
		exposure:       newToolExposureEngine(st, h.tools, policyEngine),
		semanticRouter: newSemanticIntentRouter(catalog.Revision(), graph),
	}
	return h
}

// productCapacityProfile reads the profile the product deployment selects.
func productCapacityProfile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docker", "env", "sparkclaw.product.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "SPARKCLAW_MODEL_CAPACITY_PROFILE="); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	t.Fatal("product env selects no capacity profile")
	return ""
}

func (h *mcHarness) capture(t *testing.T, reply string, call func()) json.RawMessage {
	t.Helper()
	h.mu.Lock()
	h.captured, h.reply = nil, reply
	h.mu.Unlock()
	call()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.captured) == 0 {
		t.Fatalf("production path sent no model request")
	}
	return json.RawMessage(h.captured[0])
}

// mcContext carries what acceptance needs besides the response text.
type mcContext struct {
	eligible []semanticrouting.Candidate
	visible  []app.ToolDefinition
	// finalizedByModel mirrors the stage flag production sets for Profiles whose
	// answer is synthesized after the workflow.
	finalizedByModel bool
	gather           *workflowprofile.GatherStage
	// actionsOnly mirrors a stage whose grammar has no free final variant.
	actionsOnly bool
	// stage is the decoded stage; it carries the typed unsupported outcome
	// of a stage that offers one.
	stage workflowprofile.StageContext
	// boundArguments are the arguments Runtime binds from the workflow's
	// latest outcome refs, replacing whatever the model wrote.
	boundArguments map[string]any
}

func (h *mcHarness) decisionEligible(t *testing.T, input mcDecisionInput) []semanticrouting.Candidate {
	t.Helper()
	want := map[string]bool{}
	for _, id := range input.Candidates {
		want[id] = true
	}
	eligible := []semanticrouting.Candidate{}
	for _, candidate := range h.graph.EligibleCandidates(app.MessageSourceKind(input.Source)) {
		if want[candidate.ID] {
			eligible = append(eligible, candidate)
			delete(want, candidate.ID)
		}
	}
	if len(want) > 0 {
		t.Fatalf("decision candidates are not in the production graph: %v", want)
	}
	return eligible
}

// documentEditStage resolves the document.edit plan for the scenario,
// activates its edit node after a completed locate read, and materializes
// the node's tools and stage through production exposure.
func (h *mcHarness) documentEditStage(t *testing.T, run *app.AgentRun, goal string, input mcDocumentEditInput) (workflowprofile.StageContext, []app.ToolDefinition, provisionedWorkflowEvidence) {
	t.Helper()
	return documentEditStepStage(t, h.runtime, run, goal, input)
}

// documentEditStepStage builds the document.edit edit step of run on
// runtime, whose exposure materializes the format's editors.
func documentEditStepStage(t *testing.T, runtime Runtime, run *app.AgentRun, goal string, input mcDocumentEditInput) (workflowprofile.StageContext, []app.ToolDefinition, provisionedWorkflowEvidence) {
	t.Helper()
	profile := documentworkflow.EditProfile{}
	route := app.RouteDecision{
		Slots: app.RouteSlots{Operation: app.RouteOperationEdit, Query: goal, TargetKind: string(app.TargetKindWorkspacePath), TargetRef: input.Target},
		Facts: map[string]string{"document_format": input.Format, "output_path": "eval-output." + input.Format},
	}
	for name, value := range input.Facts {
		route.Facts[name] = value
	}
	intent, plan, err := profile.Resolve(route, "turn")
	if err != nil {
		t.Fatalf("document edit plan: %v", err)
	}
	freezeWorkflowSupportRequirements(profile, &plan)
	nodes := map[app.WorkflowNodeID]app.WorkflowNodeState{}
	for _, node := range plan.Nodes {
		state := app.WorkflowNodeState{Status: app.WorkflowNodeSucceeded, Stage: node.InitialStage, CurrentScope: node.InitialScope, ScopeRevision: 1, Attempts: 1}
		if node.ID == "document_edit" {
			state.Status, state.Attempts = app.WorkflowNodeActive, 0
		}
		nodes[node.ID] = state
	}
	run.Workflow = &app.WorkflowState{
		Plan: plan, PlanDigest: workflowPlanDigest(plan), Intent: intent, Route: route, Status: app.WorkflowStatusRunning,
		ActiveNodeIDs: []app.WorkflowNodeID{"document_edit"}, Nodes: nodes,
	}
	if _, err := runtime.store.SaveRun(context.Background(), *run); err != nil {
		t.Fatal(err)
	}
	stage := profile.StageContext(run.Workflow)
	stage.WorkflowID, stage.WorkflowNodeID, stage.ScopeRevision = app.WorkflowDocumentEdit, "document_edit", 1
	visible, err := runtime.materializeActiveWorkflowTools(context.Background(), *run, "actor_eval", &stage)
	if err != nil {
		t.Fatalf("document edit tools: %v", err)
	}
	sections := []string{}
	for _, requirement := range stage.EvidenceRequirements {
		sections = append(sections, workflowprofile.FormatProvisionedEvidenceSection("artifact://eval/document_locate_evidence", toolspec.FilesRead, requirement.Mode, input.Evidence))
	}
	text := strings.Join(sections, "\n\n")
	return stage, visible, provisionedWorkflowEvidence{Text: text, CompactText: text, MinimalText: text, Bytes: len(text)}
}

func (h *mcHarness) visibleTools(t *testing.T, names []string) []app.ToolDefinition {
	t.Helper()
	out := make([]app.ToolDefinition, 0, len(names))
	for _, name := range names {
		definition, ok := h.tools.Definition(name)
		if !ok {
			t.Fatalf("visible tool %q is not registered", name)
		}
		out = append(out, definition)
	}
	return out
}

// browserLoopStage builds the browser.interaction step-loop stage the
// profile would run on the scenario's latest snapshot, and provisions that
// snapshot as provisionWorkflowEvidenceWithin does.
func (h *mcHarness) browserLoopStage(t *testing.T, run *app.AgentRun, input mcStepInput) (workflowprofile.StageContext, provisionedWorkflowEvidence) {
	t.Helper()
	profile := browserworkflow.BrowserInteractionLoopProfile{}
	route := app.RouteDecision{Slots: app.RouteSlots{
		Operation: app.RouteOperationInteract, Query: input.Goal,
		TargetKind: string(app.TargetKindBrowserCurrentTab), TargetRef: "selected",
	}}
	_, plan, err := profile.ResolveWithCapacity(route, "turn", workflowCapacityFromConfig(h.runtime.tools.Config()))
	if err != nil {
		t.Fatalf("browser loop plan: %v", err)
	}
	call := *input.BrowserSnapshot
	call.SessionID, call.RunID, call.Status = run.SessionID, run.ID, app.ToolCallStatusCompleted
	outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserSnapshot](call, "browser_result")
	run.Workflow = &app.WorkflowState{
		Plan: plan, Route: route,
		Browser:       &app.BrowserWorkflowState{SchemaVersion: app.BrowserWorkflowStateSchemaVersion, Actions: input.BrowserActions},
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {Status: app.WorkflowNodeActive, Stage: browserworkflow.BrowserStageAct, OutcomeRefs: outcome.Refs},
		},
	}
	stage := profile.StageContext(run.Workflow)
	stage.WorkflowID, stage.WorkflowNodeID, stage.ScopeRevision = app.WorkflowBrowserInteraction, "browser_result", 1
	lane := stage.ModelLaneHint
	if strings.TrimSpace(lane) == "" {
		lane = workflowLaneForRun(*run)
	}
	limit := h.runtime.workflowStageEvidenceLimit(lane)
	sections := []string{}
	for _, requirement := range stage.EvidenceRequirements {
		text, err := sliceWorkflowEvidenceForRun(*run, call.Tool, call.Result, requirement.Mode, limit, input.Goal)
		if err != nil || strings.TrimSpace(text) == "" {
			t.Fatalf("browser loop evidence: %v", err)
		}
		sections = append(sections, workflowprofile.FormatProvisionedEvidenceSection("artifact://eval/"+call.ID, call.Tool, requirement.Mode, text))
	}
	text := strings.Join(sections, "\n\n")
	return stage, provisionedWorkflowEvidence{Text: text, CompactText: text, MinimalText: text, Bytes: len(text)}
}

func (h *mcHarness) stepObservations(input mcStepInput) []workflowprofile.Observation {
	out := []workflowprofile.Observation{}
	for index, observation := range input.Observations {
		switch {
		case observation.ParseError != "":
			out = append(out, workflowprofile.Observation{Text: recoverableWorkflowStepParseObservation(errors.New(observation.ParseError), index+1)})
		case observation.Duplicate != nil:
			out = append(out, workflowprofile.Observation{Text: gatherDuplicateObservation(observation.Duplicate.Tool, app.GatherEntry{CallID: observation.Duplicate.OriginalCallID})})
		case observation.ToolCall != nil:
			call := *observation.ToolCall
			var callErr error
			if call.Error != "" {
				callErr = errors.New(call.Error)
			}
			out = append(out, workflowprofile.Observation{Text: adaptToolResult(toolResultAdapterInput{
				Call: call, Output: call.Result, Err: callErr,
				MaxBytes: h.cfg.Runtime.ObservationSummaryMaxBytes,
			})})
		}
	}
	return out
}

func mcRun(workflowID app.WorkflowID, query string) app.AgentRun {
	return app.AgentRun{
		ID: "run_eval", SessionID: "session_eval",
		Workflow: &app.WorkflowState{
			Plan:  app.WorkflowPlan{ProfileID: workflowID, ProfileRevision: 1},
			Route: app.RouteDecision{Slots: app.RouteSlots{Query: query}},
			Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{},
		},
	}
}

// render sends one scenario through its production request path and returns
// the captured request body plus the acceptance context.
func (h *mcHarness) render(t *testing.T, scenario mcScenario) (json.RawMessage, mcContext) {
	t.Helper()
	ctx := context.Background()
	switch {
	case scenario.IntentDecision != nil:
		input := *scenario.IntentDecision
		eligible := h.decisionEligible(t, input)
		references := make([]documentworkflow.DocumentContextReference, 0, len(input.Documents))
		for _, document := range input.Documents {
			references = append(references, documentworkflow.DocumentContextReference{
				Ref: document.Ref, Name: document.Name, Format: document.Format, ContentType: document.ContentType,
				Source: document.Source, Activity: document.Activity, Provenance: document.Provenance,
			})
		}
		promptContext := newTreeRoutingPromptContext(input.Resources, input.History.snapshot(h.runtime), documentworkflow.DocumentContextResolution{References: references})
		body := h.capture(t, `{"decision":"no_route"}`, func() {
			h.runtime.decideIntent(ctx, "session_eval", "run_eval", input.Query, promptContext, app.MessageSourceKind(input.Source), eligible, false)
		})
		return body, mcContext{eligible: eligible}
	case scenario.WorkflowStep != nil:
		input := *scenario.WorkflowStep
		visible := h.visibleTools(t, input.Tools)
		stage := input.Stage.context()
		if profile, err := defaultWorkflowProfileRegistry().Get(stage.WorkflowID); err == nil {
			stage.FinalizedByModel = profile.Finalization() == workflowprofile.FinalizationModel
		}
		if input.Gather != nil {
			stage.Gather = &workflowprofile.GatherStage{NodeID: stage.WorkflowNodeID, FloorMet: input.Gather.FloorMet, OnExhausted: app.GatherExhaustedPartial,
				Floor: []workflowprofile.GatherFloorTools{{Tools: input.Gather.FloorTools, Min: 1}}, Exhausted: input.Gather.ExhaustedTools}
			stage.FinalizedByModel = true
		}
		run := mcRun(stage.WorkflowID, input.Goal)
		provisioned := provisionedWorkflowEvidence{}
		if input.BrowserSnapshot != nil {
			stage, provisioned = h.browserLoopStage(t, &run, input)
			visible = workflowToolsWithDecodingEnums(visible, stage.DecodingEnums)
		}
		if input.DocumentEdit != nil {
			stage, visible, provisioned = h.documentEditStage(t, &run, input.Goal, *input.DocumentEdit)
		}
		task := workflowStepModelTask(run, stage)
		system, user, _, err := h.runtime.admitWorkflowStepPromptWithProjection(ctx, "session_eval", "run_eval", input.Step, task,
			input.Goal, h.stepObservations(input), stage, visible, provisioned, input.History.snapshot(h.runtime), "Asia/Shanghai")
		if err != nil {
			t.Fatalf("workflow step admission: %v", err)
		}
		if stage.Gather != nil {
			body := h.capture(t, `{"type":"final","status":"unavailable","missing":[]}`, func() {
				_, _ = h.runtime.chatWorkflowGatherStep(ctx, task, system, user, visible, *stage.Gather)
			})
			return body, mcContext{visible: visible, finalizedByModel: true, gather: stage.Gather}
		}
		stage = workflowStepDecodingStage(run, stage, visible)
		body := h.capture(t, `{"type":"final","answer":"ok"}`, func() {
			_, _ = h.runtime.chatWorkflowStepFor(ctx, task, system, user, visible, stage)
		})
		context := mcContext{visible: visible, finalizedByModel: stage.FinalizedByModel, actionsOnly: stage.ActionsOnly, stage: stage}
		if input.BrowserSnapshot != nil {
			context.boundArguments = map[string]any{}
			for _, ref := range browserworkflow.CurrentBrowserSnapshotRefs(run.Workflow.Nodes["browser_result"].OutcomeRefs) {
				if ref.Kind == "browser_snapshot" {
					sessionGeneration, _ := strconv.Atoi(ref.Attributes["session_generation"])
					pageGeneration, _ := strconv.Atoi(ref.Attributes["page_generation"])
					context.boundArguments["snapshot_id"], context.boundArguments["page_id"] = ref.Ref, ref.Attributes["page_id"]
					context.boundArguments["session_generation"], context.boundArguments["page_generation"] = sessionGeneration, pageGeneration
				}
			}
		}
		return body, context
	case scenario.FinalAnswer != nil:
		input := *scenario.FinalAnswer
		run := mcRun(app.WorkflowDocumentRead, input.Goal)
		if input.Gather != nil {
			verdict := *input.Gather
			run.Workflow.Plan.Nodes = []app.WorkflowNode{{ID: "gather", Gather: &app.NodeGather{Judge: app.GatherJudgeModel}}}
			run.Workflow.Nodes["gather"] = app.WorkflowNodeState{Status: app.WorkflowNodeSucceeded,
				Gather: &app.NodeGatherState{Calls: map[string]int{"read": len(input.Calls)}, Verdict: &verdict}}
		}
		calls := append([]app.ToolCall(nil), input.Calls...)
		for index := range calls {
			calls[index].SessionID, calls[index].RunID = run.SessionID, run.ID
		}
		body := h.capture(t, "ok", func() {
			if _, _, err := h.runtime.synthesizeWorkflowFinalAnswer(ctx, run, input.Goal, calls, nil, workflowprofile.DocumentModelLane, nil); err != nil {
				t.Fatalf("final answer path: %v", err)
			}
		})
		return body, mcContext{}
	case scenario.Conversation != nil:
		input := *scenario.Conversation
		run := mcRun(app.WorkflowConversationAnswer, input.Request)
		body := h.capture(t, "ok", func() {
			result := h.runtime.runWorkflowModelAnswerStep(ctx, "session_eval", run, input.Request, input.History.snapshot(h.runtime), nil)
			if result.FailureCode != "" {
				t.Fatalf("conversation path failed: %s %s", result.FailureCode, result.FailureDiagnostic)
			}
		})
		return body, mcContext{}
	}
	t.Fatalf("scenario %s has no surface input", scenario.ID)
	return nil, mcContext{}
}

// normalizeModelCapabilityBody removes per-run fields and pins the temporal
// context, so the rendered file only changes when production changes. It
// works on the request bytes so that every object keeps production's key order.
//
// Production stamps the temporal context to the second, so the body may carry
// any second from renderStarted, taken before the body was rendered, to now.
// Each of them is replaced. Comparing against the clock at this point alone
// misses a body rendered just before the second changed.
func normalizeModelCapabilityBody(t *testing.T, body json.RawMessage, renderStarted, anchor time.Time, timezone string) json.RawMessage {
	t.Helper()
	raw, err := withoutTopLevelFields(body, "model", "stream", "stream_options", "seed")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	pinned := temporalContextForTimezone(anchor, timezone)
	pinnedJSON, _ := json.Marshal(pinned)
	end := time.Now()
	for candidate := renderStarted.Truncate(time.Second); !candidate.After(end); candidate = candidate.Add(time.Second) {
		live := temporalContextForTimezone(candidate, timezone)
		liveJSON, _ := json.Marshal(live)
		text = strings.ReplaceAll(text, strings.Trim(string(liveJSON), `"`), strings.Trim(string(pinnedJSON), `"`))
	}
	stamp := "- now_utc: "
	if strings.Count(text, stamp) != strings.Count(text, stamp+anchor.UTC().Format(time.RFC3339)) {
		t.Fatal("the request carries a temporal context stamped outside the time it was rendered in")
	}
	if !json.Valid([]byte(text)) {
		t.Fatal("normalized model-capability body is not JSON")
	}
	return json.RawMessage(text)
}

// withoutTopLevelFields drops the named members of a JSON object and keeps
// every other member, and everything inside it, byte for byte in order.
func withoutTopLevelFields(body json.RawMessage, names ...string) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("request body is not a JSON object")
	}
	var out bytes.Buffer
	out.WriteByte('{')
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if slices.Contains(names, key) {
			continue
		}
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		encodedKey, _ := json.Marshal(key)
		out.Write(encodedKey)
		out.WriteByte(':')
		out.Write(value)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

type mcRequestFile struct {
	SchemaVersion   string      `json:"schema_version"`
	Note            string      `json:"note"`
	ScenariosSHA256 string      `json:"scenarios_sha256"`
	TemporalAnchor  string      `json:"temporal_anchor"`
	Requests        []mcRequest `json:"requests"`
}

type mcRequest struct {
	ID         string            `json:"id"`
	Surface    string            `json:"surface"`
	Category   string            `json:"category"`
	Language   string            `json:"language"`
	Dimensions []string          `json:"dimensions"`
	Source     string            `json:"source"`
	Checks     []json.RawMessage `json:"checks"`
	Body       json.RawMessage   `json:"body"`
}

func renderModelCapabilityRequests(t *testing.T) []byte {
	t.Helper()
	file, raw := loadModelCapabilityScenarios(t)
	anchor, err := time.Parse(time.RFC3339, file.TemporalAnchor)
	if err != nil {
		t.Fatalf("temporal_anchor: %v", err)
	}
	h := newModelCapabilityHarness(t)
	digest := sha256.Sum256(raw)
	out := mcRequestFile{
		SchemaVersion:   modelCapabilityRequestsSchema,
		Note:            "Generated by TestModelCapabilityRequestsCurrent from scenarios.json through production request code. Do not edit.",
		ScenariosSHA256: hex.EncodeToString(digest[:]),
		TemporalAnchor:  file.TemporalAnchor,
	}
	for _, scenario := range file.Scenarios {
		renderStarted := time.Now()
		body, _ := h.render(t, scenario)
		out.Requests = append(out.Requests, mcRequest{
			ID: scenario.ID, Surface: scenario.Surface, Category: scenario.Category, Language: scenario.Language,
			Dimensions: scenario.Dimensions, Source: scenario.Source, Checks: scenario.Checks,
			Body: normalizeModelCapabilityBody(t, body, renderStarted, anchor, file.Timezone),
		})
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(out); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestModelCapabilityRequestsCurrent(t *testing.T) {
	rendered := renderModelCapabilityRequests(t)
	path := filepath.Join(modelCapabilityEvalDir(t), "requests.json")
	if os.Getenv("SPARKCLAW_UPDATE_MODEL_CAPABILITY_REQUESTS") == "1" {
		if err := os.WriteFile(path, rendered, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(current, rendered) {
		t.Fatalf("eval/model-capability/requests.json no longer matches the production request path; regenerate it with SPARKCLAW_UPDATE_MODEL_CAPABILITY_REQUESTS=1 go test ./internal/agent -run TestModelCapabilityRequestsCurrent")
	}
}

func TestModelCapabilityRequestsUseProductionContracts(t *testing.T) {
	file, _ := loadModelCapabilityScenarios(t)
	h := newModelCapabilityHarness(t)
	for _, scenario := range file.Scenarios {
		raw, _ := h.render(t, scenario)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		_, structured := body["response_format"]
		wantStructured := scenario.Surface == "intent_decision" || scenario.Surface == "workflow_step"
		if wantStructured && !structured {
			t.Fatalf("%s: production %s request lost its structured-output schema", scenario.ID, scenario.Surface)
		}
		// The step schema lists its properties in decision order; the rendered
		// request must keep that order rather than an alphabetical one.
		if scenario.Surface == "workflow_step" && !bytes.Contains(raw, []byte(`"properties":{"type":`)) {
			t.Fatalf("%s: rendered workflow step schema lost the production property order", scenario.ID)
		}
		messages, _ := body["messages"].([]any)
		if len(messages) < 2 {
			t.Fatalf("%s: production request has no system/user messages", scenario.ID)
		}
	}
}

type mcResultFile struct {
	Results []struct {
		CaseID   string `json:"case_id"`
		Repeat   int    `json:"repeat"`
		Status   string `json:"status"`
		Response string `json:"response"`
	} `json:"results"`
}

type mcAcceptance struct {
	CaseID    string         `json:"case_id"`
	Repeat    int            `json:"repeat"`
	Accepted  bool           `json:"accepted"`
	Rejection string         `json:"rejection,omitempty"`
	Parsed    map[string]any `json:"parsed,omitempty"`
	Answer    string         `json:"answer,omitempty"`
}

// acceptModelCapabilityOutput applies the production parser and validator of
// one surface to a model's raw output.
func acceptModelCapabilityOutput(h *mcHarness, scenario mcScenario, context mcContext, content string) mcAcceptance {
	result := mcAcceptance{CaseID: scenario.ID}
	reject := func(err error) mcAcceptance {
		result.Rejection = err.Error()
		return result
	}
	switch scenario.Surface {
	case "intent_decision":
		decision, _, err := parseIntentDecision(content, context.eligible, false)
		if err != nil {
			return reject(err)
		}
		parsed := map[string]any{}
		switch decision.Verdict {
		case semanticrouting.VerdictClear:
			parsed["decision"], parsed["candidate_id"] = string(semanticrouting.ModelDecisionRoute), decision.Candidates[0].ID
		case semanticrouting.VerdictAmbiguous:
			parsed["decision"] = string(semanticrouting.ModelDecisionClarify)
			parsed["candidate_ids"] = []any{decision.Candidates[0].ID, decision.Candidates[1].ID}
		default:
			parsed["decision"] = string(semanticrouting.ModelDecisionNoRoute)
		}
		result.Parsed = parsed
	case "workflow_step":
		parse := func() (workflowStepOutput, error) {
			if context.gather != nil {
				return parseWorkflowGatherStepOutput(content, context.visible, *context.gather)
			}
			return parseWorkflowStepOutputForStage(content, context.visible, context.stage)
		}
		output, err := parse()
		if err != nil {
			return reject(err)
		}
		if output.Kind != "action" && context.actionsOnly && !output.Final.Unsupported {
			return reject(errors.New("the stage grammar has no final variant"))
		}
		if output.Kind == "action" {
			if definition, ok := h.tools.Definition(output.Action.Tool); ok && len(context.boundArguments) > 0 {
				required := workflowprofile.ToolDefinitionRequiredArgs(definition.InputSchema)
				for name, value := range context.boundArguments {
					if _, written := output.Action.Arguments[name]; written || slices.Contains(required, name) {
						output.Action.Arguments[name] = value
					}
				}
			}
			if err := h.tools.Validate(output.Action.Tool, output.Action.Arguments); err != nil {
				return reject(fmt.Errorf("ToolHub rejected the action arguments: %w", err))
			}
			result.Parsed = map[string]any{"type": "action", "tool": output.Action.Tool, "arguments": output.Action.Arguments, "reason": output.Action.Reason}
		} else {
			result.Parsed = map[string]any{"type": "final"}
			if output.Final.Unsupported {
				result.Parsed["status"] = workflowStepUnsupportedStatus
			} else if verdict := output.Final.Verdict; verdict != nil {
				result.Parsed["status"], result.Parsed["missing"] = string(verdict.Status), verdict.Missing
			} else if !context.finalizedByModel {
				result.Parsed["answer"] = output.Final.Answer
			}
		}
	case "final_answer", "conversation":
		answer, err := finalAnswerContent(content, FinalAnswerMarkdown)
		if err != nil {
			return reject(err)
		}
		result.Answer = answer
	default:
		return reject(fmt.Errorf("unknown surface %q", scenario.Surface))
	}
	result.Accepted = true
	return result
}

func TestModelCapabilityProductionAcceptance(t *testing.T) {
	resultsPath := os.Getenv("SPARKCLAW_MODEL_CAPABILITY_RESULTS")
	if resultsPath == "" {
		t.Skip("set SPARKCLAW_MODEL_CAPABILITY_RESULTS and SPARKCLAW_MODEL_CAPABILITY_ACCEPTANCE to judge recorded outputs")
	}
	outputPath := os.Getenv("SPARKCLAW_MODEL_CAPABILITY_ACCEPTANCE")
	if outputPath == "" {
		t.Fatal("SPARKCLAW_MODEL_CAPABILITY_ACCEPTANCE is required")
	}
	raw, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Fatal(err)
	}
	var results mcResultFile
	if err := json.Unmarshal(raw, &results); err != nil {
		t.Fatal(err)
	}
	file, _ := loadModelCapabilityScenarios(t)
	h := newModelCapabilityHarness(t)
	scenarios := map[string]mcScenario{}
	contexts := map[string]mcContext{}
	for _, scenario := range file.Scenarios {
		_, context := h.render(t, scenario)
		scenarios[scenario.ID], contexts[scenario.ID] = scenario, context
	}
	out := struct {
		SchemaVersion string         `json:"schema_version"`
		Results       []mcAcceptance `json:"results"`
	}{SchemaVersion: modelCapabilityAcceptSchema}
	for _, item := range results.Results {
		if item.Status != "completed" {
			continue
		}
		scenario, ok := scenarios[item.CaseID]
		if !ok {
			t.Fatalf("result case %q is not in scenarios.json", item.CaseID)
		}
		acceptance := acceptModelCapabilityOutput(h, scenario, contexts[item.CaseID], item.Response)
		acceptance.Repeat = item.Repeat
		out.Results = append(out.Results, acceptance)
	}
	slices.SortFunc(out.Results, func(a, b mcAcceptance) int {
		if c := strings.Compare(a.CaseID, b.CaseID); c != 0 {
			return c
		}
		return a.Repeat - b.Repeat
	})
	encoded, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outputPath, append(encoded, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
