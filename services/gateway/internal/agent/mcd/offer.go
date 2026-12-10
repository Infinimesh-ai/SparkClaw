package mcd

import (
	"encoding/json"
	"maps"
	"sort"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type McdCouponChoice struct {
	Line            int
	Ref, Name       string
	Price           int64
	Max             int
	Product, Detail map[string]any
}

func McdSameConfiguration(a, b map[string]any) bool {
	if len(McdStrings(b["configuration_issues"])) > 0 {
		return false
	}
	for _, key := range []string{"product_type", "groups", "modifiers", "standard_configuration_supported"} {
		x, _ := json.Marshal(a[key])
		y, _ := json.Marshal(b[key])
		if string(x) != string(y) {
			return false
		}
	}
	return true
}
func McdAllocateCoupons(lines []app.MCDOrderLine, choices []McdCouponChoice, uses map[string]int) []app.MCDOrderLine {
	sort.SliceStable(choices, func(i, j int) bool {
		return lines[choices[i].Line].MenuCents-choices[i].Price > lines[choices[j].Line].MenuCents-choices[j].Price
	})
	remaining := make([]int, len(lines))
	for i, l := range lines {
		remaining[i] = l.Quantity
	}
	selected := map[int][]app.MCDOrderLine{}
	for _, choice := range choices {
		q := min(remaining[choice.Line], uses[choice.Ref], choice.Max)
		if q <= 0 {
			continue
		}
		line := lines[choice.Line]
		line.Quantity = q
		line.Selection = McdClone(line.RegularSelection)
		line.Selection["quantity"] = q
		line.Selection["offer_id"] = choice.Product["offer_id"]
		line.Selection["coupon_ref"] = choice.Ref
		line.CouponName = choice.Name
		line.CouponCents = choice.Price
		line.RegularSelection = McdClone(line.RegularSelection)
		line.RegularSelection["quantity"] = q
		selected[choice.Line] = append(selected[choice.Line], line)
		remaining[choice.Line] -= q
		uses[choice.Ref] -= q
	}
	result := []app.MCDOrderLine{}
	for i, line := range lines {
		result = append(result, selected[i]...)
		if remaining[i] > 0 {
			line.Quantity = remaining[i]
			line.Selection = McdClone(line.RegularSelection)
			line.Selection["quantity"] = line.Quantity
			line.RegularSelection = McdClone(line.Selection)
			result = append(result, line)
		}
	}
	return result
}

// McdCouponQuoteValid checks the official quote against the frozen plan.
// Coupon list titles and quote coupon names are different upstream fields, so
// names are display-only. The pinned quote binds each coupon to its cart line
// and exposes that as coupon_fingerprint; the planned coupon lines must match
// those quote lines by product and quantity, and the coupons must save money.
func McdCouponQuoteValid(lines []app.MCDOrderLine, quote map[string]any, limit int64) bool {
	amount := McdInt(quote["amount_cents"])
	regular := int64(0)
	expected, actual := map[string]int64{}, map[string]int64{}
	for _, line := range lines {
		regular += line.MenuCents * int64(line.Quantity)
		if line.CouponName != "" {
			expected[McdText(line.Selection["product_code"])] += int64(line.Quantity)
		}
	}
	for _, item := range McdRows(quote["items"]) {
		switch fingerprint := item["coupon_fingerprint"].(type) {
		case nil:
		case string:
			if fingerprint == "" {
				return false
			}
			actual[McdText(item["product_code"])] += McdInt(item["quantity"])
		default:
			return false
		}
	}
	if !maps.Equal(expected, actual) {
		return false
	}
	return amount > 0 && amount <= limit && (len(expected) == 0 || McdInt(quote["discount_cents"]) > 0 && amount < regular)
}
func McdQuoteMatchesPlan(state *app.MCDOrderState, quote map[string]any) bool {
	if state.CartItems != nil && !mcdSameCartConfiguration(state.CartItems, McdRows(quote["items"])) {
		return false
	}
	if quote["store_code"] != state.Store["store_code"] || quote["pickup_at"] != state.PickupAt || quote["eat_type"] != state.EatType {
		return false
	}
	// Upstream already compares exact configured cart and quote. Also keep an
	// independent product/quantity fence at the Workflow-to-approval boundary.
	expected := map[string]int64{}
	actual := map[string]int64{}
	for _, l := range state.Lines {
		expected[McdText(l.Selection["product_code"])] += int64(l.Quantity)
	}
	for _, item := range McdRows(quote["items"]) {
		code := McdText(item["product_code"])
		if code == "" || McdInt(item["quantity"]) <= 0 {
			return false
		}
		actual[code] += McdInt(item["quantity"])
	}
	x, _ := json.Marshal(expected)
	y, _ := json.Marshal(actual)
	return string(x) == string(y)
}

func mcdSameCartConfiguration(a, b []map[string]any) bool {
	withoutAmounts := func(items []map[string]any) []map[string]any {
		if items == nil {
			return nil
		}
		out := make([]map[string]any, 0, len(items))
		for _, item := range items {
			copy := McdClone(item)
			delete(copy, "amount_cents")
			out = append(out, copy)
		}
		return out
	}
	return McdSameCartItems(withoutAmounts(a), withoutAmounts(b))
}
