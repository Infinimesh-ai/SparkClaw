package schedule

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

func definitions() []app.ToolDefinition {
	return []app.ToolDefinition{
		{
			Name:        "reminders.create",
			Description: "Create a scheduled owner request. At the due time it re-enters Agent routing and returns the result to the selected reminder endpoint. Default to the current external chat endpoint, otherwise web.",
			InputSchema: core.Schema("object", []string{"text", "due_time"}, map[string]any{
				"text":       core.StringSchema(),
				"due_time":   core.StringSchema(),
				"timezone":   core.StringSchema(),
				"channel":    core.StringSchema(),
				"recipient":  core.StringSchema(),
				"recurrence": core.StringSchema(),
				"dedupe_key": core.StringSchema(),
			}),
			OutputSchema: reminderOutputSchema(),
			Idempotent:   false,
			TimeoutMS:    1000,
			Sandbox:      "forbidden",
			Audit:        "always",
		},
		{
			Name:        "reminders.list",
			Description: "List local reminders by optional status and time range.",
			InputSchema: core.Schema("object", []string{}, map[string]any{
				"status":    core.StringSchema(),
				"from_time": core.StringSchema(),
				"to_time":   core.StringSchema(),
				"limit":     map[string]any{"type": "number"},
			}),
			OutputSchema: core.ObjectSchema([]string{"reminders", "count"}, map[string]any{
				"reminders": core.ArraySchema(core.ObjectValueSchema()),
				"count":     core.IntegerSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  1000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "reminders.update",
			Description: "Update a pending local reminder without sending it immediately.",
			InputSchema: core.Schema("object", []string{"reminder_id", "expected_updated_at"}, map[string]any{
				"reminder_id":         core.StringSchema(),
				"expected_updated_at": core.StringSchema(),
				"text":                core.StringSchema(),
				"due_time":            core.StringSchema(),
				"timezone":            core.StringSchema(),
				"channel":             core.StringSchema(),
				"recipient":           core.StringSchema(),
				"recurrence":          core.StringSchema(),
			}),
			OutputSchema: reminderOutputSchema(),
			Idempotent:   false,
			TimeoutMS:    1000,
			Sandbox:      "forbidden",
			Audit:        "always",
		},
		{
			Name:        "reminders.cancel",
			Description: "Cancel a pending local reminder.",
			InputSchema: core.Schema("object", []string{"reminder_id", "expected_updated_at"}, map[string]any{
				"reminder_id":         core.StringSchema(),
				"expected_updated_at": core.StringSchema(),
				"reason":              core.StringSchema(),
			}),
			OutputSchema: reminderOutputSchema(),
			Idempotent:   false,
			TimeoutMS:    1000,
			Sandbox:      "forbidden",
			Audit:        "always",
		},
	}
}

func reminderOutputSchema() map[string]any {
	return core.ObjectSchema([]string{"reminder_id", "text", "text_summary", "due_time", "timezone", "channel", "status", "updated_at"}, map[string]any{
		"reminder_id":      core.StringSchema(),
		"text":             core.StringSchema(),
		"text_summary":     core.StringSchema(),
		"due_time":         core.StringSchema(),
		"timezone":         core.StringSchema(),
		"channel":          core.StringSchema(),
		"recurrence":       core.StringSchema(),
		"recipient":        core.StringSchema(),
		"status":           core.StringSchema(),
		"created_at":       core.StringSchema(),
		"updated_at":       core.StringSchema(),
		"canceled_at":      core.StringSchema(),
		"last_delivery_id": core.StringSchema(),
		"last_error":       core.StringSchema(),
	})
}
