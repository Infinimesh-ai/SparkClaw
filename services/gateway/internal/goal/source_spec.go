package goal

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Information channels of an external watch item (JingSi docs/goals-design.md
// 5.5). The watch item says what kind of information it needs; the source
// registry maps the channel to a source. Search is Info, the fallback; mail
// is the owner's synchronized mail; shopping is product prices read by the
// JD and Taobao site scripts in the backend browser.
const (
	ChannelSearch   = "search"
	ChannelMail     = "mail"
	ChannelShopping = "shopping"
)

// Channels lists the channels setup may give an external watch item.
var Channels = []string{ChannelSearch, ChannelMail, ChannelShopping}

// Shopping platforms a product is looked up on.
const (
	PlatformJD     = "jd"
	PlatformTaobao = "taobao"
)

// Platforms lists the shopping platforms.
var Platforms = []string{PlatformJD, PlatformTaobao}

// Limits of a source spec.
const (
	MaxMailKeywords = 4
	maxKeywordRunes = 40
	maxProductRunes = 100
	maxItemIDRunes  = 40
)

// SourceSpec is how an external watch item is fetched from a channel other
// than search: the mail keywords that find its mail among the owner's
// synchronized mail, or the product it looks up on the shopping platforms.
// The server keeps it; the phone never shows it.
type SourceSpec struct {
	Channel  string        `json:"channel"`
	Keywords []string      `json:"keywords,omitempty"`
	Product  *ProductQuery `json:"product,omitempty"`
	// Platforms are where the product is looked up; empty means all.
	Platforms []string `json:"platforms,omitempty"`
	// Tracked is the listing followed on each platform (platform → item
	// id), so later checks compare the same product.
	Tracked map[string]string `json:"tracked,omitempty"`
}

// ProductQuery describes a product as the site scripts search for it.
type ProductQuery struct {
	Name          string `json:"name,omitempty"`
	Brand         string `json:"brand,omitempty"`
	Model         string `json:"model,omitempty"`
	Specification string `json:"specification,omitempty"`
}

// Empty reports a query with no term.
func (q ProductQuery) Empty() bool {
	return q.Name == "" && q.Brand == "" && q.Model == "" && q.Specification == ""
}

// ValidChannel reports a known channel.
func ValidChannel(c string) bool { return slices.Contains(Channels, c) }

// CleanKeywords trims, dedupes and bounds mail keywords.
func CleanKeywords(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, k := range in {
		k = strings.TrimSpace(k)
		key := strings.ToLower(k)
		if k == "" || seen[key] || runes(k) > maxKeywordRunes {
			continue
		}
		seen[key] = true
		out = append(out, k)
		if len(out) == MaxMailKeywords {
			break
		}
	}
	return out
}

// CleanProduct trims a product query; nil when it has no term.
func CleanProduct(q *ProductQuery) *ProductQuery {
	if q == nil {
		return nil
	}
	clean := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if runes(s) > maxProductRunes {
			return Truncate(s, maxProductRunes)
		}
		return s
	}
	out := ProductQuery{Name: clean(q.Name), Brand: clean(q.Brand), Model: clean(q.Model), Specification: clean(q.Specification)}
	if out.Empty() {
		return nil
	}
	return &out
}

// CleanPlatforms keeps known platforms once, in the registry order.
func CleanPlatforms(in []string) []string {
	out := []string{}
	for _, p := range Platforms {
		if slices.Contains(in, p) {
			out = append(out, p)
		}
	}
	return out
}

// CleanSourceSpec validates a spec for its channel; nil for search.
func CleanSourceSpec(s *SourceSpec) *SourceSpec {
	if s == nil {
		return nil
	}
	switch s.Channel {
	case ChannelMail:
		return &SourceSpec{Channel: ChannelMail, Keywords: CleanKeywords(s.Keywords)}
	case ChannelShopping:
		out := &SourceSpec{Channel: ChannelShopping, Product: CleanProduct(s.Product), Platforms: CleanPlatforms(s.Platforms)}
		for platform, id := range s.Tracked {
			id = strings.TrimSpace(id)
			if slices.Contains(out.Platforms, platform) || (len(out.Platforms) == 0 && slices.Contains(Platforms, platform)) {
				if id != "" && runes(id) <= maxItemIDRunes {
					if out.Tracked == nil {
						out.Tracked = map[string]string{}
					}
					out.Tracked[platform] = id
				}
			}
		}
		return out
	}
	return nil
}

// ChannelOf is the channel of a watch item: search unless its spec names one.
func (w WatchItem) ChannelOf() string { return w.SourceSpec.ChannelOrSearch() }

// ChannelOrSearch is the channel of a spec; search for nil.
func (s *SourceSpec) ChannelOrSearch() string {
	if s == nil || !ValidChannel(s.Channel) {
		return ChannelSearch
	}
	return s.Channel
}

// mergeSourceSpec applies a model-written spec to the current one: the
// channel, keywords, product and platforms come from the model; the tracked
// listings survive while the product stays the same.
func mergeSourceSpec(cur, next *SourceSpec) *SourceSpec {
	if next == nil {
		return cur
	}
	if next.Channel == ChannelSearch {
		return nil
	}
	merged := *next
	if cur != nil && cur.Channel == next.Channel {
		if len(merged.Keywords) == 0 {
			merged.Keywords = cur.Keywords
		}
		if CleanProduct(merged.Product) == nil {
			merged.Product = cur.Product
		}
		if len(merged.Platforms) == 0 {
			merged.Platforms = cur.Platforms
		}
		if sameProduct(CleanProduct(merged.Product), cur.Product) {
			merged.Tracked = cur.Tracked
		}
	}
	return CleanSourceSpec(&merged)
}

func sameProduct(a, b *ProductQuery) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// SetSourceSpecs records what the source layer learned about watch items
// while fetching (mail keywords it chose, the listings it tracks). It writes
// nothing else; ok is false when nothing changes.
func SetSourceSpecs(doc Doc, specs map[string]SourceSpec, now time.Time) (Change, bool) {
	b := newBuilder(doc, now)
	changed := false
	for id, spec := range specs {
		w, ok := b.item(id)
		if !ok || w.Source != SourceExternal {
			continue
		}
		s := spec
		clean := CleanSourceSpec(&s)
		if sameSpec(w.SourceSpec, clean) {
			continue
		}
		w.SourceSpec = clean
		b.putItem(w)
		changed = true
	}
	return b.change, changed
}

func sameSpec(a, b *SourceSpec) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return mustJSONString(a) == mustJSONString(b)
}

func mustJSONString(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
