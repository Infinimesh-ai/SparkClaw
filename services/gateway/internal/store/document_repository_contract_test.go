package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestDocumentRepositoryMemoryContract(t *testing.T) {
	repository := NewMemoryStore()
	exerciseDocumentRepositoryContract(t, repository)
}

func TestPostgresDocumentRepositoryContract(t *testing.T) {
	dsn := os.Getenv("SPARKCLAW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set SPARKCLAW_TEST_POSTGRES_DSN to run postgres store integration tests")
	}
	repository, err := NewPostgresStore(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	truncatePostgresStore(t, repository)
	exerciseDocumentRepositoryContract(t, repository)
}

func exerciseDocumentRepositoryContract(t *testing.T, repository testBackend) {
	t.Helper()
	session := mustCreateSession(t, repository, "document contract")
	base := time.Date(2026, 8, 21, 14, 30, 0, 123456789, time.FixedZone("contract", 8*60*60))
	first := mustSaveDocumentRecord(t, repository, app.DocumentRecord{
		ID: "document-contract-a", OwnerID: session.OwnerID, SessionID: session.ID,
		GovernedPath: "reports/a.docx", Name: "a.docx", Source: app.DocumentSourceAttachment,
		LastActivity: app.DocumentActivityAttached, LastActivityID: "message-a", LastActivityAt: base,
		CreatedAt: base,
	})
	if first.OwnerID != session.OwnerID || first.Status != app.DocumentStatusAvailable || first.CreatedAt.Location() != time.UTC ||
		first.CreatedAt.Nanosecond() != 123456000 || first.LastActivityAt.Nanosecond() != 123456000 {
		t.Fatalf("normalized first record = %#v", first)
	}

	updatedCandidate := first
	updatedCandidate.Name = "a-updated.docx"
	updatedCandidate.CreatedAt = base.Add(time.Hour)
	updatedCandidate.LastActivity = app.DocumentActivityEdited
	updatedCandidate.LastActivityID = "tool-a"
	updatedCandidate.LastActivityAt = base.Add(time.Minute)
	updated := mustSaveDocumentRecord(t, repository, updatedCandidate)
	if updated.CreatedAt != first.CreatedAt || updated.Name != "a-updated.docx" {
		t.Fatalf("overwrite did not preserve creation time: first=%#v updated=%#v", first, updated)
	}
	second := mustSaveDocumentRecord(t, repository, app.DocumentRecord{
		ID: "document-contract-b", OwnerID: session.OwnerID, SessionID: session.ID,
		GovernedPath: "reports/b.pdf", Name: "b.pdf", Source: app.DocumentSourceWorkspace,
		LastActivity: app.DocumentActivityRead, LastActivityID: "tool-b", LastActivityAt: base.Add(2 * time.Minute),
	})
	mustSaveDocumentRecord(t, repository, app.DocumentRecord{
		ID: "document-contract-other", OwnerID: "other-owner", SessionID: session.ID,
		LastActivityAt: base.Add(3 * time.Minute),
	})

	records := mustListDocumentRecords(t, repository, session.OwnerID, session.ID, 10)
	if len(records) != 2 || records[0].ID != second.ID || records[1].ID != updated.ID {
		t.Fatalf("document order/scope = %#v", records)
	}
	if missing, found := mustGetDocumentRecord(t, repository, "missing-document"); found || missing.ID != "" {
		t.Fatalf("missing document = %#v found=%t", missing, found)
	}
	if empty := mustListDocumentRecords(t, repository, session.OwnerID, "missing-session", 10); empty == nil || len(empty) != 0 {
		t.Fatalf("empty document list = %#v", empty)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := repository.SaveDocumentRecord(canceled, app.DocumentRecord{ID: "document-canceled"}); StoreErrorCodeOf(err) != StoreErrorCanceled {
		t.Fatalf("canceled save error = %v", err)
	}
	if _, _, err := repository.GetDocumentRecord(canceled, first.ID); StoreErrorCodeOf(err) != StoreErrorCanceled {
		t.Fatalf("canceled get error = %v", err)
	}
	if _, err := repository.ListDocumentRecords(canceled, session.OwnerID, session.ID, 10); StoreErrorCodeOf(err) != StoreErrorCanceled {
		t.Fatalf("canceled list error = %v", err)
	}
	if _, found := mustGetDocumentRecord(t, repository, "document-canceled"); found {
		t.Fatal("canceled document save mutated state")
	}

}
