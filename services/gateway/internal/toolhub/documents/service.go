package documents

import (
	"log/slog"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/docindex"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/documentocr"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents/pptxvisual"
)

// Service is the document runtime one hub holds. Its OCR provider, index and
// PPTX visual QA runner are service-owned and shared with every scope derived
// from it; its OCR runtime (content cache, coalescing, metrics) and pipeline
// belong to the hub or execution scope that built it.
type Service struct {
	host         Host
	cfg          config.DocumentOCRAdapterConfig
	ocr          *documentOCRProvider
	ocrRuntime   *documentOCRRuntime
	pipeline     *document.Pipeline
	index        *docindex.Service
	pptxVisualQA pptxvisual.PPTXVisualQARunner
}

// New builds the service of a hub from the hub's configuration and model
// router: the configured OCR adapter (an invalid configuration degrades to
// the disabled adapter), the OCR runtime, the pipeline bound to host, the
// document index and the PPTX visual QA runner.
func New(host Host) *Service {
	cfg := host.Config()
	adapter, constructorErr := documentocr.New(cfg.Adapters.DocumentOCR)
	if constructorErr != nil {
		slog.Warn("document OCR adapter unavailable; continuing with OCR disabled", "error", constructorErr)
		adapter = documentocr.Disabled()
	}
	return &Service{
		host:         host,
		cfg:          cfg.Adapters.DocumentOCR,
		ocr:          newDocumentOCRProvider(adapter),
		ocrRuntime:   newDocumentOCRRuntime(cfg.Adapters.DocumentOCR, adapter, constructorErr),
		pipeline:     newDocumentPipeline(hub{host}),
		index:        docindex.NewService(documentIndexExtractor{}),
		pptxVisualQA: pptxvisual.NewPPTXVisualQAService(cfg.Adapters.PPTXVisualQA, host.Models(), runPPTXSlideModule),
	}
}

// ForScope derives the service of an execution scope bound to host. It
// borrows the live OCR provider, the index and the PPTX visual QA runner;
// the OCR runtime and the pipeline are the scope's own, so OCR content never
// crosses scopes.
func (s *Service) ForScope(host Host) *Service {
	return &Service{
		host:         host,
		cfg:          s.cfg,
		ocr:          s.ocr,
		ocrRuntime:   newDocumentOCRRuntime(s.cfg, s.ocr, nil),
		pipeline:     newDocumentPipeline(hub{host}),
		index:        s.index,
		pptxVisualQA: s.pptxVisualQA,
	}
}

// SetPPTXVisualQA replaces the PPTX visual QA runner.
func (s *Service) SetPPTXVisualQA(runner pptxvisual.PPTXVisualQARunner) {
	s.pptxVisualQA = runner
}

// SetOCRAdapter replaces the live OCR adapter; calls in flight on the old
// adapter are cancelled and the old adapter is closed.
func (s *Service) SetOCRAdapter(adapter documentocr.Adapter) {
	s.ocr.replace(adapter)
	if s.ocrRuntime == nil {
		s.ocrRuntime = newDocumentOCRRuntime(s.cfg, adapter, nil)
	} else {
		s.ocrRuntime.setAdapter(adapter)
	}
}

// OCREnabled reports whether the live OCR provider can parse.
func (s *Service) OCREnabled() bool {
	return s != nil && s.ocr != nil && s.ocr.Enabled()
}

// Readiness is the OCR runtime readiness answer.
func (s *Service) Readiness() documentocr.RuntimeReadiness {
	if s == nil || s.ocrRuntime == nil {
		return documentocr.RuntimeReadiness{RuntimeStatus: "disabled", ReasonCode: "runtime_unavailable"}
	}
	return s.ocrRuntime.readinessSnapshot()
}

// Metrics are the document OCR and PDF read Prometheus lines.
func (s *Service) Metrics() []string {
	if s == nil || s.ocrRuntime == nil {
		return nil
	}
	return s.ocrRuntime.prometheusLines()
}

// ClearContentCache releases OCR content owned by a completed execution scope.
func (s *Service) ClearContentCache() {
	if s == nil || s.ocrRuntime == nil {
		return
	}
	s.ocrRuntime.clearContentCache()
}

// Close closes the service-owned OCR provider and index. Only the hub that
// built the service calls it; scopes borrow both.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.ocr != nil {
		err = s.ocr.Close()
	}
	if s.index != nil {
		s.index.Close()
	}
	return err
}
