package agent

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

func providedTaskIngress(ownerID string, conversation ...app.ProvidedMessage) app.MessageIngressContext {
	return app.MessageIngressContext{
		Source:  app.MessageSourceContext{Kind: app.MessageSourceThirdPartyDevice, Adapter: jingsiscope.AdapterID},
		OwnerID: ownerID, Authorization: app.MessageAuthorization{PrincipalID: ownerID},
		ReturnRoute: app.ReturnRoute{Mode: app.ReturnNowhere}, ProvidedConversation: conversation,
	}
}

func TestProvidedTaskReadsNoStoredHistoryAndLeavesNoEpisode(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	// An earlier turn of the same session must stay invisible as well.
	if _, err := st.AddMessage(t.Context(), app.Message{
		ID: "earlier", SessionID: session.ID, Role: "user", Content: "MOCK_CONVERSATION_RESPONSE:from the store", CreatedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	counting := &historyQueryCountingRepository{Repository: runtime.store}
	runtime.store = counting
	result, err := runtime.HandleMessageWithIngressAndContext(t.Context(), session.ID, "m1", "run_provided", "解释一下机会成本", nil, providedTaskIngress(session.OwnerID), "")
	if err != nil || result.Run.State != "completed" {
		t.Fatalf("run = %#v, %v", result.Run, err)
	}
	if strings.Contains(result.Message.Content, "from the store") {
		t.Fatal("stored history reached the task")
	}
	if messages, tools, episodes := counting.recentCounts(); messages+tools+episodes != 0 {
		t.Fatalf("history queries = (%d,%d,%d), want none", messages, tools, episodes)
	}
	stored, err := st.ListRecentEpisodeSummaries(t.Context(), session.ID, time.Now().Add(time.Hour), 10)
	if err != nil || len(stored) != 0 {
		t.Fatalf("episodes = %#v, %v", stored, err)
	}
}

// The mock model answers with a marker found anywhere in its prompt, so a
// marker placed only in the background shows which prompts carry it.
func TestProvidedConversationReachesRoutingAndExecution(t *testing.T) {
	background := func(content string) app.ProvidedMessage {
		return app.ProvidedMessage{Role: "user", Content: content, At: time.Now().Add(-time.Minute)}
	}
	for _, test := range []struct{ name, content, state, answer string }{
		{"execution", "MOCK_CONVERSATION_RESPONSE:answer from the background", "completed", "answer from the background"},
		{"routing", `MOCK_INTENT_DECISION_RESPONSE:{"decision":"no_route","needs":"send"}`, "blocked", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
			defer closeRuntime()
			result, err := runtime.HandleMessageWithIngressAndContext(t.Context(), session.ID, "m1", "run_background", "解释一下机会成本", nil,
				providedTaskIngress(session.OwnerID, background(test.content)), "")
			if err != nil || result.Run.State != test.state || !strings.Contains(result.Message.Content, test.answer) {
				t.Fatalf("state = %s, answer = %q, err = %v", result.Run.State, result.Message.Content, err)
			}
			for _, message := range storetest.MustListMessages(t, st, session.ID) {
				if message.Role == "user" && message.Content != "解释一下机会成本" {
					t.Fatalf("background was stored as an owner message: %q", message.Content)
				}
			}
		})
	}
}

// Listing reminders shares its capability name with creating, changing and
// cancelling one, but grants none of them.
func TestReminderListGrantsNoReminderChange(t *testing.T) {
	runtime, _, _, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	dropped := func(tools ...string) []string {
		grant := jingsiTestGrant()
		grant.Tools, grant.ApprovalPolicy = tools, jingsiscope.ApprovalAsk
		grant.DataScope = []string{string(app.ToolEffectLocalRead), string(app.ToolEffectLocalWrite)}
		_, ids := runtime.withoutUngrantedCandidates(jingsiScopedRun(grant), runtime.semanticRouter.graph.EligibleCandidates(app.MessageSourceThirdPartyDevice))
		return ids
	}
	list := dropped("reminders.list")
	for _, operation := range []string{"create", "edit", "delete"} {
		if !slices.Contains(list, "schedule.manage#"+operation) {
			t.Errorf("reminders.list alone offers schedule.manage#%s", operation)
		}
	}
	if slices.Contains(list, "schedule.manage#read") {
		t.Error("reminders.list does not offer reading schedules")
	}
	for _, id := range []string{"browser.email#read", "browser.email#send"} {
		if !slices.Contains(list, id) {
			t.Errorf("a grant without mail tools offers %s", id)
		}
	}
	all := dropped("reminders.list", "reminders.create", "reminders.update", "reminders.cancel")
	for _, operation := range []string{"create", "read", "edit", "delete"} {
		if slices.Contains(all, "schedule.manage#"+operation) {
			t.Errorf("the full reminder grant drops schedule.manage#%s", operation)
		}
	}
}

// A run from any other ingress keeps the terminal answer of an unserved
// request.
func TestUnservedRequestOfAnotherSourceStillStops(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	if _, err := st.AddMessage(t.Context(), app.Message{
		ID: "earlier", SessionID: session.ID, Role: "user", Content: `MOCK_INTENT_DECISION_RESPONSE:{"decision":"no_route"}`, CreatedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	ingress := providedTaskIngress(session.OwnerID)
	ingress.Source.Adapter = "link"
	result, err := runtime.HandleMessageWithIngressAndContext(t.Context(), session.ID, "m1", "run_link", "解释一下机会成本", nil, ingress, "")
	if err != nil || result.Run.State != "blocked" || result.RouteDecision.Reason != "model_no_route" {
		t.Fatalf("state = %s, route = %+v, err = %v", result.Run.State, result.RouteDecision, err)
	}
}
