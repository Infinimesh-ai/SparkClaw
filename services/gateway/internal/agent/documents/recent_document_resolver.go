package documents

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func isDocumentContextTool(tool string) bool {
	return strings.HasPrefix(tool, "docx.") ||
		strings.HasPrefix(tool, "pptx.") ||
		strings.HasPrefix(tool, "xlsx.") ||
		strings.HasPrefix(tool, "pdf.") ||
		strings.HasPrefix(tool, "office.")
}

const (
	DocumentProvenanceExplicitCurrent = workflowprofile.DocumentProvenanceExplicitCurrent
	DocumentProvenanceCurrentResource = workflowprofile.DocumentProvenanceCurrentResource
	DocumentProvenanceDocumentRecord  = workflowprofile.DocumentProvenanceDocumentRecord
	DocumentProvenanceRecentTool      = workflowprofile.DocumentProvenanceRecentTool
	DocumentProvenanceRecentMessage   = workflowprofile.DocumentProvenanceRecentMessage
)

type (
	DocumentContextReference  = workflowprofile.DocumentContextReference
	DocumentContextResolution = workflowprofile.DocumentContextResolution
)

// RecentDocumentRecordReferences returns the documents touched by the
// session's newest document activity. Tool reads and edits are grouped by the
// run that made them, so a run that read several files resolves to all of
// them; an input whose output the same run produced is superseded by it.
func RecentDocumentRecordReferences(records []app.DocumentRecord, workspaceRoot string) []DocumentContextReference {
	if len(records) == 0 {
		return nil
	}
	activityID := documentRecordActivityGroup(records[0])
	group := make([]app.DocumentRecord, 0, 1)
	for _, record := range records {
		if documentRecordActivityGroup(record) == activityID {
			group = append(group, record)
		}
	}
	superseded := make(map[string]bool)
	for _, record := range group {
		if record.LastActivity == app.DocumentActivityEdited && record.ParentDocumentID != "" && record.ParentDocumentID != record.ID {
			superseded[record.ParentDocumentID] = true
		}
	}
	references := make([]DocumentContextReference, 0, len(group))
	referenceIndexes := make(map[string]int)
	canonicalRecord := make(map[string]bool)
	for _, record := range group {
		if superseded[record.ID] {
			continue
		}
		rawPath := NormalizeGovernedDocumentPath(record.GovernedPath)
		path := normalizeDocumentOutputPath(workspaceRoot, rawPath)
		if path == "" {
			continue
		}
		reference := DocumentReferenceFromRecord(record, DocumentProvenanceDocumentRecord)
		reference.Ref = path
		isCanonical := !filepath.IsAbs(filepath.FromSlash(rawPath))
		if index, exists := referenceIndexes[path]; exists {
			if isCanonical && !canonicalRecord[path] {
				references[index] = reference
				canonicalRecord[path] = true
			}
			continue
		}
		referenceIndexes[path] = len(references)
		canonicalRecord[path] = isCanonical
		references = append(references, reference)
	}
	return references
}

// documentRecordActivityGroup names the activity that last touched a
// record. Run activities (read, edited, confirmed) belong to their run;
// attachments belong to the message that carried them.
func documentRecordActivityGroup(record app.DocumentRecord) string {
	switch record.LastActivity {
	case app.DocumentActivityRead, app.DocumentActivityEdited, app.DocumentActivityConfirmed:
		if runID := strings.TrimSpace(record.SourceRunID); runID != "" {
			return runID
		}
	}
	if activityID := strings.TrimSpace(record.LastActivityID); activityID != "" {
		return activityID
	}
	return record.ID
}

func DocumentReferenceFromRecord(record app.DocumentRecord, provenance string) DocumentContextReference {
	return DocumentContextReference{
		SHA256:           record.SHA256,
		Size:             int(record.SizeBytes),
		DocumentID:       record.ID,
		ParentDocumentID: record.ParentDocumentID,
		Ref:              record.GovernedPath,
		Name:             record.Name,
		ContentType:      record.ContentType,
		Format:           record.Format,
		Source:           record.Source,
		SourceID: firstNonEmptyString(
			record.SourceToolCallID,
			record.SourceMessageID,
			record.SourceRunID,
		),
		Activity:   record.LastActivity,
		Provenance: provenance,
		ObservedAt: record.LastActivityAt,
	}
}

func DocumentReferencesFromMessageParts(resources []app.MessagePart) []DocumentContextReference {
	references := make([]DocumentContextReference, 0, len(resources))
	for _, resource := range resources {
		if (resource.Kind != app.MessagePartFile && resource.Kind != app.MessagePartImage) ||
			resource.Resource == nil || resource.Resource.Kind != "workspace_file" {
			continue
		}
		references = append(references, DocumentContextReference{
			HandleID:    resource.ArtifactID,
			SHA256:      resource.SHA256,
			Size:        resource.Bytes,
			Ref:         resource.Resource.Ref,
			Name:        resource.Name,
			ContentType: resource.ContentType,
			Format:      DocumentFormatFromMetadata(resource.Name, resource.ContentType),
			Source:      app.DocumentSourceAttachment,
			SourceID:    resource.ID,
			Provenance:  DocumentProvenanceCurrentResource,
		})
	}
	return DedupeDocumentReferences(references)
}

func RecentDocumentToolReferences(calls []app.ToolCall, workspaceRoot string) []DocumentContextReference {
	selectedIndex := -1
	selectedAt := time.Time{}
	for index, call := range calls {
		if !toolCallCompleted(call) || !IsDocumentContextCall(call) {
			continue
		}
		if len(documentContextPathsFromToolCall(call, workspaceRoot)) == 0 {
			continue
		}
		observedAt := call.StartedAt
		if call.CompletedAt != nil {
			observedAt = *call.CompletedAt
		}
		if selectedIndex < 0 || observedAt.After(selectedAt) || observedAt.Equal(selectedAt) && index > selectedIndex {
			selectedIndex, selectedAt = index, observedAt
		}
	}
	if selectedIndex < 0 {
		return nil
	}
	selected := calls[selectedIndex]
	paths := documentContextPathsFromToolCall(selected, workspaceRoot)
	references := make([]DocumentContextReference, 0, len(paths))
	for _, path := range paths {
		references = append(references, DocumentContextReference{
			Ref: path, Name: filepath.Base(filepath.FromSlash(path)),
			Format: DocumentFormatFromMetadata(path, ""), Source: app.DocumentSourceToolOutput, SourceID: selected.ID,
			Activity: selected.Tool, Provenance: DocumentProvenanceRecentTool, ObservedAt: selectedAt,
		})
	}
	return DedupeDocumentReferences(references)
}

func documentContextPathsFromToolCall(call app.ToolCall, workspaceRoot string) []string {
	if outputs := DocumentOutputPaths(call, workspaceRoot); len(outputs) > 0 {
		return outputs
	}
	path := NormalizeGovernedDocumentPath(firstNonEmptyString(
		strings.TrimSpace(stringValue(call.Arguments["path"])),
		ToolResultDocumentPath(call.Result),
	))
	if path == "" {
		return nil
	}
	return []string{path}
}

func IsDocumentContextCall(call app.ToolCall) bool {
	if call.Capability == app.ToolCapabilityDocumentRead || call.Capability == app.ToolCapabilityDocumentEdit {
		return true
	}
	tool := strings.TrimSpace(call.Tool)
	return tool == toolspec.FilesRead || tool == toolspec.ImagesInspect || tool == toolspec.PDFExtractText ||
		tool == toolspec.PDFTransform || tool == toolspec.TextReplaceText || isDocumentContextTool(tool)
}

func RecentDocumentMessageReferences(messages []app.Message) []DocumentContextReference {
	return RecentDocumentMessageResolution(messages).References
}

// A missing or trimmed member makes the whole latest group incomplete. Keep
// that boundary even when it carries no surviving file metadata.
func RecentDocumentMessageResolution(messages []app.Message) DocumentContextResolution {
	selectedIndex := -1
	selectedAt := time.Time{}
	var selected app.Message
	for index, message := range messages {
		if (strings.TrimSpace(message.Role) != "user" && strings.TrimSpace(message.Role) != "assistant") || (len(message.Attachments) == 0 && !message.FilesUnavailable) {
			continue
		}
		if message.Role == "assistant" {
			found := message.FilesUnavailable
			for _, a := range message.Attachments {
				if a.Source == "conversation_result" {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if selectedIndex < 0 || message.CreatedAt.After(selectedAt) || message.CreatedAt.Equal(selectedAt) && index > selectedIndex {
			selectedIndex, selectedAt, selected = index, message.CreatedAt, message
		}
	}
	if selectedIndex < 0 {
		return DocumentContextResolution{}
	}
	if selected.FilesUnavailable {
		return DocumentContextResolution{Unavailable: true}
	}
	references := make([]DocumentContextReference, 0, len(selected.Attachments))
	for _, attachment := range selected.Attachments {
		if selected.Role == "assistant" && attachment.Source != "conversation_result" {
			continue
		}
		references = append(references, DocumentReferenceFromMessageAttachment(selected, attachment))
	}
	return DocumentContextResolution{References: DedupeDocumentReferences(references)}
}

func DocumentReferenceFromMessageAttachment(message app.Message, attachment app.MessageAttachment) DocumentContextReference {
	source := app.DocumentSourceAttachment
	if attachment.Source == "conversation_result" || attachment.Source == "conversation_attachment" {
		source = attachment.Source
	}
	return DocumentContextReference{HandleID: attachment.ArtifactID, SHA256: attachment.SHA256, Size: attachment.Bytes, Ref: attachment.RelPath, Name: attachment.Name, ContentType: attachment.ContentType,
		Format: DocumentFormatFromMetadata(attachment.Name, attachment.ContentType), Source: source,
		SourceID: message.ID, Activity: app.DocumentActivityAttached, Provenance: DocumentProvenanceRecentMessage, ObservedAt: message.CreatedAt}
}

func DedupeDocumentReferences(references []DocumentContextReference) []DocumentContextReference {
	seen := make(map[string]bool, len(references))
	out := make([]DocumentContextReference, 0, len(references))
	for _, reference := range references {
		reference.Ref = strings.TrimSpace(filepath.ToSlash(reference.Ref))
		if reference.Ref == "" || seen[reference.Ref] {
			continue
		}
		seen[reference.Ref] = true
		out = append(out, reference)
	}
	return out
}

func DocumentReferencesObservedAt(references []DocumentContextReference) time.Time {
	latest := time.Time{}
	for _, reference := range references {
		if reference.ObservedAt.After(latest) {
			latest = reference.ObservedAt
		}
	}
	return latest
}
