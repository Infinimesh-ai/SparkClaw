package workflowprofile

import (
	"context"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The document context of a request: the documents a request refers to,
// resolved from the current turn, the session's document records and the
// recent conversation. Intent routing, clarification and the routing prompt
// read it; the documents domain resolves it.

// The resource kinds of document retrieval outcomes: an outline, a search
// result and a read range of one document.
const (
	DocumentOutlineResourceKind = "document_outline"
	DocumentSearchResourceKind  = "document_search"
	DocumentRangeResourceKind   = "document_range"
)

// The provenance of a document reference.
const (
	DocumentProvenanceExplicitCurrent = "explicit_current"
	DocumentProvenanceCurrentResource = "current_resource"
	DocumentProvenanceDocumentRecord  = "document_record"
	DocumentProvenanceRecentTool      = "recent_tool"
	DocumentProvenanceRecentMessage   = "recent_message"
)

// DocumentContextReference is one document a request may refer to.
type DocumentContextReference struct {
	HandleID         string
	SHA256           string
	Size             int
	DocumentID       string
	ParentDocumentID string
	Ref              string
	Name             string
	ContentType      string
	Format           string
	Source           string
	SourceID         string
	Activity         string
	Provenance       string
	ObservedAt       time.Time
}

// DocumentContextResolution is the resolved document context of a request.
// Unavailable marks a context whose files are no longer available;
// UnavailableReason, when set, names why (for example a NAS failure).
type DocumentContextResolution struct {
	References        []DocumentContextReference
	Unavailable       bool
	UnavailableReason string
}

// UnavailableRouteReason is the route reason for an unavailable context.
func (r DocumentContextResolution) UnavailableRouteReason() string {
	if r.UnavailableReason != "" {
		return r.UnavailableReason
	}
	return "conversation_file_unavailable"
}

// DocumentDrive finds documents the owner names on their NAS file drive and
// copies them into the workspace. See docs/nas-drive-design.md.
type DocumentDrive interface {
	// FindDocument copies the drive file a filename token names into
	// workspaceRoot and returns its workspace-relative path. An empty path
	// and reason mean the drive has no such file; a reason (a route reason
	// such as nas_unavailable) means the lookup failed.
	FindDocument(ctx context.Context, workspaceRoot, token string) (localRel, reason string, err error)
}

// DocumentDriveHost is a host that may have a NAS file drive. DocumentDrive
// is nil when no drive is configured.
type DocumentDriveHost interface {
	DocumentDrive() DocumentDrive
}

// DocumentRecordStore is the store of the documents a session touched.
type DocumentRecordStore interface {
	SaveDocumentRecord(ctx context.Context, record app.DocumentRecord) (app.DocumentRecord, error)
	GetDocumentRecord(ctx context.Context, id string) (app.DocumentRecord, bool, error)
	ListDocumentRecords(ctx context.Context, ownerID, sessionID string, limit int) ([]app.DocumentRecord, error)
}

// DocumentRecordHost is the part of the agent Runtime that records the
// documents a session touches and resolves a request's document context.
// The agent Runtime implements it.
type DocumentRecordHost interface {
	// DocumentRecords is nil when the Runtime has no store.
	DocumentRecords() DocumentRecordStore
	// SessionOwnerID is the owner of a session, or the default owner.
	SessionOwnerID(ctx context.Context, sessionID string) (string, error)
	// SessionWorkspaceRoot is the workspace root of a session, or the
	// configured default root.
	SessionWorkspaceRoot(ctx context.Context, sessionID string) (string, error)
	// DefaultWorkspaceRoot is the configured default workspace root, or
	// empty when the Runtime has no tool hub.
	DefaultWorkspaceRoot() string
}

// DocumentContextRequest is what the document context of one request is
// resolved from.
type DocumentContextRequest struct {
	SessionID string
	// Paths are the document paths the request text names, in order.
	Paths []string
	// Resources are the current turn's resources.
	Resources []app.MessagePart
	// MessageCandidates are the conversation messages whose files a named
	// path may select.
	MessageCandidates []app.Message
	// RecentMessages are the selected recent messages.
	RecentMessages []app.Message
	// RecentToolCalls are the candidate tool calls, most recent first.
	RecentToolCalls []app.ToolCall
}
