package agent

import (
	"errors"
	"strings"

	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func (s *mcdOrderStage) menu() error {
	if s.state.Answers != nil {
		for i := range s.state.Lines {
			id := mcdworkflow.McdQuestionID(i)
			line := &s.state.Lines[i]
			for field, value := range s.state.Answers[id] {
				candidate := s.state.Candidates[id+":"+field+":"+mcdworkflow.McdText(value)]
				if candidate == nil {
					return errors.New("mcd_menu_answer_outside_snapshot")
				}
				if field == "product" {
					line.Product = mcdworkflow.McdClone(candidate)
				} else {
					if err := mcdworkflow.McdApplyChoice(line, candidate); err != nil {
						return err
					}
					if s.state.PendingKind == "configuration" && strings.TrimSpace(line.Notes) != "" {
						// The configuration form explicitly explains that its official
						// selections replace any unparsed customization request.
						mcdworkflow.McdMarkNoteResolution(line.Selection, "_notes_confirmed")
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
		id := mcdworkflow.McdQuestionID(i)
		if line.Product != nil {
			continue
		}
		out, err := s.read("menu_list", map[string]any{"keyword": line.Text, "limit": 20})
		if err != nil {
			return err
		}
		rows := mcdworkflow.McdRows(out["products"])
		if len(rows) == 0 {
			affordable, err := s.mcdAffords(s.runtime.tools.MCDRequestCosts().Read("menu_list", false), 0)
			if err != nil {
				return err
			}
			if !affordable {
				s.state.StopReply = mcdworkflow.McdBudgetExceeded
				return nil
			}
			out, err = s.read("menu_list", map[string]any{"limit": 50})
			if err != nil {
				return err
			}
			rows = mcdworkflow.McdRows(out["products"])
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
			line.Product = mcdworkflow.McdClone(ranked[0])
			continue
		}
		for _, row := range ranked {
			row["label"] = mcdworkflow.McdText(row["name"]) + " · " + mcdworkflow.McdText(row["display_price_cny"]) + " 元"
			candidates[id+":product:"+mcdworkflow.McdText(row["offer_id"])] = row
		}
		entries = append(entries, mcdworkflow.McdEntry(id, line.Text, mcdworkflow.McdSelect("product", "餐品", ranked, "offer_id")))
	}
	if len(entries) > 0 {
		return s.ask("products", entries, candidates)
	}
	entries = nil
	candidates = map[string]map[string]any{}
	for i := range s.state.Lines {
		line := &s.state.Lines[i]
		id := mcdworkflow.McdQuestionID(i)
		if line.Selection == nil {
			code, offer := mcdworkflow.McdText(line.Product["product_code"]), mcdworkflow.McdText(line.Product["offer_id"])
			if code == "" || offer == "" {
				return errors.New("mcd_product_identity_missing")
			}
			detail, err := s.read("product_detail", map[string]any{"product_code": code, "offer_id": offer})
			if err != nil {
				return err
			}
			if mcdworkflow.McdText(detail["product_code"]) != code || mcdworkflow.McdText(detail["offer_id"]) != offer || mcdworkflow.McdInt(detail["max_quantity"]) < int64(line.Quantity) {
				return errors.New("mcd_product_detail_mismatch")
			}
			if len(mcdworkflow.McdStrings(detail["configuration_issues"])) > 0 {
				s.state.StopReply = "未下单：所选餐品需要在麦当劳 App 配置"
				return nil
			}
			line.Detail = detail
			line.Selection = map[string]any{"product_code": code, "offer_id": offer, "quantity": line.Quantity}
			price, ok := mcdworkflow.McdAmount(mcdworkflow.McdText(line.Product["display_price_cny"]))
			if !ok {
				return errors.New("mcd_display_price_missing")
			}
			line.MenuCents = price
		}
		fields, choices, err := mcdworkflow.McdConfiguration(line, id)
		if err != nil {
			s.state.StopReply = "未下单：所选餐品需要在麦当劳 App 配置"
			if errors.Is(err, mcdworkflow.ErrMCDNotesUnresolved) {
				s.state.StopReply = "未下单：无法按官方选项确认定制备注，请在麦当劳 App 配置"
			}
			return err
		}
		if len(fields) > 0 {
			entry := mcdworkflow.McdEntry(id, mcdworkflow.McdText(line.Detail["name"]), fields...)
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
		base, ok := mcdworkflow.McdAmount(mcdworkflow.McdText(line.Product["display_price_cny"]))
		extra, err := mcdworkflow.McdSelectionExtraCents(line)
		if !ok || err != nil {
			return errors.New("mcd_configured_price_unverified")
		}
		// Recompute from frozen official prices on every resume; never increment
		// the previous total or multiply the per-item price by order quantity.
		line.MenuCents = base + extra
		line.RegularSelection = mcdworkflow.McdClone(line.Selection)
	}
	return nil
}
