package mcd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

var ErrMCDNotesUnresolved = errors.New("mcd_customization_notes_unresolved")

// A configuration answer is a frozen official selection, never a model-built
// request body. Required groups are asked together; dependencies get a new form.
func McdConfiguration(line *app.MCDOrderLine, id string) ([]app.ApprovalInputField, map[string]map[string]any, error) {
	fields := []app.ApprovalInputField{}
	all := map[string]map[string]any{}
	note := ""
	if mcdNoteMatchCount(line.Detail, strings.TrimSpace(line.Notes)) == 1 {
		note = line.Notes
	}
	for _, group := range McdRows(line.Detail["groups"]) {
		round := McdInt(group["round"])
		field := fmt.Sprintf("group_%d", round)
		if mcdHasRound(line.Selection, round) {
			continue
		}
		low, high := McdInt(group["min_quantity"]), McdInt(group["max_quantity"])
		if low < 0 || high < low || high > 20 {
			return nil, nil, errors.New("mcd_group_quantity_unsupported")
		}
		// The form expresses each required unit separately, including repeated
		// selections. Optional extras are omitted rather than silently added.
		if low == 0 {
			mcdAppendRound(line.Selection, round, nil)
			continue
		}
		choices := []map[string]any{}
		for _, row := range McdRows(group["choices"]) {
			if row["available"] != true || McdInt(row["max_quantity"]) < 1 {
				continue
			}
			code := McdText(row["product_code"])
			if code == "" {
				return nil, nil, errors.New("mcd_component_identity_missing")
			}
			choices = append(choices, map[string]any{"value": code, "label": McdText(row["name"]) + " · 加 " + McdText(row["extra_cny"]) + " 元", "kind": "component", "round": round, "part": row})
		}
		for unit := int64(0); unit < low; unit++ {
			name := fmt.Sprintf("%s_%d", field, unit)
			if McdHasChoice(line.Selection, name) {
				continue
			}
			if selected := McdMentionChoice(note, choices); selected != nil && low == 1 {
				selected["field"] = name
				if err := McdApplyChoice(line, selected); err != nil {
					return nil, nil, err
				}
				McdMarkNoteResolution(line.Selection, "_notes_matched")
				continue
			}
			fields = append(fields, McdSelect(name, McdText(group["name"]), choices, "value"))
			for _, choice := range choices {
				c := McdClone(choice)
				c["field"] = name
				all[id+":"+name+":"+McdText(c["value"])] = c
			}
		}
	}
	// Component modifiers become knowable only after its product is selected.
	targets := []struct {
		selection map[string]any
		detail    map[string]any
		prefix    string
	}{{line.Selection, line.Detail, "modifier"}}
	for _, round := range McdRows(line.Selection["combo"]) {
		for _, part := range McdRows(round["items"]) {
			code := McdText(part["product_code"])
			detail := mcdComponentDetail(line.Detail, McdInt(round["round"]), code)
			targets = append(targets, struct {
				selection map[string]any
				detail    map[string]any
				prefix    string
			}{part, detail, fmt.Sprintf("part_%d_%s", McdInt(round["round"]), code)})
		}
	}
	for _, target := range targets {
		mods := McdMap(target.detail["modifiers"])
		if mods["supported"] != true && target.detail["standard_configuration_supported"] != true {
			return nil, nil, errors.New("mcd_modifiers_unsupported")
		}
		for _, g := range McdRows(mods["groups"]) {
			if g["inactive"] == true {
				continue
			}
			field := fmt.Sprintf("%s_%d", target.prefix, McdInt(g["index"]))
			if McdHasChoice(line.Selection, field) {
				continue
			}
			kind := McdText(g["kind"])
			rows := McdRows(g["choices"])
			if kind == "toggle" || kind == "optional_choice" {
				// Optional defaults are official and free; explicit notes need a choice.
				for n, row := range rows {
					f := fmt.Sprintf("%s_%d", field, n)
					if McdHasChoice(line.Selection, f) {
						continue
					}
					options := []map[string]any{}
					for q := 0; q <= 1; q++ {
						if q == 1 && row["available"] != true {
							continue
						}
						label := "不选 "
						if q == 1 {
							label = "选择 "
						}
						options = append(options, map[string]any{"value": fmt.Sprintf("%s:%d", McdText(row["code"]), q), "label": label + McdText(row["name"]), "kind": "modifier", "field": f, "target": target.prefix, "modifier": map[string]any{"code": row["code"], "quantity": q}})
					}
					if line.Notes == "" {
						q := McdInt(row["default_quantity"])
						for _, choice := range options {
							if McdInt(McdMap(choice["modifier"])["quantity"]) == q {
								if err := McdApplyChoice(line, choice); err != nil {
									return nil, nil, err
								}
							}
						}
						continue
					}
					fields = append(fields, McdSelect(f, McdText(g["name"]), options, "value"))
					for _, c := range options {
						all[id+":"+f+":"+McdText(c["value"])] = c
					}
				}
				continue
			}
			if kind != "single_choice" {
				return nil, nil, errors.New("mcd_modifier_kind_unsupported")
			}
			options := []map[string]any{}
			for _, row := range rows {
				if row["available"] != true || row["selection_supported"] != true {
					continue
				}
				options = append(options, map[string]any{"value": McdText(row["code"]) + ":" + McdText(row["key"]), "label": McdText(row["name"]) + " · 加 " + McdText(row["extra_cny"]) + " 元", "name": row["name"], "kind": "modifier", "field": field, "target": target.prefix, "modifier": map[string]any{"code": row["code"], "key": row["key"], "quantity": 1}})
			}
			if choice := McdMentionChoice(note, options); choice != nil {
				if err := McdApplyChoice(line, choice); err != nil {
					return nil, nil, err
				}
				McdMarkNoteResolution(line.Selection, "_notes_matched")
				continue
			}
			fields = append(fields, McdSelect(field, McdText(g["name"]), options, "value"))
			for _, c := range options {
				all[id+":"+field+":"+McdText(c["value"])] = c
			}
		}
	}
	if len(fields) == 0 && strings.TrimSpace(line.Notes) != "" && !McdHasChoice(line.Selection, "_notes_matched") && !McdHasChoice(line.Selection, "_notes_confirmed") {
		return nil, nil, ErrMCDNotesUnresolved
	}
	return fields, all, nil
}

// Only a complete, unique official choice name is an automatic note binding.
// Negation, multiple requests and names shared by different targets need the
// existing configuration form, whose summary retains the owner's whole note.
func mcdNoteMatchCount(detail map[string]any, note string) int {
	if note == "" {
		return 0
	}
	count := 0
	for _, group := range McdRows(detail["groups"]) {
		for _, part := range McdRows(group["choices"]) {
			if part["available"] != true {
				continue
			}
			if McdText(part["name"]) == note {
				count++
			}
			count += mcdNoteMatchCount(part, note)
		}
	}
	for _, group := range McdRows(McdMap(detail["modifiers"])["groups"]) {
		if group["inactive"] == true || group["kind"] != "single_choice" {
			continue
		}
		for _, choice := range McdRows(group["choices"]) {
			if choice["available"] == true && choice["selection_supported"] == true && McdText(choice["name"]) == note {
				count++
			}
		}
	}
	return count
}
func McdMentionChoice(text string, rows []map[string]any) map[string]any {
	var result map[string]any
	for _, r := range rows {
		name := McdText(r["name"])
		if name == "" {
			name = McdText(McdMap(r["part"])["name"])
		}
		if name != "" && strings.TrimSpace(text) == name {
			if result != nil {
				return nil
			}
			result = McdClone(r)
		}
	}
	return result
}
func McdHasChoice(sel map[string]any, name string) bool {
	return McdMap(sel["_answered"])[name] == true
}
func McdMarkNoteResolution(selection map[string]any, name string) {
	answered := McdMap(selection["_answered"])
	if answered == nil {
		answered = map[string]any{}
	}
	answered[name] = true
	selection["_answered"] = answered
}
func mcdHasRound(sel map[string]any, round int64) bool {
	for _, r := range McdRows(sel["combo"]) {
		if McdInt(r["round"]) == round && r["_complete"] == true {
			return true
		}
	}
	return false
}
func mcdAppendRound(sel map[string]any, round int64, items []map[string]any) {
	if items == nil {
		items = []map[string]any{}
	}
	rows := McdRows(sel["combo"])
	rows = append(rows, map[string]any{"round": round, "items": items, "_complete": true})
	sel["combo"] = rows
}
func mcdComponentDetail(detail map[string]any, round int64, code string) map[string]any {
	for _, g := range McdRows(detail["groups"]) {
		if McdInt(g["round"]) == round {
			for _, part := range McdRows(g["choices"]) {
				if McdText(part["product_code"]) == code {
					return part
				}
			}
		}
	}
	return nil
}
func McdApplyChoice(line *app.MCDOrderLine, c map[string]any) error {
	field := McdText(c["field"])
	answered := McdMap(line.Selection["_answered"])
	if answered == nil {
		answered = map[string]any{}
	}
	if answered[field] == true {
		return errors.New("mcd_configuration_repeated")
	}
	answered[field] = true
	line.Selection["_answered"] = answered
	if c["kind"] == "component" {
		round := McdInt(c["round"])
		part := McdMap(c["part"])
		code := McdText(part["product_code"])
		groups := McdRows(line.Selection["combo"])
		index := -1
		for i, g := range groups {
			if McdInt(g["round"]) == round {
				index = i
			}
		}
		if index < 0 {
			groups = append(groups, map[string]any{"round": round, "items": []map[string]any{}})
			index = len(groups) - 1
		}
		items := McdRows(groups[index]["items"])
		found := false
		for _, item := range items {
			if item["product_code"] == code {
				q := McdInt(item["quantity"]) + 1
				if q > McdInt(part["max_quantity"]) {
					return errors.New("mcd_component_limit")
				}
				item["quantity"] = q
				found = true
			}
		}
		if !found {
			items = append(items, map[string]any{"product_code": code, "quantity": 1})
		}
		groups[index]["items"] = items
		line.Selection["combo"] = groups
		return nil
	}
	if c["kind"] != "modifier" {
		return errors.New("mcd_choice_kind_invalid")
	}
	modifier := McdMap(c["modifier"])
	target := McdText(c["target"])
	if target == "modifier" {
		line.Selection["modifiers"] = append(McdRows(line.Selection["modifiers"]), modifier)
		return nil
	}
	groups := McdRows(line.Selection["combo"])
	for _, g := range groups {
		items := McdRows(g["items"])
		for _, part := range items {
			if target == fmt.Sprintf("part_%d_%s", McdInt(g["round"]), McdText(part["product_code"])) {
				part["modifiers"] = append(McdRows(part["modifiers"]), modifier)
				g["items"] = items
				line.Selection["combo"] = groups
				return nil
			}
		}
	}
	return errors.New("mcd_modifier_target_missing")
}

// Strip runtime bookkeeping before crossing the closed cart schema.
func McdCartSelection(sel map[string]any) map[string]any {
	out := McdClone(sel)
	delete(out, "_answered")
	groups := McdRows(out["combo"])
	for _, g := range groups {
		delete(g, "_complete")
	}
	if groups != nil {
		out["combo"] = groups
	}
	return out
}

// McdSelectionExtraCents returns the surcharge for one configured menu item,
// using only its frozen public_detail/public_modifiers evidence. Component
// quantities multiply both diffPrice and the component's modifier prices;
// line.Quantity belongs to the later order-total calculation.
func McdSelectionExtraCents(line *app.MCDOrderLine) (int64, error) {
	total, err := mcdModifierExtraCents(line.Detail, line.Selection)
	if err != nil {
		return 0, err
	}
	groups := map[int64]map[string]any{}
	for _, group := range McdRows(line.Detail["groups"]) {
		groups[McdInt(group["round"])] = group
	}
	seen := map[int64]bool{}
	for _, selected := range McdRows(line.Selection["combo"]) {
		round := McdInt(selected["round"])
		group := groups[round]
		if group == nil || seen[round] {
			return 0, errors.New("mcd_component_price_unverified")
		}
		seen[round] = true
		quantity := int64(0)
		codes := map[string]bool{}
		for _, part := range McdRows(selected["items"]) {
			code := McdText(part["product_code"])
			q, quantityErr := mcdSelectionQuantity(part["quantity"])
			detail := mcdComponentDetail(line.Detail, round, code)
			if quantityErr != nil || detail == nil || detail["available"] != true || codes[code] || q < 1 || q > McdInt(detail["max_quantity"]) {
				return 0, errors.New("mcd_component_price_unverified")
			}
			codes[code] = true
			price, err := McdExtraPrice(detail["extra_cny"])
			if err != nil {
				return 0, err
			}
			modifier, err := mcdModifierExtraCents(detail, part)
			if err != nil {
				return 0, err
			}
			total += q * (price + modifier)
			quantity += q
		}
		if quantity < McdInt(group["min_quantity"]) || quantity > McdInt(group["max_quantity"]) {
			return 0, errors.New("mcd_component_quantity_unverified")
		}
	}
	for round, group := range groups {
		if !seen[round] && McdInt(group["min_quantity"]) > 0 {
			return 0, errors.New("mcd_component_missing")
		}
	}
	return total, nil
}

func mcdModifierExtraCents(detail, selection map[string]any) (int64, error) {
	selected := map[string]map[string]any{}
	for _, modifier := range McdRows(selection["modifiers"]) {
		code := McdText(modifier["code"])
		if code == "" || selected[code] != nil {
			return 0, errors.New("mcd_modifier_price_unverified")
		}
		selected[code] = modifier
	}
	total := int64(0)
	for _, group := range McdRows(McdMap(detail["modifiers"])["groups"]) {
		if group["inactive"] == true {
			continue
		}
		kind := McdText(group["kind"])
		if kind != "single_choice" && kind != "toggle" && kind != "optional_choice" {
			return 0, errors.New("mcd_modifier_price_unverified")
		}
		quantity := int64(0)
		for _, choice := range McdRows(group["choices"]) {
			code := McdText(choice["code"])
			modifier := selected[code]
			if kind == "single_choice" && McdText(modifier["key"]) != McdText(choice["key"]) {
				continue
			}
			if modifier == nil {
				return 0, errors.New("mcd_modifier_selection_missing")
			}
			q, quantityErr := mcdSelectionQuantity(modifier["quantity"])
			if quantityErr != nil || q > 1 || kind == "single_choice" && q != 1 || kind != "single_choice" && McdText(modifier["key"]) != "" {
				return 0, errors.New("mcd_modifier_quantity_unverified")
			}
			if q == 1 {
				if choice["available"] != true || choice["selection_supported"] != true {
					return 0, errors.New("mcd_modifier_price_unverified")
				}
				price, err := McdExtraPrice(choice["extra_cny"])
				if err != nil {
					return 0, err
				}
				total += price
			}
			quantity += q
			delete(selected, code)
		}
		if quantity < McdInt(group["min_quantity"]) || quantity > McdInt(group["max_quantity"]) {
			return 0, errors.New("mcd_modifier_quantity_unverified")
		}
	}
	if len(selected) != 0 {
		return 0, errors.New("mcd_modifier_price_unverified")
	}
	return total, nil
}

func mcdSelectionQuantity(value any) (int64, error) {
	raw, err := json.Marshal(value)
	var quantity *int64
	if err != nil || json.Unmarshal(raw, &quantity) != nil || quantity == nil || *quantity < 0 || *quantity > 20 {
		return 0, errors.New("mcd_selection_quantity_invalid")
	}
	return *quantity, nil
}

func McdExtraPrice(value any) (int64, error) {
	text, ok := value.(string)
	if !ok || mcdAmountNumber.FindString(text) != text || text == "" {
		return 0, errors.New("mcd_extra_price_missing")
	}
	parts := strings.Split(text, ".")
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > 1000000 {
		return 0, errors.New("mcd_extra_price_invalid")
	}
	fraction := int64(0)
	if len(parts) == 2 {
		fraction, _ = strconv.ParseInt(parts[1]+strings.Repeat("0", 2-len(parts[1])), 10, 64)
	}
	return whole*100 + fraction, nil
}
