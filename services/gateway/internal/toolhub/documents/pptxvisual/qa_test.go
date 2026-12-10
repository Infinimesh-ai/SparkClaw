package pptxvisual

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func testPPTXVisualQAConfig(baseURL string) config.PPTXVisualQAAdapterConfig {
	pins := config.Default().Adapters.PPTXVisualQA
	return config.PPTXVisualQAAdapterConfig{
		Phase: "shadow", BaseURL: baseURL, TimeoutSeconds: 30,
		MaxInputBytes: 4 << 20, MaxPDFBytes: 4 << 20, MaxPages: 10, MaxChangedPages: 4,
		RasterScale: 1, MaxPagePixels: 2_000_000, MaxPNGBytes: 2 << 20,
		DiagnosticToleranceMilli: 2, ReadinessTTLSeconds: 300,
		GotenbergVersion: pins.GotenbergVersion, LibreOfficeVersion: pins.LibreOfficeVersion, PDFiumVersion: pins.PDFiumVersion,
	}
}

type stubPPTXVisualModel struct {
	content string
	err     error
}

func (m stubPPTXVisualModel) Profile(string) (config.ModelProfile, error) {
	return config.ModelProfile{Name: "fast"}, nil
}

func (m stubPPTXVisualModel) ChatWithProfileOptions(context.Context, modelcapacity.Operation, string, string, string, modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	return modelrouter.ChatResult{Content: m.content}, m.err
}

func (m stubPPTXVisualModel) ChatWithImageOptions(context.Context, modelcapacity.Operation, string, string, string, modelrouter.ImageInput, modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	return modelrouter.ChatResult{Content: m.content}, m.err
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

// The failure code must come from the validation branch that fired, not from
// substrings of the message, so each contract violation is asserted by code.
func TestPPTXVisualQAErrorsAreTypedByCause(t *testing.T) {
	cfg := testPPTXVisualQAConfig("http://127.0.0.1")
	sha := strings64("a")
	validPage := pptxRenderAnalysisPage{
		SlideIndex: 1, PDFWidth: 10, PDFHeight: 10,
		Raster:      pptxVisualQARaster{Width: 2, Height: 2, PixelCount: 4, PNGBytes: 10},
		Structure:   PPTXVisualRepairContext{SchemaVersion: pptxVisualRepairContextSchema, SlideIndex: 1, Shapes: []map[string]any{}},
		Diagnostics: PPTXDiagnosticFacts{SchemaVersion: PPTXDiagnosticFactsSchema, CandidateSHA256: sha, SlideIndex: 1, CoordinateSpace: "region_milli"},
	}
	analysis := func(mutate func(*pptxRenderAnalysis)) pptxRenderAnalysis {
		out := pptxRenderAnalysis{SchemaVersion: PPTXRenderAnalysisSchema, CandidateSHA256: sha, RasterizerVersion: cfg.PDFiumVersion, SlideCount: 1, SlideWidth: 100, SlideHeight: 100, Pages: []pptxRenderAnalysisPage{validPage}}
		mutate(&out)
		return out
	}
	for _, test := range []struct {
		name     string
		analysis pptxRenderAnalysis
		selected []int
		want     app.ToolErrorCode
	}{
		{name: "identity", analysis: analysis(func(a *pptxRenderAnalysis) { a.CandidateSHA256 = strings64("b") }), selected: []int{1}, want: app.ToolErrorPPTXRenderDiagnosticInvalid},
		{name: "rasterizer pin", analysis: analysis(func(a *pptxRenderAnalysis) { a.RasterizerVersion = "0.0.1" }), selected: []int{1}, want: app.ToolErrorPPTXRenderStackMismatch},
		{name: "dimensions", analysis: analysis(func(a *pptxRenderAnalysis) { a.SlideWidth = 0 }), selected: []int{1}, want: app.ToolErrorPPTXRenderPageMismatch},
		{name: "page set", analysis: analysis(func(*pptxRenderAnalysis) {}), selected: []int{1, 2}, want: app.ToolErrorPPTXRenderPageMismatch},
		{name: "unexpected page", analysis: analysis(func(*pptxRenderAnalysis) {}), selected: []int{2}, want: app.ToolErrorPPTXRenderPageMismatch},
		{name: "raster", analysis: analysis(func(a *pptxRenderAnalysis) { a.Pages[0].Raster.UniformBlack = true }), selected: []int{1}, want: app.ToolErrorPPTXRenderInvalidImage},
		{name: "structure", analysis: analysis(func(a *pptxRenderAnalysis) { a.Pages[0].Structure.Truncated = true }), selected: []int{1}, want: app.ToolErrorPPTXRenderDiagnosticInvalid},
		{name: "diagnostics", analysis: analysis(func(a *pptxRenderAnalysis) { a.Pages[0].Diagnostics.Truncated = true }), selected: []int{1}, want: app.ToolErrorPPTXRenderDiagnosticInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validatePPTXRenderAnalysis(test.analysis, sha, test.selected, cfg)
			if err == nil || PPTXVisualQAErrorKindOf(err) != PPTXVisualQAIntegrityError || PPTXVisualQAErrorCodeOf(err) != test.want {
				t.Fatalf("validatePPTXRenderAnalysis error = %v (kind %q code %q), want integrity %q", err, PPTXVisualQAErrorKindOf(err), PPTXVisualQAErrorCodeOf(err), test.want)
			}
		})
	}

	page := validPage
	page.Diagnostics.Facts = []PPTXDiagnosticFact{{DiagnosticID: "diag-1", Kind: "geometry_overlap", Status: "confirmed", ShapeRefs: []string{"slide:1:shape:1"}}}
	page.Structure.Shapes = []map[string]any{{"shape_ref": "slide:1:shape:1"}}
	validReview := `"fact_reviews":{"diag-1":{"semantic_effect":"harmful_obstruction","confidence_milli":900,"evidence":"The card hides the body."}},"subjective_issues":[]}`
	assessment, _, err := NewPPTXVisualQAService(cfg, stubPPTXVisualModel{content: "{" + validReview}, nil).assessPage(t.Context(), "update_slide", page, []byte("png"))
	if err != nil || assessment.SchemaVersion != PPTXVisualAssessmentSchema || assessment.SlideIndex != 1 || len(assessment.FactReviews) != 1 || assessment.FactReviews[0].DiagnosticID != "diag-1" {
		t.Fatalf("assessPage = %#v, %v; want the reviewed fact inside a Runtime-filled envelope", assessment, err)
	}
	// An off-canvas shape region copied into a subjective issue is trimmed to
	// the page, and evidence is bounded in characters like the JSON schema.
	longEvidence := strings.Repeat("遮", pptxVisualAssessmentMaxEvidence)
	clipped := `{"fact_reviews":{"diag-1":{"semantic_effect":"intentional_layering","confidence_milli":700,"evidence":"` + longEvidence + `"}},"subjective_issues":[{"visual_issue_id":"visual-1","type":"broken_layout","confidence_milli":800,"region_milli":[900,867,900,167],"shape_refs":["slide:1:shape:1"],"evidence":"` + longEvidence + `"}]}`
	assessment, _, err = NewPPTXVisualQAService(cfg, stubPPTXVisualModel{content: clipped}, nil).assessPage(t.Context(), "update_slide", page, []byte("png"))
	if err != nil || !slices.Equal(assessment.SubjectiveIssues[0].RegionMilli, []int{900, 867, 100, 133}) {
		t.Fatalf("assessPage = %#v, %v; want the issue region trimmed to the page", assessment, err)
	}
	for _, test := range []struct {
		name  string
		model stubPPTXVisualModel
		want  app.ToolErrorCode
	}{
		{name: "model call failed", model: stubPPTXVisualModel{err: os.ErrDeadlineExceeded}, want: app.ToolErrorPPTXRenderModelUnavailable},
		{name: "model call cancelled", model: stubPPTXVisualModel{err: context.Canceled}, want: app.ToolErrorPPTXRenderCancelled},
		{name: "model output not JSON", model: stubPPTXVisualModel{content: "not json"}, want: app.ToolErrorPPTXRenderModelInvalid},
		{name: "model skipped a required fact", model: stubPPTXVisualModel{content: `{"fact_reviews":{},"subjective_issues":[]}`}, want: app.ToolErrorPPTXRenderModelInvalid},
		{name: "model reviewed an unknown fact", model: stubPPTXVisualModel{content: `{"fact_reviews":{"diag-1":{"semantic_effect":"harmful_obstruction","confidence_milli":900,"evidence":"x"},"diag-9":{"semantic_effect":"unclear","confidence_milli":100,"evidence":"x"}},"subjective_issues":[]}`}, want: app.ToolErrorPPTXRenderModelInvalid},
		{name: "model used another kind's effect", model: stubPPTXVisualModel{content: `{"fact_reviews":{"diag-1":{"semantic_effect":"intentional_bleed","confidence_milli":900,"evidence":"x"}},"subjective_issues":[]}`}, want: app.ToolErrorPPTXRenderModelInvalid},
		{name: "model echoed an envelope field", model: stubPPTXVisualModel{content: `{"schema_version":"sparkclaw.pptx_visual_assessment.v1",` + validReview}, want: app.ToolErrorPPTXRenderModelInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := NewPPTXVisualQAService(cfg, test.model, nil)
			_, _, err := service.assessPage(t.Context(), "update_slide", page, []byte("png"))
			if err == nil || PPTXVisualQAErrorKindOf(err) != PPTXVisualQAModelError || PPTXVisualQAErrorCodeOf(err) != test.want {
				t.Fatalf("assessPage error = %v (kind %q code %q), want model %q", err, PPTXVisualQAErrorKindOf(err), PPTXVisualQAErrorCodeOf(err), test.want)
			}
		})
	}
}
