package agent

import (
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
		{"routing", `MOCK_INTENT_DECISION_RESPONSE:{"decision":"no_route"}`, "blocked", ""},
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
