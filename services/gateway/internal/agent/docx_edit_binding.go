package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (r Runtime) bindDOCXMutationEvidence(ctx context.Context, run app.AgentRun, operation string, args map[string]any) (map[string]any, error) {
	evidence, ok, err := r.currentDOCXReadEvidence(ctx, run, args)
	if err != nil {
		return nil, err
	}
	if !ok {
		return args, nil
	}
	if cleanOptionalString(args[app.DocumentSourceSHA256Argument]) == "" {
		args[app.DocumentSourceSHA256Argument] = evidence.SourceSHA256
	}
	if _, supplied := anyMap(args["source_evidence"]); !supplied {
		args["source_evidence"] = documentworkflow.DOCXSourceEvidenceBinding(evidence, operation)
	}
	if operation == app.DocumentOperationReplaceText {
		if len(documentAnySliceFromAny(args["evidence_targets"])) == 0 {
			args["evidence_targets"] = documentworkflow.DOCXReplacementEvidence(evidence.Blocks, args)
		}
		return args, nil
	}
	position := strings.ToLower(cleanOptionalString(args["position"]))
	if operation == app.DocumentOperationInsertParagraph && (position == "start" || position == "end") {
		args["document_boundary"] = position
		return args, nil
	}
	paragraph, ok := documentworkflow.MatchDOCXParagraphEvidence(evidence.Blocks, documentworkflow.MustDOCXParagraphTarget(args))
	if !ok {
		return args, nil
	}
	args["location"] = documentworkflow.CanonicalDOCXParagraphLocation(paragraph)
	args["paragraph_index"] = paragraph.Index
	if cleanOptionalString(args["source_hash"]) == "" {
		args["source_hash"] = paragraph.SourceHash
	}
	if cleanOptionalString(args["old_text"]) == "" {
		args["old_text"] = paragraph.Text
	}
	if operation == app.DocumentOperationSetTextStyle && cleanOptionalString(args["before_format_sha256"]) == "" {
		args["before_format_sha256"] = documentworkflow.DOCXParagraphFormatSHA256(evidence.Paragraphs, paragraph)
	}
	return args, nil
}

func (r Runtime) validateDOCXMutationEvidence(ctx context.Context, run app.AgentRun, toolName, operation string, args map[string]any) error {
	evidence, ok, err := r.currentDOCXReadEvidence(ctx, run, args)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s does not have current workflow localization evidence", toolName)
	}
	return documentworkflow.ValidateDOCXMutationAgainstEvidence(toolName, operation, args, evidence)
}

func (r Runtime) currentDOCXReadEvidence(ctx context.Context, run app.AgentRun, args map[string]any) (documentworkflow.DOCXReadEvidence, bool, error) {
	if run.Workflow == nil || r.store == nil {
		return documentworkflow.DOCXReadEvidence{}, false, nil
	}
	locateState, ok := run.Workflow.Nodes[documentworkflow.DocumentLocateEvidenceNodeID]
	if !ok || locateState.Status != app.WorkflowNodeSucceeded || len(locateState.ToolCallIDs) != 1 {
		return documentworkflow.DOCXReadEvidence{}, false, nil
	}
	call, ok, err := r.store.GetToolCall(ctx, locateState.ToolCallIDs[0])
	if err != nil {
		return documentworkflow.DOCXReadEvidence{}, false, err
	}
	if !ok || call.RunID != run.ID || call.SessionID != run.SessionID ||
		call.WorkflowID != app.WorkflowDocumentEdit || call.WorkflowNodeID != documentworkflow.DocumentLocateEvidenceNodeID ||
		call.ScopeRevision != locateState.ScopeRevision || call.Tool != toolspec.FilesRead || !toolCallCompleted(call) {
		return documentworkflow.DOCXReadEvidence{}, false, nil
	}
	result, ok := anyMap(call.Result)
	if !ok || !sameDocumentReadPath(strings.TrimSpace(stringValue(args["path"])), call, result) {
		return documentworkflow.DOCXReadEvidence{}, false, nil
	}
	evidence, ok := documentworkflow.DOCXReadEvidenceFromResult(result)
	if !ok {
		return documentworkflow.DOCXReadEvidence{}, false, nil
	}
	evidence.SourceToolCallID = call.ID
	evidence.SourceNodeID = call.WorkflowNodeID
	evidence.SourceScopeRevision = call.ScopeRevision
	evidence.SourceSessionID = call.SessionID
	evidence.SourceRunID = call.RunID
	evidence.SourcePath = strings.TrimSpace(stringValue(firstNonNil(result["rel_path"], call.Arguments["path"])))
	return evidence, true, nil
}

func (r Runtime) revalidateApprovedDOCXMutation(ctx context.Context, call app.ToolCall, operation string) error {
	run, ok, err := r.store.GetRun(ctx, call.RunID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("approved DOCX mutation run is unavailable")
	}
	initial, ok, err := r.currentDOCXReadEvidence(ctx, run, call.Arguments)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("approved DOCX mutation lost its workflow localization evidence")
	}
	if err := documentworkflow.ValidateDOCXMutationAgainstEvidence(call.Tool, operation, call.Arguments, initial); err != nil {
		return err
	}
	read, err := r.tools.Execute(ctx, toolspec.FilesRead, map[string]any{"path": call.Arguments["path"]}, call.SessionID, call.RunID)
	if err != nil {
		return fmt.Errorf("approved DOCX mutation source could not be reread: %w", err)
	}
	result, ok := anyMap(read.Output)
	if !ok {
		return errors.New("approved DOCX mutation source reread is invalid")
	}
	fresh, ok := documentworkflow.DOCXReadEvidenceFromResult(result)
	if !ok {
		return errors.New("approved DOCX mutation source reread lacks structured evidence")
	}
	if err := documentworkflow.ValidateDOCXMutationTargetAgainstEvidence(call.Tool, operation, call.Arguments, fresh); err != nil {
		return fmt.Errorf("approved DOCX mutation is stale: %w", err)
	}
	return nil
}
