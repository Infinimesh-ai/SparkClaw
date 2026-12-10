package mcd

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

func mcdReadDefinition() app.ToolDefinition {
	properties := map[string]any{"operation": map[string]any{"type": "string", "enum": []string{"membership_assets", "stores_favorites", "cities_list", "stores_search", "store_get", "pickup_slots", "pickup_methods", "menu_list", "product_detail", "coupons_list", "coupon_products", "cart_get"}}}
	for _, field := range []string{"store_code", "pickup_at", "eat_type", "max_amount_cny", "keyword", "city_code", "latitude", "longitude", "product_code", "offer_id", "coupon_ref", "variant_of"} {
		properties[field] = map[string]any{"type": "string", "maxLength": 256}
	}
	for _, field := range []string{"offset", "limit", "page"} {
		properties[field] = map[string]any{"type": "integer", "minimum": 0, "maximum": 10000}
	}
	return app.ToolDefinition{Name: "mcd.selection.read", Description: "Read the connected McDonald's account's restaurants, pickup options, menus, benefits or cart. Use original product/coupon identifiers from returned evidence. Checkout context requires the user's exact store, future pickup time, supported pickup method and amount ceiling. Coordinates are decimal strings. This tool cannot change a cart, create an order or pay.", InputSchema: core.StrictObjectSchema([]string{"operation"}, properties), Idempotent: true, OutputSchema: core.ObjectValueSchema(), TimeoutMS: 90000, Sandbox: "forbidden", Audit: "always"}
}
func mcdReadRegistration() core.Registration {
	return core.WorkflowRegistration(core.Registration{Enabled: func(c config.Config) bool { return c.MCDSelection.Enabled }, Run: hubRun(hub.mcdRead)}, app.ToolCapabilityMCDSelection, nil,
		"Read the authorized McDonald's selection session.", "Use only for the dining.mcd_order Workflow and exact owner-provided context.", "Never infer an account, store, pickup time, price, product identity, consent or payment authority.", app.ToolEffectExternalRead)
}
func (h hub) mcdRead(ctx context.Context, args map[string]any, session, run string) (core.Result, error) {
	active, err := h.requireMCDWorkflow(ctx, session, run, "context", "menu", "offer", "cart")
	if err != nil {
		return core.Result{}, err
	}
	// The cart node may only re-read pickup slots for a stale default time.
	if active.Workflow.ActiveNodeIDs[0] == "cart" && args["operation"] != "pickup_slots" {
		return core.Result{}, errors.New("mcd_order_workflow_required")
	}
	if h.MCDSelection() == nil {
		return core.Result{}, errors.New("mcd_selection_unavailable")
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return core.Result{}, err
	}
	result, err := h.MCDSelection().Read(ctx, raw)
	// Result content belongs only to the execution's bounded transient store.
	return core.Result{Output: result}, err
}
