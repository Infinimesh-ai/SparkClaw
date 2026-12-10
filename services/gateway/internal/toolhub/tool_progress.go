package toolhub

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// WithProgressReporter lets a long-running tool publish a short owner-facing
// note on its running call. The agent owns persistence and delivery.
func WithProgressReporter(ctx context.Context, report func(string)) context.Context {
	return core.WithProgressReporter(ctx, report)
}
