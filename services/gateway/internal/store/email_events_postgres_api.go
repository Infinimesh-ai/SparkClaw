package store

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func (s *PostgresStore) ActivateEmailEventPolicy(ctx context.Context, c EmailCommand) (EmailEventPolicy, error) {
	if c.CommandKey == "" {
		return *new(EmailEventPolicy), errEmailCommandInvalid(ctx, OperationActivateEmailEventPolicy)
	}
	return emailPostgresRun(s, ctx, OperationActivateEmailEventPolicy, c.OwnerID, "", c, true, func(e *emailEngine) (EmailEventPolicy, error) { return emailActivateEvents(e, c) })
}

func (s *PostgresStore) ChangeEmailAssignment(ctx context.Context, c EmailManualAssignment) (app.EmailMail, error) {
	if c.CommandKey == "" {
		return *new(app.EmailMail), errEmailCommandInvalid(ctx, OperationChangeEmailAssignment)
	}
	return emailPostgresRun(s, ctx, OperationChangeEmailAssignment, c.OwnerID, c.CommandKey, c, true, func(e *emailEngine) (app.EmailMail, error) { return emailManualAssignment(e, c) })
}
func (s *PostgresStore) RenameEmailConversation(ctx context.Context, c EmailConversationRename) (app.EmailConversation, error) {
	if c.CommandKey == "" {
		return *new(app.EmailConversation), errEmailCommandInvalid(ctx, OperationRenameEmailConversation)
	}
	return emailPostgresRun(s, ctx, OperationRenameEmailConversation, c.OwnerID, c.CommandKey, c, true, func(e *emailEngine) (app.EmailConversation, error) { return emailRenameConversation(e, c) })
}
func (s *PostgresStore) DeleteEmailConversation(ctx context.Context, c EmailConversationDelete) (EmailConversationDeleteResult, error) {
	if c.CommandKey == "" || c.ConversationID == "" {
		return *new(EmailConversationDeleteResult), errEmailCommandInvalid(ctx, OperationDeleteEmailConversation)
	}
	return emailPostgresRun(s, ctx, OperationDeleteEmailConversation, c.OwnerID, c.CommandKey, c, true, func(e *emailEngine) (EmailConversationDeleteResult, error) { return emailDeleteConversation(e, c) })
}
func (s *PostgresStore) DeleteEmailMails(ctx context.Context, c EmailMailsDelete) (EmailMailsDeleteResult, error) {
	if c.CommandKey == "" || len(c.MailIDs) == 0 || len(c.MailIDs) > 100 {
		return EmailMailsDeleteResult{}, errEmailCommandInvalid(ctx, OperationDeleteEmailMails)
	}
	return emailPostgresRun(s, ctx, OperationDeleteEmailMails, c.OwnerID, c.CommandKey, c, true, func(e *emailEngine) (EmailMailsDeleteResult, error) { return emailDeleteMails(e, c) })
}
