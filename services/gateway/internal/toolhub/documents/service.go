package documents

import (
	"context"
	"log/slog"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/docindex"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/documentocr"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// Host is what the document service needs from the hub that owns it.
type Host interface {
	// Repository is the hub's store; nil when the hub has none.
	Repository() core.Repository
	// RecordAudit records one audit event; a store failure is logged, not returned.
	RecordAudit(ctx context.Context, event app.AuditEvent)
	// OwnerIDForSession is the owner of a session.
	OwnerIDForSession(ctx context.Context, sessionID string) (string, error)
}

// Service is the document runtime one hub holds. Its OCR provider and index
// are service-owned and shared with every scope derived from it; its OCR
// runtime (content cache, coalescing, metrics) and pipeline belong to the hub
// or execution scope that built it.
type Service struct {
	host       Host
	cfg        config.DocumentOCRAdapterConfig
	ocr        *documentOCRProvider
	ocrRuntime *documentOCRRuntime
	pipeline   *document.Pipeline
	index      *docindex.Service
}

// New builds the service of a hub: it constructs the configured OCR adapter
// (an invalid configuration degrades to the disabled adapter), the OCR
// runtime and the document index over extractor.
func New(host Host, cfg config.DocumentOCRAdapterConfig, pipeline *document.Pipeline, extractor docindex.Extractor) *Service {
	adapter, constructorErr := documentocr.New(cfg)
	if constructorErr != nil {
		slog.Warn("document OCR adapter unavailable; continuing with OCR disabled", "error", constructorErr)
		adapter = documentocr.Disabled()
	}
	return &Service{
		host:       host,
		cfg:        cfg,
		ocr:        newDocumentOCRProvider(adapter),
		ocrRuntime: newDocumentOCRRuntime(cfg, adapter, constructorErr),
		pipeline:   pipeline,
		index:      docindex.NewService(extractor),
	}
}

// ForScope derives the service of an execution scope bound to host. It
// borrows the live OCR provider and the index; the OCR runtime and the
// pipeline are the scope's own, so OCR content never crosses scopes.
func (s *Service) ForScope(host Host, pipeline *document.Pipeline) *Service {
	return &Service{
		host:       host,
		cfg:        s.cfg,
		ocr:        s.ocr,
		ocrRuntime: newDocumentOCRRuntime(s.cfg, s.ocr, nil),
		pipeline:   pipeline,
		index:      s.index,
	}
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

// Pipeline is the document read/edit pipeline.
func (s *Service) Pipeline() *document.Pipeline {
	return s.pipeline
}

// Index is the document index.
func (s *Service) Index() *docindex.Service {
	if s == nil {
		return nil
	}
	return s.index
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
