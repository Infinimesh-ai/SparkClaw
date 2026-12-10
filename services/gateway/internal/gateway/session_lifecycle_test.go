package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

// The host WebChat applies the same rename and delete rules as the link
// layer (E4): empty titles are refused, running conversations are not
// deleted, and uploaded attachments go with the conversation.
func TestHTTPSessionRenameAndDeleteShareLinkRules(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig(root)
	st := store.NewMemoryStore()
	session := storetest.MustCreateSession(t, st, "chat")
	tools := toolhub.New(cfg, st)
	defer tools.Close()
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime)
	serve := func(method, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "/api/sessions/"+session.ID, bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}

	if response := serve(http.MethodPatch, `{"title":"   "}`); response.Code != http.StatusBadRequest {
		t.Fatalf("empty rename returned %d, want 400", response.Code)
	}

	release := server.tryAdmitSessionMessage(session.ID)
	if response := serve(http.MethodDelete, ""); response.Code != http.StatusConflict {
		t.Fatalf("delete of a running conversation returned %d, want 409", response.Code)
	}
	release()

	upload := filepath.Join(root, "uploads", "note.pdf")
	if err := os.MkdirAll(filepath.Dir(upload), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(upload, []byte("%PDF-1.7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	storetest.MustSaveArtifactObject(t, st, app.ArtifactObject{
		ID: "obj_upload", SessionID: session.ID, Backend: "workspace", Kind: "document_upload", Path: upload,
		Key: "uploads/note.pdf", URI: "workspace://uploads/note.pdf", ContentType: "application/pdf", Bytes: 9,
	})
	if response := serve(http.MethodDelete, ""); response.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(upload); !os.IsNotExist(err) {
		t.Fatalf("uploaded attachment survived the conversation: %v", err)
	}
}
