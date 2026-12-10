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
			clients, err := repository.ListClients(t.Context())
			if err != nil || clients == nil || len(clients) != 0 {
				t.Fatalf("empty client list = %#v err=%v", clients, err)
			}
			if _, found, err := repository.GetClient(t.Context(), " "); err != nil || found {
				t.Fatalf("empty client get found=%v err=%v", found, err)
			}
			if _, err := repository.SavePairingCode(t.Context(), app.PairingCode{}); StoreErrorCodeOf(err) != StoreErrorInvalid {
				t.Fatalf("invalid pairing save = %v", err)
			}
			pairing, err := repository.SavePairingCode(t.Context(), app.PairingCode{
				ID: " pair-a ", CodeHash: " pair-hash-a ", ExpiresAt: time.Now().UTC().Add(time.Hour),
			})
			if err != nil || pairing.ID != "pair-a" || pairing.CodeHash != "pair-hash-a" || pairing.Status != "pending" || pairing.CreatedAt.IsZero() {
				t.Fatalf("normalized pairing = %#v err=%v", pairing, err)
			}
			if _, err := repository.SavePairingCode(t.Context(), app.PairingCode{ID: "pair-a", CodeHash: "other", ExpiresAt: time.Now().UTC().Add(time.Hour)}); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("duplicate pairing ID = %v", err)
			}
			claimedPairing, client, err := repository.ClaimPairingCode(t.Context(), pairing.ID, app.Client{
				ID: " client-a ", Name: " Client A ", TokenHash: " token-a ",
			})
			if err != nil || client.ID != "client-a" || client.Name != "Client A" || client.TokenHash != "token-a" ||
				client.CreatedAt.IsZero() || claimedPairing.Status != "claimed" || claimedPairing.ClientID != client.ID || claimedPairing.ClaimedAt == nil {
				t.Fatalf("atomic claim pairing=%#v client=%#v err=%v", claimedPairing, client, err)
			}
			if _, _, err := repository.ClaimPairingCode(t.Context(), pairing.ID, app.Client{ID: "client-b", Name: "Client B", TokenHash: "token-b"}); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("repeat claim = %v", err)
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
			pairing, err := repository.SavePairingCode(t.Context(), app.PairingCode{ID: "pair-alias", CodeHash: "pair-alias-hash", ExpiresAt: time.Now().UTC().Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			claimed, client, err := repository.ClaimPairingCode(t.Context(), pairing.ID, app.Client{ID: "client-alias", Name: "Alias", TokenHash: "client-alias-hash"})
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
			originalClaimed := *claimed.ClaimedAt
			originalSeen := *touched.LastSeenAt
			originalRevoked := *revoked.RevokedAt
			*claimed.ClaimedAt = claimed.ClaimedAt.Add(time.Hour)
			*touched.LastSeenAt = touched.LastSeenAt.Add(time.Hour)
			*revoked.RevokedAt = revoked.RevokedAt.Add(time.Hour)
			againPairing, _, err := repository.GetPairingCode(t.Context(), pairing.ID)
			if err != nil || againPairing.ClaimedAt == nil || !againPairing.ClaimedAt.Equal(originalClaimed) {
				t.Fatalf("pairing pointer alias = %#v err=%v", againPairing, err)
			}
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
			invalidPairings := []app.PairingCode{
				{ID: "invalid-status", CodeHash: "hash", Status: "claimed", ExpiresAt: now.Add(time.Hour)},
				{ID: "invalid-hash", ExpiresAt: now.Add(time.Hour)},
				{ID: "invalid-expiry", CodeHash: "hash"},
				{ID: "invalid-client", CodeHash: "hash", ExpiresAt: now.Add(time.Hour), ClientID: "client"},
			}
			for index, pairing := range invalidPairings {
				if candidate, err := repository.SavePairingCode(t.Context(), pairing); StoreErrorCodeOf(err) != StoreErrorInvalid || !reflect.ValueOf(candidate).IsZero() {
					t.Fatalf("invalid pairing %d candidate=%#v err=%v", index, candidate, err)
				}
			}

			if _, _, err := repository.ClaimPairingCode(t.Context(), "missing", app.Client{}); StoreErrorCodeOf(err) != StoreErrorInvalid {
				t.Fatalf("client validation did not precede pairing lookup: %v", err)
			}
			if _, _, err := repository.ClaimPairingCode(t.Context(), "missing", app.Client{Name: "Valid", TokenHash: "valid-hash"}); StoreErrorCodeOf(err) != StoreErrorNotFound {
				t.Fatalf("missing pairing = %v", err)
			}
			if _, err := repository.RevokeClient(t.Context(), " "); StoreErrorCodeOf(err) != StoreErrorNotFound {
				t.Fatalf("blank revoke = %v", err)
			}

			pairing, err := repository.SavePairingCode(t.Context(), app.PairingCode{
				ID: "pair-outcome", CodeHash: "pair-outcome-hash", ExpiresAt: now.Add(time.Hour),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repository.SavePairingCode(t.Context(), app.PairingCode{ID: "pair-other", CodeHash: pairing.CodeHash, ExpiresAt: now.Add(time.Hour)}); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("duplicate pairing hash = %v", err)
			}
			claimed, client, err := repository.ClaimPairingCode(t.Context(), pairing.ID, app.Client{ID: "client-outcome", Name: "Client", TokenHash: "client-outcome-hash"})
			if err != nil {
				t.Fatal(err)
			}
			if claimed.ClaimedAt == nil || client.CreatedAt.IsZero() {
				t.Fatalf("claim candidates = %#v %#v", claimed, client)
			}

			for index, candidate := range []app.Client{
				{ID: client.ID, Name: "Other", TokenHash: "new-token"},
				{ID: "new-client", Name: "Other", TokenHash: client.TokenHash},
			} {
				pending, saveErr := repository.SavePairingCode(t.Context(), app.PairingCode{
					ID: app.NewID("pair_duplicate"), CodeHash: app.NewID("pair_duplicate_hash"), ExpiresAt: now.Add(time.Hour),
				})
				if saveErr != nil {
					t.Fatal(saveErr)
				}
				pairCandidate, clientCandidate, claimErr := repository.ClaimPairingCode(t.Context(), pending.ID, candidate)
				if StoreErrorCodeOf(claimErr) != StoreErrorConflict || !reflect.ValueOf(pairCandidate).IsZero() || !reflect.ValueOf(clientCandidate).IsZero() {
					t.Fatalf("duplicate client %d pairing=%#v client=%#v err=%v", index, pairCandidate, clientCandidate, claimErr)
				}
			}

			expired, err := repository.SavePairingCode(t.Context(), app.PairingCode{
				ID: "pair-expired", CodeHash: "pair-expired-hash", ExpiresAt: now.Add(-time.Second),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := repository.ClaimPairingCode(t.Context(), expired.ID, app.Client{Name: "Expired", TokenHash: "expired-token"}); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("expired claim = %v", err)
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
		func(ctx context.Context) error { _, err := repository.ListClients(ctx); return err },
		func(ctx context.Context) error { _, err := repository.RevokeClient(ctx, ""); return err },
		func(ctx context.Context) error { _, err := repository.DeleteClient(ctx, ""); return err },
		func(ctx context.Context) error { _, _, err := repository.FindClientByTokenHash(ctx, ""); return err },
		func(ctx context.Context) error { _, _, err := repository.TouchClient(ctx, ""); return err },
		func(ctx context.Context) error {
			_, err := repository.SavePairingCode(ctx, app.PairingCode{})
			return err
		},
		func(ctx context.Context) error { _, _, err := repository.GetPairingCode(ctx, ""); return err },
		func(ctx context.Context) error {
			_, _, err := repository.ClaimPairingCode(ctx, "", app.Client{})
			return err
		},
	}
}

func TestClientRepositoryOrderingLifecycleAndEventPointerIsolation(t *testing.T) {
	created := time.Date(2026, 8, 20, 5, 0, 0, 123456789, time.UTC)
	memory := NewMemoryStore()
	for _, seed := range []struct {
		client app.Client
		at     time.Time
	}{
		{client: app.Client{ID: "client-b", Name: "B", TokenHash: "hash-b", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID}, at: created},
		{client: app.Client{ID: "client-a", Name: "A", TokenHash: "hash-a", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID}, at: created},
		{client: app.Client{ID: "client-c", Name: "C", TokenHash: "hash-c", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID}, at: created.Add(time.Hour)},
	} {
		memory.clientNow = func() time.Time { return seed.at }
		if _, err := memory.RegisterClient(t.Context(), seed.client); err != nil {
			t.Fatal(err)
		}
	}
	memory.clientNow = time.Now
	t.Run("memory/ordering", func(t *testing.T) {
		listed, err := memory.ListClients(t.Context())
		if err != nil || len(listed) != 3 || listed[0].ID != "client-c" || listed[1].ID != "client-a" || listed[2].ID != "client-b" {
			t.Fatalf("ordered clients = %#v err=%v", listed, err)
		}
	})

	for _, backend := range []struct {
		name string
		new  func(*testing.T) testBackend
	}{
		{name: "memory", new: func(*testing.T) testBackend { return NewMemoryStore() }},
	} {
		t.Run(backend.name+"/lifecycle", func(t *testing.T) {
			repository := backend.new(t)
			pairing, err := repository.SavePairingCode(t.Context(), app.PairingCode{ID: "pair-events", CodeHash: "pair-events-hash", ExpiresAt: time.Now().Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			claimed, client, err := repository.ClaimPairingCode(t.Context(), pairing.ID, app.Client{ID: "client-events", Name: "Events", TokenHash: "client-events-hash"})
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
			if got := eventTypes(events); !slices.Equal(got, []string{"pairing_code.created", "client.saved", "pairing_code.claimed", "client.revoked"}) {
				t.Fatalf("event order = %v", got)
			}
			audits := mustListAudit(t, repository, "")
			auditTypes := make([]string, 0, len(audits))
			for _, audit := range audits {
				auditTypes = append(auditTypes, audit.Type)
			}
			slices.Sort(auditTypes)
			if !slices.Equal(auditTypes, []string{"client.revoked", "client.saved", "pairing_code.claimed", "pairing_code.created"}) {
				t.Fatalf("audit set = %v", auditTypes)
			}
			if !events[1].Time.Equal(events[2].Time) || !events[1].Time.Equal(client.CreatedAt) || !events[2].Time.Equal(*claimed.ClaimedAt) {
				t.Fatalf("claim lifecycle timestamps = %#v", events)
			}

			claimedPayload, ok := events[2].Payload.(app.PairingCode)
			if !ok || claimedPayload.ClaimedAt == nil {
				t.Fatalf("claimed event payload = %#v", events[2].Payload)
			}
			revokedPayload, ok := events[3].Payload.(app.Client)
			if !ok || revokedPayload.RevokedAt == nil {
				t.Fatalf("revoked event payload = %#v", events[3].Payload)
			}
			originalClaimed := *claimedPayload.ClaimedAt
			originalRevoked := *revokedPayload.RevokedAt
			*claimedPayload.ClaimedAt = claimedPayload.ClaimedAt.Add(time.Hour)
			*revokedPayload.RevokedAt = revokedPayload.RevokedAt.Add(time.Hour)
			fresh := mustEventsAfter(t, repository, "", "")
			freshClaimed := fresh[2].Payload.(app.PairingCode)
			freshRevoked := fresh[3].Payload.(app.Client)
			if !freshClaimed.ClaimedAt.Equal(originalClaimed) || !freshRevoked.RevokedAt.Equal(originalRevoked) || !revoked.RevokedAt.Equal(originalRevoked) {
				t.Fatalf("event payload alias claimed=%#v revoked=%#v", freshClaimed, freshRevoked)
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
			pairing, err := repository.SavePairingCode(t.Context(), app.PairingCode{ID: "pair-clock", CodeHash: "pair-clock-hash", ExpiresAt: fixed.Add(time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			if pairing.CreatedAt.Nanosecond()%1000 != 0 {
				t.Fatalf("pairing timestamp precision = %s", pairing.CreatedAt)
			}

			memory.clientNow = func() time.Time { return fixed.Add(-time.Hour) }
			claimed, client, err := repository.ClaimPairingCode(t.Context(), pairing.ID, app.Client{ID: "client-clock", Name: "Clock", TokenHash: "client-clock-hash"})
			if err != nil {
				t.Fatal(err)
			}
			if claimed.ClaimedAt == nil || !claimed.ClaimedAt.After(pairing.CreatedAt) || !client.CreatedAt.Equal(*claimed.ClaimedAt) {
				t.Fatalf("claim high-water pairing=%#v client=%#v", claimed, client)
			}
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
	pairing := app.PairingCode{ID: "pair-candidate", CodeHash: "hash", Status: "pending", ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}
	client := app.Client{ID: "client-candidate", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID, Name: "Client", TokenHash: "token", CreatedAt: time.Now()}
	if !PairingCodesEqual(pairing, clonePairingCode(pairing)) || !ClientsEqual(client, cloneClient(client)) {
		t.Fatal("exact candidate equality rejected clones")
	}
	changedPairing := clonePairingCode(pairing)
	changedPairing.CodeHash = "different"
	changedClient := cloneClient(client)
	changedClient.Name = "Different"
	if PairingCodesEqual(pairing, changedPairing) || ClientsEqual(client, changedClient) {
		t.Fatal("candidate equality accepted different persisted fields")
	}
	unknown := storeError(context.Background(), OperationPairingCodeClaim, StoreErrorUnknownOutcome, errors.New("commit uncertain"))
	if StoreErrorCodeOf(unknown) != StoreErrorUnknownOutcome {
		t.Fatalf("unknown candidate error = %v", unknown)
	}
}
