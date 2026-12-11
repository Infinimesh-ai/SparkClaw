package mail

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// Definitions are the mail tool schemas, in registration order.
func Definitions() []app.ToolDefinition {
	return []app.ToolDefinition{sendDefinition(), readDefinition(), listDefinition()}
}

func providerEnum() []any {
	ids := app.EmailProviderIDs()
	values := make([]any, 0, len(ids))
	for _, id := range ids {
		values = append(values, id)
	}
	return values
}

func sendDefinition() app.ToolDefinition {
	return app.ToolDefinition{
		Name:        toolspec.EmailSend,
		Description: "Send exactly one approved plain-text email through the Runtime-selected browser provider and account.",
		InputSchema: core.StrictObjectSchema([]string{
			"provider", "account", "account_hint", "recipient", "body", "setting_version", "browser_credential_generation",
			"probe_revision", "send_script_revision", "validated_at", "invocation_id",
		}, map[string]any{
			"provider":                      map[string]any{"type": "string", "enum": providerEnum()},
			"account":                       map[string]any{"type": "string", "enum": []any{app.EmailAccountDefault}},
			"account_hint":                  map[string]any{"type": "string", "maxLength": 64},
			"recipient":                     map[string]any{"type": "string", "minLength": 3, "maxLength": 320},
			"subject":                       map[string]any{"type": "string", "maxLength": 998},
			"body":                          map[string]any{"type": "string", "minLength": 1, "maxLength": 204800},
			"setting_version":               core.StringSchema(),
			"browser_credential_generation": core.StringSchema(),
			"probe_revision":                core.StringSchema(),
			"send_script_revision":          core.StringSchema(),
			"validated_at":                  core.StringSchema(),
			"invocation_id":                 core.StringSchema(),
		}),
		OutputSchema: core.StrictObjectSchema([]string{"provider", "status", "recipient_digest", "browser_credential_generation", "script_revision"}, map[string]any{
			"provider":                      core.StringSchema(),
			"status":                        map[string]any{"type": "string", "enum": []any{"sent"}},
			"recipient_digest":              core.StringSchema(),
			"provider_message_id":           core.StringSchema(),
			"browser_credential_generation": core.IntegerSchema(),
			"script_revision":               core.IntegerSchema(),
		}),
		ArgumentsImmutable: true, Idempotent: false,
		TimeoutMS: 90000, Sandbox: "forbidden", Audit: "always",
	}
}

func readDefinition() app.ToolDefinition {
	captureSchema := core.StrictObjectSchema([]string{"manifest_path", "manifest_sha256", "mail_id", "mailbox_id", "capture_id", "attachments_count", "read_state"}, map[string]any{
		"manifest_path": core.StringSchema(), "manifest_sha256": core.StringSchema(), "mail_id": core.StringSchema(), "mailbox_id": core.StringSchema(), "capture_id": core.StringSchema(), "attachments_count": map[string]any{"type": "integer", "minimum": 0, "maximum": 20}, "read_state": map[string]any{"type": "string", "enum": []any{"read", "unread", "unknown"}},
	})
	captureSchema["type"] = []any{"object", "null"}
	definition := sendDefinition()
	definition.Name = toolspec.EmailRead
	definition.Description = "Capture exactly one email from the current synchronization interval through the Runtime-selected browser account. Return a source manifest receipt without mail text."
	definition.InputSchema = core.StrictObjectSchema([]string{"provider", "account", "account_hint", "setting_version", "browser_credential_generation", "probe_revision", "read_script_revision", "validated_at", "invocation_id"}, map[string]any{
		"provider": map[string]any{"type": "string", "enum": providerEnum()}, "account": map[string]any{"type": "string", "enum": []any{app.EmailAccountDefault}},
		"account_hint": map[string]any{"type": "string", "maxLength": 64}, "setting_version": core.StringSchema(), "browser_credential_generation": core.StringSchema(),
		"probe_revision": core.StringSchema(), "read_script_revision": core.StringSchema(), "validated_at": core.StringSchema(), "invocation_id": core.StringSchema(),
		"sent_match": core.StrictObjectSchema([]string{"folder", "subject", "recipient", "interval_start", "interval_end"}, map[string]any{
			"folder":         map[string]any{"type": "string", "enum": []any{"sent"}},
			"subject":        map[string]any{"type": "string", "minLength": 1, "maxLength": app.EmailSentMatchMaxSubjectBytes},
			"recipient":      map[string]any{"type": "string", "minLength": 1, "maxLength": 254},
			"interval_start": core.StringSchema(), "interval_end": core.StringSchema(),
		}),
	})
	definition.OutputSchema = core.StrictObjectSchema([]string{"provider", "status", "capture", "browser_credential_generation", "script_revision"}, map[string]any{
		"provider": core.StringSchema(), "status": map[string]any{"type": "string", "enum": []any{"empty", "collected", "partial"}}, "browser_credential_generation": core.IntegerSchema(), "script_revision": core.IntegerSchema(),
		"capture": captureSchema,
	})
	definition.ArgumentsImmutable = false
	definition.Idempotent = false
	return definition
}

func listDefinition() app.ToolDefinition {
	return app.ToolDefinition{
		Name:        toolspec.EmailList,
		Description: "List one page of synchronized mail headers (sender, subject, time), newest first. query filters by a sender address or name, a recipient, or a subject keyword; leave it empty for all mail. Runtime supplies cursor for later pages.",
		InputSchema: core.StrictObjectSchema([]string{}, map[string]any{
			"query":  map[string]any{"type": "string", "maxLength": maxQueryRunes},
			"cursor": core.StringSchema(),
		}),
		OutputSchema: core.StrictObjectSchema([]string{"messages", "count"}, map[string]any{
			"messages": map[string]any{"type": "array", "items": core.StrictObjectSchema([]string{"id", "mailbox_id", "direction", "from", "subject", "arrived_at"}, map[string]any{
				"id": core.StringSchema(), "mailbox_id": core.StringSchema(), "direction": core.StringSchema(), "from": core.StringSchema(), "subject": core.StringSchema(), "arrived_at": core.StringSchema(),
			})},
			"count":       core.IntegerSchema(),
			"next_cursor": core.StringSchema(),
			"query":       core.StringSchema(),
		}),
		Idempotent: true, TimeoutMS: 15000, Sandbox: "forbidden", Audit: "always",
	}
}
