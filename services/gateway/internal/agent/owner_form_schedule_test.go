package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

type reminderSeed struct{ text, due string }

// runScheduleRequest runs a spoken schedule change from source over the
// seeded reminders and returns their IDs by text.
func runScheduleRequest(t *testing.T, source app.MessageSourceContext, operation app.RouteOperation, request string, seeds ...reminderSeed) (Runtime, *store.MemoryStore, app.AgentRun, []app.Approval, map[string]string) {
	t.Helper()
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	t.Cleanup(closeRuntime)
	ids := map[string]string{}
	for _, seed := range seeds {
		created, err := runtime.tools.Execute(t.Context(), "reminders.create", map[string]any{
			"text": seed.text, "due_time": seed.due, "timezone": "Asia/Shanghai",
		}, session.ID, "run_seed")
		if err != nil {
			t.Fatal(err)
		}
		ids[seed.text] = created.Output.(map[string]any)["reminder_id"].(string)
	}
	started := time.Now().UTC()
	user := storetest.MustAddMessage(t, st, app.Message{SessionID: session.ID, Role: "user", Content: request, CreatedAt: started})
	route := app.RouteDecision{
		SchemaVersion: 1, Status: app.RouteMatched, CatalogRevision: runtime.capabilities.Revision(),
		CapabilityPath: []app.CapabilityID{"schedule", app.CapabilityScheduleManage}, Slots: app.RouteSlots{Operation: operation, Query: request},
	}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "executing", StartedAt: started, MessageContext: &app.MessageRunContext{
		OwnerID: session.OwnerID, Authorization: app.MessageAuthorization{PrincipalID: session.OwnerID}, Source: source, Route: route,
		IntentDecision: &app.IntentDecision{SchemaVersion: app.IntentDecisionSchemaVersion, Verdict: "clear"},
	}}
	dispatch, err := runtime.dispatchMatchedWorkflow(t.Context(), run, route, app.ReturnRoute{Mode: app.ReturnToSource}, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	result := runtime.runWorkflow(t.Context(), session.ID, dispatch.Run, request, dispatch.Profile, dispatch.Context, dispatch.Tools)
	stored, _ := testGetRun(st, run.ID)
	if len(result.Approvals) > 0 {
		stored.State = "approval_pending"
		testSaveRun(st, stored)
	}
	return runtime, st, stored, result.Approvals, ids
}

func answerOwnerForm(t *testing.T, r Runtime, st *store.MemoryStore, run app.AgentRun, pending app.Approval, values app.ApprovalInputValues) Result {
	t.Helper()
	var approved app.Approval
	var err error
	if pending.InputForm != nil {
		approved, err = st.ResolveApprovalWithInputs(t.Context(), pending.ID, app.ApprovalStatusApproved, "", app.ApprovalInputSubmission{Digest: pending.InputFormDigest, SchemaVersion: 1, Inputs: values})
	} else {
		approved, err = st.ResolveApproval(t.Context(), pending.ID, app.ApprovalStatusApproved, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.ExecuteApprovedToolCall(t.Context(), approved); err != nil {
		t.Fatal(err)
	}
	result, resumed, err := r.ResumeRunAfterApproval(t.Context(), run.SessionID, run.ID)
	if err != nil || !resumed {
		t.Fatalf("resumed=%v err=%v", resumed, err)
	}
	return result
}

var sparkXSource = app.MessageSourceContext{Kind: app.MessageSourceWeb}

func TestAmbiguousScheduleCancelAsksWhichThenStillNeedsApproval(t *testing.T) {
	r, st, run, approvals, ids := runScheduleRequest(t, sparkXSource, app.RouteOperationDelete, "取消开会的提醒",
		reminderSeed{"开会带合同", "2099-08-01T09:00:00+08:00"}, reminderSeed{"开会带电脑", "2099-08-02T14:30:00+08:00"}, reminderSeed{"交周报", "2099-08-03T09:00:00+08:00"})
	if len(approvals) != 1 || approvals[0].InputForm == nil {
		t.Fatalf("no choice form: %+v", approvals)
	}
	options := approvals[0].InputForm.Entries[0].Fields[0].Options
	labels := []string{}
	for _, option := range options {
		labels = append(labels, option.Label)
	}
	if !strings.Contains(strings.Join(labels, "\n"), "开会带电脑 · 2099-08-02 14:30") {
		t.Fatalf("labels do not tell the reminders apart: %v", labels)
	}
	result := answerOwnerForm(t, r, st, run, approvals[0], app.ApprovalInputValues{"schedule": {"target": ids["开会带电脑"]}})
	if len(result.Approvals) != 1 || result.Approvals[0].Tool != "reminders.cancel" || result.Approvals[0].Arguments["reminder_id"] != ids["开会带电脑"] {
		t.Fatalf("the chosen cancel skipped its approval: %+v", result.Approvals)
	}
	if result.Run.Summary != "这项操作需要你确认后才会执行。" || result.Message.Content != result.Run.Summary {
		t.Fatalf("unexpected second approval: %q / %q", result.Run.Summary, result.Message.Content)
	}
	if reminder, _, _ := st.GetReminder(t.Context(), ids["开会带电脑"]); reminder.Status != "pending" {
		t.Fatal("cancelled before approval")
	}
	result = answerOwnerForm(t, r, st, run, result.Approvals[0], nil)
	if result.Run.State != "completed" {
		t.Fatalf("run=%+v", result.Run)
	}
	if result.Run.Summary != "已取消提醒：开会带电脑 · 2099-08-02 14:30" {
		t.Fatalf("the approved cancel has no receipt: %q", result.Run.Summary)
	}
	for text, id := range ids {
		reminder, _, _ := st.GetReminder(t.Context(), id)
		if (reminder.Status == "pending") == (text == "开会带电脑") {
			t.Fatalf("%s is %s", text, reminder.Status)
		}
	}
}

func TestAmbiguousScheduleEditContinuesWithTheChosenReminder(t *testing.T) {
	const request = "把开会的提醒推迟半小时"
	r, st, run, approvals, ids := runScheduleRequest(t, sparkXSource, app.RouteOperationEdit, request,
		reminderSeed{"开会带合同", "2099-08-01T09:00:00+08:00"}, reminderSeed{"开会带电脑", "2099-08-02T14:30:00+08:00"})
	if len(approvals) != 1 {
		t.Fatalf("no choice form: %+v", approvals)
	}
	prompt := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		raw, _ := io.ReadAll(request.Body)
		prompt += string(raw)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"content": `{"type":"action","tool":"reminders.update","arguments":{"due_time":"2099-08-02T15:00"}}`}}}})
	}))
	defer server.Close()
	cfg := agentTestConfig()
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL, cfg.Model.Fast.Model = server.URL, "test-fast"
	cfg.Model.Deep.BaseURL, cfg.Model.Deep.Model = server.URL, "test-deep"
	r.models = modelrouter.New(cfg)
	result := answerOwnerForm(t, r, st, run, approvals[0], app.ApprovalInputValues{"schedule": {"target": ids["开会带电脑"]}})
	if result.Run.State != "completed" {
		t.Fatalf("run=%+v", result.Run)
	}
	if !strings.Contains(prompt, "due_time=2099-08-02T06:30:00Z") {
		t.Fatalf("the model step did not get the chosen reminder's time: %s", prompt)
	}
	for text, want := range map[string]string{"开会带合同": "2099-08-01T01:00:00Z", "开会带电脑": "2099-08-02T07:00:00Z"} {
		reminder, _, _ := st.GetReminder(t.Context(), ids[text])
		if reminder.DueTime.UTC().Format(time.RFC3339) != want {
			t.Fatalf("%s is due %s", text, reminder.DueTime)
		}
	}
}

func TestScheduleChoiceRejectedChangesNothing(t *testing.T) {
	r, st, run, approvals, ids := runScheduleRequest(t, sparkXSource, app.RouteOperationDelete, "取消开会的提醒",
		reminderSeed{"开会带合同", "2099-08-01T09:00:00+08:00"}, reminderSeed{"开会带电脑", "2099-08-02T14:30:00+08:00"})
	if _, err := st.ResolveApproval(t.Context(), approvals[0].ID, app.ApprovalStatusRejected, ""); err != nil {
		t.Fatal(err)
	}
	if err := r.CompleteRunIfApprovalsResolved(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	stored, _ := testGetRun(st, run.ID)
	for text, id := range ids {
		if reminder, _, _ := st.GetReminder(t.Context(), id); stored.State != "blocked" || reminder.Status != "pending" {
			t.Fatalf("state=%s %s=%s", stored.State, text, reminder.Status)
		}
	}
}

// A watch, WeChat or a timer cannot fill in a form; the run ends with the
// same text as before.
func TestAmbiguousScheduleStaysTextWithoutForms(t *testing.T) {
	for _, source := range []app.MessageSourceContext{{Kind: app.MessageSourceWeb, NoInputForms: true}, {Kind: app.MessageSourceThirdPartyDevice}, {Kind: app.MessageSourceTimer}} {
		_, st, run, approvals, ids := runScheduleRequest(t, source, app.RouteOperationDelete, "取消开会的提醒",
			reminderSeed{"开会带合同", "2099-08-01T09:00:00+08:00"}, reminderSeed{"开会带电脑", "2099-08-02T14:30:00+08:00"})
		if len(approvals) != 0 || run.Workflow.Status != app.WorkflowStatusBlocked {
			t.Fatalf("%+v: approvals=%d status=%s", source, len(approvals), run.Workflow.Status)
		}
		if text := ownerBlockedWorkflowMessage(run.Workflow, "取消开会的提醒", nil); !strings.HasSuffix(text, "有多条提醒都符合，请说明是哪一条。") {
			t.Fatalf("text = %q", text)
		}
		for _, id := range ids {
			if reminder, _, _ := st.GetReminder(t.Context(), id); reminder.Status != "pending" {
				t.Fatal("changed without a choice")
			}
		}
	}
}
