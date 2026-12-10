package agent

import (
	"context"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// pdf.transform takes page numbers whose meaning depends on the operation: a
// model asked to "delete page 2" of a three-page PDF has answered with the
// pages that remain ([1, 3]), and an approved run then removed the wrong
// pages. When the request names its pages once and plainly, the call must list
// exactly those pages.

func (r Runtime) validatePDFTransformEvidence(_ context.Context, run app.AgentRun, operation string, args map[string]any) error {
	if run.Workflow == nil {
		return nil
	}
	return documentworkflow.ValidatePDFTransformRequestPages(run.Workflow.Route.Slots.Query, operation, args)
}
