package gateway

import (
	"context"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserhost"
)

type fakeOwnerControl struct {
	held       bool
	generation int64
	err        error
	asked      []map[string]any
}

func (f *fakeOwnerControl) OwnerHoldsControl(_ context.Context, args map[string]any) (bool, int64, error) {
	f.asked = append(f.asked, args)
	return f.held, f.generation, f.err
}

func TestBrowserControlReturnedOnlyForABackendTakeoverOfTheCurrentSession(t *testing.T) {
	takeover := app.BrowserLoginBlock{
		Reason: app.BrowserHandoffReasonOwnerTakeover, ApprovalID: "approval-1",
		OwnerID: "owner-1", BrowserProfileID: "default", SessionGeneration: 11,
	}
	returned := &fakeOwnerControl{generation: 11}
	if !browserControlReturned(t.Context(), returned, takeover) {
		t.Fatal("a handed-back backend page must continue the run")
	}
	if got := returned.asked[0]; got["owner_id"] != "owner-1" || got["browser_profile_id"] != "default" {
		t.Fatalf("asked %v", got)
	}
	for name, tc := range map[string]struct {
		block    func(app.BrowserLoginBlock) app.BrowserLoginBlock
		reporter *fakeOwnerControl
	}{
		"owner still holds":     {func(b app.BrowserLoginBlock) app.BrowserLoginBlock { return b }, &fakeOwnerControl{held: true, generation: 11}},
		"another session":       {func(b app.BrowserLoginBlock) app.BrowserLoginBlock { return b }, &fakeOwnerControl{generation: 12}},
		"no session":            {func(b app.BrowserLoginBlock) app.BrowserLoginBlock { return b }, &fakeOwnerControl{err: browserautomation.ErrNoBrowserSession}},
		"desktop browser":       {func(b app.BrowserLoginBlock) app.BrowserLoginBlock { b.BrowserProfileID = browserhost.EmbeddedProfileID; return b }, &fakeOwnerControl{generation: 11}},
		"owner step, not taken": {func(b app.BrowserLoginBlock) app.BrowserLoginBlock { b.Reason = app.BrowserHandoffReasonLogin; return b }, &fakeOwnerControl{generation: 11}},
		"no approval box":       {func(b app.BrowserLoginBlock) app.BrowserLoginBlock { b.ApprovalID = ""; return b }, &fakeOwnerControl{generation: 11}},
	} {
		if browserControlReturned(t.Context(), tc.reporter, tc.block(takeover)) {
			t.Errorf("%s: the run must keep waiting", name)
		}
	}
}
