package agent

import (
	"context"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// answerBrowserHandoff answers the session's waiting browser handoff the way
// the owner does: 已完成 (approve) or 取消 (reject) in its approval box.
func answerBrowserHandoff(t *testing.T, runtime Runtime, sessionID string, approve bool) (Result, error) {
	t.Helper()
	ctx := context.Background()
	block, ok, err := runtime.store.FindActiveBrowserLoginBlock(ctx, sessionID)
	if err != nil || !ok {
		t.Fatalf("no waiting browser handoff: ok=%t err=%v", ok, err)
	}
	if block.ApprovalID == "" {
		t.Fatalf("waiting browser handoff has no approval box: %#v", block)
	}
	resolver, ok := runtime.store.(interface {
		ResolveApproval(context.Context, string, app.ApprovalStatus, string) (app.Approval, error)
	})
	if !ok {
		t.Fatal("test store cannot resolve approvals")
	}
	status := app.ApprovalStatusApproved
	if !approve {
		status = app.ApprovalStatusRejected
	}
	resolved, err := resolver.ResolveApproval(ctx, block.ApprovalID, status, "owner answered the handoff")
	if err != nil {
		t.Fatal(err)
	}
	if approve {
		if _, err := runtime.ExecuteApprovedToolCall(ctx, resolved); err != nil {
			t.Fatal(err)
		}
	}
	result, resumed, err := runtime.ResumeRunAfterApproval(ctx, sessionID, block.RunID)
	if err == nil && !resumed {
		t.Fatalf("the handoff decision did not resume run %s", block.RunID)
	}
	return result, err
}
