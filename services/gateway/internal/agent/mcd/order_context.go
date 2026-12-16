package mcd

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// mcdPickupAgain asks for a new pickup time once the chosen one has passed.
const mcdPickupAgain = "pickup_again"

func (s *mcdOrderStage) context() error {
	for round := 0; round < 8; round++ {
		switch s.state.Phase {
		case "":
			// Stop before any store question when the required path cannot fit.
			affordable, err := s.mcdAffords(orderRequestCosts.Read("stores_favorites", false), 0)
			if err != nil {
				return err
			}
			if !affordable {
				s.state.StopReply = McdBudgetExceeded
				return nil
			}
			favorites, err := s.read("stores_favorites", nil)
			if err != nil {
				return err
			}
			rows, err := McdStores(favorites)
			if err != nil {
				return err
			}
			// Mentioned favorites come first. Favorites are pre-checked only while
			// one coupon probe and the complete required path still fit; the rest
			// stay listed and are checked after selection, like search results.
			if text := s.state.Intent.StoreText; text != "" {
				sort.SliceStable(rows, func(i, j int) bool {
					return strings.Contains(McdText(rows[i]["name"]), text) && !strings.Contains(McdText(rows[j]["name"]), text)
				})
			}
			listed := []map[string]any{}
			for i, store := range rows {
				if len(listed) == 20 {
					break
				}
				if i < McdMaxFavoriteChecks {
					affordable, err := s.mcdAffordsStorePrefetch()
					if err != nil {
						return err
					}
					if affordable {
						checked, err := s.storeContext(store)
						if err != nil {
							return err
						}
						if len(McdRows(checked["methods"])) > 0 {
							listed = append(listed, checked)
						}
						continue
					}
				}
				listed = append(listed, store)
			}
			if len(listed) == 0 {
				s.state.Phase = "city"
				continue
			}
			s.state.Stores = listed
			s.state.Phase = "favorite"
			return s.askStores(true, "")
		case "favorite", "store":
			if s.state.Answers == nil {
				return s.askStores(s.state.Phase == "favorite", "")
			}
			chosen := s.answer("context", "store")
			if chosen == McdOtherStoreOption {
				s.consumeAnswers()
				s.state.Phase = "city"
				continue
			}
			store := s.state.Candidates[chosen]
			if store == nil {
				return errors.New("mcd_store_not_in_snapshot")
			}
			fromFavorite := s.state.Phase == "favorite"
			s.consumeAnswers()
			if _, checked := store["methods"]; !checked {
				costs := orderRequestCosts
				affordable, err := s.mcdAffords(costs.Read("pickup_slots", false)+costs.Read("pickup_methods", false), 0)
				if err != nil {
					return err
				}
				if !affordable {
					s.state.StopReply = McdBudgetExceeded
					return nil
				}
				store, err = s.storeContext(store)
				if err != nil {
					return err
				}
				if len(McdRows(store["methods"])) == 0 {
					remaining := []map[string]any{}
					for _, row := range s.state.Stores {
						if row["store_code"] != chosen {
							remaining = append(remaining, row)
						}
					}
					s.state.Stores = remaining
					return s.askStores(fromFavorite, "该门店不支持已启用的取餐方式，请选择其他门店")
				}
			}
			s.state.Store = map[string]any{"store_code": store["store_code"], "name": store["name"], "address": store["address"]}
			s.state.Methods = McdRows(store["methods"])
			s.state.Slots = McdStrings(store["slots"])
			s.state.Phase = "pickup"
		case "city":
			if s.state.Searches >= 3 {
				s.state.StopReply = "未选定门店，未下单"
				return nil
			}
			if s.state.PendingKind != "city" || s.state.Answers == nil {
				if affordable, err := s.mcdAffords(orderRequestCosts.Read("cities_list", false), 0); err != nil || !affordable {
					if err == nil {
						s.state.StopReply = McdBudgetExceeded
					}
					return err
				}
				cities, err := s.read("cities_list", nil)
				if err != nil {
					return err
				}
				rows, err := McdNamedCandidates(cities["cities"], "city_code")
				if err != nil {
					return err
				}
				if len(rows) == 0 {
					return errors.New("mcd_no_cities")
				}
				for _, c := range rows {
					c["label"] = McdText(c["name"])
				}
				return s.ask("city", []app.ApprovalInputEntry{McdEntry("context", "选择门店城市", McdSelect("city", "城市", rows, "city_code"), app.ApprovalInputField{Name: "store_keyword", Label: "区、街道或门店关键词（可选）", Type: app.ApprovalInputText, MaxLength: 40})}, McdCandidates(rows, "city_code"))
			}
			city := s.answer("context", "city")
			keyword := s.answer("context", "store_keyword")
			if s.state.Candidates[city] == nil {
				return errors.New("mcd_city_not_in_snapshot")
			}
			s.consumeAnswers()
			s.state.Searches++
			stores := []map[string]any{}
			for page := 1; page <= 3; page++ {
				affordable, err := s.mcdAffords(orderRequestCosts.StoreSearch(), 0)
				if err != nil {
					return err
				}
				if !affordable {
					if page == 1 {
						s.state.StopReply = McdBudgetExceeded
						return nil
					}
					break
				}
				out, err := s.read("stores_search", map[string]any{"city_code": city, "keyword": keyword, "page": page, "limit": 30})
				if err != nil {
					return err
				}
				rows, err := McdStores(out)
				if err != nil {
					return err
				}
				stores = append(stores, rows...)
				if out["has_more"] != true {
					break
				}
			}
			if len(stores) > 90 {
				stores = stores[:90]
			}
			s.state.Stores = stores
			s.state.Phase = "store"
			return s.askStores(false, "")
		case "pickup":
			if s.state.Answers != nil {
				if v := s.answer("context", "pickup_method"); v != "" {
					if !slices.ContainsFunc(s.state.Methods, func(method map[string]any) bool { return method["code"] == v }) {
						return errors.New("mcd_pickup_method_outside_snapshot")
					}
					s.state.EatType = v
				}
				if v := s.answer("context", "pickup_time"); v != "" {
					if !slices.Contains(s.state.Slots, v) {
						return errors.New("mcd_pickup_time_outside_snapshot")
					}
					s.state.PickupAt = v
				}
				if v, exists := s.state.Answers["context"]["max_amount"]; exists {
					amount, ok := McdAmountNumberValue(v)
					if !ok {
						return errors.New("mcd_amount_invalid")
					}
					s.state.LimitCents = min(amount, s.state.MaxOrderCents)
				}
				s.consumeAnswers()
			}
			fields := []app.ApprovalInputField{}
			if s.state.EatType == "" {
				methods := s.state.Methods
				if len(methods) == 1 && s.state.Intent.PickupMethodText == "" {
					s.state.EatType = McdText(methods[0]["code"])
				} else if selected := McdUniqueText(s.state.Intent.PickupMethodText, methods, "code"); selected != "" {
					s.state.EatType = selected
				} else {
					fields = append(fields, McdSelect("pickup_method", "取餐方式", methods, "code"))
				}
			}
			if s.state.PickupAt == "" {
				if len(s.state.Slots) == 0 {
					return errors.New("mcd_no_pickup_slots")
				}
				if s.state.Intent.PickupTimeText == "" {
					s.state.PickupAt = McdEarliestSlot(s.state.Slots, time.Now().Add(McdPickupLead))
					s.state.PickupDefaulted = true
					if s.state.PickupAt == "" {
						s.state.StopReply = "未下单：门店暂无可选取餐时间"
						return nil
					}
				} else if exact := McdMatchTime(s.state.Intent.PickupTimeText, s.state.Slots); exact != "" {
					s.state.PickupAt = exact
				} else {
					rows := []map[string]any{}
					for _, slot := range s.state.Slots {
						rows = append(rows, map[string]any{"value": slot, "label": slot})
					}
					fields = append(fields, McdSelect("pickup_time", "取餐时间", rows, "value"))
				}
			}
			if s.state.LimitCents == 0 {
				low, high := 0.01, float64(s.state.MaxOrderCents)/100
				fields = append(fields, app.ApprovalInputField{Name: "max_amount", Label: "本单金额上限（元）", Type: app.ApprovalInputNumber, Required: true, Min: &low, Max: &high})
			}
			if len(fields) > 0 {
				return s.ask("pickup", []app.ApprovalInputEntry{McdEntry("context", "确认取餐信息", fields...)}, nil)
			}
			s.state.Phase = ""
			return nil
		default:
			return errors.New("mcd_context_phase_invalid")
		}
	}
	return errors.New("mcd_context_round_limit")
}

func (s *mcdOrderStage) askStores(favorites bool, note string) error {
	rows := []map[string]any{}
	for _, store := range s.state.Stores {
		row := McdClone(store)
		row["label"] = McdText(row["name"]) + " · " + McdText(row["address"])
		if opening := McdText(row["opening_time"]); opening != "" {
			row["label"] = McdText(row["label"]) + " · " + opening + "–" + McdText(row["closing_time"])
		}
		rows = append(rows, row)
	}
	field := McdSelect("store", "确认门店", rows, "store_code")
	label := "重新搜索"
	if favorites {
		label = "不是这些，选择其他门店"
	}
	field.Options = append(field.Options, app.ApprovalInputOption{Value: McdOtherStoreOption, Label: label})
	entry := McdEntry("context", "请选择本次订单的门店", field)
	entry.Summary = note
	return s.ask("store", []app.ApprovalInputEntry{entry}, McdCandidates(rows, "store_code"))
}

func (s *mcdOrderStage) storeContext(store map[string]any) (map[string]any, error) {
	code := McdText(store["store_code"])
	slots, err := s.read("pickup_slots", map[string]any{"store_code": code})
	if err != nil {
		return nil, err
	}
	times := McdPickupSlots(slots)
	if times == nil {
		return nil, errors.New("mcd_pickup_slots_schema_changed")
	}
	out := McdClone(store)
	out["slots"] = times
	out["methods"] = []map[string]any{}
	if len(times) == 0 {
		return out, nil
	}
	qualified := s.hub.Config().MCDSelection.QualifiedEatTypes
	if len(qualified) == 0 {
		return nil, errors.New("mcd_no_qualified_pickup")
	}
	methods, err := s.read("pickup_methods", map[string]any{"store_code": code, "pickup_at": times[0], "eat_type": qualified[0], "max_amount_cny": McdYuan(s.state.MaxOrderCents)})
	if err != nil {
		return nil, err
	}
	filtered := []map[string]any{}
	rows, err := McdNamedCandidates(methods["methods"], "code")
	if err != nil {
		return nil, err
	}
	for _, method := range rows {
		supported, ok := method["checkout_supported"].(bool)
		if !ok {
			return nil, errors.New("mcd_pickup_methods_schema_changed")
		}
		if supported && slices.Contains(qualified, McdText(method["code"])) {
			method["label"] = McdText(method["name"])
			filtered = append(filtered, method)
		}
	}
	out["methods"] = filtered
	return out, nil
}

// mcdEnsurePickupFresh runs before any cart write. Store and menu questions can
// take minutes, so a slot that is too close is re-read: a runtime-chosen one
// moves to the earliest usable slot, and an owner-chosen one is never silently
// replaced but asked again from the current slots.
func (s *mcdOrderStage) mcdEnsurePickupFresh() error {
	if s.state.PendingKind == mcdPickupAgain && s.state.Answers != nil {
		chosen := s.answer("context", "pickup_time")
		if !slices.Contains(s.state.Slots, chosen) {
			return errors.New("mcd_pickup_time_outside_snapshot")
		}
		s.state.PickupAt = chosen
		s.consumeAnswers()
	}
	at, err := time.Parse(time.RFC3339, s.state.PickupAt)
	if err != nil {
		return errors.New("mcd_pickup_time_invalid")
	}
	deadline := time.Now().Add(McdPickupLead)
	if at.After(deadline) {
		return nil
	}
	if !s.state.PickupDefaulted {
		affordable, err := s.mcdAffords(orderRequestCosts.Read("pickup_slots", false), 0)
		if err != nil {
			return err
		}
		if !affordable {
			s.state.StopReply = "未下单：所选取餐时间已过，请重新点餐"
			return nil
		}
	}
	slots, err := s.read("pickup_slots", map[string]any{"store_code": McdText(s.state.Store["store_code"])})
	if err != nil {
		return err
	}
	times := McdPickupSlots(slots)
	if times == nil {
		return errors.New("mcd_pickup_slots_schema_changed")
	}
	s.state.Slots = times
	earliest := McdEarliestSlot(times, deadline)
	if earliest == "" {
		s.state.StopReply = "未下单：门店暂无可选取餐时间"
		return nil
	}
	if s.state.PickupDefaulted {
		s.state.PickupAt = earliest
		return nil
	}
	rows := []map[string]any{}
	for _, slot := range times {
		if t, err := time.Parse(time.RFC3339, slot); err == nil && t.After(deadline) {
			rows = append(rows, map[string]any{"value": slot, "label": slot})
		}
	}
	entry := McdEntry("context", "重新选择取餐时间", McdSelect("pickup_time", "取餐时间", rows, "value"))
	entry.Summary = "原来选择的取餐时间已过，请重新选择。"
	return s.ask(mcdPickupAgain, []app.ApprovalInputEntry{entry}, nil)
}
