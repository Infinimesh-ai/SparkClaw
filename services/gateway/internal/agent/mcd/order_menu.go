package mcd

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func (s *mcdOrderStage) menu() error {
	if s.state.Answers != nil {
		for i := range s.state.Lines {
			id := McdQuestionID(i)
			line := &s.state.Lines[i]
			for field, value := range s.state.Answers[id] {
				candidate := s.state.Candidates[id+":"+field+":"+McdText(value)]
				if candidate == nil {
					return errors.New("mcd_menu_answer_outside_snapshot")
				}
				switch field {
				case "product":
					line.Product = McdClone(candidate)
				case "quantity":
					line.Quantity = int(McdInt(candidate["quantity"]))
				case "notes":
					McdMarkNoteResolution(line.Selection, "_notes_confirmed")
				default:
					if err := McdApplyChoice(line, candidate); err != nil {
						return err
					}
					if s.state.PendingKind == "configuration" && strings.TrimSpace(line.Notes) != "" {
						// The configuration form explicitly explains that its official
						// selections replace any unparsed customization request.
						McdMarkNoteResolution(line.Selection, "_notes_confirmed")
					}
				}
			}
		}
		s.consumeAnswers()
	}
	entries := []app.ApprovalInputEntry{}
	candidates := map[string]map[string]any{}
	for i := range s.state.Lines {
		line := &s.state.Lines[i]
		id := McdQuestionID(i)
		if line.Product != nil {
			continue
		}
		out, err := s.read("menu_list", map[string]any{"keyword": line.Text, "limit": 20})
		if err != nil {
			return err
		}
		rows := McdRows(out["products"])
		if len(rows) == 0 {
			affordable, err := s.mcdAffords(orderRequestCosts.Read("menu_list", false), 0)
			if err != nil {
				return err
			}
			if !affordable {
				s.state.StopReply = McdBudgetExceeded
				return nil
			}
			out, err = s.read("menu_list", map[string]any{"limit": 50})
			if err != nil {
				return err
			}
			rows = McdRows(out["products"])
		}
		if len(rows) > 50 {
			rows = rows[:50]
		}
		ranked, unique, err := s.rank(line.Text, rows)
		if err != nil {
			s.state.StopReply = "模型暂时不可用"
			return err
		}
		if unique {
			line.Product = McdClone(ranked[0])
			continue
		}
		for _, row := range ranked {
			row["label"] = McdText(row["name"]) + " · " + McdText(row["display_price_cny"]) + " 元"
			candidates[id+":product:"+McdText(row["offer_id"])] = row
		}
		entries = append(entries, McdEntry(id, line.Text, McdSelect("product", "餐品", ranked, "offer_id")))
	}
	if len(entries) > 0 {
		return s.ask("products", entries, candidates)
	}
	entries = nil
	candidates = map[string]map[string]any{}
	for i := range s.state.Lines {
		line := &s.state.Lines[i]
		id := McdQuestionID(i)
		if line.Detail != nil {
			continue
		}
		code, offer := McdText(line.Product["product_code"]), McdText(line.Product["offer_id"])
		if code == "" || offer == "" {
			return errors.New("mcd_product_identity_missing")
		}
		detail, err := s.read("product_detail", map[string]any{"product_code": code, "offer_id": offer})
		if err != nil {
			return err
		}
		most := McdInt(detail["max_quantity"])
		if McdText(detail["product_code"]) != code || McdText(detail["offer_id"]) != offer || most < 1 {
			return errors.New("mcd_product_detail_mismatch")
		}
		if len(McdStrings(detail["configuration_issues"])) > 0 {
			s.state.StopReply = "未下单：所选餐品需要在麦当劳 App 配置"
			return nil
		}
		line.Detail = detail
		if most >= int64(line.Quantity) {
			continue
		}
		rows := []map[string]any{}
		for n := int64(1); n <= most; n++ {
			count := strconv.FormatInt(n, 10)
			rows = append(rows, map[string]any{"value": count, "label": count + " 份"})
			candidates[id+":quantity:"+count] = map[string]any{"quantity": n}
		}
		entry := McdEntry(id, McdText(detail["name"]), McdSelect("quantity", "数量", rows, "value"))
		entry.Summary = fmt.Sprintf("这款餐品每单最多 %d 份，原来要 %d 份。", most, line.Quantity)
		entries = append(entries, entry)
	}
	if len(entries) > 0 {
		return s.ask("quantity", entries, candidates)
	}
	for i := range s.state.Lines {
		line := &s.state.Lines[i]
		id := McdQuestionID(i)
		if line.Selection == nil {
			line.Selection = map[string]any{"product_code": line.Product["product_code"], "offer_id": line.Product["offer_id"], "quantity": line.Quantity}
			price, ok := McdAmount(McdText(line.Product["display_price_cny"]))
			if !ok {
				return errors.New("mcd_display_price_missing")
			}
			line.MenuCents = price
		}
		fields, choices, err := McdConfiguration(line, id)
		if errors.Is(err, ErrMCDNotesUnresolved) {
			// No official choice carries the note, so the owner decides
			// whether the order still stands without it.
			entry := McdEntry(id, McdText(line.Detail["name"]), mcdChoice("notes", "备注无法按官方选项下单", app.ApprovalInputOption{Value: "without_notes", Label: "不带备注继续"}))
			entry.Summary = "原定制备注：" + line.Notes
			entries = append(entries, entry)
			candidates[id+":notes:without_notes"] = map[string]any{"notes": false}
			continue
		}
		if err != nil {
			s.state.StopReply = "未下单：所选餐品需要在麦当劳 App 配置"
			return err
		}
		if len(fields) > 0 {
			entry := McdEntry(id, McdText(line.Detail["name"]), fields...)
			if strings.TrimSpace(line.Notes) != "" {
				entry.Summary = "原定制备注：" + line.Notes + "\n请确认下列官方选项；提交后仅按所选配置下单，不另行应用备注。若选项不能满足要求，请取消点餐。"
			}
			entries = append(entries, entry)
			for k, v := range choices {
				candidates[k] = v
			}
		}
	}
	if len(entries) > 0 {
		return s.ask("configuration", entries, candidates)
	}
	for i := range s.state.Lines {
		line := &s.state.Lines[i]
		base, ok := McdAmount(McdText(line.Product["display_price_cny"]))
		extra, err := McdSelectionExtraCents(line)
		if !ok || err != nil {
			return errors.New("mcd_configured_price_unverified")
		}
		// Recompute from frozen official prices on every resume; never increment
		// the previous total or multiply the per-item price by order quantity.
		line.MenuCents = base + extra
		line.RegularSelection = McdClone(line.Selection)
	}
	return nil
}
