package toolhub

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func defaultDefinitions() []app.ToolDefinition {
	definitions := defaultDefinitionsBeforeDocumentFormats()
	definitions = append(definitions, mcdReadDefinition())
	definitions = append(definitions, mcdCartDefinitions()...)
	definitions = append(definitions, mcdPurchaseDefinitions()...)
	definitions = append(definitions, medicineToolDefinitions()...)
	definitions = append(definitions, documentToolDefinitions()...)
	definitions = append(definitions, defaultDefinitionsAfterDocumentFormats()...)
	return withSpecRisk(append(definitions, domainToolDefinitions()...))
}

func defaultDefinitionsBeforeDocumentFormats() []app.ToolDefinition {
	return []app.ToolDefinition{
		{
			Name:        toolspec.WorkspaceDataAccess,
			Description: "Confirm one frozen Runtime-owned workspace data access contract before protected discovery or reading.",
			InputSchema: schema("object", []string{"contract_revision", "locators", "access_class", "output_class", "request_digest", "invocation", "workflow", "return_route"}, map[string]any{
				"contract_revision": stringSchema(),
				"locators":          arraySchema(objectValueSchema()),
				"access_class": map[string]any{"type": "string", "enum": []any{
					string(app.PolicyAccessWorkspaceSourceRead), string(app.PolicyAccessWorkspaceDerivativeDisclosure),
				}},
				"output_class":   stringSchema(),
				"request_digest": stringSchema(),
				"invocation":     objectValueSchema(),
				"workflow":       objectValueSchema(),
				"return_route":   objectValueSchema(),
			}),
			OutputSchema: objectSchema([]string{"status", "request_digest"}, map[string]any{
				"status": stringSchema(), "request_digest": stringSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  1000, Sandbox: "forbidden", Audit: "always",
		},
		{
			Name:        "observation.read",
			Description: "Read one bounded byte window from a persisted artifact owned by the current session.",
			InputSchema: schema("object", []string{"artifact_uri"}, map[string]any{
				"artifact_uri": stringSchema(),
				"offset":       map[string]any{"type": "integer", "minimum": float64(0)},
				// The upper bound follows the model share and is applied at run time.
				"max_bytes": map[string]any{"type": "integer", "minimum": float64(1)},
			}),
			OutputSchema: objectSchema([]string{"artifact_uri", "offset", "max_bytes", "bytes", "total_bytes", "content", "truncated", "next_offset", "untrusted"}, map[string]any{
				"artifact_uri": stringSchema(),
				"offset":       integerSchema(),
				"max_bytes":    integerSchema(),
				"bytes":        integerSchema(),
				"total_bytes":  integerSchema(),
				"content":      stringSchema(),
				"truncated":    booleanSchema(),
				"next_offset":  integerSchema(),
				"untrusted":    booleanSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  5000, Sandbox: "forbidden", Audit: "always",
		},
		{
			Name:        "files.search",
			Description: "Search base file names inside an allowed workspace and return bounded workspace-relative candidates.",
			InputSchema: schema("object", []string{"query"}, map[string]any{
				"query":       map[string]any{"type": "string"},
				"root":        map[string]any{"type": "string"},
				"max_results": map[string]any{"type": "number"},
			}),
			OutputSchema: objectSchema([]string{"query", "results", "count", "complete", "truncated"}, map[string]any{
				"query":     stringSchema(),
				"results":   arraySchema(objectValueSchema()),
				"count":     integerSchema(),
				"complete":  booleanSchema(),
				"truncated": booleanSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  5000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "images.inspect",
			Description: "Inspect an uploaded workspace image with Fast visual semantics and, when OCR is enabled, extract verbatim in-image text as Markdown with explicit text/no-text classification. Text-bearing results retain OCR evidence, text-free results use visual understanding, and mixed images combine both.",
			InputSchema: schema("object", []string{"path"}, map[string]any{
				"path":         stringSchema(),
				"question":     stringSchema(),
				"content_type": stringSchema(),
			}),
			OutputSchema: objectSchema([]string{"status", "path", "content_type", "bytes", "summary", "untrusted"}, map[string]any{
				"status":             stringSchema(),
				"path":               stringSchema(),
				"content_type":       stringSchema(),
				"bytes":              integerSchema(),
				"width":              integerSchema(),
				"height":             integerSchema(),
				"model_content_type": stringSchema(),
				"model_bytes":        integerSchema(),
				"model_width":        integerSchema(),
				"model_height":       integerSchema(),
				"resized":            booleanSchema(),
				"resize_note":        stringSchema(),
				"fallback_policy":    stringSchema(),
				"question":           stringSchema(),
				"summary":            stringSchema(),
				"model":              stringSchema(),
				"profile":            stringSchema(),
				"lane":               stringSchema(),
				"mock":               booleanSchema(),
				"text_detected":      booleanSchema(),
				"ocr_status":         stringSchema(),
				"ocr_markdown":       stringSchema(),
				"ocr_model":          stringSchema(),
				"ocr_inference_ms":   integerSchema(),
				"ocr_warning":        stringSchema(),
				"untrusted":          booleanSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  120000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "files.write_draft",
			Description: "Write a draft file inside the configured workspace draft folder.",
			InputSchema: schema("object", []string{"content"}, map[string]any{
				"path":    map[string]any{"type": "string"},
				"content": map[string]any{"type": "string"},
			}),
			OutputSchema: objectSchema([]string{"path", "bytes", "status"}, map[string]any{
				"path":   stringSchema(),
				"bytes":  integerSchema(),
				"status": stringSchema(),
			}),
			Idempotent: false,
			TimeoutMS:  3000,
			Sandbox:    "optional",
			Audit:      "always",
		},
		{
			Name:        "file.delete",
			Description: "Move a single workspace file into SparkClaw trash after explicit owner approval.",
			InputSchema: schema("object", []string{"path"}, map[string]any{
				"path":   map[string]any{"type": "string"},
				"reason": map[string]any{"type": "string"},
			}),
			OutputSchema: objectSchema([]string{"status", "path", "trash_path", "manifest_path", "deleted_at"}, map[string]any{
				"status":        stringSchema(),
				"path":          stringSchema(),
				"trash_path":    stringSchema(),
				"manifest_path": stringSchema(),
				"bytes":         integerSchema(),
				"deleted_at":    stringSchema(),
			}),
			Idempotent: false,
			TimeoutMS:  3000,
			Sandbox:    "required",
			Audit:      "always",
		},
	}
}

func defaultDefinitionsAfterDocumentFormats() []app.ToolDefinition {
	return []app.ToolDefinition{
		emailSendDefinition(),
		emailReadDefinition(),
		emailListDefinition(),
		aiChatDefinition(),
		{
			Name:        "memory.search",
			Description: "Search accepted private memories.",
			InputSchema: schema("object", []string{"query"}, map[string]any{
				"query": map[string]any{"type": "string"},
			}),
			OutputSchema: objectSchema([]string{"query", "results", "count"}, map[string]any{
				"query":   stringSchema(),
				"results": arraySchema(objectValueSchema()),
				"count":   integerSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  1000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "memory.write_candidate",
			Description: "Propose a memory candidate for owner review.",
			InputSchema: schema("object", []string{"content"}, map[string]any{
				"content":     map[string]any{"type": "string"},
				"kind":        map[string]any{"type": "string"},
				"sensitivity": map[string]any{"type": "string"},
				"reason":      map[string]any{"type": "string"},
			}),
			OutputSchema: objectSchema([]string{"id", "kind", "content", "sensitivity", "status", "reason", "created_at"}, map[string]any{
				"id":          stringSchema(),
				"session_id":  stringSchema(),
				"run_id":      stringSchema(),
				"kind":        stringSchema(),
				"content":     stringSchema(),
				"sensitivity": stringSchema(),
				"status":      stringSchema(),
				"reason":      stringSchema(),
				"created_at":  stringSchema(),
				"resolved_at": stringSchema(),
			}),
			Idempotent: false,
			TimeoutMS:  1000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "memory.propose",
			Description: "Compatibility alias for proposing a memory candidate for owner review.",
			InputSchema: schema("object", []string{"content"}, map[string]any{
				"content":     map[string]any{"type": "string"},
				"kind":        map[string]any{"type": "string"},
				"sensitivity": map[string]any{"type": "string"},
				"reason":      map[string]any{"type": "string"},
			}),
			OutputSchema: objectSchema([]string{"id", "kind", "content", "sensitivity", "status", "reason", "created_at"}, map[string]any{
				"id":          stringSchema(),
				"session_id":  stringSchema(),
				"run_id":      stringSchema(),
				"kind":        stringSchema(),
				"content":     stringSchema(),
				"sensitivity": stringSchema(),
				"status":      stringSchema(),
				"reason":      stringSchema(),
				"created_at":  stringSchema(),
				"resolved_at": stringSchema(),
			}),
			Idempotent: false,
			TimeoutMS:  1000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "memory.write_sensitive",
			Description: "Write sensitive private memory only after explicit owner approval.",
			InputSchema: schema("object", []string{"content"}, map[string]any{
				"content": map[string]any{"type": "string"},
				"kind":    map[string]any{"type": "string"},
				"reason":  map[string]any{"type": "string"},
			}),
			OutputSchema: objectSchema([]string{"id", "kind", "content", "source_run_id", "created_at", "sensitivity"}, map[string]any{
				"id":            stringSchema(),
				"kind":          stringSchema(),
				"content":       stringSchema(),
				"source_run_id": stringSchema(),
				"created_at":    stringSchema(),
				"sensitivity":   stringSchema(),
			}),
			Idempotent: false,
			TimeoutMS:  1000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "web.search",
			Description: "Search the public web as the discovery step for browser-backed research and return untrusted source evidence.",
			InputSchema: schema("object", []string{"query"}, map[string]any{
				"query":       map[string]any{"type": "string"},
				"max_results": map[string]any{"type": "number"},
				"freshness":   map[string]any{"type": "string"},
			}),
			OutputSchema: objectSchema([]string{"schema_version", "request_id", "status", "query", "provider", "retrieved_at", "aggregate", "sources", "usage", "untrusted"}, map[string]any{
				"schema_version": integerSchema(),
				"request_id":     stringSchema(),
				"status":         stringSchema(),
				"query":          stringSchema(),
				"provider":       stringSchema(),
				"retrieved_at":   stringSchema(),
				"took_ms":        integerSchema(),
				"aggregate":      objectValueSchema(),
				"sources":        arraySchema(objectValueSchema()),
				"usage":          objectValueSchema(),
				"untrusted":      booleanSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  30000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "shell.exec_sandboxed",
			Description: "Request sandboxed shell execution. MVP queues this for approval and does not execute automatically.",
			InputSchema: schema("object", []string{"command"}, map[string]any{
				"command":    map[string]any{"type": "string"},
				"timeout_ms": map[string]any{"type": "number"},
			}),
			OutputSchema: objectSchema([]string{"status", "backend", "network", "stdout", "stderr"}, map[string]any{
				"status":  stringSchema(),
				"backend": stringSchema(),
				"network": stringSchema(),
				"stdout":  stringSchema(),
				"stderr":  stringSchema(),
			}),
			Idempotent: false,
			TimeoutMS:  10000,
			Sandbox:    "required",
			Audit:      "always",
		},
		{
			Name:        "notify.ask_approval",
			Description: "Create an approval request for a pending action.",
			InputSchema: schema("object", []string{"summary"}, map[string]any{
				"summary":       map[string]any{"type": "string"},
				"reason":        map[string]any{"type": "string"},
				"input_context": objectValueSchema(),
			}),
			OutputSchema: objectSchema([]string{"status", "approval_id", "tool_call"}, map[string]any{
				"status":      stringSchema(),
				"approval_id": stringSchema(),
				"tool_call":   stringSchema(),
			}),
			Idempotent: false,
			TimeoutMS:  1000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "reminders.create",
			Description: "Create a scheduled owner request. At the due time it re-enters Agent routing and returns the result to the selected reminder endpoint. Default to the current external chat endpoint, otherwise web.",
			InputSchema: schema("object", []string{"text", "due_time"}, map[string]any{
				"text":       stringSchema(),
				"due_time":   stringSchema(),
				"timezone":   stringSchema(),
				"channel":    stringSchema(),
				"recipient":  stringSchema(),
				"recurrence": stringSchema(),
				"dedupe_key": stringSchema(),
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
			InputSchema: schema("object", []string{}, map[string]any{
				"status":    stringSchema(),
				"from_time": stringSchema(),
				"to_time":   stringSchema(),
				"limit":     map[string]any{"type": "number"},
			}),
			OutputSchema: objectSchema([]string{"reminders", "count"}, map[string]any{
				"reminders": arraySchema(objectValueSchema()),
				"count":     integerSchema(),
			}),
			Idempotent: true,
			TimeoutMS:  1000,
			Sandbox:    "forbidden",
			Audit:      "always",
		},
		{
			Name:        "reminders.update",
			Description: "Update a pending local reminder without sending it immediately.",
			InputSchema: schema("object", []string{"reminder_id", "expected_updated_at"}, map[string]any{
				"reminder_id":         stringSchema(),
				"expected_updated_at": stringSchema(),
				"text":                stringSchema(),
				"due_time":            stringSchema(),
				"timezone":            stringSchema(),
				"channel":             stringSchema(),
				"recipient":           stringSchema(),
				"recurrence":          stringSchema(),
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
			InputSchema: schema("object", []string{"reminder_id", "expected_updated_at"}, map[string]any{
				"reminder_id":         stringSchema(),
				"expected_updated_at": stringSchema(),
				"reason":              stringSchema(),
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
	return objectSchema([]string{"reminder_id", "text", "text_summary", "due_time", "timezone", "channel", "status", "updated_at"}, map[string]any{
		"reminder_id":      stringSchema(),
		"text":             stringSchema(),
		"text_summary":     stringSchema(),
		"due_time":         stringSchema(),
		"timezone":         stringSchema(),
		"channel":          stringSchema(),
		"recurrence":       stringSchema(),
		"recipient":        stringSchema(),
		"status":           stringSchema(),
		"created_at":       stringSchema(),
		"updated_at":       stringSchema(),
		"canceled_at":      stringSchema(),
		"last_delivery_id": stringSchema(),
		"last_error":       stringSchema(),
	})
}
