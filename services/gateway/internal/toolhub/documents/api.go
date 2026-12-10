package documents

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

// The document entry points the hub exposes to the Runtime and the gateway.
// Each runs against host, the hub the caller holds.

// ExtractCommittedDocument reads a committed document with the registered
// deterministic readers and no model enrichment.
func ExtractCommittedDocument(ctx context.Context, host Host, path string, maxBytes int) (document.ReadResult, error) {
	return hub{host}.ExtractCommittedDocument(ctx, path, maxBytes)
}

// PrebuildDocumentIndex queues a background, text-only index build for an
// uploaded document.
func PrebuildDocumentIndex(host Host, path string) {
	hub{host}.PrebuildDocumentIndex(path)
}

// IsPPTXMutationTool reports whether a call is a governed PPTX mutation.
func IsPPTXMutationTool(name string, args map[string]any) bool {
	return hub{}.IsPPTXMutationTool(name, args)
}

// HasPPTXSealedCandidateArguments reports whether args carry a sealed candidate.
func HasPPTXSealedCandidateArguments(args map[string]any) bool {
	return hub{}.HasPPTXSealedCandidateArguments(args)
}

// PreparePPTXCandidate runs a governed PPTX mutation into a sealed candidate.
func PreparePPTXCandidate(ctx context.Context, host Host, name string, args map[string]any, sessionID, runID string) (PPTXSealedCandidateBinding, error) {
	return hub{host}.PreparePPTXCandidate(ctx, name, args, sessionID, runID)
}

// PublishSealedPPTXCandidate publishes an approved sealed candidate.
func PublishSealedPPTXCandidate(ctx context.Context, host Host, name string, args map[string]any, sessionID, runID string) (Result, error) {
	return hub{host}.PublishSealedPPTXCandidate(ctx, name, args, sessionID, runID)
}

// DiscardSealedPPTXCandidate deletes a sealed candidate that will not publish.
func DiscardSealedPPTXCandidate(ctx context.Context, host Host, name string, args map[string]any, sessionID, runID string) error {
	return hub{host}.DiscardSealedPPTXCandidate(ctx, name, args, sessionID, runID)
}

// SweepExpiredPPTXSealedCandidates deletes expired sealed candidates.
func SweepExpiredPPTXSealedCandidates(ctx context.Context, host Host, startAfter string, limit int) (PPTXSealedSweepResult, error) {
	return hub{host}.SweepExpiredPPTXSealedCandidates(ctx, startAfter, limit)
}

// PPTXSealedCandidateWarningSummary is the visual warning summary of a sealed
// candidate.
func PPTXSealedCandidateWarningSummary(ctx context.Context, host Host, args map[string]any) (string, error) {
	return hub{host}.PPTXSealedCandidateWarningSummary(ctx, args)
}

// RunNodeAdapter runs one embedded Node adapter script on a JSON request.
func RunNodeAdapter(ctx context.Context, script string, request map[string]any) (map[string]any, error) {
	return runNodeAdapter(ctx, script, request)
}

// ValidatePDFTransformArguments checks the cross-field rules of pdf.transform
// that its schema cannot express.
func ValidatePDFTransformArguments(args map[string]any) error {
	return validatePDFTransformArguments(args)
}
