package toolhub

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// volatileToolDefinition reports a read whose result changes over time with
// the same arguments, so an identical repeat is not a duplicate: browser
// page state, task and order status polls, and cart contents. Evidence
// gathering never deduplicates these calls
// (docs/evidence-gathering-loop-design.md, 4.5).
func volatileToolDefinition(definition app.ToolDefinition) bool {
	if definition.Risk != app.RiskRead {
		return false
	}
	name := definition.Name
	if strings.HasPrefix(name, "browser.") || strings.HasPrefix(name, "mcd.") {
		return true
	}
	for _, descriptor := range definition.Capabilities {
		if descriptor.Name == app.ToolCapabilityLocalMindTaskStatus {
			return true
		}
	}
	return false
}
