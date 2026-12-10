package toolhub

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// EmailListPageSize is the fixed page of email.list. Larger sets are read
// page by page by the workflow's cursor iteration.
const EmailListPageSize = 20

const emailListMaxQueryRunes = 120

type EmailLister interface {
	ListMailForOwner(ctx context.Context, ownerID, query, cursor string, limit int) (app.EmailListPage, error)
}

func (h *ToolHub) WithEmailLister(lister EmailLister) *ToolHub {
	h.emailLister = lister
	return h
}

func emailListRegistration() toolRegistration {
	return workflowRegistration(toolRegistration{run: argsSessionContext((*ToolHub).emailList)},
		app.ToolCapabilityEmailList, nil,
		"List one page of mail already synchronized to this device, newest first, optionally filtered by a sender, recipient or subject keyword.",
		"Use in email.query to find or count synchronized mail; Runtime pages through the rest.",
		"Do not use to send, reply, open the browser mailbox or read full bodies.", app.ToolEffectLocalRead)
}

func emailListDefinition() app.ToolDefinition {
	return app.ToolDefinition{
		Name:        toolspec.EmailList,
		Description: "List one page of synchronized mail headers (sender, subject, time), newest first. query filters by a sender address or name, a recipient, or a subject keyword; leave it empty for all mail. Runtime supplies cursor for later pages.",
		InputSchema: strictObjectSchema([]string{}, map[string]any{
			"query":  map[string]any{"type": "string", "maxLength": emailListMaxQueryRunes},
			"cursor": stringSchema(),
		}),
		OutputSchema: strictObjectSchema([]string{"messages", "count"}, map[string]any{
			"messages": map[string]any{"type": "array", "items": strictObjectSchema([]string{"id", "mailbox_id", "direction", "from", "subject", "arrived_at"}, map[string]any{
				"id": stringSchema(), "mailbox_id": stringSchema(), "direction": stringSchema(), "from": stringSchema(), "subject": stringSchema(), "arrived_at": stringSchema(),
			})},
			"count":       integerSchema(),
			"next_cursor": stringSchema(),
			"query":       stringSchema(),
		}),
		Idempotent: true, TimeoutMS: 15000, Sandbox: "forbidden", Audit: "always",
	}
}

func (h *ToolHub) emailList(ctx context.Context, args map[string]any, sessionID string) (Result, error) {
	if h.emailLister == nil {
		return Result{}, codedEmailToolError(app.ToolErrorEmailProviderUnavailable, errors.New("Synchronized mail is unavailable"))
	}
	if h.store == nil || strings.TrimSpace(sessionID) == "" {
		return Result{}, codedEmailToolError(app.ToolErrorEmailInvalidInput, errors.New("Email list binding is invalid"))
	}
	session, found, err := h.store.GetSession(ctx, sessionID)
	if err != nil {
		return Result{}, err
	}
	if !found || strings.TrimSpace(session.OwnerID) == "" {
		return Result{}, codedEmailToolError(app.ToolErrorEmailInvalidInput, errors.New("Email list binding is invalid"))
	}
	query := strings.TrimSpace(stringArg(args, "query", ""))
	if utf8.RuneCountInString(query) > emailListMaxQueryRunes {
		return Result{}, codedEmailToolError(app.ToolErrorEmailInvalidInput, errors.New("Email list query is too long"))
	}
	cursor := strings.TrimSpace(stringArg(args, "cursor", ""))
	page, err := h.emailLister.ListMailForOwner(ctx, session.OwnerID, query, cursor, EmailListPageSize)
	if err != nil {
		return Result{}, codedEmailToolError(app.ToolErrorEmailProviderUnavailable, err)
	}
	messages := page.Messages
	if messages == nil {
		messages = []app.EmailListItem{}
	}
	output := map[string]any{"messages": messages, "count": len(messages), "query": query}
	if page.NextCursor != "" {
		output["next_cursor"] = page.NextCursor
	}
	return Result{Output: output}, nil
}
