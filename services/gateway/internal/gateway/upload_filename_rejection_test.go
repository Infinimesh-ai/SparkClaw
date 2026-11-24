package gateway

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

func TestUploadRejectsOversizedTitleWithoutStoringPartialSource(t *testing.T) {
	for _, name := range []string{strings.Repeat("成绩", 40) + ".txt", strings.Repeat("a", 240)} {
		t.Run(name[:6], func(t *testing.T) {
			root := t.TempDir()
			cfg := testConfig(root)
			st := store.NewMemoryStore()
			tools := toolhub.New(cfg, st)
			defer tools.Close()
			runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
			server := New(cfg, st, tools, runtime)
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			file, err := writer.CreateFormFile("file", name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = file.Write([]byte("plain text source"))
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/api/documents/upload", &body)
			request.Header.Set("Content-Type", writer.FormDataContentType())
			recorder := httptest.NewRecorder()
			server.Handler().ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "filename exceeds") {
				t.Fatalf("oversized title did not report failure: %d %s", recorder.Code, recorder.Body.String())
			}
			if len(storetest.MustListArtifactObjects(t, st, 10)) != 0 {
				t.Fatal("invalid upload acquired artifact metadata")
			}
			if _, err := os.Stat(filepath.Join(root, "uploads")); !os.IsNotExist(err) {
				t.Fatalf("invalid upload created workspace files: %v", err)
			}
		})
	}
}
