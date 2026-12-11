package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Runtime is the ReplyRuntime of the domain runs that bypass intent routing
// and answer directly.
var _ workflowprofile.ReplyRuntime = Runtime{}

func (r Runtime) MatchedRoute(capability app.CapabilityID, reason string) app.RouteDecision {
	route := app.RouteDecision{SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: r.capabilities.Revision(),
		Confidence: 1, Reason: reason}
	if path, err := r.capabilities.PathTo(capability); err == nil {
		route.CapabilityPath = path
	}
	return route
}

// FinishReply persists the reply, runs AfterReply and completes the run.
// The reply is stored before finishRun saves the final state: a client
// refetches the conversation when the run finishes and must find it.
func (r Runtime) FinishReply(ctx context.Context, run app.AgentRun, finish workflowprofile.ReplyFinish) (workflowprofile.FinishedReply, error) {
	ctx = context.WithoutCancel(ctx)
	now := time.Now().UTC()
	if finish.Emit != nil && finish.Reply != "" {
		_ = finish.Emit(StreamEvent{Type: "text_delta", Text: finish.Reply})
	}
	message, err := r.store.AddMessage(ctx, app.Message{SessionID: run.SessionID, RunID: run.ID, Role: "assistant", Content: finish.Reply, CreatedAt: now})
	if err != nil {
		return workflowprofile.FinishedReply{}, fmt.Errorf("persist %s reply: %w", finish.Label, err)
	}
	if finish.AfterReply != nil {
		finish.AfterReply(ctx, message)
	}
	finished, err := r.finishRun(ctx, run, runFinish{
		Label: finish.Label, State: finish.State, Summary: finish.Reply, Now: now, Trail: runTrailNone,
		Result: func(ctx context.Context, run app.AgentRun) (*app.WorkflowResult, error) {
			ownerID, authorization, err := r.workflowResultIdentity(ctx, run)
			if err != nil {
				return nil, err
			}
			return &app.WorkflowResult{
				SchemaVersion: app.WorkflowResultSchemaVersion, ID: "workflow_result_" + run.ID, RunID: run.ID, OwnerID: ownerID, Authorization: authorization,
				Status: finish.Status, CapabilityPath: append([]app.CapabilityID(nil), finish.Route.CapabilityPath...), Workflow: finish.Workflow,
				Content:     app.MessageContent{Parts: []app.MessagePart{{ID: "result_text", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: finish.Reply}}},
				ReturnRoute: workflowResultReturnRoute(finish.Status, finish.ReturnRoute),
			}, nil
		},
		AfterMessage: finish.AfterMessage,
	})
	if err != nil {
		return workflowprofile.FinishedReply{}, err
	}
	return workflowprofile.FinishedReply{Run: finished.Run, Message: message, WorkflowResult: finished.WorkflowResult}, nil
}
