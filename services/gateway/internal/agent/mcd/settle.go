package mcd

import (
	"strings"
	"time"
)

// McdMaxPaymentApprovals is the original approval plus one new approval for
// each of the two allowed changed expiry refreshes.
const McdMaxPaymentApprovals = 3

// McdSettleDelays spaces the bounded receipt queries: at most three, within
// the remaining execution deadline. Tests shorten it.
var McdSettleDelays = []time.Duration{0, 3 * time.Second, 8 * time.Second}

func McdTerminalReply(status map[string]any) (string, bool) {
	if status["terminal_verified"] != true {
		return "", false
	}
	if status["state"] == "CANCELLED" {
		return "订单已取消，未扣款", true
	}
	if status["state"] != "PAID" {
		return "", false
	}
	if code := mcdSafeReceiptText(status["pickup_code"]); code != "" {
		return "已下单，取餐码：" + code, true
	}
	if order := mcdSafeReceiptText(status["order_no"]); order != "" {
		return "已下单，订单号：" + order + "，取餐码生成后可在麦当劳 App 查看", true
	}
	// A verified PAID receipt is final even before the official order number or
	// pickup code appears; never report a paid order as unconfirmed.
	return "已下单，取餐码生成后可在麦当劳 App 查看", true
}
func mcdSafeReceiptText(value any) string {
	text := McdText(value)
	if len(text) > 128 || strings.ContainsAny(text, "\r\n\x00") {
		return ""
	}
	return text
}
func McdUserActionReason(code string) string {
	switch code {
	case "wallet_insufficient_balance", "insufficient_wallet_balance", "insufficient_balance", "wallet_balance_insufficient":
		return "未下单：麦钱包余额不足，请充值后重试"
	case "order_outside_authorized_policy", "policy_order_amount_exceeded", "daily_budget_exceeded", "daily_order_limit_exceeded", "checkout_disabled_by_policy":
		return "未下单：超出账号的下单限额，请检查麦当劳账号授权"
	case "account_revoked_reconnect_locally", "account_session_expired", "session_expired":
		return "未下单：请在 SparkX 重新连接麦当劳账号"
	default:
		return "未下单：请在麦当劳 App 检查账号状态后重试"
	}
}
