package toolhub

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents"
)

// The document domain lives in toolhub/documents. These are the document
// entry points the Runtime, the gateway and mail management call on the hub.
// They stay here because the sealed PPTX flow of the Runtime (tool planning,
// approval, manual calls) is still core code: until it moves behind a Profile
// in agent/documents, calling toolhub/documents directly would make the core
// import a domain package.

type PPTXSealedCandidateBinding = documents.PPTXSealedCandidateBinding

func PPTXPublicArguments(args map[string]any) map[string]any {
	return documents.PPTXPublicArguments(args)
}

func AttachPPTXSealedCandidate(args map[string]any, binding PPTXSealedCandidateBinding) map[string]any {
	return documents.AttachPPTXSealedCandidate(args, binding)
}

func PPTXSealedCandidateFromArguments(args map[string]any) (PPTXSealedCandidateBinding, bool, error) {
	return documents.PPTXSealedCandidateFromArguments(args)
}

func ValidatePPTXSealedApprovalArguments(callArgs, approvalArgs map[string]any) error {
	return documents.ValidatePPTXSealedApprovalArguments(callArgs, approvalArgs)
}

func CaptureDocumentOutputEvidence(ctx context.Context, root, path string) {
	documents.CaptureDocumentOutputEvidence(ctx, root, path)
}

// ExtractCommittedDocument reuses the registered deterministic readers. The
// caller must authorize and verify the committed source before calling. It
// performs no model enrichment, editing, tool selection or external delivery.
func (h *ToolHub) ExtractCommittedDocument(ctx context.Context, path string, maxBytes int) (document.ReadResult, error) {
	return documents.ExtractCommittedDocument(ctx, h.documentHost(), path, maxBytes)
}

// PrebuildDocumentIndex queues a background, text-only index build for an
// uploaded document (docs/large-document-context-design.md section 4.3).
func (h *ToolHub) PrebuildDocumentIndex(path string) {
	documents.PrebuildDocumentIndex(h.documentHost(), path)
}

func (h *ToolHub) IsPPTXMutationTool(name string, args map[string]any) bool {
	return documents.IsPPTXMutationTool(name, args)
}

func (h *ToolHub) HasPPTXSealedCandidateArguments(args map[string]any) bool {
	return documents.HasPPTXSealedCandidateArguments(args)
}

func (h *ToolHub) PreparePPTXCandidate(ctx context.Context, name string, args map[string]any, sessionID, runID string) (PPTXSealedCandidateBinding, error) {
	return documents.PreparePPTXCandidate(ctx, h.documentHost(), name, args, sessionID, runID)
}

func (h *ToolHub) PublishSealedPPTXCandidate(ctx context.Context, name string, args map[string]any, sessionID, runID string) (Result, error) {
	return documents.PublishSealedPPTXCandidate(ctx, h.documentHost(), name, args, sessionID, runID)
}

func (h *ToolHub) DiscardSealedPPTXCandidate(ctx context.Context, name string, args map[string]any, sessionID, runID string) error {
	return documents.DiscardSealedPPTXCandidate(ctx, h.documentHost(), name, args, sessionID, runID)
}

func (h *ToolHub) SweepExpiredPPTXSealedCandidates(ctx context.Context, startAfter string, limit int) (documents.PPTXSealedSweepResult, error) {
	return documents.SweepExpiredPPTXSealedCandidates(ctx, h.documentHost(), startAfter, limit)
}

func (h *ToolHub) PPTXSealedCandidateWarningSummary(ctx context.Context, args map[string]any) (string, error) {
	return documents.PPTXSealedCandidateWarningSummary(ctx, h.documentHost(), args)
}
