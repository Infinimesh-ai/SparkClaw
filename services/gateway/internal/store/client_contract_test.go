package store

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestClientRepositoryMemoryContract(t *testing.T) {
	for _, backend := range []struct {
		name string
		new  func(*testing.T) ClientRepository
	}{
		{name: "memory", new: func(*testing.T) ClientRepository { return NewMemoryStore() }},
	} {
		t.Run(backend.name, func(t *testing.T) {
			repository := backend.new(t)
			if _, found, err := repository.GetClient(t.Context(), " "); err != nil || found {
				t.Fatalf("empty client get found=%v err=%v", found, err)
			}
			client, err := repository.RegisterClient(t.Context(), app.Client{
				ID: " client-a ", Name: " Client A ", TokenHash: " token-a ",
			})
			if err != nil || client.ID != "client-a" || client.Name != "Client A" || client.TokenHash != "token-a" || client.CreatedAt.IsZero() {
				t.Fatalf("normalized registration client=%#v err=%v", client, err)
			}
			found, ok, err := repository.FindClientByTokenHash(t.Context(), client.TokenHash)
			if err != nil || !ok || !ClientsEqual(found, client) {
				t.Fatalf("token lookup = %#v found=%v err=%v", found, ok, err)
			}
			touched, ok, err := repository.TouchClient(t.Context(), client.ID)
			if err != nil || !ok || touched.LastSeenAt == nil {
				t.Fatalf("touch = %#v found=%v err=%v", touched, ok, err)
			}
			revoked, err := repository.RevokeClient(t.Context(), client.ID)
			if err != nil || revoked.RevokedAt == nil {
				t.Fatalf("revoke = %#v err=%v", revoked, err)
			}
			if _, ok, err := repository.FindClientByTokenHash(t.Context(), client.TokenHash); err != nil || ok {
				t.Fatalf("revoked token lookup found=%v err=%v", ok, err)
			}
			if _, ok, err := repository.TouchClient(t.Context(), client.ID); err != nil || ok {
				t.Fatalf("revoked touch found=%v err=%v", ok, err)
			}
		})
	}
}

func TestClientRepositoryRegisterIsIdempotentAndNeverReactivates(t *testing.T) {
	for _, testCase := range []struct {
		name string
		new  func(*testing.T) ClientRepository
	}{
		{name: "memory", new: func(*testing.T) ClientRepository { return NewMemoryStore() }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			repository := testCase.new(t)
			candidate := app.Client{ID: "client-desktop", OwnerID: "owner-a", ActorID: "owner-a", Name: "Desktop", TokenHash: "desktop-hash"}
			first, err := repository.RegisterClient(t.Context(), candidate)
			if err != nil {
				t.Fatal(err)
			}
			second, err := repository.RegisterClient(t.Context(), candidate)
			if err != nil || !ClientsEqual(first, second) {
				t.Fatalf("exact registration replay = %#v, %v; want %#v", second, err, first)
			}
			if _, err := repository.RegisterClient(t.Context(), app.Client{ID: candidate.ID, OwnerID: candidate.OwnerID, ActorID: candidate.ActorID, Name: "Changed", TokenHash: candidate.TokenHash}); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("semantic drift error = %v, want conflict", err)
			}
			if _, err := repository.RegisterClient(t.Context(), app.Client{ID: "client-other", OwnerID: candidate.OwnerID, ActorID: candidate.ActorID, Name: "Other", TokenHash: candidate.TokenHash}); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("duplicate token error = %v, want conflict", err)
			}
			if _, err := repository.RevokeClient(t.Context(), candidate.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.RegisterClient(t.Context(), candidate); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("revoked registration replay error = %v, want conflict", err)
			}
		})
	}
}

func TestClientRepositoryPointerIsolation(t *testing.T) {
	for _, backend := range []struct {
		name string
		new  func(*testing.T) ClientRepository
	}{
		{name: "memory", new: func(*testing.T) ClientRepository { return NewMemoryStore() }},
	} {
		t.Run(backend.name, func(t *testing.T) {
			repository := backend.new(t)
			client, err := repository.RegisterClient(t.Context(), app.Client{ID: "client-alias", Name: "Alias", TokenHash: "client-alias-hash"})
			if err != nil {
				t.Fatal(err)
			}
			touched, _, err := repository.TouchClient(t.Context(), client.ID)
			if err != nil {
				t.Fatal(err)
			}
			revoked, err := repository.RevokeClient(t.Context(), client.ID)
			if err != nil {
				t.Fatal(err)
			}
			originalSeen := *touched.LastSeenAt
			originalRevoked := *revoked.RevokedAt
			*touched.LastSeenAt = touched.LastSeenAt.Add(time.Hour)
			*revoked.RevokedAt = revoked.RevokedAt.Add(time.Hour)
			againClient, _, err := repository.GetClient(t.Context(), client.ID)
			if err != nil || againClient.LastSeenAt == nil || againClient.RevokedAt == nil ||
				!againClient.LastSeenAt.Equal(originalSeen) || !againClient.RevokedAt.Equal(originalRevoked) {
				t.Fatalf("client pointer alias = %#v err=%v", againClient, err)
			}
		})
	}
}

func TestClientRepositoryCancellationPrecedesAbsence(t *testing.T) {
	repository := NewMemoryStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := repository.GetClient(ctx, ""); StoreErrorCodeOf(err) != StoreErrorCanceled {
		t.Fatalf("canceled empty get = %v", err)
	}
	if _, err := repository.RevokeClient(ctx, "missing"); StoreErrorCodeOf(err) != StoreErrorCanceled {
		t.Fatalf("canceled revoke = %v", err)
	}
}

func TestClientRepositoryTypedOutcomesAndValidationPrecedence(t *testing.T) {
	for _, backend := range []struct {
		name string
		new  func(*testing.T) ClientRepository
	}{
		{name: "memory", new: func(*testing.T) ClientRepository { return NewMemoryStore() }},
	} {
		t.Run(backend.name, func(t *testing.T) {
			repository := backend.new(t)
			now := time.Now().UTC()
			for index, invalid := range []app.Client{
				{},
				{Name: "No token"},
				{TokenHash: "no-name"},
				{Name: "Seen", TokenHash: "seen-hash", LastSeenAt: &now},
				{Name: "Revoked", TokenHash: "revoked-hash", RevokedAt: &now},
			} {
				if candidate, err := repository.RegisterClient(t.Context(), invalid); StoreErrorCodeOf(err) != StoreErrorInvalid || !reflect.ValueOf(candidate).IsZero() {
					t.Fatalf("invalid client %d candidate=%#v err=%v", index, candidate, err)
				}
			}
			if _, err := repository.RevokeClient(t.Context(), " "); StoreErrorCodeOf(err) != StoreErrorNotFound {
				t.Fatalf("blank revoke = %v", err)
			}

			client, err := repository.RegisterClient(t.Context(), app.Client{ID: "client-outcome", Name: "Client", TokenHash: "client-outcome-hash"})
			if err != nil {
				t.Fatal(err)
			}
			if client.CreatedAt.IsZero() {
				t.Fatalf("registration candidate = %#v", client)
			}
			for index, candidate := range []app.Client{
				{ID: client.ID, Name: "Other", TokenHash: "new-token"},
				{ID: "new-client", Name: "Other", TokenHash: client.TokenHash},
			} {
				duplicate, registerErr := repository.RegisterClient(t.Context(), candidate)
				if StoreErrorCodeOf(registerErr) != StoreErrorConflict || !reflect.ValueOf(duplicate).IsZero() {
					t.Fatalf("duplicate client %d client=%#v err=%v", index, duplicate, registerErr)
				}
			}
		})
	}
}

func TestClientRepositoryCancellationAndTimeoutAcrossEveryMethod(t *testing.T) {
	for _, backend := range []struct {
		name string
		new  func(*testing.T) ClientRepository
	}{
		{name: "memory", new: func(*testing.T) ClientRepository { return NewMemoryStore() }},
	} {
		t.Run(backend.name, func(t *testing.T) {
			repository := backend.new(t)
			calls := clientRepositoryErrorCalls(repository)
			canceled, cancel := context.WithCancel(context.Background())
			cancel()
			for index, call := range calls {
				if err := call(canceled); StoreErrorCodeOf(err) != StoreErrorCanceled {
					t.Fatalf("call %d canceled error = %v code=%q", index, err, StoreErrorCodeOf(err))
				}
			}
			timedOut, timeoutCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer timeoutCancel()
			for index, call := range calls {
				if err := call(timedOut); StoreErrorCodeOf(err) != StoreErrorTimeout {
					t.Fatalf("call %d timeout error = %v code=%q", index, err, StoreErrorCodeOf(err))
				}
			}
		})
	}
}

func clientRepositoryErrorCalls(repository ClientRepository) []func(context.Context) error {
	return []func(context.Context) error{
		func(ctx context.Context) error { _, _, err := repository.GetClient(ctx, ""); return err },
		func(ctx context.Context) error { _, err := repository.RegisterClient(ctx, app.Client{}); return err },
		func(ctx context.Context) error { _, err := repository.RevokeClient(ctx, ""); return err },
		func(ctx context.Context) error { _, _, err := repository.FindClientByTokenHash(ctx, ""); return err },
		func(ctx context.Context) error { _, _, err := repository.TouchClient(ctx, ""); return err },
	}
}

func TestClientRepositoryLifecycleAndEventPointerIsolation(t *testing.T) {
	for _, backend := range []struct {
		name string
		new  func(*testing.T) testBackend
	}{
		{name: "memory", new: func(*testing.T) testBackend { return NewMemoryStore() }},
	} {
		t.Run(backend.name+"/lifecycle", func(t *testing.T) {
			repository := backend.new(t)
			client, err := repository.RegisterClient(t.Context(), app.Client{ID: "client-events", Name: "Events", TokenHash: "client-events-hash"})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := repository.TouchClient(t.Context(), client.ID); err != nil {
				t.Fatal(err)
			}
			revoked, err := repository.RevokeClient(t.Context(), client.ID)
			if err != nil {
				t.Fatal(err)
			}

			events := mustEventsAfter(t, repository, "", "")
			if got := eventTypes(events); !slices.Equal(got, []string{"client.saved", "client.revoked"}) {
				t.Fatalf("event order = %v", got)
			}
			audits := mustListAudit(t, repository, "")
			auditTypes := make([]string, 0, len(audits))
			for _, audit := range audits {
				auditTypes = append(auditTypes, audit.Type)
			}
			slices.Sort(auditTypes)
			if !slices.Equal(auditTypes, []string{"client.revoked", "client.saved"}) {
				t.Fatalf("audit set = %v", auditTypes)
			}
			if !events[0].Time.Equal(client.CreatedAt) {
				t.Fatalf("registration lifecycle timestamps = %#v", events)
			}

			revokedPayload, ok := events[1].Payload.(app.Client)
			if !ok || revokedPayload.RevokedAt == nil {
				t.Fatalf("revoked event payload = %#v", events[1].Payload)
			}
			originalRevoked := *revokedPayload.RevokedAt
			*revokedPayload.RevokedAt = revokedPayload.RevokedAt.Add(time.Hour)
			fresh := mustEventsAfter(t, repository, "", "")
			freshRevoked := fresh[1].Payload.(app.Client)
			if !freshRevoked.RevokedAt.Equal(originalRevoked) || !revoked.RevokedAt.Equal(originalRevoked) {
				t.Fatalf("event payload alias revoked=%#v", freshRevoked)
			}
		})
	}
}

func eventTypes(events []app.Event) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event.Type)
	}
	return types
}

func TestClientRepositoryNonRollbackHighWater(t *testing.T) {
	for _, backend := range []struct {
		name string
		new  func(*testing.T) (*MemoryStore, ClientRepository)
	}{
		{name: "memory", new: func(*testing.T) (*MemoryStore, ClientRepository) {
			memory := NewMemoryStore()
			return memory, memory
		}},
	} {
		t.Run(backend.name, func(t *testing.T) {
			memory, repository := backend.new(t)
			fixed := time.Date(2026, 8, 20, 6, 0, 0, 987654321, time.UTC)
			memory.clientNow = func() time.Time { return fixed }
			client, err := repository.RegisterClient(t.Context(), app.Client{ID: "client-clock", Name: "Clock", TokenHash: "client-clock-hash"})
			if err != nil {
				t.Fatal(err)
			}
			if client.CreatedAt.Nanosecond()%1000 != 0 {
				t.Fatalf("client timestamp precision = %s", client.CreatedAt)
			}

			memory.clientNow = func() time.Time { return fixed.Add(-time.Hour) }
			touched, found, err := repository.TouchClient(t.Context(), client.ID)
			if err != nil || !found || touched.LastSeenAt == nil || !touched.LastSeenAt.After(client.CreatedAt) {
				t.Fatalf("touch high-water = %#v found=%v err=%v", touched, found, err)
			}
			revoked, err := repository.RevokeClient(t.Context(), client.ID)
			if err != nil || revoked.RevokedAt == nil || !revoked.RevokedAt.After(*touched.LastSeenAt) {
				t.Fatalf("revoke high-water = %#v err=%v", revoked, err)
			}
			repeated, err := repository.RevokeClient(t.Context(), client.ID)
			if err != nil || repeated.RevokedAt == nil || !repeated.RevokedAt.After(*revoked.RevokedAt) {
				t.Fatalf("repeated revoke high-water = %#v err=%v", repeated, err)
			}
		})
	}
}

func TestClientRepositoryUnknownErrorCandidatesAreExact(t *testing.T) {
	client := app.Client{ID: "client-candidate", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID, Name: "Client", TokenHash: "token", CreatedAt: time.Now()}
	if !ClientsEqual(client, cloneClient(client)) {
		t.Fatal("exact candidate equality rejected clones")
	}
	changedClient := cloneClient(client)
	changedClient.Name = "Different"
	if ClientsEqual(client, changedClient) {
		t.Fatal("candidate equality accepted different persisted fields")
	}
	unknown := storeError(context.Background(), OperationClientRegister, StoreErrorUnknownOutcome, errors.New("commit uncertain"))
	if StoreErrorCodeOf(unknown) != StoreErrorUnknownOutcome {
		t.Fatalf("unknown candidate error = %v", unknown)
	}
}
