package documents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// ResolveExternalMCPDocumentContext only projects locators supplied in the
// current request: the paths it names and its resources. Recent-record and
// artifact lookup would disclose workspace names before the external AI's
// data-access request is approved.
func ResolveExternalMCPDocumentContext(paths []string, resources []app.MessagePart) DocumentContextResolution {
	if len(paths) > 0 {
		references := make([]DocumentContextReference, 0, len(paths))
		for _, path := range paths {
			references = append(references, DocumentContextReference{
				Ref: path, Name: filepath.Base(filepath.FromSlash(path)), Provenance: DocumentProvenanceExplicitCurrent,
			})
		}
		return DocumentContextResolution{References: DedupeDocumentReferences(references)}
	}
	return DocumentContextResolution{References: DocumentReferencesFromMessageParts(resources)}
}

// ResolveDocumentContext resolves the documents a request refers to: the
// paths it names, else its current resources, else the most recent of the
// session's records, recent tool calls and recent messages.
func ResolveDocumentContext(ctx context.Context, host workflowprofile.DocumentRecordHost, request workflowprofile.DocumentContextRequest) (DocumentContextResolution, error) {
	sessionID, resources := request.SessionID, request.Resources
	if paths := request.Paths; len(paths) > 0 {
		workspaceRoot, err := host.SessionWorkspaceRoot(ctx, sessionID)
		if err != nil {
			return DocumentContextResolution{}, err
		}
		references := make([]DocumentContextReference, 0, len(paths))
		for _, path := range paths {
			path = WorkspaceDocumentPath(workspaceRoot, path)
			// Current-turn files win; otherwise explicit names may select any
			// admitted conversation handle, even outside the recent window.
			name := filepath.Base(filepath.FromSlash(path))
			var matches []DocumentContextReference
			for _, ref := range DocumentReferencesFromMessageParts(resources) {
				if ref.Name == name {
					matches = append(matches, ref)
				}
			}
			if len(matches) == 0 {
				for _, message := range request.MessageCandidates {
					for _, attachment := range message.Attachments {
						if attachment.Name == name && (attachment.Source == "conversation_attachment" || attachment.Source == "conversation_result") {
							if message.FilesUnavailable {
								return DocumentContextResolution{Unavailable: true}, nil
							}
							matches = append(matches, DocumentReferenceFromMessageAttachment(message, attachment))
						}
					}
				}
			}
			if len(matches) > 0 {
				references = append(references, matches...)
				continue
			}
			if localRel, reason, err := findDriveDocument(ctx, host, workspaceRoot, path); err != nil {
				return DocumentContextResolution{}, err
			} else if reason != "" {
				return DocumentContextResolution{Unavailable: true, UnavailableReason: reason}, nil
			} else if localRel != "" {
				path = localRel
			}
			reference := DocumentContextReference{
				Ref: path, Name: filepath.Base(filepath.FromSlash(path)), Provenance: DocumentProvenanceExplicitCurrent,
			}
			record, ok, err := documentRecordByPath(ctx, host, sessionID, path)
			if err != nil {
				return DocumentContextResolution{}, err
			}
			if ok {
				reference = DocumentReferenceFromRecord(record, DocumentProvenanceExplicitCurrent)
			}
			references = append(references, reference)
		}
		return DocumentContextResolution{References: DedupeDocumentReferences(references)}, nil
	}
	if references := DocumentReferencesFromMessageParts(resources); len(references) > 0 {
		for index := range references {
			record, ok, err := documentRecordByPath(ctx, host, sessionID, references[index].Ref)
			if err != nil {
				return DocumentContextResolution{}, err
			}
			if ok {
				current := references[index]
				references[index] = DocumentReferenceFromRecord(record, DocumentProvenanceCurrentResource)
				references[index].HandleID, references[index].SHA256, references[index].Size = current.HandleID, current.SHA256, current.Size
			}
		}
		return DocumentContextResolution{References: references}, nil
	}
	messageResolution := RecentDocumentMessageResolution(request.RecentMessages)
	if messageResolution.Unavailable {
		return messageResolution, nil
	}
	if host.DocumentRecords() == nil {
		return messageResolution, nil
	}
	workspaceRoot, err := host.SessionWorkspaceRoot(ctx, sessionID)
	if err != nil {
		return DocumentContextResolution{}, err
	}
	records, err := host.DocumentRecords().ListDocumentRecords(ctx, "", sessionID, 100)
	if err != nil {
		return DocumentContextResolution{}, err
	}
	if references := RecentDocumentRecordReferences(records, workspaceRoot); len(references) > 0 {
		return DocumentContextResolution{References: references}, nil
	}

	toolReferences := RecentDocumentToolReferences(request.RecentToolCalls, workspaceRoot)
	messageReferences := messageResolution.References
	switch {
	case len(toolReferences) == 0:
		return DocumentContextResolution{References: messageReferences}, nil
	case len(messageReferences) == 0:
		return DocumentContextResolution{References: toolReferences}, nil
	case DocumentReferencesObservedAt(messageReferences).After(DocumentReferencesObservedAt(toolReferences)):
		return DocumentContextResolution{References: messageReferences}, nil
	default:
		return DocumentContextResolution{References: toolReferences}, nil
	}
}

// findDriveDocument looks a named file up on the owner's NAS drive when the
// workspace does not have it. Without a drive, or for a file the workspace
// has, it returns nothing and the reference stays as named.
func findDriveDocument(ctx context.Context, host workflowprofile.DocumentRecordHost, workspaceRoot, named string) (string, string, error) {
	driveHost, ok := host.(workflowprofile.DocumentDriveHost)
	if !ok || filepath.IsAbs(named) || strings.TrimSpace(workspaceRoot) == "" {
		return "", "", nil
	}
	drive := driveHost.DocumentDrive()
	if drive == nil {
		return "", "", nil
	}
	if info, err := os.Stat(filepath.Join(workspaceRoot, filepath.FromSlash(named))); err == nil && info.Mode().IsRegular() {
		return "", "", nil
	}
	return drive.FindDocument(ctx, workspaceRoot, named)
}

// WorkspaceDocumentPath returns the longest suffix of a non-ASCII path
// candidate that names a regular file under root, dropping words written
// directly before the file name. Other candidates are returned unchanged.
func WorkspaceDocumentPath(root, path string) string {
	if strings.TrimSpace(root) == "" || strings.IndexFunc(path, func(r rune) bool { return r > unicode.MaxASCII }) < 0 {
		return path
	}
	for offset := range path {
		candidate := path[offset:]
		if info, err := os.Stat(filepath.Join(root, candidate)); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return path
}
