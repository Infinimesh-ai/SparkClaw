package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func conversationSearchBackends(t *testing.T) map[string]conversationSyncBackend {
	backends := conversationSyncBackends(t)
	fs, err := NewFileStoreWithOptions(FileStoreOptions{Path: t.TempDir() + "/state.json"})
	if err != nil {
		t.Fatal(err)
	}
	backends["file"] = fs
	return backends
}

func TestSearchConversationsMatchesTitlesAndContentWithinScope(t *testing.T) {
	for name, s := range conversationSearchBackends(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			owner := "owner-search-" + strings.ToLower(app.NewID("o"))
			mine, err := s.CreateDeviceSession(ctx, "Trip to Kyoto", owner, "", "dev-a")
			if err != nil {
				t.Fatal(err)
			}
			other, err := s.CreateDeviceSession(ctx, "Groceries", owner, "", "dev-a")
			if err != nil {
				t.Fatal(err)
			}
			elsewhere, err := s.CreateDeviceSession(ctx, "kyoto on another phone", owner, "", "dev-b")
			if err != nil {
				t.Fatal(err)
			}
			foreign, err := s.CreateDeviceSession(ctx, "kyoto for someone else", owner+"-x", "", "dev-a")
			if err != nil {
				t.Fatal(err)
			}
			gone, err := s.CreateDeviceSession(ctx, "kyoto deleted", owner, "", "dev-a")
			if err != nil {
				t.Fatal(err)
			}
			base := time.Now().UTC().Add(-time.Hour)
			add := func(sessionID, content string, offset time.Duration) app.Message {
				t.Helper()
				m, err := s.AddMessage(ctx, app.Message{SessionID: sessionID, Role: "user", Content: content, CreatedAt: base.Add(offset)})
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			add(mine.ID, "Book the ryokan", time.Second)
			older := add(other.ID, "Buy KYOTO style tofu", 2*time.Second)
			newer := add(other.ID, "and more kyoto matcha", 3*time.Second)
			add(other.ID, "100% sure_thing", 4*time.Second)
			add(elsewhere.ID, "kyoto", 5*time.Second)
			add(foreign.ID, "kyoto", 6*time.Second)
			add(gone.ID, "kyoto", 7*time.Second)
			if _, err := s.DeleteSession(ctx, gone.ID); err != nil {
				t.Fatal(err)
			}

			got, err := s.SearchConversations(ctx, owner, "dev-a", "  Kyoto ", 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Titles) != 1 || got.Titles[0].ID != mine.ID || got.Titles[0].OriginDeviceID != "dev-a" {
				t.Fatalf("title hits %+v", got.Titles)
			}
			if len(got.Messages) != 2 || got.Messages[0].Message.ID != newer.ID || got.Messages[1].Message.ID != older.ID {
				t.Fatalf("message hits %+v", got.Messages)
			}
			if hit := got.Messages[0]; hit.Session.ID != other.ID || hit.Session.Title != "Groceries" || hit.Message.Seq != newer.Seq || hit.Message.Content != "and more kyoto matcha" {
				t.Fatalf("message hit %+v", hit)
			}

			limited, err := s.SearchConversations(ctx, owner, "dev-a", "kyoto", 1)
			if err != nil || len(limited.Messages) != 1 || limited.Messages[0].Message.ID != newer.ID || len(limited.Titles) != 1 {
				t.Fatalf("limited %+v %v", limited, err)
			}
			// LIKE wildcards are literal.
			if wild, err := s.SearchConversations(ctx, owner, "dev-a", "%", 10); err != nil || len(wild.Messages) != 1 || len(wild.Titles) != 0 {
				t.Fatalf("percent %+v %v", wild, err)
			}
			if wild, err := s.SearchConversations(ctx, owner, "dev-a", "e_t", 10); err != nil || len(wild.Messages) != 1 {
				t.Fatalf("underscore %+v %v", wild, err)
			}
			if none, err := s.SearchConversations(ctx, owner, "dev-a", "tofu matcha", 10); err != nil || len(none.Messages) != 0 || len(none.Titles) != 0 {
				t.Fatalf("no match %+v %v", none, err)
			}
			all, err := s.SearchConversations(ctx, owner, AllDevices, "kyoto", 10)
			// "kyoto on another phone" also has a matching message, so it is
			// no title-only hit.
			if err != nil || len(all.Titles) != 1 || len(all.Messages) != 3 {
				t.Fatalf("all devices %+v %v", all, err)
			}
			if _, err := s.SearchConversations(ctx, owner, "dev-a", "   ", 10); StoreErrorCodeOf(err) != StoreErrorInvalid {
				t.Fatalf("blank query: %v", err)
			}
		})
	}
}
