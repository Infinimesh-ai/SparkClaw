package mcd

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// realModelRuntime serves the two model calls of the order stage; every
// other runtime call would panic, so nothing can reach the ordering service.
type realModelRuntime struct {
	workflowprofile.StageRuntime
	models modelrouter.Router
	store  *store.MemoryStore
}

func (r realModelRuntime) Store() workflowprofile.StageStore { return r.store }

func (r realModelRuntime) ChatWithProfileOptions(ctx context.Context, op modelcapacity.Operation, profile, system, user string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	return r.models.ChatWithProfileOptions(ctx, op, profile, system, user, options)
}

func realOrderStage(t *testing.T, query string) *mcdOrderStage {
	t.Helper()
	if os.Getenv("SPARKCLAW_RUN_REAL_MCD") != "1" {
		t.Skip("set SPARKCLAW_RUN_REAL_MCD=1 with SPARKCLAW_MODEL_CAPACITY_PROFILE, SPARKCLAW_FAST_BASE_URL and SPARKCLAW_FAST_MODEL")
	}
	cfg := configtest.MustLoadProfile(os.Getenv("SPARKCLAW_MODEL_CAPACITY_PROFILE"))
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL, cfg.Model.Fast.Model = os.Getenv("SPARKCLAW_FAST_BASE_URL"), os.Getenv("SPARKCLAW_FAST_MODEL")
	st := store.NewMemoryStore()
	run := app.AgentRun{ID: app.NewID("run"), Workflow: &app.WorkflowState{Route: app.RouteDecision{Slots: app.RouteSlots{Query: query}}}}
	return &mcdOrderStage{ctx: t.Context(), runtime: realModelRuntime{models: modelrouter.New(cfg), store: st}, run: run, state: &app.MCDOrderState{MaxOrderCents: 50000}}
}

// The intent keeps every item, its quantity and its notes, and says nothing
// the owner did not say.
func TestRealMCDOrderIntent(t *testing.T) {
	type line struct {
		text, notes string
		quantity    int // 0: the owner gave none
	}
	for _, c := range []struct {
		query               string
		items               []line
		store, time, amount string
		unsaidStore         bool
	}{
		{query: "帮我点一份麦当劳的巨无霸套餐", items: []line{{text: "巨无霸"}}, unsaidStore: true},
		{query: "麦当劳来两个板烧鸡腿堡，一杯中可乐去冰，到人民广场店自取", items: []line{{"板烧", "", 2}, {"可乐", "去冰", 1}}, store: "人民广场"},
		{query: "麦当劳点三份大薯条和一个麦辣鸡腿堡不要生菜，中午十二点半去拿，别超过80块", items: []line{{"薯条", "", 3}, {"麦辣鸡腿堡", "生菜", 1}}, time: "十二点半", amount: "80", unsaidStore: true},
		{query: "Order two McChicken and a large fries from McDonald's, keep it under 60 yuan", items: []line{{"McChicken", "", 2}, {"fries", "", 1}}, amount: "60", unsaidStore: true},
		{query: "麦当劳，麦乐鸡十块的要一份，蘸酱要甜酸酱，再来一个香芋派", items: []line{{"麦乐鸡", "甜酸酱", 1}, {"香芋派", "", 1}}, unsaidStore: true},
		{query: "在西湖银泰的麦当劳点一个吉士汉堡，不放酸黄瓜，再加四个麦辣鸡翅", items: []line{{"吉士汉堡", "酸黄瓜", 1}, {"鸡翅", "", 4}}, store: "西湖银泰"},
		{query: "麦当劳来杯美式，热的，明早八点取", items: []line{{"美式", "热", 0}}, time: "八点", unsaidStore: true},
		{query: "Get me a Filet-O-Fish without tartar sauce and three apple pies at the Jing'an McDonald's", items: []line{{"Filet-O-Fish", "tartar", 1}, {"apple pie", "", 3}}, store: "Jing'an"},
	} {
		t.Run(c.query, func(t *testing.T) {
			s := realOrderStage(t, c.query)
			if err := s.intent(); err != nil {
				t.Fatal(err)
			}
			got := *s.state.Intent
			t.Logf("intent = %+v", got)
			if len(got.Items) != len(c.items) {
				t.Fatalf("items = %+v", got.Items)
			}
			for i, want := range c.items {
				item := got.Items[i]
				if !strings.Contains(strings.ToLower(item.Text), strings.ToLower(want.text)) || !strings.Contains(item.Text+item.Notes, want.notes) {
					t.Errorf("item %d = %+v, want %+v", i, item, want)
				}
				if want.notes == "" && item.Notes != "" {
					t.Errorf("item %d notes = %q for a food without changes", i, item.Notes)
				}
				if want.quantity == 0 && item.Quantity != nil && *item.Quantity != 1 || want.quantity > 0 && (item.Quantity == nil && want.quantity != 1 || item.Quantity != nil && *item.Quantity != want.quantity) {
					t.Errorf("item %d quantity = %v, want %d", i, item.Quantity, want.quantity)
				}
			}
			if !strings.Contains(got.StoreText, c.store) || c.unsaidStore && got.StoreText != "" || !strings.Contains(got.PickupTimeText, c.time) || !strings.Contains(got.MaxAmountText, c.amount) || c.amount == "" && got.MaxAmountText != "" {
				t.Errorf("store=%q time=%q amount=%q", got.StoreText, got.PickupTimeText, got.MaxAmountText)
			}
		})
	}
}

// The ranking puts the asked food first, claims a unique match only when one
// candidate is it, and never substitutes another food.
func TestRealMCDOrderRank(t *testing.T) {
	menu := []map[string]any{}
	for _, m := range [][3]string{
		{"o1", "巨无霸", "单品汉堡"}, {"o2", "巨无霸中套餐", "巨无霸、中薯条、中可乐"}, {"o3", "巨无霸大套餐", "巨无霸、大薯条、大可乐"},
		{"o4", "板烧鸡腿堡", "单品汉堡"}, {"o5", "麦辣鸡腿堡", "单品汉堡"}, {"o6", "薯条（大）", "小食"}, {"o7", "薯条（中）", "小食"}, {"o8", "可口可乐（中）", "饮料"},
	} {
		menu = append(menu, map[string]any{"offer_id": m[0], "product_code": "p" + m[0], "name": m[1], "description": m[2], "display_price_cny": "20.00"})
	}
	for _, c := range []struct {
		text, first string // first is empty when nothing on the menu is the food
		unique      bool
	}{
		{"板烧鸡腿堡", "o4", true}, {"大薯条", "o6", true}, {"巨无霸大套餐", "o3", true}, {"巨无霸套餐", "", false}, {"中杯可乐", "o8", true}, {"麦旋风", "none", false}, {"中份的薯条", "o7", true}, {"薯条", "", false}, {"麦辣的那个汉堡", "o5", true},
	} {
		t.Run(c.text, func(t *testing.T) {
			ranked, unique, err := realOrderStage(t, "").rank(c.text, menu)
			if err != nil {
				t.Fatal(err)
			}
			ids := []any{}
			for _, r := range ranked {
				ids = append(ids, r["offer_id"])
			}
			t.Logf("ranked=%v unique=%v", ids, unique)
			switch c.first {
			case "none":
				if unique {
					t.Error("a food missing from the menu was matched")
				}
			case "":
				if len(ids) < 2 || unique {
					t.Errorf("ambiguous size: ranked=%v unique=%v", ids, unique)
				}
			default:
				if len(ids) == 0 || ids[0] != c.first || unique != c.unique {
					t.Errorf("ranked=%v unique=%v", ids, unique)
				}
			}
		})
	}
}
