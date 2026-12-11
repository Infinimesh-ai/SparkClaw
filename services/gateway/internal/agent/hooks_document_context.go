package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// documentContextExtension records the documents a session touches and
// resolves the document context of a request from them. The composition
// file domains_documents.go supplies documentContext.
type documentContextExtension struct {
	// RecordMessage records the governed attachments of a user message.
	RecordMessage func(ctx context.Context, host workflowprofile.DocumentRecordHost, session app.Session, message app.Message) error
	// RecordToolActivity records the document a completed tool call read or
	// produced.
	RecordToolActivity func(ctx context.Context, host workflowprofile.DocumentRecordHost, call app.ToolCall) error
	// ConfirmTarget records the preflighted target of a document request.
	ConfirmTarget func(ctx context.Context, host workflowprofile.DocumentRecordHost, sessionID, runID string, reference workflowprofile.DocumentContextReference, inputRef, format string) (app.DocumentRecord, error)
	// Resolve resolves the document context of a request.
	Resolve func(ctx context.Context, host workflowprofile.DocumentRecordHost, request workflowprofile.DocumentContextRequest) (workflowprofile.DocumentContextResolution, error)
	// ResolveExternal resolves the document context of an external MCP
	// request from its named paths and resources only.
	ResolveExternal func(paths []string, resources []app.MessagePart) workflowprofile.DocumentContextResolution
}

// Runtime is the DocumentRecordHost of the document context extension.
var _ workflowprofile.DocumentRecordHost = Runtime{}

func (r Runtime) DocumentRecords() workflowprofile.DocumentRecordStore {
	if r.store == nil {
		return nil
	}
	return r.store
}

func (r Runtime) SessionOwnerID(ctx context.Context, sessionID string) (string, error) {
	return r.ownerIDForSession(ctx, sessionID)
}

func (r Runtime) SessionWorkspaceRoot(ctx context.Context, sessionID string) (string, error) {
	return r.workspaceRootForSession(ctx, sessionID)
}

func (r Runtime) DefaultWorkspaceRoot() string {
	if r.tools == nil {
		return ""
	}
	return r.tools.Config().Workspaces.DefaultRoot
}

func (r Runtime) recordMessageDocuments(ctx context.Context, session app.Session, message app.Message) error {
	return documentContext.RecordMessage(ctx, r, session, message)
}

func (r Runtime) recordDocumentToolActivity(ctx context.Context, call app.ToolCall) error {
	return documentContext.RecordToolActivity(ctx, r, call)
}

func (r Runtime) confirmDocumentRecord(ctx context.Context, sessionID, runID string, reference workflowprofile.DocumentContextReference, preflight documentPreflight) (app.DocumentRecord, error) {
	return documentContext.ConfirmTarget(ctx, r, sessionID, runID, reference, preflight.InputRef, preflight.Format)
}

func resolveExternalMCPDocumentContext(content string, resources []app.MessagePart) workflowprofile.DocumentContextResolution {
	return documentContext.ResolveExternal(documentRoutePaths(content), resources)
}

func (r Runtime) resolveDocumentContext(ctx context.Context, sessionID, runID, content string, resources []app.MessagePart) (workflowprofile.DocumentContextResolution, error) {
	history, err := r.routingInvocationHistory(ctx, sessionID, runID)
	if err != nil {
		return workflowprofile.DocumentContextResolution{}, err
	}
	return r.resolveDocumentContextWithHistory(ctx, sessionID, content, resources, history)
}

func (r Runtime) resolveDocumentContextWithHistory(ctx context.Context, sessionID, content string, resources []app.MessagePart, history invocationHistory) (workflowprofile.DocumentContextResolution, error) {
	return documentContext.Resolve(ctx, r, workflowprofile.DocumentContextRequest{
		SessionID: sessionID, Paths: documentRoutePaths(content), Resources: resources,
		MessageCandidates: history.MessageCandidates, RecentMessages: history.Selected.Messages,
		RecentToolCalls: reverseToolCalls(history.ToolCandidates),
	})
}
