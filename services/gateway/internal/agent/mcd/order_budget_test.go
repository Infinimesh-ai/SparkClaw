package mcd

import "testing"

// A verified PAID receipt is never reported as an unconfirmed payment, even
// before the official order number or pickup code exists.
func TestMCDTerminalReplyKeepsVerifiedPaidWithoutIdentifiers(t *testing.T) {
	for _, tc := range []struct {
		status map[string]any
		want   string
		ok     bool
	}{
		{map[string]any{"terminal_verified": true, "state": "PAID", "pickup_code": "A1"}, "已下单，取餐码：A1", true},
		{map[string]any{"terminal_verified": true, "state": "PAID", "order_no": "o-1"}, "已下单，订单号：o-1，取餐码生成后可在麦当劳 App 查看", true},
		{map[string]any{"terminal_verified": true, "state": "PAID"}, "已下单，取餐码生成后可在麦当劳 App 查看", true},
		{map[string]any{"terminal_verified": true, "state": "CANCELLED"}, "订单已取消，未扣款", true},
		{map[string]any{"state": "PAID", "pickup_code": "A1"}, "", false},
		{map[string]any{"terminal_verified": true, "state": "UNKNOWN"}, "", false},
	} {
		if got, ok := McdTerminalReply(tc.status); got != tc.want || ok != tc.ok {
			t.Errorf("mcdTerminalReply(%v) = %q/%t; want %q/%t", tc.status, got, ok, tc.want, tc.ok)
		}
	}
}
