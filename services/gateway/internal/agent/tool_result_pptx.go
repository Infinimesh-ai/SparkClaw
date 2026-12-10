package agent

import (
	"context"
	"strings"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (r Runtime) projectPPTXLocalizationPersistence(ctx context.Context, runID string, call app.ToolCall, output any) (any, error) {
	if call.WorkflowID != app.WorkflowDocumentEdit || call.WorkflowNodeID != documentworkflow.DocumentLocateEvidenceNodeID || call.Tool != toolspec.FilesRead || r.store == nil {
		return output, nil
	}
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if !ok || run.Workflow == nil || !strings.EqualFold(firstNonEmptyString(run.Workflow.Route.Facts["document_format"], run.Workflow.Route.Slots.Format), app.DocumentFormatPPTX) {
		return output, nil
	}
	outputMap, ok := outputAsMap(output)
	if !ok {
		return output, nil
	}
	projected, ok := documentworkflow.PPTXBusinessProjectionResult(
		outputMap,
		strings.TrimSpace(run.Workflow.Route.Facts[documentworkflow.PPTXScopeFact]),
		documentworkflow.DecodePPTXSlideIndexes(run.Workflow.Route.Facts[documentworkflow.PPTXSlideIndexesFact]),
	)
	if !ok {
		return output, nil
	}
	return projected, nil
}
