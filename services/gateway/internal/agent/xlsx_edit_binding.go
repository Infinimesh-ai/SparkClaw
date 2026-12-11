package agent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func bindXLSXEditEvidence(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, operation string, args map[string]any) (map[string]any, error) {
	evidence, ok, err := currentXLSXEditEvidence(ctx, host, run, operation, args)
	if err != nil {
		return nil, err
	}
	if !ok {
		return args, nil
	}
	if cleanOptionalString(args[app.DocumentSourceSHA256Argument]) == "" {
		args[app.DocumentSourceSHA256Argument] = evidence.SourceSHA256
	}
	if evidence.Sheet != "" {
		args["sheet"] = evidence.Sheet
	}
	if evidence.Cell != "" {
		args["cell"] = evidence.Cell
	}
	field := documentworkflow.XLSXTargetHashArgument(operation)
	if field != "" && cleanOptionalString(args[field]) == "" {
		args[field] = evidence.TargetHash
	}
	return args, nil
}

func validateXLSXEditEvidence(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, operation string, args map[string]any) error {
	evidence, ok, err := currentXLSXEditEvidence(ctx, host, run, operation, args)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("XLSX edit target does not match current workflow localization evidence")
	}
	if cleanOptionalString(args[app.DocumentSourceSHA256Argument]) != evidence.SourceSHA256 {
		return errors.New("XLSX " + app.DocumentSourceSHA256Argument + " conflicts with current workflow localization evidence")
	}
	if field := documentworkflow.XLSXTargetHashArgument(operation); field != "" && cleanOptionalString(args[field]) != evidence.TargetHash {
		return errors.New("XLSX " + field + " conflicts with current workflow localization evidence")
	}
	root := host.Tools().Config().Workspaces.DefaultRoot
	inputRef, format, err := host.PreflightDocumentPath(root, cleanOptionalString(args["path"]), false)
	if err != nil || format != app.DocumentFormatXLSX {
		return errors.New("XLSX package preflight could not resolve the evidence-bound workbook")
	}
	packagePath := filepath.Join(root, filepath.FromSlash(inputRef))
	if _, err := document.ValidateXLSXPackageForOperation(packagePath, operation, args); err != nil {
		return err
	}
	return nil
}

func currentXLSXEditEvidence(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, operation string, args map[string]any) (documentworkflow.XLSXEditEvidence, bool, error) {
	document, ok, err := currentXLSXReadDocument(ctx, host, run, args)
	if err != nil {
		return documentworkflow.XLSXEditEvidence{}, false, err
	}
	if !ok {
		return documentworkflow.XLSXEditEvidence{}, false, nil
	}
	metadata, _ := anyMap(document["metadata"])
	evidence := documentworkflow.XLSXEditEvidence{
		Operation: operation, SourceSHA256: cleanOptionalString(metadata["sha256"]),
	}
	if evidence.SourceSHA256 == "" {
		return documentworkflow.XLSXEditEvidence{}, false, nil
	}
	if operation == app.DocumentOperationReplaceText {
		return evidence, true, nil
	}
	sheet, ok := documentworkflow.MatchXLSXSheetEvidence(documentAnySliceFromAny(document["sheets"]), cleanOptionalString(args["sheet"]))
	if !ok {
		return documentworkflow.XLSXEditEvidence{}, false, nil
	}
	evidence.Sheet = cleanOptionalString(sheet["name"])
	switch operation {
	case app.DocumentOperationUpdateCell:
		cell, found := documentworkflow.MatchXLSXCellEvidence(sheet, cleanOptionalString(args["cell"]))
		if !found {
			return documentworkflow.XLSXEditEvidence{}, false, nil
		}
		evidence.Cell = strings.ToUpper(cleanOptionalString(cell["address"]))
		evidence.TargetHash = cleanOptionalString(cell["source_hash"])
	case app.DocumentOperationInsertRow, app.DocumentOperationDeleteRow, app.DocumentOperationUpdateRow:
		row, found := documentworkflow.MatchXLSXRowEvidence(sheet, intLikeValue(args["row"]))
		if !found {
			return documentworkflow.XLSXEditEvidence{}, false, nil
		}
		evidence.TargetHash = cleanOptionalString(row["source_hash"])
	case app.DocumentOperationAppendRow:
		evidence.TargetHash = cleanOptionalString(sheet["source_hash"])
	default:
		return documentworkflow.XLSXEditEvidence{}, false, nil
	}
	return evidence, evidence.TargetHash != "", nil
}

func currentXLSXReadDocument(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, args map[string]any) (map[string]any, bool, error) {
	if run.Workflow == nil || host.Store() == nil {
		return nil, false, nil
	}
	locateState, ok := run.Workflow.Nodes[documentworkflow.DocumentLocateEvidenceNodeID]
	if !ok || locateState.Status != app.WorkflowNodeSucceeded || len(locateState.ToolCallIDs) != 1 {
		return nil, false, nil
	}
	call, ok, err := host.Store().GetToolCall(ctx, locateState.ToolCallIDs[0])
	if err != nil {
		return nil, false, err
	}
	if !ok || call.RunID != run.ID || call.SessionID != run.SessionID ||
		call.WorkflowID != app.WorkflowDocumentEdit || call.WorkflowNodeID != documentworkflow.DocumentLocateEvidenceNodeID ||
		call.ScopeRevision != locateState.ScopeRevision || call.Tool != toolspec.FilesRead || !toolCallCompleted(call) {
		return nil, false, nil
	}
	result, ok := anyMap(call.Result)
	if !ok || !sameDocumentReadPath(cleanOptionalString(args["path"]), call, result) {
		return nil, false, nil
	}
	document, ok := anyMap(result["document"])
	if !ok || !strings.EqualFold(cleanOptionalString(document["format"]), app.DocumentFormatXLSX) {
		return nil, false, nil
	}
	return document, true, nil
}
