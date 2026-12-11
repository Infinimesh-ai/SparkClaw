package app

// ClarificationBinding is what a clarification record is signed against.
type ClarificationBinding struct {
	OwnerID        string `json:"owner_id"`
	ClientID       string `json:"client_id"`
	InstallationID string `json:"installation_id"`
	ConversationID string `json:"conversation_id"`
}

// ClarificationOption is one numbered choice of a clarification record.
type ClarificationOption struct {
	Number        int    `json:"n"`
	Kind          string `json:"kind"`
	CandidateID   string `json:"candidate_id,omitempty"`
	FileID        string `json:"file_id,omitempty"`
	DeliveryMode  string `json:"delivery_mode,omitempty"`
	BindingSHA256 string `json:"binding_sha256"`
}

// ClarificationRecord is a signed, content-free owner selection; package
// clarification signs and verifies it.
type ClarificationRecord struct {
	SchemaVersion       int                   `json:"schema_version"`
	ID                  string                `json:"id"`
	RequestID           string                `json:"request_id"`
	SourceMessageID     string                `json:"source_message_id"`
	SourceTextSHA256    string                `json:"source_text_sha256"`
	ContextSHA256       string                `json:"context_sha256"`
	PromptSHA256        string                `json:"prompt_sha256"`
	IssuedAt            string                `json:"issued_at"`
	ExpiresAt           string                `json:"expires_at"`
	GraphRevision       string                `json:"graph_revision"`
	CatalogRevision     string                `json:"catalog_revision"`
	CalibrationRevision string                `json:"calibration_revision"`
	Options             []ClarificationOption `json:"options"`
	MAC                 string                `json:"mac,omitempty"`
}
