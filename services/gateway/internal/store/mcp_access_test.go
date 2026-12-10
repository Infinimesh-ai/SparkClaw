package store

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestMCPAccessTicketRedemptionIsAtomicAndDeviceBound(t *testing.T) {
	st := NewMemoryStore()
	now := time.Now().UTC()
	ticket, err := st.SaveMCPAccessTicket(t.Context(), testMCPAccessTicket(now, "secret-hash"))
	if err != nil {
		t.Fatal(err)
	}
	peer := app.MCPPeerIdentity{DomainID: ticket.DomainID, DeviceID: "device-a", KeyThumbprint: "thumb-a", ISCPSessionID: "iscp-a"}

	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.RedeemMCPAccessTicket(t.Context(), ticket.SecretHash, peer, now.Add(time.Second))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if !errors.Is(err, ErrMCPAccessTicketInvalid) {
			t.Fatalf("unexpected redemption error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("successful redemptions = %d, want 1", succeeded)
	}
	binding, ok := mustFindMCPBindingForPeer(t, st, peer.DomainID, peer.DeviceID, peer.KeyThumbprint)
	if !ok || binding.OwnerID != ticket.OwnerID || binding.ActorID != ticket.ActorID || binding.RequesterDeviceID == binding.ActorID {
		t.Fatalf("binding did not preserve requester/executor separation: %#v ok=%v", binding, ok)
	}
	if session, ok := mustGetSession(t, st, binding.LinkedSessionID); !ok || !session.Hidden || session.OwnerID != binding.OwnerID || session.Title != "AI · device-a" || session.Source != "mcp" {
		t.Fatalf("binding session was not created atomically: %#v ok=%v", session, ok)
	}
	if sessions := mustListSessions(t, st); len(sessions) != 0 {
		t.Fatalf("binding conversation was visible in the ordinary session list: %#v", sessions)
	}
	if _, ok := mustFindMCPBindingForPeer(t, st, peer.DomainID, "device-b", peer.KeyThumbprint); ok {
		t.Fatal("device substitution found a binding")
	}
}

func TestMCPOperationIdempotencyRejectsChangedRequest(t *testing.T) {
	st := NewMemoryStore()
	first, created, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: "binding-a", IdempotencyKey: "same", Fingerprint: "fp-a"})
	if err != nil || !created {
		t.Fatalf("first operation: %#v created=%v err=%v", first, created, err)
	}
	if replay, created, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: "binding-a", IdempotencyKey: "same", Fingerprint: "fp-a"}); err != nil || created || replay.ID != first.ID {
		t.Fatalf("same replay mismatch: %#v created=%v err=%v", replay, created, err)
	}
	if _, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: "binding-a", IdempotencyKey: "same", Fingerprint: "fp-b"}); !errors.Is(err, ErrMCPOperationConflict) {
		t.Fatalf("changed replay error = %v", err)
	}
}

func TestMCPBindingRevocationTerminatesOnlyNonterminalOperations(t *testing.T) {
	st := NewMemoryStore()
	now := time.Now().UTC()
	ticket, err := st.SaveMCPAccessTicket(t.Context(), testMCPAccessTicket(now, "revoke-binding-hash"))
	if err != nil {
		t.Fatal(err)
	}
	binding, err := st.RedeemMCPAccessTicket(t.Context(), ticket.SecretHash, app.MCPPeerIdentity{
		DomainID: ticket.DomainID, DeviceID: "device-revoke", KeyThumbprint: "thumb-revoke", ISCPSessionID: "iscp-revoke",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	running, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: binding.ID, IdempotencyKey: "running", Fingerprint: "running"})
	if err != nil {
		t.Fatal(err)
	}
	completedAt := now.Add(-time.Second)
	succeeded, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{
		BindingID: binding.ID, IdempotencyKey: "succeeded", Fingerprint: "succeeded",
		State: app.MCPOperationSucceeded, CompletedAt: &completedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RevokeMCPBinding(t.Context(), binding.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	running, _ = mustGetMCPOperation(t, st, running.ID)
	if running.State != app.MCPOperationRevoked || running.ErrorCode != "binding_revoked" || running.CompletedAt == nil {
		t.Fatalf("running operation did not become revoked: %#v", running)
	}
	succeeded, _ = mustGetMCPOperation(t, st, succeeded.ID)
	if succeeded.State != app.MCPOperationSucceeded || succeeded.CompletedAt == nil || !succeeded.CompletedAt.Equal(normalizeMCPTime(completedAt)) {
		t.Fatalf("terminal operation changed during revocation: %#v", succeeded)
	}
}

func TestMCPAccessRecordsCanBeDeletedIndividuallyAndByOwner(t *testing.T) {
	testMCPAccessRecordDeletion(t, NewMemoryStore())
}

func testMCPAccessRecordDeletion(t *testing.T, st testBackend) {
	t.Helper()
	now := time.Now().UTC()
	expired := testMCPAccessTicket(now, "expired-delete-hash")
	expired.Status = app.MCPAccessExpired
	expired, err := st.SaveMCPAccessTicket(t.Context(), expired)
	if err != nil {
		t.Fatal(err)
	}
	deletedTicket, err := st.DeleteMCPAccessTicket(t.Context(), app.DefaultOwnerID, expired.ID)
	if err != nil || deletedTicket.Status != app.MCPAccessExpired {
		t.Fatalf("delete expired ticket: ticket=%#v err=%v", deletedTicket, err)
	}
	if _, ok := mustGetMCPAccessTicket(t, st, expired.ID); ok {
		t.Fatal("deleted expired ticket is still available")
	}

	consumed, err := st.SaveMCPAccessTicket(t.Context(), testMCPAccessTicket(now, "consumed-delete-hash"))
	if err != nil {
		t.Fatal(err)
	}
	binding, err := st.RedeemMCPAccessTicket(t.Context(), consumed.SecretHash, app.MCPPeerIdentity{
		DomainID: consumed.DomainID, DeviceID: "delete-device", KeyThumbprint: "delete-thumb", ISCPSessionID: "delete-iscp",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	operation, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: binding.ID, IdempotencyKey: "delete", Fingerprint: "delete"})
	if err != nil {
		t.Fatal(err)
	}
	deletedBinding, err := st.DeleteMCPBinding(t.Context(), app.DefaultOwnerID, binding.ID)
	if err != nil || deletedBinding.ID != binding.ID {
		t.Fatalf("delete binding: binding=%#v err=%v", deletedBinding, err)
	}
	if _, ok := mustGetMCPBinding(t, st, binding.ID); ok {
		t.Fatal("deleted binding is still available")
	}
	if _, ok := mustGetMCPOperation(t, st, operation.ID); ok {
		t.Fatal("binding deletion retained its MCP operation")
	}
	if _, ok := mustGetSession(t, st, binding.LinkedSessionID); !ok {
		t.Fatal("binding record deletion removed conversation history")
	}

	activeTicket, err := st.SaveMCPAccessTicket(t.Context(), testMCPAccessTicket(now, "bulk-active-hash"))
	if err != nil {
		t.Fatal(err)
	}
	activeBinding, err := st.RedeemMCPAccessTicket(t.Context(), activeTicket.SecretHash, app.MCPPeerIdentity{
		DomainID: activeTicket.DomainID, DeviceID: "bulk-device", KeyThumbprint: "bulk-thumb", ISCPSessionID: "bulk-iscp",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	bulkOperation, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: activeBinding.ID, IdempotencyKey: "bulk", Fingerprint: "bulk"})
	if err != nil {
		t.Fatal(err)
	}
	other := testMCPAccessTicket(now, "other-owner-hash")
	other.OwnerID, other.ActorID = "owner-other", "owner-other"
	other, err = st.SaveMCPAccessTicket(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}

	deleted, err := st.DeleteMCPAccessRecords(t.Context(), app.DefaultOwnerID)
	if err != nil || deleted.DeletedTickets != 2 || deleted.DeletedBindings != 1 {
		t.Fatalf("delete all owner records: deleted=%#v err=%v", deleted, err)
	}
	if len(mustListMCPAccessTickets(t, st, app.DefaultOwnerID)) != 0 || len(mustListMCPBindings(t, st, app.DefaultOwnerID)) != 0 {
		t.Fatal("owner records remain after delete all")
	}
	if _, ok := mustGetMCPOperation(t, st, bulkOperation.ID); ok {
		t.Fatal("delete all retained an operation for a deleted binding")
	}
	if _, ok := mustGetMCPAccessTicket(t, st, other.ID); !ok {
		t.Fatal("delete all removed another owner's ticket")
	}
}

func TestMemoryStoreMCPRecordsCannotBeMutatedOutsideStore(t *testing.T) {
	st := NewMemoryStore()
	now := time.Now().UTC()
	ticket, err := st.SaveMCPAccessTicket(t.Context(), app.MCPAccessTicket{
		SchemaVersion: app.MCPAccessTicketSchemaVersion, SecretHash: "clone-secret", DomainID: "domain-a", Scope: app.MCPAccessConversation,
		Status: app.MCPAccessPending, MaxUses: 1, IssuedAt: now, ExpiresAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	storedTicket, _ := mustGetMCPAccessTicket(t, st, ticket.ID)
	if storedTicket.Scope != app.MCPAccessConversation {
		t.Fatalf("ticket mutation escaped Store boundary: %#v", storedTicket)
	}
	binding, err := st.RedeemMCPAccessTicket(t.Context(), "clone-secret", app.MCPPeerIdentity{
		DomainID: "domain-a", DeviceID: "device-a", KeyThumbprint: "thumb-a", ISCPSessionID: "iscp-a",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	storedBinding, _ := mustGetMCPBinding(t, st, binding.ID)
	if storedBinding.Scope != app.MCPAccessConversation {
		t.Fatalf("binding mutation escaped Store boundary: %#v", storedBinding)
	}
	operation, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{
		BindingID: binding.ID, IdempotencyKey: "clone-operation", Fingerprint: "clone-fingerprint",
		Invocation: app.MCPInvocationContext{Arguments: map[string]any{
			"nested": map[string]any{"value": "original"}, "items": []any{map[string]any{"value": "original"}},
		}},
		Result: []byte(`{"value":"original"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	operation.Invocation.Arguments["nested"].(map[string]any)["value"] = "changed"
	operation.Invocation.Arguments["items"].([]any)[0].(map[string]any)["value"] = "changed"
	operation.Result[0] = '['
	storedOperation, _ := mustGetMCPOperation(t, st, operation.ID)
	if storedOperation.Invocation.Arguments["nested"].(map[string]any)["value"] != "original" ||
		storedOperation.Invocation.Arguments["items"].([]any)[0].(map[string]any)["value"] != "original" ||
		string(storedOperation.Result) != `{"value":"original"}` {
		t.Fatalf("operation mutation escaped Store boundary: %#v", storedOperation)
	}
}

func mustGetMCPAccessTicket(t testing.TB, repository MCPRepository, id string) (app.MCPAccessTicket, bool) {
	t.Helper()
	ticket, found, err := repository.GetMCPAccessTicket(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return ticket, found
}

func mustFindMCPAccessTicketBySecretHash(t testing.TB, repository MCPRepository, secretHash string) (app.MCPAccessTicket, bool) {
	t.Helper()
	ticket, found, err := repository.FindMCPAccessTicketBySecretHash(t.Context(), secretHash)
	if err != nil {
		t.Fatal(err)
	}
	return ticket, found
}

func mustListMCPAccessTickets(t testing.TB, repository MCPRepository, ownerID string) []app.MCPAccessTicket {
	t.Helper()
	tickets, err := repository.ListMCPAccessTickets(t.Context(), ownerID)
	if err != nil {
		t.Fatal(err)
	}
	return tickets
}

func mustGetMCPBinding(t testing.TB, repository MCPRepository, id string) (app.MCPBinding, bool) {
	t.Helper()
	binding, found, err := repository.GetMCPBinding(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return binding, found
}

func mustFindMCPBindingForPeer(t testing.TB, repository MCPRepository, domainID, deviceID, thumbprint string) (app.MCPBinding, bool) {
	t.Helper()
	binding, found, err := repository.FindMCPBindingForPeer(t.Context(), domainID, deviceID, thumbprint)
	if err != nil {
		t.Fatal(err)
	}
	return binding, found
}

func mustListMCPBindings(t testing.TB, repository MCPRepository, ownerID string) []app.MCPBinding {
	t.Helper()
	bindings, err := repository.ListMCPBindings(t.Context(), ownerID)
	if err != nil {
		t.Fatal(err)
	}
	return bindings
}

func mustGetMCPOperation(t testing.TB, repository MCPRepository, id string) (app.MCPOperation, bool) {
	t.Helper()
	operation, found, err := repository.GetMCPOperation(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return operation, found
}

func testMCPAccessTicket(now time.Time, secretHash string) app.MCPAccessTicket {
	return app.MCPAccessTicket{
		SchemaVersion: app.MCPAccessTicketSchemaVersion, SecretHash: secretHash, OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID,
		DomainID: "domain-a", Scope: app.MCPAccessConversation, Status: app.MCPAccessPending, MaxUses: 1,
		IssuedAt: now, ExpiresAt: now.Add(time.Minute),
	}
}

func testISCPOnboarding(now time.Time, id, ownerID string) app.ISCPOnboarding {
	return app.ISCPOnboarding{
		SchemaVersion: app.ISCPOnboardingSchemaVersion, ID: id, OwnerID: ownerID, ActorID: ownerID,
		DisplayName: "External gateway", DomainID: "domain-a", AuthorityRef: "authority-ref-" + id, TicketID: "pairing-ticket-" + id,
		TicketType: "iscp.pairing_ticket.v2", RelayID: "relay-a", TrustRootID: "root-a", MaxUses: 1,
		Status: app.ISCPOnboardingTicketIssued, TicketIssuedAt: now, TicketExpiresAt: now.Add(10 * time.Minute), CreatedAt: now, UpdatedAt: now,
	}
}
