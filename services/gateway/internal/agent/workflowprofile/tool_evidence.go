package workflowprofile

import "fmt"

// ToolEvidence is one piece of model-visible evidence a tool-result adapter
// derives from a tool output.
type ToolEvidence struct {
	Kind            string `json:"kind"`
	Text            string `json:"text"`
	Truncated       bool   `json:"truncated,omitempty"`
	Excerpt         bool   `json:"excerpt,omitempty"`
	Omitted         bool   `json:"omitted,omitempty"`
	SourceTruncated bool   `json:"source_truncated,omitempty"`
	ReadComplete    bool   `json:"read_complete,omitempty"`
}

// FormatProvisionedEvidenceSection renders one provisioned evidence slice
// with its source header.
func FormatProvisionedEvidenceSection(ref, tool string, mode EvidenceSliceMode, text string) string {
	return fmt.Sprintf("source=%s tool=%s mode=%s bytes=%d\n%s", ref, tool, mode, len([]byte(text)), text)
}
