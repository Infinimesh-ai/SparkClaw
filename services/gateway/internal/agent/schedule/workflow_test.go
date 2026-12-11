package schedule

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
)

func TestTypedScheduleCreateRejectsMutationFields(t *testing.T) {
	if _, err := ActionRoute(capability.MustDefaultCatalog(), workflowprofile.ScheduleAction{
		Operation: app.RouteOperationCreate, ScheduleID: "existing-schedule",
	}, "明天提醒我提交周报"); err == nil {
		t.Fatal("typed schedule create accepted an existing schedule target")
	}
}
