package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// toolResultPersistenceProjections project the result of a completed tool
// call before it is archived and persisted, in registration order. The
// composition files (domains*.go) register them.
var toolResultPersistenceProjections []func(ctx context.Context, store workflowprofile.StageStore, runID string, call app.ToolCall, output any) (any, error)

func (r Runtime) projectToolResultPersistence(ctx context.Context, runID string, call app.ToolCall, output any) (any, error) {
	for _, project := range toolResultPersistenceProjections {
		projected, err := project(ctx, r.Store(), runID, call, output)
		if err != nil {
			return nil, err
		}
		output = projected
	}
	return output, nil
}
