package documents_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents/pptxvisual"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type scriptedPPTXVisualRepairRunner struct {
	page        pptxvisual.PPTXVisualQAPageResult
	assessCalls int
	planCalls   int
}

func (runner *scriptedPPTXVisualRepairRunner) Assess(_ context.Context, request pptxvisual.PPTXVisualQARequest) (pptxvisual.PPTXVisualQAResult, error) {
	raw, err := os.ReadFile(request.CandidatePath)
	if err != nil {
		return pptxvisual.PPTXVisualQAResult{}, err
	}
	candidateSHA := pptxvisual.PPTXBytesSHA256(raw)
	runner.assessCalls++
	page := runner.page
	page.Diagnostics.CandidateSHA256 = candidateSHA
	page.Raster.PNGSHA256 = candidateSHA
	if runner.assessCalls > 1 {
		page.Diagnostics.Facts = []pptxvisual.PPTXDiagnosticFact{}
		page.Assessment.FactReviews = []pptxvisual.PPTXVisualFactReview{}
		page.Assessment.SubjectiveIssues = []pptxvisual.PPTXVisualSubjectiveIssue{}
	}
	return pptxvisual.PPTXVisualQAResult{
		SchemaVersion: pptxvisual.PPTXRenderAnalysisSchema, Status: "completed", CandidateSHA256: candidateSHA,
		PDFSHA256: candidateSHA, SlideCount: 1, Pages: []pptxvisual.PPTXVisualQAPageResult{page},
	}, nil
}

func (runner *scriptedPPTXVisualRepairRunner) PlanRepair(_ context.Context, request pptxvisual.PPTXVisualRepairRequest) (pptxvisual.PPTXVisualRepairPlan, modelrouter.ChatResult, error) {
	runner.planCalls++
	return pptxvisual.PPTXVisualRepairPlan{
		SchemaVersion: pptxvisual.PPTXVisualRepairPlanSchema, Attempt: request.Attempt, SlideIndex: request.Page.SlideIndex,
		ResolvesDiagnosticIDs: []string{"diag-text-1-2"}, ResolvesVisualIssueIDs: []string{},
		Operations: []pptxvisual.PPTXVisualRepairOperation{{Op: "set_geometry", ShapeRef: "slide:1:shape:2", RegionMilli: []int{100, 400, 700, 300}}},
	}, modelrouter.ChatResult{}, nil
}

func TestPPTXVisualReportDerivesOnlyQualifiedRuntimeIssues(t *testing.T) {
	cfg := config.Default().Adapters.PPTXVisualQA
	cfg.Phase = "qualified_blocking"
	cfg.RepairQualifiedClasses = []string{"text_clipped"}
	cfg.RepairQualifiedOperations = []string{"set_geometry"}
	cfg.BlockingQualifiedClasses = []string{"text_clipped"}
	result := pptxvisual.PPTXVisualQAResult{
		SchemaVersion: pptxvisual.PPTXRenderAnalysisSchema, Status: "completed", CandidateSHA256: strings64("a"), PDFSHA256: strings64("b"), SlideCount: 1,
		Pages: []pptxvisual.PPTXVisualQAPageResult{{
			SlideIndex: 1,
			Diagnostics: pptxvisual.PPTXDiagnosticFacts{Facts: []pptxvisual.PPTXDiagnosticFact{
				{DiagnosticID: "diag-clip", Kind: "text_clipping", Status: "confirmed", ShapeRefs: []string{"slide:1:shape:2"}},
				{DiagnosticID: "diag-overlap", Kind: "geometry_overlap", Status: "observed", ShapeRefs: []string{"slide:1:shape:2", "slide:1:shape:3"}},
			}},
			Assessment: pptxvisual.PPTXVisualAssessment{
				FactReviews: []pptxvisual.PPTXVisualFactReview{
					{DiagnosticID: "diag-clip", SemanticEffect: "required_content_lost", ConfidenceMilli: 980},
					{DiagnosticID: "diag-overlap", SemanticEffect: "harmful_obstruction", ConfidenceMilli: 900},
				},
				SubjectiveIssues: []pptxvisual.PPTXVisualSubjectiveIssue{{VisualIssueID: "visual-1", Type: "weak_hierarchy", ConfidenceMilli: 800, RegionMilli: []int{0, 0, 1000, 1000}}},
			},
		}},
	}
	report := pptxvisual.BuildPPTXVisualReport(result, cfg)
	if len(report.Issues) != 2 || report.Issues[0].Class != "text_clipped" || !report.Issues[0].RepairQualified || !report.Issues[0].BlockingQualified || report.Issues[1].Class != "weak_hierarchy" || report.Issues[1].RepairQualified || report.Issues[1].BlockingQualified {
		t.Fatalf("unexpected typed PPTX visual issues: %#v", report.Issues)
	}
	decision := pptxvisual.ApplyPPTXVisualPolicy(report, cfg)
	if len(decision.Repairable) != 1 || len(decision.Blocking) != 1 || len(decision.Warnings) != 2 || decision.Failure != "" {
		t.Fatalf("unexpected qualified blocking decision: %#v", decision)
	}
	cfg.Phase = "shadow"
	decision = pptxvisual.ApplyPPTXVisualPolicy(report, cfg)
	if len(decision.Repairable)+len(decision.Blocking)+len(decision.Warnings) != 0 {
		t.Fatalf("shadow policy changed production behavior: %#v", decision)
	}
}

func TestPPTXVisualPolicyFailsClosedOnlyWhenQualifiedDiagnosticIsRequired(t *testing.T) {
	report := pptxvisual.PPTXVisualReport{
		SchemaVersion: pptxvisual.PPTXVisualReportSchema, Status: "completed",
		Unavailable: []pptxvisual.PPTXVisualUnavailableProof{{SlideIndex: 2, Class: "text_clipped", DiagnosticID: "diag-2"}},
	}
	cfg := config.Default().Adapters.PPTXVisualQA
	cfg.Phase = "warning"
	cfg.RepairQualifiedClasses = []string{"text_clipped"}
	cfg.RepairQualifiedOperations = []string{"set_geometry"}
	cfg.BlockingQualifiedClasses = []string{"text_clipped"}
	if decision := pptxvisual.ApplyPPTXVisualPolicy(report, cfg); decision.Failure != "" {
		t.Fatalf("warning phase failed closed on unavailable evidence: %#v", decision)
	}
	cfg.Phase = "qualified_blocking"
	if decision := pptxvisual.ApplyPPTXVisualPolicy(report, cfg); decision.Failure != app.ToolErrorPPTXRenderDiagnosticUnavailable {
		t.Fatalf("qualified blocking phase did not fail closed: %#v", decision)
	}
	cfg.BlockingQualifiedClasses = []string{}
	if decision := pptxvisual.ApplyPPTXVisualPolicy(report, cfg); decision.Failure != "" {
		t.Fatalf("unqualified diagnostic class affected blocking: %#v", decision)
	}
}

func TestPPTXVisualWarningSummaryAppearsOnlyOutsideShadow(t *testing.T) {
	report := pptxvisual.PPTXVisualReport{Issues: []pptxvisual.PPTXVisualRuntimeIssue{
		{SlideIndex: 4, Class: "weak_hierarchy"},
		{SlideIndex: 2, Class: "text_clipped"},
		{SlideIndex: 2, Class: "text_clipped"},
	}}
	cfg := config.Default().Adapters.PPTXVisualQA
	cfg.Phase = "shadow"
	if summary := pptxvisual.PPTXVisualWarningSummary(report, cfg); summary != "" {
		t.Fatalf("shadow phase exposed a warning summary: %q", summary)
	}
	cfg.Phase = "warning"
	summary := pptxvisual.PPTXVisualWarningSummary(report, cfg)
	if summary != "Final-render review warning on slide(s) 2,4: text_clipped, weak_hierarchy." {
		t.Fatalf("unexpected PPTX warning summary: %q", summary)
	}
}

func TestPPTXVisualControllerAppliesOneQualifiedRepairAndRechecksPixels(t *testing.T) {
	root := t.TempDir()
	writeSingleSlidePptxFixture(t, root, "candidate.pptx")
	candidatePath := filepath.Join(root, "candidate.pptx")
	pdfPath := filepath.Join(root, "candidate.pdf")
	writePPTXVisualQAPDFFixture(t, pdfPath, 960, 720)
	candidateSHA, err := pptxvisual.PPTXVisualFileSHA256(t.Context(), candidatePath)
	if err != nil {
		t.Fatal(err)
	}
	analysisDir := t.TempDir()
	service := pptxvisual.NewPPTXVisualQAService(testPPTXVisualQAConfig("http://127.0.0.1"), nil, runPPTXSlideModule)
	analysis, err := service.AnalyzeRender(t.Context(), pptxvisual.PPTXVisualQARequest{
		CandidatePath: candidatePath, Operation: "update_slide", SlideIndexes: []int{1}, ChangedShapeIndexes: map[int][]int{1: {2}},
	}, candidateSHA, pdfPath, analysisDir)
	if err != nil {
		t.Fatal(err)
	}
	page := analysis.Pages[0]
	runner := &scriptedPPTXVisualRepairRunner{page: pptxvisual.PPTXVisualQAPageResult{
		SlideIndex: 1, Raster: page.Raster, Structure: page.Structure, Targets: page.Targets,
		Diagnostics: pptxvisual.PPTXDiagnosticFacts{
			SchemaVersion: pptxvisual.PPTXDiagnosticFactsSchema, CandidateSHA256: candidateSHA, SlideIndex: 1, CoordinateSpace: "region_milli",
			Facts: []pptxvisual.PPTXDiagnosticFact{{DiagnosticID: "diag-text-1-2", Kind: "text_clipping", Status: "confirmed", ShapeRefs: []string{"slide:1:shape:2"}}},
		},
		Assessment: pptxvisual.PPTXVisualAssessment{
			SchemaVersion: pptxvisual.PPTXVisualAssessmentSchema, SlideIndex: 1,
			FactReviews:      []pptxvisual.PPTXVisualFactReview{{DiagnosticID: "diag-text-1-2", SemanticEffect: "required_content_lost", ConfidenceMilli: 990}},
			SubjectiveIssues: []pptxvisual.PPTXVisualSubjectiveIssue{},
		},
	}}
	cfg := config.Default()
	cfg.Workspaces.DefaultRoot = root
	cfg.Workspaces.Allowlist = []string{root}
	cfg.Adapters.PPTXVisualQA.Phase = "qualified_blocking"
	cfg.Adapters.PPTXVisualQA.RepairQualifiedClasses = []string{"text_clipped"}
	cfg.Adapters.PPTXVisualQA.RepairQualifiedOperations = []string{"set_geometry"}
	cfg.Adapters.PPTXVisualQA.BlockingQualifiedClasses = []string{"text_clipped"}
	cfg.Adapters.PPTXVisualQA.MaxRepairAttempts = 2
	hub := New(cfg, store.NewMemoryStore())
	hub.WithPPTXVisualQA(runner)
	prepared, err := preparePPTXVisualCandidate(hub, t.Context(), candidatePath, "update_slide", root, "session", "run", []int{1}, map[int][]int{1: {2}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.CandidatePath == candidatePath || len(prepared.Attempts) != 2 || runner.assessCalls != 2 || runner.planCalls != 1 || len(prepared.Report.Issues) != 0 {
		t.Fatalf("qualified repair did not converge: path=%q attempts=%#v assess=%d plan=%d report=%#v", prepared.CandidatePath, prepared.Attempts, runner.assessCalls, runner.planCalls, prepared.Report)
	}
	before, err := os.ReadFile(candidatePath)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(prepared.CandidatePath)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(before, after) {
		t.Fatal("qualified visual repair did not change the candidate bytes")
	}
}

func TestClassifyPPTXVisualRepairAuthorityIsConservative(t *testing.T) {
	for _, test := range []struct {
		request string
		want    string
	}{
		{request: "Replace slide 2 title with Q3 results", want: "exact"},
		{request: "完善第二页 PPT", want: "outcome"},
		{request: "Improve slide 2 but keep the image and brand colors", want: "mixed"},
		{request: "修改第二页", want: "exact"},
	} {
		if got := pptxvisual.ClassifyPPTXVisualRepairAuthority(test.request); got != test.want {
			t.Fatalf("pptxvisual.ClassifyPPTXVisualRepairAuthority(%q) = %q, want %q", test.request, got, test.want)
		}
	}
}

// Mixed authority is the documented middle ground: issues are selected as for
// exact requests (a current-run change must participate), but the repair may
// adjust the unchanged participant of that conflict, while text rewrite stays
// reserved for outcome requests.
func TestMixedAuthoritySelectsLikeExactButMayAdjustTheUnchangedParticipant(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	page := pptxvisual.PPTXVisualQAPageResult{
		SlideIndex: 1,
		Structure: pptxvisual.PPTXVisualRepairContext{SlideIndex: 1, Shapes: []map[string]any{
			{"shape_ref": "slide:1:shape:1", "changed": false, "edit_capabilities": []any{"set_geometry", "rewrite_text"}},
			{"shape_ref": "slide:1:shape:2", "changed": true, "edit_capabilities": []any{"set_geometry", "rewrite_text"}},
			{"shape_ref": "slide:1:shape:3", "changed": false, "edit_capabilities": []any{"set_geometry"}},
		}},
		Targets: map[string]string{"slide:1:shape:1": sha, "slide:1:shape:2": sha, "slide:1:shape:3": sha},
	}
	overlap := pptxvisual.PPTXVisualRuntimeIssue{SlideIndex: 1, Class: "content_obscured", EvidenceSource: app.PPTXVisualEvidenceObjective, EvidenceID: "diag-overlap", RepairQualified: true, ShapeRefs: []string{"slide:1:shape:1", "slide:1:shape:2"}}
	untouched := pptxvisual.PPTXVisualRuntimeIssue{SlideIndex: 1, Class: "content_obscured", EvidenceSource: app.PPTXVisualEvidenceObjective, EvidenceID: "diag-untouched", RepairQualified: true, ShapeRefs: []string{"slide:1:shape:3"}}
	mixed := pptxvisual.PPTXVisualRepairAuthority{Class: "mixed"}

	selected := pptxvisual.FilterPPTXRepairIssues([]pptxvisual.PPTXVisualRuntimeIssue{overlap, untouched}, page, mixed)
	if len(selected) != 1 || selected[0].EvidenceID != "diag-overlap" {
		t.Fatalf("mixed authority selected issues without a current-run participant: %#v", selected)
	}
	request := pptxvisual.PPTXVisualRepairRequest{Attempt: 1, Operation: "update_slide", Authority: mixed, Page: page, Issues: selected}
	plan := func(op pptxvisual.PPTXVisualRepairOperation) pptxvisual.PPTXVisualRepairPlan {
		return pptxvisual.PPTXVisualRepairPlan{SchemaVersion: pptxvisual.PPTXVisualRepairPlanSchema, Attempt: 1, SlideIndex: 1, ResolvesDiagnosticIDs: []string{"diag-overlap"}, ResolvesVisualIssueIDs: []string{}, Operations: []pptxvisual.PPTXVisualRepairOperation{op}}
	}
	qualified := []string{"set_geometry", "rewrite_text"}
	if err := pptxvisual.ValidatePPTXVisualRepairPlan(plan(pptxvisual.PPTXVisualRepairOperation{Op: "set_geometry", ShapeRef: "slide:1:shape:1", RegionMilli: []int{100, 100, 400, 300}}), request, qualified); err != nil {
		t.Fatalf("mixed authority refused to move the unchanged participant of the conflict: %v", err)
	}
	if err := pptxvisual.ValidatePPTXVisualRepairPlan(plan(pptxvisual.PPTXVisualRepairOperation{Op: "rewrite_text", ShapeRef: "slide:1:shape:2", Text: "shorter"}), request, qualified); err == nil {
		t.Fatal("mixed authority accepted a text rewrite, which only outcome requests may do")
	}
	exact := request
	exact.Authority = pptxvisual.PPTXVisualRepairAuthority{Class: "exact"}
	if err := pptxvisual.ValidatePPTXVisualRepairPlan(plan(pptxvisual.PPTXVisualRepairOperation{Op: "set_geometry", ShapeRef: "slide:1:shape:1", RegionMilli: []int{100, 100, 400, 300}}), exact, qualified); err == nil {
		t.Fatal("exact authority moved a shape the current run never changed")
	}
}

func TestPPTXVisualPolicyQualificationCorpusEnforcesClassAndOperationCeilings(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "pptx_visual_policy_qualification_v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		SchemaVersion string `json:"schema_version"`
		Cases         []struct {
			ID                  string   `json:"id"`
			EvidenceSource      string   `json:"evidence_source"`
			DiagnosticKind      string   `json:"diagnostic_kind"`
			SemanticEffect      string   `json:"semantic_effect"`
			SubjectiveType      string   `json:"subjective_type"`
			ExpectedClass       string   `json:"expected_class"`
			BlockingCeiling     bool     `json:"blocking_ceiling"`
			QualifiedOperations []string `json:"qualified_operations"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	if corpus.SchemaVersion != "sparkclaw.pptx_visual_policy_qualification.v1" || len(corpus.Cases) != 13 {
		t.Fatalf("invalid PPTX visual qualification corpus: %#v", corpus)
	}
	// The corpus is a labeled input; the app table is the source of truth it
	// must agree with on class identity, evidence source, blocking ceiling,
	// and the operation ceiling.
	seenClasses := []string{}
	for _, testCase := range corpus.Cases {
		class := testCase.SubjectiveType
		if testCase.EvidenceSource == string(app.PPTXVisualEvidenceObjective) {
			class = app.PPTXVisualClassForFactReview(app.PPTXVisualDiagnosticKind(testCase.DiagnosticKind), testCase.SemanticEffect)
		}
		spec, ok := app.PPTXVisualIssueClass(class)
		if !ok || class != testCase.ExpectedClass || slices.Contains(seenClasses, class) || len(testCase.QualifiedOperations) == 0 {
			t.Fatalf("invalid qualification case %q: class=%q case=%#v", testCase.ID, class, testCase)
		}
		seenClasses = append(seenClasses, class)
		if string(spec.EvidenceSource) != testCase.EvidenceSource || spec.BlockingEligible != testCase.BlockingCeiling {
			t.Fatalf("qualification case %q disagrees with the class table: case=%#v spec=%#v", testCase.ID, testCase, spec)
		}
		issue := pptxvisual.PPTXVisualRuntimeIssue{Class: class}
		for _, operation := range testCase.QualifiedOperations {
			if !spec.AllowsOperation(app.PPTXVisualRepairOperation(operation)) || !pptxvisual.PPTXVisualOperationAllowedForIssues(operation, []pptxvisual.PPTXVisualRuntimeIssue{issue}, "outcome") {
				t.Fatalf("qualification case %q lists unsupported operation %q", testCase.ID, operation)
			}
		}
		if spec.OutcomeOnly && pptxvisual.PPTXVisualOperationAllowedForIssues(testCase.QualifiedOperations[0], []pptxvisual.PPTXVisualRuntimeIssue{issue}, "exact") {
			t.Fatalf("outcome-only class %q accepted a repair under exact authority", class)
		}
	}
	slices.Sort(seenClasses)
	tableClasses := app.PPTXVisualIssueClasses()
	slices.Sort(tableClasses)
	if !slices.Equal(seenClasses, tableClasses) {
		t.Fatalf("qualification corpus class set drifted from the table: corpus=%#v table=%#v", seenClasses, tableClasses)
	}
}

func strings64(value string) string {
	return value + value + value + value + value + value + value + value +
		value + value + value + value + value + value + value + value +
		value + value + value + value + value + value + value + value +
		value + value + value + value + value + value + value + value +
		value + value + value + value + value + value + value + value +
		value + value + value + value + value + value + value + value +
		value + value + value + value + value + value + value + value +
		value + value + value + value + value + value + value + value
}

// scriptedMultiSlideVisualRunner serves per-slide pages for exactly the slides
// each Assess request selects, clears the repaired slide's findings after the
// first pass, and records every selection so the controller's re-review scope
// can be asserted.
type scriptedMultiSlideVisualRunner struct {
	pages       map[int]pptxvisual.PPTXVisualQAPageResult
	selections  [][]int
	assessCalls int
}

func (runner *scriptedMultiSlideVisualRunner) Assess(_ context.Context, request pptxvisual.PPTXVisualQARequest) (pptxvisual.PPTXVisualQAResult, error) {
	raw, err := os.ReadFile(request.CandidatePath)
	if err != nil {
		return pptxvisual.PPTXVisualQAResult{}, err
	}
	candidateSHA := pptxvisual.PPTXBytesSHA256(raw)
	runner.assessCalls++
	runner.selections = append(runner.selections, slices.Clone(request.SlideIndexes))
	pages := make([]pptxvisual.PPTXVisualQAPageResult, 0, len(request.SlideIndexes))
	for _, slideIndex := range request.SlideIndexes {
		page := runner.pages[slideIndex]
		page.Diagnostics.CandidateSHA256 = candidateSHA
		page.Raster.PNGSHA256 = candidateSHA
		if runner.assessCalls > 1 && slideIndex == 1 {
			page.Diagnostics.Facts = []pptxvisual.PPTXDiagnosticFact{}
			page.Assessment.FactReviews = []pptxvisual.PPTXVisualFactReview{}
		}
		pages = append(pages, page)
	}
	return pptxvisual.PPTXVisualQAResult{
		SchemaVersion: pptxvisual.PPTXRenderAnalysisSchema, Status: "completed", CandidateSHA256: candidateSHA,
		PDFSHA256: candidateSHA, SlideCount: len(runner.pages), Pages: pages,
	}, nil
}

func (runner *scriptedMultiSlideVisualRunner) PlanRepair(_ context.Context, request pptxvisual.PPTXVisualRepairRequest) (pptxvisual.PPTXVisualRepairPlan, modelrouter.ChatResult, error) {
	return pptxvisual.PPTXVisualRepairPlan{
		SchemaVersion: pptxvisual.PPTXVisualRepairPlanSchema, Attempt: request.Attempt, SlideIndex: request.Page.SlideIndex,
		ResolvesDiagnosticIDs: []string{"diag-text-1-2"}, ResolvesVisualIssueIDs: []string{},
		Operations: []pptxvisual.PPTXVisualRepairOperation{{Op: "set_geometry", ShapeRef: "slide:1:shape:2", RegionMilli: []int{100, 400, 700, 300}}},
	}, modelrouter.ChatResult{}, nil
}

// unchangedSecondSlidePage derives a slide-2 page from a slide-1 page whose
// shapes were all left untouched by the current run, so any issue on it is
// blocking-qualified but never actionable under exact authority.
func unchangedSecondSlidePage(t *testing.T, page pptxvisual.PPTXVisualQAPageResult) pptxvisual.PPTXVisualQAPageResult {
	t.Helper()
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.ReplaceAll(strings.ReplaceAll(string(raw), "slide:1:", "slide:2:"), "diag-text-1-", "diag-text-2-"))
	var second pptxvisual.PPTXVisualQAPageResult
	if err := json.Unmarshal(raw, &second); err != nil {
		t.Fatal(err)
	}
	second.SlideIndex, second.Structure.SlideIndex, second.Diagnostics.SlideIndex, second.Assessment.SlideIndex = 2, 2, 2, 2
	for _, shape := range second.Structure.Shapes {
		shape["changed"] = false
	}
	return second
}

func TestPPTXVisualControllerKeepsBlockingIssuesOnUnrepairedSlidesInScope(t *testing.T) {
	root := t.TempDir()
	writeSingleSlidePptxFixture(t, root, "candidate.pptx")
	candidatePath := filepath.Join(root, "candidate.pptx")
	pdfPath := filepath.Join(root, "candidate.pdf")
	writePPTXVisualQAPDFFixture(t, pdfPath, 960, 720)
	candidateSHA, err := pptxvisual.PPTXVisualFileSHA256(t.Context(), candidatePath)
	if err != nil {
		t.Fatal(err)
	}
	service := pptxvisual.NewPPTXVisualQAService(testPPTXVisualQAConfig("http://127.0.0.1"), nil, runPPTXSlideModule)
	analysis, err := service.AnalyzeRender(t.Context(), pptxvisual.PPTXVisualQARequest{
		CandidatePath: candidatePath, Operation: "update_slide", SlideIndexes: []int{1}, ChangedShapeIndexes: map[int][]int{1: {2}},
	}, candidateSHA, pdfPath, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	analyzed := analysis.Pages[0]
	first := pptxvisual.PPTXVisualQAPageResult{
		SlideIndex: 1, Raster: analyzed.Raster, Structure: analyzed.Structure, Targets: analyzed.Targets,
		Diagnostics: pptxvisual.PPTXDiagnosticFacts{
			SchemaVersion: pptxvisual.PPTXDiagnosticFactsSchema, CandidateSHA256: candidateSHA, SlideIndex: 1, CoordinateSpace: "region_milli",
			Facts: []pptxvisual.PPTXDiagnosticFact{{DiagnosticID: "diag-text-1-2", Kind: "text_clipping", Status: "confirmed", ShapeRefs: []string{"slide:1:shape:2"}}},
		},
		Assessment: pptxvisual.PPTXVisualAssessment{
			SchemaVersion: pptxvisual.PPTXVisualAssessmentSchema, SlideIndex: 1,
			FactReviews:      []pptxvisual.PPTXVisualFactReview{{DiagnosticID: "diag-text-1-2", SemanticEffect: "required_content_lost", ConfidenceMilli: 990}},
			SubjectiveIssues: []pptxvisual.PPTXVisualSubjectiveIssue{},
		},
	}
	runner := &scriptedMultiSlideVisualRunner{pages: map[int]pptxvisual.PPTXVisualQAPageResult{1: first, 2: unchangedSecondSlidePage(t, first)}}
	cfg := config.Default()
	cfg.Workspaces.DefaultRoot = root
	cfg.Workspaces.Allowlist = []string{root}
	cfg.Adapters.PPTXVisualQA.Phase = "qualified_blocking"
	cfg.Adapters.PPTXVisualQA.RepairQualifiedClasses = []string{"text_clipped"}
	cfg.Adapters.PPTXVisualQA.RepairQualifiedOperations = []string{"set_geometry"}
	cfg.Adapters.PPTXVisualQA.BlockingQualifiedClasses = []string{"text_clipped"}
	cfg.Adapters.PPTXVisualQA.MaxRepairAttempts = 2
	hub := New(cfg, store.NewMemoryStore())
	hub.WithPPTXVisualQA(runner)
	_, err = preparePPTXVisualCandidate(hub, t.Context(), candidatePath, "update_slide", root, "session", "run", []int{1, 2}, map[int][]int{1: {2}}, nil)
	if app.ToolErrorCodeFrom(err) != app.ToolErrorPPTXRenderVisualBlocked {
		t.Fatalf("blocking issue on the unrepaired slide was sealed away: err=%v selections=%v", err, runner.selections)
	}
	if runner.assessCalls != 2 || !slices.Equal(runner.selections[1], []int{1, 2}) {
		t.Fatalf("re-review narrowed the authorized selection: assess=%d selections=%v", runner.assessCalls, runner.selections)
	}
}

// TestPPTXVisualRepairAcceptsAnalysisTargetBindings runs the real QA
// analysis and the real repair adapter on one candidate: the target hashes
// QA offers must be exactly what repair recomputes, and any drift must be
// refused as stale rather than silently applied.
func TestPPTXVisualRepairAcceptsAnalysisTargetBindings(t *testing.T) {
	root := t.TempDir()
	writeSingleSlidePptxFixture(t, root, "candidate.pptx")
	candidatePath := filepath.Join(root, "candidate.pptx")
	pdfPath := filepath.Join(root, "candidate.pdf")
	writePPTXVisualQAPDFFixture(t, pdfPath, 960, 720)
	candidateSHA, err := pptxvisual.PPTXVisualFileSHA256(t.Context(), candidatePath)
	if err != nil {
		t.Fatal(err)
	}
	service := pptxvisual.NewPPTXVisualQAService(testPPTXVisualQAConfig("http://127.0.0.1"), nil, runPPTXSlideModule)
	analysis, err := service.AnalyzeRender(t.Context(), pptxvisual.PPTXVisualQARequest{
		CandidatePath: candidatePath, Operation: "update_slide", SlideIndexes: []int{1}, ChangedShapeIndexes: map[int][]int{1: {2}},
	}, candidateSHA, pdfPath, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	analyzed := analysis.Pages[0]
	if !pptxvisual.ValidPPTXSHA256(analyzed.Targets["slide:1:shape:2"]) {
		t.Fatalf("QA analysis offered no target binding for shape 2: %#v", analyzed.Targets)
	}
	page := pptxvisual.PPTXVisualQAPageResult{SlideIndex: 1, Raster: analyzed.Raster, Structure: analyzed.Structure, Targets: analyzed.Targets, Diagnostics: analyzed.Diagnostics}
	plan := pptxvisual.PPTXVisualRepairPlan{
		SchemaVersion: pptxvisual.PPTXVisualRepairPlanSchema, Attempt: 1, SlideIndex: 1,
		ResolvesDiagnosticIDs: []string{"diag-text-1-2"}, ResolvesVisualIssueIDs: []string{},
		Operations: []pptxvisual.PPTXVisualRepairOperation{{Op: string(app.PPTXVisualRepairSetGeometry), ShapeRef: "slide:1:shape:2", RegionMilli: []int{100, 400, 700, 300}}},
	}
	result, err := pptxvisual.ApplyPPTXVisualRepair(t.Context(), runPPTXSlideModule, candidatePath, filepath.Join(root, "repaired.pptx"), candidateSHA, page, plan)
	if err != nil {
		t.Fatalf("repair rejected the bindings QA produced for the same candidate: %v", err)
	}
	if !slices.Equal(result.ChangedShapeIndexes, []int{2}) || result.CandidateSHA256 == candidateSHA {
		t.Fatalf("unexpected repair result: %#v", result)
	}

	// Reordering shifts positions: the later operation must still reach the
	// shape it names, and the changed shapes are reported at their new places.
	reorder := plan
	reorder.Operations = []pptxvisual.PPTXVisualRepairOperation{
		{Op: string(app.PPTXVisualRepairPlaceAbove), ShapeRef: "slide:1:shape:1", RelativeShapeRef: "slide:1:shape:2"},
		{Op: string(app.PPTXVisualRepairSetGeometry), ShapeRef: "slide:1:shape:2", RegionMilli: []int{100, 400, 700, 300}},
	}
	reordered := filepath.Join(root, "reordered.pptx")
	result, err = pptxvisual.ApplyPPTXVisualRepair(t.Context(), runPPTXSlideModule, candidatePath, reordered, candidateSHA, page, reorder)
	if err != nil || !slices.Equal(result.ChangedShapeIndexes, []int{1, 2}) {
		t.Fatalf("reordering repair failed: result=%#v err=%v", result, err)
	}
	out, err := exec.Command(documentPythonBinary(), "-c", `import sys
from pptx import Presentation
p = Presentation(sys.argv[1]); s = list(p.slides[0].shapes)
print([h.text_frame.text for h in s], round(s[0].top * 1000 / p.slide_height))`, reordered).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "['Only body', 'Only slide'] 400" {
		t.Fatalf("the later operation changed another shape: %s err=%v", out, err)
	}

	drifted := pptxvisual.PPTXVisualQAPageResult{SlideIndex: 1, Raster: analyzed.Raster, Structure: analyzed.Structure, Diagnostics: analyzed.Diagnostics, Targets: map[string]string{}}
	for shapeRef, hash := range analyzed.Targets {
		drifted.Targets[shapeRef] = hash
	}
	drifted.Targets["slide:1:shape:2"] = strings64("0")
	_, err = pptxvisual.ApplyPPTXVisualRepair(t.Context(), runPPTXSlideModule, candidatePath, filepath.Join(root, "drifted.pptx"), candidateSHA, drifted, plan)
	if app.ToolErrorCodeFrom(err) != app.ToolErrorPPTXRenderRepairInvalid || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("drifted target binding was not refused as stale: %v", err)
	}
}

type recordingPPTXVisualPlanModel struct {
	stubPPTXVisualModel
	options *modelrouter.ChatOptions
}

func (m recordingPPTXVisualPlanModel) ChatWithProfileOptions(_ context.Context, _ modelcapacity.Operation, _, _, _ string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	*m.options = options
	return modelrouter.ChatResult{Content: m.content}, m.err
}

// The planner's strict schema leaves out the envelope Runtime already knows,
// so PlanRepair fills schema_version, attempt and slide_index from the
// request and refuses a reply that echoes any of them.
func TestPPTXVisualRepairPlanFillsEnvelopeFromRequest(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	page := pptxvisual.PPTXVisualQAPageResult{
		SlideIndex: 3,
		Structure: pptxvisual.PPTXVisualRepairContext{SlideIndex: 3, Shapes: []map[string]any{
			{"shape_ref": "slide:3:shape:2", "changed": true, "edit_capabilities": []any{"set_geometry"}},
		}},
		Targets: map[string]string{"slide:3:shape:2": sha},
	}
	request := pptxvisual.PPTXVisualRepairRequest{
		Attempt: 2, Operation: "update_slide", Authority: pptxvisual.PPTXVisualRepairAuthority{Class: "exact"}, Page: page,
		Issues: []pptxvisual.PPTXVisualRuntimeIssue{{SlideIndex: 3, Class: "text_clipped", EvidenceSource: app.PPTXVisualEvidenceObjective, EvidenceID: "diag-text-3-2", RepairQualified: true, ShapeRefs: []string{"slide:3:shape:2"}}},
	}
	cfg := testPPTXVisualQAConfig("http://127.0.0.1")
	cfg.RepairQualifiedOperations = []string{"set_geometry"}
	reply := `"resolves_evidence_ids":["diag-text-3-2"],"operations":[{"op":"set_geometry","shape_ref":"slide:3:shape:2","region_milli":[100,100,400,300]}]}`

	var options modelrouter.ChatOptions
	plan, _, err := pptxvisual.NewPPTXVisualQAService(cfg, recordingPPTXVisualPlanModel{stubPPTXVisualModel{content: "{" + reply}, &options}, runPPTXSlideModule).PlanRepair(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if plan.SchemaVersion != pptxvisual.PPTXVisualRepairPlanSchema || plan.Attempt != 2 || plan.SlideIndex != 3 || len(plan.Operations) != 1 || !slices.Equal(plan.ResolvesDiagnosticIDs, []string{"diag-text-3-2"}) || plan.ResolvesVisualIssueIDs == nil || len(plan.ResolvesVisualIssueIDs) != 0 {
		t.Fatalf("PlanRepair did not fill the plan envelope from the request: %#v", plan)
	}
	if options.StrictJSONSchema == nil || options.StrictJSONSchema.Name != "pptx_visual_repair_plan_v1" {
		t.Fatalf("unexpected structured-output contract: %#v", options.StrictJSONSchema)
	}
	raw, err := json.Marshal(options.StrictJSONSchema.Schema)
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	assertPPTXVisualSchemaDecodable(t, options.StrictJSONSchema.Name, schema)

	for _, echoed := range []string{`"schema_version":"sparkclaw.pptx_visual_repair_plan.v1",`, `"attempt":2,`, `"slide_index":3,`} {
		_, _, err := pptxvisual.NewPPTXVisualQAService(cfg, stubPPTXVisualModel{content: "{" + echoed + reply}, runPPTXSlideModule).PlanRepair(t.Context(), request)
		if app.ToolErrorCodeFrom(err) != app.ToolErrorPPTXRenderRepairInvalid {
			t.Fatalf("PlanRepair accepted a reply echoing %s: %v", echoed, err)
		}
	}
	duplicated := strings.Replace(reply, `["diag-text-3-2"]`, `["diag-text-3-2","diag-text-3-2"]`, 1)
	if _, _, err := pptxvisual.NewPPTXVisualQAService(cfg, stubPPTXVisualModel{content: "{" + duplicated}, runPPTXSlideModule).PlanRepair(t.Context(), request); app.ToolErrorCodeFrom(err) != app.ToolErrorPPTXRenderRepairInvalid {
		t.Fatalf("PlanRepair accepted a repeated evidence ID without uniqueItems in the schema: %v", err)
	}
}

// python-pptx raises ValueError when placeholder_format is read on a shape
// that is not a placeholder, which used to fail the whole render analysis for
// any slide holding a text box or an autoshape.
func TestPPTXVisualQAAnalyzesTextBoxesAndAutoShapes(t *testing.T) {
	root := t.TempDir()
	candidatePath := filepath.Join(root, "candidate.pptx")
	script := `
import sys
from pptx import Presentation
from pptx.util import Emu
prs = Presentation()
slide = prs.slides.add_slide(prs.slide_layouts[5])
slide.shapes.title.text = "Roadmap"
slide.shapes.add_textbox(Emu(457200), Emu(1828800), Emu(3657600), Emu(914400)).text_frame.text = "Text box"
slide.shapes.add_shape(1, Emu(4572000), Emu(1828800), Emu(2743200), Emu(914400)).text_frame.text = "Callout"
prs.save(sys.argv[1])
`
	if out, err := exec.Command(documentPythonBinary(), "-c", script, candidatePath).CombinedOutput(); err != nil {
		t.Fatalf("create PPTX fixture: %v\n%s", err, out)
	}
	pdfPath := filepath.Join(root, "candidate.pdf")
	writePPTXVisualQAPDFFixture(t, pdfPath, 960, 720)
	candidateSHA, err := pptxvisual.PPTXVisualFileSHA256(t.Context(), candidatePath)
	if err != nil {
		t.Fatal(err)
	}
	analysis, err := pptxvisual.NewPPTXVisualQAService(testPPTXVisualQAConfig("http://127.0.0.1"), nil, runPPTXSlideModule).AnalyzeRender(t.Context(), pptxvisual.PPTXVisualQARequest{
		CandidatePath: candidatePath, Operation: "update_slide", SlideIndexes: []int{1}, ChangedShapeIndexes: map[int][]int{1: {2, 3}},
	}, candidateSHA, pdfPath, t.TempDir())
	if err != nil {
		t.Fatalf("render analysis refused a slide with a text box and an autoshape: %v", err)
	}
	roles := map[string]any{}
	for _, shape := range analysis.Pages[0].Structure.Shapes {
		roles[shape["shape_ref"].(string)] = shape["role"]
	}
	if len(roles) != 3 || roles["slide:1:shape:1"] == "" || roles["slide:1:shape:2"] != "" || roles["slide:1:shape:3"] != "" {
		t.Fatalf("unexpected shape roles: %#v", roles)
	}
}

// The plan schema offers one branch per operation with only that operation's
// fields and the shapes validation accepts for it. Runtime splits the cited
// evidence by source and attests generated itself.
func TestPPTXVisualRepairPlanSchemaOffersOperationBranches(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	page := pptxvisual.PPTXVisualQAPageResult{
		SlideIndex: 1,
		Structure: pptxvisual.PPTXVisualRepairContext{SlideIndex: 1, Shapes: []map[string]any{
			{"shape_ref": "slide:1:shape:1", "changed": false, "editable": true, "edit_capabilities": []any{"set_geometry", "set_text_style", "rewrite_text", "place_below"}},
			{"shape_ref": "slide:1:shape:2", "changed": true, "editable": true, "edit_capabilities": []any{"set_geometry", "set_text_style", "rewrite_text", "place_below"}},
			{"shape_ref": "slide:1:shape:3", "changed": true, "created": true, "edit_capabilities": []any{"set_geometry", "delete_generated_shape"}},
		}},
		Targets: map[string]string{"slide:1:shape:1": sha, "slide:1:shape:2": sha, "slide:1:shape:3": sha},
	}
	request := pptxvisual.PPTXVisualRepairRequest{
		Attempt: 1, Operation: "update_slide", Authority: pptxvisual.PPTXVisualRepairAuthority{Class: "outcome"}, Page: page,
		Issues: []pptxvisual.PPTXVisualRuntimeIssue{
			{SlideIndex: 1, Class: "text_clipped", EvidenceSource: app.PPTXVisualEvidenceObjective, EvidenceID: "diag-text-1-2", RepairQualified: true, ShapeRefs: []string{"slide:1:shape:2"}},
			{SlideIndex: 1, Class: "overcrowded", EvidenceSource: app.PPTXVisualEvidenceSubjective, EvidenceID: "visual-1", RepairQualified: true, ShapeRefs: []string{"slide:1:shape:1", "slide:1:shape:3"}},
		},
	}
	qualified := app.PPTXVisualRepairOperationNames()
	schema, offered := pptxvisual.PPTXVisualRepairPlanJSONSchema(request, qualified)
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	assertPPTXVisualSchemaDecodable(t, pptxvisual.PPTXVisualRepairPlanOutputName, decoded)
	branches := map[string]map[string]any{}
	for _, branch := range decoded["properties"].(map[string]any)["operations"].(map[string]any)["items"].(map[string]any)["anyOf"].([]any) {
		properties := branch.(map[string]any)["properties"].(map[string]any)
		branches[properties["op"].(map[string]any)["enum"].([]any)[0].(string)] = properties
	}
	if len(branches) != len(offered) {
		t.Fatalf("branches %v do not match offered operations %v", branches, offered)
	}
	shapesFor := func(op string) []string {
		out := []string{}
		for _, shapeRef := range branches[op]["shape_ref"].(map[string]any)["enum"].([]any) {
			out = append(out, shapeRef.(string))
		}
		return out
	}
	if _, ok := branches["set_geometry"]["text"]; ok || len(branches["set_geometry"]) != 3 {
		t.Fatalf("set_geometry branch must hold only op, shape_ref and region_milli: %#v", branches["set_geometry"])
	}
	if _, ok := branches["set_text_style"]["word_wrap"]; ok || branches["set_text_style"]["font_size_pt"] == nil {
		t.Fatalf("wrapping must not be offered for text that already wraps: %#v", branches["set_text_style"])
	}
	if got := shapesFor("rewrite_text"); !slices.Equal(got, []string{"slide:1:shape:2"}) {
		t.Fatalf("rewrite_text offered %v, want only the changed text shape", got)
	}
	if got := shapesFor("delete_generated_shape"); !slices.Equal(got, []string{"slide:1:shape:3"}) {
		t.Fatalf("delete_generated_shape offered %v, want only the created shape", got)
	}
	if _, ok := branches["delete_generated_shape"]["generated"]; ok {
		t.Fatal("the model must not be asked for the generation proof")
	}
	evidence := decoded["properties"].(map[string]any)["resolves_evidence_ids"].(map[string]any)
	if evidence["minItems"] != float64(1) {
		t.Fatalf("a plan must cite at least one evidence ID: %#v", evidence)
	}

	cfg := testPPTXVisualQAConfig("http://127.0.0.1")
	cfg.RepairQualifiedOperations = qualified
	plan, _, err := pptxvisual.NewPPTXVisualQAService(cfg, stubPPTXVisualModel{content: `{"resolves_evidence_ids":["visual-1"],"operations":[{"op":"delete_generated_shape","shape_ref":"slide:1:shape:3"}]}`}, runPPTXSlideModule).PlanRepair(t.Context(), request)
	if err != nil || !slices.Equal(plan.ResolvesVisualIssueIDs, []string{"visual-1"}) || len(plan.ResolvesDiagnosticIDs) != 0 || plan.Operations[0].Generated == nil || !*plan.Operations[0].Generated {
		t.Fatalf("PlanRepair = %#v, %v; want the visual evidence split out and generated attested by Runtime", plan, err)
	}
	_, _, err = pptxvisual.NewPPTXVisualQAService(cfg, stubPPTXVisualModel{content: `{"resolves_evidence_ids":["visual-1"],"operations":[{"op":"delete_generated_shape","shape_ref":"slide:1:shape:3","generated":true}]}`}, runPPTXSlideModule).PlanRepair(t.Context(), request)
	if app.ToolErrorCodeFrom(err) != app.ToolErrorPPTXRenderRepairInvalid {
		t.Fatalf("PlanRepair accepted a model-supplied generation proof: %v", err)
	}

	exact := request
	exact.Authority = pptxvisual.PPTXVisualRepairAuthority{Class: "exact"}
	exact.Issues = exact.Issues[:1]
	if _, offered := pptxvisual.PPTXVisualRepairPlanJSONSchema(exact, qualified); slices.Contains(offered, "rewrite_text") || slices.Contains(offered, "delete_generated_shape") || !slices.Contains(offered, "set_geometry") {
		t.Fatalf("exact authority offered %v", offered)
	}
}
