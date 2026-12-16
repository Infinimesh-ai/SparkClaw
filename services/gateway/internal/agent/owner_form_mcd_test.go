package agent

import (
	"strings"
	"testing"
	"time"

	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

var mcdStoreAnswer = app.ApprovalInputValues{"context": {"store": "3330613"}}
var mcdDrinkAnswer = app.ApprovalInputValues{"item_1": {"group_1_0": "2001"}}

func TestMCDOverLimitRaiseStillNeedsThePaymentApproval(t *testing.T) {
	f := &mcdFlowFixture{maxAmountText: "10元"}
	r, st, session := newMCDFlowRuntime(t, f, true)
	asked := mcdThroughConfiguration(t, r, st, session)
	raised := answerMCD(t, r, st, asked.Run, mcdPending(t, st, asked.Run.ID), app.ApprovalInputValues{"quote": {"over_limit": "15.00"}}, false)
	payment := mcdPending(t, st, asked.Run.ID)
	if payment.Tool != "mcd.purchase.commit" || mcdworkflow.McdInt(payment.Arguments["amount_cents"]) != 1500 || f.quotes != 1 || f.aborts != 0 || f.commits != 0 {
		t.Fatalf("payment=%+v quotes=%d aborts=%d commits=%d", payment, f.quotes, f.aborts, f.commits)
	}
	if final := answerMCD(t, r, st, raised.Run, payment, nil, false); final.Message.Content != "已下单，取餐码：A123" || f.commits != 1 {
		t.Fatalf("reply=%s commits=%d", final.Message.Content, f.commits)
	}
}

func TestMCDQuantityOverTheItemMaximumIsAsked(t *testing.T) {
	f := &mcdFlowFixture{quantity: 5, maxQuantity: 2, policyMaxCents: 20000}
	r, st, session := newMCDFlowRuntime(t, f, true)
	run, first := dispatchMCDTest(t, r, st, session, app.MessageSourceWeb)
	answerMCD(t, r, st, run, first.Approvals[0], mcdStoreAnswer, false)
	ask := mcdPending(t, st, run.ID)
	field := ask.InputForm.Entries[0].Fields[0]
	if field.Name != "quantity" || len(field.Options) != 3 || !strings.Contains(ask.InputForm.Entries[0].Summary, "最多 2 份") {
		t.Fatalf("%+v", ask.InputForm)
	}
	result := answerMCD(t, r, st, run, ask, app.ApprovalInputValues{"item_1": {"quantity": "2"}}, false)
	line := result.Run.Workflow.MCDOrder.Lines[0]
	if line.Quantity != 2 || mcdworkflow.McdInt(line.Selection["quantity"]) != 2 || mcdPending(t, st, run.ID).InputForm.Entries[0].Fields[0].Name != "group_1_0" {
		t.Fatalf("line=%+v", line)
	}
	// The evidence already read is kept, so the question costs no request.
	if mcdCallCount(f, "product_detail") != 1 {
		t.Fatalf("calls=%v", f.calls)
	}
}

func TestMCDUnmatchedNotesAskWhetherToGoOnWithoutThem(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		f := &mcdFlowFixture{notes: "多放酱", plainProduct: true}
		r, st, session := newMCDFlowRuntime(t, f, true)
		run, first := dispatchMCDTest(t, r, st, session, app.MessageSourceWeb)
		answerMCD(t, r, st, run, first.Approvals[0], mcdStoreAnswer, false)
		ask := mcdPending(t, st, run.ID)
		if ask.InputForm == nil || ask.InputForm.Entries[0].Fields[0].Name != "notes" || !strings.Contains(ask.InputForm.Entries[0].Summary, "多放酱") {
			t.Fatalf("%+v", ask)
		}
		choice := "without_notes"
		if cancel {
			choice = mcdworkflow.McdCancelOption
		}
		result := answerMCD(t, r, st, run, ask, app.ApprovalInputValues{"item_1": {"notes": choice}}, false)
		if cancel {
			if result.Message.Content != mcdworkflow.McdCancelled || mcdCallCount(f, "cart_snapshot") != 0 {
				t.Fatalf("reply=%s calls=%v", result.Message.Content, f.calls)
			}
			continue
		}
		if mcdCallCount(f, "cart_add_configured") == 0 && result.Run.State != "approval_pending" {
			t.Fatalf("order did not continue: %s calls=%v", result.Message.Content, f.calls)
		}
		if !mcdworkflow.McdHasChoice(result.Run.Workflow.MCDOrder.Lines[0].Selection, "_notes_confirmed") {
			t.Fatal("notes were dropped without the owner's answer")
		}
	}
}

func TestMCDPassedOwnerPickupTimeIsAskedAgainBeforeTheCart(t *testing.T) {
	f := &mcdFlowFixture{}
	r, st, session := newMCDFlowRuntime(t, f, true)
	f.pickup = time.Now().Add(mcdworkflow.McdPickupLead + 1500*time.Millisecond).Format(time.RFC3339)
	f.pickupText = f.pickup
	run, first := dispatchMCDTest(t, r, st, session, app.MessageSourceWeb)
	answerMCD(t, r, st, run, first.Approvals[0], mcdStoreAnswer, false)
	config := mcdPending(t, st, run.ID)
	time.Sleep(2 * time.Second)
	passed := f.pickup
	f.pickup = time.Now().Add(2 * time.Hour).Format(time.RFC3339)
	asked := answerMCD(t, r, st, run, config, mcdDrinkAnswer, false)
	ask := mcdPending(t, st, run.ID)
	if ask.InputForm == nil || ask.InputForm.Entries[0].Fields[0].Name != "pickup_time" || asked.Run.Workflow.MCDOrder.PickupAt != passed || mcdCallCount(f, "cart_snapshot") != 0 {
		t.Fatalf("time was replaced or the cart was read first: %+v calls=%v", ask, f.calls)
	}
	answerMCD(t, r, st, run, ask, app.ApprovalInputValues{"context": {"pickup_time": f.pickup}}, false)
	if payment := mcdPending(t, st, run.ID); payment.Tool != "mcd.purchase.commit" || payment.Arguments["pickup_at"] != f.pickup {
		t.Fatalf("payment=%+v", payment)
	}
}
