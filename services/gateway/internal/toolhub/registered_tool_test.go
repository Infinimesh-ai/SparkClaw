package toolhub

import "context"

// runRegisteredTool runs a tool's registered executor on h directly, without
// Execute's validation and policy, the way the tests called the handler
// methods before the domain moved to its own package.
func (h *ToolHub) runRegisteredTool(ctx context.Context, name string, args map[string]any, sessionID, runID string) (Result, error) {
	return toolRegistry[name].run(h, ctx, name, args, sessionID, runID)
}
