package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func TestRetryIncompleteOutputTriesOnceMore(t *testing.T) {
	calls := 0
	_, err := retryIncompleteOutput(t.Context(), func() (modelrouter.ChatResult, error) {
		calls++
		if calls == 1 {
			return modelrouter.ChatResult{}, &modelrouter.IncompleteOutputError{FinishReason: "length"}
		}
		return modelrouter.ChatResult{Content: "{}"}, nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("calls = %d err = %v", calls, err)
	}
	calls = 0
	_, err = retryIncompleteOutput(t.Context(), func() (modelrouter.ChatResult, error) {
		calls++
		return modelrouter.ChatResult{}, &modelrouter.IncompleteOutputError{FinishReason: "length"}
	})
	if calls != 2 || err == nil {
		t.Fatalf("two runaways: calls = %d err = %v", calls, err)
	}
	calls = 0
	_, _ = retryIncompleteOutput(t.Context(), func() (modelrouter.ChatResult, error) {
		calls++
		return modelrouter.ChatResult{}, errors.New("502")
	})
	if calls != 1 {
		t.Fatalf("other errors are not retried: calls = %d", calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls = 0
	_, _ = retryIncompleteOutput(ctx, func() (modelrouter.ChatResult, error) {
		calls++
		return modelrouter.ChatResult{}, &modelrouter.IncompleteOutputError{FinishReason: "length"}
	})
	if calls != 1 {
		t.Fatalf("no retry past the run's deadline: calls = %d", calls)
	}
}

func TestStripConfirmPrompt(t *testing.T) {
	cases := map[string]string{
		"Here is today's news.\n1. A\nTap 开始跟进 / Start to confirm this setup and receive daily updates at 08:00.": "Here is today's news.\n1. A",
		"Tap **开始跟进 / Start** to begin daily updates.":                                                            "",
		"今天的要点如下。\n请回复“开始跟进”以启动服务。":                                                                               "今天的要点如下。",
		"点击「开始跟进」即可。\n其余不变":                                                                                       "其余不变",
		"沪指涨 0.4%，开始跟进以来最大涨幅。":                                                                                    "沪指涨 0.4%，开始跟进以来最大涨幅。",
	}
	for in, want := range cases {
		if got := stripConfirmPrompt(in); got != want {
			t.Errorf("stripConfirmPrompt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameRecordText(t *testing.T) {
	if !sameRecordText("Anthropic delays training; OpenAI pushes GPT-6.2.", "anthropic delays training, OpenAI pushes GPT 6.2") {
		t.Fatal("same text with other punctuation")
	}
	if sameRecordText("沪指涨0.40%", "沪指涨0.41%") || sameRecordText("", "") {
		t.Fatal("different or empty text")
	}
}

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
	if got := goalTitleForModel(g); got != "" {
		t.Fatalf("placeholder title sent to the model: %q", got)
	}
	g.State = goal.StateActive
	if got := goalTitleForModel(g); got != g.Title {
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
