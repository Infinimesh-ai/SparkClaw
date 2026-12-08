package emailmanagement

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// ListMailForOwner serves the agent's email.list tool: one page of captured
// mail headers from the same projection as the mail page, with verification
// codes already masked and no bodies.
func (s *Service) ListMailForOwner(ctx context.Context, ownerID, query, cursor string, limit int) (app.EmailListPage, error) {
	view, err := s.Messages(ctx, store.EmailQuery{OwnerID: ownerID, Search: query, After: cursor, Limit: limit})
	if err != nil {
		return app.EmailListPage{}, err
	}
	page := app.EmailListPage{Messages: make([]app.EmailListItem, 0, len(view.Messages)), NextCursor: view.NextCursor}
	for _, message := range view.Messages {
		page.Messages = append(page.Messages, app.EmailListItem{
			ID: message.ID, MailboxID: message.MailboxID, Direction: message.Direction,
			From: message.From, Subject: message.Subject, ArrivedAt: message.ArrivedAt,
		})
	}
	return page, nil
}
