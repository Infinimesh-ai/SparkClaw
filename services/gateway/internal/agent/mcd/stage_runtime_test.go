package mcd

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// testStageRuntime is the StageRuntime of the order stage unit tests: a store
// and a model router. Any other capability is nil and panics when used.
type testStageRuntime struct {
	workflowprofile.StageRuntime
	store  workflowprofile.StageStore
	models modelrouter.Router
}

func (r testStageRuntime) Store() workflowprofile.StageStore { return r.store }

func (r testStageRuntime) ChatWithProfileOptions(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	return r.models.ChatWithProfileOptions(ctx, operation, profileName, system, user, options)
}
