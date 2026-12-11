package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func bindPPTXEditArguments(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, operation string, args map[string]any) (map[string]any, error) {
	if run.Workflow == nil {
		return args, nil
	}
	if cleanOptionalString(args[app.DocumentSourceSHA256Argument]) == "" {
		sourceSHA, err := currentPPTXWorkflowSourceSHA256(ctx, host, run, args)
		if err != nil {
			return nil, err
		}
		if sourceSHA != "" {
			args[app.DocumentSourceSHA256Argument] = sourceSHA
		}
	}
	indexes := documentworkflow.DecodePPTXSlideIndexes(run.Workflow.Route.Facts[documentworkflow.PPTXSlideIndexesFact])
	if len(indexes) == 0 {
		indexes = documentworkflow.ExplicitSlideIndexes(run.Workflow.Route.Slots.Query)
	}
	switch operation {
	case app.DocumentOperationUpdateSlide:
		slideIndex := intLikeValue(args["slide_index"])
		if len(indexes) > 0 {
			slideIndex = indexes[0]
			args["slide_index"] = slideIndex
		}
		updates, err := bindPPTXUpdates(ctx, host, run, args, slideIndex, anySlice(args["updates"]))
		if err != nil {
			return nil, err
		}
		args["updates"] = updates
	case app.DocumentOperationUpdateDeck:
		for _, value := range anySlice(args["slide_updates"]) {
			slideUpdate, ok := anyMap(value)
			if !ok {
				continue
			}
			slideIndex := intLikeValue(slideUpdate["slide_index"])
			updates, err := bindPPTXUpdates(ctx, host, run, args, slideIndex, anySlice(slideUpdate["updates"]))
			if err != nil {
				return nil, err
			}
			slideUpdate["updates"] = updates
		}
	case app.DocumentOperationAddSlide:
		if len(indexes) > 0 {
			args["after_slide_index"] = indexes[0]
		}
		query := strings.ToLower(run.Workflow.Route.Slots.Query)
		if len(indexes) > 1 &&
			(strings.Contains(query, "style") || strings.Contains(query, "template") || strings.Contains(query, "样式") || strings.Contains(query, "模板")) {
			args["template_slide_ref"] = fmt.Sprintf("slide:%d", indexes[1])
			delete(args, "layout_ref")
		}
		templateIndex := 0
		if _, err := fmt.Sscanf(strings.TrimSpace(stringValue(args["template_slide_ref"])), "slide:%d", &templateIndex); err == nil && templateIndex > 0 {
			updates, err := bindPPTXUpdates(ctx, host, run, args, templateIndex, anySlice(args["template_updates"]))
			if err != nil {
				return nil, err
			}
			args["template_updates"] = updates
		}
	case app.DocumentOperationDuplicateSlide, app.DocumentOperationDeleteSlide:
		if len(indexes) > 0 {
			args["slide_index"] = indexes[0]
		}
	}
	return args, nil
}

func currentPPTXWorkflowSourceSHA256(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, args map[string]any) (string, error) {
	if run.Workflow == nil || host.Store() == nil {
		return "", nil
	}
	state, ok := run.Workflow.Nodes[documentworkflow.DocumentLocateEvidenceNodeID]
	if !ok || state.Status != app.WorkflowNodeSucceeded || len(state.ToolCallIDs) != 1 {
		return "", nil
	}
	call, ok, err := host.Store().GetToolCall(ctx, state.ToolCallIDs[0])
	if err != nil {
		return "", err
	}
	if !ok || call.RunID != run.ID || call.SessionID != run.SessionID || call.WorkflowID != app.WorkflowDocumentEdit ||
		call.WorkflowNodeID != documentworkflow.DocumentLocateEvidenceNodeID || call.ScopeRevision != state.ScopeRevision ||
		call.Tool != toolspec.FilesRead || !toolCallCompleted(call) {
		return "", nil
	}
	result, ok := anyMap(call.Result)
	if !ok || !sameDocumentReadPath(strings.TrimSpace(stringValue(args["path"])), call, result) {
		return "", nil
	}
	document, ok := anyMap(result["document"])
	if !ok || !strings.EqualFold(strings.TrimSpace(stringValue(document["format"])), app.DocumentFormatPPTX) {
		return "", nil
	}
	metadata, _ := anyMap(document["metadata"])
	return strings.TrimSpace(stringValue(firstNonNil(metadata["sha256"], result[app.DocumentSourceSHA256Argument]))), nil
}

func bindPPTXUpdates(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, args map[string]any, slideIndex int, updates []any) ([]any, error) {
	if slideIndex <= 0 {
		return updates, nil
	}
	shapeText, err := pptxSlideShapeText(ctx, host, run, strings.TrimSpace(stringValue(args["path"])), slideIndex)
	if err != nil {
		return nil, err
	}
	if len(shapeText) == 0 {
		return updates, nil
	}
	for _, value := range updates {
		update, ok := anyMap(value)
		if !ok {
			continue
		}
		// The source paragraph structure determines whether newlines become soft
		// breaks or separate paragraphs. Model output must not override it.
		delete(update, "break_mode")
		newText := strings.TrimSpace(stringValue(update["text"]))
		if newText == "" || newText == "<nil>" {
			if alias := strings.TrimSpace(stringValue(update["new_text"])); alias != "" && alias != "<nil>" {
				update["text"] = update["new_text"]
			}
		}
		delete(update, "new_text")
		shapeIndex := intLikeValue(update["shape_index"])
		oldText := strings.TrimSpace(stringValue(update["old_text"]))
		if oldText != "" && oldText != "<nil>" {
			continue
		}
		if exact, ok := shapeText[shapeIndex]; ok {
			update["old_text"] = exact
		}
	}
	return updates, nil
}

func pptxSlideShapeText(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, expectedPath string, slideIndex int) (map[int]string, error) {
	storedCalls, err := host.Store().ListToolCalls(ctx, run.SessionID)
	if err != nil {
		return nil, err
	}
	calls := []app.ToolCall{}
	for _, call := range storedCalls {
		if call.RunID == run.ID {
			calls = append(calls, call)
		}
	}
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.Tool != toolspec.FilesRead || !toolCallCompleted(call) {
			continue
		}
		result, ok := anyMap(call.Result)
		if !ok || !sameDocumentReadPath(expectedPath, call, result) {
			continue
		}
		document, ok := anyMap(result["document"])
		if !ok || strings.ToLower(strings.TrimSpace(stringValue(document["format"]))) != app.DocumentFormatPPTX {
			continue
		}
		shapeText := map[int]string{}
		for _, value := range documentAnySliceFromAny(document["blocks"]) {
			block, ok := anyMap(value)
			if !ok {
				continue
			}
			location, _ := anyMap(block["location"])
			format, _ := anyMap(firstNonNil(block["format_metadata"], block["format"]))
			if intLikeValue(location["slide_index"]) != slideIndex ||
				strings.TrimSpace(stringValue(firstNonNil(block["type"], block["kind"], location["block_type"]))) != "shape_text" ||
				intLikeValue(location["group_child_index"]) > 0 || (format["editable"] != nil && !boolValue(format["editable"])) {
				continue
			}
			shapeIndex := intLikeValue(location["shape_index"])
			text := stringValue(block["text"])
			if shapeIndex > 0 && strings.TrimSpace(text) != "" && text != "<nil>" {
				shapeText[shapeIndex] = text
			}
		}
		return shapeText, nil
	}
	return nil, nil
}

func validatePPTXEditEvidence(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, operation string, args map[string]any) error {
	evidence, err := currentPPTXWorkflowEditEvidence(ctx, host, run, args)
	if err != nil {
		return err
	}
	if source := strings.TrimSpace(stringValue(args[app.DocumentSourceSHA256Argument])); source == "" {
		return fmt.Errorf("pptx.%s requires current %s evidence", operation, app.DocumentSourceSHA256Argument)
	} else if !strings.EqualFold(source, evidence.SourceSHA256) {
		return fmt.Errorf("pptx.%s %s conflicts with current workflow localization evidence", operation, app.DocumentSourceSHA256Argument)
	}
	return documentworkflow.ValidatePPTXEditAgainstEvidence(run, operation, args, evidence)
}

func currentPPTXWorkflowEditEvidence(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, args map[string]any) (documentworkflow.PPTXWorkflowEditEvidence, error) {
	if run.Workflow == nil || host.Store() == nil {
		return documentworkflow.PPTXWorkflowEditEvidence{}, errors.New("PPTX edit requires current workflow localization evidence")
	}
	state, ok := run.Workflow.Nodes[documentworkflow.DocumentLocateEvidenceNodeID]
	if !ok || state.Status != app.WorkflowNodeSucceeded || len(state.ToolCallIDs) != 1 {
		return documentworkflow.PPTXWorkflowEditEvidence{}, errors.New("PPTX edit requires one completed current workflow localization read")
	}
	call, ok, err := host.Store().GetToolCall(ctx, state.ToolCallIDs[0])
	if err != nil {
		return documentworkflow.PPTXWorkflowEditEvidence{}, err
	}
	if !ok || call.RunID != run.ID || call.SessionID != run.SessionID || call.WorkflowID != app.WorkflowDocumentEdit ||
		call.WorkflowNodeID != documentworkflow.DocumentLocateEvidenceNodeID || call.ScopeRevision != state.ScopeRevision ||
		call.Tool != toolspec.FilesRead || !toolCallCompleted(call) {
		return documentworkflow.PPTXWorkflowEditEvidence{}, errors.New("PPTX edit localization evidence does not belong to the active workflow run")
	}
	result, ok := anyMap(call.Result)
	if !ok || !sameDocumentReadPath(strings.TrimSpace(stringValue(args["path"])), call, result) {
		return documentworkflow.PPTXWorkflowEditEvidence{}, errors.New("PPTX edit path does not match current workflow localization evidence")
	}
	evidence, err := documentworkflow.PPTXWorkflowEditEvidenceFromResult(result)
	if err != nil {
		return documentworkflow.PPTXWorkflowEditEvidence{}, err
	}
	return evidence, nil
}

func revalidateApprovedPPTXMutation(ctx context.Context, host workflowprofile.DocumentPolicyHost, call app.ToolCall, operation string) error {
	run, ok, err := host.Store().GetRun(ctx, call.RunID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("approved PPTX mutation run is unavailable")
	}
	initial, err := currentPPTXWorkflowEditEvidence(ctx, host, run, call.Arguments)
	if err != nil {
		return errors.New("approved PPTX mutation lost its workflow localization evidence")
	}
	if source := strings.TrimSpace(stringValue(call.Arguments[app.DocumentSourceSHA256Argument])); source == "" || !strings.EqualFold(source, initial.SourceSHA256) {
		return &app.CodedToolError{Code: app.ToolErrorPPTXRenderSourceStale, Err: errors.New("approved PPTX mutation source evidence conflicts with its localization read")}
	}
	if err := documentworkflow.ValidatePPTXEditAgainstEvidence(run, operation, call.Arguments, initial); err != nil {
		return err
	}
	read, err := host.ExecuteTool(ctx, toolspec.FilesRead, map[string]any{"path": call.Arguments["path"]}, call.SessionID, call.RunID)
	if err != nil {
		return fmt.Errorf("approved PPTX mutation source could not be reread: %w", err)
	}
	result, ok := anyMap(read)
	if !ok {
		return errors.New("approved PPTX mutation source reread is invalid")
	}
	fresh, err := documentworkflow.PPTXWorkflowEditEvidenceFromResult(result)
	if err != nil {
		return fmt.Errorf("approved PPTX mutation source reread lacks structured evidence: %w", err)
	}
	if err := documentworkflow.ValidatePPTXEditAgainstEvidence(run, operation, call.Arguments, fresh); err != nil {
		return &app.CodedToolError{Code: app.ToolErrorPPTXRenderSourceStale, Err: fmt.Errorf("approved PPTX mutation is stale: %w", err)}
	}
	return nil
}
