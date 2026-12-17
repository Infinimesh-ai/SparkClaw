package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// Two files a phone uploaded over the link layer, then "the file": the run
// asks on a choice card, and answering the card over the link layer goes on
// with the chosen upload.
func TestLinkUploadedFilesAskOnAChoiceCard(t *testing.T) {
	b := newLinkTestBackend(t)
	phone, _, rec, events := newLinkTestDevice(t, b, contract.ClassPhone, contract.Conditions{Attachments: true, Screen: contract.ScreenSmall})
	writeLinkDirectory(t, b.stateDir, rec)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	phone.Start(ctx)
	defer phone.Close()
	if err := phone.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	var header contract.SessionHeader
	if err := phone.Request(ctx, contract.OpSessionCreate, contract.SessionCreateParams{Title: "files", ClientRequestID: "files-1"}, &header); err != nil {
		t.Fatal(err)
	}
	var sub contract.RunSubscribeResult
	if err := phone.Request(ctx, contract.OpRunSubscribe, contract.RunSubscribeParams{SessionID: header.ID}, &sub); err != nil {
		t.Fatal(err)
	}
	refs := make([]contract.AttachmentRef, 0, 2)
	for _, name := range []string{"apple-plan.txt", "bike-plan.txt"} {
		content := []byte(name + " content")
		sum := sha256.Sum256(content)
		var up contract.ObjectUploadState
		if err := phone.Request(ctx, contract.OpObjectUploadBegin, contract.ObjectUploadBeginParams{UploadKey: "up-" + name, Name: name, Size: int64(len(content)), ContentType: "text/plain", SHA256: hex.EncodeToString(sum[:]), SessionID: header.ID}, &up); err != nil {
			t.Fatal(err)
		}
		if err := phone.Request(ctx, contract.OpObjectUploadChunk, contract.ObjectUploadChunkParams{UploadID: up.UploadID, Data: content}, &up); err != nil {
			t.Fatal(err)
		}
		if err := phone.Request(ctx, contract.OpObjectUploadCommit, contract.ObjectUploadCommitParams{UploadID: up.UploadID}, &up); err != nil || up.ObjectID == "" {
			t.Fatalf("commit %+v %v", up, err)
		}
		refs = append(refs, contract.AttachmentRef{ObjectID: up.ObjectID})
	}
	final := func(runID string) *contract.RunStatus {
		t.Helper()
		deadline := time.After(40 * time.Second)
		for {
			select {
			case f := <-events:
				var ev contract.RunEvent
				if f.Topic == contract.TopicRun && json.Unmarshal(f.Data, &ev) == nil && ev.Kind == "final" && ev.Status != nil && ev.RunID == runID {
					return ev.Status
				}
			case <-deadline:
				r, _, _ := b.server.store.GetRun(ctx, runID)
				t.Fatalf("no final event for %s: state=%s summary=%q", runID, r.State, r.Summary)
			}
		}
	}
	var sent contract.MessageSendResult
	if err := phone.Request(ctx, contract.OpMessageSend, contract.MessageSendParams{SessionID: header.ID, ClientMessageID: "files-msg-1", Content: "两个计划", Attachments: refs}, &sent); err != nil {
		t.Fatal(err)
	}
	final(sent.RunID)
	if err := phone.Request(ctx, contract.OpMessageSend, contract.MessageSendParams{SessionID: header.ID, ClientMessageID: "files-msg-2", Content: "把刚才的文件发给我"}, &sent); err != nil {
		t.Fatal(err)
	}
	asked := final(sent.RunID)
	if asked.State != contract.RunApprovalPending || len(asked.PendingApprovals) != 1 {
		t.Fatalf("no choice card: %+v", asked)
	}
	card, found, err := b.server.store.GetApproval(ctx, asked.PendingApprovals[0].ID)
	if err != nil || !found || card.InputForm == nil {
		t.Fatalf("card %+v found=%v err=%v", card, found, err)
	}
	choice := ""
	for _, option := range card.InputForm.Entries[0].Fields[0].Options {
		if option.Label == "bike-plan.txt" {
			choice = option.Value
		}
	}
	if choice == "" {
		t.Fatalf("options %+v", card.InputForm.Entries[0].Fields[0].Options)
	}
	inputs, _ := json.Marshal(app.ApprovalInputSubmission{Digest: card.InputFormDigest, SchemaVersion: app.ApprovalInputSchemaVersion, Inputs: app.ApprovalInputValues{"clarification": {"choice": choice}}})
	// The phone gives up waiting (cancels its request) as soon as the answer
	// is recorded; the chosen continuation still runs to its end.
	resolveCtx, cancelResolve := context.WithCancel(ctx)
	go func() {
		for resolveCtx.Err() == nil {
			if current, ok, _ := b.server.store.GetApproval(ctx, card.ID); ok && current.Status != app.ApprovalStatusPending {
				cancelResolve()
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	_ = phone.Request(resolveCtx, contract.OpApprovalResolve, contract.ApprovalResolveParams{ApprovalID: card.ID, Decision: "approve", Inputs: inputs, IdempotencyKey: "pick-bike"}, nil)
	cancelResolve()
	done := final(sent.RunID)
	if done.State != contract.RunCompleted || done.FinalMessage == nil || len(done.FinalMessage.Attachments) != 1 || done.FinalMessage.Attachments[0].Name != "bike-plan.txt" {
		raw, _ := json.Marshal(done)
		t.Fatalf("the chosen upload was not sent: %s", raw)
	}
}
