package agent

import (
	"context"
	"path/filepath"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// resolveExternalMCPDocumentContext only projects locators supplied in the
// current request. Recent-record and artifact lookup would disclose workspace
// names before the external AI's data-access request is approved.
func resolveExternalMCPDocumentContext(content string, resources []app.MessagePart) documentworkflow.DocumentContextResolution {
	if paths := documentRoutePaths(content); len(paths) > 0 {
		references := make([]documentworkflow.DocumentContextReference, 0, len(paths))
		for _, path := range paths {
			references = append(references, documentworkflow.DocumentContextReference{
				Ref: path, Name: filepath.Base(filepath.FromSlash(path)), Provenance: documentworkflow.DocumentProvenanceExplicitCurrent,
			})
		}
		return documentworkflow.DocumentContextResolution{References: documentworkflow.DedupeDocumentReferences(references)}
	}
	return documentworkflow.DocumentContextResolution{References: documentworkflow.DocumentReferencesFromMessageParts(resources)}
}

func (r Runtime) resolveDocumentContext(ctx context.Context, sessionID, runID, content string, resources []app.MessagePart) (documentworkflow.DocumentContextResolution, error) {
	history, err := r.routingInvocationHistory(ctx, sessionID, runID)
	if err != nil {
		return documentworkflow.DocumentContextResolution{}, err
	}
	return r.resolveDocumentContextWithHistory(ctx, sessionID, content, resources, history)
}

func (r Runtime) resolveDocumentContextWithHistory(ctx context.Context, sessionID, content string, resources []app.MessagePart, history invocationHistory) (documentworkflow.DocumentContextResolution, error) {
	if paths := documentRoutePaths(content); len(paths) > 0 {
		workspaceRoot, err := r.workspaceRootForSession(ctx, sessionID)
		if err != nil {
			return documentworkflow.DocumentContextResolution{}, err
		}
		references := make([]documentworkflow.DocumentContextReference, 0, len(paths))
		for _, path := range paths {
			path = workspaceDocumentPath(workspaceRoot, path)
			// Current-turn files win; otherwise explicit names may select any
			// admitted conversation handle, even outside the recent window.
			name := filepath.Base(filepath.FromSlash(path))
			var matches []documentworkflow.DocumentContextReference
			for _, ref := range documentworkflow.DocumentReferencesFromMessageParts(resources) {
				if ref.Name == name {
					matches = append(matches, ref)
				}
			}
			if len(matches) == 0 {
				for _, message := range history.MessageCandidates {
					for _, attachment := range message.Attachments {
						if attachment.Name == name && (attachment.Source == "conversation_attachment" || attachment.Source == "conversation_result") {
							if message.FilesUnavailable {
								return documentworkflow.DocumentContextResolution{Unavailable: true}, nil
							}
							matches = append(matches, documentworkflow.DocumentReferenceFromMessageAttachment(message, attachment))
						}
					}
				}
			}
			if len(matches) > 0 {
				references = append(references, matches...)
				continue
			}
			reference := documentworkflow.DocumentContextReference{
				Ref: path, Name: filepath.Base(filepath.FromSlash(path)), Provenance: documentworkflow.DocumentProvenanceExplicitCurrent,
			}
			record, ok, err := r.documentRecordByPath(ctx, sessionID, path)
			if err != nil {
				return documentworkflow.DocumentContextResolution{}, err
			}
			if ok {
				reference = documentworkflow.DocumentReferenceFromRecord(record, documentworkflow.DocumentProvenanceExplicitCurrent)
			}
			references = append(references, reference)
		}
		return documentworkflow.DocumentContextResolution{References: documentworkflow.DedupeDocumentReferences(references)}, nil
	}
	if references := documentworkflow.DocumentReferencesFromMessageParts(resources); len(references) > 0 {
		for index := range references {
			record, ok, err := r.documentRecordByPath(ctx, sessionID, references[index].Ref)
			if err != nil {
				return documentworkflow.DocumentContextResolution{}, err
			}
			if ok {
				current := references[index]
				references[index] = documentworkflow.DocumentReferenceFromRecord(record, documentworkflow.DocumentProvenanceCurrentResource)
				references[index].HandleID, references[index].SHA256, references[index].Size = current.HandleID, current.SHA256, current.Size
			}
		}
		return documentworkflow.DocumentContextResolution{References: references}, nil
	}
	messageResolution := documentworkflow.RecentDocumentMessageResolution(history.Selected.Messages)
	if messageResolution.Unavailable {
		return messageResolution, nil
	}
	if r.store == nil {
		return messageResolution, nil
	}
	workspaceRoot, err := r.workspaceRootForSession(ctx, sessionID)
	if err != nil {
		return documentworkflow.DocumentContextResolution{}, err
	}
	records, err := r.store.ListDocumentRecords(ctx, "", sessionID, 100)
	if err != nil {
		return documentworkflow.DocumentContextResolution{}, err
	}
	if references := documentworkflow.RecentDocumentRecordReferences(records, workspaceRoot); len(references) > 0 {
		return documentworkflow.DocumentContextResolution{References: references}, nil
	}

	toolReferences := documentworkflow.RecentDocumentToolReferences(reverseToolCalls(history.ToolCandidates), workspaceRoot)
	messageReferences := messageResolution.References
	switch {
	case len(toolReferences) == 0:
		return documentworkflow.DocumentContextResolution{References: messageReferences}, nil
	case len(messageReferences) == 0:
		return documentworkflow.DocumentContextResolution{References: toolReferences}, nil
	case documentworkflow.DocumentReferencesObservedAt(messageReferences).After(documentworkflow.DocumentReferencesObservedAt(toolReferences)):
		return documentworkflow.DocumentContextResolution{References: messageReferences}, nil
	default:
		return documentworkflow.DocumentContextResolution{References: toolReferences}, nil
	}
}
