package documents

import (
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// LargeDocumentEditUnsupported blocks document.edit on a document too large
// to read whole (docs/large-document-context-design.md section 4.8).
const LargeDocumentEditUnsupported = "large_document_edit_unsupported"

type EditProfile struct{}

func (EditProfile) ID() app.WorkflowID           { return app.WorkflowDocumentEdit }
func (EditProfile) Revision() int                { return 7 }
func (EditProfile) Capability() app.CapabilityID { return app.CapabilityDocumentEdit }
func (EditProfile) RoutingSemantics() workflowRoutingSemantics {
	return documentEditRoutingSemantics()
}
func (EditProfile) Finalization() workflowFinalizationMode {
	return workflowFinalizationGrounded
}
func (p EditProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	target := app.TargetRef{Kind: app.TargetKindWorkspacePath, Ref: route.Slots.TargetRef}
	intent := singleObjectiveIntent(sourceTurnID, app.IntentDomainWorkspace, app.IntentOperationProcess, target, app.DataScopeWorkspace)
	confirmNodeID := app.WorkflowNodeID("confirm_document_target")
	locateNodeID := app.WorkflowNodeID("document_locate_evidence")
	decisionNodeID := app.WorkflowNodeID("select_edit_operation")
	editNodeID := app.WorkflowNodeID("document_edit")
	readScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
		Name: app.ToolCapabilityDocumentRead, Qualifiers: map[string]string{app.CapabilityQualifierFormat: route.Facts["document_format"]},
	}}}
	editScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
		Name: app.ToolCapabilityDocumentEdit, Qualifiers: map[string]string{app.CapabilityQualifierFormat: route.Facts["document_format"]},
	}}}
	return intent, app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(),
		InitialNodeIDs: []app.WorkflowNodeID{confirmNodeID}, Completion: app.CompletionEvidence, ResultProjection: app.WorkflowResultOutputsOnly,
		Nodes: []app.WorkflowNode{
			{
				ID: confirmNodeID, InitialStage: "confirm_document_target",
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Persist the exact governed document identity and frozen path", Completion: app.CompletionDeterministic},
				InitialScope: app.CapabilityScope{},
				AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 1,
			},
			{
				ID: locateNodeID, InitialStage: "read_for_edit", DependsOn: []app.WorkflowNodeID{confirmNodeID},
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Read the governed document and locate structured evidence for the requested change", Completion: app.CompletionEvidence},
				InitialScope: readScope,
				ArgumentBindings: []app.ArgumentBinding{{
					Capability: app.ToolCapabilityDocumentRead, Argument: "path", ResourceKind: "path", Source: app.ArgumentBindingRouteSlot, SourceKey: "target_ref",
				}},
				AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 1, InvocationMode: app.WorkflowInvocationDirectOnce,
			},
			{
				ID: decisionNodeID, InitialStage: "select_edit_operation", DependsOn: []app.WorkflowNodeID{locateNodeID},
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Choose exactly one registered editor operation from the located document evidence", Completion: app.CompletionDecision},
				InitialScope: editScope,
				AllowedRisks: []app.RiskLevel{app.RiskReversible}, MaxAttempts: 2,
			},
			{
				ID: editNodeID, InitialStage: "edit_by_type", DependsOn: []app.WorkflowNodeID{decisionNodeID},
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Apply the selected bounded edit to a governed output copy", Completion: app.CompletionEvidence},
				InitialScope: editScope,
				ArgumentBindings: []app.ArgumentBinding{
					{Capability: app.ToolCapabilityDocumentEdit, Argument: "path", ResourceKind: "path", Source: app.ArgumentBindingIntentTarget, TargetKinds: []app.TargetKind{app.TargetKindWorkspacePath}},
					{Capability: app.ToolCapabilityDocumentEdit, Argument: "output_path", ResourceKind: "path", Source: app.ArgumentBindingRouteFact, SourceKey: "output_path"},
				},
				AllowedRisks: []app.RiskLevel{app.RiskReversible}, MaxAttempts: 2,
			}},
	}, nil
}
func (EditProfile) Prepare(state *app.WorkflowState) (workflowPreparation, error) {
	return documentTargetPreparation(state)
}
func (EditProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	if outcome.NodeID == "document_locate_evidence" && containsOutcomeSignal(outcome.Signals, app.OutcomeSignalContentAvailable) {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "document_evidence_located"
	} else if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalRetrievalRequired) {
		// Editors re-read the whole source, which a document too large to
		// read whole cannot provide.
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, LargeDocumentEditUnsupported
	} else if outcome.NodeID == "document_edit" && containsOutcomeSignal(outcome.Signals, app.OutcomeSignalEditCompleted) {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "document_edit_completed"
	} else {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "document_edit_failed"
	}
	return assessment
}
func (EditProfile) StageContext(state *app.WorkflowState) workflowStageContext {
	operation := "modify"
	if len(state.ActiveNodeIDs) > 0 && state.ActiveNodeIDs[0] == "document_locate_evidence" {
		operation = "inspect"
	}
	stageContext := workflowStageContextForState(state, operation, "workspace", "workspace", "", "Dispatched by the staged document.edit workflow contract.")
	if len(state.ActiveNodeIDs) > 0 && state.ActiveNodeIDs[0] == "document_edit" {
		stageContext.EvidenceRequirements = []workflowEvidenceRequirement{{
			SourceNodeID: "document_locate_evidence", Mode: workflowEvidenceStructured,
		}}
	}
	return stageContext
}
func (EditProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}

func (EditProfile) DecisionResolvedInstruction(entry app.ToolDirectoryEntry) string {
	operation := strings.TrimSpace(entry.Capability.Qualifiers[app.CapabilityQualifierOperation])
	return "workflow_stage: edit_operation_selected operation=" + operation + ". Use the complete structured_document_v1 observation to edit only the requested stable block, paragraph, cell, row, slide, or pages. Call the single materialized editor with the frozen input/output paths; its reversible action must enter Policy approval rather than asking for conversational confirmation."
}

func documentTargetPreparation(state *app.WorkflowState) (workflowPreparation, error) {
	if state == nil {
		return workflowPreparation{}, errors.New("document target confirmation requires workflow state")
	}
	documentID := strings.TrimSpace(state.Route.Facts["document_id"])
	path := strings.TrimSpace(state.Route.Slots.TargetRef)
	format := strings.TrimSpace(state.Route.Facts["document_format"])
	if documentID == "" || path == "" || format == "" {
		return workflowPreparation{}, errors.New("document target confirmation requires a durable document ID, frozen path, and format")
	}
	sourceID := firstNonEmptyString(
		strings.TrimSpace(state.Route.Facts["document_source_id"]),
		documentID,
	)
	refs := []app.ResourceRef{{
		Kind:       "document",
		Ref:        documentID,
		Provenance: sourceID,
		Attributes: map[string]string{
			"path":       path,
			"format":     format,
			"source":     strings.TrimSpace(state.Route.Facts["document_source"]),
			"source_id":  sourceID,
			"activity":   strings.TrimSpace(state.Route.Facts["document_activity"]),
			"provenance": strings.TrimSpace(state.Route.Facts["target_provenance"]),
		},
	}}
	// A multi-target read confirms every grounded document the same way.
	for index := 1; index < len(state.Route.Slots.TargetRefs); index++ {
		fact := func(key string) string {
			return strings.TrimSpace(state.Route.Facts[groundedTargetFactKey(index, key)])
		}
		id, targetPath, targetFormat := fact("document_id"), fact("path"), fact("document_format")
		if id == "" || targetPath == "" || targetFormat == "" || targetPath != strings.TrimSpace(state.Route.Slots.TargetRefs[index]) {
			return workflowPreparation{}, errors.New("document target confirmation requires a durable document ID, frozen path, and format for every target")
		}
		targetSource := firstNonEmptyString(fact("document_source_id"), id)
		refs = append(refs, app.ResourceRef{Kind: "document", Ref: id, Provenance: targetSource, Attributes: map[string]string{
			"path": targetPath, "format": targetFormat, "source": fact("document_source"), "source_id": targetSource,
			"activity": fact("document_activity"), "provenance": fact("target_provenance"),
		}})
	}
	return workflowPreparation{CompleteNode: true, OutcomeRefs: refs}, nil
}

func (EditProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"document_locate_evidence": {app.ToolCapabilityDocumentRead}}
}
