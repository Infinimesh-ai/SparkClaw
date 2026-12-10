package documents

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Bind the persisted, governed user text, never a model-generated replacement.
func DocumentReadSummaryGoal(run app.AgentRun) string {
	if run.MessageContext == nil {
		return ""
	}
	parts := []string{}
	for _, part := range run.MessageContext.RequestContent.Parts {
		if part.Kind == app.MessagePartText && strings.TrimSpace(part.Text) != "" {
			parts = append(parts, part.Text)
		}
	}
	return strings.Join(parts, "\n")
}
