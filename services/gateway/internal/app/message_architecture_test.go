package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestBindingAllowsOnlyTheScopesItCarries(t *testing.T) {
	for _, scopes := range [][]string{nil, {BindingScopeReminderSendSelf}, {"unknown"}} {
		if BindingAllowsMessagingScope(scopes, BindingScopeMessageSendSelf) {
			t.Fatalf("scopes %#v granted ordinary messages", scopes)
		}
	}
	if !BindingAllowsMessagingScope(DefaultMessagingBindingScopes(), BindingScopeMessageSendSelf) || !BindingAllowsMessagingScope(DefaultMessagingBindingScopes(), BindingScopeReminderSendSelf) {
		t.Fatal("the default binding scopes do not grant messaging")
	}
	if got := EffectiveMessagingBindingScopes([]string{" message_send_self ", ""}); !slices.Equal(got, []string{BindingScopeMessageSendSelf}) {
		t.Fatalf("effective scopes = %#v", got)
	}
}

func TestIntentDecisionPersistsOnlyTheChosenCandidates(t *testing.T) {
	raw, err := json.Marshal(MessageRunContext{IntentDecision: &IntentDecision{
		SchemaVersion: IntentDecisionSchemaVersion, Verdict: "ambiguous", ReasonCode: "top_candidates_compete",
		Candidates: []IntentDecisionCandidate{{CandidateID: "schedule.manage#create"}, {CandidateID: "goal.manage#create"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	encoded := string(raw)
	if !strings.Contains(encoded, `"intent_decision":{"schema_version":4`) || !strings.Contains(encoded, `"candidate_id":"goal.manage#create"`) {
		t.Fatalf("intent decision JSON is incomplete: %s", encoded)
	}
	for _, removed := range []string{`"intent_fusion"`, `"channels"`, `"embedding_score"`, `"tree_score"`, `"fusion_score"`, `"confidence"`, `"margin"`, `"degraded"`} {
		if strings.Contains(encoded, removed) {
			t.Fatalf("intent decision JSON retained removed field %s: %s", removed, encoded)
		}
	}
}
