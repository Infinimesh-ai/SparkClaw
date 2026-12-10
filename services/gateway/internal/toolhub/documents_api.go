package toolhub

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents/pptxvisual"
)

// The document domain lives in toolhub/documents. The hub implements its Host
// and keeps the document entry points the Runtime and the gateway call.

type (
	PPTXSealedCandidateBinding = documents.PPTXSealedCandidateBinding
	PPTXSealedSweepResult      = documents.PPTXSealedSweepResult
)

const PPTXSealedCandidateArgument = documents.PPTXSealedCandidateArgument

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

func (h *ToolHub) SweepExpiredPPTXSealedCandidates(ctx context.Context, startAfter string, limit int) (PPTXSealedSweepResult, error) {
	return documents.SweepExpiredPPTXSealedCandidates(ctx, h.documentHost(), startAfter, limit)
}

func (h *ToolHub) PPTXSealedCandidateWarningSummary(ctx context.Context, args map[string]any) (string, error) {
	return documents.PPTXSealedCandidateWarningSummary(ctx, h.documentHost(), args)
}

// documentHost is h as a documents.Host: nil on a nil hub, so the document
// code's unavailable-hub checks see it.
func (h *ToolHub) documentHost() documents.Host {
	if h == nil {
		return nil
	}
	return h
}

// Documents is the hub's document service (documents.Host).
func (h *ToolHub) Documents() *documents.Service {
	return h.documents
}

// Models is the hub's model router (documents.Host).
func (h *ToolHub) Models() modelrouter.Router {
	return h.models
}

// ResolveReadPath resolves a readable workspace path (documents.Host).
func (h *ToolHub) ResolveReadPath(ctx context.Context, path string) (string, error) {
	return h.resolveReadPath(ctx, path)
}

// ResolvePath resolves a writable workspace path (documents.Host).
func (h *ToolHub) ResolvePath(path string) (string, error) {
	return h.resolvePath(path)
}

// ForSession is the hub scoped to a session's workspace (documents.Host).
func (h *ToolHub) ForSession(ctx context.Context, sessionID string) (documents.Host, error) {
	scoped, err := h.forSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return scoped, nil
}

// WithPPTXVisualQA replaces the PPTX visual QA runner of the hub's document
// service.
func (h *ToolHub) WithPPTXVisualQA(runner pptxvisual.PPTXVisualQARunner) *ToolHub {
	h.documents.SetPPTXVisualQA(runner)
	return h
}
