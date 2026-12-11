package documents

import (
	"context"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// ProjectLocalizationPersistence projects the persisted result of the
// document.edit localization read of a PPTX deck to its business scope.
func ProjectLocalizationPersistence(ctx context.Context, store workflowprofile.StageStore, runID string, call app.ToolCall, output any) (any, error) {
	if call.WorkflowID != app.WorkflowDocumentEdit || call.WorkflowNodeID != DocumentLocateEvidenceNodeID || call.Tool != toolspec.FilesRead || store == nil {
		return output, nil
	}
	run, ok, err := store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if !ok || run.Workflow == nil || !strings.EqualFold(firstNonEmptyString(run.Workflow.Route.Facts["document_format"], run.Workflow.Route.Slots.Format), app.DocumentFormatPPTX) {
		return output, nil
	}
	outputMap, ok := workflowprofile.OutputAsMap(output)
	if !ok {
		return output, nil
	}
	projected, ok := PPTXBusinessProjectionResult(
		outputMap,
		strings.TrimSpace(run.Workflow.Route.Facts[PPTXScopeFact]),
		DecodePPTXSlideIndexes(run.Workflow.Route.Facts[PPTXSlideIndexesFact]),
	)
	if !ok {
		return output, nil
	}
	return projected, nil
}
