package mcd

import (
	"encoding/json"
)

func McdSameCartItems(a, b []map[string]any) bool {
	if a == nil || b == nil {
		return false
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
