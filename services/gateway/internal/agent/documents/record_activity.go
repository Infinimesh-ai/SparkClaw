package documents

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	toolhubdocuments "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents"
)

// RecordMessageDocuments records the governed attachments of a message as
// the session's documents.
func RecordMessageDocuments(ctx context.Context, host workflowprofile.DocumentRecordHost, session app.Session, message app.Message) error {
	if host.DocumentRecords() == nil {
		return nil
	}
	for _, attachment := range message.Attachments {
		path := NormalizeGovernedDocumentPath(attachment.RelPath)
		if path == "" {
			continue
		}
		record, ok, err := documentRecordByPath(ctx, host, session.ID, path)
		if err != nil {
			return err
		}
		if !ok {
			record = app.DocumentRecord{
				ID:           app.NewID("doc"),
				OwnerID:      firstNonEmptyString(session.OwnerID, app.DefaultOwnerID),
				SessionID:    session.ID,
				GovernedPath: path,
				CreatedAt:    message.CreatedAt,
			}
		}
		record.Name = firstNonEmptyString(strings.TrimSpace(attachment.Name), filepath.Base(filepath.FromSlash(path)))
		record.ContentType = strings.TrimSpace(attachment.ContentType)
		record.Format = firstNonEmptyString(record.Format, document.InferFormatFromMetadata(record.Name, record.ContentType))
		record.SizeBytes = int64(attachment.Bytes)
		record.SHA256 = strings.TrimSpace(attachment.SHA256)
		record.Status = app.DocumentStatusAvailable
		record.Source = app.DocumentSourceAttachment
		record.SourceMessageID = message.ID
		record.LastActivity = app.DocumentActivityAttached
		record.LastActivityID = message.ID
		record.LastActivityAt = message.CreatedAt
		workspaceRoot := strings.TrimSpace(session.WorkspaceRoot)
		if workspaceRoot == "" {
			workspaceRoot = host.DefaultWorkspaceRoot()
		}
		record = EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
		if _, err := host.DocumentRecords().SaveDocumentRecord(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

// ConfirmDocumentRecord records the preflighted target of a document
// request as confirmed by the run.
func ConfirmDocumentRecord(ctx context.Context, host workflowprofile.DocumentRecordHost, sessionID, runID string, reference DocumentContextReference, inputRef, format string) (app.DocumentRecord, error) {
	ownerID, err := host.SessionOwnerID(ctx, sessionID)
	if err != nil {
		return app.DocumentRecord{}, err
	}
	workspaceRoot, err := host.SessionWorkspaceRoot(ctx, sessionID)
	if err != nil {
		return app.DocumentRecord{}, err
	}
	record, ok, err := documentRecordByIDOrPath(ctx, host, reference.DocumentID, sessionID, inputRef)
	if err != nil {
		return app.DocumentRecord{}, err
	}
	if !ok {
		record = app.DocumentRecord{
			ID:           app.NewID("doc"),
			OwnerID:      ownerID,
			SessionID:    sessionID,
			GovernedPath: inputRef,
			Source:       app.DocumentSourceWorkspace,
		}
	}
	record.GovernedPath = inputRef
	record.Name = firstNonEmptyString(strings.TrimSpace(reference.Name), record.Name, filepath.Base(filepath.FromSlash(inputRef)))
	record.ContentType = firstNonEmptyString(strings.TrimSpace(reference.ContentType), record.ContentType)
	record.Format = format
	record.Status = app.DocumentStatusAvailable
	if record.Source == "" {
		record.Source = app.DocumentSourceWorkspace
	}
	record.SourceRunID = runID
	record.LastActivity = app.DocumentActivityConfirmed
	record.LastActivityID = runID
	record.LastActivityAt = time.Now().UTC()
	record = EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
	return host.DocumentRecords().SaveDocumentRecord(ctx, record)
}

// RecordDocumentToolActivity records the document a completed tool call
// read or produced.
func RecordDocumentToolActivity(ctx context.Context, host workflowprofile.DocumentRecordHost, call app.ToolCall) error {
	if host.DocumentRecords() == nil || !toolCallCompleted(call) || !IsDocumentContextCall(call) {
		return nil
	}
	ownerID, err := host.SessionOwnerID(ctx, call.SessionID)
	if err != nil {
		return err
	}
	workspaceRoot, err := host.SessionWorkspaceRoot(ctx, call.SessionID)
	if err != nil {
		return err
	}
	if call.Capability == app.ToolCapabilityDocumentEdit || ToolCallProducesDocumentOutput(call, workspaceRoot) {
		return recordDocumentEditOutputs(ctx, host, call, ownerID, workspaceRoot)
	}
	path := NormalizeGovernedDocumentPath(firstNonEmptyString(
		strings.TrimSpace(stringValue(call.Arguments["path"])),
		ToolResultDocumentPath(call.Result),
	))
	if path == "" {
		return nil
	}
	record, ok, err := documentRecordByPath(ctx, host, call.SessionID, path)
	if err != nil {
		return err
	}
	if !ok {
		record = app.DocumentRecord{
			ID:           app.NewID("doc"),
			OwnerID:      ownerID,
			SessionID:    call.SessionID,
			GovernedPath: path,
			Name:         filepath.Base(filepath.FromSlash(path)),
			Source:       app.DocumentSourceWorkspace,
		}
	}
	record.SourceRunID = call.RunID
	record.SourceToolCallID = call.ID
	record.LastActivity = app.DocumentActivityRead
	record.LastActivityID = call.ID
	record.LastActivityAt = workflowprofile.CompletedToolCallTime(call)
	record.Status = app.DocumentStatusAvailable
	record = EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
	_, err = host.DocumentRecords().SaveDocumentRecord(ctx, record)
	return err
}

func recordDocumentEditOutputs(ctx context.Context, host workflowprofile.DocumentRecordHost, call app.ToolCall, ownerID, workspaceRoot string) error {
	inputPath := NormalizeGovernedDocumentPath(strings.TrimSpace(stringValue(call.Arguments["path"])))
	parent, _, err := documentRecordByPath(ctx, host, call.SessionID, inputPath)
	if err != nil {
		return err
	}
	for _, outputPath := range DocumentOutputPaths(call, workspaceRoot) {
		toolhubdocuments.CaptureDocumentOutputEvidence(ctx, workspaceRoot, filepath.Join(workspaceRoot, filepath.FromSlash(outputPath)))
		record, ok, err := documentRecordByPath(ctx, host, call.SessionID, outputPath)
		if err != nil {
			return err
		}
		if !ok {
			record = app.DocumentRecord{
				ID:           app.NewID("doc"),
				OwnerID:      ownerID,
				SessionID:    call.SessionID,
				GovernedPath: outputPath,
				Name:         filepath.Base(filepath.FromSlash(outputPath)),
				Source:       app.DocumentSourceToolOutput,
			}
		}
		record.ParentDocumentID = parent.ID
		record.Source = app.DocumentSourceToolOutput
		record.SourceRunID = call.RunID
		record.SourceToolCallID = call.ID
		record.LastActivity = app.DocumentActivityEdited
		record.LastActivityID = call.ID
		record.LastActivityAt = workflowprofile.CompletedToolCallTime(call)
		record.Status = app.DocumentStatusAvailable
		record = EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
		if _, err := host.DocumentRecords().SaveDocumentRecord(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func documentRecordByIDOrPath(ctx context.Context, host workflowprofile.DocumentRecordHost, documentID, sessionID, path string) (app.DocumentRecord, bool, error) {
	if documentID != "" {
		record, ok, err := host.DocumentRecords().GetDocumentRecord(ctx, documentID)
		if err != nil {
			return app.DocumentRecord{}, false, err
		}
		if ok && record.SessionID == sessionID {
			return record, true, nil
		}
	}
	return documentRecordByPath(ctx, host, sessionID, path)
}

func documentRecordByPath(ctx context.Context, host workflowprofile.DocumentRecordHost, sessionID, path string) (app.DocumentRecord, bool, error) {
	path = NormalizeGovernedDocumentPath(path)
	if host.DocumentRecords() == nil || path == "" {
		return app.DocumentRecord{}, false, nil
	}
	records, err := host.DocumentRecords().ListDocumentRecords(ctx, "", sessionID, 1000)
	if err != nil {
		return app.DocumentRecord{}, false, err
	}
	for _, record := range records {
		if NormalizeGovernedDocumentPath(record.GovernedPath) == path {
			return record, true, nil
		}
	}
	return app.DocumentRecord{}, false, nil
}
