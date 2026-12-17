package gateway

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/execution"
)

func TestWorkbenchCutoverRejectsRetiredRoutesWithoutExecuting(t *testing.T) {
	s, st := credentialServer(t)
	const token = "synthetic-cutover-device-credential"
	const install = "11111111-1111-4111-8111-111111111111"
	registerCredential(t, st, "cutover-client", token)
	s.BindLifecycleContext(t.Context())
	t.Cleanup(func() {
		if s.executions != nil {
			s.executions.Close()
		}
	})
	oldRoot := s.cfg.State.Path + ".r3"
	if err := os.MkdirAll(oldRoot, 0700); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(oldRoot, "control.json")
	oldBytes := []byte("deliberately invalid historical state: must never be opened or imported")
	if err := os.WriteFile(oldFile, oldBytes, 0600); err != nil {
		t.Fatal(err)
	}
	request := func(method, route, digestHeader string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, route, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-SparkClaw-Installation", install)
		r.Header.Set("Content-Type", "application/json")
		if digestHeader != "" {
			r.Header.Set(digestHeader, execution.Digest(body))
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	for _, route := range []struct{ method, path string }{
		{"POST", "/api/r3/installations"}, {"POST", "/api/r3/executions"},
		{"GET", "/api/r3/executions/original"}, {"PUT", "/api/r3/inputs/original/files/file"},
		{"POST", "/api/r3/executions/original/ack"}, {"POST", "/api/r3/executions/original/cancel"},
		{"GET", "/api/r3/mail/mailboxes"}, {"POST", "/api/r3/mail/box/sync"},
		{"POST", "/api/r3/hosts/grants"}, {"GET", "/api/r3/hosts/connect"},
		{"GET", "/api/v1/hosts/connect"},
		// The installed-client execution HTTP API was removed (D5).
		{"POST", "/api/v1/installations"}, {"POST", "/api/v1/executions"},
		{"GET", "/api/v1/executions/original"}, {"PUT", "/api/v1/inputs/original/files/file"},
		{"POST", "/api/v1/executions/original/progress"}, {"POST", "/api/v1/executions/original/ack"},
		{"POST", "/api/v1/executions/original/approvals/approval"}, {"POST", "/api/v1/executions/original/cancel"},
		{"GET", "/api/v1/executions/original/files/file"},
	} {
		if w := request(route.method, route.path, "X-R3-Digest", []byte(`{}`)); w.Code != 404 {
			t.Fatalf("retired route %s %s: %d", route.method, route.path, w.Code)
		}
	}
	if s.executions != nil {
		t.Fatal("retired route initialized execution state")
	}
	// Fresh execution state is still created by the execution service.
	bindExecutionInstallation(t, s, "owner", "cutover-client", install)
	if _, err := os.Stat(filepath.Join(s.cfg.State.Path+".execution", "control.json")); err != nil {
		t.Fatal(err)
	}
	if old, err := os.ReadFile(oldFile); err != nil || !bytes.Equal(old, oldBytes) {
		t.Fatalf("historical state changed: %s %v", old, err)
	}
}

// bindExecutionInstallation records an installation binding the way an
// issued device's first workbench request did.
func bindExecutionInstallation(t *testing.T, s *Server, owner, client, installation string) {
	t.Helper()
	service, err := s.executionService()
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Bind(owner, client, installation); err != nil {
		t.Fatal(err)
	}
}
