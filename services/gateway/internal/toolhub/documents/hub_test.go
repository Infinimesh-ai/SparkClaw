package documents_test

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents"
)

// The documents_test tests run the document tools through a real
// *toolhub.ToolHub, the Host the package serves. These names keep the tests
// as they read when they lived in package toolhub.

type (
	ToolHub                    = toolhub.ToolHub
	Repository                 = toolhub.Repository
	Result                     = toolhub.Result
	PPTXSealedCandidateBinding = toolhub.PPTXSealedCandidateBinding

	documentIndexExtractor         = documents.DocumentIndexExtractor
	pptxSealedCandidateManifest    = documents.PPTXSealedCandidateManifest
	pptxVisualCandidatePreparation = documents.PPTXVisualCandidatePreparation
)

const (
	documentImageSemanticSchemaName = documents.DocumentImageSemanticSchemaName
	documentIndexProgress           = documents.DocumentIndexProgress
	documentSummaryMaxUnits         = documents.DocumentSummaryMaxUnits
	indexMaxPackageEntryBytes       = documents.IndexMaxPackageEntryBytes
	pptxEditTimeoutMS               = documents.PPTXEditTimeoutMS
	pptxSealedCandidateNamespace    = documents.PPTXSealedCandidateNamespace
	pptxSealedCandidateTTL          = documents.PPTXSealedCandidateTTL
)

var (
	New                                 = toolhub.New
	WithProgressReporter                = toolhub.WithProgressReporter
	AttachPPTXSealedCandidate           = toolhub.AttachPPTXSealedCandidate
	ValidatePPTXSealedApprovalArguments = toolhub.ValidatePPTXSealedApprovalArguments

	stringArg = core.StringArg
	intArg    = core.IntArg
	boolArg   = core.BoolArg

	testSaveRun          = storetest.SaveRun
	testGetRun           = storetest.GetRun
	testListModelCalls   = storetest.ListModelCalls
	testSaveToolCall     = storetest.SaveToolCall
	testGetToolCall      = storetest.GetToolCall
	testListToolCalls    = storetest.ListToolCalls
	mustToolHubListAudit = storetest.MustListAudit

	documentPythonBinary            = documents.DocumentPythonBinary
	documentNodeBinary              = documents.DocumentNodeBinary
	documentAnyMap                  = documents.DocumentAnyMap
	documentAnySlice                = documents.DocumentAnySlice
	documentImageSemanticOptions    = documents.DocumentImageSemanticOptions
	parseDocumentImageSemantic      = documents.ParseDocumentImageSemantic
	scopedSummaryParts              = documents.ScopedSummaryParts
	scopedSummaryViewParts          = documents.ScopedSummaryViewParts
	scopedSummaryNodeBundles        = documents.ScopedSummaryNodeBundles
	selectedSourceLocationRelations = documents.SelectedSourceLocationRelations
	sourceLocationRelations         = documents.SourceLocationRelations
	sourceLocations                 = documents.SourceLocations
	summarySourceLocations          = documents.SummarySourceLocations
	splitSummaryText                = documents.SplitSummaryText
	pptxAdapterScript               = documents.PPTXAdapterScript
	pptxToolDefinitions             = documents.PPTXToolDefinitions
	runPythonAdapter                = documents.RunPythonAdapter
	runSubprocessAdapter            = documents.RunSubprocessAdapter
	validatePPTXEditArguments       = documents.ValidatePPTXEditArguments
	wrapPPTXToolError               = documents.WrapPPTXToolError
	pptxCandidatePreparationTimeout = documents.PPTXCandidatePreparationTimeout
	pptxSealedCandidateKey          = documents.PPTXSealedCandidateKey
	pptxVisualQASelection           = documents.PPTXVisualQASelection
	runPPTXSlideModule              = documents.RunPPTXSlideModule
	sourceHash                      = documents.SourceHash

	ensureDocumentIndex        = documents.EnsureDocumentIndex
	recognizeDocumentPages     = documents.RecognizeDocumentPages
	largeDocumentRead          = documents.LargeDocumentRead
	documentReadRange          = documents.DocumentReadRange
	preparePPTXVisualCandidate = documents.PreparePPTXVisualCandidate
)
