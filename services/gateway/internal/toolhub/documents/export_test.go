package documents

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/docindex"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

// Internals the documents_test hub tests reach. Those tests run the document
// tools through a real *toolhub.ToolHub, which this package cannot import.

type (
	DocumentIndexExtractor         = documentIndexExtractor
	PPTXSealedCandidateManifest    = pptxSealedCandidateManifest
	PPTXVisualCandidatePreparation = pptxVisualCandidatePreparation
)

const (
	DocumentImageSemanticSchemaName = documentImageSemanticSchemaName
	DocumentIndexProgress           = documentIndexProgress
	DocumentSummaryMaxUnits         = documentSummaryMaxUnits
	IndexMaxPackageEntryBytes       = indexMaxPackageEntryBytes
	PPTXEditTimeoutMS               = pptxEditTimeoutMS
	PPTXSealedCandidateNamespace    = pptxSealedCandidateNamespace
	PPTXSealedCandidateTTL          = pptxSealedCandidateTTL
)

var (
	DocumentPythonBinary            = documentPythonBinary
	DocumentNodeBinary              = documentNodeBinary
	DocumentAnyMap                  = documentAnyMap
	DocumentAnySlice                = documentAnySlice
	DocumentImageSemanticOptions    = documentImageSemanticOptions
	ParseDocumentImageSemantic      = parseDocumentImageSemantic
	ScopedSummaryParts              = scopedSummaryParts
	ScopedSummaryViewParts          = scopedSummaryViewParts
	ScopedSummaryNodeBundles        = scopedSummaryNodeBundles
	SelectedSourceLocationRelations = selectedSourceLocationRelations
	SourceLocationRelations         = sourceLocationRelations
	SourceLocations                 = sourceLocations
	SummarySourceLocations          = summarySourceLocations
	SplitSummaryText                = splitSummaryText
	PPTXAdapterScript               = pptxAdapterScript
	PPTXToolDefinitions             = pptxToolDefinitions
	RunPythonAdapter                = runPythonAdapter
	RunSubprocessAdapter            = runSubprocessAdapter
	ValidatePPTXEditArguments       = validatePPTXEditArguments
	WrapPPTXToolError               = wrapPPTXToolError
	PPTXCandidatePreparationTimeout = pptxCandidatePreparationTimeout
	PPTXSealedCandidateKey          = pptxSealedCandidateKey
	PPTXVisualQASelection           = pptxVisualQASelection
	RunPPTXSlideModule              = runPPTXSlideModule
	SourceHash                      = sourceHash
)

func EnsureDocumentIndex(host Host, ctx context.Context, path string) (*docindex.Index, document.Metadata, error) {
	return hub{host}.ensureDocumentIndex(ctx, path)
}

func RecognizeDocumentPages(host Host, ctx context.Context, metadata document.Metadata, index *docindex.Index, pages []int) (*docindex.Index, []int, error) {
	return hub{host}.recognizeDocumentPages(ctx, metadata, index, pages)
}

func LargeDocumentRead(host Host, ctx context.Context, path string, readErr error) (map[string]any, error) {
	return hub{host}.largeDocumentRead(ctx, path, readErr)
}

func DocumentReadRange(host Host, ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	return hub{host}.documentReadRange(ctx, args, sessionID, runID)
}

func PreparePPTXVisualCandidate(host Host, ctx context.Context, candidatePath, operation, jobDir, sessionID, runID string, selectedSlides []int, changedShapeIndexes map[int][]int, changedAllSlides []int) (PPTXVisualCandidatePreparation, error) {
	return hub{host}.preparePPTXVisualCandidate(ctx, candidatePath, operation, jobDir, sessionID, runID, selectedSlides, changedShapeIndexes, changedAllSlides)
}
