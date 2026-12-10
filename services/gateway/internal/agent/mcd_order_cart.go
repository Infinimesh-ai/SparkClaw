package agent

import (
	"errors"

	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (s *mcdOrderStage) cart(requote bool) error {
	if !requote {
		// The pickup re-read, when needed, is already inside the reserve. Then
		// check the whole required remainder before the first write, so an order
		// that cannot finish within the aggregate never touches the cart.
		if err := s.mcdEnsurePickupFresh(); err != nil || s.state.StopReply != "" {
			return err
		}
		s.pickupChecked = true
		affordable, err := s.mcdAffords(0, 0)
		if err != nil {
			return err
		}
		if !affordable {
			s.state.StopReply = mcdworkflow.McdBudgetExceeded
			return nil
		}
	}
	args := s.contextArgs()
	args["operation"] = "cart_snapshot"
	snapshot, err := s.tool(toolspec.MCDCartRead, args)
	if err != nil {
		return err
	}
	cart := mcdworkflow.McdMap(snapshot["result"])
	items, exists := cart["items"]
	if !exists {
		return errors.New("mcd_cart_snapshot_missing")
	}
	same := mcdworkflow.McdCartMatches(s.state.Lines, mcdworkflow.McdRows(items))
	clearConfirmed := requote && mcdworkflow.McdSameCartItems(s.state.CartItems, mcdworkflow.McdRows(items))
	if requote && !clearConfirmed {
		return errors.New("mcd_cart_changed_before_coupon_fallback")
	}
	if s.state.PendingKind == "clear_cart" && s.state.Answers != nil {
		clearConfirmed = s.answer("cart", "clear_cart") == "clear" && mcdworkflow.McdSameCartItems(mcdworkflow.McdRows(s.state.Candidates["snapshot"]["items"]), mcdworkflow.McdRows(items))
		s.consumeAnswers()

	}
	if !same && len(mcdworkflow.McdRows(items)) > 0 && !clearConfirmed {
		field := app.ApprovalInputField{Name: "clear_cart", Label: "购物车已有餐品，请确认是否清空", Type: app.ApprovalInputSelect, Required: true, Options: []app.ApprovalInputOption{{Value: "clear", Label: "清空并继续"}, {Value: mcdworkflow.McdCancelOption, Label: "取消点餐"}}}
		return s.ask("clear_cart", []app.ApprovalInputEntry{mcdworkflow.McdEntry("cart", "确认清空已有购物车", field)}, map[string]map[string]any{"snapshot": cart})
	}
	if !same && len(mcdworkflow.McdRows(items)) > 0 {
		args = s.contextArgs()
		args["operation"] = "cart_clear"
		args["cart_ref"] = cart["cart_ref"]
		if mcdworkflow.McdText(cart["cart_ref"]) == "" {
			return errors.New("mcd_snapshot_ref_missing")
		}
		if _, err = s.tool(toolspec.MCDCartWrite, args); err != nil {
			return err
		}
	}
	if !same {
		planned := make([]map[string]any, 0, len(s.state.Lines))
		for _, l := range s.state.Lines {
			planned = append(planned, mcdworkflow.McdCartSelection(l.Selection))
		}
		args = s.contextArgs()
		args["operation"] = "cart_add_configured"
		args["items"] = planned
		added, addErr := s.tool(toolspec.MCDCartWrite, args)
		if addErr != nil {
			return addErr
		}
		verified := mcdworkflow.McdMap(added["result"])
		if verified["state"] != "MATCHED" || verified["cart_matches_requested"] != true || verified["write_receipt_verified"] != true {
			return errors.New("mcd_cart_plan_not_confirmed")
		}
		s.state.CartItems = mcdworkflow.McdRows(verified["items"])
	} else {
		s.state.CartItems = mcdworkflow.McdRows(items)
	}
	args = s.contextArgs()
	args["operation"] = "cart_snapshot"
	snapshot, err = s.tool(toolspec.MCDCartRead, args)
	if err != nil {
		return err
	}
	cart = mcdworkflow.McdMap(snapshot["result"])
	if !mcdworkflow.McdSameCartItems(s.state.CartItems, mcdworkflow.McdRows(cart["items"])) {
		return errors.New("mcd_cart_changed_after_plan_verification")
	}
	// The pinned cart already supplies verified line subtotals. The upstream
	// quote rejects an account-ceiling overflow before returning a quote, so
	// report that known policy blocker here without increasing its authority.
	total := int64(0)
	for _, item := range s.state.CartItems {
		amount, ok := mcdworkflow.McdCartInteger(item["amount_cents"])
		if !ok || amount < 0 {
			return errors.New("mcd_cart_amount_unverified")
		}
		if amount > s.state.MaxOrderCents-total {
			s.state.StopReply = mcdworkflow.McdUserActionReason("policy_order_amount_exceeded")
			return nil
		}
		total += amount
	}
	if mcdworkflow.McdText(cart["cart_ref"]) == "" {
		return errors.New("mcd_snapshot_ref_missing")
	}
	args = s.contextArgs()
	args["operation"] = "checkout_quote_pickup"
	args["cart_ref"] = cart["cart_ref"]
	picked, err := s.tool(toolspec.MCDCartWrite, args)
	if err != nil {
		return err
	}
	picked = mcdworkflow.McdMap(picked["result"])
	if picked["state"] != "READY" || mcdworkflow.McdText(picked["quote_id"]) == "" {
		return errors.New("mcd_pickup_not_confirmed")
	}
	s.state.SourceQuoteRef = mcdworkflow.McdText(picked["quote_id"])
	s.state.CartReady = true
	return nil
}
