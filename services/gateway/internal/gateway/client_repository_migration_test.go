package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type clientRepositoryFaultStore struct {
	Repository

	getClientFn   func(context.Context, string) (app.Client, bool, error)
	findClientFn  func(context.Context, string) (app.Client, bool, error)
	touchClientFn func(context.Context, string) (app.Client, bool, error)
}

func (s *clientRepositoryFaultStore) GetClient(ctx context.Context, id string) (app.Client, bool, error) {
	if s.getClientFn != nil {
		return s.getClientFn(ctx, id)
	}
	return s.Repository.GetClient(ctx, id)
}

func (s *clientRepositoryFaultStore) FindClientByTokenHash(ctx context.Context, tokenHash string) (app.Client, bool, error) {
	if s.findClientFn != nil {
		return s.findClientFn(ctx, tokenHash)
	}
	return s.Repository.FindClientByTokenHash(ctx, tokenHash)
}

func (s *clientRepositoryFaultStore) TouchClient(ctx context.Context, id string) (app.Client, bool, error) {
	if s.touchClientFn != nil {
		return s.touchClientFn(ctx, id)
	}
	return s.Repository.TouchClient(ctx, id)
}

func newClientRepositoryTestServer(t *testing.T, repository Repository) *Server {
	t.Helper()
	cfg := config.Default()
	cfg.Gateway.PairingRequired = true
	lifecycle, cancel := context.WithCancel(context.Background())
	server := &Server{
		cfg:          cfg,
		store:        repository,
		lifecycleCtx: lifecycle,
	}
	t.Cleanup(cancel)
	return server
}

func clientRepositoryRequest(method, path, body string) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:44000"
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	return request
}

func assertClientRepositoryError(t *testing.T, response *httptest.ResponseRecorder, status int, message string, private ...string) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body.String(), status)
	}
	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error response: %v body=%s", err, response.Body.String())
	}
	if payload["error"] != message {
		t.Fatalf("error=%v, want %q; body=%s", payload["error"], message, response.Body.String())
	}
	for _, forbidden := range private {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("response leaked %q: %s", forbidden, response.Body.String())
		}
	}
}

func clientRepositoryStoreError(code store.StoreErrorCode, operation store.StoreOperation) error {
	return &store.StoreError{
		Code:      code,
		Operation: operation,
		Err:       errors.New("postgres://owner:secret@database/private-path"),
	}
}

func TestAuthenticationSafeStoreFailureProjection(t *testing.T) {
	private := []string{"secret", "private-path", "unknown_outcome", "corrupt"}
	for _, stage := range []string{"lookup", "touch"} {
		for _, testCase := range []struct {
			name       string
			code       store.StoreErrorCode
			wantStatus int
			wantError  string
		}{
			{name: "timeout", code: store.StoreErrorTimeout, wantStatus: http.StatusGatewayTimeout, wantError: "authentication request timed out"},
			{name: "unavailable", code: store.StoreErrorUnavailable, wantStatus: http.StatusServiceUnavailable, wantError: "authentication is temporarily unavailable"},
			{name: "corrupt", code: store.StoreErrorCorrupt, wantStatus: http.StatusServiceUnavailable, wantError: "authentication is temporarily unavailable"},
			{name: "unknown", code: store.StoreErrorUnknownOutcome, wantStatus: http.StatusServiceUnavailable, wantError: "authentication is temporarily unavailable"},
		} {
			t.Run(stage+" "+testCase.name, func(t *testing.T) {
				faults := &clientRepositoryFaultStore{Repository: store.NewMemoryStore()}
				client := app.Client{ID: "client-auth", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID, Name: "auth", CreatedAt: time.Now().UTC()}
				if stage == "lookup" {
					faults.findClientFn = func(context.Context, string) (app.Client, bool, error) {
						return app.Client{}, false, clientRepositoryStoreError(testCase.code, store.OperationClientFindTokenHash)
					}
				} else {
					faults.findClientFn = func(context.Context, string) (app.Client, bool, error) { return client, true, nil }
					faults.touchClientFn = func(context.Context, string) (app.Client, bool, error) {
						return app.Client{}, false, clientRepositoryStoreError(testCase.code, store.OperationClientTouch)
					}
				}
				server := newClientRepositoryTestServer(t, faults)
				nextCalled := false
				handler := server.withAuth(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { nextCalled = true }))
				request := clientRepositoryRequest(http.MethodGet, "/api/sessions", "")
				request.Header.Set("Authorization", "Bearer caller-token")
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				assertClientRepositoryError(t, response, testCase.wantStatus, testCase.wantError, private...)
				if nextCalled {
					t.Fatal("authentication Store failure reached protected handler")
				}
			})
		}
	}

	for _, testCase := range []struct {
		name  string
		find  bool
		touch bool
	}{
		{name: "invalid token"},
		{name: "concurrently revoked", find: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			faults := &clientRepositoryFaultStore{Repository: store.NewMemoryStore()}
			client := app.Client{ID: "client-auth", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID, Name: "auth", CreatedAt: time.Now().UTC()}
			faults.findClientFn = func(context.Context, string) (app.Client, bool, error) { return client, testCase.find, nil }
			faults.touchClientFn = func(context.Context, string) (app.Client, bool, error) { return client, testCase.touch, nil }
			server := newClientRepositoryTestServer(t, faults)
			handler := server.withAuth(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("invalid credential reached protected handler") }))
			request := clientRepositoryRequest(http.MethodGet, "/api/sessions", "")
			request.Header.Set("Authorization", "Bearer caller-token")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			assertClientRepositoryError(t, response, http.StatusUnauthorized, "valid bearer token required")
		})
	}
}
