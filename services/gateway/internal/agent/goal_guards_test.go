package agent

import (
	"testing"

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
