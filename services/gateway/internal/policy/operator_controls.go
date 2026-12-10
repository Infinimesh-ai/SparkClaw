package policy

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

// The owner switches read the controls the tool registry declares on each
// definition (app.ToolDefinition.OperatorControls), never the tool name.

func operatorAllows(def app.ToolDefinition, controls config.OperatorToolControls) bool {
	if controls.WebAccess != nil && !*controls.WebAccess && def.HasOperatorControl(app.OperatorControlWebAccess) {
		return false
	}
	if controls.WorkspaceFiles != nil && !*controls.WorkspaceFiles && def.HasOperatorControl(app.OperatorControlWorkspaceFiles) {
		return false
	}
	if controls.ShellCommands != nil && !*controls.ShellCommands && def.HasOperatorControl(app.OperatorControlShellCommands) {
		return false
	}
	return controls.ExternalActions != "block" || !def.HasOperatorControl(app.OperatorControlExternalActions)
}

func operatorNeedsApproval(def app.ToolDefinition, controls config.OperatorToolControls) bool {
	return controls.FileChanges == "ask" && def.HasOperatorControl(app.OperatorControlWorkspaceFiles) && def.Risk != app.RiskRead ||
		controls.ExternalActions == "ask" && def.HasOperatorControl(app.OperatorControlExternalActions)
}
