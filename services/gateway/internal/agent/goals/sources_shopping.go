package goals

import (
	"context"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// The shopping source looks a watch item's product up on JD and Taobao with
// the product search site scripts in the backend browser (package
// productsearch). Each check searches the same product and hands the goal
// model the platform's listings with their displayed prices. The first
// check picks the listing to follow on each platform (the first one with a
// plain price), so later checks compare the price of the same listing.

// GoalProduct is one listing a platform showed.
type GoalProduct struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Price      *float64 `json:"price"`
	PriceText  string   `json:"price_text"`
	PriceLabel string   `json:"price_label"`
	Shop       string   `json:"shop"`
	Sales      string   `json:"sales"`
}

// GoalProductResult is one platform's search: Status ok, no_results,
// login_required, verification_required or search_unavailable.
type GoalProductResult struct {
	Platform   string
	Query      string
	SearchURL  string
	ObservedAt string
	Status     string
	Message    string
	Items      []GoalProduct
}

// GoalProductSearcher is a backend that runs the product search scripts.
type GoalProductSearcher interface {
	// GoalShoppingReady reports whether products can be searched at all.
	GoalShoppingReady() bool
	// SearchGoalProduct searches q on platform (jd or taobao).
	SearchGoalProduct(ctx context.Context, platform string, q goal.ProductQuery, limit int) (GoalProductResult, error)
}

const (
	shoppingSourceID = "shopping"
	shoppingListings = 5
)

type shoppingGoalSource struct{ searcher GoalProductSearcher }

func (shoppingGoalSource) ID() string               { return shoppingSourceID }
func (shoppingGoalSource) Provides() []string       { return []string{goal.ChannelShopping} }
func (shoppingGoalSource) NeedsAuthorization() bool { return false }
func (s shoppingGoalSource) Available() bool        { return s.searcher != nil && s.searcher.GoalShoppingReady() }

func (s shoppingGoalSource) fetch(ctx context.Context, e *Execution, needs []GoalNeed, _ bool, _ *GoalFetchPlan) (GoalFetchPlan, []GoalEvidence, error) {
	plan := GoalFetchPlan{Fetch: true, Reason: "product prices read from the shopping platforms"}
	evidence := []GoalEvidence{}
	for _, n := range needs {
		if ctx.Err() != nil {
			return plan, evidence, ctx.Err()
		}
		spec := goal.SourceSpec{Channel: goal.ChannelShopping}
		if n.Spec != nil {
			spec = *n.Spec
		}
		learned := false
		if goal.CleanProduct(spec.Product) == nil {
			// Setup named no product: search the item's name.
			spec.Product = goal.CleanProduct(&goal.ProductQuery{Name: firstNonEmpty(n.Name, n.Need)})
			learned = spec.Product != nil
		}
		query := "shopping: " + productText(spec.Product)
		plan.Queries = append(plan.Queries, goalQuery{Query: query, ItemID: n.ItemID})
		ev, tracked := s.read(ctx, n, spec)
		ev.Query = query
		if len(tracked) > 0 {
			spec.Tracked = tracked
			learned = true
		}
		if learned && n.ItemID != "" {
			e.learnSpec(n.ItemID, spec)
		}
		evidence = append(evidence, ev)
	}
	return plan, evidence, nil
}

// read searches one need's product on its platforms. tracked is the
// listings followed after this check when the check chose new ones.
func (s shoppingGoalSource) read(ctx context.Context, n GoalNeed, spec goal.SourceSpec) (GoalEvidence, map[string]string) {
	ev := GoalEvidence{}
	if n.ItemID != "" {
		ev.ItemIDs = []string{n.ItemID}
	}
	if spec.Product == nil {
		ev.Error = "product_missing"
		ev.Result = map[string]any{"channel": goal.ChannelShopping}
		return ev, nil
	}
	platforms := spec.Platforms
	if len(platforms) == 0 {
		platforms = goal.Platforms
	}
	tracked := map[string]string{}
	for k, v := range spec.Tracked {
		tracked[k] = v
	}
	chose := false
	results := []map[string]any{}
	read := 0
	now := time.Now().UTC().Format(time.RFC3339)
	for _, platform := range platforms {
		res, err := s.searcher.SearchGoalProduct(ctx, platform, *spec.Product, shoppingListings)
		entry := map[string]any{"platform": platform}
		if err != nil {
			entry["status"], entry["error"] = "unavailable", goal.Truncate(err.Error(), 200)
			results = append(results, entry)
			continue
		}
		entry["status"] = res.Status
		if res.Message != "" {
			entry["message"] = goal.Truncate(res.Message, 200)
		}
		ev.Provenance = append(ev.Provenance, goal.Provenance{Source: platform, Need: goal.Truncate(n.Need, 300), FetchedAt: firstNonEmpty(res.ObservedAt, now), URL: res.SearchURL})
		if res.Status != "ok" {
			results = append(results, entry)
			continue
		}
		read++
		follow := tracked[platform]
		if follow == "" {
			for _, item := range res.Items {
				if item.Price != nil && item.ID != "" {
					follow, chose = item.ID, true
					tracked[platform] = follow
					break
				}
			}
		}
		listings := []map[string]any{}
		seen := false
		for i, item := range res.Items {
			if i == shoppingListings {
				break
			}
			listing := map[string]any{"id": item.ID, "title": goal.Truncate(item.Title, 120), "price_text": item.PriceText, "shop": item.Shop}
			if item.Price != nil {
				listing["price"] = *item.Price
			}
			if item.PriceLabel != "" {
				listing["price_label"] = item.PriceLabel
			}
			if item.Sales != "" {
				listing["sales"] = item.Sales
			}
			if item.ID == follow && follow != "" {
				listing["tracked"], seen = true, true
				listing["url"] = item.URL
			}
			listings = append(listings, listing)
		}
		entry["listings"] = listings
		if follow != "" && !seen {
			entry["tracked_missing"] = follow
		}
		results = append(results, entry)
	}
	ev.Result = map[string]any{"channel": goal.ChannelShopping, "product": productText(spec.Product), "platforms": results, "untrusted_external_content": true}
	if read == 0 {
		ev.Error = "shopping_unavailable"
	}
	if !chose {
		return ev, nil
	}
	return ev, tracked
}

func productText(q *goal.ProductQuery) string {
	if q == nil {
		return ""
	}
	parts := []string{}
	for _, v := range []string{q.Brand, q.Name, q.Model, q.Specification} {
		if v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}
