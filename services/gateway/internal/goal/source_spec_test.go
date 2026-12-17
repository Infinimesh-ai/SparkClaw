package goal

import (
	"testing"
	"time"
)

func TestWatchOpSetsAndKeepsSourceSpec(t *testing.T) {
	doc := Doc{Goal: Goal{ID: "g", State: StateSettingUp, Language: "zh"}}
	u := Update{WatchItems: []WatchItemOp{
		{Op: WatchUpsert, Name: "面试", Need: "面试通知", Source: SourceExternal, Spec: &SourceSpec{Channel: ChannelMail, Keywords: []string{" Acme ", "acme", "面试"}}},
		{Op: WatchUpsert, Name: "鼠标价格", Need: "罗技 G304 的价格", Source: SourceExternal, Spec: &SourceSpec{Channel: ChannelShopping, Product: &ProductQuery{Brand: " 罗技 ", Model: "G304"}, Platforms: []string{"taobao", "amazon", "jd"}}},
		{Op: WatchUpsert, Name: "体重", Need: "体重", Source: SourceUser, Spec: &SourceSpec{Channel: ChannelMail}},
	}}
	change, _, err := ApplyUpdate(doc, UpdateContext{Operation: OperationCreate}, u, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	items := change.PutWatchItems
	if len(items) != 3 {
		t.Fatalf("items = %#v", items)
	}
	if s := items[0].SourceSpec; s == nil || s.Channel != ChannelMail || len(s.Keywords) != 2 {
		t.Fatalf("mail spec = %#v", s)
	}
	if s := items[1].SourceSpec; s == nil || s.Product == nil || s.Product.Brand != "罗技" || len(s.Platforms) != 2 || s.Platforms[0] != PlatformJD {
		t.Fatalf("shopping spec = %#v", s)
	}
	if items[2].SourceSpec != nil || items[2].ChannelOf() != ChannelSearch {
		t.Fatalf("user item has a spec: %#v", items[2].SourceSpec)
	}

	// Tracked listings survive an edit that keeps the product and are
	// dropped when it changes; channel search clears the spec.
	w := items[1]
	w.SourceSpec.Tracked = map[string]string{PlatformJD: "7571300"}
	doc.WatchItems = []WatchItem{w}
	if keep := mergeSourceSpec(w.SourceSpec, &SourceSpec{Channel: ChannelShopping}); keep.Tracked[PlatformJD] != "7571300" || keep.Product == nil {
		t.Fatalf("tracked dropped on an edit that keeps the product: %#v", keep)
	}
	if moved := mergeSourceSpec(w.SourceSpec, &SourceSpec{Channel: ChannelShopping, Product: &ProductQuery{Brand: "罗技", Model: "G502"}}); moved.Tracked != nil {
		t.Fatal("tracked kept for another product")
	}
	if mergeSourceSpec(w.SourceSpec, &SourceSpec{Channel: ChannelSearch}) != nil {
		t.Fatal("search kept a spec")
	}
	if _, ok := SetSourceSpecs(doc, map[string]SourceSpec{w.ID: *w.SourceSpec}, time.Now()); ok {
		t.Fatal("an unchanged spec was written")
	}
	change, ok := SetSourceSpecs(doc, map[string]SourceSpec{w.ID: {Channel: ChannelShopping, Product: w.SourceSpec.Product, Platforms: w.SourceSpec.Platforms, Tracked: map[string]string{PlatformJD: "1", "amazon": "2"}}}, time.Now())
	if !ok || change.PutWatchItems[0].SourceSpec.Tracked[PlatformJD] != "1" || len(change.PutWatchItems[0].SourceSpec.Tracked) != 1 {
		t.Fatalf("tracked = %#v", change.PutWatchItems)
	}
}
