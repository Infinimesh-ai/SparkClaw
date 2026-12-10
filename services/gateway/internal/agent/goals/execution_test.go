package goals

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
)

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
	if got := GoalTitleForModel(g); got != "" {
		t.Fatalf("placeholder title sent to the model: %q", got)
	}
	g.State = goal.StateActive
	if got := GoalTitleForModel(g); got != g.Title {
		t.Fatalf("confirmed title hidden: %q", got)
	}
	out := goalModelOutput{}
	e := Execution{op: goal.OperationCreate}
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
	e := Execution{op: goal.OperationCreate}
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

// The default boundary is the server's own wording; a model's version of
// it (owner → 房主) is replaced.
func TestGoalDefaultBoundaryWording(t *testing.T) {
	for _, b := range append(goal.DefaultBoundaries(true), *goal.MigrationFallback(goal.Doc{Goal: goal.Goal{Language: "zh"}}).Requirements.Boundaries...) {
		if strings.Contains(b, "房主") || b != "只整理信息，从不替你交易、购买、发送或预订" {
			t.Fatalf("default boundary = %q", b)
		}
	}
	e := Execution{doc: goal.Doc{Goal: goal.Goal{Language: "zh"}}, op: goal.OperationCreate}
	var out goalModelOutput
	out.Requirements.ChangeBoundaries = true
	out.Requirements.Boundaries = []string{"静思仅整理信息，从不交易、购买、发送或为房主预订任何内容", "周末不要提醒", "never trade for the owner"}
	u := e.sanitize(out)
	got := strings.Join(*u.Requirements.Boundaries, "|")
	if got != "只整理信息，从不替你交易、购买、发送或预订|周末不要提醒" {
		t.Fatalf("boundaries = %q", got)
	}
}

func TestIsInfoQuotaError(t *testing.T) {
	if !IsInfoQuotaError(&infinimeshinfo.APIError{StatusCode: 402}) || !IsInfoQuotaError(&infinimeshinfo.APIError{StatusCode: 429, Code: "INSUFFICIENT_CREDITS"}) {
		t.Fatal("quota not recognised")
	}
	if IsInfoQuotaError(&infinimeshinfo.APIError{StatusCode: 500, Code: "INTERNAL"}) || IsInfoQuotaError(errors.New("timeout")) || IsInfoQuotaError(nil) {
		t.Fatal("non-quota error recognised as quota")
	}
}

func TestSanitizeGoalUpdatePerOperation(t *testing.T) {
	doc := goal.Doc{Goal: goal.Goal{ID: "g", State: goal.StateActive}, WatchItems: []goal.WatchItem{
		{ID: "ext", Name: "大盘", Need: "收盘", Source: goal.SourceExternal}, {ID: "usr", Name: "体重", Need: "体重", Source: goal.SourceUser}}}
	var out goalModelOutput
	out.Status.Headline = "h"
	out.Record = goal.RecordDraft{Outcome: goal.OutcomeChanged, Headline: "r"}
	out.Requirements.Title = "新名字"
	out.WatchItems = []goalWatchOut{{ID: "ext", Op: goal.WatchUpsert, Name: "改名", Value: "3,200"}, {Op: goal.WatchUpsert, Name: "新项", Need: "新", Source: goal.SourceExternal}}
	out.Asks = []goal.AskDraft{{ItemID: "usr", Text: "体重多少？"}, {ItemID: "ext", Text: "不该问"}}
	out.Notes.Add = []goal.NoteDraft{{Text: "n", Kind: "bogus"}}
	sanitize := func(op string) goal.Update {
		e := Execution{doc: doc, op: op}
		return e.sanitize(out)
	}
	for _, op := range []string{goal.OperationView, goal.OperationNote, goal.OperationCreate} {
		u := sanitize(op)
		if u.Status != nil || u.Record != nil {
			t.Fatalf("%s kept status or record: %#v", op, u)
		}
		if err := goal.ValidateUpdate(op, u); err != nil {
			t.Fatalf("%s sanitized update invalid: %v", op, err)
		}
	}
	if u := sanitize(goal.OperationNote); len(u.Notes.Add) != 1 || u.Notes.Add[0].Kind != goal.NoteFact {
		t.Fatalf("note kind = %#v", u.Notes.Add)
	}
	u := sanitize(goal.OperationDiscuss)
	if u.Status != nil || u.Record == nil || u.Record.Outcome != goal.OutcomeAdjusted || goal.ValidateUpdate(goal.OperationDiscuss, u) != nil {
		t.Fatalf("discuss = %#v", u)
	}
	u = sanitize(goal.OperationUpdate)
	if u.Status == nil || u.Requirements != nil || goal.ValidateUpdate(goal.OperationUpdate, u) != nil {
		t.Fatalf("update = %#v", u)
	}
	// A check writes values only, of known items, and asks only user items.
	if len(u.WatchItems) != 1 || u.WatchItems[0].ID != "ext" || u.WatchItems[0].Name != "" || *u.WatchItems[0].Value != "3,200" || len(u.Asks) != 1 || u.Asks[0].ItemID != "usr" {
		t.Fatalf("update parts = %#v %#v", u.WatchItems, u.Asks)
	}
}

// A Chinese goal's migration never keeps English boundaries: neither prompt
// carries a literal English boundary the model can copy (work2, 2026-12-03).
// TestGoalMigrationKeepsGoalLanguage in agent runs the migration itself.
func TestGoalPromptsCarryNoLiteralEnglishBoundary(t *testing.T) {
	for _, system := range []string{goalMigrateSystem, goalWorkflowSystem} {
		if strings.Contains(system, "never trade, buy, send or book for the owner") {
			t.Fatal("a prompt still carries a literal English boundary the model can copy")
		}
	}
}

// The survey question schema has no default: the server fills the cadence
// default. TestGoalSurveyCadenceDefaultIsServers in agent checks the card.
func TestGoalSurveyQuestionSchemaHasNoDefault(t *testing.T) {
	raw, _ := json.Marshal(goalOutputSchemaFor(goal.OperationCreate))
	var schema struct {
		Properties struct {
			Survey struct {
				Properties struct {
					Questions struct {
						Items struct {
							Properties map[string]any `json:"properties"`
							Required   []string       `json:"required"`
						} `json:"items"`
					} `json:"questions"`
				} `json:"properties"`
			} `json:"survey"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	items := schema.Properties.Survey.Properties.Questions.Items
	if len(items.Properties) == 0 || items.Properties["default"] != nil || containsString(items.Required, "default") {
		t.Fatalf("survey question schema = %+v", items)
	}
}
