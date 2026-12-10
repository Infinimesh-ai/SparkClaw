package channel

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

func TestParseApprovalReplyUsesTheChannelVocabulary(t *testing.T) {
	vocabulary := Vocabulary{Trim: " \t\r\n.!", Approve: []string{"yes", "确认"}, Reject: []string{"no"}}
	cases := []struct {
		text         string
		approved, ok bool
	}{
		{"  YES! ", true, true},
		{"确认.", true, true},
		{"No", false, true},
		{"maybe", false, false},
		{"", false, false},
	}
	for _, tc := range cases {
		approved, ok := ParseApprovalReply(tc.text, vocabulary)
		if approved != tc.approved || ok != tc.ok {
			t.Fatalf("ParseApprovalReply(%q) = %v, %v; want %v, %v", tc.text, approved, ok, tc.approved, tc.ok)
		}
	}
}

func TestStableIDIsDeterministicAndPrefixed(t *testing.T) {
	first := StableID("run", "binding", "message")
	if first != StableID("run", "binding", "message") {
		t.Fatal("StableID is not deterministic")
	}
	if !strings.HasPrefix(first, "run_") || len(first) != len("run_")+32 {
		t.Fatalf("StableID = %q", first)
	}
	if first == StableID("run", "bindingmessage") {
		t.Fatal("StableID must separate its parts")
	}
}

func TestEnsureChatRefreshFollowsTheProfile(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		st := store.NewMemoryStore()
		d := New(st, nil, Profile{Channel: "telegram", Name: "telegram", ConversationTitle: "Chat", RefreshChat: refresh})
		binding := app.NotificationBinding{ID: "bind_chat", OwnerID: app.DefaultOwnerID, Channel: "telegram"}
		owners := 0
		spec := ChatSpec{
			Binding: binding, ExternalUserID: "7", ExternalChatID: "7", ContextToken: "ctx-1",
			Owner: func(context.Context) (Owner, error) {
				owners++
				return Owner{ID: app.DefaultOwnerID, WorkspaceRoot: "/w"}, nil
			},
		}
		created, err := d.EnsureChat(t.Context(), spec)
		if err != nil {
			t.Fatal(err)
		}
		if created.LinkedSessionID == "" || created.Channel != "telegram" || created.LastContextToken != "ctx-1" {
			t.Fatalf("created chat = %+v", created)
		}
		spec.ContextToken = "ctx-2"
		again, err := d.EnsureChat(t.Context(), spec)
		if err != nil {
			t.Fatal(err)
		}
		if again.ID != created.ID {
			t.Fatalf("refresh=%v: a second lookup created another chat", refresh)
		}
		wantToken, wantOwners := "ctx-1", 1
		if refresh {
			wantToken, wantOwners = "ctx-2", 2
		}
		if again.LastContextToken != wantToken || owners != wantOwners {
			t.Fatalf("refresh=%v: token %q owners %d; want %q %d", refresh, again.LastContextToken, owners, wantToken, wantOwners)
		}
	}
}

func TestAdmitAuthorizesRedeliveriesOnlyWhenTheProfileAsks(t *testing.T) {
	for _, authorize := range []bool{false, true} {
		st := store.NewMemoryStore()
		binding := storetest.MustCreateNotificationBinding(t, st, app.NotificationBinding{
			ID: "bind_admit", OwnerID: app.DefaultOwnerID, Channel: "telegram", Provider: "telegram-bot-api",
			Status: "active", ExternalUserID: "7", ExternalChatID: "7", CredentialRef: "cred", BaseURL: "https://example.invalid",
		})
		d := New(st, nil, Profile{Channel: "telegram", Name: "telegram", ConversationTitle: "Chat", AuthorizeRedeliveries: authorize})
		chat, err := d.EnsureChat(t.Context(), ChatSpec{
			Binding: binding, ExternalUserID: "7", ExternalChatID: "7",
			Owner: func(context.Context) (Owner, error) { return Owner{ID: app.DefaultOwnerID}, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		first, err := d.Admit(t.Context(), chat, "7:1", app.MessageReceiveRecord{})
		if err != nil {
			t.Fatal(err)
		}
		if first.Receive.Status != "authorized" || first.Seen {
			t.Fatalf("first admission = %+v", first)
		}
		if _, err := d.Receives().Advance(t.Context(), first.Receive, "processed", "", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := d.SaveInbound(t.Context(), chat, binding.ID, Record{ExternalID: "7:1", Content: "hi", Status: "processed"}); err != nil {
			t.Fatal(err)
		}
		second, err := d.Admit(t.Context(), chat, "7:1", app.MessageReceiveRecord{})
		if err != nil {
			t.Fatal(err)
		}
		want := "duplicate"
		if authorize {
			want = "authorized"
		}
		if second.Receive.Status != want || !second.Seen || second.Existing.Status != "processed" || second.Existing.Channel != "telegram" {
			t.Fatalf("authorize=%v: second admission = %+v", authorize, second)
		}
	}
}

func TestRecordOutboundKeepsTheSendFailure(t *testing.T) {
	st := store.NewMemoryStore()
	d := New(st, nil, Profile{Channel: "weixin", Name: "weixin", OutboundErrorText: func(error) string { return "code" }})
	chat := app.ExternalChatSession{ID: "chat_1"}
	sendErr := errors.New("provider down")
	err := d.RecordOutbound(t.Context(), chat, "bind", Record{ID: "out_1", ExternalID: "out:1", Content: "hello", Status: "queued"}, sendErr)
	if !errors.Is(err, sendErr) {
		t.Fatalf("RecordOutbound error = %v", err)
	}
	record, ok, err := st.FindExternalChatMessageByExternalID(t.Context(), chat.ID, "out:1")
	if err != nil || !ok {
		t.Fatalf("outbound record missing: %v", err)
	}
	if record.Status != "failed" || record.Error != "code" || record.Direction != "outbound" {
		t.Fatalf("outbound record = %+v", record)
	}
	if err := d.RecordOutbound(t.Context(), chat, "bind", Record{ID: "out_2", ExternalID: "out:2", Content: "hello"}, nil); err != nil {
		t.Fatal(err)
	}
	if sent, err := d.OutboundSent(t.Context(), chat, "out:2"); err != nil || !sent {
		t.Fatalf("OutboundSent = %v, %v", sent, err)
	}
}

func TestChatWithoutLinkedSessionMatchesNoApproval(t *testing.T) {
	st := store.NewMemoryStore()
	storetest.MustSaveApproval(t, st, app.Approval{ID: "appr_unscoped", RunID: "run_1", Tool: "file.delete", Status: app.ApprovalStatusPending})
	d := New(st, nil, Profile{Channel: "telegram", Name: "telegram"})
	for _, sessionID := range []string{"", " "} {
		if _, ok, err := d.PendingApproval(t.Context(), sessionID); err != nil || ok {
			t.Fatalf("PendingApproval(%q) = %v, %v; want none", sessionID, ok, err)
		}
	}
}

func TestResolveApprovalWithoutServiceNamesTheChannel(t *testing.T) {
	d := New(store.NewMemoryStore(), nil, Profile{Channel: "telegram", Name: "telegram"})
	err := d.ResolveApproval(t.Context(), app.ExternalChatSession{}, app.Approval{ID: "a"}, true, ApprovalNotes{}, nil)
	if err == nil || err.Error() != "telegram approval service is unavailable" {
		t.Fatalf("ResolveApproval error = %v", err)
	}
}
