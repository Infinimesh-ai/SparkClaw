package goals

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

func TestOnlySetupClassifiesTheCategory(t *testing.T) {
	for op := range goalOutputKeep {
		_, ok := goalOutputSchemaFor(op)["properties"].(map[string]any)["category"]
		if ok != (op == goal.OperationCreate) {
			t.Errorf("%s schema has category = %v", op, ok)
		}
	}
	category := func(op, value string, auto bool) string {
		e := Execution{doc: goal.Doc{Goal: goal.Goal{Category: goal.CategoryOther, Flags: goal.Flags{CategoryAuto: auto}}}, op: op}
		u := e.sanitize(goalModelOutput{Category: value})
		if u.Requirements == nil || u.Requirements.Category == nil {
			return ""
		}
		return *u.Requirements.Category
	}
	if got := category(goal.OperationCreate, goal.CategoryHealth, true); got != goal.CategoryHealth {
		t.Fatalf("setup category = %q", got)
	}
	for _, got := range []string{category(goal.OperationCreate, goal.CategoryHealth, false), category(goal.OperationCreate, "stocks", true), category(goal.OperationDiscuss, goal.CategoryHealth, true)} {
		if got != "" {
			t.Fatalf("category written: %q", got)
		}
	}
}
