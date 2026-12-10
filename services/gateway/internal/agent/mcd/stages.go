package mcd

import (
	"encoding/json"
	"fmt"
	"strings"
)

const McdUnavailable = "麦当劳点餐暂不可用，请在 SparkX 连接设置中连接麦当劳账号"
const McdCancelled = "已取消，未下单"
const McdUnknown = "付款结果未确认，未重复下单；下次点餐前会自动核对"

func McdText(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }
func McdInt(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		if x == float64(int64(x)) {
			return int64(x)
		}
	case json.Number:
		i, _ := x.Int64()
		return i
	}
	return 0
}
func McdRows(v any) []map[string]any {
	raw, _ := json.Marshal(v)
	var rows []map[string]any
	_ = json.Unmarshal(raw, &rows)
	return rows
}
func McdMap(v any) map[string]any { m, _ := anyMap(v); return m }
func McdYuan(c int64) string      { return fmt.Sprintf("%d.%02d", c/100, c%100) }
func McdClone(m map[string]any) map[string]any {
	raw, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}
