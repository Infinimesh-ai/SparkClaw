package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type ledgerRetentionBackend interface {
	LedgerRetentionRepository
	DeliveryRecordRepository
	MedicineRepository
	ISCPOnboardingRepository
	ClientRepository
	EvaluationRepository
}

func TestLedgerRetentionPrunesOnlyRowsPastTheirWindow(t *testing.T) {
	backends := []struct {
		name         string
		open         func(*testing.T) ledgerRetentionBackend
		receiptCount func(*testing.T, ledgerRetentionBackend, string) int
	}{
		{
			name: "memory",
			open: func(*testing.T) ledgerRetentionBackend { return NewMemoryStore() },
			receiptCount: func(t *testing.T, backend ledgerRetentionBackend, owner string) int {
				memory := backend.(*MemoryStore)
				memory.mu.RLock()
				defer memory.mu.RUnlock()
				state := memory.medicineBoxes[owner]
				if state.ReceiptCount != len(state.Receipts)+len(state.Imports) {
					t.Fatalf("memory receipt count %d disagrees with %d receipts", state.ReceiptCount, len(state.Receipts)+len(state.Imports))
				}
				return state.ReceiptCount
			},
		},
		{
			name: "postgres",
			open: func(t *testing.T) ledgerRetentionBackend {
				repository, err := NewPostgresStore(t.Context(), newPostgresMigrationTestSchema(t))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(repository.Close)
				return repository
			},
			receiptCount: func(t *testing.T, backend ledgerRetentionBackend, owner string) int {
				var count, rows int
				if err := backend.(*PostgresStore).db.QueryRow(t.Context(), `
					SELECT s.receipt_count, (SELECT count(*) FROM medicine_operation_receipts r WHERE r.owner_id = s.owner_id)
					FROM medicine_box_state s WHERE s.owner_id = $1`, owner).Scan(&count, &rows); err != nil {
					t.Fatal(err)
				}
				if count != rows {
					t.Fatalf("postgres receipt_count %d disagrees with %d receipt rows", count, rows)
				}
				return count
			},
		},
	}
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			repository := backend.open(t)
			ctx := t.Context()
			now := time.Now().UTC()

			for _, record := range []app.MessageReceiveRecord{
				{ID: "receive-old", OwnerID: "owner", ActorID: "actor", SourceEndpointID: "endpoint", NativeMessageID: "native-old", Status: "processed"},
			} {
				if _, err := repository.SaveMessageReceive(ctx, record); err != nil {
					t.Fatal(err)
				}
			}
			for _, record := range []app.MessageDeliveryRecord{
				{ID: "delivery-sent", OwnerID: "owner", ActorID: "actor", Status: app.DeliverySucceeded, ContentDigest: "sha256:a",
					Request: app.DeliveryRequest{IdempotencyKey: "key-sent", Target: "endpoint", ContentDigest: "sha256:a"}},
				{ID: "delivery-unknown", OwnerID: "owner", ActorID: "actor", Status: app.DeliveryOutcomeUnknown, ContentDigest: "sha256:b",
					Request: app.DeliveryRequest{IdempotencyKey: "key-unknown", Target: "endpoint", ContentDigest: "sha256:b"}},
			} {
				if _, err := repository.SaveMessageDelivery(ctx, record); err != nil {
					t.Fatal(err)
				}
			}
			for _, update := range []app.ChannelInboxUpdate{
				{ID: "inbox-done", BindingID: "binding", Channel: "telegram", ExternalID: "1", Status: "completed", Payload: json.RawMessage(`{}`)},
				{ID: "inbox-pending", BindingID: "binding", Channel: "telegram", ExternalID: "2", Status: "pending", Payload: json.RawMessage(`{}`)},
				{ID: "inbox-retry", BindingID: "binding", Channel: "telegram", ExternalID: "3", Status: "retry_wait", Payload: json.RawMessage(`{}`)},
			} {
				if _, err := repository.SaveChannelInboxUpdate(ctx, update); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := repository.ApplyMedicineBatch(ctx, "medicine-owner", medicineTestBatch("medicine-op", 1)); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.SaveISCPOnboarding(ctx, testISCPOnboarding(now, "onboarding-old", "owner")); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.SavePairingCode(ctx, app.PairingCode{ID: "pair-old", CodeHash: "pair-hash", ExpiresAt: now.Add(5 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			completed := now
			if _, err := repository.SaveEvalRun(ctx, app.EvalRun{ID: "eval-old", Profile: "smoke", Status: "passed", Summary: "ok", StartedAt: now, CompletedAt: &completed}); err != nil {
				t.Fatal(err)
			}

			prune := func(at time.Time, want LedgerPruneResult) {
				t.Helper()
				got, err := repository.PruneLedgers(ctx, at, 0)
				if err != nil || got != want {
					t.Fatalf("PruneLedgers(%s) = %+v err=%v, want %+v", at.Sub(now), got, err, want)
				}
			}
			present := func(name string, found bool, err error, want bool) {
				t.Helper()
				if err != nil || found != want {
					t.Fatalf("%s present=%v err=%v, want %v", name, found, err, want)
				}
			}

			// Nothing is past any window yet, including just before the
			// shortest one.
			prune(now, LedgerPruneResult{})
			prune(now.Add(ChannelInboxRetention-time.Hour), LedgerPruneResult{})

			// Past the 7-day windows: the finished inbox row and the expired
			// pairing code go; live inbox work stays.
			prune(now.Add(ChannelInboxRetention+time.Hour), LedgerPruneResult{ChannelInboxUpdates: 1, PairingCodes: 1})
			_, found, err := repository.GetChannelInboxUpdate(ctx, "inbox-done")
			present("finished inbox", found, err, false)
			_, found, err = repository.GetChannelInboxUpdate(ctx, "inbox-pending")
			present("pending inbox", found, err, true)
			_, found, err = repository.GetPairingCode(ctx, "pair-old")
			present("pairing code", found, err, false)
			_, found, err = repository.GetMessageReceive(ctx, "receive-old")
			present("receive record", found, err, true)

			// Past the 30-day windows: receive, sent delivery and onboarding
			// go; the delivery whose outcome is unknown stays for
			// reconciliation.
			prune(now.Add(MessageReceiveRetention+time.Hour), LedgerPruneResult{MessageReceives: 1, MessageDeliveries: 1, ISCPOnboardings: 1})
			_, found, err = repository.GetMessageReceive(ctx, "receive-old")
			present("receive record", found, err, false)
			_, found, err = repository.GetMessageDelivery(ctx, "delivery-sent")
			present("sent delivery", found, err, false)
			_, found, err = repository.GetMessageDelivery(ctx, "delivery-unknown")
			present("unknown delivery", found, err, true)
			_, found, err = repository.GetISCPOnboarding(ctx, "onboarding-old")
			present("onboarding", found, err, false)
			_, found, err = repository.GetMedicineOperation(ctx, "medicine-owner", "medicine-op")
			present("medicine receipt", found, err, true)
			if count := backend.receiptCount(t, repository, "medicine-owner"); count != 1 {
				t.Fatalf("receipt count before medicine window = %d", count)
			}

			// Past the 90-day windows: the medicine receipt and the
			// evaluation run go, and the receipt count follows.
			prune(now.Add(MedicineReceiptRetention+time.Hour), LedgerPruneResult{MedicineReceipts: 1, EvalRuns: 1})
			_, found, err = repository.GetMedicineOperation(ctx, "medicine-owner", "medicine-op")
			present("medicine receipt", found, err, false)
			if count := backend.receiptCount(t, repository, "medicine-owner"); count != 0 {
				t.Fatalf("receipt count after medicine window = %d", count)
			}
			_, found, err = repository.GetEvalRun(ctx, "eval-old")
			present("eval run", found, err, false)
			box, err := repository.ReadMedicineBox(ctx, "medicine-owner")
			if err != nil || len(box.Items) != 1 {
				t.Fatalf("inventory after receipt pruning = %+v err=%v", box, err)
			}

			// Live work and unknown outcomes are never aged out.
			prune(now.Add(10*365*24*time.Hour), LedgerPruneResult{})
			for _, id := range []string{"inbox-pending", "inbox-retry"} {
				_, found, err = repository.GetChannelInboxUpdate(ctx, id)
				present(id, found, err, true)
			}
			_, found, err = repository.GetMessageDelivery(ctx, "delivery-unknown")
			present("unknown delivery", found, err, true)
		})
	}
}

func TestLedgerRetentionBoundsOneSweep(t *testing.T) {
	repository := NewMemoryStore()
	ctx := t.Context()
	for _, id := range []string{"a", "b", "c"} {
		if _, err := repository.SaveMessageReceive(ctx, app.MessageReceiveRecord{ID: "receive-" + id, SourceEndpointID: "endpoint", NativeMessageID: id, Status: "processed"}); err != nil {
			t.Fatal(err)
		}
	}
	later := time.Now().Add(MessageReceiveRetention + time.Hour)
	if got, err := repository.PruneLedgers(ctx, later, 2); err != nil || got.MessageReceives != 2 {
		t.Fatalf("bounded sweep = %+v err=%v", got, err)
	}
	if got, err := repository.PruneLedgers(ctx, later, 2); err != nil || got.MessageReceives != 1 {
		t.Fatalf("second sweep = %+v err=%v", got, err)
	}
}
