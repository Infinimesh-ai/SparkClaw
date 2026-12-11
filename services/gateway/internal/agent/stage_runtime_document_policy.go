package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Runtime is the DocumentPolicyHost of the document format policies; each
// method forwards to the Runtime glue the stage loop uses.
var _ workflowprofile.DocumentPolicyHost = Runtime{}

func (r Runtime) ExecuteTool(ctx context.Context, name string, args map[string]any, sessionID, runID string) (any, error) {
	result, err := r.tools.Execute(ctx, name, args, sessionID, runID)
	if err != nil {
		return nil, err
	}
	return result.Output, nil
}

func (r Runtime) PreflightDocumentPath(workspaceRoot, requestedPath string, edit bool) (string, string, error) {
	preflight, err := preflightDocumentPath(workspaceRoot, requestedPath, edit)
	return preflight.InputRef, preflight.Format, err
}

func (r Runtime) WorkflowEvidenceSource(ctx context.Context, run app.AgentRun, sourceNodeID app.WorkflowNodeID) (app.ToolCall, string, error) {
	return r.resolveWorkflowEvidenceCall(ctx, run, workflowprofile.EvidenceRequirement{SourceNodeID: sourceNodeID})
}

func (r Runtime) ReadArchivedToolObservation(ctx context.Context, run app.AgentRun, call app.ToolCall) (any, int, error) {
	return r.readArchivedToolObservation(ctx, run, call)
}

func (r Runtime) SliceStructuredDocumentEvidence(output map[string]any, maxBytes int) string {
	return sliceDocumentStructuredEvidence(output, maxBytes)
}
