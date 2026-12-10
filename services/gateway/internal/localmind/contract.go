package localmind

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpintegration"
)

const taskProtocolVersion = "localmind.task.v1"

// taskToolContract is the LocalMind task tool contract the shared MCP
// manager validates before the profile registers its four local tools. All
// three remote tools are required; any other listed tool is disabled.
func taskToolContract() mcpintegration.Contract {
	expected := expectedTaskTools()
	contract := mcpintegration.Contract{}
	for _, name := range []string{delegateRemoteName, getTaskRemoteName, controlRemoteName} {
		tool := expected[name]
		contract.Tools = append(contract.Tools, mcpintegration.ToolContract{
			Name: name, InputSchema: tool.InputSchema, OutputSchema: taskOutputSchema(), Annotations: tool.Annotations,
		})
	}
	return contract
}

type expectedTaskTool struct {
	InputSchema map[string]any
	Annotations map[string]any
}

func expectedTaskTools() map[string]expectedTaskTool {
	stringField := func(min, max int) map[string]any {
		return map[string]any{"type": "string", "minLength": min, "maxLength": max}
	}
	return map[string]expectedTaskTool{
		delegateRemoteName: {
			InputSchema: contractObject([]string{"request", "idempotencyKey"}, map[string]any{
				"request": stringField(1, 12000),
				"documentIds": map[string]any{
					"type": "array", "items": stringField(1, 256), "maxItems": 20,
				},
				"idempotencyKey": stringField(1, 256),
			}),
			Annotations: contractAnnotations(false, false, false, false),
		},
		getTaskRemoteName: {
			InputSchema: contractObject([]string{"taskId"}, map[string]any{
				"taskId":            stringField(1, 512),
				"knownStateVersion": stringField(1, 128),
				"waitMs": map[string]any{
					"type": "integer", "minimum": 0, "maximum": 30000,
				},
			}),
			Annotations: contractAnnotations(true, false, true, false),
		},
		controlRemoteName: {
			InputSchema: contractObject([]string{"taskId", "action", "idempotencyKey"}, map[string]any{
				"taskId":         stringField(1, 512),
				"action":         map[string]any{"type": "string", "const": "cancel"},
				"idempotencyKey": stringField(1, 256),
				"reason":         stringField(1, 500),
			}),
			Annotations: contractAnnotations(false, true, true, false),
		},
	}
}

func contractObject(required []string, properties map[string]any) map[string]any {
	return map[string]any{
		"type": "object", "properties": properties, "required": required, "additionalProperties": false,
	}
}

func taskOutputSchema() map[string]any {
	return contractObject([]string{"result"}, map[string]any{"result": map[string]any{}})
}

func contractAnnotations(readOnly, destructive, idempotent, openWorld bool) map[string]any {
	return map[string]any{
		"readOnlyHint": readOnly, "destructiveHint": destructive,
		"idempotentHint": idempotent, "openWorldHint": openWorld,
	}
}

func taskContractRevision(endpointID string, initialized mcpclient.InitializeResult, tools []mcpclient.Tool) string {
	payload := struct {
		EndpointID      string
		ProtocolVersion string
		ServerInfo      mcpclient.ServerInfo
		Capabilities    map[string]any
		Tools           []mcpclient.Tool
	}{endpointID, initialized.ProtocolVersion, initialized.ServerInfo, initialized.Capabilities, tools}
	raw, err := json.Marshal(payload)
	if err != nil {
		panic(errors.New("LocalMind task contract is not JSON serializable"))
	}
	sum := sha256.Sum256(raw)
	return "lmt_" + hex.EncodeToString(sum[:12])
}
