package app

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The host WebChat's contract types in apps/webchat/src/api/types.ts are
// written by hand. This test reconciles the ones that mirror an app type: a
// field the WebChat reads must be a JSON field the Gateway sends.
var webChatContractTypes = map[string]any{
	"Session":              Session{},
	"Message":              Message{},
	"MessageMediaLocator":  MessageMediaLocator{},
	"RunFeedback":          RunFeedback{},
	"ToolCall":             ToolCall{},
	"Approval":             Approval{},
	"ApprovalPresentation": ApprovalPresentation{},
	"MemoryCandidate":      MemoryCandidate{},
	"Memory":               Memory{},
	"ResourceRef":          ResourceRef{},
	"WorkflowMessagePart":  MessagePart{},
	"WorkflowResult":       WorkflowResult{},
	"MessageAttachment":    MessageAttachment{},
	"OwnerProfile":         OwnerProfile{},
	"NotificationBinding":  NotificationBinding{},
	"PassiveNotification":  PassiveNotification{},
	"ConnectorStatus":      ConnectorStatus{},
	"MCPAccessTicket":      MCPAccessTicket{},
	"MCPBinding":           MCPBinding{},
	"EvalCase":             EvalCase{},
	"EvalRun":              EvalRun{},
	"ArtifactObject":       ArtifactObject{},
	"EpisodeSummary":       EpisodeSummary{},
	"MemoryExport":         MemoryExport{},
	"ModelCall":            ModelCall{},
	"AuditEvent":           AuditEvent{},
	"TraceMetadata":        TraceMetadata{},
}

func TestWebChatContractTypesReadOnlyGatewayFields(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "apps", "webchat", "src", "api", "types.ts"))
	if err != nil {
		t.Fatal(err)
	}
	declared := webChatTypeFields(string(raw))
	for name, value := range webChatContractTypes {
		fields, ok := declared[name]
		if !ok {
			t.Errorf("types.ts no longer declares %s; update webChatContractTypes", name)
			continue
		}
		sent := jsonFieldNames(reflect.TypeOf(value))
		var unknown []string
		for _, field := range fields {
			if !sent[field] {
				unknown = append(unknown, field)
			}
		}
		sort.Strings(unknown)
		if len(unknown) > 0 {
			t.Errorf("types.ts %s reads fields the Gateway's %T does not send: %s", name, value, strings.Join(unknown, ", "))
		}
	}
}

var (
	webChatTypeStart = regexp.MustCompile(`(?m)^export type (\w+) = \{$`)
	webChatField     = regexp.MustCompile(`^  ([a-z_][a-z0-9_]*)\??:`)
)

// webChatTypeFields returns the top-level field names of every
// `export type X = { ... };` object type.
func webChatTypeFields(source string) map[string][]string {
	out := map[string][]string{}
	for _, match := range webChatTypeStart.FindAllStringSubmatchIndex(source, -1) {
		name := source[match[2]:match[3]]
		rest := source[match[1]:]
		end := strings.Index(rest, "\n};")
		if end < 0 {
			continue
		}
		depth := 0
		fields := []string{}
		for _, line := range strings.Split(rest[:end], "\n") {
			if depth == 0 {
				if field := webChatField.FindStringSubmatch(line); field != nil {
					fields = append(fields, field[1])
				}
			}
			depth += strings.Count(line, "{") - strings.Count(line, "}")
		}
		out[name] = fields
	}
	return out
}

func jsonFieldNames(typ reflect.Type) map[string]bool {
	names := map[string]bool{}
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := field.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if field.Anonymous && name == "" {
			for embedded := range jsonFieldNames(field.Type) {
				names[embedded] = true
			}
			continue
		}
		if name == "-" || !field.IsExported() {
			continue
		}
		if name == "" {
			name = field.Name
		}
		names[name] = true
	}
	return names
}
