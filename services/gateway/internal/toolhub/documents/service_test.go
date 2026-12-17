package documents

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/documentocr"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

type ownedOCRFixture struct {
	runtimeOCRAdapter
	closes atomic.Int32
}

func (a *ownedOCRFixture) Close() error { a.closes.Add(1); return nil }

func TestOCRAdapterReplacementReleasesOldProviderAndDropsCachedContent(t *testing.T) {
	serviceStore := store.NewMemoryStore()
	first := &ownedOCRFixture{runtimeOCRAdapter: runtimeOCRAdapter{result: documentocr.Result{Markdown: "first credential result"}}}
	service := newDocumentOCRRuntimeTestHub(serviceStore, first)
	t.Cleanup(func() { _ = service.Close() })
	session := storetest.MustCreateSessionWithScope(t, serviceStore, "ocr", "owner", t.TempDir(), "webchat", false)
	input := documentocr.Request{Content: []byte("private-image")}
	metadata := OCRCallMetadata{SessionID: session.ID, RunID: "run"}
	if got := service.ParseOCR(t.Context(), input, metadata); got.Err != nil || got.Result.Markdown != first.result.Markdown {
		t.Fatalf("first OCR: %+v", got)
	}
	second := &ownedOCRFixture{runtimeOCRAdapter: runtimeOCRAdapter{result: documentocr.Result{Markdown: "current credential result"}}}
	service.SetOCRAdapter(second)
	if first.closes.Load() != 1 {
		t.Fatal("replaced OCR provider was not released")
	}
	got := service.ParseOCR(t.Context(), input, metadata)
	if got.Err != nil || got.Result.Markdown != second.result.Markdown || got.CacheResult != "miss" || second.calls.Load() != 1 {
		t.Fatalf("service reused a stale provider or credential cache: %+v", got)
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	if second.closes.Load() != 1 {
		t.Fatal("service did not close its provider exactly once")
	}
}

func TestOCRReplacementCancelsOldProviderCall(t *testing.T) {
	blocked := &ownedOCRFixture{runtimeOCRAdapter: runtimeOCRAdapter{started: make(chan struct{}), release: make(chan struct{})}}
	serviceStore := store.NewMemoryStore()
	service := newDocumentOCRRuntimeTestHub(serviceStore, blocked)
	t.Cleanup(func() { _ = service.Close() })
	session := storetest.MustCreateSessionWithScope(t, serviceStore, "ocr", "owner", t.TempDir(), "webchat", false)
	done := make(chan OCRInvocation, 1)
	go func() {
		done <- service.ParseOCR(t.Context(), documentocr.Request{Content: []byte("image")}, OCRCallMetadata{SessionID: session.ID})
	}()
	<-blocked.started
	service.SetOCRAdapter(&runtimeOCRAdapter{result: documentocr.Result{Markdown: "new"}})
	if result := <-done; result.Err == nil || !strings.Contains(result.Err.Error(), "provider changed") {
		t.Fatalf("old call not cancelled: %+v", result)
	}
	if len(service.ocrRuntime.cache) != 0 {
		t.Fatal("cancelled provider output was cached")
	}
}

func TestNilServiceAnswersDisabledReadiness(t *testing.T) {
	var service *Service
	if readiness := service.Readiness(); readiness.RuntimeStatus != "disabled" || readiness.ReasonCode != "runtime_unavailable" {
		t.Fatalf("readiness = %#v", readiness)
	}
	if service.Metrics() != nil || service.OCREnabled() || service.Close() != nil {
		t.Fatal("nil service must be inert")
	}
}
