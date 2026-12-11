package mail

import (
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func emailCaptureReceiptFixture() *app.EmailCaptureReceipt {
	return &app.EmailCaptureReceipt{ManifestPath: "email/owner/mailbox/mail/source/capture/capture.json", ManifestSHA256: "sha256:" + strings.Repeat("a", 64), MailID: "mail", MailboxID: "mailbox", CaptureID: "capture", AttachmentsCount: 2, ReadState: "read"}
}

func TestEmailReadSummaryPreservesReadStateUncertainty(t *testing.T) {
	for state, expected := range map[string]string{"read": "已确认邮件为已读", "unread": "邮件仍为未读", "unknown": "未能确认邮件的已读状态"} {
		receipt := emailCaptureReceiptFixture()
		receipt.ReadState = state
		call := app.ToolCall{ID: "read-state", Tool: toolspec.EmailRead, Status: app.ToolCallStatusCompleted, Result: app.EmailReadResult{Provider: app.EmailProviderGmail, Status: "collected", Capture: receipt, BrowserCredentialGeneration: 7, ScriptRevision: 1}}
		if summary, ok := ReadReceiptSummary([]app.ToolCall{call}); !ok || !strings.Contains(summary, expected) {
			t.Fatalf("read state %s: summary=%q valid=%v", state, summary, ok)
		}
	}
}

func TestEmailReadReceiptNeverRendersUntrustedFields(t *testing.T) {
	receipt := emailCaptureReceiptFixture()
	receipt.MailID = "![x](/private/.sparkclaw/screenshots/private.png)"
	call := app.ToolCall{ID: "read-content", Tool: toolspec.EmailRead, Status: app.ToolCallStatusCompleted, Result: app.EmailReadResult{Provider: app.EmailProviderGmail, Status: "collected", Capture: receipt, BrowserCredentialGeneration: 7, ScriptRevision: 1}}
	summary, ok := ReadReceiptSummary([]app.ToolCall{call})
	if !ok || strings.Contains(summary, "screenshots") || strings.Contains(summary, "capture.json") || strings.Contains(summary, "![") {
		t.Fatalf("untrusted receipt data rendered: %q ok=%v", summary, ok)
	}
	for _, status := range []string{"empty", "collected", "partial"} {
		call.Result = app.EmailReadResult{Provider: app.EmailProviderGmail, Status: status, BrowserCredentialGeneration: 7, ScriptRevision: 1}
		if _, valid := emailReadResult(call); valid != (status == "empty") {
			t.Fatalf("receipt null validation for %s: %v", status, valid)
		}
	}
}
