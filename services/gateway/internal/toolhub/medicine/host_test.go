package medicine

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// chatHost serves the Fast-lane chat the source decision needs; the embedded
// nil Host panics if any other method is called.
type chatHost struct {
	core.Host
	models modelrouter.Router
}

func (h chatHost) RecordedFastChat(ctx context.Context, _, _ string, op modelcapacity.Operation, system, user string, opts modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	return h.models.ChatWithProfileOptions(ctx, op, "fast", system, user, opts)
}
