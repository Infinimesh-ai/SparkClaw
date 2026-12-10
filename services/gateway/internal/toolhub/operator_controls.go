package toolhub

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// dynamicOperatorControls derives the switches for MCP tools from the
// effects their contract classification declares.
func dynamicOperatorControls(definition app.ToolDefinition) []app.OperatorControl {
	controls := []app.OperatorControl{}
	add := func(control app.OperatorControl) {
		if !definition.HasOperatorControl(control) {
			for _, existing := range controls {
				if existing == control {
					return
				}
			}
			controls = append(controls, control)
		}
	}
	for _, effect := range definition.Directory.Effects {
		switch effect {
		case app.ToolEffectWorkspaceRead, app.ToolEffectWorkspaceWrite:
			add(app.OperatorControlWorkspaceFiles)
		case app.ToolEffectExternalRead:
			add(app.OperatorControlWebAccess)
		case app.ToolEffectExternalInteract:
			add(app.OperatorControlWebAccess)
			add(app.OperatorControlExternalActions)
		}
	}
	return append(definition.OperatorControls, controls...)
}
