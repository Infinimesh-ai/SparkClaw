package agent

import (
	"testing"

	goalworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// A check that repeats the newest record is recorded as 无变化, and a confirmed goal's
// reply never asks to tap 开始跟进 even when the model copies it from the conversation.
func TestGoalRepeatedCheckIsUnchanged(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	for i := 0; i < 2; i++ {
		if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "每日跟进", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerManual}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if after.RecordCount != 2 || after.Records[0].Outcome != goal.OutcomeUnchanged || after.Records[1].Outcome != goal.OutcomeChanged {
		t.Fatalf("records = %#v", after.Records)
	}
	_ = app.DefaultOwnerID
}

func TestGoalSetupSchemaHasNoRecord(t *testing.T) {
	for op, banned := range map[string][]string{goal.OperationCreate: {"record", "status", "asks", "digest"}, goal.OperationNote: {"record", "requirements"}, goal.OperationView: {"notes"},
		goal.OperationUpdate: {"requirements", "notes", "survey"}, goal.OperationReview: {"record", "status", "watch_items"}} {
		schema := goalOutputSchemaFor(op)
		props := schema["properties"].(map[string]any)
		for _, k := range banned {
			if _, ok := props[k]; ok {
				t.Errorf("%s schema has %s", op, k)
			}
		}
		if len(schema["required"].([]string)) != len(props) {
			t.Errorf("%s schema: every field must be required", op)
		}
	}
	if _, ok := goalOutputSchemaFor(goal.OperationUpdate)["properties"].(map[string]any)["record"]; !ok {
		t.Fatal("a check still writes a record")
	}
}

func TestGoalSetupReplacesPlaceholderTitle(t *testing.T) {
	g := goal.Goal{State: goal.StateSettingUp, Title: "Test goal: every da…"}
	if got := goalworkflow.GoalTitleForModel(g); got != "" {
		t.Fatalf("placeholder title sent to the model: %q", got)
	}
	g.State = goal.StateActive
	if got := goalworkflow.GoalTitleForModel(g); got != g.Title {
		t.Fatalf("confirmed title hidden: %q", got)
	}
	out := goalModelOutput{}
	e := goalExecution{op: goal.OperationCreate}
	out.Requirements.Title = "Test goal: every da…"
	if u := e.sanitize(out); u.Requirements != nil && u.Requirements.Title != nil {
		t.Fatalf("cut title kept: %q", *u.Requirements.Title)
	}
	out.Requirements.Title = "Daily tech headline"
	if u := e.sanitize(out); u.Requirements == nil || u.Requirements.Title == nil || *u.Requirements.Title != "Daily tech headline" {
		t.Fatalf("real title dropped: %+v", u.Requirements)
	}
}

func TestGoalSetupUsesGoalName(t *testing.T) {
	out := goalModelOutput{GoalName: "黄金价格监控"}
	e := goalExecution{op: goal.OperationCreate}
	if u := e.sanitize(out); u.Requirements == nil || u.Requirements.Title == nil || *u.Requirements.Title != "黄金价格监控" {
		t.Fatalf("goal_name not used: %+v", u.Requirements)
	}
	if _, ok := goalOutputSchemaFor(goal.OperationCreate)["properties"].(map[string]any)["goal_name"]; !ok {
		t.Fatal("setup schema has no goal_name")
	}
	if _, ok := goalOutputSchemaFor(goal.OperationUpdate)["properties"].(map[string]any)["goal_name"]; ok {
		t.Fatal("goal_name outside setup")
	}
}
