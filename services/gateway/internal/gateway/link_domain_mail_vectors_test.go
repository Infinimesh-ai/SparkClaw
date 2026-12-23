package gateway

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailmanagement"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mailsync"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// mailVectorsPath has the shapes of the mail domain's answers that show mail.
// JingSi answers these methods from the data zone; it drops what a model made
// and must keep the names and kinds of everything else.
const mailVectorsPath = "../../../link/contract/testdata/mail-domain.json"

type mailVector struct {
	Name   string `json:"name"`
	Method string `json:"method"`
	Status int    `json:"status"`
	Shape  any    `json:"shape"`
}

// TestLinkMailDomainVectors compares the answers with the file, which is
// rewritten when SPARKCLAW_WRITE_MAIL_VECTORS is 1.
func TestLinkMailDomainVectors(t *testing.T) {
	server, f := newLinkMailFixture(t, "memory")
	projection := server.emailManagement
	sync, err := mailsync.New(filepath.Join(f.root, "mail-sync"), mailsync.Repository{OwnerStatus: projection.ClientSyncOwnerStatus, Mailbox: projection.ClientSyncMailbox, Mailboxes: projection.ClientSyncMailboxes}, projection)
	f.must(err)
	server.mailSync = sync
	mail := f.receive("vector-first", time.Now().Add(-time.Hour))
	f.receive("vector-second", time.Now())
	changed, err := projection.ChangeAssignment(t.Context(), store.EmailManualAssignment{EmailCommand: f.command(), MailID: mail.ID, Title: "Vector event", ExpectedVersion: mail.InputVersion})
	f.must(err)
	box, conversation := f.box.ID, map[string]any{"conversation": changed.ConversationID}

	vectors := []mailVector{}
	call := func(name, method string, args map[string]any, change bool) any {
		t.Helper()
		key := ""
		if change {
			key = newLinkUUID()
		}
		got, err := linkDirect(t.Context(), server, method, args, key)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var body any
		f.must(json.Unmarshal(got.Body, &body))
		if object, ok := body.(map[string]any); ok {
			delete(object, "capacity") // depends on the machine
		}
		vectors = append(vectors, mailVector{Name: name, Method: method, Status: got.Status, Shape: goalShape(body)})
		return body
	}
	call("mailboxes", "mail.mailboxes", nil, false)
	call("conversations", "mail.conversations.list", map[string]any{"limit": 1}, false)
	call("conversation", "mail.conversations.get", conversation, false)
	call("conversation messages", "mail.conversations.messages", conversation, false)
	call("message", "mail.message", map[string]any{"mail": mail.ID}, false)
	call("render preview", "mail.render_preview", map[string]any{"mail": mail.ID}, false)
	call("sent sources", "mail.sent_sources", map[string]any{"mailbox_id": box}, false)
	call("sync snapshot", "mail.sync", map[string]any{"mailbox": box, "cursor": "", "limit": 10}, false)
	call("sync status", "mail.sync.status", nil, false)
	call("sync warnings", "mail.sync.warnings", map[string]any{"mailbox_id": box}, false)
	call("viewed", "mail.viewed", map[string]any{"mail_ids": []string{mail.ID}}, true)
	call("request sync", "mail.sync.request", map[string]any{"mailbox_id": box}, true)
	call("no mail", "mail.message", map[string]any{"mail": "nobody"}, false)
	call("no conversation", "mail.conversations.get", map[string]any{"conversation": "nobody"}, false)
	call("bad list", "mail.conversations.list", map[string]any{"limit": 101}, false)
	call("cleanup", "mail.source.cleanup", map[string]any{"scope": "mail", "mail_id": mail.ID, "command_key": "vector-cleanup"}, true)
	detail, err := projection.Conversation(t.Context(), f.owner, changed.ConversationID)
	f.must(err)
	call("delete", "mail.conversations.delete", map[string]any{"conversation": changed.ConversationID, "expected_version": detail.Conversation.Version, "command_key": "vector-delete"}, true)
	current, _, err := f.repo.GetEmailMailbox(t.Context(), f.owner, box)
	f.must(err)
	call("stop receiving", "mail.intake.update", map[string]any{"provider": app.EmailProviderGmail, "intake_enabled": false, "expected_mailbox_version": current.Version}, true)
	// What the fixture has no case of comes from the type itself.
	raw, _ := json.Marshal(emailmanagement.VerificationView{SourceTime: "x", ReceivedAt: "x"})
	var verification any
	f.must(json.Unmarshal(raw, &verification))
	vectors = append(vectors, mailVector{Name: "verification", Method: "mail.verification", Status: 200, Shape: goalShape(verification)})

	var out bytes.Buffer
	out.WriteString(`{"version":1,"about":"Answers of the mail domain that show mail: status and shape of the body. Written by TestLinkMailDomainVectors of the gateway; do not edit by hand.","answers":[` + "\n")
	for index, vector := range vectors {
		line, _ := json.Marshal(vector)
		out.Write(line)
		if index < len(vectors)-1 {
			out.WriteByte(',')
		}
		out.WriteByte('\n')
	}
	out.WriteString("]}\n")
	if os.Getenv("SPARKCLAW_WRITE_MAIL_VECTORS") == "1" {
		f.must(os.WriteFile(mailVectorsPath, out.Bytes(), 0o644))
		return
	}
	recorded, err := os.ReadFile(mailVectorsPath)
	f.must(err)
	if !bytes.Equal(recorded, out.Bytes()) {
		t.Fatalf("the mail domain no longer answers as its vectors say; rewrite them with SPARKCLAW_WRITE_MAIL_VECTORS=1 and tell the other hosts of the domain\n%s", out.Bytes())
	}
}
