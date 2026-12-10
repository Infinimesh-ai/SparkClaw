package agent

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestMCDLogicResultSummariesNeverContainPickupEvidence(t *testing.T) {
	for _, name := range []string{"mcd.purchase.commit", "mcd.purchase.status", "mcd.selection.read"} {
		for _, status := range []app.ToolCallStatus{app.ToolCallStatusCompleted, app.ToolCallStatusFailed} {
			output := map[string]any{"pickup_code": "PRIVATE-PICKUP-9123", "order_no": "PRIVATE-ORDER-4567", "nested": map[string]any{"pickup_code": "PRIVATE-PICKUP-9123"}}
			call := app.ToolCall{Tool: name, Status: status, Result: output, ObservationSummary: "PRIVATE-PICKUP-9123"}
			text := adaptToolResult(toolResultAdapterInput{Call: call, Output: output})
			if strings.Contains(text, "PRIVATE-") || !strings.Contains(text, string(status)) {
				t.Fatalf("private receipt entered generic summary: %q", text)
			}
			if !reflect.DeepEqual(call.Result, output) {
				t.Fatal("summary redaction destroyed scoped receipt")
			}
		}
	}
}
