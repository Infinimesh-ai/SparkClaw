package mcd

import (
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (s *mcdOrderStage) offer() error {
	// Coupons are optional savings. Every coupon read must still leave room for
	// the coupon cart, its no-coupon requote and the required payment path;
	// otherwise the order continues at menu prices instead of failing later.
	costs := orderRequestCosts
	potential := len(s.state.Lines)
	affordable, err := s.mcdAffords(costs.Read("coupons_list", false), potential)
	if err != nil || !affordable {
		return err
	}
	out, err := s.read("coupons_list", nil)
	if err != nil {
		return err
	}
	choices := []McdCouponChoice{}
	uses := map[string]int{}
	for _, coupon := range McdRows(out["coupons"]) {
		if coupon["available_for_request"] != true || coupon["configuration_path"] != "coupon_products" {
			continue
		}
		ref, name := McdText(coupon["coupon_ref"]), McdText(coupon["name"])
		if ref == "" || name == "" {
			return errors.New("mcd_coupon_identity_missing")
		}
		remaining := int(min(McdInt(coupon["remaining_today"]), McdInt(coupon["remaining_total"])))
		if remaining <= 0 {
			continue
		}
		affordable, err := s.mcdAffords(costs.Read("coupon_products", false), potential)
		if err != nil {
			return err
		}
		if !affordable {
			break
		}
		uses[ref] = remaining
		products, err := s.read("coupon_products", map[string]any{"coupon_ref": ref})
		if err != nil {
			return err
		}
		for _, product := range McdRows(products["products"]) {
			if product["cart_configuration_supported"] != true {
				continue
			}
			cents, priceErr := McdExtraPrice(product["display_price_cny"])
			if priceErr != nil {
				continue
			}
			for i, line := range s.state.Lines {
				if product["product_code"] != line.Product["product_code"] {
					continue
				}
				extra, err := McdSelectionExtraCents(&line)
				if err != nil {
					return err
				}
				price := cents + extra
				if price >= line.MenuCents {
					continue
				}
				affordable, err := s.mcdAffords(costs.Read("product_detail", true), potential)
				if err != nil {
					return err
				}
				if !affordable {
					continue
				}
				detail, err := s.read("product_detail", map[string]any{"product_code": product["product_code"], "offer_id": product["offer_id"], "coupon_ref": ref})
				if err != nil {
					return err
				}
				if detail["product_code"] != line.Product["product_code"] || detail["offer_id"] != product["offer_id"] || !McdSameConfiguration(line.Detail, detail) {
					continue
				}
				maxQuantity := int(min(McdInt(product["max_quantity_before_detail_check"]), McdInt(detail["max_quantity"])))
				if maxQuantity > 0 {
					choices = append(choices, McdCouponChoice{Line: i, Ref: ref, Name: name, Price: price, Max: maxQuantity, Product: product, Detail: detail})
				}
			}
		}
	}
	regular := s.state.Lines
	s.state.Lines = McdAllocateCoupons(s.state.Lines, choices, uses)
	affordable, err = s.mcdAffords(0, 0)
	if err != nil {
		return err
	}
	if len(s.state.Lines) > 20 || !affordable {
		// The allocated split does not fit the cart or request aggregate.
		s.state.Lines = regular
	}
	return nil
}

// mcdOverLimit asks whether to raise the owner's own limit to the verified
// quote. The payment approval still follows.
const mcdOverLimit = "over_limit"

func (s *mcdOrderStage) askOverLimit(amount int64) error {
	total := McdYuan(amount)
	entry := McdEntry("quote", "订单金额超出上限", mcdChoice(mcdOverLimit, "是否提高本单上限",
		app.ApprovalInputOption{Value: total, Label: "提高到 " + total + " 元，继续"}))
	entry.Summary = "按当前餐单最低需 " + total + " 元，超出上限 " + McdYuan(s.state.LimitCents) + " 元。提高上限后仍需确认付款。"
	return s.ask(mcdOverLimit, []app.ApprovalInputEntry{entry}, nil)
}

func (s *mcdOrderStage) quote() error {
	if s.state.PendingKind == mcdOverLimit && s.state.Answers != nil {
		// The prepared quote stays the one to pay; only the limit moves, and
		// never above the account ceiling.
		amount := McdInt(s.state.Quote["amount_cents"])
		if s.answer("quote", mcdOverLimit) != McdYuan(amount) || amount <= 0 || amount > s.state.MaxOrderCents {
			return errors.New("mcd_over_limit_answer_changed")
		}
		s.state.LimitCents = amount
		s.consumeAnswers()
		return nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		args := s.contextArgs()
		args["operation"] = "checkout_quote"
		args["source_quote_ref"] = s.state.SourceQuoteRef
		s.state.QuoteCount++
		out, err := s.tool(toolspec.MCDQuotePrepare, args)
		if err != nil {
			return err
		}
		if out["state"] != "prepared" {
			return errors.New("mcd_quote_not_prepared")
		}
		quote := McdMap(out["quote"])
		s.state.Quote = quote
		if !McdQuoteMatchesPlan(s.state, quote) {
			return errors.New("mcd_quote_plan_mismatch")
		}
		if McdCouponQuoteValid(s.state.Lines, quote, s.state.MaxOrderCents) {
			if amount := McdInt(quote["amount_cents"]); amount > s.state.LimitCents {
				return s.askOverLimit(amount)
			}
			return nil
		}
		hasCoupons := false
		for _, l := range s.state.Lines {
			hasCoupons = hasCoupons || l.CouponName != ""
		}
		if hasCoupons && s.state.QuoteCount < 2 {
			aborted, err := s.tool(toolspec.MCDQuotePrepare, map[string]any{"operation": "checkout_abort"})
			if err != nil || aborted["non_dispatch_proven"] != true {
				return errors.New("mcd_abort_unconfirmed")
			}
			s.state.Quote = nil
			for i := range s.state.Lines {
				l := &s.state.Lines[i]
				l.Selection = McdClone(l.RegularSelection)
				l.CouponName = ""
				l.CouponCents = 0
			}
			if err = s.cart(true); err != nil {
				return err
			}
			continue
		}
		if amount := McdInt(quote["amount_cents"]); amount > s.state.LimitCents {
			s.state.StopReply = "按当前餐单最低需 " + McdYuan(amount) + " 元，超出上限 " + McdYuan(s.state.LimitCents) + " 元，未下单"
			return nil
		}
		return errors.New("mcd_quote_discount_unverified")
	}
	return errors.New("mcd_quote_limit")
}
