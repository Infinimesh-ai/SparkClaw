package mcd

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/appstream"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func McdObject(props map[string]any) map[string]any {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	return map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": keys}
}
func McdIntentSchema() map[string]any {
	str := func(description string) map[string]any {
		return map[string]any{"type": "string", "maxLength": 500, "description": description}
	}
	food := str("One food or drink with its size, without its count or its changes, e.g. 中杯拿铁.")
	food["minLength"] = 1
	// The food comes first: asked for its notes before its name, the model
	// writes the name into them.
	item := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"text", "quantity", "notes"}, "properties": modelrouter.OrderedProperties{
		{Name: "text", Schema: food},
		{Name: "quantity", Schema: map[string]any{"anyOf": []any{map[string]any{"type": "integer", "minimum": 1, "maximum": 20}, map[string]any{"type": "null"}}}},
		{Name: "notes", Schema: str("Only the changes asked for this food, e.g. 少糖 or no onions. Empty when none; never the food's name.")},
	}}
	return McdObject(map[string]any{
		"items":              map[string]any{"type": "array", "minItems": 1, "maxItems": 20, "items": item},
		"store_text":         str("Which branch, e.g. 南京路店. The brand alone (麦当劳, McDonald's) is not a branch: leave it empty."),
		"pickup_method_text": str("How the order is collected. Empty when unstated."),
		"pickup_time_text":   str("When it is collected. Empty when unstated."),
		"max_amount_text":    str("The spending limit. Empty when unstated; a price or piece count inside a food's name is not one."),
	})
}
func DecodeMCDIntent(raw string) (app.MCDOrderIntent, error) {
	var out app.MCDOrderIntent
	if len(raw) > 16<<10 {
		return out, errors.New("mcd_intent_too_large")
	}
	if err := appstream.DecodeStrict([]byte(raw), &out); err != nil {
		return out, err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &fields)
	if len(fields) != 5 || len(out.Items) == 0 || len(out.Items) > 20 {
		return out, errors.New("mcd_intent_invalid")
	}
	for _, key := range []string{"items", "store_text", "pickup_method_text", "pickup_time_text", "max_amount_text"} {
		if _, ok := fields[key]; !ok {
			return out, errors.New("mcd_intent_missing_field")
		}
		if key != "items" && !mcdIntentTextValid(fields[key]) {
			return out, errors.New("mcd_intent_text_invalid")
		}
	}
	var items []map[string]json.RawMessage
	_ = json.Unmarshal(fields["items"], &items)
	for i, item := range out.Items {
		if len(items[i]) != 3 || !mcdIntentTextValid(items[i]["text"]) || !mcdIntentTextValid(items[i]["notes"]) || strings.TrimSpace(item.Text) == "" || item.Quantity != nil && (*item.Quantity < 1 || *item.Quantity > 20) {
			return out, errors.New("mcd_intent_item_invalid")
		}
	}
	return out, nil
}

func mcdIntentTextValid(raw json.RawMessage) bool {
	var value *string
	return json.Unmarshal(raw, &value) == nil && value != nil && utf8.RuneCountInString(*value) <= 500
}

// Official identifiers remain opaque strings. Do not trim or derive them,
// and do not admit values reserved by the ordering form itself.
func McdCandidateID(value any) (string, bool) {
	id, ok := value.(string)
	return id, ok && id != "" && len(id) <= 256 && id == strings.TrimSpace(id) &&
		!strings.ContainsFunc(id, unicode.IsControl) && id != McdCancelOption && id != McdOtherStoreOption
}

var mcdAmountNumber = regexp.MustCompile(`[0-9]+(?:\.[0-9]{1,2})?`)

func McdAmount(text string) (int64, bool) {
	matches := mcdAmountNumber.FindAllString(text, -1)
	if len(matches) != 1 {
		return 0, false
	}
	// Reject partial decimals and ranges instead of silently rounding upward.
	rest := strings.Replace(text, matches[0], "", 1)
	if strings.ContainsAny(rest, "0123456789.-~—至到") {
		return 0, false
	}
	parts := strings.Split(matches[0], ".")
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > 1000000 {
		return 0, false
	}
	cents := whole * 100
	if len(parts) == 2 {
		fraction := parts[1]
		if len(fraction) == 1 {
			fraction += "0"
		}
		value, _ := strconv.ParseInt(fraction, 10, 64)
		cents += value
	}
	return cents, cents > 0
}
func DecodeMCDRanking(raw string, byID map[string]map[string]any) ([]map[string]any, bool, error) {
	var wire struct {
		Ranked []string `json:"ranked_ids"`
		Unique *bool    `json:"unique_match"`
	}
	if len(raw) > 16<<10 {
		return nil, false, errors.New("mcd_ranking_invalid")
	}
	if err := appstream.DecodeStrict([]byte(raw), &wire); err != nil {
		return nil, false, err
	}
	if wire.Ranked == nil || len(wire.Ranked) > 20 || wire.Unique == nil {
		return nil, false, errors.New("mcd_ranking_invalid")
	}
	ranked := []map[string]any{}
	seen := map[string]bool{}
	for _, id := range wire.Ranked {
		c, ok := byID[id]
		_, validID := McdCandidateID(id)
		_, validCode := McdCandidateID(c["product_code"])
		if !ok || !validID || !validCode || c["offer_id"] != id || seen[id] {
			return nil, false, errors.New("mcd_ranking_outside_candidates")
		}
		seen[id] = true
		ranked = append(ranked, c)
	}
	if *wire.Unique && len(ranked) == 0 {
		return nil, false, errors.New("mcd_ranking_empty_unique")
	}
	return ranked, *wire.Unique, nil
}
