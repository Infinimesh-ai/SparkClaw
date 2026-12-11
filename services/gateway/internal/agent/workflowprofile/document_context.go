package workflowprofile

import "time"

// The document context of a request: the documents a request refers to,
// resolved from the current turn, the session's document records and the
// recent conversation. Intent routing, clarification and the routing prompt
// read it; the documents domain resolves it.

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
// Unavailable marks a context whose files are no longer available.
type DocumentContextResolution struct {
	References  []DocumentContextReference
	Unavailable bool
}
