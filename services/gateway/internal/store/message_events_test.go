package store

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestMemoryMessageEventsAreBoundedAndSessionScoped(t *testing.T) {
	st := NewMemoryStore()
	firstSession := mustCreateSession(t, st, "first")
	secondSession := mustCreateSession(t, st, "second")
	first := mustAddMessage(t, st, app.Message{SessionID: firstSession.ID, Role: "user", Content: "one"})
	mustAddMessage(t, st, app.Message{SessionID: secondSession.ID, Role: "assistant", Content: "other"})
	second := mustAddMessage(t, st, app.Message{SessionID: firstSession.ID, Role: "assistant", Content: "two"})

	page, err := st.MessageEventsAfter(t.Context(), firstSession.ID, "", 1)
	if err != nil || len(page.Events) != 1 || !page.HasMore || page.NextCursor != page.Events[0].ID {
		t.Fatalf("unexpected first page: %#v err=%v", page, err)
	}
	if message := messageFromEvent(t, page.Events[0]); message.ID != first.ID {
		t.Fatalf("first page returned message %q, want %q", message.ID, first.ID)
	}
	page, err = st.MessageEventsAfter(t.Context(), firstSession.ID, page.NextCursor, 1)
	if err != nil || len(page.Events) != 1 || page.HasMore {
		t.Fatalf("unexpected second page: %#v err=%v", page, err)
	}
	if message := messageFromEvent(t, page.Events[0]); message.ID != second.ID {
		t.Fatalf("second page returned message %q, want %q", message.ID, second.ID)
	}
	head, err := st.MessageEventHead(t.Context(), firstSession.ID)
	if err != nil || head != page.Events[0].ID {
		t.Fatalf("message head = %q, want %q, err=%v", head, page.Events[0].ID, err)
	}
	otherHead, err := st.MessageEventHead(t.Context(), secondSession.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MessageEventsAfter(t.Context(), firstSession.ID, otherHead, 10); !errors.Is(err, ErrMessageEventCursorInvalid) {
		t.Fatalf("wrong-session cursor error = %v", err)
	}
	if _, err := st.MessageEventsAfter(t.Context(), firstSession.ID, "evt_missing", 10); !errors.Is(err, ErrMessageEventCursorInvalid) {
		t.Fatalf("unknown cursor error = %v", err)
	}

	for index := 0; index < MessageEventPageLimit; index++ {
		mustAddMessage(t, st, app.Message{SessionID: firstSession.ID, Role: "assistant", Content: "bounded"})
	}
	page, err = st.MessageEventsAfter(t.Context(), firstSession.ID, "", MessageEventPageLimit+1)
	if err != nil || len(page.Events) != MessageEventPageLimit || !page.HasMore {
		t.Fatalf("oversized limit was not clamped: len=%d has_more=%v err=%v", len(page.Events), page.HasMore, err)
	}
}

func messageFromEvent(t *testing.T, event app.Event) app.Message {
	t.Helper()
	if message, ok := event.Payload.(app.Message); ok {
		return message
	}
	raw, err := json.Marshal(event.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var message app.Message
	if err := json.Unmarshal(raw, &message); err != nil {
		t.Fatalf("decode event payload %T: %v", event.Payload, err)
	}
	return message
}
