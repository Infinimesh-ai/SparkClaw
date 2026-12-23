package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

func newJingSiGoalFixture(t *testing.T) *jingSiFixture {
	f := newJingSiFixtureWith(t, nil, nil, func(runtime agent.Runtime, st *store.MemoryStore) agent.Runtime {
		return runtime.WithGoals(goals.NewAgentBackend(st, func(_ context.Context, query string) (websearch.Result, error) {
			return websearch.Result{Query: query, RetrievedAt: "2026-12-22T07:00:00Z", Sources: []websearch.Source{{
				Title: "收盘综述", URL: "https://user:secret@example.com/a?b=1#part", RetrievedAt: "2026-12-22T07:00:00Z", Snippets: []string{"沪指收于 3200 点"},
			}}}, nil
		}))
	})
	f.capabilities = []string{"delta", "result_card", "goal_run"}
	f.authorization.ToolScope = append(f.authorization.ToolScope, "web.search")
	f.authorization.NetworkScope = []string{"internet"}
	return f
}

func jingSiGoalDoc(t *testing.T) goal.Doc {
	t.Helper()
	now := time.Now().UTC()
	g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: "someone", Category: goal.CategoryFinance, Request: "每天收盘后告诉我大盘"}, now)
	if err != nil {
		t.Fatal(err)
	}
	g.State, g.Revision, g.DeviceID, g.CurrentSessionID = goal.StateActive, 7, "phone_1", "session_of_jingsi"
	return goal.Doc{Goal: g, WatchItems: []goal.WatchItem{
		{ID: "gwi_index", GoalID: g.ID, Position: 1, Name: "大盘", Need: "今日 A 股大盘收盘", Source: goal.SourceExternal},
		{ID: "gwi_mail", GoalID: g.ID, Position: 2, Name: "账单", Need: "券商账单", Source: goal.SourceExternal, SourceSpec: &goal.SourceSpec{Channel: goal.ChannelMail, Keywords: []string{"账单"}}},
	}, Records: []goal.Record{{
		ID: "grec_old", GoalID: g.ID, Seq: 4, Trigger: goal.TriggerSchedule, Outcome: goal.OutcomeAwaiting, Headline: "昨日", StartedAt: now.Add(-24 * time.Hour), FinishedAt: now.Add(-24 * time.Hour),
	}}, Questions: []goal.Question{{
		ID: "gq_old", GoalID: g.ID, Kind: goal.QuestionAsk, Text: "昨天买了吗？", State: goal.QuestionOpen, RecordID: "grec_old", CreatedAt: now.Add(-24 * time.Hour),
	}}}
}

func (f *jingSiFixture) goalRound(doc goal.Doc, change func(*jingsiruntime.GoalRunInput)) {
	f.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		f.Fatal(err)
	}
	f.goalRun = &jingsiruntime.GoalRunInput{Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule, Document: raw}
	if change != nil {
		change(f.goalRun)
	}
}

func (f *jingSiFixture) goalChanges(status map[string]any) jingsiruntime.GoalRunOutput {
	f.Helper()
	raw, _ := json.Marshal(status["result"].(map[string]any)["goal_run"])
	var out jingsiruntime.GoalRunOutput
	if err := json.Unmarshal(raw, &out); err != nil || out.Fields == nil {
		f.Fatalf("goal_run = %s, %v", raw, err)
	}
	return out
}

func goalItem(changes jingsiruntime.GoalRunOutput, kind, id string) *jingsiruntime.GoalItemChange {
	for index, item := range changes.Items {
		if item.Kind == kind && (id == "" || item.ID == id) {
			return &changes.Items[index]
		}
	}
	return nil
}

func TestJingSiGoalRoundReturnsWhatItChanged(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(previous)
	f := newJingSiGoalFixture(t)
	doc := jingSiGoalDoc(t)
	f.memory = &jingsiruntime.MemoryContext{Summary: "用户偏好简短汇报", Confidence: 1, MemoryRefs: []jingsiruntime.OpaqueRef{{ID: "memory_1", Version: "v1"}}}
	f.goalRound(doc, func(in *jingsiruntime.GoalRunInput) {
		in.History = []jingsiruntime.GoalRound{{At: time.Now().UTC(), Summary: "上周沪指震荡"}}
		in.Mail = []jingsiruntime.GoalItemMail{{ItemID: "gwi_mail", Mails: []jingsiruntime.GoalMail{{
			RecordID: "mail_1", From: "券商", Subject: "十二月账单", ArrivedAt: time.Now().UTC(), Summary: "本月账单已出", Body: "应还 88 元",
		}}}}
	})
	f.submit("每日跟进", nil)
	status := f.wait("succeeded")
	changes := f.goalChanges(status)

	var record *jingsiruntime.GoalItemChange
	for index := range changes.Items {
		if changes.Items[index].Kind == "record" && changes.Items[index].From == nil {
			record = &changes.Items[index]
		}
	}
	if record == nil || !strings.Contains(string(record.To["body"]), "今日有新变化") || record.To["run_id"] != nil || record.To["session_id"] != nil {
		t.Fatalf("new record = %+v", record)
	}
	if _, ok := changes.Fields["status"]; !ok || string(changes.Fields["unread_record_id"].To) != `"`+record.ID+`"` {
		t.Fatalf("fields = %v", changes.Fields)
	}
	for _, name := range []string{"owner_id", "workspace", "device_id", "current_session_id", "revision", "updated_at"} {
		if _, found := changes.Fields[name]; found {
			t.Fatalf("the round changed %s", name)
		}
	}
	// The open ask of yesterday expired; only what changed is listed.
	missed := goalItem(changes, "record", "grec_old")
	if missed == nil || string(missed.From["outcome"]) != `"awaiting"` || string(missed.To["outcome"]) != `"missed"` || missed.To["headline"] != nil {
		t.Fatalf("expired record = %+v", missed)
	}
	if item := goalItem(changes, "watch_item", "gwi_index"); item == nil || string(item.To["value"]) != `"3,200"` || item.To["name"] != nil {
		t.Fatalf("watch item = %+v", item)
	}
	object := goalItem(changes, "object", "")
	if object == nil {
		t.Fatal("the round's file is missing")
	}
	var objectID, path string
	_ = json.Unmarshal(object.To["object_id"], &objectID)
	_ = json.Unmarshal(object.To["path"], &path)
	if objectID != linkWorkspaceObjectID("", path) {
		t.Fatalf("object = %+v", object)
	}
	if _, err := os.Stat(filepath.Join(ownerWorkspaceRoot(t.Context(), f.st, app.DefaultOwnerID, testConfig(f.root).Workspaces.DefaultRoot), path)); err != nil {
		t.Fatal(err)
	}
	var web, mail bool
	for _, evidence := range changes.Evidence {
		web = web || evidence.Source == "web" && evidence.Ref == "https://example.com/a?b=1" && evidence.Excerpt == "沪指收于 3200 点"
		mail = mail || evidence.Source == "mail" && evidence.Ref == "mail_1" && evidence.ItemIDs[0] == "gwi_mail"
	}
	if !web || !mail {
		t.Fatalf("evidence = %+v", changes.Evidence)
	}
	card := f.card()
	if card["goal_ref"] != doc.Goal.ID || len(card["sources"].([]any)) != len(changes.Evidence) {
		t.Fatalf("card = %v", card)
	}
	if docs, err := f.st.ListGoals(t.Context(), app.DefaultOwnerID); err != nil || len(docs) != 0 {
		t.Fatalf("SparkClaw stored %d goals, %v", len(docs), err)
	}
	for _, private := range []string{"大盘", "沪指", "账单", "3,200", "震荡", "简短汇报"} {
		if strings.Contains(logs.String(), private) {
			t.Fatalf("the log names %q:\n%s", private, logs.String())
		}
	}
}

func TestJingSiGoalSetupReturnsItsCard(t *testing.T) {
	f := newJingSiGoalFixture(t)
	doc := jingSiGoalDoc(t)
	doc.Goal.State, doc.WatchItems, doc.Records, doc.Questions = goal.StateSettingUp, nil, nil, nil
	f.goalRound(doc, func(in *jingsiruntime.GoalRunInput) {
		in.Operation, in.Trigger = goal.OperationCreate, goal.TriggerSetup
	})
	f.submit("每天收盘后告诉我大盘", nil)
	if changes := f.goalChanges(f.wait("succeeded")); !strings.Contains(string(changes.Card), "questions") {
		t.Fatalf("card = %s", changes.Card)
	}

	// The answers arrive in the next round, with the conversation so far.
	f.requestKey = "task_demo:second"
	f.submit("关注范围：大盘", &jingsiruntime.ContextPackage{RecentMessages: []jingsiruntime.ContextMessage{
		{Role: "user", Content: "每天收盘后告诉我大盘", At: time.Now().UTC()}, {Role: "assistant", Content: "先确认几件事", At: time.Now().UTC()},
	}})
	changes := f.goalChanges(f.wait("succeeded"))
	if len(changes.Card) == 0 || strings.Contains(string(changes.Card), "questions") || goalItem(changes, "watch_item", "") == nil {
		t.Fatalf("changes = %+v card = %s", changes, changes.Card)
	}
}

func TestJingSiGoalNotesNeedNoRun(t *testing.T) {
	f := newJingSiGoalFixture(t)
	f.goalRound(jingSiGoalDoc(t), func(in *jingsiruntime.GoalRunInput) {
		in.Operation, in.Trigger = goal.OperationNote, goal.TriggerDiscuss
	})
	f.submit("整理这段对话", &jingsiruntime.ContextPackage{RecentMessages: []jingsiruntime.ContextMessage{{Role: "user", Content: "记住我只看沪指", At: time.Now().UTC()}}})
	changes := f.goalChanges(f.wait("succeeded"))
	if note := goalItem(changes, "note", ""); note == nil || !strings.Contains(string(note.To["text"]), "只看沪指") {
		t.Fatalf("changes = %+v", changes)
	}
	if _, found, _ := f.st.GetRun(t.Context(), f.executionID); found {
		t.Fatal("note taking left a run")
	}
}

func TestJingSiGoalRoundWithoutASearchGrantSaysSo(t *testing.T) {
	f := newJingSiGoalFixture(t)
	f.authorization.NetworkScope = []string{}
	f.goalRound(jingSiGoalDoc(t), nil)
	f.submit("每日跟进", nil)
	if changes := f.goalChanges(f.wait("succeeded")); len(changes.Evidence) != 0 {
		t.Fatalf("evidence without a grant = %+v", changes.Evidence)
	}
}

func TestJingSiGoalRunNeedsItsCapabilityAndAGoodDocument(t *testing.T) {
	f := newJingSiGoalFixture(t)
	for name, change := range map[string]func(*jingsiruntime.GoalRunInput, *[]string){
		"capability": func(_ *jingsiruntime.GoalRunInput, capabilities *[]string) { *capabilities = []string{"delta"} },
		"operation":  func(in *jingsiruntime.GoalRunInput, _ *[]string) { in.Operation = "sell" },
		"answer":     func(in *jingsiruntime.GoalRunInput, _ *[]string) { in.Operation = goal.OperationAnswer },
		"document":   func(in *jingsiruntime.GoalRunInput, _ *[]string) { in.Document = json.RawMessage(`{"goal":{}}`) },
	} {
		capabilities := []string{"goal_run"}
		f.goalRound(jingSiGoalDoc(t), nil)
		change(f.goalRun, &capabilities)
		response := gatewayRuntimeCall(t, f.url+"/v1/executions:submit", jingsiruntime.SubmitRequest{
			Protocol: jingsiruntime.Protocol, Kind: "execution.submit.request", RequestID: "request_bad", Authorization: f.authorization,
			Payload: jingsiruntime.SubmitPayload{RequestKey: "bad", Goal: "每日跟进", Target: "sparkclaw", Capabilities: capabilities, GoalRun: f.goalRun,
				Budget: jingsiruntime.Budget{MaxRuntimeMS: 60000, MaxOutputBytes: 8192}},
		}, "bad")
		if response.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: submit = %d %s", name, response.StatusCode, response.Raw)
		}
	}
}

func TestJingSiGoalHandoff(t *testing.T) {
	f := newJingSiGoalFixture(t)
	doc := jingSiGoalDoc(t)
	doc.Goal.OwnerID, doc.Goal.CurrentSessionID, doc.Goal.Workspace = app.DefaultOwnerID, "", t.TempDir()
	change := goal.Change{Create: true, Goal: doc.Goal, PutWatchItems: doc.WatchItems, PutObjects: []goal.Object{{ID: "gobj_1", Title: "表", Kind: "text/csv", Path: "goals/a/b.csv"}}}
	for index := range 30 {
		record := doc.Records[0]
		record.ID, record.Outcome = "grec_"+string(rune('a'+index)), goal.OutcomeChanged
		change.AppendRecords = append(change.AppendRecords, record)
	}
	if _, err := f.st.ApplyGoalChange(t.Context(), app.DefaultOwnerID, change); err != nil {
		t.Fatal(err)
	}
	dir := goals.ObjectsDir(doc.Goal.Workspace, doc.Goal.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	call := func(action string, payload map[string]any) gatewayRuntimeResponse {
		return gatewayRuntimeCall(t, f.url+"/v1/goals:"+action, map[string]any{
			"protocol": jingsiruntime.Protocol, "kind": "goals." + action + ".request", "request_id": "request_goals", "authorization": f.authorization, "payload": payload,
		}, "")
	}
	id := doc.Goal.ID
	if response := call("purge", map[string]any{"goal_id": id}); response.StatusCode != http.StatusConflict {
		t.Fatalf("purge before the move = %d", response.StatusCode)
	}
	for range 2 {
		response := call("move", map[string]any{"goal_id": id, "moved": true})
		if response.StatusCode != http.StatusOK {
			t.Fatalf("move = %d %s", response.StatusCode, response.Raw)
		}
		document := response.Payload["document"].(map[string]any)
		if len(document["records"].([]any)) != 30 || document["goal"].(map[string]any)["workspace"] != nil {
			t.Fatalf("document = %v", document)
		}
		if object := document["objects"].([]any)[0].(map[string]any); object["object_id"] != linkWorkspaceObjectID("", "goals/a/b.csv") {
			t.Fatalf("object = %v", object)
		}
	}
	stored, _, _ := f.st.GetGoal(t.Context(), app.DefaultOwnerID, id, 1)
	if !stored.Goal.Flags.Moved || stored.Goal.ReminderID != "" {
		t.Fatalf("goal = %+v", stored.Goal)
	}
	listed := call("list", map[string]any{}).Payload["goals"].([]any)
	if len(listed) != 1 || listed[0].(map[string]any)["moved"] != true {
		t.Fatalf("goals = %v", listed)
	}
	if response := call("move", map[string]any{"goal_id": id, "moved": false}); response.StatusCode != http.StatusOK {
		t.Fatalf("taking back = %d", response.StatusCode)
	}
	if stored, _, _ = f.st.GetGoal(t.Context(), app.DefaultOwnerID, id, 1); stored.Goal.Flags.Moved || stored.Goal.ReminderID == "" {
		t.Fatalf("taken back goal = %+v", stored.Goal)
	}
	call("move", map[string]any{"goal_id": id, "moved": true})
	if stored, _, _ = f.st.GetGoal(t.Context(), app.DefaultOwnerID, id, 1); stored.Goal.ReminderID != "" {
		t.Fatal("a moved goal kept its reminder")
	}
	for range 2 {
		if response := call("purge", map[string]any{"goal_id": id}); response.StatusCode != http.StatusOK {
			t.Fatalf("purge = %d %s", response.StatusCode, response.Raw)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("goal files remain: %v", err)
	}
	if response := call("move", map[string]any{"goal_id": id, "moved": true}); response.StatusCode != http.StatusNotFound {
		t.Fatalf("move after the purge = %d", response.StatusCode)
	}
}
