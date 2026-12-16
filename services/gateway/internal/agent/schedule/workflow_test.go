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

// An edit or cancellation needs no model step once the request settles every
// argument; an edit described in words keeps the step that works out the new
// values.
func TestScheduleDirectStagesNeedNoModelStep(t *testing.T) {
	state := func(operation app.RouteOperation, stage string, facts map[string]string) *app.WorkflowState {
		return &app.WorkflowState{
			Route:         app.RouteDecision{Slots: app.RouteSlots{Operation: operation}, Facts: facts},
			ActiveNodeIDs: []app.WorkflowNodeID{scheduleNodeID},
			Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{scheduleNodeID: {Stage: stage, OutcomeRefs: []app.ResourceRef{
				{Kind: "schedule", Ref: "rem_1", Attributes: map[string]string{"updated_at": "2026-12-15T09:00:00Z"}},
			}}},
		}
	}
	profile := ManageProfile{}
	if !profile.DirectStage(state(app.RouteOperationEdit, "discover_target", nil)) {
		t.Fatal("finding the schedule target ran a model step")
	}
	cancel := state(app.RouteOperationDelete, "mutate_schedule", nil)
	if !profile.DirectStage(cancel) {
		t.Fatal("a cancellation ran a model step")
	}
	if args := profile.DirectStageArguments(cancel); args["reminder_id"] != "rem_1" || args["expected_updated_at"] != "2026-12-15T09:00:00Z" || len(args) != 2 {
		t.Fatalf("cancellation arguments = %#v", args)
	}
	typed := state(app.RouteOperationEdit, "mutate_schedule", map[string]string{"schedule_due_time": "2026-12-16T15:00"})
	if !profile.DirectStage(typed) || profile.DirectStageArguments(typed)["due_time"] != "2026-12-16T15:00" {
		t.Fatalf("a typed edit did not run directly: %#v", profile.DirectStageArguments(typed))
	}
	if profile.DirectStage(state(app.RouteOperationEdit, "mutate_schedule", nil)) {
		t.Fatal("an edit described in words lost the model step that works out the new values")
	}
	if profile.DirectStage(state(app.RouteOperationRead, string(app.RouteOperationRead), nil)) {
		t.Fatal("a schedule read lost the model step that picks its time range")
	}
}
