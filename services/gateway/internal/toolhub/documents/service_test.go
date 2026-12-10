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

func TestScopeSharesLiveOCRWithoutSharingContentOrProviderOwnership(t *testing.T) {
	parentStore := store.NewMemoryStore()
	first := &ownedOCRFixture{runtimeOCRAdapter: runtimeOCRAdapter{result: documentocr.Result{Markdown: "first credential result"}}}
	parent := newDocumentOCRRuntimeTestHub(parentStore, first)
	t.Cleanup(func() { _ = parent.Close() })
	local := store.NewMemoryStore()
	session := storetest.MustCreateSessionWithScope(t, local, "scoped", "scope-owner", t.TempDir(), "webchat", false)
	scoped := parent.ForScope(testHost{store: local}, nil)
	if scoped.ocr != parent.ocr || scoped.index != parent.index || scoped.ocrRuntime == parent.ocrRuntime {
		t.Fatal("scope must borrow the provider and index and own its OCR runtime")
	}
	input := documentocr.Request{Content: []byte("scope-private-image")}
	metadata := OCRCallMetadata{SessionID: session.ID, RunID: "scope-run"}
	if got := scoped.ParseOCR(t.Context(), input, metadata); got.Err != nil || got.Result.Markdown != first.result.Markdown {
		t.Fatalf("first OCR: %+v", got)
	}
	if len(parent.ocrRuntime.cache) != 0 || len(storetest.ListModelCalls(parentStore, "", "")) != 0 {
		t.Fatal("execution OCR content or provenance leaked into the service repository/cache")
	}
	second := &ownedOCRFixture{runtimeOCRAdapter: runtimeOCRAdapter{result: documentocr.Result{Markdown: "current credential result"}}}
	parent.SetOCRAdapter(second)
	if first.closes.Load() != 1 {
		t.Fatal("replaced OCR provider was not released")
	}
	got := scoped.ParseOCR(t.Context(), input, metadata)
	if got.Err != nil || got.Result.Markdown != second.result.Markdown || got.CacheResult != "miss" || second.calls.Load() != 1 {
		t.Fatalf("scope reused a stale provider or credential cache: %+v", got)
	}
	if len(storetest.ListModelCalls(local, "", "")) != 2 {
		t.Fatal("scope-local OCR evidence missing")
	}
	scoped.ClearContentCache()
	if len(scoped.ocrRuntime.cache) != 0 {
		t.Fatal("cleared execution retained OCR content")
	}
	if second.closes.Load() != 0 {
		t.Fatalf("scope closed the borrowed provider: %d", second.closes.Load())
	}
	if _, err := parent.ocr.Parse(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}
	if second.closes.Load() != 1 {
		t.Fatal("service did not close its provider exactly once")
	}
}

func TestScopeOCRReplacementCancelsOldProviderCall(t *testing.T) {
	blocked := &ownedOCRFixture{runtimeOCRAdapter: runtimeOCRAdapter{started: make(chan struct{}), release: make(chan struct{})}}
	parent := newDocumentOCRRuntimeTestHub(store.NewMemoryStore(), blocked)
	t.Cleanup(func() { _ = parent.Close() })
	local := store.NewMemoryStore()
	session := storetest.MustCreateSessionWithScope(t, local, "scoped", "scope-owner", t.TempDir(), "webchat", false)
	scoped := parent.ForScope(testHost{store: local}, nil)
	done := make(chan OCRInvocation, 1)
	go func() {
		done <- scoped.ParseOCR(t.Context(), documentocr.Request{Content: []byte("image")}, OCRCallMetadata{SessionID: session.ID})
	}()
	<-blocked.started
	parent.SetOCRAdapter(&runtimeOCRAdapter{result: documentocr.Result{Markdown: "new"}})
	if result := <-done; result.Err == nil || !strings.Contains(result.Err.Error(), "provider changed") {
		t.Fatalf("old call not cancelled: %+v", result)
	}
	if len(scoped.ocrRuntime.cache) != 0 {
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
