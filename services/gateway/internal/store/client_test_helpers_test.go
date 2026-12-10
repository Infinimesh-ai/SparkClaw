package store

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func mustRegisterTestClient(t testing.TB, repository ClientRepository, client app.Client) app.Client {
	t.Helper()
	if client.ID == "" {
		client.ID = app.NewID("client_test")
	}
	if client.Name == "" {
		client.Name = "Test Client"
	}
	if client.TokenHash == "" {
		client.TokenHash = app.NewID("client_hash")
	}
	registered, err := repository.RegisterClient(t.Context(), client)
	if err != nil {
		t.Fatalf("register test client: %v", err)
	}
	return registered
}
