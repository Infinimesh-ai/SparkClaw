package mcd

import (
	"fmt"
	"strings"
)

func McdPaymentSummary(args, quote map[string]any) string {
	items := []string{}
	for _, item := range McdRows(args["items"]) {
		name := McdText(item["name"])
		if name == "" {
			name = McdText(item["product_code"])
		}
		items = append(items, fmt.Sprintf("%s × %d", name, McdInt(item["quantity"])))
	}
	discounts := strings.Join(McdStrings(args["discount_names"]), "、")
	if discounts == "" {
		discounts = "无"
	}
	method := McdText(args["eat_type"])
	switch method {
	case "locker-in":
		method = "取餐柜"
	case "take-in-store":
		method = "到店取餐"
	}
	return fmt.Sprintf("确认麦当劳付款：%s；%s；%s；%s。优惠：%s（共 %s 元）。实付 %s 元，麦钱包 ARCHCARD。", McdText(args["store_name"]), McdText(args["pickup_at"]), method, strings.Join(items, "、"), discounts, McdYuan(McdInt(quote["discount_cents"])), McdYuan(McdInt(args["amount_cents"])))
}
