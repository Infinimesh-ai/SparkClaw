package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestEmailSendOperationsAreDurableAndOneWay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	file, err := NewFileStoreWithOptions(FileStoreOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	for name, repo := range map[string]EmailSendLedgerRepository{"memory": NewMemoryStore(), "file": file} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			reserve := EmailSendOperationCommand{OwnerID: "owner", Action: "reserve", Operation: EmailSendOperation{OperationID: "email_send_1", Provider: "qq_mail", State: EmailSendReserved}}
			first, err := repo.ChangeEmailSendOperation(ctx, reserve)
			if err != nil || !first.Applied || first.Operation.Version != 1 {
				t.Fatalf("reserve = %+v err=%v", first, err)
			}
			if again, err := repo.ChangeEmailSendOperation(ctx, reserve); err != nil || again.Applied {
				t.Fatalf("second reserve replaced a row: %+v err=%v", again, err)
			}
			move := func(from []string, state string) EmailSendOperationResult {
				t.Helper()
				result, err := repo.ChangeEmailSendOperation(ctx, EmailSendOperationCommand{OwnerID: "owner", Action: "transition", From: from, Operation: EmailSendOperation{OperationID: "email_send_1", State: state, ProviderMessageID: "ZC1"}})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			if !move([]string{EmailSendReserved}, EmailSendDispatched).Applied || !move([]string{EmailSendDispatched}, EmailSendSent).Applied {
				t.Fatal("forward transitions were refused")
			}
			if move([]string{EmailSendSent}, EmailSendDispatched).Applied || move([]string{EmailSendReserved}, EmailSendNotSent).Applied {
				t.Fatal("a sent operation moved again")
			}
			row, found, err := repo.GetEmailSendOperation(ctx, "owner", "email_send_1")
			if err != nil || !found || row.State != EmailSendSent || row.ProviderMessageID != "ZC1" || row.Version != 3 {
				t.Fatalf("row = %+v found=%v err=%v", row, found, err)
			}
			if _, found, _ := repo.GetEmailSendOperation(ctx, "other", "email_send_1"); found {
				t.Fatal("operation leaked across owners")
			}
			rows, err := repo.ListEmailSendOperations(ctx, "owner", []string{EmailSendSent})
			if err != nil || len(rows) != 1 {
				t.Fatalf("list = %+v err=%v", rows, err)
			}
		})
	}
	reopened, err := NewFileStoreWithOptions(FileStoreOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if row, found, err := reopened.GetEmailSendOperation(context.Background(), "owner", "email_send_1"); err != nil || !found || row.State != EmailSendSent {
		t.Fatalf("reopened row = %+v found=%v err=%v", row, found, err)
	}
}
