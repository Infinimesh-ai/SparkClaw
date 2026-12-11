package agent

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

func (r Runtime) recordMessageDocuments(ctx context.Context, session app.Session, message app.Message) error {
	if r.store == nil {
		return nil
	}
	for _, attachment := range message.Attachments {
		path := documentworkflow.NormalizeGovernedDocumentPath(attachment.RelPath)
		if path == "" {
			continue
		}
		record, ok, err := r.documentRecordByPath(ctx, session.ID, path)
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
		if workspaceRoot == "" && r.tools != nil {
			workspaceRoot = r.tools.Config().Workspaces.DefaultRoot
		}
		record = documentworkflow.EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
		if _, err := r.store.SaveDocumentRecord(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func (r Runtime) confirmDocumentRecord(ctx context.Context, sessionID, runID string, reference documentworkflow.DocumentContextReference, preflight documentPreflight) (app.DocumentRecord, error) {
	ownerID, err := r.ownerIDForSession(ctx, sessionID)
	if err != nil {
		return app.DocumentRecord{}, err
	}
	workspaceRoot, err := r.workspaceRootForSession(ctx, sessionID)
	if err != nil {
		return app.DocumentRecord{}, err
	}
	record, ok, err := r.documentRecordByIDOrPath(ctx, reference.DocumentID, sessionID, preflight.InputRef)
	if err != nil {
		return app.DocumentRecord{}, err
	}
	if !ok {
		record = app.DocumentRecord{
			ID:           app.NewID("doc"),
			OwnerID:      ownerID,
			SessionID:    sessionID,
			GovernedPath: preflight.InputRef,
			Source:       app.DocumentSourceWorkspace,
		}
	}
	record.GovernedPath = preflight.InputRef
	record.Name = firstNonEmptyString(strings.TrimSpace(reference.Name), record.Name, filepath.Base(filepath.FromSlash(preflight.InputRef)))
	record.ContentType = firstNonEmptyString(strings.TrimSpace(reference.ContentType), record.ContentType)
	record.Format = preflight.Format
	record.Status = app.DocumentStatusAvailable
	if record.Source == "" {
		record.Source = app.DocumentSourceWorkspace
	}
	record.SourceRunID = runID
	record.LastActivity = app.DocumentActivityConfirmed
	record.LastActivityID = runID
	record.LastActivityAt = time.Now().UTC()
	record = documentworkflow.EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
	return r.store.SaveDocumentRecord(ctx, record)
}

func (r Runtime) recordDocumentToolActivity(ctx context.Context, call app.ToolCall) error {
	if r.store == nil || !toolCallCompleted(call) || !documentworkflow.IsDocumentContextCall(call) {
		return nil
	}
	ownerID, err := r.ownerIDForSession(ctx, call.SessionID)
	if err != nil {
		return err
	}
	workspaceRoot, err := r.workspaceRootForSession(ctx, call.SessionID)
	if err != nil {
		return err
	}
	if call.Capability == app.ToolCapabilityDocumentEdit || documentworkflow.ToolCallProducesDocumentOutput(call, workspaceRoot) {
		return r.recordDocumentEditOutputs(ctx, call, ownerID, workspaceRoot)
	}
	path := documentworkflow.NormalizeGovernedDocumentPath(firstNonEmptyString(
		strings.TrimSpace(stringValue(call.Arguments["path"])),
		documentworkflow.ToolResultDocumentPath(call.Result),
	))
	if path == "" {
		return nil
	}
	record, ok, err := r.documentRecordByPath(ctx, call.SessionID, path)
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
	record = documentworkflow.EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
	_, err = r.store.SaveDocumentRecord(ctx, record)
	return err
}

func (r Runtime) recordDocumentEditOutputs(ctx context.Context, call app.ToolCall, ownerID, workspaceRoot string) error {
	inputPath := documentworkflow.NormalizeGovernedDocumentPath(strings.TrimSpace(stringValue(call.Arguments["path"])))
	parent, _, err := r.documentRecordByPath(ctx, call.SessionID, inputPath)
	if err != nil {
		return err
	}
	for _, outputPath := range documentworkflow.DocumentOutputPaths(call, workspaceRoot) {
		toolhub.CaptureDocumentOutputEvidence(ctx, workspaceRoot, filepath.Join(workspaceRoot, filepath.FromSlash(outputPath)))
		record, ok, err := r.documentRecordByPath(ctx, call.SessionID, outputPath)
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
		record = documentworkflow.EnrichDocumentRecordFromWorkspace(record, workspaceRoot)
		if _, err := r.store.SaveDocumentRecord(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func (r Runtime) documentRecordByIDOrPath(ctx context.Context, documentID, sessionID, path string) (app.DocumentRecord, bool, error) {
	if documentID != "" {
		record, ok, err := r.store.GetDocumentRecord(ctx, documentID)
		if err != nil {
			return app.DocumentRecord{}, false, err
		}
		if ok && record.SessionID == sessionID {
			return record, true, nil
		}
	}
	return r.documentRecordByPath(ctx, sessionID, path)
}

func (r Runtime) documentRecordByPath(ctx context.Context, sessionID, path string) (app.DocumentRecord, bool, error) {
	path = documentworkflow.NormalizeGovernedDocumentPath(path)
	if r.store == nil || path == "" {
		return app.DocumentRecord{}, false, nil
	}
	records, err := r.store.ListDocumentRecords(ctx, "", sessionID, 1000)
	if err != nil {
		return app.DocumentRecord{}, false, err
	}
	for _, record := range records {
		if documentworkflow.NormalizeGovernedDocumentPath(record.GovernedPath) == path {
			return record, true, nil
		}
	}
	return app.DocumentRecord{}, false, nil
}

func (r Runtime) ownerIDForSession(ctx context.Context, sessionID string) (string, error) {
	if r.store != nil {
		session, ok, err := r.store.GetSession(ctx, sessionID)
		if err != nil {
			return "", err
		}
		if ok {
			return firstNonEmptyString(strings.TrimSpace(session.OwnerID), app.DefaultOwnerID), nil
		}
	}
	return app.DefaultOwnerID, nil
}

func (r Runtime) workspaceRootForSession(ctx context.Context, sessionID string) (string, error) {
	if r.store != nil {
		session, ok, err := r.store.GetSession(ctx, sessionID)
		if err != nil {
			return "", err
		}
		if ok && strings.TrimSpace(session.WorkspaceRoot) != "" {
			return session.WorkspaceRoot, nil
		}
	}
	if r.tools != nil {
		return r.tools.Config().Workspaces.DefaultRoot, nil
	}
	return "", nil
}
