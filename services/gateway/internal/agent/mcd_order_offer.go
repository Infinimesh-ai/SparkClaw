package agent

import (
	"errors"

	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (s *mcdOrderStage) offer() error {
	// Coupons are optional savings. Every coupon read must still leave room for
	// the coupon cart, its no-coupon requote and the required payment path;
	// otherwise the order continues at menu prices instead of failing later.
	costs := s.runtime.tools.MCDRequestCosts()
	potential := len(s.state.Lines)
	affordable, err := s.mcdAffords(costs.Read("coupons_list", false), potential)
	if err != nil || !affordable {
		return err
	}
	out, err := s.read("coupons_list", nil)
	if err != nil {
		return err
	}
	choices := []mcdworkflow.McdCouponChoice{}
	uses := map[string]int{}
	for _, coupon := range mcdworkflow.McdRows(out["coupons"]) {
		if coupon["available_for_request"] != true || coupon["configuration_path"] != "coupon_products" {
			continue
		}
		ref, name := mcdworkflow.McdText(coupon["coupon_ref"]), mcdworkflow.McdText(coupon["name"])
		if ref == "" || name == "" {
			return errors.New("mcd_coupon_identity_missing")
		}
		remaining := int(min(mcdworkflow.McdInt(coupon["remaining_today"]), mcdworkflow.McdInt(coupon["remaining_total"])))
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
		for _, product := range mcdworkflow.McdRows(products["products"]) {
			if product["cart_configuration_supported"] != true {
				continue
			}
			cents, priceErr := mcdworkflow.McdExtraPrice(product["display_price_cny"])
			if priceErr != nil {
				continue
			}
			for i, line := range s.state.Lines {
				if product["product_code"] != line.Product["product_code"] {
					continue
				}
				extra, err := mcdworkflow.McdSelectionExtraCents(&line)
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
				if detail["product_code"] != line.Product["product_code"] || detail["offer_id"] != product["offer_id"] || !mcdworkflow.McdSameConfiguration(line.Detail, detail) {
					continue
				}
				maxQuantity := int(min(mcdworkflow.McdInt(product["max_quantity_before_detail_check"]), mcdworkflow.McdInt(detail["max_quantity"])))
				if maxQuantity > 0 {
					choices = append(choices, mcdworkflow.McdCouponChoice{Line: i, Ref: ref, Name: name, Price: price, Max: maxQuantity, Product: product, Detail: detail})
				}
			}
		}
	}
	regular := s.state.Lines
	s.state.Lines = mcdworkflow.McdAllocateCoupons(s.state.Lines, choices, uses)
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

func (s *mcdOrderStage) quote() error {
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
		quote := mcdworkflow.McdMap(out["quote"])
		s.state.Quote = quote
		if !mcdworkflow.McdQuoteMatchesPlan(s.state, quote) {
			return errors.New("mcd_quote_plan_mismatch")
		}
		if mcdworkflow.McdCouponQuoteValid(s.state.Lines, quote, s.state.MaxOrderCents) {
			if amount := mcdworkflow.McdInt(quote["amount_cents"]); amount > s.state.LimitCents {
				s.state.StopReply = "按当前餐单最低需 " + mcdworkflow.McdYuan(amount) + " 元，超出上限 " + mcdworkflow.McdYuan(s.state.LimitCents) + " 元，未下单"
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
				l.Selection = mcdworkflow.McdClone(l.RegularSelection)
				l.CouponName = ""
				l.CouponCents = 0
			}
			if err = s.cart(true); err != nil {
				return err
			}
			continue
		}
		if amount := mcdworkflow.McdInt(quote["amount_cents"]); amount > s.state.LimitCents {
			s.state.StopReply = "按当前餐单最低需 " + mcdworkflow.McdYuan(amount) + " 元，超出上限 " + mcdworkflow.McdYuan(s.state.LimitCents) + " 元，未下单"
			return nil
		}
		return errors.New("mcd_quote_discount_unverified")
	}
	return errors.New("mcd_quote_limit")
}
